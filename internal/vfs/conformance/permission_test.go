package conformance

import (
	"fmt"
	"testing"

	"strata/internal/vfs"
)

// Group L: what a directory's mode lets the calls themselves do. Group J tests
// what Access says of it.
var permissionTests = []conformanceTest{
	{"DirectoryCallsFollowTheMode", testDirectoryCallsFollowTheMode},
	{"RootPassesAnyMode", testRootPassesAnyMode},
}

// dirCall is one call on a directory that permDirs made, and the permission bits
// it needs there: 4 for read, 2 for write and 1 for search.
type dirCall struct {
	name  string
	needs uint32
	call  func() error
}

// permDirs makes a directory with one entry for each of the calls below, and an
// open directory beside it that anyone may change, and returns both.
func permDirs(e *env, name string) (dir, open vfs.Handle) {
	e.t.Helper()
	dir = e.mkdir(callerOwner, e.root(), name, 0o755)
	for _, entry := range []string{"found", "removed", "renamed", "moved-out"} {
		e.create(callerOwner, dir, entry, 0o644)
	}
	e.mkdir(callerOwner, dir, "removed-dir", 0o755)
	open = e.mkdir(callerOwner, e.root(), name+"-open", 0o777)
	e.create(callerOwner, open, "moved-in", 0o644)
	return dir, open
}

// dirCalls are the calls c makes on what permDirs returned. Each works on an
// entry of its own, so that one that succeeds does not spoil the next.
func dirCalls(e *env, c vfs.Caller, dir, open vfs.Handle) []dirCall {
	return []dirCall{
		{"ReadDir", 4, func() error {
			_, _, _, err := e.fs.ReadDir(e.ctx, c, dir, 0, zeroVerf, largeMax, false)
			return err
		}},
		{"Lookup", 1, func() error {
			_, _, err := e.fs.Lookup(e.ctx, c, dir, "found")
			return err
		}},
		{"Create", 3, func() error {
			_, _, err := e.fs.Create(e.ctx, c, dir, "created", vfs.SetAttr{}, true)
			return err
		}},
		{"Remove", 3, func() error { return e.fs.Remove(e.ctx, c, dir, "removed") }},
		{"Rmdir", 3, func() error { return e.fs.Rmdir(e.ctx, c, dir, "removed-dir") }},
		{"Rename within it", 3, func() error {
			return e.fs.Rename(e.ctx, c, dir, "renamed", dir, "renamed-new")
		}},
		{"Rename out of it", 3, func() error {
			return e.fs.Rename(e.ctx, c, dir, "moved-out", open, "moved-out")
		}},
		{"Rename into it", 3, func() error {
			return e.fs.Rename(e.ctx, c, open, "moved-in", dir, "moved-in")
		}},
	}
}

// testDirectoryCallsFollowTheMode: ReadDir needs read permission on the
// directory, Lookup search, and a call that adds, removes or renames an entry
// both write and search, a Rename on both its directories. A caller without them
// fails with ErrAcces and changes nothing. One class of the mode's bits judges a
// caller, and the directory's owner is held to its own. The other two classes
// have every permission here, so a build that looked at them would allow the
// call.
//
// Source: ADR 0027 sections 1 and 8 (S2 and S3); ADR 0025 section 1 ("the owner
// of a directory of mode 0o555 still cannot create, remove or rename in it");
// ADR 0026 section 1, for the status and for both directories of a Rename.
func testDirectoryCallsFollowTheMode(t *testing.T, b backend) {
	classes := []struct {
		name  string
		c     vfs.Caller
		shift uint32
	}{
		{"owner", callerOwner, 6},
		{"member", callerMember, 3},
		{"other", callerOther, 0},
	}
	e := newEnv(t, b)
	for _, class := range classes {
		for bits := range uint32(8) {
			dir, open := permDirs(e, fmt.Sprintf("%s-%d", class.name, bits))
			mode := 0o777&^(7<<class.shift) | bits<<class.shift
			e.chmod(dir, mode)
			for _, dc := range dirCalls(e, class.c, dir, open) {
				what := fmt.Sprintf("%s by the %s in a directory of mode %#o", dc.name, class.name, mode)
				if bits&dc.needs == dc.needs {
					if err := dc.call(); err != nil {
						t.Errorf("%s: %v, want no error", what, err)
					}
					continue
				}
				dirBefore, openBefore := e.dirState(dir), e.dirState(open)
				wantStatus(t, what, dc.call(), vfs.ErrAcces)
				e.wantDir("after "+what, dir, dirBefore)
				e.wantDir("after "+what+": the other directory", open, openBefore)
			}
		}
	}
}

// testRootPassesAnyMode: root has every permission on a directory, whatever its
// mode.
//
// Source: ADR 0027 section 1, "For root, Permits gives a directory everything",
// and section 8.
func testRootPassesAnyMode(t *testing.T, b backend) {
	e := newEnv(t, b)
	dir, open := permDirs(e, "shut")
	e.chmod(dir, 0)
	e.chmod(open, 0)
	for _, dc := range dirCalls(e, callerRoot, dir, open) {
		if err := dc.call(); err != nil {
			t.Errorf("%s by root in a directory of mode 0: %v, want no error", dc.name, err)
		}
	}
}
