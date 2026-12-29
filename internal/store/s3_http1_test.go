package store

// Clean-room tests of ADR 0053
// (docs/adr/0053-the-s3-client-follows-no-redirect-and-quotes-no-url.md), §1
// "HTTP/1.1 only" and §8, R7 to R9, for issue #255, written without reading the
// implementation.
//
// The rule: the client never speaks HTTP/2 to the store. NewS3 sets three things
// on its clone of http.DefaultTransport: Protocols holds HTTP/1 and nothing
// else, TLSClientConfig.NextProtos is a new slice with the one entry http/1.1,
// and ForceAttemptHTTP2 is false. http.DefaultTransport does not change.
//
// R7 and R8 drive an *S3 made by NewS3 over an httptest.Server with TLS on
// 127.0.0.1. They give the client the server's certificate and change nothing
// else in it. There is no sleep in the tests. R8's tries all fail, and the
// client waits 200, 400 and 800 ms between them, so R8 takes about 1.4 s.

import (
	"crypto/tls"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

// http1Trust makes s trust the certificate of srv. It sets only RootCAs, in the
// TLS configuration that NewS3 made. Replacing the whole configuration would
// also replace the NextProtos that NewS3 left there, and so hide the fault that
// these tests look for.
func http1Trust(t *testing.T, s *S3, srv *httptest.Server) {
	t.Helper()
	tr, ok := srv.Client().Transport.(*http.Transport)
	if !ok {
		t.Fatalf("fixture: the test server's client has a %T, want an *http.Transport", srv.Client().Transport)
	}
	cfg := s.transport.TLSClientConfig
	if cfg == nil {
		t.Fatal("NewS3 left TLSClientConfig nil, want one whose NextProtos is [http/1.1] (ADR 0053 §1)")
	}
	cfg.RootCAs = tr.TLSClientConfig.RootCAs
}

// http1Req is what R7's server saw of one request.
type http1Req struct {
	major      int
	negotiated string
	remote     string
}

// TestS3NegotiatesHTTP1 is ADR 0053 §8, R7, and §1: a TLS server offers h2 and
// then http/1.1, and four Gets are in flight at once. Each request comes over
// HTTP/1.1, which the handshake chose by name, and on a connection of its own.
// All four Gets succeed.
//
// Without the change it FAILS: the requests come over HTTP/2, on one connection.
// It FAILS too if NewS3 sets only Protocols: the client still offers h2, the
// server chooses it, and the Gets fail.
func TestS3NegotiatesHTTP1(t *testing.T) {
	t.Parallel()
	const gets = 4

	var (
		mu   sync.Mutex
		reqs []http1Req
	)
	barrier := icNewBarrier(gets)
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		req := http1Req{major: r.ProtoMajor, remote: r.RemoteAddr}
		if r.TLS != nil {
			req.negotiated = r.TLS.NegotiatedProtocol
		}
		mu.Lock()
		reqs = append(reqs, req)
		mu.Unlock()

		// A failure is a 400, which the client does not try again.
		if err := barrier.wait(r.Context()); err != nil {
			http.Error(w, "http1: "+err.Error(), http.StatusBadRequest)
			return
		}
		_, _ = io.WriteString(w, "ok")
	}))
	srv.EnableHTTP2 = true
	srv.TLS = &tls.Config{NextProtos: []string{"h2", "http/1.1"}}
	srv.StartTLS()
	t.Cleanup(srv.Close)
	s := npNew(t, srv.URL, 0)
	// Registered after srv.Close, so that it runs first.
	t.Cleanup(func() { s.transport.CloseIdleConnections() })
	http1Trust(t, s, srv)

	ctx := erCtx(t)
	errs := make([]error, gets)
	var wg sync.WaitGroup
	for i := range errs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			data, err := s.Get(ctx, fmt.Sprintf("k%d", i))
			if err == nil && string(data) != "ok" {
				err = fmt.Errorf("got the body %q, want %q", data, "ok")
			}
			errs[i] = err
		}()
	}
	wg.Wait()

	for i, err := range errs {
		if err != nil {
			t.Errorf("Get %d of %d at once = %v, want a nil error: the server takes http/1.1 (ADR 0053 §1)", i+1, gets, err)
		}
	}

	mu.Lock()
	defer mu.Unlock()
	if len(reqs) != gets {
		t.Errorf("the server received %d request(s), want exactly %d: each Get succeeds at its first try", len(reqs), gets)
	}
	conns := make(map[string]bool)
	for i, req := range reqs {
		conns[req.remote] = true
		if req.major != 1 {
			t.Errorf("request %d came over HTTP/%d, want HTTP/1.1: the client never speaks HTTP/2 (ADR 0053 §1)", i+1,
				req.major)
		}
		if req.negotiated != "http/1.1" {
			t.Errorf("request %d: the handshake negotiated %q, want %q: the client offers http/1.1 by name, and nothing "+
				"else (ADR 0053 §1)", i+1, req.negotiated, "http/1.1")
		}
	}
	if len(conns) != gets {
		t.Errorf("%d Gets at once came on %d connection(s), want %d: on HTTP/1.1 each request has a connection of its own "+
			"(ADR 0053 §1)", gets, len(conns), gets)
	}
}

// TestS3EndpointWithHTTP2OnlyIsAnError is ADR 0053 §8, R8, and §1: a TLS server
// takes h2, and shares no protocol with a client that does not offer it. Get of
// k fails after four tries, with a text that begins `store: GET /b/k: ` and
// holds `no application protocol`. No request reaches the handler.
//
// The server chooses its list for each client, because Go's own server with h2
// alone takes an HTTP/1.1 client all the same.
//
// Without the change it FAILS: Get succeeds over HTTP/2.
func TestS3EndpointWithHTTP2OnlyIsAnError(t *testing.T) {
	t.Parallel()
	var handshakes, requests atomic.Int64
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		_, _ = io.WriteString(w, "ok")
	}))
	srv.EnableHTTP2 = true
	// The server logs each handshake that fails, which this test wants.
	srv.Config.ErrorLog = log.New(io.Discard, "", 0)
	srv.TLS = &tls.Config{
		GetConfigForClient: func(hello *tls.ClientHelloInfo) (*tls.Config, error) {
			handshakes.Add(1)
			// StartTLS has put the certificates into srv.TLS by now.
			cfg := srv.TLS.Clone()
			cfg.NextProtos = []string{"strata-test"}
			if slices.Contains(hello.SupportedProtos, "h2") {
				cfg.NextProtos = []string{"h2"}
			}
			return cfg, nil
		},
	}
	srv.StartTLS()
	t.Cleanup(srv.Close)
	s := npNew(t, srv.URL, 0)
	// Registered after srv.Close, so that it runs first.
	t.Cleanup(func() { s.transport.CloseIdleConnections() })
	http1Trust(t, s, srv)

	const what = "Get from an endpoint with HTTP/2 only"
	data, err := s.Get(erCtx(t), "k")
	if n := requests.Load(); n != 0 {
		t.Errorf("%s: the handler received %d request(s), want none: the handshake fails (ADR 0053 §1)", what, n)
	}
	if err == nil {
		t.Fatalf("%s = %q and a nil error, want an error: the client never speaks HTTP/2 (ADR 0053 §1)", what, data)
	}
	text := err.Error()
	if want := "store: GET /b/k: "; !strings.HasPrefix(text, want) {
		t.Errorf("%s error text = %q, want it to begin %q (ADR 0053 §4)", what, text, want)
	}
	if want := "no application protocol"; !strings.Contains(text, want) {
		t.Errorf("%s error text = %q, want it to contain %q: the client offers http/1.1 by name, so the server ends the "+
			"handshake with that alert (ADR 0053 §1)", what, text, want)
	}
	if n := handshakes.Load(); n != 4 {
		t.Errorf("%s: the server saw %d handshake(s), want exactly 4: Get gets four tries (ADR 0054 §5)", what, n)
	}
}

// http1Protocols returns the text of p, which can be nil.
func http1Protocols(p *http.Protocols) string {
	if p == nil {
		return "nil"
	}
	return p.String()
}

// http1NextProtos returns a copy of the NextProtos of tr, or nil if tr has no TLS
// configuration. It copies the elements, because a clone of a TLS configuration
// shares the array with the original: a write into the array would change a
// slice that was only kept, and a comparison would find no difference.
func http1NextProtos(tr *http.Transport) []string {
	if tr.TLSClientConfig == nil {
		return nil
	}
	return slices.Clone(tr.TLSClientConfig.NextProtos)
}

// TestNewS3SetsHTTP1Only is ADR 0053 §8, R9, and §1: the transport of each of
// two clients has HTTP/1 and no other protocol, exactly http/1.1 in NextProtos,
// and ForceAttemptHTTP2 false. The two share no TLS configuration, and
// http.DefaultTransport is as it was before them.
//
// Without the change it FAILS: Protocols is nil, NextProtos holds h2, and
// ForceAttemptHTTP2 is true. If NewS3 sets only Protocols, it FAILS on the other
// two.
func TestNewS3SetsHTTP1Only(t *testing.T) {
	def, ok := http.DefaultTransport.(*http.Transport)
	if !ok {
		t.Fatalf("fixture: http.DefaultTransport is a %T, want an *http.Transport", http.DefaultTransport)
	}
	// The first Clone prepares http.DefaultTransport for HTTP/2, which writes its
	// NextProtos. After this one, NewS3 has no reason to change anything.
	_ = def.Clone()
	protocolsBefore := http1Protocols(def.Protocols)
	nextBefore := http1NextProtos(def)

	first := icNew(t, "https://127.0.0.1:1").transport
	second := icNew(t, "https://127.0.0.1:1").transport

	if got := http1Protocols(def.Protocols); got != protocolsBefore {
		t.Errorf("after two calls of NewS3, Protocols of http.DefaultTransport is %s, want %s as before them (ADR 0053 §1)",
			got, protocolsBefore)
	}
	nextAfter := http1NextProtos(def)
	if !slices.Equal(nextAfter, nextBefore) {
		t.Errorf("after two calls of NewS3, NextProtos of http.DefaultTransport is %q, want %q as before them (ADR 0053 §1)",
			nextAfter, nextBefore)
	}
	// An earlier test can have called NewS3, and a write into the shared array
	// would then be in nextBefore already. So the exact list is needed too. With
	// http2client=0 Go does not prepare the list, and there is none to compare.
	if !strings.Contains(os.Getenv("GODEBUG"), "http2client=0") {
		if want := []string{"h2", "http/1.1"}; !slices.Equal(nextAfter, want) {
			t.Errorf("after two calls of NewS3, NextProtos of http.DefaultTransport is %q, want exactly %q: NewS3 never "+
				"writes into the list that its clone shares (ADR 0053 §1)", nextAfter, want)
		}
	}

	var http1 http.Protocols
	http1.SetHTTP1(true)
	for _, c := range []struct {
		name string
		tr   *http.Transport
	}{
		{"the first client", first},
		{"the second client", second},
	} {
		if c.tr == nil {
			t.Fatalf("%s has no transport, want a clone of http.DefaultTransport (ADR 0053 §1)", c.name)
		}
		if c.tr.Protocols == nil || *c.tr.Protocols != http1 {
			t.Errorf("%s: Protocols = %s, want %s: HTTP/1 and nothing else (ADR 0053 §1)", c.name,
				http1Protocols(c.tr.Protocols), http1)
		}
		if got, want := http1NextProtos(c.tr), []string{"http/1.1"}; !slices.Equal(got, want) {
			t.Errorf("%s: NextProtos = %q, want exactly %q: the transport sends the list as it is, so h2 in it lets the "+
				"server choose HTTP/2 (ADR 0053 §1)", c.name, got, want)
		}
		if c.tr.ForceAttemptHTTP2 {
			t.Errorf("%s: ForceAttemptHTTP2 = true, want false (ADR 0053 §1)", c.name)
		}
		if c.tr.TLSClientConfig != nil && c.tr.TLSClientConfig == def.TLSClientConfig {
			t.Errorf("%s shares its TLS configuration with http.DefaultTransport, want one of its own (ADR 0053 §1)", c.name)
		}
	}
	if first.TLSClientConfig != nil && first.TLSClientConfig == second.TLSClientConfig {
		t.Error("the two clients share one TLS configuration, want one for each (ADR 0053 §8, R9)")
	}
}
