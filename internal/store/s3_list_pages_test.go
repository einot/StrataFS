package store

// Clean-room tests of ADR 0039 section 10, "What List promises, and how S3.List
// keeps it" (docs/adr/0039-a-filesystem-is-created-only-in-an-empty-bucket.md),
// written from that section's contract, its steps 1 to 9 and its test surface,
// items 1 to 11, 13 and 14, without reading the implementation. Item 12, ADR
// 0037's E19 and its contrast, stays in TestEraListParse, unchanged.
//
// Every test drives S3.List over a real socket: an httptest.Server whose
// handler answers each listing request with a page from a script, chosen by
// the request's continuation-token query value (absent means the first page).
// The *S3 comes from NewS3 with path-style addressing, bucket b and region
// us-east-1, so a listing request is a GET of /b whose query has list-type=2.
//
// Safety: every server is closed by cleanup; no script answers 5xx or 429,
// which the client retries after a wait; a request the script does not name is
// answered 400 and recorded, so a wrong request shows up as a wrong count;
// every List runs under erCtx's bounded context; there is no sleep. Items 13
// and 14 alone get no response, which the client retries with backoff, so
// each of them takes about 1.4 s.

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
)

// pgPage is one scripted answer: a status and a body.
type pgPage struct {
	status int
	body   string
}

// pgOK is a 200 answer with body.
func pgOK(body string) pgPage { return pgPage{status: http.StatusOK, body: body} }

// pgReq is one request the server received.
type pgReq struct {
	method string
	path   string
	query  url.Values
}

func (r pgReq) String() string {
	return fmt.Sprintf("%s %s?%s", r.method, r.path, r.query.Encode())
}

// pgServer answers listing requests from a script keyed by continuation-token
// value, with "" standing for a request that carries no token.
type pgServer struct {
	mu    sync.Mutex
	reqs  []pgReq
	pages map[string]pgPage
}

// pgUnscripted is the body of the 400 a request outside the script gets.
const pgUnscripted = `<?xml version="1.0" encoding="UTF-8"?><Error><Code>InvalidArgument</Code><Message>pg: unscripted request</Message></Error>`

func (p *pgServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	p.mu.Lock()
	p.reqs = append(p.reqs, pgReq{method: r.Method, path: r.URL.Path, query: q})
	tok := q.Get("continuation-token")
	page, ok := p.pages[tok]
	p.mu.Unlock()
	if q.Has("continuation-token") && tok == "" {
		ok = false
	}
	if !ok || r.Method != http.MethodGet || r.URL.Path != "/b" || q.Get("list-type") != "2" {
		w.Header().Set("Content-Type", "application/xml")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(pgUnscripted))
		return
	}
	w.Header().Set("Content-Type", "application/xml")
	w.WriteHeader(page.status)
	_, _ = w.Write([]byte(page.body))
}

// requests returns a copy of every request so far, in arrival order.
func (p *pgServer) requests() []pgReq {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]pgReq(nil), p.reqs...)
}

// pgStart starts a server answering from pages, closed by cleanup, and returns
// an *S3 made by NewS3 against it (path-style, bucket b, us-east-1).
func pgStart(t *testing.T, pages map[string]pgPage) (*S3, *pgServer) {
	t.Helper()
	p := &pgServer{pages: pages}
	srv := httptest.NewServer(p)
	t.Cleanup(srv.Close)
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
	return s, p
}

// pgXML is a ListObjectsV2 page: IsTruncated trunc, one Contents per key (Size
// 1, ETag "e"), and a NextContinuationToken element only when next is not "".
func pgXML(trunc bool, next string, keys ...string) string {
	var b strings.Builder
	b.WriteString("<ListBucketResult><IsTruncated>")
	if trunc {
		b.WriteString("true")
	} else {
		b.WriteString("false")
	}
	b.WriteString("</IsTruncated>")
	for _, k := range keys {
		b.WriteString(`<Contents><Key>` + k + `</Key><Size>1</Size><ETag>"e"</ETag></Contents>`)
	}
	if next != "" {
		b.WriteString("<NextContinuationToken>" + next + "</NextContinuationToken>")
	}
	b.WriteString("</ListBucketResult>")
	return b.String()
}

// pgKeys returns the keys of objs in order.
func pgKeys(objs []ObjectInfo) []string {
	out := make([]string, 0, len(objs))
	for _, o := range objs {
		out = append(out, o.Key)
	}
	return out
}

// pgWantKeys requires a nil error and exactly the keys want, in order.
func pgWantKeys(t *testing.T, what string, objs []ObjectInfo, err error, want []string) {
	t.Helper()
	if err != nil {
		t.Fatalf("%s = %v, want a nil error (ADR 0039 section 10)", what, err)
	}
	got := pgKeys(objs)
	same := len(got) == len(want)
	for i := 0; same && i < len(got); i++ {
		same = got[i] == want[i]
	}
	if !same {
		t.Errorf("%s returned the keys %q, want exactly %q (ADR 0039 section 10)", what, got, want)
	}
}

// pgWantErr requires an error whose text is exactly text, which wraps
// nothing, and an empty slice with it.
func pgWantErr(t *testing.T, what string, objs []ObjectInfo, err error, text string) {
	t.Helper()
	if err == nil {
		t.Fatalf("%s returned %q and a nil error, want the error %q (ADR 0039 section 10)", what, pgKeys(objs), text)
	}
	if got := err.Error(); got != text {
		t.Errorf("%s error text:\n got: %q\nwant: %q (ADR 0039 section 10)", what, got, text)
	}
	if inner := errors.Unwrap(err); inner != nil {
		t.Errorf("%s error wraps %v, want nothing (ADR 0039 section 10)", what, inner)
	}
	if len(objs) != 0 {
		t.Errorf("%s returned %d objects with its error, want 0: with a non-nil error the slice is empty (ADR 0039 "+
			"section 10)", what, len(objs))
	}
}

// pgWantRequests requires exactly n requests, each a GET of /b with
// list-type=2, and returns them.
func pgWantRequests(t *testing.T, what string, p *pgServer, n int) []pgReq {
	t.Helper()
	reqs := p.requests()
	if len(reqs) != n {
		t.Errorf("%s made %d request(s), want exactly %d (ADR 0039 section 10). Requests: %v", what, len(reqs), n, reqs)
	}
	for i, r := range reqs {
		if r.method != http.MethodGet || r.path != "/b" || r.query.Get("list-type") != "2" {
			t.Errorf("%s: request %d is %v, want a GET of /b with list-type=2 (ADR 0039 section 10, steps 1 and 9)",
				what, i+1, r)
		}
	}
	return reqs
}

// pgWantParam requires r's query to hold name with exactly value.
func pgWantParam(t *testing.T, what string, i int, r pgReq, name, value string) {
	t.Helper()
	if !r.query.Has(name) || r.query.Get(name) != value {
		t.Errorf("%s: request %d is %v, want %s=%q in its query (ADR 0039 section 10)", what, i+1, r, name, value)
	}
}

// pgWantNoParam requires r's query not to hold name.
func pgWantNoParam(t *testing.T, what string, i int, r pgReq, name string) {
	t.Helper()
	if r.query.Has(name) {
		t.Errorf("%s: request %d is %v, want no %s in its query (ADR 0039 section 10)", what, i+1, r, name)
	}
}

// TestS3ListFollowsAnEmptyTruncatedPage is ADR 0039 section 10, test item 1,
// and steps 6 and 9: a first page with no key and IsTruncated true is
// followed, and the second request carries the token, max-keys 1, no
// start-after and no prefix.
func TestS3ListFollowsAnEmptyTruncatedPage(t *testing.T) {
	s, p := pgStart(t, map[string]pgPage{
		"":   pgOK(pgXML(true, "t1")),
		"t1": pgOK(pgXML(false, "", "k")),
	})
	const what = `List(ctx, "", "", 1) over an empty truncated first page`
	objs, err := s.List(erCtx(t), "", "", 1)
	pgWantKeys(t, what, objs, err, []string{"k"})
	if err == nil && len(objs) == 1 && (objs[0].Size != 1 || objs[0].ETag != "e") {
		t.Errorf("%s returned %+v, want Size 1 and ETag e, its quotes stripped (ADR 0039 section 10, step 4)", what,
			objs[0])
	}
	reqs := pgWantRequests(t, what, p, 2)
	if len(reqs) >= 1 {
		pgWantNoParam(t, what, 0, reqs[0], "continuation-token")
		pgWantParam(t, what, 0, reqs[0], "max-keys", "1")
	}
	if len(reqs) >= 2 {
		pgWantParam(t, what, 1, reqs[1], "continuation-token", "t1")
		pgWantParam(t, what, 1, reqs[1], "max-keys", "1")
		pgWantNoParam(t, what, 1, reqs[1], "start-after")
		pgWantNoParam(t, what, 1, reqs[1], "prefix")
	}
}

// TestS3ListFollowsEmptyPagesToTheEnd is ADR 0039 section 10, test item 2, and
// step 6: empty truncated pages are followed until IsTruncated is false, and
// then the result is empty with a nil error.
func TestS3ListFollowsEmptyPagesToTheEnd(t *testing.T) {
	s, p := pgStart(t, map[string]pgPage{
		"":   pgOK(pgXML(true, "t1")),
		"t1": pgOK(pgXML(true, "t2")),
		"t2": pgOK(pgXML(true, "t3")),
		"t3": pgOK(pgXML(false, "")),
	})
	const what = `List(ctx, "", "", 1) over four empty pages`
	objs, err := s.List(erCtx(t), "", "", 1)
	if err != nil {
		t.Fatalf("%s = %v, want a nil error (ADR 0039 section 10, step 6)", what, err)
	}
	if len(objs) != 0 {
		t.Errorf("%s returned %q, want an empty slice (ADR 0039 section 10, step 6)", what, pgKeys(objs))
	}
	reqs := pgWantRequests(t, what, p, 4)
	for i, r := range reqs {
		pgWantParam(t, what, i, r, "max-keys", "1")
	}
}

// TestS3ListFillsShortPagesToMax is ADR 0039 section 10, test item 3, and
// steps 5 and 9: the second request asks for max less what is held, and a page
// with more keys than asked is cut at max, with no further request.
func TestS3ListFillsShortPagesToMax(t *testing.T) {
	s, p := pgStart(t, map[string]pgPage{
		"":   pgOK(pgXML(true, "t1", "a", "b")),
		"t1": pgOK(pgXML(true, "t2", "c", "d")),
		"t2": pgOK(pgXML(false, "", "e")),
	})
	const what = `List(ctx, "", "", 3) over short pages`
	objs, err := s.List(erCtx(t), "", "", 3)
	pgWantKeys(t, what, objs, err, []string{"a", "b", "c"})
	reqs := pgWantRequests(t, what, p, 2)
	if len(reqs) >= 1 {
		pgWantParam(t, what, 0, reqs[0], "max-keys", "3")
	}
	if len(reqs) >= 2 {
		pgWantParam(t, what, 1, reqs[1], "continuation-token", "t1")
		pgWantParam(t, what, 1, reqs[1], "max-keys", "1")
	}
	for i, r := range reqs {
		if r.query.Get("continuation-token") == "t2" {
			t.Errorf("%s: request %d is %v, want no request carrying t2: List stops at max (ADR 0039 section 10, "+
				"step 5)", what, i+1, r)
		}
	}
}

// TestS3ListStopsAtMax is ADR 0039 section 10, test item 4, and step 5: once
// max objects are held, List returns them even when IsTruncated is true.
func TestS3ListStopsAtMax(t *testing.T) {
	s, p := pgStart(t, map[string]pgPage{
		"":   pgOK(pgXML(true, "t1", "a", "b")),
		"t1": pgOK(pgXML(false, "", "c")),
	})
	const what = `List(ctx, "", "", 2) over a full truncated first page`
	objs, err := s.List(erCtx(t), "", "", 2)
	pgWantKeys(t, what, objs, err, []string{"a", "b"})
	pgWantRequests(t, what, p, 1)
}

// TestS3ListReturnsAllWhenMaxIsZero is ADR 0039 section 10, test item 5, the
// contract ("all of them otherwise") and steps 1 and 9: with max 0 every page
// is followed, keys keep their order, and no request carries max-keys.
func TestS3ListReturnsAllWhenMaxIsZero(t *testing.T) {
	s, p := pgStart(t, map[string]pgPage{
		"":   pgOK(pgXML(true, "t1", "a")),
		"t1": pgOK(pgXML(true, "t2", "b")),
		"t2": pgOK(pgXML(false, "", "c")),
	})
	const what = `List(ctx, "", "", 0) over three pages`
	objs, err := s.List(erCtx(t), "", "", 0)
	pgWantKeys(t, what, objs, err, []string{"a", "b", "c"})
	reqs := pgWantRequests(t, what, p, 3)
	for i, r := range reqs {
		pgWantNoParam(t, what, i, r, "max-keys")
	}
}

// TestS3ListPrefixAndStartAfter is ADR 0039 section 10, test item 6, and steps
// 1 and 9: the first request carries prefix and start-after and no token; a
// later one carries prefix and its token and no start-after.
func TestS3ListPrefixAndStartAfter(t *testing.T) {
	s, p := pgStart(t, map[string]pgPage{
		"":   pgOK(pgXML(true, "t1", "p/b")),
		"t1": pgOK(pgXML(false, "", "p/c")),
	})
	const what = `List(ctx, "p/", "p/a", 0) over two pages`
	objs, err := s.List(erCtx(t), "p/", "p/a", 0)
	pgWantKeys(t, what, objs, err, []string{"p/b", "p/c"})
	reqs := pgWantRequests(t, what, p, 2)
	if len(reqs) >= 1 {
		pgWantParam(t, what, 0, reqs[0], "prefix", "p/")
		pgWantParam(t, what, 0, reqs[0], "start-after", "p/a")
		pgWantNoParam(t, what, 0, reqs[0], "continuation-token")
	}
	for i := 1; i < len(reqs); i++ {
		pgWantParam(t, what, i, reqs[i], "prefix", "p/")
		pgWantParam(t, what, i, reqs[i], "continuation-token", "t1")
		pgWantNoParam(t, what, i, reqs[i], "start-after")
	}
}

// TestS3ListEscapesTheToken is ADR 0039 section 10, test item 7, and step 9:
// a token holding +, / and = reaches the server, as r.URL.Query() decodes it,
// exactly as it was received.
func TestS3ListEscapesTheToken(t *testing.T) {
	const tok = "a+b/c="
	s, p := pgStart(t, map[string]pgPage{
		"":  pgOK(pgXML(true, tok)),
		tok: pgOK(pgXML(false, "", "k")),
	})
	const what = `List(ctx, "", "", 0) with the token a+b/c=`
	objs, err := s.List(erCtx(t), "", "", 0)
	pgWantKeys(t, what, objs, err, []string{"k"})
	reqs := pgWantRequests(t, what, p, 2)
	if len(reqs) >= 2 {
		pgWantParam(t, what, 1, reqs[1], "continuation-token", tok)
	}
}

// TestS3ListTruncatedWithNoToken is ADR 0039 section 10, test item 8, and step
// 7: IsTruncated true with no NextContinuationToken, absent or empty, is an
// error of fixed text that wraps nothing, and no object comes with it.
func TestS3ListTruncatedWithNoToken(t *testing.T) {
	const text = "store: listing truncated with no continuation token"
	bodies := []struct {
		name string
		body string
	}{
		{"absent", pgXML(true, "", "a")},
		{"empty", `<ListBucketResult><IsTruncated>true</IsTruncated><Contents><Key>a</Key><Size>1</Size>` +
			`<ETag>"e"</ETag></Contents><NextContinuationToken></NextContinuationToken></ListBucketResult>`},
	}
	for _, b := range bodies {
		t.Run(b.name, func(t *testing.T) {
			s, p := pgStart(t, map[string]pgPage{"": pgOK(b.body)})
			what := `List(ctx, "", "", 0) over a truncated page whose token is ` + b.name
			objs, err := s.List(erCtx(t), "", "", 0)
			pgWantErr(t, what, objs, err, text)
			pgWantRequests(t, what, p, 1)
		})
	}
}

// TestS3ListTokenRepeats is ADR 0039 section 10, test item 9, and step 8: a
// page whose NextContinuationToken is one List already sent in this call,
// whether the one just sent or an earlier one, is an error of fixed text that
// wraps nothing, and the repeated token is not sent again.
func TestS3ListTokenRepeats(t *testing.T) {
	const text = "store: listing did not advance: the server repeated a continuation token"

	t.Run("unchanged", func(t *testing.T) {
		s, p := pgStart(t, map[string]pgPage{
			"":   pgOK(pgXML(true, "t1", "a")),
			"t1": pgOK(pgXML(true, "t1")),
		})
		const what = `List(ctx, "", "", 0) over a token that comes back unchanged`
		objs, err := s.List(erCtx(t), "", "", 0)
		pgWantErr(t, what, objs, err, text)
		reqs := pgWantRequests(t, what, p, 2)
		if len(reqs) >= 1 {
			pgWantNoParam(t, what, 0, reqs[0], "continuation-token")
		}
		if len(reqs) >= 2 {
			pgWantParam(t, what, 1, reqs[1], "continuation-token", "t1")
		}
	})

	t.Run("cycle of two", func(t *testing.T) {
		s, p := pgStart(t, map[string]pgPage{
			"":   pgOK(pgXML(true, "t1", "a")),
			"t1": pgOK(pgXML(true, "t2", "b")),
			"t2": pgOK(pgXML(true, "t1", "c")),
		})
		const what = `List(ctx, "", "", 0) over tokens t1, t2, t1`
		objs, err := s.List(erCtx(t), "", "", 0)
		pgWantErr(t, what, objs, err, text)
		reqs := pgWantRequests(t, what, p, 3)
		if len(reqs) >= 1 {
			pgWantNoParam(t, what, 0, reqs[0], "continuation-token")
		}
		if len(reqs) >= 2 {
			pgWantParam(t, what, 1, reqs[1], "continuation-token", "t1")
		}
		if len(reqs) >= 3 {
			pgWantParam(t, what, 2, reqs[2], "continuation-token", "t2")
		}
	})

	t.Run("cycle entered later", func(t *testing.T) {
		s, p := pgStart(t, map[string]pgPage{
			"":   pgOK(pgXML(true, "t1")),
			"t1": pgOK(pgXML(true, "t2")),
			"t2": pgOK(pgXML(true, "t3")),
			"t3": pgOK(pgXML(true, "t2")),
		})
		const what = `List(ctx, "", "", 1) over tokens t1, t2, t3, t2`
		objs, err := s.List(erCtx(t), "", "", 1)
		pgWantErr(t, what, objs, err, text)
		reqs := pgWantRequests(t, what, p, 4)
		if len(reqs) >= 1 {
			pgWantNoParam(t, what, 0, reqs[0], "continuation-token")
		}
		for i, tok := range []string{"t1", "t2", "t3"} {
			if len(reqs) >= i+2 {
				pgWantParam(t, what, i+1, reqs[i+1], "continuation-token", tok)
			}
		}
		for i, r := range reqs {
			pgWantParam(t, what, i, r, "max-keys", "1")
		}
	})
}

// TestS3ListLaterPageFails is ADR 0039 section 10, test item 10, and step 2,
// and the rule that no error text holds a token: a 403 on the second page is
// an error naming ?list-type=2 and 403 but not the token, no object comes with
// it, and the 403 is not retried.
func TestS3ListLaterPageFails(t *testing.T) {
	const denied = `<?xml version="1.0" encoding="UTF-8"?><Error><Code>AccessDenied</Code><Message>Access Denied</Message></Error>`
	s, p := pgStart(t, map[string]pgPage{
		"":   pgOK(pgXML(true, "t1", "a")),
		"t1": {status: http.StatusForbidden, body: denied},
	})
	const what = `List(ctx, "", "", 0) whose second page is refused with 403`
	objs, err := s.List(erCtx(t), "", "", 0)
	if err == nil {
		t.Fatalf("%s returned %q and a nil error, want an error (ADR 0039 section 10, step 2)", what, pgKeys(objs))
	}
	text := err.Error()
	for _, want := range []string{"?list-type=2", "403"} {
		if !strings.Contains(text, want) {
			t.Errorf("%s: error %q, want it to contain %q (ADR 0039 section 10, step 2)", what, text, want)
		}
	}
	if strings.Contains(text, "t1") {
		t.Errorf("%s: error %q holds the continuation token t1, want none: no error text holds a token (ADR 0039 "+
			"section 10)", what, text)
	}
	if len(objs) != 0 {
		t.Errorf("%s returned %d objects with its error, want 0: on any error List returns no objects, including "+
			"the ones earlier pages gave (ADR 0039 section 10)", what, len(objs))
	}
	reqs := pgWantRequests(t, what, p, 2)
	if len(reqs) >= 2 {
		pgWantParam(t, what, 1, reqs[1], "continuation-token", "t1")
	}
}

// TestS3ListAnotherRoot is ADR 0039 section 10, test item 11, and steps 2 and
// 3: a 200 whose root is not ListBucketResult is ADR 0037 section 3's fixed
// parse error naming only its length; a ListBucketResult root in S3's
// namespace still parses.
func TestS3ListAnotherRoot(t *testing.T) {
	t.Run("html", func(t *testing.T) {
		const body = "<html><body>ok</body></html>"
		if len(body) != 28 {
			t.Fatalf("fixture: body is %d bytes, want 28", len(body))
		}
		s, p := pgStart(t, map[string]pgPage{"": pgOK(body)})
		const what = `List(ctx, "", "", 0) over a 200 whose root is html`
		objs, err := s.List(erCtx(t), "", "", 0)
		pgWantErr(t, what, objs, err, "store: parse listing: body not shown (28 bytes, not a ListObjectsV2 result)")
		pgWantRequests(t, what, p, 1)
	})
	t.Run("namespaced ListBucketResult", func(t *testing.T) {
		const body = `<ListBucketResult xmlns="http://s3.amazonaws.com/doc/2006-03-01/"><IsTruncated>false</IsTruncated>` +
			`<Contents><Key>k</Key><Size>1</Size><ETag>"e"</ETag></Contents></ListBucketResult>`
		s, p := pgStart(t, map[string]pgPage{"": pgOK(body)})
		const what = `List(ctx, "", "", 0) over a ListBucketResult in S3's namespace`
		objs, err := s.List(erCtx(t), "", "", 0)
		pgWantKeys(t, what, objs, err, []string{"k"})
		pgWantRequests(t, what, p, 1)
	})
}

// pgNoResponseLabel is the fixed label that begins the error of a listing
// request that got no response: the method and u.Path, which is /b with
// path-style addressing (ADR 0053 section 5, which replaces ADR 0039 section
// 10's label "store: GET ?list-type=2: ").
const pgNoResponseLabel = "store: GET /b: "

// pgWantNoResponseErr requires the error of a listing request that got no
// response: no objects, a non-nil error whose text begins with
// pgNoResponseLabel and holds none of forbidden, which wraps a cause, and in
// whose chain errors.As finds no *url.Error.
func pgWantNoResponseErr(t *testing.T, what string, objs []ObjectInfo, err error, forbidden []string) {
	t.Helper()
	if err == nil {
		t.Fatalf("%s returned %q and a nil error, want an error (ADR 0039 section 10, \"A request that gets no "+
			"response\")", what, pgKeys(objs))
	}
	if len(objs) != 0 {
		t.Errorf("%s returned %d objects with its error, want 0: on any error List returns no objects (ADR 0039 "+
			"section 10)", what, len(objs))
	}
	text := err.Error()
	if !strings.HasPrefix(text, pgNoResponseLabel) {
		t.Errorf("%s: error %q, want it to begin %q (ADR 0039 section 10, \"A request that gets no response\")",
			what, text, pgNoResponseLabel)
	}
	for _, f := range forbidden {
		if strings.Contains(text, f) {
			t.Errorf("%s: error %q holds %q, want it not to: the error quotes no part of the request's URL or "+
				"query (ADR 0039 section 10, \"What an error of List can quote\")", what, text, f)
		}
	}
	if errors.Unwrap(err) == nil {
		t.Errorf("%s: error %q wraps nothing, want it to wrap net/http's cause (ADR 0039 section 10, \"A request "+
			"that gets no response\")", what, text)
	}
	var ue *url.Error
	if errors.As(err, &ue) {
		t.Errorf("%s: errors.As finds the *url.Error %q in error %q, want none: List wraps only its cause (ADR "+
			"0039 section 10, \"A request that gets no response\")", what, ue.Error(), text)
	}
}

// TestS3ListContinuationTransportErrorQuotesNoToken is ADR 0039 section 10,
// test item 13: a continuation request whose connection is closed without a
// response gives no objects and an error that begins with the fixed label
// (ADR 0053 section 5), wraps net/http's cause but not the *url.Error, and
// quotes neither the token
// nor the server's URL. The client retries with backoff, so this takes about
// 1.4 s; the number of retries is not pinned.
func TestS3ListContinuationTransportErrorQuotesNoToken(t *testing.T) {
	const tok = "tok-7Q2-secret"
	var (
		mu      sync.Mutex
		tokReqs int
	)
	page1 := pgXML(true, tok, "a")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Has("continuation-token") {
			if q.Get("continuation-token") == tok {
				mu.Lock()
				tokReqs++
				mu.Unlock()
			}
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
			return
		}
		if r.Method != http.MethodGet || r.URL.Path != "/b" || q.Get("list-type") != "2" {
			w.Header().Set("Content-Type", "application/xml")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(pgUnscripted))
			return
		}
		w.Header().Set("Content-Type", "application/xml")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(page1))
	}))
	t.Cleanup(srv.Close)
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
	const what = `List(ctx, "", "", 2) whose continuation request gets no response`
	objs, err := s.List(erCtx(t), "", "", 2)
	pgWantNoResponseErr(t, what, objs, err, []string{tok, "continuation-token", srv.URL})
	mu.Lock()
	n := tokReqs
	mu.Unlock()
	if n < 1 {
		t.Errorf("%s: the server received %d request(s) carrying %s, want at least 1 (ADR 0039 section 10, "+
			"test item 13)", what, n, tok)
	}
}

// TestS3ListFirstRequestTransportErrorQuotesNoQuery is ADR 0039 section 10,
// test item 14: a first request whose connection is closed without a response
// gives no objects and an error that begins with the fixed label (ADR 0053
// section 5), wraps net/http's cause but not the *url.Error, and quotes
// neither the prefix, the
// start-after key nor the server's URL; every request the server saw was that
// first request. The same wait as item 13 applies. It no longer closes the
// server to get a refused dial: another test binary could bind the freed port
// during the backoff (ADR 0039 Assumption 33).
func TestS3ListFirstRequestTransportErrorQuotesNoQuery(t *testing.T) {
	var (
		mu   sync.Mutex
		seen []pgReq
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen = append(seen, pgReq{method: r.Method, path: r.URL.Path, query: r.URL.Query()})
		mu.Unlock()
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
	const what = `List(ctx, "pfx-4K/", "pfx-4K/after-9Z", 1) whose first request gets no response`
	objs, err := s.List(erCtx(t), "pfx-4K/", "pfx-4K/after-9Z", 1)
	pgWantNoResponseErr(t, what, objs, err, []string{"pfx-4K", "after-9Z", srv.URL})
	mu.Lock()
	reqs := append([]pgReq(nil), seen...)
	mu.Unlock()
	if len(reqs) < 1 {
		t.Errorf("%s: the server received no request, want at least 1 (ADR 0039 section 10, test item 14)", what)
	}
	for i, r := range reqs {
		if r.method != http.MethodGet || r.path != "/b" {
			t.Errorf("%s: request %d is %v, want a GET of /b (ADR 0039 section 10, steps 1 and 9)", what, i+1, r)
		}
		pgWantParam(t, what, i, r, "list-type", "2")
		pgWantParam(t, what, i, r, "prefix", "pfx-4K/")
		pgWantParam(t, what, i, r, "start-after", "pfx-4K/after-9Z")
		pgWantParam(t, what, i, r, "max-keys", "1")
		pgWantNoParam(t, what, i, r, "continuation-token")
	}
}
