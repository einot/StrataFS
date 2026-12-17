package blobfs

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"maps"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"strata/internal/store"
	"strata/internal/vfs"
)

// maxRootBytes is the most bytes that a root pointer may have. One is about 300
// bytes long (ADR 0051 §2, Assumption 1).
const maxRootBytes = 64 << 10

// rootLimit returns the context for a read of the root pointer, and for that
// read alone: a snapshot has no such limit.
//
// Spec: docs/adr/0051-what-a-bucket-says-is-checked-before-it-is-used.md §2
func rootLimit(ctx context.Context) context.Context {
	return store.WithMaxBytes(ctx, maxRootBytes)
}

// loadOrInit reads the current namespace from the bucket. A bucket with no
// root pointer holds no filesystem. A writable mount creates an empty one
// there only if one List of the whole bucket shows no object at all;
// otherwise it refuses, having written nothing, with an error that wraps
// ErrBucketNotEmpty or the List's error. A read-only mount refuses without
// listing (ADR 0011 §1, §2; ADR 0039 §1, §2).
//
// A root pointer of format version 2 is checked against what it names: its
// key must carry a digest, the bytes read must hash to it, and the snapshot's
// version, epoch and fsid must agree with the root pointer's. One of format
// version 1 carries no digest and is loaded unverified, with a warning, and a
// writable mount marks the namespace dirty so that its next commit writes
// format 2. A refused load adopts nothing and writes nothing (ADR 0038 §3,
// §4).
//
// Spec: docs/adr/0038-a-snapshots-key-names-its-digest-and-a-mount-verifies-what-it-loads.md §3, §4, §7; docs/adr/0039-a-filesystem-is-created-only-in-an-empty-bucket.md §1, §2
// Spec: docs/adr/0051-what-a-bucket-says-is-checked-before-it-is-used.md §2, §5
//
// TLA+: docs/tla/CommitProtocol.tla GetRoot, RefuseEmpty, RefuseNonEmpty, InitEmpty, GetSnapshot, Mutate
func (f *FS) loadOrInit(ctx context.Context) error {
	// Name the store as the embedder gave it, not New's wrapper, whose name
	// only adds " (read-only)" to it.
	storeName := func() string {
		if ro, ok := f.store.(store.ReadOnly); ok {
			return ro.Store.Name()
		}
		return f.store.Name()
	}

	// The body and the ETag come from one response (ADR 0020 §1). The next
	// commit compare-and-swaps against this ETag, so it must be the ETag of
	// the root pointer this namespace descends from: one taken from a second
	// read could belong to a newer root pointer another mount swapped in
	// meanwhile, and our swap would then silently replace that mount's commit
	// instead of failing and diverging.
	raw, etag, err := f.store.GetWithETag(rootLimit(ctx), rootKey)
	if errors.Is(err, store.ErrNotFound) {
		if f.mode.State() == mountReadOnly {
			return fmt.Errorf("blobfs: %s holds no filesystem, and a read-only mount does not create one", storeName())
		}
		// No root pointer does not mean nothing is there: a bucket holding a
		// stray object, or a filesystem whose root pointer was lost, must not
		// have an empty filesystem laid over it (ADR 0039 §1). New runs this
		// before the FS is shared, so no lock is needed.
		objs, err := f.store.List(ctx, "", "", 1)
		if err != nil {
			return fmt.Errorf("blobfs: %s holds no root pointer, and listing it to see whether it is empty failed, so nothing was written: %w",
				storeName(), err)
		}
		if len(objs) > 0 {
			return fmt.Errorf("%w: %s holds no root pointer but holds %s, and a filesystem is created only in an empty bucket; nothing was written",
				ErrBucketNotEmpty, storeName(), strconv.QuoteToASCII(objs[0].Key))
		}
		return f.initEmpty(ctx)
	}
	if err != nil {
		return fmt.Errorf("read root pointer: %w", err)
	}

	rp, err := decodeRootPointer(raw)
	if err != nil {
		return err
	}
	legacy := rp.Version == 1

	// An empty rootETag means "no root", so keeping an empty ETag here would
	// make the first commit create-only against a root that exists,
	// misreporting a second writer. Nothing is at stake yet, so refuse and name the cause
	// (ADR 0020 §2, Assumption 3).
	if etag == "" {
		return fmt.Errorf("blobfs: %s returned no ETag for the root pointer, so commits cannot be compare-and-swapped", storeName())
	}

	keyEpoch, digest, err := checkSnapshotKey(rp)
	if err != nil {
		return err
	}

	snapRaw, err := f.store.Get(ctx, rp.Snapshot)
	if err != nil {
		return fmt.Errorf("read snapshot %s: %w", rp.Snapshot, err)
	}
	snap, err := checkSnapshotBytes(snapRaw, rp, keyEpoch, digest)
	if err != nil {
		return err
	}
	if snap.ChunkSize != f.chunkSize {
		// The chunk size is baked into how offsets map to chunks, so an
		// existing filesystem's value wins over the flag.
		f.log.Info("adopting chunk size from existing filesystem",
			"existing", snap.ChunkSize, "requested", f.chunkSize)
		f.chunkSize = snap.ChunkSize
	}

	f.inodes = snap.Inodes
	f.nextIno = snap.NextIno
	f.epoch = snap.Epoch
	f.fsid = rp.FSID
	f.rootETag = etag
	f.rootSnapshot = rp.Snapshot

	if _, ok := f.inodes[rootInodeID]; !ok {
		return errors.New("snapshot has no root inode")
	}
	if legacy {
		// Marking the namespace dirty, rather than committing here, lets the
		// commit's own retry and doubt handling carry the upgrade, so a
		// transient store error cannot fail a mount. A read-only mount writes
		// nothing, so it is not marked, and warns on every load (ADR 0038 §4,
		// §7; Assumptions 1, 8).
		readOnly := f.mode.State() == mountReadOnly
		upgrade := "the next commit writes format version 2"
		if readOnly {
			upgrade = "none: a read-only mount writes nothing"
		}
		f.log.Warn("root pointer is format version 1: its snapshot carries no digest and was loaded unverified",
			"snapshot", rp.Snapshot, "epoch", snap.Epoch, "upgrade", upgrade)
		if !readOnly {
			f.mu.Lock()
			f.markDirty()
			f.mu.Unlock()
		}
	}
	f.log.Info("mounted existing filesystem",
		"epoch", f.epoch, "inodes", len(f.inodes), "chunk_size", f.chunkSize)
	return nil
}

// unknownFormatError is what decodeRootPointer returns for a root pointer of a
// format version this build does not read. It is a type so that the commands
// can tell it from damage.
type unknownFormatError struct{ version int }

func (e unknownFormatError) Error() string {
	return fmt.Sprintf("bucket holds format version %d; this build reads versions 1 and 2, and writes 2", e.version)
}

// decodeRootPointer decodes the root pointer's bytes and checks that this
// build reads its format version. A mount and the commands share it, so that
// they agree on what is damaged. Its errors wrap no integrity sentinel.
//
// Spec: docs/adr/0038-a-snapshots-key-names-its-digest-and-a-mount-verifies-what-it-loads.md §3; docs/adr/0046-admin-commands-read-the-bucket-and-never-write-it.md §7
//
// TLA+: docs/tla/CommitProtocol.tla GetRoot
func decodeRootPointer(raw []byte) (rootPointer, error) {
	var rp rootPointer
	if err := json.Unmarshal(raw, &rp); err != nil {
		return rootPointer{}, fmt.Errorf("parse root pointer: %w", err)
	}
	// A version above 2 may be a newer build's bucket rather than damage, so
	// this error wraps no integrity sentinel (ADR 0038 §3, Assumption 11).
	if !readsVersion(rp.Version) {
		return rootPointer{}, unknownFormatError{rp.Version}
	}
	return rp, nil
}

// checkSnapshotKey checks the shape of the key that rp names against rp's
// format version, and returns the epoch and the digest in the key. A key of
// format version 1 has no digest, and gives 0 and "".
//
// Spec: docs/adr/0038-a-snapshots-key-names-its-digest-and-a-mount-verifies-what-it-loads.md §3; docs/adr/0046-admin-commands-read-the-bucket-and-never-write-it.md §7
//
// TLA+: docs/tla/CommitProtocol.tla GetRoot
func checkSnapshotKey(rp rootPointer) (epoch uint64, digest string, err error) {
	// The version and the key's shape must agree. '1' and '2' differ by one
	// bit, so a format-2 root pointer with its version flipped would otherwise
	// skip the digest, and one naming a key without a digest would have
	// nothing to verify against (ADR 0038 §3 step 5, §4; Assumption 6).
	epoch, digest, ok := parseSnapshotKey(rp.Snapshot)
	if rp.Version == 1 {
		if ok {
			return 0, "", fmt.Errorf("root pointer of format version 1 names snapshot %q, which has format 2's shape: %w",
				rp.Snapshot, ErrNamespaceIntegrity)
		}
		return 0, "", nil
	}
	if !ok {
		return 0, "", fmt.Errorf("root pointer of format version 2 names snapshot %q, which carries no digest: %w",
			rp.Snapshot, ErrNamespaceIntegrity)
	}
	return epoch, digest, nil
}

// checkSnapshotBytes checks raw, the bytes stored under the key that rp names,
// against epoch and digest, which checkSnapshotKey gave, and against rp, and
// returns the snapshot they decode to. Under a root pointer of format version
// 1 it only decodes them.
//
// Spec: docs/adr/0038-a-snapshots-key-names-its-digest-and-a-mount-verifies-what-it-loads.md §3; docs/adr/0046-admin-commands-read-the-bucket-and-never-write-it.md §7
//
// TLA+: docs/tla/CommitProtocol.tla GetSnapshot
func checkSnapshotBytes(raw []byte, rp rootPointer, epoch uint64, digest string) (*snapshot, error) {
	legacy := rp.Version == 1
	// Checked before the bytes are decompressed, so that the decompressor
	// reads only bytes their writer wrote (ADR 0038 §3 step 7; Assumption 3).
	if !legacy {
		if err := checkSnapshotDigest(rp.Snapshot, raw, digest); err != nil {
			return nil, err
		}
	}
	snap, err := decodeSnapshot(raw)
	if err != nil {
		return nil, fmt.Errorf("decode snapshot %s: %w", rp.Snapshot, err)
	}
	// Every root-pointer field a mount acts on is checked against the
	// snapshot the digest authenticates, in this order, so that one damaged
	// bucket gives one error (ADR 0038 §2, §3 step 9; Assumption 16). A
	// format-1 load checks none of them: that is the gap accepted (§4).
	if !legacy {
		if snap.Version != snapshotVersion {
			return nil, fmt.Errorf("snapshot %s holds format version %d, but the root pointer naming it is format version 2: %w",
				rp.Snapshot, snap.Version, ErrNamespaceIntegrity)
		}
		if rp.Epoch != epoch || snap.Epoch != epoch {
			return nil, fmt.Errorf("snapshot %s does not match the root pointer: epoch %d in the root pointer, %d in the key, %d in the snapshot: %w",
				rp.Snapshot, rp.Epoch, epoch, snap.Epoch, ErrNamespaceIntegrity)
		}
		if rp.FSID != snap.FSID {
			return nil, fmt.Errorf("snapshot %s does not match the root pointer: fsid %d in the root pointer, %d in the snapshot: %w",
				rp.Snapshot, rp.FSID, snap.FSID, ErrNamespaceIntegrity)
		}
	}
	return snap, nil
}

// checkSnapshotDigest checks raw, the bytes stored under key, against digest,
// the one in key.
//
// Spec: docs/adr/0038-a-snapshots-key-names-its-digest-and-a-mount-verifies-what-it-loads.md §3
func checkSnapshotDigest(key string, raw []byte, digest string) error {
	sum := sha256.Sum256(raw)
	if got := hex.EncodeToString(sum[:]); got != digest {
		return fmt.Errorf("snapshot %s failed verification: the bucket returned %d bytes hashing to %s, and its key names %s: %w",
			key, len(raw), got, digest, ErrNamespaceIntegrity)
	}
	return nil
}

// initEmpty creates a brand-new filesystem: a single root directory, committed
// with If-None-Match so that two processes racing to initialize the same bucket
// cannot both win. It is reached only by a writable mount, and only after
// loadOrInit's List has shown the bucket empty (ADR 0011 §2; ADR 0039 §1).
// It calls seal, encodeSealed and commitSealed in that order, holding nothing.
//
// Spec: docs/adr/0060-a-commit-copies-the-namespace-under-the-lock-and-encodes-the-copy-outside-it.md §2
//
// TLA+: docs/tla/CommitProtocol.tla InitEmpty
func (f *FS) initEmpty(ctx context.Context) error {
	now := time.Now()
	root := &inode{
		ID:      rootInodeID,
		Gen:     1,
		Type:    2, // vfs.TypeDir
		Mode:    0o755,
		UID:     f.ownerUID,
		GID:     f.ownerGID,
		NLink:   2,
		Entries: map[string]uint64{},
		ATimeNS: now.UnixNano(),
		MTimeNS: now.UnixNano(),
		CTimeNS: now.UnixNano(),
	}
	f.inodes = map[uint64]*inode{rootInodeID: root}
	f.nextIno = rootInodeID + 1
	f.epoch = 0
	f.fsid = fsidFor(f.store.Name())
	f.rootETag = "" // If-None-Match: * on first commit
	f.rootSnapshot = ""

	f.log.Info("initializing new filesystem", "bucket", f.store.Name())
	// Nothing runs beside New, so this commit takes neither commitMu nor the
	// commit gate; seal and commitSealed take mu themselves, and encodeSealed
	// takes no lock (ADR 0023 §2; ADR 0060 §2).
	s, err := f.seal()
	if err != nil {
		return err
	}
	if err := f.encodeSealed(s); err != nil {
		return err
	}
	return f.commitSealed(ctx, s)
}

// fsidFor derives a stable filesystem ID from the bucket name, so the
// same bucket presents the same fsid across mounts.
func fsidFor(name string) uint64 {
	h := fnv.New64a()
	h.Write([]byte(name))
	return h.Sum64()
}

// Sync writes the current namespace to the bucket and atomically
// swaps the root pointer to it.
//
// The ordering matters and is the whole durability argument: every chunk a
// snapshot mentions is uploaded before the snapshot is written, and the
// snapshot is written before the root pointer moves. A crash at any point
// leaves unreferenced objects behind, never a root pointer that names data
// which does not exist. Readers only ever see the old tree or the new one.
//
// It runs in steps (ADR 0012 §2; ADR 0023 §2). A first pass, flushAll,
// holding no lock. Then, holding commitMu until it returns, the top of the
// commit, holding neither mu nor the gate across any store call: a clean
// namespace returns nil, a diverged mount is refused, and a root in doubt is
// settled. Then, holding the commit gate for writing, a settle pass that
// flushes every file a truncate left unsettled, and the seal, which copies the
// namespace. Then, the gate released, the encode of that copy, holding
// commitMu alone (ADR 0060 §2). Then the flight, which makes the commit's
// store calls holding neither mu nor the gate. The gate is held from the end
// of the first pass until the seal, its commit phase, so a truncate is in the
// commit whole if it returned before the phase began and not at all otherwise
// (§1, Rule D). An error from either pass, or from the encode, commits
// nothing.
//
// commitMu keeps one commit of the mount in flight at a time. A change made
// during the flight is not in that commit and leaves the namespace dirty, so
// a Sync queued behind it commits exactly what it missed (ADR 0023 §3, §4).
//
// A closed mount is refused, having written nothing, at the top and again once
// commitMu is held. The second check is the one that counts: Close fires
// holding commitMu, so a Sync that waited for it sees the mount Closed, and no
// snapshot or root pointer is written after the final commit (ADR 0033 §5).
//
// Spec: docs/adr/0033-a-clean-shutdown-answers-no-call-after-its-final-commit.md §5
//
// TLA+: docs/tla/CommitProtocol.tla Flush, ProbeOurs, ProbeUnchanged, ProbeTheirs, ProbeFailed
// TLA+: docs/tla/NfsDurability.tla OwnCommit, OwnCommitFails
func (f *FS) Sync(ctx context.Context) error {
	if f.mode.State() == mountClosed {
		return errMountClosed
	}
	if err := f.syncFirstPass(ctx); err != nil {
		return err
	}

	// Taken holding no lock, as the lock order requires (ADR 0023 §4).
	f.commitMu.Lock()
	defer f.commitMu.Unlock()
	return f.syncCommit(ctx)
}

// Close makes the final commit and closes the mount: Sync's first pass, then,
// holding commitMu, Sync's commit, and, still holding commitMu, the Fire of
// mountClose in a hold of mu for writing. It fires whatever the commit's
// outcome, a failed first pass, a clean namespace, a diverged mount's refusal
// and a read-only mount included: the process is exiting, and a mount left
// Writable after a failed final commit would let a straggler's commit follow
// it. Firing before commitMu is released is what keeps a Sync queued on it
// from committing after the final commit (ADR 0033 §5, Assumption 8).
//
// A closed mount answers an error matching vfs.ErrJukebox, having written
// nothing. Otherwise Close returns the commit's error, or the first pass's,
// and nil when the commit succeeded or there was nothing to commit.
//
// Spec: docs/adr/0033-a-clean-shutdown-answers-no-call-after-its-final-commit.md §5
//
// TLA+: docs/tla/NfsDurability.tla FinalCommit
// TLA+: docs/tla/CommitProtocol.tla Flush, ProbeOurs, ProbeUnchanged, ProbeTheirs, ProbeFailed
func (f *FS) Close(ctx context.Context) (err error) {
	if f.mode.State() == mountClosed {
		return errMountClosed
	}
	err = f.syncFirstPass(ctx)

	f.commitMu.Lock()
	defer f.commitMu.Unlock()
	if err == nil {
		err = f.syncCommit(ctx)
	}

	f.mu.Lock()
	defer f.mu.Unlock()
	// A Close that waited on commitMu behind another finds the mount Closed
	// and fires nothing: syncCommit has already refused it.
	if f.mode.State() == mountClosed {
		return err
	}
	if from, _, ferr := f.mode.Fire(mountClose); ferr != nil {
		f.log.Error("mount mode: illegal transition",
			"machine", mountModes.Name(), "from", from.String(), "event", mountClose.String(), "err", ferr)
		return errors.Join(err, ferr)
	}
	return err
}

// errMountClosed is what Sync and Close answer once Close has made the final
// commit (ADR 0033 §5).
var errMountClosed = fmt.Errorf("blobfs: the mount is closed, its final commit made: %w", vfs.ErrJukebox)

// syncFirstPass is Sync's first pass, flushAll, made holding no lock.
//
// TLA+: docs/tla/CommitProtocol.tla Flush
func (f *FS) syncFirstPass(ctx context.Context) error {
	// Buffered file data must be stored before the namespace that
	// references it. This happens before mu is taken because flushing acquires
	// per-file locks, which must never be taken while holding mu. It happens
	// before the gate and commitMu are taken so that size changes do not wait
	// for it (ADR 0012 Assumption 7), and so that a Sync queued behind a commit
	// in flight overlaps it with its own first pass (ADR 0023 §3).
	if err := f.flushAll(ctx); err != nil {
		return fmt.Errorf("flush pending writes: %w", err)
	}
	return nil
}

// syncCommit is Sync's commit, everything after its first pass: the refusal
// of a closed mount, the top of the commit, the settle pass and the seal under
// the commit gate, then the encode with the gate released, then the flight.
// Caller must hold commitMu and no other lock.
//
// Spec: docs/adr/0060-a-commit-copies-the-namespace-under-the-lock-and-encodes-the-copy-outside-it.md §2, §4
//
// TLA+: docs/tla/CommitProtocol.tla Flush, ProbeOurs, ProbeUnchanged, ProbeTheirs, ProbeFailed
// TLA+: docs/tla/NfsDurability.tla OwnCommit, OwnCommitFails
func (f *FS) syncCommit(ctx context.Context) error {
	// Before FS.dirty is read, so that a Sync queued behind Close writes
	// nothing, even on a namespace a straggler has dirtied since (ADR 0033 §5).
	if f.mode.State() == mountClosed {
		return errMountClosed
	}

	// A flag read true stays true until this Sync's own apply, since only an
	// apply clears it and commitMu serialises applies; one read false leaves
	// no file unsettled, so returning before the settle pass skips nothing
	// (ADR 0023 Assumption 7).
	f.mu.RLock()
	dirty, knowledge := f.dirty, f.rootKnowledge.State()
	f.mu.RUnlock()
	if !dirty {
		return nil
	}
	// Refused before the probe, so that a diverged mount reads nothing, as it
	// stores nothing (ADR 0023 §2; ADR 0014 §11, M7). The mode moves to
	// Diverged only in resolveRoot, on a read of the root pointer that shows
	// another writer (ADR 0014 §7; ADR 0022 §1, §2), and to Closed only in
	// Close, which holds commitMu and so cannot move it under this check.
	if f.mode.State() == mountDiverged {
		return errors.New("filesystem diverged: another writer committed to this bucket; remount to continue")
	}

	// A root in doubt is settled before anything is written, so that an
	// in-doubt mount neither uploads a snapshot nor swaps against an ETag it
	// cannot trust. It is settled before the gate, since the probe is a store
	// call. Adoption here leaves f.dirty and the prune pass alone: the commit
	// that follows writes the namespace as it stands, at the adopted epoch plus
	// one (ADR 0022 §3, §4; Assumption 9; ADR 0023 Assumption 6).
	if knowledge == rootInDoubt {
		switch f.resolveRoot(ctx) {
		case probeFailed:
			// The read's error, if any, is in the record resolveRoot logged: its
			// pinned signature returns the verdict alone.
			return errors.New("commit refused: the root pointer is in doubt since an earlier write of it, and the read that would settle it decided nothing")
		case probeTheirs:
			return errCommitConflict
		}
	}

	// The gate is released by defer, on every return and on a panic, before
	// any of the commit's own store calls: its commit phase ends at the seal
	// (ADR 0023 §2, Assumption 4).
	s, err := func() (*sealedCommit, error) {
		f.commitGate.Lock()
		defer f.commitGate.Unlock()
		if err := f.settleAll(ctx); err != nil {
			return nil, fmt.Errorf("settle truncated files: %w", err)
		}
		return f.seal()
	}()
	if err != nil {
		return err
	}
	// The encode runs with the gate released, so that a size change waits for
	// the seal's copy and not for the encode (ADR 0060 §2, §4).
	if err := f.encodeSealed(s); err != nil {
		return err
	}
	return f.commitSealed(ctx, s)
}

// sealedCommit is one commit attempt as the seal fixed it. The seal sets
// epoch, snap, rp, rootETag and changes in its hold of FS.mu. encodeSealed
// sets key, body and rpBody after that hold, and then sets snap to nil
// (ADR 0023 §2, §3; ADR 0060 §2).
type sealedCommit struct {
	epoch    uint64      // FS.epoch + 1 at the seal
	snap     *snapshot   // the seal's copy of the namespace; nil once encoded
	rp       rootPointer // the root pointer as the seal fixed it, every field but Snapshot
	key      string      // the snapshot key, with its nonce and digest
	body     []byte      // the encoded snapshot
	rpBody   []byte      // the encoded root pointer naming key
	rootETag string      // FS.rootETag at the seal: the swap's condition
	changes  uint64      // FS.changes at the seal: the guard's reference
}

// seal takes mu for writing and fixes one commit attempt: it refuses while any
// file is unsettled (ADR 0012 §4), copies the namespace, and copies epoch,
// rootETag and changes out of the hold. It encodes nothing and makes no store
// call. Caller must hold commitMu and the commit gate for writing, or run
// before the FS is shared, and must not hold mu.
//
// The attempt it fixes writes format version 2: the body carries the mount's
// fsid, and encodeSealed ends the key in the SHA-256 of the encoded body, so
// it is fixed before the snapshot's Put and the root pointer names the bytes
// as well as the epoch (ADR 0038 §1, §5).
//
// The unsettled-file refusal stores nothing. Sync's settle pass makes it
// impossible, so a refusal means a path changed a chunk list without the
// commit gate, and is logged as the bug it is rather than committed as a
// silent exposure of removed bytes (ADR 0012 §1, Rule C; §4).
//
// Spec: docs/adr/0038-a-snapshots-key-names-its-digest-and-a-mount-verifies-what-it-loads.md §1, §5
// Spec: docs/adr/0060-a-commit-copies-the-namespace-under-the-lock-and-encodes-the-copy-outside-it.md §1, §2, §3
//
// TLA+: docs/tla/CommitProtocol.tla PutSnapshot
func (f *FS) seal() (*sealedCommit, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	for id, of := range f.open {
		if of.unsettled {
			f.log.Error("commit refused: a truncated file is unsettled",
				"inode", id, "epoch", f.epoch)
			return nil, fmt.Errorf("commit refused: inode %d is unsettled since a truncate, so the snapshot could name bytes it removed", id)
		}
	}

	// The copy, not f.inodes, goes to the encode, which runs after this hold
	// is released and must read nothing a change can write (ADR 0060 §3).
	epoch := f.epoch + 1
	snap := &snapshot{
		Version:   snapshotVersion,
		Epoch:     epoch,
		NextIno:   f.nextIno,
		ChunkSize: f.chunkSize,
		Inodes:    cloneInodes(f.inodes),
		CreatedNS: time.Now().UnixNano(),
		FSID:      f.fsid,
	}

	// Snapshot is left empty: the key needs the body's digest, and
	// encodeSealed sets it.
	rp := rootPointer{
		Version:   snapshotVersion,
		Epoch:     epoch,
		FSID:      f.fsid,
		WrittenNS: time.Now().UnixNano(),
		Writer:    f.writerID,
	}

	return &sealedCommit{
		epoch:    epoch,
		snap:     snap,
		rp:       rp,
		rootETag: f.rootETag,
		changes:  f.changes,
	}, nil
}

// encodeSealed encodes s.snap, draws the nonce, takes the digest, builds
// s.key, marshals the root pointer into s.rpBody, and sets s.snap to nil. It
// takes no lock and reads no field that mu guards. Caller must hold commitMu,
// or run before the FS is shared, and must hold neither mu nor the gate.
//
// Spec: docs/adr/0060-a-commit-copies-the-namespace-under-the-lock-and-encodes-the-copy-outside-it.md §2, §5, §6
//
// TLA+: docs/tla/CommitProtocol.tla PutSnapshot
func (f *FS) encodeSealed(s *sealedCommit) error {
	encode := encodeSnapshot
	if f.encodeSnap != nil {
		encode = f.encodeSnap
	}
	body, err := encode(s.snap)
	if err != nil {
		return fmt.Errorf("encode snapshot: %w", err)
	}

	// The snapshot key includes random bytes so that two writers racing to
	// commit the same epoch cannot overwrite each other's snapshot; only one
	// of them will win the root-pointer swap. The digest follows the epoch and
	// the nonce, so string order is still epoch order, then nonce order (ADR
	// 0038 §1).
	var nonce [6]byte
	rand.Read(nonce[:])
	sum := sha256.Sum256(body)
	key := fmt.Sprintf("%s%020d-%s-%s.json.gz", snapshotPrefix, s.epoch, hex.EncodeToString(nonce[:]),
		hex.EncodeToString(sum[:]))

	rp := s.rp
	rp.Snapshot = key
	rpBody, err := json.Marshal(rp)
	if err != nil {
		return err
	}

	s.key = key
	s.body = body
	s.rpBody = rpBody
	// Dropped so that the copy can be collected before the snapshot's Put
	// (ADR 0060 §5).
	s.snap = nil
	return nil
}

// cloneInodes returns a copy of m that shares no memory a change to the
// namespace can write: a new map, a new inode for each entry, and new Entries
// and Chunks (ADR 0060 §3). Caller must hold mu.
//
// Spec: docs/adr/0060-a-commit-copies-the-namespace-under-the-lock-and-encodes-the-copy-outside-it.md §3
func cloneInodes(m map[uint64]*inode) map[uint64]*inode {
	out := make(map[uint64]*inode, len(m))
	for id, n := range m {
		if n == nil {
			out[id] = nil
			continue
		}
		c := *n
		c.Entries = maps.Clone(n.Entries)
		c.Chunks = slices.Clone(n.Chunks)
		out[id] = &c
	}
	return out
}

// commitSealed is a commit's flight: its snapshot Put, its swap of the root
// pointer, and on the swap's outcome the probe, the reclaim or the fallback,
// every one made holding no mu and no commit gate (ADR 0023 §1, §2); then,
// holding mu for writing, the Fire the outcome calls for and applyLocked on
// success. Caller must hold commitMu, or run before the FS is shared, and
// must hold neither mu nor the gate.
//
// Nothing it decides reads the namespace: the snapshot and the root pointer
// are bytes encodeSealed made from the seal's copy, and the swap conditions on
// s.rootETag, the seal's copy. Between the seal and the swap nothing writes
// FS.rootETag, since only an apply and a probe's verdict write it and commitMu
// serialises both (ADR 0023 §2, §5; ADR 0060 §2).
//
// Every write of the root pointer whose reply does not give the root
// pointer's ETag leaves the root in doubt, and resolveRoot reads it once in
// the same call. A read that decides nothing leaves the doubt for the next
// commit, which settles it before it writes anything (ADR 0022 §3, §4).
//
// Spec: docs/adr/0038-a-snapshots-key-names-its-digest-and-a-mount-verifies-what-it-loads.md §6
// Spec: docs/adr/0051-what-a-bucket-says-is-checked-before-it-is-used.md §2
//
// TLA+: docs/tla/CommitProtocol.tla PutSnapshot, SwapOK, SwapReplyLost, SwapFailed, SwapConflict, SwapNoETag, SwapUnsupported, FallbackPut, FallbackHead, SwapUnknown, ProbeOurs, ProbeUnchanged, ProbeTheirs, ProbeFailed
func (f *FS) commitSealed(ctx context.Context, s *sealedCommit) error {
	if err := f.store.Put(ctx, s.key, s.body); err != nil {
		return fmt.Errorf("write snapshot: %w", err)
	}

	// A write of the root pointer whose reply gives its ETag leaves the root
	// known. Every other outcome leaves it in doubt, and one read then decides
	// it (ADR 0022 §1, §4). For such an outcome the cases below set what the
	// commit returns when the read shows the root pointer unchanged and when it
	// decides nothing; a read that shows ours is success, and one that shows
	// theirs the conflict. oldErr is what the commit returned for the outcome
	// before ADR 0022, and is returned again if the doubt cannot be raised, so
	// that the mount is left as that code left it; nil there is the success
	// path, as a reply without an ETag was then taken.
	var (
		doubt        bool
		oldErr       error
		unchangedErr error
		failedErr    error
	)
	newETag, err := f.store.PutIfMatch(ctx, rootKey, s.rpBody, s.rootETag)
	switch {
	case err == nil && newETag != "":
		// The root is known: the success path follows.
	case err == nil:
		// Applied, with no ETag in the reply (#103). Keeping "" would make the
		// next swap create-only against a root pointer that exists, which fails
		// and diverges the mount with no other writer (ADR 0022 §5).
		doubt = true
		unchangedErr = errNoETagUnchanged
		failedErr = errNoETagInDoubt
	case errors.Is(err, store.ErrPrecondition):
		// A 412 or a 409 does not say who holds the root pointer: a 409 can
		// answer a request that merely met another, and a store or a proxy can
		// refuse a condition that held. So no refusal alone diverges the mount;
		// the read that follows does, if it shows another writer's root pointer
		// (ADR 0022 §1; Assumption 2).
		doubt = true
		oldErr = errCommitConflict
		unchangedErr = fmt.Errorf("swap root pointer: %w", err)
		failedErr = fmt.Errorf("swap root pointer: refused, and the root pointer is in doubt until a read of it succeeds: %w", err)
	case errors.Is(err, store.ErrUnsupported) && !f.fallbackAllowed():
		// One 501 says nothing about the next request, and only the operator
		// can assert that no second writer exists, so without the opt-in the
		// commit fails here and writes nothing more. The mount stays writable
		// and dirty, and its next commit tries the swap again (ADR 0021 §1, §2).
		//
		// The snapshot uploaded above is then named by no root pointer, and no
		// prune pass reaches it while the root pointer stands still, so it is
		// reclaimed: otherwise a store that answers every swap 501 gains an
		// orphan per attempt. A 501 is taken to change nothing, but the Delete
		// waits on one read of the root pointer that positively shows another
		// root rather than on that assumption, since deleting a snapshot the
		// root names would leave a bucket no mount can load. The reclaim
		// changes neither the error returned nor any field of the FS. It is the
		// module's R12 (ADR 0021 §2, the reclaim; Assumptions 21, 22, 26).
		//
		// Only a read that positively shows a root pointer other than the
		// attempt's confirms that the 501 changed nothing. Any other read leaves
		// the root in doubt, settled by the probe that follows, so that a 501
		// that took effect is adopted rather than diverging the mount at its
		// next swap. The reclaim's own read stays a Get (ADR 0022 §4, §5;
		// Assumption 11).
		//
		// The read and the Delete run holding no lock, as the commit's other
		// store calls do, and read no field of the FS: s.key is the attempt's,
		// and the guard is a function of the body read (ADR 0023 §6). The
		// record's our_epoch is taken from the seal for the same reason: s.epoch
		// is FS.epoch + 1 there, and nothing moves FS.epoch before this
		// commit's own apply, since commitMu serialises every writer of it.
		f.log.Error("commit refused: the store does not support conditional writes, and this mount may not write the root pointer unconditionally",
			"our_epoch", s.epoch-1, "attempted", s.epoch)
		refusal := fmt.Errorf("swap root pointer: the store does not support conditional writes, and this mount may not write the root pointer unconditionally: %w", err)
		raw, rerr := f.store.Get(rootLimit(ctx), rootKey)
		var cur rootPointer
		if rerr == nil {
			// A body that does not decode is treated as a failed read: nothing
			// it says can show that the root names another key.
			rerr = json.Unmarshal(raw, &cur)
		}
		// A body that is JSON but no root pointer, as null, {} or an error
		// document served with 200 are, decodes with an empty Snapshot, and a
		// root pointer of another format version is not one this build
		// understands; neither shows which key the root names, so neither
		// may lead to a Delete (ADR 0021 Assumption 26). Format 1 is one it
		// understands: a mount loaded from it descends from a format-1 key
		// until its first commit lands (ADR 0038 §6).
		understood := rerr == nil && readsVersion(cur.Version) && cur.Snapshot != ""
		switch {
		case errors.Is(rerr, store.ErrNotFound) || (understood && cur.Snapshot != s.key):
			if derr := f.store.Delete(ctx, s.key); derr != nil {
				// The orphan stays for a later prune pass (ADR 0019 §3).
				f.log.Debug("could not reclaim a refused commit's snapshot", "key", s.key, "err", derr)
			}
			return refusal
		case understood:
			// The store applied a write it answered 501. The probe below reads
			// the root pointer again and adopts the attempt.
			f.log.Error("a root-pointer swap the store answered as unsupported took effect: the root pointer names the refused commit's snapshot, which is kept",
				"snapshot", s.key, "attempted", s.epoch)
		case rerr == nil:
			f.log.Debug("the root pointer read is not a root pointer this build understands, so a refused commit's snapshot is kept",
				"key", s.key, "version", cur.Version, "snapshot", cur.Snapshot)
		default:
			f.log.Debug("could not read the root pointer, so a refused commit's snapshot is kept", "key", s.key, "err", rerr)
		}
		doubt = true
		oldErr, unchangedErr, failedErr = refusal, refusal, refusal
	case errors.Is(err, store.ErrUnsupported):
		// A backend without conditional writes cannot give us safe single-writer
		// detection. Fall back to an unconditional write and say so clearly.
		f.log.Warn("backend lacks conditional writes; concurrent mounts are unsafe")
		if perr := f.store.Put(ctx, rootKey, s.rpBody); perr != nil {
			// S3.Put is retried, so a Put that returned an error may have taken
			// effect (ADR 0022 Assumption 12).
			werr := fmt.Errorf("write root pointer: %w", perr)
			doubt = true
			oldErr, unchangedErr, failedErr = werr, werr, werr
		} else if info, herr := f.store.Head(ctx, rootKey); herr == nil && info.ETag != "" {
			newETag = info.ETag
		} else {
			// Written, with its ETag unknown, as a swap reply without one is.
			doubt = true
			unchangedErr = errNoETagUnchanged
			failedErr = errNoETagInDoubt
		}
	default:
		// An untyped error or a transport error: the request may have taken
		// effect with its reply lost (ADR 0022 §1, route 1).
		doubt = true
		oldErr = fmt.Errorf("swap root pointer: %w", err)
		unchangedErr = oldErr
		failedErr = fmt.Errorf("swap root pointer: the outcome is in doubt until a read of the root pointer settles it: %w", err)
	}

	// Every store call of the case above has returned, so what follows holds
	// mu for writing only to fire the machine and apply the outcome, and
	// releases it before resolveRoot's read. Each hold is released by defer,
	// so that a panic underneath (a log handler) cannot leave mu held: the
	// RPC layer recovers a handler's panic and keeps serving, and a mount
	// whose mu is never released answers nothing (ADR 0023 §2, Assumption 31).
	if !doubt {
		f.mu.Lock()
		defer f.mu.Unlock()
		// A self-loop. A Fire that fails is logged and the success path follows
		// anyway, since the store applied the write (ADR 0022 §4; ADR 0014
		// Assumption 38).
		if from, _, ferr := f.rootKnowledge.Fire(rootSwapOK); ferr != nil {
			f.logRootFire(from, rootSwapOK, ferr)
		}
		f.applyLocked(s, newETag)
		return nil
	}

	// The doubt is raised in a hold of its own, a closure, since the function
	// goes on to resolveRoot's read, which must not run under mu.
	settled, serr := func() (bool, error) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.doubtKey = s.key
		from, _, ferr := f.rootKnowledge.Fire(rootSwapUnknown)
		if ferr == nil {
			return false, nil
		}
		// Unreachable: the top of the commit settled any doubt. No read is
		// made, and the outcome is answered as it was before ADR 0022, in this
		// same hold; the mode is not moved, since only resolveRoot moves it
		// (ADR 0022 §2, §4; ADR 0023 Assumption 27).
		f.logRootFire(from, rootSwapUnknown, ferr)
		f.doubtKey = ""
		if oldErr != nil {
			return true, oldErr
		}
		// The success path with "" as FS.rootETag, as ADR 0023 Assumption 27
		// pins it.
		f.applyLocked(s, "")
		return true, nil
	}()
	if settled {
		return serr
	}

	switch f.resolveRoot(ctx) {
	case probeOurs:
		// The attempt took effect, and resolveRoot adopted it and took the
		// read's ETag in its own hold. The success path is the commit's, whole,
		// in a second hold; a change made between the two advances the count,
		// and the guard sees it (ADR 0022 §4; ADR 0023 §5, Assumption 25).
		f.mu.Lock()
		defer f.mu.Unlock()
		f.applyLocked(s, f.rootETag)
		return nil
	case probeTheirs:
		return errCommitConflict
	case probeUnchanged:
		// No retry in line: the next commit swaps against the ETag the read
		// gave (ADR 0022 §3; Assumption 7).
		return unchangedErr
	default:
		return failedErr
	}
}

// applyLocked is the success path of a commit whose root pointer now names
// s.key with the ETag etag: it advances the epoch, records the ETag and the
// key, clears dirty only if nothing changed since the seal (ADR 0023 §3),
// sets lastCommit, logs "committed" and schedules a prune pass. Caller must
// hold mu for writing.
//
// TLA+: docs/tla/CommitProtocol.tla SwapOK, FallbackHead, ProbeOurs
func (f *FS) applyLocked(s *sealedCommit, etag string) {
	// The commit is now durable. Only after the swap succeeds do we advance our
	// own notion of the current epoch.
	f.epoch = s.epoch
	f.rootETag = etag
	f.rootSnapshot = s.key
	// A change made since the seal is not in the snapshot the root pointer now
	// names, so the namespace stays dirty and the next commit carries it.
	f.dirty = f.changes != s.changes
	f.lastCommit = time.Now()
	f.log.Debug("committed", "epoch", s.epoch, "inodes", len(f.inodes), "snapshot", s.key)

	// Each commit writes a complete namespace snapshot, so without pruning the
	// bucket grows without bound -- a busy mount can produce hundreds
	// of snapshots in a minute. Older ones are kept only as a short rollback
	// window, and reclaiming them happens off the commit path so a slow bucket
	// never stalls a write.
	f.schedulePrune(s.key)
}

// errCommitConflict is what a commit returns once a read of the root pointer
// has shown another writer's (ADR 0022 §4, the conflict error).
var errCommitConflict = errors.New("commit conflict: another writer owns this bucket; remount to continue")

// errNoETagUnchanged is what a commit returns when the store said it applied a
// write of the root pointer without giving its ETag, and the read then showed
// the root pointer as it was (ADR 0022 §4).
var errNoETagUnchanged = errors.New("swap root pointer: no ETag for the root pointer after writing it, and a read then showed it unchanged; the next commit tries again")

// errNoETagInDoubt is what a commit returns when a write of the root pointer
// gave no ETag and the read that would settle it decided nothing. The commit
// may be durable, but the namespace stays dirty, so the next commit settles the
// doubt and writes it again (ADR 0022 §4; Assumption 10).
var errNoETagInDoubt = errors.New("swap root pointer: no ETag for the root pointer after writing it, so it is in doubt until a read of it succeeds")

// probeVerdict is what one read of the root pointer shows a mount whose
// knowledge of it is in doubt (ADR 0022 §3).
type probeVerdict uint8

const (
	probeOurs      probeVerdict = iota + 1 // the root pointer names the attempt in doubt: adopt it
	probeUnchanged                         // it names the snapshot the namespace descends from: take its ETag and proceed
	probeTheirs                            // it names another key, or is gone: another writer owns the bucket
	probeFailed                            // the read failed, gave no ETag, or gave a body this build does not understand: still in doubt
)

// classifyRoot decides what one read of the root pointer shows, given the
// snapshot key the mount's namespace descends from and the key of the attempt
// in doubt. It takes no lock, makes no store call and logs nothing: a step the
// server takes on a store's answer, not a policy (ADR 0022 §3, §6).
//
// Spec: docs/adr/0038-a-snapshots-key-names-its-digest-and-a-mount-verifies-what-it-loads.md §6
//
// TLA+: docs/tla/CommitProtocol.tla ProbeOurs, ProbeUnchanged, ProbeTheirs, ProbeFailed
func classifyRoot(raw []byte, etag string, err error, rootSnapshot, doubtKey string) (probeVerdict, rootPointer) {
	switch {
	case errors.Is(err, store.ErrNotFound) && rootSnapshot == "":
		// No root pointer, and the mount descends from none: the create did
		// not happen.
		return probeUnchanged, rootPointer{}
	case errors.Is(err, store.ErrNotFound):
		return probeTheirs, rootPointer{}
	case err != nil:
		return probeFailed, rootPointer{}
	}

	var rp rootPointer
	if json.Unmarshal(raw, &rp) != nil {
		return probeFailed, rootPointer{}
	}
	// Divergence is terminal, so it waits on a body this build positively
	// understands: null, {}, an error document served with 200 and a root
	// pointer of another format version decide nothing (ADR 0022 Assumption 5;
	// ADR 0021 Assumption 26). Format 1 is understood, or a mount loaded from
	// it whose first swap is refused could never read its own root pointer as
	// unchanged. Rules 5 to 7 compare keys and check no key's shape (ADR 0038
	// §6).
	if !readsVersion(rp.Version) || rp.Snapshot == "" {
		return probeFailed, rp
	}

	// Ours and unchanged are decided by the key the body names, never by the
	// ETag, which is what the verdict takes for the next swap. Without one the
	// mount would hold "", which means no root, for a root pointer that exists
	// (ADR 0022 §3; Assumptions 3 and 4).
	switch rp.Snapshot {
	case doubtKey:
		if etag == "" {
			return probeFailed, rp
		}
		return probeOurs, rp
	case rootSnapshot:
		if etag == "" {
			return probeFailed, rp
		}
		return probeUnchanged, rp
	}
	return probeTheirs, rp
}

// resolveRoot settles a root pointer in doubt with one read, GetWithETag of
// rootKey, and applies the verdict: ProbeOurs adopts the attempt, ProbeUnchanged
// takes the root pointer's ETag, ProbeTheirs diverges the mount, and a read
// that decides nothing leaves the root in doubt (ADR 0022 §3). It makes the
// read holding no lock, then takes mu for writing and, in that one hold,
// classifies the read against rootSnapshot and doubtKey and applies the
// verdict (ADR 0023 §5). Caller must hold commitMu, or run before the FS is
// shared, and must hold neither mu nor the commit gate. rootKnowledge must be
// InDoubt, and is still InDoubt in the hold, since only a commit's flight or
// a probe moves it and commitMu serialises both. A root pointer that is too
// long is a read that decides nothing.
//
// Spec: docs/adr/0051-what-a-bucket-says-is-checked-before-it-is-used.md §2
//
// TLA+: docs/tla/CommitProtocol.tla ProbeOurs, ProbeUnchanged, ProbeTheirs, ProbeFailed, Diverge
func (f *FS) resolveRoot(ctx context.Context) probeVerdict {
	// One response, so that the body and the ETag describe one root pointer
	// (ADR 0020 §2). The store's answer is data read outside the hold, as a
	// swap's reply is: the fields the verdict reads and writes are written only
	// by an apply and a probe, which commitMu serialises, so none has moved
	// when the hold below reads them (ADR 0023 §5).
	raw, etag, err := f.store.GetWithETag(rootLimit(ctx), rootKey)

	f.mu.Lock()
	defer f.mu.Unlock()
	verdict, rp := classifyRoot(raw, etag, err, f.rootSnapshot, f.doubtKey)

	switch verdict {
	case probeOurs:
		if from, _, ferr := f.rootKnowledge.Fire(rootProbeOurs); ferr != nil {
			f.logRootFire(from, rootProbeOurs, ferr)
			return probeFailed
		}
		// The body names the attempt's key, so its epoch is the attempt's.
		// f.dirty and the prune pass are the caller's (ADR 0022 §3, §4).
		f.epoch = rp.Epoch
		f.rootETag = etag
		f.rootSnapshot = f.doubtKey
		f.doubtKey = ""
		f.log.Info("root pointer adopted: a write of it whose outcome was in doubt took effect",
			"snapshot", f.rootSnapshot, "epoch", f.epoch)
		return probeOurs
	case probeUnchanged:
		if from, _, ferr := f.rootKnowledge.Fire(rootProbeUnchanged); ferr != nil {
			f.logRootFire(from, rootProbeUnchanged, ferr)
			return probeFailed
		}
		// Both ETags are logged, so that a store or a proxy that refuses a
		// condition that holds shows in the log (ADR 0022 Assumption 3).
		held := f.rootETag
		f.rootETag = etag
		f.doubtKey = ""
		f.log.Warn("root pointer unchanged after a failed write of it: the next commit swaps against the ETag just read",
			"held_etag", held, "etag", etag, "snapshot", f.rootSnapshot)
		return probeUnchanged
	case probeTheirs:
		// rootKnowledge stays InDoubt and doubtKey as it is: the mount makes no
		// further swap. A Fire that fails changes nothing else, and no build
		// reaches it, since Sync refuses a diverged mount before it reads or
		// writes and a read-only one never reaches a swap (ADR 0014 §3, §7).
		if from, _, ferr := f.mode.Fire(mountDiverge); ferr != nil {
			f.log.Error("mount mode: illegal transition",
				"machine", mountModes.Name(), "from", from.String(), "event", mountDiverge.String(), "err", ferr)
		}
		msg := "commit conflict: another writer owns this bucket"
		if errors.Is(err, store.ErrNotFound) {
			msg = "commit conflict: the root pointer this mount descends from is gone"
		}
		// The attempt in doubt is always at the epoch after f.epoch, since a
		// read that decides nothing changes no field.
		f.log.Error(msg,
			"writer", rp.Writer, "their_epoch", rp.Epoch, "their_snapshot", rp.Snapshot,
			"our_epoch", f.epoch, "attempted", f.epoch+1)
		return probeTheirs
	}

	if err != nil {
		f.log.Error("root pointer still in doubt: the read that would settle it failed",
			"attempt", f.doubtKey, "err", err)
	} else {
		f.log.Error("root pointer still in doubt: the read did not show a root pointer this build understands, with an ETag",
			"attempt", f.doubtKey, "version", rp.Version, "snapshot", rp.Snapshot, "etag", etag, "bytes", len(raw))
	}
	return probeFailed
}

// logRootFire records a Fire on rootKnowledge that its table refused, with
// ADR 0014 §9's keys. What follows is pinned per site (ADR 0022 §2, §4).
func (f *FS) logRootFire(from rootState, on rootEvent, err error) {
	f.log.Error("root knowledge: illegal transition",
		"machine", rootStates.Name(), "from", from.String(), "event", on.String(), "err", err)
}

// fallbackAllowed reports whether a commit whose swap the store answered
// store.ErrUnsupported may write the root pointer unconditionally: only when
// the operator set Config.AllowUnconditionalRoot. It is a function of the
// mount's configuration alone, and not a policy: no caller asks for the write
// (ADR 0021 §2, §5).
//
// TLA+: docs/tla/CommitProtocol.tla SwapUnsupported
func (f *FS) fallbackAllowed() bool {
	return f.allowUnconditionalRoot
}

// schedulePrune starts a background pass that deletes superseded snapshots,
// unless one is already running. current is the snapshot key the calling
// commit swapped the root pointer to; the pass deletes only below it (ADR 0019
// §1, §2). Caller must hold mu.
//
// TLA+: docs/tla/CommitProtocol.tla StartPrune, PruneEnd
func (f *FS) schedulePrune(current string) {
	if f.retention == 0 || f.pruning {
		return
	}
	f.pruning = true
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		if err := f.pruneSnapshots(ctx, current); err != nil {
			f.log.Warn("snapshot pruning failed", "err", err)
		}
		f.mu.Lock()
		f.pruning = false
		f.mu.Unlock()
	}()
}

// pruneSnapshots deletes superseded snapshots for a pass begun by the commit
// that swapped the root pointer to the key current. It deletes only keys that
// sort below current, keeping the newest retention of them, and never deletes
// current or any key above it (ADR 0019 §1, §2).
//
// That cannot delete the snapshot the root pointer names, at any retention and
// however commits, failed swaps and lost replies overlap the pass. When the
// pass begins the root pointer names current, and from then on the key it
// names never falls below current: a conditional write of the root pointer
// takes effect only against the ETag of the root it matched, and the writer's
// epoch is that root's, so the key it names is at the next epoch and sorts
// above current. Every key the pass deletes therefore sorts below the key the
// root pointer names, then and afterwards. The guarantee on the unconditional
// fallback is a single writer's, as the fallback's own is (ADR 0019 §1).
//
// So the pass never reads the root pointer: the committing mount already knows
// the key it named, and a key read later could only be higher.
//
// TLA+: docs/tla/CommitProtocol.tla PruneList, PruneDelete
func (f *FS) pruneSnapshots(ctx context.Context, current string) error {
	var keys []string
	after := ""
	for {
		batch, err := f.store.List(ctx, snapshotPrefix, after, 1000)
		if err != nil {
			return fmt.Errorf("list snapshots: %w", err)
		}
		if len(batch) == 0 {
			break
		}
		for _, o := range batch {
			keys = append(keys, o.Key)
		}
		after = batch[len(batch)-1].Key
		if len(batch) < 1000 {
			break
		}
	}

	doomed := prunable(keys, current, f.retention)
	deleted := 0
	for _, key := range doomed {
		if err := f.store.Delete(ctx, key); err != nil {
			// A failed delete only leaves garbage below current for a later
			// pass; it is not a correctness problem, so log and keep going.
			f.log.Debug("could not delete superseded snapshot", "key", key, "err", err)
			continue
		}
		deleted++
	}
	if deleted > 0 {
		f.log.Debug("pruned superseded snapshots",
			"deleted", deleted, "below", current, "retention", f.retention)
	}
	return nil
}

// prunable returns the keys a prune pass begun for the snapshot key current
// may delete, in ascending order: of the snapshots' keys that sort below
// current, every one but the newest keep (ADR 0019 §2). String order is epoch
// order, then nonce order, since the epoch is zero-padded and the nonce has a
// fixed width. A negative keep counts as 0. keys are taken as distinct, as a
// listing's are, and neither keys nor its elements are modified.
//
// A key that is not a snapshot's is dropped before anything is counted. A
// listing can hold one, an operator's file under snapshots/ or, from a server
// that ignores the prefix, any object of the bucket, and "root" and every key
// under "chunks/" sort below every snapshot.
//
// Spec: docs/adr/0051-what-a-bucket-says-is-checked-before-it-is-used.md §1
//
// TLA+: docs/tla/CommitProtocol.tla PruneList
func prunable(keys []string, current string, keep int) []string {
	if keep < 0 {
		keep = 0
	}
	var below []string
	for _, k := range keys {
		if _, ok := snapshotKeyEpoch(k); ok && k < current {
			below = append(below, k)
		}
	}
	if len(below) <= keep {
		return nil
	}
	sort.Strings(below)
	return below[:len(below)-keep]
}

// ErrNamespaceIntegrity is wrapped by every error with which New refuses a
// namespace that fails ADR 0038's checks: a snapshot that does not hash to
// its key, or a root pointer that disagrees with the key's shape or with the
// snapshot it names.
//
// Spec: docs/adr/0038-a-snapshots-key-names-its-digest-and-a-mount-verifies-what-it-loads.md §3, §8
var ErrNamespaceIntegrity = errors.New("blobfs: the namespace failed its integrity check")

// ErrBucketNotEmpty is wrapped by the error with which a writable New
// refuses a bucket that holds no root pointer but holds some object: a
// filesystem is created only in a bucket that holds nothing (ADR 0039 §1).
//
// Spec: docs/adr/0039-a-filesystem-is-created-only-in-an-empty-bucket.md §1, §2
var ErrBucketNotEmpty = errors.New("blobfs: bucket not empty")

// readsVersion reports whether this build understands a root pointer of
// format version v: 1, which it loads unverified, and 2, which it writes. The
// load, the probe and the reclaim share it, so that they agree on what a
// version means (ADR 0038 §3, §4, §6).
//
// Spec: docs/adr/0038-a-snapshots-key-names-its-digest-and-a-mount-verifies-what-it-loads.md §3, §6
func readsVersion(v int) bool {
	return v == 1 || v == snapshotVersion
}

// The widths of a format-2 snapshot key's fields (ADR 0038 §1).
const (
	snapshotKeyEpochLen  = 20
	snapshotKeyNonceLen  = 12
	snapshotKeyDigestLen = 64
	snapshotKeySuffix    = ".json.gz"
)

// parseSnapshotKey reports whether key is a snapshot key of format version 2
// (ADR 0038 §1): snapshotPrefix, the epoch as exactly twenty decimal digits,
// "-", the nonce as exactly twelve lowercase hexadecimal digits, "-", the
// SHA-256 of the snapshot's stored bytes as exactly sixty-four lowercase
// hexadecimal digits, and ".json.gz", with nothing before or after. For such
// a key it returns the epoch, the digest and true; for any other, 0, "" and
// false. An epoch that does not fit a uint64 is not such a key. It takes no
// lock and makes no store call.
//
// Spec: docs/adr/0038-a-snapshots-key-names-its-digest-and-a-mount-verifies-what-it-loads.md §1, §12
func parseSnapshotKey(key string) (epoch uint64, digest string, ok bool) {
	// Every field has a fixed width, so the length alone rules out a key with
	// anything before or after, and fixes where each field sits.
	const n = len(snapshotPrefix) + snapshotKeyEpochLen + 1 + snapshotKeyNonceLen + 1 + snapshotKeyDigestLen +
		len(snapshotKeySuffix)
	if len(key) != n || !strings.HasPrefix(key, snapshotPrefix) || !strings.HasSuffix(key, snapshotKeySuffix) {
		return 0, "", false
	}
	name := key[len(snapshotPrefix) : len(key)-len(snapshotKeySuffix)]
	e := name[:snapshotKeyEpochLen]
	rest := name[snapshotKeyEpochLen:]
	if rest[0] != '-' || rest[1+snapshotKeyNonceLen] != '-' {
		return 0, "", false
	}
	nonce := rest[1 : 1+snapshotKeyNonceLen]
	d := rest[2+snapshotKeyNonceLen:]
	// ParseUint alone would take a sign, so every byte is checked as a digit
	// first; it then refuses an epoch above the uint64 range.
	for i := 0; i < len(e); i++ {
		if e[i] < '0' || e[i] > '9' {
			return 0, "", false
		}
	}
	if !isLowerHex(nonce) || !isLowerHex(d) {
		return 0, "", false
	}
	v, err := strconv.ParseUint(e, 10, 64)
	if err != nil {
		return 0, "", false
	}
	return v, d, true
}

// isLowerHex reports whether s is non-empty and every byte of it is a
// lowercase hexadecimal digit. Upper case is refused: a key or a verifier a
// build did not write is not one it accepts (ADR 0038 Assumption 15, §9).
//
// Spec: docs/adr/0038-a-snapshots-key-names-its-digest-and-a-mount-verifies-what-it-loads.md §1, §9
func isLowerHex(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// snapshotFloor is how many bytes a snapshot may always decompress to, however
// few are stored. A sparse file and a bomb can compress equally well, so below
// it no snapshot is refused for its ratio.
//
// Spec: docs/adr/0051-what-a-bucket-says-is-checked-before-it-is-used.md §3
const snapshotFloor = 64 << 20

// snapshotLimit returns how many bytes a snapshot of n stored bytes may
// decompress to. The encoder and the decoder share it, so that no commit writes
// what a start refuses.
//
// Spec: docs/adr/0051-what-a-bucket-says-is-checked-before-it-is-used.md §3
func snapshotLimit(n int, floor int64) int64 {
	return max(floor, 100*int64(n))
}

// encodeSnapshot encodes s as a snapshot's stored bytes, which decodeSnapshot
// accepts.
//
// Spec: docs/adr/0051-what-a-bucket-says-is-checked-before-it-is-used.md §3
func encodeSnapshot(s *snapshot) ([]byte, error) {
	return encodeSnapshotWithin(s, snapshotFloor)
}

// encodeSnapshotWithin is encodeSnapshot with the floor given. Holes, and one
// chunk repeated many times, can compress so well that a load would refuse the
// result. Such a snapshot is encoded again with the first hundredth of its JSON
// stored uncompressed.
//
// The second result is not checked, and needs no third attempt: that hundredth
// alone takes at least 1/100 of the JSON, whatever it holds, so 100 times the
// stored bytes is at least the JSON.
//
// Spec: docs/adr/0051-what-a-bucket-says-is-checked-before-it-is-used.md §3
func encodeSnapshotWithin(s *snapshot, floor int64) ([]byte, error) {
	b, plain, err := gzipSnapshot(s)
	if err != nil {
		return nil, err
	}
	if plain > snapshotLimit(len(b), floor) {
		return gzipSnapshotSplit(s, (plain+99)/100)
	}
	return b, nil
}

// gzipSnapshotSplit encodes s as two gzip members: the first stored bytes of
// its JSON uncompressed, and the rest compressed. They are two members because
// one has a single level, and because gzip.Reader reads a series of members as
// one stream, in v0.1 too.
//
// Spec: docs/adr/0051-what-a-bucket-says-is-checked-before-it-is-used.md §3
func gzipSnapshotSplit(s *snapshot, stored int64) ([]byte, error) {
	var buf bytes.Buffer
	zw, err := gzip.NewWriterLevel(&buf, gzip.NoCompression)
	if err != nil {
		return nil, err
	}
	sw := &splitWriter{buf: &buf, zw: zw, left: stored}
	if err := json.NewEncoder(sw).Encode(s); err != nil {
		return nil, err
	}
	if err := sw.zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// splitWriter writes what it is given to buf as two gzip members. The first
// ends after exactly left bytes, wherever in a Write that falls. The caller
// closes zw at the end.
//
// Spec: docs/adr/0051-what-a-bucket-says-is-checked-before-it-is-used.md §3
type splitWriter struct {
	buf  *bytes.Buffer
	zw   *gzip.Writer // the member being written
	left int64        // what the first member still takes; 0 once the second is begun
}

// Spec: docs/adr/0051-what-a-bucket-says-is-checked-before-it-is-used.md §3
func (w *splitWriter) Write(p []byte) (int, error) {
	taken := 0
	if w.left > 0 {
		n, err := w.zw.Write(p[:min(int64(len(p)), w.left)])
		w.left -= int64(n)
		if err != nil || w.left > 0 {
			return n, err
		}
		if err := w.zw.Close(); err != nil {
			return n, err
		}
		zw, err := gzip.NewWriterLevel(w.buf, gzip.BestSpeed)
		if err != nil {
			return n, err
		}
		w.zw = zw
		taken = n
	}
	n, err := w.zw.Write(p[taken:])
	return taken + n, err
}

// gzipSnapshot encodes s as one gzip member, and also returns how many bytes it
// has uncompressed.
//
// Spec: docs/adr/0051-what-a-bucket-says-is-checked-before-it-is-used.md §3
func gzipSnapshot(s *snapshot) (b []byte, plain int64, err error) {
	var buf bytes.Buffer
	zw, err := gzip.NewWriterLevel(&buf, gzip.BestSpeed)
	if err != nil {
		return nil, 0, err
	}
	cw := &countingWriter{w: zw}
	if err := json.NewEncoder(cw).Encode(s); err != nil {
		return nil, 0, err
	}
	if err := zw.Close(); err != nil {
		return nil, 0, err
	}
	return buf.Bytes(), cw.n, nil
}

// countingWriter passes what it is given to w, and counts it.
//
// Spec: docs/adr/0051-what-a-bucket-says-is-checked-before-it-is-used.md §3
type countingWriter struct {
	w io.Writer
	n int64
}

// Spec: docs/adr/0051-what-a-bucket-says-is-checked-before-it-is-used.md §3
func (c *countingWriter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.n += int64(n)
	return n, err
}

// decodeSnapshot gunzips and decodes a snapshot, and refuses one that
// decompresses to more than snapshotLimit allows, or that no build of format 2
// writes: no inodes, a chunk size below MinChunkSize, a nil inode, a create
// verifier that is not sixteen lowercase hexadecimal digits or sits on an inode
// that is not a regular file, a chunk reference above the chunk size, or an
// entry whose name is not a file name. Its errors carry no prefix and wrap no
// integrity sentinel: the caller names the key, and bytes that verified are
// their writer's (ADR 0038 §3 step 8, §9).
//
// Spec: docs/adr/0038-a-snapshots-key-names-its-digest-and-a-mount-verifies-what-it-loads.md §9
// Spec: docs/adr/0051-what-a-bucket-says-is-checked-before-it-is-used.md §3, §4
//
// TLA+: docs/tla/CommitProtocol.tla GetSnapshot
func decodeSnapshot(b []byte) (*snapshot, error) {
	return decodeSnapshotWithin(b, snapshotFloor)
}

// expandsPast reports whether b, gunzipped, has more than limit bytes. It keeps
// none of them. An error ends the count and is not reported: the decode that
// follows meets it again.
//
// Spec: docs/adr/0051-what-a-bucket-says-is-checked-before-it-is-used.md §3
func expandsPast(b []byte, limit int64) bool {
	zr, err := gzip.NewReader(bytes.NewReader(b))
	if err != nil {
		return false
	}
	defer zr.Close()
	n, _ := io.Copy(io.Discard, io.LimitReader(zr, limit+1))
	return n > limit
}

// isFileName reports whether name can be an entry's. It is not validName,
// because that also checks the length: a bucket from before ADR 0047 can hold a
// name that is longer than a call may give, since the encoder replaced each
// byte that was not UTF-8 with three, and it must still mount. For the same
// reason the encoding is not checked.
//
// Spec: docs/adr/0051-what-a-bucket-says-is-checked-before-it-is-used.md §4
func isFileName(name string) bool {
	return name != "" && name != "." && name != ".." && !strings.ContainsAny(name, "/\x00")
}

// decodeSnapshotWithin is decodeSnapshot with the floor given.
//
// Spec: docs/adr/0038-a-snapshots-key-names-its-digest-and-a-mount-verifies-what-it-loads.md §9
// Spec: docs/adr/0051-what-a-bucket-says-is-checked-before-it-is-used.md §3, §4
//
// TLA+: docs/tla/CommitProtocol.tla GetSnapshot
func decodeSnapshotWithin(b []byte, floor int64) (*snapshot, error) {
	// A pass of its own, so that a bomb is refused before any of it is kept.
	if limit := snapshotLimit(len(b), floor); expandsPast(b, limit) {
		return nil, fmt.Errorf("%d stored bytes decompress to more than the %d allowed", len(b), limit)
	}
	zr, err := gzip.NewReader(bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	defer zr.Close()
	var s snapshot
	if err := json.NewDecoder(zr).Decode(&s); err != nil {
		return nil, err
	}
	if s.Inodes == nil {
		return nil, errors.New("snapshot contains no inodes")
	}
	// A mount adopts it, and every offset is divided by it. There is no upper
	// bound: every value that fits can be an operator's --chunk-size.
	if s.ChunkSize < MinChunkSize {
		return nil, fmt.Errorf("chunk size %d is below the minimum of %d", s.ChunkSize, MinChunkSize)
	}
	// An empty directory serializes with its entry map omitted, so it decodes
	// as nil. Restore the invariant that every directory has a usable map
	// before the tree is handed to anything that writes to it.
	for id, n := range s.Inodes {
		if n == nil {
			return nil, fmt.Errorf("snapshot has a nil inode at %d", id)
		}
		// The shape is checked before the type, so that an inode breaking both
		// rules is named by the first (ADR 0038 §9).
		if n.CreateVerf != "" {
			if len(n.CreateVerf) != 16 || !isLowerHex(n.CreateVerf) {
				return nil, fmt.Errorf("inode %d has create verifier %q, which is not 16 lowercase hex digits",
					id, n.CreateVerf)
			}
			if !n.isFile() {
				return nil, fmt.Errorf("inode %d is not a regular file but has a create verifier", id)
			}
		}
		// Holes too: a read allocates one at the size its reference gives.
		for _, c := range n.Chunks {
			if c.Size > s.ChunkSize {
				return nil, fmt.Errorf("inode %d has a chunk of %d bytes, and the chunk size is %d", id, c.Size, s.ChunkSize)
			}
		}
		// The kernel is given these names.
		for name := range n.Entries {
			if !isFileName(name) {
				return nil, fmt.Errorf("inode %d has the entry %q, which is not a file name", id, name)
			}
		}
		if n.isDir() && n.Entries == nil {
			n.Entries = make(map[string]uint64)
		}
	}
	return &s, nil
}

// committer periodically flushes dirty state so that a long-running mount does
// not keep an unbounded amount of work only in memory. When ctx is done it
// returns without a commit of its own: the final commit is Close's, made once
// the server has drained, and a second one here would race it (ADR 0033 §5).
//
// Spec: docs/adr/0033-a-clean-shutdown-answers-no-call-after-its-final-commit.md §5
//
// TLA+: docs/tla/NfsDurability.tla Tick, CommitterStop
func (f *FS) committer(ctx context.Context) {
	t := time.NewTicker(f.commitInterval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if err := f.Sync(ctx); err != nil {
				f.log.Error("periodic commit failed", "err", err)
			}
		}
	}
}
