//go:build linux

package mounttest

// The suite: the histories on the runner's own disk, and then on a mount.
//
// TestLocalDirectory stands before TestMount in this file, because no history
// runs on a mount if the model is wrong.
//
// Spec: ADR 0075 §2, §3, §6 (the model is tested on the runner's own disk
// first), §7 (seeds, shrinking), §11 (the report), §12 (what runs)

import (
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

// onMount runs a history on a new mount. The run is nil if it was not made.
// The caller closes the run. If the test panics, its cleanup does.
func onMount(t *testing.T, dir string, c harness.Config, ops []harness.Op, isLate func() bool) (*harness.Run, attempt) {
	t.Helper()
	if isLate() {
		return nil, cutOff()
	}
	run, err := harness.NewRun(dir, c)
	if err != nil {
		return nil, attempt{Failure: asFailure(err)}
	}
	// A second Close does nothing.
	t.Cleanup(func() { run.Close(true) })
	d := &mountDevice{run: run}
	if err := run.Start(); err != nil {
		return run, attempt{Failure: asFailure(err), Steps: run.Steps()}
	}
	if err := d.mount(); err != nil {
		return run, attempt{Failure: asFailure(err), Steps: run.Steps()}
	}
	a := runHistory(d, ops, isLate)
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
// the run, and only then repeats and shrinks, in new runs.
func judgeOnMount(t *testing.T, s harness.Settings, seed uint64, ops []harness.Op, b budget, hasRepeats bool) {
	t.Helper()
	k, err := kindOf(s.Kind)
	if err != nil {
		t.Fatal(err)
	}
	c := k.config(s.Binary)
	run, first := onMount(t, s.Dir, c, ops, b.isLate)
	if run == nil {
		t.Fatalf("%s: %s", first.Failure.Class, first.Failure.Text)
	}
	if first.Failure == nil {
		if err := run.Close(false); err != nil {
			t.Fatalf("the end of a run without a failure: %v", err)
		}
		return
	}

	t.Errorf("%s at step %d, %s: %s", first.Failure.Class, first.Failure.Step, first.Failure.Rule, first.Failure.Text)
	if first.Second != nil {
		t.Errorf("the end of this run failed too, so nothing is run after it: %v", first.Second)
	}
	r := reportOf(seed, s.Kind, first)
	report(t, run, r)
	if err := run.Close(true); err != nil {
		t.Errorf("the end of the run that failed: %v", err)
	}
	if !hasRepeats || !first.isWrong() || first.other() != nil {
		return
	}
	otherDir := ""
	sh := shrink(first, func(part []harness.Op, isLate func() bool) attempt {
		run, a := onMount(t, s.Dir, c, part, func() bool { return b.isLate() || isLate() })
		if run == nil {
			return a
		}
		// A run that ends in another way is kept, with a report of its own.
		isOther := a.other() != nil
		if isOther {
			report(t, run, reportOf(seed, s.Kind, a))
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
}

func TestMount(t *testing.T) {
	s := settings(t)
	if err := harness.Clean(s.Dir); err != nil {
		t.Fatal(err)
	}
	needRightModel(t)
	b := budgetOf(t)

	fresh := s.Seed
	if !s.HasSeed {
		fresh = rand.Uint64()
	}
	seeds := []struct {
		name string
		seed uint64
	}{{"seed=1", 1}, {"seed=2", 2}, {"seed=3", 3}, {"seed=new", fresh}}
	for _, one := range seeds {
		isGood := t.Run(one.name, func(t *testing.T) {
			if one.name == "seed=new" {
				fmt.Printf("mounttest: the new seed is %d\n", one.seed)
			}
			judgeOnMount(t, s, one.seed, draw(one.seed), b, true)
		})
		if !isGood {
			t.Fatal("no further seed starts after the first failure")
		}
	}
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
	judgeOnMount(t, s, s.Seed, ops, budgetOf(t), false)
}
