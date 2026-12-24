package store

// Clean-room tests of ADR 0054
// (docs/adr/0054-an-s3-request-fails-after-30-s-without-progress.md), section
// 9, for issue #226, written without reading the implementation.
//
// The rules:
//   - A try fails only after S3Config.Timeout with no progress. Progress is
//     the transport reading a piece of the request body, the reply headers
//     arriving, and a read of the reply body returning bytes (sections 1, 2).
//   - The timer runs until the reply body is closed, so an error body that
//     stalls is bounded too (section 2).
//   - Nothing limits the total time of a call (section 5).
//   - After a stall the try's error is exactly
//     `store: <METHOD> <u.Path>: no progress for <limit>: context deadline exceeded`,
//     and it matches context.DeadlineExceeded (section 4).
//   - Retried methods get four tries; PutIfMatch gets one (section 5).
//   - A Timeout of 0 means 30 s, and a negative one means no limit (section 1).
//
// Every test drives an *S3 made by NewS3 over an httptest.Server on
// 127.0.0.1 with keep-alives off, with path-style addressing, the bucket b,
// region us-east-1 and the er* credentials, and a short limit set through
// S3Config.Timeout. Every call runs under erCtx's bounded context. Only the
// server handlers sleep: P1 between the pieces of its reply, and P2 between
// the pieces of the body it reads.

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// npETag is the ETag the servers answer with, without its quotes.
const npETag = "np-etag"

// npCount counts the requests a server received, and the bytes of body it
// read.
type npCount struct {
	mu    sync.Mutex
	reqs  int
	bytes int64
}

func (c *npCount) add() {
	c.mu.Lock()
	c.reqs++
	c.mu.Unlock()
}

func (c *npCount) addBytes(n int64) {
	c.mu.Lock()
	c.bytes += n
	c.mu.Unlock()
}

func (c *npCount) get() (int, int64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.reqs, c.bytes
}

// npWantRequests requires exactly n requests.
func npWantRequests(t *testing.T, what string, c *npCount, n int, rule string) {
	t.Helper()
	if got, _ := c.get(); got != n {
		t.Errorf("%s: the server received %d request(s), want exactly %d: %s", what, got, n, rule)
	}
}

// npServe starts a server with h on 127.0.0.1, keep-alives off, closed by
// cleanup.
func npServe(t *testing.T, h http.HandlerFunc) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	srv.Config.SetKeepAlivesEnabled(false)
	return srv
}

// npNew returns an *S3 over endpoint: path style, bucket b, us-east-1, the er*
// credentials with the session token, and the progress limit timeout.
func npNew(t *testing.T, endpoint string, timeout time.Duration) *S3 {
	t.Helper()
	s, err := NewS3(S3Config{
		Endpoint:  endpoint,
		Bucket:    "b",
		Region:    "us-east-1",
		Creds:     Credentials{AccessKeyID: erAccessKey, SecretAccessKey: erSecretKey, SessionToken: erSessionToken},
		PathStyle: true,
		Timeout:   timeout,
	})
	if err != nil {
		t.Fatalf("NewS3: %v", err)
	}
	return s
}

// npBytes returns n deterministic bytes.
func npBytes(n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(i*31 + i>>8 + 7)
	}
	return b
}

// npStaller starts a server whose handler reads the body whole, counts the
// request, and then calls after (if it is not nil) and blocks until the client
// goes away or the test ends. It returns an *S3 over it with the limit
// timeout. The release is registered after srv.Close, so that it runs first.
func npStaller(t *testing.T, timeout time.Duration, after func(w http.ResponseWriter)) (*S3, *npCount) {
	t.Helper()
	cnt := &npCount{}
	release := make(chan struct{})
	srv := npServe(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		cnt.add()
		if after != nil {
			after(w)
		}
		select {
		case <-r.Context().Done():
		case <-release:
		}
	})
	t.Cleanup(func() { close(release) })
	return npNew(t, srv.URL, timeout), cnt
}

// npStallText is the exact error of a try that stalled (ADR 0054 section 4,
// rule 2).
func npStallText(method, path string, limit time.Duration) string {
	return "store: " + method + " " + path + ": no progress for " + limit.String() + ": context deadline exceeded"
}

// TestS3SlowDownloadThatKeepsMovingSucceeds is ADR 0054 section 9, P1, and
// sections 2 and 5: with a limit of 1 s, a reply body of 25 pieces of 1024
// bytes, one every 100 ms, arrives whole after at least 2.4 s, from one
// request, because each read that returns bytes is progress and nothing limits
// the total time.
//
// Without the fix it FAILS: the client timeout ends each try after 1 s.
func TestS3SlowDownloadThatKeepsMovingSucceeds(t *testing.T) {
	t.Parallel()
	const (
		pieces    = 25
		pieceSize = 1024
		gap       = 100 * time.Millisecond
	)
	want := npBytes(pieces * pieceSize)
	cnt := &npCount{}
	srv := npServe(t, func(w http.ResponseWriter, r *http.Request) {
		cnt.add()
		_, _ = io.Copy(io.Discard, r.Body)
		if r.Method != http.MethodGet || r.URL.Path != "/b/root" {
			http.Error(w, "np: unexpected request", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Length", strconv.Itoa(len(want)))
		w.Header().Set("ETag", `"`+npETag+`"`)
		w.WriteHeader(http.StatusOK)
		rc := http.NewResponseController(w)
		for i := 0; i < pieces; i++ {
			if _, err := w.Write(want[i*pieceSize : (i+1)*pieceSize]); err != nil {
				return
			}
			_ = rc.Flush()
			time.Sleep(gap)
		}
	})
	s := npNew(t, srv.URL, time.Second)

	start := time.Now()
	data, etag, err := s.GetWithETag(erCtx(t), "root")
	elapsed := time.Since(start)

	const what = "GetWithETag of a body sent in 25 pieces, one every 100 ms, with a limit of 1 s"
	if err != nil {
		t.Errorf("%s = %v, want a nil error: a read of the reply body that returns bytes is progress, and "+
			"nothing limits the total time (ADR 0054 sections 2 and 5)", what, err)
	}
	if !bytes.Equal(data, want) {
		t.Errorf("%s returned %d bytes, want exactly the %d bytes sent (ADR 0054 section 2)", what, len(data), len(want))
	}
	if etag != npETag {
		t.Errorf("%s returned the ETag %q, want %q (ADR 0054 section 2)", what, etag, npETag)
	}
	if floor := 2400 * time.Millisecond; elapsed < floor {
		t.Errorf("%s returned after %v, want at least %v: the server cannot have sent the body sooner", what, elapsed,
			floor)
	}
	npWantRequests(t, what, cnt, 1, "a try that keeps making progress does not fail (ADR 0054 section 2)")
}

// TestS3SlowUploadThatKeepsMovingSucceeds is ADR 0054 section 9, P2, and
// sections 2 and 5: with a limit of 1 s, a PutIfMatch of 32 MiB that the
// server reads 64 KiB at a time, every 25 ms, for at least 2.5 s, and then all
// at once, returns the server's ETag after at least 2.5 s, from one request
// that carried the whole body. A piece of the request body that the transport
// reads is progress.
//
// The 32 MiB is larger than the kernel's send and receive buffers together,
// plus the about 6.4 MiB the slow phase reads, so the client is still sending
// when the slow phase ends.
//
// Without the fix it FAILS: the client timeout ends the one try.
func TestS3SlowUploadThatKeepsMovingSucceeds(t *testing.T) {
	t.Parallel()
	const (
		size    = 32 << 20
		piece   = 64 << 10
		gap     = 25 * time.Millisecond
		slowFor = 2500 * time.Millisecond
	)
	data := npBytes(size)
	cnt := &npCount{}
	srv := npServe(t, func(w http.ResponseWriter, r *http.Request) {
		cnt.add()
		start := time.Now()
		buf := make([]byte, piece)
		var n int64
		for time.Since(start) < slowFor {
			m, err := io.ReadFull(r.Body, buf)
			n += int64(m)
			if err != nil {
				break
			}
			time.Sleep(gap)
		}
		m, _ := io.Copy(io.Discard, r.Body)
		n += m
		cnt.addBytes(n)
		w.Header().Set("ETag", `"`+npETag+`"`)
		w.WriteHeader(http.StatusOK)
	})
	s := npNew(t, srv.URL, time.Second)

	start := time.Now()
	etag, err := s.PutIfMatch(erCtx(t), "k", data, "e1")
	elapsed := time.Since(start)

	const what = "PutIfMatch of 32 MiB read 64 KiB every 25 ms for 2.5 s, with a limit of 1 s"
	if err != nil {
		t.Errorf("%s = %v, want a nil error: a piece of the request body that the transport reads is progress, "+
			"and nothing limits the total time (ADR 0054 sections 2 and 5)", what, err)
	}
	if etag != npETag {
		t.Errorf("%s returned the ETag %q, want %q (ADR 0054 section 2)", what, etag, npETag)
	}
	if elapsed < slowFor {
		t.Errorf("%s returned after %v, want at least %v: the server answers only after its slow phase", what,
			elapsed, slowFor)
	}
	reqs, got := cnt.get()
	if reqs != 1 {
		t.Errorf("%s: the server received %d request(s), want exactly 1: PutIfMatch gets one try (ADR 0054 "+
			"section 5)", what, reqs)
	}
	if got != size {
		t.Errorf("%s: the server read %d bytes of body, want %d (ADR 0054 section 2)", what, got, size)
	}
}

// TestS3StalledDownloadFails is ADR 0054 section 9, P3, and sections 4 and 5:
// with a limit of 300 ms, every answer to GetWithETag of root sends half its
// body and stalls. The call fails after four tries, with exactly the text
// `store: GET /b/root: no progress for 300ms: context deadline exceeded`,
// and the error matches context.DeadlineExceeded.
//
// Without the fix it FAILS on the text: it says "reading the reply" and
// names the client timeout.
func TestS3StalledDownloadFails(t *testing.T) {
	t.Parallel()
	const limit = 300 * time.Millisecond
	c := gbcNamed(t, "GetWithETag")
	s, g := gbcStart(t, limit, c.answer(gbcStall), c.answer(gbcStall), c.answer(gbcStall), c.answer(gbcStall))
	res := c.do(erCtx(t), s)
	if res.err == nil {
		t.Fatalf("GetWithETag of a body that stalls = a nil error, want an error (ADR 0054 section 2)")
	}
	if len(res.data) != 0 || res.etag != "" {
		t.Errorf("GetWithETag returned data %q and ETag %q with its error, want none (ADR 0054 section 4)",
			res.data, res.etag)
	}
	want := npStallText("GET", "/b/root", limit)
	if got := res.err.Error(); got != want {
		t.Errorf("GetWithETag error text:\n got: %q\nwant: %q\na stall gives the error of ADR 0054 section 4, rule 2, "+
			"not \"reading the reply\" (ADR 0054 Assumption 6)", got, want)
	}
	if !errors.Is(res.err, context.DeadlineExceeded) {
		t.Errorf("GetWithETag error %q does not match context.DeadlineExceeded, want it to (ADR 0054 section 4)",
			res.err)
	}
	gbcWantSameRequests(t, c, g, 4)
}

// TestS3StalledSwapIsSentOnce is ADR 0054 section 9, P4, and sections 4 and 5:
// with a limit of 300 ms, a server that reads the request and never answers
// makes PutIfMatch of k fail after one try, with no ETag and exactly the text
// `store: PUT /b/k: no progress for 300ms: context deadline exceeded`, after
// at least 300 ms and less than 2.3 s.
//
// Without the fix it FAILS on the text: it quotes the URL. Its count of 1
// passes.
func TestS3StalledSwapIsSentOnce(t *testing.T) {
	t.Parallel()
	const limit = 300 * time.Millisecond
	s, cnt := npStaller(t, limit, nil)

	start := time.Now()
	etag, err := s.PutIfMatch(erCtx(t), "k", []byte("np-swap"), "e1")
	elapsed := time.Since(start)

	const what = "PutIfMatch against a server that never answers, with a limit of 300 ms"
	if etag != "" {
		t.Errorf("%s returned the ETag %q, want \"\" (ADR 0054 section 5)", what, etag)
	}
	if err == nil {
		t.Fatalf("%s = a nil error, want an error (ADR 0054 section 4)", what)
	}
	want := npStallText("PUT", "/b/k", limit)
	if got := err.Error(); got != want {
		t.Errorf("%s error text:\n got: %q\nwant: %q (ADR 0054 section 4, rule 2)", what, got, want)
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("%s error %q does not match context.DeadlineExceeded, want it to (ADR 0054 section 4)", what, err)
	}
	if elapsed < limit {
		t.Errorf("%s failed after %v, want at least %v: a try fails only after the limit with no progress (ADR "+
			"0054 section 2)", what, elapsed, limit)
	}
	if ceiling := 2300 * time.Millisecond; elapsed >= ceiling {
		t.Errorf("%s failed after %v, want less than %v: a stall ends the one try after the limit (ADR 0054 "+
			"sections 2 and 5)", what, elapsed, ceiling)
	}
	npWantRequests(t, what, cnt, 1, "PutIfMatch gets one try (ADR 0054 section 5)")
}

// TestS3StalledErrorBodyIsBounded is ADR 0054 section 9, P5, and section 2: with
// a limit of 300 ms, a 403 whose body announces 1000 bytes, sends 10 and
// stalls, makes Put of k fail with an error that names HTTP 403 in less than
// 2.3 s, after one request, because the timer runs until the reply body is
// closed.
//
// Without the fix it PASSES: the client timeout bounded the body too. It
// guards ADR 0054 section 2.
func TestS3StalledErrorBodyIsBounded(t *testing.T) {
	t.Parallel()
	const limit = 300 * time.Millisecond
	s, cnt := npStaller(t, limit, func(w http.ResponseWriter) {
		w.Header().Set("Content-Length", "1000")
		w.WriteHeader(http.StatusForbidden)
		_, _ = io.WriteString(w, "np-denied!")
		_ = http.NewResponseController(w).Flush()
	})

	start := time.Now()
	err := s.Put(erCtx(t), "k", []byte("x"))
	elapsed := time.Since(start)

	const what = "Put answered 403 with a body that stalls, with a limit of 300 ms"
	if err == nil {
		t.Fatalf("%s = a nil error, want an error (ADR 0054 section 2)", what)
	}
	if text := err.Error(); !strings.Contains(text, "HTTP 403") {
		t.Errorf("%s error text = %q, want it to contain %q (ADR 0054 section 2)", what, text, "HTTP 403")
	}
	if ceiling := 2300 * time.Millisecond; elapsed >= ceiling {
		t.Errorf("%s failed after %v, want less than %v: the timer runs until the reply body is closed, so an "+
			"error body that stalls is bounded (ADR 0054 section 2)", what, elapsed, ceiling)
	}
	npWantRequests(t, what, cnt, 1, "a 403 is not tried again (ADR 0054 section 5)")
}

// TestS3NegativeLimitSetsNone is ADR 0054 section 9, P6, and section 1: with
// S3Config.Timeout -1 there is no progress limit, so PutIfMatch against a
// server that never answers ends only when the caller's context does, after
// at least 1 s, with an error that matches context.DeadlineExceeded, after one
// request.
//
// Without the fix it PASSES: a negative timeout set no limit before either.
// It guards ADR 0054 section 1.
func TestS3NegativeLimitSetsNone(t *testing.T) {
	t.Parallel()
	s, cnt := npStaller(t, -1, nil)

	// start comes before the context, so that the deadline is never earlier
	// than start + 1 s, even if the goroutine is paused between the two.
	start := time.Now()
	ctx, cancel := context.WithTimeout(erCtx(t), time.Second)
	defer cancel()
	_, err := s.PutIfMatch(ctx, "k", []byte("np-swap"), "e1")
	elapsed := time.Since(start)

	const what = "PutIfMatch against a server that never answers, with Timeout -1 and a context of 1 s"
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("%s = %v, want an error that matches context.DeadlineExceeded: the caller's context ended (ADR "+
			"0054 sections 1 and 4)", what, err)
	}
	if elapsed < time.Second {
		t.Errorf("%s failed after %v, want at least 1s: a negative Timeout means no limit (ADR 0054 section 1)",
			what, elapsed)
	}
	npWantRequests(t, what, cnt, 1, "PutIfMatch gets one try (ADR 0054 section 5)")
}
