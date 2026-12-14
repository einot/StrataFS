package store

// Clean-room tests of ADR 0051
// (docs/adr/0051-what-a-bucket-says-is-checked-before-it-is-used.md), section
// 2, "A read says how much it accepts", written without reading the
// implementation: WithMaxBytes, MaxBytes and TooLargeError, and how Get and
// GetWithETag of S3 and of Local obey the limit.
//
// The helpers bt51S3, bt51Log and bt51WantRequests are in
// s3_list_prefix_test.go, and gbc* in s3_get_body_test.go.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// bt51Key is the key of the object that the tests read.
const bt51Key = "obj"

// bt51Read is one of the two calls that obey a limit.
type bt51Read struct {
	name string
	do   func(ctx context.Context, st Store, key string) ([]byte, error)
}

// bt51Reads are Get and GetWithETag.
var bt51Reads = []bt51Read{
	{"Get", func(ctx context.Context, st Store, key string) ([]byte, error) { return st.Get(ctx, key) }},
	{"GetWithETag", func(ctx context.Context, st Store, key string) ([]byte, error) {
		b, _, err := st.GetWithETag(ctx, key)
		return b, err
	}},
}

// bt51Backend is a store that holds one object at bt51Key.
type bt51Backend struct {
	name string
	path string // how the store's error names the object

	// sized says that the store knows the length of the object before it reads
	// it.
	sized bool

	// open makes the store, and the record of its requests, or nil for a Local.
	open func(t *testing.T, body []byte) (Store, *bt51Log)
}

// bt51LocalWith makes a local bucket that holds body at bt51Key.
func bt51LocalWith(t *testing.T, body []byte) *Local {
	t.Helper()
	l, err := NewLocal(filepath.Join(t.TempDir(), "bucket"))
	if err != nil {
		t.Fatalf("setup: NewLocal: %v", err)
	}
	if err := l.Put(erCtx(t), bt51Key, body); err != nil {
		t.Fatalf("setup: Put(%q): %v", bt51Key, err)
	}
	return l
}

// bt51Object answers a GET of the object with body, with a Content-Length if
// sized is set. Without one, the headers are flushed before the rest is
// written.
func bt51Object(body []byte, sized bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/b/"+bt51Key {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("ETag", `"e"`)
		if sized {
			w.Header().Set("Content-Length", strconv.Itoa(len(body)))
			_, _ = w.Write(body)
			return
		}
		w.WriteHeader(http.StatusOK)
		half := len(body) / 2
		_, _ = w.Write(body[:half])
		_ = http.NewResponseController(w).Flush()
		_, _ = w.Write(body[half:])
	}
}

// bt51Backends are the stores that each case runs over.
func bt51Backends() []bt51Backend {
	overS3 := func(sized bool) func(*testing.T, []byte) (Store, *bt51Log) {
		return func(t *testing.T, body []byte) (Store, *bt51Log) {
			return bt51S3(t, bt51Object(body, sized))
		}
	}
	return []bt51Backend{
		{"S3 with a Content-Length", "/b/" + bt51Key, true, overS3(true)},
		{"S3 without a Content-Length", "/b/" + bt51Key, false, overS3(false)},
		{"Local", bt51Key, true, func(t *testing.T, body []byte) (Store, *bt51Log) {
			return bt51LocalWith(t, body), nil
		}},
		{"ReadOnly over a Local", bt51Key, true, func(t *testing.T, body []byte) (Store, *bt51Log) {
			return ReadOnly{Store: bt51LocalWith(t, body)}, nil
		}},
	}
}

// bt51WantTooLarge requires the refusal of ADR 0051 section 2: no bytes, the
// exact text, and a *TooLargeError with size and max in the chain.
func bt51WantTooLarge(t *testing.T, what string, data []byte, err error, path string, size, max int64) {
	t.Helper()
	if len(data) != 0 {
		t.Errorf("%s returned %d bytes, want none with a refusal (ADR 0051 section 2)", what, len(data))
	}
	want := fmt.Sprintf("store: GET %s: at least %d bytes, which is more than the %d allowed", path, size, max)
	if err == nil || err.Error() != want {
		t.Errorf("%s error\n  got  %v\n  want %s\n(ADR 0051 section 2)", what, err, want)
	}
	var tooLarge *TooLargeError
	if !errors.As(err, &tooLarge) {
		t.Errorf("%s = %v, want errors.As to find a *TooLargeError (ADR 0051 section 2)", what, err)
		return
	}
	if tooLarge.Size != size || tooLarge.Max != max {
		t.Errorf("%s gave the TooLargeError %+v, want Size %d and Max %d (ADR 0051 section 2)", what, *tooLarge, size, max)
	}
}

// TestAReadObeysItsLimit is ADR 0051 section 2: an object of at most the limit
// is returned, and a longer one is refused, also with the limit 0. The Size of
// the refusal is the object's length, or the limit and one byte if the server
// did not send a length. A refusal is not tried again.
func TestAReadObeysItsLimit(t *testing.T) {
	const none = -1 // the context carries no limit
	for _, b := range bt51Backends() {
		for _, read := range bt51Reads {
			for _, tc := range []struct {
				size    int
				limit   int64
				refused bool
			}{
				{1000, none, false},
				{1000, 1000, false},
				{1000, 1001, false},
				{1000, math.MaxInt64, false},
				{1000, 999, true},
				{1000, 10, true},
				{0, 0, false},
				{0, 5, false},
				{1, 0, true},
			} {
				what := fmt.Sprintf("%s of %d bytes with the limit %d, %s", read.name, tc.size, tc.limit, b.name)
				t.Run(what, func(t *testing.T) {
					body := bytes.Repeat([]byte("x"), tc.size)
					st, log := b.open(t, body)
					ctx := erCtx(t)
					if tc.limit != none {
						ctx = WithMaxBytes(ctx, tc.limit)
					}
					got, err := read.do(ctx, st, bt51Key)
					if log != nil {
						bt51WantRequests(t, what, log, 1)
					}
					if tc.refused {
						size := int64(tc.size)
						if !b.sized {
							size = tc.limit + 1
						}
						bt51WantTooLarge(t, what, got, err, b.path, size, tc.limit)
						return
					}
					if err != nil || !bytes.Equal(got, body) {
						t.Errorf("%s = %d bytes and %v, want the object and nil (ADR 0051 section 2)", what, len(got), err)
					}
				})
			}
		}
	}
}

// TestABodyWithoutAnEndStopsAtTheLimit is ADR 0051 section 2, "Otherwise it
// reads at most the limit and one byte": a body that has no Content-Length and
// never ends is refused at the limit, and the client closes the connection.
func TestABodyWithoutAnEndStopsAtTheLimit(t *testing.T) {
	const bound = 10 * time.Second
	for _, read := range bt51Reads {
		t.Run(read.name, func(t *testing.T) {
			closed := make(chan struct{})
			var once sync.Once
			s, log := bt51S3(t, func(w http.ResponseWriter, r *http.Request) {
				defer once.Do(func() { close(closed) })
				rc := http.NewResponseController(w)
				w.Header().Set("ETag", `"e"`)
				w.WriteHeader(http.StatusOK)
				_ = rc.Flush()
				part := bytes.Repeat([]byte("x"), 100)
				for {
					if _, err := w.Write(part); err != nil {
						return
					}
					_ = rc.Flush()
					select {
					case <-r.Context().Done():
						return
					case <-time.After(time.Millisecond):
					}
				}
			})
			what := read.name + " of a body without an end, with the limit 1000"
			ctx := erCtx(t)
			got, err := read.do(WithMaxBytes(ctx, 1000), s, bt51Key)
			bt51WantTooLarge(t, what, got, err, "/b/"+bt51Key, 1001, 1000)
			bt51WantRequests(t, what, log, 1)
			select {
			case <-closed:
				// The end of the context closes the connection too, and shows nothing.
				if ctx.Err() != nil {
					t.Errorf("%s: the connection closed only when the context ended, want the client to close it at the refusal "+
						"(ADR 0051 section 2)", what)
				}
			case <-time.After(bound):
				t.Errorf("%s: the server still writes %v after the call, want the client to close the connection (ADR 0051 "+
					"section 2)", what, bound)
			}
		})
	}
}

// TestALimitKeepsErrNotFound is ADR 0051 section 2: the limit is for the object
// alone. An absent one is ErrNotFound, also if the error document is longer
// than the limit.
func TestALimitKeepsErrNotFound(t *testing.T) {
	for _, b := range bt51Backends() {
		for _, read := range bt51Reads {
			st, _ := b.open(t, []byte("x"))
			if _, err := read.do(WithMaxBytes(erCtx(t), 0), st, "absent"); !errors.Is(err, ErrNotFound) {
				t.Errorf("%s of an absent object under a limit, %s = %v, want ErrNotFound (ADR 0051 section 2)", read.name,
					b.name, err)
			}
		}
	}
	for _, read := range bt51Reads {
		s, _ := gbcStart(t, 0, gbcAns(gbcWhole, http.StatusNotFound, `<Error><Code>NoSuchKey</Code></Error>`,
			"Content-Type", "application/xml"))
		if _, err := read.do(WithMaxBytes(erCtx(t), 3), s, "root"); !errors.Is(err, ErrNotFound) {
			t.Errorf("%s of an absent object whose error document is longer than the limit = %v, want ErrNotFound (ADR 0051 "+
				"section 2)", read.name, err)
		}
	}
}

// TestALimitedGetIsStillTriedAgain is ADR 0051 section 2 with ADR 0050 section
// 1: under a limit, a GET is tried again after a 503 and after a body that
// breaks off, as without one.
func TestALimitedGetIsStillTriedAgain(t *testing.T) {
	t.Parallel()
	for _, read := range bt51Reads {
		for _, tc := range []struct {
			name  string
			first gbcAnswer
		}{
			{"a 503", gbcStatus(http.StatusServiceUnavailable)},
			{"a 503 with a body longer than the limit", gbcAns(gbcWhole, http.StatusServiceUnavailable,
				strings.Repeat("x", 2*len(gbcObject)))},
			{"a body that is cut", gbcRoot(gbcCut)},
			{"a body that is cut, with no Content-Length", gbcRoot(gbcCutChunked)},
		} {
			t.Run(read.name+" after "+tc.name, func(t *testing.T) {
				t.Parallel()
				what := read.name + " under a limit, after " + tc.name
				s, g := gbcStart(t, 0, tc.first, gbcRoot(gbcWhole))
				got, err := read.do(WithMaxBytes(erCtx(t), int64(len(gbcObject))), s, "root")
				if err != nil || string(got) != gbcObject {
					t.Errorf("%s = %q and %v, want the object and nil (ADR 0051 section 2)", what, got, err)
				}
				gbcWantRequests(t, what+" (ADR 0051 section 2)", g, 2, http.MethodGet, "/b/root")
			})
		}
	}
}

// TestMaxBytesGivesTheLimit is ADR 0051 section 2: MaxBytes returns the limit
// that the context carries, and false if it carries none. The innermost limit
// counts, whether it is lower or higher.
func TestMaxBytesGivesTheLimit(t *testing.T) {
	want := func(what string, ctx context.Context, limit int64) {
		t.Helper()
		if n, ok := MaxBytes(ctx); !ok || n != limit {
			t.Errorf("MaxBytes of %s = %d, %v, want %d, true (ADR 0051 section 2)", what, n, ok, limit)
		}
	}
	ctx := context.Background()
	if n, ok := MaxBytes(ctx); ok {
		t.Errorf("MaxBytes of a context without a limit = %d, true, want false (ADR 0051 section 2)", n)
	}
	for _, limit := range []int64{0, 1, 4096, math.MaxInt64} {
		want(fmt.Sprintf("a context with the limit %d", limit), WithMaxBytes(ctx, limit), limit)
	}
	outer := WithMaxBytes(ctx, 100)
	want("a lower limit inside another", WithMaxBytes(outer, 10), 10)
	want("a higher limit inside another", WithMaxBytes(outer, 1000), 1000)
	want("the outer context, after another was made from it", outer, 100)
	child, cancel := context.WithCancel(outer)
	defer cancel()
	want("a child of a context with a limit", child, 100)
}
