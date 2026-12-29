package bucketfs

// Tests of Rename: ADR 0069 §5, §6 and §8, ADR 0066 §7 and §9, ADR 0026, and the comments of internal/vfs/vfs.go.

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"

	"strata/internal/dir"
	"strata/internal/inode"
	"strata/internal/vfs"
)

// testRenameDo is Rename with a limit.
func testRenameDo(fs *testFS, c vfs.Caller, from vfs.Handle, fromName string, to vfs.Handle, toName string) error {
	fs.t.Helper()
	return testRemoveWait(fs, "Rename", func() error { return fs.Rename(context.Background(), c, from, fromName, to, toName) })
}

// testRenameWantSame wants the attributes that an object had before.
func testRenameWantSame(t testing.TB, fs *testFS, what string, h vfs.Handle, before vfs.Attr) {
	t.Helper()
	if after := testMakingAttr(fs, h); !testMakingSame(after, before) {
		t.Errorf("%s is %+v, want %+v as before (vfs.FS)", what, after, before)
	}
}

// ADR 0069 §8, step 7: an object that a Rename replaces lives on if it has another name.
func TestRenameReplacesSecondName(t *testing.T) {
	fs := testOpen(t, testRemoveTwoNames(t, dir.Entry{Number: 301, Type: vfs.TypeReg, Name: "z"}), nil)
	h := fs.handle(300)
	fs.clock.set(time.Minute)
	testMutateWant(t, "Rename onto one of two names", testRenameDo(fs, testOwner, fs.Root(), "z", fs.Root(), "x"), nil, "§8")
	testRemoveWantOneLeft(t, fs, h, testStart.Add(time.Minute))
	testRemoveWantName(t, fs, inode.Root, "x", 301)
	testRemoveWantName(t, fs, inode.Root, "y", 300)
	testRemoveWantName(t, fs, inode.Root, "z", 0)
}

// ADR 0066 §9 and ADR 0069 §5: an entry that does not match its object is neither renamed nor replaced.
func TestRenameMismatch(t *testing.T) {
	for _, test := range []struct {
		reason string
		entry  vfs.FileType // of both names
		put    func(*testStock)
	}{
		{"free", vfs.TypeReg, func(*testStock) {}},
		{"type", vfs.TypeReg, func(s *testStock) { s.put(300, testRecord(vfs.TypeDir, inode.Root)) }},
		{"parent", vfs.TypeDir, func(s *testStock) { s.put(300, testRecord(vfs.TypeDir, 900)) }},
	} {
		t.Run(test.reason, func(t *testing.T) {
			b := testMake(t, testChunk)
			testStocked(t, b, func(s *testStock) {
				testMutateRoot(s, dir.Entry{Number: 300, Type: test.entry, Name: "x"}, dir.Entry{Number: 301, Type: test.entry, Name: "z"})
				test.put(s)
				s.put(301, testRecord(test.entry, inode.Root))
			})
			fs := testOpen(t, b, nil)
			for _, call := range []struct{ from, to string }{{"x", "new"}, {"z", "x"}} {
				what := "Rename of " + call.from + " to " + call.to
				testMutateWant(t, what, testRenameDo(fs, testOwner, fs.Root(), call.from, fs.Root(), call.to), vfs.ErrIO, "§8")
				testMutateWantLine(t, fs, testMutateMatchLine, slog.LevelError,
					map[string]string{"directory": "1", "inode": "300", "reason": test.reason}, "§5")
				testMutateWantNoLine(t, fs, testRemoveFreeLine, "§8")
				testRemoveWantName(t, fs, inode.Root, "x", 300)
				testRemoveWantName(t, fs, inode.Root, "z", 301)
				testRemoveWantName(t, fs, inode.Root, "new", 0)
			}
		})
	}
}

// ADR 0069 §6, *The order of refusals*, and §8, step 1: in each call, everything after what it is refused for is wrong
// too.
func TestRenameOrder(t *testing.T) {
	b := testMake(t, testChunk)
	fs := testOpen(t, b, nil)
	ro := testOpen(t, b, func(o *Options) { o.ReadOnly = true })
	root := fs.Root()
	stale := inode.EncodeHandle(inode.Root, fs.record(inode.Root).Generation+1)
	tooLong := strings.Repeat("a", 256)
	bad := testMakingMalformed
	for _, test := range []struct {
		what     string
		fs       *testFS
		from     vfs.Handle
		fromName string
		to       vfs.Handle
		toName   string
		want     error
	}{
		{"a read-only mount", ro, root, "nothing", root, "new", vfs.ErrROFS},
		{"a read-only mount, and all else wrong", ro, bad, "", bad, tooLong, vfs.ErrROFS},
		{"an empty fromName", fs, bad, "", bad, tooLong, vfs.ErrInval},
		{"a fromName of 256 bytes", fs, bad, tooLong, bad, "", vfs.ErrNameTooLong},
		{"an empty toName", fs, bad, "nothing", bad, "", vfs.ErrInval},
		{"a toName of 256 bytes", fs, bad, "nothing", bad, tooLong, vfs.ErrNameTooLong},
		{"a malformed source handle", fs, bad, "nothing", stale, "new", vfs.ErrBadHandle},
		{"a stale source handle", fs, stale, "nothing", root, "new", vfs.ErrStale},
		{"a malformed target handle", fs, root, "nothing", bad, "new", vfs.ErrBadHandle},
		{"a stale target handle", fs, root, "nothing", stale, "new", vfs.ErrStale},
	} {
		testMutateWant(t, "Rename with "+test.what, testRenameDo(test.fs, testOwner, test.from, test.fromName, test.to, test.toName), test.want, "§6")
	}
}

// ADR 0069 §8, step 7, and vfs.FS: what a Rename does to the object, to the one that it replaces, and to both
// directories.
func TestRenameMoves(t *testing.T) {
	const none = vfs.FileType(0)
	now := testStart.Add(time.Minute)
	for _, test := range []struct {
		what            string
		moved, replaced vfs.FileType
	}{
		{"a file", vfs.TypeReg, none},
		{"a symlink", vfs.TypeLnk, none},
		{"a directory", vfs.TypeDir, none},
		{"a file onto a file", vfs.TypeReg, vfs.TypeReg},
		{"a symlink onto a file", vfs.TypeLnk, vfs.TypeReg},
		{"a file onto a symlink", vfs.TypeReg, vfs.TypeLnk},
		{"a directory onto an empty one", vfs.TypeDir, vfs.TypeDir},
	} {
		for _, isOther := range []bool{false, true} {
			where := "in one directory"
			if isOther {
				where = "to another directory"
			}
			t.Run(test.what+" "+where, func(t *testing.T) {
				fs := testOpen(t, testMake(t, testChunk), nil)
				from := fs.add(inode.Root, "from", testRecord(vfs.TypeDir, inode.Root))
				to := from
				if isOther {
					to = fs.add(inode.Root, "to", testRecord(vfs.TypeDir, inode.Root))
				}
				add := func(d inode.Number, name string, kind vfs.FileType) inode.Number {
					if kind == vfs.TypeLnk {
						return fs.addLink(d, name, "target")
					}
					r := testRecord(kind, d)
					if kind == vfs.TypeReg {
						r.Exclusive, r.Verifier = true, testMakingVerf
					}
					return fs.add(d, name, r)
				}
				moved := add(from, "old", test.moved)
				h := fs.handle(moved)
				before := testMakingAttr(fs, h)
				var replaced vfs.Handle
				if test.replaced != none {
					replaced = fs.handle(add(to, "new", test.replaced))
				}

				fs.clock.set(time.Minute)
				err := testRenameDo(fs, testOwner, fs.handle(from), "old", fs.handle(to), "new")
				testMutateWant(t, "Rename", err, nil, "§8")
				testRemoveWantName(t, fs, from, "old", 0)
				testRemoveWantName(t, fs, to, "new", moved)
				if test.replaced != none {
					testRemoveWantStale(t, fs, "the replaced object", replaced)
				}

				// Of the moved object, only the ctime changes.
				want := before
				want.CTime = now
				if got := testMakingAttr(fs, h); !testMakingSame(got, want) {
					t.Errorf("the moved object is %+v, want %+v (ADR 0069 §8)", got, want)
				}
				r := fs.record(moved)
				if test.moved == vfs.TypeReg && (!r.Exclusive || r.Verifier != testMakingVerf) {
					t.Errorf("the moved file has the verifier %v, %v, want %v (vfs.FS)", r.Exclusive, r.Verifier, testMakingVerf)
				}
				if test.moved == vfs.TypeDir && r.Parent != to {
					t.Errorf("the moved directory has the parent %d, want %d (ADR 0069 §8)", r.Parent, to)
				}

				// A directory has 2 links, and one more for each directory in it. The replaced one is gone.
				links := uint32(2)
				if test.moved == vfs.TypeDir {
					links = 3
				}
				target := testMakingAttr(fs, fs.handle(to))
				testMakingWantMoved(t, "the target directory", target, now)
				if target.NLink != links {
					t.Errorf("the target directory has %d links, want %d (ADR 0069 §8)", target.NLink, links)
				}
				if isOther {
					source := testMakingAttr(fs, fs.handle(from))
					testMakingWantMoved(t, "the source directory", source, now)
					if source.NLink != 2 {
						t.Errorf("the source directory has %d links, want 2 (ADR 0069 §8)", source.NLink)
					}
				}
			})
		}
	}
}

// ADR 0069 §8, steps 1, 4 and 6: what a Rename refuses. It then changes nothing.
func TestRenameRefusals(t *testing.T) {
	const notUTF8 = "a\xff"
	names := map[string]inode.Number{"file": 300, "other": 301, "empty": 302, "full": 303, "lost": 5000, notUTF8: 305}
	b := testMake(t, testChunk)
	testStocked(t, b, func(s *testStock) {
		testMutateRoot(s, dir.Entry{Number: 300, Type: vfs.TypeReg, Name: "file"}, dir.Entry{Number: 301, Type: vfs.TypeReg, Name: "other"},
			dir.Entry{Number: 302, Type: vfs.TypeDir, Name: "empty"}, dir.Entry{Number: 303, Type: vfs.TypeDir, Name: "full"},
			dir.Entry{Number: 5000, Type: vfs.TypeReg, Name: "lost"}, dir.Entry{Number: 305, Type: vfs.TypeReg, Name: notUTF8})
		for _, n := range []inode.Number{300, 301, 304, 305, 5000} {
			s.put(n, testRecord(vfs.TypeReg, 0))
		}
		s.put(302, testRecord(vfs.TypeDir, inode.Root))
		full := testRecord(vfs.TypeDir, inode.Root)
		full.Dir = s.names(dir.Entry{Number: 304, Type: vfs.TypeReg, Name: "in"})
		s.put(303, full)
	})
	fs := testOpen(t, b, nil)
	t.Cleanup(b.lose(fs.inodeKey(5000)))
	root, file := fs.Root(), fs.handle(300)
	before := testMakingAttr(fs, root)
	fs.clock.set(time.Minute)
	for _, test := range []struct {
		what     string
		from     vfs.Handle
		fromName string
		to       vfs.Handle
		toName   string
		want     error
	}{
		{"a directory onto a file", root, "empty", root, "file", vfs.ErrNotDir},
		{"a file onto an empty directory", root, "file", root, "empty", vfs.ErrIsDir},
		{"a file onto a full directory", root, "file", root, "full", vfs.ErrIsDir},
		{"a directory onto a full directory", root, "empty", root, "full", vfs.ErrNotEmpty},
		{"a name that is not there", root, "nothing", root, "file", vfs.ErrNoEnt},
		{"a name that is not there onto one whose record is lost", root, "nothing", root, "lost", vfs.ErrNoEnt},
		{"a name in a file", file, "x", root, "new", vfs.ErrNotDir},
		{"a file to a name in a file", root, "other", file, "new", vfs.ErrNotDir},
		{"a file to a name that is not UTF-8", root, "file", root, "b\xff", vfs.ErrInval},
		{"a file to .snapshot in the root directory", root, "file", root, ".snapshot", vfs.ErrInval},
	} {
		testMutateWant(t, "Rename of "+test.what, testRenameDo(fs, testOwner, test.from, test.fromName, test.to, test.toName), test.want, "§8")
		for _, message := range []string{testMutateBrokenCallLine, testMutateBrokenStepLine, testMutateLostLine} {
			testMutateWantNoLine(t, fs, message, "§5")
		}
	}
	for name, n := range names {
		testRemoveWantName(t, fs, inode.Root, name, n)
	}
	if got := testMakingCount(fs, inode.Root); int(got) != len(names) {
		t.Errorf("after the refused calls the root directory has %d names, want %d (ADR 0069 §8)", got, len(names))
	}
	testRenameWantSame(t, fs, "after the refused calls the root directory", root, before)

	// The two names that are refused above are good in these places.
	testMutateWant(t, "Rename of a name that is not UTF-8", testRenameDo(fs, testOwner, root, notUTF8, root, "good"), nil, "§8")
	testRemoveWantName(t, fs, inode.Root, notUTF8, 0)
	testRemoveWantName(t, fs, inode.Root, "good", 305)
	testMutateWant(t, "Rename to .snapshot in another directory", testRenameDo(fs, testOwner, root, "file", fs.handle(302), ".snapshot"), nil, "§8")
	testRemoveWantName(t, fs, 302, ".snapshot", 300)
}

// ADR 0069 §8, step 5: a directory does not move into itself, or below itself.
func TestRenameIntoItself(t *testing.T) {
	fs := testOpen(t, testMake(t, testChunk), nil)
	a := fs.add(inode.Root, "a", testRecord(vfs.TypeDir, inode.Root))
	b := fs.add(a, "b", testRecord(vfs.TypeDir, a))
	c := fs.add(b, "c", testRecord(vfs.TypeDir, b))
	all := []inode.Number{inode.Root, a, b, c}
	before := make(map[inode.Number]vfs.Attr)
	for _, n := range all {
		before[n] = testMakingAttr(fs, fs.handle(n))
	}
	fs.clock.set(time.Minute)
	for _, to := range []inode.Number{a, b, c} {
		err := testRenameDo(fs, testOwner, fs.Root(), "a", fs.handle(to), "new")
		testMutateWant(t, fmt.Sprintf("Rename of the directory %d into %d", a, to), err, vfs.ErrInval, "§8")
		testRemoveWantName(t, fs, to, "new", 0)
		for _, n := range all {
			testRenameWantSame(t, fs, fmt.Sprintf("the directory %d", n), fs.handle(n), before[n])
		}
	}
	testRemoveWantName(t, fs, inode.Root, "a", a)
	testRemoveWantName(t, fs, a, "b", b)
	testRemoveWantName(t, fs, b, "c", c)
	for n, want := range map[inode.Number]inode.Number{a: inode.Root, b: a, c: b} {
		if got := fs.record(n).Parent; got != want {
			t.Errorf("the directory %d has the parent %d, want %d as before (ADR 0069 §8)", n, got, want)
		}
	}
}

// ADR 0069 §8, step 4, ADR 0026 §2 and vfs.FS: a name onto itself, and onto another name of the same object.
func TestRenameSameName(t *testing.T) {
	t.Run("one name", func(t *testing.T) {
		fs := testOpen(t, testMake(t, testChunk), nil)
		sticky := testRecord(vfs.TypeDir, inode.Root)
		sticky.Mode, sticky.UID = 0o1777, 800
		for _, test := range []struct {
			what string
			c    vfs.Caller
			d    inode.Number
		}{
			{"in a directory of the caller", testOwner, inode.Root},
			{"in a sticky directory of somebody else", testOther, fs.add(inode.Root, "sticky", sticky)},
		} {
			// The file is of testOwner, so testOther may not take its name out of the sticky directory.
			n := fs.add(test.d, "x", testRecord(vfs.TypeReg, 0))
			d, h := fs.handle(test.d), fs.handle(n)
			dirBefore, before := testMakingAttr(fs, d), testMakingAttr(fs, h)
			fs.clock.set(fs.clock.Now().Sub(testStart) + time.Minute)
			testMutateWant(t, "Rename of a name onto itself "+test.what, testRenameDo(fs, test.c, d, "x", d, "x"), nil, "§8")
			testRemoveWantName(t, fs, test.d, "x", n)
			testRenameWantSame(t, fs, "the directory", d, dirBefore)
			testRenameWantSame(t, fs, "the file", h, before)
		}
	})
	t.Run("two names of one file", func(t *testing.T) {
		fs := testOpen(t, testRemoveTwoNames(t), nil)
		h := fs.handle(300)
		dirBefore, before := testMakingAttr(fs, fs.Root()), testMakingAttr(fs, h)
		fs.clock.set(time.Minute)
		testMutateWant(t, "Rename onto another name of the file", testRenameDo(fs, testOwner, fs.Root(), "x", fs.Root(), "y"), nil, "§8")
		testRemoveWantName(t, fs, inode.Root, "x", 300)
		testRemoveWantName(t, fs, inode.Root, "y", 300)
		testRenameWantSame(t, fs, "the directory", fs.Root(), dirBefore)
		testRenameWantSame(t, fs, "the file", h, before)
	})
}

// ADR 0069 §8, step 3, and ADR 0026 §1 and §2: a sticky source judges the moved object, and a sticky target the
// replaced one.
func TestRenameSticky(t *testing.T) {
	fs := testOpen(t, testMake(t, testChunk), nil)
	r := testRecord(vfs.TypeDir, inode.Root)
	r.Mode = 0o1777
	sticky := fs.add(inode.Root, "sticky", r)
	r = testRecord(vfs.TypeDir, inode.Root)
	r.Mode = 0o777
	open := fs.add(inode.Root, "open", r)
	const own, foreign = 700, 800 // testOther is 700
	for i, test := range []struct {
		what            string
		from, to        inode.Number
		moved, replaced uint32 // the owners
		want            error
	}{
		{"a foreign file out of a sticky directory", sticky, open, foreign, own, vfs.ErrPerm},
		{"an own file out of a sticky directory", sticky, open, own, foreign, nil},
		{"a file onto a foreign one in a sticky directory", open, sticky, own, foreign, vfs.ErrPerm},
		{"a file onto an own one in a sticky directory", open, sticky, foreign, own, nil},
	} {
		oldName, newName := fmt.Sprintf("old %d", i), fmt.Sprintf("new %d", i)
		file := testRecord(vfs.TypeReg, 0)
		file.UID = test.moved
		moved := fs.add(test.from, oldName, file)
		file = testRecord(vfs.TypeReg, 0)
		file.UID = test.replaced
		replaced := fs.add(test.to, newName, file)
		err := testRenameDo(fs, testOther, fs.handle(test.from), oldName, fs.handle(test.to), newName)
		testMutateWant(t, "Rename of "+test.what, err, test.want, "§8")
		if test.want == nil {
			testRemoveWantName(t, fs, test.from, oldName, 0)
			testRemoveWantName(t, fs, test.to, newName, moved)
		} else {
			testRemoveWantName(t, fs, test.from, oldName, moved)
			testRemoveWantName(t, fs, test.to, newName, replaced)
		}
	}
}

// ADR 0069 §8, steps 3 and 4: the policy comes first. So somebody who may not write in one of the directories does not
// learn if a name is there, and a name onto itself needs the permission too.
func TestRenamePermissionFirst(t *testing.T) {
	fs := testOpen(t, testMake(t, testChunk), nil)
	r := testRecord(vfs.TypeDir, inode.Root)
	r.Mode = 0o700
	closed := fs.add(inode.Root, "closed", r)
	r = testRecord(vfs.TypeDir, inode.Root)
	r.Mode = 0o777
	open := fs.add(inode.Root, "open", r)
	inClosed := fs.add(closed, "x", testRecord(vfs.TypeReg, 0))
	inOpen := fs.add(open, "x", testRecord(vfs.TypeReg, 0))
	closedHandle, openHandle := fs.handle(closed), fs.handle(open)
	closedBefore, openBefore := testMakingAttr(fs, closedHandle), testMakingAttr(fs, openHandle)
	fs.clock.set(time.Minute)
	for _, test := range []struct {
		what     string
		from     vfs.Handle
		fromName string
		to       vfs.Handle
		toName   string
	}{
		{"a name that is there out of a closed directory", closedHandle, "x", openHandle, "new"},
		{"a name that is not there out of a closed directory", closedHandle, "nothing", openHandle, "new"},
		{"a name that is there into a closed directory", openHandle, "x", closedHandle, "new"},
		{"a name that is not there into a closed directory", openHandle, "nothing", closedHandle, "new"},
		{"a name onto itself in a closed directory", closedHandle, "x", closedHandle, "x"},
	} {
		err := testRenameDo(fs, testOther, test.from, test.fromName, test.to, test.toName)
		testMutateWant(t, "Rename of "+test.what, err, vfs.ErrAcces, "§8")
		testRenameWantSame(t, fs, "the closed directory", closedHandle, closedBefore)
		testRenameWantSame(t, fs, "the open directory", openHandle, openBefore)
		testRemoveWantName(t, fs, closed, "x", inClosed)
		testRemoveWantName(t, fs, open, "x", inOpen)
		testRemoveWantName(t, fs, closed, "new", 0)
		testRemoveWantName(t, fs, open, "new", 0)
	}
}

// ADR 0069 §5: the line names the object whose record is lost, be it the moved one or the replaced one, and never a
// directory.
func TestRenameLineNamesTheObject(t *testing.T) {
	for _, test := range []struct {
		what string
		lost inode.Number
	}{
		{"moved", 5000},
		{"replaced", 6000},
	} {
		t.Run(test.what, func(t *testing.T) {
			b := testMake(t, testChunk)
			testStocked(t, b, func(s *testStock) {
				testMutateRoot(s, dir.Entry{Number: 5000, Type: vfs.TypeReg, Name: "x"}, dir.Entry{Number: 6000, Type: vfs.TypeReg, Name: "y"})
				s.put(5000, testRecord(vfs.TypeReg, 0))
				s.put(6000, testRecord(vfs.TypeReg, 0))
			})
			fs := testOpen(t, b, nil)
			key := fs.inodeKey(test.lost)
			b.lose(key)
			err := testRenameDo(fs, testOwner, fs.Root(), "x", fs.Root(), "y")
			testMutateWant(t, "Rename with a lost record of the "+test.what+" object", err, vfs.ErrIO, "§8")
			testMutateWantLine(t, fs, testMutateLostLine, slog.LevelError,
				map[string]string{"inode": fmt.Sprint(test.lost), "reason": "missing", "kind": "inode-file", "block": key}, "§5")
			testRemoveWantName(t, fs, inode.Root, "x", 5000)
			testRemoveWantName(t, fs, inode.Root, "y", 6000)
		})
	}
}

// ADR 0069 §6, step 2, and §8, step 5: a directory gets another parent, with a stored tree and no cache. So the runs of
// the step lack blocks before and after the call has the move lock.
func TestRenameCold(t *testing.T) {
	b := testMake(t, testChunk)
	testStocked(t, b, func(s *testStock) {
		testMutateRoot(s, dir.Entry{Number: 300, Type: vfs.TypeDir, Name: "a"}, dir.Entry{Number: 600, Type: vfs.TypeDir, Name: "b"})
		// 41 names take more than the 96 bytes that a record has room for, so a has a leaf.
		entries := []dir.Entry{{Number: 900, Type: vfs.TypeDir, Name: "moved"}}
		for i := range 40 {
			n := 2000 + i
			s.put(inode.Number(n), testRecord(vfs.TypeReg, 0))
			entries = append(entries, dir.Entry{Number: uint64(n), Type: vfs.TypeReg, Name: fmt.Sprintf("file %d", i)})
		}
		a := testRecord(vfs.TypeDir, inode.Root)
		a.Dir, a.NLink = s.names(entries...), 3
		s.put(300, a)
		s.put(600, testRecord(vfs.TypeDir, inode.Root))
		s.put(900, testRecord(vfs.TypeDir, 300))
	})
	fs := testOpen(t, b, nil)
	a, to, moved := fs.handle(300), fs.handle(600), fs.handle(900)
	testMutateWant(t, "Rename of a directory in a stored tree", testRenameDo(fs, testOwner, a, "moved", to, "new"), nil, "§8")
	testRemoveWantName(t, fs, 300, "moved", 0)
	testRemoveWantName(t, fs, 600, "new", 900)
	if up := testMakingLookup(fs, moved, ".."); up.err != nil || !bytes.Equal(up.h, to) {
		t.Errorf("Lookup of .. in the moved directory = %x, %v, want its new parent %x (ADR 0069 §3)", up.h, up.err, to)
	}
	if got := testMakingAttr(fs, a).NLink; got != 2 {
		t.Errorf("the old parent has %d links, want 2 (ADR 0069 §8)", got)
	}
	if got := testMakingAttr(fs, to).NLink; got != 3 {
		t.Errorf("the new parent has %d links, want 3 (ADR 0069 §8)", got)
	}
}

// ADR 0069 §6, step 2: two directories that move into each other at once would make a loop. The move lock lets one move
// at a time, and the second one is then refused.
func TestRenameOpposite(t *testing.T) {
	// No call waits for a point, so the rounds are quick.
	fs := testOpen(t, testMake(t, testChunk), func(o *Options) { o.AsyncNamespace = true })
	names := [2]string{"a", "b"}
	var numbers [2]inode.Number
	var handles [2]vfs.Handle
	for i, name := range names {
		numbers[i] = fs.add(inode.Root, name, testRecord(vfs.TypeDir, inode.Root))
		handles[i] = fs.handle(numbers[i])
	}
	for round := range 100 {
		start := make(chan struct{})
		var done [2]chan error
		for i := range 2 {
			done[i] = make(chan error, 1)
			go func() {
				<-start
				done[i] <- fs.Rename(context.Background(), testOwner, fs.Root(), names[i], handles[1-i], names[i])
			}()
		}
		close(start)
		var errs [2]error
		for i := range 2 {
			errs[i] = testGet(t, "each Rename returns (ADR 0069 §6)", done[i])
		}
		winner := 0
		if errs[0] != nil {
			winner = 1
		}
		if errs[winner] != nil || errs[1-winner] != vfs.ErrInval {
			t.Fatalf("in round %d the two calls gave %v and %v, want nil for one and ErrInval for the other (ADR 0069 §8)", round, errs[0], errs[1])
		}
		testRemoveWantName(t, fs, inode.Root, names[winner], 0)
		testRemoveWantName(t, fs, numbers[1-winner], names[winner], numbers[winner])
		testRemoveWantName(t, fs, inode.Root, names[1-winner], numbers[1-winner])
		err := testRenameDo(fs, testOwner, handles[1-winner], names[winner], fs.Root(), names[winner])
		if err != nil {
			t.Fatalf("in round %d the way back gave %v, want nil (ADR 0069 §8)", round, err)
		}
	}
	// 2, and one for each of the two directories.
	if got := testMakingAttr(fs, fs.Root()).NLink; got != 4 {
		t.Errorf("after all rounds the root directory has %d links, want 4 (ADR 0069 §8)", got)
	}
}

// ADR 0069 §6, step 4: a Rename that has returned is stored.
func TestRenameDurable(t *testing.T) {
	b := testMake(t, testChunk)
	fs := testOpen(t, b, nil)
	n := fs.add(inode.Root, "old", testRecord(vfs.TypeReg, 0))
	fs.flush()
	testMutateWant(t, "Rename", testRenameDo(fs, testOwner, fs.Root(), "old", fs.Root(), "new"), nil, "§8")
	ro := testOpen(t, b, func(o *Options) { o.ReadOnly = true })
	if e, ok := testMutateStoredName(ro, inode.Root, "new"); !ok || inode.Number(e.Number) != n {
		t.Errorf("a second mount has for the new name the entry %+v, %v, want the number %d (ADR 0069 §6)", e, ok, n)
	}
	if e, ok := testMutateStoredName(ro, inode.Root, "old"); ok {
		t.Errorf("a second mount has for the old name the entry %+v, want none (ADR 0069 §6)", e)
	}
}

// ADR 0069 §4 and §6: Rename has no look, so it takes the one permit of Enter and gives none back.
func TestRenamePermits(t *testing.T) {
	b := testMake(t, testChunk)
	testStocked(t, b, func(s *testStock) {
		testMutateRoot(s, dir.Entry{Number: 300, Type: vfs.TypeReg, Name: "old"})
		s.put(300, testRecord(vfs.TypeReg, 0))
	})
	fs := testOpen(t, b, nil)
	fs.permits.forget()
	err := testRenameDo(fs, testOwner, fs.Root(), "old", fs.Root(), "new")
	testMakingWantPermits(t, fs, "Rename", []bool{false}, 0)
	testMutateWant(t, "Rename", err, nil, "§8")
}
