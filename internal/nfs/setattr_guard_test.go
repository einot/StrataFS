package nfs

// Clean-room wire tests for #99, "A guarded SETATTR checks its guard outside
// the filesystem's lock", written without reading the implementation, from ADR
// 0030 (docs/adr/0030-a-guarded-setattr-compares-its-guard-where-it-applies-the-change.md)
// section 11, its test surface, with sections 3 and 6; from RFC 1813 section
// 3.3.2's SETATTR3args (the sattr3, then sattrguard3: check, and when it is
// TRUE obj_ctime, an nfstime3 of seconds then nanoseconds); and from ADR 0007
// section 5's encodings of sattr3, fattr3 and SETATTR's replies.
//
// Covered, with the names ADR 0030 section 11 pins:
//   - W1, TestNFSGuardedSetAttr (section 6): a guard that does not match is
//     answered NFS3ERR_NOT_SYNC, 10002, with one wcc_data and nothing after,
//     and preserves the attributes; one that matches is applied;
//   - W2, TestNFSGuardedSetAttrAnswersEveryOtherRefusalFirst (sections 3 and
//     6): a guard that does not match is answered 10002 only when nothing else
//     refuses the call.
//
// They drive the server over a real TCP socket with startServer, as
// max_file_size_test.go and owner_access_test.go do: no sleeps and no COMMIT.
// startServer's root directory is owned by 501:20, which is what dial's client
// sends. Each call is bounded by the 10 s deadline rpcClient.call sets.

import (
	"fmt"
	"testing"

	"strata/internal/xdr"
)

// The nfsstat3 values these tests expect beside nmfsOK and nmfsFBig (RFC 1813
// section 2.6, as ADR 0030 section 11 gives them).
const (
	sgwPerm    uint32 = 1
	sgwAcces   uint32 = 13
	sgwIsDir   uint32 = 21
	sgwNotSync uint32 = 10002
)

// sgwMode encodes a sattr3 that sets the mode alone, as oaSetMode does:
// set_mode3 TRUE with mode, set_uid3, set_gid3 and set_size3 FALSE, and both
// times DONT_CHANGE.
func sgwMode(mode uint32) func(w *xdr.Writer) {
	return func(w *xdr.Writer) {
		w.Bool(true)
		w.Uint32(mode)
		w.Bool(false)
		w.Bool(false)
		w.Bool(false)
		w.Uint32(dontChange)
		w.Uint32(dontChange)
	}
}

// sgwSize encodes a sattr3 that sets the size alone, as nmfsSattrSize does.
func sgwSize(size uint64) func(w *xdr.Writer) {
	return func(w *xdr.Writer) { nmfsSattrSize(w, size) }
}

// sgwSetAttr sends a SETATTR of fh with the sattr3 that sattr encodes and a
// guard: sattrguard3's check TRUE, then obj_ctime as two uint32s, seconds and
// nanoseconds (RFC 1813 section 3.3.2). It returns the status. SETATTR3resok
// and SETATTR3resfail each carry one wcc_data, which it decodes, and the reply
// must end there (ADR 0030 section 6; ADR 0007 section 5).
func sgwSetAttr(t *testing.T, c *rpcClient, fh []byte, sattr func(w *xdr.Writer), sec, nsec uint32,
	what string) uint32 {
	t.Helper()
	r := c.call(ProgramNFS, VersionNFS, nmfsProcSetAttr, func(w *xdr.Writer) {
		w.Opaque(fh)
		sattr(w)
		w.Bool(true)
		w.Uint32(sec)
		w.Uint32(nsec)
	})
	st := r.Uint32()
	skipWccData(r)
	nmfsWantEnd(t, r, fmt.Sprintf("the reply to %s, status %d, whose SETATTR3resok or SETATTR3resfail is one "+
		"wcc_data", what, st))
	return st
}

// sgwAttr is what sgwGetAttr decodes of a GETATTR reply.
type sgwAttr struct {
	mode       uint32
	size       uint64
	csec, cnse uint32
}

// sgwGetAttr sends a GETATTR of fh, which must succeed, and returns the mode,
// the size and the ctime it reports. GETATTR3resok is a bare fattr3, whose last
// two uint32s are its ctime, seconds and nanoseconds; the whole of it is
// decoded, and the reply must end there (ADR 0007 section 5).
func sgwGetAttr(t *testing.T, c *rpcClient, fh []byte, what string) sgwAttr {
	t.Helper()
	r := c.call(ProgramNFS, VersionNFS, procGetAttr, func(w *xdr.Writer) { w.Opaque(fh) })
	if st := r.Uint32(); st != nmfsOK {
		t.Fatalf("GETATTR of %s status = %d, want NFS3_OK", what, st)
	}
	var a sgwAttr
	r.Uint32() // type
	a.mode = r.Uint32()
	r.Uint32() // nlink
	r.Uint32() // uid
	r.Uint32() // gid
	a.size = r.Uint64()
	r.Uint64() // used
	r.Uint32() // rdev, specdata1
	r.Uint32() // rdev, specdata2
	r.Uint64() // fsid
	r.Uint64() // fileid
	for i := 0; i < 4; i++ {
		r.Uint32() // atime and mtime, seconds and nanoseconds each
	}
	a.csec = r.Uint32()
	a.cnse = r.Uint32()
	nmfsWantEnd(t, r, fmt.Sprintf("the GETATTR reply for %s, whose GETATTR3resok is one fattr3", what))
	return a
}

// TestNFSGuardedSetAttr is W1 of ADR 0030 section 11 (section 6).
//
// The owner creates f.bin, of mode 0o644, and reads its ctime (s, ns). A
// SETATTR of its mode to 0o600 with the guard (s-1, ns) answers 10002 with one
// wcc_data and nothing after, and GETATTR still reports mode 0o644 and ctime
// (s, ns). The same SETATTR with the guard (s, ns) answers NFS3_OK, and GETATTR
// reports mode 0o600.
func TestNFSGuardedSetAttr(t *testing.T) {
	addr, _, _ := startServer(t)
	c := dial(t, addr)
	root := mountRoot(t, c)
	fh := nfsCreate(t, c, root, "f.bin")

	a0 := sgwGetAttr(t, c, fh, "f.bin after its CREATE")
	if a0.mode != 0o644 {
		t.Fatalf("setup: GETATTR of f.bin = mode %#o, want 0o644, as its CREATE set it", a0.mode)
	}
	s, ns := a0.csec, a0.cnse

	what := fmt.Sprintf("a SETATTR of f.bin's mode to 0o600 with the guard (%d, %d), one second before its "+
		"ctime (%d, %d)", s-1, ns, s, ns)
	if st := sgwSetAttr(t, c, fh, sgwMode(0o600), s-1, ns, what); st != sgwNotSync {
		t.Errorf("%s status = %d, want NFS3ERR_NOT_SYNC, %d: the guard is not the object's ctime (ADR 0030 "+
			"section 6; RFC 1813 section 3.3.2)", what, st, sgwNotSync)
	}
	if a := sgwGetAttr(t, c, fh, "f.bin after "+what); a.mode != 0o644 || a.csec != s || a.cnse != ns {
		t.Errorf("after %s, GETATTR of f.bin = mode %#o, ctime (%d, %d); want mode 0o644 and ctime (%d, %d): a "+
			"guard that does not match preserves the object's attributes (ADR 0030 section 5; RFC 1813 section "+
			"3.3.2)", what, a.mode, a.csec, a.cnse, s, ns)
	}

	what = fmt.Sprintf("a SETATTR of f.bin's mode to 0o600 with the guard (%d, %d), its ctime", s, ns)
	if st := sgwSetAttr(t, c, fh, sgwMode(0o600), s, ns, what); st != nmfsOK {
		t.Errorf("%s status = %d, want NFS3_OK: the guard is the ctime GETATTR reported, which a client echoes "+
			"(ADR 0030 section 6)", what, st)
	}
	if a := sgwGetAttr(t, c, fh, "f.bin after "+what); a.mode != 0o600 {
		t.Errorf("after %s, GETATTR of f.bin = mode %#o, want 0o600 (ADR 0030 section 6)", what, a.mode)
	}
}

// TestNFSGuardedSetAttrAnswersEveryOtherRefusalFirst is W2 of ADR 0030 section
// 11 (sections 3 and 6).
//
// With f.bin, of mode 0o644 and 100 bytes written by the owner, each SETATTR
// below carries the guard (1, 0), which matches no object the test makes, and
// answers the status named with one wcc_data and nothing after, and GETATTR of
// its object then reports the mode and size it reported before:
//   - from a client sending 502:30, the mode 0o600 of f.bin: NFS3ERR_PERM, 1;
//   - from that client, the size 0 of f.bin: NFS3ERR_ACCES, 13;
//   - from the owner, the size nmfsMax + 1 of f.bin: NFS3ERR_FBIG, 27;
//   - from the owner, the size 0 of the root directory: NFS3ERR_ISDIR, 21;
//   - and, for contrast, from the owner, the size 0 of f.bin:
//     NFS3ERR_NOT_SYNC, 10002, with f.bin still 100 bytes.
func TestNFSGuardedSetAttrAnswersEveryOtherRefusalFirst(t *testing.T) {
	addr, _, _ := startServer(t)
	c := dial(t, addr)
	root := mountRoot(t, c)
	fh := nfsCreate(t, c, root, "f.bin")
	if rep := nmfsWrite(t, c, fh, 0, make([]byte, 100)); rep.status != nmfsOK || rep.count != 100 {
		t.Fatalf("setup: the owner's WRITE of 100 bytes at 0 to f.bin = status %d, count %d, want NFS3_OK with "+
			"count 100", rep.status, rep.count)
	}
	if a := sgwGetAttr(t, c, fh, "f.bin after the setup"); a.mode != 0o644 || a.size != 100 {
		t.Fatalf("setup: GETATTR of f.bin = mode %#o, size %d, want mode 0o644, size 100", a.mode, a.size)
	}

	other := dial(t, addr)
	other.uid, other.gid = 502, 30

	cases := []struct {
		who    string
		c      *rpcClient
		target string
		fh     []byte
		sattr  func(w *xdr.Writer)
		desc   string
		want   uint32
		wname  string
		why    string
	}{
		{"502:30", other, "f.bin", fh, sgwMode(0o600), "mode 0o600", sgwPerm, "NFS3ERR_PERM",
			"only root or the owner may set the mode, and the policy refuses before the guard is compared"},
		{"502:30", other, "f.bin", fh, sgwSize(0), "size 0", sgwAcces, "NFS3ERR_ACCES",
			"a caller without write permission may not set the size, and the policy refuses before the guard"},
		{"the owner", c, "f.bin", fh, sgwSize(nmfsMax + 1), "size nmfsMax + 1", nmfsFBig, "NFS3ERR_FBIG",
			"a size above MaxFileSize is refused before the handle, the policy and the guard"},
		{"the owner", c, "the root directory", root, sgwSize(0), "size 0", sgwIsDir, "NFS3ERR_ISDIR",
			"a directory takes no size, which is refused before the guard"},
		{"the owner", c, "f.bin", fh, sgwSize(0), "size 0", sgwNotSync, "NFS3ERR_NOT_SYNC",
			"nothing else refuses the call, so the guard that does not match is the refusal"},
	}
	for _, tc := range cases {
		what := fmt.Sprintf("%s's SETATTR of %s's %s with the guard (1, 0)", tc.who, tc.target, tc.desc)
		before := sgwGetAttr(t, c, tc.fh, tc.target+" before "+what)
		if st := sgwSetAttr(t, tc.c, tc.fh, tc.sattr, 1, 0, what); st != tc.want {
			t.Errorf("%s status = %d, want %s, %d: %s (ADR 0030 sections 3 and 6)", what, st, tc.wname, tc.want,
				tc.why)
		}
		after := sgwGetAttr(t, c, tc.fh, tc.target+" after "+what)
		if after.mode != before.mode || after.size != before.size {
			t.Errorf("after %s, GETATTR of %s = mode %#o, size %d; want mode %#o, size %d, as before: a refused "+
				"SETATTR preserves the object's attributes (ADR 0030 section 5)", what, tc.target, after.mode,
				after.size, before.mode, before.size)
		}
	}
	if a := sgwGetAttr(t, c, fh, "f.bin after every SETATTR"); a.size != 100 {
		t.Errorf("after every SETATTR, GETATTR of f.bin = size %d, want 100: none of them was applied (ADR 0030 "+
			"sections 3 and 5)", a.size)
	}
}
