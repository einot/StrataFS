// Clean-room tests of the plain sealer's blocks, written from ADR 0062 §3, §12,
// §13 and §14 and ADR 0063 §2, §3 and §4 without sight of the implementation.
//
// They cover the plain half of properties 1, 2, 3, 5 and 15 of ADR 0062 §14, and
// of property 12 only what the plain sealer prints. Only review can show that Seal
// reads its plaintext once: a test that changed it meanwhile would be a data race.
package seal_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"testing"

	"strata/internal/seal"
)

const sealerText = "plain sealer"

// sized is a plain sealer and the plaintext limit of its data blocks.
type sized struct {
	s         seal.Sealer
	dataLimit int
}

func bothSizes(t *testing.T) []sized {
	t.Helper()
	return []sized{
		{mustUnlock(t, configObject(wordNone, "4096", goldenID())), 4096},
		{mustUnlock(t, configObject(wordNone, defaultChunk, goldenID())), 1048576},
	}
}

// limit is the plaintext limit of ADR 0062 §12. A body can be longer: by its version byte in
// plain mode, and by that and the tag in encrypted mode.
func (z sized) limit(k seal.Kind) int {
	if k == seal.KindData {
		return z.dataLimit
	}
	return metaLimit
}

func mustSeal(t *testing.T, s seal.Sealer, k seal.Kind, plaintext []byte) []byte {
	t.Helper()
	body, err := s.Seal(k, plaintext, plainName(plaintext))
	if err != nil {
		t.Fatalf("Seal(%v, %d bytes) under its own name: %v, want a body (ADR 0062 §13)", k, len(plaintext), err)
	}
	return body
}

func checkNameRefused(t *testing.T, what string, s seal.Sealer, k seal.Kind, plaintext []byte) {
	t.Helper()
	name, err := s.Name(k, plaintext)
	checkMatch(t, what+": Name (§13, invariant 11)", err, mNothing)
	if name != (seal.Name{}) {
		t.Errorf("%s: Name gave %x beside an error, want the zero Name (ADR 0062 §13, invariant 14)", what, name)
	}
}

func checkSealRefused(t *testing.T, what string, s seal.Sealer, k seal.Kind, plaintext []byte, name seal.Name, want match) {
	t.Helper()
	body, err := s.Seal(k, plaintext, name)
	checkMatch(t, what+": Seal", err, want)
	if body != nil {
		t.Errorf("%s: Seal gave %d bytes beside an error, want nil (ADR 0062 §13, invariant 14)", what, len(body))
	}
}

// checkOpenRefused also checks that Open leaves body as it was.
func checkOpenRefused(t *testing.T, what string, s seal.Sealer, k seal.Kind, name seal.Name, body []byte, want match) {
	t.Helper()
	before := bytes.Clone(body)
	plaintext, err := s.Open(k, name, body)
	checkMatch(t, what+": Open", err, want)
	if plaintext != nil {
		t.Errorf("%s: Open gave %d bytes beside an error, want nil (ADR 0062 §13, invariant 4)", what, len(plaintext))
	}
	if !bytes.Equal(body, before) {
		t.Errorf("%s: Open changed body, want it left alone (ADR 0062 §13, invariant 4)", what)
	}
}

func TestPlainGoldenNames(t *testing.T) {
	s := g3Sealer(t)
	for _, c := range []struct {
		name      string
		plaintext []byte
		want      string
	}{
		{"P0", nil, g6P0Name},
		{"P1", []byte("strata"), g6P1Name},
		{"P2", pat(65536), g6P2Name},
		{"P3", pat(1048576), g6P3Name},
	} {
		want := unhexName(t, c.want)
		for _, k := range allKinds {
			if k != seal.KindData && len(c.plaintext) > metaLimit {
				continue
			}
			got, err := s.Name(k, c.plaintext)
			if err != nil {
				t.Errorf("Name(%v, %s): %v, want G6.%s.name (ADR 0062 §14)", k, c.name, err, c.name)
			} else if got != want {
				t.Errorf("Name(%v, %s) = %x, want G6.%s.name %x (ADR 0062 §14)", k, c.name, got, c.name, want)
			}
		}
	}
}

func TestPlainRoundTrip(t *testing.T) {
	for _, z := range bothSizes(t) {
		for _, k := range allKinds {
			for _, n := range []int{0, 1, 15, 16, 17, z.limit(k)} {
				what := fmt.Sprintf("max-chunk %d, %v, %d bytes", z.dataLimit, k, n)
				plaintext := pat(n)
				name, err := z.s.Name(k, plaintext)
				if err != nil {
					t.Errorf("%s: Name: %v, want a name (ADR 0062 §14, property 1)", what, err)
					continue
				}
				if want := plainName(plaintext); name != want {
					t.Errorf("%s: Name = %x, want SHA-256 of the plaintext, %x (ADR 0062 §3)", what, name, want)
				}
				body, err := z.s.Seal(k, plaintext, name)
				if err != nil {
					t.Errorf("%s: Seal: %v, want a body (ADR 0062 §14, property 1)", what, err)
					continue
				}
				if !bytes.Equal(body, plainBody(plaintext)) {
					t.Errorf("%s: the body of %d bytes is not the byte 0 and the plaintext (ADR 0062 §3)", what, len(body))
				}
				if int64(len(body)) > z.s.MaxBody(k) {
					t.Errorf("%s: the body has %d bytes, more than MaxBody %d (ADR 0062 §12)", what, len(body), z.s.MaxBody(k))
				}
				before := bytes.Clone(body)
				opened, err := z.s.Open(k, name, body)
				if err != nil {
					t.Errorf("%s: Open: %v, want the plaintext (ADR 0062 §14, property 1)", what, err)
				} else if !bytes.Equal(opened, plaintext) {
					t.Errorf("%s: Open gave %d other bytes, want the plaintext (ADR 0062 §14, property 1)", what, len(opened))
				}
				if !bytes.Equal(body, before) {
					t.Errorf("%s: Open changed body, want it left alone (ADR 0062 §13, invariant 4)", what)
				}
			}
		}
	}
}

// One byte above the limit. For Open the name is the true SHA-256 of the plaintext, so
// only the check of the length can refuse it. The cases include a plaintext of 65537
// bytes opened as indirect under a max-chunk of 1 MiB, where a data block could be that
// long.
func TestPlainAboveTheLimit(t *testing.T) {
	for _, z := range bothSizes(t) {
		for _, k := range allKinds {
			long := pat(z.limit(k) + 1)
			what := fmt.Sprintf("max-chunk %d, %v, %d bytes", z.dataLimit, k, len(long))
			checkNameRefused(t, what, z.s, k, long)
			checkSealRefused(t, what+" (§13, invariant 11)", z.s, k, long, plainName(long), mNothing)
			checkOpenRefused(t, what+" (§3, step 1)", z.s, k, plainName(long), plainBody(long), mCorrupt)
		}
	}
}

func TestPlainMaxBodyOverEveryKind(t *testing.T) {
	for _, z := range bothSizes(t) {
		for i := range 256 {
			var want int64
			switch {
			case i == 1:
				want = int64(z.dataLimit) + 1
			case i >= 2 && i <= 4:
				want = metaLimit + 1
			}
			if got := z.s.MaxBody(seal.Kind(i)); got != want {
				t.Errorf("max-chunk %d: MaxBody(Kind(%d)) = %d, want %d (ADR 0062 §12, §13)", z.dataLimit, i, got, want)
			}
		}
	}
}

func TestPlainSealRefusals(t *testing.T) {
	s := g3Sealer(t)
	plaintext := []byte("strata")
	right := plainName(plaintext)
	wrong := plainName([]byte("another plaintext"))
	for _, k := range allKinds {
		what := k.String()
		checkSealRefused(t, what+", another want (ADR 0063 §2)", s, k, plaintext, wrong, mNameMismatch)
		oneBit := right
		oneBit[31] ^= 1
		checkSealRefused(t, what+", a want with one other bit (ADR 0063 §2)", s, k, plaintext, oneBit, mNameMismatch)
		checkSealRefused(t, what+", a zero want (§13, invariant 11)", s, k, plaintext, seal.Name{}, mNothing)

		long := pat(metaLimit + 1)
		if k == seal.KindData {
			long = pat(1048577)
		}
		checkSealRefused(t, what+", too long, another want (§13, invariant 11)", s, k, long, wrong, mNothing)
		checkSealRefused(t, what+", too long, a zero want (§13, invariant 11)", s, k, long, seal.Name{}, mNothing)
	}
	for _, k := range invalidKinds {
		what := fmt.Sprintf("Kind(%d)", uint8(k))
		checkNameRefused(t, what, s, k, plaintext)
		checkSealRefused(t, what+", the right want (§13, invariant 11)", s, k, plaintext, right, mNothing)
		checkSealRefused(t, what+", another want (§13, invariant 11)", s, k, plaintext, wrong, mNothing)
		checkSealRefused(t, what+", a zero want (§13, invariant 11)", s, k, plaintext, seal.Name{}, mNothing)
	}
}

// A changed bit of byte 0 gives version 1, which this filesystem cannot hold, or a version that
// strata does not know. The second is damage too, since the rest is that of a sound body (ADR
// 0073 §5). block_version_test.go has the other cases.
func TestPlainOpenRefusals(t *testing.T) {
	s := g3Sealer(t)
	plaintext := []byte("strata")
	name := plainName(plaintext)
	other := plainName([]byte("another plaintext"))
	for _, k := range allKinds {
		body := mustSeal(t, s, k, plaintext)
		for i := range body {
			for bit := range 8 {
				changed := bytes.Clone(body)
				changed[i] ^= 1 << bit
				checkOpenRefused(t, fmt.Sprintf("%v, bit %d of byte %d changed (§14, property 3)", k, bit, i), s, k, name, changed, mCorrupt)
			}
		}
		for n := range len(body) {
			checkOpenRefused(t, fmt.Sprintf("%v, cut to %d bytes (§14, property 3)", k, n), s, k, name, bytes.Clone(body[:n]), mCorrupt)
		}
		longer := append(bytes.Clone(body), 0)
		checkOpenRefused(t, fmt.Sprintf("%v, one byte longer (§14, property 3)", k), s, k, name, longer, mCorrupt)
		checkOpenRefused(t, fmt.Sprintf("%v, another name (§14, property 5)", k), s, k, other, body, mCorrupt)
		checkOpenRefused(t, fmt.Sprintf("%v, the zero name (§13, invariant 11)", k), s, k, seal.Name{}, body, mNothing)
		checkOpenRefused(t, fmt.Sprintf("%v, the zero name and a body too long (§13, invariant 11)", k), s, k, seal.Name{}, pat(1048578), mNothing)
	}
	for _, k := range invalidKinds {
		what := fmt.Sprintf("Kind(%d)", uint8(k))
		checkOpenRefused(t, what+" (§13, invariant 11)", s, k, name, plainBody(plaintext), mNothing)
		checkOpenRefused(t, what+", another name (§13, invariant 11)", s, k, other, plainBody(plaintext), mNothing)
	}
}

// Known behaviour, and not a promise: in plain mode the kind is not in the name,
// so each decoder checks its own magic (ADR 0063 §3).
func TestPlainKnownBehaviourAnIndirectBodyOpensAsDirent(t *testing.T) {
	s := g3Sealer(t)
	plaintext := []byte("an indirect block")
	body := mustSeal(t, s, seal.KindIndirect, plaintext)
	got, err := s.Open(seal.KindDirent, plainName(plaintext), body)
	if err != nil || !bytes.Equal(got, plaintext) {
		t.Errorf("Open as dirent of a body sealed as indirect = %q, %v; want the plaintext, as ADR 0063 §3 records", got, err)
	}
}

func TestPlainTwoSealersGiveTheSameBytes(t *testing.T) {
	a, b := g3Sealer(t), g3Sealer(t)
	for _, k := range allKinds {
		plaintext := pat(4096)
		nameA, errA := a.Name(k, plaintext)
		nameB, errB := b.Name(k, plaintext)
		if errA != nil || errB != nil || nameA != nameB {
			t.Errorf("%v: two sealers give the names %x (%v) and %x (%v), want equal ones (ADR 0062 §14, property 2)", k, nameA, errA, nameB, errB)
		}
		if !bytes.Equal(mustSeal(t, a, k, plaintext), mustSeal(t, b, k, plaintext)) {
			t.Errorf("%v: two sealers give different bodies, want equal ones (ADR 0062 §14, property 2)", k)
		}
	}
	if !bytes.Equal(mustSealFsinfo(t, a, pat(300)), mustSealFsinfo(t, b, pat(300))) {
		t.Error("two plain sealers give different fsinfo objects, want equal ones (ADR 0062 §5)")
	}
}

func TestPlainSealSharesNoMemory(t *testing.T) {
	s := g3Sealer(t)
	for _, k := range allKinds {
		original := pat(1000)
		plaintext := bytes.Clone(original)
		body := mustSeal(t, s, k, plaintext)
		clear(plaintext)
		if !bytes.Equal(body, plainBody(original)) {
			t.Errorf("%v: a change of the plaintext after Seal changed the body, want no shared memory (ADR 0062 §14, property 15)", k)
		}
		plaintext = bytes.Clone(original)
		body = mustSeal(t, s, k, plaintext)
		clear(body)
		if !bytes.Equal(plaintext, original) {
			t.Errorf("%v: a change of the body changed the plaintext, want no shared memory (ADR 0062 §13, invariant 3)", k)
		}
	}
}

func TestPlainSealerKeepsNoReferenceToItsObject(t *testing.T) {
	object := unhex(t, g3Object)
	s := mustUnlock(t, object)
	clear(object)
	if got, want := s.Config(), (seal.Config{Compression: seal.CompressionNone, MaxChunk: 1048576, ID: goldenID()}); got != want {
		t.Errorf("Config() = %+v after the object changed, want %+v (ADR 0062 §13, invariant 13)", got, want)
	}
	if got := mustSealFsinfo(t, s, pat(300)); !bytes.Equal(got, unhex(t, g8Object)) {
		t.Error("SealFsinfo gives another object after the configuration object's bytes changed, want G8.object (ADR 0062 §13, invariant 13)")
	}
}

// This test is for the race detector: a Sealer is safe for concurrent use (ADR
// 0062 §13). The goroutines share their arguments, which no method changes.
func TestPlainSealerConcurrentUse(t *testing.T) {
	s := g3Sealer(t)
	config := s.Config()
	plaintext := pat(4096)
	name, body := plainName(plaintext), plainBody(plaintext)
	payload := pat(300)
	object := unhex(t, g8Object)

	var wg sync.WaitGroup
	start := make(chan struct{})
	for g := range 16 {
		k := allKinds[g%len(allKinds)]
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
				if got, err := s.SealFsinfo(payload); err != nil || !bytes.Equal(got, object) {
					t.Errorf("SealFsinfo gave %d bytes, %v in a goroutine, want G8.object (ADR 0062 §13)", len(got), err)
				}
				if got, err := s.OpenFsinfo(object); err != nil || !bytes.Equal(got, payload) {
					t.Errorf("OpenFsinfo gave %d bytes, %v in a goroutine, want the payload (ADR 0062 §13)", len(got), err)
				}
				if got := fmt.Sprint(s); got != sealerText {
					t.Errorf("a sealer prints %q in a goroutine, want %q (ADR 0062 §13)", got, sealerText)
				}
			}
		}()
	}
	close(start)
	wg.Wait()
}

func TestPlainSealerPrintsAFixedText(t *testing.T) {
	s := g3Sealer(t)
	for _, format := range []string{
		"%v", "%+v", "%#v", "%s", "%x", "%q", "%d",
		"%X", "%b", "%o", "%c", "%U", "%e", "%g", "%t",
	} {
		if got := fmt.Sprintf(format, s); got != sealerText {
			t.Errorf("%s of a sealer prints %q, want %q (ADR 0062 §13)", format, got, sealerText)
		}
	}

	var text bytes.Buffer
	slog.New(slog.NewTextHandler(&text, nil)).Info("opened", "sealer", s)
	if want := `sealer="` + sealerText + `"`; !strings.Contains(text.String(), want) {
		t.Errorf("the slog text handler prints %q, want it to hold %s (ADR 0062 §13)", text.String(), want)
	}
	checkHoldsNoID(t, "the slog text handler", text.String(), goldenID())

	var line bytes.Buffer
	slog.New(slog.NewJSONHandler(&line, nil)).Info("opened", "sealer", s)
	var record map[string]any
	if err := json.Unmarshal(line.Bytes(), &record); err != nil {
		t.Fatalf("the slog JSON handler printed %q, want JSON (ADR 0062 §13): %v", line.String(), err)
	}
	if record["sealer"] != sealerText {
		t.Errorf("the slog JSON handler shows the sealer as %v, want %q (ADR 0062 §13)", record["sealer"], sealerText)
	}
	checkHoldsNoID(t, "the slog JSON handler", line.String(), goldenID())
}

// holder has a sealer in an unexported field, where fmt cannot call its methods
// and prints what it finds by reflection.
type holder struct{ s seal.Sealer }

func TestPlainSealerInsideOtherValuesShowsNoID(t *testing.T) {
	h := holder{g3Sealer(t)}
	for _, format := range []string{"%v", "%+v", "%#v"} {
		checkHoldsNoID(t, format+" of a struct", fmt.Sprintf(format, h), goldenID())
		checkHoldsNoID(t, format+" of a pointer to a struct", fmt.Sprintf(format, &h), goldenID())
	}
	for _, c := range []struct {
		name  string
		value any
	}{
		{"a sealer", h.s},
		{"a struct that holds a sealer", h},
	} {
		out, err := json.Marshal(c.value)
		checkHoldsNoID(t, "json.Marshal of "+c.name, string(out), goldenID())
		if err != nil {
			checkHoldsNoID(t, "the error of json.Marshal of "+c.name, err.Error(), goldenID())
		}
	}
}

// Invariant 12 of ADR 0062 §13 covers a body and a plaintext too. As a body, the marker
// begins with M, which is a block version that strata does not know (ADR 0073 §5).
func TestPlainErrorsRepeatNothing(t *testing.T) {
	s := g3Sealer(t)
	text := []byte(marker)
	other := plainName([]byte("another plaintext"))
	_, err := s.Open(seal.KindData, other, text)
	checkRepeatsNothing(t, "Open of bytes that nobody sealed", err)
	checkMatch(t, "Open of bytes that nobody sealed", err, mNewer)
	_, err = s.Open(seal.KindData, other, plainBody(text))
	checkRepeatsNothing(t, "Open under another name", err)
	checkMatch(t, "Open under another name", err, mCorrupt)
	_, err = s.Seal(seal.KindData, text, other)
	checkRepeatsNothing(t, "Seal under another want", err)
	_, err = s.Name(0, text)
	checkRepeatsNothing(t, "Name of an invalid kind", err)
	_, err = s.Name(seal.KindDirent, bytes.Repeat(text, metaLimit))
	checkRepeatsNothing(t, "Name of a plaintext too long", err)
}
