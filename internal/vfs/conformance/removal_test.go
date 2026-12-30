package conformance

import (
	"fmt"
	"testing"

	"strata/internal/vfs"
)

// Group H: Remove, Rmdir and Rename.
var removalTests = []conformanceTest{
	{"HandleOfARemovedObject", testHandleOfARemovedObject},
	{"HandleOfARemovedDirectory", testHandleOfARemovedDirectory},
	{"OldHandleNeverReachesANewObject", testHandleAfterReuse},
	{"RenameOntoAnExistingName", testRenameOntoAnExistingName},
	{"RenameOntoADirectoryThatIsNotEmpty", testRenameOntoNotEmpty},
	{"RenameOntoAnotherKind", testRenameOntoAnotherKind},
	{"RenameOntoItself", testRenameOntoItself},
	{"RmdirOfADirectoryThatIsNotEmpty", testRmdirNotEmpty},
	{"LinkCounts", testLinkCounts},
	{"StickyDirectory", testStickyDirectory},
	{"RenameOntoItselfInAStickyDirectory", testStickyRenameOntoItself},
	{"RenameIntoItsOwnSubtree", testRenameIntoOwnSubtree},
	{"RemoveAndRmdirOfTheWrongKind", testRemovalOfTheWrongKind},
}

// testStickyRenameOntoItself: "A Rename of a name onto itself takes no name out,
// so the sticky bit does not refuse it, whoever asks", and it "returns nil and
// changes nothing". The caller has write and search permission, since whether it
// needs them is open.
//
// Source: the Remove doc comment; ADR 0026 section 2.
func testStickyRenameOntoItself(t *testing.T, b backend) {
	e := newEnv(t, b)
	dir := e.mkdir(callerOwner, e.root(), "shared", 0o1777)
	objects := []struct {
		name string
		h    vfs.Handle
	}{
		{"file", e.create(callerOther, dir, "file", 0o644)},
		{"sub", e.mkdir(callerOther, dir, "sub", 0o755)},
	}
	before := e.dirState(dir)
	for _, obj := range objects {
		what := fmt.Sprintf("a third user's Rename of %q onto itself in a sticky directory", obj.name)
		attr := e.getAttr(obj.h)
		if err := e.fs.Rename(e.ctx, callerMember, dir, obj.name, dir, obj.name); err != nil {
			t.Errorf("%s: %v, want no error", what, err)
		}
		e.wantAttr("after "+what, obj.h, attr)
		e.wantDir("after "+what, dir, before)
	}
}

// testRenameIntoOwnSubtree: "A Rename that would move a directory into that
// directory itself, or into one below it at any depth, fails and changes nothing
// [...] Its status is open", so the test takes any error.
//
// Source: the Remove doc comment; ADR 0026 section 2, as that comment cites it.
func testRenameIntoOwnSubtree(t *testing.T, b backend) {
	e := newEnv(t, b)
	root := e.root()
	d := e.mkdir(callerOwner, root, "d", 0o755)
	data := []byte("data")
	file := e.createWith(callerOwner, d, "file", 0o644, data)
	child := e.mkdir(callerOwner, d, "child", 0o755)
	grandchild := e.mkdir(callerOwner, child, "grandchild", 0o755)
	dirs := []struct {
		name string
		h    vfs.Handle
	}{{"the root", root}, {"d", d}, {"d/child", child}, {"d/child/grandchild", grandchild}}
	var before []dirState
	for _, dir := range dirs {
		before = append(before, e.dirState(dir.h))
	}

	for _, into := range dirs[1:] {
		what := "Rename of d into " + into.name
		if err := e.fs.Rename(e.ctx, callerOwner, root, "d", into.h, "x"); err == nil {
			t.Errorf("%s returned nil, want an error", what)
		}
		for i, dir := range dirs {
			e.wantDir("after "+what+", "+dir.name, dir.h, before[i])
		}
		e.wantContents("after "+what+", the file in d", file, data)
		at := root
		for _, name := range []string{"d", "child", "grandchild"} {
			at, _ = e.lookup(at, name)
		}
		wantSame(t, "after "+what+", the grandchild found from the root", at, grandchild)
	}
}

// testRemovalOfTheWrongKind: "Remove of a directory, empty or not, fails with
// ErrIsDir, and Rmdir of any other object, a symbolic link included, fails with
// ErrNotDir. Each changes nothing".
//
// Source: the Remove doc comment; ADR 0026 section 2, as that comment cites it.
func testRemovalOfTheWrongKind(t *testing.T, b backend) {
	e := newEnv(t, b)
	parent := e.mkdir(callerOwner, e.root(), "parent", 0o755)
	data := []byte("data")
	empty := e.mkdir(callerOwner, parent, "empty", 0o755)
	full := e.mkdir(callerOwner, parent, "full", 0o755)
	child := e.createWith(callerOwner, full, "child", 0o644, data)
	file := e.createWith(callerOwner, parent, "file", 0o644, data)
	link := e.symlink(callerOwner, parent, "link", "target")
	before := e.dirState(parent)
	emptyBefore, fullBefore := e.dirState(empty), e.dirState(full)
	childBefore, fileBefore, linkBefore := e.getAttr(child), e.getAttr(file), e.getAttr(link)

	calls := []struct {
		name string
		call func() error
		want vfs.Status
	}{
		{"Remove of an empty directory", func() error {
			return e.fs.Remove(e.ctx, callerOwner, parent, "empty")
		}, vfs.ErrIsDir},
		{"Remove of a directory with an entry", func() error {
			return e.fs.Remove(e.ctx, callerOwner, parent, "full")
		}, vfs.ErrIsDir},
		{"Rmdir of a file", func() error {
			return e.fs.Rmdir(e.ctx, callerOwner, parent, "file")
		}, vfs.ErrNotDir},
		{"Rmdir of a symbolic link", func() error {
			return e.fs.Rmdir(e.ctx, callerOwner, parent, "link")
		}, vfs.ErrNotDir},
	}
	for _, c := range calls {
		wantStatus(t, c.name, c.call(), c.want)
		e.wantDir("after "+c.name+", the parent", parent, before)
		e.wantDir("after "+c.name+", the empty directory", empty, emptyBefore)
		e.wantDir("after "+c.name+", the full directory", full, fullBefore)
		e.wantAttr("after "+c.name+", the full directory's child", child, childBefore)
		e.wantContents("after "+c.name+", the full directory's child", child, data)
		e.wantAttr("after "+c.name+", the file", file, fileBefore)
		e.wantContents("after "+c.name+", the file", file, data)
		e.wantAttr("after "+c.name+", the link", link, linkBefore)
		target, err := e.fs.ReadLink(e.ctx, link)
		e.must("ReadLink", err)
		if target != "target" {
			t.Errorf("after %s the link's target is %q, want %q", c.name, target, "target")
		}
	}
}

// testHandleOfARemovedObject: "An object left with no name is gone [...] From
// then on every method given the object's handle fails, with ErrStale unless it
// refuses the call for another reason first". Each call here has no other
// reason. A Write of no bytes may succeed, so none is made.
//
// Source: the Remove doc comment; ADR 0017, the vfs sentence.
func testHandleOfARemovedObject(t *testing.T, b backend) {
	e := newEnv(t, b)
	root := e.root()
	file := e.createWith(callerOwner, root, "file", 0o644, []byte("data"))
	link := e.symlink(callerOwner, root, "link", "target")
	e.must("Remove of the file", e.fs.Remove(e.ctx, callerOwner, root, "file"))
	e.must("Remove of the link", e.fs.Remove(e.ctx, callerOwner, root, "link"))
	e.wantAbsent(root, "file")
	e.wantAbsent(root, "link")

	e.wantGone("the removed file", file, vfs.TypeReg)
	e.wantGone("the removed link", link, vfs.TypeLnk)
}

// wantGone requires every call given h, the handle that an object of type typ
// had before it was gone, to fail with ErrStale. A Commit is tried for a regular
// file alone: what it answers for another object's handle is open (issue #173).
// The Renames into and out of a directory that is gone name the commit file and
// the root directory, which must not change. That Read, ReadLink, a Write of one byte
// and ReadDir with plus give ErrStale for a directory, and no other refusal first, is
// ADR 0017 section 6, L1.
func (e *env) wantGone(what string, h vfs.Handle, typ vfs.FileType) {
	e.t.Helper()
	root := e.root()
	live, liveBefore := e.lookup(root, commitFileName)
	rootBefore := e.dirState(root)
	calls := []namedCall{
		{"GetAttr", func() error {
			_, err := e.fs.GetAttr(e.ctx, h)
			return err
		}},
		{"SetAttr", func() error {
			_, err := e.fs.SetAttr(e.ctx, callerOwner, h, vfs.SetAttr{Mode: ptr(uint32(0o600))})
			return err
		}},
		{"Access", func() error {
			_, err := e.fs.Access(e.ctx, callerOwner, h, vfs.AccessRead)
			return err
		}},
		{"FSStat", func() error {
			_, err := e.fs.FSStat(e.ctx, h)
			return err
		}},
	}
	switch typ {
	case vfs.TypeReg:
		calls = append(calls,
			namedCall{"Commit", func() error { return e.fs.Commit(e.ctx, h, 0, 0) }},
			namedCall{"Read", func() error {
				_, _, err := e.fs.Read(e.ctx, callerOwner, h, 0, 4)
				return err
			}},
			namedCall{"Write", func() error {
				_, _, err := e.fs.Write(e.ctx, callerOwner, h, 0, []byte("x"), vfs.Unstable)
				return err
			}})
	case vfs.TypeLnk:
		calls = append(calls, namedCall{"ReadLink", func() error {
			_, err := e.fs.ReadLink(e.ctx, h)
			return err
		}})
	case vfs.TypeDir:
		calls = append(calls,
			namedCall{"Lookup", func() error {
				_, _, err := e.fs.Lookup(e.ctx, callerOwner, h, "name")
				return err
			}},
			namedCall{"ReadDir", func() error {
				_, _, _, err := e.fs.ReadDir(e.ctx, callerOwner, h, 0, zeroVerf, largeMax, false)
				return err
			}},
			namedCall{"Create", func() error {
				_, _, err := e.fs.Create(e.ctx, callerOwner, h, "name", vfs.SetAttr{}, true)
				return err
			}},
			namedCall{"Create without excl", func() error {
				_, _, err := e.fs.Create(e.ctx, callerOwner, h, "name", vfs.SetAttr{}, false)
				return err
			}},
			namedCall{"CreateExclusive", func() error {
				_, _, err := e.fs.CreateExclusive(e.ctx, callerOwner, h, "name", verfA)
				return err
			}},
			namedCall{"Mkdir", func() error {
				_, _, err := e.fs.Mkdir(e.ctx, callerOwner, h, "name", vfs.SetAttr{})
				return err
			}},
			namedCall{"Symlink", func() error {
				_, _, err := e.fs.Symlink(e.ctx, callerOwner, h, "name", "target", vfs.SetAttr{})
				return err
			}},
			namedCall{"Remove", func() error { return e.fs.Remove(e.ctx, callerOwner, h, "name") }},
			namedCall{"Rmdir", func() error { return e.fs.Rmdir(e.ctx, callerOwner, h, "name") }},
			namedCall{"Rename out of it", func() error {
				return e.fs.Rename(e.ctx, callerOwner, h, "name", root, "taken")
			}},
			namedCall{"Rename into it", func() error {
				return e.fs.Rename(e.ctx, callerOwner, root, commitFileName, h, "name")
			}},
			namedCall{"ReadDir with plus by root (ADR 0017 section 6, L1)", func() error {
				_, _, _, err := e.fs.ReadDir(e.ctx, callerRoot, h, 0, zeroVerf, largeMax, true)
				return err
			}},
			namedCall{"Read by root (ADR 0017 section 6, L1)", func() error {
				_, _, err := e.fs.Read(e.ctx, callerRoot, h, 0, 1)
				return err
			}},
			namedCall{"ReadLink (ADR 0017 section 6, L1)", func() error {
				_, err := e.fs.ReadLink(e.ctx, h)
				return err
			}},
			namedCall{"Write by root (ADR 0017 section 6, L1)", func() error {
				_, _, err := e.fs.Write(e.ctx, callerRoot, h, 0, []byte("x"), vfs.Unstable)
				return err
			}})
	}
	for _, nc := range calls {
		wantStatus(e.t, what+": "+nc.name+" with its old handle", nc.call(), vfs.ErrStale)
	}
	e.wantAttr(what+": after the calls with its old handle, a live file", live, liveBefore)
	e.wantDir(what+": after the calls with its old handle, the root", root, rootBefore)
}

// testHandleAfterReuse: an object's old handle never reaches another object,
// though many have been made since and may have taken its place in the backend's
// tables: "no call given it ever reaches another object, not even one that has
// taken over the first one's FileID. That holds once the object is gone, after a
// restart". With a restart, the removal is committed first.
//
// Source: the Handle doc comment; the Remove doc comment, "From then on every
// method given the object's handle fails, with ErrStale"; docs/DESIGN.md section
// 4, the text on generation.
func testHandleAfterReuse(t *testing.T, b backend) {
	for _, restart := range []bool{false, true} {
		t.Run(fmt.Sprintf("restart %v", restart), func(t *testing.T) {
			e := newEnv(t, b)
			root := e.root()
			gone := []struct {
				name string
				h    vfs.Handle
				typ  vfs.FileType
			}{
				{"a removed file", e.createWith(callerOwner, root, "file", 0o644, []byte("old")), vfs.TypeReg},
				{"a replaced file", e.createWith(callerOwner, root, "replaced", 0o644, []byte("old")), vfs.TypeReg},
				{"a removed link", e.symlink(callerOwner, root, "link", "old"), vfs.TypeLnk},
				{"a removed directory", e.mkdir(callerOwner, root, "dir", 0o755), vfs.TypeDir},
			}
			e.create(callerOwner, root, "moving", 0o644)
			if restart {
				e.commit()
			}
			e.must("Remove of a file", e.fs.Remove(e.ctx, callerOwner, root, "file"))
			e.must("Remove of a link", e.fs.Remove(e.ctx, callerOwner, root, "link"))
			e.must("Rmdir", e.fs.Rmdir(e.ctx, callerOwner, root, "dir"))
			e.must("Rename", e.fs.Rename(e.ctx, callerOwner, root, "moving", root, "replaced"))
			if restart {
				e.commit()
				e.crash()
				e.openWritable()
			}

			made := e.makeNewObjects()
			for _, obj := range gone {
				e.wantGone(obj.name+", after new objects were made", obj.h, obj.typ)
			}
			e.wantNewObjects(made)
		})
	}
}

// newObject is one of the objects that makeNewObjects makes. Its typ is what was
// made, and not what GetAttr reported.
type newObject struct {
	name string
	typ  vfs.FileType
	h    vfs.Handle
	attr vfs.Attr
}

// makeNewObjects makes 64 objects in the root directory, so many that some may
// take the place of objects that are gone: files that hold their own names, links
// to their own names, and empty directories.
func (e *env) makeNewObjects() []newObject {
	e.t.Helper()
	var made []newObject
	for i := range 64 {
		o := newObject{name: fmt.Sprintf("new-%d", i)}
		switch i % 4 {
		case 0, 1:
			o.typ = vfs.TypeReg
			o.h = e.createWith(callerOwner, e.root(), o.name, 0o644, []byte(o.name))
		case 2:
			o.typ = vfs.TypeLnk
			o.h = e.symlink(callerOwner, e.root(), o.name, o.name)
		case 3:
			o.typ = vfs.TypeDir
			o.h = e.mkdir(callerOwner, e.root(), o.name, 0o755)
		}
		o.attr = e.getAttr(o.h)
		if o.attr.Type != o.typ {
			e.t.Errorf("GetAttr of %q reports type %d, want %d", o.name, o.attr.Type, o.typ)
		}
		made = append(made, o)
	}
	return made
}

// wantNewObjects requires calls with old handles to have left every object of
// made as it was.
func (e *env) wantNewObjects(made []newObject) {
	e.t.Helper()
	for _, o := range made {
		what := "after calls with old handles, " + o.name
		e.wantAttr(what, o.h, o.attr)
		switch o.typ {
		default:
			e.t.Fatalf("the harness is at fault: %s was made with type %d", o.name, o.typ)
		case vfs.TypeReg:
			e.wantContents(what, o.h, []byte(o.name))
		case vfs.TypeLnk:
			target, err := e.fs.ReadLink(e.ctx, o.h)
			e.must("ReadLink", err)
			if target != o.name {
				e.t.Errorf("%s has the target %q, want %q", what, target, o.name)
			}
		case vfs.TypeDir:
			if got := e.entries(o.h); len(got) != 0 {
				e.t.Errorf("%s, an empty directory, lists %v", what, got)
			}
		}
	}
}

// testHandleOfARemovedDirectory: "a directory always is [gone] once its name
// goes, since it has no other", so nothing can be found or made in it.
//
// Source: the Remove doc comment; ADR 0017 section 1.
func testHandleOfARemovedDirectory(t *testing.T, b backend) {
	e := newEnv(t, b)
	root := e.root()
	dir := e.mkdir(callerOwner, root, "dir", 0o755)
	e.must("Rmdir", e.fs.Rmdir(e.ctx, callerOwner, root, "dir"))
	e.wantAbsent(root, "dir")
	e.wantGone("the removed directory", dir, vfs.TypeDir)
}

// testRenameOntoAnExistingName: Rename takes away "the target name it replaces,
// if one exists", so the replaced object is gone, and "The object Rename moves
// keeps its handle."
//
// Source: the Rename doc comment; ADR 0017 sections 1 and 3.
func testRenameOntoAnExistingName(t *testing.T, b backend) {
	e := newEnv(t, b)
	root := e.root()
	moving := e.createWith(callerOwner, root, "moving", 0o644, []byte("moving"))
	replaced := e.createWith(callerOwner, root, "replaced", 0o644, []byte("replaced"))
	id := e.getAttr(moving).FileID
	e.must("Rename onto a file", e.fs.Rename(e.ctx, callerOwner, root, "moving", root, "replaced"))
	e.wantGone("the replaced file", replaced, vfs.TypeReg)
	e.wantMoved(root, "moving", "replaced", moving, id)
	e.wantContents("the moved file, by its old handle", moving, []byte("moving"))

	movingDir := e.mkdir(callerOwner, root, "moving-dir", 0o755)
	e.create(callerOwner, movingDir, "child", 0o644)
	emptyDir := e.mkdir(callerOwner, root, "empty-dir", 0o755)
	id = e.getAttr(movingDir).FileID
	e.must("Rename onto an empty directory",
		e.fs.Rename(e.ctx, callerOwner, root, "moving-dir", root, "empty-dir"))
	e.wantGone("the replaced directory", emptyDir, vfs.TypeDir)
	e.wantMoved(root, "moving-dir", "empty-dir", movingDir, id)
	e.lookup(movingDir, "child")
}

// wantMoved requires the object h, whose file id is id, to have moved from
// oldName to newName in dir and to have kept its handle and its file id.
func (e *env) wantMoved(dir vfs.Handle, oldName, newName string, h vfs.Handle, id uint64) {
	e.t.Helper()
	e.wantAbsent(dir, oldName)
	if got := e.getAttr(h).FileID; got != id {
		e.t.Errorf("after a Rename the moved object's handle has file id %d, want %d", got, id)
	}
	if _, a := e.lookup(dir, newName); a.FileID != id {
		e.t.Errorf("Lookup of %q finds file id %d, want the moved object's, %d", newName, a.FileID, id)
	}
}

// testRenameOntoNotEmpty: "a Rename of a directory onto one [that has entries],
// fail[s] with ErrNotEmpty and change[s] nothing", within one parent and between
// two.
//
// Source: the Remove doc comment; ADR 0026 section 2.
func testRenameOntoNotEmpty(t *testing.T, b backend) {
	for _, between := range []bool{false, true} {
		t.Run(fmt.Sprintf("between parents %v", between), func(t *testing.T) {
			e := newEnv(t, b)
			from := e.mkdir(callerOwner, e.root(), "from", 0o755)
			to := from
			if between {
				to = e.mkdir(callerOwner, e.root(), "to", 0o755)
			}
			moving := e.mkdir(callerOwner, from, "moving", 0o755)
			target := e.mkdir(callerOwner, to, "target", 0o755)
			data := []byte("data")
			child := e.createWith(callerOwner, target, "child", 0o644, data)
			childBefore := e.getAttr(child)
			dirs := []struct {
				name string
				h    vfs.Handle
			}{{"the source's parent", from}, {"the target's parent", to}, {"the source", moving}, {"the target", target}}
			var before []dirState
			for _, d := range dirs {
				before = append(before, e.dirState(d.h))
			}

			err := e.fs.Rename(e.ctx, callerOwner, from, "moving", to, "target")
			wantStatus(t, "Rename of a directory onto one that has entries", err, vfs.ErrNotEmpty)
			for i, d := range dirs {
				e.wantDir("after the refused Rename, "+d.name, d.h, before[i])
			}
			e.wantAttr("after the refused Rename, the child", child, childBefore)
			e.wantContents("after the refused Rename, the child", child, data)
		})
	}
}

// testRenameOntoAnotherKind: "A Rename of a directory onto an object that is not
// one, or of such an object onto a directory, empty or not, fails and changes
// nothing. Its status is open", so the test takes any error.
//
// Source: the Remove doc comment.
func testRenameOntoAnotherKind(t *testing.T, b backend) {
	e := newEnv(t, b)
	root := e.root()
	data := []byte("data")
	file := e.createWith(callerOwner, root, "file", 0o644, data)
	empty := e.mkdir(callerOwner, root, "empty", 0o755)
	full := e.mkdir(callerOwner, root, "full", 0o755)
	e.create(callerOwner, full, "child", 0o644)
	before := e.dirState(root)
	fileBefore := e.getAttr(file)
	emptyBefore, fullBefore := e.dirState(empty), e.dirState(full)

	for _, names := range [][2]string{{"file", "empty"}, {"file", "full"}, {"empty", "file"}, {"full", "file"}} {
		what := fmt.Sprintf("Rename of %q onto %q", names[0], names[1])
		if err := e.fs.Rename(e.ctx, callerOwner, root, names[0], root, names[1]); err == nil {
			t.Errorf("%s returned nil, want an error", what)
		}
		e.wantDir("after "+what, root, before)
		e.wantDir("after "+what+", \"empty\"", empty, emptyBefore)
		e.wantDir("after "+what+", \"full\"", full, fullBefore)
		e.wantAttr("after "+what+", \"file\"", file, fileBefore)
		e.wantContents("after "+what+", \"file\"", file, data)
	}
}

// testRenameOntoItself: "A Rename of a name onto itself that is not refused
// returns nil and changes nothing". Whether it needs permission on the directory
// is open, so the caller has it.
//
// Source: the Remove doc comment; RFC 1813 section 3.3.14; ADR 0026 section 2.
func testRenameOntoItself(t *testing.T, b backend) {
	e := newEnv(t, b)
	root := e.root()
	objects := []struct {
		name string
		h    vfs.Handle
	}{
		{"file", e.create(callerOwner, root, "file", 0o644)},
		{"dir", e.mkdir(callerOwner, root, "dir", 0o755)},
	}
	before := e.dirState(root)
	for _, obj := range objects {
		what := fmt.Sprintf("Rename of %q onto itself", obj.name)
		attr := e.getAttr(obj.h)
		if err := e.fs.Rename(e.ctx, callerOwner, root, obj.name, root, obj.name); err != nil {
			t.Errorf("%s: %v, want no error", what, err)
		}
		e.wantAttr("after "+what, obj.h, attr)
		e.wantDir("after "+what, root, before)
		h, _ := e.lookup(root, obj.name)
		wantSame(t, "after "+what+", Lookup", h, obj.h)
	}
}

// testRmdirNotEmpty: "Rmdir refuses a directory that has entries".
//
// Source: ADR 0017 section 1, and the status in its Assumption 9.
func testRmdirNotEmpty(t *testing.T, b backend) {
	e := newEnv(t, b)
	root := e.root()
	dir := e.mkdir(callerOwner, root, "dir", 0o755)
	child := e.createWith(callerOwner, dir, "child", 0o644, []byte("data"))
	before := e.dirState(root)
	dirBefore := e.dirState(dir)
	err := e.fs.Rmdir(e.ctx, callerOwner, root, "dir")
	wantStatus(t, "Rmdir of a directory that is not empty", err, vfs.ErrNotEmpty)
	e.wantDir("after the refused Rmdir, the parent", root, before)
	e.wantDir("after the refused Rmdir", dir, dirBefore)
	e.wantContents("after the refused Rmdir, the child", child, []byte("data"))
}

// testLinkCounts: a regular file or a symbolic link has a link count of 1, and a
// directory, the root included, has 2 plus 1 for each subdirectory, through
// Mkdir, Rmdir and a Rename between parents.
//
// Source: docs/DESIGN.md section 4, the nlink table and the list below it; ADR
// 0017 section 3, R1 to R3.
func testLinkCounts(t *testing.T, b backend) {
	e := newEnv(t, b)
	root := e.root()
	want := func(when, name string, h vfs.Handle, n uint32) {
		t.Helper()
		if got := e.getAttr(h).NLink; got != n {
			t.Errorf("%s: the link count of %s is %d, want %d", when, name, got, n)
		}
	}
	want("with no subdirectory", "the root directory", root, 2)

	p := e.mkdir(callerOwner, root, "p", 0o755)
	q := e.mkdir(callerOwner, root, "q", 0o755)
	want("after two Mkdirs", "the root directory", root, 4)
	want("after Mkdir", "a new directory", p, 2)

	file := e.create(callerOwner, p, "file", 0o644)
	link := e.symlink(callerOwner, p, "link", "target")
	want("after Create", "a file", file, 1)
	want("after Symlink", "a symbolic link", link, 1)
	want("after a Create and a Symlink in it", "p", p, 2)

	sub := e.mkdir(callerOwner, p, "sub", 0o755)
	want("after a Mkdir in it", "p", p, 3)
	want("after a Mkdir elsewhere", "q", q, 2)
	want("after a Mkdir two levels down", "the root directory", root, 4)

	e.must("Rename within a parent", e.fs.Rename(e.ctx, callerOwner, p, "sub", p, "sub2"))
	want("after a Rename within it", "p", p, 3)
	e.must("Rename between parents", e.fs.Rename(e.ctx, callerOwner, p, "sub2", q, "sub"))
	want("after a Rename out of it", "p", p, 2)
	want("after a Rename into it", "q", q, 3)
	want("after its own Rename", "the moved directory", sub, 2)
	e.must("Rename of a file", e.fs.Rename(e.ctx, callerOwner, p, "file", q, "file"))
	want("after a file moved out of it", "p", p, 2)
	want("after a file moved into it", "q", q, 3)
	want("after its own Rename", "the moved file", file, 1)

	e.must("Rmdir", e.fs.Rmdir(e.ctx, callerOwner, q, "sub"))
	want("after a Rmdir in it", "q", q, 2)
	e.must("Remove", e.fs.Remove(e.ctx, callerOwner, p, "link"))
	want("after a Remove in it", "p", p, 2)
	e.must("Rmdir", e.fs.Rmdir(e.ctx, callerOwner, root, "p"))
	want("after a Rmdir in it", "the root directory", root, 3)
}

// testStickyDirectory: in a directory whose mode has 01000 set, "a call takes an
// entry's name out of the directory only if its caller is root, owns the
// directory, or owns the object the entry names", and any other caller with
// write and search permission is refused with ErrPerm and changes nothing. That
// holds for a Rename whose other directory anyone may change.
//
// Source: ADR 0026 sections 1, 3 and 4; the Remove doc comment.
func testStickyDirectory(t *testing.T, b backend) {
	e := newEnv(t, b)
	open := e.mkdir(callerOwner, e.root(), "open", 0o777)
	own := e.create(callerMember, open, "own", 0o644)
	openBefore, ownBefore := e.dirState(open), e.getAttr(own)
	dir := e.mkdir(callerOwner, e.root(), "shared", 0o1777)
	entry := e.create(callerOther, dir, "entry", 0o666)
	e.mkdir(callerOther, dir, "entry-dir", 0o777)
	e.create(callerMember, dir, "mine", 0o644)
	before := e.dirState(dir)
	entryBefore := e.getAttr(entry)
	refused := []namedCall{
		{"Remove", func() error { return e.fs.Remove(e.ctx, callerMember, dir, "entry") }},
		{"Rmdir", func() error { return e.fs.Rmdir(e.ctx, callerMember, dir, "entry-dir") }},
		{"Rename of it", func() error {
			return e.fs.Rename(e.ctx, callerMember, dir, "entry", dir, "taken")
		}},
		{"Rename onto it", func() error {
			return e.fs.Rename(e.ctx, callerMember, dir, "mine", dir, "entry")
		}},
		{"Rename of it into an open directory", func() error {
			return e.fs.Rename(e.ctx, callerMember, dir, "entry", open, "taken")
		}},
		{"Rename onto it from an open directory", func() error {
			return e.fs.Rename(e.ctx, callerMember, open, "own", dir, "entry")
		}},
	}
	for _, nc := range refused {
		what := "a third user's " + nc.name + ", another's entry in a sticky directory"
		wantStatus(t, what, nc.call(), vfs.ErrPerm)
		e.wantDir("after "+what, dir, before)
		e.wantAttr("after "+what+": the entry", entry, entryBefore)
		e.wantDir("after "+what+": the open directory", open, openBefore)
		e.wantAttr("after "+what+": the caller's file in it", own, ownBefore)
	}

	allowed := []struct {
		name string
		c    vfs.Caller
	}{
		{"the entry's owner", callerOther},
		{"the directory's owner", callerOwner},
		{"root", callerRoot},
	}
	for i, a := range allowed {
		removed := fmt.Sprintf("removed-%d", i)
		moved := fmt.Sprintf("moved-%d", i)
		replaced := fmt.Sprintf("replaced-%d", i)
		source := fmt.Sprintf("source-%d", i)
		e.create(callerOther, dir, removed, 0o644)
		e.create(callerOther, dir, moved, 0o644)
		e.create(callerOther, dir, replaced, 0o644)
		src := e.create(a.c, dir, source, 0o644)
		id := e.getAttr(src).FileID

		e.must(a.name+"'s Remove", e.fs.Remove(e.ctx, a.c, dir, removed))
		e.wantAbsent(dir, removed)
		e.must(a.name+"'s Rename of the entry", e.fs.Rename(e.ctx, a.c, dir, moved, dir, moved+"-new"))
		e.wantAbsent(dir, moved)
		e.lookup(dir, moved+"-new")
		e.must(a.name+"'s Rename onto the entry", e.fs.Rename(e.ctx, a.c, dir, source, dir, replaced))
		e.wantMoved(dir, source, replaced, src, id)
	}
}
