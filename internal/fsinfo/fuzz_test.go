package fsinfo_test

// Test 12 of ADR 0067 §13: Decode on any bytes. The checks run as a fuzz target, and
// in a plain test with a fixed random seed. The rules on memory are 1 and 2 of ADR
// 0063 §5, which ADR 0067 §4 keeps.

import (
	"bytes"
	"errors"
	"math"
	"math/rand/v2"
	"reflect"
	"runtime"
	"testing"

	"strata/internal/fsinfo"
	"strata/internal/inode"
	"strata/internal/seal"
)

// outcome is what Decode made of a payload.
type outcome int

const (
	soundKnown  outcome = iota // of a level that this release knows
	soundHigher                // of a higher level
	isDamaged
	isNewer
	outcomes
)

func (o outcome) String() string {
	return [...]string{"sound at level 1", "sound at a higher level", "damaged", "refused for a newer record"}[o]
}

// memoryBound is the bound of ADR 0063 §5, rule 2, for a payload of n bytes.
func memoryBound(n int) uint64 { return 8*uint64(n) + 4096 }

// decodedSize is the memory of an Info, with its slice, its string and their headers.
func decodedSize(i *fsinfo.Info) uint64 {
	return uint64(reflect.TypeFor[fsinfo.Info]().Size()) + uint64(len(i.Label)) +
		uint64(cap(i.Retained))*uint64(reflect.TypeFor[fsinfo.Root]().Size())
}

// checkPayload checks what holds for any bytes, and says what Decode made of them.
func checkPayload(t *testing.T, payload []byte) outcome {
	t.Helper()
	given := bytes.Clone(payload)
	level, levelErr := fsinfo.PayloadLevel(given)
	i, err := fsinfo.Decode(given)
	if !bytes.Equal(given, payload) {
		t.Fatalf("Decode or PayloadLevel changed the payload\n% x", payload)
	}
	if levelErr != nil && !errors.Is(err, fsinfo.ErrDamaged) {
		t.Fatalf("PayloadLevel = %v, and Decode = %v, want ErrDamaged from both (ADR 0067 §4)\n% x", levelErr, err, payload)
	}
	if levelErr != nil && level != 0 {
		t.Fatalf("PayloadLevel gives %d beside the error %v, want 0 (ADR 0067 §12)\n% x", level, levelErr, payload)
	}
	if err != nil {
		if i != nil {
			t.Fatalf("Decode gives an Info beside the error %v, want nil (ADR 0067 §12)\n% x", err, payload)
		}
		var ve *inode.VersionError
		damaged, newer := errors.Is(err, fsinfo.ErrDamaged), errors.As(err, &ve)
		if damaged == newer || newer != errors.Is(err, seal.ErrNewer) {
			t.Fatalf("Decode = %v, want damage or an *inode.VersionError, and not both (ADR 0067 §3, §12)\n% x", err, payload)
		}
		if damaged {
			return isDamaged
		}
		if level > fsinfo.KnownLevel {
			t.Fatalf("Decode of level %d = %v, want no *VersionError above level 1 (ADR 0067 §4)\n% x", level, err, payload)
		}
		return isNewer
	}

	if i.Level != level {
		t.Fatalf("Decode gives level %d, and PayloadLevel %d\n% x", i.Level, level, payload)
	}
	if size, bound := decodedSize(i), memoryBound(len(payload)); size >= bound {
		t.Fatalf("a payload of %d bytes decodes into %d, want less than %d (ADR 0067 §4)\n% x", len(payload), size, bound, payload)
	}
	back, err := i.Encode()
	if err != nil && back != nil {
		t.Fatalf("Encode gives %d bytes beside the error %v, want a nil slice (ADR 0067 §12)\n% x", len(back), err, payload)
	}
	if level > fsinfo.KnownLevel {
		// It is ErrInvalid itself and wraps nothing, so that a fault of the caller never
		// matches ErrDamaged, inode.ErrInvalid, inode.ErrDamaged or seal.ErrNewer.
		if err != fsinfo.ErrInvalid {
			t.Fatalf("Encode of level %d = %v, want ErrInvalid itself (ADR 0067 §12)\n% x", level, err, payload)
		}
		if i.Reservation != (fsinfo.Reservation{}) {
			t.Fatalf("Decode of level %d gives the reservation %+v, want none above level 1 (ADR 0067 §4)\n% x", level, i.Reservation, payload)
		}
		return soundHigher
	}
	if err != nil || !bytes.Equal(back, payload) {
		t.Fatalf("Encode after Decode = %v, and gives\n% x, want the same bytes\n% x (ADR 0067 §4)", err, back, payload)
	}
	return soundKnown
}

// hostileCounts are payloads whose counts say more than there is.
func hostileCounts() [][]byte {
	none, one := aPayload(9), aPayload(9, 8)
	count := func(base []byte, keep, retained uint64) []byte {
		return with(base, put(offKeep, 1, keep), put(offRetained, 1, retained))
	}
	return [][]byte{
		count(none, 64, 64),
		count(none, 255, 255),
		count(none, 1, 255),
		count(one, 64, 64),
		count(one, 255, 255),
		atLevel(count(none, 64, 64), 2, nil),
		atLevel(count(none, 255, 255), 2, nil),
		atLevel(count(one, 64, 64), math.MaxUint32, []byte{1, 2, 3}),
		with(none, put(offLabelLen, 1, 255)),
		reservedWith(count(none, 64, 64), reservationRaw(id(0xc0), 2)),
	}
}

func FuzzDecode(f *testing.F) {
	f.Add(vectorV1())
	f.Add(vectorV2())
	f.Add(vectorV7())
	f.Add(atLevel(vectorV7(), 2, nil))
	f.Add(reservedWith(aPayload(9), reservationRaw(id(0xc0), math.MinInt64)))
	f.Add(reservedWith(aPayload(9), reservationRaw(fsinfo.ID{}, 2)))
	f.Add(reservedWith(aPayload(9), nil))
	f.Add(aPayload(9))
	f.Add(aPayload(9, 8, 6, 2))
	f.Add([]byte(nil))
	f.Add(make([]byte, offRoots))
	for _, p := range hostileCounts() {
		f.Add(p)
	}
	f.Fuzz(func(t *testing.T, payload []byte) {
		checkPayload(t, payload)
	})
}

// TestDecodeOfChangedPayloads makes the checks of FuzzDecode on sound payloads with
// changes.
func TestDecodeOfChangedPayloads(t *testing.T) {
	rng := rand.New(rand.NewPCG(67, 12))
	bases := [][]byte{vectorV1(), vectorV2(), vectorV7(), aPayload(9, 8, 6, 2)}
	levels := []uint64{0, 1, 1, 2, 3, math.MaxUint32}
	var seen [outcomes]int
	const rounds = 20_000
	for range rounds {
		p := bytes.Clone(bases[rng.IntN(len(bases))])
		switch rng.IntN(7) {
		case 0:
			for range 1 + rng.IntN(3) {
				p[rng.IntN(len(p))] ^= 1 << rng.IntN(8)
			}
		case 1:
			from := rng.IntN(len(p))
			copy(p[from:], randomBytes(rng, 1+rng.IntN(8)))
		case 2:
			p = p[:rng.IntN(len(p))]
		case 3:
			p = append(p, randomBytes(rng, 1+rng.IntN(300))...)
		case 4:
			// keep, retained, labelLen or reservation.
			p[offKeep+rng.IntN(4)] = byte(rng.IntN(80))
		case 5:
			off := offActive
			if rng.IntN(2) == 0 {
				off = rootAt(0) + rootRecord
			}
			newer(off, uint8(rng.IntN(16)), nil)(p)
		case 6:
			put(offLevel, 4, levels[rng.IntN(len(levels))])(p)
		}
		seen[checkPayload(t, p)]++
	}
	for o, n := range seen {
		if n < rounds/100 {
			t.Errorf("%d of %d changed payloads were %v, want at least %d: this test then shows too little", n, rounds, outcome(o),
				rounds/100)
		}
	}
}

// TestDecodeOfHostileCounts covers rule 1 of ADR 0063 §5: a count is compared with the
// bytes that are left before it decides an allocation. 64 roots take more memory than
// the bound for 644 bytes. The least of some runs is taken, since the test process can
// allocate in between.
func TestDecodeOfHostileCounts(t *testing.T) {
	for n, p := range hostileCounts() {
		wantDamaged(t, "a hostile count", p)
		least := uint64(math.MaxUint64)
		for range 10 {
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			_, err := fsinfo.Decode(p)
			runtime.ReadMemStats(&after)
			runtime.KeepAlive(err)
			least = min(least, after.TotalAlloc-before.TotalAlloc)
		}
		if bound := memoryBound(len(p)); least >= bound {
			t.Errorf("payload %d: Decode of %d bytes with a hostile count allocates %d bytes, want less than %d (ADR 0063 §5)", n, len(p),
				least, bound)
		}
	}
}

// TestDecodeMemory covers rule 2 of ADR 0063 §5 for the largest payload of level 1,
// and for a higher level with many bytes that Decode skips.
func TestDecodeMemory(t *testing.T) {
	roots := with(aPayload(100, descending(99, 64)...), put(offKeep, 1, 64))
	largest := reservedWith(roots, reservationRaw(id(0xc0), 2))
	if len(largest) != 18_076 {
		t.Fatalf("the largest payload of this test has %d bytes, want 18076 (ADR 0067 §4)", len(largest))
	}
	if got := checkPayload(t, largest); got != soundKnown {
		t.Errorf("the largest payload is %v, want %v (ADR 0067 §4)", got, soundKnown)
	}
	added := atLevel(largest, 2, make([]byte, 47_340))
	if got := checkPayload(t, added); got != soundHigher {
		t.Errorf("the largest payload with 47,340 added bytes is %v, want %v (ADR 0067 §4)", got, soundHigher)
	}
}
