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
	namespaceDurableOnReturn bool         // section 10 row 1: Create, Mkdir, Symlink, Remove, Rmdir, Rename
	readDirByName            bool         // section 10 row 2
	readDirVerifier          verifierKind // section 10 row 3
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
// smallMax one that is meant to need several calls. The contract does not say
// whether max counts bytes or entries, so no test depends on how many entries
// one call returns.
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

// newEnv creates an empty filesystem in a directory of the test's own and opens
// it for writing.
func newEnv(t *testing.T, b backend) *env {
	t.Helper()
	e := &env{t: t, b: b, ctx: context.Background(), dir: t.TempDir()}
	e.openWritable()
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

// write writes all of data at off, in as many calls as the FS needs.
func (e *env) write(c vfs.Caller, h vfs.Handle, off uint64, data []byte, how vfs.Stability) {
	e.t.Helper()
	for len(data) > 0 {
		n, _, err := e.fs.Write(e.ctx, c, h, off, data, how)
		e.must("Write", err)
		if n == 0 || int(n) > len(data) {
			e.t.Fatalf("Write of %d bytes returned %d with no error", len(data), n)
		}
		off += uint64(n)
		data = data[n:]
	}
}

// read returns the bytes of h from off, n of them or fewer if the file ends.
func (e *env) read(c vfs.Caller, h vfs.Handle, off uint64, n int) []byte {
	e.t.Helper()
	var got []byte
	for len(got) < n {
		data, eof, err := e.fs.Read(e.ctx, c, h, off+uint64(len(got)), uint32(n-len(got)))
		e.must("Read", err)
		got = append(got, data...)
		if eof {
			break
		}
		if len(data) == 0 {
			e.t.Fatalf("Read at offset %d returned no bytes and no eof", off+uint64(len(got)))
		}
	}
	return got
}

// wantContents requires h to hold exactly want.
func (e *env) wantContents(what string, h vfs.Handle, want []byte) {
	e.t.Helper()
	if size := e.getAttr(h).Size; size != uint64(len(want)) {
		e.t.Errorf("%s: size is %d, want %d", what, size, len(want))
	}
	got := e.read(callerRoot, h, 0, len(want)+1)
	if !bytes.Equal(got, want) {
		e.t.Errorf("%s: read %d bytes that differ from the %d bytes wanted", what, len(got), len(want))
	}
}

// commit makes every earlier change durable, which must succeed.
func (e *env) commit() {
	e.t.Helper()
	e.must("Commit", e.fs.Commit(e.ctx, e.root(), 0, 0))
}

// readDirFrom lists dir from cookie to its end, following the cookies, and
// returns the entries in the order they came with the last verifier.
func (e *env) readDirFrom(c vfs.Caller, dir vfs.Handle, cookie uint64, verf [8]byte, limit uint32,
	plus bool) ([]vfs.DirEntry, [8]byte) {
	e.t.Helper()
	const maxCalls = 10000
	var all []vfs.DirEntry
	for range maxCalls {
		entries, eof, outVerf, err := e.fs.ReadDir(e.ctx, c, dir, cookie, verf, limit, plus)
		e.must(fmt.Sprintf("ReadDir from cookie %d", cookie), err)
		all = append(all, entries...)
		verf = outVerf
		if eof {
			return all, verf
		}
		if len(entries) == 0 {
			e.t.Fatalf("ReadDir from cookie %d with max %d returned no entries and no eof", cookie, limit)
		}
		cookie = entries[len(entries)-1].Cookie
	}
	e.t.Fatalf("ReadDir did not reach eof in %d calls", maxCalls)
	return nil, verf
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

// dirState records dir's entries, and then its attributes, so that a listing
// that moves the access time does not show as a change.
func (e *env) dirState(dir vfs.Handle) dirState {
	e.t.Helper()
	entries := e.entries(dir)
	return dirState{attr: e.getAttr(dir), entries: entries}
}

// wantDir requires dir to be as it was when want was recorded.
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
