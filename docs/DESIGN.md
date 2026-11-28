# strata: a WAFL-derived filesystem for object storage

**Status:** design, not yet implemented. The current code is the proof of
concept described in [../README.md](../README.md); this document describes what
replaces it and why.

**Source:** Dave Hitz, James Lau, Michael Malcolm, *File System Design for an
NFS File Server Appliance*, USENIX Winter 1994 (NetApp TR-3002). Section
numbers below refer to that paper.

**Companion:** [nfsv4-assessment.md](nfsv4-assessment.md) assesses what serving
NFSv4.2 instead of NFSv3 would take, and recommends against doing it before this
design lands. It is an assessment, not a commitment, and this document stays
normative — but two of its conclusions are already binding here: the `change`
field in section 4's inode record, and the optional interfaces in
`internal/vfs`.

---

## 1. What WAFL actually does

Five mechanisms matter here, all from the paper:

**A tree of blocks rooted at one block (§3.3).** The root inode describes the
inode file; the inode file contains every other inode, including those of the
metadata files; data blocks are the leaves. The sole exception to writing
anywhere is that the block holding the root inode must sit at a known fixed
location, or the system cannot find the filesystem at boot.

**Metadata lives in files (§3.2).** The inode file, the block-map file and the
inode-map file are ordinary files in the tree. This is what makes "write
anywhere" possible — if metadata were pinned to fixed offsets, copy-on-write
could not work — and it is where the name comes from.

**Snapshots are a duplicated root inode (§3.4).** Copying that one inode yields
a complete second tree that shares every block with the active filesystem, so a
fresh snapshot costs nothing but the inode. Modifying a block writes it to a new
location and updates its parent, which updates *its* parent, up to the root. The
paper contrasts this with Episode, which copied the whole inode file and all
indirect blocks — 320 MB of I/O for a 10 GB filesystem.

**Consistency points (§3.5).** Every few seconds, and at most every 10 seconds,
WAFL writes an unnamed internal snapshot. Between consistency points it only
ever writes to blocks that are *not in use*, so the tree of the last consistency
point stays intact on disk. The on-disk image therefore advances atomically from
one self-consistent state to the next. Blocks may be written in any order, with
one constraint: every block of the new consistency point reaches disk before the
root inode does. The paper names this as the shadow-paging technique from
System R.

**The block-map replaces the free bitmap (§4.1).** One bit per block cannot work
when many snapshots may reference the same block, so each 4 KB block gets a
32-bit entry: bit 0 set when the active filesystem references it, bit 1 for the
first snapshot, bit 2 for the second, and so on. A block is in use if any bit is
set, and becomes reusable only when all of them are clear. Creating a snapshot
copies the active-filesystem bit into the new snapshot's bit for every entry;
deleting one zeroes the snapshot's root inode and clears its bit everywhere.

The payoff is §3.5's: after an unclean shutdown there is nothing to check. WAFL
reverts to the last consistency point, which is by construction consistent, and
`fsck` never runs.

---

## 2. Why this maps unusually well onto object storage

WAFL was designed to escape the constraints of spinning disks: fixed metadata
locations, seek costs, RAID's read-modify-write penalty on partial stripes. Most
of that machinery turns out to be *free* in an object store, which makes WAFL a
better fit here than it was on the hardware it was written for.

| WAFL mechanism | Why it existed on disk | In an object store |
|---|---|---|
| Write anywhere | Escape fixed metadata offsets and seek penalties | Every PUT is already "anywhere" — you choose the key |
| Copy-on-write to a new location | Must not overwrite a block a snapshot references | Content addressing *forces* it: changed bytes hash differently, so the key changes on its own |
| Block-map with a bit per snapshot | Decide when a disk address may be reused | Addresses are never reused; the question becomes when an object may be deleted |
| Root inode at a fixed location | Something must be findable at boot | One mutable object at a known key |
| Consistency point | Advance the on-disk image atomically | Compare-and-swap that one object |
| NVRAM request log | Acknowledge NFS writes before they reach disk | NFSv3's own UNSTABLE/COMMIT contract (§9) |
| RAID | Survive a disk failure | The provider's durability |

### A note on where this runs

The target is an on-premise Dell ECS cluster (ObjectScale is its renamed next
release). "S3-compatible" is a spectrum, and the behaviour this design leans on
hardest — conditional writes on PUT, which make the consistency point atomic —
is exactly the kind of thing implementations differ on.

**This has now been confirmed on the target cluster.** `strata -check` was run
against a live ECS endpoint and passed all ten probes, including the one that
matters: a PUT conditioned on a superseded ETag is *rejected*. The
compare-and-swap this design commits through is therefore sound there, and a
second writer is detected rather than silently overwriting the first. The
SigV4 signer was accepted too, which makes ECS the third independent
implementation it has been validated against, after AWS's published test vector
and MinIO.

That result is specific to one cluster, so `-check` remains the thing to run
against any new endpoint rather than assuming this generalises.

Where conditional writes are unavailable, strata does not fall back on its
own: a commit whose conditional write the store answers with 501 fails, and
nothing more is written, until the operator says that exactly one mount writes
the bucket by starting strata with `-allow-unconditional-root`
([ADR 0021](adr/0021-the-unconditional-root-write-needs-the-operators-opt-in.md)).
With that opt-in the fallback gives up *detection* of a second writer, not
atomicity — the root swap is still a single object PUT, so readers still see
one state or the other. Such a deployment is operated single-writer by policy,
and the flag is how it says so rather than pretend the guarantee holds.

The one thing object storage takes away is cheap small random writes. A 4 KB
block is the wrong unit when each access is an HTTPS round trip, so block sizes
grow by two orders of magnitude and the tree gets shallower and wider. That is a
parameter change, not a structural one.

The one thing it adds is that content addressing makes block identity *global*.
Two snapshots that share a subtree do not merely point at the same address —
they name it with the same hash. That property does real work in §8.

---

## 3. Blocks, and the single bucket

A **block** is an immutable object named by the SHA-256 of its contents. There
are five kinds, distinguished only by how their referrer interprets them:

| Kind | Contents | Key prefix |
|---|---|---|
| `data` | raw file bytes | `b/` |
| `indirect` | array of block references | `m/` |
| `inode-file` | a run of packed inode records | `m/` |
| `dirent` | a run of directory entries | `m/` |
| `fsinfo` | the root; the one mutable object | `fsinfo` |

Everything lives in **one bucket**. An earlier iteration split data and metadata
across two, so the chunk half could be shared read-only without revealing
filenames. That is not worth the cost: the isolation it bought is achievable
with key prefixes and an access policy, while two buckets introduce a
cross-bucket invariant that no backup, restore or replication operation can
preserve atomically. One bucket is also what WAFL describes — a single volume,
not two storage pools.

The `b/` and `m/` prefixes are retained because they cost nothing and keep the
option open: a policy granting read on `b/*` alone still exposes only
content-addressed bytes, with no filenames or directory structure. Nothing in
the format depends on that, and no code distinguishes the two beyond choosing a
prefix.

Worth noting for its own sake: because block names are unguessable hashes,
granting `s3:GetObject` *without* `s3:ListBucket` turns a hash into a
capability. A holder can fetch exactly the subtree whose root they were given
and enumerate nothing else. That is a finer-grained sharing primitive than any
bucket split, and it needs no structural support.

### Keys, integrity and the cache

A block's key is its prefix followed by the SHA-256 of its body as 64 lowercase
hex characters: `b/9f86d081…` or `m/9f86d081…`. The kind selects the prefix and
nothing else — bodies are opaque at this level, and what a body *means* is
decided by the referrer that led you to it.

Four rules govern every block, and they are the whole of the block layer's
contract:

- **Storing is idempotent.** A block whose key already exists need not be
  uploaded again, and uploading it again changes nothing but the object's
  `LastModified`: an existing object under that key necessarily has those
  contents. This is deduplication and crash-recovery reuse in one step
  (section 5, step 3). How a mount *learns* that a key exists is a policy, not
  part of this rule, and a phase-1 measurement on the target cluster decides
  it (section 14). The default is that a block whose hash the mount holds in a
  bounded **known set**, because this mount stored it or fetched and verified
  it, is not uploaded, and every other block is uploaded with an unconditional
  `PUT` and no `HEAD` before it: on the target LAN a 1 MiB transfer costs about
  one round trip, so a probe pays only when most chunks are duplicates
  ([ADR 0025](adr/0025-keep-content-hash-names-sweep-weekly-under-retained-roots-and-a-window-and-answer-synchronous-procedures-after-the-consistency-point.md)
  section 9). The sweeper of section 8 removes from the known set every hash
  it deletes.
- **Fetching verifies.** The body is hashed and compared against the key it was
  asked for. A mismatch is corruption, not staleness: the object can never
  become correct, so it is never cached and never retried as though the failure
  were transient. This applies to data and metadata alike.
- **A block is a pure function of what it represents.** Reserved fields are
  zero; no timestamps, no writer identity, no uninitialised padding. A single
  incidental byte would give two identical subtrees two different hashes and
  stop them sharing storage, which is the property section 8's economics rest
  on.
- **The block layer never deletes.** Objects are removed only by the sweeper of
  section 8, which works from a listing of the bucket rather than through this
  path.

The cache is keyed by the full object key, so it preserves the prefix split
rather than dissolving it: a block stored under `b/` cannot be served to a
reader that asked for it under `m/`. Cached entries are never invalidated —
section 7 explains why they cannot go stale — and callers must treat what they
get back as read-only, because it is shared. The cache stores its own copy of
each block, sized to the block's length, and never a buffer a caller still
holds, so no later change by a caller can reach a cached block, and its size
limit counts the memory it actually holds
([ADR 0004](adr/0004-chunk-cache-owns-its-bytes.md)).

`fsinfo` is not a block. It is mutable and lives at a fixed key, so none of
this applies to it. Nor is the **sweep marker** (section 8), one mutable
object the sweeper writes and reads and no file's referrer ever does
([ADR 0025](adr/0025-keep-content-hash-names-sweep-weekly-under-retained-roots-and-a-window-and-answer-synchronous-procedures-after-the-consistency-point.md)
section 2).

## 4. The tree

```
fsinfo  (mutable, key "fsinfo", compare-and-swapped)
  ├── active root inode ────────┐
  ├── snapshot[0..n] root inodes│   each 256 bytes, inline
  ├── retained[0..K) root inodes│   the K most recent commits (section 8)
  └── superblock fields         │   change counter, W, salt
                                ▼
                         inode file  (a regular file)
                                │
                      ┌─────────┴─────────┐
                  indirect             indirect              (m/ prefix)
                      │                   │
                inode-file blocks   inode-file blocks  (256 inodes each)
                      │
              ┌───────┴───────┬──────────────┐
           inode 1         inode 2        inode 3
          (a dir)         (a file)      (a symlink)
              │               │              │
          dirent blocks   indirect        target inline
           (m/ prefix)        │
                         data blocks            (b/ prefix)
```

The root inode describes the inode file, exactly as in §3.3. Every inode —
including the inode file's own, and the directories' — is reached by indexing
into the inode file. Inode number *n* lives at byte offset `n × 256`.

`fsinfo` is the fixed location. The paper needed a fixed disk address; we need a
fixed key. It is the only object in the bucket that is ever modified.

### Block sizing

| Parameter | Value | Reasoning |
|---|---|---|
| Metadata block | 64 KiB | One round trip fetches 1638 references or 256 inodes |
| Reference | 40 B | 32-byte SHA-256 plus the 8-byte span it covers |
| Fanout | 1638 | `16 + 1638 × 40 = 65536`; ≈ 3 levels for a billion chunks |
| Inode record | 256 B | Fits pointers, times, and small files inline |
| Data chunk | fixed 1 MiB today | Amortizes request cost; where the boundaries fall is policy, not format |

A data block and a chunk are the same object seen from two directions — the
storage layer's kind and the file's leaf unit — and the words are used
interchangeably below.

How a file's bytes are divided into chunks is a **policy**. The chunker maps a
byte stream to a sequence of chunks; the tree stores whatever it produces and
cannot tell one chunker from another. Today it cuts every 1 MiB. Whether it
should cut on content instead is issue #18, which [ADR 0001](adr/0001-file-trees-carry-chunk-spans.md)
narrows to a question the tree no longer constrains. Any chunker must declare a
minimum, an average and a maximum size, and the maximum is the one that matters:
verifying a block's hash means fetching all of it, so the largest chunk is the
read amplification of the smallest random read.

WAFL stores very small files in the inode itself in place of block pointers
(§3.1). We keep that: up to 152 bytes of file data, or a symlink target, live
inline, so a small file costs zero extra objects.

### Indirect blocks

A reference is not bare: it carries the number of file bytes its child's subtree
covers. Position therefore does not imply offset, which is what makes the tree
indifferent to the chunker. ADR 0001 records why, what it costs, and what it
deliberately leaves open.

An indirect block is a 16-byte header followed by up to 1638 packed 40-byte
entries. All integers are big-endian.

```
header  offset size field
        0      4    magic     ASCII "SIND"
        4      1    version   1
        5      1    level     0 = children are chunks; n = children are indirect
                              blocks of level n−1
        6      2    count     entries present, 1..1638
        8      8    reserved  zero

entry   0      32   hash      SHA-256 of the child, or 32 zero bytes: a hole
        32     8    span      file bytes covered by this child's subtree
```

The body is `16 + 40 × count` bytes. Blocks are not padded, so the last block of
each level is short, and `count` must agree with the body's length.

Six rules make the shape canonical, so that one leaf sequence always yields one
root hash and therefore always deduplicates:

1. **Levels are packed left to right.** Level 0 holds the leaf entries, 1638 per
   block; each level above holds one entry per block of the level below, in
   order. Only the last block of a level may be short.
2. **`depth` is the least that fits.** For *n* leaf entries, `depth` is the
   smallest *d* ≥ 1 with *n* ≤ 1638^*d*, and `root` names the single block of
   level *d*−1 — unless rule 3 applies.
3. **`depth` 0 is the small-file case.** Either the data is inline (`size` ≤
   152) and `root` is the zero hash, or the file is exactly one stored chunk and
   `root` is that chunk's hash. A file over 152 bytes that is entirely a hole is
   depth 1 with a single hole entry.
4. **Spans sum to `size`.** At every level the entries' spans sum to their
   parent's span, and at the root to the inode's `size`. Extending a file by
   truncation appends a hole entry rather than leaving the tree short.
5. **Holes live only at level 0.** A hole's span is arbitrary, so a hole of any
   length is one entry and upper-level holes would buy nothing.
6. **Adjacent holes merge.** Two hole entries never sit side by side.

Locating the byte at offset *x*: start at `root` with *x*; at each level, sum
entry spans until the running total exceeds *x*, then descend into that entry
with *x* reduced by the total before it. A zero hash on the way down means the
region was never written and reads as zeros. The walk costs `depth` metadata
fetches and one data fetch, and the metadata blocks are hot.

An edit that leaves the number of leaf entries unchanged rewrites only the
blocks holding the changed entries and their ancestors — the root-to-leaf path
section 11 sells. An edit that changes how many entries cover a region repacks
that level from the first changed entry onward, at 40 bytes of indirect block
per megabyte of file beyond the edit.

One structure carries every file, the inode file and the directories included,
because in this design those *are* files (§3.2).

### Inode record (256 bytes)

```
offset size field
0      8    generation      bumped on reuse; makes a stale NFS handle detectable
8      2    type            reg / dir / lnk
10     2    mode            permission bits
12     4    uid
16     4    gid
20     8    size            logical length in bytes
28     8    used            bytes actually stored; holes count nothing
36     24   atime/mtime/ctime, nanoseconds
60     4    depth           levels of indirection below this inode
64     32   root            hash of this file's top block
96     8    change          version stamp; changes whenever this inode does
104    152  inline          file data or symlink target when it fits
```

`used` is in bytes rather than blocks because there is no fixed block to count
once chunk sizes vary, and because it feeds NFSv3's `fattr3.used`, which RFC
1813 defines in bytes. It is the sum of the spans of the non-hole leaves.

`depth` makes the tree self-describing: a reader knows how many indirect levels
to walk without consulting anything else, and a file grows a level by writing
one new top block whose single entry is the old root. It is also *authoritative*
rather than a cross-check — with variable-length leaves the number of leaves
depends on the data, so `depth` cannot be recomputed from `size`.

`change` is here for a protocol this server does not yet speak, and is the one
field in the record that is far cheaper to allocate now than to add later.
**Nothing reads it today** — NFSv3 has no use for it — so it needs a reason on
the record rather than in someone's memory, or it will be reclaimed as dead
space by the next person to want eight bytes.

NFSv4 requires a per-object *change attribute*: a value that differs whenever
the object's data or metadata changes, which clients use for cache validation in
place of comparing timestamps. A timestamp cannot stand in for it here, because
`ctime` comes from the wall clock and two modifications inside one clock tick
would be indistinguishable. The value is allocated from a single monotonically
increasing counter in `fsinfo`, taken on every mutation of any inode — one
counter rather than one per inode, so a directory gets a change stamp for free,
and a counter rather than a hash of the record, so that a server can advertise
`NFS4_CHANGE_TYPE_IS_MONOTONIC_INCR` and a client may assume the value only ever
rises. Mutations made after the last consistency point reuse their numbers after
a crash, which is exactly the window in which the data they describe is also
lost, so the two stay consistent.

**It is written from the first implementation, not reserved as zeros.** A
reserved field is deleted as unused and is wrong the first time it is read;
writing it costs one counter increment on a path that is already rewriting the
record.

The eight bytes come out of the inline area, which drops from 160 to 152. The
record cannot grow instead: 256 bytes is what puts inode *n* at offset
*n* × 256 and fits 256 inodes in one metadata block. The inline threshold was
always this project's number rather than a derived one — the WAFL paper sets
none — so moving it costs nothing but the handful of files between 153 and 160
bytes, which gain one object each.

[nfsv4-assessment.md](nfsv4-assessment.md) records why this field is here now
rather than when an NFSv4 server is actually written, and what else such a
server would need.

### Directories

A directory is a file whose blocks are `dirent` blocks: entries sorted by a
64-bit **keyed hash of the name**, ties broken by the name, each
`{name_len, inode, type, name}`. The hash is keyed with a per-filesystem salt
held in `fsinfo`, so a client cannot craft colliding names, and identical
directories within one filesystem still hash alike and share blocks. A lookup
hashes the name and binary-searches the block index, so a directory of a
million entries costs two or three GETs rather than a scan.

`READDIR` returns entries in hash order, which POSIX allows, and its cookie is
derived from the entry's hash: the top 56 bits of it, taken as 1 when they are
all zero, over an 8-bit rank, from 1, among the entries that share those bits.
No entry's cookie is therefore below 256, which keeps 0, 1 and 2 as
`vfs.DirEntry.Cookie` reserves them: 0 is the first request's cookie, and `.`
and `..`, which the backend synthesises, take 1 and 2 and come first. A cookie
names a position that inserting or removing *other* entries does not move, so
a client resumes exactly where it left off; the cookie verifier is always
zero, which RFC 1813 §3.3.16 allows a server whose cookies are always valid;
and `NFS3ERR_BAD_COOKIE` is never returned for a cookie this server issued.
The hash function, the first-key index that locates the leaf holding a hash
and the exact cookie encoding are phase 3's ADR; the direction and the cookie
semantics are
[ADR 0025](adr/0025-keep-content-hash-names-sweep-weekly-under-retained-roots-and-a-window-and-answer-synchronous-procedures-after-the-consistency-point.md)
section 8.

Directory entries are variable-length, so a `dirent` block is as long as the
entries packed into it and no longer. That works only because a reference
carries its span: a layout where position implied offset would force every
`dirent` block but the last to be padded to 64 KiB, and a directory's `size`
would stop meaning anything. This is the reason the span layout would be right
even if issue #18 were closed tomorrow with fixed chunking kept forever.

This replaces the PoC's inline `map[string]uint64`, which forced the entire
directory to be rewritten — and re-serialized into the global snapshot — on
every create.

---

## 5. The write path and consistency points

Writes accumulate in memory as dirty blocks. Nothing is uploaded until a
consistency point, which runs every few seconds, on NFS COMMIT, or when dirty
state exceeds a threshold. WAFL's §3.4 point applies unchanged: batching means
hot blocks like the inode file and upper indirect levels are written once per
consistency point rather than once per request.

A consistency point is:

1. **Seal.** Mark every dirty block `IN_CP`. New writes that would modify an
   `IN_CP` block are deferred; writes to anything else proceed. This is WAFL's
   `IN_SNAPSHOT` rule from §4.2, and it exists so the server never stops
   answering while a consistency point is in flight. A size change is one
   write for this rule: it changes the inode's size and the file tree that
   size describes together, so a consistency point holds both or neither
   ([ADR 0012](adr/0012-a-commit-stores-a-truncate-whole-or-not-at-all.md)).
2. **Hash bottom-up.** Compute hashes leaves first, so each parent is hashed
   only once its children's names are final. This pass is pure computation and
   touches no network.
3. **Upload.** PUT every new block. Order is irrelevant — they are immutable
   and nothing references them yet — so this is one wide parallel fan-out. A
   block whose hash the mount knows to be present (section 3) is not
   uploaded, which is dedup and crash-recovery reuse in the same step. The
   seal of step 1 has already handed every hash the point computed, uploaded
   or not, to a sweep in progress (section 8), and the fan-out and a sweep's
   delete batch take turns, so no block the point will name is deleted under
   it.
4. **Swap.** Once *every* block is durable, compare-and-swap `fsinfo` with
   `If-Match` on the ETag of the `fsinfo` this mount's tree descends from:
   the one its last successful swap returned, or, before any, the one it
   loaded. The loaded ETag comes from the same response as the `fsinfo` body
   it describes, never from a separate `HEAD`, which could belong to a newer
   `fsinfo` than the body and let this swap replace another mount's commit
   undetected
   ([ADR 0020](adr/0020-a-mount-loads-the-root-pointer-and-its-etag-in-one-read.md)).

Step 4 after step 3 is WAFL's one ordering constraint from §3.6: all blocks of
the consistency point reach storage before the root does. Violating it is the
only way to produce a root that names something absent. The new `fsinfo`
enters the point's root in the retained-root table of section 8, dropping the
oldest
([ADR 0025](adr/0025-keep-content-hash-names-sweep-weekly-under-retained-roots-and-a-window-and-answer-synchronous-procedures-after-the-consistency-point.md)
section 3).

A CAS the store refuses with another mount's `fsinfo` in place means another
mount advanced the filesystem. The PoC's answer — refuse further writes and
demand a remount — stays, because merging two divergent trees is a different
problem and pretending otherwise loses data silently. A CAS that fails
without showing that — a lost reply, a 409, a reply without an ETag — is
not taken for a second writer: the mount's knowledge of `fsinfo` is in
doubt, and one read of it, body and ETag together, settles whether the swap
took effect, nothing changed, or another mount wrote, before the mount
writes `fsinfo` again
([ADR 0022](adr/0022-a-failed-root-swap-is-settled-by-one-read-of-the-root-pointer.md)).

Steps 3 and 4 hold no lock on the namespace, which is what step 1 exists
for: the tree a consistency point will write is fixed when it is sealed, and
the uploads, the swap, and any read that settles a swap in doubt run while
the server keeps answering. What the swap decides depends only on the
`fsinfo` ETag the point was sealed against, never on changes made since, so
divergence detection is unchanged by them. A change made while a point is in
flight is not in it: the mount stays dirty until a point that holds the
change succeeds, so a point's success clears the dirty state only if nothing
changed since its seal; a later point supersedes an earlier one by carrying
everything the earlier sealed and the changes since; and one point of a
mount runs at a time, a second request waiting for the first and then
carrying only what it missed
([ADR 0023](adr/0023-a-commit-seals-the-namespace-under-the-lock-and-uploads-outside-it.md)).

A procedure that RFC 1813 §1.6 lists as synchronous — `CREATE`, `MKDIR`,
`SYMLINK`, `MKNOD`, `REMOVE`, `RMDIR`, `RENAME`, `LINK`, `WRITE` with
`FILE_SYNC`, and `COMMIT` — is answered only after a consistency point that
holds its change has succeeded. Its change is made as every change is, in one
hold of the namespace lock, and it then waits, holding no lock, for a point
sealed after the change to be applied; the committer runs a point at once
when anyone is waiting. With one point in flight at a time and a later point
carrying what the earlier one missed, that is group commit with no new
mechanism: a waiter waits for at most two points, and every change made during
one flight is committed together by the next. A point that fails for a store
error is retried with a bounded backoff while anyone waits, since a reply
would claim stable storage the change has not reached; a waiter is refused,
with `ErrIO`, only when this mount can never make its change durable, after
divergence or a failed final commit. The wait lives in the backend's `Create`,
`Mkdir`, `Symlink`, `Remove`, `Rmdir` and `Rename`, so the protocol layer does
not change; `COMMIT` and stable writes already wait, and `SETATTR`, which the
list leaves out, does not. An operator who prefers the proof of concept's
latency starts the mount with **`-async-namespace`**, which answers those six
procedures once their change is in memory, so that a crash before the next
point loses changes the client was told were complete, and which weakens
nothing for `COMMIT` or for stable writes; such a mount logs one warning at
start-up saying so
([ADR 0025](adr/0025-keep-content-hash-names-sweep-weekly-under-retained-roots-and-a-window-and-answer-synchronous-procedures-after-the-consistency-point.md)
section 6).

---

## 6. Snapshots

Creating one copies the active root inode into the `fsinfo` snapshot table under
a name. That is 256 bytes and no I/O beyond the consistency point that carries
it, precisely as §3.4 describes. Deleting one removes its entry; the blocks
only it reached are unmarked at the next sweep and reclaimed after the window
of section 8, which is what lets a reader still browsing the snapshot finish.
The retained roots of section 8 are not snapshots: they have no names, appear
nowhere under `.snapshot`, and exist for rewind.

Because the paper's snapshots are user-visible through NFS (§2.1), and because
ours cost the same, the filesystem exposes them the same way:

```
/mnt/.snapshot/hourly.0/project/notes.txt
/mnt/.snapshot/nightly.2/project/notes.txt
```

`.snapshot` is synthesized at lookup: it does not exist in any directory block,
it appears in no READDIR listing, and each child resolves to a root inode from
the `fsinfo` table, mounted read-only. Recovering a file becomes `cp`, with no
administrator involved — which was the paper's motivation for exposing them at
all.

Scheduled snapshots (hourly, nightly, with rotation) are policy over this
primitive and belong in the daemon, not the format.

---

## 7. Reading

`GETATTR(ino)`: read `inode_file[ino × 256]` — one block fetch, usually cached.

`READ(ino, offset, n)`: walk `depth` indirect levels from the inode's root hash,
accumulating spans to choose a child at each level, then fetch the chunks. At
depth 2 that is at most three fetches, and in practice the indirect blocks are
hot. Depth 3 at a fanout of 1638 covers about 4 PiB of 1 MiB chunks, so nothing
stored here needs a fourth level.

Every fetched block is cacheable forever without invalidation, because its key
is its hash. That is worth stating plainly: **a content-addressed cache has no
coherence protocol**, because a given key's contents can never change. The PoC
already relies on this; the redesign extends it to all metadata.

A read sees the file at one instant. Holding what orders it against writes to
the file and against a consistency point's swap, it decides which blocks of its
range are dirty in memory and which references name the rest, and copies out
the dirty bytes it needs; it fetches the referenced blocks only after letting
go. Fetching late loses nothing, because a block named by its hash cannot
change. So a read never returns less than a write acknowledged before it
began, nor a mixture of bytes from before and after one write
([ADR 0005](adr/0005-read-takes-one-view-under-the-file-lock.md)).

---

## 8. Free space: why the block-map becomes mark-and-sweep

This is the one place where a faithful translation of WAFL is the *wrong*
answer, and it is worth being explicit about why.

The block-map (§4.1) answers "may this disk address be reused?", and the
bit-per-snapshot layout works because a disk block has *positional* identity —
it is one slot, referenced from one place per tree. Content-addressed blocks do
not work that way. One block may be reached through thousands of paths, in any
number of snapshots, in trees belonging to other people who share the bucket.
There is no single "the" reference to record a bit for, and the hash space is
far too sparse to index by number.

The equivalent question here is "may this object be deleted?", answered by
**mark-and-sweep over reachable hashes**: a mark from every retained root, a
full listing of the bucket, and a window before anything is deleted
([ADR 0025](adr/0025-keep-content-hash-names-sweep-weekly-under-retained-roots-and-a-window-and-answer-synchronous-procedures-after-the-consistency-point.md)
sections 2 to 5).

**Retained roots.** `fsinfo` names every root the mark starts from: the active
root, every named snapshot's root, and the **K most recent committed roots**,
kept as 256-byte root inodes with their epochs, for **rewind**: a tool can
make any of them the active root again, so their blocks must stay. K is a
field of `fsinfo`, 16 by default.

**The window.** W, a field of `fsinfo`, 24 hours by default, is how long a
sweep waits after its mark begins before it deletes anything, and so how stale
a **reader** may be. A read-only mount, or any process that resolved blocks
from a root, re-reads `fsinfo` at least every W/2 and finishes each operation
within W/2 of the read it is based on. Every block such a reader fetches once
deletes have begun belongs to a root that was active after the mark began, and
such a root reaches only blocks that were reachable when the mark began, so
marked, or that a consistency point has introduced since, which rule 1 below
protects. A reader that cannot refresh keeps serving and meets at worst
`ErrIO` on a block the sweep has since deleted, never wrong bytes, since
fetching verifies; a tool that works from one root for longer re-reads
`fsinfo` and continues, which costs little, since an unchanged subtree has the
same hash under the new root.

**A sweep** runs in the one writing mount, as a goroutine of it, or apart from
every mount only when no mount writes the bucket. Its steps:

1. **Begin.** Write the sweep marker, one mutable object at a key of its own,
   and take the store's `LastModified` for it as the reference time *t0*:
   every time the sweeper compares is the store's, never its own clock. Read
   `fsinfo` with its ETag; in the writing mount it must be the one the mount's
   last swap gave it, with the root pointer's knowledge known and the mode
   writable, or the sweep does not begin. From here on the writing mount
   records in **`referenced`** every hash a consistency point sealed since, or
   in flight at this instant, references: the hashes it computed for its new
   blocks, whether it uploads them or finds them present.
2. **Mark.** Walk from every root `fsinfo` named, recording every hash
   reached. Shared subtrees are visited once — two roots that share a subtree
   name it with the *same* hash — so marking many roots costs the change
   between them, not their sum. The **mark set** may be a superset of what was
   reached, a Bloom filter whose false positive keeps garbage, and is never a
   subset. The **visited set** that stops the walk descending twice into one
   metadata block is exact, since a false positive there would skip a subtree
   never walked.
3. **List.** After the mark, list every object under `b/` and `m/`, streaming
   each page against the mark set. A **candidate** is a listed object that is
   unmarked and whose `LastModified`, which the listing gives for every
   object, is not after *t0*.
4. **Wait.** Delete nothing before *t0* + W, however soon the mark and the
   listing finish.
5. **Delete.** A candidate is deleted only if it is also not in `referenced`.
   Deletes go in batches of the size `-check` probed for the store, with
   single `DELETE` as the fallback. Before each batch the sweeper reads
   `fsinfo`'s ETag and stops if another writer has moved it. In the writing
   mount a batch runs while no consistency point is uploading, and every
   deleted hash is removed from the known set of section 3.
6. **End.** Delete the marker.

A dry run makes steps 1 to 3 and reports what it would delete; it deletes
nothing. The sweeper keeps no state the bucket does not hold: a sweep that
stops or crashes leaves its candidates for the next, which begins again at
step 1. A sweep may also verify every object's body against its key as it
lists, which reads the whole bucket and is run on purpose, never by default.

Two properties make this cheap, and they come directly from content
addressing:

- **Shared subtrees are visited once** (step 2). WAFL got the analogous saving
  from its bitmap; we get it from the Merkle structure.
- **The mark set is exact or conservative, never the opposite.** There is no
  ambiguity about whether a reference is live; a filter may only err towards
  keeping.

What a mark costs is a `GET` of every inode-file block and every indirect
block, since a leaf's hash is read from its parent and `dirent` and data
blocks are leaves: at the envelope of section 15, about 0.4 × 10^6 `GET`s plus
one or more for every file larger than one chunk, which under cloud-like use
is most files, so about 10^8 `GET`s and about 14 hours at a planning rate of
2,000 requests per second that is unmeasured on the target; the listing is
about 9 minutes more. Sweeps therefore run **weekly** by default, and a sweep
spans at least W from its marker to its first delete.

Safety rules, all non-negotiable:

1. **Never delete what a consistency point since the mark began has
   referenced.** A writer uploads blocks before the `fsinfo` that references
   them, and may reference a block it found present rather than upload it, so
   a block can be legitimately unreferenced by every root at the mark and
   live by the time the sweep deletes. Nothing in the store orders one
   process's `PUT` against another's `DELETE` of a key, so the rule is kept in
   memory, in the writing mount: the seal records the point's hashes before
   any upload, the fan-out and a delete batch take turns, and a deleted hash
   leaves the known set, so a point can neither skip an upload of a block the
   sweep has deleted nor lose one it uploaded. Apart from the writing mount no
   point runs, which is the stand-alone sweep's precondition.
2. **Never delete an object created after the mark began**, by the store's
   clock: the listing gives every candidate its `LastModified`, and one after
   *t0* is kept, whatever else holds.
3. **Never delete before the window has passed.** The first delete waits for
   *t0* + W, so every reader that refreshes inside W/2 is on a root the mark
   or rule 1 covers before anything goes.
4. **Never sweep a bucket whose roots you cannot all enumerate.** Sweeping is
   only sound when `fsinfo` names every live root. Subtree hashes handed out
   as capabilities, a reader that holds a root for longer than W/2, and a
   second writer are invisible to the mark; so keep such a bucket
   append-only, run no second writer, and require every consumer to refresh
   inside W/2.
5. **Fail safe.** Every doubt keeps an object: a filter's false positive, a
   sweeper's lost state, a stopped sweep. The one exposure the rules only
   narrow is a second writer's swap landing between the batch's check of
   `fsinfo` and its deletes, which the single-writer rule already forbids.

Garbage is therefore held for at least W and, with a weekly sweep, for up to
about eight days: a bucket holds the live set, a week's drops, and whatever a
stopped sweep left for the next.

---

## 9. NVRAM, and why we do not need it

WAFL logs NFS requests to battery-backed RAM so it can acknowledge a write
before it reaches disk, replaying the log after an unclean shutdown (§3.5). The
paper is careful about the distinction: it logs *requests*, not dirty blocks,
which is why a rename costs ~150 bytes instead of 32 KB, and why an NVRAM
failure can lose requests but cannot corrupt the on-disk image.

We have no NVRAM, and the cloud equivalent — a durable low-latency log — is
exactly the thing object storage is worst at. But NFSv3 already solves this at
the protocol level, and the PoC already implements the pieces:

- A client's `UNSTABLE` write may be acknowledged from memory. The client is
  required to retain the data until it issues `COMMIT` and gets a success.
- `COMMIT` forces a consistency point and returns only when `fsinfo` has moved.
- Every reply carries a **write verifier**. If the server restarts, the verifier
  changes, and the client detects this and *re-sends* everything it had not
  committed.

The client's memory is the NVRAM. This is not a workaround — it is what the
UNSTABLE/COMMIT mechanism was designed for, and it is the reason a
consistency-point filesystem and NFSv3 fit together as neatly as they do. The
one obligation is absolute: **the write verifier must be freshly random on every
process start**, or a client will assume unacknowledged writes survived when
they did not.

The procedures RFC 1813 §1.6 lists as synchronous have no such contract: a
client told that a `CREATE` or a `RENAME` completed holds nothing it could
resend. So those procedures wait for a consistency point before they are
answered (section 5), which is group commit on the point rather than a log. A
point costs a parallel fan-out and one compare-and-swap, so a durable log in
the bucket could at best halve the reply latency, and would cost a replay
protocol and a second-writer rule for its entries. An intent log, or a local
journal on SSD, is revisited only if the measured latency of group commit on
the target demands it; `-async-namespace` is the operator's way to take the
proof of concept's latency, and its window, instead
([ADR 0025](adr/0025-keep-content-hash-names-sweep-weekly-under-retained-roots-and-a-window-and-answer-synchronous-procedures-after-the-consistency-point.md)
section 6).

---

## 10. Crash recovery

There is none, which is the point of §3.5.

`fsinfo` names a tree whose every block was durable before `fsinfo` moved.
Whatever was in flight at the moment of the crash is a set of unreferenced
objects, which the sweeper's listing finds and, once a mark has begun after
they were written and the window of section 8 has passed, collects. On restart
the filesystem reads `fsinfo` and is immediately consistent. No log replay, no
scan, no `fsck`, and mount time is independent of filesystem size.

Partially-uploaded blocks cannot be mistaken for good ones: a block's key is the
hash of its contents, so a truncated body is simply an object nothing will ever
ask for. Object stores also make a PUT atomic, so no reader sees a half-written
block.

---

## 11. What this fixes relative to the proof of concept

| | Proof of concept | This design |
|---|---|---|
| Namespace storage | One gzipped JSON document | Merkle tree of 64 KiB blocks |
| Cost of one create | Rewrite **entire** namespace | Rewrite root→leaf path, ~3 blocks |
| Commit cost | O(filesystem) | O(changed paths) |
| Directory of 1M files | Whole map re-serialized per change | Two or three blocks touched |
| Metadata cache | Whole-namespace, invalidated per commit | Per-block, never invalidated |
| Snapshots | None | Free; user-visible under `.snapshot/` |
| Garbage collection | None — chunks leak on delete | Weekly mark-and-sweep from every retained root over a full listing, deleting only after a window |
| Bucket growth | 440 snapshots from one smoke test | Bounded by live set plus sweep lag |
| Mount time | Download and parse whole namespace | One GET of `fsinfo` |
| Memory | Entire namespace resident | Working set only |

The first row causes all the others. Writing the namespace as one document is
what makes commits O(filesystem), forces whole-namespace caching, and makes
snapshots unaffordable. WAFL's §3.2 — metadata lives in files — is the single
idea that dissolves the whole cluster.

---

## 12. What gets worse

Worth stating plainly, because the PoC is better at some things:

- **More round trips for a cold read.** The PoC has the whole namespace in
  memory after mount; a path lookup is free. Here a cold lookup walks indirect
  blocks. Mitigated by caching, which is unusually effective given there is no
  invalidation, but it is a real regression for small filesystems.
- **Small filesystems pay tree overhead.** A hundred files do not need three
  levels of indirection. The `depth` field means shallow trees stay shallow, but
  there is a floor.
- **Implementation complexity is several times larger.** Indirect-block walking,
  repacking a level when the number of leaves changes, `IN_CP` deferral and
  sweeping are all real code with real edge cases. The PoC fits in a day; this
  does not.
- **Sweeping is a background job that can go wrong.** A bug deletes live data.
  It must be conservative, restartable, and dry-runnable before it ever deletes.

---

## 13. Security note on content addressing

Because a block's key is the hash of its contents, anyone who can list the data
bucket can test whether you store a *particular* file: hash the candidate, look
for the key. Against a shared or public bucket this is a confirmation-of-file
attack, and it is inherent to convergent addressing, not a bug in this design.

If that matters, name each block by a keyed hash of its plaintext and encrypt
its body under a filesystem key. Equality of two blocks is then visible only
to holders of the key: dedup survives within the filesystem and stops at the
trust boundary — which is the honest trade, and exactly the trade convergent
encryption tries to blur. That is the direction for issue #17, whose ADR
decides the functions and where the keys live, under the constraint this
attack sets, that a key readable from the bucket is no key
([ADR 0025](adr/0025-keep-content-hash-names-sweep-weekly-under-retained-roots-and-a-window-and-answer-synchronous-procedures-after-the-consistency-point.md)
section 10).

---

## 14. Implementation order

Each phase is independently testable, and the existing NFS, RPC and store layers
carry over unchanged — only `blobfs` is replaced.

1. **Block layer.** Typed blocks, hashing, prefix routing, cache — section 3's
   four rules, over opaque bodies. The indirect-block format belongs to phase 2,
   which is what keeps this phase independent of issue #18. This phase also
   makes the measurement that decides section 3's upload policy, `HEAD`-then-
   `PUT` against unconditional `PUT` on the target cluster, and gives `-check`
   the throughput and batch-size probes the sweeper's sizing needs.
   Test: round-trip every block type; verify data blocks never land in metadata;
   verify a body that does not hash to its key is rejected rather than served.
2. **File trees.** Indirect walking over the span-carrying format of section 4,
   read/write/truncate at arbitrary offsets, sparse holes, growing and shrinking
   `depth`.
   Test: differential against `os.File` under random operation sequences, run
   twice — once with the fixed chunker and once with a deterministic chunker
   that emits adversarial sizes, since the tree must not be able to tell them
   apart.
3. **Inode file and directories.** Inode file as a regular file, `dirent`
   blocks in keyed-hash order with hash cookies (section 4), binary-searched
   lookup, after the phase-3 ADR that fixes the hash function and the
   first-key index.
   Test: a million-entry directory; verify block touch counts, not just results.
4. **Consistency points.** `IN_CP` marking, bottom-up hashing, ordered upload,
   `fsinfo` CAS with the retained-root table, and group commit for the
   synchronous procedures with `-async-namespace` (section 5), after the
   phase-4 ADR and the specs ADR 0013 requires before the code.
   Test: kill the process at each step; assert the mount is always consistent,
   never references a missing block, and has answered no synchronous
   procedure whose change the next mount does not see.
5. **Snapshots.** Root-inode table, `.snapshot` synthesis in LOOKUP.
   Test: snapshot, modify, confirm the snapshot is unchanged and shares blocks.
6. **Sweeper.** Mark from every retained root, a full listing, the age rule
   by the store's clock, the window, the in-memory record of what points have
   referenced since the mark began, batched deletes of the probed size,
   dry-run mode, refusal when live roots cannot all be enumerated (section
   8), after the phase-6 ADR and the sweeper's spec.
   Test: churn, sweep, assert nothing reachable from any retained root or from
   a point in flight was deleted — the one test that must never be flaky.

Phases 1–4 give a filesystem strictly better than the PoC. 5 and 6 are the
features the PoC cannot have at all.

---

## 15. Open questions

**The design envelope**, first, which is a bound and not a question: up to
10^8 files and 1 PiB in one bucket, for cloud-like storage patterns — files
written whole and read back, rarely rewritten in place, more often larger
than one chunk than not — with a **weekly** reclaim target. In the owner's
words: "It's not going to be a universal fit-for-all filesystem. The most use
cases will be cloud like storage patterns. I think weekly target is fine
here." The sweeper of section 8 is sized against the high end of that
envelope. A mark reads about 0.4 × 10^6 inode-file blocks and one or more
indirect blocks for every file larger than one chunk: about 10^8 `GET`s when
most files are, about 14 hours at a planning rate of 2,000 requests per
second that is unmeasured on the target cluster, against about 9 minutes if a
few huge files held the bytes; the listing is about 1.1 × 10^6 pages, about
9 minutes more; and the mark set holds about 1.2 × 10^9 hashes, about 1.5 GB
as a Bloom filter at a 1% false-positive rate. Every figure is derived from
the envelope and the planning rate, and none is measured; what the real count
of multi-chunk files is, and what the cluster sustains, are the measurements
phase 1 owes
([ADR 0025](adr/0025-keep-content-hash-names-sweep-weekly-under-retained-roots-and-a-window-and-answer-synchronous-procedures-after-the-consistency-point.md)
section 1).

The questions:

- **Which chunker?** *Narrowed.* The layout question is settled: references
  carry spans, so the tree is indifferent to where boundaries fall
  ([ADR 0001](adr/0001-file-trees-carry-chunk-spans.md)), and phase 2 of section
  14 is no longer blocked. What remains open is whether to cut on content rather
  than by byte count — issue #18 — which is an optimization and is held to #18's
  own bar: measured dedup ratios over a documented corpus, at parameters derived
  for object storage rather than borrowed from backup tools. Adopting it later
  replaces the chunker and the write path's re-chunking rule, and nothing else.
- **Should the inode file be sparse?** Freed inodes leave holes. WAFL keeps an
  inode-map file (§3.2). A free list in `fsinfo` is simpler and probably enough.
- **Multi-writer.** Single-writer-with-detection is correct and limiting. Doing
  better means per-subtree leases or a real consensus layer, and is a much
  larger design.
- **Where does the snapshot schedule live?** Policy in the daemon, but the names
  and rotation have to survive restarts, so something must persist in `fsinfo`.

---

## 16. Decision records

Decisions that constrain work not yet done live in `docs/adr/`, one file per
decision, each with its alternatives and the assumptions behind it. The
convention and the index are in [docs/adr/README.md](adr/README.md). This
document is normative: where it and an ADR disagree, one of them has a bug and
it is not this one.

| ADR | Decision | Sections it constrains |
|---|---|---|
| [0001](adr/0001-file-trees-carry-chunk-spans.md) | File trees carry chunk spans; the chunker is a policy | 3, 4, 7, 14 |
| [0002](adr/0002-duplicate-request-cache.md) | A duplicate request cache, keyed per connection instance, replays the reply to a retransmitted non-idempotent call | none — it constrains `internal/sunrpc` and `internal/nfs`, which section 14 carries over unchanged |
| [0003](adr/0003-write-backpressure.md) | Buffered writes are bounded by a byte budget; a writer that has to wait performs the drain itself | 5, 9 |
| [0004](adr/0004-chunk-cache-owns-its-bytes.md) | The chunk cache stores its own exact-length copy of each chunk, charges what it holds, and does not re-verify hits | 3 |
| [0005](adr/0005-read-takes-one-view-under-the-file-lock.md) | A read takes its view of a file — size, chunk references and the dirty bytes it needs — at one instant under the file's lock, and fetches chunks holding no lock | 7 |
| [0006](adr/0006-a-pending-trim-is-part-of-the-file.md) | A truncate that cannot shorten a stored chunk at once queues a trim that every read, write and flush honours and a later truncate can only lower; a flush applies it without buffering or charging it | none — it constrains `internal/blobfs`, which section 14 replaces |
| [0007](adr/0007-maximum-file-size.md) | A regular file is at most 2^20 chunks long; `vfs.FS.MaxFileSize` declares the limit, FSINFO advertises it, and a size or write past it is refused before anything is touched | none — it constrains `internal/blobfs` and `internal/nfs`, and adds `MaxFileSize` to the `vfs.FS` contract, which the backend replacing `blobfs` (section 14) implements too |
| [0008](adr/0008-no-size-flag-wraps.md) | No size flag wraps: `cmd/strata` refuses a `-chunk-size` that a `uint32` cannot hold, and gives a `-cache` too large to express in bytes the largest bound there is | none — it constrains `cmd/strata` only |
| [0009](adr/0009-a-negative-commit-interval-is-refused.md) | A negative commit interval is refused before anything starts: `blobfs.New` refuses a negative `Config.CommitInterval` before it touches the store, and `cmd/strata` a negative `-commit-interval` before it opens the store; zero still selects the default | none — it constrains `internal/blobfs` and `cmd/strata` only |
| [0010](adr/0010-a-new-filesystem-is-never-owned-by-root-by-accident.md) | A new filesystem is never owned by root by accident: `cmd/strata` refuses a `-uid` or `-gid` that is neither −1 nor an id from 0 to 4294967294 before it opens the store, and −1 means the real uid or gid strata runs as, which it takes from `os.Getuid` and `os.Getgid` rather than the user database; no flag that `run` converts wraps | none — it constrains `cmd/strata` only |
| [0011](adr/0011-a-read-only-fs-writes-nothing-to-its-bucket.md) | A read-only FS writes nothing to its bucket: `blobfs.New` with `Config.ReadOnly` refuses a bucket that holds no root pointer, after reading it and before any write, where it used to create a filesystem, and reaches the store only through `store.ReadOnly`, so nothing a read-only `FS` does writes to the bucket | none — it constrains `internal/blobfs` only |
| [0012](adr/0012-a-commit-stores-a-truncate-whole-or-not-at-all.md) | A commit stores a truncate whole or not at all: a size change holds a commit gate for reading, and `Sync` holds it for writing while it flushes every file a truncate has cut into a stored chunk since that file's last flush, and then commits, so no commit pairs a truncate's size with bytes it removed | 5 — the rule on size changes in step 1; otherwise `internal/blobfs`, which section 14 replaces |
| [0013](adr/0013-data-integrity-protocols-are-specified-in-tla.md) | The commit protocol, the file data path, the NFS durability contract and the write budget are specified in TLA+ under `docs/tla` and checked by TLC; specs and Go share one vocabulary, `docs/vocabulary.md` | 5, 8, 14 — the consistency point of section 5 and the sweeper of section 8, phases 4 and 6 of section 14, are specified before their code; otherwise `docs/tla`, `docs/vocabulary.md` and the review of changes to traced code |
| [0014](adr/0014-state-machines-are-tables-and-permission-checks-are-policies.md) | State machines are explicit transition tables run by `internal/fsm`, and every check of what a caller may do is a pure policy in `internal/policy`, whose Unix rules reproduce today's checks; the mount mode becomes the first machine; ADR 0018 replaces its fixed scope for new and changed code | none — it constrains how `internal/blobfs`, `internal/sunrpc`, `internal/nfs` and `cmd/strata` express state and permission checks, and adds `internal/fsm` and `internal/policy`, which the backend replacing `blobfs` (section 14) can reuse |
| [0015](adr/0015-every-mount-command-carries-nosuid.md) | Every mount command strata prints, documents or scripts carries `nosuid` and `nodev`, since any local user can reach the server as any uid and an impostor can bind the port if the mount outlives strata; `cmd/strata`'s `mountOptions` builds the printed one | none — it constrains `cmd/strata`, `scripts/`, `README.md`, the docs' mount commands and the `Cred` doc comment in `internal/sunrpc` |
| [0016](adr/0016-a-failed-accept-is-retried-or-ends-in-the-final-commit.md) | A temporary Accept error is retried with net/http's bounded backoff, and every way out of `run` once `New` has returned makes the final commit | none — it constrains `internal/sunrpc` and `cmd/strata`, which section 14 carries over unchanged |
| [0017](adr/0017-removing-a-directory-removes-its-inode.md) | Removing a directory's name removes the directory, whatever its count; every link-count change `unlink` and `Rename` make goes through one function; buckets earlier builds wrote are not repaired | none — it constrains `internal/blobfs`, which section 14 replaces, and adds to the `vfs.FS` contract that an object left with no name is gone, which the backend replacing `blobfs` implements too |
| [0018](adr/0018-state-machines-and-policies-are-a-standing-rule.md) | New and changed stateful code expresses its state as an explicit transition table run by `internal/fsm`, and every decision about whether a caller may do something is a pure policy in `internal/policy`, unless an ADR exempts the code, and the register `docs/adr/exemptions.md` lists every exemption; a security-relevant transition fires only once its policy permits it, in one hold that holds the lock serializing its machine exclusively | 14 — the code of every phase is new code under these rules; otherwise it constrains how every package expresses state and decisions about callers, and replaces ADR 0014's fixed scope |
| [0019](adr/0019-a-prune-pass-deletes-only-below-its-own-commit.md) | A prune pass deletes only snapshots whose keys sort below the one its commit swapped the root pointer to, keeping the newest `-snapshot-retention` of them, and never reads the root pointer, so the snapshot the root pointer names is never deleted; `prunable` in `internal/blobfs` is the one place that decides what a pass deletes | none — it constrains `internal/blobfs`, which section 14 replaces; the sweeper of section 8, specified before its code (ADR 0013), inherits the rule that nothing the active root names is deleted |
| [0020](adr/0020-a-mount-loads-the-root-pointer-and-its-etag-in-one-read.md) | A mount loads the root pointer and its ETag in one read: `loadOrInit` takes both from one store call, `GetWithETag`, never from a separate `Head`, so the ETag its first commit compare-and-swaps against is the ETag of the namespace it loaded, and a root pointer read that returns no ETag fails the mount | 5 — step 4's `If-Match` ETag, which the `fsinfo` load inherits; otherwise `internal/store`'s `Store` interface and `internal/blobfs`, which section 14 replaces |
| [0021](adr/0021-the-unconditional-root-write-needs-the-operators-opt-in.md) | The unconditional root write needs the operator's opt-in: a conditional write of the root pointer that the store answers with 501 fails the commit, and nothing more is written, unless the mount was started with `-allow-unconditional-root`, which restores the unconditional write and asserts a single writer; `-check` fails such a store without the flag and passes it with a caveat with it; `fallbackAllowed` in `internal/blobfs` is the one place that decides it | 2 — the note on where this runs; 5 — step 4's swap, whose `fsinfo` form inherits that no store reply grants an unconditional write; otherwise `internal/blobfs` and `cmd/strata` |
| [0022](adr/0022-a-failed-root-swap-is-settled-by-one-read-of-the-root-pointer.md) | A failed root-pointer swap is settled by one read of the root pointer, never taken for a second writer: a write of the root pointer whose reply did not establish its ETag leaves the mount's knowledge of it in doubt, a machine under `FS.mu`, and the mount writes the root pointer no further until one read shows it naming the attempt (adopted), the snapshot the namespace descends from (its ETag taken), or another writer's (diverged, with that writer named in the log); `classifyRoot` in `internal/blobfs` is the one place that decides it | 5 — step 4's failed CAS, whose `fsinfo` form inherits that divergence needs a positive showing from a read; otherwise `internal/blobfs`, which section 14 replaces |
| [0023](adr/0023-a-commit-seals-the-namespace-under-the-lock-and-uploads-outside-it.md) | A commit seals the namespace under the lock and runs its store calls outside it: `FS.mu` is held only to encode the namespace and to apply an outcome, the commit gate only until the seal, and `FS.commitMu` serialises commits; a commit's success clears the dirty flag only if nothing changed since the seal, which `FS.changes` counts, so a change made while a commit is in flight is in the next commit; the swap and ADR 0022's verdicts read nothing a change writes | 5 — steps 3 and 4 hold no namespace lock, and a later consistency point supersedes an earlier one; otherwise `internal/blobfs`, which section 14 replaces |
| [0024](adr/0024-every-namespace-change-is-marked-dirty-and-a-refused-setattr-makes-none.md) | Every change to the namespace is marked dirty in the hold that makes it: `SetAttr` asks `internal/policy` for every attribute it sets before it applies any, in one hold, and applies all of `sa` or none, which `vfs.FS.SetAttr` promises; a `Remove` or `Rmdir` of a directory entry that names no inode changes nothing, as a `Rename` of it does, and only a `Rename` onto it replaces it | none — it constrains `internal/blobfs`, which section 14 replaces, and adds to the `vfs.FS` contract that `SetAttr` applies all of `sa` or none, which the backend replacing `blobfs` implements too |
| [0025](adr/0025-keep-content-hash-names-sweep-weekly-under-retained-roots-and-a-window-and-answer-synchronous-procedures-after-the-consistency-point.md) | Blocks keep their content-hash names, for an envelope of 10^8 files and 1 PiB of cloud-like use with a weekly reclaim target; every sweep marks in full from every root `fsinfo` names — the active root, the named snapshots and the K most recent commits — lists the bucket in full, deletes nothing before the window W has passed, nothing created after the mark began by the store's clock, and nothing a point since the mark began has referenced, and keeps no state the bucket does not hold; manifests are deferred to #153; a procedure RFC 1813 §1.6 lists as synchronous is answered after a consistency point that holds its change, unless `-async-namespace` opts out, and the proof of concept is unchanged; directories are in keyed-hash order with hash cookies that never take the values `vfs.DirEntry.Cookie` reserves; the upload probe is a measured policy defaulting to an unconditional `PUT` outside a bounded known set; #17's direction is a keyed hash convergent within the filesystem | 3, 4, 5, 6, 8, 9, 10, 11, 13, 14, 15 — group commit and the seal's hand-off of section 5, the retained roots, the window and the sweep of section 8, the envelope of section 15; the formats and the specs are the phase-3, phase-4 and phase-6 ADRs' |
