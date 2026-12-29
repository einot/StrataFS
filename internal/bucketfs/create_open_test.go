package bucketfs

// Tests of a Create without excl of a name that is there, and of a Create with a size: ADR 0077 §1 to §5 and §9, and
// ADR 0069 §5 and §12, tests 18 and 19. Who gets the file, and what the times and the verifier do, is in the suite of
// internal/vfs/conformance. Each package-level name here that is no test begins with testCreateOpen.

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"testing"
	"time"

	"strata/internal/change"
	"strata/internal/dir"
	"strata/internal/inode"
	"strata/internal/vfs"
)

// testCreateOpenDo is a Create without excl in the root directory, with a limit. A nil size is none.
func testCreateOpenDo(fs *testFS, c vfs.Caller, name string, size *uint64) testMakingAnswer {
	fs.t.Helper()
	return testMakingDo(fs, "Create of "+name, func() (vfs.Handle, vfs.Attr, error) {
		return fs.Create(context.Background(), c, fs.Root(), name, vfs.SetAttr{Size: size}, false)
	})
}

// testCreateOpenSize is a size for testCreateOpenDo.
func testCreateOpenSize(size uint64) *uint64 { return &size }

// ADR 0077 §3 and ADR 0069 §6: "The step asks the policy in each run, about the file as it is in that run." The cut waits
// for the chunk that it ends in. Meanwhile the file gets another owner and the mode 0600. Code that asks the policy once,
// before the wait, cuts the file here.
func TestCreateOpenJudgesInItsStep(t *testing.T) {
	fs := testOpen(t, testSetAttrStock(t), func(o *Options) { o.CacheBytes = 8 * testMiB })
	chunk := testKey(fs.chunkKey(2, 0))
	parent := testMakingAttr(fs, fs.Root())
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	before := fs.bucket.gets(chunk)
	release := fs.bucket.hang(chunk)
	defer release()
	done := testMakingBegin(func() (vfs.Handle, vfs.Attr, error) {
		return fs.Create(ctx, testOwner, fs.Root(), "file", vfs.SetAttr{Size: testCreateOpenSize(1000)}, false)
	})
	testUntil(t, "Create fetches the chunk that it cuts", func() bool {
		select {
		case a := <-done:
			t.Fatalf("Create = %x, %+v, %v before its chunk came, want it to wait for the chunk (ADR 0077 §1)", a.h, a.attr, a.err)
		default:
		}
		return fs.bucket.gets(chunk) > before
	})
	fs.step(testCallsEdit(2, func(r *inode.Record) { r.Mode, r.UID, r.GID = 0o600, testOther.UID, testOther.GID }))
	// A call that moved the times would now give them another value than the step did.
	fs.clock.set(2 * time.Second)
	left := testSetAttrStateOf(fs, 2)
	release()
	a := testGet(t, "Create returns when its chunk has come", done)
	testMutateWant(t, "Create that cuts a file which its caller lost while the call waited", a.err, vfs.ErrAcces, "§6")
	testSetAttrUnchanged(fs, "after a refused Create", 2, left)
	testCallsWantWhole(fs, testOther)
	if attr := testMakingAttr(fs, fs.Root()); !testMakingSame(attr, parent) {
		t.Errorf("after a refused Create the directory is %+v, want %+v as before (ADR 0077 §3)", attr, parent)
	}
}

// ADR 0077 §3, the order in the step. In each row, what a later step refuses is wrong too, as far as one call can have
// it. The chunk that a cut needs is lost, and no refused call asks for it.
func TestCreateOpenOrder(t *testing.T) {
	fs := testOpen(t, testSetAttrStock(t), nil)
	// Somebody else has no permission for this directory, nor for anything in it.
	closed := testRecord(vfs.TypeDir, inode.Root)
	closed.Mode = 0
	fs.add(inode.Root, "dir", closed)
	link := fs.addLink(inode.Root, "link", "target")
	key := fs.chunkKey(2, 0)
	fs.bucket.lose(key)
	fs.log.take()
	fetches := fs.bucket.gets(testKey(key))
	cut := testCreateOpenSize(1000)
	file, target := testSetAttrStateOf(fs, 2), testSetAttrStateOf(fs, link)

	type row struct {
		name string
		size *uint64
		want vfs.Status
	}
	check := func(when string, rows []row) {
		t.Helper()
		parent, names := testMakingAttr(fs, fs.Root()), testMakingCount(fs, inode.Root)
		for _, r := range rows {
			what := fmt.Sprintf("Create of %q by somebody else, %s, with a size %v", r.name, when, r.size != nil)
			testMutateWant(t, what, testCreateOpenDo(fs, testOther, r.name, r.size).err, r.want, "§8, ADR 0077 §3")
			testSetAttrUnchanged(fs, "after "+what, 2, file)
			testSetAttrUnchanged(fs, "after "+what, link, target)
			if attr := testMakingAttr(fs, fs.Root()); !testMakingSame(attr, parent) {
				t.Errorf("after %s the directory is %+v, want %+v as before (ADR 0077 §3)", what, attr, parent)
			}
		}
		if got := testMakingCount(fs, inode.Root); got != names {
			t.Errorf("%s: after the refused calls the directory has %d names, want %d (ADR 0077 §3)", when, got, names)
		}
	}

	// Somebody else may search the root directory, and may not write in it.
	check("who may search the directory", []row{
		{"dir", nil, vfs.ErrExist},  // step 4.1 before 4.2, which would give ErrIsDir
		{"dir", cut, vfs.ErrExist},  // the same
		{"link", nil, vfs.ErrExist}, // step 4.1 before 4.2, which would give ErrInval
		{"link", cut, vfs.ErrExist}, // the same
		{"file", cut, vfs.ErrAcces}, // step 4.2 before 4.3, which would give ErrIO
		{"new", nil, vfs.ErrAcces},  // step 5
		{"new", cut, vfs.ErrAcces},  // the same
	})
	fs.step(testCallsEdit(inode.Root, func(r *inode.Record) { r.Mode = 0o700 }))
	check("who may not search the directory", []row{
		{".snapshot", cut, vfs.ErrInval}, // step 1 before 2
		{"dir", nil, vfs.ErrAcces},       // step 2 before 3 and 4
		{"link", cut, vfs.ErrAcces},      // the same
		{"file", nil, vfs.ErrAcces},      // the same, and step 4.2 would pass
		{"new", nil, vfs.ErrAcces},       // step 2 before 5
	})

	// Step 2: the handle is that of a file, in which somebody else may do nothing.
	a := testMakingKinds[0].do(fs, testOther, fs.handle(2), "new", vfs.SetAttr{Size: cut})
	testMutateWant(t, "Create in a file", a.err, vfs.ErrNotDir, "§8, ADR 0077 §3")

	if got := fs.bucket.gets(testKey(key)); got != fetches {
		t.Errorf("the refused calls asked %d times for the chunk, want 0 (ADR 0077 §3)", got-fetches)
	}
	testMutateWantNoLine(t, fs, testMutateLostLine, "§5")
	testMutateWantNoLine(t, fs, testMutateBrokenCallLine, "§5")
	testMutateWantNoLine(t, fs, testMutateBrokenStepLine, "§5")
}

// ADR 0077 §1 and ADR 0069 §6: when a Create with a size returns, a second mount has the file with that size, the bytes
// and the times.
func TestCreateOpenDurable(t *testing.T) {
	want := func(t *testing.T, fs *testFS, a testMakingAnswer, content []byte) {
		t.Helper()
		if a.err != nil {
			t.Fatalf("Create with the size %d = %v, want nil (ADR 0077 §1)", len(content), a.err)
		}
		now := fs.clock.Now()
		testMakingWantMoved(t, "the file", a.attr, now)
		if a.attr.Size != uint64(len(content)) {
			t.Errorf("Create gives the size %d, want %d (ADR 0077 §1)", a.attr.Size, len(content))
		}
		second := testSetAttrSecond(fs)
		if attr := testMakingAttr(second, a.h); !testMakingSame(attr, a.attr) {
			t.Errorf("a second mount has the file %+v, want %+v, as Create gave it (ADR 0069 §6)", attr, a.attr)
		}
		testReadWant(second, "in a second mount", a.h, content, 0, 4*testChunk)
	}
	for _, excl := range []bool{false, true} {
		t.Run(fmt.Sprintf("a new file, excl %v", excl), func(t *testing.T) {
			fs := testOpen(t, testMake(t, testChunk), nil)
			fs.clock.set(time.Minute)
			a := testMakingDo(fs, "Create", func() (vfs.Handle, vfs.Attr, error) {
				return fs.Create(context.Background(), testOwner, fs.Root(), "new", vfs.SetAttr{Size: testCreateOpenSize(5000)}, excl)
			})
			want(t, fs, a, make([]byte, 5000))
			if e, ok := testMutateStoredName(testSetAttrSecond(fs), inode.Root, "new"); !ok || e.Number != a.attr.FileID {
				t.Errorf("a second mount has the entry %+v, %v, want one of the number %d (ADR 0069 §6)", e, ok, a.attr.FileID)
			}
		})
	}
	stored := testReadContent(2)
	grown := make([]byte, len(stored)+500)
	copy(grown, stored)
	for _, test := range []struct {
		what    string
		content []byte
	}{
		{"cut to nothing", nil},
		{"cut inside a chunk", stored[:1000]},
		{"with the size that it has", stored},
		{"made longer", grown},
	} {
		t.Run("a file that is there, "+test.what, func(t *testing.T) {
			fs := testOpen(t, testSetAttrStock(t), nil)
			fs.clock.set(time.Minute)
			h, parent := fs.handle(2), testMakingAttr(fs, fs.Root())
			a := testCreateOpenDo(fs, testOwner, "file", testCreateOpenSize(uint64(len(test.content))))
			want(t, fs, a, test.content)
			if !bytes.Equal(a.h, h) {
				t.Errorf("Create gives the handle %x, want that of the file that is there, %x (ADR 0077 §3)", a.h, h)
			}
			if attr := testMakingAttr(fs, fs.Root()); !testMakingSame(attr, parent) {
				t.Errorf("after Create the directory is %+v, want %+v as before (ADR 0077 §6)", attr, parent)
			}
		})
	}
}

// ADR 0069 §5 and §12, test 18, and ADR 0077 §3: a Create that cuts inside a lost chunk gives ErrIO and changes nothing.
// The one line in the log has the file, and not the directory that the call named.
func TestCreateOpenLostChunk(t *testing.T) {
	b := testMake(t, testChunk)
	testStocked(t, b, func(s *testStock) {
		testMutateRoot(s, dir.Entry{Number: 300, Type: vfs.TypeReg, Name: "file"})
		r := testRecord(vfs.TypeReg, 0)
		r.Tree = s.file(testReadContent(300))
		s.put(300, r)
	})
	fs := testOpen(t, b, nil)
	key := fs.chunkKey(300, 0)
	file, parent := testSetAttrStateOf(fs, 300), testSetAttrStateOf(fs, inode.Root)
	fs.clock.set(time.Minute)
	repair := b.lose(key)
	fs.log.take()

	a := testCreateOpenDo(fs, testOwner, "file", testCreateOpenSize(1000))
	testMutateWant(t, "Create of a size inside a lost chunk", a.err, vfs.ErrIO, "§5")
	testMutateWantLine(t, fs, testMutateLostLine, slog.LevelError,
		map[string]string{"inode": "300", "reason": "missing", "kind": "data", "block": key}, "§12, test 18")
	testSetAttrUnchanged(fs, "after a Create of a size inside a lost chunk", 300, file)
	testSetAttrUnchanged(fs, "after a Create of a size inside a lost chunk", inode.Root, parent)

	repair()
	testReadWant(fs, "after the repair", fs.handle(300), testReadContent(300), 0, 3*testChunk)
	a = testCreateOpenDo(fs, testOwner, "file", testCreateOpenSize(1000))
	testMutateWant(t, "Create of the size after the repair", a.err, nil, "§8")
	testReadWant(fs, "after the repair and the cut", fs.handle(300), testReadContent(300)[:1000], 0, 3*testChunk)
	testMutateWantNoLine(t, fs, testMutateLostLine, "§5")
}

// ADR 0077 §1 and ADR 0069 §7: what a Create cut away is zero when the file grows again, also before a point has stored
// the cut.
func TestCreateOpenCutIsZero(t *testing.T) {
	fs := testOpen(t, testSetAttrStock(t), func(o *Options) { o.AsyncNamespace = true })
	made := fs.add(inode.Root, "made", testRecord(vfs.TypeReg, 0))
	fs.step(func(s *change.Step) error { return s.Write(made, 0, testReadContent(2)) })
	content := make([]byte, 5000)
	copy(content, testReadContent(2)[:100])
	for name, n := range map[string]inode.Number{"file": 2, "made": made} {
		for _, size := range []uint64{100, 5000} {
			a := testCreateOpenDo(fs, testOwner, name, &size)
			testMutateWant(t, fmt.Sprintf("Create of %q with the size %d", name, size), a.err, nil, "§8")
			testReadWant(fs, fmt.Sprintf("after a Create of %q with a size", name), fs.handle(n), content[:size], 0, 3*testChunk)
		}
	}
	fs.flush()
	testReadWant(fs, "after the point, in the stored file", fs.handle(2), content, 0, 3*testChunk)
	testReadWant(fs, "after the point, in the new file", fs.handle(made), content, 0, 3*testChunk)
}
