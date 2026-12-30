# 0061. The foundations of v0.3: phases 1 to 4 on bucket format 3, no block deleted, and migration by copy

**Status:** Accepted, by the owner's decisions of 2026-11-05 and 2026-12-17
**Date:** 2026-12-17
**Revised:** 2026-12-18 — three statements about encrypted filesystems and the
refusal of `root` were too strong, and are corrected in place. §2, decision 1, said
that encrypted names keep every property listed there. They do not keep the
capability property, by the owner's decision D5. §2, decision 8, gains a limit: a
user of the mount who can also list the bucket can test whether some content is
stored. §5 said that a bucket that holds `root` is refused as format 2, whatever else
it holds. It is still always refused. But the refusal names format 2 only once the
configuration object and the key are accepted, because the owner's rule of 2026-12-13
for a mount puts them first. ADR 0062 works out the details. It is Proposed, and none
of these corrections rests on it. No decision moved.
**Revised:** 2026-12-21 — the throughput probes move out of `--check`, by the
owner's decision O2 of 2026-12-21, which ADR 0063 records. They live in a program,
`cmd/strata-measure`, which is built from the repository and is not part of a
release. §1 put them in `--check`, and §9 named "`--check`'s probes" in ADR 0063's
row. §9 lets a later ADR move an item only to another ADR of its table, so the move
needs this revision. §1 and §9 are corrected in place. The `Delete` of §3, on
`--check`'s own probe keys, is a different probe and does not change.
**Revised:** 2026-12-23 — cross-references only, for ADR 0064. The chunker interface that
§1 and §9 name is one fixed layout there, and not a Go interface (its §3). *Alternatives
considered* says that #18 "can land in any release". That holds only if ADR 0067 adds a
field of required features. §2, decision 1, names the 40-byte reference of ADR 0001. A
reference above level 0 is 50 bytes (its §1). No decision moved.
**Revised:** 2026-12-23 — a figure that `docs/DESIGN.md` §15 changed. A consistency point
with one `CREATE` supersedes about 70 KiB in a filesystem of a hundred files, and not
about 30 KiB, because the inode file now consists of whole blocks (ADR 0065 §1). §3 and
Assumption 3 are corrected in place. No decision moved.
**Revised:** 2026-12-24 — cross-references only, for ADR 0066. §7 names its
error for `.snapshot`. §8 says that its cookie has 56 bits of hash and 7 for collisions, and not 8.
§10 names the place of the new text on `ReadDir`. No decision moved.
**Revised:** 2026-12-24, second — for ADR 0067. The first note of 2026-12-23 says that #18
"can land in any release" only if ADR 0067 adds a field of required features. That holds, with
a new level (ADR 0067 §1). Corrected in place: in §5, the row of an `fsinfo` of version 3 and
the bullet on a creation that was cut short; in §7, the first paragraph, the retained roots,
the snapshot table and the last paragraph; the row of ADR 0067 in §9; two bullets of
*Consequences*; and the bullet on a field that fences older writers. The active root is now
beside the 16 retained roots, and not one of them. The snapshot table is outside `fsinfo`,
which holds a reference to it. No decision of the owner changed.
**Revised:** 2026-12-25 — for ADR 0073, compression (#278). The owner added it to v0.3 on
2026-12-23. §1 and §9 each gain a row for it. It lands after ADR 0066 and ADR 0067, and before any
code writes a filesystem of format 3 for a user, since it changes the bytes of every block and of
the configuration object. §4 says what a second upload of a block can now change. *Context* counts
one ADR more. No earlier decision moved.
**Revised:** 2026-12-27 — for ADRs 0068 and 0074. ADR 0068 defers no write during a consistency
point, so its rows in §1 and §9 no longer say "`IN_CP` deferral". `SETATTR` waits too, so the row of
`--async-namespace` in §1 names it, and §1 gains a row for `--max-dirty`. §3 and §8 name the sections
of ADR 0068 that meet their points. §3 also says when a point starts under `--async-namespace`. §9 names
ADR 0074, the write cache, which comes right after v0.3. §10 gains rows on `Commit`, on a diverged mount
and on `--max-dirty`. §11 names a third way in which phases 1 to 4 are worse. No decision of the owner changed.
**Revised:** 2026-12-28 — for ADR 0069. Its row in §9 now names the first `vfs.FS` on format 3 too, which comes before the cutover.
The table of §10 has five new rows. No decision moved.
**Revised:** 2026-12-29 — for ADR 0077. The table of §10 has two more rows, on a `Create` of a name that exists and on the times of a new file with a
size. No decision moved.
**Revised:** 2026-12-29 — the scope of v0.3 is smaller, by the owner's decision of that day (*Context*). Compression, prefetch and the local flash cache
move to the next release. §1, §9 and *Context* follow. The numbers 0071 and 0072 stay kept for prefetch and the flash cache. D16 and D20 to D24 stand
for the release that brings them.
**Revised:** 2026-12-30 — §3 records that the owner accepted the growth of the bucket again, with the calculated numbers of ADR 0068 §7. It
also says how §6 applies to a copy between two buckets of format 3. No decision moved.
**Issue:** #15; with #9, #14, #16, #17, #18, #54, #106, #111 and #153

## Context

**What forced a decision now.** v0.3 begins the redesign of `docs/DESIGN.md`
(#15). Thirteen ADRs, 0061 to 0073, were planned to settle it, and about twenty pull requests
build it. Two of them, 0071 and 0072, now belong to the next release (below). Each later ADR needs one base to cite: what v0.3 holds and leaves
out, what bucket it writes, what it does with an old bucket, and what it keeps
for v0.4. This ADR is that base.

**The owner's decisions.** The v0.3 plan, which the owner accepted on
2026-12-17 with "Accept all", as the session gave it. The plan numbered its
ADRs 0060 to 0071. ADR 0060 then went to #204, so every plan number moves up by
one here. Those that this ADR rests on:

- **D1.** v0.3 is the redesign's phases 1 to 4, client-side encryption, bucket
  format 3, `info` and `verify` for format 3, and migration by copy. The
  sweeper (#9) and snapshots (#16) stay in v0.4. v0.3 deletes no block, and the
  README says that every block is kept. The known cost is about 0.2 to 0.3 MiB
  of metadata garbage per consistency point, derived and not measured.
- **D2.** #204's interim fix shipped as v0.2.3 (ADR 0060).
- **D3.** v0.3 refuses a format-2 bucket by name and writes nothing to it.
  Users copy their files into a new bucket through two mounts. There is no
  converter and no support for two formats.
- **D4 to D8 and D14.** Encryption ships in v0.3. Its design is ADR 0062's.
  D8 makes creation explicit, `strata create` with `--key-file F` or
  `--no-encryption`, and a mount of an empty bucket refuses with a hint. That
  reverses ADR 0039's "no create flag".
- **D9.** The reclaim draft is harvested into the new ADRs. It gets no third
  review round. Its 16 open findings become entry criteria for the v0.4
  sweeper ADR.
- **D10.** The 24-hour window is a delay before deletes. Format 3's `fsinfo`
  carries K = 16 retained roots and W = 24 h. A read-only mount refreshes
  within W/2.
- **D11.** Format 3 reserves an empty snapshot table, and refuses `.snapshot`
  as a name in the root directory.
- **D12.** #18, content-defined chunking, does not gate v0.3.
- **D13.** `--async-namespace` is added. `--snapshot-retention` and
  `--verify-chunks` are removed, both `BREAKING:`, so verification is always
  on. Every other flag keeps its name.
- **D15.** Hard links are not in v0.3.
- **D16 to D19.** Prefetch is on by default, and is ADR 0071's. Latency against
  parallelism is measured on ECS and on AWS S3. The README gives client mount
  options.
- **D20 to D24.** The local flash cache is off by default, and is ADR 0072's.
  The cache is never evidence that a block is in the bucket, and `verify` never
  reads it.

**The scope was cut on 2026-12-29.** The session asked: "Move compression, reading ahead and the flash cache to the next release?" The owner answered: "Yes,
move them". This replaces D16 to D24 as far as they say that v0.3 has prefetch or the flash cache. What they decide about both stands for the release
that brings them. What remains of D16 to D19 for v0.3 is that latency and parallelism are measured, and that the README gives client mount options. ADR 0073,
*Context*, has what the owner was told of compression.

The owner's nine decisions of 2026-11-05 are older. No document on `main`
records them except ADR 0042 §4, which records the fifth. §2 records all nine.

**What the repository has.** Read at `f2da73b`.

- The proof of concept's bucket is format 2. Its keys are `root`, the root
  pointer, and objects under `snapshots/` and `chunks/` (ADR 0039 §8). A root
  pointer of version 1 or 2 is mounted, and any other version is refused (ADR
  0045).
- A writable mount of a bucket with no root pointer creates a filesystem only if
  the bucket holds nothing (ADR 0039 §1).
- A prune pass deletes superseded snapshots and keeps the newest
  `--snapshot-retention`, 10 by default (ADR 0019). Nothing in
  `internal/blobfs` deletes a chunk.
- `docs/DESIGN.md` §14 says that phases 1 to 4 "give a filesystem strictly
  better than the PoC". §11 says that the proof of concept's bucket growth is
  "440 snapshots from one smoke test". The first claim is false for bucket
  growth (§3). The second predates ADR 0019's pruning.
- The reclaim draft is on the branch `draft/reclaim-adr`, cut from `897c1c5`
  and never merged. Its ADR, numbered 0025 there, records the decisions of
  2026-11-05, sizes the sweeper and proposes a closure of #111. `reviewer` found
  2 high, 6 medium and 8 low findings in it on 2026-11-06, and review stopped
  there. Two questions to the owner were left open. D9 and D10 answer them.

**What this constrains.** ADRs 0062 to 0073. `docs/DESIGN.md` §11, §14, §15
and §16 now. §3, §4, §5, §7, §9 and §13 later, through the ADRs §9 names, and
§8 through the v0.4 sweeper ADR. The README at the cutover and at the release. It changes no code, no test, nothing in
`internal/vfs` and nothing in `docs/tla/`.

## Decision

### 1. What v0.3 holds, and what it leaves out

**In v0.3:**

| Part | What it holds | ADR |
|---|---|---|
| Phase 1, the block layer | Typed blocks, prefix routing, verify on fetch, the memory cache, block knowledge (ADRs 0040 and 0048), a bounded known set (#106, #201), the upload policy (§4), read bounds, the fetch scheduler with single-flight, counters, and throughput probes in `cmd/strata-measure`, outside the releases | 0063 |
| Encryption and the config object | #17 and #54, designed into phase 1 | 0062 |
| The block version | The first byte of each block says how the block is stored. So compression can come later without a new format. v0.3 compresses nothing | 0073 |
| Phase 2, file trees | The codec of `docs/DESIGN.md` §4, the chunker interface with fixed 1 MiB chunks, a new `MaxFileSize`, the leaf iterator | 0064 |
| Phase 3a, the inode file and handles | Allocation, generation, handle encoding, link counts, the create verifier | 0065 |
| Phase 3b, directories | Keyed-hash order, hash cookies, the reserved name `.snapshot` | 0066 |
| Phase 4, `fsinfo` | Format 3's `fsinfo`, `strata create`, mount and load, the refusal of format 2, the read-only refresh | 0067 |
| Phase 4, the consistency point | The two sets of changes, group commit, `--async-namespace`, the flip of `NfsDurability` | 0068 |
| The cutover | `cmd/strata` on the new backend, `internal/blobfs` deleted, the flags D13 removes | 0069 |
| Admin commands | `info` and `verify` on format 3 | 0070 |
| Documents | The README's migration procedure, client mount options (D19), the statement that every block is kept, the release documents | at the cutover and the release |

**Out of v0.3:**

- compression (#278, ADR 0073), which was in it until 2026-12-29. The next release has it;
- prefetch, which will be on by default (D16, ADR 0071). It was in v0.3 until the same day, and comes with the next release too;
- the local flash cache, which will be off by default (D20 to D24, ADR 0072). The same holds for it;
- phase 5, snapshots (#16);
- phase 6, the sweeper (#9, #111, #153);
- hard links (#14, D15);
- more than one writer;
- a tool that rewinds to a retained root, which is #221's successor;
- an intent log;
- NFSv4;
- content-defined chunking (#18), unless its measurement is done in time (D12);
- strided and backward prefetch, until they are measured (D16);
- a reader of format 2, and a converter from it (D3).

**Flags and commands.** D13 and D8, as the release will see them:

| Flag or command | v0.2.3 | v0.3 |
|---|---|---|
| `--async-namespace` | none | New. Without it, a namespace procedure and a `SETATTR` wait for a consistency point (ADR 0042 §4, ADR 0068 §6) |
| `--max-dirty` of 0 or less | no limit | Refused, `BREAKING:`. There is a least value (ADR 0068 §8) |
| `--snapshot-retention` | the snapshots a prune pass keeps | Removed, `BREAKING:` |
| `--verify-chunks` | `=false` turns verification off | Removed, `BREAKING:`. Every fetch is verified |
| `--flash-cache-policy`, `--flash-cache-path`, `--flash-cache-size` | none | None. They come with the flash cache, in the next release (ADR 0072) |
| `strata create` with `--key-file F` or `--no-encryption` | none | New. The only way to make a filesystem (ADR 0062, ADR 0067) |
| A writable mount of an empty bucket | creates a filesystem (ADR 0039) | Refused with a hint to run `strata create`, `BREAKING:` |
| Every other flag | | The same name. What it means on format 3 is the ADR of its phase |

### 2. The owner's decisions of 2026-11-05

The owner made nine decisions for the redesign on 2026-11-05, in two rounds
that day, as the session gave them. The reclaim draft recorded them, and this
section records them on `main`. Each reason is the draft's, checked again here.

1. **Keep content-hash block names, and do not rebase the design on ZFS.**
   - *Why.* Naming is not the choice; reclaim is. Content addressing keeps the
     deduplication of the write stream, an upload that is safe to repeat,
     snapshots and clones as one copied root inode, replication as a copy of
     the keys that are absent, the 40-byte reference of ADR 0001, and the
     capability property of `docs/DESIGN.md` §3. What it costs is a
     reachability walk for each sweep. Allocated ids with deadlists, ZFS's
     shape, give up deduplication and still need a traversal to audit leaks.
   - *Where.* `docs/DESIGN.md` §3 stands. In an encrypted filesystem the name is
     a keyed hash of the content (decision 8, ADR 0062). That keeps every
     property above within one filesystem, except the capability property. By
     D5, holding a block's hash no longer grants read access there.
2. **The design envelope is 10^8 files and 1 PiB in one bucket, for cloud-like
   storage patterns, with a weekly reclaim target.** In the owner's words: "It's
   not going to be a universal fit-for-all filesystem. The most use cases will
   be cloud like storage patterns. I think weekly target is fine here."
   - *Why.* The sweeper must be sized against a stated scale. A weekly target
     lets a full mark of every retained root fit in one sweep, so no
     incremental reclaim is needed.
   - *Where.* `docs/DESIGN.md` §15, *At what scale?*, gives the arithmetic.
3. **Reclaim is a full mark from every retained root, over a full listing.**
   The first round chose a manifest per consistency point. The second round
   deferred manifests to #153. What stands: the mark starts from every retained
   root, the age rule takes its reference time from the store's clock and never
   from the sweeper's, and the size of a delete batch is a probed parameter.
   - *Why.* The only sound test for deleting a shared block is that no retained
     root reaches it. A set carried between marks either reclaims almost
     nothing or deletes live data. A manifest would save the listing, which is
     small next to the mark, and costs one object per consistency point and a
     chain to walk.
   - *Where.* The v0.4 sweeper ADR.
4. **`fsinfo` keeps recent committed roots, and the mark includes them.** K and
   W were left to the architect.
   - *Why.* It gives a rewind point after a bad consistency point, and closes
     the gap of a reader on an older root.
   - *Where.* D10 fixed K = 16 and W = 24 h, with W as a delay before deletes
     rather than an age of roots to mark from. §7 says what format 3 holds.
5. **A synchronous NFS procedure is durable before its reply, through group
   commit on the consistency point, with a flag to opt out. An intent log is
   revisited only on measured latency.**
   - *Why.* RFC 1813 §1.6 lets a client assume that the change is on stable
     storage when the reply comes, and a client never sends an answered
     `CREATE` again (ADR 0042, *Context*).
   - *Where.* ADR 0042 §4 already records it. D13 names the flag
     `--async-namespace`. ADR 0068 builds it.
6. **Directories are in hash order, with hash cookies, settled before
   phase 3.**
   - *Why.* A cookie that is a position in name order moves on every insert, so
     a client that resumes a listing after a `CREATE` repeats or skips entries.
     A cookie made from the name's hash does not move.
   - *Where.* ADR 0066. It rewrites the name order of `docs/DESIGN.md` §4.
7. **A phase-1 measurement on ECS decides the upload probe. The default is an
   unconditional `PUT`, with a bounded known set.**
   - *Why.* §4.
   - *Where.* §4 records the policy. ADR 0063 builds it.
8. **The direction for encryption is a keyed hash, convergent within the
   filesystem, with equality visible only to holders of the key.**
   - *Why.* It defeats the confirmation-of-file attack of `docs/DESIGN.md` §13
     and keeps deduplication inside one filesystem.
   - *Limit.* "Visible only to holders of the key" is too strong. A user of the
     mount who can also list the bucket needs no key to test whether some content
     is stored. The user writes it, and sees whether a new object appears.
     Deduplication inside the filesystem causes this.
   - *Where.* ADR 0062.
9. **ECS metadata and its index: nothing depends on them, and any use stays
   optional.**
   - *Why.* strata must work on any S3-compatible store, and every path of the
     design works from `fsinfo` and a listing.
   - *Where.* Every ADR of v0.3.

### 3. v0.3 deletes no block

**The rule.** No code in v0.3 calls the store's `Delete` on a key of format 3:
a block under `b/` or `m/`, the config object, or `fsinfo`. The only `Delete`
that v0.3 makes is `--check`'s, on its own probe keys. An ADR of v0.3 that needs
another `Delete` revises this section first.

**Why.** A safe delete needs the sweeper. The sweeper needs a closure of #111,
the race between a skipped upload and a delete. The reclaim draft's closure was
found open by review: two of its findings are high (§8). A block deleted
wrongly loses data that nothing can bring back. A block kept wrongly costs only
space. So v0.3 keeps everything, and the sweeper waits for an ADR that closes
#111.

**What stays in the bucket:**

- every metadata block that a consistency point supersedes;
- every data block of a file that is removed, truncated or written over;
- the blocks of a consistency point that failed before its swap;
- on a versioned bucket, every earlier version of `fsinfo` and of a block that
  was uploaded again (§4).

**What it costs.** `docs/DESIGN.md` §15 gives the arithmetic. In short, derived
and not measured:

- At the envelope, a consistency point that holds one `CREATE` supersedes about
  0.2 to 0.4 MiB of metadata. In a filesystem of a hundred files it supersedes
  about 70 KiB.
- A client that makes one namespace call at a time gets one consistency point
  for each call, since each call waits for its own (decision 5). So an untar of
  100,000 files can leave about 20 to 40 GB of superseded metadata at the
  envelope.
- With `--async-namespace`, the namespace procedures and `SETATTR` do not wait. If
  there are changes, a point then starts `--commit-interval` after the last seal.
  It starts earlier for a `COMMIT` or a stable `WRITE`, and when a call waits for
  room in memory (ADR 0068 §7, §8). Calls that wait at the same time share a point.
- Deleted data is never freed. A workload that writes files once and keeps
  them pays little. A workload that rewrites or deletes data pays for every
  byte it ever wrote.

The owner accepted D1 with "about 0.2 to 0.3 MiB". The derivation in §15 gives
0.2 MiB where the new inode sits in its parent's inode-file block, and up to
about 0.4 MiB where it does not (Assumption 2).

**The owner accepted the growth again on 2026-12-30**, as the session reports it: the
bucket only grows until the cleanup in v0.4. The numbers that the owner had seen are
calculated, and come from the table of ADR 0068 §7:

| What is copied, one file after another | Old metadata that stays |
|---|---|
| 1,000 small files | About 200 MiB |
| The same in a very large filesystem | 350 to 550 MiB |
| One file of 10 GiB | About 20 MiB |

Two costs that ADR 0068 §7 also names are not in these numbers. The file of 10 GiB can
leave up to about 85 MiB of chunks that a point caught half full. Each `SETATTR` of a
copy that sets times or modes is one point more. The README names both.

**What a user can do before v0.4.** Copy the filesystem into a new bucket, compare the
files, and delete the old bucket. The steps are those of §6, with the same release for
both mounts. A copy holds only what is live. The README says so in *The bucket only
grows*, beside the statement that strata deletes no block.

**The hooks that #111's fix needs.** #111 cannot happen in v0.3, because
nothing deletes a block. Phases 1 and 4 must still keep what its fix will need,
so that v0.4 does not have to rebuild them:

1. Every decision to upload a block, or to skip its upload, is made in one place
   in the block layer (ADR 0063).
2. A consistency point knows every hash it references before its upload fan-out
   begins, and decides to skip an upload only after that list is complete (ADR
   0068 §4).
3. One upload fan-out runs at a time (ADR 0068 §4).
4. An entry of the known set can be removed (ADR 0063).

### 4. The upload policy

**The semantics stay.** Storing a block is idempotent. A second upload of the
same block leaves, under the same key, a body that opens to the same plaintext.
Its bytes and its length can differ if another build compressed the block. No
content that strata reads depends on them. With a `HEAD` before the `PUT`,
another length only causes an upload that is not needed (ADR 0073 §11). The
object's `LastModified` moves.

**How a mount learns that a block is present is a policy.** Its default:

- A block whose hash is in the mount's **bounded known set** is not uploaded.
  A hash enters the set when this mount uploaded the block, or fetched it and
  verified it. A hash that a fetch found corrupt or missing is `Suspect` and is
  uploaded again (ADRs 0040 and 0048).
- Every other block is uploaded with an unconditional `PUT`, with no `HEAD`
  before it.
- A `HEAD` before the `PUT` is an option of the policy. Measurement M4, the
  duplicate fraction of the write stream, decides before the release whether it
  is the default.
- The local flash cache is never evidence that a block is in the bucket (D20 to
  D24). No skipped upload and no state of block knowledge rests on it.

**Why.** On a LAN, a `HEAD` and then a `PUT` costs two round trips where a `PUT`
costs one. The probe pays only when most blocks are duplicates, and that
fraction is not measured. An unconditional `PUT` also drops the proof of
concept's assumption that an object that exists has the right contents. The
known set holds only what this mount checked itself, which narrows #30.

**A versioned bucket.** On a bucket with versioning on, every `PUT` of a key
that exists keeps the earlier object as a version, and each version is billed
whole (*Sources*). So a block uploaded again is stored twice. ADR 0063 says what
strata does about it, and the README warns about it (*What this does not
decide*).

### 5. Bucket format 3, and the refusal of format 2

**Format 3** is the redesign's bucket format. Its keys are:

- `fsinfo`, the one object that is written more than once;
- blocks under `b/` and `m/` (`docs/DESIGN.md` §3);
- the config object, whose key ADR 0062 names.

Format 2 uses `root`, `snapshots/` and `chunks/`. Format 3 never writes any of
these, and its config object's key is none of them. Its version number is 3. The
proof of concept wrote versions 1 and 2, so no release can take one format for
the other.

**What each release does with each bucket.** Nothing below writes to a bucket
it refuses.

| The bucket holds | v0.3, writable mount | v0.3, read-only mount | `strata create` | v0.3 `info`, `verify` | v0.2.x, writable | v0.2.x, read-only |
|---|---|---|---|---|---|---|
| nothing | refused, with a hint to run `strata create` | refused | creates format 3 | refused | creates format 2 (ADR 0039) | refused (ADR 0011) |
| format 2: the object `root` | refused, naming format 2 | refused, naming format 2 | refused | refused, naming format 2 | mounts | mounts |
| format 3: `fsinfo` of version 3 | mounts, if it also passes ADR 0067 §7, steps 7 to 9 | mounts, if it also passes ADR 0067 §7, steps 7 to 9 | refused | read, if it also passes ADR 0067 §7, steps 7 to 9 | refused, `ErrBucketNotEmpty`, naming an object | refused, `no filesystem` (ADR 0011) |
| `fsinfo` of another version | refused, naming the version (ADR 0045) | refused, naming the version | refused | refused | as format 3 | as format 3 |
| other objects only | refused | refused | refused | refused | refused (ADR 0039) | refused |

- A bucket that holds `root` is always refused, whatever else it holds. If it also
  holds a configuration object, a mount judges that object and the key first, by the
  owner's rule of 2026-12-13. The refusal then names format 2 only once both are
  accepted.
- ADR 0067 §6 settles a bucket in which `strata create` was cut short.
  v0.2.x refuses it, as it refuses any bucket that is not empty.
- The refusal of format 2 names format 2, says that this release reads format
  3, and points to the copy of §6. ADR 0067 pins its text.
- v0.2.x's refusal names the first key the bucket lists, such as a `b/` key. It
  is safe but does not say why. v0.2.3 shipped without a change to it.

### 6. Migration by copy

A user moves a filesystem from format 2 to format 3 by copying its files
through two mounts. There is no converter (D3). The README's procedure, written
at the release, follows this outline:

1. Mount the old bucket with a v0.2.x release, v0.2.3 or later, with
   `--read-only`.
2. Make a filesystem in a new, empty bucket with `strata create`.
3. Mount the new bucket with v0.3, with another `--listen` port and another
   mount point.
4. Copy with `cp -a` or `rsync -a`.
5. Run `strata verify` on the new bucket.
6. Keep the old bucket until you are satisfied with the new one.

**What the procedure must also say.** These were found while writing this ADR,
by reading ADRs 0028, 0031 and 0043, not by running a copy:

- **Owners need root.** A copy that keeps each file's owner and group runs as
  root. strata squashes a claim to be root unless it runs with `--allow-root`
  (ADR 0043). So both mounts need `--allow-root`: the old one so that root can
  read every file, and the new one so that root can set owners, groups and
  times (ADRs 0028 and 0031).
- **The risk of that.** With `--allow-root`, any local user can claim to be root
  on that mount (ADR 0043). The README puts a caution before that step: copy on
  a host with no untrusted local users.
- **What a copy does not keep.** Change times, file ids and handles. NFS clients
  of the old mount must mount the new one again. Format 2 holds no hard link
  and no special file, since strata refuses `LINK` and `MKNOD`, so a copy loses
  neither.
- **What it costs.** Every byte is read from the old bucket and written to the
  new one, through the host that runs the copy.

**Why a copy and not a converter.** A copy is the only path that also suits
encryption, which is chosen when a filesystem is created and never converted.
It needs no code. The old bucket stays whole as the way back. A format-2 bucket
is bounded in practice by a namespace held in memory, so a copy is affordable.

### 7. What format 3 reserves for v0.4

Format 3 holds these from v0.3, so that v0.4 can add snapshots and the sweeper
without a new format. Before ADR 0067, ADR 0045 §2 made any new field a change of
format, and a new format would make every user copy again.

- **K = 16 retained roots.** `fsinfo` holds the active root and the 16 committed
  roots before it, each as its 256-byte root inode with its epoch. v0.3 writes
  them: every consistency point adds the root that was active, and drops the
  oldest (ADR 0067 §4). They are for rewind, and v0.4's mark starts from them.
  ADR 0067 fixes their encoding, and ADR 0070 decides whether `info` shows them.
- **W = 24 hours.** A field of `fsinfo`, set when the filesystem is created.
  No v0.3 code changes it. In v0.4 a sweep deletes nothing until W after its
  mark began.
- **Readers refresh within W/2.** A read-only mount of format 3 reads `fsinfo`
  again at least every W/2, 12 hours by default, and moves to the root it names.
  Every other reader of format 3 that v0.3 ships, `info` and `verify` included,
  does the same, or its ADR says why it need not. v0.4's sweeper then needs
  nothing from v0.3's readers that they do not already do.
- **An empty snapshot table.** Every `fsinfo` holds a reference to a table of
  named snapshots, which is empty in v0.3. A v0.3 binary copies the reference
  unchanged (ADR 0067 §5).
- **`.snapshot` in the root directory.** v0.3 refuses to add the name
  `.snapshot` to the root directory, through `Create`, `CreateExclusive`,
  `Mkdir`, `Symlink` or `Rename`, and changes nothing. ADR 0066 §7 picks the error,
  `vfs.ErrInval`. Other directories may hold the name.

**What format 3 does not promise.** That v0.4 needs no new format. The sweeper
ADR inherits 16 open findings (§8). One of them may need a field or a lease in
`fsinfo` that format 3 does not hold (*What this does not decide*). ADR 0067 §1
lets v0.4 add such a field with a new level, and without a copy.

### 8. What happens to the reclaim draft

The draft is not merged and not revived whole. Its parts go here:

| Part of the draft | Where it goes |
|---|---|
| The owner's nine decisions and their reasons (its *Context*, §1) | §2 of this ADR |
| The envelope arithmetic (its §1) | `docs/DESIGN.md` §15 |
| The upload policy (its §9) | §4 of this ADR; the mechanism to ADR 0063 |
| The rule that nothing is deleted before the sweeper | §3 of this ADR |
| The 56/8-bit cookie, the zero verifier, and no `NFS3ERR_BAD_COOKIE` for a cookie this server issued (its §8) | ADR 0066, which takes 7 bits in place of the 8, so that bit 63 is clear |
| The shape of group commit, and that the wait lives in the backend's `vfs` methods (its §6) | ADR 0068 |
| K and W, and the window as a delay (its §3) | §7 of this ADR, by D10; the encoding to ADR 0067 |
| The sweeper (its §2, §4, §5 and the sweeper parts of §7) and the #111 mechanism | the v0.4 sweeper ADR |

The branch `draft/reclaim-adr` stays on the remote as the record, unmerged. Its
ADR's number on that branch, 0025, belongs on `main` to another ADR.

**Entry criteria for the v0.4 sweeper ADR.** `reviewer`'s findings of
2026-11-06, as the session recorded them. That ADR answers each before it is
accepted.

- **High:**
  1. *Unstated orderings.* A delete batch must check `referenced` inside its
     exclusive hold, not while it builds the batch. A consistency point must
     decide to skip an upload only after its hashes are in `referenced`.
  2. *A delete whose outcome is in doubt.* A timeout, a retry after a lost
     reply, a partial multi-object delete, or a crash in a batch followed by a
     quick restart can let a `DELETE` land after the exclusion is released and
     after a new `PUT` of the same block. That deletes live data, and no rule of
     the draft covers it. It probably needs a fence: one based on time, one in
     the store, or a mount that will not start writable while it finds a live
     sweep marker.
- **Medium:**
  1. A mark that cannot fetch or verify a block. If it skips the block, one
     corrupt indirect block deletes a whole file. If it stops, reclaim stops
     for good.
  2. A second writer that joins during a sweep. The check of `fsinfo` before
     each batch sees swaps, not uploads.
  3. The delete phase is not sized. At about 200 keys in each serial batch on
     ECS before 3.8, a week's garbage could take days to delete, under a lock
     that synchronous procedures now wait on.
  4. The listing's 9 minutes assume parallel pages. `S3.List` reads one page
     at a time, so a listing at the envelope could take 15 to 30 hours.
  5. ADR 0018 was misread. An operator's sweep command is a caller, so it falls
     under the policy rule.
  6. #30 and #106 were narrowed too far. The proof of concept still has both
     defects. In v0.3, #106 folds into ADR 0063.
- **Low:**
  1. A lower W must not take effect before readers that use the old W have
     refreshed.
  2. The wait by the store's clock, and equal timestamps, need saying.
  3. The conditions under which the new exclusion cannot deadlock against ADR
     0023's lock order need saying.
  4. The sweeper's TLA+ list lacks the delete in doubt, a crash in a batch, a
     mark that cannot fetch, and a change of W.
  5. A collision of cookies. ADR 0066 answers this one for v0.3.
  6. The scope of the opt-out flag for `LINK` and `MKNOD`. ADR 0068 §6 answers
     this one for v0.3: the flag would cover both.
  7. Some numbers have no label.
  8. #83 should keep its `bug` label.
- **The reader argument's caveat.** `reviewer` found that the argument for W
  holds, but assumes that a read of `fsinfo` returns the current root. ECS
  geo-replication may not give that.

### 9. The sequence of ADRs for v0.3

Each ADR is accepted before the code it governs is written. A later ADR may move
an item to another ADR of this table by saying so.

**Since 2026-12-29, ADRs 0071 and 0072 are not ADRs of v0.3** (*Context*). Neither is written. Their numbers stay kept for them. Of ADR 0073, v0.3 has
the block version, and the next release the compression.

| ADR | What it settles | What it revises in `docs/DESIGN.md` |
|---|---|---|
| 0061 | This ADR: scope, the decisions of 2026-11-05, no deletion, format 3 and the refusal of format 2, migration, the reservations for v0.4, the reclaim draft, the conformance suite | §11, §14, §15, §16 |
| 0062 | Encryption and the config object: keyed block names, the key file, the key check, the refusals, plain mode, the documented limits | §3, §13 |
| 0063 | The block layer, phase 1: the seal and open interface, prefix routing, verify on fetch, the cache (ADR 0004 carried), block knowledge (ADRs 0040 and 0048 generalised), the bounded known set (#106, #201), the upload policy's mechanism, read bounds (the successor to ADR 0051 and #228), the fetch scheduler's demand and prefetch classes, single-flight, memory reservation, the interface of a cache tier, counters, the probes of `cmd/strata-measure` | §3 |
| 0064 | File trees, phase 2: the codec, walk, splice, holes, changes of depth, the chunker interface, `MaxFileSize` (replacing ADR 0007's), bounds when decoding, the leaf iterator | §4 |
| 0065 | The inode file and handles: allocation, generation (#107), handle encoding, `nlink` (ADR 0017), the create verifier (ADR 0041), locality of inode numbers | §4, §15 |
| 0066 | Directories: the `dirent` format, keyed-hash order and its salt, the first-key index, the cookie, the zero verifier, the error for a full hash prefix, name rules (ADRs 0047 and 0052), `.snapshot` refused; `vfs.FS.ReadDir`'s doc comment | §4 |
| 0067 | `fsinfo` format 3, create and mount: the codec with K, W, the change counter and the snapshot table; one-read load (ADR 0020); the opt-in (ADR 0021); a failed swap settled by one read (ADR 0022); `strata create` and resumable creation (the successor to ADR 0039); the refusal of format 2; the read-only refresh; the writer id and attempt nonce (#141); the spec `FsinfoSwap.tla` | §4, §5 |
| 0068 | The consistency point and group commit: dirty state, a write during a point, truncate atomicity (ADR 0012), the read view (ADR 0005), a later point carrying what an earlier one missed (ADR 0023), the budget (ADR 0003), triggers, shutdown (ADR 0033), group commit and `--async-namespace` (ADR 0042), the re-chunk rule, the state machines, the specs `ConsistencyPoint.tla` and `TreeData.tla`; `vfs.FS.Commit`'s promise | §5, §9 |
| 0069 | In its first half, the first `vfs.FS` on format 3: `internal/bucketfs`, what a read gives while the store is away, the permits of a read, `ReadDir`'s `max` (#250), and the totals for FSSTAT. In its second half, retiring the proof of concept: the cutover, deleting `internal/blobfs`, retiring `CommitProtocol`'s trace (an ADR 0013 revision), the `NfsDurability` trace again, exemptions E1, E3 to E5, E10, E11, E13 and E15 revoked, scope notes on the ADRs written for `blobfs`, the flags removed | §14, §16 |
| 0070 | Admin commands on format 3 (the successor to ADR 0046): `info`; `verify` with and without the key, which never reads the flash cache; `snapshots` retired or showing the retained roots; `BREAKING:` output | none |
| 0071 | Read-ahead and prefetch. In the next release | §7 |
| 0072 | The local flash cache and its three flags. In the next release | §7 |
| 0073 | Compression (#278), which lands after 0066 and 0067: the block version of a stored body, the key of a compressed block, the `compression` line of the configuration object, the defaults and the warning, the reader's bounds, and memory | §3, §4, §13 |

The ADR for content-defined chunking (#18) takes the next free number after its
measurement, in any release. The v0.4 ADRs for snapshots and the sweeper follow
v0.3.

ADR 0074, the write cache on a local disk, is not an ADR of v0.3. The cache comes right
after v0.3 (its O3). Only its reservation is in format 3 from the start, through ADR 0067.

### 10. The `vfs` conformance suite

**What it is.** A test-only package, `internal/vfs/conformance`, that tests the
`vfs.FS` contract through the interface alone. It runs against `blobfs` now. It
runs against the new backend from that backend's first `vfs.FS`. At the cutover
the `blobfs` entry goes and the suite stays. It is the net that catches what
about sixty `blobfs` test files encode about the contract without saying so.

**What it derives from.** The doc comments of `internal/vfs/vfs.go`; the ADRs
that add to the contract, 0007, 0011, 0017, 0024 to 0032, 0041, 0042, 0047 and
0052; the link counts of `docs/DESIGN.md` §4, which both backends keep; and this
section. It derives nothing from either backend's code.

**Intended differences.** A backend declares each of these, and the suite tests
what the backend declares. Any other difference between the two backends is a
defect of one of them.

| Difference | `blobfs` | The new backend | Authority |
|---|---|---|---|
| When a namespace change or a `SetAttr` is durable | Only after a later `Commit` or stable `Write` that returns nil | When the call returns nil, unless `--async-namespace` is given | ADR 0042 §1 and §4; ADR 0068 §6 |
| What `Commit` and a stable `Write` give when the store takes no change in time | The error of the store, as an I/O error | `vfs.ErrJukebox` after 2 minutes. Any other call that made its change gives `vfs.ErrIO` then, and the change stays | ADR 0068 §9, §12 |
| A new change in a mount that has diverged | `vfs.ErrStale` | `vfs.ErrROFS`, also in a mount that is `Halted` | ADR 0068 §9 |
| `--max-dirty` of 0 or less | No limit | Refused before anything starts | ADR 0068 §8, O6 |
| The order of `ReadDir` | Real entries in byte order of name | Keyed-hash order, which no test can predict | Decision 6; ADR 0066 |
| `ReadDir`'s verifier | Not zero. It changes when the directory changes. A call with a cookie that is not 0 and an old verifier that is not zero fails with `ErrBadCookie` | Always zero. A cookie the backend issued never fails with `ErrBadCookie`, and survives the insert or removal of other entries | ADR 0066 |
| The value of `MaxFileSize` | 2^20 chunks (ADR 0007) | ADR 0064's | ADR 0064 |
| `ReadDir`'s `max` | An estimate. A reply can be larger, and no call fails with `ErrTooSmall` | Exact, by the size of the reply. `ErrTooSmall` if the first entry does not fit | ADR 0069 §3; #250 |
| The name `.snapshot` in the root directory | As any other name | No call can add it: `vfs.ErrInval` | ADR 0066 §7 |
| What a call that only reads gives while the store cannot be reached | The error of the store, as an I/O error | `vfs.ErrJukebox`, for a listing with attributes too | ADR 0069 §5, O9 |
| A `Write` over several chunks, if a later one cannot be fetched | It can write the chunks before it, and return a short count | All bytes or none, with an error | ADR 0069 §7 |
| A `Write` that waits while its file is removed | It returns nil | `vfs.ErrStale` | ADR 0069 §7 |
| A `Create` with `excl` false of a name that exists | It needs write and search permission on the directory. It gives any object but a directory, whatever its mode. It applies a size as a second call that `SetAttr` judges, and returns no error if that call refuses it | Search permission on the directory is enough. The mode of the file decides, and a refusal is `vfs.ErrAcces`. Any object but a regular file gives `vfs.ErrExist`. The size is in the same step | ADR 0077; #162 |
| The times of a file that `Create` makes with a size | The size is a second change with a reading of the clock of its own. So the mtime and the ctime can be later than the atime | The size is in the same step, and the three times are equal | ADR 0077 §7 |

`blobfs`'s column describes its code as read at `f2da73b`. The new backend's
column is the target that its ADRs fix, and it binds the suite only once those
ADRs are accepted. The three rows of ADR 0068 on `Commit`, on a diverged mount and
on `--max-dirty` were added on 2026-12-27, from the code at `234a82d`. The suite cannot reach them through
`vfs.FS` alone: they need a store that fails, a second writer, or the command line.
The tests of ADR 0068 §14 and of the cutover (ADR 0069) cover them. The five rows before the last two were added on
2026-12-28, from the code at `b4195b1`. The suite can reach the first two of these. ADR 0069 §12 has the tests of the other three. The last two rows
were added on 2026-12-29. Both columns describe the code since part K4 of the cutover (ADR 0077 §7). A backend declares the two together.
The suite tests them, but not that the size is in the same step: that takes a crash (ADR 0077 §9, item 7). What
every backend must show about `ReadDir`, whatever it declares:

- a listing that follows the cookies from 0 returns every entry exactly once;
- no real entry has the cookie 0, 1 or 2;
- `.` and `..`, where a backend synthesises them, come first, with the cookies
  1 and 2 (`vfs.DirEntry.Cookie`'s doc comment).

The comment on `vfs.FS.ReadDir` states both kinds of verifier since ADR 0066 (its §6).

### 11. What changes in `docs/DESIGN.md` now

- **§11.** The table gains a column for v0.3, phases 1 to 4. The proof of
  concept's bucket growth is corrected: it prunes its snapshots. The cost of
  one create is given at both ends of the scale.
- **§14.** "Strictly better than the PoC" is replaced: phases 1 to 4 are worse
  in bucket growth, and for cold reads of a small filesystem. Since 2026-12-27 it
  names a third way, changes that a client sends one at a time (ADR 0068 §7). The releases are
  named. The paragraph on buckets in the proof of concept's format is now
  decided by §5 and §6. Hard links are out of v0.3. The opening paragraph names
  the conformance suite of §10.
- **§15.** It opens with the envelope and its arithmetic, and the garbage that
  v0.3 keeps. The chunker question says that #18 does not gate v0.3.
- **§16.** This ADR's row.

`docs/DESIGN.md` does not carry #15's old statement that phase 2 waits for #18
because of a layout of fanout 2048. ADR 0001 and §15 already removed that.

### 12. The state and policy rules, the specs, the contract and `CHANGES`

- **The state and policy rules.** This ADR adds no code. The requirements it
  sets add no machine and no policy. The read-only refresh (§7) is a step a
  mount takes on its own clock: it refuses nothing, so it is not a gate. The
  rule that nothing is deleted (§3) has no state. Nothing is exempted.
- **`docs/tla/`** does not change. ADR 0013 §1 still requires the specs of the
  consistency point before phase 4's code (ADR 0068), and of the sweeper before
  phase 6's.
- **`internal/vfs`** does not change. ADR 0066 changes `ReadDir`'s doc comment,
  and ADR 0068 the promise of `Commit` and of the namespace methods.
- **`CHANGES`** gains no line. No user can see anything this ADR decides until
  code lands. The lines come with the cutover: format 3, the refusal of format
  2, the explicit `strata create`, and the flags D13 removes, each marked
  `BREAKING:` where it needs action.

## Assumptions

Each is my judgement. The owner's decisions are in *Context* and §2.

1. **Status Accepted on creation**, as ADR 0060's was, because every decision
   here is the owner's. The structure, the requirements on later ADRs, and the
   numbers marked as derived are mine.
2. **The garbage arithmetic** (§3; `docs/DESIGN.md` §15). Full 64 KiB blocks at
   the envelope. One `CREATE` per consistency point. The new inode in the same
   inode-file block as its parent for the low end, and in another block under
   another level-0 block for the high end. A directory large enough to have a
   level-0 block of its own. None of it was run or measured. The plan's 0.2 to
   0.3 MiB is inside this range. Its upper end, about 0.4 MiB, is not.
3. **About 70 KiB in a small filesystem** (§3). A hundred files: an inode file of
   one whole block of 64 KiB and one small `dirent` block.
4. **The scope of "deletes no block"** (§3). It covers `fsinfo` and the config
   object as well as blocks, so that no v0.3 code needs a `Delete` on a format-3
   key. `--check`'s probes are left out, because they are its own objects under
   `strata-check/` and are not part of any format.
5. **Versioned buckets** (§3, §4). What AWS documents. What ECS does is not
   established, and nor is whether ECS buckets have versioning on by default.
6. **The snapshot table's invariant** (§7). That a v0.3 binary never drops or
   alters an entry is mine. It follows from §3: dropping an entry would let a
   v0.4 sweeper delete that snapshot's blocks.
7. **Every reader of format 3 keeps W/2** (§7). D10 names the read-only mount. I
   extended it to `info` and `verify`, so that a v0.4 sweep cannot make a
   long `verify` of v0.3 report a reclaimed block as damage.
8. **The `.snapshot` refusal is for the root directory only** (§7), as D11 says.
   `docs/DESIGN.md` §6 shows `.snapshot` only at the root.
9. **What the migration procedure must say** (§6). Read from ADRs 0028, 0031 and
   0043, not run.
10. **The listing at 15 to 30 hours** (§8, medium 4). `reviewer`'s figure, which
    takes 50 to 100 ms for one page. It was not measured.
11. **The planning rate of 2,000 requests per second** (`docs/DESIGN.md` §15).
    Kept from the draft. It is below AWS's documented rates and unmeasured on
    ECS.
12. **The conformance suite's package** (§10). `internal/vfs/conformance`, with
    only test files. Its place under `internal/vfs` says that it is the
    executable form of the contract.
13. **`blobfs`'s column in §10** describes its code, read at `f2da73b`. The code
    is the only authority for it, since no ADR pinned `blobfs`'s order or
    verifier.
14. **The scopes of ADRs 0062 to 0072** (§9). They come from the plan and its two
    addenda, renumbered. `docs/DESIGN.md` sections that each revises are my
    reading.
15. **No `CHANGES` line** (§12), since nothing a user sees changes yet.

## Alternatives considered

- **An offline sweep in v0.3.** The writer stops, a sweep lease is taken through
  `fsinfo`'s compare-and-swap, and a quiet period passes before the lease
  clears. It avoids #111's race inside a process. It needs a TLA+ spec and the
  mark's sizing first. The owner chose D1.
- **A converter, `strata convert`, into a new bucket.** For unencrypted 1 MiB
  chunks it could copy `chunks/<h>` to `b/<h>` inside the store, since the
  bodies and hashes are the same. It keeps a format-2 reader alive, and does not
  suit encryption. The owner chose D3.
- **Reading both formats.** It blocks the deletion of `blobfs` and doubles the
  maintenance.
- **Adding the snapshot table, K and W in v0.4** with a new format, marked
  `BREAKING:`. Every user would copy twice. The owner chose D10 and D11.
- **Reviving the reclaim draft whole, or a third review round now.** It would
  settle #111 before phase 1, at the cost of a long round on code that v0.3
  does not build. The owner chose D9.
- **Keeping implicit creation**, with `--key-file` at the first mount choosing
  encryption. A typo would make an unencrypted filesystem. The owner chose D8.
- **A `HEAD` before every upload** as the default. Kept as an option for M4 to
  choose (§4).
- **Content-defined chunking as a gate of v0.3.** The owner chose D12. ADR 0001
  makes the chunker a policy, so it can land in any release.
- **Hard links in v0.3, after phase 4.** The owner chose D15.

## Consequences

- Every later ADR of v0.3 cites one scope, one format and one set of
  reservations.
- A v0.3 bucket grows with everything ever written, until v0.4. The README says
  so, and says how a copy compacts it.
- Existing users must copy their files once to move to v0.3, and the copy needs
  `--allow-root` on both mounts to keep owners.
- No release mounts the other format, and none writes to it.
- v0.4 can add snapshots and the sweeper to format 3 without a new format. A
  field that the sweeper ADR needs comes with a new level (ADR 0067 §1).
- The conformance suite tests both backends against one contract until the
  cutover.
- Hard to change later: W, once readers rely on it; the 256 bytes of the
  reference to the snapshot table (ADR 0067 §5); the version number 3.

## What this does not decide

- **Encryption's design.** ADR 0062's.
- **The text of the refusal of format 2.** ADR 0067's.
- **Whether `fsinfo` needs a field that fences older writers.** ADR 0067 §1
  decides it: the level.
- **What strata does on a versioned bucket.** ADR 0063 and the README.
- **A rewind tool** that makes a retained root the active one again (#221's
  successor).
- **The value of each measurement.** M1 to M12 of the plan, each in the ADR
  that needs it.
- **The sweeper, its flags and its fence** (§8). The v0.4 sweeper ADR.
- **The rows of ADRs 0052 to 0060 in `docs/DESIGN.md` §16**, which are missing.

## Sources

Fetched on 2026-12-17 through a tool that summarises what it fetches.

- AWS, *Best practices design patterns: optimizing Amazon S3 performance*:
  <https://docs.aws.amazon.com/AmazonS3/latest/userguide/optimizing-performance.html>.
  "Amazon S3 supports at least 3,500 PUT/COPY/POST/DELETE or 11,000 GET/HEAD
  requests per second per partitioned prefix". The draft quoted 5,500 `GET`s
  on 2026-11-05, so the page has changed since. The planning rate of 2,000 is
  below both. (`docs/DESIGN.md` §15)
- AWS, *Amazon S3 API Reference*, `DeleteObjects`:
  <https://docs.aws.amazon.com/AmazonS3/latest/API/API_DeleteObjects.html>.
  "The request can contain a list of up to 1,000 keys that you want to delete."
  (`docs/DESIGN.md` §15)
- AWS, *Retaining multiple versions of objects with S3 Versioning*:
  <https://docs.aws.amazon.com/AmazonS3/latest/userguide/Versioning.html>. "If
  you overwrite an object, it results in a new object version in the bucket."
  "Each version of an object is the entire object; it is not just a diff from
  the previous version." (§3, §4)
- **Secondhand.** Dell, knowledge base article 000201703, *ECS Multi-Object
  Delete fails to complete when deleting many objects*:
  <https://www.dell.com/support/kbdoc/en-in/000201703/ecs-multi-object-delete-fails-to-complete-when-deleting-many-objects>.
  The fetch was refused with HTTP 403. Taken as the reclaim draft quoted it on
  2026-11-05: multi-object delete "is handled serially on versions prior to ECS
  3.8", and "Reducing the count to a lower value may allow for the request to
  complete (for example 200 objects)". (§8)

In this repository: the v0.3 plan and its two addenda, and the review account of
2026-11-06, as the session gave them; the reclaim draft on `draft/reclaim-adr`;
ADRs 0001, 0011, 0013, 0018, 0019, 0028, 0031, 0039, 0040, 0042, 0043, 0045,
0046, 0048 and 0060; `docs/DESIGN.md`; `internal/vfs/vfs.go`; and
`internal/blobfs/fs.go`'s `ReadDir`, at `f2da73b`.
