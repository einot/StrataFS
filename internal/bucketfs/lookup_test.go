package bucketfs

// Tests of Lookup, stage T2 of part P7c of ADR 0069: §2, a call answers from one view, and §3.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"math/rand/v2"
	"slices"
	"strings"
	"sync"
	"testing"

	"strata/internal/block"
	"strata/internal/change"
	"strata/internal/dir"
	"strata/internal/inode"
	"strata/internal/point"
	"strata/internal/seal"
	"strata/internal/vfs"
)

// testLookupMismatch is the line for a name whose object is free, or has another type or parent.
const testLookupMismatch = "a name does not match its object"

// testLookupAnswer is what Lookup returned.
type testLookupAnswer struct {
	h    vfs.Handle
	attr vfs.Attr
	err  error
}

// testLookupBegin starts a Lookup on its own goroutine.
func testLookupBegin(ctx context.Context, fs *testFS, c vfs.Caller, d vfs.Handle, name string) <-chan testLookupAnswer {
	done := make(chan testLookupAnswer, 1)
	go func() {
		h, attr, err := fs.Lookup(ctx, c, d, name)
		done <- testLookupAnswer{h, attr, err}
	}()
	return done
}

// testLookupCall is a Lookup with a limit. One that waits for ever ends the test after testLimit.
func testLookupCall(ctx context.Context, fs *testFS, c vfs.Caller, d vfs.Handle, name string) testLookupAnswer {
	fs.t.Helper()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	return testGet(fs.t, fmt.Sprintf("Lookup of %q returns", name), testLookupBegin(ctx, fs, c, d, name))
}

// testLookupSame says whether two answers have the same attributes.
func testLookupSame(a, b vfs.Attr) bool {
	if !a.ATime.Equal(b.ATime) || !a.MTime.Equal(b.MTime) || !a.CTime.Equal(b.CTime) {
		return false
	}
	a.ATime, a.MTime, a.CTime = b.ATime, b.MTime, b.CTime
	return a == b
}

// testLookupFinds checks that the owner finds object n under a name of d, with the attributes of GetAttr.
func testLookupFinds(fs *testFS, when string, d vfs.Handle, name string, n inode.Number) {
	fs.t.Helper()
	h := fs.handle(n)
	got := testLookupCall(context.Background(), fs, testOwner, d, name)
	if got.err != nil || !bytes.Equal(got.h, h) {
		fs.t.Errorf("Lookup of %q %s = %x, %v, want %x, the object %d (ADR 0069 §3)", name, when, got.h, got.err, h, n)
		return
	}
	attr, err := fs.getAttr(context.Background(), h)
	if err != nil {
		fs.t.Errorf("GetAttr of the object %d %s = %v, want nil (ADR 0069 §3)", n, when, err)
	}
	if !testLookupSame(got.attr, attr) || got.attr.FileID != uint64(n) {
		fs.t.Errorf("Lookup of %q %s has the attributes %+v, want those of GetAttr, %+v (ADR 0069 §2)", name, when, got.attr, attr)
	}
}

// testLookupFails checks the status of a Lookup that must fail.
func testLookupFails(fs *testFS, when string, c vfs.Caller, d vfs.Handle, name string, want vfs.Status) {
	fs.t.Helper()
	if got := testLookupCall(context.Background(), fs, c, d, name); got.err != want {
		fs.t.Errorf("Lookup of %q %s = %x, %v, want %v (ADR 0069 §3, §5)", name, when, got.h, got.err, want)
	}
}

// testLookupLines takes the log, and gives the lines about lost data, about a name and its object, and about a
// fault of strata. No line of the log may have secret in it.
func testLookupLines(fs *testFS, secret string) []testLine {
	fs.t.Helper()
	var lines []testLine
	for _, line := range fs.log.take() {
		for key, value := range line.attrs {
			if strings.Contains(value, secret) {
				fs.t.Errorf("the line %q has %s = %q, want no name in the log (ADR 0069 §5)", line.message, key, value)
			}
		}
		if line.message == testErrorsLostLine || line.message == testErrorsFaultLine || line.message == testLookupMismatch {
			lines = append(lines, line)
		}
	}
	return lines
}

// testLookupWantLine checks that lines is one line at Error, with this message and exactly these attributes.
func testLookupWantLine(fs *testFS, what string, lines []testLine, message string, attrs map[string]string) {
	fs.t.Helper()
	if len(lines) != 1 || lines[0].level != slog.LevelError || lines[0].message != message || !maps.Equal(lines[0].attrs, attrs) {
		fs.t.Errorf("%s: the log has %+v, want one line at Error, %q with %v (ADR 0069 §5)", what, lines, message, attrs)
	}
}

// testLookupMove moves directory n from one directory to another, in one step. It leaves the counts of links alone.
func testLookupMove(fs *testFS, n, from inode.Number, name string, to inode.Number) {
	fs.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), testLimit)
	defer cancel()
	pass, err := fs.points.Enter(ctx, point.Call{})
	if err != nil {
		fs.t.Fatalf("Enter = %v, want nil (ADR 0068 §13)", err)
	}
	defer pass.End()
	pass.LockMoves()
	_, err = pass.Step(func(s *change.Step) error {
		o, ok, err := s.Object(n)
		if err != nil {
			return err
		}
		if !ok {
			return fmt.Errorf("the test moves the directory %d, which is not there", n)
		}
		isBelow, err := s.IsBelow(to, n)
		if err != nil {
			return err
		}
		if isBelow {
			return fmt.Errorf("the test moves the directory %d below itself", n)
		}
		if err := s.Unlink(from, name); err != nil {
			return err
		}
		if err := s.Link(to, name, n, vfs.TypeDir); err != nil {
			return err
		}
		o.Record.Parent, o.Record.Change = to, s.Counter()
		return s.SetRecord(n, o.Record)
	})
	if err != nil {
		fs.t.Fatalf("Step of a move = %v, want nil (ADR 0068 §13)", err)
	}
}

// TestLookup_Basics covers ADR 0069 §2 and §3: the stored names with the changes of the view over them, and the
// refusals.
func TestLookup_Basics(t *testing.T) {
	b := testMake(t, testChunk)
	testStocked(t, b, func(s *testStock) {
		for _, n := range []inode.Number{2, 4, 5} {
			r := testRecord(vfs.TypeReg, 0)
			r.Tree = s.file(testBytes(int(n), 1000*int(n)))
			s.put(n, r)
		}
		d := testRecord(vfs.TypeDir, inode.Root)
		d.Mode = 0o700
		d.Dir = s.names(dir.Entry{Number: 2, Type: vfs.TypeReg, Name: "stored"}, dir.Entry{Number: 4, Type: vfs.TypeReg, Name: "old name"},
			dir.Entry{Number: 5, Type: vfs.TypeReg, Name: "removed"})
		s.put(3, d)
	})
	fs := testOpen(t, b, nil)
	d, file := fs.handle(3), fs.handle(2)
	for _, name := range []string{"stored", "old name", "removed"} {
		testLookupFinds(fs, "at the start", d, name, map[string]inode.Number{"stored": 2, "old name": 4, "removed": 5}[name])
	}
	made := fs.add(3, "new", testRecord(vfs.TypeReg, 0))
	fs.step(func(s *change.Step) error {
		if err := s.Unlink(3, "old name"); err != nil {
			return err
		}
		return s.Link(3, "new name", 4, vfs.TypeReg)
	})
	fs.step(func(s *change.Step) error {
		if err := s.Unlink(3, "removed"); err != nil {
			return err
		}
		return s.Free(5, 3)
	})
	for _, when := range []string{"before the point", "after the point"} {
		testLookupFinds(fs, when, d, "stored", 2)
		testLookupFinds(fs, when, d, "new", made)
		testLookupFinds(fs, when, d, "new name", 4)
		for _, name := range []string{"old name", "removed", "never there", "\xff\xfe", ".snapshot"} {
			testLookupFails(fs, when, testOwner, d, name, vfs.ErrNoEnt)
		}
		testLookupFails(fs, when+", in the root directory", testOwner, fs.Root(), ".snapshot", vfs.ErrNoEnt)
		for _, name := range []string{"stored", ".", ".."} {
			testLookupFails(fs, when+", in a file", testOwner, file, name, vfs.ErrNotDir)
		}
		for _, name := range []string{"stored", "never there", ".", ".."} {
			testLookupFails(fs, when+", without search permission", testOther, d, name, vfs.ErrAcces)
		}
		if when == "before the point" {
			fs.flush()
		}
	}
	fs.step(func(s *change.Step) error {
		o, _, err := s.Object(inode.Root)
		if err != nil {
			return err
		}
		o.Record.Mode, o.Record.Change = 0o700, s.Counter()
		return s.SetRecord(inode.Root, o.Record)
	})
	for _, name := range []string{".", ".."} {
		testLookupFails(fs, "in the root directory, without search permission", testOther, fs.Root(), name, vfs.ErrAcces)
	}
}

// TestLookup_Handles covers ADR 0069 §2 and ADR 0065 §5: the handle of the directory is judged for every name, also for
// "." and "..".
func TestLookup_Handles(t *testing.T) {
	const (
		d    inode.Number = 3
		gone inode.Number = 4
	)
	b := testMake(t, testChunk)
	testStocked(t, b, func(s *testStock) {
		s.put(2, testRecord(vfs.TypeReg, 0))
		for _, n := range []inode.Number{d, gone} {
			r := testRecord(vfs.TypeDir, inode.Root)
			r.Dir = s.names(dir.Entry{Number: 2, Type: vfs.TypeReg, Name: "x"})
			s.put(n, r)
		}
		root := s.record(inode.Root)
		root.Dir = s.names(dir.Entry{Number: uint64(d), Type: vfs.TypeDir, Name: "d"}, dir.Entry{Number: uint64(gone), Type: vfs.TypeDir, Name: "gone"})
		s.put(inode.Root, root)
	})
	fs := testOpen(t, b, nil)
	removed, other := fs.handle(gone), inode.EncodeHandle(d, fs.record(d).Generation+1)
	fs.step(func(s *change.Step) error {
		if err := s.Unlink(gone, "x"); err != nil {
			return err
		}
		if err := s.Unlink(inode.Root, "gone"); err != nil {
			return err
		}
		return s.Free(gone, inode.Root)
	})
	for _, when := range []string{"before the point", "after the point"} {
		for _, name := range []string{".", "..", "x"} {
			testLookupFails(fs, when+", with a malformed handle", testOwner, vfs.Handle{1, 2, 3}, name, vfs.ErrBadHandle)
			testLookupFails(fs, when+", in a removed directory", testOwner, removed, name, vfs.ErrStale)
			testLookupFails(fs, when+", with another generation", testOwner, other, name, vfs.ErrStale)
		}
		if when == "before the point" {
			fs.flush()
		}
	}
}

// TestLookup_OneFetch covers ADR 0069 §2: a turn that has the same stored root does not fetch the names again.
func TestLookup_OneFetch(t *testing.T) {
	fs, key := testLookupLeaf(t, nil)
	d, leaf := fs.handle(3), testKey(key)
	before := fs.bucket.gets(leaf)
	if got := testLookupCall(context.Background(), fs, testOwner, d, testReadsName(7)); got.err != nil {
		t.Errorf("Lookup = %v, want nil (ADR 0069 §3)", got.err)
	}
	if gets := fs.bucket.gets(leaf) - before; gets != 1 {
		t.Errorf("Lookup of a stored name fetched the leaf %d times, want once (ADR 0069 §2)", gets)
	}
}

// TestLookup_DotAndDotDot covers ADR 0069 §3: ".." is the parent that the newest record names.
func TestLookup_DotAndDotDot(t *testing.T) {
	fs := testOpen(t, testMake(t, testChunk), nil)
	a := fs.add(inode.Root, "a", testRecord(vfs.TypeDir, inode.Root))
	b := fs.add(inode.Root, "b", testRecord(vfs.TypeDir, inode.Root))
	child := fs.add(a, "child", testRecord(vfs.TypeDir, a))
	check := func(when string, parent inode.Number) {
		t.Helper()
		for n, up := range map[inode.Number]inode.Number{inode.Root: inode.Root, a: inode.Root, b: inode.Root, child: parent} {
			testLookupFinds(fs, fmt.Sprintf("in %d %s", n, when), fs.handle(n), ".", n)
			testLookupFinds(fs, fmt.Sprintf("in %d %s", n, when), fs.handle(n), "..", up)
		}
	}
	check("before any point", a)
	fs.flush()
	check("after the first point", a)
	testLookupMove(fs, child, a, "child", b)
	check("after a move that no point has stored", b)
	fs.flush()
	check("after the move is stored", b)
}

// TestLookup_DotDotInOneHold covers ADR 0069 §2 and §3: the child is looked up again in the hold that shows its parent.
// The Lookup reads the stored record of the child, which names the old parent. Meanwhile the child moves, and the old
// parent goes. So the next view must show the new parent, and no free one.
func TestLookup_DotDotInOneHold(t *testing.T) {
	const (
		child  inode.Number = 300 // each of the three in a block of its own
		parent inode.Number = 1000
		other  inode.Number = 2000
	)
	b := testMake(t, testChunk)
	testStocked(t, b, func(s *testStock) {
		s.put(child, testRecord(vfs.TypeDir, parent))
		s.put(child+1, testRecord(vfs.TypeReg, 0))
		r := testRecord(vfs.TypeDir, inode.Root)
		r.Dir = s.names(dir.Entry{Number: uint64(child), Type: vfs.TypeDir, Name: "child"})
		s.put(parent, r)
		s.put(other, testRecord(vfs.TypeDir, inode.Root))
		root := s.record(inode.Root)
		root.Dir = s.names(dir.Entry{Number: uint64(parent), Type: vfs.TypeDir, Name: "p"}, dir.Entry{Number: uint64(other), Type: vfs.TypeDir, Name: "q"})
		s.put(inode.Root, root)
	})
	fs := testOpen(t, b, nil)
	h, want := fs.handle(child), fs.handle(other)
	// The live set now holds the block with the record of the child, so the move needs no Get of it. The set has no
	// attributes of the child itself, so the Lookup still fetches the block.
	fs.step(func(s *change.Step) error {
		o, _, err := s.Object(child + 1)
		if err != nil {
			return err
		}
		o.Record.Change = s.Counter()
		return s.SetRecord(child+1, o.Record)
	})
	block := testKey(fs.inodeKey(child))
	before := b.gets(block)
	release := b.hang(block)
	defer release()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := testLookupBegin(ctx, fs, testOwner, h, "..")
	testUntil(t, "Lookup fetches the record of the child", func() bool { return b.gets(block) > before })
	testLookupMove(fs, child, parent, "child", other)
	fs.step(func(s *change.Step) error {
		if err := s.Unlink(inode.Root, "p"); err != nil {
			return err
		}
		return s.Free(parent, inode.Root)
	})
	fs.log.take()
	release()
	got := testGet(t, "Lookup returns when the record has come", done)
	if got.err != nil || !bytes.Equal(got.h, want) || got.attr.FileID != uint64(other) {
		t.Errorf("Lookup of \"..\" beside a move = %x, %+v, %v, want %x, the new parent %d (ADR 0069 §3)", got.h, got.attr, got.err, want, other)
	}
	if lines := testLookupLines(fs, "child"); len(lines) != 0 {
		t.Errorf("the log has %+v after a move, want no such line (ADR 0069 §5)", lines)
	}
}

// TestLookup_DotDotOfALostParent covers ADR 0069 §3 and ADR 0065 §9: a parent that is no sound directory gives
// ErrIO, and the child itself stays readable.
func TestLookup_DotDotOfALostParent(t *testing.T) {
	const (
		child  inode.Number = 3
		parent inode.Number = 300 // in another block of the inode file
	)
	open := func(t *testing.T, edit func(s *testStock)) *testFS {
		b := testMake(t, testChunk)
		testStocked(t, b, func(s *testStock) {
			s.put(child, testRecord(vfs.TypeDir, parent))
			s.put(parent+1, testRecord(vfs.TypeReg, 0))
			if edit != nil {
				edit(s)
			}
		})
		return testOpen(t, b, nil)
	}
	patched := func(patch func(raw []byte)) func(s *testStock) {
		return func(s *testStock) {
			s.put(parent, testRecord(vfs.TypeDir, inode.Root))
			s.patchRecord(parent, patch)
		}
	}
	for _, tc := range []struct {
		name    string
		edit    func(s *testStock)
		message string
		attrs   map[string]string
	}{
		{"damaged", patched(func(raw []byte) { raw[10], raw[11] = 0xff, 0xff }), testErrorsLostLine,
			map[string]string{"inode": "300", "reason": "record", "rule": "Mode"}},
		{"newer", patched(func(raw []byte) { raw[60] |= 0x10 }), testErrorsLostLine,
			map[string]string{"inode": "300", "reason": "newer", "version": "1"}},
		{"free", nil, testLookupMismatch, map[string]string{"directory": "3", "inode": "300", "reason": "free"}},
		{"a file", func(s *testStock) { s.put(parent, testRecord(vfs.TypeReg, 0)) }, testLookupMismatch,
			map[string]string{"directory": "3", "inode": "300", "reason": "type"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fs := open(t, tc.edit)
			h := fs.handle(child)
			fs.log.take()
			testLookupFails(fs, "with such a parent", testOwner, h, "..", vfs.ErrIO)
			testLookupWantLine(fs, tc.name, testLookupLines(fs, "child"), tc.message, tc.attrs)
			testLookupFinds(fs, "with such a parent", h, ".", child)
		})
	}
	t.Run("the store is away", func(t *testing.T) {
		fs := open(t, func(s *testStock) { s.put(parent, testRecord(vfs.TypeDir, inode.Root)) })
		h := fs.handle(child)
		key := fs.inodeKey(parent)
		fs.log.take()
		fs.bucket.fail(testKey(key), errors.New("503 Slow Down"))
		testLookupFails(fs, "while the store is away", testOwner, h, "..", vfs.ErrJukebox)
		if lines := testLookupLines(fs, "child"); len(lines) != 0 {
			t.Errorf("the log has %+v while the store is away, want no such line (ADR 0069 §5)", lines)
		}
		fs.bucket.fail(nil, nil)
		testLookupFinds(fs, "when the store answers again", h, "..", parent)
	})
	// Only a name holds a number back. The Parent of a directory does not.
	t.Run("the number of a free parent is given out", func(t *testing.T) {
		const free inode.Number = 40
		b := testMake(t, testChunk)
		testStocked(t, b, func(s *testStock) { s.put(child, testRecord(vfs.TypeDir, free)) })
		fs := testOpen(t, b, nil)
		testLookupFails(fs, "with a free parent", testOwner, fs.handle(child), "..", vfs.ErrIO)
		isGiven := false
		for i := 0; i < 300 && !isGiven; i++ {
			isGiven = fs.add(inode.Root, fmt.Sprintf("file %d", i), testRecord(vfs.TypeReg, 0)) == free
		}
		if !isGiven {
			t.Errorf("none of 300 new files got the number %d, want one, since \"..\" holds no number back (ADR 0069 §3)", free)
		}
	})
}

// TestLookup_EntryAndRecord covers ADR 0069 §3 and ADR 0066 §9: an entry is compared with the record of its object.
func TestLookup_EntryAndRecord(t *testing.T) {
	t.Run("each row", func(t *testing.T) {
		b := testMake(t, testChunk)
		testStocked(t, b, func(s *testStock) {
			s.put(2, testRecord(vfs.TypeReg, 0))
			s.put(3, testRecord(vfs.TypeDir, inode.Root))
			s.put(4, testRecord(vfs.TypeDir, 3))
			for _, n := range []inode.Number{300, 301, 600} {
				s.put(n, testRecord(vfs.TypeReg, 0))
			}
			s.patchRecord(300, func(raw []byte) { raw[10], raw[11] = 0xff, 0xff })
			s.patchRecord(301, func(raw []byte) { raw[60] |= 0x10 })
			root := s.record(inode.Root)
			root.Dir = s.names(
				dir.Entry{Number: 2, Type: vfs.TypeReg, Name: "hidden sound"},
				dir.Entry{Number: 40, Type: vfs.TypeReg, Name: "hidden free"},
				dir.Entry{Number: 2, Type: vfs.TypeDir, Name: "hidden file as directory"},
				dir.Entry{Number: 3, Type: vfs.TypeReg, Name: "hidden directory as file"},
				dir.Entry{Number: 4, Type: vfs.TypeDir, Name: "hidden parent"},
				dir.Entry{Number: 300, Type: vfs.TypeReg, Name: "hidden damaged"},
				dir.Entry{Number: 301, Type: vfs.TypeReg, Name: "hidden newer"},
				dir.Entry{Number: 600, Type: vfs.TypeReg, Name: "hidden missing"},
			)
			s.put(inode.Root, root)
		})
		fs := testOpen(t, b, nil)
		key := fs.inodeKey(600)
		fs.bucket.lose(key)
		for _, tc := range []struct {
			name    string
			message string
			attrs   map[string]string
		}{
			{"hidden free", testLookupMismatch, map[string]string{"directory": "1", "inode": "40", "reason": "free"}},
			{"hidden file as directory", testLookupMismatch, map[string]string{"directory": "1", "inode": "2", "reason": "type"}},
			{"hidden directory as file", testLookupMismatch, map[string]string{"directory": "1", "inode": "3", "reason": "type"}},
			{"hidden parent", testLookupMismatch, map[string]string{"directory": "1", "inode": "4", "reason": "parent"}},
			{"hidden damaged", testErrorsLostLine, map[string]string{"inode": "300", "reason": "record", "rule": "Mode"}},
			{"hidden newer", testErrorsLostLine, map[string]string{"inode": "301", "reason": "newer", "version": "1"}},
			{"hidden missing", testErrorsLostLine, map[string]string{"inode": "600", "reason": "missing", "block": key, "kind": "inode-file"}},
		} {
			fs.log.take()
			testLookupFails(fs, "in a damaged directory", testOwner, fs.Root(), tc.name, vfs.ErrIO)
			testLookupWantLine(fs, tc.name, testLookupLines(fs, "hidden"), tc.message, tc.attrs)
		}
		testLookupFinds(fs, "beside the others", fs.Root(), "hidden sound", 2)
		if lines := testLookupLines(fs, "hidden"); len(lines) != 0 {
			t.Errorf("a sound name gives the lines %+v, want none (ADR 0069 §5)", lines)
		}
	})
	t.Run("a free number is not given out", func(t *testing.T) {
		const free inode.Number = 40
		b := testMake(t, testChunk)
		testStocked(t, b, func(s *testStock) {
			root := s.record(inode.Root)
			root.Dir = s.names(dir.Entry{Number: uint64(free), Type: vfs.TypeReg, Name: "without an object"})
			s.put(inode.Root, root)
		})
		fs := testOpen(t, b, nil)
		testLookupFails(fs, "with a free record", testOwner, fs.Root(), "without an object", vfs.ErrIO)
		given := make(map[inode.Number]bool)
		for i := range 300 {
			given[fs.add(inode.Root, fmt.Sprintf("file %d", i), testRecord(vfs.TypeReg, 0))] = true
		}
		if given[free] {
			t.Errorf("a new file got the number %d, which a name without an object has (ADR 0066 §9, ADR 0069 §3)", free)
		}
		if !given[free-1] || !given[free+1] {
			t.Errorf("no new file got the numbers %d and %d, and the test needs both to show that %d was left out", free-1, free+1, free)
		}
	})
}

// testLookupLeaf is a mount whose directory 3 has 40 names in one leaf, changed by patch. All its names are of the
// file 2. key is that of the leaf. The leafKey of the harness reads the leaf, so it is not for one that is damaged.
func testLookupLeaf(t *testing.T, patch func(p []byte)) (fs *testFS, key string) {
	t.Helper()
	b := testMake(t, testChunk)
	testStocked(t, b, func(s *testStock) {
		s.put(2, testRecord(vfs.TypeReg, 0))
		var names []dir.Entry
		for i := range 40 {
			names = append(names, dir.Entry{Number: 2, Type: vfs.TypeReg, Name: testReadsName(i)})
		}
		d := testRecord(vfs.TypeDir, inode.Root)
		d.Dir = s.names(names...)
		if patch != nil {
			d.Dir = s.patchLeaf(d.Dir, patch)
		}
		key = block.Ref{Kind: seal.KindDirent, Name: d.Dir.Name}.Key()
		s.put(3, d)
	})
	return testOpen(t, b, nil), key
}

// testLookupBadLeaf looks up a name in a directory whose leaf is patched, and checks the line about it: the
// attributes in want, and no others but block and kind.
func testLookupBadLeaf(t *testing.T, patch func(p []byte), want map[string]string) {
	t.Helper()
	fs, leaf := testLookupLeaf(t, patch)
	d := fs.handle(3)
	fs.log.take()
	testLookupFails(fs, "in such a leaf", testOwner, d, testReadsName(7), vfs.ErrIO)
	lines := testLookupLines(fs, testReadsName(7))
	if len(lines) != 1 || lines[0].level != slog.LevelError || lines[0].message != testErrorsLostLine {
		t.Fatalf("the log has %+v, want one line at Error, %q (ADR 0069 §5)", lines, testErrorsLostLine)
	}
	// The line has block and kind only if the error has them (ADR 0069 §5). If they are there, they must be right.
	named := maps.Clone(want)
	named["block"], named["kind"] = leaf, "dirent"
	for key, value := range lines[0].attrs {
		if named[key] != value {
			t.Errorf("the line has %s = %q, want %v (ADR 0069 §5)", key, value, named)
		}
	}
	for key := range want {
		if _, ok := lines[0].attrs[key]; !ok {
			t.Errorf("the line has %v, want %s = %q in it (ADR 0069 §5)", lines[0].attrs, key, want[key])
		}
	}
}

// TestLookup_NewerLeaf covers ADR 0067 §3 and ADR 0069 §5: a leaf of a later version is not read, and is no damage.
func TestLookup_NewerLeaf(t *testing.T) {
	testLookupBadLeaf(t, func(p []byte) { p[4] = 2 }, map[string]string{"inode": "3", "reason": "newer", "version": "2"})
}

// TestLookup_MalformedLeaf covers ADR 0066 §9 and ADR 0069 §5: a leaf that breaks a rule gives the rule.
func TestLookup_MalformedLeaf(t *testing.T) {
	testLookupBadLeaf(t, func(p []byte) { p[5] = 1 }, map[string]string{"inode": "3", "reason": "malformed", "rule": "Level"})
}

// testLookupRun runs n readers. Each calls read again and again, until finish or the end of the test, or until read
// gives an error. finish reports those errors.
func testLookupRun(t *testing.T, n int, read func() error) (finish func()) {
	stop := make(chan struct{})
	end := sync.OnceFunc(func() { close(stop) })
	t.Cleanup(end)
	done := make(chan error, n)
	for range n {
		go func() {
			for {
				if err := read(); err != nil {
					done <- err
					return
				}
				select {
				case <-stop:
					done <- nil
					return
				default:
				}
			}
		}()
	}
	return func() {
		t.Helper()
		end()
		for range n {
			if err := testGet(t, "a reader ends", done); err != nil {
				t.Error(err)
			}
		}
	}
}

// testLookupHistory is what was true after each step, in order. A step counts from its begin on, since a reader can
// see it before the writer knows that it is done.
type testLookupHistory[T any] struct {
	mu     sync.Mutex
	states []T
	done   int // the index of the state after the last step that has ended
}

func (h *testLookupHistory[T]) begin(state T) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.states = append(h.states, state)
}

func (h *testLookupHistory[T]) end() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.done = len(h.states) - 1
}

// now is the index of the oldest state that a call can see which begins now.
func (h *testLookupHistory[T]) now() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.done
}

// since gives the states that a call can have seen which began at from and has ended now.
func (h *testLookupHistory[T]) since(from int) []T {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.states[from:])
}

// testLookupObject is the object that a name has. The zero one says that the name is away. Each object has a
// generation and a UID of its own.
type testLookupObject struct {
	generation uint64
	uid        uint32
}

// TestLookup_OneMoment covers ADR 0069 §2: beside steps and points, each answer is an object that the name had during
// the call, and the handle and the attributes are of the same object.
func TestLookup_OneMoment(t *testing.T) {
	const (
		steps = 1000
		every = 50 // steps for each point
		name  = "x"
		d     = inode.Number(3)
	)
	fs := func() *testFS {
		b := testMake(t, testChunk)
		testStocked(t, b, func(s *testStock) {
			for i, n := range []inode.Number{2, 4} {
				r := testRecord(vfs.TypeReg, 0)
				r.UID = 1001 + uint32(i)
				s.put(n, r)
			}
			var names []dir.Entry
			for i := range 40 {
				names = append(names, dir.Entry{Number: 2, Type: vfs.TypeReg, Name: testReadsName(i)})
			}
			r := testRecord(vfs.TypeDir, inode.Root)
			r.Dir = s.names(names...)
			s.put(d, r)
		})
		// A permit has a limit of 1 s on the clock, which flushAfterFailure moves.
		return testOpen(t, b, func(o *Options) { o.TakePermit, o.ReturnPermit = nil, nil })
	}()
	var stays [2]testLookupObject
	numbers := [2]inode.Number{2, 4}
	for i, n := range numbers {
		r := fs.record(n)
		stays[i] = testLookupObject{r.Generation, r.UID}
	}

	history := &testLookupHistory[testLookupObject]{states: make([]testLookupObject, 1)}
	dh := fs.handle(d)
	finish := testLookupRun(t, 4, func() error {
		from := history.now()
		h, attr, err := fs.Lookup(context.Background(), testOwner, dh, name)
		var got testLookupObject
		switch err {
		case nil:
			n, generation, ok := inode.DecodeHandle(h)
			if !ok || uint64(n) != attr.FileID {
				return fmt.Errorf("Lookup gives the handle %x and the attributes %+v, want both of one object (ADR 0069 §2)", h, attr)
			}
			got = testLookupObject{generation, attr.UID}
		case vfs.ErrNoEnt:
		default:
			return fmt.Errorf("Lookup beside steps and points = %v, want nil or ErrNoEnt (ADR 0069 §2)", err)
		}
		if seen := history.since(from); !slices.Contains(seen, got) {
			return fmt.Errorf("Lookup gives %+v, want one of %+v, which the name had during the call (ADR 0069 §2)", got, seen)
		}
		return nil
	})

	const (
		isAway = 2
		isMade = 3
	)
	rng := rand.New(rand.NewPCG(69, 2))
	was, old := isAway, inode.Number(0)
	for i := range steps {
		// 0 and 1 are the two files that stay. isMade is a new file, which goes when it loses the name.
		next := rng.IntN(4)
		if next == was {
			next = isMade
		}
		var n inode.Number
		var state testLookupObject
		r := testRecord(vfs.TypeReg, 0)
		switch next {
		case isAway:
		case isMade:
			r.UID = 2000 + uint32(i)
			state = testLookupObject{r.Generation, r.UID}
		default:
			n, state = numbers[next], stays[next]
		}
		history.begin(state)
		fs.step(func(s *change.Step) error {
			var err error
			if next == isMade {
				if n, err = s.Create(d, r); err != nil {
					return err
				}
			}
			if next == isAway {
				err = s.Unlink(d, name)
			} else {
				err = s.Link(d, name, n, vfs.TypeReg)
			}
			if err != nil || was != isMade {
				return err
			}
			return s.Free(old, d)
		})
		history.end()
		was, old = next, n
		if i%every == every-1 {
			// Of each four points, the second fails, and the third stores what is left.
			switch i / every % 4 {
			case 1:
				// The steps can bring the directory back to the bytes of an earlier point. Such a point uploads no
				// block, so no upload of it can fail. A name that was never there gives it a new leaf.
				fs.step(func(s *change.Step) error { return s.Link(d, fmt.Sprintf("mark %d", i), 2, vfs.TypeReg) })
				fs.failPoint()
			case 2:
				fs.flushAfterFailure()
			default:
				fs.flush()
			}
		}
	}
	finish()
}

// TestLookup_NumberUsedAgain covers ADR 0069 §2: a Lookup that has read an old entry does not take the new object with
// that number for the one that the name has.
func TestLookup_NumberUsedAgain(t *testing.T) {
	const (
		d inode.Number = 3
		n inode.Number = 5 // the first file under x
	)
	b := testMake(t, testChunk)
	testStocked(t, b, func(s *testStock) {
		s.put(2, testRecord(vfs.TypeReg, 0))
		s.put(n, testRecord(vfs.TypeReg, 0))
		names := []dir.Entry{{Number: uint64(n), Type: vfs.TypeReg, Name: "x"}}
		for i := range 39 {
			names = append(names, dir.Entry{Number: 2, Type: vfs.TypeReg, Name: testReadsName(i)})
		}
		r := testRecord(vfs.TypeDir, inode.Root)
		r.Dir = s.names(names...)
		s.put(d, r)
	})
	fs := testOpen(t, b, nil)
	dh := fs.handle(d)

	// The live set now holds the leaf and the block of the records, so no later step and no point fetches them.
	fs.step(func(s *change.Step) error {
		if err := s.Unlink(d, testReadsName(0)); err != nil {
			return err
		}
		o, _, err := s.Object(d)
		if err != nil {
			return err
		}
		o.Record.Change = s.Counter()
		return s.SetRecord(d, o.Record)
	})
	leaf := testKey(fs.leafKey(d, "x"))
	before := b.gets(leaf)
	release := b.hang(leaf)
	defer release()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := testLookupBegin(ctx, fs, testOwner, dh, "x")
	testUntil(t, "Lookup fetches the leaf", func() bool { return b.gets(leaf) > before })

	fs.step(func(s *change.Step) error {
		if err := s.Unlink(d, "x"); err != nil {
			return err
		}
		return s.Free(n, d)
	})
	fs.flush() // Only now can the number be given out again.
	isUsed := false
	for i := 0; i < 300 && !isUsed; i++ {
		r := testRecord(vfs.TypeReg, 0)
		r.UID = 4001
		isUsed = fs.add(d, fmt.Sprintf("file %d", i), r) == n
	}
	if !isUsed {
		t.Fatalf("no new file got the number %d, and the test needs one", n)
	}
	r := testRecord(vfs.TypeReg, 0)
	r.UID = 4002
	z := fs.add(d, "x", r)
	fs.flush()
	want := fs.handle(z)
	select {
	case got := <-done:
		t.Fatalf("Lookup = %x, %v before its leaf came, and the test needs it to wait", got.h, got.err)
	default:
	}
	release()
	got := testGet(t, "Lookup returns when its leaf has come", done)
	if got.err != nil || !bytes.Equal(got.h, want) || got.attr.FileID != uint64(z) || got.attr.UID != 4002 {
		t.Errorf("Lookup = %x, %+v, %v, want %x, the file %d with the UID 4002 that has the name now (ADR 0069 §2)", got.h, got.attr, got.err, want, z)
	}
}

// TestLookup_Permit covers ADR 0069 §4: a Lookup that fetches asks for one permit, which is not bulk, and gives it
// back however it ends.
func TestLookup_Permit(t *testing.T) {
	const d inode.Number = 3
	b := testMake(t, testChunk)
	testStocked(t, b, func(s *testStock) {
		s.put(2, testRecord(vfs.TypeReg, 0))
		r := testRecord(vfs.TypeDir, inode.Root)
		r.Mode = 0o700
		// A few short names would be kept in the record, and the directory would have no leaf.
		names := []dir.Entry{{Number: 2, Type: vfs.TypeReg, Name: "x"}}
		for i := range 39 {
			names = append(names, dir.Entry{Number: 2, Type: vfs.TypeReg, Name: testReadsName(i)})
		}
		r.Dir = s.names(names...)
		s.put(d, r)
	})
	fs := testOpen(t, b, nil)
	h, leaf := fs.handle(d), fs.leafKey(d, "x")
	for _, tc := range []struct {
		when       string
		caller     vfs.Caller
		name       string
		isLeafLost bool
		want       error
	}{
		{"a Lookup that finds the name", testOwner, "x", false, nil},
		{"a Lookup that the policy refuses", testOther, "x", false, vfs.ErrAcces},
		{"a Lookup of a name that is not there", testOwner, "y", false, vfs.ErrNoEnt},
		{"a Lookup in a lost leaf", testOwner, "x", true, vfs.ErrIO},
	} {
		if tc.isLeafLost {
			b.lose(leaf)
		}
		fs.permits.forget()
		if got := testLookupCall(context.Background(), fs, tc.caller, h, tc.name); got.err != tc.want {
			t.Errorf("%s = %x, %v, want %v (ADR 0069 §3, §5)", tc.when, got.h, got.err, tc.want)
		}
		testFetchWantPermits(fs, tc.when, []bool{false}, 1)
	}
}

// TestLookup_EndedCall covers ADR 0069 §5: a call that has ended gets ErrJukebox, and says nothing about the data.
func TestLookup_EndedCall(t *testing.T) {
	fs, _ := testLookupLeaf(t, nil)
	d := fs.handle(3)
	fs.log.take()
	if got := testLookupCall(testErrorsEnded(), fs, testOwner, d, testReadsName(7)); got.err != vfs.ErrJukebox {
		t.Errorf("Lookup with a ctx that has ended = %x, %v, want ErrJukebox (ADR 0069 §5)", got.h, got.err)
	}
	if lines := testLookupLines(fs, testReadsName(7)); len(lines) != 0 {
		t.Errorf("the log has %+v after a call that has ended, want no such line (ADR 0069 §5)", lines)
	}
	testLookupFinds(fs, "after that", d, testReadsName(7), 2)
}
