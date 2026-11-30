# 0032. A write is judged in the hold that applies it: Write asks the policy again there, after every wait, and a refusal there changes nothing

**Status:** Accepted
**Date:** 2026-11-30
**Issue:** #101

## Context

**The owner's decisions.** Three, as ADR 0014, ADR 0018 and ADR 0031 record
them. Nothing here claims any approval beyond them.

1. On 2026-10-10: "Otherwise, follow architect's and your own
   recommendations." So this ADR is Accepted on creation, as ADRs 0015 to
   0031 were, and its design is the architect's (Assumption 1). *Put to the
   owner* lists the judgement calls an owner is most likely to weigh
   differently, each with its alternatives.
2. Also on 2026-10-10: "We don't have any clients yet so any breaking changes
   are allowed until release." A change a client can see still gets a
   `CHANGES` line, prefixed `BREAKING:` only where a running deployment must
   act (§12).
3. On 2026-10-22, the rules CLAUDE.md carries under "State machines and
   policies", which ADR 0018 records: state with named states is a machine
   run by `internal/fsm`; a decision about whether a caller may do something
   is a pure policy in `internal/policy`; a security-relevant transition asks
   a policy; and only an ADR exempts code from any of them.

**The defect.** #101, "Write and truncate check permission before a wait, not
where they apply the change" (labels `bug`, `security`), as the session gave
its text: "Write checks permission (fs.go:1401), waits on the budget (:1413),
and then `bufferWrite` re-resolves without re-checking (:1463-1470). truncate
checks (:1612), waits for the gate (:1622), and re-resolves without
re-checking (:1635). Read does re-check (:1272-1273)." "A change can land
after a chmod that refuses it has already returned." It was found by the
architect reading the code at `8377902`, is not reproduced by a test, and is
rated low. Its one done-when: "Each check's place is decided, and any check
that a wait can overtake is repeated at the effect." It has no comments. Its
line numbers are from `8377902`; this ADR cites the code by symbol.

**What the earlier ADRs left to this one.**

- ADR 0024 §2 made `SetAttr` with a size, through `truncate`, ask every
  request twice: once holding `FS.mu` for reading before the commit gate,
  and again in the exclusive hold that applies the change, where a refusal
  applies nothing. It says this "answers #101 for `SetAttr` alone" and leaves
  `Write`'s check to #101; ADR 0014 §6 says the same. ADR 0030 §9 put the
  guard in both holds "so the guard adds nothing for #101 to move", and ADR
  0031 kept the structure, with one `OpSetTimes` asked in both holds.
- ADR 0014 §6 lists `Write`'s request as "`OpWrite` on the file, once, before
  the budget's wait, as now. Whether it is repeated where the write lands is
  #101's question", and its wiring says "Nothing else in `Write` moves
  (#101)".
- ADR 0014 §10 names `EffectAuthorized`, an invariant a spec may state:
  "every change a call makes to a file's bytes or size is one that
  `UnixAllows` allows, for that call's caller, against the file's attributes
  at the instant the change is made", and says "Under #101 it fails today".
  Its Assumption 27: that is "where a caller's right to the change is spent,
  and that is the instant #101 says the code does not check".
- ADR 0018 §5: "`Write` and `truncate` check under a read hold of `FS.mu`,
  release it, and apply their change in a later hold, after the budget's wait
  or under the commit gate (#101). The permit from that check does not carry
  over. … `Write`'s change spans two holds, since `bufferWrite` copies the
  bytes under `openFile.mu` before it takes `FS.mu` for writing to set the
  size. So the ADR of a transition tied to it says which hold carries the
  verdict, the `Fire` and the side effects, or exempts it. Whether every check
  moves to where its change lands is #101's question; this settles it only for
  a security-relevant transition."

**What the code has.** Every statement here was checked by reading the code at
`6435924`, the commit this ADR's branch was cut from, which is `origin/main`
after #181 (ADR 0031) was merged. Nothing was run (Assumption 2).

- `Write`, in `internal/blobfs/fs.go`: `mutable()` (stage A); the empty
  write's success and `vfs.ErrFBig`, then the clamp to `MaxFileSize` (stage
  B); holding `FS.mu` for reading, `resolve` (stage C) and
  `checkPerm(policy.OpWrite, c, n)` (stage D), returning a refusal before
  anything else; it releases `FS.mu`, keeping only the inode's id. It then
  waits in `f.budget.await(ctx, f.Sync)` holding no lock, which may run a
  drain, a whole `Sync` against the bucket, and may wait for another's; then
  `getOpen(id)`; then `bufferWrite(ctx, h, of, off, data)`; and, for a
  `FILE_SYNC` or `DATA_SYNC` write that `bufferWrite` accepted,
  `syncFileAndNamespace`.
- `bufferWrite` takes the file's `openFile.mu`, which a flush of the file
  holds across its uploads, so taking it is a wait of its own; holding
  `FS.mu` for reading, resolves the handle and copies the chunk list; releases
  `FS.mu`; then, holding `openFile.mu` alone, walks the chunk indices the
  write touches, fetching from the bucket, with `loadChunk`, a stored chunk
  the write covers only in part and that is not already in `of.dirty`, cut to
  its pending trim's length if it has one, and copies the write's bytes into
  `of.dirty`: into a new buffer for an index that was not there, and in place
  for one that was. Each index it fills loses its pending trim in that step.
  A fetch that fails after some bytes were taken ends the walk, and the write
  reports what it took; one that fails first returns the error. It then adds
  the charge to the budget and `of.bytes`, takes `FS.mu` for writing,
  resolves again, and, if the inode is still there, extends `n.Size`, calls
  `touchM`, `touchA` and `markDirty`; if it has gone, it releases the file's
  whole charge and resets `of.dirty` (ADR 0003 §2, site 2). It asks no
  policy. So between `Write`'s one check and the change, the call waits for
  the budget, for `openFile.mu` and for any fetch, and none of those waits is
  bounded; a `SETATTR` of the mode, the owner or the group takes `FS.mu` for
  writing alone, and so can land in any of them and return before the write's
  bytes and size land.
- `truncate` (for `SetAttr` with a size): holding `FS.mu` for reading,
  `resolve`, `setAttrRequests` and `checkGuard`, each refusal returning there;
  then the commit gate for reading, `getOpen`, `openFile.mu` and `FS.mu` for
  writing, and in that hold `resolve`, `setAttrRequests` and `checkGuard`
  again, then every change it makes: the dirty chunks dropped and their
  charge released, the trims, the unsettled mark, the chunk list, the size,
  the times and `markDirty`. Nothing changes after that hold.
- `SetAttr` without a size, `createEntry` (for `Create`, `Mkdir` and
  `Symlink`), `unlink` (for `Remove` and `Rmdir`) and `Rename` each take
  `FS.mu` for writing after stage A and B, and resolve, ask `f.perm` and make
  every change in that one hold. `Lookup`, `ReadDir` and `Access` resolve and
  ask in one hold of `FS.mu` for reading and change nothing. `GetAttr`,
  `ReadLink`, `FSStat` and `Commit` ask no policy (ADR 0014 §6).
- `Read`: holding `FS.mu` for reading, `readable` resolves and asks `OpRead`;
  for a file with no `FS.open` entry the view is taken in that hold; for one
  with an entry, `readBuffered` takes `openFile.mu`, and `FS.mu` for reading
  inside it, and `readable` resolves and asks again there, and the view is
  taken in that hold, the dirty bytes copied under the same `openFile.mu`
  (ADR 0005 §2).
- `internal/nfs` makes no decision about what a caller may do: each procedure
  calls one `vfs.FS` method, and an `UNCHECKED` `CREATE` that carries a size
  makes a second call, a `SetAttr` with that size, which asks its own
  requests in both of `truncate`'s holds.

**What this constrains.** `bufferWrite` and the doc comments of `Write`,
`bufferWrite` and `FS.perm` (§2, §3); the doc comments of `vfs.FS.Write` and
`vfs.FS.SetAttr` (§7); ADR 0003 §2 and ADR 0014 §6 and §10 and ADR 0018 §5,
by cross-reference (§10); `docs/vocabulary.md`'s `EffectAuthorized` (§9);
`docs/tla/trace.tsv`'s row for `FS.bufferWrite`, after coder's commit (§9);
and the tests of `internal/blobfs` (§11). `internal/policy`, `internal/fsm`,
`internal/nfs`, the bucket's format, the flags and every policy's verdict are
unchanged.

## Decision

### 1. Where every check is made

Each call path of `internal/blobfs` that asks `f.perm` was read for a wait or
a released lock between its check and its effect. The effect of a call that
changes something is the first change any other call can observe; the effect
of a call that changes nothing is the view it answers from.

| Call | Checked | A wait between check and effect? | Decision |
|---|---|---|---|
| `Write` | stage D, holding `FS.mu` for reading, before the budget's wait | yes: the budget, `openFile.mu`, a fetch | asked again where the write lands (§2) |
| `SetAttr` with a size (`truncate`) | the pre-check, and again in the exclusive hold that applies it | none after the second check | unchanged (§4) |
| `SetAttr` without a size | in the hold that applies it | none | unchanged |
| `Create`, `Mkdir`, `Symlink`, `Remove`, `Rmdir`, `Rename` | in the hold of `FS.mu` for writing that applies the change | none | unchanged |
| `Read` | step 1, and again in step 2 for a file with an `FS.open` entry, in the hold its view is taken in | none after the check that counts | unchanged (§5) |
| `Lookup`, `ReadDir`, `Access` | in the one hold of `FS.mu` for reading they answer from | none | unchanged |
| `GetAttr`, `ReadLink`, `FSStat`, `Commit` | no policy | — | unchanged |

`Write` is the only path with a gap. The mount gate, `mutable()`, which
judges the mount and not the caller, is decided in §6.

### 2. `Write` asks `OpWrite` twice, and the second answer is the one that counts

**The pre-check stays.** `Write` asks `OpWrite` at stage D as it does at
`6435924`, holding `FS.mu` for reading, before the budget's wait, and returns
a refusal there unchanged. So a caller `Write` would refuse never waits on the
budget, never runs a drain and opens no buffer, as ADR 0003 §4's *Paths that
never wait* requires and `TestBackpressurePathsThatNeverWait` pins. The permit
it gives does not carry over (ADR 0018 §5).

**The check that counts** is a second `OpWrite`, asked in `bufferWrite`'s hold
of `FS.mu` for writing, after every wait the call makes, with `Caller` the
call's and `Object` `objectOf(n)` for the inode as it stands in that hold.
`bufferWrite` takes the caller:

```go
func (f *FS) bufferWrite(ctx context.Context, c vfs.Caller, h vfs.Handle, of *openFile, off uint64, data []byte) (int, error)
```

and keeps its name and its `TLA+: docs/tla/CommitProtocol.tla Mutate` line.
It runs in these steps, holding the file's `openFile.mu` throughout, taken at
its start and released by `defer`, as now:

1. **The chunk list.** Holding `FS.mu` for reading: resolve the handle and,
   if it resolves, copy the chunk list, as now (ADR 0003 §4: the list is read
   after the wait, under `openFile.mu`). Release `FS.mu`.
2. **The staging walk**, holding `openFile.mu` alone, no `FS.mu`. For each
   chunk index the write touches, in increasing order:
   - an index present in `of.dirty` is left as it is: nothing is copied into
     its buffer yet;
   - for an index absent from `of.dirty`, build a new buffer of capacity the
     chunk size that no other call can reach: empty for an index the write
     covers whole or one past the end of the chunk list, and otherwise a copy
     of the stored chunk fetched with `loadChunk`, cut to its pending trim's
     length if the index has one (ADR 0006 §4; ADR 0004 §3); then copy the
     write's bytes for that index into it, extending it with zeros as now.

   A fetch that fails ends the walk at its index. If no index before it was
   walked, `bufferWrite` returns the fetch's error, having changed nothing and
   asked nothing more. Otherwise the call goes on with the bytes before that
   index, as now, and reports that many. An inode that did not resolve in step
   1 has no walk: the call goes on with every byte, as now.
3. **The verdict**, holding `FS.mu` for writing. Resolve the handle again.
   - If it no longer resolves, the inode has gone since `Write`'s checks:
     release the file's whole charge with `of.bytes.Swap(0)`, reset `of.dirty`
     to an empty map, mark nothing, and return the count step 2 left, with
     nil, as now (ADR 0003 §2, site 2; §4, *If the inode goes away*). No
     policy is asked: there is no object, and nothing is changed.
   - Otherwise ask `f.perm` for `OpWrite`, `Object` the inode as it now
     stands. A refusal returns that error, unchanged, with a count of 0: the
     buffers step 2 built are dropped, and nothing in `of.dirty`,
     `of.pendingTrim`, `of.bytes`, the budget, the inode or the namespace has
     changed.
   - A permit is the verdict that counts. In the same hold: put each buffer
     step 2 built into `of.dirty` at its index, and delete that index's
     pending trim, so no index is in both maps (ADR 0006 §2, I1); add the
     call's charge, the sum of those buffers' capacities, to the budget and
     then to `of.bytes` (ADR 0003 §2's ordering); extend `n.Size` to cover the
     write; `touchM` and `touchA`; and `markDirty`.
4. **The in-place copies**, holding `openFile.mu` alone, after `FS.mu` is
   released, only after a permit: copy the write's bytes for each index step
   2 left as it was into that index's buffer, extending its length with zeros
   as now. This step makes no store call, takes no lock, waits for nothing,
   cannot fail, and changes no buffer's capacity, so it changes no charge.

`Write` then returns as now: a refusal from step 3 as `(0, 0, err)`, before
any sync, so a refused `FILE_SYNC` write syncs nothing; and otherwise the
count, syncing first for a stable write.

**Why the hold of step 3 is where the write is made.** Every other call sees a
write's change either in the inode or in the file's buffers. The inode's size
and times, the namespace's dirty mark and the budget's charge change only in
step 3's hold. A file's buffers are read and changed only holding its
`openFile.mu` (ADR 0005 §3, invariant 1, for changes; `readBuffered`,
`flushOpen`, `truncate` and `bufferWrite` each read them holding it), and
`bufferWrite` holds that lock from before step 1 until after step 4. So no
call can see the state between steps 3 and 4: a reader of the size alone sees
the write whole from step 3's hold, and a reader of the bytes waits until step
4 is done. The write is therefore made, for every other call, at the instant
of step 3's hold, which is where its verdict is given, and a `SETATTR` that
takes `FS.mu` for writing either precedes that hold, and is the attributes the
verdict reads, or follows it, and finds the write already made. This is the
one hold ADR 0018 §5 asks of a transition tied to `Write`'s change: since this
ADR, its verdict and every change another call can observe are in step 3's
hold of `FS.mu` for writing.

**Why the in-place copies come after the verdict and outside `FS.mu`**
(Assumption 4). A copy into a buffer already in `of.dirty` overwrites bytes in
place, which a refusal could not take back without saving them first. Made
after the verdict it needs no undo. Made outside `FS.mu` it keeps the
exclusive namespace hold independent of how many bytes the call copies, as
ADR 0005 §4 keeps `Read`'s, so a `WRITE` of 1 MiB holds no reader or
namespace change behind a copy of 1 MiB. Copies into new buffers are made in
step 2 for the same reason; only pointers move in step 3.

**Why no third check before the walk** (Assumption 5; *Put to the owner*,
3). A caller who loses permission during the budget's wait still walks, and
may fetch up to two chunks, the first and last the write covers in part,
before step 3 refuses it. That costs I/O, which the caller's earlier permit
already let it ask for, and changes nothing. A third request in step 1 would
save that I/O in a case only a concurrent `SETATTR` makes, and add a request
to every write.

### 3. What a write refused where it lands leaves, and the order of errors

**What it leaves.** Nothing another call can see: no byte of the file, no
buffer in `of.dirty`, no pending trim dropped, no charge, no size, no time,
no dirty mark and no change count. It may leave what an allowed call that
failed later leaves: the `FS.open` entry `getOpen` made, holding nothing,
which ADR 0005 §3's invariants allow and `flushOpen` returns early on; a
chunk its walk fetched, in the cache, which a caller may not read through it;
and a drain its wait ran, which committed other calls' changes. It is not
logged (ADR 0018 §5, *Logs*).

**The error.** The policy's, unchanged: for `Unix()`, `vfs.ErrAcces`, which
is `NFS3ERR_ACCES`, the same error a call made after the change of mode,
owner or group gets at its pre-check. `vfs.ErrIsDir` and `vfs.ErrInval`
cannot arise there: they read the object's type, which no call changes, and
the same inode passed them at the pre-check. A write refused where it lands
reports a count of 0, as a refusal at stage D does.

**The order of errors**, ADR 0029 §2's table for `Write` with what follows
stage D:

| Stage A | Stage B | Stage C | Stage D | The wait | The fetch | Stage D again |
|---|---|---|---|---|---|---|
| `ErrROFS`, or a diverged mount's `ErrStale` | the empty write's success; `ErrFBig` | `ErrBadHandle`, `ErrStale` | `ErrIsDir`, `ErrInval`, `ErrAcces` | the drain's error, `errDrainPanicked`, or `ctx.Err()` (ADR 0003 §4) | a store's error, only when no byte before it can be written | `ErrAcces`, for `Unix()` |

A handle whose inode has gone by step 3 is not an error, as ADR 0003 §4 has
it. A stable write's sync error, after a write that landed, is as before.

### 4. `truncate`, and so every `SetAttr` with a size, needs nothing moved

Read at `6435924`, `truncate` asks every request of ADR 0024 §2's list, and
compares the guard, twice: in its pre-check holding `FS.mu` for reading, so a
call it would refuse takes no gate and opens no buffer; and again in its hold
of the commit gate for reading, `openFile.mu` and `FS.mu` for writing, before
its first change, with every change it makes in that hold and none after it.
So the check that counts is in the hold that applies the change, and a
refusal there applies nothing (ADR 0024 §2, steps 2 and 4; ADR 0030 §2; ADR
0031 §4). Nothing a wait can overtake lies between that check and the change:
the gate, the file's lock and `FS.mu` are all taken before it. This ADR
confirms ADR 0024's answer and changes nothing in `truncate` or `SetAttr`.

### 5. `Read` needs nothing moved

`Read` changes nothing, so its effect is the view it answers from. For a file
with no `FS.open` entry the view is taken in step 1's hold, the one the check
is made in. For one with an entry, step 2 asks again in the hold the view is
taken in, holding `openFile.mu`, under which the dirty bytes it copies cannot
change, and step 3 fetches chunks whose content cannot change (ADR 0005 §2,
§5). A `SETATTR` that lands after step 2's hold finds the view already taken,
of an instant at which the caller could read the file. Nothing moves.

### 6. The mount gate stays where it is

`mutable()` is read at stage A, holding no lock, in every method that changes
something, and a commit can diverge the mount between that read and the
change: in `Write` the drain the call itself runs is such a commit. This ADR
does not repeat it at the effect (*Put to the owner*, 2):

- It decides nothing about a caller. It is the mount's gate, exempt from the
  policy rule's "in `internal/policy`" as E11 (ADR 0018 §4), and #101's
  checks are the caller's.
- Its one transition, `Diverge`, only narrows, and no caller causes it, so it
  fails safe (ADR 0018 §5). A change a diverged mount accepts reaches no
  bucket: a commit checks the mode again under `FS.mu` before it writes
  anything (ADR 0013 Assumption 9), so an `UNSTABLE` write accepted then is
  lost as any unstable write may be, and its client's `COMMIT` fails. A
  read-only mount is read-only from `New` on.
- ADR 0013 Assumption 9 already records the read before the hold and why the
  model may fold it into `Mutate` (R3).

The other checks a `Write` makes before its wait read the arguments and
`maxFileSize`, which New fixes (ADR 0007 §4, §7), so no wait can overtake
them; the type that `Unix()`'s rows read never changes for an inode.

### 7. The `vfs` contract

`vfs.FS.Write`'s doc comment gains a paragraph, after the one on `ErrIsDir`
and `ErrInval`:

> Write judges whether c may write the file against the file as it stands in
> the step that applies the write, not only as it stood when the call began.
> A Write that waits, for buffer space or for the file's stored contents, and
> meanwhile loses permission to write the file, by a change to its mode, owner
> or group, fails as a call made after that change would, with ErrAcces where
> its mode excludes c, and writes no byte and changes neither the file's size
> nor its times. A Write that c may not make when it begins fails without
> waiting.

`vfs.FS.SetAttr`'s doc comment gains a sentence, after ADR 0024 §2's
sentence that it applies all of `sa` or none:

> Whether c may make each change is judged against the object as it stands
> in the step that applies sa.

No method's signature changes, and nothing else in `internal/vfs` does.

### 8. The rules: a policy, no machine, no exemption

**Who may write is a policy**, as before: both requests go to `f.perm`, as
`OpWrite`, built by `objectOf` from the inode as it stands at each. No check
of what a caller may do is made outside `f.perm`, and no inline one is added.

**No state machine.** No named state is added or moves. The buffers staged in
step 2 are values no other call can reach, not a state; `of.dirty` and
`of.pendingTrim` stay E4 and the dirty flag E13 (`docs/adr/exemptions.md`),
whose reasons this ADR does not touch. No transition is added, and `Write`'s
change ties to none, so ADR 0018 §5's link adds nothing; if one is ever tied
to it, step 3's hold is the hold that carries its verdict, its `Fire` and its
side effects (§2).

**No exemption** is granted, restated or revoked, and `docs/adr/exemptions.md`
does not change. The pre-check before the wait (§2) and the mount gate's place
(§6) are placements, which none of the three rules governs.

### 9. `EffectAuthorized`, the model and the trace

**`EffectAuthorized`.** Since this ADR the code is meant to hold it: `Write`
asks the policy in step 3's hold, which is the instant its change is made for
every other call (§2), and `truncate` in the hold that makes its change (§4);
no other call changes a file's bytes or size. `docs/vocabulary.md`'s entry
replaces "Under #101 it fails today" with that, and ADR 0014 §10 gains a
sentence. It stays reserved: no spec states it. FileData, the spec ADR 0014
§10 names for it, is not written, and ADR 0013 §1 gives permission rules to
exhaustive tests of the policy and to review, so no module is added for it
here (Assumption 9). If FileData is written and states it, the action for a
write's change conjoins `UnixAllows` with the change in one step, as ADR 0018
§5's *Specs* has it for a transition.

**The model.** `docs/tla/CommitProtocol.tla`'s `Mutate` is the change itself,
under `FS.mu` for writing, and no module models a permission or a refusal; a
write refused in step 3 is no step of `Mutate`, as a call the policy refuses
is not (ADR 0028 §9). No action, `Fixes` member, configuration, property or
row of `docs/tla/manifest.tsv` changes, and nothing under `docs/tla/` changes
with this ADR's commit, which has no commit of coder's to read.

**The trace.** `docs/tla/trace.tsv` names `FS.bufferWrite` (row 17, `Mutate`,
`openFile.mu, then FS.mu (write)`, decided by ADR 0003 section 3 and ADR 0024
section 1), and coder's commit edits it, its signature included. That is ADR
0013 §8's refactor of traced code, so a pass after coder's commit, made by the
architect on this branch, reads the row against it. The pass is expected to
find the row's `locks` standing, since `bufferWrite` still holds `openFile.mu`
throughout and takes `FS.mu` for reading for its chunk list and for writing
for the change, and `Mutate`'s `markDirty` is in that hold; to add `ADR 0032
section 2` to its `decided`, since §2 decides that the verdict is in that
hold; to find `FS.truncate`'s row standing, since coder's commit does not edit
`truncate`; and to move the module's `Checked against` line,
`docs/tla/README.md`'s statement of it and `docs/vocabulary.md` V3's to
coder's commit. Those edits make `bash scripts/tla.sh full` due on the PR
under CLAUDE.md's merge bar; the module's actions do not change, so TLC's
outcome cannot differ from the run that calibrated its rows (Assumption 10).

### 10. Cross-references

Under `docs/adr/README.md`'s rule for a part a later ADR replaces, each with a
`Revised` line, cross-references only, and one sentence:

- **ADR 0003 §2**: site 1 charges "after the loop exits … and before site 2's
  check, still under `openFile.mu`"; since this ADR the charge is added in
  `bufferWrite`'s hold of `FS.mu` for writing, after the resolve there finds
  the inode and the policy allows the write, so a write that finds its inode
  gone there, or is refused, charges nothing, and site 2 has no charge of the
  call's own to release. The table gains a row in effect: a `Write` refused
  where it lands changes `DirtyBytes()` by 0. The property site 1's text
  protects, that no charge lands on buffers nothing will flush, holds, since
  site 5 runs under `FS.mu` for writing and cannot come between that resolve
  and the charge.
- **ADR 0014 §6**: `Write` asks `OpWrite` twice, the second time in
  `bufferWrite`'s hold of `FS.mu` for writing after every wait, which is the
  check that counts; and **§10**: `EffectAuthorized` no longer fails under
  #101.
- **ADR 0018 §5**: `Write`'s verdict, and every change it makes that another
  call can see, are in one hold of `FS.mu` for writing in `bufferWrite`, which
  is the hold a transition tied to its change would use.

ADR 0005 is not revised: its invariant 1 and its §4's account of what
`openFile.mu` is held for stay true, and §2 relies on them. ADR 0006 §4 is
not revised: an index a write fills loses its trim "when the buffer is
stored", which is step 3's hold. ADR 0024's, ADR 0025's, ADR 0026's, ADR
0027's, ADR 0028's, ADR 0029's, ADR 0030's and ADR 0031's statements that
#101 is left open are the record of their scope and are not revised; nor is
ADR 0030 Assumption 14's miscount, which ADR 0031 §10 records and this ADR
does not touch. `docs/DESIGN.md`'s section 16 and `docs/adr/README.md`'s index
each gain this ADR's row.

### 11. The test surface

Every name is spelled as in Go. test-author cannot read the non-test files of
`internal/blobfs`, `internal/nfs` or `internal/policy`, so what a test may use
is here, in `internal/vfs/vfs.go`, in the ADRs it cites, or in a `_test.go`
file. This ADR adds no name a test uses, so every package builds on this
ADR's commit with `blobfs` as it is at `6435924`, and a red run can be taken
on the branch.

**`internal/blobfs`**, in one new file, `internal/blobfs/write_effect_test.go`
(package `blobfs`), with helpers of its own prefixed `we32`. Nothing sleeps;
the only polling is `bpWaitParked`'s and `btEventually`'s, as their tests use
them; nothing runs in parallel; every call that could hang runs in `bpGo` or
`uc43Go` and is waited for under `btHangBound` or `uc43Bound`. `FS.perm` is
written only by E1 and E2, once, right after `New` returns and before any
other call on the FS (ADR 0014 §11, W1), and every call made under a policy
that allows more than `Unix()` is a `Write`, `Read`, `GetAttr` or `SetAttr` of
a regular file, or a `Create`, `Lookup` or `Remove` in a directory (ADR 0014
§11's safety rule).

Facts a test may rely on, beside ADR 0024 §7's, ADR 0003 §4's and ADR 0006
§8's:

- a `SetAttr` that sets no size holds `FS.mu` for writing alone, and returns
  while a `Sync` is held in a store call, while another `Write` waits on the
  budget and while a `Write` to the same file is held in a chunk fetch;
- a `Write` that must fill, in part, an index absent from `of.dirty` and
  present in the stored chunk list fetches that chunk with a store `Get` of
  its key, unless this FS's cache holds it, and does so after the budget's
  wait and before it applies anything; a fresh mount's cache is empty;
- `Unix()` lets a regular file's owner and root write it whatever its mode
  (ADR 0025), and anyone else by the mode's class bits; `vfs.ErrNXIO` is a
  status no row of `Unix()` returns.

The tests:

- **E1. `Write` asks `OpWrite` before its wait and again where it lands**
  (`TestAWriteAsksOpWriteBeforeItsWaitAndAgainWhereItLands`; §2, §3). On
  `sp24Mount` with an `sp24Recorder` refusing nothing, `sp24File` makes
  `f.bin` with 100 bytes. `F` is `{Type: vfs.TypeReg, Mode: 0o644, UID: 501,
  GID: 20}`. Each call is `testCaller`'s, the recorder reset to -1 before it:
  - `Write` of 10 bytes at 0, `vfs.Unstable`: returns `(10, vfs.Unstable,
    nil)` and asks exactly `[OpWrite on F, OpWrite on F]`, each with `Caller`
    `testCaller`, and `Entry`, `Replaced` nil and `Advisory` false (as
    `pwWantW2Requests` checks);
  - the same with `vfs.FileSync`: `(10, vfs.FileSync, nil)` and the same two;
  - `Write` of no bytes at 0: `(0, vfs.FileSync, nil)` and no request;
  - `Write` of 1 byte at `MaxFileSize()`: `vfs.ErrFBig` and no request;
  - `Write` of 10 bytes through `vfs.Handle{1, 2, 3}`: `vfs.ErrBadHandle` and
    no request;
  - `testCaller` creates `gone.bin` in the root and removes it, keeping the
    handle; `Write` of 10 bytes through it: `vfs.ErrStale` and no request.

  Then, on a separate bucket: `cwSeed` commits `w.bin`, 1000 bytes `seed`,
  mode `0o644`; `bpNew` mounts it afresh behind a `bpStore`, with limit 0,
  and `FS.perm` is set to a second recorder, refusing nothing, before any
  other call; `bpLookup` finds `w.bin`. A `bpHook` with `key` `cwKey(seed)`, an
  `entered` channel and a `newBTGate` gate is armed with `setGet`.
  The recorder is reset to -1; `testCaller`'s `Write` of 50 bytes at 100
  starts in `bpStartWrite`; `bpWaitEntered` waits for the fetch; `bpRemove`
  removes `w.bin`; the gate opens. The `Write` returns `(50, vfs.Unstable,
  nil)`, as ADR 0003 §4 has a write whose inode goes while it buffers, and of
  the requests the recorder holds, exactly one has `Op` `OpWrite`, on
  `{TypeReg, 0o644, 501, 20}` with `Caller` `testCaller`: the inode had gone
  by the hold that would ask the second (§2, step 3). The recorder also holds
  the `Remove`'s own `OpRemoveEntry`, which the test does not check.
- **E2. A write refused where it lands leaves the file as it was**
  (`TestAWriteRefusedWhereItLandsLeavesTheFileAsItWas`; §2, §3; the issue's
  done-when). Built as ADR 0024 §7's S7 is
  (`TestARefusalInTheExclusiveHoldLeavesTheFilesBuffersAndTrim`): on
  `sp24Mount` with an `sp24Recorder` refusing nothing, `sp24File` makes
  `f.bin` with 6000 bytes `p` and commits it; `testCaller` writes 100 bytes
  `q` at 0, `vfs.Unstable`, and sets `Size` 5000, so index 0 is buffered and
  index 1 has a pending trim; `b1` is `q` followed by `p[100:5000]`, which a
  Read of the whole file must return; `s1` is `bpSnapshot` of the file's
  `openFile`, with indices `[0]` and 1 pending trim; `FS.dirty` is true and
  `c1` is `FS.changes`. Then, for each case, `a` is `GetAttr` of `f.bin` read
  just before it, the harness's record is marked, the recorder is reset to
  refuse index 1, and `testCaller`'s `Write` is made:
  1. 10 bytes at 50, `vfs.Unstable`: into the buffered index 0, in place;
  2. 10 bytes at 4596, `vfs.Unstable`: into index 1, below its trim, which
     would fetch the stored chunk and drop the trim;
  3. 10 bytes at 5000, `vfs.Unstable`: at the end, which would extend the
     file to 5010;
  4. 4096 bytes at 8192, `vfs.Unstable`: a whole new index past the end,
     which would extend the file to 12288;
  5. 10 bytes at 50, `vfs.FileSync`: in place, and a stable write.

  After each: the call returned a count of 0 and an error `==` `vfs.ErrNXIO`,
  the policy's refusal unchanged; the recorder holds exactly `[OpWrite on F,
  OpWrite on F]`, `F` as in E1; `sa24Diff(a, GetAttr)` is empty, size 5000;
  `FS.dirty` is true and `FS.changes` is `c1`; `bpSnapshot` equals `s1` in
  `bytes`, `caps` and `pending`; the harness recorded no call other than a
  `Get` of a chunk key since the mark (so no `Put`, `Head`, `PutIfMatch` or
  `Delete`, and for case 5 no sync); and, last, a Read of the whole file
  returns `b1`. Then a `Sync` returns nil, and a remount of the inner store
  reads `b1`, size 5000. The control, on the first mount, the recorder
  refusing nothing: `testCaller`'s case 1 returns `(10, vfs.Unstable, nil)`
  with the same two requests, and a Read of 100 bytes at 0 returns `q[:50]`,
  the ten bytes, `q[60:]`.
- **E3. A chmod while a write waits for the budget refuses it**
  (`TestAChmodWhileAWriteWaitsForTheBudgetRefusesIt`; §2; the issue's case).
  `bpBlockDrain(t, quietLog(), setup)`, with `setup` making, as
  `testCaller`, `t.bin` with mode `0o666`, writing 100 bytes `seed` at 0
  with `bpMustWrite` and committing with `bpMustSync`. Two subtests, each on
  its own `bpBlockDrain`:
  - **refused**: `sa24Other`'s `Write` of 10 bytes at 10, `vfs.Unstable`,
    starts in `bpStartWrite`; `bpWaitParked` sees it park (so it passed its
    pre-check: `0o666` gives the other class write); `testCaller`'s `SetAttr`
    of `t.bin` with `{Mode: 0o644}` returns nil while it is parked; `before`
    is `bpGetAttr` of `t.bin` then, and the test fails its setup if the
    `Write` has already returned. `b.release(t)`. The `Write` returns a count
    of 0 and an error `==` `vfs.ErrAcces`. Then `sa24Diff(before, bpGetAttr)`
    is empty, size 100; `bpWantFile` reads `seed`; `bpSnapshot` of `t.bin`'s
    `openFile`, `bpMustOpen` by its `FileID`, has no buffer, `bytes` 0 and no
    pending trim; and `bpCheckAccounting` holds. `FS.changes` is not
    checked: writer A's drain and its own write change it.
  - **control**: the same, but the `SetAttr` sets `{Mode: 0o646}`, which
    keeps the other class's write. The `Write` returns `(10, vfs.Unstable,
    nil)`, and `t.bin` reads `seed[:10]`, the ten bytes, `seed[20:]`.
- **E4. Permission lost while a write fetches refuses it**
  (`TestALostPermissionWhileAWriteFetchesRefusesIt`; §2, step 3; Assumption
  5). Built as `TestBackpressureWriteRacingUnlinkReleases` is: `cwSeed`
  commits `t.bin`, 1000 bytes `seed`, with the subtest's mode; `bpNew` mounts
  it afresh behind a `bpStore`, limit 0; `bpLookup` finds it; a `bpHook` with
  `key` `cwKey(seed)`, `entered` and a `newBTGate` gate is armed with
  `setGet`. The writer's `Write` of 50 bytes at 100, `vfs.Unstable`, starts in
  `bpStartWrite`, and `bpWaitEntered` waits for its fetch. Then the change
  below returns nil while the fetch is held, `before` is `bpGetAttr` of
  `t.bin`, and the gate opens. Subtests:
  - **chmod**: mode `0o666`, writer `sa24Other`, change `testCaller`'s
    `SetAttr` `{Mode: 0o644}`: the `Write` returns a count of 0 and an error
    `==` `vfs.ErrAcces`;
  - **chown**: mode `0o444`, writer `testCaller`, who owns it and so may
    write it (ADR 0025), change `sp24Root`'s `SetAttr` `{UID: 0}`: the same,
    since `testCaller` is then judged by the group bits of `0o444`;
  - **control**: mode `0o666`, writer `sa24Other`, change `testCaller`'s
    `SetAttr` `{Mode: 0o646}`: `(50, vfs.Unstable, nil)`, and `t.bin` then
    reads `seed[:100]`, the 50 bytes, `seed[150:]`.

  After each refused subtest: `sa24Diff(before, bpGetAttr)` is empty, size
  1000; `bpWantFile` reads `seed` (for the chown subtest through a handle
  read by `testCaller`, who may still read a `0o444` file); `DirtyBytes()` is
  0; `bpSnapshot` of the file's `openFile` has no buffer, `bytes` 0 and no
  pending trim; and after a `bpMustSync`, `bpWantRemount` reads `seed`. A
  backend that asked again only before its fetch, in step 1's hold, passes
  E3 and fails E4.

**Existing tests.** None changes. In particular:

- ADR 0014 §11's W2 (`TestEveryMethodAsksThePolicyAndStopsAtItsRefusal`)
  keeps its row for `Write` refused at index 0, which asks one `OpWrite`;
  no row of it, of W3 to W5, of S4 to S7, or of any other test, pins how many
  requests an allowed `Write` makes;
- ADR 0003's tests stand: `TestBackpressurePathsThatNeverWait` pins the
  pre-check, which stays; `TestBackpressureWriteRacingUnlinkReleases` and
  `TestBackpressureParkedWriteToRemovedFile` pin the gone inode, which §2's
  step 3 keeps; `TestBackpressureChunkListReadAfterWait` pins the chunk list
  read under `openFile.mu` after the wait, which step 1 keeps. F17's doc
  comment quotes ADR 0003 §2's site 1 as written, which §10 revises in where
  the charge is placed but not in the property F17 checks, so it may stay.

**Red run.** On this branch, at test-author's commit, so with `blobfs` as at
`6435924`:
`go test -race -count=1 -run '^Test(AWriteAsksOpWriteBeforeItsWaitAndAgainWhereItLands|AWriteRefusedWhereItLandsLeavesTheFileAsItWas|AChmodWhileAWriteWaitsForTheBudgetRefusesIt|ALostPermissionWhileAWriteFetchesRefusesIt)$' ./internal/blobfs/`.
By this ADR's reading it must fail:

- E1 at its first two calls, which ask one `OpWrite` where two are wanted;
  its four calls that ask nothing, and its removed file, which asks one, pass;
- E2 at every case: the call returns its count and nil, asking one `OpWrite`,
  and the file changes (case 1 and 5 its bytes; case 2 its trim and buffers;
  cases 3 and 4 its size); case 5 also syncs;
- E3's refused subtest: the `Write` returns `(10, vfs.Unstable, nil)` and
  `t.bin` changes; its control passes;
- E4's chmod and chown subtests the same way; its control passes.

After coder's change all four must pass, and so must every existing test.

**What only review can show.** That nothing in `of.dirty`, `of.pendingTrim`,
`of.bytes`, the budget or the inode changes before step 3's verdict; that
step 4 copies only into buffers that were in `of.dirty` before the call took
`openFile.mu`, after a permit, and changes no capacity; that step 3's hold
makes no store call; that no lock order changes; and the doc comments.

### 12. `CHANGES`

One line, for the session to record, with no `BREAKING:`: no running
deployment needs to act, and the owner allows breaking changes before the
first release anyway (*Context*, decision 2).

> A WRITE that has to wait, for buffer space or for a chunk of the file to be fetched, is judged by the file's permissions as they stand when it is applied, so one whose caller loses write permission meanwhile, by a change of the file's mode or owner, is refused with NFS3ERR_ACCES and changes nothing, where before it was applied after the change had returned.

## Assumptions

1. **Accepted on creation**, under the owner's decision 1 of 2026-10-10, as
   ADRs 0015 to 0031 were. The judgement calls are listed under *Put to the
   owner*.
2. **Read, not run.** Every statement about the code is from reading it at
   `6435924` in the main checkout, on the branch
   `issue101-check-at-effect` with a clean tree. No test was run. The issue's
   text is as the session pasted it; its line numbers were from `8377902`.
3. **The effect is the first change another call can observe** (§1). The
   issue says "the effect" without defining it. For a call that changes
   nothing, it is the view the call answers from. This is also how §2 reads
   `EffectAuthorized`'s "the instant the change is made".
4. **The verdict in the hold, the in-place copies after it** (§2). Chosen
   over copying every byte in the hold (*Alternatives considered*), which
   would hold `FS.mu` for writing across up to 1 MiB of copying per `WRITE`,
   against ADR 0005 §4's reason for keeping `Read`'s copy out of it; and over
   undoing a refused write's copies, which costs a save of every overwritten
   byte on every write and puts an undo on the path that keeps acknowledged
   data. It rests on two facts read in the code: every read and change of a
   file's buffers holds its `openFile.mu`, and every buffer in `of.dirty` has
   a capacity of at least the chunk size, since every one is made with that
   capacity and none is regrown, so a write within one index never needs more
   and step 4 changes no capacity.
5. **Two requests, not three** (§2). Not asked for. A third, before the walk,
   would only save the fetches of a caller who lost permission while it
   waited.
6. **A fetch error with nothing to write comes before the second request**
   (§2, step 2; §3). As at `6435924`, such a call returns the fetch's error
   and changes nothing, so it needs no verdict. The other order would answer a
   caller who lost permission and whose fetch failed with `ErrAcces` rather
   than the store's error; either changes nothing.
7. **A gone inode still succeeds, asking nothing** (§2, step 3). ADR 0003 §4's
   rule, kept: there is no object to ask about and nothing changes.
8. **The mount gate is not repeated** (§6). Not asked for by the issue, whose
   checks are permission checks; the issue's done-when, read literally,
   covers any check a wait can overtake, which is why it is decided here and
   put to the owner.
9. **No TLA+ for `EffectAuthorized`** (§9). ADR 0013 §1 gives permission
   rules to tests and review; FileData is not written.
10. **The trace pass's outcome is predicted, not made** (§9). This ADR's
    commit touches nothing under `docs/tla/`. The pass is made after coder's
    commit, and this ADR is revised to record it.
11. **The `vfs` wording** (§7). "the step that applies the write" follows ADR
    0030 §1's and ADR 0031 §1's "the step that applies sa". The `SetAttr`
    sentence states what ADR 0024 §2 already does; it is added so that the two
    methods' contracts read alike.
12. **Test values.** The modes `0o666`, `0o644`, `0o646` and `0o444`; the
    offsets, lengths and sizes of E1 to E4; `sa24Other` as the writer who
    loses permission; `vfs.ErrNXIO` as the recorder's refusal, as W2 and S7
    use it. None is a requirement.
13. **`CHANGES`** (§12). The behaviour is visible to a client: a `WRITE`
    that used to succeed after a `SETATTR` had taken its permission away is
    now `NFS3ERR_ACCES`. No running deployment acts on it, so no
    `BREAKING:`.
14. **The RFC is read through a summarising tool** (*Sources*): one sentence
    of RFC 1813 §4.4 was returned quoted, and the rest summarised. No
    decision rests on it alone.

## Put to the owner

Each is decided here as recommended, under decision 1, pending the owner's
word.

1. **Where a write's verdict sits** (§2). (a) In `bufferWrite`'s hold of
   `FS.mu` for writing, after every fetch, with copies into new buffers made
   before it and copies into buffers already dirty made after it, under the
   file's lock — recommended, and decided here. (b) The same hold, with every
   byte copied inside it: simpler to argue, but the exclusive namespace lock
   is held for the copy. (c) Copy first, ask in the hold, and undo on a
   refusal: no change of structure, but every write saves what it overwrites.
2. **The mount gate** (§6). (a) Left at stage A, read before any lock, as
   ADR 0013 Assumption 9 records — recommended, and decided here. (b) Read
   again in every hold that applies a change, so a change accepted after a
   divergence is refused with `vfs.ErrStale` at once rather than lost at the
   next `COMMIT`. That touches every method that changes something and the
   model's R3, and would be its own issue.
3. **A third request before the walk** (§2). (a) None — recommended, and
   decided here. (b) One in step 1's hold, so a caller who lost permission
   while waiting for the budget fetches nothing.

## Alternatives considered

- **Every byte copied in the hold** (*Put to the owner*, 1b). A refusal is
  trivially empty, but `FS.mu` is held for writing across the copy, up to
  `maxWriteSize`, 1 MiB, per `WRITE`, and every reader and namespace change
  waits behind it.
- **Copy, then ask, then undo** (*Put to the owner*, 1c). Saves each
  overwritten byte on every write for a refusal that is rare, and makes a
  bug in the undo a loss of acknowledged data.
- **Moving the check from before the wait to the hold.** A caller refused
  from the start would wait on the budget, and could run a drain, before its
  refusal, which ADR 0003 §4 forbids.
- **Asking again in step 1's hold only.** The fetch that follows is a wait a
  `SETATTR` can overtake, so the issue's defect would remain there (E4).
- **Holding `openFile.mu` in `SetAttr` without a size**, so a `SETATTR` waits
  for a write in flight. It would make the `SETATTR` wait on the bucket
  behind a fetch or a flush, change ADR 0024 §2's one hold and ADR 0012 §9's
  item 6, and leave the budget's wait, which takes no lock, uncovered.
- **An exemption for `Write`** as a hot path. The second request costs one
  call of a pure policy in a hold `bufferWrite` already takes.

## Consequences

- A `WRITE` in flight when its caller's permission is taken away no longer
  lands after the `SETATTR` that took it has returned; the file is judged at
  the instant the write is made.
- `EffectAuthorized` holds of the code, so a FileData spec may state it.
- `Write` asks the policy twice, as `truncate` does; a refusal at the second
  costs the caller its wait and any fetch, and changes nothing.
- `bufferWrite`'s exclusive hold grows by one policy call and some pointer
  moves; the bytes are still copied outside it.
- ADR 0018 §5's open question for `Write` is answered: a transition tied to a
  write's change fires in that hold.

## What this does not decide

- **The mount gate's place** (§6), for every method; *Put to the owner*, 2.
- **A write whose file was removed while it waited**, which still succeeds
  (ADR 0003 §4). Whether it should answer `vfs.ErrStale` is its own question.
- **An audit record of refusals** (ADR 0018, *What this does not decide*).
- **FileData**, and whether it states `EffectAuthorized` (§9).
- **The root-knowledge and lifecycle machines** of #114's plan.

## Sources

- RFC 1813, *NFS Version 3 Protocol Specification*,
  <https://www.rfc-editor.org/rfc/rfc1813.txt>: §4.4, *Permission issues*,
  read through a tool that quotes in short excerpts and summarises the rest
  (Assumption 14). It returned, quoted, that because a server cannot tell a
  file is open it "must do permission checking on each read and write call",
  which is what makes every `WRITE` a request judged on its own; and, in
  summary, the owner override ADR 0025 decided. Nothing else was fetched.
