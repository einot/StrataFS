package nfs

// Clean-room wire tests for issue #6, "Any local user can mount and claim uid
// 0", written without reading the implementation, from ADR 0043
// (docs/adr/0043-a-claim-to-be-root-is-squashed-unless-the-operator-allows-it.md)
// section 1 (what is squashed), section 2 (where), section 4 (what changes for
// a single user) and section 7 (S2).
//
// They drive a server made with no option, over a real TCP socket, and reuse
// startServer, dial, mountRoot, nfsCreate, skipPostOpAttr and skipWccData
// (integration_test.go); cgDial, cgMake, cgAttr, cgReg and cgGetAttr
// (create_group_test.go); stkClient, stkMkdir, stkUnlink, stkPerm and stkAcces
// (sticky_test.go); accAccess and accWantAccess (access_test.go); nmfsWrite,
// nmfsLookup, nmfsGetSize, nmfsWantEnd, nmfsOK and nmfsProcSetAttr
// (max_file_size_test.go); and oaSetMode (owner_access_test.go). Helpers of
// this file's own are prefixed rs. It names nothing the code lacks before ADR
// 0043, so that it builds there and carries the red run.
//
// startServer's root directory is owned by 501:20, which is what dial's client
// sends, with mode 0o755. Nothing here sleeps, polls or runs in parallel; each
// client is its own connection.

import (
	"bytes"
	"context"
	"fmt"
	"testing"

	"strata/internal/vfs"
	"strata/internal/xdr"
)

// The procedure numbers of FSSTAT, FSINFO and PATHCONF (RFC 1813 sections
// 3.3.18 to 3.3.20), spelled out rather than taken from the implementation.
const rsProcFSStat uint32 = 18

const rsProcFSInfo uint32 = 19

const rsProcPathConf uint32 = 20

// rsMkdir makes name in dir with mode, as c, which must succeed, and returns
// its handle.
func rsMkdir(t *testing.T, c *rpcClient, dir []byte, name string, mode uint32) []byte {
	t.Helper()
	st, fh := stkMkdir(t, c, dir, name, mode)
	if st != nmfsOK || fh == nil {
		t.Fatalf("setup: the owner's MKDIR of %s with mode %#o = status %d, handle %v, want NFS3_OK with a handle",
			name, mode, st, fh != nil)
	}
	return fh
}

// rsSetUID sends a SETATTR of fh that sets the uid alone, with no guard, and
// returns its status. The reply is the status and one wcc_data.
func rsSetUID(t *testing.T, c *rpcClient, fh []byte, uid uint32, what string) uint32 {
	t.Helper()
	r := c.call(ProgramNFS, VersionNFS, nmfsProcSetAttr, func(w *xdr.Writer) {
		w.Opaque(fh)
		w.Bool(false)
		w.Bool(true)
		w.Uint32(uid)
		w.Bool(false)
		w.Bool(false)
		w.Uint32(dontChange)
		w.Uint32(dontChange)
		w.Bool(false)
	})
	st := r.Uint32()
	skipWccData(r)
	nmfsWantEnd(t, r, fmt.Sprintf("the reply to a SETATTR of %s's uid to %d, status %d", what, uid, st))
	return st
}

// rsRead sends a READ of fh's first 4096 bytes, and returns its status and the
// data. The reply is the status and a post_op_attr, and for NFS3_OK a count,
// eof and the data (RFC 1813 section 3.3.6).
func rsRead(t *testing.T, c *rpcClient, fh []byte, what string) (uint32, []byte) {
	t.Helper()
	r := c.call(ProgramNFS, VersionNFS, procRead, func(w *xdr.Writer) {
		w.Opaque(fh)
		w.Uint64(0)
		w.Uint32(4096)
	})
	st := r.Uint32()
	skipPostOpAttr(r)
	var data []byte
	if st == nmfsOK {
		r.Uint32() // count
		r.Bool()   // eof
		data = r.Opaque()
	}
	nmfsWantEnd(t, r, fmt.Sprintf("the reply to a READ of %s, status %d", what, st))
	return st, data
}

// TestNFSAClaimToBeRootMakesObjectsAsNobody covers S2 (ADR 0043 section 1)
// through CREATE: with the squash on, no call makes an object that uid 0 or gid
// 0 owns; a squashed root keeps its other groups; and an ordinary caller is
// unaffected. A group asked for is applied only for a member of it (ADR 0028),
// and that is judged after the squash.
func TestNFSAClaimToBeRootMakesObjectsAsNobody(t *testing.T) {
	addr, _, _ := startServer(t)
	owner := dial(t, addr)
	pub := rsMkdir(t, owner, mountRoot(t, owner), "pub", 0o777)

	for i, tc := range []struct {
		uid, gid uint32
		gids     []uint32
		ask      uint32
		wantUID  uint32
		wantGID  uint32
	}{
		{0, 0, []uint32{0}, 20, 65534, 65534},
		{0, 0, []uint32{0}, 0, 65534, 65534},
		{0, 0, []uint32{0, 20}, 20, 65534, 20},
		{0, 20, []uint32{20}, 20, 65534, 20},
		{502, 0, []uint32{0}, 0, 502, 65534},
		{502, 30, []uint32{30, 0, 40}, 0, 502, 30},
		{502, 30, []uint32{30, 0, 40}, 40, 502, 40},
		{501, 20, []uint32{20}, 20, 501, 20},
	} {
		c := cgDial(t, addr, tc.uid, tc.gid, tc.gids,
			fmt.Sprintf("the client sending uid %d, gid %d and the gids %v", tc.uid, tc.gid, tc.gids))
		name := fmt.Sprintf("f%d", i)
		what := fmt.Sprintf("%s's GUARDED CREATE of pub/%s with gid %d", c.name, name, tc.ask)
		want := cgAttr{cgReg, 0o644, tc.wantUID, tc.wantGID}

		rep := cgMake(t, c, procCreate, createGuarded, pub, name, "", 0o644, tc.ask, what)
		if rep.status != nmfsOK || !rep.hasFH || len(rep.fh) == 0 || !rep.hasAttr {
			t.Errorf("%s = status %d, handle %v, attributes %v, want NFS3_OK with both: pub's mode 0o777 is open to "+
				"nobody too (ADR 0043 section 4)", what, rep.status, rep.hasFH, rep.hasAttr)
			continue
		}
		if rep.attr != want {
			t.Errorf("%s answered with attributes %s, want %s: each id of 0 in a claim acts as 65534, and every other "+
				"id as sent (ADR 0043 section 1)", what, rep.attr, want)
		}
		if st, a := cgGetAttr(t, owner, rep.fh, "pub/"+name); st != nmfsOK || a != want {
			t.Errorf("after %s, GETATTR = status %d, %s, want NFS3_OK, %s (ADR 0043 section 1)", what, st, a, want)
		}
	}
}

// TestNFSAClaimToBeRootPassesNoPermissionCheck covers S2 (ADR 0043 sections 1
// and 2) through ACCESS, LOOKUP, READ, WRITE and SETATTR: a client sending 0:0
// gets what the mode gives others, and changes nothing it does not own.
func TestNFSAClaimToBeRootPassesNoPermissionCheck(t *testing.T) {
	addr, _, _ := startServer(t)
	owner := dial(t, addr)
	root := mountRoot(t, owner)

	priv := rsMkdir(t, owner, root, "priv", 0o700)
	f := nfsCreate(t, owner, root, "f")
	secret := []byte("the owner's bytes")
	if rep := nmfsWrite(t, owner, f, 0, secret); rep.status != nmfsOK || int(rep.count) != len(secret) {
		t.Fatalf("setup: the owner's WRITE of %d bytes to f = status %d, count %d, want NFS3_OK and all of them",
			len(secret), rep.status, rep.count)
	}
	if st := oaSetMode(t, owner, f, 0o600, "f"); st != nmfsOK {
		t.Fatalf("setup: the owner's SETATTR of f's mode to 0o600 = status %d, want NFS3_OK", st)
	}
	want := cgAttr{cgReg, 0o600, 501, 20}
	if st, a := cgGetAttr(t, owner, f, "f"); st != nmfsOK || a != want {
		t.Fatalf("setup: GETATTR of f = status %d, %s, want NFS3_OK, %s", st, a, want)
	}

	claim := stkClient(t, addr, 0, 0)
	const who = "a client sending 0:0"
	const why = "it acts as nobody, whom the mode judges as other (ADR 0043 sections 1 and 2)"
	accWantAccess(t, claim, priv, "priv, of mode 0o700", 0x3f, 0x00, who, why)
	accWantAccess(t, claim, root, "the root directory, of mode 0o755", 0x3f, 0x03, who, why)

	if st, _ := nmfsLookup(t, claim, priv, "nope"); st != stkAcces {
		t.Errorf("%s: LOOKUP of a missing name in priv, of mode 0o700, = status %d, want %d, NFS3ERR_ACCES: %s", who,
			st, stkAcces, why)
	}
	if st, data := rsRead(t, claim, f, "f"); st != stkAcces {
		t.Errorf("%s: READ of f, of mode 0o600, = status %d, %q, want %d, NFS3ERR_ACCES: %s", who, st, data, stkAcces,
			why)
	}
	if rep := nmfsWrite(t, claim, f, 0, []byte("overwritten, and made longer")); rep.status != stkAcces {
		t.Errorf("%s: WRITE of f, of mode 0o600, = status %d, want %d, NFS3ERR_ACCES: %s", who, rep.status, stkAcces,
			why)
	}
	if st := oaSetMode(t, claim, f, 0o666, "f"); st != stkPerm {
		t.Errorf("%s: SETATTR of the mode of f, which 501 owns, = status %d, want %d, NFS3ERR_PERM: %s", who, st,
			stkPerm, why)
	}
	if st := rsSetUID(t, claim, f, 502, "f"); st != stkPerm {
		t.Errorf("%s: SETATTR of f's uid to 502 = status %d, want %d, NFS3ERR_PERM: nobody can change a file's owner "+
			"(ADR 0043 section 4)", who, st, stkPerm)
	}

	if st, a := cgGetAttr(t, owner, f, "f"); st != nmfsOK || a != want {
		t.Errorf("after the refused calls, GETATTR of f = status %d, %s, want NFS3_OK, %s: a refused call changes "+
			"nothing", st, a, want)
	}
	if size := nmfsGetSize(t, owner, f, "f"); size != uint64(len(secret)) {
		t.Errorf("after the refused calls, f's size = %d, want %d: a refused call changes nothing", size, len(secret))
	}
}

// TestNFSWhatRootOwnsAnswersToNoClaim covers S2 (ADR 0043 section 4, "Files
// root owns"): on files that uid 0 and gid 0 own, made here through the
// filesystem itself, a claim of uid 0 is not the owner and one of gid 0 is not
// a member, while the owner of the directory they are in can still remove them.
func TestNFSWhatRootOwnsAnswersToNoClaim(t *testing.T) {
	addr, _, fs := startServer(t)
	ctx := context.Background()
	owner := dial(t, addr)
	root := mountRoot(t, owner)

	mk := func(name string, m uint32) []byte {
		t.Helper()
		h, _, err := fs.Create(ctx, vfs.Caller{}, fs.Root(), name, vfs.SetAttr{Mode: &m}, true)
		if err != nil {
			t.Fatalf("setup: the filesystem's Create of %s as root: %v", name, err)
		}
		want := cgAttr{cgReg, m, 0, 0}
		if st, a := cgGetAttr(t, owner, h, name); st != nmfsOK || a != want {
			t.Fatalf("setup: GETATTR of %s = status %d, %s, want NFS3_OK, %s: uid 0 is still root to the filesystem (ADR "+
				"0043 section 2)", name, st, a, want)
		}
		return h
	}
	rf := mk("rf", 0o600)
	gf := mk("gf", 0o060)

	claim := stkClient(t, addr, 0, 0)
	if st := oaSetMode(t, claim, rf, 0o666, "rf"); st != stkPerm {
		t.Errorf("a client sending 0:0: SETATTR of the mode of rf, which uid 0 owns, = status %d, want %d, "+
			"NFS3ERR_PERM: nobody can change its mode (ADR 0043 section 4)", st, stkPerm)
	}
	if rep := nmfsWrite(t, claim, rf, 0, []byte("x")); rep.status != stkAcces {
		t.Errorf("a client sending 0:0: WRITE of rf, which uid 0 owns with mode 0o600, = status %d, want %d, "+
			"NFS3ERR_ACCES: it is open only as its mode allows others (ADR 0043 section 4)", rep.status, stkAcces)
	}

	member := stkClient(t, addr, 502, 0)
	if st, _ := rsRead(t, member, gf, "gf"); st != stkAcces {
		t.Errorf("a client sending uid 502, gid 0 and the gids [0]: READ of gf, which is 0:0 with mode 0o060, = status "+
			"%d, want %d, NFS3ERR_ACCES: gid 0 is squashed for every caller (ADR 0043 section 1)", st, stkAcces)
	}

	if st := stkUnlink(t, owner, procRemove, root, "rf", "501:20's REMOVE of rf"); st != nmfsOK {
		t.Errorf("501:20's REMOVE of rf, root's file in 501's directory, = status %d, want NFS3_OK: the owner of the "+
			"directory can still remove it (ADR 0043 section 4)", st)
	}
}

// TestNFSAClaimToBeRootCanStillMount covers S2 (ADR 0043 section 4, "Mounting
// still works"): under a root directory of mode 0o700 a client sending 0:0
// mounts, and GETATTR, FSINFO, PATHCONF and FSSTAT answer it, while ACCESS
// grants it nothing and LOOKUP is refused.
func TestNFSAClaimToBeRootCanStillMount(t *testing.T) {
	addr, _, _ := startServer(t)
	owner := dial(t, addr)
	ownersRoot := mountRoot(t, owner)
	if st := oaSetMode(t, owner, ownersRoot, 0o700, "the root directory"); st != nmfsOK {
		t.Fatalf("setup: the owner's SETATTR of the root directory's mode to 0o700 = status %d, want NFS3_OK", st)
	}

	claim := stkClient(t, addr, 0, 0)
	root := mountRoot(t, claim)
	if !bytes.Equal(root, ownersRoot) {
		t.Errorf("MNT from a client sending 0:0 returned the handle %x, want the root directory's, %x: MNT checks no "+
			"identity (ADR 0043 section 2)", root, ownersRoot)
	}

	want := cgAttr{cgDir, 0o700, 501, 20}
	if st, a := cgGetAttr(t, claim, root, "the root directory"); st != nmfsOK || a != want {
		t.Errorf("a client sending 0:0: GETATTR of the root directory = status %d, %s, want NFS3_OK, %s (ADR 0043 "+
			"section 4)", st, a, want)
	}
	// Each reply is the status, a post_op_attr and, for NFS3_OK, a body whose
	// length in 32-bit words is given here (RFC 1813 sections 3.3.18 to 3.3.20).
	for _, p := range []struct {
		name  string
		proc  uint32
		words int
	}{
		{"FSINFO", rsProcFSInfo, 12},
		{"PATHCONF", rsProcPathConf, 6},
		{"FSSTAT", rsProcFSStat, 13},
	} {
		r := claim.call(ProgramNFS, VersionNFS, p.proc, func(w *xdr.Writer) { w.Opaque(root) })
		st := r.Uint32()
		skipPostOpAttr(r)
		if st != nmfsOK {
			t.Errorf("a client sending 0:0: %s of the root directory, of mode 0o700, = status %d, want NFS3_OK: it "+
				"checks no caller (ADR 0043 section 4)", p.name, st)
			continue
		}
		for i := 0; i < p.words; i++ {
			r.Uint32()
		}
		nmfsWantEnd(t, r, "the reply to "+p.name)
	}

	accWantAccess(t, claim, root, "the root directory, of mode 0o700", 0x3f, 0x00, "a client sending 0:0",
		"ACCESS never fails for lack of permission, it grants fewer bits (ADR 0043 section 4)")
	if st, _ := nmfsLookup(t, claim, root, "nope"); st != stkAcces {
		t.Errorf("a client sending 0:0: LOOKUP of a missing name in the root directory, of mode 0o700, = status %d, "+
			"want %d, NFS3ERR_ACCES: it acts as nobody (ADR 0043 section 1)", st, stkAcces)
	}
}
