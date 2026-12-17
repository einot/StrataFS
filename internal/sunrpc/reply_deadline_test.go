package sunrpc

// Clean-room tests for ADR 0058, "A reply not written within 30 s closes its
// connection"
// (docs/adr/0058-a-reply-not-written-within-30-s-closes-its-connection.md),
// §7 W1 to W4, written from §1 to §5 and §7 without reading the
// implementation.
//
// Covered:
//   - W1: TestReplyDeadlineValue.
//   - W2: TestReplyDeadlineFreesTheConnectionPlace.
//   - W3: TestReplyDeadlineIsForEachReply.
//   - W4: TestReplyDeadlineDoesNotHoldTheDrain.
//
// These drive the server over a real TCP socket, as rpc_test.go does, and
// reuse the helpers of rpc_test.go, shutdown_test.go and connlimit_test.go.
//
// Safety (§7): every wait is bounded at sdBound, 5 s, or less; nothing here is
// parallel; every server and connection is released in t.Cleanup, and no
// handler here is held. Where a reply write must block, the client leaves
// 8 replies of 8 MiB, 64 MiB in all, unread, so that the write blocks on
// macOS and on Linux. Where a new connection may be refused, the test dials
// again every 50 ms for up to 5 s (wdDialServed).
//
// Expected red run (§7): against the code without the fix this file does not
// build, since writeTimeout does not exist. With only the field added, W1, W2
// and W4 fail and W3 passes.

import (
	"context"
	"log/slog"
	"net"
	"testing"
	"time"

	"strata/internal/xdr"
)

// wdMsgLate is the Warn record of ADR 0058 §4.
const wdMsgLate = "reply not written in time, closed the connection"

// The procedures of wdHandler.
const (
	wdProcEmpty uint32 = 0 // answers with an empty body
	wdProcBig   uint32 = 1 // answers with a body of wdBigBody bytes
)

// wdBigBody is the size of one large reply body, and wdBigCalls how many
// large calls a client leaves unanswered: 64 MiB of replies in all.
const (
	wdBigBody  = 8 << 20
	wdBigCalls = 8
)

// wdEmptyReplyLen is the length of a SUCCESS reply with an empty body: xid,
// 1, 0, the verifier 0, 0, and accept_stat 0, six uint32s.
const wdEmptyReplyLen = 24

// wdHandler answers wdProcEmpty with an empty body and wdProcBig with
// wdBigBody bytes written with res.Fixed, after waiting delay, if any. Every
// procedure is idempotent, so the duplicate request cache stays out of the
// way. Each wdProcBig call signals on entered.
type wdHandler struct {
	body    []byte
	delay   time.Duration
	entered chan struct{}
}

var _ Handler = (*wdHandler)(nil)

func newWDHandler(delay time.Duration) *wdHandler {
	return &wdHandler{
		body:    make([]byte, wdBigBody),
		delay:   delay,
		entered: make(chan struct{}, 2*wdBigCalls),
	}
}

func (h *wdHandler) HasProc(proc uint32) bool { return proc == wdProcEmpty || proc == wdProcBig }

func (h *wdHandler) Idempotent(uint32) bool { return true }

func (h *wdHandler) Call(_ context.Context, proc uint32, _ Cred, _ *xdr.Reader, res *xdr.Writer) error {
	if h.delay > 0 {
		time.Sleep(h.delay)
	}
	if proc == wdProcBig {
		select {
		case h.entered <- struct{}{}:
		default:
		}
		res.Fixed(h.body)
	}
	return nil
}

// wdWaitEntered waits, for up to sdBound in all, until n wdProcBig calls have
// entered h.
func wdWaitEntered(t *testing.T, h *wdHandler, n int, what string) {
	t.Helper()
	deadline := time.Now().Add(sdBound)
	for i := 0; i < n; i++ {
		select {
		case <-h.entered:
		case <-time.After(time.Until(deadline)):
			t.Fatalf("%s: %d of %d calls entered the handler within %v", what, i, n, sdBound)
		}
	}
}

// wdSendBig sends wdBigCalls wdProcBig calls on conn, with xids from first.
func wdSendBig(t *testing.T, conn net.Conn, first uint32) {
	t.Helper()
	for i := uint32(0); i < wdBigCalls; i++ {
		testSend(t, conn, testCallRecord(first+i, testProg, testVers, wdProcBig, nil))
	}
}

// wdCheckEmptyReply checks that rec answers xid, accepted, SUCCESS, with an
// empty body.
func wdCheckEmptyReply(t *testing.T, rec []byte, xid uint32, why string) {
	t.Helper()
	stat, _ := testReplyHeader(t, rec, xid)
	if stat != testAcceptSuccess {
		t.Fatalf("accept_stat of the reply to xid %d = %d, want SUCCESS(%d): %s", xid, stat, testAcceptSuccess, why)
	}
	if len(rec) != wdEmptyReplyLen {
		t.Errorf("the reply to xid %d is %d bytes, want %d, a SUCCESS reply with an empty body: %s", xid, len(rec),
			wdEmptyReplyLen, why)
	}
}

// wdTryEmptyCall dials addr, sends one wdProcEmpty call and reads one reply
// record, all before deadline. On any failure it closes the connection.
func wdTryEmptyCall(addr string, xid uint32, deadline time.Time) (net.Conn, []byte, error) {
	conn, err := net.DialTimeout("tcp", addr, time.Until(deadline))
	if err != nil {
		return nil, nil, err
	}
	if err := conn.SetWriteDeadline(deadline); err != nil {
		conn.Close()
		return nil, nil, err
	}
	if _, err := conn.Write(testCallRecord(xid, testProg, testVers, wdProcEmpty, nil)); err != nil {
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

// wdDialServed dials again every 50 ms, for up to sdBound, until a connection
// answers a wdProcEmpty call with SUCCESS and an empty body, and fails only
// if none does (ADR 0058 §7, after ADR 0056 §9). The connection it returns is
// closed in t.Cleanup.
func wdDialServed(t *testing.T, addr string, xid uint32, what string) net.Conn {
	t.Helper()
	deadline := time.Now().Add(sdBound)
	attempts := 0
	var last error
	for time.Now().Before(deadline) {
		attempts++
		conn, rec, err := wdTryEmptyCall(addr, xid, deadline)
		if err == nil {
			t.Cleanup(func() { conn.Close() })
			wdCheckEmptyReply(t, rec, xid, what)
			return conn
		}
		last = err
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("%s: no connection was served in %v (%d attempt(s), the last ended with %v), want one served, "+
		"dialling again every 50 ms (ADR 0058 §7)", what, sdBound, attempts, last)
	return nil
}

// wdCountMsg counts the records with this message, at every level.
func wdCountMsg(r *clRecorder, msg string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := 0
	for _, c := range r.records {
		if c.msg == msg {
			n++
		}
	}
	return n
}

// TestReplyDeadlineValue is ADR 0058 §7, W1 (§1): NewServer sets writeTimeout
// to 30 s.
func TestReplyDeadlineValue(t *testing.T) { // W1
	s := NewServer(slog.New(&clHandler{rec: &clRecorder{}}))
	if s.writeTimeout != 30*time.Second {
		t.Errorf("NewServer set writeTimeout = %v, want %v: ADR 0058 §1 fixes it (§7, W1)", s.writeTimeout,
			30*time.Second)
	}
}

// TestReplyDeadlineFreesTheConnectionPlace is ADR 0058 §7, W2, the done-when
// test (§2, §3, §4): with maxConns 1, a connection A that leaves 64 MiB of
// replies unread is closed once a reply write misses its deadline, so its
// place is freed and a new connection B is served. Exactly one Warn record
// is logged, with peer and timeout, and timeout is writeTimeout.
func TestReplyDeadlineFreesTheConnectionPlace(t *testing.T) { // W2
	const timeout = 300 * time.Millisecond
	const xidA, xidB uint32 = 0x5801, 0x5811
	h := newWDHandler(0)
	srv := clServe(t, h, nil, func(s *Server) {
		s.maxConns = 1
		s.writeTimeout = timeout
	})

	connA := testDial(t, srv.addr)
	wdSendBig(t, connA, xidA)
	// Every call of A is admitted, so each is outstanding until its reply is
	// written or dropped: A is never the idle victim of ADR 0056.
	wdWaitEntered(t, h, wdBigCalls, "W2: A's calls")

	wdDialServed(t, srv.addr, xidB, "W2: B, made while A leaves 64 MiB of replies unread with maxConns 1: a reply "+
		"write that misses writeTimeout closes A, and A's place is then free (ADR 0058 §2, §3; §7, W2)")

	// §4 writes the record after the close, so it can follow B's reply; wait
	// for it, then a little more, so that a second record would be seen.
	srv.log.await(slog.LevelWarn, wdMsgLate, 1, sdBound)
	time.Sleep(100 * time.Millisecond)
	got := srv.log.matching(slog.LevelWarn, wdMsgLate)
	if len(got) != 1 {
		t.Fatalf("%d Warn record(s) %q were logged, want exactly 1: one reply missed its deadline, and every "+
			"other reply on A fails on the closed socket (ADR 0058 §3, §4; §7, W2)", len(got), wdMsgLate)
	}
	r := got[0]
	for _, k := range []string{"peer", "timeout"} {
		if _, ok := r.attrs[k]; !ok {
			t.Errorf("the Warn record %q has no key %q, want the keys peer and timeout (ADR 0058 §4; §7, W2)",
				wdMsgLate, k)
		}
	}
	if v, ok := r.attrs["peer"]; ok {
		if got, want := v.String(), connA.LocalAddr().String(); got != want {
			t.Errorf("the Warn record's peer = %q, want A's address %q: peer is the connection's remote address "+
				"(ADR 0058 §4; §7, W2)", got, want)
		}
	}
	if v, ok := r.attrs["timeout"]; ok {
		if v.Kind() != slog.KindDuration {
			t.Errorf("the Warn record's timeout is of kind %v (%v), want a time.Duration (ADR 0058 §4; §7, W2)",
				v.Kind(), v)
		} else if d := v.Duration(); d != timeout {
			t.Errorf("the Warn record's timeout = %v, want writeTimeout, %v (ADR 0058 §4; §7, W2)", d, timeout)
		}
	}
}

// TestReplyDeadlineIsForEachReply is ADR 0058 §7, W3 (§2): the deadline is for
// each reply, from the start of its own write, not one for the connection.
// Ten replies, each 100 ms apart, take over 1 s in all with writeTimeout
// 300 ms, and every one is written.
func TestReplyDeadlineIsForEachReply(t *testing.T) { // W3
	const calls = 10
	const first uint32 = 0x5821
	h := newWDHandler(100 * time.Millisecond)
	srv := clServe(t, h, nil, func(s *Server) { s.writeTimeout = 300 * time.Millisecond })
	conn := testDial(t, srv.addr)

	start := time.Now()
	deadline := start.Add(sdBound)
	for i := uint32(0); i < calls; i++ {
		xid := first + i
		testSend(t, conn, testCallRecord(xid, testProg, testVers, wdProcEmpty, nil))
		rec, err := testTryReadReply(conn, time.Until(deadline))
		if err != nil {
			t.Fatalf("reading the reply to call %d of %d (xid %d), %v after the first was sent: %v; want every call "+
				"answered: each reply gets its own deadline from the start of its write (ADR 0058 §2; §7, W3)",
				i+1, calls, xid, time.Since(start), err)
		}
		wdCheckEmptyReply(t, rec, xid, "W3: each call is answered (ADR 0058 §2; §7, W3)")
	}
	if d := time.Since(start); d < time.Second {
		t.Errorf("the %d calls took %v in all, want at least 1 s: each handler call waits 100 ms (ADR 0058 §7, W3)",
			calls, d)
	}

	time.Sleep(100 * time.Millisecond)
	if n := wdCountMsg(srv.log, wdMsgLate); n != 0 {
		t.Errorf("%d record(s) %q were logged, want none: every reply was written within its own deadline (ADR 0058 "+
			"§2; §7, W3)", n, wdMsgLate)
	}
}

// TestReplyDeadlineDoesNotHoldTheDrain is ADR 0058 §7, W4 (§3, Consequences):
// a reply write that a client does not read no longer holds Shutdown's drain
// until its bound; it ends within writeTimeout of the write's start, and
// Shutdown returns nil.
func TestReplyDeadlineDoesNotHoldTheDrain(t *testing.T) { // W4
	const xid uint32 = 0x5831
	h := newWDHandler(0)
	srv := clServe(t, h, nil, func(s *Server) { s.writeTimeout = time.Second })
	conn := testDial(t, srv.addr)

	wdSendBig(t, conn, xid)
	sent := time.Now()
	wdWaitEntered(t, h, wdBigCalls, "W4: the connection's calls")
	time.Sleep(time.Until(sent.Add(300 * time.Millisecond)))

	start := time.Now()
	r := sdAwait(t, sdStartShutdown(srv.s, sdBound), sdBound, "W4: Shutdown with a 5 s context")
	if r.err != nil {
		t.Errorf("Shutdown = %v, want nil: the blocked reply write misses its 1 s deadline, the connection closes, "+
			"and the drain ends before Shutdown's context is done (ADR 0058 §3; §7, W4)", r.err)
	}
	if d := r.at.Sub(start); d > 2*time.Second {
		t.Errorf("Shutdown returned %v after its start, want within 2 s: a reply that a client does not read no "+
			"longer holds the drain (ADR 0058 §3; §7, W4)", d)
	}
}
