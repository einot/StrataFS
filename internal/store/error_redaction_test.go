package store

// Tests of errorFor and of the S3 client's error text, written without reading
// the implementation, from ADR 0037
// (docs/adr/0037-an-s3-error-is-reported-by-its-named-fields-never-its-body.md)
// sections 3, 4 and 9.
//
// Covered:
//   - TestErExamples: ADR 0037 section 4, E1 to E14, every row. err.Error()
//     equals the text given, byte for byte; the error wraps nothing (section
//     3); and for E1, E3, E4, E5, E6, E10's second row and E13's last row the
//     text holds none of the strings withheld or listed (section 9, "The
//     text").
//   - TestErClassification: ADR 0037 section 9, "The classification", the ten
//     rows of its table, each with a nil withhold and with a credential-bearing
//     one (section 2: the classification is unchanged).
//   - TestErClosesBody: ADR 0037 section 9, "The read", and section 2: errorFor
//     closes resp.Body, for a sentinel answer and for a described one.
//   - TestErWiring: ADR 0037 section 9, "The wiring", and section 1: every
//     method of *S3 passes its own credentials as withhold.
//
// Not covered, on purpose (section 9, "What the tests cannot show"): that
// every call of errorFor passes the S3's own credentials beyond the calls
// TestErWiring reaches, that nothing else in the store builds an error from a
// body, and section 6's TLA+ trace.
//
// Safety: the fake server is an httptest.Server closed by cleanup; it answers
// 403 only, never a 5xx or 429, which the client retries after a wait (section
// 9); every store call runs under a context that ends after erBound and is
// cancelled by cleanup; there is no sleep.

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

// The credentials of ADR 0037's examples and of the wiring test: three
// distinct values, each at least 16 bytes long (section 9, "The wiring").
const (
	erAccessKey    = "AKIAIOSFODNN7EXAMPLE"
	erSecretKey    = "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY"
	erSessionToken = "FwoGZXIvYXdzEXAMPLESESSIONTOKEN"
)

// erBound is how long any one test here lets its store calls take in all.
const erBound = 10 * time.Second

// erE1Body is E1's body (ADR 0037 section 4), byte for byte, with the line
// feeds inside StringToSign and CanonicalRequest that are part of it.
const erE1Body = `<?xml version="1.0" encoding="UTF-8"?>
<Error><Code>SignatureDoesNotMatch</Code><Message>The request signature we calculated does not match the signature you provided. Check your key and signing method.</Message><AWSAccessKeyId>AKIAIOSFODNN7EXAMPLE</AWSAccessKeyId><StringToSign>AWS4-HMAC-SHA256
20130524T000000Z
20130524/us-east-1/s3/aws4_request
7344ae5b7ee6c3e7e6b0fe0640412a37625d1fbfff95c48bbb2dc43964946972</StringToSign><SignatureProvided>f0e8bdb87c964420e857bd35b5d6ed310bd44f0170aba48dd91039c6036bdb41</SignatureProvided><StringToSignBytes>41 57 53 34 2d 48 4d 41 43 2d 53 48 41 32 35 36 0a 32 30 31 33</StringToSignBytes><CanonicalRequest>GET
/test.txt

host:examplebucket.s3.amazonaws.com
range:bytes=0-9
x-amz-content-sha256:e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855
x-amz-date:20130524T000000Z

host;range;x-amz-content-sha256;x-amz-date
e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855</CanonicalRequest><CanonicalRequestBytes>47 45 54 0a 2f 74 65 73 74 2e 74 78 74 0a</CanonicalRequestBytes><RequestId>4442587FB7D0A2F9</RequestId><HostId>nDJ1VbXTlz0DMpDYbm3HiK+0GmFMx2BUNE+QR0c3qBUnoLXoyRYZrQ5c4IizS/ccq0R3Cmsghmk=</HostId></Error>`

// erE1Absent is the strings ADR 0037 section 4 says E1's text holds none of.
var erE1Absent = []string{
	"AKIAIOSFODNN7EXAMPLE",
	"AWS4-HMAC-SHA256",
	"20130524/us-east-1/s3/aws4_request",
	"7344ae5b",
	"f0e8bdb8",
	"x-amz-date",
	"examplebucket",
	"41 57 53 34",
}

// erWireBody is the body the wiring test's server answers every request with
// (ADR 0037 section 9, "The wiring"): an S3 error document with the code
// SignatureDoesNotMatch that echoes the credentials in fields section 3
// keeps (Message holds the access key ID, Resource the secret key, RequestId
// the session token) and in fields it never shows (AWSAccessKeyId, and a
// multi-line StringToSign starting AWS4-HMAC-SHA256).
const erWireBody = `<?xml version="1.0" encoding="UTF-8"?>
<Error><Code>SignatureDoesNotMatch</Code>` +
	`<Message>The signature for access key ID ` + erAccessKey + ` does not match.</Message>` +
	`<AWSAccessKeyId>` + erAccessKey + `</AWSAccessKeyId>` +
	"<StringToSign>AWS4-HMAC-SHA256\n20261207T000000Z\n20261207/us-east-1/s3/aws4_request\n7344ae5b7ee6c3e7e6b0fe0640412a37625d1fbfff95c48bbb2dc43964946972</StringToSign>" +
	`<Resource>/b/` + erSecretKey + `</Resource>` +
	`<RequestId>` + erSessionToken + `</RequestId>` +
	`</Error>`

// erCtx returns a context that ends after erBound and is cancelled when the
// test ends.
func erCtx(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), erBound)
	t.Cleanup(cancel)
	return ctx
}

// erResp builds resp as ADR 0037 section 9 says the tests do.
func erResp(status int, h http.Header, body string) *http.Response {
	return &http.Response{StatusCode: status, Header: h, Body: io.NopCloser(strings.NewReader(body))}
}

// erHeader returns a non-nil header holding the given name, value pairs.
func erHeader(kv ...string) http.Header {
	h := http.Header{}
	for i := 0; i+1 < len(kv); i += 2 {
		h.Set(kv[i], kv[i+1])
	}
	return h
}

// erCheckAbsent fails the test for every non-empty string of absent that
// text contains. An empty string is skipped, since every text contains it.
func erCheckAbsent(t *testing.T, text string, absent []string) {
	t.Helper()
	for _, s := range absent {
		if s != "" && strings.Contains(text, s) {
			t.Errorf("error text %q contains %q, which it must not", text, s)
		}
	}
}

// erE13Body is E13's body: <Error><Code>InvalidArgument</Code>, the one
// element given, and </Error> (ADR 0037 section 4).
func erE13Body(elem string) string {
	return "<Error><Code>InvalidArgument</Code>" + elem + "</Error>"
}

// erExample is one row of ADR 0037 section 4.
type erExample struct {
	name     string
	status   int
	header   http.Header
	method   string
	key      string
	body     string
	withhold []string
	want     string
	absent   []string
}

// erExamples returns E1 to E14 (ADR 0037 section 4), every row.
func erExamples() []erExample {
	// E5's Message: the six lines GET, /root, an empty line,
	// host:127.0.0.1:9000, x-amz-date:20130524T000000Z and host;x-amz-date,
	// joined by line feeds.
	e5Message := "GET\n/root\n\nhost:127.0.0.1:9000\nx-amz-date:20130524T000000Z\nhost;x-amz-date"

	// E10's bodies; <n> is the body's length in bytes, except for the
	// 100,000-byte body, of which at most 65,536 bytes are read.
	e10HTML := `<html><head><title>502 Bad Gateway</title></head><body><h1>502 Bad Gateway</h1></body></html>`
	e10JSON := `{"error":"SignatureDoesNotMatch","accessKeyId":"AKIAIOSFODNN7EXAMPLE"}`
	e10Unterminated := `<Error><Code>SignatureDoesNotMatch</Code><Message>unterminated`
	e10Fault := `<Fault><Code>InvalidArgument</Code><Message>m</Message></Fault>`
	e10Large := strings.Repeat("x", 100000)
	notShown := func(n int) string {
		return "error body not shown (" + strconv.Itoa(n) + " bytes, not an S3 error document)"
	}

	// E13's values.
	e13Message := "store: GET root: HTTP 400 InvalidArgument: "
	e13Resource := "store: GET root: HTTP 400 InvalidArgument ("
	eAcute := "é"

	return []erExample{
		// E1. AWS, SignatureDoesNotMatch.
		{
			"E1", 403, nil, "GET", "chunks/7f/3a",
			erE1Body,
			[]string{erAccessKey, erSecretKey, ""},
			"store: GET chunks/7f/3a: HTTP 403 SignatureDoesNotMatch: The request signature we calculated does not match the signature you provided. Check your key and signing method. (request id 4442587FB7D0A2F9, host id nDJ1VbXTlz0DMpDYbm3HiK+0GmFMx2BUNE+QR0c3qBUnoLXoyRYZrQ5c4IizS/ccq0R3Cmsghmk=)",
			append([]string{erSecretKey}, erE1Absent...),
		},
		// E2. MinIO, SignatureDoesNotMatch.
		{
			"E2", 403, nil, "PUT", "root",
			`<?xml version="1.0" encoding="UTF-8"?>
<Error><Code>SignatureDoesNotMatch</Code><Message>The request signature we calculated does not match the signature you provided. Check your key and signing method.</Message><Key>root</Key><BucketName>strata-test</BucketName><Resource>/strata-test/root</Resource><Region>us-east-1</Region><RequestId>187D5C3A9B2E4F01</RequestId><HostId>dd9025bab4ad464b049177c95eb6ebf374d3b3fd1af9251148b658df7ac2e3e8</HostId></Error>`,
			[]string{"strata-access", "strata-secret"},
			"store: PUT root: HTTP 403 SignatureDoesNotMatch: The request signature we calculated does not match the signature you provided. Check your key and signing method. (region us-east-1, resource /strata-test/root, request id 187D5C3A9B2E4F01, host id dd9025bab4ad464b049177c95eb6ebf374d3b3fd1af9251148b658df7ac2e3e8)",
			nil,
		},
		// E3. A credential in Message.
		{
			"E3", 403, nil, "GET", "root",
			`<Error><Code>InvalidAccessKeyId</Code><Message>The access key ID AKIAIOSFODNN7EXAMPLE does not exist in our records.</Message><RequestId>R3REQ</RequestId></Error>`,
			[]string{erAccessKey},
			"store: GET root: HTTP 403 InvalidAccessKeyId: [redacted] (request id R3REQ)",
			[]string{erAccessKey},
		},
		// E4. A string to sign on one line in Message.
		{
			"E4", 403, nil, "GET", "root",
			`<Error><Code>SignatureDoesNotMatch</Code><Message>Signature mismatch; string to sign: AWS4-HMAC-SHA256 20130524T000000Z 20130524/us-east-1/s3/aws4_request 7344ae5b7ee6c3e7e6b0fe0640412a37625d1fbfff95c48bbb2dc43964946972</Message></Error>`,
			nil,
			"store: GET root: HTTP 403 SignatureDoesNotMatch: [redacted]",
			[]string{"AWS4-HMAC-SHA256", "20130524/us-east-1/s3/aws4_request", "7344ae5b", "string to sign"},
		},
		// E5. A canonical request in Message: as E4, with the six-line
		// Message; the same text as E4.
		{
			"E5", 403, nil, "GET", "root",
			"<Error><Code>SignatureDoesNotMatch</Code><Message>" + e5Message + "</Message></Error>",
			nil,
			"store: GET root: HTTP 403 SignatureDoesNotMatch: [redacted]",
			[]string{"x-amz-date", "host;x-amz-date", "127.0.0.1:9000", "\n"},
		},
		// E6. A session token in RequestId.
		{
			"E6", 400, nil, "GET", "root",
			`<Error><Code>ExpiredToken</Code><Message>The provided token has expired.</Message><RequestId>FwoGZXIvYXdzEXAMPLESESSIONTOKEN</RequestId></Error>`,
			[]string{erAccessKey, erSecretKey, erSessionToken},
			"store: GET root: HTTP 400 ExpiredToken: The provided token has expired. (request id [redacted])",
			[]string{erAccessKey, erSecretKey, erSessionToken},
		},
		// E7. Empty strings in withhold match nothing.
		{
			"E7", 403, nil, "DELETE", "snapshots/0000000001",
			`<Error><Code>AccessDenied</Code><Message>Access Denied</Message></Error>`,
			[]string{"", ""},
			"store: DELETE snapshots/0000000001: HTTP 403 AccessDenied: Access Denied",
			nil,
		},
		// E8. The order of the extras.
		{
			"E8", 301, nil, "GET", "k",
			`<Error><Code>PermanentRedirect</Code><Message>M</Message><HostId>H</HostId><RequestId>Q</RequestId><Resource>/b/k</Resource><ServerTime>2026-12-07T10:00:00Z</ServerTime><Endpoint>b.s3.eu-west-1.amazonaws.com</Endpoint><Region>eu-west-1</Region></Error>`,
			nil,
			"store: GET k: HTTP 301 PermanentRedirect: M (region eu-west-1, endpoint b.s3.eu-west-1.amazonaws.com, server time 2026-12-07T10:00:00Z, resource /b/k, request id Q, host id H)",
			nil,
		},
		// E9. A region mismatch.
		{
			"E9", 400, nil, "GET", "?list-type=2",
			`<Error><Code>AuthorizationHeaderMalformed</Code><Message>The authorization header is malformed; the region 'us-east-1' is wrong; expecting 'eu-west-1'</Message><Region>eu-west-1</Region><RequestId>R10REQ</RequestId><HostId>R10HOST</HostId></Error>`,
			nil,
			"store: GET ?list-type=2: HTTP 400 AuthorizationHeaderMalformed: The authorization header is malformed; the region 'us-east-1' is wrong; expecting 'eu-west-1' (region eu-west-1, request id R10REQ, host id R10HOST)",
			nil,
		},
		// E10. Not an S3 error document, row 1: an HTML page.
		{
			"E10/html", 502, nil, "PUT", "root",
			e10HTML,
			nil,
			"store: PUT root: HTTP 502 Bad Gateway: " + notShown(len(e10HTML)),
			nil,
		},
		// E10, row 2: a JSON error holding the access key ID.
		{
			"E10/json", 403, nil, "GET", "root",
			e10JSON,
			[]string{erAccessKey},
			"store: GET root: HTTP 403 Forbidden: " + notShown(len(e10JSON)),
			[]string{erAccessKey},
		},
		// E10, row 3: an unterminated document.
		{
			"E10/unterminated", 403, nil, "GET", "root",
			e10Unterminated,
			nil,
			"store: GET root: HTTP 403 Forbidden: " + notShown(len(e10Unterminated)),
			nil,
		},
		// E10, row 4: a well-formed document whose root is not Error.
		{
			"E10/fault", 400, nil, "GET", "root",
			e10Fault,
			nil,
			"store: GET root: HTTP 400 Bad Request: " + notShown(len(e10Fault)),
			nil,
		},
		// E10, row 5: 100,000 bytes of x, of which 65,536 are read.
		{
			"E10/large", 400, nil, "GET", "root",
			e10Large,
			nil,
			"store: GET root: HTTP 400 Bad Request: error body not shown (65536 bytes, not an S3 error document)",
			nil,
		},
		// E11. No body, as from Head, row 1: both request-ID headers.
		{
			"E11/headers", 403, erHeader("X-Amz-Request-Id", "R11REQ", "X-Amz-Id-2", "R11HOST"), "HEAD", "k",
			"",
			nil,
			"store: HEAD k: HTTP 403 Forbidden (request id R11REQ, host id R11HOST)",
			nil,
		},
		// E11, row 2: resp.Header nil.
		{
			"E11/nil-header", 403, nil, "HEAD", "k",
			"",
			nil,
			"store: HEAD k: HTTP 403 Forbidden",
			nil,
		},
		// E11, row 3: a status with no status text, and no header.
		{
			"E11/499", 499, http.Header{}, "HEAD", "k",
			"",
			nil,
			"store: HEAD k: HTTP 499",
			nil,
		},
		// E12. A document without a code or a message, row 1.
		{
			"E12/no-code", 400, nil, "GET", "root",
			`<Error><Message>Bad thing</Message></Error>`,
			nil,
			"store: GET root: HTTP 400 Bad Request: Bad thing",
			nil,
		},
		// E12, row 2: a code that trims to empty.
		{
			"E12/blank-code", 400, nil, "GET", "root",
			`<Error><Code>  </Code></Error>`,
			nil,
			"store: GET root: HTTP 400 Bad Request",
			nil,
		},
		// E13. Lengths, row 1: Message of 256 a, whole.
		{
			"E13/message-256", 400, nil, "GET", "root",
			erE13Body("<Message>" + strings.Repeat("a", 256) + "</Message>"),
			nil,
			e13Message + strings.Repeat("a", 256),
			nil,
		},
		// E13, row 2: Message of 300 a, cut to 256 a then "...".
		{
			"E13/message-300", 400, nil, "GET", "root",
			erE13Body("<Message>" + strings.Repeat("a", 300) + "</Message>"),
			nil,
			e13Message + strings.Repeat("a", 256) + "...",
			nil,
		},
		// E13, row 3: Message of a then 150 U+00E9 (301 bytes), cut on a rune
		// boundary to a then 127 U+00E9 (255 bytes) then "...".
		{
			"E13/message-runes", 400, nil, "GET", "root",
			erE13Body("<Message>a" + strings.Repeat(eAcute, 150) + "</Message>"),
			nil,
			e13Message + "a" + strings.Repeat(eAcute, 127) + "...",
			nil,
		},
		// E13, row 4: Resource of 200 r, cut to 128 r then "...", inside the
		// extras.
		{
			"E13/resource-200", 400, nil, "GET", "root",
			erE13Body("<Resource>" + strings.Repeat("r", 200) + "</Resource>"),
			nil,
			e13Resource + "resource " + strings.Repeat("r", 128) + "...)",
			nil,
		},
		// E13, row 5: a credential that straddles the 256-byte limit is
		// withheld whole, since redaction is judged before cutting.
		{
			"E13/straddle", 400, nil, "GET", "root",
			erE13Body("<Message>" + strings.Repeat("a", 250) + erAccessKey + "</Message>"),
			[]string{erAccessKey},
			e13Message + "[redacted]",
			[]string{erAccessKey, "AKIAIO"},
		},
		// E14. The document's request ID wins over the header's; the host
		// ID, absent from the document, comes from the header.
		{
			"E14", 403, erHeader("X-Amz-Request-Id", "HDRREQ", "X-Amz-Id-2", "HDRHOST"), "GET", "root",
			`<Error><Code>AccessDenied</Code><RequestId>DOCREQ</RequestId></Error>`,
			nil,
			"store: GET root: HTTP 403 AccessDenied (request id DOCREQ, host id HDRHOST)",
			nil,
		},
	}
}

// ADR 0037 section 4, E1 to E14, as section 9 "The text" pins them; and
// section 3, "The error wraps nothing."
func TestErExamples(t *testing.T) {
	for _, ex := range erExamples() {
		t.Run(ex.name, func(t *testing.T) {
			err := errorFor(ex.method, ex.key, erResp(ex.status, ex.header, ex.body), ex.withhold)
			if err == nil {
				t.Fatalf("errorFor(%q, %q, HTTP %d) = nil, want an error", ex.method, ex.key, ex.status)
			}
			got := err.Error()
			if got != ex.want {
				t.Errorf("errorFor(%q, %q, HTTP %d) text:\n got: %q\nwant: %q", ex.method, ex.key, ex.status, got, ex.want)
			}
			if inner := errors.Unwrap(err); inner != nil {
				t.Errorf("errorFor(%q, %q, HTTP %d) wraps %v; ADR 0037 section 3 says the error wraps nothing", ex.method, ex.key, ex.status, inner)
			}
			erCheckAbsent(t, got, ex.withhold)
			erCheckAbsent(t, got, ex.absent)
		})
	}
}

// ADR 0037 section 9, "The classification", and section 2: every row gives an
// error for which errors.Is holds with the sentinel named, whatever withhold
// is, a credential-bearing body included.
func TestErClassification(t *testing.T) {
	rows := []struct {
		name     string
		status   int
		body     string
		sentinel error
	}{
		{"404-empty", 404, "", ErrNotFound},
		{"404-E1", 404, erE1Body, ErrNotFound},
		{"400-NoSuchKey", 400, `<Error><Code>NoSuchKey</Code></Error>`, ErrNotFound},
		{"400-NoSuchBucket", 400, `<Error><Code>NoSuchBucket</Code></Error>`, ErrNotFound},
		// The root element does not constrain the classification (section 2).
		{"400-Fault-NoSuchKey", 400, `<Fault><Code>NoSuchKey</Code></Fault>`, ErrNotFound},
		{"412-empty", 412, "", ErrPrecondition},
		{"409-empty", 409, "", ErrPrecondition},
		{"400-PreconditionFailed", 400, `<Error><Code>PreconditionFailed</Code></Error>`, ErrPrecondition},
		{"400-ConditionalRequestConflict", 400, `<Error><Code>ConditionalRequestConflict</Code></Error>`, ErrPrecondition},
		{"501-E1", 501, erE1Body, ErrUnsupported},
	}
	withholds := []struct {
		name     string
		withhold []string
	}{
		{"nil", nil},
		{"credentials", []string{erAccessKey, erSecretKey, erSessionToken}},
	}
	for _, row := range rows {
		for _, w := range withholds {
			t.Run(row.name+"/"+w.name, func(t *testing.T) {
				err := errorFor("GET", "root", erResp(row.status, nil, row.body), w.withhold)
				if !errors.Is(err, row.sentinel) {
					t.Errorf("errorFor(HTTP %d, body %.40q...) = %v, want an error that is %v", row.status, row.body, err, row.sentinel)
				}
			})
		}
	}
}

// erCloser is a response body that records whether it was closed.
type erCloser struct {
	r      io.Reader
	closed bool
}

func (c *erCloser) Read(p []byte) (int, error) { return c.r.Read(p) }

func (c *erCloser) Close() error {
	c.closed = true
	return nil
}

// ADR 0037 section 9, "The read", and section 2 ("reads at most 65,536 bytes
// of resp.Body, and closes it"): errorFor closes the body for a sentinel
// answer and for a described one alike.
func TestErClosesBody(t *testing.T) {
	t.Run("sentinel-404", func(t *testing.T) {
		body := &erCloser{r: strings.NewReader("")}
		resp := &http.Response{StatusCode: 404, Body: body}
		err := errorFor("GET", "root", resp, []string{erAccessKey})
		if !errors.Is(err, ErrNotFound) {
			t.Errorf("errorFor(HTTP 404) = %v, want ErrNotFound", err)
		}
		if !body.closed {
			t.Errorf("errorFor(HTTP 404) did not close resp.Body")
		}
	})
	t.Run("described-E1", func(t *testing.T) {
		body := &erCloser{r: strings.NewReader(erE1Body)}
		resp := &http.Response{StatusCode: 403, Body: body}
		err := errorFor("GET", "chunks/7f/3a", resp, []string{erAccessKey, erSecretKey, ""})
		if err == nil {
			t.Errorf("errorFor(E1) = nil, want an error")
		}
		if !body.closed {
			t.Errorf("errorFor(E1) did not close resp.Body")
		}
	})
}

// ADR 0037 section 9, "The wiring": over a server that answers every request
// 403 with a document echoing the credentials, every method of an *S3 made by
// NewS3 returns an error that names its method, key, status and code (Head:
// the status text) and holds none of the three credentials and not
// AWS4-HMAC-SHA256. That shows section 1's rule that each call of errorFor
// passes the S3's own credentials, for the calls it reaches.
func TestErWiring(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/xml")
		if r.Method == http.MethodHead {
			w.Header().Set("X-Amz-Request-Id", erSessionToken)
			w.WriteHeader(http.StatusForbidden)
			return
		}
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(erWireBody))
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

	calls := []struct {
		name   string
		method string
		key    string
		want   string
		call   func(ctx context.Context, key string) error
	}{
		{"Get", "GET", "obj/get", "SignatureDoesNotMatch", func(ctx context.Context, key string) error {
			_, err := s.Get(ctx, key)
			return err
		}},
		{"GetWithETag", "GET", "obj/get-with-etag", "SignatureDoesNotMatch", func(ctx context.Context, key string) error {
			_, _, err := s.GetWithETag(ctx, key)
			return err
		}},
		{"GetRange", "GET", "obj/get-range", "SignatureDoesNotMatch", func(ctx context.Context, key string) error {
			_, err := s.GetRange(ctx, key, 0, 16)
			return err
		}},
		{"Put", "PUT", "obj/put", "SignatureDoesNotMatch", func(ctx context.Context, key string) error {
			return s.Put(ctx, key, []byte("data"))
		}},
		{"PutIfMatch/no-etag", "PUT", "obj/put-if-match-none", "SignatureDoesNotMatch", func(ctx context.Context, key string) error {
			_, err := s.PutIfMatch(ctx, key, []byte("data"), "")
			return err
		}},
		{"PutIfMatch/etag", "PUT", "obj/put-if-match-abc", "SignatureDoesNotMatch", func(ctx context.Context, key string) error {
			_, err := s.PutIfMatch(ctx, key, []byte("data"), "abc")
			return err
		}},
		{"Delete", "DELETE", "obj/delete", "SignatureDoesNotMatch", func(ctx context.Context, key string) error {
			return s.Delete(ctx, key)
		}},
		// List passes the key ?list-type=2 (ADR 0037 section 4, E9).
		{"List", "GET", "?list-type=2", "SignatureDoesNotMatch", func(ctx context.Context, key string) error {
			_, err := s.List(ctx, "obj/", "", 10)
			return err
		}},
		// Head's response carries no body; the server sets X-Amz-Request-Id
		// to the session token instead.
		{"Head", "HEAD", "obj/head", "Forbidden", func(ctx context.Context, key string) error {
			_, err := s.Head(ctx, key)
			return err
		}},
	}

	for _, c := range calls {
		t.Run(c.name, func(t *testing.T) {
			err := c.call(erCtx(t), c.key)
			if err == nil {
				t.Fatalf("%s(%q) against a server answering 403 = nil error, want an error", c.name, c.key)
			}
			text := err.Error()
			erCheckAbsent(t, text, []string{erAccessKey, erSecretKey, erSessionToken, "AWS4-HMAC-SHA256"})
			for _, want := range []string{c.method, c.key, "403", c.want} {
				if !strings.Contains(text, want) {
					t.Errorf("%s(%q) error text %q does not contain %q", c.name, c.key, text, want)
				}
			}
		})
	}
}
