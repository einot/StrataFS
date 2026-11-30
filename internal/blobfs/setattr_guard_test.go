package blobfs

// Clean-room tests for #99, "A guarded SETATTR checks its guard outside the
// filesystem's lock", written without reading the implementation, from ADR
// 0030 (docs/adr/0030-a-guarded-setattr-compares-its-guard-where-it-applies-the-change.md)
// section 11, its test surface, and the sections each test names; from
// internal/vfs/vfs.go (vfs.SetAttr.Guard, and the doc comments of FS.SetAttr
// and FS.Create); and from the harnesses of ADR 0023 section 11 as ADR 0024
// section 7 uses them, and of commit_window_test.go.
//
// The contract: a SetAttr with sa.Guard set applies sa only if the object's
// ctime is *sa.Guard, as time.Time.Equal compares them, in the same step that
// applies sa; otherwise it fails with vfs.ErrNotSync and changes nothing. That
// error comes after every other refusal. Create, Mkdir and Symlink refuse a set
// Guard with vfs.ErrInval.
//
// Covered, with the names ADR 0030 section 11 pins:
//   - G1, TestASetAttrWhoseGuardMatchesIsApplied (sections 1 and 2);
//   - G2, TestASetAttrWhoseGuardDiffersAppliesNothing (sections 2 and 5; the
//     issue's done-when);
//   - G3, TestAnEmptySetAttrWhoseGuardMatchesChangesNothing (section 1);
//   - G4, TestTheGuardIsComparedInTheHoldThatAppliesASize (section 2, step 4;
//     the issue's done-when);
//   - G5, TestTheGuardIsComparedAfterEveryOtherCheck (section 3);
//   - G6, TestACreationRefusesAGuard (section 7);
//   - G7, TestAGuardThatAlreadyFailsDoesNotWaitForTheCommitGate (section 2,
//     step 2; Assumption 6).
//
// The safety rules are ADR 0023 section 11's, as ADR 0024 section 7 and ADR
// 0030 section 11 give them: every bucket is under the test's t.TempDir(); in
// G1 to G3, G5 and G6 every New and every FS call runs in uc43Go and is waited
// for under uc43Bound; G4's and G7's calls run in bpGo under btHangBound; G4's
// one fixed wait is cwSettleGrace, as TestCommitWindowTruncateDuringSettleIsWholeOrAbsent
// waits, and G7's wait of up to btHangBound bounds a call that must return,
// and ends when it does; every hold is opened by a cleanup; nothing else
// sleeps or polls, and nothing is parallel. FS.dirty and FS.changes are read only through sa24Read,
// and no FS field is written: FS.perm is left as it is.

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"strata/internal/vfs"
)

// gd30Payload is the 100 bytes G1 to G3 write to their file.
func gd30Payload() []byte {
	p := make([]byte, 100)
	for i := range p {
		p[i] = byte(i*11 + 5)
	}
	return p
}

// gd30Describe spells the fields sa sets, its guard included, for failure
// messages.
func gd30Describe(sa vfs.SetAttr) string {
	s := sa24Describe(sa)
	if sa.Guard == nil {
		return s + " with no guard"
	}
	return s + " with the guard " + sa.Guard.Format(time.RFC3339Nano)
}

// gd30MaxSize returns fs.MaxFileSize(), which must leave room for a size above
// it.
func gd30MaxSize(e *uc43Env, fs *FS, where string) uint64 {
	e.t.Helper()
	m := uc43Go(e, func() uint64 { return fs.MaxFileSize() }).wait(e.t, "MaxFileSize", where)
	if m == math.MaxUint64 {
		e.t.Fatalf("setup: MaxFileSize() is the largest uint64, so no size above it can be asked for (%s)", where)
	}
	return m
}

// gd30WantApplied runs testCaller's SetAttr of s's file with sa, whose guard
// matches, and requires it to have been applied: it returns nil with every
// attribute sa sets, GetAttr then reports what it returned, and FS.dirty is
// true (ADR 0030 sections 1 and 2).
func gd30WantApplied(t *testing.T, s *sa24Env, sa vfs.SetAttr, where string) {
	t.Helper()
	e := s.e
	what := fmt.Sprintf("testCaller's SetAttr %s of %q", gd30Describe(sa), s.name)
	r := sa24SetAttr(e, s.fs, testCaller, s.h, sa, what, where)
	if r.err != nil {
		t.Fatalf("%s = %v, want nil: the guard is the file's ctime, so the call is applied as it would be with no "+
			"guard (ADR 0030 sections 1 and 2; %s)", what, r.err, where)
	}
	if d := sa24Unapplied(r.v, sa); d != "" {
		t.Errorf("%s returned attributes with %s: a SetAttr that returns nil has applied all of sa (ADR 0024 "+
			"section 2; ADR 0030 section 1; %s)", what, d, where)
	}
	got := sa24GetAttr(e, s.fs, s.h, fmt.Sprintf("GetAttr of %q after %s", s.name, what), where)
	if d := sa24Diff(r.v, got); d != "" {
		t.Errorf("after %s, GetAttr of %q reports %s against what the call returned; want the same attributes "+
			"(ADR 0030 section 11; %s)", what, s.name, d, where)
	}
	if f := sa24Read(e, s.fs, "reading FS.dirty after "+what, where); !f.dirty {
		t.Errorf("after %s, FS.dirty is false, want true: an applied SetAttr marks the namespace dirty (ADR 0024 "+
			"section 1; %s)", what, where)
	}
}

// TestASetAttrWhoseGuardMatchesIsApplied is G1 of ADR 0030 section 11
// (sections 1 and 2).
//
// For each sa of {Mode 0o600}, {Size 10}, {Size 10, Mode 0o600} and {ATime t1,
// MTime t2}, on a fresh sa24Setup of a file with 100 bytes: ct0 is read with
// GetAttr; testCaller's SetAttr with sa and Guard a copy of ct0 returns nil;
// sa24Unapplied of what it returned is empty; GetAttr reports what it
// returned; and FS.dirty is true. Once more with {Mode 0o600} and Guard ct0
// rebuilt in another Location: applied, since the comparison is
// time.Time.Equal.
func TestASetAttrWhoseGuardMatchesIsApplied(t *testing.T) {
	payload := gd30Payload()
	t1, t2 := sa24Times()
	cases := []struct {
		name string
		sa   vfs.SetAttr
	}{
		{"a mode", vfs.SetAttr{Mode: sa24U32(0o600)}},
		{"a size", vfs.SetAttr{Size: sa24U64(10)}},
		{"a size and a mode", vfs.SetAttr{Size: sa24U64(10), Mode: sa24U32(0o600)}},
		{"the times", vfs.SetAttr{ATime: sa24At(t1), MTime: sa24At(t2)}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			where := "G1, " + tc.name + "; ADR 0030 sections 1, 2 and 11"
			s := sa24Setup(t, "f.bin", payload, where)
			ct0 := sa24GetAttr(s.e, s.fs, s.h, `GetAttr of "f.bin" before the guarded call`, where).CTime
			sa := tc.sa
			sa.Guard = sa24Time(ct0)
			gd30WantApplied(t, s, sa, where)
		})
	}

	t.Run("a guard in another Location", func(t *testing.T) {
		const where = "G1, a guard in another Location; ADR 0030 sections 1, 2 and 11"
		s := sa24Setup(t, "f.bin", payload, where)
		ct0 := sa24GetAttr(s.e, s.fs, s.h, `GetAttr of "f.bin" before the guarded call`, where).CTime
		other := time.Unix(ct0.Unix(), int64(ct0.Nanosecond())).In(time.FixedZone("x", 3600))
		if !other.Equal(ct0) {
			t.Fatalf("test bug: the rebuilt guard %s is not Equal to ct0 %s", other.Format(time.RFC3339Nano),
				ct0.Format(time.RFC3339Nano))
		}
		gd30WantApplied(t, s, vfs.SetAttr{Mode: sa24U32(0o600), Guard: &other}, where)
	})
}

// TestASetAttrWhoseGuardDiffersAppliesNothing is G2 of ADR 0030 section 11
// (sections 2 and 5; the issue's done-when).
//
// On one sa24Setup of a file with 100 bytes, committed: for each sa of {},
// {Mode 0o600}, {UID 501}, {GID 20}, {ATime t1, MTime t2}, {Size 10}, {Size
// 0}, {Size 200} and {Size 0, Mode 0o600}, and each guard of ct0 + 1 ns, ct0 -
// 1 ns, ct0 - 1 s, the epoch and the zero time, testCaller's SetAttr returns
// an error for which errors.Is(err, vfs.ErrNotSync), and the zero vfs.Attr;
// after each, GetAttr reports every attribute as before, the ctime included,
// FS.dirty is false and FS.changes is what it was after the setup's Sync.
// After all of them, a Sync returns nil and the harness has recorded no store
// call since the setup's Sync returned.
//
// Every sa here is one the policy allows testCaller, its file's owner, so the
// guard is the only reason to refuse it. A combination that fails stops the
// test, since the file is then no longer as the setup left it and the later
// combinations would show nothing.
func TestASetAttrWhoseGuardDiffersAppliesNothing(t *testing.T) {
	const where = "G2, ADR 0030 sections 2, 5 and 11"
	s := sa24Setup(t, "f.bin", gd30Payload(), where)
	e := s.e
	before := sa24GetAttr(e, s.fs, s.h, `GetAttr of "f.bin" before the guarded calls`, where)
	ct0 := before.CTime

	t1, t2 := sa24Times()
	sas := []vfs.SetAttr{
		{},
		{Mode: sa24U32(0o600)},
		{UID: sa24U32(501)},
		{GID: sa24U32(20)},
		{ATime: sa24At(t1), MTime: sa24At(t2)},
		{Size: sa24U64(10)},
		{Size: sa24U64(0)},
		{Size: sa24U64(200)},
		{Size: sa24U64(0), Mode: sa24U32(0o600)},
	}
	guards := []struct {
		name string
		g    time.Time
	}{
		{"ct0 + 1ns", ct0.Add(time.Nanosecond)},
		{"ct0 - 1ns", ct0.Add(-time.Nanosecond)},
		{"ct0 - 1s", ct0.Add(-time.Second)},
		{"the epoch", time.Unix(0, 0)},
		{"the zero time", time.Time{}},
	}
	for _, sa0 := range sas {
		for _, g := range guards {
			sa := sa0
			sa.Guard = sa24Time(g.g)
			what := fmt.Sprintf("testCaller's SetAttr %s of \"f.bin\" with the guard %s", sa24Describe(sa), g.name)
			r := sa24SetAttr(e, s.fs, testCaller, s.h, sa, what, where)
			if !errors.Is(r.err, vfs.ErrNotSync) {
				t.Errorf("%s = %v, want an error for which errors.Is(err, vfs.ErrNotSync): the guard is not the "+
					"file's ctime %s, and the policy allows the rest (ADR 0030 section 2; RFC 1813 section 3.3.2; %s)",
					what, r.err, ct0.Format(time.RFC3339Nano), where)
			}
			if r.v != (vfs.Attr{}) {
				t.Errorf("%s returned attributes %+v, want the zero vfs.Attr: a refused SetAttr returns the zero "+
					"vfs.Attr with its error (ADR 0030 section 5; %s)", what, r.v, where)
			}
			after := sa24GetAttr(e, s.fs, s.h, `GetAttr of "f.bin" after `+what, where)
			if d := sa24Diff(before, after); d != "" {
				t.Errorf("after %s, GetAttr of \"f.bin\" reports %s; want every attribute as it was, the ctime "+
					"included: a guard that does not match preserves the object's attributes (ADR 0030 section 5; "+
					"RFC 1813 section 3.3.2; %s)", what, d, where)
			}
			f := sa24Read(e, s.fs, "reading FS.dirty and FS.changes after "+what, where)
			if f.dirty {
				t.Errorf("after %s, FS.dirty is true, want false: a refused SetAttr leaves FS.dirty as it was (ADR "+
					"0030 section 5; %s)", what, where)
			}
			if f.changes != s.c0 {
				t.Errorf("after %s, FS.changes is %d, want %d, its value after the setup's Sync: a refused SetAttr "+
					"leaves FS.changes as it was (ADR 0030 section 5; %s)", what, f.changes, s.c0, where)
			}
			if t.Failed() {
				t.Fatalf("stopping after %s: the file may no longer be as the setup left it, so the later "+
					"combinations would show nothing (%s)", what, where)
			}
		}
	}

	if err := e.sync(s.fs, "the Sync after every guarded call", where); err != nil {
		t.Errorf("the Sync after every guarded call = %v, want nil: with nothing changed since the last seal a "+
			"Sync returns nil (ADR 0023 section 3; %s)", err, where)
	}
	if calls := e.h.records()[s.mark:]; len(calls) != 0 {
		t.Errorf("the harness recorded %v between the setup's Sync and the return of the Sync after every guarded "+
			"call, want no call: a SetAttr refused for its guard changes nothing, so the next Sync makes no store "+
			"call (ADR 0030 section 5; %s)", calls, where)
	}
}

// TestAnEmptySetAttrWhoseGuardMatchesChangesNothing is G3 of ADR 0030 section
// 11 (section 1: "A guard that matches, on a call that sets nothing else,
// changes nothing").
//
// On a sa24Setup of a file with 100 bytes, testCaller's SetAttr with {Guard:
// &ct0} alone returns nil and attributes with sa24Diff empty against the
// setup's; FS.dirty is false and FS.changes unchanged; and a Sync makes no
// store call.
func TestAnEmptySetAttrWhoseGuardMatchesChangesNothing(t *testing.T) {
	const where = "G3, ADR 0030 sections 1 and 11"
	s := sa24Setup(t, "f.bin", gd30Payload(), where)
	e := s.e
	ct0 := sa24GetAttr(e, s.fs, s.h, `GetAttr of "f.bin" before the guarded call`, where).CTime

	sa := vfs.SetAttr{Guard: sa24Time(ct0)}
	what := fmt.Sprintf(`testCaller's SetAttr %s of "f.bin"`, gd30Describe(sa))
	r := sa24SetAttr(e, s.fs, testCaller, s.h, sa, what, where)
	if r.err != nil {
		t.Errorf("%s = %v, want nil: the guard matches, and the call sets nothing else (ADR 0030 section 1; %s)",
			what, r.err, where)
	} else if d := sa24Diff(s.before, r.v); d != "" {
		t.Errorf("%s returned attributes with %s; want the file's attributes as they were: a guard that matches, "+
			"on a call that sets nothing else, changes nothing (ADR 0030 section 1; %s)", what, d, where)
	}
	after := sa24GetAttr(e, s.fs, s.h, `GetAttr of "f.bin" after `+what, where)
	if d := sa24Diff(s.before, after); d != "" {
		t.Errorf("after %s, GetAttr reports %s; want every attribute as it was (ADR 0030 section 1; %s)", what, d,
			where)
	}
	f := sa24Read(e, s.fs, "reading FS.dirty and FS.changes after "+what, where)
	if f.dirty {
		t.Errorf("after %s, FS.dirty is true, want false: a call that applies nothing marks nothing (ADR 0024 "+
			"section 2, \"The empty call\"; ADR 0030 section 1; %s)", what, where)
	}
	if f.changes != s.c0 {
		t.Errorf("after %s, FS.changes is %d, want %d (ADR 0030 section 1; %s)", what, f.changes, s.c0, where)
	}
	if err := e.sync(s.fs, "the Sync after "+what, where); err != nil {
		t.Errorf("the Sync after %s = %v, want nil (ADR 0023 section 3; %s)", what, err, where)
	}
	if calls := e.h.records()[s.mark:]; len(calls) != 0 {
		t.Errorf("the harness recorded %v between the setup's Sync and the return of the Sync after %s, want no "+
			"call (ADR 0030 section 1; %s)", calls, what, where)
	}
}

// TestTheGuardIsComparedInTheHoldThatAppliesASize is G4 of ADR 0030 section
// 11 (section 2, step 4; the issue's done-when).
//
// Built as TestARefusedSetAttrWithASizeDoesNotWaitForTheCommitGate is: A is
// seeded at 2cs and B (sa24B) with 100 bytes, each through a mount of its own;
// the bucket is mounted afresh behind a bpStore; held.bin is created and
// written; hold 1 is armed and a Sync started; A is truncated to cwCut; hold 2
// is armed on the Put of A's shortened chunk 1; hold 1 is opened; and the Sync
// enters hold 2, where it holds the commit gate for writing. Then:
//
//  1. ct0, B's ctime, is read with bpGetAttr;
//  2. testCaller's SetAttr of B with {Size 10, Guard &ct0} is started with
//     bpGo, and waited for until it returns or cwSettleGrace passes. If it has
//     returned, the test fails: a call whose pre-check passes waits for the
//     gate (ADR 0024 section 2);
//  3. testCaller's SetAttr of B with {Mode 0o600} and no guard returns nil
//     while the gate is held (ADR 0012 section 9 item 6); bpGetAttr reports a
//     ctime ct1 not Equal to ct0, and size 100;
//  4. hold 2 is opened; the Sync returns nil; the guarded call returns an
//     error for which errors.Is(err, vfs.ErrNotSync);
//  5. bpGetAttr of B reports size 100, mode 0o600 and ctime Equal to ct1; and
//     after a further Sync that returns nil, a fresh mount finds B at 100
//     bytes, its seeded bytes, with mode 0o600.
//
// A correct implementation passes this whatever the scheduling: if the guarded
// call had not passed its pre-check by step 3, the pre-check itself refuses it
// with vfs.ErrNotSync, since the ctime has moved by then.
func TestTheGuardIsComparedInTheHoldThatAppliesASize(t *testing.T) {
	st := bpLocal(t)
	aData := bpSeedFile(t, st, cwA, 2*bpCS)
	bData := bpSeedFile(t, st, sa24B, 100)
	bps := &bpStore{Store: st}
	fs := bpNew(t, bps, -1, quietLog())
	a, aAttr := bpLookup(t, fs, cwA)
	b, bAttr := bpLookup(t, fs, sa24B)
	if bAttr.Size != uint64(len(bData)) || bAttr.UID != testCaller.UID {
		t.Fatalf("setup: %s has size %d and uid %d, want %d and %d", sa24B, bAttr.Size, bAttr.UID, len(bData),
			testCaller.UID)
	}
	m := &cwMount{st: st, bps: bps, fs: fs, a: a, aID: aAttr.FileID, aData: aData}
	m.createHeld(t)

	sc := m.holdSync(t)
	m.truncateA(t, cwCut, "while a Sync is held in its first pass")

	gate2 := newBTGate(t)
	put2 := &bpHook{key: cwKey(aData[bpCS:cwCut]), entered: make(chan struct{}), gate: gate2.ch}
	bps.setPut(put2)

	m.gate.open()
	select {
	case <-put2.entered:
	case <-sc.done:
		t.Fatalf("setup: the Sync ended, returning %v (panic: %v), without uploading a.bin's shortened chunk 1, so "+
			"the test cannot hold it in its settle pass (ADR 0012 §9 item 5)", sc.val, sc.pval)
	case <-time.After(btHangBound):
		t.Fatalf("setup: the Sync neither entered the Put of a.bin's shortened chunk 1 nor returned within %v "+
			"after hold 1 was opened (ADR 0012 §9 item 5)", btHangBound)
	}

	// Step 1.
	ct0 := bpGetAttr(t, fs, b, "GetAttr of "+sa24B+" before the guarded call").CTime

	// Step 2.
	guarded := vfs.SetAttr{Size: sa24U64(10), Guard: sa24Time(ct0)}
	what := fmt.Sprintf("testCaller's SetAttr %s of %s", gd30Describe(guarded), sa24B)
	call := bpGo(func() error {
		_, err := fs.SetAttr(context.Background(), testCaller, b, guarded)
		return err
	})
	select {
	case <-call.done:
		t.Fatalf("%s returned (%v) within %v while a Sync holds the commit gate for writing: its guard is B's "+
			"ctime and the policy allows the size, so its pre-check passes and it must wait for the gate (ADR 0024 "+
			"section 2; ADR 0030 section 2)", what, call.val, cwSettleGrace)
	case <-time.After(cwSettleGrace):
	}

	// Step 3.
	modeWhat := "testCaller's SetAttr {Mode 0o600} of " + sa24B + " with no guard, while the gate is held"
	if err := bpDo(t, modeWhat, func() error {
		_, err := fs.SetAttr(context.Background(), testCaller, b, vfs.SetAttr{Mode: sa24U32(0o600)})
		return err
	}); err != nil {
		t.Fatalf("%s = %v, want nil: a SetAttr that sets no size returns while a Sync holds the commit gate (ADR "+
			"0012 §9 item 6)", modeWhat, err)
	}
	mid := bpGetAttr(t, fs, b, "GetAttr of "+sa24B+" after "+modeWhat)
	ct1 := mid.CTime
	if ct1.Equal(ct0) {
		t.Fatalf("setup: after %s, %s's ctime %s is Equal to ct0, so the guarded call's guard still matches and "+
			"the test shows nothing", modeWhat, sa24B, ct1.Format(time.RFC3339Nano))
	}
	if mid.Size != uint64(len(bData)) {
		t.Errorf("after %s, while %s waits for the gate, %s has size %d, want %d: the guarded call has not been "+
			"applied (ADR 0024 section 2)", modeWhat, what, sa24B, mid.Size, len(bData))
	}

	// Step 4.
	gate2.open()
	if err := sc.wait(t, "the Sync, after hold 2 was opened"); err != nil {
		t.Errorf("the Sync, after hold 2 was opened, = %v, want nil against a healthy writable store", err)
	}
	if err := call.wait(t, what+", once hold 2 was opened"); !errors.Is(err, vfs.ErrNotSync) {
		t.Errorf("%s = %v, want an error for which errors.Is(err, vfs.ErrNotSync): B's ctime moved, by the mode "+
			"change, between its pre-check and the hold that applies the size, and the guard is compared again in "+
			"that hold (ADR 0030 section 2, step 4; #99)", what, err)
	}

	// Step 5.
	got := bpGetAttr(t, fs, b, "GetAttr of "+sa24B+" after the guarded call returned")
	if got.Size != uint64(len(bData)) || got.Mode != 0o600 || !got.CTime.Equal(ct1) {
		t.Errorf("after %s, %s has size %d, mode %#o and ctime %s; want size %d, mode 0600 and ctime %s: a "+
			"SetAttr refused for its guard changes nothing (ADR 0030 section 5)", what, sa24B, got.Size, got.Mode,
			got.CTime.Format(time.RFC3339Nano), len(bData), ct1.Format(time.RFC3339Nano))
	}
	if err := bpSync(t, fs, "a further Sync"); err != nil {
		t.Fatalf("a further Sync = %v, want nil against a healthy writable store", err)
	}
	fs2, h2, attr := wsRemountLookup(t, st, sa24B)
	if attr.Size != uint64(len(bData)) || attr.Mode != 0o600 {
		t.Errorf("a fresh mount finds %s with size %d and mode %#o, want size %d and mode 0600 (ADR 0030 section "+
			"5)", sa24B, attr.Size, attr.Mode, len(bData))
	}
	bpWantFile(t, fs2, h2, bData, sa24B+" on a fresh mount, after the guarded call was refused")
}

// gd30Objects is G5's setup: a writable mount on which testCaller made the
// file f (mode 0o644, 100 bytes), the directory d and the symlink ln, and made
// and removed the file g, whose handle is kept; then Synced.
type gd30Objects struct {
	e                    *uc43Env
	fs                   *FS
	root, f, d, ln, gone vfs.Handle
}

// gd30G5Setup makes G5's setup.
func gd30G5Setup(t *testing.T, where string) *gd30Objects {
	t.Helper()
	e := uc43Setup(t)
	o := &gd30Objects{e: e}
	o.fs = e.newFS(where)
	o.root = e.root(o.fs, where)
	o.f = e.create(o.fs, o.root, "f", where)
	e.write(o.fs, o.f, 0, gd30Payload(), `setup: testCaller's Write of 100 bytes at 0 of "f"`, where)
	o.d = e.mkdir(o.fs, o.root, "d", where)
	o.ln = e.symlink(o.fs, o.root, "ln", "f", where)
	o.gone = e.create(o.fs, o.root, "g", where)
	if err := pwRemove(e, o.fs, testCaller, o.root, "g", `setup: testCaller's Remove(root, "g")`, where); err != nil {
		t.Fatalf("setup: testCaller's Remove(root, \"g\") = %v, want nil (%s)", err, where)
	}
	if err := e.sync(o.fs, "setup: testCaller's Sync", where); err != nil {
		t.Fatalf("setup: Sync = %v, want nil against a healthy store (%s)", err, where)
	}
	a := sa24GetAttr(e, o.fs, o.f, `setup: GetAttr of "f"`, where)
	if a.Type != vfs.TypeReg || a.Mode != 0o644 || a.UID != testCaller.UID || a.GID != testCaller.GID ||
		a.Size != 100 {
		t.Fatalf("setup: \"f\" is type %d, mode %#o, owned by %d:%d, of %d bytes; want a regular file of mode 0644 "+
			"owned by %d:%d of 100 bytes (%s)", a.Type, a.Mode, a.UID, a.GID, a.Size, testCaller.UID,
			testCaller.GID, where)
	}
	return o
}

// gd30Named is an object G5 checks is unchanged.
type gd30Named struct {
	name string
	h    vfs.Handle
}

// gd30Snapshot returns GetAttr of each object.
func gd30Snapshot(e *uc43Env, fs *FS, objs []gd30Named, when, where string) []vfs.Attr {
	e.t.Helper()
	out := make([]vfs.Attr, len(objs))
	for i, o := range objs {
		out[i] = sa24GetAttr(e, fs, o.h, fmt.Sprintf("GetAttr of %q %s", o.name, when), where)
	}
	return out
}

// gd30WantUnchanged requires each object's attributes to be what before holds.
func gd30WantUnchanged(e *uc43Env, fs *FS, objs []gd30Named, before []vfs.Attr, what, where string) {
	e.t.Helper()
	after := gd30Snapshot(e, fs, objs, "after "+what, where)
	for i, o := range objs {
		if d := sa24Diff(before[i], after[i]); d != "" {
			e.t.Errorf("after %s, GetAttr of %q reports %s; want every attribute as it was: a refused SetAttr "+
				"changes nothing (ADR 0030 section 5; %s)", what, o.name, d, where)
		}
	}
}

// gd30Call is one of G5's calls and what it must return. A nil want means any
// error that is not vfs.ErrNotSync.
type gd30Call struct {
	who    string
	c      vfs.Caller
	target string
	h      vfs.Handle
	sa     vfs.SetAttr
	want   error
	wname  string
	why    string
}

// gd30Run makes each call with the guard stale and checks what it returned and
// that objs are unchanged.
func gd30Run(e *uc43Env, fs *FS, calls []gd30Call, objs []gd30Named, stale time.Time, where string) {
	e.t.Helper()
	for _, c := range calls {
		sa := c.sa
		sa.Guard = sa24Time(stale)
		what := fmt.Sprintf("%s's SetAttr %s of %s", c.who, gd30Describe(sa), c.target)
		before := gd30Snapshot(e, fs, objs, "before "+what, where)
		r := sa24SetAttr(e, fs, c.c, c.h, sa, what, where)
		switch {
		case c.want == nil:
			if r.err == nil || errors.Is(r.err, vfs.ErrNotSync) {
				e.t.Errorf("%s = %v, want an error that is not vfs.ErrNotSync: %s (ADR 0030 section 3; %s)", what,
					r.err, c.why, where)
			}
		case !errors.Is(r.err, c.want):
			e.t.Errorf("%s = %v, want %s: %s (ADR 0030 section 3; %s)", what, r.err, c.wname, c.why, where)
		}
		if r.v != (vfs.Attr{}) {
			e.t.Errorf("%s returned attributes %+v, want the zero vfs.Attr: a refused SetAttr returns the zero "+
				"vfs.Attr (ADR 0030 section 5; %s)", what, r.v, where)
		}
		gd30WantUnchanged(e, fs, objs, before, what, where)
	}
}

// TestTheGuardIsComparedAfterEveryOtherCheck is G5 of ADR 0030 section 11
// (section 3).
//
// Each call is made with the guard stale, time.Unix(1, 0), which matches no
// object the test makes, and must return the error named, by errors.Is, and
// not vfs.ErrNotSync; after each, f, d and ln are as they were. On a writable
// mount with testCaller's file f (mode 0o644, 100 bytes), directory d, symlink
// ln and g, a file it then removed, keeping the handle:
//   - testCaller's {Size MaxFileSize()+1} of f: vfs.ErrFBig;
//   - testCaller's {Mode 0o600} of g: vfs.ErrStale; of vfs.Handle{1, 2, 3}:
//     vfs.ErrBadHandle;
//   - sa24Other's {Size 0} of f: vfs.ErrAcces;
//   - sa24Other's {Mode 0o600} of f: vfs.ErrPerm;
//   - testCaller's {UID 0} of f: vfs.ErrPerm;
//   - testCaller's {Size 0} of d: vfs.ErrIsDir;
//   - testCaller's {Size 0} of ln: vfs.ErrInval;
//   - sa24Other's {ATime t1}, a client time, of f: vfs.ErrPerm, since ADR 0031
//     section 2 pinned U6;
//   - sa24Other's {ATime the server's, MTime the server's} of f: vfs.ErrAcces,
//     since f's mode 0o644 gives it no write permission (ADR 0031 section 2);
//   - and, for contrast, testCaller's {Size 0} and {Mode 0o600} of f:
//     vfs.ErrNotSync.
//
// Then, in two subtests made as ADR 0025 section 6's A9 makes them, each from
// its own setup: on a read-only mount of the same bucket, testCaller's {Mode
// 0o600} and {Size 0} of f return vfs.ErrROFS; on a diverged mount,
// vfs.ErrStale.
func TestTheGuardIsComparedAfterEveryOtherCheck(t *testing.T) {
	stale := time.Unix(1, 0)
	t1, _ := sa24Times()

	t.Run("writable", func(t *testing.T) {
		const where = "G5, a writable mount; ADR 0030 sections 3 and 11"
		o := gd30G5Setup(t, where)
		e, fs := o.e, o.fs
		maxSize := gd30MaxSize(e, fs, where)
		objs := []gd30Named{{"f", o.f}, {"d", o.d}, {"ln", o.ln}}
		const other = "vfs.Caller{UID: 502, GID: 30}"
		tc := testCaller

		gd30Run(e, fs, []gd30Call{
			{"testCaller", tc, "f", o.f, vfs.SetAttr{Size: sa24U64(maxSize + 1)}, vfs.ErrFBig, "vfs.ErrFBig",
				"a size above MaxFileSize is refused at stage B, whatever the guard holds"},
			{"testCaller", tc, "g's stale handle", o.gone, vfs.SetAttr{Mode: sa24U32(0o600)}, vfs.ErrStale,
				"vfs.ErrStale", "the handle is resolved at stage C, before the guard"},
			{"testCaller", tc, "vfs.Handle{1, 2, 3}", vfs.Handle{1, 2, 3}, vfs.SetAttr{Mode: sa24U32(0o600)},
				vfs.ErrBadHandle, "vfs.ErrBadHandle", "the handle is resolved at stage C, before the guard"},
			{other, sa24Other, "f", o.f, vfs.SetAttr{Size: sa24U64(0)}, vfs.ErrAcces, "vfs.ErrAcces",
				"a caller without write permission may not set the size, and the policy is asked at stage D"},
			{other, sa24Other, "f", o.f, vfs.SetAttr{Mode: sa24U32(0o600)}, vfs.ErrPerm, "vfs.ErrPerm",
				"only root or the owner may set the mode, and the policy is asked at stage D"},
			{"testCaller", tc, "f", o.f, vfs.SetAttr{UID: sa24U32(0)}, vfs.ErrPerm, "vfs.ErrPerm",
				"only root may give a file away, and the policy is asked at stage D"},
			{"testCaller", tc, "d", o.d, vfs.SetAttr{Size: sa24U64(0)}, vfs.ErrIsDir, "vfs.ErrIsDir",
				"a directory takes no size, which is refused at stage D"},
			{"testCaller", tc, "ln", o.ln, vfs.SetAttr{Size: sa24U64(0)}, vfs.ErrInval, "vfs.ErrInval",
				"a symbolic link takes no size, which is refused at stage D"},
			{other, sa24Other, "f", o.f, vfs.SetAttr{ATime: sa24At(t1)}, vfs.ErrPerm, "vfs.ErrPerm",
				"only root or the owner may set a time the client chooses, refused at stage D (ADR 0031 section 2)"},
			{other, sa24Other, "f", o.f, vfs.SetAttr{ATime: sa24Now(), MTime: sa24Now()}, vfs.ErrAcces,
				"vfs.ErrAcces", "a caller who is neither root nor the owner may set both times to the server's only " +
					"with write permission, which f's mode 0o644 does not give it, refused at stage D (ADR 0031 " +
					"section 2)"},
		}, objs, stale, where)

		const notSync = "every other check passes, so the guard that does not match is the refusal (ADR 0030 " +
			"section 2)"
		gd30Run(e, fs, []gd30Call{
			{"testCaller", tc, "f", o.f, vfs.SetAttr{Size: sa24U64(0)}, vfs.ErrNotSync, "vfs.ErrNotSync", notSync},
			{"testCaller", tc, "f", o.f, vfs.SetAttr{Mode: sa24U32(0o600)}, vfs.ErrNotSync, "vfs.ErrNotSync",
				notSync},
		}, objs, stale, where)
	})

	t.Run("read-only", func(t *testing.T) {
		const where = "G5, a read-only mount as A9 makes it; ADR 0030 sections 3 and 11; ADR 0025 section 6"
		o := gd30G5Setup(t, where)
		e := o.e
		cfg := uc43Config(e.h)
		cfg.ReadOnly = true
		rofs := e.newFSWith(cfg, where)
		lf := e.lookup(rofs, e.root(rofs, where), "f", where)
		if lf.err != nil {
			t.Fatalf("on the read-only mount, Lookup of \"f\" = %v, want nil: the setup's Sync committed it (%s)",
				lf.err, where)
		}
		const why = "a read-only mount takes no change, refused at stage A whatever the guard holds"
		gd30Run(e, rofs, []gd30Call{
			{"testCaller", testCaller, "f", lf.h, vfs.SetAttr{Mode: sa24U32(0o600)}, vfs.ErrROFS, "vfs.ErrROFS", why},
			{"testCaller", testCaller, "f", lf.h, vfs.SetAttr{Size: sa24U64(0)}, vfs.ErrROFS, "vfs.ErrROFS", why},
		}, []gd30Named{{"f", lf.h}}, stale, where)
	})

	t.Run("diverged", func(t *testing.T) {
		const where = "G5, a diverged mount as A9 makes it; ADR 0030 sections 3 and 11; ADR 0025 section 6"
		o := gd30G5Setup(t, where)
		e, fs := o.e, o.fs
		epoch := e.read(fs, "reading FS.epoch after the setup's Sync", where).epoch
		if _, err := uc43WriteForeignRoot(e.ctx, e.h.inner, epoch+1, uc43Writer); err != nil {
			t.Fatalf("setup: writing a foreign root pointer on the inner store: %v (%s)", err, where)
		}
		if err := e.commit(fs, "c2", where); err == nil || !strings.Contains(err.Error(), "commit conflict") {
			t.Fatalf("setup: the Sync of the commit of c2, after another writer moved the root pointer, = %v, want "+
				"an error whose text contains %q (ADR 0022 section 4; %s)", err, "commit conflict", where)
		}
		if got := e.mode(fs, where); got != mountDiverged {
			t.Fatalf("setup: after the commit of c2, f.mode.State() = %v, want %v (ADR 0022 section 3; %s)", got,
				mountDiverged, where)
		}
		const why = "a diverged mount takes no change, refused at stage A whatever the guard holds"
		gd30Run(e, fs, []gd30Call{
			{"testCaller", testCaller, "f", o.f, vfs.SetAttr{Mode: sa24U32(0o600)}, vfs.ErrStale, "vfs.ErrStale",
				why},
			{"testCaller", testCaller, "f", o.f, vfs.SetAttr{Size: sa24U64(0)}, vfs.ErrStale, "vfs.ErrStale", why},
		}, []gd30Named{{"f", o.f}}, stale, where)
	})
}

// TestACreationRefusesAGuard is G6 of ADR 0030 section 11 (section 7).
//
// On a writable mount, with sa {Guard: &t} and t the root directory's ctime,
// testCaller's calls in the root: Create(root, "c", sa, false), Create(root,
// "x", sa, true), Mkdir(root, "m", sa) and Symlink(root, "s", "target", sa)
// each return vfs.ErrInval, a nil handle and the zero vfs.Attr, and a Lookup
// of each name then returns vfs.ErrNoEnt; Create(root, "f", sa, false), where
// f exists, returns vfs.ErrInval and not f's handle; Create(root, "big",
// {Size MaxFileSize()+1, Guard &t}, false) returns vfs.ErrFBig; a Create of a
// 256-byte name with the guard returns vfs.ErrNameTooLong; and a Create with
// the guard whose dir is vfs.Handle{1, 2, 3} returns vfs.ErrInval, not
// vfs.ErrBadHandle, since the guard is checked before the directory is
// resolved. After all of them FS.dirty and FS.changes are what they were before
// the first. On a read-only mount, Create(root, "c", sa, false) returns
// vfs.ErrROFS.
//
// t is the root's own ctime so that a creation which compared the guard with
// its directory, rather than refusing it, would find it matching.
func TestACreationRefusesAGuard(t *testing.T) {
	const where = "G6, ADR 0030 sections 7 and 11"
	e := uc43Setup(t)
	fs := e.newFS(where)
	root := e.root(fs, where)
	e.create(fs, root, "f", where)
	if err := e.sync(fs, "setup: testCaller's Sync", where); err != nil {
		t.Fatalf("setup: Sync = %v, want nil against a healthy store (%s)", err, where)
	}
	guardT := sa24GetAttr(e, fs, root, "GetAttr of the root", where).CTime
	sa := vfs.SetAttr{Guard: sa24Time(guardT)}
	maxSize := gd30MaxSize(e, fs, where)
	f0 := sa24Read(e, fs, "reading FS.dirty and FS.changes before the creations", where)

	tc := testCaller
	const inval = "a creation takes no guard, which only SetAttr takes (ADR 0030 section 7; vfs.FS.Create)"
	calls := []struct {
		what   string
		name   string
		run    func(what string) pwEntry
		want   error
		wname  string
		why    string
		absent bool
	}{
		{`Create(root, "c", {Guard}, unchecked)`, "c", func(what string) pwEntry {
			return pwCreate(e, fs, tc, root, "c", sa, false, what, where)
		}, vfs.ErrInval, "vfs.ErrInval", inval, true},
		{`Create(root, "x", {Guard}, exclusive)`, "x", func(what string) pwEntry {
			return pwCreate(e, fs, tc, root, "x", sa, true, what, where)
		}, vfs.ErrInval, "vfs.ErrInval", inval, true},
		{`Mkdir(root, "m", {Guard})`, "m", func(what string) pwEntry {
			return pwMkdir(e, fs, tc, root, "m", sa, what, where)
		}, vfs.ErrInval, "vfs.ErrInval", inval, true},
		{`Symlink(root, "s", "target", {Guard})`, "s", func(what string) pwEntry {
			return pwSymlink(e, fs, tc, root, "s", "target", sa, what, where)
		}, vfs.ErrInval, "vfs.ErrInval", inval, true},
		{`Create(root, "f", {Guard}, unchecked), f existing`, "f", func(what string) pwEntry {
			return pwCreate(e, fs, tc, root, "f", sa, false, what, where)
		}, vfs.ErrInval, "vfs.ErrInval, not f's handle", inval + ", whether or not name exists", false},
		{`Create(root, "big", {Size MaxFileSize()+1, Guard}, unchecked)`, "big", func(what string) pwEntry {
			return pwCreate(e, fs, tc, root, "big", vfs.SetAttr{Size: sa24U64(maxSize + 1), Guard: sa.Guard}, false,
				what, where)
		}, vfs.ErrFBig, "vfs.ErrFBig", "Create's size above MaxFileSize comes before the guard's refusal (ADR " +
			"0030 section 7)", false},
		{`Create(root, a 256-byte name, {Guard}, unchecked)`, "", func(what string) pwEntry {
			return pwCreate(e, fs, tc, root, strings.Repeat("n", 256), sa, false, what, where)
		}, vfs.ErrNameTooLong, "vfs.ErrNameTooLong", "a name that is not valid comes before the guard's refusal " +
			"(ADR 0030 section 7)", false},
		{`Create(vfs.Handle{1, 2, 3}, "c", {Guard}, unchecked)`, "", func(what string) pwEntry {
			return pwCreate(e, fs, tc, vfs.Handle{1, 2, 3}, "c", sa, false, what, where)
		}, vfs.ErrInval, "vfs.ErrInval, not vfs.ErrBadHandle", "the guard is refused before the directory is " +
			"resolved (ADR 0030 section 7)", false},
	}
	for _, c := range calls {
		what := "testCaller's " + c.what
		r := c.run(what)
		if !errors.Is(r.err, c.want) {
			t.Errorf("%s = %v, want %s: %s (%s)", what, r.err, c.wname, c.why, where)
		}
		if r.h != nil {
			t.Errorf("%s returned the handle %x, want nil: a refused creation returns no handle (ADR 0030 section "+
				"11; %s)", what, []byte(r.h), where)
		}
		if r.a != (vfs.Attr{}) {
			t.Errorf("%s returned attributes %+v, want the zero vfs.Attr (ADR 0030 section 11; %s)", what, r.a, where)
		}
		if c.absent {
			l := pwLookup(e, fs, tc, root, c.name, fmt.Sprintf("Lookup(root, %q) after %s", c.name, what), where)
			if !errors.Is(l.err, vfs.ErrNoEnt) {
				t.Errorf("after %s, Lookup(root, %q) = %v, want vfs.ErrNoEnt: a creation refused for its guard "+
					"creates nothing (ADR 0030 section 7; %s)", what, c.name, l.err, where)
			}
		}
	}
	f1 := sa24Read(e, fs, "reading FS.dirty and FS.changes after the creations", where)
	if f1.dirty != f0.dirty || f1.changes != f0.changes {
		t.Errorf("after the refused creations, FS.dirty is %v and FS.changes %d; want %v and %d, what they were "+
			"before the first: a creation refused for its guard changes nothing (ADR 0030 section 7; %s)", f1.dirty,
			f1.changes, f0.dirty, f0.changes, where)
	}

	cfg := uc43Config(e.h)
	cfg.ReadOnly = true
	rofs := e.newFSWith(cfg, where)
	rroot := e.root(rofs, where)
	what := `testCaller's Create(root, "c", {Guard}, unchecked) on a read-only mount`
	if r := pwCreate(e, rofs, tc, rroot, "c", sa, false, what, where); !errors.Is(r.err, vfs.ErrROFS) {
		t.Errorf("%s = %v, want vfs.ErrROFS: a mount that takes no changes comes before the guard's refusal (ADR "+
			"0030 section 7; %s)", what, r.err, where)
	}
}

// TestAGuardThatAlreadyFailsDoesNotWaitForTheCommitGate is G7 of ADR 0030
// section 11 (section 2, step 2; Assumption 6; ADR 0024 section 2, step 2; ADR
// 0012 section 2).
//
// Built as G4 is, up to and including the Sync entering hold 2, where it holds
// the commit gate for writing. Then, with stale time.Unix(1, 0):
//
//  1. before is bpGetAttr of B, and ct0 its ctime; the setup fails unless
//     before.Size is 100 and stale is not Equal to ct0;
//  2. testCaller's SetAttr of B with {Size 10, Guard &stale} is started with
//     bpGo, and waited for until it returns or btHangBound passes. If it has
//     not returned, the test fails and goes on: its guard already fails at the
//     pre-check, which refuses it holding nothing, so it must not wait for the
//     gate;
//  3. if it returned: the Sync has not returned, since otherwise the call did
//     not run while the gate was held; and sa24Diff(before, bpGetAttr of B) is
//     empty;
//  4. hold 2 is opened; the Sync returns nil; the guarded call returned an
//     error for which errors.Is(err, vfs.ErrNotSync); and sa24Diff(before,
//     bpGetAttr of B) is empty, so B is 100 bytes and its ctime Equal to ct0;
//  5. a further Sync returns nil, and a fresh mount finds B at 100 bytes, its
//     seeded bytes.
//
// Nothing in the test changes B, and stale matches no ctime, so a correct
// implementation passes whatever the scheduling. Step 2's failure stands apart
// from what the call returns: a backend that compared the guard only in the
// exclusive hold would wait for the gate and then return vfs.ErrNotSync having
// applied nothing, and must fail step 2 alone.
func TestAGuardThatAlreadyFailsDoesNotWaitForTheCommitGate(t *testing.T) {
	st := bpLocal(t)
	aData := bpSeedFile(t, st, cwA, 2*bpCS)
	bData := bpSeedFile(t, st, sa24B, 100)
	bps := &bpStore{Store: st}
	fs := bpNew(t, bps, -1, quietLog())
	a, aAttr := bpLookup(t, fs, cwA)
	b, bAttr := bpLookup(t, fs, sa24B)
	if bAttr.Size != uint64(len(bData)) || bAttr.UID != testCaller.UID {
		t.Fatalf("setup: %s has size %d and uid %d, want %d and %d", sa24B, bAttr.Size, bAttr.UID, len(bData),
			testCaller.UID)
	}
	m := &cwMount{st: st, bps: bps, fs: fs, a: a, aID: aAttr.FileID, aData: aData}
	m.createHeld(t)

	sc := m.holdSync(t)
	m.truncateA(t, cwCut, "while a Sync is held in its first pass")

	gate2 := newBTGate(t)
	put2 := &bpHook{key: cwKey(aData[bpCS:cwCut]), entered: make(chan struct{}), gate: gate2.ch}
	bps.setPut(put2)

	m.gate.open()
	select {
	case <-put2.entered:
	case <-sc.done:
		t.Fatalf("setup: the Sync ended, returning %v (panic: %v), without uploading a.bin's shortened chunk 1, so "+
			"the test cannot hold it in its settle pass (ADR 0012 §9 item 5)", sc.val, sc.pval)
	case <-time.After(btHangBound):
		t.Fatalf("setup: the Sync neither entered the Put of a.bin's shortened chunk 1 nor returned within %v "+
			"after hold 1 was opened (ADR 0012 §9 item 5)", btHangBound)
	}

	stale := time.Unix(1, 0)

	// Step 1.
	before := bpGetAttr(t, fs, b, "GetAttr of "+sa24B+" before the guarded call")
	ct0 := before.CTime
	if before.Size != uint64(len(bData)) || stale.Equal(ct0) {
		t.Fatalf("setup: %s has size %d and ctime %s, want size %d and a ctime not Equal to the stale guard %s",
			sa24B, before.Size, ct0.Format(time.RFC3339Nano), len(bData), stale.Format(time.RFC3339Nano))
	}

	// Step 2.
	sa := vfs.SetAttr{Size: sa24U64(10), Guard: sa24Time(stale)}
	what := fmt.Sprintf("testCaller's SetAttr %s of %s", gd30Describe(sa), sa24B)
	call := bpGo(func() error {
		_, err := fs.SetAttr(context.Background(), testCaller, b, sa)
		return err
	})
	returned := true
	select {
	case <-call.done:
	case <-time.After(btHangBound):
		returned = false
		t.Errorf("%s has not returned after %v while a Sync holds the commit gate for writing in its settle pass's "+
			"upload: its guard already fails at the pre-check, which refuses it holding nothing, so it must not wait "+
			"for the gate (ADR 0030 section 2, step 2, and Assumption 6; ADR 0024 section 2, step 2; ADR 0012 "+
			"section 2)", what, btHangBound)
	}

	// Step 3.
	if returned {
		if sc.finished() {
			t.Errorf("the Sync had returned (%v) before hold 2 was opened, so %s did not run while the gate was held",
				sc.val, what)
		}
		mid := bpGetAttr(t, fs, b, "GetAttr of "+sa24B+" while the Sync is held, after "+what)
		if d := sa24Diff(before, mid); d != "" {
			t.Errorf("after %s, while the Sync is held, GetAttr of %s reports %s; want every attribute as it was, "+
				"the ctime included: a refused SetAttr changes nothing (ADR 0030 section 5)", what, sa24B, d)
		}
	}

	// Step 4.
	gate2.open()
	if err := sc.wait(t, "the Sync, after hold 2 was opened"); err != nil {
		t.Errorf("the Sync, after hold 2 was opened, = %v, want nil against a healthy writable store", err)
	}
	if err := call.wait(t, what+", once hold 2 was opened"); !errors.Is(err, vfs.ErrNotSync) {
		t.Errorf("%s = %v, want an error for which errors.Is(err, vfs.ErrNotSync): the guard is not %s's ctime %s, "+
			"and the policy allows the size, since testCaller owns it (ADR 0030 section 2)", what, err, sa24B,
			ct0.Format(time.RFC3339Nano))
	}
	got := bpGetAttr(t, fs, b, "GetAttr of "+sa24B+" after the guarded call returned")
	if d := sa24Diff(before, got); d != "" {
		t.Errorf("after %s and the Sync, GetAttr of %s reports %s; want every attribute as it was, size %d and "+
			"ctime %s: a SetAttr refused for its guard changes nothing (ADR 0030 section 5)", what, sa24B, d,
			len(bData), ct0.Format(time.RFC3339Nano))
	}

	// Step 5.
	if err := bpSync(t, fs, "a further Sync"); err != nil {
		t.Fatalf("a further Sync = %v, want nil against a healthy writable store", err)
	}
	fs2, h2, attr := wsRemountLookup(t, st, sa24B)
	if attr.Size != uint64(len(bData)) {
		t.Errorf("a fresh mount finds %s with size %d, want %d: a SetAttr refused for its guard changes nothing "+
			"(ADR 0030 section 5)", sa24B, attr.Size, len(bData))
	}
	bpWantFile(t, fs2, h2, bData, sa24B+" on a fresh mount, after the guarded call was refused")
}
