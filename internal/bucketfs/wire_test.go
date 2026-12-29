package bucketfs

// Tests of the backend behind the real servers of internal/nfs and internal/sunrpc, part P7g of ADR 0069, §12: the
// permits of a full connection (test 5), and the optional attributes beside a REMOVE (test 16).

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"log/slog"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"strata/internal/dir"
	"strata/internal/inode"
	"strata/internal/nfs"
	"strata/internal/sunrpc"
	"strata/internal/vfs"
	"strata/internal/xdr"
)

const (
	// The procedures of RFC 1813 §3.3 that these tests call.
	testWireGetattr uint32 = 1
	testWireRead    uint32 = 6
	testWireWrite   uint32 = 7
	testWireMkdir   uint32 = 9
	testWireRemove  uint32 = 12

	// What a connection has at once (ADR 0068 §8): calls, and permits for bulk calls.
	testWireCalls = 64
	testWireBulk  = 32

	// The lengths of a fattr3 and of a wcc_attr (RFC 1813 §2.5, §2.6).
	testWireFattrBytes = 84
	testWireWccBytes   = 24

	// testWireReplyLimit is the most real time that a reply may take, once the clock allows it.
	testWireReplyLimit = 5 * time.Second
)

// testWireCall is a READ, a WRITE or a MKDIR that the server has begun, with the permits that its method of the FS asked
// for. Those of the GetAttr beside it are not in it.
type testWireCall struct {
	proc     uint32
	asked    int
	bulk     int // how many of those were bulk ones
	granted  int
	returned int
	hasEnded bool // the method has returned
}

// waits says that the call waits for a permit.
func (c testWireCall) waits() bool { return !c.hasEnded && c.asked > c.granted }

// holds says that the call has its permit number i, and gave back those before.
func (c testWireCall) holds(i int) bool {
	return !c.hasEnded && c.asked == i && c.granted == i && c.returned == i-1
}

// testWirePermits has the two permit functions of a mount behind the server. They count, and then call those of
// internal/sunrpc.
type testWirePermits struct {
	mu    sync.Mutex
	asks  int // of all calls
	calls []*testWireCall
}

// testWireKey is the key of the *testWireCall in a ctx.
type testWireKey struct{}

// use gives the functions to a mount.
func (p *testWirePermits) use(o *Options) { o.TakePermit, o.ReturnPermit = p.take, p.giveBack }

// begin notes a call. Its method gets the ctx, and end notes that the method has returned.
func (p *testWirePermits) begin(ctx context.Context, proc uint32) (_ context.Context, end func()) {
	call := &testWireCall{proc: proc}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.calls = append(p.calls, call)
	return context.WithValue(ctx, testWireKey{}, call), func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		call.hasEnded = true
	}
}

// note changes the call of a ctx, if it has one.
func (p *testWirePermits) note(ctx context.Context, change func(*testWireCall)) {
	if call, ok := ctx.Value(testWireKey{}).(*testWireCall); ok {
		change(call)
	}
}

func (p *testWirePermits) take(ctx context.Context, bulk bool) error {
	p.mu.Lock()
	p.asks++
	p.note(ctx, func(c *testWireCall) {
		c.asked++
		if bulk {
			c.bulk++
		}
	})
	p.mu.Unlock()
	err := sunrpc.TakePermit(ctx, bulk)
	p.mu.Lock()
	defer p.mu.Unlock()
	if err == nil {
		p.note(ctx, func(c *testWireCall) { c.granted++ })
	}
	return err
}

func (p *testWirePermits) giveBack(ctx context.Context) {
	p.mu.Lock()
	p.note(ctx, func(c *testWireCall) { c.returned++ })
	p.mu.Unlock()
	sunrpc.ReturnPermit(ctx)
}

// total is how many permits all calls have asked for.
func (p *testWirePermits) total() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.asks
}

// count is how many calls of a procedure match accepts.
func (p *testWirePermits) count(proc uint32, match func(testWireCall) bool) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	n := 0
	for _, c := range p.calls {
		if c.proc == proc && match(*c) {
			n++
		}
	}
	return n
}

// testWireFS is what the server gets. It notes three kinds of calls when they begin and when they end.
type testWireFS struct {
	*FS
	permits *testWirePermits
}

var _ vfs.FS = testWireFS{}

func (f testWireFS) Read(ctx context.Context, c vfs.Caller, h vfs.Handle, off uint64, count uint32) ([]byte, bool, error) {
	ctx, end := f.permits.begin(ctx, testWireRead)
	defer end()
	return f.FS.Read(ctx, c, h, off, count)
}

func (f testWireFS) Write(ctx context.Context, c vfs.Caller, h vfs.Handle, off uint64, p []byte, how vfs.Stability) (uint32, vfs.Stability, error) {
	ctx, end := f.permits.begin(ctx, testWireWrite)
	defer end()
	return f.FS.Write(ctx, c, h, off, p, how)
}

func (f testWireFS) Mkdir(ctx context.Context, c vfs.Caller, d vfs.Handle, name string, sa vfs.SetAttr) (vfs.Handle, vfs.Attr, error) {
	ctx, end := f.permits.begin(ctx, testWireMkdir)
	defer end()
	return f.FS.Mkdir(ctx, c, d, name, sa)
}

// testWireServe serves a mount, and gives a connection to the server. At the end of the test all of it is gone before
// the mount closes, since testOpen has registered its end earlier.
func testWireServe(fs *testFS, permits *testWirePermits) net.Conn {
	t := fs.t
	t.Helper()
	log := slog.New(slog.DiscardHandler)
	server := sunrpc.NewServer(log)
	server.Register(nfs.ProgramNFS, nfs.VersionNFS, nfs.NewServer(testWireFS{fs.FS, permits}, fs.WriteVerf(), log))
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	testMust(t, "Listen", err)
	ctx, cancel := context.WithCancel(context.Background())
	served := make(chan struct{})
	go func() {
		defer close(served)
		server.Serve(ctx, listener)
	}()
	conn, err := net.Dial("tcp", listener.Addr().String())
	t.Cleanup(func() {
		if conn != nil {
			conn.Close()
		}
		fs.bucket.calm() // for a call that a failed test left behind
		bound, stop := context.WithTimeout(context.Background(), testLimit/4)
		defer stop()
		server.Shutdown(bound)
		cancel()
		listener.Close()
		if !t.Failed() {
			testGet(t, "the server ends", served)
		}
	})
	testMust(t, "Dial", err)
	return conn
}

// testWireRecord is one call of testOwner, as a record with one fragment (RFC 5531 §9, §11).
func testWireRecord(xid, proc uint32, args func(w *xdr.Writer)) []byte {
	cred := xdr.NewWriter()
	cred.Uint32(0) // the stamp
	cred.String("test-client")
	cred.Uint32(testOwner.UID)
	cred.Uint32(testOwner.GID)
	cred.Uint32(0) // no further gids

	w := xdr.NewWriter()
	// The xid, CALL, the version of RPC, what is called, and AUTH_SYS.
	for _, v := range []uint32{xid, 0, 2, nfs.ProgramNFS, nfs.VersionNFS, proc, 1} {
		w.Uint32(v)
	}
	w.Opaque(cred.Bytes())
	w.Uint32(0) // the verifier: AUTH_NONE, and no bytes
	w.Uint32(0)
	args(w)

	body := w.Bytes()
	record := make([]byte, 4, 4+len(body))
	binary.BigEndian.PutUint32(record, uint32(len(body))|1<<31)
	return append(record, body...)
}

// testWireSend sends records on a goroutine of its own, since the server stops reading while a connection is full.
func testWireSend(conn net.Conn, records []byte) <-chan error {
	sent := make(chan error, 1)
	go func() {
		_, err := conn.Write(records)
		sent <- err
	}()
	return sent
}

// testWireReply reads one reply, and gives its xid, its nfsstat3 and a reader of what follows.
func testWireReply(t testing.TB, conn net.Conn) (xid uint32, status vfs.Status, r *xdr.Reader) {
	t.Helper()
	testMust(t, "SetReadDeadline", conn.SetReadDeadline(time.Now().Add(testLimit)))
	var record []byte
	for isLast := false; !isLast; {
		var header [4]byte
		if _, err := io.ReadFull(conn, header[:]); err != nil {
			t.Fatalf("no reply came: %v (ADR 0069 §12)", err)
		}
		h := binary.BigEndian.Uint32(header[:])
		fragment := make([]byte, h&^(1<<31))
		if _, err := io.ReadFull(conn, fragment); err != nil {
			t.Fatalf("a reply stops in the middle: %v (RFC 5531 §11)", err)
		}
		record, isLast = append(record, fragment...), h>>31 != 0
	}
	r = xdr.NewReader(record)
	xid = r.Uint32()
	kind, stat := r.Uint32(), r.Uint32()
	r.Uint32() // the flavor of the verifier
	r.Opaque()
	if accepted := r.Uint32(); kind != 1 || stat != 0 || accepted != 0 {
		t.Fatalf("the reply to call %d has the type %d, the status %d and the accept_stat %d, want 1, 0 and 0 (RFC 5531 §9)", xid, kind, stat, accepted)
	}
	status = vfs.Status(r.Uint32())
	if err := r.Err(); err != nil {
		t.Fatalf("the reply to call %d has no status: %v (RFC 1813 §3.3)", xid, err)
	}
	return xid, status, r
}

// testWireSkipAttr reads a post_op_attr, and says whether it has attributes.
func testWireSkipAttr(r *xdr.Reader) bool {
	if !r.Bool() {
		return false
	}
	r.Fixed(testWireFattrBytes)
	return true
}

// testWireStock is a bucket with the file 300, which has a name in the root directory.
func testWireStock(t testing.TB, name string, content []byte) *testBucket {
	t.Helper()
	b := testMake(t, testChunk)
	testStocked(t, b, func(s *testStock) {
		testMutateRoot(s, dir.Entry{Number: 300, Type: vfs.TypeReg, Name: name})
		r := testRecord(vfs.TypeReg, 0)
		r.Tree = s.file(content)
		s.put(300, r)
	})
	return b
}

// TestWireReads covers ADR 0069 §4 and §12, test 5: 64 READs of one connection wait for a store that hangs. 32 have a
// permit, and the others end after 1 s, so a GETATTR of a cached object behind them is answered.
func TestWireReads(t *testing.T) {
	const getattr uint32 = testWireCalls + 1 // its xid. Those before it are of the READs
	content := testBytes(1, testWireCalls*int(testChunk))
	for _, test := range []struct {
		what       string
		isReadOnly bool
	}{
		{"writable", false},
		{"read-only", true},
	} {
		t.Run(test.what, func(t *testing.T) {
			b := testWireStock(t, "file", content)
			permits := &testWirePermits{}
			fs := testOpen(t, b, func(o *Options) {
				o.ReadOnly, o.CacheBytes = test.isReadOnly, 8*testMiB
				permits.use(o)
			})
			h := fs.handle(300)
			if _, err := fs.getAttr(context.Background(), h); err != nil {
				t.Fatalf("GetAttr = %v, want nil (ADR 0069 §3)", err)
			}
			conn := testWireServe(fs, permits)
			release := b.hang(testReadDataKey)
			defer release()

			var batch []byte
			for i := range uint32(testWireCalls) {
				batch = append(batch, testWireRecord(i+1, testWireRead, func(w *xdr.Writer) {
					w.Opaque(h)
					w.Uint64(uint64(i) * uint64(testChunk))
					w.Uint32(testChunk)
				})...)
			}
			batch = append(batch, testWireRecord(getattr, testWireGetattr, func(w *xdr.Writer) { w.Opaque(h) })...)
			asks, timers := permits.total(), fs.clock.timersOf(time.Second)
			sent := testWireSend(conn, batch)
			hasPermit := func(c testWireCall) bool { return c.holds(1) }
			testUntil(t, "32 READs have a permit, and 32 wait for one with a timer of 1 s (ADR 0068 §8)", func() bool {
				return permits.count(testWireRead, hasPermit) == testWireBulk &&
					permits.count(testWireRead, testWireCall.waits) == testWireCalls-testWireBulk &&
					fs.clock.timersOf(time.Second)-timers >= permits.total()-asks
			})
			if n := permits.count(testWireRead, func(c testWireCall) bool { return c.bulk != c.asked }); n != 0 {
				t.Errorf("%d READs asked for a permit that is not a bulk one, want none (ADR 0069 §4)", n)
			}

			fs.clock.set(time.Second)
			answered := make(map[uint32]bool)
			next := func() (uint32, vfs.Status, *xdr.Reader) {
				t.Helper()
				xid, status, r := testWireReply(t, conn)
				if answered[xid] || xid == 0 || xid > getattr {
					t.Fatalf("a reply has the xid %d, want each of 1 to %d one time", xid, getattr)
				}
				answered[xid] = true
				return xid, status, r
			}
			for range testWireCalls - testWireBulk + 1 {
				xid, status, r := next()
				if xid == getattr {
					if kind := vfs.FileType(r.Uint32()); status != vfs.OK || kind != vfs.TypeReg {
						t.Fatalf("the GETATTR has the status %d and the type %d, want 0 and %d (ADR 0069 §12, test 5)", status, kind, vfs.TypeReg)
					}
				} else if status != vfs.ErrJukebox {
					t.Fatalf("the READ %d has the status %d while the store hangs, want %d (ADR 0069 §4)", xid, status, vfs.ErrJukebox)
				}
			}
			if !answered[getattr] {
				t.Fatal("33 READs were answered before the GETATTR, want 32 (ADR 0069 §12, test 5)")
			}
			if n := permits.count(testWireRead, hasPermit); n != testWireBulk {
				t.Errorf("%d READs wait for the store when the GETATTR is answered, want %d (ADR 0069 §12, test 5)", n, testWireBulk)
			}
			testMust(t, "sending the calls", testGet(t, "all calls are sent", sent))

			release()
			for range testWireBulk {
				xid, status, r := next()
				if status != vfs.OK {
					t.Fatalf("the READ %d has the status %d when the store answers again, want 0 (ADR 0069 §3)", xid, status)
				}
				testWireSkipAttr(r)
				count, eof, data := r.Uint32(), r.Bool(), r.Opaque()
				want := content[int(xid-1)*int(testChunk):][:testChunk]
				if err := r.Err(); err != nil || count != testChunk || eof != (xid == testWireCalls) || !bytes.Equal(data, want) {
					t.Errorf("the READ of chunk %d gives the count %d, eof %v and %d bytes, %v, want %d, %v and the bytes of the chunk (ADR 0069 §3)",
						xid-1, count, eof, len(data), err, testChunk, xid == testWireCalls)
				}
			}
		})
	}
}

// TestWireWrites covers ADR 0068 §8 and ADR 0069 §4 and §12, test 5: without a cache and with full sets, 64 UNSTABLE
// WRITEs hold at most 32 permits, and a MKDIR behind them gets those that it asks for.
func TestWireWrites(t *testing.T) {
	const mkdir uint32 = testWireCalls + 1 // its xid. Those before it are of the WRITEs
	permits := &testWirePermits{}
	fs := testOpen(t, testWireStock(t, "file", nil), permits.use)
	h, root := fs.handle(300), fs.Root()
	conn := testWireServe(fs, permits)
	pass := testFullRoom(fs)
	defer pass.End()
	probe := testFullWaits(fs, h, testWireCalls*uint64(testChunk), testBytes(testWireCalls, int(testChunk)))

	var batch []byte
	for i := range uint32(testWireCalls) {
		batch = append(batch, testWireRecord(i+1, testWireWrite, func(w *xdr.Writer) {
			w.Opaque(h)
			w.Uint64(uint64(i) * uint64(testChunk))
			w.Uint32(testChunk)
			w.Uint32(uint32(vfs.Unstable))
			w.Opaque(testBytes(int(i), int(testChunk)))
		})...)
	}
	batch = append(batch, testWireRecord(mkdir, testWireMkdir, func(w *xdr.Writer) {
		w.Opaque(root)
		w.String("new")
		w.Bool(true)
		w.Uint32(0o755)
		w.Bool(false) // no uid
		w.Bool(false) // no gid
		w.Bool(false) // no size
		w.Uint32(0)   // DONT_CHANGE for the atime
		w.Uint32(0)   // and for the mtime
	})...)
	asks, timers := permits.total(), fs.clock.timersOf(time.Second)
	sent := testWireSend(conn, batch)

	// The first permit of a call is that of its look, which gives it back. The second one is that of Enter, and a WRITE
	// keeps it while it waits for room. So in this state nothing moves any more.
	hasEntered := func(c testWireCall) bool { return c.holds(2) }
	testUntil(t, "32 WRITEs have a permit and wait for room, and 32 wait for a permit with a timer of 1 s (ADR 0068 §8)", func() bool {
		return permits.count(testWireWrite, hasEntered) == testWireBulk &&
			permits.count(testWireWrite, testWireCall.waits) == testWireCalls-testWireBulk &&
			fs.clock.timersOf(time.Second)-timers >= permits.total()-asks
	})
	if n := permits.count(testWireWrite, func(c testWireCall) bool { return c.bulk != c.asked }); n != 0 {
		t.Errorf("%d WRITEs asked for a permit that is not a bulk one, want none (ADR 0069 §4)", n)
	}

	fs.clock.set(time.Second)
	testUntil(t, "the MKDIR has the permit of its Enter, while 32 WRITEs hold theirs (ADR 0068 §8)", func() bool {
		return permits.count(testWireMkdir, hasEntered) == 1 && permits.count(testWireWrite, hasEntered) == testWireBulk
	})
	if n := permits.count(testWireMkdir, func(c testWireCall) bool { return c.bulk != 0 }); n != 0 {
		t.Error("the MKDIR asked for a bulk permit, want none (ADR 0069 §4)")
	}

	pass.End()
	answers := make(map[uint32]vfs.Status)
	refused := 0
	for range mkdir {
		xid, status, _ := testWireReply(t, conn)
		if _, ok := answers[xid]; ok || xid == 0 || xid > mkdir {
			t.Fatalf("a reply has the xid %d, want each of 1 to %d one time", xid, mkdir)
		}
		answers[xid] = status
		switch {
		case xid == mkdir:
			if status != vfs.OK {
				t.Errorf("the MKDIR has the status %d, want 0 (ADR 0069 §12, test 5)", status)
			}
		case status == vfs.ErrJukebox:
			refused++
		case status != vfs.OK:
			t.Errorf("the WRITE %d has the status %d, want 0 or %d (ADR 0068 §8)", xid, status, vfs.ErrJukebox)
		}
	}
	if refused == 0 {
		t.Errorf("no WRITE has the status %d, want at least one (ADR 0068 §8)", vfs.ErrJukebox)
	}
	testMust(t, "sending the calls", testGet(t, "all calls are sent", sent))
	if got := testGet(t, "the Write of the test itself returns", probe); got.err != nil {
		t.Errorf("Write when the room is back = %v, want nil (ADR 0069 §7)", got.err)
	}
}

// testWireSwap is a bucket whose blocks cannot be read any more once a point begins its swap, if it is armed.
type testWireSwap struct {
	*testBucket
	isArmed atomic.Bool
}

func (b *testWireSwap) PutIfMatch(ctx context.Context, key string, data []byte, etag string) (string, error) {
	if !testBlockKey(key) && b.isArmed.CompareAndSwap(true, false) {
		b.hang(testBlockKey)
	}
	return b.testBucket.PutIfMatch(ctx, key, data, etag)
}

// testWireRemoveReply reads the reply to the REMOVE with the xid 1. hasAfter says whether it has the attributes of the
// directory from after the call.
func testWireRemoveReply(t testing.TB, conn net.Conn) (status vfs.Status, hasAfter bool) {
	t.Helper()
	xid, status, r := testWireReply(t, conn)
	if r.Bool() {
		r.Fixed(testWireWccBytes)
	}
	hasAfter = testWireSkipAttr(r)
	if err := r.Err(); err != nil || xid != 1 {
		t.Fatalf("the reply has the xid %d and the error %v, want that of the REMOVE, whole (RFC 1813 §3.3.12)", xid, err)
	}
	return status, hasAfter
}

// TestWireRemove covers ADR 0069 §3 and §12, test 16: the store hangs once a REMOVE has made its change, and the reply
// comes within the 2 minutes of the clock and 1 s for the attributes.
func TestWireRemove(t *testing.T) {
	remove := func(fs *testFS) []byte {
		return testWireRecord(1, testWireRemove, func(w *xdr.Writer) {
			w.Opaque(fs.Root())
			w.String("x")
		})
	}
	wantGone := func(t *testing.T, fs *testFS) {
		t.Helper()
		if e, ok := testMutateStoredName(fs, inode.Root, "x"); ok {
			t.Errorf("the stored root has the entry %+v after the REMOVE, want none (ADR 0069 §8)", e)
		}
	}

	t.Run("the change is not stored", func(t *testing.T) {
		b := testWireStock(t, "x", nil)
		permits := &testWirePermits{}
		fs := testOpen(t, b, permits.use)
		conn := testWireServe(fs, permits)
		b.failPuts(testBlockKey, errors.New("503 for an upload"))
		sent := testWireSend(conn, remove(fs))
		testUntil(t, "a point fails to store the REMOVE", func() bool { return fs.log.has(testNotStoredLine) })
		release := b.hang(testBlockKey)
		defer release()

		// Only a call that waits starts a point here, so the REMOVE waits by now. Its 2 minutes began with its Enter, so
		// they have ended also if it asks for its timer only after this.
		start := time.Now()
		fs.clock.set(2 * time.Minute)
		status, hasAfter := testWireRemoveReply(t, conn)
		if took := time.Since(start); took > testWireReplyLimit {
			t.Errorf("the reply came %v after the 2 minutes, want at most %v (ADR 0069 §3)", took, testWireReplyLimit)
		}
		// The sets have the new record of the directory, but its size comes from the stored record (ADR 0069 §2, the
		// table). There is no cache, so the GetAttr after the change must fetch that, and hangs until its 1 s ends.
		if hasAfter {
			t.Error("the reply has the attributes from after, and the store hangs, want none (ADR 0069 §2, §3)")
		}
		if status != vfs.ErrIO {
			t.Errorf("a REMOVE that is not stored in 2 minutes has the status %d, want %d (ADR 0068 §9)", status, vfs.ErrIO)
		}
		testMust(t, "sending the call", testGet(t, "the call is sent", sent))

		// The change stays, and a later point stores it. Without that, the end of the mount would wait for the clock.
		release()
		b.failPuts(nil, nil)
		fs.flushAfterFailure()
		wantGone(t, fs)
	})

	t.Run("the change is stored, and then the store hangs", func(t *testing.T) {
		b := &testWireSwap{testBucket: testWireStock(t, "x", nil)}
		permits := &testWirePermits{}
		fs := testOpen(t, b.testBucket, func(o *Options) {
			o.Objects = b
			permits.use(o)
		})
		conn := testWireServe(fs, permits)
		start := time.Now()
		b.isArmed.Store(true)
		sent := testWireSend(conn, remove(fs))
		status, hasAfter := testWireRemoveReply(t, conn)
		took := time.Since(start)
		if status != vfs.OK {
			t.Errorf("a REMOVE that is stored has the status %d, want 0 (ADR 0069 §3)", status)
		}
		if hasAfter {
			t.Error("the reply has the attributes from after, and the store hangs, want none (ADR 0069 §3)")
		}
		// A timer of 1 s never ends early. The rest is room for the way that Go rounds.
		if took < 990*time.Millisecond || took > testWireReplyLimit {
			t.Errorf("the reply came after %v, want about 1 s, and at most %v (ADR 0069 §3)", took, testWireReplyLimit)
		}
		if b.isArmed.Load() {
			t.Error("the REMOVE was answered without a swap, and the test needs one")
		}
		testMust(t, "sending the call", testGet(t, "the call is sent", sent))
		wantGone(t, fs)
	})
}
