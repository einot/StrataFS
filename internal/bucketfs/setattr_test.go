package bucketfs

// Tests of SetAttr, part P7e of ADR 0069, §6 and §7. The contract is the comment of vfs.FS.SetAttr.

import (
	"bytes"
	"context"
	"testing"
	"time"

	"strata/internal/change"
	"strata/internal/dir"
	"strata/internal/inode"
	"strata/internal/vfs"
)

// testSetAttrRoot may change every attribute of every object.
var testSetAttrRoot = vfs.Caller{}

// testSetAttrVerifier is in the records 4 to 9 of testSetAttrStock.
var testSetAttrVerifier = [8]byte{1, 2, 3, 4, 5, 6, 7, 8}

// testSetAttrTo is a pointer to v, for the fields of a vfs.SetAttr.
func testSetAttrTo[T any](v T) *T { return &v }

// testSetAttrStock has these files, with the content of testReadContent and without holes: 2, with the name "file" in
// the root directory, 3 of mode 0o666, and 300 in another block of the inode file. The files 4 to 9 are empty and have
// a verifier.
func testSetAttrStock(t *testing.T) *testBucket {
	t.Helper()
	b := testMake(t, testChunk)
	testStocked(t, b, func(s *testStock) {
		for n, mode := range map[inode.Number]uint32{2: 0o644, 3: 0o666, 300: 0o644} {
			r := testRecord(vfs.TypeReg, 0)
			r.Mode = mode
			r.Tree = s.file(testReadContent(n))
			s.put(n, r)
		}
		for n := inode.Number(4); n <= 9; n++ {
			r := testRecord(vfs.TypeReg, 0)
			r.Exclusive, r.Verifier = true, testSetAttrVerifier
			s.put(n, r)
		}
		root := s.record(inode.Root)
		root.Dir = s.names(dir.Entry{Number: 2, Type: vfs.TypeReg, Name: "file"})
		s.put(inode.Root, root)
	})
	return b
}

// testSetAttrSecond is a second mount of the bucket, which is read-only and so has only what is stored.
func testSetAttrSecond(fs *testFS) *testFS {
	fs.t.Helper()
	return testOpen(fs.t, fs.bucket, func(o *Options) { o.ReadOnly = true })
}

// testSetAttrCall is a SetAttr with a limit. One that waits for ever ends the test after testLimit.
func testSetAttrCall(fs *testFS, c vfs.Caller, h vfs.Handle, sa vfs.SetAttr) (vfs.Attr, error) {
	fs.t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	type answer struct {
		attr vfs.Attr
		err  error
	}
	done := make(chan answer, 1)
	go func() {
		attr, err := fs.SetAttr(ctx, c, h, sa)
		done <- answer{attr, err}
	}()
	a := testGet(fs.t, "SetAttr returns", done)
	return a.attr, a.err
}

// testSetAttrDo is a SetAttr that must succeed.
func testSetAttrDo(fs *testFS, what string, c vfs.Caller, h vfs.Handle, sa vfs.SetAttr) vfs.Attr {
	fs.t.Helper()
	attr, err := testSetAttrCall(fs, c, h, sa)
	if err != nil {
		fs.t.Fatalf("SetAttr, %s = %v, want nil (vfs.FS.SetAttr, ADR 0069 §7)", what, err)
	}
	return attr
}

// testSetAttrState is what a refused call must leave as it was, beside the data.
type testSetAttrState struct {
	attr        vfs.Attr
	change      uint64
	isExclusive bool
	verifier    [8]byte
}

// testSetAttrStateOf is the state of object n now.
func testSetAttrStateOf(fs *testFS, n inode.Number) testSetAttrState {
	fs.t.Helper()
	attr, err := fs.getAttr(context.Background(), fs.handle(n))
	if err != nil {
		fs.t.Fatalf("GetAttr of the object %d = %v, want nil (ADR 0069 §3)", n, err)
	}
	r := fs.record(n)
	return testSetAttrState{attr, r.Change, r.Exclusive, r.Verifier}
}

// testSetAttrUnchanged checks that object n still has the state before.
func testSetAttrUnchanged(fs *testFS, when string, n inode.Number, before testSetAttrState) {
	fs.t.Helper()
	now := testSetAttrStateOf(fs, n)
	if !testLookupSame(now.attr, before.attr) || now.change != before.change || now.isExclusive != before.isExclusive || now.verifier != before.verifier {
		fs.t.Errorf("the object %d has %+v %s, want %+v as before (ADR 0069 §7)", n, now, when, before)
	}
}

// testSetAttrTimes checks the three times of an answer, each as the time since testStart.
func testSetAttrTimes(t *testing.T, what string, attr vfs.Attr, atime, mtime, ctime time.Duration) {
	t.Helper()
	if !attr.ATime.Equal(testStart.Add(atime)) || !attr.MTime.Equal(testStart.Add(mtime)) || !attr.CTime.Equal(testStart.Add(ctime)) {
		t.Errorf("%s: the times are %v, %v and %v after the start, want %v, %v and %v (vfs.FS, ADR 0069 §7)", what,
			attr.ATime.Sub(testStart), attr.MTime.Sub(testStart), attr.CTime.Sub(testStart), atime, mtime, ctime)
	}
}

// TestSetAttr_Order covers the order of refusals of ADR 0069 §6 and vfs.FS.SetAttr. In each row what the later rows
// refuse is wrong too, as far as one call can have it.
func TestSetAttr_Order(t *testing.T) {
	b := testSetAttrStock(t)
	fs := testOpen(t, b, nil)
	readOnly := testSetAttrSecond(fs)
	wrongTime := vfs.SetTime{How: 3}
	guard := testSetAttrTo(testStart.Add(-time.Hour))
	mode, size := testSetAttrTo(uint32(0o600)), testSetAttrTo(fs.MaxFileSize()+1)
	malformed := vfs.Handle{1, 2, 3}
	stale := inode.EncodeHandle(2, fs.record(2).Generation+1)
	before := testSetAttrStateOf(fs, 2)
	for _, tc := range []struct {
		name string
		fs   *testFS
		h    vfs.Handle
		sa   vfs.SetAttr
		want vfs.Status
	}{
		{"a read-only mount", readOnly, malformed, vfs.SetAttr{Mode: mode, Size: size, ATime: wrongTime, Guard: guard}, vfs.ErrROFS},
		{"a How of 3 for the atime", fs, malformed, vfs.SetAttr{Mode: mode, Size: size, ATime: wrongTime, Guard: guard}, vfs.ErrInval},
		{"a How of 3 for the mtime", fs, malformed, vfs.SetAttr{Mode: mode, Size: size, MTime: wrongTime, Guard: guard}, vfs.ErrInval},
		{"a size above the limit", fs, malformed, vfs.SetAttr{Mode: mode, Size: size, Guard: guard}, vfs.ErrFBig},
		{"a malformed handle", fs, malformed, vfs.SetAttr{Mode: mode, Guard: guard}, vfs.ErrBadHandle},
		{"a stale handle", fs, stale, vfs.SetAttr{Mode: mode, Guard: guard}, vfs.ErrStale},
	} {
		if _, err := testSetAttrCall(tc.fs, testOther, tc.h, tc.sa); err != tc.want {
			t.Errorf("SetAttr, %s = %v, want %v (vfs.FS.SetAttr, ADR 0069 §6)", tc.name, err, tc.want)
		}
	}
	testSetAttrUnchanged(fs, "after the refusals", 2, before)
}

// TestSetAttr_Policy covers ADR 0069 §7: the policy judges each attribute, in the order size, mode, owner, group and
// times. A refusal applies none of them.
func TestSetAttr_Policy(t *testing.T) {
	fs := testOpen(t, testSetAttrStock(t), nil)
	link := fs.addLink(inode.Root, "link", "target")
	size, mode := testSetAttrTo(uint64(10)), testSetAttrTo(uint32(0o600))
	client := vfs.SetTime{How: vfs.SetToClientTime, Time: testStart.Add(-time.Hour)}
	for _, tc := range []struct {
		name   string
		caller vfs.Caller
		n      inode.Number
		sa     vfs.SetAttr
		want   vfs.Status
	}{
		{"the size of a directory", testOwner, inode.Root, vfs.SetAttr{Size: size}, vfs.ErrIsDir},
		{"the size of a symlink", testOwner, link, vfs.SetAttr{Size: size}, vfs.ErrInval},
		{"size and mode by another", testOther, 2, vfs.SetAttr{Size: size, Mode: mode}, vfs.ErrAcces},
		{"the mode by another", testOther, 2, vfs.SetAttr{Mode: mode}, vfs.ErrPerm},
		{"the owner by another", testOther, 2, vfs.SetAttr{UID: testSetAttrTo(testOther.UID)}, vfs.ErrPerm},
		{"the owner gives the file away", testOwner, 2, vfs.SetAttr{UID: testSetAttrTo(testOther.UID)}, vfs.ErrPerm},
		{"a group that the owner is not in", testOwner, 2, vfs.SetAttr{GID: testSetAttrTo(testOther.GID)}, vfs.ErrPerm},
		{"size and mode are allowed, the group is not", testOwner, 2, vfs.SetAttr{Size: size, Mode: mode, GID: testSetAttrTo(testOther.GID)}, vfs.ErrPerm},
		{"the size is allowed, the time is not", testOther, 3, vfs.SetAttr{Size: size, ATime: client}, vfs.ErrPerm},
	} {
		before := testSetAttrStateOf(fs, tc.n)
		if _, err := testSetAttrCall(fs, tc.caller, fs.handle(tc.n), tc.sa); err != tc.want {
			t.Errorf("SetAttr, %s = %v, want %v (vfs.FS.SetAttr, ADR 0069 §7)", tc.name, err, tc.want)
		}
		testSetAttrUnchanged(fs, "after a refusal, "+tc.name, tc.n, before)
	}
}

// TestSetAttr_Owner covers ADR 0069 §7: a new owner and a new group are applied, each alone and both together.
func TestSetAttr_Owner(t *testing.T) {
	fs := testOpen(t, testSetAttrStock(t), nil)
	uid, gid := testSetAttrTo(uint32(700)), testSetAttrTo(uint32(701))
	member := vfs.Caller{UID: testOwner.UID, GID: testOwner.GID, GIDs: []uint32{701}}
	for _, tc := range []struct {
		name             string
		caller           vfs.Caller
		n                inode.Number
		sa               vfs.SetAttr
		wantUID, wantGID uint32
	}{
		{"root sets the owner", testSetAttrRoot, 2, vfs.SetAttr{UID: uid}, 700, testOwner.GID},
		{"root sets the group", testSetAttrRoot, 3, vfs.SetAttr{GID: gid}, testOwner.UID, 701},
		{"root sets both", testSetAttrRoot, 300, vfs.SetAttr{UID: uid, GID: gid}, 700, 701},
		{"the owner sets another group of its own", member, 4, vfs.SetAttr{GID: gid}, testOwner.UID, 701},
	} {
		h := fs.handle(tc.n)
		attr := testSetAttrDo(fs, tc.name, tc.caller, h, tc.sa)
		got, err := fs.getAttr(context.Background(), h)
		if err != nil {
			t.Errorf("GetAttr after %s = %v, want nil (ADR 0069 §3)", tc.name, err)
		}
		r := fs.record(tc.n)
		for what, ids := range map[string][2]uint32{"the answer": {attr.UID, attr.GID}, "GetAttr": {got.UID, got.GID}, "the record": {r.UID, r.GID}} {
			if ids != [2]uint32{tc.wantUID, tc.wantGID} {
				t.Errorf("%s: %s has the owner and the group %v, want %d and %d (ADR 0069 §7)", tc.name, what, ids, tc.wantUID, tc.wantGID)
			}
		}
	}
}

// TestSetAttr_Touch covers vfs.FS.SetAttr and ADR 0069 §7: who may write a file and does not own it sets both times to
// that of the server, and nothing else.
func TestSetAttr_Touch(t *testing.T) {
	fs := testOpen(t, testSetAttrStock(t), nil)
	h := fs.handle(3)
	fs.clock.set(time.Minute)
	server := vfs.SetTime{How: vfs.SetToServerTime}
	client := vfs.SetTime{How: vfs.SetToClientTime, Time: testStart.Add(-time.Hour)}
	before := testSetAttrStateOf(fs, 3)
	for name, sa := range map[string]vfs.SetAttr{
		"the atime alone":             {ATime: server},
		"the mtime alone":             {MTime: server},
		"both of the client":          {ATime: client, MTime: client},
		"the atime of the client":     {ATime: client, MTime: server},
		"the mtime of the client":     {ATime: server, MTime: client},
		"only an atime of the client": {ATime: client},
	} {
		if _, err := testSetAttrCall(fs, testOther, h, sa); err != vfs.ErrPerm {
			t.Errorf("SetAttr by another, %s = %v, want ErrPerm (vfs.FS.SetAttr, ADR 0069 §7)", name, err)
		}
	}
	testSetAttrUnchanged(fs, "after the refusals", 3, before)
	attr := testSetAttrDo(fs, "both times of the server by another", testOther, h, vfs.SetAttr{ATime: server, MTime: server})
	testSetAttrTimes(t, "both times of the server", attr, time.Minute, time.Minute, time.Minute)
}

// TestSetAttr_Guard covers vfs.FS.SetAttr and ADR 0069 §7: the guard is compared after every other refusal.
func TestSetAttr_Guard(t *testing.T) {
	fs := testOpen(t, testSetAttrStock(t), nil)
	h := fs.handle(2)
	before := testSetAttrStateOf(fs, 2)
	right := before.attr.CTime
	wrong := right.Add(time.Nanosecond)
	mode := testSetAttrTo(uint32(0o600))
	fs.clock.set(time.Minute)
	if _, err := testSetAttrCall(fs, testOther, h, vfs.SetAttr{Mode: mode, Guard: &wrong}); err != vfs.ErrPerm {
		t.Errorf("SetAttr with a wrong guard and without permission = %v, want ErrPerm (vfs.FS.SetAttr, ADR 0069 §7)", err)
	}
	if _, err := testSetAttrCall(fs, testOwner, h, vfs.SetAttr{Mode: mode, Guard: &wrong}); err != vfs.ErrNotSync {
		t.Errorf("SetAttr with a wrong guard = %v, want ErrNotSync (vfs.FS.SetAttr, ADR 0069 §7)", err)
	}
	testSetAttrUnchanged(fs, "after a wrong guard", 2, before)
	if attr := testSetAttrDo(fs, "with the right guard", testOwner, h, vfs.SetAttr{Mode: mode, Guard: &right}); attr.Mode != 0o600 {
		t.Errorf("SetAttr with the right guard gives the mode %#o, want 0600 (ADR 0069 §7)", attr.Mode)
	}
}

// TestSetAttr_Times covers ADR 0069 §7: any attribute moves the ctime, and a size the mtime, unless the call sets that.
func TestSetAttr_Times(t *testing.T) {
	fs := testOpen(t, testSetAttrStock(t), nil)
	h := fs.handle(2)
	fs.clock.set(time.Minute)
	attr := testSetAttrDo(fs, "a mode", testOwner, h, vfs.SetAttr{Mode: testSetAttrTo(uint32(0o600))})
	testSetAttrTimes(t, "a mode", attr, 0, 0, time.Minute)
	fs.clock.set(2 * time.Minute)
	attr = testSetAttrDo(fs, "a size", testOwner, h, vfs.SetAttr{Size: testSetAttrTo(uint64(10))})
	testSetAttrTimes(t, "a size", attr, 0, 2*time.Minute, 2*time.Minute)
	fs.clock.set(3 * time.Minute)
	attr = testSetAttrDo(fs, "a size and an mtime", testOwner, h, vfs.SetAttr{Size: testSetAttrTo(uint64(5)),
		MTime: vfs.SetTime{How: vfs.SetToClientTime, Time: testStart.Add(-time.Hour)}})
	testSetAttrTimes(t, "a size and an mtime", attr, 0, -time.Hour, 3*time.Minute)
}

// TestSetAttr_ModeBits covers ADR 0069 §7: only the bits in 0o7777 of a mode are kept.
func TestSetAttr_ModeBits(t *testing.T) {
	fs := testOpen(t, testSetAttrStock(t), nil)
	for _, tc := range []struct{ mode, want uint32 }{{0o100644, 0o644}, {0o7777, 0o7777}} {
		attr := testSetAttrDo(fs, "a mode", testOwner, fs.handle(2), vfs.SetAttr{Mode: &tc.mode})
		if got := fs.record(2).Mode; attr.Mode != tc.want || got != tc.want {
			t.Errorf("SetAttr of the mode %#o gives %#o, and the record has %#o, want %#o in both (ADR 0069 §7)", tc.mode, attr.Mode, got, tc.want)
		}
	}
}

// TestSetAttr_Nothing covers vfs.FS.SetAttr and ADR 0069 §7: a call without an attribute changes nothing, also with a
// guard that matches.
func TestSetAttr_Nothing(t *testing.T) {
	fs := testOpen(t, testSetAttrStock(t), nil)
	before := testSetAttrStateOf(fs, 4)
	if !before.isExclusive || before.verifier != testSetAttrVerifier {
		t.Fatalf("the file 4 has %+v, and the test needs a verifier in it", before)
	}
	fs.clock.set(time.Minute)
	for what, sa := range map[string]vfs.SetAttr{"empty": {}, "a guard alone": {Guard: &before.attr.CTime}} {
		if attr := testSetAttrDo(fs, what, testOwner, fs.handle(4), sa); !testLookupSame(attr, before.attr) {
			t.Errorf("SetAttr, %s, gives %+v, want the attributes as they are, %+v (ADR 0069 §7)", what, attr, before.attr)
		}
		testSetAttrUnchanged(fs, "after a SetAttr, "+what, 4, before)
	}
}

// TestSetAttr_Verifier covers vfs.FS.SetAttr and ADR 0069 §7: each attribute alone clears the verifier, also with the
// value that is there.
func TestSetAttr_Verifier(t *testing.T) {
	fs := testOpen(t, testSetAttrStock(t), nil)
	server := vfs.SetTime{How: vfs.SetToServerTime}
	for n, sa := range map[inode.Number]vfs.SetAttr{
		4: {Mode: testSetAttrTo(uint32(0o644))},
		5: {UID: testSetAttrTo(testOwner.UID)},
		6: {GID: testSetAttrTo(testOwner.GID)},
		7: {Size: testSetAttrTo(uint64(0))},
		8: {ATime: server},
		9: {MTime: server},
	} {
		if !fs.record(n).Exclusive {
			t.Fatalf("the file %d has no verifier, and the test needs one", n)
		}
		testSetAttrDo(fs, "one attribute", testSetAttrRoot, fs.handle(n), sa)
		if r := fs.record(n); r.Exclusive || r.Verifier != [8]byte{} {
			t.Errorf("after a SetAttr of %+v the file %d has the verifier %v, %v, want none (ADR 0069 §7)", sa, n, r.Exclusive, r.Verifier)
		}
	}
}

// TestSetAttr_Size covers ADR 0069 §7: what a cut took away is zero when the file grows again, in a stored file and in
// one that no point has stored.
func TestSetAttr_Size(t *testing.T) {
	fs := testOpen(t, testSetAttrStock(t), func(o *Options) { o.AsyncNamespace = true })
	made := fs.add(inode.Root, "made", testRecord(vfs.TypeReg, 0))
	fs.step(func(s *change.Step) error { return s.Write(made, 0, testReadContent(2)) })
	want := make([]byte, 5000)
	copy(want, testReadContent(2)[:100])
	for what, n := range map[string]inode.Number{"a stored file": 2, "a new file": made} {
		h := fs.handle(n)
		for _, size := range []uint64{100, 5000} {
			if attr := testSetAttrDo(fs, "a size", testOwner, h, vfs.SetAttr{Size: &size}); attr.Size != size {
				t.Errorf("SetAttr of the size of %s gives the size %d, want %d (ADR 0069 §7)", what, attr.Size, size)
			}
			testReadWant(fs, "after a SetAttr of the size of "+what, h, want[:size], 0, 3*testChunk)
		}
	}
	// The largest size of all is allowed. It makes one hole.
	h, limit := fs.handle(4), fs.MaxFileSize()
	if attr := testSetAttrDo(fs, "the size MaxFileSize", testOwner, h, vfs.SetAttr{Size: &limit}); attr.Size != limit {
		t.Errorf("SetAttr of the size MaxFileSize gives the size %d, want %d (vfs.FS.SetAttr)", attr.Size, limit)
	}
	if got := testReadCall(fs, testOwner, h, limit-2, 10); got.err != nil || !got.eof || !bytes.Equal(got.data, []byte{0, 0}) {
		t.Errorf("Read of the last 2 bytes of the largest file = %v, %v, %v, want 2 zeros, true and nil (ADR 0069 §3)", got.data, got.eof, got.err)
	}
	fs.flush()
	testReadWant(fs, "after the point, in the stored file", fs.handle(2), want, 0, 3*testChunk)
	testReadWant(fs, "after the point, in the new file", fs.handle(made), want, 0, 3*testChunk)
}

// TestSetAttr_Answer covers ADR 0069 §6 and §7: the answer is what the step made, so GetAttr then gives the same.
func TestSetAttr_Answer(t *testing.T) {
	fs := testOpen(t, testSetAttrStock(t), nil)
	h := fs.handle(2)
	fs.clock.set(time.Minute)
	now := func() vfs.Attr {
		t.Helper()
		attr, err := fs.getAttr(context.Background(), h)
		if err != nil {
			t.Fatalf("GetAttr after a SetAttr = %v, want nil (ADR 0069 §3)", err)
		}
		return attr
	}
	client := vfs.SetTime{How: vfs.SetToClientTime, Time: testStart.Add(-time.Hour)}
	attr := testSetAttrDo(fs, "mode, group and times", testOwner, h, vfs.SetAttr{Mode: testSetAttrTo(uint32(0o640)), GID: testSetAttrTo(testOwner.GID),
		ATime: client, MTime: vfs.SetTime{How: vfs.SetToServerTime}})
	testSetAttrTimes(t, "mode, group and times", attr, -time.Hour, time.Minute, time.Minute)
	if attr.Mode != 0o640 || attr.GID != testOwner.GID {
		t.Errorf("SetAttr gives the mode %#o and the group %d, want 0640 and %d (ADR 0069 §7)", attr.Mode, attr.GID, testOwner.GID)
	}
	if got := now(); !testLookupSame(attr, got) {
		t.Errorf("SetAttr gives %+v, and GetAttr after it %+v, want the same (ADR 0069 §6)", attr, got)
	}
	// Used in the answer of a step that makes a file longer is an estimate (ADR 0068, Assumption 14).
	attr = testSetAttrDo(fs, "a larger size", testOwner, h, vfs.SetAttr{Size: testSetAttrTo(uint64(5 * testChunk))})
	got := now()
	attr.Used = got.Used
	if !testLookupSame(attr, got) {
		t.Errorf("SetAttr of a larger size gives %+v, and GetAttr after it %+v, want the same but for Used (ADR 0069 §6)", attr, got)
	}
}

// TestSetAttr_Durable covers ADR 0069 §6: a SetAttr waits for a point, also an empty one, unless AsyncNamespace is set.
func TestSetAttr_Durable(t *testing.T) {
	mode := testSetAttrTo(uint32(0o600))
	t.Run("a change is stored", func(t *testing.T) {
		fs := testOpen(t, testSetAttrStock(t), nil)
		h := fs.handle(2)
		testSetAttrDo(fs, "a mode", testOwner, h, vfs.SetAttr{Mode: mode})
		if attr, err := testSetAttrSecond(fs).getAttr(context.Background(), h); err != nil || attr.Mode != 0o600 {
			t.Errorf("a second mount has the mode %#o, %v, want 0600 and nil (ADR 0069 §6)", attr.Mode, err)
		}
	})
	t.Run("AsyncNamespace", func(t *testing.T) {
		fs := testOpen(t, testSetAttrStock(t), func(o *Options) { o.AsyncNamespace = true })
		before := fs.bucket.puts(testAny)
		testSetAttrDo(fs, "a mode", testOwner, fs.handle(2), vfs.SetAttr{Mode: mode})
		if puts := fs.bucket.puts(testAny) - before; puts != 0 {
			t.Errorf("SetAttr with AsyncNamespace made %d uploads, want none (ADR 0069 §6)", puts)
		}
		if got := fs.record(2).Mode; got != 0o600 {
			t.Errorf("the mode after SetAttr with AsyncNamespace is %#o, want 0600 (ADR 0069 §7)", got)
		}
	})
	t.Run("an empty call waits for the changes before it", func(t *testing.T) {
		fs := testOpen(t, testSetAttrStock(t), nil)
		made := fs.handle(fs.add(inode.Root, "made", testRecord(vfs.TypeReg, 0)))
		testSetAttrDo(fs, "empty", testOwner, fs.handle(2), vfs.SetAttr{})
		if _, err := testSetAttrSecond(fs).getAttr(context.Background(), made); err != nil {
			t.Errorf("GetAttr in a second mount of a file made before an empty SetAttr = %v, want nil (ADR 0069 §6)", err)
		}
	})
}

// TestSetAttr_Lost covers ADR 0069 §5: a change of an object whose record is lost gives ErrIO and one line.
func TestSetAttr_Lost(t *testing.T) {
	fs := testOpen(t, testSetAttrStock(t), nil)
	h, key := fs.handle(300), fs.inodeKey(300)
	fs.bucket.lose(key)
	fs.log.take()
	if _, err := testSetAttrCall(fs, testOwner, h, vfs.SetAttr{Mode: testSetAttrTo(uint32(0o600))}); err != vfs.ErrIO {
		t.Errorf("SetAttr of a file whose record is lost = %v, want ErrIO (ADR 0069 §5)", err)
	}
	testLookupWantLine(fs, "SetAttr of a lost record", fs.log.takeOnly(testErrorsLostLine), testErrorsLostLine,
		map[string]string{"inode": "300", "reason": "missing", "block": key, "kind": "inode-file"})
}

// TestSetAttr_LostChunk covers ADR 0069 §5 and §7: a cut inside a chunk needs the bytes of that chunk. If they are lost,
// the call gives ErrIO and one line, and changes nothing.
func TestSetAttr_LostChunk(t *testing.T) {
	fs := testOpen(t, testSetAttrStock(t), nil)
	h, key := fs.handle(300), fs.chunkKey(300, 0)
	before := testSetAttrStateOf(fs, 300)
	fs.clock.set(time.Minute)
	repair := fs.bucket.lose(key)
	fs.log.take()
	sa := vfs.SetAttr{Size: testSetAttrTo(uint64(100))}
	if _, err := testSetAttrCall(fs, testOwner, h, sa); err != vfs.ErrIO {
		t.Errorf("SetAttr of a size inside a lost chunk = %v, want ErrIO (ADR 0069 §5)", err)
	}
	testLookupWantLine(fs, "SetAttr of a size inside a lost chunk", fs.log.takeOnly(testErrorsLostLine), testErrorsLostLine,
		map[string]string{"inode": "300", "reason": "missing", "block": key, "kind": "data"})
	testSetAttrUnchanged(fs, "after a SetAttr of a size inside a lost chunk", 300, before)
	repair()
	attr := testSetAttrDo(fs, "a size, after the repair", testOwner, h, sa)
	testSetAttrTimes(t, "a size, after the repair", attr, 0, time.Minute, time.Minute)
	testReadWant(fs, "after the repair and the cut", h, testReadContent(300)[:100], 0, testChunk)
}

// TestSetAttr_NoLook covers ADR 0069 §6: SetAttr has no look before Enter. So it asks for one permit, that of Enter,
// which internal/bucketfs does not give back.
func TestSetAttr_NoLook(t *testing.T) {
	fs := testOpen(t, testSetAttrStock(t), nil)
	h := fs.handle(300)
	fs.permits.forget()
	testSetAttrDo(fs, "a mode", testOwner, h, vfs.SetAttr{Mode: testSetAttrTo(uint32(0o600))})
	testFetchWantPermits(fs, "a SetAttr", []bool{false}, 0)
}
