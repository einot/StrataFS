# 0042. A namespace change is answered before it is committed, until the redesign commits before it replies

**Status:** Accepted
**Date:** 2026-12-12
**Revised:** 2026-12-12 — in place, for five findings of the reviewer, and one
more on the first fix. §2 now says that at the `-max-dirty` budget the `WRITE`
that runs the drain, and every one still waiting when the drain fails, report
a failed commit too, `UNSTABLE` ones included. §3 says that waiting out the
bound shows a rename durable only while commits succeed, and ties what `fsync`
sends to the Linux client; the README does the same, and says that macOS is
unchecked. §4 and `docs/DESIGN.md` limit the opt-out flag to the namespace
procedures, which is the new Assumption 15. `vfs.Commit`'s comment no longer
says that the loss of an `Unstable` `Write` goes unreported. Assumption 3 no
longer says that one log message is all an operator has. The decision to accept
the gap is unchanged.
**Revised:** 2026-12-12 — accepted. Asked, as the session relayed it, "Do you
accept ADR 0042's 15 assumptions?", the owner answered on 2026-12-12 "Accept
all": every numbered assumption, 1 to 15, as written. So the status is
Accepted, and *Assumptions* and §4 say that they are confirmed. The answer
covers nothing more: the two issues *What this does not decide* recommends,
`SIGHUP` and the flushing of a local bucket, stay undecided. No decision moved.
**Revised:** 2026-12-12 — cross-reference only: a Linux client has now mounted
strata (README, *Verified against*), which Assumption 14 says none had. In that
run a file written and `fsync`ed was whole after strata was killed and started
again, as §3 expects. No trace was taken, so what the client sends is still from
its source. The assumption stays as the owner confirmed it.
**Revised:** 2026-12-27 — cross-references only, for ADRs 0068 and 0074. ADR
0068 decides what §4 left to the redesign. `SETATTR` waits as the six
procedures do, and the flag, `--async-namespace`, covers it (the owner's
decision O1 of 2026-12-25). A change that no consistency point could store
within 2 minutes gets an error and stays in memory (O2). ADR 0074 takes up the
local disk. §4, Assumption 10, one alternative and two bullets of *What this
does not decide* each say so now. This ADR holds for
`internal/blobfs` until the cutover, and its decision is unchanged.
**Revised:** 2026-12-29 — a note only, with the cutover (part K9f of ADR 0069).
strata now mounts format 3 alone, and a namespace change and a `SETATTR` wait
for a consistency point before they are answered (ADR 0068 §6). So the gap
that this ADR accepts is closed, unless `--async-namespace` is given.
`NfsDurability_AnsweredBeforeCommit` flips to `MustHold` as §5 says, and
`NfsDurability_NoCommitBeforeReply` shows what the flag gives up. The code
that this ADR describes stays in `internal/blobfs` until part K11 removes it.
**Issue:** #83

## Context

Every statement about the code here was checked by reading it at `a78089a`,
the commit this ADR's branch was cut from. Code is cited by symbol, in
`internal/blobfs/fs.go` unless it says otherwise. No Go code was run; §5's TLC
results are from the session's runs.

**What happens now.** `Create`, `CreateExclusive`, `Mkdir` and `Symlink`
(through `createEntry`), `Remove` and `Rmdir` (through `unlink`), and `Rename`
each change the namespace in one hold of `FS.mu`, call `markDirty` and return.
The NFS handler answers success. Nothing has been stored: the change reaches
the bucket with the next `Sync` that seals after it. If the process ends
before that, the bucket still names the namespace of the last commit. `SetAttr`
behaves the same.

**What the protocol says.** RFC 1813 §1.6 (*Sources*) calls `CREATE`,
`MKDIR`, `SYMLINK`, `MKNOD`, `REMOVE`, `RMDIR`, `RENAME` and `LINK`
synchronous, with a `FILE_SYNC` `WRITE` and `COMMIT`: when one returns, the
client may assume that its data "is now on stable storage". strata refuses
`MKNOD` and `LINK`, so it departs from the RFC in the other six. `SETATTR` is
not in the list, and §3.3.2 says nothing either way.

**Why it matters.** The client does not send these calls again after a
restart. The write verifier, by which a client learns that it must resend, is
in the replies to `WRITE` and `COMMIT` only. So after a crash a file that was
created is gone, one that was removed is back, a rename is undone, and nobody
gets an error. The README's *Honest limitations* did not say so.

**What has changed since #83 was written.** ADR 0012 recorded the gap in *What
this does not decide*. Since then ADR 0033 has fixed #82: a clean shutdown
waits for the calls it admitted, then makes one final commit. So a clean
shutdown whose final commit succeeds no longer loses an answered call, and the
gap is a crash's alone.

**What the owner has decided**, as the session gave it:

- 2026-12-06, release plan for v0.1.0, decision 2: "#83 accepted and
  documented, not fixed (bound ≈ commit interval on crash); reclaim draft not
  revived, #83's ADR cites its decisions as the redesign target."
- 2026-12-06, decision 4, as ADR 0013 §1 records it: NfsDurability's slice for
  the synchronous procedures comes with this ADR, before the first release.
- 2026-11-05, for the redesign: "Synchronous NFS procedures are durable before
  the reply through group commit on the redesign's consistency point, with an
  opt-out flag. An intent log is revisited only on measured latency." No
  document on `main` held this decision; §4 records it.

## Decision

### 1. The gap is accepted until the redesign, and documented

strata goes on answering `CREATE` in all three modes, `MKDIR`, `SYMLINK`,
`REMOVE`, `RMDIR` and `RENAME` once the change is in memory, before any commit
holds it. `SETATTR` is answered the same way. No code changes.

`EXCLUSIVE` creates are covered like the others, and no worse: the verifier is
stored on the file's inode, so a crash loses both or neither, and a
retransmission of the create succeeds either way (ADR 0041 §4).

The README's *Honest limitations* says what a crash loses, for how long, and
what `fsync` does about it (§6).

### 2. How long a change can be lost

**While commits succeed**, a change is in the bucket at the latest one
`-commit-interval` (5 s by default) plus one commit after it is answered. Where
a commit takes longer than the interval, the bound is two commits.

The derivation: the worst case is a change made just after a commit's seal,
which that commit therefore does not hold. The next `Sync` begins when both
the commit in flight has ended and the committer's next tick has come, so
after the longer of the two, and it seals the change and then finishes. "One
commit" is a whole `Sync`: the first pass, which uploads every buffered byte
(up to about `-max-dirty`, 256 MiB by default, and without limit at 0), the
settle pass, the upload of the whole namespace, and the swap. No one has
measured it on a large tree.

An earlier commit can come from a `COMMIT`, a `FILE_SYNC` or `DATA_SYNC`
`WRITE` of at least one byte, or a write that waits for buffer space and drains
(ADR 0003 §4). Each is a whole `Sync`, so each stores every change answered
before it began.

**While commits fail there is no bound.** The store may be unreachable, the
root pointer in doubt, or a file's data impossible to flush (ADR 0040). The
mount stays `Writable`: the committer logs `periodic commit failed` at Error
and tries again at the next tick, and namespace changes are still answered
with success. Three kinds of call report the failure, as an I/O error: a
`COMMIT`, a stable `WRITE`, and, at the `-max-dirty` budget, the `WRITE` that
runs the drain and every `WRITE` still waiting when that drain fails,
`UNSTABLE` ones included (ADR 0003 §4). A waiting `WRITE` that finds room
before then is admitted, and an `UNSTABLE` one is answered with success. A
crash then loses everything since the last commit that succeeded.

**After divergence** (another writer's root pointer), every change is refused
with `NFS3ERR_STALE`. The changes answered since the last commit that
succeeded can never be committed by this mount, and even a clean shutdown
loses them; it reports the failure and exits with status 1.

### 3. What a crash leaves, and what a program can do

**Always one committed namespace, never a mixture.** A commit encodes the
whole namespace in one hold of `FS.mu`, and one swap of the root pointer makes
it current. So changes survive in the order they were made: if a later change
survives a crash, so does every earlier one. Two things look like exceptions:

- *Data that no `COMMIT` has covered.* An `UNSTABLE` write whose new size is in
  a commit but whose bytes are not reads as zeros after a crash. The RFC allows
  that, and a client that holds the data sends it again. A program that
  renames a file without syncing it first can find zeros under the new name.
- *An `UNCHECKED` `CREATE` that carries a size* is two changes, a `Create` and
  a `SetAttr`, and a commit can fall between them (ADR 0012 §6).

**`fsync` helps, when it reaches strata.** NFSv3 has no `fsync` call: it can
reach strata only as a `COMMIT` or a stable `WRITE`. One that does succeeds
only after a commit that holds every change answered before it, on any file.
What a client sends is the client's choice. The Linux client's source shows
that it sends one of the two when the file has data the server has not yet
confirmed as stable, and nothing:

- for a file with no such data;
- for a directory: `nfs_fsync_dir` returns 0 and sends nothing, with the
  comment "All directory operations under NFS are synchronous, so fsync() is a
  dummy operation." It relies on exactly the promise strata does not keep.

Closing a file opened for writing flushes it the same way there
(`nfs_file_flush`). What the macOS client sends was not checked
(Assumption 14).

**Write a temporary file, `fsync` it, rename it over the old one.** Where the
`fsync` reaches strata, it makes the whole temporary file durable, its name
included. The rename is then one change: after a crash the name holds the old
file or the new one, each whole. But the program can be told that the rename
succeeded and find it undone. To know that a rename is durable, a program can
afterwards write new data to any file and `fsync` it: once an `fsync` that
reaches strata has succeeded, the rename is stored. Waiting out §2's bound is
enough only while commits succeed, which a program on the mount cannot see.

**What counts as a crash.** Only `SIGINT` and `SIGTERM` start a clean shutdown
(`cmd/strata/main.go`). Any other end of the process is a crash, and that
includes `SIGHUP`, which a closing terminal sends and which ends a Go program
that does not handle it.

**A bucket in a local directory** is weaker against a power loss or a kernel
crash. `(*Local).Put` (`internal/store/local.go`) renames a temporary file
into place without flushing it to the disk, so even a commit that succeeded
can be lost. It is safe against the death of the strata process alone.

### 4. The target: the redesign commits before it replies

The owner's decision of 2026-11-05 is recorded here, and this ADR is its
authority:

- In the redesign, the synchronous procedures are durable before the reply.
- They get there by **group commit on the consistency point** (`docs/DESIGN.md`
  §5): a call waits for a consistency point that holds its change, and one
  consistency point answers every call waiting for it.
- A **flag opts out** of the wait, for the namespace procedures only:
  `CREATE`, `MKDIR`, `SYMLINK`, `REMOVE`, `RMDIR` and `RENAME`. `COMMIT` and a
  stable `WRITE`, which the RFC's list also holds, always wait, as
  `docs/DESIGN.md` §9 and `vfs.Commit`'s contract (§6) require. The decision of
  2026-11-05 does not state this scope; the owner confirmed it on 2026-12-12
  (Assumption 15). The flag's name and default are the redesign's to decide.
  *Decided since:* it is `--async-namespace` (ADR 0061, D13), the calls wait
  unless it is given, and it covers `SETATTR` too (ADR 0068 §6).
- An **intent log** is revisited only on measured latency. *Decided since:*
  ADR 0068 §15 leaves it a possible later choice, and ADR 0074 decides on a
  write cache on a local disk.

`docs/DESIGN.md` §5 and §9 now say so. Section 9's argument that the client's
memory replaces NVRAM covers the data of `UNSTABLE` writes only.

### 5. The gap in NfsDurability's terms

`docs/tla/NfsDurability.tla` gains a property and a `Fixes` member:

```tla
SyncOpsDurable == AnsweredCalls \subseteq committed
```

In every state, each call answered with success is in the bucket. No crash
action is needed: a crash in a state leaves that state's `committed`, so a
property of every state speaks of a crash at each of them.

`CommitBeforeReply` makes `Apply` leave every call waiting for a commit of its
own, as it leaves a sync call today. No code has it: it is §4's target. The
model gives each call its own commit rather than a shared one, which changes
no property, since under either a call is answered only once a commit holds
its change.

| Configuration | Expect | Shows |
|---|---|---|
| `NfsDurability_AnsweredBeforeCommit` | MustFail, `SyncOpsDurable` | today's design: a call is admitted, applied and answered, with nothing committed |
| `NfsDurability_CommitBeforeReply` | MustHold | with the member, every property of the module holds, shutdown's included |

Both have the constants of `NfsDurability.cfg` and run at tier smoke. The
first stays MustFail for as long as the gap is accepted, and flips when the
redesign commits before it replies (ADR 0013 §7). Both rows of `manifest.tsv`
are calibrated from the session's runs of 2026-12-12, and each came out as
expected. The first stops at the violation after `Admit`, `Apply` and
`Reply`, with exit status 12. The second finds no error in 540 distinct
states, its whole space.

The existing configurations do not change. They lack the member, so `Apply` is
what it was, and they do not list the property. The session ran the module's
eleven at `a78089a` and again with this change, and each kept its exit status
and its counts of generated and distinct states. `trace.tsv` does not change:
there is no new action, and a property or a member without Go has no row.

### 6. The documents

- `README.md`, *Honest limitations*, gains one bullet.
- `internal/vfs/vfs.go`: `Commit`, which had no doc comment, gains one. It
  says which methods may return before their change is durable, that no later
  call reports the loss of a namespace or attribute change, where the write
  verifier reports that of an `Unstable` `Write`, and that a `Commit`, or a
  stable `Write` of at least one byte, that returns nil has made every earlier
  change durable. That is today's behaviour, and the redesign's backend must
  keep it.
- `docs/DESIGN.md` §5, §9 and §16; `docs/tla/README.md`;
  `docs/vocabulary.md` V5.
- ADRs 0012, 0013, 0033 and 0041 each gain a pointer to this one.
- `CHANGES` gains no line, since no behaviour changes.

### 7. Tests

The documented behaviour is pinned by tests that pass on today's code. They
are not red tests. Existing tests pin part of it:
`TestExclusiveCreateAcrossARestart` for an exclusive create, and
`TestWriteFileSyncDurableWithoutCommit` and
`TestWriteDataSyncDurableWithoutCommit` for a stable write's own data. New
ones, in `internal/blobfs/namespace_durability_test.go`, must show, each with
a fresh read-only mount of the bucket standing for the mount after a crash:

- **N1.** Each of `Create`, `Mkdir`, `Symlink`, `Remove`, `Rmdir`, `Rename` and
  `SetAttr`, answered nil with no commit since, is absent from the fresh mount,
  which shows the state of the last commit.
- **N2.** After N1's changes, a `Commit` of one unrelated file that returns nil
  makes all of them visible to a fresh mount. So does a `FileSync` `Write` of
  one byte, and a `DataSync` one.
- **N3.** A temporary file is written and committed, then renamed over an old
  one. A fresh mount shows the old contents under the target and the whole new
  contents under the temporary name. After a `Sync`, it shows the new contents
  under the target and no temporary name.
- **N4.** With changes made in a known order and a `Sync` between two of them,
  a fresh mount shows every change before the `Sync` and none after it.

When the redesign closes the gap, N1 and N3 change with it, as the MustFail
configuration does.

## Assumptions

Each is a judgement call past the issue, the owner's decisions in *Context* and
the earlier ADRs. **The owner confirmed all fifteen, as written, on
2026-12-12**, as the session relayed it ("Accept all"), so none of them is any
longer awaiting confirmation.

1. **`SETATTR` is documented with the six procedures** (§1), though the RFC
   does not call it synchronous, because a user sees the same loss.
2. **The bound's wording** (§2): one interval plus one commit, or two commits
   where a commit takes longer than the interval. The owner's "≈ commit
   interval" is this for a small tree and little buffered data. It is derived
   by reading, not measured.
3. **No warning, metric or flag is added** to show uncommitted changes. An
   operator has the log, `periodic commit failed` above all.
4. **The model has no crash action** (§5), and `SyncOpsDurable` counts every
   answered call as one of the synchronous procedures (the module's J13 and
   J14).
5. **The names** `CommitBeforeReply`, `NfsDurability_AnsweredBeforeCommit` and
   `NfsDurability_CommitBeforeReply`, their bounds and their tier.
6. **Group commit is modelled as one commit per call** (§5; the module's J15).
7. **A MustFail row may stand for a gap that is accepted**, and stays until
   the redesign. `docs/tla/README.md` now says that such a gap counts as an
   open defect.
8. **`NfsDurability.tla` is checked against `a78089a`**, which ADR 0041 had
   left at `eaad27e`. Every symbol its trace rows name was read again.
9. **`vfs.Commit`'s contract** (§6). It binds the redesign's backend to a
   whole-filesystem commit, which its consistency point is.
10. **The text in `docs/DESIGN.md`** §5 and §9, including that the redesign
    decides the opt-out flag's name and default. Whether `SETATTR` waits too
    is left to the redesign. ADR 0068 decides that it does (its O1).
11. **The README names `SIGHUP` and local-directory buckets** (§3). Neither is
    in #83. Both decide what its reader may rely on.
12. **The pinning tests** (§7), and their file name.
13. **#83 closes with this ADR's pull request**, and the redesign's phase
    carries the target from §4.
14. **The clients.** Linux's behaviour is from its `master` source as fetched
    on 2026-12-12, not from a trace, and no Linux client has mounted strata
    yet (README, *Verified against*). macOS's is unchecked, though it is the
    one kernel client the README lists as tested, and the README says so.
15. **The opt-out flag covers the namespace procedures only** (§4), never
    `COMMIT` or a stable `WRITE`. The owner's decision of 2026-11-05 says
    "synchronous NFS procedures", a list that in RFC 1813 §1.6 includes both.
    Read literally, the flag would let a `COMMIT` be answered before its data
    is stored.

## Alternatives considered

- **Commit before each reply, in today's code.** It needs little code: call
  `Sync` before returning. Batching comes with it, since calls waiting on
  `commitMu` behind a commit find their changes stored by the first of them to
  run. But every commit encodes, compresses and uploads the whole namespace,
  so a program that makes one call at a time, such as `tar`, `cp -r`,
  `rm -r` or a build, would pay one such upload per file, and more as the
  tree grows. A call under load would wait for up to two. The owner decided
  against it for the first release.
- **A journal on the local disk.** It makes a change durable against the
  death of the process for the price of one local flush. It does not survive
  the loss of the host (`docs/DESIGN.md` §9), and it needs a format, a replay
  at mount, and a rule for a journal that belongs to another mount's history.
  Its replay would be a second way for the namespace to change, in code the
  redesign replaces. ADR 0074 decides on a write cache for the redesign. It
  stores whole consistency points on the disk and not a log of calls.
- **An intent log in the bucket.** One `PUT` per call or per group, a new kind
  of object, and a replay that has to agree with the root pointer's
  compare-and-swap. The owner revisits it only on measured latency.
- **A shorter default `-commit-interval`.** An operator can set one today. It
  narrows the window and never closes it, and each interval with a change in
  it costs a whole-namespace commit.
- **Leave SyncOpsDurable out of the specs**, since a property known to fail
  proves nothing new. Four documents promise the slice, the owner scheduled
  it, and the MustHold row checks that the target closes the gap without
  breaking ADR 0033's shutdown.

## Consequences

- A user can read what a crash loses before trusting strata with data.
- strata still breaks RFC 1813 §1.6 for six procedures, and a Linux client's
  `fsync` of a directory still reports a durability that strata does not give.
- `docs/tla/` has 61 configurations, two more than before.
- No state machine, policy or exemption is added, as no code is.

## What this does not decide

- **#44**: the write verifier, `UNSTABLE` against `COMMIT`, and a commit of one
  file alone for a stable write. Such a commit would have to keep
  `vfs.Commit`'s promise about earlier changes, or change it. For the redesign,
  ADR 0068 §3 and §6 settle it: the promise stays whole, and a file with a lost
  block refuses its own changes.
- **The redesign's group commit**: its batching, its flag, and how a call is
  answered when its commit fails with the change still in memory. ADR 0068 §7,
  §6 and §9 decide these three.
- **`SIGHUP` as a clean shutdown.** An issue is recommended (`enhancement`,
  `correctness`, `ops`).
- **Flushing a local bucket's objects to the disk.** An issue is recommended
  (`bug`, `correctness`).
- **What an operator sees while commits fail**, beyond the log.

## Sources

- RFC 1813, https://www.rfc-editor.org/rfc/rfc1813.txt, fetched 2026-12-12:
  §1.6, "Most data-modifying operations in the NFS protocol are synchronous",
  that the client can assume "any modified data associated with the request is
  now on stable storage", and the list of synchronous procedures. What is said
  here of §3.3.2, and of which replies carry the write verifier (§3.3.7), is
  #83's reading; those sections were not fetched again.
- Linux `fs/nfs/dir.c`,
  https://raw.githubusercontent.com/torvalds/linux/master/fs/nfs/dir.c,
  fetched 2026-12-12: `nfs_fsync_dir` and its comment.
- Linux `fs/nfs/file.c` and `fs/nfs/write.c`, from the same tree on the same
  day: `nfs_file_fsync` writes back dirty pages and calls `nfs_commit_inode`;
  `nfs_file_flush` calls `nfs_wb_all`, which does the same; and
  `__nfs_commit_inode` sends a `COMMIT` only if `nfs_scan_commit` finds
  requests that need one.
- Go `os/signal`, https://pkg.go.dev/os/signal, fetched 2026-12-12: "A SIGHUP,
  SIGINT, or SIGTERM signal causes the program to exit", and "The SIGHUP signal
  is sent when a program loses its controlling terminal."
