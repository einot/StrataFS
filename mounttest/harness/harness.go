// Package harness runs strata as a program, mounts it, and makes calls on the
// mount from a process of their own, so that a call that hangs blocks neither
// the suite nor its clean-up. It knows nothing about which results are legal:
// the model in the tests judges them.
//
// What matters before each step is what the kernel says and not what the
// harness remembers. So a step first asks mountinfo, the process of strata and
// the lock of the run whether it fits, and gives an error if it does not.
//
// Spec: ADR 0075 §2, §3, §4, §7, §8, §9, §11.
package harness

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// The variables that FromEnv reads.
const (
	EnvMachine = "MOUNTTEST_MACHINE"
	EnvBinary  = "MOUNTTEST_STRATA"
	EnvKind    = "MOUNTTEST_KIND"
	EnvDir     = "MOUNTTEST_DIR"
	EnvSeed    = "MOUNTTEST_SEED"
	EnvReplay  = "MOUNTTEST_REPLAY"
)

// Settings are what the operator said in the environment.
type Settings struct {
	Binary, Kind string
	Dir          string // resolved: absolute, clean, without symbolic links
	Replay       string // "" or an absolute path
	Seed         uint64
	HasSeed      bool
}

// FromEnv reads the six variables. told is false, with no error, only if
// EnvMachine is not set. Then the others are not looked at. Every other thing
// that is missing or refused is an error. EnvSeed is a decimal number.
//
// EnvDir, EnvSeed and EnvReplay count as not set if they are empty.
func FromEnv() (s Settings, told bool, err error) {
	machine, set := os.LookupEnv(EnvMachine)
	if !set {
		return Settings{}, false, nil
	}
	s, err = readSettings(machine)
	if err != nil {
		return Settings{}, true, err
	}
	return s, true, nil
}

func readSettings(machine string) (Settings, error) {
	if machine != "throwaway" {
		return Settings{}, fmt.Errorf("%s is %q: the suite runs only if it is \"throwaway\", since the machine may be lost", EnvMachine, machine)
	}
	if runtime.GOOS != "linux" {
		return Settings{}, errors.New(onlyLinux)
	}
	if os.Getuid() == 0 || os.Geteuid() == 0 {
		return Settings{}, errors.New("the suite does not run as user id 0")
	}

	s := Settings{
		Binary: os.Getenv(EnvBinary),
		Kind:   os.Getenv(EnvKind),
		Replay: os.Getenv(EnvReplay),
	}
	if s.Binary == "" {
		return Settings{}, fmt.Errorf("%s is missing: give the absolute path of the binary under test", EnvBinary)
	}
	if !filepath.IsAbs(s.Binary) {
		return Settings{}, fmt.Errorf("%s is %q, which is not an absolute path", EnvBinary, s.Binary)
	}
	if s.Kind == "" {
		return Settings{}, fmt.Errorf("%s is missing: say what the binary promises", EnvKind)
	}
	if s.Replay != "" && !filepath.IsAbs(s.Replay) {
		return Settings{}, fmt.Errorf("%s is %q, which is not an absolute path", EnvReplay, s.Replay)
	}
	if text := os.Getenv(EnvSeed); text != "" {
		seed, err := strconv.ParseUint(text, 10, 64)
		if err != nil {
			return Settings{}, fmt.Errorf("%s is %q, which is not a decimal number of 64 bits", EnvSeed, text)
		}
		s.Seed, s.HasSeed = seed, true
	}

	dir := os.Getenv(EnvDir)
	if dir == "" {
		dir = os.TempDir()
	}
	resolved, err := resolveDir(dir)
	if err != nil {
		return Settings{}, fmt.Errorf("%s: %w", EnvDir, err)
	}
	s.Dir = resolved
	return s, nil
}

// plainPath has only characters that mountinfo shows without an escape.
var plainPath = regexp.MustCompile(`^[A-Za-z0-9/._-]+$`)

// resolveDir gives the one spelling of dir that mountinfo uses too. With any
// other, a mount below it would not be found, and files under a mount could be
// deleted.
func resolveDir(dir string) (string, error) {
	resolved, err := followDir(dir)
	if err != nil {
		return "", err
	}
	if !plainPath.MatchString(resolved) {
		return "", fmt.Errorf("the directory %q has characters other than letters, digits, \"/\", \".\", \"_\" and \"-\"", resolved)
	}
	return resolved, nil
}

// followDir makes dir absolute and clean and follows its symbolic links.
func followDir(dir string) (string, error) {
	if dir == "" {
		return "", errors.New("no directory is given")
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	resolved, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", fmt.Errorf("%s is not a directory", resolved)
	}
	return resolved, nil
}

// Config says how one kind of mount is made. In each argument of Create,
// "{bucket}" stands for the bucket of the run.
type Config struct {
	Binary string
	Create [][]string // arguments of strata, for each command that runs once before the first Start
	Flags  []string   // further arguments of strata, after --bucket and --listen
}

// OpKind names a call, or a step that the suite does itself.
type OpKind string

// The calls that a worker makes, and the three steps of the suite.
const (
	OpCreate     OpKind = "create"
	OpOpen       OpKind = "open"
	OpOpenTrunc  OpKind = "opentrunc"
	OpOpenCreate OpKind = "opencreate" // open with O_CREAT alone
	OpClose      OpKind = "close"
	OpWrite      OpKind = "write"
	OpRead       OpKind = "read"
	OpAppend     OpKind = "append"
	OpFsync      OpKind = "fsync"
	OpFtruncate  OpKind = "ftruncate"
	OpTruncate   OpKind = "truncate"
	OpMkdir      OpKind = "mkdir"
	OpRmdir      OpKind = "rmdir"
	OpUnlink     OpKind = "unlink"
	OpRename     OpKind = "rename"
	OpSymlink    OpKind = "symlink"
	OpReadlink   OpKind = "readlink"
	OpChmod      OpKind = "chmod"
	OpLstat      OpKind = "lstat"
	OpList       OpKind = "list"
	OpReadAll    OpKind = "readall"
	OpRestart    OpKind = "restart" // a step of the suite; no worker accepts it
	OpRemount    OpKind = "remount" // the same
	OpCrash      OpKind = "crash"   // the same
)

// Slots is the number of files that a worker can hold open: slots 0 to 7.
const Slots = 8

// Op is one call, with what it needs.
type Op struct {
	Kind OpKind `json:"kind"`
	Path string `json:"path,omitempty"` // below the root of the worker, without a first "/"; "" is the root
	To   string `json:"to,omitempty"`   // the new path of a rename, or the target of a symlink
	Slot int    `json:"slot,omitempty"`
	Off  int64  `json:"off,omitempty"`
	Len  int64  `json:"len,omitempty"` // bytes, or the new size of a truncate
	Fill uint64 `json:"fill,omitempty"`
	Mode uint32 `json:"mode,omitempty"`

	// Only of OpCrash. The suite does what they say, and the harness only keeps
	// them in the history.
	Signal string `json:"signal,omitempty"` // "KILL", "HUP", "QUIT", "ABRT", "TERM" or "INT"
	Lost   bool   `json:"lost,omitempty"`   // the client is lost too
	During bool   `json:"during,omitempty"` // the next call of the history is in flight
	Delay  int64  `json:"delay,omitempty"`  // with During: microseconds from sending that call to the signal
}

// Entry is one name in a directory.
type Entry struct {
	Name string `json:"name"`
	Type string `json:"type"` // "file", "dir", "symlink" or "other"
}

// Result is what a call gave.
type Result struct {
	Errno   string        `json:"errno,omitempty"` // "" is success, else a name such as "ENOENT"
	N       int64         `json:"n,omitempty"`     // bytes written or read
	Data    []byte        `json:"-"`               // of OpRead and OpReadAll
	Type    string        `json:"type,omitempty"`  // as in Entry
	Size    int64         `json:"size,omitempty"`
	Mode    uint32        `json:"mode,omitempty"`    // the lower 12 bits
	Entries []Entry       `json:"entries,omitempty"` // sorted by name
	Target  string        `json:"target,omitempty"`
	Took    time.Duration `json:"took"` // by the clock of the worker
}

// Class says what kind of failure it is.
type Class string

// The four classes of a failure. The last one says nothing about strata.
const (
	ClassWrong   Class = "wrong"
	ClassHang    Class = "hang"
	ClassEnded   Class = "ended"
	ClassHarness Class = "harness"
)

// Facts say how strata was when a call hung.
type Facts struct {
	Lives   bool // its process exists
	Accepts bool // its port accepts a connection
	Answers bool // it answered the NULL call of NFS within 5 s
}

// words says the facts as a part of a sentence.
func (f Facts) words() string {
	say := func(is bool, yes, no string) string {
		if is {
			return yes
		}
		return no
	}
	return strings.Join([]string{
		say(f.Lives, "the process of strata exists", "the process of strata is gone"),
		say(f.Accepts, "its port accepts a connection", "its port accepts no connection"),
		say(f.Answers, "it answers the NULL call of NFS", "it does not answer the NULL call of NFS"),
	}, ", ")
}

// Failure is the one kind of error that the harness gives.
type Failure struct {
	Class Class
	Step  int    // the N of the step, or -1
	Rule  string // of a wrong result: "M1" to "M8", or "C1" to "C3"; else ""
	Text  string
	Facts *Facts // only with ClassHang and only with a strata; else nil
}

func (f *Failure) Error() string {
	var b strings.Builder
	b.WriteString(string(f.Class))
	if f.Step >= 0 {
		fmt.Fprintf(&b, ", step %d", f.Step)
	}
	if f.Rule != "" {
		fmt.Fprintf(&b, ", rule %s", f.Rule)
	}
	b.WriteString(": ")
	b.WriteString(f.Text)
	return b.String()
}

// onlyLinux is what everything that needs Linux says elsewhere.
const onlyLinux = "the suite mounts only on Linux"

// broken makes a failure of the harness itself. It returns an error and not a
// *Failure, so that no nil pointer can become an error that is not nil.
func broken(format string, args ...any) error {
	return &Failure{Class: ClassHarness, Step: -1, Text: fmt.Sprintf(format, args...)}
}

// Step is one line of a history. Sent and Done are by the clock of the
// harness, since the run began.
type Step struct {
	N      int           `json:"i"` // 0, 1, 2, …
	Op     Op            `json:"op"`
	Result *Result       `json:"result,omitempty"` // nil: no answer, or a step of the suite
	Sent   time.Duration `json:"sent"`
	Done   time.Duration `json:"done,omitempty"`
}

// Repeat says what came of running the history again.
type Repeat string

const (
	RepeatNotTried Repeat = "" // the report comes before it, or this failure is not repeated
	RepeatCameBack Repeat = "came back"
	RepeatGone     Repeat = "did not come back"
	RepeatNoTime   Repeat = "no time"              // the time was over before the last repeat
	RepeatOther    Repeat = "ended in another way" // a repeat ended in another class before the failure came back
)

// Report is what the suite knows about a failure.
type Report struct {
	Seed       uint64
	Kind       string
	Failure    *Failure // of the history in Steps
	First      *Failure // the failure of the run that failed first, if Failure is of a later run; else nil
	Other      *Failure // of a repeat or a shorter history that ended in another class; the wrong result, if Failure came while the run was ended; else nil
	OtherDir   string   // the directory of that run, which is kept; "" if there is none
	Steps      []Step
	IsShortest bool // Steps is the result of shrinking
	Repeat     Repeat
}
