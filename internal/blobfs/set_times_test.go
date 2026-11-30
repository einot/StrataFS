package blobfs

// Clean-room tests for #100, "Any caller with write permission can set a
// file's times to any value", written without reading the implementation, from
// ADR 0031 (docs/adr/0031-only-the-owner-or-root-sets-a-time-the-client-chooses.md)
// section 11, its test surface, and the sections each test names; from
// internal/vfs/vfs.go (vfs.TimeHow, vfs.SetTime, vfs.SetAttr, and the doc
// comments of FS.SetAttr and FS.Create); and from the harnesses of ADR 0023
// section 11 as ADR 0024 section 7 and ADR 0030 section 11 use them.
//
// The contract: a SetAttr sets a time whose How is vfs.SetToClientTime to its
// Time, and one whose How is vfs.SetToServerTime to the ctime the same call
// gives the object. An out-of-range How fails with vfs.ErrInval and applies
// nothing, refused only after a mount that takes no changes. The owner and
// root may set any time; anyone else may set the times only by setting both to
// the server's, and only with write permission by the mode on a regular file or
// a directory: otherwise vfs.ErrPerm if any time is a client time or only one
// time is set, and vfs.ErrAcces for a call that sets both to the server's. A
// SetAttr asks one OpSetTimes, marked Request.Touch exactly when both times
// are the server's. Create, Mkdir and Symlink apply no time.
//
// Covered, with the names ADR 0031 section 11 pins:
//   - B1, TestAServerTimeIsTheChangesOwnCtime (sections 1 and 3);
//   - B2, TestOnlyTheOwnerOrRootSetsATimeTheClientChooses (sections 2 and 5;
//     the issue's done-when);
//   - B3, TestATimeOutOfRangeIsRefusedBeforeAnythingButTheMount (sections 1
//     and 4);
//   - B4, TestSetAttrAsksOneOpSetTimes (section 4);
//   - B5, TestACreationAppliesNoTime (section 6).
//
// The safety rules are ADR 0023 section 11's, as ADR 0024 section 7 and ADR
// 0030 section 11 give them: every bucket is under the test's t.TempDir(); every
// New and every FS call runs in uc43Go and is waited for under uc43Bound;
// nothing sleeps or polls, and nothing is parallel. FS.dirty and FS.changes are
// read only through sa24Read. FS.perm is written only by B4, through sp24Mount,
// right after New returns.
//
// The facts ADR 0031 section 11 lets a test rely on: a Create with no mode
// makes a regular file 0o644, a Mkdir a directory 0o755 and a Symlink a link
// 0o777, each owned by its caller in its caller's group; GetAttr changes no
// time; and a time the server reads during a call is neither before a
// time.Now() taken before the call nor after one taken after it.

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"strata/internal/policy"
	"strata/internal/vfs"
)

// st31Srv is a time set to the server's clock (ADR 0031 section 1).
var st31Srv = vfs.SetTime{How: vfs.SetToServerTime}

// st31Cl is a time the client chooses, t (ADR 0031 section 1).
func st31Cl(t time.Time) vfs.SetTime {
	return vfs.SetTime{How: vfs.SetToClientTime, Time: t}
}

// st31Both is a call that sets both times to the server's: a touch.
func st31Both() vfs.SetAttr {
	return vfs.SetAttr{ATime: st31Srv, MTime: st31Srv}
}

// st31Chosen is a call that sets both times to values the client chooses.
func st31Chosen(t1, t2 time.Time) vfs.SetAttr {
	return vfs.SetAttr{ATime: st31Cl(t1), MTime: st31Cl(t2)}
}

// st31Payload is the 100 bytes B1, B2, B3 and B4 write to their file.
func st31Payload() []byte {
	p := make([]byte, 100)
	for i := range p {
		p[i] = byte(i*17 + 9)
	}
	return p
}

// st31Within reports whether x is neither before t0 nor after tEnd.
func st31Within(x, t0, tEnd time.Time) bool {
	return !x.Before(t0) && !x.After(tEnd)
}

// st31Fmt formats a time for failure messages.
func st31Fmt(x time.Time) string { return x.Format(time.RFC3339Nano) }

// st31Want is what B1 wants one of the times a call returns to be.
type st31Want int

const (
	// st31Kept is the time as it was before the call.
	st31Kept st31Want = iota
	// st31CTime is the ctime the call returns: the server's time.
	st31CTime
	// st31T1 is t1, a client time.
	st31T1
)

// st31CheckTime describes how got, a time named name, fails to be what w
// wants, or returns "". A time that must be the ctime must also be neither t1
// nor t2, which the call may carry as an ignored Time.
func st31CheckTime(name string, got, was, ctime, t1, t2 time.Time, w st31Want) string {
	switch w {
	case st31Kept:
		if !got.Equal(was) {
			return fmt.Sprintf("%s %s, want %s, as it was", name, st31Fmt(got), st31Fmt(was))
		}
	case st31CTime:
		if !got.Equal(ctime) {
			return fmt.Sprintf("%s %s, want the server's time, Equal to the CTime %s", name, st31Fmt(got),
				st31Fmt(ctime))
		}
		if got.Equal(t1) || got.Equal(t2) {
			return fmt.Sprintf("%s %s, which is a Time the call carried, want the server's time", name,
				st31Fmt(got))
		}
	case st31T1:
		if !got.Equal(t1) {
			return fmt.Sprintf("%s %s, want t1 %s", name, st31Fmt(got), st31Fmt(t1))
		}
	}
	return ""
}

// TestAServerTimeIsTheChangesOwnCtime is B1 of ADR 0031 section 11 (sections
// 1 and 3).
//
// Each case runs on a fresh sa24Setup of f.bin with 100 bytes; before is its
// GetAttr, t0 a time.Now() taken just before the call and tEnd one just after.
// testCaller's SetAttr returns nil, and the attributes it returns, a, which
// GetAttr then reports too:
//   - {ATime srv, MTime srv}: a.ATime and a.MTime are Equal to a.CTime, which is
//     neither before t0 nor after tEnd; FS.dirty is true;
//   - {Size 10, ATime srv, MTime srv}: the same, and size 10;
//   - {Mode 0o600, ATime srv, MTime srv}: the same, and mode 0o600;
//   - {ATime srv}: a.ATime Equal to a.CTime, a.MTime Equal to before.MTime;
//   - {ATime cl(t1), MTime srv}: a.ATime Equal to t1, a.MTime Equal to a.CTime;
//   - {ATime {SetToServerTime, t1}, MTime {SetToServerTime, t2}}: a.ATime and
//     a.MTime Equal to a.CTime, and neither Equal to t1 or t2;
//   - {ATime {DontChange, t1}}: sa24Diff(before, a) is empty and FS.dirty is
//     false, as for an empty call (ADR 0024 section 2).
//
// Every case that sets a time also requires a.CTime within [t0, tEnd] and
// FS.dirty true, since a time set to the server's is set to the ctime the
// call gives, read in the step that applies it (section 3), and every applied
// change marks the namespace dirty (ADR 0024 section 1).
func TestAServerTimeIsTheChangesOwnCtime(t *testing.T) {
	t1, t2 := sa24Times()
	cases := []struct {
		name         string
		sa           vfs.SetAttr
		atime, mtime st31Want
		noop         bool
	}{
		{"both to the server's", st31Both(), st31CTime, st31CTime, false},
		{"a size, and both to the server's",
			vfs.SetAttr{Size: sa24U64(10), ATime: st31Srv, MTime: st31Srv}, st31CTime, st31CTime, false},
		{"a mode, and both to the server's",
			vfs.SetAttr{Mode: sa24U32(0o600), ATime: st31Srv, MTime: st31Srv}, st31CTime, st31CTime, false},
		{"the atime alone to the server's", vfs.SetAttr{ATime: st31Srv}, st31CTime, st31Kept, false},
		{"the atime to a client time, the mtime to the server's",
			vfs.SetAttr{ATime: st31Cl(t1), MTime: st31Srv}, st31T1, st31CTime, false},
		{"both to the server's, each with a Time that is ignored",
			vfs.SetAttr{ATime: vfs.SetTime{How: vfs.SetToServerTime, Time: t1},
				MTime: vfs.SetTime{How: vfs.SetToServerTime, Time: t2}}, st31CTime, st31CTime, false},
		{"DontChange with a Time that is ignored",
			vfs.SetAttr{ATime: vfs.SetTime{How: vfs.DontChange, Time: t1}}, st31Kept, st31Kept, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			where := "B1, " + tc.name + "; ADR 0031 sections 1, 3 and 11"
			s := sa24Setup(t, "f.bin", st31Payload(), where)
			e := s.e
			before := s.before
			what := fmt.Sprintf(`testCaller's SetAttr %s of "f.bin"`, sa24Describe(tc.sa))
			t0 := time.Now()
			r := sa24SetAttr(e, s.fs, testCaller, s.h, tc.sa, what, where)
			tEnd := time.Now()
			if r.err != nil {
				t.Fatalf("%s = %v, want nil: the file's owner may set any time (ADR 0031 section 2; %s)", what, r.err,
					where)
			}
			a := r.v
			got := sa24GetAttr(e, s.fs, s.h, `GetAttr of "f.bin" after `+what, where)
			if d := sa24Diff(a, got); d != "" {
				t.Errorf("after %s, GetAttr of \"f.bin\" reports %s against what the call returned; want the same "+
					"attributes (ADR 0031 section 11; %s)", what, d, where)
			}
			f := sa24Read(e, s.fs, "reading FS.dirty after "+what, where)

			if tc.noop {
				if d := sa24Diff(before, a); d != "" {
					t.Errorf("%s returned attributes with %s; want the file's attributes as they were: a Time given "+
						"with DontChange is ignored, and the call sets nothing (ADR 0031 section 4; ADR 0024 section 2, "+
						"\"The empty call\"; %s)", what, d, where)
				}
				if f.dirty {
					t.Errorf("after %s, FS.dirty is true, want false: a call that sets nothing marks nothing (ADR 0024 "+
						"section 2, \"The empty call\"; ADR 0031 section 4; %s)", what, where)
				}
				return
			}

			if !st31Within(a.CTime, t0, tEnd) {
				t.Errorf("%s returned the CTime %s, want one neither before %s, taken before the call, nor after %s, "+
					"taken after it: the server's time is its clock as read in the step that applies the call (ADR "+
					"0031 sections 1 and 3; %s)", what, st31Fmt(a.CTime), st31Fmt(t0), st31Fmt(tEnd), where)
			}
			for _, x := range []struct {
				label string
				attr  vfs.Attr
			}{{"returned", a}, {"as GetAttr reports it", got}} {
				if d := st31CheckTime("ATime", x.attr.ATime, before.ATime, x.attr.CTime, t1, t2, tc.atime); d != "" {
					t.Errorf("%s: the attributes %s have %s (ADR 0031 sections 1 and 3; %s)", what, x.label, d, where)
				}
				if d := st31CheckTime("MTime", x.attr.MTime, before.MTime, x.attr.CTime, t1, t2, tc.mtime); d != "" {
					t.Errorf("%s: the attributes %s have %s (ADR 0031 sections 1 and 3; %s)", what, x.label, d, where)
				}
			}
			if tc.sa.Size != nil && a.Size != *tc.sa.Size {
				t.Errorf("%s returned size %d, want %d (ADR 0024 section 2; %s)", what, a.Size, *tc.sa.Size, where)
			}
			if tc.sa.Mode != nil && a.Mode != *tc.sa.Mode {
				t.Errorf("%s returned mode %#o, want %#o (ADR 0024 section 2; %s)", what, a.Mode, *tc.sa.Mode, where)
			}
			if !f.dirty {
				t.Errorf("after %s, FS.dirty is false, want true: an applied SetAttr marks the namespace dirty (ADR "+
					"0024 section 1; %s)", what, where)
			}
		})
	}
}

// st31Call is one of B2's calls: who makes it, of what, with what, and, for a
// refused call, the status it must fail with.
type st31Call struct {
	who    string
	c      vfs.Caller
	target string
	h      vfs.Handle
	sa     vfs.SetAttr
	want   vfs.Status
	wname  string
	why    string
}

// st31MustSet runs c's SetAttr of h with sa, which must return nil.
func st31MustSet(e *uc43Env, fs *FS, c vfs.Caller, h vfs.Handle, name string, sa vfs.SetAttr, where string) {
	e.t.Helper()
	what := fmt.Sprintf("setup: SetAttr %s of %q", sa24Describe(sa), name)
	if r := sa24SetAttr(e, fs, c, h, sa, what, where); r.err != nil {
		e.t.Fatalf("%s = %v, want nil: the owner may set its own file's mode (%s)", what, r.err, where)
	}
}

// TestOnlyTheOwnerOrRootSetsATimeTheClientChooses is B2 of ADR 0031 section 11
// (sections 2 and 5; the issue's done-when).
//
// On one mount, testCaller makes in the root: rw, a file with 100 bytes, then
// mode 0o666; ro, a file 0o644; zero, a file, then mode 0o000; d, a directory,
// then mode 0o777; and ln, a symlink to rw with no mode, which the setup
// requires to report mode 0o777 and owner 501. Then a Sync. group is
// vfs.Caller{UID: 503, GID: 20}. With both for {ATime srv, MTime srv} and
// chosen for {ATime cl(t1), MTime cl(t2)}, every refused call is made first,
// and each returns an error for which errors.Is holds of the status named, and
// the zero vfs.Attr; after each, sa24Diff of the object's attributes before
// and after is empty and FS.dirty is false:
//   - vfs.ErrPerm: sa24Other's chosen of rw (the issue's case), its {MTime
//     cl(t2)}, {ATime srv}, {MTime srv} and {ATime cl(t1), MTime srv} of rw,
//     its chosen of ro, d and ln, and its {Size 0} with chosen of rw, which
//     leaves rw at 100 bytes; group's chosen of rw; and sa24Other's {Mode
//     0o600} with both of rw;
//   - vfs.ErrAcces: sa24Other's both of ro, of zero and of ln; group's both of
//     ro.
//
// Then the allowed calls, each returning nil with every client time it sets
// Equal to its value and every server time Equal to the returned ctime, and
// GetAttr reporting what it returned: sa24Other's both of rw and of d; group's
// both of rw; testCaller's chosen of ro, of zero and of ln, and its both of
// ln; sp24Root's chosen of rw and of ln; and sa24Other's {Size 10} with both
// of rw, which leaves it at 10 bytes.
func TestOnlyTheOwnerOrRootSetsATimeTheClientChooses(t *testing.T) {
	const where = "B2, ADR 0031 sections 2, 5 and 11"
	e := uc43Setup(t)
	fs := e.newFS(where)
	root := e.root(fs, where)

	rw := e.create(fs, root, "rw", where)
	e.write(fs, rw, 0, st31Payload(), `setup: testCaller's Write of 100 bytes at 0 of "rw"`, where)
	st31MustSet(e, fs, testCaller, rw, "rw", vfs.SetAttr{Mode: sa24U32(0o666)}, where)
	ro := e.create(fs, root, "ro", where)
	zero := e.create(fs, root, "zero", where)
	st31MustSet(e, fs, testCaller, zero, "zero", vfs.SetAttr{Mode: sa24U32(0)}, where)
	d := e.mkdir(fs, root, "d", where)
	st31MustSet(e, fs, testCaller, d, "d", vfs.SetAttr{Mode: sa24U32(0o777)}, where)
	ln := e.symlink(fs, root, "ln", "rw", where)
	if a := sa24GetAttr(e, fs, ln, `setup: GetAttr of "ln"`, where); a.Type != vfs.TypeLnk || a.Mode != 0o777 ||
		a.UID != testCaller.UID {
		t.Fatalf("setup: \"ln\" is type %d, mode %#o, owned by uid %d; want a symbolic link of mode 0777 owned by %d: "+
			"a Symlink with no mode makes a link 0o777 owned by its caller (ADR 0031 section 11, the facts; %s)",
			a.Type, a.Mode, a.UID, testCaller.UID, where)
	}
	if a := sa24GetAttr(e, fs, ro, `setup: GetAttr of "ro"`, where); a.Mode != 0o644 || a.UID != testCaller.UID {
		t.Fatalf("setup: \"ro\" has mode %#o and uid %d, want 0644 and %d (ADR 0031 section 11, the facts; %s)",
			a.Mode, a.UID, testCaller.UID, where)
	}
	if err := e.sync(fs, "setup: testCaller's Sync", where); err != nil {
		t.Fatalf("setup: Sync = %v, want nil against a healthy store (%s)", err, where)
	}
	if f := sa24Read(e, fs, "reading FS.dirty after the setup's Sync", where); f.dirty {
		t.Fatalf("setup: FS.dirty is true after a Sync that returned nil with no other call running, want false "+
			"(ADR 0023 section 3; %s)", where)
	}

	t1, t2 := sa24Times()
	both, chosen := st31Both(), st31Chosen(t1, t2)
	group := vfs.Caller{UID: 503, GID: 20}
	const other, grp, owner, rootName = "sa24Other", "group {UID: 503, GID: 20}", "testCaller", "sp24Root"
	const notOwner = "only the owner or root may set a time the client chooses, whatever the mode (ADR 0031 " +
		"section 2, line 2)"
	const oneTime = "anyone but the owner or root may set the times only by setting both to the server's; " +
		"setting one is refused whatever the mode (ADR 0031 section 2, line 2)"
	const noWrite = "anyone but the owner or root may set both times to the server's only with write permission " +
		"by the mode (ADR 0031 section 2, line 5)"
	const notFile = "anyone but the owner or root may set both times to the server's only on a regular file or a " +
		"directory, whatever the mode (ADR 0031 sections 2 and 5, line 3)"

	refused := []st31Call{
		{other, sa24Other, "rw", rw, chosen, vfs.ErrPerm, "vfs.ErrPerm",
			"the issue's case: a caller with write permission sets a time the client chooses; " + notOwner},
		{other, sa24Other, "rw", rw, vfs.SetAttr{MTime: st31Cl(t2)}, vfs.ErrPerm, "vfs.ErrPerm", notOwner},
		{other, sa24Other, "rw", rw, vfs.SetAttr{ATime: st31Srv}, vfs.ErrPerm, "vfs.ErrPerm", oneTime},
		{other, sa24Other, "rw", rw, vfs.SetAttr{MTime: st31Srv}, vfs.ErrPerm, "vfs.ErrPerm", oneTime},
		{other, sa24Other, "rw", rw, vfs.SetAttr{ATime: st31Cl(t1), MTime: st31Srv}, vfs.ErrPerm, "vfs.ErrPerm",
			notOwner},
		{other, sa24Other, "ro", ro, chosen, vfs.ErrPerm, "vfs.ErrPerm", notOwner},
		{other, sa24Other, "d", d, chosen, vfs.ErrPerm, "vfs.ErrPerm", notOwner},
		{other, sa24Other, "ln", ln, chosen, vfs.ErrPerm, "vfs.ErrPerm", notOwner},
		{other, sa24Other, "rw", rw, vfs.SetAttr{Size: sa24U64(0), ATime: st31Cl(t1), MTime: st31Cl(t2)},
			vfs.ErrPerm, "vfs.ErrPerm", "the size is allowed, since the mode gives write permission, but " +
				notOwner + "; and a refused call leaves rw at 100 bytes (ADR 0024 section 2)"},
		{grp, group, "rw", rw, chosen, vfs.ErrPerm, "vfs.ErrPerm", notOwner},
		{other, sa24Other, "rw", rw, vfs.SetAttr{Mode: sa24U32(0o600), ATime: st31Srv, MTime: st31Srv},
			vfs.ErrPerm, "vfs.ErrPerm", "only root or the owner may set the mode, which is asked before the times " +
				"(ADR 0024 section 2; ADR 0031 section 4)"},
		{other, sa24Other, "ro", ro, both, vfs.ErrAcces, "vfs.ErrAcces", noWrite},
		{other, sa24Other, "zero", zero, both, vfs.ErrAcces, "vfs.ErrAcces", noWrite},
		{other, sa24Other, "ln", ln, both, vfs.ErrAcces, "vfs.ErrAcces", notFile},
		{grp, group, "ro", ro, both, vfs.ErrAcces, "vfs.ErrAcces", noWrite},
	}
	for _, c := range refused {
		what := fmt.Sprintf("%s's SetAttr %s of %q", c.who, sa24Describe(c.sa), c.target)
		before := sa24GetAttr(e, fs, c.h, fmt.Sprintf("GetAttr of %q before %s", c.target, what), where)
		r := sa24SetAttr(e, fs, c.c, c.h, c.sa, what, where)
		if !errors.Is(r.err, c.want) {
			t.Errorf("%s = %v, want %s: %s (%s)", what, r.err, c.wname, c.why, where)
		}
		if r.v != (vfs.Attr{}) {
			t.Errorf("%s returned attributes %+v, want the zero vfs.Attr: a refused SetAttr returns the zero "+
				"vfs.Attr with its error (ADR 0031 section 11; %s)", what, r.v, where)
		}
		after := sa24GetAttr(e, fs, c.h, fmt.Sprintf("GetAttr of %q after %s", c.target, what), where)
		if d := sa24Diff(before, after); d != "" {
			t.Errorf("after %s, GetAttr of %q reports %s; want every attribute as it was: a refused SetAttr "+
				"changes nothing (ADR 0024 section 2; %s)", what, c.target, d, where)
		}
		if f := sa24Read(e, fs, "reading FS.dirty after "+what, where); f.dirty {
			t.Errorf("after %s, FS.dirty is true, want false: a refused SetAttr leaves FS.dirty as it was (ADR 0024 "+
				"section 2; %s)", what, where)
		}
	}

	const touch = "a call that sets both times to the server's, with write permission by the mode on a regular " +
		"file or a directory (ADR 0031 section 2, line 4)"
	const anyTime = "the owner and root may set any time on any object, a symbolic link included (ADR 0031 " +
		"section 2, line 1; section 5)"
	allowed := []st31Call{
		{other, sa24Other, "rw", rw, both, 0, "", touch},
		{other, sa24Other, "d", d, both, 0, "", touch},
		{grp, group, "rw", rw, both, 0, "", touch},
		{owner, testCaller, "ro", ro, chosen, 0, "", anyTime},
		{owner, testCaller, "zero", zero, chosen, 0, "", anyTime},
		{owner, testCaller, "ln", ln, chosen, 0, "", anyTime},
		{owner, testCaller, "ln", ln, both, 0, "", anyTime},
		{rootName, sp24Root, "rw", rw, chosen, 0, "", anyTime},
		{rootName, sp24Root, "ln", ln, chosen, 0, "", anyTime},
		{other, sa24Other, "rw", rw, vfs.SetAttr{Size: sa24U64(10), ATime: st31Srv, MTime: st31Srv}, 0, "",
			"a caller with write permission by the mode may set the size and touch the file (ADR 0031 section 2, " +
				"line 4; ADR 0024 section 2)"},
	}
	for _, c := range allowed {
		what := fmt.Sprintf("%s's SetAttr %s of %q", c.who, sa24Describe(c.sa), c.target)
		r := sa24SetAttr(e, fs, c.c, c.h, c.sa, what, where)
		if r.err != nil {
			t.Errorf("%s = %v, want nil: %s (%s)", what, r.err, c.why, where)
			continue
		}
		if d := sa24Unapplied(r.v, c.sa); d != "" {
			t.Errorf("%s returned attributes with %s: a client time is set to its value and a server time to the "+
				"ctime the call returns (ADR 0031 sections 1 and 3; %s)", what, d, where)
		}
		got := sa24GetAttr(e, fs, c.h, fmt.Sprintf("GetAttr of %q after %s", c.target, what), where)
		if d := sa24Diff(r.v, got); d != "" {
			t.Errorf("after %s, GetAttr of %q reports %s against what the call returned; want the same attributes "+
				"(ADR 0031 section 11; %s)", what, c.target, d, where)
		}
	}
}

// TestATimeOutOfRangeIsRefusedBeforeAnythingButTheMount is B3 of ADR 0031
// section 11 (sections 1 and 4).
//
// On a sa24Setup of f.bin with 100 bytes, each call returns an error for which
// errors.Is(err, vfs.ErrInval) holds, and the zero vfs.Attr; after each
// sa24Diff(before, GetAttr) is empty, FS.dirty is false and FS.changes is the
// setup's; and after all of them a Sync returns nil having made no store call
// since the setup's Sync:
//   - testCaller's {ATime {How 3}}; {MTime {How 0xffffffff, Time t1}, Mode
//     0o600}; {ATime {How 3}, MTime srv}; {Size 0, MTime {How 3}}; {Size
//     MaxFileSize()+1, ATime {How 3}} (not vfs.ErrFBig); {ATime {How 3}, Guard
//     &stale} (not vfs.ErrNotSync); and {ATime {How 3}} of vfs.Handle{1, 2, 3}
//     (not vfs.ErrBadHandle);
//   - sa24Other's {Mode 0o600, ATime {How 3}} (not vfs.ErrPerm).
//
// Then, on a read-only mount of the same bucket, made as ADR 0030 section 11's
// G5 makes it, testCaller's {ATime {How 3}} of f.bin returns vfs.ErrROFS: a
// mount that takes no changes refuses first.
func TestATimeOutOfRangeIsRefusedBeforeAnythingButTheMount(t *testing.T) {
	const where = "B3, ADR 0031 sections 1, 4 and 11"
	s := sa24Setup(t, "f.bin", st31Payload(), where)
	e := s.e
	maxSize := gd30MaxSize(e, s.fs, where)
	t1, _ := sa24Times()
	stale := time.Unix(1, 0)
	bad := vfs.SetTime{How: 3}

	const first = "a time whose How is out of range is refused at stage B, after the mount and before anything else"
	calls := []st31Call{
		{"testCaller", testCaller, `"f.bin"`, s.h, vfs.SetAttr{ATime: bad}, vfs.ErrInval, "vfs.ErrInval", first},
		{"testCaller", testCaller, `"f.bin"`, s.h,
			vfs.SetAttr{MTime: vfs.SetTime{How: 0xffffffff, Time: t1}, Mode: sa24U32(0o600)}, vfs.ErrInval,
			"vfs.ErrInval", first + ", and applies none of sa, the mode included"},
		{"testCaller", testCaller, `"f.bin"`, s.h, vfs.SetAttr{ATime: bad, MTime: st31Srv}, vfs.ErrInval,
			"vfs.ErrInval", first},
		{"testCaller", testCaller, `"f.bin"`, s.h, vfs.SetAttr{Size: sa24U64(0), MTime: bad}, vfs.ErrInval,
			"vfs.ErrInval", first + ", and applies no size"},
		{"testCaller", testCaller, `"f.bin"`, s.h, vfs.SetAttr{Size: sa24U64(maxSize + 1), ATime: bad},
			vfs.ErrInval, "vfs.ErrInval, not vfs.ErrFBig", first + ", the size limit included"},
		{"testCaller", testCaller, `"f.bin"`, s.h, vfs.SetAttr{ATime: bad, Guard: &stale}, vfs.ErrInval,
			"vfs.ErrInval, not vfs.ErrNotSync", first + ", the guard included"},
		{"testCaller", testCaller, "vfs.Handle{1, 2, 3}", vfs.Handle{1, 2, 3}, vfs.SetAttr{ATime: bad},
			vfs.ErrInval, "vfs.ErrInval, not vfs.ErrBadHandle", first + ", the handle included"},
		{"sa24Other", sa24Other, `"f.bin"`, s.h, vfs.SetAttr{Mode: sa24U32(0o600), ATime: bad}, vfs.ErrInval,
			"vfs.ErrInval, not vfs.ErrPerm", first + ", every request of the policy included"},
	}
	for _, c := range calls {
		what := fmt.Sprintf("%s's SetAttr %s of %s", c.who, gd30Describe(c.sa), c.target)
		r := sa24SetAttr(e, s.fs, c.c, c.h, c.sa, what, where)
		if !errors.Is(r.err, c.want) {
			t.Errorf("%s = %v, want %s: %s (ADR 0031 sections 1 and 4; %s)", what, r.err, c.wname, c.why, where)
		}
		if r.v != (vfs.Attr{}) {
			t.Errorf("%s returned attributes %+v, want the zero vfs.Attr (ADR 0031 section 11; %s)", what, r.v, where)
		}
		after := sa24GetAttr(e, s.fs, s.h, `GetAttr of "f.bin" after `+what, where)
		if d := sa24Diff(s.before, after); d != "" {
			t.Errorf("after %s, GetAttr of \"f.bin\" reports %s; want every attribute as it was: a call with a time "+
				"out of range applies none of sa (ADR 0031 section 1; %s)", what, d, where)
		}
		f := sa24Read(e, s.fs, "reading FS.dirty and FS.changes after "+what, where)
		if f.dirty {
			t.Errorf("after %s, FS.dirty is true, want false (ADR 0031 section 1; ADR 0024 section 2; %s)", what,
				where)
		}
		if f.changes != s.c0 {
			t.Errorf("after %s, FS.changes is %d, want %d, its value after the setup's Sync (ADR 0031 section 1; ADR "+
				"0024 section 2; %s)", what, f.changes, s.c0, where)
		}
	}

	if err := e.sync(s.fs, "the Sync after every call with a time out of range", where); err != nil {
		t.Errorf("the Sync after every call with a time out of range = %v, want nil: with nothing changed since the "+
			"last seal a Sync returns nil (ADR 0023 section 3; %s)", err, where)
	}
	if calls := e.h.records()[s.mark:]; len(calls) != 0 {
		t.Errorf("the harness recorded %v between the setup's Sync and the return of the Sync after every call with "+
			"a time out of range, want no call: such a call changes nothing (ADR 0031 section 1; %s)", calls, where)
	}

	cfg := uc43Config(e.h)
	cfg.ReadOnly = true
	rofs := e.newFSWith(cfg, where)
	lf := e.lookup(rofs, e.root(rofs, where), "f.bin", where)
	if lf.err != nil {
		t.Fatalf("on the read-only mount, Lookup of \"f.bin\" = %v, want nil: the setup's Sync committed it (%s)",
			lf.err, where)
	}
	sa := vfs.SetAttr{ATime: bad}
	what := fmt.Sprintf(`testCaller's SetAttr %s of "f.bin" on a read-only mount`, sa24Describe(sa))
	if r := sa24SetAttr(e, rofs, testCaller, lf.h, sa, what, where); !errors.Is(r.err, vfs.ErrROFS) {
		t.Errorf("%s = %v, want vfs.ErrROFS: only a mount that takes no changes refuses the call before a time out "+
			"of range (ADR 0031 sections 1 and 4; %s)", what, r.err, where)
	}
}

// TestSetAttrAsksOneOpSetTimes is B4 of ADR 0031 section 11 (section 4).
//
// On sp24Mount with an sp24Recorder refusing nothing, sp24File makes f.txt,
// empty, and f.bin, 100 bytes. Each call is sp24Root's, returns nil, and asks
// exactly the requests listed, in order, each with Caller root and Object the
// file's {Type, Mode, UID, GID} as GetAttr reported it just before the call,
// and each with Request.Touch false unless marked:
//   - of f.txt: {ATime srv, MTime srv}: OpSetTimes marked; {ATime srv}, {MTime
//     srv}, {ATime cl(t1), MTime srv} and chosen: one OpSetTimes each; {ATime
//     {DontChange, t1}}: none; {ATime {SetToServerTime, t1}, MTime
//     {SetToServerTime, t2}}: OpSetTimes marked; {Mode 0o600, ATime srv, MTime
//     srv}: OpChmod, then OpSetTimes marked;
//   - of f.bin: {Size 10, ATime srv, MTime srv}: OpTruncate, OpSetTimes
//     marked, OpTruncate, OpSetTimes marked.
//
// And {ATime {How 3}} of f.txt returns vfs.ErrInval having asked nothing. The
// SetAttr calls are on regular files (ADR 0014 section 11's safety rule).
func TestSetAttrAsksOneOpSetTimes(t *testing.T) {
	const where = "B4, ADR 0031 sections 4 and 11"
	e := uc43Setup(t)
	rec := &sp24Recorder{refuseAt: -1}
	fs, root := sp24Mount(e, policy.Func(rec.check), where)
	txt, _ := sp24File(e, fs, root, "f.txt", nil, where)
	bin, _ := sp24File(e, fs, root, "f.bin", st31Payload(), where)

	t1, t2 := sa24Times()
	st := policy.OpSetTimes
	marked := sp24Want{op: st, touch: true}
	unmarked := sp24Want{op: st}
	cases := []struct {
		target string
		h      vfs.Handle
		sa     vfs.SetAttr
		want   []sp24Want
	}{
		{"f.txt", txt, st31Both(), []sp24Want{marked}},
		{"f.txt", txt, vfs.SetAttr{ATime: st31Srv}, []sp24Want{unmarked}},
		{"f.txt", txt, vfs.SetAttr{MTime: st31Srv}, []sp24Want{unmarked}},
		{"f.txt", txt, vfs.SetAttr{ATime: st31Cl(t1), MTime: st31Srv}, []sp24Want{unmarked}},
		{"f.txt", txt, st31Chosen(t1, t2), []sp24Want{unmarked}},
		{"f.txt", txt, vfs.SetAttr{ATime: vfs.SetTime{How: vfs.DontChange, Time: t1}}, nil},
		{"f.txt", txt, vfs.SetAttr{ATime: vfs.SetTime{How: vfs.SetToServerTime, Time: t1},
			MTime: vfs.SetTime{How: vfs.SetToServerTime, Time: t2}}, []sp24Want{marked}},
		{"f.txt", txt, vfs.SetAttr{Mode: sa24U32(0o600), ATime: st31Srv, MTime: st31Srv},
			[]sp24Want{{op: policy.OpChmod}, marked}},
		{"f.bin", bin, vfs.SetAttr{Size: sa24U64(10), ATime: st31Srv, MTime: st31Srv},
			[]sp24Want{{op: policy.OpTruncate}, marked, {op: policy.OpTruncate}, marked}},
	}
	for _, tc := range cases {
		a := sa24GetAttr(e, fs, tc.h, fmt.Sprintf("GetAttr of %q before the call", tc.target), where)
		obj := policy.Object{Type: a.Type, Mode: a.Mode, UID: a.UID, GID: a.GID}
		what := fmt.Sprintf("root's SetAttr %s of %q, the policy refusing nothing", sa24Describe(tc.sa), tc.target)
		rec.reset(-1)
		r := sa24SetAttr(e, fs, sp24Root, tc.h, tc.sa, what, where)
		if r.err != nil {
			t.Errorf("%s = %v, want nil (ADR 0031 section 4; %s)", what, r.err, where)
		}
		sp24WantRequests(t, what, rec.taken(), tc.want, sp24Root, obj, "a SetAttr asks one OpSetTimes if either "+
			"time's How is not DontChange, after the mode, the owner and the group, marked Touch exactly when both "+
			"are SetToServerTime; and a call with a size asks its list twice (ADR 0031 section 4; ADR 0024 section 2)",
			where)
	}

	sa := vfs.SetAttr{ATime: vfs.SetTime{How: 3}}
	what := fmt.Sprintf(`root's SetAttr %s of "f.txt", the policy refusing nothing`, sa24Describe(sa))
	rec.reset(-1)
	r := sa24SetAttr(e, fs, sp24Root, txt, sa, what, where)
	if !errors.Is(r.err, vfs.ErrInval) {
		t.Errorf("%s = %v, want vfs.ErrInval: a time whose How is out of range is refused (ADR 0031 section 4; %s)",
			what, r.err, where)
	}
	if got := rec.taken(); len(got) != 0 {
		t.Errorf("%s asked the policy %s, want nothing: a time out of range is refused at stage B, before every "+
			"request (ADR 0031 section 4; %s)", what, sp24Describe(got), where)
	}
}

// st31CheckCreated requires a's ATime, MTime and CTime to be pairwise Equal,
// neither before t0 nor after tEnd, and none Equal to t1 or t2.
func st31CheckCreated(t *testing.T, what, label string, a vfs.Attr, t0, tEnd, t1, t2 time.Time, where string) {
	t.Helper()
	if !a.ATime.Equal(a.MTime) || !a.MTime.Equal(a.CTime) {
		t.Errorf("%s: the attributes %s have ATime %s, MTime %s and CTime %s; want all three Equal: a creation "+
			"applies no time sa sets (ADR 0031 section 6; %s)", what, label, st31Fmt(a.ATime), st31Fmt(a.MTime),
			st31Fmt(a.CTime), where)
	}
	for _, x := range []struct {
		name string
		v    time.Time
	}{{"ATime", a.ATime}, {"MTime", a.MTime}, {"CTime", a.CTime}} {
		if !st31Within(x.v, t0, tEnd) {
			t.Errorf("%s: the attributes %s have %s %s, want one neither before %s nor after %s: the object a "+
				"creation makes has the server's clock at its making (ADR 0031 section 6; %s)", what, label, x.name,
				st31Fmt(x.v), st31Fmt(t0), st31Fmt(tEnd), where)
		}
		if x.v.Equal(t1) || x.v.Equal(t2) {
			t.Errorf("%s: the attributes %s have %s %s, a time sa carried: a creation applies no time (ADR 0031 "+
				"section 6; %s)", what, label, x.name, st31Fmt(x.v), where)
		}
	}
}

// TestACreationAppliesNoTime is B5 of ADR 0031 section 11 (section 6).
//
// On a writable mount, testCaller's calls in the root each return nil, and
// each object's attributes, as returned and as GetAttr reports them, have
// ATime, MTime and CTime pairwise Equal, neither before a t0 taken before the
// call nor after a tEnd taken after it, and none Equal to t1 or t2:
// Create(root, "c", chosen, false), Create(root, "x", chosen, true),
// Mkdir(root, "m", chosen) and Symlink(root, "s", "c", chosen); Create(root,
// "c2", both, false); and Create(root, "c3", {ATime {How 3}, MTime {How 7}},
// false), Mkdir(root, "m3", the same) and Symlink(root, "s3", "c", the same),
// which a creation does not read.
func TestACreationAppliesNoTime(t *testing.T) {
	const where = "B5, ADR 0031 sections 6 and 11"
	e := uc43Setup(t)
	fs := e.newFS(where)
	root := e.root(fs, where)
	t1, t2 := sa24Times()
	chosen, both := st31Chosen(t1, t2), st31Both()
	bad := vfs.SetAttr{ATime: vfs.SetTime{How: 3}, MTime: vfs.SetTime{How: 7}}
	tc := testCaller

	calls := []struct {
		what string
		run  func(what string) pwEntry
	}{
		{`Create(root, "c", chosen, unchecked)`, func(what string) pwEntry {
			return pwCreate(e, fs, tc, root, "c", chosen, false, what, where)
		}},
		{`Create(root, "x", chosen, exclusive)`, func(what string) pwEntry {
			return pwCreate(e, fs, tc, root, "x", chosen, true, what, where)
		}},
		{`Mkdir(root, "m", chosen)`, func(what string) pwEntry {
			return pwMkdir(e, fs, tc, root, "m", chosen, what, where)
		}},
		{`Symlink(root, "s", "c", chosen)`, func(what string) pwEntry {
			return pwSymlink(e, fs, tc, root, "s", "c", chosen, what, where)
		}},
		{`Create(root, "c2", both to the server's, unchecked)`, func(what string) pwEntry {
			return pwCreate(e, fs, tc, root, "c2", both, false, what, where)
		}},
		{`Create(root, "c3", {ATime {How 3}, MTime {How 7}}, unchecked)`, func(what string) pwEntry {
			return pwCreate(e, fs, tc, root, "c3", bad, false, what, where)
		}},
		{`Mkdir(root, "m3", {ATime {How 3}, MTime {How 7}})`, func(what string) pwEntry {
			return pwMkdir(e, fs, tc, root, "m3", bad, what, where)
		}},
		{`Symlink(root, "s3", "c", {ATime {How 3}, MTime {How 7}})`, func(what string) pwEntry {
			return pwSymlink(e, fs, tc, root, "s3", "c", bad, what, where)
		}},
	}
	for _, c := range calls {
		what := "testCaller's " + c.what
		t0 := time.Now()
		r := c.run(what)
		tEnd := time.Now()
		if r.err != nil {
			t.Errorf("%s = %v, want nil: Create, Mkdir and Symlink do not fail for anything sa.ATime or sa.MTime "+
				"holds (ADR 0031 section 6; %s)", what, r.err, where)
			continue
		}
		st31CheckCreated(t, what, "returned", r.a, t0, tEnd, t1, t2, where)
		got := sa24GetAttr(e, fs, r.h, "GetAttr of what "+what+" made", where)
		st31CheckCreated(t, what, "as GetAttr reports them", got, t0, tEnd, t1, t2, where)
	}
}
