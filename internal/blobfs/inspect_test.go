package blobfs

// Clean-room tests for Inspect and Snapshots, issue #10, written without
// reading the implementation, from ADR 0046
// (docs/adr/0046-admin-commands-read-the-bucket-and-never-write-it.md)
// sections 2, 3, 5, 7 and 8, and ADR 0038 section 3.
//
// Both functions run over an *ins46Reader, which has only the three methods of
// store.Reader, so nothing here can write (ADR 0046 sections 3 and 8). The
// helpers si38* are in internal/blobfs/snapshot_integrity_test.go and lf38* in
// internal/blobfs/legacy_format_test.go. A mount that a test compares with is
// read-only.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"strata/internal/store"
)

// The format-2 fixture: ins46Body's namespace, and a root pointer that
// ins46Root makes.
const (
	ins46FSID   = 12345
	ins46Time   = 1700000000000000000
	ins46Writer = "host/1"
	ins46Nonce  = "0123456789ab"
)

// The texts that ADR 0046 section 7 gives.
const (
	ins46NoFilesystem = "blobfs: the bucket holds no filesystem"
	ins46CutShort     = ins46NoFilesystem + ": it holds a first snapshot but no root pointer, so a first run was cut short " +
		"or is still running"

	ins46RootLost = "blobfs: the root pointer is gone, but the bucket holds a filesystem's snapshots or chunks"
	ins46Moved    = "blobfs: the root pointer moved each time its snapshot was read: run the command again"
)

// ins46Err is a store's error that is none of package store's.
var ins46Err = errors.New("injected store failure")

// ins46Body is the fixture's snapshot body at epoch: two files of 12288 and 100
// bytes, one directory, one symbolic link, and two distinct chunks of 4096 and
// 100 bytes, one of them used twice with a hole between.
func ins46Body(epoch uint64) []byte {
	a, b := strings.Repeat("ab", 32), strings.Repeat("cd", 32)
	return []byte(`{"version":2,"epoch":` + strconv.FormatUint(epoch, 10) +
		`,"next_ino":5,"chunk_size":4096,"fsid":12345,"created":1700000000000000000,"inodes":{` +
		`"1":{"id":1,"gen":1,"t":2,"m":493,"u":501,"g":20,"n":2,"sz":0,"at":1,"mt":1,"ct":1,"e":{"a":2,"b":3,"l":4}},` +
		`"2":{"id":2,"gen":1,"t":1,"m":420,"u":501,"g":20,"n":1,"sz":12288,"at":1,"mt":1,"ct":1,"p":1,` +
		`"c":[{"h":"` + a + `","s":4096},{"s":4096},{"h":"` + a + `","s":4096}]},` +
		`"3":{"id":3,"gen":1,"t":1,"m":420,"u":501,"g":20,"n":1,"sz":100,"at":1,"mt":1,"ct":1,"p":1,` +
		`"c":[{"h":"` + b + `","s":100}]},` +
		`"4":{"id":4,"gen":1,"t":5,"m":511,"u":501,"g":20,"n":1,"sz":1,"at":1,"mt":1,"ct":1,"p":1,"lt":"a"}}}`)
}

// ins46Put puts b at key.
func ins46Put(t *testing.T, ctx context.Context, local *store.Local, key string, b []byte) {
	t.Helper()
	if err := local.Put(ctx, key, b); err != nil {
		t.Fatalf("setup: Put(%q): %v", key, err)
	}
}

// ins46PutStored puts stored under a format-2 key of epoch with its right
// digest, and returns the key.
func ins46PutStored(t *testing.T, ctx context.Context, local *store.Local, epoch uint64, stored []byte) string {
	t.Helper()
	key := si38SnapKey(epoch, ins46Nonce, si38Sum(stored))
	ins46Put(t, ctx, local, key, stored)
	return key
}

// ins46PutSnap puts the fixture's snapshot at epoch, and returns its key.
func ins46PutSnap(t *testing.T, ctx context.Context, local *store.Local, epoch uint64) string {
	t.Helper()
	return ins46PutStored(t, ctx, local, epoch, si38Gzip(t, ins46Body(epoch)))
}

// ins46Root is the fixture's root pointer, at epoch and naming key.
func ins46Root(epoch uint64, key string) rootPointer {
	return rootPointer{Version: 2, Epoch: epoch, Snapshot: key, FSID: ins46FSID, WrittenNS: ins46Time, Writer: ins46Writer}
}

// ins46RootBytes is rp as it is stored.
func ins46RootBytes(t *testing.T, rp rootPointer) []byte {
	t.Helper()
	b, err := json.Marshal(rp)
	if err != nil {
		t.Fatalf("setup: marshalling a root pointer: %v", err)
	}
	return b
}

// ins46Bucket makes a bucket that holds the fixture's snapshot at each epoch,
// and a root pointer that names the last. It returns the keys.
func ins46Bucket(t *testing.T, ctx context.Context, epochs ...uint64) (*store.Local, []string) {
	t.Helper()
	local := si38Local(t)
	var keys []string
	for _, e := range epochs {
		keys = append(keys, ins46PutSnap(t, ctx, local, e))
	}
	last := len(epochs) - 1
	si38PutRoot(t, ctx, local, ins46Root(epochs[last], keys[last]))
	return local, keys
}

// ins46Flip puts the object at key back with one bit of its middle byte
// flipped.
func ins46Flip(t *testing.T, ctx context.Context, local *store.Local, key string) {
	t.Helper()
	b, err := local.Get(ctx, key)
	if err != nil {
		t.Fatalf("setup: Get(%q): %v", key, err)
	}
	b = slices.Clone(b)
	b[len(b)/2] ^= 1
	ins46Put(t, ctx, local, key, b)
}

// ins46Delete deletes key.
func ins46Delete(t *testing.T, ctx context.Context, local *store.Local, key string) {
	t.Helper()
	if err := local.Delete(ctx, key); err != nil {
		t.Fatalf("setup: Delete(%q): %v", key, err)
	}
}

// ins46Reader is a store.Reader over a *store.Local with no other method. It
// records each call. If onGet is set and handles a Get, its answer is given:
// nth counts the Gets of that key from 1. If onList is set, it may change what
// a List gives.
type ins46Reader struct {
	inner  *store.Local
	onGet  func(key string, nth int) (b []byte, handled bool, err error)
	onList func(prefix string, infos []store.ObjectInfo) ([]store.ObjectInfo, error)

	mu    sync.Mutex
	gets  []string
	heads []string
	lists []string
}

var _ store.Reader = (*ins46Reader)(nil)

func (r *ins46Reader) Get(ctx context.Context, key string) ([]byte, error) {
	r.mu.Lock()
	r.gets = append(r.gets, key)
	nth := ins46Count(r.gets, key)
	r.mu.Unlock()
	if r.onGet != nil {
		if b, handled, err := r.onGet(key, nth); handled {
			return b, err
		}
	}
	return r.inner.Get(ctx, key)
}

func (r *ins46Reader) Head(ctx context.Context, key string) (store.ObjectInfo, error) {
	r.mu.Lock()
	r.heads = append(r.heads, key)
	r.mu.Unlock()
	return r.inner.Head(ctx, key)
}

func (r *ins46Reader) List(ctx context.Context, prefix, after string, max int) ([]store.ObjectInfo, error) {
	r.mu.Lock()
	r.lists = append(r.lists, prefix)
	r.mu.Unlock()
	infos, err := r.inner.List(ctx, prefix, after, max)
	if err != nil || r.onList == nil {
		return infos, err
	}
	return r.onList(prefix, infos)
}

// ins46Count is how many of keys equal key.
func ins46Count(keys []string, key string) int {
	n := 0
	for _, k := range keys {
		if k == key {
			n++
		}
	}
	return n
}

// ins46SnapGets is how many Gets r had of keys under snapshots/.
func ins46SnapGets(r *ins46Reader) int {
	n := 0
	for _, k := range r.gets {
		if strings.HasPrefix(k, snapshotPrefix) {
			n++
		}
	}
	return n
}

// ins46FailGet makes a Get of key fail with err, each time.
func ins46FailGet(key string, err error) func(string, int) ([]byte, bool, error) {
	return func(k string, _ int) ([]byte, bool, error) { return nil, k == key, err }
}

// ins46FailList makes every List fail with ins46Err.
func ins46FailList(string, []store.ObjectInfo) ([]store.ObjectInfo, error) { return nil, ins46Err }

// ins46Gone is the error of a Get of an absent key.
func ins46Gone(key string) error { return fmt.Errorf("get %q: %w", key, store.ErrNotFound) }

// ins46WantWraps requires err to be non-nil and to wrap, of the three
// sentinels, exactly want, or none of them if want is nil.
func ins46WantWraps(t *testing.T, what string, err, want error) {
	t.Helper()
	if err == nil {
		t.Errorf("%s = nil, want an error that wraps %v (ADR 0046 section 7)", what, want)
		return
	}
	for _, s := range []error{ErrNoFilesystem, ErrRootLost, ErrNamespaceIntegrity} {
		if got := errors.Is(err, s); got != (s == want) {
			t.Errorf("%s = %q: errors.Is(err, %q) = %v, want %v (ADR 0046 section 7)", what, err, s, got, s == want)
		}
	}
}

// ins46WantText requires err's text to be want.
func ins46WantText(t *testing.T, what string, err error, want string) {
	t.Helper()
	if err == nil || err.Error() != want {
		t.Errorf("%s error\n  got  %v\n  want %s\n(ADR 0046 section 7)", what, err, want)
	}
}

// ins46WantInfo requires got to equal want in every field, and its time to be
// in UTC.
func ins46WantInfo(t *testing.T, what string, got, want Info) {
	t.Helper()
	if !got.Committed.Equal(want.Committed) || got.Committed.Location() != time.UTC {
		t.Errorf("%s: Committed = %v, want %v, in UTC (ADR 0046 section 7)", what, got.Committed, want.Committed)
	}
	got.Committed = want.Committed
	if got != want {
		t.Errorf("%s gave\n  got  %+v\n  want %+v\n(ADR 0046 section 7)", what, got, want)
	}
}

// ins46FromRoot is the Info that holds rp's fields and check, and no others.
func ins46FromRoot(rp rootPointer, check SnapshotCheck) Info {
	return Info{
		Format:    rp.Version,
		FSID:      rp.FSID,
		Epoch:     rp.Epoch,
		Committed: time.Unix(0, rp.WrittenNS).UTC(),
		Writer:    rp.Writer,
		Snapshot:  rp.Snapshot,
		Check:     check,
	}
}

// ins46Whole is the Info of the fixture at epoch under key, in a bucket that
// holds snapshots.
func ins46Whole(epoch uint64, key string, snapshots int) Info {
	i := ins46FromRoot(ins46Root(epoch, key), CheckOK)
	i.Files, i.Directories, i.Symlinks = 2, 1, 1
	i.FileBytes = 12388
	i.ChunkSize = 4096
	i.Chunks, i.ChunkBytes = 2, 4196
	i.Snapshots = snapshots
	return i
}

// ins46Run is what one Snapshots gave.
type ins46Run struct {
	lines   []SnapshotInfo
	skipped SnapshotsSkipped
	err     error
}

// ins46Snapshots runs Snapshots over r and keeps every call of each.
func ins46Snapshots(ctx context.Context, r store.Reader) ins46Run {
	var run ins46Run
	run.skipped, run.err = Snapshots(ctx, r, func(si SnapshotInfo) error {
		run.lines = append(run.lines, si)
		return nil
	})
	return run
}

// ins46Good is the SnapshotInfo of the fixture at epoch.
func ins46Good(epoch uint64, key string, current bool) SnapshotInfo {
	return SnapshotInfo{Key: key, Epoch: epoch, Check: CheckOK, Current: current, Created: time.Unix(0, ins46Time).UTC(),
		Inodes: 4}
}

// ins46WantLines requires got to be want, in order, in every field. Err must
// be set exactly where Check is CheckDamaged or CheckMissing, and must wrap
// ErrNamespaceIntegrity there.
func ins46WantLines(t *testing.T, what string, got, want []SnapshotInfo) {
	t.Helper()
	if len(got) != len(want) {
		t.Errorf("%s called each %d times, want %d\n  got  %+v\n  want %+v\n(ADR 0046 sections 2 and 7)", what, len(got),
			len(want), got, want)
		return
	}
	for i, g := range got {
		w := want[i]
		bad := g.Check == CheckDamaged || g.Check == CheckMissing
		if (g.Err != nil) != bad {
			t.Errorf("%s: call %d, %q, has Check %q and Err %v, want Err set exactly for damaged and missing (ADR 0046 "+
				"section 7)", what, i, g.Key, g.Check, g.Err)
		}
		if bad && !errors.Is(g.Err, ErrNamespaceIntegrity) {
			t.Errorf("%s: call %d, %q, has Check %q and Err %v, want Err to wrap ErrNamespaceIntegrity (ADR 0046 "+
				"section 7)", what, i, g.Key, g.Check, g.Err)
		}
		if !g.Created.Equal(w.Created) || g.Created.Location() != time.UTC {
			t.Errorf("%s: call %d, %q, has Created %v, want %v, in UTC (ADR 0046 section 7)", what, i, g.Key, g.Created,
				w.Created)
		}
		g.Err, w.Err = nil, nil
		g.Created = w.Created
		if g != w {
			t.Errorf("%s: call %d\n  got  %+v\n  want %+v\n(ADR 0046 sections 2 and 7)", what, i, g, w)
		}
	}
}

// ins46New is the error of a read-only New of the bucket, which it closes if
// it loads.
func ins46New(t *testing.T, ctx context.Context, local *store.Local) error {
	t.Helper()
	fs, err := New(ctx, si38Config(local, nil, true))
	if err != nil {
		return err
	}
	if err := fs.Close(ctx); err != nil {
		t.Errorf("setup: Close of a read-only mount: %v", err)
	}
	return nil
}

// TestInspectDescribesBothFixtures pins every field of Info (ADR 0046 section
// 7), and section 2's cost of info: two Gets and one listing of snapshots/.
func TestInspectDescribesBothFixtures(t *testing.T) {
	ctx := t.Context()
	v2, keys := ins46Bucket(t, ctx, 7)
	v1Want := Info{
		Format:      1,
		FSID:        12345,
		Epoch:       3,
		Committed:   time.Unix(0, ins46Time).UTC(),
		Writer:      "legacy-host/1",
		Snapshot:    lf38Key,
		Check:       CheckUnverifiable,
		Files:       1,
		Directories: 1,
		ChunkSize:   4096,
		Snapshots:   1,
	}
	for _, tc := range []struct {
		name  string
		local *store.Local
		want  Info
	}{
		{"format 2", v2, ins46Whole(7, keys[0], 1)},
		{"format 1", lf38Seed(t, ctx), v1Want},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := &ins46Reader{inner: tc.local}
			got, err := Inspect(ctx, r)
			if err != nil {
				t.Fatalf("Inspect = %v, want success (ADR 0046 section 5)", err)
			}
			ins46WantInfo(t, "Inspect", got, tc.want)
			if want := []string{rootKey, tc.want.Snapshot}; !slices.Equal(r.gets, want) {
				t.Errorf("Inspect made the Gets %q, want %q (ADR 0046 section 2)", r.gets, want)
			}
			if want := []string{snapshotPrefix}; !slices.Equal(r.lists, want) || len(r.heads) != 0 {
				t.Errorf("Inspect made the Lists %q and the Heads %q, want %q and none (ADR 0046 section 2)", r.lists,
					r.heads, want)
			}
		})
	}
}

// TestInspectCountsAnUnreachedInode pins ADR 0046 section 2: an inode that no
// path reaches is counted, and a chunk that two files share is counted once.
func TestInspectCountsAnUnreachedInode(t *testing.T) {
	ctx := t.Context()
	local := si38Local(t)
	stored := si38Reencode(t, si38Gzip(t, ins46Body(7)), func(m map[string]any) {
		inodes := m["inodes"].(map[string]any)
		extra := map[string]any{}
		for k, v := range inodes["3"].(map[string]any) {
			extra[k] = v
		}
		extra["id"] = json.Number("5")
		inodes["5"] = extra
		m["next_ino"] = json.Number("6")
	})
	key := ins46PutStored(t, ctx, local, 7, stored)
	si38PutRoot(t, ctx, local, ins46Root(7, key))
	got, err := Inspect(ctx, &ins46Reader{inner: local})
	if err != nil {
		t.Fatalf("Inspect = %v, want success", err)
	}
	want := ins46Whole(7, key, 1)
	want.Files, want.FileBytes = 3, 12488
	ins46WantInfo(t, "Inspect with an inode that no path reaches", got, want)
}

// TestInspectCountsSnapshots pins Info.Snapshots (ADR 0046 sections 2 and 7):
// keys of both formats count, any other key does not, and the current one is
// included when the listing lacks it.
func TestInspectCountsSnapshots(t *testing.T) {
	ctx := t.Context()
	local, keys := ins46Bucket(t, ctx, 5, 6, 7)
	ins46Put(t, ctx, local, lf38Key, si38Gzip(t, []byte(lf38Snap)))
	ins46Put(t, ctx, local, snapshotPrefix+".DS_Store", []byte("x"))
	for _, tc := range []struct {
		name   string
		onList func(string, []store.ObjectInfo) ([]store.ObjectInfo, error)
	}{
		{"as listed", nil},
		{"the listing lacks the current one", ins46Hide(keys[2])},
	} {
		got, err := Inspect(ctx, &ins46Reader{inner: local, onList: tc.onList})
		if err != nil {
			t.Errorf("%s: Inspect = %v, want success", tc.name, err)
			continue
		}
		ins46WantInfo(t, "Inspect, "+tc.name, got, ins46Whole(7, keys[2], 4))
	}
}

// ins46Hide leaves key out of each listing.
func ins46Hide(key string) func(string, []store.ObjectInfo) ([]store.ObjectInfo, error) {
	return func(_ string, infos []store.ObjectInfo) ([]store.ObjectInfo, error) {
		var out []store.ObjectInfo
		for _, o := range infos {
			if o.Key != key {
				out = append(out, o)
			}
		}
		return out, nil
	}
}

// TestInspectAgreesWithAMount is ADR 0046 section 8's "A mount agrees": where
// New wraps ErrNamespaceIntegrity, so does Inspect, with New's text (section 7)
// and only the root pointer's fields and CheckDamaged; and where New loads,
// Inspect succeeds. The buckets are copies of one that a mount made.
func TestInspectAgreesWithAMount(t *testing.T) {
	ctx := t.Context()
	base := si38Local(t)
	fs, err := New(ctx, si38Config(base, nil, false))
	if err != nil {
		t.Fatalf("setup: New over an empty bucket: %v", err)
	}
	mustCreate(t, fs, fs.Root(), "f.txt")
	if err := fs.Sync(ctx); err != nil {
		t.Fatalf("setup: Sync after a Create: %v", err)
	}
	objs := si38Objects(t, ctx, base)
	_, rp := si38ReadRoot(t, ctx, base)
	stored := objs[rp.Snapshot]
	if stored == nil || rp.Epoch < 2 {
		t.Fatalf("setup: the root pointer %+v names no object, or no second commit", rp)
	}
	f1Key := fmt.Sprintf("%s%020d-%s.json.gz", snapshotPrefix, rp.Epoch, ins46Nonce)

	root := func(mut func(r *rootPointer)) func(*testing.T, *store.Local) {
		return func(t *testing.T, local *store.Local) {
			r := rp
			mut(&r)
			si38PutRoot(t, ctx, local, r)
		}
	}
	doctor := func(keyEpoch uint64, mut func(m map[string]any)) func(*testing.T, *store.Local) {
		return func(t *testing.T, local *store.Local) {
			r := rp
			r.Snapshot = ins46PutStored(t, ctx, local, keyEpoch, si38Reencode(t, stored, mut))
			si38PutRoot(t, ctx, local, r)
		}
	}
	number := func(key string, v uint64) func(m map[string]any) {
		return func(m map[string]any) { m[key] = json.Number(strconv.FormatUint(v, 10)) }
	}
	older := func(t *testing.T, local *store.Local) string {
		t.Helper()
		for k := range objs {
			if strings.HasPrefix(k, snapshotPrefix) && k != rp.Snapshot {
				return k
			}
		}
		t.Fatal("setup: the bucket holds no older snapshot")
		return ""
	}
	// seedV1 replaces what the bucket holds at the root pointer by a format-1
	// root pointer that names key, where body is stored.
	seedV1 := func(key, body string) func(*testing.T, *store.Local) {
		return func(t *testing.T, local *store.Local) {
			ins46Put(t, ctx, local, key, si38Gzip(t, []byte(body)))
			si38PutRoot(t, ctx, local, rootPointer{Version: 1, Epoch: 3, Snapshot: key, FSID: ins46FSID,
				WrittenNS: ins46Time, Writer: "legacy-host/1"})
		}
	}

	cases := []struct {
		name    string
		damage  func(t *testing.T, local *store.Local)
		damaged bool // New wraps ErrNamespaceIntegrity; otherwise it loads
	}{
		{"healthy", func(*testing.T, *store.Local) {}, false},
		{"a doctored body that only another time tells apart", doctor(rp.Epoch, number("created", 1)), false},
		{"an older snapshot damaged", func(t *testing.T, local *store.Local) { ins46Flip(t, ctx, local, older(t, local)) }, false},
		{"an older snapshot gone", func(t *testing.T, local *store.Local) { ins46Delete(t, ctx, local, older(t, local)) }, false},
		{"format 1", seedV1(lf38Key, lf38Snap), false},
		{"format 1 under a key of no format", seedV1(snapshotPrefix+"odd.json.gz", lf38Snap), false},

		{"a flipped bit in the snapshot", func(t *testing.T, local *store.Local) { ins46Flip(t, ctx, local, rp.Snapshot) }, true},
		{"the snapshot cut short", func(t *testing.T, local *store.Local) {
			ins46Put(t, ctx, local, rp.Snapshot, stored[:len(stored)/2])
		}, true},
		{"the snapshot lengthened", func(t *testing.T, local *store.Local) {
			ins46Put(t, ctx, local, rp.Snapshot, append(slices.Clone(stored), 0))
		}, true},
		{"the root pointer's epoch", root(func(r *rootPointer) { r.Epoch++ }), true},
		{"the root pointer's fsid", root(func(r *rootPointer) { r.FSID++ }), true},
		{"a format-1 key in a format-2 root pointer", root(func(r *rootPointer) { r.Snapshot = f1Key }), true},
		{"a key of no format in a format-2 root pointer", root(func(r *rootPointer) { r.Snapshot = "elsewhere" }), true},
		{"a format-2 key in a format-1 root pointer", root(func(r *rootPointer) { r.Version = 1 }), true},
		{"a body of another epoch", doctor(rp.Epoch, number("epoch", rp.Epoch+5)), true},
		{"a body of another fsid", doctor(rp.Epoch, number("fsid", rp.FSID+1)), true},
		{"a body of format version 1", doctor(rp.Epoch, number("version", 1)), true},
		{"a key of another epoch", doctor(rp.Epoch+1, func(map[string]any) {}), true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			local := si38Copy(t, ctx, objs)
			tc.damage(t, local)
			_, now := si38ReadRoot(t, ctx, local)
			mount := ins46New(t, ctx, local)
			got, err := Inspect(ctx, &ins46Reader{inner: local})
			if !tc.damaged {
				if mount != nil {
					t.Fatalf("setup: New = %v, want it to load this bucket", mount)
				}
				if err != nil {
					t.Fatalf("Inspect = %v, want success: New loads this bucket (ADR 0046 section 8)", err)
				}
				want := CheckOK
				if now.Version == 1 {
					want = CheckUnverifiable
				}
				if got.Check != want || got.Epoch != now.Epoch || got.Directories != 1 || got.Files != 1 {
					t.Errorf("Inspect gave %+v, want Check %q, epoch %d, one directory and one file", got, want, now.Epoch)
				}
				return
			}
			if !errors.Is(mount, ErrNamespaceIntegrity) {
				t.Fatalf("setup: New = %v, want it to wrap ErrNamespaceIntegrity (ADR 0038 section 3)", mount)
			}
			ins46WantWraps(t, "Inspect", err, ErrNamespaceIntegrity)
			ins46WantText(t, "Inspect", err, mount.Error())
			ins46WantInfo(t, "Inspect", got, ins46FromRoot(now, CheckDamaged))
		})
	}
}

// TestInspectFindsDamageThatNewDoesNotName pins the rows of ADR 0046 section
// 7's table where New's error does not wrap ErrNamespaceIntegrity and
// Inspect's does: Inspect adds the sentinel after New's text. Snapshots returns
// the same error after its calls.
func TestInspectFindsDamageThatNewDoesNotName(t *testing.T) {
	ctx := t.Context()
	under := func(stored func(t *testing.T) []byte) func(*testing.T, *store.Local) {
		return func(t *testing.T, local *store.Local) {
			si38PutRoot(t, ctx, local, ins46Root(7, ins46PutStored(t, ctx, local, 7, stored(t))))
		}
	}
	rootText := func(s string) func(*testing.T, *store.Local) {
		return func(t *testing.T, local *store.Local) {
			ins46PutSnap(t, ctx, local, 7)
			ins46Put(t, ctx, local, rootKey, []byte(s))
		}
	}
	cases := []struct {
		name  string
		setup func(t *testing.T, local *store.Local)
		check SnapshotCheck // "" where the root pointer cannot be read as one
	}{
		{"a root pointer that is not JSON", rootText("not a root pointer"), ""},
		{"an empty root pointer", rootText(""), ""},
		{"a root pointer cut short", rootText(lf38Root[:len(lf38Root)/2]), ""},
		{"a snapshot that is not gzip", under(func(*testing.T) []byte { return []byte("not gzip") }), CheckDamaged},
		{"a snapshot that is not JSON", under(func(t *testing.T) []byte { return si38Gzip(t, []byte("not JSON")) }), CheckDamaged},
		{"a format-1 snapshot that is not gzip", func(t *testing.T, local *store.Local) {
			ins46Put(t, ctx, local, lf38Key, []byte("not gzip"))
			ins46Put(t, ctx, local, rootKey, []byte(lf38Root))
		}, CheckDamaged},
		{"a snapshot with no inode 1", under(func(t *testing.T) []byte {
			return si38Reencode(t, si38Gzip(t, ins46Body(7)), func(m map[string]any) {
				delete(m["inodes"].(map[string]any), "1")
			})
		}), CheckDamaged},
		{"a current snapshot that is gone", func(t *testing.T, local *store.Local) {
			key := ins46PutSnap(t, ctx, local, 7)
			si38PutRoot(t, ctx, local, ins46Root(7, key))
			ins46Delete(t, ctx, local, key)
		}, CheckMissing},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			local := si38Local(t)
			tc.setup(t, local)
			mount := ins46New(t, ctx, local)
			if mount == nil || errors.Is(mount, ErrNamespaceIntegrity) {
				t.Fatalf("setup: New = %v, want an error that does not wrap ErrNamespaceIntegrity (ADR 0038 section 3)", mount)
			}
			var want Info
			if tc.check != "" {
				_, rp := si38ReadRoot(t, ctx, local)
				want = ins46FromRoot(rp, tc.check)
			}

			got, err := Inspect(ctx, &ins46Reader{inner: local})
			ins46WantWraps(t, "Inspect", err, ErrNamespaceIntegrity)
			ins46WantInfo(t, "Inspect", got, want)
			if err == nil {
				return
			}
			if tc.check == CheckMissing {
				ins46WantText(t, "Inspect", err, fmt.Sprintf("root pointer names snapshot %q, which is not in the bucket: %s",
					want.Snapshot, si38Integrity))
			} else {
				ins46WantText(t, "Inspect", err, mount.Error()+": "+si38Integrity)
			}

			run := ins46Snapshots(ctx, &ins46Reader{inner: local})
			ins46WantWraps(t, "Snapshots", run.err, ErrNamespaceIntegrity)
			ins46WantText(t, "Snapshots", run.err, err.Error())
			if tc.check != "" {
				ins46WantLines(t, "Snapshots", run.lines, []SnapshotInfo{
					{Key: want.Snapshot, Epoch: want.Epoch, Check: tc.check, Current: true},
				})
			} else {
				key := si38SnapKey(7, ins46Nonce, si38Sum(si38Gzip(t, ins46Body(7))))
				ins46WantLines(t, "Snapshots", run.lines, []SnapshotInfo{ins46Good(7, key, false)})
			}
		})
	}
}

// TestNoRootPointer pins ADR 0046 section 5, "When there is no root pointer",
// and section 7's three rows for it, for both functions.
func TestNoRootPointer(t *testing.T) {
	ctx := t.Context()
	chunk := chunkPrefix + strings.Repeat("ab", 32)
	junk := []byte("x")
	for _, tc := range []struct {
		name  string
		setup func(t *testing.T, local *store.Local)
		wraps error
		text  string
		lines int
	}{
		{"an empty bucket", func(*testing.T, *store.Local) {}, ErrNoFilesystem, ins46NoFilesystem, 0},
		{"an unrelated object", func(t *testing.T, local *store.Local) {
			ins46Put(t, ctx, local, "unrelated/object", junk)
		}, ErrNoFilesystem, ins46NoFilesystem, 0},
		{"only snapshots/.DS_Store", func(t *testing.T, local *store.Local) {
			ins46Put(t, ctx, local, snapshotPrefix+".DS_Store", junk)
		}, ErrNoFilesystem, ins46NoFilesystem, 0},
		{"a snapshot of epoch 1", func(t *testing.T, local *store.Local) {
			ins46PutSnap(t, ctx, local, 1)
		}, ErrNoFilesystem, ins46CutShort, 1},
		{"a chunk", func(t *testing.T, local *store.Local) {
			ins46Put(t, ctx, local, chunk, junk)
		}, ErrRootLost, ins46RootLost, 0},
		{"a snapshot of epoch 1 and a chunk", func(t *testing.T, local *store.Local) {
			ins46PutSnap(t, ctx, local, 1)
			ins46Put(t, ctx, local, chunk, junk)
		}, ErrRootLost, ins46RootLost, 1},
		{"a snapshot of epoch 2", func(t *testing.T, local *store.Local) {
			ins46PutSnap(t, ctx, local, 2)
		}, ErrRootLost, ins46RootLost, 1},
		{"a format-1 snapshot of epoch 3", func(t *testing.T, local *store.Local) {
			ins46Put(t, ctx, local, lf38Key, si38Gzip(t, []byte(lf38Snap)))
		}, ErrRootLost, ins46RootLost, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			local := si38Local(t)
			tc.setup(t, local)
			got, err := Inspect(ctx, &ins46Reader{inner: local})
			ins46WantWraps(t, "Inspect", err, tc.wraps)
			ins46WantText(t, "Inspect", err, tc.text)
			ins46WantInfo(t, "Inspect", got, Info{})

			run := ins46Snapshots(ctx, &ins46Reader{inner: local})
			ins46WantWraps(t, "Snapshots", run.err, tc.wraps)
			ins46WantText(t, "Snapshots", run.err, tc.text)
			if len(run.lines) != tc.lines {
				t.Errorf("Snapshots called each %d times, want %d: %+v (ADR 0046 section 5)", len(run.lines), tc.lines,
					run.lines)
			}
			for _, si := range run.lines {
				if si.Current {
					t.Errorf("Snapshots: %q is Current, want false without a root pointer (ADR 0046 section 5)", si.Key)
				}
			}
		})
	}
}

// TestAnUnknownFormatIsNotDamage pins ADR 0046 sections 5 and 7: a root
// pointer of version 3 gives New's error, which wraps no sentinel, and no line.
func TestAnUnknownFormatIsNotDamage(t *testing.T) {
	ctx := t.Context()
	local, keys := ins46Bucket(t, ctx, 6, 7)
	rp := ins46Root(7, keys[1])
	rp.Version = 3
	si38PutRoot(t, ctx, local, rp)

	got, err := Inspect(ctx, &ins46Reader{inner: local})
	ins46WantWraps(t, "Inspect", err, nil)
	ins46WantText(t, "Inspect", err, si38VersionErr)
	ins46WantInfo(t, "Inspect", got, Info{})

	run := ins46Snapshots(ctx, &ins46Reader{inner: local})
	ins46WantWraps(t, "Snapshots", run.err, nil)
	ins46WantText(t, "Snapshots", run.err, si38VersionErr)
	ins46WantLines(t, "Snapshots", run.lines, nil)
}

// TestARootPointerOfAVersionBelowOneIsDamage pins ADR 0046 sections 5 and 7: no
// build wrote such a root pointer, so it is damage and not an unknown format.
// Info is empty, and Snapshots describes every snapshot, none of them current.
func TestARootPointerOfAVersionBelowOneIsDamage(t *testing.T) {
	ctx := t.Context()
	local, keys := ins46Bucket(t, ctx, 6, 7)
	versioned := func(version int) []byte {
		rp := ins46Root(7, keys[1])
		rp.Version = version
		return ins46RootBytes(t, rp)
	}
	for _, tc := range []struct {
		name    string
		root    []byte
		version int
	}{
		{"null", []byte("null"), 0},
		{"an empty object", []byte("{}"), 0},
		{"version 0", versioned(0), 0},
		{"version -1", versioned(-1), -1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ins46Put(t, ctx, local, rootKey, tc.root)
			want := fmt.Sprintf("bucket holds format version %d; this build reads versions 1 and 2, and writes 2: "+
				"blobfs: the namespace failed its integrity check", tc.version)

			got, err := Inspect(ctx, &ins46Reader{inner: local})
			ins46WantWraps(t, "Inspect", err, ErrNamespaceIntegrity)
			ins46WantText(t, "Inspect", err, want)
			ins46WantInfo(t, "Inspect", got, Info{})

			run := ins46Snapshots(ctx, &ins46Reader{inner: local})
			ins46WantWraps(t, "Snapshots", run.err, ErrNamespaceIntegrity)
			ins46WantText(t, "Snapshots", run.err, want)
			ins46WantLines(t, "Snapshots", run.lines, []SnapshotInfo{
				ins46Good(6, keys[0], false), ins46Good(7, keys[1], false),
			})
		})
	}
}

// TestARaceWithAMountIsNotDamage pins rules R2 and R5 of ADR 0046 section 3,
// where a later start succeeds. The store gives an old root pointer until the
// point that the case names, and the true one after it.
func TestARaceWithAMountIsNotDamage(t *testing.T) {
	ctx := t.Context()
	local, keys := ins46Bucket(t, ctx, 7)
	gone := func(epoch uint64) []byte {
		return ins46RootBytes(t, ins46Root(epoch, si38SnapKey(epoch, ins46Nonce, si38Sum([]byte("pruned")))))
	}
	for _, tc := range []struct {
		name string
		hook func() func(key string, nth int) ([]byte, bool, error)
	}{
		{"a first mount writes the root pointer after the first read", func() func(string, int) ([]byte, bool, error) {
			return func(key string, nth int) ([]byte, bool, error) {
				return nil, key == rootKey && nth == 1, ins46Gone(key)
			}
		}},
		{"the first root pointer's snapshot was pruned", func() func(string, int) ([]byte, bool, error) {
			old := gone(5)
			return func(key string, nth int) ([]byte, bool, error) {
				return old, key == rootKey && nth == 1, nil
			}
		}},
		// The root pointer moves with each read of a snapshot, so this does not
		// rest on how often a start reads the root pointer.
		{"the third start finds the snapshot", func() func(string, int) ([]byte, bool, error) {
			old := [][]byte{gone(4), gone(5)}
			var read atomic.Int32
			return func(key string, _ int) ([]byte, bool, error) {
				if key != rootKey {
					read.Add(1)
					return nil, false, nil
				}
				if n := int(read.Load()); n < len(old) {
					return old[n], true, nil
				}
				return nil, false, nil
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Inspect(ctx, &ins46Reader{inner: local, onGet: tc.hook()})
			if err != nil {
				t.Errorf("Inspect = %v, want success (ADR 0046 section 3, R2 and R5)", err)
			} else {
				ins46WantInfo(t, "Inspect", got, ins46Whole(7, keys[0], 1))
			}
			run := ins46Snapshots(ctx, &ins46Reader{inner: local, onGet: tc.hook()})
			if run.err != nil {
				t.Errorf("Snapshots = %v, want success (ADR 0046 section 3, R2 and R5)", run.err)
			}
			ins46WantLines(t, "Snapshots", run.lines, []SnapshotInfo{ins46Good(7, keys[0], true)})
		})
	}
}

// TestARootPointerThatMovesEachTimeIsAnError pins R2's end in ADR 0046 section
// 3: after three starts the result is an error and not damage. Section 5's
// table: the error alone, with no line.
func TestARootPointerThatMovesEachTimeIsAnError(t *testing.T) {
	ctx := t.Context()
	local, _ := ins46Bucket(t, ctx, 7)
	moving := func(key string, nth int) ([]byte, bool, error) {
		if key != rootKey {
			return nil, false, nil
		}
		epoch := uint64(100 + nth)
		return ins46RootBytes(t, ins46Root(epoch, si38SnapKey(epoch, ins46Nonce, si38Sum([]byte("pruned"))))), true, nil
	}

	r := &ins46Reader{inner: local, onGet: moving}
	got, err := Inspect(ctx, r)
	ins46WantWraps(t, "Inspect", err, nil)
	ins46WantText(t, "Inspect", err, ins46Moved)
	ins46WantInfo(t, "Inspect", got, Info{})
	if n := ins46SnapGets(r); n > 3 {
		t.Errorf("Inspect made %d Gets of snapshots, want at most three starts: %q (ADR 0046 section 3, R2)", n, r.gets)
	}

	r = &ins46Reader{inner: local, onGet: moving}
	run := ins46Snapshots(ctx, r)
	ins46WantWraps(t, "Snapshots", run.err, nil)
	ins46WantText(t, "Snapshots", run.err, ins46Moved)
	ins46WantLines(t, "Snapshots", run.lines, nil)
	if n := ins46SnapGets(r); n > 3 {
		t.Errorf("Snapshots made %d Gets of snapshots, want at most three starts: %q (ADR 0046 section 3, R2)", n, r.gets)
	}
}

// TestSnapshotsInKeyOrder pins ADR 0046 sections 2, 5 and 7 on a healthy
// bucket: each is called in key order, for both formats, with every field;
// keys that are no snapshot's are counted in Other; and each snapshot is
// fetched once.
func TestSnapshotsInKeyOrder(t *testing.T) {
	ctx := t.Context()
	local, keys := ins46Bucket(t, ctx, 5, 6, 7)
	newer := ins46PutSnap(t, ctx, local, 8) // a mount committed it during the run
	ins46Put(t, ctx, local, lf38Key, si38Gzip(t, []byte(lf38Snap)))
	legacy := SnapshotInfo{Key: lf38Key, Epoch: 3, Check: CheckUnverifiable, Created: time.Unix(0, ins46Time).UTC(),
		Inodes: 2}
	ins46Put(t, ctx, local, snapshotPrefix+".DS_Store", []byte("x"))
	ins46Put(t, ctx, local, keys[0]+".bak", []byte("x"))

	for _, tc := range []struct {
		name   string
		onList func(string, []store.ObjectInfo) ([]store.ObjectInfo, error)
	}{
		{"as listed", nil},
		{"the listing lacks the current one", ins46Hide(keys[2])},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := &ins46Reader{inner: local, onList: tc.onList}
			run := ins46Snapshots(ctx, r)
			if run.err != nil {
				t.Errorf("Snapshots = %v, want nil", run.err)
			}
			ins46WantLines(t, "Snapshots", run.lines, []SnapshotInfo{
				legacy, ins46Good(5, keys[0], false), ins46Good(6, keys[1], false), ins46Good(7, keys[2], true),
				ins46Good(8, newer, false),
			})
			if want := (SnapshotsSkipped{Other: 2}); run.skipped != want {
				t.Errorf("Snapshots skipped %+v, want %+v (ADR 0046 section 2)", run.skipped, want)
			}
			for _, k := range append([]string{lf38Key, newer}, keys...) {
				if n := ins46Count(r.gets, k); n != 1 {
					t.Errorf("Snapshots fetched %q %d times, want once (ADR 0046 section 2)", k, n)
				}
			}
		})
	}
}

// TestSnapshotsOfTheFormat1Fixture pins ADR 0046 section 5's row "Format 1".
func TestSnapshotsOfTheFormat1Fixture(t *testing.T) {
	ctx := t.Context()
	run := ins46Snapshots(ctx, &ins46Reader{inner: lf38Seed(t, ctx)})
	if run.err != nil {
		t.Errorf("Snapshots = %v, want nil (ADR 0046 section 5)", run.err)
	}
	ins46WantLines(t, "Snapshots", run.lines, []SnapshotInfo{{Key: lf38Key, Epoch: 3, Check: CheckUnverifiable,
		Current: true, Created: time.Unix(0, ins46Time).UTC(), Inodes: 2}})
	if run.skipped != (SnapshotsSkipped{}) {
		t.Errorf("Snapshots skipped %+v, want nothing", run.skipped)
	}
}

// TestSnapshotsDescribesADamagedOlderOne pins ADR 0046 sections 2 and 7: each
// way in which an older snapshot's own key and bytes are not sound gives
// CheckDamaged with Err set, and the returned error is nil.
func TestSnapshotsDescribesADamagedOlderOne(t *testing.T) {
	ctx := t.Context()
	good := si38Gzip(t, ins46Body(6))
	doctor := func(mut func(m map[string]any)) func(*testing.T, *store.Local) string {
		return func(t *testing.T, local *store.Local) string {
			return ins46PutStored(t, ctx, local, 6, si38Reencode(t, good, mut))
		}
	}
	f1Key := fmt.Sprintf("%s%020d-%s.json.gz", snapshotPrefix, 6, ins46Nonce)
	f1 := func(stored []byte) func(*testing.T, *store.Local) string {
		return func(t *testing.T, local *store.Local) string {
			ins46Put(t, ctx, local, f1Key, stored)
			return f1Key
		}
	}
	for _, tc := range []struct {
		name  string
		setup func(t *testing.T, local *store.Local) string // returns the key
	}{
		{"a flipped bit", func(t *testing.T, local *store.Local) string {
			key := ins46PutSnap(t, ctx, local, 6)
			ins46Flip(t, ctx, local, key)
			return key
		}},
		{"not gzip, under its right digest", func(t *testing.T, local *store.Local) string {
			return ins46PutStored(t, ctx, local, 6, []byte("not gzip"))
		}},
		{"another epoch", doctor(func(m map[string]any) { m["epoch"] = json.Number("9") })},
		{"format version 1 under a digest", doctor(func(m map[string]any) { m["version"] = json.Number("1") })},
		{"no root inode", doctor(func(m map[string]any) { delete(m["inodes"].(map[string]any), "1") })},
		{"a key without a digest, not gzip", f1([]byte("not gzip"))},
		{"a key without a digest, format version 2", f1(good)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			local, keys := ins46Bucket(t, ctx, 5, 7)
			key := tc.setup(t, local)
			run := ins46Snapshots(ctx, &ins46Reader{inner: local})
			if run.err != nil {
				t.Errorf("Snapshots = %v, want nil: a damaged older snapshot is no error (ADR 0046 section 7)", run.err)
			}
			ins46WantLines(t, "Snapshots", run.lines, []SnapshotInfo{
				ins46Good(5, keys[0], false), {Key: key, Epoch: 6, Check: CheckDamaged}, ins46Good(7, keys[1], true),
			})
		})
	}
}

// TestSnapshotsSkipsAPrunedOne pins rule R3 of ADR 0046 section 3: a listed
// older snapshot that is gone when it is read is counted, and not described.
func TestSnapshotsSkipsAPrunedOne(t *testing.T) {
	ctx := t.Context()
	local, keys := ins46Bucket(t, ctx, 5, 6, 7)
	run := ins46Snapshots(ctx, &ins46Reader{inner: local, onGet: ins46FailGet(keys[0], ins46Gone(keys[0]))})
	if run.err != nil {
		t.Errorf("Snapshots = %v, want nil (ADR 0046 section 3, R3)", run.err)
	}
	ins46WantLines(t, "Snapshots", run.lines, []SnapshotInfo{ins46Good(6, keys[1], false), ins46Good(7, keys[2], true)})
	if want := (SnapshotsSkipped{Pruned: 1}); run.skipped != want {
		t.Errorf("Snapshots skipped %+v, want %+v (ADR 0046 section 7)", run.skipped, want)
	}
}

// TestSnapshotsWhenTheCurrentStateIsWrong pins ADR 0046 sections 2, 5 and 7:
// Snapshots describes every snapshot by its own key and bytes, and only then
// returns what is wrong with the root pointer or the current snapshot, as
// Inspect returns it.
func TestSnapshotsWhenTheCurrentStateIsWrong(t *testing.T) {
	ctx := t.Context()
	for _, tc := range []struct {
		name   string
		damage func(t *testing.T, local *store.Local, rp rootPointer)
		wraps  error
		last   func(key string) SnapshotInfo // the line of the snapshot of epoch 7
	}{
		{"the root pointer is lost", func(t *testing.T, local *store.Local, _ rootPointer) {
			ins46Delete(t, ctx, local, rootKey)
		}, ErrRootLost, func(key string) SnapshotInfo { return ins46Good(7, key, false) }},
		{"the root pointer is not JSON", func(t *testing.T, local *store.Local, _ rootPointer) {
			ins46Put(t, ctx, local, rootKey, []byte("not a root pointer"))
		}, ErrNamespaceIntegrity, func(key string) SnapshotInfo { return ins46Good(7, key, false) }},
		{"the root pointer has another fsid", func(t *testing.T, local *store.Local, rp rootPointer) {
			rp.FSID++
			si38PutRoot(t, ctx, local, rp)
		}, ErrNamespaceIntegrity, func(key string) SnapshotInfo { return ins46Good(7, key, true) }},
		{"the root pointer has another epoch", func(t *testing.T, local *store.Local, rp rootPointer) {
			rp.Epoch = 9
			si38PutRoot(t, ctx, local, rp)
		}, ErrNamespaceIntegrity, func(key string) SnapshotInfo { return ins46Good(7, key, true) }},
		{"the root pointer has format version 1", func(t *testing.T, local *store.Local, rp rootPointer) {
			rp.Version = 1
			si38PutRoot(t, ctx, local, rp)
		}, ErrNamespaceIntegrity, func(key string) SnapshotInfo { return ins46Good(7, key, true) }},
		{"the current snapshot is damaged", func(t *testing.T, local *store.Local, rp rootPointer) {
			ins46Flip(t, ctx, local, rp.Snapshot)
		}, ErrNamespaceIntegrity, func(key string) SnapshotInfo {
			return SnapshotInfo{Key: key, Epoch: 7, Check: CheckDamaged, Current: true}
		}},
		{"the current snapshot is missing", func(t *testing.T, local *store.Local, rp rootPointer) {
			ins46Delete(t, ctx, local, rp.Snapshot)
		}, ErrNamespaceIntegrity, func(key string) SnapshotInfo {
			return SnapshotInfo{Key: key, Epoch: 7, Check: CheckMissing, Current: true}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			local, keys := ins46Bucket(t, ctx, 6, 7)
			tc.damage(t, local, ins46Root(7, keys[1]))
			run := ins46Snapshots(ctx, &ins46Reader{inner: local})
			ins46WantLines(t, "Snapshots", run.lines, []SnapshotInfo{ins46Good(6, keys[0], false), tc.last(keys[1])})
			ins46WantWraps(t, "Snapshots", run.err, tc.wraps)
			if _, err := Inspect(ctx, &ins46Reader{inner: local}); err != nil {
				ins46WantText(t, "Snapshots", run.err, err.Error())
			} else {
				t.Error("Inspect = nil, want the error that Snapshots returns (ADR 0046 section 7)")
			}
		})
	}
}

// TestSnapshotsTakesTheRootPointersEpoch pins SnapshotInfo.Epoch (ADR 0046
// section 7): "the root pointer's if the key has none".
func TestSnapshotsTakesTheRootPointersEpoch(t *testing.T) {
	ctx := t.Context()
	local := si38Local(t)
	rp := ins46Root(3, snapshotPrefix+"odd.json.gz")
	rp.Version = 1
	si38PutRoot(t, ctx, local, rp)
	run := ins46Snapshots(ctx, &ins46Reader{inner: local})
	ins46WantWraps(t, "Snapshots", run.err, ErrNamespaceIntegrity)
	ins46WantLines(t, "Snapshots", run.lines, []SnapshotInfo{{Key: rp.Snapshot, Epoch: 3, Check: CheckMissing, Current: true}})
}

// TestSnapshotsReturnsTheErrorOfEach pins ADR 0046 section 7: an error from
// each ends the run. It is returned unchanged on a healthy bucket. If the root
// pointer or the current snapshot was found wrong first, the error wraps both,
// joined with "; ", the first first.
func TestSnapshotsReturnsTheErrorOfEach(t *testing.T) {
	ctx := t.Context()
	for _, tc := range []struct {
		name   string
		damage func(t *testing.T, local *store.Local, current string)
		wraps  error // nil on a healthy bucket
	}{
		{"healthy", func(*testing.T, *store.Local, string) {}, nil},
		{"the current snapshot is damaged", func(t *testing.T, local *store.Local, current string) {
			ins46Flip(t, ctx, local, current)
		}, ErrNamespaceIntegrity},
		{"the root pointer is lost", func(t *testing.T, local *store.Local, _ string) {
			ins46Delete(t, ctx, local, rootKey)
		}, ErrRootLost},
	} {
		t.Run(tc.name, func(t *testing.T) {
			local, keys := ins46Bucket(t, ctx, 5, 6, 7)
			tc.damage(t, local, keys[2])
			_, first := Inspect(ctx, &ins46Reader{inner: local})
			stop := errors.New("stop")
			calls := 0
			_, err := Snapshots(ctx, &ins46Reader{inner: local}, func(SnapshotInfo) error {
				calls++
				if calls == 2 {
					return stop
				}
				return nil
			})
			if calls != 2 {
				t.Errorf("Snapshots called each %d times, want 2: none after its error (ADR 0046 section 7)", calls)
			}
			if tc.wraps == nil {
				if err != stop {
					t.Errorf("Snapshots = %v, want the error of each, unchanged (ADR 0046 section 7)", err)
				}
				return
			}
			if first == nil {
				t.Fatal("setup: Inspect = nil, want the damage")
			}
			ins46WantWraps(t, "Snapshots", err, tc.wraps)
			if !errors.Is(err, stop) {
				t.Errorf("Snapshots = %v, want it to wrap the error of each too (ADR 0046 section 7)", err)
			}
			ins46WantText(t, "Snapshots", err, first.Error()+"; stop")
		})
	}
}

// TestAStoreErrorOnALaterReadIsNotDamage pins rules R2 and R5 of ADR 0046
// section 3 where the second read of the root pointer fails: whether the first
// read's finding was damage is then not known, so the result is the store's
// error alone. The bucket is healthy.
func TestAStoreErrorOnALaterReadIsNotDamage(t *testing.T) {
	ctx := t.Context()
	local, keys := ins46Bucket(t, ctx, 6, 7)
	for _, tc := range []struct {
		name   string
		absent string // a Get of this key finds nothing
	}{
		{"after the current snapshot was not found", keys[1]},
		{"after the root pointer was not found", rootKey},
	} {
		t.Run(tc.name, func(t *testing.T) {
			hook := func(key string, nth int) ([]byte, bool, error) {
				switch {
				case key == rootKey && nth > 1:
					return nil, true, ins46Err
				case key == tc.absent:
					return nil, true, ins46Gone(key)
				}
				return nil, false, nil
			}
			want := "read root pointer: " + ins46Err.Error()

			got, err := Inspect(ctx, &ins46Reader{inner: local, onGet: hook})
			ins46WantWraps(t, "Inspect", err, nil)
			ins46WantText(t, "Inspect", err, want)
			if !errors.Is(err, ins46Err) {
				t.Errorf("Inspect = %v, want it to wrap the store's error (ADR 0046 section 7)", err)
			}
			ins46WantInfo(t, "Inspect", got, Info{})

			run := ins46Snapshots(ctx, &ins46Reader{inner: local, onGet: hook})
			ins46WantWraps(t, "Snapshots", run.err, nil)
			ins46WantText(t, "Snapshots", run.err, want)
			if !errors.Is(run.err, ins46Err) {
				t.Errorf("Snapshots = %v, want it to wrap the store's error (ADR 0046 section 7)", run.err)
			}
			ins46WantLines(t, "Snapshots", run.lines, nil)
		})
	}
}

// TestAStoreErrorAfterAWrongKeyShapeWrapsBoth pins ADR 0046 section 7: a root
// pointer of version 1 that names a key with a digest is damage before the
// snapshot is read. If that read then fails, Snapshots returns both errors, and
// describes nothing.
func TestAStoreErrorAfterAWrongKeyShapeWrapsBoth(t *testing.T) {
	ctx := t.Context()
	local, keys := ins46Bucket(t, ctx, 6, 7)
	rp := ins46Root(7, keys[1])
	rp.Version = 1
	si38PutRoot(t, ctx, local, rp)
	hook := ins46FailGet(keys[1], ins46Err)
	_, first := Inspect(ctx, &ins46Reader{inner: local, onGet: hook})
	ins46WantWraps(t, "Inspect", first, ErrNamespaceIntegrity)
	if first == nil {
		return
	}
	run := ins46Snapshots(ctx, &ins46Reader{inner: local, onGet: hook})
	ins46WantWraps(t, "Snapshots", run.err, ErrNamespaceIntegrity)
	if !errors.Is(run.err, ins46Err) {
		t.Errorf("Snapshots = %v, want it to wrap the store's error too (ADR 0046 section 7)", run.err)
	}
	ins46WantText(t, "Snapshots", run.err, first.Error()+"; read snapshot "+keys[1]+": "+ins46Err.Error())
	ins46WantLines(t, "Snapshots", run.lines, nil)
}

// TestAStoreErrorIsNotDamage pins ADR 0046 section 8, "Errors are not damage",
// with section 7's texts: one failing call on a healthy bucket gives an error
// that wraps the store's and no sentinel. Info is then empty, and Snapshots has
// described the snapshots before the failure.
func TestAStoreErrorIsNotDamage(t *testing.T) {
	ctx := t.Context()
	local, keys := ins46Bucket(t, ctx, 5, 6, 7)
	empty := si38Local(t)
	for _, tc := range []struct {
		name    string
		reader  func() *ins46Reader
		text    string
		inspect bool // Inspect makes the failing call too
		lines   []SnapshotInfo
	}{
		{"Get of the root pointer", func() *ins46Reader {
			return &ins46Reader{inner: local, onGet: ins46FailGet(rootKey, ins46Err)}
		}, "read root pointer: ", true, nil},
		{"Get of the current snapshot", func() *ins46Reader {
			return &ins46Reader{inner: local, onGet: ins46FailGet(keys[2], ins46Err)}
		}, "read snapshot " + keys[2] + ": ", true, nil},
		{"List", func() *ins46Reader {
			return &ins46Reader{inner: local, onList: ins46FailList}
		}, "list snapshots: ", true, nil},
		{"List without a root pointer", func() *ins46Reader {
			return &ins46Reader{inner: empty, onList: ins46FailList}
		}, "the bucket holds no root pointer, and listing it failed: ", true, nil},
		{"Get of an older snapshot", func() *ins46Reader {
			return &ins46Reader{inner: local, onGet: ins46FailGet(keys[1], ins46Err)}
		}, "read snapshot " + keys[1] + ": ", false, []SnapshotInfo{ins46Good(5, keys[0], false)}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Inspect(ctx, tc.reader())
			if tc.inspect {
				ins46WantWraps(t, "Inspect", err, nil)
				ins46WantText(t, "Inspect", err, tc.text+ins46Err.Error())
				if !errors.Is(err, ins46Err) {
					t.Errorf("Inspect = %v, want it to wrap the store's error (ADR 0046 section 7)", err)
				}
				ins46WantInfo(t, "Inspect", got, Info{})
			} else if err != nil {
				t.Errorf("Inspect = %v, want success: it reads no older snapshot (ADR 0046 section 2)", err)
			}

			run := ins46Snapshots(ctx, tc.reader())
			ins46WantWraps(t, "Snapshots", run.err, nil)
			ins46WantText(t, "Snapshots", run.err, tc.text+ins46Err.Error())
			if !errors.Is(run.err, ins46Err) {
				t.Errorf("Snapshots = %v, want it to wrap the store's error (ADR 0046 section 7)", run.err)
			}
			if tc.name != "List" { // which lines come before a failed listing is not said
				ins46WantLines(t, "Snapshots", run.lines, tc.lines)
			}
		})
	}
}

// TestAStoreErrorAfterDamageWrapsBoth pins ADR 0046 section 7: if a store error
// ends Snapshots after something was found wrong with the root pointer or the
// current snapshot, the error wraps both, joined with "; ", the first first.
func TestAStoreErrorAfterDamageWrapsBoth(t *testing.T) {
	ctx := t.Context()
	local, keys := ins46Bucket(t, ctx, 6, 7)
	ins46Flip(t, ctx, local, keys[1])
	lost, lostKeys := ins46Bucket(t, ctx, 6, 7)
	ins46Delete(t, ctx, lost, rootKey)
	for _, tc := range []struct {
		name   string
		reader *ins46Reader
		wraps  error
		text   string // the store error's part
	}{
		{"a damaged current snapshot and a failing List", &ins46Reader{inner: local, onList: ins46FailList},
			ErrNamespaceIntegrity, "list snapshots: "},
		{"a damaged current snapshot and a failing Get", &ins46Reader{inner: local, onGet: ins46FailGet(keys[0], ins46Err)},
			ErrNamespaceIntegrity, "read snapshot " + keys[0] + ": "},
		{"a lost root pointer and a failing Get", &ins46Reader{inner: lost, onGet: ins46FailGet(lostKeys[1], ins46Err)},
			ErrRootLost, "read snapshot " + lostKeys[1] + ": "},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, first := Inspect(ctx, &ins46Reader{inner: tc.reader.inner})
			if first == nil {
				t.Fatal("setup: Inspect = nil, want the damage")
			}
			run := ins46Snapshots(ctx, tc.reader)
			ins46WantWraps(t, "Snapshots", run.err, tc.wraps)
			if !errors.Is(run.err, ins46Err) {
				t.Errorf("Snapshots = %v, want it to wrap the store's error too (ADR 0046 section 7)", run.err)
			}
			ins46WantText(t, "Snapshots", run.err, first.Error()+"; "+tc.text+ins46Err.Error())
		})
	}
}
