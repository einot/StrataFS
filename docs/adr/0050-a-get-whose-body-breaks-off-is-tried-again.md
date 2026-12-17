# 0050. A GET whose body breaks off is tried again

**Status:** Accepted
**Date:** 2026-12-14
**Revised:** 2026-12-14, cross-reference only: ADR 0051 §2 adds one reply that `do`
does not try again, an object above the read's limit. §1 gains a sentence saying so.
**Revised:** 2026-12-16, cross-reference only: ADR 0054 decides the timeout that *What
this does not decide* left to #226. A try now fails after 30 s without progress, with the
error `store: <METHOD> <path>: no progress for <limit>: context deadline exceeded`. A body
that stalls gets that error, not `reading the reply`. A slow body that keeps moving no
longer fails. §2, §4 and that bullet each gain a sentence saying so. Every other decision
stands.
**Issue:** #224

## Context

`(*S3).do` tries a request up to four times, but only until the headers of the
reply arrive. `GetWithETag`, `GetRange` and `List` then read the body, and each
returns an error of that read at once. So one connection that breaks after
`200 OK` fails a read on a mount with `NFS3ERR_IO`, and can fail a start.

The client timeout, 30 s, covers the body too. A body that stalls, or that needs
more than 30 s, therefore ends in the same way.

## Decision

### 1. The body of a GET is read inside the try

`(*S3).do` reads the body of a `GET` that is answered 200 or 206, and returns the
bytes:

```go
func (s *S3) do(ctx context.Context, method string, u *url.URL, body []byte, headers map[string]string, retry bool) (resp *http.Response, data []byte, err error)
```

- **One budget.** A body that cannot be read whole makes that try a failed one, like
  a request with no reply, a 5xx or a 429. All of them count towards the same four
  tries, with the same waits of 200, 400 and 800 ms.
- **One reply.** `data` is the whole body of the reply that `resp` describes. What a
  failed try received is dropped. So `GetWithETag` pairs the bytes with their own
  ETag, also if the object changed between two tries.
- **Each try is a new request**, signed again, with the same URL and headers.
- **The answer of the last request counts.** If an object is deleted between two
  tries, the result is `ErrNotFound`.
- **`resp.Body` still reads the same bytes**, from memory. So `errorFor` sees what it
  saw before if a server answers 206 to a request without a range.
- **A body above the read's limit is not read whole and not tried again**, if the context
  carries a limit (ADR 0051 §2).

For any other method or status, `data` is nil and `do` behaves as before:

- The status of an error reply classifies it, and `errorFor` ignores a body that is cut.
- `Put` and `Delete` ignore a body that is cut, because the call took effect.
- `PutIfMatch` is sent once.

`List` calls `do` for each page. So it fetches only the broken page again, with the
same token, and each page has its own four tries. It parses no part of a cut page.

### 2. The error

If the last try fails while it reads the body, the error is
`store: GET <path>: reading the reply: <cause>`, and it wraps the cause. `<path>` is
the path that the error for a 5xx shows. With path-style addressing it is the bucket and
the key, or the bucket alone for `List`. With the bucket in the host name it is the key,
or `/` for `List`, and the bucket is not named. If the last try fails in another way, the
error is the one that `do` gave before. `List` returns the new error as it is.

- The text holds no query, token, listed key, credential or body text (ADR 0037, ADR
  0039 §10). One exception stays open, as ADR 0037 leaves it for a header: `net/http`
  quotes a line that it cannot parse, and a chunked body can end with such lines.
- `errors.Is` finds `io.ErrUnexpectedEOF` if a body is shorter than its
  `Content-Length`. The error never matches a sentinel of `store`.
- The error of the client timeout matches `context.DeadlineExceeded`, although the
  caller's context is alive. A caller that wants to know asks its own `ctx.Err()`. Since
  ADR 0054, a body that stalls gives `store: GET <path>: no progress for <limit>: ...`,
  which still matches `context.DeadlineExceeded`.

### 3. A context that ends

- **During a body:** `do` returns `ctx.Err()` at once, on the last try too.
- **During a wait:** `do` returns `ctx.Err()`, as before. Neither sends another request.

### 4. A body that stalls or is slow is tried again

A stalled connection and a slow link give the same error after 30 s. A new try helps
with the first and not with the second. Both are tried again:

- A timeout before the headers is tried again already. One rule is simpler.
- Without it, one stalled connection still fails a read, which is this defect.
- The call on a slow link fails with or without the new tries. It now fails after
  about two minutes and not after 30 s, and fetches the object up to four times.
- Only a large snapshot is likely to need more than 30 s. A chunk, a root pointer and
  a page of a listing are small.

The right repair for a slow link is another timeout, not fewer tries (*What this does
not decide*). ADR 0054 makes that repair: a slow body that keeps moving no longer fails,
and a stalled one is still tried again.

### 5. A listing that arrives whole but does not parse is not tried again

Nothing shows that a new reply would differ. ADR 0037 §3's error stays.

### 6. `verify` keeps its second `Get`

ADR 0046 §4 gave as its reason that the client does not try a broken body again. That
is no longer so. The second `Get` stays for a fault that outlasts the client's tries,
and because wrong bytes need it. To remove it would change a table of outcomes and its
tests for little gain. ADR 0046's text is corrected.

### 7. The rules and TLA+

- **The state rule:** exemption E7 covers `(*S3).do`. Its reason holds, since the tries
  are still a bounded loop. The policy rule does not reach this.
- **No model changes.** A `GET` has no effect on the store. `GetRoot` and the probe's
  actions stand for one read at one instant, which is now the instant of the reply that
  arrived whole. It lies inside the call, as before. `ProbeFailed` stands for a read
  whose last try failed.
- **`trace.tsv` keeps its rows.** The architect reads the eleven rows that name
  `S3.GetWithETag`, `S3.Put` and `S3.PutIfMatch` against coder's commit, and then moves
  the `Checked against` statements (ADR 0013 §8).

## Assumptions

Each is my judgement.

1. Four tries and the present waits are enough. The issue asks for the same limits.
2. The words `reading the reply`. The raw `unexpected EOF` did not name the object.
3. The last failure is reported, and the number of tries is not.
4. §4, that a slow body is tried again, and §5.
5. A chunk, a root pointer or a page never needs 30 s on a link that is fit for use.

## Alternatives considered

- **A loop in each caller, around `do`.** It allows four times four tries.
- **No new try after a timeout.** §4.
- **Fetching only the missing bytes**, with a range and the ETag. It saves traffic for
  large objects only, and the two parts must be proved to be of one version.
- **A retry in `internal/blobfs`.** Each caller would need one.

## Consequences

- One broken or stalled connection no longer fails a read, a start or a command.
- A body that breaks at each try fails about 1.4 s later than before. One that stalls
  at each try fails after about two minutes, as a request without a reply does.
- A lock can be held for that time, for each such fetch:
  - `FS.commitMu`, by a commit that settles a root pointer in doubt;
  - one file's `openFile.mu`, by a write that needs the rest of a stored chunk, and by a
    flush that applies a pending trim. In a commit's settle pass that flush runs under
    `FS.commitMu` and the commit gate too (ADR 0012).

## What this does not decide

- **The timeout itself.** The 30 s covers the whole request. An object that needs longer
  can never be fetched, and a `Put` that needs longer can never succeed. A snapshot that
  is too large for the link then stops every start or every commit. A limit on the time
  without progress would fix both. That is #226. ADR 0054 decides it.
- **A body with neither a length nor chunked encoding** that ends early. It looks whole.
  The checks of what was fetched find it: a parse, or a digest.

## Sources

Go's source as installed here, release 1.27.4; `go.mod` names 1.24.

- `net/http/client.go` and `transport.go`: `Timeout` "includes connection time, any
  redirects, and reading the response body". A read of a body after it gives a
  `timeoutError`, which matches `context.DeadlineExceeded`.
- `net/http/transfer.go`: a body shorter than its `Content-Length` gives
  `io.ErrUnexpectedEOF`, and the lines after a chunked body are parsed as headers.
- `net/textproto/reader.go`: `malformed MIME header line: %q`.
