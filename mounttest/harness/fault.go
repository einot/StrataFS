package harness

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// The limits of a build with a fault (ADR 0075 §12).
const (
	applyLimit = 60 * time.Second
	buildLimit = 180 * time.Second
)

// BuildFault copies the source tree at source, without .git and without other
// checkouts below it, into a new directory below dir, applies the patch there,
// and builds ./cmd/strata from it. It gives the absolute path of the binary.
// All paths are absolute. A patch that does not fit, a tree that does not build
// and a passed limit are errors of ClassHarness.
//
// It deletes nothing, also after an error: dir belongs to the caller.
//
// Spec: ADR 0075 §9.
func BuildFault(source, patch, dir string) (binary string, err error) {
	for _, path := range []string{source, patch, dir} {
		if !filepath.IsAbs(path) {
			return "", broken("build with a fault: the path %q is not absolute", path)
		}
	}
	from, err := followDir(source)
	if err != nil {
		return "", broken("build with a fault: the source: %v", err)
	}
	below, err := followDir(dir)
	if err != nil {
		return "", broken("build with a fault: the directory for the copy: %v", err)
	}
	// Such a copy would change the checkout, and would copy itself.
	if below == from || strings.HasPrefix(below, strings.TrimSuffix(from, "/")+"/") {
		return "", broken("build with a fault: the directory for the copy, %s, is in the source %s", below, from)
	}
	parent, err := os.MkdirTemp(below, "fault-")
	if err != nil {
		return "", broken("build with a fault: %v", err)
	}
	// GIT_CEILING_DIRECTORIES is a list. A path that it splits would protect
	// nothing.
	if strings.ContainsRune(parent, os.PathListSeparator) {
		return "", broken("build with a fault: the path %q has the character that separates paths in a list", parent)
	}
	tree := filepath.Join(parent, "source")
	if err := copyTree(from, tree); err != nil {
		return "", broken("build with a fault: copy the source: %v", err)
	}

	// Inside a repository, git apply passes over files outside the current
	// directory without an error, and the build would have no fault.
	env := environment("GOTOOLCHAIN=local", "GOPROXY=off", "GIT_CEILING_DIRECTORIES="+parent)
	if err := runLimited(tree, filepath.Join(parent, "apply.log"), env, applyLimit, "git", "apply", patch); err != nil {
		return "", err
	}
	binary = filepath.Join(parent, "strata")
	if err := runLimited(tree, filepath.Join(parent, "build.log"), env, buildLimit, "go", "build", "-buildvcs=false", "-o", binary, "./cmd/strata"); err != nil {
		return "", err
	}
	return binary, nil
}

// copyTree copies the directories and the regular files of from to a new
// directory, but nothing with the name .git, which is a directory, or the file
// that a worktree has, and no directory below from that has such an entry,
// since that is a checkout of its own.
func copyTree(from, to string) error {
	return filepath.WalkDir(from, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		below, err := filepath.Rel(from, path)
		if err != nil {
			return err
		}
		target := filepath.Join(to, below)
		switch {
		case entry.Name() == ".git" && entry.IsDir():
			return fs.SkipDir
		case entry.Name() == ".git":
			return nil
		case entry.IsDir():
			if path != from {
				_, err := os.Lstat(filepath.Join(path, ".git"))
				if err == nil {
					return fs.SkipDir
				}
				if !errors.Is(err, fs.ErrNotExist) {
					return err
				}
			}
			return os.Mkdir(target, 0o700)
		case entry.Type().IsRegular():
			return copyFile(path, target)
		}
		return nil
	})
}

func copyFile(from, to string) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// runLimited runs a command in dir and waits for it, for at most limit. What it
// prints goes to a new file, so that no pipe of a child keeps the harness
// waiting.
func runLimited(dir, log string, env []string, limit time.Duration, name string, args ...string) error {
	what := name + " " + args[0]
	out, err := os.Create(log)
	if err != nil {
		return broken("%s: %v", what, err)
	}
	defer out.Close()

	cmd := exec.Command(name, args...)
	cmd.Dir, cmd.Env = dir, env
	cmd.Stdout, cmd.Stderr = out, out
	if err := cmd.Start(); err != nil {
		return broken("%s: %v", what, err)
	}
	ended := make(chan error, 1) // so that the goroutine ends also if nobody waits
	go func() { ended <- cmd.Wait() }()

	timer := time.NewTimer(limit)
	defer timer.Stop()
	select {
	case err := <-ended:
		if err != nil {
			return broken("%s failed with %v; the last lines of its output:\n%s", what, err, tail(out, 20))
		}
		return nil
	case <-timer.C:
	}
	_ = cmd.Process.Kill()
	gone := time.NewTimer(goneLimit)
	defer gone.Stop()
	select {
	case <-ended:
	case <-gone.C:
	}
	return broken("%s did not end within %v; the last lines of its output:\n%s", what, limit, tail(out, 20))
}
