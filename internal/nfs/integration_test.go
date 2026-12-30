package nfs

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"strata/internal/bucketfs"
	"strata/internal/store"
	"strata/internal/sunrpc"
	"strata/internal/vfs"
	"strata/internal/volume"
	"strata/internal/xdr"
)

// rpcClient is a minimal ONC RPC client used to drive the server over a real
// TCP connection, so these tests exercise the actual wire encoding rather than
// calling the handlers directly.
type rpcClient struct {
	t    *testing.T
	conn net.Conn
	xid  uint32
	uid  uint32
	gid  uint32
}

func dial(t *testing.T, addr string) *rpcClient {
	t.Helper()
	conn, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	t.Cleanup(func() { conn.Close() })
	return &rpcClient{t: t, conn: conn, xid: 1, uid: 501, gid: 20}
}

// call sends one RPC and returns a reader positioned at the reply body.
func (c *rpcClient) call(prog, vers, proc uint32, args func(*xdr.Writer)) *xdr.Reader {
	c.t.Helper()
	c.xid++

	w := xdr.NewWriter()
	w.Uint32(c.xid)
	w.Uint32(0) // CALL
	w.Uint32(2) // RPC version
	w.Uint32(prog)
	w.Uint32(vers)
	w.Uint32(proc)

	// AUTH_SYS credentials.
	cred := xdr.NewWriter()
	cred.Uint32(0) // stamp
	cred.String("test-client")
	cred.Uint32(c.uid)
	cred.Uint32(c.gid)
	cred.Uint32(1)
	cred.Uint32(c.gid)
	w.Uint32(1) // AUTH_SYS
	w.Opaque(cred.Bytes())

	w.Uint32(0) // verifier flavor AUTH_NONE
	w.Uint32(0) // verifier length

	if args != nil {
		args(w)
	}

	body := w.Bytes()
	var hdr [4]byte
	binary.BigEndian.PutUint32(hdr[:], uint32(len(body))|0x80000000)
	c.conn.SetDeadline(time.Now().Add(10 * time.Second))
	if _, err := c.conn.Write(append(hdr[:], body...)); err != nil {
		c.t.Fatalf("write call: %v", err)
	}

	reply := c.readRecord()
	r := xdr.NewReader(reply)
	if got := r.Uint32(); got != c.xid {
		c.t.Fatalf("reply xid = %d, want %d", got, c.xid)
	}
	if got := r.Uint32(); got != 1 {
		c.t.Fatalf("reply mtype = %d, want REPLY", got)
	}
	if got := r.Uint32(); got != 0 {
		c.t.Fatalf("reply rejected, reply_stat = %d", got)
	}
	r.Uint32() // verifier flavor
	r.Opaque() // verifier body
	if got := r.Uint32(); got != 0 {
		c.t.Fatalf("accept_stat = %d (not SUCCESS) for prog %d proc %d", got, prog, proc)
	}
	return r
}

func (c *rpcClient) readRecord() []byte {
	c.t.Helper()
	var out []byte
	for {
		var hdr [4]byte
		if _, err := io.ReadFull(c.conn, hdr[:]); err != nil {
			c.t.Fatalf("read record header: %v", err)
		}
		h := binary.BigEndian.Uint32(hdr[:])
		n := int(h & 0x7fffffff)
		frag := make([]byte, n)
		if _, err := io.ReadFull(c.conn, frag); err != nil {
			c.t.Fatalf("read record body: %v", err)
		}
		out = append(out, frag...)
		if h&0x80000000 != 0 {
			return out
		}
	}
}

// startServer brings up the full stack on a random loopback port, with an NFS
// server made with no option.
func startServer(t *testing.T) (addr string, bucketDir string, fs *bucketfs.FS) {
	t.Helper()
	return startServerWith(t)
}

// startServerWith is startServer with an NFS server made with opts.
func startServerWith(t *testing.T, opts ...Option) (addr string, bucketDir string, fs *bucketfs.FS) {
	t.Helper()
	bucketDir, st := createTestFilesystem(t)
	fs = openTestFilesystem(t, st, nil)
	return serveTestFilesystem(t, fs, false, opts...), bucketDir, fs
}

// createTestFilesystem creates a filesystem in a new local bucket under the
// test's t.TempDir(). It is not encrypted, its largest chunk is 8192 bytes, and
// 501:20 owns its root directory. It returns the directory of the bucket.
func createTestFilesystem(t *testing.T) (bucketDir string, st *store.Local) {
	t.Helper()
	bucketDir = filepath.Join(t.TempDir(), "bucket")
	st, err := store.NewLocal(bucketDir)
	if err != nil {
		t.Fatalf("setup: store.NewLocal: %v", err)
	}
	ctx := context.Background()
	creation, err := volume.JudgeCreation(ctx, volume.CreateOptions{
		Objects:  st,
		MaxChunk: 8192,
		UID:      501,
		GID:      20,
	}, nil)
	if err != nil {
		t.Fatalf("setup: volume.JudgeCreation: %v", err)
	}
	if _, err := creation.Run(ctx, nil); err != nil {
		t.Fatalf("setup: creating the filesystem: %v", err)
	}
	return bucketDir, st
}

// openTestFilesystem opens the filesystem in st, writable unless set, which may
// be nil, changes the options. The caller closes it, or gives it to
// serveTestFilesystem, which does.
func openTestFilesystem(t *testing.T, st *store.Local, set func(o *bucketfs.Options)) *bucketfs.FS {
	t.Helper()
	o := bucketfs.Options{
		Objects:  st,
		MaxDirty: 64 << 20,
		Interval: time.Hour, // nothing is stored in these tests but by a call or by Close
		Log:      slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	if set != nil {
		set(&o)
	}
	fs, err := bucketfs.Open(context.Background(), o)
	if err != nil {
		t.Fatalf("setup: bucketfs.Open: %v", err)
	}
	return fs
}

// serveTestFilesystem serves fs on a random loopback port, with an NFS server
// made with opts, and returns the address. When the test ends, it shuts the
// server down and only then closes fs, as ADR 0033 §3 orders the two. Close must
// succeed, unless wantCloseErr is set: then it must fail.
func serveTestFilesystem(t *testing.T, fs *bucketfs.FS, wantCloseErr bool, opts ...Option) (addr string) {
	t.Helper()
	// Cleanups run last in, first out, so this one runs after the server's.
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		err := fs.Close(ctx)
		if wantCloseErr && err == nil {
			t.Error("closing the served filesystem = nil, want an error: it has a change that was never stored")
		}
		if !wantCloseErr && err != nil {
			t.Errorf("closing the served filesystem = %v, want nil", err)
		}
	})

	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	rpc := sunrpc.NewServer(log)
	rpc.Register(ProgramNFS, VersionNFS, NewServer(fs, fs.WriteVerf(), log, opts...))
	rpc.Register(ProgramMount, VersionMount, NewMountServer(fs, "/", log))

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("setup: listen: %v", err)
	}
	serveCtx, cancelServe := context.WithCancel(context.Background())
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := rpc.Shutdown(ctx); err != nil {
			t.Logf("shutting the server down: %v", err)
		}
		cancelServe()
		ln.Close()
	})
	go rpc.Serve(serveCtx, ln)

	return ln.Addr().String()
}

// mountRoot performs a MOUNT MNT and returns the root file handle.
func mountRoot(t *testing.T, c *rpcClient) []byte {
	t.Helper()
	r := c.call(ProgramMount, VersionMount, mountProcMnt, func(w *xdr.Writer) {
		w.String("/")
	})
	if st := r.Uint32(); st != mnt3OK {
		t.Fatalf("MNT status = %d", st)
	}
	fh := r.Opaque()
	nflavors := r.Uint32()
	if nflavors == 0 {
		t.Error("server advertised no auth flavors")
	}
	for i := uint32(0); i < nflavors; i++ {
		r.Uint32()
	}
	if r.Err() != nil {
		t.Fatalf("decoding MNT reply: %v", r.Err())
	}
	if len(fh) == 0 || len(fh) > maxHandleLen {
		t.Fatalf("root handle has bad length %d", len(fh))
	}
	return fh
}

// skipPostOpAttr consumes a post_op_attr.
func skipPostOpAttr(r *xdr.Reader) {
	if r.Bool() {
		skipFattr(r)
	}
}

func skipFattr(r *xdr.Reader) {
	for i := 0; i < 5; i++ {
		r.Uint32() // type, mode, nlink, uid, gid
	}
	r.Uint64() // size
	r.Uint64() // used
	r.Uint32() // rdev major
	r.Uint32() // rdev minor
	r.Uint64() // fsid
	r.Uint64() // fileid
	for i := 0; i < 6; i++ {
		r.Uint32() // atime, mtime, ctime (sec+nsec each)
	}
}

func skipWccData(r *xdr.Reader) {
	if r.Bool() {
		r.Uint64() // size
		r.Uint32()
		r.Uint32() // mtime
		r.Uint32()
		r.Uint32() // ctime
	}
	skipPostOpAttr(r)
}

// nfsCreate issues a CREATE and returns the new file's handle.
func nfsCreate(t *testing.T, c *rpcClient, dir []byte, name string) []byte {
	t.Helper()
	r := c.call(ProgramNFS, VersionNFS, procCreate, func(w *xdr.Writer) {
		w.Opaque(dir)
		w.String(name)
		w.Uint32(createGuarded)
		// sattr3: set mode only.
		w.Bool(true)
		w.Uint32(0o644)
		w.Bool(false) // uid
		w.Bool(false) // gid
		w.Bool(false) // size
		w.Uint32(dontChange)
		w.Uint32(dontChange)
	})
	if st := r.Uint32(); st != uint32(vfs.OK) {
		t.Fatalf("CREATE %s status = %d", name, st)
	}
	var fh []byte
	if r.Bool() {
		fh = r.Opaque()
	} else {
		t.Fatalf("CREATE returned no handle")
	}
	skipPostOpAttr(r)
	skipWccData(r)
	if r.Err() != nil {
		t.Fatalf("decoding CREATE reply: %v", r.Err())
	}
	return fh
}

// TestNFSEndToEnd drives a full create/write/commit/read cycle over the real
// protocol and then verifies the bytes landed in the bucket.
func TestNFSEndToEnd(t *testing.T) {
	addr, bucketDir, _ := startServer(t)
	c := dial(t, addr)

	// MOUNT NULL must succeed before anything else.
	c.call(ProgramMount, VersionMount, mountProcNull, nil)
	root := mountRoot(t, c)

	// GETATTR on the root should report a directory.
	r := c.call(ProgramNFS, VersionNFS, procGetAttr, func(w *xdr.Writer) { w.Opaque(root) })
	if st := r.Uint32(); st != uint32(vfs.OK) {
		t.Fatalf("GETATTR status = %d", st)
	}
	if ftype := r.Uint32(); ftype != uint32(vfs.TypeDir) {
		t.Errorf("root type = %d, want directory", ftype)
	}

	// FSINFO is what a client uses to size its transfers.
	r = c.call(ProgramNFS, VersionNFS, procFSInfo, func(w *xdr.Writer) { w.Opaque(root) })
	if st := r.Uint32(); st != uint32(vfs.OK) {
		t.Fatalf("FSINFO status = %d", st)
	}
	skipPostOpAttr(r)
	rtmax := r.Uint32()
	if rtmax == 0 {
		t.Error("FSINFO advertises rtmax of 0")
	}

	// Create, write across a chunk boundary, then commit.
	fh := nfsCreate(t, c, root, "report.txt")
	payload := bytes.Repeat([]byte("nfs over object storage. "), 1000) // ~25 KB over 8 KB chunks

	written := 0
	for written < len(payload) {
		n := 4096
		if rem := len(payload) - written; rem < n {
			n = rem
		}
		off := written
		chunk := payload[written : written+n]
		r = c.call(ProgramNFS, VersionNFS, procWrite, func(w *xdr.Writer) {
			w.Opaque(fh)
			w.Uint64(uint64(off))
			w.Uint32(uint32(len(chunk)))
			w.Uint32(uint32(vfs.Unstable))
			w.Opaque(chunk)
		})
		if st := r.Uint32(); st != uint32(vfs.OK) {
			t.Fatalf("WRITE at %d status = %d", off, st)
		}
		skipWccData(r)
		got := r.Uint32()
		if int(got) != len(chunk) {
			t.Fatalf("WRITE at %d wrote %d of %d", off, got, len(chunk))
		}
		r.Uint32() // committed
		r.Fixed(8) // write verifier
		written += n
	}

	// COMMIT makes it durable.
	r = c.call(ProgramNFS, VersionNFS, procCommit, func(w *xdr.Writer) {
		w.Opaque(fh)
		w.Uint64(0)
		w.Uint32(0)
	})
	if st := r.Uint32(); st != uint32(vfs.OK) {
		t.Fatalf("COMMIT status = %d", st)
	}

	// Read it all back through LOOKUP + READ.
	r = c.call(ProgramNFS, VersionNFS, procLookup, func(w *xdr.Writer) {
		w.Opaque(root)
		w.String("report.txt")
	})
	if st := r.Uint32(); st != uint32(vfs.OK) {
		t.Fatalf("LOOKUP status = %d", st)
	}
	fh2 := r.Opaque()

	var readBack []byte
	for {
		off := uint64(len(readBack))
		r = c.call(ProgramNFS, VersionNFS, procRead, func(w *xdr.Writer) {
			w.Opaque(fh2)
			w.Uint64(off)
			w.Uint32(4096)
		})
		if st := r.Uint32(); st != uint32(vfs.OK) {
			t.Fatalf("READ at %d status = %d", off, st)
		}
		skipPostOpAttr(r)
		count := r.Uint32()
		eof := r.Bool()
		data := r.Opaque()
		if int(count) != len(data) {
			t.Errorf("READ count %d disagrees with data length %d", count, len(data))
		}
		readBack = append(readBack, data...)
		if eof || len(data) == 0 {
			break
		}
	}
	if !bytes.Equal(readBack, payload) {
		t.Errorf("read back %d bytes, wrote %d; contents differ", len(readBack), len(payload))
	}

	// The bucket must hold the configuration object, fsinfo, the data blocks under
	// b and the metadata blocks under m, and nothing else. ReadDir sorts by name.
	top, err := os.ReadDir(bucketDir)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := names(top), []string{"b", "fsinfo", "m", "strata-config"}; !slices.Equal(got, want) {
		t.Errorf("the top of the bucket has %q, want exactly %q", got, want)
	}
	blocks, err := os.ReadDir(filepath.Join(bucketDir, "b"))
	if err != nil {
		t.Fatalf("bucket has no data blocks: %v", err)
	}
	if len(blocks) == 0 {
		t.Error("no data blocks were written")
	}
}

func names(es []os.DirEntry) []string {
	var out []string
	for _, e := range es {
		out = append(out, e.Name())
	}
	return out
}

// TestNFSDirectoryOps covers MKDIR, READDIRPLUS, RENAME, REMOVE and RMDIR
// over the wire.
func TestNFSDirectoryOps(t *testing.T) {
	addr, _, _ := startServer(t)
	c := dial(t, addr)
	root := mountRoot(t, c)

	// MKDIR
	r := c.call(ProgramNFS, VersionNFS, procMkdir, func(w *xdr.Writer) {
		w.Opaque(root)
		w.String("projects")
		w.Bool(true)
		w.Uint32(0o755)
		w.Bool(false)
		w.Bool(false)
		w.Bool(false)
		w.Uint32(dontChange)
		w.Uint32(dontChange)
	})
	if st := r.Uint32(); st != uint32(vfs.OK) {
		t.Fatalf("MKDIR status = %d", st)
	}
	var dirFH []byte
	if r.Bool() {
		dirFH = r.Opaque()
	}

	for _, n := range []string{"alpha.txt", "beta.txt", "gamma.txt"} {
		nfsCreate(t, c, dirFH, n)
	}

	// READDIRPLUS should return every entry plus "." and "..".
	found := map[string]bool{}
	var cookie uint64
	var verf []byte = make([]byte, 8)
	for iter := 0; iter < 20; iter++ {
		r = c.call(ProgramNFS, VersionNFS, procReaddirPlus, func(w *xdr.Writer) {
			w.Opaque(dirFH)
			w.Uint64(cookie)
			w.Fixed(verf)
			w.Uint32(4096)  // dircount
			w.Uint32(32768) // maxcount
		})
		if st := r.Uint32(); st != uint32(vfs.OK) {
			t.Fatalf("READDIRPLUS status = %d", st)
		}
		skipPostOpAttr(r)
		verf = r.Fixed(8)
		count := 0
		for r.Bool() {
			r.Uint64() // fileid
			name := r.String()
			cookie = r.Uint64()
			skipPostOpAttr(r)
			if r.Bool() {
				r.Opaque() // handle
			}
			found[name] = true
			count++
		}
		eof := r.Bool()
		if r.Err() != nil {
			t.Fatalf("decoding READDIRPLUS: %v", r.Err())
		}
		if eof {
			break
		}
		if count == 0 {
			t.Fatal("READDIRPLUS made no progress")
		}
	}
	for _, want := range []string{".", "..", "alpha.txt", "beta.txt", "gamma.txt"} {
		if !found[want] {
			t.Errorf("READDIRPLUS did not return %q (got %v)", want, keys(found))
		}
	}

	// RENAME across directories.
	r = c.call(ProgramNFS, VersionNFS, procRename, func(w *xdr.Writer) {
		w.Opaque(dirFH)
		w.String("alpha.txt")
		w.Opaque(root)
		w.String("moved.txt")
	})
	if st := r.Uint32(); st != uint32(vfs.OK) {
		t.Fatalf("RENAME status = %d", st)
	}

	r = c.call(ProgramNFS, VersionNFS, procLookup, func(w *xdr.Writer) {
		w.Opaque(root)
		w.String("moved.txt")
	})
	if st := r.Uint32(); st != uint32(vfs.OK) {
		t.Errorf("LOOKUP after rename status = %d", st)
	}

	// RMDIR on a non-empty directory must fail with NOTEMPTY.
	r = c.call(ProgramNFS, VersionNFS, procRmdir, func(w *xdr.Writer) {
		w.Opaque(root)
		w.String("projects")
	})
	if st := r.Uint32(); st != uint32(vfs.ErrNotEmpty) {
		t.Errorf("RMDIR on non-empty dir status = %d, want %d", st, vfs.ErrNotEmpty)
	}
}

func keys(m map[string]bool) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}

// TestNFSErrorsAreProtocolErrors checks that failures come back as NFS status
// codes in a well-formed reply, not as RPC-level errors.
func TestNFSErrorsAreProtocolErrors(t *testing.T) {
	addr, _, _ := startServer(t)
	c := dial(t, addr)
	root := mountRoot(t, c)

	// LOOKUP of something that does not exist.
	r := c.call(ProgramNFS, VersionNFS, procLookup, func(w *xdr.Writer) {
		w.Opaque(root)
		w.String("nope.txt")
	})
	if st := r.Uint32(); st != uint32(vfs.ErrNoEnt) {
		t.Errorf("LOOKUP of missing file = %d, want NOENT", st)
	}

	// A malformed handle must produce a status, not a dropped connection.
	r = c.call(ProgramNFS, VersionNFS, procGetAttr, func(w *xdr.Writer) {
		w.Opaque([]byte{1, 2, 3})
	})
	if st := r.Uint32(); st != uint32(vfs.ErrBadHandle) && st != uint32(vfs.ErrStale) {
		t.Errorf("GETATTR with bad handle = %d, want BADHANDLE or STALE", st)
	}

	// MKNOD is honestly unsupported.
	r = c.call(ProgramNFS, VersionNFS, procMknod, func(w *xdr.Writer) {
		w.Opaque(root)
		w.String("dev")
	})
	if st := r.Uint32(); st != uint32(vfs.ErrNotSupp) {
		t.Errorf("MKNOD = %d, want NOTSUPP", st)
	}

	// An unknown procedure number must be refused at the RPC layer, which the
	// client helper turns into a fatal error, so check it separately below.
}

// TestUnknownProgramRejected checks PROG_UNAVAIL handling.
func TestUnknownProgramRejected(t *testing.T) {
	addr, _, _ := startServer(t)
	conn, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()

	w := xdr.NewWriter()
	w.Uint32(99)
	w.Uint32(0)
	w.Uint32(2)
	w.Uint32(123456) // no such program
	w.Uint32(1)
	w.Uint32(0)
	w.Uint32(0)
	w.Uint32(0)
	w.Uint32(0)
	w.Uint32(0)

	body := w.Bytes()
	var hdr [4]byte
	binary.BigEndian.PutUint32(hdr[:], uint32(len(body))|0x80000000)
	conn.SetDeadline(time.Now().Add(5 * time.Second))
	if _, err := conn.Write(append(hdr[:], body...)); err != nil {
		t.Fatal(err)
	}

	var rhdr [4]byte
	if _, err := io.ReadFull(conn, rhdr[:]); err != nil {
		t.Fatalf("no reply to unknown program: %v", err)
	}
	n := int(binary.BigEndian.Uint32(rhdr[:]) & 0x7fffffff)
	buf := make([]byte, n)
	io.ReadFull(conn, buf)

	r := xdr.NewReader(buf)
	r.Uint32() // xid
	r.Uint32() // mtype
	r.Uint32() // reply_stat
	r.Uint32() // verf flavor
	r.Opaque() // verf body
	if st := r.Uint32(); st != 1 {
		t.Errorf("accept_stat for unknown program = %d, want PROG_UNAVAIL(1)", st)
	}
}

var _ = fmt.Sprintf

// testProcRemove is NFSv3 REMOVE (RFC 1813 §3.3.12). It is spelled out here
// rather than taken from the implementation so that this test pins the wire
// procedure number ADR 0002 §4 classifies as non-idempotent.
const testProcRemove uint32 = 12

// callRaw sends one RPC with an explicit xid and returns the complete reply
// record, asserting nothing about it. call increments the xid on every send
// and fails the test on a non-SUCCESS accept_stat, so it cannot express a
// retransmission: ADR 0002 §2 makes the xid part of the duplicate request
// cache key, and §5 is a claim about the whole reply record's bytes.
func (c *rpcClient) callRaw(xid, prog, vers, proc uint32, args func(*xdr.Writer)) []byte {
	c.t.Helper()

	w := xdr.NewWriter()
	w.Uint32(xid)
	w.Uint32(0) // CALL
	w.Uint32(2) // RPC version
	w.Uint32(prog)
	w.Uint32(vers)
	w.Uint32(proc)

	// AUTH_SYS credentials, identical to call's, so a retransmission really is
	// byte-for-byte indistinguishable from its original.
	cred := xdr.NewWriter()
	cred.Uint32(0) // stamp
	cred.String("test-client")
	cred.Uint32(c.uid)
	cred.Uint32(c.gid)
	cred.Uint32(1)
	cred.Uint32(c.gid)
	w.Uint32(1) // AUTH_SYS
	w.Opaque(cred.Bytes())

	w.Uint32(0) // verifier flavor AUTH_NONE
	w.Uint32(0) // verifier length

	if args != nil {
		args(w)
	}

	body := w.Bytes()
	var hdr [4]byte
	binary.BigEndian.PutUint32(hdr[:], uint32(len(body))|0x80000000)
	c.conn.SetDeadline(time.Now().Add(10 * time.Second))
	if _, err := c.conn.Write(append(hdr[:], body...)); err != nil {
		c.t.Fatalf("write call: %v", err)
	}
	return c.readRecord()
}

// testReplyStatus checks the RPC envelope of a reply record and returns the
// NFS status word that follows it.
func testReplyStatus(t *testing.T, rec []byte, wantXID uint32) uint32 {
	t.Helper()
	r := xdr.NewReader(rec)
	if got := r.Uint32(); got != wantXID {
		t.Fatalf("reply xid = %d, want %d: RFC 5531 §9 requires the xid of a REPLY to match its CALL", got, wantXID)
	}
	if got := r.Uint32(); got != 1 {
		t.Fatalf("reply mtype = %d, want REPLY", got)
	}
	if got := r.Uint32(); got != 0 {
		t.Fatalf("reply rejected, reply_stat = %d, want MSG_ACCEPTED", got)
	}
	r.Uint32() // verifier flavor
	r.Opaque() // verifier body
	if got := r.Uint32(); got != 0 {
		t.Fatalf("accept_stat = %d, want SUCCESS", got)
	}
	return r.Uint32()
}

// TestRetransmittedRemoveIsAnsweredFromCache is the symptom issue #2 names and
// the one test that proves the duplicate request cache is wired into the NFS
// program rather than only existing in internal/sunrpc: a REMOVE that is
// retransmitted with the same xid on the same connection must be answered with
// the original reply's bytes, not re-executed into NFS3ERR_NOENT.
//
// ADR 0002: §2 (the key), §4 (REMOVE is not idempotent), §5 (the cached
// artefact is the complete encoded reply record), §6 row 3.
func TestRetransmittedRemoveIsAnsweredFromCache(t *testing.T) {
	addr, _, _ := startServer(t)
	c := dial(t, addr)
	root := mountRoot(t, c)

	nfsCreate(t, c, root, "doomed.txt")

	xid := c.xid + 1000
	args := func(w *xdr.Writer) {
		w.Opaque(root)
		w.String("doomed.txt")
	}

	first := c.callRaw(xid, ProgramNFS, VersionNFS, testProcRemove, args)
	if st := testReplyStatus(t, first, xid); st != uint32(vfs.OK) {
		t.Fatalf("REMOVE status = %d, want NFS3_OK(%d)", st, uint32(vfs.OK))
	}

	// The same call again, byte for byte, on the same connection: a
	// retransmission is indistinguishable from a first transmission.
	second := c.callRaw(xid, ProgramNFS, VersionNFS, testProcRemove, args)
	if st := testReplyStatus(t, second, xid); st != uint32(vfs.OK) {
		t.Errorf("the retransmitted REMOVE returned status %d, want NFS3_OK(%d): ADR 0002 §4 classifies REMOVE as non-idempotent precisely so that a retransmission is answered from the cache instead of being re-executed into NFS3ERR_NOENT for a delete that succeeded", st, uint32(vfs.OK))
	}
	if !bytes.Equal(first, second) {
		t.Errorf("the reply to the retransmitted REMOVE is not the original's bytes:\n first = %x\nsecond = %x\nADR 0002 §5 caches the complete encoded reply record, so the replay is byte-identical with no rewriting", first, second)
	}

	// Control: the file really was removed, so a REMOVE that is not a
	// duplicate must now fail. Without this, two identical replies could just
	// mean REMOVE never removed anything.
	fresh := c.callRaw(xid+1, ProgramNFS, VersionNFS, testProcRemove, args)
	if st := testReplyStatus(t, fresh, xid+1); st != uint32(vfs.ErrNoEnt) {
		t.Errorf("REMOVE of the same name under a fresh xid returned status %d, want NFS3ERR_NOENT(%d): only a retransmitted xid may be answered from the cache, and the file was already gone", st, uint32(vfs.ErrNoEnt))
	}
}
