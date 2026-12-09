package blobfs

// Clean-room test of ADR 0039 section 8, item 11, "An S3 listing whose first
// page holds no key" (docs/adr/0039-a-filesystem-is-created-only-in-an-empty-bucket.md),
// written from that item and section 10 without reading the implementation.
// A writable New over a store.NewS3 whose first listing page is empty but
// truncated must follow the page to the key behind it and refuse the bucket.
//
// Helpers reused from empty_bucket_init_test.go: eb39Config, eb39New,
// eb39Close; and newBTCapture.
//
// Safety: the server is an httptest.Server closed by cleanup that answers no
// 5xx or 429, so nothing is retried after a wait; New runs under eb39New's
// hang bound.

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"

	"strata/internal/store"
)

// pgReq is one request the server received.
type pgReq struct {
	method string
	path   string
	query  url.Values
}

func (r pgReq) String() string {
	return fmt.Sprintf("%s %s?%s", r.method, r.path, r.query.Encode())
}

// pgRecorder records every request a handler receives.
type pgRecorder struct {
	mu   sync.Mutex
	reqs []pgReq
}

func (p *pgRecorder) add(r *http.Request) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.reqs = append(p.reqs, pgReq{method: r.Method, path: r.URL.Path, query: r.URL.Query()})
}

func (p *pgRecorder) requests() []pgReq {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]pgReq(nil), p.reqs...)
}

// pgChunkKey is the one key the bucket holds, behind an empty first page.
const pgChunkKey = "chunks/9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08"

const pgNoSuchKey = `<?xml version="1.0" encoding="UTF-8"?><Error><Code>NoSuchKey</Code><Message>The specified key does not exist.</Message></Error>`

const pgDenied = `<?xml version="1.0" encoding="UTF-8"?><Error><Code>AccessDenied</Code><Message>Access Denied</Message></Error>`

// pgWrite answers with status, Content-Type application/xml and body.
func pgWrite(w http.ResponseWriter, status int, body string) {
	w.Header().Set("Content-Type", "application/xml")
	w.WriteHeader(status)
	_, _ = w.Write([]byte(body))
}

// TestNewRefusesAnS3BucketWhoseFirstListingPageIsEmpty is ADR 0039 section 8,
// item 11, and section 10: over store.NewS3 (path-style, bucket b), the root
// pointer is not found, the first listing page holds no key with IsTruncated
// true and the token t1, and the page for t1 holds one key under chunks/. A
// writable New returns a nil *FS and an error for which
// errors.Is(err, ErrBucketNotEmpty) holds, whose text contains s3://b and
// strconv.QuoteToASCII of that key; the server receives exactly two listing
// requests, the second carrying t1, and no request whose method is not GET.
func TestNewRefusesAnS3BucketWhoseFirstListingPageIsEmpty(t *testing.T) {
	rec := &pgRecorder{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec.add(r)
		q := r.URL.Query()
		isList := r.Method == http.MethodGet && r.URL.Path == "/b" && q.Get("list-type") == "2"
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/b/"+rootKey:
			pgWrite(w, http.StatusNotFound, pgNoSuchKey)
		case isList && !q.Has("continuation-token"):
			pgWrite(w, http.StatusOK, "<ListBucketResult><IsTruncated>true</IsTruncated>"+
				"<NextContinuationToken>t1</NextContinuationToken></ListBucketResult>")
		case isList && q.Get("continuation-token") == "t1":
			pgWrite(w, http.StatusOK, "<ListBucketResult><IsTruncated>false</IsTruncated><Contents><Key>"+pgChunkKey+
				`</Key><Size>1</Size><ETag>"e"</ETag></Contents></ListBucketResult>`)
		default:
			pgWrite(w, http.StatusForbidden, pgDenied)
		}
	}))
	t.Cleanup(srv.Close)

	st, err := store.NewS3(store.S3Config{
		Endpoint:  srv.URL,
		Bucket:    "b",
		Region:    "us-east-1",
		Creds:     store.Credentials{AccessKeyID: "AKIDPGTEST", SecretAccessKey: "pg-test-secret"},
		PathStyle: true,
	})
	if err != nil {
		t.Fatalf("setup: store.NewS3: %v", err)
	}

	logs := newBTCapture(false)
	const what = "New, writable, over an S3 bucket whose first listing page is empty and truncated"
	r := eb39New(t, what, eb39Config(st, false, -1, logs.logger()))
	reqs := rec.requests()

	if r.fs != nil {
		t.Errorf("%s returned a non-nil *FS, want nil: the bucket holds %q behind the empty page (ADR 0039 section 8, "+
			"item 11; section 10)", what, pgChunkKey)
	}
	if r.err == nil {
		t.Errorf("%s returned a nil error, want ADR 0039 section 2's refusal (section 8, item 11)", what)
	} else {
		msg := r.err.Error()
		if !errors.Is(r.err, ErrBucketNotEmpty) {
			t.Errorf("%s = %v, want an error for which errors.Is(err, ErrBucketNotEmpty) holds (ADR 0039 section 8, "+
				"item 11)", what, r.err)
		}
		if !strings.Contains(msg, "s3://b") {
			t.Errorf("%s: error %q, want it to contain %q (ADR 0039 section 8, item 11)", what, msg, "s3://b")
		}
		if q := strconv.QuoteToASCII(pgChunkKey); !strings.Contains(msg, q) {
			t.Errorf("%s: error %q, want it to contain %s (ADR 0039 section 8, item 11)", what, msg, q)
		}
	}

	var lists []pgReq
	for _, q := range reqs {
		if q.method != http.MethodGet {
			t.Errorf("%s: the server received %v, want no request whose method is not GET (ADR 0039 section 8, "+
				"item 11)", what, q)
		}
		if q.path == "/b" {
			lists = append(lists, q)
		}
	}
	if len(lists) != 2 {
		t.Errorf("%s: the server received %d listing request(s), want exactly 2 (ADR 0039 section 8, item 11; "+
			"section 10). Every request: %v", what, len(lists), reqs)
	} else if !lists[1].query.Has("continuation-token") || lists[1].query.Get("continuation-token") != "t1" {
		t.Errorf("%s: the second listing request is %v, want continuation-token=t1 (ADR 0039 section 8, item 11)",
			what, lists[1])
	}

	if r.fs != nil {
		eb39Close(t, r.fs, what+": closing the *FS a refusal should not have returned")
	}
}
