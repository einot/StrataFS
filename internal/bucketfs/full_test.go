package bucketfs

// Tests over the whole, part P7g of ADR 0069, §12: Commit in a read-only mount (test 5), and what ADR 0068 §14 left to
// P7: whole calls beside a lost leaf and while the sets are full (test 9).

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"strata/internal/dir"
	"strata/internal/inode"
	"strata/internal/point"
	"strata/internal/vfs"
)

// testFullRoom takes all the room that a new mount gives: the least B, which is 5 MiB for small chunks (ADR 0068 §8).
// End of the Pass gives it back. No point may have come before.
func testFullRoom(fs *testFS) *point.Pass {
	fs.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), testLimit)
	fs.t.Cleanup(cancel)
	pass, err := fs.points.Enter(ctx, point.Call{Room: 5 * testMiB})
	if err != nil {
		fs.t.Fatalf("Enter with a room of 5 MiB = %v, want nil (ADR 0068 §8)", err)
	}
	return pass
}

// testFullWaits begins an unstable Write, and shows that it waits for room.
func testFullWaits(fs *testFS, h vfs.Handle, off uint64, p []byte) <-chan testWriteAnswer {
	fs.t.Helper()
	const limit = 30 * time.Second
	timers := fs.clock.timersOf(limit)
	done := testWriteBegin(fs, testOwner, h, off, p, vfs.Unstable)
	testUntil(fs.t, "Write has begun its look and its Enter, each with a timer of 30 s", func() bool {
		return fs.clock.timersOf(limit) >= timers+2
	})
	select {
	case got := <-done:
		fs.t.Fatalf("Write = %+v while the sets are full, want it to wait for room (ADR 0068 §8)", got)
	case <-time.After(testPause):
	}
	return done
}

// testFullReadOnly is a read-only mount, and the handle of a file whose record the mount has to fetch.
func testFullReadOnly(t *testing.T) (*testFS, vfs.Handle) {
	t.Helper()
	fs := testOpen(t, testSetAttrStock(t), func(o *Options) { o.ReadOnly = true })
	return fs, fs.handle(300)
}

// TestFullCommitReadOnlyNoPermit covers ADR 0069 §4, §7 and §12, test 5: the look of a Commit has the same limit of 1 s
// for its permit in a read-only mount.
func TestFullCommitReadOnlyNoPermit(t *testing.T) {
	fs, h := testFullReadOnly(t)
	fs.permits.forget()
	fs.permits.refuse(true)
	gets := fs.bucket.gets(testBlockKey)
	timers := fs.clock.timersOf(time.Second)
	done := testCommitBegin(fs, h, 0, 0)
	testUntil(t, "Commit asks for a permit, with a limit of 1 s", func() bool {
		asked, _ := fs.permits.seen()
		return len(asked) == 1 && fs.clock.timersOf(time.Second) > timers
	})
	fs.clock.set(time.Second)
	if err := testGet(t, "Commit returns after 1 s without a permit", done); err != vfs.ErrJukebox {
		t.Errorf("Commit without a permit in a read-only mount = %v, want ErrJukebox (ADR 0069 §4)", err)
	}
	testFetchWantPermits(fs, "a Commit that got no permit", []bool{false}, 0)
	if made := fs.bucket.gets(testBlockKey) - gets; made != 0 {
		t.Errorf("a Commit without a permit sent %d reads, want none (ADR 0069 §4)", made)
	}
}

// TestFullCommitReadOnlyThirtySeconds covers ADR 0069 §7 and §12, test 5: the look of a Commit has the same clock of
// 30 s in a read-only mount, and gives its permit back.
func TestFullCommitReadOnlyThirtySeconds(t *testing.T) {
	fs, h := testFullReadOnly(t)
	block := testKey(fs.inodeKey(300))
	fs.permits.forget()
	before := fs.bucket.gets(block)
	release := fs.bucket.hang(block)
	defer release()
	done := testCommitBegin(fs, h, 0, 0)
	testUntil(t, "Commit fetches the record", func() bool { return fs.bucket.gets(block) > before })
	fs.clock.set(30 * time.Second)
	if err := testGet(t, "Commit returns after 30 s", done); err != vfs.ErrJukebox {
		t.Errorf("Commit whose look lasts 30 s in a read-only mount = %v, want ErrJukebox (ADR 0069 §7)", err)
	}
	testFetchWantPermits(fs, "a Commit whose look lasts 30 s", []bool{false}, 1)
	release()
	if err := testCommitCall(fs, h, 0, 0); err != nil {
		t.Errorf("Commit when the store answers again = %v, want nil (ADR 0069 §7)", err)
	}
}

// TestFullLostLeaf covers ADR 0069 §12, test 9: a whole Remove and a whole Rename to another directory beside a lost
// leaf change nothing, and a Create in a sound leaf of the same directory succeeds.
func TestFullLostLeaf(t *testing.T) {
	const (
		d     inode.Number = 3
		other inode.Number = 4
		x     inode.Number = 300
	)
	b := testMake(t, testChunk)
	testStocked(t, b, func(s *testStock) {
		testMutateRoot(s, dir.Entry{Number: uint64(d), Type: vfs.TypeDir, Name: "d"}, dir.Entry{Number: uint64(other), Type: vfs.TypeDir, Name: "other"})
		// A leaf has at most 64 KiB, and these names take more than 140 KiB. No call looks at the file 2.
		entries := []dir.Entry{{Number: uint64(x), Type: vfs.TypeReg, Name: "x"}}
		for i := range 600 {
			entries = append(entries, dir.Entry{Number: 2, Type: vfs.TypeReg, Name: fmt.Sprintf("%s %d", strings.Repeat("long", 60), i)})
		}
		r := testRecord(vfs.TypeDir, inode.Root)
		r.Dir = s.names(entries...)
		s.put(d, r)
		s.put(other, testRecord(vfs.TypeDir, inode.Root))
		s.put(2, testRecord(vfs.TypeReg, 0))
		s.put(x, testRecord(vfs.TypeReg, 0))
	})
	fs := testOpen(t, b, nil)
	lost, sound := fs.leafKey(d, "x"), ""
	for i := 0; i < 100 && sound == ""; i++ {
		if name := fmt.Sprintf("new %d", i); fs.leafKey(d, name) != lost {
			sound = name
		}
	}
	if sound == "" {
		t.Fatal("none of 100 names has another leaf than x, and the test needs one")
	}
	numbers := []inode.Number{d, other, x}
	handles := make(map[inode.Number]vfs.Handle)
	before := make(map[inode.Number]vfs.Attr)
	for _, n := range numbers {
		handles[n] = fs.handle(n)
		before[n] = testMakingAttr(fs, handles[n])
	}
	count := testMakingCount(fs, d)
	repair := b.lose(lost)
	fs.clock.set(time.Minute)

	testMutateWant(t, "Remove of a name in a lost leaf", testRemoveFile(fs, testOwner, handles[d], "x"), vfs.ErrIO, "§5")
	err := testRenameDo(fs, testOwner, handles[d], "x", handles[other], "moved")
	testMutateWant(t, "Rename of a name in a lost leaf", err, vfs.ErrIO, "§5")
	for _, n := range numbers {
		testRenameWantSame(t, fs, fmt.Sprintf("after both calls the object %d", n), handles[n], before[n])
	}

	// Once more, and now another client makes a file at the same time.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	start := make(chan struct{})
	removed, renamed := make(chan error, 1), make(chan error, 1)
	go func() {
		<-start
		removed <- fs.Remove(ctx, testOwner, handles[d], "x")
	}()
	go func() {
		<-start
		renamed <- fs.Rename(ctx, testOwner, handles[d], "x", handles[other], "moved")
	}()
	created := testMakingBegin(func() (vfs.Handle, vfs.Attr, error) {
		<-start
		return fs.Create(ctx, testOwner, handles[d], sound, vfs.SetAttr{}, false)
	})
	close(start)
	err = testGet(t, "Remove returns beside a Create", removed)
	testMutateWant(t, "Remove of a name in a lost leaf, beside a Create", err, vfs.ErrIO, "§5")
	err = testGet(t, "Rename returns beside a Create", renamed)
	testMutateWant(t, "Rename of a name in a lost leaf, beside a Create", err, vfs.ErrIO, "§5")
	made := testGet(t, "Create returns beside a lost leaf", created)
	if made.err != nil {
		t.Fatalf("Create of a name in a sound leaf = %v, want nil (ADR 0069 §12, test 9)", made.err)
	}

	second := testOpen(t, b, func(o *Options) { o.ReadOnly = true })
	if found := testMakingLookup(second, handles[d], sound); found.err != nil || !bytes.Equal(found.h, made.h) {
		t.Errorf("Lookup of the new file in a second mount = %x, %v, want %x and nil (ADR 0069 §6)", found.h, found.err, made.h)
	}
	for _, n := range []inode.Number{other, x} {
		testRenameWantSame(t, fs, fmt.Sprintf("after all calls the object %d", n), handles[n], before[n])
	}
	if got := testMakingCount(fs, d); got != count+1 {
		t.Errorf("the directory has %d names, want %d: those from before and the new one (ADR 0069 §12, test 9)", got, count+1)
	}
	repair()
	testRemoveWantName(t, fs, d, "x", x)
	testRemoveWantName(t, fs, other, "moved", 0)
}

// TestFullSets covers ADR 0069 §6 and §12, test 9: while the sets are full, a Remove of a missing name and a Create with
// excl of one that is there get their answers at once. The clock stands still, so no limit of a call can help.
func TestFullSets(t *testing.T) {
	b := testMutateLeaf(t)
	fs := testOpen(t, b, nil)
	h := fs.handle(5000)
	leaf := testKey(fs.leafKey(inode.Root, testMutateLongName(1)))
	pass := testFullRoom(fs)
	defer pass.End()
	p := testBytes(1, 100)
	write := testFullWaits(fs, h, 0, p)

	for _, test := range []struct {
		what string
		call func() error
		want error
	}{
		{"Remove of a missing name", func() error { return testRemoveFile(fs, testOwner, fs.Root(), "nothing") }, vfs.ErrNoEnt},
		{"Create with excl of a name that is there", func() error {
			return testMakingDo(fs, "Create", func() (vfs.Handle, vfs.Attr, error) {
				return fs.Create(context.Background(), testOwner, fs.Root(), testMutateLongName(1), vfs.SetAttr{}, true)
			}).err
		}, vfs.ErrExist},
	} {
		gets := b.gets(leaf)
		testMutateWant(t, test.what+" while the sets are full", test.call(), test.want, "§6")
		if b.gets(leaf) == gets {
			t.Errorf("%s did not fetch the leaf, and the test needs a directory whose leaf no set holds", test.what)
		}
		if len(write) != 0 {
			t.Fatalf("Write = %+v after the %s, want it to wait still (ADR 0068 §8)", <-write, test.what)
		}
	}

	pass.End()
	if got := testGet(t, "Write returns when it has room", write); got != (testWriteAnswer{uint32(len(p)), vfs.Unstable, nil}) {
		t.Errorf("Write when the room is back = %+v, want %d, Unstable and nil (ADR 0069 §7)", got, len(p))
	}
}
