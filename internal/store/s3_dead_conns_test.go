package store

// Clean-room tests of what the S3 client does with its idle connections after
// a try that fails, for issue #15, written without reading the implementation.
//
// Spec: docs/adr/0054-an-s3-request-fails-after-30-s-without-progress.md §5, §9
//
// The rule, from §5's "Dead idle connections": after a try that ends without a
// whole reply, the client closes its idle connections, before the next try or,
// if no try follows, before it returns the error. Without a whole reply means
// no reply at all, a stall included, or a GET body that breaks off or stalls.
// A 5xx, a 429, an object above the read's limit and a caller whose context
// ended close nothing.
//
// P7 to P9 and P12 to P14 show when the client closes them. P10, P11, P15 and
// P16 show what closes nothing, and so does the 503 of P13.
//
// Every test drives an *S3 made by NewS3, with a progress limit of 1 s after
// the warm-up, over an httptest.Server on 127.0.0.1 with keep-alives on. The
// warm-up first opens the connections and leaves them idle. These are old, and
// any later one is new. The evidence is how many requests came on each kind,
// and how many connections were opened. No test asserts an elapsed time.

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const (
	// dcLimit is the progress limit of every test, after its warm-up.
	dcLimit = time.Second

	// dcWarmLimit is the progress limit of the warm-up. With dcLimit, a pause
	// of 1 s on a loaded machine would fail a try of the warm-up, and so stop
	// the test with a fixture error that says nothing about the client.
	dcWarmLimit = 5 * time.Second

	// dcReuseDelay is how long P13's server waits before the 503 on its new
	// connection. net/http keeps a connection for reuse only if its write loop
	// reports the finished request within 50 ms of the reply
	// (maxWriteWaitBeforeConnReuse in net/http/transport.go). On a very busy
	// machine a 503 sent at once can be read before that report. The transport
	// then drops the connection, and the next try dials although the client is
	// correct. The delay is well inside dcLimit.
	dcReuseDelay = 100 * time.Millisecond

	// dcWarm is how many idle connections the HTTP/1.1 tests start with. It
	// is more than the four tries of a call, so that without the rule each
	// try can take another old one.
	dcWarm = 8

	// dcWarmPath is the path of the warm-up's requests, and of no other.
	dcWarmPath = "/b/warm"

	// dcETag is the ETag the server answers with, without its quotes.
	dcETag = "dc-etag"
)

// dcBody is the whole object at the key k. Nothing writes to it.
var dcBody = npBytes(4096)

// dcConnKey is the context key of a connection's number.
type dcConnKey struct{}

// dcHandler answers one request after the warm-up. The request's body has been
// read to its end. old says whether the request came on an old connection, and
// n is its number, from 1, among the requests after the warm-up.
type dcHandler func(f *dcFixture, w http.ResponseWriter, r *http.Request, old bool, n int)

// dcFixture is a server that knows the connection of each request, and a client
// whose idle connections are all old.
type dcFixture struct {
	s       *S3
	release chan struct{} // closed when the test ends
	opened  atomic.Int64  // connections accepted; also the last one's number

	mu         sync.Mutex
	boundary   int64 // the number of the last old connection
	warmReqs   int
	oldReqs    int
	newReqs    int
	wrongProto string // the protocol of a request that is not the wanted one
}

// dcStart starts the server and its client, and runs the warm-up: warm Gets
// that are all in flight at once. The server offers HTTP/2 over TLS if h2 is
// set. The test stops with a fixture error unless the warm-up made exactly warm
// requests on exactly warm connections and none of them failed.
func dcStart(t *testing.T, h2 bool, warm int, handle dcHandler) *dcFixture {
	t.Helper()
	f := &dcFixture{release: make(chan struct{})}
	wantMajor := 1
	if h2 {
		wantMajor = 2
	}
	barrier := icNewBarrier(warm)
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		isWarm := r.URL.Path == dcWarmPath
		conn, _ := r.Context().Value(dcConnKey{}).(int64)

		f.mu.Lock()
		if r.ProtoMajor != wantMajor {
			f.wrongProto = r.Proto
		}
		old := conn <= f.boundary
		switch {
		case isWarm:
			f.warmReqs++
		case old:
			f.oldReqs++
		default:
			f.newReqs++
		}
		n := f.oldReqs + f.newReqs
		f.mu.Unlock()

		// Without this a handler that stalls does not notice that the client
		// has gone.
		_, _ = io.Copy(io.Discard, r.Body)

		if !isWarm {
			handle(f, w, r, old, n)
			return
		}
		// A failure is a 400, which the client does not try again.
		if err := barrier.wait(r.Context()); err != nil {
			http.Error(w, "dc: "+err.Error(), http.StatusBadRequest)
			return
		}
		_, _ = io.WriteString(w, "ok")
	}))
	srv.Config.ConnContext = func(ctx context.Context, _ net.Conn) context.Context {
		return context.WithValue(ctx, dcConnKey{}, f.opened.Add(1))
	}
	if h2 {
		srv.EnableHTTP2 = true
		srv.StartTLS()
	} else {
		srv.Start()
	}
	// Cleanups run last first: the client's idle connections close, then the
	// stalled handlers end, and then the server closes.
	t.Cleanup(srv.Close)
	t.Cleanup(func() { close(f.release) })
	f.s = npNew(t, srv.URL, dcWarmLimit)
	if h2 {
		tr, ok := srv.Client().Transport.(*http.Transport)
		if !ok {
			t.Fatalf("fixture: the test server's client has a %T, want an *http.Transport", srv.Client().Transport)
		}
		f.s.transport.TLSClientConfig = tr.TLSClientConfig.Clone()
	}
	t.Cleanup(func() { f.s.transport.CloseIdleConnections() })

	ctx := erCtx(t)
	errs := make([]error, warm)
	var wg sync.WaitGroup
	for i := range errs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, errs[i] = f.s.Get(ctx, "warm")
		}()
	}
	wg.Wait()
	// Each try reads the limit when it starts, and none is running now.
	f.s.noProgress = dcLimit
	for _, err := range errs {
		if err != nil {
			t.Fatalf("fixture: a Get of the warm-up failed: %v", err)
		}
	}
	f.checkProto(t)

	f.mu.Lock()
	defer f.mu.Unlock()
	opened := f.opened.Load()
	if f.warmReqs != warm || opened != int64(warm) {
		t.Fatalf("fixture: the warm-up made %d request(s) on %d connection(s), want exactly %d on %d: a late one would "+
			"look new", f.warmReqs, opened, warm, warm)
	}
	f.boundary = opened
	return f
}

// checkProto stops the test if a request did not use the fixture's version of
// HTTP.
func (f *dcFixture) checkProto(t *testing.T) {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.wrongProto != "" {
		t.Fatalf("fixture: a request came over %s, which is not the version this test is about", f.wrongProto)
	}
}

// stall blocks until the client has gone or the test ends.
func (f *dcFixture) stall(r *http.Request) {
	select {
	case <-r.Context().Done():
	case <-f.release:
	}
}

// wantRequests requires exactly these numbers of requests since the warm-up.
func (f *dcFixture) wantRequests(t *testing.T, what string, onOld, onNew int, rule string) {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.oldReqs != onOld || f.newReqs != onNew {
		t.Errorf("%s: the server received %d request(s) on old connections and %d on new ones, want exactly %d and %d: %s",
			what, f.oldReqs, f.newReqs, onOld, onNew, rule)
	}
}

// wantOpened requires that exactly want connections were opened since the
// warm-up.
func (f *dcFixture) wantOpened(t *testing.T, what string, want int64, rule string) {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if n := f.opened.Load() - f.boundary; n != want {
		t.Errorf("%s: %d connection(s) opened after the warm-up, want exactly %d: %s", what, n, want, rule)
	}
}

// wantObject calls GetWithETag of k, and requires the whole object and its
// ETag.
func (f *dcFixture) wantObject(t *testing.T, what, rule string) {
	t.Helper()
	data, etag, err := f.s.GetWithETag(erCtx(t), "k")
	if err != nil {
		t.Errorf("%s: GetWithETag = %v, want a nil error: %s", what, err, rule)
		return
	}
	if !bytes.Equal(data, dcBody) {
		t.Errorf("%s: GetWithETag returned %d bytes, want exactly the %d bytes of the whole answer: %s", what, len(data),
			len(dcBody), rule)
	}
	if etag != dcETag {
		t.Errorf("%s: GetWithETag returned the ETag %q, want %q, the whole answer's: %s", what, etag, dcETag, rule)
	}
}

// dcAnswer answers a request for the key k in full, and any other with a 400,
// which the client does not try again.
func dcAnswer(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/b/k" {
		http.Error(w, "dc: unexpected path", http.StatusBadRequest)
		return
	}
	switch r.Method {
	case http.MethodGet:
		w.Header().Set("ETag", `"`+dcETag+`"`)
		w.Header().Set("Content-Length", strconv.Itoa(len(dcBody)))
		_, _ = w.Write(dcBody)
	case http.MethodPut:
		w.Header().Set("ETag", `"`+dcETag+`"`)
		w.WriteHeader(http.StatusOK)
	case http.MethodDelete:
		w.WriteHeader(http.StatusNoContent)
	default:
		http.Error(w, "dc: unexpected method", http.StatusBadRequest)
	}
}

// dcOldIsDead never answers a request on an old connection, and answers one on
// a new connection at once.
func dcOldIsDead(f *dcFixture, w http.ResponseWriter, r *http.Request, old bool, _ int) {
	if old {
		f.stall(r)
		return
	}
	dcAnswer(w, r)
}

// TestS3DeadIdleConnectionsCostOneTry is ADR 0054 §9, P7, and §5: with 8 idle
// connections that are all dead, Put, Delete and GetWithETag each lose one try
// to them. The client then closes the idle ones, so the second try dials and
// succeeds.
//
// Without the fix it FAILS on an assertion: all four tries take an old
// connection, and the call returns an error after about 5.4 s.
func TestS3DeadIdleConnectionsCostOneTry(t *testing.T) {
	t.Parallel()
	const rule = "after a try that stalls, the client closes its idle connections before the next try (ADR 0054 §5)"
	for _, tc := range []struct {
		name string
		call func(t *testing.T, f *dcFixture)
	}{
		{"Put", func(t *testing.T, f *dcFixture) {
			if err := f.s.Put(erCtx(t), "k", []byte("dc-put")); err != nil {
				t.Errorf("Put with 8 dead idle connections = %v, want a nil error: %s", err, rule)
			}
		}},
		{"Delete", func(t *testing.T, f *dcFixture) {
			if err := f.s.Delete(erCtx(t), "k"); err != nil {
				t.Errorf("Delete with 8 dead idle connections = %v, want a nil error: %s", err, rule)
			}
		}},
		{"GetWithETag", func(t *testing.T, f *dcFixture) {
			f.wantObject(t, "with 8 dead idle connections", rule)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := dcStart(t, false, dcWarm, dcOldIsDead)
			tc.call(t, f)
			f.wantRequests(t, tc.name+" with 8 dead idle connections", 1, 1, rule)
		})
	}
}

// TestS3BrokenBodyClosesIdleConnections is ADR 0054 §9, P8, and §5: a 200 whose
// body stalls or breaks off half way is not a whole reply, so the client closes
// its idle connections, and the second try dials and gets the whole body.
//
// Without the fix it FAILS on an assertion: all four tries take an old
// connection, and the call returns an error, after about 5.4 s if the body
// stalls and sooner if it breaks off.
func TestS3BrokenBodyClosesIdleConnections(t *testing.T) {
	t.Parallel()
	const rule = "after a GET body that breaks off or stalls, the client closes its idle connections before the next " +
		"try (ADR 0054 §5)"
	for _, tc := range []struct {
		name string
		end  func(f *dcFixture, r *http.Request)
	}{
		{"stalls", func(f *dcFixture, r *http.Request) { f.stall(r) }},
		{"breaks off", func(*dcFixture, *http.Request) { panic(http.ErrAbortHandler) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := dcStart(t, false, dcWarm, func(f *dcFixture, w http.ResponseWriter, r *http.Request, old bool, _ int) {
				if !old {
					dcAnswer(w, r)
					return
				}
				w.Header().Set("ETag", `"dc-half"`)
				w.Header().Set("Content-Length", strconv.Itoa(len(dcBody)))
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write(dcBody[:len(dcBody)/2])
				// Without the flush the client might not get the headers, and
				// the try would end with no reply at all.
				_ = http.NewResponseController(w).Flush()
				tc.end(f, r)
			})
			what := "a body that " + tc.name + " on every old connection"
			f.wantObject(t, what, rule)
			f.wantRequests(t, what, 1, 1, rule)
		})
	}
}

// TestS3StalledSwapSparesTheNextCall is ADR 0054 §9, P9, and §5: PutIfMatch
// stalls on a dead idle connection and fails after its one try. The client
// closes the idle connections before it returns that error, so the next call,
// such as the read of the root pointer that ADR 0022 needs, dials at once.
//
// Without the fix it FAILS on an assertion: the GetWithETag stalls on four old
// connections, and returns an error after about 5.4 s. The checks of PutIfMatch
// itself pass.
func TestS3StalledSwapSparesTheNextCall(t *testing.T) {
	t.Parallel()
	f := dcStart(t, false, dcWarm, dcOldIsDead)

	const swap = "PutIfMatch with 8 dead idle connections"
	_, err := f.s.PutIfMatch(erCtx(t), "k", []byte("dc-swap"), "e1")
	if err == nil {
		t.Fatalf("%s = a nil error, want an error: PutIfMatch gets one try (ADR 0054 §5)", swap)
	}
	if got, want := err.Error(), npStallText("PUT", "/b/k", dcLimit); got != want {
		t.Errorf("%s error text:\n got: %q\nwant: %q (ADR 0054 §4, rule 2)", swap, got, want)
	}
	f.wantRequests(t, swap, 1, 0, "PutIfMatch gets one try, and closing connections sends no request (ADR 0054 §5)")

	const (
		next = "the call after a PutIfMatch that stalled"
		rule = "if no try follows, the client closes its idle connections before it returns the error (ADR 0054 §5)"
	)
	f.wantObject(t, next, rule)
	f.wantRequests(t, next, 1, 1, rule)
}

// TestS3ThrottlingClosesNoConnection is ADR 0054 §9, P10, and §5: a 503 or a 429
// that is tried again is a reply, and its connection has just worked, so the
// client keeps its idle connections. That holds after the last try too.
//
// Without the fix it PASSES: nothing closed the idle connections before. It
// guards §5's row on a 5xx or a 429.
func TestS3ThrottlingClosesNoConnection(t *testing.T) {
	t.Parallel()
	const (
		rule  = "a 5xx or a 429 closes no idle connection (ADR 0054 §5)"
		tries = "a 5xx or a 429 is tried again, up to four tries in all (ADR 0054 §5)"
	)
	for _, tc := range []struct {
		name   string
		status int
	}{
		{"503", http.StatusServiceUnavailable},
		{"429", http.StatusTooManyRequests},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := dcStart(t, false, dcWarm, func(_ *dcFixture, w http.ResponseWriter, r *http.Request, _ bool, n int) {
				if n == 1 {
					w.WriteHeader(tc.status)
					return
				}
				dcAnswer(w, r)
			})
			what := "Put answered " + tc.name + " once"
			if err := f.s.Put(erCtx(t), "k", []byte("dc-put")); err != nil {
				t.Errorf("%s = %v, want a nil error: %s", what, err, tries)
			}
			f.wantRequests(t, what, 2, 0, tries+", and "+rule)
			f.wantOpened(t, what, 0, rule)
		})
	}

	t.Run("503 to every try", func(t *testing.T) {
		t.Parallel()
		f := dcStart(t, false, dcWarm, func(_ *dcFixture, w http.ResponseWriter, r *http.Request, _ bool, _ int) {
			if r.Method == http.MethodPut {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			dcAnswer(w, r)
		})
		const what = "Put answered 503 four times"
		if err := f.s.Put(erCtx(t), "k", []byte("dc-put")); err == nil {
			t.Errorf("%s = a nil error, want an error: %s", what, tries)
		}
		f.wantRequests(t, what, 4, 0, tries+", and "+rule)

		const next = "the call after a Put answered 503 four times"
		f.wantObject(t, next, rule)
		f.wantRequests(t, next, 5, 0, rule)
		f.wantOpened(t, next, 0, rule)
	})
}

// TestS3CancelledCallClosesNoConnection is ADR 0054 §9, P11, and §5: a caller
// that cancels its context during a try says nothing about the connections, so
// the client keeps its idle ones, and the next call takes one of them.
//
// Without the fix it PASSES: nothing closed the idle connections before. It
// guards §5's row on the caller's context.
func TestS3CancelledCallClosesNoConnection(t *testing.T) {
	t.Parallel()
	const rule = "a caller whose context ends closes no idle connection (ADR 0054 §5)"
	arrived := make(chan struct{}, 1)
	f := dcStart(t, false, dcWarm, func(f *dcFixture, w http.ResponseWriter, r *http.Request, _ bool, _ int) {
		if r.URL.Path != "/b/held" {
			dcAnswer(w, r)
			return
		}
		select {
		case arrived <- struct{}{}:
		default:
		}
		f.stall(r)
	})

	ctx, cancel := context.WithCancel(erCtx(t))
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- f.s.Put(ctx, "held", []byte("dc-held")) }()
	select {
	case <-arrived:
	case err := <-done:
		t.Fatalf("fixture: the Put returned %v before its request arrived", err)
	}
	cancel()

	const what = "Put whose caller cancelled it"
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Errorf("%s = %v, want an error that matches context.Canceled (ADR 0054 §4, rule 1)", what, err)
	}

	const next = "the call after a Put whose caller cancelled it"
	f.wantObject(t, next, rule)
	f.wantRequests(t, next, 2, 0, rule)
	f.wantOpened(t, next, 0, rule)
}

// TestS3DeadHTTP2ConnectionCostsOneTry is ADR 0054 §9, P12, and §5: over HTTP/2
// all requests share one connection. When it is dead and carries one request at
// a time, it is idle again after the wait, so the client closes it, and the
// second try dials and succeeds.
//
// P12 does not show the blocked write of ADR 0054 §5, in which a large PUT keeps
// a dead connection busy, because its server reads the request's body to its
// end and the Put sends a few bytes only.
//
// Without the fix it FAILS on an assertion: all four tries go to the one old
// connection, and the call returns an error after about 5.4 s.
func TestS3DeadHTTP2ConnectionCostsOneTry(t *testing.T) {
	t.Parallel()
	const (
		what = "Put over HTTP/2 with a dead idle connection"
		rule = "after a try that stalls, the client closes its idle connections after the wait, just before the next " +
			"try (ADR 0054 §5)"
	)
	f := dcStart(t, true, 1, dcOldIsDead)
	err := f.s.Put(erCtx(t), "k", []byte("dc-put"))
	f.checkProto(t)
	if err != nil {
		t.Errorf("%s = %v, want a nil error: %s", what, err, rule)
	}
	f.wantRequests(t, what, 1, 1, rule)
}

// TestS3ReplyAfterDeadConnectionClosesNothing is ADR 0054 §9, P13, and §5: a Put
// loses its first try to a dead connection, and gets a 503 on a new one. Only
// the first of these tries closes the idle connections, so the third try takes
// the connection that carried the 503. A client that remembers the first
// failure, and closes them again after the 503, opens a second connection.
//
// Without the fix it FAILS on an assertion: all four tries stall on old
// connections, and the call returns an error after about 5.4 s.
func TestS3ReplyAfterDeadConnectionClosesNothing(t *testing.T) {
	t.Parallel()
	const (
		what = "Put that met a dead idle connection and then a 503"
		rule = "a try that stalls closes the idle connections once, and a later 503 of the same call closes none (ADR " +
			"0054 §5)"
	)
	var onNew atomic.Int64
	f := dcStart(t, false, dcWarm, func(f *dcFixture, w http.ResponseWriter, r *http.Request, old bool, _ int) {
		if old {
			f.stall(r)
			return
		}
		if onNew.Add(1) == 1 {
			timer := time.NewTimer(dcReuseDelay)
			defer timer.Stop()
			select {
			case <-timer.C:
			case <-r.Context().Done():
				return
			}
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		dcAnswer(w, r)
	})
	if err := f.s.Put(erCtx(t), "k", []byte("dc-put")); err != nil {
		t.Errorf("%s = %v, want a nil error: %s", what, err, rule)
	}
	f.wantRequests(t, what, 1, 2, rule)
	f.wantOpened(t, what, 1, rule)
}

// TestS3LastTryClosesIdleConnections is ADR 0054 §9, P14, and §5: a Put gets
// three 503s, and its fourth and last try stalls. The client closes the idle
// connections before it returns that error, although no try follows, so the
// next call dials at once.
//
// Without the fix it FAILS on an assertion: the GetWithETag stalls on four old
// connections, and returns an error after about 5.4 s. The checks of the Put
// itself pass.
func TestS3LastTryClosesIdleConnections(t *testing.T) {
	t.Parallel()
	f := dcStart(t, false, dcWarm, func(f *dcFixture, w http.ResponseWriter, r *http.Request, old bool, n int) {
		switch {
		case n <= 3:
			w.WriteHeader(http.StatusServiceUnavailable)
		case n == 4:
			f.stall(r)
		default:
			dcOldIsDead(f, w, r, old, n)
		}
	})

	const put = "Put answered 503 three times, whose last try stalled"
	err := f.s.Put(erCtx(t), "k", []byte("dc-put"))
	if err == nil {
		t.Fatalf("%s = a nil error, want an error: Put gets four tries (ADR 0054 §5)", put)
	}
	if got, want := err.Error(), npStallText("PUT", "/b/k", dcLimit); got != want {
		t.Errorf("%s error text:\n got: %q\nwant: %q (ADR 0054 §4, rule 2)", put, got, want)
	}
	f.wantRequests(t, put, 4, 0, "Put gets four tries, and a 5xx closes no idle connection (ADR 0054 §5)")

	const (
		next = "the call after a Put whose last try stalled"
		rule = "after the last of four tries stalls, the client closes its idle connections before it returns the error " +
			"(ADR 0054 §5)"
	)
	f.wantObject(t, next, rule)
	f.wantRequests(t, next, 4, 1, rule)
}

// TestS3CancelDuringTheWaitClosesNothing is ADR 0054 §9, P15, and §5: the third
// try of a Put stalls, and the caller cancels its context during the wait of
// 800 ms after it. The client returns the caller's error and closes nothing,
// although that try failed, because it closes the idle connections only after
// the wait. A client that closes them before the wait makes the next call dial.
//
// The cancel comes 100 ms after the server sees the third try end, well inside
// the wait. A cancel at once could reach the client before it has checked the
// caller's context after the failed try. The call would then return before the
// wait begins, and a client that closes the connections before the wait would
// pass.
//
// Without the fix it PASSES: nothing closed the idle connections before. It
// guards §5's row on the caller's context.
func TestS3CancelDuringTheWaitClosesNothing(t *testing.T) {
	t.Parallel()
	const rule = "a caller whose context ends during the wait after a failed try closes no idle connection (ADR 0054 §5)"
	gone := make(chan struct{}, 1)
	f := dcStart(t, false, dcWarm, func(f *dcFixture, w http.ResponseWriter, r *http.Request, _ bool, n int) {
		switch {
		case n <= 2:
			w.WriteHeader(http.StatusServiceUnavailable)
		case n == 3:
			f.stall(r)
			if r.Context().Err() != nil {
				gone <- struct{}{}
			}
		default:
			dcAnswer(w, r)
		}
	})

	const what = "Put whose caller cancelled it during the wait after its third try"
	err := f.s.Put(gbcCancelAfter(t, gone, 100*time.Millisecond), "k", []byte("dc-put"))
	if !errors.Is(err, context.Canceled) {
		t.Errorf("%s = %v, want an error that matches context.Canceled (ADR 0054 §4, rule 1)", what, err)
	}
	f.wantRequests(t, what, 3, 0, "no try follows once the caller's context has ended (ADR 0054 §5)")

	const next = "the call after a Put whose caller cancelled it during a wait"
	f.wantObject(t, next, rule)
	f.wantRequests(t, next, 4, 0, rule)
	f.wantOpened(t, next, 0, rule)
}

// TestS3TooLargeObjectClosesNoConnection is ADR 0054 §9, P16, and §5: a 200
// whose Content-Length is above the read's limit is a reply, and the client
// refuses the object without a second try. It keeps its idle connections, and
// the next call takes one of them.
//
// Without the fix it PASSES: nothing closed the idle connections before. It
// guards §5's row on an object above the read's limit.
func TestS3TooLargeObjectClosesNoConnection(t *testing.T) {
	t.Parallel()
	const rule = "an object above the read's limit closes no idle connection (ADR 0054 §5)"
	f := dcStart(t, false, dcWarm, func(_ *dcFixture, w http.ResponseWriter, r *http.Request, _ bool, _ int) {
		dcAnswer(w, r)
	})

	const what = "GetWithETag of an object above the read's limit"
	_, _, err := f.s.GetWithETag(WithMaxBytes(erCtx(t), 8), "k")
	var tooLarge *TooLargeError
	if !errors.As(err, &tooLarge) {
		t.Errorf("%s = %v, want an error that wraps a *TooLargeError (ADR 0054 §5, ADR 0051 §2)", what, err)
	}
	f.wantRequests(t, what, 1, 0, "an object above the read's limit is not tried again (ADR 0054 §9)")

	const next = "the call after a GetWithETag of an object above the read's limit"
	f.wantObject(t, next, rule)
	f.wantRequests(t, next, 2, 0, rule)
	f.wantOpened(t, next, 0, rule)
}
