// Clean-room tests of the plain fsinfo object, written from ADR 0062 §5, §13 and
// §14 without sight of the implementation.
//
// They cover the plain half of property 16 of ADR 0062 §14, and the part of
// property 3 about fsinfo. No test here pins an upper length, which ADR 0067 sets.
package seal_test

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"testing"

	"strata/internal/seal"
)

func checkFsinfoOpens(t *testing.T, what string, s seal.Sealer, object, payload []byte) {
	t.Helper()
	got, err := s.OpenFsinfo(object)
	if err != nil {
		t.Errorf("%s: OpenFsinfo: %v, want the payload (ADR 0062 §5)", what, err)
	} else if !bytes.Equal(got, payload) {
		t.Errorf("%s: OpenFsinfo = %x, want the payload %x (ADR 0062 §5)", what, got, payload)
	}
}

// openFsinfoErr returns the error of OpenFsinfo, and checks the nil beside it.
func openFsinfoErr(t *testing.T, what string, s seal.Sealer, object []byte) error {
	t.Helper()
	payload, err := s.OpenFsinfo(object)
	if err != nil && payload != nil {
		t.Errorf("%s: OpenFsinfo gave %d bytes beside an error, want nil (ADR 0062 §13, invariant 14)", what, len(payload))
	}
	return err
}

func checkFsinfoRefused(t *testing.T, what string, s seal.Sealer, object []byte, want match) {
	t.Helper()
	checkMatch(t, what+": OpenFsinfo (§5)", openFsinfoErr(t, what, s, object), want)
}

func checkFsinfoOtherFormat(t *testing.T, what string, s seal.Sealer, object []byte, format uint64) {
	t.Helper()
	checkUnknownFormat(t, what+": OpenFsinfo (§5)", openFsinfoErr(t, what, s, object), format)
}

func TestFsinfoGolden(t *testing.T) {
	s := g3Sealer(t)
	golden := unhex(t, g8Object)
	if len(golden) != g8Len {
		t.Errorf("G8.object has %d bytes, want G8.len %d (ADR 0062 §14)", len(golden), g8Len)
	}
	if got := mustSealFsinfo(t, s, pat(300)); !bytes.Equal(got, golden) {
		t.Errorf("SealFsinfo(F) = %x, want G8.object %x (ADR 0062 §14)", got, golden)
	}
	checkFsinfoOpens(t, "G8.object", s, golden, pat(300))
}

func TestFsinfoRoundTrip(t *testing.T) {
	s := g3Sealer(t)
	for _, n := range []int{0, 1, 300} {
		what := fmt.Sprintf("a payload of %d bytes", n)
		object := mustSealFsinfo(t, s, pat(n))
		if len(object) != n+fsinfoLeast {
			t.Errorf("%s: the object has %d bytes, want %d (ADR 0062 §12)", what, len(object), n+fsinfoLeast)
		}
		checkFsinfoOpens(t, what, s, object, pat(n))
	}
	if fromNil, fromEmpty := mustSealFsinfo(t, s, nil), mustSealFsinfo(t, s, []byte{}); !bytes.Equal(fromNil, fromEmpty) {
		t.Errorf("SealFsinfo gives %x for nil and %x for an empty payload, want equal objects (ADR 0062 §5)", fromNil, fromEmpty)
	}
}

func TestFsinfoEveryBit(t *testing.T) {
	s := g3Sealer(t)
	golden := mustSealFsinfo(t, s, pat(5))
	if len(golden) != 109 {
		t.Fatalf("an fsinfo with a payload of 5 bytes has %d bytes, want 109 (ADR 0062 §12)", len(golden))
	}
	for i := range golden {
		for bit := range 8 {
			object := bytes.Clone(golden)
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
			default: // payload and digest
				checkFsinfoRefused(t, what, s, object, mCorrupt)
			}
		}
	}
}

// An object below the least length is damaged, whatever format it names.
func TestFsinfoBelowTheLeastLength(t *testing.T) {
	s := g3Sealer(t)
	golden := unhex(t, g8Object)
	other := bytes.Clone(golden)
	putFormat(other, 4)
	checkFsinfoRefused(t, "a nil object", s, nil, mCorrupt)
	for n := range fsinfoLeast {
		checkFsinfoRefused(t, fmt.Sprintf("the first %d bytes of G8.object", n), s, bytes.Clone(golden[:n]), mCorrupt)
		checkFsinfoRefused(t, fmt.Sprintf("the first %d bytes of an object of format 4", n), s, bytes.Clone(other[:n]), mCorrupt)
	}
	checkFsinfoOtherFormat(t, "104 bytes of an object of format 4", s, bytes.Clone(other[:fsinfoLeast]), 4)
}

func TestFsinfoCutOrLonger(t *testing.T) {
	s := g3Sealer(t)
	golden := unhex(t, g8Object)
	for n := fsinfoLeast; n < len(golden); n++ {
		checkFsinfoRefused(t, fmt.Sprintf("G8.object cut to %d bytes", n), s, bytes.Clone(golden[:n]), mCorrupt)
	}
	for _, object := range [][]byte{golden, mustSealFsinfo(t, s, nil)} {
		for _, extra := range []int{1, 32} {
			longer := append(bytes.Clone(object), make([]byte, extra)...)
			checkFsinfoRefused(t, fmt.Sprintf("an object of %d bytes with %d added", len(object), extra), s, longer, mCorrupt)
		}
	}
}

// The first part that fails decides the error. The digest is right in each case,
// so it is never the reason.
func TestFsinfoOrderOfTheChecks(t *testing.T) {
	s := g3Sealer(t)
	altered := func(change func(object []byte)) []byte {
		object := unhex(t, g8Object)
		change(object)
		fixDigest(object)
		return object
	}
	for _, format := range []uint16{0, 4, 0x0103} {
		object := altered(func(o []byte) { putFormat(o, format) })
		checkFsinfoOtherFormat(t, fmt.Sprintf("format %d", format), s, object, uint64(format))
	}
	checkFsinfoOtherFormat(t, "format 4 with a wrong id", s, altered(func(o []byte) {
		putFormat(o, 4)
		o[8] ^= 1
	}), 4)
	checkFsinfoOtherFormat(t, "format 4 with byte 7 set", s, altered(func(o []byte) {
		putFormat(o, 4)
		o[7] = 1
	}), 4)
	checkFsinfoRefused(t, "a wrong magic with format 4", s, altered(func(o []byte) {
		o[0] ^= 1
		putFormat(o, 4)
	}), mCorrupt)
	checkFsinfoRefused(t, "byte 7 set with a wrong id", s, altered(func(o []byte) {
		o[7] = 1
		o[8] ^= 1
	}), mCorrupt)
	checkFsinfoRefused(t, "byte 7 set with encryption 2", s, altered(func(o []byte) {
		o[6] = 2
		o[7] = 1
	}), mCorrupt)
}

func TestFsinfoOfAnotherConfiguration(t *testing.T) {
	s := g3Sealer(t)
	for _, c := range []badConfig{
		{"another id", configObject(wordNone, defaultChunk, seqID(0x40))},
		{"the same id and another max-chunk", configObject(wordNone, "4096", goldenID())},
	} {
		other := mustUnlock(t, c.object)
		object := mustSealFsinfo(t, other, pat(300))
		checkFsinfoOpens(t, "under its own sealer, "+c.name, other, object, pat(300))
		checkFsinfoRefused(t, "an fsinfo of "+c.name, s, object, mCorrupt|mOtherConfig)
	}
	for _, encryption := range []byte{0, 2, 3} {
		object := unhex(t, g8Object)
		object[6] = encryption
		fixDigest(object)
		checkFsinfoRefused(t, fmt.Sprintf("encryption byte %d with a right digest", encryption), s, object, mCorrupt|mOtherConfig)
	}
}

func TestFsinfoSharesNoMemory(t *testing.T) {
	s := g3Sealer(t)
	golden := unhex(t, g8Object)

	payload := pat(300)
	object := mustSealFsinfo(t, s, payload)
	clear(payload)
	if !bytes.Equal(object, golden) {
		t.Error("a change of the payload after SealFsinfo changed the object, want no shared memory (ADR 0062 §13, invariant 13)")
	}

	opened, err := s.OpenFsinfo(object)
	if err != nil {
		t.Fatalf("OpenFsinfo of G8.object: %v, want F (ADR 0062 §14)", err)
	}
	grown := append(opened, bytes.Repeat([]byte{0xee}, 32)...)
	if len(grown) != 332 || !bytes.Equal(object, golden) {
		t.Error("an append to the opened payload changed the object, want no shared memory (ADR 0062 §13, invariant 13)")
	}
	clear(object)
	if !bytes.Equal(opened, pat(300)) {
		t.Error("a change of the object after OpenFsinfo changed the payload, want no shared memory (ADR 0062 §13, invariant 13)")
	}
}

func TestFsinfoErrorsRepeatNothing(t *testing.T) {
	s := g3Sealer(t)
	for _, c := range []struct {
		name   string
		offset int
		format uint16
	}{
		{"the payload", 72, 3},
		{"the payload, with format 4", 72, 4},
		{"the id", 8, 3},
		{"the config", 40, 3},
		{"the magic and what follows", 0, 3},
	} {
		object := unhex(t, g8Object)
		putFormat(object, c.format)
		copy(object[c.offset:], marker)
		checkRepeatsNothing(t, "OpenFsinfo, a marker in "+c.name, openFsinfoErr(t, c.name, s, object))
	}
}
