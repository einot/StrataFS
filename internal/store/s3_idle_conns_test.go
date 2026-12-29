package store

// Clean-room tests of the idle connections the S3 client keeps, written
// without reading the implementation.
//
// Spec: docs/adr/0063-the-block-layer-checks-every-fetch-bounds-what-it-holds-and-decides-every-upload.md §9
//
// The rule, from its paragraph "Connections": Go's HTTP transport keeps two
// idle connections for each host by default, so with many requests at once most
// connections would be closed and opened again. The S3 client keeps up to 128
// idle connections instead. Everything else stays as in http.DefaultTransport,
// except the protocol: ADR 0053 §1 changes that to HTTP/1.1 only, and
// s3_http1_test.go tests it.
//
// The burst test drives an *S3 made by NewS3 over an httptest.Server on
// 127.0.0.1, with keep-alives on. There is no sleep: a barrier in the handler
// holds each burst's requests until all of them are inside at once, and every
// wait has a bound.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const (
	// icWant is how many idle connections the client keeps (ADR 0063 §9).
	icWant = 128

	// icBarrierWait bounds the wait of one request at its burst's barrier.
	icBarrierWait = 5 * time.Second

	// icSlack is how many new connections a later burst may open. net/http
	// can return a connection to its idle pool a moment after the reply's
	// last read, so a burst may start before the last few are back.
	icSlack = 8
)

// icNew returns an *S3 over endpoint: path style, bucket b, us-east-1, the er*
// credentials and the default limit.
func icNew(t *testing.T, endpoint string) *S3 {
	t.Helper()
	s, err := NewS3(S3Config{
		Endpoint:  endpoint,
		Bucket:    "b",
		Region:    "us-east-1",
		Creds:     Credentials{AccessKeyID: erAccessKey, SecretAccessKey: erSecretKey},
		PathStyle: true,
	})
	if err != nil {
		t.Fatalf("NewS3: %v", err)
	}
	return s
}

// icBarrier holds the requests of one burst until want of them are inside.
type icBarrier struct {
	want int
	full chan struct{} // closed when the request number want arrives

	mu      sync.Mutex
	arrived int
}

func icNewBarrier(want int) *icBarrier {
	return &icBarrier{want: want, full: make(chan struct{})}
}

// wait returns nil once want requests have arrived, and an error if that takes
// longer than icBarrierWait or ctx ends first.
func (b *icBarrier) wait(ctx context.Context) error {
	b.mu.Lock()
	b.arrived++
	if b.arrived == b.want {
		close(b.full)
	}
	b.mu.Unlock()

	timer := time.NewTimer(icBarrierWait)
	defer timer.Stop()
	select {
	case <-b.full:
		return nil
	case <-timer.C:
		return errors.New("the barrier did not fill in time")
	case <-ctx.Done():
		return ctx.Err()
	}
}

// count returns how many requests have arrived.
func (b *icBarrier) count() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.arrived
}

// TestNewS3KeepsIdleConnections is ADR 0063 §9, "Connections": the transport of
// an *S3 made by NewS3 keeps up to 128 idle connections, in all and for one
// host, and its other connection settings are those of http.DefaultTransport.
// The settings of the protocol, which ADR 0053 §1 changes, are not compared
// here.
//
// Without the change it FAILS: MaxIdleConns is 100 and MaxIdleConnsPerHost is
// 0, which net/http reads as 2.
func TestNewS3KeepsIdleConnections(t *testing.T) {
	def, ok := http.DefaultTransport.(*http.Transport)
	if !ok {
		t.Fatalf("fixture: http.DefaultTransport is a %T, want an *http.Transport", http.DefaultTransport)
	}
	tr := icNew(t, "http://127.0.0.1:1").transport
	if tr == nil {
		t.Fatal("NewS3 left the transport nil, want a clone of http.DefaultTransport")
	}

	if tr.MaxIdleConns != icWant {
		t.Errorf("MaxIdleConns = %d, want %d (ADR 0063 §9)", tr.MaxIdleConns, icWant)
	}
	if tr.MaxIdleConnsPerHost != icWant {
		t.Errorf("MaxIdleConnsPerHost = %d, want %d: every request goes to one host (ADR 0063 §9)",
			tr.MaxIdleConnsPerHost, icWant)
	}

	const same = "want http.DefaultTransport's: ADR 0063 §9 changes only the idle connections, and ADR 0053 §1 only the " +
		"protocol"
	if tr.IdleConnTimeout != def.IdleConnTimeout {
		t.Errorf("IdleConnTimeout = %v, not %v; %s", tr.IdleConnTimeout, def.IdleConnTimeout, same)
	}
	if tr.MaxConnsPerHost != def.MaxConnsPerHost {
		t.Errorf("MaxConnsPerHost = %d, not %d; %s", tr.MaxConnsPerHost, def.MaxConnsPerHost, same)
	}
	if tr.DisableKeepAlives != def.DisableKeepAlives {
		t.Errorf("DisableKeepAlives = %v, not %v; %s", tr.DisableKeepAlives, def.DisableKeepAlives, same)
	}
}

// TestS3ReusesIdleConnectionsAcrossBursts is ADR 0063 §9, "Connections": after
// a burst of 128 Gets that were all in flight at once, and so opened 128
// connections, each of two more such bursts reuses them and opens at most
// icSlack new ones.
//
// Without the change it FAILS: the client keeps two idle connections, so each
// later burst opens about 126.
func TestS3ReusesIdleConnectionsAcrossBursts(t *testing.T) {
	const bursts = 3

	// The path of each request names its burst's barrier. The map is complete
	// before the server starts and only read after that.
	keyOf := func(burst, i int) string { return fmt.Sprintf("burst-%d-key-%d", burst, i) }
	barriers := make([]*icBarrier, bursts)
	byPath := make(map[string]*icBarrier, bursts*icWant)
	for burst := range barriers {
		barriers[burst] = icNewBarrier(icWant)
		for i := 0; i < icWant; i++ {
			byPath["/b/"+keyOf(burst, i)] = barriers[burst]
		}
	}

	// A failure is a 400, which the client does not try again.
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b := byPath[r.URL.Path]
		if b == nil || r.Method != http.MethodGet {
			http.Error(w, "ic: unexpected request", http.StatusBadRequest)
			return
		}
		if err := b.wait(r.Context()); err != nil {
			http.Error(w, "ic: "+err.Error(), http.StatusBadRequest)
			return
		}
		_, _ = io.WriteString(w, "ok")
	}))
	var opened atomic.Int64
	srv.Config.ConnState = func(_ net.Conn, state http.ConnState) {
		if state == http.StateNew {
			opened.Add(1)
		}
	}
	srv.Start()
	t.Cleanup(srv.Close)
	s := icNew(t, srv.URL)
	// Registered after srv.Close, so that it runs first.
	t.Cleanup(func() { s.transport.CloseIdleConnections() })

	for burst, barrier := range barriers {
		before := opened.Load()
		ctx := erCtx(t)
		errs := make([]error, icWant)
		var wg sync.WaitGroup
		for i := range errs {
			wg.Add(1)
			go func() {
				defer wg.Done()
				data, err := s.Get(ctx, keyOf(burst, i))
				if err == nil && string(data) != "ok" {
					err = fmt.Errorf("got the body %q, want %q", data, "ok")
				}
				errs[i] = err
			}()
		}
		wg.Wait()

		failed := 0
		var first error
		for _, err := range errs {
			if err != nil {
				failed++
				if first == nil {
					first = err
				}
			}
		}
		if failed > 0 {
			t.Fatalf("burst %d: %d of %d Gets failed, want none; %d requests reached the barrier, which waits %v for "+
				"%d at once; the first error: %v", burst+1, failed, icWant, barrier.count(), icBarrierWait, icWant, first)
		}

		n := opened.Load() - before
		if burst == 0 {
			if n < icWant {
				t.Fatalf("fixture: burst 1 opened %d connections, want at least %d: its requests were all in flight at "+
					"once", n, icWant)
			}
			continue
		}
		if n > icSlack {
			t.Errorf("burst %d of %d Gets opened %d new connections, want at most %d: the client keeps up to %d idle "+
				"connections and reuses them (ADR 0063 §9)", burst+1, icWant, n, icSlack, icWant)
		}
	}
}
