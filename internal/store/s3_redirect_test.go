package store

// Clean-room tests of ADR 0053
// (docs/adr/0053-the-s3-client-follows-no-redirect-and-quotes-no-url.md),
// section 8, for issue #191, written without reading the implementation.
//
// The rules:
//   - The client follows no redirect. A 3xx goes to the method's error path,
//     as a 400 does, and is not tried again (sections 1 and 2).
//   - Nothing reaches any host but the endpoint: no request, no
//     Authorization, no X-Amz-Security-Token and no body. Location is never
//     parsed (sections 1 and 3).
//   - A transport error is `store: <METHOD> <u.Path>: <cause>`. It wraps the
//     cause, holds no URL, and has no *url.Error in its chain (section 4).
//   - If the cause spells a credential or AWS4-HMAC-SHA256, the error is
//     exactly `store: <METHOD> <u.Path>: [redacted]` and wraps nothing
//     (section 4).
//
// R6, the new label of List (section 5), is in s3_list_pages_test.go, as the
// constant pgNoResponseLabel.
//
// Every test drives an *S3 made by NewS3 over a real socket on 127.0.0.1, with
// path-style addressing, the bucket b, region us-east-1 and the credentials of
// error_redaction_test.go with the session token. Keep-alives are off on the
// httptest servers. Every call runs under erCtx's bounded context. There is no
// sleep. R4 and R5 get no usable reply, which the client tries again with
// waits of 200, 400 and 800 ms, so each of their calls takes about 1.4 s; the
// tests run in parallel.

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// rdReq is one request a server received.
type rdReq struct {
	method string
	path   string
	token  string // the value of X-Amz-Security-Token
}

// rdServer is an httptest.Server that records every request.
type rdServer struct {
	srv *httptest.Server

	mu   sync.Mutex
	reqs []rdReq
}

// record reads the body of r whole and records r.
func (s *rdServer) record(r *http.Request) {
	_, _ = io.Copy(io.Discard, r.Body)
	s.mu.Lock()
	s.reqs = append(s.reqs, rdReq{method: r.Method, path: r.URL.Path, token: r.Header.Get("X-Amz-Security-Token")})
	s.mu.Unlock()
}

// requests returns a copy of every request so far, in arrival order.
func (s *rdServer) requests() []rdReq {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]rdReq(nil), s.reqs...)
}

// rdETag is the ETag server B answers with, and rdBody the body of its answer
// to a GET of an object.
const (
	rdETag = "rd-etag"
	rdBody = `{"rd":"an object that only server B holds"}`
)

// rdNew returns an *S3 over endpoint: path style, bucket b, us-east-1, the er*
// credentials with the session token, and the default limit.
func rdNew(t *testing.T, endpoint string) *S3 {
	t.Helper()
	s, err := NewS3(S3Config{
		Endpoint:  endpoint,
		Bucket:    "b",
		Region:    "us-east-1",
		Creds:     Credentials{AccessKeyID: erAccessKey, SecretAccessKey: erSecretKey, SessionToken: erSessionToken},
		PathStyle: true,
		Timeout:   0,
	})
	if err != nil {
		t.Fatalf("NewS3: %v", err)
	}
	return s
}

// rdLocationOfB is the Location that names server B and the same path.
func rdLocationOfB(bURL, path string) string { return bURL + path }

// rdStart starts server B, which answers as a bucket would, and server A,
// which answers every request with status and the Location that location
// gives. It returns an *S3 over A, and A and B.
func rdStart(t *testing.T, status int, location func(bURL, path string) string) (*S3, *rdServer, *rdServer) {
	t.Helper()
	b := &rdServer{}
	b.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b.record(r)
		switch {
		case r.Method == http.MethodDelete:
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodGet && r.URL.Path == "/b":
			w.Header().Set("Content-Type", "application/xml")
			w.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(w, pgXML(false, "", "rd-key"))
		default:
			w.Header().Set("ETag", `"`+rdETag+`"`)
			w.WriteHeader(http.StatusOK)
			if r.Method == http.MethodGet {
				_, _ = io.WriteString(w, rdBody)
			}
		}
	}))
	t.Cleanup(b.srv.Close)
	b.srv.Config.SetKeepAlivesEnabled(false)

	a := &rdServer{}
	bURL := b.srv.URL
	a.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		a.record(r)
		w.Header().Set("Location", location(bURL, r.URL.Path))
		w.WriteHeader(status)
	}))
	t.Cleanup(a.srv.Close)
	a.srv.Config.SetKeepAlivesEnabled(false)

	return rdNew(t, a.srv.URL), a, b
}

// rdResult is what any call returned.
type rdResult struct {
	data []byte
	etag string
	objs []ObjectInfo
	info ObjectInfo
	err  error
}

// rdCall is one call of a method of *S3.
type rdCall struct {
	name string
	do   func(ctx context.Context, s *S3) rdResult
}

// rdWrites returns R1's three writes of k.
func rdWrites() []rdCall {
	data := []byte("rd-data")
	return []rdCall{
		{`PutIfMatch "e1"`, func(ctx context.Context, s *S3) rdResult {
			etag, err := s.PutIfMatch(ctx, "k", data, "e1")
			return rdResult{etag: etag, err: err}
		}},
		{`PutIfMatch ""`, func(ctx context.Context, s *S3) rdResult {
			etag, err := s.PutIfMatch(ctx, "k", data, "")
			return rdResult{etag: etag, err: err}
		}},
		{"Put", func(ctx context.Context, s *S3) rdResult {
			return rdResult{err: s.Put(ctx, "k", data)}
		}},
	}
}

// rdWantRefused requires what R1 and R2 require of a call through A: an error
// that names the status and not B's URL, exactly one request to A, and none
// to B, so no session token reached B.
func rdWantRefused(t *testing.T, what string, status int, err error, a, b *rdServer) {
	t.Helper()
	if err == nil {
		t.Errorf("%s through a %d = a nil error, want an error: the client follows no redirect, and a 3xx is an "+
			"error (ADR 0053 sections 1 and 2)", what, status)
	} else {
		text := err.Error()
		if want := "HTTP " + strconv.Itoa(status); !strings.Contains(text, want) {
			t.Errorf("%s error text = %q, want it to contain %q: a 3xx goes to the error path as a 400 does (ADR 0053 "+
				"section 2)", what, text, want)
		}
		if strings.Contains(text, b.srv.URL) {
			t.Errorf("%s error text = %q, want it not to contain the redirect target %q: Location is never parsed "+
				"(ADR 0053 section 1)", what, text, b.srv.URL)
		}
	}
	if reqs := a.requests(); len(reqs) != 1 {
		t.Errorf("%s: the endpoint received %d request(s) %v, want exactly 1: a 3xx is not tried again (ADR 0053 "+
			"section 2)", what, len(reqs), reqs)
	}
	breqs := b.requests()
	if len(breqs) != 0 {
		t.Errorf("%s: the redirect target received %d request(s) %v, want none: the client follows no redirect and "+
			"sends each request to the endpoint only (ADR 0053 sections 1 and 3)", what, len(breqs), breqs)
	}
	for i, r := range breqs {
		if r.token == erSessionToken {
			t.Errorf("%s: the redirect target received the session token in X-Amz-Security-Token on request %d (%s "+
				"%s), want it sent to the endpoint only (ADR 0053 section 3)", what, i+1, r.method, r.path)
		}
	}
}

// TestS3RedirectOfAWriteIsNotFollowed is ADR 0053 section 8, R1, and sections
// 1 to 3: a 302 or 307 on PutIfMatch, with an ETag or with none, and on Put
// gives an error that names the status, PutIfMatch returns no ETag, and the
// target of the redirect receives no request and so no session token.
//
// Without the fix it FAILS: Go follows the redirect, B receives a request, and
// the call returns success.
func TestS3RedirectOfAWriteIsNotFollowed(t *testing.T) {
	t.Parallel()
	for _, status := range []int{http.StatusFound, http.StatusTemporaryRedirect} {
		for _, c := range rdWrites() {
			t.Run(strconv.Itoa(status)+"/"+c.name, func(t *testing.T) {
				t.Parallel()
				s, a, b := rdStart(t, status, rdLocationOfB)
				res := c.do(erCtx(t), s)
				if res.etag != "" {
					t.Errorf("%s through a %d returned the ETag %q, want \"\": a 3xx is an error (ADR 0053 section 2)",
						c.name, status, res.etag)
				}
				rdWantRefused(t, c.name, status, res.err, a, b)
			})
		}
	}
}

// TestS3RedirectOfAReadIsNotFollowed is ADR 0053 section 8, R2, and sections
// 1 to 3: a 301 on GetWithETag, a 302 on List, a 307 on Head and a 308 on
// Delete each give an error that names the status and no data, and the target
// of the redirect receives no request.
//
// Without the fix it FAILS: the client follows each redirect to B.
func TestS3RedirectOfAReadIsNotFollowed(t *testing.T) {
	t.Parallel()
	rows := []struct {
		status int
		call   rdCall
	}{
		{http.StatusMovedPermanently, rdCall{"GetWithETag", func(ctx context.Context, s *S3) rdResult {
			data, etag, err := s.GetWithETag(ctx, "root")
			return rdResult{data: data, etag: etag, err: err}
		}}},
		{http.StatusFound, rdCall{"List", func(ctx context.Context, s *S3) rdResult {
			objs, err := s.List(ctx, "", "", 0)
			return rdResult{objs: objs, err: err}
		}}},
		{http.StatusTemporaryRedirect, rdCall{"Head", func(ctx context.Context, s *S3) rdResult {
			info, err := s.Head(ctx, "k")
			return rdResult{info: info, err: err}
		}}},
		{http.StatusPermanentRedirect, rdCall{"Delete", func(ctx context.Context, s *S3) rdResult {
			return rdResult{err: s.Delete(ctx, "k")}
		}}},
	}
	for _, row := range rows {
		t.Run(strconv.Itoa(row.status)+"/"+row.call.name, func(t *testing.T) {
			t.Parallel()
			s, a, b := rdStart(t, row.status, rdLocationOfB)
			res := row.call.do(erCtx(t), s)
			if len(res.data) != 0 || res.etag != "" || len(res.objs) != 0 || res.info.Size != 0 || res.info.ETag != "" {
				t.Errorf("%s through a %d returned data %q, ETag %q, keys %q and info %+v, want none of them: a 3xx "+
					"is an error, and no data (ADR 0053 section 2)",
					row.call.name, row.status, res.data, res.etag, pgKeys(res.objs), res.info)
			}
			rdWantRefused(t, row.call.name, row.status, res.err, a, b)
		})
	}
}

// TestS3RedirectWithABadLocationQuotesNoToken is ADR 0053 section 8, R3, and
// section 1: a 302 whose Location cannot be parsed, and which spells the
// session token, gives an error that names HTTP 302 and does not hold the
// token, because the client never parses Location.
//
// Without the fix it FAILS: the error quotes the Location, and so the token.
func TestS3RedirectWithABadLocationQuotesNoToken(t *testing.T) {
	t.Parallel()
	badLocation := func(string, string) string { return "http://[" + erSessionToken }
	calls := []rdCall{
		{`PutIfMatch "e1"`, func(ctx context.Context, s *S3) rdResult {
			etag, err := s.PutIfMatch(ctx, "k", []byte("rd-data"), "e1")
			return rdResult{etag: etag, err: err}
		}},
		{"GetWithETag", func(ctx context.Context, s *S3) rdResult {
			data, etag, err := s.GetWithETag(ctx, "root")
			return rdResult{data: data, etag: etag, err: err}
		}},
	}
	for _, c := range calls {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			s, _, _ := rdStart(t, http.StatusFound, badLocation)
			res := c.do(erCtx(t), s)
			if res.err == nil {
				t.Fatalf("%s through a 302 = a nil error, want an error: a 3xx is an error (ADR 0053 section 2)", c.name)
			}
			text := res.err.Error()
			if !strings.Contains(text, "HTTP 302") {
				t.Errorf("%s error text = %q, want it to contain %q: a 3xx goes to the error path, and Location is "+
					"never parsed (ADR 0053 sections 1 and 2)", c.name, text, "HTTP 302")
			}
			erCheckAbsent(t, text, []string{erSessionToken})
		})
	}
}

// TestS3TransportErrorQuotesNoURL is ADR 0053 section 8, R4, and section 4: a
// server that closes each connection without an answer gives, for Put of k
// and for GetWithETag of root, an error that begins with the method and
// u.Path, holds neither the server's URL nor http://, wraps its cause, and has
// no *url.Error in its chain.
//
// Without the fix it FAILS: the text begins `Put "http://...`.
func TestS3TransportErrorQuotesNoURL(t *testing.T) {
	t.Parallel()
	rows := []struct {
		name   string
		prefix string
		do     func(ctx context.Context, s *S3) error
	}{
		{"Put", "store: PUT /b/k: ", func(ctx context.Context, s *S3) error {
			return s.Put(ctx, "k", []byte("x"))
		}},
		{"GetWithETag", "store: GET /b/root: ", func(ctx context.Context, s *S3) error {
			_, _, err := s.GetWithETag(ctx, "root")
			return err
		}},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = io.Copy(io.Discard, r.Body)
				hj, ok := w.(http.Hijacker)
				if !ok {
					t.Errorf("fixture: the ResponseWriter is not an http.Hijacker")
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				conn, _, err := hj.Hijack()
				if err != nil {
					t.Errorf("fixture: Hijack: %v", err)
					return
				}
				_ = conn.Close()
			}))
			t.Cleanup(srv.Close)
			srv.Config.SetKeepAlivesEnabled(false)

			err := row.do(erCtx(t), rdNew(t, srv.URL))
			if err == nil {
				t.Fatalf("%s against a server that never answers = a nil error, want an error (ADR 0053 section 4)",
					row.name)
			}
			text := err.Error()
			if !strings.HasPrefix(text, row.prefix) {
				t.Errorf("%s error text = %q, want it to begin %q: a transport error names the method and the path "+
					"(ADR 0053 section 4)", row.name, text, row.prefix)
			}
			for _, absent := range []string{srv.URL, "http://"} {
				if strings.Contains(text, absent) {
					t.Errorf("%s error text = %q, want it not to contain %q: a transport error quotes no URL (ADR 0053 "+
						"section 4)", row.name, text, absent)
				}
			}
			if errors.Unwrap(err) == nil {
				t.Errorf("%s error %q wraps nothing, want it to wrap its cause (ADR 0053 section 4)", row.name, text)
			}
			var ue *url.Error
			if errors.As(err, &ue) {
				t.Errorf("%s: errors.As finds the *url.Error %q in error %q, want none: the client sends each try "+
					"with RoundTrip (ADR 0053 sections 1 and 4)", row.name, ue.Error(), text)
			}
		})
	}
}

// rdRawServer starts a listener on 127.0.0.1 that reads each request whole and
// answers with statusLine, a Content-Length of 0 and no body, then closes the
// connection. It returns the endpoint. The cleanup closes the listener and
// waits for every connection.
func rdRawServer(t *testing.T, statusLine string) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("fixture: net.Listen: %v", err)
	}
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			wg.Add(1)
			go func() {
				defer wg.Done()
				defer conn.Close()
				_ = conn.SetDeadline(time.Now().Add(erBound))
				req, err := http.ReadRequest(bufio.NewReader(conn))
				if err != nil {
					return
				}
				_, _ = io.Copy(io.Discard, req.Body)
				_, _ = io.WriteString(conn, statusLine+"\r\nContent-Length: 0\r\n\r\n")
			}()
		}
	}()
	t.Cleanup(func() {
		_ = ln.Close()
		wg.Wait()
	})
	return "http://" + ln.Addr().String()
}

// TestS3TransportErrorThatSpellsACredentialIsRedacted is ADR 0053 section 8,
// R5, and section 4: a status line that holds the session token, or
// AWS4-HMAC-SHA256, makes a cause that Go quotes. The error of GetWithETag of
// root is then exactly `store: GET /b/root: [redacted]`, and it wraps nothing.
//
// Without the fix it FAILS: the text quotes the status line with the token.
func TestS3TransportErrorThatSpellsACredentialIsRedacted(t *testing.T) {
	t.Parallel()
	const want = "store: GET /b/root: [redacted]"
	rows := []struct {
		name       string
		statusLine string
	}{
		{"session token", "HTTP/1.1 " + erSessionToken + " OK"},
		{"AWS4-HMAC-SHA256", "HTTP/1.1 AWS4-HMAC-SHA256 OK"},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			s := rdNew(t, rdRawServer(t, row.statusLine))
			data, etag, err := s.GetWithETag(erCtx(t), "root")
			if err == nil {
				t.Fatalf("GetWithETag against the status line %q = a nil error, want an error (ADR 0053 section 4)",
					row.statusLine)
			}
			if len(data) != 0 || etag != "" {
				t.Errorf("GetWithETag returned data %q and ETag %q with its error, want none (ADR 0053 section 4)",
					data, etag)
			}
			if got := err.Error(); got != want {
				t.Errorf("GetWithETag error text:\n got: %q\nwant: %q\na cause that spells a credential or "+
					"AWS4-HMAC-SHA256 is redacted (ADR 0053 section 4)", got, want)
			}
			if inner := errors.Unwrap(err); inner != nil {
				t.Errorf("GetWithETag error wraps %q, want nothing: a redacted error wraps nothing (ADR 0053 section 4)",
					inner.Error())
			}
		})
	}
}
