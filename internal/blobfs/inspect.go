package blobfs

// What the read-only commands learn from a bucket. Nothing here mounts it:
// the code takes a store.Reader, so it cannot write, and it reads in an order
// that does not take a live mount's commits and prune passes for damage.
//
// Spec: docs/adr/0046-admin-commands-read-the-bucket-and-never-write-it.md §2, §3, §7

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"strata/internal/store"
)

// SnapshotCheck is what a check of one snapshot found.
type SnapshotCheck string

const (
	// CheckOK means that the snapshot is the one its key names.
	CheckOK SnapshotCheck = "ok"
	// CheckUnverifiable means that the snapshot is of format version 1, whose
	// key has no digest to check it against.
	CheckUnverifiable SnapshotCheck = "unverifiable"
	// CheckDamaged means that a check failed.
	CheckDamaged SnapshotCheck = "damaged"
	// CheckMissing means that the root pointer names the snapshot and the
	// bucket does not hold it.
	CheckMissing SnapshotCheck = "missing"
)

// Info describes the filesystem in a bucket: its root pointer, and the
// namespace that the root pointer names.
type Info struct {
	Format    int // from the root pointer: 1 or 2
	FSID      uint64
	Epoch     uint64
	Committed time.Time // the root pointer's WrittenNS, in UTC
	Writer    string
	Snapshot  string // the current snapshot's key
	Check     SnapshotCheck

	Files, Directories, Symlinks int    // every inode, reachable or not
	FileBytes                    uint64 // sum of the sizes of regular files
	ChunkSize                    uint32
	Chunks                       int    // distinct by hash, holes left out
	ChunkBytes                   uint64 // each distinct chunk once

	Snapshots int // the snapshots that the bucket holds, the current one included
}

// SnapshotInfo describes one snapshot, judged by its own key and bytes.
type SnapshotInfo struct {
	Key     string
	Epoch   uint64 // in the key, or the root pointer's if the current key has none
	Check   SnapshotCheck
	Current bool
	Created time.Time // UTC; zero when damaged or missing
	Inodes  int       // zero when damaged or missing
	Err     error     // why damaged or missing, else nil
}

// SnapshotsSkipped counts the keys under snapshots/ that Snapshots did not
// report.
type SnapshotsSkipped struct {
	Pruned int // listed, and gone when they were read
	Other  int // keys under snapshots/ that are not a snapshot's
}

// ErrNoFilesystem is wrapped when the bucket holds no filesystem.
var ErrNoFilesystem = errors.New("blobfs: the bucket holds no filesystem")

// ErrRootLost is wrapped when the bucket holds a filesystem whose root pointer
// is gone.
var ErrRootLost = errors.New("blobfs: the root pointer is gone, but the bucket holds a filesystem's snapshots or chunks")

// errRootMoved is what a load returns when a mount committed and pruned under
// it. It says nothing about damage, so it wraps no sentinel.
var errRootMoved = errors.New("blobfs: the root pointer moved each time its snapshot was read: run the command again")

// loadTries is how many times in all a load starts (ADR 0046 §3, R2).
const loadTries = 3

// Inspect reads the root pointer and the current namespace.
//
// With an error that wraps ErrNamespaceIntegrity, the fields from the root
// pointer and Check are set if the root pointer was read, and the rest are
// zero. With any other error Info is empty.
//
// Spec: docs/adr/0046-admin-commands-read-the-bucket-and-never-write-it.md §2, §7
func Inspect(ctx context.Context, r store.Reader) (Info, error) {
	cur, err := loadCurrent(ctx, r)
	if err != nil && !(cur.rooted && errors.Is(err, ErrNamespaceIntegrity)) {
		return Info{}, err
	}
	info := Info{
		Format:    cur.rp.Version,
		FSID:      cur.rp.FSID,
		Epoch:     cur.rp.Epoch,
		Committed: time.Unix(0, cur.rp.WrittenNS).UTC(),
		Writer:    cur.rp.Writer,
		Snapshot:  cur.rp.Snapshot,
	}
	switch {
	case cur.missing:
		info.Check = CheckMissing
	case err != nil:
		info.Check = CheckDamaged
	case cur.rp.Version == 1:
		info.Check = CheckUnverifiable
	default:
		info.Check = CheckOK
	}
	if err != nil {
		return info, err
	}

	info.ChunkSize = cur.snap.ChunkSize
	chunks := make(map[string]struct{})
	for _, n := range cur.snap.Inodes {
		switch {
		case n.isFile():
			info.Files++
			info.FileBytes += n.Size
		case n.isDir():
			info.Directories++
		case n.isLink():
			info.Symlinks++
		}
		for _, c := range n.Chunks {
			if c.isHole() {
				continue
			}
			if _, seen := chunks[c.Hash]; !seen {
				chunks[c.Hash] = struct{}{}
				info.ChunkBytes += uint64(c.Size)
			}
		}
	}
	info.Chunks = len(chunks)

	listed, err := r.List(ctx, snapshotPrefix, "", 0)
	if err != nil {
		return Info{}, fmt.Errorf("list snapshots: %w", err)
	}
	// The current one was read, so it counts whether or not the listing shows
	// it, and whatever its key looks like.
	info.Snapshots = 1
	for _, o := range listed {
		if _, ok := snapshotKeyEpoch(o.Key); ok && o.Key != info.Snapshot {
			info.Snapshots++
		}
	}
	return info, nil
}

// Snapshots calls each for every snapshot, in key order. It holds one decoded
// snapshot at a time.
//
// A root pointer that is lost, absent or damaged, and a current snapshot that
// fails its checks, do not stop it: that error is returned after the last
// call, so that what is left of the filesystem is shown. An error from each
// ends the run. It is returned unchanged, or behind that error if there is one,
// so that a failed write of the report does not hide damage.
//
// Spec: docs/adr/0046-admin-commands-read-the-bucket-and-never-write-it.md §2, §3, §7
func Snapshots(ctx context.Context, r store.Reader, each func(SnapshotInfo) error) (SnapshotsSkipped, error) {
	var skipped SnapshotsSkipped
	cur, pending, err := currentInfo(ctx, r)
	if err != nil {
		return skipped, withPending(pending, err)
	}

	listed, err := r.List(ctx, snapshotPrefix, "", 0)
	if err != nil {
		return skipped, withPending(pending, fmt.Errorf("list snapshots: %w", err))
	}
	var keys []string
	if cur != nil {
		// Whether or not the listing shows it: a mount can have committed and
		// pruned since.
		keys = append(keys, cur.Key)
	}
	for _, o := range listed {
		if cur != nil && o.Key == cur.Key {
			continue
		}
		if _, ok := snapshotKeyEpoch(o.Key); !ok {
			skipped.Other++
			continue
		}
		keys = append(keys, o.Key)
	}
	sort.Strings(keys)

	for _, key := range keys {
		var info SnapshotInfo
		if cur != nil && key == cur.Key {
			info = *cur
		} else {
			raw, err := r.Get(ctx, key)
			if errors.Is(err, store.ErrNotFound) {
				// Only the current snapshot is never pruned (ADR 0046 §3, R3).
				skipped.Pruned++
				continue
			}
			if err != nil {
				return skipped, withPending(pending, fmt.Errorf("read snapshot %s: %w", key, err))
			}
			info = judgeSnapshot(key, raw)
		}
		if err := each(info); err != nil {
			return skipped, withPending(pending, err)
		}
	}
	return skipped, pending
}

// withPending returns err, which ends a run, behind pending, the error that the
// run was to end with, if there is one.
func withPending(pending, err error) error {
	if pending == nil {
		return err
	}
	return fmt.Errorf("%w; %w", pending, err)
}

// currentInfo loads the current snapshot and keeps only its SnapshotInfo, which
// is nil without a readable root pointer. pending is the load's error if the
// snapshots can still be listed, and err is one that ends the run.
func currentInfo(ctx context.Context, r store.Reader) (info *SnapshotInfo, pending, err error) {
	cur, err := loadCurrent(ctx, r)
	if err != nil && !errors.Is(err, ErrNamespaceIntegrity) && !errors.Is(err, ErrRootLost) &&
		!errors.Is(err, ErrNoFilesystem) {
		return nil, nil, err
	}
	pending = err
	if !cur.rooted {
		return nil, pending, nil
	}

	key := cur.rp.Snapshot
	keyEpoch, ok := snapshotKeyEpoch(key)
	if !ok {
		keyEpoch = cur.rp.Epoch
	}
	if !cur.read && !cur.missing {
		// The key's shape does not fit the root pointer, so the load did not
		// get the object. The snapshot may still be good by its own key. A key
		// that is no snapshot's is not asked for.
		if !ok {
			return &SnapshotInfo{Key: key, Epoch: keyEpoch, Check: CheckDamaged, Current: true, Err: pending}, pending, nil
		}
		cur.raw, err = r.Get(ctx, key)
		switch {
		case err == nil:
		case errors.Is(err, store.ErrNotFound):
			// The root pointer is not read again here, as the load does it:
			// it is already known to be damaged, so the run ends with that
			// error and status 3 either way.
			cur.missing = true
		default:
			return nil, pending, fmt.Errorf("read snapshot %s: %w", key, err)
		}
	}
	if cur.missing {
		return &SnapshotInfo{Key: key, Epoch: keyEpoch, Check: CheckMissing, Current: true, Err: missingError(key)}, pending, nil
	}

	// Judged again from its bytes: the load also compares it with the root
	// pointer, which says nothing about the snapshot itself. The load's copy
	// is let go first, so that only one is held.
	cur.snap = nil
	judged := judgeSnapshot(key, cur.raw)
	judged.Epoch = keyEpoch
	judged.Current = true
	return &judged, pending, nil
}

// current is what a load read. Its zero value has no root pointer.
type current struct {
	rooted  bool // a root pointer that this build understands was read
	rp      rootPointer
	missing bool // the root pointer names a snapshot that the bucket lacks
	read    bool // raw holds the snapshot's bytes
	raw     []byte
	snap    *snapshot // nil unless every check passed
}

// loadCurrent reads the root pointer and the snapshot it names, with the checks
// that a mount makes. With an error, the result still says how far it came. An
// error that wraps ErrNamespaceIntegrity, ErrRootLost or ErrNoFilesystem
// describes the bucket; any other says that nothing is known.
//
// Spec: docs/adr/0046-admin-commands-read-the-bucket-and-never-write-it.md §3, §5
func loadCurrent(ctx context.Context, r store.Reader) (current, error) {
	for try := 0; try < loadTries; try++ {
		cur, err := tryLoadCurrent(ctx, r)
		if err != errRootMoved {
			return cur, err
		}
	}
	return current{}, errRootMoved
}

// tryLoadCurrent is one try of loadCurrent. It returns errRootMoved if the root
// pointer changed under it. A root pointer that is too long is damage, as one
// that does not parse is, but only at the first read: one that becomes so while
// the command runs is a store error.
//
// Spec: docs/adr/0051-what-a-bucket-says-is-checked-before-it-is-used.md §2, §5
func tryLoadCurrent(ctx context.Context, r store.Reader) (current, error) {
	raw, err := r.Get(rootLimit(ctx), rootKey)
	if errors.Is(err, store.ErrNotFound) {
		return current{}, judgeRootless(ctx, r)
	}
	var tooLarge *store.TooLargeError
	if errors.As(err, &tooLarge) {
		return current{}, integrityError(fmt.Errorf("read root pointer: %w", err))
	}
	if err != nil {
		return current{}, fmt.Errorf("read root pointer: %w", err)
	}
	rp, err := decodeRootPointer(raw)
	if err != nil {
		// Only a version above this build's can be a newer build's. No build
		// wrote one below 1, and null, {} and any JSON without a version decode
		// as 0, so that is damage.
		var unknown unknownFormatError
		if errors.As(err, &unknown) && unknown.version > snapshotVersion {
			return current{}, err
		}
		return current{}, integrityError(err)
	}
	cur := current{rooted: true, rp: rp}

	epoch, digest, err := checkSnapshotKey(rp)
	if err != nil {
		return cur, integrityError(err)
	}
	cur.raw, err = r.Get(ctx, rp.Snapshot)
	if errors.Is(err, store.ErrNotFound) {
		// A prune pass never deletes the snapshot that the root pointer names,
		// so it is missing only if the root pointer still names it (ADR 0046
		// §3, R2).
		raw, err := r.Get(rootLimit(ctx), rootKey)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return current{}, fmt.Errorf("read root pointer: %w", err)
		}
		if err == nil {
			if now, err := decodeRootPointer(raw); err == nil && now.Snapshot == rp.Snapshot {
				cur.missing = true
				return cur, missingError(rp.Snapshot)
			}
		}
		return current{}, errRootMoved
	}
	if err != nil {
		return current{}, fmt.Errorf("read snapshot %s: %w", rp.Snapshot, err)
	}
	cur.read = true

	snap, err := checkSnapshotBytes(cur.raw, rp, epoch, digest)
	if err != nil {
		return cur, integrityError(err)
	}
	if _, ok := snap.Inodes[rootInodeID]; !ok {
		return cur, integrityError(errors.New("snapshot has no root inode"))
	}
	cur.snap = snap
	return cur, nil
}

// judgeRootless says what a bucket without a root pointer holds. It never
// returns nil.
//
// Spec: docs/adr/0046-admin-commands-read-the-bucket-and-never-write-it.md §5
// Spec: docs/adr/0051-what-a-bucket-says-is-checked-before-it-is-used.md §2
func judgeRootless(ctx context.Context, r store.Reader) error {
	const listFailed = "the bucket holds no root pointer, and listing it failed: %w"
	snapshots, err := r.List(ctx, snapshotPrefix, "", 0)
	if err != nil {
		return fmt.Errorf(listFailed, err)
	}
	chunks, err := r.List(ctx, chunkPrefix, "", 1)
	if err != nil {
		return fmt.Errorf(listFailed, err)
	}
	// Read again, since a first mount can have created the filesystem between
	// the first read and the listings.
	_, err = r.Get(rootLimit(ctx), rootKey)
	if err == nil {
		return errRootMoved
	}
	if !errors.Is(err, store.ErrNotFound) {
		return fmt.Errorf("read root pointer: %w", err)
	}

	if len(chunks) > 0 {
		return ErrRootLost
	}
	first := false
	for _, o := range snapshots {
		epoch, ok := snapshotKeyEpoch(o.Key)
		if !ok {
			continue
		}
		if epoch > 1 {
			return ErrRootLost
		}
		first = true
	}
	if first {
		return fmt.Errorf("%w: it holds a first snapshot but no root pointer, so a first run was cut short or is still running", ErrNoFilesystem)
	}
	return ErrNoFilesystem
}

// judgeSnapshot judges a snapshot by its key and by raw, the bytes stored under
// it, and by nothing else.
//
// Spec: docs/adr/0046-admin-commands-read-the-bucket-and-never-write-it.md §2
func judgeSnapshot(key string, raw []byte) SnapshotInfo {
	info := SnapshotInfo{Key: key}
	info.Epoch, _ = snapshotKeyEpoch(key)
	snap, err := checkSnapshotAlone(key, raw)
	if err != nil {
		info.Check = CheckDamaged
		info.Err = integrityError(err)
		return info
	}
	info.Check = CheckOK
	if snap.Version == 1 {
		info.Check = CheckUnverifiable
	}
	info.Created = time.Unix(0, snap.CreatedNS).UTC()
	info.Inodes = len(snap.Inodes)
	return info
}

// checkSnapshotAlone makes the checks of judgeSnapshot, and returns the decoded
// snapshot if they pass. A key without a digest is taken as one of format
// version 1.
func checkSnapshotAlone(key string, raw []byte) (*snapshot, error) {
	version := 1
	epoch, digest, hasDigest := parseSnapshotKey(key)
	if hasDigest {
		version = snapshotVersion
		// Before the bytes are decompressed, as a load does it.
		if err := checkSnapshotDigest(key, raw, digest); err != nil {
			return nil, err
		}
	}
	snap, err := decodeSnapshot(raw)
	if err != nil {
		return nil, fmt.Errorf("decode snapshot %s: %w", key, err)
	}
	if snap.Version != version {
		return nil, fmt.Errorf("snapshot %s holds format version %d, but its key is one of format version %d", key, snap.Version, version)
	}
	if hasDigest && snap.Epoch != epoch {
		return nil, fmt.Errorf("snapshot %s does not match its key: epoch %d in the key, %d in the snapshot", key, epoch, snap.Epoch)
	}
	if _, ok := snap.Inodes[rootInodeID]; !ok {
		return nil, errors.New("snapshot has no root inode")
	}
	return snap, nil
}

// snapshotKeyEpoch returns the epoch in key and true if key is a snapshot's, of
// format version 2 or 1. A key of format version 1 is one of version 2 without
// the digest and the "-" before it.
func snapshotKeyEpoch(key string) (uint64, bool) {
	if epoch, _, ok := parseSnapshotKey(key); ok {
		return epoch, true
	}
	stem, ok := strings.CutSuffix(key, snapshotKeySuffix)
	if !ok {
		return 0, false
	}
	// With any digest put in, it must be a key of version 2, so that one
	// function knows the fields that the two shapes share.
	epoch, _, ok := parseSnapshotKey(stem + "-" + strings.Repeat("0", snapshotKeyDigestLen) + snapshotKeySuffix)
	return epoch, ok
}

// missingError says that the root pointer names key and the bucket lacks it.
func missingError(key string) error {
	return fmt.Errorf("root pointer names snapshot %q, which is not in the bucket: %w", key, ErrNamespaceIntegrity)
}

// integrityError returns err so that it wraps ErrNamespaceIntegrity, and
// unchanged if it does already. A mount's errors leave the sentinel out where
// bytes do not decode; to the commands that is damage too.
func integrityError(err error) error {
	if errors.Is(err, ErrNamespaceIntegrity) {
		return err
	}
	return fmt.Errorf("%w: %w", err, ErrNamespaceIntegrity)
}
