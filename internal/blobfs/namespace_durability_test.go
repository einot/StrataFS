package blobfs

// These tests pin ADR 0042, sections 1 to 3, as its section 7 lists them (N1
// to N4), and the durability contract on vfs.FS's Commit. The ADR is
// docs/adr/0042-a-namespace-change-is-answered-before-it-is-committed.md.
//
// A namespace change is answered from memory and reaches the bucket only with
// the next commit. The tests pass while that gap is accepted: N1 and N3 change
// when the redesign commits before it replies (ADR 0042 sections 4 and 7).
//
// A crash is modelled by a second, read-only mount of the same bucket, opened
// while the first has been neither synced nor closed since its last change. No
// test calls Run, so no commit happens that a test did not ask for.

import (
	"bytes"
	"context"
	"errors"
	"testing"

	"strata/internal/store"
	"strata/internal/vfs"
)

const (
	nd83OldMode uint32 = 0o640
	nd83NewMode uint32 = 0o600

	nd83LinkTarget = "some/where/else"
)

// nd83Mount opens a fresh read-only mount of the bucket: what a mount after a
// crash of every other mount would find.
func nd83Mount(t *testing.T, st *store.Local) *FS {
	t.Helper()
	fs, err := New(context.Background(), Config{Store: st, ChunkSize: 4096, ReadOnly: true, Log: quietLog()})
	if err != nil {
		t.Fatalf("fresh read-only mount: %v", err)
	}
	return fs
}

func nd83Sync(t *testing.T, fs *FS) {
	t.Helper()
	if err := fs.Sync(context.Background()); err != nil {
		t.Fatalf("sync: %v", err)
	}
}

// nd83Present looks name up in the root directory and fails if it is missing.
// when says which ADR item is being checked, and at which point.
func nd83Present(t *testing.T, fs *FS, when, name string) (vfs.Handle, vfs.Attr) {
	t.Helper()
	h, attr, err := fs.Lookup(context.Background(), testCaller, fs.Root(), name)
	if err != nil {
		t.Fatalf("%s: lookup %q = %v, want it present", when, name, err)
	}
	return h, attr
}

func nd83Absent(t *testing.T, fs *FS, when, name string) {
	t.Helper()
	_, _, err := fs.Lookup(context.Background(), testCaller, fs.Root(), name)
	if !errors.Is(err, vfs.ErrNoEnt) {
		t.Errorf("%s: lookup %q = %v, want ErrNoEnt", when, name, err)
	}
}

func nd83IsType(t *testing.T, fs *FS, when, name string, want vfs.FileType) vfs.Handle {
	t.Helper()
	h, attr := nd83Present(t, fs, when, name)
	if attr.Type != want {
		t.Errorf("%s: %q has type %d, want %d", when, name, attr.Type, want)
	}
	return h
}

func nd83HasContents(t *testing.T, fs *FS, when, name string, want []byte) {
	t.Helper()
	h, attr := nd83Present(t, fs, when, name)
	if attr.Size != uint64(len(want)) {
		t.Errorf("%s: %q has size %d, want %d", when, name, attr.Size, len(want))
	}
	if got := readAll(t, fs, h, len(want)); !bytes.Equal(got, want) {
		t.Errorf("%s: %q reads back %d bytes that differ from the %d wanted", when, name, len(got), len(want))
	}
}

func nd83HasMode(t *testing.T, fs *FS, when, name string, want uint32) {
	t.Helper()
	h, _ := nd83Present(t, fs, when, name)
	attr, err := fs.GetAttr(context.Background(), h)
	if err != nil {
		t.Fatalf("%s: getattr %q: %v", when, name, err)
	}
	if attr.Mode != want {
		t.Errorf("%s: %q has mode %#o, want %#o", when, name, attr.Mode, want)
	}
}

// nd83Change is one metadata change to the tree nd83Seed makes. undone checks
// that a mount shows the seeded state, and done that it shows the change.
type nd83Change struct {
	name   string
	apply  func(ctx context.Context, fs *FS) error
	undone func(t *testing.T, fs *FS, when string)
	done   func(t *testing.T, fs *FS, when string)
}

// nd83Changes returns the seven changes ADR 0042 section 7 names. Each uses
// names of its own, so they can be applied together or alone.
func nd83Changes() []nd83Change {
	return []nd83Change{
		{
			name: "Create",
			apply: func(ctx context.Context, fs *FS) error {
				_, _, err := fs.Create(ctx, testCaller, fs.Root(), "new-file", vfs.SetAttr{}, true)
				return err
			},
			undone: func(t *testing.T, fs *FS, when string) {
				t.Helper()
				nd83Absent(t, fs, when, "new-file")
			},
			done: func(t *testing.T, fs *FS, when string) {
				t.Helper()
				nd83IsType(t, fs, when, "new-file", vfs.TypeReg)
			},
		},
		{
			name: "Mkdir",
			apply: func(ctx context.Context, fs *FS) error {
				_, _, err := fs.Mkdir(ctx, testCaller, fs.Root(), "new-dir", vfs.SetAttr{})
				return err
			},
			undone: func(t *testing.T, fs *FS, when string) {
				t.Helper()
				nd83Absent(t, fs, when, "new-dir")
			},
			done: func(t *testing.T, fs *FS, when string) {
				t.Helper()
				nd83IsType(t, fs, when, "new-dir", vfs.TypeDir)
			},
		},
		{
			name: "Symlink",
			apply: func(ctx context.Context, fs *FS) error {
				_, _, err := fs.Symlink(ctx, testCaller, fs.Root(), "new-link", nd83LinkTarget, vfs.SetAttr{})
				return err
			},
			undone: func(t *testing.T, fs *FS, when string) {
				t.Helper()
				nd83Absent(t, fs, when, "new-link")
			},
			done: func(t *testing.T, fs *FS, when string) {
				t.Helper()
				h := nd83IsType(t, fs, when, "new-link", vfs.TypeLnk)
				got, err := fs.ReadLink(context.Background(), h)
				if err != nil || got != nd83LinkTarget {
					t.Errorf("%s: readlink = %q, %v, want %q", when, got, err, nd83LinkTarget)
				}
			},
		},
		{
			name: "Remove",
			apply: func(ctx context.Context, fs *FS) error {
				return fs.Remove(ctx, testCaller, fs.Root(), "doomed-file")
			},
			undone: func(t *testing.T, fs *FS, when string) {
				t.Helper()
				nd83HasContents(t, fs, when, "doomed-file", []byte("doomed contents"))
			},
			done: func(t *testing.T, fs *FS, when string) {
				t.Helper()
				nd83Absent(t, fs, when, "doomed-file")
			},
		},
		{
			name: "Rmdir",
			apply: func(ctx context.Context, fs *FS) error {
				return fs.Rmdir(ctx, testCaller, fs.Root(), "doomed-dir")
			},
			undone: func(t *testing.T, fs *FS, when string) {
				t.Helper()
				nd83IsType(t, fs, when, "doomed-dir", vfs.TypeDir)
			},
			done: func(t *testing.T, fs *FS, when string) {
				t.Helper()
				nd83Absent(t, fs, when, "doomed-dir")
			},
		},
		{
			name: "Rename",
			apply: func(ctx context.Context, fs *FS) error {
				return fs.Rename(ctx, testCaller, fs.Root(), "old-name", fs.Root(), "new-name")
			},
			undone: func(t *testing.T, fs *FS, when string) {
				t.Helper()
				nd83HasContents(t, fs, when, "old-name", []byte("moving contents"))
				nd83Absent(t, fs, when, "new-name")
			},
			done: func(t *testing.T, fs *FS, when string) {
				t.Helper()
				nd83HasContents(t, fs, when, "new-name", []byte("moving contents"))
				nd83Absent(t, fs, when, "old-name")
			},
		},
		{
			name: "SetAttr",
			apply: func(ctx context.Context, fs *FS) error {
				h, _, err := fs.Lookup(ctx, testCaller, fs.Root(), "mode-file")
				if err != nil {
					return err
				}
				mode := nd83NewMode
				_, err = fs.SetAttr(ctx, testCaller, h, vfs.SetAttr{Mode: &mode})
				return err
			},
			undone: func(t *testing.T, fs *FS, when string) {
				t.Helper()
				nd83HasMode(t, fs, when, "mode-file", nd83OldMode)
			},
			done: func(t *testing.T, fs *FS, when string) {
				t.Helper()
				nd83HasMode(t, fs, when, "mode-file", nd83NewMode)
			},
		},
	}
}

// nd83Seed builds a filesystem holding what nd83Changes acts on, and an empty
// file that none of them touches, and commits it. It returns the untouched
// file's handle.
func nd83Seed(t *testing.T) (*FS, *store.Local, vfs.Handle) {
	t.Helper()
	ctx := context.Background()
	fs, st, _ := newTestFS(t)
	root := fs.Root()

	mustWrite(t, fs, mustCreate(t, fs, root, "doomed-file"), 0, []byte("doomed contents"))
	mustWrite(t, fs, mustCreate(t, fs, root, "old-name"), 0, []byte("moving contents"))
	if _, _, err := fs.Mkdir(ctx, testCaller, root, "doomed-dir", vfs.SetAttr{}); err != nil {
		t.Fatalf("seed: mkdir doomed-dir: %v", err)
	}
	mode := nd83OldMode
	if _, _, err := fs.Create(ctx, testCaller, root, "mode-file", vfs.SetAttr{Mode: &mode}, true); err != nil {
		t.Fatalf("seed: create mode-file: %v", err)
	}
	unrelated := mustCreate(t, fs, root, "unrelated")

	nd83Sync(t, fs)
	return fs, st, unrelated
}

// TestNamespaceChangeAnsweredBeforeCommit is ADR 0042's N1 (sections 1 and 7):
// a change that was answered with success, with no commit since, is absent
// from a mount after a crash, which shows the last commit's state.
func TestNamespaceChangeAnsweredBeforeCommit(t *testing.T) {
	for _, change := range nd83Changes() {
		t.Run(change.name, func(t *testing.T) {
			fs, st, _ := nd83Seed(t)

			if err := change.apply(context.Background(), fs); err != nil {
				t.Fatalf("ADR 0042 N1: %s = %v, want nil", change.name, err)
			}
			change.done(t, fs, "ADR 0042 N1, live mount after the change")

			fresh := nd83Mount(t, st)
			for _, c := range nd83Changes() {
				c.undone(t, fresh, "ADR 0042 N1, fresh mount with no commit since "+change.name)
			}
		})
	}
}

// TestCommitMakesEarlierNamespaceChangesDurable is ADR 0042's N2 (sections 2,
// 3 and 7): a Commit, or a stable Write of one byte, on one unrelated file
// makes every change answered before it durable.
func TestCommitMakesEarlierNamespaceChangesDurable(t *testing.T) {
	stableWrite := func(how vfs.Stability) func(context.Context, *FS, vfs.Handle) error {
		return func(ctx context.Context, fs *FS, h vfs.Handle) error {
			n, _, err := fs.Write(ctx, testCaller, h, 0, []byte("x"), how)
			if err == nil && n != 1 {
				return errors.New("short write of one byte")
			}
			return err
		}
	}
	cases := []struct {
		name     string
		commit   func(ctx context.Context, fs *FS, h vfs.Handle) error
		contents []byte // the unrelated file's, afterwards
	}{
		{
			name: "Commit",
			commit: func(ctx context.Context, fs *FS, h vfs.Handle) error {
				return fs.Commit(ctx, h, 0, 0)
			},
		},
		{
			name:     "FileSyncWrite",
			commit:   stableWrite(vfs.FileSync),
			contents: []byte("x"),
		},
		{
			name:     "DataSyncWrite",
			commit:   stableWrite(vfs.DataSync),
			contents: []byte("x"),
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			fs, st, unrelated := nd83Seed(t)

			for _, c := range nd83Changes() {
				if err := c.apply(ctx, fs); err != nil {
					t.Fatalf("ADR 0042 N2: %s = %v, want nil", c.name, err)
				}
			}
			if err := tc.commit(ctx, fs, unrelated); err != nil {
				t.Fatalf("ADR 0042 N2: %s of an unrelated file = %v, want nil", tc.name, err)
			}

			fresh := nd83Mount(t, st)
			when := "ADR 0042 N2, fresh mount after " + tc.name + " of an unrelated file"
			for _, c := range nd83Changes() {
				c.done(t, fresh, when)
			}
			nd83HasContents(t, fresh, when, "unrelated", tc.contents)
		})
	}
}

// TestRenameOverAfterCommitIsWholeOldOrWholeNew is ADR 0042's N3 (sections 3
// and 7): write a temporary file, commit it, rename it over the old one. A
// crash before the next commit undoes the rename and nothing else, and leaves
// both files whole.
func TestRenameOverAfterCommitIsWholeOldOrWholeNew(t *testing.T) {
	ctx := context.Background()
	fs, st, _ := newTestFS(t)
	root := fs.Root()

	oldContents := []byte("the old contents")
	newContents := bytes.Repeat([]byte("new contents "), 1000) // 13000 bytes over 4096-byte chunks

	mustWrite(t, fs, mustCreate(t, fs, root, "target"), 0, oldContents)
	nd83Sync(t, fs)

	tmp := mustCreate(t, fs, root, "target.tmp")
	mustWrite(t, fs, tmp, 0, newContents)
	if err := fs.Commit(ctx, tmp, 0, 0); err != nil {
		t.Fatalf("ADR 0042 N3: commit of the temporary file = %v, want nil", err)
	}
	if err := fs.Rename(ctx, testCaller, root, "target.tmp", root, "target"); err != nil {
		t.Fatalf("ADR 0042 N3: rename over the target = %v, want nil", err)
	}

	when := "ADR 0042 N3, fresh mount with no commit since the rename"
	fresh := nd83Mount(t, st)
	nd83HasContents(t, fresh, when, "target", oldContents)
	nd83HasContents(t, fresh, when, "target.tmp", newContents)

	nd83Sync(t, fs)

	when = "ADR 0042 N3, fresh mount after a sync"
	fresh = nd83Mount(t, st)
	nd83HasContents(t, fresh, when, "target", newContents)
	nd83Absent(t, fresh, when, "target.tmp")
}

// TestCrashKeepsChangesUpToTheLastCommit is ADR 0042's N4 (sections 3 and 7):
// changes survive in the order they were made, all of them up to the last
// commit and none after it.
func TestCrashKeepsChangesUpToTheLastCommit(t *testing.T) {
	fs, st, _ := newTestFS(t)
	root := fs.Root()

	mustCreate(t, fs, root, "a")
	mustCreate(t, fs, root, "b")
	nd83Sync(t, fs)
	mustCreate(t, fs, root, "c")
	mustCreate(t, fs, root, "d")

	fresh := nd83Mount(t, st)
	when := "ADR 0042 N4, fresh mount"
	nd83Present(t, fresh, when, "a")
	nd83Present(t, fresh, when, "b")
	nd83Absent(t, fresh, when, "c")
	nd83Absent(t, fresh, when, "d")
}
