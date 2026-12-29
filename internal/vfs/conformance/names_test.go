package conformance

import (
	"fmt"
	"strings"
	"testing"

	"strata/internal/vfs"
)

// Group A: names and the targets of symbolic links.
var nameTests = []conformanceTest{
	{"InvalidUTF8NameIsRefused", testInvalidUTF8NameIsRefused},
	{"ReplacementCharacterIsAccepted", testReplacementCharacterIsAccepted},
	{"SymlinkTargets", testSymlinkTargets},
	{"OrderOfRefusalsOnAReadOnlyMount", testNameRefusalsOnAReadOnlyMount},
	{"CallsThatAddNoNameReportItAbsent", testInvalidUTF8NameIsAbsent},
	{"NamesAndTargetsAreKeptByteForByte", testNamesAndTargetsAreKept},
	{"SnapshotNameIsRefusedInTheRoot", testSnapshotNameIsRefusedInTheRoot},
	{"SnapshotNameWorksElsewhere", testSnapshotNameWorksElsewhere},
}

// snapshotName is the name that a backend may keep for itself in the root
// directory.
const snapshotName = ".snapshot"

// testSnapshotNameIsRefusedInTheRoot: "A backend may keep the name .snapshot in
// the root directory for itself. Create, CreateExclusive, Mkdir, Symlink and
// Rename's toName then fail there with ErrInval for that name, and change
// nothing".
//
// Source: the vfs.FS doc comment; ADR 0066 section 7; ADR 0061 section 10, the
// row on the name .snapshot.
func testSnapshotNameIsRefusedInTheRoot(t *testing.T, b backend) {
	if !b.caps.snapshotNameRefused {
		t.Skipf("%s declares that %s is as any other name", b.name, snapshotName)
	}
	e := newEnv(t, b)
	root := e.root()
	dir := e.mkdir(callerOwner, root, "dir", 0o755)
	sources := []vfs.Handle{
		e.create(callerOwner, root, "source", 0o644),
		e.mkdir(callerOwner, root, "source-dir", 0o755),
		e.create(callerOwner, dir, "inside", 0o644),
	}
	var before []vfs.Attr
	for _, h := range sources {
		before = append(before, e.getAttr(h))
	}
	rootBefore, dirBefore := e.dirState(root), e.dirState(dir)

	calls := []namedCall{
		{"Create", func() error {
			_, _, err := e.fs.Create(e.ctx, callerOwner, root, snapshotName, vfs.SetAttr{}, false)
			return err
		}},
		{"exclusive Create", func() error {
			_, _, err := e.fs.Create(e.ctx, callerOwner, root, snapshotName, vfs.SetAttr{}, true)
			return err
		}},
		{"CreateExclusive", func() error {
			_, _, err := e.fs.CreateExclusive(e.ctx, callerOwner, root, snapshotName, [8]byte{1})
			return err
		}},
		{"Mkdir", func() error {
			_, _, err := e.fs.Mkdir(e.ctx, callerOwner, root, snapshotName, vfs.SetAttr{})
			return err
		}},
		{"Symlink", func() error {
			_, _, err := e.fs.Symlink(e.ctx, callerOwner, root, snapshotName, "target", vfs.SetAttr{})
			return err
		}},
		{"Rename of a file", func() error {
			return e.fs.Rename(e.ctx, callerOwner, root, "source", root, snapshotName)
		}},
		{"Rename of a directory", func() error {
			return e.fs.Rename(e.ctx, callerOwner, root, "source-dir", root, snapshotName)
		}},
		{"Rename from another directory", func() error {
			return e.fs.Rename(e.ctx, callerOwner, dir, "inside", root, snapshotName)
		}},
	}
	for _, nc := range calls {
		what := fmt.Sprintf("%s to the name %s in the root directory", nc.name, snapshotName)
		wantStatus(t, what, nc.call(), vfs.ErrInval)
		e.wantAbsent(root, snapshotName)
		e.wantDir("after "+what, root, rootBefore)
		e.wantDir("after "+what+": the other directory", dir, dirBefore)
		for i, h := range sources {
			e.wantAttr(fmt.Sprintf("after %s: source %d", what, i), h, before[i])
		}
	}
}

// testSnapshotNameWorksElsewhere: only "in the root directory" may a backend keep
// the name .snapshot, so in another directory each call that adds a name adds
// that one, and it can be found, listed, renamed and removed.
//
// Source: the vfs.FS doc comment; ADR 0066 section 7.
func testSnapshotNameWorksElsewhere(t *testing.T, b backend) {
	if !b.caps.snapshotNameRefused {
		t.Skipf("%s declares that %s is as any other name", b.name, snapshotName)
	}
	e := newEnv(t, b)
	dir := e.mkdir(callerOwner, e.root(), "dir", 0o755)
	adders := []struct {
		name string
		typ  vfs.FileType
		add  func() vfs.Handle
	}{
		{"Create", vfs.TypeReg, func() vfs.Handle {
			h, _, err := e.fs.Create(e.ctx, callerOwner, dir, snapshotName, vfs.SetAttr{}, false)
			e.must("Create of .snapshot in another directory", err)
			return h
		}},
		{"exclusive Create", vfs.TypeReg, func() vfs.Handle {
			return e.create(callerOwner, dir, snapshotName, 0o644)
		}},
		{"CreateExclusive", vfs.TypeReg, func() vfs.Handle {
			h, _ := e.createExclusive(callerOwner, dir, snapshotName, [8]byte{1})
			return h
		}},
		{"Mkdir", vfs.TypeDir, func() vfs.Handle {
			return e.mkdir(callerOwner, dir, snapshotName, 0o755)
		}},
		{"Symlink", vfs.TypeLnk, func() vfs.Handle {
			return e.symlink(callerOwner, dir, snapshotName, "target")
		}},
		{"Rename", vfs.TypeReg, func() vfs.Handle {
			h := e.create(callerOwner, dir, "source", 0o644)
			e.must("Rename onto .snapshot in another directory",
				e.fs.Rename(e.ctx, callerOwner, dir, "source", dir, snapshotName))
			return h
		}},
	}
	for _, ad := range adders {
		made := ad.add()
		h, a := e.lookup(dir, snapshotName)
		wantSame(t, "Lookup of .snapshot after "+ad.name, h, made)
		if a.Type != ad.typ {
			t.Errorf("%s of .snapshot made type %d, want %d", ad.name, a.Type, ad.typ)
		}
		listed := e.entries(dir)
		if id, ok := listed[snapshotName]; !ok || id != a.FileID || len(listed) != 1 {
			t.Errorf("after %s, the directory lists %v, want only .snapshot with file id %d", ad.name, listed, a.FileID)
		}
		e.must("Rename of .snapshot", e.fs.Rename(e.ctx, callerOwner, dir, snapshotName, dir, "moved"))
		remove := e.fs.Remove
		if ad.typ == vfs.TypeDir {
			remove = e.fs.Rmdir
		}
		e.must("Rename back to .snapshot", e.fs.Rename(e.ctx, callerOwner, dir, "moved", dir, snapshotName))
		e.must("removal of .snapshot", remove(e.ctx, callerOwner, dir, snapshotName))
		e.wantAbsent(dir, snapshotName)
	}
}

// invalidNames are not valid UTF-8, as utf8.ValidString judges it: a lone byte,
// Latin-1, a sequence cut short, an overlong form and an encoded surrogate.
var invalidNames = []string{"\xff", "caf\xe9", "a\xc3", "\xc0\xaf", "\xed\xa0\x80"}

// testInvalidUTF8NameIsRefused: "Create, CreateExclusive, Mkdir, Symlink and
// Rename's toName otherwise fail with ErrInval and change nothing", and "the
// caller's permission is not looked at first".
//
// Source: the vfs.FS doc comment; ADR 0047 sections 1, 3 and 4.
func testInvalidUTF8NameIsRefused(t *testing.T, b backend) {
	e := newEnv(t, b)
	root := e.root()
	e.chmod(root, 0o755)
	src := e.create(callerOwner, root, "source", 0o644)
	before := e.dirState(root)
	srcBefore := e.getAttr(src)

	for _, name := range invalidNames {
		for _, c := range []vfs.Caller{callerOwner, callerOther} {
			calls := []namedCall{
				{"Create", func() error {
					_, _, err := e.fs.Create(e.ctx, c, root, name, vfs.SetAttr{}, false)
					return err
				}},
				{"exclusive Create", func() error {
					_, _, err := e.fs.Create(e.ctx, c, root, name, vfs.SetAttr{}, true)
					return err
				}},
				{"CreateExclusive", func() error {
					_, _, err := e.fs.CreateExclusive(e.ctx, c, root, name, [8]byte{1})
					return err
				}},
				{"Mkdir", func() error {
					_, _, err := e.fs.Mkdir(e.ctx, c, root, name, vfs.SetAttr{})
					return err
				}},
				{"Symlink", func() error {
					_, _, err := e.fs.Symlink(e.ctx, c, root, name, "target", vfs.SetAttr{})
					return err
				}},
				{"Rename", func() error {
					return e.fs.Rename(e.ctx, c, root, "source", root, name)
				}},
			}
			for _, nc := range calls {
				what := fmt.Sprintf("%s to the name %q by uid %d", nc.name, name, c.UID)
				wantStatus(t, what, nc.call(), vfs.ErrInval)
				e.wantDir("after "+what, root, before)
				e.wantAttr("after "+what+": the source", src, srcBefore)
			}
		}
	}
}

// testReplacementCharacterIsAccepted: "No valid UTF-8 is refused for this
// reason, U+FFFD included."
//
// Source: the vfs.FS doc comment; ADR 0047 section 3.
func testReplacementCharacterIsAccepted(t *testing.T, b backend) {
	e := newEnv(t, b)
	root := e.root()
	const mark = "\uFFFD"
	e.create(callerOwner, root, "create"+mark, 0o644)
	e.createExclusive(callerOwner, root, "exclusive"+mark, [8]byte{1})
	e.mkdir(callerOwner, root, "mkdir"+mark, 0o755)
	link := e.symlink(callerOwner, root, "symlink"+mark, "target"+mark)
	e.create(callerOwner, root, "source", 0o644)
	e.must("Rename", e.fs.Rename(e.ctx, callerOwner, root, "source", root, "rename"+mark))

	for _, prefix := range []string{"create", "exclusive", "mkdir", "symlink", "rename"} {
		e.lookup(root, prefix+mark)
	}
	target, err := e.fs.ReadLink(e.ctx, link)
	e.must("ReadLink", err)
	if target != "target"+mark {
		t.Errorf("ReadLink returned %q, want %q", target, "target"+mark)
	}
}

// badTarget is a symbolic link's target that is refused, and how.
type badTarget struct {
	name   string
	target string
	want   vfs.Status
}

// badTargets are refused in the order empty, too long, not valid UTF-8.
var badTargets = []badTarget{
	{"empty", "", vfs.ErrInval},
	{"4097 bytes", strings.Repeat("a", 4097), vfs.ErrNameTooLong},
	{"not valid UTF-8", "caf\xe9", vfs.ErrInval},
	{"4097 bytes and not valid UTF-8", strings.Repeat("a", 4096) + "\xff", vfs.ErrNameTooLong},
	{"4096 bytes and not valid UTF-8", strings.Repeat("a", 4095) + "\xff", vfs.ErrInval},
}

// testSymlinkTargets: a target that is empty, too long or not valid UTF-8 is
// refused and changes nothing, in that order, and one of exactly 4096 bytes is
// kept whole. The length is counted in bytes.
//
// Source: the vfs.FS doc comment and MaxSymlinkTarget; ADR 0052 sections 1 and
// 2; ADR 0047 section 1.
func testSymlinkTargets(t *testing.T, b backend) {
	e := newEnv(t, b)
	root := e.root()
	before := e.dirState(root)
	for _, bad := range badTargets {
		what := "Symlink to a target that is " + bad.name
		_, _, err := e.fs.Symlink(e.ctx, callerOwner, root, "link", bad.target, vfs.SetAttr{})
		wantStatus(t, what, err, bad.want)
		e.wantDir("after "+what, root, before)
	}

	longest := []string{strings.Repeat("a", 4096), strings.Repeat("\u00e9", 2048)}
	for i, target := range longest {
		h := e.symlink(callerOwner, root, fmt.Sprintf("longest-%d", i), target)
		got, err := e.fs.ReadLink(e.ctx, h)
		e.must("ReadLink of a target of 4096 bytes", err)
		if got != target {
			t.Errorf("ReadLink returned %d bytes that differ from the target of 4096 bytes", len(got))
		}
	}
}

// testNameRefusalsOnAReadOnlyMount: "A mount that takes no changes refuses the
// call before it looks at a name, but Symlink refuses its target before
// everything else."
//
// Source: the vfs.FS doc comment; ADR 0047 section 4; ADR 0052 section 2.
func testNameRefusalsOnAReadOnlyMount(t *testing.T, b backend) {
	e := newEnv(t, b)
	e.close()
	e.openReadOnly()
	root := e.root()
	for _, bad := range badTargets {
		_, _, err := e.fs.Symlink(e.ctx, callerOwner, root, "link", bad.target, vfs.SetAttr{})
		wantStatus(t, "read-only Symlink to a target that is "+bad.name, err, bad.want)
	}
	for _, name := range invalidNames {
		_, _, err := e.fs.Create(e.ctx, callerOwner, root, name, vfs.SetAttr{}, false)
		wantStatus(t, fmt.Sprintf("read-only Create of %q", name), err, vfs.ErrROFS)
	}
}

// testInvalidUTF8NameIsAbsent: "Lookup, Remove, Rmdir and Rename's fromName add
// no name, and do not refuse one for not being valid UTF-8. No directory holds
// such a name, so [...] it fails with ErrNoEnt."
//
// Source: the vfs.FS doc comment; ADR 0047 section 1.
func testInvalidUTF8NameIsAbsent(t *testing.T, b backend) {
	e := newEnv(t, b)
	root := e.root()
	e.create(callerOwner, root, "file", 0o644)
	before := e.dirState(root)
	for _, name := range invalidNames {
		calls := []namedCall{
			{"Lookup", func() error {
				_, _, err := e.fs.Lookup(e.ctx, callerOwner, root, name)
				return err
			}},
			{"Remove", func() error { return e.fs.Remove(e.ctx, callerOwner, root, name) }},
			{"Rmdir", func() error { return e.fs.Rmdir(e.ctx, callerOwner, root, name) }},
			{"Rename", func() error { return e.fs.Rename(e.ctx, callerOwner, root, name, root, "new") }},
		}
		for _, nc := range calls {
			what := fmt.Sprintf("%s of the name %q", nc.name, name)
			wantStatus(t, what, nc.call(), vfs.ErrNoEnt)
			e.wantDir("after "+what, root, before)
		}
	}
}

// keptNames are valid UTF-8 that a careless store would change: both
// normalisation forms of one word, scripts of two, three and four bytes, the
// characters that an encoder escapes, and U+FFFD.
var keptNames = []string{
	"plain",
	"caf\u00e9",
	"cafe\u0301",
	"\u65e5\u672c\u8a9e",
	"\U00010348",
	"\"\\<>&\u2028\t\x01",
	"\uFFFD",
}

// testNamesAndTargetsAreKept: "A name that one of those calls returned nil for
// is, byte for byte, the name that Lookup finds and ReadDir lists, and a target
// is the one that ReadLink returns. Once the change is durable, that holds after
// a restart too."
//
// Source: the vfs.FS doc comment; ADR 0047 section 3; the Commit doc comment
// for what makes the changes durable.
func testNamesAndTargetsAreKept(t *testing.T, b backend) {
	e := newEnv(t, b)
	root := e.root()
	types := map[string]vfs.FileType{commitFileName: vfs.TypeReg}
	targets := make(map[string]string)
	for _, n := range keptNames {
		e.create(callerOwner, root, "create-"+n, 0o644)
		types["create-"+n] = vfs.TypeReg
		e.createExclusive(callerOwner, root, "exclusive-"+n, [8]byte{1})
		types["exclusive-"+n] = vfs.TypeReg
		e.mkdir(callerOwner, root, "mkdir-"+n, 0o755)
		types["mkdir-"+n] = vfs.TypeDir
		e.symlink(callerOwner, root, "symlink-"+n, "to/"+n)
		types["symlink-"+n] = vfs.TypeLnk
		targets["symlink-"+n] = "to/" + n
		e.create(callerOwner, root, "source", 0o644)
		e.must("Rename", e.fs.Rename(e.ctx, callerOwner, root, "source", root, "rename-"+n))
		types["rename-"+n] = vfs.TypeReg
	}

	check := func(when string) {
		t.Helper()
		dir := e.root()
		listed := e.entries(dir)
		for name, typ := range types {
			id, ok := listed[name]
			if !ok {
				t.Errorf("%s: ReadDir does not list %q", when, name)
			}
			h, a, err := e.fs.Lookup(e.ctx, callerOwner, dir, name)
			if err != nil {
				t.Errorf("%s: Lookup of %q: %v", when, name, err)
				continue
			}
			if a.Type != typ {
				t.Errorf("%s: %q has type %d, want %d", when, name, a.Type, typ)
			}
			if ok && a.FileID != id {
				t.Errorf("%s: %q has file id %d by Lookup and %d by ReadDir", when, name, a.FileID, id)
			}
			want, isLink := targets[name]
			if !isLink {
				continue
			}
			got, err := e.fs.ReadLink(e.ctx, h)
			if err != nil {
				t.Errorf("%s: ReadLink of %q: %v", when, name, err)
			} else if got != want {
				t.Errorf("%s: ReadLink of %q returned %q, want %q", when, name, got, want)
			}
		}
		for name := range listed {
			if _, ok := types[name]; !ok {
				t.Errorf("%s: ReadDir lists %q, which no call made", when, name)
			}
		}
	}

	check("before the Commit")
	e.commit()
	e.crash()
	e.openReadOnly()
	check("after a Commit, a crash and a reopen")
}
