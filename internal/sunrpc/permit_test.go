package sunrpc

// Clean-room tests for the permits of a connection, ADR 0068 §8 ("Waiting
// calls leave room on their connection"), §13 ("The permits in
// internal/sunrpc") and §14, 11
// (docs/adr/0068-a-call-that-must-be-durable-waits-for-a-consistency-point-that-it-shares.md),
// written without reading the implementation.
//
// Covered:
//   - The numbers: TestPermitValues.
//   - A context without a call: TestPermitContextWithoutACall.
//   - The two limits: TestPermitLimits.
//   - Who gets a free permit: TestPermitOrder, TestPermitBulkLimitHoldsBackOnlyBulk
//     and TestPermitIsHandedToTheWaitingCall.
//   - The order of the results: TestPermitOrderOfResults.
//   - ReturnPermit: TestPermitReturn.
//   - The end of a call: TestPermitEndOfCallGivesItBack,
//     TestPermitStaysUntilTheReplyIsWritten, TestPermitOfADroppedReply and
//     TestPermitComesBackBeforeThePlace.
//   - Derived contexts: TestPermitDerivedContexts.
//   - A take that outlives its call: TestPermitTakeOutlivesItsCall.
//   - Two takes of one call: TestPermitTwoTakesOfOneCall.
//   - No permit leaks: TestPermitContextEndsAsItIsGiven and
//     TestPermitCallEndsAsItIsGiven.
//   - Each connection has its own: TestPermitConnectionsDoNotShare.
//   - §14, 11 with a handler that waits: TestPermitManyBulkCallsLeaveRoom.
//   - Shutdown: TestPermitShutdownWhileCallsWait.
//   - Everything at once: TestPermitStress.
//
// These drive the server over a real TCP socket, as rpc_test.go does, and
// reuse the helpers of rpc_test.go, shutdown_test.go, connlimit_test.go and
// reply_deadline_test.go. The handler hands the context of each call to the
// test, which then takes and returns permits for a call that it holds open.
//
// The probe permitTestProbe rests on the order that §13 fixes: with a context
// that has ended, TakePermit gives nil only to a call that has a permit. So it
// tells whether a call has one, without waiting and without taking any.
//
// Every wait here is bounded, and nothing here is parallel.

import (
	"context"
	"encoding/binary"
	"errors"
	"log/slog"
	"math/rand"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"strata/internal/xdr"
)

const (
	// permitTestProcHeld is held open until the test ends it.
	permitTestProcHeld uint32 = 0
	// permitTestProcRun and those after it go to the handler's run function.
	permitTestProcRun    uint32 = 1
	permitTestProcPlain  uint32 = 2
	permitTestProcCommit uint32 = 3
)

const (
	// permitTestSettle is how long a take gets to join the queue, after it
	// asked for the Done channel of its context.
	permitTestSettle = 20 * time.Millisecond
	// permitTestShort is the deadline of a take that must get no permit.
	permitTestShort = 50 * time.Millisecond
)

// permitTestEnd is how a held call ends.
type permitTestEnd int

const (
	permitTestReply permitTestEnd = iota
	permitTestError
	permitTestGarbage
	permitTestPanic
	permitTestBig
)

// permitTestCall is one call inside the handler.
type permitTestCall struct {
	ctx  context.Context
	proc uint32
	xid  uint32
	end  chan permitTestEnd
}

// finish lets the handler of a held call return. It is called once.
func (c *permitTestCall) finish(e permitTestEnd) { c.end <- e }

// permitTestHandler hands each held call to the test, and every other one to
// run. Every procedure is idempotent, so the duplicate request cache stays out
// of the way. The argument of each call is its xid.
type permitTestHandler struct {
	calls   chan *permitTestCall
	release chan struct{}
	once    sync.Once
	run     func(c *permitTestCall, res *xdr.Writer) error
	xid     atomic.Uint32
}

var _ Handler = (*permitTestHandler)(nil)

func (h *permitTestHandler) HasProc(uint32) bool { return true }

func (h *permitTestHandler) Idempotent(uint32) bool { return true }

func (h *permitTestHandler) Call(ctx context.Context, proc uint32, _ Cred, args *xdr.Reader, res *xdr.Writer) error {
	c := &permitTestCall{ctx: ctx, proc: proc, xid: args.Uint32(), end: make(chan permitTestEnd, 1)}
	if proc != permitTestProcHeld {
		return h.run(c, res)
	}
	select {
	case h.calls <- c:
	case <-h.release:
		return nil
	}
	e := permitTestReply
	select {
	case e = <-c.end:
	case <-h.release:
	}
	switch e {
	case permitTestError:
		return errors.New("permit test: the handler failed")
	case permitTestGarbage:
		return ErrGarbageArgs
	case permitTestPanic:
		panic("permit test: the handler panics")
	case permitTestBig:
		res.Fixed(make([]byte, wdBigBody))
	default:
		res.Uint32(sdReplyBody)
	}
	return nil
}

// open lets every held call return, now and later.
func (h *permitTestHandler) open() { h.once.Do(func() { close(h.release) }) }

// permitTestServe serves a permitTestHandler. If permits is not 0, it sets the
// two limits. Its cleanup lets every held call return before the server shuts
// down.
func permitTestServe(t *testing.T, permits, bulk int, run func(c *permitTestCall, res *xdr.Writer) error, set func(s *Server)) (*clServer, *permitTestHandler) {
	t.Helper()
	h := &permitTestHandler{
		calls:   make(chan *permitTestCall, 64),
		release: make(chan struct{}),
		run:     run,
	}
	srv := clServe(t, h, nil, func(s *Server) {
		if permits != 0 {
			s.maxPermits = permits
			s.maxBulkPermits = bulk
		}
		if set != nil {
			set(s)
		}
	})
	t.Cleanup(h.open)
	return srv, h
}

// permitTestConn is one client connection.
type permitTestConn struct {
	conn net.Conn
	h    *permitTestHandler
}

func permitTestDial(t *testing.T, srv *clServer, h *permitTestHandler) *permitTestConn {
	t.Helper()
	return &permitTestConn{conn: testDial(t, srv.addr), h: h}
}

// permitTestOne serves with these limits and dials one connection.
func permitTestOne(t *testing.T, permits, bulk int) *permitTestConn {
	t.Helper()
	srv, h := permitTestServe(t, permits, bulk, nil, nil)
	return permitTestDial(t, srv, h)
}

// permitTestRecord is one call whose argument is its xid.
func permitTestRecord(xid, proc uint32) []byte {
	var arg [4]byte
	binary.BigEndian.PutUint32(arg[:], xid)
	return testCallRecord(xid, testProg, testVers, proc, arg[:])
}

// send sends one call and returns its xid.
func (c *permitTestConn) send(t *testing.T, proc uint32) uint32 {
	t.Helper()
	xid := c.h.xid.Add(1)
	testSend(t, c.conn, permitTestRecord(xid, proc))
	return xid
}

// start sends one held call and waits until it is in its handler.
func (c *permitTestConn) start(t *testing.T) *permitTestCall {
	t.Helper()
	xid := c.send(t, permitTestProcHeld)
	select {
	case call := <-c.h.calls:
		if call.xid != xid {
			t.Fatalf("the handler was entered for xid %d, want %d, the only call sent", call.xid, xid)
		}
		return call
	case <-time.After(sdBound):
		t.Fatalf("the handler was not entered for xid %d within %v", xid, sdBound)
		return nil
	}
}

// startN is start, n times.
func (c *permitTestConn) startN(t *testing.T, n int) []*permitTestCall {
	t.Helper()
	calls := make([]*permitTestCall, n)
	for i := range calls {
		calls[i] = c.start(t)
	}
	return calls
}

// permitTestReadReply reads one reply before deadline. The body is its first
// uint32, and 0 if the call was not accepted with SUCCESS.
func permitTestReadReply(t *testing.T, conn net.Conn, deadline time.Time, what string) (xid, stat, body uint32) {
	t.Helper()
	rec, err := testTryReadReply(conn, time.Until(deadline))
	if err != nil {
		t.Fatalf("%s: reading a reply: %v", what, err)
	}
	if len(rec) < 4 {
		t.Fatalf("%s: a reply of %d bytes", what, len(rec))
	}
	xid = binary.BigEndian.Uint32(rec[:4])
	stat, r := testReplyHeader(t, rec, xid)
	if stat == testAcceptSuccess {
		body = r.Uint32()
	}
	return xid, stat, body
}

// permitTestCtx tells when somebody first asks for its Done channel. A take
// that waits until its context ends must ask.
type permitTestCtx struct {
	context.Context
	once  sync.Once
	asked chan struct{}
}

func (c *permitTestCtx) Done() <-chan struct{} {
	c.once.Do(func() { close(c.asked) })
	return c.Context.Done()
}

// permitTestTake is one TakePermit in its own goroutine. err is set before done
// is closed.
type permitTestTake struct {
	cancel context.CancelFunc
	done   chan struct{}
	err    error
}

// permitTestAsk starts a take, after before if that is not nil, and returns
// once the take waits on its context or has returned.
func permitTestAsk(t *testing.T, ctx context.Context, bulk bool, before func()) *permitTestTake {
	t.Helper()
	inner, cancel := context.WithCancel(ctx)
	t.Cleanup(cancel)
	w := &permitTestCtx{Context: inner, asked: make(chan struct{})}
	tk := &permitTestTake{cancel: cancel, done: make(chan struct{})}
	go func() {
		defer close(tk.done)
		if before != nil {
			before()
		}
		tk.err = TakePermit(w, bulk)
	}()
	select {
	case <-w.asked:
	case <-tk.done:
	case <-time.After(sdBound):
		t.Fatalf("a take neither returned nor asked for the Done channel of its context within %v, want it to wait "+
			"until its context ends (ADR 0068 §13)", sdBound)
	}
	return tk
}

// permitTestWait starts a take that must wait, and gives it time to join the
// queue.
func permitTestWait(t *testing.T, ctx context.Context, bulk bool, what string) *permitTestTake {
	t.Helper()
	tk := permitTestAsk(t, ctx, bulk, nil)
	time.Sleep(permitTestSettle)
	tk.pending(t, what)
	return tk
}

// pending checks that the take has not returned.
func (tk *permitTestTake) pending(t *testing.T, what string) {
	t.Helper()
	select {
	case <-tk.done:
		t.Fatalf("%s: the take returned %v, want it to wait still", what, tk.err)
	default:
	}
}

// want waits for the take and checks its result.
func (tk *permitTestTake) want(t *testing.T, want error, what string) {
	t.Helper()
	select {
	case <-tk.done:
	case <-time.After(sdBound):
		t.Fatalf("%s: the take has not returned within %v, want %v", what, sdBound, want)
	}
	if !errors.Is(tk.err, want) {
		t.Fatalf("%s: the take returned %v, want %v", what, tk.err, want)
	}
}

// permitTestGet takes a permit that must be free, or become free by itself.
func permitTestGet(t *testing.T, c *permitTestCall, bulk bool, what string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(c.ctx, sdBound)
	defer cancel()
	if err := TakePermit(ctx, bulk); err != nil {
		t.Fatalf("%s: TakePermit(bulk %v) = %v, want nil", what, bulk, err)
	}
}

// permitTestNone checks that a take gets no permit before its short deadline.
func permitTestNone(t *testing.T, c *permitTestCall, bulk bool, what string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(c.ctx, permitTestShort)
	defer cancel()
	if err := TakePermit(ctx, bulk); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("%s: TakePermit(bulk %v) with a deadline of %v = %v, want %v, since no permit is free for it", what,
			bulk, permitTestShort, err, context.DeadlineExceeded)
	}
}

// permitTestProbe is a take with a context that has ended: nil if the call has
// a permit, ErrCallEnded if it has ended, and else context.Canceled.
func permitTestProbe(c *permitTestCall) error {
	ctx, cancel := context.WithCancel(c.ctx)
	cancel()
	return TakePermit(ctx, false)
}

func permitTestWantProbe(t *testing.T, c *permitTestCall, want error, what string) {
	t.Helper()
	if err := permitTestProbe(c); !errors.Is(err, want) {
		t.Fatalf("%s: a take of the call with a context that has ended = %v, want %v (nil: it has a permit; %v: it "+
			"has none)", what, err, want, context.Canceled)
	}
}

// permitTestAwaitEnded waits until the call has ended. The client can read a
// reply a moment before that.
func permitTestAwaitEnded(t *testing.T, c *permitTestCall, what string) {
	t.Helper()
	deadline := time.Now().Add(sdBound)
	for {
		err := permitTestProbe(c)
		if errors.Is(err, ErrCallEnded) {
			return
		}
		if !time.Now().Before(deadline) {
			t.Fatalf("%s: %v after the handler was let go, a take of the call = %v, want %v", what, sdBound, err,
				ErrCallEnded)
		}
		time.Sleep(time.Millisecond)
	}
}

// permitTestWantAll checks that all permits of the connection can be taken, and
// not one more, of either class. It gives them back.
func permitTestWantAll(t *testing.T, c *permitTestConn, permits, bulk int, what string) {
	t.Helper()
	calls := c.startN(t, permits+2)
	for i := 0; i < bulk; i++ {
		permitTestGet(t, calls[i], true, what+": each bulk permit can be taken")
	}
	permitTestNone(t, calls[permits], true, what+": one bulk call more than the limit")
	for i := bulk; i < permits; i++ {
		permitTestGet(t, calls[i], false, what+": each other permit can be taken")
	}
	permitTestNone(t, calls[permits+1], false, what+": one call more than there are permits")
	for _, call := range calls {
		call.finish(permitTestReply)
	}
	for _, call := range calls {
		permitTestAwaitEnded(t, call, what)
	}
}

// TestPermitValues is ADR 0068 §13: a connection has 48 permits, and bulk calls
// have at most 32 of them. The 64 calls of a connection stay.
func TestPermitValues(t *testing.T) {
	s := NewServer(slog.New(&clHandler{rec: &clRecorder{}}))
	if s.maxPermits != 48 {
		t.Errorf("NewServer set maxPermits = %d, want 48 (ADR 0068 §13)", s.maxPermits)
	}
	if s.maxBulkPermits != 32 {
		t.Errorf("NewServer set maxBulkPermits = %d, want 32 (ADR 0068 §13)", s.maxBulkPermits)
	}
	if s.maxInFlight != 64 {
		t.Errorf("NewServer set maxInFlight = %d, want 64 (ADR 0068 §8)", s.maxInFlight)
	}
	if got, want := ErrCallEnded.Error(), "sunrpc: the call has ended"; got != want {
		t.Errorf("ErrCallEnded = %q, want %q (ADR 0068 §13)", got, want)
	}
}

// TestPermitContextWithoutACall is ADR 0068 §13: a context without a call gives
// nil, also if it has ended, and ReturnPermit does nothing.
func TestPermitContextWithoutACall(t *testing.T) {
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	for name, ctx := range map[string]context.Context{"Background": context.Background(), "ended": ended} {
		for _, bulk := range []bool{false, true} {
			// More often than there are permits.
			for i := 0; i < 100; i++ {
				if err := TakePermit(ctx, bulk); err != nil {
					t.Fatalf("%s, take %d: TakePermit(bulk %v) = %v, want nil: the context has no call (ADR 0068 §13)",
						name, i, bulk, err)
				}
			}
		}
		ReturnPermit(ctx)
		ReturnPermit(ctx)
	}
}

// TestPermitLimits is ADR 0068 §13 with 3 permits and 2 for bulk calls: a third
// bulk call waits, one that is not bulk gets the third permit, and the next one
// waits.
func TestPermitLimits(t *testing.T) {
	c := permitTestOne(t, 3, 2)
	calls := c.startN(t, 5)

	permitTestGet(t, calls[0], true, "the first bulk call")
	permitTestGet(t, calls[1], true, "the second bulk call")
	third := permitTestWait(t, calls[2].ctx, true, "a third bulk call, with 2 for bulk calls")
	permitTestGet(t, calls[3], false, "a call that is not bulk, beside 2 bulk ones and a bulk one that waits")
	last := permitTestWait(t, calls[4].ctx, false, "a fourth permit of 3")
	third.pending(t, "the third bulk call, with all permits out")
	permitTestWantProbe(t, calls[2], context.Canceled, "the third bulk call")
	permitTestWantProbe(t, calls[4], context.Canceled, "the call that waits for a fourth permit")

	ReturnPermit(calls[3].ctx)
	last.want(t, nil, "the permit that is not bulk came back")
	third.pending(t, "the third bulk call, while 2 bulk calls have a permit")
	ReturnPermit(calls[0].ctx)
	third.want(t, nil, "a bulk permit came back")

	for _, call := range calls {
		call.finish(permitTestReply)
	}
	permitTestWantAll(t, c, 3, 2, "after all calls ended")
}

// TestPermitOrder is ADR 0068 §13: a free permit goes to the call that is not
// bulk and has waited longest, and then to the bulk call that has.
func TestPermitOrder(t *testing.T) {
	c := permitTestOne(t, 1, 1)
	calls := c.startN(t, 5)
	holder := calls[0]
	permitTestGet(t, holder, false, "the first call")

	// They come in this order: bulk, not bulk, bulk, not bulk.
	names := []string{"", "bulk 1", "not bulk 1", "bulk 2", "not bulk 2"}
	takes := make([]*permitTestTake, 5)
	for i := 1; i < 5; i++ {
		takes[i] = permitTestWait(t, calls[i].ctx, i%2 == 1, names[i])
	}

	order := []int{2, 4, 1, 3}
	for n, i := range order {
		ReturnPermit(holder.ctx)
		takes[i].want(t, nil, names[i]+", next in the order")
		time.Sleep(permitTestSettle)
		for _, j := range order[n+1:] {
			takes[j].pending(t, names[j]+", after the permit went to "+names[i])
		}
		holder = calls[i]
	}
}

// TestPermitBulkLimitHoldsBackOnlyBulk is ADR 0068 §13: a bulk call gets a free
// permit only if fewer than the limit are bulk, and it does not hold back a call
// that is not bulk.
func TestPermitBulkLimitHoldsBackOnlyBulk(t *testing.T) {
	c := permitTestOne(t, 3, 1)
	calls := c.startN(t, 4)
	permitTestGet(t, calls[0], true, "the bulk call")
	first := permitTestWait(t, calls[1].ctx, true, "a second bulk call, with 1 for bulk calls")
	second := permitTestWait(t, calls[2].ctx, true, "a third bulk call")

	for i := 0; i < 3; i++ {
		permitTestGet(t, calls[3], false, "a call that is not bulk, beside waiting bulk calls")
		ReturnPermit(calls[3].ctx)
	}
	time.Sleep(permitTestSettle)
	first.pending(t, "a permit that is not bulk came back, and 1 is bulk still")
	second.pending(t, "a permit that is not bulk came back, and 1 is bulk still")

	ReturnPermit(calls[0].ctx)
	first.want(t, nil, "the bulk permit came back")
	time.Sleep(permitTestSettle)
	second.pending(t, "the bulk permit went to the call before it")
	ReturnPermit(calls[1].ctx)
	second.want(t, nil, "the bulk permit came back again")
}

// TestPermitIsHandedToTheWaitingCall is ADR 0068 §13: a new take does not pass a
// waiting one of its class, also if it comes just when the permit gets free.
func TestPermitIsHandedToTheWaitingCall(t *testing.T) {
	for _, bulk := range []bool{false, true} {
		c := permitTestOne(t, 1, 1)
		calls := c.startN(t, 2)
		permitTestGet(t, calls[0], bulk, "the first call")
		waiting := permitTestWait(t, calls[1].ctx, bulk, "the second call")
		for i := 0; i < 20; i++ {
			holder, next := calls[i%2], calls[(i+1)%2]
			again := permitTestAsk(t, holder.ctx, bulk, func() { ReturnPermit(holder.ctx) })
			waiting.want(t, nil, "the call that waits, when the holder returns the permit and asks again at once")
			time.Sleep(permitTestSettle)
			again.pending(t, "the call that returned the permit and asked again")
			permitTestWantProbe(t, next, nil, "the call that waited")
			waiting = again
		}
	}
}

// TestPermitOrderOfResults is ADR 0068 §13, "TakePermit looks in this order",
// for each pair of cases that can come together.
func TestPermitOrderOfResults(t *testing.T) {
	c := permitTestOne(t, 2, 1)
	calls := c.startN(t, 4)

	endedCtx := func(call *permitTestCall) context.Context {
		ctx, cancel := context.WithCancel(call.ctx)
		cancel()
		return ctx
	}
	pastCtx := func(call *permitTestCall) context.Context {
		ctx, cancel := context.WithDeadline(call.ctx, time.Now().Add(-time.Second))
		t.Cleanup(cancel)
		return ctx
	}
	want := func(ctx context.Context, want error, what string) {
		t.Helper()
		for _, bulk := range []bool{false, true} {
			ctx, cancel := context.WithTimeout(ctx, sdBound)
			err := TakePermit(ctx, bulk)
			cancel()
			if !errors.Is(err, want) {
				t.Fatalf("%s: TakePermit(bulk %v) = %v, want %v (ADR 0068 §13)", what, bulk, err, want)
			}
		}
	}

	// The context has ended, and permits are free.
	want(endedCtx(calls[0]), context.Canceled, "a cancelled context, with free permits")
	want(pastCtx(calls[0]), context.DeadlineExceeded, "a context past its deadline, with free permits")

	// The call has a permit, whatever bulk says, and none is free.
	permitTestGet(t, calls[0], false, "the first permit")
	permitTestGet(t, calls[1], true, "the second permit, the only one for bulk calls")
	want(calls[0].ctx, nil, "a call with a permit that is not bulk, and none is free")
	want(calls[1].ctx, nil, "a call with a bulk permit, and none is free")
	want(endedCtx(calls[0]), nil, "a call with a permit and a cancelled context")
	want(pastCtx(calls[1]), nil, "a call with a bulk permit and a context past its deadline")

	// The context has ended, and no permit is free.
	want(endedCtx(calls[2]), context.Canceled, "a cancelled context, with no free permit")
	want(pastCtx(calls[2]), context.DeadlineExceeded, "a context past its deadline, with no free permit")

	// The call has ended, had a permit or not, and permits are free or not.
	calls[2].finish(permitTestReply)
	permitTestAwaitEnded(t, calls[2], "a call that never had a permit")
	want(calls[2].ctx, ErrCallEnded, "an ended call, with no free permit")
	calls[0].finish(permitTestReply)
	calls[1].finish(permitTestReply)
	permitTestAwaitEnded(t, calls[0], "a call that had a permit")
	permitTestAwaitEnded(t, calls[1], "a call that had a bulk permit")
	want(calls[0].ctx, ErrCallEnded, "an ended call that had a permit, with free permits")
	want(calls[1].ctx, ErrCallEnded, "an ended call that had a bulk permit, with free permits")
	want(endedCtx(calls[0]), ErrCallEnded, "an ended call and a cancelled context")
	want(pastCtx(calls[2]), ErrCallEnded, "an ended call and a context past its deadline")

	calls[3].finish(permitTestReply)
	permitTestWantAll(t, c, 2, 1, "after takes that took nothing")
}

// TestPermitReturn is ADR 0068 §13: ReturnPermit gives the permit back once,
// does nothing without one, and the call can take one again.
func TestPermitReturn(t *testing.T) {
	c := permitTestOne(t, 1, 1)
	calls := c.startN(t, 3)
	a, b, other := calls[0], calls[1], calls[2]

	ReturnPermit(a.ctx)
	permitTestGet(t, a, false, "a take after a return without a permit")
	ReturnPermit(b.ctx)
	permitTestWantProbe(t, a, nil, "the holder, after another call returned a permit that it did not have")
	permitTestNone(t, other, false, "the only permit is out, and a call without one called ReturnPermit")

	waiting := permitTestWait(t, b.ctx, false, "the second call")
	ReturnPermit(a.ctx)
	ReturnPermit(a.ctx)
	ReturnPermit(a.ctx)
	waiting.want(t, nil, "the permit was returned")
	permitTestWantProbe(t, a, context.Canceled, "the call that returned its permit")
	permitTestNone(t, other, false, "one permit was returned three times")

	ReturnPermit(b.ctx)
	permitTestGet(t, a, true, "the first call takes a permit again")
	permitTestNone(t, other, false, "the first call has the permit again")

	for _, call := range calls {
		call.finish(permitTestReply)
	}
	permitTestWantAll(t, c, 1, 1, "after all calls ended")
}

// TestPermitEndOfCallGivesItBack is ADR 0068 §13: the end of a call gives its
// permit back, after a reply, an error and a panic, and when the client has
// closed the connection before the reply.
func TestPermitEndOfCallGivesItBack(t *testing.T) {
	cases := []struct {
		name   string
		end    permitTestEnd
		closed bool
	}{
		{"Reply", permitTestReply, false},
		{"Error", permitTestError, false},
		{"GarbageArgs", permitTestGarbage, false},
		{"Panic", permitTestPanic, false},
		{"ConnectionClosed", permitTestReply, true},
		{"ConnectionClosedBigReply", permitTestBig, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := permitTestOne(t, 1, 1)
			calls := c.startN(t, 2)
			permitTestGet(t, calls[0], false, "the call that will end")
			waiting := permitTestWait(t, calls[1].ctx, false, "the call beside it")
			if tc.closed {
				c.conn.Close()
				time.Sleep(permitTestShort)
				waiting.pending(t, "the connection closed, and the call that has the permit still runs")
			}
			calls[0].finish(tc.end)
			waiting.want(t, nil, "the call that had the permit ended")
			permitTestAwaitEnded(t, calls[0], "the call that had the permit")
			if !tc.closed {
				calls[1].finish(permitTestReply)
				permitTestWantAll(t, c, 1, 1, "after both calls ended")
			}
		})
	}
}

// permitTestBlockReplies starts one call that waits for the only permit, and
// wdBigCalls calls whose large replies the client does not read. The last of
// these has the permit, and ends when the replies before it already fill the
// connection.
func permitTestBlockReplies(t *testing.T, c *permitTestConn) (holder *permitTestCall, waiting *permitTestTake) {
	t.Helper()
	big := c.startN(t, wdBigCalls)
	beside := c.start(t)
	holder = big[wdBigCalls-1]
	permitTestGet(t, holder, false, "the call with the last large reply")
	waiting = permitTestWait(t, beside.ctx, false, "the call beside the large replies")
	for _, call := range big[:wdBigCalls-1] {
		call.finish(permitTestBig)
	}
	time.Sleep(200 * time.Millisecond)
	holder.finish(permitTestBig)
	return holder, waiting
}

// TestPermitStaysUntilTheReplyIsWritten is ADR 0068 §13: the permit comes back
// after the reply is written, not when the handler returns.
func TestPermitStaysUntilTheReplyIsWritten(t *testing.T) {
	c := permitTestOne(t, 1, 1)
	holder, waiting := permitTestBlockReplies(t, c)

	time.Sleep(400 * time.Millisecond)
	waiting.pending(t, "the client does not read, so the reply of the call that has the permit is not written")
	permitTestWantProbe(t, holder, nil, "the call whose reply is not written")

	deadline := time.Now().Add(2 * sdBound)
	for i := 0; i < wdBigCalls; i++ {
		permitTestReadReply(t, c.conn, deadline, "the large replies")
	}
	waiting.want(t, nil, "the client has read every reply")
	permitTestAwaitEnded(t, holder, "the call whose reply was read")
}

// TestPermitOfADroppedReply is ADR 0068 §13: the permit also comes back when the
// reply is dropped, here since a reply before it missed its deadline (ADR 0058).
func TestPermitOfADroppedReply(t *testing.T) {
	srv, h := permitTestServe(t, 1, 1, nil, func(s *Server) { s.writeTimeout = 500 * time.Millisecond })
	c := permitTestDial(t, srv, h)
	holder, waiting := permitTestBlockReplies(t, c)
	waiting.want(t, nil, "the replies were dropped when the connection closed")
	permitTestAwaitEnded(t, holder, "the call whose reply was dropped")
}

// TestPermitComesBackBeforeThePlace is ADR 0068 §13: the end of a call gives its
// permit back before its place is free. With 2 places, the third call is read
// only after the first has ended. When it runs, the second already has the
// permit of the first.
func TestPermitComesBackBeforeThePlace(t *testing.T) {
	var beside atomic.Pointer[permitTestCall]
	run := func(_ *permitTestCall, res *xdr.Writer) error {
		if permitTestProbe(beside.Load()) == nil {
			res.Uint32(1)
		} else {
			res.Uint32(0)
		}
		return nil
	}
	srv, h := permitTestServe(t, 1, 1, run, func(s *Server) { s.maxInFlight = 2 })
	c := permitTestDial(t, srv, h)

	for round := 0; round < 30; round++ {
		calls := c.startN(t, 2)
		permitTestGet(t, calls[0], false, "the first call of a round")
		waiting := permitTestWait(t, calls[1].ctx, false, "the second call of a round")
		beside.Store(calls[1])
		third := c.send(t, permitTestProcRun)

		calls[0].finish(permitTestReply)
		deadline := time.Now().Add(sdBound)
		for i := 0; i < 2; i++ {
			xid, stat, body := permitTestReadReply(t, c.conn, deadline, "the first and the third call")
			if stat != testAcceptSuccess {
				t.Fatalf("round %d: accept_stat of xid %d = %d, want SUCCESS", round, xid, stat)
			}
			if xid == third && body != 1 {
				t.Fatalf("round %d: the third call ran in the place of the first, and the permit of the first was not "+
					"back yet (ADR 0068 §13)", round)
			}
		}
		waiting.want(t, nil, "the first call of the round ended")
		calls[1].finish(permitTestReply)
		permitTestReadReply(t, c.conn, time.Now().Add(sdBound), "the second call")
	}
}

// TestPermitDerivedContexts is ADR 0068 §13: a context that was made from that
// of a call belongs to the same call.
func TestPermitDerivedContexts(t *testing.T) {
	type key struct{}
	c := permitTestOne(t, 2, 2)
	calls := c.startN(t, 3)
	a := calls[0]

	timed, cancel := context.WithTimeout(a.ctx, sdBound)
	defer cancel()
	valued := context.WithValue(timed, key{}, 1)
	if err := TakePermit(valued, false); err != nil {
		t.Fatalf("TakePermit with a derived context = %v, want nil", err)
	}
	permitTestWantProbe(t, a, nil, "the call, after a take with a derived context")
	for name, ctx := range map[string]context.Context{
		"WithTimeout":   timed,
		"WithValue":     context.WithValue(a.ctx, key{}, 2),
		"WithoutCancel": context.WithoutCancel(a.ctx),
	} {
		if err := TakePermit(ctx, true); err != nil {
			t.Fatalf("%s: a second take of the call = %v, want nil", name, err)
		}
	}
	permitTestGet(t, calls[1], false, "the second permit, since all takes of one call have one")
	permitTestNone(t, calls[2], false, "both permits are out")

	cancel()
	permitTestWantProbe(t, a, nil, "the call, after the context of its take ended")
	permitTestNone(t, calls[2], false, "the end of the context of a take gives no permit back")

	ReturnPermit(context.WithValue(a.ctx, key{}, 3))
	permitTestWantProbe(t, a, context.Canceled, "the call, after a return with a derived context")
	permitTestGet(t, calls[2], false, "the permit that was returned with a derived context")
}

// TestPermitTakeOutlivesItsCall is ADR 0068 §13: a take in a goroutine that
// outlives its call gives ErrCallEnded, when it waits and when it comes later.
// ReturnPermit then does nothing.
func TestPermitTakeOutlivesItsCall(t *testing.T) {
	for _, bulk := range []bool{false, true} {
		c := permitTestOne(t, 1, 1)
		calls := c.startN(t, 4)
		permitTestGet(t, calls[0], false, "the call that has the permit")
		first := permitTestWait(t, calls[1].ctx, bulk, "the first take of a call that will end")
		second := permitTestWait(t, calls[1].ctx, bulk, "the second take of a call that will end")
		beside := permitTestWait(t, calls[2].ctx, bulk, "a call that waits behind it")

		calls[1].finish(permitTestReply)
		first.want(t, ErrCallEnded, "the call ended while its take waited")
		second.want(t, ErrCallEnded, "the call ended while its second take waited")
		beside.pending(t, "another call ended without a permit")
		if err := TakePermit(calls[1].ctx, bulk); !errors.Is(err, ErrCallEnded) {
			t.Fatalf("a take after the end of its call = %v, want %v", err, ErrCallEnded)
		}
		ReturnPermit(calls[1].ctx)
		permitTestWantProbe(t, calls[0], nil, "the holder, after a return for a call that had ended")

		calls[0].finish(permitTestReply)
		beside.want(t, nil, "the holder ended, and the call before in the queue had ended too")
		permitTestAwaitEnded(t, calls[0], "the call that had the permit")
		ReturnPermit(calls[0].ctx)
		permitTestWantProbe(t, calls[2], nil, "the new holder, after a return for the old one, which had ended")
		permitTestNone(t, calls[3], bulk, "a return for a call that had ended gives nothing back")
	}
}

// TestPermitTwoTakesOfOneCall is ADR 0068 §13: if two takes of one call wait,
// one permit answers both, and only one is out.
func TestPermitTwoTakesOfOneCall(t *testing.T) {
	cases := []struct {
		name          string
		first, second bool
	}{
		{"NotBulk", false, false},
		{"Bulk", true, true},
		{"BulkThenNotBulk", true, false},
		{"NotBulkThenBulk", false, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := permitTestOne(t, 2, 2)
			calls := c.startN(t, 5)
			two, beside, last := calls[2], calls[3], calls[4]
			permitTestGet(t, calls[0], false, "the first holder")
			permitTestGet(t, calls[1], false, "the second holder")
			gone := permitTestWait(t, two.ctx, tc.first, "a take of the call that will give up")
			first := permitTestWait(t, two.ctx, tc.first, "the first take of the call")
			second := permitTestWait(t, two.ctx, tc.second, "the second take of the call")
			gone.cancel()
			gone.want(t, context.Canceled, "the context of one take ended")
			first.pending(t, "the context of another take of the call ended")
			second.pending(t, "the context of another take of the call ended")
			// It is bulk, so that it comes after the call with two takes.
			behind := permitTestWait(t, beside.ctx, true, "a bulk call behind it")

			ReturnPermit(calls[0].ctx)
			first.want(t, nil, "one permit came back")
			second.want(t, nil, "one permit came back, and it answers both takes")
			time.Sleep(permitTestSettle)
			behind.pending(t, "the only permit that came back went to the call before it")

			ReturnPermit(calls[1].ctx)
			behind.want(t, nil, "the second permit came back, and the call before has its one")
			ReturnPermit(two.ctx)
			permitTestWantProbe(t, two, context.Canceled, "the call with two takes, after one return")
			permitTestGet(t, last, false, "the permit of the call with two takes")
			permitTestNone(t, two, false, "both permits are out")

			for _, call := range calls {
				call.finish(permitTestReply)
			}
			permitTestWantAll(t, c, 2, 2, "after all calls ended")
		})
	}
}

// permitTestTogether runs both at the same time, as well as it can, and waits
// for them.
func permitTestTogether(a, b func()) {
	start := make(chan struct{})
	var wg sync.WaitGroup
	for _, f := range []func(){a, b} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			f()
		}()
	}
	close(start)
	wg.Wait()
}

// TestPermitContextEndsAsItIsGiven is ADR 0068 §13: if the context of a take ends
// just as the permit is given, no permit leaks.
func TestPermitContextEndsAsItIsGiven(t *testing.T) {
	c := permitTestOne(t, 1, 1)
	calls := c.startN(t, 2)
	a, b := calls[0], calls[1]
	given := 0
	const rounds = 300
	for i := 0; i < rounds; i++ {
		permitTestGet(t, a, false, "the holder, at the start of a round: the round before leaked no permit")
		tk := permitTestAsk(t, b.ctx, i%2 == 0, nil)
		permitTestTogether(func() { ReturnPermit(a.ctx) }, tk.cancel)
		select {
		case <-tk.done:
		case <-time.After(sdBound):
			t.Fatalf("round %d: the take has not returned within %v of the end of its context", i, sdBound)
		}
		switch {
		case tk.err == nil:
			given++
			permitTestWantProbe(t, b, nil, "the call whose take gave nil")
			ReturnPermit(b.ctx)
		case errors.Is(tk.err, context.Canceled):
			permitTestWantProbe(t, b, context.Canceled, "the call whose take gave the error of its context")
		default:
			t.Fatalf("round %d: the take = %v, want nil or %v", i, tk.err, context.Canceled)
		}
	}
	t.Logf("the permit was given in %d of %d rounds", given, rounds)
	a.finish(permitTestReply)
	b.finish(permitTestReply)
	permitTestWantAll(t, c, 1, 1, "after the rounds")
}

// TestPermitCallEndsAsItIsGiven is ADR 0068 §13: if a call ends just as its take
// is given the permit, the permit comes back.
func TestPermitCallEndsAsItIsGiven(t *testing.T) {
	c := permitTestOne(t, 1, 1)
	a := c.start(t)
	for i := 0; i < 150; i++ {
		permitTestGet(t, a, false, "the holder, at the start of a round: the round before leaked no permit")
		b := c.start(t)
		tk := permitTestAsk(t, b.ctx, i%2 == 0, nil)
		permitTestTogether(func() { ReturnPermit(a.ctx) }, func() { b.finish(permitTestReply) })
		select {
		case <-tk.done:
		case <-time.After(sdBound):
			t.Fatalf("round %d: the take has not returned within %v of the end of its call", i, sdBound)
		}
		if tk.err != nil && !errors.Is(tk.err, ErrCallEnded) {
			t.Fatalf("round %d: the take = %v, want nil or %v", i, tk.err, ErrCallEnded)
		}
		permitTestReadReply(t, c.conn, time.Now().Add(sdBound), "the call that ended")
	}
	a.finish(permitTestReply)
	permitTestWantAll(t, c, 1, 1, "after the rounds")
}

// TestPermitConnectionsDoNotShare is ADR 0068 §8 and §13: each connection has
// its own permits.
func TestPermitConnectionsDoNotShare(t *testing.T) {
	srv, h := permitTestServe(t, 2, 1, nil, nil)
	one := permitTestDial(t, srv, h)
	two := permitTestDial(t, srv, h)

	calls := one.startN(t, 3)
	permitTestGet(t, calls[0], true, "the bulk permit of the first connection")
	permitTestGet(t, calls[1], false, "the other permit of the first connection")
	waiting := permitTestWait(t, calls[2].ctx, false, "a third call on the first connection")

	permitTestWantAll(t, two, 2, 1, "the second connection, while the first has no free permit")
	waiting.pending(t, "the permits of the second connection came back")

	ReturnPermit(calls[0].ctx)
	waiting.want(t, nil, "a permit of the first connection came back")
}

// TestPermitManyBulkCallsLeaveRoom is ADR 0068 §14, 11, with a handler that
// waits, and the real limits. 300 bulk calls come first on one connection. With
// a permit they wait for a gate, and without one they end after 100 ms in place
// of the 1 s of §8. A call without a permit, as a GETATTR, and one that is not
// bulk, as a COMMIT, are answered while the gate is closed.
func TestPermitManyBulkCallsLeaveRoom(t *testing.T) {
	const bulkCalls, bulkPermits = 300, 32
	gate := newSDGate()
	run := func(c *permitTestCall, res *xdr.Writer) error {
		var err error
		switch c.proc {
		case permitTestProcRun:
			ctx, cancel := context.WithTimeout(c.ctx, 100*time.Millisecond)
			err = TakePermit(ctx, true)
			cancel()
			if err == nil {
				<-gate.release
			}
		case permitTestProcCommit:
			ctx, cancel := context.WithTimeout(c.ctx, time.Second)
			err = TakePermit(ctx, false)
			cancel()
		}
		if err == nil {
			res.Uint32(1)
		} else {
			res.Uint32(0)
		}
		return nil
	}
	srv, h := permitTestServe(t, 0, 0, run, nil)
	t.Cleanup(gate.open)
	c := permitTestDial(t, srv, h)

	begin := time.Now()
	for i := 0; i < bulkCalls; i++ {
		c.send(t, permitTestProcRun)
	}
	plain := c.send(t, permitTestProcPlain)
	commit := c.send(t, permitTestProcCommit)

	answered := make(map[uint32]bool)
	withPermit := 0
	read := func(deadline time.Time, what string) (xid, body uint32) {
		t.Helper()
		xid, stat, body := permitTestReadReply(t, c.conn, deadline, what)
		if stat != testAcceptSuccess {
			t.Fatalf("%s: accept_stat of xid %d = %d, want SUCCESS", what, xid, stat)
		}
		if answered[xid] {
			t.Fatalf("%s: xid %d was answered twice", what, xid)
		}
		answered[xid] = true
		return xid, body
	}

	// The gate is closed: the bulk calls without a permit and the two others.
	deadline := begin.Add(2 * sdBound)
	for i := 0; i < bulkCalls-bulkPermits+2; i++ {
		xid, body := read(deadline, "the replies while the gate is closed")
		switch {
		case xid == commit && body != 1:
			t.Fatalf("the call that is not bulk got no permit beside %d bulk calls, want one: bulk calls have at most "+
				"%d of the 48 (ADR 0068 §8; §14, 11)", bulkCalls, bulkPermits)
		case xid != commit && xid != plain && body != 0:
			t.Fatalf("the bulk call %d had a permit and was answered while the gate is closed", xid)
		}
	}
	if !answered[plain] || !answered[commit] {
		t.Fatalf("while the gate was closed, the call without a permit was answered: %v, and the one that is not bulk: "+
			"%v, want both (ADR 0068 §14, 11)", answered[plain], answered[commit])
	}
	t.Logf("%d replies in %v with the gate closed", len(answered), time.Since(begin))

	gate.open()
	deadline = time.Now().Add(sdBound)
	for len(answered) < bulkCalls+2 {
		if _, body := read(deadline, "the replies after the gate opened"); body == 1 {
			withPermit++
		}
	}
	if withPermit != bulkPermits {
		t.Errorf("%d bulk calls had a permit, want %d (ADR 0068 §8)", withPermit, bulkPermits)
	}
}

// TestPermitShutdownWhileCallsWait is ADR 0068 §13 with ADR 0033 §4: Shutdown
// keeps its bound while calls wait for a permit, and their takes end with the
// context of the calls. A drain that ends in time lets them have the permit.
func TestPermitShutdownWhileCallsWait(t *testing.T) {
	t.Run("AtItsBound", func(t *testing.T) {
		srv, h := permitTestServe(t, 1, 1, nil, nil)
		c := permitTestDial(t, srv, h)
		calls := c.startN(t, 3)
		permitTestGet(t, calls[0], false, "the holder")
		plain := permitTestWait(t, calls[1].ctx, false, "a call that waits")
		bulk := permitTestWait(t, calls[2].ctx, true, "a bulk call that waits")

		start := time.Now()
		ch := sdStartShutdown(srv.s, 500*time.Millisecond)
		r := sdAwait(t, ch, sdBound, "Shutdown with a 500 ms context, while calls wait for a permit")
		if !errors.Is(r.err, context.DeadlineExceeded) {
			t.Errorf("Shutdown = %v, want %v: three calls still run (ADR 0033 §4)", r.err, context.DeadlineExceeded)
		}
		if d := r.at.Sub(start); d > 3*time.Second {
			t.Errorf("Shutdown with a 500 ms context returned after %v, want within 3 s", d)
		}
		plain.want(t, context.Canceled, "the context of the calls ended")
		bulk.want(t, context.Canceled, "the context of the calls ended")
	})

	t.Run("Drained", func(t *testing.T) {
		srv, h := permitTestServe(t, 1, 1, nil, nil)
		c := permitTestDial(t, srv, h)
		calls := c.startN(t, 2)
		permitTestGet(t, calls[0], false, "the holder")
		waiting := permitTestWait(t, calls[1].ctx, true, "a bulk call that waits")

		ch := sdStartShutdown(srv.s, sdBound)
		clAwaitDraining(t, srv.s)
		time.Sleep(permitTestShort)
		waiting.pending(t, "the server drains, and the context of the calls has not ended")
		calls[0].finish(permitTestReply)
		waiting.want(t, nil, "the holder ended during the drain")
		calls[1].finish(permitTestReply)
		r := sdAwait(t, ch, sdBound, "Shutdown, after both calls ended")
		if r.err != nil {
			t.Errorf("Shutdown = %v, want nil: every call ended in time (ADR 0033 §4)", r.err)
		}
	})
}

// permitTestLoad is the handler of TestPermitStress.
type permitTestLoad struct {
	t    *testing.T
	seed int64
	// held and bulk count permits of the calls with one goroutine only. They go
	// up after a take and down before a return, so they never count too many.
	held atomic.Int32
	bulk atomic.Int32
	wg   sync.WaitGroup
}

func (l *permitTestLoad) run(c *permitTestCall, res *xdr.Writer) error {
	rng := rand.New(rand.NewSource(l.seed + int64(c.xid)))
	if rng.Intn(4) == 0 {
		l.several(c, rng)
	} else {
		l.single(c, rng)
	}
	switch rng.Intn(10) {
	case 0:
		panic("permit test: the handler panics")
	case 1:
		return ErrGarbageArgs
	}
	res.Uint32(sdReplyBody)
	return nil
}

// single takes and returns from one goroutine, and so knows what it has.
func (l *permitTestLoad) single(c *permitTestCall, rng *rand.Rand) {
	has, hasBulk := false, false
	drop := func() {
		if has {
			l.held.Add(-1)
		}
		if hasBulk {
			l.bulk.Add(-1)
		}
		has, hasBulk = false, false
	}
	steps := 1 + rng.Intn(4)
	for i := 0; i < steps; i++ {
		if rng.Intn(4) == 0 {
			drop()
			ReturnPermit(c.ctx)
			continue
		}
		bulk := rng.Intn(2) == 0
		ctx, cancel := context.WithTimeout(c.ctx, time.Duration(rng.Intn(2000))*time.Microsecond)
		err := TakePermit(ctx, bulk)
		cancel()
		switch {
		case err == nil && !has:
			has, hasBulk = true, bulk
			if n := l.held.Add(1); n > 48 {
				l.t.Errorf("seed %d, xid %d: %d permits are out, want at most 48", l.seed, c.xid, n)
			}
			if bulk {
				if n := l.bulk.Add(1); n > 32 {
					l.t.Errorf("seed %d, xid %d: %d bulk permits are out, want at most 32", l.seed, c.xid, n)
				}
			}
		case err != nil && has:
			l.t.Errorf("seed %d, xid %d: a take of a call with a permit = %v, want nil", l.seed, c.xid, err)
		case err != nil && !errors.Is(err, context.DeadlineExceeded):
			l.t.Errorf("seed %d, xid %d: a take = %v, want nil or %v", l.seed, c.xid, err, context.DeadlineExceeded)
		}
		time.Sleep(time.Duration(rng.Intn(1000)) * time.Microsecond)
	}
	drop()
}

// several takes and returns from three goroutines, which can outlive the call.
func (l *permitTestLoad) several(c *permitTestCall, rng *rand.Rand) {
	for i := 0; i < 3; i++ {
		own := rand.New(rand.NewSource(rng.Int63()))
		l.wg.Add(1)
		go func() {
			defer l.wg.Done()
			for j := 0; j < 5; j++ {
				if own.Intn(3) == 0 {
					ReturnPermit(c.ctx)
					continue
				}
				ctx, cancel := context.WithTimeout(c.ctx, time.Duration(own.Intn(2000))*time.Microsecond)
				err := TakePermit(ctx, own.Intn(2) == 0)
				cancel()
				if err != nil && !errors.Is(err, context.DeadlineExceeded) && !errors.Is(err, ErrCallEnded) {
					l.t.Errorf("seed %d, xid %d: a take = %v, want nil, %v or %v", l.seed, c.xid, err,
						context.DeadlineExceeded, ErrCallEnded)
				}
				time.Sleep(time.Duration(own.Intn(500)) * time.Microsecond)
			}
		}()
	}
	time.Sleep(time.Duration(rng.Intn(2000)) * time.Microsecond)
}

// TestPermitStress is ADR 0068 §13 with everything at once and the real limits:
// takes, returns, contexts that end, and calls that end, also beside their own
// takes. Afterwards all 48 permits can be taken, 32 of them by bulk calls, and
// never more.
func TestPermitStress(t *testing.T) {
	const calls = 1500
	for _, seed := range []int64{68, 6813} {
		l := &permitTestLoad{t: t, seed: seed}
		srv, h := permitTestServe(t, 0, 0, l.run, nil)
		c := permitTestDial(t, srv, h)

		// Held until all replies are here, so that the count is not 0 before.
		l.wg.Add(1)
		var batch []byte
		for i := 0; i < calls; i++ {
			batch = append(batch, permitTestRecord(h.xid.Add(1), permitTestProcRun)...)
		}
		deadline := time.Now().Add(4 * sdBound)
		if err := c.conn.SetWriteDeadline(deadline); err != nil {
			t.Fatalf("setting a write deadline: %v", err)
		}
		sent := make(chan error, 1)
		go func() {
			_, err := c.conn.Write(batch)
			sent <- err
		}()
		for i := 0; i < calls; i++ {
			rec, err := testTryReadReply(c.conn, time.Until(deadline))
			if err != nil {
				t.Fatalf("seed %d: reading reply %d of %d (%d bytes): %v", seed, i+1, calls, len(rec), err)
			}
		}
		if err := <-sent; err != nil {
			t.Fatalf("seed %d: sending the calls: %v", seed, err)
		}
		l.wg.Done()

		over := make(chan struct{})
		go func() {
			l.wg.Wait()
			close(over)
		}()
		select {
		case <-over:
		case <-time.After(sdBound):
			t.Fatalf("seed %d: takes of ended calls have not returned within %v", seed, sdBound)
		}
		t.Logf("seed %d: all %d calls were answered", seed, calls)
		permitTestWantAll(t, c, 48, 32, "after the load")
	}
}
