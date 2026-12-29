# Vocabulary

This file holds the one set of names that the Go state machines, the policies
and the TLA+ specifications in [`docs/tla/`](tla/README.md) share, so that a
state in a log line, a row of `docs/tla/trace.tsv` and a step of a
counterexample read the same.
[ADR 0013 §5](adr/0013-data-integrity-protocols-are-specified-in-tla.md)
decides that it exists and sets its rules, which are restated below; where the
two disagree, the ADR wins and the disagreement is a bug in one of them. A
later ADR that adds a machine adds its names here. A rename changes this file,
the specs and the Go names in one PR.

Every entry has a status (ADR 0013 §5):

- **exists**: its Go name is in the code now, or, for a `Fixes` member, the fix
  it names is. Every entry marked exists was confirmed in the code at
  `043927f`, or at the later commit its section or its entry names.
- **reserved**, with the ADR named: it is not in the code, and that ADR
  introduces it. A name only the specs use, with no Go name, such as an
  action, a ghost, a property or a string a variable holds, is reserved by
  ADR 0013, which introduces it, unless its entry names another ADR.

A status given to a group, a list or a section holds for every entry in it.
The lifecycle ADR is ADR 0033, for #82; its Go names exist as of `eaad27e`,
coder's commit for it, and `docs/tla/NfsDurability.tla` uses them (V1, V5).
The load-race ADR is ADR 0020, and the ADR for #5 is ADR 0022. The operators
of the standard modules, listed at the end, are not entries: they are the
names rule 1 rules out.

## Rules

1. A bare name is UpperCamel ASCII letters and digits starting with a letter;
   never a Go keyword or predeclared identifier, a TLA+ reserved word, or an
   operator of `Naturals`, `FiniteSets`, `Sequences` or `TLC`.
2. Go constants are the machine's lowerCamel prefix plus the bare name;
   `String()` returns the bare name, so log from/to/event values are the
   spec's names.
3. TLA+ holds a machine's state as the string of its bare name, in a variable
   named after the Go field that holds it; actions and modelled events are
   operators with the bare name. A machine is a set of states with Go
   constants under rule 2. Any other variable is named as this file gives,
   with the Go symbol it traces to, if any.
4. A Go predicate a spec uses keeps its name with the first letter
   upper-cased.
5. States may repeat across machines; events and actions are unique within a
   module. An action that is the occurrence of an event shares the event's
   name and is one operator: `SwapOK` below is both (ADR 0013, Assumption 14).
6. `Fixes` members follow rule 1 and say what the fix does; the ADR or commit
   goes in the config comment.
7. For actions the Go column is indicative; `trace.tsv` is authoritative once
   it exists.

**Why rule 3 covers only machine states.** The machines are V1, V2 and V5's
server and connection, whose states have Go constants. Rule 3 was narrowed to
them, rather than kept for every variable with a list of exceptions. A
machine's state is what a log line carries (rule 2), and the rule exists so
that it reads the same there. No other variable, a bool such as `FS.dirty`, a
lock, a function's locals, the bucket's objects or a ghost, appears in a log
as a state, and the tables below give the Go symbol each one traces to. Kept
for every variable, the rule would have needed ten of V3's and V4's variables
as exceptions, about half of those that trace to Go, and more as specs add
variables (ADR 0013, Assumption 13). So `pruning[m]`'s three strings, which
refine the bool `FS.pruning`, are no machine's states, and its row records
them.

## Go machines

Every Go machine is an `internal/fsm` table (ADR 0014 §2, §3), named after the
field that holds its state, as rule 3 names its TLA+ variable. That name is
the `machine` value in log lines (ADR 0014 §9).

## V1. Mount mode

Go types `mountMode` and `mountEvent`, in `internal/blobfs/mode.go`. Table
`mountModes`, named `"mode"`, which is the `machine` value in log lines and
the `Machine` of an `fsm.IllegalError`. Field `FS.mode`, an
`*fsm.Atomic[mountMode, mountEvent]`, read without a lock, which ADR 0014
§7's conversion put in place of `FS.readOnly` and `FS.diverged`. TLA+
`mode[m]`.

| Name | Kind | Go | TLA+ | Meaning | Status |
|---|---|---|---|---|---|
| `Writable` | state | `mountWritable` | `"Writable"` | accepts changes | exists, with ADR 0014 §7's conversion (the note below) |
| `ReadOnly` | state | `mountReadOnly` | `"ReadOnly"` | `Config.ReadOnly`; no edge leaves it | exists, with ADR 0014 §7's conversion (the note below) |
| `Diverged` | state | `mountDiverged` | `"Diverged"` | lost a swap; terminal | exists, with ADR 0014 §7's conversion (the note below) |
| `Closed` | state | `mountClosed` | `"Closed"` | final commit done: the mount takes no change and makes no commit after it. In NfsDurability, which has one mount, the variable is `mode`. `mutable()` answers `vfs.ErrJukebox` (ADR 0033 §5) | exists, as of `eaad27e` |
| `Diverge` | event | `mountDiverge` | `Diverge(m)` | `Writable` to `Diverged` | exists, with ADR 0014 §7's conversion (the note below) |
| `Close` | event | `mountClose` | `Close(m)`; in NfsDurability `Close`, which `FinalCommit` conjoins with `CloseAfterFinal` | `Writable`, `ReadOnly` and `Diverged` to `Closed`, fired by `FS.Close` (ADR 0033 §5); NfsDurability models one, `Writable` to `Closed` | exists, as of `eaad27e` |
| `Mutable` | predicate | `(*FS).mutable` | `Mutable(m)` | nil exactly when `Writable` | exists, `internal/blobfs/fs.go` |
| `Halted` | state | `mountHalted` | `"Halted"` | strata does not trust the root that it was about to store. It takes no more changes, and reads go on. Only format 3 has it | exists since 2026-12-28, `internal/point/mode.go` |
| `Fault` | event | `mountFault` | `Fault` | `Writable` to `Halted`. Only format 3 has it | exists since 2026-12-28, `internal/point/mode.go` |

**The mount mode of format 3** is a machine of its own, in `internal/point/mode.go` (ADR 0068 §10).
It is in the code since 2026-12-28, with part P6c of ADR 0068 §16. Its Go types, its constants, its
table `mountModes` and the name `"mode"` are those above. Its field is `Points.mode`. It has the
states of the table above, `Halted` included, and these edges:

| From | To | When | Event |
|---|---|---|---|
| `Writable` | `Diverged` | `internal/volume` returns `ErrDiverged` | `Diverge` |
| `Writable` | `Halted` | a consistency point meets a fault of strata, or `Swap` returns `ErrNoEpoch` (ADR 0068 §5) | `Fault` |
| `Writable`, `ReadOnly`, `Diverged`, `Halted` | `Closed` | the mount ends | `Close` |

The event of the second edge cannot be `Halt`. The server of V5 has that event, and
`NfsDurability.tla` holds both machines (rule 5).

The Go symbols in the table above are those of `internal/blobfs`, which has no `Halted`. In
`Diverged` and in `Halted`, format 3 answers a new change with `vfs.ErrROFS`. `internal/blobfs`
answers `vfs.ErrStale` in `Diverged` (ADR 0068 §9).

Before the conversion, at `043927f`, the mode was `FS.readOnly` and
`FS.diverged`, and `commitLocked` set `FS.diverged` on any
`store.ErrPrecondition`, a read-only mount's included; the module held that
as `"Diverged"` either way, so its `Diverge(m)` could leave `ReadOnly`, which
this table does not allow. The conversion settled it as the table has it:
`Diverge(m)` moves only a `"Writable"` mount and leaves any other mode as it
is, since `mountModes` has that one edge and Go's `Fire` refuses the rest
(the module's R11 and its `Revised` line of 2026-10-27). Only a read-only
mount without `store.ReadOnly` beneath it could reach the case, so only a
configuration without `ReadOnlyFence` does. The four entries marked exists
were confirmed against ADR 0014 §7 as revised on 2026-10-27, which the
conversion's PR implements, and in the code at `faeba5b`:
`internal/blobfs/mode.go` declares `mountWritable`, `mountReadOnly`,
`mountDiverged` and `mountDiverge`, whose `String` values are `"Writable"`,
`"ReadOnly"`, `"Diverged"` and `"Diverge"`, and the table `mountModes` with
its one edge, and `internal/blobfs/fs.go` holds `FS.mode` (ADR 0014,
Assumption 41).

## V2. Root-pointer knowledge

Go types `rootState` and `rootEvent`, in `internal/blobfs/rootknowledge.go`.
Table `rootStates`, named `"rootKnowledge"`, which is the `machine` value in
log lines and the `Machine` of an `fsm.IllegalError`. Field
`FS.rootKnowledge`, an `*fsm.Machine[rootState, rootEvent]` under `FS.mu`,
with `FS.rootSnapshot` and `FS.doubtKey` beside it (V3). TLA+
`rootKnowledge[m]`. All exist as of `71fee34`, coder's commit for ADR 0022
(the note below); they were reserved, ADR 0022, until it was on the branch
(ADR 0022 Assumption 20). ADR 0022 §2 widened two meanings this section held
before it, marked below; the names stand.

| Name | Kind | Go | TLA+ | Meaning | Status |
|---|---|---|---|---|---|
| `Known` | state | `rootKnown` | `"Known"` | `FS.rootETag` is the current ETag of the root pointer that names `FS.rootSnapshot` (`""` = no root) | exists, as of `71fee34` (the note below) |
| `InDoubt` | state | `rootInDoubt` | `"InDoubt"` | a write of the root pointer left its outcome, or the root pointer's ETag, unknown; `FS.doubtKey` names the attempt. Widened by ADR 0022 §2 from "a swap's outcome is unknown", so that a reply with no ETag (#103) is in doubt too | exists, as of `71fee34` (the note below) |
| `SwapOK` | event | `rootSwapOK` | `SwapOK(m)`, and `FallbackHead(m)` | `Known` to `Known`: a write's reply gave the root pointer's ETag | exists, as of `71fee34` (the note below) |
| `SwapUnknown` | event | `rootSwapUnknown` | `SwapUnknown(m, k)` | `Known` to `InDoubt`: a write's reply did not establish the root pointer's ETag, after `SwapReplyLost`, `SwapFailed`, `SwapConflict`, `SwapNoETag`, the fallback's `Put` failing, or ADR 0021's reclaim not positively showing another root. Revised by ADR 0022 §2 from "after `SwapReplyLost` or `SwapFailed`": a 412 leaves the root in doubt too | exists, as of `71fee34` (the note below) |
| `ProbeOurs` | event | `rootProbeOurs` | `ProbeOurs(m)` | `InDoubt` to `Known`: the read showed the root pointer naming this mount's attempt; adopt it, with the read's ETag | exists, as of `71fee34` (the note below) |
| `ProbeUnchanged` | event | `rootProbeUnchanged` | `ProbeUnchanged(m)` | `InDoubt` to `Known`: the read showed the root pointer naming the key the namespace descends from; take the read's ETag and proceed | exists, as of `71fee34` (the note below) |
| `ProbeTheirs` | action | none | `ProbeTheirs(m)` | the read showed another writer's root pointer, or none: fires `mountDiverge` (V1), and stays `InDoubt` | exists, as of `71fee34` (the note below) |
| `ProbeFailed` | action | none | `ProbeFailed(m)` | the read failed, gave no ETag where one was needed, or gave a body the mount does not understand: nothing fires, and the root stays in doubt | exists, as of `71fee34` (the note below) |

The eight entries marked exists were confirmed, by reading, in the code at
`71fee34`, coder's commit for ADR 0022 (ADR 0022, Assumption 20):
`internal/blobfs/rootknowledge.go` declares `rootKnown`, `rootInDoubt`,
`rootSwapOK`, `rootSwapUnknown`, `rootProbeOurs` and `rootProbeUnchanged`,
whose `String` values are `"Known"`, `"InDoubt"`, `"SwapOK"`,
`"SwapUnknown"`, `"ProbeOurs"` and `"ProbeUnchanged"`, and the table
`rootStates` with its four edges; `internal/blobfs/fs.go` holds
`FS.rootKnowledge`, `FS.rootSnapshot` and `FS.doubtKey`, and `New` makes the
machine at `rootKnown`; and `internal/blobfs/commit.go` holds
`(*FS).resolveRoot`, whose `probeTheirs` branch fires `mountDiverge` (V1) and
whose `probeFailed` branch fires nothing, which are the two actions with no
event. The Go constants `probeTheirs` and `probeFailed` of `probeVerdict`
name the verdicts those branches take (ADR 0022 §3), and are no events.

## V3. Commit protocol

`docs/tla/CommitProtocol.tla`, checked against `5ec6b73`, coder's commit for
ADR 0060, for eight rows of `trace.tsv`: the ones that name `seal`,
`encodeSealed` and `initEmpty`, and the five that name `syncCommit`; against
`56f0079`, coder's commit for
ADR 0053 and ADR 0054, for eighteen rows of `trace.tsv`: the eleven that name
`S3.GetWithETag`, `S3.Put` and `S3.PutIfMatch`, and the seven that name
`errorFor`, whose rows rest on `S3.do`, which that commit changed and no row
names; against `976540b`, the commit for
ADR 0051, for thirty-five rows of `trace.tsv`: the thirty-three that name a
function that commit changed or adds, `loadOrInit`, `decodeSnapshot`,
`decodeSnapshotWithin`, `commitSealed`, `resolveRoot`, `prunable` and
`Local.GetWithETag`, and the two that name `pruneSnapshots`, whose rows rest
on `S3.List`, which that commit changed and no row names;
against `b9a0685`, the commit for ADR 0046, for the three rows of `trace.tsv`
that name the functions that commit took out of `loadOrInit`,
`decodeRootPointer`, `checkSnapshotKey` and `checkSnapshotBytes`; against
`7e1f2b9`, coder's commit for ADR 0038, for the four rows of `trace.tsv` that
name `classifyRoot`, which that commit changed;
against `eaad27e`, coder's commit for ADR 0033, for every
other row of `trace.tsv` that names a function that commit changed or adds, `Sync`, `syncFirstPass`, `syncCommit`,
`Close` and `mutable`, and every other row whose locks name `Close`; against
`0863080` for the six rows that name `putChunk`, which ADR 0040 changed
(`c471ff6`), `SetAttr`, `bufferWrite` and `truncate`, which ADR 0041 changed
(`a78089a`), `createEntry`, which ADR 0041 and ADR 0047 (`854ca07`) changed,
and `Rename`, which ADR 0047 changed; the rest were read against `4bc9378`,
coder's commit for ADR 0032's second check of a write's permission (ADR 0060 §7; ADR 0053 §7; ADR 0054 §8; ADR 0051 §8; ADR 0050 §7; ADR 0046 §7; ADR 0039 §7; ADR 0038 §11; ADR 0037 §6; ADR 0033, its `Revised` line; ADR 0023 Assumption 23; ADR 0024 §5,
Assumption 29; ADR 0014 Assumption 49; ADR 0026 §9, Assumption 25; ADR 0027 §11,
Assumption 25; ADR 0028 §9, Assumption 19; ADR 0029 §10, Assumption 24;
ADR 0030 §10, Assumption 14; ADR 0031 §10, Assumption 19; ADR 0032 §9,
Assumption 16). Since ADR 0033, `syncFirstPass`, `syncCommit` and `Close`,
in `internal/blobfs/commit.go`, are Go sites too. Its
Go sites exist: `Sync`, `loadOrInit`, `decodeRootPointer`,
`checkSnapshotKey`, `checkSnapshotBytes`, `initEmpty`, `decodeSnapshot`,
`decodeSnapshotWithin`, `classifyRoot`, `resolveRoot`, `fallbackAllowed`, `schedulePrune` and
`pruneSnapshots` in `internal/blobfs/commit.go`; `New`,
`mutable`, `SetAttr`, `createEntry`, `unlink`, `Rename`, `bufferWrite`,
`truncate`, `flushAll`, `settleAll`, `flushOpen` and `putChunk` in
`internal/blobfs/fs.go`; `ReadOnly.Put` and `ReadOnly.PutIfMatch` in
`internal/store/store.go`; `S3.Put`, `S3.PutIfMatch`, `S3.GetWithETag` and
`errorFor` in `internal/store/s3.go`; and `Local.PutIfMatch` and
`Local.GetWithETag` in `internal/store/local.go`. `commitLocked`, a site
until ADR 0023, is since that ADR the three functions `seal`,
`commitSealed` and `applyLocked` in `internal/blobfs/commit.go`, and
`markDirty` in `internal/blobfs/fs.go` is the one site that sets `FS.dirty`;
the four exist as of `d0fdcdf`, coder's commit for ADR 0023, having been
reserved, ADR 0023, until it was on the branch (ADR 0023 Assumption 23), as
do the members `UnlockedCommit` and `ClearIfUnchanged` and the variable
`changedSinceSeal[m]`, which traces to `FS.changes`. The ghost
`uncommitted[m]`, the definition `InFlight` and the property
`DirtyUntilCommitted`, which only the spec uses, stay reserved, ADR 0023, as
`Below` is by ADR 0019 (ADR 0023 §10). The four Go names were confirmed, by
reading, in the code at `d0fdcdf`: `internal/blobfs/commit.go` declares
`sealedCommit`, `(*FS).seal`, `(*FS).commitSealed` and `(*FS).applyLocked`,
and `internal/blobfs/fs.go` declares `(*FS).markDirty`, `FS.commitMu` and
`FS.changes`, with `markDirty` the one non-test site that writes `FS.dirty`
true and the one that advances `FS.changes`. Since ADR 0060, `(*FS).encodeSealed`
in `internal/blobfs/commit.go` is a Go site of `PutSnapshot` too, as of
`5ec6b73`: it encodes the copy that `seal` takes, draws the nonce and builds
the key.
`docs/tla/trace.tsv` gives each action's symbols. Of the entries ADR 0019
added, `PruneBelowCurrent`, `Prunable`, and `prunable` in V7 exist, as of
`cc38ca6`, `prunable` in `internal/blobfs/commit.go`; `Below`, which only the
spec uses, is reserved by that ADR. ADR 0020 added no entry: `AtomicLoad`,
which it lands, was reserved here already and exists as of `c5068a0`;
`GetWithETag`, the `store.Store` method that `GetRoot` traces to, is a Go
symbol `trace.tsv` names, not an entry. ADR 0021 added `FallbackOptIn` and
`FallbackAllowed`: `FallbackAllowed` exists as of `85dbfcf`, and
`FallbackOptIn`, whose refusal branch includes the reclaim ADR 0021's revisions
added, with its guard, as of `8415f61`; the Go names behind them,
`Config.AllowUnconditionalRoot`, `FS.allowUnconditionalRoot` and
`(*FS).fallbackAllowed`, are what `FallbackAllowed` traces to. ADR 0022 added
`RootProbe`, the actions `SwapNoETag`, `ProbeOurs`, `ProbeUnchanged`,
`ProbeTheirs` and `ProbeFailed`, the operators `SwapUnknown` and
`Unresolved`, the variables `doubtKey[m]` and `rootSnapshot[m]`, the `pc`
string `"Probe"`, the faults `"ProbeFailed"` and `"SwapNoETag"`, and
`ClassifyRoot` (V7). Those that trace to Go exist as of `71fee34`, coder's
commit for that ADR, having been reserved, ADR 0022, until it was on the
branch (ADR 0022 Assumption 20): `RootProbe`, whose rule `commitLocked` and
`(*FS).resolveRoot` carry; `SwapUnknown`, `commitLocked`'s `Fire` of
`rootSwapUnknown`; the two variables, `FS.doubtKey` and `FS.rootSnapshot`;
and `ClassifyRoot`, `classifyRoot`. The five actions have their Go sites,
which `trace.tsv` gives, as every action here does, and their names stay the
spec's, as the table below says. `Unresolved`, the `pc` string `"Probe"` and
the two faults, which only the spec uses, stay reserved, ADR 0022, as `Below`
is by ADR 0019. ADR 0039 added `InitOnlyEmpty`, the action `RefuseNonEmpty`,
the definition `BucketEmpty`, the property `LostSnapshotsKept` and `Start`'s
value `"Lost"`. `InitOnlyEmpty` exists as of `b4e9846`, coder's commit for
that ADR, having been reserved, ADR 0039, until it was on the branch:
`loadOrInit`'s writable not-found branch makes one `List(ctx, "", "", 1)`,
calls `initEmpty` only when it returns no object, and otherwise returns an
error wrapping `ErrBucketNotEmpty` or the `List`'s error, as was confirmed
by reading `internal/blobfs/commit.go` at that commit. `RefuseNonEmpty` has
its Go site there, which `trace.tsv` gives, and its name stays the spec's,
as every action's does. `BucketEmpty`, which stands for that `List`
returning nothing but has no Go name, `LostSnapshotsKept` and `"Lost"`,
which only the spec uses, stay reserved, ADR 0039.

ADR 0046 §7 takes three functions out of `loadOrInit`, and `trace.tsv` names them.
`decodeRootPointer` and `checkSnapshotKey` belong to `GetRoot`, and
`checkSnapshotBytes` to `GetSnapshot`. The three exist as of `b9a0685`, the commit
for that ADR, in `internal/blobfs/commit.go`.

**Actions.** All reserved, ADR 0013: an action's name is the spec's, whatever
Go performs it. The Go column is indicative, and `trace.tsv` is authoritative
(rule 7).

| Action | Go | Meaning |
|---|---|---|
| `Init` | `New` | the initial state. `New` makes `FS.mode` at `InitialMode(m)`, `ReadOnly` from `Config.ReadOnly` and `Writable` otherwise (ADR 0014 §7), puts a read-only mount's store behind `store.ReadOnly`, and sets `FS.allowUnconditionalRoot` from `Config.AllowUnconditionalRoot`, which `FallbackAllowed` stands for (ADR 0021 §4). With `Start` `"Empty"` every mount is at `loadOrInit`'s first read; with `"Loaded"` every mount has loaded a filesystem at epoch 1; with `"Lost"` the bucket holds that filesystem's snapshot and no root pointer, and every mount is at `loadOrInit`'s first read |
| `GetRoot` | `loadOrInit`'s read of the root pointer: `GetWithETag(rootKey)` with `AtomicLoad`, `Get(rootKey)` without it; then `decodeRootPointer` and `checkSnapshotKey` | reads the root pointer. With `AtomicLoad` the body and its ETag come from one response, and the ETag becomes `rootETag[m]` here (ADR 0020 §2, §4); without it the ETag waits for `HeadRoot` |
| `HeadRoot` | `loadOrInit`'s `Head(rootKey)`, without `AtomicLoad` only | the load-race window (#89), which `AtomicLoad` closes (ADR 0020): with the member the action is never enabled, and no Go symbol performs it, so `trace.tsv` has no row for it |
| `GetSnapshot` | `loadOrInit`'s `Get` of the snapshot the root names, and `checkSnapshotBytes`, which calls `decodeSnapshot` | a missing snapshot makes `New` fail, and `pc[m]` becomes `"Failed"` |
| `RefuseEmpty` | `loadOrInit`'s read-only branch | a read-only mount refuses a bucket with no root (ADR 0011 §2) |
| `RefuseNonEmpty` | `loadOrInit`'s writable not-found branch, when its `List(ctx, "", "", 1)` returns an object | with `InitOnlyEmpty`, a writable mount refuses a bucket with no root that holds any object, writing nothing, and `pc[m]` becomes `"Failed"` (ADR 0039 §1; the module's R17). The name is ADR 0039's; its Go site is in the code as of `b4e9846` |
| `InitEmpty` | `initEmpty`; and since ADR 0039 `loadOrInit`'s writable not-found branch, when its `List` returns nothing | then `PutSnapshot` and an If-None-Match swap. With `InitOnlyEmpty` only where `BucketEmpty` holds (ADR 0039 §1) |
| `Mutate` | any namespace-changing `vfs.FS` method, and since ADR 0023 `markDirty`, the one site that sets `FS.dirty` and advances `FS.changes`; since ADR 0038 also `loadOrInit`'s call of it on a writable mount's load of a format-1 root pointer (ADR 0038 §4) | guarded by `Mutable`. With `UnlockedCommit` it is also enabled while a commit is in flight (`InFlight`), and then records `changedSinceSeal[m]` (ADR 0023 §3) |
| `StrayDirty` | none | a path that dirties a read-only mount: ADR 0011 §7's seam, through which a test sets `FS.dirty` on a read-only FS. No path does so at `043927f` |
| `Flush` | `Sync`'s `flushAll` and `settleAll`; `flushOpen`; `putChunk` | a step of its own only without `ChunksFirst`; with it, part of `PutSnapshot` |
| `PutSnapshot` | the seal and the snapshot `Put`: `commitLocked`'s before ADR 0023, and since it `seal`'s encode under `FS.mu` and `commitSealed`'s `Put` holding no lock; since ADR 0060 `seal`'s copy of the namespace under `FS.mu`, `encodeSealed`'s encode of that copy holding no `FS.mu`, and `commitSealed`'s `Put` (the module's R15) | refused by `store.ReadOnly` when the mount is fenced; otherwise it reaches the bucket, and is applied, not applied (`"PutFailed"`), or applied with an error returned (`"SnapshotReplyLost"`). Every branch resets `changedSinceSeal[m]` |
| `SwapOK` | the commit's `PutIfMatch`, then its success path: `commitLocked`'s before ADR 0023, and since it `commitSealed`'s swap holding no lock and `applyLocked` in the hold after it | applied, and the reply carries the ETag; also V2's `SwapOK` event, `Known` to `Known` |
| `SwapReplyLost` | the same | applied, and an error is returned. With `RootProbe` the root is in doubt (`SwapUnknown`, through `Unresolved`); without it `commitLocked` keeps its old `rootETag` |
| `SwapFailed` | the same | not applied, and an error is returned; the mount cannot tell it from a lost reply, so with `RootProbe` the root is in doubt too (`Unresolved`) |
| `SwapNoETag` | the same | applied, and the reply carries no ETag (#103). With `RootProbe` the root is in doubt (`SwapUnknown`); without it `commitLocked` stores the empty ETag, and its next swap is `If-None-Match` and conflicts (ADR 0022 §4) |
| `SwapConflict` | the same | `store.ErrPrecondition`, a 412 or a 409. With `RootProbe` it leaves the root in doubt (`SwapUnknown`), and `Diverge` is `ProbeTheirs`'s; without it it fires `Diverge` (V1), which moves only a `"Writable"` mount (the module's R11) |
| `SwapUnknown` | the commit's `Fire` of `rootSwapUnknown`: `commitLocked`'s before ADR 0023, `commitSealed`'s since, in a hold of `FS.mu` of its own | V2's event, an operator the swap outcomes above conjoin through `Unresolved`, not a step of its own: the mount's knowledge of the root pointer is in doubt, `doubtKey[m]` records the attempt, and the probe's read is due (`pc` `"Probe"`) (ADR 0022 §2, §4) |
| `SwapUnsupported` | the same, and `fallbackAllowed` | `store.ErrUnsupported`. Unless `FallbackAllowed`, `commitLocked` reclaims the attempt's snapshot, which no root pointer names, once a read of the root pointer has confirmed that, and returns an error (ADR 0021 §2; the module's R12). Otherwise `FallbackPut` follows, which `store.ReadOnly` refuses when the mount is fenced, and which otherwise is applied, not applied (`"PutFailed"`), or applied with an error returned (`"FallbackReplyLost"`); with `RootProbe` either failure leaves the root in doubt (`Unresolved`) |
| `FallbackPut` | the commit's unconditional root `Put` after it: `commitLocked`'s before ADR 0023, `commitSealed`'s since | merged with `SwapUnsupported`: an operator of that action's fallback branches, taken only where `FallbackAllowed` (ADR 0021 §4), not a step of its own |
| `FallbackHead` | the `Head` after `FallbackPut` | only where `FallbackAllowed`; also V2's `SwapOK` event |
| `ProbeOurs` | `resolveRoot` and `classifyRoot`, through `commitLocked`'s call before ADR 0023 and since it through `commitSealed`'s at the failure site, with `applyLocked` after it, and `Sync`'s at the top of a commit; `S3.GetWithETag`; `Local.GetWithETag` | one read of the root pointer, which names the attempt in doubt: adopt it. At `pc` `"Probe"` it is `Committed`, the success path whole; at `"Ready"` it adopts only (ADR 0022 §3, §4; the module's J20). Since ADR 0023 the read is made holding no lock and the verdict applied in a hold of its own (the module's R16) |
| `ProbeUnchanged` | the same, and `errorFor`, whose not-found decides it when the mount descends from no root (ADR 0022 §3, rule 1) | the read shows the root pointer naming `rootSnapshot[m]`: take its ETag; at `"Probe"` the commit fails, with no retry in line |
| `ProbeTheirs` | the same, and `errorFor`, whose not-found decides it when the root pointer the mount descends from is gone (ADR 0022 §3, rule 2) | the read shows neither: `Diverge` (V1), and the machine stays `"InDoubt"` |
| `ProbeFailed` | the same, and `errorFor` | the read fails, or returns a body the mount does not understand: nothing moves but, at `"Probe"`, the commit failing |
| `StartPrune` | `schedulePrune`'s guard, and its setting of `FS.pruning` | an operator that `SwapOK` and `FallbackHead` conjoin, since it runs in the same hold of `FS.mu`; not a step of its own. The pass is begun for the key the commit swapped the root pointer to (ADR 0019 §2) |
| `PruneList` | `pruneSnapshots`' `List` loop, then `prunable` | with `PruneBelowCurrent`, what the pass deletes is `Prunable` (ADR 0019 §2) |
| `PruneDelete` | `pruneSnapshots`' `Delete` loop | one `Delete` per step, in ascending key order |
| `PruneEnd` | the final hold of `FS.mu` in `schedulePrune`'s goroutine, which clears `FS.pruning` | |
| `Crash` | none; the restart is `New` | process death, or any exit skipping the final commit. The mount's memory and its prune goroutine are lost, and it restarts at `GetRoot` |

**Variables.** Named as rule 3 says: `mode[m]` and `rootKnowledge[m]` hold
machine states, and the rest are named here. CommitProtocol models
`rootKnowledge[m]` since ADR 0022, with `doubtKey[m]` and `rootSnapshot[m]`
beside it.

| Variable | Go | Meaning | Status |
|---|---|---|---|
| `bucketRoot` | the object at `rootKey` | `[key, etag, writer]`: `rootPointer.Snapshot`, its ETag, `rootPointer.Writer` | exists |
| `snapshots` | the objects under `snapshotPrefix` | a function from the keys present to sets of commit ids: a key's set stands for that snapshot's `snapshot.Inodes`, as the commits it includes | exists |
| `chunks` | the objects under `chunkPrefix` | a set of commit ids: a commit is in it once its chunk is stored | exists |
| `pc[m]` | none | where `New`, `loadOrInit` or a commit, `Sync`'s top, `seal` and `commitSealed` since ADR 0023 and `commitLocked` before it, has got to, as one of the strings below | reserved, ADR 0013 |
| `mode[m]` | `FS.mode` (V1) | the mode's state, as `FS.mode.State()` gives it. Before ADR 0014 §7's conversion, at `043927f`, it stood for `FS.readOnly` and `FS.diverged`: `"Diverged"` while `FS.diverged` was set, `"ReadOnly"` while only `FS.readOnly` was, and `"Writable"` otherwise (V1's note) | exists, with ADR 0014 §7's conversion (V1's note) |
| `rootKnowledge[m]` | `FS.rootKnowledge` (V2) | the machine's state, as `FS.rootKnowledge.State()` gives it | exists, as of `71fee34` |
| `doubtKey[m]` | `FS.doubtKey` | the snapshot key of the attempt whose write of the root pointer left the root in doubt; `NoKey` while `"Known"` | exists, as of `71fee34` |
| `rootSnapshot[m]` | `FS.rootSnapshot` | the snapshot key the root pointer named when `rootETag[m]` was last set, by a load, a commit's success or a probe; `NoKey` = no root. The probe's verdict compares against it (ADR 0022 §3) | exists, as of `71fee34` |
| `changedSinceSeal[m]` | `FS.changes`, compared with the copy `seal` took: `FS.changes != s.changes` | whether a change was made since the seal of the commit in flight; `FALSE` from each seal until a `Mutate` in flight. With `ClearIfUnchanged`, `Committed` sets `nsDirty[m]` to it (ADR 0023 §3; the module's J23) | exists, as of `d0fdcdf` |
| `uncommitted[m]` | none: a ghost | the mount holds a change that no acknowledged commit includes: set by `Mutate`, set to `changedSinceSeal[m]` by `Committed`, cleared by `Crash`. `DirtyUntilCommitted` compares it with `nsDirty[m]` (ADR 0023 §10; the module's J22) | reserved, ADR 0023 |
| `rootETag[m]` | `FS.rootETag` | | exists |
| `epoch[m]` | `FS.epoch` | | exists |
| `nsDirty[m]` | `FS.dirty` | | exists |
| `attempt[m]` | `sealedCommit.key`, which `seal` picks and `commitSealed` reads as `s.key`, since ADR 0023, and which `encodeSealed` picks since ADR 0060; `commitLocked`'s `key` before it | the key of the commit attempt in progress, from its first write that takes effect until the attempt ends; `NoKey` otherwise | exists |
| `rpSnapshot[m]` | `loadOrInit`'s `rp.Snapshot` | the snapshot key the root pointer named when `GetRoot` read it, until `GetSnapshot`; `NoKey` otherwise | exists |
| `base[m]` | `FS.inodes` | the set of commit ids the namespace in memory includes | exists |
| `pruning[m]` | `FS.pruning` | in {`"Idle"`, `"Listing"`, `"Deleting"`}, which refine the bool: `FS.pruning` is true unless `"Idle"`. The three strings are reserved, ADR 0013 | exists |
| `pruneCurrent[m]` | `schedulePrune`'s and `pruneSnapshots`' `current` | the snapshot key the pass's commit swapped the root pointer to, or `NoKey` while no pass has begun since `New` (ADR 0019 §2). At `13aebc4` Go's `current` is that key's epoch, which is all the pass then uses | exists |
| `pruneDoomed[m]` | `pruneSnapshots`' `doomed` | the keys the pass has still to delete. With `PruneBelowCurrent` it is `Prunable`, which `prunable` computes; without it, `doomed` less the keys of the current epoch, which Go at `13aebc4` skips in its `Delete` loop and the spec at `PruneList` | exists |
| `acked` | none: a ghost | the commits whose `commitSealed` returned nil (`commitLocked`'s before ADR 0023), from `Sync` or from `initEmpty` | reserved, ADR 0013 |
| `used` | none: a ghost | the snapshot keys named by a snapshot `Put` or a write of the root pointer that took effect. A fresh key is one not in it, which is how the spec takes the nonce never to repeat (ADR 0013 §4) | reserved, ADR 0013 |
| `overtaken[m]` | none: a ghost | another mount has written the root pointer since this mount last set `rootETag[m]` | reserved, ADR 0013 |
| `roWrites` | none: a ghost | the read-only mounts from which a `Put`, `PutIfMatch` or `Delete` call has reached the bucket, whether or not it changed an object; a call `store.ReadOnly` refuses reaches nothing | reserved, ADR 0013 |
| `crashes` | none | how many `Crash` steps have been taken, at most `MaxCrashes` | reserved, ADR 0013 |

**`pc[m]`'s strings.** All reserved, ADR 0013. Like `pruning[m]`'s, they are no
machine's states (rule 3).

| String | Meaning |
|---|---|
| `"GetRoot"`, `"HeadRoot"`, `"GetSnapshot"` | the read of `loadOrInit` that the action of that name makes is due; `"HeadRoot"` is reached only without `AtomicLoad` (ADR 0020 §4) |
| `"Ready"` | loaded, with no commit in progress; `NextStep(m)` says whether one is due |
| `"PutSnapshot"` | a commit's snapshot `Put` is due: `initEmpty`'s first, or without `ChunksFirst` any commit's, after its swap |
| `"Swap"` | a commit's swap is due, after its snapshot `Put`, or without `ChunksFirst` as `initEmpty`'s first call. `SwapOK`, `SwapReplyLost`, `SwapFailed`, `SwapNoETag`, `SwapConflict` or `SwapUnsupported` takes it |
| `"Probe"` | the probe's read of the root pointer is due, straight after a write of it that left the root in doubt (`SwapUnknown`); one of `ProbeOurs`, `ProbeUnchanged`, `ProbeTheirs` or `ProbeFailed` takes it. At `"Ready"` with the root in doubt, `NextStep(m)` gives `"Probe"` too, before any snapshot `Put` (ADR 0022 §3); reserved, ADR 0022 |
| `"FallbackHead"` | the `Head` after the fallback's `Put` is due; reached only where `FallbackAllowed` (ADR 0021 §4) |
| `"Flush"` | without `ChunksFirst`, a commit's flush is due, after its swap and its snapshot `Put` |
| `"Failed"` | `New` returned an error; only `Crash` leaves it |

**Constants.** Every configuration assigns all ten (`docs/tla/README.md`).

| Constant | Values | Go | Meaning | Status |
|---|---|---|---|---|
| `Mounts` | a set of strings, not including `""` | `FS.writerID`, which `rootPointer.Writer` records | the mount processes | exists |
| `ReadOnlyMounts` | a subset of `Mounts` | `Config.ReadOnly` | the mounts that have it set | exists |
| `Fixes` | a subset of the `Fixes` members below | none | the fixes a configuration includes (ADR 0013 §7) | reserved, ADR 0013 |
| `Capability` | `"Conditional"`, `"Unconditional"` or `"Flaky"` | none | what the backend does with a conditional write (below) | reserved, ADR 0013 |
| `Faults` | a subset of `"SwapReplyLost"`, `"SwapFailed"`, `"SwapConflict409"`, `"SwapNoETag"`, `"PutFailed"`, `"SnapshotReplyLost"`, `"FallbackReplyLost"` and `"ProbeFailed"` | none | the failure outcomes the bucket may give (below) | reserved, ADR 0013; `"SwapNoETag"` and `"ProbeFailed"`, ADR 0022 |
| `Start` | `"Empty"`, `"Loaded"` or `"Lost"` | none | the bucket as a behaviour begins (below) | reserved, ADR 0013; `"Lost"`, ADR 0039 |
| `Retention` | a natural number | `FS.retention` | how many snapshots a prune pass keeps; 0 turns pruning off | exists |
| `MaxEpoch` | a positive natural number | none | a bound: the highest epoch a commit may reach | reserved, ADR 0013 |
| `Nonces` | a non-empty set of positive natural numbers | none | a bound: the nonces a snapshot key may carry, standing for the six random bytes `encodeSealed` puts in a key (`seal` from ADR 0023 to ADR 0060, `commitLocked` before); nonce 0 means none | reserved, ADR 0013 |
| `MaxCrashes` | a natural number | none | a bound on how many `Crash` steps a behaviour takes | reserved, ADR 0013 |

- **`Capability`.** `"Conditional"` and `"Unconditional"` are `commitSealed`'s
  two branches (`commitLocked`'s before ADR 0023), the swap and what follows
  `store.ErrUnsupported`: the
  fallback where `FallbackAllowed`, and otherwise the refusal ADR 0021 adds.
  `"Conditional"` honours every conditional write, and `"Unconditional"`
  answers every one 501. `"Flaky"` honours them, but may answer any one of
  them 501.
- **`Faults`' values.** All reserved, ADR 0013.
  - `"SwapReplyLost"`: a swap is applied, and an error is returned, from a
    transport error or a 5xx other than 501. It enables the action of the
    same name.
  - `"SwapFailed"`: a swap is not applied, and an error that is not typed is
    returned. It enables the action of the same name.
  - `"SwapConflict409"`: a swap is not applied, and a 409 is returned while
    its condition holds, which `errorFor` maps to `store.ErrPrecondition`, so
    that `SwapConflict` may then fire.
  - `"PutFailed"`: a snapshot `Put`, with the chunk uploads folded before it,
    or the fallback's root `Put`, is not applied.
  - `"SnapshotReplyLost"`: a snapshot `Put` is applied, with the chunk
    uploads folded before it, and an error is returned: an attempt took
    effect, but its reply was lost, or `S3.do`'s later attempts failed, or
    the context ended. Only `S3.Put` gives it.
  - `"FallbackReplyLost"`: the fallback's root `Put` is applied, and an error
    is returned, in the same ways, so `commitLocked` keeps its old
    `rootETag`, or, with `RootProbe`, leaves the root in doubt.
  - `"SwapNoETag"`: a swap is applied, and a 200 is returned whose `ETag`
    header is missing, so `S3.PutIfMatch` returns `""` (#103). Reserved,
    ADR 0022.
  - `"ProbeFailed"`: the probe's `GetWithETag` of the root pointer fails, or
    returns a body the mount does not understand, so the root stays in doubt
    (ADR 0022 §3). Reserved, ADR 0022.
- **`Start`'s values.** `"Empty"` and `"Loaded"` reserved, ADR 0013;
  `"Lost"` reserved, ADR 0039. `"Empty"`: an empty bucket, with every mount
  at `loadOrInit`'s first read. `"Loaded"`: a filesystem at epoch 1, written
  outside the model, which every mount has loaded. `"Lost"`: that
  filesystem's snapshot, `LoadedKey`, and no root pointer, #79's bucket, with
  every mount at `loadOrInit`'s first read (the module's J25).

**Definitions.** The module's other definitions. All reserved, ADR 0013, but
`Mutable`, `Prunable`, `FallbackAllowed`, `Diverge` (V1) and `SwapUnknown`
(V2), which exist, `Below`, which ADR 0019 reserves, `Unresolved`, which
ADR 0022 reserves, `InFlight`, which ADR 0023 reserves, and `BucketEmpty`,
which ADR 0039 reserves.

| Definition | Meaning |
|---|---|
| `AllFixes`, `AllFaults` | the eleven `Fixes` members, and the eight `Faults` values |
| `Writers` | `Mounts` and `""`, a writer outside the model |
| `Keys` | the snapshot keys, `snapshots/<epoch>-<nonce>-<sha256>.json.gz` since ADR 0038 and `snapshots/<epoch>-<nonce>.json.gz` before it, as records `[epoch, nonce]` whose nonce is in `Nonces` or is 0. The record still identifies a key and gives its order: the digest follows the nonce and is a function of the snapshot's bytes (ADR 0038 §1, §11) |
| `NoKey` | no key: epoch 0, nonce 0 |
| `CommitIds` | the commits, as records `[writer, epoch]`: the changes one mount committed at one epoch |
| `ETagOf(k, w)` | the ETag that a write by `w` of a root pointer naming `k` gives it |
| `NoETag` | no ETag, as `""` is in `FS.rootETag` |
| `ETags` | every ETag, `NoETag` included |
| `LoadedKey`, `LoadedCommit` | the key and the commit of the filesystem at epoch 1 that `Start` `"Loaded"` begins with, and whose snapshot `"Lost"` begins with |
| `BucketEmpty` | the bucket holds no object the model tracks: no root pointer, no snapshot and no chunk. With `InitOnlyEmpty`, what `loadOrInit`'s `List(ctx, "", "", 1)` shows when it returns nothing (ADR 0039 §1; the module's R17, J26), which Go has as of `b4e9846` under no name of its own; reserved, ADR 0039 |
| `InitialMode(m)` | the mode `New` gives a mount: `"ReadOnly"` or `"Writable"` |
| `KeyLess(a, b)` | the order of snapshot keys, by epoch and then by nonce, in which `pruneSnapshots` sorts them |
| `Kept(L)` | the keys of `L` that a prune pass keeps: the `Retention` that sort last |
| `Least(S)` | the lowest key of `S`: the next one a prune pass deletes |
| `Below(L, k)` | the keys of `L` that sort below `k`; reserved, ADR 0019 |
| `Prunable(L, k)` | the keys a prune pass begun for `k` may delete, with `PruneBelowCurrent`: `Below(L, k)` less the `Retention` newest of them. Go `prunable`, under rule 4 (V7); exists |
| `Mutable(m)` | V1 |
| `Fenced(m)` | `m` is read-only and `ReadOnlyFence` is in `Fixes`: `store.ReadOnly` refuses `m`'s writes |
| `FallbackAllowed` | the unconditional fallback follows a swap the store answered 501: `FallbackOptIn` is not in `Fixes`, which reads as a build without ADR 0021's fix or as mounts whose operator set `Config.AllowUnconditionalRoot`, which behave alike (the module's J17). Go `(*FS).fallbackAllowed`, under rule 4 (V7); exists, as of `85dbfcf` |
| `CommitIdOf(m, k)` | the commit that `m` makes at `k`'s epoch |
| `FreshKeys(m)` | the keys a new attempt by `m` may write: at the next epoch, with a nonce no write has named (`Nonce`), or with nonce 0 |
| `KeyFor(m)` | the key of `m`'s attempt: `attempt[m]`, or else a fresh one |
| `FirstStep` | a commit's first call: `"PutSnapshot"`, or without `ChunksFirst` `"Swap"` |
| `InFlight(m)` | a commit of `m` is sealed and not yet ended: `ChunksFirst` is in `Fixes` and `pc[m]` is `"Swap"`, `"Probe"` or `"FallbackHead"`; where `Mutate` is enabled with `UnlockedCommit` (ADR 0023 §10; the module's J23); reserved, ADR 0023 |
| `NextStep(m)` | the commit step due at `m`, or `"None"`. At `"Ready"` it is a commit's first call when `nsDirty[m]` is set, as `Sync` requires, and `m` has not diverged, as `Sync` requires at the top of a commit (`commitLocked` before ADR 0023); or `"Probe"` instead when the root is in doubt, since `Sync` reads the root pointer before it writes anything then (ADR 0022 §3; ADR 0023 §2) |
| `SwapCondition(m, k)` | whether the bucket would apply `m`'s swap to the root pointer naming `k`: If-None-Match for an empty `rootETag`, which is unconditional without `IfNoneMatchInit`, and If-Match otherwise |
| `WriteCall(m)` | a `Put`, `PutIfMatch` or `Delete` call of `m`'s reaches the bucket: a read-only `m` joins `roWrites` |
| `WriteRoot(m, k)` | `m` writes the root pointer, naming `k` |
| `CommitFails(m, k)` | the commit returns an error, from `commitSealed` or from `Sync`'s top since ADR 0023 and from `commitLocked` before it: back to `"Ready"`, or to `"Failed"` for `initEmpty`'s commit |
| `SwapUnknown(m, k)` | V2's event: `rootKnowledge[m]` becomes `"InDoubt"`, `doubtKey[m]` becomes `k`, and the probe's read is due (`pc` `"Probe"`). Go `(*FS).commitSealed`'s `Fire` of `rootSwapUnknown` since ADR 0023, `(*FS).commitLocked`'s before it; exists, as of `71fee34` |
| `Unresolved(m, k)` | what a write of the root pointer whose reply did not establish its ETag does: `SwapUnknown(m, k)` with `RootProbe`, and `CommitFails(m, k)` with `rootETag[m]` kept without it, as `commitLocked` does at `edcfc15`; reserved, ADR 0022 |
| `FlushEffect(m, k)` | the chunk of `m`'s commit at `k`'s epoch is stored; an epoch-1 commit has none |
| `SnapshotEffect(m, k)` | `m`'s snapshot `Put` of `k` takes effect, and with `ChunksFirst` the chunk uploads folded before it too |
| `Diverge(m)` | V1's event: the `Fire` of `mountDiverge` on `FS.mode`, which makes a `"Writable"` mount's `mode[m]` `"Diverged"` and leaves any other mode as it is (the module's R11). With `RootProbe` it is `ProbeTheirs`'s, made by `resolveRoot` (ADR 0022 §2); without it `SwapConflict` conjoins it, as `commitLocked`'s `store.ErrPrecondition` case fired it at `edcfc15`. Before the conversion, at `043927f`, it was `commitLocked`'s `diverged.Store(true)`, which made a read-only mount's `"Diverged"` too (V1's note) |
| `Committed(m, k, et)` | the commit's success path, `commitLocked`'s before ADR 0023 and `applyLocked`'s since, with the root pointer's new ETag `et`; since ADR 0022 it also records `k` as `rootSnapshot[m]`; with `ClearIfUnchanged` it clears `nsDirty[m]` only if nothing changed since the seal, and either way sets `uncommitted[m]` to `changedSinceSeal[m]` (ADR 0023 §3, §10) |
| `BucketVars`, `MountVars`, `PruneVars`, `GhostVars`, `Vars` | the variables, in groups, for `UNCHANGED` and for `Spec` |
| `Next`, `Spec` | the next-state relation, and the specification, `Init /\ [][Next]_Vars` |
| `PassApartFromOwnCommits` | a state constraint, which only `CommitProtocol_PruneTwoWriters` sets: while a mount's prune pass runs, the mount completes no commit, and the pass has not deleted the snapshot of an attempt the mount has still to swap. TLC takes no step from a state that breaks it. `CommitProtocol_PruneOverlapTwoWriters` is the same configuration without it |

**Properties.** All reserved, ADR 0013: `TypeOK`, `RootSnapshotExists`,
`NoLostAck`, `ChunksBeforeRoot`, `ReadOnlyNeverWrites`, `NoSelfDivergence`;
and `DirtyUntilCommitted`, reserved, ADR 0023: a mount that holds a change
no acknowledged commit includes has `nsDirty[m]` set (ADR 0023 §10); and
`LostSnapshotsKept`, reserved, ADR 0039: with `Start` `"Lost"`, `LoadedKey`
is never deleted (ADR 0039 §5).

**Fixes.** Later ones are named by each fix's ADR.

| Member | What the fix does | Status |
|---|---|---|
| `IfNoneMatchInit` | `initEmpty` commits with an empty `rootETag`, so its swap is If-None-Match and two first mounts cannot both create a filesystem | exists |
| `Nonce` | `encodeSealed` (`seal` from ADR 0023 to ADR 0060, `commitLocked` before) puts six random bytes in every snapshot key, so two writers committing one epoch cannot overwrite each other's snapshot | exists |
| `ChunksFirst` | `Sync` stores every chunk before the snapshot that names it, and the snapshot before the swap | exists |
| `ReadOnlyFence` | `New` puts a read-only mount's store behind `store.ReadOnly` (ADR 0011 §3) | exists |
| `PruneBelowCurrent` | a prune pass deletes only the snapshot keys that sort below the one its commit swapped the root pointer to, and keeps the `Retention` newest of them, so the snapshot the root pointer names is never deleted (ADR 0019 §1, §2) | exists |
| `AtomicLoad` | `loadOrInit` reads the root pointer's body and its ETag with one call, `store.Store.GetWithETag`, so the ETag its first commit swaps against is the ETag of the body it loaded, and a commit by another mount between a mount's reads is refused, not overwritten (ADR 0020 §1, §2) | exists, as of `c5068a0` |
| `FallbackOptIn` | `commitSealed` (`commitLocked` before ADR 0023), after `store.ErrUnsupported` from the swap, writes the root pointer unconditionally only on a mount whose operator set `Config.AllowUnconditionalRoot`, and otherwise fails the commit, writing nothing more and reclaiming the snapshot it uploaded, so one 501 never turns a conditional writer into an unconditional one (ADR 0021 §1, §2) | exists, as of `8415f61` |
| `RootProbe` | a write of the root pointer whose reply did not establish its ETag leaves the mount's knowledge of the root pointer in doubt, and the mount writes the root pointer no further until one read of it, `GetWithETag`, has shown it naming the attempt, which the mount adopts, the key its namespace descends from, whose ETag it takes, or another key, on which it diverges, naming the writer; so no swap's error alone is taken for a second writer (ADR 0022 §1 to §4) | exists, as of `71fee34` |
| `UnlockedCommit` | a commit seals the namespace under `FS.mu`, in `seal`, and makes every store call, the snapshot `Put`, the swap, the probe's read, the reclaim and the fallback, holding neither `FS.mu` nor the commit gate, in `commitSealed` and `resolveRoot`, applying the outcome in a later hold; `FS.commitMu` serialises commits; so a change can be made while a commit is in flight (ADR 0023 §1, §2, §4) | exists, as of `d0fdcdf` |
| `ClearIfUnchanged` | a commit's success clears `FS.dirty` only if nothing changed since the seal: `applyLocked` sets it to `FS.changes != s.changes`, so a change made during the flight is in the next commit; `markDirty` is the one site that advances `FS.changes` (ADR 0023 §3) | exists, as of `d0fdcdf` |
| `InitOnlyEmpty` | `loadOrInit`, on a writable mount that finds no root pointer, lists the bucket once, `List(ctx, "", "", 1)`, and calls `initEmpty` only if that returns no object; otherwise `New` fails, having written nothing, wrapping `ErrBucketNotEmpty` when the `List` returned an object (ADR 0039 §1, §2) | exists, as of `b4e9846` |

**Checked against rule 1.** Every name the CommitProtocol spec added here was
checked against rule 1 and against the operators listed at the end of this
file. The bare names are `Init`, `StrayDirty` and `PruneEnd`; the constants
from `Mounts` to `MaxCrashes`; the values `"SwapConflict409"`, `"PutFailed"`,
`"SnapshotReplyLost"`, `"FallbackReplyLost"`, `"Empty"` and `"Loaded"`;
`pc[m]`'s `"Ready"`, `"Swap"` and `"Failed"`; `NextStep`'s `"None"`; and the
definitions above, `WriteCall` and `SnapshotEffect` among them. Each is
UpperCamel ASCII letters and digits starting with a letter, and none equals an
operator of the four modules, a Go keyword or predeclared identifier, all of
which are lower case, or a TLA+ reserved word, all of which are upper case.
The new variables, `rpSnapshot`, `base`, `overtaken`, `roWrites` and
`crashes`, are lowerCamel like every variable here, and none is a reserved
word or an operator. `Diverge` is V1's, and was checked there. No name was
renamed. ADR 0019 added `PruneBelowCurrent`, `Below` and `Prunable`, each
UpperCamel ASCII letters, none equal to an operator above (`Below` and
`Prunable` are not among them), a Go keyword or predeclared identifier, or a
TLA+ reserved word; and the Go name `prunable`, lowerCamel, which is no Go
keyword or predeclared identifier either. ADR 0020 added no bare name;
`AtomicLoad` was checked when it was reserved. Its Go name `GetWithETag` is
an exported method of `store.Store`, UpperCamel, and no Go keyword or
predeclared identifier. ADR 0021 added `FallbackOptIn` and
`FallbackAllowed`, each UpperCamel ASCII letters, neither equal to an
operator above (`Head` is contained in neither), a Go keyword or
predeclared identifier, or a TLA+ reserved word; and the Go names
`AllowUnconditionalRoot`, `allowUnconditionalRoot` and `fallbackAllowed`,
none a Go keyword or predeclared identifier. ADR 0022 added the bare names
`RootProbe`, `SwapNoETag`, `SwapUnknown`, `Unresolved`, `ProbeOurs`,
`ProbeUnchanged`, `ProbeTheirs`, `ProbeFailed` and `ClassifyRoot`, the
values `"SwapNoETag"`, `"ProbeFailed"` and `pc[m]`'s `"Probe"`, and the
variables `doubtKey` and `rootSnapshot`: each bare name is UpperCamel ASCII
letters, none equals an operator above (`Any` is contained in none, and
`Head` in none), a Go keyword or predeclared identifier, or a TLA+ reserved
word; the variables are lowerCamel like every variable here. Its Go names,
`rootState`, `rootEvent`, `rootStates`, `rootKnown`, `rootInDoubt`,
`rootSwapOK`, `rootSwapUnknown`, `rootProbeOurs`, `rootProbeUnchanged`,
`rootKnowledge`, `rootSnapshot`, `doubtKey`, `probeVerdict`, `probeOurs`,
`probeUnchanged`, `probeTheirs`, `probeFailed`, `classifyRoot` and
`resolveRoot`, are lowerCamel and none is a Go keyword or predeclared
identifier. ADR 0023 added the bare names `UnlockedCommit`,
`ClearIfUnchanged`, `InFlight` and `DirtyUntilCommitted`, and the variables
`changedSinceSeal` and `uncommitted`: each bare name is UpperCamel ASCII
letters, none equals an operator above (none contains `Head`, `Any` or
`Print`), a Go keyword or predeclared identifier, or a TLA+ reserved word;
the variables are lowerCamel like every variable here. Its Go names, `seal`,
`commitSealed`, `applyLocked`, `markDirty`, `sealedCommit`, `changes` and
`commitMu`, are lowerCamel and none is a Go keyword or predeclared
identifier. ADR 0039 added the bare names `InitOnlyEmpty`, `RefuseNonEmpty`,
`BucketEmpty` and `LostSnapshotsKept`, and `Start`'s value `"Lost"`: each
bare name is UpperCamel ASCII letters, none equals an operator above (none
contains `Head`, `Any`, `Print`, `Len` or `Nat`), a Go keyword or
predeclared identifier, or a TLA+ reserved word. Its Go name,
`ErrBucketNotEmpty`, is UpperCamel, and no Go keyword or predeclared
identifier.

## V4. Sync and file data

`docs/tla/FileData.tla`; one file of one mount, with no prune goroutine and
no removal of the file (ADR 0013 §1); not Go machines. The Go column is
indicative (rule 7); every site is in `internal/blobfs/fs.go` but `Sync`,
`seal`, `commitSealed` and `applyLocked` (`commitLocked` before ADR 0023),
which are in `internal/blobfs/commit.go`.

**Actions.** All reserved, ADR 0013. ADR 0013 §4 says why `SyncCommit`,
`FlushBody` and `WriteBody` may each be one action.

| Action | Go | Meaning |
|---|---|---|
| `SyncList` | `flushAll`'s listing | |
| `FlushLock` | `flushOpen` taking the file's `openFile.mu` | |
| `FlushBody` | `flushOpen`'s work under it | one action (ADR 0013 §4); its outcomes are `FlushEarly`, `FlushOK` and `FlushFail` |
| `FlushEarly` | `flushOpen`'s early return | nothing to apply |
| `FlushOK` | `flushOpen` succeeding | |
| `FlushFail` | `flushOpen` failing in a fetch or an upload | |
| `SyncGateWait` | `Sync`'s `commitGate.Lock`, waiting | |
| `SyncGateTake` | `Sync`'s `commitGate.Lock`, held | |
| `SyncSettleList` | `settleAll`'s listing | |
| `SyncCommit` | `commitLocked` until ADR 0023; since it `seal`, `commitSealed` and `applyLocked` | one action (ADR 0013 §4); whether it stays one with the seal the only hold of `FS.mu` is that spec's PR's question (ADR 0023, *What this does not decide*) |
| `SyncRelease` | `Sync` releasing what it holds | |
| `WriteGetOpen` | `Write`'s `getOpen` | |
| `WriteLock` | `bufferWrite` taking `openFile.mu` | |
| `WriteBody` | `bufferWrite`'s work under it | one action (ADR 0013 §4) |
| `WriteCopyList` | `Write` copying the chunk list before it takes the lock | only without `ListUnderLock` |
| `TruncateGate` | `truncate`'s `commitGate.RLock` | |
| `TruncateGetOpen` | `truncate`'s `getOpen` | |
| `TruncateLock` | `truncate` taking `openFile.mu` | |
| `TruncateBody` | `truncate`'s change under `openFile.mu` and `FS.mu` | |
| `ReadStep1` | `Read`'s step 1 (ADR 0005 §2) | |
| `ReadLock` | `readBuffered` taking `openFile.mu` | |
| `ReadStep2` | `readBuffered`'s step 2 | |
| `ReadFetch` | `Read`'s step 3, its fetches | |
| `Crash` | none | |

**Variables.** None holds a machine's state, so all are named here (rule 3).

| Variable | Go | Status |
|---|---|---|
| `size`, `chunks` | `inode.Size`, `inode.Chunks` | exists |
| `open` | `FS.open` | exists |
| `dirty` | `openFile.dirty` | exists |
| `pendingTrim` | `openFile.pendingTrim` | exists |
| `unsettled` | `openFile.unsettled` | exists |
| `nsDirty` | `FS.dirty` | exists |
| `committed` | none | reserved, ADR 0013 |
| `gateR`, `gateW`, `gateQ` | `FS.commitGate`'s readers, writer and waiting writers | exists |
| `ofMu` | `openFile.mu` | exists |
| `pc` | none | reserved, ADR 0013 |
| `ideal`, `removed`, `removedCommitted`, `rHist`, `reply`, `leaked`, `refused` | none: ghosts | reserved, ADR 0013 |

**Properties.** All reserved, ADR 0013: `TypeOK`, `ViewIsIdeal`,
`NoCommitLeak`, `NoRefusedCommit`, `UnsettledIsMarked`, `GateExclusive`, `I1`,
`I2`, `I3`, `I4` (ADR 0006 §2's invariants), `ReadIsLinearizable`,
`SyncReturns`, `TruncReturns`.

**Fixes.**

| Member | Source | Status |
|---|---|---|
| `ReadOneView` | ADR 0005 | exists |
| `TrimHonoured` | ADR 0006 | exists |
| `TrimKeepsMinimum` | ADR 0006's smallest length | exists |
| `CommitGate` | ADR 0012 | exists |
| `StickyMark` | ADR 0012 Assumption 9 | exists |
| `ListUnderLock` | `5479fe2` | exists |

## V5. Lifecycle

`docs/tla/NfsDurability.tla`. Its first slice, shutdown (#82), was written
against `37be4f6`, the code before #82's fix, before the lifecycle ADR, as
ADR 0013 §8 has a change of behaviour go spec first, and was checked against
`eaad27e`, coder's commit for ADR 0033, the lifecycle ADR. Its second slice,
the synchronous procedures (#83), is ADR 0042's, and uses two names the
first does not: the property `SyncOpsDurable` and the member
`CommitBeforeReply`. The module is checked against `5ec6b73`, coder's commit
for ADR 0060, for the two rows of `trace.tsv` that name `syncCommit`, which that
commit changed; against `5a50d84`, coder's commit for ADR 0059, for the row of
`trace.tsv` that names `run`, which that commit changed; against `e94beb9`,
coder's commit for ADR 0058, for the six rows of `trace.tsv` that name
`Server.serveConn`; against `5967457`, coder's commit for ADR 0056, for the two
rows of `trace.tsv` that name `Server.admit`; against `b9a0685`, the commit for ADR 0046, for the five other rows of
`trace.tsv` that name functions of `cmd/strata/main.go`; against `0863080` for the rows that name `createEntry` and
`Rename`, which ADR 0047 changed; and against `a78089a` for the rest. Every entry
with a Go name, the two machines' states and events, their Go types, tables
and fields, and the six `Fixes` members of ADR 0033 exist, as of `eaad27e`,
where ADR 0033 §4 and §5 pin them; and `FreshVerifier` exists. Every name
only the spec uses is reserved by ADR 0013, but `CommitBeforeReply`, which
ADR 0042 reserves. Entries marked *later slice* are reserved for the slice
that follows, for #44, and neither slice here uses them. V5 named the
two machines' TLA+ variables `server` and `conn[c]` until the first slice,
which renamed them `serverState` and `connState[c]` so that each is named after
the Go field that will hold it (rule 3).

**Server machine.** Go: types `serverPhase` and `serverEvent`, table
`serverPhases`, named `"serverState"`, field `Server.serverState` in
`internal/sunrpc`, an `*fsm.Machine` that `Server.lifeMu` guards. TLA+
`serverState`.

| Name | Kind | Go | TLA+ | Meaning |
|---|---|---|---|---|
| `Serving` | state | `serverServing` | `"Serving"` | admits each record it reads |
| `Draining` | state | `serverDraining` | `"Draining"` | shutdown has begun: admits no record, and waits for the calls it admitted |
| `Stopped` | state | `serverStopped` | `"Stopped"` | the drain has ended, and every connection is closed |
| `StopDispatch` | event | `serverStopDispatch` | `StopDispatch` | `Serving` to `Draining`, on a signal or a failed `Serve` (ADR 0016 §2) |
| `Halt` | event | `serverHalt` | `Halt`, which `DrainCalls` and `DrainTimeout` conjoin | `Draining` to `Stopped` |

**Connection machine.** Go: types `connPhase` and `connEvent`, table
`connPhases`, named `"connState"`, field `rpcConn.connState`, an
`*fsm.Machine` that `rpcConn.writeMu` guards, in the `rpcConn` `serveConn`
keeps for each connection. TLA+ `connState[c]`.

| Name | Kind | Go | TLA+ | Meaning |
|---|---|---|---|---|
| `Open` | state | `connOpen` | `"Open"` | reading records |
| `Draining` | state | `connDraining` | `"Draining"` | reads no more, and answers the calls it admitted |
| `Closed` | state | `connClosed` | `"Closed"` | its socket is closed, and no reply is written to it |
| `StopRead` | event | `connStopRead` | `StopRead(c)`, and `Refuse(x)` | `Open` to `Draining` |
| `Hangup` | event | `connHangup` | `Hangup(c)`, and `DrainTimeout` with `CloseAtBound` | `Draining` to `Closed`, or at the drain's bound from either |

**The mount mode** adds `Closed` and `Close` (V1).

**Actions.** All reserved, ADR 0013. The Go column is indicative, and
records the code at `37be4f6`, before the fix; `trace.tsv` gives each
action's symbols as of `eaad27e`, among them `Server.Shutdown`,
`Server.admit`, `FS.Close`, `FS.syncCommit` and `stopServing` (rule 7).

| Action | Go at `37be4f6` | Meaning |
|---|---|---|
| `Init` | `run` | serving: every connection open, every call's record on it |
| `StopDispatch` | `run`'s select; `finalCommit`'s `endServing`; `Serve`'s close of the listener | shutdown begins; without `CallCtxAtBound` it cancels the calls' context |
| `Admit` | `serveConn`'s dispatch | a record read is executed; after shutdown began only without `StopAdmission` |
| `Refuse` | `serveConn`'s return on a done context | a record read after shutdown began is dropped, never executed or answered, and the connection stops reading |
| `StopRead` | none | with `StopAdmission`, a connection stops reading without a record |
| `Apply` | the changing `vfs.FS` methods' holds | a call's change enters memory |
| `OwnCommit` | `Commit`, `syncFileAndNamespace`, `Sync` | a sync call's own commit takes effect; with `CommitBeforeReply`, any call's |
| `OwnCommitFails` | the same | it fails, under a cancelled context or on a `Closed` mount |
| `Reply` | `serveConn`'s write under `writeMu` | a reply is written to a connection that is not `Closed` |
| `Hangup` | `serveConn`'s deferred `Close`, after its `Wait` | a connection that stopped reading closes once its calls are answered |
| `DrainCalls` | none | the drain ends: every connection is closed |
| `DrainTimeout` | none | the drain ends at its bound; with `CloseAtBound` it closes every connection |
| `Tick` | `committer`'s periodic `Sync` | a periodic commit |
| `CommitterStop` | `committer`'s return, after its own final `Sync` | the committer stops; without `OneFinalCommit` it commits first |
| `FinalCommit` | `finalCommit` | run's final commit; with `CloseAfterFinal` it closes the mount |
| `Exit` | `main` returning | the process ends |

*Later slice:* `Signal`, `AcceptFail`, which the first slice folds into
`StopDispatch`; `Crash`, which the second needs no action for, since
`committed` is what a crash leaves (the module's J14); `UnstableWrite`,
`FileSyncWrite`, `NfsCommit`, `NamespaceOp` and `SetAttrSize`, which both
slices fold into `Apply` and `OwnCommit` by how strata answers each (the
module's J2); and `ClientResend`.

**Variables.** `serverState` and `connState[c]` hold the machines' states
(rule 3), and `mode` V1's. The rest are named here.

| Variable | Go | Meaning |
|---|---|---|
| `committer` | none: Run's committer goroutine | `"Running"` or `"Stopped"`. A goroutine's life, which run waits for, and no machine's states, as `pruning[m]`'s strings are none (V3) |
| `callPc[x]` | none | where call `x` has got to, as one of the strings below |
| `ctxLive` | the context the calls run under, `serveCtx` at `37be4f6` | whether it is not cancelled |
| `mem` | `FS.inodes` and the open files' buffers | the calls whose change is in memory |
| `committed` | the snapshot the root pointer names | the calls whose change it holds |
| `lateAdmits` | none: a ghost | the calls admitted after shutdown began |
| `finalDone` | none: a ghost | the final commit has been made |
| `lateCommit` | none: a ghost | a commit took effect after the final one |
| `exited` | none | the process has exited |

*Later slice:* `verf`, `retained`, `released`, `ackedSync`.

**`callPc[x]`'s strings.** All reserved, ADR 0013; no machine's states
(rule 3): `"Sent"`, its record on its connection, not yet read; `"Running"`,
admitted; `"Applied"`, a sync call's change made, or with
`CommitBeforeReply` any call's, its own commit due;
`"Done"`, due to be answered with success; `"Failed"`, due to be answered
with an error shutdown caused; `"Answered"`; `"Errored"`; `"Dropped"`, read
and refused.

**Constants.** All reserved, ADR 0013. `Conns`, the connections, by name;
`CallsPerConn`, a bound on the calls each carries; `SyncSeqs`, which of each
connection's calls, by number, are sync calls; and `Fixes`.

**Definitions.** All reserved, ADR 0013: `Calls`, `ConnOf`, `IsSync`,
`CallPcs`, `InFlightPcs`, `Pending`, `AnsweredCalls`, `Dirty` (Go
`FS.dirty`: `mem # committed`), `AllFixes`, `LifeVars`, `CallVars`,
`GhostVars`, `Vars`, `Next` and `Spec`; and the events `Halt` (above) and
`Close` (V1), operators the actions conjoin.

**Properties.** `TypeOK`, and four for #82, all reserved, ADR 0013:
`ShutdownLosesNothing`, once the process has exited after its final commit,
every call answered with success is in the bucket; `NoLateDispatch`, no
record read after shutdown began was executed; `ShutdownFailsNoCall`, no call
was answered with an error shutdown caused; and `FinalIsLast`, no commit took
effect after the final one. And one for #83, reserved, ADR 0013, and defined
by ADR 0042 §5: `SyncOpsDurable`, in every state, every call answered with
success is in the bucket, so that a crash undoes none. Today's design
violates it. *Later slice:* `StableWritesDurable`.

**Fixes.**

| Member | What the fix does | Status |
|---|---|---|
| `FreshVerifier` | `New` fills `FS.writeVerf` from `crypto/rand` on every start (`docs/DESIGN.md` §9) | exists; later slice |
| `StopAdmission` | a record is admitted only while the server is `Serving`, decided in one hold of the lock `StopDispatch` holds; a refused one is never executed or answered, and shutdown ends every blocked read | exists, as of `eaad27e` |
| `CallCtxAtBound` | calls run under a context of their own, cancelled when the drain ends, not when shutdown begins | exists, as of `eaad27e` |
| `DrainFirst` | the final commit waits for the drain to end: every connection closed, or the bound | exists, as of `eaad27e` |
| `CloseAtBound` | at the drain's bound every connection is closed, so a call still running is never answered | exists, as of `eaad27e` |
| `OneFinalCommit` | Run's committer stops without a commit of its own, and the final commit waits until it has stopped | exists, as of `eaad27e` |
| `CloseAfterFinal` | the final commit and the mount mode's `Close` are made in one hold of `FS.commitMu`, and `Sync` refuses a `Closed` mount, so no commit follows the final one | exists, as of `eaad27e` |
| `CommitBeforeReply` | every call waits, between its change and its reply, for a commit that holds the change: the redesign's commit before the reply (ADR 0042 §4) | reserved, ADR 0042 |

**Checked against rule 1.** ADR 0042's slice added one bare name,
`CommitBeforeReply`: UpperCamel ASCII letters, equal to no operator of the
four modules, no Go keyword or predeclared identifier and no TLA+ reserved
word; `SyncOpsDurable` was reserved already, and passes the same test. The
bare names the first slice added are `Halt`,
`StopRead`, `Hangup`, `Admit`, `Refuse`, `Apply`, `OwnCommit`,
`OwnCommitFails`, `Reply`, `DrainTimeout`, `CommitterStop`,
`ShutdownFailsNoCall`, `NoLateDispatch`, `FinalIsLast`, the six members,
the constants `Conns`, `CallsPerConn` and `SyncSeqs`, and the definitions
above. Each is UpperCamel ASCII letters, none equals an operator of the
four modules (none is or contains `Head`, `Any` or `Print`), a Go keyword or
predeclared identifier, all of which are lower case, or a TLA+ reserved
word, all of which are upper case. The variables are lowerCamel. The Go
names, `serverPhase`, `serverEvent`, `serverPhases`, `serverState`,
`serverServing`, `serverDraining`, `serverStopped`, `serverStopDispatch`,
`serverHalt`, `connPhase`, `connEvent`, `connPhases`, `connState`,
`connOpen`, `connDraining`, `connClosed`, `connStopRead`, `connHangup`,
and ADR 0033's `rpcConn`, `lifeMu`, `writeMu`, `admit`, `stopServing` and
`drainTimeout`,
are lowerCamel and none is a Go keyword or predeclared identifier. Events
and actions are unique within the module: the connection's events are
`StopRead` and `Hangup`, so that neither is V1's `Close`, which the module
also has.

## V6. Write budget

`docs/tla/Budget.tla`; not a Go machine; ADR 0003 §4's wait, and ADR 0003
§2's five accounting sites with a file removed under them (ADR 0013 §1).

**Variables.** `charge`, `parked`, `draining`, `ended`, `failure`, `failedAt`,
the fields of `budget` in `internal/blobfs/budget.go`, which exist; and per
writer `start`, `await`'s local, which exists, and `pc` and `ret`, reserved,
ADR 0013. The accounting sites' variables, such as a file's `of.bytes` and
whether `FS.open` holds it, are named by the Budget spec's PR.

**Settle outcomes.** All reserved, ADR 0013, under the names ADR 0003 §4
gives them: `Succeeded`, `Failed`, `Abandoned`, `Panicked`, with the actions
`SettleSucceeded`, `SettleFailed`, `SettleAbandoned`, `SettlePanicked`.

**Drain events.** All reserved, ADR 0013: `DrainReturnsNil`,
`DrainReturnsError`, `DrainPanics`, `DrainGoexits`.

**Returns.** Reserved, ADR 0013: `ret[w]` in {`"Admitted"`, `"DrainError"`,
`"PanicError"`, `"CtxError"`}.

**Actions.** All reserved, ADR 0013: `Enter`, `Park`, `Wake`,
`BecomeDrainer`, `Release`, `Add`, `Cancel`. The accounting sites' actions
are named by the Budget spec's PR.

**Properties.** All reserved, ADR 0013: `AtMostOneDrain`, `NoStrandedDrain`,
`G1`, `G2`, `G3` (ADR 0003 §4's failure contract), `NoLostWakeup`; and ADR
0003 §2's two statements about the whole budget, `ChargeCoversBytes` (the
charge is never below the sum of every file's `of.bytes`, which is never
below zero) and `ChargeMatchesOpen` (with no accounting step in flight, the
charge equals that sum over the files `FS.open` holds; a site is in flight
from its first access to the charge or to `of.bytes` until its last, and a
`bufferWrite` from its charge, site 1, until its tail block, site 2, ends).

**Fixes.** Named by the Budget spec's PR; none yet.

## V7. Policies

- `Mutable`: V1; exists.
- `ReadOnlyNeverWrites`: an invariant (V3): no `Put`, `PutIfMatch` or
  `Delete` call of a read-only mount reaches the bucket, whether or not it
  would change anything (ADR 0011 §3, §4); reserved, ADR 0013. The fence,
  `store.ReadOnly`, exists (ADR 0011 §3).
- Exists, `internal/policy/policy.go`, added with ADR 0014:
  - `Permits` = `policy.Permits(c, o, want)`;
  - `UnixAllows(r)` = `policy.Unix().Check(r) == nil`;
  - `AccessBits` = `policy.AccessBits`;
  - `OpRead`, `OpWrite`, `OpTruncate`, `OpChmod`, `OpChown`, `OpChgrp`,
    `OpSetTimes`, `OpLookup`, `OpReadDir`, `OpAddEntry`, `OpRemoveEntry`,
    `OpRename`;
  - `PermExec`, `PermWrite`, `PermRead`.

  `UnixAllows` stands (ADR 0014 §10). Rule 4 gives the spec a Go predicate's
  own name. This predicate is `policy.Unix().Check(r) == nil`: the `Check`
  method that every `Policy` has, reached through a function that returns an
  interface. So the name rule 4 would give it, `Check`, would name every
  policy at once. Rule 4 is not changed for any other name.
- `OpExecute` = `policy.OpExecute`: the `Op` that `ACCESS` asks for
  `vfs.AccessExecute`, 13, after `OpRename`, which ADR 0027 §2 pins.
  Exists, in `internal/policy/policy.go`, as of `729360f`, coder's commit
  for ADR 0027; it was reserved here until that ADR's pass after the commit
  confirmed it in the code (ADR 0027 §11). Since that ADR `AccessBits` is
  `policy.AccessBits(p, c, o, want, mutable)`, which asks a policy the
  operations' own requests; the entry above gives no signature and stands.
  `Request`'s fields, that ADR's `Advisory` among them, are not entries
  (ADR 0026 §9).
- `OpOpenByCreate` = `policy.OpOpenByCreate`: the `Op` that a `Create`
  without `excl` asks about a file that it finds, 14, after `OpExecute`.
  Exists, in `internal/policy/policy.go`, since part K4 of the cutover
  (ADR 0077 §2).
- `EffectAuthorized`: an optional FileData invariant; reserved, ADR 0014. It
  says that every change a call makes to a file's bytes or size is one that
  `UnixAllows` allows, for that call's caller, against the file's attributes
  at the instant the change is made. Whether FileData states it, and how its
  configurations use it, is that spec's business. It failed under #101 (ADR
  0014 §10). Since ADR 0032 the code is meant to hold it: `Write` asks the
  policy again in `bufferWrite`'s hold of `FS.mu` for writing, which is the
  instant its change is made for every other call, and `truncate` in the
  hold that makes its change (ADR 0032 §2, §4, §9). No spec states it yet.
- Commit-protocol decisions, such as deleting a snapshot or writing the root
  unconditionally, are named by their ADRs, under rule 4.
- `Prunable` = `prunable(keys, current, keep)`, a plain function in
  `internal/blobfs/commit.go`: the one place that decides what a prune pass
  may delete (ADR 0019 §2). It is not a `policy.Policy`: no caller asks for a
  deletion, since a pass is a step the server takes on its own commit's
  success, which ADR 0018 §2 keeps outside the policy rule. Exists.
- `FallbackAllowed` = `(*FS).fallbackAllowed()`, a method in
  `internal/blobfs/commit.go` that returns the mount's
  `allowUnconditionalRoot`, set once by `New` from
  `Config.AllowUnconditionalRoot`: the one place that decides whether a
  swap the store answered 501 is followed by the unconditional write (ADR
  0021 §2). It is not a `policy.Policy`: no caller asks for the write, and
  the branch is a step the server takes on a store's answer, decided by the
  operator's configuration, which ADR 0018 §2 keeps outside the policy rule
  (ADR 0021 §5). Exists, as of `85dbfcf`.
- `ClassifyRoot` = `classifyRoot(raw, etag, err, rootSnapshot, doubtKey)`, a
  plain function in `internal/blobfs/commit.go`: the one place that decides
  what one read of the root pointer shows a mount whose knowledge of it is in
  doubt, by the key the body names (ADR 0022 §3). The spec states its four
  outcomes as the actions `ProbeOurs`, `ProbeUnchanged`, `ProbeTheirs` and
  `ProbeFailed` (V3) rather than as one predicate, so the name here is the
  function's under rule 4. It is not a `policy.Policy`: no caller asks for an
  adoption or a divergence, and it reads no caller; it is a step the server
  takes on a store's answer, which ADR 0018 §2 keeps outside the policy rule
  (ADR 0022 §6). Exists, as of `71fee34`.
- `MayChange` = `mayChange(mode, health)`, a plain function in
  `internal/point/gate.go`: the one place that decides whether a mount of
  format 3 takes a change now, from the mount mode (V1) and the store health
  (V17) and nothing else (ADR 0068 §10). Exemption E24 covers it. Exists since
  2026-12-28.

## V8. Chunk knowledge

Go types `chunkState` and `chunkEvent`, in
`internal/blobfs/chunkknowledge.go`. Table `chunkStates`, named
`"chunkKnowledge"`, which is the `machine` value in log lines and the
`Machine` of an `fsm.IllegalError`. Field `FS.chunkKnowledge`, a
`map[string]chunkState` under `FS.knownMu`, holding one state per chunk hash:
a keyed machine, each `Fire` made through `(*FS).fireChunk` (ADR 0040 §4). No
TLA+ spec models it (ADR 0013 §1; ADR 0040 §11). Every entry but `GetNotFound`
exists as of `f3d0791`, coder's commit for ADR 0040, having been reserved, ADR 0040, until
it was on the branch. Each was confirmed, by reading, in the code at that
commit: `internal/blobfs/chunkknowledge.go` declares the two types, the seven
constants with the `String` values the table gives, `chunkStates` with
`Name()` `"chunkKnowledge"` and the twelve edges of ADR 0040 §1, and
`(*FS).fireChunk` and `(*FS).chunkStateOf`; `internal/blobfs/fs.go` declares
`FS.knownMu` and `FS.chunkKnowledge`, and fires `chunkVerifyFailed` and
`chunkVerified` in `loadChunk` and `chunkHeadFound` and `chunkStored` in
`putChunk`. The event `GetNotFound` exists as of the change for ADR 0048 (#216),
which adds it with three edges, all to `Suspect`, so the table has fifteen.
`loadChunk` fires it. The meanings of `Known` and `Suspect` below are as that ADR
has them.

| Name | Kind | Go | TLA+ | Meaning | Status |
|---|---|---|---|---|---|
| `Unknown` | state | `chunkUnknown` | none | the mount holds no belief about the hash's object; a hash absent from the map | exists, as of `f3d0791` |
| `Known` | state | `chunkKnown` | none | the mount stored the chunk, verified a fetch of it, or a `Head` found it, and no fetch has failed verification or found no object since | exists, as of `f3d0791` |
| `Suspect` | state | `chunkSuspect` | none | a fetch failed verification or found no object on this mount, and no upload of it by this mount has succeeded since | exists, as of `f3d0791` |
| `Stored` | event | `chunkStored` | none | `putChunk`'s `Put` succeeded: every state to `Known` | exists, as of `f3d0791` |
| `Verified` | event | `chunkVerified` | none | a verified fetch matched: `Unknown` and `Known` to `Known`; `Suspect` stays | exists, as of `f3d0791` |
| `HeadFound` | event | `chunkHeadFound` | none | `putChunk`'s `Head` found an object: `Unknown` and `Known` to `Known`; `Suspect` stays | exists, as of `f3d0791` |
| `VerifyFailed` | event | `chunkVerifyFailed` | none | a verified fetch did not match: every state to `Suspect` | exists, as of `f3d0791` |
| `GetNotFound` | event | `chunkGetNotFound` | none | `loadChunk`'s `Get` answered `store.ErrNotFound`, with verification on or off: every state to `Suspect` | exists, as of the change for ADR 0048 (#216) |

## V9. Key life

Go types `keyState` and `keyEvent`, in `internal/seal/key.go`. Table
`keyStates`, named `"key"`, which is the `machine` value in log lines and the
`Machine` of an `fsm.IllegalError`. Field `key` of the state behind a
`seal.Key`, an `*fsm.Machine[keyState, keyEvent]` under the `sync.RWMutex`
beside it (ADR 0062 §10). `internal/seal` logs nothing, so `cmd/strata` logs a
failed `Destroy` (ADR 0062 §10). No TLA+ spec models it (ADR 0062 §15). Every
entry exists as of `b608ae7`, coder's commit for the key. Each was confirmed, by
reading, in the code at that commit: `internal/seal/key.go` declares the two
types, the three constants with the `String` values the table gives, `keyStates`
with the name `"key"` and its one edge, and the field `key` of `heldKey` beside
its `sync.RWMutex`, `mu`. `(*Key).Destroy` makes the one `Fire`. Nothing in
`cmd/strata` calls it at that commit.

| Name | Kind | Go | TLA+ | Meaning | Status |
|---|---|---|---|---|---|
| `Live` | state | `keyLive` | none | the `Key` holds the key file's bytes, and can be used | exists, as of `b608ae7` |
| `Spent` | state | `keySpent` | none | `Destroy` cleared the bytes: `NewKeyedConfig` and `UnlockKeyed` return `ErrKeySpent`; terminal | exists, as of `b608ae7` |
| `Destroy` | event | `keyDestroy` | none | `Live` to `Spent`, fired by `Key.Destroy`; no other edge | exists, as of `b608ae7` |

## V10. Block knowledge

Go types `blockState` and `blockEvent`, in `internal/block/knowledge.go`. Table
`blockStates`, named `"blockKnowledge"`, which is the `machine` value in log lines and
the `Machine` of an `fsm.IllegalError`. The type `knowledge` holds the states, under a
mutex of its own. It is a keyed machine: the key stands for the object key of a block, and
each `Fire` is made on a machine built for that event (ADR 0063 §7, §14). No TLA+ spec
models it (ADR 0063 §14). It is format 3's successor to V8, which stays until ADR 0069
removes the code that it names.

Every entry exists as of `e0a20d5`, coder's commit for PR P4 of ADR 0063 §16, having been
reserved, ADR 0063, until it was on the branch. Each was confirmed, by reading, in
`internal/block/knowledge.go`. That file declares the two types, the nine constants with the
`String` values that the table gives, `blockStates` with the 14 edges of ADR 0063 §7, and
`knowledge`. The `Layer` fires `Verified`, `VerifyFailed` and `GetNotFound` through it, in
`internal/block/fetch.go`, and `Stored` in `internal/block/store.go`. No command of strata
reaches the package yet, so no event fires in a running strata.

| Name | Kind | Go | TLA+ | Meaning | Status |
|---|---|---|---|---|---|
| `Unknown` | state | `blockUnknown` | none | the mount holds no belief about the object: the key has no entry, and no failure is unrecorded | exists, as of `e0a20d5` |
| `Known` | state | `blockKnown` | none | the mount stored the block, or fetched and verified it, and no fetch has failed verification or found no object since | exists, as of `e0a20d5` |
| `Suspect` | state | `blockSuspect` | none | a fetch failed verification or found no object, and no upload of it by this mount has succeeded since. Also every key that has no entry, once a failure had no room | exists, as of `e0a20d5` |
| `Stored` | event | `blockStored` | none | this mount's `PUT` succeeded: every state to `Known` | exists, as of `e0a20d5` |
| `Verified` | event | `blockVerified` | none | a fetch from the store passed every check: `Unknown` and `Known` to `Known`; `Suspect` stays | exists, as of `e0a20d5` |
| `VerifyFailed` | event | `blockVerifyFailed` | none | a fetch from the store found damage: every state to `Suspect`. From part C2a of ADR 0073 §18, also a body with a block version that strata does not know | exists, as of `e0a20d5`; the second cause is reserved, ADR 0073 |
| `GetNotFound` | event | `blockGetNotFound` | none | a fetch from the store found no object: every state to `Suspect` | exists, as of `e0a20d5` |
| `Forgotten` | event | `blockForgotten` | none | the bound or `Forget` removed the entry: `Known` to `Unknown`. Only the knowledge fires it | exists, as of `e0a20d5` |
| `Overflowed` | event | `blockOverflowed` | none | a key without an entry is looked at while a failure is unrecorded: `Unknown` to `Suspect`. Only the knowledge fires it | exists, as of `e0a20d5` |

**Checked against rule 1.** The two new bare names, `Forgotten` and `Overflowed`, are
UpperCamel ASCII letters. Neither equals an operator of the four modules, a Go keyword or
predeclared identifier, or a TLA+ reserved word. V8 has the others.

## V11. Flight phase

Go types `flightPhase` and `flightEvent`, in `internal/block/flight.go`. Table
`flightPhases`, named `"flightPhase"`, which is the `machine` value in log lines and the
`Machine` of an `fsm.IllegalError`. Field `flightPhase` of `flight`, an
`*fsm.Machine[flightPhase, flightEvent]`, one for each fetch and each upload, under the
mutex of the `scheduler` (ADR 0063 §9, §19). No TLA+ spec models it (ADR 0063 §14).

Every entry exists as of `86fc67c`, coder's commit for PR P5 of ADR 0063 §16, having been
reserved, ADR 0063, until it was on the branch. Each was confirmed, by reading, in
`internal/block/flight.go`. That file declares the two types, the eleven constants with the
`String` values that the table gives, `flightPhases` with the 12 edges of ADR 0063 §9,
`flight`, and the `pool` that makes every `Fire`. The `scheduler`, in
`internal/block/scheduler.go`, calls the pool under its mutex. No command of strata reaches the
package yet, so no event fires in a running strata.

| Name | Kind | Go | TLA+ | Meaning | Status |
|---|---|---|---|---|---|
| `QueuedPrefetch` | state | `flightQueuedPrefetch` | none | waits for a slot, and no demand has joined it | exists, as of `86fc67c` |
| `QueuedDemand` | state | `flightQueuedDemand` | none | waits for a slot, and demand started or joined it. An upload that waits is here | exists, as of `86fc67c` |
| `RunningPrefetch` | state | `flightRunningPrefetch` | none | its code runs, and it counts against prefetch's share | exists, as of `86fc67c` |
| `RunningDemand` | state | `flightRunningDemand` | none | its code runs, and demand started or joined it, also if that demand has left | exists, as of `86fc67c` |
| `LeavingPrefetch` | state | `flightLeavingPrefetch` | none | abandoned from `RunningPrefetch`: its code is cancelled and has not returned, and it still counts against the share | exists, as of `86fc67c` |
| `LeavingDemand` | state | `flightLeavingDemand` | none | abandoned from `RunningDemand`: its code is cancelled and has not returned | exists, as of `86fc67c` |
| `Done` | state | `flightDone` | none | holds no slot and no memory; terminal | exists, as of `86fc67c` |
| `Promote` | event | `flightPromote` | none | demand joined a prefetch: `QueuedPrefetch` to `QueuedDemand`, `RunningPrefetch` to `RunningDemand` | exists, as of `86fc67c` |
| `Admit` | event | `flightAdmit` | none | the flight got its slot and its memory: each `Queued` state to the `Running` one of its class | exists, as of `86fc67c` |
| `Abandon` | event | `flightAbandon` | none | nothing wants the flight any more: each `Queued` state to `Done`, each `Running` state to the `Leaving` one of its class | exists, as of `86fc67c` |
| `Settle` | event | `flightSettle` | none | its code has returned, or the upload released its slot: each `Running` and `Leaving` state to `Done` | exists, as of `86fc67c` |

## V12. Layer phase

Go types `layerPhase` and `layerEvent`, in `internal/block/scheduler.go`. Table
`layerPhases`, named `"layerPhase"`, which is the `machine` value in log lines and the
`Machine` of an `fsm.IllegalError`. Field `scheduler.layerPhase`, an
`*fsm.Atomic[layerPhase, layerEvent]`. Every `Fire` is made under the scheduler's mutex, and
a read needs no lock (ADR 0063 §12, §19). No TLA+ spec models it (ADR 0063 §14).

Every entry exists as of `86fc67c`, coder's commit for PR P5 of ADR 0063 §16, having been
reserved, ADR 0063, until it was on the branch. Each was confirmed, by reading, in
`internal/block/scheduler.go`. That file declares the two types, the five constants with the
`String` values that the table gives, `layerPhases` with the 6 edges of ADR 0063 §12, and
the `scheduler`, which makes every `Fire`. No command of strata reaches the package yet, so no
event fires in a running strata.

| Name | Kind | Go | TLA+ | Meaning | Status |
|---|---|---|---|---|---|
| `Serving` | state | `layerServing` | none | takes every call | exists, as of `86fc67c` |
| `Quiet` | state | `layerQuiet` | none | refuses prefetches, and takes fetches and stores | exists, as of `86fc67c` |
| `Closed` | state | `layerClosed` | none | refuses all three, and starts no flight; terminal | exists, as of `86fc67c` |
| `StopPrefetch` | event | `layerStopPrefetch` | none | `Serving` to `Quiet`; `Quiet` and `Closed` stay | exists, as of `86fc67c` |
| `Close` | event | `layerClose` | none | every state to `Closed` | exists, as of `86fc67c` |

**Checked against rule 1.** The new bare names of V11 and V12 are UpperCamel ASCII letters.
None equals an operator of the four modules, a Go keyword or predeclared identifier, or a
TLA+ reserved word. V5 has `Serving` and `Closed` as states of other machines, and V1 has
`Close` as an event of another. No TLA+ module holds two of these machines, so rule 5 holds.

## V13. Record life

The life of an inode record. Go types `State` and `recordEvent`, in `internal/inode`. Table
`recordStates`, named `"record"`, which is the `machine` value in log lines and the `Machine` of
an `fsm.IllegalError`. The state is what the bytes of the record say, and no field holds it. A
machine is built for each step (ADR 0065 §6). No TLA+ spec models it.

Every entry but `Newer` exists as of `9e51eec`, coder's commit for PR P1 of ADR 0065 §14, having
been reserved, ADR 0065, until it was on the branch. `Newer` came later, with part P1 of ADR 0067 §14.
Each was confirmed, by reading, in `internal/inode/life.go`. That file declares the two types, the
seven constants with the `String` values that the table gives, `recordStates` with the 3 edges of
ADR 0065 §6, and `Codec.step`, which makes every `Fire`. No command of strata reaches the package
yet, so no event fires in a running strata.

**No event is legal in `Damaged` or in `Newer`**, and none leads to them (ADR 0065 §6, ADR 0067
§3). The machine refuses each event there with an `fsm.IllegalError`. So no step changes or frees
such a record.

**A departure from rule 2.** The Go constants of the states are exported and have the prefix
`State`, and not a lowerCamel prefix. `Codec.Judge` returns a state to other packages, which must
be able to name it. The events are used only inside the package, and follow rule 2. `String()`
returns the bare name for both.

| Name | Kind | Go | TLA+ | Meaning | Status |
|---|---|---|---|---|---|
| `Free` | state | `StateFree` | none | the record is 256 zero bytes; its number can be given out once a stored point holds that | exists, as of `9e51eec` |
| `Used` | state | `StateUsed` | none | the record is that of an object, and passes every rule of ADR 0065 §2 | exists, as of `9e51eec` |
| `Damaged` | state | `StateDamaged` | none | the record is not zero, is of version 0 and breaks a rule of ADR 0065 §2; no edge leaves it | exists, as of `9e51eec` |
| `Newer` | state | `StateNewer` | none | the version of the record, the upper 4 bits of its byte 60, is not 0, so this release does not know it. That is not damage: the error is a `*VersionError`, which matches `seal.ErrNewer` and not `ErrDamaged`. No edge leaves it (ADR 0067 §3) | exists, with part P1 of ADR 0067 |
| `Allocate` | event | `recordAllocate` | none | a new object takes the number: `Free` to `Used` | exists, as of `9e51eec` |
| `Change` | event | `recordChange` | none | the record of an object changes: `Used` stays | exists, as of `9e51eec` |
| `Release` | event | `recordRelease` | none | the object is gone: `Used` to `Free` | exists, as of `9e51eec` |

**Checked against rule 1.** The bare names are UpperCamel ASCII letters. None equals an operator
of the four modules, a Go keyword or predeclared identifier, or a TLA+ reserved word. V6 has
`Release` as an action of its spec, which does not hold this machine.

## V14. Fsinfo knowledge

Whether a mount knows what `fsinfo` holds. Go types `fsinfoState` and `fsinfoEvent`, in
`internal/volume/knowledge.go`. Table `fsinfoStates`, named `"fsinfoKnowledge"`, which is the `machine`
value in log lines and the `Machine` of an `fsm.IllegalError`. Field `Volume.fsinfoKnowledge`, an
`*fsm.Machine[fsinfoState, fsinfoEvent]` under the mutex of the `Volume` (ADR 0067 §10). TLA+
`fsinfoKnowledge[m]`, in `FsinfoSwap.tla` (V15). It is format 3's successor to V2, which stays until ADR 0069
removes the code that it names.

Every entry exists as of `15606aa`, the commit of part P5b of ADR 0067 §14 on `main`, having been
reserved, ADR 0067, until then. Each was confirmed, by reading, in `internal/volume/knowledge.go`
at `2d29693`. That file declares the two types, the seven constants with the `String` values that
the table gives, `fsinfoStates` with the 5 edges of ADR 0067 §10, and `(*Volume).fire`, which makes
every `Fire`. Nothing imports the package yet, so nothing fires an event outside its tests.

| Name | Kind | Go | TLA+ | Meaning | Status |
|---|---|---|---|---|---|
| `Known` | state | `fsinfoKnown` | `"Known"` | the mount holds the `fsinfo` that is its base, and its ETag, as the last reply or read gave them | exists, as of `15606aa` |
| `InDoubt` | state | `fsinfoInDoubt` | `"InDoubt"` | a write left its outcome unknown, or a read did not show the base. No attempt is sent | exists, as of `15606aa` |
| `SwapOK` | event | `fsinfoSwapOK` | `SwapOK(m, raise)` | `Known` to `Known`: the reply of a write gave an ETag | exists, as of `15606aa` |
| `SwapUnknown` | event | `fsinfoSwapUnknown` | `SwapUnknown(m)` | `Known` to `InDoubt`: any other reply of a write, or an idle read with a verdict other than `Unchanged` | exists, as of `15606aa` |
| `ProbeOurs` | event | `fsinfoProbeOurs` | `ProbeOurs(m, i)` | `InDoubt` to `Known`: the read showed the open attempt | exists, as of `15606aa` |
| `ProbeUnchanged` | event | `fsinfoProbeUnchanged` | `ProbeUnchanged(m, i)` | `InDoubt` to `Known`: the read showed the base | exists, as of `15606aa` |
| `ProbeEarlier` | event | `fsinfoProbeEarlier` | `ProbeEarlier(m, i)` | `InDoubt` to `Known`: the read showed an earlier attempt of this mount | exists, as of `15606aa` |

`Older`, `Theirs` and a read that decides nothing fire no event of their own (ADR 0067 §10). `Volume.diverged` says that a
read gave `Theirs`. It is no machine (E20). It is what `"Diverged"` in the `mode[p]` of V15 stands for in `internal/volume`.
The mount mode of format 3 is a machine of `internal/point` (V1), and `Volume.diverged` stays beside it.

**Checked against rule 1.** The bare names are UpperCamel ASCII letters. V2 has all but `ProbeEarlier`, for another
machine, and no module holds both.

## V15. Fsinfo swap

`docs/tla/FsinfoSwap.tla`, for ADR 0067 §1, §6, §8, §9 and §11. `internal/volume` performs its actions as of
`615b79d`, and `docs/tla/trace.tsv` gives the Go symbols of each. `Init`, `Crash`, `Land`, `Restore` and `Remove`
have none. `Init` is the bucket and the mounts before the first step, and no code of strata performs the other
four. V14 has the Go machine `"fsinfoKnowledge"` of ADR 0067 §10. The list after
the table of `Fixes` says which of its members exist. Every other name here is the module's own, and is
reserved, ADR 0067, unless another section has it.

**Two machines.** The module holds the states of two machines (rule 3):

- `mode[p]`, the mount mode, with the names `Writable`, `ReadOnly`, `Diverged` and `Diverge(m)` of V1. The Go symbols
  of V1 are those of `internal/blobfs`, which this module does not trace to. V14 says what `"Diverged"` stands for in
  `internal/volume`. The module has no `Halted`, since only ADR 0068's code can reach that.
- `fsinfoKnowledge[p]`, with the states `Known` and `InDoubt`. Its events are `SwapOK`, `SwapUnknown(m)`,
  `ProbeOurs`, `ProbeUnchanged` and `ProbeEarlier`. V2 has the first four for format 2. No module holds both
  machines.

**Actions.** *m* is a writable mount, *p* any mount, *r* a read-only one, *c* a creation, *q* a request, and
*i* a place in `history`:

| Action | ADR 0067 | Meaning |
|---|---|---|
| `Init` | | an empty bucket, or a new filesystem; no mount runs |
| `PutConfig(c)` | §6 | a creation without `--resume` writes `strata-config` |
| `Resume(c)` | §6 | a creation with `--resume` finds `strata-config` and no `fsinfo` |
| `CreateOK(c)` | §6 | the write of `fsinfo` is stored, and the creation reports success |
| `CreateReplyLost(c)` | §6, §8 | the write is stored, and its reply is lost |
| `CreateRefused(c)` | §6, §8 | the store refuses the write |
| `CreateLate(c)` | §8 | the write gets no reply, and stays under way |
| `CreateProbeOurs(c, i)` | §8 | the read shows the creation's own `fsinfo` |
| `CreateProbeUnchanged(c)` | §8 | the read finds no `fsinfo`, and the creation fails |
| `CreateProbeTheirs(c, i)` | §8 | the read shows the `fsinfo` of another writer, and the creation fails |
| `CreateProbeFailed(c)` | §8 | the read fails, and the creation ends in doubt |
| `Load(p, i)` | §7 | a mount starts |
| `Crash(p)` | | a mount ends and loses its memory; the next run is another writer |
| `SwapOK(m, raise)` | §8 | an attempt is stored, and its point is reported |
| `SwapReplyLost(m, raise)` | §8 | an attempt is stored, and its reply is lost |
| `SwapRefused(m, raise)` | §8 | the store refuses an attempt |
| `SwapLate(m, raise)` | §8 | an attempt gets no reply, and stays under way (#141) |
| `Land(q)` | §8 | a write that was under way takes effect |
| `ProbeOurs(m, i)` | §8, §9 | the read shows the open attempt: it is stored |
| `ProbeUnchanged(m, i)` | §8, §9 | the read shows the base |
| `ProbeEarlier(m, i)` | §8, §9 | the read shows an earlier attempt of this run, which becomes the base |
| `ProbeOlder(m, i)` | §8, §9 | the read shows an epoch below that of the base |
| `ProbeTheirs(m, i)` | §8, §9 | the read shows another writer, a level that is not known, or nothing: fires `Diverge(m)` |
| `Refresh(r, i)` | §9 | a read-only mount moves to the root it finds |
| `Restore(i)` | §11 | somebody puts an old `fsinfo` back |
| `Remove` | §11 | somebody removes `fsinfo` |

**Variables.** The machines' two are above:

| Variable | Meaning |
|---|---|
| `history` | every change of `fsinfo`, in order; the last is the current one |
| `pending` | the writes under way, which can still take effect |
| `configThere` | `strata-config` exists |
| `creation[c]` | where a creation has got to, as one of the strings below; no machine (E19) |
| `running[p]` | the mount has loaded and has not crashed |
| `base[p]` | the ETag of the `fsinfo` that the mount holds, as a place in `history`; 0 is none |
| `attemptOpen[p]` | the outcome of the last attempt is not settled |
| `tries[p]` | how many attempts this run made |
| `run[p]` | which run of the mount this is |
| `highest[p]` | the highest epoch that a writable mount used or read; for a read-only mount a ghost, the highest that this run served |
| `reported` | a ghost: the points that somebody was told are stored |
| `sentInDoubt` | a ghost: an attempt was sent in doubt |

**Strings.** `creation[c]`: `"Idle"`, `"Judged"`, `"InDoubt"`, `"Succeeded"` and `"Failed"`. How `fsinfo`
changed: `"Create"`, `"Swap"`, `"Restore"` and `"Remove"`. The verdicts of ADR 0067 §8: `"Ours"`, `"Unchanged"`,
`"Older"`, `"Earlier"` and `"Theirs"`.

**Constants.** `Fixes`, `Faults` and `Start` have the names they have in V3. The rest is new in this module:

| Constant | Values |
|---|---|
| `Creators`, `Resumers` | the creations, and those that run with `--resume` |
| `Writables`, `Newer`, `Readers` | the writable mounts, those that know level 2, and the read-only mounts |
| `Faults` | a subset of `"ReplyLost"`, `"LandsLate"`, `"StaleRead"`, `"ReadFailed"`, `"Restore"`, `"Remove"` and `"Reserve"`. With the last, which is no fault, a mount in `Newer` can take the reservation of a write cache with an attempt (ADR 0074) |
| `ETagKind` | `"Content"`: the ETag is a function of the bytes. `"Fresh"`: each write has another |
| `Start` | `"Empty"`: an empty bucket. `"Made"`: a new filesystem |
| `MaxTries`, `MaxRuns`, `MaxMeddles` | bounds: the attempts of a run, the runs of a mount, and the restores and removals together |

**Definitions.** `AllFixes`, `AllFaults`, `Mounts`, `KnownLevel`, `InitialMode`, `Points`, `NoPoint`, `Founder`,
`CreatorPoint`, `MaxEpoch`, `Images`, `NoImage`, `FirstImage`, `Meddlings`, `Hows`, `CreationPcs`, `ImageAt`, `Current`,
`FirstOf`, `ETagOf`, `CurrentETag`, `Reads`, `Meddles`, `MeddledAfter`, `IsOwn`, `BaseImage`, `CreateVars`, `MountVars`,
`Vars`, `Requests`, `ConditionHolds`, `TakeEffect`, `CreateRequest`, `AttemptPoint`, `SwapRequest`, `RaiseChoices`,
`ReserveChoices`, `CreationTo`, `MaySend`, `CountAttempt`, `Verdict`, `Probe`, `TakeBase`, `Overtaken`, `Next` and `Spec`.

**The fields of an image**, which is what `fsinfo` says:

| Field | Meaning |
|---|---|
| `point` | the process, its run and its number in that run, for the writer and the attempt |
| `epoch`, `level` | as in ADR 0067 §4 |
| `reserved` | it has the reservation of a write cache (ADR 0067 §4). In Go, `Info.Reservation` of `internal/fsinfo` is not zero |
| `holds` | a ghost: this point and its ancestors |

**Properties.** `TypeOK`, and the nine of ADR 0067 §11: `OneCreation`, `EpochRises`, `NoLostPoint`,
`NoSelfDivergence`, `ReaderNeverBack`, `InDoubtWritesNothing`, `LevelNeverFalls`, `OlderNeverWrites` and
`ReservedIsRefused`.

**Fixes.** Each is a rule of ADR 0067. The list after the table says where its code is:

| Member | What the rule does |
|---|---|
| `EarlierVerdict` | an `fsinfo` of the mount's own `writer`, with a higher epoch, becomes the base (§8; #141) |
| `ReaderEpochCheck` | a read-only mount moves only to a higher epoch (§9) |
| `SwapIfMatch` | a swap is stored only if `fsinfo` has the ETag of the base (§8) |
| `CreateIfNone` | the `fsinfo` of a creation is stored only if there is none (§6) |
| `CopyLevel` | a point has the level of its base (§1, §8) |
| `RefuseHigherLevel` | a writable mount refuses, at its load, a level that its release does not know (§1, §7) |
| `SettleFirst` | no attempt is sent in doubt (§8) |
| `RefuseReservation` | a writable mount without the write cache refuses, at its load, an `fsinfo` that has a reservation (§7; ADR 0074 §4) |

All eight exist: the first seven as of `2d29693`, and `RefuseReservation` as of `615b79d`. Each was confirmed by reading.
The code is in `internal/volume`, unless the list says otherwise:

- **`EarlierVerdict`**: `Judge` in `internal/fsinfo` decides it, and `(*Volume).probe` makes that `fsinfo` the base.
- **`ReaderEpochCheck`**: `(*Volume).refreshReadOnly`.
- **`SwapIfMatch`**: `(*Volume).send`. `(*Volume).sendUnconditionally` writes without a condition, only under
  `--allow-unconditional-root` and after a 501. The module leaves that out.
- **`CreateIfNone`**: `(*Creation).storeFsinfo`, with the same exception.
- **`CopyLevel`**: `(*Info).Next` in `internal/fsinfo`.
- **`RefuseHigherLevel`**: `namedObjects.readFsinfo`, which `Open` calls.
- **`SettleFirst`**: `(*Volume).Swap`.
- **`RefuseReservation`**: `Open`, and not the reads of a mount that runs (ADR 0067 §7). It judges `fsinfo.Reservation`, and
  the refusal is a `*fsinfo.ReservedError`.

**Checked against rule 1.** The bare names are UpperCamel ASCII letters. None equals an operator of the four
modules, a Go keyword or predeclared identifier, or a TLA+ reserved word. Actions and events are unique
within the module (rule 5). V3 and V5 have some of these names in modules of their own.

## V16. Point phase

Where the consistency point of a mount has got to (ADR 0068 §10). It is a machine in `internal/point/phase.go`, which part
P6c of ADR 0068 §16 brought. Every entry exists since 2026-12-28. Its Go types are `pointPhase` and `phaseEvent`. Its table
is `pointPhases`, named `"phase"`. Its field is `Points.phase`, an `*fsm.Machine[pointPhase, phaseEvent]` under `Points.mu`.
No gate reads it.

| Name | Kind | Go | Meaning |
|---|---|---|---|
| `Idle` | state | `phaseIdle` | no point runs, and `fsinfo` is not in doubt |
| `Building` | state | `phaseBuilding` | steps 1 to 3 of ADR 0068 §4: the seal, and the new trees |
| `Storing` | state | `phaseStoring` | step 4: the blocks are uploaded |
| `Swapping` | state | `phaseSwapping` | step 5: the swap runs |
| `Doubt` | state | `phaseDoubt` | `fsinfo` is in doubt, and `Settle` runs. No point starts. After a swap, the sealed set stays sealed and counts as not known to be stored |
| `Stopped` | state | `phaseStopped` | no point starts again; terminal |

| From | To | Event | Go | When |
|---|---|---|---|---|
| `Idle` | `Building` | `Seal` | `phaseSeal` | a point starts |
| `Building` | `Storing` | `Upload` | `phaseUpload` | the list of blocks is complete |
| `Storing` | `Swapping` | `Attempt` | `phaseAttempt` | every `Store` has returned nil |
| `Swapping`, `Doubt` | `Idle` | `End` | `phaseEnd` | the point is stored |
| `Building`, `Storing`, `Swapping`, `Doubt` | `Idle` | `GiveBack` | `phaseGiveBack` | the point is not stored, and its set is given back |
| `Swapping` | `Doubt` | `SwapDoubt` | `phaseSwapDoubt` | `Swap` returns `ErrInDoubt` |
| `Idle` | `Doubt` | `IdleDoubt` | `phaseIdleDoubt` | a `Refresh` ends in doubt |
| `Doubt` | `Idle` | `DoubtOver` | `phaseDoubtOver` | a doubt without a sealed set ends |
| every state but `Stopped` | `Stopped` | `Stop` | `phaseStop` | the mount becomes `Diverged` or `Halted` (V1), or a clean stop. That one comes only in `Idle` and in `Doubt` |

In `Stopped`, no event is fired any more, whatever a call that still runs gives (ADR 0068 §10).

`Attempt` is not named `Swap`, and `DoubtOver` is not named `Settle`. Those are actions of V18, and each also covers
outcomes that this machine has as other events.

`Doubt` and the `InDoubt` of V14 are not the same. V14 is what `internal/volume` knows of `fsinfo`. This one is what the
point does about it.

**Checked against rule 1.** The bare names are UpperCamel ASCII letters. None equals an operator of the four modules, a
Go keyword or predeclared identifier, or a TLA+ reserved word. V5 has the state `Stopped` for its server, and V3 the
strings `"Idle"` and `"Swap"`. States may repeat across machines (rule 5).

## V17. Store health

Whether the store answers a mount (ADR 0068 §9, §10). It is a machine in `internal/point/health.go`, which part P6c of ADR
0068 §16 brought. Every entry exists since 2026-12-28. Its Go types are `storeHealth` and `healthEvent`. Its table is
`storeHealths`, named `"health"`. Its field is `Points.health`, an `*fsm.Atomic[storeHealth, healthEvent]`, and every `Fire`
on it is made under `Points.mu`.

| Name | Kind | Go | Meaning |
|---|---|---|---|
| `Answering` | state | `healthAnswering` | a call may make its change and then wait for a point |
| `Failing` | state | `healthFailing` | a call that would have to wait for a point is held before it changes anything |

| From | To | Event | Go | When |
|---|---|---|---|---|
| `Answering`, `Failing` | `Failing` | `PointFailed` | `healthPointFailed` | a point fails |
| `Answering`, `Failing` | `Failing` | `PointLate` | `healthPointLate` | a point has run for 30 s |
| `Answering`, `Failing` | `Failing` | `DoubtBegan` | `healthDoubtBegan` | `fsinfo` is in doubt |
| `Answering`, `Failing` | `Answering` | `PointStored` | `healthPointStored` | a point is stored, also at the end of a doubt |
| `Failing` | `Answering` | `DoubtCleared` | `healthDoubtCleared` | a doubt ends without a stored point, and both sets are empty |

The link of ADR 0018 §5 does not hold for the two events that lead from `Failing` to `Answering` (E25). The mount mode of
format 3 (V1) and this state are the two arguments of the gate `MayChange` (V7, E24).

**Checked against rule 1.** The bare names are UpperCamel ASCII letters. None equals an operator of the four modules, a Go
keyword or predeclared identifier, or a TLA+ reserved word.

## V18. Consistency point

`docs/tla/ConsistencyPoint.tla`, for ADR 0068 §3 to §5 and §11, and for the rule on numbers of ADR 0065 §6 and §16. Part P2
of ADR 0068 §16 wrote it, before the code. The code is in `internal/change` and `internal/point`, and has every action since
2026-12-28, with part P6c. `docs/tla/trace.tsv` gives the Go symbols of each. `Lose` and `Crash` have none: the first is damage from
outside, and at the second the process ends.

**The machine.** `phase` holds the state of V16, as the string of its bare name.

**Actions.** *c* is a call, *b* a block, *o* an outcome, and *part* a set of blocks:

| Action | ADR 0068 | Meaning |
|---|---|---|
| `Init` | | a new process on a stored root; no call has begun |
| `Look(c)` | §3 | the first look of a step: which old blocks are not held |
| `Fetch(c)` | §3 | the old blocks that the look named are fetched for a step |
| `Lose(b)` | §11 | a block becomes unreadable or wrong, at any moment |
| `Apply(c)` | §3 | the last look and the change, in one hold |
| `Refuse(c)` | §3 | a call fails, and has changed nothing |
| `Seal` | §2, §4 | the live set becomes the sealed set |
| `StoreBlock` | §4 | a new block is uploaded |
| `Swap(o)` | §4, §5 | one attempt on `fsinfo`, with the five outcomes below |
| `Settle` | §5 | a read ends a doubt |
| `IdleDoubt` | §9 | the `Refresh` of an idle mount ends in doubt |
| `End` | §4 | the new root becomes the stored root, and the sealed set goes |
| `LetGo(part)` | §3 | one part of the blocks that `End` kept is judged against the set that has it, and what that set does not need is dropped. That is the live set, or the sealed one if a `Seal` came since `End` |
| `GiveBack` | §5 | the sealed set of a point that was not stored goes back under the live set |
| `Reply(c)` | §6, §9 | a call that waited gets nil |
| `Crash` | §6 | the process ends, and its memory is lost |

**Four actions are events of the point phase (V16) too:** `Seal`, `End`, `GiveBack` and `IdleDoubt`. By rule 5 each is one
operator. The first `StoreBlock` of a point covers the event `Upload`. `Swap` covers the events `Attempt` and `SwapDoubt`,
and `Stop` after a divergence. If a point has no new block, its `Swap` covers `Upload` too. `Settle` covers `DoubtOver`,
and `Stop` after a divergence. It can also lead to `End` or to `GiveBack`.

**The outcomes of `Swap`** are those that `FsinfoSwap.tla` (V15) allows one mount: `"Stored"`, `"NotStored"`, `"InDoubt"`,
`"Late"` and `"Diverged"`. `Swap("Late")` is a step of its own: an attempt that was sent before takes effect now. The
durable root and the root in the bucket are two variables, which v0.3 moves together.

**Variables:**

| Variable | Meaning |
|---|---|
| `pc[c]` | where a call has got to, as one of the strings below; no machine, since which set has a change is E22 |
| `number[c]` | the inode number that a call is about, or that a creation took; 0 is none |
| `asked[c]` | the old blocks that the last look named and that are not fetched yet |
| `got[c]` | the old blocks that a call has fetched |
| `stored` | the stored root: the last root that this process knows to be durable |
| `live`, `sealed` | the two sets |
| `hasSealed` | there is a sealed set |
| `toJudge` | the blocks that `End` kept and that no `LetGo` has judged yet |
| `condemned` | without `LetGoInOneHold`: the blocks that are judged as not needed and not dropped yet |
| `phase` | the state of V16 |
| `outcome` | what is known of the attempt of the running point: `"None"`, `"Stored"` or `"NotStored"` |
| `durable` | the durable root |
| `inBucket` | the root that `fsinfo` names |
| `seen` | what `fsinfo` is to this process: `"Base"`, `"Open"`, `"Earlier"` or `"Theirs"` |
| `pending` | the attempts without a reply that can still take effect |
| `uploaded` | the blocks that were uploaded |
| `lost` | the blocks that nobody can read any more |
| `history` | a ghost: the state after each step of this process, from the root that it loaded |
| `crashes` | how many times the process ended |

**Strings.** `pc[c]`: `"Idle"`, `"Looked"`, `"InLive"`, `"InSealed"`, `"InRoot"`, `"Answered"`, `"Refused"` and `"Cut"`. The
kinds of a block: `"Name"` for a leaf of a directory and `"Record"` for a block of the inode file.

**Fields.** A root has `names`, `records` and the ghost `holds`, the calls whose changes it has. A set has the same three, for
its changes alone, and `held`, the old blocks that it holds. An attempt has `root` and `from`, one of the strings of `seen`.

**Constants.** `Fixes` and `Faults` have the names they have in V3. The rest is new in this module:

| Constant | Values |
|---|---|
| `Calls` | the calls of the configuration, a subset of `"Remove0"`, `"Remove0Too"`, `"Remove2"`, `"Remove4"`, `"Create2"`, `"Create4"`, `"Create4Too"`, `"Move3"` and `"Chmod"`. The digit is a place |
| `Faults` | a subset of `"StoreFails"`, `"NotStored"`, `"InDoubt"` and `"IdleDoubt"` |
| `Parts` | `"Single"`: each part of `LetGo` is one block. `"Whole"`: all blocks are one part |
| `MaxLosses`, `MaxCrashes` | bounds: the lost blocks, and the crashes |

**Definitions.** `AllFixes`, `AllFaults`, `Removals`, `Creations`, `AllCalls`, `Places`, `NoPlace`, `Numbers`, `SlotOf`, `Free`,
`Plain`, `Altered`, `Made`, `Same`, `ChmodNumber`, `Source`, `Goal`, `Touched`, `Ranges`, `LeafLimit`, `EntriesIn`, `Fits`,
`Cells`, `LongestFit`, `Leaf`, `RecordBlocks`, `BlocksOf`, `Index`, `AreBlocks`, `FirstRoot`, `NoChanges`, `Step`, `Merge`, `Over`,
`ChangedPlaces`, `ChangedNumbers`, `NeedAt`, `NeedsOf`, `Asks`, `SealedView`, `NewestView`, `Possible`, `FoundNow`,
`NumberNow`, `NeedsFor`, `HeldFor`, `LateRoots`, `Unused`, `Taken`, `PickFor`, `MustLookAgain`, `Overwritten`, `MoveCalls`,
`NewBlocks`, `SwapReady`, `Sent`, `KeptNeeds`, `LetGoChoices`, `RootOK`, `SetOK`, `CallVars`, `SetVars`, `PointVars`,
`BucketVars`, `ObjectVars`, `RunVars`, `Vars`, `Next` and `Spec`.

| Property | Says |
|---|---|
| `RootIsStored` | each block that a root in the bucket names is in the bucket |
| `StoredIsOneState` | a stored root is the state after all steps up to one seal |
| `HeldIsEnough` | a point asks for no old block that its set does not hold |
| `RefusedChangesNothing` | a call that was refused has changed no set |
| `AnsweredIsDurable` | a change whose call got nil after a wait is in the durable root |
| `NothingForgotten` | until the process ends, a change of a name or a record is in a set or in the durable root |
| `NumberFree` | a number is given out again only if no view, no set and no possible late attempt of the running process names its old object (ADR 0068, Assumption 25) |

**Fixes.** Each is a rule of the design. The list after the table says where its code is:

| Member | The rule | Where |
|---|---|---|
| `FetchBeforeStep` | a call has every old block that its change needs before it changes anything | ADR 0068 §3 |
| `LastLookInHold` | the last look is made in the hold that makes the change | ADR 0068 §3 |
| `HoldJoinBlocks` | a step holds the blocks that could now join | ADR 0068 §3 |
| `HoldGrownBlocks` | a step holds the blocks whose range grows into an emptied half | ADR 0068 §3 |
| `EndKeepsBlocks` | the end of a point keeps the blocks of both sets and the new ones | ADR 0068 §3 |
| `LetGoInOneHold` | a block is judged and dropped in one hold | ADR 0068 §3 |
| `JudgeSealedAlone` | after a seal, a block is judged with the changes of the sealed set alone | ADR 0068 §3 |
| `StoreBeforeSwap` | the swap comes only after every `Store` gave nil | ADR 0068 §4 |
| `LateNumberWaits` | a number that a possible late attempt of the running process names is not given out (ADR 0068, Assumption 25) | ADR 0065 §6, §16 |

All nine exist since 2026-12-28. Each was confirmed by reading. The code is in `internal/change`, unless the list says otherwise:

- **`FetchBeforeStep`**: `(*Sets).Apply` gives `ErrAgain` and changes nothing while a block is missing. `(*Pass).Step` in
  `internal/point` then calls `(*Pass).fetch`, and looks again.
- **`LastLookInHold`**: `(*Sets).Apply` runs the step once more in the hold of its change.
- **`HoldJoinBlocks`** and **`HoldGrownBlocks`**: `(*run).planNames` asks for the blocks, by `Missing` of `internal/dir`, which names both
  kinds. `(*run).change` gives them to the live set.
- **`EndKeepsBlocks`**: `(*Sets).End`. It leaves out the data chunks of the point, which no later point asks for (ADR 0068 §3).
- **`LetGoInOneHold`**: `(*Sets).LetGo`. It judges in parts, and drops only in the last hold. A step that comes between two parts takes
  what it needs out of the list, in `(*Sets).hold`.
- **`JudgeSealedAlone`**: `(*Sets).LetGo` takes the set that has the list, and `(*Sets).judgePart` judges with the changes of that set
  alone.
- **`StoreBeforeSwap`**: `(*Points).advance` in `internal/point`. `(*bucket).Put` there gives nil only if every `Store` did.
- **`LateNumberWaits`**: `(*Sets).canGive` refuses the number of a new object with the mark `wasSealed`. `(*Sets).GiveBack` sets that
  mark, also through `(*object).putUnder`.

**Checked against rule 1.** The bare names are UpperCamel ASCII letters. None equals an operator of the four modules, a
Go keyword or predeclared identifier, or a TLA+ reserved word. Go has no keyword `End`, and the reserved words of TLA+ are
in capitals. V5 has `Apply`, `Refuse` and `Reply`, and V3, V5 and V15 have `Crash`, in modules of their own. V13 has the
state `Free` of a record. Here it is the value of such a record.

## V19. Tree and data

`docs/tla/TreeData.tla`, for ADR 0068 §1 and §11: one file of three slots and its mode. Part P3 of ADR 0068 §16 wrote it,
before the code. The module takes the contracts of `Splice` and `ReadAt` of `internal/tree` as given:
`IsEdit`, `NeedsOldChunk` and `Spliced` stand for the first, and `OldByte` for the second. The code is in `internal/change` and
`internal/point` since 2026-12-28, and that of `UseView` is in `internal/bucketfs` since 2026-12-29. `docs/tla/trace.tsv` gives the Go
symbols of the actions. Three have no row there. `TakeOld` comes only without `ViewInOneHold`. At `Land` the store does something, and at
`Crash` the process ends. `UseView` is `(*FS).Read`, and has its row since 2026-12-29.

**The machine.** `phase` holds a state of V16, as the string of its bare name. Only `"Idle"`, `"Building"` and `"Doubt"`
occur here.

**Actions.** *w* is a write and *n* a size:

| Action | ADR 0068 | Meaning |
|---|---|---|
| `Init` | | a new process on a stored root |
| `Write(w)` | §1, §3 | a write whose copies are made in the hold of its change |
| `CopyChunk(w)` | §1, §3 | the first look of a write: it copies each chunk that it may not change where it is |
| `ChangeCopy` | §1, §3 | the last look and the change of that write. It uses its copies only if the look-up still gives what was copied |
| `Resize(n)` | §1, §3 | a truncate, down or up |
| `Create` | §1 | the creation of the file, which is then in the live set and in no stored root |
| `Chmod` | §1 | a change of the mode alone |
| `TakeView` | §1 | the first half of a read: it collects its view in one hold |
| `TakeOld` | §1 | the rest of a view, from the stored root in a second hold. It comes only without `ViewInOneHold` |
| `UseView` | §1 | the second half of a read: it gets the bytes, and lets go of its view |
| `Seal` | §2, §4 | as in V18 |
| `End` | §4 | the point is stored: the new root becomes the stored root, and the sealed set goes. Without a doubt before it, it is the swap too |
| `GiveBack` | §5 | as in V18 |
| `SwapDoubt` | §5 | the swap ends in doubt. Its attempt can take effect at any later step |
| `Land` | §5 | an attempt whose reply never came takes effect, as in V15 |
| `Crash` | §6 | as in V18 |

`Seal`, `End`, `GiveBack` and `SwapDoubt` are events of V16 too. By rule 5 each is one operator. `End` and `SwapDoubt` also
cover the events `Upload` and `Attempt`.

**Variables:**

| Variable | Meaning |
|---|---|
| `stored` | the stored root |
| `live`, `sealed` | the two sets |
| `sealedAt` | a ghost: the place in `history` of the last seal whose set is still sealed; 0 is none |
| `buffers` | the buffers of chunks that something refers to |
| `view` | the view of the read that runs |
| `copy` | the write that has made its copies and not its change |
| `phase` | the state of V16 |
| `attempt` | the root of the attempt that is in doubt |
| `durable` | the durable root |
| `pending` | the attempts without a reply that can still take effect |
| `history` | a ghost: the file after each step of this process, from the root that it loaded |
| `seals` | a ghost: the places in `history` where a seal came |
| `cut` | a ghost: the bytes that were cut, as pairs of a cell and its value |
| `steps`, `crashes` | how many steps were made, and how many processes ended |

**Fields.** A file has `size`, `bytes` and `mode`. A root has the same three and the ghost `upTo`, the place of its seal in
`history`. The mode 0 says that a root does not have the file. A set has `chunks`, `size`, `keep`, `mode` and `tree`, which
stays empty with `NoRootInSet`. A chunk has `buf` and `len`. A buffer has `bytes` and `wasSealed`. A view has `at`, `size`,
`old`, `parts` and `whole`, which is false until the view has all that it needs. A part has `buf`, `len` and `bytes`. A copy
has `write`, `from` and `bytes`.

**Constants.** `Fixes`, `Faults`, `MaxCrashes`, and the members `"StoreFails"` and `"InDoubt"` of `Faults` are as in V18. The
rest is new in this module:

| Constant | Values |
|---|---|
| `Writes` | the writes, each as a number of two digits: its first cell, and the cell after its last one. A write stays in one slot |
| `Sizes` | the sizes that `Resize` sets |
| `Others` | a subset of `"Chmod"` and `"Create"`: the other steps. With `"Create"` there is no file at first |
| `Overlaps` | a subset of `"View"` and `"Copy"`: what can be open while other actions come |
| `MaxSteps` | bound: the steps |

**Definitions.** `AllFixes`, `AllFaults`, `AllWrites`, `Cells`, `Slots`, `Places`, `SlotOf`, `SlotLen`, `Smaller`, `Larger`,
`FirstCell`, `EndCell`, `NoSize`, `NoKeep`, `Wrong`, `Values`, `NoBytes`, `NoCells`, `Ids`, `NewId`, `NewValue`, `NoBuffer`,
`NoChunk`, `NoTree`, `NoChanges`, `NoSource`, `NoView`, `NoCopy`, `NoRoot`, `FirstRoot`, `DataOf`, `FileOf`, `HasChange`,
`RefsOf`, `SweepBuffers`, `Shown`, `Visible`, `KeepNow`, `SizeNow`, `ModeNow`, `OldByte`, `OldBytes`, `SlotBytes`,
`NewestFile`, `BytesOf`, `IsHole`, `IsWritable`, `SourceOf`, `Resized`, `CopySlots`, `SizeAfter`, `IsStale`, `DataStep`,
`NeedsOldChunk`, `IsEdit`, `Spliced`, `NewRoot`, `Roots`, `RootOK`, `SetOK`, `OldCells`, `Vars`, `Next` and `Spec`.

| Property | Says |
|---|---|
| `NewestBytes` | a read gives the newest bytes of the moment of its view |
| `CutStaysCut` | a byte that was cut never comes back |
| `StoredIsOneState` | a stored root is the file at one seal |
| `TreeIsNewest` | the record in a stored root has the tree of all data up to its seal, also if the last set changed only the mode |

**Fixes.** Each is a rule of ADR 0068 §1. The list after the table says where its code is:

| Member | The rule |
|---|---|
| `NoRootInSet` | no set holds the root of a tree |
| `SealedNeverWritten` | a buffer that was ever sealed is never written again |
| `KeepIsLowest` | `Keep` is the lowest size since the set began, with the size at its beginning included, and not the newest one |
| `KeepOfBothSets` | only a byte below the `Keep` of both sets comes from the stored root, also after the giving back (also §5) |
| `CutHidesSealed` | a cut in the live set hides the sealed bytes past it, in a look-up and in the giving back (also §5) |
| `CopyIsCompared` | a write uses its copy only if the look-up still gives the buffer and the length that it copied (also §3) |
| `ViewCopiesUnsealed` | a view copies the bytes of a buffer that was never sealed |
| `ViewInOneHold` | a view takes all that it needs in one hold |

All eight exist since 2026-12-28. Each was confirmed by reading. The code is in `internal/change`, unless the list says otherwise:

- **`NoRootInSet`**: `(*Step).SetRecord` and `(*Step).Create` clear `Tree` and `Dir` of a record. `(*objects).newRecord` in
  `internal/point` takes both from the stored record, and puts the new roots there.
- **`SealedNeverWritten`**: `(*run).plan` writes only into a buffer whose number `made` is that of the live set. `(*Sets).Seal` gives the
  next live set a new number.
- **`KeepIsLowest`**: `(*run).changeFile`, with the lowest size in the step, which `(*stepObject).cut` notes.
- **`KeepOfBothSets`**: `(*stepObject).setsKeep` for a look-up, `(*Sets).ViewFile` for a view, and `(*file).putUnder` for the giving back.
- **`CutHidesSealed`**: `(*stepObject).touch` for a look-up, `(*Sets).ViewFile` for a view, and `(*file).putUnder` for the giving back.
- **`CopyIsCompared`**: `(*run).plan` for a sealed buffer, and `(*run).locate` for an old chunk of the stored root.
- **`ViewCopiesUnsealed`** and **`ViewInOneHold`**: `(*Sets).ViewFile`. A read must use nothing but the view that it got. In
  `internal/bucketfs`, `(*FS).Read` and `(*FS).ReadLink` do so: each takes one `ViewFile`, and `(*reader).content` makes the bytes from
  that view and its stored root alone. The row of `UseView` in `docs/tla/trace.tsv` names `(*FS).Read`, since the file of the model is no
  symlink.

**Checked against rule 1.** The bare names are UpperCamel ASCII letters. None equals an operator of the four modules, a
Go keyword or predeclared identifier, or a TLA+ reserved word. V18 has `StoredIsOneState` and some of the actions and
definitions too, and V15 has `Land`, in modules of their own.

## V20. Reads and the store

Whether the store answers the fetches of a mount (ADR 0069 §5). It is a machine in `internal/bucketfs/reads.go`. Every entry
exists since 2026-12-29. Its Go types are `readHealth` and `readEvent`. Its table is `readHealths`, named `"reads"`, after the
field `reads` of what all fetchers of a mount share. It decides only what is logged, and no gate reads it.

| Name | Kind | Go | Meaning |
|---|---|---|---|
| `Answered` | state | `readsAnswered` | the store answered the last fetch that counts, or no fetch has failed yet |
| `Away` | state | `readsAway` | a fetch has failed because the store cannot be reached or refuses, and the store has answered none since |

| From | To | Event | Go | When |
|---|---|---|---|---|
| `Answered`, `Away` | `Away` | `FetchFailed` | `readsFetchFailed` | a fetch ends with an error of the class *away* of ADR 0069 §5, or a clock cuts it after it ran for 10 s |
| `Away` | `Answered` | `FetchDone` | `readsFetchDone` | the store answers a fetch, with the block or with an error of the class *lost* |

A cached block, a closed mount, a fault of strata, a call that its caller has cancelled and a permit that does not come fire nothing.
This machine and V17 are not the same. V17 follows the consistency points and holds back changes. This one follows the fetches and holds back nothing.

**Checked against rule 1.** The bare names are UpperCamel ASCII letters. None equals an operator of the four modules, a Go
keyword or predeclared identifier, or a TLA+ reserved word. V17 has the state `Answering`, which is another name.

## Operators of the standard modules

Rule 1 rules out a bare name equal to any of these, and ADR 0013 §3 a
definition named as one. They are every operator the four modules define,
fetched on 2026-10-10 from the tlaplus repository's
`tlatools/org.lamport.tlatools/src/tla2sany/StandardModules/`, both at the
tag `v1.7.4`, which the tools are pinned to, and at `master`. The two lists
agree, and no operator in them is `LOCAL`.

| Module | Operators |
|---|---|
| `Naturals` | `Nat`, `+`, `-`, `*`, `^`, `<`, `>`, `\leq`, `\geq`, `%`, `\div`, `..` |
| `FiniteSets` | `IsFiniteSet`, `Cardinality` |
| `Sequences` | `Seq`, `Len`, `\o`, `Append`, `Head`, `Tail`, `SubSeq`, `SelectSeq` |
| `TLC` | `Print`, `PrintT`, `Assert`, `JavaTime`, `TLCGet`, `TLCSet`, `:>`, `@@`, `Permutations`, `SortSeq`, `RandomElement`, `Any`, `ToString`, `TLCEval` |

`FiniteSets`, `Sequences` and `TLC` bring in the modules they use with `LOCAL
INSTANCE`, so extending one adds only the operators in its own row.

**Checked against rule 1.** No name in this file equals any operator above:
the nearest are `HeadRoot` and `FallbackHead`, which contain `Head` without
equalling it. No name is a Go keyword or predeclared identifier, since every
one of those is written in lower case (*The Go Programming Language
Specification*), and every bare name here begins with a capital. No name is a
TLA+ reserved word: every word token of the TLA+ grammar at `v1.7.4` is
written in capitals, and the only names here with no lower-case letter, `I1`
to `I4` and `G1` to `G3`, hold a digit, which no reserved word does. No name
was renamed.

Sources, each fetched on 2026-10-10:
<https://raw.githubusercontent.com/tlaplus/tlaplus/v1.7.4/tlatools/org.lamport.tlatools/src/tla2sany/StandardModules/Naturals.tla>,
and the same path for `FiniteSets.tla`, `Sequences.tla` and `TLC.tla`, and for
all four with `master` in place of `v1.7.4`;
<https://raw.githubusercontent.com/tlaplus/tlaplus/v1.7.4/tlatools/org.lamport.tlatools/javacc/tla%2B.jj>
for the reserved words; and <https://go.dev/ref/spec> for Go's keywords and
predeclared identifiers. ADR 0013's *Sources* say what was taken from each,
and how far each was read.
