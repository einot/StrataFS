package nfs

// Clean-room wire tests for what a client gets from a mount that takes no
// changes, written without reading the implementation, from ADR 0068 §9 ("A
// store that does not answer, and a mount that lost its bucket"), ADR 0069 §3
// and §6, and internal/vfs/vfs.go. They cover:
//
//   - TestNFSReadOnlyMount: a mount that is read-only refuses each change with
//     NFS3ERR_ROFS, 30, answers reads, and writes nothing to its bucket;
//   - TestNFSBucketTakenByAnotherWriter: a mount whose bucket another writer has
//     changed learns of it at its next point. From then on a change gets
//     NFS3ERR_ROFS and a COMMIT NFS3ERR_IO, and reads go on, with the changes
//     that were not stored.
//
// They drive the server over a real TCP socket with serveTestFilesystem, and
// reuse createTestFilesystem, openTestFilesystem, dial, mountRoot, nfsCreate and
// skipWccData (integration_test.go); nmfsWrite, nmfsCreate, nmfsLookup,
// nmfsWantEnd and their constants (max_file_size_test.go); oaSetMode and
// oaGetAttr (owner_access_test.go); stkMkdir, stkUnlink and stkRename
// (sticky_test.go); and rsRead (root_squash_test.go). Helpers of this file's own
// are prefixed mref.
//
// The root directory is owned by 501:20, which is what dial's client sends.
// Nothing here sleeps, polls or runs in parallel. Each call is bounded by the
// 10 s deadline rpcClient.call sets.

import (
	"bytes"
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"

	"strata/internal/bucketfs"
	"strata/internal/vfs"
	"strata/internal/xdr"
)

// The nfsstat3 values these tests expect beside nmfsOK and nmfsNoEnt (RFC 1813
// §2.6).
const (
	mrefIO   uint32 = 5
	mrefROFS uint32 = 30
)

// mrefOwner is the owner of the root directory.
var mrefOwner = vfs.Caller{UID: 501, GID: 20}

// mrefClose closes f, which must succeed.
func mrefClose(t *testing.T, f *bucketfs.FS, what string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := f.Close(ctx); err != nil {
		t.Errorf("closing %s = %v, want nil", what, err)
	}
}

// mrefObjects returns the bytes of each object in the local bucket at dir, by
// its path below dir.
func mrefObjects(t *testing.T, dir string) map[string][]byte {
	t.Helper()
	objects := map[string][]byte{}
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		key, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		objects[key], err = os.ReadFile(path)
		return err
	})
	if err != nil {
		t.Fatalf("reading the objects of the bucket: %v", err)
	}
	return objects
}

// mrefWantSameObjects requires the bucket at dir to hold the objects of before,
// with the same bytes, and no other.
func mrefWantSameObjects(t *testing.T, dir string, before map[string][]byte, when string) {
	t.Helper()
	after := mrefObjects(t, dir)
	for key, want := range before {
		if got, ok := after[key]; !ok {
			t.Errorf("%s, the object %s is gone from the bucket: a read-only mount writes nothing", when, key)
		} else if !bytes.Equal(got, want) {
			t.Errorf("%s, the object %s has other bytes than before: a read-only mount writes nothing", when, key)
		}
	}
	for key := range after {
		if _, ok := before[key]; !ok {
			t.Errorf("%s, the bucket has the new object %s: a read-only mount writes nothing", when, key)
		}
	}
}

// mrefCommit sends a COMMIT of the whole of fh and returns its status. The reply
// is the status and one wcc_data, and for NFS3_OK the write verifier (RFC 1813
// §3.3.21).
func mrefCommit(t *testing.T, c *rpcClient, fh []byte, what string) uint32 {
	t.Helper()
	r := c.call(ProgramNFS, VersionNFS, procCommit, func(w *xdr.Writer) {
		w.Opaque(fh)
		w.Uint64(0)
		w.Uint32(0)
	})
	st := r.Uint32()
	skipWccData(r)
	if st == nmfsOK {
		r.Fixed(8)
	}
	nmfsWantEnd(t, r, "the reply to "+what)
	return st
}

// TestNFSReadOnlyMount: a writable mount makes f.txt and is closed. Then the
// bucket is served read-only. CREATE, MKDIR, WRITE, SETATTR of the mode, REMOVE
// and RENAME each answer NFS3ERR_ROFS, since a mount that takes no changes
// refuses a call before it looks at anything else (ADR 0069 §6, "The order of
// refusals"; internal/vfs). LOOKUP, GETATTR and READ answer NFS3_OK with what
// the first mount wrote. Afterwards, also after the mount is closed, each object
// of the bucket has the bytes that it had before.
func TestNFSReadOnlyMount(t *testing.T) {
	bucketDir, st := createTestFilesystem(t)
	ctx := context.Background()
	content := bytes.Repeat([]byte("content that a writable mount stored. "), 50)

	writable := openTestFilesystem(t, st, nil)
	made, _, err := writable.Create(ctx, mrefOwner, writable.Root(), "f.txt", vfs.SetAttr{}, true)
	if err != nil {
		t.Fatalf("setup: Create of f.txt: %v", err)
	}
	if n, _, err := writable.Write(ctx, mrefOwner, made, 0, content, vfs.Unstable); err != nil || int(n) != len(content) {
		t.Fatalf("setup: Write of %d bytes to f.txt = (%d, %v), want all of them and nil", len(content), n, err)
	}
	mrefClose(t, writable, "the writable mount")
	if t.Failed() {
		t.FailNow()
	}

	before := mrefObjects(t, bucketDir)
	readOnly := openTestFilesystem(t, st, func(o *bucketfs.Options) { o.ReadOnly = true })
	// This cleanup runs after those of serveTestFilesystem, so after Close.
	t.Cleanup(func() { mrefWantSameObjects(t, bucketDir, before, "after the read-only mount was closed") })
	addr := serveTestFilesystem(t, readOnly, false)
	c := dial(t, addr)
	root := mountRoot(t, c)

	wantFile := func(when string) []byte {
		t.Helper()
		lst, fh := nmfsLookup(t, c, root, "f.txt")
		if lst != nmfsOK {
			t.Fatalf("%s, LOOKUP of f.txt status = %d, want NFS3_OK: a read-only mount answers reads", when, lst)
		}
		if !bytes.Equal(fh, made) {
			t.Errorf("%s, LOOKUP of f.txt returned the handle %x, want %x, that of its creation: a handle names its "+
				"object after a restart too (internal/vfs, Handle)", when, fh, made)
		}
		if mode, size := oaGetAttr(t, c, fh, "f.txt "+when); mode != 0o644 || size != uint64(len(content)) {
			t.Errorf("%s, GETATTR of f.txt = mode %#o, size %d, want mode 0o644, size %d", when, mode, size, len(content))
		}
		if rst, data := rsRead(t, c, fh, "f.txt "+when); rst != nmfsOK || !bytes.Equal(data, content) {
			t.Errorf("%s, READ of f.txt = status %d with %d bytes, want NFS3_OK with the %d bytes that were written",
				when, rst, len(data), len(content))
		}
		return fh
	}
	fh := wantFile("before the refused calls")

	mkdirStatus, _ := stkMkdir(t, c, root, "d", 0o755)
	for _, r := range []struct {
		what string
		st   uint32
	}{
		{"a GUARDED CREATE of new.txt", nmfsCreate(t, c, root, "new.txt", nmfsGuarded, 0).status},
		{"a MKDIR of d", mkdirStatus},
		{"a WRITE of 1 byte at 0 to f.txt", nmfsWrite(t, c, fh, 0, []byte("x")).status},
		{"a SETATTR of f.txt's mode to 0o600", oaSetMode(t, c, fh, 0o600, "f.txt")},
		{"a REMOVE of f.txt", stkUnlink(t, c, procRemove, root, "f.txt", "a REMOVE of f.txt")},
		{"a RENAME of f.txt to g.txt", stkRename(t, c, root, "f.txt", root, "g.txt", "a RENAME of f.txt to g.txt")},
	} {
		if r.st != mrefROFS {
			t.Errorf("%s on a read-only mount = status %d, want %d, NFS3ERR_ROFS (ADR 0069 §6)", r.what, r.st, mrefROFS)
		}
	}

	wantFile("after the refused calls")
	for _, name := range []string{"new.txt", "d", "g.txt"} {
		if lst, _ := nmfsLookup(t, c, root, name); lst != nmfsNoEnt {
			t.Errorf("after the refused calls, LOOKUP of %s = status %d, want %d, NFS3ERR_NOENT: a refused call makes "+
				"no name", name, lst, nmfsNoEnt)
		}
	}
	mrefWantSameObjects(t, bucketDir, before, "after the refused calls")
}

// TestNFSBucketTakenByAnotherWriter pins ADR 0068 §9 on the wire. A mount is
// served, and makes f.txt. A second writable mount of the same bucket then makes
// a file, which is stored when Create returns (§6). The served mount answers an
// UNSTABLE WRITE from memory, since nothing has looked at the bucket yet. The
// COMMIT after it needs a point, whose swap finds the other writer (§5): the
// mount becomes Diverged. Its COMMITs get NFS3ERR_IO, a change NFS3ERR_ROFS and
// not NFS3ERR_STALE, and reads show the bytes that were never stored. Because of
// those, closing the mount must give an error.
func TestNFSBucketTakenByAnotherWriter(t *testing.T) {
	_, st := createTestFilesystem(t)
	served := openTestFilesystem(t, st, nil)
	addr := serveTestFilesystem(t, served, true)
	c := dial(t, addr)
	root := mountRoot(t, c)
	fh := nfsCreate(t, c, root, "f.txt")

	other := openTestFilesystem(t, st, nil)
	t.Cleanup(func() { mrefClose(t, other, "the second writable mount") })
	if _, _, err := other.Create(context.Background(), mrefOwner, other.Root(), "from-other.txt", vfs.SetAttr{}, true); err != nil {
		t.Fatalf("setup: the second mount's Create of from-other.txt: %v", err)
	}

	first := []byte("bytes that no point can store any more")
	if rep := nmfsWrite(t, c, fh, 0, first); rep.status != nmfsOK || int(rep.count) != len(first) {
		t.Fatalf("the UNSTABLE WRITE after the other writer's change = status %d, count %d, want NFS3_OK with count %d: "+
			"it is answered from memory (ADR 0068 §6)", rep.status, rep.count, len(first))
	}
	if got := mrefCommit(t, c, fh, "the first COMMIT"); got != mrefIO {
		t.Errorf("the COMMIT whose point finds the other writer = status %d, want %d, NFS3ERR_IO (ADR 0068 §9)", got,
			mrefIO)
	}

	const why = "a change that is not made yet gets NFS3ERR_ROFS in a mount that lost its bucket, and not " +
		"NFS3ERR_STALE, 70, after which a client drops an object that is still readable (ADR 0068 §9)"
	if rep := nmfsWrite(t, c, fh, 0, []byte("the second WRITE")); rep.status != mrefROFS {
		t.Errorf("the WRITE after the failed COMMIT = status %d, want %d: %s", rep.status, mrefROFS, why)
	}
	if rep := nmfsCreate(t, c, root, "late.txt", nmfsGuarded, 0); rep.status != mrefROFS {
		t.Errorf("the CREATE after the failed COMMIT = status %d, want %d: %s", rep.status, mrefROFS, why)
	}
	if got := mrefCommit(t, c, fh, "the second COMMIT"); got != mrefIO {
		t.Errorf("the second COMMIT = status %d, want %d, NFS3ERR_IO: every COMMIT gets it in such a mount (ADR 0068 "+
			"§9)", got, mrefIO)
	}

	const reads = "reads go on, and show the changes that were not stored (ADR 0068 §9)"
	if _, size := oaGetAttr(t, c, fh, "f.txt in the mount that lost its bucket"); size != uint64(len(first)) {
		t.Errorf("GETATTR of f.txt in the mount that lost its bucket = size %d, want %d: %s", size, len(first), reads)
	}
	if rst, data := rsRead(t, c, fh, "f.txt in the mount that lost its bucket"); rst != nmfsOK || !bytes.Equal(data, first) {
		t.Errorf("READ of f.txt in the mount that lost its bucket = status %d, %q, want NFS3_OK, %q: %s", rst, data,
			first, reads)
	}
}
