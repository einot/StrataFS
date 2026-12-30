package conformance

import (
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
	{"SizeOfANewFile", testCreateGivesANewFileItsSize},
	{"SameCreateTwice", testSameCreateTwice},
	{"ReadOnlyFileIsWrittenByItsMaker", testReadOnlyFileIsWrittenByItsMaker},
	{"UncheckedCreateThatAnOpenRefuses", testUncheckedCreateThatAnOpenRefuses},
	{"UncheckedCreateNeedsOnlySearch", testUncheckedCreateNeedsOnlySearch},
	{"UncheckedCreateOfAnotherType", testUncheckedCreateOfAnotherType},
	{"NameThatExists", testCreationOfANameThatExists},
	{"Mode", testCreationMode},
}

// resized is what a file that holds data holds once it has this size.
func resized(data []byte, size uint64) []byte {
	out := make([]byte, size)
	copy(out, data)
	return out
}

// uncheckedAnswer says what a Create without excl does that finds the file with
// these attributes: whether it gives the file to c, and whether it applies size.
//
// With createJudgesTheFile the table of ADR 0077 section 2 decides, and a size is
// applied if the call passes. Without it, each caller gets the file, and the size
// is applied if a SetAttr by c could set it: by root, by the owner, or with write
// permission by the mode (ADR 0077 section 7; ADR 0061 section 10).
func uncheckedAnswer(caps capabilities, c vfs.Caller, file vfs.Attr, size *uint64) (isGiven, isSized bool) {
	isRoot, isOwner := c.UID == 0, c.UID == file.UID
	bits := file.Mode
	switch {
	case isOwner:
		bits >>= 6
	case c.GID == file.GID || slices.Contains(c.GIDs, file.GID):
		bits >>= 3
	}
	canRead, canWrite := isRoot || bits&0o4 != 0, isRoot || bits&0o2 != 0
	if !caps.createJudgesTheFile {
		return true, size != nil && (isOwner || canWrite)
	}
	switch {
	case canWrite:
		isGiven = true
	case size == nil:
		isGiven = isOwner || canRead
	default:
		isGiven = isOwner && *size == file.Size
	}
	return isGiven, isGiven && size != nil
}

// checkUnchecked makes a Create without excl of name in dir, which names the
// regular file h with these data, and requires the answer of uncheckedAnswer. A
// caller who gets the file gets its handle, and the attributes that GetAttr then
// reports. Of sa only the size is applied, if anything is, and the directory is as
// before. It returns what the file holds after the call.
func (e *env) checkUnchecked(c vfs.Caller, dir vfs.Handle, name string, sa vfs.SetAttr, h vfs.Handle,
	data []byte) []byte {
	e.t.Helper()
	before, want := e.dirState(dir), e.getAttr(h)
	isGiven, isSized := uncheckedAnswer(e.b.caps, c, want, sa.Size)
	ask := "no size"
	if sa.Size != nil {
		ask = fmt.Sprintf("size %d", *sa.Size)
	}
	what := fmt.Sprintf("Create without excl of %q, of mode %#o and %d bytes, by uid %d with %s", name, want.Mode,
		want.Size, c.UID, ask)

	got, a, err := e.fs.Create(e.ctx, c, dir, name, sa, false)
	now := e.getAttr(h)
	switch {
	case !isGiven:
		wantStatus(e.t, what, err, vfs.ErrAcces)
	case err != nil:
		e.t.Errorf("%s: %v, want the file and no error", what, err)
	default:
		wantSame(e.t, what, got, h)
		if d := attrDiff(a, now); d != "" {
			e.t.Errorf("%s returned other attributes than GetAttr after it: %s", what, d)
		}
	}
	if isSized {
		data = resized(data, *sa.Size)
		// Which times move is for the group Times. Here both are of one reading of the
		// clock, and none is one that sa asked for.
		want.Size, want.MTime, want.CTime = *sa.Size, now.CTime, now.CTime
	}
	e.wantAttr("after "+what, h, want)
	e.wantContents("after "+what, h, data)
	e.wantDir("after "+what, dir, before)
	return data
}

// testUncheckedCreateOfAnExistingFile: "If name names a regular file, Create with
// excl false opens that file. It returns the file's handle, and its attributes as
// GetAttr would report them after the call. If sa.Size is set, it gives the file
// that size as a SetAttr that sets only this size would. It applies nothing else
// of sa, and without a size it changes nothing." It "fails with ErrAcces and
// changes nothing if c may not have the file". A Create of an existing file moves
// "no time of its directory".
//
// A backend without createJudgesTheFile refuses nobody for the mode of the file,
// and does not report a size that it could not apply (ADR 0077 section 7).
//
// Source: the Create doc comment, the paragraph that begins "If name names a
// regular file", and the list after it; the vfs.FS doc comment, on times; ADR 0077
// sections 1, 2 and 7; ADR 0061 section 10.
func testUncheckedCreateOfAnExistingFile(t *testing.T, b backend) {
	e := newEnv(t, b)
	dir := e.mkdir(callerOwner, e.root(), "dir", 0o777)
	data := []byte("0123456789")
	every := vfs.SetAttr{Mode: ptr(uint32(0o600)), UID: ptr(uint32(2000)), GID: ptr(uint32(2000)),
		ATime: clientTime(chosenATime), MTime: clientTime(chosenMTime)}
	asked := []vfs.SetAttr{{}, every}
	for _, size := range []uint64{0, 2, 10, 100} {
		sa := every
		sa.Size = &size
		asked = append(asked, sa)
	}
	for _, mode := range []uint32{0o640, 0o444, 0o711, 0o602} {
		name := fmt.Sprintf("file-%o", mode)
		h := e.createWith(callerOwner, dir, name, mode, data)
		for _, c := range []vfs.Caller{callerOwner, callerMember, callerOther, callerRoot} {
			for _, sa := range asked {
				left := e.checkUnchecked(c, dir, name, sa, h, data)
				// The next call finds the file with its first content again.
				if len(left) > len(data) {
					e.setAttr(callerOwner, h, vfs.SetAttr{Size: ptr(uint64(len(data)))})
				}
				if sa.Size != nil {
					e.write(callerOwner, h, 0, data, vfs.Unstable)
				}
			}
		}
	}
}

// testCreateGivesANewFileItsSize: "a file that Create makes has it from the step
// that makes the file, with excl true or false, and its bytes are zeros". The call
// returns the attributes that GetAttr reports. The three times are "all equal to
// the server's clock at its making", but in a backend without createJudgesTheFile
// the size is a second change with a clock of its own, so they are not compared
// with each other there.
//
// Source: the Create doc comment; ADR 0077 sections 1 and 7; ADR 0061 section 10,
// the row on the times of a file that Create makes with a size.
func testCreateGivesANewFileItsSize(t *testing.T, b backend) {
	e := newEnv(t, b)
	dir := e.mkdir(callerOwner, e.root(), "dir", 0o777)
	for _, excl := range []bool{false, true} {
		for _, c := range []vfs.Caller{callerOwner, callerOther} {
			for _, mode := range []uint32{0o644, 0} {
				// The largest is longer than one chunk of bucketfs here.
				for _, size := range []uint64{0, 10, 70000} {
					name := fmt.Sprintf("excl-%v-uid-%d-mode-%o-size-%d", excl, c.UID, mode, size)
					what := "Create of " + name
					h, a, err := e.fs.Create(e.ctx, c, dir, name, vfs.SetAttr{Mode: &mode, Size: &size}, excl)
					if err != nil {
						t.Errorf("%s: %v, want no error", what, err)
						continue
					}
					if a.Type != vfs.TypeReg || a.Mode != mode || a.UID != c.UID || a.GID != c.GID || a.Size != size {
						t.Errorf("%s made type %d, mode %#o, owner %d:%d and size %d, want type %d, mode %#o, owner %d:%d and size %d",
							what, a.Type, a.Mode, a.UID, a.GID, a.Size, vfs.TypeReg, mode, c.UID, c.GID, size)
					}
					if b.caps.createJudgesTheFile && (!a.ATime.Equal(a.CTime) || !a.MTime.Equal(a.CTime)) {
						t.Errorf("%s: atime %v, mtime %v and ctime %v are not equal", what, a.ATime, a.MTime, a.CTime)
					}
					e.wantAttr(what+": GetAttr against what the call returned", h, a)
					e.wantContents(what, h, make([]byte, size))
				}
			}
		}
	}
}

// testSameCreateTwice: a client sends a call again if the answer is lost, and the
// second call finds the file of the first. "The owner needs none for the size that
// the file has, since the call can be the one that made the file, sent again." So
// the caller who made the file gets it, whatever its mode. For another caller the
// table of ADR 0077 section 2 decides: of these calls only that with the mode 0444
// and no size passes. Root passes always.
//
// Source: the Create doc comment; ADR 0077 section 2 and section 9, item 3.
func testSameCreateTwice(t *testing.T, b backend) {
	e := newEnv(t, b)
	dir := e.mkdir(callerOwner, e.root(), "dir", 0o777)
	for _, mode := range []uint32{0o444, 0o200, 0} {
		for _, isSized := range []bool{false, true} {
			sa := vfs.SetAttr{Mode: &mode}
			if isSized {
				sa.Size = ptr(uint64(0))
			}
			name := fmt.Sprintf("mode-%o-sized-%v", mode, isSized)
			first, _, err := e.fs.Create(e.ctx, callerOwner, dir, name, sa, false)
			e.must("the first Create of "+name, err)
			for _, again := range []struct {
				c        vfs.Caller
				isPassed bool
			}{
				{callerOwner, true},
				{callerOther, mode == 0o444 && !isSized || !b.caps.createJudgesTheFile},
				{callerRoot, true},
			} {
				what := fmt.Sprintf("the same Create of %s again, by uid %d", name, again.c.UID)
				h, _, err := e.fs.Create(e.ctx, again.c, dir, name, sa, false)
				if !again.isPassed {
					wantStatus(t, what, err, vfs.ErrAcces)
				} else if err != nil {
					t.Errorf("%s: %v, want the file and no error", what, err)
				} else {
					wantSame(t, what, h, first)
				}
				e.wantContents("after "+what, first, nil)
			}
		}
	}
}

// testReadOnlyFileIsWrittenByItsMaker: a program may make a file with the mode
// 0444 and write it through the same open. The Write passes, since its caller owns
// the file.
//
// Source: ADR 0077 section 2, "Why the owner passes at line 4", and section 9, item
// 4; ADR 0025 section 1.
func testReadOnlyFileIsWrittenByItsMaker(t *testing.T, b backend) {
	e := newEnv(t, b)
	dir := e.mkdir(callerOwner, e.root(), "dir", 0o777)
	data := []byte("0123456789")
	for _, c := range []vfs.Caller{callerOwner, callerOther} {
		name := fmt.Sprintf("read-only-%d", c.UID)
		sa := vfs.SetAttr{Mode: ptr(uint32(0o444)), Size: ptr(uint64(0))}
		h, _, err := e.fs.Create(e.ctx, c, dir, name, sa, false)
		e.must("Create of "+name, err)
		if err := writeAll(e.ctx, e.fs, c, h, 0, data, vfs.Unstable); err != nil {
			t.Errorf("by the caller who made %s: %v, want no error", name, err)
			continue
		}
		e.wantContents("after the Write to "+name, h, data)
	}
}

// testUncheckedCreateThatAnOpenRefuses: "For another size the owner needs it too,
// unlike in SetAttr." and "If sa.Size is not set, c needs read or write
// permission, or must own the file." So the owner cannot empty a read-only file
// this way, and execute permission alone gives nobody the file.
//
// Source: the Create doc comment; ADR 0077 section 2; issue #162.
func testUncheckedCreateThatAnOpenRefuses(t *testing.T, b backend) {
	if !b.caps.createJudgesTheFile {
		t.Skipf("%s declares that the mode of the file refuses nobody", b.name)
	}
	e := newEnv(t, b)
	dir := e.mkdir(callerOwner, e.root(), "dir", 0o777)
	data := []byte("0123456789")
	readOnly := e.createWith(callerOwner, dir, "read-only", 0o444, data)
	execute := e.createWith(callerOwner, dir, "execute", 0o711, data)
	before := e.dirState(dir)
	for _, tc := range []struct {
		what string
		c    vfs.Caller
		name string
		h    vfs.Handle
		sa   vfs.SetAttr
	}{
		{"the owner empties a read-only file", callerOwner, "read-only", readOnly, vfs.SetAttr{Size: ptr(uint64(0))}},
		{"another opens a file that it may only execute", callerOther, "execute", execute, vfs.SetAttr{}},
	} {
		attr := e.getAttr(tc.h)
		_, _, err := e.fs.Create(e.ctx, tc.c, dir, tc.name, tc.sa, false)
		wantStatus(t, tc.what, err, vfs.ErrAcces)
		e.wantAttr(tc.what+": after the refusal", tc.h, attr)
		e.wantContents(tc.what+": after the refusal", tc.h, data)
		e.wantDir(tc.what+": after the refusal", dir, before)
	}
}

// testUncheckedCreateNeedsOnlySearch: "A Create with excl false of a name that
// exists needs only search permission on dir, and fails with ErrAcces without it,
// before it says what name names". A new name needs write permission too.
//
// Source: the Create doc comment; ADR 0077 section 4.
func testUncheckedCreateNeedsOnlySearch(t *testing.T, b backend) {
	if !b.caps.createJudgesTheFile {
		t.Skipf("%s declares that a Create of a name that exists needs write permission on the directory", b.name)
	}
	e := newEnv(t, b)
	data := []byte("0123456789")

	search := e.mkdir(callerOwner, e.root(), "search", 0o711)
	h := e.createWith(callerOwner, search, "file", 0o666, data)
	left := e.checkUnchecked(callerOther, search, "file", vfs.SetAttr{}, h, data)
	left = e.checkUnchecked(callerOther, search, "file", vfs.SetAttr{Size: ptr(uint64(4))}, h, left)
	before := e.dirState(search)
	_, _, err := e.fs.Create(e.ctx, callerOther, search, "new", vfs.SetAttr{}, false)
	wantStatus(t, "Create of a new name with search permission alone", err, vfs.ErrAcces)
	e.wantAbsent(search, "new")
	e.wantDir("after the refused Create of a new name", search, before)
	e.wantContents("after the refused Create of a new name", h, left)

	closed := e.mkdir(callerOwner, e.root(), "closed", 0o706)
	e.createWith(callerOwner, closed, "file", 0o666, data)
	e.symlink(callerOwner, closed, "link", "target")
	before = e.dirState(closed)
	for _, name := range []string{"file", "link", "new"} {
		what := fmt.Sprintf("Create of %q without search permission", name)
		_, _, err := e.fs.Create(e.ctx, callerOther, closed, name, vfs.SetAttr{}, false)
		wantStatus(t, what, err, vfs.ErrAcces)
		e.wantDir("after "+what, closed, before)
	}
}

// testUncheckedCreateOfAnotherType: "If name names an object that is not a regular
// file, a symbolic link included, Create with excl false fails with ErrExist and
// changes nothing, whatever sa holds". A backend without createJudgesTheFile gives
// the link itself, drops the size, and refuses only a directory.
//
// Source: the Create doc comment; ADR 0077 sections 5 and 7; ADR 0061 section 10.
func testUncheckedCreateOfAnotherType(t *testing.T, b backend) {
	e := newEnv(t, b)
	root := e.root()
	dir := e.mkdir(callerOwner, root, "dir", 0o755)
	e.create(callerOwner, dir, "inside", 0o644)
	link := e.symlink(callerOwner, root, "link", "old")
	before, inside := e.dirState(root), e.dirState(dir)
	for _, obj := range []struct {
		name    string
		h       vfs.Handle
		isGiven bool
	}{
		{"dir", dir, false},
		{"link", link, !b.caps.createJudgesTheFile},
	} {
		attr := e.getAttr(obj.h)
		for _, c := range []vfs.Caller{callerOwner, callerRoot} {
			for i, sa := range []vfs.SetAttr{{}, {Size: ptr(uint64(0))}, {Mode: ptr(uint32(0o600)), Size: ptr(uint64(10))}} {
				what := fmt.Sprintf("Create %d without excl of %q by uid %d", i, obj.name, c.UID)
				h, a, err := e.fs.Create(e.ctx, c, root, obj.name, sa, false)
				if !obj.isGiven {
					wantStatus(t, what, err, vfs.ErrExist)
				} else if err != nil {
					t.Errorf("%s: %v, want the object itself and no error", what, err)
				} else {
					wantSame(t, what, h, obj.h)
					if d := attrDiff(a, attr); d != "" {
						t.Errorf("%s returned other attributes than the object's: %s", what, d)
					}
				}
				e.wantAttr("after "+what, obj.h, attr)
				e.wantDir("after "+what, root, before)
			}
		}
	}
	e.wantDir("after the Creates, \"dir\"", dir, inside)
	target, err := e.fs.ReadLink(e.ctx, link)
	e.must("ReadLink", err)
	if target != "old" {
		t.Errorf("after the Creates the link's target is %q, want %q", target, "old")
	}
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

	// Without excl a call can also find the file. Then it moves none of the file's times.
	const ref = " (ADR 0031 section 6)"
	sa := vfs.SetAttr{ATime: vfs.SetTime{How: 3, Time: chosenATime}, MTime: vfs.SetTime{How: 7, Time: chosenMTime}}
	h, a, err := e.fs.Create(e.ctx, callerOwner, e.root(), "unchecked", sa, false)
	if err != nil {
		t.Errorf("Create without excl of a new name, with times out of range%s: %v, want no error", ref, err)
	} else {
		if !a.ATime.Equal(a.CTime) || !a.MTime.Equal(a.CTime) {
			t.Errorf("Create without excl of a new name: atime %v, mtime %v and ctime %v are not equal%s", a.ATime, a.MTime,
				a.CTime, ref)
		}
		e.wantAttr("Create without excl of a new name: GetAttr against what the call returned"+ref, h, a)
	}

	// Its atime and its mtime differ from each other and from the server's clock.
	existing := e.create(callerOwner, e.root(), "existing", 0o644)
	before := e.setAttr(callerOwner, existing, vfs.SetAttr{ATime: clientTime(chosenMTime), MTime: clientTime(chosenATime)})
	const again = "Create without excl of a file that exists, with times out of range" + ref
	h, a, err = e.fs.Create(e.ctx, callerOwner, e.root(), "existing", sa, false)
	if err != nil {
		t.Errorf("%s: %v, want no error", again, err)
	} else {
		wantSame(t, again, h, existing)
		if d := attrDiff(a, before); d != "" {
			t.Errorf("%s returned other attributes than the file had: %s", again, d)
		}
	}
	e.wantAttr("after "+again, existing, before)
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
