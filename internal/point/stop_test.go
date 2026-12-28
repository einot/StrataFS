package point

// Tests of Stop, part P6c of ADR 0068, stage 4: the last point, its tries, what is lost, and the order of the calls of the Store.
// driver_test.go has the tools.
//
// Spec: ADR 0068 §6 (a clean stop), §10 and §13 (What the contract of part P6c settles, Stop). Every test also ends with the checks
// of testDriven.finish: Quiet and Close are called once each, and nothing is called beside Close or after it.

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"strata/internal/block"
	"strata/internal/seal"
	"strata/internal/vfs"
	"strata/internal/volume"
)

// wantLost checks the numbers in the error of Stop, and what it matches. cause is nil for any.
func (d *testDriven) wantLost(when string, err error, lost, unknown int, cause error) {
	d.t.Helper()
	text := fmt.Sprintf("%d changes are lost, and %d are not known to be stored: ", lost, unknown)
	if err == nil || !strings.Contains(err.Error(), text) {
		d.t.Errorf("Stop = %v %s, want an error with the text %q (ADR 0068 §13)", err, when, text)
	}
	if cause != nil && !errors.Is(err, cause) {
		d.t.Errorf("Stop = %v %s, want an error that matches %v (ADR 0068 §13)", err, when, cause)
	}
}

// untilMade waits for a call of this method.
func (d *testDriven) untilMade(method string) {
	d.t.Helper()
	testUntil(d.t, method+" is called (ADR 0068 §13)", func() bool { return slices.Contains(d.made(), method) })
}

// TestStopStoresTheRest covers ADR 0068 §6 and §13: Stop makes a last point at once, also in a pause, and then closes the mount.
func TestStopStoresTheRest(t *testing.T) {
	wantClosed := func(t *testing.T, fs *testFS) {
		t.Helper()
		fs.wantMachines("after Stop", mountClosed, phaseStopped, healthAnswering)
		e := testGet(t, "Enter returns", fs.beginEnter(context.Background(), Call{}))
		testWantRefused(t, "an Enter after Stop", e.err, vfs.ErrJukebox, testClosedText)
	}
	t.Run("nothing has changed", func(t *testing.T) {
		fs, d := testDriver(t)
		d.stops()
		d.wantMade("in all", testMethodQuiet, testMethodClose)
		wantClosed(t, fs)
	})
	t.Run("a change", func(t *testing.T) {
		fs, d := testDriver(t)
		d.changes()
		d.stops()
		d.wantMade("in all", testMethodQuiet, testMethodPut, testMethodSwap, testMethodClose)
		d.wantStoredUsers("after Stop", 1)
		wantClosed(t, fs)
	})
	t.Run("in a pause", func(t *testing.T) {
		fs, d := testDriver(t)
		d.set(func(p *testPlan) { p.put = testRefuses })
		d.changes()
		d.at(5)
		d.wantTimers("after a failure", 5, 60, 30, 5, 30, 1)
		d.wantWarn("after a failure", testNotStoredLine, 1, 1, testErrStore)
		d.set(func(p *testPlan) { p.put = nil })
		d.stops()
		d.wantMade("in all", testMethodPut, testMethodQuiet, testMethodPut, testMethodSwap, testMethodClose)
		d.wantAgain("after the last point", 2, 1)
		d.wantStoredUsers("after Stop", 1)
		wantClosed(t, fs)
	})
}

// TestStopTriesAgain covers ADR 0068 §13 (O7): a last point that fails is tried again, with the pauses of a call that waits.
func TestStopTriesAgain(t *testing.T) {
	_, d := testDriver(t)
	d.set(func(p *testPlan) { p.put = testRefuses })
	d.changes()
	stopped := d.beginStop(context.Background())
	list, ends := []int{5, 60, 30}, []int{1, 3, 7, 12}
	for i, pause := range []int{1, 2, 4, 5} {
		list = append(list, 5, 30, pause)
		when := fmt.Sprintf("after failure %d of the last point", i+1)
		d.wantTimers(when, list...)
		d.wantWarn(when, testNotStoredLine, i+1, i+1, testErrStore)
		if i == 3 {
			d.set(func(p *testPlan) { p.put = nil })
		}
		d.at(ends[i])
	}
	d.wantAnswer("Stop", stopped)
	list = append(list, 5, 30)
	d.wantTimers("in all", list...)
	d.wantMade("in all", testMethodQuiet, testMethodPut, testMethodPut, testMethodPut, testMethodPut, testMethodPut, testMethodSwap, testMethodClose)
	d.wantAgain("after the last point", 5, 4)
	d.wantStoredUsers("after Stop", 1)
}

// TestStopInADoubt covers ADR 0068 §6 and §13: in a doubt, Stop calls Settle at once, and stores what is left.
func TestStopInADoubt(t *testing.T) {
	t.Run("the point is stored", func(t *testing.T) {
		_, d := testDriver(t)
		h := d.reaches(testInPause)
		h.open()
		d.stops()
		d.wantAnswer("the call whose point was in doubt", h.done)
		d.wantMade("in all", testMethodPut, testMethodSwap, testMethodQuiet, testMethodSettle, testMethodClose)
		d.wantTimers("in all", 5, 60, 30, 120, 5, 30, 1)
		d.wantAgain("after the doubt", 1, 1)
		d.wantStoredUsers("after Stop", 1)
	})
	t.Run("the point is not stored", func(t *testing.T) {
		_, d := testDriver(t)
		h := d.reaches(testInPause)
		d.set(func(p *testPlan) { p.swap, p.settle = nil, nil })
		stopped := d.beginStop(context.Background())
		d.wantTimers("after the doubt", 5, 60, 30, 120, 5, 30, 1, 2)
		d.wantWentBack("after the doubt")
		d.wantMade("after the doubt", testMethodPut, testMethodSwap, testMethodQuiet, testMethodSettle)
		d.at(2)
		d.wantAnswer("Stop", stopped)
		d.wantAnswer("the call whose point was in doubt", h.done)
		d.wantMade("in all", testMethodPut, testMethodSwap, testMethodQuiet, testMethodSettle, testMethodPut, testMethodSwap, testMethodClose)
		d.wantTimers("in all", 5, 60, 30, 120, 5, 30, 1, 2, 5, 30)
		d.wantAgain("after the last point", 2, 2)
		d.wantStoredUsers("after Stop", 1)
	})
}

// TestStopGivesUp covers ADR 0068 §13: Stop ends with its ctx, and names the last failure, or the error of ctx.
func TestStopGivesUp(t *testing.T) {
	t.Run("Put fails", func(t *testing.T) {
		fs, d := testDriver(t)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		d.set(func(p *testPlan) { p.put = testRefuses })
		d.changes()
		stopped := d.beginStop(ctx)
		d.wantTimers("after a failure of the last point", 5, 60, 30, 5, 30, 1)
		d.wantWarn("after a failure of the last point", testNotStoredLine, 1, 1, testErrStore)
		cancel()
		d.wantLost("after a Put that fails", testGet(t, "Stop returns", stopped), 1, 0, testErrStore)
		d.wantMade("in all", testMethodQuiet, testMethodPut, testMethodClose)
		fs.wantNoLine("after Stop")
	})
	t.Run("Put hangs", func(t *testing.T) {
		fs, d := testDriver(t)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		gate := testNewGate(t, false)
		d.set(func(p *testPlan) {
			p.put = func(ctx context.Context) (Report, error) { return Report{}, gate.wait(ctx) }
		})
		d.changes()
		stopped := d.beginStop(ctx)
		testUntil(t, "Put runs", func() bool { return gate.entered.Load() == 1 })
		cancel()
		d.wantLost("after a Put that hangs", testGet(t, "Stop returns", stopped), 1, 0, context.Canceled)
		if n := gate.cut.Load(); n != 1 {
			t.Errorf("the ctx of %d calls of Put has ended with that of Stop, want 1 (ADR 0068 §13)", n)
		}
		d.wantMade("in all", testMethodQuiet, testMethodPut, testMethodClose)
		fs.wantNoLine("after a Put that Stop has cut off")
	})
	t.Run("a doubt does not end", func(t *testing.T) {
		fs, d := testDriver(t)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		d.set(func(p *testPlan) { p.swap, p.settle = testDoubt, testSettleDoubt })
		d.changes()
		stopped := d.beginStop(ctx)
		d.wantTimers("after the doubt", 5, 60, 30, 5, 30, 1)
		d.wantWarn("after the doubt", testInDoubtLine, 1, 1, volume.ErrInDoubt)
		d.at(1)
		d.wantTimers("after a Settle", 5, 60, 30, 5, 30, 1, 2)
		cancel()
		d.wantLost("after a doubt", testGet(t, "Stop returns", stopped), 0, 1, volume.ErrInDoubt)
		d.wantMade("in all", testMethodQuiet, testMethodPut, testMethodSwap, testMethodSettle, testMethodClose)
		fs.wantNoLine("after Stop")
	})
	t.Run("ctx has ended before", func(t *testing.T) {
		fs, d := testDriver(t)
		d.changes()
		d.wantLost("with a ctx that has ended", d.stop(testEndedContext()), 1, 0, context.Canceled)
		d.wantMade("in all", testMethodQuiet, testMethodClose)
		fs.wantNoLine("after Stop")
	})
}

// testStops is a whole Stop whose ctx does not end.
func testStops(d *testDriven) error {
	d.t.Helper()
	return d.stop(context.Background())
}

// TestWhatStopCounts covers ADR 0068 §13, What counts in U: the sealed set, if the points stopped in Swapping or in Doubt. All else
// is lost.
func TestWhatStopCounts(t *testing.T) {
	// endsAt ends the mount while a point is held.
	endsAt := func(moment string) func(d *testDriven) {
		return func(d *testDriven) {
			d.t.Helper()
			h := d.reaches(moment)
			d.changes()
			d.ended(testErrFault)
			d.wantEnded("after an end "+moment, mountHalted, testErrFault)
			h.open()
		}
	}
	// gives ends the mount by the error of a method.
	gives := func(cause error, edit func(p *testPlan, f func(context.Context) (Report, error))) func(d *testDriven) {
		return func(d *testDriven) {
			d.t.Helper()
			d.set(func(p *testPlan) { edit(p, func(context.Context) (Report, error) { return Report{}, cause }) })
			err := testGet(d.t, "the call of the point returns", d.begin(context.Background(), testAddUser(testAt(0, 2))))
			testWantError(d.t, "the call of the point", err, vfs.ErrIO, nil)
			d.wantEnded("after a fault", mountHalted, cause)
		}
	}
	for _, tc := range []struct {
		name      string
		before    func(d *testDriven) // what comes before Stop
		stop      func(d *testDriven) error
		isUnknown bool // the sealed set counts as not known to be stored
	}{
		{"a fault of build", func(d *testDriven) {
			d.fs.blocks.lie(seal.KindIndirect)
			err := testGet(d.t, "the call of the point returns", d.begin(context.Background(), testWrite(testAt(0, 3), 0, testSlot)))
			testWantError(d.t, "the call of the point", err, vfs.ErrIO, nil)
			d.untilLine("after a fault of build")
			d.fs.wantMountLine("after a fault of build", "Halted", nil)
		}, testStops, false},
		{"Ended inside build", endsAt(testInBuild), testStops, false},
		{"Put gives block.ErrInvalid", gives(block.ErrInvalid, func(p *testPlan, f func(context.Context) (Report, error)) { p.put = f }), testStops, false},
		{"Ended in a Put", endsAt(testInPut), testStops, false},
		{"Ended in a deaf Swap", endsAt(testInDeafSwap), testStops, true},
		{"Swap gives volume.ErrNoEpoch", gives(volume.ErrNoEpoch, func(p *testPlan, f func(context.Context) (Report, error)) { p.swap = f }), testStops, true},
		{"Ended in the pause of a doubt", endsAt(testInPause), testStops, true},
		{"the ctx of Stop ends in a doubt", func(d *testDriven) {
			d.reaches(testInPause)
			d.changes()
		}, func(d *testDriven) error {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			d.set(func(p *testPlan) {
				p.settle = func(context.Context) error {
					cancel()
					return volume.ErrInDoubt
				}
			})
			return d.stop(ctx)
		}, true},
		{"Put fails until the ctx of Stop ends", func(d *testDriven) {
			d.set(func(p *testPlan) { p.put = testRefuses })
			d.changes()
		}, func(d *testDriven) error {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			stopped := d.beginStop(ctx)
			d.wantTimers("after a failure of the last point", 5, 60, 30, 5, 30, 1)
			d.wantWarn("after a failure of the last point", testNotStoredLine, 1, 1, testErrStore)
			cancel()
			return testGet(d.t, "Stop returns", stopped)
		}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fs, d := testDriver(t)
			tc.before(d)
			counts := fs.counts()
			lost, unknown := counts[0]+counts[1], 0
			if tc.isUnknown {
				lost, unknown = counts[0], counts[1]
				if unknown == 0 {
					t.Fatal("the sealed set has no change, and the test needs one")
				}
			}
			if lost+unknown == 0 {
				t.Fatal("no set has a change, and the test needs one")
			}
			d.wantLost("after "+tc.name, tc.stop(d), lost, unknown, nil)
			if after := fs.counts(); after[0]+after[1] != counts[0]+counts[1] {
				t.Errorf("the sets have %v changes after Stop, want all of %v (ADR 0068 §13)", after, counts)
			}
			fs.wantNoLine("after Stop")
		})
	}
}

// TestStopWaitsForTheRunningCall covers ADR 0068 §13, step 4 of Stop: no call of the Store runs beside Close, also if a call does
// not hear the end of its ctx.
func TestStopWaitsForTheRunningCall(t *testing.T) {
	for _, moment := range []string{testInDeafSwap, testInDeafSettle, testInDeafPut} {
		for _, isEnded := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s, the mount has ended: %v", moment, isEnded), func(t *testing.T) {
				fs, d := testDriver(t)
				h := d.reaches(moment)
				try := d.lastCtx()
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				if isEnded {
					d.ended(volume.ErrDiverged)
					d.wantEnded("after a divergence", mountDiverged, volume.ErrDiverged)
				}
				stopped := d.beginStop(ctx)
				d.untilMade(testMethodQuiet)
				if !isEnded {
					cancel()
				}
				testUntil(t, "the ctx of the running call has ended (ADR 0068 §13)", func() bool { return try.Err() != nil })
				time.Sleep(testPause)
				d.wantMade("while a call runs", append(testMadeAt(moment), testMethodQuiet)...)
				if len(stopped) > 0 {
					t.Fatalf("Stop = %v while a call runs, want it to wait (ADR 0068 §13)", <-stopped)
				}
				h.open()
				err := testGet(t, "Stop returns", stopped)
				testGet(t, "the call of the point returns", h.done)
				d.wantMade("in all", append(testMadeAt(moment), testMethodQuiet, testMethodClose)...)
				switch {
				case isEnded && moment == testInDeafPut:
					d.wantLost("after the end of the mount", err, 1, 0, volume.ErrDiverged)
				case isEnded:
					d.wantLost("after the end of the mount", err, 0, 1, volume.ErrDiverged)
				case moment == testInDeafPut:
					d.wantLost("after the end of its ctx", err, 1, 0, context.Canceled)
				default:
					// The running call stored the point, and what follows a try still comes.
					if err != nil {
						t.Errorf("Stop = %v after a point that was stored at last, want nil (ADR 0068 §13)", err)
					}
					if moment == testInDeafSettle {
						d.wantAgain("after the doubt", 1, 1)
					}
				}
				fs.wantNoLine("after Stop")
			})
		}
	}
}

// TestStopOfAnEndedMount covers ADR 0068 §10 and §13: Stop makes no last point, and gives an error if a set has a change. The error
// of Close is there in any case.
func TestStopOfAnEndedMount(t *testing.T) {
	for _, isChanged := range []bool{true, false} {
		for _, isCloseGood := range []bool{true, false} {
			t.Run(fmt.Sprintf("a change: %v, Close gives nil: %v", isChanged, isCloseGood), func(t *testing.T) {
				_, d := testDriver(t)
				if isChanged {
					d.changes()
				}
				if !isCloseGood {
					d.set(func(p *testPlan) { p.closes = func(context.Context) error { return testErrAway } })
				}
				d.ended(volume.ErrDiverged)
				d.wantEnded("after a divergence", mountDiverged, volume.ErrDiverged)
				err := d.stop(context.Background())
				if isChanged {
					d.wantLost("of an ended mount", err, 1, 0, volume.ErrDiverged)
				} else if errors.Is(err, volume.ErrDiverged) || isCloseGood && err != nil {
					t.Errorf("Stop = %v of an ended mount without a change, want only the error of Close (ADR 0068 §13)", err)
				}
				if errors.Is(err, testErrAway) == isCloseGood {
					t.Errorf("Stop = %v, and Close gave nil: %v. Want the error of Close if it gave one (ADR 0068 §13)", err, isCloseGood)
				}
				d.wantMade("in all", testMethodQuiet, testMethodClose)
			})
		}
	}
}

// TestStopTwice covers ADR 0068 §13: a second Stop waits for the first one and returns the same.
func TestStopTwice(t *testing.T) {
	_, d := testDriver(t)
	d.changes()
	d.ended(testErrFault)
	d.wantEnded("after a fault", mountHalted, testErrFault)
	gate := testNewGate(t, true)
	d.set(func(p *testPlan) { p.closes = gate.wait })
	first := d.beginStop(context.Background())
	testUntil(t, "Close runs", func() bool { return gate.entered.Load() == 1 })
	second := d.beginStop(testEndedContext())
	time.Sleep(testPause)
	if len(first) > 0 || len(second) > 0 {
		t.Fatalf("%d and %d calls of Stop have returned while Close runs, want none (ADR 0068 §13)", len(first), len(second))
	}
	gate.open()
	err := testGet(t, "the first Stop returns", first)
	d.wantLost("the first time", err, 1, 0, testErrFault)
	if again := testGet(t, "the second Stop returns", second); again != err {
		t.Errorf("a Stop beside the first one = %v, want the same error %v (ADR 0068 §13)", again, err)
	}
	if again := d.stop(context.Background()); again != err {
		t.Errorf("a later Stop = %v, want the same error %v (ADR 0068 §13)", again, err)
	}
	d.wantMade("in all", testMethodQuiet, testMethodClose)
}

// TestEndDuringClose covers ADR 0068 §10: an end that comes while Close runs finds a closed mount and does nothing.
func TestEndDuringClose(t *testing.T) {
	fs, d := testDriver(t)
	gate := testNewGate(t, true)
	d.set(func(p *testPlan) { p.closes = gate.wait })
	stopped := d.beginStop(context.Background())
	testUntil(t, "Close runs", func() bool { return gate.entered.Load() == 1 })
	fs.wantMachines("while Close runs", mountClosed, phaseStopped, healthAnswering)
	d.ended(volume.ErrDiverged)
	fs.wantMachines("after an end while Close runs", mountClosed, phaseStopped, healthAnswering)
	gate.open()
	d.wantAnswer("Stop", stopped)
	fs.wantNoLine("after an end while Close runs")
}

// TestEndDuringThePauseOfAStop covers ADR 0068 §13, The end of a mount: the hint of endMount wakes a Stop that waits in a pause. The
// clock never moves, and the ctx of Stop does not end, so nothing else can.
func TestEndDuringThePauseOfAStop(t *testing.T) {
	diverged := fmt.Errorf("another writer, says the Store: %w", volume.ErrDiverged)
	for _, tc := range []struct {
		name          string
		edit          func(p *testPlan)
		line          string // of the only try
		cause         error  // in that line
		end           error
		mode          mountMode
		lost, unknown int
		calls         []string
	}{
		{"Put fails", func(p *testPlan) { p.put = testRefuses }, testNotStoredLine, testErrStore, diverged, mountDiverged, 1, 0,
			[]string{testMethodQuiet, testMethodPut, testMethodClose}},
		{"Swap ends in doubt", func(p *testPlan) { p.swap = testDoubt }, testInDoubtLine, volume.ErrInDoubt, testErrFault, mountHalted, 0, 1,
			[]string{testMethodQuiet, testMethodPut, testMethodSwap, testMethodClose}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fs, d := testDriver(t)
			d.set(tc.edit)
			d.changes()
			stopped := d.beginStop(context.Background())
			d.wantTimers("in the pause of Stop", 5, 60, 30, 5, 30, 1)
			d.wantWarn("after the only try", tc.line, 1, 1, tc.cause)
			d.ended(tc.end)
			d.wantLost("after an end in its pause", testGet(t, "Stop returns", stopped), tc.lost, tc.unknown, tc.end)
			d.untilLine("after an end in the pause of Stop")
			name := "Halted"
			if tc.mode == mountDiverged {
				name = "Diverged"
			}
			fs.wantMountLine("after an end in the pause of Stop", name, tc.end)
			fs.wantMachines("after Stop", mountClosed, phaseStopped, healthFailing)
			d.wantMade("in all", tc.calls...)
			fs.wantNoLine("after Stop")
		})
	}
}
