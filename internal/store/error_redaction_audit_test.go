package store

// Tests of ADR 0037's revision
// (docs/adr/0037-an-s3-error-is-reported-by-its-named-fields-never-its-body.md),
// written without reading the implementation, from section 3 (Keeping a
// value, step 4; Keeping the whole; A listing that does not parse), section 4
// (E15 to E19) and section 9 ("The text", "The listing").
//
// Covered:
//   - TestEraExamples: ADR 0037 section 4, E15 to E18, every row. err.Error()
//     equals the text given, byte for byte; the error wraps nothing (section
//     3); the text holds none of the strings withheld or listed (section 9,
//     "The text"); and the text is valid UTF-8 whose every rune is printable
//     (section 3, Keeping a value, step 4).
//   - TestEraListParse: ADR 0037 section 4, E19, every row and its contrast
//     body, as section 9 "The listing" pins them: a 200 listing that does not
//     parse gives a fixed text that names only its length, wraps nothing and
//     holds nothing from the body (section 3, A listing that does not parse).
//
// Helpers reused from error_redaction_test.go: erAccessKey, erSecretKey,
// erSessionToken, erCtx, erResp, erHeader and erCheckAbsent.
//
// Safety: every fake server is an httptest.Server closed by cleanup and answers
// 200 only, never a 5xx or 429, which the client retries after a wait (section
// 9); every store call runs under erCtx's context; there is no sleep.

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"
)

// eraExample is one row of ADR 0037 section 4, E15 to E18. A zero status
// means 403, an empty method GET and an empty key root (section 4: "Status
// 403, GET root unless the row says otherwise").
type eraExample struct {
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

// eraE16Message is E16's body with the given character inside the Message
// (ADR 0037 section 4, E16, rows 1 to 5).
func eraE16Message(c string) string {
	return "<Error><Code>AccessDenied</Code><Message>Access" + c + "Denied</Message></Error>"
}

// eraCP returns the UTF-8 encoding of one code point. Fixtures build
// their non-ASCII characters with it so the source stays pure ASCII.
func eraCP(cp rune) string { return string(cp) }

// eraExamples returns E15 to E18 (ADR 0037 section 4), every row.
func eraExamples() []eraExample {
	e16Want := "store: GET root: HTTP 403 AccessDenied: [redacted]"
	e18Want := "store: GET root: HTTP 403 Forbidden: [redacted]"
	e18Body1 := `<Error><Code>X</Code><Region>AKIAIOSF</Region><Endpoint>ODNN7EXAMPLE</Endpoint></Error>`
	split := []string{"AKIAIOSF", "ODNN7EXAMPLE"}
	ak := []string{erAccessKey}

	return []eraExample{
		// E15. A root in S3's namespace is still an S3 error document.
		{
			name: "E15",
			body: `<Error xmlns="http://s3.amazonaws.com/doc/2006-03-01/"><Code>AccessDenied</Code><Message>m</Message></Error>`,
			want: "store: GET root: HTTP 403 AccessDenied: m",
		},
		// E16. Characters that are not printable (section 3, step 4).
		{
			name:   "E16/rlo",
			body:   eraE16Message(eraCP(0x202E)),
			want:   e16Want,
			absent: []string{eraCP(0x202E)},
		},
		{
			name:   "E16/lri",
			body:   eraE16Message(eraCP(0x2066)),
			want:   e16Want,
			absent: []string{eraCP(0x2066)},
		},
		{
			name:   "E16/zwsp",
			body:   eraE16Message(eraCP(0x200B)),
			want:   e16Want,
			absent: []string{eraCP(0x200B)},
		},
		{
			name:   "E16/ls",
			body:   eraE16Message(eraCP(0x2028)),
			want:   e16Want,
			absent: []string{eraCP(0x2028)},
		},
		{
			name:   "E16/nbsp",
			body:   eraE16Message(eraCP(0xA0)),
			want:   e16Want,
			absent: []string{eraCP(0xA0)},
		},
		{
			name:   "E16/code",
			body:   "<Error><Code>Access" + eraCP(0x202E) + "Denied</Code><Message>m</Message></Error>",
			want:   "store: GET root: HTTP 403 [redacted]: m",
			absent: []string{eraCP(0x202E)},
		},
		{
			name:   "E16/region",
			body:   "<Error><Code>AccessDenied</Code><Message>m</Message><Region>eu" + eraCP(0x202E) + "west-1</Region></Error>",
			want:   "store: GET root: HTTP 403 AccessDenied: m (region [redacted])",
			absent: []string{eraCP(0x202E), "west-1"},
		},
		{
			name:   "E16/header",
			method: "HEAD",
			key:    "k",
			header: erHeader("X-Amz-Request-Id", "R"+eraCP(0x202E)+"Q"),
			want:   "store: HEAD k: HTTP 403 Forbidden (request id [redacted])",
			absent: []string{eraCP(0x202E)},
		},
		// A letter outside ASCII is printable and is shown.
		{
			name: "E16/letters",
			body: "<Error><Code>AccessDenied</Code><Message>Acc" + eraCP(0xE8) + "s refus" + eraCP(0xE9) + "</Message></Error>",
			want: "store: GET root: HTTP 403 AccessDenied: Acc" + eraCP(0xE8) + "s refus" + eraCP(0xE9),
		},
		// E17. A header that is not UTF-8.
		{
			name:   "E17/request-id",
			method: "HEAD",
			key:    "k",
			header: erHeader("X-Amz-Request-Id", "R\xffQ"),
			want:   "store: HEAD k: HTTP 403 Forbidden (request id [redacted])",
			absent: []string{"\xff"},
		},
		{
			name:   "E17/both",
			method: "HEAD",
			key:    "k",
			header: erHeader("X-Amz-Request-Id", "R\xffQ", "X-Amz-Id-2", "H17HOST"),
			want:   "store: HEAD k: HTTP 403 Forbidden (request id [redacted], host id H17HOST)",
			absent: []string{"\xff"},
		},
		// E18. A credential split across values (Keeping the whole).
		{
			name:     "E18/1",
			body:     e18Body1,
			withhold: ak,
			want:     e18Want,
			absent:   split,
		},
		{
			name:     "E18/2",
			body:     `<Error><Code>AKIAIOSF</Code><Message>ODNN7EXAMPLE</Message><RequestId>R18</RequestId></Error>`,
			withhold: ak,
			want:     e18Want,
			absent:   []string{"AKIAIOSF", "ODNN7EXAMPLE", "R18"},
		},
		// The endpoint is withheld at step 4 and adds nothing to J.
		{
			name:     "E18/3",
			body:     "<Error><Code>AccessDenied</Code><Region>AKIAIOSF</Region><Endpoint>e" + eraCP(0x202E) + "e</Endpoint><ServerTime>ODNN7EXAMPLE</ServerTime></Error>",
			withhold: ak,
			want:     e18Want,
			absent:   split,
		},
		{
			name:     "E18/4",
			body:     `<Error><Code>AccessDenied</Code><Resource>AKIAIOSF</Resource></Error>`,
			header:   erHeader("X-Amz-Request-Id", "ODNN7EXAMPLE"),
			withhold: ak,
			want:     e18Want,
			absent:   split,
		},
		// The 259-byte Message is cut to 250 a and AKIAIO; the Region holds
		// the rest.
		{
			name:     "E18/5",
			status:   400,
			body:     "<Error><Code>InvalidArgument</Code><Message>" + strings.Repeat("a", 250) + "AKIAIOXYZ</Message><Region>SFODNN7EXAMPLE</Region></Error>",
			withhold: ak,
			want:     "store: GET root: HTTP 400 Bad Request: [redacted]",
			absent:   []string{"AKIAIO", "SFODNN7EXAMPLE", "aaaa"},
		},
		// AWS4-HMAC-SHA256 split across values, withhold nil.
		{
			name:   "E18/6",
			body:   `<Error><Code>SignatureDoesNotMatch</Code><Message>AWS4-HMAC</Message><Resource>-SHA256</Resource></Error>`,
			want:   e18Want,
			absent: []string{"AWS4-HMAC", "SHA256", "SignatureDoesNotMatch"},
		},
		{
			name:     "E18/7",
			method:   "HEAD",
			key:      "k",
			header:   erHeader("X-Amz-Request-Id", "AKIAIOSF", "X-Amz-Id-2", "ODNN7EXAMPLE"),
			withhold: ak,
			want:     "store: HEAD k: HTTP 403 Forbidden: [redacted]",
			absent:   split,
		},
		// A status with no status text: the fallback has no <statustext>.
		{
			name:     "E18/8",
			status:   499,
			body:     e18Body1,
			withhold: ak,
			want:     "store: GET root: HTTP 499: [redacted]",
			absent:   split,
		},
		// The Message is cut to 256 a; the cut-away AKIAIOSF stays out of J, so
		// the region's ODNN7EXAMPLE alone spells nothing and the full text is shown.
		{
			name:     "E18/9",
			status:   400,
			body:     "<Error><Code>InvalidArgument</Code><Message>" + strings.Repeat("a", 256) + "AKIAIOSF</Message><Region>ODNN7EXAMPLE</Region></Error>",
			withhold: ak,
			want:     "store: GET root: HTTP 400 InvalidArgument: " + strings.Repeat("a", 256) + "... (region ODNN7EXAMPLE)",
			absent:   []string{"AKIAIOSF", "[redacted]", "Bad Request", strings.Repeat("a", 257)},
		},
	}
}

// ADR 0037 section 4, E15 to E18, as section 9 "The text" pins them; section
// 3, "The error wraps nothing"; and section 3 step 4: nothing that is not
// printable, and nothing that is not UTF-8, reaches the text.
func TestEraExamples(t *testing.T) {
	for _, ex := range eraExamples() {
		t.Run(ex.name, func(t *testing.T) {
			status, method, key := ex.status, ex.method, ex.key
			if status == 0 {
				status = 403
			}
			if method == "" {
				method = "GET"
			}
			if key == "" {
				key = "root"
			}
			err := errorFor(method, key, erResp(status, ex.header, ex.body), ex.withhold)
			if err == nil {
				t.Fatalf("errorFor(%q, %q, HTTP %d) = nil, want an error", method, key, status)
			}
			text := err.Error()
			if text != ex.want {
				t.Errorf("errorFor(%q, %q, HTTP %d) text:\n got: %q\nwant: %q", method, key, status, text, ex.want)
			}
			if inner := errors.Unwrap(err); inner != nil {
				t.Errorf("errorFor(%q, %q, HTTP %d) wraps %v; ADR 0037 section 3 says the error wraps nothing", method, key, status, inner)
			}
			erCheckAbsent(t, text, ex.withhold)
			erCheckAbsent(t, text, ex.absent)
			if !utf8.ValidString(text) {
				t.Errorf("error text %q is not valid UTF-8", text)
			}
			for _, r := range text {
				if !unicode.IsPrint(r) {
					t.Errorf("error text %q holds the rune %U, which is not printable", text, r)
				}
			}
		})
	}
}

// eraListServer starts a server that answers every request with status 200,
// Content-Type application/xml and body, closed by cleanup, and returns an
// *S3 made by NewS3 against it with path-style addressing, bucket b and the
// three credentials (ADR 0037 section 9, "The listing" and "The wiring").
func eraListServer(t *testing.T, body string) *S3 {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/xml")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(body))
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
	return s
}

// ADR 0037 section 4, E19, as section 9 "The listing" pins it; and section 3,
// A listing that does not parse: the text is fixed, names the byte count,
// wraps nothing, and holds nothing from the body.
func TestEraListParse(t *testing.T) {
	rows := []struct {
		name string
		body string
		n    int
	}{
		{"syntax-element", `<AKIAIOSFODNN7EXAMPLE></x>`, 26},
		{"syntax-entity", `<a>&AKIAIOSFODNN7EXAMPLE;</a>`, 29},
		{"strconv-size", `<ListBucketResult><Contents><Key>k</Key><Size>AKIAIOSFODNN7EXAMPLE</Size></Contents></ListBucketResult>`, 103},
		{"empty", "", 0},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			if len(row.body) != row.n {
				t.Fatalf("fixture: body is %d bytes, want %d", len(row.body), row.n)
			}
			s := eraListServer(t, row.body)
			objs, err := s.List(erCtx(t), "", "", 0)
			if err == nil {
				t.Fatalf("List over a body that does not parse = %v, nil error; want an error", objs)
			}
			text := err.Error()
			want := "store: parse listing: body not shown (" + strconv.Itoa(row.n) + " bytes, not a ListObjectsV2 result)"
			if text != want {
				t.Errorf("List error text:\n got: %q\nwant: %q", text, want)
			}
			if inner := errors.Unwrap(err); inner != nil {
				t.Errorf("List error wraps %v; ADR 0037 section 3 says it wraps nothing", inner)
			}
			if len(objs) != 0 {
				t.Errorf("List returned %d objects with its error, want 0", len(objs))
			}
			erCheckAbsent(t, text, []string{erAccessKey, "XML syntax error"})
		})
	}

	// The contrast body parses and gives one object, as at 3141264.
	t.Run("contrast", func(t *testing.T) {
		s := eraListServer(t, `<ListBucketResult><IsTruncated>false</IsTruncated><Contents><Key>k1</Key><Size>3</Size><ETag>"e1"</ETag></Contents></ListBucketResult>`)
		objs, err := s.List(erCtx(t), "", "", 0)
		if err != nil {
			t.Fatalf("List over a valid listing: %v", err)
		}
		if len(objs) != 1 {
			t.Fatalf("List returned %d objects (%v), want 1", len(objs), objs)
		}
		if objs[0].Key != "k1" || objs[0].Size != 3 || objs[0].ETag != "e1" {
			t.Errorf("List returned %+v, want Key k1, Size 3, ETag e1", objs[0])
		}
	})
}
