package blobfs

// Clean-room tests for #7, an EXCLUSIVE create that stores the client's
// verifier with the file, written without reading the implementation, from
// ADR 0041 (docs/adr/0041-an-exclusive-create-stores-its-verifier-with-the-file.md)
// sections 1 (the contract, vfs.FS.CreateExclusive in internal/vfs/vfs.go),
// 2 (what is stored and compared), 3 (what clears the verifier), 7
// (concurrency) and 11 (the test surface, items 1 to 12), and ADR 0038
// sections 1 and 9 for the snapshot's "cv" encoding.
//
// Covered, by ADR 0041 section 11 item:
//   1  TestExclusiveCreateMakesAFile
//   2  TestExclusiveCreateRetransmissionMatches
//   3  TestExclusiveCreateConflictIsExist
//   4  TestExclusiveCreateVerifierEncoding
//   5  TestSetAttrClearsTheExclusiveVerifier
//   6  TestWhatDoesNotClearTheExclusiveVerifier
//   7  TestWriteClearsTheExclusiveVerifier
//   8  TestExclusiveCreateRenameAndRemove
//   9  TestExclusiveCreateAcrossARestart
//   10 TestExclusiveCreateRefusalOrder
//   11 TestExclusiveCreateConcurrent
//   12 TestExclusiveCreateLoadedVerifier
//
// And, beyond section 11's items:
//   section 3, a refused SetAttr with a size: TestRefusedSizeSetAttrKeepsTheExclusiveVerifier
//   section 2 step 2, an entry that names no inode: TestExclusiveCreateOfADanglingEntryIsExist
//
// "Changes nothing" is checked as ADR 0038 V1 allows: after a Sync, a call
// that changes nothing marks nothing dirty, so a further Sync writes nothing
// and the root pointer is byte-for-byte as it was; and the directory's mtime
// and ctime are as they were. Helpers named si38*, cv38Seed, newTestFS,
// mustCreate, mustWrite, quietLog and testCaller live in other test files of
// this package.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"strata/internal/store"
	"strata/internal/vfs"
)

var (
	// ev7V is the verifier ADR 0041 section 11 item 4 names, and ev7VHex its
	// encoding in the snapshot (ADR 0038 section 1).
	ev7V    = [8]byte{0x01, 0x23, 0x45, 0x67, 0x89, 0xab, 0xcd, 0xef}
	ev7VHex = "0123456789abcdef"

	// ev7W is another verifier, and ev7Zero the all-zero one, which is a
	// verifier like any other (ADR 0041 section 1).
	ev7W    = [8]byte{0xfe, 0xdc, 0xba, 0x98, 0x76, 0x54, 0x32, 0x10}
	ev7Zero = [8]byte{}

	// ev7Other is a caller that is neither the owner, 501:20, nor root.
	ev7Other = vfs.Caller{UID: 502, GID: 30}
	ev7Root  = vfs.Caller{UID: 0, GID: 0}
)

// ev7Excl makes a CreateExclusive call that must succeed.
func ev7Excl(t *testing.T, fs *FS, c vfs.Caller, dir vfs.Handle, name string, v [8]byte, where string) (vfs.Handle, vfs.Attr) {
	t.Helper()
	h, a, err := fs.CreateExclusive(t.Context(), c, dir, name, v)
	if err != nil {
		t.Fatalf("CreateExclusive(%q, %x) by %d:%d = %v, want nil (%s)", name, v, c.UID, c.GID, err, where)
	}
	if len(h) == 0 {
		t.Fatalf("CreateExclusive(%q, %x) returned an empty handle (%s)", name, v, where)
	}
	return h, a
}

// ev7Matches checks that a CreateExclusive of name in dir by testCaller with
// v returns nil and the handle want.
func ev7Matches(t *testing.T, fs *FS, dir vfs.Handle, name string, v [8]byte, want vfs.Handle, where string) {
	t.Helper()
	h, _, err := fs.CreateExclusive(t.Context(), testCaller, dir, name, v)
	if err != nil {
		t.Errorf("CreateExclusive(%q, %x), a retransmission, = %v, want nil: a regular file that holds the "+
			"verifier answers with itself (%s)", name, v, err, where)
		return
	}
	if !bytes.Equal(h, want) {
		t.Errorf("CreateExclusive(%q, %x), a retransmission, returned handle %x, want the file's %x (%s)", name, v,
			h, want, where)
	}
}

// ev7Exists checks that a CreateExclusive of name in dir by testCaller with v
// fails with ErrExist.
func ev7Exists(t *testing.T, fs *FS, dir vfs.Handle, name string, v [8]byte, where string) {
	t.Helper()
	_, _, err := fs.CreateExclusive(t.Context(), testCaller, dir, name, v)
	if err != vfs.ErrExist {
		t.Errorf("CreateExclusive(%q, %x) = %v, want ErrExist (%v) (%s)", name, v, err, vfs.ErrExist, where)
	}
}

// ev7Sync commits, and fails the test if it cannot.
func ev7Sync(t *testing.T, fs *FS, where string) {
	t.Helper()
	if err := fs.Sync(t.Context()); err != nil {
		t.Fatalf("Sync = %v, want nil (%s)", err, where)
	}
}

// ev7Inode returns inode id's JSON object from the snapshot the root pointer
// names.
func ev7Inode(t *testing.T, ctx context.Context, local *store.Local, id uint64, where string) map[string]any {
	t.Helper()
	_, rp := si38ReadRoot(t, ctx, local)
	_, m := si38SnapJSON(t, ctx, local, rp.Snapshot)
	inodes, ok := si38Obj(m, "inodes")
	if !ok {
		t.Fatalf("the snapshot %q has no inodes object (%s)", rp.Snapshot, where)
	}
	ino, ok := si38Obj(inodes, strconv.FormatUint(id, 10))
	if !ok {
		t.Fatalf("the snapshot %q has no inode %d (%s)", rp.Snapshot, id, where)
	}
	return ino
}

// ev7NoCV checks, after the caller's Sync, that inode id has no "cv" key.
func ev7NoCV(t *testing.T, ctx context.Context, local *store.Local, id uint64, where string) {
	t.Helper()
	ino := ev7Inode(t, ctx, local, id, where)
	if v, has := ino["cv"]; has {
		t.Errorf("inode %d has \"cv\" %v in the snapshot, want no cv key: it holds no verifier (%s)", id, v, where)
	}
}

// ev7HasCV checks, after the caller's Sync, that inode id's "cv" is want.
func ev7HasCV(t *testing.T, ctx context.Context, local *store.Local, id uint64, want, where string) {
	t.Helper()
	ino := ev7Inode(t, ctx, local, id, where)
	got, ok := ino["cv"].(string)
	if !ok || got != want {
		t.Errorf("inode %d's \"cv\" in the snapshot = %v, want %q: sixteen lowercase hex digits, the eight bytes "+
			"in wire order (ADR 0038 section 1; %s)", id, ino["cv"], want, where)
	}
}

// ev7AttrDiff describes how a and b differ, or returns "".
func ev7AttrDiff(a, b vfs.Attr) string {
	var d []string
	if a.Type != b.Type {
		d = append(d, fmt.Sprintf("type %d vs %d", a.Type, b.Type))
	}
	if a.Mode != b.Mode {
		d = append(d, fmt.Sprintf("mode %o vs %o", a.Mode, b.Mode))
	}
	if a.NLink != b.NLink {
		d = append(d, fmt.Sprintf("nlink %d vs %d", a.NLink, b.NLink))
	}
	if a.UID != b.UID || a.GID != b.GID {
		d = append(d, fmt.Sprintf("owner %d:%d vs %d:%d", a.UID, a.GID, b.UID, b.GID))
	}
	if a.Size != b.Size {
		d = append(d, fmt.Sprintf("size %d vs %d", a.Size, b.Size))
	}
	if a.FileID != b.FileID {
		d = append(d, fmt.Sprintf("fileid %d vs %d", a.FileID, b.FileID))
	}
	if !a.ATime.Equal(b.ATime) {
		d = append(d, fmt.Sprintf("atime %v vs %v", a.ATime, b.ATime))
	}
	if !a.MTime.Equal(b.MTime) {
		d = append(d, fmt.Sprintf("mtime %v vs %v", a.MTime, b.MTime))
	}
	if !a.CTime.Equal(b.CTime) {
		d = append(d, fmt.Sprintf("ctime %v vs %v", a.CTime, b.CTime))
	}
	return strings.Join(d, ", ")
}

// ev7Unchanged runs op between two Syncs and checks that it changed nothing:
// the root pointer is byte-for-byte as it was, and dir's mtime and ctime are as
// they were.
func ev7Unchanged(t *testing.T, fs *FS, local *store.Local, dir vfs.Handle, where string, op func()) {
	t.Helper()
	ctx := t.Context()
	ev7Sync(t, fs, "the Sync before "+where)
	before, _ := si38ReadRoot(t, ctx, local)
	da, err := fs.GetAttr(ctx, dir)
	if err != nil {
		t.Fatalf("GetAttr of the directory before %s = %v (%s)", where, err, where)
	}
	op()
	ev7Sync(t, fs, "the Sync after "+where)
	after, _ := si38ReadRoot(t, ctx, local)
	db, err := fs.GetAttr(ctx, dir)
	if err != nil {
		t.Fatalf("GetAttr of the directory after %s = %v (%s)", where, err, where)
	}
	if !bytes.Equal(before, after) {
		t.Errorf("%s changed the bucket: the root pointer was %q and is %q; want nothing written, since a call "+
			"that changes nothing marks nothing dirty (ADR 0041 section 1 and section 2; ADR 0038 V1)", where, before,
			after)
	}
	if !da.MTime.Equal(db.MTime) || !da.CTime.Equal(db.CTime) {
		t.Errorf("%s changed the directory's times: mtime %v -> %v, ctime %v -> %v; want them unchanged "+
			"(ADR 0041 section 1 and section 2)", where, da.MTime, db.MTime, da.CTime, db.CTime)
	}
}

// ev7CountName counts the entries named name that ReadDir lists in dir.
func ev7CountName(t *testing.T, fs *FS, dir vfs.Handle, name string) int {
	t.Helper()
	ctx := t.Context()
	var cookie uint64
	var verf [8]byte
	n := 0
	for i := 0; i < 10000; i++ {
		es, eof, ov, err := fs.ReadDir(ctx, testCaller, dir, cookie, verf, 65536, false)
		if err != nil {
			t.Fatalf("ReadDir = %v", err)
		}
		for _, e := range es {
			if e.Name == name {
				n++
			}
		}
		if eof || len(es) == 0 {
			return n
		}
		cookie = es[len(es)-1].Cookie
		verf = ov
	}
	t.Fatalf("ReadDir did not reach eof")
	return n
}

// TestExclusiveCreateMakesAFile is ADR 0041 section 11 item 1 (sections 1
// and 2 step 3): a CreateExclusive of a new name returns nil and a regular
// file, mode 0o644, owned by the caller's uid and gid, size 0, link count 1;
// Lookup of the name returns the same handle.
func TestExclusiveCreateMakesAFile(t *testing.T) {
	cases := []struct {
		name   string
		caller vfs.Caller
		sub    bool // make the file in a 0o777 directory rather than the root
	}{
		{"owner in the root", testCaller, false},
		{"another caller in a 0777 directory", ev7Other, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			where := "ADR 0041 section 11 item 1, sections 1 and 2 step 3, " + tc.name
			ctx := t.Context()
			fs, _, _ := newTestFS(t)
			dir := fs.Root()
			if tc.sub {
				mode := uint32(0o777)
				d, da, err := fs.Mkdir(ctx, testCaller, fs.Root(), "open", vfs.SetAttr{Mode: &mode})
				if err != nil {
					t.Fatalf("setup: Mkdir(open, 0777) = %v", err)
				}
				if da.Mode != 0o777 {
					t.Fatalf("setup: Mkdir(open, 0777) made mode %o, want 0777", da.Mode)
				}
				dir = d
			}
			h, a := ev7Excl(t, fs, tc.caller, dir, "made.txt", ev7V, where)
			if a.Type != vfs.TypeReg {
				t.Errorf("type = %d, want TypeReg (%s)", a.Type, where)
			}
			if a.Mode != 0o644 {
				t.Errorf("mode = %o, want 644: the file Create would make given an empty SetAttr (%s)", a.Mode, where)
			}
			if a.UID != tc.caller.UID || a.GID != tc.caller.GID {
				t.Errorf("owner = %d:%d, want the caller's %d:%d (%s)", a.UID, a.GID, tc.caller.UID, tc.caller.GID,
					where)
			}
			if a.Size != 0 {
				t.Errorf("size = %d, want 0 (%s)", a.Size, where)
			}
			if a.NLink != 1 {
				t.Errorf("nlink = %d, want 1 (%s)", a.NLink, where)
			}
			lh, la, err := fs.Lookup(ctx, tc.caller, dir, "made.txt")
			if err != nil {
				t.Fatalf("Lookup(made.txt) = %v, want nil (%s)", err, where)
			}
			if !bytes.Equal(lh, h) {
				t.Errorf("Lookup(made.txt) handle = %x, want CreateExclusive's %x (%s)", lh, h, where)
			}
			if la.FileID != a.FileID {
				t.Errorf("Lookup(made.txt) fileid = %d, want CreateExclusive's %d (%s)", la.FileID, a.FileID, where)
			}
		})
	}
}

// TestExclusiveCreateRetransmissionMatches is ADR 0041 section 11 item 2
// (section 1; section 2 step 2; #7's done-when 1): the same name and verifier
// again returns nil, the same handle and the attributes GetAttr reports, and
// changes nothing.
func TestExclusiveCreateRetransmissionMatches(t *testing.T) {
	where := "ADR 0041 section 11 item 2, section 2 step 2"
	ctx := t.Context()
	fs, local, _ := newTestFS(t)
	h, _ := ev7Excl(t, fs, testCaller, fs.Root(), "again.txt", ev7V, where)
	ev7Sync(t, fs, where)
	before, err := fs.GetAttr(ctx, h)
	if err != nil {
		t.Fatalf("GetAttr of the file = %v (%s)", err, where)
	}
	ev7Unchanged(t, fs, local, fs.Root(), "a matching retransmission", func() {
		h2, a2, err := fs.CreateExclusive(ctx, testCaller, fs.Root(), "again.txt", ev7V)
		if err != nil {
			t.Fatalf("the retransmission = %v, want nil: a regular file that holds the verifier answers with "+
				"itself (%s)", err, where)
		}
		if !bytes.Equal(h2, h) {
			t.Errorf("the retransmission's handle = %x, want the first's %x (%s)", h2, h, where)
		}
		if d := ev7AttrDiff(a2, before); d != "" {
			t.Errorf("the retransmission's attributes differ from GetAttr's taken before it: %s; want them "+
				"as GetAttr would report them (ADR 0041 section 1; %s)", d, where)
		}
	})
	after, err := fs.GetAttr(ctx, h)
	if err != nil {
		t.Fatalf("GetAttr of the file after = %v (%s)", err, where)
	}
	if d := ev7AttrDiff(after, before); d != "" {
		t.Errorf("the retransmission changed the file's attributes: %s; want nothing changed (ADR 0041 section 1; "+
			"%s)", d, where)
	}
}

// TestExclusiveCreateConflictIsExist is ADR 0041 section 11 item 3 (section
// 1; section 2 step 2; #7's done-when 2): a name holding anything but a
// regular file with an equal verifier gives ErrExist and changes nothing.
func TestExclusiveCreateConflictIsExist(t *testing.T) {
	cases := []struct {
		name  string
		setup func(t *testing.T, fs *FS) // makes "x" in the root
		verf  [8]byte
	}{
		{"another verifier", func(t *testing.T, fs *FS) {
			ev7Excl(t, fs, testCaller, fs.Root(), "x", ev7V, "setup")
		}, ev7W},
		{"a Create'd file, verifier V", func(t *testing.T, fs *FS) { mustCreate(t, fs, fs.Root(), "x") }, ev7V},
		{"a Create'd file, verifier W", func(t *testing.T, fs *FS) { mustCreate(t, fs, fs.Root(), "x") }, ev7W},
		{"a Create'd file, all-zero verifier", func(t *testing.T, fs *FS) { mustCreate(t, fs, fs.Root(), "x") },
			ev7Zero},
		{"a directory", func(t *testing.T, fs *FS) {
			if _, _, err := fs.Mkdir(t.Context(), testCaller, fs.Root(), "x", vfs.SetAttr{}); err != nil {
				t.Fatalf("setup: Mkdir(x) = %v", err)
			}
		}, ev7V},
		{"a directory, all-zero verifier", func(t *testing.T, fs *FS) {
			if _, _, err := fs.Mkdir(t.Context(), testCaller, fs.Root(), "x", vfs.SetAttr{}); err != nil {
				t.Fatalf("setup: Mkdir(x) = %v", err)
			}
		}, ev7Zero},
		{"a symbolic link", func(t *testing.T, fs *FS) {
			if _, _, err := fs.Symlink(t.Context(), testCaller, fs.Root(), "x", "target", vfs.SetAttr{}); err != nil {
				t.Fatalf("setup: Symlink(x) = %v", err)
			}
		}, ev7V},
		{"a symbolic link, all-zero verifier", func(t *testing.T, fs *FS) {
			if _, _, err := fs.Symlink(t.Context(), testCaller, fs.Root(), "x", "target", vfs.SetAttr{}); err != nil {
				t.Fatalf("setup: Symlink(x) = %v", err)
			}
		}, ev7Zero},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			where := "ADR 0041 section 11 item 3, section 2 step 2, " + tc.name
			fs, local, _ := newTestFS(t)
			tc.setup(t, fs)
			ev7Unchanged(t, fs, local, fs.Root(), "a conflicting CreateExclusive", func() {
				ev7Exists(t, fs, fs.Root(), "x", tc.verf, where)
			})
		})
	}
}

// TestExclusiveCreateVerifierEncoding is ADR 0041 section 11 item 4
// (section 2; ADR 0038 sections 1 and 9): the verifier is "cv", sixteen
// lowercase hex digits in wire order; all zeros is stored and matches; Create,
// Mkdir, Symlink and the root store none.
func TestExclusiveCreateVerifierEncoding(t *testing.T) {
	where := "ADR 0041 section 11 item 4, section 2; ADR 0038 sections 1 and 9"
	ctx := t.Context()
	fs, local, _ := newTestFS(t)
	_, av := ev7Excl(t, fs, testCaller, fs.Root(), "v.txt", ev7V, where)
	hz, az := ev7Excl(t, fs, testCaller, fs.Root(), "zero.txt", ev7Zero, where)
	_, ac, err := fs.Create(ctx, testCaller, fs.Root(), "created.txt", vfs.SetAttr{}, true)
	if err != nil {
		t.Fatalf("Create(created.txt) = %v (%s)", err, where)
	}
	_, ad, err := fs.Mkdir(ctx, testCaller, fs.Root(), "dir", vfs.SetAttr{})
	if err != nil {
		t.Fatalf("Mkdir(dir) = %v (%s)", err, where)
	}
	_, al, err := fs.Symlink(ctx, testCaller, fs.Root(), "link", "v.txt", vfs.SetAttr{})
	if err != nil {
		t.Fatalf("Symlink(link) = %v (%s)", err, where)
	}
	ra, err := fs.GetAttr(ctx, fs.Root())
	if err != nil {
		t.Fatalf("GetAttr(root) = %v (%s)", err, where)
	}
	ev7Sync(t, fs, where)

	ev7HasCV(t, ctx, local, av.FileID, ev7VHex, where+", verifier 01 23 45 67 89 ab cd ef")
	ev7HasCV(t, ctx, local, az.FileID, "0000000000000000", where+", the all-zero verifier is a verifier, not none")
	ev7NoCV(t, ctx, local, ac.FileID, where+", a file made by Create stores none")
	ev7NoCV(t, ctx, local, ad.FileID, where+", a directory made by Mkdir stores none")
	ev7NoCV(t, ctx, local, al.FileID, where+", a symbolic link made by Symlink stores none")
	ev7NoCV(t, ctx, local, ra.FileID, where+", the root directory holds none")

	ev7Matches(t, fs, fs.Root(), "zero.txt", ev7Zero, hz, where+", an all-zero retransmission")
}

// TestSetAttrClearsTheExclusiveVerifier is ADR 0041 section 11 item 5
// (sections 1 and 3; #7's done-when 3): a SetAttr that returns nil having set
// at least one attribute clears the verifier, so a retransmission then gives
// ErrExist and the snapshot holds no "cv".
func TestSetAttrClearsTheExclusiveVerifier(t *testing.T) {
	u600 := uint32(0o600)
	u7 := uint32(7)
	g20 := uint32(20)
	s0 := uint64(0)
	s10 := uint64(10)
	when := time.Unix(1700000000, 0)
	cases := []struct {
		name   string
		caller vfs.Caller
		sa     vfs.SetAttr
	}{
		{"mode 0600 by the owner", testCaller, vfs.SetAttr{Mode: &u600}},
		{"uid 7 by root", ev7Root, vfs.SetAttr{UID: &u7}},
		{"gid 20 by the owner", testCaller, vfs.SetAttr{GID: &g20}},
		{"size 0", testCaller, vfs.SetAttr{Size: &s0}},
		{"size 10", testCaller, vfs.SetAttr{Size: &s10}},
		{"both times to the server's", testCaller, vfs.SetAttr{
			ATime: vfs.SetTime{How: vfs.SetToServerTime},
			MTime: vfs.SetTime{How: vfs.SetToServerTime},
		}},
		{"both times to a client's, by the owner", testCaller, vfs.SetAttr{
			ATime: vfs.SetTime{How: vfs.SetToClientTime, Time: when},
			MTime: vfs.SetTime{How: vfs.SetToClientTime, Time: when},
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			where := "ADR 0041 section 11 item 5, section 3, " + tc.name
			ctx := t.Context()
			fs, local, _ := newTestFS(t)
			h, a := ev7Excl(t, fs, testCaller, fs.Root(), "f", ev7V, where)
			if _, err := fs.SetAttr(ctx, tc.caller, h, tc.sa); err != nil {
				t.Fatalf("SetAttr(%s) = %v, want nil (%s)", tc.name, err, where)
			}
			ev7Exists(t, fs, fs.Root(), "f", ev7V, where+": a SetAttr that set an attribute cleared the verifier")
			ev7Sync(t, fs, where)
			ev7NoCV(t, ctx, local, a.FileID, where)
		})
	}
}

// TestWhatDoesNotClearTheExclusiveVerifier is ADR 0041 section 11 item 6
// (sections 1 and 3): a call that sets or writes nothing, or is refused, and
// the calls that only read, leave the verifier in place, so a retransmission
// still matches after each.
func TestWhatDoesNotClearTheExclusiveVerifier(t *testing.T) {
	base := "ADR 0041 section 11 item 6, section 3"
	ctx := t.Context()
	fs, local, _ := newTestFS(t)
	root := fs.Root()
	h, a := ev7Excl(t, fs, testCaller, root, "keep", ev7V, base)
	u600 := uint32(0o600)

	steps := []struct {
		name string
		op   func(where string)
	}{
		{"an empty SetAttr", func(where string) {
			if _, err := fs.SetAttr(ctx, testCaller, h, vfs.SetAttr{}); err != nil {
				t.Errorf("SetAttr({}) = %v, want nil (%s)", err, where)
			}
		}},
		{"a SetAttr with only a matching guard", func(where string) {
			cur, err := fs.GetAttr(ctx, h)
			if err != nil {
				t.Fatalf("GetAttr = %v (%s)", err, where)
			}
			g := cur.CTime
			if _, err := fs.SetAttr(ctx, testCaller, h, vfs.SetAttr{Guard: &g}); err != nil {
				t.Errorf("SetAttr({Guard: ctime}) = %v, want nil (%s)", err, where)
			}
		}},
		{"a mode SetAttr by a caller neither owner nor root", func(where string) {
			if _, err := fs.SetAttr(ctx, ev7Other, h, vfs.SetAttr{Mode: &u600}); err != vfs.ErrPerm {
				t.Errorf("SetAttr({Mode 0600}) by 502 = %v, want ErrPerm (%s)", err, where)
			}
		}},
		{"a mode SetAttr whose guard does not match", func(where string) {
			cur, err := fs.GetAttr(ctx, h)
			if err != nil {
				t.Fatalf("GetAttr = %v (%s)", err, where)
			}
			g := cur.CTime.Add(-time.Hour)
			if _, err := fs.SetAttr(ctx, testCaller, h, vfs.SetAttr{Mode: &u600, Guard: &g}); err != vfs.ErrNotSync {
				t.Errorf("SetAttr({Mode 0600, wrong Guard}) = %v, want ErrNotSync (%s)", err, where)
			}
		}},
		{"an empty Write", func(where string) {
			n, _, err := fs.Write(ctx, testCaller, h, 0, nil, vfs.Unstable)
			if err != nil || n != 0 {
				t.Errorf("Write of no bytes = %d, %v, want 0, nil (%s)", n, err, where)
			}
		}},
		{"a Write the mode refuses", func(where string) {
			if _, _, err := fs.Write(ctx, ev7Other, h, 0, []byte{'x'}, vfs.Unstable); err != vfs.ErrAcces {
				t.Errorf("Write of 1 byte by 502 to a 0644 file of 501 = %v, want ErrAcces (%s)", err, where)
			}
		}},
		{"Read", func(where string) {
			if _, _, err := fs.Read(ctx, testCaller, h, 0, 16); err != nil {
				t.Errorf("Read = %v, want nil (%s)", err, where)
			}
		}},
		{"Lookup", func(where string) {
			if _, _, err := fs.Lookup(ctx, testCaller, root, "keep"); err != nil {
				t.Errorf("Lookup = %v, want nil (%s)", err, where)
			}
		}},
		{"GetAttr", func(where string) {
			if _, err := fs.GetAttr(ctx, h); err != nil {
				t.Errorf("GetAttr = %v, want nil (%s)", err, where)
			}
		}},
		{"Access", func(where string) {
			if _, err := fs.Access(ctx, testCaller, h, vfs.AccessRead|vfs.AccessModify); err != nil {
				t.Errorf("Access = %v, want nil (%s)", err, where)
			}
		}},
		{"Sync", func(where string) { ev7Sync(t, fs, where) }},
		{"an UNCHECKED Create of the name", func(where string) {
			ch, _, err := fs.Create(ctx, testCaller, root, "keep", vfs.SetAttr{}, false)
			if err != nil {
				t.Errorf("Create(keep, {}, false) = %v, want nil (%s)", err, where)
			} else if !bytes.Equal(ch, h) {
				t.Errorf("Create(keep, {}, false) handle = %x, want the file's %x (%s)", ch, h, where)
			}
		}},
		{"a GUARDED Create of the name", func(where string) {
			if _, _, err := fs.Create(ctx, testCaller, root, "keep", vfs.SetAttr{}, true); err != vfs.ErrExist {
				t.Errorf("Create(keep, {}, true) = %v, want ErrExist (%s)", err, where)
			}
		}},
	}
	for _, s := range steps {
		where := base + ", after " + s.name
		s.op(where)
		ev7Matches(t, fs, root, "keep", ev7V, h, where)
	}
	ev7Sync(t, fs, base)
	ev7HasCV(t, ctx, local, a.FileID, ev7VHex, base+", after every step")
}

// TestWriteClearsTheExclusiveVerifier is ADR 0041 section 11 item 7
// (sections 1 and 3): a Write of one byte by the owner returns nil and clears
// the verifier.
func TestWriteClearsTheExclusiveVerifier(t *testing.T) {
	where := "ADR 0041 section 11 item 7, section 3"
	ctx := t.Context()
	fs, local, _ := newTestFS(t)
	h, a := ev7Excl(t, fs, testCaller, fs.Root(), "w", ev7V, where)
	mustWrite(t, fs, h, 0, []byte{'x'})
	ev7Exists(t, fs, fs.Root(), "w", ev7V, where+": a Write of one byte cleared the verifier")
	ev7Sync(t, fs, where)
	ev7NoCV(t, ctx, local, a.FileID, where)
}

// TestExclusiveCreateRenameAndRemove is ADR 0041 section 11 item 8 (sections
// 1 and 3): the verifier belongs to the file, so Rename takes it to the new
// name and leaves none behind, and Remove takes it away with the file.
func TestExclusiveCreateRenameAndRemove(t *testing.T) {
	t.Run("rename", func(t *testing.T) {
		where := "ADR 0041 section 11 item 8, Rename neither clears it nor leaves it behind"
		ctx := t.Context()
		fs, _, _ := newTestFS(t)
		root := fs.Root()
		h, _ := ev7Excl(t, fs, testCaller, root, "a", ev7V, where)
		if err := fs.Rename(ctx, testCaller, root, "a", root, "b"); err != nil {
			t.Fatalf("Rename(a, b) = %v (%s)", err, where)
		}
		ev7Matches(t, fs, root, "b", ev7V, h, where+", the new name")
		ha, _, err := fs.CreateExclusive(ctx, testCaller, root, "a", ev7V)
		if err != nil {
			t.Fatalf("CreateExclusive(a, V) after the Rename = %v, want nil: the old name is free (%s)", err, where)
		}
		if bytes.Equal(ha, h) {
			t.Errorf("CreateExclusive(a, V) after the Rename returned the moved file's handle %x, want a new "+
				"file's (%s)", ha, where)
		}
	})
	t.Run("remove", func(t *testing.T) {
		where := "ADR 0041 section 11 item 8, Remove takes the verifier with the file"
		ctx := t.Context()
		fs, _, _ := newTestFS(t)
		root := fs.Root()
		h, _ := ev7Excl(t, fs, testCaller, root, "r", ev7V, where)
		if err := fs.Remove(ctx, testCaller, root, "r"); err != nil {
			t.Fatalf("Remove(r) = %v (%s)", err, where)
		}
		h2, _, err := fs.CreateExclusive(ctx, testCaller, root, "r", ev7V)
		if err != nil {
			t.Fatalf("CreateExclusive(r, V) after the Remove = %v, want nil (%s)", err, where)
		}
		if bytes.Equal(h2, h) {
			t.Errorf("CreateExclusive(r, V) after the Remove returned the removed file's handle %x, want "+
				"another (%s)", h2, where)
		}
	})
}

// TestExclusiveCreateAcrossARestart is ADR 0041 section 11 item 9 (sections
// 1 and 4): the verifier is stored in the change that makes the file, so a
// fresh mount after a Sync matches it, and without the Sync the name is free
// and the retransmission makes the file again.
func TestExclusiveCreateAcrossARestart(t *testing.T) {
	t.Run("synced", func(t *testing.T) {
		where := "ADR 0041 section 11 item 9, after a Sync"
		ctx := t.Context()
		fs, local, _ := newTestFS(t)
		h, _ := ev7Excl(t, fs, testCaller, fs.Root(), "durable", ev7V, where)
		ev7Sync(t, fs, where)
		fs2, err := New(ctx, Config{Store: local, ChunkSize: 4096, Log: quietLog()})
		if err != nil {
			t.Fatalf("New, the remount = %v (%s)", err, where)
		}
		ev7Matches(t, fs2, fs2.Root(), "durable", ev7V, h, where+", the remount")
		ev7Exists(t, fs2, fs2.Root(), "durable", ev7W, where+", another verifier on the remount")
	})
	t.Run("not synced", func(t *testing.T) {
		where := "ADR 0041 section 11 item 9, with no Sync"
		ctx := t.Context()
		fs, local, _ := newTestFS(t)
		ev7Excl(t, fs, testCaller, fs.Root(), "volatile", ev7V, where)
		fs2, err := New(ctx, Config{Store: local, ChunkSize: 4096, Log: quietLog()})
		if err != nil {
			t.Fatalf("New, the remount = %v (%s)", err, where)
		}
		if _, _, err := fs2.Lookup(ctx, testCaller, fs2.Root(), "volatile"); err != vfs.ErrNoEnt {
			t.Fatalf("Lookup(volatile) on the remount = %v, want ErrNoEnt: nothing was committed (%s)", err, where)
		}
		h2, _ := ev7Excl(t, fs2, testCaller, fs2.Root(), "volatile", ev7V, where+", the retransmission makes it")
		lh, _, err := fs2.Lookup(ctx, testCaller, fs2.Root(), "volatile")
		if err != nil {
			t.Fatalf("Lookup(volatile) after the retransmission = %v, want nil (%s)", err, where)
		}
		if !bytes.Equal(lh, h2) {
			t.Errorf("Lookup(volatile) handle = %x, want the retransmission's %x (%s)", lh, h2, where)
		}
	})
}

// TestExclusiveCreateRefusalOrder is ADR 0041 section 11 item 10 (section 1;
// section 2 step 1): a CreateExclusive is refused as a GUARDED Create with an
// empty SetAttr would be, before the name is looked at, a file that holds the
// verifier included.
func TestExclusiveCreateRefusalOrder(t *testing.T) {
	t.Run("read-only mount", func(t *testing.T) {
		where := "ADR 0041 section 11 item 10, section 2 step 1, a read-only mount"
		ctx := t.Context()
		local, _ := cv38Seed(t, ctx, map[string]string{"2": "00000000000000ff"})
		ro, err := New(ctx, si38Config(local, quietLog(), true))
		if err != nil {
			t.Fatalf("setup: New, read-only = %v", err)
		}
		_, _, err = ro.CreateExclusive(ctx, testCaller, ro.Root(), "hello.txt", [8]byte{0, 0, 0, 0, 0, 0, 0, 0xff})
		if err != vfs.ErrROFS {
			t.Errorf("CreateExclusive(hello.txt, the verifier it holds) on a read-only mount = %v, want ErrROFS "+
				"(%s)", err, where)
		}
	})
	t.Run("names", func(t *testing.T) {
		where := "ADR 0041 section 11 item 10, section 2 step 1, an invalid name"
		ctx := t.Context()
		fs, _, _ := newTestFS(t)
		if _, _, err := fs.CreateExclusive(ctx, testCaller, fs.Root(), "", ev7V); err != vfs.ErrInval {
			t.Errorf("CreateExclusive(\"\") = %v, want ErrInval (%s)", err, where)
		}
		long := strings.Repeat("n", 256)
		if _, _, err := fs.CreateExclusive(ctx, testCaller, fs.Root(), long, ev7V); err != vfs.ErrNameTooLong {
			t.Errorf("CreateExclusive(a 256-byte name) = %v, want ErrNameTooLong (%s)", err, where)
		}
	})
	t.Run("not a directory", func(t *testing.T) {
		where := "ADR 0041 section 11 item 10, section 1, a dir that is not a directory fails as Create does"
		ctx := t.Context()
		fs, _, _ := newTestFS(t)
		fh := mustCreate(t, fs, fs.Root(), "plain")
		_, _, want := fs.Create(ctx, testCaller, fh, "x", vfs.SetAttr{}, true)
		if want == nil {
			t.Fatalf("setup: a GUARDED Create in a regular file succeeded (%s)", where)
		}
		if _, _, err := fs.CreateExclusive(ctx, testCaller, fh, "x", ev7V); err != want {
			t.Errorf("CreateExclusive in a regular file = %v, want %v, what Create(..., SetAttr{}, true) gives "+
				"(%s)", err, want, where)
		}
	})
	t.Run("no permission to add the name", func(t *testing.T) {
		where := "ADR 0041 section 11 item 10, section 2 step 1, a caller that may not add name to dir"
		ctx := t.Context()
		fs, local, _ := newTestFS(t)
		mode := uint32(0o755)
		d, da, err := fs.Mkdir(ctx, testCaller, fs.Root(), "d", vfs.SetAttr{Mode: &mode})
		if err != nil {
			t.Fatalf("setup: Mkdir(d, 0755) = %v", err)
		}
		if da.Mode != 0o755 || da.UID != testCaller.UID {
			t.Fatalf("setup: Mkdir(d, 0755) made mode %o owner %d, want 0755 owner %d", da.Mode, da.UID,
				testCaller.UID)
		}
		h, _ := ev7Excl(t, fs, testCaller, d, "f", ev7V, where)
		ev7Unchanged(t, fs, local, d, "a refused CreateExclusive by 502", func() {
			_, _, err := fs.CreateExclusive(ctx, ev7Other, d, "f", ev7V)
			if err != vfs.ErrAcces {
				t.Errorf("CreateExclusive(d/f, the verifier it holds) by 502 in 501's 0755 directory = %v, want "+
					"ErrAcces: the permission to add the name is asked before the name is looked at (%s)", err,
					where)
			}
		})
		ev7Matches(t, fs, d, "f", ev7V, h, where+", the owner's retransmission afterwards")
	})
}

// TestExclusiveCreateConcurrent is ADR 0041 section 11 item 11 (section 7):
// concurrent creates of one name with one verifier all succeed with one
// handle and one entry; with distinct verifiers exactly one succeeds.
func TestExclusiveCreateConcurrent(t *testing.T) {
	const n = 16
	t.Run("one verifier", func(t *testing.T) {
		where := "ADR 0041 section 11 item 11, section 7, one verifier"
		ctx := t.Context()
		fs, _, _ := newTestFS(t)
		root := fs.Root()
		var wg sync.WaitGroup
		start := make(chan struct{})
		handles := make([]vfs.Handle, n)
		errs := make([]error, n)
		for i := 0; i < n; i++ {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				<-start
				handles[i], _, errs[i] = fs.CreateExclusive(ctx, testCaller, root, "race-one", ev7V)
			}(i)
		}
		close(start)
		wg.Wait()
		for i := 0; i < n; i++ {
			if errs[i] != nil {
				t.Errorf("goroutine %d: CreateExclusive = %v, want nil (%s)", i, errs[i], where)
				continue
			}
			if errs[0] == nil && !bytes.Equal(handles[i], handles[0]) {
				t.Errorf("goroutine %d: handle %x, want goroutine 0's %x: one file (%s)", i, handles[i],
					handles[0], where)
			}
		}
		if got := ev7CountName(t, fs, root, "race-one"); got != 1 {
			t.Errorf("ReadDir lists race-one %d times, want once (%s)", got, where)
		}
	})
	t.Run("distinct verifiers", func(t *testing.T) {
		where := "ADR 0041 section 11 item 11, section 7, distinct verifiers"
		ctx := t.Context()
		fs, _, _ := newTestFS(t)
		root := fs.Root()
		var wg sync.WaitGroup
		start := make(chan struct{})
		errs := make([]error, n)
		for i := 0; i < n; i++ {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				v := ev7V
				v[7] = byte(i)
				<-start
				_, _, errs[i] = fs.CreateExclusive(ctx, testCaller, root, "race-many", v)
			}(i)
		}
		close(start)
		wg.Wait()
		ok, exist := 0, 0
		for i, err := range errs {
			switch err {
			case nil:
				ok++
			case vfs.ErrExist:
				exist++
			default:
				t.Errorf("goroutine %d: CreateExclusive = %v, want nil or ErrExist (%s)", i, err, where)
			}
		}
		if ok != 1 || exist != n-1 {
			t.Errorf("%d succeeded and %d got ErrExist, want 1 and %d (%s)", ok, exist, n-1, where)
		}
		if got := ev7CountName(t, fs, root, "race-many"); got != 1 {
			t.Errorf("ReadDir lists race-many %d times, want once (%s)", got, where)
		}
	})
}

// TestExclusiveCreateLoadedVerifier is ADR 0041 section 11 item 12 (sections
// 1 and 2; ADR 0038 section 12, V6): a verifier loaded from the bucket matches
// the same eight bytes and no others.
func TestExclusiveCreateLoadedVerifier(t *testing.T) {
	where := "ADR 0041 section 11 item 12, a verifier loaded from the bucket"
	ctx := t.Context()
	local, _ := cv38Seed(t, ctx, map[string]string{"2": "00000000000000ff"})
	fs, err := New(ctx, si38Config(local, quietLog(), false))
	if err != nil {
		t.Fatalf("setup: New, writable, of the format-2 fixture = %v", err)
	}
	lh, _, err := fs.Lookup(ctx, testCaller, fs.Root(), "hello.txt")
	if err != nil {
		t.Fatalf("setup: Lookup(hello.txt) = %v", err)
	}
	h, a, err := fs.CreateExclusive(ctx, testCaller, fs.Root(), "hello.txt", [8]byte{0, 0, 0, 0, 0, 0, 0, 0xff})
	if err != nil {
		t.Fatalf("CreateExclusive(hello.txt, 00..ff) = %v, want nil: inode 2 holds that verifier (%s)", err, where)
	}
	if a.FileID != 2 {
		t.Errorf("CreateExclusive(hello.txt, 00..ff) fileid = %d, want 2 (%s)", a.FileID, where)
	}
	if !bytes.Equal(h, lh) {
		t.Errorf("CreateExclusive(hello.txt, 00..ff) handle = %x, want Lookup's %x (%s)", h, lh, where)
	}
	ev7Exists(t, fs, fs.Root(), "hello.txt", [8]byte{0, 0, 0, 0, 0, 0, 0, 0xfe}, where+", 00..fe")
}

// TestRefusedSizeSetAttrKeepsTheExclusiveVerifier pins ADR 0041 section 3 for
// the path with a size: a SetAttr clears the verifier only if it returns nil
// having set at least one attribute, so a SetAttr that sets a size and is
// refused clears nothing (ADR 0041 section 3, "a call refused anywhere, at any
// stage"; vfs.FS.SetAttr in internal/vfs/vfs.go). After each refusal a
// retransmission of the CreateExclusive still matches, and after all of them
// the snapshot still holds the verifier.
//
// The refusals: a size by a caller that is neither the owner nor root and has
// no write permission under the file's mode 0o644 (the contract in vfs.go
// does not name the error, so only a non-nil one is asserted); a size above
// MaxFileSize (ErrFBig, vfs.go); and a size with a guard that does not match
// the file's ctime, by the owner (ErrNotSync, vfs.go).
func TestRefusedSizeSetAttrKeepsTheExclusiveVerifier(t *testing.T) {
	base := "ADR 0041 section 3, a refused SetAttr with a size"
	ctx := t.Context()
	fs, local, _ := newTestFS(t)
	root := fs.Root()
	h, a := ev7Excl(t, fs, testCaller, root, "sized", ev7V, base)
	if a.Mode != 0o644 || a.UID != testCaller.UID || a.GID != testCaller.GID {
		t.Fatalf("setup: CreateExclusive made mode %o owner %d:%d, want 0644 owner %d:%d (%s)", a.Mode, a.UID, a.GID,
			testCaller.UID, testCaller.GID, base)
	}
	maxSize := fs.MaxFileSize()
	if maxSize == ^uint64(0) {
		t.Fatalf("setup: MaxFileSize is the largest uint64, so no size is above it (%s)", base)
	}
	s10 := uint64(10)
	over := maxSize + 1

	steps := []struct {
		name string
		op   func(where string)
	}{
		{"a size 10 by a caller neither owner nor root", func(where string) {
			if _, err := fs.SetAttr(ctx, ev7Other, h, vfs.SetAttr{Size: &s10}); err == nil {
				t.Errorf("SetAttr({Size 10}) by 502:30 on 501:20's 0644 file = nil, want a refusal: it has no "+
					"write permission (%s)", where)
			}
		}},
		{"a size above MaxFileSize by the owner", func(where string) {
			if _, err := fs.SetAttr(ctx, testCaller, h, vfs.SetAttr{Size: &over}); err != vfs.ErrFBig {
				t.Errorf("SetAttr({Size MaxFileSize+1 = %d}) = %v, want ErrFBig (%s)", over, err, where)
			}
		}},
		{"a size 10 with a guard that does not match, by the owner", func(where string) {
			cur, err := fs.GetAttr(ctx, h)
			if err != nil {
				t.Fatalf("GetAttr = %v (%s)", err, where)
			}
			g := cur.CTime.Add(-time.Hour)
			if _, err := fs.SetAttr(ctx, testCaller, h, vfs.SetAttr{Size: &s10, Guard: &g}); err != vfs.ErrNotSync {
				t.Errorf("SetAttr({Size 10, wrong Guard}) = %v, want ErrNotSync (%s)", err, where)
			}
		}},
	}
	for _, s := range steps {
		where := base + ", after " + s.name
		s.op(where)
		ev7Matches(t, fs, root, "sized", ev7V, h, where)
	}
	after, err := fs.GetAttr(ctx, h)
	if err != nil {
		t.Fatalf("GetAttr after the refusals = %v (%s)", err, base)
	}
	if after.Size != 0 {
		t.Errorf("size after the refusals = %d, want 0: a refused SetAttr applies none of sa (%s)", after.Size, base)
	}
	ev7Sync(t, fs, base)
	ev7HasCV(t, ctx, local, a.FileID, ev7VHex, base+", after every refusal")
}

// TestExclusiveCreateOfADanglingEntryIsExist pins ADR 0041 section 2 step 2
// for an entry that names no inode (ADR 0024 section 3): CreateExclusive of
// such a name fails with vfs.ErrExist, whatever the verifier, and changes
// nothing. The bucket is ADR 0024 section 7's doctored one, built and mounted
// behind the unarmed uc43Store by dg24Setup (dangling_entry_test.go), and
// every FS call runs in uc43Go as that harness's safety rules require.
// "Changes nothing" is checked as D1 there checks it: FS.dirty stays false and
// FS.changes as it was after New, Lookup of the name still answers
// vfs.ErrNoEnt, and a Sync makes no store call.
func TestExclusiveCreateOfADanglingEntryIsExist(t *testing.T) {
	const where = "ADR 0041 section 2 step 2, an entry that names no inode (ADR 0024 section 3)"
	s := dg24Setup(t, where)
	e, fs, root := s.e, s.fs, s.root
	mark := len(e.h.records())
	f0 := sa24Read(e, fs, "reading FS.dirty and FS.changes after New", where)
	if f0.dirty {
		t.Fatalf("setup: FS.dirty is true on a fresh mount that has changed nothing, want false (%s)", where)
	}

	for _, v := range [][8]byte{ev7V, ev7Zero} {
		what := fmt.Sprintf("testCaller's CreateExclusive of %q with verifier %x", dg24Ghost, v)
		err := dg24Do(e, what, where, func(ctx context.Context) error {
			_, _, err := fs.CreateExclusive(ctx, testCaller, root, dg24Ghost, v)
			return err
		})
		if err != vfs.ErrExist {
			t.Errorf("%s = %v, want vfs.ErrExist: a name whose entry names no inode is not a regular file holding "+
				"the verifier (%s)", what, err, where)
		}
	}

	after := "after the CreateExclusive calls"
	f := sa24Read(e, fs, "reading FS.dirty and FS.changes "+after, where)
	if f.dirty {
		t.Errorf("%s, FS.dirty is true, want false: a CreateExclusive that returns ErrExist changes nothing (%s)",
			after, where)
	}
	if f.changes != f0.changes {
		t.Errorf("%s, FS.changes is %d, want %d, its value after New (%s)", after, f.changes, f0.changes, where)
	}
	if l := e.lookup(fs, root, dg24Ghost, where); !errors.Is(l.err, vfs.ErrNoEnt) {
		t.Errorf("Lookup of %q %s = %v, want vfs.ErrNoEnt: the entry still names no inode (%s)", dg24Ghost, after,
			l.err, where)
	}
	if err := e.sync(fs, "the Sync "+after, where); err != nil {
		t.Errorf("the Sync %s = %v, want nil (%s)", after, err, where)
	}
	if calls := e.h.records()[mark:]; len(calls) != 0 {
		t.Errorf("the harness recorded %v since New returned, want no call: nothing changed, so the Sync makes no "+
			"store call (%s)", calls, where)
	}
}
