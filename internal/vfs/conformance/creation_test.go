package conformance

import (
	"errors"
	"fmt"
	"slices"
	"testing"

	"strata/internal/vfs"
)

// Group F: Create, Mkdir and Symlink.
var creationTests = []conformanceTest{
	{"OwnerAndGroup", testCreationOwnerAndGroup},
	{"AppliesNoTime", testCreationAppliesNoTime},
	{"NeedsWriteAndSearch", testCreationNeedsWriteAndSearch},
	{"GuardedCreateOfAnExistingName", testGuardedCreateOfAnExistingName},
	{"UncheckedCreateOfAnExistingFile", testUncheckedCreateOfAnExistingFile},
	{"NameThatExists", testCreationOfANameThatExists},
	{"Mode", testCreationMode},
}

// testUncheckedCreateOfAnExistingFile: "If name names a regular file, Create with
// excl false either refuses the call or returns the file's handle and its
// attributes as GetAttr would report them. Either way it applies nothing of sa
// and changes nothing", and "A call that it refuses does not fail with
// ErrExist". So the file also keeps the verifier that CreateExclusive gave it,
// since "No other call clears it".
//
// Which permission the call needs is open, so each caller may be refused or
// answered, and the test takes either.
//
// Source: the Create doc comment, the paragraph that begins "If name names a
// regular file"; the CreateExclusive doc comment; ADR 0041 section 3; RFC 1813
// section 3.3.8.
func testUncheckedCreateOfAnExistingFile(t *testing.T, b backend) {
	e := newEnv(t, b)
	root := e.root()
	e.chmod(root, 0o777)
	data := []byte("0123456789")
	file := e.createWith(callerOwner, root, "file", 0o640, data)
	exclusive, _ := e.createExclusive(callerOwner, root, "exclusive", verfA)
	objects := []struct {
		name string
		h    vfs.Handle
		data []byte
	}{{"file", file, data}, {"exclusive", exclusive, nil}}
	asked := []struct {
		name string
		sa   vfs.SetAttr
	}{{"nothing", vfs.SetAttr{}}}
	for _, size := range []uint64{0, 2, 100} {
		sa := vfs.SetAttr{Mode: ptr(uint32(0o600)), UID: ptr(uint32(2000)), GID: ptr(uint32(2000)), Size: &size}
		sa.ATime = clientTime(chosenATime)
		sa.MTime = clientTime(chosenMTime)
		asked = append(asked, struct {
			name string
			sa   vfs.SetAttr
		}{fmt.Sprintf("every attribute and size %d", size), sa})
	}

	before := e.dirState(root)
	for _, obj := range objects {
		attr := e.getAttr(obj.h)
		for _, c := range []vfs.Caller{callerOwner, callerOther, callerRoot} {
			for _, ask := range asked {
				what := fmt.Sprintf("Create of %q, which exists, without excl, by uid %d, asking for %s", obj.name, c.UID,
					ask.name)
				h, a, err := e.fs.Create(e.ctx, c, root, obj.name, ask.sa, false)
				if errors.Is(err, vfs.ErrExist) {
					t.Errorf("%s: %v, and an unchecked Create must not fail with ErrExist", what, err)
				}
				if err == nil {
					wantSame(t, what, h, obj.h)
					if d := attrDiff(a, attr); d != "" {
						t.Errorf("%s returned other attributes than the file's: %s", what, d)
					}
				}
				e.wantAttr("after "+what, obj.h, attr)
				e.wantContents("after "+what, obj.h, obj.data)
				e.wantDir("after "+what, root, before)
			}
		}
	}
	e.wantMatch("after the Creates", root, "exclusive", verfA, exclusive)
}

// testCreationOfANameThatExists: "If name names an object, whatever its type,
// Create with excl true, Mkdir and Symlink fail with ErrExist, unless they refuse
// the call for another reason first", and change nothing.
//
// Source: the Create doc comment; RFC 1813 section 3.3.8, of GUARDED.
func testCreationOfANameThatExists(t *testing.T, b backend) {
	e := newEnv(t, b)
	root := e.root()
	data := []byte("data")
	file := e.createWith(callerOwner, root, "file", 0o644, data)
	dir := e.mkdir(callerOwner, root, "dir", 0o755)
	link := e.symlink(callerOwner, root, "link", "old")
	objects := []struct {
		name string
		h    vfs.Handle
	}{{"file", file}, {"dir", dir}, {"link", link}}

	before := e.dirState(root)
	dirBefore := e.dirState(dir)
	for _, obj := range objects {
		attr := e.getAttr(obj.h)
		for _, m := range makers {
			what := fmt.Sprintf("%s of %q, which exists", m.name, obj.name)
			_, _, err := m.call(e, callerOwner, root, obj.name, vfs.SetAttr{})
			wantStatus(t, what, err, vfs.ErrExist)
			e.wantAttr("after "+what, obj.h, attr)
			e.wantDir("after "+what, root, before)
		}
	}
	e.wantContents("after the refused calls", file, data)
	e.wantDir("after the refused calls, \"dir\"", dir, dirBefore)
	target, err := e.fs.ReadLink(e.ctx, link)
	e.must("ReadLink", err)
	if target != "old" {
		t.Errorf("after the refused calls the link's target is %q, want %q", target, "old")
	}
}

// testCreationMode: "A regular file or a directory that a call makes has the mode
// sa.Mode sets, of which only the bits in 0o7777 are kept. If sa sets no mode, a
// regular file gets 0o644, a directory 0o755 and a symbolic link 0o777". And
// CreateExclusive makes the file that Create would make given an empty SetAttr.
// The parent has no set-group-ID bit, whose effect is open, as is whether a
// symbolic link takes a mode asked for.
//
// Source: the Create and CreateExclusive doc comments; ADR 0041 section 2.
func testCreationMode(t *testing.T, b backend) {
	e := newEnv(t, b)
	dir := e.mkdir(callerOwner, e.root(), "parent", 0o755)
	want := func(what string, h vfs.Handle, a vfs.Attr, err error, mode uint32) {
		t.Helper()
		e.must(what, err)
		if a.Mode != mode {
			t.Errorf("%s made an object of mode %#o, want %#o", what, a.Mode, mode)
		}
		if got := e.getAttr(h).Mode; got != mode {
			t.Errorf("after %s, GetAttr reports mode %#o, want %#o", what, got, mode)
		}
	}
	for _, m := range makers {
		if m.typ != vfs.TypeLnk {
			for _, mode := range []uint32{0, 0o640, 0o4755, 0o7777, 0o100644} {
				sa := vfs.SetAttr{Mode: ptr(mode)}
				h, a, err := m.call(e, callerOwner, dir, fmt.Sprintf("%s-%o", m.name, mode), sa)
				want(fmt.Sprintf("%s with mode %#o", m.name, mode), h, a, err, mode&0o7777)
			}
		}
		none := uint32(0o644)
		switch m.typ {
		case vfs.TypeDir:
			none = 0o755
		case vfs.TypeLnk:
			none = 0o777
		}
		h, a, err := m.call(e, callerOwner, dir, m.name+"-none", vfs.SetAttr{})
		want(m.name+" with no mode", h, a, err, none)
	}
	h, a, err := e.fs.CreateExclusive(e.ctx, callerOwner, dir, "exclusive", verfA)
	want("CreateExclusive", h, a, err, 0o644)
}

// testCreationOwnerAndGroup: "The object a call makes has the owner sa sets if c
// may give it that owner, and otherwise c.UID; it has the group sa sets if c may
// give it that group, and otherwise c.GID." The calls "do not fail for it". Root
// may give any, and a member of a group may give that group.
//
// Source: the Create doc comment; ADR 0028 sections 1, 4 and 5.
func testCreationOwnerAndGroup(t *testing.T, b backend) {
	uid := func(v uint32) vfs.SetAttr { return vfs.SetAttr{UID: &v} }
	gid := func(v uint32) vfs.SetAttr { return vfs.SetAttr{GID: &v} }
	both := func(u, g uint32) vfs.SetAttr { return vfs.SetAttr{UID: &u, GID: &g} }
	cases := []struct {
		name     string
		c        vfs.Caller
		sa       vfs.SetAttr
		uid, gid uint32
	}{
		{"root asks for an owner and a group", callerRoot, both(2000, 3000), 2000, 3000},
		{"another asks for another owner", callerOther, uid(1000), 2000, 2000},
		{"another asks for a group it is not in", callerOther, gid(1000), 2000, 2000},
		{"a member asks for its group", callerMember, gid(1000), 3000, 1000},
		{"a member asks for another owner and its group", callerMember, both(1000, 1000), 3000, 1000},
		{"a member asks for a group it is not in", callerMember, gid(2000), 3000, 3000},
		{"root asks for neither", callerRoot, vfs.SetAttr{}, 0, 0},
		{"another asks for neither", callerOther, vfs.SetAttr{}, 2000, 2000},
		{"a member asks for neither", callerMember, vfs.SetAttr{}, 3000, 3000},
	}
	e := newEnv(t, b)
	root := e.root()
	e.chmod(root, 0o777)
	for _, m := range makers {
		for i, tc := range cases {
			what := fmt.Sprintf("%s, where %s", m.name, tc.name)
			h, a, err := m.call(e, tc.c, root, fmt.Sprintf("%s-%d", m.name, i), tc.sa)
			if err != nil {
				t.Errorf("%s: %v, want no error", what, err)
				continue
			}
			if a.Type != m.typ {
				t.Errorf("%s: made type %d, want %d", what, a.Type, m.typ)
			}
			if a.UID != tc.uid || a.GID != tc.gid {
				t.Errorf("%s: the object is owned by %d:%d, want %d:%d", what, a.UID, a.GID, tc.uid, tc.gid)
			}
			e.wantAttr(what+": GetAttr against what the call returned", h, a)
		}
	}
}

// testCreationAppliesNoTime: "Create, Mkdir and Symlink do not apply sa.ATime or
// sa.MTime, and do not fail for anything either holds: the object a call makes
// has an access, modification and change time all equal".
//
// Source: the Create doc comment; ADR 0031 section 6.
func testCreationAppliesNoTime(t *testing.T, b backend) {
	cases := []struct {
		name string
		sa   vfs.SetAttr
	}{
		{"client times", vfs.SetAttr{ATime: clientTime(chosenATime), MTime: clientTime(chosenMTime)}},
		{"times out of range", vfs.SetAttr{ATime: vfs.SetTime{How: 3}, MTime: vfs.SetTime{How: 7}}},
		{"no times", vfs.SetAttr{}},
	}
	e := newEnv(t, b)
	for _, m := range makers {
		for i, tc := range cases {
			what := m.name + " with " + tc.name
			h, a, err := m.call(e, callerOwner, e.root(), fmt.Sprintf("%s-%d", m.name, i), tc.sa)
			if err != nil {
				t.Errorf("%s: %v, want no error", what, err)
				continue
			}
			if !a.ATime.Equal(a.CTime) || !a.MTime.Equal(a.CTime) {
				t.Errorf("%s: atime %v, mtime %v and ctime %v are not equal", what, a.ATime, a.MTime, a.CTime)
			}
			if a.ATime.Equal(chosenATime) || a.MTime.Equal(chosenMTime) {
				t.Errorf("%s: a time asked for was applied: atime %v, mtime %v", what, a.ATime, a.MTime)
			}
			e.wantAttr(what+": GetAttr against what the call returned", h, a)
		}
	}
}

// testCreationNeedsWriteAndSearch: "A call that would make an object fails if c
// may not add name to dir", which needs write and search permission.
//
// Source: the Create doc comment; ADR 0027 section 1 (adding an entry needs
// both); ADR 0028 section 3 (the refusal is ErrAcces).
func testCreationNeedsWriteAndSearch(t *testing.T, b backend) {
	unchecked := maker{"Create without excl", vfs.TypeReg, func(e *env, c vfs.Caller, dir vfs.Handle, name string,
		sa vfs.SetAttr) (vfs.Handle, vfs.Attr, error) {
		return e.fs.Create(e.ctx, c, dir, name, sa, false)
	}}
	all := slices.Concat(makers, []maker{unchecked})
	e := newEnv(t, b)
	root := e.root()
	for _, mode := range []uint32{0o700, 0o705, 0o702, 0o701} {
		dir := e.mkdir(callerOwner, root, fmt.Sprintf("dir-%o", mode), mode)
		before := e.dirState(dir)
		for _, m := range all {
			what := fmt.Sprintf("%s by another user in a directory of mode %#o", m.name, mode)
			_, _, err := m.call(e, callerOther, dir, "new", vfs.SetAttr{})
			wantStatus(t, what, err, vfs.ErrAcces)
			e.wantDir("after "+what, dir, before)
		}
	}
	dir := e.mkdir(callerOwner, root, "dir-703", 0o703)
	for _, m := range all {
		_, _, err := m.call(e, callerOther, dir, "new-"+m.name, vfs.SetAttr{})
		e.must(m.name+" by another user with write and search permission", err)
	}
}

// testGuardedCreateOfAnExistingName: Create serves "GUARDED creation, with excl
// true", which fails on a name that exists.
//
// Source: the Create doc comment; RFC 1813 section 3.3.8.
func testGuardedCreateOfAnExistingName(t *testing.T, b backend) {
	e := newEnv(t, b)
	root := e.root()
	data := []byte("data")
	h := e.createWith(callerOwner, root, "file", 0o644, data)
	before := e.dirState(root)
	fileBefore := e.getAttr(h)
	_, _, err := e.fs.Create(e.ctx, callerOwner, root, "file", vfs.SetAttr{Mode: ptr(uint32(0o600))}, true)
	wantStatus(t, "Create with excl of a name that exists", err, vfs.ErrExist)
	e.wantDir("after the refused Create", root, before)
	e.wantAttr("after the refused Create: the file", h, fileBefore)
	e.wantContents("after the refused Create", h, data)
}
