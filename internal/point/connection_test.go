package point

// The test of a full connection, part P6c of ADR 0068, stage 5: Points behind a real server of internal/sunrpc.
//
// Spec: ADR 0068 §8 (Waiting calls leave room on their connection), §9, §13 (The permits in internal/sunrpc) and §14, test 11. The
// clock is that of the test, and moves only while every running call waits.

import (
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"log/slog"
	"net"
	"testing"
	"time"

	"strata/internal/change"
	"strata/internal/inode"
	"strata/internal/sunrpc"
	"strata/internal/vfs"
	"strata/internal/xdr"
)

const (
	testRPCProgram uint32 = 987654
	testRPCVersion uint32 = 1

	// The procedures of a testRPCHandler.
	testRPCGetattr uint32 = 1
	testRPCWrite   uint32 = 2
	testRPCCommit  uint32 = 3

	// The bodies of its replies.
	testRPCNil     uint32 = 0
	testRPCJukebox uint32 = 1
	testRPCOther   uint32 = 2
)

// testRPCHandler brings the calls of a connection to Points. The argument of a WRITE is the number of its chunk in n.
type testRPCHandler struct {
	p *Points
	n inode.Number
}

var _ sunrpc.Handler = testRPCHandler{}

func (h testRPCHandler) HasProc(uint32) bool    { return true }
func (h testRPCHandler) Idempotent(uint32) bool { return true } // so no reply is kept

func (h testRPCHandler) Call(ctx context.Context, proc uint32, _ sunrpc.Cred, args *xdr.Reader, res *xdr.Writer) error {
	index := uint64(args.Uint32())
	var err error
	switch proc {
	case testRPCGetattr:
		h.p.Sets().ViewObject(h.n)
	case testRPCWrite:
		err = testWholeCall(ctx, h.p, Call{Bulk: true, Room: 64 * testKiB}, func(s *change.Step) error {
			return s.Write(h.n, index*testSlot, testNoise()[index*8:][:testSlot])
		})
	case testRPCCommit:
		err = h.p.Flush(ctx)
	}
	switch {
	case err == nil:
		res.Uint32(testRPCNil)
	case testIsStatus(err, vfs.ErrJukebox):
		res.Uint32(testRPCJukebox)
	default:
		res.Uint32(testRPCOther)
	}
	return nil
}

// testRPCRecord is one call. Its argument is its xid.
func testRPCRecord(xid, proc uint32) []byte {
	w := xdr.NewWriter()
	// The xid, CALL, the version of RPC, what is called, and AUTH_NONE two times (RFC 5531 §9).
	for _, v := range []uint32{xid, 0, 2, testRPCProgram, testRPCVersion, proc, 0, 0, 0, 0, xid} {
		w.Uint32(v)
	}
	body := w.Bytes()
	record := make([]byte, 4, 4+len(body))
	binary.BigEndian.PutUint32(record, uint32(len(body))|1<<31)
	return append(record, body...)
}

// testRPCReply reads one reply, and gives its xid and its body.
func testRPCReply(t *testing.T, conn net.Conn) (xid, body uint32) {
	t.Helper()
	if err := conn.SetReadDeadline(time.Now().Add(testLimit)); err != nil {
		t.Fatalf("the test itself failed: %v", err)
	}
	var record []byte
	for isLast := false; !isLast; {
		var header [4]byte
		if _, err := io.ReadFull(conn, header[:]); err != nil {
			t.Fatalf("no reply came: %v (ADR 0068 §14, test 11)", err)
		}
		h := binary.BigEndian.Uint32(header[:])
		fragment := make([]byte, h&^(1<<31))
		if _, err := io.ReadFull(conn, fragment); err != nil {
			t.Fatalf("a reply stops in the middle: %v (ADR 0068 §14, test 11)", err)
		}
		record, isLast = append(record, fragment...), h>>31 != 0
	}
	r := xdr.NewReader(record)
	xid = r.Uint32()
	kind, status := r.Uint32(), r.Uint32()
	r.Uint32() // the flavor of the verifier
	r.Opaque()
	if accepted := r.Uint32(); kind != 1 || status != 0 || accepted != 0 {
		t.Fatalf("the reply to call %d has the type %d, the status %d and the accept_stat %d, want 1, 0 and 0 (RFC 5531 §9)", xid, kind, status, accepted)
	}
	return xid, r.Uint32()
}

// testRPCServe serves h, and gives a connection to it. At the end of the test all of it is gone before the Points stop.
func testRPCServe(t *testing.T, h sunrpc.Handler) net.Conn {
	t.Helper()
	server := sunrpc.NewServer(slog.New(slog.DiscardHandler))
	server.Register(testRPCProgram, testRPCVersion, h)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("the test itself failed: %v", err)
	}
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
		bound, stop := context.WithTimeout(context.Background(), testLimit/4)
		defer stop()
		server.Shutdown(bound)
		cancel()
		listener.Close()
		if !t.Failed() {
			testGet(t, "the server ends", served)
		}
	})
	if err != nil {
		t.Fatalf("the test itself failed: %v", err)
	}
	return conn
}

// TestFullConnection covers ADR 0068 §8, §9 and §14, test 11: 300 WRITEs without room come first on one connection, and then a GETATTR
// and a COMMIT. At most 32 WRITEs wait for room. The others get vfs.ErrJukebox after 1 s each, so the GETATTR and the COMMIT come in.
// The COMMIT gets nil, and never vfs.ErrJukebox.
func TestFullConnection(t *testing.T) {
	const (
		writes  = 300
		getattr = writes + 1
		commit  = writes + 2
		running = 64 // calls of a connection at once
		permits = 32 // for bulk calls
		moves   = 20 // the most that the test allows
	)
	fs := testStocked(t, testSlot, testFiles(0, 2, 2)...)
	d := testNewDriven(t, fs)
	d.start(func(c *Config) { c.Permit = sunrpc.TakePermit })
	gate := testNewGate(t, false)
	d.set(func(p *testPlan) {
		p.swap = func(ctx context.Context) (Report, error) { return Report{}, gate.wait(ctx) }
	})

	// The interval starts a point, which stays in its Swap. Then the live set is empty, and the test takes all of B.
	d.changes()
	d.at(5)
	testUntil(t, "Swap runs after the interval", func() bool { return gate.entered.Load() == 1 })
	limit := fs.p.budget.Limit()
	room := fs.take(limit)
	before := fs.clock.asks(time.Second)
	grown := func() int { return fs.clock.asks(time.Second) - before }

	conn := testRPCServe(t, testRPCHandler{p: fs.p, n: testAt(0, 3)})
	var batch []byte
	for xid := uint32(1); xid <= writes; xid++ {
		batch = append(batch, testRPCRecord(xid, testRPCWrite)...)
	}
	batch = append(batch, testRPCRecord(getattr, testRPCGetattr)...)
	batch = append(batch, testRPCRecord(commit, testRPCCommit)...)
	sent := make(chan error, 1)
	go func() {
		_, err := conn.Write(batch)
		sent <- err
	}()

	answered := make(map[uint32]bool)
	bodies := make(map[uint32]int) // of the WRITEs
	reads := func() uint32 {
		t.Helper()
		xid, body := testRPCReply(t, conn)
		if answered[xid] || xid == 0 || xid > commit {
			t.Fatalf("a reply has the xid %d, want each of 1 to %d one time", xid, commit)
		}
		answered[xid] = true
		if xid <= writes {
			bodies[body]++
		} else if body != testRPCNil {
			t.Fatalf("the reply to call %d is %d, want nil for the GETATTR and the COMMIT (ADR 0068 §14, test 11)", xid, body)
		}
		return xid
	}

	// A WRITE asks for a timer of 1 s, and so does the COMMIT. Nothing else does here.
	isIn := func() bool { return grown() == writes+1 && fs.p.callsWait() == 1 }
	moved := 0
	for ; ; moved++ {
		testUntil(t, fmt.Sprintf("every running call waits after %d moves of the clock (ADR 0068 §8)", moved), func() bool {
			return fs.p.budget.Waiting() == permits && (grown() == running+permits*moved || isIn())
		})
		if isIn() {
			break
		}
		if moved == moves {
			t.Fatalf("the COMMIT did not come in after %d moves of 1 s (ADR 0068 §14, test 11)", moves)
		}
		if answered[commit] {
			t.Fatal("the COMMIT was answered while its Swap is held (ADR 0068 §7)")
		}
		d.at(5 + moved + 1)
		for want := permits * (moved + 1); bodies[testRPCJukebox] < want; {
			reads()
		}
		if got := bodies[testRPCJukebox]; got != permits*(moved+1) || bodies[testRPCNil]+bodies[testRPCOther] != 0 {
			t.Fatalf("after %d moves of 1 s, the WRITEs got %v, want %d times vfs.ErrJukebox alone (ADR 0068 §8)", moved+1, bodies, permits*(moved+1))
		}
	}
	if err := testGet(t, "all calls are sent", sent); err != nil {
		t.Fatalf("the test itself failed: %v", err)
	}
	if !answered[getattr] {
		if xid := reads(); xid != getattr {
			t.Fatalf("the next reply is that of call %d, want that of the GETATTR (ADR 0068 §14, test 11)", xid)
		}
	}
	if moved != 8 {
		t.Errorf("the COMMIT came in after %d moves of 1 s, want 8 with the numbers of ADR 0068 §8", moved)
	}

	gate.open()
	if xid := reads(); xid != commit {
		t.Fatalf("the next reply after the Swap is that of call %d, want that of the COMMIT (ADR 0068 §14, test 11)", xid)
	}
	if got := fs.p.budget.Limit(); got != limit {
		t.Fatalf("B went from %d to %d, and the test needs it to stay", limit, got)
	}
	room.back()
	for len(answered) < commit {
		reads()
	}
	if bodies[testRPCJukebox] != 256 || bodies[testRPCNil] != 44 || bodies[testRPCOther] != 0 {
		t.Errorf("the WRITEs got nil %d times, vfs.ErrJukebox %d times and another error %d times, want 44, 256 and 0 (ADR 0068 §8)", bodies[testRPCNil],
			bodies[testRPCJukebox], bodies[testRPCOther])
	}
}
