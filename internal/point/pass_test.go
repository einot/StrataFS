package point

// Tests of the loop of a call, part P6a of ADR 0068, stage 1: newPoints, Enter, the requests for room,
// the fetches, the wake-ups, the move lock, and what a call leaves behind. errors_test.go has the clock,
// the errors and the log.
//
// Spec: ADR 0068 §2 (the locks), §3 (the loop), §8 (the room) and §13 (the contract of internal/point).
// Every test also ends with the checks of testFS.finish: no room, no call that waits, no line in the log
// that the test did not expect, and no goroutine.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"strata/internal/block"
	"strata/internal/budget"
	"strata/internal/change"
	"strata/internal/inode"
	"strata/internal/tree"
	"strata/internal/vfs"
)

// TestNewPointsRefuses covers ADR 0068 §13: what newPoints refuses.
func TestNewPointsRefuses(t *testing.T) {
	fs := testStocked(t, testMiB)
	for _, tc := range []struct {
		name string
		edit func(c *Config)
	}{
		{"no Store", func(c *Config) { c.Store = nil }},
		{"no Blocks", func(c *Config) { c.Blocks = nil }},
		{"no Hasher", func(c *Config) { c.Hasher = nil }},
		{"no Log", func(c *Config) { c.Log = nil }},
		{"a MaxDirty of 0", func(c *Config) { c.MaxDirty = 0 }},
		{"a MaxDirty below 0", func(c *Config) { c.MaxDirty = -1 }},
		{"a MaxDirty one byte too small", func(c *Config) { c.MaxDirty = budget.LeastMaxDirty(testMiB) - 1 }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := fs.config()
			tc.edit(&c)
			if p, err := newPoints(c, func() {}); !errors.Is(err, ErrInvalid) || p != nil {
				t.Errorf("newPoints = %p, %v, want nil and ErrInvalid (ADR 0068 §13)", p, err)
			}
		})
	}

	// The packages below say which chunks are right.
	for _, chunk := range []uint32{0, 1, 4095, 4 * testKiB, 5000, 64 * testKiB, testMiB, testMiB + 1, 32 * testMiB, 33 * testMiB, math.MaxUint32} {
		t.Run(fmt.Sprintf("a MaxChunk of %d", chunk), func(t *testing.T) {
			c := fs.config()
			c.MaxChunk, c.MaxDirty = chunk, budget.LeastMaxDirty(chunk)
			_, errLayout := tree.DataLayout(chunk)
			_, errBudget := budget.New(budget.Config{MaxDirty: c.MaxDirty, MaxChunk: chunk})
			p, err := newPoints(c, func() {})
			if errLayout == nil && errBudget == nil {
				if err != nil || p == nil {
					t.Errorf("newPoints = %p, %v, want Points and nil (ADR 0068 §13)", p, err)
				}
			} else if !errors.Is(err, ErrInvalid) || p != nil {
				t.Errorf("newPoints = %p, %v, want nil and ErrInvalid, since DataLayout gives %v and budget.New %v (ADR 0068 §13)", p, err, errLayout,
					errBudget)
			}
		})
	}
}

// TestNewPoints covers ADR 0068 §13: newPoints calls Durable once and starts nothing. It does not look
// at Interval, and ReadOnly only sets the first mode (TestStartOfTheMachines). Charged is Budget.Set.
func TestNewPoints(t *testing.T) {
	fs := testStocked(t, testMiB, testFiles(0, 2, 2)...)
	c := fs.config()
	c.Interval, c.ReadOnly = -1, true
	c.Permit = func(context.Context, bool) error {
		t.Error("newPoints called Permit (ADR 0068 §13)")
		return nil
	}
	p, err := newPoints(c, func() { t.Error("newPoints called wake (ADR 0068 §13)") })
	if err != nil || p == nil {
		t.Fatalf("newPoints = %p, %v, want Points and nil (ADR 0068 §13)", p, err)
	}
	if n := fs.store.durables.Load(); n != 1 {
		t.Errorf("newPoints called Durable %d times, want 1 (ADR 0068 §13)", n)
	}
	if asked := fs.clock.timersAsked(); len(asked) != 0 {
		t.Errorf("newPoints asked for the timers %v, want none (ADR 0068 §13)", asked)
	}
	if p.Sets() == nil || p.Sets() != p.sets {
		t.Errorf("Sets = %p, want the sets %p (ADR 0068 §13)", p.Sets(), p.sets)
	}
	if got := p.budget.Limit(); got != testLeast {
		t.Errorf("B begins at %d, want %d (ADR 0068 §8)", got, testLeast)
	}

	fs.open(nil)
	fs.do(Call{}, testChmod(testAt(0, 2)))
	live, sealed, _ := fs.p.budget.Amounts()
	if live <= 0 || sealed != 0 {
		t.Fatalf("after one change the budget has %d and %d, want a charge of the live set alone (ADR 0068 §13)", live, sealed)
	}
	if fs.p.sets.Seal() == nil {
		t.Fatal("Seal = nil after one change, want the sealed set (ADR 0068 §13)")
	}
	if l, s, _ := fs.p.budget.Amounts(); l != 0 || s != live {
		t.Errorf("after the seal the budget has %d and %d, want 0 and %d, since Charged is Budget.Set (ADR 0068 §13)", l, s, live)
	}
}

// TestNilClockAndWake covers ADR 0068 §13: without a Clock the calls use that of the system, and
// without a wake they wait for room all the same.
func TestNilClockAndWake(t *testing.T) {
	fs := testStocked(t, testMiB, testFiles(0, 2, 2)...)
	c := fs.config()
	c.Clock = nil
	p, err := newPoints(c, nil)
	fs.must(err)
	fs.p = p
	before := time.Now()
	ticket := fs.do(Call{Repeatable: true}, testChmod(testAt(0, 2)))
	if ticket.start.Before(before.Add(-time.Second)) || ticket.start.After(time.Now().Add(time.Second)) {
		t.Errorf("the clock of the call starts at %v, want that of the system, %v (ADR 0068 §13)", ticket.start, before)
	}
	rest := fs.takeRest()
	pass := fs.enter(Call{})
	done := testBegin(pass, testChmod(testAt(0, 3)))
	fs.waiting(1)
	rest.back()
	fs.ends("Step", done)
}

// TestPermitComesFirst covers ADR 0068 §2 and §13: Enter takes the permit before the room, makes its
// timers before both, and says whether the call is a bulk one.
func TestPermitComesFirst(t *testing.T) {
	for _, bulk := range []bool{false, true} {
		t.Run(fmt.Sprintf("bulk %v", bulk), func(t *testing.T) {
			type asked struct {
				bulk    bool
				waiting int
				rooms   int64
				timers  []time.Duration
			}
			fs := testStocked(t, testMiB)
			calls := make(chan asked, 10)
			fs.open(func(_ context.Context, bulk bool) error {
				calls <- asked{bulk, fs.p.budget.Waiting(), fs.rooms(), fs.clock.timersAsked()}
				return nil
			})
			rest := fs.takeRest()
			done := fs.beginEnter(context.Background(), Call{Room: testMiB, Bulk: bulk})
			got := testGet(t, "Enter asks for a permit", calls)
			if got.bulk != bulk || got.waiting != 0 || got.rooms != 0 {
				t.Errorf("Permit is called with bulk %v while %d calls wait for room and have %d bytes, want %v, 0 and 0 (ADR 0068 §2)", got.bulk,
					got.waiting, got.rooms, bulk)
			}
			if want := []time.Duration{30 * time.Second, time.Second}; !slices.Equal(got.timers, want) {
				t.Errorf("Enter asks for the timers %v before Permit, want %v (ADR 0068 §13)", got.timers, want)
			}
			fs.waiting(1)
			rest.back()
			pass := fs.entered(done)
			fs.wantRooms("after Enter", testMiB)
			fs.ends("Step", testBegin(pass, testRead(inode.Root, nil)))
			if len(calls) != 0 {
				t.Errorf("the call asked for %d more permits, want one in all (ADR 0068 §13)", len(calls))
			}
			if got := len(fs.clock.timersAsked()); got != 2 {
				t.Errorf("the call asked for %d timers, want 2, all of them in Enter (ADR 0068 §13)", got)
			}
		})
	}
}

// TestPermitThatDoesNotCome covers ADR 0068 §8 and §13: a call without a permit ends after 1 s, and each
// error of Permit gives vfs.ErrJukebox. Then there is no Pass and no room, and no goroutine, also while the
// ctx of the caller goes on. After 1 s the cause is the end of the time, whatever Permit returns.
func TestPermitThatDoesNotCome(t *testing.T) {
	refused := errors.New("no permit")
	for _, tc := range []struct {
		name  string
		err   error // what Permit returns at once. Else it waits for its ctx
		end   func(fs *testFS, cancel func())
		cause error
	}{
		{"an error", refused, func(*testFS, func()) {}, refused},
		{"1 s", nil, func(fs *testFS, _ func()) { fs.clock.set(time.Second) }, context.DeadlineExceeded},
		{"the ctx of the caller", nil, func(_ *testFS, cancel func()) { cancel() }, context.Canceled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fs := testStocked(t, testMiB)
			entered := make(chan struct{}, 1)
			fs.open(func(ctx context.Context, _ bool) error {
				entered <- struct{}{}
				if tc.err != nil {
					return tc.err
				}
				<-ctx.Done()
				return ctx.Err()
			})
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			before := runtime.NumGoroutine()
			done := fs.beginEnter(ctx, Call{Room: testMiB})
			testGet(t, "Enter asks for a permit", entered)
			tc.end(fs, cancel)
			e := testGet(t, "Enter returns", done)
			testWantError(t, "Enter", e.err, vfs.ErrJukebox, tc.cause)
			if tc.cause != context.Canceled && errors.Is(e.err, context.Canceled) {
				t.Errorf("Enter = %v, which matches context.Canceled, and the caller has not gone (ADR 0068 §13)", e.err)
			}

			// In two of the cases the ctx of the caller has not ended yet.
			testWantGoroutines(t, "after an Enter that failed", before)
			if e.pass != nil {
				t.Errorf("Enter returned a Pass and the error %v (ADR 0068 §13)", e.err)
			}
			fs.wantRooms("after an Enter that failed", 0)
			if n := fs.wakes.Load(); n != 0 {
				t.Errorf("wake ran %d times for a call without a permit, want 0 (ADR 0068 §13)", n)
			}
		})
	}
}

// TestNoRoomIn30Seconds covers ADR 0068 §9 and §13: an Enter that waits for room ends with its clock, and
// leaves no goroutine while the ctx of the caller goes on.
func TestNoRoomIn30Seconds(t *testing.T) {
	fs := testNew(t, testMiB)
	fs.takeRest()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	before := runtime.NumGoroutine()
	done := fs.beginEnter(ctx, Call{Room: testMiB})
	fs.waiting(1)
	fs.clock.set(30 * time.Second)
	e := testGet(t, "Enter returns", done)
	testWantError(t, "Enter", e.err, vfs.ErrJukebox, context.DeadlineExceeded)
	if e.pass != nil {
		t.Errorf("Enter returned a Pass and the error %v (ADR 0068 §13)", e.err)
	}
	testWantGoroutines(t, "after an Enter that failed", before)
}

// TestGuess covers ADR 0068 §13: Enter takes the guess, nothing for 0 or less, and at most the least B.
func TestGuess(t *testing.T) {
	for _, tc := range []struct{ guess, want int64 }{
		{math.MinInt64, 0},
		{-1, 0},
		{0, 0},
		{1, 1},
		{testMiB, testMiB},
		{testLeast, testLeast},
		{testLeast + 1, testLeast},
		{math.MaxInt64, testLeast},
	} {
		t.Run(fmt.Sprint(tc.guess), func(t *testing.T) {
			fs := testNew(t, testMiB)
			if tc.want == 0 {
				// Such a call does not even wait.
				fs.takeRest()
			}
			pass := fs.enter(Call{Room: tc.guess})
			fs.wantRooms("after Enter", tc.want)
			if asked := fs.clock.timersAsked(); !slices.Equal(asked, []time.Duration{30 * time.Second}) {
				t.Errorf("Enter without a Permit asks for the timers %v, want that of 30 s alone (ADR 0068 §13)", asked)
			}
			pass.End()
			fs.wantRooms("after End", 0)
		})
	}
}

// TestLeastWithLargeChunks covers ADR 0068 §8 and §13: the least B follows MaxChunk, for the guess of Enter
// and for the steps of the requests. With chunks of up to 32 MiB it is 67 MiB.
func TestLeastWithLargeChunks(t *testing.T) {
	const (
		chunk = 32 * testMiB
		least = 67 * testMiB
	)
	if got := budget.LeastLimit(chunk); got != least {
		t.Fatalf("LeastLimit = %d, want %d (ADR 0068 §8)", got, least)
	}
	var files []testFile
	for i := range uint64(66) {
		files = append(files, testFile{n: testAt(1+i, 0)})
	}
	fs := testStocked(t, chunk, files...)
	fs.maxDirty = budget.LeastMaxDirty(chunk)
	fs.open(nil)
	for _, guess := range []int64{least, least + 1} {
		pass := fs.enter(Call{Room: guess})
		fs.wantRooms(fmt.Sprintf("after Enter with a guess of %d", guess), least)
		pass.End()
	}

	// With chunks of up to 1 MiB, the third request is for 5 MiB (TestStepsOfTheRequests).
	step, notes := fs.noting(testScan(files, 65))
	fs.do(Call{}, step)
	testWantRequests(t, notes, testFirst, 4*testMiB, 8*testMiB)
}

// TestBulkEntersLast covers ADR 0068 §8: a bulk call gets room after the others, also if it came first.
func TestBulkEntersLast(t *testing.T) {
	fs := testNew(t, testMiB)
	rest := fs.takeRest()
	bulk := fs.beginEnter(context.Background(), Call{Room: 3 * testMiB, Bulk: true})
	fs.waiting(1)
	other := fs.beginEnter(context.Background(), Call{Room: 3 * testMiB})
	fs.waiting(2)
	rest.back()
	pass := fs.entered(other)
	if n := fs.p.budget.Waiting(); n != 1 {
		t.Fatalf("%d calls wait after the first one got its room, want the bulk one (ADR 0068 §8)", n)
	}
	pass.End()
	fs.entered(bulk)
}

// TestBulkStepsLast covers ADR 0068 §8: what a bulk call asks for in Step comes after the others too. There is
// room for one of two calls, and that which is not bulk gets it, although it came second.
func TestBulkStepsLast(t *testing.T) {
	fs := testNew(t, testMiB, testFiles(0, 2, 3)...)
	fs.do(Call{}, testChmod(testAt(0, 2)))
	steps := []func(*change.Step) error{testChmod(testAt(0, 3)), testChmod(testAt(0, 4))}
	charge := fs.chargeOf(steps[0])
	if other := fs.chargeOf(steps[1]); other != charge {
		t.Fatalf("the two changes are charged %d and %d, and the test needs the same", charge, other)
	}
	live, _, rooms := fs.p.budget.Amounts()
	rest := fs.take(fs.p.budget.Limit() - live - rooms - charge)
	last := fs.take(charge)

	bulk := testBegin(fs.enter(Call{Bulk: true}), steps[0])
	fs.waiting(1)
	other := testBegin(fs.enter(Call{}), steps[1])
	fs.waiting(2)
	last.back()
	testUntil(t, "one of the two calls returns", func() bool { return len(bulk)+len(other) > 0 })
	if len(bulk) > 0 {
		t.Fatal("the bulk call got its room in Step before the other one (ADR 0068 §8)")
	}
	fs.ends("the call that is not bulk", other)

	// The live set now pays what the room was, so there is still none for the bulk call.
	if n := fs.p.budget.Waiting(); n != 1 {
		t.Fatalf("%d calls wait after the first one has ended, want the bulk one (ADR 0068 §8)", n)
	}
	rest.back()
	fs.ends("the bulk call", bulk)
}

// TestExactRequests covers ADR 0068 §13: a call whose need seems whole asks for exactly Charge.
func TestExactRequests(t *testing.T) {
	t.Run("the sets have all blocks", func(t *testing.T) {
		fs := testNew(t, testMiB, testFiles(0, 2, 3)...)
		fs.do(Call{}, testChmod(testAt(0, 2)))
		for i, guess := range []int64{0, 1} {
			n := testAt(0, 3+uint64(i))
			charge, before := fs.chargeOf(testChmod(n)), fs.live()
			step, notes := fs.noting(testChmod(n))
			fs.do(Call{Room: guess}, step)
			want := []int64{charge}
			if guess > 0 {
				want = []int64{guess, charge}
			}
			testWantRequests(t, notes, want...)
			if got := fs.live() - before; got != charge {
				t.Errorf("the live set pays %d more, want the Charge of %d (ADR 0068 §13)", got, charge)
			}
		}
	})
	t.Run("only a data chunk is missing", func(t *testing.T) {
		n := testAt(1, 0)
		fs := testNew(t, testMiB, testFile{n: n, chunks: 1})
		step, notes := fs.noting(testWrite(n, 600*testKiB, testMiB))
		fs.do(Call{}, step)
		testWantRequests(t, notes, testFirst, fs.live())

		// The top node and the block of the inode file go before the second request, and come again after
		// it. The data chunk comes only then.
		if got := fs.blocks.fetches(); len(got) != 5 || got[4] != fs.data[n][0] {
			t.Errorf("the call fetches %v, want two blocks, and after its second request these two again and the data chunk (ADR 0068 §3)", got)
		}
	})
}

// TestStepsOfTheRequests covers ADR 0068 §13: a call that still lacks metadata asks for 2 MiB, then for
// twice as much, and at most for the least B. Only a need that is known whole can be above that.
func TestStepsOfTheRequests(t *testing.T) {
	var files []testFile
	for i := range uint64(66) {
		files = append(files, testFile{n: testAt(1+i, 0)})
	}
	for _, tc := range []struct {
		name  string
		guess int64
		first int // the first file that the step changes
		want  []int64
	}{
		{"66 blocks and one change", 0, 65, []int64{testFirst, 4 * testMiB, testLeast}},
		{"66 blocks and 66 changes", 0, 0, []int64{testFirst, 4 * testMiB, testLeast, -1}},
		{"a small guess", 100_000, 65, []int64{100_000, testFirst, 4 * testMiB, testLeast}},
		{"a guess of 1.5 MiB", 3 * testMiB / 2, 65, []int64{3 * testMiB / 2, 3 * testMiB, testLeast}},
		{"a guess of 2.25 MiB", 9 * testMiB / 4, 65, []int64{9 * testMiB / 4, 9 * testMiB / 2}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fs := testNew(t, testMiB, files...)
			step, notes := fs.noting(testScan(files, tc.first))
			fs.do(Call{Room: tc.guess}, step)
			want := slices.Clone(tc.want)
			if last := len(want) - 1; want[last] < 0 {
				// The set was empty, so it now pays the Charge of the last look.
				if want[last] = fs.live(); want[last] <= testLeast {
					t.Fatalf("66 changes are charged %d, want more than B, or the case shows nothing", want[last])
				}
			}
			testWantRequests(t, notes, want...)
		})
	}
	t.Run("a cold WRITE over parts of two chunks", func(t *testing.T) {
		n := testAt(1, 0)
		fs := testNew(t, testMiB, testFile{n: n, chunks: 2})
		step, notes := fs.noting(testWrite(n, 500*testKiB, testMiB))
		fs.do(Call{}, step)
		testWantRequests(t, notes, testFirst, 4*testMiB)
	})
}

// TestSealWhileACallWaits covers ADR 0068 §13: a call waits for its exact room, and a seal comes. The new
// live set pays for nothing, so the call needs more, and again it asks for exactly that.
func TestSealWhileACallWaits(t *testing.T) {
	fs := testNew(t, testMiB, testFiles(0, 2, 3)...)
	fs.do(Call{}, testChmod(testAt(0, 2)))
	other := testChmod(testAt(0, 3))
	charge := fs.chargeOf(other)
	fs.takeRest()
	pass := fs.enter(Call{})
	step, notes := fs.noting(other)
	done := testBegin(pass, step)
	fs.waiting(1)
	if fs.p.sets.Seal() == nil {
		t.Fatal("Seal = nil, want the sealed set (ADR 0068 §13)")
	}
	fs.ends("Step", done)
	if live := fs.live(); live <= charge {
		t.Fatalf("the change is charged %d on a new live set and %d before, so the case shows nothing", live, charge)
	}
	testWantRequests(t, notes, charge, fs.live())
}

// TestThirdExactRequest covers ADR 0068 §13: a Pass asks at most two times for exactly Charge.
func TestThirdExactRequest(t *testing.T) {
	files := testFiles(0, 2, 30)
	fs := testNew(t, testMiB, files...)
	fs.do(Call{}, testChmod(files[29].n))
	one, two := fs.chargeOf(testScan(files[:1], 0)), fs.chargeOf(testScan(files[:2], 0))
	var notes *testNotes
	step, notes := fs.noting(func(s *change.Step) error {
		return testScan(files[:min(notes.count(), 20)], 0)(s)
	})
	fs.do(Call{}, step)
	testWantRequests(t, notes, one, two, testFirst)
}

// TestApplyAsksForMore covers ADR 0068 §13, The order in Step: ErrRoom and ErrAgain of Apply lead to a new
// look, as those of Look do. The function changes a second file from its second run on, which is in Apply.
func TestApplyAsksForMore(t *testing.T) {
	first, warm, cold := testAt(0, 2), testAt(0, 3), testAt(1, 0)
	for _, tc := range []struct {
		name  string
		other inode.Number
	}{
		{"more room", warm},
		{"one more block", cold},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fs := testNew(t, testMiB, append(testFiles(0, 2, 3), testFile{n: cold})...)
			fs.do(Call{}, testChmod(testAt(0, 4)))
			fs.blocks.forget()
			both := []testFile{{n: first}, {n: tc.other}}
			want, fetches := []int64{testFirst}, []block.Ref{fs.inodes[1]}
			if tc.other == warm {
				want, fetches = []int64{fs.chargeOf(testChmod(first)), fs.chargeOf(testScan(both, 0))}, nil
			}
			var notes *testNotes
			step, notes := fs.noting(func(s *change.Step) error {
				return testScan(both[:min(notes.count(), 2)], 0)(s)
			})
			fs.do(Call{Room: want[0]}, step)
			testWantRequests(t, notes, want...)
			if got := notes.count(); got != 4 {
				t.Errorf("the function ran %d times, want 4: two looks, and an Apply after each (ADR 0068 §13)", got)
			}
			if got := fs.blocks.fetches(); !slices.Equal(got, fetches) {
				t.Errorf("the call fetches %v, want %v (ADR 0068 §13)", got, fetches)
			}
			for _, file := range both {
				if !fs.p.Sets().ViewObject(file.n).HasRecord {
					t.Errorf("Step = nil, and file %d has not changed (ADR 0068 §13)", file.n)
				}
			}
		})
	}
}

// TestSealBetweenLookAndApply covers ADR 0068 §3 and §13: a WRITE finds its chunk in the live set, and a seal
// comes before its Apply. So Apply gives ErrAgain, and Refs is empty. The call looks again without a fetch.
func TestSealBetweenLookAndApply(t *testing.T) {
	const tries = 20
	for range tries {
		if testSealBetween(t) {
			return
		}
	}
	t.Fatalf("in %d tries no seal came between Look and Apply, so the test shows nothing", tries)
}

// testSealBetween is one try. It is false if the seal came after the change.
func testSealBetween(t *testing.T) bool {
	t.Helper()
	const chunk = 4 * testKiB
	n := testAt(0, 2)
	fs := testNew(t, chunk, testFile{n: n, chunks: 1})
	fs.do(Call{}, testWrite(n, 0, 100))
	fs.blocks.forget()

	// The seal waits for the gate while the look has it, so it is there before Apply. No test can see that it
	// waits. So this is a pause, and the live set shows afterwards which of the two came first.
	stop := testNewStop(t)
	step, notes := fs.noting(testWrite(n, 1000, 100))
	done := testBegin(fs.enter(Call{Room: testMiB}), stop.stopping(step))
	testGet(t, "the WRITE looks", stop.in)
	sealed := make(chan *change.Sealed, 1)
	go func() { sealed <- fs.p.sets.Seal() }()
	time.Sleep(testPause)
	stop.let()
	fs.ends("the WRITE", done)
	z := testGet(t, "Seal returns", sealed)
	if z == nil {
		t.Fatal("Seal = nil after a WRITE, want the sealed set (ADR 0068 §13)")
	}
	if fs.counts()[0] == 0 {
		return false
	}

	if got := notes.count(); got < 3 {
		t.Fatalf("the function ran %d times, so Apply found nothing missing, and the case shows nothing", got)
	}
	if got := fs.blocks.fetches(); len(got) != 0 {
		t.Errorf("the WRITE fetches %v, want nothing, since the sets have all (ADR 0068 §13)", got)
	}
	some := testNoise()[testMiB:][:100]
	want := bytes.Clone(testNoise()[:chunk])
	copy(want, some)
	if files := z.Files(); len(files) != 1 || len(files[0].Edit.Chunks) != 1 || !bytes.Equal(files[0].Edit.Chunks[0].Data, want) {
		t.Error("the sealed set does not have the chunk as it was at the seal (ADR 0068 §1)")
	}
	copy(want[1000:], some)
	got := make([]byte, chunk)
	for _, part := range fs.p.Sets().ViewFile(n, 0, chunk).Parts {
		copy(got[part.Off:], part.P)
	}
	if !bytes.Equal(got, want) {
		t.Error("the live set does not have the chunk with the bytes of both WRITEs (ADR 0068 §1)")
	}
	return true
}

// TestRoomGoesBackBeforeTheNext covers ADR 0068 §3: a call gives its room back before it asks for a
// larger one. So it has none while it waits, and never waits for its own.
func TestRoomGoesBackBeforeTheNext(t *testing.T) {
	var files []testFile
	for i := range uint64(20) {
		files = append(files, testFile{n: testAt(1+i, 0)})
	}
	for _, tc := range []struct {
		name  string
		taken int64
		waits bool
	}{
		{"there is room only without the old one", 5 * testMiB / 2, false},
		{"there is no room yet", 7 * testMiB / 2, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fs := testNew(t, testMiB, files...)
			held := fs.take(tc.taken)
			pass := fs.enter(Call{Room: testMiB})
			step, notes := fs.noting(testScan(files, 19))
			done := testBegin(pass, step)
			if tc.waits {
				fs.waiting(1)
				fs.wantRooms("while the call waits for more", 0)
				held.back()
			}
			fs.ends("Step", done)
			testWantRequests(t, notes, testMiB, testFirst)
		})
	}
}

// TestSmallAdditionWaitsForNoPoint covers ADR 0068 §13: the live set has a small change, and the sealed
// one never ends. A WRITE of 1 MiB gets its exact room, and another cold call its 2 MiB beside it.
func TestSmallAdditionWaitsForNoPoint(t *testing.T) {
	file, other := testAt(1, 0), testAt(2, 0)
	fs := testNew(t, testMiB, testFile{n: file, chunks: 1}, testFile{n: other}, testFile{n: testAt(3, 0)})
	fs.create(inode.Root, "sealed")
	if fs.p.sets.Seal() == nil {
		t.Fatal("Seal = nil, want the sealed set (ADR 0068 §13)")
	}
	fs.create(inode.Root, "live")

	data := fs.hold(fs.data[file][0], false)
	step, notes := fs.noting(testWrite(file, 600*testKiB, testMiB))
	first := testBegin(fs.enter(Call{}), step)
	testGet(t, "the WRITE fetches the data chunk", data.begun)
	seen := notes.amounts()
	if len(seen) != 2 || seen[0] != testFirst || seen[1] <= testFirst || seen[1] >= 5*testMiB/2 {
		t.Fatalf("the WRITE asks for %d bytes, want 2 MiB and then about 2.13 MiB (ADR 0068 §13)", seen)
	}

	inodes := fs.hold(fs.inodes[2], false)
	second := testBegin(fs.enter(Call{}), testChmod(other))
	testGet(t, "the other call fetches while the WRITE has its room", inodes.begun)
	fs.wantRooms("while both fetch", seen[1]+testFirst)
	inodes.let()
	fs.ends("the other Step", second)
	data.let()
	fs.ends("the WRITE", first)
	if got := fs.counts(); got[1] == 0 {
		t.Errorf("the sets have %v changes, want a sealed set that has not ended", got)
	}
}

// TestAnswerWithoutRoom covers ADR 0068 §8: if the sets have all that a step needs, and the step returns
// an error, the call gets that while no room is free.
func TestAnswerWithoutRoom(t *testing.T) {
	fs := testNew(t, testMiB, testFiles(0, 2, 3)...)
	fs.do(Call{}, testChmod(testAt(0, 2)))
	fs.takeRest()
	before := fs.counts()
	for _, tc := range []struct {
		name string
		step func(*change.Step) error
	}{
		{"a step that only reads", testRead(testAt(0, 3), testErrOwn)},
		{"a step that changed something before", func(s *change.Step) error {
			if err := testChmod(testAt(0, 3))(s); err != nil {
				return err
			}
			return testErrOwn
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := fs.step(fs.enter(Call{}), tc.step)
			testWantError(t, "Step", err, vfs.ErrIO, testErrOwn)
			fs.wantCounts("after an error", before)
		})
	}
	if n := fs.wakes.Load(); n != 0 {
		t.Errorf("wake ran %d times, want 0, since no call waited (ADR 0068 §13)", n)
	}
}

// TestWake covers ADR 0068 §13: wake runs once for each wait for room, and after each change while
// another call waits. It runs while its caller holds no lock.
func TestWake(t *testing.T) {
	files := testFiles(0, 2, 6)
	fs := testStocked(t, testMiB, files...)
	var alone atomic.Int64
	fs.onWake = func() {
		if fs.p.budget.Waiting() == 0 {
			alone.Add(1)
		}
		// This stops for ever if the caller holds the gate for itself alone.
		fs.p.sets.Counts()
	}
	fs.open(nil)
	wakes := func(when string, want int64) {
		t.Helper()
		if got := fs.wakes.Load(); got != want {
			t.Fatalf("wake ran %d times %s, want %d (ADR 0068 §13)", got, when, want)
		}
	}
	fs.do(Call{}, testChmod(files[0].n))
	wakes("after a change while nobody waits", 0)

	// These two have their room before the first one waits, since nobody passes that.
	changes, reads := fs.enter(Call{Room: 64 * testKiB}), fs.enter(Call{Room: 64 * testKiB})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	first := fs.beginEnter(ctx, Call{Room: testLeast})
	testUntil(t, "wake runs for a call that begins to wait in Enter", func() bool { return fs.wakes.Load() > 0 })
	fs.waiting(1)
	wakes("for one call that waits", 1)

	fs.ends("the change", testBegin(changes, testChmod(files[1].n)))
	wakes("after a change while a call waits", 2)
	fs.ends("the step that only reads", testBegin(reads, testRead(files[2].n, nil)))
	wakes("after a step that changed nothing", 2)

	second := testBegin(fs.enter(Call{}), testChmod(files[3].n))
	testUntil(t, "wake runs for a call that begins to wait in Step", func() bool { return fs.wakes.Load() > 2 })
	fs.waiting(2)
	wakes("for a second call that waits", 3)
	cancel()
	e := testGet(t, "Enter returns", first)
	testWantError(t, "Enter", e.err, vfs.ErrJukebox, context.Canceled)
	fs.ends("the second call", second)
	wakes("after the last change, when nobody waits any more", 3)
	if n := alone.Load(); n != 0 {
		t.Errorf("wake ran %d times while no call was in the line (ADR 0068 §13)", n)
	}
}

// TestFetchesComeAfterTheRoom covers ADR 0068 §3 and §13: a call fetches only after ErrAgain, and so with
// room for it, and each block once.
func TestFetchesComeAfterTheRoom(t *testing.T) {
	n := testAt(1, 0)
	fs := testNew(t, testMiB, testFile{n: n})
	rest := fs.takeRest()
	done := testBegin(fs.enter(Call{}), testChmod(n))
	fs.waiting(1)
	if got := fs.blocks.fetches(); len(got) != 0 {
		t.Errorf("the call has fetched %v while it waits for its first room, want nothing (ADR 0068 §3)", got)
	}
	rest.back()
	fs.ends("Step", done)
	if got := fs.blocks.fetches(); len(got) != 2 || got[0] == got[1] || got[1] != fs.inodes[1] {
		t.Errorf("the call fetches %v, want the top node of the inode file and then %v (ADR 0068 §13)", got, fs.inodes[1])
	}
}

// TestOthersGoOn covers ADR 0068 §2: while a move waits for room, for a fetch or for the move lock, other
// calls step. In the first two cases that goes for other moves too.
func TestOthersGoOn(t *testing.T) {
	cold := testAt(1, 0)
	setup := func(t *testing.T) *testFS {
		fs := testNew(t, testMiB, append(testFiles(0, 2, 6), testFile{n: cold})...)
		fs.do(Call{}, testChmod(testAt(0, 2)))
		return fs
	}
	t.Run("room", func(t *testing.T) {
		fs := setup(t)
		other, move := fs.enter(Call{Room: 64 * testKiB}), fs.enter(Call{Room: 64 * testKiB})
		rest := fs.takeRest()
		waits := fs.enter(Call{})
		waits.LockMoves()

		// It asks for 2 MiB, so the rooms of the other two are not enough for it.
		done := testBegin(waits, testChmod(cold))
		fs.waiting(1)
		fs.ends("another call", testBegin(other, testChmod(testAt(0, 4))))
		move.LockMoves()
		fs.ends("another move", testBegin(move, testChmod(testAt(0, 5))))
		fs.waiting(1)
		rest.back()
		fs.ends("the call that waited", done)
	})
	t.Run("a fetch", func(t *testing.T) {
		fs := setup(t)
		h := fs.hold(fs.inodes[1], false)
		waits := fs.enter(Call{})
		waits.LockMoves()
		done := testBegin(waits, testChmod(cold))
		testGet(t, "the call fetches", h.begun)
		fs.do(Call{}, testChmod(testAt(0, 4)))
		move := fs.enter(Call{})
		move.LockMoves()
		fs.ends("another move", testBegin(move, testChmod(testAt(0, 5))))
		h.let()
		fs.ends("the call that waited", done)
	})
	t.Run("the move lock", func(t *testing.T) {
		// Whoever has the move lock is in a look or in the change, and so has the gate too. So another
		// call can do only what needs no change.
		fs := setup(t)
		stop := testNewStop(t)
		holds, waits := fs.enter(Call{Room: testMiB}), fs.enter(Call{Room: testMiB})
		holds.LockMoves()
		held := testBegin(holds, stop.stopping(testChmod(testAt(0, 3))))
		testGet(t, "the first move looks", stop.in)
		waits.LockMoves()
		done := testBegin(waits, testChmod(testAt(0, 4)))
		_, err := fs.step(fs.enter(Call{}), testRead(testAt(0, 5), testErrOwn))
		testWantError(t, "a Step while a move waits for the move lock", err, vfs.ErrIO, testErrOwn)
		stop.let()
		fs.ends("the first move", held)
		fs.ends("the move that waited", done)
	})
}

// testTwoChunks is a filesystem with chunks of 64 KiB and a file whose node is held, and a WRITE over
// parts of its first two chunks.
func testTwoChunks(t *testing.T) (*testFS, []block.Ref, func(*change.Step) error) {
	t.Helper()
	const chunk = 64 * testKiB
	n := testAt(0, 2)
	fs := testNew(t, chunk, testFile{n: n, chunks: 14})
	fs.do(Call{}, testWrite(n, 13*chunk, chunk))
	fs.blocks.forget()
	return fs, fs.data[n], testWrite(n, 60*testKiB, 10*testKiB)
}

// TestFailedFetchCancelsNoOther covers ADR 0068 §13: after a fetch that failed, the others go on, and
// Step returns only when they have ended.
func TestFailedFetchCancelsNoOther(t *testing.T) {
	fs, data, step := testTwoChunks(t)
	before := fs.counts()
	failure := errors.New("503 from the store")
	fs.blocks.fail(data[0], testFetchError(data[0], failure))
	h := fs.hold(data[1], false)
	pass := fs.enter(Call{})
	done := testBegin(pass, step)
	testGet(t, "the fetch of the second chunk", h.begun)
	testUntil(t, "the fetch of the first chunk has failed", func() bool {
		running, _ := fs.blocks.atOnce()
		return len(fs.blocks.fetches()) == 2 && running == 1
	})
	time.Sleep(testPause)
	select {
	case r := <-done:
		t.Fatalf("Step = %v while a fetch still runs, want it to wait for that (ADR 0068 §13)", r.err)
	default:
	}
	h.let()
	r := testGet(t, "Step returns", done)
	testWantError(t, "Step", r.err, vfs.ErrJukebox, failure)
	if h.isCut.Load() {
		t.Error("the failed fetch canceled the other one (ADR 0068 §13)")
	}
	if running, _ := fs.blocks.atOnce(); running != 0 {
		t.Errorf("%d fetches run after Step, want 0 (ADR 0068 §13)", running)
	}
	fs.wantCounts("after the failure", before)

	fs.blocks.fail(data[0], nil)
	fs.ends("a second Step of the same Pass", testBegin(pass, step))
}

// TestFirstLossCounts covers ADR 0068 §13: Lost is called in the order of Refs, and its first error ends
// the step.
func TestFirstLossCounts(t *testing.T) {
	for _, missing := range []int{0, 1} {
		t.Run(fmt.Sprintf("chunk %d is missing", missing), func(t *testing.T) {
			fs, data, step := testTwoChunks(t)
			need := fs.p.sets.NewNeed()
			if err := fs.p.sets.Look(context.Background(), need, testLeast, step); !errors.Is(err, change.ErrAgain) {
				t.Fatalf("Look = %v, want ErrAgain (ADR 0068 §13)", err)
			}
			refs := slices.Clone(need.Refs())
			need.Drop()
			if len(refs) != 2 {
				t.Fatalf("Refs = %v, want the two chunks (ADR 0068 §13)", refs)
			}
			failure := errors.New("503 from the store")
			fs.blocks.fail(data[missing], testFetchError(data[missing], block.ErrMissing))
			fs.blocks.fail(data[1-missing], testFetchError(data[1-missing], failure))
			_, err := fs.step(fs.enter(Call{}), step)
			if refs[0] == data[missing] {
				testWantError(t, "Step", err, vfs.ErrIO, block.ErrMissing)
			} else {
				testWantError(t, "Step", err, vfs.ErrJukebox, failure)
			}
		})
	}
}

// TestAtMost8Fetches covers ADR 0068 §13: a call has at most 8 fetches at once.
func TestAtMost8Fetches(t *testing.T) {
	const chunk = 64 * testKiB
	fs, data, _ := testTwoChunks(t)
	step := func(s *change.Step) error {
		var first error
		for i := range uint64(12) {
			if err := testWrite(testAt(0, 2), i*chunk+1000, 100)(s); err != nil && first == nil {
				first = err
			}
		}
		return first
	}
	var holds []*testHold
	for _, r := range data[:12] {
		holds = append(holds, fs.hold(r, false))
	}
	done := testBegin(fs.enter(Call{}), step)
	testUntil(t, "8 fetches run", func() bool {
		running, _ := fs.blocks.atOnce()
		return running >= 8
	})
	time.Sleep(testPause)
	if running, most := fs.blocks.atOnce(); running != 8 || most != 8 {
		t.Errorf("%d fetches run, and at most %d ran at once, want 8 (ADR 0068 §13)", running, most)
	}
	for _, h := range holds {
		h.let()
	}
	fs.ends("Step", done)
	if _, most := fs.blocks.atOnce(); most != 8 {
		t.Errorf("at most %d fetches ran at once, want 8 (ADR 0068 §13)", most)
	}
	if got := len(fs.blocks.fetches()); got != 12 {
		t.Errorf("the call made %d fetches, want one for each of 12 chunks (ADR 0068 §13)", got)
	}
}

// testFamily makes two directories in the root and a third one in the first.
func (fs *testFS) testFamily() (a, b, x inode.Number) {
	fs.t.Helper()
	a, b = fs.mkdir(inode.Root, "a"), fs.mkdir(inode.Root, "b")
	return a, b, fs.mkdir(a, "x")
}

func (fs *testFS) wantParent(x, want inode.Number) {
	fs.t.Helper()
	if v := fs.p.Sets().ViewObject(x); !v.HasRecord || v.Record.Parent != want {
		fs.t.Errorf("the directory %d has the parent %d, want %d (ADR 0068 §2)", x, v.Record.Parent, want)
	}
}

// TestRename covers ADR 0068 §13: the first Step finds that it moves a directory and returns the
// caller's own error. After LockMoves the same Pass steps again, with the same room and the same clock.
func TestRename(t *testing.T) {
	fs := testNew(t, testMiB)
	_, b, x := fs.testFamily()
	before, timers := fs.counts(), len(fs.clock.timersAsked())
	isLocked := false
	step, notes := fs.noting(testMove(x, "x", testInto(b), func() bool { return isLocked }))

	fs.clock.set(5 * time.Second)
	pass := fs.enter(Call{Room: testMiB})
	_, err := fs.step(pass, step)
	testWantError(t, "the first Step", err, vfs.ErrIO, testErrMove)
	fs.wantCounts("after the first Step", before)
	fs.wantRooms("after the first Step", testMiB)

	isLocked = true
	pass.LockMoves()
	fs.clock.set(35*time.Second - time.Millisecond)
	ticket := fs.ends("the second Step", testBegin(pass, step))
	if want := testStart.Add(5 * time.Second); !ticket.start.Equal(want) {
		t.Errorf("the clock of the call starts at %v, want that of Enter, %v (ADR 0068 §13)", ticket.start, want)
	}
	testWantRequests(t, notes, testMiB)
	if got := len(fs.clock.timersAsked()) - timers; got != 1 {
		t.Errorf("the call asked for %d timers, want 1 (ADR 0068 §13)", got)
	}
	fs.wantParent(x, b)
}

// TestMovesGoOneAtATime covers ADR 0068 §2: two moves are never both between their looks and their
// changes. A move that waits for the lock ends with its clock.
func TestMovesGoOneAtATime(t *testing.T) {
	fs := testNew(t, testMiB)
	a, b, x := fs.testFamily()
	y := fs.mkdir(b, "y")
	second := fs.enter(Call{Room: testMiB})
	fs.clock.set(time.Second)
	first := fs.enter(Call{Room: testMiB})
	first.LockMoves()
	second.LockMoves()

	stop := testNewStop(t)
	held := testBegin(first, stop.stopping(testMove(x, "x", testInto(b), testYes)))
	testGet(t, "the first move looks", stop.in)
	step, notes := fs.noting(testMove(y, "y", testInto(a), testYes))
	done := testBegin(second, step)
	time.Sleep(testPause)
	if n := notes.count(); n != 0 {
		t.Errorf("the second move ran %d times while the first one looks, want 0 (ADR 0068 §2)", n)
	}
	fs.clock.set(30 * time.Second)
	r := testGet(t, "the move that waits for the lock returns", done)
	testWantError(t, "the second move", r.err, vfs.ErrJukebox, context.DeadlineExceeded)
	if n := notes.count(); n != 0 {
		t.Errorf("the second move ran %d times, want 0 (ADR 0068 §2)", n)
	}
	stop.let()
	fs.ends("the first move", held)
	fs.wantParent(x, b)
	fs.wantParent(y, b)

	// The lock is back, and nobody who gave up has it.
	third := fs.enter(Call{})
	third.LockMoves()
	fs.ends("a third move", testBegin(third, testMove(y, "y", testInto(a), testYes)))
	fs.wantParent(y, a)
}

// TestMoveLockIsKept covers ADR 0068 §2 and §13, The order in Step: a move has the move lock from each look to
// the change after it, and takes it again after a fetch and after a wait for room.
func TestMoveLockIsKept(t *testing.T) {
	cold := testAt(1, 0)
	setup := func(t *testing.T, room int64) (fs *testFS, first, second *Pass) {
		fs = testNew(t, testMiB, append(testFiles(0, 2, 3), testFile{n: cold})...)
		fs.do(Call{}, testChmod(testAt(0, 2)))
		first, second = fs.enter(Call{Room: room}), fs.enter(Call{Room: 64 * testKiB})
		first.LockMoves()
		second.LockMoves()
		return fs, first, second
	}

	t.Run("from a good look to the change", func(t *testing.T) {
		// The second move waits for the lock while the first one looks. If that gives the lock back before its
		// change, the second one gets it and runs too early.
		//
		// A test cannot stop the first move in Apply for this: while Apply waits for the gate, no other look
		// gets it either, whoever has the move lock.
		fs, first, second := setup(t, 64*testKiB)
		var mu sync.Mutex
		var order []string
		noting := func(name string, step func(*change.Step) error) func(*change.Step) error {
			return func(s *change.Step) error {
				mu.Lock()
				order = append(order, name)
				mu.Unlock()
				return step(s)
			}
		}
		stop := testNewStop(t)
		held := testBegin(first, noting("first", stop.stopping(testChmod(testAt(0, 3)))))
		testGet(t, "the first move looks", stop.in)
		done := testBegin(second, noting("second", testChmod(testAt(0, 4))))
		time.Sleep(testPause)
		stop.let()
		fs.ends("the first move", held)
		fs.ends("the second move", done)
		if want := []string{"first", "first", "second", "second"}; !slices.Equal(order, want) {
			t.Errorf("the moves run in the order %v, want %v (ADR 0068 §2)", order, want)
		}
	})

	// stopLater stops step in its first run after the call of arm.
	stopLater := func(stop *testStop, step func(*change.Step) error) (later func(*change.Step) error, arm func()) {
		var isArmed atomic.Bool
		stopping := stop.stopping(step)
		later = func(s *change.Step) error {
			if isArmed.Load() {
				return stopping(s)
			}
			return step(s)
		}
		return later, func() { isArmed.Store(true) }
	}

	// check waits until the first move looks again. The second one must not run during that.
	check := func(t *testing.T, fs *testFS, stop *testStop, held <-chan testResult, second *Pass) {
		t.Helper()
		testGet(t, "the first move looks again", stop.in)
		step, notes := fs.noting(testChmod(testAt(0, 4)))
		done := testBegin(second, step)
		time.Sleep(testPause)
		if n := notes.count(); n != 0 {
			t.Fatalf("the second move ran %d times while the first one looks after its wait, want 0 (ADR 0068 §2)", n)
		}
		stop.let()
		fs.ends("the first move", held)
		fs.ends("the second move", done)
	}
	t.Run("after a fetch", func(t *testing.T) {
		fs, first, second := setup(t, testFirst)
		h, stop := fs.hold(fs.inodes[1], false), testNewStop(t)
		step, arm := stopLater(stop, testChmod(cold))
		held := testBegin(first, step)
		testGet(t, "the first move fetches", h.begun)
		arm()
		h.let()
		check(t, fs, stop, held, second)
	})
	t.Run("after a wait for room", func(t *testing.T) {
		fs, first, second := setup(t, 0)
		rest, stop := fs.takeRest(), testNewStop(t)
		step, arm := stopLater(stop, testChmod(testAt(0, 3)))
		held := testBegin(first, step)
		fs.waiting(1)
		arm()
		rest.back()
		check(t, fs, stop, held, second)
	})
}

// testPanic runs a Step whose function panics, and gives what came out of it.
func testPanic(pass *Pass, step func(*change.Step) error) <-chan any {
	done := make(chan any, 1)
	go func() {
		defer func() { done <- recover() }()
		pass.Step(step)
	}()
	return done
}

// TestAfterErrorsAndPanics covers ADR 0068 §13: after an error or a panic, the move lock is back, and the
// call has let go of what it had. So another creation gets the number that it held. The room stays until
// End.
func TestAfterErrorsAndPanics(t *testing.T) {
	for _, tc := range []struct {
		name   string
		run    int // the run that ends so: 1 is in Look, and 2 in Apply
		panics bool
	}{
		{"an error in Look", 1, false},
		{"an error in Apply", 2, false},
		{"a panic in Look", 1, true},
		{"a panic in Apply", 2, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fs := testNew(t, testMiB, testFiles(0, 2, 3)...)
			fs.create(inode.Root, "first")
			before := fs.counts()
			pass := fs.enter(Call{Room: testMiB})
			pass.LockMoves()
			var held inode.Number
			runs := 0
			create := testCreate(inode.Root, "second", testFileRecord(), &held, nil)
			step := func(s *change.Step) error {
				runs++
				if err := create(s); err != nil || runs < tc.run {
					return err
				}
				if tc.panics {
					panic("the function of the caller")
				}
				return testErrOwn
			}
			if tc.panics {
				if v := testGet(t, "Step panics", testPanic(pass, step)); v != "the function of the caller" {
					t.Fatalf("Step gives the panic %v, want that of the function (ADR 0068 §13)", v)
				}
			} else {
				_, err := fs.step(pass, step)
				testWantError(t, "Step", err, vfs.ErrIO, testErrOwn)
			}
			if runs != tc.run || held == 0 {
				t.Fatalf("the function ran %d times and got the number %d, so the case shows nothing", runs, held)
			}
			fs.wantCounts("after Step", before)
			fs.wantRooms("after Step", testMiB)

			other := fs.enter(Call{Room: testMiB})
			other.LockMoves()
			var got inode.Number
			fs.ends("another call", testBegin(other, testCreate(inode.Root, "third", testFileRecord(), &got, nil)))
			if got != held {
				t.Errorf("the next creation gets %d, want %d, which the call must have given back (ADR 0068 §13)", got, held)
			}
			other.End()
			pass.End()
			fs.wantRooms("after End", 0)
		})
	}
}

// TestRoomAfterAStep covers ADR 0068 §13: after a Step that gave nil, no room is out, also before End.
func TestRoomAfterAStep(t *testing.T) {
	fs := testNew(t, testMiB, append(testFiles(0, 2, 4), testFile{n: testAt(1, 0)})...)
	for _, tc := range []struct {
		name string
		room int64
		step func(*change.Step) error
	}{
		{"nothing at all, without room", 0, func(*change.Step) error { return nil }},
		{"nothing at all, with room", testMiB, func(*change.Step) error { return nil }},
		{"a cold change", 0, testChmod(testAt(0, 2))},
		{"a change with a guess", testMiB, testChmod(testAt(0, 3))},
		{"a change without a guess", 0, testChmod(testAt(0, 4))},
		{"a step that only reads", testMiB, testRead(testAt(0, 5), nil)},
		{"a step that only reads and has to fetch", 0, testRead(testAt(1, 0), nil)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pass := fs.enter(Call{Room: tc.room})
			fs.wantRooms("after Enter", tc.room)
			fs.ends("Step", testBegin(pass, tc.step))
			fs.wantRooms("after Step and before End", 0)
			pass.End()
			fs.wantRooms("after End", 0)
		})
	}
}

// TestChangeWithoutRoom covers ADR 0068 §13: a change with a Charge of 0 needs no room, and all the same
// the budget hears that the live set is smaller. A seal reports the charge of the sets anew, so it shows
// what the budget must have had before.
func TestChangeWithoutRoom(t *testing.T) {
	n := testAt(0, 2)
	for _, tc := range []struct {
		name string
		step func(*change.Step) error
	}{
		{"the size becomes 0", func(s *change.Step) error { return s.Resize(n, 0) }},
		{"the file is removed", func(s *change.Step) error { return s.Free(n, inode.Root) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fs := testNew(t, testMiB, testFile{n: n})
			fs.do(Call{}, testWrite(n, 0, testMiB))
			before := fs.live()

			need := fs.p.sets.NewNeed()
			err := fs.p.sets.Look(context.Background(), need, 0, tc.step)
			charge := need.Charge()
			need.Drop()
			if err != nil || charge != 0 {
				t.Fatalf("Look without room = %v with a Charge of %d, want nil and 0, or the case shows nothing", err, charge)
			}

			fs.takeRest()
			step, notes := fs.noting(tc.step)
			fs.do(Call{}, step)
			testWantRequests(t, notes)
			live := fs.live()
			if live > before-testMiB {
				t.Errorf("the budget has %d for the live set, and %d before a chunk of 1 MiB went, want at least 1 MiB less (ADR 0068 §13)", live, before)
			}
			if fs.p.sets.Seal() == nil {
				t.Fatal("Seal = nil, want the sealed set (ADR 0068 §13)")
			}
			if _, sealed, _ := fs.p.budget.Amounts(); sealed != live {
				t.Errorf("the budget had %d for the live set, and the seal reports %d for the same set, want the same (ADR 0068 §13)", live, sealed)
			}
		})
	}
}

// TestManyCalls covers ADR 0068 §2, §3 and §8 under the race detector: many calls of all kinds at once.
// No change is lost, and no room.
func TestManyCalls(t *testing.T) {
	const (
		seed    = 68
		workers = 16
		rounds  = 25
	)
	files := slices.Concat(testFiles(1, 0, 4), testFiles(2, 0, 4), testFiles(3, 0, 4))
	fs := testNew(t, testMiB, files...)
	a, b, x := fs.testFamily()
	added := make([]atomic.Uint64, len(files))
	var moves atomic.Int64
	wrong := make(chan string, 1)
	report := func(format string, args ...any) {
		select {
		case wrong <- fmt.Sprintf(format, args...):
		default:
		}
	}
	canceled, cancel := context.WithCancel(context.Background())
	cancel()

	work := func(rng *rand.Rand, name string, isFirst bool) {
		i := rng.IntN(len(files))
		n := files[i].n
		var step func(*change.Step) error
		ctx, want, isMove := context.Background(), error(nil), false
		var made inode.Number
		kind := rng.IntN(6)
		if isFirst {
			kind = 6
		}
		switch kind {
		case 0, 1:
			step = func(s *change.Step) error {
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
		case 2:
			step = testWrite(n, uint64(rng.IntN(900)), 50)
		case 3:
			isMove = true
			step = testMove(x, "x", func(parent inode.Number) inode.Number { return a + b - parent }, testYes)
		case 4:
			step, want = testRead(n, testErrOwn), testErrOwn
		case 5:
			ctx, step, want = canceled, testChmod(n), context.Canceled
		case 6:
			step = testCreate(inode.Root, name, testFileRecord(), &made, nil)
		}
		pass, err := fs.p.Enter(ctx, Call{Room: []int64{0, 0, 4096, testMiB}[rng.IntN(4)], Bulk: rng.IntN(3) == 0})
		if err == nil {
			defer pass.End()
			if isMove {
				pass.LockMoves()
			}
			_, err = pass.Step(step)
		}
		if !errors.Is(err, want) {
			report("a call of kind %d = %v, want %v", kind, err, want)
			return
		}
		if err == nil && kind <= 1 {
			added[i].Add(1)
		}
		if err == nil && isMove {
			moves.Add(1)
		}
	}

	var wg sync.WaitGroup
	for w := range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rng := rand.New(rand.NewPCG(seed, uint64(w)))
			for round := range rounds {
				work(rng, fmt.Sprintf("file %d", w), round == 0)
			}
		}()
	}
	ended := make(chan struct{}, 1)
	go func() {
		wg.Wait()
		ended <- struct{}{}
	}()
	testGet(t, "all calls end", ended)
	select {
	case s := <-wrong:
		t.Fatalf("seed %d: %s (ADR 0068 §13)", seed, s)
	default:
	}

	fs.wantRooms("after all calls", 0)
	if live := fs.live(); live >= testFirst {
		t.Errorf("seed %d: the live set pays %d, want less than 2 MiB, or calls could wait for ever", seed, live)
	}
	first := uint64(testFileRecord().UID)
	for i, file := range files {
		v := fs.p.Sets().ViewObject(file.n)
		if want := added[i].Load(); want > 0 && (!v.HasRecord || uint64(v.Record.UID) != first+want) {
			t.Errorf("seed %d: file %d has the UID %d after %d steps that added 1 to %d (ADR 0068 §2)", seed, file.n, v.Record.UID, want, first)
		}
	}
	want := a
	if moves.Load()%2 == 1 {
		want = b
	}
	fs.wantParent(x, want)
	t.Logf("seed %d: %d moves, %d wake-ups, a charge of %d", seed, moves.Load(), fs.wakes.Load(), fs.live())
}
