package point

// Tests of the waits of a call, part P6c of ADR 0068, stage 3: the gate for changes in Enter and in Step, Wait and Flush. No
// driver runs here, so a test fires each event and gives each answer itself.
//
// Spec: ADR 0068 §9 (the clock of a call), §10 (the gate) and §13 (What the contract of part P6c settles). Every test also ends
// with the checks of testFS.finish. mount_test.go has the end of a mount, with the calls that wait before their change.

import (
	"context"
	"fmt"
	"runtime"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"strata/internal/change"
	"strata/internal/inode"
	"strata/internal/vfs"
	"strata/internal/volume"
)

// beginWait starts a Wait on its own goroutine.
func (fs *testFS) beginWait(ctx context.Context, ticket Ticket) <-chan error {
	done := make(chan error, 1)
	go func() { done <- fs.p.Wait(ctx, ticket) }()
	return done
}

// beginFlush starts a Flush on its own goroutine.
func (fs *testFS) beginFlush(ctx context.Context) <-chan error {
	done := make(chan error, 1)
	go func() { done <- fs.p.Flush(ctx) }()
	return done
}

// wantCallsWait checks how many calls wait for a point or are held.
func (fs *testFS) wantCallsWait(when string, want int) {
	fs.t.Helper()
	if got := fs.p.callsWait(); got != want {
		fs.t.Errorf("callsWait = %d %s, want %d (ADR 0068 §13)", got, when, want)
	}
}

// testWaits waits until n calls wait for a point or are held. This call must be one of them.
func testWaits[T any](fs *testFS, what string, n int, done <-chan T) {
	fs.t.Helper()
	testUntil(fs.t, fmt.Sprintf("callsWait is %d, with %s", n, what), func() bool { return fs.p.callsWait() == n || len(done) > 0 })
	testStillWaits(fs, what, n, done)
}

// testStillWaits checks that n calls wait, and that this one has not returned.
func testStillWaits[T any](fs *testFS, what string, n int, done <-chan T) {
	fs.t.Helper()
	select {
	case got := <-done:
		fs.t.Fatalf("%s has returned %+v, want it to wait (ADR 0068 §13)", what, got)
	default:
	}
	if got := fs.p.callsWait(); got != n {
		fs.t.Fatalf("callsWait = %d with %s, want %d (ADR 0068 §13)", got, what, n)
	}
}

// fires fires an event of the health.
func (fs *testFS) fires(on healthEvent) {
	fs.t.Helper()
	fs.inTime("fireHealth", func() { fs.p.fireHealth(on) })
}

// anotherMove is a whole move of a call that does not wait for a point. It ends only if the move lock is free.
func (fs *testFS) anotherMove(when string, step func(*change.Step) error) {
	fs.t.Helper()
	other := fs.enter(Call{Room: 64 * testKiB})
	other.LockMoves()
	fs.ends("another move "+when, testBegin(other, step))
	other.End()
}

// TestModeComesBeforeTheClock covers ADR 0068 §13: a call asks the mode first and then the clock.
func TestModeComesBeforeTheClock(t *testing.T) {
	fs := testNew(t, testMiB, testFiles(0, 2, 2)...)
	fs.do(Call{}, testChmod(testAt(0, 2)))
	before := fs.counts()
	pass := fs.enter(Call{Room: testMiB})
	fs.clock.set(30 * time.Second)
	fs.endsMount(volume.ErrDiverged)
	step, notes := fs.noting(testChmod(testAt(0, 3)))
	_, err := fs.step(pass, step)
	testWantRefused(t, "a Step after the end of the clock and of the mount", err, vfs.ErrROFS, testEndedText)
	if n := notes.count(); n != 0 {
		t.Errorf("the function ran %d times after the end of the mount, want 0 (ADR 0068 §13)", n)
	}
	fs.wantCounts("after the end of the mount", before)
	fs.wantMountLine("after the end of the mount", "Diverged", volume.ErrDiverged)
}

// TestHeldBeforeTheLook covers ADR 0068 §13: Step asks the gate before the move lock and the Look. A held call keeps its room,
// and does not have the move lock.
func TestHeldBeforeTheLook(t *testing.T) {
	const room = 64 * testKiB
	fs := testNew(t, testMiB, testFiles(0, 2, 3)...)
	fs.do(Call{}, testChmod(testAt(0, 2)))
	pass := fs.enter(Call{Waits: true, Room: room})
	pass.LockMoves()
	fs.fires(healthPointFailed)
	step, notes := fs.noting(testChmod(testAt(0, 3)))
	done := testBegin(pass, step)
	testWaits(fs, "a Step while the store is Failing", 1, done)
	fs.wantRooms("while the call is held", room)
	fs.anotherMove("beside a call that is held", testChmod(testAt(0, 4)))
	fs.wantRooms("while the call is still held", room)
	if n := notes.count(); n != 0 {
		t.Errorf("the function of the held call ran %d times, want 0 (ADR 0068 §13)", n)
	}
	testStillWaits(fs, "a Step while the store is still Failing", 1, done)

	before := fs.counts()
	fs.fires(healthPointStored)
	fs.ends("the call that was held", done)
	if fs.counts() == before {
		t.Error("Step = nil for the call that was held, and nothing has changed (ADR 0068 §13)")
	}
	fs.wantCallsWait("after the hold", 0)
}

// testAddUser is a SETATTR that adds 1 to the UID, so that each change can be counted.
func testAddUser(n inode.Number) func(*change.Step) error {
	return func(s *change.Step) error {
		o, ok, err := s.Object(n)
		if err != nil {
			return err
		}
		if !ok {
			return testErrGone
		}
		r := o.Record
		r.UID++
		r.Change = s.Counter()
		return s.SetRecord(n, r)
	}
}

// TestHeldBetweenLookAndApply covers ADR 0068 §10 and §13: the store becomes Failing after a good Look. Apply asks the gate in
// its hold, so nothing changes, and the call is held without the move lock and with its room.
func TestHeldBetweenLookAndApply(t *testing.T) {
	n := testAt(0, 2)
	for _, room := range []int64{0, 64 * testKiB} {
		t.Run(fmt.Sprintf("a room of %d", room), func(t *testing.T) {
			fs := testNew(t, testMiB, testFiles(0, 2, 2)...)
			fs.do(Call{}, testAddUser(n))
			user := func() uint64 { return uint64(fs.p.Sets().ViewObject(n).Record.UID) }
			first := user()
			pass := fs.enter(Call{Waits: true, Room: room})
			pass.LockMoves()
			var notes *testNotes
			step, notes := fs.noting(func(s *change.Step) error {
				if notes.count() == 1 {
					fs.p.fireHealth(healthPointFailed)
				}
				return testAddUser(n)(s)
			})
			done := testBegin(pass, step)
			testWaits(fs, "a Step whose store fails after its look", 1, done)
			if runs, got := notes.count(), user(); runs != 1 || got != first {
				t.Errorf("the function ran %d times, and the UID went from %d to %d, want 1 run and no change (ADR 0068 §13)", runs, first, got)
			}
			fs.wantRooms("while the call is held", room)
			fs.anotherMove("beside a call that is held after its look", testChmod(testAt(0, 3)))
			testStillWaits(fs, "a Step while the store is still Failing", 1, done)
			fs.wantRooms("while the call is still held", room)

			fs.fires(healthPointStored)
			fs.ends("the call that was held", done)
			if got := user(); got != first+1 {
				t.Errorf("the UID went from %d to %d, want exactly one change (ADR 0068 §13)", first, got)
			}
			fs.wantCallsWait("after the hold", 0)
		})
	}
}

// TestHoldInEnter covers ADR 0068 §9 and §13: Enter asks the gate before the room, so a held call takes none, also if there is
// some. It gives the hint when it has counted itself. The hold ends with the clock, or when the store answers.
func TestHoldInEnter(t *testing.T) {
	fs := testStocked(t, testMiB)
	hint := fs.noteHints()
	fs.open(nil)
	fs.fires(healthPointFailed)
	hints := fs.wakes.Load()
	done := fs.beginEnter(context.Background(), Call{Waits: true, Room: testMiB})
	testWaits(fs, "an Enter while the store is Failing", 1, done)
	testUntil(t, "the held call gives its hint", func() bool { return fs.wakes.Load() > hints })
	if n := hint.waits.Load(); n != 1 {
		t.Errorf("the hint of a held call finds callsWait = %d, want 1, since a call counts itself first (ADR 0068 §13)", n)
	}
	fs.wantRooms("while Enter is held", 0)
	if n := fs.p.budget.Waiting(); n != 0 {
		t.Errorf("%d calls wait for room while Enter is held, want 0 (ADR 0068 §13)", n)
	}
	if asked := fs.clock.timersAsked(); !slices.Equal(asked, []time.Duration{30 * time.Second}) {
		t.Errorf("a held Enter asks for the timers %v, want that of 30 s alone (ADR 0068 §13)", asked)
	}
	fs.clock.set(30*time.Second - 1)
	time.Sleep(testPause)
	testStillWaits(fs, "an Enter that is held for just under 30 s", 1, done)
	fs.clock.set(30 * time.Second)
	e := testGet(t, "the held Enter returns", done)
	testWantError(t, "an Enter that was held for 30 s", e.err, vfs.ErrJukebox, context.DeadlineExceeded)
	if e.pass != nil {
		t.Error("Enter gives a Pass and an error after a hold of 30 s (ADR 0068 §13)")
	}
	fs.wantCallsWait("after a hold of 30 s", 0)
	fs.wantRooms("after a hold of 30 s", 0)

	done = fs.beginEnter(context.Background(), Call{Waits: true, Room: testMiB})
	testWaits(fs, "a second Enter while the store is Failing", 1, done)
	fs.fires(healthPointStored)
	pass := fs.entered(done)
	fs.wantRooms("after a hold that ended well", testMiB)
	fs.wantCallsWait("after a hold that ended well", 0)
	pass.End()
}

// TestCallsThatDoNotWaitGoOn covers ADR 0068 §10: a store that is Failing does not hold a call that will not wait for a point.
func TestCallsThatDoNotWaitGoOn(t *testing.T) {
	fs := testNew(t, testMiB, testFiles(0, 2, 2)...)
	fs.fires(healthPointFailed)
	for i, room := range []int64{0, testMiB} {
		before := fs.counts()
		fs.do(Call{Room: room}, testChmod(testAt(0, 2+uint64(i))))
		if fs.counts() == before {
			t.Errorf("a call with a room of %d gets nil and has changed nothing (ADR 0068 §10)", room)
		}
	}
	fs.wantCallsWait("after calls that are not held", 0)
}

// TestWaitForASet covers ADR 0068 §13: a set is durable when a set with its number or a higher one was stored. A call that begins
// to wait gives the hint when it has counted itself.
func TestWaitForASet(t *testing.T) {
	const set = 5
	t.Run("its own number", func(t *testing.T) {
		fs := testStocked(t, testMiB)
		hint := fs.noteHints()
		fs.open(nil)
		done := fs.beginWait(context.Background(), Ticket{set: set, start: testStart})
		testWaits(fs, "a Wait", 1, done)
		testUntil(t, "Wait gives its hint", func() bool { return fs.wakes.Load() > 0 })
		if n := hint.waits.Load(); n != 1 || !hint.isWanted.Load() {
			t.Errorf("the hint of Wait finds callsWait = %d and isWanted = %v, want 1 and true (ADR 0068 §13)", n, hint.isWanted.Load())
		}
		fs.p.answer(set - 1)
		time.Sleep(testPause)
		testStillWaits(fs, "a Wait after the answer for the set before", 1, done)
		if !fs.p.isWanted() {
			t.Error("isWanted = false while a call waits for a set, want true (ADR 0068 §13)")
		}
		fs.p.answer(set)
		if err := testGet(t, "Wait returns", done); err != nil {
			t.Errorf("Wait = %v after the answer for its set, want nil (ADR 0068 §13)", err)
		}
		fs.wantCallsWait("after the answer", 0)
		if fs.p.isWanted() {
			t.Error("isWanted = true after the answer for the highest set, want false (ADR 0068 §13)")
		}
	})
	t.Run("only a higher number", func(t *testing.T) {
		fs := testNew(t, testMiB)
		done := fs.beginWait(context.Background(), Ticket{set: set, start: testStart})
		testWaits(fs, "a Wait", 1, done)
		fs.p.answer(set + 1)
		if err := testGet(t, "Wait returns", done); err != nil {
			t.Errorf("Wait = %v after the answer for the next set, want nil (ADR 0068 §13)", err)
		}
		fs.wantCallsWait("after the answer", 0)
	})
	t.Run("a lower number after its own", func(t *testing.T) {
		fs := testNew(t, testMiB)
		ticket := Ticket{set: set + 1, start: testStart}
		done := fs.beginWait(context.Background(), ticket)
		testWaits(fs, "a Wait", 1, done)
		fs.p.answer(set + 1)
		if err := testGet(t, "Wait returns", done); err != nil {
			t.Errorf("Wait = %v after the answer for its set, want nil (ADR 0068 §13)", err)
		}
		fs.p.answer(set)
		if fs.p.isWanted() {
			t.Error("isWanted = true after an answer for a lower set, want still false, since the highest set is durable (ADR 0068 §13)")
		}
		if err := testGet(t, "a second Wait returns", fs.beginWait(context.Background(), ticket)); err != nil {
			t.Errorf("Wait = %v after an answer for a lower set, want still nil (ADR 0068 §13)", err)
		}
		if fs.p.isWanted() {
			t.Error("isWanted = true after a Wait for a set that is durable, want false (ADR 0068 §13)")
		}
		fs.wantCallsWait("after both answers", 0)
	})
	t.Run("the zero Ticket", func(t *testing.T) {
		fs := testNew(t, testMiB)
		if err := testGet(t, "Wait returns", fs.beginWait(context.Background(), Ticket{})); err != nil {
			t.Errorf("Wait of the zero Ticket = %v, want nil (ADR 0068 §13)", err)
		}
		if asked := fs.clock.timersAsked(); len(asked) != 0 {
			t.Errorf("Wait of the zero Ticket asks for the timers %v, want none (ADR 0068 §13)", asked)
		}
	})
}

// testWaiting is a call that waits for a point.
type testWaiting struct {
	name         string
	isRepeatable bool // a COMMIT or a stable WRITE, which the client can send again
	done         <-chan error
}

// threeWait makes a change at 0 s. At 10 s, a Wait of a call that is repeatable, a Wait of another one and a Flush begin.
func (fs *testFS) threeWait(ctx context.Context) []testWaiting {
	fs.t.Helper()
	n := testAt(0, 2)
	again, other := fs.do(Call{Repeatable: true}, testChmod(n)), fs.do(Call{}, testChmod(n))
	if again.set != 1 || other.set != 1 {
		fs.t.Fatalf("the two changes are in the sets %d and %d, and the test needs both in set 1", again.set, other.set)
	}
	fs.clock.set(10 * time.Second)
	before := len(fs.clock.timersAsked())
	calls := []testWaiting{{"the Wait of a repeatable call", true, fs.beginWait(ctx, again)}}
	testWaits(fs, calls[0].name, 1, calls[0].done)
	calls = append(calls, testWaiting{"the Wait of another call", false, fs.beginWait(ctx, other)})
	testWaits(fs, calls[1].name, 2, calls[1].done)
	calls = append(calls, testWaiting{"Flush", true, fs.beginFlush(ctx)})
	testWaits(fs, calls[2].name, 3, calls[2].done)
	if asked, want := fs.clock.timersAsked()[before:], []time.Duration{110 * time.Second, 110 * time.Second, 2 * time.Minute}; !slices.Equal(asked, want) {
		fs.t.Errorf("two Waits at 10 s of their clocks and a Flush ask for the timers %v, want %v (ADR 0068 §13)", asked, want)
	}
	return calls
}

// testEnds are the ways in which a mount ends.
var testEnds = []struct {
	name string
	end  func(fs *testFS)
	text string
	mode mountMode
}{
	{"a divergence", func(fs *testFS) {
		fs.endsMount(volume.ErrDiverged)
		fs.wantMountLine("after a divergence", "Diverged", volume.ErrDiverged)
	}, testEndedText, mountDiverged},
	{"a fault", func(fs *testFS) {
		fs.endsMount(testErrFault)
		fs.wantMountLine("after a fault", "Halted", testErrFault)
	}, testEndedText, mountHalted},
	{"a clean stop", func(fs *testFS) { fs.inTime("shut", fs.p.shut) }, testClosedText, mountClosed},
}

// testStatusAfter is the status of a call that waits when the mount ends with this text (ADR 0068 §13).
func testStatusAfter(text string, isRepeatable bool) vfs.Status {
	if text == testClosedText && isRepeatable {
		return vfs.ErrJukebox
	}
	return vfs.ErrIO
}

// TestErrorsOfWait covers the table of ADR 0068 §13, How a call waits for a point, and what Flush asks before it waits.
func TestErrorsOfWait(t *testing.T) {
	setup := func(t *testing.T) (*testFS, []testWaiting, func()) {
		fs := testNew(t, testMiB, testFiles(0, 2, 2)...)
		ctx, cancel := context.WithCancel(context.Background())
		t.Cleanup(cancel)
		return fs, fs.threeWait(ctx), cancel
	}
	wantNil := func(t *testing.T, fs *testFS, when string, calls []testWaiting) {
		t.Helper()
		for _, c := range calls {
			if err := testGet(t, c.name+" returns", c.done); err != nil {
				t.Errorf("%s = %v %s, want nil (ADR 0068 §13)", c.name, err, when)
			}
		}
		fs.wantCallsWait(when, 0)
	}

	t.Run("an answer", func(t *testing.T) {
		fs, calls, _ := setup(t)
		fs.p.answer(1)
		wantNil(t, fs, "after the answer", calls)
	})
	for _, end := range testEnds {
		t.Run(end.name, func(t *testing.T) {
			fs, calls, _ := setup(t)
			before := fs.counts()
			end.end(fs)
			for _, c := range calls {
				err := testGet(t, c.name+" returns", c.done)
				testWantRefused(t, c.name, err, testStatusAfter(end.text, c.isRepeatable), end.text)
			}
			fs.wantCallsWait("after the end", 0)
			fs.wantCounts("after the end", before)
		})
		t.Run("an answer, and then "+end.name, func(t *testing.T) {
			fs, calls, _ := setup(t)
			fs.p.answer(1)
			end.end(fs)
			wantNil(t, fs, "after an answer and an end", calls)
		})
	}
	for _, name := range []string{"a repeatable Wait", "another Wait", "Flush"} {
		t.Run("an answer and an end come in the hint of "+name, func(t *testing.T) {
			// A call gives its hint when it waits already, on its own goroutine. So it finds both, whatever the timing is.
			fs := testStocked(t, testMiB, testFiles(0, 2, 2)...)
			var isArmed atomic.Bool
			fs.onWake = func() {
				if isArmed.CompareAndSwap(true, false) {
					fs.p.answer(1)
					fs.p.endMount(volume.ErrDiverged)
				}
			}
			fs.open(nil)
			ticket := fs.do(Call{Repeatable: name == "a repeatable Wait"}, testChmod(testAt(0, 2)))
			isArmed.Store(true)
			var done <-chan error
			if name == "Flush" {
				done = fs.beginFlush(context.Background())
			} else {
				done = fs.beginWait(context.Background(), ticket)
			}
			if err := testGet(t, name+" returns", done); err != nil {
				t.Errorf("%s = %v after an answer and an end, want nil, since its set is stored (ADR 0068 §13)", name, err)
			}
			if isArmed.Load() {
				t.Fatalf("%s gives no hint when it begins to wait (ADR 0068 §13)", name)
			}
			fs.wantMountLine("after an answer and an end", "Diverged", volume.ErrDiverged)
		})
	}
	t.Run("the caller has gone", func(t *testing.T) {
		fs, calls, cancel := setup(t)
		cancel()
		for _, c := range calls {
			want := vfs.ErrIO
			if c.isRepeatable {
				want = vfs.ErrJukebox
			}
			testWantError(t, c.name, testGet(t, c.name+" returns", c.done), want, context.Canceled)
		}
		fs.wantCallsWait("after the caller has gone", 0)
	})
	t.Run("2 minutes", func(t *testing.T) {
		fs, calls, _ := setup(t)
		fs.clock.set(2*time.Minute - 1)
		time.Sleep(testPause)
		for _, c := range calls {
			testStillWaits(fs, c.name+" just under 2 minutes", 3, c.done)
		}
		fs.clock.set(2 * time.Minute)
		testWantError(t, calls[0].name, testGet(t, calls[0].name+" returns", calls[0].done), vfs.ErrJukebox, context.DeadlineExceeded)
		testWantError(t, calls[1].name, testGet(t, calls[1].name+" returns", calls[1].done), vfs.ErrIO, context.DeadlineExceeded)

		// The clock of Flush began at 10 s.
		fs.clock.set(2*time.Minute + 10*time.Second - 1)
		time.Sleep(testPause)
		testStillWaits(fs, "Flush just under its 2 minutes", 1, calls[2].done)
		fs.clock.set(2*time.Minute + 10*time.Second)
		testWantError(t, calls[2].name, testGet(t, "Flush returns", calls[2].done), vfs.ErrJukebox, context.DeadlineExceeded)
		fs.wantCallsWait("after 2 minutes", 0)
	})

	// From here on, the calls begin after the end.
	for _, end := range testEnds {
		for _, state := range []string{"nothing has changed", "all is stored", "a set is not stored"} {
			t.Run("after "+end.name+", and "+state, func(t *testing.T) {
				fs := testNew(t, testMiB, testFiles(0, 2, 2)...)
				again, other := Ticket{}, Ticket{}
				if state != "nothing has changed" {
					again, other = fs.do(Call{Repeatable: true}, testChmod(testAt(0, 2))), fs.do(Call{}, testChmod(testAt(0, 2)))
				}
				if state == "all is stored" {
					fs.p.answer(again.set)
				}
				end.end(fs)
				for _, ticket := range []Ticket{again, other} {
					what := fmt.Sprintf("a Wait with repeatable %v", ticket.repeatable)
					err := testGet(t, what+" returns", fs.beginWait(context.Background(), ticket))
					if state == "a set is not stored" {
						testWantRefused(t, what, err, testStatusAfter(end.text, ticket.repeatable), end.text)
					} else if err != nil {
						t.Errorf("%s = %v for a stored set, want nil (ADR 0068 §13)", what, err)
					}
				}
				before := len(fs.clock.timersAsked())
				err := testGet(t, "Flush returns", fs.beginFlush(context.Background()))
				testWantRefused(t, "Flush", err, testStatusAfter(end.text, true), end.text)
				if asked := fs.clock.timersAsked()[before:]; len(asked) != 0 {
					t.Errorf("Flush after the end asks for the timers %v, want none (ADR 0068 §13)", asked)
				}
				fs.wantCallsWait("after the end", 0)
			})
		}
	}
	t.Run("a stored set, and the clock and the caller have ended", func(t *testing.T) {
		fs := testNew(t, testMiB)
		fs.p.answer(1)
		fs.clock.set(3 * time.Minute)
		err := testGet(t, "Wait returns", fs.beginWait(testEndedContext(), Ticket{set: 1, start: testStart}))
		if err != nil {
			t.Errorf("Wait = %v for a stored set, want nil, also after the end of its clock (ADR 0068 §13)", err)
		}
	})
}

// TestAnswerWhileACallBeginsToWait covers ADR 0068 §13: an answer that comes while Wait begins is not lost.
func TestAnswerWhileACallBeginsToWait(t *testing.T) {
	const rounds = 2000
	fs := testStocked(t, testMiB)
	fs.clock.isIdle = true // else each round leaves a timer
	fs.open(nil)
	for i := range uint64(rounds) {
		done := fs.beginWait(context.Background(), Ticket{set: i + 1, start: testStart})
		for range i % 4 {
			runtime.Gosched()
		}
		fs.p.answer(i + 1)
		if err := testGet(t, fmt.Sprintf("the Wait of round %d returns", i), done); err != nil {
			t.Fatalf("Wait = %v in round %d, want nil (ADR 0068 §13)", err, i)
		}
	}
	fs.wantCallsWait("after all rounds", 0)
}

// TestAnswerAndEndOfTheClock covers the first row of the table of ADR 0068 §13, How a call waits for a point: a set that is durable
// gives nil, also if the clock has ended. Both come in the hint, so before the call can look again. Which one wakes it is random.
func TestAnswerAndEndOfTheClock(t *testing.T) {
	const rounds = 50
	for _, name := range []string{"Wait", "Flush"} {
		t.Run(name, func(t *testing.T) {
			for i := range rounds {
				fs := testStocked(t, testMiB, testFiles(0, 2, 1)...)
				var isArmed atomic.Bool
				fs.onWake = func() {
					if isArmed.CompareAndSwap(true, false) {
						fs.clock.set(2 * time.Minute)
						time.Sleep(time.Millisecond) // the clock of Flush runs on another goroutine
						fs.p.answer(1)
					}
				}
				fs.open(nil)
				ticket := fs.do(Call{}, testChmod(testAt(0, 2)))
				isArmed.Store(true)
				var done <-chan error
				if name == "Flush" {
					done = fs.beginFlush(context.Background())
				} else {
					done = fs.beginWait(context.Background(), ticket)
				}
				if err := testGet(t, name+" returns", done); err != nil {
					t.Fatalf("%s = %v in round %d, want nil, since its set is stored, also after the end of its clock (ADR 0068 §13)", name, err, i)
				}
				if isArmed.Load() {
					t.Fatalf("%s gives no hint when it begins to wait (ADR 0068 §13)", name)
				}
			}
		})
	}
}

// testPermits is a Config.Permit. While isFree is set, each call gets its permit at once. Else it waits for give.
type testPermits struct {
	isFree atomic.Bool
	asked  chan bool // the bulk of each call that waits
	give   chan struct{}
}

func (q *testPermits) take(ctx context.Context, bulk bool) error {
	if q.isFree.Load() {
		return nil
	}
	q.asked <- bulk
	select {
	case <-q.give:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// TestFlush covers ADR 0068 §13: when Flush waits, its timers, and its permit.
func TestFlush(t *testing.T) {
	setup := func(t *testing.T) (*testFS, *testPermits, *testHint) {
		fs := testStocked(t, testMiB, testFiles(0, 2, 2)...)
		hint := fs.noteHints()
		q := &testPermits{asked: make(chan bool, 10), give: make(chan struct{}, 1)}
		fs.open(q.take)
		return fs, q, hint
	}
	changes := func(fs *testFS, q *testPermits) {
		fs.t.Helper()
		q.isFree.Store(true)
		fs.do(Call{}, testChmod(testAt(0, 2)))
		q.isFree.Store(false)
	}
	atOnce := func(fs *testFS, q *testPermits, when string) {
		fs.t.Helper()
		before := len(fs.clock.timersAsked())
		if err := testGet(fs.t, "Flush returns", fs.beginFlush(context.Background())); err != nil {
			fs.t.Errorf("Flush = %v %s, want nil (ADR 0068 §13)", err, when)
		}
		if asked := fs.clock.timersAsked()[before:]; len(asked) != 0 || len(q.asked) != 0 {
			fs.t.Errorf("Flush asks for the timers %v and %d permits %s, want none (ADR 0068 §13)", asked, len(q.asked), when)
		}
	}
	// begins starts a Flush, which must ask for its permit.
	begins := func(fs *testFS, q *testPermits) <-chan error {
		fs.t.Helper()
		before, hints := len(fs.clock.timersAsked()), fs.wakes.Load()
		done := fs.beginFlush(context.Background())
		if testGet(fs.t, "Flush asks for its permit", q.asked) {
			fs.t.Error("Flush asks for a bulk permit, want one that is not (ADR 0068 §13)")
		}
		if asked, want := fs.clock.timersAsked()[before:], []time.Duration{2 * time.Minute, time.Second}; !slices.Equal(asked, want) {
			fs.t.Errorf("Flush asks for the timers %v before its permit, want %v (ADR 0068 §13)", asked, want)
		}
		if n := fs.wakes.Load() - hints; fs.p.callsWait() != 0 || fs.p.isWanted() || n != 0 {
			fs.t.Errorf("callsWait = %d, isWanted = %v and %d hints while Flush waits for its permit, want 0, false and 0 (ADR 0068 §13)", fs.p.callsWait(),
				fs.p.isWanted(), n)
		}
		return done
	}

	t.Run("nothing has changed", func(t *testing.T) {
		fs, q, _ := setup(t)
		atOnce(fs, q, "without a change")
	})
	t.Run("a change", func(t *testing.T) {
		fs, q, hint := setup(t)
		changes(fs, q)
		fs.seal()
		changes(fs, q)
		hints := fs.wakes.Load()
		done := begins(fs, q)
		q.give <- struct{}{}
		testWaits(fs, "a Flush with its permit", 1, done)
		testUntil(t, "Flush gives its hint", func() bool { return fs.wakes.Load() > hints })
		if n := hint.waits.Load(); n != 1 || !hint.isWanted.Load() {
			t.Errorf("the hint of Flush finds callsWait = %d and isWanted = %v, want 1 and true (ADR 0068 §13)", n, hint.isWanted.Load())
		}

		// The 1 s is only for the permit. The answer for the sealed set is not enough, since the live set has a change too.
		fs.clock.set(10 * time.Second)
		fs.p.answer(1)
		time.Sleep(testPause)
		testStillWaits(fs, "a Flush whose newest set is not stored", 1, done)
		fs.p.answer(2)
		if err := testGet(t, "Flush returns", done); err != nil {
			t.Errorf("Flush = %v after the answer, want nil (ADR 0068 §13)", err)
		}
		fs.wantCallsWait("after the answer", 0)
		atOnce(fs, q, "after its set was stored")
	})
	t.Run("no permit in 1 s", func(t *testing.T) {
		fs, q, _ := setup(t)
		changes(fs, q)
		done := begins(fs, q)
		fs.clock.set(time.Second - 1)
		time.Sleep(testPause)
		testStillWaits(fs, "a Flush that waits for its permit", 0, done)
		fs.clock.set(time.Second)
		testWantError(t, "a Flush without a permit", testGet(t, "Flush returns", done), vfs.ErrJukebox, context.DeadlineExceeded)
		fs.wantCallsWait("after a Flush without a permit", 0)
	})
	t.Run("the set is stored while it waits for its permit", func(t *testing.T) {
		fs, q, _ := setup(t)
		changes(fs, q)
		done := begins(fs, q)
		fs.p.answer(1)
		fs.clock.set(time.Second)
		if err := testGet(t, "Flush returns", done); err != nil {
			t.Errorf("Flush = %v without a permit and with its set stored, want nil (ADR 0068 §13)", err)
		}
	})
	t.Run("the mount ends while it waits for its permit", func(t *testing.T) {
		fs, q, _ := setup(t)
		changes(fs, q)
		done := begins(fs, q)
		fs.endsMount(volume.ErrDiverged)
		testWantRefused(t, "a Flush that waits for its permit", testGet(t, "Flush returns", done), vfs.ErrIO, testEndedText)
		fs.wantMountLine("after the end of the mount", "Diverged", volume.ErrDiverged)
	})
}
