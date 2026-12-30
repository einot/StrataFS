package nfs

// Clean-room wire test for ADR 0077, "A create that opens an existing file is
// judged as that open"
// (docs/adr/0077-a-create-that-opens-an-existing-file-is-judged-as-that-open.md),
// written from §1, §2 and §6, and from ADR 0007 §5 (the encodings of sattr3,
// fattr3, SETATTR, CREATE and their replies), without reading the
// implementation. It began as A10 of ADR 0025 §6. ADR 0077 §2 changed the rule
// for the CREATE, and ADR 0025 §1 still holds for the owner's WRITE.
//
// The path: a client that takes a name to be absent opens it by sending an
// UNCHECKED CREATE, and asks no ACCESS first. If the name is that of a regular
// file, Create judges the caller by the mode of the file, as an open would. A
// CREATE with another size than the file has needs write permission, also from
// the owner. For the size that the file has, the owner needs none, since the
// call can be the one that made the file, sent again (ADR 0077 §2). The owner's
// WRITE then lands whatever the mode (ADR 0025 §1).
//
// It drives the server over a real TCP socket with startServer, as
// max_file_size_test.go does: no sleeps, no COMMIT, and no ACCESS anywhere,
// since the absence of ACCESS is the path under test. startServer's root
// directory is owned by 501:20, which is what dial's client sends.

import (
	"bytes"
	"fmt"
	"testing"

	"strata/internal/xdr"
)

// oaSetMode sends a SETATTR of fh that sets the mode alone, with no guard, and
// returns its status. The sattr3 is set_mode3 TRUE with mode, set_uid3,
// set_gid3 and set_size3 FALSE, and both times DONT_CHANGE; the sattrguard3's
// check is FALSE. SETATTR3resok and SETATTR3resfail each carry one wcc_data,
// which it decodes, and the reply must end there (ADR 0007 §5).
func oaSetMode(t *testing.T, c *rpcClient, fh []byte, mode uint32, what string) uint32 {
	t.Helper()
	r := c.call(ProgramNFS, VersionNFS, nmfsProcSetAttr, func(w *xdr.Writer) {
		w.Opaque(fh)
		w.Bool(true)
		w.Uint32(mode)
		w.Bool(false)
		w.Bool(false)
		w.Bool(false)
		w.Uint32(dontChange)
		w.Uint32(dontChange)
		w.Bool(false)
	})
	st := r.Uint32()
	skipWccData(r)
	nmfsWantEnd(t, r, fmt.Sprintf("the reply to a SETATTR of %s's mode to %#o, status %d, whose "+
		"SETATTR3resok or SETATTR3resfail is one wcc_data", what, mode, st))
	return st
}

// oaGetAttr sends a GETATTR of fh, which must succeed, and returns the mode and
// the size it reports. GETATTR3resok is a bare fattr3, which begins type, mode,
// nlink, uid and gid as uint32s and then size as a uint64; the whole of it is
// decoded, and the reply must end there (ADR 0007 §5).
func oaGetAttr(t *testing.T, c *rpcClient, fh []byte, what string) (mode uint32, size uint64) {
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
	size = r.Uint64()
	r.Uint64() // used
	r.Uint32() // rdev, specdata1
	r.Uint32() // rdev, specdata2
	r.Uint64() // fsid
	r.Uint64() // fileid
	for i := 0; i < 6; i++ {
		r.Uint32() // atime, mtime and ctime, seconds and nanoseconds each
	}
	nmfsWantEnd(t, r, fmt.Sprintf("the GETATTR reply for %s, whose GETATTR3resok is one fattr3", what))
	return mode, size
}

// TestNFSUncheckedCreateWithASizeIsJudgedByTheFilesMode pins ADR 0077 §2 and §6
// on the wire. The owner, uid 501, creates ro.bin with a GUARDED CREATE, writes
// 100 bytes to it, and with SETATTR sets its mode to 0o444 and the root
// directory's to 0o777, so that the setup does not rest on the override and
// another caller may add a name in the root. Then:
//
//   - a client sending uid 502 and gid 30 sends an UNCHECKED CREATE of ro.bin
//     with size 0. It answers NFS3ERR_ACCES, 13, and GETATTR still reports size
//     100 and mode 0o444;
//   - the owner sends the same CREATE. It answers NFS3ERR_ACCES too, and
//     GETATTR reports the same;
//   - the owner sends it with size 100, the size that the file has. It answers
//     NFS3_OK, with the handle of the first CREATE and attributes whose size is
//     100;
//   - the owner's WRITE of 10 other bytes at 0 to that handle answers NFS3_OK
//     with count 10, GETATTR reports size 100 and mode 0o444, and the owner's
//     READ returns those 10 bytes and then the 90 old ones.
//
// No call the test makes is an ACCESS, which is the path.
func TestNFSUncheckedCreateWithASizeIsJudgedByTheFilesMode(t *testing.T) {
	addr, _, _ := startServer(t)
	c := dial(t, addr)
	root := mountRoot(t, c)

	// Setup, as the owner: none of it rests on the override.
	fh := nfsCreate(t, c, root, "ro.bin")
	data := bytes.Repeat([]byte{0xa5}, 100)
	if rep := nmfsWrite(t, c, fh, 0, data); rep.status != nmfsOK || rep.count != 100 {
		t.Fatalf("setup: the owner's WRITE of 100 bytes at 0 to ro.bin, of mode 0o644, = status %d, "+
			"count %d, want NFS3_OK with count 100", rep.status, rep.count)
	}
	if st := oaSetMode(t, c, fh, 0o444, "ro.bin"); st != nmfsOK {
		t.Fatalf("setup: the owner's SETATTR of ro.bin's mode to 0o444 status = %d, want NFS3_OK", st)
	}
	if st := oaSetMode(t, c, root, 0o777, "the root"); st != nmfsOK {
		t.Fatalf("setup: the owner's SETATTR of the root's mode to 0o777 status = %d, want NFS3_OK", st)
	}
	if mode, _ := oaGetAttr(t, c, root, "the root after the setup"); mode != 0o777 {
		t.Fatalf("setup: GETATTR of the root = mode %#o, want 0o777, so that another caller may add "+
			"a name in it", mode)
	}
	if mode, size := oaGetAttr(t, c, fh, "ro.bin after the setup"); mode != 0o444 || size != 100 {
		t.Fatalf("setup: GETATTR of ro.bin = mode %#o, size %d, want mode 0o444, size 100", mode, size)
	}

	// Another caller, whom the mode denies write.
	c2 := dial(t, addr)
	c2.uid, c2.gid = 502, 30
	if rep := nmfsCreate(t, c2, root, "other.bin", nmfsGuarded, 0); rep.status != nmfsOK {
		t.Fatalf("setup: a GUARDED CREATE of the fresh name other.bin in the root, of mode 0o777, by "+
			"502:30 status = %d, want NFS3_OK: without it, 502's UNCHECKED CREATE of ro.bin could "+
			"be refused at the directory and never reach the size", rep.status)
	}
	if rep := nmfsCreate(t, c2, root, "ro.bin", nmfsUnchecked, 0); rep.status != stkAcces {
		t.Errorf("an UNCHECKED CREATE of ro.bin, of mode 0o444 and 100 bytes, with size 0 by 502:30 status = %d, "+
			"want NFS3ERR_ACCES, %d: another size than the file has needs write permission by its mode (ADR "+
			"0077 §2, line 7, and §6)", rep.status, stkAcces)
	}
	if mode, size := oaGetAttr(t, c, fh, "ro.bin after 502's CREATE"); mode != 0o444 || size != 100 {
		t.Errorf("after an UNCHECKED CREATE of ro.bin with size 0 by 502:30, neither its owner nor in "+
			"its group, GETATTR of ro.bin = mode %#o, size %d, want mode 0o444, size 100: a refusal "+
			"changes nothing (ADR 0077 §3)", mode, size)
	}

	// The owner, whom the mode denies write too: another size is refused.
	if rep := nmfsCreate(t, c, root, "ro.bin", nmfsUnchecked, 0); rep.status != stkAcces {
		t.Errorf("the owner's UNCHECKED CREATE of its existing ro.bin, of mode 0o444 and 100 bytes, with size 0 "+
			"status = %d, want NFS3ERR_ACCES, %d: the owner needs write permission by the mode for another "+
			"size than the file has (ADR 0077 §2, lines 4 and 7, and §6)", rep.status, stkAcces)
	}
	if mode, size := oaGetAttr(t, c, fh, "ro.bin after its owner's refused CREATE"); mode != 0o444 || size != 100 {
		t.Errorf("after its owner's UNCHECKED CREATE of ro.bin with size 0, GETATTR of ro.bin = mode %#o, "+
			"size %d, want mode 0o444, size 100: a refusal changes nothing (ADR 0077 §3)", mode, size)
	}

	// The owner, with the size that the file has.
	rep := nmfsCreate(t, c, root, "ro.bin", nmfsUnchecked, 100)
	if rep.status != nmfsOK {
		t.Errorf("the owner's UNCHECKED CREATE of its existing ro.bin, of mode 0o444, with size 100, the size "+
			"that it has, status = %d, want NFS3_OK: the call can be the one that made the file, sent again "+
			"(ADR 0077 §2, line 4)", rep.status)
	} else {
		if !bytes.Equal(rep.fh, fh) {
			t.Errorf("the owner's UNCHECKED CREATE of its existing ro.bin with size 100 returned the handle %x, "+
				"want that of the first CREATE, %x: it opens the file that is there (ADR 0077 §3, §6)", rep.fh, fh)
		}
		if !rep.hasAttr || rep.size != 100 {
			t.Errorf("the owner's UNCHECKED CREATE of its existing ro.bin with size 100: obj_attributes present "+
				"%v, size %d, want attributes with size 100 (ADR 0077 §6)", rep.hasAttr, rep.size)
		}
	}

	// The owner's WRITE through the same handle, as the descriptor a client
	// holds after the creating open would send it. Its bytes differ from those
	// that the file has, so that a WRITE without effect shows in the READ below.
	fresh := []byte("new bytes!")
	wrep := nmfsWrite(t, c, fh, 0, fresh)
	if wrep.status != nmfsOK || wrep.count != 10 {
		t.Errorf("the owner's WRITE of 10 bytes at 0 to ro.bin, of mode 0o444, = status %d, count %d, "+
			"want NFS3_OK with count 10: the owner of a regular file may write it whatever its mode "+
			"(ADR 0025 §1; ADR 0077 §2)", wrep.status, wrep.count)
	}
	if mode, size := oaGetAttr(t, c, fh, "ro.bin after its owner's WRITE"); mode != 0o444 || size != 100 {
		t.Errorf("after its owner's WRITE of 10 bytes at 0, GETATTR of ro.bin = mode %#o, size %d, "+
			"want mode 0o444, size 100: the bytes are inside the file, which no CREATE has cut", mode, size)
	}
	want := append(bytes.Clone(fresh), data[len(fresh):]...)
	if st, got := rsRead(t, c, fh, "ro.bin after its owner's WRITE"); st != nmfsOK || !bytes.Equal(got, want) {
		t.Errorf("after its owner's WRITE of %q at 0, the owner's READ of ro.bin = status %d, %q, want NFS3_OK, %q: "+
			"the 10 bytes written and then the 90 old ones, since a WRITE answered NFS3_OK has taken effect and no "+
			"CREATE has cut the file (ADR 0025 §1; ADR 0077 §2, §3)", fresh, st, got, want)
	}
}
