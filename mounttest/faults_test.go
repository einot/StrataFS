package mounttest

// The patches that make a strata with a fault fit, and what they make builds.
// The histories for the strata that answers late, and what shows that it stored
// a call. This needs no mount. TestFaults and TestACallStoredAndNotAnswered in
// suite_test.go run these builds.
//
// Spec: ADR 0075 §9, §8 (the legal results of a call in flight)

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"stratafs.test/mounttest/harness"
)

const (
	// A cut is answered and not made.
	lostTruncate = "lost-truncate"
	// A change of the namespace is answered before it is stored.
	answerBeforeStored = "answer-before-stored"
	// A change is stored, and answered 1 s later. That strata is right.
	lateAnswer = "late-answer"
)

// storedCase is a crash that comes after a call was stored and before it is
// answered.
type storedCase struct {
	name   string
	isLost bool
	before []harness.Op
	call   harness.Op

	// result is what the call gives after the new start if the client stays: an
	// error, or "" for success.
	result string

	// If the client is lost, the first listing of the root has entry or not.
	entry    string
	isListed bool
}

var storedCases = []storedCase{
	{name: "mkdir, the client stays", call: doMkdir("d"), result: "EEXIST"},
	{name: "symlink, the client stays", call: doSymlink("l", "x"), result: "EEXIST"},
	{name: "rmdir, the client stays", before: ops(doMkdir("d")), call: doPath(harness.OpRmdir, "d"), result: "ENOENT"},
	{name: "unlink, the client stays", before: ops(doSymlink("l", "x")), call: doPath(harness.OpUnlink, "l"), result: "ENOENT"},
	{name: "rename, the client stays", before: ops(doSymlink("l", "x")), call: doRename("l", "m"), result: "ENOENT"},
	// An exclusive create knows its own file, so nothing shows that it was stored.
	{name: "create, the client stays", call: doCreate("f", 0)},
	{name: "mkdir, the client is lost", isLost: true, call: doMkdir("d"), entry: "d", isListed: true},
	{name: "unlink, the client is lost", isLost: true, before: ops(doSymlink("l", "x")), call: doPath(harness.OpUnlink, "l"), entry: "l"},
	{name: "create, the client is lost", isLost: true, call: doCreate("f", 0), entry: "f", isListed: true},
}

// history has the signal in the middle of the second for which strata holds the
// answer back.
func (c storedCase) history() []harness.Op {
	crash := doCrash("KILL", c.isLost, true)
	crash.Delay = 500000
	list := concat(c.before, ops(crash, c.call))
	if !c.isLost {
		list = append(list, harness.Op{Kind: harness.OpRemount})
	}
	return list
}

// isStored says whether the steps of a run show that strata stored the call
// before the crash. Without the result that shows it, they do not.
func (c storedCase) isStored(steps []harness.Step) bool {
	at := slices.IndexFunc(steps, func(s harness.Step) bool { return s.Op.Kind == harness.OpCrash })
	if at < 0 {
		return false
	}
	after := steps[at+1:]
	if !c.isLost {
		// The call in flight is the step after the crash.
		if len(after) == 0 || after[0].Op.Kind != c.call.Kind || after[0].Op.Path != c.call.Path {
			return false
		}
		return after[0].Result != nil && after[0].Result.Errno == c.result
	}
	first := slices.IndexFunc(after, func(s harness.Step) bool { return s.Op.Kind == harness.OpList && s.Op.Path == "" })
	if first < 0 || after[first].Result == nil || after[first].Result.Errno != "" {
		return false
	}
	hasEntry := slices.ContainsFunc(after[first].Result.Entries, func(e harness.Entry) bool { return e.Name == c.entry })
	return hasEntry == c.isListed
}

func TestWhatShowsThatACallWasStored(t *testing.T) {
	root := doPath(harness.OpList, "")
	listing := func(names ...string) harness.Step {
		res := &harness.Result{}
		for _, name := range names {
			res.Entries = append(res.Entries, harness.Entry{Name: name, Type: typeFile})
		}
		return harness.Step{Op: root, Result: res}
	}
	// The steps that show it, or not, are written down here, and not taken from
	// the cases.
	unlink, rmdir := doPath(harness.OpUnlink, "l"), doPath(harness.OpRmdir, "d")
	tests := []struct {
		name         string
		right, wrong harness.Step
	}{
		{"mkdir, the client stays", answered(doMkdir("d"), "EEXIST"), answered(doMkdir("d"), "")},
		{"symlink, the client stays", answered(doSymlink("l", "x"), "EEXIST"), answered(doSymlink("l", "x"), "")},
		{"rmdir, the client stays", answered(rmdir, "ENOENT"), answered(rmdir, "")},
		{"unlink, the client stays", answered(unlink, "ENOENT"), answered(unlink, "")},
		{"rename, the client stays", answered(doRename("l", "m"), "ENOENT"), answered(doRename("l", "m"), "")},
		{"create, the client stays", answered(doCreate("f", 0), ""), answered(doCreate("f", 0), "EEXIST")},
		{"mkdir, the client is lost", listing("a", "d"), listing("a")},
		{"unlink, the client is lost", listing("a"), listing("a", "l")},
		{"create, the client is lost", listing("a", "f"), listing("a")},
	}
	if len(tests) != len(storedCases) {
		t.Fatalf("there are %d cases, and %d are tested", len(storedCases), len(tests))
	}
	for i, c := range storedCases {
		one := tests[i]
		if c.name != one.name {
			t.Fatalf("case %d is %q, want %q", i, c.name, one.name)
		}
		t.Run(c.name, func(t *testing.T) {
			crash := harness.Step{Op: doCrash("KILL", c.isLost, true)}
			var start []harness.Step
			for _, op := range c.before {
				start = append(start, answered(op, ""))
			}
			begin := concat(start, []harness.Step{crash})
			if c.isLost {
				// The call in flight never has a result, and other reads tell nothing.
				begin = append(begin, harness.Step{Op: c.call}, answered(doPath(harness.OpList, "sub"), ""))
			}
			noResult := harness.Step{Op: one.right.Op}
			failed := answered(one.right.Op, "EIO")
			for _, s := range []struct {
				name  string
				steps []harness.Step
				want  bool
			}{
				{"the right result", concat(begin, []harness.Step{one.right}), true},
				{"the wrong result", concat(begin, []harness.Step{one.wrong}), false},
				{"another error", concat(begin, []harness.Step{failed}), false},
				{"a step without a result", concat(begin, []harness.Step{noResult}), false},
				{"no such step", begin, false},
				{"the right result only before the crash", concat([]harness.Step{one.right}, begin), false},
				{"the right result only later", concat(begin, []harness.Step{one.wrong, one.right}), false},
				{"no crash", concat(start, []harness.Step{one.right}), false},
				{"no steps", nil, false},
			} {
				if got := c.isStored(stepsOf(s.steps...)); got != s.want {
					t.Errorf("%s: got %v, want %v", s.name, got, s.want)
				}
			}
		})
	}
}

// Each history is legal with the result that shows that the call was stored, and
// each of its steps runs.
func TestTheHistoriesOfTheLateAnswerAreLegal(t *testing.T) {
	for _, c := range storedCases {
		t.Run(c.name, func(t *testing.T) {
			history := c.history()
			d := answering{device: &memory{m: newModel()}, isMadeUp: !c.isLost, errno: c.result}
			a := runHistoryOf(d, history, false, never)
			if a.Failure != nil {
				t.Fatalf("%s: %s", a.Failure.Rule, a.Failure.Text)
			}
			if !equal(a.Ran, history) {
				t.Errorf("got the steps %+v, want %+v", a.Ran, history)
			}
		})
	}
}

// buildFault builds strata with a patch, in a new directory of the test. No run
// is made there, since Go removes it without a look at what is mounted.
func buildFault(t *testing.T, name string) string {
	t.Helper()
	source, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	patch, err := filepath.Abs(filepath.Join("faults", name+".patch"))
	if err != nil {
		t.Fatal(err)
	}
	binary, err := harness.BuildFault(source, patch, t.TempDir())
	if err != nil {
		t.Fatalf("%s: the patch does not fit any more, or its strata does not build: %v", name, err)
	}
	return binary
}

func TestTheFaultPatchesBuild(t *testing.T) {
	for _, name := range []string{lostTruncate, answerBeforeStored, lateAnswer} {
		t.Run(name, func(t *testing.T) {
			info, err := os.Stat(buildFault(t, name))
			if err != nil {
				t.Fatal(err)
			}
			if !info.Mode().IsRegular() || info.Mode()&0o100 == 0 {
				t.Errorf("the build gave a file with the mode %s, want one that can be run", info.Mode())
			}
		})
	}
}
