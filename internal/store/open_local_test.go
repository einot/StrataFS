package store

// Clean-room tests for store.OpenLocal, written from
// docs/adr/0036-bucket-names-a-whole-bucket-and-read-only-creates-nothing.md:
// §3 (OpenLocal's table) and §7 (the test surface). Every path is under the
// test's temporary directory, and no case relies on a permission failure,
// which root does not get (ADR 0036 §7).

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// olEntryNames lists dir's entries, each as its name and type, in the order
// os.ReadDir returns them, which is sorted by name.
func olEntryNames(t *testing.T, dir string) string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("os.ReadDir(%q): %v", dir, err)
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name()+" "+e.Type().String())
	}
	return strings.Join(names, "\n")
}

// olCheckRefusedNotExist checks what ADR 0036 §3 and §7 pin for a root that
// does not exist as a directory: a nil *Local, and an error for which
// errors.Is(err, fs.ErrNotExist) holds and whose text contains root.
func olCheckRefusedNotExist(t *testing.T, root string, l *Local, err error, why string) {
	t.Helper()
	if l != nil {
		t.Errorf("OpenLocal(%q) = %v, want a nil *Local: %s (ADR 0036 §3)", root, l, why)
	}
	if err == nil {
		t.Errorf("OpenLocal(%q) error = nil, want a non-nil error: %s (ADR 0036 §3)", root, why)
		return
	}
	if !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("OpenLocal(%q) error %q, want errors.Is(err, fs.ErrNotExist): %s (ADR 0036 §3, §7)", root, err.Error(), why)
	}
	if msg := err.Error(); !strings.Contains(msg, root) {
		t.Errorf("OpenLocal(%q) error %q, want it to contain root as given: %s (ADR 0036 §3, §7)", root, msg, why)
	}
}

// TestOpenLocalExistingDirectory pins ADR 0036 §3's row for an existing
// directory: a *Local whose Name is "local:" + root, and nil, with nothing
// created or changed. §7: a file written into the directory beforehand, as
// root/<key> for a key with no /, is returned by Get of that key; and Put of
// a key containing / followed by Get of it returns the bytes put, since the
// *Local is a full Local whose Put creates the directories a key needs.
func TestOpenLocalExistingDirectory(t *testing.T) {
	ctx := context.Background()
	root := filepath.Join(t.TempDir(), "existing")
	if err := os.Mkdir(root, 0o755); err != nil {
		t.Fatalf("os.Mkdir(%q): %v", root, err)
	}
	data := []byte("written before OpenLocal")
	if err := os.WriteFile(filepath.Join(root, "obj"), data, 0o644); err != nil {
		t.Fatalf("os.WriteFile: %v", err)
	}
	before := olEntryNames(t, root)

	l, err := OpenLocal(root)
	if err != nil {
		t.Fatalf("OpenLocal(%q) error %q, want nil for an existing directory (ADR 0036 §3)", root, err.Error())
	}
	if l == nil {
		t.Fatalf("OpenLocal(%q) = nil, want a non-nil *Local for an existing directory (ADR 0036 §3)", root)
	}
	if got, want := l.Name(), "local:"+root; got != want {
		t.Errorf("OpenLocal(%q).Name() = %q, want %q (ADR 0036 §3, §7)", root, got, want)
	}
	if after := olEntryNames(t, root); after != before {
		t.Errorf("after OpenLocal(%q), the directory holds %q, want %q as before (ADR 0036 §3)", root, after, before)
	}

	got, err := l.Get(ctx, "obj")
	if err != nil {
		t.Errorf("OpenLocal(%q).Get(%q) error %q, want the file written beforehand (ADR 0036 §7)", root, "obj", err.Error())
	} else if !bytes.Equal(got, data) {
		t.Errorf("OpenLocal(%q).Get(%q) = %q, want %q (ADR 0036 §7)", root, "obj", got, data)
	}

	x := []byte("put through OpenLocal's Local")
	if err := l.Put(ctx, "a/b", x); err != nil {
		t.Fatalf("OpenLocal(%q).Put(%q) error %q, want nil: its Put creates the directories a key needs (ADR 0036 §3, §7)", root, "a/b", err.Error())
	}
	got, err = l.Get(ctx, "a/b")
	if err != nil {
		t.Errorf("OpenLocal(%q).Get(%q) after Put error %q, want the bytes put (ADR 0036 §7)", root, "a/b", err.Error())
	} else if !bytes.Equal(got, x) {
		t.Errorf("OpenLocal(%q).Get(%q) after Put = %q, want %q (ADR 0036 §7)", root, "a/b", got, x)
	}
}

// TestOpenLocalMissingCreatesNothing pins ADR 0036 §3's row for a path that
// does not exist and for a path whose parent does not exist: nil, and an
// error for which errors.Is(err, fs.ErrNotExist) holds, with nothing created.
// §7: the error's text contains root, and afterwards there is nothing at root
// or its parent that was not there before.
func TestOpenLocalMissingCreatesNothing(t *testing.T) {
	cases := []struct {
		rel     string // root, below a fresh temporary directory
		missing string // a missing parent below that directory, or ""
		why     string
	}{
		{"missing", "", "a path that does not exist is refused, not created (row a path that does not exist)"},
		{filepath.Join("a", "b"), "a", "a path whose parent does not exist is refused, and neither is created (row a path whose parent does not exist)"},
	}
	for _, tc := range cases {
		base := t.TempDir()
		root := filepath.Join(base, tc.rel)
		before := olEntryNames(t, base)

		l, err := OpenLocal(root)
		olCheckRefusedNotExist(t, root, l, err, tc.why)

		if _, lerr := os.Lstat(root); !errors.Is(lerr, fs.ErrNotExist) {
			t.Errorf("after OpenLocal(%q), os.Lstat of root = %v, want it not to exist: %s (ADR 0036 §3, §7)", root, lerr, tc.why)
		}
		if tc.missing != "" {
			parent := filepath.Join(base, tc.missing)
			if _, lerr := os.Lstat(parent); !errors.Is(lerr, fs.ErrNotExist) {
				t.Errorf("after OpenLocal(%q), os.Lstat of the missing parent %q = %v, want it not to exist: %s (ADR 0036 §3, §7)", root, parent, lerr, tc.why)
			}
		}
		if after := olEntryNames(t, base); after != before {
			t.Errorf("after OpenLocal(%q), %q holds %q, want %q as before: %s (ADR 0036 §3, §7)", root, base, after, before, tc.why)
		}
	}
}

// TestOpenLocalDanglingSymlink pins ADR 0036 §3's row for a dangling symbolic
// link: nil, and an error for which errors.Is(err, fs.ErrNotExist) holds;
// "nothing created; a dangling link still dangles". §7: afterwards the link
// is still a link by os.Lstat, to a target that still does not exist.
func TestOpenLocalDanglingSymlink(t *testing.T) {
	base := t.TempDir()
	target := filepath.Join(base, "nowhere")
	root := filepath.Join(base, "dangling")
	if err := os.Symlink(target, root); err != nil {
		t.Skipf("os.Symlink(%q, %q) failed, so this platform cannot make the dangling link the case needs: %v (ADR 0036 §7)", target, root, err)
	}
	before := olEntryNames(t, base)

	l, err := OpenLocal(root)
	olCheckRefusedNotExist(t, root, l, err, "a dangling symbolic link is refused, and its target is not created (row a dangling symbolic link)")

	info, lerr := os.Lstat(root)
	if lerr != nil {
		t.Errorf("after OpenLocal(%q), os.Lstat of the link: %v; want the link still there (ADR 0036 §3, §7)", root, lerr)
	} else if info.Mode()&fs.ModeSymlink == 0 {
		t.Errorf("after OpenLocal(%q), os.Lstat of the link reports mode %v, want a symbolic link (ADR 0036 §3, §7)", root, info.Mode())
	}
	if _, terr := os.Lstat(target); !errors.Is(terr, fs.ErrNotExist) {
		t.Errorf("after OpenLocal(%q), os.Lstat of the link's target %q = %v, want it still not to exist (ADR 0036 §3, §7)", root, target, terr)
	}
	if after := olEntryNames(t, base); after != before {
		t.Errorf("after OpenLocal(%q), %q holds %q, want %q as before (ADR 0036 §3, §7)", root, base, after, before)
	}
}

// TestOpenLocalRegularFileIsRefused pins ADR 0036 §3's row for an existing
// file that is not a directory: nil, and an error for which errors.Is(err,
// fs.ErrNotExist) does not hold, with nothing changed. §7: the error's text
// contains root, and the file is unchanged.
func TestOpenLocalRegularFileIsRefused(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "file")
	data := []byte("a regular file, not a directory")
	if err := os.WriteFile(root, data, 0o644); err != nil {
		t.Fatalf("os.WriteFile(%q): %v", root, err)
	}
	before := olEntryNames(t, base)

	l, err := OpenLocal(root)
	if l != nil {
		t.Errorf("OpenLocal(%q) = %v, want a nil *Local for a regular file (ADR 0036 §3)", root, l)
	}
	if err == nil {
		t.Errorf("OpenLocal(%q) error = nil, want a non-nil error for a regular file (ADR 0036 §3)", root)
	} else {
		if errors.Is(err, fs.ErrNotExist) {
			t.Errorf("OpenLocal(%q) error %q, want errors.Is(err, fs.ErrNotExist) not to hold for an existing file (ADR 0036 §3, §7)", root, err.Error())
		}
		if msg := err.Error(); !strings.Contains(msg, root) {
			t.Errorf("OpenLocal(%q) error %q, want it to contain root as given (ADR 0036 §3, §7)", root, msg)
		}
	}

	info, lerr := os.Lstat(root)
	if lerr != nil {
		t.Fatalf("after OpenLocal(%q), os.Lstat: %v; want the file still there (ADR 0036 §3, §7)", root, lerr)
	}
	if !info.Mode().IsRegular() {
		t.Errorf("after OpenLocal(%q), the path's mode is %v, want a regular file (ADR 0036 §3, §7)", root, info.Mode())
	}
	got, rerr := os.ReadFile(root)
	if rerr != nil {
		t.Fatalf("after OpenLocal(%q), os.ReadFile: %v (ADR 0036 §3, §7)", root, rerr)
	}
	if !bytes.Equal(got, data) {
		t.Errorf("after OpenLocal(%q), the file holds %q, want %q unchanged (ADR 0036 §3, §7)", root, got, data)
	}
	if after := olEntryNames(t, base); after != before {
		t.Errorf("after OpenLocal(%q), %q holds %q, want %q as before (ADR 0036 §3, §7)", root, base, after, before)
	}
}

// TestOpenLocalEmptyString pins ADR 0036 §3's row for the empty string: nil,
// and a non-nil error (ADR 0036 §3, §7).
func TestOpenLocalEmptyString(t *testing.T) {
	l, err := OpenLocal("")
	if l != nil {
		t.Errorf("OpenLocal(%q) = %v, want a nil *Local (ADR 0036 §3, §7)", "", l)
	}
	if err == nil {
		t.Errorf("OpenLocal(%q) error = nil, want a non-nil error (ADR 0036 §3, §7)", "")
	}
}

// TestOpenLocalSymlinkToDirectory pins ADR 0036 §3's row for a symbolic link
// to an existing directory, which is the same as for the directory itself:
// OpenLocal follows symbolic links (Assumption 9). §7: a non-nil *Local, a nil
// error, and Name() equal to "local:" and the link's path as given.
func TestOpenLocalSymlinkToDirectory(t *testing.T) {
	base := t.TempDir()
	target := filepath.Join(base, "target")
	if err := os.Mkdir(target, 0o755); err != nil {
		t.Fatalf("os.Mkdir(%q): %v", target, err)
	}
	link := filepath.Join(base, "link")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("os.Symlink(%q, %q) failed, so this platform cannot make the link the case needs: %v (ADR 0036 §7)", target, link, err)
	}
	before := olEntryNames(t, base)

	l, err := OpenLocal(link)
	if err != nil {
		t.Fatalf("OpenLocal(%q) error %q, want nil for a symbolic link to an existing directory (ADR 0036 §3, §7)", link, err.Error())
	}
	if l == nil {
		t.Fatalf("OpenLocal(%q) = nil, want a non-nil *Local for a symbolic link to an existing directory (ADR 0036 §3, §7)", link)
	}
	if got, want := l.Name(), "local:"+link; got != want {
		t.Errorf("OpenLocal(%q).Name() = %q, want %q, the link's path as given (ADR 0036 §3, §7)", link, got, want)
	}
	if after := olEntryNames(t, base); after != before {
		t.Errorf("after OpenLocal(%q), %q holds %q, want %q as before (ADR 0036 §3)", link, base, after, before)
	}
}
