package blobfs

// Clean-room tests for ADR 0033, "A clean shutdown answers no call after its
// final commit"
// (docs/adr/0033-a-clean-shutdown-answers-no-call-after-its-final-commit.md),
// the internal/blobfs block of §10, K1 to K6, written from §3, §5 and §10
// without reading the implementation. M2 and M9, which §10 rewrites, are in
// mount_mode_test.go.
//
// Covered:
//   - K1: TestMountClosedAndCloseConstants.
//   - K2: TestCloseCommitsAndClosesTheMount.
//   - K3: TestNothingChangesAndNothingIsWrittenAfterClose.
//   - K4: TestReadOnlyMountCloses.
//   - K5: TestSecondCloseAnswersJukebox.
//   - K6: TestCommitterStopsWithoutACommit.
//
// K3 and K6 sample NfsDurability's CommitAfterFinal against the code at
// 37be4f6 (a commit after the final one): K3 by Sync, Commit and a stable
// Write after Close, and K6 by the committer's own final Sync.
//
// Helpers reused from other test files of this package: mm14Go, mm14Call,
// mm14Config, mm14Owner, mm14NewResult and mm14WriteResult
// (mount_mode_test.go), and ciStore and newCIStore
// (commit_interval_test.go), whose Put, PutIfMatch and Delete counts are the
// write calls counted here.
//
// Safety (§10): every wait is bounded at k33Bound, 5 s, or less; every
// context is cancelled in t.Cleanup or by t.Context; nothing here is parallel.
// Every Config has a CommitInterval of an hour, so no tick runs.

import (
	"bytes"
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"strata/internal/store"
	"strata/internal/vfs"
)

// k33Bound is the longest any one wait in this file lasts (ADR 0033 §10,
// Safety).
const k33Bound = 5 * time.Second

// k33Do runs fn in mm14Go and waits for it under k33Bound. A hang, a panic or
// a runtime.Goexit fails the test.
func k33Do[T any](t *testing.T, what string, fn func() T) T {
	t.Helper()
	c := mm14Go(fn)
	select {
	case <-c.done:
	case <-time.After(k33Bound):
		t.Fatalf("%s has not returned after %v, so it is hung; want it to return (ADR 0033 §10, Safety)",
			what, k33Bound)
	}
	if c.panicked {
		t.Fatalf("%s panicked with %v, want it to return", what, c.pval)
	}
	if !c.returned {
		t.Fatalf("%s ended without returning (runtime.Goexit), want it to return", what)
	}
	return c.val
}

// k33Dir is a bucket directory under the test's temporary directory.
func k33Dir(t *testing.T) string {
	t.Helper()
	return filepath.Join(t.TempDir(), "bucket")
}

// k33Local opens a new *store.Local over dir.
func k33Local(t *testing.T, dir string) *store.Local {
	t.Helper()
	local, err := store.NewLocal(dir)
	if err != nil {
		t.Fatalf("setup: store.NewLocal(%q): %v", dir, err)
	}
	return local
}

// k33Config is mm14Config with a CommitInterval of an hour (ADR 0033 §10,
// K2).
func k33Config(st store.Store, readOnly bool) Config {
	cfg := mm14Config(st, readOnly)
	cfg.CommitInterval = time.Hour
	return cfg
}

// k33New runs New and requires it to succeed.
func k33New(t *testing.T, what string, cfg Config) *FS {
	t.Helper()
	r := k33Do(t, what, func() mm14NewResult {
		fs, err := New(context.Background(), cfg)
		return mm14NewResult{fs, err}
	})
	if r.err != nil {
		t.Fatalf("%s = %v, want success", what, r.err)
	}
	if r.fs == nil {
		t.Fatalf("%s returned a nil *FS and a nil error, want a non-nil *FS", what)
	}
	return r.fs
}

// k33Create creates name in f's root directory as c, exclusively, and
// requires it to succeed.
func k33Create(t *testing.T, ctx context.Context, f *FS, c vfs.Caller, name string) vfs.Handle {
	t.Helper()
	type res struct {
		h   vfs.Handle
		err error
	}
	r := k33Do(t, "Create "+name, func() res {
		h, _, err := f.Create(ctx, c, f.Root(), name, vfs.SetAttr{}, true)
		return res{h, err}
	})
	if r.err != nil {
		t.Fatalf("setup: Create %q in the root directory as its owner = %v, want success", name, r.err)
	}
	return r.h
}

// k33Write writes data at offset 0 of h as c, with the given stability.
func k33Write(t *testing.T, ctx context.Context, f *FS, c vfs.Caller, h vfs.Handle, data []byte,
	how vfs.Stability, what string) mm14WriteResult {
	t.Helper()
	return k33Do(t, what, func() mm14WriteResult {
		n, got, err := f.Write(ctx, c, h, 0, data, how)
		return mm14WriteResult{n, got, err}
	})
}

// k33Close runs f.Close.
func k33Close(t *testing.T, ctx context.Context, f *FS, what string) error {
	t.Helper()
	return k33Do(t, what, func() error { return f.Close(ctx) })
}

// k33Mode returns f.mode.State().
func k33Mode(t *testing.T, f *FS, what string) mountMode {
	t.Helper()
	return k33Do(t, what, func() mountMode { return f.mode.State() })
}

// k33Writes is the number of Put, PutIfMatch and Delete calls cs has seen.
func k33Writes(cs *ciStore) int {
	c := cs.counts()
	return c["Put"] + c["PutIfMatch"] + c["Delete"]
}

// k33Reopen mounts the bucket in dir again, read-only, over a new
// *store.Local, as a later process would.
func k33Reopen(t *testing.T, dir, what string) *FS {
	t.Helper()
	return k33New(t, what, k33Config(k33Local(t, dir), true))
}

// k33Lookup looks name up in f's root directory as c.
func k33Lookup(t *testing.T, ctx context.Context, f *FS, c vfs.Caller, name string) (vfs.Handle, error) {
	t.Helper()
	type res struct {
		h   vfs.Handle
		err error
	}
	r := k33Do(t, "Lookup "+name, func() res {
		h, _, err := f.Lookup(ctx, c, f.Root(), name)
		return res{h, err}
	})
	return r.h, r.err
}

// TestMountClosedAndCloseConstants is ADR 0033 §10, K1 (§5): mountClosed is
// 4, mountClose is 2, and their Strings are "Closed" and "Close".
func TestMountClosedAndCloseConstants(t *testing.T) {
	if mountClosed != 4 {
		t.Errorf("mountClosed = %d, want 4 (ADR 0033 §5; §10, K1)", uint64(mountClosed))
	}
	if mountClose != 2 {
		t.Errorf("mountClose = %d, want 2 (ADR 0033 §5; §10, K1)", uint64(mountClose))
	}
	if got := mountClosed.String(); got != "Closed" {
		t.Errorf("mountClosed.String() = %q, want %q (ADR 0033 §5; §10, K1)", got, "Closed")
	}
	if got := mountClose.String(); got != "Close" {
		t.Errorf("mountClose.String() = %q, want %q (ADR 0033 §5; §10, K1)", got, "Close")
	}
}

// TestCloseCommitsAndClosesTheMount is ADR 0033 §10, K2 (§5, FS.Close): on a
// writable mount whose committer never ticks, Close makes the final commit,
// so a later mount of the bucket finds an UNSTABLE write that nothing else
// committed, and leaves the mode mountClosed.
func TestCloseCommitsAndClosesTheMount(t *testing.T) {
	ctx := t.Context()
	dir := k33Dir(t)
	cfg := k33Config(k33Local(t, dir), false)
	owner := mm14Owner(cfg)
	f := k33New(t, "New, writable, over an empty bucket", cfg)

	h := k33Create(t, ctx, f, owner, "a")
	data := []byte("ADR 0033 K2: the final commit holds these bytes")
	w := k33Write(t, ctx, f, owner, h, data, vfs.Unstable, "UNSTABLE Write to \"a\"")
	if w.err != nil || int(w.n) != len(data) {
		t.Fatalf("setup: UNSTABLE Write of %d bytes to %q = (%d, %v), want all of them written", len(data), "a",
			w.n, w.err)
	}

	if err := k33Close(t, ctx, f, "Close"); err != nil {
		t.Fatalf("Close = %v, want nil: it returns the final commit's error, nil when the commit succeeded "+
			"(ADR 0033 §5; §10, K2)", err)
	}
	if got := k33Mode(t, f, "f.mode.State() after Close"); got != mountClosed {
		t.Errorf("after Close, f.mode.State() = %v (%d), want %v (%d): Close fires mountClose (ADR 0033 §5; "+
			"§10, K2)", got, uint64(got), mountClosed, uint64(mountClosed))
	}

	f2 := k33Reopen(t, dir, "New, read-only, over the bucket Close committed to")
	h2, err := k33Lookup(t, ctx, f2, owner, "a")
	if err != nil {
		t.Fatalf("Lookup of %q on a new mount of the bucket = %v, want success: Close's final commit holds it "+
			"(ADR 0033 §5; §10, K2)", "a", err)
	}
	type readRes struct {
		data []byte
		err  error
	}
	r := k33Do(t, "Read of \"a\" on the new mount", func() readRes {
		got, _, err := f2.Read(ctx, owner, h2, 0, uint32(len(data)+64))
		return readRes{got, err}
	})
	if r.err != nil {
		t.Fatalf("Read of %q on a new mount of the bucket = %v, want success", "a", r.err)
	}
	if !bytes.Equal(r.data, data) {
		t.Errorf("a new mount of the bucket reads %q from %q, want %q: Close's final commit holds the UNSTABLE "+
			"write (ADR 0033 §5; §10, K2)", r.data, "a", data)
	}
}

// TestNothingChangesAndNothingIsWrittenAfterClose is ADR 0033 §10, K3 (§5,
// mutable() and "Sync refuses a Closed mount"; NfsDurability's
// CommitAfterFinal): after Close every changing method answers
// vfs.ErrJukebox, and so do Sync, Commit and a stable Write, and no Put,
// PutIfMatch or Delete reaches the store.
func TestNothingChangesAndNothingIsWrittenAfterClose(t *testing.T) {
	ctx := t.Context()
	dir := k33Dir(t)
	cs := newCIStore(k33Local(t, dir))
	cfg := k33Config(cs, false)
	owner := mm14Owner(cfg)
	f := k33New(t, "New, writable, over an empty bucket behind a counting store", cfg)

	h := k33Create(t, ctx, f, owner, "a")
	data := []byte("ADR 0033 K3")
	if w := k33Write(t, ctx, f, owner, h, data, vfs.Unstable, "UNSTABLE Write to \"a\""); w.err != nil {
		t.Fatalf("setup: UNSTABLE Write to %q = %v, want success", "a", w.err)
	}
	if err := k33Close(t, ctx, f, "Close"); err != nil {
		t.Fatalf("Close = %v, want nil (ADR 0033 §5; §10, K3)", err)
	}
	base := k33Writes(cs)

	root := f.Root()
	mode := uint32(0o600)
	steps := []struct {
		what string
		call func() error
	}{
		{"Create of \"c\"", func() error {
			_, _, err := f.Create(ctx, owner, root, "c", vfs.SetAttr{}, true)
			return err
		}},
		{"Mkdir of \"d\"", func() error {
			_, _, err := f.Mkdir(ctx, owner, root, "d", vfs.SetAttr{})
			return err
		}},
		{"Symlink \"l\" to \"a\"", func() error {
			_, _, err := f.Symlink(ctx, owner, root, "l", "a", vfs.SetAttr{})
			return err
		}},
		{"Remove of \"a\"", func() error {
			return f.Remove(ctx, owner, root, "a")
		}},
		{"Rename of \"a\" to \"e\"", func() error {
			return f.Rename(ctx, owner, root, "a", root, "e")
		}},
		{"SetAttr of \"a\"'s mode", func() error {
			_, err := f.SetAttr(ctx, owner, h, vfs.SetAttr{Mode: &mode})
			return err
		}},
		{"UNSTABLE Write to \"a\"", func() error {
			_, _, err := f.Write(ctx, owner, h, 0, data, vfs.Unstable)
			return err
		}},
		{"FILE_SYNC Write to \"a\"", func() error {
			_, _, err := f.Write(ctx, owner, h, 0, data, vfs.FileSync)
			return err
		}},
		{"Sync", func() error {
			return f.Sync(ctx)
		}},
		{"Commit of \"a\"", func() error {
			return f.Commit(ctx, h, 0, 0)
		}},
	}
	for _, s := range steps {
		err := k33Do(t, s.what+" after Close", s.call)
		if !errors.Is(err, vfs.ErrJukebox) {
			t.Errorf("%s after Close = %v, want an error errors.Is matches to vfs.ErrJukebox: mutable() answers "+
				"it for mountClosed, and Sync refuses a Closed mount with it (ADR 0033 §5; §10, K3)", s.what, err)
		}
	}
	if got := k33Writes(cs); got != base {
		t.Errorf("after Close the store saw %d more Put, PutIfMatch or Delete call(s), want none: no snapshot or "+
			"root pointer is written after the final commit (ADR 0033 §5; §10, K3; NfsDurability's "+
			"CommitAfterFinal)", got-base)
	}
}

// TestReadOnlyMountCloses is ADR 0033 §10, K4 (§5: ReadOnly has an edge to
// Closed): a read-only mount of a bucket that holds a filesystem closes,
// with Close returning nil, without any write call reaching the store, and
// then answers a Create with vfs.ErrJukebox.
func TestReadOnlyMountCloses(t *testing.T) {
	ctx := t.Context()
	dir := k33Dir(t)

	// Seed the bucket through a writable mount, committed by Sync.
	seedCfg := k33Config(k33Local(t, dir), false)
	seed := k33New(t, "setup: New, writable, over an empty bucket", seedCfg)
	k33Create(t, ctx, seed, mm14Owner(seedCfg), "a")
	if err := k33Do(t, "setup: Sync", func() error { return seed.Sync(ctx) }); err != nil {
		t.Fatalf("setup: Sync of the seeded filesystem = %v, want success", err)
	}

	cs := newCIStore(k33Local(t, dir))
	cfg := k33Config(cs, true)
	owner := mm14Owner(cfg)
	f := k33New(t, "New, read-only, over a bucket that holds a filesystem, behind a counting store", cfg)

	if err := k33Close(t, ctx, f, "Close of the read-only mount"); err != nil {
		t.Errorf("Close of a read-only mount = %v, want nil: there is nothing to commit (ADR 0033 §5; §10, K4)",
			err)
	}
	if got := k33Mode(t, f, "f.mode.State() after Close"); got != mountClosed {
		t.Errorf("after Close of a read-only mount, f.mode.State() = %v (%d), want %v (%d): ReadOnly has an edge "+
			"to Closed on Close (ADR 0033 §5; §10, K4)", got, uint64(got), mountClosed, uint64(mountClosed))
	}
	if n := k33Writes(cs); n != 0 {
		t.Errorf("the read-only mount's store saw %d Put, PutIfMatch or Delete call(s), want none (ADR 0033 §10, "+
			"K4)", n)
	}
	err := k33Do(t, "Create after Close of the read-only mount", func() error {
		_, _, err := f.Create(ctx, owner, f.Root(), "b", vfs.SetAttr{}, true)
		return err
	})
	if !errors.Is(err, vfs.ErrJukebox) {
		t.Errorf("Create of %q after Close of a read-only mount = %v, want an error errors.Is matches to "+
			"vfs.ErrJukebox: mutable() answers it for mountClosed (ADR 0033 §5; §10, K4)", "b", err)
	}
}

// TestSecondCloseAnswersJukebox is ADR 0033 §10, K5 (§5, FS.Close's first
// bullet): a Close of a Closed mount returns an error errors.Is matches to
// vfs.ErrJukebox, having written nothing.
func TestSecondCloseAnswersJukebox(t *testing.T) {
	ctx := t.Context()
	cs := newCIStore(k33Local(t, k33Dir(t)))
	cfg := k33Config(cs, false)
	f := k33New(t, "New, writable, over an empty bucket behind a counting store", cfg)
	k33Create(t, ctx, f, mm14Owner(cfg), "x")

	if err := k33Close(t, ctx, f, "the first Close"); err != nil {
		t.Fatalf("the first Close = %v, want nil (ADR 0033 §5; §10, K5)", err)
	}
	base := k33Writes(cs)
	if err := k33Close(t, ctx, f, "a second Close"); !errors.Is(err, vfs.ErrJukebox) {
		t.Errorf("a second Close = %v, want an error errors.Is matches to vfs.ErrJukebox (ADR 0033 §5; §10, K5)",
			err)
	}
	if got := k33Writes(cs); got != base {
		t.Errorf("a second Close made %d Put, PutIfMatch or Delete call(s), want none (ADR 0033 §5; §10, K5)",
			got-base)
	}
}

// TestCommitterStopsWithoutACommit is ADR 0033 §10, K6 (§5, "The committer";
// NfsDurability's CommitAfterFinal): when Run's context is cancelled, the
// committer returns without a Sync of its own, so nothing is written; the
// change it left is committed by a later Close.
func TestCommitterStopsWithoutACommit(t *testing.T) {
	ctx := t.Context()
	dir := k33Dir(t)
	cs := newCIStore(k33Local(t, dir))
	cfg := k33Config(cs, false)
	owner := mm14Owner(cfg)
	f := k33New(t, "New, writable, over an empty bucket behind a counting store", cfg)
	k33Create(t, ctx, f, owner, "x")

	before := k33Writes(cs)
	runCtx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	run := mm14Go(func() struct{} {
		f.Run(runCtx)
		return struct{}{}
	})
	time.Sleep(50 * time.Millisecond) // let the committer start
	cancel()
	select {
	case <-run.done:
	case <-time.After(2 * time.Second):
		t.Fatalf("Run has not returned 2 s after its context was cancelled, want it to return (ADR 0033 §5; §10, " +
			"K6)")
	}
	if run.panicked {
		t.Fatalf("Run panicked with %v, want it to return", run.pval)
	}
	if got := k33Writes(cs); got != before {
		t.Errorf("Run, cancelled with a change uncommitted, made %d Put, PutIfMatch or Delete call(s), want none: "+
			"the committer returns on cancel without a Sync of its own (ADR 0033 §5; §10, K6; NfsDurability's "+
			"CommitAfterFinal)", got-before)
	}

	if err := k33Close(t, ctx, f, "Close after Run returned"); err != nil {
		t.Fatalf("Close after Run returned = %v, want nil (ADR 0033 §5; §10, K6)", err)
	}
	f2 := k33Reopen(t, dir, "New, read-only, over the bucket Close committed to")
	if _, err := k33Lookup(t, ctx, f2, owner, "x"); err != nil {
		t.Errorf("Lookup of %q on a new mount of the bucket = %v, want success: Close made the final commit "+
			"(ADR 0033 §5; §10, K6)", "x", err)
	}
}
