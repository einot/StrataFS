package sunrpc

// Clean-room tests for ADR 0033, "A clean shutdown answers no call after its
// final commit"
// (docs/adr/0033-a-clean-shutdown-answers-no-call-after-its-final-commit.md),
// the internal/sunrpc block of §10, L1 to L8, written from §1, §2, §4 and §10
// without reading the implementation.
//
// Covered:
//   - L1: TestShutdownLifecycleTablesAndStrings.
//   - L2: TestShutdownDrainWaitsForAnAdmittedCall.
//   - L3: TestShutdownNeitherExecutesNorAnswersALateRecord.
//   - L4: TestShutdownClosesConnectionsAndCancelsCallsAtItsBound.
//   - L5: TestShutdownIsNotHeldByAnIdleConnection.
//   - L6: TestSecondShutdownAnswersErrShutdown.
//   - L7: TestServeContextDoesNotReachTheCalls.
//   - L8: TestShutdownOfAServerThatNeverServed.
//
// They sample NfsDurability's counterexamples against the code at 37be4f6:
// L3 is LateDispatch and AnsweredAfterFinal's first two steps (StopDispatch,
// Admit), and L2 and L7 are CancelledCall (a call that shutdown's context
// fails, answered with that failure).
//
// These drive the server over a real TCP socket, as rpc_test.go does, and
// reuse its helpers: testHandler, testCallRecord, testDial, testSend,
// testTryReadReply and testReplyHeader.
//
// Safety (§10): every wait is bounded at sdBound, 5 s, or less; every server,
// connection, context and held handler is released in t.Cleanup; nothing here
// is parallel.

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"strata/internal/fsm"
	"strata/internal/xdr"
)

// sdBound is the longest any one wait in this file lasts (ADR 0033 §10,
// Safety).
const sdBound = 5 * time.Second

// sdReplyBody is the result the gated handler writes once it is released.
const sdReplyBody uint32 = 0x0033

// sdGate makes a handler whose Call signals that it was entered, handing over
// its context, and then blocks until the test opens the gate.
type sdGate struct {
	entered chan context.Context
	release chan struct{}
	once    sync.Once
	calls   atomic.Int32
}

func newSDGate() *sdGate {
	return &sdGate{entered: make(chan context.Context, 16), release: make(chan struct{})}
}

// open releases every call held now and every call made later. It may be
// called more than once.
func (g *sdGate) open() {
	g.once.Do(func() { close(g.release) })
}

// handler returns a Handler for testProg whose every procedure is idempotent,
// so the duplicate request cache stays out of the way, and whose Call counts
// itself, signals, waits for the gate and writes sdReplyBody.
func (g *sdGate) handler() *testHandler {
	return &testHandler{
		idempotent: func(uint32) bool { return true },
		call: func(ctx context.Context, _ uint32, _ Cred, _ *xdr.Reader, res *xdr.Writer) error {
			g.calls.Add(1)
			select {
			case g.entered <- ctx:
			default:
			}
			<-g.release
			res.Uint32(sdReplyBody)
			return nil
		},
	}
}

// waitEntered waits for the next call to enter the handler and returns its
// context.
func (g *sdGate) waitEntered(t *testing.T, what string) context.Context {
	t.Helper()
	select {
	case ctx := <-g.entered:
		return ctx
	case <-time.After(sdBound):
		t.Fatalf("%s: the handler was not entered within %v", what, sdBound)
		return nil
	}
}

// sdServer is one server under test, serving on loopback.
type sdServer struct {
	s           *Server
	addr        string
	cancelServe context.CancelFunc
}

// sdServe registers h for testProg and serves it on a random loopback port.
// Its cleanup opens g, if any, then shuts the server down under a 2 s
// context, cancels Serve's context and closes the listener.
func sdServe(t *testing.T, h Handler, g *sdGate) *sdServer {
	t.Helper()
	s := NewServer(slog.New(slog.NewTextHandler(io.Discard, nil)))
	s.Register(testProg, testVers, h)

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
	return &sdServer{s: s, addr: ln.Addr().String(), cancelServe: cancel}
}

// sdShutdownResult is what one Shutdown returned, and when.
type sdShutdownResult struct {
	err      error
	at       time.Time
	panicked bool
}

// sdStartShutdown runs s.Shutdown in its own goroutine, under a context with
// a timeout of d made there, and delivers what it returned.
func sdStartShutdown(s *Server, d time.Duration) <-chan sdShutdownResult {
	ch := make(chan sdShutdownResult, 1)
	go func() {
		defer func() {
			if r := recover(); r != nil {
				ch <- sdShutdownResult{err: fmt.Errorf("Shutdown panicked: %v", r), at: time.Now(), panicked: true}
			}
		}()
		ctx, cancel := context.WithTimeout(context.Background(), d)
		defer cancel()
		err := s.Shutdown(ctx)
		ch <- sdShutdownResult{err: err, at: time.Now()}
	}()
	return ch
}

// sdAwait waits up to within for a Shutdown started by sdStartShutdown.
func sdAwait(t *testing.T, ch <-chan sdShutdownResult, within time.Duration, what string) sdShutdownResult {
	t.Helper()
	select {
	case r := <-ch:
		if r.panicked {
			t.Fatalf("%s: %v", what, r.err)
		}
		return r
	case <-time.After(within):
		t.Fatalf("%s has not returned within %v", what, within)
		return sdShutdownResult{}
	}
}

// sdExpectClosed asserts that conn reads end of file, or an error other than
// its read deadline, within the given time, and that no byte arrives first.
func sdExpectClosed(t *testing.T, conn net.Conn, within time.Duration, why string) {
	t.Helper()
	if err := conn.SetReadDeadline(time.Now().Add(within)); err != nil {
		t.Errorf("setting a read deadline: %v", err)
		return
	}
	buf := make([]byte, 512)
	n, err := conn.Read(buf)
	if n > 0 {
		t.Errorf("%d byte(s) arrived (%x) where the connection should have closed with nothing more: %s",
			n, buf[:n], why)
		return
	}
	var nerr net.Error
	if err == nil || (errors.As(err, &nerr) && nerr.Timeout()) {
		t.Errorf("the connection was still open after %v (read: %v), want end of file or an error: %s",
			within, err, why)
	}
}

// sdReadUntilClosed reads complete reply records from conn until a read
// fails, within one deadline of within from now. End of file, a partial
// record and then an error (io.ErrUnexpectedEOF), and a reset all count as
// the connection having closed, and are returned as end; a read that only
// reaches the deadline fails the test, since the connection was still open.
// It reads at most sdMaxRecords records, so it cannot spin; more than one
// already fails every test that uses it.
func sdReadUntilClosed(t *testing.T, conn net.Conn, within time.Duration, what string) (records [][]byte, end error) {
	t.Helper()
	deadline := time.Now().Add(within)
	for len(records) < sdMaxRecords {
		left := time.Until(deadline)
		if left <= 0 {
			t.Errorf("%s: still open after %v with %d complete record(s) read, want it closed", what, within,
				len(records))
			return records, nil
		}
		rec, err := testTryReadReply(conn, left)
		if err != nil {
			var nerr net.Error
			if errors.As(err, &nerr) && nerr.Timeout() {
				t.Errorf("%s: still open after %v (read: %v), want end of file or an error other than the read's "+
					"deadline", what, within, err)
			}
			return records, err
		}
		records = append(records, rec)
	}
	return records, nil
}

// sdMaxRecords caps sdReadUntilClosed's loop.
const sdMaxRecords = 4

// sdCall is one call record for testProg's idempotent procedure.
func sdCall(xid uint32) []byte {
	return testCallRecord(xid, testProg, testVers, testProcIdem, nil)
}

// sdWantReply reads one reply on conn and checks that it answers xid,
// accepted, SUCCESS, with sdReplyBody.
func sdWantReply(t *testing.T, conn net.Conn, xid uint32, why string) {
	t.Helper()
	rec, err := testTryReadReply(conn, sdBound)
	if err != nil {
		t.Fatalf("reading the reply to xid %d: %v; want it answered: %s", xid, err, why)
	}
	stat, body := testReplyHeader(t, rec, xid)
	if stat != testAcceptSuccess {
		t.Fatalf("accept_stat of the reply to xid %d = %d, want SUCCESS(%d): %s", xid, stat, testAcceptSuccess, why)
	}
	if got := body.Uint32(); got != sdReplyBody {
		t.Errorf("the reply to xid %d carries %#x, want the handler's %#x: %s", xid, got, sdReplyBody, why)
	}
}

// TestShutdownLifecycleTablesAndStrings is ADR 0033 §10, L1: serverPhases is
// named "serverState" and has exactly §4's two edges, in order; connPhases is
// named "connState" and has exactly its three, in order; each constant's
// String is its bare name (docs/vocabulary.md V5), and an unnamed value's is
// "<type>(<n>)" (ADR 0014 §3).
func TestShutdownLifecycleTablesAndStrings(t *testing.T) {
	if got := serverPhases.Name(); got != "serverState" {
		t.Errorf("serverPhases.Name() = %q, want %q (ADR 0033 §4; §10, L1)", got, "serverState")
	}
	wantS := []fsm.Edge[serverPhase, serverEvent]{
		{From: serverServing, On: serverStopDispatch, To: serverDraining},
		{From: serverDraining, On: serverHalt, To: serverStopped},
	}
	gotS := serverPhases.Edges()
	if len(gotS) != len(wantS) {
		t.Errorf("serverPhases.Edges() = %v (length %d), want %v (length %d) (ADR 0033 §4; §10, L1)",
			gotS, len(gotS), wantS, len(wantS))
	} else {
		for i := range wantS {
			if gotS[i].From != wantS[i].From || gotS[i].On != wantS[i].On || gotS[i].To != wantS[i].To {
				t.Errorf("serverPhases.Edges()[%d] = %v --%v--> %v, want %v --%v--> %v (ADR 0033 §4; §10, L1)",
					i, gotS[i].From, gotS[i].On, gotS[i].To, wantS[i].From, wantS[i].On, wantS[i].To)
			}
		}
	}

	if got := connPhases.Name(); got != "connState" {
		t.Errorf("connPhases.Name() = %q, want %q (ADR 0033 §4; §10, L1)", got, "connState")
	}
	wantC := []fsm.Edge[connPhase, connEvent]{
		{From: connOpen, On: connStopRead, To: connDraining},
		{From: connDraining, On: connHangup, To: connClosed},
		{From: connOpen, On: connHangup, To: connClosed},
	}
	gotC := connPhases.Edges()
	if len(gotC) != len(wantC) {
		t.Errorf("connPhases.Edges() = %v (length %d), want %v (length %d) (ADR 0033 §4; §10, L1)",
			gotC, len(gotC), wantC, len(wantC))
	} else {
		for i := range wantC {
			if gotC[i].From != wantC[i].From || gotC[i].On != wantC[i].On || gotC[i].To != wantC[i].To {
				t.Errorf("connPhases.Edges()[%d] = %v --%v--> %v, want %v --%v--> %v (ADR 0033 §4; §10, L1)",
					i, gotC[i].From, gotC[i].On, gotC[i].To, wantC[i].From, wantC[i].On, wantC[i].To)
			}
		}
	}

	cases := []struct {
		expr string
		got  string
		want string
	}{
		{"serverServing.String()", serverServing.String(), "Serving"},
		{"serverDraining.String()", serverDraining.String(), "Draining"},
		{"serverStopped.String()", serverStopped.String(), "Stopped"},
		{"serverStopDispatch.String()", serverStopDispatch.String(), "StopDispatch"},
		{"serverHalt.String()", serverHalt.String(), "Halt"},
		{"connOpen.String()", connOpen.String(), "Open"},
		{"connDraining.String()", connDraining.String(), "Draining"},
		{"connClosed.String()", connClosed.String(), "Closed"},
		{"connStopRead.String()", connStopRead.String(), "StopRead"},
		{"connHangup.String()", connHangup.String(), "Hangup"},
		{"serverPhase(9).String()", serverPhase(9).String(), "serverPhase(9)"},
		{"serverEvent(9).String()", serverEvent(9).String(), "serverEvent(9)"},
		{"connPhase(9).String()", connPhase(9).String(), "connPhase(9)"},
		{"connEvent(9).String()", connEvent(9).String(), "connEvent(9)"},
	}
	for _, tc := range cases {
		if tc.got != tc.want {
			t.Errorf("%s = %q, want %q (ADR 0033 §4; §10, L1; ADR 0014 §3)", tc.expr, tc.got, tc.want)
		}
	}
}

// TestShutdownDrainWaitsForAnAdmittedCall is ADR 0033 §10, L2 (§2, §4): a call
// admitted before Shutdown is let answer. Shutdown waits for it, the call's
// context is not cancelled while it waits, the reply is written, and then the
// connection closes and Shutdown returns nil.
func TestShutdownDrainWaitsForAnAdmittedCall(t *testing.T) {
	g := newSDGate()
	srv := sdServe(t, g.handler(), g)
	conn := testDial(t, srv.addr)

	const xid uint32 = 0x3301
	testSend(t, conn, sdCall(xid))
	hctx := g.waitEntered(t, "L2: the call sent before Shutdown")

	ch := sdStartShutdown(srv.s, sdBound)
	time.Sleep(200 * time.Millisecond)
	select {
	case r := <-ch:
		t.Fatalf("Shutdown returned %v while an admitted call was still in its handler, want it to wait for "+
			"the call: the drain waits until every connection has closed, each after answering the calls it "+
			"admitted (ADR 0033 §2, §4; §10, L2)", r.err)
	default:
	}
	if err := hctx.Err(); err != nil {
		t.Errorf("200 ms into Shutdown, the held call's context is done (%v), want it live: only Halt, at the "+
			"drain's end, cancels the calls' context (ADR 0033 §4; §10, L2; NfsDurability's CancelledCall)", err)
	}

	released := time.Now()
	g.open()
	sdWantReply(t, conn, xid, "a call admitted before Shutdown is answered (ADR 0033 §1, §2; §10, L2)")

	r := sdAwait(t, ch, sdBound, "L2: Shutdown")
	if r.err != nil {
		t.Errorf("Shutdown = %v, want nil: every connection closed before its context was done (ADR 0033 §4 "+
			"step 6; §10, L2)", r.err)
	}
	if d := r.at.Sub(released); d > 2*time.Second {
		t.Errorf("Shutdown returned %v after the held call was released, want within 2 s (ADR 0033 §10, L2)", d)
	}
	sdExpectClosed(t, conn, 2*time.Second, "once its admitted call is answered the connection closes, and "+
		"nothing else is written on it (ADR 0033 §1, §4; §10, L2)")
}

// TestShutdownNeitherExecutesNorAnswersALateRecord is ADR 0033 §10, L3
// (revised after the review of eaad27e); Assumption 11 (§1, §4;
// NfsDurability's LateDispatch): once shutdown has begun, a record read on a
// connection that is draining is neither executed nor answered, and a
// connection accepted afterwards is closed unread. A, read until it ends,
// gives at most one complete record, and that one, if any, answers the first
// call: the late record is still unread when the server closes A, so the
// close may reset A and drop the first reply, which Assumption 11 accepts and
// this test only logs. The decisive check that the late record never ran is
// that the handler was entered exactly once.
func TestShutdownNeitherExecutesNorAnswersALateRecord(t *testing.T) {
	g := newSDGate()
	srv := sdServe(t, g.handler(), g)
	connA := testDial(t, srv.addr)
	connB := testDial(t, srv.addr)

	const first, late, onC uint32 = 0x3311, 0x3312, 0x3313
	testSend(t, connA, sdCall(first))
	g.waitEntered(t, "L3: the call on connection A")

	ch := sdStartShutdown(srv.s, sdBound)
	sdExpectClosed(t, connB, sdBound, "an idle connection closes once shutdown begins (ADR 0033 §1, §4; §10, "+
		"L3), which is how this test knows shutdown has begun")

	// A record sent after shutdown began, on a connection that is draining.
	testSend(t, connA, sdCall(late))

	// A connection that Serve, whose context is live, still accepts.
	connC := testDial(t, srv.addr)
	if err := connC.SetWriteDeadline(time.Now().Add(2 * time.Second)); err == nil {
		if _, err := connC.Write(sdCall(onC)); err != nil {
			t.Logf("L3: writing a call on connection C failed (%v); the server may already have closed it, "+
				"which §1 allows", err)
		}
	}

	g.open()

	recsA, endA := sdReadUntilClosed(t, connA, sdBound, "connection A, which drains its admitted call and then "+
		"closes (ADR 0033 §1, §4; §10, L3)")
	for i, rec := range recsA {
		if len(rec) >= 4 && binary.BigEndian.Uint32(rec[:4]) == late {
			t.Errorf("record %d on A answers xid %d, the call sent after shutdown began, want no record for it: a "+
				"record read after shutdown begins is never answered (ADR 0033 §1; §10, L3)", i, late)
		}
	}
	if len(recsA) > 1 {
		t.Errorf("A gave %d complete records before it ended, want at most one, the first call's: no record answers "+
			"the call sent after shutdown began (xid %d), and no reply is written after A closes (ADR 0033 §1, §4; "+
			"§10, L3)", len(recsA), late)
	}
	if len(recsA) >= 1 {
		stat, body := testReplyHeader(t, recsA[0], first)
		if stat != testAcceptSuccess {
			t.Errorf("accept_stat of A's reply to xid %d = %d, want SUCCESS(%d) (ADR 0033 §10, L3)", first, stat,
				testAcceptSuccess)
		}
		if got := body.Uint32(); got != sdReplyBody {
			t.Errorf("A's reply to xid %d carries %#x, want the handler's %#x (ADR 0033 §10, L3)", first, got,
				sdReplyBody)
		}
		t.Logf("L3: A's reply to the first call arrived whole; A then ended with %v", endA)
	} else {
		t.Logf("L3: A ended with %v before any complete record; the close reset it and dropped the reply, which "+
			"ADR 0033 Assumption 11 accepts", endA)
	}

	recsC, endC := sdReadUntilClosed(t, connC, sdBound, "connection C, accepted after shutdown began, which is "+
		"closed without a read (ADR 0033 §1, §4; §10, L3)")
	if len(recsC) != 0 {
		t.Errorf("C gave %d complete record(s), want none: a connection accepted after shutdown began is closed "+
			"without a read, and its call is never answered (ADR 0033 §1, §4; §10, L3)", len(recsC))
	}
	t.Logf("L3: C ended with %v", endC)

	r := sdAwait(t, ch, sdBound, "L3: Shutdown")
	if r.err != nil {
		t.Errorf("Shutdown = %v, want nil (ADR 0033 §4 step 6; §10, L3)", r.err)
	}
	if n := g.calls.Load(); n != 1 {
		t.Errorf("the handler was entered %d time(s), want exactly 1: no record read after shutdown begins is "+
			"executed (ADR 0033 §1; §10, L3; NfsDurability's LateDispatch)", n)
	}
}

// TestShutdownClosesConnectionsAndCancelsCallsAtItsBound is ADR 0033 §10, L4
// (§2, §4 steps 4 to 6): a call that outlives Shutdown's context is never
// answered; its connection is closed, the calls' context is cancelled after
// that, and Shutdown returns ctx.Err().
func TestShutdownClosesConnectionsAndCancelsCallsAtItsBound(t *testing.T) {
	g := newSDGate()
	srv := sdServe(t, g.handler(), g)
	conn := testDial(t, srv.addr)

	testSend(t, conn, sdCall(0x3321))
	hctx := g.waitEntered(t, "L4: the call that outlives the bound")

	start := time.Now()
	r := sdAwait(t, sdStartShutdown(srv.s, 300*time.Millisecond), sdBound, "L4: Shutdown with a 300 ms context")
	took := r.at.Sub(start)
	if !errors.Is(r.err, context.DeadlineExceeded) {
		t.Errorf("Shutdown with a 300 ms context, with a call that never returns = %v, want an error that "+
			"errors.Is matches to context.DeadlineExceeded: it returns ctx.Err() when the drain reaches its bound "+
			"(ADR 0033 §4 step 6; §10, L4)", r.err)
	}
	if took < 300*time.Millisecond {
		t.Errorf("Shutdown with a 300 ms context returned after %v, want no sooner than 300 ms (ADR 0033 §10, L4)",
			took)
	}
	if took > 3*time.Second {
		t.Errorf("Shutdown with a 300 ms context returned after %v, want within 3 s (ADR 0033 §10, L4)", took)
	}

	sdExpectClosed(t, conn, 2*time.Second, "at the bound every connection still open is closed, and a call "+
		"still running is never answered (ADR 0033 §2, §4 step 4; §10, L4)")

	select {
	case <-hctx.Done():
	case <-time.After(time.Second):
		t.Errorf("the held call's context is not done 1 s after Shutdown returned at its bound, want it " +
			"cancelled: Halt cancels the calls' context (ADR 0033 §4 step 5; §10, L4)")
	}

	g.open()
	time.Sleep(200 * time.Millisecond)
	sdExpectClosed(t, conn, 500*time.Millisecond, "released after the bound, the handler's reply is dropped, "+
		"never written (ADR 0033 §2, §4; §10, L4)")
}

// TestShutdownIsNotHeldByAnIdleConnection is ADR 0033 §10, L5 (§4 steps 2 and
// 3): a connection with nothing sent ends its blocked read at once, so it
// does not hold the drain.
func TestShutdownIsNotHeldByAnIdleConnection(t *testing.T) {
	g := newSDGate()
	srv := sdServe(t, g.handler(), g)
	conn := testDial(t, srv.addr)
	time.Sleep(100 * time.Millisecond) // let Serve accept it

	r := sdAwait(t, sdStartShutdown(srv.s, sdBound), time.Second, "L5: Shutdown with one idle connection")
	if r.err != nil {
		t.Errorf("Shutdown with one idle connection = %v, want nil (ADR 0033 §4; §10, L5)", r.err)
	}
	sdExpectClosed(t, conn, 2*time.Second, "the idle connection is closed by the drain (ADR 0033 §1, §4; §10, L5)")
}

// TestSecondShutdownAnswersErrShutdown is ADR 0033 §10, L6 (§4 step 1): a
// Shutdown made once shutdown has begun returns an error errors.Is matches to
// ErrShutdown, at once, both while the first is still draining and after it
// has returned; the first returns nil.
func TestSecondShutdownAnswersErrShutdown(t *testing.T) {
	g := newSDGate()
	srv := sdServe(t, g.handler(), g)
	connA := testDial(t, srv.addr)
	connB := testDial(t, srv.addr)

	testSend(t, connA, sdCall(0x3331))
	g.waitEntered(t, "L6: the held call")

	first := sdStartShutdown(srv.s, sdBound)
	sdExpectClosed(t, connB, sdBound, "an idle connection closes once shutdown begins (ADR 0033 §4; §10, L6)")

	r := sdAwait(t, sdStartShutdown(srv.s, sdBound), time.Second, "L6: a second Shutdown while the first drains")
	if !errors.Is(r.err, ErrShutdown) {
		t.Errorf("a second Shutdown while the first drains = %v, want an error errors.Is matches to ErrShutdown "+
			"(ADR 0033 §4 step 1; §10, L6)", r.err)
	}

	g.open()
	r1 := sdAwait(t, first, sdBound, "L6: the first Shutdown")
	if r1.err != nil {
		t.Errorf("the first Shutdown = %v, want nil (ADR 0033 §4 step 6; §10, L6)", r1.err)
	}

	r3 := sdAwait(t, sdStartShutdown(srv.s, sdBound), time.Second, "L6: a Shutdown after the first returned")
	if !errors.Is(r3.err, ErrShutdown) {
		t.Errorf("a Shutdown after the first returned = %v, want an error errors.Is matches to ErrShutdown "+
			"(ADR 0033 §4 step 1; §10, L6)", r3.err)
	}
}

// TestServeContextDoesNotReachTheCalls is ADR 0033 §10, L7 (§4, "Serve keeps
// ADR 0016 §1's contract" and "The calls' context"; NfsDurability's
// CancelledCall): cancelling Serve's context only stops accepting; a call
// already running keeps a live context and is answered.
func TestServeContextDoesNotReachTheCalls(t *testing.T) {
	g := newSDGate()
	srv := sdServe(t, g.handler(), g)
	conn := testDial(t, srv.addr)

	const xid uint32 = 0x3341
	testSend(t, conn, sdCall(xid))
	hctx := g.waitEntered(t, "L7: the held call")

	srv.cancelServe()
	time.Sleep(200 * time.Millisecond)
	if err := hctx.Err(); err != nil {
		t.Errorf("200 ms after Serve's context was cancelled, the held call's context is done (%v), want it "+
			"live: calls run under the server's own context, which only Shutdown cancels (ADR 0033 §4; §10, L7)",
			err)
	}

	g.open()
	sdWantReply(t, conn, xid, "cancelling Serve's context neither stops a connection nor cancels a call (ADR "+
		"0033 §4; §10, L7)")
}

// TestShutdownOfAServerThatNeverServed is ADR 0033 §10, L8: with no
// connection ever registered, Shutdown has nothing to wait for and returns
// nil.
func TestShutdownOfAServerThatNeverServed(t *testing.T) {
	s := NewServer(slog.New(slog.NewTextHandler(io.Discard, nil)))
	r := sdAwait(t, sdStartShutdown(s, sdBound), time.Second, "L8: Shutdown on a server that never served")
	if r.err != nil {
		t.Errorf("Shutdown on a server that never served = %v, want nil (ADR 0033 §4 step 6; §10, L8)", r.err)
	}
}
