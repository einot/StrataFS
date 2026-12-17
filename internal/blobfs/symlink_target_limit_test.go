package blobfs

// Clean-room tests for #172, "SYMLINK accepts a target of any length an RPC
// record carries", written without reading the implementation, from ADR 0052
// (docs/adr/0052-a-symbolic-links-target-is-at-most-4096-bytes.md) section 1
// (the limit), section 2 (the order of the checks), section 4 (links that
// already have a longer target) and section 7 (what the tests show), and from
// the doc comment of vfs.FS.
//
// Covered, with the names section 7 gives them:
//
//   - T1, TestMaxSymlinkTargetIs4096 (section 1)
//   - T2, TestSymlinkTargetOfExactlyTheLimitIsAccepted (section 1)
//   - T3, TestSymlinkTargetOverTheLimitIsRefused (section 1)
//   - T4, TestEmptySymlinkTargetIsStillInval (section 2)
//   - T5, TestSymlinkTargetLengthIsJudgedBeforeUTF8 (section 2)
//   - T6, TestSymlinkTargetOverTheLimitIsRefusedFirst (section 2)
//   - T7, TestExistingLongerSymlinkStillWorks (section 4, by section 7's recipe)
//
// T8, the wire test, is internal/nfs/symlink_target_limit_test.go.
//
// Each test's comment says whether it fails without the fix. The helpers
// newTestFS, mustCreate, quietLog and testCaller are fs_test.go's; un215Dir,
// un215Mkdir, un215StateOf, un215WantUnchanged, un215Remount and un215Find are
// utf8_names_test.go's; dg24Named and dg24Rekey are dangling_entry_test.go's.
// This file's own names are prefixed stl172. Every bucket is under the test's
// t.TempDir(), and nothing sleeps or polls.

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"strata/internal/vfs"
)

// stl172Long is a valid target of one byte more than the limit.
func stl172Long() string { return strings.Repeat("a", vfs.MaxSymlinkTarget+1) }

// stl172Refused makes a Symlink of name with target in a directory of its own,
// dirName, and checks that it fails with want, that the directory's names,
// mtime and ctime are unchanged, and that Lookup of name answers ErrNoEnt.
func stl172Refused(t *testing.T, fs *FS, dirName, name, target string, want error, what string) {
	t.Helper()
	ctx := context.Background()
	dir := un215Dir(t, fs, dirName)
	before := un215StateOf(t, fs, dir)

	if _, _, err := fs.Symlink(ctx, testCaller, dir, name, target, vfs.SetAttr{}); !errors.Is(err, want) {
		t.Errorf("%s = %v, want %v (ADR 0052 sections 1 and 2)", what, err, want)
	}
	un215WantUnchanged(t, fs, dir, before, what)
	if _, _, err := fs.Lookup(ctx, testCaller, dir, name); !errors.Is(err, vfs.ErrNoEnt) {
		t.Errorf("%s: Lookup of %q afterwards = %v, want ErrNoEnt: a refused call makes no link (ADR 0052 "+
			"section 1)", what, name, err)
	}
}

// stl172WantLink looks up name in dir and checks that it is a link whose
// target, as ReadLink returns it, is target, and whose size is len(target).
func stl172WantLink(t *testing.T, fs *FS, dir vfs.Handle, name, target, when string) {
	t.Helper()
	ctx := context.Background()
	h, _, err := fs.Lookup(ctx, testCaller, dir, name)
	if err != nil {
		t.Errorf("%s: Lookup(%q) = %v, want the link found", when, name, err)
		return
	}
	got, err := fs.ReadLink(ctx, h)
	if err != nil {
		t.Errorf("%s: ReadLink of %q = %v, want its target", when, name, err)
	} else if got != target {
		t.Errorf("%s: ReadLink of %q returns %d bytes, want the %d bytes of the target, byte for byte (ADR 0052 "+
			"sections 1 and 4)", when, name, len(got), len(target))
	}
	attr, err := fs.GetAttr(ctx, h)
	if err != nil {
		t.Errorf("%s: GetAttr of %q = %v, want its attributes", when, name, err)
		return
	}
	if attr.Type != vfs.TypeLnk {
		t.Errorf("%s: GetAttr of %q reports type %d, want TypeLnk (%d)", when, name, attr.Type, vfs.TypeLnk)
	}
	if attr.Size != uint64(len(target)) {
		t.Errorf("%s: GetAttr of %q reports size %d, want %d, the length of the target (ADR 0052 sections 1 "+
			"and 4)", when, name, attr.Size, len(target))
	}
}

// TestMaxSymlinkTargetIs4096 is T1 of ADR 0052 section 7, and pins section 1:
// the limit is 4096 bytes.
//
// It pins the contract, and passes without the fix.
func TestMaxSymlinkTargetIs4096(t *testing.T) {
	if vfs.MaxSymlinkTarget != 4096 {
		t.Errorf("vfs.MaxSymlinkTarget is %d, want 4096 (ADR 0052 section 1)", vfs.MaxSymlinkTarget)
	}
}

// TestSymlinkTargetOfExactlyTheLimitIsAccepted is T2 of ADR 0052 section 7,
// and pins section 1: a target of exactly 4096 bytes is accepted, ReadLink
// returns it byte for byte, and GetAttr reports TypeLnk and size 4096, before
// and after a clean stop and a new mount.
//
// It pins behaviour that must not change, and passes without the fix.
func TestSymlinkTargetOfExactlyTheLimitIsAccepted(t *testing.T) {
	ctx := context.Background()
	fs, st, _ := newTestFS(t)
	dir := un215Mkdir(t, fs, fs.Root(), "dir")

	// Not all one byte, so that a target cut or reordered does not compare
	// equal by chance.
	var b strings.Builder
	for i := 0; b.Len() < vfs.MaxSymlinkTarget; i++ {
		b.WriteString(fmt.Sprintf("%d/", i))
	}
	target := b.String()[:vfs.MaxSymlinkTarget]
	if len(target) != 4096 || !utf8.ValidString(target) {
		t.Fatalf("setup: the target has %d bytes (valid UTF-8 %v), want 4096 of valid UTF-8", len(target),
			utf8.ValidString(target))
	}

	if _, _, err := fs.Symlink(ctx, testCaller, dir, "max", target, vfs.SetAttr{}); err != nil {
		t.Fatalf("Symlink with a target of exactly %d bytes = %v, want nil (ADR 0052 section 1)", len(target), err)
	}
	stl172WantLink(t, fs, dir, "max", target, "before the remount")

	again := un215Remount(t, fs, st, false)
	stl172WantLink(t, again, un215Find(t, again, "dir"), "max", target, "after the remount")
}

// TestSymlinkTargetOverTheLimitIsRefused is T3 of ADR 0052 section 7, and pins
// section 1: a target of more than 4096 bytes fails with ErrNameTooLong and
// changes nothing, for a target of 4097 bytes and one of 8 MiB minus 64 bytes.
//
// It fails without the fix.
func TestSymlinkTargetOverTheLimitIsRefused(t *testing.T) {
	fs, _, _ := newTestFS(t)
	for i, n := range []int{vfs.MaxSymlinkTarget + 1, 8<<20 - 64} {
		target := strings.Repeat("a", n)
		stl172Refused(t, fs, fmt.Sprintf("case-%d", i), "link", target, vfs.ErrNameTooLong,
			fmt.Sprintf("Symlink with a valid target of %d bytes", n))
	}
}

// TestEmptySymlinkTargetIsStillInval is T4 of ADR 0052 section 7, and pins
// section 2's first check: an empty target fails with ErrInval and changes
// nothing.
//
// It pins behaviour that must not change, and passes without the fix.
func TestEmptySymlinkTargetIsStillInval(t *testing.T) {
	fs, _, _ := newTestFS(t)
	stl172Refused(t, fs, "dir", "link", "", vfs.ErrInval, "Symlink with an empty target")
}

// TestSymlinkTargetLengthIsJudgedBeforeUTF8 is T5 of ADR 0052 section 7, and
// pins section 2's order: a target of 4097 bytes that is not valid UTF-8 fails
// with ErrNameTooLong, and one of 4096 bytes that is not valid UTF-8 still
// fails with ErrInval. Neither changes anything.
//
// Without the fix the first case fails. The second pins behaviour that must
// not change, and passes there.
func TestSymlinkTargetLengthIsJudgedBeforeUTF8(t *testing.T) {
	fs, _, _ := newTestFS(t)
	cases := []struct {
		target string
		want   error
	}{
		{strings.Repeat("a", 4096) + "\xff", vfs.ErrNameTooLong},
		{strings.Repeat("a", 4095) + "\xff", vfs.ErrInval},
	}
	for i, c := range cases {
		if utf8.ValidString(c.target) {
			t.Fatalf("setup: case %d's target is valid UTF-8, so it tests nothing here", i)
		}
		stl172Refused(t, fs, fmt.Sprintf("case-%d", i), "link", c.target, c.want,
			fmt.Sprintf("Symlink with a target of %d bytes that is not valid UTF-8", len(c.target)))
	}
}

// TestSymlinkTargetOverTheLimitIsRefusedFirst is T6 of ADR 0052 section 7, and
// pins section 2: a target that is too long is refused before everything else,
// so ahead of a read-only mount's refusal, of permission, of the directory
// handle, of the name's own checks and of a set guard. In each subtest a valid
// target shows the refusal that would otherwise answer.
//
// Without the fix the second call of every subtest fails. In the subtest of a
// name that is too long both answers are ErrNameTooLong, so it shows only that
// the target is not judged after the name.
func TestSymlinkTargetOverTheLimitIsRefusedFirst(t *testing.T) {
	// check makes the same Symlink with the valid target "file", which must
	// fail with one of others, and with a target of 4097 bytes, which must fail
	// with ErrNameTooLong.
	check := func(t *testing.T, fs *FS, c vfs.Caller, dir vfs.Handle, name string, sa vfs.SetAttr, others ...error) {
		t.Helper()
		ctx := context.Background()
		long := stl172Long()
		if _, _, err := fs.Symlink(ctx, c, dir, name, "file", sa); !slices.Contains(others, err) {
			t.Errorf("control: Symlink with the target %q = %v, want one of %v", "file", err, others)
		}
		if _, _, err := fs.Symlink(ctx, c, dir, name, long, sa); !errors.Is(err, vfs.ErrNameTooLong) {
			t.Errorf("Symlink with a target of %d bytes = %v, want ErrNameTooLong: the target is checked before "+
				"everything else (ADR 0052 section 2)", len(long), err)
		}
	}

	t.Run("before a read-only mount", func(t *testing.T) {
		rw, st, _ := newTestFS(t)
		un215Dir(t, rw, "dir")
		fs := un215Remount(t, rw, st, true)
		check(t, fs, testCaller, un215Find(t, fs, "dir"), "link", vfs.SetAttr{}, vfs.ErrROFS)
	})

	t.Run("before permission", func(t *testing.T) {
		fs, _, _ := newTestFS(t)
		dir := un215Dir(t, fs, "dir") // 501:20, mode 0755
		check(t, fs, vfs.Caller{UID: 502, GID: 30}, dir, "link", vfs.SetAttr{}, vfs.ErrAcces)
	})

	t.Run("before the directory handle", func(t *testing.T) {
		fs, _, _ := newTestFS(t)
		check(t, fs, testCaller, vfs.Handle{1, 2, 3}, "link", vfs.SetAttr{}, vfs.ErrBadHandle, vfs.ErrStale)
	})

	t.Run("before a name that is too long", func(t *testing.T) {
		fs, _, _ := newTestFS(t)
		dir := un215Dir(t, fs, "dir")
		check(t, fs, testCaller, dir, strings.Repeat("a", 256), vfs.SetAttr{}, vfs.ErrNameTooLong)
	})

	t.Run("before a set guard", func(t *testing.T) {
		fs, _, _ := newTestFS(t)
		dir := un215Dir(t, fs, "dir")
		guard := time.Unix(1_700_000_000, 0)
		check(t, fs, testCaller, dir, "link", vfs.SetAttr{Guard: &guard}, vfs.ErrInval)
	})
}

// TestExistingLongerSymlinkStillWorks is T7 of ADR 0052 section 7, and pins
// section 4: a link whose target is longer than the limit, left by a build
// that allowed it, is loaded by a mount, read whole by ReadLink, reported with
// its target's length as its size, renamed and removed, and each change is
// still there after a clean stop and a new mount.
//
// No call can make such a link after the fix, so the test changes a snapshot
// by section 7's recipe: a link "long" with the target "short" is made and
// committed by Close; the snapshot the root pointer names is decoded, the
// link's Target set to 8192 bytes and its Size to 8192, re-encoded, and put
// back by dg24Rekey; the first mount is never used again; and the bucket is
// mounted afresh.
//
// It pins behaviour that must not change, and passes without the fix.
func TestExistingLongerSymlinkStillWorks(t *testing.T) {
	ctx := context.Background()
	long := strings.Repeat("x", 8192)

	first, st, _ := newTestFS(t)
	dir := un215Mkdir(t, first, first.Root(), "dir")
	if _, _, err := first.Symlink(ctx, testCaller, dir, "long", "short", vfs.SetAttr{}); err != nil {
		t.Fatalf("setup: Symlink of %q with the target %q = %v", "long", "short", err)
	}
	// Close makes the final commit. The first mount is never used again (ADR
	// 0052 section 7, step 5).
	if err := first.Close(ctx); err != nil {
		t.Fatalf("setup: Close of the first mount: %v", err)
	}

	rp, snap, err := dg24Named(ctx, st)
	if err != nil {
		t.Fatalf("setup: %v", err)
	}
	dirID, ok := snap.Inodes[rootInodeID].Entries["dir"]
	if !ok {
		t.Fatalf("setup: the root directory in %q has no entry %q", rp.Snapshot, "dir")
	}
	dirIno := snap.Inodes[dirID]
	if dirIno == nil {
		t.Fatalf("setup: the entry %q in %q names no inode (%d)", "dir", rp.Snapshot, dirID)
	}
	linkID, ok := dirIno.Entries["long"]
	if !ok {
		t.Fatalf("setup: the directory %q in %q has no entry %q", "dir", rp.Snapshot, "long")
	}
	link := snap.Inodes[linkID]
	if link == nil {
		t.Fatalf("setup: the entry %q in %q names no inode (%d)", "long", rp.Snapshot, linkID)
	}
	if link.Type != vfs.TypeLnk || link.Target != "short" {
		t.Fatalf("setup: the inode %d is of type %d with the target %q, want a link to %q", linkID, link.Type,
			link.Target, "short")
	}
	link.Target = long
	link.Size = uint64(len(long))
	body, err := encodeSnapshot(snap)
	if err != nil {
		t.Fatalf("setup: encodeSnapshot: %v", err)
	}
	if err := dg24Rekey(ctx, st, rp, body); err != nil {
		t.Fatalf("setup: %v", err)
	}

	fs, err := New(ctx, Config{Store: st, ChunkSize: 4096, OwnerUID: 501, OwnerGID: 20, Log: quietLog()})
	if err != nil {
		t.Fatalf("New on a bucket that holds a link with a target of %d bytes = %v, want success: a mount loads "+
			"it (ADR 0052 section 4)", len(long), err)
	}
	dir = un215Find(t, fs, "dir")
	stl172WantLink(t, fs, dir, "long", long, "on the new mount")

	if err := fs.Rename(ctx, testCaller, dir, "long", dir, "moved"); err != nil {
		t.Errorf("Rename of the link with a target of %d bytes = %v, want nil (ADR 0052 section 4)", len(long), err)
	}
	if _, _, err := fs.Lookup(ctx, testCaller, dir, "long"); !errors.Is(err, vfs.ErrNoEnt) {
		t.Errorf("Lookup of %q after the Rename = %v, want ErrNoEnt", "long", err)
	}
	stl172WantLink(t, fs, dir, "moved", long, "after the Rename")

	fs = un215Remount(t, fs, st, false)
	dir = un215Find(t, fs, "dir")
	stl172WantLink(t, fs, dir, "moved", long, "after the Rename and a remount")

	if err := fs.Remove(ctx, testCaller, dir, "moved"); err != nil {
		t.Errorf("Remove of the link with a target of %d bytes = %v, want nil (ADR 0052 section 4)", len(long), err)
	}
	if _, _, err := fs.Lookup(ctx, testCaller, dir, "moved"); !errors.Is(err, vfs.ErrNoEnt) {
		t.Errorf("Lookup of %q after the Remove = %v, want ErrNoEnt", "moved", err)
	}

	fs = un215Remount(t, fs, st, false)
	dir = un215Find(t, fs, "dir")
	if _, _, err := fs.Lookup(ctx, testCaller, dir, "moved"); !errors.Is(err, vfs.ErrNoEnt) {
		t.Errorf("Lookup of %q after the Remove and a remount = %v, want ErrNoEnt", "moved", err)
	}
}
