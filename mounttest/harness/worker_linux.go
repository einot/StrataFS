//go:build linux

package harness

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

const (
	// workerMarker is the first argument of a worker, and the directory of its
	// run is the second, so that Clean can find it.
	workerMarker = "mounttest-worker"

	// envRoot tells a process that it is a worker, and below which directory it
	// makes its calls. envLocal is set if that is on a local disk.
	envRoot  = "MOUNTTEST_WORKER_ROOT"
	envLocal = "MOUNTTEST_WORKER_LOCAL"

	// maxData bounds what one call may write or read, so that a wrong size
	// cannot take all memory of the machine.
	maxData = 256 << 20
)

// answer is what the worker sends back for one call: a line of JSON and then
// the bytes of Result.Data.
type answer struct {
	Refused string `json:"refused,omitempty"` // why no call was made, or no result can be given
	Bytes   int64  `json:"bytes"`
	Result  Result `json:"result"`
}

// Worker makes calls in a process of its own, so that one that hangs blocks
// only that process.
type Worker struct {
	Limit time.Duration // for one call; 180 s unless it is changed before the call

	run     *Run // nil for a local worker
	p       *proc
	in, out *os.File
	answers chan answer // closed when the worker sends no more

	mu     sync.Mutex // one call at a time
	sent   *sentCall  // the call of Send, until its Wait has returned
	closed bool

	// Without mu, since LoseClient does not wait for a call that has it.
	broken atomic.Bool // the harness killed it, or it ended by itself
	lost   atomic.Bool // LoseClient killed it, and nobody else waits for it
}

// sentCall is a call whose result Wait has not given yet.
type sentCall struct {
	op      Op
	step    int
	limit   time.Duration
	at      time.Time
	waiting bool // a Wait waits for it
}

// NewLocalWorker makes a worker on a directory of a local disk, without strata.
// Its OpReadAll reads without O_DIRECT, and it keeps no history.
func NewLocalWorker(dir string) (*Worker, error) {
	root, err := followDir(dir)
	if err != nil {
		return nil, broken("the directory of a local worker: %v", err)
	}
	out, err := os.CreateTemp("", workerMarker+"-*.log")
	if err != nil {
		return nil, broken("the log of a local worker: %v", err)
	}
	// The open file is enough, and without a name nobody has to remove it.
	_ = os.Remove(out.Name())
	w, err := startWorker(root, root, out, true)
	if err != nil {
		out.Close()
		return nil, broken("start a local worker: %v", err)
	}
	return w, nil
}

// startWorker starts this program again as a worker that makes its calls below
// root. dir is the directory that Clean knows it by.
func startWorker(root, dir string, out *os.File, local bool) (*Worker, error) {
	if os.Getenv(envRoot) != "" {
		// Otherwise a test binary without WorkerMain would run its tests in each
		// worker, and each of those would start workers again.
		return nil, fmt.Errorf("this process is a worker itself: WorkerMain must be the first call of TestMain")
	}
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	opsRead, opsWrite, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	answersRead, answersWrite, err := os.Pipe()
	if err != nil {
		opsRead.Close()
		opsWrite.Close()
		return nil, err
	}

	cmd := exec.Command(exe, workerMarker, dir)
	// A program built with -race waits 1 s before it exits, unless GORACE says
	// otherwise, and each worker would cost that second.
	cmd.Env = environment("GODEBUG=asyncpreemptoff=1", "GORACE=atexit_sleep_ms=0", envRoot+"="+root)
	if local {
		cmd.Env = append(cmd.Env, envLocal+"=1")
	}
	cmd.Dir = "/"
	cmd.SysProcAttr = ownGroup()
	cmd.Stdin = opsRead
	// Not its standard output, which other code in the test binary may write to.
	cmd.ExtraFiles = []*os.File{answersWrite}
	p, err := startProc("the worker", out, cmd)
	opsRead.Close()
	answersWrite.Close()
	if err != nil {
		opsWrite.Close()
		answersRead.Close()
		return nil, err
	}

	w := &Worker{Limit: callLimit, p: p, in: opsWrite, out: answersRead, answers: make(chan answer, 1)}
	go readAnswers(answersRead, w.answers)
	return w, nil
}

// readAnswers hands on what the worker sends until it ends or its pipe is
// closed. There is one call at a time, so the one place of the channel is
// enough for an answer that nobody waits for any more.
func readAnswers(f *os.File, answers chan<- answer) {
	defer close(answers)
	in := bufio.NewReaderSize(f, 64<<10)
	for {
		line, err := in.ReadBytes('\n')
		if err != nil {
			return
		}
		var a answer
		if json.Unmarshal(line, &a) != nil || a.Bytes < 0 || a.Bytes > maxData {
			return
		}
		if a.Bytes > 0 {
			a.Result.Data = make([]byte, a.Bytes)
			if _, err := io.ReadFull(in, a.Result.Data); err != nil {
				return
			}
		}
		answers <- a
	}
}

// Do makes one call and waits for its result, for at most Limit. A call that
// fails on the mount is no error of Do: it is Result.Errno.
func (w *Worker) Do(op Op) (Result, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	limit := w.Limit
	step, line, err := w.begin(op)
	if err != nil {
		return Result{}, err
	}
	var ended <-chan struct{}
	if w.run != nil {
		ended = w.run.strataEnds()
	}
	timer := time.NewTimer(limit)
	defer timer.Stop()
	if err := w.write(step, line); err != nil {
		return Result{}, err
	}

	var a answer
	var answered bool
	select {
	case a, answered = <-w.answers:
	case <-ended:
		// The answer can have come at the same moment, and then it counts.
		select {
		case a, answered = <-w.answers:
		default:
		}
		if !answered {
			w.end(endedLimit)
			if err := w.run.ended(step); err != nil {
				return Result{}, err
			}
			return Result{}, brokenAt(step, "strata was stopped during the call %s", op.Kind)
		}
	case <-timer.C:
		select {
		case a, answered = <-w.answers:
		default:
		}
		if !answered {
			return Result{}, w.hang(step, op, limit)
		}
	}
	return w.take(step, op, a, answered)
}

// Send sends one call and does not wait for its result. It makes the checks of
// Do. After it comes Wait or LoseClient, and no other call.
func (w *Worker) Send(op Op) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	limit := w.Limit
	step, line, err := w.begin(op)
	if err != nil {
		return err
	}
	at := time.Now()
	if err := w.write(step, line); err != nil {
		return err
	}
	w.sent = &sentCall{op: op, step: step, limit: limit, at: at}
	return nil
}

// HasAnswer says whether the answer to the call of Send is here, and Wait has
// not taken it. It waits for nothing.
func (w *Worker) HasAnswer() bool { return len(w.answers) > 0 }

// Wait waits for the result of the call of Send, for at most Limit since Send.
// An End does not end the wait, and neither does a new Start. If strata ends
// without being asked, that is a failure of ClassEnded.
//
// It does not hold the lock of the worker while it waits.
func (w *Worker) Wait() (Result, error) {
	w.mu.Lock()
	sent := w.sent
	if sent == nil || sent.waiting {
		w.mu.Unlock()
		return Result{}, broken("no call was sent whose result nobody waits for")
	}
	sent.waiting = true
	w.mu.Unlock()
	defer func() {
		w.mu.Lock()
		w.sent = nil
		w.mu.Unlock()
	}()

	timer := time.NewTimer(max(0, time.Until(sent.at.Add(sent.limit))))
	defer timer.Stop()
	// It asks again and again, since the strata that should run can change while
	// it waits.
	var tick <-chan time.Time
	if w.run != nil {
		ticker := time.NewTicker(20 * time.Millisecond)
		defer ticker.Stop()
		tick = ticker.C
	}
	for {
		isLate := false
		select {
		case a, answered := <-w.answers:
			return w.take(sent.step, sent.op, a, answered)
		case <-timer.C:
			isLate = true
		case <-tick:
			if !w.run.hasEndedUnasked() {
				continue
			}
		}
		// The answer can have come at the same moment, or long before this Wait,
		// and then it counts.
		select {
		case a, answered := <-w.answers:
			return w.take(sent.step, sent.op, a, answered)
		default:
		}
		if w.run != nil {
			if err := w.run.ended(sent.step); err != nil {
				w.end(endedLimit)
				return Result{}, err
			}
		}
		if isLate {
			return Result{}, w.hang(sent.step, sent.op, sent.limit)
		}
	}
}

// begin checks whether a call may be made, puts it into the history, and gives
// its step and the line for the worker. The caller holds w.mu.
func (w *Worker) begin(op Op) (step int, line []byte, err error) {
	if w.closed || w.broken.Load() {
		return -1, nil, broken("the worker has ended, so it makes no call")
	}
	if w.sent != nil {
		return -1, nil, broken("the call %s was sent, and no Wait has returned since", w.sent.op.Kind)
	}
	step = -1
	if w.run != nil {
		if err := w.run.fits(true); err != nil {
			return -1, nil, err
		}
		// Without the mount, the calls would go to the local disk below it.
		if _, err := w.run.mounted(); err != nil {
			return -1, nil, err
		}
		if step, err = w.run.record(op); err != nil {
			return -1, nil, err
		}
	}
	line, err = json.Marshal(op)
	if err != nil {
		return step, nil, brokenAt(step, "the call cannot be sent: %v", err)
	}
	return step, append(line, '\n'), nil
}

// write sends a line of begin to the worker.
func (w *Worker) write(step int, line []byte) error {
	_ = w.in.SetWriteDeadline(time.Now().Add(goneLimit))
	if _, err := w.in.Write(line); err != nil {
		w.end(goneLimit)
		return brokenAt(step, "the call cannot be sent to the worker: %v; the last lines of its log:\n%s", err, tail(w.p.out, 20))
	}
	return nil
}

// take makes the result of a call from what the worker sent. answered is false
// if it sends no more.
func (w *Worker) take(step int, op Op, a answer, answered bool) (Result, error) {
	if !answered {
		w.end(goneLimit)
		if w.run != nil {
			if err := w.run.ended(step); err != nil {
				return Result{}, err
			}
		}
		if w.lost.Load() {
			return Result{}, brokenAt(step, "the client was lost during the call %s", op.Kind)
		}
		return Result{}, brokenAt(step, "the worker ended without an answer; the last lines of its log:\n%s", tail(w.p.out, 20))
	}
	if a.Refused != "" {
		return Result{}, brokenAt(step, "%s: %s", op.Kind, a.Refused)
	}
	if w.run != nil {
		if err := w.run.answered(step, a.Result); err != nil {
			return Result{}, err
		}
	}
	return a.Result, nil
}

// brokenAt is broken for a call that is in the history.
func brokenAt(step int, format string, args ...any) error {
	return &Failure{Class: ClassHarness, Step: step, Text: fmt.Sprintf(format, args...)}
}

// hang does what ADR 0075 §4 asks for after a call that passed its limit: the
// facts first, then the end of strata, then that of the worker.
func (w *Worker) hang(step int, op Op, limit time.Duration) error {
	text := fmt.Sprintf("the call %s did not end within %v", op.Kind, limit)
	var err error
	if w.run != nil {
		err = w.run.hang(step, text)
	} else {
		err = &Failure{Class: ClassHang, Step: step, Text: text}
	}
	w.end(goneLimit)
	return err
}

// lose kills the worker and does not wait for it: it closes its files, and that
// can wait in the kernel for a server that is dead.
func (w *Worker) lose() {
	w.lost.Store(true)
	w.broken.Store(true)
	w.p.asked.Store(true)
	_ = w.p.cmd.Process.Signal(syscall.SIGKILL)
}

// end kills the worker and says whether it is gone.
func (w *Worker) end(limit time.Duration) bool {
	w.broken.Store(true)
	if w.lost.Load() {
		return true // LoseClient has killed it, waits for it, and names it if it stays
	}
	gone := w.p.kill(limit)
	w.in.Close()
	w.out.Close()
	return gone
}

// Close ends the worker by the end of its input. After a history without a
// failure, the suite has closed all files before, so nothing is stored here.
// After a failure, or when the time is over, files can be open, and the kernel
// closes them.
func (w *Worker) Close() error {
	return w.close(false)
}

// close ends the worker, at once if force is set.
func (w *Worker) close(force bool) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return nil
	}
	w.closed = true
	if w.run == nil {
		defer w.p.out.Close()
	}

	if w.broken.Load() || force {
		if !w.end(goneLimit) && w.run != nil {
			w.run.leave(w.p)
		}
		return nil
	}

	var ended <-chan struct{}
	if w.run != nil {
		ended = w.run.strataEnds()
	}
	w.in.Close()
	switch w.p.wait(goneLimit, ended) {
	case wasCut:
		if !w.end(endedLimit) {
			w.run.leave(w.p)
		}
		return w.run.ended(-1)
	case hasTimedOut:
		if !w.end(goneLimit) && w.run != nil {
			w.run.leave(w.p)
		}
		return broken("the worker did not end within %v after its input ended, and was killed", goneLimit)
	}
	w.out.Close()
	if w.p.status() != 0 {
		// Such as the race detector, which ends a program with status 66.
		return broken("the worker ended with %s; the last lines of its log:\n%s", w.p.how(), tail(w.p.out, 20))
	}
	return nil
}
