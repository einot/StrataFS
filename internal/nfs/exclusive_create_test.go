package nfs

// Clean-room wire tests for #7, an EXCLUSIVE CREATE that stores the client's
// verifier with the file, written without reading the implementation, from
// ADR 0041 (docs/adr/0041-an-exclusive-create-stores-its-verifier-with-the-file.md)
// section 6 (the NFS layer keeps the verifier; a verifier cut short is
// GARBAGE_ARGS) and section 11 item 13 (on the wire), and RFC 1813 section
// 3.3.8 for CREATE3args and CREATE3res.
//
// Covered: TestNFSExclusiveCreateRetransmittedOnNewConnections (item 13) and
// TestNFSExclusiveCreateShortVerifierIsGarbageArgs (section 6).
//
// Each dial is a new connection, and so a new duplicate request cache
// instance (ADR 0002), so a CREATE repeated on another connection reaches the
// filesystem rather than being answered from the cache. Helpers startServer,
// dial, mountRoot, skipWccData, callRaw and the constants procCreate,
// procSetAttr and createExclusive are in this package's other files.

import (
	"bytes"
	"context"
	"testing"

	"strata/internal/vfs"
	"strata/internal/xdr"
)

var (
	ev7Verf      = [8]byte{0x01, 0x23, 0x45, 0x67, 0x89, 0xab, 0xcd, 0xef}
	ev7OtherVerf = [8]byte{0xfe, 0xdc, 0xba, 0x98, 0x76, 0x54, 0x32, 0x10}
)

// ev7Fattr3 is the part of a fattr3 these tests read.
type ev7Fattr3 struct {
	Type, Mode, NLink, UID, GID uint32
	Size, FileID                uint64
}

// ev7ReadFattr decodes a fattr3 (RFC 1813 section 2.6).
func ev7ReadFattr(r *xdr.Reader) ev7Fattr3 {
	var a ev7Fattr3
	a.Type = r.Uint32()
	a.Mode = r.Uint32()
	a.NLink = r.Uint32()
	a.UID = r.Uint32()
	a.GID = r.Uint32()
	a.Size = r.Uint64()
	r.Uint64() // used
	r.Uint32() // rdev major
	r.Uint32() // rdev minor
	r.Uint64() // fsid
	a.FileID = r.Uint64()
	for i := 0; i < 6; i++ {
		r.Uint32() // atime, mtime, ctime
	}
	return a
}

// ev7CreateReply is a decoded CREATE3res.
type ev7CreateReply struct {
	status  uint32
	fh      []byte
	attr    ev7Fattr3
	hasAttr bool
}

// ev7CreateExcl sends a CREATE of name in dir with createhow3 EXCLUSIVE and
// verifier v on c, and decodes the reply.
func ev7CreateExcl(t *testing.T, c *rpcClient, dir []byte, name string, v [8]byte) ev7CreateReply {
	t.Helper()
	r := c.call(ProgramNFS, VersionNFS, procCreate, func(w *xdr.Writer) {
		w.Opaque(dir)
		w.String(name)
		w.Uint32(createExclusive)
		w.Fixed(v[:])
	})
	var out ev7CreateReply
	out.status = r.Uint32()
	if out.status == uint32(vfs.OK) {
		if r.Bool() {
			out.fh = r.Opaque()
		}
		if r.Bool() {
			out.attr = ev7ReadFattr(r)
			out.hasAttr = true
		}
	}
	skipWccData(r)
	if err := r.Err(); err != nil {
		t.Fatalf("decoding the CREATE3res for %q: %v", name, err)
	}
	return out
}

// ev7AcceptStat checks a reply record's envelope up to accept_stat and returns
// it, without requiring SUCCESS.
func ev7AcceptStat(t *testing.T, rec []byte, wantXID uint32) uint32 {
	t.Helper()
	r := xdr.NewReader(rec)
	if got := r.Uint32(); got != wantXID {
		t.Fatalf("reply xid = %d, want %d", got, wantXID)
	}
	if got := r.Uint32(); got != 1 {
		t.Fatalf("reply mtype = %d, want REPLY", got)
	}
	if got := r.Uint32(); got != 0 {
		t.Fatalf("reply_stat = %d, want MSG_ACCEPTED", got)
	}
	r.Uint32() // verifier flavor
	r.Opaque() // verifier body
	st := r.Uint32()
	if err := r.Err(); err != nil {
		t.Fatalf("decoding the reply envelope: %v", err)
	}
	return st
}

// TestNFSExclusiveCreateRetransmittedOnNewConnections is ADR 0041 section 11
// item 13 (section 6; #7's done-when 1 to 3): an EXCLUSIVE CREATE repeated on
// a new connection with the same verifier gets NFS3_OK and the same handle;
// with another verifier, NFS3ERR_EXIST; and after a SETATTR of the mode, the
// first verifier gets NFS3ERR_EXIST too.
func TestNFSExclusiveCreateRetransmittedOnNewConnections(t *testing.T) {
	const name = "excl.txt"
	where := "ADR 0041 section 11 item 13, section 6"
	addr, _, fs := startServer(t)

	c1 := dial(t, addr)
	root := mountRoot(t, c1)
	first := ev7CreateExcl(t, c1, root, name, ev7Verf)
	if first.status != uint32(vfs.OK) {
		t.Fatalf("CREATE EXCLUSIVE on connection 1 = status %d, want NFS3_OK (%s)", first.status, where)
	}
	if len(first.fh) == 0 {
		t.Fatalf("CREATE EXCLUSIVE on connection 1 returned no handle (%s)", where)
	}
	if !first.hasAttr {
		t.Fatalf("CREATE EXCLUSIVE on connection 1 returned no attributes (%s)", where)
	}
	if first.attr.Type != uint32(vfs.TypeReg) || first.attr.Mode&0o7777 != 0o644 || first.attr.Size != 0 {
		t.Errorf("CREATE EXCLUSIVE attributes: type %d mode %o size %d, want a regular file, mode 0644, size 0 "+
			"(ADR 0041 section 5; %s)", first.attr.Type, first.attr.Mode, first.attr.Size, where)
	}
	lh, _, err := fs.Lookup(context.Background(), vfs.Caller{UID: 501, GID: 20}, fs.Root(), name)
	if err != nil {
		t.Fatalf("Lookup(%s) on the filesystem after the CREATE = %v (%s)", name, err, where)
	}
	if !bytes.Equal(lh, first.fh) {
		t.Errorf("the filesystem's handle for %s = %x, want the CREATE's %x (%s)", name, lh, first.fh, where)
	}

	// The same CREATE on a second connection, under another xid: a
	// retransmission the duplicate request cache cannot answer.
	c2 := dial(t, addr)
	c2.xid = 1000
	again := ev7CreateExcl(t, c2, root, name, ev7Verf)
	if again.status != uint32(vfs.OK) {
		t.Fatalf("the same CREATE EXCLUSIVE on connection 2 = status %d, want NFS3_OK: the stored verifier "+
			"matches (%s)", again.status, where)
	}
	if !bytes.Equal(again.fh, first.fh) {
		t.Errorf("the same CREATE EXCLUSIVE on connection 2 returned handle %x, want the first's %x (%s)",
			again.fh, first.fh, where)
	}
	if !again.hasAttr {
		t.Errorf("the same CREATE EXCLUSIVE on connection 2 returned no attributes (%s)", where)
	} else if again.attr.FileID != first.attr.FileID {
		t.Errorf("the same CREATE EXCLUSIVE on connection 2 returned fileid %d, want the first's %d (%s)",
			again.attr.FileID, first.attr.FileID, where)
	}

	other := ev7CreateExcl(t, c2, root, name, ev7OtherVerf)
	if other.status != uint32(vfs.ErrExist) {
		t.Errorf("CREATE EXCLUSIVE with another verifier on connection 2 = status %d, want NFS3ERR_EXIST (%d) "+
			"(%s)", other.status, uint32(vfs.ErrExist), where)
	}

	// SETATTR of the mode clears the verifier (ADR 0041 section 3).
	r := c1.call(ProgramNFS, VersionNFS, procSetAttr, func(w *xdr.Writer) {
		w.Opaque(first.fh)
		w.Bool(true) // mode
		w.Uint32(0o600)
		w.Bool(false) // uid
		w.Bool(false) // gid
		w.Bool(false) // size
		w.Uint32(0)   // atime DONT_CHANGE
		w.Uint32(0)   // mtime DONT_CHANGE
		w.Bool(false) // no guard
	})
	if st := r.Uint32(); st != uint32(vfs.OK) {
		t.Fatalf("SETATTR mode 0600 = status %d, want NFS3_OK (%s)", st, where)
	}
	skipWccData(r)
	if err := r.Err(); err != nil {
		t.Fatalf("decoding the SETATTR reply: %v", err)
	}

	c3 := dial(t, addr)
	c3.xid = 2000
	after := ev7CreateExcl(t, c3, root, name, ev7Verf)
	if after.status != uint32(vfs.ErrExist) {
		t.Errorf("CREATE EXCLUSIVE with the first verifier on connection 3, after a SETATTR, = status %d, want "+
			"NFS3ERR_EXIST (%d): the SETATTR cleared the verifier (ADR 0041 section 3; %s)", after.status,
			uint32(vfs.ErrExist), where)
	}
}

// TestNFSExclusiveCreateShortVerifierIsGarbageArgs is ADR 0041 section 6: an
// EXCLUSIVE CREATE whose arguments end four bytes into the eight-byte
// verifier is GARBAGE_ARGS (accept_stat 4), and makes nothing.
func TestNFSExclusiveCreateShortVerifierIsGarbageArgs(t *testing.T) {
	const name = "short.txt"
	where := "ADR 0041 section 6, a verifier the arguments cut short"
	addr, _, fs := startServer(t)
	c := dial(t, addr)
	root := mountRoot(t, c)
	xid := c.xid + 500
	rec := c.callRaw(xid, ProgramNFS, VersionNFS, procCreate, func(w *xdr.Writer) {
		w.Opaque(root)
		w.String(name)
		w.Uint32(createExclusive)
		w.Fixed([]byte{0x01, 0x23, 0x45, 0x67})
	})
	if st := ev7AcceptStat(t, rec, xid); st != 4 {
		t.Errorf("accept_stat = %d, want GARBAGE_ARGS (4) (%s)", st, where)
	}
	_, _, err := fs.Lookup(context.Background(), vfs.Caller{UID: 501, GID: 20}, fs.Root(), name)
	if err != vfs.ErrNoEnt {
		t.Errorf("Lookup(%s) after the refused CREATE = %v, want ErrNoEnt: nothing was made (%s)", name, err, where)
	}
}
