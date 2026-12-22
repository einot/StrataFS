// Clean-room tests of the encrypted fsinfo object, written from ADR 0062 §5, §13
// and §14 without sight of the implementation.
//
// They cover the encrypted half of property 16 of ADR 0062 §14, and the part of
// property 3 about fsinfo. No test here pins an upper length, which ADR 0067 sets.
package seal_test

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"testing"

	"strata/internal/seal"
)

func g2Header(t *testing.T) []byte {
	t.Helper()
	return keyedHeader(unhex(t, g2Object), goldenID())
}

func TestEncryptedFsinfoRoundTrip(t *testing.T) {
	s := g2Sealer(t)
	d := goldenKeys()
	for _, n := range []int{0, 1, 300} {
		what := fmt.Sprintf("a payload of %d bytes", n)
		object := mustSealFsinfo(t, s, pat(n))
		if len(object) != n+keyedFsinfoLeast {
			t.Errorf("%s: the object has %d bytes, want %d (ADR 0062 §12)", what, len(object), n+keyedFsinfoLeast)
			continue
		}
		if want := d.sealFsinfo(g2Header(t), object[72:104], pat(n)); !bytes.Equal(object, want) {
			t.Errorf("%s: SealFsinfo = %x, want %x, which this test seals with that r (ADR 0062 §5)", what, object, want)
		}
		checkFsinfoOpens(t, what, s, object, pat(n))
	}
}

func TestEncryptedFsinfoDrawsANewRForEachSealing(t *testing.T) {
	s := g2Sealer(t)
	d := goldenKeys()
	header := g2Header(t)
	rs, objects := map[string]bool{}, map[string]bool{}
	for i := range 64 {
		what := fmt.Sprintf("sealing %d", i)
		object := mustSealFsinfo(t, s, pat(5))
		if len(object) != 5+keyedFsinfoLeast {
			t.Fatalf("%s: the object has %d bytes, want %d (ADR 0062 §12)", what, len(object), 5+keyedFsinfoLeast)
		}
		r := object[72:104]
		if bytes.Equal(r, make([]byte, 32)) {
			t.Errorf("%s: r is 32 zero bytes, want a drawn one (ADR 0062 §5)", what)
		}
		if want := d.sealFsinfo(header, r, pat(5)); !bytes.Equal(object, want) {
			t.Errorf("%s = %x, want %x, which this test seals with that r (ADR 0062 §5)", what, object, want)
		}
		checkFsinfoOpens(t, what, s, object, pat(5))
		rs[string(r)], objects[string(object)] = true, true
	}
	if len(rs) != 64 || len(objects) != 64 {
		t.Errorf("64 sealings gave %d values of r and %d objects, want 64 of each (ADR 0062 §5)", len(rs), len(objects))
	}
}

func TestEncryptedFsinfoEveryBit(t *testing.T) {
	s := g2Sealer(t)
	sealed := goldenKeys().sealFsinfo(g2Header(t), span(0xc0, 32), pat(5))
	checkFsinfoOpens(t, "the object before a change", s, sealed, pat(5))
	for i := range sealed {
		for bit := range 8 {
			object := bytes.Clone(sealed)
			object[i] ^= 1 << bit
			what := fmt.Sprintf("bit %d of byte %d changed", bit, i)
			switch {
			case i < 4: // magic
				checkFsinfoRefused(t, what, s, object, mCorrupt)
			case i < 6: // format
				checkFsinfoOtherFormat(t, what, s, object, uint64(binary.BigEndian.Uint16(object[4:6])))
			case i == 7: // reserved
				checkFsinfoRefused(t, what, s, object, mCorrupt)
			case i < 72: // encryption, id and config
				checkFsinfoRefused(t, what, s, object, mCorrupt|mOtherConfig)
			default: // r, ciphertext and tag
				checkFsinfoRefused(t, what, s, object, mCorrupt)
			}
		}
	}
}

// An object below the least length is damaged, whatever format it names.
func TestEncryptedFsinfoBelowTheLeastLength(t *testing.T) {
	s := g2Sealer(t)
	g7 := unhex(t, golden(t, "G7.object"))
	other := bytes.Clone(g7)
	putFormat(other, 4)
	checkFsinfoRefused(t, "a nil object", s, nil, mCorrupt)
	for n := range keyedFsinfoLeast {
		checkFsinfoRefused(t, fmt.Sprintf("the first %d bytes of G7.object", n), s, bytes.Clone(g7[:n]), mCorrupt)
		checkFsinfoRefused(t, fmt.Sprintf("the first %d bytes of an object of format 4", n), s, bytes.Clone(other[:n]), mCorrupt)
	}
	checkFsinfoOtherFormat(t, "120 bytes of an object of format 4", s, bytes.Clone(other[:keyedFsinfoLeast]), 4)

	empty := goldenKeys().sealFsinfo(g2Header(t), span(0xc0, 32), nil)
	checkFsinfoOpens(t, "an empty payload", s, empty, nil)
	checkFsinfoRefused(t, "an empty payload, one byte cut", s, empty[:keyedFsinfoLeast-1], mCorrupt)
}

func TestEncryptedFsinfoCutOrLonger(t *testing.T) {
	s := g2Sealer(t)
	g7 := unhex(t, golden(t, "G7.object"))
	for n := keyedFsinfoLeast; n < len(g7); n++ {
		checkFsinfoRefused(t, fmt.Sprintf("G7.object cut to %d bytes", n), s, bytes.Clone(g7[:n]), mCorrupt)
	}
	for _, object := range [][]byte{g7, mustSealFsinfo(t, s, nil)} {
		for _, extra := range []int{1, 16, 32} {
			longer := append(bytes.Clone(object), make([]byte, extra)...)
			checkFsinfoRefused(t, fmt.Sprintf("an object of %d bytes with %d added", len(object), extra), s, longer, mCorrupt)
		}
	}
}

// The first part that fails decides the error. The tag is right for the altered
// header in each case, so it is never the reason.
func TestEncryptedFsinfoOrderOfTheChecks(t *testing.T) {
	s := g2Sealer(t)
	d := goldenKeys()
	altered := func(change func(header []byte)) []byte {
		header := g2Header(t)
		change(header)
		return d.sealFsinfo(header, span(0xc0, 32), pat(300))
	}
	checkFsinfoOpens(t, "a header that is not altered", s, altered(func([]byte) {}), pat(300))

	for _, format := range []uint16{0, 4, 0x0103} {
		object := altered(func(h []byte) { putFormat(h, format) })
		checkFsinfoOtherFormat(t, fmt.Sprintf("format %d", format), s, object, uint64(format))
	}
	checkFsinfoOtherFormat(t, "format 4 with a wrong id", s, altered(func(h []byte) {
		putFormat(h, 4)
		h[8] ^= 1
	}), 4)
	checkFsinfoOtherFormat(t, "format 4 with byte 7 set", s, altered(func(h []byte) {
		putFormat(h, 4)
		h[7] = 1
	}), 4)
	checkFsinfoRefused(t, "a wrong magic with format 4", s, altered(func(h []byte) {
		h[0] ^= 1
		putFormat(h, 4)
	}), mCorrupt)
	checkFsinfoRefused(t, "byte 7 set", s, altered(func(h []byte) { h[7] = 1 }), mCorrupt)
	checkFsinfoRefused(t, "byte 7 set with a wrong id", s, altered(func(h []byte) {
		h[7] = 1
		h[8] ^= 1
	}), mCorrupt)
	checkFsinfoRefused(t, "byte 7 set with encryption 1", s, altered(func(h []byte) {
		h[6] = 1
		h[7] = 1
	}), mCorrupt)
	for _, encryption := range []byte{0, 1, 3} {
		object := altered(func(h []byte) { h[6] = encryption })
		checkFsinfoRefused(t, fmt.Sprintf("encryption byte %d", encryption), s, object, mCorrupt|mOtherConfig)
	}
	checkFsinfoRefused(t, "a wrong id", s, altered(func(h []byte) { h[39] ^= 1 }), mCorrupt|mOtherConfig)
	checkFsinfoRefused(t, "a wrong config", s, altered(func(h []byte) { h[71] ^= 1 }), mCorrupt|mOtherConfig)
}

func TestEncryptedFsinfoOfAnotherConfiguration(t *testing.T) {
	s := g2Sealer(t)
	for _, c := range []struct {
		name  string
		other seal.Sealer
	}{
		{"the same key and id with another max-chunk", keyedSealer(t, "4096", goldenID())},
		{"id2", keyedSealer(t, defaultChunk, seqID(0x40))},
	} {
		object := mustSealFsinfo(t, c.other, pat(300))
		checkFsinfoOpens(t, "under its own sealer, "+c.name, c.other, object, pat(300))
		checkFsinfoRefused(t, "an fsinfo of "+c.name, s, object, mCorrupt|mOtherConfig)
	}

	plain := g3Sealer(t)
	checkFsinfoRefused(t, "G8.object given to an encrypted sealer", s, unhex(t, g8Object), mCorrupt|mOtherConfig)
	checkFsinfoRefused(t, "a plain fsinfo of 120 bytes given to an encrypted sealer", s, mustSealFsinfo(t, plain, pat(16)), mCorrupt|mOtherConfig)
	checkFsinfoRefused(t, "G7.object given to a plain sealer", plain, unhex(t, golden(t, "G7.object")), mCorrupt|mOtherConfig)
}

func TestEncryptedFsinfoSharesNoMemory(t *testing.T) {
	s := g2Sealer(t)
	payload := pat(300)
	object := mustSealFsinfo(t, s, payload)
	sealed := bytes.Clone(object)
	clear(payload)
	if !bytes.Equal(object, sealed) {
		t.Error("a change of the payload after SealFsinfo changed the object, want no shared memory (ADR 0062 §13, invariant 13)")
	}
	payload = pat(300)
	object = mustSealFsinfo(t, s, payload)
	sealed = bytes.Clone(object)

	opened, err := s.OpenFsinfo(object)
	if err != nil {
		t.Fatalf("OpenFsinfo of a new object: %v, want the payload (ADR 0062 §5)", err)
	}
	grown := append(opened, bytes.Repeat([]byte{0xee}, 32)...)
	if len(grown) != 332 || !bytes.Equal(object, sealed) {
		t.Error("OpenFsinfo, or an append to its result, changed the object, want no shared memory (ADR 0062 §13, invariant 13)")
	}
	clear(object)
	if !bytes.Equal(opened, pat(300)) {
		t.Error("a change of the object after OpenFsinfo changed the payload, want no shared memory (ADR 0062 §13, invariant 13)")
	}
	if !bytes.Equal(payload, pat(300)) {
		t.Error("a change of the object changed the payload given to SealFsinfo, want no shared memory (ADR 0062 §13, invariant 13)")
	}
}

func TestEncryptedFsinfoErrorsRepeatNothing(t *testing.T) {
	s := g2Sealer(t)
	for _, c := range []struct {
		name   string
		offset int
		format uint16
	}{
		{"the ciphertext", 104, 3},
		{"the ciphertext, with format 4", 104, 4},
		{"r", 72, 3},
		{"the id", 8, 3},
		{"the config", 40, 3},
		{"the magic and what follows", 0, 3},
	} {
		object := unhex(t, golden(t, "G7.object"))
		putFormat(object, c.format)
		copy(object[c.offset:], marker)
		what := "OpenFsinfo, a marker in " + c.name
		err := openFsinfoErr(t, what, s, object)
		checkRepeatsNothing(t, what, err)
		if err != nil {
			checkShowsNoKey(t, what, err.Error())
		}
	}
}
