package fsinfo_test

// Test 11 of ADR 0067 §13: Judge, against the table of §8.

import (
	"fmt"
	"math"
	"testing"

	"strata/internal/fsinfo"
)

// verdictRow is one row of the table of ADR 0067 §8. The rows that give no verdict are
// not here, since the caller then does not call Judge (§12).
type verdictRow struct {
	fits    func(got, base, attempt *fsinfo.Info, writer fsinfo.ID) bool
	verdict fsinfo.Verdict
}

// sameAttempt says that both are there and have one writer and one attempt.
func sameAttempt(a, b *fsinfo.Info) bool {
	return a != nil && b != nil && a.Writer == b.Writer && a.Attempt == b.Attempt
}

// verdictTable is that table. The first row that fits decides.
var verdictTable = []verdictRow{
	{func(got, base, _ *fsinfo.Info, _ fsinfo.ID) bool { return got == nil && base != nil }, fsinfo.Theirs},
	{func(got, _, _ *fsinfo.Info, _ fsinfo.ID) bool { return got == nil }, fsinfo.Unchanged},
	{func(got, _, _ *fsinfo.Info, _ fsinfo.ID) bool { return got.Level > 1 }, fsinfo.Theirs},
	{func(got, _, attempt *fsinfo.Info, _ fsinfo.ID) bool { return sameAttempt(got, attempt) }, fsinfo.Ours},
	{func(got, base, _ *fsinfo.Info, _ fsinfo.ID) bool { return sameAttempt(got, base) }, fsinfo.Unchanged},
	{func(got, base, _ *fsinfo.Info, _ fsinfo.ID) bool { return base != nil && got.Epoch < base.Epoch }, fsinfo.Older},
	{func(got, base, _ *fsinfo.Info, writer fsinfo.ID) bool {
		return base != nil && got.Writer == writer && got.Epoch > base.Epoch
	}, fsinfo.Earlier},
	{func(_, _, _ *fsinfo.Info, _ fsinfo.ID) bool { return true }, fsinfo.Theirs},
}

func wantedVerdict(got, base, attempt *fsinfo.Info, writer fsinfo.ID) fsinfo.Verdict {
	for _, row := range verdictTable {
		if row.fits(got, base, attempt, writer) {
			return row.verdict
		}
	}
	panic("the last row fits everything")
}

// The writers and attempts of these tests.
var (
	mine         = id(0x10)
	other        = id(0x20)
	third        = id(0x30)
	thisAttempt  = id(0x40)
	baseAttempt  = id(0x50)
	otherAttempt = id(0x60)
)

// read is a sound Info with these three.
func read(writer, attempt fsinfo.ID, epoch uint64) *fsinfo.Info {
	i := anInfo(epoch)
	i.Writer = writer
	i.Attempt = attempt
	return i
}

func say(i *fsinfo.Info) string {
	if i == nil {
		return "nil"
	}
	return fmt.Sprintf("{level %d, epoch %d, writer %x, attempt %x}", i.Level, i.Epoch, i.Writer[:1], i.Attempt[:1])
}

func TestJudgeEveryCombination(t *testing.T) {
	bases := []*fsinfo.Info{nil}
	for _, writer := range []fsinfo.ID{mine, other} {
		for _, attempt := range []fsinfo.ID{baseAttempt, thisAttempt} {
			bases = append(bases, read(writer, attempt, 10))
		}
	}
	// An attempt has the mount's writer, and an epoch above the base's.
	attempts := []*fsinfo.Info{nil, read(mine, thisAttempt, 11), read(mine, thisAttempt, 13)}
	gots := []*fsinfo.Info{nil}
	for _, level := range []uint32{1, 2, math.MaxUint32} {
		for _, writer := range []fsinfo.ID{mine, other, third} {
			for _, attempt := range []fsinfo.ID{thisAttempt, baseAttempt, otherAttempt} {
				for _, epoch := range []uint64{1, 9, 10, 11, 12, 13, 14, maxEpoch} {
					got := read(writer, attempt, epoch)
					got.Level = level
					gots = append(gots, got)
				}
			}
		}
	}

	seen := make(map[fsinfo.Verdict]int)
	for _, base := range bases {
		for _, attempt := range attempts {
			for _, got := range gots {
				want := wantedVerdict(got, base, attempt, mine)
				seen[want]++
				if v := fsinfo.Judge(got, base, attempt, mine); v != want {
					t.Errorf("Judge of %s with the base %s and the attempt %s = %d, want %d (ADR 0067 §8)", say(got), say(base), say(attempt), v, want)
				}
			}
		}
	}
	for _, v := range []fsinfo.Verdict{fsinfo.Ours, fsinfo.Unchanged, fsinfo.Earlier, fsinfo.Older, fsinfo.Theirs} {
		if seen[v] == 0 {
			t.Errorf("no combination gives the verdict %d: this test then shows too little", v)
		}
	}
}

// TestJudge has cases whose verdicts are typed from ADR 0067 §8, and not computed.
func TestJudge(t *testing.T) {
	base := read(mine, baseAttempt, 10)
	loaded := read(other, baseAttempt, 10) // the base of a mount that wrote nothing yet
	attempt := read(mine, thisAttempt, 11)
	raised := func(i *fsinfo.Info) *fsinfo.Info {
		i.Level = 2
		return i
	}
	newerRoot := raised(read(other, otherAttempt, 12))
	newerRoot.Active, newerRoot.ActiveVersion = fsinfo.Info{}.Active, 1

	for _, tc := range []struct {
		what               string
		got, base, attempt *fsinfo.Info
		want               fsinfo.Verdict
	}{
		{"no object, and a base", nil, base, attempt, fsinfo.Theirs},
		{"no object, in an idle read", nil, base, nil, fsinfo.Theirs},
		{"no object, in a creation", nil, nil, attempt, fsinfo.Unchanged},
		{"the attempt", read(mine, thisAttempt, 11), base, attempt, fsinfo.Ours},
		{"the attempt of a creation", read(mine, thisAttempt, 1), nil, read(mine, thisAttempt, 1), fsinfo.Ours},
		{"the base", read(mine, baseAttempt, 10), base, attempt, fsinfo.Unchanged},
		{"the base of another writer", read(other, baseAttempt, 10), loaded, attempt, fsinfo.Unchanged},
		{"the base, in an idle read", read(other, baseAttempt, 10), loaded, nil, fsinfo.Unchanged},
		{"an old fsinfo of another writer", read(other, otherAttempt, 9), base, attempt, fsinfo.Older},
		{"an old fsinfo of this mount", read(mine, otherAttempt, 9), base, attempt, fsinfo.Older},
		{"an earlier attempt that landed late (#141)", read(mine, otherAttempt, 11), base, read(mine, thisAttempt, 12), fsinfo.Earlier},
		{"an earlier attempt, on a base of another writer", read(mine, otherAttempt, 11), loaded, read(mine, thisAttempt, 12), fsinfo.Earlier},
		{"an earlier attempt, with none open", read(mine, otherAttempt, 11), base, nil, fsinfo.Earlier},
		{"another writer above the base", read(other, otherAttempt, 11), base, attempt, fsinfo.Theirs},
		{"another writer at the epoch of the base", read(other, otherAttempt, 10), base, attempt, fsinfo.Theirs},
		{"this writer at the epoch of the base, and another attempt", read(mine, otherAttempt, 10), base, attempt, fsinfo.Theirs},
		{"the attempt's bytes, and another writer", read(other, thisAttempt, 11), base, attempt, fsinfo.Theirs},
		{"another creation", read(other, otherAttempt, 1), nil, read(mine, thisAttempt, 1), fsinfo.Theirs},
		{"a higher level above the base", raised(read(other, otherAttempt, 11)), base, attempt, fsinfo.Theirs},
		{"a higher level below the base", raised(read(other, otherAttempt, 9)), base, attempt, fsinfo.Theirs},
		{"a higher level with the attempt", raised(read(mine, thisAttempt, 11)), base, attempt, fsinfo.Theirs},
		{"a higher level with the base", raised(read(mine, baseAttempt, 10)), base, attempt, fsinfo.Theirs},
		{"a higher level in a creation", raised(read(other, otherAttempt, 1)), nil, read(mine, thisAttempt, 1), fsinfo.Theirs},
		{"a higher level with a newer active root", newerRoot, base, attempt, fsinfo.Theirs},
	} {
		if got := fsinfo.Judge(tc.got, tc.base, tc.attempt, mine); got != tc.want {
			t.Errorf("%s: Judge = %d, want %d (ADR 0067 §8)", tc.what, got, tc.want)
		}
	}
}
