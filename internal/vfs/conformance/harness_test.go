// Package conformance tests the vfs.FS contract through the interface alone.
//
// Every expected value here comes from the doc comments of internal/vfs/vfs.go,
// from the promises that the ADRs under docs/adr make about vfs.FS, or from
// docs/DESIGN.md section 4. None comes from how a backend behaves. Each test
// names its source.
//
// A backend is described by a value of type backend and gets one top-level test
// that calls runConformance. TestBlobfs, in blobfs_test.go, is the first. Where
// two backends may differ, the backend says which way it goes in its
// capabilities, and the suite tests what it declares. ADR 0061 section 10 lists
// those differences and says: "Any other difference between the two backends is
// a defect of one of them."
//
// Every test makes its own filesystem in its own t.TempDir(). Nothing sleeps
// and nothing reaches the network.
package conformance

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"
	"time"

	"strata/internal/vfs"
)

// verifierKind says what a backend's ReadDir verifier does (ADR 0061 section
// 10, third row).
type verifierKind int

const (
	// verifierChangesOnModify is a verifier that is not zero and changes when
	// the directory changes. A call with a cookie that is not 0 and an old
	// verifier that is not zero fails with vfs.ErrBadCookie.
	verifierChangesOnModify verifierKind = iota + 1

	// verifierAlwaysZero is a verifier that is always zero. A cookie the
	// backend issued never fails with vfs.ErrBadCookie, and survives the insert
	// or removal of other entries.
	verifierAlwaysZero
)

// capabilities are the differences between backends that ADR 0061 section 10
// allows, and no others.
type capabilities struct {
	// The row "When a namespace change or a SetAttr is durable": SetAttr, Create,
	// CreateExclusive, Mkdir, Symlink, Remove, Rmdir and Rename, when the call
	// returns nil.
	namespaceDurableOnReturn bool

	// The row "The order of ReadDir": real entries in byte order of name.
	readDirByName bool

	// The row "ReadDir's verifier".
	readDirVerifier verifierKind

	// The row "ReadDir's max": exact, by the size of the reply. ErrTooSmall if the
	// first entry does not fit.
	readDirMaxExact bool

	// The row "The name .snapshot in the root directory": no call can add it:
	// vfs.ErrInval.
	snapshotNameRefused bool

	// The rows "A Create with excl false of a name that exists" and "The times of a
	// file that Create makes with a size", which a backend declares together. The
	// mode of the file decides who gets it, search permission on the directory is
	// enough, any object but a regular file gives vfs.ErrExist, and a new file with a
	// size has three equal times (ADR 0077).
	createJudgesTheFile bool
}

// backend is one implementation of vfs.FS under test.
type backend struct {
	name string
	caps capabilities

	// openWritable opens the filesystem in dir for reading and writing, and
	// creates one there if dir is empty. Its root directory is owned by
	// 1000:1000.
	openWritable func(ctx context.Context, dir string) (vfs.FS, error)

	// openReadOnly opens the filesystem that dir already holds, so that it
	// takes no changes.
	openReadOnly func(ctx context.Context, dir string) (vfs.FS, error)

	// closeFS ends the use of fs cleanly.
	closeFS func(ctx context.Context, fs vfs.FS) error

	// crash ends the use of fs as the death of the process would: nothing that
	// fs had not yet made durable becomes durable before the test ends.
	crash func(t *testing.T, fs vfs.FS)

	// unstoredWrite writes data at offset 0 of h, a file of callerOwner's, so
	// that this backend's own configuration guarantees that the bytes are not
	// stored when it returns. It is a control for crash and says nothing about
	// the contract, which never promises that a change is lost.
	unstoredWrite func(ctx context.Context, fs vfs.FS, h vfs.Handle, data []byte) error
}

// The callers. Uid 0 is root to an FS (vfs.Caller). The root directory of every
// filesystem here is owned by callerOwner, and callerMember is in its group.
var (
	callerRoot   = vfs.Caller{UID: 0, GID: 0}
	callerOwner  = vfs.Caller{UID: 1000, GID: 1000}
	callerOther  = vfs.Caller{UID: 2000, GID: 2000}
	callerMember = vfs.Caller{UID: 3000, GID: 3000, GIDs: []uint32{1000}}
)

// largeMax is a max for ReadDir that is ample for every directory here, and
// smallMax one from which pagingMax looks for a max that needs several calls.
// Both are in bytes, as max is (the ReadDir doc comment). A call "may return
// fewer" entries than fit, so no test depends on how many one call returns.
const (
	largeMax = 1 << 16
	smallMax = 512
)

// zeroVerf is the verifier of a first ReadDir.
var zeroVerf [8]byte

// ptr returns a pointer to v, for the optional fields of vfs.SetAttr.
func ptr[T any](v T) *T { return &v }

// clientTime and serverTime are the two ways to set a time.
func clientTime(t time.Time) vfs.SetTime {
	return vfs.SetTime{How: vfs.SetToClientTime, Time: t}
}

func serverTime() vfs.SetTime { return vfs.SetTime{How: vfs.SetToServerTime} }

// mount is one opened FS, and whether the test has ended its use itself.
type mount struct {
	fs   vfs.FS
	down bool
}

// env is one test's filesystem: a directory, and the FS now open over it.
type env struct {
	t   *testing.T
	b   backend
	ctx context.Context
	dir string
	fs  vfs.FS
	cur *mount
}

// commitFileName names an empty regular file in the root directory of every
// filesystem that newEnv makes, which commit commits through. What Commit answers
// for the handle of any other object is open (issue #173).
const commitFileName = "commit-file"

// newBareEnv creates a filesystem in a directory of the test's own and opens it
// for writing, and makes nothing in it. A test that uses it cannot call commit.
func newBareEnv(t *testing.T, b backend) *env {
	t.Helper()
	e := &env{t: t, b: b, ctx: context.Background(), dir: t.TempDir()}
	e.openWritable()
	return e
}

// newEnv is newBareEnv with the commit file, made here, before a test can record
// anything, so that no later Commit changes a listing or a time.
func newEnv(t *testing.T, b backend) *env {
	t.Helper()
	e := newBareEnv(t, b)
	e.create(callerOwner, e.root(), commitFileName, 0o644)
	return e
}

// openWritable opens the filesystem for writing. The FS open before must have
// been closed or crashed.
func (e *env) openWritable() {
	e.t.Helper()
	fs, err := e.b.openWritable(e.ctx, e.dir)
	if err != nil {
		e.t.Fatalf("setup: opening %s for writing: %v", e.b.name, err)
	}
	e.attach(fs)
}

// openReadOnly opens the filesystem so that it takes no changes.
func (e *env) openReadOnly() {
	e.t.Helper()
	fs, err := e.b.openReadOnly(e.ctx, e.dir)
	if err != nil {
		e.t.Fatalf("setup: opening %s read-only: %v", e.b.name, err)
	}
	e.attach(fs)
}

// attach makes fs the current FS, closed when the test ends unless the test
// ends its use first.
func (e *env) attach(fs vfs.FS) {
	m := &mount{fs: fs}
	e.fs = fs
	e.cur = m
	e.t.Cleanup(func() {
		if m.down {
			return
		}
		if err := e.b.closeFS(e.ctx, m.fs); err != nil {
			e.t.Errorf("closing %s when the test ended: %v", e.b.name, err)
		}
	})
}

// close ends the use of the current FS cleanly.
func (e *env) close() {
	e.t.Helper()
	e.cur.down = true
	if err := e.b.closeFS(e.ctx, e.fs); err != nil {
		e.t.Fatalf("setup: closing %s: %v", e.b.name, err)
	}
	e.fs = nil
}

// crash ends the use of the current FS as the death of the process would.
func (e *env) crash() {
	e.t.Helper()
	e.cur.down = true
	e.b.crash(e.t, e.fs)
	e.fs = nil
}

// root is the handle of the current FS's root directory.
func (e *env) root() vfs.Handle { return e.fs.Root() }

// wantStatus requires err to be the status want.
func wantStatus(t *testing.T, what string, err error, want vfs.Status) {
	t.Helper()
	if !errors.Is(err, want) {
		t.Errorf("%s: error is %v, want %v", what, err, want)
	}
}

// must ends the test if err is not nil.
func (e *env) must(what string, err error) {
	e.t.Helper()
	if err != nil {
		e.t.Fatalf("%s: %v, want no error", what, err)
	}
}

// getAttr returns h's attributes.
func (e *env) getAttr(h vfs.Handle) vfs.Attr {
	e.t.Helper()
	a, err := e.fs.GetAttr(e.ctx, h)
	e.must("GetAttr", err)
	return a
}

// setAttr applies sa as c, which must succeed.
func (e *env) setAttr(c vfs.Caller, h vfs.Handle, sa vfs.SetAttr) vfs.Attr {
	e.t.Helper()
	a, err := e.fs.SetAttr(e.ctx, c, h, sa)
	e.must("SetAttr", err)
	return a
}

// chmod sets h's mode as callerOwner.
func (e *env) chmod(h vfs.Handle, mode uint32) {
	e.t.Helper()
	a := e.setAttr(callerOwner, h, vfs.SetAttr{Mode: ptr(mode)})
	if a.Mode != mode {
		e.t.Fatalf("SetAttr of mode %#o returned mode %#o", mode, a.Mode)
	}
}

// create makes a regular file that must not exist yet.
func (e *env) create(c vfs.Caller, dir vfs.Handle, name string, mode uint32) vfs.Handle {
	e.t.Helper()
	h, a, err := e.fs.Create(e.ctx, c, dir, name, vfs.SetAttr{Mode: ptr(mode)}, true)
	e.must(fmt.Sprintf("Create of %q", name), err)
	if a.Type != vfs.TypeReg || a.Mode != mode {
		e.t.Fatalf("Create of %q made type %d, mode %#o, want type %d, mode %#o", name, a.Type, a.Mode,
			vfs.TypeReg, mode)
	}
	return h
}

// createWith makes a regular file that holds data, written by c.
func (e *env) createWith(c vfs.Caller, dir vfs.Handle, name string, mode uint32, data []byte) vfs.Handle {
	e.t.Helper()
	h := e.create(c, dir, name, mode)
	e.write(c, h, 0, data, vfs.Unstable)
	return h
}

// mkdir makes a directory.
func (e *env) mkdir(c vfs.Caller, dir vfs.Handle, name string, mode uint32) vfs.Handle {
	e.t.Helper()
	h, a, err := e.fs.Mkdir(e.ctx, c, dir, name, vfs.SetAttr{Mode: ptr(mode)})
	e.must(fmt.Sprintf("Mkdir of %q", name), err)
	if a.Type != vfs.TypeDir || a.Mode != mode {
		e.t.Fatalf("Mkdir of %q made type %d, mode %#o, want type %d, mode %#o", name, a.Type, a.Mode,
			vfs.TypeDir, mode)
	}
	return h
}

// symlink makes a symbolic link.
func (e *env) symlink(c vfs.Caller, dir vfs.Handle, name, target string) vfs.Handle {
	e.t.Helper()
	h, a, err := e.fs.Symlink(e.ctx, c, dir, name, target, vfs.SetAttr{})
	e.must(fmt.Sprintf("Symlink of %q", name), err)
	if a.Type != vfs.TypeLnk {
		e.t.Fatalf("Symlink of %q made type %d, want %d", name, a.Type, vfs.TypeLnk)
	}
	return h
}

// createExclusive makes a file with a verifier.
func (e *env) createExclusive(c vfs.Caller, dir vfs.Handle, name string, verf [8]byte) (vfs.Handle, vfs.Attr) {
	e.t.Helper()
	h, a, err := e.fs.CreateExclusive(e.ctx, c, dir, name, verf)
	e.must(fmt.Sprintf("CreateExclusive of %q", name), err)
	return h, a
}

// lookup finds name in dir as callerRoot.
func (e *env) lookup(dir vfs.Handle, name string) (vfs.Handle, vfs.Attr) {
	e.t.Helper()
	h, a, err := e.fs.Lookup(e.ctx, callerRoot, dir, name)
	e.must(fmt.Sprintf("Lookup of %q", name), err)
	return h, a
}

// wantAbsent requires dir not to hold name.
func (e *env) wantAbsent(dir vfs.Handle, name string) {
	e.t.Helper()
	_, _, err := e.fs.Lookup(e.ctx, callerRoot, dir, name)
	wantStatus(e.t, fmt.Sprintf("Lookup of %q, which must not exist", name), err, vfs.ErrNoEnt)
}

// writeAll writes all of data at off, in as many calls as the FS needs. It may
// be called from any goroutine.
func writeAll(ctx context.Context, fs vfs.FS, c vfs.Caller, h vfs.Handle, off uint64, data []byte,
	how vfs.Stability) error {
	for len(data) > 0 {
		n, _, err := fs.Write(ctx, c, h, off, data, how)
		if err != nil {
			return fmt.Errorf("Write of %d bytes at %d: %w", len(data), off, err)
		}
		if n == 0 || int(n) > len(data) {
			return fmt.Errorf("Write of %d bytes at %d returned %d with no error", len(data), off, n)
		}
		off += uint64(n)
		data = data[n:]
	}
	return nil
}

// readAll returns the bytes of h from off, n of them or fewer if the file ends.
// It may be called from any goroutine.
func readAll(ctx context.Context, fs vfs.FS, c vfs.Caller, h vfs.Handle, off uint64, n int) ([]byte, error) {
	var got []byte
	for len(got) < n {
		at := off + uint64(len(got))
		data, eof, err := fs.Read(ctx, c, h, at, uint32(n-len(got)))
		if err != nil {
			return got, fmt.Errorf("Read at %d: %w", at, err)
		}
		got = append(got, data...)
		if eof {
			break
		}
		if len(data) == 0 {
			return got, fmt.Errorf("Read at %d returned no bytes and no eof", at)
		}
	}
	return got, nil
}

// write writes all of data at off, which must succeed.
func (e *env) write(c vfs.Caller, h vfs.Handle, off uint64, data []byte, how vfs.Stability) {
	e.t.Helper()
	if err := writeAll(e.ctx, e.fs, c, h, off, data, how); err != nil {
		e.t.Fatal(err)
	}
}

// read returns the bytes of h from off, n of them or fewer if the file ends.
func (e *env) read(c vfs.Caller, h vfs.Handle, off uint64, n int) []byte {
	e.t.Helper()
	got, err := readAll(e.ctx, e.fs, c, h, off, n)
	if err != nil {
		e.t.Fatal(err)
	}
	return got
}

// patterned returns n bytes that depend on seed alone, none of them zero, and
// that repeat at no block boundary.
func patterned(seed uint64, n int) []byte {
	r := rand.New(rand.NewPCG(seed, 0))
	out := make([]byte, n)
	for i := range out {
		out[i] = byte(r.Uint32N(255) + 1)
	}
	return out
}

// firstDiff returns the first index at which a and b differ, which is the length
// of the shorter if one begins with the other.
func firstDiff(a, b []byte) int {
	n := min(len(a), len(b))
	for i := range n {
		if a[i] != b[i] {
			return i
		}
	}
	return n
}

// wantContents requires h to hold exactly want.
func (e *env) wantContents(what string, h vfs.Handle, want []byte) {
	e.t.Helper()
	if size := e.getAttr(h).Size; size != uint64(len(want)) {
		e.t.Errorf("%s: size is %d, want %d", what, size, len(want))
	}
	got := e.read(callerRoot, h, 0, len(want)+1)
	if !bytes.Equal(got, want) {
		e.t.Errorf("%s: read %d bytes, want %d, and they first differ at byte %d", what, len(got), len(want),
			firstDiff(got, want))
	}
}

// commit makes every earlier change durable, which must succeed. It finds the
// commit file by its name, so that it does not rest on a handle that a test of
// restarts is about.
func (e *env) commit() {
	e.t.Helper()
	h, _ := e.lookup(e.root(), commitFileName)
	e.must("Commit", e.fs.Commit(e.ctx, h, 0, 0))
}

// replyBase is the size in bytes of a reply to READDIR or READDIRPLUS without
// its entries: the attributes of the directory with 88, the verifier with 8, the
// end of the list with 4 and eof with 4 (ADR 0069 section 3).
const replyBase = 104

// pad rounds n up to a multiple of 4, as XDR does for an opaque or a string.
func pad(n int) int { return (n + 3) / 4 * 4 }

// entrySize is what ent adds to the size of a reply (ADR 0069 section 3).
func entrySize(ent vfs.DirEntry, plus bool) int {
	size := 24 + pad(len(ent.Name))
	if !plus {
		return size
	}
	if ent.Attr != nil {
		size += 88
	} else {
		size += 4
	}
	if ent.Handle != nil {
		size += 8 + pad(len(ent.Handle))
	} else {
		size += 4
	}
	return size
}

// replySize is the size in bytes of a reply that carries entries.
func replySize(entries []vfs.DirEntry, plus bool) int {
	size := replyBase
	for _, ent := range entries {
		size += entrySize(ent, plus)
	}
	return size
}

// listing is what a walk of a directory returned: the entries in the order they
// came, the last verifier, how many calls it took, and the size of the largest
// reply, by replySize.
type listing struct {
	entries []vfs.DirEntry
	verf    [8]byte
	calls   int
	largest int
}

// tryReadDir lists dir from cookie to its end, following the cookies.
func (e *env) tryReadDir(c vfs.Caller, dir vfs.Handle, cookie uint64, verf [8]byte, limit uint32,
	plus bool) (listing, error) {
	const maxCalls = 10000
	l := listing{verf: verf}
	for l.calls < maxCalls {
		entries, eof, outVerf, err := e.fs.ReadDir(e.ctx, c, dir, cookie, l.verf, limit, plus)
		if err != nil {
			return l, fmt.Errorf("ReadDir from cookie %d with max %d: %w", cookie, limit, err)
		}
		l.calls++
		l.entries = append(l.entries, entries...)
		l.largest = max(l.largest, replySize(entries, plus))
		l.verf = outVerf
		if eof {
			return l, nil
		}
		if len(entries) == 0 {
			return l, fmt.Errorf("ReadDir from cookie %d with max %d returned no entries and no eof", cookie, limit)
		}
		cookie = entries[len(entries)-1].Cookie
	}
	return l, fmt.Errorf("ReadDir with max %d did not reach eof in %d calls", limit, maxCalls)
}

// readDirFrom lists dir from cookie to its end, which must succeed, and returns
// the entries in the order they came with the last verifier.
func (e *env) readDirFrom(c vfs.Caller, dir vfs.Handle, cookie uint64, verf [8]byte, limit uint32,
	plus bool) ([]vfs.DirEntry, [8]byte) {
	e.t.Helper()
	l, err := e.tryReadDir(c, dir, cookie, verf, limit, plus)
	if err != nil {
		e.t.Fatal(err)
	}
	return l.entries, l.verf
}

// pagingMax returns a max, in bytes, with which a listing of dir takes two calls
// or more. It halves smallMax until one does. A max in which the next entry does
// not fit is refused with ErrTooSmall, so it stops at an error, and the test ends
// if no larger max took two calls.
func (e *env) pagingMax(c vfs.Caller, dir vfs.Handle, plus bool) uint32 {
	e.t.Helper()
	for limit := uint32(smallMax); limit > 0; limit /= 2 {
		l, err := e.tryReadDir(c, dir, 0, zeroVerf, limit, plus)
		if err != nil {
			e.t.Fatalf("no max from %d down to %d made a listing with plus %v take two calls, and then: %v", smallMax,
				limit, plus, err)
		}
		if l.calls >= 2 {
			return limit
		}
	}
	e.t.Fatalf("no max from %d down to 1 made a listing with plus %v take two calls", smallMax, plus)
	return 0
}

// realEntries drops "." and "..", which a backend may synthesise.
func realEntries(all []vfs.DirEntry) []vfs.DirEntry {
	var out []vfs.DirEntry
	for _, ent := range all {
		if ent.Name != "." && ent.Name != ".." {
			out = append(out, ent)
		}
	}
	return out
}

// entries returns the file id of every real entry of dir, by name.
func (e *env) entries(dir vfs.Handle) map[string]uint64 {
	e.t.Helper()
	all, _ := e.readDirFrom(callerRoot, dir, 0, zeroVerf, largeMax, false)
	ids := make(map[string]uint64)
	for _, ent := range realEntries(all) {
		if _, dup := ids[ent.Name]; dup {
			e.t.Errorf("ReadDir listed %q twice", ent.Name)
		}
		ids[ent.Name] = ent.FileID
	}
	return ids
}

// attrDiff describes how got differs from want, and is empty if it does not.
// It leaves out Used and FSID, whose values the contract does not fix.
func attrDiff(got, want vfs.Attr) string {
	var d []string
	num := func(field string, g, w uint64) {
		if g != w {
			d = append(d, fmt.Sprintf("%s is %d, want %d", field, g, w))
		}
	}
	tim := func(field string, g, w time.Time) {
		if !g.Equal(w) {
			d = append(d, fmt.Sprintf("%s is %v, want %v", field, g, w))
		}
	}
	num("Type", uint64(got.Type), uint64(want.Type))
	if got.Mode != want.Mode {
		d = append(d, fmt.Sprintf("Mode is %#o, want %#o", got.Mode, want.Mode))
	}
	num("NLink", uint64(got.NLink), uint64(want.NLink))
	num("UID", uint64(got.UID), uint64(want.UID))
	num("GID", uint64(got.GID), uint64(want.GID))
	num("Size", got.Size, want.Size)
	num("FileID", got.FileID, want.FileID)
	if got.RDev != want.RDev {
		d = append(d, fmt.Sprintf("RDev is %v, want %v", got.RDev, want.RDev))
	}
	tim("ATime", got.ATime, want.ATime)
	tim("MTime", got.MTime, want.MTime)
	tim("CTime", got.CTime, want.CTime)
	return strings.Join(d, "; ")
}

// wantAttr requires h's attributes to be want.
func (e *env) wantAttr(what string, h vfs.Handle, want vfs.Attr) {
	e.t.Helper()
	if d := attrDiff(e.getAttr(h), want); d != "" {
		e.t.Errorf("%s: %s", what, d)
	}
}

// dirState is what a refused call must leave alone in a directory.
type dirState struct {
	attr    vfs.Attr
	entries map[string]uint64
}

// dirState records dir's entries and its attributes.
func (e *env) dirState(dir vfs.Handle) dirState {
	e.t.Helper()
	entries := e.entries(dir)
	return dirState{attr: e.getAttr(dir), entries: entries}
}

// wantDir requires dir to be as it was when want was recorded, its access time
// included: the listings that dirState and wantDir make themselves do not move
// it, since "reading an object leaves its atime as it was" (the vfs.FS doc
// comment).
func (e *env) wantDir(what string, dir vfs.Handle, want dirState) {
	e.t.Helper()
	e.wantAttr(what+": the directory", dir, want.attr)
	got := e.entries(dir)
	for name, id := range want.entries {
		gotID, ok := got[name]
		if !ok {
			e.t.Errorf("%s: the directory no longer lists %q", what, name)
		} else if gotID != id {
			e.t.Errorf("%s: %q has file id %d, want %d", what, name, gotID, id)
		}
	}
	for name := range got {
		if _, ok := want.entries[name]; !ok {
			e.t.Errorf("%s: the directory now lists %q", what, name)
		}
	}
}

// wantSame requires got and want to be one handle, byte for byte.
func wantSame(t *testing.T, what string, got, want vfs.Handle) {
	t.Helper()
	if !bytes.Equal(got, want) {
		t.Errorf("%s: the handle is %x, want %x", what, got, want)
	}
}

// maker is one of the calls that make an object and take a vfs.SetAttr.
type maker struct {
	name string
	typ  vfs.FileType
	call func(e *env, c vfs.Caller, dir vfs.Handle, name string, sa vfs.SetAttr) (vfs.Handle, vfs.Attr, error)
}

// makers are Create, Mkdir and Symlink.
var makers = []maker{
	{"Create", vfs.TypeReg, func(e *env, c vfs.Caller, dir vfs.Handle, name string,
		sa vfs.SetAttr) (vfs.Handle, vfs.Attr, error) {
		return e.fs.Create(e.ctx, c, dir, name, sa, true)
	}},
	{"Mkdir", vfs.TypeDir, func(e *env, c vfs.Caller, dir vfs.Handle, name string,
		sa vfs.SetAttr) (vfs.Handle, vfs.Attr, error) {
		return e.fs.Mkdir(e.ctx, c, dir, name, sa)
	}},
	{"Symlink", vfs.TypeLnk, func(e *env, c vfs.Caller, dir vfs.Handle, name string,
		sa vfs.SetAttr) (vfs.Handle, vfs.Attr, error) {
		return e.fs.Symlink(e.ctx, c, dir, name, "target", sa)
	}},
}

// namedCall is one call in a list of calls that must all fail alike.
type namedCall struct {
	name string
	call func() error
}
