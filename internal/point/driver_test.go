package point

// Tests of New and of the driver, part P6c of ADR 0068, stage 4: what starts a point, the pauses, the doubts, and the end of a
// mount while a point runs. stop_test.go has Stop.
//
// Spec: ADR 0068 §5 (what can fail), §9, §10 and §13 (What the contract of part P6c settles). Every test also ends with Stop, and
// with the checks of testDriven.finish and testFS.finish.
//
//   - testDriven is the Store of a mount with a driver. It is a testScript that allows every method and notes each call.
//   - testPlan is what its methods do. testDriven.set changes it, also while a point runs.
//   - testHeldPoint is a point that is held at one moment.
//
// The clock moves only by testClock.set. Before that, a test waits until the timer that it wants to end was asked for.

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"strata/internal/block"
	"strata/internal/change"
	"strata/internal/inode"
	"strata/internal/tree"
	"strata/internal/vfs"
	"strata/internal/volume"
)

// The methods of a Store that no point calls.
const (
	testMethodRefresh = "Refresh"
	testMethodQuiet   = "Quiet"
	testMethodClose   = "Close"
)

// What the driver logs (ADR 0068 §13).
const (
	testNotStoredLine = "a consistency point was not stored; its changes stay, and it is tried again"
	testInDoubtLine   = "a consistency point is in doubt; its changes stay until a read of fsinfo decides"
	testLateLine      = "a consistency point has run for 30 s; new calls that would wait for one are held"
	testAgainLine     = "a consistency point is stored again"
)

// testPlan is what the methods of a testDriven do. Each function runs first in its method. If it gives an error, the method gives
// that and does nothing. name runs in each Name of a block, and so inside build.
type testPlan struct {
	put, swap      func(ctx context.Context) (Report, error)
	settle, closes func(ctx context.Context) error
	refresh        func(ctx context.Context) (bool, error)
	name           func(r block.Ref)
}

// testDrivenCall is one call of a testDriven.
type testDrivenCall struct {
	method string
	ctx    context.Context // nil for Quiet
	isBack bool            // it has returned
}

// testDriven is the Store of a mount with a driver.
type testDriven struct {
	t      *testing.T
	fs     *testFS
	script *testScript

	lock      sync.Mutex
	plan      testPlan
	listener  Listener
	watches   int
	calls     []testDrivenCall // all but Durable and Watch
	wrong     []string         // what breaks the contract of a Store
	isClosed  bool             // Close was called
	isStopped bool             // Stop was called
}

var _ Store = (*testDriven)(nil)

// testNewDriven makes the Store of fs, which must not be open. start comes next.
func testNewDriven(t *testing.T, fs *testFS) *testDriven {
	d := &testDriven{t: t, fs: fs, script: &testScript{testStore: fs.store, t: t, fs: fs}}
	d.script.onPut = func(ctx context.Context) (Report, error) {
		if f := d.now().put; f != nil {
			return f(ctx)
		}
		return Report{}, nil
	}
	d.script.onSwap = func(ctx context.Context) (Report, error) {
		if f := d.now().swap; f != nil {
			return f(ctx)
		}
		return Report{}, nil
	}
	d.script.onSettle = func(ctx context.Context) error {
		if f := d.now().settle; f != nil {
			return f(ctx)
		}
		return nil
	}
	fs.blocks.onName = func(r block.Ref) {
		if f := d.now().name; f != nil {
			f(r)
		}
	}
	return d
}

// start calls New. edit is nil for none. The end of the test stops the points if the test has not.
func (d *testDriven) start(edit func(c *Config)) {
	d.t.Helper()
	c := d.fs.config()
	c.Store = d
	if edit != nil {
		edit(&c)
	}
	p, err := New(c)
	if err != nil || p == nil {
		d.t.Fatalf("New = %p, %v, want Points and nil (ADR 0068 §13)", p, err)
	}
	d.fs.p = p
	d.t.Cleanup(d.finish)
}

// testDriver is a mount with a driver over these objects: an empty file at testAt(0, 2) and at testAt(0, 4), and one with 3 chunks
// at testAt(0, 3).
func testDriver(t *testing.T) (*testFS, *testDriven) {
	t.Helper()
	fs := testStocked(t, testSlot, testFile{n: testAt(0, 2)}, testFile{n: testAt(0, 3), chunks: 3}, testFile{n: testAt(0, 4)})
	d := testNewDriven(t, fs)
	d.start(nil)
	return fs, d
}

// finish stops the points, and checks how the Store was called.
func (d *testDriven) finish() {
	d.lock.Lock()
	isStopped := d.isStopped
	d.lock.Unlock()
	if d.t.Failed() {
		if !isStopped {
			go d.fs.p.Stop(testEndedContext())
		}
		return
	}
	if !isStopped {
		d.fs.wantNoLine("at the end of the test")
		d.set(func(p *testPlan) { *p = testPlan{} })
		isWritable := d.fs.p.mode.State() == mountWritable
		if err := d.stop(context.Background()); err != nil && isWritable {
			d.t.Errorf("Stop at the end of the test = %v, want nil (ADR 0068 §13)", err)
		}
		d.fs.log.take()
	}
	quiets, closes := 0, 0
	for _, method := range d.made() {
		switch method {
		case testMethodQuiet:
			quiets++
		case testMethodClose:
			closes++
		}
	}
	if quiets != 1 || closes != 1 {
		d.t.Errorf("Quiet was called %d times, and Close %d times, want each once (ADR 0068 §13)", quiets, closes)
	}
	d.lock.Lock()
	defer d.lock.Unlock()
	for _, what := range d.wrong {
		d.t.Errorf("%s (ADR 0068 §13 and §15)", what)
	}
}

// set changes the plan. A call that runs already does not see it.
func (d *testDriven) set(edit func(p *testPlan)) {
	d.lock.Lock()
	defer d.lock.Unlock()
	edit(&d.plan)
}

func (d *testDriven) now() testPlan {
	d.lock.Lock()
	defer d.lock.Unlock()
	return d.plan
}

// begins notes a call, and gives what notes its return.
func (d *testDriven) begins(method string, ctx context.Context) (ends func()) {
	d.lock.Lock()
	defer d.lock.Unlock()
	if d.isClosed {
		d.wrong = append(d.wrong, method+" was called after Close")
	}
	for _, c := range d.calls {
		if !c.isBack && method != testMethodQuiet && c.method != testMethodQuiet {
			d.wrong = append(d.wrong, method+" was called while "+c.method+" ran")
		}
	}
	if method == testMethodClose {
		d.isClosed = true
	}
	i := len(d.calls)
	d.calls = append(d.calls, testDrivenCall{method: method, ctx: ctx})
	return func() {
		d.lock.Lock()
		defer d.lock.Unlock()
		d.calls[i].isBack = true
	}
}

func (d *testDriven) Durable() (inode.FileRecord, uint64) {
	d.lock.Lock()
	if d.isClosed {
		d.wrong = append(d.wrong, "Durable was called after Close")
	}
	d.lock.Unlock()
	return d.script.Durable()
}

func (d *testDriven) Put(ctx context.Context, blocks []tree.Block) (Report, error) {
	defer d.begins(testMethodPut, ctx)()
	return d.script.Put(ctx, blocks)
}

func (d *testDriven) Swap(ctx context.Context, root inode.FileRecord, counter uint64) (Report, error) {
	defer d.begins(testMethodSwap, ctx)()
	return d.script.Swap(ctx, root, counter)
}

func (d *testDriven) Settle(ctx context.Context) error {
	defer d.begins(testMethodSettle, ctx)()
	return d.script.Settle(ctx)
}

func (d *testDriven) Refresh(ctx context.Context) (bool, error) {
	defer d.begins(testMethodRefresh, ctx)()
	if f := d.now().refresh; f != nil {
		return f(ctx)
	}
	return false, nil
}

func (d *testDriven) Watch(l Listener) {
	d.lock.Lock()
	defer d.lock.Unlock()
	if len(d.calls) > 0 {
		d.wrong = append(d.wrong, "Watch was called after "+d.calls[0].method)
	}
	d.watches++
	d.listener = l
}

func (d *testDriven) Quiet() { d.begins(testMethodQuiet, nil)() }

func (d *testDriven) Close(ctx context.Context) error {
	defer d.begins(testMethodClose, ctx)()
	if f := d.now().closes; f != nil {
		return f(ctx)
	}
	return nil
}

// lastSwap is the last call of Swap.
func (d *testDriven) lastSwap() testStoreCall {
	d.script.mu.Lock()
	defer d.script.mu.Unlock()
	for _, c := range slices.Backward(d.script.calls) {
		if c.method == testMethodSwap {
			return c
		}
	}
	return testStoreCall{}
}

// lands makes the last Swap take effect. Only a method of the Store calls it.
func (d *testDriven) lands() {
	c := d.lastSwap()
	d.fs.store.root, d.fs.store.counter = c.root, c.change
}

// made is the methods that were called, without Durable and Watch.
func (d *testDriven) made() []string {
	d.lock.Lock()
	defer d.lock.Unlock()
	var methods []string
	for _, c := range d.calls {
		methods = append(methods, c.method)
	}
	return methods
}

// wantMade checks all calls so far.
func (d *testDriven) wantMade(when string, want ...string) {
	d.t.Helper()
	if got := d.made(); !slices.Equal(got, want) {
		d.t.Fatalf("the Store got the calls %v %s, want %v (ADR 0068 §13)", got, when, want)
	}
}

// lastCtx is the ctx of the last call.
func (d *testDriven) lastCtx() context.Context {
	d.lock.Lock()
	defer d.lock.Unlock()
	return d.calls[len(d.calls)-1].ctx
}

// isRunning says whether a call has not returned.
func (d *testDriven) isRunning() bool {
	d.lock.Lock()
	defer d.lock.Unlock()
	return slices.ContainsFunc(d.calls, func(c testDrivenCall) bool { return !c.isBack })
}

// ended is one Ended of the Listener that New gave.
func (d *testDriven) ended(err error) {
	d.t.Helper()
	d.lock.Lock()
	l := d.listener
	d.lock.Unlock()
	if l == nil {
		d.t.Fatal("New gave no Listener to Watch (ADR 0068 §13)")
	}
	d.fs.inTime("Ended", func() { l.Ended(err) })
}

// begin starts a whole call that waits for its point: Enter, Step, End and Wait.
func (d *testDriven) begin(ctx context.Context, step func(*change.Step) error) <-chan error {
	p, done := d.fs.p, make(chan error, 1)
	call := func() error {
		pass, err := p.Enter(ctx, Call{Waits: true})
		if err != nil {
			return err
		}
		ticket, err := pass.Step(step)
		pass.End()
		if err != nil {
			return err
		}
		return p.Wait(ctx, ticket)
	}
	go func() { done <- call() }()
	return done
}

// wantAnswer waits for a call that must get nil.
func (d *testDriven) wantAnswer(what string, done <-chan error) {
	d.t.Helper()
	if err := testGet(d.t, what+" returns", done); err != nil {
		d.t.Fatalf("%s = %v, want nil (ADR 0068 §13)", what, err)
	}
}

// changes is a call that nobody waits for. It adds 1 to the UID of the file at testAt(0, 2).
func (d *testDriven) changes() {
	d.t.Helper()
	d.fs.do(Call{}, testAddUser(testAt(0, 2)))
}

// beginStop starts a Stop on its own goroutine.
func (d *testDriven) beginStop(ctx context.Context) <-chan error {
	d.lock.Lock()
	d.isStopped = true
	d.lock.Unlock()
	done := make(chan error, 1)
	go func() { done <- d.fs.p.Stop(ctx) }()
	return done
}

func (d *testDriven) stop(ctx context.Context) error {
	d.t.Helper()
	return testGet(d.t, "Stop returns", d.beginStop(ctx))
}

// stops is a Stop that must give nil.
func (d *testDriven) stops() {
	d.t.Helper()
	if err := d.stop(context.Background()); err != nil {
		d.t.Errorf("Stop = %v, want nil (ADR 0068 §13)", err)
	}
}

// at moves the clock to so many seconds.
func (d *testDriven) at(seconds int) { d.fs.clock.set(time.Duration(seconds) * time.Second) }

// untilTimers waits until so many timers were asked for.
func (d *testDriven) untilTimers(when string, count int) {
	d.t.Helper()
	testUntil(d.t, fmt.Sprintf("%d timers were asked for %s", count, when), func() bool { return len(d.fs.clock.timersAsked()) >= count })
}

// wantTimers waits for the last of these timers, in seconds, and checks all that were asked for.
func (d *testDriven) wantTimers(when string, want ...int) {
	d.t.Helper()
	deadline := time.Now().Add(testLimit)
	for len(d.fs.clock.timersAsked()) < len(want) && time.Now().Before(deadline) {
		runtime.Gosched()
	}
	var got []int
	for _, asked := range d.fs.clock.timersAsked() {
		got = append(got, int(asked/time.Second))
	}
	if !slices.Equal(got, want) {
		d.t.Fatalf("the timers asked for %s are %v s, want %v (ADR 0068 §13)", when, got, want)
	}
}

// idle waits until every change is stored and the driver has nothing to do.
func (d *testDriven) idle(when string) {
	d.t.Helper()
	testUntil(d.t, "every change is stored "+when+" (ADR 0068 §13)", func() bool {
		return !d.isRunning() && d.fs.counts() == [2]int{} && d.fs.phaseNow() == phaseIdle && d.fs.p.health.State() == healthAnswering
	})
}

// count is how many lines nobody has taken.
func (l *testLog) count() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.lines)
}

// untilLine waits for a line of the log.
func (d *testDriven) untilLine(when string) {
	d.t.Helper()
	testUntil(d.t, "a line is logged "+when+" (ADR 0068 §13)", func() bool { return d.fs.log.count() > 0 })
}

// wantWarn waits for the Warn of a try that stored nothing. It must be the only line.
func (d *testDriven) wantWarn(when, message string, set, failures int, err error) {
	d.t.Helper()
	d.untilLine(when)
	line := d.fs.wantLine(when, slog.LevelWarn, message, "set", "failures", "err")
	if line.attrs["set"] != fmt.Sprint(set) || line.attrs["failures"] != fmt.Sprint(failures) || !strings.Contains(line.attrs["err"], err.Error()) {
		d.t.Fatalf("the line %s has the attributes %v, want the set %d, %d failures and the err %q (ADR 0068 §13)", when, line.attrs, set, failures, err)
	}
}

// wantWentBack waits for the Warn of the first point, whose doubt ended without it. That is the second failure.
func (d *testDriven) wantWentBack(when string) {
	d.t.Helper()
	d.untilLine(when)
	line := d.fs.wantLine(when, slog.LevelWarn, testNotStoredLine, "set", "failures", "err")
	if line.attrs["set"] != "1" || line.attrs["failures"] != "2" {
		d.t.Fatalf("the line %s has the attributes %v, want the set 1 and 2 failures (ADR 0068 §13)", when, line.attrs)
	}
}

// wantAgain waits for the Info of a point that is stored after failures. It must be the only line.
func (d *testDriven) wantAgain(when string, set, failures int) {
	d.t.Helper()
	d.untilLine(when)
	line := d.fs.wantLine(when, slog.LevelInfo, testAgainLine, "set", "failures")
	if line.attrs["set"] != fmt.Sprint(set) || line.attrs["failures"] != fmt.Sprint(failures) {
		d.t.Fatalf("the line %s has the attributes %v, want the set %d and %d failures (ADR 0068 §13)", when, line.attrs, set, failures)
	}
}

// wantEnded waits for the line of the end of the mount, and checks the mode.
func (d *testDriven) wantEnded(when string, mode mountMode, err error) {
	d.t.Helper()
	d.untilLine(when)
	name := "Halted"
	if mode == mountDiverged {
		name = "Diverged"
	}
	d.fs.wantMountLine(when, name, err)
	if got, phase := d.fs.p.mode.State(), d.fs.phaseNow(); got != mode || phase != phaseStopped {
		d.t.Errorf("the mount is %v and %v %s, want %v and Stopped (ADR 0068 §10)", got, phase, when, mode)
	}
}

// wantUsers checks that a read of the mount shows so many changes of d.changes. The sets must have one of them.
func (d *testDriven) wantUsers(when string, added int) {
	d.t.Helper()
	v := d.fs.p.Sets().ViewObject(testAt(0, 2))
	if want := int(testFileRecord().UID) + added; !v.HasRecord || int(v.Record.UID) != want {
		d.t.Errorf("a read shows the UID %d %s, and that the sets have the record: %v. Want %d and true (ADR 0068 §9)", v.Record.UID, when, v.HasRecord, want)
	}
}

// wantStoredUsers checks that the stored root has so many changes of d.changes. No point may run.
func (d *testDriven) wantStoredUsers(when string, added int) {
	d.t.Helper()
	r, ok := d.fs.record(testAt(0, 2))
	if want := int(testFileRecord().UID) + added; !ok || int(r.UID) != want {
		d.t.Errorf("the stored root has the UID %d %s, want %d, each change one time (ADR 0068 §5)", r.UID, when, want)
	}
}

// testRefuses is a Put that fails.
func testRefuses(context.Context) (Report, error) { return Report{}, testErrStore }

// testSettleDoubt is a Settle that decides nothing.
func testSettleDoubt(context.Context) error { return volume.ErrInDoubt }

// TestNewOfADriver covers ADR 0068 §13: New calls Watch once and makes no request. It asks for the interval and then for the 60 s
// of Refresh, before it returns. After an error it has called neither.
func TestNewOfADriver(t *testing.T) {
	for _, tc := range []struct {
		name            string
		interval, first time.Duration
	}{
		{"0 is 5 s", 0, 5 * time.Second},
		{"another interval", 7 * time.Second, 7 * time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fs := testStocked(t, testSlot)
			d := testNewDriven(t, fs)
			d.start(func(c *Config) { c.Interval = tc.interval })
			if asked, want := fs.clock.timersAsked(), []time.Duration{tc.first, time.Minute}; !slices.Equal(asked, want) {
				t.Errorf("New asks for the timers %v, want %v (ADR 0068 §13)", asked, want)
			}
			time.Sleep(testPause)
			d.wantMade("after New")
			d.lock.Lock()
			watches := d.watches
			d.lock.Unlock()
			if watches != 1 {
				t.Errorf("New calls Watch %d times, want once (ADR 0068 §13)", watches)
			}
			fs.wantMachines("after New", mountWritable, phaseIdle, healthAnswering)
		})
	}
	for _, tc := range []struct {
		name string
		edit func(c *Config)
	}{
		{"an interval below 0", func(c *Config) { c.Interval = -1 }},
		{"a MaxDirty of 0", func(c *Config) { c.MaxDirty = 0 }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fs := testStocked(t, testSlot)
			d := testNewDriven(t, fs)
			c := fs.config()
			c.Store = d
			tc.edit(&c)
			if p, err := New(c); p != nil || !errors.Is(err, ErrInvalid) {
				t.Fatalf("New = %p, %v, want nil and ErrInvalid (ADR 0068 §13)", p, err)
			}
			if asked := fs.clock.timersAsked(); d.watches != 0 || len(asked) != 0 {
				t.Errorf("New calls Watch %d times and asks for the timers %v beside its error, want neither (ADR 0068 §13)", d.watches, asked)
			}
			d.wantMade("after an error of New")
		})
	}
}

// TestWaitStartsAPoint covers ADR 0068 §7 and §13: a call that waits for a point or for room starts one at once.
func TestWaitStartsAPoint(t *testing.T) {
	t.Run("a call that waits for its point", func(t *testing.T) {
		_, d := testDriver(t)
		d.wantAnswer("a call that waits", d.begin(context.Background(), testAddUser(testAt(0, 2))))
		d.wantMade("for a call that waits", testMethodPut, testMethodSwap)
		d.wantStoredUsers("after the answer", 1)
	})
	t.Run("a call that waits for room", func(t *testing.T) {
		fs, d := testDriver(t)
		d.changes()
		// This room needs an empty live set.
		fs.entered(fs.beginEnter(context.Background(), Call{Room: testLeast})).End()
		d.idle("for a call that waits for room")
		d.wantMade("for a call that waits for room", testMethodPut, testMethodSwap)
	})
}

// TestIntervalStartsAPoint covers ADR 0068 §13, When a point starts: a change that nobody waits for is stored at the end of the
// interval.
func TestIntervalStartsAPoint(t *testing.T) {
	fs, d := testDriver(t)
	d.changes()
	d.wantTimers("after a change", 5, 60, 30)
	fs.clock.set(5*time.Second - 1)
	time.Sleep(testPause)
	d.wantMade("just before the end of the interval")
	d.at(5)
	d.idle("at the end of the interval")
	d.wantMade("at the end of the interval", testMethodPut, testMethodSwap)
	d.wantTimers("in all", 5, 60, 30, 5, 30)
	d.wantStoredUsers("after the interval", 1)
}

// TestIntervalOverNothing covers ADR 0068 §13: an interval that ends over an empty live set begins again. A hint alone is no
// reason for a point.
func TestIntervalOverNothing(t *testing.T) {
	fs, d := testDriver(t)
	d.at(5)
	d.wantTimers("after an interval without a change", 5, 60, 5)
	d.at(7)
	d.changes()
	fs.p.wake()
	time.Sleep(testPause)
	d.wantMade("after a hint while no call waits")
	d.at(10)
	d.idle("at the end of the second interval")
	d.wantMade("at the end of the second interval", testMethodPut, testMethodSwap)
	d.wantTimers("in all", 5, 60, 5, 30, 5, 30)
}

// TestIntervalBeginsAtTheSeal covers ADR 0068 §13: the interval begins again at each seal.
func TestIntervalBeginsAtTheSeal(t *testing.T) {
	_, d := testDriver(t)
	d.at(3)
	d.wantAnswer("a call at 3 s", d.begin(context.Background(), testAddUser(testAt(0, 2))))
	d.idle("after a call at 3 s")
	d.changes()
	d.wantTimers("after the second change", 5, 60, 30, 120, 5, 30, 30)
	d.at(5)
	time.Sleep(testPause)
	d.wantMade("at 5 s, 2 s after the seal", testMethodPut, testMethodSwap)
	d.at(8)
	d.idle("5 s after the seal")
	d.wantMade("5 s after the seal", testMethodPut, testMethodSwap, testMethodPut, testMethodSwap)
	d.wantTimers("in all", 5, 60, 30, 120, 5, 30, 30, 5, 30)
	d.wantStoredUsers("after both points", 2)
}

// TestIntervalDuringAPoint covers ADR 0068 §13: if the interval ends while a point runs, the next one starts right after it.
func TestIntervalDuringAPoint(t *testing.T) {
	const interval = 4 // the number of the timer that the seal asks for
	fs, d := testDriver(t)
	gate := testNewGate(t, true)
	d.set(func(p *testPlan) {
		p.put = func(ctx context.Context) (Report, error) { return Report{}, gate.wait(ctx) }
	})
	done := d.begin(context.Background(), testAddUser(testAt(0, 2)))
	testUntil(t, "Put runs", func() bool { return gate.entered.Load() == 1 })
	d.changes()
	d.wantTimers("while Put runs", 5, 60, 30, 120, 5, 30, 30)
	d.at(5)
	testUntil(t, "the driver hears that the interval is over (ADR 0068 §13)", func() bool { return fs.clock.isTaken(interval) })
	d.wantMade("while Put runs", testMethodPut)
	gate.open()
	d.wantAnswer("the call of the first point", done)
	d.idle("after the first point, without another move of the clock")
	d.wantMade("after both points", testMethodPut, testMethodSwap, testMethodPut, testMethodSwap)
	d.wantTimers("in all", 5, 60, 30, 120, 5, 30, 30, 5, 30)
	d.wantStoredUsers("after both points", 2)
}

// TestCallsShareAPoint covers ADR 0068 §7 and §13 (#44): all calls that make their changes while a point runs share the next one.
func TestCallsShareAPoint(t *testing.T) {
	const count = 32
	fs := testStocked(t, testSlot, testFiles(0, 2, 1+count)...)
	d := testNewDriven(t, fs)
	d.start(nil)
	gate := testNewGate(t, true)
	d.set(func(p *testPlan) {
		p.put = func(ctx context.Context) (Report, error) { return Report{}, gate.wait(ctx) }
	})
	calls := []<-chan error{d.begin(context.Background(), testAddUser(testAt(0, 2)))}
	testUntil(t, "Put runs", func() bool { return gate.entered.Load() == 1 })
	for i := range uint64(count) {
		calls = append(calls, d.begin(context.Background(), testAddUser(testAt(0, 3+i))))
	}
	testUntil(t, "all 33 calls wait (ADR 0068 §13)", func() bool { return fs.p.callsWait() == 1+count })
	gate.open()
	for i, done := range calls {
		d.wantAnswer(fmt.Sprintf("call %d", i), done)
	}
	d.stops()
	d.wantMade("for 33 calls", testMethodPut, testMethodSwap, testMethodPut, testMethodSwap, testMethodQuiet, testMethodClose)
}

// TestPauses covers ADR 0068 §5 and §13, The pauses: how long the driver waits after each failure, with a call that waits and
// without one.
func TestPauses(t *testing.T) {
	t.Run("pauseAfter", func(t *testing.T) {
		for _, tc := range []struct {
			failures     int
			awaited, not time.Duration
		}{
			{1, time.Second, time.Second},
			{2, 2 * time.Second, 2 * time.Second},
			{3, 4 * time.Second, 4 * time.Second},
			{4, 5 * time.Second, 8 * time.Second},
			{5, 5 * time.Second, 16 * time.Second},
			{6, 5 * time.Second, 30 * time.Second},
			{7, 5 * time.Second, 30 * time.Second},
			{64, 5 * time.Second, 30 * time.Second},
			{math.MaxInt, 5 * time.Second, 30 * time.Second},
		} {
			if awaited, not := pauseAfter(tc.failures, true), pauseAfter(tc.failures, false); awaited != tc.awaited || not != tc.not {
				t.Errorf("pauseAfter(%d) = %v if a call waits and %v if not, want %v and %v (ADR 0068 §13)", tc.failures, awaited, not, tc.awaited, tc.not)
			}
		}
	})

	// tries moves the clock to just before the end of each pause, and then to its end. made is how many tries came before. It gives
	// the list of all timers.
	tries := func(fs *testFS, d *testDriven, list []int, made int, times, pauses []int) []int {
		fs.t.Helper()
		for i, at := range times {
			fs.clock.set(time.Duration(at)*time.Second - 1)
			time.Sleep(testPause)
			d.wantMade(fmt.Sprintf("just before %d s", at), slices.Repeat([]string{testMethodPut}, made)...)
			d.at(at)
			made++
			when := fmt.Sprintf("after the try at %d s", at)
			list = append(list, 5, 30, pauses[i])
			d.wantTimers(when, list...)
			d.wantMade(when, slices.Repeat([]string{testMethodPut}, made)...)
			d.wantWarn(when, testNotStoredLine, made, made, testErrStore)
		}
		return list
	}
	t.Run("no call waits", func(t *testing.T) {
		fs, d := testDriver(t)
		d.set(func(p *testPlan) { p.put = testRefuses })
		d.changes()
		list := tries(fs, d, []int{5, 60, 30}, 0, []int{5, 6, 8, 12, 20, 36}, []int{1, 2, 4, 8, 16, 30})
		fs.wantMachines("in a pause", mountWritable, phaseIdle, healthFailing)

		// No Refresh runs in a pause, and its timer begins again.
		d.at(60)
		list = append(list, 60)
		d.wantTimers("at 60 s, in a pause", list...)
		time.Sleep(testPause)
		d.wantMade("at 60 s, in a pause", slices.Repeat([]string{testMethodPut}, 6)...)
		tries(fs, d, list, 6, []int{66, 96}, []int{30, 30})
	})
	t.Run("a call waits", func(t *testing.T) {
		fs, d := testDriver(t)
		d.set(func(p *testPlan) { p.put = testRefuses })
		done := d.begin(context.Background(), testAddUser(testAt(0, 2)))
		list := []int{5, 60, 30, 120, 5, 30, 1}
		d.wantTimers("after the first try", list...)
		d.wantWarn("after the first try", testNotStoredLine, 1, 1, testErrStore)
		tries(fs, d, list, 1, []int{1, 3, 7, 12, 17}, []int{2, 4, 5, 5, 5})
		testStillWaits(fs, "a call whose point was not stored", 1, done)
	})
	t.Run("a call waits for room", func(t *testing.T) {
		fs, d := testDriver(t)
		d.set(func(p *testPlan) { p.put = testRefuses })
		d.changes()

		// Beside the room of the test, this call does not fit after a seal either.
		fs.take(testMiB)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		done := fs.beginEnter(ctx, Call{Room: testLeast})
		list := []int{5, 60, 30, 30, 5, 30, 1}
		d.wantTimers("after the first try", list...)
		d.wantWarn("after the first try", testNotStoredLine, 1, 1, testErrStore)
		tries(fs, d, list, 1, []int{1, 3, 7, 12, 17}, []int{2, 4, 5, 5, 5})
		fs.stillAsks("after six tries", done)
		fs.wantCallsWait("while one call waits for room", 0)
		cancel()
		e := testGet(t, "the call that waits for room returns", done)
		testWantError(t, "a call that waits for room, and whose caller has gone", e.err, vfs.ErrJukebox, context.Canceled)
	})
}

// TestRoomInThePause covers ADR 0068 §13, What follows a try: letGo runs after a point that was not stored too. So calls get room
// in the pause, and not only after the next stored point.
func TestRoomInThePause(t *testing.T) {
	fs, d := testDriver(t)
	d.set(func(p *testPlan) { p.put = testRefuses })
	d.changes()
	d.at(5)
	d.wantTimers("after the failure", 5, 60, 30, 5, 30, 1)
	d.wantWarn("after the failure", testNotStoredLine, 1, 1, testErrStore)
	fs.enter(Call{Room: 64 * testKiB}).End()
	fs.do(Call{Room: 512 * testKiB, Bulk: true}, testWrite(testAt(0, 3), 0, testSlot))
	d.wantMade("while calls get room in the pause", testMethodPut)
	fs.wantMachines("in the pause", mountWritable, phaseIdle, healthFailing)

	d.set(func(p *testPlan) { p.put = nil })
	d.at(6)
	d.wantAgain("after the pause", 2, 1)
	d.idle("after the pause")
	d.wantStoredUsers("after the pause", 1)
}

// TestFailuresBeginAgain covers ADR 0068 §13: after a stored point, the count of failures is 0 again.
func TestFailuresBeginAgain(t *testing.T) {
	_, d := testDriver(t)
	d.set(func(p *testPlan) { p.put = testRefuses })
	d.changes()
	d.at(5)
	d.wantTimers("after the first failure", 5, 60, 30, 5, 30, 1)
	d.wantWarn("after the first failure", testNotStoredLine, 1, 1, testErrStore)
	d.at(6)
	d.wantTimers("after the second failure", 5, 60, 30, 5, 30, 1, 5, 30, 2)
	d.wantWarn("after the second failure", testNotStoredLine, 2, 2, testErrStore)
	d.set(func(p *testPlan) { p.put = nil })
	d.at(8)
	d.wantAgain("after the stored point", 3, 2)
	d.idle("at the third try")

	d.set(func(p *testPlan) { p.put = testRefuses })
	d.changes()
	d.wantTimers("after another change", 5, 60, 30, 5, 30, 1, 5, 30, 2, 5, 30, 30)
	d.at(13)
	d.wantTimers("in all", 5, 60, 30, 5, 30, 1, 5, 30, 2, 5, 30, 30, 5, 30, 1)
	d.wantWarn("after a failure that follows a stored point", testNotStoredLine, 4, 1, testErrStore)
	d.wantMade("in all", testMethodPut, testMethodPut, testMethodPut, testMethodSwap, testMethodPut)
}

// TestPauseGetsShorter covers ADR 0068 §13: if a call begins to wait in a long pause, that ends 5 s after it began, or at once.
func TestPauseGetsShorter(t *testing.T) {
	for _, called := range []int{23, 27} {
		t.Run(fmt.Sprintf("a call at %d s", called), func(t *testing.T) {
			fs, d := testDriver(t)
			d.set(func(p *testPlan) { p.put = testRefuses })
			d.changes()
			list, pauses := []int{5, 60, 30}, []int{1, 2, 4, 8, 16}
			for i, at := range []int{5, 6, 8, 12, 20} {
				d.at(at)
				when := fmt.Sprintf("after the try at %d s", at)
				list = append(list, 5, 30, pauses[i])
				d.wantTimers(when, list...)
				d.wantWarn(when, testNotStoredLine, i+1, i+1, testErrStore)
			}
			d.at(called)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			done := fs.beginEnter(ctx, Call{Waits: true})
			list = append(list, 30)
			if called == 23 {
				list = append(list, 2)
				d.wantTimers("after a call at 23 s", list...)
				time.Sleep(testPause)
				d.wantMade("before 25 s", slices.Repeat([]string{testMethodPut}, 5)...)
				d.at(25)
			}
			list = append(list, 5, 30, 5)
			d.wantTimers("after the try that came sooner", list...)
			d.wantMade("after the try that came sooner", slices.Repeat([]string{testMethodPut}, 6)...)
			d.wantWarn("after the try that came sooner", testNotStoredLine, 6, 6, testErrStore)
			testStillWaits(fs, "an Enter that is held", 1, done)
			cancel()
			e := testGet(t, "the held Enter returns", done)
			testWantError(t, "a held Enter whose caller has gone", e.err, vfs.ErrJukebox, context.Canceled)
		})
	}
}

// TestDoubtEndsStored covers ADR 0068 §5 and §13: after a doubt, only Settle is called, with the pauses of the failures, until it
// ends. Then the point is stored.
func TestDoubtEndsStored(t *testing.T) {
	fs, d := testDriver(t)
	wantAlive := func(ctx context.Context) {
		if err := ctx.Err(); err != nil {
			t.Errorf("Settle gets a ctx that has ended with %v, want a new one (ADR 0068 §13)", err)
		}
	}
	d.set(func(p *testPlan) {
		p.swap = testDoubt
		p.settle = func(ctx context.Context) error {
			wantAlive(ctx)
			return volume.ErrInDoubt
		}
	})
	done := d.begin(context.Background(), testAddUser(testAt(0, 2)))
	d.wantTimers("after the doubt", 5, 60, 30, 120, 5, 30, 1)
	d.wantWarn("after the doubt", testInDoubtLine, 1, 1, volume.ErrInDoubt)
	fs.wantMachines("in the doubt", mountWritable, phaseDoubt, healthFailing)
	d.at(1)
	d.wantTimers("after the first Settle", 5, 60, 30, 120, 5, 30, 1, 2)
	d.at(3)
	d.wantTimers("after the second Settle", 5, 60, 30, 120, 5, 30, 1, 2, 4)
	d.at(5)
	d.wantTimers("after the interval, over an empty live set", 5, 60, 30, 120, 5, 30, 1, 2, 4, 5)
	d.wantMade("before the last Settle", testMethodPut, testMethodSwap, testMethodSettle, testMethodSettle)
	fs.wantNoLine("after a Settle that decides nothing")
	testStillWaits(fs, "a call whose point is in doubt", 1, done)
	d.set(func(p *testPlan) {
		p.settle = func(ctx context.Context) error {
			wantAlive(ctx)
			d.lands()
			return nil
		}
	})
	d.at(7)
	d.wantAnswer("the call whose point was in doubt", done)
	d.wantAgain("after the doubt has ended", 1, 3)
	d.idle("after the doubt has ended")
	d.wantMade("in all", testMethodPut, testMethodSwap, testMethodSettle, testMethodSettle, testMethodSettle)
	d.wantTimers("in all", 5, 60, 30, 120, 5, 30, 1, 2, 4, 5)
	d.wantStoredUsers("after the doubt", 1)
}

// TestDoubtEndsNotStored covers ADR 0068 §5 and §13: if Durable does not have both values of the point after a doubt, its set goes
// back, and the next point has every change one time. The view stays on the old root until then.
func TestDoubtEndsNotStored(t *testing.T) {
	for _, isRoot := range []bool{false, true} {
		t.Run(fmt.Sprintf("Durable has the root of the point and another counter: %v", isRoot), func(t *testing.T) {
			fs, d := testDriver(t)
			root := fs.store.root
			d.set(func(p *testPlan) {
				p.swap = testDoubt
				p.settle = func(context.Context) error {
					if isRoot {
						c := d.lastSwap()
						fs.store.root, fs.store.counter = c.root, c.change+1
					}
					return nil
				}
			})
			done := d.begin(context.Background(), testAddUser(testAt(0, 2)))
			d.wantTimers("after the doubt", 5, 60, 30, 120, 5, 30, 1)
			d.wantWarn("after the doubt", testInDoubtLine, 1, 1, volume.ErrInDoubt)
			d.set(func(p *testPlan) { p.swap = nil })
			d.at(1)
			d.wantTimers("after the doubt has ended", 5, 60, 30, 120, 5, 30, 1, 2)
			d.wantWentBack("after the doubt has ended")
			fs.wantMachines("after the doubt has ended", mountWritable, phaseIdle, healthFailing)
			if got := fs.p.Sets().ViewObject(testAt(0, 2)).Root; got != root {
				t.Errorf("a view reads below the root %+v after the doubt, want still %+v (ADR 0068 §5)", got, root)
			}
			d.wantUsers("after the doubt has ended", 1)
			testStillWaits(fs, "a call whose set went back", 1, done)
			d.at(3)
			d.wantAnswer("the call whose set went back", done)
			d.wantAgain("after the next point", 2, 2)
			d.idle("after the next point")
			d.wantMade("in all", testMethodPut, testMethodSwap, testMethodSettle, testMethodPut, testMethodSwap)
			d.wantTimers("in all", 5, 60, 30, 120, 5, 30, 1, 2, 5, 30)
			d.wantStoredUsers("after the next point", 1)
		})
	}
}

// TestLatePoint covers ADR 0068 §9 and §13: a point that has run for 30 s makes the store Failing, with one Info, and goes on. A
// settle is no such point.
func TestLatePoint(t *testing.T) {
	t.Run("a Put that is held", func(t *testing.T) {
		fs, d := testDriver(t)
		gate := testNewGate(t, false)
		d.set(func(p *testPlan) {
			p.put = func(ctx context.Context) (Report, error) { return Report{}, gate.wait(ctx) }
		})
		done := d.begin(context.Background(), testAddUser(testAt(0, 2)))
		testUntil(t, "Put runs", func() bool { return gate.entered.Load() == 1 })
		timers := len(fs.clock.timersAsked())
		d.at(5)
		d.untilTimers("after the interval, over an empty live set", timers+1)
		fs.wantMachines("before 30 s", mountWritable, phaseStoring, healthAnswering)
		d.at(30)
		d.untilLine("at 30 s")
		if line := fs.wantLine("at 30 s", slog.LevelInfo, testLateLine, "set"); line.attrs["set"] != "1" {
			t.Errorf("the line of a late point has the set %q, want 1 (ADR 0068 §13)", line.attrs["set"])
		}
		testUntil(t, "the store is Failing after 30 s (ADR 0068 §9)", func() bool { return fs.p.health.State() == healthFailing })
		d.wantMade("while the late point runs", testMethodPut)
		if gate.cut.Load() != 0 {
			t.Error("the ctx of a late Put has ended, want the point to go on (ADR 0068 §13)")
		}
		gate.open()
		d.wantAnswer("the call of the late point", done)
		d.idle("after the late point")
		d.stops()
		fs.wantNoLine("after a late point, which did not fail")
	})
	t.Run("a Settle that is held", func(t *testing.T) {
		fs, d := testDriver(t)
		h := d.reaches(testInDeafSettle)
		timers := len(fs.clock.timersAsked())
		d.at(5)
		d.untilTimers("after the interval, over an empty live set", timers+1)
		d.at(30)
		d.untilTimers("after the second interval", timers+2)
		time.Sleep(testPause)
		fs.wantNoLine("while a Settle has run for 29 s")
		h.open()
		d.wantAnswer("the call whose point was in doubt", h.done)
		d.wantAgain("after the doubt", 1, 1)
		d.stops()
		fs.wantNoLine("after the doubt")
	})
}

// TestCallerIsNotThePoint covers ADR 0068 §13: the ctx of a try comes from no call, so a caller that goes does not cut the point.
func TestCallerIsNotThePoint(t *testing.T) {
	_, d := testDriver(t)
	gate := testNewGate(t, false)
	d.set(func(p *testPlan) {
		p.put = func(ctx context.Context) (Report, error) { return Report{}, gate.wait(ctx) }
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := d.begin(ctx, testAddUser(testAt(0, 2)))
	testUntil(t, "Put runs", func() bool { return gate.entered.Load() == 1 })
	cancel()
	testWantError(t, "a call whose caller has gone", testGet(t, "the call returns", done), vfs.ErrIO, context.Canceled)
	time.Sleep(testPause)
	if err := d.lastCtx().Err(); err != nil || gate.cut.Load() != 0 {
		t.Errorf("the ctx of Put has ended with %v after the caller has gone, want it alive (ADR 0068 §13)", err)
	}
	gate.open()
	d.idle("after the caller has gone")
	d.wantMade("after the caller has gone", testMethodPut, testMethodSwap)
	d.wantStoredUsers("after the caller has gone", 1)
}

// The moments at which a point can be held. A deaf method does not hear the end of its ctx, and gives nil when it is let go.
const (
	testInBuild      = "inside build"
	testInPut        = "in a Put"
	testInDeafPut    = "in a deaf Put"
	testInDeafSwap   = "in a deaf Swap"
	testInPause      = "in the pause of a doubt"
	testInDeafSettle = "in a deaf Settle"
)

// testMadeAt is the calls of the Store up to a moment.
func testMadeAt(moment string) []string {
	switch moment {
	case testInBuild:
		return nil
	case testInPut, testInDeafPut:
		return []string{testMethodPut}
	case testInDeafSettle:
		return []string{testMethodPut, testMethodSwap, testMethodSettle}
	}
	return []string{testMethodPut, testMethodSwap}
}

// testHeldPoint is a point that is held at a moment. done is of the call that waits for it, which made one change of d.changes.
// open lets the point go on.
type testHeldPoint struct {
	done <-chan error
	open func()
}

// reaches brings the first point to a moment. The clock is at 0 then, or at 1 s in a Settle. A Settle that is let go gives nil,
// and the Swap before it has taken effect.
func (d *testDriven) reaches(moment string) testHeldPoint {
	d.t.Helper()
	gate := testNewGate(d.t, moment != testInPut)
	holds := func(ctx context.Context) (Report, error) { return Report{}, gate.wait(ctx) }
	isDoubt := moment == testInPause || moment == testInDeafSettle
	d.set(func(p *testPlan) {
		switch moment {
		case testInBuild:
			p.name = func(block.Ref) { gate.wait(context.Background()) }
		case testInPut, testInDeafPut:
			p.put = holds
		case testInDeafSwap:
			p.swap = holds
		default:
			p.swap = testDoubt
			p.settle = func(ctx context.Context) error {
				err := gate.wait(ctx)
				d.lands()
				return err
			}
		}
	})
	h := testHeldPoint{done: d.begin(context.Background(), testAddUser(testAt(0, 2))), open: gate.open}
	if isDoubt {
		d.wantTimers("after a doubt", 5, 60, 30, 120, 5, 30, 1)
		d.wantWarn("after a doubt", testInDoubtLine, 1, 1, volume.ErrInDoubt)
	}
	if moment == testInDeafSettle {
		d.at(1)
	}
	if moment != testInPause {
		testUntil(d.t, "the point is held "+moment, func() bool { return gate.entered.Load() > 0 })
	}
	d.wantMade("up to the moment "+moment, testMadeAt(moment)...)
	return h
}

// TestEndDuringAPoint covers ADR 0068 §10, §13 and §14, test 7: Ended comes at each moment of a point, two times. The first one
// counts. The point is given up, and nothing that its running call gives has an effect.
func TestEndDuringAPoint(t *testing.T) {
	diverged := fmt.Errorf("another writer, says the Store: %w", volume.ErrDiverged)
	for _, moment := range []string{testInBuild, testInPut, testInDeafPut, testInDeafSwap, testInPause, testInDeafSettle} {
		for _, isDivergedFirst := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s, a divergence first: %v", moment, isDivergedFirst), func(t *testing.T) {
				fs, d := testDriver(t)
				h := d.reaches(moment)
				d.changes()
				counts, root := fs.counts(), fs.p.Sets().ViewObject(testAt(0, 2)).Root
				if counts[0] == 0 || counts[1] == 0 {
					t.Fatalf("the sets have %v changes, and the test needs some in both", counts)
				}
				first, second, mode := diverged, testErrFault, mountDiverged
				if !isDivergedFirst {
					first, second, mode = testErrFault, diverged, mountHalted
				}
				d.ended(first)
				d.ended(second)
				d.wantEnded("after two ends", mode, first)
				if moment != testInBuild && moment != testInPause && d.lastCtx().Err() == nil {
					t.Errorf("the ctx of a call %s is alive after the end of the mount, want it ended (ADR 0068 §10)", moment)
				}

				// A deaf call still runs here.
				testWantRefused(t, "the call that waits for the point", testGet(t, "the call that waits for the point returns", h.done), vfs.ErrIO,
					testEndedText)
				h.open()
				testUntil(t, "the running call returns", func() bool { return !d.isRunning() })
				time.Sleep(testPause)
				d.wantMade("after the end of the mount", testMadeAt(moment)...)
				fs.wantCounts("after the end of the mount", counts)
				d.wantUsers("after the end of the mount", 2)
				if got := fs.p.Sets().ViewObject(testAt(0, 2)).Root; got != root {
					t.Errorf("a view reads below the root %+v after the end of the mount, want still %+v (ADR 0068 §10)", got, root)
				}
				if err := d.stop(context.Background()); !errors.Is(err, first) {
					t.Errorf("Stop = %v, want an error that matches the first end %v (ADR 0068 §13)", err, first)
				}
				d.wantMade("in all", append(testMadeAt(moment), testMethodQuiet, testMethodClose)...)
				fs.wantNoLine("after the first end")
			})
		}
	}
}

// TestNothingAfterTheEnd covers ADR 0068 §13 and §14, test 7 (#102): an ended mount asks for no timer, makes no request and logs
// nothing, although its live set has a change.
func TestNothingAfterTheEnd(t *testing.T) {
	for _, tc := range []struct {
		name string
		ends func(t *testing.T, d *testDriven)
	}{
		{"Diverged", func(t *testing.T, d *testDriven) {
			gate := testNewGate(t, true)
			d.set(func(p *testPlan) {
				p.swap = func(ctx context.Context) (Report, error) {
					gate.wait(ctx)
					return Report{}, volume.ErrDiverged
				}
			})
			done := d.begin(context.Background(), testAddUser(testAt(0, 2)))
			testUntil(t, "Swap runs", func() bool { return gate.entered.Load() == 1 })
			d.changes()
			gate.open()
			testWantRefused(t, "the call of the point", testGet(t, "the call of the point returns", done), vfs.ErrIO, testEndedText)
			d.wantEnded("after a divergence", mountDiverged, volume.ErrDiverged)
		}},
		{"Halted", func(t *testing.T, d *testDriven) {
			d.changes()
			d.ended(testErrFault)
			d.wantEnded("after a fault", mountHalted, testErrFault)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fs, d := testDriver(t)
			tc.ends(t, d)
			if fs.counts()[0] == 0 {
				t.Fatal("the live set has no change, and the test needs one")
			}
			timers, calls := fs.clock.timersAsked(), d.made()
			for _, at := range []int{65, 130} {
				d.at(at)
				time.Sleep(testPause)
				when := fmt.Sprintf("at %d s, after the end of the mount", at)
				d.wantMade(when, calls...)
				fs.wantNoLine(when)
				if asked := fs.clock.timersAsked(); !slices.Equal(asked, timers) {
					t.Errorf("the timers asked for are %v %s, want no more than %v (ADR 0068 §13)", asked, when, timers)
				}
			}
		})
	}
}

// TestErrorsEndTheMount covers ADR 0068 §5 and §13: a divergence makes the mount Diverged, and a fault makes it Halted.
func TestErrorsEndTheMount(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		mode mountMode
	}{
		{"volume.ErrNoEpoch", volume.ErrNoEpoch, mountHalted},
		{"volume.ErrInvalid", volume.ErrInvalid, mountHalted},
		{"an error that nobody knows", errors.New("nobody knows this error"), mountHalted},
		{"volume.ErrDiverged", volume.ErrDiverged, mountDiverged},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fs, d := testDriver(t)
			d.set(func(p *testPlan) { p.swap = func(context.Context) (Report, error) { return Report{}, tc.err } })
			err := testGet(t, "the call of the point returns", d.begin(context.Background(), testAddUser(testAt(0, 2))))
			testWantRefused(t, "the call of the point", err, vfs.ErrIO, testEndedText)
			d.wantEnded("after the error of Swap", tc.mode, tc.err)
			if err := d.stop(context.Background()); !errors.Is(err, tc.err) {
				t.Errorf("Stop = %v, want an error that matches %v (ADR 0068 §13)", err, tc.err)
			}
			d.wantMade("in all", testMethodPut, testMethodSwap, testMethodQuiet, testMethodClose)
			fs.wantNoLine("after the end of the mount")
		})
	}
}

// testSecret is in the value of a panic, and may be in no log.
const testSecret = "the bytes of a file"

// testPanicsHere is the function whose name must be in the log.
func testPanicsHere() { panic(testCrash{testSecret}) }

// TestPanicInATry covers ADR 0068 §13: a panic in a try, or a goroutine that ends there, halts the mount. The line has the type of
// the value and the frames, and not the value. Reads go on.
func TestPanicInATry(t *testing.T) {
	panics := func(context.Context) (Report, error) {
		testPanicsHere()
		return Report{}, nil
	}
	for _, tc := range []struct {
		name     string
		edit     func(p *testPlan)
		isSettle bool
		isExit   bool // by runtime.Goexit, which has no value
	}{
		{"in Put", func(p *testPlan) { p.put = panics }, false, false},
		{"in Swap", func(p *testPlan) { p.swap = panics }, false, false},
		{"in Settle", func(p *testPlan) {
			p.swap = testDoubt
			p.settle = func(context.Context) error {
				testPanicsHere()
				return nil
			}
		}, true, false},
		{"in build", func(p *testPlan) { p.name = func(block.Ref) { testPanicsHere() } }, false, false},
		{"a Goexit in Put", func(p *testPlan) {
			p.put = func(context.Context) (Report, error) {
				runtime.Goexit()
				return Report{}, nil
			}
		}, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fs, d := testDriver(t)
			d.set(tc.edit)
			done := d.begin(context.Background(), testAddUser(testAt(0, 2)))
			if tc.isSettle {
				d.wantTimers("after a doubt", 5, 60, 30, 120, 5, 30, 1)
				d.wantWarn("after a doubt", testInDoubtLine, 1, 1, volume.ErrInDoubt)
				d.at(1)
			}
			testWantRefused(t, "the call of the point", testGet(t, "the call of the point returns", done), vfs.ErrIO, testEndedText)
			d.untilLine("after the panic")
			line := fs.wantLine("after the panic", slog.LevelError, testMountLine, "mode", "err")
			text := line.attrs["err"]
			if line.attrs["mode"] != "Halted" || strings.Contains(text, testSecret) {
				t.Errorf("the line has the mode %q and the err %q, want Halted and no value of the panic (ADR 0068 §13)", line.attrs["mode"], text)
			}
			if !tc.isExit && (!strings.Contains(text, "testCrash") || !strings.Contains(text, "testPanicsHere")) {
				t.Errorf("the line has the err %q, want the type testCrash and a frame of testPanicsHere (ADR 0068 §13)", text)
			}
			if mode, phase := fs.p.mode.State(), fs.phaseNow(); mode != mountHalted || phase != phaseStopped {
				t.Errorf("the mount is %v and %v after the panic, want Halted and Stopped (ADR 0068 §13)", mode, phase)
			}
			d.wantUsers("after the panic", 1)
			if err := d.stop(context.Background()); err == nil || strings.Contains(err.Error(), testSecret) {
				t.Errorf("Stop = %v, want an error without the value of the panic (ADR 0068 §13)", err)
			}
			fs.wantNoLine("after Stop")
		})
	}
}
