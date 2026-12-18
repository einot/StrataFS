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
	{"RenameOntoAnExistingName", testRenameOntoAnExistingName},
	{"RmdirOfADirectoryThatIsNotEmpty", testRmdirNotEmpty},
	{"LinkCounts", testLinkCounts},
	{"StickyDirectory", testStickyDirectory},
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

	for _, obj := range []struct {
		name string
		h    vfs.Handle
	}{{"file", file}, {"link", link}} {
		calls := []namedCall{
			{"GetAttr", func() error {
				_, err := e.fs.GetAttr(e.ctx, obj.h)
				return err
			}},
			{"SetAttr", func() error {
				_, err := e.fs.SetAttr(e.ctx, callerOwner, obj.h, vfs.SetAttr{Mode: ptr(uint32(0o600))})
				return err
			}},
			{"Access", func() error {
				_, err := e.fs.Access(e.ctx, callerOwner, obj.h, vfs.AccessRead)
				return err
			}},
			{"Commit", func() error { return e.fs.Commit(e.ctx, obj.h, 0, 0) }},
		}
		for _, nc := range calls {
			wantStatus(t, fmt.Sprintf("%s of the removed %s", nc.name, obj.name), nc.call(), vfs.ErrStale)
		}
	}
	_, _, err := e.fs.Read(e.ctx, callerOwner, file, 0, 4)
	wantStatus(t, "Read of the removed file", err, vfs.ErrStale)
	_, _, err = e.fs.Write(e.ctx, callerOwner, file, 0, []byte("x"), vfs.Unstable)
	wantStatus(t, "Write to the removed file", err, vfs.ErrStale)
	_, err = e.fs.ReadLink(e.ctx, link)
	wantStatus(t, "ReadLink of the removed link", err, vfs.ErrStale)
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
	e.wantDirGone("after Rmdir", dir)
}

// wantDirGone requires the directory dir to be gone.
func (e *env) wantDirGone(what string, dir vfs.Handle) {
	e.t.Helper()
	_, err := e.fs.GetAttr(e.ctx, dir)
	wantStatus(e.t, what+": GetAttr of the directory", err, vfs.ErrStale)
	_, _, err = e.fs.Lookup(e.ctx, callerOwner, dir, "name")
	wantStatus(e.t, what+": Lookup in the directory", err, vfs.ErrStale)
	_, _, _, err = e.fs.ReadDir(e.ctx, callerOwner, dir, 0, zeroVerf, largeMax, false)
	wantStatus(e.t, what+": ReadDir of the directory", err, vfs.ErrStale)
	_, _, err = e.fs.Create(e.ctx, callerOwner, dir, "name", vfs.SetAttr{}, true)
	wantStatus(e.t, what+": Create in the directory", err, vfs.ErrStale)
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
	_, err := e.fs.GetAttr(e.ctx, replaced)
	wantStatus(t, "GetAttr of the replaced file", err, vfs.ErrStale)
	_, _, err = e.fs.Read(e.ctx, callerOwner, replaced, 0, 8)
	wantStatus(t, "Read of the replaced file", err, vfs.ErrStale)
	e.wantMoved(root, "moving", "replaced", moving, id)
	e.wantContents("the moved file, by its old handle", moving, []byte("moving"))

	movingDir := e.mkdir(callerOwner, root, "moving-dir", 0o755)
	e.create(callerOwner, movingDir, "child", 0o644)
	emptyDir := e.mkdir(callerOwner, root, "empty-dir", 0o755)
	id = e.getAttr(movingDir).FileID
	e.must("Rename onto an empty directory",
		e.fs.Rename(e.ctx, callerOwner, root, "moving-dir", root, "empty-dir"))
	e.wantDirGone("after a Rename onto it", emptyDir)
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
	want("in an empty filesystem", "the root directory", root, 2)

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
// write and search permission is refused with ErrPerm and changes nothing.
//
// Source: ADR 0026 sections 1, 3 and 4.
func testStickyDirectory(t *testing.T, b backend) {
	e := newEnv(t, b)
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
	}
	for _, nc := range refused {
		what := "a third user's " + nc.name + ", another's entry in a sticky directory"
		wantStatus(t, what, nc.call(), vfs.ErrPerm)
		e.wantDir("after "+what, dir, before)
		e.wantAttr("after "+what+": the entry", entry, entryBefore)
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
