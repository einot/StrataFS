# 0054. An S3 request fails after 30 s without progress, not after 30 s in all

**Status:** Accepted, by the owner's decision of 2026-12-16
**Date:** 2026-12-16
**Revised:** 2026-12-22 — for #15. ADR 0063 §9 lets the client keep 128 idle connections,
so dead ones could use up every try of a call. §5 gains *Dead idle connections*: after a
try that ends without a whole reply, `do` closes the idle connections. §8 gains review
checks 8 to 10, and §9 gains tests P7 to P16. Assumptions 10 to 14, three alternatives,
two consequences and the open gaps on HTTP/2 are new. §1 and Assumption 3 now name a case
on HTTP/2 that the limit does not reach. The limit, the errors, the number of tries and
the waits did not change. The rule is the architect's decision, after a review
finding, and not one of the owner's decisions below.
**Issue:** #226; with #15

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
- **One case escapes the limit.** On HTTP/2, a blocked write of one request can hold a
  `GET` on the same connection for longer (§5).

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

**Dead idle connections.** A failover or a network change can drop connections without
closing them. Every idle connection can then be dead, and the client keeps up to 128 of
them (ADR 0063 §9). Without a rule, each of the four tries can take another dead one and
stall for 30 s. The call then fails although the endpoint is healthy.

So `do` calls the transport's `CloseIdleConnections` after a try that ends **without a
whole reply**, as this table defines it:

| How the try ends | Are the idle connections closed? |
|---|---|
| `RoundTrip` returns an error, a stall included | yes |
| The body of a `GET` answered `200` or `206` breaks off or stalls | yes |
| A `5xx` or a `429` that is tried again, also if its own body breaks off or stalls | no. The connection carried the status, and `drain` ignores the error of that body. |
| Any other reply, or an object above the read's limit (ADR 0051 §2) | no |
| The caller's context ends, during the try or during the wait after it | no. That says nothing about the connections. |

- **When.** If another try follows, `do` closes them after the wait, just before that try.
  If the last try ended without a whole reply, `do` closes them before it returns the
  error. So each such try closes them at most once. If the caller's context ends during the wait, `do` returns
  `ctx.Err()` and closes nothing, although the try before the wait failed.
- **The last try and `PutIfMatch` are included,** for the benefit of the next call. After a
  swap that stalls, that is the read of the root pointer that ADR 0022 needs.
  `PutIfMatch` still gets one try, because closing connections sends no request.
- **What it gives on HTTP/1.1.** If all idle connections die together, a call normally
  loses one try to them. The next try dials, or takes a connection that has just carried a
  reply. This is not guaranteed. If another caller's context ends just as it is given a
  dead connection, the transport can hand that connection to a call that waits for one.
- **What it costs.** Connections in use are not touched. Healthy idle ones are lost, and
  each costs a new dial and TLS handshake. When many calls fail together, each closes the
  idle connections once. This is acceptable. Such a try has already failed, and a stalled
  one has cost 30 s. A `5xx` or a `429` closes nothing, so a throttled bucket keeps its
  connections.
- **What it gives on HTTP/2.** An `https` endpoint can offer HTTP/2. All requests then
  usually share one connection. If the request that stalled was the only one on it, and it
  has no write that is blocked, the connection is normally idle after the wait. `do`
  closes it, and the next try dials. A `GET`, a `HEAD`, a `DELETE` and a small `PUT` fit in
  the socket's send buffer, so this normally holds for them.
- **What it does not give on HTTP/2.** A dead connection that is not idle stays, and the
  next try goes to it again. So it can still use up all four tries, in two cases:
  - **Another request is on the shared connection.**
  - **A large `PUT` is blocked in its own write.** This needs a flow-control window of the
    server that is larger than what the send buffer takes. Go's own server gives 1 MiB by
    default, and strata's default chunk is 1 MiB. The write has no deadline. `RoundTrip`
    returns, but the transport keeps the request on the connection while the write is
    blocked, however long the wait is. No other request is needed, and later calls of any
    method go to the same connection.

  The next call after a last try can also meet the dead connection, if the transport has
  not yet removed the failed request from it.
- **A blocked write can also hold a `GET` without a limit.** The blocked `PUT` holds the
  connection's write lock. A `GET` on the same connection that still has bytes of its reply
  to read needs that lock, to tell the server that it can send more. A wait for a lock
  ignores every context. So the progress limit, or the caller's context, cancels the try,
  but `do` stays in its read until the write ends or the connection closes. A close of the
  reply's body can wait in the same way, so `errorFor` and `drain` can too.

  These gaps on HTTP/2 are older than the 128 idle connections, which do not change them
  (*What this does not decide*).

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
8. `do` calls `CloseIdleConnections` in exactly the cases of §5's table, the last try and
   the one try of `PutIfMatch` included.
9. Before another try, that call comes after the wait and not before it. HTTP/2 needs this
   (Assumption 11).
10. Nothing else in `internal/store` outside the tests calls `CloseIdleConnections`.

### 9. What the tests show

Tests P1 to P6 are in `internal/store/s3_progress_test.go`. They set a short limit through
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

Tests P7 to P16 are in `internal/store/s3_dead_conns_test.go`, for §5's *Dead idle
connections*. All but P12 run over HTTP/1.1. They first open 8 connections with 8 `Get`s at
once, and leave them idle. P12 opens one, with one `Get`. The server knows which connection
each request comes on. A connection that is opened in this way is **old**, and any later
one is **new**. If this first step makes any other number of requests or connections, the
test stops with a fixture error, since a late dial would look new. The first step runs with
a limit of 5 s, so that a slow machine does not fail it. The rest runs with 1 s.

- **P7. Dead idle connections cost one try.** The server never answers a request on an old
  connection, and answers one on a new connection. `Put`, `Delete` and `GetWithETag` each
  succeed. The server receives one request on an old connection and one on a new one.
- **P8. A broken body counts too.** An old connection answers `GetWithETag` with half of
  the body, and then stalls or closes. The call returns the whole body. The server
  receives one request on an old connection and one on a new one.
- **P9. A swap that stalls is sent once and spares the next call.** The server is as in
  P7. `PutIfMatch` fails after one request, on an old connection. The next `GetWithETag`
  succeeds with one request, on a new connection.
- **P10. A `503` or a `429` closes nothing.** The server answers the first `Put` with that
  status, and the next request with `200`. The `Put` succeeds after two requests, and no
  new connection is opened. In a third case, the server answers every try of a `Put` with
  an empty `503`. The `Put` returns an error after four requests, the next `GetWithETag`
  succeeds, and no new connection is opened.
- **P11. A caller that gives up closes nothing.** The server holds a `Put`, and the caller
  cancels it. The `Put` returns `context.Canceled`. The next `GetWithETag` succeeds, and
  no new connection is opened.
- **P12. HTTP/2, with one request at a time.** The server offers HTTP/2 over TLS. After
  one `Get`, it never answers a request on that connection. `Put` succeeds, with one
  request on the old connection and one on a new one. P12 cannot show §5's blocked write,
  because its server reads the body.
- **P13. A reply after a dead connection closes nothing.** The server never answers a
  request on an old connection. It answers the first request on a new connection with an
  empty `503`, and the next with `200`. `Put` succeeds. The server receives one request on
  an old connection and two on one new connection, and only one new connection is opened.
- **P14. The last try of four closes them too.** The server answers three tries of a `Put`
  with a `503`, and never answers the fourth. The `Put` returns the error of a stall, after
  four requests on old connections. The server now answers no request on an old connection.
  The next `GetWithETag` succeeds with one request, on a new connection.
- **P15. A caller that gives up during the wait closes nothing.** The server answers two
  tries of a `Put` with a `503`, and never answers the third. The caller cancels after the
  server sees the third request go away, within the wait of 800 ms. The `Put` returns
  `context.Canceled` after three requests. The next `GetWithETag` succeeds on an old
  connection, and no new connection is opened. P15 also guards the order of review check 9.
- **P16. An object above the read's limit closes nothing.** `GetWithETag` with a limit of 8
  bytes gets a larger object. It returns an error that wraps a `*TooLargeError`, after one
  request. The next `GetWithETag`, without a limit, succeeds on an old connection, and no
  new connection is opened.

**The expected red run** of P7 to P16, against `468340c`:

| Test | Without the fix |
|---|---|
| P7 | fails: all four tries take an old connection, and the call returns an error |
| P8 | fails in the same way |
| P9 | fails: the `GetWithETag` stalls on four old connections |
| P10 | passes: it guards the row on `5xx` and `429` |
| P11 | passes: it guards the row on the caller's context |
| P12 | fails: all four tries go to the one old connection |
| P13 | fails: all four tries take an old connection |
| P14 | fails: the `GetWithETag` stalls on four old connections |
| P15 | passes: it guards the row on the caller's context, for the wait |
| P16 | passes: it guards the row on an object above the limit |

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
3. **The timer runs until the body is closed**, so `errorFor` and `drain` are bounded. On
   HTTP/2 this does not hold while another request's write is blocked on the same
   connection (§5).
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
10. **One rule for every `RoundTrip` error** (§5, *Dead idle connections*). Some, such as a
    dial that is refused, say nothing about the idle connections. To tell them apart would
    need the text or type of `net/http`'s errors, and would save little.
11. **The close comes after the wait.** On HTTP/2, `RoundTrip` returns before the transport
    has removed the cancelled request from the connection. A close at once can find the
    connection still in use and leave it. If no write is blocked, I expect the shortest
    wait, 200 ms, to be long enough, but nothing guarantees it. If the write of a large
    `PUT` is blocked, no wait is long enough (§5). The price of the wait is that another
    call can take a dead connection during it, and lose one try.
12. **The last try closes them too.** Until the next request asks for a connection, the
    transport also closes each connection that becomes idle. That can cost a few healthy
    ones.
13. **Closing takes little time.** It closes the connections one after another, in the
    goroutine of the call. Over TLS each close first writes an alert, with a limit of 5 s
    on HTTP/1.1. An idle connection has nothing left to send, so I expect no write to wait.
14. **A small race in Go on HTTP/2 is accepted.** A comment in Go's source says that a
    close can break a request of another caller that has just dialled. If the transport
    does not send it again itself, that try fails, and §5 applies to it. For `PutIfMatch`
    the root pointer is in doubt, and one read settles it (ADR 0022).

## Alternatives considered

- **A larger total timeout.** Any number fails a snapshot that is large enough.
- **A total timeout that grows with the size.** It needs a rate, and a slow link is
  exactly what it would refuse.
- **A minimum rate.** It needs a number. The owner chose no total limit.
- **Deadlines on the connection, through a custom dialer.** They apply to a connection,
  not to a request, and HTTP/2 shares a connection between requests.
- **The transport's `ResponseHeaderTimeout`.** It covers only the wait for the headers.
- **A flag.** The owner decided on a constant.
- **Close the idle connections as soon as a try fails** (§5). It spares other calls
  sooner. On HTTP/2 it can miss the dead connection (Assumption 11).
- **Close them after a `5xx` or a `429` too.** The connection has just worked. A throttled
  bucket would then get new handshakes on top of its load.
- **Keep fewer idle connections, or a shorter idle timeout.** Fewer than four idle
  connections would leave a try to dial, but ADR 0063 §9 needs 128. A shorter timeout only
  makes a dead pool less likely.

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
- On HTTP/1.1, idle connections that die together normally cost a call with four tries
  about 30 s, and no longer the call itself (§5). A final commit that meets them once, in
  such a call, can still end within its 60 s. `PutIfMatch` has one try, so a dead
  connection still fails it.
- After a try that ended without a whole reply, the next requests open new connections, also
  if the old ones were healthy.

## What this does not decide

- **A minimum rate,** or any other bound on a slow server.
- **A flag for the limit.**
- **A longer limit for the final commit.** The 60 s stays, and the README states it.
- **The send buffer of §7.** A fix needs the time that the buffer takes to drain, which
  the transport does not show.
- **`store.Local`,** which has no time limit.
- **A dead HTTP/2 connection that is not idle** (§5): one that several requests share, or
  one on which a large `PUT` is blocked in its write. The second can also hold a `GET` on
  that connection without a limit. There are three options to weigh later. The first two
  are settings of `HTTP2Config` that are off by default:
  - `SendPingTimeout` tests a silent connection with a ping, and closes it if no answer
    comes. By my reading of the source, it covers all of this. Its cost: a ping that waits
    behind a send buffer that drains slowly can close a live connection after
    `PingTimeout`, 15 s by default.
  - `WriteByteTimeout` closes a connection when a write fails to finish in time. It covers
    only the blocked write, and what that write holds up. Its cost: over TLS the limit is
    for a whole write, so a slow uplink can lose a connection that still moves bytes.
  - HTTP/1.1 only, so that no two requests share a connection. Its cost is more connections
    and handshakes, and ADR 0053 §1 keeps HTTP/2 today.

  Which of them strata uses, if any, is open.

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
- For §5's *Dead idle connections*, read on 2026-12-22:
  - `net/http/transport.go`, line 73: "Transports are safe for concurrent use by multiple
    goroutines." Lines 945 to 987: `CloseIdleConnections` "does not interrupt any
    connections currently in use". It takes the idle connections out under a lock, and
    then calls the HTTP/2 transport's own `CloseIdleConnections`. Lines 1201 and 1251:
    until the next request asks for a connection, one that becomes idle is closed.
  - `net/http/transport.go`, lines 844 to 889, and `request.go`, lines 1561 to 1575: the
    transport itself sends a `GET` or a `HEAD` again after a reused connection fails, but
    not a `PUT` or a `DELETE` that it has begun to write. It sends nothing again after a
    stall, because the try's context has ended.
  - `net/http/internal/http2/transport.go`, lines 939 to 955: `closeIfIdle` leaves a
    connection that has a request on it. Lines 1187 to 1229: a cancelled `RoundTrip`
    returns without waiting for the request to be removed.
  - The blocked write, in the same file: lines 1741 to 1755, `writeRequestBody` holds the
    connection's write lock while it writes and flushes. Lines 1548 to 1550: the request is
    removed only after that. Lines 819 to 863: the connection still takes requests.
    `internal/http2/http2.go`, lines 326 to 329: no deadline without a timeout.
    `internal/http2/config.go`, lines 55 and 60: the server's windows of 1 MiB.
  - The `GET` that a blocked write holds, in `internal/http2/transport.go`: lines 2439 to
    2449, a read takes the write lock to send a window update, and `flow.go`, lines 11 and
    48, says when. Lines 2462 to 2478: a close takes it too, if bytes are unread. "Acquiring
    this mutex can block indefinitely."
  - The costs of the two settings: `internal/http2/http2.go`, lines 330 to 340, one deadline
    for each write, and `crypto/tls/conn.go`, lines 153 to 158 and 187 to 203, a write that
    timed out fails every later one. `internal/http2/transport.go`, lines 2894 to 2904: on a
    live connection, only the answer to the ping ends its wait. `internal/http2/config.go`,
    line 65: the 15 s.
  - `net/http/transport.go`, lines 1457 to 1477 and 1169 to 1198: a connection that was
    given to a caller whose context ended goes to a call that waits.
  - `net/http/internal/http2/client_conn_pool.go`, lines 222 to 236: the race of
    Assumption 14, as a `TODO`.
  - `net/http/http.go`, lines 299 to 302: `SendPingTimeout`. "If zero, no health check is
    performed." Lines 309 to 312: `WriteByteTimeout`. In `internal/http2/transport.go`,
    lines 705 to 719, 1029 to 1038 and 1076 to 1082: a ping without an answer closes the
    connection, also with requests on it.
  - `crypto/tls/conn.go`, lines 1470 to 1483: the alert, and its limit of 5 s.
- The Linux kernel, *IP Sysctl*: <https://docs.kernel.org/networking/ip-sysctl.html>.
  Read on 2026-12-16. `tcp_wmem` max: "Maximal amount of memory allowed for
  automatically tuned send buffers for TCP sockets", "Default: between 64K and 4MB,
  depending on RAM size." The rate of 1.1 Mbit/s is my calculation: 4 MiB in 30 s.
