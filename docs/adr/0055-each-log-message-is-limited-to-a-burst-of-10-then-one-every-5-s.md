# 0055. Each log message is limited to a burst of 10, then one every 5 s

**Status:** Accepted, by the owner's decision of 2026-12-16
**Date:** 2026-12-17
**Revised:** 2026-12-17 — cross-reference only: ADR 0056 decides #119's
connections and idle connections, and adds three log records, which this
ADR's limit covers as it covers every record. The memory of one connection is
now #231's. The last bullet of *What this does not decide* gains a sentence
saying so. No decision moved.
**Revised:** 2026-12-17 — cross-reference only: ADR 0057 decides #231, the
memory of one connection. The last bullet of *What this does not decide* gains a
sentence saying so. No decision moved.
**Revised:** 2026-12-17 — cross-reference only: ADR 0059 decides #233. Each line
of Go's standard logger now becomes one record of the mount's logger, with one
fixed message, so this ADR's limit covers those lines too. The bullet on the log
of Go's own packages under *What this does not decide* gains a sentence saying
so. No decision moved.
**Issue:** #208

## Context

Every MOUNT `MNT` or `UMNT` call writes one log record: `mounted`, `unmounted` or
`mount refused for unknown export` (`internal/nfs/mount.go`). Nothing limits how many.
Any local process can reach the port and send such calls in a loop, without mounting
anything. If the log goes to a file, the process can fill the disk at the rate it sends
calls. It can also bury the records that an operator needs.

ADR 0044 §3 bounds the length of a MOUNT record, and says in §3 and Assumption 7 that
the number is not bounded. The issue asks for a decision that covers every record a
call can cause, not only MOUNT's, and for a test that shows that a loop of calls writes a
bounded number of records.

Other calls can cause records too. These are the records that a client can drive, by
their message:

- `mounted`, `unmounted`, `mount refused for unknown export`;
- `rpc handler failed`, `panic in RPC handler`, `connection closed`, `write failed`;
- `chunk failed verification`, `missing chunk referenced by namespace`, `chunk repaired`;
- `writes stalled waiting for commit`, `commit triggered by write backpressure`, and the
  records of a commit, such as `committed` and `periodic commit failed`, which a loop of
  writes and `COMMIT` calls can drive.

**The owner's decision of 2026-12-16:** a limit for each message text, of a burst of 10,
then one every 5 s. The next record that passes carries `dropped=N`. The limit covers
every message.

## Decision

### 1. What is limited

Every record of the mount's logger goes through the limit. That is the logger that `run`
in `cmd/strata` makes, and gives to `blobfs`, `nfs` and `sunrpc`. So every record listed
in *Context* is limited, and so is every record that a later change adds to those
packages.

- **The level comes first.** A record below the logger's level is not written and is not
  counted. At the default level, a `Debug` record such as `committed` uses no part of the
  limit.
- **The admin commands are not limited.** `strata info`, `strata snapshots` and
  `strata verify` make their own logger, and no client can reach them.
- **`--check`** runs in `run` after the logger is made. Its `starting` record is limited
  as any other is. The check itself writes its report on standard output, not to the log.

### 2. The limit

Each message text has its own bucket of tokens. The text is the record's message, the
second argument of `Info`, `Warn` and the others. Attributes are never part of the key,
so a client cannot make a new bucket by changing what it sends.

The rule, at the time `t` of a record:

1. **A new message** gets a bucket with 10 tokens. Its refill time is `t`.
2. **Refill.** If the bucket holds fewer than 10 tokens, it gains one token for each whole
   5 s since its refill time, up to 10. The refill time moves forward by that many times
   5 s.
3. **A full bucket** sets its refill time to `t`. So the refill clock starts when the
   bucket first loses a token.
4. **Take.** If the bucket holds a token, the record takes it and is written. If it holds
   none, the record is dropped and the bucket counts it.

A time before the refill time adds no token. The clock is the handler's own, not the
record's time, so that a test can drive it.

**What this gives.** One message can be written 10 times at once, and then once in each
5 s. After 50 s without that message, it can again be written 10 times at once.

### 3. `dropped=N`

When a record is written, and its bucket has dropped records since the last record of
that message was written, the record gets one more attribute, `dropped`, with that
number. The count then goes back to 0.

- The attribute comes after the record's own attributes. With `log/slog`'s text handler
  it reads `dropped=90`.
- A record that is written with no drop before it has no `dropped` attribute.
- The count is for one message only. A record of another message never carries it.
- Drops that no later record reports are not written anywhere. That includes the drops
  before strata stops.

### 4. The number of messages

The handler keeps at most **1024** buckets. Today every message text is a constant in
the code, or is chosen from a few constants, such as `commit conflict: ...` and
`<machine>: illegal transition`. There are about 60. No message text holds anything that
a client sends.

If a later change made a message from what a client sends, the number of texts would
have no bound. So when 1024 buckets exist, every record whose message has no bucket
shares one more bucket, the **overflow bucket**. It follows §2 and §3 like any other.
A message that already has a bucket keeps it. Buckets are never removed while strata
runs.

### 5. Where the code goes

- **A new package, `internal/loglimit`**, holds the handler. Its whole API:

  ```go
  package loglimit

  const (
      Burst       = 10              // tokens in a full bucket
      Interval    = 5 * time.Second // the time for one token
      MaxMessages = 1024            // buckets before the overflow bucket
  )

  // Handler is a slog.Handler that limits each message (ADR 0055).
  type Handler struct{ /* unexported */ }

  // New returns a Handler that writes the records it lets through to next.
  // now is its clock; nil means time.Now.
  func New(next slog.Handler, now func() time.Time) *Handler

  func (h *Handler) Enabled(ctx context.Context, level slog.Level) bool
  func (h *Handler) Handle(ctx context.Context, r slog.Record) error
  func (h *Handler) WithAttrs(attrs []slog.Attr) slog.Handler
  func (h *Handler) WithGroup(name string) slog.Handler
  ```

- **`cmd/strata` gets two helpers**, in a new file `cmd/strata/logger.go`:

  ```go
  // newLogger is the mount's logger: a text handler on w at level, behind the limit.
  func newLogger(w io.Writer, level slog.Level) *slog.Logger

  // newLoggerWithClock is newLogger with the limit's clock given.
  func newLoggerWithClock(w io.Writer, level slog.Level, now func() time.Time) *slog.Logger
  ```

  `newLogger(w, level)` returns `newLoggerWithClock(w, level, time.Now)`.
  `newLoggerWithClock` returns
  `slog.New(loglimit.New(slog.NewTextHandler(w, &slog.HandlerOptions{Level: level}), now))`.
- **`run` changes by one line.** `log := slog.New(slog.NewTextHandler(stderr, ...))`
  becomes `log := newLogger(stderr, level)`.
- **Tests in other packages keep their own loggers.** Nothing else changes.

### 6. How the handler behaves

- **`Enabled`** returns what `next.Enabled` returns.
- **`Handle`** decides under one mutex, by §2 to §4, and calls `next.Handle` after it has
  released the mutex. It returns `next`'s error for a record it writes, and nil for a
  record it drops.
- **The record it writes** is the record it was given, with the same time, level,
  message and attributes. If §3 adds `dropped`, the handler adds it to a clone
  (`r.Clone()`), never to the record it was given.
- **`WithAttrs` and `WithGroup`** return a `*Handler` around `next.WithAttrs(attrs)` or
  `next.WithGroup(name)`. It shares the buckets of the handler it came from. So a derived
  logger cannot escape the limit. Under a group, `dropped` is inside that group, as any
  attribute of the record is. No code in strata uses a group today.
- **It is safe for concurrent use**, as a `slog.Handler` must be.

### 7. The rules and TLA+

- **The state rule does not reach this.** A bucket holds a count and two values of time.
  It has no named states, and every value of the count is legal. No exemption is needed.
- **The policy rule does not reach this.** Writing or dropping a record decides nothing
  about whether a caller may act. The call is served the same either way.
- **TLA+.** `run` is in `docs/tla/trace.tsv`, as the Go symbol of NfsDurability's `Init`.
  Its row says that `run` makes the server and starts `Run` before its deferred final
  commit, and then serves. The one changed line keeps that true, and the module models no
  log. So no action, variable, property or configuration changes. After coder's commit,
  the architect reads that row against it and moves NfsDurability's *Checked against*
  statements (ADR 0013 §8). The session then runs `bash scripts/tla.sh full`. Done on
  2026-12-17 against `ac2188d`: the row of `run` stood unchanged.

**What review checks:**

1. `run` makes its logger with `newLogger(stderr, level)`, and every logger that `run`
   gives to `blobfs`, `nfs` and `sunrpc` is that one.
2. The key is `r.Message` only.
3. §2's four steps, with `Burst`, `Interval` and the clock given to `New`.
4. `next.Handle` is never called with the mutex held.
5. `dropped` goes on a clone, and its count goes back to 0 when a record carries it.
6. `WithAttrs` and `WithGroup` share the buckets.
7. At most `MaxMessages` buckets, and then the overflow bucket.
8. `run`'s `TLA+:` line, `// TLA+: docs/tla/NfsDurability.tla Init`, does not change.

### 8. What the tests show

The tests are in `internal/loglimit/loglimit_test.go` and
`cmd/strata/log_limit_test.go`. The handler tests use a clock that the test moves, and
never sleep.

- **L1. A burst of 10.** 100 records of one message at one instant write 10 records,
  with no `dropped` attribute.
- **L2. One every 5 s, with the count.** After L1, a record at 5 s is written with
  `dropped=90`. A second record at the same instant is dropped. A record at 10 s is
  written with `dropped=1`.
- **L3. The bucket fills to 10 only.** After a burst that empties the bucket, and 100 s
  with no record, 20 records at one instant write 10.
- **L4. One bucket for each message, and attributes are no key.** A record of message
  B is written while A's bucket is empty. 20 records of A with 20 different attribute
  values at one instant write 10.
- **L5. A count belongs to its message.** After A drops records, the next record of B
  has no `dropped` attribute.
- **L6. Derived loggers share the buckets.** 10 records through a logger, then one
  through its `With` and one through its `WithGroup`, at one instant: the last two are
  dropped.
- **L7. The level comes first.** With `next` at `Info`, 100 `Debug` records of a message
  write nothing. Then 10 `Info` records of the same message are all written.
- **L8. The overflow bucket.** 1024 distinct messages are each written once. Then 100
  further distinct messages at one instant write 10. At 5 s, one more new message is
  written with `dropped=90`. A message from the first 1024 still has its own bucket.
- **L9. Concurrent use.** 8 goroutines each log 1000 records of one message at one
  instant: 10 records are written. The test runs under `-race`.
- **L10. The record is kept.** A written record keeps its time, level, message and
  attributes, in order. `dropped`, if any, comes last.
- **D1. The done-when test, through the real wiring.** The logger is
  `newLoggerWithClock(&buf, slog.LevelInfo, clock)`, with a clock that the test moves.
  `nfs.NewMountServer(nil, "/", log)` answers 1000 `MNT` calls for `/nope` and 1000
  `UMNT` calls for `/` at one instant. The log then holds exactly 10 records of
  `mount refused for unknown export` and 10 of `unmounted`. At 5 s, one more `MNT` for
  `/nope` writes a record with `dropped=990`.
- **D2. `newLogger` uses the real clock and the level.** `newLogger(&buf,
  slog.LevelInfo)` with 1000 `MNT` calls for `/nope` writes at least 10 records and at
  most `10 + elapsed/5s + 1`. It writes no `Debug` record. With `slog.LevelDebug`, a
  `Debug` record is written.

**The expected red run**, against the code without the fix: every test fails to build.
`internal/loglimit` does not exist, and `cmd/strata` has no `newLogger` or
`newLoggerWithClock`. So the whole test binary of `cmd/strata` fails to build in that
run, its older tests included. That is expected and is not a failure of those tests.

### 9. CHANGES

This line is pinned. The session has it added under *Unreleased*:

> strata writes each log message at most 10 times in a burst and then at most once every 5 s, and the next record of that message that it writes has dropped=N, the number it left out, where before a local process could make it write records without limit, such as with a loop of mount requests.

It is not marked breaking. No deployment has to act, and the `dropped` attribute says
when records were left out.

## Assumptions

Each is my judgement, except the owner's decision in *Context*.

1. **The refill rule of §2,** and that the refill clock starts when a full bucket loses a
   token. A test needs one exact rule, and this is the usual token bucket.
2. **The handler's own clock, not the record's time.** A test of the real wiring cannot
   set the time of a record that `slog` makes.
3. **The admin commands are not limited** (§1). No client can reach them. A limit there
   could hide, for example, the tenth `snapshot is damaged` record of `strata snapshots`.
4. **1024 buckets, and an overflow bucket** (§4). The number is about 17 times today's
   count of messages. The overflow bucket keeps the limit if a message ever holds client
   data, at the cost of mixing the counts of such messages.
5. **Buckets are never removed.** With at most 1025 buckets, the memory is small.
6. **The name `dropped`, and its place after the record's own attributes.** The owner
   named `dropped=N`.
7. **Drops that no later record reports are lost** (§3). The owner rejected nothing here,
   but a summary at shutdown needs a timer or a hook, which *Alternatives* rejects.
8. **The limit is a set of constants, with no flag.** This is a fix release.

## Alternatives considered

- **A limit at each call site.** The issue asks for every record a call can cause, and a
  new record would need its own limit.
- **A lower level for repeated records.** The records are still written, at a level that
  `--verbose` shows.
- **A goroutine that writes a summary of the drops.** It adds a timer and a lifecycle to
  stop at shutdown, for little gain.
- **A key of message and attributes.** A client chooses the attributes, such as the path
  of `MNT`, so it could make a new bucket for each call.
- **One limit for all messages.** A flood of one message would then hide every other
  record, such as `periodic commit failed`.

## Consequences

- A loop of calls writes at most 10 records of each message at once, and then one each
  5 s. The `MNT` and `UMNT` flood of the issue writes at most about 0.6 records each
  second over its three messages.
- A record that tells of a real fault can be dropped if it repeats fast. For example,
  only 10 `chunk failed verification` records are written at once, and the hashes in the
  dropped records are not shown. `strata verify` finds every damaged chunk.
- With `--verbose` and a `--commit-interval` below 5 s, some `committed` records are
  dropped. At the default of 5 s, each one is written.
- A tool that counts records undercounts during a flood. The `dropped` attribute says by
  how much.
- The log can still grow without end at the limited rate. On a disk that the log can fill,
  the operator still needs log rotation.

## What this does not decide

- **The rate at which a client can cause records in all.** About 60 messages at one each
  5 s is still a steady stream, if a client can drive all of them.
- **A report of drops at shutdown** (Assumption 7).
- **The log of Go's own packages.** `net/http` and others write to the standard `log`
  package, not to the mount's logger, so the limit does not cover them. ADR 0059
  routes each of their lines into the mount's logger as one record with a fixed
  message, so the limit now covers them.
- **Connections, memory for records in flight and idle connections.** #119 covers them.
  ADR 0056 decides the connections and the idle connections, and #231 covers the memory.
  ADR 0057 decides the memory.

## Sources

Go's source as installed here, release 1.27.4.

- `log/slog/handler.go`: the `Handler` interface, `Enabled`, `Handle`, `WithAttrs` and
  `WithGroup`, and the rules for a `Handle` method that produces output.
- `log/slog/record.go`, lines 17 to 19 and 68 to 72: "Do not modify a Record after
  handing out a copy to it", and `Clone` makes "a copy with no shared state". Lines 95 to
  97: `AddAttrs`.
- Issue #208, as the session gave its text: the MOUNT records, the done-when list
  "A decision on bounding the records a client can cause ... It covers every record a call
  can cause, not only MOUNT's" and "A test shows that a loop of such calls writes a
  bounded number of records".
