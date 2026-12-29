package bucketfs

// Tests of GetAttr, Access and FSStat, stage T1 of part P7c of ADR 0069.

import (
	"context"
	"fmt"
	"testing"
	"time"

	"strata/internal/change"
	"strata/internal/dir"
	"strata/internal/inode"
	"strata/internal/vfs"
)

// testAttrFile is the content of a stored file of testAttrStock: three chunks, the last one short.
func testAttrFile() []byte { return testBytes(1, 2*int(testChunk)+500) }

// testAttrLong are two names in the directory 7 of testAttrStock.
var testAttrLong = [2]string{"the first long name", "the second long name"}

// testAttrStock stores files with the numbers 2 to 5, and the directories 6 and 7 with names of some of them.
func testAttrStock(t *testing.T) *testBucket {
	t.Helper()
	b := testMake(t, testChunk)
	testStocked(t, b, func(s *testStock) {
		for n := inode.Number(2); n <= 5; n++ {
			r := testRecord(vfs.TypeReg, 0)
			r.Tree = s.file(testAttrFile())
			r.MTime += int64(n) * int64(time.Second)
			s.put(n, r)
		}
		d := testRecord(vfs.TypeDir, inode.Root)
		d.Dir = s.names(dir.Entry{Number: 2, Type: vfs.TypeReg, Name: "two"}, dir.Entry{Number: 3, Type: vfs.TypeReg, Name: "three"})
		s.put(6, d)
		d = testRecord(vfs.TypeDir, inode.Root)
		d.Dir = s.names(dir.Entry{Number: 2, Type: vfs.TypeReg, Name: testAttrLong[0]}, dir.Entry{Number: 3, Type: vfs.TypeReg, Name: testAttrLong[1]},
			dir.Entry{Number: 4, Type: vfs.TypeReg, Name: "four"})
		s.put(7, d)
		root := s.record(inode.Root)
		root.NLink += 2
		root.Dir = s.names(dir.Entry{Number: 6, Type: vfs.TypeDir, Name: "directory"}, dir.Entry{Number: 7, Type: vfs.TypeDir, Name: "another"})
		s.put(inode.Root, root)
	})
	return b
}

// testAttrNamesSize is the Size of a directory with these names (ADR 0066 §2).
func testAttrNamesSize(names ...string) uint64 {
	size := 0
	for _, name := range names {
		size += 18 + len(name)
	}
	return uint64(size)
}

// testAttrGet is a GetAttr that must succeed.
func testAttrGet(fs *testFS, what string, h vfs.Handle) vfs.Attr {
	fs.t.Helper()
	attr, err := fs.GetAttr(context.Background(), h)
	if err != nil {
		fs.t.Fatalf("GetAttr of %s = %v, want nil (ADR 0069)", what, err)
	}
	return attr
}

// testAttrWant checks all but FSID and Used of the attributes of n, which has this record and this size.
func testAttrWant(fs *testFS, what string, attr vfs.Attr, n inode.Number, r inode.Record, size uint64) {
	fs.t.Helper()
	if attr.Type != r.Type || attr.Mode != r.Mode || attr.NLink != r.NLink || attr.UID != r.UID || attr.GID != r.GID || attr.Size != size ||
		attr.RDev != [2]uint32{} || attr.FileID != uint64(n) {
		fs.t.Errorf("GetAttr of %s = %+v, want the object %d with the size %d and %+v (ADR 0069)", what, attr, n, size, r)
	}
	if !attr.ATime.Equal(inode.TimeOf(r.ATime)) || !attr.MTime.Equal(inode.TimeOf(r.MTime)) || !attr.CTime.Equal(inode.TimeOf(r.CTime)) {
		fs.t.Errorf("GetAttr of %s = %+v, want the times %v, %v and %v (ADR 0069)", what, attr, inode.TimeOf(r.ATime), inode.TimeOf(r.MTime),
			inode.TimeOf(r.CTime))
	}
	if attr.Used > attr.Size {
		fs.t.Errorf("GetAttr of %s has Used %d, want at most its Size of %d (ADR 0069)", what, attr.Used, attr.Size)
	}
}

// testAttrUsed is Used of n as a step sees it.
func testAttrUsed(fs *testFS, n inode.Number) uint64 {
	fs.t.Helper()
	var used uint64
	fs.step(func(s *change.Step) error {
		o, ok, err := s.Object(n)
		if err != nil {
			return err
		}
		if !ok {
			return fmt.Errorf("the test needs the object %d, which is not there", n)
		}
		used = o.Used
		return nil
	})
	return used
}

// TestGetAttr_Handles covers the handles of ADR 0065 §5 in a GETATTR.
func TestGetAttr_Handles(t *testing.T) {
	fs := testOpen(t, testAttrStock(t), nil)
	sound := fs.handle(2)
	generation := fs.record(2).Generation
	otherForm := append(vfs.Handle{}, sound...)
	otherForm[0] = 2
	for _, tc := range []struct {
		name string
		h    vfs.Handle
		want error
	}{
		{"a sound handle", sound, nil},
		{"no byte", nil, vfs.ErrBadHandle},
		{"a byte too few", sound[:len(sound)-1], vfs.ErrBadHandle},
		{"a byte too many", append(append(vfs.Handle{}, sound...), 0), vfs.ErrBadHandle},
		{"another form", otherForm, vfs.ErrBadHandle},
		{"number 0", inode.EncodeHandle(0, generation), vfs.ErrStale},
		{"a number above the last", inode.EncodeHandle(inode.MaxNumber+1, generation), vfs.ErrStale},
		{"a number past the end", inode.EncodeHandle(100*inode.PerBlock, generation), vfs.ErrStale},
		{"a free record", inode.EncodeHandle(9, generation), vfs.ErrStale},
		{"another generation", inode.EncodeHandle(2, generation+1), vfs.ErrStale},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := fs.GetAttr(context.Background(), tc.h); err != tc.want {
				t.Errorf("GetAttr of %x = %v, want %v (ADR 0065 §5, ADR 0069)", tc.h, err, tc.want)
			}
		})
	}
}

// TestGetAttr_FromViewAndRecord covers ADR 0069: the attributes come from the view, and what the view does not
// have comes from the stored record of the same moment.
func TestGetAttr_FromViewAndRecord(t *testing.T) {
	ctx := context.Background()
	fs := testOpen(t, testAttrStock(t), nil)
	content := uint64(len(testAttrFile()))
	records := make(map[inode.Number]inode.Record)
	handles := make(map[inode.Number]vfs.Handle)
	for n := inode.Number(2); n <= 7; n++ {
		records[n], handles[n] = fs.record(n), fs.handle(n)
	}
	fsid := testAttrGet(fs, "the root directory", fs.Root()).FSID

	attr := testAttrGet(fs, "a stored file", handles[2])
	testAttrWant(fs, "a stored file", attr, 2, records[2], content)
	if attr.Used != records[2].Tree.Used {
		t.Errorf("GetAttr of a stored file has Used %d, want the stored %d (ADR 0069)", attr.Used, records[2].Tree.Used)
	}
	testAttrWant(fs, "a stored directory", testAttrGet(fs, "a stored directory", handles[6]), 6, records[6], testAttrNamesSize("two", "three"))
	testAttrWant(fs, "another stored directory", testAttrGet(fs, "another stored directory", handles[7]), 7, records[7],
		testAttrNamesSize(testAttrLong[0], testAttrLong[1], "four"))

	// The attributes of 3 change over its stored tree. A step returns each error of its Step unchanged.
	fs.step(func(s *change.Step) error {
		o, _, err := s.Object(3)
		if err != nil {
			return err
		}
		r := o.Record
		r.Mode, r.UID, r.NLink = 0o4711, 9, 3
		r.CTime += int64(time.Minute)
		r.Change = s.Counter()
		records[3] = r
		return s.SetRecord(3, r)
	})

	// 4 becomes longer, and is cut inside its second chunk after that.
	fs.step(func(s *change.Step) error { return s.Write(4, 5*uint64(testChunk), testBytes(2, 300)) })
	grown := 5*uint64(testChunk) + 300
	testAttrWant(fs, "a file that is longer", testAttrGet(fs, "a file that is longer", handles[4]), 4, records[4], grown)
	fs.step(func(s *change.Step) error { return s.Resize(4, uint64(testChunk)+7) })

	// 5 goes, and 6 changes its names.
	fs.step(func(s *change.Step) error { return s.Free(5, 6) })
	fs.step(func(s *change.Step) error {
		if err := s.Unlink(6, "two"); err != nil {
			return err
		}
		return s.Link(6, "a longer name", 2, vfs.TypeReg)
	})

	// 7 loses two long names and gets a short one, so the view takes away from what is stored.
	fs.step(func(s *change.Step) error {
		for _, name := range testAttrLong {
			if err := s.Unlink(7, name); err != nil {
				return err
			}
		}
		return s.Link(7, "x", 2, vfs.TypeReg)
	})
	if v := fs.points.Sets().ViewObject(7); v.Count != -1 || v.Bytes >= 0 {
		t.Errorf("the view of the directory 7 adds %d names and %d bytes, and the test needs -1 and less than 0", v.Count, v.Bytes)
	}

	// One new file has content, and another one goes again.
	made := testRecord(vfs.TypeReg, 0)
	made.Mode, made.ATime, made.MTime = 0o600, made.ATime+1, made.MTime+2
	file := fs.add(inode.Root, "a new file", made)
	fs.step(func(s *change.Step) error { return s.Write(file, 0, testBytes(3, 5000)) })
	records[file], handles[file] = made, fs.handle(file)
	gone := fs.add(inode.Root, "a file that goes", testRecord(vfs.TypeReg, 0))
	handles[gone] = fs.handle(gone)
	fs.step(func(s *change.Step) error {
		if err := s.Unlink(inode.Root, "a file that goes"); err != nil {
			return err
		}
		return s.Free(gone, inode.Root)
	})

	sizes := map[inode.Number]uint64{2: content, 3: content, 4: uint64(testChunk) + 7, 6: testAttrNamesSize("three", "a longer name"),
		7: testAttrNamesSize("four", "x"), file: 5000}
	// Each file here has bytes that were written, so none has a Used of 0.
	check := func(when string, usedOf func(n inode.Number) uint64) {
		t.Helper()
		for n, size := range sizes {
			attr := testAttrGet(fs, when, handles[n])
			testAttrWant(fs, when, attr, n, records[n], size)
			if attr.FSID != fsid {
				t.Errorf("GetAttr of %d %s has the FSID %#x, want %#x (ADR 0069)", n, when, attr.FSID, fsid)
			}
			if records[n].Type == vfs.TypeDir {
				if attr.Used != size {
					t.Errorf("GetAttr of the directory %d %s has Used %d, want its Size of %d (ADR 0065 §2)", n, when, attr.Used, size)
				}
			} else if want := usedOf(n); attr.Used != want || want == 0 {
				t.Errorf("GetAttr of the file %d %s has Used %d, want %d, which is not 0 (ADR 0069 §2)", n, when, attr.Used, want)
			}
		}
		for _, n := range []inode.Number{5, gone} {
			if _, err := fs.GetAttr(ctx, handles[n]); err != vfs.ErrStale {
				t.Errorf("GetAttr of the removed object %d %s = %v, want ErrStale (ADR 0069)", n, when, err)
			}
		}
	}
	check("before the point", func(n inode.Number) uint64 { return testAttrUsed(fs, n) })
	fs.flush()
	check("after the point", func(n inode.Number) uint64 { return fs.record(n).Tree.Used })
}

// TestGetAttr_ReadOnlyMount covers ADR 0069: a read-only mount answers, and writes nothing.
func TestGetAttr_ReadOnlyMount(t *testing.T) {
	b := testAttrStock(t)
	fs := testOpen(t, b, func(o *Options) { o.ReadOnly = true })
	testAttrGet(fs, "the root directory", fs.Root())
	attr := testAttrGet(fs, "a file", fs.handle(2))
	testAttrWant(fs, "a file", attr, 2, fs.record(2), uint64(len(testAttrFile())))
	if err := fs.Close(context.Background()); err != nil {
		t.Errorf("Close = %v, want nil (ADR 0069)", err)
	}
	if puts := b.puts(testAny); puts != 0 {
		t.Errorf("a read-only mount sent %d writes, want none (ADR 0069)", puts)
	}
}

// TestAccess covers the answer of vfs.FS.Access for an owner and for others, and that a read-only mount grants no
// bit that writes (ADR 0069).
func TestAccess(t *testing.T) {
	const (
		read    = vfs.AccessRead
		lookup  = vfs.AccessLookup
		change  = vfs.AccessModify | vfs.AccessExtend
		remove  = vfs.AccessDelete
		execute = vfs.AccessExecute
		all     = read | lookup | change | remove | execute
	)
	b := testMake(t, testChunk)
	testStocked(t, b, func(s *testStock) {
		for n, mode := range map[inode.Number]uint32{2: 0o644, 3: 0o600, 4: 0o755} {
			r := testRecord(vfs.TypeReg, 0)
			r.Mode = mode
			s.put(n, r)
		}
	})
	for _, isReadOnly := range []bool{false, true} {
		fs := testOpen(t, b, func(o *Options) { o.ReadOnly = isReadOnly })
		for _, tc := range []struct {
			name   string
			h      vfs.Handle
			caller vfs.Caller
			ask    uint32
			want   uint32 // of a mount that takes changes
		}{
			{"the owner, a file of 0644", fs.handle(2), testOwner, all, read | change},
			{"another, a file of 0644", fs.handle(2), testOther, all, read},
			{"another, a file of 0600", fs.handle(3), testOther, all, 0},
			{"another, a file of 0755", fs.handle(4), testOther, all, read | execute},
			{"the owner, the root directory", fs.Root(), testOwner, all, read | lookup | change | remove},
			{"another, the root directory", fs.Root(), testOther, all, read | lookup},
			{"the owner asks for less", fs.handle(2), testOwner, vfs.AccessModify, vfs.AccessModify},
		} {
			want := tc.want
			if isReadOnly {
				want &^= change | remove
			}
			if got, err := fs.Access(context.Background(), tc.caller, tc.h, tc.ask); err != nil || got != want {
				t.Errorf("%s, read-only %v: Access = %#x, %v, want %#x and nil (vfs.FS.Access, ADR 0069)", tc.name, isReadOnly, got, err, want)
			}
		}
		if _, err := fs.Access(context.Background(), testOwner, inode.EncodeHandle(9, 1), read); err != vfs.ErrStale {
			t.Errorf("Access of a free record = %v, want ErrStale (ADR 0069)", err)
		}
		if err := fs.Close(context.Background()); err != nil {
			t.Errorf("Close = %v, want nil (ADR 0069)", err)
		}
	}
}

// TestFSStat covers ADR 0069: what is used comes from the live totals, and what is free is a fixed number.
func TestFSStat(t *testing.T) {
	ctx := context.Background()
	fs := testOpen(t, testAttrStock(t), nil)
	check := func(when string, objects uint64) {
		t.Helper()
		got, err := fs.FSStat(ctx, fs.Root())
		if err != nil {
			t.Fatalf("FSStat %s = %v, want nil (ADR 0069)", when, err)
		}
		if got.FreeBytes != 1<<50 || got.AvailBytes != 1<<50 || got.FreeFiles != 1<<30 {
			t.Errorf("FSStat %s = %+v, want 1<<50 free bytes, as many available, and 1<<30 free files (ADR 0069)", when, got)
		}
		totals := fs.points.Sets().Totals()
		if used := got.TotalBytes - got.FreeBytes; used != totals.Bytes || used == 0 {
			t.Errorf("FSStat %s says that %d bytes are used, want the %d of Totals, which are not 0 (ADR 0069)", when, used, totals.Bytes)
		}
		if used := got.TotalFiles - got.FreeFiles; used != objects {
			t.Errorf("FSStat %s says that there are %d objects, want %d (ADR 0069)", when, used, objects)
		}
	}
	check("at the start", 7)
	n := fs.add(inode.Root, "a file", testRecord(vfs.TypeReg, 0))
	fs.step(func(s *change.Step) error { return s.Write(n, 0, testBytes(1, 3000)) })
	check("after a new file", 8)
	fs.flush()
	check("after the point", 8)
	if _, err := fs.FSStat(ctx, inode.EncodeHandle(9, 1)); err != vfs.ErrStale {
		t.Errorf("FSStat of a free record = %v, want ErrStale (ADR 0069)", err)
	}
	if _, err := fs.FSStat(ctx, vfs.Handle{1, 2, 3}); err != vfs.ErrBadHandle {
		t.Errorf("FSStat of 3 bytes = %v, want ErrBadHandle (ADR 0065 §5, ADR 0069)", err)
	}
}
