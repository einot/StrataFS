package conformance

import (
	"bytes"
	"fmt"
	"slices"
	"testing"

	"strata/internal/vfs"
)

// Group D: Read and Write.
var readWriteTests = []conformanceTest{
	{"AreForARegularFile", testReadWriteAreForARegularFile},
	{"OwnerWhateverTheMode", testOwnerReadsAndWritesWhateverTheMode},
	{"OwnerActsWhateverTheMode", testOwnerActsWhateverTheMode},
	{"ReadWithExecutePermission", testReadWithExecutePermission},
	{"BytesAndHoles", testBytesAndHoles},
	{"ShrinkThenGrow", testShrinkThenGrow},
	{"LargeFile", testLargeFile},
}

// testShrinkThenGrow: bytes that a change of size cut off are gone. Once the
// file grows over them again, by a SetAttr of the size or by a Write past the new
// end, they read as zeros, before and after a Commit, whether the bytes, or the
// cut, had been committed or not. The end that the cut leaves is at no block
// boundary.
//
// Source: ADR 0012 section 1 (Rule D, and "an extension reads as zeros") and
// section 9, items 2 and 3; docs/DESIGN.md section 4.
func testShrinkThenGrow(t *testing.T, b backend) {
	const cut = 5000
	orig := patterned(1, 6000)
	tail := []byte("tail")
	grows := []struct {
		name    string
		writeAt int
	}{
		{"SetAttr", 0},
		{"Write at the old end", 6000},
		{"Write below the old end", 5500},
	}
	for _, grow := range grows {
		for _, commitFirst := range []bool{false, true} {
			for _, commitCut := range []bool{false, true} {
				name := fmt.Sprintf("%s, bytes committed %v, cut committed %v", grow.name, commitFirst, commitCut)
				t.Run(name, func(t *testing.T) {
					e := newEnv(t, b)
					h := e.createWith(callerOwner, e.root(), "file", 0o644, orig)
					if commitFirst {
						e.commit()
					}
					e.setAttr(callerOwner, h, vfs.SetAttr{Size: ptr(uint64(cut))})
					if commitCut {
						e.commit()
					}
					var want []byte
					if grow.writeAt == 0 {
						e.setAttr(callerOwner, h, vfs.SetAttr{Size: ptr(uint64(len(orig)))})
						want = slices.Concat(orig[:cut], make([]byte, len(orig)-cut))
					} else {
						e.write(callerOwner, h, uint64(grow.writeAt), tail, vfs.Unstable)
						want = slices.Concat(orig[:cut], make([]byte, grow.writeAt-cut), tail)
					}
					e.wantContents("before the last Commit", h, want)
					e.commit()
					e.crash()
					e.openReadOnly()
					h, _ = e.lookup(e.root(), "file")
					e.wantContents("after a Commit, a crash and a reopen", h, want)
				})
			}
		}
	}
}

// testLargeFile: a file of a few MiB keeps its bytes and its holes where they
// cross the block sizes that a backend is likely to use. A run crosses a
// boundary of 1 MiB, which is one of 64 KiB too; a hole covers a whole aligned
// MiB; and runs are written over the middle of an aligned MiB of data, across
// boundaries of 64 KiB, once before that data is committed and once after.
//
// Source: docs/DESIGN.md section 4, "reads as zeros" and the block sizing table;
// the Commit doc comment.
func testLargeFile(t *testing.T, b backend) {
	const mib, k64 = 1 << 20, 64 << 10
	const size = 5*mib + 123
	want := make([]byte, size)
	e := newEnv(t, b)
	h := e.create(callerOwner, e.root(), "file", 0o644)
	put := func(off int, data []byte) {
		t.Helper()
		copy(want[off:], data)
		e.write(callerOwner, h, uint64(off), data, vfs.Unstable)
	}

	// Nothing writes the MiB that begins at 2 MiB, or past 4 MiB and 5000 bytes.
	put(3*mib, patterned(2, mib+5000))
	put(mib-70000, patterned(3, 140001))
	put(3*mib+8*k64-100, patterned(4, 200))
	e.setAttr(callerOwner, h, vfs.SetAttr{Size: ptr(uint64(size))})
	e.wantContents("before a Commit", h, want)

	e.commit()
	e.crash()
	e.openWritable()
	h, _ = e.lookup(e.root(), "file")
	e.wantContents("after a Commit, a crash and a reopen", h, want)

	put(3*mib+5*k64-70, patterned(5, 140))
	e.wantContents("after a Write over committed bytes", h, want)
	e.commit()
	e.crash()
	e.openReadOnly()
	h, _ = e.lookup(e.root(), "file")
	e.wantContents("after the second Commit, crash and reopen", h, want)
}

// testReadWriteAreForARegularFile: Read and a Write of at least one byte, "Given
// a directory [...] fails with ErrIsDir, and given any other object, a symbolic
// link included, with ErrInval", and the Write "changes nothing".
//
// Source: the Read and Write doc comments; ADR 0029 section 1.
func testReadWriteAreForARegularFile(t *testing.T, b backend) {
	e := newEnv(t, b)
	root := e.root()
	dir := e.mkdir(callerOwner, root, "dir", 0o777)
	link := e.symlink(callerOwner, root, "link", "target")
	cases := []struct {
		name string
		h    vfs.Handle
		want vfs.Status
	}{
		{"a directory", dir, vfs.ErrIsDir},
		{"a symbolic link", link, vfs.ErrInval},
	}
	for _, tc := range cases {
		for _, c := range []vfs.Caller{callerOwner, callerRoot} {
			before := e.getAttr(tc.h)
			_, _, err := e.fs.Read(e.ctx, c, tc.h, 0, 10)
			wantStatus(t, "Read of "+tc.name, err, tc.want)
			for _, how := range []vfs.Stability{vfs.Unstable, vfs.FileSync} {
				_, _, err = e.fs.Write(e.ctx, c, tc.h, 0, []byte("x"), how)
				wantStatus(t, "Write to "+tc.name, err, tc.want)
			}
			e.wantAttr("after a Write to "+tc.name, tc.h, before)
		}
	}
	target, err := e.fs.ReadLink(e.ctx, link)
	e.must("ReadLink", err)
	if target != "target" {
		t.Errorf("after a refused Write the link's target is %q, want %q", target, "target")
	}
}

// testOwnerReadsAndWritesWhateverTheMode: the owner of a regular file reads and
// writes it whatever its mode, and the mode still judges anyone else.
//
// Source: ADR 0025 section 1.
func testOwnerReadsAndWritesWhateverTheMode(t *testing.T, b backend) {
	e := newEnv(t, b)
	h := e.create(callerOwner, e.root(), "file", 0)
	data := []byte("the owner's bytes")
	e.write(callerOwner, h, 0, data, vfs.Unstable)
	if got := e.read(callerOwner, h, 0, len(data)); !bytes.Equal(got, data) {
		t.Errorf("the owner of a file of mode 0000 read %q, want %q", got, data)
	}
	_, _, err := e.fs.Read(e.ctx, callerOther, h, 0, 10)
	wantStatus(t, "another user's Read of a file of mode 0000", err, vfs.ErrAcces)
	_, _, err = e.fs.Write(e.ctx, callerOther, h, 0, []byte("x"), vfs.Unstable)
	wantStatus(t, "another user's Write to a file of mode 0000", err, vfs.ErrAcces)
	e.wantContents("after the refused Write", h, data)
}

// testOwnerActsWhateverTheMode: the owner of a regular file reads it, writes it and
// sets its size whatever its mode, also in one call with a new mode. For a member of
// the file's group the group's bits decide, and not those of the others. Both hold
// after a restart too.
//
// Source: ADR 0025 section 1; the SetAttr doc comment; the Access doc comment for
// which bits are a caller's; the Commit doc comment.
func testOwnerActsWhateverTheMode(t *testing.T, b backend) {
	const ref = " (ADR 0025 section 1)"
	e := newEnv(t, b)
	data := []byte("0123456789")
	ownModes, closedModes := []uint32{0o444, 0, 0o200}, []uint32{0o604, 0}
	own := func(mode uint32) string { return fmt.Sprintf("own-%o", mode) }
	closed := func(mode uint32) string { return fmt.Sprintf("closed-%o", mode) }
	for _, mode := range ownModes {
		e.createWith(callerOwner, e.root(), own(mode), mode, data)
	}
	for _, mode := range closedModes {
		e.createWith(callerOwner, e.root(), closed(mode), mode, data)
	}

	act := func(when string) {
		t.Helper()
		for _, mode := range ownModes {
			what := fmt.Sprintf("%s, the owner of a file of mode %#o", when, mode)
			h, a := e.lookup(e.root(), own(mode))
			if a.Mode != mode {
				t.Errorf("%s: the mode is %#o, want %#o%s", what, a.Mode, mode, ref)
			}
			got, err := readAll(e.ctx, e.fs, callerOwner, h, 0, len(data))
			if err != nil || !bytes.Equal(got, data) {
				t.Errorf("%s: reads %q and gets %v, want %q and no error%s", what, got, err, data, ref)
			}
			sa := vfs.SetAttr{Size: ptr(uint64(4)), Mode: ptr(uint32(0o400))}
			a, err = e.fs.SetAttr(e.ctx, callerOwner, h, sa)
			if err != nil {
				t.Errorf("%s: SetAttr of a size and the mode 0400: %v, want no error%s", what, err, ref)
				continue
			}
			if a.Size != 4 || a.Mode != 0o400 {
				t.Errorf("%s: SetAttr returned size %d and mode %#o, want 4 and 0400%s", what, a.Size, a.Mode, ref)
			}
			e.wantContents(what+": after SetAttr"+ref, h, data[:4])
			if err := writeAll(e.ctx, e.fs, callerOwner, h, 0, data, vfs.Unstable); err != nil {
				t.Errorf("%s: then of mode 0400: %v, want no error%s", what, err, ref)
				continue
			}
			got, err = readAll(e.ctx, e.fs, callerOwner, h, 0, len(data))
			if err != nil || !bytes.Equal(got, data) {
				t.Errorf("%s: reads %q after its Write and gets %v, want %q and no error%s", what, got, err, data, ref)
			}
			e.chmod(h, mode)
		}
		for _, mode := range closedModes {
			what := fmt.Sprintf("%s, a member of the group of a file of mode %#o%s", when, mode, ref)
			h, before := e.lookup(e.root(), closed(mode))
			_, _, err := e.fs.Read(e.ctx, callerMember, h, 0, 10)
			wantStatus(t, what+": Read", err, vfs.ErrAcces)
			for _, how := range []vfs.Stability{vfs.Unstable, vfs.FileSync} {
				_, _, err = e.fs.Write(e.ctx, callerMember, h, 0, []byte("x"), how)
				wantStatus(t, what+": Write", err, vfs.ErrAcces)
			}
			e.wantAttr(what+": after the refused calls", h, before)
			e.wantContents(what+": after the refused calls", h, data)
		}
	}

	act("before a restart")
	e.commit()
	e.close()
	e.openWritable()
	act("after a Commit and a restart")
}

// testReadWithExecutePermission: a caller with execute permission may read a
// regular file, and may not write it.
//
// Source: ADR 0025 section 2.
func testReadWithExecutePermission(t *testing.T, b backend) {
	e := newEnv(t, b)
	data := []byte("a program")
	h := e.createWith(callerOwner, e.root(), "program", 0o001, data)
	if got := e.read(callerOther, h, 0, len(data)); !bytes.Equal(got, data) {
		t.Errorf("another user read %q of a file of mode 0001, want %q", got, data)
	}
	_, _, err := e.fs.Write(e.ctx, callerOther, h, 0, []byte("x"), vfs.Unstable)
	wantStatus(t, "another user's Write to a file of mode 0001", err, vfs.ErrAcces)
	e.wantContents("after the refused Write", h, data)
}

// testBytesAndHoles: written bytes read back exactly, and a range below the size
// that no write covered reads as zeros, whether a later write or a SetAttr of
// the size put it there, before and after a Commit and after a reopen.
//
// Source: docs/DESIGN.md section 4, "A zero hash on the way down means the
// region holds only zeros, and it reads as zeros"; the Commit doc comment.
func testBytesAndHoles(t *testing.T, b backend) {
	e := newEnv(t, b)
	h := e.create(callerOwner, e.root(), "file", 0o644)

	// want is the file as these calls leave it: bytes at its start, a hole that
	// no write touched, a long run, bytes over part of that run, and a tail that
	// only a change of size made.
	const runAt, patchAt, size = 30001, 33333, 70000
	want := make([]byte, size)
	run := make([]byte, 20000)
	for i := range run {
		run[i] = byte(i%251 + 1)
	}
	head := []byte("head")
	patch := []byte("a patch over the run")
	copy(want, head)
	copy(want[runAt:], run)
	copy(want[patchAt:], patch)

	e.write(callerOwner, h, runAt, run, vfs.Unstable)
	e.write(callerOwner, h, 0, head, vfs.Unstable)
	e.write(callerOwner, h, patchAt, patch, vfs.Unstable)
	e.setAttr(callerOwner, h, vfs.SetAttr{Size: ptr(uint64(size))})

	e.wantContents("before a Commit", h, want)
	if got := e.read(callerOwner, h, runAt-10, 30); !bytes.Equal(got, want[runAt-10:runAt+20]) {
		t.Errorf("a Read across the end of the hole returned %v, want %v", got, want[runAt-10:runAt+20])
	}
	e.commit()
	e.wantContents("after a Commit", h, want)
	e.crash()
	e.openReadOnly()
	h, _ = e.lookup(e.root(), "file")
	e.wantContents("after a Commit, a crash and a reopen", h, want)
}
