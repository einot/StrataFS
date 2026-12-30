package mounttest

// A crash as a step of a history: how it is drawn, how it is run, and what is
// legal if the client stays. These tests need no mount. What is legal if the
// client is lost is in lost_test.go.
//
// Spec: ADR 0075 §8 (what ends strata, C1, the call in flight), §7 (every part
// of a history is a history), §12 (the budget of time)

import (
	"fmt"
	"hash/fnv"
	"math/rand/v2"
	"reflect"
	"slices"
	"testing"
	"time"

	"stratafs.test/mounttest/harness"
)

const (
	// The first and the last place of a crash in a history.
	firstCrash = 100
	lastCrash  = 350
)

// crashRow is one crash that TestCrash makes, with a seed of its own.
type crashRow struct {
	signal   string
	isLost   bool
	isDuring bool
	// longest is the longest wait between a call and the signal, in µs.
	longest int64
	seed    uint64
}

func (row crashRow) name() string {
	name := row.signal + " stays"
	if row.isLost {
		name = row.signal + " lost"
	}
	if row.isDuring {
		name += fmt.Sprintf(" during a call, at most %d us", row.longest)
	}
	return name
}

// crashRows has the crashes of each kind of mount. For format3-async the client
// stays only over a clean stop (ADR 0075 §5, §8). A crash during a call has
// three rows, since nobody knows how long a call takes.
var crashRows = map[string][]crashRow{
	"format3": {
		{"KILL", false, false, 0, 11},
		{"KILL", false, true, 0, 12},
		{"KILL", false, true, 300, 13},
		{"KILL", false, true, 1000, 14},
		{"KILL", true, false, 0, 15},
		{"KILL", true, true, 0, 16},
		{"KILL", true, true, 300, 17},
		{"KILL", true, true, 1000, 18},
		{"HUP", false, true, 0, 19},
		{"HUP", false, true, 300, 20},
		{"HUP", false, true, 1000, 21},
		{"QUIT", true, true, 0, 22},
		{"QUIT", true, true, 300, 23},
		{"QUIT", true, true, 1000, 24},
		{"ABRT", false, false, 0, 25},
		{"TERM", false, true, 0, 26},
		{"TERM", false, true, 300, 27},
		{"TERM", false, true, 1000, 28},
		{"TERM", true, false, 0, 29},
		{"INT", false, false, 0, 30},
	},
	"format3-async": {
		{"KILL", true, false, 0, 31},
		{"KILL", true, true, 0, 32},
		{"KILL", true, true, 300, 33},
		{"KILL", true, true, 1000, 34},
		{"HUP", true, false, 0, 35},
		{"QUIT", true, true, 0, 36},
		{"QUIT", true, true, 300, 37},
		{"QUIT", true, true, 1000, 38},
		{"ABRT", true, false, 0, 39},
		{"TERM", false, true, 0, 40},
		{"TERM", false, true, 300, 41},
		{"TERM", false, true, 1000, 42},
		{"TERM", true, false, 0, 43},
		{"INT", false, false, 0, 44},
	},
}

// pause returns not before d is over. On Linux a time.Sleep below 1 ms lasts
// about 1 ms, and by then the answer to a call is there. So the end of the wait
// asks the clock again and again.
func pause(d time.Duration) {
	const awake = 2 * time.Millisecond
	start := time.Now()
	if d > awake {
		time.Sleep(d - awake)
	}
	for time.Since(start) < d {
	}
}

func TestAPauseIsNotLongerThanItMustBe(t *testing.T) {
	const short = 200 * time.Microsecond
	shortest := time.Hour
	for range 20 {
		start := time.Now()
		pause(short)
		took := time.Since(start)
		if took < short {
			t.Errorf("a pause of %s took %s", short, took)
		}
		shortest = min(shortest, took)
	}
	// Another process can make one of them longer, but hardly all.
	if shortest >= 900*time.Microsecond {
		t.Errorf("the shortest of 20 pauses of %s took %s, want less than 900 µs", short, shortest)
	}

	const long = 5 * time.Millisecond
	start := time.Now()
	pause(long)
	if took := time.Since(start); took < long {
		t.Errorf("a pause of %s took %s", long, took)
	}
}

func doCrash(signal string, isLost, isDuring bool) harness.Op {
	return harness.Op{Kind: harness.OpCrash, Signal: signal, Lost: isLost, During: isDuring}
}

// isCleanStop says whether strata stops cleanly after a signal, so that nothing
// that it has is lost. After every other signal it is a crash.
func isCleanStop(signal string) bool {
	return signal == "TERM" || signal == "INT"
}

// crashEvent names the rule for what is wrong after a crash with a client that
// stays.
func crashEvent(signal string) string {
	if isCleanStop(signal) {
		return "M7"
	}
	return "C1"
}

// secondError gives the error that is legal beside success for a call that was
// in flight, or "". strata made the call before the crash, and the client sent
// it again, since no answer came. An exclusive create knows its own file.
func secondError(op harness.Op) string {
	switch op.Kind {
	case harness.OpMkdir, harness.OpSymlink:
		return "EEXIST"
	case harness.OpUnlink, harness.OpRmdir:
		return "ENOENT"
	case harness.OpRename:
		if op.Path != op.To {
			return "ENOENT"
		}
	}
	return ""
}

// crashNow makes the crash that still waits for a call, without one.
func (r *runner) crashNow() bool {
	crash := r.waiting
	if crash == nil {
		return true
	}
	r.waiting = nil
	return r.crash(*crash, nil)
}

// crash ends strata, while call runs if it is not nil. With a lost client the
// history ends here, so it gives false.
func (r *runner) crash(op harness.Op, call *harness.Op) bool {
	if r.isOver() {
		return false
	}
	n := r.n
	r.n++
	if call == nil {
		// So a history that is run again from its file does the same.
		op.During, op.Delay = false, 0
	}
	r.out.Ran = append(r.out.Ran, op)
	var want harness.Result
	if call != nil {
		r.out.Ran = append(r.out.Ran, *call)
		r.n++
		want, _ = r.m.expect(*call)
	}
	got, err := r.d.Crash(op, call)
	if err != nil {
		f := asFailure(err)
		if f.Class == harness.ClassWrong {
			// Only a clean stop can be wrong here. The step must say so, since no strata
			// runs after it.
			named := *f
			named.Step = n
			return r.fail(&named)
		}
		return r.fail(atStep(n, f))
	}
	if op.Lost {
		s, isDone := r.lookAround()
		if !isDone {
			return false
		}
		w := newWorld(r.past, call, !r.isAsync || isCleanStop(op.Signal))
		if f := w.judge(s); f != nil {
			return r.fail(f)
		}
		return false
	}

	r.past = append(r.past, op)
	r.m.after(crashEvent(op.Signal))
	if call == nil {
		return true
	}
	if want.Errno == "" && got.Errno != "" && got.Errno == secondError(*call) {
		got = want
	}
	if f := r.m.take(*call, want, got); f != nil {
		f.Step = n + 1
		return r.fail(f)
	}
	r.past = append(r.past, *call)
	return true
}

// crashKinds are the calls that a crash mostly comes after or into.
var crashKinds = []harness.OpKind{
	harness.OpCreate, harness.OpMkdir, harness.OpSymlink, harness.OpUnlink, harness.OpRmdir,
	harness.OpRename, harness.OpChmod, harness.OpTruncate, harness.OpFsync, harness.OpClose,
}

// crashPlaces gives every place at which a crash of a row can be put into a
// history, and the same places by the kind of the call beside them. That call
// succeeds. If the client stays, no call in flight moves an open file.
func crashPlaces(ops []harness.Op, row crashRow) (all []int, byKind map[harness.OpKind][]int) {
	byKind = map[harness.OpKind][]int{}
	m := newModel()
	for i, op := range ops {
		want, ok := m.expect(op)
		if !ok || want.Errno != "" {
			continue
		}
		isLeftOut := row.isDuring && !row.isLost && m.movesOpenFile(op)
		m.apply(op)
		place := i + 1
		if row.isDuring {
			place = i
		}
		if isLeftOut || place < firstCrash || place > lastCrash || (op.Kind == harness.OpRename && op.Path == op.To) {
			continue
		}
		all = append(all, place)
		byKind[op.Kind] = append(byKind[op.Kind], place)
	}
	return all, byKind
}

// drawCrash gives the history of a seed with a crash in the place of the
// restart. It uses only PCG.Uint64, as draw does.
func drawCrash(seed uint64, row crashRow) []harness.Op {
	ops := slices.DeleteFunc(draw(seed), func(op harness.Op) bool { return op.Kind == harness.OpRestart })
	h := fnv.New64a()
	h.Write([]byte(row.name()))
	d := &drawer{pcg: rand.NewPCG(seed, h.Sum64())}

	all, byKind := crashPlaces(ops, row)
	var kinds []harness.OpKind
	for _, k := range crashKinds {
		if len(byKind[k]) > 0 {
			kinds = append(kinds, k)
		}
	}
	places := all
	if len(kinds) > 0 && d.n(8) != 0 {
		places = byKind[kinds[d.n(len(kinds))]]
	}
	crash := doCrash(row.signal, row.isLost, row.isDuring)
	place := places[d.n(len(places))]
	if row.isDuring {
		crash.Delay = int64(d.n(int(row.longest) + 1))
	}
	return slices.Insert(ops, place, crash)
}

func TestTheRowsOfTheCrashes(t *testing.T) {
	want := map[string][]string{
		"format3": {
			"KILL stays",
			"KILL stays during a call, at most 0 us",
			"KILL stays during a call, at most 300 us",
			"KILL stays during a call, at most 1000 us",
			"KILL lost",
			"KILL lost during a call, at most 0 us",
			"KILL lost during a call, at most 300 us",
			"KILL lost during a call, at most 1000 us",
			"HUP stays during a call, at most 0 us",
			"HUP stays during a call, at most 300 us",
			"HUP stays during a call, at most 1000 us",
			"QUIT lost during a call, at most 0 us",
			"QUIT lost during a call, at most 300 us",
			"QUIT lost during a call, at most 1000 us",
			"ABRT stays",
			"TERM stays during a call, at most 0 us",
			"TERM stays during a call, at most 300 us",
			"TERM stays during a call, at most 1000 us",
			"TERM lost",
			"INT stays",
		},
		"format3-async": {
			"KILL lost",
			"KILL lost during a call, at most 0 us",
			"KILL lost during a call, at most 300 us",
			"KILL lost during a call, at most 1000 us",
			"HUP lost",
			"QUIT lost during a call, at most 0 us",
			"QUIT lost during a call, at most 300 us",
			"QUIT lost during a call, at most 1000 us",
			"ABRT lost",
			"TERM stays during a call, at most 0 us",
			"TERM stays during a call, at most 300 us",
			"TERM stays during a call, at most 1000 us",
			"TERM lost",
			"INT stays",
		},
	}
	firstSeed := map[string]uint64{"format3": 11, "format3-async": 31}
	seeds := map[uint64]bool{}
	for _, k := range kinds {
		var names []string
		for i, row := range crashRows[k.name] {
			names = append(names, row.name())
			if seeds[row.seed] {
				t.Errorf("%s, %s: the seed %d is taken", k.name, row.name(), row.seed)
			}
			seeds[row.seed] = true
			if want := firstSeed[k.name] + uint64(i); row.seed != want {
				t.Errorf("%s, %s: the seed is %d, want %d", k.name, row.name(), row.seed, want)
			}
			if !row.isDuring && row.longest != 0 {
				t.Errorf("%s, %s: no call is in flight, and the longest delay is %d", k.name, row.name(), row.longest)
			}
			if k.isAsync() && !row.isLost && !isCleanStop(row.signal) {
				t.Errorf("%s, %s: that kind does not promise this", k.name, row.name())
			}
		}
		if !equal(names, want[k.name]) {
			t.Errorf("%s has the rows %q, want %q", k.name, names, want[k.name])
		}
	}
}

// countMovers gives the number of calls that move an open file and that the draw
// of a row can take as the call in flight. It looks at each place and not only
// at the one that a seed takes, so a few seeds are enough.
func countMovers(history []harness.Op, row crashRow) int {
	all, _ := crashPlaces(history, row)
	n := 0
	m := newModel()
	for i, op := range history {
		if m.movesOpenFile(op) && slices.Contains(all, i) {
			n++
		}
		if want, ok := m.expect(op); ok && want.Errno == "" {
			m.apply(op)
		}
	}
	return n
}

func TestTheDrawOfACrash(t *testing.T) {
	const seeds = 5
	total, mostly := 0, 0
	delays := map[int64]bool{}
	var wholes [][]harness.Op
	for seed := uint64(1); seed <= seeds; seed++ {
		wholes = append(wholes, draw(seed))
	}
	for _, k := range kinds {
		for _, row := range crashRows[k.name] {
			places := map[int]bool{}
			movers := 0
			var longest int64
			for seed := uint64(1); seed <= seeds; seed++ {
				ops := drawCrash(seed, row)
				if !reflect.DeepEqual(ops, drawCrash(seed, row)) {
					t.Errorf("%s, seed %d gives two histories", row.name(), seed)
				}
				at := slices.IndexFunc(ops, func(op harness.Op) bool { return op.Kind == harness.OpCrash })
				if at < 100 || at > 350 {
					t.Fatalf("%s, seed %d: the crash is at %d, want 100 to 350", row.name(), seed, at)
				}
				places[at] = true
				crash := ops[at]
				if crash.Signal != row.signal || crash.Lost != row.isLost || crash.During != row.isDuring {
					t.Errorf("%s, seed %d: got the crash %s", row.name(), seed, show(crash))
				}
				if crash.Delay < 0 || crash.Delay > row.longest || (!row.isDuring && crash.Delay != 0) {
					t.Errorf("%s, seed %d: the delay is %d", row.name(), seed, crash.Delay)
				}
				if row.isDuring {
					delays[crash.Delay] = true
				}
				longest = max(longest, crash.Delay)

				whole := wholes[seed-1]
				rest := concat(ops[:at], ops[at+1:])
				if !equal(rest, concat(whole[:restartStep], whole[restartStep+1:])) {
					t.Errorf("%s, seed %d: without the crash it is not the history of the seed without its restart", row.name(), seed)
				}
				if row.isDuring {
					movers += countMovers(rest, row)
				}

				next := at - 1
				if row.isDuring {
					next = at + 1
				}
				m := newModel()
				for i, op := range ops[:next] {
					if i == at {
						continue
					}
					if want, ok := m.expect(op); ok && want.Errno == "" {
						m.apply(op)
					}
				}
				if want, ok := m.expect(ops[next]); !ok || want.Errno != "" {
					t.Errorf("%s, seed %d: the call beside the crash does not succeed: %s", row.name(), seed, show(ops[next]))
				}
				if row.isDuring && !row.isLost && m.movesOpenFile(ops[next]) {
					t.Errorf("%s, seed %d: the client stays, and the call in flight moves an open file: %s", row.name(), seed, show(ops[next]))
				}
				total++
				if slices.Contains(crashKinds, ops[next].Kind) {
					mostly++
				}
			}
			if len(places) < 2 {
				t.Errorf("%s: %d seeds give one place", row.name(), seeds)
			}
			if row.longest == 1000 && longest <= 300 {
				t.Errorf("%s: the longest delay of %d seeds is %d, want one above 300", row.name(), seeds, longest)
			}
			// The rows with a lost client show that the histories have such calls.
			if row.isDuring && (movers > 0) != row.isLost {
				t.Errorf("%s: the draw can take %d calls that move an open file, want some only if the client is lost", row.name(), movers)
			}
		}
	}
	if mostly*2 <= total {
		t.Errorf("%d of %d crashes are beside a call that they should mostly be beside", mostly, total)
	}
	if len(delays) < 10 {
		t.Errorf("only %d different delays were drawn", len(delays))
	}
}

// answering is a device that gives a made-up answer to the call in flight. The
// call is made all the same.
type answering struct {
	device
	isMadeUp bool
	errno    string
}

func (d answering) Crash(op harness.Op, call *harness.Op) (harness.Result, error) {
	res, err := d.device.Crash(op, call)
	if d.isMadeUp && call != nil {
		res = harness.Result{Errno: d.errno}
	}
	return res, err
}

func TestTheCallInFlightWhenTheClientStays(t *testing.T) {
	before := concat(ops(doMkdir("d"), doMkdir("e"), doSymlink("l", "x")), store("f", 10, 1), store("g", 20, 2),
		ops(doCreate("open", 0), doWrite(0, 0, 10, 3)))
	cases := []struct {
		call harness.Op
		// first is the result without a crash, and second the other legal one.
		first, second string
	}{
		{doMkdir("n"), "", "EEXIST"},
		{doSymlink("n", "x"), "", "EEXIST"},
		{doPath(harness.OpUnlink, "f"), "", "ENOENT"},
		{doPath(harness.OpUnlink, "l"), "", "ENOENT"},
		{doPath(harness.OpRmdir, "e"), "", "ENOENT"},
		{doRename("f", "n"), "", "ENOENT"},
		{doRename("f", "g"), "", "ENOENT"},
		{doRename("d", "n"), "", "ENOENT"},
		{doRename("f", "f"), "", ""},
		{doCreate("n", 1), "", ""},
		{harness.Op{Kind: harness.OpOpen, Path: "f", Slot: 1}, "", ""},
		{harness.Op{Kind: harness.OpOpenTrunc, Path: "n", Slot: 1, Mode: 0o600}, "", ""},
		{harness.Op{Kind: harness.OpOpenTrunc, Path: "f", Slot: 1, Mode: 0o600}, "", ""},
		{doClose(0), "", ""},
		{doWrite(0, 5, 10, 4), "", ""},
		{doRead(0, 0, 10), "", ""},
		{harness.Op{Kind: harness.OpAppend, Path: "f", Len: 5, Fill: 4}, "", ""},
		{harness.Op{Kind: harness.OpFsync, Slot: 0}, "", ""},
		{doFtruncate(0, 4), "", ""},
		{doTruncate("f", 4), "", ""},
		{doChmod("f", 0o600), "", ""},
		{doPath(harness.OpLstat, "f"), "", ""},
		{doPath(harness.OpReadlink, "l"), "", ""},
		{doPath(harness.OpList, ""), "", ""},
		{doPath(harness.OpReadAll, "f"), "", ""},
		// The model says that these fail, so only that error is legal.
		{doMkdir("d"), "EEXIST", ""},
		{doMkdir("x/y"), "ENOENT", ""},
		{doPath(harness.OpUnlink, "x"), "ENOENT", ""},
		{doPath(harness.OpUnlink, "d"), "EISDIR", ""},
		{doRename("x", "n"), "ENOENT", ""},
	}
	seen := map[harness.OpKind]bool{}
	for _, c := range cases {
		seen[c.call.Kind] = true
		for signal, event := range map[string]string{"KILL": "C1", "HUP": "C1", "QUIT": "C1", "ABRT": "C1", "TERM": "M7", "INT": "M7"} {
			t.Run(signal+" "+show(c.call), func(t *testing.T) {
				// The new mount at the end compares everything, so it shows whether the
				// model has made the change.
				history := concat(before, ops(doCrash(signal, false, true), c.call, harness.Op{Kind: harness.OpRemount}))
				run := func(isMadeUp bool, errno string) attempt {
					return runHistory(answering{device: &memory{m: newModel()}, isMadeUp: isMadeUp, errno: errno}, history, never)
				}
				if a := run(false, ""); a.Failure != nil {
					t.Fatalf("the right result is refused: %s: %s", a.Failure.Rule, a.Failure.Text)
				}
				if c.second != "" {
					if a := run(true, c.second); a.Failure != nil {
						t.Errorf("%s is refused: %s: %s", c.second, a.Failure.Rule, a.Failure.Text)
					}
				}
				for _, errno := range []string{"EEXIST", "ENOENT", "EIO", ""} {
					if errno == c.first || errno == c.second {
						continue
					}
					a := run(true, errno)
					if !a.isWrong() {
						t.Errorf("%s is accepted: %v", errnoText(errno), a.Failure)
						continue
					}
					if a.Failure.Rule != event || a.Failure.Step != len(before)+1 {
						t.Errorf("%s: got %s at step %d, want %s at step %d: %s", errnoText(errno), a.Failure.Rule, a.Failure.Step, event, len(before)+1, a.Failure.Text)
					}
				}
			})
		}
	}
	for _, w := range weights {
		if !seen[w.kind] {
			t.Errorf("no case for %s", w.kind)
		}
	}
}

// failAt answers every call of one kind on one path with an error.
func failAt(kind harness.OpKind, path, errno string) func(device, harness.Op) (harness.Result, bool, error) {
	return func(_ device, op harness.Op) (harness.Result, bool, error) {
		return harness.Result{Errno: errno}, op.Kind == kind && op.Path == path, nil
	}
}

func TestASecondErrorNeedsACallInFlight(t *testing.T) {
	cases := []struct {
		name  string
		crash []harness.Op
	}{
		{"no call in flight", ops(doCrash("KILL", false, false))},
		{"another call in flight", ops(doCrash("KILL", false, true), doPath(harness.OpList, ""))},
	}
	for _, c := range cases {
		for _, bad := range []struct {
			call  harness.Op
			errno string
		}{
			{doMkdir("n"), "EEXIST"},
			{doPath(harness.OpUnlink, "f"), "ENOENT"},
			{doRename("f", "n"), "ENOENT"},
		} {
			d := liar{device: &memory{m: newModel()}, lie: failAt(bad.call.Kind, bad.call.Path, bad.errno)}
			a := runHistory(d, concat(touch("f"), c.crash, ops(bad.call)), never)
			if !a.isWrong() || a.Failure.Rule != "C1" {
				t.Errorf("%s: %s gives %s, and the run has %v, want a wrong result by C1", c.name, show(bad.call), bad.errno, a.Failure)
			}
		}
	}
}

func TestWhatACrashLosesWhileTheClientStays(t *testing.T) {
	for signal, event := range map[string]string{"KILL": "C1", "TERM": "M7"} {
		history := concat(ops(doMkdir("d")), store("f", 10, 1), ops(doCrash(signal, false, false), doPath(harness.OpLstat, "d")))
		d := liar{device: &memory{m: newModel()}, lie: failAt(harness.OpLstat, "d", "ENOENT")}
		if a := runHistory(d, history, never); !a.isWrong() || a.Failure.Rule != event {
			t.Errorf("a directory is gone after %s: got %v, want a wrong result by %s", signal, a.Failure, event)
		}
		// A change after the crash names its own rule again.
		history = concat(store("f", 10, 1), ops(doCrash(signal, false, false), doTruncate("f", 4), doPath(harness.OpLstat, "f")))
		if a := runHistory(liar{device: &memory{m: newModel()}, lie: ignoreCut}, history, never); !a.isWrong() || a.Failure.Rule != "M2" {
			t.Errorf("a cut after %s was lost: got %v, want a wrong result by M2", signal, a.Failure)
		}
	}
}

func TestACrashWaitsForThePossibleCall(t *testing.T) {
	impossible := doPath(harness.OpUnlink, "open")
	restart, remount := harness.Op{Kind: harness.OpRestart}, harness.Op{Kind: harness.OpRemount}
	during := doCrash("KILL", false, true)
	during.Delay = 700
	alone := doCrash("KILL", false, false)
	lostDuring := during
	lostDuring.Lost = true
	before := ops(doCreate("open", 0))
	const list = harness.OpList

	// A client that stays cannot have the rename of an open file in flight.
	renames := []struct {
		name  string
		first []harness.Op
		after []harness.Op
		want  []harness.Op
	}{
		{"a rename of an open file", nil,
			ops(during, doRename("open", "n"), doMkdir("a")), ops(during, doMkdir("a"))},
		{"a rename of a directory with an open file", ops(doMkdir("d"), doCreate("d/f", 1)),
			ops(during, doRename("d", "n"), doMkdir("a")), ops(during, doMkdir("a"))},
		{"only a rename of an open file", nil,
			ops(during, doRename("open", "n")), ops(alone)},
		{"a rename of an open file, and the client is lost", nil,
			ops(lostDuring, doRename("open", "n"), doMkdir("a")), ops(lostDuring, doRename("open", "n"))},
		{"a rename of a directory with an open file, and the client is lost", ops(doMkdir("d"), doCreate("d/f", 1)),
			ops(lostDuring, doRename("d", "n"), doMkdir("a")), ops(lostDuring, doRename("d", "n"))},
		{"a rename of a closed file", touch("c"),
			ops(during, doRename("c", "n"), doMkdir("a")), ops(during, doRename("c", "n"), doMkdir("a"))},
		{"a rename of a directory beside an open file", ops(doMkdir("d"), doCreate("dd", 1)),
			ops(during, doRename("d", "n"), doMkdir("a")), ops(during, doRename("d", "n"), doMkdir("a"))},
		{"a rename of a directory with an open file onto its own name", ops(doMkdir("d"), doCreate("d/f", 1)),
			ops(during, doRename("d", "d"), doMkdir("a")), ops(during, doRename("d", "d"), doMkdir("a"))},
	}

	cases := []struct {
		name  string
		after []harness.Op
		// want has the calls after before, but not the closes and the reads that
		// the suite adds.
		want []harness.Op
	}{
		{"the next call", ops(during, doMkdir("a"), doMkdir("b")), ops(during, doMkdir("a"), doMkdir("b"))},
		{"a call that is not possible comes first", ops(during, impossible, doRead(3, 0, 1), doMkdir("a")), ops(during, doMkdir("a"))},
		{"a call that fails", ops(during, doMkdir("x/y")), ops(during, doMkdir("x/y"))},
		{"a restart", ops(during, impossible, restart, doMkdir("a")), ops(alone, restart, doMkdir("a"))},
		{"a new mount", ops(during, remount), ops(alone, remount)},
		{"the end", ops(during), ops(alone)},
		{"the end after a call that is not possible", ops(during, impossible), ops(alone)},
		{"no wait", ops(alone, doMkdir("a")), ops(alone, doMkdir("a"))},
		{"two crashes", ops(during, during, doMkdir("a")), ops(alone, during, doMkdir("a"))},
	}
	// check looks at the calls without those that the suite can add, and at the
	// steps with all of them.
	check := func(t *testing.T, history, want []harness.Op) {
		t.Helper()
		d := &recorder{device: &memory{m: newModel()}}
		a := runHistory(d, history, never)
		if a.Failure != nil {
			t.Fatal(a.Failure.Text)
		}
		withoutAdded := func(calls []harness.Op) []harness.Op {
			return slices.DeleteFunc(slices.Clone(calls), func(op harness.Op) bool {
				return op.Kind == harness.OpClose || op.Kind == harness.OpLstat || op.Kind == list || op.Kind == harness.OpReadAll
			})
		}
		if got, want := withoutAdded(d.calls), withoutAdded(want); !equal(got, want) {
			t.Errorf("got the calls %+v, want %+v", got, want)
		}
		if !equal(a.Ran, want) {
			t.Errorf("got the steps %+v, want %+v", a.Ran, want)
		}
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) { check(t, concat(before, c.after), concat(before, c.want)) })
	}
	for _, c := range renames {
		t.Run(c.name, func(t *testing.T) { check(t, concat(before, c.first, c.after), concat(before, c.first, c.want)) })
	}
}

func TestAHistoryEndsWithALostClient(t *testing.T) {
	before := concat(store("f", 10, 1), ops(doMkdir("d"), doSymlink("d/l", "x"), doCreate("open", 0)))
	for _, isDuring := range []bool{false, true} {
		crash := doCrash("KILL", true, isDuring)
		d := &recorder{device: &memory{m: newModel()}}
		after := ops(doChmod("f", 0o600), doMkdir("never"), harness.Op{Kind: harness.OpRestart}, harness.Op{Kind: harness.OpRemount})
		a := runHistory(d, concat(before, ops(crash), after), never)
		if a.Failure != nil {
			t.Fatalf("nothing is lost, and the result is %s: %s", a.Failure.Rule, a.Failure.Text)
		}
		ran := concat(before, ops(crash))
		if isDuring {
			ran = append(ran, after[0])
		}
		if !equal(a.Ran, ran) {
			t.Errorf("got the steps %+v, want %+v", a.Ran, ran)
		}
		reads := ops(doPath(harness.OpList, ""),
			doPath(harness.OpLstat, "d"), doPath(harness.OpLstat, "f"), doPath(harness.OpReadAll, "f"),
			doPath(harness.OpLstat, "open"), doPath(harness.OpReadAll, "open"),
			doPath(harness.OpList, "d"), doPath(harness.OpLstat, "d/l"), doPath(harness.OpReadlink, "d/l"))
		if want := concat(ran, reads); !equal(d.calls, want) {
			t.Errorf("got the calls %+v, want %+v", d.calls, want)
		}
	}
}

func TestTheTimeCanBeOverAtACrash(t *testing.T) {
	for _, isDuring := range []bool{false, true} {
		// A crash with its call is one step, and the recorder counts two calls.
		steps := ops(doMkdir("a"), doCrash("KILL", true, isDuring), doMkdir("b"))
		for allowed := range 8 {
			d := &recorder{device: &memory{m: newModel()}}
			started := 0
			d.before = func() { started++ }
			a := runHistory(d, steps, func() bool { return started >= allowed })
			// mkdir, the crash, list, and lstat and list for each directory.
			all := 5
			if isDuring {
				all = 7
			}
			if started != min(allowed, all) || a.CutOff != (allowed < all) {
				t.Errorf("during is %v, %d steps are allowed: %d started, cut off is %v", isDuring, allowed, started, a.CutOff)
			}
			hasCrash := slices.ContainsFunc(concat(d.calls, a.Ran), func(op harness.Op) bool { return op.Kind == harness.OpCrash })
			if hasCrash != (allowed >= 2) {
				t.Errorf("during is %v, %d steps are allowed: there was a crash: %v", isDuring, allowed, hasCrash)
			}
		}
	}
}

func TestAFailedCrashNamesItsStep(t *testing.T) {
	cases := []struct {
		name  string
		class harness.Class
		has   int
		want  int
	}{
		{"a clean stop that is wrong", harness.ClassWrong, -1, 1},
		// The harness may name the call in flight, but no strata runs after this.
		{"a clean stop that is wrong at another step", harness.ClassWrong, 2, 1},
		{"strata does not start", harness.ClassEnded, -1, 1},
		{"the call in flight hangs", harness.ClassHang, 2, 2},
	}
	for _, c := range cases {
		for _, isLost := range []bool{false, true} {
			f := &harness.Failure{Class: c.class, Step: c.has, Rule: "M7", Text: "made up"}
			history := ops(doCreate("f", 0), doCrash("TERM", isLost, true), doMkdir("a"))
			a := runHistory(&broken{device: &memory{m: newModel()}, err: f}, history, never)
			if a.Failure == nil || a.Failure.Class != c.class || a.Failure.Text != f.Text || a.Failure.Step != c.want {
				t.Errorf("%s: got %+v, want the failure at step %d", c.name, a.Failure, c.want)
				continue
			}
			if f.Step != c.has {
				t.Errorf("%s: the failure of the device was changed: its step is %d", c.name, f.Step)
			}
			a.Steps = stepsOf(answered(history[0], ""), harness.Step{Op: history[1]}, harness.Step{Op: history[2]})
			e := &madeUpEnding{}
			endRun(e, a, never, noLog(t))
			if len(e.calls) != 0 {
				t.Errorf("%s: no strata runs, and the end has the calls %v", c.name, e.calls)
			}
		}
	}
}

func TestTheEndAfterALostClient(t *testing.T) {
	steps := stepsOf(answered(doCreate("f", 3), ""), harness.Step{Op: doCrash("KILL", true, false)}, answered(doPath(harness.OpList, ""), ""))
	good := attempt{Steps: steps}
	wrong := attempt{Steps: steps, Failure: &harness.Failure{Class: harness.ClassWrong, Step: 2, Rule: "C2", Text: "made up"}}
	for _, a := range []attempt{good, wrong} {
		e := &madeUpEnding{}
		got := endRun(e, a, never, noLog(t))
		if !equal(e.calls, endCalls) || !reflect.DeepEqual(got, a) {
			t.Errorf("got the calls %v and %+v, want %v and no change", e.calls, got, endCalls)
		}
	}
}

func TestEveryPartOfAHistoryWithACrashIsAHistory(t *testing.T) {
	const parts = 4
	hasMoved := false
	for _, k := range kinds {
		for _, row := range crashRows[k.name] {
			whole := drawCrash(row.seed, row)
			rng := rand.New(rand.NewPCG(row.seed, 99))
			for i := range parts {
				var part []harness.Op
				for _, op := range whole {
					// Part 0 is the whole history. The crash stays, since without it this
					// is TestEveryPartOfAHistoryIsAHistory.
					if op.Kind == harness.OpCrash || rng.IntN(parts) >= i {
						part = append(part, op)
					}
				}
				d := &memory{m: newModel()}
				a := runHistoryOf(d, part, k.isAsync(), never)
				if a.Failure != nil {
					t.Fatalf("%s, %s, part %d: %s %s: %s", k.name, row.name(), i, a.Failure.Class, a.Failure.Rule, a.Failure.Text)
				}
				at := slices.IndexFunc(a.Ran, func(op harness.Op) bool { return op.Kind == harness.OpCrash })
				if at < 0 {
					t.Fatalf("%s, %s, part %d: there was no crash", k.name, row.name(), i)
				}
				from := slices.IndexFunc(part, func(op harness.Op) bool { return op.Kind == harness.OpCrash })
				hasMoved = hasMoved || (row.isDuring && a.Ran[at].During && a.Ran[at+1] != part[from+1])
				if row.isLost {
					continue
				}
				if got, want := a.end.fingerprint(), d.m.fingerprint(); got != want {
					t.Fatalf("%s, %s, part %d: the model has:\n%s\nthe device has:\n%s", k.name, row.name(), i, got, want)
				}
			}
		}
	}
	if !hasMoved {
		t.Error("no crash had to wait for a later call, so this test showed less than it should")
	}
}

func TestAFaultOfACrashIsShrunk(t *testing.T) {
	// d is lost by each crash with a lost client.
	history := concat(store("f", 10, 1), ops(doMkdir("d"), doMkdir("e"), doCrash("KILL", true, true), doMkdir("g"), doMkdir("h")))
	try := func(part []harness.Op, isLate func() bool) attempt {
		d := &wreck{device: &memory{m: newModel()}}
		d.onCrash = func() {
			tree := d.device.(*memory).m
			delete(tree.root.kids, "d")
		}
		return runHistory(d, part, isLate)
	}
	first := try(history, never)
	if !first.isWrong() || first.Failure.Rule != "C2" {
		t.Fatalf("a lost directory was not found: %v", first.Failure)
	}
	s, _ := shrinkFault(first, try, faultTime)
	want := ops(doMkdir("d"), doCrash("KILL", true, false))
	if !equal(s.Ran, want) || s.Failure.Rule != "C2" {
		t.Errorf("the shortest history is %+v by %s, want %+v by C2", s.Ran, s.Failure.Rule, want)
	}
}
