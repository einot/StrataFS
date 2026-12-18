package conformance

import (
	"bytes"
	"testing"

	"strata/internal/vfs"
)

// Group D: Read and Write.
var readWriteTests = []conformanceTest{
	{"AreForARegularFile", testReadWriteAreForARegularFile},
	{"OwnerWhateverTheMode", testOwnerReadsAndWritesWhateverTheMode},
	{"ReadWithExecutePermission", testReadWithExecutePermission},
	{"BytesAndHoles", testBytesAndHoles},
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
// region was never written and reads as zeros"; the Commit doc comment.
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
