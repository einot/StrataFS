package nfs

// Clean-room wire tests for issue #6's way out, the option AllowRoot, written
// without reading the implementation, from ADR 0043
// (docs/adr/0043-a-claim-to-be-root-is-squashed-unless-the-operator-allows-it.md)
// section 2 (Option, AllowRoot and NewServer) and section 7 (S3).
//
// They drive a server made by startServerWith (integration_test.go) over a real
// TCP socket, and reuse the helpers root_squash_test.go lists, with rsMkdir and
// rsSetUID from that file. Helpers of this file's own are prefixed ar. Nothing
// here sleeps, polls or runs in parallel.

import "testing"

// arWantMade makes name in dir with a GUARDED CREATE of mode 0o644 asking for
// gid, from c, and requires the reply's attributes and a GETATTR by owner to
// report a regular file of that mode owned by wantUID:wantGID.
func arWantMade(t *testing.T, c *cgClient, owner *rpcClient, dir []byte, name string, gid, wantUID, wantGID uint32) {
	t.Helper()
	what := c.name + "'s GUARDED CREATE of " + name
	want := cgAttr{cgReg, 0o644, wantUID, wantGID}
	rep := cgMake(t, c, procCreate, createGuarded, dir, name, "", 0o644, gid, what)
	if rep.status != nmfsOK || !rep.hasFH || len(rep.fh) == 0 || !rep.hasAttr {
		t.Errorf("%s = status %d, handle %v, attributes %v, want NFS3_OK with both", what, rep.status, rep.hasFH,
			rep.hasAttr)
		return
	}
	if rep.attr != want {
		t.Errorf("%s, asking for gid %d, answered with attributes %s, want %s: AllowRoot(true) honours uid 0 and gid 0 "+
			"(ADR 0043 sections 2 and 7)", what, gid, rep.attr, want)
	}
	if st, a := cgGetAttr(t, owner, rep.fh, name); st != nmfsOK || a != want {
		t.Errorf("after %s, GETATTR = status %d, %s, want NFS3_OK, %s (ADR 0043 sections 2 and 7)", what, st, a, want)
	}
}

// TestNFSAllowRootHonoursRoot covers S3 (ADR 0043 section 7): on a server made
// with AllowRoot(true), a client sending 0:0 is root, and one sending gid 0 is
// in group 0.
func TestNFSAllowRootHonoursRoot(t *testing.T) {
	addr, _, _ := startServerWith(t, AllowRoot(true))
	owner := dial(t, addr)
	root := mountRoot(t, owner)
	priv := rsMkdir(t, owner, root, "priv", 0o700)
	pub := rsMkdir(t, owner, root, "pub", 0o777)
	f := nfsCreate(t, owner, root, "f")

	rootClient := stkClient(t, addr, 0, 0)
	accWantAccess(t, rootClient, priv, "priv, of mode 0o700", 0x3f, 0x1f, "a client sending 0:0",
		"AllowRoot(true) honours uid 0, whom every check lets past (ADR 0043 section 2)")
	arWantMade(t, cgDial(t, addr, 0, 0, []uint32{0}, "a client sending 0:0"), owner, priv, "r", 20, 0, 20)

	if st := rsSetUID(t, rootClient, f, 502, "f"); st != nmfsOK {
		t.Errorf("a client sending 0:0: SETATTR of f's uid from 501 to 502 = status %d, want NFS3_OK: --allow-root is "+
			"the way to change an owner (ADR 0043 section 4)", st)
	}
	want := cgAttr{cgReg, 0o644, 502, 20}
	if st, a := cgGetAttr(t, owner, f, "f"); st != nmfsOK || a != want {
		t.Errorf("after root gave f to uid 502, GETATTR = status %d, %s, want NFS3_OK, %s (ADR 0043 section 4)", st, a,
			want)
	}

	arWantMade(t, cgDial(t, addr, 502, 0, []uint32{0}, "a client sending 502:0"), owner, pub, "g", 0, 502, 0)
}

// TestNFSAllowRootFalseSquashes covers S3 (ADR 0043 section 7): AllowRoot(false)
// is the same as no option.
func TestNFSAllowRootFalseSquashes(t *testing.T) {
	addr, _, _ := startServerWith(t, AllowRoot(false))
	owner := dial(t, addr)
	priv := rsMkdir(t, owner, mountRoot(t, owner), "priv", 0o700)

	accWantAccess(t, stkClient(t, addr, 0, 0), priv, "priv, of mode 0o700", 0x3f, 0x00, "a client sending 0:0",
		"with AllowRoot(false) it acts as nobody (ADR 0043 sections 1 and 2)")
}
