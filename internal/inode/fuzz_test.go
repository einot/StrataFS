package inode_test

// Test 13 of ADR 0065 §15: Judge and DecodeHandle on any bytes. The checks run
// as fuzz targets, and Judge also in a plain test with a fixed random seed.

import (
	"bytes"
	"errors"
	"math/rand/v2"
	"testing"

	"strata/internal/inode"
	"strata/internal/vfs"
)

// checkJudge checks what holds for any record, and returns its state.
func checkJudge(t *testing.T, c inode.Codec, n inode.Number, raw inode.Raw) inode.State {
	t.Helper()
	given := raw
	state, record, err := c.Judge(n, &given)
	if given != raw {
		t.Fatalf("Judge as record %d changed the bytes: %s", n, diff(given, raw))
	}
	if n > inode.MaxNumber {
		if state != 0 || !errors.Is(err, inode.ErrInvalid) {
			t.Fatalf("Judge as record %d = %v, %v, want the zero State and ErrInvalid (ADR 0065 §12)\n% x", n, state, err, raw)
		}
		return state
	}
	if free := raw == (inode.Raw{}); free != (state == inode.StateFree) {
		t.Fatalf("Judge as record %d = %v, %v, want Free exactly for 256 zero bytes (ADR 0065 §2)\n% x", n, state, err, raw)
	}
	version := versionIn(raw)
	if newer := version != 0; newer != (state == inode.StateNewer) {
		t.Fatalf("Judge as record %d = %v, %v, want Newer exactly for a version that is not 0, and it is %d (ADR 0067 §3)\n% x", n, state,
			err, version, raw)
	}

	switch state {
	case inode.StateFree:
		if err != nil {
			t.Fatalf("Judge of a free record %d has the error %v, want nil (ADR 0065 §12)", n, err)
		}
	case inode.StateUsed:
		if err != nil || n == 0 {
			t.Fatalf("Judge as record %d = Used, %v, want nil, and never Used for record 0 (ADR 0065 §2)\n% x", n, err, raw)
		}
		if got, err := c.Change(n, &given, record); err != nil || got != raw {
			t.Fatalf("Change of record %d to its own Record: error %v, %s, want the same bytes (ADR 0065 §15)\n% x", n, err,
				diff(got, raw), raw)
		}
		var free inode.Raw
		if got, err := c.Allocate(n, &free, record); err != nil || got != raw {
			t.Fatalf("Allocate of record %d from what Judge gave: error %v, %s, want the same bytes (ADR 0065 §2)\n% x", n, err,
				diff(got, raw), raw)
		}
	case inode.StateDamaged:
		var re *inode.RecordError
		if !errors.As(err, &re) || !errors.Is(err, inode.ErrDamaged) {
			t.Fatalf("Judge as record %d = Damaged, %v, want a *RecordError that matches ErrDamaged (ADR 0065 §12)\n% x", n, err, raw)
		}
		if re.Number != n || re.Rule < inode.RuleZero || re.Rule > inode.RuleDirectory || (re.Rule == inode.RuleZero) != (n == 0) {
			t.Fatalf("Judge as record %d blames rule %v of record %d, want a rule of ADR 0065 §2 and this number\n% x", n, re.Rule,
				re.Number, raw)
		}
		if n != 0 {
			wantIllegal(t, "a damaged record", c, allocate, n, raw, record, true)
			wantIllegal(t, "a damaged record", c, change, n, raw, record, true)
		}
		if n > inode.Root {
			wantIllegal(t, "a damaged record", c, release, n, raw, record, true)
		}
	case inode.StateNewer:
		wantNewer(t, c, "a newer record", n, raw, version)
		if n != 0 {
			wantIllegalNewer(t, "a newer record", c, allocate, n, raw, record, version)
			wantIllegalNewer(t, "a newer record", c, change, n, raw, record, version)
		}
		if n > inode.Root {
			wantIllegalNewer(t, "a newer record", c, release, n, raw, record, version)
		}
	default:
		t.Fatalf("Judge as record %d = %v, %v, want Free, Used, Damaged or Newer (ADR 0065 §12, ADR 0067 §12)\n% x", n, state, err, raw)
	}
	return state
}

func FuzzJudge(f *testing.F) {
	for _, v := range append(vectors(), emptyFile()) {
		f.Add(uint64(v.number), v.raw[:])
		newer := with(v.raw, ofVersion(1))
		f.Add(uint64(v.number), newer[:])
	}
	f.Add(uint64(5), make([]byte, inode.Size))
	f.Add(uint64(inode.MaxNumber)+1, make([]byte, inode.Size))
	c := newCodec(f)
	f.Fuzz(func(t *testing.T, n uint64, b []byte) {
		// A shorter input stands for a record that ends with zeros.
		var raw inode.Raw
		copy(raw[:], b)
		checkJudge(t, c, inode.Number(n), raw)
	})
}

// TestJudgeOfChangedRecords flips and overwrites bytes of sound records.
func TestJudgeOfChangedRecords(t *testing.T) {
	c := newCodec(t)
	rng := rand.New(rand.NewPCG(65, 13))
	sound := append(vectors(), emptyFile())
	others := []inode.Number{0, 1, 2, 3, 5, 700, inode.MaxNumber, inode.MaxNumber + 1}
	seen := make(map[inode.State]int)
	const rounds = 40_000
	for range rounds {
		v := sound[rng.IntN(len(sound))]
		n, raw := v.number, v.raw
		if rng.IntN(4) == 0 {
			n = others[rng.IntN(len(others))]
		}
		switch rng.IntN(4) {
		case 0:
			for range 1 + rng.IntN(3) {
				raw[rng.IntN(len(raw))] ^= 1 << rng.IntN(8)
			}
		case 1:
			from := rng.IntN(len(raw))
			to := min(from+1+rng.IntN(8), len(raw))
			for i := from; i < to; i++ {
				raw[i] = byte(rng.Uint32())
			}
		case 2:
			// Another record's bytes, as after a torn write.
			from := rng.IntN(len(raw))
			copy(raw[from:], sound[rng.IntN(len(sound))].raw[from:])
		case 3:
			// Zeros up to some byte, and one time in four in the whole record.
			to := rng.IntN(len(raw))
			if rng.IntN(4) == 0 {
				to = len(raw)
			}
			clear(raw[:to])
		}
		seen[checkJudge(t, c, n, raw)]++
		if t.Failed() {
			return
		}
	}
	for _, state := range []inode.State{inode.StateFree, inode.StateUsed, inode.StateDamaged} {
		if seen[state] < rounds/100 {
			t.Errorf("%d of %d changed records were %v, want at least %d: this test then shows too little", seen[state], rounds, state,
				rounds/100)
		}
	}
	// Few changes reach the 4 bits of the version: about 200 of the 40,000.
	if seen[inode.StateNewer] < rounds/400 {
		t.Errorf("%d of %d changed records were Newer, want at least %d: this test then shows too little", seen[inode.StateNewer], rounds,
			rounds/400)
	}
}

func FuzzDecodeHandle(f *testing.F) {
	for _, v := range handleVectors() {
		f.Add([]byte(v.handle))
	}
	f.Add([]byte(nil))
	f.Add(make([]byte, 17))
	f.Add(bytes.Repeat([]byte{1}, 16))
	f.Fuzz(func(t *testing.T, b []byte) {
		given := bytes.Clone(b)
		n, generation, ok := inode.DecodeHandle(vfs.Handle(given))
		if !bytes.Equal(given, b) {
			t.Fatalf("DecodeHandle changed the handle % x into % x", b, given)
		}
		if want := len(b) == 17 && b[0] == 1; ok != want {
			t.Fatalf("DecodeHandle(% x) gives %v, want %v (ADR 0065 §5)", b, ok, want)
		}
		if ok && !bytes.Equal(inode.EncodeHandle(n, generation), b) {
			t.Fatalf("EncodeHandle(%d, %#x) = % x, want the handle % x that was decoded (ADR 0065 §5)", n, generation,
				[]byte(inode.EncodeHandle(n, generation)), b)
		}
	})
}
