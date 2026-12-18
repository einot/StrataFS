package conformance

import (
	"fmt"
	"testing"

	"strata/internal/vfs"
)

// Group E: Commit, and what survives a crash.
//
// Nothing here tests that an uncommitted change is absent after a crash where
// namespaceDurableOnReturn is false. The contract says that a call "may" return
// before its change is durable, so it promises nothing either way.
var durabilityTests = []conformanceTest{
	{"CommitMakesEveryChangeDurable", testCommitMakesEveryChangeDurable},
	{"StableWriteMakesEveryChangeDurable", testStableWriteMakesEveryChangeDurable},
	{"NamespaceChangeIsDurableOnReturn", testNamespaceChangeIsDurableOnReturn},
	{"CommitOfARemovedFile", testCommitOfARemovedFile},
}

// change is one change to the root directory or to an object in it. Each works
// on names of its own, so that all of them can be made in one filesystem.
type change struct {
	name string

	// namespace is set for the six calls of ADR 0061 section 10's first row.
	namespace bool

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
			"SetAttr", false,
			func(e *env) { e.create(callerOwner, e.root(), "chmodded", 0o644) },
			func(e *env) {
				h, _ := e.lookup(e.root(), "chmodded")
				e.chmod(h, 0o600)
			},
			func(e *env) { e.wantObject("chmodded", vfs.TypeReg, 0o600) },
		},
		{
			"CreateExclusive", false, nil,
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

// testNamespaceChangeIsDurableOnReturn: where a backend declares it, each of
// Create, Mkdir, Symlink, Remove, Rmdir and Rename is durable when the call
// returns nil, with no Commit.
//
// Source: ADR 0061 section 10, first row.
func testNamespaceChangeIsDurableOnReturn(t *testing.T, b backend) {
	if !b.caps.namespaceDurableOnReturn {
		t.Skipf("%s declares that a namespace change is durable only after a Commit or a stable Write", b.name)
	}
	for _, ch := range changes() {
		if !ch.namespace {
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
