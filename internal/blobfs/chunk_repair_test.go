package blobfs

// Clean-room tests for ADR 0040, "A write repairs a chunk whose fetch failed
// verification, and an upload replaces the cached copy" (#30, #150), written
// from the ADR and the session's brief without reading the implementation.
//
// What they observe: the store calls a write makes for the chunk's key, which
// cr30Store records; the object in the bucket, read through the inner
// *store.Local; what Read returns; the mount's chunk knowledge through
// chunkStateOf (ADR 0040 section 10); and, with verification off, the chunk
// cache through cache.get.
//
// Every test corrupts one chunk by overwriting its object directly in the
// *store.Local with the same number of bytes, every bit flipped, as
// newCorruptFixture in verify_test.go does. The bucket always already holds a
// filesystem (mount A's), so every later New is over a bucket with a root
// pointer (ADR 0039).
//
// Rules kept: a *store.Local under t.TempDir(); no time.Sleep, no polling, no
// t.Parallel. The one wait, in the race test, is a select on a channel bounded
// by cr30Bound, so a regression fails instead of hanging.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"strata/internal/store"
	"strata/internal/vfs"
)

// cr30Bound bounds every wait on another goroutine in this file.
const cr30Bound = 30 * time.Second

// cr30Victim is the name of the file mount A writes and whose chunk is
// corrupted.
const cr30Victim = "victim.bin"

// cr30Chunk returns the bytes every test writes: exactly one 4096-byte chunk
// (16 bytes times 256), not all zero, so a file holding them is one whole chunk
// and no hole.
func cr30Chunk() []byte {
	return bytes.Repeat([]byte("chunk-repair-30!"), 256)
}

// cr30Bad returns cr30Chunk with every bit flipped: the same length, and bytes
// that do not hash to cr30Hash.
func cr30Bad() []byte {
	good := cr30Chunk()
	bad := make([]byte, len(good))
	for i, b := range good {
		bad[i] = ^b
	}
	return bad
}

// cr30Hash is the lowercase hex SHA-256 of cr30Chunk.
func cr30Hash() string {
	sum := sha256.Sum256(cr30Chunk())
	return hex.EncodeToString(sum[:])
}

// cr30Key is the object key of cr30Chunk.
func cr30Key() string {
	return chunkPrefix + cr30Hash()
}

// cr30Call is one recorded store call: its operation, key and result.
type cr30Call struct {
	op  string
	key string
	err error
}

func (c cr30Call) String() string {
	return fmt.Sprintf("%s(%s)=%v", c.op, c.key, c.err)
}

// cr30Store wraps a store, records every call with its result, and can be
// armed to answer the Head of one key with store.ErrNotFound, to fail the Put
// of one key a set number of times, or to hold the first Head of one key until
// the test releases it.
type cr30Store struct {
	inner store.Store

	mu    sync.Mutex
	calls []cr30Call

	headNotFound string // a Head of this key answers store.ErrNotFound

	failPutKey  string // a Put of this key fails ...
	failPutLeft int    // ... this many more times

	holdHeadKey string // the first Head of this key waits for headRelease
	holdUsed    bool
	headEntered chan struct{} // closed when the held Head is entered
	headRelease chan struct{} // closed to let the held Head go on
	releaseOnce sync.Once
}

// cr30InjectedPutErr is the error a failed Put returns: not
// store.ErrUnsupported, so it is an ordinary write failure.
var cr30InjectedPutErr = errors.New("cr30: injected failure of the chunk's Put")

func (s *cr30Store) record(op, key string, err error) {
	s.mu.Lock()
	s.calls = append(s.calls, cr30Call{op: op, key: key, err: err})
	s.mu.Unlock()
}

// mark returns the number of calls recorded so far.
func (s *cr30Store) mark() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.calls)
}

// since returns a copy of the calls recorded after mark.
func (s *cr30Store) since(mark int) []cr30Call {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]cr30Call, len(s.calls)-mark)
	copy(out, s.calls[mark:])
	return out
}

func (s *cr30Store) armHeadNotFound(key string) {
	s.mu.Lock()
	s.headNotFound = key
	s.mu.Unlock()
}

func (s *cr30Store) armFailPut(key string, times int) {
	s.mu.Lock()
	s.failPutKey, s.failPutLeft = key, times
	s.mu.Unlock()
}

// armHoldHead holds the first Head of key. The hold is released by release,
// which t.Cleanup also calls, so a failing test never leaves it blocked.
func (s *cr30Store) armHoldHead(t *testing.T, key string) {
	s.mu.Lock()
	s.holdHeadKey = key
	s.holdUsed = false
	s.headEntered = make(chan struct{})
	s.headRelease = make(chan struct{})
	s.mu.Unlock()
	t.Cleanup(s.release)
}

func (s *cr30Store) release() {
	s.releaseOnce.Do(func() {
		s.mu.Lock()
		ch := s.headRelease
		s.mu.Unlock()
		if ch != nil {
			close(ch)
		}
	})
}

func (s *cr30Store) Get(ctx context.Context, key string) ([]byte, error) {
	b, err := s.inner.Get(ctx, key)
	s.record("Get", key, err)
	return b, err
}

func (s *cr30Store) GetRange(ctx context.Context, key string, off int64, n int64) ([]byte, error) {
	b, err := s.inner.GetRange(ctx, key, off, n)
	s.record("GetRange", key, err)
	return b, err
}

func (s *cr30Store) Head(ctx context.Context, key string) (store.ObjectInfo, error) {
	s.mu.Lock()
	notFound := s.headNotFound != "" && key == s.headNotFound
	hold := s.holdHeadKey != "" && key == s.holdHeadKey && !s.holdUsed
	var entered, release chan struct{}
	if hold {
		s.holdUsed = true
		entered, release = s.headEntered, s.headRelease
	}
	s.mu.Unlock()
	if hold {
		close(entered)
		select {
		case <-release:
		case <-ctx.Done():
			s.record("Head", key, ctx.Err())
			return store.ObjectInfo{}, ctx.Err()
		}
	}
	if notFound {
		s.record("Head", key, store.ErrNotFound)
		return store.ObjectInfo{}, store.ErrNotFound
	}
	info, err := s.inner.Head(ctx, key)
	s.record("Head", key, err)
	return info, err
}

func (s *cr30Store) Put(ctx context.Context, key string, data []byte) error {
	s.mu.Lock()
	fail := s.failPutKey != "" && key == s.failPutKey && s.failPutLeft > 0
	if fail {
		s.failPutLeft--
	}
	s.mu.Unlock()
	if fail {
		s.record("Put", key, cr30InjectedPutErr)
		return cr30InjectedPutErr
	}
	err := s.inner.Put(ctx, key, data)
	s.record("Put", key, err)
	return err
}

func (s *cr30Store) Delete(ctx context.Context, key string) error {
	err := s.inner.Delete(ctx, key)
	s.record("Delete", key, err)
	return err
}

func (s *cr30Store) List(ctx context.Context, prefix, after string, max int) ([]store.ObjectInfo, error) {
	out, err := s.inner.List(ctx, prefix, after, max)
	s.record("List", prefix, err)
	return out, err
}

func (s *cr30Store) PutIfMatch(ctx context.Context, key string, data []byte, etag string) (string, error) {
	tag, err := s.inner.PutIfMatch(ctx, key, data, etag)
	s.record("PutIfMatch", key, err)
	return tag, err
}

func (s *cr30Store) Name() string {
	return "cr30(" + s.inner.Name() + ")"
}

func (s *cr30Store) GetWithETag(ctx context.Context, key string) ([]byte, string, error) {
	b, tag, err := s.inner.GetWithETag(ctx, key)
	s.record("GetWithETag", key, err)
	return b, tag, err
}

// cr30Of returns the calls of op on cr30Key.
func cr30Of(calls []cr30Call, op string) []cr30Call {
	var out []cr30Call
	for _, c := range calls {
		if c.op == op && c.key == cr30Key() {
			out = append(out, c)
		}
	}
	return out
}

// cr30Env is one bucket: a *store.Local under t.TempDir() behind a cr30Store.
type cr30Env struct {
	t     *testing.T
	ctx   context.Context
	local *store.Local
	st    *cr30Store
}

// cr30NewEnv makes an empty bucket.
func cr30NewEnv(t *testing.T) *cr30Env {
	t.Helper()
	local, err := store.NewLocal(filepath.Join(t.TempDir(), "bucket"))
	if err != nil {
		t.Fatalf("store.NewLocal: %v", err)
	}
	return &cr30Env{t: t, ctx: context.Background(), local: local, st: &cr30Store{inner: local}}
}

// cr30Setup makes a bucket in which mount A has committed cr30Victim, holding
// cr30Chunk, and then has its chunk's object corrupted behind every mount's
// back. Mount A is dropped: every test mounts afresh, since A holds the chunk
// in its cache.
func cr30Setup(t *testing.T) *cr30Env {
	t.Helper()
	e := cr30NewEnv(t)
	a := e.mount(false, "setup: mount A")
	mustWrite(t, a, mustCreate(t, a, a.Root(), cr30Victim), 0, cr30Chunk())
	if err := a.Sync(e.ctx); err != nil {
		t.Fatalf("setup: Sync on mount A = %v, want nil", err)
	}
	if got := e.object(); !bytes.Equal(got, cr30Chunk()) {
		t.Fatalf("setup: after mount A's Sync the object at %q is %d bytes that are not the chunk", cr30Key(), len(got))
	}
	e.corrupt()
	return e
}

// mount runs New over the bucket with ChunkSize 4096, SkipChunkVerification as
// given, and opts applied to the Config.
func (e *cr30Env) mount(skip bool, where string, opts ...func(*Config)) *FS {
	e.t.Helper()
	cfg := Config{
		Store:                 e.st,
		ChunkSize:             4096,
		OwnerUID:              501,
		OwnerGID:              20,
		SkipChunkVerification: skip,
		Log:                   quietLog(),
	}
	for _, o := range opts {
		o(&cfg)
	}
	fs, err := New(e.ctx, cfg)
	if err != nil {
		e.t.Fatalf("%s: New = %v, want success", where, err)
	}
	return fs
}

// corrupt overwrites the chunk's object in the inner store with cr30Bad.
func (e *cr30Env) corrupt() {
	e.t.Helper()
	if err := e.local.Put(e.ctx, cr30Key(), cr30Bad()); err != nil {
		e.t.Fatalf("corrupt %q: %v", cr30Key(), err)
	}
}

// object returns what the inner store holds at the chunk's key.
func (e *cr30Env) object() []byte {
	e.t.Helper()
	b, err := e.local.Get(e.ctx, cr30Key())
	if err != nil {
		e.t.Fatalf("Get(%q) on the inner store = %v", cr30Key(), err)
	}
	return b
}

// wantObject checks the object at the chunk's key: correct if good, else still
// the corrupt bytes.
func (e *cr30Env) wantObject(good bool, where string) {
	e.t.Helper()
	got := e.object()
	switch {
	case good && !bytes.Equal(got, cr30Chunk()):
		e.t.Errorf("%s: the object at %q is not the chunk's correct bytes, want it repaired (bad=%v)",
			where, cr30Key(), bytes.Equal(got, cr30Bad()))
	case !good && !bytes.Equal(got, cr30Bad()):
		e.t.Errorf("%s: the object at %q is no longer the corrupt bytes, want it untouched (good=%v)",
			where, cr30Key(), bytes.Equal(got, cr30Chunk()))
	}
}

// lookup returns the handle of name in fs's root.
func (e *cr30Env) lookup(fs *FS, name, where string) vfs.Handle {
	e.t.Helper()
	h, _, err := fs.Lookup(e.ctx, testCaller, fs.Root(), name)
	if err != nil {
		e.t.Fatalf("%s: Lookup %q = %v", where, name, err)
	}
	return h
}

// cr30ReadFile reads h to its end. It makes no testing.T call, so it may run on
// any goroutine.
func cr30ReadFile(ctx context.Context, fs *FS, h vfs.Handle) ([]byte, error) {
	var out []byte
	var off uint64
	for i := 0; i < 64; i++ {
		data, eof, err := fs.Read(ctx, testCaller, h, off, 4096)
		if err != nil {
			return out, err
		}
		out = append(out, data...)
		off += uint64(len(data))
		if eof || len(data) == 0 {
			return out, nil
		}
	}
	return out, errors.New("cr30: read did not reach the end of the file")
}

// wantReadIO requires a Read of h to fail with vfs.ErrIO.
func (e *cr30Env) wantReadIO(fs *FS, h vfs.Handle, where string) {
	e.t.Helper()
	got, err := cr30ReadFile(e.ctx, fs, h)
	if !errors.Is(err, vfs.ErrIO) {
		e.t.Fatalf("%s: Read = (%d bytes, %v), want an error wrapping vfs.ErrIO: the object is corrupt and "+
			"verification is on", where, len(got), err)
	}
}

// wantRead requires a Read of h to succeed with want.
func (e *cr30Env) wantRead(fs *FS, h vfs.Handle, want []byte, where string) {
	e.t.Helper()
	got, err := cr30ReadFile(e.ctx, fs, h)
	if err != nil {
		e.t.Errorf("%s: Read = %v, want success", where, err)
		return
	}
	if !bytes.Equal(got, want) {
		e.t.Errorf("%s: Read returned %d bytes (correct=%v, corrupt=%v), want %d bytes, the %s",
			where, len(got), bytes.Equal(got, cr30Chunk()), bytes.Equal(got, cr30Bad()), len(want),
			map[bool]string{true: "correct bytes", false: "corrupt bytes"}[bytes.Equal(want, cr30Chunk())])
	}
}

// wantState checks fs's state for the chunk's hash.
func (e *cr30Env) wantState(fs *FS, want chunkState, where string) {
	e.t.Helper()
	if got := fs.chunkStateOf(cr30Hash()); got != want {
		e.t.Errorf("%s: chunkStateOf(H) = %v, want %v", where, got, want)
	}
}

// writeNew creates name in fs's root and writes cr30Chunk to it at offset 0.
func (e *cr30Env) writeNew(fs *FS, name string) vfs.Handle {
	e.t.Helper()
	h := mustCreate(e.t, fs, fs.Root(), name)
	mustWrite(e.t, fs, h, 0, cr30Chunk())
	return h
}

// wantPutNoHead requires calls to hold a successful Put of the chunk's key and
// no Head of it.
func (e *cr30Env) wantPutNoHead(calls []cr30Call, where string) {
	e.t.Helper()
	puts := cr30Of(calls, "Put")
	ok := false
	for _, p := range puts {
		if p.err == nil {
			ok = true
		}
	}
	if !ok {
		e.t.Errorf("%s: no successful Put of %q, want one: the hash is Suspect, so the write uploads it (ADR 0040 "+
			"section 2 step 3); calls: %v", where, cr30Key(), calls)
	}
	if heads := cr30Of(calls, "Head"); len(heads) != 0 {
		e.t.Errorf("%s: Heads %v of %q, want none: a Suspect hash is uploaded with no Head (ADR 0040 section 2 "+
			"step 3)", where, heads, cr30Key())
	}
}

// wantHeadNoPut requires calls to hold exactly one Head of the chunk's key,
// which succeeded, and no Put of it.
func (e *cr30Env) wantHeadNoPut(calls []cr30Call, where string) {
	e.t.Helper()
	heads := cr30Of(calls, "Head")
	if len(heads) != 1 || heads[0].err != nil {
		e.t.Errorf("%s: Heads of %q = %v, want exactly one, succeeding: the hash is Unknown (ADR 0040 section 2 "+
			"step 4)", where, cr30Key(), heads)
	}
	if puts := cr30Of(calls, "Put"); len(puts) != 0 {
		e.t.Errorf("%s: Puts %v of %q, want none: the Head found an object and the hash was Unknown, so the upload "+
			"is skipped (ADR 0040 section 2 step 4, section 8)", where, puts, cr30Key())
	}
}

// TestAWriteRepairsAChunkWhoseReadFailedVerification is #30's done-when (ADR
// 0040 section 2, section 10 item 1): a read on a mount with verification on
// fails with ErrIO and makes the hash Suspect; a write of the right bytes over
// the same file and a Sync then make a Put of the chunk's key and no Head; the
// object holds the right bytes; a read on the same mount and on a fresh one
// returns them.
func TestAWriteRepairsAChunkWhoseReadFailedVerification(t *testing.T) {
	const where = "ADR 0040 section 2: #30's done-when, same file"
	e := cr30Setup(t)
	b := e.mount(false, where+", mount B")
	h := e.lookup(b, cr30Victim, where)

	e.wantReadIO(b, h, where+": first read on B")
	e.wantState(b, chunkSuspect, where+": after the failed read (ADR 0040 section 1, VerifyFailed)")

	mark := e.st.mark()
	mustWrite(t, b, h, 0, cr30Chunk())
	if err := b.Sync(e.ctx); err != nil {
		t.Fatalf("%s: Sync of the repairing write = %v, want nil", where, err)
	}
	e.wantPutNoHead(e.st.since(mark), where+": the repairing write and Sync")
	e.wantObject(true, where+": after the repairing Sync")
	e.wantState(b, chunkKnown, where+": after the repairing Put (ADR 0040 section 1, Stored)")
	e.wantRead(b, h, cr30Chunk(), where+": read on B after the repair")

	c := e.mount(false, where+", mount C")
	e.wantRead(c, e.lookup(c, cr30Victim, where), cr30Chunk(), where+": read on fresh mount C")
}

// TestAWriteToAnotherFileRepairsAChunkWhoseReadFailedVerification is the same
// done-when (ADR 0040 section 2, section 10 item 1) with the right bytes written
// to a new file instead: the chunk is the same, so the upload repairs the
// object the original file names, and the original then reads correctly on B.
func TestAWriteToAnotherFileRepairsAChunkWhoseReadFailedVerification(t *testing.T) {
	const where = "ADR 0040 section 2: #30's done-when, new file"
	e := cr30Setup(t)
	b := e.mount(false, where+", mount B")
	h := e.lookup(b, cr30Victim, where)

	e.wantReadIO(b, h, where+": first read on B")
	e.wantState(b, chunkSuspect, where+": after the failed read")

	mark := e.st.mark()
	e.writeNew(b, "copy.bin")
	if err := b.Sync(e.ctx); err != nil {
		t.Fatalf("%s: Sync of the write to the new file = %v, want nil", where, err)
	}
	e.wantPutNoHead(e.st.since(mark), where+": the write to the new file and Sync")
	e.wantObject(true, where+": after the Sync")
	e.wantState(b, chunkKnown, where+": after the repairing Put")
	e.wantRead(b, h, cr30Chunk(), where+": read of the original file on B")

	c := e.mount(false, where+", mount C")
	e.wantRead(c, e.lookup(c, cr30Victim, where), cr30Chunk(), where+": read on fresh mount C")
}

// TestAChunkTheMountStoredBecomesSuspectOnAFailedRead pins ADR 0040 section 1's
// "A failed verification makes the hash Suspect from any state, Known
// included" (section 10 item 2). The mount's cache is smaller than the chunk,
// so it never holds it (ADR 0004: an entry longer than maxBytes is never
// stored), and the read after the corruption reaches the store.
func TestAChunkTheMountStoredBecomesSuspectOnAFailedRead(t *testing.T) {
	const where = "ADR 0040 section 1: Known to Suspect on VerifyFailed"
	e := cr30NewEnv(t)
	m := e.mount(false, where+", the mount", func(c *Config) { c.CacheBytes = 1024 })

	h := e.writeNew(m, cr30Victim)
	if err := m.Sync(e.ctx); err != nil {
		t.Fatalf("%s: first Sync = %v, want nil", where, err)
	}
	e.wantState(m, chunkKnown, where+": after the mount stored the chunk (Stored)")
	if got := e.object(); !bytes.Equal(got, cr30Chunk()) {
		t.Fatalf("%s: setup: the stored object is not the chunk", where)
	}

	e.corrupt()
	e.wantReadIO(m, h, where+": read after the corruption, with the chunk too large to cache")
	e.wantState(m, chunkSuspect, where+": after the failed read")

	mark := e.st.mark()
	h2 := e.writeNew(m, "again.bin")
	if err := m.Sync(e.ctx); err != nil {
		t.Fatalf("%s: Sync of the further write = %v, want nil", where, err)
	}
	e.wantPutNoHead(e.st.since(mark), where+": the further write and Sync")
	e.wantObject(true, where+": after the further Sync")
	e.wantState(m, chunkKnown, where+": after the repairing Put")
	e.wantRead(m, h, cr30Chunk(), where+": read of the original file after the repair")
	e.wantRead(m, h2, cr30Chunk(), where+": read of the new file after the repair")
}

// TestAWriteOnAMountThatNeverReadTheChunkDoesNotRepairIt pins ADR 0040 section
// 8's documented limit (section 10 item 3): on a mount that has not read the
// corrupt chunk, a write of its bytes makes one Head, which finds the object, no
// Put, leaves the object corrupt and the hash Known. A read then fails and
// makes it Suspect, and a further write repairs it.
func TestAWriteOnAMountThatNeverReadTheChunkDoesNotRepairIt(t *testing.T) {
	const where = "ADR 0040 section 8: never-read corruption is not repaired"
	e := cr30Setup(t)
	b := e.mount(false, where+", mount B")
	orig := e.lookup(b, cr30Victim, where)

	mark := e.st.mark()
	e.writeNew(b, "copy.bin")
	if err := b.Sync(e.ctx); err != nil {
		t.Fatalf("%s: Sync of the first write = %v, want nil", where, err)
	}
	e.wantHeadNoPut(e.st.since(mark), where+": the first write and Sync")
	e.wantObject(false, where+": after the first Sync")
	e.wantState(b, chunkKnown, where+": after the Head found the object (HeadFound)")

	e.wantReadIO(b, orig, where+": read of the original file after the first write")
	e.wantState(b, chunkSuspect, where+": after the failed read")

	mark = e.st.mark()
	e.writeNew(b, "third.bin")
	if err := b.Sync(e.ctx); err != nil {
		t.Fatalf("%s: Sync of the further write = %v, want nil", where, err)
	}
	e.wantPutNoHead(e.st.since(mark), where+": the further write and Sync")
	e.wantObject(true, where+": after the further Sync")
	e.wantState(b, chunkKnown, where+": after the repairing Put")
	e.wantRead(b, orig, cr30Chunk(), where+": read of the original file after the repair")
}

// TestAFailedReadOnOneMountDoesNotMakeAnotherUpload pins ADR 0040 section 8's
// "A failure is this mount's alone" (section 10 item 3): mount B's failed read
// leaves B's hash Suspect, and a fresh mount C, which has not read the chunk,
// writes its bytes with one Head, no Put, and ends Known with the object still
// corrupt.
func TestAFailedReadOnOneMountDoesNotMakeAnotherUpload(t *testing.T) {
	const where = "ADR 0040 section 8: chunk knowledge is per mount"
	e := cr30Setup(t)
	b := e.mount(false, where+", mount B")
	e.wantReadIO(b, e.lookup(b, cr30Victim, where), where+": read on B")
	e.wantState(b, chunkSuspect, where+": B after its failed read")

	c := e.mount(false, where+", mount C")
	e.wantState(c, chunkUnknown, where+": fresh mount C before any write")
	mark := e.st.mark()
	e.writeNew(c, "copy.bin")
	if err := c.Sync(e.ctx); err != nil {
		t.Fatalf("%s: Sync on C = %v, want nil", where, err)
	}
	e.wantHeadNoPut(e.st.since(mark), where+": C's write and Sync")
	e.wantObject(false, where+": after C's Sync")
	e.wantState(c, chunkKnown, where+": C after its Head found the object")
	e.wantState(b, chunkSuspect, where+": B, untouched by C")
}

// TestAFailedRepairingPutLeavesTheChunkSuspectAndTheNextSyncRetries pins ADR
// 0040 section 2 step 5 (section 10 item 4): a repairing Put that fails makes
// the Sync fail, leaves the hash Suspect and the object corrupt, and the next
// Sync, which still holds the dirty data, uploads with no Head.
func TestAFailedRepairingPutLeavesTheChunkSuspectAndTheNextSyncRetries(t *testing.T) {
	const where = "ADR 0040 section 2 step 5: a failed repairing Put"
	e := cr30Setup(t)
	b := e.mount(false, where+", mount B")
	orig := e.lookup(b, cr30Victim, where)
	e.wantReadIO(b, orig, where+": read on B")
	e.wantState(b, chunkSuspect, where+": after the failed read")

	e.st.armFailPut(cr30Key(), 1)
	mark := e.st.mark()
	e.writeNew(b, "copy.bin")
	if err := b.Sync(e.ctx); err == nil {
		t.Fatalf("%s: first Sync = nil, want an error: the Put of %q failed; calls: %v",
			where, cr30Key(), e.st.since(mark))
	}
	if failed := cr30Of(e.st.since(mark), "Put"); len(failed) == 0 {
		t.Fatalf("%s: the first Sync made no Put of %q, so the injected failure was never reached", where, cr30Key())
	}
	e.wantState(b, chunkSuspect, where+": after the failed Put (no event fires)")
	e.wantObject(false, where+": after the failed Put")

	mark = e.st.mark()
	if err := b.Sync(e.ctx); err != nil {
		t.Fatalf("%s: second Sync = %v, want nil: the Put no longer fails", where, err)
	}
	e.wantPutNoHead(e.st.since(mark), where+": the second Sync")
	e.wantObject(true, where+": after the second Sync")
	e.wantState(b, chunkKnown, where+": after the repairing Put")
	e.wantRead(b, orig, cr30Chunk(), where+": read of the original file after the repair")
}

// TestWithVerificationOffAnUploadReplacesTheCachedCorruptBytes is #150's
// done-when (ADR 0040 section 3, section 5, section 10 item 5): with
// verification off, a read caches the corrupt bytes and fires nothing; a write
// of the right bytes whose Head misses makes a Put, after which the object, the
// cache entry and a read on the same mount all hold the right bytes, and the
// hash is Known.
func TestWithVerificationOffAnUploadReplacesTheCachedCorruptBytes(t *testing.T) {
	const where = "ADR 0040 section 3: #150's done-when"
	e := cr30Setup(t)
	e.st.armHeadNotFound(cr30Key())
	v := e.mount(true, where+", mount V")
	h := e.lookup(v, cr30Victim, where)

	e.wantRead(v, h, cr30Bad(), where+": unverified read of the corrupt chunk")
	if got, ok := v.cache.get(cr30Hash()); !ok || !bytes.Equal(got, cr30Bad()) {
		t.Fatalf("%s: cache.get(H) after the unverified read = (%d bytes, %v), want the corrupt bytes (ADR 0040 "+
			"section 2: verification off caches via put)", where, len(got), ok)
	}
	e.wantState(v, chunkUnknown, where+": after the unverified read (no event fires)")

	mark := e.st.mark()
	mustWrite(t, v, h, 0, cr30Chunk())
	if err := v.Sync(e.ctx); err != nil {
		t.Fatalf("%s: Sync = %v, want nil", where, err)
	}
	calls := e.st.since(mark)
	putOK := false
	for _, p := range cr30Of(calls, "Put") {
		if p.err == nil {
			putOK = true
		}
	}
	if !putOK {
		t.Errorf("%s: no successful Put of %q, want one: the Head answered not found (ADR 0040 section 2 step 4); "+
			"calls: %v", where, cr30Key(), calls)
	}
	e.wantObject(true, where+": after the Sync")
	if got, ok := v.cache.get(cr30Hash()); !ok || !bytes.Equal(got, cr30Chunk()) {
		t.Errorf("%s: cache.get(H) after the upload = (%d bytes, present %v, corrupt %v), want the uploaded bytes: "+
			"an upload replaces the cached copy (ADR 0040 section 3)", where, len(got), ok, bytes.Equal(got, cr30Bad()))
	}
	e.wantRead(v, h, cr30Chunk(), where+": read on V after the upload")
	e.wantState(v, chunkKnown, where+": after the upload (Stored)")
}

// TestWithVerificationOffAHeadThatFindsTheObjectSkipsTheUpload pins ADR 0040
// section 5's documented limit (section 10 item 6): with verification off and
// a Head that finds the corrupt object, a write of the right bytes makes one
// Head and no Put, the object stays corrupt, a read on the same mount still
// returns the corrupt bytes, and the hash is Known.
func TestWithVerificationOffAHeadThatFindsTheObjectSkipsTheUpload(t *testing.T) {
	const where = "ADR 0040 section 5: verification off, Head finds the object"
	e := cr30Setup(t)
	v := e.mount(true, where+", mount V")
	h := e.lookup(v, cr30Victim, where)
	e.wantRead(v, h, cr30Bad(), where+": unverified read of the corrupt chunk")

	mark := e.st.mark()
	e.writeNew(v, "copy.bin")
	if err := v.Sync(e.ctx); err != nil {
		t.Fatalf("%s: Sync = %v, want nil", where, err)
	}
	e.wantHeadNoPut(e.st.since(mark), where+": the write and Sync")
	e.wantObject(false, where+": after the Sync")
	e.wantRead(v, h, cr30Bad(), where+": read of the original file on V after the skipped upload")
	e.wantState(v, chunkKnown, where+": after the Head found the object (HeadFound)")
}

// cr30Result is what the writing goroutine of the race test reports.
type cr30Result struct {
	stage string
	err   error
}

// TestAFailedReadDuringTheHeadMakesTheWriteUpload pins ADR 0040 section 6's
// first bullet (section 2 step 4, section 10 item 9): on a mount that has not
// read the corrupt chunk, a fetch that fails verification while a write's Head
// of the key is in flight makes the hash Suspect, so HeadFound leaves it
// Suspect and the write uploads once the Head returns.
//
// It is deterministic without sleeping: the store holds the Head on a channel
// and signals when it is entered; the read runs while it is held.
func TestAFailedReadDuringTheHeadMakesTheWriteUpload(t *testing.T) {
	const where = "ADR 0040 section 6: a verification failure while the Head is in flight"
	e := cr30Setup(t)
	b := e.mount(false, where+", mount B")
	orig := e.lookup(b, cr30Victim, where)
	e.st.armHoldHead(t, cr30Key())
	entered := e.st.headEntered

	mark := e.st.mark()
	done := make(chan cr30Result, 1)
	go func() {
		h, _, err := b.Create(e.ctx, testCaller, b.Root(), "copy.bin", vfs.SetAttr{}, true)
		if err != nil {
			done <- cr30Result{"Create", err}
			return
		}
		n, _, err := b.Write(e.ctx, testCaller, h, 0, cr30Chunk(), vfs.Unstable)
		if err != nil {
			done <- cr30Result{"Write", err}
			return
		}
		if int(n) != len(cr30Chunk()) {
			done <- cr30Result{"Write", fmt.Errorf("short write: %d of %d", n, len(cr30Chunk()))}
			return
		}
		done <- cr30Result{"Sync", b.Sync(e.ctx)}
	}()

	timer := time.NewTimer(cr30Bound)
	defer timer.Stop()
	select {
	case <-entered:
	case r := <-done:
		t.Fatalf("%s: the write finished (%s: %v) without making a Head of %q, want one: the hash is Unknown on B; "+
			"calls: %v", where, r.stage, r.err, cr30Key(), e.st.since(mark))
	case <-timer.C:
		t.Fatalf("%s: no Head of %q within %v; calls: %v", where, cr30Key(), cr30Bound, e.st.since(mark))
	}

	type readR struct {
		n   int
		err error
	}
	readDone := make(chan readR, 1)
	go func() {
		got, err := cr30ReadFile(e.ctx, b, orig)
		readDone <- readR{len(got), err}
	}()
	select {
	case r := <-readDone:
		if !errors.Is(r.err, vfs.ErrIO) {
			t.Fatalf("%s: Read of the original file while the Head is held = (%d bytes, %v), want vfs.ErrIO",
				where, r.n, r.err)
		}
	case <-timer.C:
		t.Fatalf("%s: Read of the original file did not return within %v while the Head was held; a read must not "+
			"wait for a write's store calls (ADR 0040 section 6)", where, cr30Bound)
	}
	e.wantState(b, chunkSuspect, where+": after the failed read, with the Head still held")

	e.st.release()
	select {
	case r := <-done:
		if r.err != nil {
			t.Fatalf("%s: %s = %v, want the Sync to succeed", where, r.stage, r.err)
		}
	case <-timer.C:
		t.Fatalf("%s: the write and Sync did not finish within %v after the Head was released", where, cr30Bound)
	}

	calls := e.st.since(mark)
	headAt, putAfter := -1, false
	for i, c := range calls {
		if c.key != cr30Key() {
			continue
		}
		if c.op == "Head" && headAt < 0 {
			headAt = i
		}
		if c.op == "Put" && headAt >= 0 && i > headAt && c.err == nil {
			putAfter = true
		}
	}
	if headAt < 0 || calls[headAt].err != nil {
		t.Errorf("%s: want the held Head of %q to have succeeded; calls: %v", where, cr30Key(), calls)
	}
	if !putAfter {
		t.Errorf("%s: no successful Put of %q after the Head, want one: HeadFound from Suspect stays Suspect, so the "+
			"write uploads (ADR 0040 section 2 step 4); calls: %v", where, cr30Key(), calls)
	}
	e.wantObject(true, where+": after the Sync")
	e.wantState(b, chunkKnown, where+": after the repairing Put")
}
