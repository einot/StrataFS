package bucketfs

// Tests of Create, CreateExclusive, Mkdir and Symlink: ADR 0069 §5, §6 and §8, ADR 0066 §7 and §9, ADR 0077, and the
// comments of internal/vfs/vfs.go. create_open_test.go has more on a Create of a file that is there.

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"strata/internal/change"
	"strata/internal/dir"
	"strata/internal/inode"
	"strata/internal/vfs"
)

// testMakingTarget is the target of each symlink that testMakingKinds makes.
const testMakingTarget = "a/target"

// testMakingMalformed is no handle, since it has not 17 bytes (ADR 0065 §5).
var testMakingMalformed = vfs.Handle("malformed")

// testMakingVerf is the verifier of each file that the CreateExclusive of testMakingKinds makes.
var testMakingVerf = [8]byte{1, 2, 3, 4, 5, 6, 7, 8}

// testMakingAnswer is what a creation or a Lookup returned.
type testMakingAnswer struct {
	h    vfs.Handle
	attr vfs.Attr
	err  error
}

// testMakingBegin starts a call on its own goroutine.
func testMakingBegin(call func() (vfs.Handle, vfs.Attr, error)) <-chan testMakingAnswer {
	done := make(chan testMakingAnswer, 1)
	go func() {
		h, attr, err := call()
		done <- testMakingAnswer{h, attr, err}
	}()
	return done
}

// testMakingDo makes a call with a limit.
func testMakingDo(fs *testFS, what string, call func() (vfs.Handle, vfs.Attr, error)) testMakingAnswer {
	fs.t.Helper()
	return testGet(fs.t, what+" returns (ADR 0069 §6)", testMakingBegin(call))
}

// testMakingKind is one way to make an object.
type testMakingKind struct {
	name     string
	made     vfs.FileType
	mode     uint32 // if the call asks for none
	hasAttrs bool   // it takes a SetAttr
	hasSize  bool   // it gives a new file the size of the call, and refuses one that is too large
	isGiving bool   // it gives a regular file that is there
	call     func(fs *testFS, c vfs.Caller, d vfs.Handle, name string, sa vfs.SetAttr) (vfs.Handle, vfs.Attr, error)
}

// do makes the call with a limit.
func (k testMakingKind) do(fs *testFS, c vfs.Caller, d vfs.Handle, name string, sa vfs.SetAttr) testMakingAnswer {
	fs.t.Helper()
	return testMakingDo(fs, k.name, func() (vfs.Handle, vfs.Attr, error) { return k.call(fs, c, d, name, sa) })
}

var testMakingKinds = []testMakingKind{
	{"Create", vfs.TypeReg, 0o644, true, true, true,
		func(fs *testFS, c vfs.Caller, d vfs.Handle, name string, sa vfs.SetAttr) (vfs.Handle, vfs.Attr, error) {
			return fs.Create(context.Background(), c, d, name, sa, false)
		}},
	{"Create with excl", vfs.TypeReg, 0o644, true, true, false,
		func(fs *testFS, c vfs.Caller, d vfs.Handle, name string, sa vfs.SetAttr) (vfs.Handle, vfs.Attr, error) {
			return fs.Create(context.Background(), c, d, name, sa, true)
		}},
	{"CreateExclusive", vfs.TypeReg, 0o644, false, false, false,
		func(fs *testFS, c vfs.Caller, d vfs.Handle, name string, _ vfs.SetAttr) (vfs.Handle, vfs.Attr, error) {
			return fs.CreateExclusive(context.Background(), c, d, name, testMakingVerf)
		}},
	{"Mkdir", vfs.TypeDir, 0o755, true, false, false,
		func(fs *testFS, c vfs.Caller, d vfs.Handle, name string, sa vfs.SetAttr) (vfs.Handle, vfs.Attr, error) {
			return fs.Mkdir(context.Background(), c, d, name, sa)
		}},
	{"Symlink", vfs.TypeLnk, 0o777, true, false, false,
		func(fs *testFS, c vfs.Caller, d vfs.Handle, name string, sa vfs.SetAttr) (vfs.Handle, vfs.Attr, error) {
			return fs.Symlink(context.Background(), c, d, name, testMakingTarget, sa)
		}},
}

// testMakingExclusive is CreateExclusive with a limit.
func testMakingExclusive(fs *testFS, name string, verf [8]byte) testMakingAnswer {
	fs.t.Helper()
	return testMakingDo(fs, "CreateExclusive", func() (vfs.Handle, vfs.Attr, error) {
		return fs.CreateExclusive(context.Background(), testOwner, fs.Root(), name, verf)
	})
}

// testMakingLookup is Lookup by the owner, with a limit.
func testMakingLookup(fs *testFS, d vfs.Handle, name string) testMakingAnswer {
	fs.t.Helper()
	return testMakingDo(fs, "Lookup", func() (vfs.Handle, vfs.Attr, error) {
		return fs.Lookup(context.Background(), testOwner, d, name)
	})
}

// testMakingAttr is the attributes of an object that must be there.
func testMakingAttr(fs *testFS, h vfs.Handle) vfs.Attr {
	fs.t.Helper()
	attr, err := fs.getAttr(context.Background(), h)
	if err != nil {
		fs.t.Fatalf("GetAttr of %x = %v, want nil (ADR 0069 §8)", h, err)
	}
	return attr
}

// testMakingSame compares attributes. It leaves out Used, which is an estimate until a point has come (ADR 0069 §2).
func testMakingSame(a, b vfs.Attr) bool {
	if !a.ATime.Equal(b.ATime) || !a.MTime.Equal(b.MTime) || !a.CTime.Equal(b.CTime) {
		return false
	}
	a.ATime, a.MTime, a.CTime, a.Used = b.ATime, b.MTime, b.CTime, b.Used
	return a == b
}

// testMakingWantMoved wants an mtime and a ctime of this moment.
func testMakingWantMoved(t testing.TB, what string, attr vfs.Attr, want time.Time) {
	t.Helper()
	if !attr.MTime.Equal(want) || !attr.CTime.Equal(want) {
		t.Errorf("%s has the mtime %v and the ctime %v, want %v for both (vfs.FS, ADR 0069 §6)", what, attr.MTime, attr.CTime, want)
	}
}

// testMakingCount is the number of names in a directory.
func testMakingCount(fs *testFS, d inode.Number) uint32 {
	fs.t.Helper()
	var count uint32
	fs.step(func(s *change.Step) error {
		o, _, err := s.Object(d)
		count = o.Count
		return err
	})
	return count
}

// testMakingWantPermits compares what the mount has asked for since the last forget.
func testMakingWantPermits(t testing.TB, fs *testFS, what string, wantAsked []bool, wantReturned int) {
	t.Helper()
	asked, returned := fs.permits.seen()
	if !slices.Equal(asked, wantAsked) || returned != wantReturned {
		t.Errorf("%s asked for the permits %v and gave back %d, want %v and %d (ADR 0069 §4)", what, asked, returned, wantAsked, wantReturned)
	}
}

// testMakingPtr is a pointer to v.
func testMakingPtr[T any](v T) *T { return &v }

// ADR 0069 §6, *The order of refusals*, and vfs.FS: in each call, everything after what it is refused for is wrong too.
func TestMakingOrder(t *testing.T) {
	b := testMake(t, testChunk)
	fs := testOpen(t, b, nil)
	ro := testOpen(t, b, func(o *Options) { o.ReadOnly = true })
	tooLong := strings.Repeat("a", 256)
	// The largest file has 2^31 chunks of 2^12 bytes.
	wrong := vfs.SetAttr{Size: testMakingPtr(uint64(1)<<43 + 1), Guard: testMakingPtr(testStart)}

	for _, test := range []struct {
		what, target string
		want         error
	}{
		{"an empty target", "", vfs.ErrInval},
		{"a target of 4097 bytes", strings.Repeat("a", 4097), vfs.ErrNameTooLong},
		{"a target of 4097 bytes that is not UTF-8", strings.Repeat("\xff", 4097), vfs.ErrNameTooLong},
		{"a target that is not UTF-8", "a\xff", vfs.ErrInval},
	} {
		a := testMakingDo(ro, "Symlink", func() (vfs.Handle, vfs.Attr, error) {
			return ro.Symlink(context.Background(), testOwner, testMakingMalformed, tooLong, test.target, wrong)
		})
		testMutateWant(t, "Symlink with "+test.what+" in a read-only mount", a.err, test.want, "§6")
	}
	for _, k := range testMakingKinds {
		a := k.do(ro, testOwner, testMakingMalformed, tooLong, wrong)
		testMutateWant(t, k.name+" in a read-only mount", a.err, vfs.ErrROFS, "§6")
		a = k.do(fs, testOwner, testMakingMalformed, tooLong, wrong)
		testMutateWant(t, k.name+" of a name of 256 bytes", a.err, vfs.ErrNameTooLong, "§6")
		if k.hasSize {
			a = k.do(fs, testOwner, testMakingMalformed, "new", wrong)
			testMutateWant(t, k.name+" with a size above the largest", a.err, vfs.ErrFBig, "§6")
		}
		if k.hasAttrs {
			a = k.do(fs, testOwner, testMakingMalformed, "new", vfs.SetAttr{Guard: wrong.Guard})
			testMutateWant(t, k.name+" with a guard", a.err, vfs.ErrInval, "§6")
		}
		a = k.do(fs, testOwner, testMakingMalformed, "new", vfs.SetAttr{})
		testMutateWant(t, k.name+" with a malformed handle", a.err, vfs.ErrBadHandle, "§6")
	}
}

// vfs.FS and ADR 0052 §1: the longest target has 4096 bytes. TestMakingOrder has one more, which is refused.
func TestMakingLongestTarget(t *testing.T) {
	fs := testOpen(t, testMake(t, testChunk), nil)
	want := strings.Repeat("0123456789abcdef", 256)
	if len(want) != vfs.MaxSymlinkTarget {
		t.Fatalf("the target has %d bytes, and the test needs %d", len(want), vfs.MaxSymlinkTarget)
	}
	a := testMakingDo(fs, "Symlink", func() (vfs.Handle, vfs.Attr, error) {
		return fs.Symlink(context.Background(), testOwner, fs.Root(), "new", want, vfs.SetAttr{})
	})
	if a.err != nil {
		t.Fatalf("Symlink with a target of %d bytes = %v, want nil (ADR 0052 §1)", len(want), a.err)
	}
	if a.attr.Size != uint64(len(want)) {
		t.Errorf("the symlink has the size %d, want %d (ADR 0069 §8)", a.attr.Size, len(want))
	}
	var target string
	read := testMakingDo(fs, "ReadLink", func() (vfs.Handle, vfs.Attr, error) {
		var err error
		target, err = fs.ReadLink(context.Background(), a.h)
		return nil, vfs.Attr{}, err
	})
	if read.err != nil || target != want {
		t.Errorf("ReadLink = %d bytes, %v, want the %d bytes of the target and nil (vfs.FS)", len(target), read.err, len(want))
	}
}

// ADR 0069 §6, the order of refusals, 3, ADR 0066 §7 and ADR 0047: the names that a creation refuses.
func TestMakingNames(t *testing.T) {
	fs := testOpen(t, testMake(t, testChunk), nil)
	for _, k := range testMakingKinds {
		for _, name := range []string{"", ".", "..", "a/b", "a\x00b", "a\xff"} {
			a := k.do(fs, testOwner, fs.Root(), name, vfs.SetAttr{})
			testMutateWant(t, fmt.Sprintf("%s of %q", k.name, name), a.err, vfs.ErrInval, "§6")
		}
		for _, name := range []string{strings.Repeat("a", 256), strings.Repeat("\xff", 256)} {
			a := k.do(fs, testOwner, fs.Root(), name, vfs.SetAttr{})
			testMutateWant(t, fmt.Sprintf("%s of a name of 256 bytes that begins with %q", k.name, name[:1]), a.err, vfs.ErrNameTooLong, "§6")
		}
	}
	// The root directory is the only object of a new filesystem.
	if got := fs.points.Sets().Totals().Inodes; got != 1 {
		t.Errorf("after the refused creations the filesystem has %d objects, want 1 (ADR 0069 §6)", got)
	}
	if got := testMakingCount(fs, inode.Root); got != 0 {
		t.Errorf("after the refused creations the root directory has %d names, want 0 (ADR 0069 §6)", got)
	}
	for i, k := range testMakingKinds {
		name := strings.Repeat(string(rune('a'+i)), 255)
		a := k.do(fs, testOwner, fs.Root(), name, vfs.SetAttr{})
		testMutateWant(t, k.name+" of a name of 255 bytes", a.err, nil, "§8")
		if e, ok := testMutateName(fs, inode.Root, name); !ok || e.Number != a.attr.FileID {
			t.Errorf("%s of a name of 255 bytes made the entry %+v, %v, want one of the number %d (ADR 0069 §8)", k.name, e, ok, a.attr.FileID)
		}
	}
}

// ADR 0069 §8, *A new object*, ADR 0077 §1, and vfs.FS: the attributes of what a creation makes, and what it does to the
// directory. Each call asks for the size 10, which only Create applies.
func TestMakingNew(t *testing.T) {
	now := testStart.Add(time.Minute)
	other := vfs.SetTime{How: vfs.SetToClientTime, Time: testStart.Add(-time.Hour)}
	sound := vfs.SetAttr{Size: testMakingPtr(uint64(10)), ATime: other, MTime: other}
	for _, k := range testMakingKinds {
		type try struct {
			what string
			sa   vfs.SetAttr
			mode uint32
		}
		tries := []try{{"no mode", sound, k.mode}}
		// What a symlink does with a mode is open (vfs.FS).
		if k.hasAttrs && k.made != vfs.TypeLnk {
			sa := sound
			sa.Mode = testMakingPtr(uint32(0o100600))
			tries = append(tries, try{"the mode 0o100600", sa, 0o600})
		}
		for _, try := range tries {
			t.Run(k.name+" with "+try.what, func(t *testing.T) {
				fs := testOpen(t, testMake(t, testChunk), nil)
				before := testMakingAttr(fs, fs.Root())
				fs.clock.set(time.Minute)
				a := k.do(fs, testOwner, fs.Root(), "new", try.sa)
				if a.err != nil {
					t.Fatalf("%s = %v, want nil (ADR 0069 §8)", k.name, a.err)
				}

				links, size := uint32(1), uint64(0)
				wantDirLinks := before.NLink
				switch k.made {
				case vfs.TypeDir:
					links = 2
					wantDirLinks++
				case vfs.TypeLnk:
					size = uint64(len(testMakingTarget))
				case vfs.TypeReg:
					if k.hasSize {
						size = 10
					}
				}
				if a.attr.Type != k.made || a.attr.Mode != try.mode || a.attr.NLink != links || a.attr.Size != size {
					t.Errorf("%s made the type %d, the mode %#o, %d links and the size %d, want %d, %#o, %d and %d (ADR 0069 §8)",
						k.name, a.attr.Type, a.attr.Mode, a.attr.NLink, a.attr.Size, k.made, try.mode, links, size)
				}
				if a.attr.UID != testOwner.UID || a.attr.GID != testOwner.GID {
					t.Errorf("%s made an object of %d:%d, want %d:%d (vfs.FS)", k.name, a.attr.UID, a.attr.GID, testOwner.UID, testOwner.GID)
				}
				testMakingWantMoved(t, "the new object", a.attr, now)
				if !a.attr.ATime.Equal(now) {
					t.Errorf("the new object has the atime %v, want %v (vfs.FS)", a.attr.ATime, now)
				}

				if found := testMakingLookup(fs, fs.Root(), "new"); found.err != nil || !bytes.Equal(found.h, a.h) || !testMakingSame(found.attr, a.attr) {
					t.Errorf("Lookup = %x, %+v, %v, want what %s gave: %x, %+v (vfs.FS)", found.h, found.attr, found.err, k.name, a.h, a.attr)
				}
				if attr := testMakingAttr(fs, a.h); !testMakingSame(attr, a.attr) {
					t.Errorf("GetAttr = %+v, want what %s gave: %+v (vfs.FS)", attr, k.name, a.attr)
				}
				if k.made == vfs.TypeLnk {
					var target string
					read := testMakingDo(fs, "ReadLink", func() (vfs.Handle, vfs.Attr, error) {
						var err error
						target, err = fs.ReadLink(context.Background(), a.h)
						return nil, vfs.Attr{}, err
					})
					if read.err != nil || target != testMakingTarget {
						t.Errorf("ReadLink = %q, %v, want %q and nil (vfs.FS)", target, read.err, testMakingTarget)
					}
				}

				after := testMakingAttr(fs, fs.Root())
				testMakingWantMoved(t, "the directory", after, now)
				if after.NLink != wantDirLinks || !after.ATime.Equal(before.ATime) {
					t.Errorf("the directory has %d links and the atime %v, want %d and %v (ADR 0069 §8)", after.NLink, after.ATime, wantDirLinks, before.ATime)
				}

				second := k.do(fs, testOwner, fs.Root(), "second", try.sa)
				testMutateWant(t, "the second "+k.name, second.err, nil, "§8")
				r1, r2 := fs.record(inode.Number(a.attr.FileID)), fs.record(inode.Number(second.attr.FileID))
				if r1.Generation == r2.Generation {
					t.Errorf("two new objects have the generation %d, want two generations (ADR 0065 §5)", r1.Generation)
				}
				if r1.BTime != now.UnixNano() {
					t.Errorf("the birth time of the new object = %d, want its ctime %d (ADR 0069 §8)", r1.BTime, now.UnixNano())
				}
			})
		}
	}
}

// ADR 0069 §6, the duties of a caller of internal/point, and §3, *Lookup of ..*: a new directory names the directory that
// it is made in as its parent, which here is not the root directory.
func TestMakingParent(t *testing.T) {
	fs := testOpen(t, testMake(t, testChunk), nil)
	d := fs.add(inode.Root, "d", testRecord(vfs.TypeDir, inode.Root))
	h := fs.handle(d)
	root := testMakingAttr(fs, fs.Root())
	a := testMakingDo(fs, "Mkdir", func() (vfs.Handle, vfs.Attr, error) {
		return fs.Mkdir(context.Background(), testOwner, h, "new", vfs.SetAttr{})
	})
	if a.err != nil {
		t.Fatalf("Mkdir = %v, want nil (ADR 0069 §8)", a.err)
	}
	if got := fs.record(inode.Number(a.attr.FileID)).Parent; got != d {
		t.Errorf("the new directory has the parent %d, want %d (ADR 0069 §6)", got, d)
	}
	if up := testMakingLookup(fs, a.h, ".."); up.err != nil || !bytes.Equal(up.h, h) {
		t.Errorf("Lookup of .. in the new directory = %x, %v, want the directory that it is in: %x (ADR 0069 §3)", up.h, up.err, h)
	}
	// 2, and one for the new directory.
	if got := testMakingAttr(fs, h).NLink; got != 3 {
		t.Errorf("the directory has %d links, want 3 (ADR 0069 §8)", got)
	}
	if got := testMakingAttr(fs, fs.Root()).NLink; got != root.NLink {
		t.Errorf("the root directory has %d links, want %d as before (ADR 0069 §8)", got, root.NLink)
	}
}

// ADR 0069 §8, step 4, and ADR 0028: an owner or a group that the caller may not give is left out, and nothing fails.
func TestMakingOwner(t *testing.T) {
	caller := vfs.Caller{UID: 700, GID: 700, GIDs: []uint32{800}}
	root := vfs.Caller{}
	fs := testOpen(t, testMake(t, testChunk), nil)
	open := testRecord(vfs.TypeDir, inode.Root)
	open.Mode = 0o777
	d := fs.handle(fs.add(inode.Root, "open", open))
	for i, test := range []struct {
		what             string
		c                vfs.Caller
		uid, gid         uint32
		wantUID, wantGID uint32
	}{
		{"somebody who asks for another owner and group", caller, 900, 901, 700, 700},
		{"a member who asks for the group", caller, 700, 800, 700, 800},
		{"a member who asks for another owner and the group", caller, 900, 800, 700, 800},
		{"root who asks for another owner and group", root, 900, 901, 900, 901},
	} {
		for _, k := range testMakingKinds {
			wantUID, wantGID := test.wantUID, test.wantGID
			if !k.hasAttrs {
				wantUID, wantGID = test.c.UID, test.c.GID
			}
			sa := vfs.SetAttr{UID: testMakingPtr(test.uid), GID: testMakingPtr(test.gid)}
			a := k.do(fs, test.c, d, fmt.Sprintf("%s %d", k.name, i), sa)
			testMutateWant(t, k.name+" by "+test.what, a.err, nil, "§8")
			if a.attr.UID != wantUID || a.attr.GID != wantGID {
				t.Errorf("%s by %s made an object of %d:%d, want %d:%d (ADR 0069 §8)", k.name, test.what, a.attr.UID, a.attr.GID, wantUID, wantGID)
			}
		}
	}
}

// ADR 0069 §8, the table, and ADR 0077 §5: the name is there, and its object is a file, a symlink or a directory. Only a
// file is given, and by Create without excl alone. No call has a size, so none changes anything.
func TestMakingExists(t *testing.T) {
	b := testMake(t, testChunk)
	testStocked(t, b, func(s *testStock) {
		testMutateRoot(s, dir.Entry{Number: 300, Type: vfs.TypeReg, Name: "file"}, dir.Entry{Number: 301, Type: vfs.TypeDir, Name: "dir"},
			dir.Entry{Number: 302, Type: vfs.TypeLnk, Name: "link"})
		s.put(300, testRecord(vfs.TypeReg, 0))
		s.put(301, testRecord(vfs.TypeDir, inode.Root))
		link := testRecord(vfs.TypeLnk, 0)
		link.Tree = s.file([]byte("target"))
		s.put(302, link)
	})
	fs := testOpen(t, b, nil)
	fs.clock.set(time.Minute)
	parent := testMakingAttr(fs, fs.Root())
	for _, test := range []struct {
		name    string
		n       inode.Number
		isGiven bool // by Create without excl
	}{
		{"file", 300, true},
		{"dir", 301, false},
		{"link", 302, false},
	} {
		h := fs.handle(test.n)
		before := testMakingAttr(fs, h)
		for _, k := range testMakingKinds {
			a := k.do(fs, testOwner, fs.Root(), test.name, vfs.SetAttr{Mode: testMakingPtr(uint32(0))})
			if k.isGiving && test.isGiven {
				if a.err != nil || !bytes.Equal(a.h, h) || !testMakingSame(a.attr, before) {
					t.Errorf("%s of %q = %x, %+v, %v, want the object that is there: %x, %+v (ADR 0069 §8)", k.name, test.name, a.h, a.attr, a.err, h, before)
				}
			} else {
				testMutateWant(t, fmt.Sprintf("%s of %q", k.name, test.name), a.err, vfs.ErrExist, "§8")
			}
			if after := testMakingAttr(fs, h); !testMakingSame(after, before) {
				t.Errorf("after %s of %q the object is %+v, want %+v as before (ADR 0069 §8)", k.name, test.name, after, before)
			}
			if after := testMakingAttr(fs, fs.Root()); !testMakingSame(after, parent) {
				t.Errorf("after %s of %q the directory is %+v, want %+v as before (ADR 0069 §8)", k.name, test.name, after, parent)
			}
		}
	}
}

// ADR 0069 §8, the table, the last row, and §5: the object is lost, or does not match the entry. Only a call that needs
// the object looks at it, and the line then has the number that the entry names.
func TestMakingExistsUnsound(t *testing.T) {
	test := func(t *testing.T, fs *testFS, key, message string, attrs map[string]string) {
		before := fs.bucket.gets(testKey(key))
		for _, k := range testMakingKinds {
			if k.isGiving || !k.hasAttrs {
				continue
			}
			a := k.do(fs, testOwner, fs.Root(), "x", vfs.SetAttr{})
			testMutateWant(t, k.name, a.err, vfs.ErrExist, "§8")
		}
		if got := fs.bucket.gets(testKey(key)); got != before {
			t.Errorf("the calls that need only the name asked %d times for the record, want 0 (ADR 0069 §6)", got-before)
		}
		testMutateWantNoLine(t, fs, testMutateLostLine, "§5")
		testMutateWantNoLine(t, fs, testMutateMatchLine, "§5")
		for _, k := range testMakingKinds {
			if !k.isGiving && k.hasAttrs {
				continue
			}
			a := k.do(fs, testOwner, fs.Root(), "x", vfs.SetAttr{})
			testMutateWant(t, k.name, a.err, vfs.ErrIO, "§8")
			testMutateWantLine(t, fs, message, slog.LevelError, attrs, "§5")
		}
	}
	t.Run("lost", func(t *testing.T) {
		b := testMake(t, testChunk)
		testStocked(t, b, func(s *testStock) {
			testMutateRoot(s, dir.Entry{Number: 5000, Type: vfs.TypeReg, Name: "x"})
			s.put(5000, testRecord(vfs.TypeReg, 0))
		})
		fs := testOpen(t, b, nil)
		key := fs.inodeKey(5000)
		b.lose(key)
		test(t, fs, key, testMutateLostLine, map[string]string{"inode": "5000", "reason": "missing", "kind": "inode-file", "block": key})
		testMutateWantNoLine(t, fs, testMutateMatchLine, "§5")
	})
	t.Run("another type", func(t *testing.T) {
		b := testMake(t, testChunk)
		testStocked(t, b, func(s *testStock) {
			testMutateRoot(s, dir.Entry{Number: 5000, Type: vfs.TypeReg, Name: "x"})
			s.put(5000, testRecord(vfs.TypeDir, inode.Root))
		})
		fs := testOpen(t, b, nil)
		test(t, fs, fs.inodeKey(5000), testMutateMatchLine, map[string]string{"directory": "1", "inode": "5000", "reason": "type"})
		testMutateWantNoLine(t, fs, testMutateLostLine, "§5")
	})
}

// ADR 0069 §8 and vfs.FS: CreateExclusive stores its verifier with the file, and gives the file to a call with the same
// one. Every eight bytes are a verifier. Create stores none.
func TestMakingVerifier(t *testing.T) {
	b := testMake(t, testChunk)
	fs := testOpen(t, b, nil)
	verifiers := []struct {
		name string
		verf [8]byte
	}{
		{"numbers", testMakingVerf},
		{"zeros", [8]byte{}},
	}
	made := make(map[string]testMakingAnswer)
	for _, v := range verifiers {
		a := testMakingExclusive(fs, v.name, v.verf)
		if a.err != nil {
			t.Fatalf("CreateExclusive of %q = %v, want nil (ADR 0069 §8)", v.name, a.err)
		}
		made[v.name] = a
	}
	for _, k := range testMakingKinds[:2] {
		a := k.do(fs, testOwner, fs.Root(), k.name, vfs.SetAttr{})
		testMutateWant(t, k.name, a.err, nil, "§8")
		if r := fs.record(inode.Number(a.attr.FileID)); r.Exclusive {
			t.Errorf("a file of %s has the verifier %v, want none (ADR 0069 §8)", k.name, r.Verifier)
		}
		testMutateWant(t, "CreateExclusive with zeros of a file of "+k.name, testMakingExclusive(fs, k.name, [8]byte{}).err, vfs.ErrExist, "§8")
	}

	check := func(fs *testFS, when string) {
		for _, v := range verifiers {
			want := made[v.name]
			if r := fs.record(inode.Number(want.attr.FileID)); !r.Exclusive || r.Verifier != v.verf {
				t.Errorf("%s the record of %q has the verifier %v, %v, want %v (ADR 0069 §8)", when, v.name, r.Exclusive, r.Verifier, v.verf)
			}
			if a := testMakingExclusive(fs, v.name, v.verf); a.err != nil || !bytes.Equal(a.h, want.h) || !testMakingSame(a.attr, want.attr) {
				t.Errorf("%s CreateExclusive of %q with its verifier = %x, %+v, %v, want the file: %x, %+v (ADR 0069 §8)",
					when, v.name, a.h, a.attr, a.err, want.h, want.attr)
			}
			a := testMakingExclusive(fs, v.name, [8]byte{8, 8})
			testMutateWant(t, when+" CreateExclusive of "+v.name+" with another verifier", a.err, vfs.ErrExist, "§8")
		}
	}
	check(fs, "in the first mount")
	ctx, cancel := context.WithTimeout(context.Background(), testLimit)
	defer cancel()
	if err := fs.Close(ctx); err != nil {
		t.Fatalf("Close = %v, want nil (ADR 0069 §1)", err)
	}
	check(testOpen(t, b, nil), "in a new mount")
}

// ADR 0069 §6, *The look before Enter*, and §8, the last row of the table: a name that comes after the look gives
// ErrExist in the step, which does not read the record of its object either.
func TestMakingExistsSinceTheLook(t *testing.T) {
	for _, k := range testMakingKinds {
		if k.isGiving || !k.hasAttrs {
			continue
		}
		t.Run(k.name, func(t *testing.T) {
			b := testMake(t, testChunk)
			testStocked(t, b, func(s *testStock) {
				testMutateRoot(s, dir.Entry{Number: 5000, Type: vfs.TypeReg, Name: "stored"})
				s.put(5000, testRecord(vfs.TypeReg, 0))
			})
			fs := testOpen(t, b, nil)
			link := func(name string) {
				fs.step(func(s *change.Step) error { return s.Link(inode.Root, name, 5000, vfs.TypeReg) })
			}
			key, lost := fs.inodeKey(inode.Root), fs.inodeKey(5000)
			link("y") // so the set holds the blocks of the root directory
			t.Cleanup(b.lose(lost))
			release := b.hang(testKey(key))
			beforeKey, beforeLost := b.gets(testKey(key)), b.gets(testKey(lost))
			done := testMakingBegin(func() (vfs.Handle, vfs.Attr, error) { return k.call(fs, testOwner, fs.Root(), "x", vfs.SetAttr{}) })
			testUntil(t, "the look asks for the record of the directory", func() bool { return b.gets(testKey(key)) > beforeKey })
			link("x")
			release()
			a := testGet(t, k.name+" returns (ADR 0069 §6)", done)
			testMutateWant(t, k.name+" of a name that came after its look", a.err, vfs.ErrExist, "§8")
			if got := b.gets(testKey(lost)); got != beforeLost {
				t.Errorf("%s asked %d times for the record of the name, want 0 (ADR 0069 §8)", k.name, got-beforeLost)
			}
			testMutateWantNoLine(t, fs, testMutateLostLine, "§5")
			testMutateWantNoLine(t, fs, testMutateMatchLine, "§5")
		})
	}
}

// ADR 0066 §7 and ADR 0069 §8, step 1: .snapshot is refused in the root directory, before the permission.
func TestMakingSnapshot(t *testing.T) {
	for _, k := range testMakingKinds {
		t.Run(k.name, func(t *testing.T) {
			fs := testOpen(t, testMake(t, testChunk), nil)
			d := fs.add(inode.Root, "sub", testRecord(vfs.TypeDir, inode.Root))
			a := k.do(fs, testOwner, fs.Root(), ".snapshot", vfs.SetAttr{})
			testMutateWant(t, k.name+" in the root directory by its owner", a.err, vfs.ErrInval, "§8")
			a = k.do(fs, testOther, fs.Root(), ".snapshot", vfs.SetAttr{})
			testMutateWant(t, k.name+" in the root directory by somebody else", a.err, vfs.ErrInval, "§8")
			if e, ok := testMutateName(fs, inode.Root, ".snapshot"); ok {
				t.Errorf("the root directory has the entry %+v, want none (ADR 0066 §7)", e)
			}
			a = k.do(fs, testOwner, fs.handle(d), ".snapshot", vfs.SetAttr{})
			testMutateWant(t, k.name+" in another directory", a.err, nil, "§8")
			if e, ok := testMutateName(fs, d, ".snapshot"); !ok || e.Number != a.attr.FileID {
				t.Errorf("the other directory has the entry %+v, %v, want one of the number %d (ADR 0066 §7)", e, ok, a.attr.FileID)
			}
		})
	}
}

// ADR 0069 §8, steps 1 and 2, and ADR 0077 §3 and §4: somebody else may search the root directory, and may not write in
// it. Create without excl asks for write permission only if the name is not there, so it gives the file, which everybody
// may read. In each other call the permission to add a name comes before the look-up of the name. A handle of a file is
// no directory.
func TestMakingPermission(t *testing.T) {
	fs := testOpen(t, testMake(t, testChunk), nil)
	file := fs.handle(fs.add(inode.Root, "there", testRecord(vfs.TypeReg, 0)))
	before := testMakingAttr(fs, file)
	for _, k := range testMakingKinds {
		for _, name := range []string{"there", "nothing"} {
			a := k.do(fs, testOther, fs.Root(), name, vfs.SetAttr{})
			if k.isGiving && name == "there" {
				if a.err != nil || !bytes.Equal(a.h, file) || !testMakingSame(a.attr, before) {
					t.Errorf("%s of %q by somebody else = %x, %+v, %v, want the file that is there: %x, %+v (ADR 0077 §4)",
						k.name, name, a.h, a.attr, a.err, file, before)
				}
				continue
			}
			testMutateWant(t, fmt.Sprintf("%s of %q by somebody else", k.name, name), a.err, vfs.ErrAcces, "§8")
		}
		a := k.do(fs, testOwner, file, "new", vfs.SetAttr{})
		testMutateWant(t, k.name+" in a file", a.err, vfs.ErrNotDir, "§8")
	}
	if got := testMakingCount(fs, inode.Root); got != 1 {
		t.Errorf("the root directory has %d names, want 1 (ADR 0069 §8)", got)
	}
	testMutateWantNoLine(t, fs, testMutateBrokenCallLine, "§5")
}

// ADR 0069 §4 and §6: the look takes a permit and gives it back before Enter, which takes one of its own. Create without
// excl has no look.
func TestMakingLook(t *testing.T) {
	b := testMake(t, testChunk)
	testStocked(t, b, func(s *testStock) {
		testMutateRoot(s, dir.Entry{Number: 300, Type: vfs.TypeReg, Name: "there"})
		s.put(300, testRecord(vfs.TypeReg, 0))
	})
	for _, test := range []struct {
		kind     string
		name     string
		want     error
		asked    []bool
		returned int
	}{
		{"Mkdir", "new", nil, []bool{false, false}, 1},
		{"Mkdir", "there", vfs.ErrExist, []bool{false}, 1},
		{"Create", "new file", nil, []bool{false}, 0},
	} {
		t.Run(test.kind+" of "+test.name, func(t *testing.T) {
			// A mount of its own, so that no set holds a block that the look would else ask for.
			fs := testOpen(t, b, nil)
			k := testMakingKinds[slices.IndexFunc(testMakingKinds, func(k testMakingKind) bool { return k.name == test.kind })]
			fs.permits.forget()
			a := k.do(fs, testOwner, fs.Root(), test.name, vfs.SetAttr{})
			testMutateWant(t, k.name, a.err, test.want, "§8")
			testMakingWantPermits(t, fs, k.name, test.asked, test.returned)
		})
	}
}

// ADR 0069 §6, step 4, and *A success that changes nothing waits too*.
func TestMakingDurable(t *testing.T) {
	for _, k := range testMakingKinds {
		t.Run(k.name, func(t *testing.T) {
			b := testMake(t, testChunk)
			fs := testOpen(t, b, nil)
			a := k.do(fs, testOwner, fs.Root(), "new", vfs.SetAttr{})
			testMutateWant(t, k.name, a.err, nil, "§8")
			ro := testOpen(t, b, func(o *Options) { o.ReadOnly = true })
			if e, ok := testMutateStoredName(ro, inode.Root, "new"); !ok || e.Number != a.attr.FileID {
				t.Fatalf("after %s a second mount has the entry %+v, %v, want one of the number %d (ADR 0069 §6)", k.name, e, ok, a.attr.FileID)
			}
			if attr := testMakingAttr(ro, a.h); !testMakingSame(attr, a.attr) {
				t.Errorf("a second mount has the object %+v, want %+v (ADR 0069 §6)", attr, a.attr)
			}
		})
	}
	t.Run("async", func(t *testing.T) {
		b := testMake(t, testChunk)
		fs := testOpen(t, b, func(o *Options) { o.AsyncNamespace = true })
		before := b.puts(testAny)
		for _, k := range testMakingKinds {
			a := k.do(fs, testOwner, fs.Root(), "new "+k.name, vfs.SetAttr{})
			testMutateWant(t, k.name+" with AsyncNamespace", a.err, nil, "§8")
		}
		time.Sleep(testPause)
		if got := b.puts(testAny); got != before {
			t.Errorf("the creations with AsyncNamespace made %d writes, want 0 (ADR 0069 §6)", got-before)
		}
	})
	t.Run("a file that is there", func(t *testing.T) {
		b := testMake(t, testChunk)
		fs := testOpen(t, b, nil)
		n := fs.add(inode.Root, "file", testRecord(vfs.TypeReg, 0))
		a := testMakingKinds[0].do(fs, testOwner, fs.Root(), "file", vfs.SetAttr{})
		testMutateWant(t, "Create of a file that is there", a.err, nil, "§8")
		ro := testOpen(t, b, func(o *Options) { o.ReadOnly = true })
		if e, ok := testMutateStoredName(ro, inode.Root, "file"); !ok || inode.Number(e.Number) != n {
			t.Errorf("after Create a second mount has the entry %+v, %v, want one of the number %d (ADR 0069 §6)", e, ok, n)
		}
	})
}

// ADR 0069 §6: of many calls for one name one makes it, and calls for many names lose no link of the directory.
func TestMakingParallel(t *testing.T) {
	const calls = 16
	mkdirs := func(fs *testFS, name func(i int) string) (made, exist int) {
		done := make(chan error, calls)
		for i := range calls {
			go func() {
				_, _, err := fs.Mkdir(context.Background(), testOwner, fs.Root(), name(i), vfs.SetAttr{})
				done <- err
			}()
		}
		for range calls {
			switch err := testGet(fs.t, "each Mkdir returns (ADR 0069 §6)", done); err {
			case nil:
				made++
			case vfs.ErrExist:
				exist++
			default:
				fs.t.Errorf("Mkdir beside others = %v, want nil or ErrExist (ADR 0069 §8)", err)
			}
		}
		return made, exist
	}
	wantLinks := func(fs *testFS, want uint32) {
		if got := testMakingAttr(fs, fs.Root()).NLink; got != want {
			fs.t.Errorf("the directory has %d links, want %d (ADR 0069 §8)", got, want)
		}
	}
	t.Run("one name", func(t *testing.T) {
		fs := testOpen(t, testMake(t, testChunk), nil)
		wantLinks(fs, 2)
		if made, exist := mkdirs(fs, func(int) string { return "new" }); made != 1 || exist != calls-1 {
			t.Errorf("%d calls of Mkdir gave nil and %d ErrExist, want 1 and %d (ADR 0069 §8)", made, exist, calls-1)
		}
		wantLinks(fs, 3)
	})
	t.Run("own names", func(t *testing.T) {
		fs := testOpen(t, testMake(t, testChunk), nil)
		wantLinks(fs, 2)
		name := func(i int) string { return fmt.Sprintf("new %d", i) }
		if made, exist := mkdirs(fs, name); made != calls || exist != 0 {
			t.Errorf("%d calls of Mkdir gave nil and %d ErrExist, want %d and 0 (ADR 0069 §8)", made, exist, calls)
		}
		for i := range calls {
			if _, ok := testMutateName(fs, inode.Root, name(i)); !ok {
				t.Errorf("the name %q is not there, want it (ADR 0069 §8)", name(i))
			}
		}
		wantLinks(fs, 2+calls)
	})
}
