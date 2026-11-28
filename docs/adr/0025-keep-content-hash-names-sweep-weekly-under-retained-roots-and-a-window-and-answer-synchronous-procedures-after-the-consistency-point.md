# 0025. Keep content-hash block names, reclaim by a weekly mark and listing under retained roots and a window, and answer a synchronous procedure after its consistency point

**Status:** Accepted
**Date:** 2026-11-05
**Issue:** #9, #18, #30, #83, #106, #111; the direction for #17 and #54; #153
deferred

## Context

**The owner's decisions.** Recorded as the session gave them on 2026-11-05,
in two rounds the same day. They are decided; this ADR records each with its
reasons and the alternatives it beat, and reopens none. Nothing here claims
any approval beyond them.

1. Keep content-hash block names. Do not rebase the design on ZFS.
2. Design scale: up to 10^8 files and 1 PiB, stated in `docs/DESIGN.md` §15
   so the sweeper is sized against it. In the second round the owner set the
   workload and the reclaim target, in these words: "It's not going to be a
   universal fit-for-all filesystem. The most use cases will be cloud like
   storage patterns. I think weekly target is fine here." So a full mark on
   every sweep stands, and the default sweep interval is weekly.
3. Reclaim. In the first round: the assessment's option C now, with
   per-consistency-point manifests. In the second round the owner deferred
   the manifests to issue #153, "Record each consistency point's hashes in a
   manifest, so a routine sweep needs no bucket listing", and **sweeping uses
   a full listing**. What stands from the first round: the mark is from
   every retained root; the age rule's reference time is the store's clock,
   never the sweeper's; the delete batch size is a probed parameter.
4. Retained roots and rewind, now: `fsinfo` keeps recent committed roots,
   which the mark includes. This closes §8's stale-reader gap and answers
   ADR 0019's open question about retention. K and W are the architect's to
   pick, under *Assumptions*.
5. Synchronous NFS procedures are durable before the reply: conformant by
   default through group commit on the redesign's consistency point, with an
   opt-out flag for operators who prefer the current latency. An intent log
   is revisited only on measured latency.
6. Hash-ordered directories with hash cookies, settled before phase 3. This
   ADR records the direction and the cookie semantics; the first-key index is
   phase 3's ADR's.
7. §3's upload probe is decided by a phase-1 measurement on ECS, defaulting
   to an unconditional PUT with a bounded known set.
8. Encryption direction for #17: a keyed hash, convergent within the
   filesystem, with equality visible only to key holders. The ADR for it
   remains #17's.
9. ECS metadata and its index: no dependency; any use stays optional.

**The assessment this builds on**, the earlier architect's read-only report
on whether to rename blocks, is the source of most of the alternatives below
and of the arithmetic §1 corrects. `supervisor` found four faults in it,
each corrected here rather than carried over (Assumption 2):

- it claimed to have read `internal/blobfs/commit.go` and had not, and read
  `internal/store/s3.go` and `docs/vocabulary.md` only in part. *What the
  code has* below says what was read for this ADR, whole or in part;
- it labelled as fact that ZFS frees a destroyed dataset's queued blocks in
  the background, which its source did not confirm, and spoke of `zdb -b`,
  the spacemap log, the meta-dnode and the uberblock ring from memory.
  *Sources* says which ZFS statements were verified for this ADR and which
  rest on memory; no decision below depends on any of them;
- it said `FS.Stats` returns "only cache figures". `FS.Stats`, in
  `internal/blobfs/fs.go`, returns the epoch, the inode count, and the
  cache's hits, misses and bytes. The point it was making stands: nothing
  counts known-set hits, `Head` hits or uploads;
- its scale table had no column for the owner's envelope. §1 below gives
  one, and corrects the arithmetic the session derived from it.

**What the code has**, read at `897c1c5`, the commit this branch was cut
from. Read whole: `internal/blobfs/commit.go` (every function from
`loadOrInit` to `committer`), `internal/store/store.go`,
`internal/store/s3.go`, `internal/vfs/vfs.go`, `cmd/strata/check.go`. Read
in part: `internal/blobfs/fs.go`, the `FS` struct's `knownMu`, `knownChunks`
and `writeVerf` fields, `New`'s initialisation of them, `Run`, `Stats`,
`loadChunk`, `markKnown`, `isKnown`, `putChunk`, `syncFileAndNamespace`,
`commitFile`'s head and `Commit`'s head; `cmd/strata/main.go`, its flag
declarations; `internal/nfs/nfs3.go`, the signatures of `write`, `create`,
`mkdir`, `symlink`, `remove`, `rename`, `link` and `commit` and the lines
around them. PR #152, open against `origin/main`, changes `loadChunk`'s
behaviour; every sentence below describes `897c1c5` and not that PR.

- `putChunk` hashes a chunk; returns at once if `isKnown` finds the hash in
  `FS.knownChunks`, an unbounded map under `knownMu`; otherwise `Head`s the
  key and, if it exists, marks it known and skips the upload, on the comment
  "an object that exists is necessarily the right one"; otherwise `Put`s it,
  marks it known and caches it. `loadChunk` answers a hole with zeros,
  serves a cache hit, else `Get`s the key, maps `store.ErrNotFound` to
  `vfs.ErrIO` with an `Error` record, and then, unless `FS.skipVerify` is
  set (the configuration `-verify-chunks=false` reaches), hashes the body and
  returns `vfs.ErrIO` on a mismatch; a body that passes, or any body when
  verification is skipped, is cached and marked known. Nothing in
  `internal/blobfs` deletes a chunk.
- `Sync`, `seal`, `commitSealed` and `applyLocked` are as ADR 0023 pins
  them: `commitMu` keeps one commit in flight; the seal copies `FS.changes`;
  `applyLocked` sets `epoch`, `rootETag` and `rootSnapshot`, clears `dirty`
  only if nothing changed since the seal, and calls `schedulePrune(s.key)`.
  `resolveRoot` reads the root pointer holding no lock and applies
  `classifyRoot`'s verdict under `FS.mu`, firing `mountDiverge` on
  `probeTheirs`. `schedulePrune` guards on `FS.retention` and `FS.pruning`
  and runs `pruneSnapshots` under a 60 s context; `pruneSnapshots` lists
  `snapshotPrefix` a thousand keys a page, deletes what `prunable` returns,
  one `Delete` per key, and never reads the root pointer. `committer` runs
  `Sync` on every tick of `-commit-interval` and once more at shutdown.
  `Commit` (the NFS `COMMIT`) flushes its file and calls `Sync`;
  `syncFileAndNamespace`, which a `FILE_SYNC` or `DATA_SYNC` write runs,
  does the same. The handlers `create`, `mkdir`, `symlink`, `remove`,
  `rename` call no `Sync`: a namespace change is acknowledged from memory
  and reaches the bucket at the committer's next tick, 5 s by default.
  `link` and `mknod` are not implemented.
- `store.Store` has `Get`, `GetRange`, `Head`, `Put`, `Delete`, `List`,
  `PutIfMatch`, `Name` and `GetWithETag`. `ObjectInfo` is `Key`, `Size` and
  `ETag`: no `LastModified`, though `S3.List` parses a `ListObjectsV2` page
  that carries one per object and `S3.Head` reads a response that carries
  `Last-Modified`. `S3.Delete` sends one `DELETE` per key; there is no
  multi-object delete. `S3.List` reads pages of up to 1,000 keys in key
  order.
- `-check` runs ten probes: round trip, awkward keys, range, `HEAD` ETag,
  missing-is-not-found, list (whose detail reads "listing is needed to prune
  old snapshots"), delete, and three conditional writes. None measures
  throughput, listing rate or multi-object delete.
- `vfs.FS` has `Commit(ctx, h, off, count)` with no `Caller`, and the
  namespace methods ADR 0014 §6 stages; nothing in it promises durability of
  a namespace change on return. `vfs.DirEntry.Cookie`'s doc comment reserves
  the values 0, 1 and 2, which "must never be issued for a real entry": 0 is
  the start of the directory, and a backend that synthesises `.` and `..`
  gives them 1 and 2 and returns them first.

**What the ADRs say.** ADR 0001 pins the 40-byte reference and leaves "how a
directory locates the block holding a name" to phase 3; its argument for
spans rests on `dirent` entries being variable-length, not on their order,
which only `docs/DESIGN.md` §4 fixed, as sorted by name. ADR 0012 *What this
does not decide* names "namespace operations answered before they are
committed, against RFC 1813 §1.6" and recommends an issue, which is #83.
ADR 0013 §1 has the redesign's consistency point and sweeper specified
before their code (phases 4 and 6), says the sweeper's spec covers
deduplication (its Assumption 12: §8 "says what must not be swept, and
nothing about an upload skipped because its chunk was present"), and §4 says
FileData's three folds rest on nothing deleting chunks. ADR 0018 §1 and §2
give the state rule, the policy rule and what a caller is; §5 what is
security-relevant, and that the mount mode is, since `mutable()` reads it.
ADR 0019 §1 has a prune pass never delete the snapshot the root pointer
names, and its *What this does not decide* leaves "chunk garbage collection
(§8), and whether the redesign keeps a retention count at all". ADR 0022 §6
decides that root-pointer knowledge is not security-relevant, since
`mutable()` does not read it. ADR 0023 §1 and §3 serialise commits on
`commitMu` and have a later commit carry what an earlier one missed; its §7
records that a change "is acknowledged to its caller as every change is,
before any commit holds it", of the proof of concept.

**What this constrains.** `docs/DESIGN.md` §3, §4, §5, §6, §8, §9, §10, §11,
§13, §14, §15 and §16; the phase-3, phase-4 and phase-6 ADRs and the specs
ADR 0013 §1 requires of phases 4 and 6; the `store.Store` additions phase 6
needs; `cmd/strata`'s flags for the sweeper and the opt-out; and, by
cross-reference only, ADRs 0001, 0012, 0013 and 0019. It changes no code,
no test and nothing in `docs/tla/`.

## Decision

### 1. Names stay content hashes, and the envelope the sweeper is sized for

**A block's key stays the prefix and the hash of its body** (`docs/DESIGN.md`
§3), and the 40-byte reference of ADR 0001 stands. The decision is the
owner's (decision 1); the reason it records is the assessment's framing:
naming is not the choice, reclaim is. A block named by its content may be
referenced from any number of places, so knowing that its last reference
died needs either a single referrer (no deduplication) or a reference-count
index. Content addressing keeps deduplication of the write stream, an
idempotent upload, snapshots and clones as one copied root inode,
replication as a copy of absent keys, the 40-byte reference and the
capability property of §3; what it costs is a reachability walk per sweep,
which this section sizes. Allocated ids with checksums in the parent,
deadlists and livelists (ZFS's shape), and allocated ids with a
deduplication index (ZFS's dedup table) are *Alternatives* B and E.

**The envelope** (decision 2): up to 10^8 files and 1 PiB in one bucket, for
cloud-like storage patterns, with a weekly reclaim target. "Cloud-like" is
read here as object-store-shaped use of a filesystem: backups, media,
datasets, images and logs, written whole and read back, rarely rewritten in
place, and more often larger than one chunk than not (Assumption 3). That
reading fixes the one number the mark's cost turns on. A leaf's hash is read
from its parent, so the mark fetches no data block and no `dirent` block; it
fetches every inode-file block and every indirect block, and every file
larger than one chunk has at least one indirect block of its own. Call the
number of indirect blocks *N*.

| Quantity at the envelope | Count | Fetched by the mark |
|---|---|---|
| data objects (1 PiB at 1 MiB) | 1.07 × 10^9 | no |
| `dirent` blocks | up to one per directory | no |
| inode-file blocks (256 inodes each) | 3.9 × 10^5 (25.6 GB) | yes |
| the inode file's own indirect blocks | about 240 | yes |
| indirect blocks of files and directories, *N* | about 0.7 × 10^6 if a few huge files hold the bytes; about 10^8 if most files exceed a chunk | yes |

So a mark makes about 0.4 × 10^6 + *N* GETs. At 2,000 requests per second,
a planning rate between AWS's documented 3,500 and 5,500 per prefix and
**unmeasured on ECS** (*Sources*), that is about 9 minutes at the low end
(1.1 × 10^6 GETs), about 1.4 hours if 10^7 files exceed a chunk, and about
14 hours at the high end (10^8 GETs). Under the cloud-like reading the high
end is the likely one, so **the sweeper is sized against it: about 14 hours
of mark**, plus the listing: 1.07 × 10^9 objects at 1,000 keys a page is
1.1 × 10^6 pages, about 9 minutes more. The mark set holds every reachable
hash, about 1.2 × 10^9 to 1.3 × 10^9: as a Go map that is tens of
gigabytes, so it is a Bloom filter, about 1.5 GB at a 1% false-positive
rate (9.6 bits per entry, from m/n = −ln p / (ln 2)²), or a sorted file; §2
says why either is safe. Every figure in this paragraph is derived from the
envelope and the planning rate, and none is measured.

The session's earlier figure, about 1.1 M GETs plus 1.07 M listing pages,
about 18 minutes, is this table's low end: it counted indirect blocks as if
packed 1,638 entries full, which holds only when a few huge files hold the
bytes, and it counted `dirent` blocks, which the mark does not read.

**The weekly target answers the assessment's own tests.** The assessment
said that content-hash names stand "if a full sweep fits the reclaim latency
the operator will accept (my judgement: under an hour, daily)", and that "a
reclaim-latency requirement that forbids a full mark at the chosen interval"
would make option B's local reclaim earn its complexity. The owner's chosen
interval is a week and the accepted reclaim latency is a week, not an hour:
a 14-hour mark, with the window of §3, fits inside one weekly sweep with
days to spare, so the condition that would favour B is not met. What the
weekly target costs is that a block dropped on Monday is reclaimed about a
week later at the earliest (§2, §3).

### 2. Reclaim: a full mark from every retained root, a full listing, and a window before deleting

`docs/DESIGN.md` §8 is rewritten to this shape. Every sweep marks in full
and lists in full; the manifests the assessment proposed are deferred to
#153 (*Alternatives*).

**Why a full mark on every sweep.** The only sound test for deleting a block
under sharing is that no retained root reaches it, and that test cannot be
maintained incrementally without reference counts. A mark set carried
forward between full marks has two forms, and neither reclaims safely. If it
only grows, as the assessment's did (its routine sweep added "manifests'
new hashes since the last full mark", and it said the set "only grows
between full marks" and that losing it was safe), it is sound but reclaims
almost nothing: every block dropped since the full mark was reachable then,
so it is still in the set, and the only candidates that test as unmarked are
blocks that were never reachable at all. If instead the set is reduced by
what later points dropped, it is unsound: a block dropped from one subtree
may still be reachable through another, through a named snapshot or through
a retained root, and only a walk from every root can tell. Reference counts
would make the test incremental, and are *Alternatives* E's price. So each
sweep walks every retained root, and the weekly target (§1) is what makes
that affordable.

**A sweep** runs in the one writing mount, as a goroutine of it, or apart
from every mount, in a process of its own, only when no mount writes the
bucket (Assumption 5). Its steps:

1. **Begin.** Write the sweep marker, one mutable object at a key of its own
   (Assumption 6), and take its store time as the sweep's reference time
   *t0*: the `LastModified` the store reports for it, never the sweeper's
   clock (decision 3). Read `fsinfo` with its ETag. In the writing mount the
   ETag must be the one the mount's last swap gave it, with root-pointer
   knowledge `Known` and the mode `Writable`; otherwise the sweep does not
   begin. From here on the writing mount records in **`referenced`** every
   hash that a consistency point sealed since, or in flight at this instant,
   references newly: the hashes it computed for its new blocks, whether it
   uploads them or finds them present (§4). At most one point is in flight,
   by ADR 0023 §4.
2. **Mark.** Walk from every root `fsinfo` names: the active root, every
   named snapshot's root and the K rewind roots (§3). Record every hash
   reached. The **mark set** may be a superset of what was reached and is
   never a subset: a Bloom filter's false positive keeps garbage, which is
   safe, and a false negative would delete live data, which no structure
   here may produce. The **visited set**, which stops the walk descending
   twice into one metadata block, is exact: a false positive there would
   skip a subtree never walked. Shared subtrees are still visited once,
   which is what makes marking from many roots cost the change between them
   rather than their sum. At the envelope an exact set of every metadata
   hash is several gigabytes; phase 6 may instead compare inode records
   across roots, since an unchanged record names an unchanged tree
   (Assumption 7).
3. **List.** After the mark, list every object under `b/` and `m/`,
   streaming each page against the mark set. A **candidate** is a listed
   object that is unmarked and whose `LastModified`, which the listing
   gives for every object, is not after *t0* (the age rule, decision 3).
   Listing after the mark, not before, means the listing is streamed once
   and never stored, and that a block uploaded during the mark shows its
   fresh `LastModified` (Assumption 8).
4. **Wait.** Delete nothing before *t0* + W, however soon the mark and the
   listing finish (§3).
5. **Delete.** A candidate is deleted only if **`Deletable`** holds (§7): it
   is unmarked, its `LastModified` is not after *t0*, and it is not in
   `referenced`. Before each batch the sweeper reads `fsinfo`'s ETag and
   stops if it is not the one it began with, or, in the writing mount, the
   one the mount's own later swap gave it: another writer has moved the
   root, and the mark describes a tree that is no longer the filesystem
   (Assumption 9). Deletes go in batches of the size `-check` has probed
   for the store, with single `DELETE` as the fallback (decision 3;
   Assumption 10). In the writing mount a batch runs while no consistency
   point is uploading, and each deleted hash is removed from the known set,
   so no later upload is skipped on knowledge the sweep made false (§4).
6. **End.** Delete the marker and stop recording `referenced`.

A **dry run** makes steps 1 to 3 and reports what it would delete, deleting
nothing, the marker included (`docs/DESIGN.md` §12). **The sweeper keeps no
state the bucket does not hold**: a sweep that crashes or is stopped leaves
its candidates for the next, which begins at step 1; there is nothing to
lose and nothing to repair. A sweep may also **verify** each object's body
against its key as it lists (#9), which reads the whole bucket and is run on
purpose, never by default. The default interval is **weekly** (decision 2);
the flags are phase 6's (Assumption 11).

**What a sweep costs.** The mark of §1, about 14 hours at the envelope's
high end; the listing, about 9 minutes; one marker write and one `fsinfo`
read per batch; and the deletes, one request per batch of the probed size.
A sweep spans at least W from its marker to its first delete (§3), so with
the defaults a sweep is about a day long and runs once a week. The load it
puts on the store for those hours is real, and bounding its rate is phase
6's (*What this does not decide*).

### 3. Retained roots: K for rewind, W for readers

`fsinfo` keeps the **K most recent committed roots** (decision 4), each as
its 256-byte root inode with its epoch; the table's format is phase 4's.
Every consistency point enters its new root and drops the oldest. They are
for **rewind**: an operator's tool (#10, #79) can make any of them the
active root again, as `zpool import -F` discards "the last few
transactions" (*Sources*). They are retained roots, so the mark includes
them, and a rewind therefore never lands on a tree whose blocks a sweep has
taken.

**W is a window, and it protects readers by delaying deletion, not by
retaining their roots.** A sweep deletes nothing before *t0* + W (§2,
step 4). A **reader**, a read-only mount or any process that resolved blocks
from a root, re-reads `fsinfo` at least every W/2 and finishes each
operation within W/2 of the read it is based on. Why that is enough: every
delete happens at some *td* ≥ *t0* + W, so a fetch at or after *td* is based
on an `fsinfo` read at or after *td* − W/2 ≥ *t0* + W/2, which is after the
mark began. A root that was active after *t0* descends from the root that
was active at *t0* by consistency points sealed since, each of which adds
only the references it computed; so every block it reaches was either
reachable at *t0*, hence marked, or introduced by a point sealed since,
hence in `referenced` (§4), and in neither case is it deleted. Nothing is
deleted before *td*, so an earlier fetch is safe whatever root it used. A
reader that holds a root for longer than W/2 is outside the rule, and what
it meets is `ErrIO` on a deleted block, never wrong bytes, since fetching
verifies; a tool that works from one root for longer re-reads `fsinfo` and
continues, which content addressing makes cheap, since an unchanged subtree
has the same hash under the new root. The redesign's read-only mount refreshes
accordingly, and a mount that cannot refresh keeps serving.

The same argument covers a named snapshot deleted while a reader browses it:
the deletion is a consistency point at some *ts*; for the snapshot's
exclusive blocks to be candidates, *ts* must be before *t0*; the reader saw
the snapshot in an `fsinfo` read before *ts* and stops using it within W/2,
before *t0* + W/2, and so before any delete.

**Why not retain the roots of the window instead.** Marking from every root
committed inside W would need every such root to be findable at *t0*. In
`fsinfo` that is thousands of root inodes in the object every point swaps,
since group commit (§6) puts no floor under the interval between points;
and thinning them leaves a reader on a thinned root unprotected for a block
that lived only between its neighbours. The manifests of #153 would have
carried the roots, and are deferred. Delaying the deletes needs no record
of any root, and gives the same guarantee to every reader that refreshes.

**The values** (Assumption 12): K = 16, W = 24 hours. Both are fields of
`fsinfo`, set when a filesystem is created and changed only by a tool, so
that every reader and every sweeper of a bucket uses one W; a reader learns
W from the `fsinfo` it reads. K is a count because rewind wants a count of
recent commits; it carries no safety and a burst of points can exhaust it
in seconds without harm. W is a time because a reader's staleness is a time.

**A 14-hour mark against W.** W does not bound the mark, and the mark does
not shorten W: the first delete waits for whichever ends later, *t0* + W or
the mark and the listing. With a 14-hour mark and W = 24 hours the deletes
begin 24 hours after the marker; with a 30-hour mark they begin after the
listing, and readers are no less safe, since the argument above needs only
*td* ≥ *t0* + W. What a long mark does touch: `referenced` is kept for the
whole sweep, so it holds a day's worth of a mount's new hashes, which at a
thousand uploads a second is about 10^8 entries, far too many for an exact
set beside the mark set, so `referenced` may be a filter too, a false
positive keeping garbage (§4); a mount restarted inside the sweep loses the
sweep, which the next weekly sweep redoes, and the marker it left is
overwritten; the store carries the mark's load for those hours; and the K
roots walked are those `fsinfo` named at *t0*, which are immutable blocks,
so a mark that outlives many points reads a consistent tree throughout.
Nothing else in this section or §8 of the design depends on the mark's
length (Assumption 13).

**What this answers.** ADR 0019 left open whether the redesign keeps a
retention count: it keeps one count, K, for rewind, and one time, W, for
readers, and no count of snapshot objects, since the redesign has none.
ADR 0019 §1's rule, that nothing the active root names is deleted, is kept
and widened: nothing any root `fsinfo` names is deleted. §8's stale-reader
gap, which the assessment found, is closed for readers that refresh inside
W/2.

### 4. Closing #111 without a manifest

**The hole.** #111, as the assessment characterised it: a consistency point
references a block without uploading it, because the mount's known set says
it is present or a `HEAD` found it, while a sweep that marked before the
point's root was swapped finds the block unmarked and old and deletes it;
the swapped root then names a block the bucket no longer holds. The age rule
alone does not close it, since the block *is* old. The earlier assessment
noted that an unconditional `PUT` refreshes `LastModified`, so a block
re-uploaded rather than skipped is spared by the age rule, leaving only the
skip path. That is not enough on its own, for two reasons. The sweeper
learns a block's `LastModified` from a listing page read at one instant; a
`PUT` after that instant and before the batch's `DELETE` is invisible to it,
and the `DELETE` lands on the fresh object. And the store offers no call
that orders one process's `PUT` against another's `DELETE` of a key: AWS
documents a conditional delete on `ETag`, but a block re-uploaded with the
same bytes has the same ETag, and a condition on modification time exists
only for directory buckets (*Sources*); ECS's support for either is unknown.
So every closure needs the sweeper and the uploader to share something the
store does not provide, which in the redesign they can, since both live in
the one writing mount.

**The mechanism**, the smallest I can find, in three parts, all in memory
and none in the bucket (Assumption 14):

1. **`referenced`.** From the sweep's first instant the mount records every
   hash a consistency point references newly: at the seal, after the
   bottom-up hashing of step 2 of `docs/DESIGN.md` §5, the point knows the
   hash of every block it will upload or skip, and adds them all before any
   upload begins; the point in flight when the sweep begins contributes its
   hashes at once. The set is cleared when the sweep ends. It may be exact
   or a filter; a false positive keeps garbage.
2. **Uploads and delete batches exclude each other.** A consistency point's
   upload fan-out and a sweep's delete batch never overlap: a lock the
   fan-out holds shared and the batch holds exclusively, in ADR 0023 §4's
   order, which phase 6 names (Assumption 15). In the redesign nothing is
   uploaded outside a fan-out (`docs/DESIGN.md` §5), so this covers every
   `PUT` of a block.
3. **A deleted hash leaves the known set.** Inside the batch, before the
   lock is released, every hash the batch deleted is removed from the known
   set of `docs/DESIGN.md` §3.

**Why that closes it**, for each path a block can take during a sweep. Let
*b* be a candidate: unmarked, with `LastModified` not after *t0*.

- *A point skips b because the known set says it is present.* Either the
  point sealed before the batch filtered its candidates, and then *b* is in
  `referenced` and the batch skips it; or the batch ran first, deleted *b*
  and removed it from the known set, and the point's fan-out, which the
  exclusion orders after the batch, finds *b* unknown and uploads it. The
  window between a point's fan-out and its swap is covered too: *b* entered
  `referenced` at the seal, before the fan-out, so a batch between the
  fan-out and the swap skips it.
- *A point skips b because a `HEAD` found it* (if the phase-1 measurement
  keeps the probe). The `HEAD` is made in the fan-out, which the exclusion
  keeps apart from any batch: a batch before it has deleted *b*, so the
  `HEAD` finds nothing and the point uploads; a batch after it skips *b*,
  which the seal put in `referenced`.
- *A point uploads b*, the same bytes under the same key. The exclusion
  orders the `PUT` and the `DELETE`: a `DELETE` first is followed by a
  `PUT` that recreates *b*; a `PUT` first is followed by a batch that
  skips *b*, since the seal put it in `referenced`. The listing's stale
  `LastModified` does not matter, because `referenced` decides.
- *A point in flight when the sweep began* contributed its hashes at the
  sweep's first instant, so its blocks, uploaded or skipped before or after
  *t0*, are never candidates it loses.

**Where no mount writes**, which is the stand-alone sweeper's precondition
(Assumption 5), `referenced` is empty and the hole does not open; the
`fsinfo` check before each batch (§2, step 5) stops the sweep if a writer
appears, within one batch, and the residual, a swap landing between that
check and the batch's deletes, is the precondition's to keep, not the
sweeper's to close. The manifests of #153 would have given a sweeper apart
from the writer a store-side record of what points referenced; without them
the stand-alone form rests on the operator's assertion, and this ADR says so
rather than pretend otherwise.

### 5. The safety argument, in full

Everything that could delete live data, and what prevents it. Live means
reachable from a root `fsinfo` names, or from a consistency point that will
swap.

- **A reader on an older root.** Nothing is deleted before *t0* + W, and a
  reader that refreshes inside W/2 is by then on a root active after *t0*,
  whose blocks are marked or in `referenced` (§3). A reader that holds a
  root longer is outside the rule, and meets `ErrIO`, never wrong bytes.
- **A revived hash skipped at upload, or re-uploaded (#111).** `referenced`,
  the exclusion and the known-set removal, as §4 argues path by path.
- **A consistency point in flight when the sweep begins.** Its hashes are in
  `referenced` from the sweep's first instant (§4).
- **A crash orphan.** A point that uploaded blocks and never swapped leaves
  objects nothing names. The listing finds them; they are unmarked and, once
  a sweep begins after they were written, old; they are deleted after the
  window. Nothing can reference them meanwhile: a restarted mount loads the
  `fsinfo` the swap never moved, and references only what it names and what
  its own points compute, which `referenced` covers (§4; `docs/DESIGN.md`
  §10).
- **The listing's staleness.** A page lists an object as it was when the
  page was read. An object uploaded after the page is not on it and is not
  a candidate; one re-uploaded after the page shows its old time, and
  `referenced` protects it (§4); one deleted by nobody but the sweep is as
  listed.
- **The sweeper's lost state.** There is none to lose: every sweep rebuilds
  the mark and the candidates from the bucket (§2). A crash during the
  deletes leaves candidates for the next sweep, which finds them again.
- **The clock.** Every time the sweeper compares is the store's: the
  marker's `LastModified` for *t0*, each listed object's for the age rule.
  The sweeper's own clock decides nothing (decision 3). A reader's refresh
  period is kept on the reader's clock, against a W of hours, which is why
  W/2 and not W is its bound (Assumption 12).
- **A second writer.** Two writable mounts of one bucket are a
  misconfiguration the design detects after the fact, when one of them
  diverges at its swap. Between the second writer's swap and the first's
  detection, the first's sweeper would be marking from a tree that is no
  longer the filesystem. The check before each batch (§2, step 5) narrows
  the exposure to one batch, and a sweep begins only while the mount's root
  knowledge is `Known`; what remains is a residual of the single-writer
  rule, recorded as such (Assumption 9), and the phase-6 spec models it.
- **A false positive in the mark set or in `referenced`** keeps garbage
  until a later sweep, whose filter is seeded differently, finds it. A
  false negative cannot occur in a Bloom filter or a sorted file, and no
  structure that could give one is allowed (§2, step 2).
- **A `DELETE` retried by `S3.do`** after a lost reply deletes the same key
  again, which the sweep had decided already; a `DELETE` that takes effect
  after its call has returned is outside the model, as it is for every
  store call (ADR 0013 Assumption 5).

Every mechanism above fails in the safe direction: a doubt keeps an object.
The one place that does not is the second writer, which the design already
forbids and which the batch check only narrows.

### 6. Synchronous procedures wait for the consistency point

**The rule** (decision 5). In the redesign, a procedure that RFC 1813 §1.6
lists as synchronous is answered only after a consistency point that holds
its change has succeeded. The list, verified for this ADR (*Sources*):
"WRITE (with stable flag set to FILE_SYNC), CREATE, MKDIR, SYMLINK, MKNOD,
REMOVE, RMDIR, RENAME, LINK, and COMMIT". `SETATTR` is not in it and does
not wait, as ADR 0012's *Sources* found. `WRITE` with `FILE_SYNC` or
`DATA_SYNC` and `COMMIT` already wait, since the proof of concept runs a
`Sync` for each (*Context*); what this adds is the namespace procedures:
`CREATE`, `MKDIR`, `SYMLINK`, `REMOVE`, `RMDIR` and `RENAME`, and `MKNOD`
and `LINK` if they are ever implemented.

**What a procedure waits for.** Its change is made as every change is, in
one hold of the namespace lock that marks the namespace dirty and advances
the change count (ADR 0023 §3). It then waits, holding no lock, until a
consistency point whose seal came after its change has **succeeded**: its
swap took effect and was applied, or its root was adopted after a swap in
doubt (ADR 0022). With ADR 0023's rules this is group commit with no new
mechanism: one point is in flight at a time (`commitMu`), a change made
during a flight leaves the namespace dirty and is in the next point, and a
point carries everything sealed since the last. So a waiter waits for at
most two points, and every change made while one point is in flight is
committed together by the next. The committer runs a point at once when
anyone is waiting, rather than at its next tick, and the interval stays the
bound for changes nothing waits on (Assumption 16). The seal also hands the
point's hashes to a sweep in progress (§4).

**When the point fails.** A point that fails for a store error is retried
with a bounded backoff while anyone waits (Assumption 17); the waiters keep
waiting, since a reply would claim stable storage the change has not
reached. A waiter returns an error only when the change can never be made
durable by this mount: the mount has diverged, or is closing with its final
commit failed. The error is `vfs.ErrIO` (Assumption 18). A waiter whose
call's context ends returns the context's error, and its change stays in the
namespace for the next point, as any unacknowledged change does.

**Where the wait lives.** In the backend, inside the `vfs.FS` methods the
procedures map to: `Create`, `Mkdir`, `Symlink`, `Remove`, `Rmdir` and
`Rename` return once the change is durable, unless the mount was opted out.
The NFS layer does not change, which keeps `docs/DESIGN.md` §14's promise
that the protocol layers carry over (Assumption 19). The `vfs.FS` doc
comments gain the promise when phase 4's ADR lands it, since that is the
first code written against it.

**The opt-out** (decision 5; Assumption 20): the flag **`-async-namespace`**,
`Config.AsyncNamespace` in the backend. With it, the six namespace methods
return as soon as their change is in memory, as the proof of concept's do,
and the change reaches the bucket at the next consistency point, so a crash
before then loses changes the client was told were complete. It promises
nothing weaker for `COMMIT` or for `FILE_SYNC` and `DATA_SYNC` writes, which
wait as before: the UNSTABLE/COMMIT contract of §9 is what clients rely on
for data, and no flag loosens it. A mount started with it logs one record at
`Warn` at start-up, before it serves anything, whose message is
`async namespace: CREATE, MKDIR, SYMLINK, REMOVE, RMDIR and RENAME are
acknowledged before their changes are durable (RFC 1813 section 1.6); a
crash loses changes made since the last consistency point`, and FSINFO
advertises nothing about it, since the protocol has no field for it.

**The proof of concept does not change** (the brief's question on #83;
Assumption 21). Three reasons. First, the proof of concept's commit is
O(filesystem): it serialises the whole namespace as one gzipped document
(`docs/DESIGN.md` §11), so making every `CREATE` wait for one would put a
whole-namespace upload behind every namespace change, and a metadata-heavy
workload, an untar or a `git checkout`, would run orders of magnitude
slower; that is the cost the redesign exists to remove, not one to pay
twice. Second, ADR 0013 §1 and §8 require `NfsDurability.tla` before the
change, and it is not written and waits on the lifecycle ADR; a spec round
spent on code that phase 4 replaces is a spec round lost. Third, the flag
and its promise should be introduced once, with the behaviour they modify.
The cost is honest and recorded: until the redesign's phase 4, a crash of
the proof of concept loses up to `-commit-interval` of acknowledged
namespace changes, and the client is not told. #83 narrows to phase 4 and
the NfsDurability spec (§12).

**An intent log** is not built (decision 5). It would halve the reply
latency at best, one `PUT` per operation against a point's two round trips,
and would cost a replay protocol, a second-writer rule for log entries and
the lifecycle work ADR 0013 §1 names. It is revisited only if the group
commit's measured latency on ECS demands it (*What this does not decide*).

### 7. The state and policy rules

Under CLAUDE.md's rules and ADR 0018:

- **The sweeper's phases are a machine.** Begun, marking, listing, waiting,
  deleting, ended, stopped: a lifecycle whose legal next step depends on
  where it is, read by the mount's commit path (the exclusion of §4) and by
  whatever reports it. Phase 6's ADR writes its `internal/fsm` table (ADR
  0014 §2, §3), names its states and events in `docs/vocabulary.md` under
  ADR 0013 §5, and names the lock that serialises its `Fire` calls. No
  exemption is granted here, and none is expected: a sweep is neither a hot
  path nor pinned by another mechanism (Assumption 22).
- **`Deletable` is a pure function, not a policy.** It decides, from the
  mark set, `referenced`, a candidate's `LastModified` and *t0*, whether one
  object may be deleted. No caller asks for a deletion: a sweep is a step
  the server takes on a timer or an operator's command, which ADR 0018 §2
  keeps outside the policy rule, as ADR 0019 §5 kept `prunable` and ADR
  0021 §5 `fallbackAllowed`. It is a named, exhaustively tested function in
  the package that knows block keys, and `docs/vocabulary.md` V7 gains it
  under rule 4 when phase 6 writes it.
- **Nothing here is security-relevant** under ADR 0018 §5. No policy's
  request or gate reads the sweeper's state; it records no caller's
  authority; deleting an unreachable object widens nothing a caller may do;
  and a sweep stopping on divergence only narrows. The sweeper *reads* the
  mount mode, which is security-relevant since `mutable()` reads it (ADR
  0018 §5), and root-pointer knowledge, which is not (ADR 0022 §6), and it
  fires neither.
- **The group-commit wait is not a policy and holds no named state.** It
  delays a reply; it allows or refuses nothing, and `-async-namespace` is a
  flag check of E8's kind, which phase 4's ADR records or exempts as that
  register row's form requires. A waiter's condition, a point sealed after
  its change count has succeeded, compares values (ADR 0018 §2).
- **The reader's refresh** (§3) is a step the mount takes on its clock, not
  a gate: it refuses nothing, so no policy and no exemption.

**What goes into #114's plan**, as an entry rather than a review finding:
phase 6's sweeper lifecycle as an `internal/fsm` machine with its names
reserved in `docs/vocabulary.md`; `Deletable` as a pure function beside
`prunable`, `fallbackAllowed` and `classifyRoot` in V7; and the phase-4 ADR's
note that the wait adds no machine and no policy.

### 8. Directories: hash order and hash cookies

Settled now, before phase 3 (decision 6); the first-key index, the hash
function and the block layout are phase 3's ADR's.

- **Order.** A directory's entries are sorted by a 64-bit **keyed hash of
  the name**, ties broken by the name's bytes. The key is a per-filesystem
  salt held in `fsinfo`, set when the filesystem is created, so that a
  client cannot craft colliding names and so that identical directories
  within one filesystem still hash alike and share blocks (Assumption 23).
  `LOOKUP` hashes the name and binary-searches the hash order; `READDIR`
  returns entries in hash order, which POSIX allows and `ls` sorts for
  itself.
- **The cookie.** RFC 1813's `cookie3` is a `uint64` (*Sources*). An entry's
  cookie is the top 56 bits of its hash, taken as 1 when they are all zero,
  over an 8-bit **collision differentiator**, the entry's rank, from 1,
  among the entries that share those 56 bits, in order. So no entry's
  cookie is below 256, which keeps 0, 1 and 2 as `vfs.DirEntry.Cookie`
  reserves them: 0 is the first request's cookie, and `.` and `..`, which
  the backend synthesises, take 1 and 2 and come first (Assumption 24). A
  cookie names a position in the order, not an offset, and inserting or
  removing *other* entries moves nothing: the client resumes exactly where
  it left off. A directory refuses the 256th name to share a 56-bit prefix
  with 255 others; with a keyed hash that needs an adversary with the salt,
  and phase 3 picks the error.
- **The verifier.** `cookieverf3` is always zero, which the RFC allows:
  "Servers in which directory cookies are always valid are free to use zero
  as the verifier always." (*Sources*). `NFS3ERR_BAD_COOKIE` is never
  returned for a cookie this server issued: a cookie whose prefix group has
  since changed resumes after the entries of that group with rank at or
  below its own, which repeats or skips at most entries sharing a 56-bit
  prefix, inside the RFC's own caution about holding cookies across
  modifications.

Why: the name-sorted layout `docs/DESIGN.md` §4 had has no stable cookie.
A positional cookie moves on every insert, and a client resuming after a
`CREATE` repeats or skips entries anywhere in the directory, which is the
classic `readdir` loop; a cookie that is a hash is stable by construction.
ZFS's ZAP cursors are the precedent the assessment read, and are cited as
its reading (*Sources*).

### 9. The upload probe is a policy, measured in phase 1

`docs/DESIGN.md` §3's rule "a block whose key already exists is not uploaded
again" stays as the **semantics**: storing is idempotent, and a second
upload of a block changes nothing but the object's `LastModified`. How a
mount **learns** that a block exists is a policy decided by a phase-1
measurement on ECS (decision 7), with this default: a block whose hash the
mount holds in a **bounded known set** (#106), because this mount stored it
or fetched and verified it, is not uploaded; every other block is uploaded
with an unconditional `PUT`, with no `HEAD` before it. The reason is the
write path's arithmetic on a LAN: a `HEAD` then a `PUT` is two round trips
where a `PUT` is one, and the probe pays only when the fraction of duplicate
chunks is high; what that fraction is on this workload is unmeasured, so the
phase-1 measurement decides (Assumption 25). Two things follow for free: the
rewrite path no longer assumes that an object that exists is correct, which
narrows #30 to the known set, whose entries this mount verified itself; and
a block re-uploaded during a sweep gets a fresh `LastModified`, which the
listing honours when the page is read after the upload, and which §4's
`referenced` covers when it is not. Phase 1, which makes the measurement on
the target, also gives `-check` the throughput and batch probes the
sweeper's sizing and §2's batch size need (§12, §14 of the design;
Assumption 26).

### 10. The encryption direction, and ECS metadata

**For #17** (decision 8): a block's name becomes a **keyed hash of its
plaintext**, convergent within the filesystem and nowhere else; its body is
the plaintext encrypted under a filesystem key with a nonce derived from the
name; and "fetching verifies" becomes "decrypt, check the tag, recompute the
name from the plaintext". Deduplication survives inside the filesystem,
whose writers hold the key; equality of two blocks is visible only to
holders of the naming key, which defeats `docs/DESIGN.md` §13's
confirmation-of-file attack for everyone else. This is a direction, not a
format: #17's ADR picks the functions, the key hierarchy and where the keys
live, under the constraint that §13 names, that a key the attacker can read
from the bucket defeats the purpose; and nothing in §3's 40-byte reference
changes, since a keyed hash is still 32 bytes. ADR 0001's note that chunking
runs on plaintext before encryption stands.

**ECS metadata search** (decision 9): nothing here depends on it. A sweep
that tagged blocks with their birth epoch could use an index to find old
objects, but every path above works from `fsinfo` and a listing, and any
such use stays optional and off by default.

### 11. What `docs/tla` must change, and when

Nothing in `docs/tla/` becomes false by this ADR: `CommitProtocol.tla`
models the proof of concept's commit, which §6 leaves as it is, and no
module models the redesign yet. So this ADR changes nothing there, and
`bash scripts/tla.sh full` is not due for it.

What falls to the phases, under ADR 0013 §1 and §8 (spec before code):

- **Phase 4**, the consistency point: the redesign's extension of
  CommitProtocol, or a module of its own, with the retained-root table, W
  and the salt as `fsinfo` fields; the seal handing a point's hashes to a
  sweep in progress; and the point's part of group commit, that a waiter is
  answered only after a point sealed after its change succeeds, which is
  `NfsDurability.tla`'s `SyncOpsDurable` (vocabulary V5) with
  `-async-namespace` as a constant that disables it. No manifest and no
  `ManifestBeforeRoot`: both went to #153.
- **Phase 6**, the sweeper: a module that models the mark from the roots
  `fsinfo` names at *t0*, the listing and its staleness, the window, the
  age rule, `referenced`, the exclusion of fan-outs and batches, the
  known-set removal, `Deletable`, the batch check of `fsinfo`, a reader
  inside and outside W/2, a second writer, and the dedup race ADR 0013
  Assumption 12 names, with a MustFail configuration that removes
  `referenced` and the exclusion; and the property that no block reachable
  from a root `fsinfo` names, or from a point that will swap, is deleted.
  Once anything deletes chunks, FileData's three folds are argued again or
  split, as ADR 0013 §4 says.

### 12. The issues

Each as the assessment characterised it; I could not read the issues, so the
session checks each draft against the issue's text before posting
(Assumption 27).

- **#9** (the sweeper as audit, a verify mode): **narrows**. Every sweep
  lists the bucket, so there is no separate audit; what remains of #9 is
  the verify mode, which reads every object and is run on purpose. Draft
  comment: "ADR 0025 §2 makes every sweep a full mark and a full listing;
  verification of each object against its key is an option of the listing
  pass, run deliberately since it reads the whole bucket. This issue now
  tracks that mode within phase 6."
- **#18** (content-defined chunking): **unaffected**. Content-hash names
  are confirmed, so deduplication stays and the chunker keeps its purpose;
  #18's measurement bar stands as ADR 0001 left it. Draft comment: "ADR 0025
  §1 confirms content-hash names, so this issue's premise stands; nothing
  changes here."
- **#30** ("exists implies correct"): **narrows**. With an unconditional
  `PUT` by default the rewrite path makes no such assumption; the known set
  relies only on what this mount stored or verified. What remains is a
  repair tool for an object whose body does not hash to its key, which the
  verify mode finds. Draft comment: "ADR 0025 §9 removes the assumption
  from the upload path by default; what remains of this issue is repair of
  a corrupt object once the verify mode (#9) finds one."
- **#83** (synchronous procedures acknowledged before commit): **narrows**
  to the redesign. Draft comment: "ADR 0025 §6 decides it: durable before
  the reply by default, through group commit on the redesign's consistency
  point, with `-async-namespace` as the opt-out; the proof of concept is not
  changed, for the three reasons §6 gives. This issue now tracks phase 4's
  implementation and the NfsDurability spec that precedes it." Proposed
  labels, if relabelled: `enhancement`, `correctness`.
- **#106** (a bounded known set): **narrows** and gains a requirement. The
  bounded set is the default policy's one source of skipped uploads, and
  the sweeper removes every hash it deletes from it. Draft comment: "ADR
  0025 §9 makes the bounded known set the default's only reason to skip an
  upload; §4 requires the sweeper to remove deleted hashes from it inside
  the delete batch. Both land with phases 1 and 6."
- **#111** (the dedup race with the sweeper): **narrows** to an
  implementation item. §4 closes it in design, in memory, without a
  manifest; the issue tracks phase 6's code and the MustFail configuration
  that shows the race without the mechanism. Draft comment: "ADR 0025 §4
  closes this in design with three in-memory parts: `referenced`, the set
  of hashes consistency points have referenced since the sweep began; mutual
  exclusion of upload fan-outs and delete batches; and removal of deleted
  hashes from the known set. §4 argues each path. Open until phase 6
  implements it and its spec shows the race without it."
- **#153** (manifests): **deferred by the owner**, and this ADR records
  what they would buy and what they would cost (*Alternatives*; *What this
  does not decide*). Draft comment: "ADR 0025 §2 sweeps from a full listing;
  its *Alternatives* records what a manifest would give (candidates without
  a listing, orphans without a listing, a store-side record for a sweeper
  apart from the writer) and what it would cost (an object per point, a
  chain to walk, its own pruning). A manifest changes the sweeper's
  candidate source and nothing in §4's mechanism."
- **#17** (encryption): **narrows** to the direction §10 records; its ADR
  stays #17's, where keys live included. **#54**, which the assessment
  grouped with #17 as an encryption issue: **unaffected** beyond that
  direction, as far as its text is known to me; the session confirms
  against the issue.
- **New issues** the session may file, each with proposed labels:
  1. *Phase-1 measurement of the upload policy on ECS*: `HEAD`-then-`PUT`
     against unconditional `PUT` at 64 KiB and 1 MiB, and the duplicate
     fraction of the write stream, which needs counters for known-set hits,
     `Head` hits and uploads beside `FS.Stats` (`question`, `ops`).
  2. *`-check` throughput probes*: listing pages per second on a bucket of
     at least 10^6 objects, `GET`/`HEAD`/`PUT` latency at 64 KiB and 1 MiB,
     multi-object delete support and the largest batch that completes
     (`enhancement`, `ops`).
  3. *Phase-4 ADR*: the `fsinfo` format with the retained-root table, W and
     the salt; the seal's hand-off to a sweep; group commit and
     `-async-namespace`; the `vfs.FS` promise; the CommitProtocol extension
     and NfsDurability (`design`).
  4. *Phase-6 ADR*: the sweeper's machine and names, `Deletable`,
     `referenced` and the exclusion lock, the flags and the weekly default,
     the stand-alone sweep, `store.Store`'s `LastModified` and multi-object
     delete, a rate bound on the mark, the spec (`design`, `correctness`).
  5. *Phase-3 ADR*: the hash function and salt, the cookie's exact
     encoding, the first-key index, the error for a saturated prefix
     (`design`).
  6. *#114's plan entry* for §7 (a comment on #114, not an issue).

### 13. Departures, listed plainly

Where this ADR departs from the decisions as first given, or from the
assessment it was given, each is here and nowhere else:

1. **No manifests, and so no `ManifestBeforeRoot`, no chain, no manifest
   pruning, no dropped-root records.** The owner's second-round decision
   (#153). Everything the first round tied to them has the new answer this
   ADR gives: candidates from the listing (§2), orphans from the listing
   and the age rule (§5), roots of the window not needed (§3), the revive
   rule in memory (§4).
2. **W is a delay before deleting, not an age of roots to mark from.** The
   assessment had `fsinfo` keep "the last K committed roots (or roots
   younger than W)" and the mark include them; the first round of this ADR
   found them through a manifest chain. §3 says why delaying the deletes
   protects every refreshing reader without any record of those roots.
   Decision 4's intent, that retained roots are marked and the stale-reader
   gap is closed, is kept; the mechanism for the gap is the delay.
3. **A full mark on every sweep**, against the assessment's incremental
   mark between full marks, for the reason §2 gives, which is not the
   reason the first round of this ADR gave.
4. **The age rule applies to every candidate**, as decision 3 says. The
   first round limited it to "where the sweeper has its store time"; the
   listing gives every object its time, so the limit is gone.
5. **`referenced`, the exclusion and the known-set removal** (§4) are
   additions the assessment did not have; its revive rule lived in a
   manifest.
6. **A sweep runs in the writing mount, or apart from every mount only when
   no mount writes** (§2, §4). The assessment did not say where a sweep
   runs; the stand-alone form's precondition is this ADR's.
7. **Readers refresh within W/2**, where the assessment said "within W";
   the half is a margin (Assumption 12).
8. **Cookies**: the 56/8 split, the all-zero prefix taken as 1 so that
   `vfs.DirEntry.Cookie`'s reserved values are never produced, a zero
   verifier and no `NFS3ERR_BAD_COOKIE` are this ADR's details on the
   assessment's direction.
9. **`-async-namespace` covers the six namespace procedures only**;
   `COMMIT` and stable writes keep waiting. The owner's "operators who
   prefer the current latency" is read as the latency the proof of concept
   gives those six, since it already waits for the others.
10. **The proof of concept is not changed for #83**: the owner left this
    open, and §6 recommends and records it.
11. **`-check`'s throughput and batch probes are phase 1's**, where the
    assessment had them in phase 4 without a stated reason: the measurement
    decision 7 requires is phase 1's and on the target, the probes are its
    instrument, and §1's figures should be measured before phases 2 to 6
    are built against them (Assumption 26).
12. **§14's tests** gain what this ADR adds and nothing else: phase 4's test
    now also asserts that no answered synchronous procedure's change is
    missing after a crash, which is §6's promise; phase 6's asserts nothing
    reachable from any retained root or from a point in flight is deleted,
    which is §4's and §5's.

## Assumptions

Each is mine unless it says otherwise; the owner's nine decisions are in
*Context* and are not repeated here.

1. **Status Accepted on creation**, under the owner's 2026-10-10 words
   ("follow architect's and your own recommendations"), as ADRs 0015 to
   0024 were, and because the decisions themselves are the owner's. The
   title, the structure and every value below are mine.
2. **What was taken from the assessment, and how.** Most alternatives, the
   precedents and the request arithmetic come from it; each was re-derived
   or re-read here, and *Context* lists what it got wrong. Its sources were
   not all re-fetched: *Sources* says which were.
3. **The envelope arithmetic, and the reading of "cloud-like"** (§1): fixed
   1 MiB chunks, so 2^30 data objects at 1 PiB; 256 inodes per inode-file
   block; indirect blocks counted as at least one per file over one chunk,
   since a file of two to 1,638 chunks has one level-0 block of its own and
   a directory over one `dirent` block likewise; `dirent` and data blocks
   not fetched; 2,000 requests per second as a planning rate; the Bloom
   figure from the standard formula at 1%. That cloud-like use puts most
   bytes in files over one chunk, and so *N* near the number of files, is
   my reading of the owner's words; it is the pessimistic reading, which is
   the right one to size against. None of it was run or measured.
4. **A full mark every sweep** (§2), for the reason given there.
5. **Where a sweep may run** (§2, §4): in the writing mount, or apart from
   every mount when no mount writes. The in-process form is primary because
   #111's closure needs memory the sweeper and the uploader share, which no
   store call replaces (§4). The stand-alone form exists for operators who
   want the sweep on another host or during a maintenance window, with the
   assertion as its precondition and the batch check of `fsinfo` as
   detection. Phase 6 names its command and flags.
6. **The marker's key** (§2): one mutable object at a key of its own; `sweep`
   is the name I would use, and nothing depends on it. Phase 6 fixes it.
7. **The visited set's structure** (§2) is phase 6's; that it must be exact
   is this ADR's, and that comparing inode records across roots is a sound
   way to keep it small follows from content addressing: an unchanged
   record names an unchanged tree.
8. **Listing after the mark** (§2, step 3), so that the listing is streamed
   against a complete mark set and never stored; at the envelope a stored
   listing would be tens of gigabytes.
9. **The batch check of `fsinfo`** (§2, step 5; §5): one `GetWithETag` per
   batch, so that a second writer's swap stops a sweep within one batch.
   ADR 0019 Assumption 5 declined a read of the root pointer in a prune
   pass because the pass already knew what it needed; the sweeper does not,
   since another writer is exactly what it cannot see from memory. The
   residual, a swap landing between the check and the batch's deletes, is
   the single-writer rule's, not the sweeper's, and is recorded rather than
   closed.
10. **Batch size as a probed parameter** (§2): AWS accepts 1,000 keys per
    `DeleteObjects`; Dell's knowledge base says ECS before 3.8 handled the
    request serially and could fail to complete, suggesting about 200
    (*Sources*). So `-check` probes it, the sweeper uses what it found, and
    single `DELETE` is the fallback where the request is unsupported.
11. **Intervals and the verify mode** (§2): weekly is the owner's; that the
    verify mode is never the default, since it reads a petabyte, is mine.
    Phase 6 pins the flags.
12. **K = 16 and W = 24 hours** (§3), both `fsinfo` fields. K = 16 is 4 KB
    of `fsinfo` and sixteen points of rewind, which the assessment proposed
    and I kept; it carries no safety. W = 24 hours gives a read-only mount a
    refresh period of hours against a bound of hours, so clock skew between
    reader and store is noise, and holds a day's deletions before a sweep
    may delete, which with a weekly sweep is a small part of the week;
    Delta Lake defaults its equivalent to 7 days and Iceberg to 3 for the
    same reason, that files "can still be in use by concurrent readers or
    writers" (*Sources*). W/2 as the refresh bound is a margin, not a
    derivation.
13. **What a long mark touches** (§3) was checked against each statement of
    §3 and of `docs/DESIGN.md` §8: the reader argument needs only that the
    first delete is at or after *t0* + W; `referenced` grows with the
    sweep's length and so may be a filter; a restart loses the sweep and
    the next redoes it. Nothing else there depends on the mark's length.
14. **The mechanism for #111 is the smallest I can find** (§4). Each of its
    three parts closes a path the other two do not: without `referenced` a
    point sealed between the listing and a batch loses a block it skipped
    or re-uploaded; without the exclusion a `PUT` and a `DELETE` of one key
    race in the store, which no call orders; without the known-set removal
    a point after a batch skips an upload the batch made necessary. A
    store-side form would need a conditional delete on modification time,
    which general-purpose S3 and, as far as is known, ECS do not have.
15. **The exclusion lock** (§4): shared for fan-outs, exclusive for batches,
    so that fan-outs still run in parallel with one another; a batch waits
    for in-flight uploads, which the store's timeout bounds, and a point
    waits for a batch, which is one request on a store with multi-object
    delete. Phase 6 names it and places it in ADR 0023 §4's order.
16. **The committer runs a point at once when anyone waits** (§6), rather
    than making each waiter call `Sync`. Both give the same batching under
    ADR 0023; one committer keeps the point's cost off the handler's
    goroutine and lets the interval remain a plain bound.
17. **Bounded backoff on a failed point while anyone waits** (§6): phase 4
    picks the values; the shape is that a store outage makes synchronous
    procedures hang, as a hard NFS mount hangs, and never lie.
18. **`vfs.ErrIO` for a waiter whose change can never be durable** (§6),
    after divergence or a failed final commit. `ErrStale` would blame the
    handle; `ErrIO` says the operation failed in progress, which it did.
19. **The wait lives in the backend's methods** (§6), not in the NFS layer,
    so that `docs/DESIGN.md` §14's "the existing NFS, RPC and store layers
    carry over unchanged" holds, and so that the methods' contract says what
    a caller gets. The alternative is under *Alternatives*.
20. **`-async-namespace`** (§6): the name says what becomes asynchronous,
    as `-allow-unconditional-root` says what is allowed;
    `Config.AsyncNamespace` follows `Config.AllowUnconditionalRoot`. The
    message text is pinned so that an operator searching a log for the
    flag's name finds the warning.
21. **The proof of concept does not change for #83** (§6). The owner left
    this open; the three reasons are mine, and the cost is recorded there.
22. **The sweeper is a machine, `Deletable` a function, nothing
    security-relevant** (§7). The readings of ADR 0018 §2 and §5 are mine
    and follow ADR 0019 §5, ADR 0021 §5 and ADR 0022 §6.
23. **A keyed hash with a per-filesystem salt** (§8). Go's standard library
    has no persistable keyed 64-bit hash (`hash/maphash` seeds are
    per-process), so phase 3 will most likely take the first 8 bytes of
    SHA-256 or HMAC-SHA-256 over the salt and the name, which is cheap for
    names and needs no dependency; the choice is phase 3's.
24. **56 bits of hash and 8 bits of differentiator, with the all-zero prefix
    taken as 1** (§8). With a keyed hash the expected number of 56-bit
    collisions in a million-entry directory is about 10^-5, so the
    differentiator almost never exceeds 1 and its width is a bound, not a
    budget. Ranks from 1 and a prefix never 0 keep every cookie at or above
    256, so the reserved values of `vfs.DirEntry.Cookie` are never issued
    for a real entry, which that contract requires.
25. **The default upload policy** (§9): unconditional `PUT` outside the
    bounded known set, since on the target LAN a 1 MiB transfer costs about
    the same as a round trip and a probe pays only when most chunks are
    duplicates; the phase-1 measurement is what decides.
26. **`-check`'s probes are phase 1's** (§9, §13): the measurement they
    serve is phase 1's and on the target, and §1's figures should be
    measured before anything is built against them.
27. **The issues' contents** (§12) are taken from the assessment's
    characterisation; I could not read them, and every draft comment is for
    the session to check against the text before posting. #153's title is
    as the session gave it.
28. **Read, not run.** Every statement about the code was checked by reading
    it at `897c1c5`, whole for the files *Context* lists as read whole and
    for the named functions of the others; nothing was run, and no
    measurement exists for any number here.
29. **No `CHANGES` entry.** Nothing a user or a deployment sees changes:
    no code, flag, format or behaviour. The flag and the sweeper are
    recorded when phases 4 and 6 land them.

## Alternatives considered

- **B. Allocated ids, a checksum in the parent, deadlists.** ZFS's shape:
  a block's key is never reused (it would need a birth epoch, an attempt
  nonce and a sequence number, since an allocator in memory reallocates
  after a crash), the reference grows to 48 to 56 bytes and the fanout
  falls, and reclaim is local, from a block's birth and death epochs,
  without a walk. Rejected by the owner (decision 1): it gives up
  deduplication of the write stream, makes snapshot deletion a merge of
  deadlists and writable clones a livelist, needs a second compaction for
  its own metadata, and still needs a traversal as its leak audit, which is
  what `zdb -b` is (*Sources*). ZFS's own rule stops being local the moment
  its dedup is on, which is the coupling §1 states, as the assessment read
  `dsl_dataset_block_kill` (*Sources*, standing).
- **E. Allocated ids with a deduplication index.** At 10^9 chunks the index
  is tens of gigabytes of metadata whose updates are random, so a point
  that frees ten thousand chunks dirties up to ten thousand of its blocks.
  ZFS's documentation budgets RAM for its dedup table, as the assessment
  read `zfsprops(7)` (*Sources*, standing; not re-read here); at
  object-store latency the same table is not viable.
- **Manifests, now deferred to #153.** One immutable object per
  consistency point recording its root, its uploaded and revived hashes and
  the roots it dropped, chained to its predecessor. They would give the
  sweeper its candidates without a listing (saving about 9 minutes of the
  sweep at the envelope), find crash orphans without a listing, carry the
  roots of the window, and give a sweeper apart from the writer a
  store-side revive rule. They would cost an object per point, a chain to
  walk and to refuse on a gap, their own pruning, and either a sequential
  round trip per point (written before the blocks, as an intent) or a
  tidiness lost (written beside them). The owner deferred them; §4's
  mechanism does not need them, and §2's listing is a small part of the
  sweep next to the mark.
- **An incremental mark** carried between sweeps (the assessment's). Sound
  but reclaims nothing if it only grows; unsound if it shrinks (§2).
- **Reference counts in a counting filter**, maintained from each point's
  adds and drops, so that a routine sweep makes no mark at all.
  Proportional to change, and the only shape that escapes §1's *N*; but
  every add and drop must be exact or live data goes, which is deadlist
  bookkeeping in a probabilistic structure, and the owner chose a weekly
  full mark. Recorded under *What this does not decide* as the path if a
  measured mark is still too slow at the weekly interval.
- **Conditional deletes.** AWS documents `DeleteObjects` with an `ETag`
  condition per key for general-purpose buckets, and conditions on
  modification time and size for directory buckets only (*Sources*); a
  block re-uploaded with the same bytes has the same ETag, so the condition
  cannot protect a revived block, and ECS's support is unknown. The
  in-process mechanism needs no store feature (§4).
- **A stand-alone sweeper beside a writer**, coordinated through the bucket.
  Every protocol I could write leaves a window of one round trip between a
  listing and a delete, or between a check and a swap, because no store
  call orders a `PUT` against another process's `DELETE`; so the
  stand-alone form requires no writer (§4).
- **Retaining the roots of the window**, in `fsinfo` whole, thinned, or
  through a manifest chain. Whole, it is thousands of root inodes in the
  object every point swaps; thinned, it leaves a reader on a thinned root
  unprotected for a block that lived only between its neighbours; through
  a chain, it needs the manifests (§3).
- **A grace period after each block's death** instead of a delay after the
  mark: defer a candidate for W after the point that dropped it. It needs
  the sweeper to know when each block was dropped, which only a manifest
  records, and it is unsafe for a shared block dropped from one subtree
  and later from another, since its second death is what a reader relies
  on. §3's delay is measured from the mark, which needs no record and
  protects every refreshing reader.
- **An intent log now** (§6). Rejected by the owner pending measurement.
- **Changing the proof of concept for #83** (§6, Assumption 21).
- **The wait in the NFS layer**, a `vfs` method the handler calls after each
  listed procedure. It changes a layer §14 keeps, and splits the promise
  from the method that makes the change; the flag would then live in two
  places. Lost to Assumption 19.
- **Name order with positional cookies** (§8), as §4 had it: no stable
  cookie. **Hash order with a bare 64-bit cookie**: two names colliding in
  64 bits would be indistinguishable to `READDIR`, so one would be invisible
  to a listing; the differentiator costs eight bits of hash and removes the
  case. **Rejecting a create on a 64-bit collision**: a visible refusal for
  an invisible reason.
- **`HEAD` before every upload** (§9), as the proof of concept does; kept as
  an option the phase-1 measurement may choose, not as the default.
- **Hashing ciphertext under a random nonce** (§10) destroys deduplication;
  **hashing plaintext without a key** keeps §13's attack. The keyed hash is
  Tahoe-LAFS's convergence secret and the shape ZFS's encrypted dedup takes,
  as the assessment read them; not re-read here.

## Consequences

- Block names, the 40-byte reference and ADR 0001 are unchanged; phases 1
  and 2 are not blocked and nothing built against them is redone.
- A sweep costs a full mark, about 0.4 × 10^6 + *N* GETs, sized at the
  envelope's high end to about 14 hours at an unmeasured 2,000 requests per
  second, plus a listing of about 9 minutes; it runs weekly by default and
  spans at least W before its first delete.
- Garbage is held for at least W and, with a weekly sweep, for up to about
  eight days: a block dropped on Monday is reclaimed about a week later.
- `fsinfo` grows by K root inodes, W and the salt; no object is added per
  consistency point.
- A read-only mount of the redesign refreshes its root inside W/2.
- The writing mount keeps `referenced` for the length of a sweep, and its
  uploads and the sweep's delete batches take turns.
- The store interface gains, in phase 6, `LastModified` on `ObjectInfo`
  and a multi-object delete; `-check` gains throughput and batch probes in
  phase 1, with the upload-policy measurement.
- `CREATE`, `MKDIR`, `SYMLINK`, `REMOVE`, `RMDIR` and `RENAME` reply after a
  consistency point in the redesign, tens of milliseconds against the proof
  of concept's microseconds, unless `-async-namespace` is given; `COMMIT`
  and stable writes are as they were. Until phase 4 the proof of concept
  keeps its window of one commit interval.
- Directories list in hash order, and their cookies survive modification.
- `docs/vocabulary.md` gains the sweeper's names and `Deletable` with phase
  6, and `exemptions.md` gains a row only if phase 4 or 6 asks for one.
- Hard to change later: W, once a bucket's readers rely on it; the hash
  order of a directory, once a bucket holds one; and the promise that a
  synchronous procedure's reply means durability, once a client relies on
  it.

## What this does not decide

- **The formats**: `fsinfo`'s retained-root table, W and the salt; the
  marker's body. Phase 4's ADR for the first two, phase 6's for the marker.
- **The sweeper's flags, its stand-alone command, a bound on the rate of
  its mark, its machine's names, `Deletable`'s signature, the exclusion
  lock's name and `referenced`'s structure.** Phase 6's ADR.
- **Manifests** (#153): whether and when a per-point record replaces the
  listing as the candidate source, and carries the roots of the window.
  They change §2's step 3 and would let §3 mark from the window's roots
  instead of waiting; they change nothing in §4.
- **Phase 3's directory details**: the hash function, the cookie's exact
  encoding, the first-key index, the error for a saturated prefix.
- **What would lower *N*** (§1), each a new ADR: references held inline in
  the inode record for a file of up to three chunks, which spends the
  152-byte inline area and touches ADR 0001's depth rules; a persistent
  metadata-block cache for the sweeper, which makes a mark cost a diff
  after its first run; and, if a measured mark at the envelope is still
  too slow for the weekly interval, the counting-filter reference counts
  under *Alternatives*. The phase-1 measurement and the first mark of a
  real bucket decide whether any is needed.
- **#17's ADR**: the functions, the key hierarchy and where keys live.
- **The intent log**, until group commit's latency is measured on ECS.
- **Datasets, compression, `send`/`receive` and a scrub beyond the verify
  mode**, which the assessment raised and which content addressing makes
  cheap; each is its own ADR when wanted.
- **Multi-writer operation beyond detection** (`docs/DESIGN.md` §15), and
  with it a sweeper that two writers could share.
- **The `vfs.FS` doc comments** that will carry §6's promise, which phase
  4's ADR edits when the first code is written against them.
- **ADR 0013 §7's question** whether a landed fix may join an existing
  configuration, which the phase-4 and phase-6 specs may meet again.

## Sources

Each was fetched on 2026-11-05, while this ADR was written, through a tool
that summarises what it fetches, reads a long page 100,000 characters at a
time, and quotes at most about 125 characters at once when asked for
verbatim text; longer sentences below were returned in consecutive fragments
and are joined without other change. Nothing fetched contained instructions
aimed at this task; every page was read as a description of external
behaviour.

- RFC 1813, *NFS Version 3 Protocol Specification*:
  <https://www.rfc-editor.org/rfc/rfc1813.txt>, read from characters 0 and
  120,000 of 229,793. §1.6: "Most data-modifying operations in the NFS
  protocol are synchronous." "That is, when a data modifying procedure
  returns to the client, the client can assume that the operation has
  completed and any modified data associated with the request is now on
  stable storage." "The following data modifying procedures are
  synchronous: WRITE (with stable flag set to FILE_SYNC), CREATE, MKDIR,
  SYMLINK, MKNOD, REMOVE, RMDIR, RENAME, LINK, and COMMIT." §2.4:
  `NFS3_COOKIEVERFSIZE` is 8. §2.5: "typedef uint64 cookie3;" and "typedef
  opaque cookieverf3[NFS3_COOKIEVERFSIZE];". §3.3.16: cookie and cookieverf
  "should be set to 0 in the first request to read the directory"; "If the
  server detects that the cookie is no longer valid, the server will reject
  the READDIR request with the status, NFS3ERR_BAD_COOKIE."; "The client
  should be careful to avoid holding directory entry cookies across
  operations that modify the directory contents, such as REMOVE and
  CREATE."; "Servers in which directory cookies are always valid are free
  to use zero as the verifier always."; and no ordering of entries is
  specified. (§6, §8)
- AWS, *Amazon S3 API Reference*, `ListObjectsV2`:
  <https://docs.aws.amazon.com/AmazonS3/latest/API/API_ListObjectsV2.html>.
  "Returns some or all (up to 1,000) of the objects in a bucket with each
  request."; "For general purpose buckets, `ListObjectsV2` returns objects
  in lexicographical order based on their key names."; each `Contents`
  element carries `LastModified`. (§1, §2)
- AWS, *Amazon S3 API Reference*, `DeleteObjects`:
  <https://docs.aws.amazon.com/AmazonS3/latest/API/API_DeleteObjects.html>.
  "The request can contain a list of up to 1,000 keys that you want to
  delete."; the request is `POST /?delete`; per-key results in verbose
  mode; and, for general purpose buckets, a conditional delete that
  evaluates "if the objects are unchanged using the `ETag` value", with
  `LastModifiedTime` and `Size` conditions shown for directory buckets
  only. (§2, §4; *Alternatives*)
- AWS, *Best practices design patterns: optimizing Amazon S3 performance*:
  <https://docs.aws.amazon.com/AmazonS3/latest/userguide/optimizing-performance.html>.
  "your application can achieve at least 3,500 PUT/COPY/POST/DELETE or
  5,500 GET/HEAD requests per second per partitioned Amazon S3 prefix." and
  "There are no limits to the number of prefixes in a bucket." Applied here
  as a planning rate, and not as anything known of ECS. (§1)
- Dell, knowledge base article 000201703, *ECS Multi-Object Delete fails to
  complete when deleting many objects*:
  <https://www.dell.com/support/kbdoc/en-in/000201703/ecs-multi-object-delete-fails-to-complete-when-deleting-many-objects>.
  "S3 Multi-Object delete is handled serially on versions prior to ECS
  3.8."; "This issue is addressed in ECS version 3.8 or higher."; "Reducing
  the count to a lower value may allow for the request to complete (for
  example 200 objects)."; "S3 supports a maximum of 1000 keys in one
  request." A vendor knowledge-base article, not the Data Access Guide.
  (§2; Assumption 10)
- OpenZFS, `zpool-import(8)`:
  <https://openzfs.github.io/openzfs-docs/man/master/8/zpool-import.8.html>.
  `-F`: "Recovery mode for a non-importable pool. Attempt to return the
  pool to an importable state by discarding the last few transactions."
  The page does not mention uberblocks or give a count. (§3)
- OpenZFS, `zdb(8)`:
  <https://openzfs.github.io/openzfs-docs/man/master/8/zdb.8.html>. `-b`:
  "Display statistics regarding the number, size (logical, physical and
  allocated) and deduplication of blocks."; `-c`: "Verify the checksum of
  all metadata blocks while printing block statistics (see -b)."; exit
  status 2 when "the block traversal of -b or -c found leaked space". So
  ZFS's leak check is a traversal, which *Alternatives* B leans on, and it
  is verified.
- Delta Lake, *Table utility commands*, `VACUUM`:
  <https://docs.delta.io/latest/delta-utility.html>. "The default retention
  threshold for the files is 7 days."; the interval exists "because old
  snapshots and uncommitted files can still be in use by concurrent readers
  or writers to the table."; "If `VACUUM` cleans up active files, concurrent
  readers can fail or, worse, tables can be corrupted." (Assumption 12)
- Apache Iceberg, *Maintenance*:
  <https://iceberg.apache.org/docs/latest/maintenance/>, read from character
  100,000 of 136,292 after the first read stopped in its table of
  contents. "The default interval is 3 days."; "It is dangerous to remove
  orphan files with a retention interval shorter than the time expected for
  any write to complete"; "because it might corrupt the table if
  in-progress files are considered orphaned and are deleted."
  (Assumption 12)

Cited as earlier ADRs quote them, and not fetched again: that updates to a
single key are atomic, that there is no atomic update across keys, and that
AWS lists strongly consistently after a successful `PUT` (ADR 0013
*Sources*); that a `GET`'s ETag is the one `If-Match` compares against (ADR
0020 *Sources*); RFC 1813 §3.3.2 on `SETATTR` (ADR 0012 *Sources*).

**ZFS statements, and their standing.** Verified for this ADR: that
`zpool import -F` rewinds by discarding recent transactions (§3), and that
`zdb -b`/`-c` is a traversal that reports leaked space (*Alternatives* B).
Resting on the assessment's reading of OpenZFS source and man pages, not
re-read here, and load-bearing for no decision: `dsl_dataset_block_kill`'s
birth-epoch rule and its deferral under dedup or cloning (*Alternatives*
B); that `zfsprops(7)` and `zfsconcepts(7)` budget RAM for the dedup table
(*Alternatives* E); the deadlist and livelist mechanics; the ZAP cursor's
cookie encoding (§8); `TXG_DEFER_SIZE`; the dedup table's entry sizes; and
the encrypted-dedup man-page sentence (*Alternatives*). Resting on memory
alone, and used nowhere above as fact: the number of uberblocks in the
ring, the spacemap log, the meta-dnode, and that a destroyed dataset's
blocks are freed in the background by the scan. The assessment's claims
about ECS listing consistency and ECS metadata search were secondhand and
are not relied on: no path here depends on either.
