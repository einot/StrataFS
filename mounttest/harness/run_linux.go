//go:build linux

package harness

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	mathrand "math/rand/v2"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// The names in the directory of a run.
const (
	runPrefix   = "mounttest-"
	markName    = "mark"
	bucketName  = "bucket"
	mountName   = "mnt"
	historyName = "history.jsonl"
	reportName  = "report.txt"
)

// Run is one run of strata in a directory of its own. Its steps are made one
// after the other.
type Run struct {
	dir, bucket, mnt string
	config           Config
	began            time.Time
	version          string // what strata --version printed

	// lock is the open mark. Close(false) lets go of its flock, and Close(true)
	// does not: then the kernel does it when this process ends, however it ends.
	lock    *os.File
	history *os.File
	created bool // the commands of Config.Create ran, or one failed

	mu        sync.Mutex
	closed    bool
	port      int      // the same for each Start, until LoseClient takes another
	keepsPort bool     // a mount of port was removed by force, so no other run may have it
	hung      bool     // some step passed its limit
	reported  bool     // a step said already that strata ended
	strata    *proc    // nil if none should run
	mounting  *proc    // the last mount command, which can outlive its step
	options   string   // of the mount command that strata printed last
	mountOpts string   // of the last mount, as mountinfo shows them
	logs      []*proc  // each strata that was started
	left      []string // processes that outlived SIGKILL
	workers   []*Worker
	steps     []Step
	logCount  map[string]int
}

// NewRun resolves dir, makes the directory of a new run in it, and marks and
// locks that.
func NewRun(dir string, c Config) (*Run, error) {
	base, err := resolveDir(dir)
	if err != nil {
		return nil, broken("the directory for runs: %v", err)
	}
	if !filepath.IsAbs(c.Binary) {
		return nil, broken("the path of the binary %q is not absolute", c.Binary)
	}
	var random [8]byte
	if _, err := rand.Read(random[:]); err != nil {
		return nil, broken("the name of a run: %v", err)
	}
	id := hex.EncodeToString(random[:])
	port, err := takePort()
	if err != nil {
		return nil, err
	}

	r := &Run{
		dir:      filepath.Join(base, runPrefix+id),
		config:   c,
		port:     port,
		began:    time.Now(),
		logCount: make(map[string]int),
	}
	r.bucket = filepath.Join(r.dir, bucketName)
	r.mnt = filepath.Join(r.dir, mountName)
	if err := os.Mkdir(r.dir, 0o700); err != nil {
		givePort(port)
		return nil, broken("make the directory of the run: %v", err)
	}
	if err := r.prepare(id); err != nil {
		if r.lock != nil {
			_ = r.Close(false)
		} else {
			// Without the lock, only an empty directory may go. Clean takes the
			// rest.
			if nothingMounted(r.dir) == nil {
				_ = os.Remove(r.dir)
			}
			givePort(port)
		}
		return nil, err
	}
	return r, nil
}

func (r *Run) prepare(id string) error {
	mark, err := os.OpenFile(filepath.Join(r.dir, markName), os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return broken("make the mark of the run: %v", err)
	}
	if err := syscall.Flock(int(mark.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		mark.Close()
		return broken("lock the mark of the run: %v", err)
	}
	r.lock = mark
	if _, err := mark.WriteString(id); err != nil {
		return broken("write the mark of the run: %v", err)
	}
	for _, dir := range []string{r.bucket, r.mnt} {
		if err := os.Mkdir(dir, 0o700); err != nil {
			return broken("make a directory of the run: %v", err)
		}
	}
	r.history, err = os.OpenFile(filepath.Join(r.dir, historyName), os.O_WRONLY|os.O_APPEND|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return broken("make the history of the run: %v", err)
	}
	p, err := r.once("version", versionLimit, []string{"--version"})
	if err != nil {
		return err
	}
	text, err := readLog(p.out)
	if err != nil {
		return broken("read what strata --version printed: %v", err)
	}
	r.version = strings.TrimSpace(text)
	if r.version == "" {
		return broken("strata --version printed nothing")
	}
	return nil
}

// ports has the ports of the runs of this process. A run does not listen while
// strata is down, so the kernel would give its port to another run.
var ports = struct {
	sync.Mutex
	taken map[int]bool
}{taken: make(map[int]bool)}

// takePort finds a free port below the range from which the kernel takes the
// ports of clients: while strata is down, the client's own attempt to connect
// could take one of that range.
func takePort() (int, error) {
	const first, last = 20500, 29999
	ports.Lock()
	defer ports.Unlock()
	for range 500 {
		port := first + mathrand.IntN(last-first+1)
		if ports.taken[port] {
			continue
		}
		l, err := net.Listen("tcp4", address(port))
		if err != nil {
			continue
		}
		if err := l.Close(); err != nil {
			continue
		}
		ports.taken[port] = true
		return port, nil
	}
	return 0, broken("no free port was found between %d and %d", first, last)
}

func givePort(port int) {
	ports.Lock()
	defer ports.Unlock()
	delete(ports.taken, port)
}

func (r *Run) portNow() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.port
}

// keepPort is called before a mount is removed by force. The kernel can still
// hold that mount and try its port again and again, and no strata of another
// run may be there then.
func (r *Run) keepPort() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.keepsPort = true
}

// letPortGo gives the port back, unless keepPort was called for it.
func (r *Run) letPortGo() {
	r.mu.Lock()
	port, keeps := r.port, r.keepsPort
	r.mu.Unlock()
	if !keeps {
		givePort(port)
	}
}

// keptLocks has the locked marks of the runs that Close(true) kept. Go closes a
// file that nothing refers to, and that would let go of the lock. Then a clean-up
// could delete the report while the suite still needs it.
var keptLocks struct {
	sync.Mutex
	marks []*os.File
}

func keepLock(mark *os.File) {
	keptLocks.Lock()
	defer keptLocks.Unlock()
	keptLocks.marks = append(keptLocks.marks, mark)
}

func address(port int) string { return "127.0.0.1:" + strconv.Itoa(port) }

// Dir is the resolved directory of the run.
func (r *Run) Dir() string { return r.dir }

// MountPoint is where Mount mounts.
func (r *Run) MountPoint() string { return r.mnt }

// Pid is the process id of strata, or 0 if none runs.
func (r *Run) Pid() int {
	if p := r.current(); p != nil && !p.hasEnded() {
		return p.pid()
	}
	return 0
}

func (r *Run) current() *proc {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.strata
}

// drop notes that no strata should run.
func (r *Run) drop() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.strata = nil
}

// strataEnds gives a channel that closes when strata ends, or nil if none
// should run or it was asked to end.
func (r *Run) strataEnds() <-chan struct{} {
	if p := r.current(); p != nil && !p.asked.Load() {
		return p.done
	}
	return nil
}

// hasEndedUnasked says whether the strata that should run now has ended by
// itself. Unlike ended, it does not count as a report of that.
func (r *Run) hasEndedUnasked() bool {
	p := r.current()
	return p != nil && p.hasEnded() && !p.asked.Load()
}

// ended gives a failure if strata has ended without being asked, else nil.
func (r *Run) ended(step int) error {
	p := r.current()
	if p == nil || !p.hasEnded() || p.asked.Load() {
		return nil
	}
	r.mu.Lock()
	r.reported = true
	r.mu.Unlock()
	return &Failure{
		Class: ClassEnded,
		Step:  step,
		Text:  fmt.Sprintf("strata ended without being asked (%s); the last lines of its log:\n%s", p.how(), tail(p.out, 20)),
	}
}

// endedUnseen is ended, but gives nil if a step reported it before. Both Close
// functions use it, so that they hide no end of strata and repeat none.
func (r *Run) endedUnseen() error {
	r.mu.Lock()
	seen := r.reported
	r.mu.Unlock()
	if seen {
		return nil
	}
	return r.ended(-1)
}

// leave notes a process that is still there after SIGKILL. The goroutine of
// startProc reaps it if it ever ends.
func (r *Run) leave(p *proc) {
	r.mu.Lock()
	defer r.mu.Unlock()
	text := fmt.Sprintf("%s (process %d) was still there after SIGKILL", p.name, p.pid())
	if !slices.Contains(r.left, text) {
		r.left = append(r.left, text)
	}
}

// Left names each process of the run that was still there after SIGKILL, with
// the words of the report.
func (r *Run) Left() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.left)
}

// hang makes the failure of a step that passed its limit. If there is a
// strata, it collects the facts first and then ends it, so that its log shows
// what each goroutine waits for.
func (r *Run) hang(step int, text string) error {
	r.mu.Lock()
	r.hung = true
	p := r.strata
	r.mu.Unlock()
	f := &Failure{Class: ClassHang, Step: step, Text: text}
	if p == nil {
		return f
	}
	facts := r.Probe()
	f.Facts = &facts
	f.Text += ": " + facts.words()
	if !p.quit() {
		r.leave(p)
	}
	r.drop()
	return f
}

// fits says whether a step may be made at all: the run is open, its directory
// is still its own, and strata has not ended by itself.
func (r *Run) fits(needsStrata bool) error {
	r.mu.Lock()
	closed := r.closed
	r.mu.Unlock()
	if closed {
		return broken("the run is closed")
	}
	if err := isMarkedBy(r.dir, r.lock); err != nil {
		return broken("the run has lost its directory: %v", err)
	}
	if err := r.ended(-1); err != nil {
		return err
	}
	if needsStrata && r.current() == nil {
		return broken("no strata runs")
	}
	return nil
}

// isMarkedBy says whether the mark in dir is the open file mark. While it is,
// the lock on that file is the lock of dir.
func isMarkedBy(dir string, mark *os.File) error {
	held, err := mark.Stat()
	if err != nil {
		return err
	}
	there, err := os.Lstat(filepath.Join(dir, markName))
	if err != nil {
		return err
	}
	if !os.SameFile(held, there) {
		return errors.New("its mark is another file than the locked one")
	}
	return nil
}

func readMounts() (string, error) {
	text, err := os.ReadFile("/proc/self/mountinfo")
	return string(text), err
}

// mounted gives the options of the mount of the run, or an error if none is
// there.
func (r *Run) mounted() (string, error) {
	info, err := readMounts()
	if err != nil {
		return "", broken("read the mounts: %v", err)
	}
	m, ok := mountAt(info, r.mnt)
	if !ok {
		return "", broken("nothing is mounted at %s", r.mnt)
	}
	if m.fstype != "nfs" {
		return "", broken("the mount at %s has the type %q and not \"nfs\"", r.mnt, m.fstype)
	}
	return m.options, nil
}

// newLog makes a log in the directory of the run, such as strata-1.log.
func (r *Run) newLog(name string) (*os.File, error) {
	r.mu.Lock()
	r.logCount[name]++
	file := fmt.Sprintf("%s-%d.log", name, r.logCount[name])
	r.mu.Unlock()
	f, err := os.OpenFile(filepath.Join(r.dir, file), os.O_RDWR|os.O_APPEND|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return nil, broken("make a log: %v", err)
	}
	return f, nil
}

// startStrata starts the binary under test. GOTRACEBACK=all makes SIGQUIT show
// every goroutine.
func (r *Run) startStrata(name string, args []string) (*proc, error) {
	out, err := r.newLog(name)
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(r.config.Binary, args...)
	cmd.Env = environment("GOTRACEBACK=all")
	cmd.Dir = r.dir
	cmd.SysProcAttr = ownGroup()
	p, err := startProc("strata", out, cmd)
	if err != nil {
		out.Close()
		return nil, broken("start strata: %v", err)
	}
	return p, nil
}

// once runs a command of strata that ends by itself.
func (r *Run) once(name string, limit time.Duration, args []string) (*proc, error) {
	p, err := r.startStrata(name, args)
	if err != nil {
		return nil, err
	}
	if p.wait(limit, nil) != hasExited {
		if !p.quit() {
			r.leave(p)
		}
		return nil, broken("strata %s did not end within %v; the last lines of its log:\n%s", strings.Join(args, " "), limit, tail(p.out, 20))
	}
	if p.status() != 0 {
		return nil, broken("strata %s ended with %s; the last lines of its log:\n%s", strings.Join(args, " "), p.how(), tail(p.out, 20))
	}
	return p, nil
}

var servingLine = regexp.MustCompile(`(?m)^strata is serving NFSv3 on (\S+)$`)

// Start starts strata, at the same port until LoseClient takes another, and
// waits until it serves.
func (r *Run) Start() error {
	if err := r.fits(false); err != nil {
		return err
	}
	if r.current() != nil {
		return broken("strata runs already")
	}
	if !r.created {
		r.created = true
		for _, command := range r.config.Create {
			args := make([]string, len(command))
			for i, arg := range command {
				args[i] = strings.ReplaceAll(arg, "{bucket}", r.bucket)
			}
			if _, err := r.once("create", startLimit, args); err != nil {
				return err
			}
		}
	}

	args := append([]string{"--bucket", r.bucket, "--listen", address(r.portNow())}, r.config.Flags...)
	p, err := r.startStrata("strata", args)
	if err != nil {
		return err
	}
	r.mu.Lock()
	r.strata, r.options = p, ""
	r.logs = append(r.logs, p)
	r.mu.Unlock()

	timer := time.NewTimer(startLimit)
	defer timer.Stop()
	tick := time.NewTicker(20 * time.Millisecond)
	defer tick.Stop()
	var servedAt time.Time
	for {
		text, err := readLog(p.out)
		if err != nil {
			return broken("read the log of strata: %v", err)
		}
		if served := servingLine.FindStringSubmatch(text); served != nil {
			err := r.takeOptions(served[1], text)
			if err == nil {
				return nil
			}
			// The rest of the output can follow a moment later.
			if servedAt.IsZero() {
				servedAt = time.Now()
			} else if time.Since(servedAt) > time.Second {
				return broken("%v; the last lines of the log of strata:\n%s", err, tail(p.out, 20))
			}
		}
		select {
		case <-p.done:
			return r.ended(-1)
		case <-timer.C:
			return r.hang(-1, fmt.Sprintf("strata neither served nor ended within %v", startLimit))
		case <-tick.C:
		}
	}
}

// takeOptions takes the mount options from the output of strata, if it serves
// at the port of the run.
func (r *Run) takeOptions(served, output string) error {
	want := r.portNow()
	if served != address(want) {
		return fmt.Errorf("strata serves on %s and not on %s", served, address(want))
	}
	options, port, err := ParseMountLine(output)
	if err != nil {
		return err
	}
	if port != want {
		return fmt.Errorf("the mount command of strata has the port %d and not %d", port, want)
	}
	r.mu.Lock()
	r.options = options
	r.mu.Unlock()
	return nil
}

// Stop stops strata with SIGTERM. A clean stop has the status 0 and the record
// "clean shutdown".
func (r *Run) Stop() error { return r.End("TERM") }

// endSignals are the signals of End.
var endSignals = map[string]syscall.Signal{
	"KILL": syscall.SIGKILL,
	"HUP":  syscall.SIGHUP,
	"QUIT": syscall.SIGQUIT,
	"ABRT": syscall.SIGABRT,
	"TERM": syscall.SIGTERM,
	"INT":  syscall.SIGINT,
}

// End sends the signal "KILL", "HUP", "QUIT", "ABRT", "TERM" or "INT" to strata
// and waits until it has ended. "TERM" and "INT" are a clean stop: it needs the
// status 0 and the record "clean shutdown", and has the limits, the failures
// and the rule M7 of Stop. For the other four, strata must be gone within 10 s.
// How it ended is not judged, but for KILL: if another thing ended strata
// first, that is a failure of ClassEnded.
func (r *Run) End(signal string) error {
	if _, ok := endSignals[signal]; !ok {
		return broken("%q is no signal that ends strata here", signal)
	}
	if err := r.fits(true); err != nil {
		return err
	}
	if signal == "TERM" || signal == "INT" {
		return r.stop(r.current(), signal)
	}
	return r.crash(r.current(), signal)
}

// ask sends one of endSignals to strata.
func (r *Run) ask(p *proc, signal string) error {
	p.asked.Store(true) // before the signal, so that no Wait takes the end for one unasked
	err := p.cmd.Process.Signal(endSignals[signal])
	if err == nil {
		return nil
	}
	if errors.Is(err, os.ErrProcessDone) && p.wait(goneLimit, nil) == hasExited {
		return r.endedBefore(p)
	}
	return broken("send SIG%s to strata: %v", signal, err)
}

// endedBefore gives the failure of a strata that had ended before the signal
// that was to end it.
func (r *Run) endedBefore(p *proc) error {
	p.asked.Store(false)
	return r.ended(-1)
}

func (r *Run) crash(p *proc, signal string) error {
	if err := r.ask(p, signal); err != nil {
		return err
	}
	if p.wait(goneLimit, nil) != hasExited {
		if !p.kill(goneLimit) {
			r.leave(p)
		}
		r.drop()
		return broken("strata had not ended %v after SIG%s; was the suite started with this signal ignored?", goneLimit, signal)
	}
	// Only SIGKILL leaves a status that nothing in strata gives.
	if signal == "KILL" && p.status() != 128+int(syscall.SIGKILL) {
		return r.endedBefore(p)
	}
	r.drop()
	return nil
}

// stop ends strata with "TERM" or "INT" and judges its clean stop.
func (r *Run) stop(p *proc, signal string) error {
	if err := r.ask(p, signal); err != nil {
		return err
	}
	if p.wait(stopLimit, nil) != hasExited {
		return r.hang(-1, fmt.Sprintf("strata had not ended %v after SIG%s", stopLimit, signal))
	}
	r.drop()

	text, err := readLog(p.out)
	if err != nil {
		return broken("read the log of strata: %v", err)
	}
	var wrong string
	switch {
	case p.status() != 0:
		wrong = fmt.Sprintf("strata ended with %s after SIG%s, and a clean stop has the status 0", p.how(), signal)
	case !strings.Contains(text, `msg="clean shutdown"`):
		wrong = fmt.Sprintf(`strata ended after SIG%s without the record "clean shutdown"`, signal)
	default:
		return nil
	}
	return &Failure{
		Class: ClassWrong,
		Step:  -1,
		Rule:  "M7",
		Text:  wrong + "; the last lines of its log:\n" + tail(p.out, 20),
	}
}

// Mount mounts with the command that strata printed, at the mount point of the
// run.
func (r *Run) Mount() error {
	if err := r.fits(true); err != nil {
		return err
	}
	r.mu.Lock()
	options, earlier := r.options, r.mounting
	r.mu.Unlock()
	if options == "" {
		return broken("strata does not serve yet, so there are no mount options")
	}
	if earlier != nil && !earlier.hasEnded() {
		return broken("an earlier mount command still runs")
	}
	info, err := readMounts()
	if err != nil {
		return broken("read the mounts: %v", err)
	}
	if points := MountsBelow(info, r.dir); len(points) > 0 {
		return broken("something is mounted already at %s", points[0])
	}

	s, err := runSudo(r.dir, r.strataEnds(), "mount", "-t", "nfs", "-o", options, "127.0.0.1:/", r.mnt)
	if err != nil {
		return broken("run mount: %v", err)
	}
	r.mu.Lock()
	r.mounting = s.proc
	r.mu.Unlock()
	if err := r.ended(-1); err != nil {
		return err
	}
	if s.passedLimit() {
		return r.hang(-1, "mount passed its limit of 60 s")
	}
	if s.failed() {
		return broken("mount ended with %s:\n%s", s.how(), s.tail(20))
	}
	shown, err := r.mounted()
	if err != nil {
		return err
	}
	r.mu.Lock()
	r.mountOpts = shown
	r.mu.Unlock()
	return nil
}

// Unmount unmounts, and strata goes on. The suite has closed all files before.
// If umount hangs, the mount is removed by force at once.
func (r *Run) Unmount() error {
	if err := r.fits(true); err != nil {
		return err
	}
	if _, err := r.mounted(); err != nil {
		return err
	}
	err := r.unmount()
	var f *Failure
	if errors.As(err, &f) && f.Class == ClassHang {
		r.keepPort()
		_, _ = forceUnmount(r.dir) // the hang is the failure; Close tries again
	}
	return err
}

// LoseClient takes the client away for good: it kills the workers, removes the
// mount by force, and takes another port for the next Start. No strata may run.
// After it come Start, Mount and NewWorker.
//
// It waits for no worker before the mount is gone, since only that ends the
// calls that wait in the kernel for the dead server.
func (r *Run) LoseClient() error {
	if err := r.fits(false); err != nil {
		return err
	}
	if r.current() != nil {
		return broken("strata still runs, so its client is not taken away")
	}
	r.mu.Lock()
	mounting := r.mounting
	r.mu.Unlock()
	if mounting != nil && !mounting.hasEnded() {
		return broken("an earlier mount command still runs")
	}
	// First, so that a run without another port still has its client. The old
	// port stays taken, so this one differs.
	port, err := takePort()
	if err != nil {
		return err
	}

	r.mu.Lock()
	workers := r.workers
	r.workers = nil // Close does not wait for them again
	r.keepsPort = true
	r.mu.Unlock()
	for _, w := range workers {
		w.lose()
	}
	_, err = forceUnmount(r.dir) // a passed limit counts only if the mount stays
	for _, w := range workers {
		if w.p.wait(goneLimit, nil) != hasExited {
			r.leave(w.p)
		}
		w.in.Close()
		w.out.Close()
	}
	if err != nil {
		givePort(port)
		return broken("remove the mount of the lost client: %v", err)
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	r.port, r.keepsPort = port, false
	return nil
}

// unmount runs a plain umount, which needs a strata that answers.
func (r *Run) unmount() error {
	s, err := runSudo(r.dir, r.strataEnds(), "umount", r.mnt)
	if err != nil {
		return broken("run umount: %v", err)
	}
	if err := r.ended(-1); err != nil {
		return err
	}
	if s.passedLimit() {
		return r.hang(-1, "umount passed its limit of 60 s")
	}
	if s.failed() {
		return broken("umount ended with %s:\n%s", s.how(), s.tail(20))
	}
	info, err := readMounts()
	if err != nil {
		return broken("read the mounts: %v", err)
	}
	if _, ok := mountAt(info, r.mnt); ok {
		return broken("umount succeeded, and something is still mounted at %s", r.mnt)
	}
	return nil
}

// forceUnmount removes every mount at or below dir, the deepest first. It
// needs no server that answers. passed says whether a command passed its
// limit, also if the mounts are gone in the end.
func forceUnmount(dir string) (passed bool, err error) {
	// More rounds than one run can have mounts, so that mounts which come back
	// do not keep the harness here.
	for range 8 {
		info, err := readMounts()
		if err != nil {
			return passed, fmt.Errorf("read the mounts: %w", err)
		}
		points := MountsBelow(info, dir)
		if len(points) == 0 {
			return passed, nil
		}
		point := points[0]
		var last sudo
		for _, flags := range [][]string{{"-f"}, {"-f", "-l"}} {
			args := append(append([]string{"umount"}, flags...), point)
			last, err = runSudo(dir, nil, args...)
			if err != nil {
				return passed, fmt.Errorf("run umount: %w", err)
			}
			passed = passed || last.passedLimit()
			if info, err = readMounts(); err != nil {
				return passed, fmt.Errorf("read the mounts: %w", err)
			}
			if _, still := mountAt(info, point); !still {
				break
			}
		}
		if _, still := mountAt(info, point); still && (last.passedLimit() || last.failed()) {
			return passed, fmt.Errorf("%s is still mounted after umount -f -l:\n%s", point, last.tail(20))
		}
	}
	info, err := readMounts()
	if err != nil {
		return passed, fmt.Errorf("read the mounts: %w", err)
	}
	if points := MountsBelow(info, dir); len(points) > 0 {
		return passed, fmt.Errorf("%s is still mounted", points[0])
	}
	return passed, nil
}

// NewWorker makes a worker whose root is the mount point.
func (r *Run) NewWorker() (*Worker, error) {
	if err := r.fits(true); err != nil {
		return nil, err
	}
	if _, err := r.mounted(); err != nil {
		return nil, err
	}
	out, err := r.newLog("worker")
	if err != nil {
		return nil, err
	}
	w, err := startWorker(r.mnt, r.dir, out, false)
	if err != nil {
		out.Close()
		return nil, broken("start a worker: %v", err)
	}
	w.run = r
	r.mu.Lock()
	r.workers = append(r.workers, w)
	r.mu.Unlock()
	return w, nil
}

// Note puts OpRestart, OpRemount or OpCrash into the history, before the suite
// does it.
func (r *Run) Note(op Op) error {
	if op.Kind != OpRestart && op.Kind != OpRemount && op.Kind != OpCrash {
		return broken("%q is no step of the suite", op.Kind)
	}
	if err := r.fits(false); err != nil {
		return err
	}
	_, err := r.record(op)
	return err
}

// record puts a call into the history before it is sent, and gives its number.
func (r *Run) record(op Op) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	step := Step{N: len(r.steps), Op: op, Sent: time.Since(r.began)}
	if err := r.writeStep(step); err != nil {
		return -1, err
	}
	r.steps = append(r.steps, step)
	return step.N, nil
}

// answered puts the result of a call into the history, without its bytes.
func (r *Run) answered(n int, res Result) error {
	done := time.Since(r.began)
	r.mu.Lock()
	defer r.mu.Unlock()
	res.Data = nil
	res.Entries = slices.Clone(res.Entries)
	r.steps[n].Result, r.steps[n].Done = &res, done
	return r.writeStep(r.steps[n])
}

// writeStep adds one line to the history, in one write, so that a run that is
// killed leaves at most the last line cut off.
func (r *Run) writeStep(step Step) error {
	line, err := json.Marshal(step)
	if err == nil {
		_, err = r.history.Write(append(line, '\n'))
	}
	if err != nil {
		return &Failure{Class: ClassHarness, Step: step.N, Text: fmt.Sprintf("write the history: %v", err)}
	}
	return nil
}

// Steps gives a copy of the history so far; also after Close. The results have
// no Data.
func (r *Run) Steps() []Step {
	r.mu.Lock()
	defer r.mu.Unlock()
	steps := slices.Clone(r.steps)
	for i := range steps {
		if steps[i].Result == nil {
			continue
		}
		res := *steps[i].Result
		res.Entries = slices.Clone(res.Entries)
		steps[i].Result = &res
	}
	return steps
}

// needsForce says whether a plain umount cannot work, since strata is gone or
// a step hung.
func (r *Run) needsForce() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.hung || r.strata == nil || r.strata.hasEnded()
}

// Close ends the worker, unmounts, stops strata and deletes the directory. If
// keep is set, only the bucket and the mount point go, and the directory stays
// locked until this process ends, so that no clean-up takes it before. Close
// does each of these also if an earlier one failed, and gives the first error.
func (r *Run) Close(keep bool) error {
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return nil
	}
	r.closed = true
	workers, mounting := r.workers, r.mounting
	r.mu.Unlock()
	defer r.letPortGo()

	var first error
	note := func(err error) {
		if first == nil && err != nil {
			first = err
		}
	}

	note(r.endedUnseen())
	force := r.needsForce()
	for _, w := range workers {
		note(w.close(force))
	}
	force = force || r.needsForce()

	// A mount command that outlived its step could still mount. Its own limit
	// ends it, since only root may.
	if mounting != nil {
		mounting.wait(max(0, sudoLimit-time.Since(mounting.started)), nil)
	}

	info, err := readMounts()
	if err != nil {
		r.keepPort() // a mount can still be there
		note(broken("read the mounts: %v", err))
	}
	if err == nil && len(MountsBelow(info, r.dir)) > 0 {
		if !force {
			if err := r.unmount(); err != nil {
				note(err)
				force = true
			}
		}
		if force {
			r.keepPort()
			passed, err := forceUnmount(r.dir)
			if passed {
				note(r.hang(-1, "umount by force passed its limit of 60 s"))
			}
			if err != nil {
				note(broken("unmount by force: %v", err))
			}
		}
	}

	if p := r.current(); p != nil {
		if force || p.hasEnded() {
			// Read before the kill, which counts as asking.
			note(r.endedUnseen())
			if !p.kill(goneLimit) {
				r.leave(p)
			}
			r.drop()
		} else {
			note(r.stop(p, "TERM"))
		}
	}

	if mounting != nil && !mounting.hasEnded() {
		r.keepPort() // it can still mount
		note(broken("nothing was deleted in %s: a mount command still runs", r.dir))
	} else if keep {
		if err := deleteIn(r.dir, r.lock, bucketName, mountName); err != nil {
			note(broken("%v", err))
		}
	} else if err := deleteRun(r.dir, r.lock); err != nil {
		note(broken("%v", err))
	}

	if r.history != nil {
		if err := r.history.Close(); err != nil {
			note(broken("close the history: %v", err))
		}
	}
	if !keep {
		// Otherwise a report after this still reads the logs of strata.
		r.mu.Lock()
		for _, p := range r.logs {
			p.out.Close()
		}
		r.mu.Unlock()
	}
	if keep {
		keepLock(r.lock)
	} else {
		r.lock.Close() // lets go of the flock
	}
	return first
}
