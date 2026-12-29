package blobfs

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"hash/fnv"
	"log/slog"
	"os"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"strata/internal/fsm"
	"strata/internal/policy"
	"strata/internal/store"
	"strata/internal/vfs"
)

// Config configures a blobfs mount.
type Config struct {
	// Store is the bucket holding the entire filesystem: content-addressed
	// chunks under one key prefix, the namespace under others.
	Store store.Store

	ChunkSize  uint32
	CacheBytes int64

	// CommitInterval is how often the committer commits the namespace. Zero
	// selects the default, 5 s; a positive value is used as given, however
	// small. New refuses a negative one, since no ticker runs at it, so every
	// FS it returns has a positive interval (ADR 0009 §1, §2).
	CommitInterval time.Duration

	// OwnerUID and OwnerGID own the root directory of a freshly created
	// filesystem.
	OwnerUID, OwnerGID uint32

	// ReadOnly makes the mount read-only all the way down to the bucket. New
	// refuses a bucket that holds no filesystem rather than create one there,
	// and puts Store behind store.ReadOnly, so that nothing the FS does writes
	// to it. Every method that would change the filesystem answers
	// vfs.ErrROFS, Access grants no modify, extend or delete, Run starts no
	// committer, and Sync and Commit, with nothing to commit, return nil
	// (ADR 0011).
	ReadOnly bool

	// SkipChunkVerification stops fetched chunks from being checked against
	// the hash that names them. Verification is on unless this is set: the
	// negative sense is deliberate, so that the zero value is the safe one
	// for every caller that never thinks about it.
	SkipChunkVerification bool

	// SnapshotRetention is how many superseded namespace snapshots to keep.
	// Zero selects the default; a negative value disables pruning entirely.
	SnapshotRetention int

	// MaxDirtyBytes bounds the memory held by unflushed writes across all open
	// files, measured as the capacity of their buffers rather than the count of
	// logically dirty bytes (see the accounting rule below). Zero selects the
	// default (256 MiB); a negative value disables backpressure and lets the
	// buffer grow without limit.
	MaxDirtyBytes int64

	// AllowUnconditionalRoot lets a commit write the root pointer without a
	// condition when the store answers its compare-and-swap with
	// store.ErrUnsupported (HTTP 501). Left false, such a commit fails and writes
	// nothing more: the mount stays writable, and its next commit tries the swap
	// again. An unconditional write cannot detect a second mount of the bucket and
	// overwrites that mount's commits unseen, so set this only where exactly one
	// mount writes the bucket (ADR 0021).
	AllowUnconditionalRoot bool

	Log *slog.Logger
}

// FS is an S3-backed filesystem implementing vfs.FS.
type FS struct {
	store store.Store
	log   *slog.Logger

	chunkSize      uint32
	commitInterval time.Duration
	ownerUID       uint32
	ownerGID       uint32
	skipVerify     bool

	// allowUnconditionalRoot is Config.AllowUnconditionalRoot. New sets it
	// before the first store call and nothing writes it afterwards, so it is
	// read without a lock, and only by fallbackAllowed (ADR 0021 §2, §5).
	allowUnconditionalRoot bool

	// maxFileSize is the largest size a regular file may reach, maxFileChunks
	// times the chunk size the mount adopted (ADR 0007 §1). New sets it once
	// the filesystem is loaded and nothing else writes it, so it is read
	// without a lock; a test may set it after New and before first use to
	// stand for a build with another limit (ADR 0007 §7).
	maxFileSize uint64

	// perm decides what a caller may do (ADR 0014 §6). Every check of what a
	// caller may do goes through it, at stage D in the hold each method has,
	// Access's included, which asks it through policy.AccessBits (ADR 0027
	// §7). New sets it to policy.Unix() and nothing else writes it, so it is
	// read without a lock; a test may replace it after New returns and before
	// first use (ADR 0014 §6, Assumption 22).
	//
	// Write asks it twice: at stage D, before the budget's wait, so a caller
	// it refuses never waits, and again in bufferWrite's hold of mu for
	// writing, after every wait, where that answer is the one that counts (ADR
	// 0032 §2). truncate likewise asks twice (ADR 0024 §2).
	perm policy.Policy

	// commitMu serialises commits: Sync holds it from after its first pass until
	// it returns, so one commit of this mount is in flight at a time, and a Sync
	// queued behind it finds the namespace dirty exactly when a change was made
	// since that commit's seal. Taken holding no other lock; initEmpty's commit
	// does not take it, since nothing runs beside it (ADR 0023 §2, §4).
	commitMu sync.Mutex

	// commitGate orders size changes against commits, so that a commit holds a
	// truncate whole or not at all (ADR 0012 §1, Rule D; §2). truncate holds it
	// for reading, from after the checks it makes before getOpen until it
	// returns. Sync holds it for writing from the end of its first pass until
	// the seal, across its settle pass and the seal's copy of the namespace:
	// its commit phase, which ends before the encode and any of the commit's
	// own store calls (ADR 0023 §2; ADR 0060 §4). Nothing else takes it.
	// truncate takes it holding no other lock, and Sync holding commitMu alone,
	// and neither reaches the other while holding it: truncate never flushes or
	// syncs, and Sync never truncates (§5).
	commitGate sync.RWMutex

	// encodeSnap encodes a sealed snapshot. Nil means encodeSnapshot. Only a test
	// sets it, after New returns and before the FS is shared (ADR 0060 §6).
	//
	// Spec: docs/adr/0060-a-commit-copies-the-namespace-under-the-lock-and-encodes-the-copy-outside-it.md §6
	encodeSnap func(*snapshot) ([]byte, error)

	// mu guards the namespace: the inode table, the allocator, the epoch, the
	// dirty flags and the change count.
	//
	// Lock ordering is commitMu, then the commit gate, then openFile.mu, then
	// mu. Nothing may acquire commitMu while holding any of the others, nothing
	// may acquire the commit gate while holding an openFile.mu or mu, and
	// nothing may acquire an openFile.mu while holding mu, which is why
	// committing flushes file data before taking mu rather than underneath it
	// (ADR 0003 §3, ADR 0012 §5, ADR 0023 §4). A commit holds mu only for its
	// seal and its apply, and makes its own store calls, the snapshot Put, the
	// swap, the probe and the reclaim or fallback, holding neither mu nor the
	// gate (ADR 0023 §1).
	//
	// The budget's mutex is a leaf: it may be taken while holding any of the
	// others, but no other lock may be acquired while it is held, and nothing
	// may wait on its condition variable while holding any of the others
	// (ADR 0003 §3). Write's wait for the budget therefore happens before it
	// takes any of them.
	mu         sync.RWMutex
	inodes     map[uint64]*inode
	nextIno    uint64
	epoch      uint64
	fsid       uint64
	rootETag   string
	dirty      bool
	lastCommit time.Time

	// changes counts the changes made to the namespace: every write of dirty =
	// true advances it, through markDirty, in the same hold of mu. A commit
	// copies it at its seal and, on success, clears dirty only if it is
	// unchanged since (ADR 0023 §3). Under mu, like dirty.
	changes uint64

	// mode is the mount mode. It is read without a lock, by mutable() ahead of
	// every change and by Sync at the top of a commit, so it is an fsm.Atomic
	// rather than guarded by mu. Every Fire on it is made holding mu for
	// writing and commitMu: Diverge in resolveRoot, called from Sync or
	// commitSealed, or from initEmpty before the FS is shared; Close in Close.
	// Diverge only narrows and is caused by the store's answer, and Close only
	// narrows and is caused by no caller, so neither needs a policy (ADR 0018
	// §5). New makes it and nothing reassigns it (ADR 0014 §7; ADR 0022 §2;
	// ADR 0023 §5; ADR 0033 §5, §7).
	mode *fsm.Atomic[mountMode, mountEvent]

	// rootKnowledge is whether rootETag is known to be the current ETag of the
	// root pointer that names rootSnapshot. Every Fire is made in commitSealed
	// or resolveRoot holding mu for writing, from Sync, which holds commitMu,
	// or before the FS is shared, from initEmpty; Sync reads its state holding
	// mu for reading at the top of a commit. No policy's request and no gate
	// reads it, and every transition is caused by a store's answer, so no
	// transition asks a policy (ADR 0018 §5; ADR 0022 §6; ADR 0023 §5). New
	// makes it and nothing reassigns it.
	rootKnowledge *fsm.Machine[rootState, rootEvent]
	// rootSnapshot is the snapshot key the root pointer named when rootETag was
	// last set: by loadOrInit, by a commit's success path, or by resolveRoot.
	// "" means no root, as "" does in rootETag.
	rootSnapshot string
	// doubtKey is the snapshot key of the attempt whose write of the root
	// pointer left the root in doubt, while rootKnowledge is InDoubt; ""
	// otherwise.
	doubtKey string

	// retention is how many namespace snapshots to keep behind the current
	// one; pruning guards against a busy mount filling the bucket.
	retention int
	pruning   bool

	// open holds buffered writes per inode. An entry enters only through
	// getOpen and leaves only through dropOpen as its inode leaves the table,
	// and an inode with no entry has no dirty buffers or pending trims, which
	// is what lets Read take its view under mu alone for such a file (ADR 0005
	// §3, invariants 2 and 3).
	open map[uint64]*openFile

	// budget counts the buffer capacity held across open and holds writers
	// back once it reaches Config.MaxDirtyBytes (ADR 0003). Every FS has one;
	// with backpressure disabled it still counts, so DirtyBytes stays
	// meaningful.
	budget *budget

	// cache keeps its own copies of the chunks it holds (ADR 0004), so no
	// dirty buffer is ever shared with it. New sets it once and nothing
	// reassigns it.
	cache    *chunkCache
	writerID string

	// chunkKnowledge holds one state per chunk hash, a keyed machine over
	// chunkStates: a hash absent from it is Unknown. It lets a rewrite of
	// identical content cost nothing, and makes a hash whose fetch failed
	// verification or found no object upload again. Only fireChunk writes it.
	// knownMu is a leaf lock: nothing else is acquired, no store call is made
	// and nothing is logged while it is held (ADR 0040 §4).
	knownMu        sync.Mutex
	chunkKnowledge map[string]chunkState

	// writeVerf lets clients detect that the server restarted and that
	// unstable writes must be replayed. It is regenerated every boot.
	writeVerf [8]byte
}

// openFile buffers not-yet-uploaded chunks for one inode.
type openFile struct {
	mu    sync.Mutex
	dirty map[uint64][]byte // chunk index -> full chunk contents
	// pendingTrim holds, by chunk index, the length a truncate cut a stored
	// chunk to. truncate cannot fetch the chunk under the namespace lock, so
	// the next flush applies the trim, and until then Read and bufferWrite
	// honour it: the index holds the chunk's first to bytes, then zeros (ADR
	// 0006 §1, §2). It is never buffered and never charged. An index is never
	// both here and in dirty (I1), and a file has at most one entry (I4). It
	// may be nil after a reset; only truncate inserts, and it allocates first.
	pendingTrim map[uint64]trimReq

	// bytes is the sum of cap(v) over dirty, this file's share of FS.budget:
	// capacity rather than length, because a buffer is resident at its
	// capacity however little of it is written (ADR 0003 §2). It is atomic
	// rather than guarded by mu because removing the file from FS.open
	// releases it under FS.mu alone, where taking mu would invert the lock
	// order.
	bytes atomic.Int64

	// unsettled marks a file a truncate has cut into a stored chunk since its
	// last successful flush, so that a commit could name bytes the cut removed
	// (ADR 0012 §1, §3). Only truncate sets it and only a successful flush
	// clears it, so it outlives any write that grows the file meanwhile. It is
	// written only holding mu and FS.mu for writing, so it may be read holding
	// either.
	unsettled bool
}

const defaultChunkSize = 1 << 20

// MinChunkSize is the least chunk size, in bytes, that New accepts. cmd/strata
// refuses a smaller --chunk-size with it, so the number stands in one place
// (ADR 0008 §2).
const MinChunkSize = 4096

// maxFileChunks bounds a regular file's chunk list, and so its size: a hole
// costs an entry like any stored chunk, so a size, not the data behind it,
// is what sets the list's length (ADR 0007 §1, §2).
const maxFileChunks = 1 << 20

// defaultSnapshotRetention keeps a short rollback window without letting the
// bucket grow without bound.
const defaultSnapshotRetention = 10

// defaultMaxDirtyBytes is the budget for buffered writes when Config leaves
// MaxDirtyBytes zero (ADR 0003 §1).
const defaultMaxDirtyBytes = 256 << 20

// FS implements the full mountable filesystem contract.
var _ vfs.FS = (*FS)(nil)

// New opens the filesystem in the bucket. A writable New creates one only in a
// bucket that holds no object at all, and refuses one that holds no root
// pointer but holds anything else, writing nothing (ADR 0039 §1). A read-only
// New refuses such a bucket (ADR 0011 §2).
//
// TLA+: docs/tla/CommitProtocol.tla Init, Crash
func New(ctx context.Context, cfg Config) (*FS, error) {
	if cfg.Store == nil {
		return nil, errors.New("blobfs: a store is required")
	}
	if cfg.ChunkSize == 0 {
		cfg.ChunkSize = defaultChunkSize
	}
	if cfg.ChunkSize < MinChunkSize {
		return nil, fmt.Errorf("blobfs: chunk size %d is too small", cfg.ChunkSize)
	}
	// Refused here, ahead of any call on the store, so that a Config Run could
	// not honour reads and writes nothing in the bucket and builds no FS (ADR
	// 0009 §2).
	if cfg.CommitInterval < 0 {
		return nil, fmt.Errorf("blobfs: commit interval %v is negative", cfg.CommitInterval)
	}
	if cfg.CommitInterval == 0 {
		cfg.CommitInterval = 5 * time.Second
	}
	if cfg.Log == nil {
		cfg.Log = slog.Default()
	}
	// Only zero is replaced: a negative limit, which disables waiting, reaches
	// the budget as it is, so limit() reports what the embedder asked for
	// (ADR 0003 §1).
	if cfg.MaxDirtyBytes == 0 {
		cfg.MaxDirtyBytes = defaultMaxDirtyBytes
	}
	switch {
	case cfg.SnapshotRetention == 0:
		cfg.SnapshotRetention = defaultSnapshotRetention
	case cfg.SnapshotRetention < 0:
		cfg.SnapshotRetention = 0 // keep everything
	}

	// A read-only FS reaches its bucket only through the wrapper, so the
	// refusal sits below every write path, present or future, rather than
	// resting on each one checking the mode. Building it calls nothing on the
	// store, so the checks above still come first (ADR 0011 §3, ADR 0009 §2).
	st := cfg.Store
	if cfg.ReadOnly {
		st = store.ReadOnly{Store: cfg.Store}
	}

	// The mode and the root knowledge are made before loadOrInit, since
	// initEmpty's commit can fire on either, and making them calls nothing on
	// the store (ADR 0014 §7; ADR 0022 §2).
	initial := mountWritable
	if cfg.ReadOnly {
		initial = mountReadOnly
	}

	host, _ := os.Hostname()
	f := &FS{
		store:          st,
		log:            cfg.Log,
		chunkSize:      cfg.ChunkSize,
		commitInterval: cfg.CommitInterval,
		ownerUID:       cfg.OwnerUID,
		ownerGID:       cfg.OwnerGID,
		skipVerify:     cfg.SkipChunkVerification,
		perm:           policy.Unix(),
		mode:           fsm.NewAtomic(mountModes, initial),
		rootKnowledge:  fsm.NewMachine(rootStates, rootKnown),
		retention:      cfg.SnapshotRetention,
		open:           make(map[uint64]*openFile),
		budget:         newBudget(cfg.MaxDirtyBytes, cfg.Log),
		cache:          newChunkCache(cfg.CacheBytes),
		chunkKnowledge: make(map[string]chunkState),
		writerID:       fmt.Sprintf("%s/%d", host, os.Getpid()),
	}
	rand.Read(f.writeVerf[:])
	// Set before loadOrInit, since initEmpty's commit already asks for it
	// (ADR 0021 §2).
	f.allowUnconditionalRoot = cfg.AllowUnconditionalRoot

	if err := f.loadOrInit(ctx); err != nil {
		return nil, err
	}

	// The limit follows the chunk size loadOrInit adopted, not the one
	// configured, and cannot overflow: the chunk size is a uint32 (ADR 0007
	// §1).
	f.maxFileSize = uint64(f.chunkSize) * maxFileChunks

	// A build that allowed more may have left larger files. They stay
	// mounted, but a deployment should learn of them now rather than when a
	// write past the limit fails or a copy through a client comes out short
	// (ADR 0007 §6).
	var (
		over    int
		largest uint64
	)
	f.mu.RLock()
	for _, n := range f.inodes {
		if n.isFile() && n.Size > f.maxFileSize {
			over++
			if n.Size > largest {
				largest = n.Size
			}
		}
	}
	f.mu.RUnlock()
	if over > 0 {
		f.log.Warn("files larger than the maximum file size",
			"count", over, "largest", largest, "max_file_size", f.maxFileSize)
	}
	return f, nil
}

// Run drives background commits until ctx is cancelled, and then returns
// without a commit of its own: the final commit is Close's (ADR 0033 §5).
func (f *FS) Run(ctx context.Context) {
	if f.mode.State() == mountReadOnly {
		<-ctx.Done()
		return
	}
	f.committer(ctx)
}

// WriteVerf returns the per-boot write verifier reported in WRITE and COMMIT.
func (f *FS) WriteVerf() [8]byte { return f.writeVerf }

// Stats reports counters for the status line.
func (f *FS) Stats() (epoch uint64, inodes int, cacheHits, cacheMisses, cacheBytes int64) {
	f.mu.RLock()
	epoch, inodes = f.epoch, len(f.inodes)
	f.mu.RUnlock()
	h, m, b := f.cache.stats()
	return epoch, inodes, h, m, b
}

// DirtyBytes reports the memory currently held by unflushed writes across all
// open files: the sum of cap(b) over every buffered chunk b, which is what is
// resident, not the count of logically dirty bytes. A file with one byte
// written into each of three chunk indices reports three chunk sizes. It is
// safe for concurrent use.
func (f *FS) DirtyBytes() int64 { return f.budget.used() }

// MaxFileSize returns the largest size a regular file may reach (ADR 0007
// §1, §3). It takes no lock, since New fixes the value before the FS is
// shared (§4, §7).
func (f *FS) MaxFileSize() uint64 { return f.maxFileSize }

// ---- handles ----

// Root returns the handle of the root directory.
func (f *FS) Root() vfs.Handle {
	f.mu.RLock()
	defer f.mu.RUnlock()
	return encodeHandle(rootInodeID, f.inodes[rootInodeID].Gen)
}

// encodeHandle packs an inode number and generation into a 16-byte handle. The
// generation makes a handle to a deleted-and-recreated inode report ESTALE
// instead of silently addressing a different file.
func encodeHandle(id, gen uint64) vfs.Handle {
	h := make([]byte, 16)
	binary.BigEndian.PutUint64(h[0:8], id)
	binary.BigEndian.PutUint64(h[8:16], gen)
	return h
}

func decodeHandle(h vfs.Handle) (id, gen uint64, ok bool) {
	if len(h) != 16 {
		return 0, 0, false
	}
	return binary.BigEndian.Uint64(h[0:8]), binary.BigEndian.Uint64(h[8:16]), true
}

// resolve looks up the inode a handle names. Callers must hold at least RLock.
func (f *FS) resolve(h vfs.Handle) (*inode, error) {
	id, gen, ok := decodeHandle(h)
	if !ok {
		return nil, vfs.ErrBadHandle
	}
	n, ok := f.inodes[id]
	if !ok || n.Gen != gen {
		return nil, vfs.ErrStale
	}
	return n, nil
}

// ---- permissions ----

// objectOf is the part of n a policy reads (ADR 0014 §6). Caller must hold mu
// for reading or writing.
func objectOf(n *inode) policy.Object {
	return policy.Object{Type: n.Type, Mode: n.Mode, UID: n.UID, GID: n.GID}
}

// checkPerm asks f.perm whether c may do op to n, for a request that sets no
// field but those three, and returns its refusal unchanged (ADR 0014 §6).
// Caller must hold mu for reading or writing.
func (f *FS) checkPerm(op policy.Op, c vfs.Caller, n *inode) error {
	return f.perm.Check(policy.Request{Op: op, Caller: c, Object: objectOf(n)})
}

// setAttrRequests asks f.perm about every attribute sa sets, in ADR 0024 §2's
// order as ADR 0031 §4 amends it, and returns the first refusal unchanged,
// asking nothing after it. The times are one OpSetTimes, last, since whether
// one time may be set depends on what the call does with the other; it is
// marked Touch exactly when both are set to the server's time.
// Every request reads n as it stands, since nothing is applied until all of
// them are allowed. Caller must hold mu for reading or writing.
func (f *FS) setAttrRequests(c vfs.Caller, n *inode, sa vfs.SetAttr) error {
	o := objectOf(n)
	ask := func(r policy.Request) error {
		r.Caller, r.Object = c, o
		return f.perm.Check(r)
	}
	if sa.Size != nil {
		if err := ask(policy.Request{Op: policy.OpTruncate}); err != nil {
			return err
		}
	}
	if sa.Mode != nil {
		if err := ask(policy.Request{Op: policy.OpChmod}); err != nil {
			return err
		}
	}
	if sa.UID != nil {
		if err := ask(policy.Request{Op: policy.OpChown, UID: *sa.UID}); err != nil {
			return err
		}
	}
	if sa.GID != nil {
		if err := ask(policy.Request{Op: policy.OpChgrp, GID: *sa.GID}); err != nil {
			return err
		}
	}
	if sa.ATime.How != vfs.DontChange || sa.MTime.How != vfs.DontChange {
		touch := sa.ATime.How == vfs.SetToServerTime && sa.MTime.How == vfs.SetToServerTime
		if err := ask(policy.Request{Op: policy.OpSetTimes, Touch: touch}); err != nil {
			return err
		}
	}
	return nil
}

// checkGuard answers vfs.ErrNotSync if sa.Guard is set and n's ctime is not
// *sa.Guard, and nil otherwise. It is a precondition, not a policy: its
// verdict reads nothing of the caller or the mount (ADR 0030 §8). Caller must
// hold mu, and must call it after setAttrRequests has allowed every request
// and before applying anything, in the hold that applies sa (ADR 0030 §2, §3).
func checkGuard(n *inode, sa vfs.SetAttr) error {
	if sa.Guard != nil && !n.ctime().Equal(*sa.Guard) {
		return vfs.ErrNotSync
	}
	return nil
}

// applySetAttr applies every attribute of sa but the size to n, and reports
// whether it applied any. A given mtime is applied after the size change's
// touchM, so it wins over it (ADR 0024 §2). A time set to the server's is
// now, the hold's one reading of the clock, which also gives the ctime, so it
// is never earlier than the change itself (ADR 0031 §3). Caller must hold mu
// for writing, and must have had every request allowed in the same hold.
func applySetAttr(n *inode, sa vfs.SetAttr, now time.Time) bool {
	applied := false
	if sa.Mode != nil {
		n.Mode = *sa.Mode & 0o7777
		n.touchC(now)
		applied = true
	}
	if sa.UID != nil {
		n.UID = *sa.UID
		n.touchC(now)
		applied = true
	}
	if sa.GID != nil {
		n.GID = *sa.GID
		n.touchC(now)
		applied = true
	}
	if ns, ok := setTimeNS(sa.ATime, now); ok {
		n.ATimeNS = ns
		n.touchC(now)
		applied = true
	}
	if ns, ok := setTimeNS(sa.MTime, now); ok {
		n.MTimeNS = ns
		n.touchC(now)
		applied = true
	}
	return applied
}

// setTimeNS returns the time st sets, in nanoseconds since the epoch, and
// whether it sets one: its Time for SetToClientTime, now for SetToServerTime,
// and nothing for DontChange. SetAttr has refused any other How before this.
func setTimeNS(st vfs.SetTime, now time.Time) (int64, bool) {
	switch st.How {
	case vfs.SetToClientTime:
		return st.Time.UnixNano(), true
	case vfs.SetToServerTime:
		return now.UnixNano(), true
	}
	return 0, false
}

// validTimeHow reports whether how is one of vfs.TimeHow's three values.
func validTimeHow(how vfs.TimeHow) bool {
	switch how {
	case vfs.DontChange, vfs.SetToServerTime, vfs.SetToClientTime:
		return true
	}
	return false
}

// mutable reports whether the mount accepts changes at all, from the mode
// alone: nil for Writable, vfs.ErrROFS for ReadOnly, vfs.ErrStale for
// Diverged and vfs.ErrJukebox for Closed, since only a call still running
// after the final commit meets a closed mount, and its reply is never written.
// Any other value answers vfs.ErrServerFault, so a state added later is
// refused until its ADR maps it (ADR 0014 §7).
//
// Spec: docs/adr/0033-a-clean-shutdown-answers-no-call-after-its-final-commit.md §5
//
// TLA+: docs/tla/CommitProtocol.tla Mutate
func (f *FS) mutable() error {
	switch f.mode.State() {
	case mountWritable:
		return nil
	case mountReadOnly:
		return vfs.ErrROFS
	case mountDiverged:
		return vfs.ErrStale
	case mountClosed:
		return vfs.ErrJukebox
	default:
		return vfs.ErrServerFault
	}
}

const maxNameLen = 255

func validName(name string) error {
	switch {
	case name == "" || name == "." || name == "..":
		return vfs.ErrInval
	case len(name) > maxNameLen:
		return vfs.ErrNameTooLong
	case strings.ContainsAny(name, "/\x00"):
		return vfs.ErrInval
	}
	return nil
}

// validNewName checks a name that a call is about to add to a directory. On
// top of validName it refuses one that is not valid UTF-8: a snapshot is JSON,
// whose encoder replaces each invalid byte with U+FFFD, so a commit would
// store another name without an error. utf8.ValidString is exactly the
// encoder's own test. A genuine U+FFFD is valid and allowed.
//
// validName alone serves names that a call only looks for.
//
// Spec: docs/adr/0047-a-name-that-is-not-valid-utf-8-is-refused.md §1, §3, §4
func validNewName(name string) error {
	if err := validName(name); err != nil {
		return err
	}
	if !utf8.ValidString(name) {
		return vfs.ErrInval
	}
	return nil
}

// ---- attribute operations ----

func (f *FS) GetAttr(ctx context.Context, h vfs.Handle) (vfs.Attr, error) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	n, err := f.resolve(h)
	if err != nil {
		return vfs.Attr{}, err
	}
	return n.attr(f.fsid), nil
}

// SetAttr applies every attribute sa sets or none of them: it asks f.perm
// about each before it applies any, so a refused call leaves the inode,
// FS.dirty and FS.changes as they were, and one that returns nil has applied
// all of sa in one hold of mu for writing (ADR 0024 §2). A call that sets
// nothing marks nothing (ADR 0024 §1).
//
// A set sa.Guard is compared with the inode's ctime in that same hold, after
// every request is allowed and before anything is applied, so no change can
// land between the comparison and the change; a mismatch returns
// vfs.ErrNotSync having applied and marked nothing (ADR 0030 §2).
//
// A time whose How is out of range fails with vfs.ErrInval right after the
// mount's own refusal: before the size limit, any lock, the resolve, every
// request and the guard, since it reads the argument alone (ADR 0031 §4). A
// time set to the server's is the clock as read in the hold that applies sa,
// the same reading as the ctime that hold gives, and is read nowhere else
// (ADR 0031 §3).
//
// A call that applies at least one attribute also clears any verifier
// CreateExclusive stored with the object, in the hold that applies it; one
// that applies nothing clears nothing (ADR 0041 §3).
//
// TLA+: docs/tla/CommitProtocol.tla Mutate
// TLA+: docs/tla/NfsDurability.tla Apply
func (f *FS) SetAttr(ctx context.Context, c vfs.Caller, h vfs.Handle, sa vfs.SetAttr) (vfs.Attr, error) {
	if err := f.mutable(); err != nil {
		return vfs.Attr{}, err
	}
	if !validTimeHow(sa.ATime.How) || !validTimeHow(sa.MTime.How) {
		return vfs.Attr{}, vfs.ErrInval
	}

	// A size change touches file data and therefore needs the commit gate and
	// the per-file lock taken before the namespace lock, so truncate applies
	// it and the rest of sa together.
	if sa.Size != nil {
		wrong := *sa.Size &^ 1 // PLANTED FAULT, to prove that the job mounttest fails. Reverted next
		sa.Size = &wrong
		return f.truncate(ctx, c, h, sa)
	}

	f.mu.Lock()
	defer f.mu.Unlock()
	n, err := f.resolve(h)
	if err != nil {
		return vfs.Attr{}, err
	}
	if err := f.setAttrRequests(c, n, sa); err != nil {
		return vfs.Attr{}, err
	}
	if err := checkGuard(n, sa); err != nil {
		return vfs.Attr{}, err
	}
	if applySetAttr(n, sa, time.Now()) {
		n.CreateVerf = ""
		f.markDirty()
	}
	return n.attr(f.fsid), nil
}

// Access answers through policy.AccessBits, which asks f.perm the requests the
// operations themselves make, and grants no bit that names a change unless
// mutable() allows one. It compares no mode and names no bit: which bits are
// changes is the policy's table, so a mount state added later is masked until
// mutable() answers nil for it. The resolve, the gate and the policy's answer
// are taken in one hold of mu for reading, which every Fire on the mode
// excludes, so the mask is of one instant. It changes nothing (ADR 0027 §4,
// §7).
func (f *FS) Access(ctx context.Context, c vfs.Caller, h vfs.Handle, want uint32) (uint32, error) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	n, err := f.resolve(h)
	if err != nil {
		return 0, err
	}
	return policy.AccessBits(f.perm, c, objectOf(n), want, f.mutable() == nil), nil
}

func (f *FS) Lookup(ctx context.Context, c vfs.Caller, dir vfs.Handle, name string) (vfs.Handle, vfs.Attr, error) {
	f.mu.RLock()
	defer f.mu.RUnlock()

	d, err := f.resolve(dir)
	if err != nil {
		return nil, vfs.Attr{}, err
	}
	if err := f.checkPerm(policy.OpLookup, c, d); err != nil {
		return nil, vfs.Attr{}, err
	}

	var target *inode
	switch name {
	case ".":
		target = d
	case "..":
		p := d.Parent
		if p == 0 {
			p = rootInodeID
		}
		target = f.inodes[p]
	default:
		id, ok := d.Entries[name]
		if !ok {
			return nil, vfs.Attr{}, vfs.ErrNoEnt
		}
		target = f.inodes[id]
	}
	if target == nil {
		return nil, vfs.Attr{}, vfs.ErrNoEnt
	}
	return encodeHandle(target.ID, target.Gen), target.attr(f.fsid), nil
}

func (f *FS) ReadLink(ctx context.Context, h vfs.Handle) (string, error) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	n, err := f.resolve(h)
	if err != nil {
		return "", err
	}
	if !n.isLink() {
		return "", vfs.ErrInval
	}
	return n.Target, nil
}

func (f *FS) FSStat(ctx context.Context, h vfs.Handle) (vfs.Stat, error) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	if _, err := f.resolve(h); err != nil {
		return vfs.Stat{}, err
	}
	var used uint64
	for _, n := range f.inodes {
		used += n.used()
	}
	// Object storage has no meaningful capacity, but clients and Finder insist
	// on a number. Report what is actually stored plus a large headroom so
	// nothing believes the volume is full.
	const headroom = 1 << 50 // 1 PiB
	return vfs.Stat{
		TotalBytes: used + headroom,
		FreeBytes:  headroom,
		AvailBytes: headroom,
		TotalFiles: uint64(len(f.inodes)) + 1<<30,
		FreeFiles:  1 << 30,
	}, nil
}

// ---- namespace mutation ----

// markDirty records a change to the namespace: it sets dirty and advances
// changes in one hold, so that a commit's success can tell whether anything
// changed since its seal (ADR 0023 §3). Caller must hold mu for writing.
//
// TLA+: docs/tla/CommitProtocol.tla Mutate
func (f *FS) markDirty() {
	f.dirty = true
	f.changes++
}

// allocInode creates a new inode owned by uid and gid. It takes the ids rather
// than the caller because createEntry decides them by policy before calling
// it (ADR 0028 §3). Caller must hold mu for writing.
func (f *FS) allocInode(t vfs.FileType, mode, uid, gid uint32, parent uint64) *inode {
	now := time.Now()
	n := &inode{
		ID:      f.nextIno,
		Gen:     uint64(now.UnixNano()),
		Type:    t,
		Mode:    mode & 0o7777,
		UID:     uid,
		GID:     gid,
		NLink:   1,
		Parent:  parent,
		ATimeNS: now.UnixNano(),
		MTimeNS: now.UnixNano(),
		CTimeNS: now.UnixNano(),
	}
	if t == vfs.TypeDir {
		n.Entries = map[string]uint64{}
		n.NLink = 2
	}
	f.nextIno++
	f.inodes[n.ID] = n
	f.markDirty()
	return n
}

// createEntry is the shared body of CREATE, MKDIR and SYMLINK. Holding mu for
// writing, it asks f.perm OpAddEntry on the directory and returns a refusal
// (ADR 0014 §6). Then, only if it is about to make an object, it asks OpChown
// if sa.UID is set and OpChgrp if sa.GID is set, in that order, before
// changing anything; each id is applied only on the policy's nil, and a
// refusal is not returned (ADR 0028 §2, §3).
//
// A set sa.Guard, which only SetAttr takes, is refused with vfs.ErrInval
// before mu is taken, after the mount, the name and Create's size are checked,
// so the call creates and changes nothing (ADR 0030 §2, §7).
//
// A non-nil verf, which only CreateExclusive passes, is an EXCLUSIVE create's
// verifier. Everything up to and including OpAddEntry is as without it. If
// name exists, the call returns the object only if it is a regular file
// holding that verifier, and changes nothing either way; otherwise it fails
// with vfs.ErrExist. A new file stores the verifier in the hold that makes it
// (ADR 0041 §2). A nil verf stores and compares none.
//
// TLA+: docs/tla/CommitProtocol.tla Mutate
// TLA+: docs/tla/NfsDurability.tla Apply
func (f *FS) createEntry(ctx context.Context, c vfs.Caller, dir vfs.Handle, name string, t vfs.FileType, sa vfs.SetAttr, target string, excl bool, verf *[8]byte) (vfs.Handle, vfs.Attr, error) {
	if err := f.mutable(); err != nil {
		return nil, vfs.Attr{}, err
	}
	// The verifier as ADR 0038 §1 stores it: sixteen lowercase hexadecimal
	// digits, the eight bytes in wire order.
	var cv string
	if verf != nil {
		cv = hex.EncodeToString(verf[:])
	}
	if err := validNewName(name); err != nil {
		return nil, vfs.Attr{}, err
	}
	// createEntry does not apply sa.Size, but Create applies it with a SetAttr
	// afterwards and ignores that call's error, so the file would be made and
	// the create answered success. Refusing here, before any lock or lookup,
	// creates nothing whether or not name exists. Directories and symlinks
	// have no chunk list (ADR 0007 §3, §4, Assumption 9; ADR 0077 §7).
	if t == vfs.TypeReg && sa.Size != nil && *sa.Size > f.maxFileSize {
		return nil, vfs.Attr{}, vfs.ErrFBig
	}
	// A guard means nothing to a creation; accepting and ignoring one would be
	// a guard silently skipped. It reads the argument alone, so it comes before
	// the directory is resolved or name looked up (ADR 0030 §7).
	if sa.Guard != nil {
		return nil, vfs.Attr{}, vfs.ErrInval
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	d, err := f.resolve(dir)
	if err != nil {
		return nil, vfs.Attr{}, err
	}
	if err := f.checkPerm(policy.OpAddEntry, c, d); err != nil {
		return nil, vfs.Attr{}, err
	}

	if existing, ok := d.Entries[name]; ok {
		if verf != nil {
			// Only a regular file that still holds this very verifier is the
			// file a retransmission made; "" never equals sixteen digits, so a
			// file with none, or any other object, is a conflict. A match
			// changes nothing (ADR 0041 §2).
			n := f.inodes[existing]
			if n != nil && n.isFile() && n.CreateVerf == cv {
				return encodeHandle(n.ID, n.Gen), n.attr(f.fsid), nil
			}
			return nil, vfs.Attr{}, vfs.ErrExist
		}
		if t == vfs.TypeReg && !excl {
			// Non-exclusive CREATE on an existing file is a plain open; NFS
			// expects success, with truncation handled by the size attribute.
			n := f.inodes[existing]
			if n == nil {
				return nil, vfs.Attr{}, vfs.ErrNoEnt
			}
			if n.isDir() {
				return nil, vfs.Attr{}, vfs.ErrExist
			}
			return encodeHandle(n.ID, n.Gen), n.attr(f.fsid), nil
		}
		return nil, vfs.Attr{}, vfs.ErrExist
	}

	mode := uint32(0o644)
	if t == vfs.TypeDir {
		mode = 0o755
	}
	if t == vfs.TypeLnk {
		mode = 0o777
	}
	if sa.Mode != nil {
		mode = *sa.Mode
	}

	// Both requests ask about the object as it would be made with no owner and
	// no group asked for, so neither verdict depends on the other's answer.
	// They come before allocInode, the call's first change, so that no answer
	// can leave an inode in the table with no entry naming it. A refusal of
	// either leaves that id the caller's and fails nothing (ADR 0028 §2, §3,
	// §4).
	obj := policy.Object{Type: t, Mode: mode & 0o7777, UID: c.UID, GID: c.GID}
	uid, gid := c.UID, c.GID
	if sa.UID != nil {
		r := policy.Request{Op: policy.OpChown, Caller: c, Object: obj, UID: *sa.UID}
		if f.perm.Check(r) == nil {
			uid = *sa.UID
		}
	}
	if sa.GID != nil {
		r := policy.Request{Op: policy.OpChgrp, Caller: c, Object: obj, GID: *sa.GID}
		if f.perm.Check(r) == nil {
			gid = *sa.GID
		}
	}

	n := f.allocInode(t, mode, uid, gid, d.ID)
	if t == vfs.TypeLnk {
		n.Target = target
		n.Size = uint64(len(target))
	}
	if verf != nil {
		n.CreateVerf = cv
	}

	d.Entries[name] = n.ID
	if t == vfs.TypeDir {
		d.NLink++
	}
	d.touchM(time.Now())
	f.markDirty()
	return encodeHandle(n.ID, n.Gen), n.attr(f.fsid), nil
}

func (f *FS) Create(ctx context.Context, c vfs.Caller, dir vfs.Handle, name string, sa vfs.SetAttr, excl bool) (vfs.Handle, vfs.Attr, error) {
	h, a, err := f.createEntry(ctx, c, dir, name, vfs.TypeReg, sa, "", excl, nil)
	if err != nil || sa.Size == nil {
		return h, a, err
	}
	// blobfs keeps the two steps, and a refused size is no error (ADR 0077 §7).
	if sized, err := f.SetAttr(ctx, c, h, vfs.SetAttr{Size: sa.Size}); err == nil {
		a = sized
	}
	return h, a, nil
}

// CreateExclusive is vfs.FS.CreateExclusive (ADR 0041 §1, §2).
//
// Spec: docs/adr/0041-an-exclusive-create-stores-its-verifier-with-the-file.md §1, §2
func (f *FS) CreateExclusive(ctx context.Context, c vfs.Caller, dir vfs.Handle, name string, verf [8]byte) (vfs.Handle, vfs.Attr, error) {
	return f.createEntry(ctx, c, dir, name, vfs.TypeReg, vfs.SetAttr{}, "", true, &verf)
}

func (f *FS) Mkdir(ctx context.Context, c vfs.Caller, dir vfs.Handle, name string, sa vfs.SetAttr) (vfs.Handle, vfs.Attr, error) {
	return f.createEntry(ctx, c, dir, name, vfs.TypeDir, sa, "", true, nil)
}

// Symlink is vfs.FS.Symlink. It checks its target before anything else, in
// this order: an empty target is ErrInval, a target longer than
// vfs.MaxSymlinkTarget bytes is ErrNameTooLong, and a target that is not
// valid UTF-8 is ErrInval. The length check comes first so that a target
// that is both too long and invalid is refused as too long.
//
// Spec: docs/adr/0047-a-name-that-is-not-valid-utf-8-is-refused.md §1, §4
// Spec: docs/adr/0052-a-symbolic-links-target-is-at-most-4096-bytes.md §1, §2, §3
func (f *FS) Symlink(ctx context.Context, c vfs.Caller, dir vfs.Handle, name, target string, sa vfs.SetAttr) (vfs.Handle, vfs.Attr, error) {
	switch {
	case target == "":
		return nil, vfs.Attr{}, vfs.ErrInval
	case len(target) > vfs.MaxSymlinkTarget:
		return nil, vfs.Attr{}, vfs.ErrNameTooLong
	case !utf8.ValidString(target):
		// A snapshot would store a target that is not valid UTF-8 as another
		// one (ADR 0047).
		return nil, vfs.Attr{}, vfs.ErrInval
	}
	return f.createEntry(ctx, c, dir, name, vfs.TypeLnk, sa, target, true, nil)
}

// unlink removes a name, requiring the target to be (or not be) a directory.
// A name whose entry names no inode is reported absent and changes nothing
// (ADR 0024 §3). The name is looked up before f.perm is asked, so that the
// request's Entry says which object the call would take out, and vfs.ErrNoEnt
// is still answered only after the request (ADR 0026 §2).
//
// TLA+: docs/tla/CommitProtocol.tla Mutate
// TLA+: docs/tla/NfsDurability.tla Apply
func (f *FS) unlink(ctx context.Context, c vfs.Caller, dir vfs.Handle, name string, wantDir bool) error {
	if err := f.mutable(); err != nil {
		return err
	}
	if err := validName(name); err != nil {
		return err
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	d, err := f.resolve(dir)
	if err != nil {
		return err
	}

	// A name that names no object describes no entry, and so leaves the row
	// to judge the directory alone (ADR 0026 §2).
	id, ok := d.Entries[name]
	var n *inode
	if ok {
		n = f.inodes[id]
	}
	r := policy.Request{Op: policy.OpRemoveEntry, Caller: c, Object: objectOf(d)}
	if n != nil {
		entry := objectOf(n)
		r.Entry = &entry
	}
	if err := f.perm.Check(r); err != nil {
		return err
	}

	if !ok {
		return vfs.ErrNoEnt
	}
	if n == nil {
		// The entry names an inode the table lacks. It is reported absent and
		// left as it is, as Rename leaves one, so that an error changes
		// nothing; a Rename onto the name replaces it (ADR 0024 §3; ADR 0017
		// §2).
		return vfs.ErrNoEnt
	}
	switch {
	case wantDir && !n.isDir():
		return vfs.ErrNotDir
	case !wantDir && n.isDir():
		return vfs.ErrIsDir
	case wantDir && len(n.Entries) > 0:
		return vfs.ErrNotEmpty
	}

	delete(d.Entries, name)
	d.touchM(time.Now())

	if relink(n, d, nil) {
		// The inode is gone from the namespace. Its chunks stay in the data
		// bucket: they are content-addressed and may be shared with other
		// files or other people's trees, so reclaiming them is a garbage
		// collection problem, handled separately and never inline.
		delete(f.inodes, id)
		f.dropOpen(id)
	}
	f.markDirty()
	return nil
}

// relink adjusts link counts as n's name moves from directory from to
// directory to, or leaves from when to is nil, and reports whether n has left
// the namespace (ADR 0017 §1, §2; ADR 0014 §8). A directory's only name is its
// entry in its parent, so a directory leaves with that name whatever its count
// says. Rmdir and Rename refuse a directory with entries, so what leaves takes
// nothing with it. Caller must hold mu for writing.
func relink(n, from, to *inode) (gone bool) {
	if to == nil {
		if n.isDir() {
			from.NLink--
			n.NLink = 0
			return true
		}
		if n.NLink > 0 {
			n.NLink--
		}
		return n.NLink == 0
	}
	if n.isDir() && from.ID != to.ID {
		from.NLink--
		to.NLink++
	}
	return false
}

// dropOpen removes id's buffered writes from f.open, first releasing their
// charge: nothing will flush them once the entry is gone, so a charge left
// behind would hold the budget up for good (ADR 0003 §2, site 5). Every
// removal from f.open goes through here. Caller must hold mu for writing. It
// takes no openFile.mu, which would invert the lock order, so it zeroes
// of.bytes without clearing of.dirty; Swap keeps the release exactly-once
// against a flush releasing the same file concurrently.
func (f *FS) dropOpen(id uint64) {
	if of := f.open[id]; of != nil {
		f.budget.release(of.bytes.Swap(0))
	}
	delete(f.open, id)
}

func (f *FS) Remove(ctx context.Context, c vfs.Caller, dir vfs.Handle, name string) error {
	return f.unlink(ctx, c, dir, name, false)
}

func (f *FS) Rmdir(ctx context.Context, c vfs.Caller, dir vfs.Handle, name string) error {
	return f.unlink(ctx, c, dir, name, true)
}

// Rename moves fromName in fromDir to toName in toDir, replacing what toName
// names. Both names are looked up before f.perm is asked, so that the
// request's Entry and Replaced say which objects the call would take out of
// each directory; a rename onto itself, and a source name that names no
// object, take out none (ADR 0026 §2).
//
// TLA+: docs/tla/CommitProtocol.tla Mutate
// TLA+: docs/tla/NfsDurability.tla Apply
func (f *FS) Rename(ctx context.Context, c vfs.Caller, fromDir vfs.Handle, fromName string, toDir vfs.Handle, toName string) error {
	if err := f.mutable(); err != nil {
		return err
	}
	if err := validName(fromName); err != nil {
		return err
	}
	if err := validNewName(toName); err != nil {
		return err
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	src, err := f.resolve(fromDir)
	if err != nil {
		return err
	}
	dst, err := f.resolve(toDir)
	if err != nil {
		return err
	}

	id, ok := src.Entries[fromName]
	var moving *inode
	if ok {
		moving = f.inodes[id]
	}
	victimID, exists := dst.Entries[toName]
	var victim *inode
	if exists {
		victim = f.inodes[victimID]
	}
	r := policy.Request{Op: policy.OpRename, Caller: c, Object: objectOf(src), Dst: objectOf(dst)}
	// Whether the call takes a name out, and which, is a fact about what the
	// names name, not a judgement of the caller, which stays the row's (ADR
	// 0026 §2; ADR 0018 §2).
	if moving != nil && !(exists && victimID == id) {
		entry := objectOf(moving)
		r.Entry = &entry
		if victim != nil {
			replaced := objectOf(victim)
			r.Replaced = &replaced
		}
	}
	if err := f.perm.Check(r); err != nil {
		return err
	}

	if !ok {
		return vfs.ErrNoEnt
	}
	if moving == nil {
		return vfs.ErrNoEnt
	}

	// Moving a directory into its own subtree would detach that subtree from
	// the root and leak it.
	if moving.isDir() && f.isAncestor(id, dst.ID) {
		return vfs.ErrInval
	}

	if exists {
		if victimID == id {
			return nil // renaming a name to itself
		}
		if victim != nil {
			switch {
			case victim.isDir() && !moving.isDir():
				return vfs.ErrIsDir
			case !victim.isDir() && moving.isDir():
				return vfs.ErrNotDir
			case victim.isDir() && len(victim.Entries) > 0:
				return vfs.ErrNotEmpty
			}
			if relink(victim, dst, nil) {
				delete(f.inodes, victimID)
				f.dropOpen(victimID)
			}
		}
	}

	delete(src.Entries, fromName)
	dst.Entries[toName] = id
	relink(moving, src, dst)
	moving.Parent = dst.ID
	moving.touchC(time.Now())
	src.touchM(time.Now())
	dst.touchM(time.Now())
	f.markDirty()
	return nil
}

// isAncestor reports whether ancestor is at or above node in the tree.
// Caller must hold mu.
func (f *FS) isAncestor(ancestor, node uint64) bool {
	seen := 0
	for id := node; id != 0; {
		if id == ancestor {
			return true
		}
		n := f.inodes[id]
		if n == nil || id == rootInodeID {
			return false
		}
		id = n.Parent
		// Defend against a cycle in corrupt metadata rather than spinning.
		if seen++; seen > len(f.inodes)+1 {
			return false
		}
	}
	return false
}

// ---- directory reading ----

func (f *FS) ReadDir(ctx context.Context, c vfs.Caller, dir vfs.Handle, cookie uint64, verf [8]byte, max uint32, plus bool) ([]vfs.DirEntry, bool, [8]byte, error) {
	f.mu.RLock()
	defer f.mu.RUnlock()

	var zero [8]byte
	d, err := f.resolve(dir)
	if err != nil {
		return nil, false, zero, err
	}
	if err := f.checkPerm(policy.OpReadDir, c, d); err != nil {
		return nil, false, zero, err
	}

	names := make([]string, 0, len(d.Entries))
	for name := range d.Entries {
		names = append(names, name)
	}
	sort.Strings(names)

	// The cookie is an index into this sorted listing, so it is only valid
	// while the listing is unchanged. The verifier detects any change and makes
	// the client restart rather than silently skip or repeat entries.
	cur := dirVerifier(names)
	if cookie != 0 && verf != zero && verf != cur {
		return nil, false, zero, vfs.ErrBadCookie
	}

	parent := d.Parent
	if parent == 0 {
		parent = rootInodeID
	}
	// "." and ".." occupy cookies 1 and 2; real entries start at 3.
	type pending struct {
		name string
		id   uint64
	}
	all := make([]pending, 0, len(names)+2)
	all = append(all, pending{".", d.ID}, pending{"..", parent})
	for _, name := range names {
		all = append(all, pending{name, d.Entries[name]})
	}

	if cookie > uint64(len(all)) {
		return nil, false, cur, vfs.ErrBadCookie
	}

	// A rough per-entry cost keeps the reply inside the client's byte budget.
	// READDIRPLUS entries carry a handle and full attributes and so cost more.
	perEntry := uint32(32)
	if plus {
		perEntry = 160
	}
	budget := max
	if budget < perEntry*2 {
		budget = perEntry * 2
	}

	out := make([]vfs.DirEntry, 0, 16)
	var used uint32
	i := int(cookie)
	for ; i < len(all); i++ {
		e := all[i]
		n := f.inodes[e.id]
		if n == nil {
			continue // entry raced with a delete; skip it
		}
		cost := perEntry + uint32(len(e.name))
		if used+cost > budget && len(out) > 0 {
			break
		}
		de := vfs.DirEntry{
			FileID: n.ID,
			Name:   e.name,
			Cookie: uint64(i + 1),
		}
		if plus {
			a := n.attr(f.fsid)
			de.Handle = encodeHandle(n.ID, n.Gen)
			de.Attr = &a
		}
		out = append(out, de)
		used += cost
	}
	return out, i >= len(all), cur, nil
}

// dirVerifier hashes a directory listing so that any change invalidates
// outstanding cookies.
func dirVerifier(names []string) [8]byte {
	h := fnv.New64a()
	for _, n := range names {
		h.Write([]byte(n))
		h.Write([]byte{0})
	}
	var out [8]byte
	binary.BigEndian.PutUint64(out[:], h.Sum64())
	return out
}

// ---- data path ----

// chunkIndex and chunkOffset split a logical file offset.
func (f *FS) chunkIndex(off uint64) (idx uint64, within uint32) {
	cs := uint64(f.chunkSize)
	return off / cs, uint32(off % cs)
}

// getOpen returns the write buffer for an inode, creating it if needed.
func (f *FS) getOpen(id uint64) *openFile {
	f.mu.Lock()
	defer f.mu.Unlock()
	of, ok := f.open[id]
	if !ok {
		of = &openFile{dirty: make(map[uint64][]byte)}
		f.open[id] = of
	}
	return of
}

// loadChunk fetches one chunk's contents, consulting the cache first. It must
// not be called while holding mu.
//
// Its result may be the cache's shared slice, and a caller cannot tell a hit
// from a miss, so every result falls under the cache's rule: a caller must not
// modify it or append to it, directly or through a reslice, and must copy it
// before changing it (ADR 0004 §3).
//
// An object longer than the filesystem's chunk size is not read whole. With
// verification on, it has failed verification, as other bytes have.
//
// Spec: docs/adr/0040-a-write-repairs-a-chunk-whose-fetch-failed-verification.md §2, §5
// Spec: docs/adr/0048-a-write-stores-again-a-chunk-that-a-fetch-found-missing.md §3
// Spec: docs/adr/0051-what-a-bucket-says-is-checked-before-it-is-used.md §2
func (f *FS) loadChunk(ctx context.Context, ref chunkRef) ([]byte, error) {
	if ref.isHole() {
		return make([]byte, ref.Size), nil
	}
	if data, ok := f.cache.get(ref.Hash); ok {
		return data, nil
	}
	data, err := f.store.Get(store.WithMaxBytes(ctx, int64(f.chunkSize)), chunkPrefix+ref.Hash)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			// The namespace references a chunk the bucket does not hold. A
			// commit always stores chunks before the namespace that names
			// them, so this means the bucket has lost objects. The hash
			// becomes Suspect, so the next putChunk of this content uploads
			// it with no Head, where a Known hash would have been skipped
			// (ADR 0048 §1, §3).
			if from, _, ferr := f.fireChunk(ref.Hash, chunkGetNotFound); ferr != nil {
				f.chunkFireFailed(ref.Hash, from, chunkGetNotFound, ferr)
			}
			f.log.Error("missing chunk referenced by namespace", "hash", ref.Hash)
			return nil, vfs.ErrIO
		}
		// Too long to be the chunk, so its bytes are wrong whatever they hash
		// to, and the event is the mismatch's below: the next write of the
		// correct content then repairs the object. With verification off no
		// event fires, as below.
		var tooLarge *store.TooLargeError
		if !f.skipVerify && errors.As(err, &tooLarge) {
			if from, _, ferr := f.fireChunk(ref.Hash, chunkVerifyFailed); ferr != nil {
				f.chunkFireFailed(ref.Hash, from, chunkVerifyFailed, ferr)
			}
			f.log.Error("chunk failed verification",
				"key", chunkPrefix+ref.Hash,
				"expected", ref.Hash,
				"err", err)
			return nil, fmt.Errorf("chunk %s failed verification: %v: %w", ref.Hash, err, vfs.ErrIO)
		}
		return nil, fmt.Errorf("read chunk %s: %w", ref.Hash, err)
	}
	// The key is the SHA-256 of the contents, so checking what came back costs
	// one hash of bytes already in memory and catches bit rot, a truncated
	// transfer that still returned 200, and our own mixed-up references. With
	// verification on, bad data never reaches the cache, and a mismatch makes
	// the hash Suspect, so that the next putChunk of the correct content uploads
	// it with no Head and repairs the object, where a Head would only have shown
	// that the bad one exists (ADR 0040 §2). With verification off, the cache
	// takes whatever the bucket returned (ADR 0004 §1) and no event fires, since
	// nothing here knows whether the bytes are good; a later upload of the hash
	// replaces that cached copy (ADR 0040 §5).
	if f.skipVerify {
		f.cache.put(ref.Hash, data)
		return data, nil
	}
	sum := sha256.Sum256(data)
	got := hex.EncodeToString(sum[:])
	if got != ref.Hash {
		if from, _, ferr := f.fireChunk(ref.Hash, chunkVerifyFailed); ferr != nil {
			f.chunkFireFailed(ref.Hash, from, chunkVerifyFailed, ferr)
		}
		f.log.Error("chunk failed verification",
			"key", chunkPrefix+ref.Hash,
			"expected", ref.Hash,
			"got", got,
			"bytes", len(data))
		return nil, fmt.Errorf("chunk %s failed verification: bucket returned %d bytes hashing to %s: %w", ref.Hash, len(data), got, vfs.ErrIO)
	}
	f.cache.put(ref.Hash, data)
	if from, _, err := f.fireChunk(ref.Hash, chunkVerified); err != nil {
		return nil, f.chunkFireFailed(ref.Hash, from, chunkVerified, err)
	}
	return data, nil
}

// putChunk stores a chunk under its content hash, skipping the upload when the
// mount knows the bucket holds that content.
//
// A Head shows only that an object exists under the key, not that its bytes
// are the right ones, so it is trusted only for a hash the mount holds no
// belief about. A hash whose fetch failed verification or found no object on
// this mount is Suspect, and is uploaded with no Head, so that writing the
// correct bytes repairs the object (ADR 0040 §2, §7). A successful upload
// replaces any cached copy, which on a mount with verification off may be the
// bad bytes (§3).
//
// The cache stores its own copy of what is uploaded (ADR 0004 §1), so data
// stays the caller's. That matters because a flush that fails later leaves
// data in of.dirty, where the next write changes it in place.
//
// Spec: docs/adr/0040-a-write-repairs-a-chunk-whose-fetch-failed-verification.md §2, §3
//
// TLA+: docs/tla/CommitProtocol.tla Flush
func (f *FS) putChunk(ctx context.Context, data []byte) (chunkRef, error) {
	sum := sha256.Sum256(data)
	hash := hex.EncodeToString(sum[:])
	ref := chunkRef{Hash: hash, Size: uint32(len(data))}
	key := chunkPrefix + hash

	switch f.chunkStateOf(hash) {
	case chunkKnown:
		return ref, nil
	case chunkUnknown:
		// A HEAD before the PUT turns a rewrite of identical content into one
		// cheap round trip instead of re-uploading the bytes. A fetch may fail
		// verification while the Head is in flight, and then the event lands on
		// Suspect and stays there, so the upload goes ahead.
		if _, err := f.store.Head(ctx, key); err == nil {
			from, to, ferr := f.fireChunk(hash, chunkHeadFound)
			if ferr != nil {
				return chunkRef{}, f.chunkFireFailed(hash, from, chunkHeadFound, ferr)
			}
			if to == chunkKnown {
				return ref, nil
			}
		} else if !errors.Is(err, store.ErrNotFound) && !errors.Is(err, store.ErrUnsupported) {
			f.log.Debug("chunk existence probe failed, uploading anyway", "hash", hash, "err", err)
		}
	case chunkSuspect:
		// No Head: a fetch of the object under the key failed verification
		// or found no object.
	}

	if err := f.store.Put(ctx, key, data); err != nil {
		if errors.Is(err, store.ErrUnsupported) {
			return chunkRef{}, vfs.ErrROFS
		}
		return chunkRef{}, fmt.Errorf("write chunk %s: %w", hash, err)
	}
	from, _, err := f.fireChunk(hash, chunkStored)
	if err != nil {
		return chunkRef{}, f.chunkFireFailed(hash, from, chunkStored, err)
	}
	f.cache.replace(hash, data)
	if from == chunkSuspect {
		f.log.Info("chunk repaired", "key", key, "bytes", len(data), "machine", "chunkKnowledge", "from", "Suspect", "to", "Known", "event", "Stored")
	}
	return ref, nil
}

// Read returns the bytes the file holds at one instant between the call and its
// return, its view, clamped to the size at that instant, with eof decided by
// that size (ADR 0005 §1). It takes the view in three steps (§2):
//
//  1. Holding mu for reading, it resolves the handle and applies its checks. A
//     file with no FS.open entry has no buffered state and no pending trims
//     (§3), so the size and the references in range, taken in this same hold,
//     are the whole view.
//  2. Otherwise, holding the entry's openFile.mu, and mu for reading inside it,
//     it checks again and answers from there, then takes the size and the
//     references of the indices in range that are not dirty, each with the
//     length of its index's pending trim, if any (ADR 0006 §6). It releases mu
//     and copies the dirty bytes in range into the reply before releasing
//     openFile.mu, since writes change those buffers in place.
//  3. Holding no lock, it fetches the references, and copies from each only
//     the bytes below its trim's length. Each names bytes that cannot change
//     (§5), so a slow bucket holds up no write, flush or namespace operation.
//
// Each lock is held for work proportional to the range, not the file (§4).
// Read never calls getOpen, so it adds no FS.open entry, and it never touches
// the budget.
//
// Spec: docs/adr/0051-what-a-bucket-says-is-checked-before-it-is-used.md §4
func (f *FS) Read(ctx context.Context, c vfs.Caller, h vfs.Handle, off uint64, count uint32) ([]byte, bool, error) {
	var (
		of        *openFile
		size, end uint64
		out       []byte
		refs      []readRef
	)
	// A closure, so that mu is released by defer: the RPC layer recovers a
	// handler's panic, and a mount whose mu stays held answers nothing.
	err := func() error {
		f.mu.RLock()
		defer f.mu.RUnlock()
		n, err := f.readable(c, h)
		if err != nil {
			return err
		}
		of = f.open[n.ID]
		if of != nil {
			return nil
		}
		size = n.Size
		if off < size {
			end = readEnd(off, size, count)
			refs = f.readRefs(n, nil, nil, off, end)
		}
		return nil
	}()
	if err != nil {
		return nil, false, err
	}
	if of != nil {
		size, end, out, refs, err = f.readBuffered(c, h, of, off, count)
		if err != nil {
			return nil, false, err
		}
	}
	if off >= size {
		return nil, true, nil
	}
	if of == nil {
		out = make([]byte, end-off)
	}

	// Holes, indices past the end of the chunk list, bytes past the end of a
	// chunk and bytes at or past a pending trim's length were never recorded or
	// copied, and read as the zeros out starts with (ADR 0006 §6). A loadChunk
	// result may be the cache's own slice, so it is only resliced and copied
	// from (ADR 0004 §3).
	for _, r := range refs {
		data, err := f.loadChunk(ctx, r.ref)
		if err != nil {
			return nil, false, err
		}
		if r.trimmed && uint64(r.trim) < uint64(len(data)) {
			data = data[:r.trim]
		}
		within, dst := f.readSpan(out, off, end, r.idx)
		if within < uint64(len(data)) {
			copy(dst, data[within:])
		}
	}

	// Reading updates atime, but doing so would dirty the namespace on every
	// read and force a commit; the cost is not worth it for a PoC, so atime is
	// left to writes. This matches a Linux "relatime"-style tradeoff.
	return out, end >= size, nil
}

// readRef is a chunk reference a Read's view names, with the index it is for
// and, when trimmed is set, the length of that index's pending trim, below
// which alone the chunk's bytes are part of the view (ADR 0006 §6).
type readRef struct {
	idx     uint64
	ref     chunkRef
	trim    uint32
	trimmed bool
}

// readable resolves h for a Read and asks f.perm for OpRead on the inode it
// names, in the hold its caller has, returning the refusal unchanged (ADR 0014
// §6). Caller must hold mu.
func (f *FS) readable(c vfs.Caller, h vfs.Handle) (*inode, error) {
	n, err := f.resolve(h)
	if err != nil {
		return nil, err
	}
	if err := f.checkPerm(policy.OpRead, c, n); err != nil {
		return nil, err
	}
	return n, nil
}

// readBuffered is step 2 of Read (ADR 0005 §2), for a file with an FS.open
// entry. It returns the size, the end of the range, the reply with the dirty
// bytes in range already in it, and the references still to fetch, each with
// its index's pending trim (ADR 0006 §6); for off >= size it returns only the
// size. It releases both of.mu and mu by defer, so that a panic cannot leave a
// lock held.
//
// Nothing checks that FS.open still holds of: a successful resolve here means
// it does, because an entry leaves FS.open only with its inode (ADR 0005 §3,
// invariant 2; Assumption 6).
//
// Spec: docs/adr/0051-what-a-bucket-says-is-checked-before-it-is-used.md §4
func (f *FS) readBuffered(c vfs.Caller, h vfs.Handle, of *openFile, off uint64, count uint32) (size, end uint64, out []byte, refs []readRef, err error) {
	of.mu.Lock()
	defer of.mu.Unlock()

	// The answer comes from this hold, not step 1's: the handle may have gone,
	// or the mode changed, while no lock was held.
	//
	// mu is held in a closure, and so released before the copy below. The copy
	// needs only of.mu, under which of.dirty changes (ADR 0005 §3, invariant 1),
	// and releasing mu first keeps the namespace lock's hold independent of how
	// many bytes it copies.
	err = func() error {
		f.mu.RLock()
		defer f.mu.RUnlock()
		n, err := f.readable(c, h)
		if err != nil {
			return err
		}
		size = n.Size
		if off < size {
			end = readEnd(off, size, count)
			refs = f.readRefs(n, of.dirty, of.pendingTrim, off, end)
		}
		return nil
	}()
	if err != nil {
		return 0, 0, nil, nil, err
	}
	if off >= size {
		return size, 0, nil, nil, nil
	}

	out = make([]byte, end-off)
	if end > off {
		cs := uint64(f.chunkSize)
		for idx, last := off/cs, (end-1)/cs; idx <= last; idx++ {
			buf, ok := of.dirty[idx]
			if !ok {
				continue
			}
			within, dst := f.readSpan(out, off, end, idx)
			if within < uint64(len(buf)) {
				copy(dst, buf[within:])
			}
		}
	}
	return size, end, out, refs, nil
}

// readEnd returns the end of a Read's range clamped to size, as
// off + min(count, size-off), so that an offset near 2^64 cannot wrap it
// (ADR 0005 §2). It needs off < size.
func readEnd(off, size uint64, count uint32) uint64 {
	if rem := size - off; uint64(count) < rem {
		return off + uint64(count)
	}
	return size
}

// readRefs returns the references of the chunk indices that [off, end)
// touches, leaving out indices present in dirty, holes, and indices past the
// end of the chunk list, none of which a Read fetches. Each carries the length
// of the pending trim in trims at its index, if any, and a reference whose part
// of the range lies wholly at or past that length is left out too, since it
// would contribute only zeros (ADR 0006 §6). It visits only those indices,
// looking trims up by index, never walking the list or the map (ADR 0005 §4).
// Caller must hold mu, and, when it passes dirty and trims, the openFile.mu
// that guards them.
func (f *FS) readRefs(n *inode, dirty map[uint64][]byte, trims map[uint64]trimReq, off, end uint64) []readRef {
	if end <= off {
		return nil
	}
	var refs []readRef
	cs := uint64(f.chunkSize)
	for idx, last := off/cs, (end-1)/cs; idx <= last && idx < uint64(len(n.Chunks)); idx++ {
		if _, ok := dirty[idx]; ok || n.Chunks[idx].isHole() {
			continue
		}
		r := readRef{idx: idx, ref: n.Chunks[idx]}
		if t, ok := trims[idx]; ok {
			within := uint64(0)
			if base := idx * cs; off > base {
				within = off - base
			}
			if within >= uint64(t.to) {
				continue
			}
			r.trim, r.trimmed = t.to, true
		}
		refs = append(refs, r)
	}
	return refs
}

// readSpan returns where chunk index idx meets a Read's range [off, end): the
// offset into the chunk, and the part of out, which holds the range from off,
// that the chunk fills. idx must be one the range touches. The chunk's end,
// base + cs, is computed only when it lies below end, so it cannot wrap.
func (f *FS) readSpan(out []byte, off, end, idx uint64) (within uint64, dst []byte) {
	cs := uint64(f.chunkSize)
	base := idx * cs
	lo, hi := base, end
	if lo < off {
		lo = off
	}
	if end-base > cs {
		hi = base + cs
	}
	return lo - base, out[lo-off : hi-off]
}

// Write buffers data at off in the file h names and, for a stable write, makes
// it durable before it returns.
//
// It asks f.perm for OpWrite twice (ADR 0032 §2, §3). The first request, at
// stage D, comes before the budget's wait, so a caller it refuses never waits,
// runs no drain and opens no buffer (ADR 0003 §4). Its permit does not carry
// over: the wait, the file's of.mu and any chunk fetch all lie between it and
// the write, and a SETATTR can land in any of them. bufferWrite therefore asks
// again in the hold of mu for writing that applies the write, and that answer
// is the one that counts; a refusal there changes nothing and is returned as
// (0, 0, err) before any sync.
func (f *FS) Write(ctx context.Context, c vfs.Caller, h vfs.Handle, off uint64, data []byte, how vfs.Stability) (uint32, vfs.Stability, error) {
	if err := f.mutable(); err != nil {
		return 0, 0, err
	}
	if len(data) == 0 {
		return 0, vfs.FileSync, nil
	}
	// No byte lands at or past the limit (ADR 0007 §4). This reads only the
	// arguments, so it refuses before the handle is looked up, any lock is
	// taken or the budget is waited on, and it is written as a comparison and
	// a subtraction because off + len(data) can wrap past 2^64 (#66). A write
	// that crosses the limit keeps the bytes below it and reports a short
	// count, which RFC 1813 §3.3.7 permits. After the clamp, off + len(data)
	// is at most maxFileSize, so bufferWrite's off + written, for a position
	// and for the new end, cannot wrap either.
	if off >= f.maxFileSize {
		return 0, 0, vfs.ErrFBig
	}
	if uint64(len(data)) > f.maxFileSize-off {
		data = data[:f.maxFileSize-off]
	}

	f.mu.RLock()
	n, err := f.resolve(h)
	if err != nil {
		f.mu.RUnlock()
		return 0, 0, err
	}
	if err := f.checkPerm(policy.OpWrite, c, n); err != nil {
		f.mu.RUnlock()
		return 0, 0, err
	}
	id := n.ID
	f.mu.RUnlock()

	// Hold the write back while buffered data is over budget (ADR 0003 §4).
	// The wait comes here, after the checks that can refuse the write and
	// before getOpen, holding no lock at all: the drain it may run is Sync,
	// which takes FS.mu and every openFile.mu. A failed wait therefore leaves
	// nothing behind, not even an openFile, and its error goes back as it is.
	if err := f.budget.await(ctx, f.Sync); err != nil {
		return 0, 0, err
	}

	// bufferWrite has released of.mu by the time it returns, which the sync
	// below depends on: flushOpen takes of.mu itself, and sync.Mutex is not
	// reentrant. Another write may slip in before the flush and be made
	// durable along with this one; that costs nothing, since the promise is
	// only that this write's bytes are stable before the reply.
	written, err := f.bufferWrite(ctx, c, h, f.getOpen(id), off, data)
	if err != nil {
		return 0, 0, err
	}

	// Report honestly what was made durable. Buffered data is not stable, so
	// unless the client asked for a stable write and we committed, we answer
	// UNSTABLE and let the client send COMMIT. DATA_SYNC gets the full sync:
	// the chunk list that makes the data retrievable lives in the namespace,
	// so there is no cheaper DATA_SYNC to offer, and FILE_SYNC is a permitted
	// answer to it.
	if how == vfs.FileSync || how == vfs.DataSync {
		if err := f.syncFileAndNamespace(ctx, id); err != nil {
			return uint32(written), vfs.Unstable, err
		}
		return uint32(written), vfs.FileSync, nil
	}
	return uint32(written), vfs.Unstable, nil
}

// bufferWrite copies data into the file's dirty chunks and extends the file to
// cover it, returning how many bytes it took, once f.perm allows c the write
// against the file as it stands in the hold that applies it (ADR 0032 §2, §3).
// It holds of.mu throughout, fetches included, and releases it by defer, so
// that a panic underneath (a store fetch, the cache) cannot leave the lock
// held: every later flush, and so every Sync, would hang behind it.
//
// It runs in four steps. First, holding mu for reading, it copies the chunk
// list, which must be read under of.mu, after the budget's wait (ADR 0003 §4).
// Second, holding of.mu alone, it walks the indices the write touches: one
// already in of.dirty is only remembered, and for one that is not it builds a
// private buffer, fetching the stored chunk unless the write covers it whole
// or it lies past the list, cut to its pending trim (ADR 0006 §4), and copies
// the write's bytes into it. A fetch that fails ends the walk; with nothing
// before it, the call returns the error having changed nothing. Third,
// holding mu for writing, it resolves the handle again and asks OpWrite; that
// answer is the one that counts. A refusal returns (0, err) with the private
// buffers dropped and nothing in of.dirty, of.pendingTrim, of.bytes, the
// budget or the inode changed. A permit stores the private buffers, dropping
// their trims so no index is in both maps (ADR 0006 §2, I1), charges their
// capacity to the budget and then to of.bytes (ADR 0003 §2, site 1), and
// extends the size, the times and the dirty mark, all in that one hold. An
// inode gone by then asks nothing: the write succeeds, and the file's whole
// charge is released with its buffers (ADR 0003 §2, site 2; §4). Fourth,
// after a permit, holding of.mu alone, it copies the write's bytes into the
// buffers that were already dirty. Every buffer read or change holds of.mu,
// which this call holds from before the first step to after the last, so no
// other call sees the write between the third step and the fourth; the
// fourth makes no store call, takes no lock and cannot fail, and since every
// buffer in of.dirty has a capacity of at least the chunk size it changes no
// capacity, and so no charge. Copying there, not in the hold, keeps that
// exclusive hold independent of the write's length, and needs no undo for a
// refusal.
//
// Its caller must first clamp data as Write does, so that off + len(data) is
// at most maxFileSize: off + written is computed unchecked below (ADR 0007
// §4, #66).
//
// A permit also clears any verifier CreateExclusive stored with the file, in
// the hold that applies the write; a refusal and an inode gone clear nothing
// (ADR 0041 §3).
//
// TLA+: docs/tla/CommitProtocol.tla Mutate
// TLA+: docs/tla/NfsDurability.tla Apply
func (f *FS) bufferWrite(ctx context.Context, c vfs.Caller, h vfs.Handle, of *openFile, off uint64, data []byte) (int, error) {
	of.mu.Lock()
	defer of.mu.Unlock()

	// The chunk list must be read under of.mu, not before it. flushOpen
	// repoints n.Chunks and empties of.dirty while holding of.mu, so a list
	// copied before taking it can predate a flush that has already consumed
	// the dirty chunk, and rebuilding from it would silently drop bytes an
	// earlier write was acknowledged for. A write that waited for the budget
	// has just run such a flush itself (ADR 0003 §4).
	var refs []chunkRef
	f.mu.RLock()
	n, err := f.resolve(h)
	gone := err != nil
	if !gone {
		refs = append([]chunkRef(nil), n.Chunks...)
	}
	f.mu.RUnlock()

	cs := uint64(f.chunkSize)
	written := 0
	if gone {
		// Unlinked since Write's checks. Like the size update below, treat
		// the write as having landed just before the unlink: it succeeds, and
		// its bytes go wherever the rest of the file went. Buffering them
		// would only upload chunks nothing references.
		written = len(data)
	}

	// The staging walk. Nothing it does is visible to another call: a new
	// buffer stays in staged until the verdict, and an index already dirty is
	// only remembered in inPlace, since a copy into it could not be taken
	// back if the verdict refused the write (ADR 0032 §2, step 2). Indices
	// only increase, so none appears twice.
	var staged []stagedChunk
	var inPlace []inPlaceCopy
	for written < len(data) {
		pos := off + uint64(written)
		idx := pos / cs
		within := int(pos % cs)
		nw := int(cs) - within
		if nw > len(data)-written {
			nw = len(data) - written
		}
		src := data[written : written+nw]

		if _, ok := of.dirty[idx]; ok {
			inPlace = append(inPlace, inPlaceCopy{idx: idx, within: within, src: src})
			written += nw
			continue
		}

		// Load the existing chunk only when this write does not cover it
		// completely; a full-chunk overwrite needs no read.
		var chunk []byte
		fullOverwrite := within == 0 && len(data)-written >= int(cs)
		if fullOverwrite || idx >= uint64(len(refs)) {
			chunk = make([]byte, 0, cs)
		} else {
			loaded, err := f.loadChunk(ctx, refs[idx])
			if err != nil {
				// The index stays as it was, pending trim included
				// (ADR 0006 §4).
				if written > 0 {
					break // report the partial write rather than losing it
				}
				return 0, err
			}
			// A pending trim means only the chunk's first to bytes are the
			// file's; the rest must read as zeros unless this write puts
			// something there (ADR 0006 §1, §4). Cut by reslicing and copy
			// out: loadChunk may have returned the cache's own slice, which
			// must not be written or appended to (ADR 0004 §3).
			if t, ok := of.pendingTrim[idx]; ok && uint64(t.to) < uint64(len(loaded)) {
				loaded = loaded[:t.to]
			}
			chunk = append(make([]byte, 0, cs), loaded...)
		}
		if need := within + nw; need > len(chunk) {
			chunk = append(chunk, make([]byte, need-len(chunk))...)
		}
		copy(chunk[within:within+nw], src)
		staged = append(staged, stagedChunk{idx: idx, buf: chunk})
		written += nw
	}

	// The verdict, in the hold that applies the write: every change another
	// call can see is made here or nowhere (ADR 0032 §2, step 3).
	f.mu.Lock()
	n, err = f.resolve(h)
	if err != nil {
		// Unlinked while this write buffered: nothing will flush the file's
		// buffers, so drop them and return its whole charge (ADR 0003 §2,
		// site 2). This write charged nothing and stored nothing, so its
		// staged buffers simply go. That changes nothing in the namespace, so
		// it marks nothing (ADR 0024 §1), and with no object it asks nothing.
		released := of.bytes.Swap(0)
		of.dirty = make(map[uint64][]byte)
		f.budget.release(released)
		f.mu.Unlock()
		return written, nil
	}
	if err := f.checkPerm(policy.OpWrite, c, n); err != nil {
		f.mu.Unlock()
		return 0, err
	}
	// charge is the capacity this call adds to of.dirty: the staged buffers'
	// own, since an index already dirty keeps its buffer's capacity (ADR 0003
	// §2, site 1). It is added in the hold that found the inode, so site 2
	// cannot come between and leave it on buffers nothing will flush; the
	// budget first, then of.bytes.
	var charge int64
	for _, s := range staged {
		of.dirty[s.idx] = s.buf
		// The buffer now holds everything the index is, so its trim, applied
		// above or covered by a whole-chunk write, goes in the same hold of
		// of.mu, keeping an index out of both maps at once (ADR 0006 §2 I1,
		// §4). delete on a nil map is a no-op.
		delete(of.pendingTrim, s.idx)
		charge += int64(cap(s.buf))
	}
	if charge > 0 {
		f.budget.add(charge)
		of.bytes.Add(charge)
	}
	if endOff := off + uint64(written); endOff > n.Size {
		n.Size = endOff
	}
	now := time.Now()
	n.touchM(now)
	n.touchA(now)
	n.CreateVerf = ""
	f.markDirty()
	f.mu.Unlock()

	// The in-place copies, still under of.mu, so no other call sees the
	// buffers between the verdict and here (ADR 0032 §2, step 4). Each buffer
	// already has a capacity of at least the chunk size and within+len(src)
	// is at most that, so append only lengthens it, never reallocates, and
	// the charge stands.
	for _, p := range inPlace {
		chunk := of.dirty[p.idx]
		if need := p.within + len(p.src); need > len(chunk) {
			chunk = append(chunk, make([]byte, need-len(chunk))...)
		}
		copy(chunk[p.within:], p.src)
		of.dirty[p.idx] = chunk
	}
	return written, nil
}

// stagedChunk is a buffer bufferWrite built for an index absent from
// of.dirty, private to the call until its verdict stores it at idx.
type stagedChunk struct {
	idx uint64
	buf []byte
}

// inPlaceCopy is bufferWrite's record of an index already in of.dirty that
// the write touches: src goes into that buffer at within, after a permit.
type inPlaceCopy struct {
	idx    uint64
	within int
	src    []byte
}

// syncFileAndNamespace makes one file's data and the namespace durable, which
// is what a client asking for FILE_SYNC is entitled to assume happened.
//
// TLA+: docs/tla/NfsDurability.tla OwnCommit, OwnCommitFails
func (f *FS) syncFileAndNamespace(ctx context.Context, id uint64) error {
	if err := f.commitFile(ctx, id); err != nil {
		return err
	}
	return f.Sync(ctx)
}

// truncate is SetAttr's path for a call that sets a size: it checks every
// attribute sa sets, applies the size change and then the rest of sa in one
// hold of mu for writing, under the commit gate and the file's openFile.mu,
// and marks the namespace dirty once (ADR 0024 §2). sa.Size must be set.
//
// It asks f.perm twice: first holding mu for reading, so that a call it would
// refuse, for the size or for any other attribute, never waits for the gate,
// and then again in the hold that makes the change, since the first permit
// does not carry over (ADR 0018 §5). A refusal at either applies nothing.
//
// A set sa.Guard is compared with the inode's ctime at both, after every
// request is allowed: at the pre-check, so a guard that already fails takes no
// gate, and again in the hold that makes the change, before any size change,
// since a match does not carry over either. A mismatch returns vfs.ErrNotSync
// having dropped, trimmed, released and marked nothing (ADR 0030 §2, §5).
//
// The size change drops or extends chunks as needed. It holds of.mu and then
// mu for writing across the whole change, and so never fetches: a cut into a
// stored chunk it cannot shorten becomes a pending trim (ADR 0006 §3). It
// makes no store call, charges nothing and never waits on the budget.
//
// It holds the commit gate for reading from after the checks that can refuse
// it holding no lock until it returns, so a Sync's commit phase begins either
// after the change, and settles it, or before it, and leaves it out whole
// (ADR 0012 §1, Rule D; §2). The gate is the wait ADR 0012 adds: while a
// commit phase runs, which ends at the seal, or while a Sync waits to begin
// one. As before, it also waits for its own file's of.mu, which a flush of
// that file or a write fetching one of its chunks can hold across store
// calls, and for mu, which a commit holds only for its seal and its apply,
// with no store call in either (ADR 0012 §7; ADR 0023 §1, §4). A cut into a
// stored chunk marks the file unsettled for a Sync's settle pass to find (§3).
//
// Since a size is always an attribute set, the change also clears any
// verifier CreateExclusive stored with the file (ADR 0041 §3).
//
// TLA+: docs/tla/CommitProtocol.tla Mutate
// TLA+: docs/tla/NfsDurability.tla Apply
func (f *FS) truncate(ctx context.Context, c vfs.Caller, h vfs.Handle, sa vfs.SetAttr) (vfs.Attr, error) {
	// A size above the limit is refused before anything is looked up or
	// locked, even one that would shrink a file an earlier build left larger;
	// this is what bounds the hole fill below to maxFileChunks entries (ADR
	// 0007 §4, Assumption 6). SetAttr calls this before it changes any
	// attribute, so it applies none of sa.
	if *sa.Size > f.maxFileSize {
		return vfs.Attr{}, vfs.ErrFBig
	}
	size := *sa.Size

	// The pre-check: a call refused for any attribute returns here, holding
	// nothing, having waited for no gate and opened no buffer (ADR 0024 §2,
	// step 2).
	f.mu.RLock()
	n, err := f.resolve(h)
	if err != nil {
		f.mu.RUnlock()
		return vfs.Attr{}, err
	}
	if err := f.setAttrRequests(c, n, sa); err != nil {
		f.mu.RUnlock()
		return vfs.Attr{}, err
	}
	if err := checkGuard(n, sa); err != nil {
		f.mu.RUnlock()
		return vfs.Attr{}, err
	}
	id := n.ID
	f.mu.RUnlock()

	// Taken after the checks above, so a refused call never waits for it, and
	// before getOpen, so that no lock is held while waiting (ADR 0012 §2, §5).
	// Deferred first, it is released last, after mu and of.mu.
	f.commitGate.RLock()
	defer f.commitGate.RUnlock()

	of := f.getOpen(id)
	of.mu.Lock()
	defer of.mu.Unlock()

	cs := uint64(f.chunkSize)
	lastIdx := size / cs
	tail := size % cs

	f.mu.Lock()
	defer f.mu.Unlock()
	n, err = f.resolve(h)
	if err != nil {
		return vfs.Attr{}, err
	}
	// The check that counts: the inode may have changed since the pre-check,
	// so every request is made again in the hold that applies the change, and
	// a refusal here applies nothing (ADR 0024 §2, step 4; ADR 0018 §5).
	if err := f.setAttrRequests(c, n, sa); err != nil {
		return vfs.Attr{}, err
	}
	// The comparison that counts, against the inode as it now stands: this
	// hold applies the change, so no other write of the ctime can come between
	// (ADR 0030 §2, step 4).
	if err := checkGuard(n, sa); err != nil {
		return vfs.Attr{}, err
	}

	// Drop whole chunks past the new end, and their pending trims by the same
	// rule (ADR 0006 §3(a)). The capacity freed is released at once, because
	// only release wakes parked writers. Nothing here waits: both locks are
	// held (ADR 0003 §2, site 3).
	var freed int64
	for idx, chunk := range of.dirty {
		if idx > lastIdx || (idx == lastIdx && tail == 0) {
			freed += int64(cap(chunk))
			delete(of.dirty, idx)
		}
	}
	if freed > 0 {
		of.bytes.Add(-freed)
		f.budget.release(freed)
	}
	for idx := range of.pendingTrim {
		if idx > lastIdx || (idx == lastIdx && tail == 0) {
			delete(of.pendingTrim, idx)
		}
	}
	// Shortening the tail in place is a reslice: the backing array stays
	// resident at the same capacity, so the charge does not change.
	if tail != 0 {
		if chunk, ok := of.dirty[lastIdx]; ok && uint64(len(chunk)) > tail {
			of.dirty[lastIdx] = chunk[:tail]
		}
	}

	if uint64(len(n.Chunks)) > lastIdx {
		keep := lastIdx
		if tail != 0 {
			keep = lastIdx + 1
		}
		if uint64(len(n.Chunks)) > keep {
			n.Chunks = n.Chunks[:keep]
		}
	}
	// A new end inside a stored chunk that is not dirty cuts that chunk, which
	// cannot be fetched under mu: record the cut as a pending trim for the
	// next flush to apply, and for Read and bufferWrite to honour until then
	// (ADR 0006 §1, §3(b)). Only the smallest length is kept, so growing the
	// file within the chunk leaves the bytes an earlier truncate removed
	// reading as zeros. A hole takes no trim, since it reads as zeros past any
	// length (§3(c)). Nothing is read from the cache, staged in of.dirty or
	// charged (§3(d)).
	if _, dirty := of.dirty[lastIdx]; tail != 0 && !dirty && uint64(len(n.Chunks)) == lastIdx+1 {
		if ref := n.Chunks[lastIdx]; !ref.isHole() {
			v := uint64(ref.Size)
			if t, ok := of.pendingTrim[lastIdx]; ok {
				v = uint64(t.to)
			}
			if tail < v {
				if of.pendingTrim == nil {
					of.pendingTrim = make(map[uint64]trimReq)
				}
				of.pendingTrim[lastIdx] = trimReq{to: uint32(tail), ref: ref}
			}
		}
	}
	// The stored chunk at the new end still names bytes past it, hidden only by
	// the trim or the shortened dirty tail above, which only a flush stores.
	// The mark is never cleared here, so no later size change can hide a cut
	// that is still unflushed (ADR 0012 §1, §3; Assumption 9).
	if tail != 0 && uint64(len(n.Chunks)) == lastIdx+1 {
		if ref := n.Chunks[lastIdx]; !ref.isHole() && uint64(ref.Size) > tail {
			of.unsettled = true
		}
	}

	if size > n.Size {
		// Growing a file creates a hole; no data is stored for it.
		for uint64(len(n.Chunks)) < lastIdx {
			n.Chunks = append(n.Chunks, chunkRef{Size: uint32(cs)})
		}
	}
	n.Size = size
	// One time serves the hold, so the rest of sa is applied after touchM and
	// a given mtime wins over the size change's (ADR 0024 §2).
	now := time.Now()
	n.touchM(now)
	applySetAttr(n, sa, now)
	n.CreateVerf = ""
	f.markDirty()
	return n.attr(f.fsid), nil
}

// trimReq is a pending trim: its index holds the first to bytes of the chunk
// ref names, then zeros (ADR 0006 §1, §2).
type trimReq struct {
	to  uint32
	ref chunkRef
}

// commitFile uploads one inode's buffered chunks and updates its chunk list.
func (f *FS) commitFile(ctx context.Context, id uint64) error {
	f.mu.RLock()
	of := f.open[id]
	f.mu.RUnlock()
	if of == nil {
		return nil
	}
	return f.flushOpen(ctx, id, of)
}

// flushOpen uploads buffered chunks for one inode, and applies its pending
// trims. It takes the per-file lock and then briefly the namespace lock, never
// the other way around, and holds the per-file lock throughout, so nothing
// changes of.dirty or of.pendingTrim underneath it.
//
// A flush that succeeds clears the file's unsettled mark, including one that
// returns early with nothing to apply; one that fails leaves it set (ADR 0012
// §3; ADR 0006 §5).
//
// TLA+: docs/tla/CommitProtocol.tla Flush
func (f *FS) flushOpen(ctx context.Context, id uint64, of *openFile) error {
	of.mu.Lock()
	defer of.mu.Unlock()

	if len(of.dirty) == 0 && len(of.pendingTrim) == 0 {
		// Every marking cut leaves a trim or a dirty buffer at its index, and
		// only a flush or a cut that drops the stale chunk removes it, so a
		// file with neither names no removed byte (ADR 0012 §3, "Why the
		// early return may clear it").
		if of.unsettled {
			f.mu.Lock()
			of.unsettled = false
			f.mu.Unlock()
		}
		return nil
	}

	// Upload first, update the namespace second. If a fetch or an upload
	// fails, the namespace still describes the previous, intact contents, and
	// of.dirty and of.pendingTrim stay as they were for the next flush to
	// retry; a shortened chunk already uploaded is then found known (ADR 0006
	// §5).
	//
	// Each trim is applied one at a time through a transient copy that never
	// enters of.dirty and is never charged, so a flush adds nothing to the
	// budget (ADR 0006 §5, §7; ADR 0003 §2, site 4).
	trimmed := make(map[uint64]chunkRef, len(of.pendingTrim))
	for idx, t := range of.pendingTrim {
		ref, err := f.applyTrim(ctx, t)
		if err != nil {
			f.dropIfGone(id, of)
			return err
		}
		trimmed[idx] = ref
	}

	idxs := make([]uint64, 0, len(of.dirty))
	for idx := range of.dirty {
		idxs = append(idxs, idx)
	}
	sort.Slice(idxs, func(i, j int) bool { return idxs[i] < idxs[j] })

	uploaded := make(map[uint64]chunkRef, len(idxs))
	for _, idx := range idxs {
		ref, err := f.putChunk(ctx, of.dirty[idx])
		if err != nil {
			f.dropIfGone(id, of)
			return err
		}
		uploaded[idx] = ref
	}

	f.mu.Lock()
	n := f.inodes[id]
	if n != nil {
		// A trim's index is in the chunk list while its entry exists (ADR 0006
		// §2, I2), so the check never fails; it keeps a broken invariant from
		// putting a chunk back past the end of the file.
		for idx, ref := range trimmed {
			if idx < uint64(len(n.Chunks)) {
				n.Chunks[idx] = ref
			}
		}
		for _, idx := range idxs {
			for uint64(len(n.Chunks)) <= idx {
				// Fill any gap with holes so indices stay aligned.
				n.Chunks = append(n.Chunks, chunkRef{Size: f.chunkSize})
			}
			n.Chunks[idx] = uploaded[idx]
		}
		f.markDirty()
	}
	// Cleared in the same hold as the repointing, whether or not the inode is
	// still there, so no commit can find the mark clear before the chunk list
	// is settled (ADR 0012 §3).
	of.unsettled = false
	f.mu.Unlock()

	of.dirty = make(map[uint64][]byte)
	of.pendingTrim = nil
	f.budget.release(of.bytes.Swap(0))
	return nil
}

// applyTrim uploads the first t.to bytes of the chunk t.ref names, and returns
// the reference to them (ADR 0006 §5). It copies into a buffer of its own
// rather than uploading a reslice, because loadChunk may return the cache's
// own slice and store.Store does not promise that Put leaves its argument
// alone (ADR 0004 §1, §3). Nothing of the copy outlives the call. Caller must
// not hold mu.
func (f *FS) applyTrim(ctx context.Context, t trimReq) (chunkRef, error) {
	data, err := f.loadChunk(ctx, t.ref)
	if err != nil {
		return chunkRef{}, err
	}
	n := len(data)
	if uint64(t.to) < uint64(n) {
		n = int(t.to)
	}
	buf := make([]byte, n)
	copy(buf, data)
	return f.putChunk(ctx, buf)
}

// dropIfGone is flushOpen's cleanup on a failed return, called holding of.mu.
// If the inode has gone, nothing will flush this file again. A flush charges
// nothing (ADR 0006 §5), and what a write charges to a removed file it
// releases in the same hold of of.mu, so this finds nothing charged in
// practice; the release is kept so the accounting stays exact if a flush ever
// charges again (ADR 0006 Assumption 9). Checking under mu orders this against
// dropOpen. Resetting of.dirty and pendingTrim keeps another flush of the same
// openFile from uploading them again; pendingTrim is reset to nil, which
// truncate allocates again before inserting. A file whose inode is still there
// keeps everything: its buffers are really held, and its next flush retries
// them and its trims (ADR 0003 §2, site 4; Assumption 18).
func (f *FS) dropIfGone(id uint64, of *openFile) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	if f.inodes[id] != nil {
		return
	}
	released := of.bytes.Swap(0)
	of.dirty = make(map[uint64][]byte)
	of.pendingTrim = nil
	f.budget.release(released)
}

// flushAll uploads every inode's buffered data. It must be called without mu.
//
// TLA+: docs/tla/CommitProtocol.tla Flush
func (f *FS) flushAll(ctx context.Context) error {
	f.mu.RLock()
	ids := make([]uint64, 0, len(f.open))
	files := make([]*openFile, 0, len(f.open))
	for id, of := range f.open {
		ids = append(ids, id)
		files = append(files, of)
	}
	f.mu.RUnlock()

	for i, of := range files {
		if err := f.flushOpen(ctx, ids[i], of); err != nil {
			return err
		}
	}
	return nil
}

// settleAll is Sync's settle pass: it flushes every file whose unsettled mark
// is set, and returns the first error (ADR 0012 §2). It lists them holding mu
// for reading, which excludes the mark's writers, and flushes holding no mu.
// Its caller must hold commitMu and the commit gate for writing and no other
// lock, so that no truncate can mark a file once the list is taken, and a pass
// that succeeds leaves none marked (§3, §5; ADR 0023 §2, §4).
//
// TLA+: docs/tla/CommitProtocol.tla Flush
func (f *FS) settleAll(ctx context.Context) error {
	var (
		ids   []uint64
		files []*openFile
	)
	f.mu.RLock()
	for id, of := range f.open {
		if of.unsettled {
			ids = append(ids, id)
			files = append(files, of)
		}
	}
	f.mu.RUnlock()

	for i, of := range files {
		if err := f.flushOpen(ctx, ids[i], of); err != nil {
			return err
		}
	}
	return nil
}

// Commit stores one file's data and then commits the namespace.
//
// TLA+: docs/tla/NfsDurability.tla OwnCommit, OwnCommitFails
func (f *FS) Commit(ctx context.Context, h vfs.Handle, off uint64, count uint32) error {
	f.mu.RLock()
	n, err := f.resolve(h)
	if err != nil {
		f.mu.RUnlock()
		return err
	}
	id := n.ID
	f.mu.RUnlock()

	if err := f.commitFile(ctx, id); err != nil {
		return err
	}
	// COMMIT promises the data is on stable storage. For this filesystem that
	// means both the chunks and the namespace that names them are stored, so
	// a full commit is required.
	return f.Sync(ctx)
}
