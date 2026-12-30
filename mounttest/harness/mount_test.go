//go:build linux

package harness_test

// What the harness does when a run is killed, when strata stands still, and
// when strata ends. These tests mount, so they run only on a machine that may
// be lost.
//
// Spec: ADR 0075 §2, §3 (what a run leaves, nothing is deleted under a mount),
// §4 (the limits, the three facts), §8 (what ends strata, a call in flight, the
// client is lost), §11 (what a report never contains), §12 (each run is made
// only if 8 minutes are left)

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"stratafs.test/mounttest/harness"
)

// The variables of the child that TestCleanAfterKill kills.
const (
	childStage  = "HARNESS_TEST_STAGE"
	childDir    = "HARNESS_TEST_DIR"
	childBinary = "HARNESS_TEST_BINARY"

	stageStarted = "started"
	stageMounted = "mounted"

	// childRefuses is what the child prints if this machine may not be lost.
	childRefuses = "the child makes no run"
)

func init() { asChild = child }

func configOf(binary string) harness.Config {
	return harness.Config{
		Binary: binary,
		Create: [][]string{{"admin", "create", "--bucket", "{bucket}", "--no-encryption", "--chunk-size", "4"}},
	}
}

// child makes a run, prints its directory, and waits to be killed. It returns
// at once if this process is not the child.
func child() {
	stage := os.Getenv(childStage)
	if stage == "" {
		return
	}
	if _, told, err := harness.FromEnv(); err != nil || !told {
		fmt.Fprintf(os.Stderr, "%s: told is %v, the error is %v\n", childRefuses, told, err)
		os.Exit(1)
	}
	r, err := harness.NewRun(os.Getenv(childDir), configOf(os.Getenv(childBinary)))
	if err == nil {
		if err = r.Start(); err == nil && stage == stageMounted {
			err = r.Mount()
		}
		if err != nil {
			r.Close(false)
		}
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Println(r.Dir())
	time.Sleep(20 * time.Minute)
	os.Exit(1)
}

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

func needTime(t *testing.T) {
	t.Helper()
	if deadline, ok := t.Deadline(); ok && time.Until(deadline) < 8*time.Minute {
		t.Fatal("the time is over")
	}
}

func mountsBelow(t *testing.T, dir string) []string {
	t.Helper()
	info, err := os.ReadFile("/proc/self/mountinfo")
	if err != nil {
		t.Fatal(err)
	}
	return harness.MountsBelow(string(info), dir)
}

// workDir makes the directory of a test. It is never below t.TempDir, which
// Go removes without a look at what is mounted there.
func workDir(t *testing.T, s harness.Settings) string {
	t.Helper()
	dir, err := os.MkdirTemp(s.Dir, "harness-test-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		info, err := os.ReadFile("/proc/self/mountinfo")
		if err != nil {
			t.Errorf("%s stays, because it is not known what is mounted there: %v", dir, err)
			return
		}
		if left := harness.MountsBelow(string(info), dir); len(left) > 0 {
			t.Errorf("%s stays, because something is still mounted: %q", dir, left)
			return
		}
		if err := os.RemoveAll(dir); err != nil {
			t.Error(err)
		}
	})
	return dir
}

// processesWith gives the processes that have text in an argument.
func processesWith(t *testing.T, text string) []string {
	t.Helper()
	entries, err := os.ReadDir("/proc")
	if err != nil {
		t.Fatal(err)
	}
	var list []string
	for _, e := range entries {
		if _, err := strconv.Atoi(e.Name()); err != nil {
			continue
		}
		// A process can end between the two reads.
		b, err := os.ReadFile(filepath.Join("/proc", e.Name(), "cmdline"))
		if err == nil && strings.Contains(string(b), text) {
			list = append(list, e.Name()+": "+strings.ReplaceAll(string(b), "\x00", " "))
		}
	}
	return list
}

func needNothingLeft(t *testing.T, dir string) {
	t.Helper()
	if left := mountsBelow(t, dir); len(left) > 0 {
		t.Errorf("still mounted: %q", left)
	}
	if left := processesWith(t, dir); len(left) > 0 {
		t.Errorf("still running: %q", left)
	}
}

func TestCleanAfterKill(t *testing.T) {
	s := settings(t)
	cases := []struct {
		name   string
		stage  string
		isLink bool
	}{
		{"strata serves", stageStarted, false},
		{"mounted", stageMounted, false},
		{"mounted, through a symbolic link", stageMounted, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			needTime(t)
			base := workDir(t, s)
			dir := filepath.Join(base, "runs")
			must(t, os.Mkdir(dir, 0o700))
			given := dir
			if c.isLink {
				given = filepath.Join(base, "link")
				must(t, os.Symlink(dir, given))
			}
			// If the test fails in the middle, this still ends what the child left.
			t.Cleanup(func() {
				if err := harness.Clean(dir); err != nil {
					t.Error(err)
				}
			})

			run := killedRun(t, s, base, given, c.stage)
			if filepath.Dir(run) != dir {
				t.Fatalf("the run is in %s, want a directory in %s", run, dir)
			}
			if len(processesWith(t, filepath.Join(run, "bucket"))) == 0 {
				t.Fatal("strata ended with the harness, so this test shows nothing")
			}
			if c.stage == stageMounted && len(mountsBelow(t, run)) == 0 {
				t.Fatal("the mount is not there, so this test shows nothing")
			}

			if err := harness.Clean(given); err != nil {
				t.Fatal(err)
			}
			needNothingLeft(t, dir)
			if isThere(t, run) {
				t.Errorf("%s is still there", run)
			}
		})
	}
}

// This one mounts nothing, so it runs on every Linux.
func TestTheChildMakesNoRunUntold(t *testing.T) {
	exe, err := os.Executable()
	must(t, err)
	for _, machine := range []string{"", "mine"} {
		dir := t.TempDir()
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		cmd := exec.CommandContext(ctx, exe)
		for _, v := range os.Environ() {
			if !strings.HasPrefix(v, "MOUNTTEST_") {
				cmd.Env = append(cmd.Env, v)
			}
		}
		cmd.Env = append(cmd.Env, childStage+"="+stageStarted, childDir+"="+dir, childBinary+"=/bin/true")
		if machine != "" {
			cmd.Env = append(cmd.Env, harness.EnvMachine+"="+machine)
		}
		out, err := cmd.CombinedOutput()
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() != 1 {
			t.Errorf("machine %q: the child ended with %v, want the status 1", machine, err)
		}
		// The child also ends with 1 if its run fails. So the reason counts too.
		if !strings.Contains(string(out), childRefuses) {
			t.Errorf("machine %q: the child did not refuse. It printed:\n%s", machine, out)
		}
		left, err := os.ReadDir(dir)
		must(t, err)
		if len(left) > 0 {
			t.Errorf("machine %q: the child left %v", machine, left)
		}
	}
}

func TestCleanDeletesNothingUnderAMount(t *testing.T) {
	s := settings(t)
	needTime(t)
	base := workDir(t, s)
	run := filepath.Join(base, runName)
	point := filepath.Join(run, "mnt")
	must(t, os.MkdirAll(point, 0o700))

	sudo := func(args ...string) error {
		out, err := exec.Command("sudo", append([]string{"-n", "timeout", "-k", "10", "60"}, args...)...).CombinedOutput()
		if err != nil {
			return fmt.Errorf("%v: %w: %s", args, err, out)
		}
		return nil
	}
	// It comes before the clean-up of workDir, which deletes only if nothing is
	// mounted. It looks first, since a mount can also fail.
	t.Cleanup(func() {
		if len(mountsBelow(t, run)) == 0 {
			return
		}
		if err := sudo("umount", point); err != nil {
			t.Error(err)
		}
	})
	must(t, sudo("mount", "-t", "tmpfs", "none", point))
	file := filepath.Join(point, "file")
	must(t, os.WriteFile(file, []byte("x"), 0o600))
	old := time.Now().Add(-2 * time.Minute)
	must(t, os.Chtimes(run, old, old))

	if err := harness.Clean(base); err == nil {
		t.Error("something is mounted in the directory, and Clean gave no error")
	}
	if got := mountsBelow(t, run); len(got) != 1 || got[0] != point {
		t.Errorf("mounted after Clean: %q, want only %q", got, point)
	}
	for _, path := range []string{run, point, file} {
		if !isThere(t, path) {
			t.Errorf("Clean deleted %s", path)
		}
	}
}

// killedRun starts this test binary again as a child that makes a run in dir,
// kills it, and gives the directory of the run.
func killedRun(t *testing.T, s harness.Settings, base, dir, stage string) string {
	t.Helper()
	exe, err := os.Executable()
	must(t, err)
	logPath := filepath.Join(base, "child.log")
	log, err := os.Create(logPath)
	must(t, err)
	defer log.Close()

	cmd := exec.Command(exe)
	cmd.Env = append(os.Environ(), childStage+"="+stage, childDir+"="+dir, childBinary+"="+s.Binary)
	cmd.Stderr = log
	out, err := cmd.StdoutPipe()
	must(t, err)
	must(t, cmd.Start())

	type answer struct {
		line string
		err  error
	}
	first := make(chan answer, 1)
	go func() {
		line, err := bufio.NewReader(out).ReadString('\n')
		first <- answer{line, err}
	}()
	var a answer
	select {
	case a = <-first:
	case <-time.After(3 * time.Minute):
		a.err = fmt.Errorf("the child said nothing for 3 minutes: %w", os.ErrDeadlineExceeded)
	}
	// Kill sends SIGKILL.
	if err := cmd.Process.Kill(); err != nil {
		t.Logf("the child: %v", err)
	}
	cmd.Wait()
	if a.err != nil {
		text, _ := os.ReadFile(logPath)
		t.Fatalf("the child made no run: %v\n%s", a.err, text)
	}
	return strings.TrimSuffix(a.line, "\n")
}

// mounted gives a run with a worker, whose limit is 10 s.
func mounted(t *testing.T, s harness.Settings, dir string) (*harness.Run, *harness.Worker) {
	t.Helper()
	r, err := harness.NewRun(dir, configOf(s.Binary))
	if err != nil {
		t.Fatal(err)
	}
	// A second Close does nothing. This one is for a failure and a panic.
	t.Cleanup(func() { r.Close(false) })
	if err := r.Start(); err != nil {
		t.Fatal(err)
	}
	if err := r.Mount(); err != nil {
		t.Fatal(err)
	}
	w, err := r.NewWorker()
	if err != nil {
		t.Fatal(err)
	}
	w.Limit = 10 * time.Second
	res, err := w.Do(harness.Op{Kind: harness.OpMkdir, Path: "before", Mode: 0o755})
	if err != nil {
		t.Fatal(err)
	}
	if res.Errno != "" {
		t.Fatalf("mkdir on a new mount gives %s", res.Errno)
	}
	return r, w
}

// signalStrata sends a signal to the strata of a run. If strata has ended, Pid
// gives 0, and a signal to 0 would go to every process of the test's own group.
func signalStrata(t *testing.T, r *harness.Run, sig syscall.Signal) {
	t.Helper()
	pid := r.Pid()
	if pid <= 0 {
		t.Fatalf("strata has the process id %d, so it has ended before the signal", pid)
	}
	must(t, syscall.Kill(pid, sig))
}

// closeWithin closes a run and fails if that takes longer than limit.
func closeWithin(t *testing.T, r *harness.Run, keep bool, limit time.Duration) {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- r.Close(keep) }()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("Close: %v", err)
		}
	case <-time.After(limit):
		t.Fatalf("Close has not ended after %s", limit)
	}
}

func TestHangUnderMount(t *testing.T) {
	s := settings(t)
	needTime(t)
	base := workDir(t, s)
	const secret = "a-value-that-no-report-may-hold"
	t.Setenv("HARNESS_TEST_SECRET", secret)
	r, w := mounted(t, s, base)

	if f := r.Probe(); !f.Lives || !f.Accepts || !f.Answers {
		t.Fatalf("strata serves, and the facts are %+v", f)
	}
	signalStrata(t, r, syscall.SIGSTOP)
	w.Limit = 5 * time.Second
	_, err := w.Do(harness.Op{Kind: harness.OpCreate, Path: "new", Mode: 0o644})
	f := failureOf(t, err, harness.ClassHang)
	switch {
	case f.Facts == nil:
		t.Error("a hang under a mount has no facts")
	case !f.Facts.Lives || f.Facts.Answers:
		// Accepts is not judged: the kernel accepts for a stopped process.
		t.Errorf("strata was stopped, and the facts are %+v, want that it lives and does not answer", *f.Facts)
	}

	var out bytes.Buffer
	rep := harness.Report{Seed: 987654321, Kind: "made-up", Failure: f, Steps: r.Steps()}
	if err := r.WriteReport(&out, rep); err != nil {
		t.Fatal(err)
	}
	reportPath := filepath.Join(r.Dir(), "report.txt")
	file, err := os.ReadFile(reportPath)
	must(t, err)
	host, err := os.Hostname()
	must(t, err)
	for name, text := range map[string]string{"the output": out.String(), "report.txt": string(file)} {
		for _, part := range []string{"987654321", "made-up", string(harness.ClassHang)} {
			if !strings.Contains(text, part) {
				t.Errorf("%s does not have %q", name, part)
			}
		}
		if strings.Contains(text, secret) {
			t.Errorf("%s has a value from the environment", name)
		}
		// If the name of the machine is a part of a path that the report must have,
		// such as "runner", the text says nothing about it.
		if strings.Contains(r.Dir()+" "+s.Binary, host) {
			t.Logf("the name of the machine is a part of a path, so it is not looked for in %s", name)
		} else if strings.Contains(text, host) {
			t.Errorf("%s has the name of the machine", name)
		}
	}

	closeWithin(t, r, true, 4*time.Minute)
	needNothingLeft(t, r.Dir())
	if isThere(t, filepath.Join(r.Dir(), "bucket")) {
		t.Error("the bucket of a run that failed is still there")
	}
	for _, name := range []string{"mark", "history.jsonl", "report.txt"} {
		if !isThere(t, filepath.Join(r.Dir(), name)) {
			t.Errorf("%s of a run that failed is gone", name)
		}
	}
	// The report comes once more after Close(true), and replaces the first one.
	rep.Repeat, rep.First = harness.RepeatCameBack, f
	if err := r.WriteReport(io.Discard, rep); err != nil {
		t.Errorf("a report after Close(true): %v", err)
	}
}

func TestEndedUnderMount(t *testing.T) {
	s := settings(t)
	needTime(t)
	base := workDir(t, s)
	r, w := mounted(t, s, base)

	signalStrata(t, r, syscall.SIGKILL)
	start := time.Now()
	_, err := w.Do(harness.Op{Kind: harness.OpMkdir, Path: "after", Mode: 0o755})
	took := time.Since(start)
	failureOf(t, err, harness.ClassEnded)
	if took > 10*time.Second {
		t.Errorf("the failure came after %s, want at most 10 s", took)
	}
	closeWithin(t, r, false, 4*time.Minute)
	needNothingLeft(t, base)
}

// callLimit is the limit of a call over a crash (ADR 0075 §4).
const callLimit = 180 * time.Second

// works makes a call that must succeed.
func works(t *testing.T, w *harness.Worker, op harness.Op) harness.Result {
	t.Helper()
	res, err := w.Do(op)
	if err != nil {
		t.Fatalf("%s %q: %v", op.Kind, op.Path, err)
	}
	if res.Errno != "" {
		t.Fatalf("%s %q gives %s", op.Kind, op.Path, res.Errno)
	}
	return res
}

// end ends strata by a signal, which must go well.
func end(t *testing.T, r *harness.Run, signal string) {
	t.Helper()
	// A crash has 10 s, and a clean stop has 90 s.
	limit := 30 * time.Second
	if signal == "TERM" || signal == "INT" {
		limit = 2 * time.Minute
	}
	if err := within(t, limit, "End "+signal, func() error { return r.End(signal) }); err != nil {
		t.Fatalf("End %s: %v", signal, err)
	}
	if pid := r.Pid(); pid != 0 {
		t.Fatalf("after End %s strata has the process id %d, want 0", signal, pid)
	}
}

// waitFor gives what Wait gives. A hang takes some seconds more than the limit.
func waitFor(t *testing.T, w *harness.Worker) (harness.Result, error) {
	t.Helper()
	var res harness.Result
	err := within(t, w.Limit+time.Minute, "Wait", func() error {
		var err error
		res, err = w.Wait()
		return err
	})
	return res, err
}

func TestACallOverACrash(t *testing.T) {
	s := settings(t)
	mkdir := func(path string) harness.Op {
		return harness.Op{Kind: harness.OpMkdir, Path: path, Mode: 0o755}
	}

	t.Run("a call in flight", func(t *testing.T) {
		needTime(t)
		base := workDir(t, s)
		r, w := mounted(t, s, base)
		w.Limit = callLimit
		// A strata that stands still cannot answer before the crash. So the second
		// call is surely in flight, and the first one may be.
		for _, path := range []string{"directly", "still"} {
			if path == "still" {
				signalStrata(t, r, syscall.SIGSTOP)
			}
			must(t, w.Send(mkdir(path)))
			end(t, r, "KILL")
			if path == "still" && w.HasAnswer() {
				t.Error("strata stood still until it was killed, and the answer to the call is there")
			}
			_, err := w.Do(harness.Op{Kind: harness.OpLstat, Path: "before"})
			failureOf(t, err, harness.ClassHarness)
			failureOf(t, w.Send(mkdir("second")), harness.ClassHarness)
			must(t, r.Start())

			res, err := waitFor(t, w)
			if err != nil {
				t.Fatalf("mkdir %q over a crash: %v", path, err)
			}
			if res.Errno != "" && res.Errno != "EEXIST" {
				t.Errorf("mkdir %q over a crash gives %s, want success or EEXIST", path, res.Errno)
			}
			if got := works(t, w, harness.Op{Kind: harness.OpLstat, Path: path}); got.Type != "dir" {
				t.Errorf("%q has the type %q after the crash, want dir", path, got.Type)
			}
		}
		// What was refused was not sent either.
		res, err := w.Do(harness.Op{Kind: harness.OpLstat, Path: "second"})
		if err != nil || res.Errno != "ENOENT" {
			t.Errorf("lstat of the call that was refused: got %q and %v, want ENOENT and no error", res.Errno, err)
		}
		closeWithin(t, r, false, 4*time.Minute)
		needNothingLeft(t, base)
	})

	t.Run("each signal", func(t *testing.T) {
		needTime(t)
		base := workDir(t, s)
		r, w := mounted(t, s, base)
		// If STOP were sent, the call after it would hang.
		for _, signal := range []string{"USR1", "STOP"} {
			pid := r.Pid()
			err := within(t, time.Minute, "End "+signal, func() error { return r.End(signal) })
			failureOf(t, err, harness.ClassHarness)
			if got := r.Pid(); got != pid || got <= 0 {
				t.Fatalf("End %s was refused, and strata has the process id %d, want %d", signal, got, pid)
			}
			works(t, w, mkdir("not-"+signal))
		}
		w.Limit = callLimit
		for _, signal := range []string{"HUP", "QUIT", "ABRT", "TERM", "INT"} {
			end(t, r, signal)
			if err := r.Start(); err != nil {
				t.Fatalf("Start after %s: %v", signal, err)
			}
			works(t, w, mkdir("after-"+signal))
		}
		closeWithin(t, r, false, 4*time.Minute)
		needNothingLeft(t, base)
	})

	t.Run("an end that nobody asked for", func(t *testing.T) {
		needTime(t)
		base := workDir(t, s)
		r, w := mounted(t, s, base)
		w.Limit = time.Minute
		signalStrata(t, r, syscall.SIGSTOP)
		must(t, w.Send(mkdir("never")))
		signalStrata(t, r, syscall.SIGKILL)
		start := time.Now()
		_, err := waitFor(t, w)
		took := time.Since(start)
		failureOf(t, err, harness.ClassEnded)
		if took > 10*time.Second {
			t.Errorf("the failure came after %s, want at most 10 s", took)
		}
		err = within(t, time.Minute, "End KILL", func() error { return r.End("KILL") })
		failureOf(t, err, harness.ClassEnded)
		closeWithin(t, r, false, 4*time.Minute)
		needNothingLeft(t, base)
	})
}

// portOf gives the port in the options of what is mounted at point.
func portOf(t *testing.T, point string) string {
	t.Helper()
	info, err := os.ReadFile("/proc/self/mountinfo")
	must(t, err)
	for _, line := range strings.Split(string(info), "\n") {
		mount, options, _ := strings.Cut(line, " - ")
		if fields := strings.Fields(mount); len(fields) < 5 || fields[4] != point {
			continue
		}
		for _, option := range strings.FieldsFunc(options, func(c rune) bool { return c == ' ' || c == ',' }) {
			if port, isPort := strings.CutPrefix(option, "port="); isPort {
				return port
			}
		}
	}
	t.Fatalf("no port of a mount at %s in:\n%s", point, info)
	return ""
}

func TestTheClientIsLost(t *testing.T) {
	s := settings(t)
	needTime(t)
	base := workDir(t, s)
	r, w := mounted(t, s, base)
	point := filepath.Join(r.Dir(), "mnt")
	loseClient := func() error { return within(t, 3*time.Minute, "LoseClient", r.LoseClient) }

	// It is refused while strata runs, and the worker and the mount stay.
	failureOf(t, loseClient(), harness.ClassHarness)
	works(t, w, harness.Op{Kind: harness.OpCreate, Path: "file", Slot: 0, Mode: 0o644})
	const size = 100_000
	if res := works(t, w, harness.Op{Kind: harness.OpWrite, Slot: 0, Len: size, Fill: 1}); res.N != size {
		t.Fatalf("%d bytes were written, want %d", res.N, size)
	}
	oldPort := portOf(t, point)

	// The client still holds the bytes, and nobody is there to take them.
	end(t, r, "KILL")
	if left := r.Left(); len(left) > 0 {
		t.Errorf("before LoseClient, these were still there after SIGKILL: %q", left)
	}
	must(t, loseClient())
	// A worker can wait in the kernel for a server that is dead, so there may be
	// one, and there need not be.
	for _, text := range r.Left() {
		name, isWhole := strings.CutSuffix(text, "was still there after SIGKILL")
		if !isWhole || strings.TrimSpace(name) == "" {
			t.Errorf("after LoseClient, Left gives %q, want a process and the words \"was still there after SIGKILL\"", text)
		}
	}
	if left := mountsBelow(t, r.Dir()); len(left) > 0 {
		t.Fatalf("still mounted after LoseClient: %q", left)
	}

	must(t, r.Start())
	must(t, r.Mount())
	w, err := r.NewWorker()
	must(t, err)
	w.Limit = callLimit
	if port := portOf(t, point); port == oldPort {
		t.Errorf("the new mount has the port %s of the lost one", port)
	}
	// Its name was answered, so it is durable. Its bytes were not confirmed.
	isListed := false
	entries := works(t, w, harness.Op{Kind: harness.OpList}).Entries
	for _, e := range entries {
		isListed = isListed || e.Name == "file" && e.Type == "file"
	}
	if !isListed {
		t.Errorf("the file is not listed after the crash: %+v", entries)
	}

	bucket := filepath.Join(r.Dir(), "bucket")
	closeWithin(t, r, false, 4*time.Minute)
	if left := mountsBelow(t, base); len(left) > 0 {
		t.Errorf("still mounted: %q", left)
	}
	if left := processesWith(t, bucket); len(left) > 0 {
		t.Errorf("strata is still running: %q", left)
	}
	// The worker of the lost client can wait in the kernel longer than the run.
	if left := processesWith(t, base); len(left) > 0 {
		t.Logf("still running: %q", left)
	}
}
