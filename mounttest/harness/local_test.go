//go:build linux

package harness_test

// A call that hangs, whether an answer is there, and Clean on plain directories.
// Nothing is mounted here.
//
// Spec: ADR 0075 §3 (the mark, what Clean takes and what it leaves), §4 (a call
// that passes its limit), §8 (was the call in flight cut off), §11 (what the
// report says of the repeats)

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"stratafs.test/mounttest/harness"
)

func TestACallThatHangs(t *testing.T) {
	dir := t.TempDir()
	if err := syscall.Mkfifo(filepath.Join(dir, "fifo"), 0o600); err != nil {
		t.Fatal(err)
	}
	w, err := harness.NewLocalWorker(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()

	// The worker answers, and an error of a call is no error of Do.
	res, err := w.Do(harness.Op{Kind: harness.OpLstat, Path: "gone"})
	if err != nil || res.Errno != "ENOENT" {
		t.Fatalf("lstat of a missing name: got %q and %v, want ENOENT and no error", res.Errno, err)
	}

	w.Limit = time.Second
	start := time.Now()
	_, err = w.Do(harness.Op{Kind: harness.OpAppend, Path: "fifo", Len: 1, Fill: 1})
	took := time.Since(start)
	f := failureOf(t, err, harness.ClassHang)
	if f.Facts != nil {
		t.Errorf("there is no strata, and the facts are %+v", *f.Facts)
	}
	if took < time.Second || took > 30*time.Second {
		t.Errorf("the failure came after %s, want 1 s to 30 s", took)
	}
}

func TestHasAnswer(t *testing.T) {
	dir := t.TempDir()
	must(t, syscall.Mkfifo(filepath.Join(dir, "fifo"), 0o600))
	w, err := harness.NewLocalWorker(dir)
	must(t, err)
	defer w.Close()

	// The second call shows that the first one left nothing behind.
	for _, want := range []string{"", "EEXIST"} {
		if w.HasAnswer() {
			t.Fatal("no call was sent, and there is an answer")
		}
		must(t, w.Send(harness.Op{Kind: harness.OpMkdir, Path: "d", Mode: 0o755}))
		for start := time.Now(); !w.HasAnswer(); time.Sleep(time.Millisecond) {
			if time.Since(start) > 10*time.Second {
				t.Fatal("mkdir has no answer after 10 s")
			}
		}
		if !w.HasAnswer() {
			t.Error("the first question took the answer away")
		}
		if res, err := w.Wait(); err != nil || res.Errno != want {
			t.Fatalf("mkdir: got %q and %v, want %q and no error", res.Errno, err, want)
		}
		if w.HasAnswer() {
			t.Error("Wait has taken the answer, and it is still there")
		}
	}

	// Nobody reads the fifo, so this call waits.
	w.Limit = 5 * time.Second
	start := time.Now()
	must(t, w.Send(harness.Op{Kind: harness.OpAppend, Path: "fifo", Len: 1, Fill: 1}))
	for range 20 {
		if w.HasAnswer() {
			t.Fatal("the call hangs, and its answer is there")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if took := time.Since(start); took >= w.Limit {
		t.Errorf("20 questions took %s, so HasAnswer waits", took)
	}
	_, err = w.Wait()
	failureOf(t, err, harness.ClassHang)
}

const (
	id      = "0123456789abcdef"
	otherID = "fedcba9876543210"
	runName = "mounttest-" + id
)

// makeRun makes the plain directory of a dead run.
func makeRun(t *testing.T, dir, mark string) {
	t.Helper()
	for _, d := range []string{"bucket/data", "mnt"} {
		if err := os.MkdirAll(filepath.Join(dir, d), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	files := map[string]string{
		"mark": mark, "bucket/one": "1", "bucket/data/two": "2", "bucket/data/three": "3", "history.jsonl": "", "report.txt": "a report\n",
	}
	for name, text := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func isThere(t *testing.T, path string) bool {
	t.Helper()
	_, err := os.Lstat(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	return err == nil
}

func TestCleanOnPlainDirectories(t *testing.T) {
	old := time.Now().Add(-2 * time.Minute)
	cases := []struct {
		name string
		// make fills dir. It gives the paths in dir that Clean must take, and those
		// that it must leave.
		make func(t *testing.T, dir string) (taken, left []string)
	}{
		{"a dead run", func(t *testing.T, dir string) (taken, left []string) {
			makeRun(t, filepath.Join(dir, runName), id)
			return []string{runName}, nil
		}},
		{"a dead run whose bucket is half gone", func(t *testing.T, dir string) (taken, left []string) {
			run := filepath.Join(dir, runName)
			makeRun(t, run, id)
			must(t, os.RemoveAll(filepath.Join(run, "bucket/data")))
			must(t, os.Remove(filepath.Join(run, "history.jsonl")))
			return []string{runName}, nil
		}},
		{"an old and empty directory", func(t *testing.T, dir string) (taken, left []string) {
			run := filepath.Join(dir, runName)
			must(t, os.Mkdir(run, 0o700))
			must(t, os.Chtimes(run, old, old))
			return []string{runName}, nil
		}},
		{"an old directory with only an empty mark", func(t *testing.T, dir string) (taken, left []string) {
			run := filepath.Join(dir, runName)
			must(t, os.Mkdir(run, 0o700))
			must(t, os.WriteFile(filepath.Join(run, "mark"), nil, 0o600))
			must(t, os.Chtimes(filepath.Join(run, "mark"), old, old))
			must(t, os.Chtimes(run, old, old))
			return []string{runName}, nil
		}},
		{"a run that lives", func(t *testing.T, dir string) (taken, left []string) {
			run := filepath.Join(dir, runName)
			makeRun(t, run, id)
			mark, err := os.Open(filepath.Join(run, "mark"))
			must(t, err)
			t.Cleanup(func() { mark.Close() })
			must(t, syscall.Flock(int(mark.Fd()), syscall.LOCK_EX|syscall.LOCK_NB))
			return nil, []string{runName, runName + "/bucket/data/two", runName + "/report.txt"}
		}},
		{"a mark with another id", func(t *testing.T, dir string) (taken, left []string) {
			makeRun(t, filepath.Join(dir, runName), otherID)
			return nil, []string{runName, runName + "/mark", runName + "/bucket/one"}
		}},
		{"a mark with an end of line", func(t *testing.T, dir string) (taken, left []string) {
			makeRun(t, filepath.Join(dir, runName), id+"\n")
			return nil, []string{runName, runName + "/mark", runName + "/bucket/one"}
		}},
		{"a new and empty directory", func(t *testing.T, dir string) (taken, left []string) {
			must(t, os.Mkdir(filepath.Join(dir, runName), 0o700))
			return nil, []string{runName}
		}},
		{"directories with other names", func(t *testing.T, dir string) (taken, left []string) {
			for _, name := range []string{"other", "mounttest-", "mounttest-0123456789abcde", runName + "0", "mounttest-0123456789ABCDEF", "x" + runName} {
				makeRun(t, filepath.Join(dir, name), strings.TrimPrefix(name, "mounttest-"))
				must(t, os.Chtimes(filepath.Join(dir, name), old, old))
				left = append(left, name, name+"/bucket/one")
			}
			return nil, left
		}},
		{"a symbolic link", func(t *testing.T, dir string) (taken, left []string) {
			makeRun(t, filepath.Join(dir, "target"), id)
			must(t, os.Symlink("target", filepath.Join(dir, runName)))
			return nil, []string{runName, "target/mark", "target/bucket/one", "target/bucket/data/two"}
		}},
		{"a dead run beside others", func(t *testing.T, dir string) (taken, left []string) {
			makeRun(t, filepath.Join(dir, runName), id)
			makeRun(t, filepath.Join(dir, "mounttest-"+otherID), otherID)
			must(t, os.WriteFile(filepath.Join(dir, "notes.txt"), nil, 0o600))
			return []string{runName, "mounttest-" + otherID}, []string{"notes.txt"}
		}},
	}
	for _, c := range cases {
		for _, isLink := range []bool{false, true} {
			name := c.name
			// The name becomes a part of the path of t.TempDir, and the harness refuses
			// a path with other characters than letters, digits, "/", ".", "_" and "-".
			if isLink {
				name += " through a symbolic link"
			}
			t.Run(name, func(t *testing.T) {
				base := t.TempDir()
				dir := filepath.Join(base, "runs")
				must(t, os.Mkdir(dir, 0o700))
				given := dir
				if isLink {
					given = filepath.Join(base, "link")
					must(t, os.Symlink(dir, given))
				}
				taken, left := c.make(t, dir)
				if err := harness.Clean(given); err != nil {
					t.Fatal(err)
				}
				for _, path := range taken {
					if isThere(t, filepath.Join(dir, path)) {
						t.Errorf("%s is still there", path)
					}
				}
				for _, path := range left {
					if !isThere(t, filepath.Join(dir, path)) {
						t.Errorf("%s is gone", path)
					}
				}
			})
		}
	}
}

func TestCleanLeavesAnotherProcessAlone(t *testing.T) {
	dir := t.TempDir()
	run := filepath.Join(dir, runName)
	makeRun(t, run, id)

	cmd := exec.Command("tail", "-f", filepath.Join(run, "report.txt"))
	out, err := cmd.StdoutPipe()
	must(t, err)
	must(t, cmd.Start())
	wait := sync.OnceValue(cmd.Wait)
	t.Cleanup(func() {
		// It fails only if the process has ended already.
		cmd.Process.Kill()
		wait()
	})

	// The process has the file open once it has printed the line in it.
	first := make(chan string, 1)
	go func() {
		line, _ := bufio.NewReader(out).ReadString('\n')
		first <- line
	}()
	select {
	case line := <-first:
		if line != "a report\n" {
			t.Fatalf("tail printed %q, want the report", line)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("tail printed nothing for 30 s")
	}
	ended := make(chan error, 1)
	go func() { ended <- wait() }()

	if err := harness.Clean(dir); err != nil {
		t.Error(err)
	}
	if isThere(t, run) {
		t.Error("the directory of the dead run is still there")
	}
	// A signal would have ended it by now.
	select {
	case err := <-ended:
		t.Errorf("the process that only read the report has ended: %v", err)
	case <-time.After(time.Second):
	}
}

// plainRun makes a run on which nothing is started or mounted. "true" stands
// for strata, since it ends well with any argument.
func plainRun(t *testing.T, dir string) *harness.Run {
	t.Helper()
	r, err := harness.NewRun(dir, harness.Config{Binary: "/bin/true"})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestTheReportSaysWhatCameOfTheRepeats(t *testing.T) {
	r := plainRun(t, t.TempDir())
	defer r.Close(false)

	failed := &harness.Failure{Class: harness.ClassWrong, Step: 7, Rule: "M2", Text: "the shortest failure"}
	first := &harness.Failure{Class: harness.ClassWrong, Step: 250, Rule: "M4", Text: "the first failure"}
	other := &harness.Failure{Class: harness.ClassEnded, Step: 3, Text: "the other failure"}
	const otherDir = "/tmp/mounttest-" + otherID

	repeated := map[harness.Repeat]string{
		harness.RepeatNotTried: "repeated: not tried",
		harness.RepeatCameBack: "repeated: yes, the failure came back",
		harness.RepeatGone:     "repeated: no, the failure did not come back",
		harness.RepeatNoTime:   "repeated: no, the time was over first",
		harness.RepeatOther:    "repeated: no, a repeat ended in another way",
	}
	if len(repeated) != 5 || harness.RepeatNotTried != "" {
		t.Fatalf("the constants of Repeat are not five different ones, of which the first is empty: %q", repeated)
	}
	otherLine := "other:    " + other.Error()
	dirLine := "kept in:  " + otherDir
	firstLine := "first:    " + first.Error()
	logsLine := "logs:     of the run that failed first, as is history.jsonl in its directory"

	cases := []struct {
		name string
		rep  harness.Report
		has  []string
	}{
		{"not tried", harness.Report{Repeat: harness.RepeatNotTried}, nil},
		{"came back", harness.Report{Repeat: harness.RepeatCameBack, First: first, IsShortest: true}, []string{firstLine, logsLine}},
		{"gone", harness.Report{Repeat: harness.RepeatGone}, nil},
		{"no time", harness.Report{Repeat: harness.RepeatNoTime}, nil},
		{"another end", harness.Report{Repeat: harness.RepeatOther, Other: other, OtherDir: otherDir}, []string{otherLine, dirLine}},
		{"another end without a run", harness.Report{Repeat: harness.RepeatOther, Other: other}, []string{otherLine}},
		{"came back and then another end", harness.Report{Repeat: harness.RepeatCameBack, First: first, IsShortest: true, Other: other, OtherDir: otherDir},
			[]string{firstLine, logsLine, otherLine, dirLine}},
	}
	for _, c := range cases {
		c.rep.Seed, c.rep.Kind, c.rep.Failure = 1, "made-up", failed
		var out bytes.Buffer
		if err := r.WriteReport(&out, c.rep); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		file, err := os.ReadFile(filepath.Join(r.Dir(), "report.txt"))
		must(t, err)
		for where, text := range map[string]string{"the output": out.String(), "report.txt": string(file)} {
			hasLine := func(line string) bool { return strings.Contains("\n"+text+"\n", "\n"+line+"\n") }
			for repeat, line := range repeated {
				if want := repeat == c.rep.Repeat; hasLine(line) != want {
					t.Errorf("%s, %s: the line %q is there: %v, want %v", c.name, where, line, !want, want)
				}
			}
			for _, line := range []string{firstLine, logsLine, otherLine, dirLine} {
				if want := slices.Contains(c.has, line); hasLine(line) != want {
					t.Errorf("%s, %s: the line %q is there: %v, want %v", c.name, where, line, !want, want)
				}
			}
			for _, label := range []string{"first:", "other:", "kept in:"} {
				want := slices.ContainsFunc(c.has, func(line string) bool { return strings.HasPrefix(line, label) })
				if got := strings.Contains("\n"+text, "\n"+label); got != want {
					t.Errorf("%s, %s: a line begins with %q: %v, want %v", c.name, where, label, got, want)
				}
			}
		}
	}
}

// keepRun makes a run, closes it as after a failure, and gives only its
// directory. So nothing in the test refers to the run any more.
func keepRun(t *testing.T, dir string) string {
	t.Helper()
	r := plainRun(t, dir)
	rep := harness.Report{Seed: 1, Kind: "made-up", Failure: &harness.Failure{Class: harness.ClassWrong, Rule: "M2", Text: "made up"}}
	if err := r.WriteReport(io.Discard, rep); err != nil {
		t.Fatal(err)
	}
	path := r.Dir()
	if err := r.Close(true); err != nil {
		t.Fatal(err)
	}
	return path
}

// A kept run belongs to a process that lives, until that process ends. If the
// lock went with the memory of the run, Clean would take it.
func TestCleanLeavesTheKeptRunsOfThisProcess(t *testing.T) {
	dir := t.TempDir()
	kept := []string{keepRun(t, dir), keepRun(t, dir)}
	if kept[0] == kept[1] {
		t.Fatalf("two runs have the directory %s", kept[0])
	}
	runtime.GC()
	runtime.GC()
	// What the garbage collector lets go of is closed a little later.
	time.Sleep(100 * time.Millisecond)

	if err := harness.Clean(dir); err != nil {
		t.Fatal(err)
	}
	for _, run := range kept {
		for _, name := range []string{"mark", "report.txt"} {
			if !isThere(t, filepath.Join(run, name)) {
				t.Errorf("Clean took %s of a kept run", filepath.Join(run, name))
			}
		}
	}
}
