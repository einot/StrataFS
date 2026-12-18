package conformance

import (
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"strata/internal/vfs"
)

// Group K: a mount that takes no changes.
var readOnlyTests = []conformanceTest{
	{"RefusesEveryChange", testReadOnlyRefusesEveryChange},
	{"CommitSucceeds", testReadOnlyCommitSucceeds},
	{"WritesNothingToItsBucket", testReadOnlyWritesNothing},
}

// newReadOnlyEnv makes a filesystem that holds one object of each kind, closes
// it and opens it read-only.
func newReadOnlyEnv(t *testing.T, b backend) *env {
	t.Helper()
	e := newEnv(t, b)
	root := e.root()
	e.createWith(callerOwner, root, "file", 0o644, []byte("data"))
	dir := e.mkdir(callerOwner, root, "dir", 0o755)
	e.create(callerOwner, dir, "child", 0o644)
	e.mkdir(callerOwner, root, "empty", 0o755)
	e.symlink(callerOwner, root, "link", "target")
	e.close()
	e.openReadOnly()
	return e
}

// readOnlyChanges are calls that a writable mount would accept from the owner.
func readOnlyChanges(e *env) []namedCall {
	e.t.Helper()
	root := e.root()
	file, _ := e.lookup(root, "file")
	write := func(how vfs.Stability) func() error {
		return func() error {
			_, _, err := e.fs.Write(e.ctx, callerOwner, file, 0, []byte("x"), how)
			return err
		}
	}
	return []namedCall{
		{"SetAttr of a mode", func() error {
			_, err := e.fs.SetAttr(e.ctx, callerOwner, file, vfs.SetAttr{Mode: ptr(uint32(0o600))})
			return err
		}},
		{"SetAttr of a size", func() error {
			_, err := e.fs.SetAttr(e.ctx, callerOwner, file, vfs.SetAttr{Size: ptr(uint64(0))})
			return err
		}},
		{"Create", func() error {
			_, _, err := e.fs.Create(e.ctx, callerOwner, root, "new", vfs.SetAttr{}, false)
			return err
		}},
		{"CreateExclusive", func() error {
			_, _, err := e.fs.CreateExclusive(e.ctx, callerOwner, root, "new", [8]byte{1})
			return err
		}},
		{"Mkdir", func() error {
			_, _, err := e.fs.Mkdir(e.ctx, callerOwner, root, "new", vfs.SetAttr{})
			return err
		}},
		{"Symlink", func() error {
			_, _, err := e.fs.Symlink(e.ctx, callerOwner, root, "new", "target", vfs.SetAttr{})
			return err
		}},
		{"Remove", func() error { return e.fs.Remove(e.ctx, callerOwner, root, "file") }},
		{"Rmdir", func() error { return e.fs.Rmdir(e.ctx, callerOwner, root, "empty") }},
		{"Rename", func() error { return e.fs.Rename(e.ctx, callerOwner, root, "file", root, "new") }},
		{"Unstable Write", write(vfs.Unstable)},
		{"FileSync Write", write(vfs.FileSync)},
	}
}

// testReadOnlyRefusesEveryChange: on a read-only FS every call that would change
// the filesystem, "given arguments a writable mount would accept", answers
// ErrROFS.
//
// Source: ADR 0011 section 4; the CreateExclusive doc comment for that call.
func testReadOnlyRefusesEveryChange(t *testing.T, b backend) {
	e := newReadOnlyEnv(t, b)
	root := e.root()
	before := e.dirState(root)
	for _, nc := range readOnlyChanges(e) {
		wantStatus(t, "read-only "+nc.name, nc.call(), vfs.ErrROFS)
		e.wantDir("after a read-only "+nc.name, root, before)
	}
	file, _ := e.lookup(root, "file")
	e.wantContents("after the refused calls", file, []byte("data"))
}

// testReadOnlyCommitSucceeds: "Sync and Commit return nil: nothing is ever
// buffered or changed, so there is nothing to commit." What Commit answers for
// the handle of an object that is not a regular file is open (issue #173).
//
// Source: ADR 0011 section 4.
func testReadOnlyCommitSucceeds(t *testing.T, b backend) {
	e := newReadOnlyEnv(t, b)
	file, _ := e.lookup(e.root(), "file")
	if err := e.fs.Commit(e.ctx, file, 0, 0); err != nil {
		t.Errorf("Commit on a read-only mount: %v, want nil", err)
	}
}

// testReadOnlyWritesNothing: nothing that a read-only FS is asked to do writes to
// its bucket, opening and closing it included.
//
// Source: ADR 0011 sections 3 and 4.
func testReadOnlyWritesNothing(t *testing.T, b backend) {
	e := newReadOnlyEnv(t, b)
	e.close()
	before := readTree(t, e.dir)

	e.openReadOnly()
	for _, nc := range readOnlyChanges(e) {
		wantStatus(t, "read-only "+nc.name, nc.call(), vfs.ErrROFS)
	}
	e.dirState(e.root())
	file, _ := e.lookup(e.root(), "file")
	e.wantContents("on a read-only mount", file, []byte("data"))
	e.commit()
	wantTree(t, "while the read-only mount is open", readTree(t, e.dir), before)
	e.close()
	wantTree(t, "after the read-only mount is closed", readTree(t, e.dir), before)
}

// readTree returns the contents of every file under dir, by its path in dir. A
// directory's path ends in a separator and has no contents.
func readTree(t *testing.T, dir string) map[string]string {
	t.Helper()
	tree := make(map[string]string)
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		if d.IsDir() {
			tree[rel+string(filepath.Separator)] = ""
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		tree[rel] = string(data)
		return nil
	})
	if err != nil {
		t.Fatalf("setup: reading the bucket directory: %v", err)
	}
	return tree
}

// wantTree requires two readings of the bucket directory to be the same.
func wantTree(t *testing.T, when string, got, want map[string]string) {
	t.Helper()
	for path, data := range want {
		now, ok := got[path]
		if !ok {
			t.Errorf("%s: %s is gone from the bucket directory", when, path)
		} else if now != data {
			t.Errorf("%s: %s has other bytes", when, path)
		}
	}
	for path := range got {
		if _, ok := want[path]; !ok {
			t.Errorf("%s: %s is new in the bucket directory", when, path)
		}
	}
}
