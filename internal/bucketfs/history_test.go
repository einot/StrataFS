package bucketfs

// Random histories through vfs.FS, part P7g of ADR 0069: the tests 2, 10 and 11 of its §12.

import (
	"bytes"
	"context"
	"fmt"
	"math/rand/v2"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"strata/internal/inode"
	"strata/internal/vfs"
)

const (
	// testHistorySeed begins each random run here. A failure prints it.
	testHistorySeed = 6910

	// testHistoryFailures is the most points that fail in a run. Each moves the clock by at most 90 s, so the hour of
	// the Interval never ends, and no point begins that the test did not ask for.
	testHistoryFailures = 20
)

// testHistoryFound is one object that a walk found.
type testHistoryFound struct {
	path   string // "" for the root directory
	parent int    // the index of its directory
	h      vfs.Handle
	attr   vfs.Attr
}

// testHistoryIsWhole says whether a handle, a FileID and the attributes are of one object.
func testHistoryIsWhole(h vfs.Handle, id uint64, attr vfs.Attr) bool {
	n, _, ok := inode.DecodeHandle(h)
	return ok && uint64(n) == id && attr.FileID == id
}

// testHistoryWalk lists the whole tree from the root directory on. It gives an error if an object is there twice, which
// a loop would show too, if ".." does not lead to the parent, or if a count of links is wrong. Nothing may change
// meanwhile. It can run on any goroutine.
func testHistoryWalk(fs *testFS) ([]testHistoryFound, error) {
	ctx := context.Background()
	root, err := fs.GetAttr(ctx, fs.Root())
	if err != nil {
		return nil, fmt.Errorf("GetAttr of the root directory = %v, want nil (ADR 0069 §3)", err)
	}
	found := []testHistoryFound{{h: fs.Root(), attr: root}}
	paths := map[uint64]string{root.FileID: ""}
	for i := 0; i < len(found); i++ {
		d := found[i]
		if d.attr.Type != vfs.TypeDir {
			if d.attr.NLink != 1 {
				return nil, fmt.Errorf("%q has %d links, want 1 (ADR 0069 §8)", d.path, d.attr.NLink)
			}
			continue
		}
		up := found[d.parent]
		if h, _, err := fs.Lookup(ctx, testOwner, d.h, ".."); err != nil || !bytes.Equal(h, up.h) {
			return nil, fmt.Errorf("Lookup of \"..\" in %q = %x, %v, want its parent %x (ADR 0069 §12, test 10)", d.path, h, err, up.h)
		}
		// So few bytes make a listing of several calls.
		pages, err := testReadDirWalk(fs, d.h, 0, 1024, true)
		if err != nil {
			return nil, fmt.Errorf("the listing of %q: %w", d.path, err)
		}
		links, dots := uint32(2), 0
		for _, e := range slices.Concat(pages...) {
			if e.Attr == nil || !testHistoryIsWhole(e.Handle, e.FileID, *e.Attr) {
				return nil, fmt.Errorf("the entry %q of %q has the FileID %d, the Handle %x and the Attr %+v, want all of one object (ADR 0069 §2)",
					e.Name, d.path, e.FileID, e.Handle, e.Attr)
			}
			if e.Name == "." || e.Name == ".." {
				dots++
				want := d.h
				if e.Name == ".." {
					want = up.h
				}
				if !bytes.Equal(e.Handle, want) {
					return nil, fmt.Errorf("the entry %q of %q has the Handle %x, want %x (ADR 0069 §3)", e.Name, d.path, e.Handle, want)
				}
				continue
			}
			path := d.path + "/" + e.Name
			if other, ok := paths[e.FileID]; ok {
				return nil, fmt.Errorf("the object %d is at %q and at %q, want each object once and no loop (ADR 0069 §12, test 10)", e.FileID, other, path)
			}
			paths[e.FileID] = path
			if e.Attr.Type == vfs.TypeDir {
				links++
			}
			found = append(found, testHistoryFound{path, i, e.Handle, *e.Attr})
		}
		if dots != 2 {
			return nil, fmt.Errorf("the listing of %q has %d of the entries \".\" and \"..\", want each once (ADR 0069 §3)", d.path, dots)
		}
		if d.attr.NLink != links {
			return nil, fmt.Errorf("the directory %q has %d links, want 2 and one for each directory in it, %d (ADR 0069 §8)", d.path, d.attr.NLink, links)
		}
	}
	return found, nil
}

// testHistoryTree is testHistoryWalk for the goroutine of the test, with a limit.
func testHistoryTree(t testing.TB, fs *testFS, when string) []testHistoryFound {
	t.Helper()
	type answer struct {
		found []testHistoryFound
		err   error
	}
	a := testReadDirLimit(t, "a walk ends "+when, func() answer {
		found, err := testHistoryWalk(fs)
		return answer{found, err}
	})
	if a.err != nil {
		t.Fatalf("%s: %v", when, a.err)
	}
	return a.found
}

// testHistoryStat gives the used files and the used bytes of FSStat.
func testHistoryStat(t testing.TB, fs *testFS, when string) (files, used uint64) {
	t.Helper()
	type answer struct {
		stat vfs.Stat
		err  error
	}
	a := testReadDirLimit(t, "FSStat returns "+when, func() answer {
		stat, err := fs.FSStat(context.Background(), fs.Root())
		return answer{stat, err}
	})
	if a.err != nil {
		t.Fatalf("%s: FSStat = %v, want nil (ADR 0069 §3)", when, a.err)
	}
	return a.stat.TotalFiles - a.stat.FreeFiles, a.stat.TotalBytes - a.stat.FreeBytes
}

// testHistoryMkdir makes a directory that the test needs.
func testHistoryMkdir(fs *testFS, d vfs.Handle, name string, mode uint32) vfs.Handle {
	fs.t.Helper()
	a := testReadDirLimit(fs.t, "Mkdir returns", func() testLookupAnswer {
		h, attr, err := fs.Mkdir(context.Background(), testOwner, d, name, vfs.SetAttr{Mode: &mode})
		return testLookupAnswer{h, attr, err}
	})
	if a.err != nil {
		fs.t.Fatalf("Mkdir of %q = %v, want nil (ADR 0069 §8)", name, a.err)
	}
	return a.h
}

// testHistoryMark makes a file in the root directory. Its generation is new, so the next point has a block to upload,
// and can fail.
func testHistoryMark(fs *testFS, i int) {
	fs.t.Helper()
	name := fmt.Sprintf("mark %d", i)
	err := testRemoveWait(fs, "Create", func() error {
		_, _, err := fs.Create(context.Background(), testOwner, fs.Root(), name, vfs.SetAttr{}, true)
		return err
	})
	if err != nil {
		fs.t.Fatalf("Create of %q = %v, want nil (ADR 0069 §8)", name, err)
	}
}

// testHistoryObject is an object of the model.
type testHistoryObject struct {
	kind   vfs.FileType
	h      vfs.Handle
	parent *testHistoryObject // the root directory has itself
	name   string
	names  map[string]*testHistoryObject // of a directory
	size   uint64                        // of a file or a symlink
}

// isIn says whether o is top, or below it.
func (o *testHistoryObject) isIn(top *testHistoryObject) bool {
	for o != top {
		if o.parent == o {
			return false
		}
		o = o.parent
	}
	return true
}

func (o *testHistoryObject) path() string {
	if o.parent == o {
		return ""
	}
	return o.parent.path() + "/" + o.name
}

// testHistorySlot is a name in a directory, with an object or without one.
type testHistorySlot struct {
	d    *testHistoryObject
	name string
}

func (s testHistorySlot) object() *testHistoryObject { return s.d.names[s.name] }
func (s testHistorySlot) String() string             { return fmt.Sprintf("%q", s.d.path()+"/"+s.name) }

// testHistoryModel makes random calls one after the other, and holds the tree that they must give.
type testHistoryModel struct {
	t    *testing.T
	fs   *testFS
	rng  *rand.Rand
	call int
	what string               // the call
	all  []*testHistoryObject // the root directory first
	seen map[string]bool      // each handle that a creation gave
	gone []vfs.Handle         // of the objects that were removed last, at most 20

	isChanged bool // since the last stored point
	isFailing bool // the last point failed
	failures  int
	intoSelf  int // the moves of a directory into its own subtree
	replaced  int // the moves onto a name that existed
}

func (m *testHistoryModel) where() string {
	return fmt.Sprintf("seed %d, call %d, %s", testHistorySeed, m.call, m.what)
}

func (m *testHistoryModel) fail(format string, args ...any) {
	m.t.Helper()
	m.t.Fatalf("%s: %s", m.where(), fmt.Sprintf(format, args...))
}

// dir is any directory.
func (m *testHistoryModel) dir() *testHistoryObject {
	for {
		if o := m.all[m.rng.IntN(len(m.all))]; o.kind == vfs.TypeDir {
			return o
		}
	}
}

// slot is any name in any directory. There are few names, so many exist.
func (m *testHistoryModel) slot() testHistorySlot {
	return testHistorySlot{m.dir(), fmt.Sprintf("n%d", m.rng.IntN(6))}
}

// used is most often a name that exists.
func (m *testHistoryModel) used() testHistorySlot {
	if len(m.all) == 1 || m.rng.IntN(5) == 0 {
		return m.slot()
	}
	o := m.all[1+m.rng.IntN(len(m.all)-1)]
	return testHistorySlot{o.parent, o.name}
}

func (m *testHistoryModel) attr(o *testHistoryObject) vfs.Attr {
	m.t.Helper()
	attr, err := m.fs.getAttr(context.Background(), o.h)
	if err != nil {
		m.fail("GetAttr of %q = %v, want nil (ADR 0069 §3)", o.path(), err)
	}
	return attr
}

// wantSame checks that a call which changes nothing left the attributes of a directory. Each call has a time of its own.
func (m *testHistoryModel) wantSame(d *testHistoryObject, before vfs.Attr) {
	m.t.Helper()
	if after := m.attr(d); !testReadDirSameAttr(after, before) {
		m.fail("the directory %q has the attributes %+v after a call that changes nothing, want %+v as before (vfs.FS)", d.path(), after, before)
	}
}

// wantName checks that Lookup of a name gives the object of the model, or ErrNoEnt if o is nil.
func (m *testHistoryModel) wantName(d *testHistoryObject, name string, o *testHistoryObject) {
	m.t.Helper()
	got := testLookupCall(context.Background(), m.fs, testOwner, d.h, name)
	if o == nil {
		if got.err != vfs.ErrNoEnt {
			m.fail("Lookup of %q in %q = %x, %v, want ErrNoEnt (ADR 0069 §3)", name, d.path(), got.h, got.err)
		}
		return
	}
	if got.err != nil || !bytes.Equal(got.h, o.h) || got.attr.Type != o.kind || !testHistoryIsWhole(got.h, got.attr.FileID, got.attr) {
		m.fail("Lookup of %q in %q = %x, %+v, %v, want %x with the type %d (ADR 0069 §12, test 10)", name, d.path(), got.h, got.attr, got.err, o.h,
			o.kind)
	}
}

// check compares the names that a call had, the directories that it touched, and the number of objects.
func (m *testHistoryModel) check(slots ...testHistorySlot) {
	m.t.Helper()
	var dirs []*testHistoryObject
	for _, s := range slots {
		o := s.object()
		m.wantName(s.d, s.name, o)
		dirs = append(dirs, s.d)
		if o != nil && o.kind == vfs.TypeDir {
			dirs = append(dirs, o)
		}
	}
	for _, d := range dirs {
		m.wantName(d, "..", d.parent)
		if d.parent != d {
			m.wantName(d.parent, d.name, d)
		}
	}
	if files, _ := testHistoryStat(m.t, m.fs, m.where()); files != uint64(len(m.all)) {
		m.fail("FSStat has %d objects, want %d, the root directory included (ADR 0069 §12, test 11)", files, len(m.all))
	}
}

// forget takes an object out of the model that has lost its name, and checks that its handle is stale.
func (m *testHistoryModel) forget(o *testHistoryObject) {
	m.t.Helper()
	delete(o.parent.names, o.name)
	m.all = slices.DeleteFunc(m.all, func(other *testHistoryObject) bool { return other == o })
	if _, err := m.fs.getAttr(context.Background(), o.h); err != vfs.ErrStale {
		m.fail("GetAttr of the object that lost the name %q = %v, want ErrStale (vfs.FS)", o.path(), err)
	}
	m.gone = append(m.gone, o.h)
	if len(m.gone) > 20 {
		m.gone = m.gone[1:]
	}
}

// wantGone checks that no removed object is back after a point.
func (m *testHistoryModel) wantGone(when string) {
	m.t.Helper()
	for _, h := range m.gone {
		if _, err := m.fs.getAttr(context.Background(), h); err != vfs.ErrStale {
			m.fail("GetAttr of the removed object %x after a point that %s = %v, want ErrStale (vfs.Handle)", h, when, err)
		}
	}
}

// make is a Create, a Mkdir or a Symlink.
func (m *testHistoryModel) make(kind int) {
	m.t.Helper()
	ctx, fs, s := context.Background(), m.fs, m.slot()
	made := &testHistoryObject{kind: vfs.TypeReg, parent: s.d, name: s.name}
	isUnchecked := false
	var do func() (vfs.Handle, vfs.Attr, error)
	switch {
	case kind < 8:
		m.what, isUnchecked = "an UNCHECKED Create", true
		do = func() (vfs.Handle, vfs.Attr, error) {
			return fs.Create(ctx, testOwner, s.d.h, s.name, vfs.SetAttr{}, false)
		}
	case kind < 14:
		m.what = "a GUARDED Create"
		do = func() (vfs.Handle, vfs.Attr, error) {
			return fs.Create(ctx, testOwner, s.d.h, s.name, vfs.SetAttr{}, true)
		}
	case kind < 35:
		m.what, made.kind, made.names = "Mkdir", vfs.TypeDir, make(map[string]*testHistoryObject)
		do = func() (vfs.Handle, vfs.Attr, error) { return fs.Mkdir(ctx, testOwner, s.d.h, s.name, vfs.SetAttr{}) }
	default:
		m.what, made.kind, made.size = "Symlink", vfs.TypeLnk, 6
		do = func() (vfs.Handle, vfs.Attr, error) {
			return fs.Symlink(ctx, testOwner, s.d.h, s.name, "target", vfs.SetAttr{})
		}
	}
	m.what += " of " + s.String()
	old, before := s.object(), m.attr(s.d)
	got := testReadDirLimit(m.t, m.where()+" returns", func() testLookupAnswer {
		h, attr, err := do()
		return testLookupAnswer{h, attr, err}
	})
	switch {
	case old == nil:
		if got.err != nil || got.attr.Type != made.kind || !testHistoryIsWhole(got.h, got.attr.FileID, got.attr) {
			m.fail("it gives %x, %+v, %v, want a new object of the type %d (ADR 0069 §8)", got.h, got.attr, got.err, made.kind)
		}
		if m.seen[string(got.h)] {
			m.fail("it gives the handle %x, which another object had (vfs.Handle)", got.h)
		}
		made.h = got.h
		m.seen[string(got.h)] = true
		s.d.names[s.name] = made
		m.all = append(m.all, made)
		m.isChanged = true
	case isUnchecked:
		// The contract leaves open what this gives for a name that is not of a regular file.
		if got.err == nil && !bytes.Equal(got.h, old.h) || got.err != nil && old.kind == vfs.TypeReg {
			m.fail("it gives %x, %v for a name of the type %d, want the object that is there, %x (ADR 0069 §8)", got.h, got.err, old.kind, old.h)
		}
		m.wantSame(s.d, before)
	default:
		if got.err != vfs.ErrExist {
			m.fail("it gives %x, %v for a name that is there, want ErrExist (vfs.FS)", got.h, got.err)
		}
		m.wantSame(s.d, before)
	}
	m.check(s)
}

// remove is a Remove, or a Rmdir.
func (m *testHistoryModel) remove(isRmdir bool) {
	m.t.Helper()
	s := m.used()
	call, what := testRemoveFile, "Remove"
	if isRmdir {
		call, what = testRemoveDir, "Rmdir"
	}
	m.what = what + " of " + s.String()
	o, before := s.object(), m.attr(s.d)
	var want error
	switch {
	case o == nil:
		want = vfs.ErrNoEnt
	case !isRmdir && o.kind == vfs.TypeDir:
		want = vfs.ErrIsDir
	case isRmdir && o.kind != vfs.TypeDir:
		want = vfs.ErrNotDir
	case isRmdir && len(o.names) != 0:
		want = vfs.ErrNotEmpty
	}
	if err := call(m.fs, testOwner, s.d.h, s.name); err != want {
		m.fail("it gives %v, want %v (vfs.FS)", err, want)
	}
	if want == nil {
		m.isChanged = true
		m.forget(o)
	} else {
		m.wantSame(s.d, before)
	}
	m.check(s)
}

// rename moves a name within a directory, to another one, onto a name that exists, or into its own subtree.
func (m *testHistoryModel) rename() {
	m.t.Helper()
	from, to := m.used(), m.slot()
	moved := from.object()
	switch kind := m.rng.IntN(20); {
	case kind == 0:
		to = from
	case kind < 5:
		to.d = from.d
	case kind < 9 && moved != nil && moved.kind == vfs.TypeDir:
		var below []*testHistoryObject
		for _, o := range m.all {
			if o.kind == vfs.TypeDir && o.isIn(moved) {
				below = append(below, o)
			}
		}
		to.d = below[m.rng.IntN(len(below))]
	}
	m.what = fmt.Sprintf("Rename of %v to %v", from, to)
	old := to.object()
	fromBefore, toBefore := m.attr(from.d), m.attr(to.d)
	err := testRenameDo(m.fs, testOwner, from.d.h, from.name, to.d.h, to.name)

	var want error
	isMove := false
	isOpen := false // the contract says that it fails, and leaves the status open
	switch {
	case moved == nil:
		want = vfs.ErrNoEnt
	case moved == old:
	case moved.kind == vfs.TypeDir && to.d.isIn(moved):
		isOpen = true
		m.intoSelf++
	case old == nil:
		isMove = true
	case (moved.kind == vfs.TypeDir) != (old.kind == vfs.TypeDir):
		isOpen = true
	case len(old.names) != 0:
		want = vfs.ErrNotEmpty
	default:
		isMove = true
		m.replaced++
	}
	if isOpen && err == nil {
		m.fail("it gives nil, want an error (ADR 0026 §2, vfs.FS)")
	}
	if !isOpen && err != want {
		m.fail("it gives %v, want %v (vfs.FS)", err, want)
	}
	if isMove {
		m.isChanged = true
		if old != nil {
			m.forget(old)
		}
		delete(from.d.names, from.name)
		moved.parent, moved.name = to.d, to.name
		to.d.names[to.name] = moved
	} else {
		m.wantSame(from.d, fromBefore)
		m.wantSame(to.d, toBefore)
	}
	m.check(from, to)
}

// write is a small Write to any object.
func (m *testHistoryModel) write() {
	m.t.Helper()
	o := m.all[m.rng.IntN(len(m.all))]
	off, p := uint64(m.rng.IntN(9000)), testBytes(m.call, 1+m.rng.IntN(200))
	m.what = fmt.Sprintf("Write of %d bytes at %d to %q", len(p), off, o.path())
	got := testWriteCall(m.fs, testOwner, o.h, off, p, vfs.Unstable)
	var want error
	switch o.kind {
	case vfs.TypeDir:
		want = vfs.ErrIsDir
	case vfs.TypeLnk:
		want = vfs.ErrInval
	default:
		o.size = max(o.size, off+uint64(len(p)))
		m.isChanged = true
	}
	if got.err != want || want == nil && int(got.count) != len(p) {
		m.fail("it gives %d, %v, want %v, and all bytes if that is nil (vfs.FS.Write)", got.count, got.err, want)
	}
	if o.kind != vfs.TypeDir {
		if size := m.attr(o).Size; size != o.size {
			m.fail("the size is %d, want %d (vfs.FS.Write)", size, o.size)
		}
	}
	if o.parent == o {
		m.check()
		return
	}
	m.check(testHistorySlot{o.parent, o.name})
}

// step is one random call.
func (m *testHistoryModel) step() {
	m.t.Helper()
	m.call++
	// So a call that moves a time where it must not is seen.
	m.fs.clock.set(m.fs.clock.Now().Sub(testStart) + time.Microsecond)
	kind := m.rng.IntN(100)
	if kind < 42 && len(m.all) > 100 {
		kind = 42 + kind%20
	}
	switch {
	case kind < 42:
		m.make(kind)
	case kind < 52:
		m.remove(false)
	case kind < 62:
		m.remove(true)
	case kind < 90:
		m.rename()
	default:
		m.write()
	}
}

// point lets a point fail, or stores all changes.
func (m *testHistoryModel) point() {
	m.t.Helper()
	switch {
	case m.isFailing:
		m.fs.flushAfterFailure()
		m.isFailing = false
	case m.isChanged && m.failures < testHistoryFailures && m.rng.IntN(3) == 0:
		m.fs.failPoint()
		m.isFailing = true
		m.failures++
		m.wantGone("failed")
		return
	default:
		m.fs.flush()
	}
	m.isChanged = false
	m.wantGone("was stored")
	trace := m.fs.trace(inode.Root)
	at := trace.at
	trace.layer.Close()
	files, used := testHistoryStat(m.t, m.fs, m.where())
	if used != at.Bytes || files != at.Inodes || files != uint64(len(m.all)) {
		m.fail("after a stored point FSStat has %d objects and %d bytes, and the stored root %d and %d, want the same, and %d objects (ADR 0069 §12, test 11)",
			files, used, at.Inodes, at.Bytes, len(m.all))
	}
}

// walk compares the whole tree with the model.
func (m *testHistoryModel) walk() {
	m.t.Helper()
	found := testHistoryTree(m.t, m.fs, m.where())
	byPath := make(map[string]testHistoryFound)
	for _, f := range found {
		byPath[f.path] = f
	}
	for _, o := range m.all {
		f, ok := byPath[o.path()]
		if !ok || !bytes.Equal(f.h, o.h) || f.attr.Type != o.kind || o.kind != vfs.TypeDir && f.attr.Size != o.size {
			m.fail("the walk has at %q the object %x with %+v, %v, want %x with the type %d and the size %d (ADR 0069 §12, test 10)", o.path(), f.h,
				f.attr, ok, o.h, o.kind, o.size)
		}
	}
	// Each object of the model has a path of its own, so the walk has nothing else if the counts are the same.
	if len(found) != len(m.all) {
		m.fail("the walk has %d objects, want the %d of the model (ADR 0069 §12, test 10)", len(found), len(m.all))
	}
}

// TestHistoryOneClient covers the tests 10 and 11 of ADR 0069 §12: a random history of calls one after the other, with
// points that are stored and points that fail between them. After each call its answer, the names, the parents and the
// number of objects are those of a model.
func TestHistoryOneClient(t *testing.T) {
	const calls = 2400
	fs := testOpen(t, testMake(t, testChunk), func(o *Options) {
		o.AsyncNamespace = true
		o.CacheBytes = 8 * testMiB
	})
	root := &testHistoryObject{kind: vfs.TypeDir, h: fs.Root(), names: make(map[string]*testHistoryObject)}
	root.parent = root
	m := &testHistoryModel{t: t, fs: fs, rng: rand.New(rand.NewPCG(testHistorySeed, 1)), all: []*testHistoryObject{root},
		seen: map[string]bool{string(root.h): true}}
	for range calls {
		m.step()
		if m.rng.IntN(25) == 0 {
			m.point()
		}
		if m.call%50 == 0 {
			m.walk()
		}
	}
	if m.isFailing {
		m.point()
	}
	m.point()
	if m.isFailing {
		m.point()
	}
	m.walk()
	if m.failures == 0 || m.intoSelf == 0 || m.replaced == 0 {
		t.Fatalf("seed %d: %d points failed, %d moves were into the own subtree and %d onto a name that existed, and the test needs some of each",
			testHistorySeed, m.failures, m.intoSelf, m.replaced)
	}
}

// testHistoryStays is the number of directories that the clients move and never remove.
const testHistoryStays = 8

// testHistoryShared is what the clients of TestHistoryManyClients share.
type testHistoryShared struct {
	fs    *testFS
	stays [testHistoryStays]vfs.Handle

	// clock is odd while the test moves the clock. Some clocks of a call last 30 s, so a call can then end with
	// ErrJukebox, and has changed nothing (ADR 0069 §6).
	clock atomic.Int64

	moved   atomic.Int64 // the moves of a directory that stays
	refused atomic.Int64 // those that would have made a loop

	mu     sync.Mutex
	others []vfs.Handle // some of the directories that come and go
}

func testHistoryStayName(i int) string { return fmt.Sprintf("stay %d", i) }

// dir is the root directory, one that stays, or one that comes and goes, and can be gone.
func (s *testHistoryShared) dir(rng *rand.Rand) vfs.Handle {
	kind, i := rng.IntN(10), rng.IntN(1000)
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case kind == 0:
		return s.fs.Root()
	case kind < 4 && len(s.others) > 0:
		return s.others[i%len(s.others)]
	}
	return s.stays[i%len(s.stays)]
}

func (s *testHistoryShared) add(rng *rand.Rand, h vfs.Handle) {
	i := rng.IntN(16)
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.others) < 16 {
		s.others = append(s.others, h)
	} else {
		s.others[i] = h
	}
}

// call is one random call. The others change the tree meanwhile, so each refusal that a state of it can give is right.
func (s *testHistoryShared) call(rng *rand.Rand) error {
	ctx, fs := context.Background(), s.fs
	d, name := s.dir(rng), fmt.Sprintf("n%d", rng.IntN(5))
	before := s.clock.Load()
	var what string
	var err error
	switch kind := rng.IntN(20); {
	case kind < 10:
		// Nobody removes this directory, so it has a parent at each moment.
		i := rng.IntN(testHistoryStays)
		up, _, lookupErr := fs.Lookup(ctx, testOwner, s.stays[i], "..")
		if lookupErr != nil {
			return fmt.Errorf("Lookup of \"..\" in %q = %v, want nil (ADR 0069 §3)", testHistoryStayName(i), lookupErr)
		}
		what = "Rename of " + testHistoryStayName(i)
		err = fs.Rename(ctx, testOwner, up, testHistoryStayName(i), d, testHistoryStayName(i))
		switch err {
		case nil:
			s.moved.Add(1)
		case vfs.ErrInval:
			s.refused.Add(1)
		}
	case kind < 13:
		what = "Mkdir"
		var h vfs.Handle
		if h, _, err = fs.Mkdir(ctx, testOwner, d, name, vfs.SetAttr{}); err == nil {
			s.add(rng, h)
		}
	case kind < 15:
		what = "Create"
		_, _, err = fs.Create(ctx, testOwner, d, name, vfs.SetAttr{}, false)
	case kind < 17:
		what = "Rename"
		err = fs.Rename(ctx, testOwner, d, name, s.dir(rng), fmt.Sprintf("n%d", rng.IntN(5)))
	case kind < 18:
		what = "Remove"
		err = fs.Remove(ctx, testOwner, d, name)
	default:
		what = "Rmdir"
		err = fs.Rmdir(ctx, testOwner, d, name)
	}
	switch err {
	case nil, vfs.ErrNoEnt, vfs.ErrExist, vfs.ErrNotDir, vfs.ErrIsDir, vfs.ErrInval, vfs.ErrNotEmpty, vfs.ErrStale:
		return nil
	case vfs.ErrJukebox:
		if before%2 == 1 || s.clock.Load() != before {
			return nil
		}
	}
	return fmt.Errorf("%s beside other calls = %v, want nil or a refusal that the tree explains (ADR 0069 §8)", what, err)
}

// TestHistoryManyClients covers the tests 2, 10 and 11 of ADR 0069 §12: clients that move directories into each other,
// and make and remove others, at the same time and beside points. At the end the tree is whole.
func TestHistoryManyClients(t *testing.T) {
	const (
		clients = 6
		rounds  = 500
	)
	fs := testOpen(t, testMake(t, testChunk), func(o *Options) {
		o.AsyncNamespace = true
		o.TakePermit, o.ReturnPermit = nil, nil
	})
	s := &testHistoryShared{fs: fs}
	for i := range s.stays {
		s.stays[i] = testHistoryMkdir(fs, fs.Root(), testHistoryStayName(i), 0o755)
	}
	stop := make(chan struct{})
	t.Cleanup(sync.OnceFunc(func() { close(stop) }))
	done := make(chan error, clients)
	for id := range clients {
		go func() {
			rng := rand.New(rand.NewPCG(testHistorySeed, 100+uint64(id)))
			for round := range rounds {
				select {
				case <-stop:
					done <- nil
					return
				default:
				}
				if err := s.call(rng); err != nil {
					done <- fmt.Errorf("seed %d, client %d, round %d: %w", testHistorySeed, id, round, err)
					return
				}
			}
			done <- nil
		}()
	}

	left, failures := clients, 0
	isFailing := false
	recovered := func() {
		s.clock.Add(1)
		fs.flushAfterFailure()
		s.clock.Add(1)
		isFailing = false
	}
	deadline := time.Now().Add(3 * testLimit)
	for i := 0; left > 0; i++ {
		switch {
		case isFailing:
			recovered()
		case i%3 == 1 && failures < testHistoryFailures:
			testHistoryMark(fs, i)
			fs.failPoint()
			isFailing = true
			failures++
		default:
			fs.flush()
		}
		for isMore := true; isMore && left > 0; {
			select {
			case err := <-done:
				left--
				if err != nil {
					t.Error(err)
				}
			default:
				isMore = false
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("seed %d: %d clients have not ended in %v", testHistorySeed, left, 3*testLimit)
		}
	}
	if t.Failed() {
		return
	}
	if s.moved.Load() == 0 || s.refused.Load() == 0 {
		t.Fatalf("seed %d: %d moves succeeded and %d were refused as a loop, and the test needs some of each", testHistorySeed, s.moved.Load(),
			s.refused.Load())
	}

	for _, when := range []string{"when all clients have ended", "when all is stored"} {
		if when == "when all is stored" {
			if isFailing {
				recovered()
			}
			fs.flush()
		}
		when = fmt.Sprintf("seed %d, %s", testHistorySeed, when)
		found := testHistoryTree(t, fs, when)
		for i, h := range s.stays {
			if !slices.ContainsFunc(found, func(f testHistoryFound) bool { return bytes.Equal(f.h, h) }) {
				t.Errorf("%s: the walk from the root directory does not find %q, which nobody removed (ADR 0069 §12, test 10)", when, testHistoryStayName(i))
			}
		}
		if files, _ := testHistoryStat(t, fs, when); files != uint64(len(found)) {
			t.Errorf("%s: FSStat has %d objects, and the walk found %d, want the same (ADR 0069 §12, test 11)", when, files, len(found))
		}
	}
}

// testHistoryNames are the names of TestHistoryOneMoment in each of its two directories.
var testHistoryNames = [3]string{"x", "y", "z"}

// testHistoryOwners is the UID of the object that each name has, those of the first directory first. 0 is no object.
type testHistoryOwners [6]uint32

// testHistoryMoment is what the writer and the readers of TestHistoryOneMoment share.
type testHistoryMoment struct {
	fs      *testFS
	dirs    [2]vfs.Handle
	history testLookupHistory[testHistoryOwners]
	turns   atomic.Uint64

	mu      sync.Mutex
	owners  map[string]uint32 // of each handle
	handles map[uint32]string // of each UID
	known   []vfs.Handle      // in the order in which somebody saw them first
}

// object checks that a handle, a FileID and the attributes are of one object, the same one at each time. Each object has
// a UID of its own.
func (m *testHistoryMoment) object(h vfs.Handle, id uint64, attr vfs.Attr) error {
	if !testHistoryIsWhole(h, id, attr) {
		return fmt.Errorf("the handle %x, the FileID %d and the attributes %+v are not of one object (ADR 0069 §2)", h, id, attr)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	owner, isKnown := m.owners[string(h)]
	if isKnown && owner != attr.UID {
		return fmt.Errorf("the handle %x comes with the UID %d, and it was that of %d (ADR 0069 §2)", h, attr.UID, owner)
	}
	if other, ok := m.handles[attr.UID]; ok && other != string(h) {
		return fmt.Errorf("the handle %x comes with the UID %d, whose object has the handle %x (ADR 0069 §2)", h, attr.UID, other)
	}
	if !isKnown {
		m.owners[string(h)], m.handles[attr.UID] = attr.UID, string(h)
		m.known = append(m.known, h)
	}
	return nil
}

// pick gives a handle that somebody has seen, and its UID. Half of the time it is one of the newest, else any one.
func (m *testHistoryMoment) pick(turn uint64) (vfs.Handle, uint32) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.known) == 0 {
		return nil, 0
	}
	i := turn % uint64(len(m.known))
	if turn%2 == 0 {
		i = uint64(len(m.known)) - 1 - turn/2%min(8, uint64(len(m.known)))
	}
	h := m.known[i]
	return h, m.owners[string(h)]
}

// judgeStale is for a call with a handle that gave err. ErrStale is right only if the object was away at one moment.
func (m *testHistoryMoment) judgeStale(what string, from int, uid uint32, err error) error {
	if err != vfs.ErrStale {
		return fmt.Errorf("%s of the object of %d = %v, want nil or ErrStale (vfs.Handle)", what, uid, err)
	}
	isAway := func(s testHistoryOwners) bool { return !slices.Contains(s[:], uid) }
	if !slices.ContainsFunc(m.history.since(from), isAway) {
		return fmt.Errorf("%s of the object of %d = ErrStale, want nil, since it had a name during the whole call (vfs.Handle)", what, uid)
	}
	return nil
}

// judgeAlive is for a call with a handle that gave nil. That is right only if the object had a name at one moment.
func (m *testHistoryMoment) judgeAlive(what string, from int, uid uint32) error {
	isThere := func(s testHistoryOwners) bool { return slices.Contains(s[:], uid) }
	if !slices.ContainsFunc(m.history.since(from), isThere) {
		return fmt.Errorf("%s reached the object of %d, which was gone during the whole call, want ErrStale (vfs.Handle)", what, uid)
	}
	return nil
}

func (m *testHistoryMoment) lookup(from int, slot int) error {
	name := testHistoryNames[slot%3]
	h, attr, err := m.fs.Lookup(context.Background(), testOwner, m.dirs[slot/3], name)
	var uid uint32
	switch err {
	case nil:
		if err := m.object(h, attr.FileID, attr); err != nil {
			return fmt.Errorf("Lookup of %q in directory %d: %w", name, slot/3, err)
		}
		uid = attr.UID
	case vfs.ErrNoEnt:
	default:
		return fmt.Errorf("Lookup of %q in directory %d = %v, want nil or ErrNoEnt (ADR 0069 §3)", name, slot/3, err)
	}
	seen := m.history.since(from)
	if !slices.ContainsFunc(seen, func(s testHistoryOwners) bool { return s[slot] == uid }) {
		return fmt.Errorf("Lookup of %q in directory %d gives the object of %d, where 0 is none, want one of name %d in %v (ADR 0069 §2)", name, slot/3,
			uid, slot, seen)
	}
	return nil
}

// list is one call of ReadDir that has all names. It answers from one view, so the names together are those of one moment.
func (m *testHistoryMoment) list(from int, d int) error {
	entries, eof, _, err := m.fs.ReadDir(context.Background(), testOwner, m.dirs[d], 0, [8]byte{}, 8192, true)
	if err != nil || !eof {
		return fmt.Errorf("ReadDir of directory %d = %d entries, eof %v, %v, want eof and nil (ADR 0069 §3)", d, len(entries), eof, err)
	}
	var got [3]uint32
	for _, e := range entries {
		if e.Attr == nil {
			return fmt.Errorf("ReadDir of directory %d has %q without an Attr, want one (ADR 0069 §3)", d, e.Name)
		}
		i := slices.Index(testHistoryNames[:], e.Name)
		if i < 0 {
			want := m.dirs[d]
			if e.Name == ".." {
				want = m.fs.Root()
			}
			if e.Name != "." && e.Name != ".." || !bytes.Equal(e.Handle, want) || !testHistoryIsWhole(e.Handle, e.FileID, *e.Attr) {
				return fmt.Errorf("ReadDir of directory %d has the entry %+v with %+v, want none or the Handle %x (ADR 0069 §3)", d, e, *e.Attr, want)
			}
			continue
		}
		if err := m.object(e.Handle, e.FileID, *e.Attr); err != nil {
			return fmt.Errorf("ReadDir of directory %d, the entry %q: %w", d, e.Name, err)
		}
		if got[i] != 0 {
			return fmt.Errorf("ReadDir of directory %d has %q twice (ADR 0069 §3)", d, e.Name)
		}
		got[i] = e.Attr.UID
	}
	seen := m.history.since(from)
	isSeen := func(s testHistoryOwners) bool {
		names := s[3*d:]
		return slices.Equal(names[:3], got[:])
	}
	if !slices.ContainsFunc(seen, isSeen) {
		return fmt.Errorf("ReadDir of directory %d gives the objects of %v, where 0 is none, want those of one moment of %v (ADR 0069 §2)", d, got, seen)
	}
	return nil
}

// read is one call of a reader. Its error has the seed, and the step at which the writer was when the call began.
func (m *testHistoryMoment) read() error {
	// State 0 is that before step 0, so the state from is that before the step with this number.
	from := m.history.now()
	if err := m.readFrom(from); err != nil {
		return fmt.Errorf("seed %d, a call that began before the end of step %d: %w", testHistorySeed, from, err)
	}
	return nil
}

// readFrom is one call of one of four kinds. from is the oldest state that it can see.
func (m *testHistoryMoment) readFrom(from int) error {
	turn := m.turns.Add(1)
	kind, turn := turn%4, turn/4
	switch kind {
	case 0:
		return m.lookup(from, int(turn%6))
	case 1:
		return m.list(from, int(turn%2))
	}
	h, uid := m.pick(turn)
	if h == nil {
		return nil
	}
	if kind == 2 {
		attr, err := m.fs.GetAttr(context.Background(), h)
		if err != nil {
			return m.judgeStale("GetAttr", from, uid, err)
		}
		if err := m.object(h, attr.FileID, attr); err != nil {
			return fmt.Errorf("GetAttr of the object of %d: %w", uid, err)
		}
		return m.judgeAlive("GetAttr", from, uid)
	}
	// The writer writes the UID into each file, right after it has made it.
	data, _, err := m.fs.Read(context.Background(), testOwner, h, 0, 100)
	if err != nil {
		return m.judgeStale("Read", from, uid, err)
	}
	if len(data) != 0 && string(data) != fmt.Sprint(uid) {
		return fmt.Errorf("Read of the object of %d gives %q, want its own bytes or none (ADR 0069 §2)", uid, data)
	}
	return m.judgeAlive("Read", from, uid)
}

// TestHistoryOneMoment covers the test 2 of ADR 0069 §12: beside Create, Remove, Rename and points, each answer is of one
// moment of its call, and a handle never leads to another object.
func TestHistoryOneMoment(t *testing.T) {
	const (
		steps = 1000
		every = 40 // steps for each point
	)
	// flushAfterFailure moves the clock, and a permit has a limit on it.
	fs := testOpen(t, testMake(t, testChunk), func(o *Options) {
		o.AsyncNamespace = true
		o.TakePermit, o.ReturnPermit = nil, nil
	})
	m := &testHistoryMoment{fs: fs, owners: make(map[string]uint32), handles: make(map[uint32]string)}
	m.history.states = make([]testHistoryOwners, 1)
	for i := range m.dirs {
		m.dirs[i] = testHistoryMkdir(fs, fs.Root(), fmt.Sprintf("d%d", i), 0o777)
	}
	finish := testLookupRun(t, 4, m.read)

	ctx := context.Background()
	rng := rand.New(rand.NewPCG(testHistorySeed, 3))
	var now testHistoryOwners
	var flushed <-chan error // a point that runs beside the steps
	collect := func(i int) {
		t.Helper()
		if flushed == nil {
			return
		}
		if err := testGet(t, "Flush returns", flushed); err != nil {
			t.Fatalf("seed %d, step %d: Flush = %v, want nil (ADR 0068 §13)", testHistorySeed, i, err)
		}
		flushed = nil
	}
	for i := range steps {
		slot, to := rng.IntN(6), rng.IntN(6)
		d, name := m.dirs[slot/3], testHistoryNames[slot%3]
		next := now
		var what string
		var do func() error
		switch {
		case now[slot] == 0:
			uid := 2000 + uint32(i)
			what, next[slot] = "Create", uid
			do = func() error {
				c := vfs.Caller{UID: uid, GID: uid}
				h, attr, err := fs.Create(ctx, c, d, name, vfs.SetAttr{}, true)
				if err != nil {
					return err
				}
				if attr.UID != uid {
					return fmt.Errorf("the new file has the UID %d, want %d (vfs.FS)", attr.UID, uid)
				}
				if err := m.object(h, attr.FileID, attr); err != nil {
					return err
				}
				_, _, err = fs.Write(ctx, c, h, 0, []byte(fmt.Sprint(uid)), vfs.Unstable)
				return err
			}
		case rng.IntN(3) == 0:
			what, next[slot] = "Remove", 0
			do = func() error { return fs.Remove(ctx, testOwner, d, name) }
		default:
			what = "Rename"
			next[slot] = 0
			next[to] = now[slot]
			do = func() error { return fs.Rename(ctx, testOwner, d, name, m.dirs[to/3], testHistoryNames[to%3]) }
		}
		m.history.begin(next)
		err := testRemoveWait(fs, what, do)
		m.history.end()
		if err != nil {
			t.Fatalf("seed %d, step %d, %s of name %d, with %d as the target of a Rename: %v, want nil (ADR 0069 §8)", testHistorySeed, i, what, slot, to,
				err)
		}
		now = next
		switch i % every {
		case every / 4:
			collect(i)
		case every - 1:
			// Of each four points, the second fails, and the third stores what is left.
			switch i / every % 4 {
			case 1:
				testHistoryMark(fs, i)
				fs.failPoint()
			case 2:
				fs.flushAfterFailure()
			default:
				flushed = fs.beginFlush(ctx)
			}
		}
	}
	collect(steps)
	finish()
}
