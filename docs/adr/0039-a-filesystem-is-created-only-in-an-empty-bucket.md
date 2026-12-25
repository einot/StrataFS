# 0039. A filesystem is created only in an empty bucket

**Status:** Accepted
**Date:** 2026-12-09
**Revised:** 2026-12-09 — after the tests (`0177a16`) and coder's commit
(`b4e9846`). The owner confirmed on 2026-12-09, as the session relayed it,
Assumptions 4, 5, 6, 8, 10 and 12: a failed `List` refuses; the sentinel
`ErrBucketNotEmpty`, with the first key quoted; a first mount cut short
leaves a bucket that is refused like any other that is not empty; the
`Local.List` fix for a symbolic link at the root is in this change; and the
`CHANGES` line is marked `BREAKING:`. So the status is Accepted, and
Assumption 15 says why it was Proposed. §3 gains a sentence on a `Local`
whose root is not a directory, which the coder disclosed. §7's three rows
are calibrated from the session's runs, and its predicted counterexample of
`CommitProtocol_NoInitOnlyEmpty` is replaced by the one TLC reported, which
interleaves the same ten actions differently and has the same length; §7's
trace pass is made against `b4e9846` (*The pass, made against `b4e9846`*).
No decision of §1 to §6 moved.
**Revised:** 2026-12-09 — after review of `b4e9846`. The reviewer found
(severity medium) that `S3.List` sends one `ListObjectsV2` request and
returns its keys, discarding `IsTruncated` and `NextContinuationToken`. A
first page that holds no key but says more follow therefore reads as an
empty bucket, and §1 then creates a filesystem in a bucket that is not
empty. That is #79 again, and Assumption 4's fail-closed intent failing
open. The new §10 settles three things. It states what `store.Store.List`
promises. It has `S3.List` follow the listing's continuation tokens until
it holds `max` keys or the listing ends. And it makes a 200 whose body is
not a `ListObjectsV2` result an error, which ADR 0037 had left open. §1,
§4, §7, §8, §9, Assumptions 2 and 18, the alternatives, the consequences,
*What this does not decide* and the sources are amended to match, and
Assumptions 19 to 26 are added. The module's R17 gains the `List` of
several requests, and J27 is added (§7). §1's rule did not move: one call
`List(ctx, "", "", 1)`, refusing on an error or on any object.
`internal/blobfs` does not change. Assumption 22, refusing a listing with
another root, goes beyond the finding; the owner confirmed on 2026-12-09,
as the session relayed it, that it is in this change.
**Revised:** 2026-12-09 — after `supervisor`'s review of coder's
implementation of §10, made in coder's worktree and not yet on this branch.
The supervisor found (severity low) that a transport error on a
continuation request returned error text holding the continuation token.
`s.do` returns `http.Client.Do`'s error as it is, and that error is a
`*url.Error`, whose text quotes the whole request URL, query included. §10
had said that no error holds a token, and that every request goes through
`s.do` as now. Those two rules were in tension, and the tension came from
this ADR. The request still goes through `s.do`, unchanged. What `List`
returns when `s.do` fails changes: §10 gains *A request that gets no
response*, which drops the `*url.Error` and its URL and wraps only the
cause, for every request of a `List`, the first included. The paragraph
after it now states exactly what an error of `List` can quote. The test
surface gains items 13 and 14, Assumptions 27 to 30 are added, and the
sources gain two Go files. Whether S3's other methods should drop the URL
too is not decided here (*What this does not decide*). No other decision
moved.
**Revised:** 2026-12-09 — after the reviewer's re-check of `7a839e8`. The
reviewer found two issues, both severity low, and the owner said on
2026-12-09, as the session relayed it, to fix both. First, step 8 caught
only a token that came back unchanged, which is a cycle of length one. A
server that alternated two tokens made `List` loop until the process was
stopped, and `New` and `-check` run under contexts with no deadline. Step 8
now refuses any token that the call has already sent, with one new fixed
text that replaces the old one. Test item 9 gains two cycles, Assumption 21
is corrected, and Assumptions 31 and 32 are added. No limit on pages or on
memory is added. Second, test item 14 relied on a closed server's loopback
port staying unbound through the backoff, and another test binary running
at the same time can bind it. Item 14 now uses a server that takes and
closes every connection, so it no longer provokes a refused dial
(Assumption 33). No other decision moved. `docs/tla/` does not change,
because `S3.List` has no trace row.
**Revised:** 2026-12-13 — cross-reference only: the recovery of a filesystem
whose root pointer is lost, which this ADR leaves to #10, is now #221. #10
keeps the commands that only read such a bucket (ADR 0046). §5 and the first
bullet of *What this does not decide* each gain a sentence saying so. No
decision moved.
**Revised:** 2026-12-14 — cross-reference only: ADR 0050 replaces one part
of §10, that a failure to read a page's body is returned at once and as
`io.ReadAll` gives it. The request for that page is now tried again, and the
error has a label. Step 2 and *What an error of `List` can quote* each gain
a sentence saying so. No other decision moved.
**Revised:** 2026-12-14 — cross-reference only: ADR 0051 replaces one part
of §10, that `List` checks neither that a key begins with `prefix` nor that
it sorts after `after`. Both are now checked, and a page has a size limit.
The paragraph after *What an error of `List` can quote* says so. No other
decision moved.
**Revised:** 2026-12-16 — cross-reference only: ADR 0053 §4 and §5 replace
§10's *A request that gets no response*. The rule moved into `(*S3).do` for
every method, and `List` returns the error of `do` as it is. Its label is now
`store: GET <path>: `, which is `store: GET /b: ` in test items 13 and 14,
where it was `store: GET ?list-type=2: `. The label still quotes no query, so
*What an error of `List` can quote* still holds. ADR 0054 replaces the limit of
30 s on a whole request with a limit of 30 s without progress. §10, test item
13, which speaks for item 14 too, and Assumptions 21 and 29 each gain a
sentence saying so. No other decision moved.
**Revised:** 2026-12-24 — cross-reference only: ADR 0067 §6 decides how a
filesystem of format 3 is created, with a command of its own. §1 gains a sentence
saying so after its table. For format 2 everything here stands.
**Revised:** 2026-12-25 — cross-reference only: ADR 0067 §7 cuts a key longer
than 1,024 bytes in the messages of the commands of format 3, by the owner's
decision of that day. Assumption 6 gains a note saying so. For format 2 that
assumption stands, and the code does not change.
**Issue:** #79, #80

## Context

Every line number here is from `6f9e85c`, the commit this ADR's branch was
cut from. Code is cited by symbol, in `internal/blobfs/commit.go` unless it
says otherwise.

**What happens now.** `loadOrInit` (`:39-182`) reads the root pointer with
`GetWithETag(ctx, rootKey)` (`:55`). When that answers `store.ErrNotFound`,
a read-only mount refuses the bucket, having written nothing (ADR 0011 §2;
`:57-59`), and a writable one calls `initEmpty` (`:60`), whatever else the
bucket holds. `initEmpty` (`:189-219`) builds a root directory and commits it
at epoch 1 through `seal` and `commitSealed`; the commit's success path,
`applyLocked`, calls `schedulePrune` with the key the root pointer now names
(`:750`), and `pruneSnapshots` (`:976-1012`) lists `snapshots/` and deletes
every key that sorts below that key but the newest `-snapshot-retention` of
them (ADR 0019 §2; `prunable`, `:1022-1037`).

**#79, checked against the code.** The issue's account holds, as ADR 0019
narrowed it. A writable mount of a bucket whose root pointer is gone creates a
new filesystem among the old one's objects, and serves it, empty, with nothing
said. Its prune passes cannot tell its snapshots from the old filesystem's:
the first pass, begun for the new filesystem's epoch-1 key, may delete the old
filesystem's epoch-1 snapshots whose nonce sorts lower, and once the new
filesystem's epoch passes the old filesystem's highest, every old snapshot but
the newest `-snapshot-retention` below the current key is deleted. Old
snapshots above the current key survive until then (ADR 0019, *Consequences*).
Those snapshots are what a recovery would work from (#10).

**#80, checked against the code.** Also as the issue says: there is no
create step, so the first writable mount of any location initialises it: a
mistyped bucket that exists, a mistyped local path, which `store.NewLocal`
creates with its parents before `New` runs (ADR 0036 §3, Assumption 8), and
a bucket that once held a filesystem. `README.md`'s quick start,
`./strata -bucket /tmp/strata-demo`, relies on that.

**The owner's decision.** From the release plan the owner approved on
2026-12-06, as the session gave it: "#79 initialises only into a wholly empty
bucket, no flag." So there is no `-init` flag, and a writable mount of a
bucket with no root pointer creates a filesystem only if the bucket holds no
object at all; otherwise it refuses, writes nothing, and says why. Breaking
changes are allowed until the first release, and `CHANGES` still marks them
`BREAKING:`. The owner asked on #79 that it be decided together with #88;
ADR 0019 decided #88, and this ADR decides what that left of #79.

**What the store gives.** `store.Store.List(ctx, prefix, after, max)`
returns up to `max` objects under `prefix`, starting after `after`, in key
order, and an empty slice when there are none (`internal/store/store.go:43-45`).

- `S3.List` (`internal/store/s3.go:499-545`) sends `ListObjectsV2`, with
  `max-keys` when `max` is positive and no `prefix` parameter when the prefix
  is empty, so `List(ctx, "", "", 1)` asks for the first key of the whole
  bucket. A bucket that does not exist answers `NoSuchBucket`, which
  `errorFor` reports as `store.ErrNotFound` (`:205-207`). AWS documents that
  a LIST begun after a PUT's success shows the object, and one begun after a
  DELETE's does not (*Sources*).
- `Local.List` (`internal/store/local.go:205-238`) walks its root with
  `filepath.WalkDir`, skips directories and files whose names begin `.tmp-`
  (the temporary files of its own `Put`), sorts the keys, and keeps the first
  `max`. `filepath.WalkDir` takes its root with `os.Lstat` (*Sources*), so
  when the root is a symbolic link to a directory, as ADR 0036 Assumption 9
  allows, the walk does not descend: the callback sees the root itself as a
  non-directory, and `Local.List` reports one object, keyed `"."`. Read, not
  run. Today that only means a prune pass in such a bucket lists no snapshot
  and deletes nothing; an emptiness check would read it as an object.

**What already guards two first mounts.** `initEmpty` commits with an empty
`rootETag`, so its swap is `If-None-Match: *` and two first mounts cannot both
create a root pointer (the module's `IfNoneMatchInit`;
`CommitProtocol_InitRace`). The loser's swap is refused, ADR 0022's read
shows another writer's root pointer, and its `New` fails.

## Decision

### 1. A writable mount creates a filesystem only in a wholly empty bucket

**The rule.** A bucket is *wholly empty* when `List(ctx, "", "", 1)` on the
mount's store returns no object and no error. Under `List`'s contract
(§10), that means the store lists no key at all. It does not mean that one
page of a listing held none. When the read of the root pointer answers
`store.ErrNotFound`, `loadOrInit`:

1. on a read-only mount, refuses as ADR 0011 §2 decides, unchanged, and makes
   no `List`;
2. on a writable mount, makes exactly one call, `List(ctx, "", "", 1)`, on
   its store, after that read and before any write;
3. if the `List` returns an error, refuses (§2);
4. if it returns one object or more, refuses (§2), naming the first;
5. if it returns none, calls `initEmpty`, which is unchanged.

A refusal returns from `New` a nil `*FS` and a non-nil error, having made no
call of `Put`, `Delete` or `PutIfMatch` on the store, started no goroutine,
and changed nothing in the bucket.

"Exactly one call" counts calls of the store's `List` method. To answer
one call, `S3.List` makes as many `ListObjectsV2` requests as it needs to
find a key or reach the end of the listing (§10).

| What the bucket holds | Read of `root` | Writable `New` before | Writable `New` now | Read-only `New` (ADR 0011, unchanged) |
|---|---|---|---|---|
| nothing | not found | creates a filesystem | creates a filesystem | refused, `no filesystem` |
| a filesystem whose root pointer is gone: snapshots, chunks | not found | creates a new filesystem among them, whose pruning can delete the old snapshots (#79) | refused, `ErrBucketNotEmpty`; nothing written or deleted | the same |
| what a first mount cut short left: a snapshot at epoch 1, no root pointer | not found | creates a filesystem beside it | refused, `ErrBucketNotEmpty` (Assumption 8) | the same |
| unrelated objects, `-check`'s leftover probes, an S3 console's folder object | not found | creates a filesystem among them | refused, `ErrBucketNotEmpty` | the same |
| a root pointer and the snapshot it names | the pointer | mounts it; no `List` | mounts it; no `List` | mounts it |
| anything, when the `List` fails, or the bucket does not exist | not found | the first `Put` fails | refused, wrapping the `List`'s error | refused, `no filesystem` |

Only the writable column of the rows whose root pointer is missing changes.
A mount of a bucket that holds a root pointer makes no `List` in `New`, so a
running deployment's start costs nothing more.

ADR 0067 §6 replaces the implicit creation for format 3.

### 2. What a refusal returns, and what the operator sees

**A bucket that is not empty.** `internal/blobfs` gains one exported name,
beside `ErrNamespaceIntegrity`:

```go
// ErrBucketNotEmpty is wrapped by the error with which a writable New
// refuses a bucket that holds no root pointer but holds some object: a
// filesystem is created only in a bucket that holds nothing (ADR 0039 §1).
var ErrBucketNotEmpty = errors.New("blobfs: bucket not empty")
```

The error `New` returns for row 4 of §1's rule:

- wraps `ErrBucketNotEmpty`, so `errors.Is(err, blobfs.ErrBucketNotEmpty)`
  holds;
- contains `cfg.Store.Name()`, the store's name as the embedder gave it;
- contains `strconv.QuoteToASCII(key)`, where `key` is the `Key` of the
  first object the `List` returned. A key is the bucket's data, so it is
  quoted, and every byte that is not printable ASCII is escaped (Assumption
  6).

Nothing else about the text is pinned. For example, as `main` prints it:

```text
strata: blobfs: bucket not empty: s3://my-filesystem holds no root pointer but holds "chunks/9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08", and a filesystem is created only in an empty bucket; nothing was written
```

**A `List` that fails.** The error wraps the `List`'s error with `%w`, so
`errors.Is` reaches whatever it wraps (`store.ErrNotFound` for a bucket that
does not exist), does not wrap `ErrBucketNotEmpty`, and contains
`cfg.Store.Name()`. Nothing else is pinned. For example:

```text
strata: blobfs: s3://my-filesystm holds no root pointer, and listing it to see whether it is empty failed, so nothing was written: store: object not found
```

**What is logged.** `New` logs nothing for either refusal: no record with the
message `initializing new filesystem`, which `initEmpty` logs, and no other
record is required. `cmd/strata` is unchanged: `run` returns `New`'s error,
and `main` prints `strata: ` and its text on standard error and exits with
status 1, before strata listens or prints the mount instructions (ADR 0011
§6).

### 3. A local directory

- **A missing directory is still created** by a writable run, with its
  parents (ADR 0036 §3, Assumption 8). It then holds nothing, so the mount
  creates a filesystem there: `README.md`'s quick start works as before.
- **What counts as an object** is what `Local.List` lists, unchanged: every
  file below the root, at any depth, keyed by its slash path relative to the
  root, but no directory and no file whose name begins `.tmp-`. So a
  directory holding only empty subdirectories, or only a `Put`'s leftover
  temporary file, is empty; one holding any other file, a `.DS_Store`
  included, is not.
- **A root that is a symbolic link to a directory is listed through the
  link.** `Local.List` walks the directory the link names, as `Get` and `Put`
  already reach it, and lists the same keys it lists when given the
  directory's own path. It never reports a key `"."`. A symbolic link *below*
  the root is listed as before, as one object under its own key, and is not
  descended into. So an empty directory reached through a symbolic link is
  empty, and, as a side effect, a prune pass in such a bucket lists the
  snapshots it was never shown (Assumption 10). How `Local.List` follows the
  root, for example by walking the root with a path separator appended, so
  that the walk's own `os.Lstat` resolves the link, is the coder's. With
  that approach, a `Local` whose root is a regular file, not a directory,
  gets an error from `List` where it used to get one key `"."`, since the
  `os.Lstat` of a file's path with a separator appended fails. Neither
  `NewLocal` nor `OpenLocal` returns a `Local` over such a root, so only a
  directory replaced by a file after the `Local` was made reaches it; a
  writable `New` then refuses, as for any `List` that fails (§1, item 3),
  and a prune pass deletes nothing. The coder disclosed it; it was read,
  not run.
- **The walk is whole.** `Local.List` walks the entire tree before it sorts
  and truncates, so a writable run against a mistyped path that names a large
  directory reads all of it before refusing, or stops at the first
  subdirectory it cannot read, and refuses with that error (Assumption 11).
  Either way nothing is written.

### 4. Two mounts at once, and other writers

**Two writable first mounts of one empty bucket.** The existing conditional
create closes the race; this ADR adds nothing to close it. Whatever the
order, at most one root pointer is created, since every `initEmpty` swap is
`If-None-Match: *`, and the mount that does not create it fails its `New`:

- if its `List` runs after the other's snapshot `Put` has taken effect, it
  refuses, naming an object the other wrote;
- if its `List` runs before, it creates a filesystem in memory, puts its own
  snapshot, and its swap is refused or loses; ADR 0022's read then shows the
  other's root pointer, and its `New` fails, as at `6f9e85c`. Its snapshot
  stays as an orphan in the winner's bucket. It holds an empty root
  directory, no root pointer names it, and the winner's prune passes delete
  it once the winner's key passes it (ADR 0019 §2).

A restart of the loser finds the winner's root pointer and mounts it.

**A writer that is not strata.** The `List` and the swap are two requests,
and S3 has no condition that makes a write depend on a bucket being empty.
An object written by another program between this mount's `List` and its
swap is not seen, and the filesystem is created beside it. That is outside
what one `List` can close and is accepted (Assumption 13); a bucket shared
with another writer is already outside what strata supports (`README.md`,
*Single writer per bucket*).

**A versioned bucket.** A bucket whose objects have all been deleted, leaving
only delete markers and older versions, is taken here to list as empty, so a
writable mount creates a filesystem there. Its prune passes then delete only
its own keys, and a delete in a versioned bucket only adds a delete marker,
so the older versions stay. This was not confirmed against a primary source
for `ListObjectsV2` (Assumption 18).

A listing of such a bucket can come back in short pages, even a page with
no key at all that says more follow. One S3-compatible vendor documents
fewer keys than `max-keys` on a truncated listing of a versioned bucket
(*Sources*, secondhand), and AWS documents that any response "might
contain fewer keys". `S3.List` follows the listing to a key or to its end
(§10). So such a bucket is judged by every key it lists. Its first page
alone does not decide. Where the delete markers and older versions sit
below a live object, the mount finds that object and refuses.

### 5. What this closes of #79 and #80

**#79 is closed.** A writable mount now creates a filesystem only in a bucket
whose `List` showed nothing. So every snapshot that a new filesystem's prune
pass can reach was written after that `List`: by the filesystem itself, or by
a strata mount that raced its creation and lost, whose orphan holds an empty
root directory (§4), or by a program that is not strata racing it (§4,
Assumption 13). A bucket that holds a lost filesystem's snapshots, chunks or
anything else is refused, and nothing in it is written or deleted, on every
start, automatic restarts included. `pruneSnapshots` and `prunable` are
unchanged: the guarantee comes from where a filesystem may be created, not
from pruning telling filesystems apart. The model states it as
`LostSnapshotsKept` (§7).

**What #79 leaves to #10.** Recovering a filesystem from the snapshots of a
bucket whose root pointer is lost, and any tool that inspects such a bucket.
The refusal keeps those snapshots for it. Since 2026-12-13 the recovery is
#221, and the commands that inspect the bucket stay with #10.

**#80 is decided.** Creating a filesystem needs no explicit step, by the
owner's decision. A writable mount of a bucket with no root pointer creates
one if the bucket is wholly empty, and otherwise refuses, writing nothing. A
mistyped bucket or path that names something non-empty is now refused; one
that names nothing, a missing local directory, which strata creates, or an
existing empty bucket, still gets a new filesystem, since only an explicit
create step could tell it from a deliberate first mount (*Consequences*).

### 6. The state and policy rules

- **The state rule** does not reach. `loadOrInit` decides once, at load, on
  two store answers, and keeps no field for what it decided: a refusal
  returns no `*FS`, and a creation goes on to `initEmpty` as before. The
  mount mode and the root-knowledge machine are unchanged and are not fired
  by the refusal, since no `FS` is returned. Nothing is exempted.
- **The policy rule** does not reach. The check judges what the bucket
  holds, and is the same for every operator: "a step the server takes on a
  store's answer … comes from no caller" (ADR 0018 §2), as `classifyRoot`
  and the format checks of ADR 0038 are not policies (ADR 0022 §6, ADR 0038
  §10). The operator who names the bucket is a caller at that layer, but
  the decision does not turn on who the operator is (ADR 0036 §6's reading).
  Nothing is exempted, and no row is added to `exemptions.md`.

### 7. TLA+ and the trace

This changes a traced protocol's behaviour, so the spec goes first (ADR 0013
§8): the model changes on this branch, TLC runs, then the code.

**The module.** `docs/tla/CommitProtocol.tla` gains, with a `Revised:` line:

- the `Fixes` member **`InitOnlyEmpty`**: with it, `InitEmpty` is enabled
  only where **`BucketEmpty`** holds, a new definition: no root pointer, no
  snapshot and no chunk; and the new action **`RefuseNonEmpty`**, enabled
  for a writable mount at `"GetRoot"` that finds no root pointer and a bucket
  that is not empty, sends it to `"Failed"` and changes nothing else. Without
  the member both are as at `6f9e85c`, so no configuration on `main` changes
  its outcome;
- `Start`'s value **`"Lost"`**: the bucket #79 describes, holding the
  snapshot `LoadedKey` of a filesystem written outside the model and no root
  pointer, with every mount at `"GetRoot"`;
- the property **`LostSnapshotsKept`**: with `Start = "Lost"`, `LoadedKey` is
  never deleted;
- **R17**, the reduction that folds the `List` into the action with the
  `Get` before it, and **J25** and **J26**, the judgement calls; R1 is
  reworded. *Leaves out* gains objects the model does not track, which can
  only turn a creation into a refusal (R17).

**R17's argument, in short.** Where the `List` finds the bucket empty, the
root pointer is absent at the `List` too, so the `Get` returns what it would
return there and moves right to it: `InitEmpty` at the `List`'s instant.
Where the `List` finds an object, the mount refuses and writes nothing: its
only effect is `pc` `"Failed"`, which only `Crash` leaves, and a mount that
stays at `"GetRoot"` and takes no step until a `Crash`, as the model allows,
has every behaviour such a mount has; no property reads `pc`. So the refusals
the model has no single instant for, those where a root pointer appeared
between the two requests, are matched by stuttering.

**The configurations**, three, written with `exit` and `log` `-` in
`docs/tla/manifest.tsv` and calibrated from the session's runs of
2026-12-09 (*What the session ran*):

| Configuration | Expect | Shows |
|---|---|---|
| `CommitProtocol_LostRoot` | MustHold | #79 with the fix: one writer on a bucket whose root pointer is lost, retention 1, a crash, every fix; it refuses on every start, and every property holds, `LostSnapshotsKept` included |
| `CommitProtocol_NoInitOnlyEmpty` | MustFail `LostSnapshotsKept` | removes `InitOnlyEmpty` from `CommitProtocol_LostRoot`: the mount creates a filesystem, commits at epoch 2, and its prune pass deletes the lost filesystem's snapshot |
| `CommitProtocol_InitRaceOnlyEmpty` | MustHold | `CommitProtocol_InitRace` with every fix, `InitOnlyEmpty` included, a snapshot `Put` that takes effect and fails, and a crash: a second first mount, and a restart after a cut-short first commit, are refused, and every property holds |

`CommitProtocol_LostRoot` is #79's configuration, written MustHold with the
fix in it, as `CommitProtocol_SwapNoETag` was for #103, since one ADR shows
and closes the defect; `CommitProtocol_NoInitOnlyEmpty` shows the defect
without it, and is the MustFail that removes the fix (ADR 0013 §7).

The counterexample of `CommitProtocol_NoInitOnlyEmpty` that TLC reported,
ten steps after the initial state: `InitEmpty`; `PutSnapshot` of `[1, 1]`;
`Mutate`, while that commit is in flight, as `UnlockedCommit` allows;
`SwapOK`, which begins a pass for `[1, 1]`; `PutSnapshot` of `[2, 1]`;
`PruneList`, which dooms nothing, since `[1, 0]` is the one key below
`[1, 1]` and retention keeps it; `PruneEnd`; `SwapOK`, which begins a pass
for `[2, 1]`; `PruneList`, which dooms `[1, 0]`; `PruneDelete` of `[1, 0]`.
The session's report gave the action names; the keys and what each
`PruneList` dooms follow from the configuration's bounds, one mount, nonce 1
and epoch 2 at most. This ADR had predicted the same ten actions with
`Mutate` and the second `PutSnapshot` after the first pass's `PruneEnd`.
Both are ten steps long, so TLC's breadth-first search could report either;
the difference is the order of independent steps, and what the row shows is
unchanged: the second pass deletes the lost filesystem's snapshot.

**What the session ran.** Each of the three with
`bash scripts/tla.sh show <config>` on 2026-12-09, against the module as
this branch has it, which parsed, with `git status --porcelain` unchanged by
the runs:

| Configuration | TLC's exit status | Its result line | States generated, distinct, left on queue | Depth |
|---|---|---|---|---|
| `CommitProtocol_LostRoot` | 0 | `Model checking completed. No error has been found.` | 5, 4, 0 | 3 |
| `CommitProtocol_NoInitOnlyEmpty` | 12 | `Error: Invariant LostSnapshotsKept is violated.` | 131, 78, 10 | 11 |
| `CommitProtocol_InitRaceOnlyEmpty` | 0 | `Model checking completed. No error has been found.` | 1377, 628, 0 | 11 |

Each outcome is the expected one, so `exit` and `log` are recorded as the
other rows record theirs: `0` and
`Model checking completed. No error has been found.` for the two MustHold
rows, and `12` and `Error: Invariant LostSnapshotsKept is violated.` for
the MustFail row. Each stays at tier smoke. The PR's gate is
`bash scripts/tla.sh full`, unpiped, ending `tla.sh: 59 of 59 passed`, with
`git status --porcelain` the same before and after.

**The trace.** `docs/tla/trace.tsv` gains one row, `RefuseNonEmpty` performed
by `FS.loadOrInit`, after `RefuseEmpty`'s, and `InitEmpty`'s `FS.loadOrInit`
row gains `ADR 0039 section 1`. The `List` is folded into those two actions,
and gets no row of its own for `S3.List` or `Local.List`, as `PruneList`'s
`List` has none. `loadOrInit`'s `TLA+:` line becomes

```go
// TLA+: docs/tla/CommitProtocol.tla GetRoot, RefuseEmpty, RefuseNonEmpty, InitEmpty, GetSnapshot, Mutate
```

and `initEmpty`'s stays `InitEmpty`. `docs/vocabulary.md` V3 gains the new
names, reserved, ADR 0039.

**The pass, made against `b4e9846`.** The six rows of `trace.tsv` that
name `FS.loadOrInit`, `GetRoot`, `RefuseEmpty`, `RefuseNonEmpty`,
`InitEmpty`, `GetSnapshot` and `Mutate`, were read against coder's commit
and stand unchanged: the read of the root pointer is the one
`GetWithETag`; the read-only branch refuses before any `List`; the writable
not-found branch makes one `List(ctx, "", "", 1)`, refuses with an error
wrapping the `List`'s error or `ErrBucketNotEmpty`, and otherwise calls
`initEmpty`; the load and the format-1 dirty mark follow as before; and
`loadOrInit`'s `TLA+:` line is the one given above. The rows that name
`New` and `FS.initEmpty`, whose doc comments that commit amended, were read
too and stand. The `Checked against` statements in the module's header,
`docs/tla/README.md` and `docs/vocabulary.md` V3 now name `b4e9846` for
`FS.loadOrInit`'s six rows, and V3 marks `InitOnlyEmpty` as existing as of
`b4e9846`. `RefuseNonEmpty` has its Go site there, and its name stays the
spec's, as every action's does; `BucketEmpty`, which no Go name carries,
`LostSnapshotsKept` and `Start`'s `"Lost"` stay reserved by this ADR, since
only the spec uses them. `Local.List` is no traced symbol, so its change
moves no row.

**A `List` of several requests (§10).** R17 folds the `List` into one
instant. Since §10, `S3.List` may answer one call with several requests.
Each request lists the keys above where the one before stopped. The `List`
shows the bucket empty only if every request found nothing in its range
when it was answered. The module gains, under a `Revised:` line and as
comments only:

- **R17 is extended.** An object present when the first request is
  answered, and still present when the request whose range holds its key
  is answered, is shown by that request. Where nothing is deleted during
  the `List`, an empty `List` means that nothing was present at the first
  request. So `BucketEmpty` held there, and `InitEmpty` is taken at that
  instant. The root pointer was absent at the `Get` and at that instant,
  and nothing deletes it, so the `Get` moves right to it as before. The
  later requests write nothing, and no action reads another mount's
  variables, so the mount's own step moves left to that instant.
- **J27 is new.** A `List` during which another mount deletes an object
  can show the bucket empty although no instant had `BucketEmpty`. An
  example is a first mount's snapshot, deleted by its 501 reclaim or by a
  prune pass before the request whose range holds it was answered, while
  something else was written into a range already listed. The model has no
  such behaviour, and J27 says why that is acceptable:
  - `LostSnapshotsKept` does not rest on a single instant. `LoadedKey` is
    deleted only by a prune pass. Only a mount that took `InitEmpty` starts
    one. The first such mount's `List` reached `LoadedKey`'s range before
    anything could delete it, so the `List` showed it and the mount
    refused.
  - The `If-None-Match` swap keeps two first mounts apart, not the `List`.
    `CommitProtocol_InitRace` holds without `InitOnlyEmpty`, so such a
    mount's `InitEmpty` is the step the module takes without the member,
    as at `6f9e85c`. No configuration checks that step together with every
    fix (Assumption 24).

No action, variable, property or configuration moves, so no row's outcome
can change, and `trace.tsv` gains no row: `S3.List` has none. The PR's
gate is still `bash scripts/tla.sh full`, unpiped, ending
`tla.sh: 59 of 59 passed`, with `git status --porcelain` the same before
and after.

### 8. The test surface

**In package `blobfs`**, a test may rely on, besides what ADR 0011 §7 and
ADR 0038 §12 already give:

```go
// internal/blobfs
var ErrBucketNotEmpty error // §2
func New(ctx context.Context, cfg Config) (*FS, error)
func (f *FS) Close(ctx context.Context) error
const rootKey = "root"; const snapshotPrefix = "snapshots/"; const chunkPrefix = "chunks/"
```

and on:

1. **An empty bucket.** A writable `New` over a `store.NewLocal` of a fresh
   directory, and over one of a path that did not exist, returns a non-nil
   `*FS` and a nil error, logs `initializing new filesystem`, and the bucket
   then holds an object at `rootKey`. Over a store that counts calls, the
   calls before the first write include exactly one `List`, with arguments
   `""`, `""` and `1`.
2. **A lost root pointer (#79).** A bucket that held a filesystem, made by a
   writable `New`, files created, several `Sync`s and a `Close`, with the
   object at `rootKey` then deleted: a writable `New`, with
   `Config.SnapshotRetention` `-1` and with `1`, returns a nil `*FS` and an
   error for which `errors.Is(err, ErrBucketNotEmpty)` holds, whose text
   contains `cfg.Store.Name()` and `strconv.QuoteToASCII` of the bucket's
   lowest key, in byte order; it makes no call of `Put`, `Delete` or
   `PutIfMatch`; no record `initializing new filesystem` is logged; and the
   bucket afterwards holds exactly the files it held, with the same bytes,
   and no root pointer.
3. **Anything else.** The same for a bucket holding only one unrelated
   object, only a `-check` probe under `strata-check/`, only a chunk, or only
   a file `.DS_Store`.
4. **A cut-short first mount.** A writable `New` over a store whose first
   `PutIfMatch` of `rootKey` fails with an error that is not typed, and is
   not applied, returns an error; a second writable `New` over the same
   directory, through a store that does not fail, is then refused as in item
   2, naming the snapshot key the first left.
5. **The key named** is the first the `List` returned: with `b.txt` and
   `a.txt` in the bucket, the text contains `"a.txt"`; with one object whose
   key holds a tab, it contains the key quoted with `\t` and holds no raw
   tab.
6. **A `List` that fails.** Over a store whose `List` returns an injected
   error, a writable `New` of an empty bucket returns a nil `*FS` and an
   error for which `errors.Is(err, injected)` holds, `errors.Is(err,
   ErrBucketNotEmpty)` does not, and whose text contains `cfg.Store.Name()`;
   it makes no write, and the bucket holds no root pointer.
7. **Read-only, unchanged.** A read-only `New` over each bucket of items 1
   to 3 returns ADR 0011 §2's refusal, whose text contains `no filesystem`
   and `cfg.Store.Name()`, for which `errors.Is(err, ErrBucketNotEmpty)`
   does not hold, and makes no `List` and no write.
8. **A bucket that holds a filesystem.** A writable `New` makes no `List`
   before it returns.
9. **A symbolic link.** A writable `New` over `store.NewLocal` of a symbolic
   link to an empty directory creates a filesystem; over one to a directory
   holding one file, it is refused, naming that file's key and not `"."`.
10. **Two first mounts.** Over one empty directory, each through its own
    wrapping store: (a) when B's `New` runs wholly after A's snapshot `Put`
    has returned and before A's swap is let through, B is refused with
    `ErrBucketNotEmpty`, naming A's snapshot key, and A's `New` then
    succeeds; (b) when both `List`s have returned before either snapshot
    `Put`, and B's swap is held until A's `New` has returned, A succeeds, B
    fails with an error that does not wrap `ErrBucketNotEmpty`; in both, the
    bucket then holds one root pointer, naming A's snapshot, and a third
    writable `New` mounts it.
11. **An S3 listing whose first page holds no key (§10).** The store is a
    `store.NewS3` with path-style addressing and bucket `b`, against an
    `httptest.Server`. That server answers a `GET` of the root pointer's
    key with 404 and an S3 error document whose `Code` is `NoSuchKey`. It
    answers the first listing request with a page that holds no key, has
    `IsTruncated` true and carries a continuation token. It answers a
    listing request carrying that token with a page holding one key under
    `chunks/` and `IsTruncated` false. A writable `New` over that store
    returns a nil `*FS` and an error. `errors.Is(err, ErrBucketNotEmpty)`
    holds for that error. Its text contains `s3://b` and
    `strconv.QuoteToASCII` of that key. The server receives two listing
    requests, the second carrying the token, and no request whose method
    is not `GET`.

**In package `store`**, on `Local.List`, with every path under the test's
temporary directory: over `NewLocal` of a symbolic link to a directory,
`List(ctx, "", "", 0)` returns exactly the keys it returns over `NewLocal`
of the directory's own path, after the same `Put`s through either, and never
a key `"."`; over a link to an empty directory, an empty slice; a symbolic
link below the root, to a directory holding files, is listed as one object
under its own key, and none of its target's files is listed under it. A test
that cannot make a symbolic link skips, naming why.

**What the tests cannot show** is left to review: that the `List` is on
`loadOrInit`'s writable not-found branch and nowhere else; the `TLA+:` line;
`New`'s doc comment; and `README.md`.

### 9. Documents

- `README.md`: *Running it* says that the first writable mount creates the
  filesystem only in an empty bucket or directory and what a refusal means;
  the S3 paragraph that the bucket must exist adds that it must be empty for
  the first mount; *Honest limitations* gains a bullet on a lost root
  pointer.
- `CHANGES`, newest first: §1's refusal, `BREAKING:` (Assumption 12), and
  §3's listing through a symbolic link.
- `docs/DESIGN.md` §16 and `docs/adr/README.md` gain this ADR's row.
- ADRs 0011, 0019 and 0036 gain `Revised` lines, cross-reference only.
- `internal/vfs` does not change.

Added by the revision for §10:

- **`internal/store/store.go`.** The doc comment of `Store.List` becomes
  §10's contract. That file is the coder's.
- **`README.md`.** The S3 paragraph no longer says the check is one
  `ListObjectsV2` call.
- **`CHANGES`.** Two lines, newest first: the listing with another root,
  and the listing that follows continuation tokens (Assumption 26).
- **ADRs 0019 and 0037.** Each gains a `Revised` line, cross-reference
  only. ADR 0019's pass now lists every key, as its §2 step 1 assumed. ADR
  0037's *A listing with another root* is decided here.

### 10. What `List` promises, and how `S3.List` keeps it

Added by the revision of 2026-12-09. Line numbers are from `10f2abc`.

**What review found.** `S3.List` (`internal/store/s3.go:492-545`) sends a
single `ListObjectsV2` request and returns its `Contents`. It parses
`IsTruncated` and `NextContinuationToken` into `listBucketResult`
(`:482-490`) and uses neither. AWS documents that a response "might contain
fewer keys" than `max-keys`, and that `IsTruncated` is true when "more keys
are available to return" (*Sources*). So a first page that holds no key,
with `IsTruncated` true, gives §1 an empty slice. The mount then creates a
filesystem in a bucket whose keys come further on, which is #79's outcome.
The interface already promised otherwise: "An empty returned slice means
the listing is exhausted" (`internal/store/store.go:43-45`). ADR 0019's
test surface also already read `max` 0 as "all". `S3.List` kept neither
promise. `Local.List` keeps both: it walks the whole tree, sorts it, and
keeps the first `max` (§3).

**What the single page did to the other callers.** Read, not run:

- `pruneSnapshots` (`internal/blobfs/commit.go`) lists `snapshots/` 1,000
  at a time with `after` and stops at a page shorter than 1,000. A short
  page ended its listing early. The keys it had are the lowest ones, in
  order. `prunable` then dooms a subset of what the whole listing would
  doom, since it keeps the newest `retention` of a lower set. So garbage
  was left, and no key that should be kept was deleted. This was a liveness
  problem, not a safety one.
- `-check`'s `checkList` asks for 100 keys and expects 3, so it could fail
  a good endpoint. Its `cleanup` asks for 1,000 and could leave probes
  behind, which §1 then refuses. Both fail closed.
- Tests that list a `Local` are unaffected.

So the fix belongs in `S3.List`, and it fixes every caller at once. No
separate issue is needed.

**The contract.** The doc comment of `List` in the `store.Store` interface
becomes, in substance:

> List returns the objects whose keys begin with prefix and sort after
> after, in ascending byte order of key: the first max of them when max is
> positive, and all of them otherwise. It returns fewer than max only when
> fewer exist, so an empty slice with a nil error means that no key under
> prefix sorts after after. A backend whose server answers a listing in
> pages follows the pages until it holds max objects or the server says the
> listing has ended. A listing it cannot complete is an error, never a
> shorter result. With a non-nil error the returned slice is empty.

So `max` is not a cap below which a backend may stop early. A backend
returns `min(max, n)` objects, where `n` is the number of keys there are,
and all `n` when `max` is not positive. "There are" is read request by
request on S3. A listing of several requests is not a snapshot of one
instant (§7, *A `List` of several requests*).

**`S3.List`.** Its signature is unchanged:
`func (s *S3) List(ctx context.Context, prefix, after string, max int) ([]ObjectInfo, error)`.
It works as follows:

1. **The first request** is the `GET` of the bucket that is sent now, with
   addressing unchanged. Its query is `list-type=2`, plus `prefix=<prefix>`
   only when `prefix` is not empty, `start-after=<after>` only when `after`
   is not empty, and `max-keys=<max>` only when `max` is positive. That is
   the same query sent now.
2. **Each response** is handled as now. A status other than 200 returns a
   nil slice and the error
   `errorFor("GET", "?list-type=2", resp, s.withheld())`. The body is read
   whole. A read error is returned as is. (Since ADR 0050, `s.do` reads the
   body, tries the request again if that fails, and labels the error of the
   last try.) An unmarshal error returns a nil
   slice and ADR 0037 §3's fixed text,
   `store: parse listing: body not shown (<n> bytes, not a ListObjectsV2 result)`,
   where `<n>` is that page's byte count and the error wraps nothing.
3. **The root must be `ListBucketResult`.** `listBucketResult` gains
   ``XMLName xml.Name `xml:"ListBucketResult"` ``. `encoding/xml` then
   refuses a document with any other root element (*Sources*), and step 2
   reports that refusal with the fixed text. The tag names no namespace,
   so AWS's root element, which carries
   `xmlns="http://s3.amazonaws.com/doc/2006-03-01/"`, still parses, and so
   does one with no namespace (Assumption 22).
4. **The page's keys are appended** in the order the page gives them, as
   `ObjectInfo{Key, Size, ETag: cleanETag(ETag)}`, as now.
5. **Stop at `max`.** When `max` is positive and at least `max` objects are
   held, the first `max` are returned and no more requests are made. That
   happens even when `IsTruncated` is true, and even when a server returned
   more keys than it was asked for.
6. **Stop at the end.** When `IsTruncated` is false, every object held is
   returned. That may be none.
7. **A truncated page with no token** (`IsTruncated` true and
   `NextContinuationToken` empty or absent) returns a nil slice and an
   error whose text is exactly
   `store: listing truncated with no continuation token`. The error wraps
   nothing.
8. **A token that repeats.** `List` keeps the set of every
   `continuation-token` it has sent in this call, each exactly as received.
   If `NextContinuationToken` is in that set, `List` returns a nil slice and
   an error whose text is exactly
   `store: listing did not advance: the server repeated a continuation token`.
   The error wraps nothing, and the repeated token is not sent again. A
   token enters the set when step 9 sends it, and steps 5 to 7 are
   checked before this one. The set holds the token the request just
   sent, so a token that comes back unchanged is caught here too, with the
   same text. So is a cycle of any length, wherever it starts, for example
   `t1`, `t2`, then `t1` again. The first request sent no token, so the
   set is empty when its page is read (Assumptions 21 and 31).
9. **Otherwise the next request** is sent and the loop repeats from step 2.
   Its query is `list-type=2`, `prefix=<prefix>` only when `prefix` is not
   empty, `continuation-token=<NextContinuationToken>` exactly as received,
   and `max-keys=<max − objects held>` only when `max` is positive. It
   carries no `start-after`, because the token stands for the position
   (Assumption 20). The query is built with `url.Values` and `Encode`, as
   now. Every request goes through `s.do` with retries, as the one request
   does now.

**A request that gets no response.** When `s.do` returns an error for any
request of a `List`, the first included, `List` returns a nil slice and the
error below. This applies to every request, not only to the continuation
requests that carry a token. Since ADR 0053, `List` returns the error of
`s.do` as it is, and `s.do` gives it the label `store: GET <path>: `.

- If `errors.As` finds a `*url.Error` in the error, `List` returns
  `fmt.Errorf("store: GET ?list-type=2: %w", ue.Err)`, where `ue` is that
  `*url.Error`. The text is the fixed label that `errorFor` is given for a
  listing, followed by the text of the cause. The error wraps the cause,
  `ue.Err`, and not the `*url.Error`. So `errors.Is` still reaches a
  context's error, and `errors.As` still reaches a `net.Error` that reports
  a timeout. No caller can reach the URL (Assumption 27).
- Any other error from `s.do` is returned as it is. These errors quote no
  query. One is the context's error during a backoff, which is bare. The
  other is `s.do`'s own text after a 5xx or a 429 that outlasted its
  retries, `store: GET <path>: HTTP <status>`. Its `<path>` is `/<bucket>`
  under path-style addressing and `/` otherwise.

`http.Client.Do` reports a request that got no response as a `*url.Error`.
Its text is `<Op> "<URL>": <cause>`. `<URL>` is the request's URL, with a
password in it masked but its query kept whole. After a redirect, it is
the URL redirected to (*Sources*). The query of a listing request holds
`prefix`, `start-after` and `continuation-token`. So without this rule a
dropped connection, a refused dial or a timeout would quote the token, a
key and the prefix. At `10f2abc` the one request already quoted its
`prefix` and `start-after` this way. The token is new with §10.

**What an error of `List` can quote.** No error that `List` builds holds a
continuation token, a key, the prefix or anything from a body. A token is
server data, and ADR 0037 keeps server data out of errors. The errors
`List` builds are `errorFor`'s, the parse error, the two fixed texts of
steps 7 and 8, and the label of *A request that gets no response*. Two
kinds of error pass through with text that `List` does not build, and
neither quotes the request's query:

- the cause of a `*url.Error`, which is `net/http`'s own wording. It can
  quote what a server sent in two cases ADR 0037 leaves open (*What this
  does not decide*): a status line or header line it could not parse, and,
  after a redirect, a `Location` header it could not parse;
- a failure to read a 200's body, which is returned as `io.ReadAll` gives
  it (step 2). Since ADR 0050 its text is
  `store: GET <path>: reading the reply: <cause>`.

On any error `List` returns no objects, including the ones earlier pages
gave. A server that repeats a token is refused (step 8). There is no limit
on the number of pages, and none on the memory the set of tokens takes. So
a server that sends a new token on every page keeps `List` going until the
caller's context ends, and `New`'s and `-check`'s contexts have no deadline
(Assumptions 21 and 32). `List` does not check that keys ascend, are
distinct, begin with `prefix` or sort after `after`. Strata already relies on the server's order (Assumption 6;
ADR 0019 §2's paging), and a check would refuse a server that today works.
Since ADR 0051 §1, `List` does refuse a key that does not begin with
`prefix` or does not sort after `after`, because a prune pass that trusted
such a key deleted the filesystem. It still does not check that keys ascend
or are distinct. Since ADR 0051 §2, it also refuses a page above 32 MiB.
The two new texts quote no key.

**The state and policy rules** do not reach. The token is a cursor of one
loop inside one call, held in a local variable, with no named states and
no transitions. It is the same kind of thing as `pruneSnapshots`'s `after`.
The set of tokens sent is a local variable of the same call. It only
grows, and it has no named states either.
No caller's identity enters the decision. Nothing is exempted.

**The test surface.** All of it is in package `store`, against an
`httptest.Server` whose handler answers each listing request with a page
from a script. Requests are identified by their `continuation-token`
query value. The `*S3` comes from `NewS3` with path-style addressing,
bucket `b`, region `us-east-1` and any credentials. A page body is
`<ListBucketResult>` holding `<IsTruncated>`, zero or more
`<Contents><Key>…</Key><Size>…</Size><ETag>"…"</ETag></Contents>`, and an
optional `<NextContinuationToken>`. A test may rely on:

1. **An empty truncated page is followed.** Page 1 holds no key, has
   `IsTruncated` true and the token `t1`. The page for `t1` holds one key
   `k`, with `IsTruncated` false. `List(ctx, "", "", 1)` returns exactly
   `[k]` and a nil error, after exactly two requests. The second request's
   query has `list-type` `2`, `continuation-token` `t1`, `max-keys` `1`, and
   no `start-after` and no `prefix`.
2. **Empty pages to the end.** Three pages hold no key and have
   `IsTruncated` true with tokens `t1`, `t2` and `t3`. The page for `t3`
   holds no key, with `IsTruncated` false. `List(ctx, "", "", 1)` returns a
   slice of length 0 and a nil error, after exactly four requests.
3. **Short pages are filled to `max`.** For `List(ctx, "", "", 3)`, page 1
   holds `a` and `b` with `IsTruncated` true and the token `t1`. The second
   request carries `max-keys` `1`. Its page holds `c` and `d` with
   `IsTruncated` true and the token `t2`, which is more than was asked for.
   `List` returns exactly `[a b c]`, after two requests, and makes no
   request carrying `t2`.
4. **Stop at `max`.** For `List(ctx, "", "", 2)`, page 1 holds `a` and `b`
   with `IsTruncated` true and the token `t1`. `List` returns `[a b]`
   after one request.
5. **All, when `max` is 0.** For `List(ctx, "", "", 0)`, page 1 holds `a`
   (`t1`), page 2 holds `b` (`t2`), and page 3 holds `c` with `IsTruncated`
   false. `List` returns `[a b c]` in that order. No request carries
   `max-keys`.
6. **Prefix and start-after.** For `List(ctx, "p/", "p/a", 0)`, the first
   request has `prefix` `p/` and `start-after` `p/a`, with no
   `continuation-token`. Each later request has `prefix` `p/` and its
   token, with no `start-after`.
7. **A token that needs escaping.** A token `a+b/c=` reaches the server, as
   `r.URL.Query().Get("continuation-token")` decodes it, as exactly
   `a+b/c=`.
8. **A truncated page with no token.** A page with `IsTruncated` true and
   no `NextContinuationToken` element, and one with it empty, each give a
   slice of length 0 and an error whose text is exactly
   `store: listing truncated with no continuation token`, for which
   `errors.Unwrap` gives nil.
9. **A token that repeats.** Each case below gives a slice of length 0 and
   an error whose text is exactly
   `store: listing did not advance: the server repeated a continuation token`,
   for which `errors.Unwrap` gives nil. Every page has `IsTruncated` true.
   - *Unchanged.* Page 1 holds `a` and has the token `t1`. The page for
     `t1` holds no key and has the token `t1` again. `List(ctx, "", "", 0)`
     makes exactly two requests, carrying no token and then `t1`.
   - *A cycle of two.* Page 1 holds `a` and has the token `t1`. The page
     for `t1` holds `b` and has the token `t2`. The page for `t2` holds `c`
     and has the token `t1`. `List(ctx, "", "", 0)` makes exactly three
     requests, carrying no token, `t1` and `t2`, in that order.
   - *A cycle entered later.* Page 1 holds no key and has the token `t1`.
     The page for `t1` has `t2`, the page for `t2` has `t3`, and the page
     for `t3` has `t2`. None of them holds a key. `List(ctx, "", "", 1)`
     makes exactly four requests, carrying no token, `t1`, `t2` and `t3`,
     in that order, and each carries `max-keys` `1`.
10. **A later page that fails.** Page 1 holds `a`, with `IsTruncated` true
    and the token `t1`. The request for `t1` is answered with 403 and an
    S3 error document whose `Code` is `AccessDenied`. The result is a
    slice of length 0 and an error whose text contains `?list-type=2` and
    `403` and does not contain `t1`.
11. **Another root.** A 200 whose body is
    `<html><body>ok</body></html>` (28 bytes) gives a slice of length 0 and
    an error whose text is exactly
    `store: parse listing: body not shown (28 bytes, not a ListObjectsV2 result)`.
    A page whose root is
    `<ListBucketResult xmlns="http://s3.amazonaws.com/doc/2006-03-01/">`,
    holding one key and `IsTruncated` false, parses and gives that key.
12. **ADR 0037's E19 and its contrast still hold**, unchanged.
13. **A continuation request that gets no response.** Page 1 holds one key
    `a`, with `IsTruncated` true and the token `tok-7Q2-secret`. The
    handler answers any request that carries a `continuation-token` by
    taking the connection with `http.Hijacker` and closing it without
    writing anything. `List(ctx, "", "", 2)` returns a slice of length 0
    and a non-nil error, for which:
    - the text begins `store: GET ?list-type=2: `;
    - the text holds neither `tok-7Q2-secret` nor `continuation-token`, nor
      the server's URL, `srv.URL`;
    - `errors.Unwrap(err)` is not nil;
    - `errors.As(err, &ue)`, with `ue` a `*url.Error`, is false.

    The server receives at least one request carrying `tok-7Q2-secret`. The
    exact number is not pinned: `s.do` retries a transport error, and
    `net/http` may itself resend a `GET` whose reused connection was closed.
    `s.do`'s backoff makes the call take up to about 1.4 seconds
    (Assumption 30). Since ADR 0053, the text begins `store: GET /b: `,
    here and in item 14.
14. **A first request that gets no response.** The handler records each
    request's query and then answers every request, the first included,
    by taking the connection with `http.Hijacker` and closing it without
    writing anything. The server stays open until the test's cleanup.
    `List(ctx, "pfx-4K/", "pfx-4K/after-9Z", 1)` returns a slice of length
    0 and a non-nil error, for which:
    - the text begins `store: GET ?list-type=2: `;
    - the text holds neither `pfx-4K` nor `after-9Z`, nor the server's
      URL, `srv.URL`;
    - `errors.Unwrap(err)` is not nil;
    - `errors.As(err, &ue)`, with `ue` a `*url.Error`, is false.

    The server receives at least one request. Every request it receives
    has `prefix` `pfx-4K/`, `start-after` `pfx-4K/after-9Z` and `max-keys`
    `1`, and no `continuation-token`. So the error is that of the first
    request, sent and retried, and not of a later one. The exact number of
    requests is not pinned, and the same wait applies, for the reasons item
    13 gives. *Revised:* this item first closed the server before the call,
    so that the dial was refused. The port of a closed server can be bound
    by another test binary during the backoff, and then the request gets a
    response (Assumption 33).

**What the tests cannot show** is left to review: that every request goes
through `s.do` with retries, and that the doc comment of `Store.List` says
what this section says. Also left to review: that an error from `s.do`
that holds no `*url.Error` is returned unchanged. Items 13 and 14 reach
only the `*url.Error` branch, and both provoke the same cause, a
connection closed without a response. No test provokes a refused dial or a
timeout. That `List` keeps every token it sent, rather than the last few,
is shown only as far as item 9's cycles reach. No test shows the set's
memory, which step 8 does not bound.

## Assumptions

Each is my judgement, not something the issues, the owner or an earlier ADR
required, except where it says so. The owner confirmed 4, 5, 6, 8, 10, 12
and 22 on 2026-12-09, as the session relayed it; each says so.

1. **"Wholly empty" is what the store lists.** Every key the `List` returns
   counts, with no allow-list: not `-check`'s `strata-check/` probes, not an
   S3 console's zero-byte folder object, not `.DS_Store`. The owner said
   "wholly empty"; an allow-list is a judgement about which objects are
   harmless that the owner did not make. The operator sees the key and can
   delete it.
2. **One `List`, no prefix, `max` 1.** One object is enough to refuse, so
   `loadOrInit` asks for one and does no paging of its own. A prefix would
   let a bucket holding only other prefixes pass. *Revised:* this
   originally said "so nothing pages". It does: `S3.List` may need several
   requests to find that one key (§10).
3. **Where the check runs.** In `loadOrInit`, on the writable not-found
   branch only, after the read of the root pointer. A bucket holding a root
   pointer pays nothing, and the read-only branch stays as ADR 0011 left it,
   with no `List` (ADR 0011 Assumption 2).
4. **A failed `List` refuses.** Failing closed costs a retry; failing open
   would create a filesystem in a bucket nobody looked at, which is #79.
   The owner confirmed it on 2026-12-09.
5. **A sentinel, `ErrBucketNotEmpty`.** ADR 0011 Assumption 8 chose none for
   its refusal, since no caller needed to tell it apart. Here #10's tooling,
   an embedder and the tests need to tell this refusal from a failed `List`
   and from ADR 0011's. Its name and text are mine. The owner confirmed it
   on 2026-12-09.
6. **The key named, and its quoting.** The first key the store lists, which
   on S3 and `Local` is the lowest in byte order: `chunks/…` sorts before
   `snapshots/…`, so a lost filesystem with data is named by a chunk. Naming
   a snapshot instead would need a second `List`. The key is quoted with
   `strconv.QuoteToASCII`, since it is bucket data printed on a terminal and
   in a log; it is not truncated, since S3 caps a key at 1,024 bytes. The
   owner confirmed it on 2026-12-09. For the commands of format 3, a
   longer key is cut, which the owner decided on 2026-12-25. ADR 0067 §7 says
   how. The code of format 2 still quotes the whole key.
7. **Nothing logged.** `New`'s other refusals log nothing either, and
   `cmd/strata` prints the error.
8. **A first mount cut short is refused afterwards.** A crash or a failed
   swap during the first commit leaves a snapshot at epoch 1 and no root
   pointer, and every later writable mount refuses the bucket until someone
   deletes that object. At `6f9e85c` the next start created a filesystem
   beside it. I took the owner's "wholly empty" literally, and did not add a
   reclaim of `initEmpty`'s snapshot on a failed first commit, nor
   recognise a bucket holding only epoch-1 snapshots: the first would not
   cover a crash, and the second is an allow-list (Assumption 1). Every
   epoch-1 snapshot holds one empty root directory, since epoch 1 is the
   commit that creates a filesystem, so deleting one loses nothing; the
   README says so. ADR 0021's reclaim already leaves a bucket empty after a
   first commit refused with 501. This consequence needed the owner's
   confirmation, and **the owner confirmed it on 2026-12-09**.
9. **A missing local directory is still created** by a writable run, and then
   gets a filesystem (ADR 0036 Assumption 8), so a mistyped path that names
   nothing still does. The owner ruled out the flag that could tell it apart.
10. **`Local.List` follows a symbolic link at its root.** Found while
    designing this, and in scope because without it the rule refuses an
    empty directory reached through a link, which ADR 0036 Assumption 9
    supports for `-read-only` and `NewLocal` already accepts. It also makes
    pruning work in such a bucket, which it never has. A link below the root
    stays unfollowed, so the change is the smallest that fixes the root.
    This went beyond the owner's decision and needed confirmation, and
    **the owner confirmed on 2026-12-09 that it is in this change**.
11. **`Local.List`'s whole walk is kept.** `Local` is the demo and test
    backend; a refusal that takes a while on a mistyped large directory
    still writes nothing, and an early exit would break `List`'s contract of
    returning the lowest keys.
12. **`BREAKING:`.** No deployment whose bucket holds a filesystem changes.
    One whose start worked before and now fails exists: a bucket shared with
    other objects in which strata created its filesystem afresh, or one whose
    first mount was cut short and which an automatic restart used to
    initialise (Assumption 8). Each needs action, so the line is marked.
    The owner confirmed the mark on 2026-12-09.
13. **A program other than strata writing between the `List` and the swap**
    is not seen (§4). A conditional write on an empty bucket does not exist
    in S3.
14. **The model's names and bounds** (§7): the member, `Start`'s value, the
    property, the action, the definition, and the three configurations'
    bounds, kept small enough for the smoke tier, are mine (the module's J12,
    J25, J26).
15. **Status.** The rule is the owner's. Assumptions 5, 6, 8, 10 and 12 were
    mine and went beyond it, 8 and 10 most of all, so the ADR was Proposed
    until the owner confirmed them, with 4, on 2026-12-09; it is Accepted
    since.
16. **Read, not run.** Both issues' accounts were checked by reading the
    code at `6f9e85c`; nothing was reproduced. `Local.List`'s behaviour at a
    symbolic link was read from Go's source and documentation, not run.
    Since then test-author's tests (`0177a16`), §8's symbolic-link items
    among them, passed on `b4e9846` in the session's run of the merge bar,
    by the session's report; I ran nothing. §3's sentence on a root that is
    a regular file is read, not run, and no test covers it.
17. **ECS.** That a LIST on Dell ECS reflects a PUT that has returned, as AWS
    documents for S3, was not established.
18. **Versioned buckets** (§4): that `ListObjectsV2` omits an object whose
    current version is a delete marker is my understanding, not a quotation
    from a primary source. If it is wrong, such a bucket is refused, which
    writes nothing. *Revised:* the outcome no longer depends on whether
    such a bucket's first page is empty, since `S3.List` follows the pages
    (§4, §10). The search that found the vendor note in *Sources* found no
    primary statement either.
19. **Pages are followed in `S3.List`.** The review offered three fixes:
    follow the pages in `S3.List`, return a typed error for an empty
    truncated page, or loop in `loadOrInit`. I chose the first, for three
    reasons. It makes `S3.List` keep the contract the interface already
    stated, and `Local.List` already kept. It fixes `pruneSnapshots` and
    `-check` at once. And it judges a versioned bucket by its keys: a typed
    error would refuse a bucket whose delete markers fill its first page,
    with an error the operator cannot act on. A loop in `loadOrInit` cannot
    page at all, because the interface does not expose a token.
20. **No `start-after` on a continuation request.** AWS's own example of a
    continuation request carries only `list-type` and the token (*Sources*).
    The page does not say what a server does with both, and the token
    already stands for the position. The SDKs, from recall and not checked,
    resend every original parameter. On AWS either works. Sending only the
    token rules out a server that restarts from `start-after` and loops.
    `prefix` is resent, because a token is issued for one listing and a
    server that dropped the prefix would list the whole bucket. `max-keys`
    is the number still wanted, so the last page is no larger than needed.
21. **Two checks on the token, and no limit on pages.** A truncated page
    with no token cannot continue, and a token that the listing has already
    sent would take it round the same pages again. Both are errors, which
    fails closed (Assumption 4). A server that invents a fresh token for
    every page is not caught. Only the caller's context ends that loop, and
    each request is bounded by the client's per-request timeout, 30 s by
    default. Since ADR 0054, that is 30 s without progress, so a request
    that keeps moving has no bound. `pruneSnapshots` runs under a 60 s context (ADR 0019 §2). `New`
    runs under `signal.NotifyContext` with no deadline
    (`cmd/strata/main.go:152` at `7a839e8`), so an interrupt or `SIGTERM`
    ends it. `-check` runs under `context.Background()` (`:149`), so only
    killing the process does. Any page limit would be a number I chose with
    nothing to derive it from, and a versioned bucket with many delete
    markers may legitimately need many empty pages. *Revised:* the second
    check first caught only a token that came back unchanged. The reviewer
    found that a server alternating two tokens looped forever. The reason
    given here, a server that invents a fresh token for every page, does not
    cover a cycle, and the callers' contexts did not bound it as this
    assumption claimed. "`New` under whatever `cmd/strata` passes" was true
    but hid that what it passes has no deadline. Step 8 now catches every
    cycle (Assumption 31).
22. **A listing with another root is an error.** ADR 0037 left this open
    (its Assumption 24 and *What this does not decide*). It reaches §1 the
    same way the finding does. A 200 with a well-formed body that is not a
    listing, such as an XHTML page from a proxy or a captive portal, reads
    as an empty bucket, and a filesystem is created. Requiring the root
    `ListBucketResult` makes it a failed `List`, which refuses. It costs one
    struct tag and uses ADR 0037's existing fixed text. It went beyond the
    reviewer's finding and needed confirmation, and **the owner confirmed
    on 2026-12-09 that it is in this change**.
23. **The two error texts** in §10 steps 7 and 8 are mine. They are fixed,
    and they quote nothing from the response, for ADR 0037's reason.
    *Revised:* step 8's text was
    `store: listing did not advance: the continuation token came back unchanged`.
    It is now
    `store: listing did not advance: the server repeated a continuation token`,
    since the check now catches a token from any earlier page, not only
    the last one. The opening `store: listing did not advance` is kept, so
    an operator who searches for it finds both texts.
24. **A `List` of several requests is not one instant.** §7's extension of
    R17 and J27 say what this costs the model. `LostSnapshotsKept` is
    argued without the single instant. The case the model lacks needs
    another strata mount deleting an object during a first mount's
    multi-page listing, and its worst outcome is §4's orphan. It is
    argued, not model-checked.
25. **Whether AWS or Dell ECS returns short or empty pages** for a bucket
    like strata's was not established. AWS documents only that a response
    may hold fewer keys than asked. The fix does not depend on it.
26. **`CHANGES`, not `BREAKING:`.** The two lines record behaviour that
    changes on `main`: pruning and `-check` on S3 no longer stop at a short
    page, and a listing with another root is now an error. Neither needs
    action from a running deployment. A deployment behind something that
    answers listings with another document now fails `New` or logs a prune
    failure where it used to proceed, and it was being misled before. The
    effect on §1's check is already covered by the `BREAKING:` line of this
    ADR.
27. **The cause is wrapped, not the `*url.Error`** (§10, *A request that
    gets no response*). Wrapping the `*url.Error` under a text without the
    URL would hide the token from the text but not from a caller who calls
    `errors.As`. ADR 0037 §3 wraps nothing for the parse error for the same
    reason. Wrapping the cause keeps what a caller could use:
    `errors.Is(err, context.DeadlineExceeded)` or `context.Canceled` when
    the context ended, and a `net.Error` whose `Timeout()` holds when the
    client's timeout fired, since `net/http` reports that timeout with an
    error that has a `Timeout` method. That second part is from recall, not
    checked against the source. What a caller loses is `errors.As` to a
    `*url.Error`, and the `Op` and `URL` fields. Nothing in the repository
    uses `errors.As` with a `*url.Error` or a `net.Error` on a store error
    (searched, not run). `client.Do` never returns a `*url.Error` whose
    `Err` is nil, since it builds one only around an error (*Sources*). So
    the format needs no case for a nil cause.
28. **The label is `GET ?list-type=2`, and it applies to every request.**
    It is the label `errorFor` already gets for a listing, so an operator
    who greps for it finds both kinds of failure. The endpoint is not
    repeated. The operator gave it, and `errorFor`'s texts do not show it
    either. The rule applies to the first request too, though at `10f2abc`
    that request's query held only the prefix and `start-after`. A key in
    `start-after` comes from a listing during a prune pass, so it is the
    server's data as much as a token is, and one rule for every request is
    simpler to review than one that depends on the query. The change is to
    error text on a path that already failed, so it gets no `CHANGES` line
    (ADR 0037 Assumption 12's reasoning).
29. **Only `List` changes in this ADR.** The URL of `Get`, `GetWithETag`,
    `GetRange`, `Head`, `Put`, `PutIfMatch` and `Delete` holds the
    endpoint, the bucket and the key, with no query. `errorFor` already
    puts that key in their error texts by design (ADR 0037 §3, `<key>`),
    so their transport errors show nothing that their other errors do not.
    The parts that are server data, a redirect's target URL and the
    `Location` text in a cause, belong to the questions ADR 0037 left open
    under *Redirects* and *`net/http`'s errors*. Moving the rule into `s.do`
    would change the text and the wrap chain of every method's transport
    error, which is beyond the finding. `(*S3).do` is not traced, but ADR
    0037 §9 lists it as a site that review checks. So whether every method
    drops the URL, and whether that rule belongs in `s.do`, is a separate
    question, proposed as an issue by the report of this revision. ADR
    0053 §4 answers it: the rule is in `s.do`, for every method.
30. **The two new tests wait for the backoff.** `s.do` retries a transport
    error three times, after 200, 400 and 800 ms. A test of this path
    therefore takes about 1.4 seconds unless it changes the retry count.
    The count is an unexported field, and the test surface does not name
    it. I chose the wait over adding that field to the surface. ADR 0037's
    tests avoided waits by using no retried status, and that is not
    possible for a transport error.

Added by the revision after the reviewer's re-check of `7a839e8`:

31. **The set replaces the equality check, with one text.** The set holds
    the token the request just sent, so `NextContinuationToken == token`
    is one case of membership. Keeping both checks would need either two
    texts for one fault or a branch whose outcome never differs. So step 8
    has one check and one text, and test item 9's first case keeps its
    script and changes only the text it expects. The set holds the tokens
    that `List` sent, which are exactly the tokens earlier pages returned,
    since every token that passes the check is sent. Take a server that
    returns the same page for the same token. Every cycle among its tokens
    is caught at the first token that repeats, whatever the cycle's length
    and wherever it starts. Such a server can keep `List` going only by
    never repeating a token, which is Assumption 21's case. The check runs
    before the repeated token is sent, so a cycle costs one request per
    distinct token plus the first, which test item 9 pins. The empty token
    never enters the set: step 7 refuses it first.
32. **No bound on pages or on memory.** The set keeps each token as
    received, a string, so it grows by one token per page. That is the
    same order as the requests already made. AWS's example token in
    *Sources* is 44 bytes, so 100,000 pages hold about 4.4 MB of tokens,
    plus the map's overhead. 100,000 pages is 10^8 keys at 1,000 a page;
    10^8 files is the scale the owner set for the redesign. Against a
    server that sends a fresh token on every page, the set grows until the
    caller's context ends, and so does the loop (Assumption 21). Storing a
    digest of each token would bound an entry at 32 bytes but not the
    number of entries, and each page's body is already read whole with no
    limit (step 2). So I did not store digests. `out` is bounded by `max`
    plus one page's keys whenever `max` is positive, which is true of every
    production caller (*Consequences*). With `max` 0, a cycle now ends at
    the repeated token. A server that sends fresh tokens with keys still
    grows `out` until the context ends. A limit on pages is still rejected,
    for the reason Assumption 21 gives. The reviewer's finding asked for
    cycle detection, not a limit, and the owner did not ask for one.
33. **Test item 14 closes connections instead of refusing a dial.** The
    reviewer's alternative was a server that takes and closes every
    connection, as item 13's does for continuation requests, and I took
    it. Item 14 still shows what it is for. The rule of *A request that
    gets no response* applies to the first request, whose query holds the
    prefix and `start-after`, and that request's error quotes neither. The
    test also now checks that every request the server saw was a first
    request, which the refused dial could not. What it no longer shows is
    a refused dial's cause, `net/http`'s `dial tcp <address>: connect:
    connection refused`, recalled and not checked. That cause names the
    address the operator gave but not the query. No test now provokes it,
    and *What the tests cannot show* says so. A dial that is refused for
    certain would need an address that no process can bind, or a transport
    the test surface does not expose. I found neither in the standard
    library that is portable and free of the race.

## Alternatives considered

- **An `-init` flag**, or a separate create command, so that no mount ever
  creates a filesystem implicitly. Ruled out by the owner. It would also
  catch a mistyped name that names nothing.
- **Refusing only a non-empty `snapshots/`**, as #79 suggested. It still
  creates a filesystem among chunks, unrelated objects and a lost
  filesystem whose snapshots a lifecycle rule removed; the owner chose a
  wholly empty bucket.
- **Pruning that deletes only its own filesystem's snapshots**, by fsid. It
  needs every pass to read every snapshot, or the fsid in the key, and a new
  filesystem would still be created and served empty over a lost one, which
  hides the loss.
- **A reclaim of `initEmpty`'s snapshot on a failed first commit**, or an
  allow-list of epoch-1 snapshots (Assumption 8).
- **A `List` on the read-only branch too**, so that ADR 0011's refusal could
  say whether the bucket is empty. Reads are allowed there, but the issue
  asked nothing of read-only mounts, and ADR 0011 keeps that branch
  read-free beyond the root pointer.
- **A marker object or bucket tag** naming the bucket as strata's, or, on
  Dell ECS, object metadata and its index. A marker must be created by
  something, which is the explicit step the owner ruled out; and a bucket
  that is empty needs no marker to be told from one that is not. ECS
  metadata search could find strata's objects, but not tell emptiness better
  than `List`, and must stay optional.
- **Excluding `strata-check/`** from the check (Assumption 1).
- **Leaving `Local.List` as it is**, and documenting that a symbolic link
  to a directory cannot hold a new filesystem (Assumption 10).
- **A typed error from `S3.List`** for an empty page that is truncated, or
  **a loop in `loadOrInit`** (Assumption 19).
- **Resending `start-after` with the token**, as the SDKs are recalled to
  do (Assumption 20).
- **A limit on pages** (Assumptions 21 and 32).
- **Keeping the check that a token came back unchanged, beside the set**,
  each with its own text (Assumption 31).
- **Cycle detection in constant memory**, such as Brent's algorithm, which
  compares each token with one saved token and saves a new one at every
  power of two. It catches every cycle of a server that returns the same
  page for the same token, but only after up to about twice as many
  requests as the pages before the cycle and in it together, from recall
  and not checked. So it sends the repeated token and more besides. The
  number of requests depends on where the powers of two fall, which makes
  the tests harder to state. The set stops at the first repeat, before
  sending it, and its memory is of the order of the requests made
  (Assumption 32). This is my judgement.
- **A set of token digests** instead of the tokens (Assumption 32).
- **A refused dial in test item 14**, by an address that cannot be bound
  (Assumption 33).
- **Weakening the contract instead**, so that `max` is only a cap and
  callers must page. Every caller would need a token the interface does not
  have. `Local` has no pages to give.
- **Accepting the token in a transport error**, and saying in §10 that such
  an error may quote the request URL. It would leave a token, which is
  server data, in the log on the most ordinary failure there is, a dropped
  connection. That contradicts ADR 0037's rule.
- **Wrapping the `*url.Error` under a text without its URL.** It keeps the
  URL within a caller's reach (Assumption 27).
- **Dropping the URL in `s.do`, for every method** (Assumption 29).

## Consequences

- A lost root pointer is reported, at every start, as a bucket that is not
  empty, and its snapshots, chunks and everything else in the bucket stay as
  they were; #10 can recover from them.
- A mistyped bucket or path that names something non-empty is refused, where
  it used to get a filesystem written into it: `-bucket ~` no longer puts
  `snapshots/` and `root` in a home directory.
- A mistyped name that names nothing still gets a new, empty filesystem.
- A first mount cut short leaves a bucket that later mounts refuse until its
  one epoch-1 snapshot is deleted (Assumption 8).
- strata keeps its bucket to itself: a filesystem cannot be created in a
  bucket that holds anything else.
- A writable start of a bucket with no root pointer costs one `List`, which
  needs `s3:ListBucket`. A credential without it already failed there, since
  S3 answers a `GET` of a missing key with 403 to a caller who may not list
  (ADR 0011 §6), and pruning already lists.
- A local bucket given as a symbolic link to a directory is listed through
  the link, and its superseded snapshots are pruned.
- Hard to change later: that creation needs an empty bucket. A later
  explicit create step can only narrow it.
- On S3, one call of `List` may cost several requests: §1's check when
  pages hold no key, a prune pass over more than 1,000 snapshots as before,
  and `List` with `max` 0, which now means every key. No production caller
  passes 0.
- A 200 listing whose body is not a `ListObjectsV2` result now fails §1's
  check, a prune pass and `-check`'s `list with prefix`, where it used to
  read as nothing (Assumption 22).

## What this does not decide

- **Recovering a filesystem whose root pointer is lost**, and tooling that
  inspects such a bucket (#10). Since 2026-12-13 the recovery is #221.
- **A read-only refusal that says whether the bucket is empty** (ADR 0011,
  *What this does not decide*).
- **An explicit create step**, which would catch a mistyped name that names
  nothing; ruled out for this release by the owner.
- **Reclaiming what a failed first commit leaves** (Assumption 8).
- **A writer that is not strata**, racing a creation (§4).
- **A root pointer deleted under a running mount**, which ADR 0022 already
  diverges at its next commit; this ADR is about `New`.
- **A server that invents a fresh token for every page** (Assumption 21).
  `List` follows it until the caller's context ends, and the set of tokens
  sent grows with it (Assumption 32). `New` ends on an interrupt or
  `SIGTERM`. `-check` ends only when the process is killed.
- **How the query is encoded.** `url.Values.Encode` writes a space as `+`.
  The signer's `canonicalQuery` decodes only `%XX` and then encodes the `+`
  as `%2B`, while a server may read the `+` as a space. A value holding a
  space would therefore be signed as one string and read as another. No
  prefix or key strata uses holds a space, and AWS's tokens are
  base64-like. A server's token that held a space would fail the request's
  signature, which is an error, not a wrong listing. Read, not run; not
  decided here, and filed as #194.
- **The transport errors of S3's other methods.** They still return
  `http.Client.Do`'s `*url.Error` as it is, with the request URL and, after
  a redirect, the URL redirected to (Assumption 29). Proposed as an issue by
  the report of the revision that added §10's *A request that gets no
  response*.

## Sources

Fetched on 2026-12-09 through a tool that summarises what it fetches, asked
for verbatim text. Each was fetched once.

- AWS, *Amazon S3 API Reference*, `ListObjectsV2`:
  <https://docs.aws.amazon.com/AmazonS3/latest/API/API_ListObjectsV2.html>.
  `max-keys`: "Sets the maximum number of keys returned in the response. By
  default, the action returns up to 1,000 key names. The response might
  contain fewer keys but will never contain more." Permissions: "You must
  have permission to perform the `s3:ListBucket` action." "For general
  purpose buckets, `ListObjectsV2` returns objects in lexicographical order
  based on their key names." "For general purpose buckets, `ListObjectsV2`
  doesn't return prefixes that are related only to in-progress multipart
  uploads." Errors: "NoSuchBucket The specified bucket does not exist. HTTP
  Status Code: 404". And, of the S3 console, "you will see an additional
  0-byte object with a key of `photos/2006/`". (*Context*; §1; Assumptions 1,
  2, 6)
- AWS, *Amazon S3 User Guide*, *Amazon S3 data consistency model*:
  <https://docs.aws.amazon.com/AmazonS3/latest/userguide/Welcome.html>. "Any
  read (GET or LIST request) that is initiated following the receipt of a
  successful PUT response will return the data written by the PUT request."
  "A process deletes an existing object and immediately lists keys within
  its bucket. The object does not appear in the listing." "Updates are
  key-based. There is no way to make atomic updates across keys." (§4;
  Assumptions 13, 17)
- AWS, *Amazon S3 User Guide*, *Deleting object versions from a
  versioning-enabled bucket*:
  <https://docs.aws.amazon.com/AmazonS3/latest/userguide/DeletingObjectVersions.html>.
  "When versioning is enabled, a simple `DELETE` cannot permanently delete an
  object." "Instead, Amazon S3 inserts a delete marker in the bucket, and
  that marker becomes the current version of the object with a new ID."
  "When you try to `GET` an object whose current version is a delete marker,
  Amazon S3 behaves as though the object has been deleted (even though it
  has not been erased) and returns a 404 error." It says nothing of
  `ListObjectsV2`, which is why Assumption 18 is an assumption. (§4)
- Go, package `path/filepath`, `WalkDir`:
  <https://pkg.go.dev/path/filepath#WalkDir>. "WalkDir walks the file tree
  rooted at root, calling fn for each file or directory in the tree,
  including root." "WalkDir does not follow symbolic links." The page says
  nothing more of a root that is itself a link. (*Context*; §3)
- Go, `src/path/filepath/path.go` at `master`:
  <https://go.googlesource.com/go/+/refs/heads/master/src/path/filepath/path.go>.
  `WalkDir` begins `info, err := os.Lstat(root)` and, without an error,
  calls `walkDir(root, fs.FileInfoToDirEntry(info), fn)`. So a root that is
  a symbolic link reaches `fn` as a non-directory and is not descended into.
  **Honesty note:** `master`, not the Go release `go.mod` names; the tool
  quoted these lines from a base64 rendering it decoded, and the file was not
  read whole. (*Context*; §3; Assumption 16)

Added by the revision of 2026-12-09, fetched that day through the same
tool:

- AWS, *Amazon S3 API Reference*, `ListObjectsV2` (the page above, fetched
  again). `continuation-token`: "`ContinuationToken` indicates to Amazon S3
  that the list is being continued on this bucket with a token.
  `ContinuationToken` is obfuscated and is not a real key." `IsTruncated`:
  "Set to `false` if all of the results were returned. Set to `true` if more
  keys are available to return. If the number of results exceeds that
  specified by `MaxKeys`, all of the results might not be returned."
  `NextContinuationToken`: "`NextContinuationToken` is sent when
  `isTruncated` is true, which means there are more keys in the bucket that
  can be listed. The next list requests to Amazon S3 can be continued with
  this `NextContinuationToken`." `KeyCount`: "`KeyCount` will always be less
  than or equal to the `MaxKeys` field." The continuation example's second
  request is
  `GET /?list-type=2&continuation-token=1ueGcxLPRx1Tr/XYExHnhbYLgveDs2J/wm36Hy4vbOwM=`,
  with no other parameter. The page says nothing of a request that carries
  both `continuation-token` and `start-after`, nor of delete markers.
  (§10; Assumptions 20, 25)
- Go, package `encoding/xml`, `Unmarshal`:
  <https://pkg.go.dev/encoding/xml#Unmarshal>. "If the XMLName field has an
  associated tag of the form "name" or "namespace-URL name", the XML element
  must have the given name (and, optionally, name space) or else Unmarshal
  returns an error." (§10 step 3; Assumption 22)
- **Secondhand.** A web search returned a summary of Cohesity NetBackup's
  S3-compatible documentation,
  <https://docs.cohesity.com/docs/netbackup/11.0/25074086-168257404-0/v156411271-168257404>.
  As the search tool summarised it: on a versioned bucket, "when results
  are truncated, key count in the results may be less than Max keys and you
  can make a follow-up paginated request". Fetching the page itself was
  refused with HTTP 403, so this is not quoted from the page. It describes a
  vendor's server, not AWS. (§4; Assumptions 18, 25)

Added by the revision after the supervisor's finding, fetched on
2026-12-09 through the same tool. Both files were read at Go's tip, not at
the `go 1.24` that `go.mod` names:

- Go, `src/net/http/client.go`: <https://go.dev/src/net/http/client.go>.
  In `Client.do`, the closure `uerr` returns
  `&url.Error{Op: urlErrorOp(reqs[0].Method), URL: urlStr, Err: err}`,
  where `urlStr` is `stripPassword(resp.Request.URL)` when there is a
  response with a request, and `stripPassword(req.URL)` otherwise. After a
  `CheckRedirect` failure, it sets `ue.(*url.Error).URL = loc`.
  `stripPassword` replaces only a password with `***` and returns
  `u.String()` otherwise, so the query is kept. The redirect errors include
  `fmt.Errorf("failed to parse Location header %q: %v", loc, err)` and
  `errors.New("stopped after 10 redirects")`. (§10, *A request that gets no
  response*; Assumptions 27, 29)
- Go, `src/net/url/url.go`: <https://go.dev/src/net/url/url.go>.
  `func (e *Error) Error() string { return fmt.Sprintf("%s %q: %s", e.Op, e.URL, e.Err) }`,
  `func (e *Error) Unwrap() error { return e.Err }`, and `Timeout` and
  `Temporary`, which ask `e.Err`. (§10; Assumption 27)

That no other error `net/http`'s transport returns as a cause quotes the
request's query is from recall of its source, not fetched. Items 13 and
14 of §10's test surface check it only for the one cause they provoke, a
connection closed without a response, on a continuation request and on a
first request. *Revised:* item 14 first provoked a refused dial
(Assumption 33).
