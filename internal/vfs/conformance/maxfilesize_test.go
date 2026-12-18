package conformance

import (
	"bytes"
	"errors"
	"fmt"
	"testing"

	"strata/internal/vfs"
)

// Group B: the largest size of a regular file. No test here depends on the
// value of MaxFileSize, which ADR 0061 section 10 lets each backend choose.
var maxFileSizeTests = []conformanceTest{
	{"IsConstant", testMaxFileSizeIsConstant},
	{"SetAttrAboveIt", testSetAttrAboveMaxFileSize},
	{"CreateAboveIt", testCreateAboveMaxFileSize},
	{"WriteAtIt", testWriteAtMaxFileSize},
}

// testMaxFileSizeIsConstant: "It is fixed for the life of the FS value."
//
// Source: the MaxFileSize doc comment; ADR 0007 section 3.
func testMaxFileSizeIsConstant(t *testing.T, b backend) {
	e := newEnv(t, b)
	limit := e.fs.MaxFileSize()
	if limit == 0 {
		t.Fatal("MaxFileSize is 0, so no file could hold a byte")
	}
	h := e.createWith(callerOwner, e.root(), "file", 0o644, []byte("data"))
	e.setAttr(callerOwner, h, vfs.SetAttr{Size: ptr(uint64(2))})
	e.commit()
	for range 3 {
		if got := e.fs.MaxFileSize(); got != limit {
			t.Errorf("MaxFileSize returned %d, and %d before", got, limit)
		}
	}
}

// testSetAttrAboveMaxFileSize: "If sa.Size is above MaxFileSize it fails with
// ErrFBig, whatever the file's current size, and applies none of sa".
//
// Source: the SetAttr doc comment; ADR 0007 section 3.
func testSetAttrAboveMaxFileSize(t *testing.T, b backend) {
	e := newEnv(t, b)
	tooBig := e.fs.MaxFileSize() + 1
	for _, data := range []string{"", "0123456789"} {
		what := fmt.Sprintf("SetAttr of MaxFileSize()+1 and a mode on a file of %d bytes", len(data))
		h := e.createWith(callerOwner, e.root(), fmt.Sprintf("file-%d", len(data)), 0o644, []byte(data))
		before := e.getAttr(h)
		_, err := e.fs.SetAttr(e.ctx, callerOwner, h, vfs.SetAttr{Size: &tooBig, Mode: ptr(uint32(0o600))})
		wantStatus(t, what, err, vfs.ErrFBig)
		e.wantAttr("after "+what, h, before)
	}
}

// testCreateAboveMaxFileSize: "Create fails with ErrFBig, before it creates or
// changes anything and whether or not name exists, if sa.Size is set and above
// MaxFileSize."
//
// Source: the Create doc comment; ADR 0007 section 3.
func testCreateAboveMaxFileSize(t *testing.T, b backend) {
	e := newEnv(t, b)
	root := e.root()
	tooBig := e.fs.MaxFileSize() + 1
	data := []byte("0123456789")
	h := e.createWith(callerOwner, root, "present", 0o644, data)
	before := e.dirState(root)
	fileBefore := e.getAttr(h)
	for _, name := range []string{"absent", "present"} {
		for _, excl := range []bool{false, true} {
			what := fmt.Sprintf("Create of the %s name with a size of MaxFileSize()+1, excl %v", name, excl)
			_, _, err := e.fs.Create(e.ctx, callerOwner, root, name, vfs.SetAttr{Size: &tooBig}, excl)
			wantStatus(t, what, err, vfs.ErrFBig)
			e.wantDir("after "+what, root, before)
			e.wantAttr("after "+what+": the file", h, fileBefore)
		}
	}
	e.wantContents("the file that Create named", h, data)
}

// testWriteAtMaxFileSize: a write of at least one byte that starts at
// MaxFileSize "fails with ErrFBig and changes nothing"; one that would run past
// it "writes only the bytes below MaxFileSize and returns how many that was";
// and "An empty write is not refused for its offset."
//
// Source: the Write doc comment; ADR 0007 section 3.
func testWriteAtMaxFileSize(t *testing.T, b backend) {
	e := newEnv(t, b)
	root := e.root()
	limit := e.fs.MaxFileSize()
	h := e.createWith(callerOwner, root, "big", 0o644, []byte("data"))

	// A file this long may be costly to commit, so it goes before the FS is
	// closed, whatever the outcome.
	defer func() {
		if err := e.fs.Remove(e.ctx, callerOwner, root, "big"); err != nil {
			t.Errorf("Remove of the file at the limit: %v", err)
		}
	}()

	refused := func(when string) {
		t.Helper()
		before := e.getAttr(h)
		for _, n := range []int{1, 10} {
			what := fmt.Sprintf("%s: Write of %d bytes at MaxFileSize()", when, n)
			_, _, err := e.fs.Write(e.ctx, callerOwner, h, limit, make([]byte, n), vfs.Unstable)
			wantStatus(t, what, err, vfs.ErrFBig)
			e.wantAttr("after "+what, h, before)
		}
		_, _, err := e.fs.Write(e.ctx, callerOwner, h, limit, nil, vfs.Unstable)
		if errors.Is(err, vfs.ErrFBig) {
			t.Errorf("%s: an empty Write at MaxFileSize() was refused for its offset: %v", when, err)
		}
		e.wantAttr(when+": after an empty Write", h, before)
	}

	refused("on a short file")

	data := []byte("0123456789")
	n, _, err := e.fs.Write(e.ctx, callerOwner, h, limit-4, data, vfs.Unstable)
	if err != nil || n != 4 {
		t.Errorf("Write of 10 bytes at MaxFileSize()-4 returned %d and %v, want 4 and nil", n, err)
	}
	if size := e.getAttr(h).Size; size != limit {
		t.Errorf("after a Write that ran past the limit the size is %d, want MaxFileSize(), %d", size, limit)
	}
	if got := e.read(callerOwner, h, limit-4, 4); !bytes.Equal(got, data[:4]) {
		t.Errorf("the last 4 bytes below the limit are %q, want %q", got, data[:4])
	}

	refused("on a file at the limit")
}
