package nfs

// Clean-room wire tests for #100, "Any caller with write permission can set a
// file's times to any value", written without reading the implementation, from
// ADR 0031 (docs/adr/0031-only-the-owner-or-root-sets-a-time-the-client-chooses.md)
// section 11, its test surface, sections 2 and 8, and from RFC 1813 section
// 2.5 (time_how, set_atime, set_mtime and sattr3) and section 3.3.2 (SETATTR),
// as ADR 0031 and ADR 0007 section 5 give them.
//
// Covered, with the names ADR 0031 section 11 pins:
//   - H1, TestNFSOnlyTheOwnerOrRootSetsATimeTheClientChooses (sections 2 and
//     8);
//   - H2, TestNFSATimeOutOfRangeIsGarbageArgs (section 8).
//
// They drive the server over a real TCP socket with startServer, as
// integration_test.go does; startServer's root directory is owned by 501:20,
// which is what dial's client sends. Nothing sleeps, polls or runs in
// parallel; each call is bounded by the 10 s deadline rpcClient sets on the
// connection.
//
// A sattr3 that sets times alone is four FALSE booleans, set_mode3, set_uid3,
// set_gid3 and set_size3, then set_atime and set_mtime, each its time_how
// discriminant and, for SET_TO_CLIENT_TIME alone, an nfstime3 of two uint32s,
// seconds and nanoseconds. SETATTR follows the sattr3 with a sattrguard3 whose
// check is FALSE, and SETATTR3resok and SETATTR3resfail each carry one
// wcc_data after the status.

import (
	"fmt"
	"testing"

	"strata/internal/xdr"
)

// The time_how values (RFC 1813 section 2.5), spelled out here rather than
// taken from the implementation. DONT_CHANGE is dontChange.
const stwServerTime uint32 = 1

const stwClientTime uint32 = 2

// stwOutOfRange is a time_how outside the enumeration (ADR 0031 section 8).
const stwOutOfRange uint32 = 3

// The nfsstat3 values these tests expect (RFC 1813 section 2.6).
const stwPerm uint32 = 1

const stwAcces uint32 = 13

const stwNoEnt uint32 = 2

// stwGarbageArgs is RPC accept_stat GARBAGE_ARGS (RFC 5531 section 9).
const stwGarbageArgs uint32 = 4

// stwXID0 is the first xid H2 sends with callRaw. call counts its xids up from
// dial's 1, so it never reaches this one, and no reply can come from the
// duplicate request cache.
const stwXID0 uint32 = 0x31000001

// stwTime is one set_atime or set_mtime: its time_how, and, for
// SET_TO_CLIENT_TIME, the nfstime3's seconds and nanoseconds.
type stwTime struct {
	how  uint32
	sec  uint32
	nsec uint32
}

var stwKeep = stwTime{how: dontChange}

var stwSrv = stwTime{how: stwServerTime}

func stwAt(sec, nsec uint32) stwTime {
	return stwTime{how: stwClientTime, sec: sec, nsec: nsec}
}

// String spells a stwTime for failure messages.
func (s stwTime) String() string {
	switch s.how {
	case dontChange:
		return "DONT_CHANGE"
	case stwServerTime:
		return "SET_TO_SERVER_TIME"
	case stwClientTime:
		return fmt.Sprintf("SET_TO_CLIENT_TIME (%d, %d)", s.sec, s.nsec)
	}
	return fmt.Sprintf("time_how %d", s.how)
}

// stwPutTime encodes one set_atime or set_mtime.
func stwPutTime(w *xdr.Writer, s stwTime) {
	w.Uint32(s.how)
	if s.how == stwClientTime {
		w.Uint32(s.sec)
		w.Uint32(s.nsec)
	}
}

// stwSattrTimes encodes a sattr3 that sets the times alone.
func stwSattrTimes(w *xdr.Writer, atime, mtime stwTime) {
	w.Bool(false) // set_mode3
	w.Bool(false) // set_uid3
	w.Bool(false) // set_gid3
	w.Bool(false) // set_size3
	stwPutTime(w, atime)
	stwPutTime(w, mtime)
}

// stwSetTimes sends c's SETATTR of fh that sets the times alone, with no
// guard, and returns its status. The reply must be the status, one wcc_data
// and nothing after it (ADR 0007 section 5).
func stwSetTimes(t *testing.T, c *rpcClient, fh []byte, atime, mtime stwTime, what string) uint32 {
	t.Helper()
	r := c.call(ProgramNFS, VersionNFS, nmfsProcSetAttr, func(w *xdr.Writer) {
		w.Opaque(fh)
		stwSattrTimes(w, atime, mtime)
		w.Bool(false) // sattrguard3's check
	})
	st := r.Uint32()
	skipWccData(r)
	nmfsWantEnd(t, r, fmt.Sprintf("the reply to %s, status %d, whose SETATTR3resok or SETATTR3resfail is one "+
		"wcc_data", what, st))
	return st
}

// stwGetAttr sends c's GETATTR of fh, which must succeed, and returns the mode
// and the three times it reports: atime, mtime and ctime, seconds and
// nanoseconds each. GETATTR3resok is a bare fattr3, decoded whole, and the
// reply must end there.
func stwGetAttr(t *testing.T, c *rpcClient, fh []byte, what string) (mode uint32, times [6]uint32) {
	t.Helper()
	r := c.call(ProgramNFS, VersionNFS, procGetAttr, func(w *xdr.Writer) { w.Opaque(fh) })
	if st := r.Uint32(); st != nmfsOK {
		t.Fatalf("GETATTR of %s status = %d, want NFS3_OK", what, st)
	}
	r.Uint32() // type
	mode = r.Uint32()
	r.Uint32() // nlink
	r.Uint32() // uid
	r.Uint32() // gid
	r.Uint64() // size
	r.Uint64() // used
	r.Uint32() // rdev, specdata1
	r.Uint32() // rdev, specdata2
	r.Uint64() // fsid
	r.Uint64() // fileid
	for i := range times {
		times[i] = r.Uint32()
	}
	nmfsWantEnd(t, r, fmt.Sprintf("the GETATTR reply for %s, whose GETATTR3resok is one fattr3", what))
	return mode, times
}

// stwWantStatus sends by's SETATTR of fh's times, requires the status want,
// and, if want is not NFS3_OK, requires GETATTR, asked by owner, to report the
// three times as they were before the call.
func stwWantStatus(t *testing.T, owner, by *rpcClient, fh []byte, atime, mtime stwTime, want uint32, who,
	why string) {
	t.Helper()
	what := fmt.Sprintf("%s's SETATTR of f.bin, atime %v and mtime %v", who, atime, mtime)
	_, before := stwGetAttr(t, owner, fh, "f.bin before "+what)
	if st := stwSetTimes(t, by, fh, atime, mtime, what); st != want {
		t.Errorf("%s = status %d, want %d: %s", what, st, want, why)
	}
	if want == nmfsOK {
		return
	}
	if _, after := stwGetAttr(t, owner, fh, "f.bin after "+what); after != before {
		t.Errorf("after %s, GETATTR reports the times %v, want %v, as they were: a refused SETATTR changes nothing "+
			"(ADR 0031 section 2)", what, after, before)
	}
}

// TestNFSOnlyTheOwnerOrRootSetsATimeTheClientChooses is H1 of ADR 0031
// section 11 (sections 2 and 8).
//
// The owner, uid 501, creates f.bin and sets its mode to 0o666; a second
// client sends uid 502, gid 30. Each SETATTR answers the status named with one
// wcc_data and nothing after, and a refused one leaves GETATTR's three times
// as they were:
//   - the second client's SETATTR of both times to the client's (1000, 0) and
//     (2000, 0): 1, NFS3ERR_PERM;
//   - its SETATTR of the atime to the server's and the mtime DONT_CHANGE: 1;
//   - its SETATTR of both to the server's: 0, after which GETATTR reports the
//     atime, the mtime and the ctime equal, seconds and nanoseconds;
//   - the owner sets the mode to 0o644; the second client's SETATTR of both to
//     the server's: 13, NFS3ERR_ACCES;
//   - the owner's SETATTR of both times to (1000, 5) and (2000, 7): 0, and
//     GETATTR reports exactly those.
func TestNFSOnlyTheOwnerOrRootSetsATimeTheClientChooses(t *testing.T) {
	addr, _, _ := startServer(t)
	owner := dial(t, addr)
	root := mountRoot(t, owner)
	fh := nfsCreate(t, owner, root, "f.bin")
	if st := oaSetMode(t, owner, fh, 0o666, "f.bin"); st != nmfsOK {
		t.Fatalf("setup: the owner's SETATTR of f.bin's mode to 0666 = status %d, want NFS3_OK", st)
	}
	other := dial(t, addr)
	other.uid, other.gid = 502, 30
	const who = "uid 502 gid 30"

	stwWantStatus(t, owner, other, fh, stwAt(1000, 0), stwAt(2000, 0), stwPerm, who,
		"NFS3ERR_PERM: only the owner or root may set a time the client chooses, even with write permission by "+
			"the mode (ADR 0031 sections 2 and 8; the issue's case)")
	stwWantStatus(t, owner, other, fh, stwSrv, stwKeep, stwPerm, who,
		"NFS3ERR_PERM: anyone but the owner or root may set the times only by setting both to the server's "+
			"(ADR 0031 section 2, line 2)")
	stwWantStatus(t, owner, other, fh, stwSrv, stwSrv, nmfsOK, who,
		"NFS3_OK: a caller with write permission by the mode may set both times to the server's (ADR 0031 "+
			"section 2, line 4)")
	_, times := stwGetAttr(t, owner, fh, "f.bin after the touch by "+who)
	if times[0] != times[4] || times[1] != times[5] || times[2] != times[4] || times[3] != times[5] {
		t.Errorf("after %s's SETATTR of both times to the server's, GETATTR reports atime (%d, %d), mtime (%d, %d) "+
			"and ctime (%d, %d); want all three equal, seconds and nanoseconds: a time set to the server's is the "+
			"ctime the call gives the object (ADR 0031 sections 1 and 3)", who, times[0], times[1], times[2],
			times[3], times[4], times[5])
	}

	if st := oaSetMode(t, owner, fh, 0o644, "f.bin"); st != nmfsOK {
		t.Fatalf("the owner's SETATTR of f.bin's mode to 0644 = status %d, want NFS3_OK", st)
	}
	stwWantStatus(t, owner, other, fh, stwSrv, stwSrv, stwAcces, who,
		"NFS3ERR_ACCES: a caller without write permission by the mode may not set both times to the server's "+
			"(ADR 0031 section 2, line 5)")

	stwWantStatus(t, owner, owner, fh, stwAt(1000, 5), stwAt(2000, 7), nmfsOK, "the owner",
		"NFS3_OK: the owner may set any time (ADR 0031 section 2, line 1)")
	_, times = stwGetAttr(t, owner, fh, "f.bin after the owner set its times")
	if times[0] != 1000 || times[1] != 5 || times[2] != 2000 || times[3] != 7 {
		t.Errorf("after the owner's SETATTR of the atime to (1000, 5) and the mtime to (2000, 7), GETATTR reports "+
			"atime (%d, %d) and mtime (%d, %d); want exactly those: a client time is set to the nfstime3 sent "+
			"(ADR 0031 sections 1 and 8; RFC 1813 section 2.5)", times[0], times[1], times[2], times[3])
	}
}

// stwWantGarbage requires rec, the whole reply record to a call sent with xid
// xid, to be MSG_ACCEPTED with accept_stat GARBAGE_ARGS and nothing after it:
// the xid, mtype REPLY (1), reply_stat MSG_ACCEPTED (0), the verifier's
// flavor and body, accept_stat 4, and the end (RFC 5531 section 9).
func stwWantGarbage(t *testing.T, rec []byte, xid uint32, what string) {
	t.Helper()
	r := xdr.NewReader(rec)
	if got := r.Uint32(); got != xid {
		t.Fatalf("the reply to %s has xid %d, want %d (RFC 5531 section 9)", what, got, xid)
	}
	if got := r.Uint32(); got != 1 {
		t.Fatalf("the reply to %s has mtype %d, want REPLY (1)", what, got)
	}
	if got := r.Uint32(); got != 0 {
		t.Fatalf("the reply to %s has reply_stat %d, want MSG_ACCEPTED (0)", what, got)
	}
	r.Uint32() // verifier flavor
	r.Opaque() // verifier body
	if got := r.Uint32(); got != stwGarbageArgs {
		t.Errorf("the reply to %s has accept_stat %d, want GARBAGE_ARGS (%d): a time_how outside the enumeration "+
			"cannot be decoded (ADR 0031 section 8; RFC 4506 section 4.3)", what, got, stwGarbageArgs)
		return
	}
	nmfsWantEnd(t, r, fmt.Sprintf("the GARBAGE_ARGS reply to %s, which carries nothing after its accept_stat", what))
}

// TestNFSATimeOutOfRangeIsGarbageArgs is H2 of ADR 0031 section 11 (section
// 8).
//
// The owner creates f.bin. With callRaw, at xids from stwXID0 up: a SETATTR of
// f.bin whose set_atime discriminant is 3, with no data after it, then
// set_mtime DONT_CHANGE and a guard FALSE, gets a reply that is MSG_ACCEPTED
// with accept_stat GARBAGE_ARGS (4) and nothing after it, and GETATTR reports
// the mode and times as before; a MKDIR in the root of m whose sattr3 has the
// same set_atime gets the same reply, and a LOOKUP of m then answers 2,
// NFS3ERR_NOENT. The connection still answers a GETATTR after both.
func TestNFSATimeOutOfRangeIsGarbageArgs(t *testing.T) {
	addr, _, _ := startServer(t)
	c := dial(t, addr)
	root := mountRoot(t, c)
	fh := nfsCreate(t, c, root, "f.bin")
	mode0, times0 := stwGetAttr(t, c, fh, "f.bin before the SETATTR with time_how 3")

	bad := stwTime{how: stwOutOfRange}
	xid := stwXID0
	what := "a SETATTR of f.bin whose set_atime is time_how 3"
	rec := c.callRaw(xid, ProgramNFS, VersionNFS, nmfsProcSetAttr, func(w *xdr.Writer) {
		w.Opaque(fh)
		stwSattrTimes(w, bad, stwKeep)
		w.Bool(false) // sattrguard3's check
	})
	stwWantGarbage(t, rec, xid, what)
	if mode, times := stwGetAttr(t, c, fh, "f.bin after "+what); mode != mode0 || times != times0 {
		t.Errorf("after %s, GETATTR reports mode %#o and times %v, want %#o and %v, as they were: a call answered "+
			"GARBAGE_ARGS reaches no filesystem call (ADR 0031 section 8)", what, mode, times, mode0, times0)
	}

	xid++
	what = `a MKDIR of "m" in the root whose set_atime is time_how 3`
	rec = c.callRaw(xid, ProgramNFS, VersionNFS, procMkdir, func(w *xdr.Writer) {
		w.Opaque(root)
		w.String("m")
		stwSattrTimes(w, bad, stwKeep)
	})
	stwWantGarbage(t, rec, xid, what)
	if st, _ := nmfsLookup(t, c, root, "m"); st != stwNoEnt {
		t.Errorf("after %s, a LOOKUP of \"m\" answers %d, want NFS3ERR_NOENT (%d): a call answered GARBAGE_ARGS "+
			"makes nothing (ADR 0031 section 8)", what, st, stwNoEnt)
	}

	stwGetAttr(t, c, fh, "f.bin, on the same connection, after both calls answered GARBAGE_ARGS")
}
