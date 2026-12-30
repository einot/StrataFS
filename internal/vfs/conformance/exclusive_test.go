package conformance

import (
	"bytes"
	"errors"
	"testing"
	"time"

	"strata/internal/vfs"
)

// Group G: CreateExclusive.
var createExclusiveTests = []conformanceTest{
	{"MakesAndMatches", testCreateExclusiveMakesAndMatches},
	{"ConflictsWithAnythingElse", testCreateExclusiveConflicts},
	{"RefusesAsCreateDoes", testCreateExclusiveRefusesAsCreateDoes},
	{"WhatClearsTheVerifier", testWhatClearsTheVerifier},
	{"RenameKeepsTheVerifier", testRenameKeepsTheVerifier},
	{"VerifierOfARemovedFile", testVerifierOfARemovedFile},
	{"VerifierSurvivesACrash", testVerifierSurvivesACrash},
}

// verfA and verfB are two verifiers that differ in their last byte.
var (
	verfA = [8]byte{0x01, 0x23, 0x45, 0x67, 0x89, 0xab, 0xcd, 0xef}
	verfB = [8]byte{0x01, 0x23, 0x45, 0x67, 0x89, 0xab, 0xcd, 0xee}
)

// verfZero is a verifier too: "Every eight bytes are a verifier, all zeros
// included."
var verfZero [8]byte

// wantMatch requires CreateExclusive of name with verf to answer with the file
// h: the same handle, the attributes GetAttr reports, and no change.
func (e *env) wantMatch(what string, dir vfs.Handle, name string, verf [8]byte, h vfs.Handle) {
	e.t.Helper()
	before := e.dirState(dir)
	attr := e.getAttr(h)
	got, a, err := e.fs.CreateExclusive(e.ctx, callerOwner, dir, name, verf)
	if err != nil {
		e.t.Errorf("%s: CreateExclusive with the file's verifier: %v, want no error", what, err)
		return
	}
	wantSame(e.t, what+": CreateExclusive with the file's verifier", got, h)
	if d := attrDiff(a, attr); d != "" {
		e.t.Errorf("%s: CreateExclusive returned other attributes than GetAttr: %s", what, d)
	}
	e.wantAttr(what+": after the match, the file", h, attr)
	e.wantDir(what+": after the match", dir, before)
}

// wantConflict requires CreateExclusive of name with verf to fail with ErrExist
// and change nothing.
func (e *env) wantConflict(what string, dir vfs.Handle, name string, verf [8]byte) {
	e.t.Helper()
	before := e.dirState(dir)
	h, attr := e.lookup(dir, name)
	_, _, err := e.fs.CreateExclusive(e.ctx, callerOwner, dir, name, verf)
	wantStatus(e.t, what+": CreateExclusive", err, vfs.ErrExist)
	e.wantAttr(what+": after the refusal, the object", h, attr)
	e.wantDir(what+": after the refusal", dir, before)
}

// testCreateExclusiveMakesAndMatches: "If dir does not hold name, CreateExclusive
// makes the file that Create would make given an empty SetAttr, owned by c.UID
// and c.GID"; given the same verifier again, "it returns that file's handle and
// its attributes as GetAttr would report them, and changes nothing"; given
// another, it fails with ErrExist.
//
// Source: the CreateExclusive doc comment; ADR 0041 sections 1 and 2.
func testCreateExclusiveMakesAndMatches(t *testing.T, b backend) {
	e := newEnv(t, b)
	root := e.root()
	e.chmod(root, 0o777)
	_, plain, err := e.fs.Create(e.ctx, callerOther, root, "plain", vfs.SetAttr{}, true)
	e.must("Create", err)
	h, a := e.createExclusive(callerOther, root, "by-other", verfA)
	if a.UID != callerOther.UID || a.GID != callerOther.GID {
		t.Errorf("the file is owned by %d:%d, want its creator, %d:%d", a.UID, a.GID, callerOther.UID, callerOther.GID)
	}
	if a.Type != plain.Type || a.Mode != plain.Mode || a.Size != plain.Size || a.NLink != plain.NLink {
		t.Errorf("CreateExclusive made type %d, mode %#o, size %d, nlink %d; Create makes type %d, mode %#o, size %d, "+
			"nlink %d", a.Type, a.Mode, a.Size, a.NLink, plain.Type, plain.Mode, plain.Size, plain.NLink)
	}
	e.wantAttr("GetAttr against what CreateExclusive returned", h, a)
	if _, found := e.lookup(root, "by-other"); found.FileID != a.FileID {
		t.Errorf("Lookup finds file id %d, want %d", found.FileID, a.FileID)
	}

	cases := []struct {
		name           string
		verf, conflict [8]byte
	}{
		{"file", verfA, verfB},
		{"zero", verfZero, verfA},
		{"not-zero", verfA, verfZero},
	}
	for _, tc := range cases {
		h, _ := e.createExclusive(callerOwner, root, tc.name, tc.verf)
		e.wantMatch(tc.name, root, tc.name, tc.verf, h)
		e.wantMatch(tc.name+", a third time", root, tc.name, tc.verf, h)
		e.wantConflict(tc.name+", another verifier", root, tc.name, tc.conflict)
		e.wantMatch(tc.name+", after a conflict", root, tc.name, tc.verf, h)
	}
}

// testCreateExclusiveConflicts: "If name names anything else, a regular file that
// holds no verifier or another one included, it fails with ErrExist and changes
// nothing."
//
// Source: the CreateExclusive doc comment; ADR 0041 section 2.
func testCreateExclusiveConflicts(t *testing.T, b backend) {
	e := newEnv(t, b)
	root := e.root()
	e.mkdir(callerOwner, root, "dir", 0o755)
	e.symlink(callerOwner, root, "link", "target")
	e.create(callerOwner, root, "guarded", 0o644)
	_, _, err := e.fs.Create(e.ctx, callerOwner, root, "unchecked", vfs.SetAttr{}, false)
	e.must("Create without excl", err)
	for _, name := range []string{"dir", "link", "guarded", "unchecked"} {
		e.wantConflict(name+", verifier A", root, name, verfA)
		e.wantConflict(name+", verifier of zeros", root, name, verfZero)
	}
}

// testCreateExclusiveRefusesAsCreateDoes: "It refuses a call as Create would
// refuse Create(ctx, c, dir, name, SetAttr{}, true), with the same errors in the
// same order, [...] before it looks at what name holds", "a file that holds verf
// included".
//
// Source: the CreateExclusive doc comment; ADR 0041 section 2.
func testCreateExclusiveRefusesAsCreateDoes(t *testing.T, b backend) {
	e := newEnv(t, b)
	root := e.root()
	e.chmod(root, 0o755)
	file, _ := e.createExclusive(callerOwner, root, "file", verfA)

	refused := func(what string, c vfs.Caller, dir vfs.Handle, name string, want vfs.Status) {
		t.Helper()
		_, _, createErr := e.fs.Create(e.ctx, c, dir, name, vfs.SetAttr{}, true)
		wantStatus(t, what+": Create", createErr, want)
		_, _, err := e.fs.CreateExclusive(e.ctx, c, dir, name, verfA)
		wantStatus(t, what+": CreateExclusive", err, want)
		var st vfs.Status
		if errors.As(createErr, &st) && !errors.Is(err, st) {
			t.Errorf("%s: CreateExclusive fails with %v, and Create with %v", what, err, createErr)
		}
	}

	before := e.dirState(root)
	fileBefore := e.getAttr(file)
	refused("a name that is not valid", callerOwner, root, "\xff", vfs.ErrInval)
	refused("a dir that is not a directory", callerOwner, file, "new", vfs.ErrNotDir)
	refused("no permission, a new name", callerOther, root, "new", vfs.ErrAcces)
	refused("no permission, a file with the verifier", callerOther, root, "file", vfs.ErrAcces)
	e.wantDir("after the refused calls", root, before)
	e.wantAttr("after the refused calls: the file", file, fileBefore)
	e.wantMatch("after the refused calls", root, "file", verfA, file)

	e.close()
	e.openReadOnly()
	root = e.root()
	refused("a read-only mount, a new name", callerOwner, root, "new", vfs.ErrROFS)
	refused("a read-only mount, a file with the verifier", callerOwner, root, "file", vfs.ErrROFS)
}

// testWhatClearsTheVerifier: "A file holds the verifier it was made with until
// the first SetAttr that has set at least one attribute, the first Write that has
// written at least one byte, or the first Create that has given it a size,
// whichever comes first. From then on it holds none, and no verifier matches it.
// No other call clears it".
//
// Source: the CreateExclusive, SetAttr and Write doc comments; ADR 0041 section
// 3; ADR 0077 section 1.
func testWhatClearsTheVerifier(t *testing.T, b backend) {
	set := func(sa vfs.SetAttr) func(e *env, h vfs.Handle) {
		return func(e *env, h vfs.Handle) { e.setAttr(callerOwner, h, sa) }
	}
	create := func(c vfs.Caller, sa vfs.SetAttr) func(e *env, h vfs.Handle) {
		return func(e *env, h vfs.Handle) {
			got, _, err := e.fs.Create(e.ctx, c, e.root(), "file", sa, false)
			e.must("Create without excl of the file", err)
			wantSame(e.t, "Create without excl of the file", got, h)
		}
	}
	cases := []struct {
		name   string
		clears bool
		do     func(e *env, h vfs.Handle)
	}{
		{"SetAttr of the mode", true, set(vfs.SetAttr{Mode: ptr(uint32(0o600))})},
		{"SetAttr of the owner it has", true, set(vfs.SetAttr{UID: ptr(uint32(1000))})},
		{"SetAttr of a size of 0", true, set(vfs.SetAttr{Size: ptr(uint64(0))})},
		{"SetAttr of a size of 10", true, set(vfs.SetAttr{Size: ptr(uint64(10))})},
		{"SetAttr of a time", true, set(vfs.SetAttr{MTime: serverTime()})},
		{"Write of one byte", true, func(e *env, h vfs.Handle) {
			e.write(callerOwner, h, 0, []byte("x"), vfs.Unstable)
		}},
		{"Create with a size of 0", true, create(callerOwner, vfs.SetAttr{Size: ptr(uint64(0))})},
		{"Create with a size of 10", true, create(callerOwner, vfs.SetAttr{Size: ptr(uint64(10))})},
		{"Create by root with a size of 0", true, create(callerRoot, vfs.SetAttr{Size: ptr(uint64(0))})},
		{"Create without a size", false, create(callerOwner, vfs.SetAttr{})},
		{"Create with a mode and times, and without a size", false, create(callerOwner,
			vfs.SetAttr{Mode: ptr(uint32(0o600)), ATime: serverTime(), MTime: serverTime()})},
		{"Create by root without a size", false, create(callerRoot, vfs.SetAttr{})},
		// The caller may write neither the file nor the directory, so each backend refuses it.
		{"a refused Create with a size of 0", false, func(e *env, h vfs.Handle) {
			e.chmod(e.root(), 0o755)
			_, _, err := e.fs.Create(e.ctx, callerOther, e.root(), "file", vfs.SetAttr{Size: ptr(uint64(0))}, false)
			wantStatus(e.t, "Create with a size by another user", err, vfs.ErrAcces)
		}},
		{"SetAttr of nothing", false, set(vfs.SetAttr{})},
		{"SetAttr of a guard that matches", false, func(e *env, h vfs.Handle) {
			e.setAttr(callerOwner, h, vfs.SetAttr{Guard: ptr(e.getAttr(h).CTime)})
		}},
		{"a refused SetAttr", false, func(e *env, h vfs.Handle) {
			_, err := e.fs.SetAttr(e.ctx, callerOther, h, vfs.SetAttr{Mode: ptr(uint32(0o600))})
			wantStatus(e.t, "SetAttr of the mode by another user", err, vfs.ErrPerm)
		}},
		{"Write of no bytes", false, func(e *env, h vfs.Handle) {
			_, _, err := e.fs.Write(e.ctx, callerOwner, h, 0, nil, vfs.Unstable)
			e.must("Write of no bytes", err)
		}},
		{"Commit", false, func(e *env, h vfs.Handle) { e.commit() }},
		{"SetAttr with a guard that differs", false, func(e *env, h vfs.Handle) {
			sa := vfs.SetAttr{Mode: ptr(uint32(0o600)), Guard: ptr(e.getAttr(h).CTime.Add(-time.Hour))}
			_, err := e.fs.SetAttr(e.ctx, callerOwner, h, sa)
			wantStatus(e.t, "SetAttr with a guard that differs (ADR 0041 section 3)", err, vfs.ErrNotSync)
		}},
		{"a refused Write", false, func(e *env, h vfs.Handle) {
			_, _, err := e.fs.Write(e.ctx, callerOther, h, 0, []byte("x"), vfs.Unstable)
			wantStatus(e.t, "Write by another user (ADR 0041 section 3)", err, vfs.ErrAcces)
		}},
		{"Read", false, func(e *env, h vfs.Handle) {
			_, _, err := e.fs.Read(e.ctx, callerOwner, h, 0, 10)
			e.must("Read of the file (ADR 0041 section 3)", err)
		}},
		{"Access", false, func(e *env, h vfs.Handle) {
			_, err := e.fs.Access(e.ctx, callerOwner, h, accessAll)
			e.must("Access of the file (ADR 0041 section 3)", err)
		}},
		{"Create with excl", false, func(e *env, h vfs.Handle) {
			_, _, err := e.fs.Create(e.ctx, callerOwner, e.root(), "file", vfs.SetAttr{Mode: ptr(uint32(0o600))}, true)
			wantStatus(e.t, "Create with excl of the file (ADR 0041 section 3)", err, vfs.ErrExist)
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t, b)
			h, _ := e.createExclusive(callerOwner, e.root(), "file", verfA)
			tc.do(e, h)
			if !tc.clears {
				e.wantMatch("after "+tc.name, e.root(), "file", verfA, h)
				return
			}
			e.wantConflict("after "+tc.name, e.root(), "file", verfA)
			e.wantConflict("after "+tc.name+", a verifier of zeros", e.root(), "file", verfZero)
		})
	}
}

// testRenameKeepsTheVerifier: "The verifier belongs to the file, not to the name:
// Rename, which sets the file's ctime, neither clears it nor leaves it behind."
//
// Source: the CreateExclusive doc comment; ADR 0041 section 3.
func testRenameKeepsTheVerifier(t *testing.T, b backend) {
	e := newEnv(t, b)
	root := e.root()
	h, made := e.createExclusive(callerOwner, root, "old", verfA)
	e.must("Rename", e.fs.Rename(e.ctx, callerOwner, root, "old", root, "new"))
	e.wantMatch("after a Rename, at the new name", root, "new", verfA, h)
	if _, a := e.createExclusive(callerOwner, root, "old", verfA); a.FileID == made.FileID {
		t.Errorf("after a Rename, CreateExclusive of the old name answered with the renamed file")
	}
}

// testVerifierOfARemovedFile: the verifier "lasts exactly as long as the file does".
// So once the file is removed, the same call makes another file, and the old handle
// does not reach it.
//
// Source: the CreateExclusive, Remove and Handle doc comments; ADR 0041 sections 1
// and 4; ADR 0017 section 1.
func testVerifierOfARemovedFile(t *testing.T, b backend) {
	const ref = " (ADR 0041 section 4)"
	e := newEnv(t, b)
	root := e.root()
	old, _ := e.createExclusive(callerOwner, root, "file", verfA)
	e.must("Remove", e.fs.Remove(e.ctx, callerOwner, root, "file"))
	h, a := e.createExclusive(callerOwner, root, "file", verfA)
	if bytes.Equal(h, old) {
		t.Errorf("after a Remove, CreateExclusive with the same verifier returned the handle of the removed file, %x%s", old, ref)
	}
	e.wantGone("the removed file"+ref, old, vfs.TypeReg)
	found, _ := e.lookup(root, "file")
	wantSame(t, "Lookup after the second CreateExclusive"+ref, found, h)
	e.wantAttr("the second file, after the calls with the old handle"+ref, h, a)
	e.wantMatch("the second file"+ref, root, "file", verfA, h)
}

// testVerifierSurvivesACrash: "The verifier is stored in the same change that
// makes the file, so it lasts exactly as long as the file does, across a restart
// included." That it was cleared is durable too, as every change is after a
// Commit.
//
// Source: the CreateExclusive and Commit doc comments; ADR 0041 section 4.
func testVerifierSurvivesACrash(t *testing.T, b backend) {
	e := newEnv(t, b)
	e.createExclusive(callerOwner, e.root(), "file", verfA)
	e.createExclusive(callerOwner, e.root(), "zero", verfZero)
	cleared, _ := e.createExclusive(callerOwner, e.root(), "cleared", verfA)
	e.chmod(cleared, 0o600)
	e.commit()
	e.crash()
	e.openWritable()

	root := e.root()
	file, _ := e.lookup(root, "file")
	e.wantMatch("after a crash", root, "file", verfA, file)
	e.wantConflict("after a crash, another verifier", root, "file", verfB)
	zero, _ := e.lookup(root, "zero")
	e.wantMatch("after a crash, a verifier of zeros", root, "zero", verfZero, zero)
	e.wantConflict("after a crash, a file whose verifier was cleared", root, "cleared", verfA)
}
