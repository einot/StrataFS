// Clean-room tests of the largest fsinfo object, written from ADR 0067 §4, §12 and
// §13 (test 14) and ADR 0062 §5 without sight of the implementation.
//
// The least length is in fsinfo_test.go for a plain filesystem.
package seal_test

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"slices"
	"testing"

	"strata/internal/seal"
)

// cap67Most is the largest length of an fsinfo object (ADR 0067 §4). It is typed
// here, so that a wrong seal.MaxFsinfoObject cannot make these tests agree with it.
const cap67Most = 65536

// cap67Mode is a filesystem of one mode.
type cap67Mode struct {
	name   string
	sealer seal.Sealer
	extra  int // what the envelope adds to a payload (ADR 0062 §12)

	// build makes a right object of a payload of any length without strata, so
	// also one that SealFsinfo must refuse.
	build func(payload []byte) []byte
}

func cap67Modes(t *testing.T) []cap67Mode {
	t.Helper()
	id := goldenID()
	sum := sha256.Sum256(unhex(t, g3Object))
	plain := slices.Concat([]byte("SFSI\x00\x03\x01\x00"), id[:], sum[:])
	keyed := keyedHeader(unhex(t, g2Object), id)
	return []cap67Mode{
		{"plain", g3Sealer(t), fsinfoLeast, func(payload []byte) []byte {
			digest := sha256.Sum256(slices.Concat(plain, payload))
			return slices.Concat(plain, payload, digest[:])
		}},
		{"encrypted", g2Sealer(t), keyedFsinfoLeast, func(payload []byte) []byte {
			return goldenKeys().sealFsinfo(keyed, span(0xc0, 32), payload)
		}},
	}
}

// cap67Opens is checkFsinfoOpens without the bytes in its report, which are too many
// here.
func cap67Opens(t *testing.T, what string, s seal.Sealer, object, payload []byte) {
	t.Helper()
	got, err := s.OpenFsinfo(object)
	if err != nil {
		t.Errorf("%s: OpenFsinfo of %d bytes: %v, want the payload (ADR 0067 §4)", what, len(object), err)
	} else if !bytes.Equal(got, payload) {
		t.Errorf("%s: OpenFsinfo gave %d bytes, want the payload of %d bytes unchanged (ADR 0062 §5)", what, len(got), len(payload))
	}
}

func TestFsinfoNames(t *testing.T) {
	if seal.FsinfoObjectKey != "fsinfo" {
		t.Errorf("FsinfoObjectKey = %q, want %q (ADR 0067 §12)", seal.FsinfoObjectKey, "fsinfo")
	}
	if seal.MaxFsinfoObject != cap67Most {
		t.Errorf("MaxFsinfoObject = %d, want %d (ADR 0067 §4, §12)", seal.MaxFsinfoObject, cap67Most)
	}
}

// Test 14 of ADR 0067 §13, at the limit: the largest payload is accepted in both
// directions.
func TestFsinfoOfTheLargestLength(t *testing.T) {
	for _, m := range cap67Modes(t) {
		t.Run(m.name, func(t *testing.T) {
			payload := pat(cap67Most - m.extra)
			object := mustSealFsinfo(t, m.sealer, payload)
			if len(object) != cap67Most {
				t.Errorf("SealFsinfo of %d bytes gave %d bytes, want %d (ADR 0062 §12)", len(payload), len(object), cap67Most)
			}
			cap67Opens(t, "the largest object that strata made", m.sealer, object, payload)
			cap67Opens(t, "the largest object that this test made", m.sealer, m.build(payload), payload)
		})
	}
}

// Test 14 of ADR 0067 §13, above the limit: SealFsinfo refuses the payload as a fault
// of the caller, so the error says nothing about the bucket (ADR 0062 §13, invariant
// 11).
func TestSealFsinfoAboveTheLimit(t *testing.T) {
	for _, m := range cap67Modes(t) {
		t.Run(m.name, func(t *testing.T) {
			most := cap67Most - m.extra
			for _, n := range []int{most + 1, cap67Most, cap67Most + 1, 1 << 20} {
				what := fmt.Sprintf("SealFsinfo of %d bytes, where %d are the most (ADR 0067 §12)", n, most)
				object, err := m.sealer.SealFsinfo(pat(n))
				checkMatch(t, what, err, mNothing)
				if object != nil {
					t.Errorf("%s: gave %d bytes, want nil (ADR 0062 §13, invariant 14)", what, len(object))
				}
			}
		})
	}
}

// Test 14 of ADR 0067 §13, above the limit: OpenFsinfo refuses the object before it
// looks at any byte. So the error is ErrCorrupt alone, also where a later check would
// give another one, and where every later check would pass.
func TestOpenFsinfoAboveTheLimit(t *testing.T) {
	for _, m := range cap67Modes(t) {
		t.Run(m.name, func(t *testing.T) {
			most := cap67Most - m.extra
			altered := func(n int, change func(object []byte)) []byte {
				object := m.build(pat(n))
				change(object)
				return object
			}
			format4 := func(object []byte) { putFormat(object, 4) }
			otherID := func(object []byte) { object[8] ^= 1 }

			// With one byte less, the later checks give their own errors. So the
			// refusals below come from the length.
			checkFsinfoOtherFormat(t, "65,536 bytes of format 4", m.sealer, altered(most, format4), 4)
			checkFsinfoRefused(t, "65,536 bytes with another id", m.sealer, altered(most, otherID), mCorrupt|mOtherConfig)

			for _, c := range []struct {
				name   string
				object []byte
			}{
				{"a right object with a payload of one byte too many", m.build(pat(most + 1))},
				{"the largest right object with a byte added", append(m.build(pat(most)), 0)},
				{"an object of format 4", altered(most+1, format4)},
				{"an object with another id", altered(most+1, otherID)},
				{"rubbish", pat(cap67Most + 1)},
				{"zeros", make([]byte, cap67Most+1)},
			} {
				if len(c.object) != cap67Most+1 {
					t.Fatalf("setup: %s has %d bytes, want %d", c.name, len(c.object), cap67Most+1)
				}
				checkFsinfoRefused(t, "65,537 bytes, "+c.name, m.sealer, c.object, mCorrupt)
			}
			checkFsinfoRefused(t, "1 MiB of payload, right", m.sealer, m.build(pat(1<<20)), mCorrupt)
			checkFsinfoRefused(t, "1 MiB of payload, of format 4", m.sealer, altered(1<<20, format4), mCorrupt)
		})
	}
}
