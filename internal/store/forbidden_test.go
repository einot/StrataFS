package store

// Tests of ErrForbidden, written from ADR 0069 §20 and ADR 0037 §2 to §4 without the
// implementation. An error of the S3 client for a response with status 403 matches it, and
// the text and the older classes stay as they are.
//
// The server here answers 403 only: the client waits and tries again after a 500 or a 429.
// Those go to errorFor directly.

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
)

const fbDenied = `<Error><Code>AccessDenied</Code><Message>m</Message></Error>`

// fbCheck checks that err matches ErrForbidden and none of the three older values.
func fbCheck(t *testing.T, what string, err error) {
	t.Helper()
	if !errors.Is(err, ErrForbidden) {
		t.Errorf("%s = %v, want an error that matches ErrForbidden (ADR 0069 §20)", what, err)
	}
	for _, other := range []error{ErrNotFound, ErrPrecondition, ErrUnsupported} {
		if errors.Is(err, other) {
			t.Errorf("%s = %v, which matches %q, want no such match (ADR 0037 §2)", what, err, other)
		}
	}
}

// TestForbiddenText covers the pinned text of ADR 0069 §20.
func TestForbiddenText(t *testing.T) {
	if got, want := ErrForbidden.Error(), "store: access denied"; got != want {
		t.Errorf("ErrForbidden says %q, want %q (ADR 0069 §20)", got, want)
	}
}

// TestForbiddenByErrorFor covers ADR 0069 §20: every 403 that no older class takes matches
// ErrForbidden. Its text is the one of ADR 0037 §3, and it wraps nothing.
func TestForbiddenByErrorFor(t *testing.T) {
	const page = `<html></html>`
	for _, tc := range []struct {
		what string
		body string
		text string
	}{
		{"AccessDenied", fbDenied, "store: GET root: HTTP 403 AccessDenied: m"},
		{"SignatureDoesNotMatch", `<Error><Code>SignatureDoesNotMatch</Code><Message>m</Message></Error>`,
			"store: GET root: HTTP 403 SignatureDoesNotMatch: m"},
		{"an empty body", "", "store: GET root: HTTP 403 Forbidden"},
		{"no document", page,
			"store: GET root: HTTP 403 Forbidden: error body not shown (" + strconv.Itoa(len(page)) + " bytes, not an S3 error document)"},
		// E18 of ADR 0037, rows 1 and 2: the values spell the access key together.
		{"a key across two extras", `<Error><Code>X</Code><Region>AKIAIOSF</Region><Endpoint>ODNN7EXAMPLE</Endpoint></Error>`,
			"store: GET root: HTTP 403 Forbidden: [redacted]"},
		{"a key across the code and the message",
			`<Error><Code>AKIAIOSF</Code><Message>ODNN7EXAMPLE</Message><RequestId>R18</RequestId></Error>`,
			"store: GET root: HTTP 403 Forbidden: [redacted]"},
	} {
		t.Run(tc.what, func(t *testing.T) {
			err := errorFor("GET", "root", erResp(403, nil, tc.body), []string{erAccessKey, erSecretKey, erSessionToken})
			if err == nil {
				t.Fatal("errorFor of a 403 = nil, want an error (ADR 0037 §3)")
			}
			fbCheck(t, "errorFor of a 403", err)
			if got := err.Error(); got != tc.text {
				t.Errorf("errorFor of a 403 says\n%q, want\n%q (ADR 0037 §3, ADR 0069 §20)", got, tc.text)
			}
			if inner := errors.Unwrap(err); inner != nil {
				t.Errorf("errorFor of a 403 wraps %v, want an error that wraps nothing (ADR 0037 §3)", inner)
			}
			if many, ok := err.(interface{ Unwrap() []error }); ok {
				t.Errorf("errorFor of a 403 wraps %v, want an error that wraps nothing (ADR 0037 §3)", many.Unwrap())
			}
		})
	}
}

// TestForbiddenComesAfterTheOlderClasses covers ADR 0037 §2: a code that names an older
// class decides, also with status 403.
func TestForbiddenComesAfterTheOlderClasses(t *testing.T) {
	for _, tc := range []struct {
		code string
		want error
	}{
		{"NoSuchKey", ErrNotFound},
		{"NoSuchBucket", ErrNotFound},
		{"PreconditionFailed", ErrPrecondition},
		{"ConditionalRequestConflict", ErrPrecondition},
	} {
		err := errorFor("GET", "root", erResp(403, nil, "<Error><Code>"+tc.code+"</Code></Error>"), nil)
		if !errors.Is(err, tc.want) {
			t.Errorf("errorFor of a 403 with %s = %v, want an error that matches %q (ADR 0037 §2)", tc.code, err, tc.want)
		}
		if errors.Is(err, ErrForbidden) {
			t.Errorf("errorFor of a 403 with %s = %v, which matches ErrForbidden, want no such match (ADR 0037 §2)", tc.code, err)
		}
	}
}

// TestForbiddenNeedsStatus403 covers ADR 0069 §20: only the status decides, and not the code
// AccessDenied.
func TestForbiddenNeedsStatus403(t *testing.T) {
	for _, status := range []int{400, 401, 404, 412, 500, 501} {
		err := errorFor("GET", "root", erResp(status, nil, fbDenied), nil)
		if err == nil {
			t.Errorf("errorFor of a %d = nil, want an error (ADR 0037 §2, §3)", status)
		}
		if errors.Is(err, ErrForbidden) {
			t.Errorf("errorFor of a %d with AccessDenied = %v, which matches ErrForbidden, want that for a 403 only (ADR 0069 §20)", status, err)
		}
	}
}

// TestForbiddenByEveryMethod covers ADR 0069 §20 over the wire, for every method of an *S3.
func TestForbiddenByEveryMethod(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/xml")
		w.WriteHeader(http.StatusForbidden)
		if r.Method != http.MethodHead {
			_, _ = w.Write([]byte(fbDenied))
		}
	}))
	t.Cleanup(srv.Close)
	s, err := NewS3(S3Config{
		Endpoint:  srv.URL,
		Bucket:    "b",
		Region:    "us-east-1",
		Creds:     Credentials{AccessKeyID: erAccessKey, SecretAccessKey: erSecretKey, SessionToken: erSessionToken},
		PathStyle: true,
	})
	if err != nil {
		t.Fatalf("NewS3: %v", err)
	}

	for _, tc := range []struct {
		what string
		call func(ctx context.Context) error
	}{
		{"Get", func(ctx context.Context) error {
			_, err := s.Get(ctx, "k")
			return err
		}},
		{"GetWithETag", func(ctx context.Context) error {
			_, _, err := s.GetWithETag(ctx, "k")
			return err
		}},
		{"GetRange", func(ctx context.Context) error {
			_, err := s.GetRange(ctx, "k", 0, 16)
			return err
		}},
		{"Head", func(ctx context.Context) error {
			_, err := s.Head(ctx, "k")
			return err
		}},
		{"Put", func(ctx context.Context) error {
			return s.Put(ctx, "k", []byte("data"))
		}},
		{"PutIfMatch without an ETag", func(ctx context.Context) error {
			_, err := s.PutIfMatch(ctx, "k", []byte("data"), "")
			return err
		}},
		{"PutIfMatch with an ETag", func(ctx context.Context) error {
			_, err := s.PutIfMatch(ctx, "k", []byte("data"), "abc")
			return err
		}},
		{"Delete", func(ctx context.Context) error {
			return s.Delete(ctx, "k")
		}},
		{"List", func(ctx context.Context) error {
			_, err := s.List(ctx, "", "", 10)
			return err
		}},
	} {
		t.Run(tc.what, func(t *testing.T) {
			fbCheck(t, tc.what+" of a server that answers 403", tc.call(erCtx(t)))
		})
	}
}
