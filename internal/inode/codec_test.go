package inode_test

// Tests 5, 6, 7 and 8 of ADR 0065 §15: the fields that hold any value, the
// verifier, the steps of a record's life, and the arguments that they refuse.

import (
	"errors"
	"fmt"
	"math"
	"reflect"
	"strings"
	"testing"

	"strata/internal/fsm"
	"strata/internal/inode"
	"strata/internal/seal"
	"strata/internal/tree"
	"strata/internal/vfs"
)

// step is one of the three steps of ADR 0065 §6. Release ignores the Record.
type step struct {
	name string
	run  func(c inode.Codec, n inode.Number, before *inode.Raw, r inode.Record) (inode.Raw, error)
}

var (
	allocate = step{"Allocate", inode.Codec.Allocate}
	change   = step{"Change", inode.Codec.Change}
	release  = step{"Release", func(c inode.Codec, n inode.Number, before *inode.Raw, _ inode.Record) (inode.Raw, error) {
		return c.Release(n, before)
	}}
)

// try runs a step on a copy of before, and checks that the step leaves it alone.
func try(t *testing.T, what string, c inode.Codec, s step, n inode.Number, before inode.Raw, r inode.Record) (inode.Raw, error) {
	t.Helper()
	given := before
	got, err := s.run(c, n, &given, r)
	if given != before {
		t.Errorf("%s: %s of number %d changed before: %s", what, s.name, n, diff(given, before))
	}
	return got, err
}

// wantDone checks that a step succeeds and gives these bytes.
func wantDone(t *testing.T, what string, c inode.Codec, s step, n inode.Number, before inode.Raw, r inode.Record, want inode.Raw) {
	t.Helper()
	got, err := try(t, what, c, s, n, before, r)
	if err != nil {
		t.Errorf("%s: %s of number %d = %v, want nil (ADR 0065 §6, §12)", what, s.name, n, err)
		return
	}
	if got != want {
		t.Errorf("%s: %s of number %d: %s (ADR 0065 §2)", what, s.name, n, diff(got, want))
	}
}

// wantInvalid checks that a step refuses an argument: ErrInvalid, which is
// neither an illegal step nor damage, and the zero Raw.
func wantInvalid(t *testing.T, what string, c inode.Codec, s step, n inode.Number, before inode.Raw, r inode.Record) {
	t.Helper()
	got, err := try(t, what, c, s, n, before, r)
	if !errors.Is(err, inode.ErrInvalid) || errors.Is(err, fsm.ErrIllegal) || errors.Is(err, inode.ErrDamaged) {
		t.Errorf("%s: %s of number %d = %v, want ErrInvalid, and neither fsm.ErrIllegal nor ErrDamaged (ADR 0065 §12)", what,
			s.name, n, err)
	}
	if got != (inode.Raw{}) {
		t.Errorf("%s: %s of number %d gives a Raw that is not zero beside the error %v (ADR 0065 §12)", what, s.name, n, err)
	}
}

// wantIllegal checks that a step is refused by the table: fsm.ErrIllegal, with
// ErrDamaged exactly if before is damaged, and the zero Raw.
func wantIllegal(t *testing.T, what string, c inode.Codec, s step, n inode.Number, before inode.Raw, r inode.Record, damaged bool) {
	t.Helper()
	got, err := try(t, what, c, s, n, before, r)
	if !errors.Is(err, fsm.ErrIllegal) || errors.Is(err, inode.ErrDamaged) != damaged {
		t.Errorf("%s: %s of number %d = %v, want an error that matches fsm.ErrIllegal, and ErrDamaged: %v (ADR 0065 §6, §12)", what,
			s.name, n, err, damaged)
	}
	if got != (inode.Raw{}) {
		t.Errorf("%s: %s of number %d gives a Raw that is not zero beside the error %v (ADR 0065 §12)", what, s.name, n, err)
	}
}

// TestFieldsOfAnyValue covers test 5 of ADR 0065 §15.
func TestFieldsOfAnyValue(t *testing.T) {
	c := newCodec(t)
	ids := []uint64{0, math.MaxUint32}
	minTime := int64(math.MinInt64)
	times := []uint64{uint64(minTime), math.MaxInt64, 0, math.MaxUint64}
	for _, v := range vectors() {
		for _, f := range []struct {
			what   string
			off    int
			size   int
			values []uint64
			put    func(*inode.Record, uint64)
		}{
			{"uid", offUID, 4, ids, func(r *inode.Record, v uint64) { r.UID = uint32(v) }},
			{"gid", offGID, 4, ids, func(r *inode.Record, v uint64) { r.GID = uint32(v) }},
			{"atime", offATime, 8, times, func(r *inode.Record, v uint64) { r.ATime = int64(v) }},
			{"mtime", offMTime, 8, times, func(r *inode.Record, v uint64) { r.MTime = int64(v) }},
			{"ctime", offCTime, 8, times, func(r *inode.Record, v uint64) { r.CTime = int64(v) }},
			{"btime", offBTime, 8, times, func(r *inode.Record, v uint64) { r.BTime = int64(v) }},
		} {
			for _, value := range f.values {
				record := v.record
				f.put(&record, value)
				what := fmt.Sprintf("%s, with %s %#x", v.what, f.what, value)
				wantBothWays(t, c, what, v.number, with(v.raw, set(f.off, f.size, value)), record)
			}
		}
	}
}

// TestVerifier covers test 6 of ADR 0065 §15.
func TestVerifier(t *testing.T) {
	c := newCodec(t)
	never := emptyFile()
	wantBothWays(t, c, never.what, never.number, never.raw, never.record)

	zeros := never.record
	zeros.Exclusive = true
	marked := with(never.raw, set(offMark, 1, 1))
	wantBothWays(t, c, "a verifier of zeros", never.number, marked, zeros)

	for _, v := range []vector{
		{"a file with a verifier", never.number, vectorR3().raw, vectorR3().record},
		{"a file with a verifier of zeros", never.number, marked, zeros},
		{"a file that has no verifier", never.number, never.raw, never.record},
	} {
		cleared := v.record
		cleared.ClearVerifier()
		if cleared != never.record {
			t.Errorf("%s: ClearVerifier gives\n%+v, want\n%+v (ADR 0065 §8)", v.what, cleared, never.record)
			continue
		}
		wantDone(t, v.what+", cleared", c, change, v.number, v.raw, cleared, never.raw)
	}

	for _, v := range []vector{vectorR1(), vectorR2(), vectorR4()} {
		cleared := v.record
		if cleared.ClearVerifier(); cleared != v.record {
			t.Errorf("%s: ClearVerifier gives\n%+v, want\n%+v (ADR 0065 §8)", v.what, cleared, v.record)
		}
	}
}

// damages are three ways to damage a sound record.
func damages() map[string]edit {
	return map[string]edit{
		"generation 0": set(offGeneration, 8, 0),
		"a flag":       set(offFlags, 2, 1),
		"type 7":       set(offType, 2, 7),
	}
}

// TestStepsFollowTheTable covers test 7 of ADR 0065 §15: every pair of a state
// and a step. Release of number 1 is an invalid argument, so it is not here.
func TestStepsFollowTheTable(t *testing.T) {
	c := newCodec(t)
	var free inode.Raw
	for _, v := range vectors() {
		t.Run(v.what, func(t *testing.T) {
			wantDone(t, "a free record", c, allocate, v.number, free, v.record, v.raw)
			wantIllegal(t, "a free record", c, change, v.number, free, v.record, false)

			next := v.record
			next.Mode = 0o600
			next.Change = 99
			wantIllegal(t, "a used record", c, allocate, v.number, v.raw, next, false)
			wantDone(t, "a used record", c, change, v.number, v.raw, next, with(v.raw, set(offMode, 2, 0o600), set(offChange, 8, 99)))
			wantDone(t, "a used record, with the same Record", c, change, v.number, v.raw, v.record, v.raw)

			if v.number != inode.Root {
				wantIllegal(t, "a free record", c, release, v.number, free, v.record, false)
				wantDone(t, "a used record", c, release, v.number, v.raw, v.record, free)
			}
			for name, damage := range damages() {
				what, before := "a record damaged by "+name, with(v.raw, damage)
				wantIllegal(t, what, c, allocate, v.number, before, v.record, true)
				wantIllegal(t, what, c, change, v.number, before, v.record, true)
				if v.number != inode.Root {
					wantIllegal(t, what, c, release, v.number, before, v.record, true)
				}
			}
		})
	}
}

// TestIllegalStepNamesTheMachine covers the names of V13 of docs/vocabulary.md,
// in the text that ADR 0014 §2 gives an *fsm.IllegalError.
func TestIllegalStepNamesTheMachine(t *testing.T) {
	c := newCodec(t)
	v := vectorR2()
	for _, tc := range []struct {
		s      step
		before inode.Raw
		want   string
	}{
		{change, inode.Raw{}, "fsm: record: illegal transition from Free on Change"},
		{release, inode.Raw{}, "fsm: record: illegal transition from Free on Release"},
		{allocate, v.raw, "fsm: record: illegal transition from Used on Allocate"},
	} {
		if _, err := tc.s.run(c, v.number, &tc.before, v.record); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: the error is %v, want one whose text has %q (docs/vocabulary.md V13, ADR 0014 §2)", tc.s.name, err, tc.want)
		}
	}
}

// TestChangeOfEveryOtherField covers ADR 0065 §6: Change can give a new value to
// all but the generation, the type and btime.
func TestChangeOfEveryOtherField(t *testing.T) {
	c := newCodec(t)

	file := vectorR2()
	r := file.record
	r.Mode = 0o4711
	r.UID = 0x01020304
	r.GID = 0x05060708
	r.ATime = 0x1112131415161718
	r.MTime = 0x2122232425262728
	r.CTime = 0x3132333435363738
	r.Change = 0x4142434445464748
	r.NLink = 0x51525354
	r.Tree = tree.Root{Size: 3, Used: 3}
	copy(r.Tree.Inline[:], "abc")
	wantDone(t, "a file", c, change, file.number, file.raw, r, rawOf(
		piece{0, "11 12 13 14 15 16 17 18"},
		piece{8, "00 01 09 c9"},
		piece{12, "01 02 03 04 05 06 07 08"},
		piece{20, "00 00 00 00 00 00 00 03"},
		piece{28, "00 00 00 00 00 00 00 03"},
		piece{36, "11 12 13 14 15 16 17 18"},
		piece{44, "21 22 23 24 25 26 27 28"},
		piece{52, "31 32 33 34 35 36 37 38"},
		piece{96, "41 42 43 44 45 46 47 48"},
		piece{104, "51 52 53 54"},
		piece{108, "ff ff ff ff ff ff ff fe"},
		piece{148, "61 62 63"},
	))

	verf := vectorR3()
	grown := verf.record
	grown.ClearVerifier()
	grown.Tree = tree.Root{Size: 1, Used: 1}
	grown.Tree.Inline[0] = 'x'
	wantDone(t, "an empty file that gets its first byte", c, change, verf.number, verf.raw, grown,
		with(emptyFile().raw, set(offSize, 8, 1), set(offUsed, 8, 1), set(offInline, 1, 'x')))

	kept := verf.record
	kept.Mode = 0
	wantDone(t, "an empty file that keeps its verifier", c, change, verf.number, verf.raw, kept, with(verf.raw, set(offMode, 2, 0)))

	dir := vectorR1()
	moved := dir.record
	moved.Parent = 9
	moved.NLink = 3
	wantDone(t, "a directory that moves", c, change, 5, dir.raw, moved, with(dir.raw, set(offInline, 8, 9), set(offNLink, 4, 3)))
}

// TestStepsRefuseANumber covers test 8 of ADR 0065 §15: a number that no step
// takes is refused first, also if the step is illegal and the Record is wrong.
func TestStepsRefuseANumber(t *testing.T) {
	c := newCodec(t)
	file, dir := vectorR2(), vectorR1()
	befores := []struct {
		what string
		raw  inode.Raw
	}{
		{"a free record", inode.Raw{}},
		{"a used record", file.raw},
		{"a damaged record", with(file.raw, set(offGeneration, 8, 0))},
	}
	for _, n := range []inode.Number{0, inode.MaxNumber + 1, 1<<56 + 700, math.MaxUint64} {
		for _, b := range befores {
			for _, s := range []step{allocate, change, release} {
				wantInvalid(t, b.what, c, s, n, b.raw, file.record)
				wantInvalid(t, b.what+" and a wrong Record", c, s, n, b.raw, inode.Record{})
			}
		}
	}
	wantInvalid(t, "the root directory", c, release, 1, dir.raw, dir.record)
	wantInvalid(t, "a free record 1", c, release, 1, inode.Raw{}, dir.record)
	wantInvalid(t, "a damaged record 1", c, release, 1, with(dir.raw, set(offGeneration, 8, 0)), dir.record)
}

// TestChangeKeeps covers test 8 of ADR 0065 §15: what Change refuses to alter.
// Each Record is sound, so only the difference from before is at fault.
func TestChangeKeeps(t *testing.T) {
	c := newCodec(t)
	dir, file, verf, never, link := vectorR1(), vectorR2(), vectorR3(), emptyFile(), vectorR4()
	zeros := never.record
	zeros.Exclusive = true
	for _, tc := range []struct {
		what string
		from vector
		edit func(*inode.Record)
	}{
		{"a file of another generation", file, func(r *inode.Record) { r.Generation++ }},
		{"a directory of another generation", dir, func(r *inode.Record) { r.Generation++ }},
		{"a file of another BTime", file, func(r *inode.Record) { r.BTime++ }},
		{"a file of BTime 0", file, func(r *inode.Record) { r.BTime = 0 }},
		{"a directory of another BTime", dir, func(r *inode.Record) { r.BTime-- }},
		{"a symlink of another BTime", link, func(r *inode.Record) { r.BTime++ }},
		{"a symlink that becomes a file", link, func(r *inode.Record) { r.Type = vfs.TypeReg }},
		{"a file that gets a verifier", never, func(r *inode.Record) { *r = verf.record }},
		{"a file that gets a verifier of zeros", never, func(r *inode.Record) { *r = zeros }},
		{"a file with another verifier", verf, func(r *inode.Record) { r.Verifier[7]++ }},
		{"a file whose verifier becomes zeros", verf, func(r *inode.Record) { r.Verifier = [8]byte{} }},
		{"a file that is cut and gets a verifier", file, func(r *inode.Record) {
			r.Tree = tree.Root{}
			r.Exclusive = true
		}},
	} {
		r := tc.from.record
		tc.edit(&r)
		// The Record can be allocated, so nothing is wrong with it alone.
		if _, err := try(t, tc.what, c, allocate, tc.from.number, inode.Raw{}, r); err != nil {
			t.Errorf("%s: Allocate of the same Record = %v, want nil (ADR 0065 §2)", tc.what, err)
		}
		wantInvalid(t, tc.what, c, change, tc.from.number, tc.from.raw, r)
	}

	file2 := link.record
	file2.Type = vfs.TypeReg
	raw := with(link.raw, set(offType, 2, 1))
	wantInvalid(t, "a file that becomes a symlink", c, change, link.number, raw, link.record)
	wantDone(t, "a file that stays one", c, change, link.number, raw, file2, raw)
}

// TestStepsRefuseARecord covers test 8 of ADR 0065 §15: a Record that no Raw can
// hold, and one that breaks a rule of §2, for Allocate and for Change. It also
// covers the order: an illegal step comes before a wrong Record.
func TestStepsRefuseARecord(t *testing.T) {
	c := newCodec(t)
	dir, file, verf, never, link := vectorR1(), vectorR2(), vectorR3(), emptyFile(), vectorR4()
	sub := dir
	sub.number = 5
	aName := seal.Name{31: 1}

	for _, tc := range []struct {
		what string
		from vector
		edit func(*inode.Record)
	}{
		{"Exclusive with a size of 1", verf, func(r *inode.Record) { r.Tree = tree.Root{Size: 1, Used: 1} }},
		{"Exclusive with a size of 108", verf, func(r *inode.Record) { r.Tree = tree.Root{Size: 108, Used: 108} }},
		{"Exclusive with a size of 108 and its bytes in Inline", verf, func(r *inode.Record) {
			r.Tree = tree.Root{Size: 108, Used: 108}
			copy(r.Tree.Inline[:], "\xa0\xa1\xa2\xa3\xa4\xa5\xa6\xa7\x01")
		}},
		{"Exclusive with a size of 109", verf, func(r *inode.Record) { r.Tree = tree.Root{Size: 109, Used: 109, Name: aName} }},
		{"Exclusive with a hole of 109", verf, func(r *inode.Record) { r.Tree = tree.Root{Size: 109} }},
		{"Exclusive in a directory", sub, func(r *inode.Record) { r.Exclusive = true }},
		{"Exclusive in a symlink", link, func(r *inode.Record) { r.Exclusive = true }},
		{"a Verifier without Exclusive", never, func(r *inode.Record) { r.Verifier[0] = 1 }},
		{"a Verifier without Exclusive, byte 7", never, func(r *inode.Record) { r.Verifier[7] = 1 }},
		{"a Verifier without Exclusive in a large file", file, func(r *inode.Record) { r.Verifier[0] = 1 }},
		{"a Verifier without Exclusive in a directory", sub, func(r *inode.Record) { r.Verifier[7] = 1 }},

		{"a file of mode 0x10000", file, func(r *inode.Record) { r.Mode |= 0x10000 }},
		{"a directory of mode 0x10000", sub, func(r *inode.Record) { r.Mode |= 0x10000 }},
		{"a symlink of mode 0x80000000", link, func(r *inode.Record) { r.Mode |= 1 << 31 }},
		{"a type of 0x10001", file, func(r *inode.Record) { r.Type = 0x10001 }},
		{"a type of 0x10002", sub, func(r *inode.Record) { r.Type = 0x10002 }},
		{"a type of 0x10005", link, func(r *inode.Record) { r.Type = 0x10005 }},
		{"a depth of 0x10001", file, func(r *inode.Record) { r.Tree.Depth = 0x10001 }},
		{"a depth of 0x10000 in an empty file", never, func(r *inode.Record) { r.Tree.Depth = 0x10000 }},
		{"a depth of 0x10000 in a directory", sub, func(r *inode.Record) { r.Tree.Depth = 0x10000 }},

		{"a parent in a file", file, func(r *inode.Record) { r.Parent = 1 }},
		{"a parent in an empty file", never, func(r *inode.Record) { r.Parent = 1 }},
		{"a parent in a symlink", link, func(r *inode.Record) { r.Parent = 1 }},
		{"byte 0 of Inline in a directory", sub, func(r *inode.Record) { r.Tree.Inline[0] = 1 }},
		{"the parent in Inline of a directory too", sub, func(r *inode.Record) { r.Tree.Inline[7] = 1 }},
		{"byte 8 of Inline in a directory", sub, func(r *inode.Record) { r.Tree.Inline[8] = 1 }},
		{"byte 107 of Inline in a directory", sub, func(r *inode.Record) { r.Tree.Inline[107] = 1 }},
		{"byte 0 of Inline in an empty file", never, func(r *inode.Record) { r.Tree.Inline[0] = 1 }},
		{"the mark of a verifier in Inline", never, func(r *inode.Record) { r.Tree.Inline[8] = 1 }},
		{"the verifier in Inline too", verf, func(r *inode.Record) {
			copy(r.Tree.Inline[:], "\xa0\xa1\xa2\xa3\xa4\xa5\xa6\xa7\x01")
		}},

		{"the zero Record", file, func(r *inode.Record) { *r = inode.Record{} }},
		{"a type of 0", file, func(r *inode.Record) { r.Type = 0 }},
		{"a type of 3", file, func(r *inode.Record) { r.Type = vfs.TypeBlk }},
		{"a symlink as record 1", dir, func(r *inode.Record) { *r = link.record }},
		{"a generation of 0", file, func(r *inode.Record) { r.Generation = 0 }},
		{"a mode of 010000", file, func(r *inode.Record) { r.Mode = 0o10000 }},
		{"a file with 0 links", file, func(r *inode.Record) { r.NLink = 0 }},
		{"a directory with 1 link", sub, func(r *inode.Record) { r.NLink = 1 }},
		{"a change of 0", file, func(r *inode.Record) { r.Change = 0 }},
		{"a change of 2^63", file, func(r *inode.Record) { r.Change = 1 << 63 }},
		{"a file above the largest size", file, func(r *inode.Record) { r.Tree.Size = maxData + 1 }},
		{"a file of depth 4", file, func(r *inode.Record) { r.Tree.Depth = 4 }},
		{"a file of used 0", file, func(r *inode.Record) { r.Tree.Used = 0 }},
		{"a file with a byte in Inline", file, func(r *inode.Record) { r.Tree.Inline[107] = 1 }},
		{"a symlink of 0 bytes", link, func(r *inode.Record) { r.Tree = tree.Root{} }},
		{"a symlink of 4097 bytes", link, func(r *inode.Record) { r.Tree = tree.Root{Size: 4097, Used: 4097, Name: aName} }},
		{"a directory of parent 0", sub, func(r *inode.Record) { r.Parent = 0 }},
		{"a directory of parent 2^39", sub, func(r *inode.Record) { r.Parent = inode.MaxNumber + 1 }},
		{"a directory that is its own parent", sub, func(r *inode.Record) { r.Parent = 5 }},
		{"the root directory of parent 2", dir, func(r *inode.Record) { r.Parent = 2 }},
		{"a directory of size 1", sub, func(r *inode.Record) { r.Tree.Size = 1 }},
		{"a directory of used 1", sub, func(r *inode.Record) { r.Tree.Used = 1 }},
		{"a directory of depth 1", sub, func(r *inode.Record) { r.Tree.Depth = 1 }},
		{"a directory with a root", sub, func(r *inode.Record) { r.Tree.Name = aName }},
	} {
		t.Run(tc.what, func(t *testing.T) {
			n, used := tc.from.number, tc.from.raw
			r := tc.from.record
			tc.edit(&r)
			wantInvalid(t, tc.what, c, allocate, n, inode.Raw{}, r)
			wantInvalid(t, tc.what, c, change, n, used, r)

			damaged := with(used, set(offGeneration, 8, 0))
			wantIllegal(t, tc.what+", over a used record", c, allocate, n, used, r, false)
			wantIllegal(t, tc.what+", over a free record", c, change, n, inode.Raw{}, r, false)
			wantIllegal(t, tc.what+", over a damaged record", c, allocate, n, damaged, r, true)
			wantIllegal(t, tc.what+", over a damaged record", c, change, n, damaged, r, true)
		})
	}
}

// TestNewCodecRefusesTheInodeFile covers NewCodec of ADR 0065 §12: the layout of
// the inode file has no inline content, so it is not that of a regular file.
func TestNewCodecRefusesTheInodeFile(t *testing.T) {
	c, err := inode.NewCodec(tree.InodeFileLayout())
	if !errors.Is(err, inode.ErrInvalid) {
		t.Errorf("NewCodec of the layout of the inode file = %v, want ErrInvalid (ADR 0065 §12)", err)
	}
	if !reflect.ValueOf(c).IsZero() {
		t.Errorf("NewCodec of the layout of the inode file gives the Codec %+v beside the error %v, want the zero Codec (ADR 0065 §12)",
			c, err)
	}
}

// TestZeroCodec covers ADR 0065 §12: NewCodec refuses the zero Layout, and the
// zero Codec returns ErrInvalid, for sound input too.
func TestZeroCodec(t *testing.T) {
	if _, err := inode.NewCodec(tree.Layout{}); !errors.Is(err, inode.ErrInvalid) {
		t.Errorf("NewCodec of the zero Layout = %v, want ErrInvalid (ADR 0065 §12)", err)
	}
	var zero inode.Codec
	var free inode.Raw
	for _, v := range vectors() {
		for _, raw := range []inode.Raw{v.raw, free} {
			if state, _, err := zero.Judge(v.number, &raw); !errors.Is(err, inode.ErrInvalid) {
				t.Errorf("%s: Judge of the zero Codec = %v, %v, want ErrInvalid (ADR 0065 §12)", v.what, state, err)
			}
		}
		wantInvalid(t, v.what+", with the zero Codec", zero, allocate, v.number, free, v.record)
		wantInvalid(t, v.what+", with the zero Codec", zero, change, v.number, v.raw, v.record)
		wantInvalid(t, v.what+", with the zero Codec", zero, release, v.number, v.raw, v.record)
	}
}
