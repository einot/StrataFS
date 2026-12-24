package fsinfo_test

// Tests 9 and 10 of ADR 0067 §13: First and Next, which make the fsinfo of a new
// filesystem and of each later point (§6, §8, §12).

import (
	"fmt"
	"math"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"strata/internal/fsinfo"
	"strata/internal/inode"
)

// aPoint is a sound Point after this epoch.
func aPoint(last uint64) fsinfo.Point {
	var p fsinfo.Point
	p.LastEpoch = last
	p.Time = 77
	p.Change = 12
	p.Writer = id(0x10)
	p.Attempt = id(0x30)
	p.Label = "host/2"
	p.Active = fileRecord(4096)
	return p
}

func mustNext(t *testing.T, what string, base *fsinfo.Info, p fsinfo.Point) *fsinfo.Info {
	t.Helper()
	next, err := base.Next(p)
	if err != nil || next == nil {
		t.Fatalf("%s: Next = %v, %v, want an Info and nil (ADR 0067 §8)", what, next, err)
	}
	return next
}

func mustFirst(t *testing.T, what string, p fsinfo.Point) *fsinfo.Info {
	t.Helper()
	first, err := fsinfo.First(p)
	if err != nil || first == nil {
		t.Fatalf("%s: First = %v, %v, want an Info and nil (ADR 0067 §12)", what, first, err)
	}
	return first
}

// wantNextInvalid checks that Next refuses base or p. The error is ErrInvalid itself
// and wraps nothing, so that a fault of the caller never matches ErrDamaged,
// inode.ErrInvalid, inode.ErrDamaged or seal.ErrNewer.
func wantNextInvalid(t *testing.T, what string, base *fsinfo.Info, p fsinfo.Point) {
	t.Helper()
	next, err := base.Next(p)
	if err != fsinfo.ErrInvalid {
		t.Errorf("%s: Next = %v, want ErrInvalid itself (ADR 0067 §12)", what, err)
	}
	if err != nil && next != nil {
		t.Errorf("%s: Next gives an Info beside the error %v, want nil (ADR 0067 §12)", what, err)
	}
}

// wantFirstInvalid checks that First refuses p. The error is ErrInvalid itself, for
// the reason that wantNextInvalid gives.
func wantFirstInvalid(t *testing.T, what string, p fsinfo.Point) {
	t.Helper()
	first, err := fsinfo.First(p)
	if err != fsinfo.ErrInvalid {
		t.Errorf("%s: First = %v, want ErrInvalid itself (ADR 0067 §12)", what, err)
	}
	if err != nil && first != nil {
		t.Errorf("%s: First gives an Info beside the error %v, want nil (ADR 0067 §12)", what, err)
	}
}

// wantStorable checks that Encode takes i, that Decode gives it back, and its length.
func wantStorable(t *testing.T, what string, i *fsinfo.Info) {
	t.Helper()
	p, err := i.Encode()
	if err != nil {
		t.Errorf("%s: Encode = %v, want nil (ADR 0067 §12)", what, err)
		return
	}
	if want := 644 + 272*len(i.Retained); len(p) != want {
		t.Errorf("%s: Encode gives %d bytes, want %d (ADR 0067 §4)", what, len(p), want)
	}
	wantDecode(t, what, p, i)
}

// TestFirst covers "What the first fsinfo holds" in ADR 0067 §6, and that First
// ignores LastEpoch (§12).
func TestFirst(t *testing.T) {
	for _, last := range []uint64{0, 1, 41, maxEpoch, math.MaxUint64} {
		what := fmt.Sprintf("LastEpoch %d", last)
		p := aPoint(last)
		p.Change = 1
		var want fsinfo.Info
		want.Level = 1
		want.Epoch = 1
		want.Time = p.Time
		want.Change = 1
		want.Window = 86_400
		want.Keep = 16
		want.Writer = p.Writer
		want.Attempt = p.Attempt
		want.Label = p.Label
		want.Active = p.Active
		got := mustFirst(t, what, p)
		wantInfo(t, what+": First (ADR 0067 §6)", got, &want)
		wantStorable(t, what, got)
	}
}

// TestFirstChange covers that First stores Change as it is (ADR 0067 §12).
func TestFirstChange(t *testing.T) {
	for _, change := range []uint64{1, 12, math.MaxInt64} {
		what := fmt.Sprintf("change %d", change)
		p := aPoint(0)
		p.Change = change
		got := mustFirst(t, what, p)
		if got.Change != change {
			t.Errorf("%s: First gives change %d, want it as it is (ADR 0067 §12)", what, got.Change)
		}
		wantStorable(t, what, got)
	}
}

// TestNext covers every field of one step (ADR 0067 §8). W and K are not those of a
// new filesystem, and one root leaves.
func TestNext(t *testing.T) {
	base := anInfo(9, 8, 6, 2)
	base.Window = 7200
	base.Keep = 3
	copy(base.Snapshots[:], randomBytes(rand.New(rand.NewPCG(67, 90)), 256))
	wantStorable(t, "the base", base)

	p := aPoint(20)
	want := cloneInfo(base)
	want.Epoch = 21
	want.Time = p.Time
	want.Change = 12
	want.Writer = p.Writer
	want.Attempt = p.Attempt
	want.Label = p.Label
	want.Active = p.Active
	want.Retained = []fsinfo.Root{
		{Epoch: 9, Time: base.Time, File: base.Active},
		base.Retained[0],
		base.Retained[1],
	}
	got := mustNext(t, "one step", base, p)
	wantInfo(t, "one step: Next (ADR 0067 §8)", got, want)
	wantStorable(t, "one step", got)
}

// TestNextEpoch covers the epoch in ADR 0067 §8 and §12: one above the higher of
// LastEpoch and that of the base, and at most 2^63 - 1.
func TestNextEpoch(t *testing.T) {
	base := anInfo(9, 8)
	for _, last := range []uint64{9, 10, 1000, maxEpoch - 1} {
		what := fmt.Sprintf("LastEpoch %d", last)
		got := mustNext(t, what, base, aPoint(last))
		if got.Epoch != last+1 {
			t.Errorf("%s: Next gives epoch %d, want %d (ADR 0067 §8)", what, got.Epoch, last+1)
		}
		wantStorable(t, what, got)
	}
	for _, last := range []uint64{maxEpoch, maxEpoch + 1, math.MaxUint64} {
		wantNextInvalid(t, fmt.Sprintf("LastEpoch %d", last), base, aPoint(last))
	}

	// The base was read or written, so its epoch always counts.
	for _, last := range []uint64{0, 1, 8} {
		what := fmt.Sprintf("LastEpoch %d and a base of epoch 9", last)
		got := mustNext(t, what, base, aPoint(last))
		if got.Epoch != 10 {
			t.Errorf("%s: Next gives epoch %d, want 10 (ADR 0067 §8, §12)", what, got.Epoch)
		}
		wantStorable(t, what, got)
	}
	for _, last := range []uint64{0, maxEpoch - 1, maxEpoch, math.MaxUint64} {
		wantNextInvalid(t, fmt.Sprintf("LastEpoch %d and a base of the largest epoch", last), anInfo(maxEpoch, 8), aPoint(last))
	}
}

// TestNextChange covers "change never falls" in ADR 0067 §4 and §8.
func TestNextChange(t *testing.T) {
	base := anInfo(9, 8)
	for _, tc := range []struct{ mount, want uint64 }{
		{0, 9}, {1, 9}, {8, 9}, {9, 9}, {10, 10}, {math.MaxInt64, math.MaxInt64},
	} {
		p := aPoint(9)
		p.Change = tc.mount
		if got := mustNext(t, "a counter", base, p); got.Change != tc.want {
			t.Errorf("a base with change 9 and a mount with %d: Next gives %d, want %d (ADR 0067 §8)", tc.mount, got.Change, tc.want)
		}
	}
}

// TestNextKeepsLevelAndSnapshots covers test 9 of ADR 0067 §13.
func TestNextKeepsLevelAndSnapshots(t *testing.T) {
	info := mustFirst(t, "the first", aPoint(0))
	copy(info.Snapshots[:], randomBytes(rand.New(rand.NewPCG(67, 91)), 256))
	want := info.Snapshots
	for i := range 20 {
		info = mustNext(t, fmt.Sprintf("call %d", i+1), info, aPoint(info.Epoch))
		if info.Level != 1 || info.Snapshots != want {
			t.Fatalf("after %d calls of Next: level %d, and the same reference: %v, want 1 and true (ADR 0067 §5, §8)", i+1, info.Level,
				info.Snapshots == want)
		}
	}
	wantStorable(t, "after 20 calls", info)
}

// TestNextOverManyPoints covers test 10 of ADR 0067 §13. It makes 70 points and not
// 40, so that roots leave with keep 64 too.
func TestNextOverManyPoints(t *testing.T) {
	for _, keep := range []int{1, 16, 64} {
		t.Run(fmt.Sprintf("keep %d", keep), func(t *testing.T) {
			rng := rand.New(rand.NewPCG(67, uint64(keep)))
			info := mustFirst(t, "the first", aPoint(0))
			info.Keep = keep
			change := info.Change
			var past []fsinfo.Root // every earlier root, the newest first
			for i := range 70 {
				what := fmt.Sprintf("point %d", i+1)
				p := aPoint(info.Epoch + rng.Uint64N(3))
				p.Time = rng.Int64() - rng.Int64()
				p.Change = 1 + rng.Uint64N(1000)
				p.Active = fileRecord(uint64(i))
				past = slices.Insert(past, 0, fsinfo.Root{Epoch: info.Epoch, Time: info.Time, File: info.Active})
				change = max(change, p.Change)

				info = mustNext(t, what, info, p)
				if info.Epoch != p.LastEpoch+1 {
					t.Errorf("%s: epoch %d, want %d (ADR 0067 §8)", what, info.Epoch, p.LastEpoch+1)
				}
				if want := past[:min(len(past), keep)]; !slices.Equal(info.Retained, want) {
					t.Errorf("%s: the retained roots are\n%+v, want\n%+v (ADR 0067 §4, §8)", what, info.Retained, want)
				}
				if info.Change != change {
					t.Errorf("%s: change %d, want %d (ADR 0067 §8)", what, info.Change, change)
				}
				if info.Keep != keep || info.Window != 86_400 {
					t.Errorf("%s: keep %d and window %d, want %d and 86400 (ADR 0067 §8)", what, info.Keep, info.Window, keep)
				}
				wantStorable(t, what, info)
				if t.Failed() {
					return
				}
			}
		})
	}
}

// TestNextSharesNoMemory covers that a base stays what it is: a mount holds it beside
// the attempt (ADR 0067 §8), and nobody may change it (§12). The Retained of the base
// has room for more roots, so that an append in place would show.
func TestNextSharesNoMemory(t *testing.T) {
	for _, keep := range []int{3, 16} {
		what := fmt.Sprintf("keep %d", keep)
		base := anInfo(9, 8, 6, 2)
		base.Keep = keep
		base.Retained = slices.Grow(base.Retained, 64)
		before := cloneInfo(base)

		p, q := aPoint(9), aPoint(30)
		q.Active = fileRecord(5)
		a := mustNext(t, what, base, p)
		wantInfo(t, what+": the base after one Next", base, before)
		aBefore := cloneInfo(a)
		b := mustNext(t, what, base, q)
		wantInfo(t, what+": the base after two Nexts", base, before)
		wantInfo(t, what+": the first result after a second Next of the same base", a, aBefore)

		bBefore := cloneInfo(b)
		for i := range a.Retained {
			a.Retained[i] = fsinfo.Root{Epoch: 99}
		}
		_ = append(a.Retained, fsinfo.Root{Epoch: 98})
		wantInfo(t, what+": the base after a change of a result", base, before)
		wantInfo(t, what+": a result after a change of the other", b, bBefore)
		for i := range base.Retained {
			base.Retained[i] = fsinfo.Root{Epoch: 97}
		}
		wantInfo(t, what+": a result after a change of the base", b, bBefore)
	}
}

// TestPointLabel covers the label in ADR 0067 §12. Each byte outside 0x20 to 0x7e
// becomes one "?", and then the first 64 bytes are kept. So a label that the format
// allows stays as it is.
func TestPointLabel(t *testing.T) {
	base := anInfo(9, 8)
	for _, label := range []string{
		"", "host/1", " ", "~", "?", "a host with spaces/123", strings.Repeat("a", 63), strings.Repeat("b", 64),
	} {
		p := aPoint(9)
		p.Label = label
		if got := mustFirst(t, "a label", p); got.Label != label {
			t.Errorf("First with the label %q gives %q, want it unchanged (ADR 0067 §12)", label, got.Label)
		}
		if got := mustNext(t, "a label", base, p); got.Label != label {
			t.Errorf("Next with the label %q gives %q, want it unchanged (ADR 0067 §12)", label, got.Label)
		}
	}
	for _, tc := range []struct{ given, want string }{
		{"\x00", "?"},
		{"\x1f", "?"},
		{"\x7f", "?"},
		{"a\nb", "a?b"},
		{"host/1\x00", "host/1?"},
		{"\xff\xfe", "??"},
		{"h\u00f6st/1", "h??st/1"},
		{strings.Repeat("\u00f6", 40), strings.Repeat("?", 64)},
		{strings.Repeat("a", 63) + "\u00f6", strings.Repeat("a", 63) + "?"},
		{strings.Repeat("a", 65), strings.Repeat("a", 64)},
		{strings.Repeat("a", 1000), strings.Repeat("a", 64)},
		{strings.Repeat("b", 64) + "tail", strings.Repeat("b", 64)},
		{strings.Repeat("\x01", 100) + "host", strings.Repeat("?", 64)},
	} {
		p := aPoint(9)
		p.Label = tc.given
		first, next := mustFirst(t, "a label", p), mustNext(t, "a label", base, p)
		if first.Label != tc.want {
			t.Errorf("First with the label %q gives %q, want %q (ADR 0067 §12)", tc.given, first.Label, tc.want)
		}
		if next.Label != tc.want {
			t.Errorf("Next with the label %q gives %q, want %q (ADR 0067 §12)", tc.given, next.Label, tc.want)
		}
		wantStorable(t, fmt.Sprintf("First with the label %q", tc.given), first)
		wantStorable(t, fmt.Sprintf("Next with the label %q", tc.given), next)
	}
}

// TestInvalidPoints covers that First and Next return ErrInvalid in place of an Info
// that Encode refuses (ADR 0067 §12), for a wrong Point and for a wrong base.
func TestInvalidPoints(t *testing.T) {
	for _, tc := range []struct {
		what   string
		change func(p *fsinfo.Point)
	}{
		{"a zero writer", func(p *fsinfo.Point) { p.Writer = fsinfo.ID{} }},
		{"a zero attempt", func(p *fsinfo.Point) { p.Attempt = fsinfo.ID{} }},
		{"change 2^63", func(p *fsinfo.Point) { p.Change = 1 << 63 }},
		{"the zero active root", func(p *fsinfo.Point) { p.Active = inode.FileRecord{} }},
		{"an active root of 0 inodes", func(p *fsinfo.Point) { p.Active.Inodes = 0 }},
	} {
		p := aPoint(9)
		tc.change(&p)
		wantFirstInvalid(t, tc.what, p)
		wantNextInvalid(t, tc.what, anInfo(9, 8), p)
	}

	// Next takes the higher of two counters, so only First refuses 0.
	p := aPoint(9)
	p.Change = 0
	wantFirstInvalid(t, "change 0", p)

	for _, tc := range []struct {
		what   string
		change func(base *fsinfo.Info)
	}{
		{"a base of keep 0", func(base *fsinfo.Info) { base.Keep, base.Retained = 0, nil }},
		{"a base of keep -1", func(base *fsinfo.Info) { base.Keep = -1 }},
		{"a base of keep -1 without retained roots", func(base *fsinfo.Info) { base.Keep, base.Retained = -1, nil }},
		{"a base of window 3599", func(base *fsinfo.Info) { base.Window = 3599 }},
		{"a base with the zero active root", func(base *fsinfo.Info) { base.Active = inode.FileRecord{} }},
		{"a base with a sound active root and a version", func(base *fsinfo.Info) { base.ActiveVersion = 1 }},
	} {
		base := anInfo(9, 8)
		tc.change(base)
		wantNextInvalid(t, tc.what, base, aPoint(9))
	}
}
