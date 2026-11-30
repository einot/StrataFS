# 0030. A guarded SETATTR compares its guard in the hold that applies the change, after every other check

**Status:** Accepted
**Date:** 2026-11-29
**Revised:** 2026-11-29 — the same day, before merge, after test-author's
commit `4da2e76`, coder's commit `d155970`, the session's red run and
`reviewer`'s report, read and not run. No rule moved, and nothing the code
must do changes. §11's red run said G5 passes against a backend that ignores
`Guard`; as test-author's report foresaw, the session's run failed G5's
`writable` subtest, whose two contrast calls such a backend applies, and §11
now records the run as observed. `reviewer` found that no test pins §2's
step 2, the guard compared in `truncate`'s pre-check (Assumption 6), so §11
gains G7: a size change whose guard already fails returns while a `Sync`
holds the commit gate. §11 says what G7's red run shows, including of the
case `reviewer` named (Assumption 15, which is new). §10's pass is made:
`docs/tla/trace.tsv`'s rows for `FS.SetAttr` and `FS.truncate` were read
against `d155970` and hold, each `decided` gaining `ADR 0030 section 2`; the
row for `FS.createEntry`, which coder's commit also edits, holds unchanged;
and the module's `Checked against` line, `docs/tla/README.md`'s statement of
it and `docs/vocabulary.md` V3's now read `d155970` (Assumption 12, which is
rewritten, and Assumption 14, which is new and says how far the pass went).
The module changed in one line of its header comment, so TLC's outcome
cannot differ, and CLAUDE.md's merge bar asks the session for
`tla.sh full` on the PR. §12's `CHANGES` line was read against `d155970` and
stands.
**Revised:** 2026-11-29, after merge — cross-reference only, for ADR 0031,
which decides #100 and replaces two cells of each row of §3's table: stage B,
which since ADR 0031 §4 begins with `ErrInval` for a time whose `How` is out
of range, before the size limit; and stage D's "the time's refusal", which
since ADR 0031 §2 is `ErrPerm` or `ErrAcces`. §3 gains a sentence saying so.
The guard, its place at stage E and every test this ADR pins are unchanged,
but for G5's row for `sa24Other`'s time, which ADR 0031 §11 pins.
**Issue:** #99

## Context

**The owner's decisions.** Three, as ADR 0014, ADR 0018 and ADR 0029 record
them. Nothing here claims any approval beyond them.

1. On 2026-10-10: "Otherwise, follow architect's and your own
   recommendations." So this ADR is Accepted on creation, as ADRs 0015 to
   0029 were, and its design is the architect's (Assumption 1). *Put to the
   owner* lists the judgement calls an owner is most likely to weigh
   differently, each with its alternatives.
2. Also on 2026-10-10: "We don't have any clients yet so any breaking changes
   are allowed until release." A change a client can see still gets a
   `CHANGES` line, prefixed `BREAKING:` only where a running deployment must
   act (§12).
3. On 2026-10-22, the rules CLAUDE.md carries under "State machines and
   policies", which ADR 0018 records: state with named states is a machine
   run by `internal/fsm`; a decision about whether a caller may do something
   is a pure policy in `internal/policy`; and only an ADR exempts code from
   either.

**The defect.** #99, "A guarded SETATTR checks its guard outside the
filesystem's lock" (labels `bug`, `correctness`), as the session gave its
text: "`Server.setattr` compares ctime via GetAttr, then calls SetAttr
separately. If GetAttr fails, the guard is skipped." "RFC 1813 §3.3.2 says
that on a ctime mismatch the server 'must preserve the object attributes'."
It was found by the architect reading the code at `8377902`, is not
reproduced by a test, and is rated low. Its one done-when: "The guard is part
of `vfs.SetAttr` and is checked under the lock that applies the change."

**What the code has.** Every statement here was checked by reading the code
at `41d18bb`, the commit this ADR's branch was cut from, which is
`origin/main` after #176 and #177 were merged. Nothing was run
(Assumption 2).

- `Server.setattr`, in `internal/nfs/nfs3.go`, decodes the handle and the
  `sattr3` (`getSattr`), then reads `sattrguard3`'s `check`. When it is
  TRUE it decodes `obj_ctime` with `getTime` and calls `s.fs.GetAttr`. If
  that succeeds and `cur.CTime.Equal(guardCtime)` is false, it answers
  `NFS3ERR_NOT_SYNC` with a `wcc_data` of the attributes it read, before and
  after, and returns. If `GetAttr` fails, it carries on as though there were
  no guard. Only then does it check `r.Err()`, take `before` with a second
  `GetAttr`, and call `s.fs.SetAttr(ctx, c, h, sa)`, answering its error, or
  `NFS3_OK`, with `wcc_data(before, after)`.
- So the comparison and the change are two calls, each taking `FS.mu` on its
  own. A `WRITE`, a `SETATTR` or any other change of the object that lands
  between them passes a guard it should fail, and the call then applies its
  attributes over that change. That is the race the issue names.
- The skipped guard is not observable with `blobfs`: `GetAttr` fails only
  with `vfs.ErrBadHandle` or `vfs.ErrStale`, from the same `resolve`
  `SetAttr` makes, and a handle that is stale stays stale, since a handle
  carries the inode's generation. So `SetAttr` fails too, and changes
  nothing. It is a defect of the contract, which says nothing of the guard,
  not of this backend's behaviour.
- The guard comes first: a mismatch is answered before the mount gate, the
  size limit, the type and every permission. A read-only mount, a size above
  `MaxFileSize`, a caller the mode refuses and a size on a directory all
  answer `NFS3ERR_NOT_SYNC` when the guard does not match.
- `vfs.SetAttr`, in `internal/vfs/vfs.go`, carries the six optional fields
  of a `sattr3` and nothing else; `vfs.FS.SetAttr`'s doc comment says what it
  does with a size above `MaxFileSize`, that it applies all of `sa` or none
  (ADR 0024 §2), and which objects take a size (ADR 0029 §12). `vfs.ErrNotSync`
  is `Status(10002)`, which is `NFS3ERR_NOT_SYNC`.
- `blobfs`'s `SetAttr`, in `internal/blobfs/fs.go`, calls `mutable()`; for a
  call that sets a size, hands the whole of `sa` to `truncate`; and otherwise
  takes `FS.mu` for writing, resolves the handle, asks `setAttrRequests`,
  applies with `applySetAttr`, and calls `markDirty` if anything was applied.
  `truncate` refuses a size above `maxFileSize`; resolves and asks
  `setAttrRequests` holding `FS.mu` for reading (the pre-check); takes the
  commit gate for reading, `getOpen`, the file's `openFile.mu` and `FS.mu`
  for writing; resolves and asks again (the check that counts); and applies
  the size, the rest of `sa` and `markDirty` in that hold (ADR 0024 §2).
- An inode's ctime is `inode.CTimeNS`, nanoseconds since 1970, which
  `inode.ctime()` turns into `time.Unix(0, CTimeNS)` and `inode.attr` reports
  as `vfs.Attr.CTime`. It is written by `touchC` and `touchM`, and when an
  inode is made. Every such write is made holding `FS.mu` for writing, apart
  from the root's in `initEmpty`, which runs before the `FS` is shared:
  `applySetAttr`, `truncate`, `bufferWrite`'s tail block, `createEntry`,
  `unlink`, `Rename` and `allocInode`.
- `putTime`, in `internal/nfs/wire.go`, encodes a time as
  `uint32(t.Unix())` and `uint32(t.Nanosecond())`, and `getTime` decodes
  `time.Unix(int64(sec), int64(nsec))`. So a ctime from 1970 up to 2106
  that the server sends and a client echoes decodes to a time `Equal` to it.
- `createEntry`, behind `Create`, `Mkdir` and `Symlink`, takes a `vfs.SetAttr`
  and applies its mode, uid and gid; `Create`'s `sa.Size` is applied by the
  NFS handler with a `SetAttr` built afresh as `vfs.SetAttr{Size: sa.Size}`.
  `getSattr` decodes a `sattr3`, which has no guard, so no `SetAttr` value the
  NFS layer builds for a creation carries one.

**What RFC 1813 says** (*Sources*). §3.3.2's arguments are
`SETATTR3args { nfs_fh3 object; sattr3 new_attributes; sattrguard3 guard; }`,
with `union sattrguard3 switch (bool check) { case TRUE: nfstime3 obj_ctime;
case FALSE: void; }`. Its DESCRIPTION: "If guard.check is TRUE, the server must
compare the value of guard.obj_ctime to the current ctime of the object." "If
the values are different, the server must preserve the object attributes and
must return a status of NFS3ERR_NOT_SYNC." Its IMPLEMENTATION adds that the
guard does not give exactly-once semantics: a retry of a call whose reply was
lost can answer `NFS3ERR_NOT_SYNC` though the first attempt succeeded, and the
client can then fetch the attributes and retry. Its ERRORS list
`NFS3ERR_NOT_SYNC` beside `NFS3ERR_PERM`, `NFS3ERR_ACCES`, `NFS3ERR_INVAL`,
`NFS3ERR_ROFS`, `NFS3ERR_STALE` and `NFS3ERR_BADHANDLE`, and fix no order among
them. §2.6 defines `NFS3ERR_NOT_SYNC` as "Update synchronization mismatch was
detected during a SETATTR operation." `nfstime3` is `uint32 seconds; uint32
nseconds`. The guard is no part of `sattr3`, which `CREATE`, `MKDIR` and
`SYMLINK` carry too.

**How Linux's server answers** (*Sources*). At the tag `v6.6`, `nfsd_setattr`
in `fs/nfsd/vfs.c` calls `fh_verify` (the type, and for a size write
permission), then compares `guardtime != inode_get_ctime(inode).tv_sec`,
seconds only, and returns `nfserr_notsync`, before it takes `inode_lock`;
the mode's and the owner's permission are checked later, inside
`notify_change`. Commit `24d92de9186e`, "nfsd: Fix NFSv3 atomicity bugs in
nfsd_setattr()", says: "The main point of the guarded SETATTR is to prevent
races with other WRITE and SETATTR calls. That requires that the check of the
guard time against the inode ctime be done after taking the inode lock." and
"we need to take into account the 32-bit nature of timestamps in NFSv3, and
the possibility that files may change at a faster rate than once a second." It
compares `(u32)guardtime->tv_sec` with `(u32)ctime.tv_sec` and the
nanoseconds. So Linux had this defect and fixed it the way the issue asks.
Its diff was read on GitHub's rendering of the commit; the patch on lore and
patchwork could not be fetched (Assumption 3).

**What the ADRs left to #99.** ADR 0014 lists #99 among the behaviour its §6
keeps as it is. ADR 0024 §2 lists "the NFS layer's guard check (#99)" as
untouched, and its *Context* says the guard's case preserves the attributes
"modulo #99". ADR 0025 to ADR 0029 each leave #99 out. ADR 0014 §6's stages,
which ADR 0007 §4's order of errors gives, and ADR 0018 §2 and §5 fix where a
check of this kind goes; §3 and §8 apply them.

**What this constrains.** The `vfs.SetAttr` struct and the doc comments of
`vfs.FS.SetAttr` and `vfs.FS.Create`, in `internal/vfs/vfs.go`, which this
ADR changes (§1, §7); how `blobfs`'s `SetAttr`, `truncate` and `createEntry`
answer a guard (§2, §7); `Server.setattr` in `internal/nfs/nfs3.go` (§6);
ADR 0014 §6 and ADR 0024 §2, by cross-reference (§10); and the tests of
`internal/blobfs` and `internal/nfs` (§11). Nothing in `internal/policy`,
`internal/fsm`, the bucket or the flags changes. On the wire, a guarded
`SETATTR` answers `NFS3ERR_NOT_SYNC` only when every other check has passed,
and a change that lands between the comparison and the update can no longer
slip past the guard.

## Decision

### 1. The guard is part of `vfs.SetAttr`

`vfs.SetAttr` gains one field, after the six it has:

```go
// Guard is SETATTR's sattrguard3 (RFC 1813 §3.3.2): when it is set,
// FS.SetAttr applies the call only if the object's ctime is *Guard. Nil
// means no guard. Only FS.SetAttr takes one; Create, Mkdir and Symlink
// refuse it.
Guard *time.Time
```

and the struct's comment says that it carries a `sattr3`, every field of which
is optional, and `SETATTR`'s guard, which a `sattr3` does not carry.

`vfs.FS.SetAttr`'s doc comment gains this paragraph, after ADR 0029 §12's:

> A SetAttr with sa.Guard set applies sa only if the object's ctime is
> *sa.Guard, as time.Time.Equal compares them. It reads the CTime that
> GetAttr would report in the same step that applies sa, so no change to the
> object can come between the comparison and the change. If the two differ
> it fails with ErrNotSync. That error comes after every other refusal: a
> call that the mount, a size above MaxFileSize, the handle, the object's
> type or the caller's permission refuses fails with that refusal's error,
> whatever sa.Guard holds. A SetAttr that cannot read the object's ctime
> fails and applies nothing; it never applies sa unguarded. A guard that
> matches, on a call that sets nothing else, changes nothing.

The method's signature does not change, and no other declaration of
`internal/vfs` does but `Create`'s doc comment (§7). A nil `Guard`, which every
existing caller passes, behaves exactly as before.

**Why a field and not a parameter** (Assumption 4). A parameter,
`SetAttr(ctx, c, h, sa, guard *time.Time)`, would mirror the wire more
closely, since the guard is no part of `sattr3`, and would leave `Create`,
`Mkdir` and `Symlink` no field to refuse. But it changes the signature every
backend implements and every caller makes, which is two dozen call sites in
eleven files, test files among them, for no difference in what a call does.
The field costs one rule for the three creations, which §7 states and tests.

### 2. Where `blobfs` compares it

The comparison is `n.ctime().Equal(*sa.Guard)`, on the inode `resolve`
returned, made after every request `setAttrRequests` makes has been allowed
and before anything is applied. A mismatch returns `vfs.ErrNotSync`, the bare
status, unwrapped and not logged, as a policy's refusal is (ADR 0024 §2).

- **Without a size.** In the one hold of `FS.mu` for writing: resolve
  (stage C), `setAttrRequests` (stage D), the guard (stage E), then
  `applySetAttr` and `markDirty` as now.
- **With a size**, in `truncate`:
  1. the `maxFileSize` check, as now (stage B);
  2. **the pre-check**, holding `FS.mu` for reading: resolve,
     `setAttrRequests`, and then the guard. A mismatch returns here, holding
     nothing, having taken no gate and opened no buffer, as ADR 0012 §2 and
     ADR 0024 §2 step 2 have it for every refusal. A match does not carry
     over;
  3. the commit gate, `getOpen`, the file's `openFile.mu` and `FS.mu` for
     writing, as now;
  4. **the comparison that counts**, in that hold: resolve, `setAttrRequests`,
     and then the guard again, against the inode as it now stands. A mismatch
     here returns from the hold with nothing applied;
  5. the size change, the rest of `sa` and `markDirty`, as now.

**Why that is "under the lock that applies the change".** Every write of an
inode's ctime is made holding `FS.mu` for writing (*Context*), and the hold
in which the guard is compared is the hold that applies `sa`. So between the
comparison and the change no other write of that ctime, and no other change
of the object that moves its ctime, can land. A `Write` copies its bytes into
the file's buffer under `openFile.mu` before it takes `FS.mu` for writing to
set the size and the times (ADR 0018 §5), so it can have buffered bytes that
the guard does not see; its ctime moves in the later hold, which either comes
before the comparison, and fails the guard, or after the change, and follows
it. That is the guarantee the RFC asks for, which is about the attributes
(Assumption 5).

**Why the pre-check compares it too** (Assumption 6). So that a guard that
already fails never waits for the commit gate, which is how ADR 0024 §2 treats
every refusal. A refusal at the pre-check is a correct answer for the instant
of the pre-check, which is when the call is taken to have happened: it changes
nothing, so nothing can tell that instant from a later one.

### 3. The order of errors

The guard is stage E of ADR 0014 §6, after the policy. Since this ADR
`SetAttr` has a stage E:

| Call | Stage A | Stage B | Stage C | Stage D | Stage E |
|---|---|---|---|---|---|
| `SetAttr` without a size | `ErrROFS`, or a diverged mount's `ErrStale` | none | `ErrBadHandle`, `ErrStale` | the requests' errors, in ADR 0024 §2's order: `ErrPerm` for the mode, the owner and the group, and the time's refusal | `ErrNotSync` |
| `SetAttr` with a size | the same | `ErrFBig` | the same | for the size, `ErrIsDir`, `ErrInval`, `ErrAcces`; then the other attributes' (ADR 0029 §2) | `ErrNotSync` |

So a guard that does not match is answered `vfs.ErrNotSync` only when the
call would otherwise have been applied. A read-only mount answers
`vfs.ErrROFS` and a diverged one `vfs.ErrStale`, whatever the guard holds; so
do a size above `MaxFileSize` (`vfs.ErrFBig`), a malformed or stale handle,
a size on a directory (`vfs.ErrIsDir`) or on any other object that is not a
regular file (`vfs.ErrInval`), and every permission's refusal. At `41d18bb`
each of these answered `NFS3ERR_NOT_SYNC` when the guard did not match.
Since ADR 0031 §4 each row's stage B begins with `ErrInval` for a time whose
`How` is out of range, and the time's refusal at stage D is `ErrPerm` or
`ErrAcces` by ADR 0031 §2.

**Why after the policy** (Assumption 7; *Put to the owner*, 1).

1. It is where ADR 0014 §6 puts a check of what a request names against the
   state of the filesystem, and where ADR 0018 §5 puts the namespace
   preconditions, after the policy's request. §8 explains why the guard is
   one of those and not a policy.
2. `NFS3ERR_NOT_SYNC` tells a client that its view is out of date, and the
   RFC's remedy is to fetch the attributes and retry. A call that would be
   refused anyway would then be retried only to be refused for its real
   reason. Answering that reason first saves the round trip and tells the
   client what no refresh will cure.
3. RFC 1813 fixes no order among `SETATTR`'s errors, and the attributes are
   preserved whichever refusal is given (§5).

Linux's server, by contrast, compares the guard after the type and a size's
write permission but before the mode's and the owner's permission
(*Context*). *Alternatives considered* weighs that order.

### 4. When the object's attributes cannot be read

The guard is never skipped. Under `vfs.FS.SetAttr`'s contract (§1), a call
with a guard that cannot read the object's ctime fails and applies nothing.
In `blobfs` the ctime is read from the inode `resolve` returned in the hold
that compares it, so the only way not to read it is for `resolve` to fail,
with `vfs.ErrBadHandle` or `vfs.ErrStale` at stage C, which returns before
anything is applied. There is no separate read that can fail on its own. The
NFS handler reads no attributes for the guard (§6).

### 5. What a mismatch leaves

Nothing changed, as ADR 0024 §1 and §2 have it for every call that returns an
error: no attribute, no size, no time (the ctime included), no chunk list, no
dirty buffer or pending trim, no unsettled mark; `FS.dirty` and `FS.changes`
as they were; and the next `Sync`, with nothing else dirty, makes no store
call. A mismatch in `truncate`'s pre-check, or without a size, has taken no
gate and opened no buffer. One in the exclusive hold, which only a change made
between the two comparisons can cause, may leave the empty `FS.open` entry
`getOpen` made, which ADR 0024 §2 allows for a refusal there and its
Assumption 19 explains. `SetAttr` returns the zero `vfs.Attr` with the error,
as every refused call does.

### 6. The NFS handler

`Server.setattr` decodes the guard into `sa.Guard` and makes no comparison of
its own:

1. decode the handle and the `sattr3`, as now;
2. read `check`; when it is TRUE, decode `obj_ctime` with `getTime`, as now,
   and set `sa.Guard` to it;
3. if `r.Err()` is not nil, return `sunrpc.ErrGarbageArgs`, before any call
   to the filesystem;
4. take `before` from `s.attrOf(ctx, h)`, call `s.fs.SetAttr(ctx, c, h, sa)`,
   and answer as now: on an error, its status through `statusOf` and
   `wcc_data(before, s.attrOf(ctx, h))`; on success, `NFS3_OK` and
   `wcc_data(before, &a)`.

So `NFS3ERR_NOT_SYNC`, 10002, is answered as any other refusal of `SETATTR`
is: the status and `SETATTR3resfail`'s one `wcc_data`, and the reply ends
there. The handler's call to `GetAttr` for the guard and its early reply are
gone. `getTime` and `putTime` are unchanged, so a client that echoes a ctime
the server sent, from 1970 up to 2106, sends a guard `Equal` to it
(Assumption 8). The `wcc_data`'s `before` is still read outside the hold
that applies the change (*What this does not decide*).

`Server.Idempotent` and the duplicate request cache are unchanged: `SETATTR`
stays out of the idempotent list, for the reason ADR 0002 gives, which this
ADR makes no less true.

### 7. A creation refuses a guard

`Create`, `Mkdir` and `Symlink` take a `vfs.SetAttr` too, and a guard means
nothing to them: RFC 1813 gives `CREATE`, `MKDIR` and `SYMLINK` a `sattr3`
and no guard. A guard a creation accepted and ignored would be a guard
silently skipped, the defect's own shape. So `vfs.FS.Create`'s doc comment
gains, after its sentence on `ErrFBig`:

> Create, Mkdir and Symlink fail with ErrInval if sa.Guard is set, which only
> SetAttr takes, and create and change nothing. Of the other refusals, only a
> mount that takes no changes, a name that is not valid, Create's size above
> MaxFileSize and Symlink's empty target come first.

In `blobfs` that is one check in `createEntry`, after `mutable()`, `validName`
and the size check and before `FS.mu` is taken, so before the directory is
resolved or `name` is looked up (stage B; Assumption 9). It reads the argument
alone. `getSattr` never sets `Guard`, and the NFS `create` handler's follow-up
`SetAttr` is built afresh with a size alone, so nothing on the wire reaches
this refusal (*Put to the owner*, 2).

### 8. The rules: a precondition, not a policy; no machine; no exemption

**The guard is a precondition of the operation, not a policy** (Assumption
10). ADR 0018 §2 has the policy rule reach a decision that allows or refuses
a request by who the caller is or what it holds, or by what the mount allows,
whoever asks. The guard is neither:

- its verdict is the same for every caller, root included, and reads nothing
  of `vfs.Caller`;
- it reads nothing of the mount's state;
- it compares an argument of the request with the object's state, which is
  what ADR 0014 §6's stage E does for a name that exists or a directory that
  is not empty, and what ADR 0014's Assumption 18 says is not a policy: it
  defines the operation, "apply this if the object is still as I last saw
  it", not who may perform it;
- a ctime is no authority a caller holds. Anyone can read it with `GETATTR`,
  which asks no permission, and anyone can send any value. A guard can only
  narrow what a call does: with no guard the same call is applied, if the
  policy allows it.

So the rule does not reach it, as it does not reach the other preconditions
ADR 0018 §2 lists, and that is not an exemption. `docs/adr/exemptions.md` does
not change: no exemption is granted, restated or revoked. `createEntry`'s
refusal of a guard (§7) is a check of whether a request is well formed, stage
B, which ADR 0018 §2 also leaves out of the rule's reach.

**No state machine.** A ctime is a time, which ADR 0018 §2 calls a value and
not a named state. Nothing here adds state with named states, and no
transition is added or changed, so ADR 0018 §5's link adds nothing.

### 9. What #100 and #101 can build on

**#100** ("Any caller with write permission can set a file's times to any
value") needs `vfs.SetAttr` to tell a time the server sets from one a client
gives, and an arbitrary time to need the owner or root. Both are about
`ATime` and `MTime`: a field beside them, or a change of their type, and a
request at stage D, `OpSetTimes` with what it needs to know. `Guard` is a
separate field read at stage E, after every request. So #100 can extend the
struct and the policy without reworking anything this ADR adds, and the
guard's place after the policy holds for whatever row #100 decides
(Assumption 11). One thing #100's ADR will want to settle with the guard in
view: if a "set to the server's time" is taken in the hold, as the ctime is,
both use the same `now`, which is what `applySetAttr` already does.

**#101** ("Write and truncate check permission before a wait, not where they
apply the change") asks where each check belongs once a wait can come between
it and its effect. For `SetAttr` ADR 0024 §2 already repeats every request in
the hold that applies the change, and this ADR puts the guard in both holds
the same way, so the guard adds nothing for #101 to move.

### 10. Cross-references, the model and the trace

**ADRs.** Under `docs/adr/README.md`'s rule for a part a later ADR replaces,
each with a `Revised` line, cross-references only, and one sentence:

- **ADR 0014 §6**, stage E: its list of errors gains `ErrNotSync`, which
  `SetAttr` answers there for a guard that does not match.
- **ADR 0024 §2**, *The order of errors*: "`SetAttr` has no stage E" is
  replaced; since this ADR its stage E is the guard, compared in the
  pre-check and in the exclusive hold.

ADR 0007's *Context*, which says that a `SETATTR` with a guard reads the
attributes once more to check it, and ADR 0024's *Context*, which says that
the guard's case preserves the attributes "modulo #99", describe the code
before this ADR and stay as the record. ADR 0029 §2's table of stages A to D
is not contradicted, since stage E follows them, and is not revised. ADR
0002's account of why `SETATTR` is not idempotent stands. `docs/DESIGN.md`'s
section 16 and `docs/adr/README.md`'s index each gain this ADR's row.

**The model.** No TLA+ module models the guard, a permission or any refusal
of `SETATTR`, and none is added. `docs/tla/CommitProtocol.tla`'s `Mutate` is
the change itself, under `FS.mu` for writing; a call the guard refuses is no
step of it, as a call the policy refuses is not (ADR 0028 §9). No `Fixes`
member, configuration or property changes, and no row of
`docs/tla/manifest.tsv` does.

**The trace.** `docs/tla/trace.tsv` names `FS.SetAttr` (row 13, `Mutate`,
`FS.mu (write)`, decided by ADR 0024 §2) and `FS.truncate` (row 18, `Mutate`,
`commitGate (read), openFile.mu, FS.mu (write)`, decided by ADR 0012 §2 and
ADR 0024 §2), and coder's commit edits both. That is ADR 0013 §8's refactor of
traced code, so a pass after coder's commit, made by the architect on the
same branch, reads both rows against it. Nothing under `docs/tla/` changes
with this ADR's first commit, which has no commit of coder's to read. The pass
is expected to find the `locks` columns standing, since the comparison is in
the holds that already perform `Mutate`, and to add `ADR 0030 section 2` to
both rows' `decided` columns, since §2 decides that the guard's verdict is
among those the hold makes before the change; and to move the module's
`Checked against` line, `docs/tla/README.md`'s statement of it and
`docs/vocabulary.md` V3's to coder's commit. Any of those edits makes
`bash scripts/tla.sh full` due on the PR under CLAUDE.md's merge bar; the
module's actions do not change, so TLC's outcome cannot differ from the run
that calibrated its rows (Assumption 12).

**The pass after coder's commit** was made on 2026-11-29 against `d155970`,
read and not run (Assumption 14). It found what the paragraph above
expected:

- `FS.SetAttr` is declared on `*FS` in `internal/blobfs/fs.go` and keeps its
  `TLA+: docs/tla/CommitProtocol.tla Mutate` line. It calls `mutable()` and
  hands a call that sets a size to `truncate`. Otherwise it takes `FS.mu` for
  writing by `Lock` with a deferred `Unlock`, and in that hold resolves the
  handle, calls `setAttrRequests`, then `checkGuard`, and only then
  `applySetAttr` and, if anything was applied, `markDirty`. Every return
  before `applySetAttr` leaves the inode as it was. So the row's `locks`,
  `FS.mu (write)`, stands, and its `decided` gains `ADR 0030 section 2`.
- `FS.truncate` keeps its `TLA+:` line. It refuses a size above
  `maxFileSize`; holding `FS.mu` for reading, it resolves, calls
  `setAttrRequests` and then `checkGuard`, and on each refusal releases
  `FS.mu` and returns, before the gate. It then takes the commit gate for
  reading, `getOpen`, the file's `openFile.mu` and `FS.mu` for writing, each
  released by `defer`, and in that hold resolves, calls `setAttrRequests`
  and `checkGuard` again, before the loop over the dirty chunks, its first
  change. So the row's `locks`, `commitGate (read), openFile.mu, FS.mu
  (write)`, stands, and its `decided` gains `ADR 0030 section 2`.
- `FS.createEntry`, which coder's commit also edits, keeps its `TLA+:` line.
  Its new refusal of a guard follows `mutable()`, `validName` and the check
  of `Create`'s size, and comes before it takes `FS.mu`; it changes nothing
  and returns. Like the size check before it, which the row's `decided` has
  never named, it is a refusal before the action and no step of `Mutate`
  (ADR 0028 §9). From the lock on, the function is as ADR 0028's pass read
  it. So the row stands whole, `locks` and `decided` included.
- `checkGuard` is new. It has no row and gains none: a comparison that
  changes nothing, called only in the holds of `SetAttr` and `truncate`
  above, with no `TLA+:` line, as `setAttrRequests` has none.
- `FS.markDirty`'s row stands: the function is untouched, and `SetAttr`'s and
  `truncate`'s calls of it are in their holds of `FS.mu` for writing, as
  before.
- Each of the fourteen functions of `fs.go` that the trace names still
  carries its `TLA+:` line directly above its declaration. The eleven other
  than the three above lie outside coder's change, by the session's account
  of it, and were not read again (Assumption 14).

So `trace.tsv` changes in two `decided` fields and nowhere else. The
module's `Checked against` line, `docs/tla/README.md`'s statement of it and
`docs/vocabulary.md` V3's moved from `de0a151` to `d155970`. The module
changed in that one line of its header comment and nowhere else, and gained
no `Revised:` line, as it gained none for ADR 0028's pass or for the
earlier passes that ADR 0028 names. No configuration, no row of `docs/tla/manifest.tsv` and no
property changes, so TLC's outcome cannot differ from the run that
calibrated the forty-five rows. CLAUDE.md's merge bar therefore asks the
session for `bash scripts/tla.sh full` on the PR, unpiped, with
`git status --porcelain` the same before and after it and a last line that
reads `tla.sh: 45 of 45 passed`, if the manifest still has 45 rows when it
runs.

### 11. The test surface

Every name is spelled as in Go. test-author cannot read the non-test files
of `internal/blobfs` or `internal/nfs`, so what a test may use is here, in
`internal/vfs/vfs.go`, in the ADRs it cites, or in a `_test.go` file. Every
test here uses only names that exist once this ADR's commit is on the branch:
`vfs.SetAttr.Guard` is the one new name, so every package builds on that
commit with `blobfs` and `internal/nfs` as they are at `41d18bb`, and a red
run can be taken.

**`internal/blobfs`**, in one new file, `internal/blobfs/setattr_guard_test.go`
(package `blobfs`), with helpers of its own prefixed `gd30`. G1 to G3, G5 and
G6 run on ADR 0023 §11's harness as ADR 0024 §7 uses it: `sa24Setup`,
`sa24SetAttr`, `sa24GetAttr`, `sa24Read`, `sa24Diff`, `sa24Unapplied`, the
`sa24U32`/`sa24U64`/`sa24Time` helpers, `sa24Other`, `testCaller`, `sp24Root`,
`uc43Setup`, `uc43Go`, `uc43Bound`, and the harness's record of store calls
through `uc43Env.h.records()`. G4 and G7 run on `commit_window_test.go`'s
harness, exactly as `TestARefusedSetAttrWithASizeDoesNotWaitForTheCommitGate`
(`setattr_atomic_test.go`) uses it. Nothing sleeps or polls except G4's one
wait of `cwSettleGrace`, as `TestCommitWindowTruncateDuringSettleIsWholeOrAbsent`
waits; G7's wait of up to `btHangBound` is a bound on a call that must
return, as that test's is, and ends when it does; nothing runs in parallel;
`FS.perm` is not written.

Facts a test may rely on, beside those of ADR 0024 §7 and ADR 0029 §9:

- `GetAttr` changes nothing, a time included, so a test may read the ctime
  with it and compare before and after a call.
- The guard is compared with `time.Time.Equal`: a `time.Time` built as
  `time.Unix(c.Unix(), int64(c.Nanosecond())).In(time.FixedZone("x", 3600))`
  from a ctime `c` matches it, and `c.Add(time.Nanosecond)` does not.
- An object's ctime is never `time.Time{}`, so a zero guard never matches.
- A refused `SetAttr` returns the zero `vfs.Attr` and the error; a refused
  `Create`, `Mkdir` or `Symlink` returns a nil handle, the zero `vfs.Attr`
  and the error.
- `OpChown` allows a file's owner the uid it already has, and `OpChgrp` allows
  its owner a group it is a member of, so `testCaller`'s `{UID: 501}` and
  `{GID: 20}` of its own file are allowed by the policy.
- A read-only mount and a diverged one are made as ADR 0025 §6's A9 makes
  them.

The tests:

In what follows `ct0` is an object's ctime as `GetAttr` reports it before the
calls a test makes, and `stale` is `time.Unix(1, 0)`, a guard that matches no
object a test makes, since every ctime here is the server's clock at the
object's making or later.

- **G1. A guard that matches is applied**
  (`TestASetAttrWhoseGuardMatchesIsApplied`; §1, §2). For each `sa` of
  `{Mode: 0o600}`, `{Size: 10}`, `{Size: 10, Mode: 0o600}` and
  `{ATime: t1, MTime: t2}` (`sa24Times`), on a fresh `sa24Setup` of a file with
  100 bytes: read `ct0`; `testCaller`'s `SetAttr` with `sa` and `Guard` a copy
  of `ct0` returns nil; `sa24Unapplied(returned, sa)` is empty; `GetAttr`
  reports what the call returned; `FS.dirty` is true. Once more, with
  `{Mode: 0o600}` and `Guard` `ct0` rebuilt in another `Location` as the facts
  give: applied.
- **G2. A guard that differs applies nothing**
  (`TestASetAttrWhoseGuardDiffersAppliesNothing`; §2, §5; the issue's
  done-when). On one `sa24Setup` of a file with 100 bytes, committed: for each
  `sa` of `{}`, `{Mode: 0o600}`, `{UID: 501}`, `{GID: 20}`,
  `{ATime: t1, MTime: t2}`, `{Size: 10}`, `{Size: 0}`, `{Size: 200}` and
  `{Size: 0, Mode: 0o600}`, and each guard of `ct0.Add(time.Nanosecond)`,
  `ct0.Add(-time.Nanosecond)`, `ct0.Add(-time.Second)`, `time.Unix(0, 0)` and
  `time.Time{}`: `testCaller`'s `SetAttr` returns an error for which
  `errors.Is(err, vfs.ErrNotSync)` and the zero `vfs.Attr`; and after each,
  `sa24Diff(before, GetAttr)` is empty, the ctime included, `FS.dirty` is false
  and `FS.changes` is what it was after the setup's `Sync`. After all of them,
  a `Sync` returns nil and the harness has recorded no store call since the
  setup's `Sync` returned.
- **G3. A guard that matches, on a call that sets nothing**
  (`TestAnEmptySetAttrWhoseGuardMatchesChangesNothing`; §1). On a
  `sa24Setup`, `SetAttr` with `{Guard: &ct0}` alone returns nil and attributes
  with `sa24Diff` empty against the setup's; `FS.dirty` is false, `FS.changes`
  unchanged, and a `Sync` makes no store call.
- **G4. The guard is compared in the hold that applies a size**
  (`TestTheGuardIsComparedInTheHoldThatAppliesASize`; §2, step 4; the issue's
  done-when). Built as `TestARefusedSetAttrWithASizeDoesNotWaitForTheCommitGate`
  is: A seeded at 2cs and B (`sa24B`) with 100 bytes, each through a mount of
  its own; the bucket mounted afresh behind a `bpStore`; `held.bin` created
  and written; hold 1 armed and a `Sync` started; A truncated to `cwCut`;
  hold 2 armed on the `Put` of A's shortened chunk 1; hold 1 opened; the
  `Sync` enters hold 2, where it holds the commit gate for writing. Then:
  1. read `ct0`, B's ctime, with `bpGetAttr`;
  2. start, with `bpGo`, `testCaller`'s `SetAttr` of B with
     `{Size: 10, Guard: &ct0}`; wait until it returns or `cwSettleGrace`
     passes. If it has returned, fail: a call whose pre-check passes waits for
     the gate (ADR 0024 §2);
  3. `testCaller`'s `SetAttr` of B with `{Mode: 0o600}` and no guard returns
     nil while the gate is held (ADR 0012 §9 item 6); `bpGetAttr` reports a
     ctime `ct1` not `Equal` to `ct0`, and size 100. A `ct1` equal to `ct0`
     fails the setup, since the test then shows nothing;
  4. open hold 2; the `Sync` returns nil; the guarded call returns an error
     for which `errors.Is(err, vfs.ErrNotSync)`;
  5. `bpGetAttr` of B reports size 100, mode `0o600` and ctime `Equal` to
     `ct1`; and after a further `Sync` of the first mount that returns nil, a
     fresh mount (`wsRemountLookup`) finds B at 100 bytes, its seeded bytes,
     with mode `0o600`.

  A correct implementation passes this whatever the scheduling: if the
  guarded call had not reached its pre-check by step 3, the pre-check refuses
  it with `vfs.ErrNotSync`.
- **G5. The guard comes after every other check**
  (`TestTheGuardIsComparedAfterEveryOtherCheck`; §3). Each call below is made
  with the guard `stale` and must return the error named, by `errors.Is`, and
  not `vfs.ErrNotSync`; after each, the object is as it was. On a writable mount
  with `testCaller`'s file `f` (mode `0o644`, 100 bytes), directory `d`,
  symlink `ln` (no mode) and `g`, a file it then removes, keeping the handle:
  - `testCaller`'s `{Size: MaxFileSize()+1}` of `f`: `vfs.ErrFBig`;
  - `testCaller`'s `{Mode: 0o600}` of `g`'s handle: `vfs.ErrStale`; of the
    handle `vfs.Handle{1, 2, 3}`: `vfs.ErrBadHandle`;
  - `sa24Other`'s `{Size: 0}` of `f`: `vfs.ErrAcces`;
  - `sa24Other`'s `{Mode: 0o600}` of `f`: `vfs.ErrPerm`;
  - `testCaller`'s `{UID: 0}` of `f`: `vfs.ErrPerm`;
  - `testCaller`'s `{Size: 0}` of `d`: `vfs.ErrIsDir`;
  - `testCaller`'s `{Size: 0}` of `ln`: `vfs.ErrInval`;
  - `sa24Other`'s `{ATime: t1}` of `f`: an error that is not
    `vfs.ErrNotSync` (its own status is ADR 0014 §11's U6, unpinned);
  - and, for contrast, `testCaller`'s `{Size: 0}` and `{Mode: 0o600}` of `f`:
    `vfs.ErrNotSync`.

  Then, in two subtests made as ADR 0025 §6's A9 makes them: on a read-only
  mount of the same bucket, `testCaller`'s `{Mode: 0o600}` and `{Size: 0}` of
  `f` return `vfs.ErrROFS`; on a diverged mount, `vfs.ErrStale`.
- **G6. A creation refuses a guard** (`TestACreationRefusesAGuard`; §7). On a
  writable mount, with `t` any time, `testCaller`'s calls in the root, each
  with `sa` `{Guard: &t}`:
  - `Create(root, "c", sa, false)`, `Create(root, "x", sa, true)`,
    `Mkdir(root, "m", sa)` and `Symlink(root, "s", "target", sa)` return
    `vfs.ErrInval`, and a `Lookup` of each name then returns `vfs.ErrNoEnt`;
  - `Create(root, "f", sa, false)`, where `f` exists, returns `vfs.ErrInval`,
    not `f`'s handle;
  - `Create(root, "big", {Size: MaxFileSize()+1, Guard: &t}, false)` returns
    `vfs.ErrFBig`;
  - `Create` of a name of 256 bytes, with the guard, returns
    `vfs.ErrNameTooLong`;
  - a `Create` with the guard, whose `dir` is `vfs.Handle{1, 2, 3}`, returns
    `vfs.ErrInval`, not `vfs.ErrBadHandle`;

  and after all of them `FS.dirty` and `FS.changes` are what they were before
  the first. On a read-only mount, `Create(root, "c", sa, false)` returns
  `vfs.ErrROFS`.
- **G7. A guard that already fails does not wait for the commit gate**
  (`TestAGuardThatAlreadyFailsDoesNotWaitForTheCommitGate`; §2, step 2;
  Assumption 6; ADR 0024 §2, step 2; ADR 0012 §2). Added on `reviewer`'s
  finding that no other test pins step 2: G2 and G5 make their size changes
  with no gate held, and G4's guard matches at the pre-check. Built as G4 is,
  up to and including the `Sync` entering hold 2, where it holds the commit
  gate for writing. Then, with `stale` as above:
  1. `before` is `bpGetAttr` of B, and `ct0` its ctime. If `before.Size` is
     not 100, or `stale` is `Equal` to `ct0`, the setup fails;
  2. start, with `bpGo`, `testCaller`'s `SetAttr` of B with
     `{Size: 10, Guard: &stale}`, and wait until it returns or `btHangBound`
     passes. If it has not returned, fail, and go on: its guard already
     fails at the pre-check, which refuses it holding nothing, and it must
     not wait for the gate;
  3. if it returned: `sc.finished()` is false, and if it is true the test
     fails, since the call then did not run while the gate was held; and
     `sa24Diff(before, bpGetAttr of B)` is empty;
  4. open hold 2; the `Sync` returns nil; the guarded call, waited for with
     `call.wait`, returned an error for which `errors.Is(err, vfs.ErrNotSync)`;
     and `sa24Diff(before, bpGetAttr of B)` is empty, so B is 100 bytes and
     its ctime `Equal` to `ct0`;
  5. a further `Sync` of the first mount returns nil, and a fresh mount
     (`wsRemountLookup`) finds B at 100 bytes, its seeded bytes.

  Nothing in the test changes B, and `stale` matches no ctime, so a correct
  implementation passes whatever the scheduling. Step 2's failure is reported
  on its own, apart from what the call returns: a backend that compared the
  guard only in the exclusive hold would wait for the gate and then return
  `vfs.ErrNotSync` having applied nothing, and must fail step 2 and nothing
  else.

**`internal/nfs`**, in one new file, `internal/nfs/setattr_guard_test.go`
(package `nfs`), with helpers prefixed `sgw`. It drives the server over TCP
with `startServer`, `dial` and `mountRoot`, as `max_file_size_test.go` and
`owner_access_test.go` do, and may reuse their helpers: `nfsCreate`,
`nmfsWrite`, `nmfsWantEnd`, `nmfsGetSize`, `nmfsMax`, `nmfsOK`,
`nmfsProcSetAttr`, `skipWccData`, `oaGetAttr`, `oaSetMode`, `dontChange`, and
`rpcClient`'s `uid` and `gid`. A helper sends a `SETATTR` with a guard: the
handle, a `sattr3`, then `check` TRUE and `obj_ctime` as two `uint32`s,
seconds and nanoseconds. Another reads a `GETATTR`'s ctime, the last two
`uint32`s of its `fattr3`. `NFS3ERR_NOT_SYNC` is 10002, `NFS3ERR_PERM` 1,
`NFS3ERR_ACCES` 13, `NFS3ERR_ISDIR` 21 and `NFS3ERR_FBIG` 27.

- **W1. The guard on the wire** (`TestNFSGuardedSetAttr`; §6). The owner
  creates `f.bin` and reads its ctime `(s, ns)`. A `SETATTR` of its mode to
  `0o600` with the guard `(s-1, ns)` answers 10002 with one `wcc_data` and
  nothing after, and `GETATTR` still reports mode `0o644` and ctime
  `(s, ns)`. The same `SETATTR` with the guard `(s, ns)` answers `NFS3_OK`, and
  `GETATTR` reports mode `0o600`.
- **W2. Every other refusal comes first**
  (`TestNFSGuardedSetAttrAnswersEveryOtherRefusalFirst`; §3, §6). With
  `f.bin` (mode `0o644`, 100 bytes, written by the owner), each `SETATTR`
  below carries the guard `(1, 0)`, which matches no object the test makes,
  answers the status
  named with one `wcc_data` and nothing after, and leaves `GETATTR`'s mode
  and size as they were:
  - from a client sending 502:30, the mode `0o600` of `f.bin`: 1;
  - from that client, the size 0 of `f.bin`: 13;
  - from the owner, the size `nmfsMax + 1` of `f.bin`: 27;
  - from the owner, the size 0 of the root directory: 21;
  - and, for contrast, from the owner, the size 0 of `f.bin`: 10002, with
    `f.bin` still 100 bytes.

**Red run.** The session took it on `935decf`, this ADR's commit, with
test-author's `4da2e76` on top, so with the non-test files of
`internal/blobfs` and `internal/nfs` as at `77d0a42`, the commit the branch
stands on, which ignore `Guard`. As the session reported it:

- G2, G4, G6 and W2 failed, and so did G5's `writable` subtest;
- G1, G3 and W1 passed, and so did G5's `read-only` and `diverged`
  subtests.

The session reported which tests and subtests failed, not where. Where each
must fail, by this ADR's reading: G2 on its first call, which is applied; G4
at step 4, where the guarded call returns nil and B is 10 bytes; G6 on its
first creation, which succeeds; W2 on its first `SETATTR`, which the handler
answers 10002; and G5's `writable` subtest at its two contrast calls,
`testCaller`'s `{Size: 0}` and `{Mode: 0o600}` of `f`, which such a backend
applies where `vfs.ErrNotSync` is wanted, while every other call of G5 is
refused for its own reason, as before. G1, G3 and W1 pass, since a match is
applied, an empty call changes nothing and the handler's own comparison
answers W1's mismatch; so do G5's other two subtests, since a read-only or
diverged mount refuses every change before any guard. This section first
said that G5 passes, overlooking its contrast calls; test-author's report
pointed them out, and the run bore it out.

After coder's change, at `d155970`, all of G1 to G6, W1 and W2 pass, by the
session's merge bar on that tree.

**G7's red run** is taken as the first was, with G7's file in place of
`4da2e76`'s: on `935decf` with `internal/blobfs/setattr_guard_test.go` as
test-author's commit for G7 leaves it, which builds there, since G7 uses no
name but `vfs.SetAttr.Guard` and the existing test helpers. Only G7 is
run, since the file's G2, G4, G5 and G6 fail there too:
`go test -race -run '^TestAGuardThatAlreadyFailsDoesNotWaitForTheCommitGate$' ./internal/blobfs/`,
which takes at least `btHangBound`, ten seconds. Against `blobfs` at
`77d0a42` it must fail at:

- step 2, the call not returning within `btHangBound`: the pre-check
  compares no guard, so it passes, since `testCaller` owns B, and the call
  waits for the gate;
- step 4, the call returning nil and B at 10 bytes with a new ctime, since
  once hold 2 is opened the exclusive hold applies the size;
- step 5, the fresh mount finding B at 10 bytes.

At `d155970` it must pass.

**What that red run shows of `reviewer`'s case**, `d155970` with the
pre-check's `checkGuard` removed and the exclusive hold's kept. That case
was not run, since making it means editing `fs.go`, which is coder's alone.
The argument is a reading (Assumption 15). By the session's account of
coder's commit, `d155970`'s `truncate` differs from `77d0a42`'s by the two
calls of `checkGuard` and their comments; so with the first call removed,
everything `truncate` runs before it waits for the commit gate is
`77d0a42`'s. The red run's failure at step 2 is therefore that case's
failure, on the same code. Past the gate the two differ: that case compares
the guard in the exclusive hold and returns `vfs.ErrNotSync` having applied
nothing, so steps 4 and 5 pass, and G7 fails at step 2 alone. That is why
step 2's failure stands apart from what the call returns.

**What only review can show.** That no ctime is written outside a hold of
`FS.mu` for writing (§2), on which the guarantee rests; that the handler makes
no filesystem call before `r.Err()` is checked; and the doc comments.

### 12. `CHANGES`

One line, for the session to record, with no `BREAKING:`: no running
deployment needs to act, and the owner allows breaking changes before the
first release anyway (*Context*, decision 2).

> A guarded SETATTR compares its guard with the object's ctime in the same step that applies the change, so a WRITE or SETATTR that lands between the two can no longer slip past the guard; and it answers NFS3ERR_NOT_SYNC only when nothing else refuses the call, so a read-only or diverged mount, a size above the limit, a size on a directory or a symbolic link, and a caller without permission get NFS3ERR_ROFS, NFS3ERR_STALE, NFS3ERR_FBIG, NFS3ERR_ISDIR, NFS3ERR_INVAL, NFS3ERR_ACCES or NFS3ERR_PERM whatever the guard holds, where before a guard that did not match was answered NFS3ERR_NOT_SYNC first.

## Assumptions

1. **Accepted on creation**, under the owner's decision 1 of 2026-10-10, as
   ADRs 0015 to 0029 were. The judgement calls are listed under *Put to the
   owner*.
2. **Read, not run.** Every statement about the code is from reading it at
   `41d18bb` in the main checkout, on the branch `issue99-guarded-setattr`
   with a clean tree. No test was run. The issue's text is as the session
   pasted it; its line numbers were from `8377902`.
3. **Linux's code is secondhand in part.** `nfsd_setattr` at `v6.6` was read
   through a tool that summarises and quotes in short excerpts, not in full;
   commit `24d92de9186e` was read on GitHub's rendering, which showed its
   message and the lines of its diff that touch the guard but not the
   `inode_lock` call itself, which the message places the check after. The
   patch's pages on lore.kernel.org and patchwork could not be fetched. No
   decision here rests on Linux alone: the order of errors departs from it
   (§3), and the lock it confirms.
4. **A field, not a parameter** (§1). The judgement is that two dozen call
   sites and every backend's signature are a greater cost than one rule for
   three methods that never receive a guard.
5. **The guarantee is about the attributes.** A `Write`'s bytes can be in
   the file's buffer before its ctime moves (§2). The RFC asks that the
   attributes be preserved on a mismatch and that the comparison be with the
   current ctime; it does not ask that a guard order a `SETATTR` against data
   a `WRITE` has buffered but not yet reflected in the attributes. Making it
   do so would mean taking the file's `openFile.mu` on the no-size path,
   which ADR 0005 does not ask of an attribute change.
6. **The pre-check compares the guard too** (§2). Not required by the issue;
   chosen so that a guard that already fails takes no gate, as every other
   refusal does since ADR 0024 §2.
7. **The guard comes after the policy** (§3). RFC 1813 fixes no order; this
   is the stage order of ADR 0014 §6 and the reasons §3 gives. Linux orders
   it differently.
8. **The wire's range.** `putTime` sends the low 32 bits of the seconds, so a
   ctime from 2106 on is sent wrapped, and the guard a client echoes then
   never matches; every guarded `SETATTR` would answer `NFS3ERR_NOT_SYNC`.
   Linux compares the low 32 bits of each side to avoid this. Not handled
   here: it needs a ctime eighty years from now or a wrong clock, and the fix
   is the NFS layer's, comparing modulo 2^32, if it is ever wanted.
9. **A creation's refusal comes after its other argument checks** (§7), so
   that no sentence of the contract ADR 0007 and ADR 0028 wrote changes:
   `Create` still fails with `ErrFBig` for a size above the limit whatever
   else `sa` sets. Before the lock, so that it reads the argument alone.
10. **The guard is not a policy** (§8). The reading of ADR 0018 §2 is the
    architect's: a check whose verdict is the same for every caller and every
    mount state, and which only narrows, is a precondition. If the owner
    reads the rule as reaching every refusal, the guard would become a
    request with an `Op` of its own, or an exemption would be recorded.
11. **#100's shape is not decided here** (§9). The claim is only that a
    separate `Guard` field, read after every request, does not constrain it.
12. **The trace pass's outcome was predicted, then made** (§10). This ADR's
    first commit touched nothing under `docs/tla/` and predicted the pass.
    The pass, made against `d155970`, found what it predicted for the rows
    of `FS.SetAttr` and `FS.truncate`, and found besides that coder's commit
    edits `FS.createEntry`, whose row the prediction did not name and which
    stands unchanged. How far the pass went is Assumption 14.
13. **Test values.** The mismatching guards of G2 (one nanosecond either
    side, one second before, the epoch, the zero time), the sizes 10, 0 and
    200, and `cwSettleGrace` as G4's wait are chosen to cover the comparison's
    edges with the harness's existing constants; none is a requirement.
14. **How far the pass went** (§10). It was made on 2026-11-29, reading the
    main checkout on the branch `issue99-guarded-setattr` at `d155970` with
    a clean tree; nothing was run. `FS.SetAttr`, `FS.truncate`,
    `FS.createEntry` and `checkGuard` were read whole. For the other eleven
    functions of `fs.go` the trace names, only that each still carries its
    `TLA+:` line above its declaration was checked. That coder's commit
    changes no other function the trace names, in `fs.go` or in the four
    other files it names, rests on the session's account of it: it changes
    `internal/blobfs/fs.go` (`checkGuard`, `SetAttr`, `truncate`,
    `createEntry`) and `internal/nfs/nfs3.go`, and this ADR's own commit
    changes `internal/vfs/vfs.go` alone outside `docs/`. That nothing
    between `de0a151` and `77d0a42` changes a function the trace names rests
    on the passes made since, ADR 0029 §10's the last, each of which found
    so, and on `77d0a42` itself, #178, changing none, which was not checked.
    The session can confirm the branch's part with
    `git diff --stat 77d0a42 d155970 -- internal ':(exclude)*_test.go'`,
    which should list exactly `internal/blobfs/fs.go`, `internal/nfs/nfs3.go`
    and `internal/vfs/vfs.go`; any other file the trace names would reopen
    the pass.
15. **G7, and what its red run shows** (§11). G7's place, after `reviewer`'s
    finding, is the architect's: §2's step 2 is decided by Assumption 6, a
    judgement call and no requirement of the issue, and the test pins it as
    `TestARefusedSetAttrWithASizeDoesNotWaitForTheCommitGate` pins ADR 0024
    §2's step 2 for a refusal of the policy. Its values are judgement calls:
    `stale` and the size 10 as in G5 and G4, and `btHangBound` as that
    test's bound. That its red run stands for `reviewer`'s case, the
    pre-check's comparison removed and the exclusive hold's kept, is an
    argument from reading, not a run: it rests on `d155970`'s `truncate`
    differing from `77d0a42`'s only by the two calls of `checkGuard`, by
    the session's account and by this ADR's reading of `truncate` at
    `41d18bb` (*Context*). A run of that case would need an edit of
    `fs.go`, which is coder's, and is not asked for.

## Put to the owner

Each is decided as recommended, under decision 1, until the owner says
otherwise.

1. **Where `NFS3ERR_NOT_SYNC` comes in the order of errors** (§3).
   (a) After every other refusal — recommended, and decided here.
   (b) As Linux's server: after the type and a size's write permission, before
   the mode's and the owner's permission.
   (c) Before everything, as the handler had it at `41d18bb`.
2. **What a creation does with a guard** (§7). (a) Refuse it with `ErrInval`
   — recommended, and decided here. (b) Ignore it. (c) Change `SetAttr`'s
   signature instead, so that no creation can be given one (§1).
3. **Whether to file a follow-up** for ctime's resolution (*What this does not
   decide*). Recommended: file it, kind `question`, area `correctness`.

## Alternatives considered

- **Keep the comparison in the handler, under a lock it takes.** The NFS layer
  has no lock of the filesystem's to take, and a lock of its own would not
  exclude a change made through another path. The issue's done-when puts the
  guard in `vfs.SetAttr`.
- **A parameter of `SetAttr`** (§1; Assumption 4). Closer to the wire; costs
  the signature.
- **A separate method, `GuardedSetAttr`.** Adds a method every backend
  implements, and leaves two ways to set attributes that must agree in every
  other respect.
- **Compare in the exclusive hold only.** Correct, but a guard that already
  fails would wait for the commit gate, unlike every other refusal
  (Assumption 6).
- **Linux's order** (*Put to the owner*, 1b). It splits the policy's requests
  around the guard, so `blobfs` would ask `OpTruncate`, compare, and then ask
  the rest: two stages interleaved, for no gain a client can use.
- **The handler's order** (1c). Keeps today's answers, but tells a client that
  a refresh will help where it will not, and needs the guard compared before
  the mount gate and the size limit, outside the stage order.
- **Model the guard in TLA+.** ADR 0013 §1 gives the models data integrity;
  the guard is a refusal before any change, which the tests show and the
  trace's `Mutate` already excludes.

## Consequences

- A guarded `SETATTR` is atomic with respect to every change that moves the
  object's ctime, which is what makes a client's retry after a lost reply
  safe.
- A client sees `NFS3ERR_NOT_SYNC` only when a refresh and a retry can help.
- `vfs.FS.SetAttr`'s contract now carries the guard, so the backend that
  replaces `blobfs` (`docs/DESIGN.md` section 14) inherits it, the hold
  included, and the NFS layer depends on it.
- The guard is only as strong as ctime's resolution: two changes inside one
  tick of the wall clock leave the same ctime, and a guard taken between them
  passes. That is not new, and `docs/DESIGN.md` section 4 already says so of
  ctime when it reserves NFSv4's change attribute.
- One more rule on the three creations, which nothing on the wire reaches.

## What this does not decide

- **ctime's resolution and a clock that steps back.** Whether every change
  must move ctime to a value it has never held, so that a guard cannot pass
  across two changes in one tick or after the clock is set back. Proposed as
  a follow-up issue (*Put to the owner*, 3).
- **The `wcc_data`'s `before`.** `Server.setattr` still reads it with a
  `GetAttr` of its own, outside the hold that applies the change, as every
  handler does; a change between the two makes the client's cache check
  weaker, never the attributes wrong. Linux's fix of the same year moved it
  under the lock too. Left to a change that gives `vfs.FS` a way to return the
  attributes before a change (`vfs.WeakCache` is the optional start of one).
- **#100 and #101**, each its own pass (§9).
- **A ctime from 2106 on** (Assumption 8).

## Sources

- RFC 1813, *NFS Version 3 Protocol Specification*,
  <https://www.rfc-editor.org/rfc/rfc1813.txt>: §3.3.2's `SETATTR3args` and
  `sattrguard3`, its DESCRIPTION's two sentences on the guard quoted in
  *Context*, its IMPLEMENTATION paragraph on retries, and its ERRORS list;
  §2.6's definition of `NFS3ERR_NOT_SYNC`; §2.5's `nfstime3`.
- Linux, `fs/nfsd/vfs.c` at the tag `v6.6`,
  <https://raw.githubusercontent.com/torvalds/linux/v6.6/fs/nfsd/vfs.c>: in
  `nfsd_setattr`, `fh_verify` before the guard, the guard compared by seconds
  before `inode_lock`, and `notify_change` after it (read through a
  summarising tool; Assumption 3).
- Linux commit `24d92de9186ebc340687caf7356e1070773e67bc`, "nfsd: Fix NFSv3
  atomicity bugs in nfsd_setattr()",
  <https://github.com/torvalds/linux/commit/24d92de9186ebc340687caf7356e1070773e67bc>:
  its message, quoted in *Context*, and the lines that compare
  `(u32)guardtime->tv_sec` and `tv_nsec` with the inode's ctime and return
  `nfserr_notsync`.
- `docs/DESIGN.md` section 4: that ctime comes from the wall clock and two
  modifications in one tick are indistinguishable.
