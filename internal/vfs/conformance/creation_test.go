package conformance

import (
	"fmt"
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
}

// testUncheckedCreateOfAnExistingFile: Create serves "UNCHECKED creation, with
// excl false", which succeeds with the file that the name already names. The
// call makes no object, so the file keeps its contents, mode and owner, whoever
// asks, and the verifier that CreateExclusive gave it, since "No other call
// clears it". What a size that Create accepts does to the file is not tested.
//
// Source: the Create and CreateExclusive doc comments; ADR 0041 section 3, "an
// UNCHECKED or GUARDED Create of the name, which returns the file unchanged or
// refuses"; ADR 0028 section 2, "A call that makes nothing".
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
	}{{"file", file}, {"exclusive", exclusive}}

	before := e.dirState(root)
	for _, obj := range objects {
		attr := e.getAttr(obj.h)
		for _, c := range []vfs.Caller{callerOwner, callerOther} {
			what := fmt.Sprintf("Create of %q, which exists, without excl, by uid %d", obj.name, c.UID)
			h, a, err := e.fs.Create(e.ctx, c, root, obj.name, vfs.SetAttr{}, false)
			if err != nil {
				t.Errorf("%s: %v, want no error", what, err)
				continue
			}
			wantSame(t, what, h, obj.h)
			if d := attrDiff(a, attr); d != "" {
				t.Errorf("%s returned other attributes than the file's: %s", what, d)
			}
			e.wantAttr("after "+what, obj.h, attr)
			e.wantDir("after "+what, root, before)
		}
	}
	e.wantContents("after the Creates", file, data)
	e.wantMatch("after the Creates", root, "exclusive", verfA, exclusive)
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
	e := newEnv(t, b)
	root := e.root()
	for _, mode := range []uint32{0o700, 0o705, 0o702, 0o701} {
		dir := e.mkdir(callerOwner, root, fmt.Sprintf("dir-%o", mode), mode)
		before := e.dirState(dir)
		for _, m := range makers {
			what := fmt.Sprintf("%s by another user in a directory of mode %#o", m.name, mode)
			_, _, err := m.call(e, callerOther, dir, "new", vfs.SetAttr{})
			wantStatus(t, what, err, vfs.ErrAcces)
			e.wantDir("after "+what, dir, before)
		}
	}
	dir := e.mkdir(callerOwner, root, "dir-703", 0o703)
	for _, m := range makers {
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
