//go:build linux

package mounttest

// The suite: the histories on the runner's own disk, and then on a mount, with
// and without a crash, and on builds with a fault.
//
// TestLocalDirectory stands before the tests on a mount in this file, because no
// history runs on a mount if the model is wrong.
//
// Spec: ADR 0075 §2, §3, §6 (the model is tested on the runner's own disk
// first), §7 (seeds, shrinking), §8 (crashes), §9 (builds with a fault), §11
// (the report), §12 (what runs)

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"stratafs.test/mounttest/harness"
)

// hasLocalFailed says that the model does not fit a local disk.
var hasLocalFailed bool

// localDevice runs a history in a directory of a local disk, without strata.
type localDevice struct {
	dir    string
	worker *harness.Worker
}

func (d *localDevice) Do(op harness.Op) (harness.Result, error) { return d.worker.Do(op) }

func (d *localDevice) Restart() error { return nil }

// Remount puts a new worker in the place of a new mount.
func (d *localDevice) Remount() error {
	if err := d.worker.Close(); err != nil {
		return err
	}
	w, err := harness.NewLocalWorker(d.dir)
	if err != nil {
		return err
	}
	d.worker = w
	return nil
}

func (d *localDevice) Crash(harness.Op, *harness.Op) (harness.Result, error) {
	return harness.Result{}, errors.New("there is no strata on a local disk, so it cannot crash")
}

// onLocal runs a history in a new directory below base. wrap may put a fault
// around the device.
func onLocal(base string, wrap func(device) device, ops []harness.Op, isLate func() bool) attempt {
	dir, err := os.MkdirTemp(base, "run-")
	if err != nil {
		return attempt{Failure: asFailure(err)}
	}
	w, err := harness.NewLocalWorker(dir)
	if err != nil {
		return attempt{Failure: asFailure(err)}
	}
	d := &localDevice{dir: dir, worker: w}
	isClosed := false
	defer func() {
		if !isClosed {
			d.worker.Close()
		}
	}()
	a := runHistory(wrap(d), ops, isLate)
	isClosed = true
	if err := d.worker.Close(); err != nil && a.Failure == nil {
		a.Failure = asFailure(err)
	}
	return a
}

func asItIs(d device) device { return d }

func TestLocalDirectory(t *testing.T) {
	hasLocalFailed = true
	defer func() { hasLocalFailed = t.Failed() }()
	b := budgetOf(t)
	for seed := uint64(1); seed <= 3; seed++ {
		t.Run("seed="+strconv.FormatUint(seed, 10), func(t *testing.T) {
			base := t.TempDir()
			a := onLocal(base, asItIs, draw(seed), b.isLate)
			if a.Failure == nil {
				return
			}
			t.Errorf("the model and the local disk differ: %s at step %d, %s: %s", a.Failure.Class, a.Failure.Step, a.Failure.Rule, a.Failure.Text)
			s := shrink(a, func(part []harness.Op, isLate func() bool) attempt {
				return onLocal(base, asItIs, part, func() bool { return b.isLate() || isLate() })
			}, time.Now, 30*time.Second)
			if s.Repeat == harness.RepeatCameBack {
				t.Logf("the shortest history ends with %s: %s", s.Failure.Rule, s.Failure.Text)
				for _, op := range s.Ran {
					t.Log(show(op))
				}
			}
			if s.Other != nil {
				t.Logf("another run ended in another way: %v", s.Other)
			}
		})
	}
}

func TestTheSuiteFindsFaultsOnALocalDisk(t *testing.T) {
	for _, f := range faults {
		t.Run(f.name, func(t *testing.T) {
			base := t.TempDir()
			findFault(t, f, budgetOf(t), false, func(ops []harness.Op, isLate func() bool, f fault) attempt {
				return onLocal(base, func(d device) device { return liar{device: d, lie: f.lie} }, ops, isLate)
			})
		})
	}
}

// settings gives the settings of a machine that was told. Otherwise it skips.
func settings(t *testing.T) harness.Settings {
	t.Helper()
	s, told, err := harness.FromEnv()
	if err != nil {
		t.Fatal(err)
	}
	if !told {
		t.Skipf("%s is not set, so nothing is mounted on this machine", harness.EnvMachine)
	}
	return s
}

func needRightModel(t *testing.T) {
	t.Helper()
	if hasLocalFailed {
		t.Fatal("TestLocalDirectory failed: the model is wrong, so no history runs on a mount")
	}
}

// mountDevice runs a history on a mount of strata.
type mountDevice struct {
	run    *harness.Run
	worker *harness.Worker
	logf   func(format string, args ...any)
	// hasCut says that the crash cut off the call that was in flight.
	hasCut bool
}

func (d *mountDevice) Do(op harness.Op) (harness.Result, error) { return d.worker.Do(op) }

// Restart is a clean stop and a new start under the mount. Files stay open.
func (d *mountDevice) Restart() error {
	if err := d.run.Note(harness.Op{Kind: harness.OpRestart}); err != nil {
		return err
	}
	if err := d.run.Stop(); err != nil {
		return err
	}
	return d.run.Start()
}

func (d *mountDevice) Remount() error {
	if err := d.run.Note(harness.Op{Kind: harness.OpRemount}); err != nil {
		return err
	}
	if err := d.worker.Close(); err != nil {
		return err
	}
	if err := d.run.Unmount(); err != nil {
		return err
	}
	return d.mount()
}

// Crash follows ADR 0075 §8. If the client stays, it waits for the call in
// flight only once strata serves again. Whether the call was cut off is only
// logged and counted. The judgement always takes it as in flight.
func (d *mountDevice) Crash(op harness.Op, call *harness.Op) (harness.Result, error) {
	var none harness.Result
	if err := d.run.Note(op); err != nil {
		return none, err
	}
	if call != nil {
		if err := d.worker.Send(*call); err != nil {
			return none, err
		}
		pause(time.Duration(op.Delay) * time.Microsecond)
	}
	if err := d.run.End(op.Signal); err != nil {
		return none, err
	}
	if call != nil {
		if d.hasCut = !d.worker.HasAnswer(); d.hasCut {
			d.logf("the crash cut off %s", show(*call))
		} else {
			d.logf("the answer to %s came before the crash", show(*call))
		}
	}
	if op.Lost {
		if err := d.run.LoseClient(); err != nil {
			return none, err
		}
		for _, text := range d.run.Left() {
			d.logf("after the lost client: %s", text)
		}
	}
	if err := d.run.Start(); err != nil {
		return none, err
	}
	switch {
	case op.Lost:
		return none, d.mount()
	case call != nil:
		return d.worker.Wait()
	}
	return none, nil
}

func (d *mountDevice) mount() error {
	if err := d.run.Mount(); err != nil {
		return err
	}
	w, err := d.run.NewWorker()
	if err != nil {
		return err
	}
	d.worker = w
	return nil
}

// target is what a history runs against on a mount.
type target struct {
	// dir is where runs are made.
	dir    string
	binary string
	kind   kind
}

func targetOf(t *testing.T, s harness.Settings) target {
	t.Helper()
	k, err := kindOf(s.Kind)
	if err != nil {
		t.Fatal(err)
	}
	return target{dir: s.Dir, binary: s.Binary, kind: k}
}

// onMount runs a history on a new mount, as withMount says.
func onMount(t *testing.T, tg target, ops []harness.Op, isLate func() bool) (*harness.Run, attempt) {
	t.Helper()
	return withMount(t, tg, isLate, func(d *mountDevice) attempt {
		return runHistoryOf(d, ops, tg.kind.isAsync(), isLate)
	})
}

// withMount makes a new mount for use, and then ends it and judges that. The
// run is nil if it was not made. The caller closes the run. If the test panics,
// its cleanup does.
func withMount(t *testing.T, tg target, isLate func() bool, use func(d *mountDevice) attempt) (*harness.Run, attempt) {
	t.Helper()
	if isLate() {
		return nil, cutOff()
	}
	run, err := harness.NewRun(tg.dir, tg.kind.config(tg.binary))
	if err != nil {
		return nil, attempt{Failure: asFailure(err)}
	}
	// A second Close does nothing.
	t.Cleanup(func() { run.Close(true) })
	d := &mountDevice{run: run, logf: t.Logf}
	if err := run.Start(); err != nil {
		return run, attempt{Failure: asFailure(err), Steps: run.Steps()}
	}
	if err := d.mount(); err != nil {
		return run, attempt{Failure: asFailure(err), Steps: run.Steps()}
	}
	a := use(d)
	a.HasCut = d.hasCut
	a.Steps = run.Steps()
	a = endRun(d, a, isLate, t.Logf)
	// The closes of the end are steps too, and Second can name one of them.
	a.Steps = run.Steps()
	return run, a
}

// The four methods below are the ending of a run. It is judged while the run
// still has its logs. So after it, Close only deletes.

func (d *mountDevice) CloseFile(slot int) error {
	_, err := d.worker.Do(harness.Op{Kind: harness.OpClose, Slot: slot})
	return err
}

func (d *mountDevice) CloseWorker() error { return d.worker.Close() }

func (d *mountDevice) Unmount() error { return d.run.Unmount() }

func (d *mountDevice) Stop() error { return d.run.Stop() }

// report writes the report of a failed run to the output of the test.
func report(t *testing.T, run *harness.Run, r harness.Report) {
	t.Helper()
	if err := run.WriteReport(os.Stdout, r); err != nil {
		t.Errorf("the report was not written: %v", err)
	}
	fmt.Println()
}

// judgeOnMount runs a history on a mount. After a failure it reports, closes
// the run, and only then repeats and shrinks, in new runs. It says whether the
// crash of the first run cut off a call.
func judgeOnMount(t *testing.T, tg target, seed uint64, ops []harness.Op, b budget, hasRepeats bool) (hasCut bool) {
	t.Helper()
	run, first := onMount(t, tg, ops, b.isLate)
	if run == nil {
		t.Fatalf("%s: %s", first.Failure.Class, first.Failure.Text)
	}
	if first.Failure == nil {
		if err := run.Close(false); err != nil {
			t.Fatalf("the end of a run without a failure: %v", err)
		}
		return first.HasCut
	}

	t.Errorf("%s at step %d, %s: %s", first.Failure.Class, first.Failure.Step, first.Failure.Rule, first.Failure.Text)
	if first.Second != nil {
		t.Errorf("the end of this run failed too, so nothing is run after it: %v", first.Second)
	}
	r := reportOf(seed, tg.kind.name, first)
	report(t, run, r)
	if err := run.Close(true); err != nil {
		t.Errorf("the end of the run that failed: %v", err)
	}
	if !hasRepeats || !first.isWrong() || first.other() != nil {
		return first.HasCut
	}
	otherDir := ""
	sh := shrink(first, func(part []harness.Op, isLate func() bool) attempt {
		run, a := onMount(t, tg, part, func() bool { return b.isLate() || isLate() })
		if run == nil {
			return a
		}
		// A run that ends in another way is kept, with a report of its own.
		isOther := a.other() != nil
		if isOther {
			report(t, run, reportOf(seed, tg.kind.name, a))
			otherDir = run.Dir()
		}
		if err := run.Close(isOther); err != nil {
			t.Errorf("the end of a repeat: %v", err)
		}
		return a
	}, time.Now, shrinkTime)
	r.Repeat = sh.Repeat
	if sh.Repeat == harness.RepeatCameBack {
		r.First, r.Failure = first.Failure, sh.Failure
		r.IsShortest, r.Steps = true, sh.Steps
	}
	r.Other, r.OtherDir = sh.Other, otherDir
	report(t, run, r)
	return first.HasCut
}

func TestMount(t *testing.T) {
	s := settings(t)
	if err := harness.Clean(s.Dir); err != nil {
		t.Fatal(err)
	}
	needRightModel(t)
	b := budgetOf(t)
	tg := targetOf(t, s)

	fresh := freshSeed(s)
	seeds := []struct {
		name string
		seed uint64
	}{{"seed=1", 1}, {"seed=2", 2}, {"seed=3", 3}, {"seed=new", fresh}}
	for _, one := range seeds {
		isGood := t.Run(one.name, func(t *testing.T) {
			if one.name == "seed=new" {
				fmt.Printf("mounttest: the new seed is %d\n", one.seed)
			}
			judgeOnMount(t, tg, one.seed, draw(one.seed), b, true)
		})
		if !isGood {
			t.Fatal("no further seed starts after the first failure")
		}
	}
}

// freshSeed gives the new seed: MOUNTTEST_SEED, or a random one.
func freshSeed(s harness.Settings) uint64 {
	if s.HasSeed {
		return s.Seed
	}
	return rand.Uint64()
}

// TestCrash runs a history with a crash for each row, and then one with the new
// seed, which also picks the row (ADR 0075 §8, §12). If no crash cut off a call,
// the crashes during a call came after the answer, and tested nothing new.
func TestCrash(t *testing.T) {
	s := settings(t)
	if err := harness.Clean(s.Dir); err != nil {
		t.Fatal(err)
	}
	needRightModel(t)
	b := budgetOf(t)
	tg := targetOf(t, s)
	rows := crashRows[tg.kind.name]
	if len(rows) == 0 {
		t.Fatalf("there is no crash for the kind %s", tg.kind.name)
	}

	during, cut := 0, 0
	printCut := func() {
		fmt.Printf("mounttest: %d of %d crashes during a call cut it off\n", cut, during)
	}
	run := func(name string, seed uint64, row crashRow) {
		if row.isDuring {
			during++
		}
		isGood := t.Run(name, func(t *testing.T) {
			if judgeOnMount(t, tg, seed, drawCrash(seed, row), b, true) {
				cut++
			}
		})
		if !isGood {
			printCut()
			t.Fatal("no further crash starts after the first failure")
		}
	}
	for _, row := range rows {
		run(row.name(), row.seed, row)
	}
	fresh := freshSeed(s)
	row := rows[fresh%uint64(len(rows))]
	fmt.Printf("mounttest: the new seed is %d, and its crash is %s\n", fresh, row.name())
	run("seed=new", fresh, row)
	if cut == 0 {
		t.Fatal(`no crash cut off a call, so the rows "during a call" showed nothing`)
	}
	printCut()
}

// needFault runs the histories until one has a wrong result, which must be by
// rule, if rule is not "". Any other end is a failure of the test.
func needFault(t *testing.T, tg target, histories [][]harness.Op, rule string, b budget) {
	t.Helper()
	for i, ops := range histories {
		run, a := onMount(t, tg, ops, b.isLate)
		if run == nil {
			t.Fatalf("%s: %s", a.Failure.Class, a.Failure.Text)
		}
		if other := a.other(); other != nil {
			report(t, run, reportOf(0, tg.kind.name, a))
			if err := run.Close(true); err != nil {
				t.Errorf("the end of the run that failed: %v", err)
			}
			t.Fatalf("history %d: got %v, want a wrong result", i+1, other)
		}
		if err := run.Close(false); err != nil {
			t.Fatalf("history %d: the end of the run: %v", i+1, err)
		}
		if a.CutOff {
			t.Fatal(timeIsOver)
		}
		if a.Failure == nil {
			t.Logf("history %d did not find the fault", i+1)
			continue
		}
		if rule != "" && a.Failure.Rule != rule {
			t.Errorf("history %d: got a wrong result by %s, want one by %s: %s", i+1, a.Failure.Rule, rule, a.Failure.Text)
		}
		t.Logf("history %d found the fault: %s %s", i+1, a.Failure.Rule, a.Failure.Text)
		return
	}
	t.Error("no history found the fault")
}

// TestFaults must find each fault that a patch makes (ADR 0075 §9). The faults
// are those of format3, so it does not go by MOUNTTEST_KIND.
func TestFaults(t *testing.T) {
	s := settings(t)
	if err := harness.Clean(s.Dir); err != nil {
		t.Fatal(err)
	}
	needRightModel(t)
	b := budgetOf(t)
	k, err := kindOf("format3")
	if err != nil {
		t.Fatal(err)
	}

	// A consistency point can come between the answer and the signal, and then
	// nothing is lost.
	thrice := func(ops ...harness.Op) [][]harness.Op { return [][]harness.Op{ops, ops, ops} }
	type search struct {
		name      string
		histories [][]harness.Op
		rule      string
	}
	patches := []struct {
		name     string
		searches []search
	}{
		{lostTruncate, []search{
			{"a fixed history", [][]harness.Op{{doCreate("f", 0), doWrite(0, 0, 5000, 1), doClose(0), doTruncate("f", 100), doPath(harness.OpReadAll, "f")}}, "M2"},
			{"drawn histories", [][]harness.Op{draw(1), draw(2), draw(3)}, ""},
		}},
		{answerBeforeStored, []search{
			{"the client stays", thrice(doMkdir("d"), doCrash("KILL", false, false), doPath(harness.OpList, "")), "C1"},
			{"the client is lost", thrice(doMkdir("d"), doCrash("KILL", true, false)), "C2"},
		}},
	}
	for _, p := range patches {
		t.Run(p.name, func(t *testing.T) {
			if b.isLate() {
				t.Fatal(timeIsOver)
			}
			tg := target{dir: s.Dir, binary: buildFault(t, p.name), kind: k}
			for _, one := range p.searches {
				t.Run(one.name, func(t *testing.T) { needFault(t, tg, one.histories, one.rule, b) })
			}
		})
	}
}

// needStored runs the history of a case until a crash cut off a call that strata
// had stored, up to 3 times. It gives false if a run failed.
func needStored(t *testing.T, tg target, c storedCase, b budget) bool {
	t.Helper()
	const tries = 3
	missing := ""
	for i := range tries {
		run, a := onMount(t, tg, c.history(), b.isLate)
		if a.CutOff {
			if run != nil {
				if err := run.Close(false); err != nil {
					t.Errorf("the end of the run: %v", err)
				}
			}
			t.Error(timeIsOver)
			return false
		}
		if a.Failure != nil {
			t.Errorf("run %d: %s at step %d, %s: %s", i+1, a.Failure.Class, a.Failure.Step, a.Failure.Rule, a.Failure.Text)
			if a.Second != nil {
				t.Errorf("the end of this run failed too: %v", a.Second)
			}
			if run != nil {
				report(t, run, reportOf(0, tg.kind.name, a))
				if err := run.Close(true); err != nil {
					t.Errorf("the end of the run that failed: %v", err)
				}
			}
			return false
		}
		if err := run.Close(false); err != nil {
			t.Errorf("run %d: the end of the run: %v", i+1, err)
			return false
		}
		switch {
		case !a.HasCut:
			missing = "the crash did not cut off the call"
		case !c.isStored(a.Steps):
			missing = "nothing shows that the call was stored"
		default:
			return true
		}
		t.Logf("run %d: %s", i+1, missing)
	}
	t.Errorf("after %d runs: %s", tries, missing)
	return true
}

// TestACallStoredAndNotAnswered has a strata that is right, but answers each
// change 1 s after it is stored. So a crash in that second surely comes between
// the two, and the usual rules must accept what the client then gets (ADR 0075
// §8, §9). That strata is one of format3, so it does not go by MOUNTTEST_KIND.
func TestACallStoredAndNotAnswered(t *testing.T) {
	s := settings(t)
	if err := harness.Clean(s.Dir); err != nil {
		t.Fatal(err)
	}
	needRightModel(t)
	b := budgetOf(t)
	k, err := kindOf("format3")
	if err != nil {
		t.Fatal(err)
	}
	if b.isLate() {
		t.Fatal(timeIsOver)
	}
	tg := target{dir: s.Dir, binary: buildFault(t, lateAnswer), kind: k}
	for _, c := range storedCases {
		goesOn := false
		t.Run(c.name, func(t *testing.T) { goesOn = needStored(t, tg, c, b) })
		if !goesOn {
			t.Fatal("no further case starts after a run that failed")
		}
	}
}

// fixedStep is a call with the result that open(2) gives.
type fixedStep struct {
	op   harness.Op
	want harness.Result
}

// openSteps has open with O_CREAT and without O_EXCL, and files that their owner
// may not write. By open(2), the mode of a new file "applies only to future
// accesses of the newly created file", and EACCES is for a file that does not
// exist yet if "write access to the parent directory is not allowed".
func openSteps() []fixedStep {
	good := harness.Result{}
	openCreate := func(path string, slot int) harness.Op {
		return harness.Op{Kind: harness.OpOpenCreate, Path: path, Slot: slot, Mode: 0o600}
	}
	withMode := func(kind harness.OpKind, path string) harness.Op {
		return harness.Op{Kind: kind, Path: path, Slot: 0, Mode: 0o444}
	}
	return []fixedStep{
		// A file with bytes keeps them.
		{doCreate("f", 0), good},
		{doWrite(0, 0, 10, 1), harness.Result{N: 10}},
		{doClose(0), good},
		{openCreate("f", 0), good},
		{doRead(0, 0, 20), dataOf(filled(1, 0, 10))},
		{doClose(0), good},
		{doPath(harness.OpReadAll, "f"), dataOf(filled(1, 0, 10))},

		// A directory that nobody may write.
		{doMkdir("d"), good},
		{doCreate("d/f", 0), good},
		{doWrite(0, 0, 10, 2), harness.Result{N: 10}},
		{doClose(0), good},
		{doChmod("d", 0o500), good},
		{openCreate("d/f", 0), good},
		{doClose(0), good},
		{doPath(harness.OpReadAll, "d/f"), dataOf(filled(2, 0, 10))},
		{doOpenTrunc("d/f", 0), good},
		{doClose(0), good},
		{doPath(harness.OpReadAll, "d/f"), good},
		{openCreate("d/new", 0), errno("EACCES")},
		{doChmod("d", 0o700), good},

		// A new file with the mode 0444 can be written by the open that made it.
		{withMode(harness.OpCreate, "g"), good},
		{doWrite(0, 0, 10, 3), harness.Result{N: 10}},
		{doClose(0), good},
		{doOpenTrunc("g", 0), errno("EACCES")},
		{doPath(harness.OpReadAll, "g"), dataOf(filled(3, 0, 10))},
		{withMode(harness.OpOpenTrunc, "h"), good},
		{doWrite(0, 0, 10, 4), harness.Result{N: 10}},
		{doClose(0), good},
		{doPath(harness.OpReadAll, "h"), dataOf(filled(4, 0, 10))},
	}
}

// runFixed makes the steps up to the first one with another result.
func runFixed(do func(op harness.Op) (harness.Result, error), steps []fixedStep, isLate func() bool) attempt {
	var a attempt
	for i, s := range steps {
		if isLate() {
			return cutOff()
		}
		a.Ran = append(a.Ran, s.op)
		got, err := do(s.op)
		if err != nil {
			a.Failure = asFailure(err)
			return a
		}
		if d := compare(s.op, s.want, got); d != nil {
			a.Failure = &harness.Failure{Class: harness.ClassWrong, Step: i, Rule: d.rule, Text: show(s.op) + ": " + d.text}
			return a
		}
	}
	return a
}

// TestOpenByCreate has the results of open(2), and not those of the model
// (ADR 0075 §6, ADR 0077).
func TestOpenByCreate(t *testing.T) {
	s := settings(t)
	b := budgetOf(t)
	tg := targetOf(t, s)
	isGood := t.Run("local", func(t *testing.T) {
		dir := t.TempDir()
		// If a step fails, the directory of the test must still be removable.
		t.Cleanup(func() { os.Chmod(filepath.Join(dir, "d"), 0o700) })
		w, err := harness.NewLocalWorker(dir)
		if err != nil {
			t.Fatal(err)
		}
		a := runFixed(w.Do, openSteps(), b.isLate)
		if err := w.Close(); err != nil && a.Failure == nil {
			t.Fatal(err)
		}
		if a.Failure != nil {
			t.Fatalf("the steps do not fit a local disk: %s at step %d: %s", a.Failure.Class, a.Failure.Step, a.Failure.Text)
		}
	})
	if !isGood {
		t.Fatal("the steps are wrong, so they do not run on a mount")
	}
	entry := findKnown(knownDifferences, t.Name(), tg.kind.name)
	t.Run("mount", func(t *testing.T) {
		run, a := withMount(t, tg, b.isLate, func(d *mountDevice) attempt { return runFixed(d.Do, openSteps(), b.isLate) })
		if run == nil {
			t.Fatalf("%s: %s", a.Failure.Class, a.Failure.Text)
		}
		f := a.other()
		if f == nil {
			f = a.Failure
		}
		r := ruleKnown(entry, f)
		if r.Note != "" {
			t.Log(r.Note)
		}
		if r.Fails {
			t.Fail()
			if f != nil {
				report(t, run, reportOf(0, tg.kind.name, a))
			}
		}
		if err := run.Close(r.Fails && f != nil); err != nil {
			t.Errorf("the end of the run: %v", err)
		}
	})
}

// TestReplay runs the history of a file again. It does not call Clean, since
// that would delete the kept run in which the file can lie.
func TestReplay(t *testing.T) {
	s := settings(t)
	if s.Replay == "" {
		t.Logf("%s is not set, so there was nothing to do", harness.EnvReplay)
		return
	}
	needRightModel(t)
	f, err := os.Open(filepath.Clean(s.Replay))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	ops, err := harness.ReadHistory(f)
	if err != nil {
		t.Fatalf("%s: %v", s.Replay, err)
	}
	if len(ops) == 0 {
		t.Fatalf("%s has no step", s.Replay)
	}
	if text := replayFault(ops); text != "" {
		t.Fatalf("%s: %s", s.Replay, text)
	}
	judgeOnMount(t, targetOf(t, s), s.Seed, ops, budgetOf(t), false)
}
