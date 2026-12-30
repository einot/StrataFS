package bucketfs

// Tests of calls beside a point, and of calls in the line for room. They hold promises that only the old backend had tests for.
//
// Spec: ADR 0018, ADR 0051, ADR 0067 §8, ADR 0068 §3 to §8 and §13, and ADR 0069 §1 to §3, §5 to §8 and §17. Each test names its
// sections.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"strata/internal/budget"
	"strata/internal/change"
	"strata/internal/inode"
	"strata/internal/point"
	"strata/internal/vfs"
)

// testBesideDoubtLine is the line of internal/point for a swap whose outcome nobody knows (ADR 0068 §13).
const testBesideDoubtLine = "a consistency point is in doubt; its changes stay until a read of fsinfo decides"

// testBesidePause checks that a call still waits after a short pause. section says why it must.
func testBesidePause[T any](t testing.TB, what string, done <-chan T, section string) {
	t.Helper()
	time.Sleep(testPause)
	select {
	case got := <-done:
		t.Fatalf("%s has returned %+v, want it to wait (%s)", what, got, section)
	default:
	}
}

// testBesideWriteWaits begins a Write, and shows that it waits for room. It is testFullWaits for any caller and stability.
func testBesideWriteWaits(fs *testFS, c vfs.Caller, h vfs.Handle, off uint64, p []byte, how vfs.Stability) <-chan testWriteAnswer {
	fs.t.Helper()
	const limit = 30 * time.Second
	timers := fs.clock.timersOf(limit)
	done := testWriteBegin(fs, c, h, off, p, how)
	testUntil(fs.t, "Write has begun its look and its Enter, each with a timer of 30 s", func() bool {
		return fs.clock.timersOf(limit) >= timers+2
	})
	testBesidePause(fs.t, "a Write without room", done, "ADR 0068 §8")
	return done
}

// testBesideTwoPasses takes all the room of a new mount in two passes: one of 1 MiB, and one of the rest. No point may have come
// before.
func testBesideTwoPasses(fs *testFS) (small, rest *point.Pass) {
	fs.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), testLimit)
	fs.t.Cleanup(cancel)
	var passes [2]*point.Pass
	for i, room := range []int64{testMiB, 4 * testMiB} {
		pass, err := fs.points.Enter(ctx, point.Call{Room: room})
		if err != nil {
			fs.t.Fatalf("Enter with a room of %d = %v, want nil (ADR 0068 §8)", room, err)
		}
		fs.t.Cleanup(pass.End)
		passes[i] = pass
	}
	return passes[0], passes[1]
}

// testBesideStep makes a change in this pass, and ends the pass.
func testBesideStep(t testing.TB, pass *point.Pass, step func(*change.Step) error) {
	t.Helper()
	err := testRulesGet(t, "the Step of the test", func() error {
		_, err := pass.Step(step)
		return err
	})
	if err != nil {
		t.Fatalf("the Step of the test = %v, want nil (ADR 0068 §13)", err)
	}
	pass.End()
}

// testBesideSet changes the record of n, and nothing else.
func testBesideSet(n inode.Number, edit func(r *inode.Record)) func(*change.Step) error {
	return func(s *change.Step) error {
		o, ok, err := s.Object(n)
		if err != nil {
			return err
		}
		if !ok {
			return fmt.Errorf("the test changes the object %d, which is not there", n)
		}
		r := o.Record
		edit(&r)
		r.Change = s.Counter()
		return s.SetRecord(n, r)
	}
}

func testBesideMode(mode uint32) func(*inode.Record) {
	return func(r *inode.Record) { r.Mode = mode }
}

// testBesideWantRefused wants an error, and that nothing was written.
func testBesideWantRefused(t testing.TB, what string, got testWriteAnswer, want vfs.Status, section string) {
	t.Helper()
	if got.err != want || got.count != 0 {
		t.Errorf("%s = %d bytes, %v, want 0 and exactly %v (%s)", what, got.count, got.err, want, section)
	}
}

// testBesideStored stores all changes, and compares a file in this mount and in a second one with content.
func testBesideStored(fs *testFS, when string, h vfs.Handle, content []byte) {
	fs.t.Helper()
	count := uint32(len(content)) + testChunk
	testReadWant(fs, when, h, content, 0, count)
	fs.flush()
	testReadWant(testSetAttrSecond(fs), "in a second mount "+when, h, content, 0, count)
}

// testBesideChange is a call of testBesideChanges.
type testBesideChange struct {
	name string
	call func() error
}

// testBesideChanges is a call of each kind that changes something, over testRulesStock. After them the root directory has the names
// of testBesideNames, and the file has the content of testBesideContent and the mode 0600.
func testBesideChanges(fs *testFS, h testRulesHandles) []testBesideChange {
	ctx := context.Background()
	return []testBesideChange{
		{"Create", func() error {
			_, _, err := fs.Create(ctx, testOwner, h.root, "new file", vfs.SetAttr{}, false)
			return err
		}},
		{"Mkdir", func() error {
			_, _, err := fs.Mkdir(ctx, testOwner, h.root, "new directory", vfs.SetAttr{})
			return err
		}},
		{"Rename", func() error {
			return fs.Rename(ctx, testOwner, h.root, "directory", h.root, "renamed")
		}},
		{"Remove", func() error {
			return fs.Remove(ctx, testOwner, h.root, "link")
		}},
		{"SetAttr of a mode", func() error {
			_, err := fs.SetAttr(ctx, testOwner, h.file, vfs.SetAttr{Mode: testSetAttrTo(uint32(0o600))})
			return err
		}},
		{"an unstable Write", func() error {
			_, _, err := fs.Write(ctx, testOwner, h.file, 100, []byte("beside the point"), vfs.Unstable)
			return err
		}},
		{"SetAttr of a size", func() error {
			_, err := fs.SetAttr(ctx, testOwner, h.file, vfs.SetAttr{Size: testSetAttrTo(uint64(5000))})
			return err
		}},
	}
}

// testBesideNames is the names in the root directory after testBesideChanges.
func testBesideNames() []string {
	return slices.Sorted(slices.Values([]string{".", "..", "file", "new directory", "new file", "renamed"}))
}

// testBesideContent is the content of the file after testBesideChanges, which had content before.
func testBesideContent(content []byte) []byte {
	return testRulesOver(content, 100, []byte("beside the point"))[:5000]
}

// TestBeside_NamespaceChangesWaitForNoUpload covers ADR 0068 §3, §4 and §6: with AsyncNamespace no change waits for a point that is
// held in one of its requests, whoever has asked for that point.
func TestBeside_NamespaceChangesWaitForNoUpload(t *testing.T) {
	ctx := context.Background()
	fsinfo := testKey(testRulesFsinfo)
	// Each of these holds a request of the point, and says whether that has begun.
	type hold func(b *testBucket) (release func(), hasBegun func() bool)
	write := func(match func(string) bool) hold {
		return func(b *testBucket) (func(), func() bool) {
			before := b.puts(match)
			return b.hangPuts(match), func() bool { return b.puts(match) > before }
		}
	}
	readAfter := func(b *testBucket) (func(), func() bool) {
		before := b.puts(fsinfo)
		var begun atomic.Bool
		// The bucket calls this with its lock held.
		release := b.hang(func(key string) bool {
			if !fsinfo(key) || testCount(b.putKeys, fsinfo) == before {
				return false
			}
			begun.Store(true)
			return true
		})
		return release, begun.Load
	}
	for _, tc := range []struct {
		name            string
		hold            hold
		isUnconditional bool
		isCommit        bool // a Commit has asked for the point, and else the interval is over
	}{
		{"the upload of a block", write(testBlockKey), false, false},
		{"the upload of a block, in a Commit", write(testBlockKey), false, true},
		{"the write of fsinfo", write(fsinfo), false, false},
		{"the write of fsinfo, in a Commit", write(fsinfo), false, true},
		{"the write of fsinfo without a condition", write(fsinfo), true, false},
		{"the read after a write of fsinfo without a condition", readAfter, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := testRulesStock(t)
			fs := testOpen(t, b, func(o *Options) {
				o.AsyncNamespace, o.Interval = true, 7*time.Second
				if tc.isUnconditional {
					o.Objects, o.AllowUnconditional = testRulesNoCondition{b}, true
				}
			})
			h := testRulesHandlesOf(fs)
			waiting := testBytes(100, 50)
			testWriteDo(fs, h.file, 10, waiting, vfs.Unstable, vfs.Unstable)

			release, hasBegun := tc.hold(b)
			defer release()
			var committed <-chan error
			if tc.isCommit {
				committed = testCommitBegin(fs, h.file, 0, 0)
			} else {
				fs.clock.set(7 * time.Second)
			}
			testUntil(t, tc.name+" begins", hasBegun)
			for _, c := range testBesideChanges(fs, h) {
				if err := testRulesGet(t, c.name+" during "+tc.name+" (ADR 0068 §4)", c.call); err != nil {
					t.Errorf("%s during %s = %v, want nil (ADR 0068 §3, §6)", c.name, tc.name, err)
				}
			}
			if tc.isCommit {
				testBesidePause(t, "a Commit during "+tc.name, committed, "ADR 0068 §6")
			}

			release()
			if tc.isCommit {
				if err := testGet(t, "Commit returns after the release (ADR 0068 §6)", committed); err != nil {
					t.Errorf("Commit = %v, want nil (ADR 0068 §6)", err)
				}
			}
			fs.flush()
			second := testSetAttrSecond(fs)
			content := testBesideContent(testRulesOver(testRulesContent(), 10, waiting))
			testRulesState(second, "in a second mount (ADR 0068 §3)", h, testBesideNames(), content)
			if attr, err := second.getAttr(ctx, h.file); err != nil || attr.Mode != 0o600 {
				t.Errorf("GetAttr of the file in a second mount = %+v, %v, want the mode 0600 and nil (ADR 0068 §3)", attr, err)
			}
		})
	}
}

// TestBeside_ChangesBesideAPointAreInTheNext covers ADR 0068 §3: what changes during the upload of a point is not in that point, and
// it is in the next one.
func TestBeside_ChangesBesideAPointAreInTheNext(t *testing.T) {
	b := testRulesStock(t)
	fs := testOpen(t, b, func(o *Options) { o.AsyncNamespace = true })
	h := testRulesHandlesOf(fs)
	waiting := testBytes(100, 50)
	testWriteDo(fs, h.file, 10, waiting, vfs.Unstable, vfs.Unstable)
	first := testRulesOver(testRulesContent(), 10, waiting)

	before := b.puts(testBlockKey)
	release := b.hangPuts(testBlockKey)
	defer release()
	committed := testCommitBegin(fs, h.file, 0, 0)
	testUntil(t, "the upload begins", func() bool { return b.puts(testBlockKey) > before })
	for _, c := range testBesideChanges(fs, h) {
		if err := testRulesGet(t, c.name+" during the upload (ADR 0068 §4)", c.call); err != nil {
			t.Fatalf("%s during the upload = %v, want nil (ADR 0068 §3)", c.name, err)
		}
	}
	testBesidePause(t, "a Commit during the upload", committed, "ADR 0068 §6")
	release()
	if err := testGet(t, "Commit returns after the release (ADR 0068 §6)", committed); err != nil {
		t.Fatalf("Commit = %v, want nil (ADR 0068 §6)", err)
	}
	testRulesState(testSetAttrSecond(fs), "in a second mount after the first Commit (ADR 0068 §3)", h, testRulesNames(), first)
	if err := testCommitCall(fs, h.file, 0, 0); err != nil {
		t.Fatalf("the second Commit = %v, want nil (ADR 0068 §6)", err)
	}
	testRulesState(testSetAttrSecond(fs), "in a third mount after the second Commit (ADR 0068 §3)", h, testBesideNames(), testBesideContent(first))
}

// TestBeside_NothingWaitsForTheReadThatSettles covers ADR 0068 §5: while the read of fsinfo hangs that would end a doubt, the reads
// go on, and so do the changes that wait for no point.
func TestBeside_NothingWaitsForTheReadThatSettles(t *testing.T) {
	b := testRulesStock(t)
	fs := testOpen(t, b, func(o *Options) { o.AsyncNamespace = true })
	h := testRulesHandlesOf(fs)
	waiting, fsinfo := testBytes(100, 50), testKey(testRulesFsinfo)
	testWriteDo(fs, h.file, 10, waiting, vfs.Unstable, vfs.Unstable)
	content := testRulesOver(testRulesContent(), 10, waiting)

	// A write of fsinfo that fails is in doubt only if the read right after it fails too (ADR 0067 §8).
	away := errors.New("503 Slow Down")
	b.failPuts(fsinfo, away)
	b.fail(fsinfo, away)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	flushed := fs.beginFlush(ctx)
	testUntil(t, "the log says that a point is in doubt", func() bool { return fs.log.has(testBesideDoubtLine) })
	cancel()
	if err := testGet(t, "Flush returns after the end of its ctx (ADR 0068 §13)", flushed); err == nil {
		t.Fatal("Flush = nil while its point is in doubt, want an error (ADR 0068 §5)")
	}

	before := b.gets(fsinfo)
	release := b.hang(fsinfo)
	defer release()
	b.fail(nil, nil)
	deadline := time.Now().Add(testLimit)
	for seconds := 1; b.gets(fsinfo) == before; seconds++ {
		if time.Now().After(deadline) {
			t.Fatalf("no read of fsinfo has begun in %v, although the clock moved on, want one that settles the doubt (ADR 0068 §5)", testLimit)
		}
		fs.clock.set(time.Duration(seconds) * time.Second)
		time.Sleep(testPause)
	}

	for _, r := range testRulesReads(fs, h, content) {
		if err := testRulesGet(t, r.name+" during the read that settles (ADR 0068 §5)", r.call); err != nil {
			t.Errorf("%s during the read that settles: %v, want the right answer (ADR 0068 §5)", r.name, err)
		}
	}
	for _, c := range testBesideChanges(fs, h) {
		if err := testRulesGet(t, c.name+" during the read that settles (ADR 0068 §5)", c.call); err != nil {
			t.Errorf("%s during the read that settles = %v, want nil (ADR 0068 §5)", c.name, err)
		}
	}
	testRulesState(fs, "during the read that settles (ADR 0068 §5)", h, testBesideNames(), testBesideContent(content))

	b.failPuts(nil, nil)
	release()
	testUntil(t, "the read shows that the point was not stored (ADR 0068 §5)", func() bool { return fs.log.has(testNotStoredLine) })
	fs.flushAfterFailure()
	testRulesState(testSetAttrSecond(fs), "in a second mount (ADR 0068 §5)", h, testBesideNames(), testBesideContent(content))
}

// TestBeside_RefusedSetAttrWaitsForNoUpload covers ADR 0069 §7: a SetAttr with a size that is refused gets its answer during an
// upload, and changes neither the size nor the content.
func TestBeside_RefusedSetAttrWaitsForNoUpload(t *testing.T) {
	b := testSetAttrStock(t)
	fs := testOpen(t, b, nil)
	h := fs.handle(2)
	testWriteDo(fs, fs.handle(300), 10, testBytes(100, 50), vfs.Unstable, vfs.Unstable)
	state := testSetAttrStateOf(fs, 2)
	before := b.puts(testBlockKey)
	release := b.hangPuts(testBlockKey)
	defer release()
	flushed := fs.beginFlush(context.Background())
	testUntil(t, "the upload begins", func() bool { return b.puts(testBlockKey) > before })

	size := testSetAttrTo(uint64(10))
	for _, tc := range []struct {
		name   string
		caller vfs.Caller
		sa     vfs.SetAttr
		want   vfs.Status
	}{
		{"a size with a wrong guard", testOwner, vfs.SetAttr{Size: size, Guard: testSetAttrTo(testStart.Add(-time.Hour))}, vfs.ErrNotSync},
		{"a size by somebody else", testOther, vfs.SetAttr{Size: size}, vfs.ErrAcces},
		{"a size with a foreign UID", testOwner, vfs.SetAttr{Size: size, UID: testSetAttrTo(testOther.UID)}, vfs.ErrPerm},
	} {
		if _, err := testSetAttrCall(fs, tc.caller, h, tc.sa); err != tc.want {
			t.Errorf("SetAttr of %s during an upload = %v, want exactly %v (ADR 0069 §7)", tc.name, err, tc.want)
		}
		testSetAttrUnchanged(fs, "after a SetAttr of "+tc.name, 2, state)
	}
	testBesidePause(t, "a Flush during the upload", flushed, "ADR 0068 §13")

	release()
	if err := testGet(t, "Flush returns after the release (ADR 0068 §13)", flushed); err != nil {
		t.Fatalf("Flush = %v, want nil (ADR 0068 §13)", err)
	}
	testBesideStored(fs, "after the refused calls", h, testReadContent(2))
}

// TestBeside_RemovalOfAFileThatIsWritten covers ADR 0069 §7: a Write and the Remove of its file race. The Write gives nil or ErrStale,
// and neither keeps room.
func TestBeside_RemovalOfAFileThatIsWritten(t *testing.T) {
	const (
		rounds = 50

		// A Write of so many chunks asks for more than 5 MiB, and so it gets the whole least B (ADR 0069 §7).
		wholeRoom = 922
	)
	fs := testOpen(t, testMake(t, testChunk), func(o *Options) {
		// With the least MaxDirty, B stays the least one after points too. So room that is lost shows.
		o.AsyncNamespace, o.MaxDirty = true, budget.LeastMaxDirty(testChunk)
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	p := testBytes(1, 3000)
	for i := range rounds {
		h := fs.handle(fs.add(inode.Root, "x", testRecord(vfs.TypeReg, 0)))
		start := make(chan struct{})
		wrote, removed := make(chan testWriteAnswer, 1), make(chan error, 1)
		go func() {
			<-start
			count, how, err := fs.Write(ctx, testOwner, h, 10, p, vfs.Unstable)
			wrote <- testWriteAnswer{count, how, err}
		}()
		go func() {
			<-start
			removed <- fs.Remove(ctx, testOwner, fs.Root(), "x")
		}()
		close(start)
		if got := testGet(t, "Write returns beside a Remove (ADR 0069 §7)", wrote); got != (testWriteAnswer{uint32(len(p)), vfs.Unstable, nil}) {
			testBesideWantRefused(t, fmt.Sprintf("Write beside a Remove, round %d,", i), got, vfs.ErrStale, "ADR 0069 §7")
		}
		if err := testGet(t, "Remove returns beside a Write (ADR 0069 §8)", removed); err != nil {
			t.Fatalf("Remove beside a Write, round %d = %v, want nil (ADR 0069 §8)", i, err)
		}
	}
	h := fs.handle(fs.add(inode.Root, "last", testRecord(vfs.TypeReg, 0)))
	fs.flush()
	testFullRoom(fs).End()
	testWriteDo(fs, h, 0, testBytes(2, wholeRoom*int(testChunk)), vfs.Unstable, vfs.Unstable)
}

// TestBeside_RemovedFileGivesItsRoom covers ADR 0069 §7 and ADR 0068 §8: a file is removed while a Write to it waits for room. The
// Write gets ErrStale, and has written nothing.
func TestBeside_RemovedFileGivesItsRoom(t *testing.T) {
	fs := testOpen(t, testSetAttrStock(t), func(o *Options) {
		// With the least MaxDirty, B stays the least one after the point too. So room that is kept shows at the end.
		o.MaxDirty = budget.LeastMaxDirty(testChunk)
	})
	h := fs.handle(2)
	small, rest := testBesideTwoPasses(fs)
	done := testBesideWriteWaits(fs, testOwner, h, 10, testBytes(100, 50), vfs.Unstable)
	testBesideStep(t, small, func(s *change.Step) error {
		if err := s.Unlink(inode.Root, "file"); err != nil {
			return err
		}
		return s.Free(2, inode.Root)
	})
	rest.End()
	got := testGet(t, "Write returns when it has room (ADR 0068 §8)", done)
	testBesideWantRefused(t, "a Write whose file was removed while it waited", got, vfs.ErrStale, "ADR 0069 §7")
	fs.flush()
	testFullRoom(fs).End()
}

// TestBeside_NoRoomForARefusedCall covers ADR 0068 §8 and ADR 0069 §7: a call that is refused, and an empty Write, do not wait for
// room. A size above the limit needs no permit either.
func TestBeside_NoRoomForARefusedCall(t *testing.T) {
	b := testSetAttrStock(t)
	first := testOpen(t, b, nil)
	removed := first.handle(2)
	if err := testRemoveFile(first, testOwner, first.Root(), "file"); err != nil {
		t.Fatalf("Remove = %v, want nil (ADR 0069 §8)", err)
	}
	if err := testRulesGet(t, "Close (ADR 0069 §1)", func() error { return first.Close(context.Background()) }); err != nil {
		t.Fatalf("Close = %v, want nil (ADR 0069 §1)", err)
	}

	fs := testOpen(t, b, nil)
	good, empty, limit, p := fs.handle(300), fs.handle(4), fs.MaxFileSize(), testBytes(100, 50)
	pass := testFullRoom(fs)
	defer pass.End()
	waiting := testFullWaits(fs, good, 0, p)
	writes := func(h vfs.Handle, off uint64, p []byte, how vfs.Stability) func() testWriteAnswer {
		return func() testWriteAnswer { return testWriteCall(fs, testOwner, h, off, p, how) }
	}
	creates := func(excl bool) func() testWriteAnswer {
		return func() testWriteAnswer {
			return testWriteAnswer{err: testMakingDo(fs, "Create", func() (vfs.Handle, vfs.Attr, error) {
				return fs.Create(context.Background(), testOwner, fs.Root(), "too large", vfs.SetAttr{Size: testSetAttrTo(limit + 1)}, excl)
			}).err}
		}
	}
	for _, tc := range []struct {
		name string
		call func() testWriteAnswer // of a SetAttr and a Create it has the error alone
		want vfs.Status
	}{
		{"a Write to a removed file", writes(removed, 0, p, vfs.Unstable), vfs.ErrStale},
		{"a Write to a malformed handle", writes(vfs.Handle{1, 2, 3}, 0, p, vfs.Unstable), vfs.ErrBadHandle},
		{"a Write to a directory", writes(fs.Root(), 0, p, vfs.Unstable), vfs.ErrIsDir},
		{"an unstable Write at MaxFileSize", writes(empty, limit, p, vfs.Unstable), vfs.ErrFBig},
		{"a stable Write at MaxFileSize", writes(empty, limit, p, vfs.FileSync), vfs.ErrFBig},
		{"a SetAttr of a size above MaxFileSize", func() testWriteAnswer {
			_, err := testSetAttrCall(fs, testOwner, empty, vfs.SetAttr{Size: testSetAttrTo(limit + 1)})
			return testWriteAnswer{err: err}
		}, vfs.ErrFBig},
		{"a Create with a size above MaxFileSize", creates(false), vfs.ErrFBig},
		{"a Create with excl and a size above MaxFileSize", creates(true), vfs.ErrFBig},
	} {
		testBesideWantRefused(t, tc.name+" while the sets are full", tc.call(), tc.want, "ADR 0068 §8, ADR 0069 §7")
		testBesidePause(t, "a good Write after "+tc.name, waiting, "ADR 0068 §8")
		if tc.want != vfs.ErrFBig {
			continue
		}
		fs.permits.refuse(true)
		testBesideWantRefused(t, tc.name+" without a permit", tc.call(), tc.want, "ADR 0069 §6, §7")
		fs.permits.refuse(false)
		testBesidePause(t, "a good Write after "+tc.name+" without a permit", waiting, "ADR 0068 §8")
	}
	if got := writes(empty, 0, nil, vfs.Unstable)(); got != (testWriteAnswer{0, vfs.FileSync, nil}) {
		t.Errorf("an empty Write while the sets are full = %+v, want 0, FileSync and nil (ADR 0069 §7)", got)
	}
	testBesidePause(t, "a good Write after all the calls", waiting, "ADR 0068 §8")

	pass.End()
	if got := testGet(t, "the good Write returns when it has room (ADR 0068 §8)", waiting); got != (testWriteAnswer{uint32(len(p)), vfs.Unstable, nil}) {
		t.Errorf("the good Write when the room is back = %+v, want %d, Unstable and nil (ADR 0069 §7)", got, len(p))
	}
}

// TestBeside_DurableWriteThatWaitedForRoom covers ADR 0068 §6 and §8: a stable Write that waited for room is durable too before its
// answer.
func TestBeside_DurableWriteThatWaitedForRoom(t *testing.T) {
	for _, tc := range []struct {
		name string
		how  vfs.Stability
	}{
		{"DataSync", vfs.DataSync},
		{"FileSync", vfs.FileSync},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := testSetAttrStock(t)
			fs := testOpen(t, b, nil)
			h, p, fsinfo := fs.handle(2), testBytes(100, 50), testKey(testRulesFsinfo)
			pass := testFullRoom(fs)
			defer pass.End()
			done := testBesideWriteWaits(fs, testOwner, h, 10, p, tc.how)
			before := b.puts(fsinfo)
			release := b.hangPuts(fsinfo)
			defer release()
			pass.End()
			testUntil(t, "the point of the Write writes fsinfo (ADR 0068 §6)", func() bool { return b.puts(fsinfo) > before })
			testBesidePause(t, "a stable Write whose fsinfo is not written", done, "ADR 0068 §6")
			release()
			if got := testGet(t, "Write returns after the release (ADR 0068 §6)", done); got != (testWriteAnswer{uint32(len(p)), vfs.FileSync, nil}) {
				t.Errorf("Write with %s = %+v, want %d, FileSync and nil (ADR 0069 §7)", tc.name, got, len(p))
			}
			testReadWant(testSetAttrSecond(fs), "in a second mount after the Write", h, testWriteOver(testReadContent(2), 10, p), 0, 3*testChunk)
		})
	}
}

// TestBeside_Interval covers ADR 0068 §7 and ADR 0069 §1 and §17: Options.Interval says when an unstable Write is stored.
func TestBeside_Interval(t *testing.T) {
	const interval = 7 * time.Second
	b := testSetAttrStock(t)
	fs := testOpen(t, b, func(o *Options) { o.Interval = interval })
	h, p := fs.handle(2), testBytes(100, 50)
	fsinfo := func() []byte {
		t.Helper()
		body, err := b.plain().Get(context.Background(), testRulesFsinfo)
		testMust(t, "Get of fsinfo", err)
		return body
	}
	before, puts := fsinfo(), b.puts(testAny)
	testWriteDo(fs, h, 10, p, vfs.Unstable, vfs.Unstable)
	fs.clock.set(interval - time.Nanosecond)
	time.Sleep(testPause)
	if made := b.puts(testAny) - puts; made != 0 {
		t.Errorf("the bucket got %d writes 1 ns before the end of the interval, want none (ADR 0068 §7)", made)
	}
	fs.clock.set(interval)
	testUntil(t, "the point is stored at the end of the interval (ADR 0068 §7)", func() bool { return !bytes.Equal(fsinfo(), before) })
	testReadWant(testSetAttrSecond(fs), "in a second mount after the interval", h, testWriteOver(testReadContent(2), 10, p), 0, 3*testChunk)
}

// TestBeside_PanicLeavesTheFileUsable covers ADR 0069 §5 and ADR 0051: a panic in the fetch of a Read ends that Read alone. It leaves
// no lock and no permit behind, and the file with its changes stays usable.
func TestBeside_PanicLeavesTheFileUsable(t *testing.T) {
	panics := &testErrorsPanics{}
	fs := testOpen(t, testSetAttrStock(t), func(o *Options) {
		panics.Objects = o.Objects
		o.Objects = panics
		// So the armed Read has all but its chunk.
		o.CacheBytes = 8 * testMiB
	})
	t.Cleanup(func() { panics.isArmed.Store(false) })
	h, p := fs.handle(2), testBytes(100, 50)
	testWriteDo(fs, h, 10, p, vfs.Unstable, vfs.Unstable)
	content := testWriteOver(testReadContent(2), 10, p)

	fs.permits.forget()
	panics.isArmed.Store(true)
	if got := testReadCall(fs, testOwner, h, uint64(testChunk), 100); got.err != vfs.ErrIO || len(got.data) != 0 {
		t.Errorf("Read whose fetch panics = %d bytes, %v, want 0 and exactly ErrIO (ADR 0069 §5)", len(got.data), got.err)
	}
	testFetchWantPermits(fs, "a Read whose fetch panics", []bool{true}, 1)
	panics.isArmed.Store(false)

	if attr, err := fs.getAttr(context.Background(), h); err != nil || attr.Size != uint64(len(content)) {
		t.Errorf("GetAttr after the panic = %+v, %v, want the size %d and nil (ADR 0069 §5)", attr, err, len(content))
	}
	off := int(testChunk) + 10
	testWriteDo(fs, h, uint64(off), p, vfs.Unstable, vfs.Unstable)
	content = testWriteOver(content, off, p)
	testReadWant(fs, "after the panic", h, content, 0, 3*testChunk)
	if err := testCommitCall(fs, h, 0, 0); err != nil {
		t.Errorf("Commit after the panic = %v, want nil (ADR 0069 §5)", err)
	}
	testReadWant(testSetAttrSecond(fs), "in a second mount after the panic", h, content, 0, 3*testChunk)
}

// TestBeside_RightsAreAskedAgain covers ADR 0069 §6 and §7, and ADR 0018: the rights of the moment of the change count, and not those
// of the look before it. Each step changes one attribute alone, so no other check can give the answer.
func TestBeside_RightsAreAskedAgain(t *testing.T) {
	p := testBytes(100, 50)
	// check compares the answer and the content, here and in a second mount.
	check := func(fs *testFS, got testWriteAnswer, h vfs.Handle, content []byte, want error) {
		fs.t.Helper()
		if want != nil {
			testBesideWantRefused(fs.t, "a Write that lost its right", got, vfs.ErrAcces, "ADR 0069 §6, §7")
		} else {
			if got != (testWriteAnswer{uint32(len(p)), vfs.Unstable, nil}) {
				fs.t.Errorf("a Write that kept its right = %+v, want %d, Unstable and nil (ADR 0069 §7)", got, len(p))
			}
			content = testWriteOver(content, 10, p)
		}
		testBesideStored(fs, "after the Write", h, content)
	}
	for _, tc := range []struct {
		name string
		mode uint32
		want error
	}{
		{"in the line for room, the mode becomes 0644", 0o644, vfs.ErrAcces},
		{"in the line for room, the mode becomes 0622", 0o622, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fs := testOpen(t, testSetAttrStock(t), nil)
			h := fs.handle(3)
			small, rest := testBesideTwoPasses(fs)
			done := testBesideWriteWaits(fs, testOther, h, 10, p, vfs.Unstable)
			testBesideStep(t, small, testBesideSet(3, testBesideMode(tc.mode)))
			rest.End()
			check(fs, testGet(t, "Write returns when it has room (ADR 0068 §8)", done), h, testReadContent(3), tc.want)
		})
	}
	for _, tc := range []struct {
		name   string
		caller vfs.Caller
		stored uint32 // the mode of the file before
		edit   func(r *inode.Record)
		want   error
	}{
		{"after the look, the mode becomes 0644", testOther, 0o666, testBesideMode(0o644), vfs.ErrAcces},
		{"after the look, the owner of a file of 0444 changes", testOwner, 0o444, func(r *inode.Record) { r.UID = testOther.UID }, vfs.ErrAcces},
		{"after the look, the mode becomes 0622", testOther, 0o666, testBesideMode(0o622), nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := testSetAttrStock(t)
			if tc.stored != 0o666 { // that is what the file has
				testStocked(t, b, func(s *testStock) {
					r := s.record(3)
					r.Mode = tc.stored
					s.put(3, r)
				})
			}
			// The record is in the cache, so the first fetch of the Write that waits is that of its step.
			fs := testOpen(t, b, func(o *Options) { o.CacheBytes = 8 * testMiB })
			h, chunk := fs.handle(3), testKey(fs.chunkKey(3, 0))
			if _, err := fs.getAttr(context.Background(), h); err != nil {
				t.Fatalf("GetAttr = %v, want nil (ADR 0069 §3)", err)
			}
			before := b.gets(chunk)
			release := b.hang(chunk)
			defer release()
			done := testWriteBegin(fs, tc.caller, h, 10, p, vfs.Unstable)
			testUntil(t, "Write fetches the chunk", func() bool { return b.gets(chunk) > before })
			fs.step(testBesideSet(3, tc.edit))
			release()
			check(fs, testGet(t, "Write returns when its chunk has come (ADR 0069 §7)", done), h, testReadContent(3), tc.want)
		})
	}
}

// TestBeside_ReadAndAChmod covers ADR 0069 §2 and §3: a caller loses the right to read while the Read waits for a fetch, and then the
// file gets new bytes. The Read gives the old bytes or ErrAcces, and never a new byte.
func TestBeside_ReadAndAChmod(t *testing.T) {
	const n inode.Number = 300 // in another block of the inode file than the root directory
	for _, tc := range []struct {
		name     string
		isRecord bool // the block of the record hangs, and else chunk 0
		isChown  bool // else a chmod
	}{
		{"a chmod while the chunk is fetched", false, false},
		{"a chmod while the record is fetched", true, false},
		{"a chown while the chunk is fetched", false, true},
		{"a chown while the record is fetched", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := testSetAttrStock(t)
			if tc.isChown {
				testStocked(t, b, func(s *testStock) {
					r := s.record(n)
					r.Mode, r.UID, r.GID = 0o600, testOther.UID, testOther.GID
					s.put(n, r)
				})
			}
			fs := testOpen(t, b, func(o *Options) { o.AsyncNamespace = true })
			h, key, old := fs.handle(n), testKey(fs.chunkKey(n, 0)), testReadContent(n)
			if tc.isRecord {
				key = testKey(fs.inodeKey(n))
				// The set then holds the block of the record, so the steps below do not wait for the fetch that hangs. This step
				// sets no attributes and changes no byte, so a Read still fetches the record.
				fs.step(func(s *change.Step) error { return s.Write(n, uint64(testChunk), old[testChunk:2*testChunk]) })
			}

			before := b.gets(key)
			release := b.hang(key)
			defer release()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			done := make(chan testReadAnswer, 1)
			go func() {
				data, eof, err := fs.Read(ctx, testOther, h, 0, 3*testChunk)
				done <- testReadAnswer{data, eof, err}
			}()
			testUntil(t, "Read begins the fetch that hangs", func() bool { return b.gets(key) > before })

			if tc.isChown {
				testSetAttrDo(fs, "a new owner", testSetAttrRoot, h, vfs.SetAttr{UID: testSetAttrTo(testOwner.UID), GID: testSetAttrTo(testOwner.GID)})
			} else {
				testSetAttrDo(fs, "a mode of 0600", testOwner, h, vfs.SetAttr{Mode: testSetAttrTo(uint32(0o600))})
			}
			secret := testBytes(200, len(old))
			if tc.isRecord {
				// The look of a Write before its Enter fetches the block of the record (ADR 0069 §7), and that hangs here. So the new
				// bytes come by a step alone, which has no look.
				fs.step(func(s *change.Step) error { return s.Write(n, 0, secret) })
			} else {
				testWriteDo(fs, h, 0, secret, vfs.Unstable, vfs.Unstable)
			}
			testBesidePause(t, "a Read whose fetch hangs", done, "ADR 0069 §3")
			release()

			got := testGet(t, "Read returns after the release (ADR 0069 §3)", done)
			isOld := got.err == nil && got.eof && bytes.Equal(got.data, old)
			isRefused := got.err == vfs.ErrAcces && len(got.data) == 0
			if !isOld && !isRefused {
				t.Errorf("Read by a caller who lost the right = %d bytes, eof %v, %v, want the old bytes whole, or none and exactly ErrAcces (ADR 0069 §2, §3)",
					len(got.data), got.eof, got.err)
			}
			if got := testReadCall(fs, testOther, h, 0, 3*testChunk); got.err != vfs.ErrAcces || len(got.data) != 0 {
				t.Errorf("a second Read by that caller = %d bytes, %v, want 0 and exactly ErrAcces (ADR 0069 §3)", len(got.data), got.err)
			}
			testReadWant(fs, "by the owner after the new bytes", h, secret, 0, 3*testChunk)
		})
	}
}
