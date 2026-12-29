//go:build linux

package harness

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"sync/atomic"
	"syscall"
	"time"
)

// The limits of ADR 0075 §4. No wait is without one.
const (
	startLimit   = 60 * time.Second  // strata starts and serves
	stopLimit    = 90 * time.Second  // a clean stop
	callLimit    = 180 * time.Second // a call on the mount, unless the worker has another
	goneLimit    = 10 * time.Second  // a process is gone after a signal, or the worker after its last call
	sudoLimit    = 75 * time.Second  // sudo with timeout, which itself needs up to 70 s
	versionLimit = 10 * time.Second  // strata --version
	endedLimit   = time.Second       // the worker is gone after strata ended, so that the step ends within 2 s
)

// proc is a process that the harness started. What it prints goes to a file,
// so that no pipe keeps the harness waiting.
type proc struct {
	name    string
	cmd     *exec.Cmd
	out     *os.File
	started time.Time
	done    chan struct{} // closed when it has ended and was reaped
	asked   atomic.Bool   // the harness asked it to end
}

// startProc starts cmd with out as its output. A goroutine reaps it whenever
// it ends, so nobody has to wait for it.
func startProc(name string, out *os.File, cmd *exec.Cmd) (*proc, error) {
	cmd.Stdout, cmd.Stderr = out, out
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	p := &proc{name: name, cmd: cmd, out: out, started: time.Now(), done: make(chan struct{})}
	go func() {
		_ = cmd.Wait() // how it ended is in cmd.ProcessState
		close(p.done)
	}()
	return p, nil
}

func (p *proc) pid() int { return p.cmd.Process.Pid }

func (p *proc) hasEnded() bool {
	select {
	case <-p.done:
		return true
	default:
		return false
	}
}

// how says how a process that has ended did so, such as "exit status 1".
func (p *proc) how() string { return p.cmd.ProcessState.String() }

// status is the exit status of a process that has ended, or 128 and the signal
// that ended it, as timeout and shells write it.
func (p *proc) status() int {
	if ws, ok := p.cmd.ProcessState.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
		return 128 + int(ws.Signal())
	}
	return p.cmd.ProcessState.ExitCode()
}

type waited int

const (
	hasExited waited = iota
	hasTimedOut
	wasCut // what cut waits for came first
)

// wait waits until p has ended, for at most limit, or until cut is closed. A
// nil cut never is.
func (p *proc) wait(limit time.Duration, cut <-chan struct{}) waited {
	if p.hasEnded() {
		return hasExited
	}
	timer := time.NewTimer(limit)
	defer timer.Stop()
	select {
	case <-p.done:
		return hasExited
	case <-timer.C:
		return hasTimedOut
	case <-cut:
		return wasCut
	}
}

// kill ends p with SIGKILL and says whether it was gone within limit. A
// process that waits in the kernel can outlive the signal.
func (p *proc) kill(limit time.Duration) bool {
	p.asked.Store(true)
	_ = p.cmd.Process.Signal(syscall.SIGKILL)
	return p.wait(limit, nil) == hasExited
}

// quit ends p with SIGQUIT first, so that the log of a Go program shows what
// each goroutine waits for. It says whether p is gone.
func (p *proc) quit() bool {
	p.asked.Store(true)
	_ = p.cmd.Process.Signal(syscall.SIGQUIT)
	if p.wait(goneLimit, nil) == hasExited {
		return true
	}
	return p.kill(goneLimit)
}

// ownGroup keeps the signals of a terminal away from a process.
func ownGroup() *syscall.SysProcAttr { return &syscall.SysProcAttr{Setpgid: true} }

// environment gives PATH, HOME and extra, and nothing else of the environment
// of the suite, so that no credential reaches a child.
func environment(extra ...string) []string {
	var env []string
	for _, name := range []string{"PATH", "HOME"} {
		if value, ok := os.LookupEnv(name); ok {
			env = append(env, name+"="+value)
		}
	}
	return append(env, extra...)
}

// sudo is one command that ran, or still runs, as root.
type sudo struct {
	*proc
	waited waited
	noLog  error // why its output is lost, or nil
}

// runSudo runs mount or umount as root and waits for it. It writes the output
// into a new file in dir. timeout is inside sudo, since the user of the suite
// may not send a signal to a process of root.
//
// An umount runs also if that file cannot be made, such as on a full disk. Its
// output is worth less than a machine without a mount whose server is gone.
func runSudo(dir string, cut <-chan struct{}, args ...string) (sudo, error) {
	out, noLog := os.CreateTemp(dir, args[0]+"-*.log")
	if noLog != nil {
		if args[0] != "umount" {
			return sudo{}, noLog
		}
		null, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
		if err != nil {
			return sudo{}, errors.Join(noLog, err)
		}
		out = null
	}
	cmd := exec.Command("sudo", append([]string{"-n", "timeout", "-k", "10", "60"}, args...)...)
	cmd.Env = environment()
	cmd.Dir = "/"
	p, err := startProc(args[0], out, cmd)
	if err != nil {
		out.Close()
		return sudo{}, err
	}
	return sudo{proc: p, waited: p.wait(sudoLimit, cut), noLog: noLog}, nil
}

// tail gives the last lines that the command printed, or says why there is no
// log of them.
func (s sudo) tail(lines int) string {
	if s.noLog != nil {
		return fmt.Sprintf("(there is no log: %v)", s.noLog)
	}
	return tail(s.out, lines)
}

// passedLimit says whether timeout ended the command, or nothing did.
func (s sudo) passedLimit() bool {
	if s.waited == hasTimedOut {
		return true
	}
	return s.waited == hasExited && (s.status() == 124 || s.status() == 137)
}

func (s sudo) failed() bool { return s.waited == hasExited && s.status() != 0 }

// readLog reads all that is in a log so far. It does not move the place at
// which the process writes.
func readLog(f *os.File) (string, error) {
	info, err := f.Stat()
	if err != nil {
		return "", err
	}
	text, err := io.ReadAll(io.NewSectionReader(f, 0, info.Size()))
	return string(text), err
}

// tail gives the last lines of a log, without the name of the machine.
func tail(f *os.File, lines int) string {
	const most = 4 << 20
	info, err := f.Stat()
	if err != nil {
		return fmt.Sprintf("(the log cannot be read: %v)", err)
	}
	start := max(0, info.Size()-most)
	text, err := io.ReadAll(io.NewSectionReader(f, start, info.Size()-start))
	if err != nil {
		return fmt.Sprintf("(the log cannot be read: %v)", err)
	}
	all := strings.Split(strings.TrimRight(string(text), "\n"), "\n")
	if len(all) > lines {
		all = all[len(all)-lines:]
	}
	return withoutHost(strings.Join(all, "\n"))
}

// withoutHost replaces the name of the machine, which sudo prints in some of
// its errors, and which no report may contain.
func withoutHost(text string) string {
	host, err := os.Hostname()
	if err != nil || host == "" || host == "localhost" {
		return text
	}
	short, _, _ := strings.Cut(host, ".")
	for _, name := range []string{host, short} {
		if name == "" {
			continue
		}
		text = regexp.MustCompile(`\b`+regexp.QuoteMeta(name)+`\b`).ReplaceAllString(text, "MACHINE")
	}
	return text
}
