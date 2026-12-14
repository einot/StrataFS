package store

// Clean-room tests of ADR 0050
// (docs/adr/0050-a-get-whose-body-breaks-off-is-tried-again.md), sections 1 to
// 4, for issue #224, written without reading the implementation: the S3 client
// tries a GET again when the body of its reply breaks off.
//
// The rule: a GET is sent up to four times. No reply, a 5xx, a 429, and a 200
// or 206 whose body cannot be read whole share that one budget, with waits of
// 200, 400 and 800 ms. Each page of a listing has its own budget. The result
// comes from one reply only.
//
// Every test drives an *S3 over a real socket: an httptest.Server that takes
// its answers in order from a script and records each request. A request past
// the end of the script is recorded and answered 400, so a try too many shows
// up as a wrong count. Keep-alives are off, since net/http can itself resend a
// GET on a reused connection, which would make the counts wrong.
//
// Time: only lower bounds are asserted, except that every call runs under a
// context of at most 10 s (erCtx), which guards against a hang. A call that
// fails all four tries takes about 1.4 s, so the tests run in parallel.

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// gbcKind says how the server gives an answer.
type gbcKind int

const (
	// gbcWhole sends the headers, the Content-Length and every byte.
	gbcWhole gbcKind = iota
	// gbcCut sends the same headers, the full Content-Length and half of the
	// bytes, and then closes the connection.
	gbcCut
	// gbcCutChunked is gbcCut without a Content-Length.
	gbcCutChunked
	// gbcClosed closes the connection before anything is written.
	gbcClosed
	// gbcStall is gbcCut, but it keeps the connection open after the bytes
	// until the client goes away or the test ends.
	gbcStall
)

// gbcAnswer is one scripted answer. header holds name, value pairs. signal, if
// it is not nil, is closed once the bytes before the cut or stall are flushed.
type gbcAnswer struct {
	kind   gbcKind
	status int
	body   string
	header []string
	signal chan struct{}
}

// gbcAns builds an answer.
func gbcAns(kind gbcKind, status int, body string, header ...string) gbcAnswer {
	return gbcAnswer{kind: kind, status: status, body: body, header: header}
}

// gbcStatus is a whole answer with an empty body.
func gbcStatus(status int) gbcAnswer { return gbcAns(gbcWhole, status, "") }

// gbcNoReply closes the connection before anything is written.
func gbcNoReply() gbcAnswer { return gbcAns(gbcClosed, 0, "") }

// gbcSignalled returns a with a signal, and that signal.
func gbcSignalled(a gbcAnswer) (gbcAnswer, <-chan struct{}) {
	a.signal = make(chan struct{})
	return a, a.signal
}

// gbcReq is one request the server received.
type gbcReq struct {
	method   string
	path     string
	query    string
	rangeHdr string
	at       time.Time
}

// gbcServer answers requests in order from script and records them.
type gbcServer struct {
	url     string
	release chan struct{}

	mu     sync.Mutex
	script []gbcAnswer
	reqs   []gbcReq
}

func (g *gbcServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	at := time.Now()
	// Read the request to its end, so that an abort is not a reset.
	_, _ = io.Copy(io.Discard, r.Body)

	g.mu.Lock()
	i := len(g.reqs)
	g.reqs = append(g.reqs, gbcReq{
		method:   r.Method,
		path:     r.URL.Path,
		query:    r.URL.RawQuery,
		rangeHdr: r.Header.Get("Range"),
		at:       at,
	})
	scripted := i < len(g.script)
	var a gbcAnswer
	if scripted {
		a = g.script[i]
	}
	g.mu.Unlock()

	if !scripted {
		http.Error(w, "gbc: past the end of the script", http.StatusBadRequest)
		return
	}
	if a.kind == gbcClosed {
		panic(http.ErrAbortHandler)
	}
	for j := 0; j+1 < len(a.header); j += 2 {
		w.Header().Set(a.header[j], a.header[j+1])
	}
	if a.kind != gbcCutChunked {
		w.Header().Set("Content-Length", strconv.Itoa(len(a.body)))
	}
	w.WriteHeader(a.status)
	if a.kind == gbcWhole {
		_, _ = io.WriteString(w, a.body)
		return
	}
	_, _ = io.WriteString(w, a.body[:len(a.body)/2])
	// Without the Flush the client would see no headers.
	_ = http.NewResponseController(w).Flush()
	if a.signal != nil {
		close(a.signal)
	}
	if a.kind == gbcStall {
		select {
		case <-r.Context().Done():
		case <-g.release:
		}
	}
	panic(http.ErrAbortHandler)
}

// requests returns a copy of every request so far, in arrival order.
func (g *gbcServer) requests() []gbcReq {
	g.mu.Lock()
	defer g.mu.Unlock()
	return slices.Clone(g.reqs)
}

// gbcStart starts a server that answers from script and returns an *S3 over it,
// with the client timeout given (0 means the default). The cleanup releases a
// stalled answer before it closes the server.
func gbcStart(t *testing.T, timeout time.Duration, script ...gbcAnswer) (*S3, *gbcServer) {
	t.Helper()
	g := &gbcServer{release: make(chan struct{}), script: script}
	srv := httptest.NewServer(g)
	t.Cleanup(srv.Close)
	t.Cleanup(func() { close(g.release) })
	srv.Config.SetKeepAlivesEnabled(false)
	g.url = srv.URL

	s, err := NewS3(S3Config{
		Endpoint:  srv.URL,
		Bucket:    "b",
		Region:    "us-east-1",
		Creds:     Credentials{AccessKeyID: erAccessKey, SecretAccessKey: erSecretKey, SessionToken: erSessionToken},
		PathStyle: true,
		Timeout:   timeout,
	})
	if err != nil {
		t.Fatalf("NewS3: %v", err)
	}
	return s, g
}

// gbcObject is the object at /b/root, and gbcETag its ETag without quotes.
const (
	gbcObject = `{"version":1,"epoch":7,"snapshot":"snapshots/0000000007-gbc"}`
	gbcETag   = "etag-root"
)

// The range the GetRange calls ask for, and the header it makes.
const (
	gbcOff      = 3
	gbcLen      = 10
	gbcRangeHdr = "bytes=3-12"
)

// gbcReading is the part of the error text that says that the body broke off
// (ADR 0050 section 2).
const gbcReading = "reading the reply"

// gbcRoot is an answer to a GET of /b/root.
func gbcRoot(kind gbcKind) gbcAnswer {
	return gbcAns(kind, http.StatusOK, gbcObject, "ETag", `"`+gbcETag+`"`)
}

// gbcPage is an answer to a listing request.
func gbcPage(kind gbcKind, body string) gbcAnswer {
	return gbcAns(kind, http.StatusOK, body, "Content-Type", "application/xml")
}

// gbcResult is what any of the reading calls returned.
type gbcResult struct {
	data []byte
	etag string
	objs []ObjectInfo
	err  error
}

// gbcCall is one of the calls that read the body of a GET: the request it
// makes, the answer it gets, and the result of that answer when it is whole.
type gbcCall struct {
	name     string
	path     string
	rangeHdr string
	answer   func(kind gbcKind) gbcAnswer
	do       func(ctx context.Context, s *S3) gbcResult
	wantData string
	wantETag string
	wantKeys []string
}

// gbcCalls returns Get, GetWithETag, GetRange and List.
func gbcCalls() []gbcCall {
	return []gbcCall{
		{
			"Get", "/b/root", "", gbcRoot,
			func(ctx context.Context, s *S3) gbcResult {
				data, err := s.Get(ctx, "root")
				return gbcResult{data: data, err: err}
			},
			gbcObject, "", nil,
		},
		{
			"GetWithETag", "/b/root", "", gbcRoot,
			gbcGetWithETag,
			gbcObject, gbcETag, nil,
		},
		{
			"GetRange", "/b/root", gbcRangeHdr,
			func(kind gbcKind) gbcAnswer {
				return gbcAns(kind, http.StatusPartialContent, gbcObject[gbcOff:gbcOff+gbcLen],
					"Content-Range", "bytes 3-12/"+strconv.Itoa(len(gbcObject)))
			},
			func(ctx context.Context, s *S3) gbcResult {
				data, err := s.GetRange(ctx, "root", gbcOff, gbcLen)
				return gbcResult{data: data, err: err}
			},
			gbcObject[gbcOff : gbcOff+gbcLen], "", nil,
		},
		{
			"List", "/b", "",
			func(kind gbcKind) gbcAnswer { return gbcPage(kind, pgXML(false, "", "a", "b")) },
			gbcListAll,
			"", "", []string{"a", "b"},
		},
	}
}

// gbcNamed returns the call of gbcCalls with that name.
func gbcNamed(t *testing.T, name string) gbcCall {
	t.Helper()
	for _, c := range gbcCalls() {
		if c.name == name {
			return c
		}
	}
	t.Fatalf("fixture: no call named %q", name)
	return gbcCall{}
}

// gbcGetWithETag calls GetWithETag on root.
func gbcGetWithETag(ctx context.Context, s *S3) gbcResult {
	data, etag, err := s.GetWithETag(ctx, "root")
	return gbcResult{data: data, etag: etag, err: err}
}

// gbcListAll lists the whole bucket.
func gbcListAll(ctx context.Context, s *S3) gbcResult {
	objs, err := s.List(ctx, "", "", 0)
	return gbcResult{objs: objs, err: err}
}

// gbcWantWhole requires a nil error and exactly the result of c's whole answer.
func gbcWantWhole(t *testing.T, c gbcCall, res gbcResult) {
	t.Helper()
	if res.err != nil {
		t.Fatalf("%s = %v, want a nil error: the body that broke off is tried again (ADR 0050 section 1)", c.name, res.err)
	}
	if string(res.data) != c.wantData {
		t.Errorf("%s data = %q, want exactly %q (ADR 0050 section 1)", c.name, res.data, c.wantData)
	}
	if res.etag != c.wantETag {
		t.Errorf("%s ETag = %q, want %q (ADR 0050 section 1)", c.name, res.etag, c.wantETag)
	}
	if got := pgKeys(res.objs); !slices.Equal(got, c.wantKeys) {
		t.Errorf("%s keys = %q, want exactly %q (ADR 0050 section 1)", c.name, got, c.wantKeys)
	}
}

// gbcWantErr requires an error, with no data, ETag or objects, and returns its
// text.
func gbcWantErr(t *testing.T, what string, res gbcResult) string {
	t.Helper()
	if res.err == nil {
		t.Fatalf("%s = a nil error, want an error (ADR 0050 section 2)", what)
	}
	if len(res.data) != 0 || res.etag != "" || len(res.objs) != 0 {
		t.Errorf("%s returned data %q, ETag %q and keys %q with its error, want none of them (ADR 0050 section 1)",
			what, res.data, res.etag, pgKeys(res.objs))
	}
	return res.err.Error()
}

// gbcWantIs requires errors.Is(err, target).
func gbcWantIs(t *testing.T, what string, err, target error) {
	t.Helper()
	if !errors.Is(err, target) {
		t.Errorf("%s error = %v, want one that errors.Is matches with %v (ADR 0050)", what, err, target)
	}
}

// gbcWantRequests requires exactly n requests, each with that method and path,
// and returns them.
func gbcWantRequests(t *testing.T, what string, g *gbcServer, n int, method, path string) []gbcReq {
	t.Helper()
	reqs := g.requests()
	if len(reqs) != n {
		t.Fatalf("%s made %d request(s), want exactly %d (ADR 0050 section 1)", what, len(reqs), n)
	}
	for i, r := range reqs {
		if r.method != method || r.path != path {
			t.Errorf("%s: request %d is %s %s, want %s %s", what, i+1, r.method, r.path, method, path)
		}
	}
	return reqs
}

// gbcWantSameRequests requires exactly n requests of c, with one query and the
// Range header of c on each (ADR 0050 section 1: the same URL and headers).
func gbcWantSameRequests(t *testing.T, c gbcCall, g *gbcServer, n int) []gbcReq {
	t.Helper()
	reqs := gbcWantRequests(t, c.name, g, n, http.MethodGet, c.path)
	for i, r := range reqs {
		if r.query != reqs[0].query {
			t.Errorf("%s: request %d has the query %q, want the first one's, %q (ADR 0050 section 1)",
				c.name, i+1, r.query, reqs[0].query)
		}
		if r.rangeHdr != c.rangeHdr {
			t.Errorf("%s: request %d has the Range header %q, want %q (ADR 0050 section 1)",
				c.name, i+1, r.rangeHdr, c.rangeHdr)
		}
	}
	return reqs
}

// gbcWantTokens requires reqs to be listing requests that carry the
// continuation tokens want, in order, with "" for a request without one.
func gbcWantTokens(t *testing.T, what string, reqs []gbcReq, want ...string) {
	t.Helper()
	got := make([]string, 0, len(reqs))
	for i, r := range reqs {
		q, err := url.ParseQuery(r.query)
		if err != nil {
			t.Fatalf("%s: request %d has the query %q: %v", what, i+1, r.query, err)
		}
		if q.Get("list-type") != "2" {
			t.Errorf("%s: request %d has the query %q, want list-type=2", what, i+1, r.query)
		}
		got = append(got, q.Get("continuation-token"))
	}
	if !slices.Equal(got, want) {
		t.Errorf("%s sent the tokens %q, want %q (ADR 0050 section 1)", what, got, want)
	}
}

// gbcIntoBody is how long after a stall's signal a test cancels, so that the
// cancel comes during the body. The signal says only that the server has
// flushed. A cancel at once can reach the client before the client has the
// headers: then the request itself fails, and the read of the body is never
// tested.
const gbcIntoBody = 100 * time.Millisecond

// gbcCancelAfter returns erCtx's bounded context, cancelled delay after signal.
func gbcCancelAfter(t *testing.T, signal <-chan struct{}, delay time.Duration) context.Context {
	t.Helper()
	ctx, cancel := context.WithCancel(erCtx(t))
	t.Cleanup(cancel)
	go func() {
		select {
		case <-signal:
		case <-ctx.Done():
			return
		}
		select {
		case <-time.After(delay):
			cancel()
		case <-ctx.Done():
		}
	}()
	return ctx
}

// TestS3GetBodyCutOnceThenWhole is ADR 0050 section 1: a GET whose body breaks
// off once is sent again, with the same URL and headers, and the call returns
// exactly the bytes of the reply that arrived whole.
func TestS3GetBodyCutOnceThenWhole(t *testing.T) {
	t.Parallel()
	for _, c := range gbcCalls() {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			s, g := gbcStart(t, 0, c.answer(gbcCut), c.answer(gbcWhole))
			gbcWantWhole(t, c, c.do(erCtx(t), s))
			gbcWantSameRequests(t, c, g, 2)
		})
	}

	t.Run("GetWithETag chunked", func(t *testing.T) {
		t.Parallel()
		c := gbcNamed(t, "GetWithETag")
		s, g := gbcStart(t, 0, c.answer(gbcCutChunked), c.answer(gbcWhole))
		gbcWantWhole(t, c, c.do(erCtx(t), s))
		gbcWantSameRequests(t, c, g, 2)
	})

	// The second reply ignores the range and gives the whole object, from
	// which GetRange cuts the range out.
	t.Run("GetRange 206 then 200", func(t *testing.T) {
		t.Parallel()
		c := gbcNamed(t, "GetRange")
		s, g := gbcStart(t, 0, c.answer(gbcCut), gbcRoot(gbcWhole))
		gbcWantWhole(t, c, c.do(erCtx(t), s))
		gbcWantSameRequests(t, c, g, 2)
	})
}

// TestS3GetBodyCutAtEveryTry is ADR 0050 sections 1 and 2: a body that breaks
// off at each try fails the call after four tries, with waits of 200, 400 and
// 800 ms, and the error names the request, says "reading the reply", wraps
// io.ErrUnexpectedEOF and matches no sentinel of store.
func TestS3GetBodyCutAtEveryTry(t *testing.T) {
	t.Parallel()
	prefixes := map[string]string{
		"/b/root": "store: GET /b/root: reading the reply: ",
		"/b":      "store: GET /b: reading the reply: ",
	}
	for _, c := range gbcCalls() {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			cut := c.answer(gbcCut)
			s, g := gbcStart(t, 0, cut, cut, cut, cut, c.answer(gbcWhole))
			res := c.do(erCtx(t), s)
			text := gbcWantErr(t, c.name, res)
			if want := prefixes[c.path]; !strings.HasPrefix(text, want) {
				t.Errorf("%s error text = %q, want it to begin %q (ADR 0050 section 2)", c.name, text, want)
			}
			gbcWantIs(t, c.name, res.err, io.ErrUnexpectedEOF)
			for _, sentinel := range []error{ErrNotFound, ErrPrecondition, ErrUnsupported} {
				if errors.Is(res.err, sentinel) {
					t.Errorf("%s error %q matches the sentinel %v, want none (ADR 0050 section 2)", c.name, text, sentinel)
				}
			}

			// No allowance is needed below each wait. The server notes the
			// arrival of a request before it cuts the answer, the client
			// starts its wait after the cut, and the next arrival is after
			// the wait. One monotonic clock measures all of it.
			reqs := gbcWantSameRequests(t, c, g, 4)
			for i, wait := range []time.Duration{200 * time.Millisecond, 400 * time.Millisecond, 800 * time.Millisecond} {
				if gap := reqs[i+1].at.Sub(reqs[i].at); gap < wait {
					t.Errorf("%s: request %d came %v after request %d, want at least %v (ADR 0050 section 1)",
						c.name, i+2, gap, i+1, wait)
				}
			}
		})
	}
}

// TestS3GetBodySharesOneBudget is ADR 0050 section 1, "One budget", and section
// 2: a 503, a request with no reply and a body that breaks off count towards
// the same four tries, and the error is that of the last try.
func TestS3GetBodySharesOneBudget(t *testing.T) {
	t.Parallel()
	c := gbcNamed(t, "GetWithETag")
	unavailable := gbcStatus(http.StatusServiceUnavailable)
	cut, whole := gbcRoot(gbcCut), gbcRoot(gbcWhole)

	t.Run("the fourth try succeeds", func(t *testing.T) {
		t.Parallel()
		s, g := gbcStart(t, 0, unavailable, gbcNoReply(), cut, whole)
		gbcWantWhole(t, c, c.do(erCtx(t), s))
		gbcWantSameRequests(t, c, g, 4)
	})

	t.Run("the fourth try is cut", func(t *testing.T) {
		t.Parallel()
		s, g := gbcStart(t, 0, unavailable, gbcNoReply(), cut, cut, whole)
		text := gbcWantErr(t, c.name, c.do(erCtx(t), s))
		if !strings.Contains(text, gbcReading) {
			t.Errorf("error text = %q, want it to contain %q (ADR 0050 section 2)", text, gbcReading)
		}
		gbcWantSameRequests(t, c, g, 4)
	})

	t.Run("the fourth try is a 503", func(t *testing.T) {
		t.Parallel()
		s, g := gbcStart(t, 0, cut, cut, cut, unavailable, whole)
		text := gbcWantErr(t, c.name, c.do(erCtx(t), s))
		if !strings.Contains(text, "HTTP 503") {
			t.Errorf("error text = %q, want it to contain %q, the last failure (ADR 0050 section 2)", text, "HTTP 503")
		}
		if strings.Contains(text, gbcReading) {
			t.Errorf("error text = %q, want it not to contain %q: the last try failed in another way (ADR 0050 section 2)",
				text, gbcReading)
		}
		gbcWantSameRequests(t, c, g, 4)
	})
}

// TestS3GetBodyObjectChangesBetweenTries is ADR 0050 section 1, "One reply":
// the bytes and the ETag come from the reply that arrived whole, and what the
// failed try received is dropped.
func TestS3GetBodyObjectChangesBetweenTries(t *testing.T) {
	t.Parallel()
	bodyA, bodyB := strings.Repeat("A", 64), strings.Repeat("B", 64)
	s, g := gbcStart(t, 0,
		gbcAns(gbcCut, http.StatusOK, bodyA, "ETag", `"etag-a"`),
		gbcAns(gbcWhole, http.StatusOK, bodyB, "ETag", `"etag-b"`))
	c := gbcNamed(t, "GetWithETag")
	c.wantData, c.wantETag = bodyB, "etag-b"
	gbcWantWhole(t, c, c.do(erCtx(t), s))
	gbcWantSameRequests(t, c, g, 2)
}

// TestS3GetBodyObjectDeletedBetweenTries is ADR 0050 section 1, "The answer of
// the last request counts": a 404 after a body that broke off is ErrNotFound.
func TestS3GetBodyObjectDeletedBetweenTries(t *testing.T) {
	t.Parallel()
	s, g := gbcStart(t, 0,
		gbcRoot(gbcCut),
		gbcAns(gbcWhole, http.StatusNotFound, `<Error><Code>NoSuchKey</Code></Error>`, "Content-Type", "application/xml"))
	c := gbcNamed(t, "GetWithETag")
	res := c.do(erCtx(t), s)
	gbcWantErr(t, c.name, res)
	gbcWantIs(t, c.name, res.err, ErrNotFound)
	gbcWantSameRequests(t, c, g, 2)
}

// TestS3ListFetchesOnlyTheBrokenPageAgain is ADR 0050 section 1, its last
// paragraph: List fetches only the broken page again, with the same token, and
// each page has its own four tries.
func TestS3ListFetchesOnlyTheBrokenPageAgain(t *testing.T) {
	t.Parallel()
	page1 := pgXML(true, "t1", "a")
	page2 := pgXML(true, "t2", "b")
	page3 := pgXML(false, "", "c")

	t.Run("two pages cut once", func(t *testing.T) {
		t.Parallel()
		s, g := gbcStart(t, 0,
			gbcPage(gbcWhole, page1),
			gbcPage(gbcCut, page2),
			gbcPage(gbcWhole, page2),
			gbcPage(gbcCut, page3),
			gbcPage(gbcWhole, page3))
		c := gbcNamed(t, "List")
		c.wantKeys = []string{"a", "b", "c"}
		gbcWantWhole(t, c, c.do(erCtx(t), s))
		reqs := gbcWantRequests(t, c.name, g, 5, http.MethodGet, "/b")
		gbcWantTokens(t, c.name, reqs, "", "t1", "t1", "t2", "t2")
	})

	t.Run("the second page cut at every try", func(t *testing.T) {
		t.Parallel()
		cut := gbcPage(gbcCut, page2)
		s, g := gbcStart(t, 0, gbcPage(gbcWhole, page1), cut, cut, cut, cut, gbcPage(gbcWhole, page2))
		gbcWantErr(t, "List", gbcListAll(erCtx(t), s))
		reqs := gbcWantRequests(t, "List", g, 5, http.MethodGet, "/b")
		gbcWantTokens(t, "List", reqs, "", "t1", "t1", "t1", "t1")
	})
}

// TestS3GetBodyStallIsTriedAgain is ADR 0050 section 4: a body that stalls
// until the client timeout ends the try is tried again.
func TestS3GetBodyStallIsTriedAgain(t *testing.T) {
	t.Parallel()
	c := gbcNamed(t, "GetWithETag")
	s, g := gbcStart(t, time.Second, c.answer(gbcStall), c.answer(gbcWhole))
	gbcWantWhole(t, c, c.do(erCtx(t), s))
	gbcWantSameRequests(t, c, g, 2)
}

// TestS3GetBodyContextEnds is ADR 0050 section 3: when the caller's context
// ends during a body, on the last try too, or during a wait, the call returns
// the context's error and sends no other request.
func TestS3GetBodyContextEnds(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"GetWithETag", "GetRange", "List"} {
		t.Run("cancelled during the body/"+name, func(t *testing.T) {
			t.Parallel()
			c := gbcNamed(t, name)
			stall, stalled := gbcSignalled(c.answer(gbcStall))
			s, g := gbcStart(t, 0, stall, c.answer(gbcWhole))
			res := c.do(gbcCancelAfter(t, stalled, gbcIntoBody), s)
			gbcWantIs(t, name, res.err, context.Canceled)
			gbcWantSameRequests(t, c, g, 1)
		})
	}

	t.Run("cancelled during the body of the fourth try", func(t *testing.T) {
		t.Parallel()
		c := gbcNamed(t, "GetWithETag")
		cut := c.answer(gbcCut)
		stall, stalled := gbcSignalled(c.answer(gbcStall))
		s, g := gbcStart(t, 0, cut, cut, cut, stall, c.answer(gbcWhole))
		res := c.do(gbcCancelAfter(t, stalled, gbcIntoBody), s)
		gbcWantIs(t, c.name, res.err, context.Canceled)
		if res.err != nil && strings.Contains(res.err.Error(), gbcReading) {
			t.Errorf("error text = %q, want it not to contain %q: the context ended (ADR 0050 section 3)", res.err, gbcReading)
		}
		gbcWantSameRequests(t, c, g, 4)
	})

	t.Run("deadline during the body", func(t *testing.T) {
		t.Parallel()
		c := gbcNamed(t, "GetWithETag")
		s, g := gbcStart(t, 0, c.answer(gbcStall), c.answer(gbcWhole))
		ctx, cancel := context.WithTimeout(erCtx(t), 300*time.Millisecond)
		defer cancel()
		res := c.do(ctx, s)
		gbcWantIs(t, c.name, res.err, context.DeadlineExceeded)
		gbcWantSameRequests(t, c, g, 1)
	})

	// The cancel comes 100 ms after the third answer was cut, which falls in
	// the wait of 800 ms before the fourth try.
	t.Run("cancelled during a wait", func(t *testing.T) {
		t.Parallel()
		c := gbcNamed(t, "GetWithETag")
		cut := c.answer(gbcCut)
		third, wasCut := gbcSignalled(c.answer(gbcCut))
		s, g := gbcStart(t, 0, cut, cut, third, c.answer(gbcWhole))
		res := c.do(gbcCancelAfter(t, wasCut, 100*time.Millisecond), s)
		gbcWantIs(t, c.name, res.err, context.Canceled)
		gbcWantSameRequests(t, c, g, 3)
	})
}

// TestS3WritesAreNotSentAgainForTheirReply is ADR 0050 section 1, "For any
// other method or status": Put and Delete ignore a body that is cut, because
// the call took effect, and PutIfMatch is sent once whatever happens.
func TestS3WritesAreNotSentAgainForTheirReply(t *testing.T) {
	t.Parallel()
	const reply = "a reply body that the client does not need"
	cut := gbcAns(gbcCut, http.StatusOK, reply, "ETag", `"e2"`)

	t.Run("PutIfMatch cut", func(t *testing.T) {
		t.Parallel()
		s, g := gbcStart(t, 0, cut)
		etag, err := s.PutIfMatch(erCtx(t), "root", []byte("data"), "e1")
		if err != nil || etag != "e2" {
			t.Errorf("PutIfMatch = %q, %v, want \"e2\" and a nil error (ADR 0050 section 1)", etag, err)
		}
		gbcWantRequests(t, "PutIfMatch", g, 1, http.MethodPut, "/b/root")
	})

	failures := []struct {
		name   string
		answer gbcAnswer
	}{
		{"PutIfMatch no reply", gbcNoReply()},
		{"PutIfMatch 503", gbcStatus(http.StatusServiceUnavailable)},
	}
	for _, f := range failures {
		t.Run(f.name, func(t *testing.T) {
			t.Parallel()
			s, g := gbcStart(t, 0, f.answer, cut)
			if etag, err := s.PutIfMatch(erCtx(t), "root", []byte("data"), "e1"); err == nil {
				t.Errorf("PutIfMatch = %q and a nil error, want an error (ADR 0050 section 1)", etag)
			}
			gbcWantRequests(t, f.name, g, 1, http.MethodPut, "/b/root")
		})
	}

	t.Run("Put cut", func(t *testing.T) {
		t.Parallel()
		s, g := gbcStart(t, 0, cut)
		if err := s.Put(erCtx(t), "root", []byte("data")); err != nil {
			t.Errorf("Put = %v, want a nil error: the call took effect (ADR 0050 section 1)", err)
		}
		gbcWantRequests(t, "Put", g, 1, http.MethodPut, "/b/root")
	})

	t.Run("Delete cut", func(t *testing.T) {
		t.Parallel()
		s, g := gbcStart(t, 0, cut)
		if err := s.Delete(erCtx(t), "root"); err != nil {
			t.Errorf("Delete = %v, want a nil error: the call took effect (ADR 0050 section 1)", err)
		}
		gbcWantRequests(t, "Delete", g, 1, http.MethodDelete, "/b/root")
	})
}

// TestS3GetErrorReplyWithACutBodyIsNotTriedAgain is ADR 0050 section 1, "For
// any other method or status": the status of an error reply classifies it, and
// a body that is cut does not make it a try that failed.
func TestS3GetErrorReplyWithACutBodyIsNotTriedAgain(t *testing.T) {
	t.Parallel()
	denied := gbcAns(gbcCut, http.StatusForbidden,
		`<Error><Code>AccessDenied</Code><Message>Access Denied</Message></Error>`, "Content-Type", "application/xml")
	c := gbcNamed(t, "GetWithETag")
	s, g := gbcStart(t, 0, denied, c.answer(gbcWhole))
	text := gbcWantErr(t, c.name, c.do(erCtx(t), s))
	for _, want := range []string{"GET", "root", "403"} {
		if !strings.Contains(text, want) {
			t.Errorf("error text = %q, want it to contain %q (ADR 0050 section 1)", text, want)
		}
	}
	gbcWantSameRequests(t, c, g, 1)
}

// TestS3GetKeepsTheErrorDocumentOfA206 is ADR 0050 section 1, "resp.Body still
// reads the same bytes": a server that answers 206 to a request without a range
// gives an error that reports the named fields of the error document in the
// body (ADR 0037 section 3), although the client has read that body already.
func TestS3GetKeepsTheErrorDocumentOfA206(t *testing.T) {
	t.Parallel()
	const document = `<?xml version="1.0" encoding="UTF-8"?><Error><Code>SlowDown</Code><Message>marker message 8K</Message></Error>`
	c := gbcNamed(t, "GetWithETag")
	s, g := gbcStart(t, 0,
		gbcAns(gbcWhole, http.StatusPartialContent, document, "Content-Type", "application/xml", "ETag", `"`+gbcETag+`"`),
		c.answer(gbcWhole))
	text := gbcWantErr(t, c.name, c.do(erCtx(t), s))
	for _, want := range []string{"HTTP 206", "SlowDown", "marker message 8K"} {
		if !strings.Contains(text, want) {
			t.Errorf("error text = %q, want it to contain %q (ADR 0050 section 1, ADR 0037 section 3)", text, want)
		}
	}
	gbcWantSameRequests(t, c, g, 1)
}

// TestS3GetBodyErrorQuotesNoSecret is ADR 0050 section 2: the text of the new
// error holds no query, token, listed key, credential or body text.
func TestS3GetBodyErrorQuotesNoSecret(t *testing.T) {
	t.Parallel()
	const marker = "BODY-MARKER-4Q"
	// The secrets are in the first half, which is sent before the cut.
	secrets := marker + " " + erAccessKey + " "
	body := secrets + strings.Repeat("x", 2*len(secrets))
	cut := gbcPage(gbcCut, body)

	check := func(t *testing.T, what string, g *gbcServer, res gbcResult, more ...string) {
		t.Helper()
		text := gbcWantErr(t, what, res)
		if !strings.Contains(text, gbcReading) {
			t.Errorf("%s error text = %q, want it to contain %q (ADR 0050 section 2)", what, text, gbcReading)
		}
		absent := []string{erAccessKey, erSecretKey, erSessionToken, "AWS4-HMAC-SHA256", marker, g.url}
		erCheckAbsent(t, text, append(absent, more...))
	}

	t.Run("GetWithETag", func(t *testing.T) {
		t.Parallel()
		s, g := gbcStart(t, 0, cut, cut, cut, cut)
		check(t, "GetWithETag", g, gbcGetWithETag(erCtx(t), s))
		gbcWantRequests(t, "GetWithETag", g, 4, http.MethodGet, "/b/root")
	})

	t.Run("List with a prefix and a start", func(t *testing.T) {
		t.Parallel()
		s, g := gbcStart(t, 0, cut, cut, cut, cut)
		objs, err := s.List(erCtx(t), "pfx-4K/", "pfx-4K/after-9Z", 0)
		check(t, "List", g, gbcResult{objs: objs, err: err}, "pfx-4K", "after-9Z")
		reqs := gbcWantRequests(t, "List", g, 4, http.MethodGet, "/b")
		gbcWantTokens(t, "List", reqs, "", "", "", "")
	})

	t.Run("List whose second page is cut", func(t *testing.T) {
		t.Parallel()
		const (
			token = "tok-7Q2-secret"
			key   = "first-page-key-5T"
		)
		s, g := gbcStart(t, 0, gbcPage(gbcWhole, pgXML(true, token, key)), cut, cut, cut, cut)
		check(t, "List", g, gbcListAll(erCtx(t), s), token, "continuation-token", key)
		reqs := gbcWantRequests(t, "List", g, 5, http.MethodGet, "/b")
		gbcWantTokens(t, "List", reqs, "", token, token, token, token)
	})
}
