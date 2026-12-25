// Tests for the race detector, written from ADR 0062 §8, §10, §13 and §14 without
// sight of the implementation: an encrypted sealer is safe for concurrent use, and
// a Destroy beside other uses of a Key gives each a full result or ErrKeySpent.
package seal_test

import (
	"bytes"
	"fmt"
	"sync"
	"testing"

	"strata/internal/seal"
)

func TestEncryptedSealerConcurrentUse(t *testing.T) {
	s := g2Sealer(t)
	d := goldenKeys()
	config := s.Config()
	plaintext := pat(4096)
	payload := pat(300)
	object := unhex(t, golden(t, "G7.object"))

	var wg sync.WaitGroup
	start := make(chan struct{})
	for g := range 16 {
		k := allKinds[g%len(allKinds)]
		name, body := d.nameOf(k, plaintext), d.bodyOf(k, plaintext)
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for range 20 {
				if got := s.Config(); got != config {
					t.Errorf("Config() = %+v in a goroutine, want %+v (ADR 0062 §13)", got, config)
				}
				if got, err := s.Name(k, plaintext); err != nil || got != name {
					t.Errorf("Name(%v) = %x, %v in a goroutine, want %x (ADR 0062 §13)", k, got, err, name)
				}
				if got, err := s.Seal(k, plaintext, name); err != nil || !bytes.Equal(got, body) {
					t.Errorf("Seal(%v) gave %d bytes, %v in a goroutine, want the body (ADR 0062 §13)", k, len(got), err)
				}
				if got, err := s.Open(k, name, body); err != nil || !bytes.Equal(got, plaintext) {
					t.Errorf("Open(%v) gave %d bytes, %v in a goroutine, want the plaintext (ADR 0062 §13)", k, len(got), err)
				}
				if got := s.MaxBody(k); got < int64(len(body)) {
					t.Errorf("MaxBody(%v) = %d in a goroutine, want the limit of ADR 0062 §12", k, got)
				}
				if got, err := s.OpenFsinfo(object); err != nil || !bytes.Equal(got, payload) {
					t.Errorf("OpenFsinfo gave %d bytes, %v in a goroutine, want the payload (ADR 0062 §13)", len(got), err)
				}
				sealed, err := s.SealFsinfo(payload)
				if err != nil {
					t.Errorf("SealFsinfo: %v in a goroutine, want an object (ADR 0062 §13)", err)
				} else if got, err := s.OpenFsinfo(sealed); err != nil || !bytes.Equal(got, payload) {
					t.Errorf("OpenFsinfo of a new object gave %d bytes, %v in a goroutine, want the payload (ADR 0062 §13)", len(got), err)
				}
				if got := fmt.Sprint(s); got != keyedText {
					t.Errorf("a sealer prints %q in a goroutine, want %q (ADR 0062 §13)", got, keyedText)
				}
			}
		}()
	}
	close(start)
	wg.Wait()
}

func TestDestroyBesideOtherUses(t *testing.T) {
	const what = "beside a Destroy (§14, property 13)"
	g2 := unhex(t, g2Object)
	p1 := []byte("strata")
	name := goldenKeys().nameOf(seal.KindData, p1)
	second := newKey(t, goldenKey())

	unlock := func(key *seal.Key) {
		s, err := seal.UnlockKeyed(g2, key)
		if err != nil {
			checkMatch(t, "UnlockKeyed "+what, err, mKeySpent)
			if s != nil {
				t.Error("UnlockKeyed gave a Sealer beside an error, want nil (ADR 0062 §13, invariant 14)")
			}
			return
		}
		if got, err := s.Name(seal.KindData, p1); err != nil || got != name {
			t.Errorf("a sealer made %s: Name = %x, %v, want %x (ADR 0062 §10)", what, got, err, name)
		}
	}
	create := func(key *seal.Key) {
		object, err := seal.NewKeyedConfig(1048576, seal.CompressionNone, key)
		if err != nil {
			checkMatch(t, "NewKeyedConfig "+what, err, mKeySpent)
			if object != nil {
				t.Error("NewKeyedConfig gave bytes beside an error, want nil (ADR 0062 §13, invariant 14)")
			}
			return
		}
		if _, err := seal.UnlockKeyed(object, second); err != nil {
			t.Errorf("an object made %s does not open with a second Key of K: %v (ADR 0062 §10)", what, err)
		}
	}
	print := func(key *seal.Key) {
		for _, format := range []string{"%s", "%v"} {
			if got := fmt.Sprintf(format, key); got != "key" {
				t.Errorf("a Key prints %q %s, want %q (ADR 0062 §8)", got, what, "key")
			}
			checkShowsNoKey(t, format+" of a struct with a *Key "+what, fmt.Sprintf(format, closed[*seal.Key]{key}))
			checkShowsNoKey(t, format+" of a struct with a Key "+what, fmt.Sprintf(format, closed[seal.Key]{*key}))
		}
	}
	destroy := func(key *seal.Key) {
		if err := key.Destroy(); err != nil {
			t.Errorf("the only Destroy of a Key: %v, want no error (ADR 0062 §10)", err)
		}
	}

	for range 100 {
		key := newKey(t, goldenKey())
		var wg sync.WaitGroup
		start := make(chan struct{})
		run := func(times int, use func(*seal.Key)) {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				for range times {
					use(key)
				}
			}()
		}
		run(3, unlock)
		run(3, create)
		run(1, destroy)
		run(3, unlock)
		run(3, create)
		run(3, print)
		close(start)
		wg.Wait()
		_, err := seal.UnlockKeyed(g2, key)
		checkMatch(t, "UnlockKeyed after a Destroy that ran beside other uses", err, mKeySpent)
	}
}
