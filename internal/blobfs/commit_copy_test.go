package blobfs

// Clean-room tests for #204, "seal holds FS.mu while the namespace is
// encoded", written without reading the implementation, from ADR 0060
// (docs/adr/0060-a-commit-copies-the-namespace-under-the-lock-and-encodes-the-copy-outside-it.md)
// sections 2, 3, 4, 6 and 9, with ADR 0023 and ADR 0012 Rule D as background,
// and internal/vfs/vfs.go.
//
// ADR 0060 section 1's rule: a commit's seal copies the namespace in its hold
// of FS.mu, and the commit encodes, hashes and names the copy after that hold,
// and the commit gate, are released. So no call waits for an encode, a change
// made during the encode is not in that commit but stays dirty for the next
// (section 4), and the bytes written are exactly the encoder's (section 3).
//
// Covered: ADR 0060 section 9's tests:
//   - C1, TestAReadWaitsForNoEncode;
//   - C2, TestAChangeMadeDuringTheEncodeStaysDirty;
//   - C3, TestTheSealsCopySharesNothing (run it under -race);
//   - C4, TestASizeChangeWaitsForNoEncode;
//   - C5, TestAFailedEncodeWritesNothing;
//   - C6, TestTheStoredBytesAreTheEncodedBytes;
//   - C7, TestTheFinalCommitEncodesOutsideTheLock.
//
// The seam is FS.encodeSnap (ADR 0060 section 6). Each test sets it once,
// right after New returns and before anything that can commit, to the hook of
// a cc204Hook; C5 sets it to nil again once every call it started has
// returned. The hook, when armed, holds the next encode: it signals that it
// was entered, waits until the test or a cleanup releases it, and only then
// returns encodeSnapshot of its argument. C3's arm instead encodes the
// argument again and again until the release, so that the encode runs at the
// same time as the test's changes, with nothing to order the two.
//
// The harness is ADR 0023 section 11's, from unlocked_commit_test.go: the
// uc43Store over a *store.Local under t.TempDir(), whose records give the
// store calls each Sync made, and the uc43Env helpers, whose cleanups release
// every hold, cancel the test's context and drain every call. The hook's own
// release is a cleanup too, registered after those, so it runs first.
//
// The fail-safe: every call that must return while an encode is held, and
// every wait for a held commit, is waited for at most cc204Bound, 5 s, and
// then fails the test with t.Fatal. Before the fix those calls block on FS.mu
// until the release, so they fail rather than hang. No assertion judges the
// fix by timing other than that bound.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"strata/internal/vfs"
)

// cc204Bound is the fail-safe: how long a test waits for a call that must
// return while an encode is held, or for a held commit to reach its encode.
const cc204Bound = 5 * time.Second

// cc204ErrEncode is the error C5's hook returns in place of an encode.
var cc204ErrEncode = errors.New("cc204: injected encode failure")

// cc204SnapshotKey is a snapshot key's form: snapshotPrefix, the epoch as 20
// digits, "-", 12 hex digits of nonce, "-", the 64 hex digits of the SHA-256
// of the stored bytes, ".json.gz" (ADR 0038 section 1; ADR 0060 section 2).
var cc204SnapshotKey = regexp.MustCompile(`^` + regexp.QuoteMeta(snapshotPrefix) +
	`[0-9]{20}-[0-9a-f]{12}-([0-9a-f]{64})\.json\.gz$`)

// cc204Call is the hook's record of one call: its argument, the argument's
// JSON at entry, whether the call was held, and what it returned.
type cc204Call struct {
	snap       *snapshot
	atEntry    []byte
	marshalErr error
	held       bool
	out        []byte
	err        error
}

// cc204Hook is the value behind FS.encodeSnap.
type cc204Hook struct {
	ctx context.Context

	entered     chan struct{}
	release     chan struct{}
	enterOnce   sync.Once
	releaseOnce sync.Once

	// mu guards every field below. It is never held while the hook encodes or
	// waits.
	mu     sync.Mutex
	armed  bool  // hold the next call
	during bool  // the held call encodes until the release (C3)
	fail   error // when set, return it instead of encoding
	calls  []cc204Call
}

func cc204NewHook(ctx context.Context) *cc204Hook {
	return &cc204Hook{ctx: ctx, entered: make(chan struct{}), release: make(chan struct{})}
}

// arm holds the next call to the hook; during makes it encode until the
// release instead of after it.
func (h *cc204Hook) arm(during bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.armed, h.during = true, during
}

// setFail makes every later call return err without encoding.
func (h *cc204Hook) setFail(err error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.fail = err
}

// Release lets the held call go on. It may be called more than once.
func (h *cc204Hook) Release() {
	h.releaseOnce.Do(func() { close(h.release) })
}

// released reports whether Release has been called.
func (h *cc204Hook) released() bool {
	select {
	case <-h.release:
		return true
	default:
		return false
	}
}

// ended reports whether the held call may stop waiting.
func (h *cc204Hook) ended() bool {
	select {
	case <-h.release:
		return true
	case <-h.ctx.Done():
		return true
	default:
		return false
	}
}

// count returns how many calls the hook has had.
func (h *cc204Hook) count() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.calls)
}

// since returns a copy of the records of every call from the i-th on.
func (h *cc204Hook) since(i int) []cc204Call {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]cc204Call(nil), h.calls[i:]...)
}

// encode is the hook. It keeps its argument and the argument's JSON at
// entry; when armed, it signals entered and holds; then it returns
// encodeSnapshot of its argument, or the injected failure.
func (h *cc204Hook) encode(s *snapshot) ([]byte, error) {
	h.mu.Lock()
	hold, during, fail := h.armed, h.during, h.fail
	h.armed = false
	h.mu.Unlock()

	c := cc204Call{snap: s, held: hold}
	c.atEntry, c.marshalErr = json.Marshal(s)
	h.mu.Lock()
	i := len(h.calls)
	h.calls = append(h.calls, c)
	h.mu.Unlock()

	var out []byte
	var err error
	encoded := false
	if hold {
		h.enterOnce.Do(func() { close(h.entered) })
		if during {
			// C3: encode the seal's copy while the test changes the
			// namespace, with nothing ordering the two (ADR 0060 section 9).
			out, err = encodeSnapshot(s)
			for !h.ended() {
				out, err = encodeSnapshot(s)
			}
			encoded = true
		} else {
			select {
			case <-h.release:
			case <-h.ctx.Done():
			}
		}
	}
	if !encoded {
		if fail != nil {
			err = fail
		} else {
			out, err = encodeSnapshot(s)
		}
	}

	h.mu.Lock()
	h.calls[i].out, h.calls[i].err = out, err
	h.mu.Unlock()
	return out, err
}

// cc204Wait waits for c under cc204Bound and returns its value. A hang, a
// panic or a runtime.Goexit fails the test.
func cc204Wait[T any](e *uc43Env, c *uc43Done[T], what, where string) T {
	e.t.Helper()
	select {
	case <-c.done:
	case <-time.After(cc204Bound):
		e.t.Fatalf("%s has not returned after %v (%s)", what, cc204Bound, where)
	}
	if c.panicked {
		e.t.Fatalf("%s panicked with %v (%s)", what, c.pval, where)
	}
	if !c.returned {
		e.t.Fatalf("%s ended without returning (runtime.Goexit) (%s)", what, where)
	}
	return c.val
}

// cc204Held runs fn while the hook holds op's encode, and returns what fn
// returned. fn must return under cc204Bound, and when it has, the hold must
// still be unreleased and op still running: ADR 0060 section 9's "returns
// while held".
func cc204Held[T any](e *uc43Env, hk *cc204Hook, op *uc43Done[error], opName, what, where string,
	fn func() T) T {
	e.t.Helper()
	c := uc43Go(e, fn)
	select {
	case <-c.done:
	case <-time.After(cc204Bound):
		e.t.Fatalf("%s has not returned %v after %s entered FS.encodeSnap, which still holds it: it waits for the "+
			"encode, which a commit runs holding neither FS.mu nor the commit gate (ADR 0060 sections 1, 2 and 4; %s)",
			what, cc204Bound, opName, where)
	}
	if c.panicked {
		e.t.Fatalf("%s, while %s's encode is held, panicked with %v (%s)", what, opName, c.pval, where)
	}
	if !c.returned {
		e.t.Fatalf("%s, while %s's encode is held, ended without returning (runtime.Goexit) (%s)", what, opName,
			where)
	}
	if hk.released() {
		e.t.Fatalf("test bug: the hold of %s's encode was released before %s returned (%s)", opName, what, where)
	}
	if op.finished() {
		e.t.Fatalf("%s returned, but %s had already returned, so its encode was not held when the call ran (ADR "+
			"0060 section 9; %s)", what, opName, where)
	}
	return c.val
}

// cc204Tree is one test's filesystem, populated and committed, with one more
// change made after that commit, and the hook in FS.encodeSnap.
//
// The populated tree: the directories d1 and d2; the files m.txt, w.txt (100
// bytes), sz.txt (100 bytes) and gone.txt in the root directory; r.txt in d1.
// The change after the commit: pre.txt created in the root directory.
type cc204Tree struct {
	e  *uc43Env
	fs *FS
	hk *cc204Hook

	root, d1, d2, mH, wH, szH vfs.Handle

	// oldMode is m.txt's mode as created; newMode differs from it, and is the
	// mode C2's SetAttr sets.
	oldMode, newMode uint32
}

func cc204Bytes(n int, b byte) []byte { return bytes.Repeat([]byte{b}, n) }

// cc204Setup makes the harness and the filesystem, sets FS.encodeSnap to the
// hook right after New, populates the tree, commits it, and makes one more
// change, so that the next commit has something to seal.
func cc204Setup(t *testing.T, where string) *cc204Tree {
	t.Helper()
	e := uc43Setup(t)
	fs := e.newFS(where)
	hk := cc204NewHook(e.ctx)
	// Registered after uc43Setup's cleanups, so it runs before them: the hold
	// is always released, and no test hangs on it.
	t.Cleanup(hk.Release)
	// ADR 0060 section 6: set after New returns and before anything that can
	// commit.
	fs.encodeSnap = hk.encode

	tr := &cc204Tree{e: e, fs: fs, hk: hk}
	tr.root = e.root(fs, where)
	tr.d1 = e.mkdir(fs, tr.root, "d1", where)
	tr.d2 = e.mkdir(fs, tr.root, "d2", where)
	tr.mH = e.create(fs, tr.root, "m.txt", where)
	tr.wH = e.create(fs, tr.root, "w.txt", where)
	e.write(fs, tr.wH, 0, cc204Bytes(100, 'w'), `Write of 100 bytes at 0 of "w.txt", vfs.Unstable`, where)
	tr.szH = e.create(fs, tr.root, "sz.txt", where)
	e.write(fs, tr.szH, 0, cc204Bytes(100, 's'), `Write of 100 bytes at 0 of "sz.txt", vfs.Unstable`, where)
	e.create(fs, tr.root, "gone.txt", where)
	e.create(fs, tr.d1, "r.txt", where)
	if err := e.sync(fs, "the Sync of the populated tree", where); err != nil {
		t.Fatalf("setup: the Sync of the populated tree = %v, want nil (%s)", err, where)
	}
	e.create(fs, tr.root, "pre.txt", where)

	ctx, mH := e.ctx, tr.mH
	a := uc43Go(e, func() uc43R[vfs.Attr] {
		at, err := fs.GetAttr(ctx, mH)
		return uc43R[vfs.Attr]{at, err}
	}).wait(t, `GetAttr of "m.txt"`, where)
	if a.err != nil {
		t.Fatalf("setup: GetAttr of %q = %v, want success (%s)", "m.txt", a.err, where)
	}
	tr.oldMode = a.v.Mode
	tr.newMode = 0o600
	if tr.oldMode == tr.newMode {
		tr.newMode = 0o640
	}
	return tr
}

// startHeld arms the hook, starts fn, which must reach a commit's encode, and
// waits under cc204Bound for the hook to be entered.
func (tr *cc204Tree) startHeld(during bool, opName, where string, fn func() error) *uc43Done[error] {
	e := tr.e
	e.t.Helper()
	tr.hk.arm(during)
	op := uc43Go(e, fn)
	select {
	case <-tr.hk.entered:
	case <-op.done:
		e.t.Fatalf("%s returned (err %v, panicked %v with %v) without calling FS.encodeSnap, so the test never held "+
			"its encode (ADR 0060 section 6; %s)", opName, op.val, op.panicked, op.pval, where)
	case <-time.After(cc204Bound):
		e.t.Fatalf("%s has not called FS.encodeSnap after %v (ADR 0060 section 6; %s)", opName, cc204Bound, where)
	}
	return op
}

// startSyncHeld starts Sync with its encode held.
func (tr *cc204Tree) startSyncHeld(during bool, where string) *uc43Done[error] {
	tr.e.t.Helper()
	ctx, fs := tr.e.ctx, tr.fs
	return tr.startHeld(during, "the held Sync", where, func() error { return fs.Sync(ctx) })
}

// finish releases the hold and requires op to return nil.
func (tr *cc204Tree) finish(op *uc43Done[error], opName, where string) {
	tr.e.t.Helper()
	tr.hk.Release()
	if err := cc204Wait(tr.e, op, opName+", once its encode was released", where); err != nil {
		tr.e.t.Errorf("%s, once its encode was released, = %v, want nil (ADR 0060 section 9; %s)", opName, err,
			where)
	}
}

// changesWhileHeld makes C2's five changes, each of which must return while
// op's encode is held, and succeed: Create of new.txt in the root directory;
// SetAttr of m.txt's mode to newMode; a Write of 50 bytes at 100 of w.txt,
// which extends it to 150; Rename of r.txt from d1 to d2; Remove of gone.txt.
func (tr *cc204Tree) changesWhileHeld(op *uc43Done[error], opName, where string) {
	e, fs, ctx := tr.e, tr.fs, tr.e.ctx
	e.t.Helper()
	ok := func(what string, fn func() error) {
		e.t.Helper()
		if err := cc204Held(e, tr.hk, op, opName, what, where, fn); err != nil {
			e.t.Errorf("%s, while %s's encode is held, = %v, want success (ADR 0060 section 9; %s)", what, opName,
				err, where)
		}
	}
	root, d1, d2, mH, wH := tr.root, tr.d1, tr.d2, tr.mH, tr.wH
	ok(`Create "new.txt" in the root directory`, func() error {
		_, _, err := fs.Create(ctx, uc43Caller, root, "new.txt", vfs.SetAttr{}, true)
		return err
	})
	mode := tr.newMode
	ok(fmt.Sprintf(`SetAttr of "m.txt"'s mode to %#o`, mode), func() error {
		_, err := fs.SetAttr(ctx, uc43Caller, mH, vfs.SetAttr{Mode: &mode})
		return err
	})
	ok(`Write of 50 bytes at 100 of "w.txt", vfs.Unstable`, func() error {
		n, _, err := fs.Write(ctx, uc43Caller, wH, 100, cc204Bytes(50, 'x'), vfs.Unstable)
		if err == nil && n != 50 {
			return fmt.Errorf("wrote %d bytes, want 50", n)
		}
		return err
	})
	ok(`Rename of "r.txt" from "d1" to "d2"`, func() error {
		return fs.Rename(ctx, uc43Caller, d1, "r.txt", d2, "r.txt")
	})
	ok(`Remove of "gone.txt"`, func() error {
		return fs.Remove(ctx, uc43Caller, root, "gone.txt")
	})
}

// checkMount makes a fresh mount of the bucket and requires it to show the
// populated tree and pre.txt, and C2's five changes when changed is true and
// none of them when it is false.
func (tr *cc204Tree) checkMount(changed bool, where string) {
	e := tr.e
	t := e.t
	t.Helper()
	why := "a change made while the encode is held is not in that commit: the snapshot is the namespace at the " +
		"seal (ADR 0060 section 4; ADR 0012 Rule D)"
	if changed {
		why = "a change made while the encode is held stays dirty, and the next commit carries it (ADR 0060 " +
			"section 4; ADR 0023 section 3)"
	}
	rm := e.remount(where)
	if rm == nil {
		return
	}
	root := e.root(rm, where)
	look := func(dir vfs.Handle, path, name string, want bool) (uc43Lookup, bool) {
		t.Helper()
		l := e.lookup(rm, dir, name, where)
		if want && l.err != nil {
			t.Errorf("in a fresh mount, Lookup of %q = %v, want success: %s (%s)", path, l.err, why, where)
		}
		if !want && !errors.Is(l.err, vfs.ErrNoEnt) {
			t.Errorf("in a fresh mount, Lookup of %q = %v, want vfs.ErrNoEnt: %s (%s)", path, l.err, why, where)
		}
		return l, l.err == nil
	}

	// pre.txt was created before the held commit's seal, so every fresh mount
	// shows it (ADR 0060 section 4).
	look(root, "pre.txt", "pre.txt", true)
	look(root, "new.txt", "new.txt", changed)
	look(root, "gone.txt", "gone.txt", !changed)

	wantMode := tr.oldMode
	if changed {
		wantMode = tr.newMode
	}
	if l, ok := look(root, "m.txt", "m.txt", true); ok && l.attr.Mode != wantMode {
		t.Errorf("in a fresh mount %q has mode %#o, want %#o: %s (%s)", "m.txt", l.attr.Mode, wantMode, why, where)
	}
	wantSize := uint64(100)
	if changed {
		wantSize = 150
	}
	if l, ok := look(root, "w.txt", "w.txt", true); ok && l.attr.Size != wantSize {
		t.Errorf("in a fresh mount %q has size %d, want %d: %s (%s)", "w.txt", l.attr.Size, wantSize, why, where)
	}
	if l, ok := look(root, "d1", "d1", true); ok {
		look(l.h, "d1/r.txt", "r.txt", !changed)
	}
	if l, ok := look(root, "d2", "d2", true); ok {
		look(l.h, "d2/r.txt", "r.txt", changed)
	}
}

// checkSize makes a fresh mount and requires sz.txt in it to have size want.
func (tr *cc204Tree) checkSize(want uint64, why, where string) {
	e := tr.e
	e.t.Helper()
	rm := e.remount(where)
	if rm == nil {
		return
	}
	l := e.lookup(rm, e.root(rm, where), "sz.txt", where)
	if l.err != nil {
		e.t.Errorf("in a fresh mount, Lookup of %q = %v, want success (%s)", "sz.txt", l.err, where)
		return
	}
	if l.attr.Size != want {
		e.t.Errorf("in a fresh mount %q has size %d, want %d: %s (%s)", "sz.txt", l.attr.Size, want, why, where)
	}
}

// TestAReadWaitsForNoEncode is C1 of ADR 0060 section 9: with a commit held
// inside its encode through FS.encodeSnap, GetAttr, Lookup and ReadDir each
// return, and succeed (sections 1, 2 and 4).
//
// Before the fix the encode runs in seal's hold of FS.mu for writing, so the
// first call, GetAttr of the root, waits for the release and fails the test at
// the 5 s fail-safe.
func TestAReadWaitsForNoEncode(t *testing.T) {
	const where = "ADR 0060 section 9, C1"
	tr := cc204Setup(t, where)
	e, fs, ctx, root := tr.e, tr.fs, tr.e.ctx, tr.root

	op := tr.startSyncHeld(false, where)
	ok := func(what string, fn func() error) {
		t.Helper()
		if err := cc204Held(e, tr.hk, op, "the held Sync", what, where, fn); err != nil {
			t.Errorf("%s, while the Sync's encode is held, = %v, want success (ADR 0060 section 9; %s)", what, err,
				where)
		}
	}
	ok("GetAttr of the root directory", func() error {
		_, err := fs.GetAttr(ctx, root)
		return err
	})
	ok(`Lookup of "m.txt" in the root directory`, func() error {
		_, _, err := fs.Lookup(ctx, uc43Caller, root, "m.txt")
		return err
	})
	ok("ReadDir of the root directory", func() error {
		_, _, _, err := fs.ReadDir(ctx, uc43Caller, root, 0, [8]byte{}, 1<<16, false)
		return err
	})

	tr.finish(op, "the held Sync", where)
	e.checkRemount([]string{"pre.txt"}, nil, where+", the fresh mount after the held Sync")
}

// TestAChangeMadeDuringTheEncodeStaysDirty is C2 of ADR 0060 section 9: while
// a commit's encode is held, Create, SetAttr of a mode, a Write that extends a
// file, a Rename between two directories and a Remove each return. Released,
// the Sync returns nil, and a fresh mount shows none of the five changes but
// does show the change made before the seal. A second Sync commits them, and
// a fresh mount then shows every one (sections 2 and 4).
//
// Before the fix the first change, the Create, waits for the release and
// fails the test at the 5 s fail-safe.
func TestAChangeMadeDuringTheEncodeStaysDirty(t *testing.T) {
	const where = "ADR 0060 section 9, C2"
	tr := cc204Setup(t, where)
	e := tr.e

	op := tr.startSyncHeld(false, where)
	tr.changesWhileHeld(op, "the held Sync", where)
	tr.finish(op, "the held Sync", where)
	tr.checkMount(false, where+", the fresh mount after the held Sync")

	if err := cc204Wait(e, e.startSync(tr.fs), "the second Sync", where); err != nil {
		t.Errorf("the second Sync = %v, want nil: it commits the changes made during the held encode (ADR 0060 "+
			"section 4; %s)", err, where)
	}
	tr.checkMount(true, where+", the fresh mount after the second Sync")
}

// TestTheSealsCopySharesNothing is C3 of ADR 0060 section 9: the hook keeps
// the snapshot it received and its JSON at entry, then encodes that snapshot
// with encodeSnapshot, again and again until the release, while the test makes
// C2's changes, with nothing ordering the two. After the release the
// snapshot's JSON is byte for byte what it was at entry (section 3).
//
// Run it under -race: a copy that shares a map or a slice with the live
// namespace is a race between the hook's encode and the changes, and the race
// detector reports it. Without -race such a copy fails the JSON comparison,
// since the changes reach it. Before the fix the first change waits for the
// release and fails the test at the 5 s fail-safe.
//
// Besides C2's changes, w.txt's stored chunk is rewritten in place during the
// hold: an Unstable Write of 100 new bytes at 0, which returns while held, and
// then a Commit of w.txt, whose flush stores the chunk and writes the element
// of w.txt's Chunks in place. None of C2's changes writes an element of a
// Chunks slice, so without this one a copy that shared Chunks would pass;
// ADR 0060 section 3 requires Chunks to be cloned (ADR 0060 section 9, C3).
// The Commit is not required to return while held: it makes the change
// durable, so it waits on FS.commitMu for the held commit (vfs.FS.Commit;
// ADR 0060 section 4; ADR 0023 section 11, U7). The test waits, under the
// fail-safe, until FS.changes advances past its value before the Commit,
// which marks the flush's change made (ADR 0023 section 3; U10); that read
// takes FS.mu, which the hook never takes, so nothing orders the hook's
// encode and the flush.
func TestTheSealsCopySharesNothing(t *testing.T) {
	const where = "ADR 0060 section 9, C3"
	tr := cc204Setup(t, where)
	e, fs, ctx, wH := tr.e, tr.fs, tr.e.ctx, tr.wH

	mark := tr.hk.count()
	op := tr.startSyncHeld(true, where)
	tr.changesWhileHeld(op, "the held Sync", where)

	// Rewrite w.txt's stored chunk in place, during the hold.
	const wWhat = `Write of 100 new bytes at 0 of "w.txt", vfs.Unstable`
	if err := cc204Held(e, tr.hk, op, "the held Sync", wWhat, where, func() error {
		n, _, err := fs.Write(ctx, uc43Caller, wH, 0, cc204Bytes(100, 'y'), vfs.Unstable)
		if err == nil && n != 100 {
			return fmt.Errorf("wrote %d bytes, want 100", n)
		}
		return err
	}); err != nil {
		t.Errorf("%s, while the Sync's encode is held, = %v, want success (ADR 0060 section 9, C3; %s)", wWhat, err,
			where)
	}
	readChanges := func(what string) uint64 {
		t.Helper()
		return cc204Held(e, tr.hk, op, "the held Sync", what, where, func() uint64 {
			fs.mu.RLock()
			defer fs.mu.RUnlock()
			return fs.changes
		})
	}
	before := readChanges(`reading FS.changes before the Commit of "w.txt"`)
	commit := uc43Go(e, func() error { return fs.Commit(ctx, wH, 0, 0) })
	deadline := time.Now().Add(cc204Bound)
	for readChanges(`reading FS.changes while the Commit of "w.txt" flushes`) <= before {
		if time.Now().After(deadline) {
			t.Fatalf("FS.changes has not advanced past %d %v after the Commit of %q started, while the Sync's "+
				"encode is held: the Commit's flush of the chunk waits for the encode (ADR 0060 sections 1 and 4; "+
				"ADR 0023 section 3; %s)", before, cc204Bound, "w.txt", where)
		}
		time.Sleep(time.Millisecond)
	}

	tr.finish(op, "the held Sync", where)
	if err := cc204Wait(e, commit, `the Commit of "w.txt"`, where); err != nil {
		t.Errorf("the Commit of %q, once the held Sync's encode was released, = %v, want nil (vfs.FS.Commit; %s)",
			"w.txt", err, where)
	}

	var held []cc204Call
	for _, c := range tr.hk.since(mark) {
		if c.held {
			held = append(held, c)
		}
	}
	if len(held) != 1 {
		t.Fatalf("since the held Sync started, FS.encodeSnap had %d held calls, want exactly 1 (ADR 0060 section 6; "+
			"%s)", len(held), where)
	}
	c := held[0]
	if c.snap == nil {
		t.Fatalf("FS.encodeSnap's argument was nil, want the seal's copy of the namespace (ADR 0060 section 6; %s)",
			where)
	}
	if c.marshalErr != nil {
		t.Fatalf("json.Marshal of FS.encodeSnap's argument at entry = %v, want success (%s)", c.marshalErr, where)
	}
	if c.err != nil {
		t.Errorf("encodeSnapshot of FS.encodeSnap's argument, during the changes, = %v, want success (ADR 0060 "+
			"section 3; %s)", c.err, where)
	}
	after, err := json.Marshal(c.snap)
	if err != nil {
		t.Fatalf("json.Marshal of FS.encodeSnap's argument after the release = %v, want success (%s)", err, where)
	}
	if !bytes.Equal(after, c.atEntry) {
		t.Errorf("json.Marshal of FS.encodeSnap's argument after the release differs from its value at entry "+
			"(%d bytes, then %d bytes): the seal's copy shares memory that a change to the namespace writes (ADR "+
			"0060 section 3; %s).\nat entry: %s\nafter:    %s", len(c.atEntry), len(after), where, c.atEntry,
			after)
	}

	if err := cc204Wait(e, e.startSync(tr.fs), "the second Sync", where); err != nil {
		t.Errorf("the second Sync = %v, want nil (ADR 0060 section 4; %s)", err, where)
	}
}

// TestASizeChangeWaitsForNoEncode is C4 of ADR 0060 section 9: while a
// commit's encode is held, a SetAttr that changes a file's size returns. A
// fresh mount after the release shows the old size; a fresh mount after a
// second Sync shows the new size (sections 1, 2 and 4: the commit gate is
// released at the end of the seal, so the encode runs outside it).
//
// Before the fix the SetAttr waits for the release and fails the test at the
// 5 s fail-safe.
func TestASizeChangeWaitsForNoEncode(t *testing.T) {
	const where = "ADR 0060 section 9, C4"
	tr := cc204Setup(t, where)
	e, fs, ctx, szH := tr.e, tr.fs, tr.e.ctx, tr.szH

	op := tr.startSyncHeld(false, where)
	size := uint64(10)
	if err := cc204Held(e, tr.hk, op, "the held Sync", `SetAttr of "sz.txt"'s size to 10`, where, func() error {
		_, err := fs.SetAttr(ctx, uc43Caller, szH, vfs.SetAttr{Size: &size})
		return err
	}); err != nil {
		t.Errorf("SetAttr of %q's size to 10, while the Sync's encode is held, = %v, want success (ADR 0060 "+
			"section 9; %s)", "sz.txt", err, where)
	}
	tr.finish(op, "the held Sync", where)
	tr.checkSize(100, "a truncate made during the encode is not in that commit (ADR 0060 section 4)",
		where+", the fresh mount after the held Sync")

	if err := cc204Wait(e, e.startSync(fs), "the second Sync", where); err != nil {
		t.Errorf("the second Sync = %v, want nil: it commits the truncate (ADR 0060 section 4; %s)", err, where)
	}
	tr.checkSize(10, "a truncate made during the encode is in the next commit, whole (ADR 0060 section 4)",
		where+", the fresh mount after the second Sync")
}

// TestAFailedEncodeWritesNothing is C5 of ADR 0060 section 9: when
// FS.encodeSnap returns an error, Sync returns an error whose text contains
// "encode snapshot" and that wraps the hook's error, and the store sees no Put
// under snapshotPrefix and no write of rootKey during that Sync (section 2,
// step 6). With the hook removed, the next Sync commits, and a fresh mount
// shows every change made before it.
func TestAFailedEncodeWritesNothing(t *testing.T) {
	const where = "ADR 0060 section 9, C5"
	tr := cc204Setup(t, where)
	e, fs := tr.e, tr.fs

	tr.hk.setFail(cc204ErrEncode)
	hmark := tr.hk.count()
	mark := len(e.h.records())
	err := cc204Wait(e, e.startSync(fs), "the Sync whose encode fails", where)
	if err == nil || !strings.Contains(err.Error(), "encode snapshot") || !errors.Is(err, cc204ErrEncode) {
		t.Errorf("the Sync whose encode fails = %v, want an error whose text contains %q and for which "+
			"errors.Is(err, cc204ErrEncode) holds (ADR 0060 section 2; %s)", err, "encode snapshot", where)
	}
	if n := len(tr.hk.since(hmark)); n == 0 {
		t.Errorf("the Sync whose encode fails never called FS.encodeSnap, want it called for the attempt that "+
			"passed the seal (ADR 0060 section 6; %s)", where)
	}
	calls := e.h.records()[mark:]
	if bad := uc43Filter(calls, func(c uc43Call) bool {
		return uc43IsSnapPut(c) || uc43IsRootSwap(c) || uc43IsRootPut(c)
	}); len(bad) != 0 {
		t.Errorf("during the Sync whose encode fails the harness recorded %v, want no Put under %q, no PutIfMatch "+
			"of %q and no Put of %q: a failed encode returns having written nothing (ADR 0060 section 2, step 6; "+
			"%s)", bad, snapshotPrefix, rootKey, rootKey, where)
	}

	// Every call this test started has returned, so nothing reads the field.
	fs.encodeSnap = nil
	mark = len(e.h.records())
	if err := cc204Wait(e, e.startSync(fs), "the Sync after the hook was removed", where); err != nil {
		t.Errorf("the Sync after the hook was removed = %v, want nil: a failed encode leaves FS.dirty as it was, "+
			"so the next Sync commits (ADR 0060 section 2, step 6; %s)", err, where)
	}
	calls = e.h.records()[mark:]
	if snaps, swaps := uc43Filter(calls, uc43IsSnapPut), uc43Filter(calls, uc43IsRootSwap); len(snaps) != 1 ||
		len(swaps) != 1 {
		t.Errorf("in the Sync after the hook was removed the harness recorded the Puts under %q %v and the "+
			"PutIfMatch calls of %q %v, want exactly one of each: the namespace stayed dirty (ADR 0060 section 2; "+
			"%s)", snapshotPrefix, snaps, rootKey, swaps, where)
	}
	tr.checkMount(false, where+", the fresh mount after the Sync with the hook removed")
}

// TestTheStoredBytesAreTheEncodedBytes is C6 of ADR 0060 section 9: the hook
// wraps encodeSnapshot and keeps what it returns. The snapshot object that the
// root pointer then names holds exactly those bytes, and its key ends in their
// SHA-256 (sections 2 and 3; ADR 0038 section 1).
func TestTheStoredBytesAreTheEncodedBytes(t *testing.T) {
	const where = "ADR 0060 section 9, C6"
	tr := cc204Setup(t, where)
	e, fs := tr.e, tr.fs

	hmark := tr.hk.count()
	mark := len(e.h.records())
	if err := cc204Wait(e, e.startSync(fs), "the Sync", where); err != nil {
		t.Fatalf("the Sync = %v, want nil (%s)", err, where)
	}
	hooked := tr.hk.since(hmark)
	if len(hooked) != 1 {
		t.Fatalf("during the Sync FS.encodeSnap was called %d times, want once: one attempt passed the seal (ADR "+
			"0060 section 6; %s)", len(hooked), where)
	}
	kept := hooked[0].out
	if hooked[0].err != nil || len(kept) == 0 {
		t.Fatalf("encodeSnapshot in the hook = (%d bytes, %v), want bytes and nil (%s)", len(kept), hooked[0].err,
			where)
	}

	calls := e.h.records()[mark:]
	if swaps := uc43Filter(calls, uc43IsRootSwap); len(swaps) != 1 || swaps[0].err != nil {
		t.Errorf("during the Sync the harness recorded the PutIfMatch calls of %q %v, want exactly one, accepted "+
			"(%s)", rootKey, swaps, where)
	}
	raw, err := e.innerGet(rootKey, where)
	if err != nil {
		t.Fatalf("Get(%q) on the inner store = %v, want the root pointer (%s)", rootKey, err, where)
	}
	key := uc43Named(raw)
	m := cc204SnapshotKey.FindStringSubmatch(key)
	if m == nil {
		t.Fatalf("the root pointer %q names %q, want a key of the form %s (ADR 0038 section 1; %s)", raw, key,
			cc204SnapshotKey, where)
	}
	sum := sha256.Sum256(kept)
	if want := hex.EncodeToString(sum[:]); m[1] != want {
		t.Errorf("the snapshot key %q ends in the digest %s, want %s, the SHA-256 of the bytes the hook returned "+
			"(ADR 0038 section 1; ADR 0060 section 2; %s)", key, m[1], want, where)
	}
	stored, err := e.innerGet(key, where)
	if err != nil {
		t.Fatalf("Get(%q) on the inner store = %v, want the snapshot the root pointer names (%s)", key, err, where)
	}
	if !bytes.Equal(stored, kept) {
		t.Errorf("the snapshot %q holds %d bytes that differ from the %d bytes the hook returned: the commit "+
			"stores what the encode made (ADR 0060 sections 2 and 3; %s)", key, len(stored), len(kept), where)
	}
}

// TestTheFinalCommitEncodesOutsideTheLock is C7 of ADR 0060 section 9: Close
// is held inside its encode, and GetAttr returns while it is held (section 2:
// Close reaches the encode through syncCommit, as it reaches the seal).
//
// Before the fix GetAttr waits for the release and fails the test at the 5 s
// fail-safe.
func TestTheFinalCommitEncodesOutsideTheLock(t *testing.T) {
	const where = "ADR 0060 section 9, C7"
	tr := cc204Setup(t, where)
	e, fs, ctx, root, mH := tr.e, tr.fs, tr.e.ctx, tr.root, tr.mH

	op := tr.startHeld(false, "Close", where, func() error { return fs.Close(ctx) })
	if err := cc204Held(e, tr.hk, op, "Close", "GetAttr of the root directory", where, func() error {
		_, err := fs.GetAttr(ctx, root)
		return err
	}); err != nil {
		t.Errorf("GetAttr of the root directory, while Close's encode is held, = %v, want success (ADR 0060 "+
			"section 9; %s)", err, where)
	}
	if err := cc204Held(e, tr.hk, op, "Close", `GetAttr of "m.txt"`, where, func() error {
		_, err := fs.GetAttr(ctx, mH)
		return err
	}); err != nil {
		t.Errorf("GetAttr of %q, while Close's encode is held, = %v, want success (ADR 0060 section 9; %s)",
			"m.txt", err, where)
	}
	tr.finish(op, "Close", where)
	e.checkRemount([]string{"pre.txt"}, nil, where+", the fresh mount after Close")
}
