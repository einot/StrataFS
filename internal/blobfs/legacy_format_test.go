package blobfs

// Clean-room tests for #31's format-1 bucket, written without reading the
// implementation, from ADR 0038
// (docs/adr/0038-a-snapshots-key-names-its-digest-and-a-mount-verifies-what-it-loads.md)
// sections 4, 5, 6, 7, 12 and 13, with the owner's confirmation of 2026-12-08
// that a format-1 root pointer is accepted, with a warning, on every load.
//
// ADR 0038 section 4's rule: a format-1 root pointer is loaded as before, its
// snapshot unverified, and exactly one record is logged at Warn per load; a
// writable mount then marks the namespace dirty, so that its next commit, by
// Sync or by Close's final commit, writes format 2; a read-only mount writes
// nothing. Section 6: the probe and the reclaim read root pointers of version
// 1 as well as 2.
//
// Covered, with ADR 0038 section 12's names:
//   - V3, TestAFormatOneBucketIsUpgradedBySync (writable),
//     TestAFormatOneBucketIsUpgradedByClose (Close with no Sync) and
//     TestAReadOnlyMountLeavesAFormatOneBucketAlone (read-only);
//   - V4, TestAFormatOneMountWhoseFirstSwapFailsCommitsAtTheNextSync and
//     TestAFormatOneMountRefusedByA501ReclaimsItsSnapshot.
//
// The fixture, lf38Seed, is section 13's format-1 bucket, byte for byte. The
// helpers si38* are in internal/blobfs/snapshot_integrity_test.go. Every
// mount has SnapshotRetention -1 and MaxDirtyBytes -1, and no test calls Run.

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"strata/internal/store"
)

// The format-1 fixture of ADR 0038 section 13.
const (
	lf38Key  = "snapshots/00000000000000000003-0123456789ab.json.gz"
	lf38Root = `{"version":1,"epoch":3,"snapshot":"snapshots/00000000000000000003-0123456789ab.json.gz","fsid":12345,"written":1700000000000000000,"writer":"legacy-host/1"}`
	lf38Snap = `{"version":1,"epoch":3,"next_ino":3,"chunk_size":4096,"inodes":{"1":{"id":1,"gen":1,"t":2,"m":493,"u":501,"g":20,"n":2,"sz":0,"at":1700000000000000000,"mt":1700000000000000000,"ct":1700000000000000000,"e":{"hello.txt":2}},"2":{"id":2,"gen":1,"t":1,"m":420,"u":501,"g":20,"n":1,"sz":0,"at":1700000000000000000,"mt":1700000000000000000,"ct":1700000000000000000,"p":1}},"created":1700000000000000000}`
)

// lf38Seed makes a fresh local bucket holding ADR 0038 section 13's format-1
// fixture: lf38Root at rootKey, and the gzip of lf38Snap at lf38Key.
func lf38Seed(t *testing.T, ctx context.Context) *store.Local {
	t.Helper()
	local := si38Local(t)
	if err := local.Put(ctx, lf38Key, si38Gzip(t, []byte(lf38Snap))); err != nil {
		t.Fatalf("setup: Put(%q): %v", lf38Key, err)
	}
	if err := local.Put(ctx, rootKey, []byte(lf38Root)); err != nil {
		t.Fatalf("setup: Put(%q): %v", rootKey, err)
	}
	return local
}

// lf38CheckUpgraded requires the bucket to hold the fixture upgraded by one
// commit with no change: a root pointer of version 2 at epoch 4 with fsid
// 12345, whose key parses with epoch 4 and names the digest of the object
// under it; and that object a snapshot with "version" 2, "epoch" 4 and "fsid"
// 12345, in which inode 1's "e" still maps hello.txt to 2 (ADR 0038 sections
// 4 and 5).
func lf38CheckUpgraded(t *testing.T, ctx context.Context, local *store.Local, where string) {
	t.Helper()
	_, rp := si38ReadRoot(t, ctx, local)
	if rp.Version != 2 || rp.Epoch != 4 || rp.FSID != 12345 {
		t.Errorf("after the upgrade the root pointer has version %d, epoch %d and fsid %d, want 2, 4 and 12345: the "+
			"upgrade is a commit at the next epoch, fsid unchanged (ADR 0038 section 4; %s)", rp.Version, rp.Epoch,
			rp.FSID, where)
	}
	epoch, digest, ok := parseSnapshotKey(rp.Snapshot)
	if !ok || epoch != 4 {
		t.Errorf("parseSnapshotKey(%q), the upgraded root pointer's snapshot, = (%d, %q, %v), want epoch 4, a "+
			"digest and true (ADR 0038 sections 1 and 4; %s)", rp.Snapshot, epoch, digest, ok, where)
		return
	}
	stored, m := si38SnapJSON(t, ctx, local, rp.Snapshot)
	if got := si38Sum(stored); got != digest {
		t.Errorf("the object at %q hashes to %s, want the key's digest %s (ADR 0038 section 1; %s)", rp.Snapshot, got,
			digest, where)
	}
	for _, f := range []struct{ k, want string }{{"version", "2"}, {"epoch", "4"}, {"fsid", "12345"}} {
		if v, ok := si38Num(m, f.k); !ok || v != f.want {
			t.Errorf("the upgraded snapshot's %q = %v, want %s (ADR 0038 sections 1 and 4; %s)", f.k, m[f.k], f.want,
				where)
		}
	}
	inodes, _ := si38Obj(m, "inodes")
	root, _ := si38Obj(inodes, "1")
	entries, _ := si38Obj(root, "e")
	if v, ok := si38Num(entries, "hello.txt"); !ok || v != "2" {
		t.Errorf("in the upgraded snapshot, inode 1's \"e\" maps %q to %v, want 2: the upgrade carries the "+
			"namespace unchanged (ADR 0038 section 4; %s)", "hello.txt", entries["hello.txt"], where)
	}
}

// TestAFormatOneBucketIsUpgradedBySync is V3's writable case of ADR 0038
// section 12 (section 4): a writable New of the format-1 fixture succeeds,
// logs the warning once with the writable upgrade, and serves hello.txt; a
// Sync with no change returns nil and upgrades the bucket; a further New logs
// no warning.
func TestAFormatOneBucketIsUpgradedBySync(t *testing.T) {
	const where = "ADR 0038 section 12, V3, writable"
	ctx := t.Context()
	local := lf38Seed(t, ctx)
	logs := &si38Capture{}
	fs, err := New(ctx, si38Config(local, logs.logger(), false))
	if err != nil {
		t.Fatalf("New, writable, of the format-1 fixture = %v, want success (ADR 0038 section 4; %s)", err, where)
	}
	si38CheckWarn(t, logs, lf38Key, 3, si38UpgradeRW, where)
	if _, _, err := fs.Lookup(ctx, testCaller, fs.Root(), "hello.txt"); err != nil {
		t.Errorf("Lookup of %q on the format-1 mount = %v, want success (ADR 0038 section 4; %s)", "hello.txt", err,
			where)
	}
	if err := fs.Sync(ctx); err != nil {
		t.Fatalf("Sync with no change on the format-1 mount = %v, want nil: it commits the upgrade (ADR 0038 "+
			"section 4; %s)", err, where)
	}
	lf38CheckUpgraded(t, ctx, local, where)

	again := &si38Capture{}
	if _, err := New(ctx, si38Config(local, again.logger(), false)); err != nil {
		t.Fatalf("New of the upgraded bucket = %v, want success (ADR 0038 section 3; %s)", err, where)
	}
	si38CheckNoWarn(t, again, where+", New of the upgraded bucket")
}

// TestAFormatOneBucketIsUpgradedByClose is V3's Close case of ADR 0038 section
// 12 (section 4): a writable New of the format-1 fixture, then Close with no
// Sync, upgrades the bucket as Sync does.
func TestAFormatOneBucketIsUpgradedByClose(t *testing.T) {
	const where = "ADR 0038 section 12, V3, Close with no Sync"
	ctx := t.Context()
	local := lf38Seed(t, ctx)
	fs, err := New(ctx, si38Config(local, nil, false))
	if err != nil {
		t.Fatalf("New, writable, of the format-1 fixture = %v, want success (ADR 0038 section 4; %s)", err, where)
	}
	if err := fs.Close(ctx); err != nil {
		t.Errorf("Close with no Sync on the format-1 mount = %v, want nil: its final commit is the upgrade (ADR 0038 "+
			"section 4; %s)", err, where)
	}
	lf38CheckUpgraded(t, ctx, local, where)
}

// TestAReadOnlyMountLeavesAFormatOneBucketAlone is V3's read-only case of ADR
// 0038 section 12 (sections 4 and 7): a read-only New of the format-1 fixture
// succeeds and logs the warning once with the read-only upgrade; its Sync and
// its Close return nil; and every object is as it was.
func TestAReadOnlyMountLeavesAFormatOneBucketAlone(t *testing.T) {
	const where = "ADR 0038 section 12, V3, read-only"
	ctx := t.Context()
	local := lf38Seed(t, ctx)
	before := si38Objects(t, ctx, local)
	logs := &si38Capture{}
	fs, err := New(ctx, si38Config(local, logs.logger(), true))
	if err != nil {
		t.Fatalf("New, read-only, of the format-1 fixture = %v, want success (ADR 0038 sections 4 and 7; %s)", err,
			where)
	}
	si38CheckWarn(t, logs, lf38Key, 3, si38UpgradeRO, where)
	if err := fs.Sync(ctx); err != nil {
		t.Errorf("Sync on the read-only format-1 mount = %v, want nil (ADR 0038 section 7; %s)", err, where)
	}
	if err := fs.Close(ctx); err != nil {
		t.Errorf("Close on the read-only format-1 mount = %v, want nil (ADR 0038 section 7; %s)", err, where)
	}
	if d := si38Diff(before, si38Objects(t, ctx, local)); d != "" {
		t.Errorf("the read-only format-1 mount changed the bucket: %s; want nothing written: a read-only mount is "+
			"not marked dirty (ADR 0038 sections 4 and 7; %s)", d, where)
	}
}

// lf38Store is V4's store: a store.Store over a *store.Local, which does not
// embed store.Store and passes every call through, except PutIfMatch. With
// failFirst set, its first PutIfMatch returns lf38ErrInjected without calling
// the inner store and every later one passes through; with unsupported set,
// every PutIfMatch returns store.ErrUnsupported without calling the inner
// store.
type lf38Store struct {
	inner       *store.Local
	failFirst   bool
	unsupported bool

	mu     sync.Mutex
	failed bool
}

var _ store.Store = (*lf38Store)(nil)

// lf38ErrInjected is an error that is not typed: none of store.ErrNotFound,
// store.ErrPrecondition and store.ErrUnsupported.
var lf38ErrInjected = errors.New("injected")

func (s *lf38Store) Get(ctx context.Context, key string) ([]byte, error) {
	return s.inner.Get(ctx, key)
}

func (s *lf38Store) GetWithETag(ctx context.Context, key string) ([]byte, string, error) {
	return s.inner.GetWithETag(ctx, key)
}

func (s *lf38Store) GetRange(ctx context.Context, key string, off int64, n int64) ([]byte, error) {
	return s.inner.GetRange(ctx, key, off, n)
}

func (s *lf38Store) Head(ctx context.Context, key string) (store.ObjectInfo, error) {
	return s.inner.Head(ctx, key)
}

func (s *lf38Store) Put(ctx context.Context, key string, data []byte) error {
	return s.inner.Put(ctx, key, data)
}

func (s *lf38Store) Delete(ctx context.Context, key string) error {
	return s.inner.Delete(ctx, key)
}

func (s *lf38Store) List(ctx context.Context, prefix, after string, max int) ([]store.ObjectInfo, error) {
	return s.inner.List(ctx, prefix, after, max)
}

func (s *lf38Store) PutIfMatch(ctx context.Context, key string, data []byte, etag string) (string, error) {
	if s.unsupported {
		return "", store.ErrUnsupported
	}
	if s.failFirst {
		s.mu.Lock()
		first := !s.failed
		s.failed = true
		s.mu.Unlock()
		if first {
			return "", lf38ErrInjected
		}
	}
	return s.inner.PutIfMatch(ctx, key, data, etag)
}

func (s *lf38Store) Name() string {
	return s.inner.Name()
}

// TestAFormatOneMountWhoseFirstSwapFailsCommitsAtTheNextSync is V4's first
// case of ADR 0038 section 12 (section 6): over a store whose first
// PutIfMatch fails with an error that is not typed and is not applied, a
// writable New of the format-1 fixture and a Sync return an error; the
// probe then finds the format-1 root pointer unchanged, so a second Sync
// returns nil and the root pointer is version 2.
func TestAFormatOneMountWhoseFirstSwapFailsCommitsAtTheNextSync(t *testing.T) {
	const where = "ADR 0038 section 12, V4, the first PutIfMatch fails"
	ctx := t.Context()
	local := lf38Seed(t, ctx)
	st := &lf38Store{inner: local, failFirst: true}
	fs, err := New(ctx, si38Config(st, nil, false))
	if err != nil {
		t.Fatalf("New, writable, of the format-1 fixture = %v, want success (ADR 0038 section 4; %s)", err, where)
	}
	if err := fs.Sync(ctx); err == nil {
		t.Errorf("the first Sync, whose PutIfMatch failed with %v, = nil, want an error (%s)", lf38ErrInjected, where)
	}
	if err := fs.Sync(ctx); err != nil {
		t.Errorf("the second Sync = %v, want nil: the probe reads the format-1 root pointer as one this build "+
			"understands and finds it unchanged (ADR 0038 section 6; %s)", err, where)
	}
	if _, rp := si38ReadRoot(t, ctx, local); rp.Version != 2 {
		t.Errorf("after the second Sync the root pointer's version = %d, want 2 (ADR 0038 section 4; %s)", rp.Version,
			where)
	}
}

// TestAFormatOneMountRefusedByA501ReclaimsItsSnapshot is V4's second case of
// ADR 0038 section 12 (section 6): over a store that answers every PutIfMatch
// store.ErrUnsupported, with AllowUnconditionalRoot false, a writable New of
// the format-1 fixture and a Sync return an error whose text contains "does
// not support conditional writes"; the reclaim reads the format-1 root
// pointer as one it understands and deletes the attempt's snapshot, so the
// keys under snapshots/ are exactly the fixture's one, and the root pointer
// is as it was.
func TestAFormatOneMountRefusedByA501ReclaimsItsSnapshot(t *testing.T) {
	const where = "ADR 0038 section 12, V4, every PutIfMatch answered store.ErrUnsupported"
	ctx := t.Context()
	local := lf38Seed(t, ctx)
	st := &lf38Store{inner: local, unsupported: true}
	cfg := si38Config(st, nil, false)
	cfg.AllowUnconditionalRoot = false
	fs, err := New(ctx, cfg)
	if err != nil {
		t.Fatalf("New, writable, of the format-1 fixture = %v, want success (ADR 0038 section 4; %s)", err, where)
	}
	const wantText = "does not support conditional writes"
	if err := fs.Sync(ctx); err == nil || !strings.Contains(err.Error(), wantText) {
		t.Errorf("Sync over a store that answers every PutIfMatch store.ErrUnsupported = %v, want an error whose "+
			"text contains %q (ADR 0021 section 2; %s)", err, wantText, where)
	}
	infos, err := local.List(ctx, snapshotPrefix, "", 0)
	if err != nil {
		t.Fatalf("List(%q) = %v (%s)", snapshotPrefix, err, where)
	}
	var keys []string
	for _, info := range infos {
		keys = append(keys, info.Key)
	}
	if len(keys) != 1 || keys[0] != lf38Key {
		t.Errorf("after the refused commit the keys under %q are %q, want exactly [%q]: the reclaim reads a root "+
			"pointer of version 1 naming another key as one it understands, and deletes the attempt's snapshot (ADR "+
			"0038 section 6; %s)", snapshotPrefix, keys, lf38Key, where)
	}
	raw, err := local.Get(ctx, rootKey)
	if err != nil {
		t.Fatalf("Get(%q) = %v (%s)", rootKey, err, where)
	}
	if string(raw) != lf38Root {
		t.Errorf("after the refused commit the root pointer is %s, want the fixture's %s, unchanged (%s)", raw,
			lf38Root, where)
	}
}
