package point

// Tests of the idle Refresh, part P6c of ADR 0068, stage 4: when it runs, what cuts it off, the doubt and the end that it can
// give, and the view of a read-only mount. driver_test.go has the tools.
//
// Spec: ADR 0068 §9, §10 and §13 (What the contract of part P6c settles, The idle Refresh). Every test also ends with the checks of
// testDriven.finish and testFS.finish.
//
//   - testRefreshing is a mount beside a second root in the same bucket.
//   - testHeldRefresh is a Refresh that is held, also after the end of its ctx.

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"

	"strata/internal/inode"
	"strata/internal/vfs"
	"strata/internal/volume"
)

// testRootLine is logged when a read-only mount cannot read a new root directory (ADR 0068 §13).
const testRootLine = "the root directory of a newer fsinfo cannot be read; the mount keeps its view"

// testRefreshing is a mount with a driver. other is a second state in the same blocks, with another root.
func testRefreshing(t *testing.T, isReadOnly bool) (fs *testFS, d *testDriven, other *testFS) {
	t.Helper()
	fs = testStocked(t, testSlot, testFile{n: testAt(0, 2)})
	other = testStockedOn(t, fs.blocks, testSlot, testFile{n: testAt(0, 2)}, testFile{n: testAt(0, 4)})
	if fs.store.root == other.store.root {
		t.Fatal("both states have the same root, and the test needs two")
	}
	d = testNewDriven(t, fs)
	d.start(func(c *Config) { c.ReadOnly = isReadOnly })
	return fs, d, other
}

// toRefresh moves the clock to 60 s, the time of the first Refresh. On a writable mount, the interval ends at 57 s and begins
// again, so that it does not end at 60 s too.
func (d *testDriven) toRefresh() {
	d.t.Helper()
	if d.fs.p.mode.State() == mountReadOnly {
		d.wantTimers("on a read-only mount", 60)
	} else {
		d.at(57)
		d.wantTimers("after an interval without a change", 5, 60, 5)
		d.wantMade("before 60 s")
	}
	d.at(60)
}

// viewRoot is the root that a read of the mount uses.
func (d *testDriven) viewRoot() inode.FileRecord {
	return d.fs.p.Sets().ViewObject(inode.Root).Root
}

// wantView checks the root that a read of the mount uses.
func (d *testDriven) wantView(when string, want inode.FileRecord) {
	d.t.Helper()
	if got := d.viewRoot(); got != want {
		d.t.Errorf("a view reads below the root %+v %s, want %+v (ADR 0068 §13)", got, when, want)
	}
}

// refreshes makes Refresh give this. If root is not nil, Durable has it from then on.
func (d *testDriven) refreshes(root *inode.FileRecord, isNew bool, err error) {
	d.set(func(p *testPlan) {
		p.refresh = func(context.Context) (bool, error) {
			if root != nil {
				d.fs.store.root = *root
			}
			return isNew, err
		}
	})
}

// testHeldRefresh is a Refresh that is held at in until its ctx ends, and then at out until the test opens that.
type testHeldRefresh struct {
	in, out *testGate
}

func (d *testDriven) holdsRefresh() testHeldRefresh {
	h := testHeldRefresh{testNewGate(d.t, false), testNewGate(d.t, true)}
	d.set(func(p *testPlan) {
		p.refresh = func(ctx context.Context) (bool, error) {
			err := h.in.wait(ctx)
			h.out.wait(ctx)
			return false, err
		}
	})
	return h
}

// untilHeld waits until Refresh is held.
func (h testHeldRefresh) untilHeld(t *testing.T) {
	t.Helper()
	testUntil(t, "Refresh runs at 60 s (ADR 0068 §13)", func() bool { return h.in.entered.Load() == 1 })
}

// untilCut waits until the ctx of Refresh has ended.
func (h testHeldRefresh) untilCut(t *testing.T) {
	t.Helper()
	testUntil(t, "the ctx of Refresh ends (ADR 0068 §13)", func() bool { return h.in.cut.Load() == 1 })
}

// TestIdleRefresh covers ADR 0068 §13, The idle Refresh: it comes after 60 s, and again after 60 s more. On a writable mount, a
// result that is no doubt and no divergence does nothing.
func TestIdleRefresh(t *testing.T) {
	for _, tc := range []struct {
		name  string
		isNew bool
		err   error
	}{
		{"nothing is new", false, nil},
		{"fsinfo is new", true, nil},
		{"an error", false, testErrAway},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fs, d, other := testRefreshing(t, false)
			root := d.viewRoot()
			d.refreshes(&other.store.root, tc.isNew, tc.err)
			d.toRefresh()
			d.wantTimers("after the first Refresh", 5, 60, 5, 60)
			d.wantMade("at 60 s", testMethodRefresh)

			// The interval ends at 117 s, and then at 122 s.
			d.at(117)
			d.wantTimers("at 117 s", 5, 60, 5, 60, 5)
			time.Sleep(testPause)
			d.wantMade("before 120 s", testMethodRefresh)
			d.at(120)
			d.wantTimers("after the second Refresh", 5, 60, 5, 60, 5, 60)
			d.wantMade("at 120 s", testMethodRefresh, testMethodRefresh)
			fs.wantMachines("after two calls of Refresh", mountWritable, phaseIdle, healthAnswering)
			d.wantView("after two calls of Refresh", root)
			fs.wantNoLine("after two calls of Refresh")
		})
	}
}

// TestPointCutsTheRefresh covers ADR 0068 §13: a point that is due ends the ctx of an idle Refresh, and starts when that has
// returned. The cut is no failure and gets no line.
func TestPointCutsTheRefresh(t *testing.T) {
	// ends lets the Refresh go that was cut off. The first try of the point fails.
	ends := func(fs *testFS, d *testDriven, h testHeldRefresh, list ...int) {
		fs.t.Helper()
		h.untilCut(d.t)
		time.Sleep(testPause)
		d.wantMade("while a Refresh that was cut off still runs", testMethodRefresh)
		fs.wantNoLine("after a Refresh was cut off")
		h.out.open()
		d.wantTimers("in all", list...)
		d.wantMade("in all", testMethodRefresh, testMethodPut)
		d.wantWarn("after the point has failed", testNotStoredLine, 1, 1, testErrStore)
	}
	t.Run("a call waits", func(t *testing.T) {
		fs, d, _ := testRefreshing(t, false)
		d.set(func(p *testPlan) { p.put = testRefuses })
		h := d.holdsRefresh()
		d.toRefresh()
		h.untilHeld(t)
		done := d.begin(context.Background(), testAddUser(testAt(0, 2)))
		ends(fs, d, h, 5, 60, 5, 30, 120, 60, 5, 30, 1)
		testStillWaits(fs, "a call whose point has failed", 1, done)
	})
	t.Run("the interval ends", func(t *testing.T) {
		fs, d, _ := testRefreshing(t, false)
		d.set(func(p *testPlan) { p.put = testRefuses })
		h := d.holdsRefresh()
		d.toRefresh()
		h.untilHeld(t)
		d.changes()
		time.Sleep(testPause)
		if h.in.cut.Load() != 0 {
			t.Error("a change that nobody waits for ends the ctx of Refresh before the interval is over (ADR 0068 §13)")
		}
		d.at(62)
		ends(fs, d, h, 5, 60, 5, 30, 60, 5, 30, 1)
	})
}

// TestCutRefreshFindsSomething covers ADR 0068 §13: the result of a Refresh that a point has cut off is dealt with as any other. A
// doubt comes first, and the point only after it. A divergence ends the mount.
func TestCutRefreshFindsSomething(t *testing.T) {
	setup := func(t *testing.T, err error) (*testFS, *testDriven, <-chan error) {
		fs, d, _ := testRefreshing(t, false)
		h := testHeldRefresh{testNewGate(t, false), testNewGate(t, true)}
		d.set(func(p *testPlan) {
			p.refresh = func(ctx context.Context) (bool, error) {
				h.in.wait(ctx)
				h.out.wait(ctx)
				return false, err
			}
		})
		d.toRefresh()
		h.untilHeld(t)
		done := d.begin(context.Background(), testAddUser(testAt(0, 2)))
		h.untilCut(t)
		time.Sleep(testPause)
		d.wantMade("while a Refresh that was cut off still runs", testMethodRefresh)
		h.out.open()
		return fs, d, done
	}
	t.Run("a doubt", func(t *testing.T) {
		fs, d, done := setup(t, volume.ErrInDoubt)
		d.wantTimers("after the doubt", 5, 60, 5, 30, 120, 60, 1)
		time.Sleep(testPause)
		d.wantMade("in the doubt", testMethodRefresh)
		fs.wantMachines("in the doubt", mountWritable, phaseDoubt, healthFailing)
		testStillWaits(fs, "a call in the doubt", 1, done)
		d.at(61)
		d.wantAnswer("the call that has cut the Refresh off", done)
		d.wantAgain("after the point", 1, 1)
		d.idle("after the point")
		d.wantMade("in all", testMethodRefresh, testMethodSettle, testMethodPut, testMethodSwap)
		d.wantTimers("in all", 5, 60, 5, 30, 120, 60, 1, 5, 30)
		d.wantStoredUsers("after the point", 1)
	})
	t.Run("a divergence", func(t *testing.T) {
		fs, d, done := setup(t, volume.ErrDiverged)
		err := testGet(t, "the call that has cut the Refresh off returns", done)
		testWantRefused(t, "the call that has cut the Refresh off", err, vfs.ErrIO, testEndedText)
		d.wantEnded("after a divergence", mountDiverged, volume.ErrDiverged)
		time.Sleep(testPause)
		d.wantMade("after a divergence", testMethodRefresh)
		d.wantTimers("after a divergence", 5, 60, 5, 30, 120)
		fs.wantNoLine("after the line of the end")
	})
}

// TestNoRefreshBesideAPoint covers ADR 0068 §13: if a try runs when the 60 s are over, that Refresh is left out, and the next
// 60 s begin.
func TestNoRefreshBesideAPoint(t *testing.T) {
	for _, moment := range []string{testInDeafPut, testInDeafSettle} {
		t.Run(moment, func(t *testing.T) {
			fs, d := testDriver(t)
			h := d.reaches(moment)
			list := []int{5, 60, 30, 120, 5, 30}
			if moment == testInDeafSettle {
				list = append(list, 1)
			}
			d.wantTimers("while the point is held", list...)
			for _, at := range []int{5, 30, 57} {
				d.at(at)
				list = append(list, 5)
				d.wantTimers(fmt.Sprintf("after the interval, at %d s", at), list...)
			}
			if moment == testInDeafPut {
				d.untilLine("after 30 s of the point")
				fs.wantLine("after 30 s of the point", slog.LevelInfo, testLateLine, "set")
			}
			d.at(60)
			list = append(list, 60)
			d.wantTimers("at 60 s", list...)
			time.Sleep(testPause)
			d.wantMade("at 60 s, "+moment, testMadeAt(moment)...)
			h.open()
			d.wantAnswer("the call of the point", h.done)
			d.idle("after the point")
			if moment == testInDeafSettle {
				d.wantAgain("after the doubt", 1, 1)
			}
			fs.wantNoLine("after the point")
		})
	}
}

// TestIdleDoubt covers ADR 0068 §13: a Refresh in doubt makes the store Failing, and Settle is tried with the pauses of §5. If no
// set has a change at its end, the store answers again and the count of failures is 0. A writable mount keeps its view.
func TestIdleDoubt(t *testing.T) {
	fs, d, other := testRefreshing(t, false)
	root := d.viewRoot()
	d.refreshes(nil, false, volume.ErrInDoubt)
	d.set(func(p *testPlan) { p.settle = testSettleDoubt })
	d.toRefresh()
	d.wantTimers("after the doubt", 5, 60, 5, 60, 1)
	fs.wantMachines("in the doubt", mountWritable, phaseDoubt, healthFailing)
	d.at(61)
	d.wantTimers("after a Settle that decides nothing", 5, 60, 5, 60, 1, 2)
	d.at(62)
	d.wantTimers("after the interval", 5, 60, 5, 60, 1, 2, 5)
	fs.wantMachines("in the doubt, after a Settle", mountWritable, phaseDoubt, healthFailing)
	d.set(func(p *testPlan) {
		p.settle = func(context.Context) error {
			fs.store.root = other.store.root
			return nil
		}
	})
	d.at(63)
	d.idle("after the doubt has ended")
	fs.wantMachines("after the doubt has ended", mountWritable, phaseIdle, healthAnswering)
	time.Sleep(testPause)
	d.wantMade("after the doubt has ended", testMethodRefresh, testMethodSettle, testMethodSettle)
	d.wantView("after the doubt has ended", root)
	fs.wantNoLine("after a doubt without a point")

	d.set(func(p *testPlan) { p.put = testRefuses })
	d.changes()
	d.at(67)
	d.wantTimers("in all", 5, 60, 5, 60, 1, 2, 5, 30, 5, 30, 1)
	d.wantWarn("after a point that failed", testNotStoredLine, 1, 1, testErrStore)
	d.wantMade("in all", testMethodRefresh, testMethodSettle, testMethodSettle, testMethodPut)
}

// TestIdleDoubtWithAChange covers ADR 0068 §13: if a set has a change when the doubt of a Refresh ends, a point starts at once, and
// the store stays Failing until that is stored.
func TestIdleDoubtWithAChange(t *testing.T) {
	fs, d, _ := testRefreshing(t, false)
	gate := testNewGate(t, true)
	d.refreshes(nil, false, volume.ErrInDoubt)
	d.set(func(p *testPlan) {
		p.put = func(ctx context.Context) (Report, error) { return Report{}, gate.wait(ctx) }
	})
	d.toRefresh()
	d.wantTimers("after the doubt", 5, 60, 5, 60, 1)
	d.changes()
	held := fs.beginEnter(context.Background(), Call{Waits: true})
	testWaits(fs, "an Enter in the doubt", 1, held)
	d.wantMade("in the doubt", testMethodRefresh)
	d.at(61)
	testUntil(t, "Put runs after the doubt, and the clock does not move (ADR 0068 §13)", func() bool { return gate.entered.Load() == 1 })
	time.Sleep(testPause)
	testStillWaits(fs, "an Enter before the point is stored", 1, held)
	fs.wantMachines("while the point runs", mountWritable, phaseStoring, healthFailing)
	fs.wantNoLine("while the point runs")
	gate.open()
	fs.entered(held).End()
	d.idle("after the point")
	d.wantTimers("in all", 5, 60, 5, 60, 1, 30, 30, 5, 30)
	d.wantMade("in all", testMethodRefresh, testMethodSettle, testMethodPut, testMethodSwap)
	d.wantAgain("after the point", 1, 1)
	d.wantStoredUsers("after the point", 1)
}

// TestRefreshDiverges covers ADR 0068 §13: a divergence that Refresh finds ends a writable mount, and so does a panic there.
func TestRefreshDiverges(t *testing.T) {
	wantOver := func(t *testing.T, fs *testFS, d *testDriven) {
		t.Helper()
		time.Sleep(testPause)
		d.wantTimers("after the end of the mount", 5, 60, 5)
		d.stops()
		d.wantMade("in all", testMethodRefresh, testMethodQuiet, testMethodClose)
		fs.wantNoLine("after the end of the mount")
	}
	t.Run("a divergence", func(t *testing.T) {
		fs, d, _ := testRefreshing(t, false)
		diverged := fmt.Errorf("another writer, says the Store: %w", volume.ErrDiverged)
		d.refreshes(nil, false, diverged)
		d.toRefresh()
		d.wantEnded("after a divergence", mountDiverged, diverged)
		wantOver(t, fs, d)
	})
	t.Run("a panic", func(t *testing.T) {
		fs, d, _ := testRefreshing(t, false)
		d.set(func(p *testPlan) {
			p.refresh = func(context.Context) (bool, error) {
				testPanicsHere()
				return false, nil
			}
		})
		d.toRefresh()
		d.untilLine("after a panic")
		line := fs.wantLine("after a panic", slog.LevelError, testMountLine, "mode", "err")
		testWantPanicText(t, line.attrs["err"])
		if line.attrs["mode"] != "Halted" {
			t.Errorf("the line has the mode %q after a panic of Refresh, want Halted (ADR 0068 §13)", line.attrs["mode"])
		}
		fs.wantMachines("after a panic", mountHalted, phaseStopped, healthAnswering)
		wantOver(t, fs, d)
	})
}

// testWantPanicText checks what a line says of a panic of testPanicsHere: the type and the function, and not the value.
func testWantPanicText(t *testing.T, text string) {
	t.Helper()
	if !strings.Contains(text, "testCrash") || !strings.Contains(text, "testPanicsHere") || strings.Contains(text, testSecret) {
		t.Errorf("the line has the err %q, want the type testCrash, a frame of testPanicsHere, and not the value (ADR 0068 §13)", text)
	}
}

// TestReadOnlyView covers ADR 0068 §13: a read-only mount compares the root of Durable with that of its view after each Refresh,
// whatever that gave. It moves only to a root whose root directory it can read.
func TestReadOnlyView(t *testing.T) {
	fs, d, other := testRefreshing(t, true)
	first, second := d.viewRoot(), other.store.root
	repair := fs.blocks.lose(other.inodes[uint64(inode.Root)/inode.PerBlock])
	d.refreshes(&second, true, nil)
	d.toRefresh()
	d.wantTimers("after the first Refresh", 60, 60)
	d.untilLine("after a root that cannot be read")
	if line := fs.wantLine("after a root that cannot be read", slog.LevelError, testRootLine, "err"); line.attrs["err"] == "" {
		t.Error("the line of a root that cannot be read has an empty err (ADR 0068 §13)")
	}
	d.wantView("after a root that cannot be read", first)

	// Refresh finds nothing new, and the view is still behind.
	repair()
	d.refreshes(nil, false, nil)
	d.at(120)
	d.wantTimers("after the second Refresh", 60, 60, 60)
	testUntil(t, "the view moves to the new root (ADR 0068 §13)", func() bool { return d.viewRoot() == second })

	// An error of Refresh does not stop the comparison.
	d.refreshes(&first, false, testErrAway)
	d.at(180)
	d.wantTimers("after the third Refresh", 60, 60, 60, 60)
	testUntil(t, "the view moves after an error of Refresh too (ADR 0068 §13)", func() bool { return d.viewRoot() == first })
	fs.wantMachines("after three calls of Refresh", mountReadOnly, phaseIdle, healthAnswering)
	fs.wantNoLine("after the view has moved")
	d.stops()
	d.wantMade("in all", testMethodRefresh, testMethodRefresh, testMethodRefresh, testMethodQuiet, testMethodClose)
}

// TestReadOnlyPanic covers ADR 0068 §13: on a read-only mount, a panic of Refresh is an error of that try, and nothing ends.
func TestReadOnlyPanic(t *testing.T) {
	fs, d, other := testRefreshing(t, true)
	root := d.viewRoot()
	d.set(func(p *testPlan) {
		p.refresh = func(context.Context) (bool, error) {
			testPanicsHere()
			return false, nil
		}
	})
	d.toRefresh()
	d.wantTimers("after a panic", 60, 60)
	d.untilLine("after a panic")
	testWantPanicText(t, fs.wantLine("after a panic", slog.LevelError, testRootLine, "err").attrs["err"])
	fs.wantMachines("after a panic", mountReadOnly, phaseIdle, healthAnswering)
	d.wantView("after a panic", root)

	d.refreshes(&other.store.root, true, nil)
	d.at(120)
	d.wantTimers("after the next Refresh", 60, 60, 60)
	testUntil(t, "the view moves after the next Refresh (ADR 0068 §13)", func() bool { return d.viewRoot() == other.store.root })
	fs.wantNoLine("after the next Refresh")
	d.stops()
	d.wantMade("in all", testMethodRefresh, testMethodRefresh, testMethodQuiet, testMethodClose)
}

// TestStopCutsTheRefresh covers ADR 0068 §13, Stop: it ends the ctx of an idle Refresh, waits for its return, and closes the Store
// only then.
func TestStopCutsTheRefresh(t *testing.T) {
	for _, isReadOnly := range []bool{true, false} {
		t.Run(fmt.Sprintf("read-only: %v", isReadOnly), func(t *testing.T) {
			fs, d, _ := testRefreshing(t, isReadOnly)
			h := d.holdsRefresh()
			d.toRefresh()
			h.untilHeld(t)
			stopped := d.beginStop(context.Background())
			h.untilCut(t)
			time.Sleep(testPause)
			d.wantMade("while Refresh still runs", testMethodRefresh, testMethodQuiet)
			if len(stopped) > 0 {
				t.Fatalf("Stop = %v while Refresh runs, want it to wait (ADR 0068 §13)", <-stopped)
			}
			h.out.open()
			d.wantAnswer("Stop", stopped)
			d.wantMade("in all", testMethodRefresh, testMethodQuiet, testMethodClose)
			fs.wantMachines("after Stop", mountClosed, phaseStopped, healthAnswering)
			fs.wantNoLine("after Stop")
		})
	}
	t.Run("in the read of a new root directory", func(t *testing.T) {
		fs, d, other := testRefreshing(t, true)
		root := d.viewRoot()
		read := fs.hold(other.inodes[uint64(inode.Root)/inode.PerBlock], false)
		d.refreshes(&other.store.root, true, nil)
		d.toRefresh()
		testGet(t, "the read of the new root directory begins (ADR 0068 §13)", read.begun)
		d.stops()
		if !read.isCut.Load() {
			t.Error("the ctx of the read of the new root directory has not ended with Stop, want it cut off (ADR 0068 §13)")
		}
		d.wantMade("in all", testMethodRefresh, testMethodQuiet, testMethodClose)
		d.wantView("after Stop", root)
		fs.wantNoLine("after a read that Stop has cut off")
	})
	t.Run("and it panics after that", func(t *testing.T) {
		fs, d, _ := testRefreshing(t, true)
		root := d.viewRoot()
		h := testHeldRefresh{testNewGate(t, false), testNewGate(t, true)}
		d.set(func(p *testPlan) {
			p.refresh = func(ctx context.Context) (bool, error) {
				h.in.wait(ctx)
				h.out.wait(ctx)
				testPanicsHere()
				return false, nil
			}
		})
		d.toRefresh()
		h.untilHeld(t)
		stopped := d.beginStop(context.Background())
		h.untilCut(t)
		h.out.open()
		d.wantAnswer("Stop", stopped)
		d.wantMade("in all", testMethodRefresh, testMethodQuiet, testMethodClose)
		d.untilLine("after a panic in a Refresh that Stop has cut off")
		line := fs.wantLine("after a panic in a Refresh that Stop has cut off", slog.LevelError, testRootLine, "err")
		testWantPanicText(t, line.attrs["err"])
		d.wantView("after Stop", root)
	})
}

// TestStopInAnIdleDoubt covers ADR 0068 §13, Stop: it cuts off the Settle of an idle doubt only if no set has a change. With a
// change, or with a sealed set, that Settle goes on.
func TestStopInAnIdleDoubt(t *testing.T) {
	// holds makes Settle wait at in. If its ctx ends there, it waits at out, and the doubt stays. Else lands runs, and it gives nil.
	holds := func(d *testDriven, lands func()) testHeldRefresh {
		h := testHeldRefresh{testNewGate(d.t, false), testNewGate(d.t, true)}
		d.set(func(p *testPlan) {
			p.settle = func(ctx context.Context) error {
				if err := h.in.wait(ctx); err != nil {
					h.out.wait(ctx)
					return fmt.Errorf("%w: %w", volume.ErrInDoubt, err)
				}
				lands()
				return nil
			}
		})
		return h
	}
	untilSettle := func(t *testing.T, h testHeldRefresh) {
		t.Helper()
		testUntil(t, "Settle runs after the pause of 1 s (ADR 0068 §13)", func() bool { return h.in.entered.Load() == 1 })
	}
	toDoubt := func(t *testing.T) (*testFS, *testDriven, testHeldRefresh) {
		t.Helper()
		fs, d, _ := testRefreshing(t, false)
		d.refreshes(nil, false, volume.ErrInDoubt)
		h := holds(d, func() {})
		d.toRefresh()
		d.wantTimers("after the doubt", 5, 60, 5, 60, 1)
		d.at(61)
		untilSettle(t, h)
		return fs, d, h
	}
	// goesOn checks that a Stop that has begun leaves Settle alone.
	goesOn := func(t *testing.T, d *testDriven, h testHeldRefresh, stopped <-chan error, made ...string) {
		t.Helper()
		d.untilMade(testMethodQuiet)
		time.Sleep(testPause)
		if n := h.in.cut.Load(); n != 0 || len(stopped) > 0 {
			t.Fatalf("Stop has ended the ctx of %d calls of Settle, and has returned: %v. Want neither, since a set has a change (ADR 0068 §13)", n,
				len(stopped) > 0)
		}
		d.wantMade("while Settle is held", append(made, testMethodQuiet)...)
	}

	t.Run("no set has a change", func(t *testing.T) {
		fs, d, h := toDoubt(t)
		stopped := d.beginStop(context.Background())
		testUntil(t, "Stop ends the ctx of Settle, and the clock does not move (ADR 0068 §13)", func() bool { return h.in.cut.Load() == 1 })
		time.Sleep(testPause)
		d.wantMade("while Settle still runs", testMethodRefresh, testMethodSettle, testMethodQuiet)
		if len(stopped) > 0 {
			t.Fatalf("Stop = %v while Settle runs, want it to wait (ADR 0068 §13)", <-stopped)
		}
		h.out.open()
		d.wantAnswer("Stop", stopped)
		d.wantMade("in all", testMethodRefresh, testMethodSettle, testMethodQuiet, testMethodClose)
		fs.wantNoLine("after Stop")
	})
	t.Run("the live set has a change", func(t *testing.T) {
		fs, d, h := toDoubt(t)
		d.changes()
		stopped := d.beginStop(context.Background())
		goesOn(t, d, h, stopped, testMethodRefresh, testMethodSettle)
		h.in.open()
		d.wantAnswer("Stop", stopped)
		d.wantMade("in all", testMethodRefresh, testMethodSettle, testMethodQuiet, testMethodPut, testMethodSwap, testMethodClose)
		d.wantAgain("after the last point", 1, 1)
		d.wantStoredUsers("after Stop", 1)
		fs.wantNoLine("after Stop")
	})
	t.Run("a point is in doubt", func(t *testing.T) {
		fs, d := testDriver(t)
		h := holds(d, d.lands)
		d.set(func(p *testPlan) { p.swap = testDoubt })
		done := d.begin(context.Background(), testAddUser(testAt(0, 2)))
		d.wantTimers("after the doubt", 5, 60, 30, 120, 5, 30, 1)
		d.wantWarn("after the doubt", testInDoubtLine, 1, 1, volume.ErrInDoubt)
		d.at(1)
		untilSettle(t, h)
		stopped := d.beginStop(context.Background())
		goesOn(t, d, h, stopped, testMethodPut, testMethodSwap, testMethodSettle)
		h.in.open()
		d.wantAnswer("Stop", stopped)
		d.wantAnswer("the call whose point was in doubt", done)
		d.wantMade("in all", testMethodPut, testMethodSwap, testMethodSettle, testMethodQuiet, testMethodClose)
		d.wantAgain("after the doubt", 1, 1)
		d.wantStoredUsers("after Stop", 1)
		fs.wantNoLine("after Stop")
	})
}

// TestIdleDoubtDiverges covers ADR 0068 §13, What follows a try: a Settle without a sealed set that finds another writer ends the
// mount, and is no further doubt.
func TestIdleDoubtDiverges(t *testing.T) {
	diverged := fmt.Errorf("another writer, says the Store: %w", volume.ErrDiverged)
	for _, isChanged := range []bool{false, true} {
		t.Run(fmt.Sprintf("the live set has a change: %v", isChanged), func(t *testing.T) {
			fs, d, _ := testRefreshing(t, false)
			d.refreshes(nil, false, volume.ErrInDoubt)
			d.set(func(p *testPlan) { p.settle = func(context.Context) error { return diverged } })
			d.toRefresh()
			timers := []int{5, 60, 5, 60, 1}
			d.wantTimers("after the doubt", timers...)
			if isChanged {
				d.changes()
				timers = append(timers, 30)
			}
			d.at(61)
			d.wantEnded("after the divergence", mountDiverged, diverged)
			for _, at := range []int{65, 130} {
				d.at(at)
				time.Sleep(testPause)
				when := fmt.Sprintf("at %d s, after the divergence", at)
				d.wantMade(when, testMethodRefresh, testMethodSettle)
				d.wantTimers(when, timers...)
			}
			if err := testStops(d); isChanged {
				d.wantLost("after the divergence", err, 1, 0, volume.ErrDiverged)
			} else if err != nil {
				t.Errorf("Stop = %v after a divergence, want nil, since no set has a change (ADR 0068 §13)", err)
			}
			d.wantMade("in all", testMethodRefresh, testMethodSettle, testMethodQuiet, testMethodClose)
			fs.wantNoLine("after the line of the end")
		})
	}
}
