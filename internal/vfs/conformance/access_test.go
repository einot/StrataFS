package conformance

import (
	"fmt"
	"testing"

	"strata/internal/vfs"
)

// Group J: Access.
var accessTests = []conformanceTest{
	{"FileFollowsItsMode", testAccessOfAFile},
	{"DirectoryNeedsSearch", testAccessOfADirectory},
	{"ReadOnlyMountGrantsNoChange", testAccessOnAReadOnlyMount},
	{"Root", testAccessForRoot},
	{"SymbolicLink", testAccessOfALink},
	{"SymbolicLinkFollowsItsMode", testAccessOfASymlink},
}

// testAccessOfASymlink: Access of a symbolic link follows the link's own mode, as for
// a file: the owner's bits for the owner, else the group's, else the others'. Root
// reads and writes whatever the mode, and executes if one execute bit is set. A
// read-only mount grants the same but for what names a change. SetAttr gives the link
// its mode, since whether Symlink takes one is open.
//
// Source: the Access doc comment; ADR 0027 sections 1 and 4; ADR 0029 section 3.
func testAccessOfASymlink(t *testing.T, b backend) {
	const change = vfs.AccessModify | vfs.AccessExtend
	const all = vfs.AccessRead | change | vfs.AccessExecute
	cases := []struct {
		mode                       uint32
		owner, member, other, root uint32
	}{
		{0o700, all, 0, 0, all},
		{0o040, 0, vfs.AccessRead, 0, vfs.AccessRead | change},
		{0, 0, 0, 0, vfs.AccessRead | change},
	}
	e := newEnv(t, b)
	name := func(mode uint32) string { return fmt.Sprintf("link-%o", mode) }
	for _, tc := range cases {
		e.chmod(e.symlink(callerOwner, e.root(), name(tc.mode), "target"), tc.mode)
	}
	check := func(when string, withheld uint32) {
		t.Helper()
		for _, tc := range cases {
			h, _ := e.lookup(e.root(), name(tc.mode))
			for _, who := range []struct {
				name string
				c    vfs.Caller
				want uint32
			}{
				{"the owner", callerOwner, tc.owner},
				{"a member of the group", callerMember, tc.member},
				{"another", callerOther, tc.other},
				{"root", callerRoot, tc.root},
			} {
				what := fmt.Sprintf("%s, %s, a symbolic link of mode %#o (ADR 0029 section 3)", when, who.name, tc.mode)
				e.wantAccess(what, who.c, h, who.want&^withheld)
			}
		}
	}
	check("on a mount that takes changes", 0)
	e.close()
	e.openReadOnly()
	check("on a read-only mount", change)
}

// testAccessOfALink: "On any other object, a symbolic link included, AccessRead
// if c has read permission, AccessModify and AccessExtend if c has write
// permission and the mount takes changes, and AccessExecute if c has execute
// permission." A link made with no mode has 0o777, which gives them to everyone.
//
// Source: the Access doc comment, and the Create doc comment for the mode; ADR
// 0029 section 3.
func testAccessOfALink(t *testing.T, b backend) {
	callers := []vfs.Caller{callerOwner, callerMember, callerOther, callerRoot}
	e := newEnv(t, b)
	link := e.symlink(callerOwner, e.root(), "link", "target")
	for _, c := range callers {
		want := vfs.AccessRead | vfs.AccessModify | vfs.AccessExtend | vfs.AccessExecute
		e.wantAccess(fmt.Sprintf("uid %d, a symbolic link", c.UID), c, link, want)
	}
	e.close()
	e.openReadOnly()
	link, _ = e.lookup(e.root(), "link")
	for _, c := range callers {
		what := fmt.Sprintf("uid %d, a symbolic link on a read-only mount", c.UID)
		e.wantAccess(what, c, link, vfs.AccessRead|vfs.AccessExecute)
	}
}

const (
	// accessAll is every bit that ACCESS3 has.
	accessAll = vfs.AccessRead | vfs.AccessLookup | vfs.AccessModify | vfs.AccessExtend | vfs.AccessDelete |
		vfs.AccessExecute

	// accessChange is the bits that name a change.
	accessChange = vfs.AccessModify | vfs.AccessExtend | vfs.AccessDelete
)

// accessCase is one object's mode, one caller, and the bits to grant.
type accessCase struct {
	mode uint32
	c    vfs.Caller
	want uint32
}

// wantAccess requires Access to grant c exactly want of h, asked for the six bits
// at once, for each bit alone, for none, and for all 32 bits of a mask: "It
// grants each bit of want that this list grants, and no other".
func (e *env) wantAccess(what string, c vfs.Caller, h vfs.Handle, want uint32) {
	e.t.Helper()
	none, err := e.fs.Access(e.ctx, c, h, 0)
	e.must(what+": Access", err)
	if none != 0 {
		e.t.Errorf("%s: asked for nothing, Access grants %#x", what, none)
	}
	full, err := e.fs.Access(e.ctx, c, h, 0xFFFFFFFF)
	e.must(what+": Access", err)
	if full != want {
		e.t.Errorf("%s: asked for all 32 bits, Access grants %#x, want %#x", what, full, want)
	}
	got, err := e.fs.Access(e.ctx, c, h, accessAll)
	e.must(what+": Access", err)
	if got != want {
		e.t.Errorf("%s: Access grants %#x, want %#x", what, got, want)
	}
	for bit := vfs.AccessRead; bit <= vfs.AccessExecute; bit <<= 1 {
		got, err := e.fs.Access(e.ctx, c, h, bit)
		e.must(what+": Access", err)
		if got != want&bit {
			e.t.Errorf("%s: asked for %#x alone, Access grants %#x, want %#x", what, bit, got, want&bit)
		}
	}
}

// testAccessOfAFile: Access reports what the mode gives the caller, and neither
// the owner's right to write whatever the mode nor the read that execute
// permission gives.
//
// Source: ADR 0027 sections 1 and 3; ADR 0025 section 3.
func testAccessOfAFile(t *testing.T, b backend) {
	const write = vfs.AccessModify | vfs.AccessExtend
	cases := []accessCase{
		{0o400, callerOwner, vfs.AccessRead},
		{0o200, callerOwner, write},
		{0o100, callerOwner, vfs.AccessExecute},
		{0o000, callerOwner, 0},
		{0o600, callerOwner, vfs.AccessRead | write},
		{0o077, callerOwner, 0},
		{0o040, callerMember, vfs.AccessRead},
		{0o004, callerOther, vfs.AccessRead},
		{0o711, callerOther, vfs.AccessExecute},
		{0o770, callerOther, 0},
	}
	e := newEnv(t, b)
	h := e.create(callerOwner, e.root(), "file", 0o644)
	for _, tc := range cases {
		e.chmod(h, tc.mode)
		e.wantAccess(fmt.Sprintf("uid %d, a file of mode %#o", tc.c.UID, tc.mode), tc.c, h, tc.want)
	}
}

// testAccessOfADirectory: lookup needs search permission, and modify, extend and
// delete need both write and search permission.
//
// Source: ADR 0027 sections 1 and 5.
func testAccessOfADirectory(t *testing.T, b backend) {
	cases := []accessCase{
		{0o500, callerOwner, vfs.AccessRead | vfs.AccessLookup},
		{0o300, callerOwner, vfs.AccessLookup | accessChange},
		{0o700, callerOwner, vfs.AccessRead | vfs.AccessLookup | accessChange},
		{0o400, callerOwner, vfs.AccessRead},
		{0o200, callerOwner, 0},
		{0o600, callerOwner, vfs.AccessRead},
		{0o100, callerOwner, vfs.AccessLookup},
		{0o703, callerOther, vfs.AccessLookup | accessChange},
		{0o706, callerOther, vfs.AccessRead},
	}
	e := newEnv(t, b)
	h := e.mkdir(callerOwner, e.root(), "dir", 0o755)
	for _, tc := range cases {
		e.chmod(h, tc.mode)
		e.wantAccess(fmt.Sprintf("uid %d, a directory of mode %#o", tc.c.UID, tc.mode), tc.c, h, tc.want)
	}
}

// testAccessForRoot: "Root has every permission on a directory, whatever its
// mode. On any other object root has read and write permission, whatever the
// mode, and execute permission only if at least one of the mode's three execute
// bits is set."
//
// Source: the Access doc comment; ADR 0027 section 1.
func testAccessForRoot(t *testing.T, b backend) {
	const readWrite = vfs.AccessRead | vfs.AccessModify | vfs.AccessExtend
	e := newEnv(t, b)
	dir := e.mkdir(callerOwner, e.root(), "dir", 0o755)
	e.chmod(dir, 0)
	e.wantAccess("root, a directory of mode 0", callerRoot, dir, vfs.AccessRead|vfs.AccessLookup|accessChange)

	file := e.create(callerOwner, e.root(), "file", 0o644)
	cases := []accessCase{
		{0o000, callerRoot, readWrite},
		{0o666, callerRoot, readWrite},
		{0o100, callerRoot, readWrite | vfs.AccessExecute},
		{0o010, callerRoot, readWrite | vfs.AccessExecute},
		{0o001, callerRoot, readWrite | vfs.AccessExecute},
	}
	for _, tc := range cases {
		e.chmod(file, tc.mode)
		e.wantAccess(fmt.Sprintf("root, a file of mode %#o", tc.mode), tc.c, file, tc.want)
	}
}

// testAccessOnAReadOnlyMount: a read-only mount grants none of AccessModify,
// AccessExtend and AccessDelete, and goes on granting what changes nothing.
//
// Source: ADR 0011 section 4; ADR 0027 section 4.
func testAccessOnAReadOnlyMount(t *testing.T, b backend) {
	e := newEnv(t, b)
	e.create(callerOwner, e.root(), "file", 0o777)
	e.mkdir(callerOwner, e.root(), "dir", 0o777)
	e.close()
	e.openReadOnly()
	file, _ := e.lookup(e.root(), "file")
	dir, _ := e.lookup(e.root(), "dir")
	for _, c := range []vfs.Caller{callerOwner, callerOther, callerRoot} {
		who := fmt.Sprintf("uid %d on a read-only mount", c.UID)
		e.wantAccess(who+", a file of mode 0777", c, file, vfs.AccessRead|vfs.AccessExecute)
		e.wantAccess(who+", a directory of mode 0777", c, dir, vfs.AccessRead|vfs.AccessLookup)
	}
}
