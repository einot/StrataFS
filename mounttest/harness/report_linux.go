//go:build linux

package harness

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
)

// WriteReport writes to w and to report.txt of the run, which it replaces. It
// may be called several times, before Close and after Close(true).
//
// It names neither the environment nor the machine (ADR 0075 §11).
func (r *Run) WriteReport(w io.Writer, rep Report) error {
	r.mu.Lock()
	mountOpts := r.mountOpts
	logs := slices.Clone(r.logs)
	left := slices.Clone(r.left)
	r.mu.Unlock()

	var b bytes.Buffer
	fmt.Fprintln(&b, "--- report of the mount test suite ---")
	hung := false
	if f := rep.Failure; f != nil {
		hung = f.Class == ClassHang
		fmt.Fprintf(&b, "class:    %s\n", describe(f.Class))
		if f.Step >= 0 {
			fmt.Fprintf(&b, "step:     %d\n", f.Step)
			for _, step := range rep.Steps {
				if step.N != f.Step {
					continue
				}
				call, err := json.Marshal(step.Op)
				if err != nil {
					return broken("write the report: %v", err)
				}
				fmt.Fprintf(&b, "call:     %s\n", call)
				break
			}
		}
		if f.Rule != "" {
			fmt.Fprintf(&b, "rule:     %s\n", f.Rule)
		}
		fmt.Fprintf(&b, "failure:  %s\n", f.Text)
		if rep.First != nil {
			// The logs below are of that run, so its class says how long they are.
			hung = rep.First.Class == ClassHang
			fmt.Fprintf(&b, "first:    %s\n", rep.First.Error())
		}
		if f.Facts != nil {
			fmt.Fprintf(&b, "strata:   %s\n", f.Facts.words())
		}
	}
	for _, process := range left {
		fmt.Fprintf(&b, "left:     %s\n", process)
	}
	fmt.Fprintf(&b, "seed:     %d\n", rep.Seed)
	fmt.Fprintf(&b, "kind:     %s\n", rep.Kind)
	fmt.Fprintf(&b, "repeated: %s\n", rep.Repeat.words())
	if rep.Other != nil {
		fmt.Fprintf(&b, "other:    %s\n", rep.Other.Error())
	}
	if rep.OtherDir != "" {
		fmt.Fprintf(&b, "kept in:  %s\n", rep.OtherDir)
	}
	if rep.IsShortest {
		fmt.Fprintln(&b, "history:  the shortest one that was found")
	} else {
		fmt.Fprintln(&b, "history:  not shortened")
	}
	if rep.First != nil {
		fmt.Fprintln(&b, "logs:     of the run that failed first, as is history.jsonl in its directory")
	}
	fmt.Fprintf(&b, "binary:   %s\n", r.version)
	fmt.Fprintf(&b, "go:       %s\n", runtime.Version())
	kernel, err := os.ReadFile("/proc/sys/kernel/osrelease")
	if err != nil {
		kernel = []byte("not known: " + err.Error())
	}
	fmt.Fprintf(&b, "kernel:   %s\n", strings.TrimSpace(string(kernel)))
	if mountOpts == "" {
		mountOpts = "nothing was mounted"
	}
	fmt.Fprintf(&b, "mount:    %s\n", mountOpts)

	fmt.Fprintln(&b, "--- history begins ---")
	for _, step := range rep.Steps {
		line, err := json.Marshal(step)
		if err != nil {
			return broken("write the report: %v", err)
		}
		fmt.Fprintf(&b, "%s\n", line)
	}
	fmt.Fprintln(&b, "--- history ends ---")
	fmt.Fprintln(&b, "To run it again, copy the lines between these two into a file and give its path:")
	fmt.Fprintf(&b, "MOUNTTEST_MACHINE=throwaway MOUNTTEST_STRATA=%s MOUNTTEST_KIND=%s MOUNTTEST_REPLAY=/ABSOLUTE/PATH go test -C mounttest -race -count=1 -v -timeout 14m -run '^TestReplay$' .\n",
		r.config.Binary, rep.Kind)

	lines := 200
	if hung {
		lines = 2000 // SIGQUIT makes strata print every goroutine
	}
	for _, p := range logs {
		fmt.Fprintf(&b, "--- the last %d lines of %s ---\n%s\n", lines, filepath.Base(p.out.Name()), tail(p.out, lines))
	}
	fmt.Fprintln(&b, "--- end of the report ---")

	// To the output first, since that works also if the directory is lost.
	_, writeErr := w.Write(b.Bytes())
	if err := os.WriteFile(filepath.Join(r.dir, reportName), b.Bytes(), 0o600); err != nil {
		return broken("write the report: %v", err)
	}
	if writeErr != nil {
		return broken("write the report: %v", writeErr)
	}
	return nil
}

// words says in a report what came of running the history again.
func (r Repeat) words() string {
	switch r {
	case RepeatNotTried:
		return "not tried"
	case RepeatCameBack:
		return "yes, the failure came back"
	case RepeatGone:
		return "no, the failure did not come back"
	case RepeatNoTime:
		return "no, the time was over first"
	case RepeatOther:
		return "no, a repeat ended in another way"
	}
	return string(r)
}

// describe says what a class means, so that a report can be read without the
// ADR.
func describe(c Class) string {
	switch c {
	case ClassWrong:
		return "wrong (a call gave a result that is not legal)"
	case ClassHang:
		return "hang (a call did not end in time)"
	case ClassEnded:
		return "ended (strata ended without being asked)"
	case ClassHarness:
		return "harness (the suite itself failed, which says nothing about strata)"
	}
	return string(c)
}
