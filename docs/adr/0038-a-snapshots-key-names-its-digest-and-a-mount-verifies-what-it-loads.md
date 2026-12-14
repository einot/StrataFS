# 0038. A snapshot's key names its digest, and a mount verifies what it loads

**Status:** Accepted
**Date:** 2026-12-08
**Revised:** 2026-12-08 — after the tests (`bb520a4`) and coder's commit
(`7e1f2b9`). The owner confirmed, on 2026-12-08, the reading of "once" this
ADR had adopted from the session and that snapshot verification has no
override before #30's repair; Context item 2 and Assumptions 1 and 9 say so.
§11's trace pass is made (*The pass, made against `7e1f2b9`*): every row
stands, nine gain this ADR in `decided`, and `FS.loadOrInit` gains a `Mutate`
row for §4's dirty mark, so its `TLA+:` line, which §11 said would stay as
it was, is to name `Mutate` as well. §5 says where the code takes the digest.
§12's foreign root pointer is rewritten to match `uc43WriteForeignRoot`, which
must set the snapshot's own epoch too; V2 gains the two cases whose named key
holds no object, V6 the directory's `"cv":"0ff"`, and the doctoring recipe
names `dg24Rekey`. §14 records that the architect applied the README edits,
and gives the `CHANGES` lines as confirmed. The Consequences bullet on the
foreign root pointer is corrected. No decision of §1 to §10 moved.
**Revised:** 2026-12-09 — cross-reference only, for ADR 0040, which decides
#30 and #150 for chunks: a write repairs a chunk whose fetch failed
verification on the same mount. It does not decide repair of a snapshot that
fails its check, which §8 and Assumption 9 give to #30; that stays open
(ADR 0040, Assumption 1). §8 gains a sentence saying so. Nothing else
changed.
**Revised:** 2026-12-11 — cross-reference only, for ADR 0041 (Proposed),
which decides what §9 leaves to #7: setting `"cv"` on an EXCLUSIVE create,
comparing it on a retransmission, clearing it, and not committing the create
before its reply. §9 gains a sentence saying so. The field, its encoding and
the decode checks are as §1 and §9 decided them; nothing else changed.
**Revised:** 2026-12-12 — cross-reference only, for ADR 0045, which records the
compatibility promise that *Context*, decision 3, and *Consequences* anticipate.
The last bullet of *Consequences* now says what it is.
**Revised:** 2026-12-14 — cross-reference only, for ADR 0051, which adds
checks to `decodeSnapshot` for both formats, and a limit to the read of the
root pointer. §3 and §4 each gain a sentence saying so. Every bucket that a
released build wrote still loads, with one exception that ADR 0051 §3 names.
**Issue:** #31 (and the on-disk half of #7)

## Context

Every line number here is from `218e89c`, the commit this ADR's branch was
cut from. Code is cited by symbol, in `internal/blobfs/commit.go` unless it
says otherwise.

**What happens now.** `loadOrInit` (`:26-98`) reads the root pointer with
`GetWithETag(ctx, rootKey)` (`:42`), unmarshals it, refuses any `Version`
other than `snapshotVersion`, which is 1 (`:57-59`; `inode.go:146`), then
reads the snapshot the pointer names with `Get(ctx, rp.Snapshot)` (`:69`) and
decodes it (`:73`). Neither object is checked against anything. A corrupt
snapshot either fails to decode, and `New` fails, or decodes into a namespace
that is structurally valid and silently wrong: files naming the wrong chunks,
wrong sizes, wrong owners, entries missing. The fsid the mount serves comes
from the root pointer alone (`:88`).

`seal` names each snapshot
`snapshotPrefix + fmt.Sprintf("%020d-%s.json.gz", epoch, hex(nonce))`
(`:378-380`), with six random bytes as the nonce. The epoch gives the order
`prunable` relies on (ADR 0019 §2), and the nonce keeps two writers racing at
one epoch from overwriting each other's snapshot (ADR 0013 Assumption 6). The
key says nothing about the bytes under it. `rootKey` is overwritten by every
commit's compare-and-swap, so it cannot be content-addressed at all.

Two readers besides `loadOrInit` decode the root pointer and judge its
version: `classifyRoot` (`:684-725`), whose rule 4 takes a body whose
`Version` is not `snapshotVersion` as one it does not understand
(`:704`; ADR 0022 §3), and the reclaim of a commit refused with
`store.ErrUnsupported` (`:497-509`; ADR 0021 §2, Assumption 26), which
deletes the attempt's snapshot only after a read that positively shows a root
pointer of `snapshotVersion` naming another key.

Chunks have had end-to-end checking since #3 (`loadChunk` in
`internal/blobfs/fs.go:1351-1362`), for free, because a chunk's key is the
SHA-256 of its bytes. `docs/DESIGN.md` §3, *Keys, integrity and the cache*,
already says of the redesign that "fetching verifies … This applies to data
and metadata alike". The redesign (#15) is not in v0.1.

**#7.** NFSv3 `CREATE` in `EXCLUSIVE` mode carries an eight-byte verifier
(`createverf3`, `NFS3_CREATEVERFSIZE` 8). RFC 1813 §3.3.8 has the server
store it "in stable storage", compare it with a retransmitted create's, treat
a match as success and a mismatch as `NFS3ERR_EXIST`, and lets the server
overload file metadata to hold it until the client's `SETATTR` (*Sources*).
`internal/nfs` discards it today. #7 puts it on the inode, which is the
snapshot's format.

**The owner's decisions**, of 2026-12-06, approving the v0.1.0 release plan,
as the session gave them. Nothing in this ADR claims any approval beyond
them and the owner's confirmation of 2026-12-08 that item 2 records.

1. #31 is fixed in v0.1, not accepted as a limitation.
2. In the owner's words, #31 "accepts a missing digest once with a warning,
   format bumped at most once together with #7". The session's reading,
   which this ADR adopts (Assumption 1): a root pointer written by an older
   build carries no snapshot digest; it is accepted on mount with a logged
   warning, and the next commit writes the digest; after that a missing
   digest is an error; and the on-disk format changes at most once for v0.1,
   covering both #31 and #7. The owner confirmed that reading on
   2026-12-08, as the session reported it: a format-1 root pointer is
   accepted, with a warning, on every load, and is not refused after an
   upgrade; and snapshot verification has no override before #30's repair
   (Assumptions 1 and 9). The reading is therefore the owner's, no longer
   only the session's.
3. Breaking changes are allowed until the first release, since there are no
   clients yet; `CHANGES` still marks them `BREAKING:`. After v0.1 the
   on-disk format and the flags get a compatibility promise, so this format
   is one the project must be able to live with.
4. Track C's order: #31, then #79 with #80, then #30 with #150, then #7. #30
   repairs after a failed verification, and corruption that is never read is
   documented.

## Decision

### 1. Format version 2

`snapshotVersion` becomes 2. A build of this ADR writes only format 2, and
reads format 1 only as §4 says. Format 2 differs from format 1 in three
places and nowhere else.

**The snapshot key.** A format-2 snapshot key is, with nothing before or
after:

```
snapshots/<epoch>-<nonce>-<digest>.json.gz
```

- `<epoch>`: the commit's epoch as exactly twenty decimal digits,
  zero-padded, as in format 1;
- `<nonce>`: six bytes from `crypto/rand` as exactly twelve lowercase
  hexadecimal digits, as in format 1;
- `<digest>`: the SHA-256 of the snapshot object's stored bytes, the gzip
  stream exactly as `Put`, as exactly sixty-four lowercase hexadecimal
  digits.

So the key is 116 bytes long, and string order is still epoch order, then
nonce order: the digest follows both, and every field has a fixed width. A
key of format 1 is `snapshots/<epoch>-<nonce>.json.gz`.

**The root pointer** keeps its fields and their JSON names:
`{"version":2,"epoch":E,"snapshot":K,"fsid":F,"written":W,"writer":"…"}`,
where `K` is a format-2 key whose epoch is `E`. No field is added: the digest
travels in the key.

**The snapshot body** is gzipped JSON, as in format 1, with `"version":2`
and one field added, `"fsid"`, the filesystem id, a JSON integer, equal to
the root pointer's `fsid`. In Go, `snapshot` gains
``FSID uint64 `json:"fsid"` ``.

**The inode** gains one optional field for #7, `"cv"`: the EXCLUSIVE create
verifier, as exactly sixteen lowercase hexadecimal digits, the eight bytes in
wire order. An inode without one omits the field. Only a regular file
(`"t":1`) may carry one. The all-zero verifier is
`"cv":"0000000000000000"`, which is present and distinct from absent. In Go,
`inode` gains ``CreateVerf string `json:"cv,omitempty"` ``, holding the
sixteen digits or `""` (§9).

A worked example. A format-2 root pointer:

```json
{"version":2,"epoch":7,"snapshot":"snapshots/00000000000000000007-0123456789ab-e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855.json.gz","fsid":12345,"written":1700000000000000000,"writer":"host/42"}
```

names an object whose bytes hash to `e3b0c442…b855` and whose decoded body
holds `"version":2`, `"epoch":7` and `"fsid":12345`. (That particular digest
is the SHA-256 of zero bytes, so no real snapshot has it; it is used here and
in §12's key table only because it is well known.)

### 2. What protects the root pointer

**Nothing in the bucket can vouch for the root pointer itself.** It is the
one mutable object, and S3 offers no write of two objects as one: any second
object vouching for it would have to change atomically with it, and would
itself need vouching. A checksum inside the root pointer over its own other
fields would need a canonical encoding of them, and would catch only damage
that the checks below already catch for every field the mount acts on.

**What is accepted instead: the root pointer is checked against what it
names.** Each field is either verified through the snapshot, which the digest
in the key authenticates, or used for nothing but a log record:

| Field | How a damaged value is caught |
|---|---|
| `snapshot` | A changed key names no object, and the read fails; or it names an object that does not hash to the digest in it (E1). A format-2 root pointer naming a key without a digest is refused (E2). |
| `version` | A value other than 1 or 2 is refused. `2` and `1` differ by one bit (`0x32`, `0x31`), so a format-1 root pointer naming a format-2 key is refused (E3): the version and the key's shape must agree. |
| `epoch` | Must equal the key's epoch and the snapshot's (E5). |
| `fsid` | Must equal the snapshot's (E6). |
| `written`, `writer` | Diagnostics only: no decision reads them. Unchecked. |

**The residual, accepted and documented.** A root pointer replaced whole by
an older, well-formed one that names a snapshot still in the bucket passes
every check: an operator's restore, a versioned bucket rolled back, a store
serving an old version. A running mount catches it at its next commit, whose
swap fails its condition and whose probe then diverges the mount (ADR 0022);
a fresh mount cannot. Nor can any unkeyed check stop a writer that has write
access to the bucket, which can write a consistent root pointer and snapshot
of its own choosing. The threat this ADR answers is accident: damage in the
store, a proxy or a cache, a truncated or substituted object, and this
project's own bugs (Assumption 2).

### 3. Loading a format-2 root pointer

`loadOrInit` keeps its reads and its order and adds checks between them. A
failing step returns the error given, and `New` returns it; no later step
runs, no `FS` field is adopted, no `adopting chunk size` or
`mounted existing filesystem` record is logged, and nothing is written to the
bucket, on a writable mount as on a read-only one.

1. `GetWithETag(ctx, rootKey)`. Not found, and any other error, as now.
2. Unmarshal: `parse root pointer: %w`, as now.
3. The version. 1 goes to §4. 2 continues here. Anything else:
   `bucket holds format version <v>; this build reads versions 1 and 2, and writes 2`.
4. The ETag: an empty one is refused as now (ADR 0020 §2).
5. The key's shape: `parseSnapshotKey(rp.Snapshot)` (§12) must succeed, or
   **E2**.
6. `Get(ctx, rp.Snapshot)`: `read snapshot <key>: %w`, as now.
7. The digest: the lowercase hex SHA-256 of the bytes returned must equal
   the key's digest, or **E1**. This is checked before the bytes are
   decompressed.
8. `decodeSnapshot`: `decode snapshot <key>: %w`, as now, with §9's checks
   of `"cv"` added to it.
9. In this order: the snapshot's `version` must be 2, or **E4**; the root
   pointer's epoch, the key's and the snapshot's must be equal, or **E5**;
   the root pointer's `fsid` and the snapshot's must be equal, or **E6**.
10. From here as now: the chunk size is adopted, the fields are set, the
    root inode is required, and `mounted existing filesystem` is logged. A
    format-2 load marks nothing dirty.

Since ADR 0051, step 1 refuses a root pointer above 64 KiB, and step 8 also
refuses a snapshot that decompresses to too much, or that holds a chunk
size, a chunk reference or an entry's name that no build could write. These
errors wrap `ErrNamespaceIntegrity` no more than step 8's others do.

**The errors.** `ErrNamespaceIntegrity` is a new exported sentinel of
package `blobfs`:

```go
// ErrNamespaceIntegrity is wrapped by every error with which New refuses a
// namespace that fails ADR 0038's checks: a snapshot that does not hash to
// its key, or a root pointer that disagrees with the key's shape or with the
// snapshot it names.
var ErrNamespaceIntegrity = errors.New("blobfs: the namespace failed its integrity check")
```

E1 to E6 wrap it with `%w`, and their texts are exact. `<key>` is
`rp.Snapshot`; `<n>` is the number of bytes `Get` returned; `<got>` their
SHA-256 in lowercase hex; `<want>` the key's digest; numbers are decimal.
`%q` is Go's quoting, used where the key may not be well formed.

| | Error text, before `: blobfs: the namespace failed its integrity check` |
|---|---|
| E1 | `snapshot <key> failed verification: the bucket returned <n> bytes hashing to <got>, and its key names <want>` |
| E2 | `root pointer of format version 2 names snapshot <%q of key>, which carries no digest` |
| E3 | `root pointer of format version 1 names snapshot <%q of key>, which has format 2's shape` |
| E4 | `snapshot <key> holds format version <v>, but the root pointer naming it is format version 2` |
| E5 | `snapshot <key> does not match the root pointer: epoch <rp.Epoch> in the root pointer, <key epoch> in the key, <snap.Epoch> in the snapshot` |
| E6 | `snapshot <key> does not match the root pointer: fsid <rp.FSID> in the root pointer, <snap.FSID> in the snapshot` |

E3 is reached from §4, not from here; it is listed with the others because it
is one of them. Nothing else wraps the sentinel: not the version error of
step 3, which may be a newer build's bucket; not a failed read, whose
`store.ErrNotFound` already names a missing object; not a decode failure,
§9's included, since bytes that verified are the bytes their writer wrote,
and a body that will not decode is that writer's bug.

### 4. Loading a format-1 root pointer: accepted once, with a warning

A format-1 root pointer is the "missing digest" of the owner's decision.
`loadOrInit` takes it through today's steps unchanged (steps 1, 2 and 4, then
the `Get`, the decode, the chunk size, the fields and the root-inode check)
with two additions:

- **Before the `Get`**, the key's shape: if `parseSnapshotKey(rp.Snapshot)`
  succeeds, the load is refused with **E3**. No build writes a format-1 root
  pointer naming a format-2 key, and a one-bit flip of a format-2 root
  pointer's version would otherwise skip the digest.
- **After the root-inode check succeeds**, before `mounted existing
  filesystem`, exactly one record is logged at `Warn`:
  - message: `root pointer is format version 1: its snapshot carries no digest and was loaded unverified`
  - attributes, in this order: `snapshot`, the key, a string; `epoch`, the
    snapshot's epoch, a `uint64`; `upgrade`, a string, which on a writable
    mount is `the next commit writes format version 2` and on a read-only
    mount is `none: a read-only mount writes nothing`.

  Then, on a writable mount only, the namespace is marked dirty as
  `markDirty` marks it, holding `FS.mu` for writing as `markDirty` asks, so
  that the mount's next commit, by `Sync`, by the committer's tick or by
  `Close`'s final commit, writes format 2 though nothing else changed. That
  commit is the upgrade: a snapshot at the next epoch under a format-2 key,
  and a format-2 root pointer naming it, swapped in by the ordinary
  compare-and-swap. Its failure is any commit's failure; the namespace stays
  dirty and the next commit tries again.

Nothing else is checked on a format-1 load: not the epochs, not the fsid,
which a format-1 snapshot does not carry, and not the snapshot's own
`version`. That is the gap the owner accepted once. The decode itself checks
more since ADR 0051 §3 and §4, in both formats.

After the upgrade the bucket's root pointer is format 2, which every later
load takes through §3, so a missing digest is then an error (E2). A
read-only mount writes nothing (ADR 0011), so a format-1 bucket that only
read-only mounts open stays format 1 and warns on each of them. An earlier
build reads format 1 only (`:57-59` at `218e89c`), so once a bucket is
upgraded, an earlier build refuses to mount it, naming both versions.

### 5. Writing

`seal` writes format 2, and `initEmpty`, which commits through `seal`, writes
a new filesystem as format 2:

- the snapshot body carries `"version":2` and `"fsid"`, the mount's fsid;
- the key is §1's, built from the encoded body. The digest may be computed
  in `seal`'s hold of `FS.mu` or after `seal` releases it, provided the key
  is fixed before the snapshot's `Put` and `sealedCommit.key` and
  `sealedCommit.rpBody` carry it. At `7e1f2b9` it is computed in the hold,
  beside the gzip of the same bytes, which costs more, so the key and the
  root pointer are built in the hold as they were in format 1;
- the root pointer carries `"version":2` and that key.

Nothing about the commit's order, its locks, the swap or the prune pass
changes; §6 changes only which root pointers the probe and the reclaim
understand. A legacy-loaded mount's `FS.rootSnapshot` is a
format-1 key until its first commit succeeds, and `prunable` compares keys as
strings, so the format-1 keys below the first format-2 commit are pruned as
any superseded key is (ADR 0019 §2).

### 6. The probe and the reclaim read versions 1 and 2

Both readers of a root pointer outside `loadOrInit` take a body of version 1
or 2 as one this build understands, where they took only `snapshotVersion`:

- `classifyRoot`'s rule 4 (ADR 0022 §3) returns `probeFailed` for a body
  whose `Version` is neither 1 nor 2, or whose `Snapshot` is empty. Rules 5 to
  7 are unchanged: they compare keys, and check no key's shape, since a key
  that differs from both of the mount's keys shows another writer whatever
  its shape.
- The reclaim's guard (ADR 0021 §2, steps 2 to 4; Assumption 26) counts a
  body as understood when its `Version` is 1 or 2 and its `Snapshot` is
  non-empty.

Both are needed, not merely allowed. A mount that loaded a format-1 root
pointer descends from a format-1 key until its first commit lands. If that
commit's swap is refused or its reply lost, the probe reads the root pointer
it descends from, a format-1 one; under the old rule 4 the probe could never
answer `probeUnchanged`, and the mount could never commit again. Likewise, if
the store answers that swap 501 without the opt-in, the reclaim's read shows
the format-1 root pointer naming another key, and the orphan must be
deleted.

An earlier build running beside this one on an upgraded bucket, which is two
writers and already unsupported, reads a format-2 root pointer in its probe as
one it does not understand, stays in doubt and commits nothing until it is
restarted, when its load refuses the bucket by version (Assumption 13).

### 7. `-check` and `-read-only`

- **`-check` is unchanged.** It probes the endpoint, writing and deleting
  only under `strata-check/<nanoseconds>/` (`runCheck`, in
  `cmd/strata/check.go`), and never reads `root` or `snapshots/`. It says
  nothing about a bucket's format, and it is still refused with `-read-only`
  (ADR 0036 §2).
- **`-read-only`** loads as §3 and §4 say. A format-2 bucket that fails a
  check is refused exactly as on a writable mount, with the same error and
  nothing written. A format-1 bucket is mounted, with the `Warn` record whose
  `upgrade` is `none: a read-only mount writes nothing`, and is not marked
  dirty, so its `Sync` and its `Close` write nothing.
- **`-verify-chunks=false`** governs chunks only. Snapshot verification has
  no switch (Assumption 9).

### 8. What #30 gets

A failed check is a refusal of `New` with an error for which
`errors.Is(err, blobfs.ErrNamespaceIntegrity)` holds, before any field is
adopted or any byte written. That is the failure #30 acts on. And since every
format-2 snapshot key carries its own digest, every snapshot the prune window
retains (`-snapshot-retention`, default 10) can be verified on its own, with
no root pointer to vouch for it, so a repair can pick the newest retained
snapshot that verifies. A format-1 key cannot be verified, so a bucket's
retained format-1 snapshots are as unverifiable to #30 as they are to a
mount. ADR 0040 decided #30 for chunks only, and left repair of a snapshot
open.

### 9. #7's field is defined now, so #7 adds no format version

Format 2 is complete with this ADR: #7 adds behaviour and no format version,
which is how "bumped at most once together with #7" is met (Assumption 12).
What is decided here:

- the field, its JSON name `cv`, its encoding, the Go field
  `inode.CreateVerf string`, and that only a regular file may carry it (§1);
- `decodeSnapshot` refuses a snapshot in which any inode's `CreateVerf` is
  neither `""` nor exactly sixteen characters each in `0`-`9` or `a`-`f`, with
  `inode <id> has create verifier <%q of value>, which is not 16 lowercase hex digits`;
  and one in which an inode whose `t` is not 1 has a non-empty `CreateVerf`,
  with `inode <id> is not a regular file but has a create verifier`. Both are
  returned through step 8's `decode snapshot <key>: %w` and wrap nothing.
  An inode that breaks both is named by the first. When more than one inode
  breaks a rule, which one is named is not pinned;
- every build of format 2 carries the field through a load and a commit
  unchanged, since `inode` is copied whole.

What is #7's: setting the field on an EXCLUSIVE create, comparing it on a
retransmission, clearing it on the first `SETATTR`, and whether the create is
committed before its reply (RFC 1813 asks for stable storage). ADR 0041
decides them.

### 10. The state and policy rules

- **The state rule** does not reach. The format a bucket holds moves from 1
  to 2 by any commit of this build, and from 2 to nothing else; the mount
  keeps no field for it. `loadOrInit` reads the version once, decides, logs,
  and on a writable format-1 load sets `FS.dirty`, which `exemptions.md` E13
  already exempts. Nothing reads afterwards whether the load was format 1, so
  "accepted once, unverified" is a decision taken at load, not a named state
  with a next step. Nothing is exempted.
- **The policy rule** does not reach. Every check here judges the bucket's
  bytes, and "a step the server takes on a store's answer … comes from no
  caller" (ADR 0018 §2), as `classifyRoot` and `fallbackAllowed` are not
  policies (ADR 0022 §6, ADR 0021 §5). Nothing is exempted, and no row is
  added to `exemptions.md`.

### 11. TLA+ and the trace

**The module does not model the checks, and needs no new action, member or
configuration.** `CommitProtocol`'s bucket returns every object as it was
written, so no check of §3 can fail in it; one that failed would only make
`New` fail, which `GetSnapshot`'s existing `"Failed"` branch already stands
for, and which the module's *Leaves out* list already gives as the effect of
a failed read at load. The module has no format version (*Leaves out*: "The
root pointer's parse and version checks"), and keys stay `[epoch, nonce]`
records, since the digest is a function of the body and changes neither
uniqueness nor order. A writable format-1 load's dirty mark is a `Mutate`
step taken right after `GetSnapshot`, which the module already allows. §6's
rule 4 change only removes cases from what the `ProbeFailed` fault stands
for. So TLC's outcome cannot differ.

**The traced functions this changes**, by line of `docs/tla/trace.tsv` at
`218e89c`, its header being line 1: `FS.loadOrInit` (rows 3, 6, 7, 9), `decodeSnapshot` (row 10),
`FS.seal` (row 27), `FS.commitSealed` (rows 28, 31, 35, 38, 42, 46, 47, 52,
61, 70, 79, 85, 89, 92, since its reclaim changes), and `classifyRoot` (rows
55, 63, 72, 81). `FS.initEmpty`, `FS.resolveRoot`, `New` and `prunable`
should not change. The `TLA+:` lines of these functions stay as they are,
but for `FS.loadOrInit`'s, which the pass below found must name `Mutate`
as well.

**The pass, after coder's commit.** The architect reads those rows against
that commit and moves the `Checked against` statements in
`docs/tla/CommitProtocol.tla`'s header, `docs/tla/README.md` and
`docs/vocabulary.md` V3. Predicted, to be confirmed or refuted by the
reading: every row stands, its `decided` column gaining `ADR 0038 section 3`
(the loading rows), `section 5` (row 27) or `section 6` (the `classifyRoot`
rows and row 85); `parseSnapshotKey` performs no action and gets no row; and
whether `FS.loadOrInit` gains a `Mutate` row for §4's dirty mark is decided
by that reading. The pass also makes three comment-only edits, with a
`Revised:` line in the module: *Leaves out* names §3's checks beside "the
root pointer's parse and version checks", and names §4's dirty mark as a
`Mutate` after `GetSnapshot`; and V3's `Keys` row names the format-2 key with
its digest, saying the record `[epoch, nonce]` still identifies a key. The
PR then needs `bash scripts/tla.sh full`, as the merge bar asks of any PR
that changes `docs/tla/`.

**The pass, made against `7e1f2b9`.** By reading `internal/blobfs/commit.go`
and `internal/blobfs/inode.go` at that commit, with no shell. The session
reported that the commit changes those two files, that no traced function
was renamed and no `TLA+:` line changed, and that the merge bar passed
there; that no traced function other than the five below changed is the
session's report, not a diff the architect read. What the reading found:

- **`FS.loadOrInit`.** Row 3 (`GetRoot`) stands; the version check of §3
  step 3 and the key-shape checks of step 5 and of §4 are part of the root
  pointer's parse, which the action covers, so `decided` gains
  `ADR 0038 section 3; ADR 0038 section 4`. Rows 6 (`RefuseEmpty`) and 7
  (`InitEmpty`) stand unchanged: the not-found branch is as it was, and
  `initEmpty` writes format 2 only through `seal`, which row 27 carries.
  Row 9 (`GetSnapshot`) stands; the digest, the checks of step 9 and §4's
  record join it, so `decided` gains the same two sections. Every check
  runs before any field is set, and no lock is taken, so the `locks` fields
  stand.
- **The dirty mark gets a row.** On a writable format-1 load,
  `loadOrInit` takes `FS.mu` for writing and calls `markDirty`, which sets
  `FS.dirty` and advances `FS.changes`: exactly the step `Mutate` stands
  for, at `"Ready"` with the namespace clean and the mode `"Writable"`,
  where the module enables it. `trace.tsv` gives a row to every other
  function that takes the hold of `FS.mu` in which a `Mutate` calls
  `markDirty` (`allocInode` calls it inside `createEntry`'s hold, and
  `flushOpen`'s call is folded into `Flush`), and the table is
  authoritative for actions, so `FS.loadOrInit` gains a `Mutate` row,
  placed after row 18, the last of the others: locks `FS.mu (write), which it takes
  around markDirty on a writable mount's load of a format-1 root pointer;
  New runs it before the FS is shared`, decided `ADR 0038 section 4`. The
  convention that a Go function performing an action names it on its
  `TLA+:` line (`docs/tla/README.md`, *Reading a module*) then asks that
  `loadOrInit`'s line read
  `// TLA+: docs/tla/CommitProtocol.tla GetRoot, RefuseEmpty, InitEmpty, GetSnapshot, Mutate`.
  That is a one-word edit of a Go comment, coder's to make; the tripwire
  checks only that the symbol exists, so nothing fails meanwhile.
- **`decodeSnapshot`.** Row 10 stands; `decided` was `-` and becomes
  `ADR 0038 section 9`, the `cv` checks. It takes no lock.
- **`FS.seal`.** Row 27 stands. The digest is taken in the same hold of
  `FS.mu` as the encode (§5), so `locks` now reads `FS.mu (write), which it
  takes for the encode and the key's digest and releases before any store
  call; …`, and `decided` gains `ADR 0038 section 5`.
- **`FS.commitSealed`.** Its fourteen rows stand. Only the reclaim's guard
  changed, from `snapshotVersion` to `readsVersion`, so row 85
  (`SwapUnsupported`) gains `ADR 0038 section 6`; the Put, the swap, the
  fallback, the holds and the probe's calls are as they were.
- **`classifyRoot`.** Its four rows stand; rule 4 reads versions 1 and 2
  through `readsVersion`, so each gains `ADR 0038 section 6`. It takes no
  lock and makes no store call.
- **`parseSnapshotKey`, `readsVersion`, `isLowerHex` and
  `ErrNamespaceIntegrity`** perform no action and get no row.

Row numbers here are those at `218e89c`, as above; the new row moves every
later one down by one. So, against the prediction above: rows 6 and 7 do
not gain this ADR, row 10 gains section 9 rather than section 3, and row
27's `locks` changes. The
module changed in comments only, with a `Revised:` line: the one on `Keys`,
*Leaves out*, and `Mutate`'s list of Go symbols. The statements of the
commit CommitProtocol is checked against, in the module's header,
`docs/tla/README.md` and `docs/vocabulary.md` V3, now name `7e1f2b9` for the
twenty-five rows that name the five functions, the new row included, and
keep `3141264`, `eaad27e` and `4bc9378` for the rest. No action, variable,
property, configuration or row of `docs/tla/manifest.tsv` changes, so TLC's
outcome cannot differ; the session runs `bash scripts/tla.sh full` on the PR
all the same. If coder's commit for the `TLA+:` line changes anything in
`internal/blobfs/commit.go` beyond that line, this paragraph's premise has
failed, and the architect is re-dispatched to read the rows again against
that commit.

### 12. The test surface

A test in package `blobfs` may rely on the following, and on nothing else of
this ADR's that is unexported.

**`parseSnapshotKey`**, in `internal/blobfs/commit.go`:

```go
// parseSnapshotKey reports whether key is a snapshot key of format version 2
// (ADR 0038 §1): snapshotPrefix, the epoch as exactly twenty decimal digits,
// "-", the nonce as exactly twelve lowercase hexadecimal digits, "-", the
// SHA-256 of the snapshot's stored bytes as exactly sixty-four lowercase
// hexadecimal digits, and ".json.gz", with nothing before or after. For such
// a key it returns the epoch, the digest and true; for any other, 0, "" and
// false. An epoch that does not fit a uint64 is not such a key. It takes no
// lock and makes no store call.
func parseSnapshotKey(key string) (epoch uint64, digest string, ok bool)
```

With `D` = `e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855`,
and every row from *D in upper case* on, `""` aside, being the first row with
the one change it names:

| Key | Result |
|---|---|
| `snapshots/00000000000000000007-0123456789ab-` + D + `.json.gz` | `7, D, true` |
| `snapshots/00000000000000000000-000000000000-` + D + `.json.gz` | `0, D, true` |
| `snapshots/18446744073709551615-0123456789ab-` + D + `.json.gz` | `18446744073709551615, D, true` |
| `snapshots/18446744073709551616-0123456789ab-` + D + `.json.gz` | `0, "", false` |
| `snapshots/00000000000000000007-0123456789ab.json.gz` (format 1) | `0, "", false` |
| D in upper case | `0, "", false` |
| D with its last digit removed | `0, "", false` |
| D with one digit appended | `0, "", false` |
| nonce `0123456789AB` | `0, "", false` |
| nonce `0123456789a` (eleven digits) | `0, "", false` |
| epoch `0000000000000000007` (nineteen digits) | `0, "", false` |
| epoch `+0000000000000000007` | `0, "", false` |
| prefix `snapshot/` | `0, "", false` |
| suffix `.json` | `0, "", false` |
| the first row with `x` appended | `0, "", false` |
| the first row with `x` prepended | `0, "", false` |
| `""` | `0, "", false` |

**`New`, on buckets a test builds.** A test may build a bucket with
`store.NewLocal` and `Put` the objects itself, gzipping a JSON body with
`compress/gzip` and hashing with `crypto/sha256`. Every expectation in E1 to
E6 and §4 is then exact. In particular:

- **V1. Round trip.** `New` over an empty bucket, a file created, `Sync`:
  the root pointer decodes with `Version` 2; `parseSnapshotKey` of its
  `Snapshot` succeeds with the root pointer's epoch; the SHA-256 of the
  object at that key is the key's digest; the object gunzips to JSON with
  `"version":2`, the same `"epoch"`, and `"fsid"` equal to the root pointer's.
  A second `New` over the bucket succeeds, sees the file, logs no record at
  `Warn` whose message is §4's, and its `Sync` with no change writes nothing.
- **V2. Damage.** For each of: every bit of the snapshot object flipped; the
  object cut to its first half; the root pointer's `snapshot` rewritten to a
  format-1 key with the same bytes `Put` under it; its `version` set to 1;
  its `epoch` set one higher; its `fsid` set one higher; a snapshot re-encoded
  with `"version":1` under a fresh format-2 key with its own correct digest,
  the root pointer renamed to it; a snapshot re-encoded with its `"epoch"`
  five higher under a key at the original epoch with its own correct digest;
  and a root pointer whose `version` is 3: `New`, writable and read-only,
  returns the error §3 gives (E1, E1, E2, E3, E5, E6, E4, E5 and the version
  error), with `errors.Is(err, ErrNamespaceIntegrity)` true for the first
  eight and false for the ninth, no record `mounted existing filesystem` or
  `adopting chunk size from existing filesystem` is logged, and every object
  in the bucket, key and bytes, is as it was before `New`. Two more cases
  repeat the third and the fourth with no object under the key the root
  pointer names, and give E2 and E3 all the same, which shows the key's
  shape checked before the snapshot's `Get` (§3 step 5, §4).
- **V3. A format-1 bucket.** See §13's fixture. A writable `New` succeeds,
  logs §4's record once with `upgrade` `the next commit writes format version 2`,
  and serves the namespace; `Sync` with no change makes a commit after which
  the root pointer is format 2 at the next epoch with `fsid` unchanged, the
  snapshot is format 2 with that `fsid`, and a second `New` logs no such
  record. `Close` with no `Sync` upgrades the bucket the same way. A
  read-only `New` succeeds, logs the record once with `upgrade`
  `none: a read-only mount writes nothing`, and after its `Sync` and `Close`
  every object is as it was.
- **V4. A format-1 mount that must probe.** Over a store that fails the first
  `PutIfMatch` with an error that is not typed and does not apply it, a
  writable `New` of §13's fixture, then `Sync`, returns an error; a second
  `Sync` succeeds and the root pointer is then format 2. Over a store that
  answers every `PutIfMatch` with `store.ErrUnsupported`, with
  `Config.AllowUnconditionalRoot` false, `Sync` returns an error whose text
  contains `does not support conditional writes`, and the keys under
  `snapshots/` are afterwards exactly the fixture's one key.
- **V5. `classifyRoot` reads version 1.** With the signature ADR 0022 §3
  pins, a body of version 1 naming the attempt with an ETag gives
  `probeOurs`, one naming `rootSnapshot` with an ETag gives `probeUnchanged`,
  one naming a third key gives `probeTheirs`; a version-3 body naming the
  attempt gives `probeFailed`. Version-2 bodies are as ADR 0022 §8 already
  tests them.
- **V6. `cv`.** A format-2 bucket whose snapshot gives inode 2, a regular
  file, `"cv":"00000000000000ff"`: `New` succeeds; after a `Mkdir` and a
  `Sync`, the new snapshot's inode 2 still has `"cv":"00000000000000ff"` and
  inode 1 has no `cv` key. With `"cv":"0000000000000000"` the same holds, the
  zero verifier kept. With `"cv":"00000000000000FF"`, `"cv":"0ff"`,
  `"cv":"00000000000000ff0"` or `"cv":"zzzzzzzzzzzzzzzz"` on inode 2, or
  `"cv":"00000000000000ff"` on inode 1, the directory, `New` fails with
  `decode snapshot <key>: ` followed by §9's text, the error does not wrap
  `ErrNamespaceIntegrity`, and nothing is written. With `"cv":"0ff"` on
  inode 1, which breaks both of §9's rules, the text is the first rule's,
  the verifier's shape.

**The doctoring recipe.** ADR 0024 §7 makes a snapshot no operation can
make by re-encoding the one the root pointer names and putting the bytes back
under the same key, and ADR 0029 §9 applies the same recipe to sizes. Those
bytes no longer hash to the key's digest, so `New` would refuse the bucket
with E1. From this ADR the recipe's last step is instead: compute the SHA-256
of the re-encoded bytes; `Put` them under the key that has the old key's
epoch and nonce and the new digest; decode the root pointer, set its
`Snapshot` to that key, leave every other field as it is, marshal it and
`Put` it at `rootKey`; and `Delete` the old key. The first mount must already
have been dropped, as both recipes require. The helpers that apply the recipe
are `dg24Doctor` in `internal/blobfs/dangling_entry_test.go` and `nrDoctor` in
`internal/blobfs/symlink_handle_test.go`, which share its last step,
`dg24Rekey`, in the first of those files.

**The foreign root pointer** of ADR 0022 §8 stands for another writer: a
root pointer naming a key at the mount's epoch plus one. While it is only
read by a running mount's probe, which compares keys, it needs neither a
digest nor a snapshot of its own epoch, and `rk5WriteForeignRoot`, in
`internal/blobfs/root_knowledge_test.go`, still writes one with neither: it
copies the named snapshot's bytes, unchanged, under
`snapshots/<epoch>-ffffffffffff.json.gz`. A test that mounts afresh after
writing one, as K7's second case in `internal/blobfs/close_test.go` does,
must write a root pointer that passes §3. A format-2 key is not enough: the
key's epoch and the root pointer's are the new epoch, while a copied
snapshot's own `epoch` is the old one, so E5 would refuse the mount.
`uc43WriteForeignRoot`, in `internal/blobfs/unlocked_commit_test.go`, which
K7 and the other tests that stand for another writer through it use, is
written so: it reads the root pointer and the snapshot it names, re-encodes
the snapshot with its `"epoch"` set to the new epoch and every other field
as it was, gzips it, puts it under
`snapshots/<epoch>-ffffffffffff-<sha256>.json.gz`, where `<epoch>` is the new
epoch and `<sha256>` the SHA-256 of the gzipped bytes, and puts at
`rootKey` the root pointer with `Epoch` the new epoch, `Snapshot` that key
and `Writer` the foreign writer's, every other field as it was. It deletes
nothing, so the snapshot the old root pointer named stays.

### 13. The format-1 fixture

The bucket an earlier build would have left after three commits, with one
empty file, `hello.txt`. The root pointer, exactly these bytes at `root`:

```json
{"version":1,"epoch":3,"snapshot":"snapshots/00000000000000000003-0123456789ab.json.gz","fsid":12345,"written":1700000000000000000,"writer":"legacy-host/1"}
```

and at `snapshots/00000000000000000003-0123456789ab.json.gz`, the gzip of
exactly these bytes:

```json
{"version":1,"epoch":3,"next_ino":3,"chunk_size":4096,"inodes":{"1":{"id":1,"gen":1,"t":2,"m":493,"u":501,"g":20,"n":2,"sz":0,"at":1700000000000000000,"mt":1700000000000000000,"ct":1700000000000000000,"e":{"hello.txt":2}},"2":{"id":2,"gen":1,"t":1,"m":420,"u":501,"g":20,"n":1,"sz":0,"at":1700000000000000000,"mt":1700000000000000000,"ct":1700000000000000000,"p":1}},"created":1700000000000000000}
```

A format-2 fixture is the same body with `"version":2` and `"fsid":12345`
added, gzipped, put under
`snapshots/00000000000000000003-0123456789ab-<its SHA-256>.json.gz`, and a
root pointer with `"version":2` naming that key.

### 14. Documents

**`README.md`** (applied verbatim by the architect with §11's pass, since
`README.md` is outside coder's write scope; this ADR first said coder would
apply them):

- In *The idea*'s table, the row for snapshots becomes this line:

  ```
  | `snapshots/<epoch>-<nonce>-<sha256>.json.gz` | a complete namespace image, named by the SHA-256 of its bytes | never |
  ```

- In *How a commit works*, after the paragraph that ends "never a
  half-written mixture.", a new paragraph:

  > A snapshot's key ends in the SHA-256 of its bytes, so the root pointer
  > names the namespace by its content as well as by its epoch. A mount hashes
  > the snapshot it loads and refuses one that does not match its key, or
  > whose epoch or filesystem id disagrees with the root pointer's, and writes
  > nothing to the bucket when it does
  > ([ADR 0038](docs/adr/0038-a-snapshots-key-names-its-digest-and-a-mount-verifies-what-it-loads.md)).

- In *Honest limitations*, after the bullet **Single writer per bucket.**, a
  new bullet:

  > - **The root pointer is checked only against what it names.** Nothing in
  >   the bucket can vouch for the root pointer itself, so a mount checks it
  >   against the snapshot it names and refuses any disagreement; but a root
  >   pointer put back whole to an older commit whose snapshot is still in
  >   the bucket, by a restore or a store serving an old version, is mounted
  >   as it stands. A bucket last written by a build older than format
  >   version 2 is mounted with its snapshot unverified and a warning; a
  >   writable mount's first commit upgrades it, after which older builds
  >   refuse it, and a `-read-only` mount leaves it as it is. A snapshot that
  >   fails its check stops the mount, and nothing repairs it yet
  >   ([ADR 0038](docs/adr/0038-a-snapshots-key-names-its-digest-and-a-mount-verifies-what-it-loads.md)).

**`docs/DESIGN.md`** §16 gains this ADR's row. **`docs/adr/README.md`** gains
its index row. ADRs 0019, 0021 and 0022 gain `Revised` lines, cross-reference
only, for §1's key, §6's reclaim and §6's rule 4, and ADRs 0024 and 0029 for
§12's doctoring recipe. `internal/vfs` does not change.

**`CHANGES`**, newest first, for the session to write, confirmed against
`7e1f2b9` unchanged from the proposal: the key, the upgrade by a writable
mount's next commit and the refusal by earlier builds (§1, §4), the checks
and the refusal that writes nothing (§3), and the unverified, warned load of
format 1 that a read-only mount leaves as it is (§4, §7) are what the code
does. `"fsid"` in the snapshot and `"cv"` on the inode change nothing a user
sees yet:

```
BREAKING: The bucket format is now version 2, in which a snapshot's key ends in the SHA-256 of its bytes; a writable mount's first commit upgrades a version-1 bucket, and earlier builds refuse to mount it afterwards.
A mount verifies the snapshot it loads against the digest in its key and checks its epoch and filesystem id against the root pointer, refusing to mount and writing nothing on any mismatch.
A mount of a version-1 bucket loads its snapshot unverified and logs a warning; a read-only mount leaves the bucket at version 1.
```

## Assumptions

1. **The reading of "once".** A format-1 root pointer is accepted by every
   mount that loads it, with one warning per load; a writable mount upgrades
   the bucket at its next commit; a format-2 root pointer without a digest is
   refused. "Once" is read per bucket for writable mounts, which upgrade it,
   and per load for read-only ones, which cannot. And "bumped at most once"
   is read as one increment of `snapshotVersion`, 1 to 2, for v0.1. If the
   owner meant a process-wide "once" (the first load warns, later ones refuse
   until upgraded), §4 changes and nothing else does. *Confirmed by the
   owner on 2026-12-08:* a format-1 root pointer is accepted, with a
   warning, on every load, and is not refused after an upgrade. This is no
   longer a judgement call.
2. **The threat is accident, not an adversary.** Nothing here is keyed, and
   §2 says what that leaves.
3. **The digest is over the stored bytes**, the gzip stream as `Put`, so a
   check needs no canonical encoding and decompresses only verified bytes.
   SHA-256 in lowercase hex, matching chunk keys.
4. **The digest goes in the key, not in a root-pointer field**, so each
   retained snapshot is verifiable alone (§8). The nonce is kept, before the
   digest, so key uniqueness and order rest on what they rested on (ADR 0013
   Assumption 6; ADR 0019 §2; ADR 0022 §3).
5. **The epoch and fsid cross-checks, and `fsid` in the snapshot**, are
   chosen to cover every root-pointer field a mount acts on (§2's table).
   The fsid the mount serves was the root pointer's alone, so `fsid` is added
   to the snapshot to vouch for it.
6. **The version and the key's shape must agree** (E2, E3), because `'2'`
   and `'1'` differ by one bit and the digest must not be skippable by it.
7. **A format-1 load gains no checks beyond E3**: the gap accepted once is
   accepted whole, and today's load is what a format-1 bucket gets.
8. **A writable format-1 load marks the namespace dirty**, so the upgrade
   does not wait for a change: an idle mount upgrades at its first tick or at
   `Close`. The alternative, a commit inside `New`, is rejected below.
9. **Snapshot verification has no switch.** `-verify-chunks=false` exists to
   read what is left of a bucket whose chunks are damaged; a writable mount
   of an unverified snapshot would commit it again under a fresh, valid
   digest, cementing the damage. Reading past a bad snapshot is #30's.
   *Confirmed by the owner on 2026-12-08:* snapshot verification has no
   override before #30's repair.
10. **The texts** of E1 to E6, the version error, §4's record and §9's errors
    are the architect's. E1 follows `loadChunk`'s chunk message.
11. **Which errors wrap `ErrNamespaceIntegrity`** (§3): those that show the
    bytes or the root pointer are not what their writer wrote. A decode
    failure of verified bytes is a writer's bug and does not; a version above
    2 may be a newer build and does not; a missing object already says so.
12. **#7's field is defined now** (§9), rather than reserved by name only,
    so that every build that writes format 2 carries it through a commit,
    and format 2 is frozen at this ADR. Only a regular file may carry it,
    since `CREATE` makes only regular files (RFC 1813 §3.3.8). Sixteen hex
    digits, rather than a JSON integer, keep the zero verifier distinct from
    an absent one and avoid integers above 2^53, which some JSON readers
    round.
13. **An earlier build beside this one stays in doubt** (§6): two writers are
    unsupported, and the earlier build's code is not changed by this ADR.
14. **No record is logged when the upgrade commit lands.** Logging it would
    need the mount to remember the load was format 1, which is state; the
    `Warn` record already says the next commit upgrades.
15. **`parseSnapshotKey` is strict**: lower case only, exact widths, an epoch
    that fits a `uint64`. A key a build did not write is not a key it
    verifies against.
16. **The order of §3's steps and of step 9's checks** is pinned so that one
    damaged bucket gives one error.
17. **The upload is the store's to check.** `S3.Put` signs the payload's
    SHA-256 (`internal/store/s3.go:98`, `sigv4.go`), which S3 and compatible
    servers compare with the body they receive and refuse a mismatch of
    (*Sources*, secondhand); this ADR checks reads, which nothing checked.
18. **`-check` is not extended** to report or verify a bucket's format: it is
    the endpoint's probe, and a mount is the namespace's.

## Alternatives considered

- **The digest as a root-pointer field**, `"snapshot_sha256"`, the issue's
  sketch. It protects the snapshot the root pointer names as well, but once
  the root pointer moves on, a retained snapshot has nothing to verify it
  against, which is what #30 needs (§8). Adding the digest to the key after
  v0.1 would be a second format change. It also keeps two values that must
  agree.
- **Accepting the gap until the redesign.** The owner decided against it.
- **Refusing format 1 outright**, which breaking changes would allow. The
  owner chose to accept it once.
- **An HMAC with a key the operator holds.** Standard library only, but key
  distribution and rotation are a design of their own, and it answers an
  adversary, which §2 does not take on.
- **A checksum of the root pointer inside itself.** It needs a canonical
  encoding and catches nothing §2's table does not.
- **A digest of the decoded JSON.** It needs a canonical encoding, and the
  decompressor would read unverified bytes.
- **Upgrading inside `New`**, with a synchronous commit. A transient store
  error would then fail a mount that today succeeds, and it duplicates the
  commit's own retry and doubt handling. Marking dirty uses them.
- **Remembering the upgrade** in a marker object, or by listing
  `snapshots/` for format-2 keys on a format-1 load, to refuse a format-1
  root pointer after an upgrade. The marker cannot change atomically with the
  root pointer; the only accidental route back to format 1 is an earlier
  build's unconditional write, which the opt-in already says needs a single
  writer; and an adversary deletes the marker too.
- **Dropping the nonce**, so the key is the epoch and the digest. Two
  attempts with identical bodies would share a key, against the uniqueness
  ADR 0013 Assumption 6 and ADR 0022 §3 rest on.
- **Reserving #7's field by name only.** The first build to write it would be
  #7's, and a build between the two would drop it on commit.
- **A switch to mount without verification.** See Assumption 9.

## Consequences

- The namespace a mount serves is the one its writer committed, or the mount
  refuses with a clear, typed error and writes nothing.
- #30 can verify any retained format-2 snapshot on its own.
- One SHA-256 of the snapshot per commit and per mount, small beside the
  gzip of the same bytes and the upload.
- Snapshot keys grow from 51 to 116 bytes.
- Once upgraded, a bucket cannot be mounted by an earlier build.
- A format-1 bucket's first load is unverified, and its upgrade commit gives
  whatever that load read a valid digest.
- A test helper that stands for another writer by writing a format-2 root
  pointer that names a key without a digest (ADR 0022 §8, *the facts*), as
  `rk5WriteForeignRoot` does, still diverges a running mount, whose probe
  compares keys only; a fresh mount of such a bucket is refused with E2. A
  helper whose bucket is mounted afresh afterwards, as
  `uc43WriteForeignRoot`'s is, writes a key with a digest and a snapshot of
  the new epoch (§12, *The foreign root pointer*).
- Editing a snapshot behind the filesystem's back now means writing a new
  key and a new root pointer, for a test as for an operator (§12, *The
  doctoring recipe*).
- After v0.1, format 2 is under the compatibility promise. ADR 0045 says what
  that is: a breaking change is marked, and an unknown format is refused. It
  does not promise that later releases read format 2.

## What this does not decide

- **Repair** after a failed check (#30, #150).
- **`fsinfo`** in the redesign, which `docs/DESIGN.md` §3 exempts from the
  block rules for the same reason this ADR gives in §2; its phase decides.
- **#7's behaviour** (§9).
- **The format items ADRs 0006 and 0007 left to a future version**: a
  committed trim length, and anything else not named in §1. They are not in
  format 2.
- **A tool that verifies a bucket without serving it.**

## Sources

- RFC 1813, *NFS Version 3 Protocol Specification*, §2.4, §2.5 and §3.3.8,
  <https://www.rfc-editor.org/rfc/rfc1813#section-3.3.8>: `NFS3_CREATEVERFSIZE`
  is 8 and `createverf3` is opaque; in EXCLUSIVE mode the server "creates the
  file and stores the verifier in stable storage", and on a retransmission
  "reconstructs the file's verifier and compares it", treating a match as
  success and a mismatch as `NFS3ERR_EXIST`; "the server may use the target
  file metadata to store the createverf3 verifier", and the client "must
  issue a SETATTR" after a successful exclusive create. Read for §9 and
  Assumption 12.
- `x-amz-content-sha256` checking, for Assumption 17, secondhand: the
  primary AWS pages did not render for the fetch, and the best found were
  user reports of S3-compatible servers refusing an upload whose body does
  not match the header, e.g.
  <https://discourse.gohugo.io/t/deploy-to-s3-compatible-bucket-cloudflare-r2-xamzcontentsha256mismatch/50588>
  (Cloudflare R2 answering `XAmzContentSHA256Mismatch`). Nothing in the
  decision rests on it.
