package bucketfs

// Tests of Remove and Rmdir: ADR 0069 §5, §6 and §8, ADR 0066 §9, and the comments of internal/vfs/vfs.go.

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"

	"strata/internal/change"
	"strata/internal/dir"
	"strata/internal/inode"
	"strata/internal/vfs"
)

// testRemoveFreeLine is the line for the removal of an entry whose record is free.
const testRemoveFreeLine = "a name without an object was removed"

// testRemoveWait makes a call that gives only an error, with a limit.
func testRemoveWait(fs *testFS, what string, call func() error) error {
	fs.t.Helper()
	done := make(chan error, 1)
	go func() { done <- call() }()
	return testGet(fs.t, what+" returns (ADR 0069 §6)", done)
}

// testRemoveFile is Remove with a limit.
func testRemoveFile(fs *testFS, c vfs.Caller, d vfs.Handle, name string) error {
	fs.t.Helper()
	return testRemoveWait(fs, "Remove", func() error { return fs.Remove(context.Background(), c, d, name) })
}

// testRemoveDir is Rmdir with a limit.
func testRemoveDir(fs *testFS, c vfs.Caller, d vfs.Handle, name string) error {
	fs.t.Helper()
	return testRemoveWait(fs, "Rmdir", func() error { return fs.Rmdir(context.Background(), c, d, name) })
}

// testRemoveKind is one of the two calls.
type testRemoveKind struct {
	name string
	call func(fs *testFS, c vfs.Caller, d vfs.Handle, name string) error
}

var testRemoveKinds = []testRemoveKind{{"Remove", testRemoveFile}, {"Rmdir", testRemoveDir}}

// testRemoveWantStale wants that the object of a handle is gone.
func testRemoveWantStale(t testing.TB, fs *testFS, what string, h vfs.Handle) {
	t.Helper()
	_, err := fs.getAttr(context.Background(), h)
	testMutateWant(t, "GetAttr of "+what, err, vfs.ErrStale, "§8")
}

// testRemoveWantName wants that d has this name for the object n, or not at all if n is 0.
func testRemoveWantName(t testing.TB, fs *testFS, d inode.Number, name string, n inode.Number) {
	t.Helper()
	if e, ok := testMutateName(fs, d, name); ok != (n != 0) || ok && inode.Number(e.Number) != n {
		t.Errorf("the directory %d has for %q the entry %+v, %v, want the number %d, where 0 is no entry (ADR 0069 §8)", d, name, e, ok, n)
	}
}

// ADR 0069 §8 and vfs.FS: what each call removes, and what it does to the directory.
func TestRemoveKinds(t *testing.T) {
	for _, test := range []struct {
		what string
		kind testRemoveKind
		add  func(fs *testFS) inode.Number
	}{
		{"a file", testRemoveKinds[0], func(fs *testFS) inode.Number { return fs.add(inode.Root, "x", testRecord(vfs.TypeReg, 0)) }},
		{"a symlink", testRemoveKinds[0], func(fs *testFS) inode.Number { return fs.addLink(inode.Root, "x", "target") }},
		{"a directory", testRemoveKinds[1], func(fs *testFS) inode.Number { return fs.add(inode.Root, "x", testRecord(vfs.TypeDir, inode.Root)) }},
	} {
		t.Run(test.what, func(t *testing.T) {
			fs := testOpen(t, testMake(t, testChunk), nil)
			// Another directory, so that the count of links is not the least one.
			other := fs.add(inode.Root, "other", testRecord(vfs.TypeDir, inode.Root))
			h := fs.handle(test.add(fs))
			fs.clock.set(time.Minute)
			testMutateWant(t, test.kind.name+" of "+test.what, test.kind.call(fs, testOwner, fs.Root(), "x"), nil, "§8")
			testRemoveWantStale(t, fs, test.what+" that was removed", h)
			testRemoveWantName(t, fs, inode.Root, "x", 0)
			testRemoveWantName(t, fs, inode.Root, "other", other)
			attr := testMakingAttr(fs, fs.Root())
			testMakingWantMoved(t, "the directory", attr, testStart.Add(time.Minute))
			// 2, and one for the directory other. The one for x is gone if x was a directory.
			if attr.NLink != 3 {
				t.Errorf("the directory has %d links, want 3 (ADR 0069 §8)", attr.NLink)
			}
		})
	}
}

// ADR 0069 §8 and vfs.FS: each call refuses the objects of the other one, and Rmdir a directory with names.
func TestRemoveRefusals(t *testing.T) {
	fs := testOpen(t, testMake(t, testChunk), nil)
	numbers := map[string]inode.Number{
		"file":  fs.add(inode.Root, "file", testRecord(vfs.TypeReg, 0)),
		"link":  fs.addLink(inode.Root, "link", "target"),
		"empty": fs.add(inode.Root, "empty", testRecord(vfs.TypeDir, inode.Root)),
		"full":  fs.add(inode.Root, "full", testRecord(vfs.TypeDir, inode.Root)),
	}
	fs.add(numbers["full"], "in", testRecord(vfs.TypeReg, 0))
	before := testMakingAttr(fs, fs.Root())
	fs.clock.set(time.Minute)
	for _, test := range []struct {
		kind testRemoveKind
		name string
		want error
	}{
		{testRemoveKinds[0], "empty", vfs.ErrIsDir},
		{testRemoveKinds[0], "full", vfs.ErrIsDir},
		{testRemoveKinds[0], "nothing", vfs.ErrNoEnt},
		{testRemoveKinds[1], "file", vfs.ErrNotDir},
		{testRemoveKinds[1], "link", vfs.ErrNotDir},
		{testRemoveKinds[1], "full", vfs.ErrNotEmpty},
		{testRemoveKinds[1], "nothing", vfs.ErrNoEnt},
	} {
		testMutateWant(t, test.kind.name+" of "+test.name, test.kind.call(fs, testOwner, fs.Root(), test.name), test.want, "§8")
		testRemoveWantName(t, fs, inode.Root, test.name, numbers[test.name])
	}
	if after := testMakingAttr(fs, fs.Root()); !testMakingSame(after, before) {
		t.Errorf("after the refused calls the directory is %+v, want %+v as before (vfs.FS)", after, before)
	}
}

// ADR 0069 §8: Rmdir judges the count of the newest state, and not that of the stored one.
func TestRemoveCountOfTheNewestState(t *testing.T) {
	b := testMake(t, testChunk)
	testStocked(t, b, func(s *testStock) {
		testMutateRoot(s, dir.Entry{Number: 300, Type: vfs.TypeDir, Name: "filled"}, dir.Entry{Number: 301, Type: vfs.TypeDir, Name: "emptied"})
		s.put(300, testRecord(vfs.TypeDir, inode.Root))
		emptied := testRecord(vfs.TypeDir, inode.Root)
		emptied.Dir = s.names(dir.Entry{Number: 302, Type: vfs.TypeReg, Name: "in"})
		s.put(301, emptied)
		s.put(302, testRecord(vfs.TypeReg, 0))
	})
	fs := testOpen(t, b, nil)
	fs.add(300, "in", testRecord(vfs.TypeReg, 0))
	fs.step(func(s *change.Step) error {
		if err := s.Unlink(301, "in"); err != nil {
			return err
		}
		return s.Free(302, 301)
	})
	testMutateWant(t, "Rmdir of a directory that is full only in the sets", testRemoveDir(fs, testOwner, fs.Root(), "filled"), vfs.ErrNotEmpty, "§8")
	testRemoveWantName(t, fs, inode.Root, "filled", 300)
	testMutateWant(t, "Rmdir of a directory that was emptied only in the sets", testRemoveDir(fs, testOwner, fs.Root(), "emptied"), nil, "§8")
	testRemoveWantName(t, fs, inode.Root, "emptied", 0)
}

// vfs.FS and ADR 0066 §7: a removal does not refuse a name because it is not UTF-8.
func TestRemoveNames(t *testing.T) {
	const name = "a\xff"
	b := testMake(t, testChunk)
	testStocked(t, b, func(s *testStock) {
		testMutateRoot(s, dir.Entry{Number: 300, Type: vfs.TypeReg, Name: name})
		s.put(300, testRecord(vfs.TypeReg, 0))
	})
	fs := testOpen(t, b, nil)
	for _, k := range testRemoveKinds {
		testMutateWant(t, k.name+` of "."`, k.call(fs, testOwner, fs.Root(), "."), vfs.ErrInval, "§6")
	}
	testMutateWant(t, "Remove of a stored name that is not UTF-8", testRemoveFile(fs, testOwner, fs.Root(), name), nil, "§8")
	testRemoveWantName(t, fs, inode.Root, name, 0)
}

// vfs.FS and ADR 0026 §1: in a sticky directory only root, its owner and the owner of the object take a name away.
func TestRemoveSticky(t *testing.T) {
	third := vfs.Caller{UID: 800, GID: 800}
	fs := testOpen(t, testMake(t, testChunk), nil)
	r := testRecord(vfs.TypeDir, inode.Root)
	r.Mode = 0o1777
	d := fs.add(inode.Root, "sticky", r)
	h := fs.handle(d)
	for _, test := range []struct {
		what string
		c    vfs.Caller
		want error
	}{
		{"somebody else", testOther, vfs.ErrPerm},
		{"the owner of the object", third, nil},
		{"the owner of the directory", testOwner, nil},
		{"root", vfs.Caller{}, nil},
	} {
		for _, k := range testRemoveKinds {
			object := testRecord(vfs.TypeReg, 0)
			if k.name == "Rmdir" {
				object = testRecord(vfs.TypeDir, d)
			}
			object.UID, object.GID = third.UID, third.GID
			name := k.name + " by " + test.what
			n := fs.add(d, name, object)
			testMutateWant(t, name, k.call(fs, test.c, h, name), test.want, "§8")
			if test.want == nil {
				n = 0
			}
			testRemoveWantName(t, fs, d, name, n)
		}
	}
}

// ADR 0069 §6 and §8: the handle of a file is no directory, and that is no fault of strata.
func TestRemoveNotADirectory(t *testing.T) {
	fs := testOpen(t, testMake(t, testChunk), nil)
	file := fs.handle(fs.add(inode.Root, "file", testRecord(vfs.TypeReg, 0)))
	for _, k := range testRemoveKinds {
		testMutateWant(t, k.name+" in a file", k.call(fs, testOwner, file, "x"), vfs.ErrNotDir, "§8")
	}
	testMutateWantNoLine(t, fs, testMutateBrokenCallLine, "§5")
	testMutateWantNoLine(t, fs, testMutateBrokenStepLine, "§5")
}

// ADR 0069 §8, *An entry whose record is free*, and ADR 0066 §9.
func TestRemoveFreeRecord(t *testing.T) {
	for _, test := range []struct {
		what         string
		entry        vfs.FileType
		fits, other  testRemoveKind
		otherWant    error
		links, after uint32 // of the directory
	}{
		{"a file", vfs.TypeReg, testRemoveKinds[0], testRemoveKinds[1], vfs.ErrNotDir, 2, 2},
		{"a symlink", vfs.TypeLnk, testRemoveKinds[0], testRemoveKinds[1], vfs.ErrNotDir, 2, 2},
		{"a directory", vfs.TypeDir, testRemoveKinds[1], testRemoveKinds[0], vfs.ErrIsDir, 3, 2},
		{"a directory that no link counts", vfs.TypeDir, testRemoveKinds[1], testRemoveKinds[0], vfs.ErrIsDir, 2, 2},
	} {
		t.Run(test.what, func(t *testing.T) {
			b := testMake(t, testChunk)
			testStocked(t, b, func(s *testStock) {
				root := s.record(inode.Root)
				root.Dir = s.names(dir.Entry{Number: 300, Type: test.entry, Name: "x"})
				root.NLink, root.Mode = test.links, 0o1777
				s.put(inode.Root, root)
			})
			fs := testOpen(t, b, nil)
			testMutateWant(t, test.other.name, test.other.call(fs, testOwner, fs.Root(), "x"), test.otherWant, "§8")
			testMutateWant(t, test.fits.name+" by somebody else in a sticky directory", test.fits.call(fs, testOther, fs.Root(), "x"), vfs.ErrPerm, "§8")
			testMutateWantNoLine(t, fs, testRemoveFreeLine, "§5")
			if e, ok := testMutateName(fs, inode.Root, "x"); !ok || e.Number != 300 {
				t.Fatalf("after two refused calls the entry is %+v, %v, want the number 300 (ADR 0069 §8)", e, ok)
			}

			fs.log.take()
			testMutateWant(t, test.fits.name, test.fits.call(fs, testOwner, fs.Root(), "x"), nil, "§8")
			testRemoveWantName(t, fs, inode.Root, "x", 0)
			testMutateWantLine(t, fs, testRemoveFreeLine, slog.LevelWarn, map[string]string{"directory": "1", "inode": "300"}, "§5")
			testMutateWantNoLine(t, fs, testMutateMatchLine, "§5")
			if got := testMakingAttr(fs, fs.Root()).NLink; got != test.after {
				t.Errorf("the directory has %d links after %d, want %d (ADR 0069 §8)", got, test.links, test.after)
			}
		})
	}
}

// testRemoveBegin starts the call of a kind on a goroutine of its own, with a ctx that the test can end.
func testRemoveBegin(ctx context.Context, fs *testFS, k testRemoveKind, d vfs.Handle, name string) <-chan error {
	call := fs.Remove
	if k.name == "Rmdir" {
		call = fs.Rmdir
	}
	done := make(chan error, 1)
	go func() { done <- call(ctx, testOwner, d, name) }()
	return done
}

// ADR 0069 §5 and §8, *An entry whose record is free*: the line comes after the change. So it comes too if only the wait
// for the point fails, and once. TestRemoveFreeRecord has the call that the policy refuses, which gives no line.
func TestRemoveFreeRecordNotStored(t *testing.T) {
	for i, entry := range []vfs.FileType{vfs.TypeReg, vfs.TypeDir} {
		k := testRemoveKinds[i]
		t.Run(k.name, func(t *testing.T) {
			b := testMake(t, testChunk)
			testStocked(t, b, func(s *testStock) { testMutateRoot(s, dir.Entry{Number: 300, Type: entry, Name: "x"}) })
			fs := testOpen(t, b, nil)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			b.failPuts(testAny, testMutateAwayFault)
			before := b.puts(testAny)
			done := testRemoveBegin(ctx, fs, k, fs.Root(), "x")
			testUntil(t, "a point tries to store the removal", func() bool { return b.puts(testAny) > before })
			cancel()
			err := testGet(t, k.name+" returns after the end of its ctx (ADR 0068 §9)", done)
			testMutateWant(t, k.name+" whose change is not stored", err, vfs.ErrIO, "§6")
			testMutateWantLine(t, fs, testRemoveFreeLine, slog.LevelWarn, map[string]string{"directory": "1", "inode": "300"}, "§5")

			testMutateWant(t, "a second "+k.name, k.call(fs, testOwner, fs.Root(), "x"), vfs.ErrNoEnt, "§8")
			testMutateWantNoLine(t, fs, testRemoveFreeLine, "§5")

			// The change stays, and a later point stores it. The driver first waits on the clock.
			testUntil(t, "the point has failed", func() bool { return fs.log.has(testNotStoredLine) })
			b.calm()
			fs.flushAfterFailure()
			if e, ok := testMutateStoredName(fs, inode.Root, "x"); ok {
				t.Errorf("after a later point the bucket has the entry %+v, want none (ADR 0069 §8)", e)
			}
		})
	}
}

// ADR 0069 §6, *The look before Enter*: only the answer of the step counts. A name that goes after the look gives
// ErrNoEnt in the step, which then changes nothing.
func TestRemoveGoneSinceTheLook(t *testing.T) {
	for i, entry := range []vfs.FileType{vfs.TypeReg, vfs.TypeDir} {
		k := testRemoveKinds[i]
		t.Run(k.name, func(t *testing.T) {
			b := testMake(t, testChunk)
			testStocked(t, b, func(s *testStock) {
				testMutateRoot(s, dir.Entry{Number: 300, Type: entry, Name: "x"}, dir.Entry{Number: 301, Type: vfs.TypeReg, Name: "stored"})
				s.put(300, testRecord(entry, inode.Root))
				s.put(301, testRecord(vfs.TypeReg, 0))
			})
			fs := testOpen(t, b, nil)
			key := fs.inodeKey(inode.Root)
			// So the set holds the blocks of the root directory, and the step below needs no Get that hangs.
			fs.step(func(s *change.Step) error { return s.Link(inode.Root, "y", 301, vfs.TypeReg) })
			release := b.hang(testKey(key))
			before := b.gets(testKey(key))
			done := testRemoveBegin(context.Background(), fs, k, fs.Root(), "x")
			testUntil(t, "the look asks for the record of the directory", func() bool { return b.gets(testKey(key)) > before })

			// The clock stands at testStart, so a call that moved the times would not leave this one.
			at := testStart.Add(time.Second)
			var links uint32
			fs.step(func(s *change.Step) error {
				root, _, err := s.Object(inode.Root)
				if err != nil {
					return err
				}
				if err := s.Unlink(inode.Root, "x"); err != nil {
					return err
				}
				if err := s.Free(300, inode.Root); err != nil {
					return err
				}
				if entry == vfs.TypeDir {
					root.Record.NLink--
				}
				root.Record.MTime, root.Record.CTime = at.UnixNano(), at.UnixNano()
				links = root.Record.NLink
				return s.SetRecord(inode.Root, root.Record)
			})
			release()
			err := testGet(t, k.name+" returns (ADR 0069 §6)", done)
			testMutateWant(t, k.name+" of a name that went after its look", err, vfs.ErrNoEnt, "§8")
			testMutateWantNoLine(t, fs, testMutateBrokenCallLine, "§5")
			testMutateWantNoLine(t, fs, testMutateBrokenStepLine, "§5")
			attr := testMakingAttr(fs, fs.Root())
			testMakingWantMoved(t, "the directory after the other removal alone", attr, at)
			if attr.NLink != links {
				t.Errorf("the directory has %d links, want %d as before the refused %s (ADR 0069 §8)", attr.NLink, links, k.name)
			}
		})
	}
}

// ADR 0069 §6, step 4: a removal that has returned is stored.
func TestRemoveDurable(t *testing.T) {
	for i, kind := range []vfs.FileType{vfs.TypeReg, vfs.TypeDir} {
		k := testRemoveKinds[i]
		t.Run(k.name, func(t *testing.T) {
			b := testMake(t, testChunk)
			fs := testOpen(t, b, nil)
			fs.add(inode.Root, "x", testRecord(kind, inode.Root))
			fs.flush()
			if _, ok := testMutateStoredName(fs, inode.Root, "x"); !ok {
				t.Fatal("the bucket does not have the name after a flush, and the test needs it there")
			}
			testMutateWant(t, k.name, k.call(fs, testOwner, fs.Root(), "x"), nil, "§8")
			// Nothing but the wait stores the change: the interval is 1 h, and the clock stands still.
			ro := testOpen(t, b, func(o *Options) { o.ReadOnly = true })
			if e, ok := testMutateStoredName(ro, inode.Root, "x"); ok {
				t.Errorf("after %s a second mount has the entry %+v, want none (ADR 0069 §6)", k.name, e)
			}
		})
	}
}

// ADR 0066 §9 and ADR 0069 §5: an object of another type or in another directory is not removed through the entry.
func TestRemoveMismatch(t *testing.T) {
	for _, test := range []struct {
		what   string
		entry  vfs.FileType
		record inode.Record
		reason string
	}{
		{"a directory behind the entry of a file", vfs.TypeReg, testRecord(vfs.TypeDir, inode.Root), "type"},
		{"a file behind the entry of a directory", vfs.TypeDir, testRecord(vfs.TypeReg, 0), "type"},
		{"a directory of another parent", vfs.TypeDir, testRecord(vfs.TypeDir, 900), "parent"},
	} {
		t.Run(test.what, func(t *testing.T) {
			b := testMake(t, testChunk)
			testStocked(t, b, func(s *testStock) {
				testMutateRoot(s, dir.Entry{Number: 300, Type: test.entry, Name: "x"})
				s.put(300, test.record)
			})
			fs := testOpen(t, b, nil)
			for _, k := range testRemoveKinds {
				testMutateWant(t, k.name, k.call(fs, testOwner, fs.Root(), "x"), vfs.ErrIO, "§8")
				testMutateWantLine(t, fs, testMutateMatchLine, slog.LevelError,
					map[string]string{"directory": "1", "inode": "300", "reason": test.reason}, "§5")
				testRemoveWantName(t, fs, inode.Root, "x", 300)
			}
			testMutateWantNoLine(t, fs, testRemoveFreeLine, "§5")
		})
	}
}

// ADR 0069 §5: the line names the object whose record is lost, and not the directory.
func TestRemoveLineNamesTheObject(t *testing.T) {
	b := testMake(t, testChunk)
	testStocked(t, b, func(s *testStock) {
		testMutateRoot(s, dir.Entry{Number: 5000, Type: vfs.TypeReg, Name: "x"})
		s.put(5000, testRecord(vfs.TypeReg, 0))
	})
	fs := testOpen(t, b, nil)
	key := fs.inodeKey(5000)
	b.lose(key)
	testMutateWant(t, "Remove of a name whose record is lost", testRemoveFile(fs, testOwner, fs.Root(), "x"), vfs.ErrIO, "§8")
	testMutateWantLine(t, fs, testMutateLostLine, slog.LevelError,
		map[string]string{"inode": "5000", "reason": "missing", "kind": "inode-file", "block": key}, "§5")
	testRemoveWantName(t, fs, inode.Root, "x", 5000)
}

// ADR 0069 §4 and §6: the look takes a permit and gives it back before Enter, which takes one of its own.
func TestRemoveLook(t *testing.T) {
	b := testMake(t, testChunk)
	testStocked(t, b, func(s *testStock) {
		testMutateRoot(s, dir.Entry{Number: 300, Type: vfs.TypeReg, Name: "Remove"}, dir.Entry{Number: 301, Type: vfs.TypeDir, Name: "Rmdir"})
		s.put(300, testRecord(vfs.TypeReg, 0))
		s.put(301, testRecord(vfs.TypeDir, inode.Root))
	})
	for _, k := range testRemoveKinds {
		for _, test := range []struct {
			name  string
			want  error
			asked []bool
		}{
			{"nothing", vfs.ErrNoEnt, []bool{false}},
			{k.name, nil, []bool{false, false}},
		} {
			t.Run(k.name+" of "+test.name, func(t *testing.T) {
				fs := testOpen(t, b, nil)
				fs.permits.forget()
				err := k.call(fs, testOwner, fs.Root(), test.name)
				testMakingWantPermits(t, fs, k.name+" of "+test.name, test.asked, 1)
				testMutateWant(t, k.name+" of "+test.name, err, test.want, "§8")
			})
		}
	}
}

// testRemoveTwoNames is a bucket with the file 300, which has the names x and y in the root directory, and with other
// files, each with one name.
func testRemoveTwoNames(t testing.TB, others ...dir.Entry) *testBucket {
	t.Helper()
	b := testMake(t, testChunk)
	testStocked(t, b, func(s *testStock) {
		entries := []dir.Entry{{Number: 300, Type: vfs.TypeReg, Name: "x"}, {Number: 300, Type: vfs.TypeReg, Name: "y"}}
		testMutateRoot(s, append(entries, others...)...)
		r := testRecord(vfs.TypeReg, 0)
		r.NLink = 2
		s.put(300, r)
		for _, e := range others {
			s.put(inode.Number(e.Number), testRecord(vfs.TypeReg, 0))
		}
	})
	return b
}

// testRemoveWantOneLeft wants that the file 300 has lost one of its two names at this moment, and that y leads to it.
func testRemoveWantOneLeft(t testing.TB, fs *testFS, h vfs.Handle, at time.Time) {
	t.Helper()
	attr := testMakingAttr(fs, h)
	if attr.NLink != 1 || !attr.CTime.Equal(at) || !attr.MTime.Equal(testStart) {
		t.Errorf("the file has %d links, the ctime %v and the mtime %v, want 1, %v and %v (ADR 0069 §8)",
			attr.NLink, attr.CTime, attr.MTime, at, testStart)
	}
	if a := testMakingLookup(fs, fs.Root(), "y"); a.err != nil || !bytes.Equal(a.h, h) {
		t.Errorf("Lookup of the other name = %x, %v, want the file %x (ADR 0069 §8)", a.h, a.err, h)
	}
}

// ADR 0069 §8, *Free if no name is left*: a file with two names lives until the second one goes.
func TestRemoveSecondName(t *testing.T) {
	fs := testOpen(t, testRemoveTwoNames(t), nil)
	h := fs.handle(300)
	fs.clock.set(time.Minute)
	testMutateWant(t, "Remove of the first name", testRemoveFile(fs, testOwner, fs.Root(), "x"), nil, "§8")
	testRemoveWantName(t, fs, inode.Root, "x", 0)
	testRemoveWantOneLeft(t, fs, h, testStart.Add(time.Minute))
	testMutateWant(t, "Remove of the second name", testRemoveFile(fs, testOwner, fs.Root(), "y"), nil, "§8")
	testRemoveWantStale(t, fs, "a file without a name", h)
}

// ADR 0069 §6, *The order of refusals*.
func TestRemoveOrder(t *testing.T) {
	b := testMake(t, testChunk)
	fs := testOpen(t, b, nil)
	ro := testOpen(t, b, func(o *Options) { o.ReadOnly = true })
	stale := inode.EncodeHandle(inode.Root, fs.record(inode.Root).Generation+1)
	for _, k := range testRemoveKinds {
		for _, test := range []struct {
			what string
			fs   *testFS
			h    vfs.Handle
			name string
			want error
		}{
			{"an empty name in a read-only mount", ro, ro.Root(), "", vfs.ErrROFS},
			{"a name that is not there in a read-only mount", ro, ro.Root(), "nothing", vfs.ErrROFS},
			{"a malformed handle in a read-only mount", ro, testMakingMalformed, "nothing", vfs.ErrROFS},
			{"an empty name with a malformed handle", fs, testMakingMalformed, "", vfs.ErrInval},
			{"a name of 256 bytes with a malformed handle", fs, testMakingMalformed, strings.Repeat("a", 256), vfs.ErrNameTooLong},
			{"a good name with a malformed handle", fs, testMakingMalformed, "nothing", vfs.ErrBadHandle},
			{"a good name with a stale handle", fs, stale, "nothing", vfs.ErrStale},
		} {
			testMutateWant(t, fmt.Sprintf("%s: %s", k.name, test.what), k.call(test.fs, testOwner, test.h, test.name), test.want, "§6")
		}
	}
}
