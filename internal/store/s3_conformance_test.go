package store

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

// TestS3Conformance exercises the S3 client against a real S3-compatible
// server. It is the authoritative check on the SigV4 signer: a server rejects
// any request whose signature it cannot reproduce, so a passing run means the
// canonical request, the header canonicalization and the HMAC chain all match
// an independent implementation.
//
// It runs only when STRATA_S3_ENDPOINT is set, for example against MinIO:
//
//	STRATA_S3_ENDPOINT=http://127.0.0.1:9000 \
//	STRATA_S3_BUCKET=strata-test \
//	AWS_ACCESS_KEY_ID=minioadmin \
//	AWS_SECRET_ACCESS_KEY=minioadmin \
//	go test ./internal/store -run Conformance -v
func TestS3Conformance(t *testing.T) {
	endpoint := os.Getenv("STRATA_S3_ENDPOINT")
	if endpoint == "" {
		t.Skip("set STRATA_S3_ENDPOINT to run S3 conformance tests")
	}
	bucket := os.Getenv("STRATA_S3_BUCKET")
	if bucket == "" {
		bucket = "strata-test"
	}

	s, err := NewS3(S3Config{
		Endpoint: endpoint,
		Bucket:   bucket,
		Region:   envOr("AWS_REGION", "us-east-1"),
		Creds: Credentials{
			AccessKeyID:     os.Getenv("AWS_ACCESS_KEY_ID"),
			SecretAccessKey: os.Getenv("AWS_SECRET_ACCESS_KEY"),
			SessionToken:    os.Getenv("AWS_SESSION_TOKEN"),
		},
		PathStyle: os.Getenv("STRATA_S3_VIRTUAL_HOST") == "",
		Timeout:   20 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	prefix := fmt.Sprintf("conformance/%d/", time.Now().UnixNano())

	t.Run("PutGet", func(t *testing.T) {
		key := prefix + "hello.txt"
		want := []byte("signed, sealed, delivered")
		if err := s.Put(ctx, key, want); err != nil {
			t.Fatalf("put: %v", err)
		}
		got, err := s.Get(ctx, key)
		if err != nil {
			t.Fatalf("get: %v", err)
		}
		if !bytes.Equal(got, want) {
			t.Errorf("round trip got %q, want %q", got, want)
		}
	})

	t.Run("KeysWithAwkwardCharacters", func(t *testing.T) {
		// Percent-encoding in the canonical URI is the most common source of
		// signature mismatches, so exercise characters that need escaping.
		for _, name := range []string{
			"spaces and more.txt",
			"plus+sign.txt",
			"tilde~dash-dot.txt",
			"unicode-ünïcödé.txt",
			"nested/deep/path.bin",
			"parens(1).txt",
		} {
			key := prefix + name
			body := []byte("content of " + name)
			if err := s.Put(ctx, key, body); err != nil {
				t.Errorf("put %q: %v", name, err)
				continue
			}
			got, err := s.Get(ctx, key)
			if err != nil {
				t.Errorf("get %q: %v", name, err)
				continue
			}
			if !bytes.Equal(got, body) {
				t.Errorf("round trip %q mismatched", name)
			}
		}
	})

	t.Run("Range", func(t *testing.T) {
		key := prefix + "range.bin"
		body := []byte("0123456789abcdefghij")
		if err := s.Put(ctx, key, body); err != nil {
			t.Fatal(err)
		}
		got, err := s.GetRange(ctx, key, 5, 5)
		if err != nil {
			t.Fatalf("get range: %v", err)
		}
		if string(got) != "56789" {
			t.Errorf("range read = %q, want %q", got, "56789")
		}
	})

	t.Run("HeadAndMissing", func(t *testing.T) {
		key := prefix + "head.txt"
		body := []byte("abcdef")
		if err := s.Put(ctx, key, body); err != nil {
			t.Fatal(err)
		}
		info, err := s.Head(ctx, key)
		if err != nil {
			t.Fatalf("head: %v", err)
		}
		if info.Size != int64(len(body)) {
			t.Errorf("head size = %d, want %d", info.Size, len(body))
		}
		if info.ETag == "" {
			t.Error("head returned an empty ETag")
		}
		if _, err := s.Head(ctx, prefix+"definitely-not-here"); !errors.Is(err, ErrNotFound) {
			t.Errorf("head on missing key = %v, want ErrNotFound", err)
		}
		if _, err := s.Get(ctx, prefix+"definitely-not-here"); !errors.Is(err, ErrNotFound) {
			t.Errorf("get on missing key = %v, want ErrNotFound", err)
		}
	})

	t.Run("List", func(t *testing.T) {
		lp := prefix + "list/"
		for _, n := range []string{"a", "b", "c"} {
			if err := s.Put(ctx, lp+n, []byte(n)); err != nil {
				t.Fatal(err)
			}
		}
		objs, err := s.List(ctx, lp, "", 100)
		if err != nil {
			t.Fatalf("list: %v", err)
		}
		if len(objs) != 3 {
			t.Errorf("list returned %d objects, want 3", len(objs))
		}
	})

	t.Run("ConditionalWrite", func(t *testing.T) {
		// This is what protects the root pointer from two writers.
		//
		// A server can close the connection after a 412, and the next PUT then
		// ends without a reply (#261). PutIfMatch is never sent twice (ADR 0054
		// section 5), so condPutSettled settles such a PUT by a read, as ADR
		// 0022 says. It knows the PUTs only by their contents, so each PUT has
		// its own.
		key := prefix + "cas.json"
		var (
			created  = []byte(`{"epoch":1}`)
			again    = []byte(`{"epoch":2}`)
			updated  = []byte(`{"epoch":3}`)
			diverged = []byte(`{"epoch":4}`)
		)

		// The key is new for each run, so ErrPrecondition here is a failure and
		// not a server without conditional writes. After a second send it can
		// mean that the first one was applied late.
		et, err := condPutSettled(ctx, s, t.Logf, key, created, nil, "")
		if errors.Is(err, ErrUnsupported) {
			t.Skipf("server does not support conditional writes: %v", err)
		}
		if err != nil {
			t.Fatalf("initial conditional put: %v", err)
		}

		// Creating again with If-None-Match must now fail. A nil error here
		// also means that a PUT without a reply was found to have taken effect.
		if _, err := condPutSettled(ctx, s, t.Logf, key, again, created, ""); !errors.Is(err, ErrPrecondition) {
			t.Errorf("create-if-absent on existing key = %v, want ErrPrecondition", err)
		}

		// Updating with the right ETag must succeed.
		if et == "" {
			info, herr := s.Head(ctx, key)
			if herr != nil {
				t.Fatal(herr)
			}
			et = info.ETag
		}
		next, err := condPutSettled(ctx, s, t.Logf, key, updated, created, et)
		if err != nil {
			t.Fatalf("conditional update with correct ETag: %v", err)
		}
		if next == et {
			t.Fatalf("the ETag is %q before and after the update, so it cannot serve as a stale one", et)
		}

		// Updating with a stale ETag must fail: this is the divergence check.
		// et is stale, because it is from before the update that succeeded.
		if _, err := condPutSettled(ctx, s, t.Logf, key, diverged, updated, et); !errors.Is(err, ErrPrecondition) {
			t.Errorf("conditional update with stale ETag = %v, want ErrPrecondition", err)
		}

		// The object must still be the update's. This shows a stale PUT that was
		// applied late, or that was answered 412 and applied all the same.
		got, err := s.Get(ctx, key)
		if err != nil {
			t.Errorf("get after the stale update: %v", err)
		} else if !bytes.Equal(got, updated) {
			t.Errorf("the object holds %q after the stale update, want %q", got, updated)
		}
	})

	t.Run("Delete", func(t *testing.T) {
		key := prefix + "doomed.txt"
		if err := s.Put(ctx, key, []byte("x")); err != nil {
			t.Fatal(err)
		}
		if err := s.Delete(ctx, key); err != nil {
			t.Fatalf("delete: %v", err)
		}
		if _, err := s.Get(ctx, key); !errors.Is(err, ErrNotFound) {
			t.Errorf("get after delete = %v, want ErrNotFound", err)
		}
		// Deleting a missing key is not an error.
		if err := s.Delete(ctx, key); err != nil {
			t.Errorf("delete of missing key = %v, want nil", err)
		}
	})
}

func envOr(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

// condPutSends is how many times condPutSettled sends one PUT at most.
const condPutSends = 3

// condPutNoReply reports whether err says that the connection broke before a
// reply came. The list is narrow on purpose: an HTTP status, a timeout or an
// ended context is a reply or a real failure, and is never settled.
//
// One error is known by its text, because net/http exports no value for it: the
// server closed a kept connection in good order just as the PUT took it. To
// settle it is safe, because the PUT is sent again only after a read shows that
// it did not take effect (ADR 0022).
//
// net.ErrClosed is the same case seen later: the client's own side closed the
// kept connection while the PUT was being written to it. To settle it is safe
// for the same reason.
func condPutNoReply(err error) bool {
	if err == nil {
		return false
	}
	return errors.Is(err, syscall.ECONNRESET) || errors.Is(err, syscall.EPIPE) ||
		errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) ||
		errors.Is(err, net.ErrClosed) ||
		strings.Contains(err.Error(), "http: server closed idle connection")
}

// condPutSettled is PutIfMatch for a caller that is the only writer of key. It
// settles a PUT that ended without a reply by reading the object, which is the
// rule of ADR 0022 (#261):
//   - the object holds data: the PUT took effect, and the ETag is Head's;
//   - the object is as it was before the PUT: the PUT did not take effect, and
//     is sent again, up to condPutSends times in all;
//   - anything else is an error.
//
// before is what the object held before the PUT, or nil if there was none. data
// must differ from it, or the read could not tell the two apart. Every other
// result of PutIfMatch is returned at once and as it is.
//
// A nil error means that the PUT took effect, also for a PUT that the server
// had to refuse. The caller judges that.
func condPutSettled(ctx context.Context, s *S3, logf func(string, ...any), key string, data, before []byte, etag string) (string, error) {
	if before != nil && bytes.Equal(data, before) {
		return "", fmt.Errorf("fixture: the PUT of %s writes what the object holds already", key)
	}
	var last error
	for send := 1; send <= condPutSends; send++ {
		newETag, err := s.PutIfMatch(ctx, key, data, etag)
		if !condPutNoReply(err) {
			return newETag, err
		}
		last = err

		now, gerr := s.Get(ctx, key)
		absent := errors.Is(gerr, ErrNotFound)
		if gerr != nil && !absent {
			return "", fmt.Errorf("send %d ended without a reply (%w), and the read that settles it failed: %w", send, err, gerr)
		}
		if !absent && bytes.Equal(now, data) {
			info, herr := s.Head(ctx, key)
			if herr != nil {
				return "", fmt.Errorf("send %d ended without a reply (%w) and took effect, but Head failed: %w", send, err, herr)
			}
			logf("send %d of the PUT of %s ended without a reply (%v): the object shows that it took effect", send, key, err)
			return info.ETag, nil
		}
		if absent != (before == nil) || !bytes.Equal(now, before) {
			return "", fmt.Errorf("send %d ended without a reply (%w), and the object is neither as before nor as written: "+
				"absent %t, content %q", send, err, absent, now)
		}
		logf("send %d of the PUT of %s ended without a reply (%v): the object shows that it did not take effect", send, key, err)
	}
	return "", fmt.Errorf("no reply to any of %d sends: %w", condPutSends, last)
}

// condPutStep is what condPutServer does with one PUT. The zero value handles
// the PUT as an S3 server does.
type condPutStep struct {
	status      int    // answer with this status, and apply nothing
	cutBefore   bool   // cut the connection, and apply nothing
	cutAfter    bool   // cut the connection once the PUT is applied
	reset       bool   // cut with a TCP reset, not with an orderly close
	unchecked   bool   // apply the PUT although its condition fails
	replacement []byte // with cutBefore: another writer's object, stored first
}

// condPutServer is an S3 server in memory that holds the one object /b/k. Its
// ETags are v1, v2 and so on, one for each write.
type condPutServer struct {
	t     *testing.T
	steps []condPutStep // by PUT; a PUT after the last step is a zero step

	mu      sync.Mutex
	body    []byte // nil if there is no object
	version int
	puts    int
}

func (c *condPutServer) store(body []byte) {
	c.body = body
	c.version++
}

func (c *condPutServer) etag() string { return fmt.Sprintf("v%d", c.version) }

// cut ends the connection without a reply.
func (c *condPutServer) cut(w http.ResponseWriter, reset bool) {
	conn, _, err := http.NewResponseController(w).Hijack()
	if err != nil {
		c.t.Errorf("fixture: hijack: %v", err)
		return
	}
	if tcp, ok := conn.(*net.TCPConn); ok && reset {
		_ = tcp.SetLinger(0)
	}
	_ = conn.Close()
}

func (c *condPutServer) handle(w http.ResponseWriter, r *http.Request) {
	data, err := io.ReadAll(r.Body)
	if err != nil || r.URL.Path != "/b/k" {
		http.Error(w, "condPut: unexpected request", http.StatusBadRequest)
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()

	switch r.Method {
	case http.MethodGet, http.MethodHead:
		if c.body == nil {
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `<Error><Code>NoSuchKey</Code></Error>`)
			return
		}
		w.Header().Set("ETag", `"`+c.etag()+`"`)
		w.Header().Set("Content-Length", strconv.Itoa(len(c.body)))
		if r.Method == http.MethodGet {
			_, _ = w.Write(c.body)
		}
	case http.MethodPut:
		var step condPutStep
		if c.puts < len(c.steps) {
			step = c.steps[c.puts]
		}
		c.puts++
		if step.status != 0 {
			w.WriteHeader(step.status)
			return
		}
		if step.cutBefore {
			if step.replacement != nil {
				c.store(step.replacement)
			}
			c.cut(w, step.reset)
			return
		}
		create := r.Header.Get("If-None-Match") == "*"
		match := strings.Trim(r.Header.Get("If-Match"), `"`)
		if create == (match != "") {
			http.Error(w, "condPut: want exactly one condition", http.StatusBadRequest)
			return
		}
		holds := c.body != nil && match == c.etag()
		if create {
			holds = c.body == nil
		}
		if !holds && !step.unchecked {
			w.WriteHeader(http.StatusPreconditionFailed)
			_, _ = io.WriteString(w, `<Error><Code>PreconditionFailed</Code></Error>`)
			return
		}
		c.store(data)
		if step.cutAfter {
			c.cut(w, step.reset)
			return
		}
		w.Header().Set("ETag", `"`+c.etag()+`"`)
		w.WriteHeader(http.StatusOK)
	default:
		http.Error(w, "condPut: unexpected method", http.StatusBadRequest)
	}
}

// TestCondPutNoReply shows which errors of PutIfMatch condPutSettled settles by
// a read (ADR 0022, #261): only those of a connection that broke before a reply
// came. A reply, a timeout or an ended context is not one of them.
func TestCondPutNoReply(t *testing.T) {
	t.Parallel()
	wrap := func(err error) error { return fmt.Errorf("store: PUT /b/k: %w", err) }
	for _, tc := range []struct {
		name string
		err  error
		want bool
	}{
		{"ECONNRESET", wrap(syscall.ECONNRESET), true},
		{"EPIPE", wrap(syscall.EPIPE), true},
		{"EOF", wrap(io.EOF), true},
		{"ErrUnexpectedEOF", wrap(io.ErrUnexpectedEOF), true},
		{"idle connection closed", wrap(errors.New("http: server closed idle connection")), true},
		{"connection closed on the client's side", wrap(&net.OpError{Op: "readfrom", Net: "tcp",
			Err: &net.OpError{Op: "write", Net: "tcp", Err: net.ErrClosed}}), true},
		{"nil", nil, false},
		{"ErrPrecondition", wrap(ErrPrecondition), false},
		{"ErrUnsupported", wrap(ErrUnsupported), false},
		{"DeadlineExceeded", wrap(context.DeadlineExceeded), false},
		{"I/O timeout", wrap(&net.OpError{Op: "write", Net: "tcp", Err: os.ErrDeadlineExceeded}), false},
		{"Canceled", wrap(context.Canceled), false},
		{"HTTP 403", errors.New("store: PUT k: HTTP 403 Forbidden"), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := condPutNoReply(tc.err); got != tc.want {
				t.Errorf("condPutNoReply(%v) = %t, want %t (ADR 0022)", tc.err, got, tc.want)
			}
		})
	}
}

// TestConditionalWriteIsSettled shows, without a live server, how
// condPutSettled settles the conditional PUTs of TestS3Conformance (#261):
//   - PutIfMatch is sent once (ADR 0054 section 5), so a cut connection reaches
//     the caller, and one read of the object settles the PUT (ADR 0022);
//   - a PUT that took effect is not sent again, and one that did not is, up to
//     three times in all;
//   - a reply is never settled: a 403 or a 412 is returned after one send.
//
// The cases that cut with a reset also show that syscall.ECONNRESET can be
// found in the error of PutIfMatch (ADR 0053 section 4), and those that cut
// with an orderly close show the same of io.EOF.
func TestConditionalWriteIsSettled(t *testing.T) {
	t.Parallel()
	var (
		before = []byte("condPut-before")
		data   = []byte("condPut-data")
		other  = []byte("condPut-other")

		cut   = condPutStep{cutBefore: true}
		reset = condPutStep{cutBefore: true, reset: true}
	)
	for _, tc := range []struct {
		name     string
		before   []byte // the object at the start, with the ETag v1, or nil
		etag     string // the condition; "" means create only
		steps    []condPutStep
		wantETag string
		wantErr  error  // nil means that wantText decides
		wantText string // with a nil wantErr too, no error is wanted
		wantPuts int
		wantBody []byte
	}{
		{name: "no cut", wantETag: "v1", wantPuts: 1, wantBody: data},
		{name: "create cut before it is applied", steps: []condPutStep{cut},
			wantETag: "v1", wantPuts: 2, wantBody: data},
		{name: "update reset before it is applied", before: before, etag: "v1", steps: []condPutStep{reset},
			wantETag: "v2", wantPuts: 2, wantBody: data},
		{name: "create cut after it is applied", steps: []condPutStep{{cutAfter: true}},
			wantETag: "v1", wantPuts: 1, wantBody: data},
		{name: "update reset after it is applied", before: before, etag: "v1",
			steps:    []condPutStep{{cutAfter: true, reset: true}},
			wantETag: "v2", wantPuts: 1, wantBody: data},
		{name: "create to be refused, cut before the reply", before: before, steps: []condPutStep{cut},
			wantErr: ErrPrecondition, wantPuts: 2, wantBody: before},
		{name: "stale update to be refused, reset before the reply", before: before, etag: "v0",
			steps:   []condPutStep{reset},
			wantErr: ErrPrecondition, wantPuts: 2, wantBody: before},
		// The nil error is what makes the conformance test fail here.
		{name: "create to be refused, wrongly applied and cut", before: before,
			steps:    []condPutStep{{cutAfter: true, unchecked: true}},
			wantETag: "v2", wantPuts: 1, wantBody: data},
		{name: "every send cut", steps: []condPutStep{cut, cut, cut, cut, cut},
			wantErr: io.EOF, wantPuts: condPutSends},
		{name: "every send reset", before: before, etag: "v1", steps: []condPutStep{reset, reset, reset, reset, reset},
			wantErr: syscall.ECONNRESET, wantPuts: condPutSends, wantBody: before},
		{name: "403", steps: []condPutStep{{status: http.StatusForbidden}},
			wantText: "HTTP 403", wantPuts: 1},
		{name: "412", before: before,
			wantErr: ErrPrecondition, wantPuts: 1, wantBody: before},
		{name: "another writer's object", before: before, etag: "v1",
			steps:   []condPutStep{{cutBefore: true, replacement: other}},
			wantErr: io.EOF, wantText: "neither as before nor as written", wantPuts: 1, wantBody: other},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			c := &condPutServer{t: t, steps: tc.steps}
			if tc.before != nil {
				c.store(tc.before)
			}
			s := npNew(t, npServe(t, c.handle).URL, 5*time.Second)

			etag, err := condPutSettled(erCtx(t), s, t.Logf, "k", data, tc.before, tc.etag)

			if tc.wantErr == nil && tc.wantText == "" && err != nil {
				t.Errorf("condPutSettled = %v, want a nil error (ADR 0022)", err)
			}
			if tc.wantErr != nil && !errors.Is(err, tc.wantErr) {
				t.Errorf("condPutSettled = %v, want an error that matches %q (ADR 0022, ADR 0053 section 4)", err, tc.wantErr)
			}
			if tc.wantText != "" && (err == nil || !strings.Contains(err.Error(), tc.wantText)) {
				t.Errorf("condPutSettled = %v, want an error that contains %q (ADR 0022)", err, tc.wantText)
			}
			if etag != tc.wantETag {
				t.Errorf("condPutSettled returned the ETag %q, want %q", etag, tc.wantETag)
			}
			c.mu.Lock()
			defer c.mu.Unlock()
			if c.puts != tc.wantPuts {
				t.Errorf("the server received %d PUT(s), want exactly %d: only a PUT that ended without a reply and did "+
					"not take effect is sent again (ADR 0022)", c.puts, tc.wantPuts)
			}
			if !bytes.Equal(c.body, tc.wantBody) {
				t.Errorf("the object holds %q at the end, want %q", c.body, tc.wantBody)
			}
		})
	}
}

// condPutClosedConn is a connection that fails with net.ErrClosed, as one does
// that the client's own side has closed. With afterReply false, each write fails
// and sends nothing. With afterReply true, the request goes out, and the read
// fails once the reply has come, so the server has handled the request by then.
type condPutClosedConn struct {
	net.Conn
	afterReply bool
	failed     *atomic.Bool // set when the connection fails in this way
}

func (c *condPutClosedConn) Write(p []byte) (int, error) {
	if c.afterReply {
		return c.Conn.Write(p)
	}
	c.failed.Store(true)
	return 0, &net.OpError{Op: "write", Net: "tcp", Err: net.ErrClosed}
}

func (c *condPutClosedConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	if c.afterReply && n > 0 {
		c.failed.Store(true)
		return 0, &net.OpError{Op: "read", Net: "tcp", Err: net.ErrClosed}
	}
	return n, err
}

// TestConditionalWriteOnClosedConnIsSettled shows that condPutSettled settles an
// update whose connection the client's own side closed (ADR 0022, #261). The
// first connection, which carries the first send, fails with net.ErrClosed. An
// update that took effect is not sent again, and one that did not is. The server
// receives one PUT in both cases, because a failed write sends nothing.
//
// Without net.ErrClosed in condPutNoReply both cases FAIL: the error is returned
// after the first send.
func TestConditionalWriteOnClosedConnIsSettled(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name       string
		afterReply bool
	}{
		{"did not take effect", false},
		{"took effect", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			before, data := []byte("condPut-before"), []byte("condPut-data")
			c := &condPutServer{t: t}
			c.store(before)
			s := npNew(t, npServe(t, c.handle).URL, 5*time.Second)

			var (
				dials  atomic.Int64
				failed atomic.Bool
				dialer net.Dialer
			)
			s.transport.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
				conn, err := dialer.DialContext(ctx, network, addr)
				if err != nil || dials.Add(1) > 1 {
					return conn, err
				}
				return &condPutClosedConn{Conn: conn, afterReply: tc.afterReply, failed: &failed}, nil
			}

			etag, err := condPutSettled(erCtx(t), s, t.Logf, "k", data, before, "v1")

			if !failed.Load() {
				t.Fatal("fixture: the first connection did not fail with net.ErrClosed")
			}
			if err != nil {
				t.Errorf("condPutSettled = %v, want a nil error (ADR 0022)", err)
			}
			if etag != "v2" {
				t.Errorf("condPutSettled returned the ETag %q, want %q", etag, "v2")
			}
			c.mu.Lock()
			defer c.mu.Unlock()
			if c.puts != 1 {
				t.Errorf("the server received %d PUT(s), want exactly 1: only a PUT that did not take effect is sent again "+
					"(ADR 0022)", c.puts)
			}
			if !bytes.Equal(c.body, data) {
				t.Errorf("the object holds %q at the end, want %q", c.body, data)
			}
		})
	}
}
