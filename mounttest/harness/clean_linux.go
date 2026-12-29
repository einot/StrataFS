//go:build linux

package harness

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// runName is the form of the name of a run's directory, with its id.
var runName = regexp.MustCompile(`^` + runPrefix + `([0-9a-f]{16})$`)

// unmarkedAge is how old a directory without an id in its mark must be before
// it counts as left by a dead run. A younger one can belong to a run that is
// just being made.
const unmarkedAge = time.Minute

// Clean removes what dead runs left in dir. It resolves dir first.
//
// It goes on after a run that it cannot remove, and gives the first error.
func Clean(dir string) error {
	base, err := resolveDir(dir)
	if err != nil {
		return broken("the directory for runs: %v", err)
	}
	entries, err := os.ReadDir(base)
	if err != nil {
		return broken("look for dead runs: %v", err)
	}
	var first error
	for _, entry := range entries {
		name := runName.FindStringSubmatch(entry.Name())
		if name == nil {
			continue
		}
		path := filepath.Join(base, entry.Name())
		if err := cleanRun(path, name[1]); err != nil && first == nil {
			first = broken("clean up the dead run %s: %v", path, err)
		}
	}
	return first
}

// cleanRun removes the directory of a run if that is dead, which its free lock
// shows. It leaves everything that it does not know for certain.
func cleanRun(dir, id string) error {
	before, err := os.Lstat(dir)
	if err != nil {
		return ignoreMissing(err)
	}
	if !before.IsDir() || !isMine(before) {
		return nil
	}

	// Without O_NOFOLLOW the mark could lead to a file elsewhere, and without
	// O_NONBLOCK a pipe with its name would block.
	mark, err := os.OpenFile(filepath.Join(dir, markName), os.O_RDWR|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if errors.Is(err, fs.ErrNotExist) {
		if time.Since(before.ModTime()) < unmarkedAge {
			return nil
		}
		if err := nothingMounted(dir); err != nil {
			return err
		}
		// It removes only an empty directory.
		if err := os.Remove(dir); err != nil && !errors.Is(err, syscall.ENOTEMPTY) {
			return ignoreMissing(err)
		}
		return nil
	}
	if err != nil {
		return nil // no mark that a run of this user made
	}
	defer mark.Close() // lets go of the lock, at the very end

	info, err := mark.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || !isMine(info) {
		return nil
	}
	if err := syscall.Flock(int(mark.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil // the run lives
		}
		return fmt.Errorf("lock its mark: %w", err)
	}

	// Another clean-up can have removed the directory before the lock was
	// taken. Then this is the lock of a file without a name.
	after, err := os.Lstat(dir)
	if err != nil {
		return ignoreMissing(err)
	}
	if !os.SameFile(before, after) || isMarkedBy(dir, mark) != nil {
		return nil
	}
	text, err := io.ReadAll(io.LimitReader(mark, int64(len(id))+1))
	if err != nil {
		return fmt.Errorf("read its mark: %w", err)
	}
	if len(text) == 0 {
		// The run died before it wrote its id, and so before it made anything.
		entries, err := os.ReadDir(dir)
		if err != nil {
			return err
		}
		if len(entries) != 1 || time.Since(after.ModTime()) < unmarkedAge {
			return nil
		}
		return deleteRun(dir, mark)
	}
	if string(text) != id {
		return nil
	}

	if _, err := forceUnmount(dir); err != nil {
		return err
	}
	left := endProcesses(dir)
	if err := deleteRun(dir, mark); err != nil {
		return err
	}
	if len(left) > 0 {
		return fmt.Errorf("it is deleted, but %s was still there %v after SIGKILL", strings.Join(left, " and "), goneLimit)
	}
	return nil
}

func ignoreMissing(err error) error {
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

// isMine says whether a file belongs to the user of this process.
func isMine(info os.FileInfo) bool {
	st, ok := info.Sys().(*syscall.Stat_t)
	return ok && st.Uid == uint32(os.Getuid())
}

// endProcesses kills the strata and the worker of the run in dir, and names
// those that are still there after goneLimit.
func endProcesses(dir string) []string {
	for _, pid := range processesOf(dir) {
		// The handle stays with this one process, also if it ends and its number
		// is given to another. So look once more after it was taken.
		p, err := os.FindProcess(pid)
		if err != nil {
			continue
		}
		if belongsTo(pid, dir) {
			_ = p.Signal(syscall.SIGKILL)
		}
		_ = p.Release()
	}
	deadline := time.Now().Add(goneLimit)
	for {
		pids := processesOf(dir)
		if len(pids) == 0 {
			return nil
		}
		if time.Now().After(deadline) {
			var left []string
			for _, pid := range pids {
				left = append(left, fmt.Sprintf("process %d", pid))
			}
			return left
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func processesOf(dir string) []int {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil
	}
	var pids []int
	for _, entry := range entries {
		if pid, err := strconv.Atoi(entry.Name()); err == nil && belongsTo(pid, dir) {
			pids = append(pids, pid)
		}
	}
	return pids
}

// belongsTo says whether a process of this user is the strata or the worker of
// the run in dir. It knows them by two arguments, one after the other. Every
// other process is left alone, also if it has dir in an argument, such as an
// editor with a report.
func belongsTo(pid int, dir string) bool {
	if pid <= 1 || pid == os.Getpid() {
		return false
	}
	proc := filepath.Join("/proc", strconv.Itoa(pid))
	info, err := os.Lstat(proc)
	if err != nil || !isMine(info) {
		return false
	}
	text, err := os.ReadFile(filepath.Join(proc, "cmdline"))
	if err != nil {
		return false
	}
	args := strings.Split(string(text), "\x00")
	for i := 1; i+1 < len(args); i++ {
		if args[i] == "--bucket" && args[i+1] == filepath.Join(dir, bucketName) {
			return true
		}
		if args[i] == workerMarker && args[i+1] == dir {
			return true
		}
	}
	return false
}

// nothingMounted gives an error if something is mounted at or below dir. What
// is deleted under a mount is deleted in the mounted filesystem.
func nothingMounted(dir string) error {
	info, err := readMounts()
	if err != nil {
		return fmt.Errorf("nothing more was deleted in %s: read the mounts: %w", dir, err)
	}
	if points := MountsBelow(info, dir); len(points) > 0 {
		return fmt.Errorf("nothing more was deleted in %s: something is mounted at %s", dir, points[0])
	}
	return nil
}

// deleteIn deletes some entries of the directory of a run, whose locked mark
// is mark. It asks for mounts directly before each.
func deleteIn(dir string, mark *os.File, names ...string) error {
	if err := isMarkedBy(dir, mark); err != nil {
		return fmt.Errorf("nothing was deleted in %s: %w", dir, err)
	}
	for _, name := range names {
		if err := nothingMounted(dir); err != nil {
			return err
		}
		if err := os.RemoveAll(filepath.Join(dir, name)); err != nil {
			return err
		}
	}
	return nil
}

// deleteRun deletes the directory of a run, whose locked mark is mark. The
// mark goes last, so that a clean-up that is killed leaves something that the
// next one may take.
func deleteRun(dir string, mark *os.File) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	var names []string
	for _, entry := range entries {
		if entry.Name() != markName {
			names = append(names, entry.Name())
		}
	}
	if err := deleteIn(dir, mark, names...); err != nil {
		return err
	}
	if err := nothingMounted(dir); err != nil {
		return err
	}
	if err := os.Remove(filepath.Join(dir, markName)); err != nil {
		return err
	}
	return os.Remove(dir)
}
