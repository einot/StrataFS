package point

// Tests of what is done under Points.mu, part P6c of ADR 0068, stage 3: the end of a mount, the events, Space and shut. No
// driver runs here, so a test fires each event itself.
//
// Spec: ADR 0068 §9 (a mount that lost its bucket), §10 (State and policy), §13 (What the contract of part P6c settles) and
// §15 (Listener). Every test also ends with the checks of testFS.finish. wait_test.go has the waits of the calls.
//
//   - testHint is what the last wake saw.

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

	"strata/internal/vfs"
	"strata/internal/volume"
)

const (
	// testMountLine is logged when a mount ends (ADR 0068 §13).
	testMountLine = "the mount stores nothing more; it refuses changes, and reads go on"

	// The causes of a refused call (ADR 0068 §13).
	testReadOnlyText = "the mount is read-only"
	testEndedText    = "the mount stores nothing more"
	testClosedText   = "the mount is closed"
)

// testErrFault is a fault of strata, which is no divergence.
var testErrFault = errors.New("a fault that the test made")

// testHint is what the last wake saw. Each value comes from a method that takes Points.mu, so a wake in that hold stops.
type testHint struct {
	mode     atomic.Uint32
	waits    atomic.Int64
	isWanted atomic.Bool
}

// noteHints notes each wake. It comes before open.
func (fs *testFS) noteHints() *testHint {
	h := &testHint{}
	fs.onWake = func() {
		h.waits.Store(int64(fs.p.callsWait()))
		h.isWanted.Store(fs.p.isWanted())
		h.mode.Store(uint32(fs.p.mode.State()))
	}
	return h
}

// endsMount is a whole endMount.
func (fs *testFS) endsMount(err error) {
	fs.t.Helper()
	fs.inTime("endMount", func() { fs.p.endMount(err) })
}

// phaseNow is the phase of the points.
func (fs *testFS) phaseNow() pointPhase {
	fs.p.mu.Lock()
	defer fs.p.mu.Unlock()
	return fs.p.phase.State()
}

// wantMachines checks the three machines, and Mutable.
func (fs *testFS) wantMachines(when string, mode mountMode, phase pointPhase, health storeHealth) {
	fs.t.Helper()
	if m, h, p := fs.p.mode.State(), fs.p.health.State(), fs.phaseNow(); m != mode || p != phase || h != health {
		fs.t.Errorf("the mount is %v, %v and %v %s, want %v, %v and %v (ADR 0068 §10)", m, p, h, when, mode, phase, health)
	}
	if got, want := fs.p.Mutable(), mode == mountWritable; got != want {
		fs.t.Errorf("Mutable = %v %s, want %v, since the mode is %v (ADR 0068 §13)", got, when, want, mode)
	}
}

// wantMountLine takes the log, which must have the one line of the end of the mount, with this mode and the text of err.
func (fs *testFS) wantMountLine(when, mode string, err error) {
	fs.t.Helper()
	line := fs.wantLine(when, slog.LevelError, testMountLine, "mode", "err")
	if line.attrs["mode"] != mode || err != nil && !strings.Contains(line.attrs["err"], err.Error()) {
		fs.t.Errorf("the line %s has the mode %q and the err %q, want %q and %q (ADR 0068 §13)", when, line.attrs["mode"], line.attrs["err"], mode, err)
	}
}

// testWantRefused checks the status of an error and the text of its cause.
func testWantRefused(t testing.TB, what string, err error, want vfs.Status, text string) {
	t.Helper()
	testWantError(t, what, err, want, nil)
	if !strings.Contains(err.Error(), text) {
		t.Errorf("%s = %q, want an error with the text %q (ADR 0068 §13)", what, err, text)
	}
}

// TestStartOfTheMachines covers ADR 0068 §13, newPoints: the first state of each machine, and what a read-only mount does.
func TestStartOfTheMachines(t *testing.T) {
	t.Run("writable", func(t *testing.T) {
		fs := testNew(t, testMiB)
		fs.wantMachines("at the start", mountWritable, phaseIdle, healthAnswering)
		if n := fs.p.callsWait(); n != 0 || fs.p.isWanted() {
			t.Errorf("callsWait = %d and isWanted = %v at the start, want 0 and false (ADR 0068 §13)", n, fs.p.isWanted())
		}
	})
	t.Run("read-only", func(t *testing.T) {
		fs := testStocked(t, testMiB, testFiles(0, 2, 2)...)
		c := fs.config()
		c.ReadOnly = true
		p, err := newPoints(c, nil)
		fs.must(err)
		fs.p = p
		fs.wantMachines("at the start", mountReadOnly, phaseIdle, healthAnswering)

		// The room is gone, so a call that waited for it would not return.
		fs.takeRest()
		e := testGet(t, "Enter returns", fs.beginEnter(context.Background(), Call{Room: testMiB}))
		testWantRefused(t, "Enter on a read-only mount", e.err, vfs.ErrROFS, testReadOnlyText)
		if e.pass != nil {
			t.Error("Enter gives a Pass on a read-only mount (ADR 0068 §13)")
		}
		if err := testGet(t, "Flush returns", fs.beginFlush(context.Background())); err != nil {
			t.Errorf("Flush = %v on a read-only mount, want nil (ADR 0068 §13)", err)
		}

		fs.endsMount(volume.ErrDiverged)
		fs.inTime("fireHealth", func() { fs.p.fireHealth(healthPointFailed) })
		fs.wantMachines("after an end that a read-only mount does not have", mountReadOnly, phaseIdle, healthAnswering)
		fs.wantNoLine("after an end that a read-only mount does not have")
	})
}

// TestEndWakesEveryCall covers ADR 0068 §9, §10 and §13: a mount ends while a call waits in each way that there is before a
// change. Each gets its status at once and has changed nothing: vfs.ErrROFS, and vfs.ErrJukebox after shut. An end that is no shut
// gives one line, and the hint after the mode.
func TestEndWakesEveryCall(t *testing.T) {
	for _, end := range testEnds {
		t.Run(end.name, func(t *testing.T) { testEndWakes(t, end.end, end.text, end.mode) })
	}
}

// testEndWakes is TestEndWakesEveryCall for one of testEnds.
func testEndWakes(t *testing.T, end func(fs *testFS), text string, mode mountMode) {
	status := vfs.ErrROFS
	if mode == mountClosed {
		status = vfs.ErrJukebox
	}
	cold := testAt(1, 0)
	fs := testStocked(t, testMiB, append(testFiles(0, 2, 6), testFile{n: cold})...)
	hint := fs.noteHints()
	permits := make(chan struct{}, 1)
	fs.open(func(ctx context.Context, bulk bool) error {
		if !bulk {
			return nil
		}
		permits <- struct{}{}
		<-ctx.Done()
		return ctx.Err()
	})
	fs.do(Call{}, testChmod(testAt(0, 2)))
	before := fs.counts()

	h := fs.hold(fs.inodes[1], false)
	inFetch := testBegin(fs.enter(Call{Room: testFirst}), testChmod(cold))
	testGet(t, "a call fetches", h.begun)

	stop := testNewStop(t)
	holds, waits := fs.enter(Call{Room: 64 * testKiB}), fs.enter(Call{Room: 64 * testKiB})
	holds.LockMoves()
	waits.LockMoves()
	held := testBegin(holds, stop.stopping(testRead(testAt(0, 3), testErrOwn)))
	testGet(t, "a move looks", stop.in)
	step, notes := fs.noting(testChmod(testAt(0, 4)))
	forMoves := testBegin(waits, step)

	fs.takeRest()
	forRoom := fs.beginEnter(context.Background(), Call{Room: testMiB})
	fs.waiting(1)
	forPermit := fs.beginEnter(context.Background(), Call{Bulk: true})
	testGet(t, "a call asks for its permit", permits)
	fs.inTime("fireHealth", func() { fs.p.fireHealth(healthPointFailed) })
	inHold := fs.beginEnter(context.Background(), Call{Waits: true, Room: testMiB})
	testWaits(fs, "a call that the gate holds", 1, inHold)

	// The call that waits for room and the held one each give a hint. After these two, the next one is that of the end.
	testUntil(t, "two calls have given their hints", func() bool { return fs.wakes.Load() == 2 })
	time.Sleep(testPause)
	if n := notes.count(); n != 0 {
		t.Fatalf("the function of the second move ran %d times, and the test needs it to wait for the move lock", n)
	}

	end(fs)
	if n := fs.wakes.Load(); mode != mountClosed && (n != 3 || mountMode(hint.mode.Load()) != mode) {
		t.Errorf("wake has run %d times after endMount and saw the mode %v, want 3 and %v (ADR 0068 §13)", n, mountMode(hint.mode.Load()), mode)
	}
	for _, c := range []struct {
		name string
		done <-chan testEntry
	}{{"a permit", forPermit}, {"room", forRoom}, {"the gate", inHold}} {
		e := testGet(t, "the call that waits for "+c.name+" returns", c.done)
		testWantRefused(t, "the call that waits for "+c.name, e.err, status, text)
		if e.pass != nil {
			t.Errorf("the call that waits for %s gets a Pass and an error (ADR 0068 §13)", c.name)
		}
	}
	for _, c := range []struct {
		name string
		done <-chan testResult
	}{{"the move lock", forMoves}, {"a fetch", inFetch}} {
		r := testGet(t, "the call that waits for "+c.name+" returns", c.done)
		testWantRefused(t, "the call that waits for "+c.name, r.err, status, text)
	}
	if n := notes.count(); n != 0 {
		t.Errorf("the function of the call without the move lock ran %d times, want 0 (ADR 0068 §13)", n)
	}
	fs.wantCounts("after the end of the mount", before)
	fs.wantCallsWait("after the end of the mount", 0)
	fs.wantMachines("after the end of the mount", mode, phaseStopped, healthFailing)
	fs.wantNoLine("after the line of the end")
	stop.let()
	testGet(t, "the move that had the lock returns", held)
}

// TestFirstEndCounts covers ADR 0068 §10: the first end decides the mode and the line. A later end and later events do
// nothing.
func TestFirstEndCounts(t *testing.T) {
	diverged := fmt.Errorf("the first of the two: %w", volume.ErrDiverged)
	for _, tc := range []struct {
		name          string
		first, second error
		mode          mountMode
		modeName      string
	}{
		{"a divergence and a fault", diverged, testErrFault, mountDiverged, "Diverged"},
		{"a fault and a divergence", testErrFault, diverged, mountHalted, "Halted"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fs := testNew(t, testMiB)
			if !fs.p.firePhase(phaseSeal) {
				t.Fatal("firePhase(phaseSeal) = false in Idle, want true (ADR 0068 §10)")
			}
			fs.wantMachines("while a point runs", mountWritable, phaseBuilding, healthAnswering)
			fs.endsMount(tc.first)
			fs.wantMachines("after the first end", tc.mode, phaseStopped, healthAnswering)
			fs.wantMountLine("after the first end", tc.modeName, tc.first)

			fs.inTime("Ended", func() { (&listener{points: fs.p}).Ended(tc.second) })
			fs.endsMount(tc.second)
			for _, on := range testPhaseEvents {
				if fs.p.firePhase(on) {
					t.Errorf("firePhase(%v) = true after the end of the mount, want false (ADR 0068 §10)", on)
				}
			}
			for _, on := range testStateEvents {
				fs.p.fireHealth(on)
			}
			fs.wantMachines("after later ends and events", tc.mode, phaseStopped, healthAnswering)
			fs.wantNoLine("after later ends and events")
		})
	}
}

// TestRefusedEventHalts covers ADR 0068 §13: an event that a table refuses is a fault of strata, and ends the mount.
func TestRefusedEventHalts(t *testing.T) {
	for _, tc := range []struct {
		name string
		fire func(p *Points) bool
	}{
		{"of the phase", func(p *Points) bool { return p.firePhase(phaseEnd) }},
		{"of the health", func(p *Points) bool {
			p.fireHealth(healthDoubtCleared)
			return false
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fs := testStocked(t, testMiB)
			hint := fs.noteHints()
			fs.open(nil)
			isFired := false
			fs.inTime("a refused event", func() { isFired = tc.fire(fs.p) })
			if isFired {
				t.Error("firePhase(phaseEnd) = true in Idle, want false (ADR 0068 §13)")
			}
			fs.wantMachines("after a refused event", mountHalted, phaseStopped, healthAnswering)
			fs.wantMountLine("after a refused event", "Halted", nil)
			if n := fs.wakes.Load(); n != 1 || mountMode(hint.mode.Load()) != mountHalted {
				t.Errorf("wake has run %d times after a refused event and saw the mode %v, want 1 and Halted (ADR 0068 §13)", n, mountMode(hint.mode.Load()))
			}
		})
	}
}

// TestEventsInAdvance covers ADR 0068 §13, the field fire of pointRun: where advance fires, and what false does. After the end
// of ctx there is no Attempt.
func TestEventsInAdvance(t *testing.T) {
	n := testAt(0, 2)
	for _, tc := range []struct {
		name    string
		refused phaseEvent // 0 for none
		isCut   bool       // ctx ends in Put
		want    []string
		outcome outcome
	}{
		{"nothing is refused", 0, false, []string{"Upload", "Put", "Attempt", "Swap"}, outcomeStored},
		{"Upload is refused", phaseUpload, false, []string{"Upload"}, outcomeNotStored},
		{"Attempt is refused", phaseAttempt, false, []string{"Upload", "Put", "Attempt"}, outcomeNotStored},
		{"ctx ends in Put", 0, true, []string{"Upload", "Put"}, outcomeNotStored},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fs := testNew(t, testSlot, testFile{n: n, chunks: 3})
			s := testScripted(t, fs)
			fs.do(Call{}, testWrite(n, 0, testSlot))
			w := s.wants(fs.seal())
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()

			// Only the goroutine of advance writes order until it has returned.
			var order []string
			s.onPut = func(context.Context) (Report, error) {
				order = append(order, "Put")
				if tc.isCut {
					cancel()
				}
				return Report{}, nil
			}
			s.onSwap = func(context.Context) (Report, error) {
				order = append(order, "Swap")
				return Report{}, nil
			}
			r := &pointRun{set: w.set, fire: func(on phaseEvent) bool {
				order = append(order, on.String())
				return on != tc.refused
			}}
			got := fs.advance(ctx, r)
			if !slices.Equal(order, tc.want) {
				t.Errorf("advance does %v, want %v (ADR 0068 §13)", order, tc.want)
			}
			if tc.outcome != outcomeStored && got.err == nil {
				t.Error("advance gives nil for a point that is not stored, want an error (ADR 0068 §13)")
			}
			want := got.err
			if tc.outcome == outcomeStored {
				want = nil
			}
			s.wantTried("after advance", w, r, got, tc.outcome, want)
		})
	}
}

// TestSpace covers ADR 0068 §13 and §15: Points keeps the last number of Space. letGo sets that one, and between end and letGo
// no Space gives room.
func TestSpace(t *testing.T) {
	const small = 3 * testMiB
	n := testAt(0, 2)
	setup := func(t *testing.T) (*testFS, *listener, *pointRun) {
		fs := testNew(t, testSlot, testFile{n: n, chunks: 3})
		testScripted(t, fs)
		fs.do(Call{}, testWrite(n, 0, testSlot))
		return fs, &listener{points: fs.p}, &pointRun{set: fs.seal()}
	}
	space := func(fs *testFS, l *listener, n int64) {
		fs.t.Helper()
		fs.inTime("Space", func() { l.Space(n) })
	}
	t.Run("a small number stays after a point", func(t *testing.T) {
		fs, l, r := setup(t)
		space(fs, l, small)
		fs.enter(Call{Room: testMiB}).End()
		done := fs.asks("above a small Space", 4*testMiB)
		if got := fs.advance(context.Background(), r); got.outcome != outcomeStored || got.err != nil {
			t.Fatalf("advance = %v, %v, want stored and nil (ADR 0068 §13)", got.outcome, got.err)
		}
		fs.finishes(r, outcomeStored)
		time.Sleep(testPause)
		fs.stillAsks("after letGo, above a small Space", done)
		space(fs, l, math.MaxInt64)
		fs.entered(done).End()
	})
	t.Run("room comes only after letGo", func(t *testing.T) {
		fs, l, r := setup(t)
		fs.inTime("end", func() { fs.p.end(r, outcomeNotStored) })
		done := fs.asks("after end", testMiB)
		space(fs, l, math.MaxInt64)
		time.Sleep(testPause)
		fs.stillAsks("after a Space between end and letGo", done)
		fs.inTime("letGo", fs.p.letGo)
		fs.entered(done).End()
	})
	t.Run("a small number between end and letGo", func(t *testing.T) {
		fs, l, r := setup(t)
		fs.inTime("end", func() { fs.p.end(r, outcomeNotStored) })
		space(fs, l, small)
		fs.inTime("letGo", fs.p.letGo)
		fs.enter(Call{Room: testMiB}).End()
		done := fs.asks("above the Space that came before letGo", 4*testMiB)
		space(fs, l, math.MaxInt64)
		fs.entered(done).End()
	})
}

// TestShut covers ADR 0068 §10 and §13: shut closes the mode and stops the phase, from each mode, and logs nothing. Each change
// after it gets vfs.ErrJukebox, and an end after it does nothing.
func TestShut(t *testing.T) {
	for _, tc := range []struct {
		name string
		end  error // before shut
		mode string
	}{
		{"a writable mount", nil, ""},
		{"a diverged mount", volume.ErrDiverged, "Diverged"},
		{"a halted mount", testErrFault, "Halted"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fs := testNew(t, testMiB, testFiles(0, 2, 2)...)
			fs.do(Call{}, testChmod(testAt(0, 2)))
			before := fs.counts()
			pass := fs.enter(Call{Room: testMiB})
			if tc.end != nil {
				fs.endsMount(tc.end)
				fs.wantMountLine("before shut", tc.mode, tc.end)
			}
			fs.inTime("shut", fs.p.shut)
			fs.wantMachines("after shut", mountClosed, phaseStopped, healthAnswering)

			step, notes := fs.noting(testChmod(testAt(0, 3)))
			_, err := fs.step(pass, step)
			testWantRefused(t, "a Step after shut", err, vfs.ErrJukebox, testClosedText)
			if n := notes.count(); n != 0 {
				t.Errorf("the function ran %d times after shut, want 0 (ADR 0068 §13)", n)
			}
			e := testGet(t, "Enter returns", fs.beginEnter(context.Background(), Call{}))
			testWantRefused(t, "an Enter after shut", e.err, vfs.ErrJukebox, testClosedText)
			fs.wantCounts("after shut", before)

			fs.endsMount(volume.ErrDiverged)
			fs.wantMachines("after an end that comes after shut", mountClosed, phaseStopped, healthAnswering)
			fs.wantNoLine("after shut")
		})
	}
}
