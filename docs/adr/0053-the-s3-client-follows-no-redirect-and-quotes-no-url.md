# 0053. The S3 client follows no redirect, and its errors quote no URL

**Status:** Accepted, by the owner's decision of 2026-12-16
**Date:** 2026-12-16
**Revised:** 2026-12-17 — cross-reference only: ADR 0059 decides #233, Go's own
log line. Each line of the standard logger becomes one `Warn` record of strata's
log that names the source file and line and shows none of the line's text. The
bullet on Go's own log line under *What this does not decide* gains a sentence
saying so. No decision moved.
**Revised:** 2026-12-22 — for ADR 0063 §9 (#15), which raises the number of idle
connections that the client keeps to 128. So `NewS3` now sets two fields of the clone,
`MaxIdleConns` and `MaxIdleConnsPerHost`. §1's first and third bullets and review check 2
are corrected. The idle timeout is still the default's. No decision on redirects or on
errors moved.
**Issue:** #191

## Context

`NewS3` gives the S3 client an `http.Client`. Go's `http.Client` follows a redirect by
itself, with these effects (*Sources*):

- A `301`, `302` or `303` turns a `PUT` into a `GET` with no body. If the target answers
  `200`, `Put` and `PutIfMatch` report a write as done that the bucket never received.
- A `307` or `308` sends the `PUT` again, with its body, to the target.
- To another port of the same host, or to a subdomain of it, every header goes with the
  request. To another host, `Authorization` is dropped, but `X-Amz-Security-Token` and
  every other header still go.
- The client parses `Location` before any redirect policy runs. A `Location` it cannot
  parse is quoted in the error.
- Every error of `http.Client.Do` is a `*url.Error`, whose text quotes the request URL.

ADR 0037 left redirects open (*What this does not decide*, *Redirects*), as audit findings
1 and 2. ADR 0039 §10 removed the URL from the transport error of `List` only, and its
Assumption 29 left the other methods to an issue. Both are #191.

**The owner's decision of 2026-12-16:** the client follows no redirect, and `CHANGES` marks
that `BREAKING:`.

## Decision

### 1. The client sends each request to the endpoint and follows no redirect

- `S3` holds a `*http.Transport` and no `*http.Client`. `NewS3` sets it to
  `http.DefaultTransport.(*http.Transport).Clone()`. It changes two fields of the clone,
  `MaxIdleConns` and `MaxIdleConnsPerHost`, which ADR 0063 §9 decides.
- `(*S3).do` sends each try with the transport's `RoundTrip`. `RoundTrip` returns a `3xx`
  reply as it is, and sends nothing more.
- The clone keeps the other defaults of `http.DefaultTransport`. These include the proxy
  from the environment, a dial timeout of 30 s, a TLS handshake timeout of 10 s, HTTP/2
  over TLS, and the idle timeout of 90 s.

### 2. A 3xx is an error

No method accepts a `3xx`. So each method gives it to `errorFor`, as it gives a `400`.

- `errorFor` does not change. A `3xx` whose error document has no `Code` that `errorFor`
  classifies is an error that is not typed. Its text is ADR 0037 §3's:
  `store: <METHOD> <key>: HTTP <status> <Code or status text>...`.
- `do` does not try a `3xx` again. Only a `5xx`, a `429`, no reply, and a `GET` body that
  breaks off are tried again (ADR 0050 §1).

| Method | A 3xx gives |
|---|---|
| `Get`, `GetWithETag`, `GetRange`, `Head`, `List` | an error, and no data |
| `Put` | an error. The object may be unchanged. |
| `PutIfMatch` | an error that is not typed. The root pointer is in doubt, and one read settles it (ADR 0022). |
| `Delete` | an error. Only a `404` is a success. |

### 3. The request reaches the endpoint only

- `Authorization`, `X-Amz-Security-Token` and the body go only to the host and port of
  the endpoint.
- **`GetBody` stays set** on every request that has a body. The transport can then send
  the request again on a new connection if it wrote none of it on a reused one
  (`shouldRetryRequest`, `nothingWrittenError`). The server received nothing the first
  time, so this is not a second try. `PutIfMatch` is still sent once.
- A request with an empty body keeps `http.NoBody` and a `Content-Length` of 0, as today.

### 4. A transport error names the method and the path, never the URL

When `RoundTrip` returns an error, and neither the caller's context nor the progress limit
of ADR 0054 ended the try, the error of that try is:

- `fmt.Errorf("store: %s %s: %w", method, u.Path, err)`, which wraps the cause;
- `errors.New("store: " + method + " " + u.Path + ": [redacted]")` instead, if
  `spellsSecret(err.Error(), s.withheld())` is true. That error wraps nothing.

If the last try ends in this way, `do` returns that error. The rule is in `do`, so it holds
for every method.

- **`<path>`** is `u.Path`, the path that the error for a `5xx` already shows. With
  path-style addressing it is `/<bucket>/<key>`, or `/<bucket>` for `List`. With the
  bucket in the host name it is `/<key>`, or `/` for `List`.
- **What the cause can quote.** `RoundTrip` gives no `*url.Error`, and the transport's
  own errors quote no request URL. A cause can still quote the address of the endpoint or
  of the proxy, a status line or header line that it could not parse, and a proxy's
  status text.
- **Why redact.** A server can put a credential that it received into its status line.
  Go then quotes it with `%q` (`malformed HTTP status code "..."`). `spellsSecret` is
  ADR 0037's test: a credential, or the SigV4 marker `AWS4-HMAC-SHA256`. A credential that
  a server sends in pieces is not caught, as ADR 0037 Assumption 19 says.
- **What a caller can still match.** `errors.Is` and `errors.As` reach the cause, for
  example a `net.Error`, unless the cause was redacted.

### 5. `List` returns the error of `do` as it is

`listTransportError` is removed. ADR 0039 §10's label `store: GET ?list-type=2: ` is
replaced by §4's label, `store: GET <path>: `. Tests 13 and 14 of ADR 0039 §10 expect
the new label, `store: GET /b: `, and nothing else in them changes. The label still
quotes no query, so the rule of ADR 0039 §10 still holds: no error of `List` quotes a
continuation token, a key or the prefix.

### 6. `--check` gets no new probe

A redirect makes each row of `--check` that sends a redirected request fail, and the
error names the status. A probe for redirects would add nothing to that.

### 7. The rules and TLA+

- **The state rule.** Exemption E7 covers `(*S3).do`. Nothing here adds a named state.
  **The policy rule** does not reach this change, because nothing decides whether a caller
  may act.
- **TLA+.** `CommitProtocol`'s `SwapOK` always applies `WriteRoot`. That is true only if a
  `2xx` is the bucket's answer to the request as it was sent. The module's header gains
  that assumption as J28, as a comment only. A `3xx` on the swap is an error that is not
  typed, which `SwapFailed` already stands for. No action, variable, property or
  configuration changes.
- **The trace pass.** `S3.Put`, `S3.PutIfMatch`, `S3.GetWithETag` and `errorFor` have rows
  in `docs/tla/trace.tsv`. The architect reads those rows against coder's commit and then
  moves the *Checked against* statements (ADR 0013 §8). The session then runs
  `bash scripts/tla.sh full`. Done on 2026-12-17 against `56f0079`, for ADR 0053 and
  ADR 0054 together: the eighteen rows stood unchanged.

**What review checks:**

1. `internal/store/s3.go` uses no `http.Client`, and nothing in it can follow a redirect.
2. `NewS3` clones `http.DefaultTransport`, and sets no field of the clone but
   `MaxIdleConns` and `MaxIdleConnsPerHost` (ADR 0063 §9).
3. Each method's accepted statuses are as at `8e115f3`, so a `3xx` reaches `errorFor`.
4. `do` does not retry a `3xx`, and `PutIfMatch` still passes `retry` false.
5. Every request with a body has a `GetBody` that gives the same bytes again.
6. Every transport error that `do` returns has §4's label, and is redacted as §4 says.
7. `listTransportError` is gone, and `List` returns the error of `do` as it is.
8. `errorFor`, `describeError` and `spellsSecret` do not change.
9. The `TLA+:` lines of `GetWithETag`, `Put`, `PutIfMatch` and `errorFor` do not change.

### 8. What the tests show

The tests are in `internal/store/s3_redirect_test.go`, and two tests in
`internal/store/s3_list_pages_test.go` change. Each test uses an `httptest.Server` or a
listener in the test, with path-style addressing, the bucket `b`, and the credentials of
`error_redaction_test.go` with the session token.

- **R1. A redirect of a write.** Server A answers every request with a `302`, or a
  `307`, and a `Location` that names server B. Server B answers `200` with an ETag. For
  `PutIfMatch` and for `Put`, the call returns an error whose text holds `HTTP 302`, or
  `HTTP 307`. A receives exactly one request. B receives none, so no
  `X-Amz-Security-Token` reaches it.
- **R2. A redirect of a read.** As R1, with a `301` for `GetWithETag`, a `302` for
  `List`, a `307` for `Head`, and a `308` for `Delete`. Each returns an error that names
  its status, and B receives no request.
- **R3. A `Location` that cannot be parsed.** A answers a `302` with the `Location`
  `http://[` followed by the session token. The error names `HTTP 302` and does not hold
  the session token.
- **R4. A transport error quotes no URL.** The server closes each connection without an
  answer. For `Put` of `k` and for `GetWithETag` of `root`, the text begins
  `store: PUT /b/k: ` or `store: GET /b/root: `. It holds neither the server's URL nor
  `http://`. `errors.Unwrap` of the error is not nil, and `errors.As` finds no
  `*url.Error`.
- **R5. A cause that spells a credential is redacted.** A listener reads each request
  whole and answers with the status line `HTTP/1.1 <session token> OK`. The error of
  `GetWithETag` of `root` is exactly `store: GET /b/root: [redacted]`, and it wraps
  nothing. A status line that holds `AWS4-HMAC-SHA256` gives the same result.
- **R6. The new label of `List`.** ADR 0039 §10's tests 13 and 14 expect the label
  `store: GET /b: `. Everything else in them stays.

**The expected red run**, against the code without the fix:

| Test | Without the fix |
|---|---|
| R1 | fails: B receives a request, and the call succeeds |
| R2 | fails: the client follows each redirect to B |
| R3 | fails: the error quotes the `Location`, and so the token |
| R4 | fails: the text begins with the method and the quoted URL |
| R5 | fails: the error quotes the status line |
| R6 | fails: the label is `store: GET ?list-type=2: ` |

### 9. CHANGES

This line is pinned. The session adds it under *Unreleased*:

> BREAKING: strata follows no redirect from the S3 endpoint and fails the request with an error that names its status, where before it followed the redirect, sent the session token to the new address, and could report as stored a write that the bucket never received; if your endpoint redirects, give --endpoint the address that it redirects to.

The new text of transport errors gets no line, because it is the text of an error on a path
that already failed (ADR 0037 Assumption 12).

## Assumptions

Each is my judgement, except the decision that the owner made.

1. **A clone, not `http.DefaultTransport` itself.** Other code in the process cannot then
   change the settings of the S3 client. Each `S3` gets its own pool of connections. strata
   makes one `S3` for each process, so this costs nothing.
2. **Every `3xx` is refused in the same way,** `300` and `304` included. strata sends no
   request that expects one.
3. **A `3xx` is not tried again.** The next answer would be the same.
4. **A redacted error wraps nothing.** If it wrapped the cause, a caller could read the
   credential back from the chain.
5. **The label shows `u.Path`, not the key.** It is the path that the error for a `5xx`
   and ADR 0050's error already show, so one call gives one path in every error.
6. **The cause of a body that breaks off is not redacted.** ADR 0050 §2 left that open, and
   it stays open (*What this does not decide*).
7. **No probe in `--check`** (§6).
8. **AWS's advice is not followed.** AWS says that a program must support redirects for a
   bucket with a location constraint. Its temporary redirects come from the default
   endpoint while the DNS name of a new bucket spreads. strata's default endpoint is the
   regional one, and an operator can name the regional endpoint with `--endpoint`. The
   owner decided this.

## Alternatives considered

- **`CheckRedirect` that returns `http.ErrUseLastResponse`.** `Client.do` parses
  `Location` before it calls `CheckRedirect`, so a `Location` that cannot be parsed still
  reaches the error text. The errors would still be `*url.Error`.
- **Following a `307` or `308` to the same host only.** Go compares host names without the
  port, so the token still goes to another port. AWS's example of a temporary redirect
  names another host, so it would help no real case.
- **Following a redirect and signing the request again for the target.** strata would sign
  requests for a host that the operator did not name.
- **A `listTransportError` for each method.** One rule in `do` covers every method and
  every later one.

## Consequences

- No write that the bucket did not receive is reported as done.
- The session token and the signature go only to the endpoint.
- An endpoint that redirects fails every request, and the error names the status. AWS's
  `PermanentRedirect` document names the right endpoint, and the error shows it (ADR 0037,
  E8).
- With AWS's default global endpoint, a new bucket in another region can fail for a time,
  until its DNS name has spread. strata's default endpoint is the regional one.
- Every transport error has a new text. A script that matched the old text, such as
  `Put "http://`, must change. That is not marked breaking, for the reason in §9.

## What this does not decide

- **The cause of a body that breaks off.** ADR 0050 §2's error
  `store: GET <path>: reading the reply: <cause>` is not redacted. Go can quote a line
  after a chunked body that it cannot parse.
- **Go's own log line.** The transport writes `Unsolicited response received on idle HTTP
  channel starting with %q` to the standard logger when a server sends bytes on an idle
  connection. Those bytes reach strata's standard error, not an error value. This is
  proposed as an issue. It became #233, and ADR 0059 decides it: the line becomes a
  record of strata's log that shows none of its text.
- **The proxy from the environment.** `HTTPS_PROXY` and the other variables still apply,
  as before.

## Sources

Go's source as installed here, release 1.27.4. `go.mod` names 1.24.

- `net/http/client.go`, lines 118 to 143: `RoundTrip` "must return err == nil if it
  obtained a response, regardless of the response's HTTP status code", and "should not
  attempt to handle higher-level protocol details such as redirects". Line 665:
  `failed to parse Location header %q`, before `c.checkRedirect` at line 711. Line 514:
  `redirectBehavior`. Lines 1017 to 1039: `shouldCopyHeaderOnRedirect` compares
  `Hostname()`, without the port, and allows a subdomain.
- `net/http/transport.go`, lines 47 to 58: the fields of `DefaultTransport`. Lines 822 to
  871: `rewindBody` and `shouldRetryRequest`, which resend a request that was not written
  when `GetBody` is set. Line 2042: a proxy's status text as an error.
- `net/http/request.go`, lines 942 to 973: `NewRequestWithContext` sets `GetBody` for a
  `*bytes.Reader`, and `NoBody` for an empty one. Line 97: `badStringError` quotes with
  `%q`.
- `net/http/response.go`, lines 172 to 186: `malformed HTTP status code`.
- AWS, *Request routing*, Amazon S3 User Guide:
  <https://docs.aws.amazon.com/AmazonS3/latest/developerguide/UsingRouting.html>. Read on
  2026-12-16. "Programs that make requests against buckets created using the CreateBucket
  API that include a CreateBucketConfiguration must support redirects." Temporary
  redirects are "most likely to occur immediately after buckets are created or deleted",
  from the default endpoint. A permanent redirect "does not contain a Location HTTP
  header". "For all Regions that launched after March 20, 2019, if a request arrives at
  the wrong Amazon S3 location, Amazon S3 returns an HTTP 400 Bad Request error." The
  example `307` names another host.
