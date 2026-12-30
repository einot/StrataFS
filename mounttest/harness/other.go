//go:build !linux

package harness

import (
	"io"
	"time"
)

// Clean removes what dead runs left in dir. It works only on Linux.
func Clean(dir string) error { return broken(onlyLinux) }

// Run is one run of strata in a directory of its own. It works only on Linux.
type Run struct{}

// NewRun gives an error, since the suite mounts only on Linux.
func NewRun(dir string, c Config) (*Run, error) { return nil, broken(onlyLinux) }

// Dir gives "".
func (r *Run) Dir() string { return "" }

// MountPoint gives "".
func (r *Run) MountPoint() string { return "" }

// Pid gives 0.
func (r *Run) Pid() int { return 0 }

// Start gives an error.
func (r *Run) Start() error { return broken(onlyLinux) }

// Stop gives an error.
func (r *Run) Stop() error { return broken(onlyLinux) }

// End gives an error.
func (r *Run) End(signal string) error { return broken(onlyLinux) }

// LoseClient gives an error.
func (r *Run) LoseClient() error { return broken(onlyLinux) }

// Mount gives an error.
func (r *Run) Mount() error { return broken(onlyLinux) }

// Unmount gives an error.
func (r *Run) Unmount() error { return broken(onlyLinux) }

// NewWorker gives an error.
func (r *Run) NewWorker() (*Worker, error) { return nil, broken(onlyLinux) }

// Probe gives no facts.
func (r *Run) Probe() Facts { return Facts{} }

// Note gives an error.
func (r *Run) Note(op Op) error { return broken(onlyLinux) }

// Steps gives nothing.
func (r *Run) Steps() []Step { return nil }

// Close gives an error.
func (r *Run) Close(keep bool) error { return broken(onlyLinux) }

// Left gives nothing.
func (r *Run) Left() []string { return nil }

// WriteReport gives an error.
func (r *Run) WriteReport(w io.Writer, rep Report) error { return broken(onlyLinux) }

// Worker makes calls in a process of its own. It works only on Linux.
type Worker struct {
	Limit time.Duration // for one call; 180 s unless it is changed before the call
}

// NewLocalWorker gives an error, since the worker works only on Linux.
func NewLocalWorker(dir string) (*Worker, error) { return nil, broken(onlyLinux) }

// Do gives an error.
func (w *Worker) Do(op Op) (Result, error) { return Result{}, broken(onlyLinux) }

// Send gives an error.
func (w *Worker) Send(op Op) error { return broken(onlyLinux) }

// Wait gives an error.
func (w *Worker) Wait() (Result, error) { return Result{}, broken(onlyLinux) }

// HasAnswer gives false.
func (w *Worker) HasAnswer() bool { return false }

// Close gives an error.
func (w *Worker) Close() error { return broken(onlyLinux) }

// WorkerMain returns at once: no process is a worker here.
func WorkerMain() {}
