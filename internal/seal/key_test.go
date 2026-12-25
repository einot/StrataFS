// Clean-room tests of the key, of NewKeyedConfig and of UnlockKeyed, written from
// ADR 0062 §6, §8, §10, §13 and §14 and ADR 0064 §9 without sight of the
// implementation.
//
// They cover property 13 of ADR 0062 §14, property 17 at UnlockKeyed, the part of
// property 3 about an encrypted strata-config, and the refusals of property 8.
//
// A seal.Key holds a function, so no test compares two of them.
package seal_test

import (
	"bytes"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"testing"

	"strata/internal/fsm"
	"strata/internal/seal"
)

// unlockKeyedErr returns the error of UnlockKeyed, and checks the nil beside it.
func unlockKeyedErr(t *testing.T, what string, object []byte, key *seal.Key) error {
	t.Helper()
	s, err := seal.UnlockKeyed(object, key)
	if err != nil && s != nil {
		t.Errorf("%s: UnlockKeyed gave a Sealer beside an error, want nil (ADR 0062 §13, invariant 14)", what)
	}
	return err
}

func checkUnlockKeyed(t *testing.T, what string, object []byte, key *seal.Key, want match) {
	t.Helper()
	checkMatch(t, what+": UnlockKeyed (§10)", unlockKeyedErr(t, what, object, key), want)
}

func checkUnlockKeyedOtherFormat(t *testing.T, what string, object []byte, key *seal.Key, format uint64) {
	t.Helper()
	checkUnknownFormat(t, what+": UnlockKeyed (§10)", unlockKeyedErr(t, what, object, key), format)
}

func checkNewKeyedConfigRefused(t *testing.T, what string, maxChunk uint32, key *seal.Key, want match) {
	t.Helper()
	what = fmt.Sprintf("%s: NewKeyedConfig(%d)", what, maxChunk)
	object, err := seal.NewKeyedConfig(maxChunk, seal.CompressionNone, key)
	checkMatch(t, what+" (§10)", err, want)
	if object != nil {
		t.Errorf("%s gave %d bytes beside an error, want nil (ADR 0062 §13, invariant 14)", what, len(object))
	}
}

func mustDestroy(t *testing.T, key *seal.Key) {
	t.Helper()
	if err := key.Destroy(); err != nil {
		t.Fatalf("the first Destroy of a live Key: %v, want no error (ADR 0062 §10)", err)
	}
}

func TestNewKeyRefusesAnotherLength(t *testing.T) {
	long := append(goldenKey(), goldenKey()...)
	for _, c := range []struct {
		name string
		b    []byte
	}{
		{"nil", nil},
		{"an empty slice", []byte{}},
		{"1 byte", long[:1]},
		{"16 bytes", long[:16]},
		{"31 bytes", long[:31]},
		{"33 bytes", long[:33]},
		{"64 bytes", long[:64]},
	} {
		key, err := seal.NewKey(c.b)
		checkMatch(t, "NewKey of "+c.name+" (§13, invariant 11)", err, mNothing)
		if key != nil {
			t.Errorf("NewKey of %s gave a *Key beside an error, want nil (ADR 0062 §13, invariant 14)", c.name)
		}
	}
}

func TestNewKeyCopiesItsArgument(t *testing.T) {
	b := goldenKey()
	key := newKey(t, b)
	if !bytes.Equal(b, goldenKey()) {
		t.Errorf("NewKey changed its argument to %x, want it left alone (ADR 0062 §13)", b)
	}
	clear(b)
	mustUnlockKeyed(t, unhex(t, g2Object), key)
	mustDestroy(t, key)

	b = goldenKey()
	key = newKey(t, b)
	mustDestroy(t, key)
	if !bytes.Equal(b, goldenKey()) {
		t.Errorf("Destroy changed the argument of NewKey to %x, want it left alone (ADR 0062 §13)", b)
	}
}

// NewKey does not judge the bytes: strata create does (ADR 0062 §8).
func TestNewKeyAcceptsEqualBytes(t *testing.T) {
	for _, value := range []byte{0x00, 0x20, 0x55, 0xff} {
		b := bytes.Repeat([]byte{value}, 32)
		key := newKey(t, b)
		s := mustUnlockKeyed(t, keyedObject(b, defaultChunk, goldenID()), key)
		want := deriveKeys(b, goldenID()).nameOf(seal.KindData, []byte("strata"))
		if got, err := s.Name(seal.KindData, []byte("strata")); err != nil || got != want {
			t.Errorf("a key of 32 bytes %#x: Name = %x, %v, want %x (ADR 0062 §3)", value, got, err, want)
		}
		checkUnlockKeyed(t, fmt.Sprintf("G2.object with a key of 32 bytes %#x", value), unhex(t, g2Object), key, mKeyMismatch)
	}
}

func TestKeyErrorTexts(t *testing.T) {
	if got, want := seal.ErrNoKey.Error(), "no key was given to a function that needs one"; got != want {
		t.Errorf("ErrNoKey says %q, want %q (ADR 0062 §13)", got, want)
	}
	if got, want := seal.ErrKeySpent.Error(), "the key was already destroyed"; got != want {
		t.Errorf("ErrKeySpent says %q, want %q (ADR 0062 §13)", got, want)
	}
}

// checkKeyJudgedFirst gives key to both functions, with right and with wrong other
// arguments. The key is judged first, so want is the answer each time.
func checkKeyJudgedFirst(t *testing.T, what string, key *seal.Key, want match) {
	t.Helper()
	g2 := unhex(t, g2Object)
	for _, c := range []badConfig{
		{"G2.object", g2},
		{"G3.object", unhex(t, g3Object)},
		{"a damaged object", g2[:len(g2)-1]},
		{"an object of format 4", []byte(lineOne + "format 4\n")},
		{"an object of 1025 bytes", make([]byte, 1025)},
		{"a nil object", nil},
	} {
		checkUnlockKeyed(t, what+", "+c.name, c.object, key, want)
	}
	for _, maxChunk := range []uint32{1048576, 0, 1024} {
		checkNewKeyedConfigRefused(t, what, maxChunk, key, want)
	}
}

func TestNoKey(t *testing.T) {
	_, err := seal.UnlockKeyed(unhex(t, g2Object), nil)
	checkMatch(t, "UnlockKeyed with an untyped nil (§13, invariant 9)", err, mNoKey)
	_, err = seal.NewKeyedConfig(1048576, seal.CompressionNone, nil)
	checkMatch(t, "NewKeyedConfig with an untyped nil (§13, invariant 9)", err, mNoKey)

	for _, c := range []struct {
		name string
		key  *seal.Key
	}{
		{"a nil *Key", (*seal.Key)(nil)},
		{"the zero Key", new(seal.Key)},
	} {
		checkKeyJudgedFirst(t, c.name, c.key, mNoKey)
		for range 2 {
			checkMatch(t, c.name+": Destroy (§13)", c.key.Destroy(), mNoKey)
		}
		checkKeyJudgedFirst(t, c.name+" after Destroy", c.key, mNoKey)
	}
}

func TestSpentKey(t *testing.T) {
	key := newKey(t, goldenKey())
	mustUnlockKeyed(t, unhex(t, g2Object), key)
	mustDestroy(t, key)
	checkKeyJudgedFirst(t, "a spent Key", key, mKeySpent)

	for _, which := range []string{"second", "third"} {
		err := key.Destroy()
		checkMatch(t, "the "+which+" Destroy (§10)", err, mNothing)
		if !errors.Is(err, fsm.ErrIllegal) {
			t.Errorf("the %s Destroy: %v, want an error that matches fsm.ErrIllegal (ADR 0062 §10)", which, err)
		} else if want := "fsm: key: illegal transition from Spent on Destroy"; !strings.Contains(err.Error(), want) {
			t.Errorf("the %s Destroy says %q, want the fsm.IllegalError %q (ADR 0062 §10, ADR 0014 §2)", which, err, want)
		}
	}
	checkKeyJudgedFirst(t, "a Key after a third Destroy", key, mKeySpent)
}

func TestDestroyThroughACopy(t *testing.T) {
	key := newKey(t, goldenKey())
	c := *key
	mustDestroy(t, &c)
	checkKeyJudgedFirst(t, "a Key whose copy was destroyed", key, mKeySpent)
	if err := key.Destroy(); !errors.Is(err, fsm.ErrIllegal) {
		t.Errorf("Destroy of a Key whose copy was destroyed: %v, want fsm.ErrIllegal (ADR 0062 §8)", err)
	}
}

func TestSealerOutlivesItsKey(t *testing.T) {
	key := newKey(t, goldenKey())
	s := mustUnlockKeyed(t, unhex(t, g2Object), key)
	mustDestroy(t, key)

	d := goldenKeys()
	plaintext := []byte("strata")
	for _, k := range allKinds {
		name := d.nameOf(k, plaintext)
		if got, err := s.Name(k, plaintext); err != nil || got != name {
			t.Errorf("%v: Name after Destroy = %x, %v, want %x (ADR 0062 §8)", k, got, err, name)
		}
		if got, err := s.Seal(k, plaintext, name); err != nil || !bytes.Equal(got, d.bodyOf(k, plaintext)) {
			t.Errorf("%v: Seal after Destroy = %x, %v, want %x (ADR 0062 §8)", k, got, err, d.bodyOf(k, plaintext))
		}
		checkOpens(t, k.String()+" after Destroy", s, k, name, d.bodyOf(k, plaintext), plaintext)
	}
	checkFsinfoOpens(t, "G7.object after Destroy", s, unhex(t, golden(t, "G7.object")), pat(300))
	checkFsinfoOpens(t, "a new fsinfo after Destroy", s, mustSealFsinfo(t, s, pat(5)), pat(5))
}

func TestUnlockKeyedWithAWrongKey(t *testing.T) {
	g2 := unhex(t, g2Object)
	for i := range 32 {
		for bit := range 8 {
			b := goldenKey()
			b[i] ^= 1 << bit
			checkUnlockKeyed(t, fmt.Sprintf("K with bit %d of byte %d changed", bit, i), g2, newKey(t, b), mKeyMismatch)
		}
	}
}

// The object is decoded before the policy is asked. So a plain object above the
// cap of ADR 0064 §9 is damaged, and one at the cap gets the policy's refusal.
func TestUnlockKeyedOfAPlainObject(t *testing.T) {
	good := strings.Join(configLines("3", wordNone, defaultChunk, idHex(goldenID())), "")
	wrong := []byte(good + "check " + strings.Repeat("5a", 32) + "\n")
	for _, c := range []struct {
		name string
		key  *seal.Key
	}{
		{"K", newKey(t, goldenKey())},
		{"another key", newKey(t, otherKey())},
	} {
		checkUnlockKeyed(t, "G3.object with "+c.name, unhex(t, g3Object), c.key, mKeyNotUsed)
		checkUnlockKeyed(t, "a plain object with a wrong check, with "+c.name, wrong, c.key, mConfigDamaged)
		checkUnlockKeyed(t, "plain, max-chunk 16777216, with "+c.name, configObject(wordNone, "16777216", goldenID()), c.key, mKeyNotUsed)
		for _, n := range []string{"16778240", "4294966272"} {
			checkUnlockKeyed(t, "plain, max-chunk "+n+", with "+c.name, configObject(wordNone, n, goldenID()), c.key, mConfigDamaged)
		}
	}
}

func TestUnlockKeyedOfAnotherFormat(t *testing.T) {
	key := newKey(t, goldenKey())
	for _, format := range []uint64{0, 1, 2, 4, 10, 4294967296, 4294967299, 9999999999} {
		text := strconv.FormatUint(format, 10)
		for _, encryption := range []string{wordNone, wordAES} {
			object := withCheck(configLines(text, encryption, defaultChunk, idHex(goldenID()))...)
			checkUnlockKeyedOtherFormat(t, "format "+text+", encryption "+encryption, object, key, format)
		}
	}
	start := lineOne + "format 4\n"
	padded := func(n int) []byte { return []byte(start + strings.Repeat("x", n-len(start))) }
	checkUnlockKeyedOtherFormat(t, "1024 bytes that say format 4", padded(1024), key, 4)
	checkUnlockKeyed(t, "1025 bytes that say format 4", padded(1025), key, mConfigDamaged)
	checkUnlockKeyed(t, "a nil object", nil, key, mConfigDamaged)
}

func TestUnlockKeyedOfAnObjectThatIsNotCanonical(t *testing.T) {
	key := newKey(t, goldenKey())
	for _, encryption := range []string{wordNone, wordAES} {
		for _, c := range nonCanonical(encryption) {
			checkUnlockKeyed(t, "encryption "+encryption+", "+c.name, c.object, key, mConfigDamaged)
		}
	}
}

func TestUnlockKeyedEveryBitOfTheObject(t *testing.T) {
	key := newKey(t, goldenKey())
	g2 := unhex(t, g2Object)
	mismatched, refused := 0, 0
	for i := range g2 {
		for bit := range 8 {
			object := bytes.Clone(g2)
			object[i] ^= 1 << bit
			what := fmt.Sprintf("G2.object with bit %d of byte %d changed", bit, i)
			_, readErr := seal.ReadUnverifiedConfig(object)
			if readErr == nil {
				mismatched++
				checkUnlockKeyed(t, what, object, key, mKeyMismatch)
				continue
			}
			refused++
			var unknown *seal.UnknownFormatError
			if errors.As(readErr, &unknown) {
				checkUnlockKeyedOtherFormat(t, what, object, key, unknown.Format)
				continue
			}
			checkMatch(t, what+": ReadUnverifiedConfig (§6)", readErr, mConfigDamaged)
			checkUnlockKeyed(t, what, object, key, mConfigDamaged)
		}
	}
	if mismatched == 0 || refused == 0 {
		t.Errorf("%d changes left a canonical object and %d did not, want some of both, or this test shows only one (ADR 0062 §10)", mismatched, refused)
	}
}

func TestUnlockKeyedOfAnAlteredCanonicalObject(t *testing.T) {
	key := newKey(t, goldenKey())
	check := golden(t, "G2.check")
	checkUnlockKeyed(t, "max-chunk 2097152 with G2.check", encryptedObject("2097152", goldenID(), check), key, mKeyMismatch)
	checkUnlockKeyed(t, "another id with G2.check", encryptedObject(defaultChunk, seqID(0x40), check), key, mKeyMismatch)
	checkUnlockKeyed(t, "a SHA-256 check", configObject(wordAES, defaultChunk, goldenID()), key, mKeyMismatch)
}

// 16778240 is above the cap of a plain filesystem, which an encrypted one does
// not have (ADR 0064 §9).
func TestNewKeyedConfig(t *testing.T) {
	key, other := newKey(t, goldenKey()), newKey(t, otherKey())
	for _, maxChunk := range []uint32{4096, 5120, 1048576, 16778240, 4294966272} {
		what := fmt.Sprintf("NewKeyedConfig(%d)", maxChunk)
		var ids [2][32]byte
		for i := range ids {
			object, err := seal.NewKeyedConfig(maxChunk, seal.CompressionNone, key)
			if err != nil {
				t.Fatalf("%s: %v, want an object (ADR 0062 §6)", what, err)
			}
			cfg, err := seal.ReadUnverifiedConfig(object)
			if err != nil {
				t.Fatalf("%s: ReadUnverifiedConfig refuses what it made: %v (ADR 0062 §6)", what, err)
			}
			ids[i] = cfg.ID
			want := keyedObject(goldenKey(), strconv.FormatUint(uint64(maxChunk), 10), cfg.ID)
			if !bytes.Equal(object, want) {
				t.Errorf("%s = %q, want the canonical %q with this test's own check (ADR 0062 §6)", what, object, want)
			}
			if cfg.ID == ([32]byte{}) {
				t.Errorf("%s: the id is 32 zero bytes, want a drawn one (ADR 0062 §13)", what)
			}
			s := mustUnlockKeyed(t, object, key)
			if got, want := s.Config(), (seal.Config{Encrypted: true, Compression: seal.CompressionNone, MaxChunk: maxChunk, ID: cfg.ID}); got != want {
				t.Errorf("%s: Config() = %+v, want %+v (ADR 0062 §6)", what, got, want)
			}
			checkUnlockKeyed(t, what+", with another key", object, other, mKeyMismatch)
			plain, err := seal.UnlockPlain(object)
			checkMatch(t, what+": UnlockPlain (§10)", err, mKeyMissing)
			if plain != nil {
				t.Errorf("%s: UnlockPlain gave a Sealer for an encrypted object, want nil (ADR 0062 §10)", what)
			}
		}
		if ids[0] == ids[1] {
			t.Errorf("%s: two calls gave one id, want a new one each time (ADR 0062 §13)", what)
		}
	}
}

func TestNewKeyedConfigRefusesABadMaxChunk(t *testing.T) {
	key := newKey(t, goldenKey())
	for _, maxChunk := range []uint32{0, 1, 1024, 3072, 4095, 4097, 4294967295} {
		checkNewKeyedConfigRefused(t, "a live Key (§13, invariant 11)", maxChunk, key, mNothing)
	}
}

// ADR 0064, "The test surface": in encrypted mode the last number stays
// 4294966272.
func TestNewKeyedConfigErrorText(t *testing.T) {
	const want = "from 4096 to 4294966272"
	_, err := seal.NewKeyedConfig(4294967295, seal.CompressionNone, newKey(t, goldenKey()))
	if err == nil {
		t.Fatal("NewKeyedConfig(4294967295): got no error, want a refusal (ADR 0062 §6)")
	}
	if got := err.Error(); !strings.HasSuffix(got, want) {
		t.Errorf("NewKeyedConfig(4294967295) says %q, want it to end with %q (ADR 0064, the test surface)", got, want)
	}
}

func TestKeyErrorsRepeatNothing(t *testing.T) {
	_, err := seal.NewKey([]byte(marker))
	checkRepeatsNothing(t, "NewKey of a marker", err)

	key := newKey(t, goldenKey())
	id := idHex(goldenID())
	body := strings.Join(configLines("3", wordAES, defaultChunk, id), "")
	afterFour := configLines("4", wordAES, defaultChunk, id)
	afterFour[2] = marker + "\n"
	for _, c := range []badConfig{
		{"the first line", []byte(marker + body)},
		{"the format", withCheck(configLines(marker, wordAES, defaultChunk, id)...)},
		{"the lines after format 4", withCheck(afterFour...)},
		{"the encryption", withCheck(configLines("3", marker, defaultChunk, id)...)},
		{"max-chunk", withCheck(configLines("3", wordAES, marker, id)...)},
		{"the id", withCheck(configLines("3", wordAES, defaultChunk, marker+id)...)},
		{"the check", []byte(body + "check " + marker + "\n")},
	} {
		what := "UnlockKeyed, a marker in " + c.name
		checkRepeatsNothing(t, what, unlockKeyedErr(t, what, c.object, key))
	}
	checkRepeatsNothing(t, "UnlockKeyed, a wrong check", unlockKeyedErr(t, "a wrong check", configObject(wordAES, defaultChunk, goldenID()), key))
	checkRepeatsNothing(t, "UnlockKeyed of G3.object", unlockKeyedErr(t, "G3.object", unhex(t, g3Object), key))
}
