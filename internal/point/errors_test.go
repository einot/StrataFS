package point

// Tests of the clock of a call, of the errors of Enter and Step, of the log and of the Ticket, part P6a of
// ADR 0068, stage 1.
//
// Spec: ADR 0068 §3 (a lost block), §8 (a call that waits), §9 (the 30 s) and §13 (the contract of
// internal/point, with the table of errors and the table of the log).

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"strings"
	"testing"
	"time"

	"strata/internal/block"
	"strata/internal/change"
	"strata/internal/dir"
	"strata/internal/inode"
	"strata/internal/seal"
	"strata/internal/tree"
	"strata/internal/vfs"
)

// testEdge is the last moment at which a call can make its change.
const testEdge = 30*time.Second - time.Millisecond

// TestClockBeforeStep covers ADR 0068 §9 and §13: a change is made at 29.999 s, and none at 30 s. The
// clock starts in Enter.
func TestClockBeforeStep(t *testing.T) {
	for _, d := range []time.Duration{testEdge, 30 * time.Second, time.Hour} {
		t.Run(d.String(), func(t *testing.T) {
			fs := testNew(t, testMiB, testFiles(0, 2, 2)...)
			fs.do(Call{}, testChmod(testAt(0, 2)))
			fs.clock.set(time.Minute)
			before := fs.counts()
			pass := fs.enter(Call{Room: testMiB})
			fs.clock.set(time.Minute + d)
			step, notes := fs.noting(testChmod(testAt(0, 3)))
			done := testBegin(pass, step)
			if d == testEdge {
				fs.ends("Step at 29.999 s", done)
				if fs.counts() == before {
					t.Error("Step = nil at 29.999 s and has changed nothing (ADR 0068 §9)")
				}
				return
			}
			r := testGet(t, "Step returns", done)
			testWantError(t, "Step", r.err, vfs.ErrJukebox, context.DeadlineExceeded)
			if n := notes.count(); n != 0 {
				t.Errorf("the function ran %d times after the end of the clock, want 0 (ADR 0068 §13)", n)
			}
			if r.ticket != (Ticket{}) {
				t.Errorf("Step gives the ticket %+v with an error, want the zero one", r.ticket)
			}
			fs.wantCounts("after the end of the clock", before)
		})
	}
}

// TestClockMovesInTheFirstLook covers ADR 0068 §13: the clock is read before each run of the function, so
// also in Apply. An error that is a status already goes out unchanged all the same.
func TestClockMovesInTheFirstLook(t *testing.T) {
	setup := func(t *testing.T) (*testFS, *Pass) {
		fs := testNew(t, testMiB, testFiles(0, 2, 2)...)
		fs.do(Call{}, testChmod(testAt(0, 2)))
		return fs, fs.enter(Call{Room: testMiB})
	}
	for _, d := range []time.Duration{testEdge, 30 * time.Second} {
		t.Run(d.String(), func(t *testing.T) {
			fs, pass := setup(t)
			before := fs.counts()
			step, notes := fs.noting(func(s *change.Step) error {
				fs.clock.set(d)
				return testChmod(testAt(0, 3))(s)
			})
			_, err := fs.step(pass, step)
			want := 2
			if d == testEdge {
				if err != nil || fs.counts() == before {
					t.Errorf("Step = %v at 29.999 s, want nil and a change (ADR 0068 §9)", err)
				}
			} else {
				want = 1
				testWantError(t, "Step", err, vfs.ErrJukebox, context.DeadlineExceeded)
				fs.wantCounts("after the end of the clock", before)
			}
			if n := notes.count(); n != want {
				t.Errorf("the function ran %d times, want %d (ADR 0068 §13)", n, want)
			}
		})
	}
	t.Run("and the function returns a status", func(t *testing.T) {
		fs, pass := setup(t)
		_, err := fs.step(pass, func(*change.Step) error {
			fs.clock.set(30 * time.Second)
			return vfs.ErrExist
		})
		if err != vfs.ErrExist {
			t.Errorf("Step = %v, want %v unchanged (ADR 0068 §13)", err, vfs.ErrExist)
		}
	})
}

// TestClockIsReadInTheHold covers ADR 0068 §13: a call waits for the gate in Apply, and its clock ends
// there. The function does not run when it gets the gate.
func TestClockIsReadInTheHold(t *testing.T) {
	fs := testNew(t, testMiB, testFiles(0, 2, 3)...)
	fs.do(Call{}, testChmod(testAt(0, 2)))
	before := fs.counts()
	pass := fs.enter(Call{Room: testMiB})

	// This look has the gate, shared, until the stop lets it go.
	stop := testNewStop(t)
	need := fs.p.sets.NewNeed()
	looked := make(chan error, 1)
	go func() {
		looked <- fs.p.sets.Look(context.Background(), need, 0, stop.stopping(func(*change.Step) error { return nil }))
	}()
	testGet(t, "the look of the test has the gate", stop.in)

	step, notes := fs.noting(testChmod(testAt(0, 3)))
	done := testBegin(pass, step)
	testUntil(t, "the call has looked once", func() bool { return notes.count() > 0 })
	time.Sleep(testPause)
	runs := notes.count()
	fs.clock.set(30 * time.Second)
	stop.let()
	if err := testGet(t, "the look of the test returns", looked); err != nil {
		t.Fatalf("Look = %v, want nil", err)
	}
	need.Drop()
	r := testGet(t, "Step returns", done)
	testWantError(t, "Step", r.err, vfs.ErrJukebox, context.DeadlineExceeded)
	if n := notes.count(); n != runs {
		t.Errorf("the function ran %d more times after the end of the clock, want 0 (ADR 0068 §13)", n-runs)
	}
	fs.wantCounts("after the end of the clock", before)
}

// TestLateFetch covers ADR 0068 §13: a fetch that does not look at its ctx returns at 31 s. Step has
// waited for it, and then changes nothing.
func TestLateFetch(t *testing.T) {
	for _, fails := range []bool{false, true} {
		t.Run(fmt.Sprintf("it fails: %v", fails), func(t *testing.T) {
			n := testAt(1, 0)
			fs := testNew(t, testMiB, testFile{n: n})
			if fails {
				fs.blocks.fail(fs.inodes[1], testFetchError(fs.inodes[1], block.ErrMissing))
			}
			h := fs.hold(fs.inodes[1], true)
			step, notes := fs.noting(testChmod(n))
			done := testBegin(fs.enter(Call{}), step)
			testGet(t, "the call fetches", h.begun)
			runs := notes.count()
			fs.clock.set(31 * time.Second)
			h.let()
			r := testGet(t, "Step returns", done)
			testWantError(t, "Step", r.err, vfs.ErrJukebox, context.DeadlineExceeded)
			if got := notes.count(); got != runs {
				t.Errorf("the function ran %d more times after the end of the clock, want 0 (ADR 0068 §13)", got-runs)
			}
			fs.wantCounts("after a late fetch", [2]int{})
		})
	}
}

// TestEndWhileACallWaits covers ADR 0068 §2, §8 and §9: each wait of a call ends with its clock and with
// the ctx of the caller. The call has then changed nothing, and testFS.finish sees that no room is left.
func TestEndWhileACallWaits(t *testing.T) {
	cold := testAt(1, 0)
	inEnter := func(fs *testFS, ctx context.Context) <-chan testResult {
		fs.takeRest()
		entry := fs.beginEnter(ctx, Call{Room: testMiB})
		done := make(chan testResult, 1)
		go func() {
			e := <-entry
			if e.pass != nil {
				e.err = fmt.Errorf("Enter returned a Pass, and %v", e.err)
			}
			done <- testResult{err: e.err}
		}()
		fs.waiting(1)
		return done
	}
	inStep := func(fs *testFS, ctx context.Context) <-chan testResult {
		pass := fs.entered(fs.beginEnter(ctx, Call{}))
		fs.takeRest()
		done := testBegin(pass, testChmod(cold))
		fs.waiting(1)
		return done
	}
	inFetch := func(fs *testFS, ctx context.Context) <-chan testResult {
		h := fs.hold(fs.inodes[1], false)
		done := testBegin(fs.entered(fs.beginEnter(ctx, Call{})), testChmod(cold))
		testGet(fs.t, "the call fetches", h.begun)
		return done
	}
	forMoves := func(fs *testFS, ctx context.Context) <-chan testResult {
		stop := testNewStop(fs.t)
		pass := fs.entered(fs.beginEnter(ctx, Call{}))
		pass.LockMoves()

		// The move that has the lock enters 10 s later, so its own clock goes on.
		fs.clock.set(10 * time.Second)
		other := fs.enter(Call{})
		other.LockMoves()
		held := testBegin(other, stop.stopping(testRead(testAt(0, 2), testErrOwn)))
		testGet(fs.t, "the other move looks", stop.in)
		done := testBegin(pass, func(*change.Step) error { return errors.New("the function ran without the move lock") })
		after := make(chan testResult, 1)
		go func() {
			r := <-done
			stop.let()
			<-held
			after <- r
		}()
		return after
	}
	for _, wait := range []struct {
		name  string
		begin func(fs *testFS, ctx context.Context) <-chan testResult
	}{
		{"for room in Enter", inEnter},
		{"for room in Step", inStep},
		{"for a fetch", inFetch},
		{"for the move lock", forMoves},
	} {
		for _, end := range []struct {
			name  string
			end   func(fs *testFS, cancel func())
			cause error
		}{
			{"the clock", func(fs *testFS, _ func()) { fs.clock.set(30 * time.Second) }, context.DeadlineExceeded},
			{"the ctx of the caller", func(_ *testFS, cancel func()) { cancel() }, context.Canceled},
		} {
			t.Run(wait.name+", "+end.name, func(t *testing.T) {
				fs := testNew(t, testMiB, append(testFiles(0, 2, 2), testFile{n: cold})...)
				fs.do(Call{}, testChmod(testAt(0, 2)))
				before := fs.counts()
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				done := wait.begin(fs, ctx)
				end.end(fs, cancel)
				r := testGet(t, "the call that waited returns", done)
				testWantError(t, "the call that waited", r.err, vfs.ErrJukebox, end.cause)
				fs.wantCounts("after the end of a call", before)
				if n := fs.p.budget.Waiting(); n != 0 {
					t.Errorf("%d calls wait for room, want 0 (ADR 0068 §8)", n)
				}
			})
		}
	}
}

// TestEndWhileACallWaitsForItsLook covers ADR 0068 §3, §8 and §13: at most 8 first looks work at once. A
// call that waits for its place there ends with its clock and with the ctx of the caller, as in any other
// wait.
func TestEndWhileACallWaitsForItsLook(t *testing.T) {
	for _, tc := range []struct {
		name  string
		end   func(fs *testFS, cancel func())
		cause error
	}{
		{"the clock", func(fs *testFS, _ func()) { fs.clock.set(30 * time.Second) }, context.DeadlineExceeded},
		{"the ctx of the caller", func(_ *testFS, cancel func()) { cancel() }, context.Canceled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fs := testNew(t, testMiB, testFiles(0, 2, 2)...)
			fs.do(Call{}, testChmod(testAt(0, 2)))
			before := fs.counts()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			pass := fs.entered(fs.beginEnter(ctx, Call{Room: testMiB}))

			// These 8 looks have all the places until their stops let them go.
			const places = 8
			var stops []*testStop
			looked := make(chan error, places)
			for range places {
				stop := testNewStop(t)
				stops = append(stops, stop)
				go func() {
					need := fs.p.sets.NewNeed()
					looked <- fs.p.sets.Look(context.Background(), need, 0, stop.stopping(func(*change.Step) error { return nil }))
				}()
			}
			for _, stop := range stops {
				testGet(t, "8 looks work at once", stop.in)
			}

			step, notes := fs.noting(testChmod(testAt(0, 3)))
			done := testBegin(pass, step)
			time.Sleep(testPause)
			if n := notes.count(); n != 0 {
				t.Errorf("the function ran %d times beside 8 looks, want 0 (ADR 0068 §8)", n)
			}
			tc.end(fs, cancel)
			r := testGet(t, "the call that waits for its place returns", done)
			testWantError(t, "the call that waits for its place", r.err, vfs.ErrJukebox, tc.cause)
			if n := notes.count(); n != 0 {
				t.Errorf("the function ran %d times, want 0 (ADR 0068 §13)", n)
			}
			for _, stop := range stops {
				stop.let()
			}
			for range places {
				if err := testGet(t, "a look of the test returns", looked); err != nil {
					t.Errorf("Look = %v, want nil", err)
				}
			}
			fs.wantCounts("after the end of a call", before)
		})
	}
}

// TestCallerIsGone covers ADR 0068 §13: the function does not run after the end of the ctx of the caller.
func TestCallerIsGone(t *testing.T) {
	fs := testNew(t, testMiB, testFiles(0, 2, 2)...)
	fs.do(Call{}, testChmod(testAt(0, 2)))
	before := fs.counts()
	for _, inLook := range []bool{false, true} {
		t.Run(fmt.Sprintf("in the first look: %v", inLook), func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			pass := fs.entered(fs.beginEnter(ctx, Call{Room: testMiB}))
			step, notes := fs.noting(func(s *change.Step) error {
				cancel()
				return testChmod(testAt(0, 3))(s)
			})
			want := 1
			if !inLook {
				cancel()
				want = 0
			}
			_, err := fs.step(pass, step)
			testWantError(t, "Step", err, vfs.ErrJukebox, context.Canceled)
			if n := notes.count(); n != want {
				t.Errorf("the function ran %d times, want %d (ADR 0068 §13)", n, want)
			}
			fs.wantCounts("after the caller has gone", before)
			pass.End()
		})
	}
}

// TestErrorsOfTheFunction covers the table of errors of ADR 0068 §13, with errors that the function
// returns. Each can still be found in what Step returns, and only the ErrInvalid of strata and block.ErrFault
// are logged.
func TestErrorsOfTheFunction(t *testing.T) {
	fs := testNew(t, testMiB, testFiles(0, 2, 2)...)
	fs.do(Call{}, testChmod(testAt(0, 2)))
	before := fs.counts()
	r := testRefOf(seal.KindData, []byte("a block"))
	for _, tc := range []struct {
		name     string
		err      error
		want     vfs.Status
		isLogged bool
	}{
		{"change.ErrInvalid", change.ErrInvalid, vfs.ErrIO, true},
		{"dir.ErrInvalid", dir.ErrInvalid, vfs.ErrIO, true},
		{"inode.ErrInvalid", inode.ErrInvalid, vfs.ErrIO, true},
		{"tree.ErrInvalid", tree.ErrInvalid, vfs.ErrIO, true},
		{"block.ErrInvalid", block.ErrInvalid, vfs.ErrIO, true},
		{"block.ErrInvalid in a *block.Error", testFetchError(r, block.ErrInvalid), vfs.ErrIO, true},
		{"point.ErrInvalid", ErrInvalid, vfs.ErrIO, true},
		{"block.ErrFault in a *block.Error", testFetchError(r, block.ErrFault), vfs.ErrIO, true},
		{"inode.ErrFull", inode.ErrFull, vfs.ErrNoSpc, false},
		{"dir.ErrFull", dir.ErrFull, vfs.ErrNoSpc, false},
		{"dir.ErrTooDeep", dir.ErrTooDeep, vfs.ErrNoSpc, false},
		{"inode.ErrTooMany", inode.ErrTooMany, vfs.ErrMLink, false},
		{"tree.ErrTooLarge", tree.ErrTooLarge, vfs.ErrFBig, false},
		{"block.ErrMissing", testFetchError(r, block.ErrMissing), vfs.ErrIO, false},
		{"block.ErrDamaged", testFetchError(r, block.ErrDamaged), vfs.ErrIO, false},
		{"seal.ErrNewer", testFetchError(r, seal.ErrNewer), vfs.ErrIO, false},
		{"tree.ErrMalformed", tree.ErrMalformed, vfs.ErrIO, false},
		{"dir.ErrMalformed", dir.ErrMalformed, vfs.ErrIO, false},
		{"a store failure", testFetchError(r, errors.New("503 from the store")), vfs.ErrJukebox, false},
		{"a timeout of the store", testFetchError(r, context.DeadlineExceeded), vfs.ErrJukebox, false},
		{"inode.ErrNoGrowth", inode.ErrNoGrowth, vfs.ErrIO, false},
		{"an error of the caller", testErrOwn, vfs.ErrIO, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			given := fmt.Errorf("in this step: %w", tc.err)
			pass := fs.enter(Call{})
			ticket, err := fs.step(pass, func(*change.Step) error { return given })
			testWantError(t, "Step", err, tc.want, tc.err)
			if !errors.Is(err, given) {
				t.Errorf("Step = %v, want an error that matches the one of the function (ADR 0068 §13)", err)
			}
			if ticket != (Ticket{}) {
				t.Errorf("Step gives the ticket %+v with an error, want the zero one", ticket)
			}
			if tc.isLogged {
				fs.wantLine("after a fault of strata", slog.LevelError, testFaultLine, "err")
			} else {
				fs.wantNoLine("after an error that is no fault of strata")
			}
			fs.wantCounts("after an error", before)
			pass.End()
		})
	}
	for _, given := range []error{
		vfs.ErrNoEnt,
		fmt.Errorf("in this step: %w", vfs.ErrNotEmpty),
		fmt.Errorf("%w: %w", vfs.ErrAcces, change.ErrInvalid),
	} {
		t.Run("a status: "+given.Error(), func(t *testing.T) {
			pass := fs.enter(Call{})
			if _, err := fs.step(pass, func(*change.Step) error { return given }); err != given {
				t.Errorf("Step = %v, want %v unchanged (ADR 0068 §13)", err, given)
			}
			fs.wantNoLine("after an error of the caller")
			pass.End()
		})
	}
}

// TestNoNameInTheLog covers ADR 0068 §13: the function wraps an ErrInvalid in a text with the name of a
// file. The caller gets all of it, and the log only the text of the ErrInvalid.
func TestNoNameInTheLog(t *testing.T) {
	const name = "secret.txt"
	fs := testNew(t, testMiB)
	given := fmt.Errorf("the name %s: %w", name, change.ErrInvalid)
	_, err := fs.step(fs.enter(Call{}), func(*change.Step) error { return given })
	testWantError(t, "Step", err, vfs.ErrIO, change.ErrInvalid)
	if !strings.Contains(err.Error(), given.Error()) {
		t.Errorf("Step = %q, want an error with the whole text %q (ADR 0068 §13)", err, given)
	}
	line := fs.wantLine("after a fault of strata", slog.LevelError, testFaultLine, "err")
	if got := line.attrs["err"]; !strings.Contains(got, change.ErrInvalid.Error()) || strings.Contains(got, name) {
		t.Errorf("the line has the err %q, want the text %q and no name of a file (ADR 0068 §13)", got, change.ErrInvalid)
	}
}

// TestErrorsOfTheSets covers two rows of the table of errors of ADR 0068 §13 with errors that
// internal/change itself gives.
func TestErrorsOfTheSets(t *testing.T) {
	n := testAt(0, 2)
	fs := testNew(t, testMiB, testFiles(0, 2, 1)...)
	fs.do(Call{}, testChmod(n))
	before := fs.counts()
	_, err := fs.step(fs.enter(Call{}), func(s *change.Step) error { return s.Resize(n, math.MaxUint64) })
	testWantError(t, "a Resize above the largest file", err, vfs.ErrFBig, tree.ErrTooLarge)
	fs.wantNoLine("after a Resize above the largest file")

	free := testAt(0, 200)
	_, err = fs.step(fs.enter(Call{}), func(s *change.Step) error { return s.SetRecord(free, testFileRecord()) })
	testWantError(t, "a SetRecord of a free number", err, vfs.ErrIO, change.ErrInvalid)
	fs.wantLine("after a SetRecord of a free number", slog.LevelError, testFaultLine, "err")
	fs.wantCounts("after two errors", before)
}

// TestErrorsOfAFetch covers ADR 0068 §3 and §13: a call that needs a block that cannot be read gets the
// error and changes nothing. When the block is there again, the same Pass can step.
func TestErrorsOfAFetch(t *testing.T) {
	failure := errors.New("503 from the store")
	n := testAt(1, 0)
	for _, tc := range []struct {
		name  string
		cause error
		want  vfs.Status
	}{
		{"missing", block.ErrMissing, vfs.ErrIO},
		{"damaged", block.ErrDamaged, vfs.ErrIO},
		{"newer", seal.ErrNewer, vfs.ErrIO},
		{"malformed, by the tree", tree.ErrMalformed, vfs.ErrIO},
		{"malformed, by the directory", dir.ErrMalformed, vfs.ErrIO},
		{"a store failure", failure, vfs.ErrJukebox},
		{"a timeout of the store", context.DeadlineExceeded, vfs.ErrJukebox},
		{"one byte short", nil, vfs.ErrIO},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fs := testNew(t, testMiB, testFile{n: n})
			r := fs.inodes[1]
			cause, repair := tc.cause, func() { fs.blocks.fail(r, nil) }
			if cause != nil {
				fs.blocks.fail(r, testFetchError(r, cause))
			} else {
				cause, repair = tree.ErrMalformed, fs.blocks.shorten(r)
			}
			pass := fs.enter(Call{})
			_, err := fs.step(pass, testChmod(n))
			testWantError(t, "Step", err, tc.want, cause)
			var fetch *block.Error
			if tc.cause != nil && (!errors.As(err, &fetch) || fetch.Ref != r) {
				t.Errorf("Step = %v, want an error that matches the *block.Error of the fetch (ADR 0068 §13)", err)
			}
			fs.wantCounts("after a fetch that failed", [2]int{})
			fs.wantNoLine("after a fetch that failed")
			repair()
			fs.ends("a second Step of the same Pass", testBegin(pass, testChmod(n)))
		})
	}
}

// TestLostBlockOfANumber covers ADR 0068 §3 and §13: a creation goes on without the last block of the
// inode file, which only its number needs. One line says so. A timeout of the store is a store failure as
// any other, and no end of the clock.
func TestLostBlockOfANumber(t *testing.T) {
	const text = "503 from the store, for bucket and key"
	for _, tc := range []struct {
		reason string
		cause  error
	}{
		{"missing", block.ErrMissing},
		{"damaged", block.ErrDamaged},
		{"malformed", tree.ErrMalformed},
		{"newer", seal.ErrNewer},
		{"newer", fmt.Errorf("%w: %w", block.ErrDamaged, seal.ErrNewer)},
		{"store failure", errors.New(text)},
		{"store failure", fmt.Errorf("%s: %w", text, context.DeadlineExceeded)},
		{"fault", fmt.Errorf("%w: %w", block.ErrFault, errors.New(text))},
	} {
		t.Run(tc.reason+", "+tc.cause.Error(), func(t *testing.T) {
			fs := testNew(t, testMiB, testFile{n: testAt(3, 0)}, testFile{n: testAt(7, 0)})
			r := fs.inodes[7]
			fs.blocks.fail(r, testFetchError(r, tc.cause))
			if n := fs.create(inode.Root, "secret-name"); uint64(n)/inode.PerBlock == 7 {
				t.Errorf("the creation gets the number %d, in the block that cannot be read (ADR 0068 §3)", n)
			}
			line := fs.wantLine("after a creation without a block", slog.LevelWarn, testLostLine, "block", "reason")
			if want := fmt.Sprint(r.Key()); line.attrs["block"] != want || line.attrs["reason"] != tc.reason {
				t.Errorf("the line has the block %q and the reason %q, want %q and %q (ADR 0068 §13)", line.attrs["block"], line.attrs["reason"],
					want, tc.reason)
			}
			fs.create(inode.Root, "another")
			fs.wantNoLine("after a second creation, which does not ask for the block")
		})
	}
}

// TestLostBlockOfTheDirectory covers ADR 0068 §3 and §13: a creation needs the record of its directory,
// so it fails without that block, and changes nothing.
func TestLostBlockOfTheDirectory(t *testing.T) {
	d := testAt(3, 0)
	fs := testNew(t, testMiB, testFile{n: d, isDir: true}, testFile{n: testAt(7, 0)})
	r := fs.inodes[3]
	fs.blocks.fail(r, testFetchError(r, block.ErrMissing))
	var made inode.Number
	_, err := fs.step(fs.enter(Call{}), testCreate(d, "a", testFileRecord(), &made, nil))
	testWantError(t, "a creation in a directory whose block is lost", err, vfs.ErrIO, block.ErrMissing)
	fs.wantCounts("after that creation", [2]int{})
	fs.wantNoLine("after that creation")
}

// TestStepAfterTheEnd covers ADR 0068 §13: after a Step that gave nil, and after End, Step is a fault of
// the caller. It does not run the function, and it is logged. End can be called again.
func TestStepAfterTheEnd(t *testing.T) {
	fs := testNew(t, testMiB, testFiles(0, 2, 2)...)
	refused := func(what string, pass *Pass) {
		t.Helper()
		before := fs.counts()
		step, notes := fs.noting(testChmod(testAt(0, 3)))
		ticket, err := fs.step(pass, step)
		testWantError(t, what, err, vfs.ErrIO, ErrInvalid)
		if n := notes.count(); n != 0 || ticket != (Ticket{}) {
			t.Errorf("%s runs the function %d times and gives %+v, want 0 and the zero Ticket (ADR 0068 §13)", what, n, ticket)
		}
		fs.wantLine("after "+what, slog.LevelError, testFaultLine, "err")
		fs.wantCounts("after "+what, before)
		fs.wantRooms("after "+what, 0)
	}

	pass := fs.enter(Call{Room: testMiB})
	fs.ends("Step", testBegin(pass, testChmod(testAt(0, 2))))
	refused("a second Step after nil", pass)
	pass.End()
	pass.End()
	refused("a Step after End", pass)

	unused := fs.enter(Call{Room: testMiB})
	unused.End()
	fs.wantRooms("after End without a Step", 0)
	refused("a first Step after End", unused)
	unused.End()

	// The second End must not give back the room of another call.
	other := fs.enter(Call{Room: testMiB})
	unused.End()
	fs.wantRooms("while another call has its room", testMiB)
	other.End()
}

// TestTicket covers ADR 0068 §13: the Ticket has the number that Apply gave, the start of the clock, and
// Repeatable. For the number 0 it is the zero Ticket.
func TestTicket(t *testing.T) {
	fs := testNew(t, testMiB, testFiles(0, 2, 2)...)
	nothing := func(*change.Step) error { return nil }
	fs.clock.set(5 * time.Second)
	if got := fs.do(Call{Repeatable: true}, nothing); got != (Ticket{}) {
		t.Errorf("Step gives %+v before the first change, want the zero Ticket (ADR 0068 §13)", got)
	}
	want := func(what string, c Call, step func(*change.Step) error, set uint64) {
		t.Helper()
		start := fs.clock.Now()
		pass := fs.enter(c)
		fs.clock.set(start.Sub(testStart) + time.Second)
		got := fs.ends(what, testBegin(pass, step))
		pass.End()
		if got.set != set || !got.start.Equal(start) || got.repeatable != c.Repeatable {
			t.Errorf("%s gives %+v, want the set %d, the start %v and repeatable %v (ADR 0068 §13)", what, got, set, start, c.Repeatable)
		}
	}
	want("the first change", Call{Repeatable: true}, testChmod(testAt(0, 2)), 1)
	want("a step that changed nothing", Call{}, nothing, 1)
	if fs.p.sets.Seal() == nil {
		t.Fatal("Seal = nil, want the sealed set (ADR 0068 §13)")
	}
	want("a step that changed nothing after the seal", Call{Repeatable: true}, nothing, 1)
	want("a change after the seal", Call{Waits: true}, testChmod(testAt(0, 3)), 2)
}
