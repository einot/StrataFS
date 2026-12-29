package store

// Clean-room test of an endpoint that ends in "/", issue #258, written without
// reading the implementation, from
// docs/adr/0076-a-flag-for-the-store-needs-an-s3-bucket-and-an-endpoint-names-only-a-server.md:
// section 2 and test E5 of section 5. It is alone in this file and uses only
// NewS3, so that it runs without the change too. It passes there: it guards
// against a path that begins with "//".
//
// Every connection goes to a server of the test on 127.0.0.1, whatever host the
// endpoint names, and no proxy is used.

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"
)

// TestS3EndpointThatEndsInASlash is E5 of ADR 0076: the same path and the same
// Host as without the "/", in both styles of address.
func TestS3EndpointThatEndsInASlash(t *testing.T) {
	var mu sync.Mutex
	var seen []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		mu.Lock()
		seen = append(seen, r.Method+" "+r.Host+" "+r.RequestURI)
		mu.Unlock()
		if r.URL.Query().Has("list-type") {
			w.Header().Set("Content-Type", "application/xml")
			_, _ = io.WriteString(w, pgXML(false, "", "dir/k"))
			return
		}
		w.Header().Set("ETag", `"e"`)
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)
	addr := srv.Listener.Addr().String()

	// requests returns what the server got for a write, a read and a listing.
	requests := func(t *testing.T, endpoint string, pathStyle bool) []string {
		t.Helper()
		s, err := NewS3(S3Config{
			Endpoint:  endpoint,
			Bucket:    "b",
			Region:    "us-east-1",
			Creds:     Credentials{AccessKeyID: erAccessKey, SecretAccessKey: erSecretKey},
			PathStyle: pathStyle,
		})
		if err != nil {
			t.Fatalf("NewS3 with the endpoint %q: %v", endpoint, err)
		}
		s.transport.Proxy = nil
		s.transport.DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, network, addr)
		}
		t.Cleanup(s.transport.CloseIdleConnections)

		mu.Lock()
		seen = nil
		mu.Unlock()
		ctx := erCtx(t)
		if err := s.Put(ctx, "dir/k", []byte("x")); err != nil {
			t.Errorf("Put with the endpoint %q: %v", endpoint, err)
		}
		if _, _, err := s.GetWithETag(ctx, "root"); err != nil {
			t.Errorf("GetWithETag with the endpoint %q: %v", endpoint, err)
		}
		if _, err := s.List(ctx, "dir/", "", 0); err != nil {
			t.Errorf("List with the endpoint %q: %v", endpoint, err)
		}
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(seen)
	}

	for _, tc := range []struct {
		name      string
		endpoint  string // without the "/"
		pathStyle bool
		first     []string // the write and the read
	}{
		{"the bucket in the path", srv.URL, true, []string{"PUT " + addr + " /b/dir/k", "GET " + addr + " /b/root"}},
		{"the bucket in the host", "http://s3.example.net", false, []string{"PUT b.s3.example.net /dir/k", "GET b.s3.example.net /root"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			without := requests(t, tc.endpoint, tc.pathStyle)
			with := requests(t, tc.endpoint+"/", tc.pathStyle)
			if !slices.Equal(with, without) {
				t.Errorf("with a \"/\" after the endpoint, the server got\n  %q\nwant what it got without it\n  %q\n(ADR 0076 section 2)", with,
					without)
			}
			if len(with) != 3 || !slices.Equal(with[:2], tc.first) {
				t.Errorf("with a \"/\" after the endpoint, the server got\n  %q\nwant three requests, of which the first two are\n  %q\n(ADR "+
					"0076 section 5, E5)", with, tc.first)
			}
		})
	}
}
