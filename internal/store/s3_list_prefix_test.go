package store

// Clean-room tests of ADR 0051
// (docs/adr/0051-what-a-bucket-says-is-checked-before-it-is-used.md), sections
// 1 and 2, written without reading the implementation: S3.List refuses a key
// that was not asked for, every GET asks for a body that is not compressed, and
// a page of a listing has a limit.
//
// This file uses only names that exist without the fix. The tests of the new
// names are in max_bytes_test.go, which uses the helpers bt51* from here.
//
// Every test drives an *S3 over a real socket.

import (
	"bytes"
	"compress/gzip"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// The texts of ADR 0051 section 1.
const (
	bt51NoPrefix = "store: listing returned a key that does not begin with the prefix asked for"
	bt51NotAfter = "store: listing returned a key that does not sort after the start asked for"
)

// bt51Req is one request that a server of bt51S3 received.
type bt51Req struct {
	method string
	uri    string
	accept []string // the Accept-Encoding headers
}

// bt51Log records the requests of one server.
type bt51Log struct {
	mu   sync.Mutex
	reqs []bt51Req
}

// requests returns a copy of every request so far, in arrival order.
func (l *bt51Log) requests() []bt51Req {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.reqs)
}

// bt51S3 starts a server that answers with answer, closed by cleanup, and
// returns an *S3 over it (path-style, bucket b) and the record of its requests.
// Keep-alives are off, since net/http can itself resend a GET on a reused
// connection, which would make the counts wrong.
func bt51S3(t *testing.T, answer http.HandlerFunc) (*S3, *bt51Log) {
	t.Helper()
	log := &bt51Log{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		log.mu.Lock()
		log.reqs = append(log.reqs, bt51Req{
			method: r.Method,
			uri:    r.URL.RequestURI(),
			accept: slices.Clone(r.Header.Values("Accept-Encoding")),
		})
		log.mu.Unlock()
		answer(w, r)
	}))
	t.Cleanup(srv.Close)
	srv.Config.SetKeepAlivesEnabled(false)
	s, err := NewS3(S3Config{
		Endpoint:  srv.URL,
		Bucket:    "b",
		Region:    "us-east-1",
		Creds:     Credentials{AccessKeyID: erAccessKey, SecretAccessKey: erSecretKey},
		PathStyle: true,
	})
	if err != nil {
		t.Fatalf("NewS3: %v", err)
	}
	return s, log
}

// bt51WantRequests requires exactly n requests, each a GET, and returns them.
func bt51WantRequests(t *testing.T, what string, log *bt51Log, n int) []bt51Req {
	t.Helper()
	reqs := log.requests()
	if len(reqs) != n {
		t.Errorf("%s made %d request(s), want exactly %d (ADR 0051 section 2): %+v", what, len(reqs), n, reqs)
	}
	for i, r := range reqs {
		if r.method != http.MethodGet {
			t.Errorf("%s: request %d is %s %s, want a GET", what, i+1, r.method, r.uri)
		}
	}
	return reqs
}

// TestS3ListRefusesAKeyThatWasNotAskedFor is ADR 0051 section 1: a key that
// does not begin with the prefix, or that does not sort after the start, makes
// List fail with a fixed text that wraps nothing and quotes no key, with no
// object, and with no other request. List looks at every key of a page, also
// those after max.
func TestS3ListRefusesAKeyThatWasNotAskedFor(t *testing.T) {
	one := func(keys ...string) map[string]pgPage {
		return map[string]pgPage{"": pgOK(pgXML(false, "", keys...))}
	}
	two := func(first, second string) map[string]pgPage {
		return map[string]pgPage{
			"":   pgOK(pgXML(true, "t1", first)),
			"t1": pgOK(pgXML(false, "", second)),
		}
	}
	for _, tc := range []struct {
		name          string
		pages         map[string]pgPage
		prefix, after string
		max           int
		requests      int
		text          string
	}{
		{"another prefix", one("p/a", "root"), "p/", "", 0, 1, bt51NoPrefix},
		{"another prefix, after the cut at max", one("p/a", "root"), "p/", "", 1, 1, bt51NoPrefix},
		{"another prefix, on the second page", two("p/a", "root"), "p/", "", 0, 2, bt51NoPrefix},
		{"a part of the prefix", one("chunks/a1", "chunks/b1"), "chunks/a", "", 0, 1, bt51NoPrefix},
		{"the start itself", one("p/b"), "p/", "p/b", 0, 1, bt51NotAfter},
		{"a key before the start", one("p/a"), "p/", "p/b", 0, 1, bt51NotAfter},
		{"a key before the start, after the cut at max", one("p/c", "p/a"), "p/", "p/b", 1, 1, bt51NotAfter},
		{"a key before the start, on the second page", two("p/c", "p/a"), "p/", "p/b", 0, 2, bt51NotAfter},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, p := pgStart(t, tc.pages)
			what := "List over a page with " + tc.name + " (ADR 0051 section 1)"
			objs, err := s.List(erCtx(t), tc.prefix, tc.after, tc.max)
			pgWantErr(t, what, objs, err, tc.text)
			pgWantRequests(t, what, p, tc.requests)
		})
	}
}

// TestS3ListTakesEveryKeyThatWasAskedFor is the other side of ADR 0051 section
// 1: nothing else about a key is judged. Every row passes without the fix too.
func TestS3ListTakesEveryKeyThatWasAskedFor(t *testing.T) {
	for _, tc := range []struct {
		name          string
		keys          []string
		prefix, after string
	}{
		{"keys that fit", []string{"p/b", "p/c"}, "p/", "p/a"},
		{"an empty prefix", []string{"chunks/a", "root", "zz/top"}, "", ""},
		{"an empty prefix and a start", []string{"root", "zz/top"}, "", "q"},
		{"an empty start", []string{"p/", "p/a"}, "p/", ""},
		{"keys that fit and are not in order", []string{"p/d", "p/b", "p/c"}, "p/", "p/a"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, p := pgStart(t, map[string]pgPage{"": pgOK(pgXML(false, "", tc.keys...))})
			what := "List over a page with " + tc.name + " (ADR 0051 section 1)"
			objs, err := s.List(erCtx(t), tc.prefix, tc.after, 0)
			pgWantKeys(t, what, objs, err, tc.keys)
			pgWantRequests(t, what, p, 1)
		})
	}
}

// TestS3GetAsksForNoCompression is ADR 0051 section 2: every GET carries
// Accept-Encoding: identity, so that Go's transport does not ask for gzip and
// decompress the reply by itself.
func TestS3GetAsksForNoCompression(t *testing.T) {
	const body = "0123456789"
	for _, tc := range []struct {
		name     string
		requests int
		do       func(ctx context.Context, s *S3) error
	}{
		{"Get", 1, func(ctx context.Context, s *S3) error {
			_, err := s.Get(ctx, "obj")
			return err
		}},
		{"GetWithETag", 1, func(ctx context.Context, s *S3) error {
			_, _, err := s.GetWithETag(ctx, "obj")
			return err
		}},
		{"GetRange", 1, func(ctx context.Context, s *S3) error {
			_, err := s.GetRange(ctx, "obj", 0, int64(len(body)))
			return err
		}},
		{"List", 2, func(ctx context.Context, s *S3) error {
			_, err := s.List(ctx, "", "", 0)
			return err
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, log := bt51S3(t, func(w http.ResponseWriter, r *http.Request) {
				q := r.URL.Query()
				switch {
				case q.Get("list-type") == "2" && !q.Has("continuation-token"):
					_, _ = io.WriteString(w, pgXML(true, "t1", "a"))
				case q.Get("list-type") == "2":
					_, _ = io.WriteString(w, pgXML(false, "", "b"))
				default:
					w.Header().Set("ETag", `"e"`)
					_, _ = io.WriteString(w, body)
				}
			})
			if err := tc.do(erCtx(t), s); err != nil {
				t.Fatalf("%s = %v, want success", tc.name, err)
			}
			for i, r := range bt51WantRequests(t, tc.name, log, tc.requests) {
				if !slices.Equal(r.accept, []string{"identity"}) {
					t.Errorf("%s: request %d, %s, has the Accept-Encoding headers %q, want exactly %q (ADR 0051 section 2)",
						tc.name, i+1, r.uri, r.accept, "identity")
				}
			}
		})
	}
}

// bt51Gzip gzips b.
func bt51Gzip(t *testing.T, b []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if _, err := zw.Write(b); err != nil {
		t.Fatalf("setup: gzip: %v", err)
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("setup: gzip: %v", err)
	}
	return buf.Bytes()
}

// TestS3GetDoesNotDecompress is ADR 0051 section 2: an object that the server
// sends with Content-Encoding: gzip is returned as it was sent, and does not
// grow inside the client.
func TestS3GetDoesNotDecompress(t *testing.T) {
	sent := bt51Gzip(t, bytes.Repeat([]byte("strata "), 1000))
	for _, tc := range []struct {
		name string
		do   func(ctx context.Context, s *S3) ([]byte, error)
	}{
		{"Get", func(ctx context.Context, s *S3) ([]byte, error) { return s.Get(ctx, "obj") }},
		{"GetWithETag", func(ctx context.Context, s *S3) ([]byte, error) {
			b, _, err := s.GetWithETag(ctx, "obj")
			return b, err
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, log := bt51S3(t, func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Encoding", "gzip")
				w.Header().Set("Content-Length", strconv.Itoa(len(sent)))
				w.Header().Set("ETag", `"e"`)
				_, _ = w.Write(sent)
			})
			got, err := tc.do(erCtx(t), s)
			if err != nil {
				t.Fatalf("%s = %v, want success", tc.name, err)
			}
			if !bytes.Equal(got, sent) {
				t.Errorf("%s of an object with Content-Encoding: gzip gave %d bytes, want the %d bytes that were sent (ADR "+
					"0051 section 2)", tc.name, len(got), len(sent))
			}
			bt51WantRequests(t, tc.name, log, 1)
		})
	}
}

// TestS3ListRefusesAPageThatIsTooLong is ADR 0051 section 2: one page of a
// listing may have 32 MiB. A page whose Content-Length is more is refused
// without reading it, and is not asked for again. The server sends only the
// first bytes of the page.
func TestS3ListRefusesAPageThatIsTooLong(t *testing.T) {
	const (
		what = "List over a page of 41943040 bytes"
		want = "store: GET /b: at least 41943040 bytes, which is more than the 33554432 allowed"
	)
	s, log := bt51S3(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/xml")
		w.Header().Set("Content-Length", "41943040")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "<ListBucketResult>")
		_ = http.NewResponseController(w).Flush()
	})
	objs, err := s.List(erCtx(t), "", "", 0)
	if err == nil || err.Error() != want {
		t.Errorf("%s error\n  got  %v\n  want %s\n(ADR 0051 section 2)", what, err, want)
	}
	if len(objs) != 0 {
		t.Errorf("%s returned %d objects, want none (ADR 0051 section 2)", what, len(objs))
	}
	for _, r := range bt51WantRequests(t, what, log, 1) {
		if !strings.HasPrefix(r.uri, "/b?") {
			t.Errorf("%s asked for %s, want the bucket /b with a query", what, r.uri)
		}
	}
}
