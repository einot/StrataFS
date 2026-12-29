package mounttest

// Shrinking a history that fails, and its tests, which need no mount.
//
// Spec: ADR 0075 §7 (Shrinking), §12 (a try that is cut off does not count)

import (
	"slices"
	"testing"
	"time"

	"stratafs.test/mounttest/harness"
)

const (
	// repeats is how often a history that failed is run again at most.
	repeats = 3
	// shrinkTime is how long the suite takes steps away.
	shrinkTime = 2 * time.Minute
	// faultTime is the same for a fault that a test has made up.
	faultTime = 20 * time.Second
)

// shrunk is the shortest run that failed. Unless Repeat is RepeatCameBack, it
// is the first run.
type shrunk struct {
	attempt

	Repeat harness.Repeat
	// Other is the failure of another class that ended the repeats or the
	// shrinking, or nil. It can be the second failure of the run that is kept
	// here, whose result was wrong too.
	Other *harness.Failure
}

// shrink repeats a run with a wrong result, and then takes away steps for as
// long as the result stays wrong. The steps after the failing one are not in
// first.Ran, so they are gone before the first repeat. A hang, an end of strata
// and an error of the harness are neither repeated nor shrunk. If a repeat or a
// try ends in one of these, nothing more is run. That holds also for a run with
// a wrong result that has one of these as its second failure. If it is the first
// run, it is not repeated. If it is a later one, its wrong result still counts.
//
// try runs a history. It must stop with CutOff if isLate gives true.
func shrink(first attempt, try func(ops []harness.Op, isLate func() bool) attempt, now func() time.Time, limit time.Duration) shrunk {
	best := shrunk{attempt: first, Repeat: harness.RepeatNotTried}
	if !first.isWrong() || first.other() != nil {
		return best
	}
	best.Repeat = harness.RepeatGone
	for range repeats {
		a := try(first.Ran, never)
		if a.CutOff {
			best.Repeat = harness.RepeatNoTime
			return best
		}
		if a.isWrong() {
			best = shrunk{attempt: a, Repeat: harness.RepeatCameBack, Other: a.other()}
			break
		}
		if a.Failure != nil {
			best.Repeat, best.Other = harness.RepeatOther, a.Failure
			return best
		}
	}
	if best.Repeat != harness.RepeatCameBack || best.Other != nil {
		return best
	}

	end := now().Add(limit)
	isLate := func() bool { return !now().Before(end) }
	size := max(1, len(best.Ran)/2)
	for {
		isShorter := false
		for start := 0; start < len(best.Ran); {
			if isLate() {
				return best
			}
			part := slices.Concat(best.Ran[:start], best.Ran[min(start+size, len(best.Ran)):])
			if len(part) == 0 {
				break
			}
			a := try(part, isLate)
			if a.CutOff {
				return best
			}
			switch {
			case a.isWrong():
				best.attempt = a
				if best.Other = a.other(); best.Other != nil {
					return best
				}
				isShorter = true
			case a.Failure != nil:
				best.Other = a.Failure
				return best
			default:
				start += size
			}
		}
		if size > 1 {
			size /= 2
		} else if !isShorter {
			return best
		}
	}
}

func concat[T any](parts ...[]T) []T {
	return slices.Concat(parts...)
}

func equal[T comparable](a, b []T) bool {
	return slices.Equal(a, b)
}

// numbered gives n steps that differ in Fill, which counts from 0.
func numbered(n int) []harness.Op {
	ops := make([]harness.Op, n)
	for i := range ops {
		ops[i] = harness.Op{Kind: harness.OpFsync, Fill: uint64(i)}
	}
	return ops
}

func fills(ops []harness.Op) []uint64 {
	var list []uint64
	for _, op := range ops {
		list = append(list, op.Fill)
	}
	return list
}

func wrongAfter(ran []harness.Op) attempt {
	return attempt{Ran: ran, Failure: &harness.Failure{Class: harness.ClassWrong, Step: len(ran) - 1, Rule: "M1", Text: "made up"}}
}

// needs gives the run of a made-up fault: the result is wrong at the last of
// the given steps, if all of them are there in this order.
func needs(ops []harness.Op, wanted ...uint64) attempt {
	for i, op := range ops {
		if len(wanted) > 0 && op.Fill == wanted[0] {
			wanted = wanted[1:]
			if len(wanted) == 0 {
				return wrongAfter(ops[:i+1])
			}
		}
	}
	return attempt{Ran: ops}
}

func TestShrinkFindsTheTwoStepsThatMatter(t *testing.T) {
	ops := numbered(400)
	first := needs(ops, 17, 301)
	var tries [][]harness.Op
	s := shrink(first, func(part []harness.Op, _ func() bool) attempt {
		tries = append(tries, part)
		return needs(part, 17, 301)
	}, time.Now, time.Hour)
	if s.Repeat != harness.RepeatCameBack || s.Other != nil || !s.isWrong() {
		t.Fatalf("the failure came back, and the result says %+v", s)
	}
	if got := fills(s.Ran); !equal(got, []uint64{17, 301}) {
		t.Errorf("the shortest history has the steps %v, want 17 and 301", got)
	}
	// The steps after the failing one are gone without a try.
	if got := len(tries[0]); got != 302 {
		t.Errorf("the first repeat has %d steps, want the 302 up to the failing one", got)
	}
}

func TestShrinkEndsWithOneStep(t *testing.T) {
	s := shrink(needs(numbered(9), 4), func(part []harness.Op, _ func() bool) attempt {
		return needs(part, 4)
	}, time.Now, time.Hour)
	if got := fills(s.Ran); !equal(got, []uint64{4}) {
		t.Errorf("the shortest history has the steps %v, want only 4", got)
	}
}

// stubborn is a device whose result is wrong at one call.
type stubborn struct {
	device
	calls int
	bad   int
}

func (d *stubborn) Do(op harness.Op) (harness.Result, error) {
	res, err := d.device.Do(op)
	d.calls++
	if d.calls == d.bad {
		res = harness.Result{Errno: "EIO"}
	}
	return res, err
}

func TestARunEndsAtTheFailingStep(t *testing.T) {
	ops := draw(1)
	a := runHistory(&stubborn{device: &memory{m: newModel()}, bad: 100}, ops, never)
	if !a.isWrong() {
		t.Fatalf("the made-up error was not found: %+v", a.Failure)
	}
	if a.Failure.Step != 99 || len(a.Ran) != 100 {
		t.Errorf("the failing step is %d and %d steps ran, want 99 and 100", a.Failure.Step, len(a.Ran))
	}
}

func TestShrinkSaysThatTheFailureDidNotComeBack(t *testing.T) {
	first := needs(numbered(50), 7, 40)
	tries := 0
	s := shrink(first, func(part []harness.Op, _ func() bool) attempt {
		tries++
		return attempt{Ran: part}
	}, time.Now, time.Hour)
	if s.Repeat != harness.RepeatGone || s.Other != nil {
		t.Errorf("the failure did not come back, and the result says %q and %v", s.Repeat, s.Other)
	}
	if tries != repeats {
		t.Errorf("%d repeats, want %d", tries, repeats)
	}
	if !s.isWrong() || len(s.Ran) != len(first.Ran) {
		t.Errorf("without a repeat, the result must be the first run: %d steps, want %d", len(s.Ran), len(first.Ran))
	}
}

func TestShrinkTakesTheLastRepeatToo(t *testing.T) {
	tries := 0
	s := shrink(needs(numbered(50), 7, 40), func(part []harness.Op, _ func() bool) attempt {
		if tries++; tries < repeats {
			return attempt{Ran: part}
		}
		return needs(part, 7, 40)
	}, time.Now, time.Hour)
	if s.Repeat != harness.RepeatCameBack || !equal(fills(s.Ran), []uint64{7, 40}) {
		t.Errorf("the failure came back at repeat %d: got %q, the steps are %v", repeats, s.Repeat, fills(s.Ran))
	}
}

func TestShrinkStopsWhenItsTimeIsOver(t *testing.T) {
	clock := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	const limit = 2 * time.Minute
	var end time.Time
	tries := 0
	s := shrink(needs(numbered(400), 17, 301), func(part []harness.Op, isLate func() bool) attempt {
		if tries++; tries == 1 {
			// This is the repeat. The time to shrink begins after it.
			clock = clock.Add(time.Hour)
			end = clock.Add(limit)
			return needs(part, 17, 301)
		}
		if !clock.Before(end) {
			t.Error("a try started after the time was over")
		}
		if isLate() {
			t.Error("a try was told at its start that the time is over")
		}
		clock = clock.Add(30 * time.Second)
		return needs(part, 17, 301)
	}, func() time.Time { return clock }, limit)
	// One repeat, and the tries at 0, 30, 60 and 90 seconds.
	if tries != 5 {
		t.Errorf("%d runs, want 5", tries)
	}
	if s.Repeat != harness.RepeatCameBack || !s.isWrong() || len(s.Ran) >= 302 {
		t.Errorf("the shortest history so far was lost: got %q, %d steps", s.Repeat, len(s.Ran))
	}
}

func TestShrinkDoesNotCountATryThatWasCutOff(t *testing.T) {
	first := needs(numbered(100), 3, 90)

	// A repeat that is cut off is the last one, also after one that passed.
	for passed := range 2 {
		tries := 0
		s := shrink(first, func(part []harness.Op, _ func() bool) attempt {
			if tries++; tries <= passed {
				return attempt{Ran: part}
			}
			return cutOff()
		}, time.Now, time.Hour)
		if tries != passed+1 || s.Repeat != harness.RepeatNoTime || s.Other != nil || len(s.Ran) != len(first.Ran) {
			t.Errorf("%d repeats passed and one was cut off: %d tries, %q, %v, %d steps", passed, tries, s.Repeat, s.Other, len(s.Ran))
		}
	}

	// A shorter history whose run was cut off is not kept, also if it had failed.
	tries := 0
	s := shrink(first, func(part []harness.Op, _ func() bool) attempt {
		tries++
		a := needs(part, 3, 90)
		if tries > 1 {
			a = wrongAfter(part[:1])
			a.CutOff = true
		}
		return a
	}, time.Now, time.Hour)
	if tries != 2 || s.Repeat != harness.RepeatCameBack || s.Other != nil || len(s.Ran) != len(first.Ran) {
		t.Errorf("a try was cut off: %d tries, %q, %v, %d steps, want 2, %q, none and %d", tries, s.Repeat, s.Other, len(s.Ran), harness.RepeatCameBack, len(first.Ran))
	}
}

func TestShrinkStopsAtARepeatThatEndsInAnotherWay(t *testing.T) {
	first := needs(numbered(50), 7, 40)
	for _, class := range []harness.Class{harness.ClassHang, harness.ClassEnded, harness.ClassHarness} {
		for passed := range 2 {
			other := &harness.Failure{Class: class, Step: 3, Text: "another end"}
			tries := 0
			s := shrink(first, func(part []harness.Op, _ func() bool) attempt {
				if tries++; tries <= passed {
					return attempt{Ran: part}
				}
				return attempt{Ran: part[:4], Failure: other}
			}, time.Now, time.Hour)
			if tries != passed+1 {
				t.Errorf("%s after %d repeats that passed: %d tries, want %d", class, passed, tries, passed+1)
			}
			if s.Repeat != harness.RepeatOther || s.Other != other {
				t.Errorf("%s after %d repeats that passed: got %q and %v", class, passed, s.Repeat, s.Other)
			}
			if s.Failure != first.Failure || !equal(fills(s.Ran), fills(first.Ran)) {
				t.Errorf("%s after %d repeats that passed: the first run was changed: %+v, %d steps", class, passed, s.Failure, len(s.Ran))
			}
		}
	}
}

func TestShrinkLeavesOtherClassesAlone(t *testing.T) {
	for _, class := range []harness.Class{harness.ClassHang, harness.ClassEnded, harness.ClassHarness} {
		first := attempt{Ran: numbered(40), Failure: &harness.Failure{Class: class, Step: 39}}
		s := shrink(first, func(part []harness.Op, _ func() bool) attempt {
			t.Errorf("%s was run again with %d steps", class, len(part))
			return attempt{}
		}, time.Now, time.Hour)
		if s.Repeat != harness.RepeatNotTried || s.Other != nil || len(s.Ran) != 40 || s.Failure != first.Failure {
			t.Errorf("%s was changed: %+v, %q, %v", class, s.Failure, s.Repeat, s.Other)
		}
	}
}

func TestShrinkKeepsOnlyWrongResults(t *testing.T) {
	// Without step 5 the made-up fault becomes a hang, and that ends the shrinking.
	// The steps 25 to 49 go first. The next try to fail is without 0 to 11.
	s := shrink(needs(numbered(60), 20, 50), func(part []harness.Op, _ func() bool) attempt {
		a := needs(part, 20, 50)
		if a.Failure != nil && !slices.Contains(fills(part), 5) {
			a.Failure.Class = harness.ClassHang
		}
		return a
	}, time.Now, time.Hour)
	want := append(fills(numbered(25)), 50)
	if got := fills(s.Ran); !equal(got, want) {
		t.Errorf("the shortest history has the steps %v, want %v", got, want)
	}
	if s.Repeat != harness.RepeatCameBack || !s.isWrong() {
		t.Errorf("the failure came back, and the result says %q and %+v", s.Repeat, s.Failure)
	}
	if s.Other == nil || s.Other.Class != harness.ClassHang {
		t.Errorf("a hang ended the shrinking, and the other failure is %v", s.Other)
	}
}

// withSecond gives a run with a wrong result whose end failed too.
func withSecond(a attempt, class harness.Class) attempt {
	a.Second = &harness.Failure{Class: class, Step: -1, Text: "at the end"}
	return a
}

func TestShrinkRunsNothingAfterASecondFailure(t *testing.T) {
	for _, class := range otherClasses {
		// The first run has one.
		first := withSecond(needs(numbered(50), 39, 40), class)
		s := shrink(first, func(part []harness.Op, _ func() bool) attempt {
			t.Errorf("%s: a run with a second failure was repeated", class)
			return needs(part, 39, 40)
		}, time.Now, time.Hour)
		if s.Repeat != harness.RepeatNotTried || s.Failure != first.Failure || s.Second != first.Second || len(s.Ran) != len(first.Ran) {
			t.Errorf("%s in the first run: got %q and %+v", class, s.Repeat, s.attempt)
		}

		// Repeat 1 has one, and then the first try to shrink, which is run 2.
		first = needs(numbered(50), 39, 40)
		for bad := 1; bad <= 2; bad++ {
			var last attempt
			tries := 0
			s := shrink(first, func(part []harness.Op, _ func() bool) attempt {
				last = needs(part, 39, 40)
				if tries++; tries == bad {
					last = withSecond(last, class)
				}
				return last
			}, time.Now, time.Hour)
			if tries != bad {
				t.Errorf("%s in run %d: %d runs", class, bad, tries)
			}
			if s.Repeat != harness.RepeatCameBack || s.Other == nil || s.Other != last.Second {
				t.Errorf("%s in run %d: got %q and %v, want the second failure", class, bad, s.Repeat, s.Other)
			}
			if !s.isWrong() || s.Failure != last.Failure || !equal(fills(s.Ran), fills(last.Ran)) {
				t.Errorf("%s in run %d: the wrong result of that run is lost: %v, %d steps", class, bad, s.Failure, len(s.Ran))
			}
			if isShorter := len(s.Ran) < len(first.Ran); isShorter != (bad == 2) {
				t.Errorf("%s in run %d: %d steps of %d", class, bad, len(s.Ran), len(first.Ran))
			}
		}
	}
}

// liar is a device with a fault. lie answers in its place, if it gives true.
type liar struct {
	device
	lie func(d device, op harness.Op) (harness.Result, bool, error)
}

func (l liar) Do(op harness.Op) (harness.Result, error) {
	if res, isLie, err := l.lie(l.device, op); isLie || err != nil {
		return res, err
	}
	return l.device.Do(op)
}

type fault struct {
	name string
	// rule is the rule that the fault breaks, or "" if that is not looked at.
	rule string
	lie  func(d device, op harness.Op) (harness.Result, bool, error)
}

func ignoreCut(d device, op harness.Op) (harness.Result, bool, error) {
	switch op.Kind {
	case harness.OpFtruncate:
		return harness.Result{}, true, nil
	case harness.OpTruncate:
		// A cut that must fail still fails.
		res, err := d.Do(harness.Op{Kind: harness.OpLstat, Path: op.Path})
		return harness.Result{}, res.Errno == "" && res.Type == typeFile, err
	}
	return harness.Result{}, false, nil
}

// faults are those that the suite must find. Each depends only on the call, so
// it stays when other steps are taken away.
var faults = []fault{
	{"a cut is ignored", "M2", ignoreCut},
	{"a write is dropped", "M2", func(_ device, op harness.Op) (harness.Result, bool, error) {
		if op.Kind == harness.OpWrite && op.Fill%5 == 0 {
			return harness.Result{N: op.Len}, true, nil
		}
		return harness.Result{}, false, nil
	}},
	{"the old name stays after rename", "", func(d device, op harness.Op) (harness.Result, bool, error) {
		if op.Kind != harness.OpRename || op.Path == op.To {
			return harness.Result{}, false, nil
		}
		res, err := d.Do(op)
		if err == nil && res.Errno == "" {
			_, err = d.Do(harness.Op{Kind: harness.OpMkdir, Path: op.Path, Mode: 0o700})
		}
		return res, true, err
	}},
}

// budgetOf gives the budget of time of a test (ADR 0075 §12).
func budgetOf(t *testing.T) budget {
	deadline, ok := t.Deadline()
	return newBudget(deadline, ok, time.Now)
}

// shrinkFault shrinks the run of a made-up fault. isOver says that the limit
// ended the shrinking, so the history can be longer than it must be.
func shrinkFault(first attempt, try func(ops []harness.Op, isLate func() bool) attempt, limit time.Duration) (s shrunk, isOver bool) {
	var end time.Time
	// shrink asks for the time first when it begins to take steps away. After
	// that it asks only to see whether the limit has passed.
	now := func() time.Time {
		at := time.Now()
		if end.IsZero() {
			end = at.Add(limit)
		} else if !at.Before(end) {
			isOver = true
		}
		return at
	}
	s = shrink(first, try, now, limit)
	return s, isOver
}

// isTooLong judges the number of steps of a shrunk history. If the limit ended
// the shrinking, that says nothing, unless isStrict asks for it all the same.
func isTooLong(s shrunk, isOver, isStrict bool) bool {
	return len(s.Ran) > 8 && (isStrict || !isOver)
}

func TestAFaultThatIsNotShrunkInTime(t *testing.T) {
	first := needs(numbered(50), 7, 40)
	try := func(part []harness.Op, _ func() bool) attempt { return needs(part, 7, 40) }

	s, isOver := shrinkFault(first, try, 0)
	if !isOver || s.Repeat != harness.RepeatCameBack || len(s.Ran) != len(first.Ran) {
		t.Fatalf("without time: over is %v, got %q and %d steps", isOver, s.Repeat, len(s.Ran))
	}
	if isTooLong(s, isOver, false) {
		t.Error("the time was over, and the number of steps was judged")
	}
	if !isTooLong(s, isOver, true) {
		t.Error("a strict limit accepts a long history")
	}

	s, isOver = shrinkFault(first, try, time.Hour)
	if isOver || len(s.Ran) != 2 || isTooLong(s, isOver, true) {
		t.Errorf("with time: over is %v, %d steps", isOver, len(s.Ran))
	}
	if long := (shrunk{attempt: first}); !isTooLong(long, false, false) {
		t.Error("a long history is accepted, though the time was not over")
	}
}

// findFault runs the seeds 1 to 3 until one finds the fault, and shrinks that.
// It looks at the budget before each step of each run. With isStrict, the
// shortest history has at most 8 steps also if the time to shrink was over.
func findFault(t *testing.T, f fault, b budget, isStrict bool, run func(ops []harness.Op, isLate func() bool, f fault) attempt) shrunk {
	t.Helper()
	for seed := uint64(1); seed <= 3; seed++ {
		a := run(draw(seed), b.isLate, f)
		if a.CutOff {
			t.Fatal(timeIsOver)
		}
		if a.Failure == nil {
			continue
		}
		if !a.isWrong() {
			t.Fatalf("seed %d: got %s: %s, want a wrong result", seed, a.Failure.Class, a.Failure.Text)
		}
		s, isOver := shrinkFault(a, func(part []harness.Op, isLate func() bool) attempt {
			return run(part, func() bool { return b.isLate() || isLate() }, f)
		}, faultTime)
		if s.Repeat == harness.RepeatNoTime || b.isLate() {
			t.Fatal(timeIsOver)
		}
		if s.Repeat != harness.RepeatCameBack || s.Other != nil {
			t.Fatalf("seed %d: the fault did not come back each time: %q, %v: %s", seed, s.Repeat, s.Other, a.Failure.Text)
		}
		if isOver {
			t.Logf("seed %d: the time to shrink was over after %s, with %d steps left", seed, faultTime, len(s.Ran))
		}
		if isTooLong(s, isOver, isStrict) {
			t.Errorf("seed %d: the shortest history has %d steps, want at most 8:", seed, len(s.Ran))
			for _, op := range s.Ran {
				t.Log(show(op))
			}
		}
		t.Logf("seed %d: %s %s, with %d steps", seed, s.Failure.Rule, s.Failure.Text, len(s.Ran))
		return s
	}
	t.Fatal("the seeds 1 to 3 did not find the fault")
	return shrunk{}
}

func TestTheSuiteFindsFaultsInMemory(t *testing.T) {
	for _, f := range faults {
		t.Run(f.name, func(t *testing.T) {
			s := findFault(t, f, budgetOf(t), true, func(ops []harness.Op, isLate func() bool, f fault) attempt {
				return runHistory(liar{device: &memory{m: newModel()}, lie: f.lie}, ops, isLate)
			})
			if f.rule != "" && s.Failure.Rule != f.rule {
				t.Errorf("the shortest history ends with %s, want %s: %s", s.Failure.Rule, f.rule, s.Failure.Text)
			}
		})
	}
}
