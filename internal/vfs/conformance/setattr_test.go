package conformance

import (
	"fmt"
	"math"
	"testing"
	"time"

	"strata/internal/vfs"
)

// Group C: SetAttr.
var setAttrTests = []conformanceTest{
	{"AllOrNone", testSetAttrAllOrNone},
	{"SizeIsForARegularFile", testSetAttrSizeIsForARegularFile},
	{"Times", testSetAttrTimes},
	{"TimeOutOfRange", testSetAttrTimeOutOfRange},
	{"WhoMaySetTimes", testWhoMaySetTimes},
	{"Guard", testSetAttrGuard},
	{"GuardComesAfterEveryOtherRefusal", testGuardComesLast},
	{"GuardAlone", testGuardAlone},
	{"CreationRefusesAGuard", testCreationRefusesAGuard},
	{"ModeKeepsOnlyThePermissionBits", testSetAttrModeKeepsOnlyThePermissionBits},
}

// chosenATime and chosenMTime are times that no clock gives a test by chance.
var (
	chosenATime = time.Unix(1000000000, 123456789)
	chosenMTime = time.Unix(1100000000, 987654321)
)

// testSetAttrAllOrNone: "SetAttr applies every attribute sa sets or none of
// them", and "given an owner or group that c may not set, it fails and applies
// none of sa".
//
// Source: the SetAttr and Create doc comments; ADR 0024 section 2.
func testSetAttrAllOrNone(t *testing.T, b backend) {
	e := newEnv(t, b)
	h := e.createWith(callerOwner, e.root(), "file", 0o644, []byte("0123456789"))
	before := e.getAttr(h)
	cases := []struct {
		name string
		sa   vfs.SetAttr
	}{
		{"a mode and another owner", vfs.SetAttr{Mode: ptr(uint32(0o600)), UID: ptr(uint32(2000))}},
		{"a mode and a group it is not in", vfs.SetAttr{Mode: ptr(uint32(0o600)), GID: ptr(uint32(2000))}},
		{"a size and another owner", vfs.SetAttr{Size: ptr(uint64(0)), UID: ptr(uint32(2000))}},
	}
	for _, tc := range cases {
		what := "the owner's SetAttr of " + tc.name
		if _, err := e.fs.SetAttr(e.ctx, callerOwner, h, tc.sa); err == nil {
			t.Errorf("%s returned nil, want an error", what)
		}
		e.wantAttr("after "+what, h, before)
	}
	e.wantContents("after the refused calls", h, []byte("0123456789"))
}

// testSetAttrModeKeepsOnlyThePermissionBits: "Of the mode that sa.Mode sets, only
// the bits in 0o7777 are kept, and a call is not refused for the others."
//
// Source: the SetAttr doc comment; ADR 0069 section 7 and section 12, test 1.
func testSetAttrModeKeepsOnlyThePermissionBits(t *testing.T, b backend) {
	e := newEnv(t, b)
	h := e.create(callerOwner, e.root(), "file", 0o600)
	a := e.setAttr(callerOwner, h, vfs.SetAttr{Mode: ptr(uint32(0o100644))})
	if a.Mode != 0o644 {
		t.Errorf("SetAttr of mode 0100644 returned mode %#o, want 0644", a.Mode)
	}
	if got := e.getAttr(h).Mode; got != 0o644 {
		t.Errorf("after SetAttr of mode 0100644, GetAttr shows mode %#o, want 0644", got)
	}
}

// testSetAttrSizeIsForARegularFile: "Given a directory it fails with ErrIsDir,
// and given any other object, a symbolic link included, with ErrInval".
//
// Source: the SetAttr doc comment; ADR 0029 section 1.
func testSetAttrSizeIsForARegularFile(t *testing.T, b backend) {
	e := newEnv(t, b)
	root := e.root()
	dir := e.mkdir(callerOwner, root, "dir", 0o755)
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
		before := e.getAttr(tc.h)
		for _, size := range []uint64{0, 6, 100} {
			what := fmt.Sprintf("SetAttr of size %d on %s", size, tc.name)
			_, err := e.fs.SetAttr(e.ctx, callerOwner, tc.h, vfs.SetAttr{Size: &size, Mode: ptr(uint32(0o700))})
			wantStatus(t, what, err, tc.want)
			e.wantAttr("after "+what, tc.h, before)
		}
	}
}

// testSetAttrTimes: "A SetAttr sets a time whose How is SetToClientTime to its
// Time, and one whose How is SetToServerTime to the ctime the same call gives
// the object". Time is ignored unless How is SetToClientTime.
//
// Source: the SetAttr, TimeHow and SetTime doc comments; ADR 0031 sections 1
// and 3.
func testSetAttrTimes(t *testing.T, b backend) {
	e := newEnv(t, b)
	h := e.create(callerOwner, e.root(), "file", 0o644)

	a := e.setAttr(callerOwner, h, vfs.SetAttr{ATime: clientTime(chosenATime), MTime: clientTime(chosenMTime)})
	if !a.ATime.Equal(chosenATime) || !a.MTime.Equal(chosenMTime) {
		t.Errorf("SetToClientTime gave atime %v and mtime %v, want exactly %v and %v", a.ATime, a.MTime,
			chosenATime, chosenMTime)
	}
	e.wantAttr("after SetToClientTime, GetAttr against what SetAttr returned", h, a)

	a = e.setAttr(callerOwner, h, vfs.SetAttr{MTime: serverTime()})
	if !a.MTime.Equal(a.CTime) {
		t.Errorf("SetToServerTime gave mtime %v, want the returned ctime, %v", a.MTime, a.CTime)
	}
	if !a.ATime.Equal(chosenATime) {
		t.Errorf("a SetAttr of the mtime alone left atime %v, want %v", a.ATime, chosenATime)
	}
	e.wantAttr("after SetToServerTime, GetAttr against what SetAttr returned", h, a)

	ignored := vfs.SetTime{How: vfs.SetToServerTime, Time: chosenMTime}
	a = e.setAttr(callerOwner, h, vfs.SetAttr{ATime: ignored, MTime: ignored})
	if !a.ATime.Equal(a.CTime) || !a.MTime.Equal(a.CTime) {
		t.Errorf("SetToServerTime of both times gave atime %v and mtime %v, want the returned ctime, %v", a.ATime,
			a.MTime, a.CTime)
	}
	if a.MTime.Equal(chosenMTime) {
		t.Errorf("SetToServerTime used SetTime.Time, %v, which it must ignore", chosenMTime)
	}
}

// testSetAttrTimeOutOfRange: "If sa.ATime.How or sa.MTime.How is out of range it
// fails with ErrInval and applies none of sa; only a mount that takes no changes
// refuses the call first."
//
// Source: the SetAttr doc comment; ADR 0031 section 4.
func testSetAttrTimeOutOfRange(t *testing.T, b backend) {
	e := newEnv(t, b)
	h := e.create(callerOwner, e.root(), "file", 0o644)
	before := e.getAttr(h)
	bad := vfs.SetTime{How: 3, Time: chosenMTime}
	largest := vfs.SetTime{How: math.MaxUint32, Time: chosenMTime}
	tooBig := e.fs.MaxFileSize() + 1
	cases := []struct {
		name string
		sa   vfs.SetAttr
	}{
		{"an atime out of range and a mode", vfs.SetAttr{Mode: ptr(uint32(0o600)), ATime: bad}},
		{"an mtime out of range and a mode", vfs.SetAttr{Mode: ptr(uint32(0o600)), MTime: bad}},
		{"an mtime out of range and a size above the limit", vfs.SetAttr{Size: &tooBig, MTime: bad}},
		{"an atime of How 3 alone (ADR 0031 section 4)", vfs.SetAttr{ATime: bad}},
		{"an mtime of How 3 alone (ADR 0031 section 4)", vfs.SetAttr{MTime: bad}},
		{"an atime of the largest How (ADR 0031 section 4)", vfs.SetAttr{ATime: largest}},
		{"an mtime of the largest How (ADR 0031 section 4)", vfs.SetAttr{MTime: largest}},
	}
	for _, tc := range cases {
		_, err := e.fs.SetAttr(e.ctx, callerOwner, h, tc.sa)
		wantStatus(t, "SetAttr of "+tc.name, err, vfs.ErrInval)
		e.wantAttr("after SetAttr of "+tc.name, h, before)
	}

	e.close()
	e.openReadOnly()
	h, _ = e.lookup(e.root(), "file")
	for _, tc := range cases {
		_, err := e.fs.SetAttr(e.ctx, callerOwner, h, tc.sa)
		wantStatus(t, "read-only SetAttr of "+tc.name, err, vfs.ErrROFS)
	}
}

// testWhoMaySetTimes: "The object's owner and root may set either time to any
// value. Any other caller may set the times only by setting both of them to the
// server's time, and only where the object's mode gives it write permission and
// the object is a regular file or a directory." Any other such call is ErrPerm
// for a client's time or for one time alone, "whatever the mode", and ErrAcces
// for both times to the server's where the caller may not.
//
// Source: the SetAttr doc comment; ADR 0031 sections 2 and 5.
func testWhoMaySetTimes(t *testing.T, b backend) {
	client := vfs.SetAttr{ATime: clientTime(chosenATime), MTime: clientTime(chosenMTime)}
	server := vfs.SetAttr{ATime: serverTime(), MTime: serverTime()}
	mixed := vfs.SetAttr{ATime: serverTime(), MTime: clientTime(chosenMTime)}
	oneClient := vfs.SetAttr{MTime: clientTime(chosenMTime)}
	oneServer := vfs.SetAttr{ATime: serverTime()}

	// writable and unwritable say what the mode gives a caller who is neither
	// the owner nor in the group.
	const writable, unwritable = 0o777, 0o755
	cases := []struct {
		name string
		c    vfs.Caller
		mode uint32
		sa   vfs.SetAttr
		want vfs.Status
	}{
		{"the owner sets both times", callerOwner, unwritable, client, vfs.OK},
		{"the owner sets one time", callerOwner, unwritable, oneClient, vfs.OK},
		{"the owner sets both times, whatever the mode", callerOwner, 0, client, vfs.OK},
		{"root sets both times", callerRoot, 0, client, vfs.OK},
		{"root sets one time", callerRoot, 0, oneClient, vfs.OK},
		{"a writer sets both to the server's time", callerOther, writable, server, vfs.OK},
		{"a writer sets both to its own times", callerOther, writable, client, vfs.ErrPerm},
		{"a writer sets one of two to its own time", callerOther, writable, mixed, vfs.ErrPerm},
		{"a writer sets one time of its own", callerOther, writable, oneClient, vfs.ErrPerm},
		{"a writer sets one time to the server's", callerOther, writable, oneServer, vfs.ErrPerm},
		{"another sets both to its own times", callerOther, unwritable, client, vfs.ErrPerm},
		{"another sets one time to the server's", callerOther, unwritable, oneServer, vfs.ErrPerm},
		{"another sets both to the server's time", callerOther, unwritable, server, vfs.ErrAcces},
	}

	e := newEnv(t, b)
	root := e.root()
	objects := []struct {
		name string
		h    vfs.Handle
	}{
		{"a regular file", e.create(callerOwner, root, "file", 0o644)},
		{"a directory", e.mkdir(callerOwner, root, "dir", 0o755)},
	}
	for _, obj := range objects {
		for _, tc := range cases {
			what := fmt.Sprintf("%s of %s of mode %#o", tc.name, obj.name, tc.mode)
			e.chmod(obj.h, tc.mode)
			before := e.getAttr(obj.h)
			a, err := e.fs.SetAttr(e.ctx, tc.c, obj.h, tc.sa)
			if tc.want != vfs.OK {
				wantStatus(t, what, err, tc.want)
				e.wantAttr("after "+what, obj.h, before)
				continue
			}
			if err != nil {
				t.Errorf("%s: %v, want no error", what, err)
				continue
			}
			wantTime(t, what+": atime", a.ATime, tc.sa.ATime, before.ATime, a.CTime)
			wantTime(t, what+": mtime", a.MTime, tc.sa.MTime, before.MTime, a.CTime)
		}
	}

	link := e.symlink(callerOwner, root, "link", "target")
	e.chmod(link, 0o777)
	before := e.getAttr(link)
	_, err := e.fs.SetAttr(e.ctx, callerOther, link, server)
	wantStatus(t, "another sets both times of a symbolic link of mode 0777 to the server's", err, vfs.ErrAcces)
	e.wantAttr("after the refused call on a symbolic link", link, before)

	// Only the owner and root may set a client's time of a symbolic link.
	const ref = " (ADR 0031 section 2)"
	for _, c := range []vfs.Caller{callerOwner, callerRoot} {
		what := fmt.Sprintf("uid %d sets client times of a symbolic link%s", c.UID, ref)
		sa := client
		if c.UID == callerRoot.UID {
			sa = vfs.SetAttr{ATime: clientTime(chosenMTime), MTime: clientTime(chosenATime)}
		}
		a, err := e.fs.SetAttr(e.ctx, c, link, sa)
		if err != nil {
			t.Errorf("%s: %v, want no error", what, err)
			continue
		}
		wantTime(t, what+": atime", a.ATime, sa.ATime, before.ATime, a.CTime)
		wantTime(t, what+": mtime", a.MTime, sa.MTime, before.MTime, a.CTime)
		e.wantAttr("after "+what+", GetAttr against what SetAttr returned", link, a)
	}
	before = e.getAttr(link)
	_, err = e.fs.SetAttr(e.ctx, callerOther, link, client)
	wantStatus(t, "another sets client times of a symbolic link of mode 0777"+ref, err, vfs.ErrPerm)
	e.wantAttr("after another's refused client times of a symbolic link"+ref, link, before)

	// The group's write permission counts too, and a size may come with the server's times.
	data := []byte("0123456789")
	shared := e.createWith(callerOwner, root, "shared", 0o664, data)
	for _, tc := range []struct {
		name string
		c    vfs.Caller
		mode uint32
		sa   vfs.SetAttr
		want vfs.Status
	}{
		{"a member of the group sets both to the server's time", callerMember, 0o664, server, vfs.OK},
		{"a member of the group sets both to its own times", callerMember, 0o664, client, vfs.ErrPerm},
		{"another sets a size and both to the server's time", callerOther, 0o666,
			vfs.SetAttr{Size: ptr(uint64(6)), ATime: serverTime(), MTime: serverTime()}, vfs.OK},
		{"another sets a size and its own times", callerOther, 0o666,
			vfs.SetAttr{Size: ptr(uint64(2)), ATime: clientTime(chosenATime), MTime: clientTime(chosenMTime)}, vfs.ErrPerm},
	} {
		what := fmt.Sprintf("%s of a file of mode %#o%s", tc.name, tc.mode, ref)
		e.chmod(shared, tc.mode)
		before := e.getAttr(shared)
		a, err := e.fs.SetAttr(e.ctx, tc.c, shared, tc.sa)
		if tc.want != vfs.OK {
			wantStatus(t, what, err, tc.want)
			e.wantAttr("after "+what, shared, before)
			e.wantContents("after "+what, shared, data)
			continue
		}
		if err != nil {
			t.Errorf("%s: %v, want no error", what, err)
			continue
		}
		if tc.sa.Size != nil {
			data = resized(data, *tc.sa.Size)
		}
		wantTime(t, what+": atime", a.ATime, tc.sa.ATime, before.ATime, a.CTime)
		wantTime(t, what+": mtime", a.MTime, tc.sa.MTime, before.MTime, a.CTime)
		e.wantAttr("after "+what+", GetAttr against what SetAttr returned", shared, a)
		e.wantContents("after "+what, shared, data)
	}
}

// wantTime requires got to be what set asks for, given the time before the call
// and the ctime the call returned.
func wantTime(t *testing.T, what string, got time.Time, set vfs.SetTime, before, ctime time.Time) {
	t.Helper()
	want := before
	switch set.How {
	case vfs.SetToClientTime:
		want = set.Time
	case vfs.SetToServerTime:
		want = ctime
	}
	if !got.Equal(want) {
		t.Errorf("%s is %v, want %v", what, got, want)
	}
}

// testSetAttrGuard: "A SetAttr with sa.Guard set applies sa only if the object's
// ctime is *sa.Guard, as time.Time.Equal compares them. [...] If the two differ
// it fails with ErrNotSync."
//
// Source: the SetAttr doc comment; ADR 0030 sections 1, 2 and 5.
func testSetAttrGuard(t *testing.T, b backend) {
	e := newEnv(t, b)
	data := []byte("0123456789")
	h := e.createWith(callerOwner, e.root(), "file", 0o644, data)
	before := e.getAttr(h)

	for _, d := range []time.Duration{time.Nanosecond, -time.Nanosecond, -time.Hour} {
		guard := before.CTime.Add(d)
		for _, sa := range []vfs.SetAttr{
			{Mode: ptr(uint32(0o600)), Guard: &guard},
			{Size: ptr(uint64(2)), Guard: &guard},
			{Guard: &guard},
		} {
			what := fmt.Sprintf("SetAttr whose guard is the ctime plus %v", d)
			_, err := e.fs.SetAttr(e.ctx, callerOwner, h, sa)
			wantStatus(t, what, err, vfs.ErrNotSync)
			e.wantAttr("after "+what, h, before)
		}
	}
	e.wantContents("after the refused calls", h, data)

	// The same instant in another time zone is Equal.
	guard := before.CTime.In(time.FixedZone("elsewhere", 3600))
	a := e.setAttr(callerOwner, h, vfs.SetAttr{Mode: ptr(uint32(0o600)), Guard: &guard})
	if a.Mode != 0o600 {
		t.Errorf("a SetAttr whose guard matches left mode %#o, want 0600", a.Mode)
	}
	guard = a.CTime
	a = e.setAttr(callerOwner, h, vfs.SetAttr{Size: ptr(uint64(2)), Guard: &guard})
	if a.Size != 2 {
		t.Errorf("a SetAttr whose guard matches left size %d, want 2", a.Size)
	}
	e.wantContents("after a guarded change of size", h, data[:2])

	// Each call sets several attributes, and its guard is in another time zone.
	now := data[:2]
	for _, tc := range []struct {
		name string
		sa   vfs.SetAttr
	}{
		{"a size and a mode", vfs.SetAttr{Size: ptr(uint64(5)), Mode: ptr(uint32(0o640))}},
		{"both client times", vfs.SetAttr{ATime: clientTime(chosenATime), MTime: clientTime(chosenMTime)}},
		{"a size, a mode and both client times", vfs.SetAttr{Size: ptr(uint64(3)), Mode: ptr(uint32(0o604)),
			ATime: clientTime(chosenMTime), MTime: clientTime(chosenATime)}},
	} {
		what := "SetAttr of " + tc.name + ", with a guard that matches (ADR 0030 section 1)"
		want := e.getAttr(h)
		guard := want.CTime.In(time.FixedZone("elsewhere", -7200))
		tc.sa.Guard = &guard
		a, err := e.fs.SetAttr(e.ctx, callerOwner, h, tc.sa)
		if err != nil {
			t.Errorf("%s: %v, want no error", what, err)
			continue
		}
		want.CTime = a.CTime
		if tc.sa.Mode != nil {
			want.Mode = *tc.sa.Mode
		}
		if tc.sa.Size != nil {
			want.Size, want.MTime = *tc.sa.Size, a.CTime
			now = resized(now, *tc.sa.Size)
		}
		if tc.sa.MTime.How == vfs.SetToClientTime {
			want.ATime, want.MTime = tc.sa.ATime.Time, tc.sa.MTime.Time
		}
		if d := attrDiff(a, want); d != "" {
			t.Errorf("%s did not set all of it: %s", what, d)
		}
		e.wantAttr("after "+what, h, want)
		e.wantContents("after "+what, h, now)
	}
}

// testGuardComesLast: ErrNotSync "comes after every other refusal: a call that
// the mount, a size above MaxFileSize, the handle, the object's type or the
// caller's permission refuses fails with that refusal's error, whatever sa.Guard
// holds."
//
// Source: the SetAttr doc comment; ADR 0030 section 3.
func testGuardComesLast(t *testing.T, b backend) {
	e := newEnv(t, b)
	root := e.root()
	stale := time.Unix(1, 0)
	file := e.create(callerOwner, root, "file", 0o644)
	dir := e.mkdir(callerOwner, root, "dir", 0o755)
	link := e.symlink(callerOwner, root, "link", "target")
	gone := e.create(callerOwner, root, "gone", 0o644)
	e.must("Remove", e.fs.Remove(e.ctx, callerOwner, root, "gone"))
	tooBig := e.fs.MaxFileSize() + 1

	mode := vfs.SetAttr{Mode: ptr(uint32(0o600)), Guard: &stale}
	size := vfs.SetAttr{Size: ptr(uint64(0)), Guard: &stale}
	cases := []struct {
		name string
		c    vfs.Caller
		h    vfs.Handle
		sa   vfs.SetAttr
		want vfs.Status
	}{
		{"a mode by a caller who is not the owner", callerOther, file, mode, vfs.ErrPerm},
		{"a size by a caller who may not write", callerOther, file, size, vfs.ErrAcces},
		{"a size above the limit", callerOwner, file, vfs.SetAttr{Size: &tooBig, Guard: &stale}, vfs.ErrFBig},
		{"a size on a directory", callerOwner, dir, size, vfs.ErrIsDir},
		{"a size on a symbolic link", callerOwner, link, size, vfs.ErrInval},
		{"a mode on a removed file", callerOwner, gone, mode, vfs.ErrStale},
		{"another owner by the owner", callerOwner, file, vfs.SetAttr{UID: ptr(uint32(2000)), Guard: &stale}, vfs.ErrPerm},
		{"a group that the owner is not in", callerOwner, file, vfs.SetAttr{GID: ptr(uint32(2000)), Guard: &stale}, vfs.ErrPerm},
		{"client times by a caller who is not the owner", callerOther, file, vfs.SetAttr{ATime: clientTime(chosenATime),
			MTime: clientTime(chosenMTime), Guard: &stale}, vfs.ErrPerm},
		{"both server times by a caller who may not write", callerOther, file, vfs.SetAttr{ATime: serverTime(),
			MTime: serverTime(), Guard: &stale}, vfs.ErrAcces},
		{"a mode by the owner, which nothing else refuses", callerOwner, file, mode, vfs.ErrNotSync},
	}
	for _, tc := range cases {
		_, err := e.fs.SetAttr(e.ctx, tc.c, tc.h, tc.sa)
		wantStatus(t, "with a guard that differs, SetAttr of "+tc.name, err, tc.want)
	}

	e.close()
	e.openReadOnly()
	file, _ = e.lookup(e.root(), "file")
	for _, sa := range []vfs.SetAttr{mode, size} {
		_, err := e.fs.SetAttr(e.ctx, callerOwner, file, sa)
		wantStatus(t, "with a guard that differs, SetAttr on a read-only mount", err, vfs.ErrROFS)
	}
}

// testGuardAlone: "A guard that matches, on a call that sets nothing else,
// changes nothing."
//
// Source: the SetAttr doc comment; ADR 0030 section 1.
func testGuardAlone(t *testing.T, b backend) {
	e := newEnv(t, b)
	h := e.create(callerOwner, e.root(), "file", 0o644)
	before := e.getAttr(h)
	a := e.setAttr(callerOwner, h, vfs.SetAttr{Guard: ptr(before.CTime)})
	if d := attrDiff(a, before); d != "" {
		t.Errorf("a SetAttr of a matching guard alone returned other attributes: %s", d)
	}
	e.wantAttr("after a SetAttr of a matching guard alone", h, before)
}

// testCreationRefusesAGuard: "Create, Mkdir and Symlink fail with ErrInval if
// sa.Guard is set, which only SetAttr takes, and create and change nothing."
//
// Source: the Create and SetAttr.Guard doc comments; ADR 0030 section 7.
func testCreationRefusesAGuard(t *testing.T, b backend) {
	e := newEnv(t, b)
	root := e.root()
	e.create(callerOwner, root, "present", 0o644)
	before := e.dirState(root)
	sa := vfs.SetAttr{Guard: ptr(before.attr.CTime)}
	for _, m := range makers {
		_, _, err := m.call(e, callerOwner, root, "absent", sa)
		wantStatus(t, m.name+" with a guard", err, vfs.ErrInval)
		e.wantDir("after "+m.name+" with a guard", root, before)
	}
	for _, name := range []string{"absent", "present"} {
		what := fmt.Sprintf("Create of the %s name, not exclusive, with a guard", name)
		_, _, err := e.fs.Create(e.ctx, callerOwner, root, name, sa, false)
		wantStatus(t, what, err, vfs.ErrInval)
		e.wantDir("after "+what, root, before)
	}
}
