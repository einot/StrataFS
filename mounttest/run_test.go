package mounttest

// How a history is run and judged, the budget of time, and their tests, which
// need no mount.
//
// Spec: ADR 0075 §4 (files are closed by calls of the history), §7 (every part
// of a history is a history), §8 (a crash is a step), §12 (the budget of time)

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"reflect"
	"slices"
	"testing"
	"time"

	"stratafs.test/mounttest/harness"
)

// timeIsOver is the text of the failure of a first run that was cut off.
const timeIsOver = "the time is over"

// lastPart is the part of the time of the tests in which no step starts.
const lastPart = 7 * time.Minute

// device is what a history runs on: a mount, a local directory, or the memory.
type device interface {
	Do(op harness.Op) (harness.Result, error)
	Restart() error
	Remount() error
	// Crash ends strata as op says, while call runs if it is not nil, and starts
	// it again. If the client stays, it gives the result of call. If the client is
	// lost, there is a new mount afterwards, and no result.
	Crash(op harness.Op, call *harness.Op) (harness.Result, error)
}

// attempt is what came of one run of a history.
type attempt struct {
	// Failure is nil if every result was legal.
	Failure *harness.Failure
	// Second is a hang, an end of strata or an error of the harness while a run
	// with a wrong result was ended. Then Failure is that wrong result.
	Second *harness.Failure
	// Ran has the given steps up to the failing one, without those that were
	// skipped, and without the calls that the suite added.
	Ran []harness.Op
	// CutOff says that the time was over. Then the run neither passed nor failed.
	CutOff bool
	// HasCut says that the crash cut off the call that was in flight: its answer
	// was not there once strata had ended. Only a run on a mount sets it.
	HasCut bool
	// Steps is what the harness has written down, if there was a mount.
	Steps []harness.Step

	end *model
}

func (a attempt) isWrong() bool {
	return !a.CutOff && a.Failure != nil && a.Failure.Class == harness.ClassWrong
}

// other gives the failure after which nothing is run any more, or nil.
func (a attempt) other() *harness.Failure {
	switch {
	case a.CutOff:
		return nil
	case a.Second != nil:
		return a.Second
	case a.Failure != nil && !a.isWrong():
		return a.Failure
	}
	return nil
}

// hasFailedRestart says that the clean stop of a restart or of a crash was
// wrong. Then no strata runs.
func (a attempt) hasFailedRestart() bool {
	f := a.Failure
	if f == nil || f.Step < 0 || f.Step >= len(a.Steps) {
		return false
	}
	kind := a.Steps[f.Step].Op.Kind
	return kind == harness.OpRestart || kind == harness.OpCrash
}

// ending is what ends a run on a mount.
type ending interface {
	// CloseFile closes a file of the worker. It gives no error if the close
	// itself failed on the mount.
	CloseFile(slot int) error
	CloseWorker() error
	Unmount() error
	Stop() error
}

// openSlots gives the slots that the worker holds open after the steps. It goes
// by the answers, since the model can differ from them after a wrong result.
func openSlots(steps []harness.Step) []int {
	var isOpen [harness.Slots]bool
	for _, s := range steps {
		switch s.Op.Kind {
		case harness.OpCreate, harness.OpOpen, harness.OpOpenTrunc, harness.OpOpenCreate:
			if s.Result != nil && s.Result.Errno == "" {
				isOpen[s.Op.Slot] = true
			}
		case harness.OpClose:
			// Linux gives the descriptor back also if close fails.
			isOpen[s.Op.Slot] = false
		case harness.OpRemount:
			isOpen = [harness.Slots]bool{} // a new worker
		case harness.OpCrash:
			// The next step can be the call in flight, whose file went with the client.
			// After it, the history only reads.
			if s.Op.Lost {
				return nil
			}
		}
	}
	var slots []int
	for slot, is := range isOpen {
		if is {
			slots = append(slots, slot)
		}
	}
	return slots
}

// whenLate gives the run if the time is over while it is ended: a good history
// is cut off, and a wrong result stays.
func (a attempt) whenLate() attempt {
	if a.Failure == nil {
		late := cutOff()
		a.CutOff, a.Failure = late.CutOff, late.Failure
	}
	return a
}

// endRun ends a run after a history without a failure or with a wrong result,
// and judges that. The first error ends it. a.Steps must be set.
func endRun(e ending, a attempt, isLate func() bool, logf func(format string, args ...any)) attempt {
	if a.CutOff || a.Failure != nil && !a.isWrong() || a.hasFailedRestart() {
		return a
	}
	var err error
	for _, slot := range openSlots(a.Steps) {
		if isLate() {
			return a.whenLate()
		}
		if err = e.CloseFile(slot); err != nil {
			break
		}
	}
	if err == nil {
		err = e.CloseWorker()
	}
	if err == nil {
		if isLate() {
			return a.whenLate()
		}
		err = e.Unmount()
	}
	if err == nil {
		err = e.Stop()
	}
	if err == nil {
		return a
	}
	f := asFailure(err)
	switch {
	case a.Failure == nil:
		a.Failure = f
	case f.Class == harness.ClassWrong:
		logf("the end of a run with a wrong result was wrong too: %v", f)
	default:
		a.Second = f
	}
	return a
}

// reportOf gives the report of one run, before anything is repeated. After a
// second failure it is about that one, so that it has the long logs of a hang.
func reportOf(seed uint64, kind string, a attempt) harness.Report {
	r := harness.Report{Seed: seed, Kind: kind, Failure: a.Failure, Steps: a.Steps}
	if a.Second != nil {
		r.Failure, r.Other = a.Second, a.Failure
	}
	return r
}

func cutOff() attempt {
	return attempt{CutOff: true, Failure: &harness.Failure{Class: harness.ClassHarness, Step: -1, Text: timeIsOver}}
}

func asFailure(err error) *harness.Failure {
	var f *harness.Failure
	if errors.As(err, &f) && f != nil {
		return f
	}
	return &harness.Failure{Class: harness.ClassHarness, Step: -1, Text: err.Error()}
}

// atStep gives a failure that names a step: f itself, or a copy with the step n.
func atStep(n int, f *harness.Failure) *harness.Failure {
	if f.Step >= 0 {
		return f
	}
	named := *f
	named.Step = n
	return &named
}

// budget says when the last moment is to start a step.
type budget struct {
	now     func() time.Time
	last    time.Time
	hasLast bool
}

func newBudget(deadline time.Time, hasDeadline bool, now func() time.Time) budget {
	return budget{now: now, last: deadline.Add(-lastPart), hasLast: hasDeadline}
}

func (b budget) isLate() bool {
	return b.hasLast && b.now().After(b.last)
}

func never() bool { return false }

type runner struct {
	d      device
	m      *model
	isLate func() bool
	// n is the number of the next step in the history that the harness keeps.
	n   int
	out attempt

	// isAsync says that an answered change of the namespace may be lost (§5).
	isAsync bool
	// waiting is a crash that waits for the call that it comes into.
	waiting *harness.Op
	// past has each answered step, so its index is the number of the step.
	past []harness.Op
}

// runHistory runs the steps on d and judges each result. It looks at isLate
// before every step. d stores each change at once.
func runHistory(d device, ops []harness.Op, isLate func() bool) attempt {
	return runHistoryOf(d, ops, false, isLate)
}

// runHistoryOf is runHistory for a device that stores at once or not.
func runHistoryOf(d device, ops []harness.Op, isAsync bool, isLate func() bool) attempt {
	r := &runner{d: d, m: newModel(), isLate: isLate, isAsync: isAsync}
	r.out.end = r.m
	for _, op := range ops {
		if !r.step(op) {
			return r.out
		}
	}
	if !r.crashNow() {
		return r.out
	}
	r.closeAll()
	return r.out
}

// Each method below gives false if the run is over.

func (r *runner) step(op harness.Op) bool {
	switch op.Kind {
	case harness.OpRestart, harness.OpRemount, harness.OpCrash:
		if !r.crashNow() {
			return false
		}
	}
	switch op.Kind {
	case harness.OpCrash:
		if op.During {
			r.waiting = &op
			return true
		}
		return r.crash(op, nil)
	case harness.OpRestart:
		if r.isOver() {
			return false
		}
		r.out.Ran = append(r.out.Ran, op)
		n := r.n
		r.n++
		if err := r.d.Restart(); err != nil {
			return r.fail(atStep(n, asFailure(err)))
		}
		r.m.after("M7")
		r.past = append(r.past, op)
		return true
	case harness.OpRemount:
		if r.isOver() {
			return false
		}
		r.out.Ran = append(r.out.Ran, op)
		// The tree is read before the new mount too, so that what a call has done
		// wrong is not taken for a fault of the new mount.
		if !r.closeAll() || !r.readTree() || r.isOver() {
			return false
		}
		n := r.n
		r.n++
		if err := r.d.Remount(); err != nil {
			return r.fail(atStep(n, asFailure(err)))
		}
		r.m.after("M8")
		r.past = append(r.past, op)
		return r.readTree()
	}
	if _, ok := r.m.expect(op); !ok {
		return true
	}
	if crash := r.waiting; crash != nil {
		// After ENOENT for it, a client that stays has no name for a file that can
		// still have unsent data. So this is never the call in flight.
		if !crash.Lost && r.m.movesOpenFile(op) {
			return true
		}
		r.waiting = nil
		return r.crash(*crash, &op)
	}
	if r.isOver() {
		return false
	}
	r.out.Ran = append(r.out.Ran, op)
	return r.call(op)
}

func (r *runner) call(op harness.Op) bool {
	if r.isOver() {
		return false
	}
	want, ok := r.m.expect(op)
	if !ok {
		return r.fail(&harness.Failure{Class: harness.ClassHarness, Step: r.n, Text: "the suite added a call that is not possible: " + show(op)})
	}
	n := r.n
	r.n++
	got, err := r.d.Do(op)
	if err != nil {
		return r.fail(asFailure(err))
	}
	if f := r.m.take(op, want, got); f != nil {
		f.Step = n
		return r.fail(f)
	}
	r.past = append(r.past, op)
	return true
}

// longestDelay is the longest delay of a crash that is run again, in µs.
const longestDelay = 1000000

// replayFault judges a history before it is run again (ADR 0075 §7). It gives ""
// if that can be done, and otherwise what is wrong with the first bad step.
func replayFault(ops []harness.Op) string {
	for i, op := range ops {
		switch {
		case op.Kind == harness.OpOpenCreate:
			// The model does not know this call, so the runner would skip it.
			return fmt.Sprintf("step %d is opencreate, which only TestOpenByCreate has: run that test again", i)
		case op.Kind == harness.OpCrash && (op.Delay < 0 || op.Delay > longestDelay):
			return fmt.Sprintf("step %d has the delay %d, want 0 to %d µs", i, op.Delay, longestDelay)
		}
	}
	return ""
}

func (r *runner) fail(f *harness.Failure) bool {
	r.out.Failure = f
	return false
}

func (r *runner) isOver() bool {
	if !r.isLate() {
		return false
	}
	late := cutOff()
	r.out.CutOff, r.out.Failure = late.CutOff, late.Failure
	return true
}

func (r *runner) closeAll() bool {
	for slot := range harness.Slots {
		if r.m.slots[slot] != nil && !r.call(harness.Op{Kind: harness.OpClose, Slot: slot}) {
			return false
		}
	}
	return true
}

// readTree reads everything and compares it. Of the root it uses only list.
func (r *runner) readTree() bool {
	if !r.call(harness.Op{Kind: harness.OpList}) {
		return false
	}
	for _, o := range r.m.all() {
		kind := harness.OpReadAll
		switch o.node.kind {
		case typeDir:
			kind = harness.OpList
		case typeLink:
			kind = harness.OpReadlink
		}
		if !r.call(harness.Op{Kind: harness.OpLstat, Path: o.path}) || !r.call(harness.Op{Kind: kind, Path: o.path}) {
			return false
		}
	}
	return true
}

// memory is a device that answers as a second model says. It is only for the
// tests of the suite itself.
type memory struct {
	m *model
}

func (d *memory) Do(op harness.Op) (harness.Result, error) {
	want, ok := d.m.expect(op)
	if !ok {
		return harness.Result{Errno: "not possible"}, nil
	}
	if want.Errno == "" {
		d.m.apply(op)
	}
	return want, nil
}

func (d *memory) Restart() error { return nil }
func (d *memory) Remount() error { return nil }

// Crash loses nothing, and the call in flight is made.
func (d *memory) Crash(_ harness.Op, call *harness.Op) (harness.Result, error) {
	if call == nil {
		return harness.Result{}, nil
	}
	return d.Do(*call)
}

func TestEveryPartOfAHistoryIsAHistory(t *testing.T) {
	const parts = 20
	hasSkipped := false
	for seed := uint64(1); seed <= 3; seed++ {
		ops := draw(seed)
		rng := rand.New(rand.NewPCG(seed, 99))
		for i := range parts {
			var part []harness.Op
			for _, op := range ops {
				// Part 0 is the whole history, and the later ones keep less and less.
				if rng.IntN(parts) >= i {
					part = append(part, op)
				}
			}
			d := &memory{m: newModel()}
			a := runHistory(d, part, never)
			if a.Failure != nil {
				t.Fatalf("seed %d, part %d: %s %s: %s", seed, i, a.Failure.Class, a.Failure.Rule, a.Failure.Text)
			}
			if i == 0 && len(a.Ran) != len(ops) {
				t.Errorf("seed %d: the whole history has %d steps, and %d ran", seed, len(ops), len(a.Ran))
			}
			hasSkipped = hasSkipped || len(a.Ran) < len(part)
			// The device never saw what was skipped. So if that had changed the model,
			// the two would differ.
			if got, want := a.end.fingerprint(), d.m.fingerprint(); got != want {
				t.Fatalf("seed %d, part %d: a skipped step changed the model:\n%s\nthe device has:\n%s", seed, i, got, want)
			}
		}
	}
	if !hasSkipped {
		t.Error("no part had a step to skip, so this test showed nothing")
	}
}

// recorder keeps the calls that reach a device.
type recorder struct {
	device
	calls []harness.Op
	// before is called before each call, restart, new mount and crash.
	before func()
}

func (d *recorder) Do(op harness.Op) (harness.Result, error) {
	d.calls = append(d.calls, op)
	if d.before != nil {
		d.before()
	}
	return d.device.Do(op)
}

func (d *recorder) Restart() error {
	d.calls = append(d.calls, harness.Op{Kind: harness.OpRestart})
	if d.before != nil {
		d.before()
	}
	return d.device.Restart()
}

func (d *recorder) Remount() error {
	d.calls = append(d.calls, harness.Op{Kind: harness.OpRemount})
	if d.before != nil {
		d.before()
	}
	return d.device.Remount()
}

// Crash keeps the crash, and the call in flight after it.
func (d *recorder) Crash(op harness.Op, call *harness.Op) (harness.Result, error) {
	d.calls = append(d.calls, op)
	if call != nil {
		d.calls = append(d.calls, *call)
	}
	if d.before != nil {
		d.before()
	}
	return d.device.Crash(op, call)
}

func kindsOf(ops []harness.Op) []harness.OpKind {
	var list []harness.OpKind
	for _, op := range ops {
		list = append(list, op.Kind)
	}
	return list
}

func TestFilesAreClosedByCallsOfTheHistory(t *testing.T) {
	open := []harness.Op{doCreate("a", 0), doCreate("b", 5), doMkdir("d"), doSymlink("l", "a")}
	files := []harness.OpKind{harness.OpCreate, harness.OpCreate, harness.OpMkdir, harness.OpSymlink}
	closes := []harness.OpKind{harness.OpClose, harness.OpClose}
	remount := []harness.OpKind{harness.OpRemount}
	tree := []harness.OpKind{harness.OpList,
		harness.OpLstat, harness.OpReadAll, harness.OpLstat, harness.OpReadAll,
		harness.OpLstat, harness.OpList, harness.OpLstat, harness.OpReadlink}

	d := &recorder{device: &memory{m: newModel()}}
	if a := runHistory(d, open, never); a.Failure != nil {
		t.Fatal(a.Failure.Text)
	}
	if got, want := kindsOf(d.calls), concat(files, closes); !equal(got, want) {
		t.Errorf("without a new mount: got the calls %v, want %v", got, want)
	}

	d = &recorder{device: &memory{m: newModel()}}
	if a := runHistory(d, concat(open, []harness.Op{{Kind: harness.OpRemount}}), never); a.Failure != nil {
		t.Fatal(a.Failure.Text)
	}
	if got, want := kindsOf(d.calls), concat(files, closes, tree, remount, tree); !equal(got, want) {
		t.Errorf("with a new mount: got the calls %v, want %v", got, want)
	}
}

func TestALostCutIsFoundBeforeTheNewMount(t *testing.T) {
	ops := concat(store("f", 100, 1), []harness.Op{doTruncate("f", 40), doMkdir("d"), doCreate("d/g", 0), doWrite(0, 0, 10, 2), {Kind: harness.OpRemount}})
	d := &recorder{device: liar{device: &memory{m: newModel()}, lie: ignoreCut}}
	a := runHistory(d, ops, never)
	if !a.isWrong() || a.Failure.Rule != "M2" {
		t.Fatalf("a cut was lost: got %+v, want a wrong result by M2", a.Failure)
	}
	for _, op := range d.calls {
		if op.Kind == harness.OpRemount {
			t.Error("the lost cut was found only after the new mount")
		}
	}
}

// broken is a device on which a restart, a new mount and a crash fail.
type broken struct {
	device
	err error
}

func (d *broken) Restart() error { return d.err }
func (d *broken) Remount() error { return d.err }

func (d *broken) Crash(harness.Op, *harness.Op) (harness.Result, error) {
	return harness.Result{}, d.err
}

func TestAFailedRestartOrNewMountNamesItsStep(t *testing.T) {
	restart, remount := harness.Op{Kind: harness.OpRestart}, harness.Op{Kind: harness.OpRemount}
	cases := []struct {
		name string
		ops  []harness.Op
		has  int
		want int
	}{
		{"restart", []harness.Op{doMkdir("d"), doPath(harness.OpLstat, "d"), restart}, -1, 2},
		// mkdir, create, close, and list, lstat, list, lstat, readall for the tree.
		{"new mount", []harness.Op{doMkdir("d"), doCreate("f", 0), remount}, -1, 8},
		{"a restart whose failure has a step", []harness.Op{doMkdir("d"), restart}, 0, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := &harness.Failure{Class: harness.ClassEnded, Step: c.has, Text: "strata ended"}
			a := runHistory(&broken{device: &memory{m: newModel()}, err: f}, c.ops, never)
			if a.Failure == nil || a.Failure.Class != harness.ClassEnded || a.Failure.Text != f.Text {
				t.Fatalf("got %+v, want the failure of the device", a.Failure)
			}
			if a.Failure.Step != c.want {
				t.Errorf("the failure has the step %d, want %d", a.Failure.Step, c.want)
			}
			if f.Step != c.has {
				t.Errorf("the failure of the device was changed: its step is %d", f.Step)
			}
		})
	}
}

// madeUpEnding keeps the order of its calls, and gives err at the call bad.
type madeUpEnding struct {
	calls []string
	bad   string
	err   error
}

func (e *madeUpEnding) call(name string) error {
	e.calls = append(e.calls, name)
	if name == e.bad {
		return e.err
	}
	return nil
}

func (e *madeUpEnding) CloseFile(slot int) error { return e.call(fmt.Sprintf("CloseFile %d", slot)) }

func (e *madeUpEnding) CloseWorker() error { return e.call("CloseWorker") }

func (e *madeUpEnding) Unmount() error { return e.call("Unmount") }

func (e *madeUpEnding) Stop() error { return e.call("Stop") }

var endCalls = []string{"CloseWorker", "Unmount", "Stop"}

// otherClasses are those after which nothing is run any more.
var otherClasses = []harness.Class{harness.ClassHang, harness.ClassEnded, harness.ClassHarness}

func noLog(t *testing.T) func(string, ...any) {
	return func(format string, args ...any) {
		t.Errorf("logged without a reason: "+format, args...)
	}
}

// goodRun has the steps mkdir, restart and lstat, and no failure.
func goodRun() attempt {
	ops := []harness.Op{doMkdir("d"), {Kind: harness.OpRestart}, doPath(harness.OpLstat, "d")}
	a := attempt{Ran: ops}
	for i, op := range ops {
		a.Steps = append(a.Steps, harness.Step{N: i, Op: op})
	}
	return a
}

// wrongRun is goodRun with a wrong result at a step.
func wrongRun(step int, rule string) attempt {
	a := goodRun()
	a.Failure = &harness.Failure{Class: harness.ClassWrong, Step: step, Rule: rule, Text: "made up"}
	return a
}

func TestTheEndOfAGoodRunIsJudged(t *testing.T) {
	e := &madeUpEnding{}
	a := endRun(e, goodRun(), never, noLog(t))
	if !equal(e.calls, endCalls) || !reflect.DeepEqual(a, goodRun()) {
		t.Errorf("without an error: got the calls %v and %+v", e.calls, a)
	}

	for i, bad := range endCalls {
		for _, class := range concat(otherClasses, []harness.Class{harness.ClassWrong}) {
			f := &harness.Failure{Class: class, Step: -1, Text: "at the end"}
			e := &madeUpEnding{bad: bad, err: f}
			a := endRun(e, goodRun(), never, noLog(t))
			if a.Failure != f || a.Second != nil || a.CutOff {
				t.Errorf("%s at %s: got %v and %v, want it as the failure", class, bad, a.Failure, a.Second)
			}
			if !equal(e.calls, endCalls[:i+1]) {
				t.Errorf("%s at %s: got the calls %v", class, bad, e.calls)
			}
		}
	}
}

func TestTheEndOfAWrongRunIsJudged(t *testing.T) {
	first := wrongRun(2, "M2")
	e := &madeUpEnding{}
	a := endRun(e, first, never, noLog(t))
	if !equal(e.calls, endCalls) || a.Failure != first.Failure || !reflect.DeepEqual(a, first) {
		t.Errorf("without an error: got the calls %v and %+v", e.calls, a)
	}

	for i, bad := range endCalls {
		for _, class := range otherClasses {
			f := &harness.Failure{Class: class, Step: -1, Text: "at the end"}
			e := &madeUpEnding{bad: bad, err: f}
			a := endRun(e, first, never, noLog(t))
			if a.Failure != first.Failure || !a.isWrong() || a.Second != f || a.other() != f {
				t.Errorf("%s at %s: got %v and %v, want the wrong result and the second failure", class, bad, a.Failure, a.Second)
			}
			if !equal(e.calls, endCalls[:i+1]) {
				t.Errorf("%s at %s: got the calls %v", class, bad, e.calls)
			}
		}
	}
}

func TestASecondWrongResultIsOnlyPrinted(t *testing.T) {
	first := wrongRun(2, "M2")
	logged := 0
	e := &madeUpEnding{bad: "Stop", err: &harness.Failure{Class: harness.ClassWrong, Step: -1, Rule: "M7", Text: "no record"}}
	a := endRun(e, first, never, func(string, ...any) { logged++ })
	if a.Failure != first.Failure || a.Second != nil || a.other() != nil {
		t.Errorf("got %v and %v, want only the first wrong result", a.Failure, a.Second)
	}
	if logged != 1 || !equal(e.calls, endCalls) {
		t.Errorf("%d lines were logged, want 1; the calls are %v", logged, e.calls)
	}
}

func TestTheTimeCanBeOverAtTheEnd(t *testing.T) {
	late := func() bool { return true }
	onlyWorker := endCalls[:1]

	e := &madeUpEnding{}
	a := endRun(e, goodRun(), late, noLog(t))
	if !equal(e.calls, onlyWorker) {
		t.Errorf("a good history: got the calls %v", e.calls)
	}
	if !a.CutOff || a.Failure == nil || a.Failure.Class != harness.ClassHarness || a.Failure.Text != timeIsOver || a.Second != nil {
		t.Errorf("a good history must be cut off: %+v", a)
	}

	first := wrongRun(2, "M2")
	e = &madeUpEnding{}
	a = endRun(e, first, late, noLog(t))
	if !equal(e.calls, onlyWorker) {
		t.Errorf("a wrong result: got the calls %v", e.calls)
	}
	if a.CutOff || a.Failure != first.Failure || a.Second != nil {
		t.Errorf("a wrong result must stay: %+v", a)
	}
}

func TestARunThatCannotBeEndedIsLeftAlone(t *testing.T) {
	cases := map[string]attempt{
		"cut off":                 cutOff(),
		"a restart that is wrong": wrongRun(1, "M7"),
	}
	for _, class := range otherClasses {
		a := goodRun()
		a.Failure = &harness.Failure{Class: class, Step: 2, Text: "made up"}
		cases[string(class)] = a
	}
	for name, first := range cases {
		e := &madeUpEnding{}
		a := endRun(e, first, never, noLog(t))
		if len(e.calls) != 0 || a.Failure != first.Failure || !reflect.DeepEqual(a, first) {
			t.Errorf("%s: got the calls %v and %+v", name, e.calls, a)
		}
	}

	// A result by M7 after a restart that went well is a wrong result like others.
	e := &madeUpEnding{}
	if a := endRun(e, wrongRun(2, "M7"), never, noLog(t)); !equal(e.calls, endCalls) || a.Second != nil {
		t.Errorf("M7 at an lstat: got the calls %v and %v", e.calls, a.Second)
	}
}

// stepsOf numbers steps, whose results are given with them.
func stepsOf(steps ...harness.Step) []harness.Step {
	for i := range steps {
		steps[i].N = i
	}
	return steps
}

// answered is a step whose call gave an error, or "" for success.
func answered(op harness.Op, errno string) harness.Step {
	return harness.Step{Op: op, Result: &harness.Result{Errno: errno}}
}

func TestOpenSlots(t *testing.T) {
	doOpen := func(slot int) harness.Op { return harness.Op{Kind: harness.OpOpen, Path: "f", Slot: slot} }
	openTrunc := harness.Op{Kind: harness.OpOpenTrunc, Path: "g", Slot: 2, Mode: 0o600}
	restart := harness.Step{Op: harness.Op{Kind: harness.OpRestart}}
	remount := harness.Step{Op: harness.Op{Kind: harness.OpRemount}}
	stays := harness.Step{Op: doCrash("KILL", false, false)}
	lost := harness.Step{Op: doCrash("KILL", true, false)}
	lostDuring := harness.Step{Op: doCrash("KILL", true, true)}
	openCreate := harness.Op{Kind: harness.OpOpenCreate, Path: "f", Slot: 4, Mode: 0o600}
	cases := []struct {
		name  string
		steps []harness.Step
		want  []int
	}{
		{"open with O_CREAT", stepsOf(answered(openCreate, "")), []int{4}},
		{"a crash, and the client stays", stepsOf(answered(doOpen(1), ""), stays), []int{1}},
		{"a crash, and the client is lost", stepsOf(answered(doOpen(1), ""), lost, answered(doPath(harness.OpList, ""), "")), nil},
		{"an open in flight, and the client is lost", stepsOf(answered(doOpen(1), ""), lostDuring, answered(doOpen(2), "")), nil},
		{"no step", nil, nil},
		{"each kind of open", stepsOf(answered(doCreate("f", 7), ""), answered(doOpen(0), ""), answered(openTrunc, "")), []int{0, 2, 7}},
		{"an open that failed", stepsOf(answered(doOpen(1), "ENOENT")), nil},
		{"an open without a result", stepsOf(harness.Step{Op: doOpen(1)}), nil},
		{"closed", stepsOf(answered(doOpen(1), ""), answered(doClose(1), "")), nil},
		{"closed with an error", stepsOf(answered(doOpen(1), ""), answered(doClose(1), "EIO")), nil},
		{"open again", stepsOf(answered(doOpen(1), ""), answered(doClose(1), ""), answered(doOpen(1), "")), []int{1}},
		{"open over a restart", stepsOf(answered(doOpen(1), ""), restart), []int{1}},
		{"a new mount", stepsOf(answered(doOpen(1), ""), remount), nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := openSlots(c.steps); !equal(got, c.want) {
				t.Errorf("got the slots %v, want %v", got, c.want)
			}
		})
	}
}

// openRun has a wrong result while the slots 0 and 3 are open.
func openRun() attempt {
	return attempt{
		Failure: &harness.Failure{Class: harness.ClassWrong, Step: 2, Rule: "M2", Text: "made up"},
		Steps:   stepsOf(answered(doCreate("a", 3), ""), answered(doCreate("b", 0), ""), answered(doPath(harness.OpLstat, "a"), "")),
	}
}

func TestOpenFilesAreClosedAfterAWrongResult(t *testing.T) {
	all := concat([]string{"CloseFile 0", "CloseFile 3"}, endCalls)
	first := openRun()
	e := &madeUpEnding{}
	a := endRun(e, first, never, noLog(t))
	if !equal(e.calls, all) || a.Failure != first.Failure || !reflect.DeepEqual(a, first) {
		t.Errorf("without an error: got the calls %v and %+v", e.calls, a)
	}

	for i, bad := range all[:2] {
		for _, class := range otherClasses {
			f := &harness.Failure{Class: class, Step: 3 + i, Text: "at a close"}
			e := &madeUpEnding{bad: bad, err: f}
			a := endRun(e, first, never, noLog(t))
			if a.Failure != first.Failure || !a.isWrong() || a.Second != f || a.other() != f {
				t.Errorf("%s at %s: got %v and %v, want the wrong result and the second failure", class, bad, a.Failure, a.Second)
			}
			if !equal(e.calls, all[:i+1]) {
				t.Errorf("%s at %s: got the calls %v", class, bad, e.calls)
			}
		}
	}

	// The time is over once so many calls were made.
	for _, made := range []int{0, 1, 3} {
		e := &madeUpEnding{}
		a := endRun(e, first, func() bool { return len(e.calls) >= made }, noLog(t))
		if !equal(e.calls, all[:made]) {
			t.Errorf("late after %d calls: got the calls %v, want %v", made, e.calls, all[:made])
		}
		if a.Failure != first.Failure || a.CutOff || a.Second != nil {
			t.Errorf("late after %d calls: the wrong result must stay: %+v", made, a)
		}
	}
}

func TestNothingIsClosedAfterAFailedRestart(t *testing.T) {
	first := attempt{
		Failure: &harness.Failure{Class: harness.ClassWrong, Step: 1, Rule: "M7", Text: "no record"},
		Steps:   stepsOf(answered(doCreate("a", 0), ""), harness.Step{Op: harness.Op{Kind: harness.OpRestart}}),
	}
	e := &madeUpEnding{}
	a := endRun(e, first, never, noLog(t))
	if len(e.calls) != 0 || a.Failure != first.Failure || !reflect.DeepEqual(a, first) {
		t.Errorf("got the calls %v and %+v", e.calls, a)
	}
}

func TestAReplayIsJudgedBeforeItRuns(t *testing.T) {
	rows := crashRows["format3"]
	at := slices.IndexFunc(rows, func(row crashRow) bool { return row.isDuring })
	if at < 0 {
		t.Fatal("format3 has no crash during a call")
	}
	delayed := func(delay int64) []harness.Op {
		crash := doCrash("KILL", false, true)
		crash.Delay = delay
		return ops(doMkdir("a"), crash, doMkdir("b"))
	}
	openCreate := harness.Op{Kind: harness.OpOpenCreate, Path: "f", Mode: 0o600}
	const openText = "step 3 is opencreate, which only TestOpenByCreate has: run that test again"
	cases := []struct {
		name string
		ops  []harness.Op
		want string
	}{
		{"a drawn crash", drawCrash(rows[at].seed, rows[at]), ""},
		{"no delay", delayed(0), ""},
		{"the longest delay", delayed(1000000), ""},
		{"a delay below 0", delayed(-1), "step 1 has the delay -1, want 0 to 1000000 µs"},
		{"a delay that is too long", delayed(1000001), "step 1 has the delay 1000001, want 0 to 1000000 µs"},
		{"a delay of 50 minutes", delayed(3000000000), "step 1 has the delay 3000000000, want 0 to 1000000 µs"},
		{"opencreate", concat(touch("f"), ops(doMkdir("a"), openCreate, doClose(0))), openText},
		{"opencreate, and then a bad delay", concat(touch("f"), ops(doMkdir("a"), openCreate), delayed(-1)), openText},
	}
	for _, c := range cases {
		if got := replayFault(c.ops); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

func TestReportOf(t *testing.T) {
	a := wrongRun(2, "M2")
	r := reportOf(4711, "made-up", a)
	if r.Seed != 4711 || r.Kind != "made-up" || len(r.Steps) != len(a.Steps) {
		t.Errorf("got %+v", r)
	}
	if r.Failure != a.Failure || r.Other != nil || r.First != nil {
		t.Errorf("without a second failure: got %v, %v and %v", r.Failure, r.Other, r.First)
	}
	a.Second = &harness.Failure{Class: harness.ClassHang, Step: -1, Text: "umount hangs"}
	r = reportOf(4711, "made-up", a)
	if r.Failure != a.Second || r.Other != a.Failure || r.First != nil {
		t.Errorf("with a second failure: got %v, %v and %v", r.Failure, r.Other, r.First)
	}
}

func TestNoStepStartsAfterTheLastMoment(t *testing.T) {
	start := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	clock := start
	now := func() time.Time { return clock }
	last := start.Add(100 * time.Second)
	b := newBudget(last.Add(lastPart), true, now)

	d := &recorder{device: &memory{m: newModel()}}
	d.before = func() {
		if clock.After(last) {
			t.Errorf("a step started %s after the last moment", clock.Sub(last))
		}
		clock = clock.Add(time.Second)
	}
	a := runHistory(d, draw(1), b.isLate)
	// The steps start at the seconds 0 to 100. The last of them is still allowed.
	if len(d.calls) != 101 {
		t.Errorf("%d steps started, want 101", len(d.calls))
	}
	if !a.CutOff || a.Failure == nil || a.Failure.Class != harness.ClassHarness || a.Failure.Text != timeIsOver {
		t.Errorf("a first run that is cut off must give an error of the harness: %+v", a.Failure)
	}
	if a.isWrong() {
		t.Error("a run that is cut off counts as a wrong result")
	}
}

func TestTheTimeCanBeOverInTheLastSteps(t *testing.T) {
	ops := []harness.Op{doCreate("a", 0), doCreate("b", 1), {Kind: harness.OpRemount}}
	// Two files, two closes, five calls that read the tree, the new mount, and
	// again five calls that read the tree.
	const all = 15
	for allowed := range all + 1 {
		d := &recorder{device: &memory{m: newModel()}}
		a := runHistory(d, ops, func() bool { return len(d.calls) >= allowed })
		if len(d.calls) != allowed {
			t.Errorf("%d steps are allowed, and %d started", allowed, len(d.calls))
		}
		if isCut := allowed < all; a.CutOff != isCut {
			t.Errorf("%d of %d steps are allowed: cut off is %v, want %v", allowed, all, a.CutOff, isCut)
		}
	}
}

func TestWithoutADeadlineThereIsNoLastMoment(t *testing.T) {
	b := newBudget(time.Time{}, false, time.Now)
	if b.isLate() {
		t.Error("the time is over without a deadline")
	}
}
