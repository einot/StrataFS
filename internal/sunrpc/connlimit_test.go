package sunrpc

// Clean-room tests for ADR 0056, "At most 64 connections, and an idle one is
// closed after 6 minutes"
// (docs/adr/0056-at-most-64-connections-and-an-idle-one-is-closed-after-6-minutes.md),
// §9 N1 and N3 to N9, written from §1 to §6 and §9 without reading the
// implementation. N2 is in connlimit_donewhen_test.go, so that it builds
// against the code without the fix.
//
// Covered:
//   - N1: TestConnLimitValues.
//   - N3: TestConnLimitRefusesWhenNoConnectionIsIdle.
//   - N4: TestConnLimitVictimHasNoCallOutstanding.
//   - N5: TestConnLimitIdleConnectionCloses.
//   - N6: TestConnLimitCallOutstandingKeepsTheConnection.
//   - N7: TestConnLimitTrickledRecordIsCutOff.
//   - N8: TestConnLimitLateRecordStillLetsEarlierCallsAnswer.
//   - N9: TestConnLimitShutdownDuringARenewal.
//
// These drive the server over a real TCP socket, as rpc_test.go does, and
// reuse the helpers of rpc_test.go and shutdown_test.go.
//
// Safety (§9): every wait is bounded at sdBound, 5 s, or less; every server,
// connection, context and held handler is released in t.Cleanup; lower bounds
// on time are taken from a moment the server cannot precede, just before a
// send or a dial; where a test needs a connection idle just after its reply,
// it dials again every 50 ms for up to 5 s (clDialServed).

import (
	"context"
	"encoding/binary"
	"errors"
	"log/slog"
	"net"
	"sync"
	"testing"
	"time"

	"strata/internal/xdr"
)

// The three log records of ADR 0056 §6.
const (
	clMsgEvicted = "connection limit reached, closed the longest idle connection"
	clMsgRefused = "connection limit reached, refused a connection"
	clMsgIdle    = "idle connection closed"
)

// clProcHeld is the procedure clSplitHandler holds; every other is answered
// at once.
const clProcHeld = testProcNonIdem

// clRecord is one log record, as clHandler captured it.
type clRecord struct {
	level slog.Level
	msg   string
	attrs map[string]slog.Value
}

// clRecorder keeps every record the server logs, at every level.
type clRecorder struct {
	mu      sync.Mutex
	records []clRecord
}

// clHandler is a slog.Handler that captures records into a clRecorder.
type clHandler struct {
	rec   *clRecorder
	attrs []slog.Attr
}

var _ slog.Handler = (*clHandler)(nil)

func (h *clHandler) Enabled(context.Context, slog.Level) bool { return true }

func (h *clHandler) Handle(_ context.Context, r slog.Record) error {
	c := clRecord{level: r.Level, msg: r.Message, attrs: make(map[string]slog.Value)}
	for _, a := range h.attrs {
		c.attrs[a.Key] = a.Value.Resolve()
	}
	r.Attrs(func(a slog.Attr) bool {
		c.attrs[a.Key] = a.Value.Resolve()
		return true
	})
	h.rec.mu.Lock()
	h.rec.records = append(h.rec.records, c)
	h.rec.mu.Unlock()
	return nil
}

func (h *clHandler) WithAttrs(as []slog.Attr) slog.Handler {
	return &clHandler{rec: h.rec, attrs: append(append([]slog.Attr(nil), h.attrs...), as...)}
}

func (h *clHandler) WithGroup(string) slog.Handler { return h }

// matching returns the records with this level and message.
func (r *clRecorder) matching(level slog.Level, msg string) []clRecord {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []clRecord
	for _, c := range r.records {
		if c.level == level && c.msg == msg {
			out = append(out, c)
		}
	}
	return out
}

// await polls until at least want records match, or within passes, and
// returns the records that match. ADR 0056 §6 writes each record after lifeMu
// is released, so a record can follow the close the client sees.
func (r *clRecorder) await(level slog.Level, msg string, want int, within time.Duration) []clRecord {
	deadline := time.Now().Add(within)
	for {
		got := r.matching(level, msg)
		if len(got) >= want || !time.Now().Before(deadline) {
			return got
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// clExpectOneRecord asserts that exactly one record with this level and
// message is logged, within sdBound, and that it carries every key.
func clExpectOneRecord(t *testing.T, log *clRecorder, level slog.Level, msg string, keys []string, why string) clRecord {
	t.Helper()
	got := log.await(level, msg, 1, sdBound)
	if len(got) != 1 {
		t.Errorf("%d %v record(s) %q were logged, want exactly 1: %s", len(got), level, msg, why)
		if len(got) == 0 {
			return clRecord{}
		}
	}
	for _, k := range keys {
		if _, ok := got[0].attrs[k]; !ok {
			t.Errorf("the %v record %q has no key %q, want the keys %q (ADR 0056 §6): %s", level, msg, k, keys, why)
		}
	}
	return got[0]
}

// clServer is one server under test, serving on loopback.
type clServer struct {
	s    *Server
	addr string
	log  *clRecorder
}

// clServe makes a server whose log is captured at every level, registers h
// for testProg, lets set change its fields before Serve, and serves it on a
// random loopback port. Its cleanup opens g, if any, then shuts the server
// down under a 2 s context, cancels Serve's context and closes the listener.
func clServe(t *testing.T, h Handler, g *sdGate, set func(s *Server)) *clServer {
	t.Helper()
	rec := &clRecorder{}
	s := NewServer(slog.New(&clHandler{rec: rec}))
	s.Register(testProg, testVers, h)
	if set != nil {
		set(s)
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	served := make(chan struct{})
	go func() {
		defer close(served)
		s.Serve(ctx, ln)
	}()
	t.Cleanup(func() {
		if g != nil {
			g.open()
		}
		sctx, scancel := context.WithTimeout(context.Background(), 2*time.Second)
		_ = s.Shutdown(sctx)
		scancel()
		cancel()
		ln.Close()
		select {
		case <-served:
		case <-time.After(2 * time.Second):
		}
	})
	return &clServer{s: s, addr: ln.Addr().String(), log: rec}
}

// clSplitHandler holds every call of clProcHeld through g, and answers every
// other procedure at once with sdReplyBody. Every procedure is idempotent, so
// the duplicate request cache stays out of the way.
func clSplitHandler(g *sdGate) *testHandler {
	held := g.handler()
	return &testHandler{
		idempotent: func(uint32) bool { return true },
		call: func(ctx context.Context, proc uint32, cred Cred, args *xdr.Reader, res *xdr.Writer) error {
			if proc == clProcHeld {
				return held.call(ctx, proc, cred, args, res)
			}
			res.Uint32(sdReplyBody)
			return nil
		},
	}
}

// clSendQuietly writes rec and ignores any error: the server may already
// have closed the connection.
func clSendQuietly(conn net.Conn, rec []byte) {
	_ = conn.SetWriteDeadline(time.Now().Add(2 * time.Second))
	_, _ = conn.Write(rec)
}

// clTryCall dials addr, sends one call for testProcIdem and reads one reply
// record, all before deadline. On any failure it closes the connection.
func clTryCall(addr string, xid uint32, deadline time.Time) (net.Conn, []byte, error) {
	conn, err := net.DialTimeout("tcp", addr, time.Until(deadline))
	if err != nil {
		return nil, nil, err
	}
	if err := conn.SetWriteDeadline(deadline); err != nil {
		conn.Close()
		return nil, nil, err
	}
	if _, err := conn.Write(sdCall(xid)); err != nil {
		conn.Close()
		return nil, nil, err
	}
	rec, err := testTryReadReply(conn, time.Until(deadline))
	if err != nil {
		conn.Close()
		return nil, nil, err
	}
	return conn, rec, nil
}

// clDialServed is ADR 0056 §9's retry: a client can read a reply a moment
// before the server subtracts that call, so a new connection may be refused
// for that moment. It dials again every 50 ms, for up to sdBound, until a
// connection answers a call with SUCCESS and sdReplyBody, and fails only if
// none does. The connection it returns is closed in t.Cleanup.
func clDialServed(t *testing.T, addr string, xid uint32, what string) net.Conn {
	t.Helper()
	deadline := time.Now().Add(sdBound)
	attempts := 0
	var last error
	for time.Now().Before(deadline) {
		attempts++
		conn, rec, err := clTryCall(addr, xid, deadline)
		if err == nil {
			t.Cleanup(func() { conn.Close() })
			stat, body := testReplyHeader(t, rec, xid)
			if stat != testAcceptSuccess {
				t.Fatalf("%s: accept_stat = %d, want SUCCESS(%d)", what, stat, testAcceptSuccess)
			}
			if got := body.Uint32(); got != sdReplyBody {
				t.Errorf("%s: the reply carries %#x, want the handler's %#x", what, got, sdReplyBody)
			}
			return conn
		}
		last = err
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("%s: no connection was served in %v (%d attempt(s), the last ended with %v), want one served, "+
		"dialling again every 50 ms (ADR 0056 §9)", what, sdBound, attempts, last)
	return nil
}

// clWaitClosed waits until conn reads end of file, or an error other than
// its read deadline, no later than until, and returns when that happened. A
// byte that arrives first, or a read that reaches until, fails the test, and
// then ok is false.
func clWaitClosed(t *testing.T, conn net.Conn, until time.Time, why string) (at time.Time, ok bool) {
	t.Helper()
	if err := conn.SetReadDeadline(until); err != nil {
		t.Errorf("setting a read deadline: %v", err)
		return time.Now(), false
	}
	buf := make([]byte, 512)
	n, err := conn.Read(buf)
	at = time.Now()
	if n > 0 {
		t.Errorf("%d byte(s) arrived (%x) where the connection should have closed with nothing more: %s",
			n, buf[:n], why)
		return at, false
	}
	var nerr net.Error
	if err == nil || (errors.As(err, &nerr) && nerr.Timeout()) {
		t.Errorf("the connection was still open at the end of its window (read: %v), want end of file or an "+
			"error: %s", err, why)
		return at, false
	}
	return at, true
}

// clAwaitDraining polls the server state, in a hold of lifeMu, until it is
// serverDraining, for up to sdBound (ADR 0056 §9).
func clAwaitDraining(t *testing.T, s *Server) {
	t.Helper()
	deadline := time.Now().Add(sdBound)
	for {
		s.lifeMu.Lock()
		st := s.serverState.State()
		s.lifeMu.Unlock()
		if st == serverDraining {
			return
		}
		if !time.Now().Before(deadline) {
			t.Fatalf("the server state is %v %v after Shutdown started, want %v", st, sdBound, serverDraining)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// clConnPhase returns how many connections are registered and, if any is,
// the state of one of them. It takes the connection under lifeMu, releases
// lifeMu, and only then locks the connection's writeMu to read its state, so
// that the two locks are never held together.
func clConnPhase(s *Server) (connPhase, int) {
	var c *rpcConn
	s.lifeMu.Lock()
	n := len(s.conns)
	for rc := range s.conns {
		c = rc
	}
	s.lifeMu.Unlock()
	if c == nil {
		var zero connPhase
		return zero, n
	}
	c.writeMu.Lock()
	st := c.connState.State()
	c.writeMu.Unlock()
	return st, n
}

// clAwaitConnDraining polls every 10 ms, for up to sdBound, until the one
// registered connection is connDraining, that is, until its read loop has
// ended and fired connStopRead (ADR 0056 §4; §9, N9).
func clAwaitConnDraining(t *testing.T, s *Server) {
	t.Helper()
	deadline := time.Now().Add(sdBound)
	for {
		st, n := clConnPhase(s)
		if n != 1 {
			t.Fatalf("%d connection(s) are registered while the held call is outstanding, want exactly 1: a "+
				"connection stays registered until its admitted calls are answered (ADR 0033 §4; ADR 0056 §9, N9)", n)
		}
		if st == connDraining {
			return
		}
		if st != connOpen {
			t.Fatalf("the connection's state is %v while its held call is outstanding, want %v (ADR 0033 §4; ADR "+
				"0056 §9, N9)", st, connDraining)
		}
		if !time.Now().Before(deadline) {
			t.Fatalf("the connection is still %v %v after the server became %v, want %v: a renewal while a call "+
				"is outstanding must not undo Shutdown's deadline, so the read loop ends (ADR 0056 §4, \"Why each "+
				"deadline is set holding lifeMu\"; §9, N9)", st, sdBound, serverDraining, connDraining)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// TestConnLimitValues is ADR 0056 §9, N1 (§1): NewServer sets maxConns to 64
// and idleTimeout to 6 minutes.
func TestConnLimitValues(t *testing.T) {
	s := NewServer(slog.New(&clHandler{rec: &clRecorder{}}))
	if s.maxConns != 64 {
		t.Errorf("NewServer set maxConns = %d, want 64: ADR 0056 §1 fixes it (§9, N1)", s.maxConns)
	}
	if s.idleTimeout != 6*time.Minute {
		t.Errorf("NewServer set idleTimeout = %v, want %v: ADR 0056 §1 fixes it (§9, N1)", s.idleTimeout,
			6*time.Minute)
	}
}

// TestConnLimitRefusesWhenNoConnectionIsIdle is ADR 0056 §9, N3 (§2 step 4,
// §6): with maxConns registered and each with a call outstanding, a new
// connection is closed unread, its call is never executed and one refusal
// record is logged. The held calls are still answered, and once they are, a
// new connection is served.
func TestConnLimitRefusesWhenNoConnectionIsIdle(t *testing.T) {
	const xidA, xidB, xidC, xidD uint32 = 0x5631, 0x5632, 0x5633, 0x5634
	g := newSDGate()
	srv := clServe(t, g.handler(), g, func(s *Server) { s.maxConns = 2 })

	connA := testDial(t, srv.addr)
	testSend(t, connA, sdCall(xidA))
	g.waitEntered(t, "N3: the call on A")

	connB := testDial(t, srv.addr)
	testSend(t, connB, sdCall(xidB))
	g.waitEntered(t, "N3: the call on B")

	connC := testDial(t, srv.addr)
	clSendQuietly(connC, sdCall(xidC))
	sdExpectClosed(t, connC, sdBound, "N3: with 2 connections registered, each with a call outstanding, a third "+
		"is closed unread (ADR 0056 §2 step 4; §9, N3)")

	time.Sleep(200 * time.Millisecond)
	if n := g.calls.Load(); n != 2 {
		t.Errorf("the handler was entered %d time(s), want exactly 2: the refused connection's call is never "+
			"executed (ADR 0056 §2 step 4; §9, N3)", n)
	}
	clExpectOneRecord(t, srv.log, slog.LevelWarn, clMsgRefused, []string{"peer", "limit"},
		"N3: one refusal (ADR 0056 §6; §9, N3)")

	g.open()
	sdWantReply(t, connA, xidA, "N3: A's held call, released, is answered (ADR 0056 §9, N3)")
	sdWantReply(t, connB, xidB, "N3: B's held call, released, is answered (ADR 0056 §9, N3)")

	clDialServed(t, srv.addr, xidD, "N3: a fourth connection, made after both replies (ADR 0056 §2 step 3; §9, N3)")
}

// TestConnLimitVictimHasNoCallOutstanding is ADR 0056 §9, N4 (§2 step 3, §3):
// the victim is chosen among connections with no call outstanding. A, older
// and with an earlier last activity but with a call held, stays; B, idle, is
// closed to make room for C.
func TestConnLimitVictimHasNoCallOutstanding(t *testing.T) {
	const xidA, xidB, xidC uint32 = 0x5641, 0x5642, 0x5643
	g := newSDGate()
	srv := clServe(t, clSplitHandler(g), g, func(s *Server) { s.maxConns = 2 })

	connA := testDial(t, srv.addr)
	testSend(t, connA, testCallRecord(xidA, testProg, testVers, clProcHeld, nil))
	g.waitEntered(t, "N4: the call on A")

	time.Sleep(50 * time.Millisecond)
	connB := testDial(t, srv.addr)
	testSend(t, connB, sdCall(xidB))
	sdWantReply(t, connB, xidB, "N4: B's call is answered at once (ADR 0056 §9, N4)")

	clDialServed(t, srv.addr, xidC, "N4: C, made while A has a call outstanding and B is idle (ADR 0056 §2 step 3; "+
		"§9, N4)")

	sdExpectClosed(t, connB, sdBound, "N4: B, the only registered connection with no call outstanding, is the "+
		"victim (ADR 0056 §2 step 3, §3; §9, N4)")

	g.open()
	sdWantReply(t, connA, xidA, "N4: A has a call outstanding, so it is never the victim, though its last "+
		"activity is earlier; its call, released, is answered (ADR 0056 §2 step 3; §9, N4)")

	r := clExpectOneRecord(t, srv.log, slog.LevelWarn, clMsgEvicted, []string{"peer", "idle", "limit"},
		"N4: one eviction (ADR 0056 §6; §9, N4)")
	if v, ok := r.attrs["peer"]; ok {
		if got, want := v.String(), connB.LocalAddr().String(); got != want {
			t.Errorf("the eviction record's peer = %q, want B's address %q: peer is the victim's remote address "+
				"(ADR 0056 §6; §9, N4)", got, want)
		}
	}
}

// TestConnLimitIdleConnectionCloses is ADR 0056 §9, N5 (§3, §4 case 4, §6): a
// connection with no call outstanding, and no record read or reply written,
// for idleTimeout is closed.
func TestConnLimitIdleConnectionCloses(t *testing.T) {
	const idle = 300 * time.Millisecond
	const window = 3300 * time.Millisecond

	// N5 (a): after a call and its reply.
	t.Run("AfterAReply", func(t *testing.T) {
		const xid uint32 = 0x5651
		g := newSDGate()
		g.open()
		srv := clServe(t, g.handler(), g, func(s *Server) { s.idleTimeout = idle })
		conn := testDial(t, srv.addr)

		start := time.Now()
		testSend(t, conn, sdCall(xid))
		sdWantReply(t, conn, xid, "N5 (a): the call is answered (ADR 0056 §9, N5)")

		at, ok := clWaitClosed(t, conn, start.Add(window), "N5 (a): a connection idle for idleTimeout after its "+
			"reply is closed (ADR 0056 §4 case 4; §9, N5)")
		if ok {
			if d := at.Sub(start); d < idle {
				t.Errorf("the connection closed %v after its call was sent, want no sooner than %v: its last "+
					"activity is its reply, which comes after the send (ADR 0056 §3, §4; §9, N5)", d, idle)
			}
		}
		clExpectOneRecord(t, srv.log, slog.LevelDebug, clMsgIdle, []string{"peer", "idle"},
			"N5 (a): one idle close (ADR 0056 §6; §9, N5)")
	})

	// N5 (b): a connection that never sends.
	t.Run("SilentAfterDial", func(t *testing.T) {
		g := newSDGate()
		g.open()
		srv := clServe(t, g.handler(), g, func(s *Server) { s.idleTimeout = idle })

		start := time.Now()
		conn := testDial(t, srv.addr)

		at, ok := clWaitClosed(t, conn, start.Add(window), "N5 (b): a connection that sends nothing for "+
			"idleTimeout after its dial is closed (ADR 0056 §4 case 4; §9, N5)")
		if ok {
			if d := at.Sub(start); d < idle {
				t.Errorf("the connection closed %v after its dial, want no sooner than %v: its last activity is "+
					"its registration, which comes after the dial (ADR 0056 §3, §4; §9, N5)", d, idle)
			}
		}
	})
}

// TestConnLimitCallOutstandingKeepsTheConnection is ADR 0056 §9, N6 (§4 case
// 2, case 3): a connection with a call outstanding is not closed, however long
// the call takes; once its reply is written, the reply is its last activity.
func TestConnLimitCallOutstandingKeepsTheConnection(t *testing.T) {
	const idle = 200 * time.Millisecond
	const xid uint32 = 0x5661
	g := newSDGate()
	srv := clServe(t, g.handler(), g, func(s *Server) { s.idleTimeout = idle })
	conn := testDial(t, srv.addr)

	testSend(t, conn, sdCall(xid))
	g.waitEntered(t, "N6: the held call")

	if err := conn.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatalf("setting a read deadline: %v", err)
	}
	buf := make([]byte, 512)
	n, err := conn.Read(buf)
	var nerr net.Error
	if n > 0 || !errors.As(err, &nerr) || !nerr.Timeout() {
		t.Fatalf("while a call was held for 1 s with idleTimeout %v, a read gave %d byte(s) and %v, want it to "+
			"time out with no byte: a call outstanding renews the deadline, so the connection stays open (ADR 0056 "+
			"§4 case 2; §9, N6)", idle, n, err)
	}

	released := time.Now()
	g.open()
	sdWantReply(t, conn, xid, "N6: the held call, released, is answered (ADR 0056 §9, N6)")

	at, ok := clWaitClosed(t, conn, released.Add(3200*time.Millisecond), "N6: once its reply is written and "+
		"nothing more comes, the connection is idle and closes (ADR 0056 §4 case 4; §9, N6)")
	if ok {
		if d := at.Sub(released); d < idle {
			t.Errorf("the connection closed %v after the call was released, want no sooner than %v: the reply, "+
				"written after the release, is activity (ADR 0056 §3, §4 case 3; §9, N6)", d, idle)
		}
	}
}

// clReadResult is what one Read returned, and when.
type clReadResult struct {
	n   int
	err error
	at  time.Time
}

// TestConnLimitTrickledRecordIsCutOff is ADR 0056 §9, N7 (§4, "A deadline,
// after at least one byte of the record"): a record must arrive whole within
// idleTimeout of the start of the wait for it, so one trickled in a byte at a
// time is cut off and never executed.
//
// It sends at most 63 of the 64 bytes its header claims, so the record never
// completes even if the server does not cut it off.
func TestConnLimitTrickledRecordIsCutOff(t *testing.T) {
	const idle = 300 * time.Millisecond
	g := newSDGate()
	g.open()
	srv := clServe(t, g.handler(), g, func(s *Server) { s.idleTimeout = idle })

	start := time.Now()
	conn := testDial(t, srv.addr)
	until := start.Add(3300 * time.Millisecond)

	done := make(chan clReadResult, 1)
	go func() {
		var r clReadResult
		if r.err = conn.SetReadDeadline(until); r.err == nil {
			buf := make([]byte, 512)
			r.n, r.err = conn.Read(buf)
		}
		r.at = time.Now()
		done <- r
	}()

	_ = conn.SetWriteDeadline(start.Add(sdBound))
	var hdr [4]byte
	binary.BigEndian.PutUint32(hdr[:], 0x80000000|64)
	_, _ = conn.Write(hdr[:])

	var res clReadResult
	got := false
	for sent := 0; sent < 63 && !got; sent++ {
		select {
		case res = <-done:
			got = true
		case <-time.After(50 * time.Millisecond):
			_, _ = conn.Write([]byte{0})
		}
	}
	if !got {
		select {
		case res = <-done:
		case <-time.After(time.Until(until) + time.Second):
			t.Fatalf("the client's read did not return by its own deadline")
		}
	}

	var nerr net.Error
	switch {
	case res.n > 0:
		t.Errorf("%d byte(s) arrived on a connection whose only record never completed, want none (ADR 0056 §4; §9, "+
			"N7)", res.n)
	case res.err == nil || (errors.As(res.err, &nerr) && nerr.Timeout()):
		t.Errorf("the connection was still open 3.3 s after its dial (read: %v), want it closed: a record must "+
			"arrive whole within idleTimeout %v of the start of the wait for it (ADR 0056 §4; §9, N7)", res.err, idle)
	default:
		if d := res.at.Sub(start); d < idle {
			t.Errorf("the connection closed %v after its dial, want no sooner than %v: the deadline is set after the "+
				"connection is accepted (ADR 0056 §4; §9, N7)", d, idle)
		}
	}

	time.Sleep(100 * time.Millisecond)
	if n := g.calls.Load(); n != 0 {
		t.Errorf("the handler was entered %d time(s), want never: the trickled record never arrived whole (ADR 0056 "+
			"§4; §9, N7)", n)
	}
}

// TestConnLimitLateRecordStillLetsEarlierCallsAnswer is ADR 0056 §9, N8 (§4,
// "Where the loop ends"): a record that does not arrive in time ends reading,
// but the connection still answers the call it admitted before, then closes.
func TestConnLimitLateRecordStillLetsEarlierCallsAnswer(t *testing.T) {
	const xid uint32 = 0x5681
	g := newSDGate()
	srv := clServe(t, g.handler(), g, func(s *Server) { s.idleTimeout = 300 * time.Millisecond })
	conn := testDial(t, srv.addr)

	testSend(t, conn, sdCall(xid))
	g.waitEntered(t, "N8: the held call")

	partial := make([]byte, 5)
	binary.BigEndian.PutUint32(partial[:4], 0x80000000|64)
	testSend(t, conn, partial)

	time.Sleep(time.Second)
	g.open()
	sdWantReply(t, conn, xid, "N8: a connection whose next record did not arrive in time still answers every "+
		"call it admitted before (ADR 0056 §4; §9, N8)")
	sdExpectClosed(t, conn, sdBound, "N8: after answering its admitted call, a connection that stopped reading "+
		"closes (ADR 0056 §4; §9, N8)")

	if n := g.calls.Load(); n != 1 {
		t.Errorf("the handler was entered %d time(s), want exactly 1: the second record never arrived whole (ADR "+
			"0056 §4; §9, N8)", n)
	}
}

// TestConnLimitShutdownDuringARenewal is ADR 0056 §9, N9 (§4, "Why each
// deadline is set holding lifeMu"): a connection that renews its deadline
// while a call is outstanding does not undo Shutdown's deadline. Before the
// second call is sent, the read loop must already have ended: the one
// registered connection is connDraining, not connOpen. So a renewal that
// skipped the Serving check, and only relied on admit refusing the second
// call, fails here. A call sent after shutdown began is neither executed nor
// answered, the held call may be answered, and Shutdown returns nil.
func TestConnLimitShutdownDuringARenewal(t *testing.T) {
	const first, second uint32 = 0x5691, 0x5692
	g := newSDGate()
	srv := clServe(t, g.handler(), g, func(s *Server) { s.idleTimeout = 100 * time.Millisecond })
	conn := testDial(t, srv.addr)

	testSend(t, conn, sdCall(first))
	g.waitEntered(t, "N9: the held call")
	time.Sleep(500 * time.Millisecond)

	ch := sdStartShutdown(srv.s, sdBound)
	clAwaitDraining(t, srv.s)
	time.Sleep(300 * time.Millisecond)
	clAwaitConnDraining(t, srv.s)

	clSendQuietly(conn, sdCall(second))
	released := time.Now()
	g.open()

	recs, end := sdReadUntilClosed(t, conn, sdBound, "N9: the connection drains its admitted call and closes "+
		"(ADR 0033 §4; ADR 0056 §4; §9, N9)")
	for i, rec := range recs {
		if len(rec) >= 4 && binary.BigEndian.Uint32(rec[:4]) == second {
			t.Errorf("record %d answers xid %d, the call sent after shutdown began, want no record for it (ADR 0056 "+
				"§4; §9, N9)", i, second)
		}
	}
	if len(recs) > 1 {
		t.Errorf("the connection gave %d complete records, want at most one, the first call's (ADR 0056 §9, N9)",
			len(recs))
	}
	if len(recs) == 1 {
		if stat, _ := testReplyHeader(t, recs[0], first); stat != testAcceptSuccess {
			t.Errorf("accept_stat of the reply to xid %d = %d, want SUCCESS(%d) (ADR 0056 §9, N9)", first, stat,
				testAcceptSuccess)
		}
	}
	t.Logf("N9: %d complete record(s), then the connection ended with %v", len(recs), end)

	if n := g.calls.Load(); n != 1 {
		t.Errorf("the handler was entered %d time(s), want exactly 1: a call sent after shutdown began is never "+
			"executed (ADR 0033 §1; ADR 0056 §4; §9, N9)", n)
	}

	r := sdAwait(t, ch, sdBound, "N9: Shutdown")
	if r.err != nil {
		t.Errorf("Shutdown = %v, want nil (ADR 0033 §4 step 6; ADR 0056 §9, N9)", r.err)
	}
	if d := r.at.Sub(released); d > 2*time.Second {
		t.Errorf("Shutdown returned %v after the held call was released, want within 2 s (ADR 0056 §9, N9)", d)
	}
}
