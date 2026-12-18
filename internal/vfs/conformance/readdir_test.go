package conformance

import (
	"fmt"
	"slices"
	"sync"
	"testing"

	"strata/internal/vfs"
)

// Group I: ReadDir.
var readDirTests = []conformanceTest{
	{"ListsEveryEntryOnce", testReadDirListsEveryEntryOnce},
	{"Cookies", testReadDirCookies},
	{"Plus", testReadDirPlus},
	{"ByName", testReadDirByName},
	{"VerifierChangesOnModify", testReadDirVerifierChanges},
	{"VerifierAlwaysZero", testReadDirVerifierAlwaysZero},
	{"AfterConcurrentCreates", testReadDirAfterConcurrentCreates},
}

// fillDir makes a directory "dir" with many entries of every kind, and returns
// its handle and their names.
func fillDir(e *env) (vfs.Handle, []string) {
	e.t.Helper()
	dir := e.mkdir(callerOwner, e.root(), "dir", 0o755)
	var names []string
	add := func(name string) string {
		names = append(names, name)
		return name
	}
	for i := range 20 {
		e.create(callerOwner, dir, add(fmt.Sprintf("a file with a fairly long name, number %d", i)), 0o644)
		e.mkdir(callerOwner, dir, add(fmt.Sprintf("Directory-%d", i)), 0o755)
		e.symlink(callerOwner, dir, add(fmt.Sprintf("link-%d", i)), "target")
	}
	// Byte order and the order of UTF-16 code units differ for the last two.
	for _, name := range []string{"Z", "a", "\u00e9", "\uFFFD", "\U00010348"} {
		e.create(callerOwner, dir, add(name), 0o644)
	}
	return dir, names
}

// sortedNames returns the names of entries, sorted.
func sortedNames(entries []vfs.DirEntry) []string {
	var names []string
	for _, ent := range entries {
		names = append(names, ent.Name)
	}
	slices.Sort(names)
	return names
}

// testReadDirListsEveryEntryOnce: "a listing that follows the cookies from 0
// returns every entry exactly once", and an entry's cookie "identifies this
// entry's position for a follow-up ReadDir", so a listing that resumes at it
// returns exactly the entries that came after it.
//
// Source: ADR 0061 section 10, what every backend must show; the DirEntry.Cookie
// doc comment.
func testReadDirListsEveryEntryOnce(t *testing.T, b backend) {
	e := newEnv(t, b)
	empty := e.mkdir(callerOwner, e.root(), "empty", 0o755)
	none, _ := e.readDirFrom(callerOwner, empty, 0, zeroVerf, smallMax, false)
	if names := sortedNames(realEntries(none)); len(names) != 0 {
		t.Errorf("an empty directory lists %q", names)
	}

	dir, names := fillDir(e)
	slices.Sort(names)
	var all []vfs.DirEntry
	var verf [8]byte
	for _, limit := range []uint32{smallMax, largeMax} {
		for _, plus := range []bool{false, true} {
			if plus && limit == smallMax {
				continue
			}
			all, verf = e.readDirFrom(callerOwner, dir, 0, zeroVerf, limit, plus)
			if got := sortedNames(realEntries(all)); !slices.Equal(got, names) {
				t.Errorf("with max %d and plus %v, ReadDir listed %q, want each of %q once", limit, plus, got, names)
			}
		}
	}
	for i, ent := range all {
		rest, _ := e.readDirFrom(callerOwner, dir, ent.Cookie, verf, largeMax, false)
		got, want := sortedNames(rest), sortedNames(all[i+1:])
		if !slices.Equal(got, want) {
			t.Errorf("ReadDir from the cookie of %q listed %q, want %q", ent.Name, got, want)
		}
	}
}

// testReadDirCookies: "Values 0, 1 and 2 are reserved and must never be issued
// for a real entry", and "." and "..", where a backend synthesises them, "come
// first, with the cookies 1 and 2".
//
// Source: the DirEntry.Cookie doc comment; ADR 0061 section 10, what every
// backend must show.
func testReadDirCookies(t *testing.T, b backend) {
	e := newEnv(t, b)
	dir, _ := fillDir(e)
	for _, h := range []vfs.Handle{e.root(), dir} {
		all, _ := e.readDirFrom(callerOwner, h, 0, zeroVerf, smallMax, false)
		for i, ent := range all {
			switch ent.Name {
			case ".":
				if i != 0 || ent.Cookie != 1 {
					t.Errorf("\".\" is entry %d with cookie %d, want entry 0 with cookie 1", i, ent.Cookie)
				}
			case "..":
				if i != 1 || ent.Cookie != 2 {
					t.Errorf("\"..\" is entry %d with cookie %d, want entry 1 with cookie 2", i, ent.Cookie)
				}
			default:
				if ent.Cookie <= 2 {
					t.Errorf("the real entry %q has the reserved cookie %d", ent.Name, ent.Cookie)
				}
			}
		}
	}
}

// testReadDirPlus: "Handle and Attr are filled for READDIRPLUS; Handle is nil
// when the backend cannot cheaply produce one".
//
// Source: the DirEntry doc comment.
func testReadDirPlus(t *testing.T, b backend) {
	e := newEnv(t, b)
	dir, _ := fillDir(e)
	all, _ := e.readDirFrom(callerOwner, dir, 0, zeroVerf, largeMax, true)
	for _, ent := range all {
		if ent.Attr == nil {
			t.Errorf("with plus set, %q has no Attr", ent.Name)
		} else if ent.Attr.FileID != ent.FileID {
			t.Errorf("%q has file id %d, and %d in its Attr", ent.Name, ent.FileID, ent.Attr.FileID)
		}
		if ent.Handle == nil {
			continue
		}
		a, err := e.fs.GetAttr(e.ctx, ent.Handle)
		if err != nil {
			t.Errorf("GetAttr of the Handle of %q: %v", ent.Name, err)
		} else if a.FileID != ent.FileID {
			t.Errorf("the Handle of %q has file id %d, want %d", ent.Name, a.FileID, ent.FileID)
		}
	}
	for _, ent := range realEntries(all) {
		if _, a := e.lookup(dir, ent.Name); a.FileID != ent.FileID {
			t.Errorf("%q has file id %d by ReadDir and %d by Lookup", ent.Name, ent.FileID, a.FileID)
		}
	}
}

// testReadDirByName: where a backend declares it, ReadDir returns "Real entries
// in byte order of name".
//
// Source: ADR 0061 section 10, second row.
func testReadDirByName(t *testing.T, b backend) {
	if !b.caps.readDirByName {
		t.Skipf("%s declares no order that a test can predict", b.name)
	}
	e := newEnv(t, b)
	dir, _ := fillDir(e)
	for _, limit := range []uint32{smallMax, largeMax} {
		all, _ := e.readDirFrom(callerOwner, dir, 0, zeroVerf, limit, false)
		ents := realEntries(all)
		for i := 1; i < len(ents); i++ {
			if ents[i-1].Name >= ents[i].Name {
				t.Errorf("with max %d, %q comes before %q, against byte order", limit, ents[i-1].Name, ents[i].Name)
			}
		}
	}
}

// testReadDirVerifierChanges: where a backend declares it, the verifier is "Not
// zero. It changes when the directory changes. A call with a cookie that is not 0
// and an old verifier that is not zero fails with ErrBadCookie".
//
// Source: ADR 0061 section 10, third row; the DirEntry.Cookie doc comment.
func testReadDirVerifierChanges(t *testing.T, b backend) {
	if b.caps.readDirVerifier != verifierChangesOnModify {
		t.Skipf("%s declares a verifier that is always zero", b.name)
	}
	e := newEnv(t, b)
	dir, _ := fillDir(e)
	modifications := []struct {
		name string
		do   func() error
	}{
		{"a Create", func() error {
			_, _, err := e.fs.Create(e.ctx, callerOwner, dir, "inserted", vfs.SetAttr{}, true)
			return err
		}},
		{"a Remove", func() error { return e.fs.Remove(e.ctx, callerOwner, dir, "a") }},
	}
	for _, mod := range modifications {
		all, old := e.readDirFrom(callerOwner, dir, 0, zeroVerf, largeMax, false)
		if old == zeroVerf {
			t.Fatalf("before %s, the verifier is zero", mod.name)
		}
		cookie := realEntries(all)[10].Cookie
		e.readDirFrom(callerOwner, dir, cookie, old, largeMax, false)
		e.must(mod.name, mod.do())
		_, _, _, err := e.fs.ReadDir(e.ctx, callerOwner, dir, cookie, old, largeMax, false)
		wantStatus(t, "after "+mod.name+", ReadDir with a cookie and the old verifier", err, vfs.ErrBadCookie)
		if _, verf := e.readDirFrom(callerOwner, dir, 0, zeroVerf, largeMax, false); verf == old {
			t.Errorf("after %s, the verifier is still %x", mod.name, verf)
		}
	}
}

// testReadDirVerifierAlwaysZero: where a backend declares it, the verifier is
// "Always zero. A cookie the backend issued never fails with ErrBadCookie, and
// survives the insert or removal of other entries".
//
// Source: ADR 0061 section 10, third row.
func testReadDirVerifierAlwaysZero(t *testing.T, b backend) {
	if b.caps.readDirVerifier != verifierAlwaysZero {
		t.Skipf("%s declares a verifier that changes when the directory changes", b.name)
	}
	e := newEnv(t, b)
	dir, _ := fillDir(e)
	all, verf := e.readDirFrom(callerOwner, dir, 0, zeroVerf, largeMax, false)
	if verf != zeroVerf {
		t.Errorf("the verifier is %x, want zero", verf)
	}

	// The listing stops at a middle entry. Then files on both sides of it go,
	// though not the entry itself, and others arrive.
	ents := realEntries(all)
	middle := len(ents) / 2
	before := make(map[string]bool)
	after := make(map[string]bool)
	for i, ent := range ents {
		if i <= middle {
			before[ent.Name] = true
		} else {
			after[ent.Name] = true
		}
	}
	for i, ent := range ents {
		h, a := e.lookup(dir, ent.Name)
		if i == middle || i%3 != 0 || a.Type == vfs.TypeDir {
			continue
		}
		e.must("Remove", e.fs.Remove(e.ctx, callerOwner, dir, ent.Name))
		_, err := e.fs.GetAttr(e.ctx, h)
		wantStatus(t, "GetAttr of a removed entry", err, vfs.ErrStale)
		delete(after, ent.Name)
	}
	for i := range 30 {
		e.create(callerOwner, dir, fmt.Sprintf("inserted-%d", i), 0o644)
	}

	rest, verf := e.readDirFrom(callerOwner, dir, ents[middle].Cookie, verf, smallMax, false)
	if verf != zeroVerf {
		t.Errorf("after the changes the verifier is %x, want zero", verf)
	}
	seen := make(map[string]int)
	for _, ent := range rest {
		seen[ent.Name]++
		if before[ent.Name] {
			t.Errorf("the resumed listing returned %q again", ent.Name)
		}
		if seen[ent.Name] == 2 {
			t.Errorf("the resumed listing returned %q twice", ent.Name)
		}
	}
	for name := range after {
		if seen[name] == 0 {
			t.Errorf("the resumed listing left out %q, which was there throughout", name)
		}
	}
}

// testReadDirAfterConcurrentCreates: "Implementations must be safe for concurrent
// use." Goroutines that make distinct names in one directory all succeed, and
// the directory then lists each name once. The race detector judges the rest.
//
// Source: the vfs.FS doc comment; ADR 0061 section 10, what every backend must
// show.
func testReadDirAfterConcurrentCreates(t *testing.T, b backend) {
	const workers, perWorker = 16, 8
	e := newEnv(t, b)
	dir := e.mkdir(callerOwner, e.root(), "dir", 0o755)

	var wg sync.WaitGroup
	var mu sync.Mutex
	made := make(map[string]uint64)
	start := make(chan struct{})
	for w := range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for i := range perWorker {
				name := fmt.Sprintf("worker-%d-file-%d", w, i)
				_, a, err := e.fs.Create(e.ctx, callerOwner, dir, name, vfs.SetAttr{}, true)
				if err != nil {
					t.Errorf("Create of %q: %v", name, err)
					return
				}
				mu.Lock()
				made[name] = a.FileID
				mu.Unlock()
			}
		}()
	}
	close(start)
	wg.Wait()
	if t.Failed() {
		return
	}

	ids := make(map[uint64]string)
	for name, id := range made {
		if other, dup := ids[id]; dup {
			t.Errorf("%q and %q have one file id, %d", name, other, id)
		}
		ids[id] = name
	}
	all, _ := e.readDirFrom(callerOwner, dir, 0, zeroVerf, smallMax, false)
	seen := make(map[string]int)
	for _, ent := range realEntries(all) {
		seen[ent.Name]++
		if id, ok := made[ent.Name]; !ok {
			t.Errorf("ReadDir lists %q, which no goroutine made", ent.Name)
		} else if id != ent.FileID {
			t.Errorf("ReadDir gives %q file id %d, and Create gave %d", ent.Name, ent.FileID, id)
		}
	}
	for name := range made {
		if seen[name] != 1 {
			t.Errorf("ReadDir listed %q %d times, want once", name, seen[name])
		}
	}
}
