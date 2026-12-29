package store

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

// S3 is a dependency-free S3 client covering the five verbs strata needs.
// It works against AWS S3 and against S3-compatible servers such as MinIO.
type S3 struct {
	// transport sends each try as it is, with no client in front of it, so
	// nothing follows a redirect: a 3xx reaches the caller as an answer, and
	// no request, credential or body goes to the host it names.
	transport *http.Transport
	endpoint  *url.URL
	bucket    string
	region    string
	creds     Credentials
	pathStyle bool

	// noProgress is the longest time a try may go without progress; zero or
	// less means no limit.
	noProgress time.Duration

	// maxRetries bounds retries of transient failures (5xx, 429, connection
	// errors, a GET body that breaks off, a try that makes no progress).
	// Conditional writes are never retried: a retry could turn a lost race
	// into a silent overwrite.
	maxRetries int
}

// defaultNoProgress is the limit of a try without progress when S3Config sets
// none.
const defaultNoProgress = 30 * time.Second

// maxIdleConns is how many idle connections the S3 client keeps, to its one
// endpoint and in all, so that the block layer's 64 requests at once, and the
// probes' 128, do not open and close a connection for each request.
//
// Spec: docs/adr/0063-the-block-layer-checks-every-fetch-bounds-what-it-holds-and-decides-every-upload.md §9
const maxIdleConns = 128

// errNoProgress is the cause a try's context is cancelled with when the try
// made no progress for the limit.
var errNoProgress = errors.New("store: no progress")

// S3Config configures an S3 backend.
type S3Config struct {
	Endpoint  string // e.g. https://s3.us-east-1.amazonaws.com, or http://127.0.0.1:9000
	Bucket    string
	Region    string
	Creds     Credentials
	PathStyle bool

	// Timeout is the longest time a try may go without progress: without a
	// piece of the request body read, the reply's headers, or bytes of the
	// reply body. 0 means 30 s, and a negative value means no limit. Nothing
	// limits the total time of a request.
	Timeout time.Duration
}

// Spec: docs/adr/0053-the-s3-client-follows-no-redirect-and-quotes-no-url.md §1
// Spec: docs/adr/0054-an-s3-request-fails-after-30-s-without-progress.md §1
// Spec: docs/adr/0063-the-block-layer-checks-every-fetch-bounds-what-it-holds-and-decides-every-upload.md §9
// Spec: docs/adr/0076-a-flag-for-the-store-needs-an-s3-bucket-and-an-endpoint-names-only-a-server.md §2
func NewS3(cfg S3Config) (*S3, error) {
	if cfg.Bucket == "" {
		return nil, fmt.Errorf("store: bucket is required")
	}
	if cfg.Region == "" {
		cfg.Region = "us-east-1"
	}
	var u *url.URL
	var err error
	if cfg.Endpoint != "" {
		if u, err = ParseEndpoint(cfg.Endpoint); err != nil {
			return nil, fmt.Errorf("store: the endpoint %w", err)
		}
	} else if u, err = ParseEndpoint("https://s3." + cfg.Region + ".amazonaws.com"); err != nil {
		return nil, fmt.Errorf("store: region %q gives an endpoint that %w", cfg.Region, err)
	}
	if cfg.Timeout == 0 {
		cfg.Timeout = defaultNoProgress
	}
	// A clone keeps the default's proxy, dial and TLS handshake limits, and
	// idle timeout. The number of idle connections is raised, and HTTP/2 is
	// off: its requests share a connection, so one that dies would stall them
	// all.
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.MaxIdleConns = maxIdleConns
	t.MaxIdleConnsPerHost = maxIdleConns
	t.Protocols = new(http.Protocols)
	t.Protocols.SetHTTP1(true)
	t.ForceAttemptHTTP2 = false
	// Protocols alone is not enough. Clone first prepares the default transport
	// for HTTP/2, which writes h2 into NextProtos, and the clone keeps that
	// list. The client would still offer h2, the server would choose it, and
	// the client would then speak HTTP/1.1 to it. The slice is a new one, since
	// the default transport may share the old one.
	if t.TLSClientConfig == nil {
		// Clone prepares nothing with GODEBUG=http2client=0.
		t.TLSClientConfig = new(tls.Config)
	}
	t.TLSClientConfig.NextProtos = []string{"http/1.1"}
	return &S3{
		transport:  t,
		endpoint:   u,
		bucket:     cfg.Bucket,
		region:     cfg.Region,
		creds:      cfg.Creds,
		pathStyle:  cfg.PathStyle,
		noProgress: cfg.Timeout,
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
// Each try goes to the transport as it is, so a redirect is never followed: a
// 3xx is an answer, returned like a 400, and not tried again. The error of a
// try that got no reply names the method and the path and never the URL; if
// its cause spells a credential, the cause is dropped.
//
// A try fails when it goes s.noProgress without progress: without the
// transport reading a piece of the request body, without the reply's headers,
// or without a read of the reply body that returns bytes. The timer runs until
// the reply body is closed, so the caller's close ends it. Nothing limits the
// total time.
//
// After a try that ends without a whole reply, do closes the transport's idle
// connections, just before the next try, or before it returns if none follows:
// what broke that connection may have broken them all, and each could cost a
// try. A 5xx or a 429 closes nothing, since its connection works, and neither
// does an ended ctx.
//
// Spec: docs/adr/0050-a-get-whose-body-breaks-off-is-tried-again.md §1, §2, §3
// Spec: docs/adr/0051-what-a-bucket-says-is-checked-before-it-is-used.md §2
// Spec: docs/adr/0053-the-s3-client-follows-no-redirect-and-quotes-no-url.md §1, §2, §3, §4
// Spec: docs/adr/0054-an-s3-request-fails-after-30-s-without-progress.md §1, §2, §3, §4, §5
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
	// broken says that the last try ended without a whole reply.
	broken := false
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
			if broken {
				// After the wait and not before it: a connection that dies or
				// becomes idle during the wait is closed too, and a caller that
				// gives up during the wait closes nothing.
				s.transport.CloseIdleConnections()
			}
		}
		broken = false

		tryCtx, cancel := context.WithCancelCause(ctx)
		p := newProgress(s.noProgress, cancel)
		req, err := http.NewRequestWithContext(tryCtx, method, u.String(), nil)
		if err != nil {
			p.end()
			return nil, nil, err
		}
		if body != nil {
			setBody(req, body, p)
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

		resp, err := s.transport.RoundTrip(req)
		if err != nil {
			p.end()
			// Checked here and not only in the wait, which the last try
			// never reaches.
			if ctx.Err() != nil {
				return nil, nil, ctx.Err()
			}
			broken = true
			switch {
			case context.Cause(tryCtx) == errNoProgress:
				lastErr = s.stalled(method, u)
			case spellsSecret(err.Error(), s.withheld()):
				// The cause is net/http's text, which can quote what a server
				// sent, so it is dropped whole and not wrapped.
				lastErr = errors.New("store: " + method + " " + u.Path + ": " + errRedacted)
			default:
				lastErr = fmt.Errorf("store: %s %s: %w", method, u.Path, err)
			}
			continue
		}
		p.touch()
		resp.Body = &progressBody{rc: resp.Body, p: p}
		if retry && (resp.StatusCode >= 500 || resp.StatusCode == 429) {
			drain(resp)
			if ctx.Err() != nil {
				return nil, nil, ctx.Err()
			}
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
				broken = true
				// The close above cancelled tryCtx too, but the cause of the
				// first cancel stays, so a stall is still told apart.
				if context.Cause(tryCtx) == errNoProgress {
					lastErr = s.stalled(method, u)
				} else {
					lastErr = fmt.Errorf("store: %s %s: reading the reply: %w", method, u.Path, err)
				}
				continue
			}
			// errorFor reads the body if the caller did not expect this status,
			// such as a 206 to a request without a range.
			resp.Body = io.NopCloser(bytes.NewReader(data))
			return resp, data, nil
		}
		return resp, nil, nil
	}
	if broken {
		// For the next call, which would find the same connections.
		s.transport.CloseIdleConnections()
	}
	return nil, nil, lastErr
}

// stalled is the error of a try that made no progress for the limit.
func (s *S3) stalled(method string, u *url.URL) error {
	return fmt.Errorf("store: %s %s: no progress for %v: %w", method, u.Path, s.noProgress, context.DeadlineExceeded)
}

// setBody gives req the body, and a GetBody that returns the same bytes again,
// so that the transport can send again a request it never wrote on a reused
// connection.
func setBody(req *http.Request, body []byte, p *progress) {
	if len(body) == 0 {
		// A body other than http.NoBody with a length of 0 would be sent
		// chunked.
		req.Body = http.NoBody
		req.GetBody = func() (io.ReadCloser, error) { return http.NoBody, nil }
		req.ContentLength = 0
		return
	}
	req.Body = &progressReader{r: bytes.NewReader(body), p: p}
	req.GetBody = func() (io.ReadCloser, error) {
		return &progressReader{r: bytes.NewReader(body), p: p}, nil
	}
	req.ContentLength = int64(len(body))
}

// progress is the no-progress timer of one try. When it fires it cancels the
// try's context with errNoProgress. touch and end run on the transport's
// goroutines and the caller's, so the timer is held under mu.
//
// Spec: docs/adr/0054-an-s3-request-fails-after-30-s-without-progress.md §2, §3
type progress struct {
	limit  time.Duration
	cancel context.CancelCauseFunc

	mu      sync.Mutex
	timer   *time.Timer // nil when there is no limit
	stopped bool
}

// newProgress arms the timer of a try, unless limit is zero or less, which
// means no limit.
func newProgress(limit time.Duration, cancel context.CancelCauseFunc) *progress {
	p := &progress{limit: limit, cancel: cancel}
	if limit > 0 {
		p.timer = time.AfterFunc(limit, func() { cancel(errNoProgress) })
	}
	return p
}

// touch records progress: the timer starts the full limit again.
func (p *progress) touch() {
	p.mu.Lock()
	defer p.mu.Unlock()
	// After end a late read of the request body must not arm it again.
	if p.timer != nil && !p.stopped {
		p.timer.Reset(p.limit)
	}
}

// end stops the timer and cancels the try's context. A cause set before,
// such as errNoProgress, stays.
func (p *progress) end() {
	p.mu.Lock()
	p.stopped = true
	if p.timer != nil {
		p.timer.Stop()
	}
	p.mu.Unlock()
	p.cancel(nil)
}

// progressReader is a request body that counts each piece the transport reads
// as progress. It has no WriteTo on purpose: with one, io.Copy would hand it
// the connection and the body would go in a single call, one progress event.
//
// Spec: docs/adr/0054-an-s3-request-fails-after-30-s-without-progress.md §2, §3
type progressReader struct {
	r *bytes.Reader
	p *progress
}

func (b *progressReader) Read(q []byte) (int, error) {
	n, err := b.r.Read(q)
	if n > 0 {
		b.p.touch()
	}
	return n, err
}

func (b *progressReader) Close() error { return nil }

// progressBody is a reply body that counts each read that returns bytes as
// progress. Close ends the try's timer and context, so every path that closes
// the body stops the timer.
//
// Spec: docs/adr/0054-an-s3-request-fails-after-30-s-without-progress.md §2, §3
type progressBody struct {
	rc io.ReadCloser
	p  *progress
}

func (b *progressBody) Read(q []byte) (int, error) {
	n, err := b.rc.Read(q)
	if n > 0 {
		b.p.touch()
	}
	return n, err
}

func (b *progressBody) Close() error {
	err := b.rc.Close()
	b.p.end()
	return err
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

// forbiddenError is the error for an answer with status 403. It matches
// ErrForbidden, but it has no Unwrap: ADR 0037 §3 says that the error wraps
// nothing.
//
// Spec: docs/adr/0069-the-new-backend-answers-each-call-from-one-view-and-a-read-waits-while-the-store-is-away.md §20
type forbiddenError struct{ text string }

func (e *forbiddenError) Error() string        { return e.text }
func (e *forbiddenError) Is(target error) bool { return target == ErrForbidden }

// answerError returns the error with this text for an answer with this status.
// Only the status decides what it matches, never a code that the server sent.
func answerError(status int, text string) error {
	if status == http.StatusForbidden {
		return &forbiddenError{text: text}
	}
	return errors.New(text)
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
		return answerError(resp.StatusCode, text+": "+errRedacted)
	}
	return answerError(resp.StatusCode, b.String())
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
// transport error, a 5xx, a 429 or a try that made no progress for the
// limit, so an attempt can take effect while Put still returns an error.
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
// that gets no response is reported by do's error, which is labelled
// `store: GET <path>: `, with the bucket's path and no query, so it quotes
// no part of the query. A cause that spells a credential is dropped by do.
//
// Spec: docs/adr/0037-an-s3-error-is-reported-by-its-named-fields-never-its-body.md §3
// Spec: docs/adr/0039-a-filesystem-is-created-only-in-an-empty-bucket.md §10
// Spec: docs/adr/0051-what-a-bucket-says-is-checked-before-it-is-used.md §1, §2
// Spec: docs/adr/0053-the-s3-client-follows-no-redirect-and-quotes-no-url.md §5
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
			return nil, err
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
