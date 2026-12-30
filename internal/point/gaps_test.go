package point

// Tests of promises that only the old backend had tests for: calls beside a point, what a removal gives back, the bounds of the
// interval, and a Stop whose store does not take the last point.
//
// Spec: ADR 0067 §9, ADR 0068 §3 to §10 and §13, and ADR 0069 §2. Each test names its sections. Every test also ends with the checks
// of testFS.finish: no room is left, nothing was logged that the test did not take, and no goroutine is left.

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"strata/internal/block"
	"strata/internal/change"
	"strata/internal/dir"
	"strata/internal/inode"
	"strata/internal/vfs"
	"strata/internal/volume"
)

// testGapsFree removes an object that has no name.
func testGapsFree(n inode.Number) func(*change.Step) error {
	return func(s *change.Step) error { return s.Free(n, inode.Root) }
}

// testGapsWrite is testWrite for a file that can be gone. Then it gives testErrGone.
func testGapsWrite(n inode.Number, off uint64, size int) func(*change.Step) error {
	return func(s *change.Step) error {
		_, ok, err := s.Object(n)
		if err != nil {
			return err
		}
		if !ok {
			return testErrGone
		}
		return testWrite(n, off, size)(s)
	}
}

// testGapsViews takes the three views of a read while a point is held in build. The file n must have this size, and the root
// directory one changed name, which is that of the new object made.
func testGapsViews(fs *testFS, when string, n inode.Number, size uint64, name string, made inode.Number) {
	fs.t.Helper()
	var object, created change.ObjectView
	var file change.FileView
	var names change.DirView
	fs.inTime("the views "+when+" (ADR 0069 §2)", func() {
		object, created = fs.p.Sets().ViewObject(n), fs.p.Sets().ViewObject(made)
		file = fs.p.Sets().ViewFile(n, 0, 3*testSlot)
		names = fs.p.Sets().ViewDir(inode.Root, 0, 10)
	})
	if !object.HasSize || object.Size != size {
		fs.t.Errorf("ViewObject shows the size %d %s, and that a set has it: %v. Want %d and true (ADR 0069 §2)", object.Size, when, object.HasSize, size)
	}
	if !file.HasSize || file.Size != size {
		fs.t.Errorf("ViewFile shows the size %d %s, and that a set has it: %v. Want %d and true (ADR 0069 §2)", file.Size, when, file.HasSize, size)
	}
	if !created.IsNew || !created.HasRecord {
		fs.t.Errorf("ViewObject of the new file has IsNew %v and HasRecord %v %s, want true for both (ADR 0069 §2)", created.IsNew, created.HasRecord, when)
	}
	isMade := func(c dir.Change) bool { return c.New.Name == name && c.New.Number == uint64(made) }
	if len(names.Changes) != 1 || !isMade(names.Changes[0]) || names.More {
		fs.t.Errorf("ViewDir gives the changes %+v and More %v %s, want one with the name %q for %d, and false (ADR 0069 §2)", names.Changes, names.More,
			when, name, made)
	}
}

// testGapsStoredSize checks the size of a file in the stored root. No point may run.
func testGapsStoredSize(fs *testFS, when string, n inode.Number, want uint64) {
	fs.t.Helper()
	if r, ok := fs.record(n); !ok || r.Tree.Size != want {
		fs.t.Errorf("the stored root has the file %d: %v, with the size %d, %s, want true and %d (ADR 0068 §3, §4)", n, ok, r.Tree.Size, when, want)
	}
}

// TestGaps_LostBesideManyCalls covers ADR 0068 §9: a mount loses its bucket to another writer while many calls run, with no order
// between them. Each answer is nil, vfs.ErrROFS or vfs.ErrIO.
func TestGaps_LostBesideManyCalls(t *testing.T) {
	const callers = 8
	x, files := testWholeNew(t, 4, nil)
	x.said.take()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// No point of this mount may run before the other writer has the bucket. Else the Swap of that writer could find it, and fail. A
	// point starts for a call that waits for a change or for room, or when the interval is over (ADR 0068 §7). Until isTaken no call
	// waits for a change, and the clock stands still. No caller waits for room either: these changes leave each block and each
	// record that the callers need in the live set, so the Charge of their steps is 0 (ADR 0068 §13). After isTaken the calls ask
	// for points, and the first one finds the other writer.
	first := x.b.objects.count()
	for _, n := range files {
		x.fs.do(Call{}, testAddUser(n))
	}
	var isTaken atomic.Bool
	var changes atomic.Int64 // those of the callers alone
	ends := make(chan error, callers+1)
	for i := range callers {
		n := files[i%len(files)]
		go func() {
			for ctx.Err() == nil {
				err := testWholeCall(ctx, x.fs.p, Call{Waits: isTaken.Load() && i%2 == 0}, testAddUser(n))
				if testIsStatus(err, vfs.ErrROFS) {
					ends <- nil
					return
				}
				if err != nil && !testIsStatus(err, vfs.ErrIO) {
					ends <- fmt.Errorf("a change by caller %d = %w, want nil, ErrROFS or ErrIO (ADR 0068 §9)", i, err)
					return
				}
				if err == nil {
					changes.Add(1)
				}
			}
			ends <- ctx.Err()
		}()
	}
	go func() {
		for ctx.Err() == nil {
			if !isTaken.Load() {
				time.Sleep(time.Millisecond)
				continue
			}
			err := x.fs.p.Flush(ctx)
			if testIsStatus(err, vfs.ErrIO) {
				ends <- nil
				return
			}
			if err != nil {
				ends <- fmt.Errorf("a Flush beside the changes = %w, want nil or ErrIO (ADR 0068 §9)", err)
				return
			}
		}
		ends <- ctx.Err()
	}()

	testUntil(t, "the callers have changed something", func() bool { return changes.Load() > 0 })
	if _, err := testBucketOn(t, x.b.objects).swap(); err != nil {
		t.Fatalf("the Swap of the other mount = %v, want nil (ADR 0068 §13)", err)
	}
	if n := x.swaps(first); n != 1 {
		t.Fatalf("%d writes of fsinfo began since the setup, want 1, that of the other mount, since no call has waited (ADR 0068 §7)", n)
	}
	isTaken.Store(true)
	for range callers + 1 {
		if err := testGet(t, "each caller learns that the bucket is lost (ADR 0068 §9)", ends); err != nil {
			t.Error(err)
		}
	}

	testUntil(t, "the end of the mount is logged (ADR 0068 §13)", func() bool { return x.fs.log.count() > 0 })
	x.fs.wantMountLine("after another writer", "Diverged", volume.ErrDiverged)
	if lines := x.said.take(); len(lines) != 1 || lines[0].level != slog.LevelError || lines[0].message != testTheirsLine {
		t.Errorf("the volume has logged %+v, want one Error %q (ADR 0067 §9)", lines, testTheirsLine)
	}
	e := testGet(t, "Enter returns after the loss (ADR 0068 §9)", x.fs.beginEnter(ctx, Call{}))
	testWantRefused(t, "an Enter after the loss", e.err, vfs.ErrROFS, testEndedText)
	err := testGet(t, "Flush returns after the loss (ADR 0068 §9)", x.fs.beginFlush(ctx))
	testWantRefused(t, "a Flush after the loss", err, vfs.ErrIO, testEndedText)
	if err := testGet(t, "Stop returns (ADR 0068 §13)", x.beginStop()); !errors.Is(err, volume.ErrDiverged) {
		t.Errorf("Stop = %v, want an error that matches volume.ErrDiverged (ADR 0068 §9)", err)
	}
	x.fs.wantNoLine("after the line of the loss")
}

// TestGaps_NothingWaitsForABuild covers ADR 0068 §3 and §4, and ADR 0069 §2: while a point builds, a cut, a creation and the views of
// a read return, and the views show the new state. The point stores the state at its seal, and the next one the rest.
func TestGaps_NothingWaitsForABuild(t *testing.T) {
	fs, d := testDriver(t)
	h, n := d.reaches(testInBuild), testAt(0, 3)
	fs.do(Call{}, func(s *change.Step) error { return s.Resize(n, testSlot) })
	made := fs.create(inode.Root, "made")
	testGapsViews(fs, "while a point builds", n, testSlot, "made", made)
	time.Sleep(testPause)
	if len(h.done) > 0 {
		t.Fatalf("the call that waits for the point = %v while the point builds, want it to wait (ADR 0068 §4)", <-h.done)
	}

	h.open()
	d.wantAnswer("the call that waits for the point", h.done)
	testGapsStoredSize(fs, "after the point that was held", n, 3*testSlot)
	if _, ok := fs.record(made); ok {
		t.Error("the point that was held has stored a file that was made after its seal, want it in the next one (ADR 0068 §3)")
	}
	d.wantAnswer("a Flush", fs.beginFlush(context.Background()))
	testGapsStoredSize(fs, "after a Flush", n, testSlot)
	if _, ok := fs.record(made); !ok {
		t.Error("the stored root does not have the new file after a Flush, want it (ADR 0068 §4)")
	}
}

// TestGaps_NothingWaitsForTheBuildOfAStop covers ADR 0068 §9 and §10: the views of a read return while the last point of a Stop
// builds.
func TestGaps_NothingWaitsForTheBuildOfAStop(t *testing.T) {
	fs, d := testDriver(t)
	n := testAt(0, 3)
	d.changes()
	fs.do(Call{}, func(s *change.Step) error { return s.Resize(n, testSlot) })
	made := fs.create(inode.Root, "made")
	gate := testNewGate(t, true)
	d.set(func(p *testPlan) { p.name = func(block.Ref) { gate.wait(context.Background()) } })
	stopped := d.beginStop(context.Background())
	testUntil(t, "the last point is held in build", func() bool { return gate.entered.Load() > 0 })
	testGapsViews(fs, "while the last point of a Stop builds", n, testSlot, "made", made)
	time.Sleep(testPause)
	if len(stopped) > 0 {
		t.Fatalf("Stop = %v while its last point builds, want it to wait (ADR 0068 §13)", <-stopped)
	}

	gate.open()
	d.wantAnswer("Stop", stopped)
	d.wantStoredUsers("after Stop", 1)
	testGapsStoredSize(fs, "after Stop", n, testSlot)
	if _, ok := fs.record(made); !ok {
		t.Error("the stored root does not have the new file after Stop, want it (ADR 0068 §6)")
	}
}

// TestGaps_ManyCutsStoreOneBlock covers ADR 0068 §8: of many cuts between two points only the last one costs a block of data, and
// cuts in a hole cost none.
func TestGaps_ManyCutsStoreOneBlock(t *testing.T) {
	const chunks = 64
	x, _ := testWholeNew(t, 0, nil)
	stores := func(when string) (blocks int) {
		t.Helper()
		first := x.b.objects.count()
		x.stores(when)
		for _, r := range x.b.objects.since(first) {
			if r.method == testMethodPut && strings.HasPrefix(r.key, "b/") {
				blocks++
			}
		}
		return blocks
	}
	cuts := func(n inode.Number) {
		t.Helper()
		for i := uint64(chunks - 2); i >= 1; i-- {
			x.model.resize(n, i*testSlot+100)
		}
	}

	full := x.model.create(inode.Root, false)
	x.model.write(full, 0, testNoise()[:chunks*testSlot])
	if got := stores("of a file with 64 chunks"); got != chunks {
		t.Fatalf("a new file of %d chunks took %d writes of a key b/, and the test needs one for each chunk", chunks, got)
	}
	cuts(full)
	if got := stores("after the cuts"); got > 1 {
		t.Errorf("%d cuts of a file took %d writes of a block of data, want at most 1, for the last cut (ADR 0068 §8)", chunks-2, got)
	}
	x.wantStored("after the cuts of a file", x.model.now)

	hole := x.model.create(inode.Root, false)
	x.model.resize(hole, chunks*testSlot)
	if got := stores("of a hole"); got != 0 {
		t.Errorf("a file that is one hole took %d writes of a block of data, want none (ADR 0068 §8)", got)
	}
	cuts(hole)
	if got := stores("after the cuts of a hole"); got != 0 {
		t.Errorf("%d cuts of a hole took %d writes of a block of data, want none (ADR 0068 §8)", chunks-2, got)
	}
	x.wantStored("after the cuts of a hole", x.model.now)
}

// TestGaps_CanceledStoreIsAFailure covers ADR 0068 §5: a store that gives context.Canceled, although the ctx of the Put is alive, has
// failed like any other. The point is tried again.
func TestGaps_CanceledStoreIsAFailure(t *testing.T) {
	fs, d := testDriver(t)
	var ended atomic.Int64
	d.set(func(p *testPlan) {
		p.put = func(ctx context.Context) (Report, error) {
			if ctx.Err() != nil {
				ended.Add(1)
			}
			return Report{}, context.Canceled
		}
	})
	d.changes()
	d.at(5)
	d.wantTimers("after the failure", 5, 60, 30, 5, 30, 1)
	d.wantWarn("after the failure", testNotStoredLine, 1, 1, context.Canceled)
	if ended.Load() != 0 {
		t.Error("the ctx of Put had ended, want it alive (ADR 0068 §13)")
	}
	fs.wantMachines("in the pause", mountWritable, phaseIdle, healthFailing)

	d.set(func(p *testPlan) { p.put = nil })
	d.at(6)
	d.wantAgain("after the pause", 2, 1)
	d.idle("after the pause")
	d.wantStoredUsers("after the pause", 1)
}

// TestGaps_RemovalBesideAWriteLeavesNoCharge covers ADR 0068 §8: a removal beside a WRITE of the same file leaves neither a charge nor
// room behind.
func TestGaps_RemovalBesideAWriteLeavesNoCharge(t *testing.T) {
	t.Run("many rounds", func(t *testing.T) {
		const rounds = 50
		var files []testFile
		for i := range uint64(rounds) {
			files = append(files, testFile{n: testAt(0, 2+i), chunks: 1})
		}
		fs := testStocked(t, testSlot, files...)
		d := testNewDriven(t, fs)
		d.start(nil)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		for i, file := range files {
			start := make(chan struct{})
			begins := func(c Call, step func(*change.Step) error) <-chan error {
				done := make(chan error, 1)
				go func() {
					<-start
					done <- testWholeCall(ctx, fs.p, c, step)
				}()
				return done
			}
			wrote := begins(Call{Room: 512 * testKiB, Bulk: true}, testGapsWrite(file.n, 10, 100))
			// Half of the removals wait, so that points run beside the calls.
			removed := begins(Call{Waits: i%2 == 0}, testGapsFree(file.n))
			close(start)
			if err := testGet(t, "the WRITE returns (ADR 0068 §13)", wrote); err != nil && !errors.Is(err, testErrGone) {
				t.Fatalf("the WRITE of round %d = %v, want nil or an error that matches %v (ADR 0068 §13)", i, err, testErrGone)
			}
			d.wantAnswer(fmt.Sprintf("the removal of round %d", i), removed)
		}
		d.wantAnswer("a Flush", fs.beginFlush(ctx))
		d.idle("after the rounds")
		for _, file := range files {
			if _, ok := fs.record(file.n); ok {
				t.Errorf("the stored root still has the file %d after its removal, want it gone (ADR 0068 §4)", file.n)
			}
		}
		testUntil(t, "the live set, the sealed set and the rooms are all charged 0 (ADR 0068 §8)", func() bool {
			live, sealed, rooms := fs.p.budget.Amounts()
			return live == 0 && sealed == 0 && rooms == 0
		})
	})
	t.Run("the removal comes while the WRITE fetches", func(t *testing.T) {
		n := testAt(0, 2)
		fs, twin := testNew(t, testSlot, testFile{n: n, chunks: 2}), testNew(t, testSlot, testFile{n: n, chunks: 2})
		twin.do(Call{}, testGapsFree(n))

		held := fs.hold(fs.data[n][0], false)
		pass := fs.enter(Call{})
		wrote := testBegin(pass, testGapsWrite(n, 10, 100))
		testGet(t, "the WRITE fetches the old chunk", held.begun)
		fs.do(Call{}, testGapsFree(n))
		held.let()
		r := testGet(t, "the WRITE returns when its chunk has come (ADR 0068 §13)", wrote)
		pass.End()
		testWantError(t, "a WRITE to a file that was removed meanwhile", r.err, vfs.ErrIO, testErrGone)
		if got, want := fs.live(), twin.live(); got != want {
			t.Errorf("the live set is charged %d bytes, want %d, as after the removal alone (ADR 0068 §8)", got, want)
		}
		fs.wantRooms("after both calls", 0)
	})
}

// TestGaps_RemovalGivesRoomToTheNext covers ADR 0068 §8 and §13: what a removal takes out of the live set lets the next call in. A
// removal can wait for room as any call. This one needs none, since the write before it left each block and the record that it needs in
// the live set. So its Charge is 0.
func TestGaps_RemovalGivesRoomToTheNext(t *testing.T) {
	n := testAt(0, 2)
	fs := testNew(t, testMiB, testFile{n: n})
	fs.do(Call{}, testWrite(n, 0, testMiB))
	fs.takeRest()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	entry := fs.beginEnter(ctx, Call{Room: 512 * testKiB})
	fs.waiting(1)
	fs.stillAsks("before the removal", entry)

	fs.do(Call{}, testGapsFree(n))
	fs.entered(entry).End()
	fs.waiting(0)
}

// TestGaps_IntervalBounds covers ADR 0068 §7 and §13: a mount works with the shortest and with the longest Config.Interval that there
// is.
func TestGaps_IntervalBounds(t *testing.T) {
	begins := func(t *testing.T, interval time.Duration) (*testFS, *testDriven) {
		t.Helper()
		fs := testStocked(t, testSlot, testFile{n: testAt(0, 2)})
		d := testNewDriven(t, fs)
		d.start(func(c *Config) { c.Interval = interval })
		return fs, d
	}
	t.Run("1 ns", func(t *testing.T) {
		_, d := begins(t, 1)
		for i := range 2 {
			when := fmt.Sprintf("by the clock, point %d", i+1)
			d.changes()
			d.at(i + 1)
			d.idle(when)
			d.wantStoredUsers(when, i+1)
		}
		d.stops()
		d.wantMade("in all", testMethodPut, testMethodSwap, testMethodPut, testMethodSwap, testMethodQuiet, testMethodClose)
	})
	t.Run("the longest", func(t *testing.T) {
		fs, d := begins(t, math.MaxInt64)
		d.changes()
		d.at(10 * 60 * 60)
		// The driver has heard of the new time when it calls Refresh.
		d.untilMade(testMethodRefresh)
		time.Sleep(testPause)
		if made := d.made(); slices.Contains(made, testMethodPut) {
			t.Errorf("the Store got the calls %v within 10 h, want no Put, since the interval is longer (ADR 0068 §7)", made)
		}
		d.wantStoredUsers("before a Flush", 0)
		d.wantAnswer("a Flush", fs.beginFlush(context.Background()))
		d.wantStoredUsers("after a Flush", 1)
		d.stops()
	})
}

// TestGaps_StopThatLosesTheBucket covers ADR 0068 §9 and §13: a last point that cannot be stored. After a divergence there is no
// second Swap, and Stop says that the change is not known to be stored, since the points stopped in a Swap. A store that refuses each
// Swap is asked until the ctx of Stop ends. Each of those Swaps stored nothing, so Stop says that the change is lost.
func TestGaps_StopThatLosesTheBucket(t *testing.T) {
	t.Run("another writer has the bucket", func(t *testing.T) {
		fs, d := testDriver(t)
		d.set(func(p *testPlan) {
			p.swap = func(context.Context) (Report, error) { return Report{}, volume.ErrDiverged }
		})
		d.changes()
		d.wantLost("after a divergence of the last point", d.stop(context.Background()), 0, 1, volume.ErrDiverged)
		fs.wantMountLine("after a divergence of the last point", "Diverged", volume.ErrDiverged)
		d.wantMade("in all", testMethodQuiet, testMethodPut, testMethodSwap, testMethodClose)
		if mode, phase := fs.p.mode.State(), fs.phaseNow(); mode != mountClosed || phase != phaseStopped {
			t.Errorf("the mount is %v and %v after Stop, want %v and %v (ADR 0068 §10)", mode, phase, mountClosed, phaseStopped)
		}
		e := testGet(t, "Enter returns after Stop (ADR 0068 §13)", fs.beginEnter(context.Background(), Call{}))
		testWantRefused(t, "an Enter after Stop", e.err, vfs.ErrJukebox, testClosedText)
	})
	t.Run("no Swap is done until the ctx ends", func(t *testing.T) {
		fs, d := testDriver(t)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		d.set(func(p *testPlan) {
			p.swap = func(context.Context) (Report, error) { return Report{}, volume.ErrNotStored }
		})
		d.changes()
		stopped := d.beginStop(ctx)
		d.wantTimers("after the first Swap", 5, 60, 30, 5, 30, 1)
		d.wantWarn("after the first Swap", testNotStoredLine, 1, 1, volume.ErrNotStored)
		d.at(1)
		d.wantTimers("after the second Swap", 5, 60, 30, 5, 30, 1, 5, 30, 2)
		d.wantWarn("after the second Swap", testNotStoredLine, 2, 2, volume.ErrNotStored)
		cancel()
		d.wantLost("after two Swaps that stored nothing", testGet(t, "Stop returns (ADR 0068 §13)", stopped), 1, 0, volume.ErrNotStored)
		d.wantMade("in all", testMethodQuiet, testMethodPut, testMethodSwap, testMethodPut, testMethodSwap, testMethodClose)
		fs.wantNoLine("after Stop")
	})
}
