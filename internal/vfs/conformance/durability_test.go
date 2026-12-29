package conformance

import (
	"bytes"
	"errors"
	"fmt"
	"sync"
	"testing"

	"strata/internal/vfs"
)

// Group E: Commit, and what survives a crash.
//
// Nothing here tests that an uncommitted change is absent after a crash where
// namespaceDurableOnReturn is false. The contract says that a call "may" return
// before its change is durable, so it promises nothing either way.
var durabilityTests = []conformanceTest{
	{"CrashLosesWhatWasNotStored", testCrashControl},
	{"CommitMakesEveryChangeDurable", testCommitMakesEveryChangeDurable},
	{"CommitOfAnotherFileMakesEachChangeDurable", testCommitOfAnotherFile},
	{"CommitsDuringChanges", testCommitsDuringChanges},
	{"StableWriteMakesEveryChangeDurable", testStableWriteMakesEveryChangeDurable},
	{"NamespaceChangeIsDurableOnReturn", testNamespaceChangeIsDurableOnReturn},
	{"CommitOfARemovedFile", testCommitOfARemovedFile},
	{"HandleOfAnObjectThatACrashUndid", testHandleOfAnUndoneObject},
	{"HandlesSurviveARestart", testHandlesSurviveARestart},
	{"HandleAfterACrashDuringARemoval", testHandleOfAnUndoneRemoval},
	{"CommitOfTheWrittenFile", testCommitOfTheWrittenFile},
	{"NewFilesystemThatNeverChanged", testNewFilesystemThatNeverChanged},
}

// testCommitOfTheWrittenFile: a Commit through a file's own handle, after an
// Unstable Write to it, makes the bytes and the size durable, and the file itself
// if that is new. "A Commit that returns nil has made durable every change, to
// any object, whose call returned nil before the Commit began, whatever h, off
// and count name." So the Create is durable too, and so are the bytes outside the
// range that the Commit names.
//
// Source: the Commit doc comment.
func testCommitOfTheWrittenFile(t *testing.T, b backend) {
	ranges := []struct {
		name  string
		off   uint64
		count uint32
	}{
		{"the whole file", 0, 0},
		{"a part of the written bytes", 5000, 100},
	}
	for _, isNew := range []bool{false, true} {
		for _, r := range ranges {
			t.Run(fmt.Sprintf("new file %v, Commit of %s", isNew, r.name), func(t *testing.T) {
				e := newEnv(t, b)
				h := e.create(callerOwner, e.root(), "file", 0o644)
				if !isNew {
					e.commit()
				}
				data := patterned(6, 10000)
				e.write(callerOwner, h, 0, data, vfs.Unstable)
				e.must("Commit through the written file's handle", e.fs.Commit(e.ctx, h, r.off, r.count))
				e.crash()
				e.openReadOnly()
				h, _ = e.lookup(e.root(), "file")
				e.wantContents("after a Commit of the written file and a crash", h, data)
			})
		}
	}
}

// testNewFilesystemThatNeverChanged: a filesystem in which nothing was made has
// an empty root directory with a link count of 2, and closes and reopens as it
// was, with the same root handle: "FS.Root always returns the same handle."
//
// Source: the Handle doc comment; docs/DESIGN.md section 4, the nlink table.
func testNewFilesystemThatNeverChanged(t *testing.T, b backend) {
	e := newBareEnv(t, b)
	root := e.root()
	check := func(when string) {
		t.Helper()
		wantSame(t, when+", Root", e.root(), root)
		// A listing that does not reach eof ends the test.
		if got := e.entries(e.root()); len(got) != 0 {
			t.Errorf("%s: the root directory lists %v, want nothing", when, got)
		}
		if n := e.getAttr(e.root()).NLink; n != 2 {
			t.Errorf("%s: the root directory's link count is %d, want 2", when, n)
		}
	}
	check("when new")
	e.close()
	e.openWritable()
	check("after a close and a writable reopen")
	e.close()
	e.openReadOnly()
	check("after a close and a read-only reopen")
}

// testHandlesSurviveARestart: "Once the object's creation is durable, that holds
// after a restart and after a crash too: no call fails because it is given the
// old handle. [...] An object has one handle, so every call that returns it
// returns the same bytes, before a restart and after it. [...] FS.Root always
// returns the same handle."
//
// Source: the Handle doc comment.
func testHandlesSurviveARestart(t *testing.T, b backend) {
	ends := []struct {
		name string
		end  func(e *env)
	}{{"a crash", (*env).crash}, {"a close", (*env).close}}
	opens := []struct {
		name string
		open func(e *env)
	}{{"a writable reopen", (*env).openWritable}, {"a read-only reopen", (*env).openReadOnly}}

	for _, end := range ends {
		for _, open := range opens {
			when := "after " + end.name + " and " + open.name
			t.Run(when, func(t *testing.T) {
				e := newEnv(t, b)
				root := e.root()
				data := []byte("contents")
				dir := e.mkdir(callerOwner, root, "dir", 0o755)
				objects := []struct {
					name string
					dir  vfs.Handle
					h    vfs.Handle
					typ  vfs.FileType
				}{
					{"file", root, e.createWith(callerOwner, root, "file", 0o644, data), vfs.TypeReg},
					{"renamed", root, e.createWith(callerOwner, root, "old-name", 0o644, data), vfs.TypeReg},
					{"link", root, e.symlink(callerOwner, root, "link", "the/target"), vfs.TypeLnk},
					{"dir", root, dir, vfs.TypeDir},
					{"inside", dir, e.createWith(callerOwner, dir, "inside", 0o644, data), vfs.TypeReg},
				}
				e.must("Rename", e.fs.Rename(e.ctx, callerOwner, root, "old-name", root, "renamed"))
				e.commit()
				end.end(e)
				open.open(e)

				wantSame(t, when+", Root", e.root(), root)
				for _, obj := range objects {
					what := when + ", " + obj.name
					a, err := e.fs.GetAttr(e.ctx, obj.h)
					if err != nil {
						t.Errorf("%s: GetAttr of the old handle: %v, want no error", what, err)
						continue
					}
					if a.Type != obj.typ {
						t.Errorf("%s: the old handle has type %d, want %d", what, a.Type, obj.typ)
					}
					h, _, err := e.fs.Lookup(e.ctx, callerOwner, obj.dir, obj.name)
					if err != nil {
						t.Errorf("%s: Lookup in the old handle of its directory: %v, want no error", what, err)
					} else {
						wantSame(t, what+": Lookup", h, obj.h)
					}
					if _, ok := e.entries(obj.dir)[obj.name]; !ok {
						t.Errorf("%s: ReadDir of the old handle of its directory does not list it", what)
					}
					switch obj.typ {
					case vfs.TypeReg:
						e.wantContents(what+", by its old handle", obj.h, data)
					case vfs.TypeLnk:
						target, err := e.fs.ReadLink(e.ctx, obj.h)
						if err != nil || target != "the/target" {
							t.Errorf("%s: ReadLink of the old handle returned %q and %v, want %q and nil", what, target, err,
								"the/target")
						}
					}
				}
			})
		}
	}
}

// testHandleOfAnUndoneRemoval: a handle's rule "holds as well for an object whose
// removal a crash undid". Nothing promises that the crash undoes a removal, so
// the test looks: where the name is there, the handle works as before, and where
// it is not, the object is gone.
//
// Source: the Handle doc comment; the Remove doc comment for ErrStale.
func testHandleOfAnUndoneRemoval(t *testing.T, b backend) {
	e := newEnv(t, b)
	data := []byte("contents")
	h := e.createWith(callerOwner, e.root(), "file", 0o644, data)
	e.commit()
	e.must("Remove", e.fs.Remove(e.ctx, callerOwner, e.root(), "file"))
	e.crash()
	e.openWritable()
	found, _, err := e.fs.Lookup(e.ctx, callerOwner, e.root(), "file")
	if errors.Is(err, vfs.ErrNoEnt) {
		e.wantGone("the file whose removal outlived the crash", h, vfs.TypeReg)
		return
	}
	e.must("Lookup after a crash", err)
	wantSame(t, "Lookup of a file whose removal a crash undid", found, h)
	e.wantContents("a file whose removal a crash undid, by its old handle", h, data)
}

// testHandleOfAnUndoneObject: "no call given it ever reaches another object [...]
// That holds [...] after a crash that undid the call that made the object,
// whatever is made afterwards. A call given the handle of an object that a crash
// undid fails as one given the handle of an object that is gone".
//
// Nothing promises that the crash undoes a creation, so the test looks: where the
// name is still there, its old handle names that object or fails.
//
// There are two crashes, with objects made before each and no Commit between
// them. What tells objects apart may itself be something that a crash takes back,
// such as a count of mounts that only a Commit stores, and that shows only once
// two mounts start from the same stored state.
//
// Source: the Handle doc comment, with "If two file handles from the same server
// are equal, they must refer to the same file"; the Remove doc comment for
// ErrStale; docs/DESIGN.md section 4, the text on generation.
func testHandleOfAnUndoneObject(t *testing.T, b backend) {
	type object struct {
		name string
		h    vfs.Handle
		typ  vfs.FileType
	}
	e := newEnv(t, b)
	e.create(callerOwner, e.root(), "committed", 0o644)
	e.commit()
	var undone []object
	for _, set := range []string{"first", "second"} {
		file, link, dir := set+"-file", set+"-link", set+"-dir"
		undone = append(undone,
			object{file, e.create(callerOwner, e.root(), file, 0o644), vfs.TypeReg},
			object{link, e.symlink(callerOwner, e.root(), link, "target"), vfs.TypeLnk},
			object{dir, e.mkdir(callerOwner, e.root(), dir, 0o755), vfs.TypeDir})
		e.crash()
		e.openWritable()
	}
	made := e.makeNewObjects()

	owner := make(map[string]string)
	unique := func(name string, h vfs.Handle) {
		if other, dup := owner[string(h)]; dup {
			t.Errorf("%s and %s, two objects, got the same handle, %x", other, name, h)
		}
		owner[string(h)] = name
	}
	for _, obj := range undone {
		unique(obj.name, obj.h)
	}
	for _, obj := range made {
		unique(obj.name, obj.h)
	}

	for _, obj := range undone {
		_, found, err := e.fs.Lookup(e.ctx, callerOwner, e.root(), obj.name)
		if errors.Is(err, vfs.ErrNoEnt) {
			e.wantGone("after a crash undid its creation, "+obj.name, obj.h, obj.typ)
			continue
		}
		e.must(fmt.Sprintf("Lookup of %q after a crash", obj.name), err)
		if a, err := e.fs.GetAttr(e.ctx, obj.h); err == nil && a.FileID != found.FileID {
			t.Errorf("after a crash the old handle of %q reaches file id %d, and the name has %d", obj.name, a.FileID,
				found.FileID)
		}
	}
	e.wantNewObjects(made)
}

// change is one change to the root directory or to an object in it. Each works
// on names of its own, so that all of them can be made in one filesystem.
type change struct {
	name string

	// onReturn is set for the calls of ADR 0061 section 10's first row, which are
	// all but Write: a backend may declare that they are durable on return.
	onReturn bool

	// setup makes what the change needs, and may be nil. It is committed.
	setup func(e *env)

	// apply makes the change, which must succeed.
	apply func(e *env)

	// check requires the change to be there.
	check func(e *env)
}

// changes returns one of each change that the Commit doc comment names.
func changes() []change {
	contents := []byte("contents")
	return []change{
		{
			"Create", true, nil,
			func(e *env) { e.create(callerOwner, e.root(), "created", 0o640) },
			func(e *env) { e.wantObject("created", vfs.TypeReg, 0o640) },
		},
		{
			"Mkdir", true, nil,
			func(e *env) { e.mkdir(callerOwner, e.root(), "made", 0o750) },
			func(e *env) { e.wantObject("made", vfs.TypeDir, 0o750) },
		},
		{
			"Symlink", true, nil,
			func(e *env) { e.symlink(callerOwner, e.root(), "linked", "the/target") },
			func(e *env) {
				h, _ := e.lookup(e.root(), "linked")
				target, err := e.fs.ReadLink(e.ctx, h)
				e.must("ReadLink", err)
				if target != "the/target" {
					e.t.Errorf("the link's target is %q, want %q", target, "the/target")
				}
			},
		},
		{
			"Rename", true,
			func(e *env) { e.createWith(callerOwner, e.root(), "old-name", 0o644, contents) },
			func(e *env) {
				e.must("Rename", e.fs.Rename(e.ctx, callerOwner, e.root(), "old-name", e.root(), "new-name"))
			},
			func(e *env) {
				e.wantAbsent(e.root(), "old-name")
				h, _ := e.lookup(e.root(), "new-name")
				e.wantContents("the renamed file", h, contents)
			},
		},
		{
			"Remove", true,
			func(e *env) { e.createWith(callerOwner, e.root(), "removed", 0o644, contents) },
			func(e *env) { e.must("Remove", e.fs.Remove(e.ctx, callerOwner, e.root(), "removed")) },
			func(e *env) { e.wantAbsent(e.root(), "removed") },
		},
		{
			"Rmdir", true,
			func(e *env) { e.mkdir(callerOwner, e.root(), "removed-dir", 0o755) },
			func(e *env) { e.must("Rmdir", e.fs.Rmdir(e.ctx, callerOwner, e.root(), "removed-dir")) },
			func(e *env) { e.wantAbsent(e.root(), "removed-dir") },
		},
		{
			"SetAttr", true,
			func(e *env) { e.create(callerOwner, e.root(), "chmodded", 0o644) },
			func(e *env) {
				h, _ := e.lookup(e.root(), "chmodded")
				e.chmod(h, 0o600)
			},
			func(e *env) { e.wantObject("chmodded", vfs.TypeReg, 0o600) },
		},
		{
			"CreateExclusive", true, nil,
			func(e *env) { e.createExclusive(callerOwner, e.root(), "exclusive", [8]byte{1, 2, 3}) },
			func(e *env) {
				if _, a := e.lookup(e.root(), "exclusive"); a.Type != vfs.TypeReg {
					e.t.Errorf("the file that CreateExclusive made has type %d, want %d", a.Type, vfs.TypeReg)
				}
			},
		},
		{
			"Unstable Write", false,
			func(e *env) { e.create(callerOwner, e.root(), "written", 0o644) },
			func(e *env) {
				h, _ := e.lookup(e.root(), "written")
				e.write(callerOwner, h, 0, contents, vfs.Unstable)
			},
			func(e *env) {
				h, _ := e.lookup(e.root(), "written")
				e.wantContents("the written file", h, contents)
			},
		},
	}
}

// wantObject requires the root directory to hold name, of type typ and mode
// mode.
func (e *env) wantObject(name string, typ vfs.FileType, mode uint32) {
	e.t.Helper()
	_, a := e.lookup(e.root(), name)
	if a.Type != typ || a.Mode != mode {
		e.t.Errorf("%q has type %d and mode %#o, want type %d and mode %#o", name, a.Type, a.Mode, typ, mode)
	}
}

// durableAfter makes every change, then calls makeDurable, crashes, and requires
// a fresh read-only FS to show every change.
func durableAfter(e *env, makeDurable func()) {
	e.t.Helper()
	all := changes()
	for _, ch := range all {
		if ch.setup != nil {
			ch.setup(e)
		}
	}
	e.commit()
	for _, ch := range all {
		ch.apply(e)
	}
	makeDurable()
	e.crash()
	e.openReadOnly()
	for _, ch := range all {
		ch.check(e)
	}
}

// testCommitMakesEveryChangeDurable: "A Commit that returns nil has made durable
// every change, to any object, whose call returned nil before the Commit began,
// whatever h, off and count name."
//
// Source: the Commit doc comment; ADR 0042 sections 1 and 6.
func testCommitMakesEveryChangeDurable(t *testing.T, b backend) {
	e := newEnv(t, b)
	durableAfter(e, e.commit)
}

// testCrashControl checks the harness and not the contract, which never promises
// that a change is lost. A crash hook that stored what was pending would make
// every other test here pass and prove nothing. So the backend's own entry makes
// a change that its configuration guarantees is not stored, and the crash must
// lose it.
//
// Source: none in the contract; the backend's unstoredWrite.
func testCrashControl(t *testing.T, b backend) {
	if b.unstoredWrite == nil {
		t.Fatalf("the harness is at fault: the entry for %s has no unstoredWrite", b.name)
	}
	e := newEnv(t, b)
	stored, pending := []byte("stored"), []byte("unsafe")
	h := e.createWith(callerOwner, e.root(), "file", 0o644, stored)
	e.commit()
	e.must("the harness's unstoredWrite", b.unstoredWrite(e.ctx, e.fs, h, pending))
	e.wantContents("before the crash", h, pending)
	e.crash()
	e.openReadOnly()
	h, _ = e.lookup(e.root(), "file")
	if got := e.read(callerRoot, h, 0, len(stored)+1); !bytes.Equal(got, stored) {
		t.Errorf("the harness is at fault, and the durability tests of %s prove nothing: after its crash hook the file "+
			"holds %q, want %q, since the bytes written last cannot have been stored by anything but the hook", b.name,
			got, stored)
	}
}

// testCommitOfAnotherFile: each change alone is durable after a Commit of a file
// that has no pending change, with an offset and a count that name a part of it:
// "every change, to any object, whose call returned nil before the Commit began,
// whatever h, off and count name."
//
// Source: the Commit doc comment; ADR 0042 section 7, N2.
func testCommitOfAnotherFile(t *testing.T, b backend) {
	for _, ch := range changes() {
		t.Run(ch.name, func(t *testing.T) {
			e := newEnv(t, b)
			unrelated := e.createWith(callerOwner, e.root(), "unrelated", 0o644, []byte("0123456789"))
			if ch.setup != nil {
				ch.setup(e)
			}
			e.commit()
			ch.apply(e)
			e.must("Commit of 5 bytes at 3 of an unrelated file", e.fs.Commit(e.ctx, unrelated, 3, 5))
			e.crash()
			e.openReadOnly()
			ch.check(e)
		})
	}
}

// testCommitsDuringChanges: workers write, read back and rename files of their
// own while another goroutine commits. Every call succeeds, every byte reads
// back, and after a last Commit and a crash every file has its name and its
// bytes. The race detector judges the rest.
//
// Source: the vfs.FS doc comment, "Implementations must be safe for concurrent
// use"; the Commit doc comment; ADR 0042 section 3, that a commit is never a
// mixture.
func testCommitsDuringChanges(t *testing.T, b backend) {
	const workers, perWorker, commits = 6, 10, 40
	e := newEnv(t, b)
	dir := e.mkdir(callerOwner, e.root(), "dir", 0o755)
	committed, _ := e.lookup(e.root(), commitFileName)
	contents := func(w, i int) []byte { return patterned(uint64(100*w+i), 3000+700*i) }
	finalName := func(w, i int) string { return fmt.Sprintf("final-%d-%d", w, i) }

	// makeFile runs on a worker's goroutine, so it returns its error. The file
	// gets its last third only after it has been renamed.
	makeFile := func(w, i int) error {
		want := contents(w, i)
		cut := len(want) * 2 / 3
		name := fmt.Sprintf("temporary-%d-%d", w, i)
		h, _, err := e.fs.Create(e.ctx, callerOwner, dir, name, vfs.SetAttr{}, true)
		if err != nil {
			return fmt.Errorf("Create of %q: %w", name, err)
		}
		if err := writeAll(e.ctx, e.fs, callerOwner, h, 0, want[:cut], vfs.Unstable); err != nil {
			return fmt.Errorf("%q: %w", name, err)
		}
		if err := e.fs.Rename(e.ctx, callerOwner, dir, name, dir, finalName(w, i)); err != nil {
			return fmt.Errorf("Rename of %q: %w", name, err)
		}
		if err := writeAll(e.ctx, e.fs, callerOwner, h, uint64(cut), want[cut:], vfs.Unstable); err != nil {
			return fmt.Errorf("%q: %w", finalName(w, i), err)
		}
		got, err := readAll(e.ctx, e.fs, callerOwner, h, 0, len(want)+1)
		if err != nil {
			return fmt.Errorf("%q: %w", finalName(w, i), err)
		}
		if !bytes.Equal(got, want) {
			return fmt.Errorf("%q read back %d bytes, want %d, and they first differ at byte %d", finalName(w, i),
				len(got), len(want), firstDiff(got, want))
		}
		return nil
	}

	var wg sync.WaitGroup
	start := make(chan struct{})
	for w := range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for i := range perWorker {
				if err := makeFile(w, i); err != nil {
					t.Errorf("worker %d: %v", w, err)
					return
				}
			}
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		<-start
		for range commits {
			if err := e.fs.Commit(e.ctx, committed, 0, 0); err != nil {
				t.Errorf("Commit while files change: %v", err)
				return
			}
		}
	}()
	close(start)
	wg.Wait()
	if t.Failed() {
		return
	}

	e.commit()
	e.crash()
	e.openReadOnly()
	dir, _ = e.lookup(e.root(), "dir")
	listed := e.entries(dir)
	if len(listed) != workers*perWorker {
		t.Errorf("after a crash the directory lists %d names, want %d", len(listed), workers*perWorker)
	}
	for w := range workers {
		for i := range perWorker {
			name := finalName(w, i)
			if _, ok := listed[name]; !ok {
				t.Errorf("after a crash the directory does not list %q", name)
				continue
			}
			h, _ := e.lookup(dir, name)
			e.wantContents("after a crash, "+name, h, contents(w, i))
		}
	}
}

// testStableWriteMakesEveryChangeDurable: "So has a Write of at least one byte
// asked for with DataSync or FileSync that returns nil, its own bytes included."
//
// Source: the Commit doc comment; ADR 0042 sections 2 and 6.
func testStableWriteMakesEveryChangeDurable(t *testing.T, b backend) {
	cases := []struct {
		name string
		how  vfs.Stability
	}{
		{"FileSync", vfs.FileSync},
		{"DataSync", vfs.DataSync},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t, b)
			unrelated := e.create(callerOwner, e.root(), "unrelated", 0o644)
			durableAfter(e, func() { e.write(callerOwner, unrelated, 0, []byte("x"), tc.how) })
			h, _ := e.lookup(e.root(), "unrelated")
			e.wantContents("the stable Write's own file", h, []byte("x"))
		})
	}
}

// testNamespaceChangeIsDurableOnReturn: where a backend declares it, "A SetAttr,
// Create, CreateExclusive, Mkdir, Symlink, Remove, Rmdir or Rename that returns
// nil has made its change durable", with no Commit. An Unstable Write is not one
// of them.
//
// Source: the Commit doc comment; ADR 0061 section 10, first row.
func testNamespaceChangeIsDurableOnReturn(t *testing.T, b backend) {
	if !b.caps.namespaceDurableOnReturn {
		t.Skipf("%s declares that a namespace change is durable only after a Commit or a stable Write", b.name)
	}
	for _, ch := range changes() {
		if !ch.onReturn {
			continue
		}
		t.Run(ch.name, func(t *testing.T) {
			e := newEnv(t, b)
			if ch.setup != nil {
				ch.setup(e)
			}
			e.commit()
			ch.apply(e)
			e.crash()
			e.openReadOnly()
			ch.check(e)
		})
	}
}

// testCommitOfARemovedFile: "From then on every method given the object's handle
// fails, with ErrStale unless it refuses the call for another reason first", and
// Commit has no other reason.
//
// Source: the Remove doc comment; ADR 0017 section 6, L1.
func testCommitOfARemovedFile(t *testing.T, b backend) {
	e := newEnv(t, b)
	root := e.root()
	h := e.createWith(callerOwner, root, "file", 0o644, []byte("data"))
	e.must("Commit of a live file", e.fs.Commit(e.ctx, h, 0, 0))
	e.must("Remove", e.fs.Remove(e.ctx, callerOwner, root, "file"))
	for _, count := range []uint32{0, 4} {
		err := e.fs.Commit(e.ctx, h, 0, count)
		wantStatus(t, fmt.Sprintf("Commit of %d bytes of a removed file", count), err, vfs.ErrStale)
	}
}
