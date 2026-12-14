package store

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// S3 is a dependency-free S3 client covering the five verbs strata needs.
// It works against AWS S3 and against S3-compatible servers such as MinIO.
type S3 struct {
	client    *http.Client
	endpoint  *url.URL
	bucket    string
	region    string
	creds     Credentials
	pathStyle bool

	// maxRetries bounds retries of transient failures (5xx, 429, connection
	// errors, a GET body that breaks off). Conditional writes are never
	// retried: a retry could turn a lost race into a silent overwrite.
	maxRetries int
}

// S3Config configures an S3 backend.
type S3Config struct {
	Endpoint  string // e.g. https://s3.us-east-1.amazonaws.com, or http://127.0.0.1:9000
	Bucket    string
	Region    string
	Creds     Credentials
	PathStyle bool
	Timeout   time.Duration
}

func NewS3(cfg S3Config) (*S3, error) {
	if cfg.Bucket == "" {
		return nil, fmt.Errorf("store: bucket is required")
	}
	if cfg.Region == "" {
		cfg.Region = "us-east-1"
	}
	if cfg.Endpoint == "" {
		cfg.Endpoint = "https://s3." + cfg.Region + ".amazonaws.com"
	}
	u, err := url.Parse(cfg.Endpoint)
	if err != nil {
		return nil, fmt.Errorf("store: bad endpoint %q: %w", cfg.Endpoint, err)
	}
	if cfg.Timeout == 0 {
		cfg.Timeout = 30 * time.Second
	}
	return &S3{
		client:     &http.Client{Timeout: cfg.Timeout},
		endpoint:   u,
		bucket:     cfg.Bucket,
		region:     cfg.Region,
		creds:      cfg.Creds,
		pathStyle:  cfg.PathStyle,
		maxRetries: 3,
	}, nil
}

func (s *S3) Name() string { return "s3://" + s.bucket }

// url builds the request URL for a key, setting RawPath so that the escaping
// we sign is byte-for-byte the escaping we send.
func (s *S3) url(key string, query url.Values) *url.URL {
	u := *s.endpoint
	if s.pathStyle {
		u.Path = "/" + s.bucket + "/" + key
		u.RawPath = "/" + uriEncode(s.bucket, true) + "/" + uriEncode(key, false)
	} else {
		u.Host = s.bucket + "." + u.Host
		u.Path = "/" + key
		u.RawPath = "/" + uriEncode(key, false)
	}
	if len(query) > 0 {
		u.RawQuery = query.Encode()
	}
	return &u
}

// do signs and sends a request, retrying transient failures. body may be nil.
//
// A try fails when it gets no reply, a 5xx or a 429, or when it is a GET
// answered 200 or 206 whose body cannot be read whole. One budget of tries
// covers them all, before and after the headers, so a broken body does not
// start the count again. An ended ctx ends the tries.
//
// data is the whole body of the reply that resp describes, never of an
// earlier try, so a header such as the ETag belongs to those bytes. It is nil
// for anything but a GET answered 200 or 206. The caller still closes
// resp.Body; for such a GET it reads the same bytes from memory, and closing
// it does nothing.
//
// If ctx carries a limit, a GET whose reply is longer is refused with an error
// that wraps a *TooLargeError, and at most one byte more than the limit is
// read. That is not tried again: the next reply would be the same object.
//
// Spec: docs/adr/0050-a-get-whose-body-breaks-off-is-tried-again.md §1, §2, §3
// Spec: docs/adr/0051-what-a-bucket-says-is-checked-before-it-is-used.md §2
func (s *S3) do(ctx context.Context, method string, u *url.URL, body []byte, headers map[string]string, retry bool) (resp *http.Response, data []byte, err error) {
	sum := sha256.Sum256(body)
	payloadHash := hex.EncodeToString(sum[:])
	if body == nil {
		payloadHash = emptyPayloadHash
	}

	attempts := 1
	if retry {
		attempts = s.maxRetries + 1
	}

	limit, limited := MaxBytes(ctx)

	var lastErr error
	for attempt := 0; attempt < attempts; attempt++ {
		if attempt > 0 {
			// Exponential backoff, capped. Keeps a throttled bucket from being
			// hammered while a mounted filesystem is under load.
			delay := time.Duration(1<<uint(attempt-1)) * 200 * time.Millisecond
			if delay > 2*time.Second {
				delay = 2 * time.Second
			}
			select {
			case <-time.After(delay):
			case <-ctx.Done():
				return nil, nil, ctx.Err()
			}
		}

		var rdr io.Reader
		if body != nil {
			rdr = bytes.NewReader(body)
		}
		req, err := http.NewRequestWithContext(ctx, method, u.String(), rdr)
		if err != nil {
			return nil, nil, err
		}
		if body != nil {
			req.ContentLength = int64(len(body))
		}
		if method == http.MethodGet {
			// Without it the transport asks for gzip and decompresses the reply
			// by itself. An object stored with Content-Encoding: gzip would then
			// expand here without a bound.
			req.Header.Set("Accept-Encoding", "identity")
		}
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		signV4(req, s.creds, s.region, "s3", payloadHash, time.Now())

		resp, err := s.client.Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		if retry && (resp.StatusCode >= 500 || resp.StatusCode == 429) {
			drain(resp)
			lastErr = fmt.Errorf("store: %s %s: HTTP %d", method, u.Path, resp.StatusCode)
			continue
		}
		if method == http.MethodGet && (resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusPartialContent) {
			if limited && resp.ContentLength > limit {
				resp.Body.Close()
				return nil, nil, fmt.Errorf("store: %s %s: %w", method, u.Path, &TooLargeError{Size: resp.ContentLength, Max: limit})
			}
			var data []byte
			if limited {
				data, err = readWithin(resp.Body, limit)
			} else {
				data, err = io.ReadAll(resp.Body)
			}
			resp.Body.Close()
			if isTooLarge(err) {
				return nil, nil, fmt.Errorf("store: %s %s: %w", method, u.Path, err)
			}
			if err != nil {
				// Checked here and not only in the wait, which the last try
				// never reaches.
				if ctx.Err() != nil {
					return nil, nil, ctx.Err()
				}
				lastErr = fmt.Errorf("store: %s %s: reading the reply: %w", method, u.Path, err)
				continue
			}
			// errorFor reads the body if the caller did not expect this status,
			// such as a 206 to a request without a range.
			resp.Body = io.NopCloser(bytes.NewReader(data))
			return resp, data, nil
		}
		return resp, nil, nil
	}
	return nil, nil, lastErr
}

func drain(resp *http.Response) {
	io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
	resp.Body.Close()
}

// s3Error is the XML error document S3 returns on failure. XMLName is
// untagged on purpose: a tag would make Unmarshal refuse any other root, and
// the classification must see the Code of whatever root it is given.
type s3Error struct {
	XMLName    xml.Name
	Code       string `xml:"Code"`
	Message    string `xml:"Message"`
	Resource   string `xml:"Resource"`
	RequestId  string `xml:"RequestId"`
	HostId     string `xml:"HostId"`
	Region     string `xml:"Region"`
	Endpoint   string `xml:"Endpoint"`
	ServerTime string `xml:"ServerTime"`
}

// The limits a kept value is cut to: Message, and every other value.
const (
	errMessageLimit = 256
	errFieldLimit   = 128
)

// errRedacted stands in for a whole value that may carry a credential or
// signing material.
const errRedacted = "[redacted]"

// withheld returns the strings no error text from s may contain: its own
// credentials, whether or not each is empty.
func (s *S3) withheld() []string {
	return []string{s.creds.AccessKeyID, s.creds.SecretAccessKey, s.creds.SessionToken}
}

// errorFor turns a non-2xx response into a typed error. withhold is the
// strings the error's text must never contain; an empty one is ignored.
//
// Spec: docs/adr/0037-an-s3-error-is-reported-by-its-named-fields-never-its-body.md §1, §2, §3
// TLA+: docs/tla/CommitProtocol.tla SwapReplyLost, SwapFailed, SwapConflict, SwapUnsupported, ProbeUnchanged, ProbeTheirs, ProbeFailed
func errorFor(method, key string, resp *http.Response, withhold []string) error {
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	resp.Body.Close()

	var e s3Error
	uerr := xml.Unmarshal(body, &e)

	switch {
	case resp.StatusCode == http.StatusNotFound,
		e.Code == "NoSuchKey", e.Code == "NoSuchBucket":
		return ErrNotFound
	case resp.StatusCode == http.StatusPreconditionFailed,
		resp.StatusCode == http.StatusConflict,
		e.Code == "PreconditionFailed", e.Code == "ConditionalRequestConflict":
		return ErrPrecondition
	case resp.StatusCode == http.StatusNotImplemented:
		return ErrUnsupported
	}
	return describeError(method, key, resp, body, e, uerr == nil && e.XMLName.Local == "Error", withhold)
}

// describeError builds the text of an answer errorFor does not classify,
// from the named fields of an S3 error document and two response headers
// alone. The body itself never reaches the text: it is where a server echoes
// the string to sign and the access key ID it was sent.
//
// Each value is judged alone by keepErrValue, which cannot see a credential
// a server has split across values. So the values as shown, minus labels and
// separators, are joined in text order and judged once more; if the join
// spells a credential or the SigV4 marker, every value is dropped and only
// the status is reported, since any of them may be a piece.
//
// Spec: docs/adr/0037-an-s3-error-is-reported-by-its-named-fields-never-its-body.md §3
func describeError(method, key string, resp *http.Response, body []byte, e s3Error, isDoc bool, withhold []string) error {
	var b strings.Builder
	fmt.Fprintf(&b, "store: %s %s: HTTP %d", method, key, resp.StatusCode)

	// joined is J: what a reader sees of the server's values, in text order.
	// The status text, labels and key are never the server's, so stay out.
	var joined strings.Builder

	if isDoc && strings.TrimSpace(e.Code) != "" {
		shown, part := keepErrValue(e.Code, errFieldLimit, withhold)
		b.WriteString(" " + shown)
		joined.WriteString(part)
	} else if text := http.StatusText(resp.StatusCode); text != "" {
		b.WriteString(" " + text)
	}

	if isDoc && strings.TrimSpace(e.Message) != "" {
		shown, part := keepErrValue(e.Message, errMessageLimit, withhold)
		b.WriteString(": " + shown)
		joined.WriteString(part)
	} else if !isDoc && len(body) > 0 {
		fmt.Fprintf(&b, ": error body not shown (%d bytes, not an S3 error document)", len(body))
	}

	// A nil Header reads as no header: Get on a nil map finds nothing.
	requestID, hostID := resp.Header.Get("X-Amz-Request-Id"), resp.Header.Get("X-Amz-Id-2")
	var extras []string
	add := func(label, v string) {
		if strings.TrimSpace(v) != "" {
			shown, part := keepErrValue(v, errFieldLimit, withhold)
			extras = append(extras, label+" "+shown)
			joined.WriteString(part)
		}
	}
	if isDoc {
		add("region", e.Region)
		add("endpoint", e.Endpoint)
		add("server time", e.ServerTime)
		add("resource", e.Resource)
		if strings.TrimSpace(e.RequestId) != "" {
			requestID = e.RequestId
		}
		if strings.TrimSpace(e.HostId) != "" {
			hostID = e.HostId
		}
	}
	add("request id", requestID)
	add("host id", hostID)
	if len(extras) > 0 {
		b.WriteString(" (" + strings.Join(extras, ", ") + ")")
	}

	if spellsSecret(joined.String(), withhold) {
		text := fmt.Sprintf("store: %s %s: HTTP %d", method, key, resp.StatusCode)
		if st := http.StatusText(resp.StatusCode); st != "" {
			text += " " + st
		}
		return errors.New(text + ": " + errRedacted)
	}
	return errors.New(b.String())
}

// spellsSecret reports whether v holds a non-empty string of withhold or the
// SigV4 marker. Every SigV4 string to sign and Authorization header begins
// with that marker.
func spellsSecret(v string, withhold []string) bool {
	for _, w := range withhold {
		// Every string contains "", so an empty credential would withhold all.
		if w != "" && strings.Contains(v, w) {
			return true
		}
	}
	return strings.Contains(v, "AWS4-HMAC-SHA256")
}

// keepErrValue returns v as an error's text may show it, and the part of it
// describeError's join takes: the trimmed value when shown whole, the prefix
// without "..." when cut, and nothing when withheld. Every test runs on the
// whole trimmed value before any of it is cut, so a secret that straddles
// limit is still withheld, and the value is replaced whole rather than masked,
// so no rule has to know where a secret ends.
//
// Spec: docs/adr/0037-an-s3-error-is-reported-by-its-named-fields-never-its-body.md §3
func keepErrValue(v string, limit int, withhold []string) (shown, part string) {
	v = strings.TrimSpace(v)
	if spellsSecret(v, withhold) {
		return errRedacted, ""
	}
	// Ranging over invalid UTF-8 yields U+FFFD, which IsPrint accepts, so
	// validity is checked first.
	if !utf8.ValidString(v) {
		return errRedacted, ""
	}
	// A string to sign and a canonical request are lines joined by line
	// feeds, so control characters go; this also keeps a server's text from
	// starting a log line. Format characters (U+202A to U+202E, U+2066 to
	// U+2069, U+200B), separators (U+2028, U+2029) and non-ASCII spaces go
	// too: each can reorder, hide or break what an operator reads.
	for _, r := range v {
		if !unicode.IsPrint(r) {
			return errRedacted, ""
		}
	}
	if len(v) <= limit {
		return v, v
	}
	cut := limit
	for cut > 0 && !utf8.RuneStart(v[cut]) {
		cut--
	}
	return v[:cut] + "...", v[:cut]
}

func (s *S3) Get(ctx context.Context, key string) ([]byte, error) {
	data, _, err := s.GetWithETag(ctx, key)
	return data, err
}

// GetWithETag takes the ETag from the response that carried the body, never
// from a separate HEAD, so a write landing between two requests cannot pair
// one body with another's ETag. A retried GET returns a later body with that
// body's own ETag, so retrying keeps the pair consistent. That holds for a
// body that breaks off too, which do fetches again whole.
//
// TLA+: docs/tla/CommitProtocol.tla GetRoot, ProbeOurs, ProbeUnchanged, ProbeTheirs, ProbeFailed
func (s *S3) GetWithETag(ctx context.Context, key string) ([]byte, string, error) {
	resp, data, err := s.do(ctx, http.MethodGet, s.url(key, nil), nil, nil, true)
	if err != nil {
		return nil, "", err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, "", errorFor("GET", key, resp, s.withheld())
	}
	return data, cleanETag(resp.Header.Get("ETag")), nil
}

func (s *S3) GetRange(ctx context.Context, key string, off, n int64) ([]byte, error) {
	if n <= 0 {
		return nil, nil
	}
	h := map[string]string{
		"Range": fmt.Sprintf("bytes=%d-%d", off, off+n-1),
	}
	resp, data, err := s.do(ctx, http.MethodGet, s.url(key, nil), nil, h, true)
	if err != nil {
		return nil, err
	}
	// 206 is the expected answer; 200 means the server ignored Range and sent
	// the whole object, which we then trim ourselves.
	if resp.StatusCode != http.StatusPartialContent && resp.StatusCode != http.StatusOK {
		return nil, errorFor("GET", key, resp, s.withheld())
	}
	if resp.StatusCode == http.StatusOK {
		if off >= int64(len(data)) {
			return nil, nil
		}
		end := off + n
		if end > int64(len(data)) {
			end = int64(len(data))
		}
		data = data[off:end]
	}
	return data, nil
}

func (s *S3) Head(ctx context.Context, key string) (ObjectInfo, error) {
	resp, _, err := s.do(ctx, http.MethodHead, s.url(key, nil), nil, nil, true)
	if err != nil {
		return ObjectInfo{}, err
	}
	if resp.StatusCode != http.StatusOK {
		// HEAD carries no body, so errorFor can only use the status and the
		// request-ID headers.
		return ObjectInfo{}, errorFor("HEAD", key, resp, s.withheld())
	}
	defer resp.Body.Close()
	size, _ := strconv.ParseInt(resp.Header.Get("Content-Length"), 10, 64)
	return ObjectInfo{Key: key, Size: size, ETag: cleanETag(resp.Header.Get("ETag"))}, nil
}

// Put writes an object unconditionally. do sends it again after a
// transport error, a 5xx or a 429, so an attempt can take effect while
// Put still returns an error.
//
// TLA+: docs/tla/CommitProtocol.tla PutSnapshot, FallbackPut
func (s *S3) Put(ctx context.Context, key string, data []byte) error {
	if data == nil {
		data = []byte{}
	}
	resp, _, err := s.do(ctx, http.MethodPut, s.url(key, nil), data, nil, true)
	if err != nil {
		return err
	}
	if resp.StatusCode != http.StatusOK {
		return errorFor("PUT", key, resp, s.withheld())
	}
	drain(resp)
	return nil
}

// TLA+: docs/tla/CommitProtocol.tla SwapOK, SwapReplyLost, SwapFailed, SwapNoETag
func (s *S3) PutIfMatch(ctx context.Context, key string, data []byte, etag string) (string, error) {
	if data == nil {
		data = []byte{}
	}
	h := map[string]string{}
	if etag == "" {
		h["If-None-Match"] = "*"
	} else {
		h["If-Match"] = `"` + etag + `"`
	}
	// Never retried: a retried conditional PUT can succeed on the second try
	// against state the first try already changed.
	resp, _, err := s.do(ctx, http.MethodPut, s.url(key, nil), data, h, false)
	if err != nil {
		return "", err
	}
	if resp.StatusCode != http.StatusOK {
		return "", errorFor("PUT", key, resp, s.withheld())
	}
	et := cleanETag(resp.Header.Get("ETag"))
	drain(resp)
	return et, nil
}

func (s *S3) Delete(ctx context.Context, key string) error {
	resp, _, err := s.do(ctx, http.MethodDelete, s.url(key, nil), nil, nil, true)
	if err != nil {
		return err
	}
	// S3 answers 204 for a successful delete and also for a missing key.
	if resp.StatusCode != http.StatusNoContent && resp.StatusCode != http.StatusOK {
		if resp.StatusCode == http.StatusNotFound {
			drain(resp)
			return nil
		}
		return errorFor("DELETE", key, resp, s.withheld())
	}
	drain(resp)
	return nil
}

// listBucketResult is the ListObjectsV2 response document. XMLName is tagged
// without a namespace so that AWS's namespaced root still matches while any
// other root, such as an HTML page from a proxy, fails to parse instead of
// reading as an empty listing.
type listBucketResult struct {
	XMLName     xml.Name `xml:"ListBucketResult"`
	IsTruncated bool     `xml:"IsTruncated"`
	Contents    []struct {
		Key  string `xml:"Key"`
		Size int64  `xml:"Size"`
		ETag string `xml:"ETag"`
	} `xml:"Contents"`
	NextContinuationToken string `xml:"NextContinuationToken"`
}

// maxListPage is the most bytes that one page of a listing may have. A page of
// 1,000 of the longest keys takes about 7 MB (ADR 0051 §2, Assumption 2).
const maxListPage = 32 << 20

// listTransportError returns the error List gives when s.do fails. A
// *url.Error, which is how http.Client.Do reports a request that got no
// response, quotes the request URL, and a listing's query holds the
// prefix, start-after and the continuation token. So it is replaced by a
// fixed label and its cause, and only the cause is wrapped, so that no
// caller can reach the URL. Any other error from s.do quotes no query and
// is returned as it is.
//
// Spec: docs/adr/0039-a-filesystem-is-created-only-in-an-empty-bucket.md §10
func listTransportError(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		return fmt.Errorf("store: GET ?list-type=2: %w", ue.Err)
	}
	return err
}

// List returns the objects whose keys begin with prefix and sort after
// after, in the order the server lists them: the first max of them when
// max is positive, and all of them otherwise. It follows the listing's
// continuation tokens until it holds max objects or a page says the
// listing has ended. A listing it cannot complete is an error, never a
// shorter result, and on any error it returns no objects. A page that
// repeats a continuation token this call has already sent is such a
// listing, since following it would go round a cycle.
//
// A page that holds a key that was not asked for, one that does not begin with
// prefix or does not sort after after, is an error too, even if the key is past
// max: a server that ignores the prefix would otherwise have a caller delete
// objects that it never asked about. The order of the keys, and that they are
// distinct, is not checked.
//
// A page whose body breaks off is fetched again with the same token
// (ADR 0050). The error after the last try names the bucket's path and the
// cause only. A page of more than maxListPage bytes is an error, and is not
// fetched again.
//
// No error that List builds quotes a continuation token, a key, the prefix
// or anything from a response body. A listing that does not parse, or
// whose root is not ListBucketResult, is reported by its length alone and
// wraps nothing: encoding/xml's error quotes element names and values from
// the body, which is where a server echoes what it was sent. A request
// that gets no response is reported by a fixed label and the cause
// net/http gives, wrapped, without the *url.Error around it, whose text
// quotes the request URL and so the query. That cause is net/http's own
// wording, which can quote what a server sent in a line it could not parse
// or in a Location header after a redirect (ADR 0037, What this does not
// decide).
//
// Spec: docs/adr/0037-an-s3-error-is-reported-by-its-named-fields-never-its-body.md §3
// Spec: docs/adr/0039-a-filesystem-is-created-only-in-an-empty-bucket.md §10
// Spec: docs/adr/0051-what-a-bucket-says-is-checked-before-it-is-used.md §1, §2
func (s *S3) List(ctx context.Context, prefix, after string, max int) ([]ObjectInfo, error) {
	base := *s.endpoint
	if s.pathStyle {
		base.Path = "/" + s.bucket
		base.RawPath = "/" + uriEncode(s.bucket, true)
	} else {
		base.Host = s.bucket + "." + base.Host
		base.Path = "/"
		base.RawPath = "/"
	}

	out := make([]ObjectInfo, 0)
	// token is the continuation token this request sends; it is empty only
	// for the first request, because an empty token in a truncated page is
	// an error before it could be sent.
	token := ""
	// sent holds every continuation token this call has sent, each as
	// received. A page that names one of them again would take the listing
	// round a cycle, of any length, so it is an error before the token is
	// sent a second time.
	sent := make(map[string]struct{})
	for {
		q := url.Values{}
		q.Set("list-type", "2")
		if prefix != "" {
			q.Set("prefix", prefix)
		}
		if token == "" {
			if after != "" {
				q.Set("start-after", after)
			}
		} else {
			q.Set("continuation-token", token)
		}
		if max > 0 {
			q.Set("max-keys", strconv.Itoa(max-len(out)))
		}
		u := base
		u.RawQuery = q.Encode()

		resp, data, err := s.do(WithMaxBytes(ctx, maxListPage), http.MethodGet, &u, nil, nil, true)
		if err != nil {
			return nil, listTransportError(err)
		}
		if resp.StatusCode != http.StatusOK {
			return nil, errorFor("GET", "?list-type=2", resp, s.withheld())
		}
		var res listBucketResult
		if err := xml.Unmarshal(data, &res); err != nil {
			// No %w: the error wraps nothing, so no caller can reach xml's text.
			return nil, fmt.Errorf("store: parse listing: body not shown (%d bytes, not a ListObjectsV2 result)", len(data))
		}
		for _, c := range res.Contents {
			if !strings.HasPrefix(c.Key, prefix) {
				return nil, errors.New("store: listing returned a key that does not begin with the prefix asked for")
			}
			if after != "" && c.Key <= after {
				return nil, errors.New("store: listing returned a key that does not sort after the start asked for")
			}
			out = append(out, ObjectInfo{Key: c.Key, Size: c.Size, ETag: cleanETag(c.ETag)})
		}

		// A server that sends more keys than asked is cut to max here, and
		// nothing more is requested even if it says more follow.
		if max > 0 && len(out) >= max {
			return out[:max], nil
		}
		if !res.IsTruncated {
			return out, nil
		}
		if res.NextContinuationToken == "" {
			return nil, errors.New("store: listing truncated with no continuation token")
		}
		if _, seen := sent[res.NextContinuationToken]; seen {
			return nil, errors.New("store: listing did not advance: the server repeated a continuation token")
		}
		token = res.NextContinuationToken
		sent[token] = struct{}{}
	}
}

// cleanETag strips the quotes S3 wraps ETags in.
func cleanETag(s string) string {
	s = strings.TrimPrefix(s, "W/")
	return strings.Trim(s, `"`)
}
