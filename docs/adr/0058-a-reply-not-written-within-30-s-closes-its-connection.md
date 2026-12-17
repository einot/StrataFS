# 0058. A reply not written within 30 s closes its connection

**Status:** Accepted, by the owner's decision of 2026-12-17
**Date:** 2026-12-17
**Issue:** #237

## Context

**The defect.** #237: "A reply write that never completes holds a connection slot
forever". ADR 0056 limits strata to 64 connections. At the limit, strata closes
the connection that has been idle longest, but only one with no call
outstanding. A call stays outstanding until its reply is written or dropped. A
reply write has no deadline. So a local client that sends calls and then stops
reading its replies fills the socket's send buffer, and the write blocks. That
call stays outstanding for ever, and the connection is never chosen to make
room. A client that does this on each of 64 connections keeps every new
connection out, the kernel client's reconnect included. The issue proposes a
deadline on each reply write, and a close of the connection when the write does
not finish in time.

ADR 0056 records the gap in *Consequences*, in Assumption 7 and in *What this
does not decide*. The README's *Honest limitations* records it too.

**The code today.** Read at `0f06778`, in `internal/sunrpc/rpc.go`.

- Each call runs in its own goroutine, which `serveConn` starts after `admit`
  (`rpc.go:599`). Its deferred calls free the slot, subtract 1 from the call
  count `pending`, and mark the call done in the WaitGroup (`rpc.go:603-605`).
- The goroutine takes `writeMu`, drops the reply if `connState` is
  `connClosed`, and calls `writeRecord(conn, reply)` (`rpc.go:616-621`).
  Nothing sets a write deadline.
- If the write fails, it logs the `Debug` record `write failed`, with `peer` and
  `err`, and closes the socket (`rpc.go:621-626`). The read loop's end then
  fires `connStopRead` and `connHangup` as usual.
- `afterIdleDeadline` reads the connection again, with no limit, while its call
  count is above 0 (`rpc.go:451`). `pickVictim` skips such a connection
  (`rpc.go:396`).
- `Shutdown`'s drain waits for every call. `run` gives it 10 s, `drainTimeout`
  (`cmd/strata/main.go:70`). At that bound `Shutdown` closes each socket that
  is still open (`rpc.go:315`), which ends a blocked write.

So a blocked reply write holds its connection's slot until the client leaves. It
also holds `Shutdown`'s drain until its bound.

**The owner's decisions of 2026-12-17** (decisions 5 to 7 of the v0.2.2 plan,
accepted as the architect recommended them):

5. A 30 s deadline on each reply write. A new unexported field `writeTimeout`,
   which `NewServer` sets to 30 s, as it sets `maxConns`. It is a constant in
   effect, with no flag, and a test may set it. Under `writeMu`, before each
   `writeRecord`, strata calls
   `conn.SetWriteDeadline(time.Now().Add(s.writeTimeout))`. The deadline is for
   each reply, not for the connection.
6. When a write fails with `os.ErrDeadlineExceeded`, strata closes the socket
   through the existing path. It logs the `Warn` record `reply not written in
   time, closed the connection`, with the keys `peer` and `timeout`. Every other
   write error keeps the `Debug` record `write failed`.
7. `pickVictim` does not change. The deadline is the whole fix.

Not breaking, and no exemption.

**Where the value comes from.** Linux's NFS server, knfsd, sets a send timeout of
30 s on each TCP connection that it accepts: `newsock->sk->sk_sndtimeo =
HZ*30;`. When a reply is sent short or fails, `svc_tcp_sendto` closes the
transport (*Sources*). The value is also ADR 0054's 30 s for an S3 request.

## Decision

### 1. The value

A new unexported field of `Server`, which `NewServer` sets:

```go
// writeTimeout bounds the write of one reply record (ADR 0058 §1).
writeTimeout time.Duration // NewServer: 30 * time.Second
```

It is a constant in effect. No flag, configuration key or environment variable
sets it. A test in package `sunrpc` may set it after `NewServer` and before
`Serve`, as it may set `maxConns` and `idleTimeout`. The behaviour below is for a
`writeTimeout` above 0. Nothing checks other values.

### 2. The deadline on each reply

In the call's goroutine, in its hold of `writeMu`, after the check that
`connState` is not `connClosed`, and right before `writeRecord`:

```go
conn.SetWriteDeadline(time.Now().Add(s.writeTimeout))
```

- Each reply gets its own deadline, from the moment its write starts. A reply
  that waits for `writeMu` behind another reply does not use up its own time
  while it waits.
- Nothing clears the deadline after a write. The next write sets its own.
- Go's `net.Conn` applies a write deadline to a write already blocked, and a
  write that it ends returns an error that wraps `os.ErrDeadlineExceeded`. Part
  of the reply may have been written (*Sources*).

### 3. A write that misses its deadline

If `writeRecord` returns an error that matches `os.ErrDeadlineExceeded` by
`errors.Is`, the goroutine:

1. closes the socket, `conn.Close()`, as the existing path does;
2. logs the `Warn` record of §4;
3. returns, as the existing path does, so its deferred calls run.

Any other error from `writeRecord` keeps today's path: the `Debug` record
`write failed`, with `peer` and `err`, and the close.

The connection then ends by the existing path, with no new state or event:

- the read loop's read fails on the closed socket, and the loop ends;
- it fires `connStopRead`, waits for its calls and fires `connHangup`;
- each other reply that is still to be written on it fails on the closed socket,
  takes the `write failed` path, and is lost;
- the connection unregisters, and its place among the 64 is free.

A partly written reply cannot be finished, because the stream would then be out
of step. So the close is required, not a choice.

### 4. The log record

| Level | Message | Keys |
|---|---|---|
| `Warn` | `reply not written in time, closed the connection` | `peer`, the connection's remote address, as `conn.RemoteAddr()` gives it; `timeout`, the value of `writeTimeout`, as a `time.Duration` |

It is written after the close. In the binary, ADR 0055's limit covers it. No other
record changes.

### 5. What does not change

- `pickVictim`, `admit`, `afterIdleDeadline`, `Shutdown`, `Serve`, `readRecord`,
  `writeRecord` and `dispatch`.
- `serverPhases`, `connPhases`, their tables and their `String` methods.
- `maxConns`, `idleTimeout`, `maxInFlight`, `maxRecord` and every read deadline.
- The wire format, flags, configuration, the printed mount options and the `vfs`
  interface.

### 6. The rules and TLA+

- **The state rule.** The deadline is a time, not a named state (ADR 0018 §2). The
  close uses the existing path, so no table changes and no event is added. No
  exemption is needed.
- **The policy rule** does not reach this. The deadline is a step the server
  takes on a timer. It comes from no caller (ADR 0018 §2), as ADR 0056 §8 says of
  the idle close.
- **The link.** No transition here is security-relevant. The connection machine
  is not (ADR 0033 §7).
- **TLA+.** NfsDurability's *Leaves out* list and its Assumption J10 leave out a
  connection that closes on its own while the server is `Serving`. This ADR adds
  a fourth way, after ADR 0056's three: a reply not written in time.
  - The close is the one a client makes when it leaves. The reply that missed its
    deadline, and every reply written on the connection after it, is lost with
    the connection, which J10 already allows.
  - The model's `Reply` counts each such reply as written. That only adds
    answers to a behaviour that Go does not give. So every property that speaks
    of answered calls still covers the code.
  - The module's text widens J10 and the *Leaves out* bullet to name it. No
    action, variable, property or configuration changes. That change is made in
    this ADR's PR, before coder's commit, as ADR 0056's was.
- **The trace pass.** `Server.serveConn` is in `docs/tla/trace.tsv`. After coder's
  commit, the architect reads its rows against it: `Admit`, `Refuse`, `StopRead`,
  `Reply`, `Hangup` and `DrainCalls`. The `Reply` row says that the write is made
  under `rpcConn.writeMu`, and drops the reply if `connState` is `Closed`. The
  deadline and the close are made in that hold, so the row should stand. Then
  the architect moves NfsDurability's *Checked against* statements (ADR 0013 §8).
  The session then runs `bash scripts/tla.sh full`.

**What review checks:**

1. `NewServer` sets `writeTimeout` to `30 * time.Second`, and no flag or key sets
   it.
2. `SetWriteDeadline` is called in the hold of `writeMu`, after the `connClosed`
   check and right before each `writeRecord`, from `time.Now()` plus
   `writeTimeout`.
3. A deadline error is told apart with `errors.Is(err, os.ErrDeadlineExceeded)`.
   It closes the socket and makes §4's record, with its level, message and keys.
4. Every other write error keeps the `Debug` record `write failed` and the close.
5. The goroutine's deferred calls, their order and the early return after the
   calls' context is done do not change.
6. `pickVictim`, `afterIdleDeadline`, `admit` and `Shutdown` do not change.
7. `lifeMu` is not taken on this path, so `lifeMu` and a `writeMu` are still
   never held together (ADR 0033 §4).
8. `serveConn`'s `Spec:` line adds
   `docs/adr/0058-a-reply-not-written-within-30-s-closes-its-connection.md §1, §2, §3, §4`,
   after a `; `. Its `TLA+:` line does not change.

### 7. What the tests show

The tests are in package `sunrpc`, in a new file. Every wait is bounded at 5 s or
less. No test calls `t.Parallel`. Each test releases every server, connection and
held handler in its cleanup. A test may set `maxConns`, `idleTimeout` and
`writeTimeout` after `NewServer` and before `Serve`. If a new connection is
refused, a test dials again every 50 ms, for up to 5 s, as ADR 0056 §9 has it.

To make a reply write block, a client must leave unread more than the socket
buffers of both ends hold. A test leaves at least 64 MiB of replies unread, so
that the write blocks on macOS and on Linux.

- **W1. The value.** `NewServer` sets `writeTimeout` to `30 * time.Second`.
- **W2. The done-when test.** `maxConns` 1 and `writeTimeout` 300 ms. The handler
  answers each call with a reply body of 8 MiB. Connection A sends 8 calls and
  never reads. A new connection B is then served within 5 s, with the retry above:
  a call it sends is answered. Exactly one `Warn` record
  `reply not written in time, closed the connection` is logged, with the keys
  `peer` and `timeout`, and `timeout` is 300 ms.
- **W3. The deadline is for each reply.** `writeTimeout` 300 ms. The handler
  waits 100 ms and then answers with an empty body. On one connection the client
  sends 10 calls, one after another, and reads each reply before it sends the
  next. All 10 are answered, over at least 1 s in all. No record with W2's
  message is logged.
- **W4. A blocked reply no longer holds the drain.** `writeTimeout` 1 s. The
  handler answers each call with a reply body of 8 MiB. One connection sends 8
  calls and never reads. 300 ms later, `Shutdown` starts with a context of 5 s.
  It returns nil within 2 s of its start.

ADR 0033's tests L1 to L8, ADR 0056's N1 to N9, ADR 0057's M1 to M7, and every
other existing test, still pass.

**The expected red run**, against the code without the fix: the file sets
`writeTimeout`, which does not exist there, so the package's whole test binary
fails to build in that run, older tests included. That is expected, as in
ADR 0056 §9. With the field added and nothing else, the results would be:

| Test | Without the deadline |
|---|---|
| W1 | fails: the field is 0 |
| W2 | fails: A keeps its place, and B is never served |
| W3 | passes: it guards that the deadline is not one for the connection |
| W4 | fails: the drain waits for its bound, and `Shutdown` returns the context's error after 5 s |

### 8. Compatibility

**Not breaking.** No deployment has to act. No flag, key, format or mount option
changes. A kernel NFS client reads its replies as they arrive, so a reply on
loopback is written in far less than 30 s. A client whose connection is closed
connects again and sends its calls again, as after an eviction (ADR 0056 §10).

### 9. CHANGES

This line is pinned. The architect adds it under *Unreleased* after coder's
commit has landed:

> strata closes a connection whose client does not read a reply within 30 s, where before that connection kept one of the 64 places until its client left, so that 64 such connections could keep a remount out.

It is not marked breaking, for the reasons in §8.

## Assumptions

Each is my judgement, except the owner's decisions in *Context*.

1. **A deadline for the whole reply, not for progress.** Go's write deadline
   ends a write at a fixed time. A deadline that moved with each piece written
   would need the reply to be written in pieces. A reply on loopback is at most a
   little over 1 MiB, for a `READ`, so 30 s leaves a slow but live client ample
   time.
2. **knfsd's 30 s is the same kind of limit.** I read that `sk_sndtimeo` bounds
   one send, and that a short send closes the transport, from a tool's summary of
   the source. I did not check whether Linux restarts the timer as data moves.
3. **The deadline starts when the write starts**, not when the reply is ready
   (§2). A reply that waits for `writeMu` behind a blocked one fails anyway once
   the blocked one closes the socket.
4. **The deadline is not cleared after a write** (§2). Every write sets its own,
   and nothing else writes to the socket.
5. **`Warn`, not `Debug`** (§4), is the owner's decision 6. A kernel client does
   not stop reading, so the record shows a fault or an attack, as an eviction
   does.
6. **The record is written after the close** (§3), so that the close does not
   wait for the log.
7. **The values in the tests.** 300 ms and 1 s for `writeTimeout`, 100 ms of
   handler delay, and 8 replies of 8 MiB, 64 MiB in all. I chose 64 MiB as more
   than the socket buffers of both ends on macOS and Linux at their usual
   maximums, a few MiB each. I did not measure it.
8. **No manual check on macOS.** The macOS client reads its replies, so the
   deadline should never reach it. ADR 0056 §10's check showed that it connects
   again after strata closes its connection.
9. **Read, not run.** Every statement about the code was checked by reading it at
   `0f06778`.

## Alternatives considered

- **Make a connection whose reply write is blocked a victim** (the plan's option
  B). `pickVictim` would choose it like an idle connection. That changes the
  owner's decision of ADR 0056, E16's gate and `pickVictim`, and needs a new value
  for each connection. The owner chose the deadline alone (decision 7).
- **Write without blocking, with a queue of replies for each connection** (the
  plan's option C). A full queue would close the connection. That is a rework of
  the reply path for the same effect as a deadline.
- **The idle timeout, 6 minutes, as the write deadline.** No new constant, but a
  stalled client would keep its place twelve times as long.
- **`SO_SNDTIMEO` on the socket**, as knfsd does. Go's `net` gives no such option.
  Its write deadline is the same thing.

## Consequences

- A connection whose client stops reading its replies is closed within 30 s of
  the blocked write's start. Its place among the 64 is then free.
- A local process can still fill the places again. It connects again, keeps a
  call in progress, and stops reading. A connection that stops reading holds its
  place for at most about 30 s at a time, and a remount competes for each place
  that frees. This is a bound, not a cure.
- The deadline does not reach a connection whose replies are each written in
  time. So a local process can still hold all 64 places, with no time limit and
  without connecting again, in either of two ways:
  - it reads its replies slowly, each within 30 s, and keeps calls in progress;
  - it keeps a call in progress whose reply is not yet written, such as a
    `WRITE` that backpressure holds (ADR 0003).

  In both, the call count keeps the connection safe from eviction and from the
  idle close (ADR 0056 §3, §4).
- `Shutdown`'s drain is no longer held by a reply that a client does not read. It
  ends within `writeTimeout` of that write's start, if no other call holds it.
- A client that stops reading loses the replies still to be written on that
  connection. A kernel client sends its calls again after it connects again.
- Each reply costs one more call of `SetWriteDeadline`.

## What this does not decide

- **The memory of replies that wait for a blocked write.** A connection can hold
  up to 64 replies while one write is blocked, and a `READ` reply can be 1 MiB.
  That is about 64 MiB for one connection, and about 4 GiB across 64. This ADR
  bounds only how long, to about 30 s. No issue covers it yet. It is not filed.
- **A way to tell a mount's connection from another**, so that a remount could
  be given a place first (ADR 0043).
- **`maxInFlight`**, which stays 64.

## Sources

Fetched on 2026-12-17 through a tool that summarises a page and quotes short
passages. So the quotations are from the tool's summary. The Linux sources are
`master` on that date.

- **Linux `net/sunrpc/svcsock.c`**,
  <https://raw.githubusercontent.com/torvalds/linux/master/net/sunrpc/svcsock.c>.
  In `svc_tcp_accept`: `newsock->sk->sk_sndtimeo = HZ*30;`, under the comment
  "make sure that a write doesn't block forever when low on memory". In
  `svc_tcp_sendto`: `if (sent < 0 || sent != (xdr->len + sizeof(marker)))` leads
  to the notice "rpc-srv/tcp: %s: %s %d when sending %zu bytes - shutting down
  socket" and `svc_xprt_deferred_close(xprt);`. (*Context*, Assumption 2)
- **Go `net`**, <https://pkg.go.dev/net>, `Conn.SetWriteDeadline`: "SetWriteDeadline
  sets the deadline for future Write calls and any currently-blocked Write call."
  "Even if write times out, it may return n > 0, indicating that some of the data
  was successfully written." `Conn.SetDeadline`: "If the deadline is exceeded a
  call to Read or Write or to other I/O methods will return an error that wraps
  os.ErrDeadlineExceeded." (§2, §3)
