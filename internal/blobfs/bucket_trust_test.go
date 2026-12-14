package blobfs

// Clean-room tests of ADR 0051
// (docs/adr/0051-what-a-bucket-says-is-checked-before-it-is-used.md), written
// without reading the implementation: what a prune pass may delete (section 1),
// a root pointer and a chunk that are too long (section 2), a snapshot that
// decompresses to too much (section 3), the numbers and names that are checked
// where a snapshot is decoded (section 4), what each refusal gives (section 5),
// and the buckets that must mount as before.
//
// This file uses only names that exist without the fix. The tests of the new
// names are in snapshot_limit_test.go.
//
// The helpers si38* are in snapshot_integrity_test.go, ins46* in
// inspect_test.go, vb46* in verify_bucket_test.go, lf38* in
// legacy_format_test.go, prn* in prunable_test.go, pr88* in prune_root_test.go
// and cr30* in chunk_repair_test.go.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"strata/internal/store"
	"strata/internal/vfs"
)

// TestPrunableTakesOnlySnapshotKeys is ADR 0051 section 1: prunable drops every
// key that is not a snapshot's before it counts what to keep.
func TestPrunableTakesOnlySnapshotKeys(t *testing.T) {
	hash := strings.Repeat("ab", 32)
	old5, old6, old7 := prnKey(5, prnLo), si38SnapKey(6, prnLo, hash), prnKey(7, prnHi)
	current := si38SnapKey(9, prnLo, hash)
	keys := []string{
		rootKey,
		chunkPrefix + hash,
		snapshotPrefix + ".DS_Store",
		prnKey(8, "0123456789AB"),
		si38SnapKey(8, "0123456789AB", hash),
		old7 + ".bak",
		old7, old5, old6, current,
	}
	for _, k := range keys {
		if k > current {
			t.Fatalf("setup: the key %q sorts above the current one, want every key below it", k)
		}
	}
	for _, tc := range []struct {
		keep int
		want []string
	}{
		{0, []string{old5, old6, old7}},
		{1, []string{old5, old6}},
		{2, []string{old5}},
		{3, nil},
	} {
		if got := prunable(slices.Clone(keys), current, tc.keep); !slices.Equal(got, tc.want) {
			t.Errorf("prunable(%q, %q, %d)\n  got  %q\n  want %q, the keys of snapshots alone (ADR 0051 section 1)", keys,
				current, tc.keep, got, tc.want)
		}
	}
}

// bt51AnyPrefix is a store whose List ignores its prefix.
type bt51AnyPrefix struct {
	*store.Local
}

var _ store.Store = bt51AnyPrefix{}

func (s bt51AnyPrefix) List(ctx context.Context, _, after string, max int) ([]store.ObjectInfo, error) {
	return s.Local.List(ctx, "", after, max)
}

// TestAPrunePassDeletesNoOtherObject is ADR 0051 section 1 for a backend that
// breaks List's promise: a prune pass over a listing that ignores its prefix
// deletes neither the root pointer nor a chunk.
func TestAPrunePassDeletesNoOtherObject(t *testing.T) {
	ctx := t.Context()
	local := pr88Local(t)
	const what = "New with SnapshotRetention 1, over a store whose List ignores its prefix"
	fs := pr88MustNew(t, ctx, what, pr88Config(bt51AnyPrefix{local}, 1))
	pr88AwaitPassAtCleanup(t, nil, fs, "the prune pass")

	data := bytes.Repeat([]byte("strata!"), 1500) // 10500 bytes, three chunks
	want := []string{rootKey}
	// check waits for the pass that the last commit began, and then requires
	// every object of want.
	check := func(where string) {
		t.Helper()
		pr88WaitPass(t, fs, "the prune pass after "+where)
		for _, key := range want {
			if _, err := local.Get(ctx, key); err != nil {
				t.Fatalf("after the prune pass that followed %s, Get(%q) = %v, want the object: a pass deletes only "+
					"snapshots (ADR 0051 section 1)", where, key, err)
			}
		}
	}
	check("the first commit")

	mustWrite(t, fs, mustCreate(t, fs, fs.Root(), "file"), 0, data)
	for piece := range slices.Chunk(data, 4096) {
		want = append(want, chunkPrefix+si38Sum(piece))
	}
	for i := 1; i <= 4; i++ {
		where := fmt.Sprintf("commit %d", i)
		if err := pr88Commit(t, ctx, fs, fmt.Sprintf("c%d", i), "Sync of "+where); err != nil {
			t.Fatalf("Sync of %s = %v, want success (ADR 0051 section 1)", where, err)
		}
		check(where)
	}

	pr88CheckRemount(t, ctx, local)
	again := pr88MustNew(t, ctx, "a read-only mount of the bucket", si38Config(local, nil, true))
	h, _, err := again.Lookup(ctx, testCaller, again.Root(), "file")
	if err != nil {
		t.Fatalf("Lookup of the file on a new mount = %v, want success (ADR 0051 section 1)", err)
	}
	if got := readAll(t, again, h, len(data)); !bytes.Equal(got, data) {
		t.Errorf("a new mount reads %d bytes that are not the file's %d (ADR 0051 section 1)", len(got), len(data))
	}
}

// bt51Refusal is a change of a snapshot's JSON, and the text that refuses it.
type bt51Refusal struct {
	name string
	mut  func(m map[string]any)
	text string
}

// bt51Inode returns the inode id of a snapshot's JSON.
func bt51Inode(m map[string]any, id string) map[string]any {
	return m["inodes"].(map[string]any)[id].(map[string]any)
}

// bt51Refusals are the changes of ins46Body that ADR 0051 section 4 refuses. In
// it, the first chunk of inode 2 has a hash and the second is a hole.
func bt51Refusals() []bt51Refusal {
	var out []bt51Refusal
	for _, n := range []string{"0", "4095"} {
		out = append(out, bt51Refusal{
			"chunk size " + n,
			func(m map[string]any) { m["chunk_size"] = json.Number(n) },
			"chunk size " + n + " is below the minimum of 4096",
		})
	}
	for i, name := range []string{"a chunk above the chunk size", "a hole above the chunk size"} {
		out = append(out, bt51Refusal{
			name,
			func(m map[string]any) {
				bt51Inode(m, "2")["c"].([]any)[i].(map[string]any)["s"] = json.Number("4097")
			},
			"inode 2 has a chunk of 4097 bytes, and the chunk size is 4096",
		})
	}
	for _, name := range []string{"", ".", "..", "../../x", "a/b", "a" + string(rune(0)) + "b"} {
		out = append(out, bt51Refusal{
			"the entry " + strconv.Quote(name),
			func(m map[string]any) {
				entries := bt51Inode(m, "1")["e"].(map[string]any)
				delete(entries, "b")
				entries[name] = json.Number("3")
			},
			"inode 1 has the entry " + strconv.Quote(name) + ", which is not a file name",
		})
	}
	return out
}

// bt51WantDamagedCurrent requires what ADR 0051 section 5 gives for a refused
// current snapshot of format 2 at epoch 7, the only one of local: New,
// writable and read-only, fails with exactly want, wraps no sentinel and writes
// nothing; the commands fail with that text and the sentinel's.
func bt51WantDamagedCurrent(t *testing.T, ctx context.Context, local *store.Local, key, want string) {
	t.Helper()
	const where = "ADR 0051 sections 3 to 5"
	for _, readOnly := range []bool{false, true} {
		si38WantRefused(t, ctx, local, local, readOnly, want, false, where)
	}

	damaged := want + ": " + si38Integrity
	info, err := Inspect(ctx, local)
	ins46WantWraps(t, "Inspect ("+where+")", err, ErrNamespaceIntegrity)
	ins46WantText(t, "Inspect ("+where+")", err, damaged)
	if info.Check != CheckDamaged {
		t.Errorf("Inspect gave the Check %q, want %q (%s)", info.Check, CheckDamaged, where)
	}

	run := ins46Snapshots(ctx, local)
	ins46WantWraps(t, "Snapshots ("+where+")", run.err, ErrNamespaceIntegrity)
	ins46WantText(t, "Snapshots ("+where+")", run.err, damaged)
	ins46WantLines(t, "Snapshots ("+where+")", run.lines, []SnapshotInfo{
		{Key: key, Epoch: 7, Check: CheckDamaged, Current: true},
	})

	for _, opts := range vb46Options {
		what := vb46Name(opts) + " (" + where + ")"
		got := vb46Verify(ctx, local, opts)
		ins46WantWraps(t, what, got.err, ErrNamespaceIntegrity)
		ins46WantText(t, what, got.err, damaged)
		vb46WantFindings(t, what, "section 7, ADR 0051 section 5", got.found, nil)
	}
}

// TestASnapshotWithABadNumberOrNameIsRefused is ADR 0051 sections 4 and 5 for a
// current snapshot. Its digest is right, so that only the new checks refuse it.
func TestASnapshotWithABadNumberOrNameIsRefused(t *testing.T) {
	ctx := t.Context()
	for _, tc := range bt51Refusals() {
		t.Run(tc.name, func(t *testing.T) {
			local := si38Local(t)
			key := ins46PutStored(t, ctx, local, 7, si38Reencode(t, si38Gzip(t, ins46Body(7)), tc.mut))
			si38PutRoot(t, ctx, local, ins46Root(7, key))
			bt51WantDamagedCurrent(t, ctx, local, key, "decode snapshot "+key+": "+tc.text)
		})
	}
}

// TestAFormatOneSnapshotWithABadNumberIsRefused is ADR 0051 section 4 for a
// bucket of format 1, whose snapshot has no digest.
func TestAFormatOneSnapshotWithABadNumberIsRefused(t *testing.T) {
	ctx := t.Context()
	body := strings.Replace(lf38Snap, `"chunk_size":4096`, `"chunk_size":0`, 1)
	if body == lf38Snap {
		t.Fatal("setup: the format-1 fixture has no chunk size of 4096")
	}
	want := "decode snapshot " + lf38Key + ": chunk size 0 is below the minimum of 4096"
	for _, readOnly := range []bool{false, true} {
		local := lf38Seed(t, ctx)
		ins46Put(t, ctx, local, lf38Key, si38Gzip(t, []byte(body)))
		si38WantRefused(t, ctx, local, local, readOnly, want, false, "ADR 0051 section 4, format 1")
	}
}

// TestAnOlderSnapshotWithABadNumberOrNameIsDescribed is ADR 0051 section 5's
// row on an older snapshot: a mount, Inspect and Verify without All do not read
// it, Snapshots describes it as damaged, and Verify with All gives one finding.
func TestAnOlderSnapshotWithABadNumberOrNameIsDescribed(t *testing.T) {
	ctx := t.Context()
	const where = "(ADR 0051 section 5)"
	for _, tc := range bt51Refusals() {
		t.Run(tc.name, func(t *testing.T) {
			local, current := vb46Bucket(t, ctx)
			older := ins46PutStored(t, ctx, local, 6, si38Reencode(t, si38Gzip(t, ins46Body(6)), tc.mut))

			if err := ins46New(t, ctx, local); err != nil {
				t.Errorf("New = %v, want success: it does not read an older snapshot %s", err, where)
			}
			if info, err := Inspect(ctx, local); err != nil || info.Check != CheckOK {
				t.Errorf("Inspect gave the Check %q and %v, want %q and nil: it does not read an older snapshot %s", info.Check,
					err, CheckOK, where)
			}

			run := ins46Snapshots(ctx, local)
			if run.err != nil {
				t.Errorf("Snapshots = %v, want nil: a damaged older snapshot is no error %s", run.err, where)
			}
			if len(run.lines) != 2 {
				t.Fatalf("Snapshots gave %d lines, want 2 %s: %+v", len(run.lines), where, run.lines)
			}
			first, last := run.lines[0], run.lines[1]
			if first.Key != older || first.Epoch != 6 || first.Check != CheckDamaged || first.Current {
				t.Errorf("Snapshots described the older snapshot as %+v, want the key %q, epoch 6, %q and not current %s", first,
					older, CheckDamaged, where)
			}
			if !errors.Is(first.Err, ErrNamespaceIntegrity) || !strings.Contains(first.Err.Error(), tc.text) {
				t.Errorf("Snapshots gave the older snapshot the Err %v, want %q and the sentinel %s", first.Err, tc.text, where)
			}
			if last.Key != current || last.Check != CheckOK || !last.Current {
				t.Errorf("Snapshots described the current snapshot as %+v, want the key %q, %q and current %s", last, current,
					CheckOK, where)
			}

			for _, opts := range vb46Options {
				what := vb46Name(opts) + " " + where
				got := vb46Verify(ctx, local, opts)
				want := VerifyResult{Epoch: 7, Snapshots: 1, Chunks: 3}
				var findings []Finding
				if opts.All {
					want.DamagedSnapshots = 1
					findings = []Finding{{Kind: FindingSnapshot, Epoch: 6, Key: older}}
				}
				for i, f := range got.found {
					if f.Kind != FindingSnapshot {
						continue
					}
					if f.Err == nil || !strings.Contains(f.Err.Error(), tc.text) {
						t.Errorf("%s reported the older snapshot with the Err %v, want %q", what, f.Err, tc.text)
					}
					got.found[i].Err = nil // the words around the text are not pinned
				}
				vb46Want(t, what, "section 7", got, want, findings, "")
			}
		})
	}
}

// TestASnapshotThatDecompressesToTooMuchIsRefused is ADR 0051 section 3 with
// the real limit: 65 MiB of spaces after good JSON compress about 1,000 times.
// It is not parallel, since it needs the memory.
func TestASnapshotThatDecompressesToTooMuchIsRefused(t *testing.T) {
	const floor = 64 << 20
	ctx := t.Context()
	stored := si38Gzip(t, append(ins46Body(7), bytes.Repeat([]byte(" "), 65<<20)...))
	if 100*len(stored) >= floor {
		t.Fatalf("setup: the snapshot has %d stored bytes, and 100 times that is not below %d", len(stored), floor)
	}
	local := si38Local(t)
	key := ins46PutStored(t, ctx, local, 7, stored)
	si38PutRoot(t, ctx, local, ins46Root(7, key))
	want := fmt.Sprintf("decode snapshot %s: %d stored bytes decompress to more than the 67108864 allowed", key,
		len(stored))
	si38WantRefused(t, ctx, local, local, true, want, false, "ADR 0051 section 3")

	info, err := Inspect(ctx, local)
	ins46WantWraps(t, "Inspect (ADR 0051 section 5)", err, ErrNamespaceIntegrity)
	ins46WantText(t, "Inspect (ADR 0051 section 5)", err, want+": "+si38Integrity)
	if info.Check != CheckDamaged {
		t.Errorf("Inspect gave the Check %q, want %q (ADR 0051 section 5)", info.Check, CheckDamaged)
	}
}

// bt51PadRoot stores the root pointer of local again, with spaces after it, so
// that it has n bytes in all.
func bt51PadRoot(t *testing.T, ctx context.Context, local *store.Local, n int) {
	t.Helper()
	raw, _ := si38ReadRoot(t, ctx, local)
	if len(raw) >= n {
		t.Fatalf("setup: the root pointer has %d bytes, want fewer than %d", len(raw), n)
	}
	ins46Put(t, ctx, local, rootKey, append(slices.Clone(raw), bytes.Repeat([]byte(" "), n-len(raw))...))
}

// TestARootPointerThatIsTooLongIsRefused is ADR 0051 sections 2 and 5: a root
// pointer may have 64 KiB. The spaces after it are no fault of their own: one
// byte less, and the bucket mounts.
func TestARootPointerThatIsTooLongIsRefused(t *testing.T) {
	ctx := t.Context()

	t.Run("65537 bytes", func(t *testing.T) {
		const (
			where = "ADR 0051 sections 2 and 5"
			want  = "read root pointer: store: GET root: at least 65537 bytes, which is more than the 65536 allowed"
		)
		local, keys := ins46Bucket(t, ctx, 6, 7)
		bt51PadRoot(t, ctx, local, 65537)
		for _, readOnly := range []bool{false, true} {
			si38WantRefused(t, ctx, local, local, readOnly, want, false, where)
		}

		damaged := want + ": " + si38Integrity
		info, err := Inspect(ctx, local)
		ins46WantWraps(t, "Inspect ("+where+")", err, ErrNamespaceIntegrity)
		ins46WantText(t, "Inspect ("+where+")", err, damaged)
		ins46WantInfo(t, "Inspect ("+where+")", info, Info{})

		run := ins46Snapshots(ctx, local)
		ins46WantWraps(t, "Snapshots ("+where+")", run.err, ErrNamespaceIntegrity)
		ins46WantText(t, "Snapshots ("+where+")", run.err, damaged)
		ins46WantLines(t, "Snapshots ("+where+")", run.lines, []SnapshotInfo{
			ins46Good(6, keys[0], false), ins46Good(7, keys[1], false),
		})

		for _, opts := range vb46Options {
			what := vb46Name(opts) + " (" + where + ")"
			got := vb46Verify(ctx, local, opts)
			ins46WantWraps(t, what, got.err, ErrNamespaceIntegrity)
			ins46WantText(t, what, got.err, damaged)
			vb46WantFindings(t, what, "section 7, ADR 0051 section 5", got.found, nil)
		}
	})

	t.Run("65536 bytes", func(t *testing.T) {
		local, _ := vb46Bucket(t, ctx)
		bt51PadRoot(t, ctx, local, 65536)
		bt51WantHonest(t, ctx, local)
	})
}

// bt51LongChunk stores the chunk of cr30Victim again, with one byte more than
// its right bytes.
func bt51LongChunk(e *cr30Env) {
	e.t.Helper()
	if err := e.local.Put(e.ctx, cr30Key(), append(cr30Chunk(), 'x')); err != nil {
		e.t.Fatalf("setup: Put(%q): %v", cr30Key(), err)
	}
}

// TestAChunkThatIsTooLongFailsVerification is ADR 0051 section 2, "A chunk that
// is too long", on a mount that verifies chunks: the read fails, the hash is
// Suspect, one record is logged, and the next write of the right bytes repairs
// the object. Without the fix only the text of the error differs.
func TestAChunkThatIsTooLongFailsVerification(t *testing.T) {
	const where = "ADR 0051 section 2, a chunk that is too long"
	e := cr30Setup(t)
	bt51LongChunk(e)
	logs := &si38Capture{}
	fs := e.mount(false, where, func(c *Config) { c.Log = logs.logger() })
	h := e.lookup(fs, cr30Victim, where)

	_, _, err := fs.Read(e.ctx, testCaller, h, 0, 4096)
	if !errors.Is(err, vfs.ErrIO) {
		t.Errorf("Read = %v, want an error that wraps vfs.ErrIO (%s)", err, where)
	}
	want := "chunk " + cr30Hash() + " failed verification: store: GET " + cr30Key() +
		": at least 4097 bytes, which is more than the 4096 allowed: " + vfs.ErrIO.Error()
	if err == nil || err.Error() != want {
		t.Errorf("Read error\n  got  %v\n  want %s\n(%s)", err, want, where)
	}
	e.wantState(fs, chunkSuspect, where+": after the failed read")
	logged := 0
	for _, r := range logs.records() {
		if r.msg == "chunk failed verification" {
			logged++
		}
	}
	if logged != 1 {
		t.Errorf("the mount logged %d records \"chunk failed verification\", want 1 (%s)", logged, where)
	}

	e.writeNew(fs, "copy.bin")
	if err := fs.Sync(e.ctx); err != nil {
		t.Fatalf("Sync of the right bytes = %v, want nil (%s)", err, where)
	}
	e.wantObject(true, where+": after the repairing Sync")
	e.wantRead(fs, h, cr30Chunk(), where+": after the repairing Sync")
}

// TestAChunkThatIsTooLongWithoutVerification is ADR 0051 section 2 with
// --verify-chunks=false: the read fails, and no event fires.
func TestAChunkThatIsTooLongWithoutVerification(t *testing.T) {
	const where = "ADR 0051 section 2, a chunk that is too long, without verification"
	e := cr30Setup(t)
	bt51LongChunk(e)
	fs := e.mount(true, where)
	data, _, err := fs.Read(e.ctx, testCaller, e.lookup(fs, cr30Victim, where), 0, 4096)
	want := "read chunk " + cr30Hash() + ": store: GET " + cr30Key() +
		": at least 4097 bytes, which is more than the 4096 allowed"
	if err == nil || !strings.HasPrefix(err.Error(), want) {
		t.Errorf("Read = %d bytes and the error\n  got  %v\n  want %s\n(%s)", len(data), err, want, where)
	}
	e.wantState(fs, chunkUnknown, where+": after the failed read")
}

// TestVerifyGivesTheLengthOfAChunkThatIsTooLong is ADR 0051 section 2, "For
// verify": such a chunk is wrong-size, and found is its true length. It passes
// without the fix too.
func TestVerifyGivesTheLengthOfAChunkThatIsTooLong(t *testing.T) {
	ctx := t.Context()
	local, _ := vb46Bucket(t, ctx)
	ins46Put(t, ctx, local, vb46A.key(), append(slices.Clone(vb46A.data), 'x'))
	for _, contents := range []bool{false, true} {
		opts := VerifyOptions{Contents: contents}
		vb46Want(t, vb46Name(opts)+" (ADR 0051 section 2)", "section 4", vb46Verify(ctx, local, opts),
			VerifyResult{Epoch: 7, Snapshots: 1, Chunks: 3, WrongSize: 1}, vb46InA(FindingWrongSize, 4097), "")
	}
}

// bt51ReadPanics reads the first bytes of h, and returns what Read panicked
// with, or nil.
func bt51ReadPanics(ctx context.Context, fs *FS, h vfs.Handle) (p any) {
	defer func() { p = recover() }()
	_, _, _ = fs.Read(ctx, testCaller, h, 0, 4096)
	return nil
}

// bt51CanLock tries for 2 seconds to take the namespace lock, and releases it.
func bt51CanLock(fs *FS) bool {
	for end := time.Now().Add(2 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		if fs.mu.TryLock() {
			fs.mu.Unlock()
			return true
		}
		if time.Now().After(end) {
			return false
		}
	}
}

// TestAPanicInReadReleasesTheNamespaceLock is ADR 0051 section 4, its last
// paragraph: Read and readBuffered release the namespace lock also if they
// panic. A chunk size of 0, which no bucket can give any more, makes them divide
// by zero.
func TestAPanicInReadReleasesTheNamespaceLock(t *testing.T) {
	ctx := t.Context()
	for _, buffered := range []bool{false, true} {
		t.Run(fmt.Sprintf("with a buffered write %v", buffered), func(t *testing.T) {
			local := si38Local(t)
			a := pr88MustNew(t, ctx, "setup: New over an empty bucket", si38Config(local, nil, false))
			mustWrite(t, a, mustCreate(t, a, a.Root(), "file"), 0, bytes.Repeat([]byte("x"), 8192))
			if err := a.Close(ctx); err != nil {
				t.Fatalf("setup: Close: %v", err)
			}

			fs := pr88MustNew(t, ctx, "setup: New over the bucket", si38Config(local, nil, false))
			h, _, err := fs.Lookup(ctx, testCaller, fs.Root(), "file")
			if err != nil {
				t.Fatalf("setup: Lookup: %v", err)
			}
			if buffered {
				mustWrite(t, fs, h, 100, []byte("buffered"))
			}
			setChunkSize := func(n uint32) uint32 {
				fs.mu.Lock()
				defer fs.mu.Unlock()
				old := fs.chunkSize
				fs.chunkSize = n
				return old
			}

			size := setChunkSize(0)
			panicked := bt51ReadPanics(ctx, fs, h)
			free := bt51CanLock(fs)
			if !free {
				fs.mu.RUnlock() // what Read left, so that Close cannot hang
			}
			setChunkSize(size)

			if panicked == nil {
				t.Error("setup: Read with a chunk size of 0 did not panic, so this test shows nothing")
			}
			if !free {
				t.Errorf("after Read panicked with %v, the namespace lock could not be taken for 2 seconds, want it released "+
					"(ADR 0051 section 4)", panicked)
			}
			if err := pr88Go(func() error { return fs.Close(ctx) }).wait(t, "Close"); err != nil {
				t.Errorf("Close = %v, want nil", err)
			}
		})
	}
}

// bt51WantHonest requires a mount of local to load, and Inspect, Snapshots and
// Verify to find no damage.
func bt51WantHonest(t *testing.T, ctx context.Context, local *store.Local) {
	t.Helper()
	const where = "(ADR 0051, the bound on every check)"
	sound := func(c SnapshotCheck) bool { return c == CheckOK || c == CheckUnverifiable }
	if err := ins46New(t, ctx, local); err != nil {
		t.Errorf("New = %v, want success: the bucket must mount as before %s", err, where)
	}
	if info, err := Inspect(ctx, local); err != nil || !sound(info.Check) {
		t.Errorf("Inspect gave the Check %q and %v, want no damage %s", info.Check, err, where)
	}
	run := ins46Snapshots(ctx, local)
	if run.err != nil || len(run.lines) == 0 {
		t.Errorf("Snapshots gave %d lines and %v, want at least one and nil %s", len(run.lines), run.err, where)
	}
	for _, line := range run.lines {
		if !sound(line.Check) {
			t.Errorf("Snapshots described %q as %q with the Err %v, want no damage %s", line.Key, line.Check, line.Err, where)
		}
	}
	for _, opts := range vb46Options {
		got := vb46Verify(ctx, local, opts)
		if got.err != nil || len(got.found) != 0 || got.res.Damaged() {
			t.Errorf("%s gave %+v, %v and the findings %+v, want no damage and nil %s", vb46Name(opts), got.res, got.err,
				got.found, where)
		}
	}
}

// TestHonestBucketsLoadAsBefore is ADR 0051's bound on every check: a bucket
// that an earlier build wrote must mount as before. Every row passes without the
// fix too.
func TestHonestBucketsLoadAsBefore(t *testing.T) {
	ctx := t.Context()

	t.Run("format 1", func(t *testing.T) { bt51WantHonest(t, ctx, lf38Seed(t, ctx)) })

	t.Run("format 2", func(t *testing.T) {
		local := si38Local(t)
		fs := pr88MustNew(t, ctx, "New over an empty bucket", si38Config(local, nil, false))
		mustWrite(t, fs, mustCreate(t, fs, fs.Root(), "file"), 0, bytes.Repeat([]byte("strata!"), 1500))
		if err := fs.Close(ctx); err != nil {
			t.Fatalf("setup: Close: %v", err)
		}
		bt51WantHonest(t, ctx, local)
	})

	t.Run("a sparse file with 200000 holes", func(t *testing.T) {
		const size = uint64(200000 * 4096)
		local := si38Local(t)
		fs := pr88MustNew(t, ctx, "New over an empty bucket", si38Config(local, nil, false))
		n := size
		if _, err := fs.SetAttr(ctx, testCaller, mustCreate(t, fs, fs.Root(), "sparse"), vfs.SetAttr{Size: &n}); err != nil {
			t.Fatalf("setup: SetAttr: %v", err)
		}
		if err := fs.Close(ctx); err != nil {
			t.Fatalf("setup: Close: %v", err)
		}
		bt51WantHonest(t, ctx, local)
		if info, err := Inspect(ctx, local); err != nil || info.FileBytes != size {
			t.Errorf("Inspect gave %d file bytes and %v, want %d and nil (ADR 0051 section 3)", info.FileBytes, err, size)
		}
	})

	// A name is not judged by its length or its encoding (section 4).
	replacement := string(rune(0xFFFD))
	for _, tc := range []struct{ name, entry string }{
		{"a name that is U+FFFD", replacement},
		{"a name that holds U+FFFD", "caf" + replacement + ".txt"},
		{"a name of 300 bytes", strings.Repeat("n", 300)},
		{"a name of three dots", "..."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			local := si38Local(t)
			vb46Store(t, ctx, local, vb46A, vb46B, vb46C)
			ns := vb46Base()
			delete(ns[1].Entries, "a")
			ns[1].Entries[tc.entry] = 2
			vb46Commit(t, ctx, local, 7, ns)
			bt51WantHonest(t, ctx, local)
		})
	}

	// The largest chunk size that --chunk-size takes. Only Inspect runs, since a
	// mount could ask for that much memory.
	t.Run("a chunk size of 4294966272", func(t *testing.T) {
		local := si38Local(t)
		key := ins46PutStored(t, ctx, local, 7, si38Gzip(t, []byte(`{"version":2,"epoch":7,"next_ino":2,`+
			`"chunk_size":4294966272,"fsid":12345,"created":1700000000000000000,"inodes":{`+
			`"1":{"id":1,"gen":1,"t":2,"m":493,"u":501,"g":20,"n":2,"sz":0,"at":1,"mt":1,"ct":1}}}`)))
		si38PutRoot(t, ctx, local, ins46Root(7, key))
		info, err := Inspect(ctx, local)
		if err != nil || info.Check != CheckOK || info.ChunkSize != 4294966272 {
			t.Errorf("Inspect gave the Check %q, the chunk size %d and %v, want %q, 4294966272 and nil: there is no upper limit "+
				"(ADR 0051 section 4)", info.Check, info.ChunkSize, err, CheckOK)
		}
	})
}
