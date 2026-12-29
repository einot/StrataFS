# 0033. A clean shutdown answers no call after its final commit

**Status:** Accepted
**Note:** 2026-12-29 — with part K9f of ADR 0069 §25, the mount runs on `internal/bucketfs`. `stopServing` then waits for no committer, because `Close`
ends the consistency points itself (ADR 0069 §19). The order of the stop and the two limits, 10 s and 60 s, stay.
**Date:** 2026-12-06
**Revised:** 2026-12-06, after the code — in place, against test-author's
`69bd67f` and coder's `eaad27e` (cherry-picked from `1f2dae5`), as the
session reported their runs. §4 and §5 record the points coder's code
settled where this ADR left them open, which `supervisor` judged in scope:
the read loop's wait for a slot ends at `serverHalt`; a read ended by the
deadline makes no `Debug` record; `Shutdown` waits on a channel the last
connection to unregister closes; failed `Fire`s at the bound and at
`serverHalt` are logged and joined to `Shutdown`'s result, and in
`serveConn` only logged; the refusal of a late connection is inline in
`serveConn`; and `Sync` and `Close` share the helpers `syncFirstPass` and
`syncCommit`. §8 records the trace pass and the flip of the four
configurations that named #82. §10 adds M5, which test-author had to
rewrite too and which this ADR did not list, and records the red run and
the merge bar. The decision, its names and every other assertion of §10
are unchanged.
**Revised:** 2026-12-06, after the review — in place, for two of the
reviewer's findings on `eaad27e`: §10's L3 and E1 now require of the
admitted call's reply only what §4 and Assumption 11 promise, that it is
received whole or not at all and that no other reply arrives, where they
required it received; and §10 gains K7 and K8, `Close` on a failed commit
and a `Sync` queued behind it. §4 gains one sentence for coder's fix of a
third: a call whose goroutine reaches its handler only after the calls'
context is cancelled does not call it. The decision and every other
assertion are unchanged.
**Revised:** 2026-12-12 — cross-reference only: ADR 0042 is the ADR for #83
that *What this does not decide* anticipates, and that bullet now names it.
**Revised:** 2026-12-17 — cross-reference only: ADR 0056 decides the idle
timeouts and the bound on connections that *What this does not decide* left to
a follow-up. Registration now also applies a limit of 64 connections, and can
unregister an idle connection at once. `admit` also refuses a record on a
connection that is not registered. The read loop sets a read deadline before
each record, always in a hold of `lifeMu` in which the server is
`serverServing`, so `Shutdown`'s deadline still ends every blocked read. §4
gains two sentences, and that bullet one. `Shutdown`, both machines and §10's
tests are unchanged.
**Revised:** 2026-12-27 — cross-reference only, for ADR 0068 §6. The backend
that replaces `internal/blobfs` keeps the order of §3: no new call, up to 10 s
to answer the running ones, then one last consistency point of up to 60 s.
Points go on during the 10 s, since calls wait for them there. If `fsinfo` is
in doubt, the settling read runs within the 60 s. The decision is unchanged.
**Issue:** #82

## Context

**The owner's decisions.** Each is recorded as the session reported it on
2026-12-06. Nothing here claims any approval beyond them.

- The release plan, which the owner approved as the architect recommended
  it: #82 comes first in the protocol track and completes #114, whose last
  item is the lifecycle machines (ADR 0014 §8); NfsDurability is specified
  first, scoped to shutdown and the synchronous procedures (ADR 0013, its
  `Revised` line of 2026-12-06); #83, a namespace change answered before a
  commit holds it, is accepted until the redesign and documented by an ADR
  of its own, so this ADR must not make every synchronous procedure wait for
  a commit.
- The three questions of the spec pass, each answered "as you recommended":
  - one pull request carries the spec, this ADR and the code;
  - a record read after shutdown begins is never executed and never
    answered, and its connection closes once the calls it admitted are
    answered or at the drain's bound, with no `NFS3ERR_JUKEBOX`;
  - the drain's bound is 10 s, a constant and not a flag.

**The defect.** #82, "A clean shutdown answers calls after its last commit,
and then loses them". Every statement about the code here was checked by
reading it at `37be4f6`; the branch's `2e53b52` adds only the spec.

- `run` in `cmd/strata/main.go` starts `go fs.Run(serveCtx)` and never waits
  for it. On a signal or a `Serve` error it returns, and its deferred
  `finalCommit` cancels `serveCtx` and calls `fs.Sync` under a fresh 60 s
  context (ADR 0016 §2, §3). `main` then returns.
- `Serve` in `internal/sunrpc/rpc.go` closes only its listener when its
  context is done. Each `serveConn` keeps reading, `readRecord` has no
  deadline, and after each record a `select` picks at random between
  dispatching it and returning.
- Every call runs under `Serve`'s context, which shutdown cancels at once.
  Most of `blobfs` never reads it, so a `SETATTR`, `CREATE`, `REMOVE`,
  `RENAME` or `UNSTABLE` `WRITE` succeeds and is answered; on S3 a `COMMIT`
  or a stable `WRITE` fails in its store calls and is answered
  `NFS3ERR_IO`.
- `Run`'s committer makes a final `Sync` of its own under a fresh 30 s
  context, which the exit cuts.

**The spec.** `docs/tla/NfsDurability.tla`, written before this ADR (ADR 0013
§8), models today's code and this fix, whose six parts are its `Fixes`
members. Its four properties are the issue's done-when list as invariants:
`ShutdownLosesNothing`, `NoLateDispatch`, `ShutdownFailsNoCall` and
`FinalIsLast`. The session ran each configuration on 2026-12-06 with
`bash scripts/tla.sh show <config>`, and `docs/tla/manifest.tsv` records the
outcomes:

| Configuration | Expect | Exit | Distinct states | TLC's route to the violation |
|---|---|---|---|---|
| `NfsDurability` | MustHold | 0 | 456 | |
| `NfsDurability_TwoConns` | MustHold | 0 | 32,652 | |
| `NfsDurability_AnsweredAfterFinal` | MustFail, `ShutdownLosesNothing` | 12 | 129 | StopDispatch, Admit, FinalCommit, Apply, Reply, Exit |
| `NfsDurability_LateDispatch` | MustFail, `NoLateDispatch` | 12 | 4 | StopDispatch, Admit |
| `NfsDurability_CancelledCall` | MustFail, `ShutdownFailsNoCall` | 12 | 68 | StopDispatch, Admit, Apply, OwnCommitFails, Reply |
| `NfsDurability_CommitAfterFinal` | MustFail, `FinalIsLast` | 12 | 79 | StopDispatch, Admit, FinalCommit, Apply, Tick |
| `NfsDurability_NoStopAdmission` | MustFail, `NoLateDispatch` | 12 | 5 | StopDispatch, Admit |
| `NfsDurability_NoCallCtxAtBound` | MustFail, `ShutdownFailsNoCall` | 12 | 130 | Admit, StopDispatch, Apply, OwnCommitFails, Reply |
| `NfsDurability_NoDrainFirst` | MustFail, `ShutdownLosesNothing` | 12 | 291 | Admit, StopDispatch, CommitterStop, FinalCommit, Apply, Reply, Exit |
| `NfsDurability_NoCloseAtBound` | MustFail, `ShutdownLosesNothing` | 12 | 381 | Admit, StopDispatch, DrainTimeout, CommitterStop, FinalCommit, Apply, Reply, Exit |
| `NfsDurability_NoCloseAfterFinal` | MustFail, `FinalIsLast` | 12 | 295 | Admit, StopDispatch, DrainTimeout, CommitterStop, FinalCommit, Apply, OwnCommit |

The four configurations without members are today's code and name #82;
they flip to MustHold when this ADR's code lands (§8). Each counterexample's
whole trace is the session's record of the run, and the routes above are
what §10's tests are written from.

**What this constrains.** `internal/sunrpc` (its shutdown, the context its
calls run under, and two new machines), `internal/blobfs` (the mount mode's
`Closed` state, a final-commit method, and the committer's stop),
`cmd/strata` (`run`'s order), `docs/tla/` and `docs/vocabulary.md`. Nothing
on the wire changes but which calls are answered during a shutdown. No
flag, format or `vfs.FS` method changes (§9).

## Decision

### 1. A record read after shutdown begins

Shutdown begins when the server's `StopDispatch` fires (§4). From then on:

- **No record is executed.** A record the server reads is dropped before
  anything decodes it beyond its record marking; no handler, no duplicate
  request cache entry, nothing else sees it. The connection then stops
  reading.
- **No such record is answered.** No reply, accepted or denied, is written
  for it.
- **Its connection closes** once every call it admitted before shutdown is
  answered, or at the drain's bound (§2), whichever comes first. A
  connection accepted after shutdown began is closed without a read.

So, to a client, a call sent during shutdown is one whose server went away,
which a hard mount already handles: RFC 1813 §1.6, "With stateless servers,
a client need only retry a request until the server responds; the client
does not even need to know that the server has crashed", and nfs(5), "NFS
requests are retried indefinitely" under `hard`, which every mount command
strata prints carries (ADR 0015). Over a reliable transport a caller with no
reply "cannot assume that the remote procedure was not executed" (RFC 5531
§5), so it resends, and the call, never executed, runs once after the
restart.

### 2. The drain and its bound

- Between `StopDispatch` and the final commit, the server waits for every
  connection to close (§1). That is the drain.
- **The bound is 10 s** (`drainTimeout`, §6), by the owner's decision. Worst
  case, shutdown takes 10 s of drain and 60 s of final commit
  (`shutdownTimeout`, ADR 0016 §3), 70 s, under systemd's default stop
  timeout of 90 s (*Sources*).
- **At the bound** every connection still open is closed, its socket first,
  so that a reply write blocked on it returns, and then its machine, in the
  hold of its write lock, so that no reply is written to it afterwards
  (§4). Only then does the drain end (`Halt`) and the calls' context get
  cancelled, so that no call that context fails can be answered with that
  failure.
- **A call still running at the bound** is never answered. It may change
  memory after the final commit, which is lost with the process, and the
  client resends it after the restart.

### 3. The order of a clean shutdown

Whatever begins it, a signal, a failed `Serve` or a failure to listen
(ADR 0016 §2):

1. `serveCtx` is cancelled: `Serve` stops accepting, and `Run`'s committer
   returns without a commit of its own (§5).
2. The server's `Shutdown` runs the drain (§2, §4).
3. `run` waits for `Run` to return, within the same 10 s as the drain.
4. The final commit: `FS.Close`, under a fresh 60 s context, which commits
   and closes the mount in one hold of `FS.commitMu` (§5).
5. `run` returns, and the process exits.

Steps 1 to 3 are `stopServing` (§6), which is the `endServing` that ADR 0016
§3's `finalCommit` calls; step 4 is the `sync` it calls. So `finalCommit`
itself does not change.

### 4. `internal/sunrpc`

**API.** Pinned; every name below `Shutdown` is new.

```go
// ErrShutdown is Shutdown's answer once shutdown has begun.
var ErrShutdown = errors.New("sunrpc: server is already shutting down")

// Serve: unchanged (ADR 0016 §1).
func (s *Server) Serve(ctx context.Context, ln net.Listener) error

// Shutdown stops the server admitting records and waits for the calls it
// admitted, until every connection has closed or ctx is done.
func (s *Server) Shutdown(ctx context.Context) error
```

**`Serve` keeps ADR 0016 §1's contract** word for word: it accepts until its
context is done, or until Accept fails with an error that is not temporary,
which it returns, and returns nil exactly when its context is done. Its
context now only ends accepting. It no longer reaches the calls: cancelling
it neither stops a connection reading nor cancels a call. A connection that
`Serve` accepts after `StopDispatch` is closed at once, unread.

**The calls' context.** `NewServer` makes one context, from
`context.Background()`, with its cancel function, and every handler's `Call`
runs under it. Only `Halt` (below) cancels it.

**The server machine.** In a new file `internal/sunrpc/lifecycle.go`, whose
`Spec:` line cites this section:

```go
type serverPhase uint8

const (
    serverServing  serverPhase = iota + 1 // admits each record it reads
    serverDraining                        // shutdown has begun: admits none
    serverStopped                         // the drain has ended
)

type serverEvent uint8

const (
    serverStopDispatch serverEvent = iota + 1 // Shutdown begins
    serverHalt                                // the drain ends
)

var serverPhases = fsm.NewTable("serverState",
    fsm.Edge[serverPhase, serverEvent]{From: serverServing, On: serverStopDispatch, To: serverDraining},
    fsm.Edge[serverPhase, serverEvent]{From: serverDraining, On: serverHalt, To: serverStopped})
```

`Server` gains `lifeMu sync.Mutex` and `serverState
*fsm.Machine[serverPhase, serverEvent]`, which `NewServer` makes at
`serverServing` and `lifeMu` guards: every `State` and `Fire` of it is made
holding `lifeMu`. `lifeMu` also guards the set of registered connections.

**The connection machine.** In the same file:

```go
type connPhase uint8

const (
    connOpen     connPhase = iota + 1 // reading records
    connDraining                      // reads no more; answers what it admitted
    connClosed                        // its socket is closed; no reply is written
)

type connEvent uint8

const (
    connStopRead connEvent = iota + 1 // its read loop has ended
    connHangup                        // it is closed
)

var connPhases = fsm.NewTable("connState",
    fsm.Edge[connPhase, connEvent]{From: connOpen, On: connStopRead, To: connDraining},
    fsm.Edge[connPhase, connEvent]{From: connDraining, On: connHangup, To: connClosed},
    fsm.Edge[connPhase, connEvent]{From: connOpen, On: connHangup, To: connClosed})
```

`serveConn` keeps one `rpcConn` per connection: its `net.Conn`, its
`writeMu sync.Mutex`, `connState *fsm.Machine[connPhase, connEvent]`, made
at `connOpen`, which `writeMu` guards, and a `sync.WaitGroup` of the calls it
admitted. `String` methods follow ADR 0014 §3: the bare names of
`docs/vocabulary.md` V5, and `"serverPhase(<n>)"`, `"serverEvent(<n>)"`,
`"connPhase(<n>)"` or `"connEvent(<n>)"` for a value with none.

**Registration.** On start, `serveConn` takes `lifeMu`. If the server is not
`serverServing`, it releases it, closes the socket and returns, having read
nothing. Otherwise it registers the connection and releases `lifeMu`.

**Admission.** After it reads a record, `serveConn` takes an in-flight slot
as now, and then calls `(*Server).admit`, which, holding `lifeMu`, admits
the record exactly when the server is `serverServing`, and in the same hold
adds the call to the connection's WaitGroup. So every record is admitted
before `StopDispatch` or refused after it, and every admitted call is
counted before the drain can look. A refused record releases its slot and
ends the read loop. `admit` reads nothing but the server's state; it is the
gate E14 exempts (§7). Since ADR 0056, registration applies a limit of 64
connections and can unregister an idle one, and `admit` also refuses a record
on a connection that is not registered (E16). A connection that the limit
unregistered has no call, and can end after `Shutdown` returns, writing nothing.

**The read loop's end.** Whatever ends it, end of file, an error, a read
deadline, a refused record or an oversized one, `serveConn` then:

1. holding `writeMu`, fires `connStopRead` if the connection is `connOpen`;
2. waits for every call it admitted;
3. holding `writeMu`, if the connection is not `connClosed`, closes the
   socket and fires `connHangup`;
4. holding `lifeMu`, unregisters the connection.

**Replies.** A call's reply is written holding `writeMu`, and only if the
connection is not `connClosed`; otherwise it is dropped. A failed write
closes the socket, as now, and fires nothing: the read loop's end does.

**`Shutdown(ctx)`.**

1. Holding `lifeMu`: if the server is not `serverServing`, it returns an
   error that `errors.Is` matches to `ErrShutdown`, having changed nothing.
   Otherwise it fires `serverStopDispatch` and takes the registered
   connections.
2. It sets each one's read deadline to now, which ends a blocked read
   ("SetReadDeadline sets the deadline for future Read calls and any
   currently-blocked Read call", *Sources*).
3. It waits until no connection is registered, or until `ctx` is done.
4. If `ctx` was done first, then for each connection still registered it
   closes the socket, and then, holding `writeMu`, fires `connHangup` if the
   connection is not `connClosed`. It logs one `Warn` record, with the
   number of connections it closed under the key `connections`.
5. Holding `lifeMu`, it fires `serverHalt`, and then cancels the calls'
   context.
6. It returns nil if step 3 ended with no connection registered, and
   `ctx.Err()` otherwise.

After `Shutdown` returns, no handler is called and no reply is written: every
connection is `connClosed`, and every record read after step 1 was refused.
A handler still running keeps running, under a cancelled context, and its
reply is dropped. A call admitted before `serverHalt` whose goroutine has
not yet called its handler when the calls' context is cancelled does not
call it: the goroutine checks the context first, so a goroutine delayed past
the bound starts nothing (from the review of `eaad27e`).

**Locks.** `lifeMu` and a `writeMu` are never held together. A `Fire` that
fails is logged at `Error` with ADR 0014 §9's keys and returned, as ADR 0014
§3 asks; every one here is guarded by a check of the state in the same hold,
so none is expected. Legal transitions add no log record.

**What the code settled** (`eaad27e`). Where this section left a detail
open, the code decides it so:

- A read loop waiting for an in-flight slot stops waiting when the calls'
  context is done, at `serverHalt`, after which no call it admitted could be
  answered; until then it waits, and `admit` then refuses the record.
- A read that the read deadline ends makes no `Debug` "connection closed"
  record; other read errors still do.
- `Shutdown` learns that every connection has unregistered through a
  channel `drained`, made in step 1's hold of `lifeMu` and closed there at
  once if none is registered, and otherwise by the `serveConn` whose
  unregistering, under `lifeMu`, leaves none.
- A second `Shutdown` returns `ErrShutdown` itself. A `Fire` that fails at
  the bound or at `serverHalt` is logged and joined with `ctx.Err()` in the
  result; one that fails in `serveConn`, which returns nothing, is logged.
- The refusal of a connection registered after `StopDispatch` is inline in
  `serveConn`, as E14's row names it, and the connection's serial for the
  duplicate request cache is taken after it registers.

### 5. `internal/blobfs`

**The mount mode** (`internal/blobfs/mode.go`; ADR 0014 §7):

```go
const (
    mountWritable mountMode = iota + 1 // accepts changes
    mountReadOnly                      // Config.ReadOnly
    mountDiverged                      // lost a swap to another writer
    mountClosed                        // the final commit is done; terminal
)

const (
    mountDiverge mountEvent = 1 // a read of the root pointer showed another writer's root pointer, or none
    mountClose   mountEvent = 2 // FS.Close's final commit is done
)

var mountModes = fsm.NewTable("mode",
    fsm.Edge[mountMode, mountEvent]{From: mountWritable, On: mountDiverge, To: mountDiverged},
    fsm.Edge[mountMode, mountEvent]{From: mountWritable, On: mountClose, To: mountClosed},
    fsm.Edge[mountMode, mountEvent]{From: mountReadOnly, On: mountClose, To: mountClosed},
    fsm.Edge[mountMode, mountEvent]{From: mountDiverged, On: mountClose, To: mountClosed})
```

`String` gives `"Closed"` and `"Close"`. ReadOnly and Diverged now each have
one edge out, to Closed, which refuses every change they refuse.

**`mutable()`** answers `vfs.ErrJukebox` for `mountClosed`, and the rest as
ADR 0014 §7 has it: nil, `vfs.ErrROFS`, `vfs.ErrStale`, and
`vfs.ErrServerFault` for any other value. `Access` masks a Closed mount as it
masks a read-only one, through `mutable()` (ADR 0027 §4).

**`FS.Close`.**

```go
// Close makes the final commit and closes the mount.
func (f *FS) Close(ctx context.Context) error
```

- If the mode is `mountClosed`, it returns an error that `errors.Is` matches
  to `vfs.ErrJukebox`, having written nothing.
- Otherwise it does what `Sync` does, its first pass and then, holding
  `FS.commitMu`, its commit. Still holding `FS.commitMu`, it takes `FS.mu`
  for writing and, if the mode is not `mountClosed`, fires `mountClose`,
  whatever the commit's outcome: a failed first pass, a clean namespace, a
  diverged mount's refusal, a read-only mount, a failed or successful
  commit.
- It returns the commit's error, or the first pass's, and nil when the
  commit succeeded or there was nothing to commit.

**`Sync` refuses a Closed mount.** At its top, before its first pass, and
again once it holds `FS.commitMu`, before it reads `FS.dirty`, `Sync`
returns an error that `errors.Is` matches to `vfs.ErrJukebox`, having written
nothing, if the mode is `mountClosed`. The second check is the one that
counts: `Close` fires holding `FS.commitMu`, so a `Sync` that waited for it
sees `mountClosed`. So `Commit`, a stable `Write` and a budget drain made
after `Close` fail with that error, and no snapshot or root pointer is
written after the final commit. A chunk that a call still running uploads
afterwards, through `commitFile` or a first pass, is an object no snapshot
names; nothing reads or deletes such a chunk today, and the redesign's
sweeper will collect it (`docs/DESIGN.md` §8).

**The committer.** When its context is done, `Run`'s committer returns,
without a `Sync` of its own. `Run` returns once it has.

**What the code settled** (`eaad27e`). `Sync` and `Close` share two helpers:
`syncFirstPass`, the first pass, holding no lock, and `syncCommit`,
everything after it, which its caller runs holding `FS.commitMu` and which
makes the refusal of a Closed mount before it reads `FS.dirty`. `Close` runs
`syncCommit` only if its first pass succeeded, and fires `mountClose` either
way. Both answer a Closed mount with one error, `errMountClosed`, which
wraps `vfs.ErrJukebox`.

### 6. `cmd/strata`

```go
// drainTimeout bounds the drain before the final commit (ADR 0033 §2).
const drainTimeout = 10 * time.Second

// stopServing ends serving before the final commit (ADR 0033 §3).
func stopServing(cancel func(), shutdown func(context.Context) error, ran <-chan struct{}, bound time.Duration) error
```

**`stopServing`**:

- calls `cancel` once, before anything else;
- then calls `shutdown` once, under a context from
  `context.WithTimeout(context.Background(), bound)`;
- then waits until `ran` is closed or that same context is done;
- cancels that context before it returns;
- returns `errors.Join(shutdownErr, waitErr)`, where `waitErr` is nil if
  `ran` was closed in time, and otherwise wraps the context's error, so it
  returns nil exactly when `shutdown` returned nil and `ran` was closed in
  time;
- logs nothing.

**`run`**, right after `New` and its error check:

1. `serveCtx, cancelServing := context.WithCancel(ctx)`;
2. `rpc := sunrpc.NewServer(log)` and the two `Register` calls, moved up
   from below;
3. `ran := make(chan struct{})` and `go func() { fs.Run(serveCtx); close(ran) }()`,
   moved up from after the listen;
4. the deferred final commit, as ADR 0016 §2 has it, now
   `err = finalCommit(err, endServing, fs.Close)`, where `endServing` calls
   `stopServing(cancelServing, rpc.Shutdown, ran, drainTimeout)` and, if it
   returns an error, logs one `Warn` record with it under `err`.

Nothing between `New` and the `defer` can return, so every return after
`New` still makes the final commit. The listen, the mount instructions,
`Serve` and the `select` follow as now. `finalCommit` and `shutdownTimeout`
do not change. The exit status is `finalCommit`'s result, as now: a drain
that reached its bound is logged, not an error.

### 7. The state and policy rules (ADR 0018)

- **The server machine** is security-relevant, since a gate reads it: the
  admission check refuses every request once shutdown has begun, whoever
  asks (ADR 0018 §2). Both its edges only narrow, and no caller causes
  either: a signal, a failed `Serve` or `run` does. So neither asks a policy
  (ADR 0018 §5). Every `Fire` holds `lifeMu`, which is a `sync.Mutex`.
- **The connection machine** is not security-relevant. The reply check
  reads it, but that decides whether the server writes, not whether a caller
  may do something, and its state records no authority a caller holds.
- **The mount mode's `mountClose`** only narrows and no caller causes it, so
  it asks no policy; its `Fire` is made holding `FS.mu` for writing, as
  ADR 0014 §7 has every `Fire` of the mode made.
- **E14, the shutdown admission gate**: `(*Server).admit`, in
  `internal/sunrpc/rpc.go`, and `serveConn`'s refusal of a connection
  registered after `StopDispatch`; exempt from the policy rule's "in
  `internal/policy`". It judges the server's lifecycle, not the caller, so
  it has no `Request` to read; `policy` could name `serverPhase` only by
  importing `sunrpc`; and it fails closed, admitting in `serverServing`
  alone. These are E11's reasons for the mount gate. `docs/adr/exemptions.md`
  gains the row.
- **Not reached:** `run`'s order and `stopServing`, which hold no state of
  their own between named states; `Run`'s committer goroutine, which run
  waits for and which holds no state; and `Shutdown`'s wait.

### 8. The model and the trace

The six members are this code:

| Member | Code |
|---|---|
| `StopAdmission` | `admit` under `lifeMu`, with `StopDispatch` in the same lock; `Shutdown`'s read deadlines (`StopRead`); `serveConn`'s refusal of a connection registered late |
| `CallCtxAtBound` | the calls' context, cancelled at `serverHalt` only |
| `DrainFirst` | `finalCommit` calls `fs.Close` after `endServing`, which runs `Shutdown` |
| `CloseAtBound` | `Shutdown`'s step 4 |
| `OneFinalCommit` | the committer's return without a `Sync`, and `stopServing`'s wait for `ran` |
| `CloseAfterFinal` | `FS.Close`'s `Fire` in its hold of `FS.commitMu`, and `Sync`'s refusal under it |

Two departures from the model, each argued:

- **`stopServing` waits for `ran` within the bound**, where the model's
  `FinalCommit` waits for the committer however long it takes. A committer
  that has not returned by then is one blocked in a periodic `Sync` under a
  cancelled context; with `CloseAfterFinal`, a commit it makes before the
  final one is harmless and one after it is refused, which is why the module
  gives `OneFinalCommit` no MustFail configuration (its J7).
- **At the bound, Go closes connections, then fires `serverHalt`, then
  cancels the calls' context**, where the model's `DrainTimeout` does all
  three in one step. A reply written between two closes precedes its own
  connection's close and so the final commit (the module's R5); and since
  the calls' context is cancelled last, no failure it causes can be
  answered.

When the code lands, on this branch: the four configurations without members
flip to MustHold with all six members added, and are calibrated again; the
NfsDurability rows of `docs/tla/trace.tsv` are rewritten for the new
symbols, the CommitProtocol rows gain `FS.Close` where it performs a commit
action, and both modules' `Checked against` lines and V3 and V5 of
`docs/vocabulary.md` are set from coder's commit (ADR 0013 §8). The
architect makes those changes.

**The trace pass, made against `eaad27e`.** By reading the code at that
commit; with no shell, the architect found what it changed by reading the
functions this ADR names and searching the tree for its new names, not by
a diff. The session then confirmed it: `git diff --stat 37be4f6 eaad27e --
internal cmd ':(exclude)*_test.go'` lists exactly `cmd/strata/main.go`,
`internal/blobfs/commit.go`, `internal/blobfs/fs.go`,
`internal/blobfs/mode.go`, `internal/sunrpc/lifecycle.go` and
`internal/sunrpc/rpc.go`, the six files read, and the trace tripwire,
`go test ./internal/blobfs -run TestTLATrace`, passed on the rewritten
table.

- NfsDurability's rows of `docs/tla/trace.tsv` now name
  `Server.Shutdown`, `Server.admit`, `Server.serveConn`, `FS.Sync`,
  `FS.syncCommit`, `FS.Close`, `FS.committer`, `stopServing`, `finalCommit`,
  `run` and `main`, besides the changing `vfs.FS` methods and `FS.Commit`
  and `FS.syncFileAndNamespace`, which did not change; each names the locks
  the code holds.
- CommitProtocol's rows: `Flush` and the four probe verdicts gain rows for
  `FS.syncCommit` and `FS.Close`, and `Flush` one for `FS.syncFirstPass`;
  `FS.Sync`'s rows say it reaches them through `syncCommit`; every row whose
  locks said "held by Sync" now says "held by Sync or Close"; and `Mutate`'s
  row for `FS.mutable` cites this ADR. The functions those rows name and
  that this ADR's code did not change, `seal`, `commitSealed`,
  `applyLocked`, `resolveRoot`, `settleAll` and the rest, are as `4bc9378`
  had them.
- Both modules are checked against `eaad27e`; NfsDurability gains a
  `Revised` line, and its actions' Go lines name the new symbols.
- The four configurations that named #82 flip to MustHold with all six
  members. The session calibrated each again on 2026-12-06, with
  `bash scripts/tla.sh show <config>`, and `docs/tla/manifest.tsv` records
  the outcome:

  | Configuration | Exit | States generated | Distinct states |
  |---|---|---|---|
  | `NfsDurability_AnsweredAfterFinal` | 0 | 136 | 66 |
  | `NfsDurability_LateDispatch` | 0 | 136 | 66 |
  | `NfsDurability_CancelledCall` | 0 | 149 | 74 |
  | `NfsDurability_CommitAfterFinal` | 0 | 136 | 66 |

  Each printed "Model checking completed. No error has been found." with
  no state left on its queue.
- `docs/vocabulary.md` V1's `Closed` and `Close`, and V5's Go names and
  members, exist as of `eaad27e`.

### 9. `internal/vfs`

No change. Closing the mount is not a `vfs.FS` method: only `cmd/strata`,
which holds the `*blobfs.FS` it made, closes it, and the NFS server never
does. `vfs.ErrJukebox` already exists, and the contract nowhere says what a
closed backend answers, since no caller of `vfs.FS` closes one.

### 10. The test surface

**Names a test may use.** In `internal/sunrpc`: `NewServer`, `Register`,
`Serve`, `Shutdown`, `ErrShutdown`, `Handler`, `Cred`; and, from a test in
package `sunrpc`, `serverPhases`, `connPhases`, the types and constants of §4
and their `String` methods. In `internal/blobfs`: `New`, `Config`, the
`vfs.FS` methods, `Sync`, `Commit`, `Run`, `Close`; and, in package `blobfs`,
`mountModes`, `mountMode`, `mountEvent`, the constants of §5, `FS.mode` and
`mutable`. In `cmd/strata`: `drainTimeout`, `stopServing`, `finalCommit`,
`shutdownTimeout`. In `internal/store`: `NewLocal` and the `Store` interface.
`vfs`'s statuses.

**`internal/sunrpc`** (a new file; a handler whose `Call` blocks until the
test releases it, and signals when it is entered):

- **L1.** `serverPhases.Name()` is `"serverState"`, and `Edges()` is exactly
  its two edges, in §4's order; `connPhases.Name()` is `"connState"`, and
  `Edges()` is exactly its three, in order. The `String` of each constant is
  its bare name, and of an unnamed value, such as `serverPhase(9)`, is
  `"serverPhase(9)"`, likewise for the other three types.
- **L2. The drain waits for an admitted call and lets it answer.** A call is
  sent and its handler entered; `Shutdown` (5 s) starts; 200 ms later it
  has not returned, and the handler's context is not done; the handler is
  released; the client reads that call's reply, accepted and `SUCCESS`;
  `Shutdown` returns nil within 2 s of the release; the client then reads
  end of file, or an error, within 2 s, and no other byte.
- **L3. A record sent after shutdown began is neither executed nor
  answered.** Connection A has a call held in its handler; connection B is
  open and idle. `Shutdown` (5 s) starts. The test waits for B to read end of
  file, which shows shutdown has begun. Then it sends a second call on A,
  dials a new connection C, which `Serve`, whose context is not cancelled,
  still accepts, and sends a call on C. It releases A's handler. Then:
  - A, read until it ends with end of file or an error other than the
    read's deadline, within 5 s, gives at most one complete reply record,
    and that one, if any, answers the first call, accepted, `SUCCESS`, with
    the handler's body. No record answers the second call. Bytes that never
    complete a record, then an error, are allowed: the second call's record
    is unread when the server closes A, so the close can reset A and drop a
    reply still in the server's send queue, which Assumption 11 accepts.
  - C ends the same way, with no complete record.
  - The handler was entered exactly once, and `Shutdown` returns nil.

  Revised after the review of `eaad27e`: L3 first required A to read the
  first reply whole, which §4 does not promise once a record is left unread.
- **L4. The bound.** A handler that blocks until the test ends, keeping its
  context. `Shutdown` with a 300 ms context returns an error that
  `errors.Is` matches to `context.DeadlineExceeded`, no sooner than 300 ms
  and within 3 s. The client reads end of file, or an error, with no reply,
  within 2 s after that. The handler's context is done within 1 s after
  `Shutdown` returned. Released afterwards, the handler's reply never
  reaches the client.
- **L5. An idle connection does not hold the drain.** With one connection
  open and nothing sent, `Shutdown` (5 s) returns nil within 1 s, and the
  client reads end of file.
- **L6.** A second `Shutdown` returns an error `errors.Is` matches to
  `ErrShutdown` within 1 s, whether the first has returned or not; the first
  returns nil.
- **L7. `Serve`'s context does not reach the calls.** With a call held in
  its handler, cancelling `Serve`'s context leaves the handler's context not
  done 200 ms later, and the released call is answered.
- **L8.** `Shutdown` on a server that never served returns nil within 1 s.

**`internal/blobfs`** (a new file, and two existing tests rewritten):

- **M2, rewritten** (`TestMountModesTableHasOnlyTheDivergeEdge`, which the
  table outgrows; it may be renamed): `mountModes.Name()` is `"mode"`, and
  `Edges()` is exactly §5's four edges, in order.
- **M9, rewritten** (`TestMutableAnswersForEveryMountMode`): `mountClosed`
  answers `vfs.ErrJukebox`; `mountMode(0)` and `mountMode(5)` answer
  `vfs.ErrServerFault`; the other three as before.
- **M5, rewritten** (`TestMountModeAndEventStrings`), which this section
  did not list when it was first written: it pinned `mountMode(4)` as a
  value with no name, which `mountClosed` now is, so its unnamed values are
  `mountMode(5)` and `mountEvent(3)`, and it gains `"Closed"` and
  `"Close"`.
- **K1.** `mountClosed == 4`, `mountClose == 2`, and their `String`s are
  `"Closed"` and `"Close"`.
- **K2. `Close` commits and closes.** A writable `FS` over
  `store.NewLocal(dir)`, with a `CommitInterval` of an hour so that no tick
  runs: a `Create` of `a` and an `UNSTABLE` `Write` of known bytes to it;
  `Close` returns nil and `f.mode.State()` is `mountClosed`. A new `FS` over
  a new `NewLocal(dir)` finds `a` with those bytes.
- **K3. Nothing changes and nothing is written after `Close`.** The same,
  over a store wrapper that counts `Put`, `PutIfMatch` and `Delete`. After
  `Close`: `Create`, `Mkdir`, `Symlink`, `Remove`, `Rename`, a `SetAttr` of
  the mode and a `Write` each return an error `errors.Is` matches to
  `vfs.ErrJukebox`, and so do `Sync` and `Commit`; the count is what it was
  when `Close` returned.
- **K4. A read-only mount closes.** Over a bucket that holds a filesystem,
  with `Config.ReadOnly`: `Close` returns nil, the mode is `mountClosed`, no
  write call reached the store, and `Create` answers `vfs.ErrJukebox`.
- **K5.** A second `Close` returns an error `errors.Is` matches to
  `vfs.ErrJukebox`, and writes nothing.
- **K6. The committer stops without a commit.** A writable `FS` with a
  `CommitInterval` of an hour, over the counting wrapper: a `Create` of
  `x`; `Run` started and its context cancelled; `Run` returns within 2 s,
  and the count did not move from before `Run` started. A `Close` after it
  commits `x`, as a new `FS` over the same directory shows.
- **K7. `Close` closes the mount when its commit fails.** Added after the
  review of `eaad27e`. Over ADR 0023's harness, `uc43Store`, on a writable
  mount with a `Create` of `x` since `New`, in two cases:
  - (a) the commit's swap of the root pointer is answered with
    `store.ErrUnsupported` (`armAnswer501`), and the mount has no opt-in,
    so ADR 0021 §2 refuses the commit: `Close` returns an error that
    `errors.Is` matches to `store.ErrUnsupported`;
  - (b) another writer's root pointer is written on the inner store first
    (`uc43WriteForeignRoot`, at the mount's epoch plus one), so the swap
    fails its condition and the probe shows another writer (ADR 0022 §3):
    `Close` returns an error whose text contains `"commit conflict"`, and
    the mount diverged before it closed.

  In each, `Close` returns within 5 s and `f.mode.State()` is then
  `mountClosed`. After it returned, a `Sync` and a `Create` of `z` each
  return an error that `errors.Is` matches to `vfs.ErrJukebox`, and the
  harness records no store call of any kind. A remount finds no `x`.
- **K8. A `Sync` queued behind `Close` commits nothing.** Added after the
  review of `eaad27e`. Over the same harness, on a writable mount with a
  `Create` of `x`: the root pointer's swap is held (`armHoldSwap`), `Close`
  is started and the test waits until the held swap is entered, so `Close`
  holds `FS.commitMu` and its seal is made. A `Create` of `y` then
  succeeds, and a `Sync` is started; 100 ms later it has not returned. The
  swap is released. Then:
  - `Close` returns nil, and `f.mode.State()` is `mountClosed`;
  - the queued `Sync` returns an error that `errors.Is` matches to
    `vfs.ErrJukebox`;
  - since `Close` started, the harness recorded exactly one snapshot `Put`
    and one swap of the root pointer, both `Close`'s;
  - a remount finds `x` and not `y`.

**`cmd/strata`** (a new file):

- **R1.** `drainTimeout == 10 * time.Second`.
- **R2. The order.** With recording fakes: `cancel` once, then `shutdown`
  once, and nothing else; `stopServing` does not return before `ran` is
  closed, when it is closed 100 ms after `shutdown` returned, with a bound
  of 5 s, and then returns nil.
- **R3. The bound.** `shutdown`'s context is not done when it is entered,
  has a deadline in [t0 + bound, t1 + bound] with t0 and t1 taken just
  before and after the call, and is done once `stopServing` has returned.
- **R4. The result.** `shutdown` returns an error E and `ran` closes: the
  result `errors.Is` matches E. `shutdown` returns nil and `ran` never
  closes, with a bound of 100 ms: the result is non-nil, comes no sooner
  than 100 ms and within 2 s, and `errors.Is` matches
  `context.DeadlineExceeded`. Both: it matches both.
- **C1 to C4** (ADR 0016 §4) stand unchanged.

**End to end, `internal/nfs`** (a new file; #82's fourth done-when): a
writable `FS` over `store.NewLocal(dir)`, a `sunrpc` server with `nfs`'s
program registered behind a test `Handler` that delegates to it and holds
the first `CREATE` until released, served on loopback, the root handle taken
from `fs.Root()` as the package's integration test does:

- **E1.** A `CREATE` of `a` is sent and held. `Shutdown` (5 s) starts. Once
  an idle second connection reads end of file, a `CREATE` of `b` is sent on
  the first. The held call is released. Then:
  - the first connection, read until it ends as L3's A does, gives at most
    one complete reply record, and that one, if any, answers `a`'s `CREATE`
    with `NFS3_OK`; no record answers `b`'s; bytes that never complete a
    record, then an error, are allowed, as in L3;
  - the test `Handler` saw exactly one `Call`;
  - `Shutdown` returns nil, and `fs.Close` returns nil;
  - a new `FS` over a new `NewLocal(dir)` finds `a`, whether or not its
    reply arrived, since its change was made before its reply was written
    and the drain waited for that; and `b` answers `vfs.ErrNoEnt`.

  Revised after the review of `eaad27e`, as L3 was.

**Safety.** Every wait in a test is bounded at 5 s or less, and every
server, connection, context and held handler is released in cleanup.

**The expected red run** against the code at `37be4f6`: each new file fails
to build, naming `Shutdown`, `ErrShutdown`, `serverPhases`, `connPhases`,
`FS.Close`, `mountClosed`, `mountClose`, `drainTimeout` or `stopServing`;
the rewritten M2 and M9 fail to build with them, as their package does. Every
other existing test still passes, ADR 0016's S1 to S6 and C1 to C4 among
them.

**The runs** (the session's report). On this ADR's commit `4b2f7a8` with
test-author's `69bd67f`, `internal/sunrpc`, `internal/blobfs`,
`internal/nfs` and `cmd/strata` failed to build, naming `Shutdown`,
`FS.Close` and `stopServing`, and every other package passed: the red run
expected. With coder's `eaad27e` on top, the merge bar passed: `gofmt -l .`
printed nothing, and `go vet ./...` and `go test -race -count=1 ./...`
passed. L2, L3, L4 and E1, which test-author had flagged as open to a reset
of the connection in L3 and E1, passed 30 runs in a row under `-race` on
macOS. That shows no flake at that count, not that none can occur.

**What only review can show:**

- that `admit` and `serverStopDispatch` are in holds of `lifeMu`, and the
  WaitGroup's `Add` in `admit`'s;
- that every `Fire` of `serverState` holds `lifeMu`, every `Fire` of a
  connection's `connState` holds its `writeMu`, and no code holds both;
- that at the bound each socket is closed before its `connHangup`, and every
  close before `serverHalt` and the cancel;
- that `FS.Close` fires `mountClose` holding `FS.commitMu` and `FS.mu` for
  writing, on every path, and that `Sync`'s check under `FS.commitMu` comes
  before it reads `FS.dirty`; K7 and K8 test two failed commits and a queued
  `Sync`, and a failed first pass and a read-only or clean mount are left to
  review and to K4;
- that the committer makes no `Sync` on its way out;
- `run`'s order, that nothing between `New` and the `defer` returns, and
  that `endServing` is `stopServing`'s;
- the `Warn` records.

### 11. `CHANGES`

One line, not `BREAKING:`, since no deployment needs to act:

> A clean shutdown (SIGTERM or SIGINT) stops taking new NFS calls, waits up
> to 10 s for the calls in progress, then makes one final commit; a call
> that arrives during shutdown is not answered, and a hard-mounted client
> resends it once strata is back.

## Assumptions

Each is mine, a judgement call no issue or earlier ADR required, unless it
says otherwise.

1. **Status Accepted**, on the owner's answers of 2026-12-06 as the session
   reported them.
2. **The 10 s bound** is the owner's decision; the value was my
   recommendation, chosen so that drain and final commit fit under
   systemd's default stop timeout of 90 s. A stable `WRITE` or a `COMMIT`
   runs one commit, which takes seconds on S3; one that takes longer is
   lost unanswered and resent.
3. **`Shutdown` is a method of its own**, as net/http's `Server.Shutdown`
   is, rather than `Serve`'s context: `run` must drain after a failed
   `Serve` as after a signal, and ADR 0016 §1's contract for `Serve`, with
   its tests S1 to S6, stands.
4. **The calls' context is the server's own**, no longer `Serve`'s, which
   changes when a call's context is cancelled for every user of `sunrpc`;
   the repository's only users are `run` and tests, none of which relies on
   the old behaviour (read at `37be4f6`).
5. **A read deadline ends a blocked read**, rather than closing the socket,
   which would lose the replies still to come.
6. **At the bound, sockets close before `serverHalt` and the cancel** (§8),
   so that `ShutdownFailsNoCall` holds in Go as in the model.
7. **`vfs.ErrJukebox` for a Closed mount**, from `mutable()` and `Sync`.
   Only a call still running after the final commit meets it, and its reply
   is never written; should an embedder write one, `JUKEBOX` asks a client
   to try again later (RFC 1813 §2.6), which is the truth.
8. **`Close` fires whatever the commit's outcome**: the process is exiting,
   and a mount that stays Writable after a failed final commit would let a
   straggler's commit follow it.
9. **The committer's wait shares the drain's 10 s** (§8), so that no
   goroutine can hold the exit past 70 s.
10. **A drain that reaches its bound is logged, not an exit error**: the
    calls it cut were never answered, so nothing acknowledged is lost, and
    the final commit's outcome stays what decides the exit status
    (ADR 0016 §3).
11. **No lingering close.** A connection is closed with `Close` alone, with
    no half-close and no read to empty it first. Closing a socket that still
    holds unread data can reset it and drop a reply sent just before, which
    the client then resends after the restart: no change is lost, but a
    non-idempotent call can run twice and answer an error, as after any
    restart (ADR 0002). A lingering read would cost time inside the bound
    for every connection whose client keeps sending.
12. **A straggler's chunk uploads after the final commit** are allowed
    (§5): they write objects nothing names, and refusing them would mean a
    mode check in every flush.
13. **E14 rather than a policy** (§7).
14. **The names**: the types, tables, fields, `rpcConn`, `lifeMu`, `admit`,
    `stopServing` and `drainTimeout`. V5 had reserved the bare names, and
    `docs/vocabulary.md` records the Go ones.
15. **No `vfs` change** (§9).
16. **Not breaking** (§11).
17. **Read, not run.** Every statement about the code was checked by
    reading it at `37be4f6`, the commit `2e53b52` adds a spec to; the TLC
    outcomes are the session's runs.

## Alternatives considered

- **Answer a record read after shutdown with `NFS3ERR_JUKEBOX`.** A reply
  needs each procedure's result body, which `sunrpc` cannot build; MOUNT
  and NULL have no such status; and Linux retries it after a delay
  (`nfs3_rpc_wrapper`, `nfs3_async_handle_jukebox`, *Sources*) against a
  server that is leaving, which ends where a closed connection does. The
  owner chose no reply.
- **Answer with an RPC error, `SYSTEM_ERR` or `PROC_UNAVAIL`.** Clients take
  it as a failure of the call.
- **Stop admission when `Serve`'s context is done.** It would make shutdown
  begin twice, by context and after a failed `Serve` by hand, and change
  `Serve`'s contract.
- **Hold every reply until the final commit has succeeded.** It closes #83's
  gap during shutdown only, makes every call in the drain wait up to 60 s
  more, and decides #83's question, which the owner left to its own ADR.
- **An unbounded drain.** One call stuck in a store call would hold the
  process until it is killed, skipping the final commit.
- **A `-shutdown-drain` flag.** The owner chose a constant.
- **Keep the committer's own final `Sync`.** Two final commits, one of which
  the exit cuts; `OneFinalCommit` removes it.
- **Fire `mountClose` after `Close` releases `FS.commitMu`.** A `Sync` queued
  on the lock would commit between the two, after the final commit.
- **A lingering close** (Assumption 11).

## Consequences

- A clean shutdown answers no call whose change the final commit does not
  hold, executes no record read after it began, fails no call it lets
  answer, and makes no commit after the final one; the model shows each,
  and §10's tests sample them.
- Shutdown can take up to 70 s, where it took up to 60 s.
- A call that outlives the bound, or arrives during shutdown, is resent by
  the client after the restart.
- A `sunrpc.Server` whose `Serve` context is cancelled keeps serving the
  connections it has until `Shutdown` is called.
- #114's last item is done: the mount mode, root-pointer knowledge and the
  lifecycle all run on `internal/fsm` tables.

## What this does not decide

- **#83**, a namespace change answered before a commit holds it, outside
  shutdown. Its ADR states that gap in NfsDurability's terms: ADR 0042, §5.
- **#44** and the rest of NfsDurability: the write verifier, and `UNSTABLE`
  writes against `COMMIT`.
- **A failed final commit** still loses what was answered before it, and
  makes `run` exit with status 1 (ADR 0016 §3).
- **A manual check on macOS before the first release.** macOS's client code
  is no longer in the xnu source that was read (*Sources*), so that it
  resends a call whose connection the server closed is unverified. The
  release plan's pre-release checklist gains it, after #82 merges and before
  the release is tagged: mount, write in a loop, send `SIGTERM`, restart
  strata, and confirm that the client resumes and the file holds every
  write. It blocks neither this ADR nor its PR.
- **Idle timeouts and a bound on connections** (ADR 0016's follow-up).
  ADR 0056 decides them.
- **A second signal**, which stays caught until the final commit is done
  (ADR 0016 §2), so only `SIGKILL` cuts the drain short.
- **A duplicate request cache that survives a restart** (ADR 0002).

## Sources

Fetched on 2026-12-06, while the spec was written, through a tool that
summarises what it fetches and reads a page 100,000 characters at a time;
each was read in its first 100,000 characters only. Quotations are as the
tool returned them, some in pieces.

- **RFC 1813**, <https://www.rfc-editor.org/rfc/rfc1813.txt>: §1.6, "With
  stateless servers, a client need only retry a request until the server
  responds;" "the client does not even need to know that the server has
  crashed.", and its list of synchronous procedures, "WRITE (with stable
  flag set to FILE_SYNC), CREATE," "MKDIR, SYMLINK, MKNOD, REMOVE, RMDIR,
  RENAME, LINK, and COMMIT."; §2.6, of `NFS3ERR_JUKEBOX`, "The server
  initiated the request, but was not able to complete it in a timely
  fashion." "The client should wait and then try the request with a new RPC
  transaction ID." (§1, Assumption 7, *Alternatives considered*)
- **RFC 5531**, <https://www.rfc-editor.org/rfc/rfc5531.txt>: §5, "It is
  important to point out that RPC does not try to implement any" "kind of
  reliability", and over a reliable transport, "but if it receives no reply
  message, it cannot assume that the remote procedure was not executed."
  (§1)
- **nfs(5)**, <https://man7.org/linux/man-pages/man5/nfs.5.html>: "If no
  option is specified (or if the hard option is specified), NFS requests
  are retried indefinitely." (§1)
- **Linux `fs/nfs/nfs3proc.c`**,
  <https://github.com/torvalds/linux/blob/master/fs/nfs/nfs3proc.c>:
  `nfs3_rpc_wrapper` loops `res = rpc_call_sync(clnt, msg, flags);` while
  `res == -EJUKEBOX`, sleeping `NFS_JUKEBOX_RETRY_TIME`, and
  `nfs3_async_handle_jukebox` calls `rpc_restart_call(task);` and
  `rpc_delay(task, NFS_JUKEBOX_RETRY_TIME);`. The constant's value was not
  in what was read. (*Alternatives considered*)
- **systemd-system.conf(5)**,
  <https://www.freedesktop.org/software/systemd/man/latest/systemd-system.conf.html>:
  "DefaultTimeoutStartSec= and DefaultTimeoutStopSec= default to 90 s in the
  system manager and 90 s in the user manager." (§2, Assumption 2)
- **Go `net`**, <https://pkg.go.dev/net>: `Conn.SetReadDeadline`, "sets the
  deadline for future Read calls" "and any currently-blocked Read call.";
  `Conn.Close`, "Any blocked Read or Write operations will be unblocked and
  return errors." (§2, §4)
- **xnu `bsd/nfs/nfs_socket.c`**,
  <https://github.com/apple-oss-distributions/xnu/blob/main/bsd/nfs/nfs_socket.c>:
  what was read held only server code, under `CONFIG_NFS_SERVER`, and no
  client retry logic. (*What this does not decide*)
