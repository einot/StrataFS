// Clean-room tests of the encrypted sealer's blocks, written from ADR 0062 §3,
// §12, §13 and §14 and ADR 0063 §2, §3 and §4 without sight of the implementation.
//
// They cover the encrypted half of properties 1, 2, 3, 5 and 15 of ADR 0062 §14,
// and properties 6 and 7. Property 4 is in golden_test.go.
package seal_test

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"testing"

	"strata/internal/seal"
)

func bothKeyedSizes(t *testing.T) []sized {
	t.Helper()
	return []sized{
		{keyedSealer(t, "4096", goldenID()), 4096},
		{keyedSealer(t, defaultChunk, goldenID()), 1048576},
	}
}

// checkOpens also checks that Open leaves body as it was.
func checkOpens(t *testing.T, what string, s seal.Sealer, k seal.Kind, name seal.Name, body, plaintext []byte) {
	t.Helper()
	before := bytes.Clone(body)
	got, err := s.Open(k, name, body)
	if err != nil {
		t.Errorf("%s: Open: %v, want the plaintext (ADR 0062 §3)", what, err)
	} else if !bytes.Equal(got, plaintext) {
		t.Errorf("%s: Open gave %d other bytes, want the plaintext of %d (ADR 0062 §3)", what, len(got), len(plaintext))
	}
	if !bytes.Equal(body, before) {
		t.Errorf("%s: Open changed body, want it left alone (ADR 0062 §13, invariant 4)", what)
	}
}

func mustSealKeyed(t *testing.T, s seal.Sealer, k seal.Kind, plaintext []byte) (seal.Name, []byte) {
	t.Helper()
	name, err := s.Name(k, plaintext)
	if err != nil {
		t.Fatalf("Name(%v, %d bytes): %v, want a name (ADR 0062 §13)", k, len(plaintext), err)
	}
	body, err := s.Seal(k, plaintext, name)
	if err != nil {
		t.Fatalf("Seal(%v, %d bytes) under its own name: %v, want a body (ADR 0062 §13)", k, len(plaintext), err)
	}
	return name, body
}

func TestEncryptedRoundTrip(t *testing.T) {
	d := goldenKeys()
	for _, z := range bothKeyedSizes(t) {
		for _, k := range allKinds {
			for _, n := range []int{0, 1, 15, 16, 17, z.limit(k)} {
				what := fmt.Sprintf("max-chunk %d, %v, %d bytes", z.dataLimit, k, n)
				plaintext := pat(n)
				name, body := mustSealKeyed(t, z.s, k, plaintext)
				if want := d.nameOf(k, plaintext); name != want {
					t.Errorf("%s: Name = %x, want %x (ADR 0062 §3)", what, name, want)
				}
				if len(body) != n+keyedExtra {
					t.Errorf("%s: the body has %d bytes, want %d (ADR 0062 §3)", what, len(body), n+keyedExtra)
				}
				if !bytes.Equal(body, d.bodyOf(k, plaintext)) {
					t.Errorf("%s: the body is not the one that this test derives (ADR 0062 §3)", what)
				}
				if int64(len(body)) > z.s.MaxBody(k) {
					t.Errorf("%s: the body has %d bytes, more than MaxBody %d (ADR 0062 §12)", what, len(body), z.s.MaxBody(k))
				}
				checkOpens(t, what, z.s, k, name, body, plaintext)
			}
		}
	}
}

func TestEncryptedMaxBodyOverEveryKind(t *testing.T) {
	for _, c := range []struct {
		maxChunk string
		data     int64
	}{
		{"4096", 4113},
		{defaultChunk, 1048593},
		{"4294966272", 4294966289},
	} {
		s := keyedSealer(t, c.maxChunk, goldenID())
		for i := range 256 {
			var want int64
			switch {
			case i == 1:
				want = c.data
			case i >= 2 && i <= 4:
				want = 65553
			}
			if got := s.MaxBody(seal.Kind(i)); got != want {
				t.Errorf("max-chunk %s: MaxBody(Kind(%d)) = %d, want %d (ADR 0062 §12, §13)", c.maxChunk, i, got, want)
			}
		}
	}
}

// One byte above the limit. The body is sealed right under its true name, so only
// the check of the length can refuse it.
func TestEncryptedAboveTheLimit(t *testing.T) {
	d := goldenKeys()
	for _, z := range bothKeyedSizes(t) {
		for _, k := range allKinds {
			long := pat(z.limit(k) + 1)
			name := d.nameOf(k, long)
			what := fmt.Sprintf("max-chunk %d, %v, %d bytes", z.dataLimit, k, len(long))
			checkNameRefused(t, what, z.s, k, long)
			checkSealRefused(t, what+" (§13, invariant 11)", z.s, k, long, name, mNothing)
			checkOpenRefused(t, what+" (§3, step 1)", z.s, k, name, d.sealAs(k, name, long), mCorrupt)
		}
	}
}

// The least body of version 1 has 17 bytes: the version byte and a tag (ADR 0073 §3). Each
// one here begins with the byte 1, but for those of 0 bytes.
func TestEncryptedBodyShorterThanATag(t *testing.T) {
	d := goldenKeys()
	s := g2Sealer(t)
	for _, k := range allKinds {
		name, body := d.nameOf(k, nil), d.bodyOf(k, nil)
		checkOpenRefused(t, k.String()+", a nil body (§3, step 1)", s, k, name, nil, mCorrupt)
		for n := range keyedExtra {
			checkOpenRefused(t, fmt.Sprintf("%v, a body of %d bytes (§3, step 1)", k, n), s, k, name, bytes.Clone(body[:n]), mCorrupt)
		}
	}
}

// A changed bit of byte 0 gives version 0, which this filesystem cannot hold, or a version that
// strata does not know. The second is damage too, since the rest is that of a sound body (ADR
// 0073 §5). block_version_test.go has the other cases.
func TestEncryptedOpenRefusals(t *testing.T) {
	d := goldenKeys()
	s := g2Sealer(t)
	plaintext := []byte("strata")
	for _, k := range allKinds {
		name, body := d.nameOf(k, plaintext), d.bodyOf(k, plaintext)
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

		checkOpenRefused(t, fmt.Sprintf("%v, another name (§14, property 5)", k), s, k, d.nameOf(k, []byte("another plaintext")), body, mCorrupt)
		oneBit := name
		oneBit[31] ^= 1
		checkOpenRefused(t, fmt.Sprintf("%v, a name with one other bit (§14, property 5)", k), s, k, oneBit, body, mCorrupt)

		for _, as := range allKinds {
			if as == k {
				continue
			}
			what := fmt.Sprintf("a body of %v opened as %v (§14, property 5)", k, as)
			checkOpenRefused(t, what+", under its own name", s, as, name, body, mCorrupt)
			checkOpenRefused(t, what+", under that kind's name", s, as, d.nameOf(as, plaintext), body, mCorrupt)
		}
	}
}

func TestEncryptedOpenOfAWrongArgument(t *testing.T) {
	d := goldenKeys()
	for _, z := range bothKeyedSizes(t) {
		for _, k := range allKinds {
			what := fmt.Sprintf("max-chunk %d, %v, the zero name (§13, invariant 11)", z.dataLimit, k)
			checkOpenRefused(t, what, z.s, k, seal.Name{}, d.bodyOf(k, []byte("strata")), mNothing)
			checkOpenRefused(t, what+", a body sealed under it", z.s, k, seal.Name{}, d.sealAs(k, seal.Name{}, []byte("strata")), mNothing)
			checkOpenRefused(t, what+", a nil body", z.s, k, seal.Name{}, nil, mNothing)
			checkOpenRefused(t, what+", a body too long", z.s, k, seal.Name{}, make([]byte, z.limit(k)+keyedExtra+1), mNothing)
		}
	}
	s := g2Sealer(t)
	name := d.nameOf(seal.KindData, []byte("strata"))
	for _, k := range invalidKinds {
		what := fmt.Sprintf("Kind(%d) (§13, invariant 11)", uint8(k))
		checkOpenRefused(t, what, s, k, name, d.bodyOf(seal.KindData, []byte("strata")), mNothing)
		checkOpenRefused(t, what+", the zero name", s, k, seal.Name{}, d.bodyOf(seal.KindData, []byte("strata")), mNothing)
		checkOpenRefused(t, what+", a nil body", s, k, name, nil, mNothing)
		checkOpenRefused(t, what+", a body too long", s, k, name, make([]byte, 1048576+keyedExtra+1), mNothing)
	}
}

func TestEncryptedSealRefusals(t *testing.T) {
	d := goldenKeys()
	s := g2Sealer(t)
	plaintext := []byte("strata")
	for _, k := range allKinds {
		what := k.String()
		right := d.nameOf(k, plaintext)
		wrong := d.nameOf(k, []byte("another plaintext"))
		checkSealRefused(t, what+", another want (ADR 0063 §2)", s, k, plaintext, wrong, mNameMismatch)
		oneBit := right
		oneBit[31] ^= 1
		checkSealRefused(t, what+", a want with one other bit (ADR 0063 §2)", s, k, plaintext, oneBit, mNameMismatch)
		checkSealRefused(t, what+", the SHA-256 as want (ADR 0063 §2)", s, k, plaintext, plainName(plaintext), mNameMismatch)
		for _, as := range allKinds {
			if as != k {
				checkSealRefused(t, fmt.Sprintf("%s, the name of %v as want (ADR 0063 §2)", what, as), s, k, plaintext, d.nameOf(as, plaintext), mNameMismatch)
			}
		}
		checkSealRefused(t, what+", a zero want (§13, invariant 11)", s, k, plaintext, seal.Name{}, mNothing)

		long := pat(metaLimit + 1)
		if k == seal.KindData {
			long = pat(1048577)
		}
		checkSealRefused(t, what+", too long, another want (§13, invariant 11)", s, k, long, wrong, mNothing)
		checkSealRefused(t, what+", too long, a zero want (§13, invariant 11)", s, k, long, seal.Name{}, mNothing)
	}
	want := d.nameOf(seal.KindData, plaintext)
	for _, k := range invalidKinds {
		what := fmt.Sprintf("Kind(%d)", uint8(k))
		checkNameRefused(t, what, s, k, plaintext)
		checkNameRefused(t, what+", too long", s, k, pat(1048577))
		checkSealRefused(t, what+" (§13, invariant 11)", s, k, plaintext, want, mNothing)
		checkSealRefused(t, what+", a zero want (§13, invariant 11)", s, k, plaintext, seal.Name{}, mNothing)
		checkSealRefused(t, what+", too long (§13, invariant 11)", s, k, pat(1048577), want, mNothing)
	}
}

func TestEncryptedSharesNoMemory(t *testing.T) {
	s := g2Sealer(t)
	for _, k := range allKinds {
		original := pat(1000)
		plaintext := bytes.Clone(original)
		name, body := mustSealKeyed(t, s, k, plaintext)
		sealed := bytes.Clone(body)
		clear(plaintext)
		if !bytes.Equal(body, sealed) {
			t.Errorf("%v: a change of the plaintext after Seal changed the body, want no shared memory (ADR 0062 §14, property 15)", k)
		}

		opened, err := s.Open(k, name, body)
		if err != nil {
			t.Fatalf("%v: Open: %v, want the plaintext (ADR 0062 §3)", k, err)
		}
		grown := append(opened, bytes.Repeat([]byte{0xee}, tagLen)...)
		if len(grown) != 1016 || !bytes.Equal(body, sealed) {
			t.Errorf("%v: an append to the opened plaintext changed body, want no shared memory (ADR 0062 §13, invariant 4)", k)
		}
		clear(body)
		if !bytes.Equal(opened, original) {
			t.Errorf("%v: a change of body after Open changed the plaintext, want no shared memory (ADR 0062 §13, invariant 4)", k)
		}
		copy(body, sealed)
		clear(opened)
		if !bytes.Equal(body, sealed) {
			t.Errorf("%v: a change of the opened plaintext changed body, want no shared memory (ADR 0062 §13, invariant 4)", k)
		}

		plaintext = bytes.Clone(original)
		_, body = mustSealKeyed(t, s, k, plaintext)
		clear(body)
		if !bytes.Equal(plaintext, original) {
			t.Errorf("%v: a change of the body changed the plaintext, want no shared memory (ADR 0062 §13, invariant 3)", k)
		}
	}
}

func TestEncryptedTwoSealersGiveTheSameBytes(t *testing.T) {
	a, b := g2Sealer(t), g2Sealer(t)
	for _, k := range allKinds {
		plaintext := pat(4096)
		nameA, bodyA := mustSealKeyed(t, a, k, plaintext)
		nameB, bodyB := mustSealKeyed(t, b, k, plaintext)
		_, again := mustSealKeyed(t, a, k, plaintext)
		if nameA != nameB || !bytes.Equal(bodyA, bodyB) || !bytes.Equal(bodyA, again) {
			t.Errorf("%v: two sealers, or two calls, give different names or bodies, want equal ones (ADR 0062 §14, property 2)", k)
		}
		checkOpens(t, k.String()+", a body of the other sealer", b, k, nameA, bodyA, plaintext)
	}
}

// Properties 6 and 7 of ADR 0062 §14: neither another kind nor another id gives a
// name or a body again.
func TestEncryptedKindsAndIDsShareNothing(t *testing.T) {
	for _, plaintext := range [][]byte{nil, []byte("strata"), pat(1000)} {
		names := map[seal.Name]string{}
		bodies := map[string]string{}
		for _, id := range [][32]byte{goldenID(), seqID(0x40)} {
			s := keyedSealer(t, defaultChunk, id)
			for _, k := range allKinds {
				what := fmt.Sprintf("%v under the id %x...", k, id[:2])
				name, body := mustSealKeyed(t, s, k, plaintext)
				if other, ok := names[name]; ok {
					t.Errorf("%d bytes have one name as %s and as %s, want two (ADR 0062 §14, properties 6 and 7)", len(plaintext), what, other)
				}
				if other, ok := bodies[string(body)]; ok {
					t.Errorf("%d bytes have one body as %s and as %s, want two (ADR 0062 §14, properties 6 and 7)", len(plaintext), what, other)
				}
				if name == seal.Name(sha256.Sum256(plaintext)) {
					t.Errorf("%d bytes as %s are named by their SHA-256, want a keyed name (ADR 0062 §3)", len(plaintext), what)
				}
				names[name], bodies[string(body)] = what, what
			}
		}
	}
}

func TestEncryptedSealerKeepsNoReferenceToItsObject(t *testing.T) {
	object := unhex(t, g2Object)
	s := mustUnlockKeyed(t, object, newKey(t, goldenKey()))
	clear(object)
	if got, want := s.Config(), (seal.Config{Encrypted: true, Compression: seal.CompressionNone, MaxChunk: 1048576, ID: goldenID()}); got != want {
		t.Errorf("Config() = %+v after the object changed, want %+v (ADR 0062 §13, invariant 13)", got, want)
	}
	_, body := mustSealKeyed(t, s, seal.KindData, []byte("strata"))
	checkHex(t, "G4.P1.data.body after the object changed", body, golden(t, "G4.P1.data.body"))
	checkFsinfoOpens(t, "G7.object after the object changed", s, unhex(t, golden(t, "G7.object")), pat(300))
	checkFsinfoOpens(t, "an fsinfo sealed after the object changed", g2Sealer(t), mustSealFsinfo(t, s, pat(5)), pat(5))
}

// Invariants 8 and 12 of ADR 0062 §13. K is the plaintext too, so that an error
// that repeats its input shows it. As a body, K begins with the byte 0, a regular block, so it
// is damaged. The marker begins with M, which is a block version that strata does not know (ADR
// 0073 §5). So each text is opened behind the byte 1 too, and the longer two then reach the tag.
func TestEncryptedErrorsRepeatNothing(t *testing.T) {
	s := g2Sealer(t)
	d := goldenKeys()
	for _, text := range [][]byte{[]byte(marker), goldenKey(), bytes.Repeat([]byte(marker), 3)} {
		want := mNewer
		if text[0] == 0 {
			want = mCorrupt
		}
		for _, k := range allKinds {
			other := d.nameOf(k, []byte("another plaintext"))
			_, err := s.Open(k, other, text)
			checkRepeatsNothing(t, "Open of bytes that nobody sealed", err)
			checkMatch(t, "Open of bytes that nobody sealed", err, want)
			_, err = s.Open(k, other, append([]byte{1}, text...))
			checkRepeatsNothing(t, "Open of version 1 that nobody sealed", err)
			checkMatch(t, "Open of version 1 that nobody sealed", err, mCorrupt)
			_, err = s.Open(k, other, d.sealAs(k, other, text))
			checkRepeatsNothing(t, "Open of another plaintext with a right tag", err)
			checkMatch(t, "Open of another plaintext with a right tag", err, mCorrupt)
			_, err = s.Seal(k, text, other)
			checkRepeatsNothing(t, "Seal under another want", err)
			checkMatch(t, "Seal under another want", err, mNameMismatch)
		}
		_, err := s.Name(0, text)
		checkRepeatsNothing(t, "Name of an invalid kind", err)
		_, err = s.Name(seal.KindDirent, bytes.Repeat(text, metaLimit/len(text)+1))
		checkRepeatsNothing(t, "Name of a plaintext too long", err)
	}
}
