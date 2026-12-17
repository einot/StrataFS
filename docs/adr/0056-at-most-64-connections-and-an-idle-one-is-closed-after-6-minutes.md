# 0056. At most 64 connections, and an idle one is closed after 6 minutes

**Status:** Accepted, by the owner's decision of 2026-12-16
**Date:** 2026-12-17
**Revised:** 2026-12-17 — cross-reference only: issue #237 now covers a reply
write that never completes. The bullet on it under *What this does not decide*
said that no issue covered it, and now names #237. No decision moved.
**Revised:** 2026-12-17 — the manual check on macOS of §10 passed, as the
owner ran it on 2026-12-17. The 6-minute idle close never occurred, because the
macOS client sends a small call every 1 to 3 minutes. So the owner forced the
close by an eviction, and the client connected again in about 1 s. *Context*,
§10 and *Consequences* each gain text saying so. The text that said the
reconnect was unverified stays as the record. No decision moved.
**Revised:** 2026-12-17 — cross-reference only: ADR 0057 decides #231. A record
is now at most 1 MiB and 4 KiB, and its buffer grows only as its bytes arrive.
So a record that stalls partway holds at most 64 KiB or twice what has arrived,
not 8 MiB. *Context*,
*Consequences* and *What this does not decide* each gain a sentence saying so.
§7 still says what this ADR did not change. No decision moved.
**Revised:** 2026-12-17 — cross-reference only: ADR 0058 decides #237. A reply
not written within 30 s closes its connection. So a client that stops reading
its replies holds its place for at most about 30 s at a time. A client that
reads its replies slowly, each within 30 s, is not closed, and keeps its place.
Assumption 7 and *What this does not decide* each gain a sentence saying so, and
*Consequences* gains two. No decision moved.
**Issue:** #119

## Context

**The gap.** `sunrpc` accepts connections without limit and never closes an idle
one. Each connection holds a file descriptor and a goroutine until its client
leaves. So any local process can open connections until strata runs out of file
descriptors. Then no new connection gets in, and that includes the connection of
a remount. ADR 0016 §1 keeps `Serve` alive while descriptors are short, but no
connection is served while it lasts. A client can also stall partway through a
record, and `readRecord` has no deadline, so that connection holds up to 8 MiB
until its client leaves (ADR 0044, *What this does not decide*). ADR 0016 and
ADR 0033 each left idle timeouts and a bound on connections to a follow-up. This
is that follow-up.

**The code today.** Read at `bbfcdfd`, in `internal/sunrpc/rpc.go`. Nothing in
`internal/sunrpc` changed between `8e115f3` and `bbfcdfd`.

- `Serve` accepts in a loop and starts `go s.serveConn(conn)` for each
  connection.
- `serveConn` registers the connection in `Server.conns`, in a hold of
  `Server.lifeMu` in which the server is `serverServing`. Otherwise it closes it
  unread. That refusal is part of E14 (ADR 0033 §7).
- Its read loop calls `readRecord` with no read deadline. Only `Shutdown` sets
  one, to now, after it has fired `serverStopDispatch`.
- After each record it takes one of `maxInFlight` slots, 64, and asks `admit`.
  `admit` adds the call to the connection's `sync.WaitGroup` in its hold of
  `lifeMu`. The call runs in its own goroutine, which writes the reply under
  the connection's `writeMu`.
- When the read loop ends, the connection fires `connStopRead`, waits for its
  calls, fires `connHangup` and unregisters.

**The owner's decisions of 2026-12-16** (decision 4, accepted as the architect
recommended it):

- At most 64 connections at once.
- When the limit is reached, close the registered connection that has been idle
  longest and has no call outstanding, then admit the new one.
- If no connection is idle, because every one has a call outstanding, refuse the
  new connection: accept it and close it unread.
- Close any connection idle for 6 minutes.
- Fixed constants, with no flags. Package tests may set them through unexported
  fields, as they can set `maxInFlight`.
- Exemption E16 from the policy rule's "in `internal/policy`", with E14's
  reasons.
- Before the release, a manual check: a macOS mount idle for more than 6
  minutes, and then used. Until then the macOS reconnect is unverified. The
  check passed on 2026-12-17 (§10).

Decision 7 of the same date was filed as #231: the memory of one connection,
which can hold up to 64 calls of up to 8 MiB each, and a fragment header that
allocates its full size before its data arrives. It is out of scope here. The
limit of this ADR only bounds how many connections can do that at once.
ADR 0057 decides #231.

**Where the values come from.** Linux's NFS server, knfsd, keeps at most 64
connections from unreserved ports (`XPT_MAX_TMP_CONN`). It closes an idle one
after 6 minutes (`svc_conn_age_period`). Its comment gives the reason: "clients
close idle connections after 5 minutes, servers after 6 minutes". The Linux
client closes its own idle connection after 5 minutes (`XS_IDLE_DISC_TO`).
*Sources* has the quotations.

## Decision

### 1. The values

Two new unexported fields of `Server`, which `NewServer` sets, as it sets
`maxInFlight`:

```go
// maxConns bounds the connections registered at once (ADR 0056 §2).
maxConns int // NewServer: 64

// idleTimeout closes a connection with no activity and no call outstanding,
// and bounds the time a record may take to arrive (ADR 0056 §4).
idleTimeout time.Duration // NewServer: 6 * time.Minute
```

They are constants in effect. No flag, configuration key or environment
variable sets them. A test in package `sunrpc` may set either field after
`NewServer` and before `Serve`. The behaviour below is for `maxConns` of 1 or
more and `idleTimeout` above 0. Nothing checks other values.

### 2. The limit, at registration

`serveConn` decides in its existing hold of `lifeMu`, before it reads anything,
in this order:

1. **Shutdown has begun.** If the server is not `serverServing`, it releases
   `lifeMu`, closes the connection unread and returns. This is E14's refusal,
   and it does not change.
2. **Room.** If fewer than `maxConns` connections are registered, it registers
   the new one.
3. **An idle connection.** Otherwise it looks for a victim. The victim is the
   registered connection whose call count (§3) is 0 and whose last activity
   (§3) is earliest. If two have the same time, either may be the victim. If it
   finds one, it unregisters the victim, that is, it deletes it from
   `Server.conns`, and registers the new connection. After it releases
   `lifeMu`, it closes the victim's socket and logs the eviction record (§6).
4. **No idle connection.** If every registered connection has a call
   outstanding, it releases `lifeMu`, closes the new connection unread, logs the
   refusal record (§6) and returns.

So at most `maxConns` connections are registered at any time. The victim ends
through the existing path. Its read fails on the closed socket, or its next
check of §4 finds it unregistered. It then fires `connStopRead`, waits for its
calls, of which it has none, closes and fires `connHangup`. Its own unregister
deletes nothing, and its check of `drained` is the same as before. No new state
or event is needed.

The victim is unregistered at once, not when its goroutine ends. So it does not
count against the limit while it ends, and a second new connection cannot choose
it again. The drain need not wait for it either, because it has no call and can
get none (§5).

### 3. A connection's call count and last activity

`rpcConn` gains two values. Both are atomic, because code that holds no lock
reads or writes them.

- **The call count** is the number of calls `admit` admitted on the connection
  whose goroutine has not yet ended. `admit` adds 1 in its hold of `lifeMu`,
  together with the WaitGroup's `Add`. The call's goroutine subtracts 1 when it
  ends, before the WaitGroup's `Done`. A call counts until its reply is written
  or dropped. A call that waits for `writeMu`, or whose write is blocked,
  still counts.
- **The last activity** is a monotonic time. It is set when the connection
  registers, when a record has been read whole, and when a reply has been
  written whole. A reply is written before its call's count is subtracted. A
  byte that does not complete a record is not activity.

A connection is **idle** when its call count is 0. It has been idle for the time
since its last activity.

### 4. The read deadline

The read loop now sets a read deadline before it reads each record.

**Before each record.** In one hold of `lifeMu`, if the server is
`serverServing` and the connection is registered, the loop sets the read
deadline to now plus `idleTimeout`. Otherwise the loop ends without a read.

**`readRecord` reports whether it read any byte** of the record before an error.
A part of the first fragment header counts as a byte. How it reports this is
the code's choice.

**When the read fails:**

- **Not a deadline.** The loop ends as now. End of file makes no record, and any
  other error makes the `Debug` record `connection closed`, as now.
- **A deadline, after at least one byte of the record.** The loop ends, and it
  makes no log record. So a record must arrive whole within `idleTimeout` of the
  start of the wait for it. This bounds a record that a client trickles in, or
  stalls in.
- **A deadline, before the first byte of the record.** In one hold of `lifeMu`,
  the loop takes the first case that applies:
  1. If the server is not `serverServing`, or the connection is not registered,
     the loop ends. It makes no log record. This is `Shutdown`'s deadline, or
     the limit's eviction.
  2. If the call count is above 0, the loop sets the read deadline to now plus
     `idleTimeout` and reads again. So a call that waits a long time, such as a
     `WRITE` that backpressure holds (ADR 0003 §4), does not get its connection
     closed.
  3. If the last activity plus `idleTimeout` is later than now, the loop sets
     the read deadline to that time and reads again. A reply written during the
     wait is activity.
  4. Otherwise the connection has been idle for `idleTimeout`. The loop ends.
     After it releases `lifeMu`, it logs the idle record (§6).

A read again after a deadline loses nothing, because no byte of the record was
read. Go's `net.Conn` allows it: "After a deadline has been exceeded, the
connection can be refreshed by setting a deadline in the future" (*Sources*).

**Why each deadline is set holding `lifeMu`.** `Shutdown` fires
`serverStopDispatch` holding `lifeMu`, and only after it releases the lock does
it set each connection's read deadline to now. A deadline that the loop sets in
a hold of `lifeMu` in which the server is `serverServing` therefore comes before
`Shutdown`'s, and `Shutdown`'s replaces it. A hold that comes after
`serverStopDispatch` finds the server not `serverServing` and sets nothing. So
no deadline the loop sets can undo `Shutdown`'s, and a blocked read still ends
at once when shutdown begins (ADR 0033 §4, its test L5).

**Where the loop ends, it ends as now:** `connStopRead`, the wait for its calls,
`connHangup` and its unregister. A connection whose record did not arrive in
time still answers every call it admitted before, as a connection does when its
client sends end of file.

### 5. `admit`

`admit` admits a record exactly when the server is `serverServing` and the
connection is registered. In the same hold of `lifeMu` it adds the call to the
connection's WaitGroup and adds 1 to its call count (§3). A record it refuses
for either reason is dropped, unexecuted and unanswered, and the loop ends, as
for a refusal after shutdown begins.

A connection is unregistered while its read loop runs only by §2's eviction.
Without this check, a victim that had read a whole record just before the
eviction could still have that call admitted. The call would then run with no
connection to answer it on, and the drain would not wait for it.

### 6. The log records

P4 adds three records. Each is written after `lifeMu` is released. In the
binary, ADR 0055's limit covers each one: at most 10 at once, then one every 5 s.

| Level | Message | Keys |
|---|---|---|
| `Warn` | `connection limit reached, closed the longest idle connection` | `peer`, the victim's remote address; `idle`, the time since its last activity, as a `time.Duration`; `limit`, `maxConns` |
| `Warn` | `connection limit reached, refused a connection` | `peer`, the new connection's remote address; `limit`, `maxConns` |
| `Debug` | `idle connection closed` | `peer`, the connection's remote address; `idle`, the time since its last activity, as a `time.Duration` |

A remote address is the value of `conn.RemoteAddr()`, as the existing records
give it. No other record changes. A read that a deadline ends makes no
`connection closed` record, as ADR 0033 §4 has it. A victim whose read fails on
its closed socket can make the existing `Debug` record `connection closed`, as
any read error other than end of file does.

### 7. What does not change

- `Shutdown`, `Serve`, `serverPhases`, `connPhases` and their `String` methods.
- `maxInFlight`, 64, `maxRecord`, 8 MiB, and the duplicate request cache.
- The wire format. A refused connection is closed with no reply, as one that
  arrives during shutdown is.
- Flags, configuration, the printed mount options and the `vfs` interface.

### 8. The rules and TLA+

- **The state rule.** The call count is a count and the last activity is a
  time. Both are values, not named states (ADR 0018 §2). Registration is
  membership of `Server.conns`, which ADR 0033 §4 already has. The eviction
  fires no new event: the victim moves through `connStopRead` and `connHangup`
  as any connection does. No table changes, and no exemption is needed.
- **The policy rule.** The limit decides whether a connection is served. That
  is a gate on an operation, by what the server allows, whoever asks
  (ADR 0018 §2). **E16, the connection limit**: `(*Server).serveConn`'s limit,
  its choice of victim and its refusal, and `(*Server).admit`'s refusal of a
  record on a connection that is not registered, in `internal/sunrpc/rpc.go`.
  It is exempt from the policy rule's "in `internal/policy`", with E14's
  reasons:
  - it judges the server's connections, not the caller, so it has no `Request`
    to read;
  - `policy` could name `rpcConn` and its values only by importing `sunrpc`;
  - and it fails closed: when it finds no idle connection, it refuses.

  `docs/adr/exemptions.md` gains the row.
- **The idle close and the record deadline** are steps the server takes on a
  timer. They come from no caller (ADR 0018 §2), so the policy rule does not
  reach them.
- **The link.** No transition here is security-relevant. The connection
  machine is not (ADR 0033 §7), and the server machine does not change.
- **TLA+.** NfsDurability's *Leaves out* list and its Assumption J10 leave out a
  connection that closes on its own. Its `StopRead` and `Refuse` need the server
  not `Serving`. This ADR adds three ways for a connection to close while the
  server is `Serving`, and each closes as J10 already allows:
  - **an eviction** closes a connection with no call outstanding, which can
    admit none afterwards (§5);
  - **an idle close** decides with no call outstanding, and reads nothing
    afterwards, so it admits none;
  - **a record that does not arrive in time** ends reading, and the connection
    then answers every call it admitted, as on end of file.

  So the module's text widens J10's bullet and the assumption to name them. No
  action, variable, property or configuration changes. The loop's end before a
  read when the server is not `serverServing` is `StopRead`, whose row of
  `docs/tla/trace.tsv` does not change. `admit`'s second condition is the
  eviction's, which J10 leaves out, so `Refuse` stays the refusal after shutdown
  begins.
- **The trace pass.** `Server.serveConn` and `Server.admit` are in
  `docs/tla/trace.tsv`. After coder's commit, the architect reads their rows
  against it: for `serveConn`, `Admit`, `Refuse`, `StopRead`, `Reply`, `Hangup`
  and `DrainCalls`; for `admit`, `Admit` and `Refuse`. Where a row's hold
  changes, such as `admit`'s hold now reading whether the connection is
  registered, the architect rewrites it. Then the architect moves
  NfsDurability's *Checked against* statements (ADR 0013 §8). The session then
  runs `bash scripts/tla.sh full`. `Shutdown`'s rows do not change. Done on
  2026-12-17 against `5967457`: each of the eight rows stood unchanged, its
  locks included. `admit`'s extra read of whether the connection is registered
  is made in the same hold of `lifeMu` that its rows name, so neither row was
  rewritten.

**What review checks:**

1. §2's order in one hold of `lifeMu`: E14's refusal first, then room, then the
   victim, then the refusal. The victim is unregistered in that hold, and its
   socket is closed after the hold.
2. The victim is chosen among registered connections with a call count of 0,
   by earliest last activity.
3. No log record and no socket close is made while `lifeMu` is held, and
   `lifeMu` and a `writeMu` are still never held together (ADR 0033 §4).
4. `admit` checks both conditions, and adds to the WaitGroup and to the call
   count in the same hold.
5. The call count is subtracted after the reply is written or dropped, and
   before the WaitGroup's `Done`, on every path out of the call's goroutine. The
   early return after the calls' context is done is one such path. A written
   reply sets the last activity before the subtraction.
6. Every `SetReadDeadline` of the read loop is made in a hold of `lifeMu` in
   which the server is `serverServing` and the connection is registered.
7. §4's four cases, in order, and that a deadline after the first byte of a
   record ends the loop whatever the call count.
8. The last activity uses a monotonic clock, so that a change of the wall clock
   cannot make a connection look idle.
9. §6's three records, with their levels, messages and keys.
10. The `TLA+:` lines of `serveConn` and `admit` do not change. Their `Spec:`
    lines each add this ADR, after a `; `: `serveConn`'s with §2, §3, §4, §6,
    and `admit`'s with §5, §8.

### 9. What the tests show

The tests are in package `sunrpc`, in new files. Every wait is bounded at 5 s
or less. Each test releases every server, connection and held handler in its
cleanup. A test may set `maxConns` and `idleTimeout` after `NewServer` and
before `Serve`. To know that `Shutdown` has begun, a test may read the server
state in a hold of `lifeMu`.

A client can read a reply a moment before the server subtracts its call from
the call count (§3). So where a test needs a connection to be idle just after
its reply, it allows for that moment. If a new connection is refused, the test
dials again every 50 ms, for up to 5 s, and fails only if none is served.

- **N1. The values.** `NewServer` sets `maxConns` to 64 and `idleTimeout` to
  `6 * time.Minute`.
- **N2. The done-when test.** With the real values: one client opens 64
  connections, the first 50 ms before the others. On each it sends a call and
  reads its reply, so each is registered and idle. A 65th connection is then
  served: its call is answered within 5 s. The first connection reads end of
  file, or an error, with no byte, within 5 s. Each of the other 63 still
  answers a call. One eviction record is logged. This test uses neither field,
  so it builds against the code without the fix.
- **N3. Refusal when no connection is idle.** `maxConns` 2. Connections A and B
  each have a call held in its handler. A third connection reads end of file, or
  an error, with no byte, within 5 s, and a call it sent is never executed. One
  refusal record is logged. The held calls, released, are answered. A fourth
  connection, made after both replies, is then served, with the retry above.
- **N4. The victim has no call outstanding.** `maxConns` 2. A has a call held in
  its handler. 50 ms later, B sends a call and reads its reply. A new connection
  C is served, with the retry above, and B reads end of file or an error within
  5 s. A, older and with an earlier last activity, stays open: its call,
  released, is answered.
- **N5. An idle connection closes.** `idleTimeout` 300 ms. A connection sends a
  call at time t and reads its reply. It reads end of file or an error no
  sooner than t plus 300 ms, and within t plus 3.3 s. One `idle connection
  closed` record is logged, at `Debug`. A connection that sends nothing after
  its dial at time t closes in the same window.
- **N6. A call outstanding keeps the connection.** `idleTimeout` 200 ms. A call
  is held in its handler for 1 s, and the connection does not close in that
  time. Released, its reply arrives. The connection then closes no sooner than
  200 ms after the release, and within 3.2 s of it.
- **N7. A trickled record is cut off.** `idleTimeout` 300 ms. After its dial at
  time t, a connection sends a record header that claims a 64-byte last
  fragment, then one byte of it every 50 ms. The connection closes no sooner
  than t plus 300 ms and within t plus 3.3 s. The handler is never called.
- **N8. A record that does not arrive in time still lets earlier calls
  answer.** `idleTimeout` 300 ms. A call is held in its handler. The connection
  then sends the header of a second record and one byte of it. After 1 s the
  held call is released, and its reply arrives. The connection then closes. The
  handler was called once.
- **N9. Shutdown during a renewal.** `idleTimeout` 100 ms. A call is held in
  its handler for 500 ms. `Shutdown` with 5 s starts. The test waits until the
  server is `serverDraining`, and then 300 ms more. It sends a second call on
  the same connection, and releases the held call. The connection gives at most one
  complete reply record, which answers the first call, and none answers the
  second. The handler was called once. `Shutdown` returns nil within 2 s of the
  release.

ADR 0033's L1 to L8, and every other existing test, still pass. L2 and L5
already show that `Shutdown` ends a read loop and is not held by a deadline the
loop set.

**The expected red run**, against the code without the fix: the files that
set `maxConns` or `idleTimeout` fail to build, so the package's whole test
binary fails to build in that run, older tests included. That is expected. N2,
alone with the old code, builds and fails: the first connection is not closed
within 5 s, and no eviction record is logged.

### 10. Compatibility, and the check on macOS

**Not breaking.** No deployment has to act. No flag, key, format or mount option
changes. A client whose idle connection strata closes connects again for its
next call. The Linux client closes its own idle connection after 5 minutes, so
the 6-minute close rarely reaches a Linux mount. After an eviction, a Linux
client waits up to `XS_TCP_INIT_REEST_TO`, 3 s, before it connects again
(*Sources*).

**macOS is unverified.** That the macOS client connects again after the server
closes an idle connection was not shown by reading its code (ADR 0033, *What
this does not decide*). Before the release is tagged, a manual check:

1. Mount strata on macOS.
2. Leave the mount idle for more than 6 minutes.
3. List a directory in the mount, and write a file to it.
4. Make sure that both work with no error, and that the file holds what was
   written.

Until that check passes, the macOS reconnect is unverified. The check blocks
neither this ADR nor its PR.

**The check passed on 2026-12-17.** The owner ran it, as the session reported
it, with a build of `c030c0c`, `--bucket /tmp/strata-idle-demo --verbose` and
the README's macOS mount command.

- **The idle close did not occur.** A packet capture showed the macOS client
  sending a small call every 1 to 3 minutes, probably `FSSTAT`. So the mount's
  connection was never idle for 6 minutes. The packets with no data every 15 s
  were TCP keepalives from strata, which are not activity (§3).
- **So the owner forced the close by an eviction.** Right after a call from the
  macOS client, 64 connections that sent nothing were opened with
  `nc 127.0.0.1 20490`. The 65th connection evicted the connection of the
  mount, which was the one idle longest.
- **The client connected again.** The next `ls -l` took about 1.02 s, which is
  the reconnect, and listed the file. A `cat` and an append to the file then
  worked, with no hang and no error.

The exact `Warn` record and the port numbers were not captured. Steps 2 and 3
were met in their aim, use after strata closed the connection, but not in their
letter, since the close came by an eviction and not after 6 minutes idle.

### 11. CHANGES

This line is pinned. The session has it added under *Unreleased*:

> strata serves at most 64 connections at once: a new connection past that closes the connection that has been idle longest, or is refused if every connection has a call in progress, and a connection idle for 6 minutes is closed.

It is not marked breaking, for the reasons in §10.

## Assumptions

Each is my judgement, except the owner's decisions in *Context*. The values 64
and 6 minutes are the owner's decisions; I recommended them from knfsd.

1. **What "idle" is.** For the idle close: no call outstanding, and no record
   read or reply written, for `idleTimeout`. For the victim: a call count of 0.
   The owner's decision says "idle" and "no call outstanding" without saying
   whether a reply counts as activity. A connection that has just answered a
   long call is not idle.
2. **Last activity counts whole records and whole replies, not bytes** (§3). A
   client then cannot look active by trickling bytes, and the loop needs no
   wrapper around the socket.
3. **The victim is unregistered at once, and `admit` refuses a record on a
   connection that is not registered** (§2, §5). This closes the race in which a
   victim's last record is admitted after the eviction. It changes `admit`, and
   so its rows of `docs/tla/trace.tsv`, which the plan for this ADR did not
   expect.
4. **The victim's socket is closed after `lifeMu` is released.** A close does
   not block, but the rule that no I/O is done under `lifeMu` is simpler to
   review.
5. **One deadline bounds both idleness and a record**, with the same
   `idleTimeout`, from the start of the wait for the record. A second constant
   would be a value no requirement gives.
6. **A deadline after the first byte ends the loop whatever the call count**
   (§4). A real client sends a record at once and whole, so a record that takes 6
   minutes is a stall.
7. **The renewal while a call is outstanding has no limit** (§4). A `WRITE`
   that backpressure holds can wait as long as a commit takes. So a connection
   whose reply write never completes is never closed by this ADR (*What this does
   not decide*). ADR 0058 closes such a connection after 30 s.
8. **The loop ends before a read when the server is not `serverServing`** (§4),
   rather than reading a record that `admit` would refuse. The outcome for the
   client is the same, and the deadline needs that check anyway.
9. **The three log records**: their levels, messages and keys (§6). An eviction
   and a refusal are `Warn`, because a loopback server near 64 connections
   shows a fault or an attack. An idle close is routine, so it is `Debug`. A
   record cut off by the deadline makes no record, as a read ended by a
   deadline made none before (ADR 0033 §4).
10. **The limit counts registered connections.** A refused connection, and a
    victim between its eviction and its close, hold a socket for a moment
    beyond the 64.
11. **No check of the field values** (§1). Only tests set them, and only to
    positive values.
12. **Not breaking** (§10).
13. **Read, not run.** Every statement about the code was checked by reading it
    at `bbfcdfd`.

## Alternatives considered

- **Refuse at the limit, with no eviction.** A local process that holds 64 idle
  connections would then keep every new one out, a remount included. That is
  the defect #119 names.
- **Stop calling `Accept` at the limit.** New connections would wait in the
  kernel's backlog. A remount would hang instead of failing, and the backlog
  would fill.
- **Close the oldest connection, as knfsd does** ("Always select the oldest
  connection", *Sources*). That can close a mount's connection with calls in
  progress, while an idle connection stays.
- **Require a reserved source port**, as knfsd exempts such connections from its
  limit. Mounts would then need `resvport`, which changes `noresvport` in the
  mount options strata prints, and the README's account of who can connect
  (ADR 0043).
- **A limit for each client address.** On loopback, every client is
  `127.0.0.1`.
- **A sweep on a timer**, as knfsd's `svc_age_temp_xprts` does. It needs a
  goroutine with a lifecycle of its own, and a read deadline costs nothing more
  for each connection.
- **A separate timeout for a record** (Assumption 5).
- **Flags for the values.** The owner chose constants.

## Consequences

- A new connection, a remount included, gets in while idle connections fill
  the limit. That is #119's done-when.
- At most 64 connections are registered. Their file descriptors and goroutines
  are bounded with them.
- A record that stalls partway holds up to 8 MiB for at most 6 minutes, and at
  most 64 connections can do so at once: 512 MiB. The calls in flight on each
  connection are #231's. ADR 0057 lowers both: a stalled record holds at most
  64 KiB or twice what has arrived, and a record is at most 1 MiB and 4 KiB.
- ADR 0003's overshoot is now bounded. A connection with calls in progress
  stays registered until they end, so at most 64 × 64 = 4096 calls run at once,
  and the overshoot is at most 4096 × 2 MiB, 8 GiB, at the defaults. That is a
  bound, not a small one.
- ADR 0002's degraded case, a call that finds all 4096 cache entries in flight,
  can no longer happen. It needs 4097 calls in progress, and the limit allows
  4096. This is from reading the code, not a test.
- A local process can still keep new connections out. It keeps a call
  outstanding on each of 64 connections, for example by not reading its
  replies, so that each reply write blocks. ADR 0058 closes each such
  connection after 30 s, but the process can connect again. A process that
  reads its replies slowly, each within 30 s, is not closed at all.
- A local process that opens connections can make strata close a mount's idle
  connection. The client then connects again.
- Each record costs one more hold of `lifeMu` and one deadline set.
- The macOS reconnect stays unverified until the manual check of §10. That
  check passed on 2026-12-17: the client connected again in about 1 s. The
  6-minute idle close does not reach a macOS mount, whose client sends a call
  every 1 to 3 minutes.

## What this does not decide

- **The memory of one connection** (#231): up to 64 calls of up to 8 MiB each,
  and a fragment header that allocates its full size before its data arrives.
  ADR 0057 decides it.
- **A reply write that never completes.** A client that stops reading its
  replies keeps a call outstanding, so its connection is never idle. A write
  deadline would bound that. Issue #237 covers it. ADR 0058 decides it: a
  reply not written within 30 s closes its connection.
- **Reserved ports**, and any check of which process connects (ADR 0043).
- **`maxInFlight`**, which stays 64.

## Sources

Fetched on 2026-12-17 through a tool that summarises a page and quotes short
passages. The Linux sources are `master` on that date.

- **Linux `include/linux/sunrpc/svc_xprt.h`**,
  <https://raw.githubusercontent.com/torvalds/linux/master/include/linux/sunrpc/svc_xprt.h>:
  "Maximum number of "tmp" connections - those without XPT_PEER_VALID -
  permitted on any service.", `#define XPT_MAX_TMP_CONN 64`. (*Context*, §1)
- **Linux `net/sunrpc/svc_xprt.c`**,
  <https://raw.githubusercontent.com/torvalds/linux/master/net/sunrpc/svc_xprt.c>:
  `static int svc_conn_age_period = 6*60;`, under the comment "apparently the
  "standard" is that clients close idle connections after 5 minutes, servers
  after 6 minutes". In `svc_check_conn_limits`, past the limit: "Always select
  the oldest connection. It's not fair, but nor is life." In
  `svc_age_temp_xprts`, a timer's mark-and-sweep that skips a busy transport.
  (*Context*, §1, *Alternatives considered*)
- **Linux `net/sunrpc/xprtsock.c`**,
  <https://raw.githubusercontent.com/torvalds/linux/master/net/sunrpc/xprtsock.c>:
  `#define XS_IDLE_DISC_TO (5U * 60 * HZ)`, "client drops the transport socket
  if it is idle for this long"; `#define XS_TCP_INIT_REEST_TO (3U * HZ)`, "The
  reestablish timeout allows clients to delay for a bit before attempting to
  reconnect to a server that just dropped our connection." (*Context*, §10)
- **Go `net`**, <https://pkg.go.dev/net>, `Conn.SetDeadline`: "If the deadline
  is exceeded a call to Read or Write or to other I/O methods will return an
  error that wraps os.ErrDeadlineExceeded."; "After a deadline has been
  exceeded, the connection can be refreshed by setting a deadline in the
  future."; "An idle timeout can be implemented by repeatedly extending the
  deadline after successful Read or Write calls." (§4)
