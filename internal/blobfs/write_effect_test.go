package blobfs

// Clean-room tests for ADR 0032
// (docs/adr/0032-a-write-is-judged-in-the-hold-that-applies-it.md), #101,
// "Write and truncate check permission before a wait, not where they apply the
// change", written without reading the implementation, from ADR 0032 sections
// 2, 3 and 11, the facts of ADR 0024 section 7, ADR 0003 section 4 and ADR 0006
// section 8 that section 11 lets a test rely on, and internal/vfs/vfs.go.
//
// ADR 0032 section 2: Write asks f.perm for policy.OpWrite twice. First at
// stage D, holding FS.mu for reading, before its wait for buffer space, where a
// refusal returns at once and never waits; and again in bufferWrite's hold of
// FS.mu for writing, after every wait the call makes (the budget, the file's
// lock, chunk fetches), against the inode as it then stands. The second answer
// is the one that counts. Section 3: a refusal there returns a count of 0 and
// the policy's error unchanged, and changes nothing another call can see: no
// byte, no buffer in of.dirty, no pending trim removed, no charge, no size, no
// time, no FS.dirty and no FS.changes; a refused FILE_SYNC write syncs nothing.
// If the inode has gone by the second check, the call asks nothing more and
// succeeds with its count (ADR 0003 section 4).
//
// Covered, with the names ADR 0032 section 11 pins:
//   - E1, TestAWriteAsksOpWriteBeforeItsWaitAndAgainWhereItLands: the two
//     requests of an allowed Write, UNSTABLE and FILE_SYNC; no request for an
//     empty write, a write at MaxFileSize(), a malformed or a stale handle; and
//     one request only for a write whose inode goes while it fetches;
//   - E2, TestAWriteRefusedWhereItLandsLeavesTheFileAsItWas: a refusal at the
//     second request, into a buffered index, below a pending trim, at the end,
//     past the end and as a FILE_SYNC write, leaves the file, its buffers, its
//     trim, the charge, FS.dirty and FS.changes as they were, and makes no store
//     call other than a chunk Get;
//   - E3, TestAChmodWhileAWriteWaitsForTheBudgetRefusesIt: the issue's case, a
//     chmod that lands while the Write waits on the budget;
//   - E4, TestALostPermissionWhileAWriteFetchesRefusesIt: a chmod or a chown
//     that lands while the Write is held in its chunk fetch;
//   - E5, TestAWriteWhoseFirstFetchFailsReturnsTheStoresErrorAndAsksOnce: a
//     Write whose first chunk fetch fails returns the store's error, asks only
//     stage D's request and changes nothing, allowed or refused at the second.
//
// Not covered, on purpose: section 4 (truncate, unchanged and pinned by ADR
// 0024's S4 and S7), section 5 (Read, unchanged) and section 6 (the mount
// gate, not repeated); DATA_SYNC, which section 11 does not name; and what
// section 11 says only review can show: that nothing changes before step 3's
// verdict, that step 4 copies only into buffers already in of.dirty, that step
// 3's hold makes no store call, and the lock order.
//
// The safety rules followed (ADR 0032 section 11; ADR 0014 section 11; ADR
// 0023 section 11; ADR 0011 section 7):
//   - FS.perm is written only in E1, E2 and E5, once each per FS, right after
//     New returns and before any other call on that FS: through sp24Mount, and
//     in E1's second part and in E5 inside bpGo straight after bpNew;
//   - every call made under a recorder, which allows more than Unix(), is a
//     Write, Read, GetAttr or SetAttr of a regular file, or a Create, Lookup or
//     Remove in a directory; E3 and E4 keep Unix();
//   - every bucket is under the test's t.TempDir(); nothing sleeps; the only
//     polling is bpWaitParked's; nothing runs in parallel; every call that
//     could hang runs in bpGo or uc43Go and is waited for under btHangBound or
//     uc43Bound;
//   - FS.dirty and FS.changes are read only holding FS.mu for reading, through
//     sa24Read, and the openFile only through bpMustOpen, bpOpen and
//     bpSnapshot.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"testing"

	"strata/internal/policy"
	"strata/internal/vfs"
)

// we32F is ADR 0032 section 11's F: the Object of a regular file of mode
// 0o644 owned by testCaller, as sp24File and cwSeed make it.
var we32F = policy.Object{Type: vfs.TypeReg, Mode: 0o644, UID: 501, GID: 20}

// we32Twice is the two requests an allowed Write makes of a file that is F
// throughout (ADR 0032 section 2).
func we32Twice() []pwWant {
	return []pwWant{{op: policy.OpWrite, obj: we32F}, {op: policy.OpWrite, obj: we32F}}
}

// we32Write runs one fs.Write of data at off of h, as c, with how, in uc43Go,
// and returns what it returned.
func we32Write(e *uc43Env, fs *FS, c vfs.Caller, h vfs.Handle, off uint64, data []byte, how vfs.Stability, what,
	where string) bpWR {
	e.t.Helper()
	ctx := e.ctx
	return uc43Go(e, func() bpWR {
		n, got, err := fs.Write(ctx, c, h, off, data, how)
		return bpWR{n, got, err}
	}).wait(e.t, what, where)
}

// we32SetAttr runs fs.SetAttr of h, as c, with sa, under the hang bound, and
// returns its error.
func we32SetAttr(t *testing.T, fs *FS, c vfs.Caller, h vfs.Handle, sa vfs.SetAttr, what string) error {
	t.Helper()
	return bpDo(t, what, func() error {
		_, err := fs.SetAttr(context.Background(), c, h, sa)
		return err
	})
}

// we32Only returns the requests in reqs whose Op is op, in order.
func we32Only(reqs []policy.Request, op policy.Op) []policy.Request {
	var out []policy.Request
	for _, r := range reqs {
		if r.Op == op {
			out = append(out, r)
		}
	}
	return out
}

// we32Join returns the concatenation of parts, in a new slice.
func we32Join(parts ...[]byte) []byte {
	var out []byte
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

// TestAWriteAsksOpWriteBeforeItsWaitAndAgainWhereItLands is E1 of ADR 0032
// section 11, and pins section 2's two requests and section 3's order of
// errors.
//
// On sp24Mount with an sp24Recorder refusing nothing, sp24File makes f.bin
// with 100 bytes. Each call is testCaller's, the recorder reset to -1 before
// it: a Write of 10 bytes at 0, UNSTABLE and then FILE_SYNC, returns (10, how,
// nil) and asks exactly [OpWrite on F, OpWrite on F], each with Caller
// testCaller, Entry and Replaced nil and Advisory false; a Write of no bytes,
// a Write of 1 byte at MaxFileSize(), one through vfs.Handle{1, 2, 3} and one
// through the handle of a removed file ask nothing, and return (0, FILE_SYNC,
// nil), vfs.ErrFBig, vfs.ErrBadHandle and vfs.ErrStale.
//
// Then, on a separate bucket, a Write of 50 bytes at 100 of a cold w.bin is
// held in its chunk fetch while w.bin is removed: it returns (50, UNSTABLE,
// nil), as ADR 0003 section 4 has it, and of the requests recorded exactly one
// is an OpWrite, on F with Caller testCaller, since the inode had gone by the
// hold that would ask the second (section 2, step 3). The Remove's own
// OpRemoveEntry is recorded too and is not checked.
func TestAWriteAsksOpWriteBeforeItsWaitAndAgainWhereItLands(t *testing.T) {
	const where = "E1, ADR 0032 sections 2, 3 and 11"
	e := uc43Setup(t)
	rec := &sp24Recorder{refuseAt: -1}
	fs, root := sp24Mount(e, policy.Func(rec.check), where)
	h, _ := sp24File(e, fs, root, "f.bin", pwBytes(100, 11), where)

	for _, how := range []vfs.Stability{vfs.Unstable, vfs.FileSync} {
		what := fmt.Sprintf(`testCaller's Write of 10 bytes at 0 of "f.bin", %s, %s`, bpHow(how), pwRefusing(-1))
		rec.reset(-1)
		r := we32Write(e, fs, testCaller, h, 0, pwBytes(10, 40), how, what, where)
		if r.n != 10 || r.how != how || r.err != nil {
			t.Errorf("%s = (%d, %s, %s), want (10, %s, nil): the policy allows both requests (ADR 0032 section 2; "+
				"%s)", what, r.n, bpHow(r.how), pwStatus(r.err), bpHow(how), where)
		}
		pwWantW2Requests(t, what, rec.taken(), we32Twice(), testCaller, "Write asks OpWrite at stage D, before its "+
			"wait, and again in the hold that applies the write, each against the inode as it stands (ADR 0032 "+
			"section 2)", where)
	}

	gone := e.create(fs, root, "gone.bin", where)
	if err := pwRemove(e, fs, testCaller, root, "gone.bin", `testCaller's Remove of "gone.bin"`, where); err != nil {
		t.Fatalf("setup: testCaller's Remove of \"gone.bin\" = %s, want nil (%s)", pwStatus(err), where)
	}
	limit := uc43Go(e, func() uint64 { return fs.MaxFileSize() }).wait(t, "MaxFileSize()", where)

	cases := []struct {
		name string
		h    vfs.Handle
		off  uint64
		data []byte
		want error
	}{
		{`a Write of no bytes at 0 of "f.bin"`, h, 0, []byte{}, nil},
		{`a Write of 1 byte at MaxFileSize() of "f.bin"`, h, limit, []byte{1}, vfs.ErrFBig},
		{"a Write of 10 bytes through vfs.Handle{1, 2, 3}", vfs.Handle{1, 2, 3}, 0, pwBytes(10, 60), vfs.ErrBadHandle},
		{`a Write of 10 bytes through the handle of the removed "gone.bin"`, gone, 0, pwBytes(10, 70), vfs.ErrStale},
	}
	for _, tc := range cases {
		what := "testCaller's " + tc.name + ", UNSTABLE, " + pwRefusing(-1)
		rec.reset(-1)
		r := we32Write(e, fs, testCaller, tc.h, tc.off, tc.data, vfs.Unstable, what, where)
		if tc.want == nil {
			if r.n != 0 || r.how != vfs.FileSync || r.err != nil {
				t.Errorf("%s = (%d, %s, %s), want (0, FILE_SYNC, nil) (ADR 0032 section 3, stage B; ADR 0003 "+
					"section 4; %s)", what, r.n, bpHow(r.how), pwStatus(r.err), where)
			}
		} else if r.n != 0 || !errors.Is(r.err, tc.want) {
			t.Errorf("%s = (%d, %s, %s), want (0, _, %s) (ADR 0032 section 3, the order of errors; %s)", what, r.n,
				bpHow(r.how), pwStatus(r.err), pwStatus(tc.want), where)
		}
		if got := rec.taken(); len(got) != 0 {
			t.Errorf("%s asked the policy %s, want no request: it returns at stage B or C, before stage D's request "+
				"(ADR 0032 section 3, the order of errors; %s)", what, pwDescribe(got), where)
		}
	}

	// The inode goes while the Write is held in its fetch.
	st := bpLocal(t)
	seed := cwSeed(t, st, "w.bin", 1000, 0o644)
	bps := &bpStore{Store: st}
	fs2 := bpNew(t, bps, 0, quietLog())
	rec2 := &sp24Recorder{refuseAt: -1}
	bpGo(func() struct{} {
		fs2.perm = policy.Func(rec2.check)
		return struct{}{}
	}).wait(t, "replacing FS.perm right after New returned ("+where+")")
	wh, _ := bpLookup(t, fs2, "w.bin")
	gate := newBTGate(t)
	get := &bpHook{key: cwKey(seed), entered: make(chan struct{}), gate: gate.ch}
	bps.setGet(get)

	rec2.reset(-1)
	data := pwBytes(50, 90)
	what := `testCaller's Write of 50 bytes at 100 of "w.bin", UNSTABLE, on a fresh mount, ` + pwRefusing(-1) +
		`, "w.bin" removed while the Write is held in its chunk fetch`
	w := bpStartWrite(context.Background(), fs2, testCaller, wh, 100, data, vfs.Unstable)
	bpWaitEntered(t, `the Write's Get of "w.bin"'s stored chunk (`+where+`)`, get.entered, w)
	bpRemove(t, fs2, "w.bin", `testCaller's Remove of "w.bin" while its Write is held in a chunk fetch (`+where+`)`)
	gate.open()
	r := w.wait(t, what+" ("+where+")")
	if r.n != uint32(len(data)) || r.how != vfs.Unstable || r.err != nil {
		t.Errorf("%s = (%d, %s, %s), want (50, UNSTABLE, nil): a write whose inode goes while it buffers succeeds "+
			"with its count (ADR 0032 section 2, step 3; ADR 0003 section 4; %s)", what, r.n, bpHow(r.how),
			pwStatus(r.err), where)
	}
	pwWantW2Requests(t, what+", its OpWrite requests", we32Only(rec2.taken(), policy.OpWrite),
		[]pwWant{{op: policy.OpWrite, obj: we32F}}, testCaller, "the pre-check asks once, and the hold that would "+
			"ask again finds the inode gone and asks nothing (ADR 0032 section 2, step 3; Assumption 7)", where)
}

// TestAWriteRefusedWhereItLandsLeavesTheFileAsItWas is E2 of ADR 0032 section
// 11, and pins section 2's step 3 and section 3, "What it leaves", the
// issue's done-when. It is built as ADR 0024 section 7's S7 is
// (TestARefusalInTheExclusiveHoldLeavesTheFilesBuffersAndTrim).
//
// On sp24Mount with an sp24Recorder refusing nothing, sp24File makes f.bin
// with 6000 bytes p and commits it; testCaller writes 100 bytes q at 0,
// UNSTABLE, and sets Size 5000, so index 0 is buffered and index 1 has a
// pending trim. b1, q followed by p[100:5000], is what a whole-file read
// returns; s1 is bpSnapshot of its openFile, with indices [0] and 1 pending
// trim; FS.dirty is true; c1 is FS.changes.
//
// Then, for each case, a is GetAttr read just before it, the harness's record
// is marked, the recorder is reset to refuse index 1, and testCaller's Write
// is made: (1) 10 bytes at 50, UNSTABLE, into the buffered index; (2) 10 bytes
// at 4596, below the trim, which would fetch the stored chunk and drop the
// trim; (3) 10 bytes at 5000, which would extend the file to 5010; (4) 4096
// bytes at 8192, a whole new index past the end, which would extend it to
// 12288; (5) 10 bytes at 50, FILE_SYNC. After each: a count of 0 and an error
// == vfs.ErrNXIO; exactly [OpWrite on F, OpWrite on F]; GetAttr as a, size
// 5000; FS.dirty true and FS.changes c1; bpSnapshot as s1 in bytes, caps and
// pending; no store call since the mark but a Get of a chunk key; and a
// whole-file read returning b1. Then Sync returns nil and a remount reads b1,
// size 5000. The control, on the first mount, the recorder refusing nothing:
// case 1 returns (10, UNSTABLE, nil) with the same two requests, and a Read of
// 100 bytes at 0 returns q[:50], the ten bytes, q[60:].
//
// The recorder is reset to refuse nothing as soon as each Write's requests
// have been taken, so that the reads that follow are not refused by it.
func TestAWriteRefusedWhereItLandsLeavesTheFileAsItWas(t *testing.T) {
	const where = "E2, ADR 0032 section 2, step 3, section 3 and section 11"
	e := uc43Setup(t)
	rec := &sp24Recorder{refuseAt: -1}
	fs, root := sp24Mount(e, policy.Func(rec.check), where)

	p := make([]byte, 6000)
	for i := range p {
		p[i] = byte(i*13 + 7)
	}
	q := make([]byte, 100)
	for i := range q {
		q[i] = byte(250 - i)
	}
	h, _ := sp24File(e, fs, root, "f.bin", p, where)

	// The unflushed state.
	e.write(fs, h, 0, q, `Write of 100 bytes q at 0 of "f.bin", UNSTABLE`, where)
	what := `testCaller's SetAttr {Size 5000} of "f.bin"`
	sr := sa24SetAttr(e, fs, testCaller, h, vfs.SetAttr{Size: sa24U64(5000)}, what, where)
	if sr.err != nil || sr.v.Size != 5000 {
		t.Fatalf("setup: %s = (size %d, %s), want (size 5000, nil) (%s)", what, sr.v.Size, pwStatus(sr.err), where)
	}
	b1 := we32Join(q, p[100:5000])
	got, err := e.readFile(fs, h, `reading "f.bin" whole in the unflushed state`, where)
	if err != nil || !bytes.Equal(got, b1) {
		t.Fatalf("setup: reading \"f.bin\" whole in the unflushed state gives %d bytes (err %v), want 5000 bytes: q "+
			"followed by p[100:5000] (%s)", len(got), err, where)
	}
	a1 := sa24GetAttr(e, fs, h, `GetAttr of "f.bin" in the unflushed state`, where)
	s1 := bpSnapshot(t, bpMustOpen(t, fs, a1.FileID, `FS.open of "f.bin" in the unflushed state`),
		`the openFile of "f.bin" in the unflushed state`)
	if !slices.Equal(s1.indices(), []uint64{0}) || s1.pending != 1 {
		t.Fatalf("setup: in the unflushed state the openFile of \"f.bin\" has buffers at %v and %d pending trims, want "+
			"a buffer at [0] and 1 pending trim (ADR 0032 section 11, E2; %s)", s1.indices(), s1.pending, where)
	}
	f1 := sa24Read(e, fs, "reading FS.dirty and FS.changes in the unflushed state", where)
	if !f1.dirty {
		t.Fatalf("setup: FS.dirty is false in the unflushed state, want true (ADR 0032 section 11, E2; %s)", where)
	}
	c1 := f1.changes

	cases := []struct {
		name string
		off  uint64
		data []byte
		how  vfs.Stability
	}{
		{"10 bytes at 50, into the buffered index 0, in place", 50, pwBytes(10, 101), vfs.Unstable},
		{"10 bytes at 4596, into index 1 below its pending trim", 4596, pwBytes(10, 102), vfs.Unstable},
		{"10 bytes at 5000, at the end, which would extend the file to 5010", 5000, pwBytes(10, 103), vfs.Unstable},
		{"4096 bytes at 8192, a whole new index past the end, which would extend the file to 12288", 8192,
			pwBytes(4096, 104), vfs.Unstable},
		{"10 bytes at 50, in place, a stable write", 50, pwBytes(10, 105), vfs.FileSync},
	}
	for i, tc := range cases {
		a := sa24GetAttr(e, fs, h, `GetAttr of "f.bin" before the refused Write`, where)
		call := fmt.Sprintf(`(%d) testCaller's Write of %s of "f.bin", %s, %s`, i+1, tc.name, bpHow(tc.how),
			pwRefusing(1))
		mark := len(e.h.records())
		rec.reset(1)
		r := we32Write(e, fs, testCaller, h, tc.off, tc.data, tc.how, call, where)
		calls := e.h.records()[mark:]
		reqs := rec.taken()
		rec.reset(-1)

		if r.n != 0 || r.err != vfs.ErrNXIO {
			t.Errorf("%s = (%d, %s, %s), want (0, _, vfs.ErrNXIO): a refusal where the write lands returns a count "+
				"of 0 and the policy's error unchanged (ADR 0032 sections 2 and 3; %s)", call, r.n, bpHow(r.how),
				pwStatus(r.err), where)
		}
		pwWantW2Requests(t, call, reqs, we32Twice(), testCaller, "the pre-check is allowed and the request in the "+
			"hold that applies the write is refused (ADR 0032 section 2)", where)
		after := sa24GetAttr(e, fs, h, `GetAttr of "f.bin" after `+call, where)
		if d := sa24Diff(a, after); d != "" || after.Size != 5000 {
			t.Errorf("after %s, GetAttr of \"f.bin\" reports size %d and differs from before the call in [%s]; want "+
				"every attribute as it was, size 5000: a write refused where it lands changes no size and no time "+
				"(ADR 0032 section 3, \"What it leaves\"; %s)", call, after.Size, d, where)
		}
		f := sa24Read(e, fs, "reading FS.dirty and FS.changes after "+call, where)
		if !f.dirty {
			t.Errorf("after %s, FS.dirty is false, want true, as it was (ADR 0032 section 3, \"What it leaves\"; %s)",
				call, where)
		}
		if f.changes != c1 {
			t.Errorf("after %s, FS.changes is %d, want %d, as it was: a write refused where it lands makes no change "+
				"count (ADR 0032 section 3, \"What it leaves\"; %s)", call, f.changes, c1, where)
		}
		s := bpSnapshot(t, bpMustOpen(t, fs, a1.FileID, `FS.open of "f.bin" after `+call),
			`the openFile of "f.bin" after `+call)
		if s.bytes != s1.bytes || !maps.Equal(s.caps, s1.caps) || s.pending != s1.pending {
			t.Errorf("after %s, the openFile of \"f.bin\" has charge %d, buffer capacities %v and %d pending trims; "+
				"want %d, %v and %d, as they were: a write refused where it lands leaves no buffer in of.dirty, drops "+
				"no pending trim and adds no charge (ADR 0032 section 2, step 3; section 3; %s)", call, s.bytes,
				s.caps, s.pending, s1.bytes, s1.caps, s1.pending, where)
		}
		var other []uc43Call
		for _, c := range calls {
			if c.op != "Get" || !bpIsChunkKey(c.key) {
				other = append(other, c)
			}
		}
		if len(other) != 0 {
			t.Errorf("the harness recorded %v during %s, want no store call other than a Get of a chunk key: a "+
				"write refused where it lands changes nothing, and a refused FILE_SYNC write syncs nothing (ADR 0032 "+
				"section 2, \"Write then returns\"; section 11, E2; %s)", other, call, where)
		}
		data, err := e.readFile(fs, h, `reading "f.bin" whole after `+call, where)
		if err != nil || !bytes.Equal(data, b1) {
			t.Errorf("after %s, reading \"f.bin\" whole gives %d bytes (err %v), want b1, its 5000 bytes before the "+
				"call: a write refused where it lands writes no byte (ADR 0032 section 3, \"What it leaves\"; %s)",
				call, len(data), err, where)
		}
	}

	if err := e.sync(fs, "the Sync after the five refused Writes", where); err != nil {
		t.Fatalf("the Sync after the five refused Writes = %v, want nil against a healthy store (%s)", err, where)
	}
	rwhere := where + ", the remount"
	if rm := e.remount(rwhere); rm != nil {
		if l := e.lookup(rm, e.root(rm, rwhere), "f.bin", rwhere); l.err != nil {
			t.Errorf("Lookup of \"f.bin\" on a remount of the inner store = %v, want success (%s)", l.err, rwhere)
		} else {
			ra := sa24GetAttr(e, rm, l.h, `GetAttr of "f.bin" on the remount`, rwhere)
			if ra.Size != 5000 {
				t.Errorf("on a remount after the Sync, \"f.bin\" has size %d, want 5000: the refused Writes changed "+
					"nothing (ADR 0032 section 3; %s)", ra.Size, rwhere)
			}
			data, err := e.readFile(rm, l.h, `reading "f.bin" whole on the remount`, rwhere)
			if err != nil || !bytes.Equal(data, b1) {
				t.Errorf("on a remount after the Sync, reading \"f.bin\" whole gives %d bytes (err %v), want b1, 5000 "+
					"bytes: the buffers and the trim were committed as they stood (ADR 0032 section 3; %s)", len(data),
					err, rwhere)
			}
		}
	}

	// The control, on the first mount.
	ten := pwBytes(10, 106)
	what = `the control: testCaller's Write of 10 bytes at 50 of "f.bin", UNSTABLE, ` + pwRefusing(-1)
	rec.reset(-1)
	r := we32Write(e, fs, testCaller, h, 50, ten, vfs.Unstable, what, where)
	if r.n != 10 || r.how != vfs.Unstable || r.err != nil {
		t.Errorf("%s = (%d, %s, %s), want (10, UNSTABLE, nil) (ADR 0032 section 2; %s)", what, r.n, bpHow(r.how),
			pwStatus(r.err), where)
	}
	pwWantW2Requests(t, what, rec.taken(), we32Twice(), testCaller, "both requests allowed (ADR 0032 section 2)",
		where)
	want := we32Join(q[:50], ten, q[60:])
	rd := sa24ReadOnce(e, fs, h, 0, 100, `one Read of 100 bytes at 0 of "f.bin" after the control`, where)
	if rd.err != nil || !bytes.Equal(rd.data, want) {
		t.Errorf("after %s, one Read of 100 bytes at 0 of \"f.bin\" = (%x, %v), want (%x, nil): q[:50], the ten "+
			"bytes, q[60:] (ADR 0032 section 2, step 4; %s)", what, rd.data, rd.err, want, where)
	}
}

// TestAChmodWhileAWriteWaitsForTheBudgetRefusesIt is E3 of ADR 0032 section
// 11, and pins section 2, the issue's case: a chmod that takes a caller's
// write permission away while that caller's Write waits for buffer space
// refuses the Write when it lands, with vfs.ErrAcces, and the Write changes
// nothing.
//
// Each subtest runs on its own bpBlockDrain, whose setup, as testCaller,
// creates t.bin with mode 0o666, writes 100 bytes seed at 0 and Syncs.
// sa24Other's Write of 10 bytes at 10, UNSTABLE, passes its pre-check (0o666
// gives the other class write) and parks on the budget; testCaller's SetAttr
// of t.bin's mode returns nil while it is parked (ADR 0032 section 11, the
// facts); the drain is released.
//   - refused: Mode 0o644. The Write returns a count of 0 and an error ==
//     vfs.ErrAcces; GetAttr is as it was after the SetAttr, size 100; t.bin
//     reads seed; its openFile has no buffer, no charge and no pending trim;
//     and bpCheckAccounting holds. FS.changes is not checked: writer A's drain
//     and its own write change it.
//   - control: Mode 0o646, which keeps the other class's write. The Write
//     returns (10, UNSTABLE, nil), and t.bin reads seed[:10], the ten bytes,
//     seed[20:].
func TestAChmodWhileAWriteWaitsForTheBudgetRefusesIt(t *testing.T) {
	t.Run("refused", func(t *testing.T) { we32ChmodWhileParked(t, 0o644, true) })
	t.Run("control", func(t *testing.T) { we32ChmodWhileParked(t, 0o646, false) })
}

// we32ChmodWhileParked is one subtest of E3: mode is what testCaller's SetAttr
// sets while sa24Other's Write is parked on the budget, and refused says
// whether that mode takes the other class's write away.
func we32ChmodWhileParked(t *testing.T, mode uint32, refused bool) {
	const where = "E3, ADR 0032 sections 2 and 11"
	var (
		h  vfs.Handle
		id uint64
	)
	seed := bpUnique(100)
	b := bpBlockDrain(t, quietLog(), func(fs *FS) {
		var a vfs.Attr
		h, a = bpCreate(t, fs, "t.bin", 0o666)
		if a.Mode != 0o666 {
			t.Fatalf("setup: Create of t.bin with mode 0o666 reports mode %#o (%s)", a.Mode, where)
		}
		id = a.FileID
		bpMustWrite(t, fs, "setup: the Write of 100 bytes seed at 0 of t.bin", h, 0, seed)
		bpMustSync(t, fs, "setup: the Sync that commits t.bin")
	})
	fs := b.fs

	data := bpUnique(10)
	what := "sa24Other's Write of 10 bytes at 10 of t.bin, UNSTABLE, parked on the budget while testCaller's " +
		fmt.Sprintf("SetAttr {Mode %#o} lands", mode)
	w := bpStartWrite(context.Background(), fs, sa24Other, h, 10, data, vfs.Unstable)
	bpWaitParked(t, fs, what, w)
	sa := vfs.SetAttr{Mode: sa24U32(mode)}
	call := fmt.Sprintf("testCaller's SetAttr %s of t.bin while %s", sa24Describe(sa), what)
	if err := we32SetAttr(t, fs, testCaller, h, sa, call); err != nil {
		t.Fatalf("setup: %s = %s, want nil: a SetAttr that sets no size returns while another Write waits on the "+
			"budget (ADR 0032 section 11, the facts; %s)", call, pwStatus(err), where)
	}
	before := bpGetAttr(t, fs, h, "GetAttr of t.bin after "+call)
	if w.finished() {
		t.Fatalf("setup: %s returned %v before the drain was released, so the SetAttr did not land while it waited "+
			"(%s)", what, w.val, where)
	}
	b.release(t)
	r := w.wait(t, what+" ("+where+")")

	if !refused {
		if r.n != uint32(len(data)) || r.how != vfs.Unstable || r.err != nil {
			t.Errorf("%s = (%d, %s, %s), want (10, UNSTABLE, nil): mode %#o keeps the other class's write (ADR 0032 "+
				"section 2; %s)", what, r.n, bpHow(r.how), pwStatus(r.err), mode, where)
		}
		bpWantFile(t, fs, h, we32Join(seed[:10], data, seed[20:]), "t.bin after "+what+" ("+where+")")
		return
	}

	if r.n != 0 || r.err != vfs.ErrAcces {
		t.Errorf("%s = (%d, %s, %s), want (0, _, vfs.ErrAcces): the Write is judged in the hold that applies it, "+
			"against mode %#o, which excludes the other class's write (ADR 0032 sections 2 and 3; %s)", what, r.n,
			bpHow(r.how), pwStatus(r.err), mode, where)
	}
	after := bpGetAttr(t, fs, h, "GetAttr of t.bin after "+what)
	if d := sa24Diff(before, after); d != "" || after.Size != 100 {
		t.Errorf("after %s, GetAttr of t.bin reports size %d and differs from after the SetAttr in [%s]; want every "+
			"attribute as it was, size 100: a refused write changes neither size nor times (ADR 0032 section 3; %s)",
			what, after.Size, d, where)
	}
	bpWantFile(t, fs, h, seed, "t.bin after "+what+", which writes no byte (ADR 0032 section 3; "+where+")")
	s := bpSnapshot(t, bpMustOpen(t, fs, id, "FS.open of t.bin after "+what), "the openFile of t.bin after "+what)
	if len(s.caps) != 0 || s.bytes != 0 || s.pending != 0 {
		t.Errorf("after %s, the openFile of t.bin has buffers at %v, charge %d and %d pending trims; want none, 0 and "+
			"0: a write refused where it lands leaves no buffer and no charge (ADR 0032 section 2, step 3; section "+
			"3; %s)", what, s.indices(), s.bytes, s.pending, where)
	}
	bpCheckAccounting(t, fs, "after "+what+" ("+where+")")
}

// TestALostPermissionWhileAWriteFetchesRefusesIt is E4 of ADR 0032 section
// 11, and pins section 2, step 3, and Assumption 5: the check that counts is
// made after the chunk fetch, so a permission lost while a Write is held in
// its fetch refuses it. It is built as TestBackpressureWriteRacingUnlinkReleases
// is.
//
// cwSeed commits t.bin, 1000 bytes seed, with the subtest's mode; bpNew mounts
// it afresh behind a bpStore, limit 0; bpLookup finds it; a Get of its chunk is
// held at a gate. The writer's Write of 50 bytes at 100, UNSTABLE, is held in
// that fetch while the change returns nil; then the gate opens.
//   - chmod: mode 0o666, writer sa24Other, testCaller's SetAttr {Mode 0o644}:
//     a count of 0 and an error == vfs.ErrAcces;
//   - chown: mode 0o444, writer testCaller, its owner, who may write it (ADR
//     0025), root's SetAttr {UID 0}: the same, since testCaller is then judged
//     by the group bits of 0o444;
//   - control: mode 0o666, writer sa24Other, testCaller's SetAttr {Mode
//     0o646}: (50, UNSTABLE, nil), and t.bin reads seed[:100], the 50 bytes,
//     seed[150:].
//
// After each refused subtest: GetAttr as it was after the change, size 1000;
// t.bin reads seed, read by testCaller, who may still read a 0o444 file;
// DirtyBytes() is 0; the openFile has no buffer, no charge and no pending
// trim; and after a Sync a fresh mount reads seed.
func TestALostPermissionWhileAWriteFetchesRefusesIt(t *testing.T) {
	t.Run("chmod", func(t *testing.T) {
		we32LoseWhileFetching(t, 0o666, sa24Other, testCaller, vfs.SetAttr{Mode: sa24U32(0o644)}, true)
	})
	t.Run("chown", func(t *testing.T) {
		we32LoseWhileFetching(t, 0o444, testCaller, sp24Root, vfs.SetAttr{UID: sa24U32(0)}, true)
	})
	t.Run("control", func(t *testing.T) {
		we32LoseWhileFetching(t, 0o666, sa24Other, testCaller, vfs.SetAttr{Mode: sa24U32(0o646)}, false)
	})
}

// we32LoseWhileFetching is one subtest of E4: t.bin is seeded with mode, the
// writer's Write is held in its chunk fetch, changer's SetAttr sa lands, and
// refused says whether sa takes the writer's write permission away.
func we32LoseWhileFetching(t *testing.T, mode uint32, writer, changer vfs.Caller, sa vfs.SetAttr, refused bool) {
	const where = "E4, ADR 0032 section 2, step 3, section 11 and Assumption 5"
	st := bpLocal(t)
	seed := cwSeed(t, st, "t.bin", 1000, mode)
	bps := &bpStore{Store: st}
	fs := bpNew(t, bps, 0, quietLog())
	h, attr := bpLookup(t, fs, "t.bin")
	gate := newBTGate(t)
	get := &bpHook{key: cwKey(seed), entered: make(chan struct{}), gate: gate.ch}
	bps.setGet(get)

	data := bpUnique(50)
	what := fmt.Sprintf("%s's Write of 50 bytes at 100 of t.bin (mode %#o), UNSTABLE, held in its chunk fetch while "+
		"%s's SetAttr %s lands", pwWho(writer), mode, pwWho(changer), sa24Describe(sa))
	w := bpStartWrite(context.Background(), fs, writer, h, 100, data, vfs.Unstable)
	bpWaitEntered(t, "the Write's Get of t.bin's stored chunk ("+where+")", get.entered, w)
	call := fmt.Sprintf("%s's SetAttr %s of t.bin while %s", pwWho(changer), sa24Describe(sa), what)
	if err := we32SetAttr(t, fs, changer, h, sa, call); err != nil {
		t.Fatalf("setup: %s = %s, want nil: a SetAttr that sets no size returns while a Write to the same file is "+
			"held in a chunk fetch (ADR 0032 section 11, the facts; %s)", call, pwStatus(err), where)
	}
	before := bpGetAttr(t, fs, h, "GetAttr of t.bin after "+call)
	if w.finished() {
		t.Fatalf("setup: %s returned %v while its fetch was held (%s)", what, w.val, where)
	}
	gate.open()
	r := w.wait(t, what+" ("+where+")")

	if !refused {
		if r.n != uint32(len(data)) || r.how != vfs.Unstable || r.err != nil {
			t.Errorf("%s = (%d, %s, %s), want (50, UNSTABLE, nil): the change keeps the writer's write (ADR 0032 "+
				"section 2; %s)", what, r.n, bpHow(r.how), pwStatus(r.err), where)
		}
		bpWantFile(t, fs, h, we32Join(seed[:100], data, seed[150:]), "t.bin after "+what+" ("+where+")")
		return
	}

	if r.n != 0 || r.err != vfs.ErrAcces {
		t.Errorf("%s = (%d, %s, %s), want (0, _, vfs.ErrAcces): the check that counts is made after the fetch, "+
			"against the file as it then stands (ADR 0032 section 2, step 3; section 3; Assumption 5; %s)", what,
			r.n, bpHow(r.how), pwStatus(r.err), where)
	}
	after := bpGetAttr(t, fs, h, "GetAttr of t.bin after "+what)
	if d := sa24Diff(before, after); d != "" || after.Size != 1000 {
		t.Errorf("after %s, GetAttr of t.bin reports size %d and differs from after the SetAttr in [%s]; want every "+
			"attribute as it was, size 1000 (ADR 0032 section 3; %s)", what, after.Size, d, where)
	}
	bpWantFile(t, fs, h, seed, "t.bin, read by testCaller, after "+what+", which writes no byte (ADR 0032 section "+
		"3; "+where+")")
	bpWantDirty(t, fs, "after "+what+", which adds no charge (ADR 0032 section 3; "+where+")", 0)
	s := bpSnapshot(t, bpMustOpen(t, fs, attr.FileID, "FS.open of t.bin after "+what),
		"the openFile of t.bin after "+what)
	if len(s.caps) != 0 || s.bytes != 0 || s.pending != 0 {
		t.Errorf("after %s, the openFile of t.bin has buffers at %v, charge %d and %d pending trims; want none, 0 and "+
			"0: the buffer built from the fetched chunk is dropped (ADR 0032 section 2, step 3; %s)", what,
			s.indices(), s.bytes, s.pending, where)
	}
	bpMustSync(t, fs, "the Sync after "+what+" ("+where+")")
	bpWantRemount(t, st, "t.bin", seed, "t.bin after "+what+" and a Sync ("+where+")")
}

// TestAWriteWhoseFirstFetchFailsReturnsTheStoresErrorAndAsksOnce is E5 of ADR
// 0032 section 11, and pins section 2, step 2, section 3's order of errors and
// "The fetch's error", and Assumption 6: a Write whose first chunk fetch fails,
// with no byte before it taken, returns the fetch's error and changes nothing,
// and asks the policy only stage D's OpWrite, never the one in the hold that
// would apply the write. So a caller who lost permission while it waited gets
// the store's error, not the policy's refusal.
//
// Each subtest is built as E1's second part is, on its own bucket and mount:
// cwSeed commits w.bin, 1000 bytes seed, mode 0o644, so the file is F; bpNew
// mounts it afresh behind a bpStore, limit 0; FS.perm is set to an
// sp24Recorder inside bpGo straight after bpNew; and a Get of w.bin's one
// chunk fails with an injected error. testCaller's Write of 50 bytes at 100,
// UNSTABLE, is made with the recorder refusing:
//   - allowed: nothing;
//   - second refused: the request at index 1, standing for a caller who lost
//     permission while it waited, since a second request, if asked, is
//     refused with vfs.ErrNXIO.
//
// After each: a count of 0 and an error that errors.Is finds the injected
// error in and not vfs.ErrNXIO; exactly [OpWrite on F]; the Get was made;
// GetAttr as before, size 1000; FS.dirty and FS.changes as before;
// DirtyBytes() 0; no FS.open entry, or one with no buffer, no charge and no
// pending trim; and bpCheckAccounting holds. Then, the hook disarmed, w.bin
// reads seed, a Sync commits, and a fresh mount reads seed.
func TestAWriteWhoseFirstFetchFailsReturnsTheStoresErrorAndAsksOnce(t *testing.T) {
	t.Run("allowed", func(t *testing.T) { we32FetchFails(t, -1) })
	t.Run("second refused", func(t *testing.T) { we32FetchFails(t, 1) })
}

// we32FetchFails is one subtest of E5: refuseAt is the index of the request
// the recorder refuses during the Write, -1 for none.
func we32FetchFails(t *testing.T, refuseAt int) {
	const where = "E5, ADR 0032 section 2, step 2, section 3 and section 11"
	e := uc43Setup(t)
	st := bpLocal(t)
	seed := cwSeed(t, st, "w.bin", 1000, 0o644)
	bps := &bpStore{Store: st}
	fs := bpNew(t, bps, 0, quietLog())
	rec := &sp24Recorder{refuseAt: -1}
	bpGo(func() struct{} {
		fs.perm = policy.Func(rec.check)
		return struct{}{}
	}).wait(t, "replacing FS.perm right after New returned ("+where+")")
	h, attr := bpLookup(t, fs, "w.bin")
	id := attr.FileID
	injected := errors.New("write effect test: injected failure of w.bin's chunk Get")
	get := &bpHook{key: cwKey(seed), err: injected}
	bps.setGet(get)

	before := bpGetAttr(t, fs, h, `GetAttr of "w.bin" before the Write (`+where+`)`)
	f0 := sa24Read(e, fs, "reading FS.dirty and FS.changes before the Write", where)
	g0 := bps.callsOf(get)

	what := `testCaller's Write of 50 bytes at 100 of "w.bin", UNSTABLE, on a fresh mount whose Get of its ` +
		`chunk fails, ` + pwRefusing(refuseAt)
	rec.reset(refuseAt)
	r := bpWrite(t, fs, what, h, 100, pwBytes(50, 120), vfs.Unstable)
	reqs := rec.taken()
	rec.reset(-1)

	if r.n != 0 || !errors.Is(r.err, injected) || errors.Is(r.err, vfs.ErrNXIO) {
		t.Errorf("%s = (%d, %s, %s), want (0, _, an error wrapping the injected Get error and not vfs.ErrNXIO): a "+
			"fetch that fails with nothing taken returns the fetch's error before the hold that would ask again "+
			"(ADR 0032 section 2, step 2; section 3, the order of errors and \"The fetch's error\"; Assumption 6; %s)",
			what, r.n, bpHow(r.how), pwStatus(r.err), where)
	}
	pwWantW2Requests(t, what, reqs, []pwWant{{op: policy.OpWrite, obj: we32F}}, testCaller, "the pre-check asks "+
		"once at stage D, and the fetch's error returns before the hold that would ask again (ADR 0032 section 2, "+
		"step 2; Assumption 6)", where)
	if g := bps.callsOf(get); g < g0+1 {
		t.Errorf("setup did not hold: during %s the hook on w.bin's chunk Get was called %d times, want at least %d: "+
			"the Write never reached its fetch (ADR 0032 section 11, the facts; %s)", what, g, g0+1, where)
	}
	after := bpGetAttr(t, fs, h, `GetAttr of "w.bin" after `+what)
	if d := sa24Diff(before, after); d != "" || after.Size != 1000 {
		t.Errorf("after %s, GetAttr of \"w.bin\" reports size %d and differs from before the call in [%s]; want "+
			"every attribute as it was, size 1000: a write whose fetch fails changes no size and no time (ADR 0032 "+
			"section 3; %s)", what, after.Size, d, where)
	}
	f := sa24Read(e, fs, "reading FS.dirty and FS.changes after "+what, where)
	if f.dirty != f0.dirty || f.changes != f0.changes {
		t.Errorf("after %s, FS.dirty is %v and FS.changes %d; want %v and %d, as they were: a write whose fetch fails "+
			"changes nothing (ADR 0032 section 3; %s)", what, f.dirty, f.changes, f0.dirty, f0.changes, where)
	}
	bpWantDirty(t, fs, "after "+what+", which adds no charge (ADR 0032 section 3; "+where+")", 0)
	if of := bpOpen(t, fs, id, `FS.open of "w.bin" after `+what); of != nil {
		s := bpSnapshot(t, of, `the openFile of "w.bin" after `+what)
		if len(s.caps) != 0 || s.bytes != 0 || s.pending != 0 {
			t.Errorf("after %s, the openFile of \"w.bin\" has buffers at %v, charge %d and %d pending trims; want "+
				"none, 0 and 0: a write whose fetch fails leaves no buffer and no charge (ADR 0032 section 3; %s)",
				what, s.indices(), s.bytes, s.pending, where)
		}
	}
	bpCheckAccounting(t, fs, "after "+what+" ("+where+")")

	bps.setGet(nil)
	bpWantFile(t, fs, h, seed, `"w.bin" after `+what+`, which writes no byte (ADR 0032 section 3; `+where+`)`)
	bpMustSync(t, fs, "the Sync after "+what+" ("+where+")")
	bpWantRemount(t, st, "w.bin", seed, `"w.bin" after `+what+` and a Sync (`+where+`)`)
}
