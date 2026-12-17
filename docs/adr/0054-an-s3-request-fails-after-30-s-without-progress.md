# 0054. An S3 request fails after 30 s without progress, not after 30 s in all

**Status:** Accepted, by the owner's decision of 2026-12-16
**Date:** 2026-12-16
**Issue:** #226

## Context

`NewS3` gives its `http.Client` a `Timeout` of 30 s, unless `S3Config.Timeout` sets
another, and `cmd/strata` sets none. Go's timeout "includes connection time, any
redirects, and reading the response body" (*Sources*). So every request must end within
30 s, its body included.

- An object that needs more than 30 s on the link can never be fetched. At 1 Mbit/s that
  is an object above about 3.75 MB.
- A `Put` that needs more than 30 s can never succeed.
- A snapshot is the only object that grows with the filesystem. A snapshot that is too
  large for the link stops every start or every commit (ADR 0050, *What this does not
  decide*; ADR 0051 §3).
- A request that stalls is still found, but only because no request can last longer.

**The owner's decisions of 2026-12-16:**

1. An S3 request fails only after 30 s in which it makes no progress. Nothing limits its
   total time. The 30 s is a constant, with no flag.
2. The final commit at shutdown keeps its limit of 60 s in all (ADR 0016 §3). The README
   states that limit.

## Decision

### 1. The limit

A try of a request fails when it makes no progress for the **progress limit**.

- The progress limit is 30 s, a constant in `internal/store`.
- `S3Config.Timeout` keeps its name. It now means the progress limit, not the time of
  the whole request.
- Zero means 30 s, as before. A negative value means no limit, as before. A positive
  value is the limit.
- `cmd/strata` sets no `Timeout`, so strata uses 30 s. No flag reaches it.

### 2. What progress is

Each try has its own timer, which starts when the try starts. These events set it back to
the full limit:

- **A piece of the request body is read** by the transport, one byte or more.
- **The headers of the reply arrive**, when `RoundTrip` returns a reply.
- **A read of the reply's body returns** one byte or more.

The timer stops when the body of the reply is closed, or when the try fails before a
reply. So the limit covers the dial, the TLS handshake, the request, the wait for the
headers, and the whole body of the reply. That includes what `errorFor` and `drain` read.

The transport reads the next piece of a request body only when the socket has taken the
piece before it (`transfer.go`, `writeBody`). So a piece that is read shows that the
previous one has left the process.

### 3. How `do` does it

This is the mechanism. Coder may choose the names.

- For each try, `do` makes a context with `context.WithCancelCause(ctx)` and a timer with
  `time.AfterFunc(limit, ...)`. When the timer fires, it cancels the try's context with an
  unexported sentinel cause. The request uses the try's context.
- **The request body** is a wrapper around a new `*bytes.Reader` of the bytes. The
  wrapper's `Read` resets the timer when it returns one byte or more. The wrapper does not
  implement `io.WriterTo`, so the transport reads it in pieces. `GetBody` returns a new
  wrapper around a new reader of the same bytes (ADR 0053 §3).
- **An empty body** keeps `http.NoBody` and a `Content-Length` of 0. A wrapper there would
  make the transport send the body chunked.
- **When `RoundTrip` returns a reply**, `do` resets the timer and wraps `resp.Body`. The
  wrapper's `Read` resets the timer when it returns one byte or more. Its `Close` closes
  the body, stops the timer and cancels the try's context.
- **When `RoundTrip` returns an error**, `do` stops the timer and cancels the try's
  context.
- **With no limit**, `do` sets no timer.

### 4. The error

After a failed try, `do` decides the try's error in this order:

1. If the caller's context has ended, `do` returns `ctx.Err()` at once. This holds on the
   last try too, and before the headers as well as during a body (ADR 0050 §3).
2. If the try's timer fired, the try's error is
   `fmt.Errorf("store: %s %s: no progress for %v: %w", method, u.Path, limit, context.DeadlineExceeded)`.
   For a `PUT` of `/b/k` with the default limit, the text is
   `store: PUT /b/k: no progress for 30s: context deadline exceeded`.
3. If `RoundTrip` failed, the try's error is ADR 0053 §4's.
4. If the body of a `GET` could not be read whole, the try's error is ADR 0050 §2's,
   `store: GET <path>: reading the reply: <cause>`.

If the last try fails, `do` returns its error. The error of rule 2 matches
`context.DeadlineExceeded`, as the error of the client timeout did. A caller that wants to
know whether its own context ended asks `ctx.Err()`.

`<path>` is `u.Path`, as in ADR 0053 §4. The text holds no URL, query or credential.

### 5. The tries

A try that fails for want of progress is a failed try, as a try that timed out was.

- `Get`, `GetWithETag`, `GetRange`, `Head`, `Put`, `Delete` and each page of `List` get
  four tries, with waits of 200, 400 and 800 ms.
- `PutIfMatch` gets one try. A swap that stalls is an error that is not typed, so the root
  pointer is in doubt, and one read settles it (ADR 0022).
- Nothing limits the total time of a call. Only the caller's context can end a call that
  keeps making progress.

### 6. The limits that stay

| What | Limit |
|---|---|
| The final commit at shutdown | 60 s in all (ADR 0016 §3) |
| A prune pass | 60 s in all (ADR 0019 §2) |
| A dial | 30 s, from the transport's default dialer |
| A TLS handshake | 10 s, from the transport's defaults |
| A local-directory store, `store.Local` | none |

So a final commit whose snapshot needs more than 60 s on the link fails. strata then exits
with status 1, and the changes since the last commit are lost. The README states this
under *Honest limitations*.

### 7. A buffer that drains slowly

The socket's send buffer can still hold data after the transport has read the last piece
of a body. Linux allows that buffer up to 4 MB by default, depending on the memory. Until
the buffer is empty and the server answers, nothing resets the timer.

- 4 MB takes 30 s at about 1.1 Mbit/s. On a slower uplink, a `PUT` larger than the
  buffer can fail for want of progress although its data still moves.
- `Put` then tries again, and the same thing can happen each time.

This is recorded, not fixed (*What this does not decide*). The tests keep away from it.

### 8. The rules and TLA+

- **The state rule.** Exemption E7 covers `(*S3).do`. The timer and the two wrappers have
  no named states, so the state rule does not reach them. **The policy rule** does not
  reach this change, because nothing decides whether a caller may act.
- **TLA+.** `CommitProtocol`'s *Leaves out* list keeps "Requests that take effect after
  they return, and timeouts". A swap that stalls gives an error that is not typed, which
  `SwapFailed` and `SwapReplyLost` already stand for. The module's header gains a comment
  only. ADR 0022 Assumption 30 still holds: a conditional `PUT` that `do` gives up on can
  still apply at the store.
- **The trace pass.** It is the same pass as ADR 0053 §7.

**What review checks:**

1. Each try has its own timer, and every path of the try stops it: a failed
   `RoundTrip`, a closed body, and a `GET` body read in `do`.
2. The three events of §2 reset the timer, and nothing else does.
3. The request body wrapper does not implement `io.WriterTo`, and `GetBody` gives a new
   wrapper.
4. An empty body is `http.NoBody`.
5. The order of §4 holds, and the error of rule 2 has exactly that text and wraps
   `context.DeadlineExceeded`.
6. `S3Config.Timeout` of zero gives 30 s, and a negative one sets no timer.
7. `PutIfMatch` still passes `retry` false.

### 9. What the tests show

The tests are in `internal/store/s3_progress_test.go`. They set a short limit through
`S3Config.Timeout`, with path-style addressing and the bucket `b`.

- **P1. A slow download that keeps moving succeeds.** The limit is 1 s. The server
  answers `GetWithETag` of `root` with `200` and sends the body in 25 pieces, with a
  wait of 100 ms after each. The client has the last piece after 24 waits, so the call
  returns the whole body after at least 2.4 s. The server receives one request.
- **P2. A slow upload that keeps moving succeeds.** The limit is 1 s. `PutIfMatch` sends
  32 MiB. The server reads 64 KiB of the body every 25 ms for at least 2.5 s, then reads
  the rest at once, and answers `200` with an ETag. The call returns that ETag. The
  server receives one request and the whole body.
- **P3. A download that stalls fails.** The limit is 300 ms. Each answer to
  `GetWithETag` of `root` sends half of its body and then stalls. The error is exactly
  `store: GET /b/root: no progress for 300ms: context deadline exceeded`, and it matches
  `context.DeadlineExceeded`. The server receives four requests.
- **P4. A swap that stalls is sent once.** The limit is 300 ms. The server reads the
  request and never answers. The error of `PutIfMatch` of `k` is exactly
  `store: PUT /b/k: no progress for 300ms: context deadline exceeded`. It comes after at
  least 300 ms and less than 2.3 s. The server receives one request.
- **P5. An error body that stalls is bounded.** The limit is 300 ms. The server answers
  `Put` of `k` with `403` and a `Content-Length` of 1000, sends 10 bytes, and stalls. The
  call returns an error that names `HTTP 403` in less than 2.3 s. The server receives
  one request.
- **P6. A negative limit sets none.** `S3Config.Timeout` is -1. The server stalls as in
  P4. The caller's context ends after 1 s. `PutIfMatch` returns an error that matches
  `context.DeadlineExceeded` after at least 1 s. The server receives one request.

**The expected red run**, against the code without the fix:

| Test | Without the fix |
|---|---|
| P1 | fails: the client timeout ends each try after 1 s |
| P2 | fails: the client timeout ends the one try after 1 s |
| P3 | fails: the text says `reading the reply` and names the client timeout |
| P4 | fails: the text quotes the URL and names the client timeout. The count passes. |
| P5 | passes: the client timeout bounds the body too. It guards §2. |
| P6 | passes: a negative timeout set no limit before either. It guards §1. |

### 10. CHANGES

This line is pinned. The session adds it under *Unreleased*:

> A request to S3 fails after 30 s in which no data moves, where before it failed after 30 s in all, so a large snapshot can be stored and read over a slow link; a request that keeps moving has no time limit, but the final commit at shutdown must still end within 60 s.

It is not marked breaking, because no deployment has to act.

## Assumptions

Each is my judgement, except the owner's decisions in *Context*.

1. **The three events of §2 are progress.** Headers that arrive in pieces are not, so the
   wait for the headers is bounded by the limit.
2. **A piece of the request body that is read is progress**, although its bytes may wait
   in a buffer (§7).
3. **The timer runs until the body is closed**, so `errorFor` and `drain` are bounded.
4. **`S3Config.Timeout` keeps its name,** and zero and a negative value keep their
   meanings. A new name would change every test that sets it, for no gain.
5. **The words of the error,** `no progress for <limit>`. `%v` prints the limit as Go
   prints a `time.Duration`, such as `30s` or `300ms`.
6. **A stall during a body gives the error of §4 rule 2,** not `reading the reply`. One
   cause gives one text.
7. **A try that stalls is tried again,** for ADR 0050 §4's reasons.
8. **No minimum rate.** A server that sends one byte in each 30 s can hold a call for as
   long as it likes. The owner decided that nothing limits the total time.
9. **The send buffer of §7.** Linux documents its limit. I did not find the limit for
   macOS.

## Alternatives considered

- **A larger total timeout.** Any number fails a snapshot that is large enough.
- **A total timeout that grows with the size.** It needs a rate, and a slow link is
  exactly what it would refuse.
- **A minimum rate.** It needs a number. The owner chose no total limit.
- **Deadlines on the connection, through a custom dialer.** They apply to a connection,
  not to a request, and HTTP/2 shares a connection between requests.
- **The transport's `ResponseHeaderTimeout`.** It covers only the wait for the headers.
- **A flag.** The owner decided on a constant.

## Consequences

- A large snapshot can be stored and fetched on a slow link that still moves data.
- A request that stalls still fails after 30 s, and a stalled try is tried again as
  before.
- **A call that keeps moving has no bound.** The locks that ADR 0050 lists, such as
  `FS.commitMu` and a file's `openFile.mu`, can be held for as long as the call takes.
- **A slow server can hold a call.** A server, or anything between strata and the server,
  that sends one byte in each 30 s can hold a call for as long as it likes. Before, one
  call ended after about two minutes. `SIGINT` or `SIGTERM` still stops strata, and the
  final commit then has 60 s.
- A final commit that needs more than 60 s fails, and the changes since the last commit
  are lost.
- On an uplink slower than about 1.1 Mbit/s, a large `PUT` can fail although data still
  moves (§7).
- `strata verify` gives up on a bucket that never answers as before (ADR 0046 Assumption
  4). It does not give up on a bucket that answers slowly but steadily.

## What this does not decide

- **A minimum rate,** or any other bound on a slow server.
- **A flag for the limit.**
- **A longer limit for the final commit.** The 60 s stays, and the README states it.
- **The send buffer of §7.** A fix needs the time that the buffer takes to drain, which
  the transport does not show.
- **`store.Local`,** which has no time limit.

## Sources

Go's source as installed here, release 1.27.4. `go.mod` names 1.24.

- `net/http/client.go`, line 93: `Timeout` "includes connection time, any redirects, and
  reading the response body". Lines 1011 to 1015: `cancelTimerBody` stops the timer when
  the body is closed.
- `net/http/transfer.go`, lines 346 to 421: `writeBody` copies the body through
  `io.LimitReader` and `doBodyCopy`, so the body is read in pieces as the writer takes
  them.
- `net/http/transport.go`, lines 47 to 58: `DefaultTransport` dials with a timeout of
  30 s and has a TLS handshake timeout of 10 s. Line 3139: a cancelled request ends with
  `context.Cause` of its context.
- The Linux kernel, *IP Sysctl*: <https://docs.kernel.org/networking/ip-sysctl.html>.
  Read on 2026-12-16. `tcp_wmem` max: "Maximal amount of memory allowed for
  automatically tuned send buffers for TCP sockets", "Default: between 64K and 4MB,
  depending on RAM size." The rate of 1.1 Mbit/s is my calculation: 4 MiB in 30 s.
