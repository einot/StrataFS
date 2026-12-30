# strata: a WAFL-derived filesystem for object storage

**Status:** phases 1 to 4 of section 14 are implemented, and strata mounts them
(bucket format 3). No release has them yet. Snapshots and the sweeper, phases 5
and 6, are design. *The proof of concept*, or PoC, is what every release up to
v0.2.3 mounts (bucket format 2). Its code, `internal/blobfs`, is still in the
repository, and no command uses it. [../README.md](../README.md) says how to use
strata, and this document says how it works and why.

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

**This was confirmed on the target cluster in September 2026.** `strata --check`,
which is now `strata admin test-store`, from an earlier build than v0.1.0, was run against a live ECS endpoint and passed all ten probes, including the one that
matters: a PUT conditioned on a superseded ETag is *rejected*. The
compare-and-swap this design commits through is therefore sound there, and a
second writer is detected rather than silently overwriting the first. The
SigV4 signer was accepted too, which makes ECS the third independent
implementation it has been validated against, after AWS's published test vector
and MinIO.

That result is specific to one cluster, so `strata admin test-store` remains the thing to run
against any new endpoint rather than assuming this generalises.

Where conditional writes are unavailable, strata does not fall back on its
own: a commit whose conditional write the store answers with 501 fails, and
nothing more is written, until the operator says that exactly one mount writes
the bucket by starting strata with `--allow-unconditional-root`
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

A **block** is an immutable object named by a hash of its contents. A
filesystem is **plain** or **encrypted**, which is chosen when it is created and
never changes. In a plain filesystem the hash is SHA-256. In an encrypted one it
is a keyed hash, and the stored bytes are ciphertext. Where this document says a
block's hash, it means this name, in either mode.

There are four kinds of block, distinguished by how their referrer interprets
them, and two objects that are not blocks:

| Kind | Contents | Key |
|---|---|---|
| `data` | raw file bytes | prefix `b/` |
| `indirect` | array of block references, of a file or of a directory's index | prefix `m/` |
| `inode-file` | a run of packed inode records | prefix `m/` |
| `dirent` | a run of directory entries | prefix `m/` |
| `fsinfo` | the root; the one mutable object | `fsinfo` |
| the configuration object | how to open the filesystem; written once | `strata-config` |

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
the format depends on that. The block layer chooses the prefix from the kind. It
also gives the two prefixes separate shares of its memory cache and separate
counters
([ADR 0063](adr/0063-the-block-layer-checks-every-fetch-bounds-what-it-holds-and-decides-every-upload.md)).

Worth noting for its own sake: in a plain filesystem, because block names are
unguessable hashes, granting `s3:GetObject` *without* `s3:ListBucket` turns a
hash into a capability. A holder can fetch exactly the subtree whose root they
were given and enumerate nothing else. That is a finer-grained sharing primitive
than any bucket split, and it needs no structural support. An encrypted
filesystem does not have it: without the key, the holder of a name gets
ciphertext.

### Keys, integrity and the cache

A block's key is its prefix followed by its name as 64 lowercase hex characters:
`b/9f86d081…` or `m/9f86d081…`. The kind selects the prefix, and in an encrypted
filesystem also the key that names and encrypts the block. Bodies are opaque at
this level, and what a body *means* is decided by the referrer that led you to
it.

Four rules govern every block, and they are the whole of the block layer's
contract:

- **Storing is idempotent.** A second upload of a block writes, under the same
  key, a body that opens to the same content. So the bucket holds equal content
  once, and an upload that failed or was cut can be repeated. The stored bytes can
  differ if another build compressed the block, and no content that is read depends
  on them ([ADR 0073](adr/0073-a-block-is-compressed-before-it-is-encrypted-and-each-body-says-how-it-is-stored.md)
  §11). A mount skips the upload of a block that it
  knows: one that it uploaded itself, or fetched and verified. It remembers a
  bounded number of those, and uploads every other block without asking. The block
  layer has an option, off by default, to ask first with an existence check, which
  cannot see bit rot. A block whose fetch has failed verification, or has found no
  object, on this mount is uploaded again by the next store of its contents,
  whatever an existence check says, and only that upload, or one already in flight
  when the fetch failed, restores the trust
  ([ADR 0040](adr/0040-a-write-repairs-a-chunk-whose-fetch-failed-verification.md),
  [ADR 0048](adr/0048-a-write-stores-again-a-chunk-that-a-fetch-found-missing.md),
  [ADR 0061](adr/0061-the-foundations-of-v0-3-phases-1-to-4-on-format-3-no-block-deleted-and-migration-by-copy.md)
  §4, [ADR 0063](adr/0063-the-block-layer-checks-every-fetch-bounds-what-it-holds-and-decides-every-upload.md)
  §7, §8). A local cache is never evidence that a block is in the bucket.
- **Fetching verifies.** The block is hashed and compared against the name it was
  asked for. In an encrypted filesystem the body is first decrypted, which
  checks its tag. A compressed body is then expanded, and never beyond the largest
  size of its kind. A mismatch is corruption, not staleness: the object will not
  become correct by itself, so it is never cached and never retried as though
  the failure were transient; it becomes correct only when its contents are
  stored again, which the rule above provides. This applies to data and
  metadata alike. A block that is never fetched is never checked, so
  corruption in it is found only when something reads it.
- **A block's plaintext is a pure function of what it represents.** Reserved fields are
  zero; no timestamps, no writer identity, no uninitialised padding. A single
  incidental byte would give two identical subtrees two different hashes and
  stop them sharing storage, which is the property section 8's economics rest
  on.
- **The block layer never deletes.** Objects are removed only by the sweeper of
  section 8, which works from a listing rather than through this path.

The cache is keyed by the block's kind and name, so a block that was read as one
kind is never served to a reader that asked for another. Cached entries are never
invalidated — section 7 explains why they cannot go stale — and callers must treat
what they get back as read-only, because it is shared. A cached block is sized to
the block's length, and nobody outside the block layer can write to it. The cache
copies any buffer that someone else could still change, so no later change by a
caller can reach a cached block
([ADR 0004](adr/0004-chunk-cache-owns-its-bytes.md)). Its size limit counts each
block's length and a fixed cost for the entry. Metadata has a quarter of it and
data the rest, and each may use what the other leaves free
([ADR 0063](adr/0063-the-block-layer-checks-every-fetch-bounds-what-it-holds-and-decides-every-upload.md)
§6).

The bucket's bytes are the choice of whoever can write it. So a fetch refuses a
body above its kind's largest size before it reads it whole, and a decoder never
allocates from a count that it has not checked against the bytes it holds. No
metadata block decodes into more than 8 times its plaintext plus 4 KiB (ADR 0063
§5).

`fsinfo` is not a block. It is mutable and lives at a fixed key, so none of
this applies to it. Nor is the configuration object.

### Plain and encrypted filesystems

[ADR 0062](adr/0062-client-side-encryption-derives-every-key-from-one-key-file-and-a-configuration-object-says-how-to-open-the-bucket.md)
gives the reasons, the bounds and the limits of what follows. `‖` joins byte
strings, labels are ASCII with no terminator, and integers are big-endian. `P`
is a block's plaintext: the bytes that section 4 defines.

**The keys of an encrypted filesystem** come from `K`, the 32 bytes of the key
file, and `id`, 32 random bytes in the configuration object. The derivation is
HKDF (RFC 5869) with SHA-256:

```
PRK = HKDF-Extract(salt = id, IKM = K)
key = HKDF-Expand(PRK, info = label, L = 32)
```

| Key | Label |
|---|---|
| `checkKey` | `strata/3/check` |
| `fsinfoKey` | `strata/3/fsinfo` |
| `nameKey[kind]`, one for each kind of block | `strata/3/name/` ‖ kind |
| `bodyKey` | `strata/3/body` |
| `orderKey`, for the order of a directory (section 4) | `strata/3/dir-order` |
| `textKey`, for a compressed and encrypted block | `strata/3/text` |

The `3` is the bucket format. The kinds are the words of the table above: `data`,
`indirect`, `inode-file` and `dirent`.

**A block** is named from its plaintext, and then encrypted in an encrypted filesystem. From the
release after v0.3 on, it can be compressed between the two steps. The name is SHA-256(`P`) in a plain filesystem, and
HMAC-SHA-256(`nameKey[kind]`, `P`) in an encrypted one.

**The body begins with one byte, the block version.** One number describes the whole layout. `T` is the
length of `P` in 4 bytes and then `P` compressed with raw deflate (RFC 1951). **v0.3 has versions 0
and 1.** Versions 2 and 3 are the design for the next release, and come with a new level:

| Block version | Name | Body | A filesystem that can hold it |
|---|---|---|---|
| 0 | regular | 0 ‖ `P` | plain |
| 1 | encrypted | 1 ‖ the AES-256-GCM ciphertext of `P` ‖ the 16-byte tag | encrypted |
| 2 | compressed | 2 ‖ `T` | plain, with `compression deflate` |
| 3 | compressed and encrypted | 3 ‖ `s` ‖ the AES-256-GCM ciphertext of `T` ‖ the 16-byte tag | encrypted, with `compression deflate` |

```
version 1:
A        = "strata/3/block/" ‖ kind ‖ "/" ‖ name     the name's 32 raw bytes
blockKey = HKDF-Expand(bodyKey, info = A, L = 32)
sealed   = AES-256-GCM(key = blockKey, nonce = 12 zero bytes, plaintext = P, associated data = A)

version 3:
A3       = "strata/3/block-3/" ‖ kind ‖ "/" ‖ name
s        = HMAC-SHA-256(textKey, A3 ‖ T)              32 bytes
blockKey = HKDF-Expand(bodyKey, info = A3 ‖ s, L = 32)
sealed   = AES-256-GCM(key = blockKey, nonce = 12 zero bytes, plaintext = T, associated data = A3 ‖ s)
```

The nonce can be constant because one `blockKey` only ever encrypts one text
with one associated data. Four rules keep that true. The kind is part of both
the name and the key. In version 1, the bytes that are named are the bytes that are
encrypted. In version 3, the key also depends on a keyed hash of the exact bytes that are
encrypted, since two builds can compress one plaintext differently. And no code seals a
plaintext under a name that it was given.

[ADR 0073](adr/0073-a-block-is-compressed-before-it-is-encrypted-and-each-body-says-how-it-is-stored.md)
gives the reasons, and what a reader accepts:

- **The configuration object says which block versions a filesystem can hold**, and never the byte. No key
  protects the byte. A known version that the filesystem cannot hold is damage, and nothing after the
  byte is read. So an encrypted filesystem refuses a regular block.
- **v0.3 compresses nothing.** Every filesystem that it creates says `compression none`. A compressed
  block is only ever stored in a filesystem of a level above 1. So the level keeps v0.3 from writing
  to such a filesystem, and v0.3 can still read what is not compressed. The next release decides if a
  filesystem that v0.3 made can switch compression on (ADR 0073 §19). The last three points of this
  list are the design for that release.
- **A block version that strata does not know is newer, and not damage** (*The level of a filesystem*
  below). There is one exception. If the rest of the body is sound as a version that the filesystem
  can hold, only the first byte is wrong, and that is damage.
- **What a writer compresses.** `data` blocks, and in a plain filesystem `inode-file` blocks
  too. `indirect` and `dirent` blocks are never compressed. An encrypted filesystem compresses
  only `data`. A block is stored compressed only if
  that saves at least an eighth. A reader accepts a compressed version for every kind.
- **What a reader checks.** The compressed bytes give exactly the length that is named, and then
  end. The length is at most the largest plaintext of the kind.
- **A writer expands what it compressed** and compares it, before it stores a compressed body.

Nothing is padded in format 3.

**Every size in this document is a plaintext size**, before compression. A 64 KiB metadata
block holds at most 65,536 bytes of plaintext. It is stored as up to 65,537 bytes in a plain
filesystem, and up to 65,553 in an encrypted one.

### The configuration object

The object `strata-config` says how to open the filesystem. It is the first
object that creation writes, it is written only if it does not exist, and nothing
changes it afterwards. Every mount reads it before anything else. It holds
nothing secret. It is seven lines of ASCII, each ended by one line feed:

```text
strata filesystem configuration
format 3
encryption aes-256-gcm
compression none
max-chunk 1048576
id <64 lowercase hex characters>
check <64 lowercase hex characters>
```

| Line | Value |
|---|---|
| `format` | The bucket format. Every later format keeps the first two lines, so that a release can name a format it does not know |
| `encryption` | `aes-256-gcm` or `none` |
| `compression` | `none` or `deflate`. v0.3 always writes `none`, and reads both. There is never a third word: a method is a new block version, and comes with a new level ([ADR 0073](adr/0073-a-block-is-compressed-before-it-is-encrypted-and-each-body-says-how-it-is-stored.md) §7, §19) |
| `max-chunk` | The largest plaintext of a `data` block in bytes, a multiple of 1,024 from 4,096 to 4,294,966,272. In a plain object it is at most 16,777,216, because no key protects the value there ([ADR 0064](adr/0064-a-file-tree-is-a-doubling-grid-so-equal-bytes-give-an-equal-tree.md) §9) |
| `id` | 32 random bytes, in both modes |
| `check` | Encrypted: HMAC-SHA-256(`checkKey`, `C`). Plain: SHA-256(`C`). `C` is every byte before this line |

A reader takes at most 1,024 bytes. It refuses an object that differs from the
encoding of the values it parsed, so one configuration has one encoding.

**The operator's key decides the mode, never the bucket.** With a key, strata opens
only an encrypted filesystem whose `check` matches. Without one, it opens only a
plain filesystem. Any mismatch is refused, with nothing written.

`strata admin create` refuses a bucket that already holds `strata-config`, unless the
operator gives `--resume`. With `--resume`, the bucket may also hold blocks that an
interrupted creation left, and nothing else
([ADR 0067](adr/0067-a-filesystem-has-a-level-that-only-rises-and-strata-create-writes-fsinfo-last.md)
§6). `strata admin create` writes `fsinfo` last. The operator keeps a copy of `strata-config`
as well as the key file.

### The `fsinfo` envelope

`fsinfo` is an envelope around a payload. The header is readable without a key:

```
offset size field
0      4    magic       ASCII "SFSI"
4      2    format      3
6      1    encryption  1 = none, 2 = AES-256-GCM
7      1    reserved    zero
8      32   id          the configuration object's id
40     32   config      SHA-256 of the whole configuration object

encrypted:
72     32   r           random, new for every sealing
104    n    payload     ciphertext
104+n  16   tag

plain:
72     n    payload
72+n   32   digest      SHA-256 of every byte before it
```

An encrypted payload is sealed under a key of its own, made from `r`:

```
msgKey = HKDF-Expand(fsinfoKey, info = "strata/3/fsinfo/" ‖ r, L = 32)
body   = AES-256-GCM(key = msgKey, nonce = 12 zero bytes, plaintext = payload, associated data = bytes 0 to 103)
```

A reader refuses an `fsinfo` whose `encryption`, `id` or `config` is not that of
the configuration object it read. The whole object is at most 65,536 bytes.

### The payload of `fsinfo`

[ADR 0067](adr/0067-a-filesystem-has-a-level-that-only-rises-and-strata-create-writes-fsinfo-last.md)
gives the reasons for this section. All integers are big-endian.

**The fixed part:**

```
offset size field
0      4    level      of the filesystem, from 1; v0.3 writes 1 and knows only 1
4      8    epoch      1 to 2^63-1
12     8    time       signed nanoseconds since 1970
20     8    change     the counter of change attributes, 1 to 2^63-1; it never falls
28     4    window     W in seconds, at least 3,600; a new filesystem has 86,400
32     1    keep       K, 1 to 64; a new filesystem has 16
33     1    retained   how many retained roots follow, 0 to keep
34     1    labelLen   0 to 64
35     1    reservation 1 if a write cache holds the filesystem, else 0
36     16   writer     random, new for each mount; not all zero
52     16   attempt    random, new for each attempt to write fsinfo; not all zero
68     64   label      names the writer in a log: bytes 0x20 to 0x7e, then zeros
132    256  active     the inode file's own record of the active root (section 4)
388    256  snapshots  the reference to the snapshot table; all zero is an empty table
```

**The retained roots** follow at 644. They are the roots before the active one, the
newest first. Each is its `epoch` (8), its `time` (8), and the inode file's own record of
it (256). The epochs descend strictly. All are at least 1 and below `epoch`.

**The reservation** follows the last retained root if the byte `reservation` is 1. It has 24 bytes,
and they end the payload at level 1. Without a reservation, the retained roots end it. A later level
can add other bytes.

```
offset size field
0      16   id         random, new for each reservation and each start of its holder; not all zero
16     8    since      when the reservation was first taken; signed nanoseconds since 1970
```

A reservation says that a client has a write cache on a local disk, which can hold changes
that are not in the bucket yet
([ADR 0074](adr/0074-a-write-cache-on-a-local-disk-is-reserved-in-fsinfo-and-only-its-holder-writes.md)
§2). Only that client may write then. `label` names it, and `time` is its last upload. v0.3 has no
write cache and never makes a reservation. It refuses a writable mount of a filesystem that has one.
A read-only mount works, and warns that newer changes can be in the cache.

### The level of a filesystem

The level says which formats a filesystem can hold inside bucket format 3. A reader
judges it before any other byte of the payload. Level 0 is damage.

**A release that finds a higher level than it knows can only read.** It refuses a
writable mount. A read-only mount works, and warns that some data may be unreadable. If the
release cannot read all that leads to the record of the root directory, a read-only mount is
refused too. The reader skips the byte `reservation` and what follows the retained roots. All
other fields keep their place and their meaning at every level.

**What a release does not know is an error, and never wrong data or damage.** Each later
change that an older reader would misread carries a new version. An inode record and a
block of a tree hold one. The first byte of a body is the block version, and an unknown
one does the same. Level 1 has the block versions 0 and 1. A later one keeps that byte in its place, and its body is never longer
than the largest body of its kind at level 1. What follows the byte is never what follows it in
a sound body of an earlier block version for the same name, since an older reader would call that damage.
An object with such a version or block version gives `NFS3ERR_IO`.

**The level only rises.** One swap of `fsinfo` raises it (section 5), and only a command of
the operator does that. Every point copies the level, and so does a rewind. If a level
defines a new version of a structure, every such structure that a point stores after the
raise has that version, also one that needs nothing of it. Old ones stay as they are, and
every later release reads them. A new block version is not a new version of a structure.
The ADR of that level says which blocks get it. A block keeps its block version until equal content is
stored again. A body with a new block version can then replace the old one, also under a file or a retained
root that nobody touched, and an older release can no longer read the block there. v0.3 has no
command to raise the level.

A change that no older reader could recognise needs a new bucket format. ADR 0067 §1
lists such changes.

### The id that clients see

`Attr.FSID` is the first 8 bytes of SHA-256 over `strata/3/fsid` and `id`. 0 becomes 1.

## 4. The tree

```
fsinfo  (mutable, key "fsinfo", compare-and-swapped)
  ├── active root inode ────────┐
  ├── retained root inodes ─────┤   the 16 roots before it, each 256 bytes, inline
  ├── snapshot table reference  │   256 bytes; the table is in blocks of its own
  └── level and other fields    │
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

The root inode describes the inode file, exactly as in §3.3. It is the inode file's
own record, and it is only in `fsinfo`. Every other inode, the directories'
included, is reached by indexing into the inode file. Inode number *n* lives at
byte offset `n × 256`.

`fsinfo` is the fixed location. The paper needed a fixed disk address; we need a
fixed key. It is the only object in the bucket that is ever modified.

### Block sizing

| Parameter | Value | Reasoning |
|---|---|---|
| Metadata block | 64 KiB | One round trip fetches 1638 references at level 0, 1310 above, or 256 inodes |
| Reference | 40 B at level 0, 50 B above | The child's 32-byte name (section 3) plus the 8-byte span it covers. Above level 0, 10 more bytes describe the child |
| Fanout | 1638 at level 0, 1310 above | `16 + 1638 × 40 = 65536` and `16 + 1310 × 50 = 65516`; 3 levels for a billion chunks |
| Inode record | 256 B | Fits pointers, times, and small files inline |
| Data chunk | one slot of `max-chunk` bytes, 1 MiB by default | Amortizes request cost |

A data block and a chunk are the same object seen from two directions — the
storage layer's kind and the file's leaf unit — and the words are used
interchangeably below.

In v0.3 a file is cut into **slots** of `max-chunk` bytes. Slot *i* holds the
bytes from *i* × `max-chunk` to (*i* + 1) × `max-chunk`, and only the last slot of
a file can be shorter. A chunk is the content of one slot. The inode file is cut
in the same way, into slots of 65,536 bytes.

Every reference carries its span, so every reader follows the spans and never the
slots. A reader cannot tell one chunker from another. The writer can: it refuses to
change a tree that is not on the grid described below, and that refusal is not
damage. Whether to cut on content instead is issue #18. Such a chunker brings a
writer of its own. It must declare a minimum, an average and a maximum size, and no
span but the last of a file may be below 4,096 bytes
([ADR 0064](adr/0064-a-file-tree-is-a-doubling-grid-so-equal-bytes-give-an-equal-tree.md)
§3). The maximum is the one that matters: verifying a block's hash means fetching
all of it, so the largest chunk is the read amplification of the smallest random
read.

WAFL stores very small files in the inode itself in place of block pointers
(§3.1). We keep that: up to 108 bytes of file data, or a symlink target, live
inline, so a small file costs zero extra objects.

### Indirect blocks

A reference is not bare: it carries the number of file bytes its child's subtree
covers. Position therefore does not imply offset, which is what makes every reader
indifferent to the chunker.
[ADR 0001](adr/0001-file-trees-carry-chunk-spans.md) records why, and
[ADR 0064](adr/0064-a-file-tree-is-a-doubling-grid-so-equal-bytes-give-an-equal-tree.md)
gives the shape below, its costs and its proofs.

An indirect block is a 16-byte header followed by packed entries: up to 1638 of 40
bytes at level 0, and up to 1310 of 50 bytes above. All integers are big-endian.

```
header  offset size field
        0      4    magic     ASCII "SIND"
        4      1    version   1
        5      1    level     0 = children are leaves; n = children are indirect
                              blocks of level n−1
        6      2    count     entries present, 1..1638 at level 0, 1..1310 above
        8      8    reserved  zero

entry   0      32   hash      the child's name (section 3), or 32 zero bytes: a hole
        32     8    span      file bytes covered by this child's subtree
   above level 0 only:
        40     8    used      bytes under the child that are not in holes; 0 for a hole
        48     2    shape     about the child; 0 for a hole
                              bit 15        its first entry is a hole
                              bit 14        its last entry is a hole
                              bits 13..11   zero
                              bits 10..0    its number of entries
```

The body is `16 + 40 × count` bytes at level 0 and `16 + 50 × count` above. Blocks
are not padded, so any block can be short, and `count` must agree with the body's
length. With `used` and `shape`, the writer can decide whether two blocks fit in one
before it fetches them. A reader refuses a block that is not what its entry says. A block
with another `version` is refused too, but it is not damage (section 3).

**The doubling grid.** An indirect block covers a range of the file that is as long
as possible while its entries still fit. The lengths of ranges double, so a dense
part of a file has short ranges and an empty part has long ones:

- A **range** is the slots from *j* × 1638 × 2^*k* to (*j* + 1) × 1638 × 2^*k*, for
  whole numbers *j* and *k* from 0. Every range but the shortest consists of two
  halves, which are ranges too. The whole range of a file is the shortest one that
  begins at slot 0 and holds the file. Only ranges inside it count.
- **The entries of a range at level 0** are one for each slot with data, and one for
  each longest run of holes. A run is cut at the edges of the range, and nothing
  after the end of the file is an entry.
- A **cell** of level 0 is a longest range with at most 1638 entries. Every slot is
  in exactly one cell.
- **Above level 0** the cells of the level below take the place of the slots. A cell
  that holds data is one entry, and each longest run of cells without data is one
  entry. A cell that begins after the end of the file is no entry. A cell there is a
  longest range with at most 1310 entries.
- **The levels end** at the first one where the whole range is a cell. Its block is
  the top block.

Seven rules make the shape canonical, so that in one filesystem equal bytes always
yield one root hash, whatever the order of the writes, and therefore always
deduplicate:

1. **The chunks are slots.** Only the last chunk of a file can be shorter than the
   others.
2. **A slot whose bytes are all zero is a hole**, also if a client wrote the zeros.
3. **Each cell that holds data is one indirect block**, and there is no other.
4. **A cell of holes is not stored.** It is part of a hole entry of the level above.
   A file without inline data that is entirely a hole has `depth` 0 and the zero hash
   as `root`.
5. **Adjacent holes in one block are one entry.** Holes in two blocks are never
   joined.
6. **A file of one slot has no indirect block.** `depth` is 0, and `root` is the
   chunk's hash.
7. **Spans, `used` and shapes add up.** At every level the entries' spans sum to
   their parent's span, and at the top to the inode's `size`. Each entry above level 0
   describes its child. When a truncate extends a file, a short last chunk is filled
   with zeros to the end of its slot or to the new end of the file. The rest is a
   hole.

Locating the byte at offset *x*: start at `root` with *x*; at each level, sum
entry spans until the running total exceeds *x*, then descend into that entry
with *x* reduced by the total before it. A zero hash on the way down means the
region holds only zeros, and it reads as zeros. The walk costs `depth` metadata
fetches and one data fetch, and the metadata blocks are hot.

A write to one slot that has data rewrites its chunk and the indirect blocks above
it, at most 3 — the root-to-leaf path section 11 sells. A write to one slot in a
hole can split blocks, and makes at most 9 new ones. Growth can split blocks too, and
makes at most 7. Zeros in one slot and a truncate can join blocks, and make at most 3.
A split or a join moves entries only between those blocks. Every other block stays as
it is.

Regular files and the inode file are on this grid. A directory is a file too (§3.2),
but its blocks have different lengths and are found by name. It has a tree of its own, which
*Directories* below gives.

### Inode record (256 bytes)

```
offset size field
0      8    generation      tells the object from any other with its number; see below
8      2    type            1 = reg, 2 = dir, 5 = lnk
10     2    mode            permission bits, at most 07777
12     4    uid
16     4    gid
20     8    size            logical length in bytes
28     8    used            bytes of data, before compression; holes count nothing
36     24   atime/mtime/ctime, each a signed count of nanoseconds since 1970
60     2    version, flags  the upper 4 bits are the version, 0; the other 12 are flags, reserved, zero
62     2    depth           levels of indirection below this inode
64     32   root            hash of this file's top block
96     8    change          version stamp; changes whenever this inode does
104    4    nlink           link count, as NFSv3 reports it
108    8    btime           when the object was made, in the same unit as ctime
116    32   attrs           reserved, zero; for the hash of a block of attributes
148    108  inline          file data or symlink target when it fits; a directory's
                            parent, its number of entries, and the entries if they fit
```

All integers in the record are big-endian, as in an indirect block.
[ADR 0065](adr/0065-a-handle-is-a-number-and-a-random-generation-and-a-new-inode-goes-near-its-directory.md)
gives the reasons for the rules below, and its §13 has what the owner decided.

**Numbers.** Number 0 names no object, and its record is always zero. Number 1 is the
root directory. The largest number is 2^39 − 1, because the inode file has at most
2^47 bytes. A number is compared with that limit before it is multiplied by 256. The
inode file always consists of whole blocks of 65,536 bytes, and grows by whole blocks
at its end. So it never has to read its old last block to grow.

**A free record is 256 zero bytes.** When an object is gone, its record becomes zero.
Its number can be used again once a stored consistency point holds the removal. Before
that, an entry in the bucket can still name the number.

**The version of any other record is judged first.** v0.3 knows only version 0. A record
of another version is not damage. It has an error of its own, and nothing changes or
frees it. 15 is kept free, to say later that the version is somewhere else. A record of
version 0 describes an object, and must be sound:

- `type` is 1, 2 or 5, `mode` is at most 07777, and `generation` is not 0;
- `nlink` is at least 1, and at least 2 for a directory;
- `change` is from 1 to 2^63 − 1;
- `flags` and `attrs` are zero;
- `size`, `used`, `depth`, `root` and `inline` have one of the forms below;
- record 1 is a directory.

Any other content is damage. A reader judges each record alone, so one damaged record
does not affect the others of its block. A damaged record is never changed and never
given to a new object. An inode-file block has no magic and no version. These rules
take their place.

**The inode file's own record** uses the same layout, with these values. All its other
fields are zero, and a reader checks that:

| Field | Value |
|---|---|
| `type` | 0x0100 |
| `size` | A multiple of 65,536, from 65,536 to 2^47 |
| `used`, `depth`, `root` | Those of the inode file's tree. `used` is not 0 |
| `inline` 0–7 | The number of used records, the root directory included: from 1 to `size` / 256 − 1 |
| `inline` 8–15 | The sum of `used` over all used records: at most 2^63 − 1 |

The two totals answer FSSTAT. They are for information only, and nothing is decided by
them. A writer keeps each in its range, so a wrong total never makes a consistency
point fail. They are taken out of `inline` before the root of the tree is judged. Each
retained root in `fsinfo` has its own.

`generation` makes a stale NFS handle detectable. A handle names one object for
good, as the comment on `vfs.Handle` says, but an inode number can be used again,
if only because a crash undid the creation that used it. So the generation must
achieve two things:

- Two objects that get the same inode number do not have the same generation. That
  holds even if a crash undid the creation of the first one.
- An object keeps its generation for as long as it exists, across every restart.

Raising the generation each time a number is used again is not enough. A crash
takes back a raise that no consistency point holds, and the next object then gets
the same value. So the generation is 64 random bits, drawn for each new object, and
never 0. Nothing is stored for it, so no crash and no rewind can take it back. If *k*
later objects get the number of an object that is gone, the chance that its handle
reaches one of them is *k* / 2^64
([ADR 0065](adr/0065-a-handle-is-a-number-and-a-random-generation-and-a-new-inode-goes-near-its-directory.md)
§4).

`used` is in bytes rather than blocks because there is no fixed block to count
once chunk sizes vary, and because it feeds NFSv3's `fattr3.used`, which RFC
1813 defines in bytes. It is the sum of the spans of the non-hole leaves. For a
file whose data is inline it is `size`. It counts bytes before compression, so that equal
content has an equal inode whatever compressed it
([ADR 0073](adr/0073-a-block-is-compressed-before-it-is-encrypted-and-each-body-says-how-it-is-stored.md)
§13).

`depth` makes the tree self-describing: a reader knows how many indirect levels
to walk without consulting anything else. It is at most 3. When the top block gets
too full it splits, and a block of a new level holds the pieces. `depth` is also
*authoritative* rather than a cross-check: the number of entries depends on where
the holes are, so `depth` cannot be recomputed from `size`.

`size`, `depth`, `root`, `used` and `inline` together have one of these forms in a
regular file. A symlink has the Inline, Hole or Chunk form, with a `size` of 1 to
4,096:

| Form | `size` | `depth` | `root` | `used` | `inline` |
|---|---|---|---|---|---|
| Empty | 0 | 0 | zero | 0 | zeros, or the create verifier (below) |
| Inline | 1 to 108 | 0 | zero | `size` | the data, then zeros |
| Hole | above 108 | 0 | zero | 0 | zeros |
| Chunk | 109 to `max-chunk` | 0 | the chunk's hash | `size` | zeros |
| Tree | above `max-chunk` | 1 to 3 | the top block's hash | the sum over the top block | zeros |

The inode file is never inline, so its Hole and Chunk forms begin at a `size` of 1,
and its slot of 65,536 bytes takes the place of `max-chunk`.

`change` is here for a protocol this server does not yet speak, and is far
cheaper to allocate now than to add later. **Nothing reads it today** — NFSv3
has no use for it — so it needs a reason on the record rather than in someone's
memory, or it will be reclaimed as dead space by the next person to want eight
bytes.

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

The eight bytes, the four of `nlink` and the forty of `btime` and `attrs` below come
out of the inline area, which drops from 160 to 108. The record cannot grow instead:
256 bytes is what puts inode *n* at offset *n* × 256 and fits 256 inodes in one
metadata block. The inline threshold was always this project's number rather than a
derived one — the WAFL paper sets none — so moving it costs nothing but the files
between 109 and 160 bytes, which gain one object each.

[nfsv4-assessment.md](nfsv4-assessment.md) records why `change` is here now
rather than when an NFSv4 server is actually written, and what else such a
server would need.

`nlink` is the count that NFSv3 reports in `fattr3.nlink`. It holds:

| Object | `nlink` |
|---|---|
| A regular file or a symlink | The number of directory entries that name it, which is 1 until `LINK` exists |
| A directory, the root directory included | 2, plus 1 for each subdirectory |
| The inode file | 0, because no directory entry names it |

The values for files, symlinks and directories are those of
[ADR 0017](adr/0017-removing-a-directory-removes-its-inode.md) §3. The field is
here for two reasons. Every NFSv3 reply that carries attributes carries a
count, and without the field a directory's count would mean reading all its
entries. And strata will support hard links (section 14), after which a file's
count could not be found without reading every directory.

**It is written from the first implementation, not reserved as zeros**, since
NFSv3 reads it from the start. These procedures change it:

- `CREATE` and `SYMLINK` write 1 in the new record. `MKDIR` writes 2 there and
  adds 1 to the parent's count.
- `REMOVE` takes 1 from the count, and the object is gone when that leaves 0.
- `RMDIR` takes 1 from the parent's count. The directory itself is gone
  whatever its own count says, because its one name is gone.
- `RENAME` of a directory to another parent takes 1 from the old parent's
  count and adds 1 to the new parent's. An object that `RENAME` replaces loses
  its name as `REMOVE` or `RMDIR` would take it.

As ADR 0017 §2 requires of the PoC, one function makes every count change of
`REMOVE`, `RMDIR` and `RENAME`, and says whether the object is gone. A change
to a directory entry and the count changes that go with it are stored by the
same consistency point. So a crash never leaves a count that disagrees with
the names.

`nlink` is an unsigned integer of four bytes, the width of `fattr3.nlink`. It
follows `change` so that the fixed fields stay together, and offset 104 is a
multiple of four. `btime`, `attrs` and `inline` follow it, at 108, 116 and 148,
which are not multiples of eight. That does not matter, because every field is read
byte by byte, and `size`, `used` and the other times are not at multiples of eight
either.

**`btime` is the time at which the object was made.** It equals the `ctime` that
`CREATE`, `MKDIR` or `SYMLINK` gives the new object, or the creation of the filesystem
gives the root directory. No call changes it afterwards. Nothing reads it today,
because NFSv3 has no field for it. **It is written from the first implementation, not
reserved as zeros**, since a time that was not stored can never be found later.

**`attrs` and `flags` are reserved for ACLs and other extended attributes.** `attrs` is
for the hash of one block that holds all attributes of the object. No release of v0.3
writes either field. One that is not zero is damage, because a writer that ignored it
would drop it at the next change of the record. A later release can use them in an
existing filesystem. The operator first raises its level (section 3), and each record that
is written after that has a new version. So v0.3 gives an error for such an object, and
never serves it without its access rules.

**The create verifier lives in `inline` while the file is empty.** An
EXCLUSIVE `CREATE` stores the client's eight-byte verifier with the regular
file it makes, and the file holds it until the first `SETATTR` that sets
something, `WRITE` of at least one byte or `CREATE` that gives it a size
([ADR 0041](adr/0041-an-exclusive-create-stores-its-verifier-with-the-file.md)).
A file that holds one has never been written or given a size, so its `size`
is 0 and its `inline` area holds no data, and the record gives the verifier
no field of its own: while a regular file's `size` is 0, `inline` bytes 0–7
hold its verifier in wire order and byte 8 is 1; with no verifier, byte 8 is
0. Every change that makes `size` non-zero is a `WRITE`, a `SETATTR` or a `CREATE` that
carries a size ([ADR 0077](adr/0077-a-create-that-opens-an-existing-file-is-judged-as-that-open.md)).
Each clears the verifier in the same step, so the two uses of `inline`
never overlap, and the verifier takes nothing from the inline threshold. The presence
byte keeps the all-zero verifier distinct from none.

**A directory's parent lives in `inline`.** Bytes 0–7 hold the number of the directory
that holds its one name. The root directory names itself. `LOOKUP` of `..` and the
check that a directory is not moved into its own subtree read it. A walk upward must
end also if the parents form a loop, which is damage. *Directories* below gives bytes
8–107, and what `size`, `used`, `depth` and `root` are in a directory.

### Handles

A handle names one object for good. It has 17 bytes:

```
offset size field
0      1    form            1
1      8    number          the inode number
9      8    generation      that of the inode record
```

| The handle | The status |
|---|---|
| Another length or another form | `NFS3ERR_BADHANDLE` |
| Number 0, a number above 2^39 − 1, or one past the end of the inode file | `NFS3ERR_STALE` |
| A free record, or another generation | `NFS3ERR_STALE` |
| A damaged record, a record of an unknown version, a free record 1, or a block that cannot be fetched | `NFS3ERR_IO` |

One case of the last row is different. If the store fails while the block is fetched, the
call gets `NFS3ERR_JUKEBOX` instead, also if it only reads (section 5).

A failure of the store or damage never gives `NFS3ERR_STALE`, because a client drops an
object for it. The form leaves room for a handle of a file in a snapshot.

### Which number a new object gets

This is how the writer behaves. It is not part of the format. A new object gets a free
record in the first of these inode-file blocks that has one:

1. the block of its directory's own record, since every creation changes it anyway;
2. the block that the directory uses at present;
3. a block in which objects of the directory were removed;
4. a block that many directories share, for the first 32 numbers of a directory;
5. the block with the most free records that strata knows, if it has at least 32;
6. a new block at the end of the file.

strata offers a number only in a block that it has read or begun.
[ADR 0065](adr/0065-a-handle-is-a-number-and-a-random-generation-and-a-new-inode-goes-near-its-directory.md)
§7 has the exact rule, its limits, its costs and what a model of it showed.

### Directories

[ADR 0066](adr/0066-a-directory-is-sorted-by-a-keyed-hash-and-cut-by-halving-so-equal-entries-give-an-equal-tree.md)
gives the reasons, the costs and the rules of damage for what follows.

**The order.** Entries are sorted by a keyed hash of the name, and not by the name:

```
digest = HMAC-SHA-256(orderKey, name)
hash   = the first 7 bytes of digest, big-endian; if that is 0, then 1
cookie = hash × 128 + c
```

`orderKey` is one key for the filesystem. In an encrypted one it is the key of section 3. In a
plain one it is HMAC-SHA-256(`id`, `strata/3/dir-order`), which is public. `c` is from 0 to 127
and tells names with one hash apart. A new name gets the lowest free one, and keeps its cookie
as long as it exists. A 129th name with one hash is refused.

`READDIR` returns the entries above the cookie that it is given, in this order. So a listing
goes on correctly after any change. The verifier is always zero, and strata never answers
`NFS3ERR_BAD_COOKIE`. `.` has the cookie 1 and `..` has 2, and neither is stored.

**An entry** has 18 bytes and the name:

```
offset size field
0      8    cookie
8      8    number      the inode number, 2 to 2^39 − 1
16     1    type        1, 2 or 5, as in the record
17     1    length      1 to 255
18     …    name
```

`name` is the bytes that the client sent, as a symlink target is in the inode record or a
chunk. Names are compared byte by byte. Nothing in the format changes or interprets them.
strata still refuses to add a name or a target that is not valid UTF-8, until a decision
lifts that ([ADR 0047](adr/0047-a-name-that-is-not-valid-utf-8-is-refused.md)).

**A `dirent` block** holds up to 65,520 bytes of entries, packed, after a header of 16 bytes:
ASCII `SDIR`, the version 1, the level 0, two bytes with the number of entries, and 8 zero
bytes. It is not padded.

**The index** is made of `indirect` blocks with a format of their own. The header is the same,
but with ASCII `SDIX`, the level from 1 to 3, and the number of children, at most 1,260:

```
child   0      32   name     the child's name (section 3)
        32     7    start    the first hash of its range
        39     1    bits     its range has 2^bits hashes, 0 to 56
        40     2    nodes    the number of children in it; 0 for a dirent block
        42     6    bytes    the bytes of all entries below it
        48     4    count    the number of all entries below it
```

**The shape.** A *range* is the hashes from *j* × 2^*b* to (*j* + 1) × 2^*b* − 1. Each
`dirent` block holds a longest range whose entries fit in it. Each index block holds a longest
range that touches at most 1,260 blocks of the level below. A range without entries has no block. The
levels end where one block holds all hashes. So equal entries give an equal tree, whatever
happened before. A block with another shape is damage. One with another version is not
damage (section 3).

A change rewrites one `dirent` block and the index above it: 2 blocks at a million entries, and
3 at 10^8. A block that becomes too full is replaced by its two halves, and two halves that
fit in one are joined. A lookup reads as many blocks as a change writes.

**In the record**, `size` and `used` are both the bytes of all entries. `depth` is the level of
the top block, and `root` its name. `inline` bytes 8–11 hold the number of entries, so `RMDIR`
reads no block. If all entries have at most 96 bytes, they are in `inline` bytes 12–107, and
there is no block. An empty directory has zeros in all these fields.

**The name `.snapshot`** cannot be added to the root directory. The call fails with
`NFS3ERR_INVAL` (section 6).

This replaces the PoC's inline `map[string]uint64`, which forced the entire
directory to be rewritten — and re-serialized into the global snapshot — on
every create.

---

## 5. The write path and consistency points

Writes accumulate in memory as dirty blocks. Nothing is uploaded before a
consistency point. WAFL's §3.4 point applies unchanged: batching means
hot blocks like the inode file and upper indirect levels are written once per
consistency point rather than once per request.
[ADR 0068](adr/0068-a-call-that-must-be-durable-waits-for-a-consistency-point-that-it-shares.md)
gives the reasons and the details of this section.

A consistency point starts:

- at once, if a call waits for a change to be durable or for room in memory, and no
  point runs. An NFS COMMIT is such a call;
- at the end of the running point, if such a call waits then;
- else `--commit-interval` after the last seal, if there are changes. The default is
  5 seconds.

A namespace procedure (CREATE, MKDIR, SYMLINK, REMOVE, RMDIR or RENAME) is
answered only after a consistency point that holds its change, as RFC 1813
§1.6 asks. SETATTR waits in the same way. One consistency point answers every call
waiting for it (group commit). There is no delay to gather more calls. A call that
arrives during a point shares the next one, so it waits for at most two points while
they succeed. The flag `--async-namespace` opts these seven procedures, and no others,
out of the wait: COMMIT and a stable WRITE always wait. The PoC answers these seven
procedures from memory, a gap it documents
([ADR 0042](adr/0042-a-namespace-change-is-answered-before-it-is-committed.md)).

**Before a call changes anything, strata has every old block that the point will need
for that change.** The table of ADR 0068 §3 is the whole list. In short:

- the blocks on the way to the place of the change. If a file grows, also those on the
  way to its old end;
- the old chunk of which a write, a cut or growth keeps only a part, until those bytes
  are copied;
- the blocks that a smaller file or directory can have to join;
- in a directory, the blocks whose range grows because a removal empties the other half
  of a range.

A truncate to 0 needs none of them, so it always works. The call fetches the blocks that
are not in memory. strata holds all but the old chunk until a point has stored the change.

If a block is missing, damaged or of an unknown version, the call fails with `NFS3ERR_IO`.
After a failure of the store it gets `NFS3ERR_JUKEBOX`. In both cases it changed nothing.
A creation is not refused because the block for its new inode record is lost. It takes a
number in another block, and fails only if strata knows none with room and the inode file
cannot grow. So a damaged place refuses the changes that need it, and never stops the
changes of others.

A consistency point is:

1. **Seal.** The changes since the last seal become the *sealed set*, and an empty
   *live set* takes their place. This copies no data. A write during the point does
   not wait for it. If the write changes a sealed chunk, it copies the chunk into the
   live set and changes the copy. A buffer that was ever sealed is never written
   again. This does the work of WAFL's
   `IN_SNAPSHOT` rule from §4.2, and it exists so the server never stops
   answering while a consistency point is in flight. A size change is one
   write for this rule: it changes the inode's size and the file tree that
   size describes together, so a consistency point holds both or neither
   ([ADR 0012](adr/0012-a-commit-stores-a-truncate-whole-or-not-at-all.md)).
   A namespace change is one write for this rule too: it changes directory
   entries and inode records together, link counts included, so a consistency
   point holds every entry and record the change touches or none of them.
   In the inode file the unit is a record and not its block, and the point keeps
   the content that it sealed, so a later change to the record does not wait
   ([ADR 0065](adr/0065-a-handle-is-a-number-and-a-random-generation-and-a-new-inode-goes-near-its-directory.md)
   §7).
2. **Hash bottom-up.** Make the new tree of each changed file and directory from its
   old one and the changes, and the inode file's last. Compute hashes leaves first, so
   each parent is hashed only once its children's names are final. This pass uploads
   nothing and fetches nothing, because strata already holds every old block that it
   needs. It leaves no change out. A second piece of code then compares each new tree
   with the old tree and the changes, before the first block is stored
   ([ADR 0064](adr/0064-a-file-tree-is-a-doubling-grid-so-equal-bytes-give-an-equal-tree.md)
   §6). The calls have already judged every old block, so a failure here is a fault of
   strata itself. The mount then becomes `Halted` (below). There is one softer case. If
   an old block is needed and not held, strata fetches it and logs a warning. The mount
   becomes `Halted` only if that block is lost.
3. **Upload.** Store every new block, 32 at once. Order is irrelevant — they are
   immutable and nothing references them yet — so this is one wide parallel fan-out. The
   block layer alone decides which of them to upload and which to skip, by section 3's
   first rule. It decides only once step 2 has named every block.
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
only way to produce a root that names something absent.

Steps 3 and 4 are behind one interface. It takes the blocks and the root, and says
stored, not stored, in doubt or diverged. The write cache of section 9 can later stand
behind it, and a point is then durable on the local disk first (ADR 0068 §15).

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
The read can also show an earlier attempt of this same mount, which landed late. Its
random `writer` shows that. The mount takes that `fsinfo` as its base, and makes the
point again. An `fsinfo` with an epoch below the mount's is refused, and leaves the
mount in doubt. One with a level that the release does not know (section 3) is another
writer's, so the mount writes no more
([ADR 0067](adr/0067-a-filesystem-has-a-level-that-only-rises-and-strata-create-writes-fsinfo-last.md)
§8).

A read-only mount reads `fsinfo` again every 60 s, and at least every W/2. It moves only
to a root with a higher epoch, and only if it can read the root directory there. A
writable mount that has neither read nor written `fsinfo` for W/4 reads it once, and
learns of a second writer or a raised level in that way. This read never moves what a
writable mount serves. Only a point does that. A point that is due cancels such a read
of an idle mount, so a store that hangs cannot hold the point up (ADR 0068 §9).

Steps 2 to 4 hold no lock that a client's call needs, which is what step 1 exists
for: the content a consistency point will write is fixed when it is sealed, and
step 2, the uploads, the swap, and any read that settles a swap in
doubt run while the server keeps answering. What the swap decides depends only on the
`fsinfo` ETag the point was sealed against, never on changes made since, so
divergence detection is unchanged by them. A change made while a point is in
flight is not in it: the mount stays dirty until a point that holds the
change succeeds, so a point's success clears the dirty state only if nothing
changed since its seal; a later point supersedes an earlier one by carrying
everything the earlier sealed and the changes since; and one point of a
mount runs at a time, a second request waiting for the first and then
carrying only what it missed
([ADR 0023](adr/0023-a-commit-seals-the-namespace-under-the-lock-and-uploads-outside-it.md)).

**A point that the store fails loses nothing.** Its sealed set goes back under the live set,
and the next point begins again from the stored root. While a call waits, the next try comes after
1, 2 and 4 seconds, and then every 5 seconds. If no call waits, the pause goes on to double,
up to 30 seconds. While a swap is in doubt, the sealed set stays sealed, no other point
starts, and the settling read is tried again at the same times (ADR 0068 §5).

### How much can wait in memory

A set holds about as much as the store takes in 12 seconds. Its limit starts at its least
value and follows the measured rate of the uploads. It is never above half of
`--max-dirty`. The least value is two chunks and 3 MiB, and not below 5 MiB.

`--max-dirty`, 256 MiB by default, bounds both sets together. It counts the changed data,
the changed names and records, the old blocks that strata holds, and the new metadata
blocks. ADR 0068 §8 gives the charge of each, and the memory that is outside it.

- A call that finds no room waits, before it changes anything.
- strata refuses a `--max-dirty` of 0 or less. The PoC takes that as no limit, and a store
  that is away could then fill the memory. The least value is 10 MiB with chunks of up to 1
  MiB, 70 MiB with 16 MiB, and 134 MiB with 32 MiB.
- At most 48 of the 64 calls that one connection can run may wait for longer than a second.
  At most 32 of these are READs and UNSTABLE WRITEs. So other calls still get through.

### When the store does not answer

The store is *failing* when a point has failed, when `fsinfo` is in doubt, or when a point
has run for 30 seconds. It is *answering* again when a point is stored, or when a doubt ends and
no change waits. While it is failing, a call that would have to wait for a point is held
before it changes anything.

Each call has one clock, which starts when the call comes:

| The call | It waits at most | Then it gets |
|---|---|---|
| Finds none of the 48 places free, or as a READ or an UNSTABLE WRITE none of the 32 | 1 second | `NFS3ERR_JUKEBOX` |
| Has not made its change yet | 30 seconds | `NFS3ERR_JUKEBOX`, and it never makes the change |
| Is a COMMIT, or a stable WRITE that has written | 2 minutes | `NFS3ERR_JUKEBOX` |
| Is any other call that has made its change | 2 minutes | `NFS3ERR_IO`. The change stays in memory and is tried again |

`NFS3ERR_JUKEBOX` asks the client to send the call again later, which is safe in the first
three rows. So file data never gets an error because the store is away. The program only
waits. The last row cannot be sent again, because a second CREATE would find the name. The
repo owner chose the 2 minutes on 2026-12-25 (ADR 0068, O2). ADR 0068 §9 says which
interruptions and which slow links this bridges.

A call that only reads waits in the same way. If it needs a block that is not cached and the
store cannot be reached, it gets `NFS3ERR_JUKEBOX` after the store's own tries, and the client
sends it again. So a program that reads hangs for as long as the store is away, and gets no
error. That includes a store that refuses the access keys. `NFS3ERR_IO` stays for a block that
is missing or damaged. The repo owner chose this on 2026-12-28 (ADR 0069, O9). The log says
that reads wait, at most once in 5 minutes. A read of cached blocks needs no store and goes on.

### When a mount stops writing

Two modes of a writable mount take no more changes, and no edge leads back from them:

- **`Diverged`**: `fsinfo` shows another writer or a level that the release does not know,
  or it is gone.
- **`Halted`**: strata does not trust the root that it was about to store. Nothing in the
  bucket names that root. A restart begins at the stored root.

In both, no point starts again. Each call that waits for a point gets `NFS3ERR_IO`, and so
does each COMMIT. A call that has not made its change yet gets `NFS3ERR_ROFS`, also if it
was waiting. The PoC gives `NFS3ERR_STALE` there. Reads go on, and show the changes that
were not stored, so a user can still copy them out (ADR 0068 §9, §10).

---

## 6. Snapshots

Creating one copies the active root inode into the snapshot table under a name, much
as §3.4 describes. The table is in blocks of its own, and `fsinfo` holds one reference
to it, so the size of `fsinfo` does not depend on the number of snapshots. The cost is
one or two small blocks, in the consistency point that carries them. Deleting one
removes its entry. v0.4 defines the table. v0.3 writes an empty reference, and copies
one that it finds unchanged
([ADR 0067](adr/0067-a-filesystem-has-a-level-that-only-rises-and-strata-create-writes-fsinfo-last.md)
§5).

Because the paper's snapshots are user-visible through NFS (§2.1), and because
ours cost the same, the filesystem exposes them the same way:

```
/mnt/.snapshot/hourly.0/project/notes.txt
/mnt/.snapshot/nightly.2/project/notes.txt
```

`.snapshot` is synthesized at lookup: it does not exist in any directory block,
it appears in no READDIR listing, and each child resolves to a root inode from
the snapshot table, mounted read-only. Recovering a file becomes `cp`, with no
administrator involved — which was the paper's motivation for exposing them at
all.

**A mount of one snapshot by itself** comes with the snapshot table too (#16). It is
read-only and never changes, also while another mount writes. So it differs from a
`--read-only` mount of the filesystem, which moves on with what the writer stores. Two
points are not designed yet: how the command line names the snapshot, and how such a
mount keeps the blocks of its snapshot from the cleanup.

Scheduled snapshots (hourly, nightly, with rotation) are policy over this
primitive and belong in the daemon, not the format.

---

## 7. Reading

`GETATTR(ino)`: read `inode_file[ino × 256]` — one block fetch, usually cached.

`READ(ino, offset, n)`: walk `depth` indirect levels from the inode's root hash,
accumulating spans to choose a child at each level, then fetch the chunks, at most
8 at once. At depth 2 one chunk takes at most three fetches, and in practice the
indirect blocks are hot. A tree has at most 3 levels, which always hold about 2.05
PiB of 1 MiB chunks. A file has at most 2^31 slots, which is 2 PiB at that size, and
never more than 2^62 bytes. So nothing stored here needs a fourth level
([ADR 0064](adr/0064-a-file-tree-is-a-doubling-grid-so-equal-bytes-give-an-equal-tree.md)
§5, §9).

Every fetched block is cacheable forever without invalidation, because its key
is its hash. That is worth stating plainly: **a content-addressed cache has no
coherence protocol**, because a given key's contents can never change. The PoC
already relies on this; the redesign extends it to all metadata.

Reads that need one block at the same time share one fetch. A fetch that a reader
waits for always starts before a prefetch, and prefetch holds at most half of the
fetch slots
([ADR 0063](adr/0063-the-block-layer-checks-every-fetch-bounds-what-it-holds-and-decides-every-upload.md)
§9). v0.3 does not prefetch. Reading ahead comes with the next release.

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
**mark-and-sweep over reachable hashes**:

- **Mark.** From every root — the active one, each retained one, and every
  snapshot — walk the tree and record reachable hashes. Mark the blocks of the
  snapshot table too. If the table cannot be read whole, delete nothing.
- **Sweep.** List the bucket; delete objects that were not marked.

Two properties make this cheap, and they come directly from content addressing:

- **Shared subtrees are visited once.** If the mark phase has already seen a
  subtree, it never descends into it again — and two snapshots that share a subtree
  necessarily name it with the *same* hash. Marking *n* snapshots therefore
  costs about the number of unique blocks, not *n* × blocks. WAFL got the analogous
  saving from its bitmap; we get it from the Merkle structure. The hash alone does
  not decide that a subtree was seen, because a damaged tree can name a sound block
  from a wrong place. The mark compares the hash together with the kind of tree, the
  level, the span, what the entry says about the block, and whether the block ends
  its file
  ([ADR 0064](adr/0064-a-file-tree-is-a-doubling-grid-so-equal-bytes-give-an-equal-tree.md)
  §11).
- **The mark set is exact**, not conservative. There is no ambiguity about
  whether a reference is live.

Safety rules, all non-negotiable:

1. **Never sweep an object created after the mark phase began.** A concurrent
   writer uploads blocks before the `fsinfo` that references them, so a
   newly-uploaded block is legitimately unreferenced for a moment. Sweeping only
   objects older than the mark start closes that window.
2. **Never sweep a bucket whose roots you cannot all enumerate.** Sweeping is
   only sound when `fsinfo` names every live root. If subtree hashes have been
   handed out as capabilities, or another party mounts the same bucket, those
   references are invisible to the mark phase and the sweeper will delete data
   that is still in use. Either keep such a bucket append-only, or require every
   consumer to register a root that the mark phase can see.
3. **Never sweep after a mark that met damage or a version that it does not know.** A
   block that is missing, malformed or of an unknown version hides what is under it, so
   the mark is incomplete, and nothing may be deleted on its word.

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
- `COMMIT` succeeds only when a stored consistency point holds every earlier change of
  the mount. If every change is stored already, it returns at once (ADR 0068 §7).
- Every reply carries a **write verifier**. If the server restarts, the verifier
  changes, and the client detects this and *re-sends* everything it had not
  committed.

The client's memory is the NVRAM. This is not a workaround — it is what the
UNSTABLE/COMMIT mechanism was designed for, and it is the reason a
consistency-point filesystem and NFSv3 fit together as neatly as they do. The
one obligation is absolute: **the write verifier must be freshly random on every
process start**, or a client will assume unacknowledged writes survived when
they did not.

That argument covers the data of UNSTABLE writes and nothing else. A client
never re-sends a CREATE, REMOVE, RENAME or SETATTR that was answered, so those calls
wait for a consistency point before the reply, unless the operator opts them
out (section 5). For a small point, that wait was 42 to 75 ms at the median, measured on one
ECS store with one upload and with seven. So a client that sends one such call
at a time gets about 12 to 21 of them each second, which is derived
([ADR 0068](adr/0068-a-call-that-must-be-durable-waits-for-a-consistency-point-that-it-shares.md)
§7).

**An optional write cache on a local disk** is the answer for such a client. It comes
right after v0.3, and it is off unless the operator turns it on
([ADR 0074](adr/0074-a-write-cache-on-a-local-disk-is-reserved-in-fsinfo-and-only-its-holder-writes.md)).
A consistency point is then stored on the disk first, the call is answered, and the
upload follows.

- **What survives.** An answered call survives a crash of strata. It also survives a
  crash of the machine, if the disk survives and its `fsync` is honest. If the disk is
  lost, the changes that were not uploaded are lost. The bucket always holds a whole,
  older point.
- **Who may write.** The client reserves the filesystem in `fsinfo` (section 3) for the
  whole mount. While the reservation stands, no other client can mount the filesystem for
  writing.
- **When the reservation goes.** The client drops it at a clean stop, or when it gives up a
  broken cache disk and goes on without the cache. It does so only after every change is in
  the bucket. An administrator can remove it by a command, which gives up the changes that
  are only in the cache. After a crash it stays, also if nothing was left to upload
  (ADR 0074 §1 to §3).

A log of the namespace calls in the bucket is the part of WAFL's NVRAM that this leaves
out. It would help only a machine without a disk that survives. It stays a possible later
choice, and it would need a new level of the filesystem (ADR 0068 §15).

---

## 10. Crash recovery

There is none, which is the point of §3.5.

`fsinfo` names a tree whose every block was durable before `fsinfo` moved.
Whatever was in flight at the moment of the crash is a set of unreferenced
objects, which the sweeper collects later. On restart the filesystem reads
`fsinfo` and is immediately consistent. No log replay, no scan, no `fsck`, and
mount time is independent of filesystem size.

Partially-uploaded blocks cannot be mistaken for good ones. The block's name does
not prevent that by itself. It is computed before the upload, so a truncated body
would be stored under the key that a reader asks for. Two things protect the
reader:

- **The store's PUT is atomic.** An upload that breaks off leaves the key as it
  was, so no reader sees a half-written block.
- **Every fetch is verified** (section 3). If a store kept a truncated body all the
  same, the fetch would report corruption, and nothing would use the bytes.

---

## 11. What this fixes relative to the proof of concept

| | Proof of concept | v0.3: phases 1 to 4 | With v0.4's phases 5 and 6 |
|---|---|---|---|
| Namespace storage | One gzipped JSON document | Merkle tree of 64 KiB blocks | The same |
| Cost of one create | Rewrite **entire** namespace | Rewrite the root→leaf paths: about 2 blocks in a small filesystem, 4 to 8 at the envelope (section 15) | The same |
| Commit cost | O(filesystem) | O(changed paths) | The same |
| Directory of 1M files | Whole map re-serialized per change | Two or three blocks touched | The same |
| Metadata cache | Whole-namespace, invalidated per commit | Per-block, never invalidated | The same |
| Snapshots | None that a user can see | None that a user can see; `fsinfo` keeps the active root and the 16 roots before it | Free; user-visible under `.snapshot/` |
| Garbage collection | Old namespace snapshots are pruned; chunks leak on delete | None: no block is deleted ([ADR 0061](adr/0061-the-foundations-of-v0-3-phases-1-to-4-on-format-3-no-block-deleted-and-migration-by-copy.md) §3) | Mark-and-sweep, exact |
| Bucket growth | The newest `--snapshot-retention` snapshots, 10 by default, each the whole namespace, and every chunk ever written | Every block ever written: about 0.2 to 0.4 MiB of superseded metadata per consistency point at the envelope (section 15) | Bounded by live set plus sweep lag |
| Mount time | Download and parse whole namespace | One GET of `fsinfo` | The same |
| Memory | Entire namespace resident | The working set, and the changes that no point has stored, within `--max-dirty` (section 5) | The same |

v0.3 is not better than the PoC in every row. Its bucket grows without bound
until phase 6 exists, where the PoC prunes its snapshots (section 14).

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
- **A listing with attributes of a very large directory.** Its entries are not in the
  order of the inode file. When the records do not fit in the cache, almost each entry
  can cost a fetch. With the default cache that begins at about 260,000 files, and at
  about a million if nothing else fills the cache. If the directory changed much, or was
  filled beside others, it begins earlier
  ([ADR 0066](adr/0066-a-directory-is-sorted-by-a-keyed-hash-and-cut-by-halving-so-equal-entries-give-an-equal-tree.md)
  §4).
- **Changes that a client sends one at a time.** The PoC answers a namespace call and a
  SETATTR from memory. Here each of them waits for a consistency point. So a client that
  makes files one at a time gets about 12 to 21 calls per second. That number is derived
  from the measured time of a small point on one store (section 9). Many calls at once share a
  point. The flag `--async-namespace` turns the wait off, and a crash can then undo calls
  that were answered.
- **Implementation complexity is several times larger.** Indirect-block walking,
  splitting and joining indirect blocks, the two sets of changes (section 5) and
  sweeping are all real code with real edge cases. The PoC fits in a day; this
  does not.
- **Sweeping is a background job that can go wrong.** A bug deletes live data.
  It must be conservative, restartable, and dry-runnable before it ever deletes.

---

## 13. Security note on content addressing

**In a plain filesystem**, a block's key is the SHA-256 of its contents. So anyone
who can list the bucket can test whether you store a *particular* file: hash the
candidate, look for the key. Against a shared or public bucket this is a
confirmation-of-file attack, and it is inherent to convergent addressing, not a
bug in this design. Anyone who can read the bucket can also read every file.

**In an encrypted filesystem**, names are keyed hashes and every block and
`fsinfo` are encrypted (section 3). Someone who reads the bucket without the key
learns no content, no file name, no attribute and no hash of plaintext. The same
content in two filesystems has two names, even with one key file, so
deduplication works only inside one filesystem. That is the trade.

Encryption does not hide or prevent these
([ADR 0062](adr/0062-client-side-encryption-derives-every-key-from-one-key-file-and-a-configuration-object-says-how-to-open-the-bucket.md)
§11):

- **Sizes, counts and times.** The size of an object that is not compressed shows
  the size of its plaintext. Objects that were written together show what one
  consistency point wrote. The length of a name that is added, removed or renamed shows, as the
  difference between two `dirent` blocks
  ([ADR 0066](adr/0066-a-directory-is-sorted-by-a-keyed-hash-and-cut-by-halving-so-equal-entries-give-an-equal-tree.md)
  §10).
- **How well data shrinks**, if the filesystem compresses. None does in v0.3. The size of a compressed block
  helps to tell what a file holds. If a file mixes a secret with text from outsiders, it can
  help them to guess the secret. So an encrypted filesystem compresses only if the operator
  asks for it at creation, after a warning
  ([ADR 0073](adr/0073-a-block-is-compressed-before-it-is-encrypted-and-each-body-says-how-it-is-stored.md)
  §6, §12).
- **A guess tested from inside.** Someone who can write files through the mount
  and also list the bucket can see whether a block they write was already there.
- **Rollback, deletion and withholding.** Someone who can write the bucket cannot
  forge a block or an `fsinfo`. They can put back an earlier `fsinfo`. A running
  mount refuses an `fsinfo` older than the one it holds, but a new mount does not
  notice. They can also remove objects.
- **A compromised host.** It holds the key and the plaintext.

Losing the key file loses the data.

---

## 14. Implementation order

Each phase is independently testable, and the existing NFS, RPC and store layers
carry over unchanged, with one exception — only `blobfs` is replaced. The exception is
the permits of a connection, which are new in `internal/sunrpc`. They limit how many
calls of one connection can wait for long (ADR 0068 §8, and part P4d of its §16). Until
the code of `blobfs` is removed, one conformance suite tests both backends against the
`vfs.FS` contract
([ADR 0061](adr/0061-the-foundations-of-v0-3-phases-1-to-4-on-format-3-no-block-deleted-and-migration-by-copy.md)
§10).

1. **Block layer.** Typed blocks, hashing, encryption, prefix routing, cache,
   bounded block knowledge, the upload decision and the fetch scheduler — section
   3's four rules, over opaque bodies
   ([ADR 0063](adr/0063-the-block-layer-checks-every-fetch-bounds-what-it-holds-and-decides-every-upload.md)).
   The indirect-block format belongs to phase 2, which is what keeps this phase
   independent of issue #18. The 64 KiB metadata block is confirmed by measurement
   before phase 2 merges.
   Test: round-trip every block type; verify data blocks never land in metadata;
   verify a body that does not hash to its key is rejected rather than served.
   ADR 0063 §15 has the whole list, and
   [ADR 0073](adr/0073-a-block-is-compressed-before-it-is-encrypted-and-each-body-says-how-it-is-stored.md)
   §16 the list for the block version, and for the compression of the next release.
2. **File trees.** Indirect walking over the span-carrying format of section 4,
   read/write/truncate at arbitrary offsets, sparse holes, growing and shrinking
   `depth`.
   Test: the writer, against a flat byte slice under random operation sequences,
   and each root against that of a second, simple builder, since equal bytes must
   give equal roots; the reader, also over trees whose chunks have adversarial
   sizes, since a reader must not be able to tell them apart.
   [ADR 0064](adr/0064-a-file-tree-is-a-doubling-grid-so-equal-bytes-give-an-equal-tree.md)
   §13 has the whole list.
3. **Inode file and directories.** Inode file as a regular file, `dirent`
   blocks in hash order, lookup through the index of ranges.
   Test: a million-entry directory; verify block touch counts, not just results.
   [ADR 0065](adr/0065-a-handle-is-a-number-and-a-random-generation-and-a-new-inode-goes-near-its-directory.md)
   §15 has the list for the inode file, and
   [ADR 0066](adr/0066-a-directory-is-sorted-by-a-keyed-hash-and-cut-by-halving-so-equal-entries-give-an-equal-tree.md)
   §12 that for directories.
4. **Consistency points.** The live and the sealed set, the old blocks that they hold,
   bottom-up hashing, upload before the swap, `fsinfo` CAS, group commit.
   Test: kill the process at each step; assert the mount is always consistent
   and never references a missing block.
   [ADR 0068](adr/0068-a-call-that-must-be-durable-waits-for-a-consistency-point-that-it-shares.md)
   §14 has the whole list, and its §16 the parts.
5. **Snapshots.** Root-inode table, `.snapshot` synthesis in LOOKUP.
   Test: snapshot, modify, confirm the snapshot is unchanged and shares blocks.
6. **Sweeper.** Mark from all roots, sweep with the age rule, dry-run mode,
   refusal when live roots cannot all be enumerated.
   Test: churn, sweep, assert nothing reachable was deleted — the one test that
   must never be flaky.

**Releases.** v0.3 ships phases 1 to 4, with client-side encryption designed
into phase 1, on bucket format 3. v0.4 ships phases 5 and 6
([ADR 0061](adr/0061-the-foundations-of-v0-3-phases-1-to-4-on-format-3-no-block-deleted-and-migration-by-copy.md)
§1). Compression, reading ahead and the local flash cache are not in v0.3. They come
with the next release.

Phases 1 to 4 are not strictly better than the PoC. They are better in commit
cost, memory, mount time and large directories (section 11). They are worse in
three ways:

- **Bucket growth.** The PoC prunes its old snapshots. v0.3 deletes no block, so
  every block that a consistency point supersedes, and every block of a deleted
  file, stays in the bucket until phase 6 exists. Section 15 gives the cost.
- **Cold reads of a small filesystem** (section 12).
- **Changes that a client sends one at a time** (section 12). A client that makes files one
  at a time gets about 12 to 21 calls per second, since namespace calls and SETATTR now
  wait. That number is derived from a measured time. Section 9 has its source, and
  `--async-namespace` turns the wait off.

Phases 5 and 6 are the features the PoC cannot have at all.

**Buckets in the PoC's format.** Releases from v0.1.0 write them, so users can
have them. This design neither mounts nor converts such a bucket. It refuses
one by name and writes nothing to it. A user copies the files into a new
bucket through two mounts
([ADR 0061](adr/0061-the-foundations-of-v0-3-phases-1-to-4-on-format-3-no-block-deleted-and-migration-by-copy.md)
§5, §6). So the object `root` never stays behind as a root pointer of format
version 1 or 2, which a PoC build would mount and write to
([ADR 0045](adr/0045-a-breaking-change-is-marked-and-an-unknown-format-is-refused.md)).

**Hard links come after phase 4, and are not in v0.3.** The repo owner decided
on 2026-12-12 that strata will support them (#14), and on 2026-12-17 that v0.3
does not (ADR 0061 §1). None of the phases above builds `LINK`, and it stays
refused until it is built. Whether it comes before or after phases 5 and 6 is
not decided. The format is ready for it: in section 4 a name is already
separate from its inode, and phase 3 writes the link count in every inode
record. So a hard link is one more directory entry and a higher count, which
one consistency point stores together. Deduplication and snapshots can do the
job of `rsync --link-dest`, but not what Maildir and package managers use hard
links for.

`LINK` needs an ADR of its own before it is built. That ADR decides:

- its `vfs.FS` method;
- its policy, which says who may link to what;
- its limit, the largest count a file may have;
- how it refuses a link to a directory. It must refuse one, because
  [ADR 0017](adr/0017-removing-a-directory-removes-its-inode.md) relies on a
  directory having one name;
- what `RENAME` and the sticky bit do with an entry whose object has another
  name, which
  [ADR 0026](adr/0026-in-a-sticky-directory-only-an-owner-removes-or-renames-an-entry.md)
  leaves open for the sticky bit.

---

## 15. Open questions

### At what scale?

*Decided.* The design is for up to 10^8 files and 1 PiB in one bucket, for
cloud-like storage patterns, with a weekly reclaim target. The repo owner
decided it on 2026-11-05, in these words: "It's not going to be a universal
fit-for-all filesystem. The most use cases will be cloud like storage patterns.
I think weekly target is fine here."
([ADR 0061](adr/0061-the-foundations-of-v0-3-phases-1-to-4-on-format-3-no-block-deleted-and-migration-by-copy.md)
§2). "Cloud-like" is read as files written whole and read back, rarely rewritten
in place, and more often larger than one chunk than not.

Every figure below is derived from the envelope, with fixed 1 MiB chunks and
full 64 KiB metadata blocks. None is measured. Sizes are before compression.

| At the envelope | Count | Read by a full mark |
|---|---|---|
| Data blocks, 1 PiB in 1 MiB chunks | 2^30, about 1.07 × 10^9 | no |
| Inode-file blocks, 256 inodes each | about 3.9 × 10^5, 25.6 GB | yes |
| The inode file's indirect blocks | 239 at level 0 and 1 at level 1 | yes |
| Indirect blocks of files and directories, *N* | about 0.66 × 10^6 if a few huge files hold the bytes; about 10^8 if most files are larger than one chunk | yes |
| `dirent` blocks | at least one for each directory whose entries have more than 96 bytes | no |

- **Depth.** The inode file has depth 2. A file of up to 1,638 MiB has depth 1 at
  most, one of up to about 2.05 TiB has depth 2 at most, and depth 3 covers about
  2.05 PiB (section 7). A sparse file can have a smaller depth.
- **Memory.** The inode file is 25.6 GB, so it is never resident in memory. The
  metadata cache holds the working set.
- **A full mark** makes about 0.4 × 10^6 + *N* GETs. A leaf's hash is read from
  its parent, so the mark fetches no data block and no `dirent` block. At a
  planning rate of 2,000 requests per second, which is unmeasured on the target
  cluster, that is:
  - about 9 minutes if a few huge files hold the bytes;
  - about 1.4 hours if 10^7 files are larger than one chunk;
  - about 14 hours if most files are, which is the cloud-like reading. The
    sweeper is sized against this end.
- **A full listing** is about 1.1 × 10^6 pages of 1,000 keys. Read in parallel
  across prefixes at the planning rate, it takes about 9 minutes. Read one page
  at a time, as `S3.List` reads today, at 50 to 100 ms a page, it takes about 15
  to 30 hours.
- **The mark set** holds up to about 1.2 × 10^9 hashes. As a Bloom filter at a 1%
  false-positive rate, 9.6 bits for each entry, that is about 1.5 GB.
- **Deletes** are not sized. AWS takes up to 1,000 keys in one multi-object
  delete. ECS before 3.8 handles one serially, and about 200 keys are suggested.

So whether a weekly sweep fits on ECS is not shown until the listing and delete
rates are measured there. That is a condition of the v0.4 sweeper ADR.

**What v0.3 keeps.** v0.3 deletes no block (ADR 0061 §3). The metadata that one
consistency point supersedes, when it holds one `CREATE` at the envelope:

| Superseded block | Size |
|---|---|
| The inode-file block that holds the new inode | 64 KiB |
| The inode-file block that holds the parent's inode, if it is another block | 0 or 64 KiB |
| The inode file's level-0 indirect blocks above them | 64 or 128 KiB |
| The inode file's level-1 block | about 11.7 KiB |
| The directory's `dirent` block | up to 64 KiB |
| The directory's index block above it, if it has more than one `dirent` block | up to 64 KiB |
| The directory's second index block, above about 1.7 million names | about 3 KiB at 10^8 names |
| **Total** | **about 0.2 to 0.4 MiB** |

The low end is a new inode in its parent's inode-file block, which section 4 tries
first. In a filesystem of a hundred files the total is about 70 KiB: one whole
inode-file block and one small `dirent` block. A client
that makes one namespace call at a time gets one consistency point for each
call. So an untar of 100,000 files can leave about 20 to 40 GB of superseded
metadata at the envelope. That counts one call for each file. Each COMMIT and each
SETATTR that waits makes a point too, unless calls of others share it (section 5). Data
that is deleted, truncated or written over is kept too.

### Does a read update atime?

No. `vfs.FS` states the rule for every backend: a call that only reads an object
leaves its atime as it was. If a read moved atime, it would no longer rewrite the
whole namespace, but reads would still cause consistency points. The inode record
has the field already, so nothing in the format depends on the rule.

### Still open

- **Which chunker?** *Narrowed.* The layout question is settled: references
  carry spans, so every reader is indifferent to where boundaries fall
  ([ADR 0001](adr/0001-file-trees-carry-chunk-spans.md)), and phase 2 of section
  14 is no longer blocked. What remains open is whether to cut on content rather
  than by byte count — issue #18 — which is an optimization and is held to #18's
  own bar: measured dedup ratios over a documented corpus, at parameters derived
  for object storage rather than borrowed from backup tools. Adopting it later
  replaces the chunker and the write path's re-chunking rule, and needs a writer of
  its own for the tree. A release without that writer must not write to such a
  bucket. So it also needs a new level of the filesystem (section 3), and an older
  release can still read it
  ([ADR 0064](adr/0064-a-file-tree-is-a-doubling-grid-so-equal-bytes-give-an-equal-tree.md)
  §3). It does not gate v0.3 (ADR 0061 §1).
- **Should the inode file be sparse?** *Decided, by
  [ADR 0065](adr/0065-a-handle-is-a-number-and-a-random-generation-and-a-new-inode-goes-near-its-directory.md)
  §6.* It is. The record of a freed inode becomes zero, and a block
  of the inode file that is all zero is a hole and costs nothing (section 4). v0.3
  stores no map of free numbers, neither an inode-map file as WAFL has (§3.2) nor a
  free list in `fsinfo`. It uses a number again only where it already sees the free
  record, and only after a stored consistency point holds the removal. So free records
  between scattered survivors stay behind if no file is made or removed near them.
  v0.4's mark reads every inode-file block, and can then find them for no extra
  request.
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

The rows of ADRs older than 0049, except 0046, write a flag with one dash, as
those ADRs do. A long flag now takes two, so read `-bucket` there as `--bucket`.

Where a row says that section 14 carries `internal/sunrpc` over unchanged, the permits that
section 14 names are the exception.

| ADR | Decision | Sections it constrains |
|---|---|---|
| [0001](adr/0001-file-trees-carry-chunk-spans.md) | File trees carry chunk spans; ADR 0064 replaces its packed shape and its chunker interface | 3, 4, 7, 14 |
| [0002](adr/0002-duplicate-request-cache.md) | A duplicate request cache, keyed per connection instance, replays the reply to a retransmitted non-idempotent call | none — it constrains `internal/sunrpc` and `internal/nfs`, which section 14 carries over unchanged |
| [0003](adr/0003-write-backpressure.md) | Buffered writes are bounded by a byte budget; a writer that has to wait performs the drain itself | 5, 9 — that a byte budget bounds the changes in memory; the drain and the rest bind only `internal/blobfs`, which section 14 replaces, and for the new backend ADR 0068 §8 and §9 say what is charged and how a call waits |
| [0004](adr/0004-chunk-cache-owns-its-bytes.md) | The chunk cache stores its own exact-length copy of each chunk, charges what it holds, and does not re-verify hits | 3 |
| [0005](adr/0005-read-takes-one-view-under-the-file-lock.md) | A read takes its view of a file — size, chunk references and the dirty bytes it needs — at one instant under the file's lock, and fetches chunks holding no lock | 7 — that a read takes one view at one instant and fetches after it; the file's lock is that of `internal/blobfs`, which section 14 replaces, and in the new backend the gate of ADR 0068 §2 takes its place |
| [0006](adr/0006-a-pending-trim-is-part-of-the-file.md) | A truncate that cannot shorten a stored chunk at once queues a trim that every read, write and flush honours and a later truncate can only lower; a flush applies it without buffering or charging it | none — it constrains `internal/blobfs`, which section 14 replaces |
| [0007](adr/0007-maximum-file-size.md) | A regular file is at most 2^20 chunks long; `vfs.FS.MaxFileSize` declares the limit, FSINFO advertises it, and a size or write past it is refused before anything is touched; in bucket format 3 the limit is 2^31 chunks (ADR 0064) | none — it constrains `internal/blobfs` and `internal/nfs`, and adds `MaxFileSize` to the `vfs.FS` contract, which the backend replacing `blobfs` (section 14) implements too |
| [0008](adr/0008-no-size-flag-wraps.md) | No size flag wraps: `cmd/strata` refuses a `-chunk-size` that a `uint32` cannot hold, and gives a `-cache` too large to express in bytes the largest bound there is | none — it constrains `cmd/strata` only |
| [0009](adr/0009-a-negative-commit-interval-is-refused.md) | A negative commit interval is refused before anything starts: `blobfs.New` refuses a negative `Config.CommitInterval` before it touches the store, and `cmd/strata` a negative `-commit-interval` before it opens the store; zero still selects the default | none — it constrains `internal/blobfs` and `cmd/strata` only |
| [0010](adr/0010-a-new-filesystem-is-never-owned-by-root-by-accident.md) | A new filesystem is never owned by root by accident: `cmd/strata` refuses a `-uid` or `-gid` that is neither −1 nor an id from 0 to 4294967294 before it opens the store, and −1 means the real uid or gid strata runs as, which it takes from `os.Getuid` and `os.Getgid` rather than the user database; no flag that `run` converts wraps | none — it constrains `cmd/strata` only |
| [0011](adr/0011-a-read-only-fs-writes-nothing-to-its-bucket.md) | A read-only FS writes nothing to its bucket: `blobfs.New` with `Config.ReadOnly` refuses a bucket that holds no root pointer, after reading it and before any write, where it used to create a filesystem, and reaches the store only through `store.ReadOnly`, so nothing a read-only `FS` does writes to the bucket | none — it constrains `internal/blobfs` only |
| [0012](adr/0012-a-commit-stores-a-truncate-whole-or-not-at-all.md) | A commit stores a truncate whole or not at all: a size change holds a commit gate for reading, and `Sync` holds it for writing while it flushes every file a truncate has cut into a stored chunk since that file's last flush, and then commits, so no commit pairs a truncate's size with bytes it removed | 5 — the rule on size changes in step 1; otherwise `internal/blobfs`, which section 14 replaces |
| [0013](adr/0013-data-integrity-protocols-are-specified-in-tla.md) | The commit protocol, the file data path, the NFS durability contract and the write budget are specified in TLA+ under `docs/tla` and checked by TLC; specs and Go share one vocabulary, `docs/vocabulary.md` | 5, 8, 14 — the consistency point of section 5 and the sweeper of section 8, phases 4 and 6 of section 14, are specified before their code; otherwise `docs/tla`, `docs/vocabulary.md` and the review of changes to traced code |
| [0014](adr/0014-state-machines-are-tables-and-permission-checks-are-policies.md) | State machines are explicit transition tables run by `internal/fsm`, and every check of what a caller may do is a pure policy in `internal/policy`, whose Unix rules reproduce today's checks; the mount mode becomes the first machine; ADR 0018 replaces its fixed scope for new and changed code | none — it constrains how `internal/blobfs`, `internal/sunrpc`, `internal/nfs` and `cmd/strata` express state and permission checks, and adds `internal/fsm` and `internal/policy`, which the backend replacing `blobfs` (section 14) can reuse |
| [0015](adr/0015-every-mount-command-carries-nosuid.md) | Every mount command strata prints, documents or scripts carries `nosuid` and `nodev`, since any local user can reach the server as any uid but root's, and as root's too under `-allow-root` (ADR 0043), and an impostor can bind the port if the mount outlives strata; `cmd/strata`'s `mountOptions` builds the printed one | none — it constrains `cmd/strata`, `scripts/`, `README.md`, the docs' mount commands and the `Cred` doc comment in `internal/sunrpc` |
| [0016](adr/0016-a-failed-accept-is-retried-or-ends-in-the-final-commit.md) | A temporary Accept error is retried with net/http's bounded backoff, and every way out of `run` once `New` has returned makes the final commit | none — it constrains `internal/sunrpc` and `cmd/strata`, which section 14 carries over unchanged |
| [0017](adr/0017-removing-a-directory-removes-its-inode.md) | Removing a directory's name removes the directory, whatever its count; every link-count change `unlink` and `Rename` make goes through one function; buckets earlier builds wrote are not repaired | 4 — the inode record's link count holds and changes as its §1 to §3 say; otherwise `internal/blobfs`, which section 14 replaces, and it adds to the `vfs.FS` contract that an object left with no name is gone, which the backend replacing `blobfs` implements too |
| [0018](adr/0018-state-machines-and-policies-are-a-standing-rule.md) | New and changed stateful code expresses its state as an explicit transition table run by `internal/fsm`, and every decision about whether a caller may do something is a pure policy in `internal/policy`, unless an ADR exempts the code, and the register `docs/adr/exemptions.md` lists every exemption; a security-relevant transition fires only once its policy permits it, in one hold that holds the lock serializing its machine exclusively | 14 — the code of every phase is new code under these rules; otherwise it constrains how every package expresses state and decisions about callers, and replaces ADR 0014's fixed scope |
| [0019](adr/0019-a-prune-pass-deletes-only-below-its-own-commit.md) | A prune pass deletes only snapshots whose keys sort below the one its commit swapped the root pointer to, keeping the newest `-snapshot-retention` of them, and never reads the root pointer, so the snapshot the root pointer names is never deleted; `prunable` in `internal/blobfs` is the one place that decides what a pass deletes | none — it constrains `internal/blobfs`, which section 14 replaces; the sweeper of section 8, specified before its code (ADR 0013), inherits the rule that nothing the active root names is deleted |
| [0020](adr/0020-a-mount-loads-the-root-pointer-and-its-etag-in-one-read.md) | A mount loads the root pointer and its ETag in one read: `loadOrInit` takes both from one store call, `GetWithETag`, never from a separate `Head`, so the ETag its first commit compare-and-swaps against is the ETag of the namespace it loaded, and a root pointer read that returns no ETag fails the mount | 5 — step 4's `If-Match` ETag, which the `fsinfo` load inherits; otherwise `internal/store`'s `Store` interface and `internal/blobfs`, which section 14 replaces |
| [0021](adr/0021-the-unconditional-root-write-needs-the-operators-opt-in.md) | The unconditional root write needs the operator's opt-in: a conditional write of the root pointer that the store answers with 501 fails the commit, and nothing more is written, unless the mount was started with `-allow-unconditional-root`, which restores the unconditional write and asserts a single writer; `-check` fails such a store without the flag and passes it with a caveat with it; `fallbackAllowed` in `internal/blobfs` is the one place that decides it | 2 — the note on where this runs; 5 — step 4's swap, whose `fsinfo` form inherits that no store reply grants an unconditional write; otherwise `internal/blobfs` and `cmd/strata` |
| [0022](adr/0022-a-failed-root-swap-is-settled-by-one-read-of-the-root-pointer.md) | A failed root-pointer swap is settled by one read of the root pointer, never taken for a second writer: a write of the root pointer whose reply did not establish its ETag leaves the mount's knowledge of it in doubt, a machine under `FS.mu`, and the mount writes the root pointer no further until one read shows it naming the attempt (adopted), the snapshot the namespace descends from (its ETag taken), or another writer's (diverged, with that writer named in the log); `classifyRoot` in `internal/blobfs` is the one place that decides it | 5 — step 4's failed CAS, whose `fsinfo` form inherits that divergence needs a positive showing from a read; otherwise `internal/blobfs`, which section 14 replaces |
| [0023](adr/0023-a-commit-seals-the-namespace-under-the-lock-and-uploads-outside-it.md) | A commit seals the namespace under the lock and runs its store calls outside it: `FS.mu` is held only to encode the namespace and to apply an outcome, the commit gate only until the seal, and `FS.commitMu` serialises commits; a commit's success clears the dirty flag only if nothing changed since the seal, which `FS.changes` counts, so a change made while a commit is in flight is in the next commit; the swap and ADR 0022's verdicts read nothing a change writes | 5 — steps 3 and 4 hold no namespace lock, and a later consistency point supersedes an earlier one; otherwise `internal/blobfs`, which section 14 replaces |
| [0024](adr/0024-every-namespace-change-is-marked-dirty-and-a-refused-setattr-makes-none.md) | Every change to the namespace is marked dirty in the hold that makes it: `SetAttr` asks `internal/policy` for every attribute it sets before it applies any, in one hold, and applies all of `sa` or none, which `vfs.FS.SetAttr` promises; a `Remove` or `Rmdir` of a directory entry that names no inode changes nothing, as a `Rename` of it does, and only a `Rename` onto it replaces it | none — it constrains `internal/blobfs`, which section 14 replaces, and adds to the `vfs.FS` contract that `SetAttr` applies all of `sa` or none, which the backend replacing `blobfs` implements too |
| [0025](adr/0025-a-files-owner-may-read-and-write-it-whatever-its-mode.md) | The owner of a regular file may read, write and truncate it whatever its mode, and a caller with execute permission may read one, as RFC 1813 §4.4 asks of a server that cannot see which files a client has open; `ACCESS` still reports what the mode bits give, so it and the operations differ by design; directories, symlinks and every other rule of `internal/policy` are as they were | none — it constrains three rows of `internal/policy`'s Unix rules, which the backend replacing `blobfs` (section 14) reuses |
| [0026](adr/0026-in-a-sticky-directory-only-an-owner-removes-or-renames-an-entry.md) | In a directory whose mode has the sticky bit, `Remove`, `Rmdir` and `Rename` take an entry's name away only for root, the directory's owner or that entry's owner, and otherwise answer `vfs.ErrPerm`, which is `NFS3ERR_PERM`; `internal/policy`'s `Request` describes the entry removed or moved and the entry replaced, so the rule stays a pure policy; `ACCESS` still reports the directory's mode alone | none — it constrains two rows of `internal/policy`'s Unix rules and its `Request`, which the backend replacing `blobfs` (section 14) reuses and fills, and how `internal/blobfs` builds those two requests, and adds to the `vfs.FS` contract who may take a name out of a directory, the sticky bit's rule included, and that a `Rename` of a directory onto a directory that has entries fails with `vfs.ErrNotEmpty`, which that backend implements too |
| [0027](adr/0027-access-grants-only-what-the-operations-allow.md) | `ACCESS` grants a bit only where the operations it names are allowed: `policy.AccessBits` asks the installed policy the operations' own requests, marked advisory so that a file's answer is still the mode's alone, and grants no change on a mount whose gate refuses one, a diverged mount as a read-only one; on a directory, LOOKUP needs search, and MODIFY, EXTEND and DELETE need write and search | none — it constrains `internal/policy`'s `AccessBits`, its `Request` and three rows of its Unix rules, which the backend replacing `blobfs` (section 14) reuses, and how `internal/blobfs` answers `Access`, and adds to the `vfs.FS` contract when `Access` grants each bit, which that backend implements too |
| [0028](adr/0028-a-group-asked-for-at-creation-is-applied-only-for-root-or-a-member.md) | A `Create`, `Mkdir` or `Symlink` gives its new object a group asked for only where `internal/policy` allows the `OpChgrp` that `SetAttr` asks for one, so only for root or a member of the group; any other group asked for is left unapplied, and the object is made in the caller's own group with the call succeeding, as a uid the caller may not give already is; every request a creation makes is asked before it changes anything | none — it constrains how `internal/blobfs` builds a new object, which section 14 replaces, and adds to the `vfs.FS` contract that a creation leaves unapplied an owner or group its caller may not give and does not fail for it, which the backend replacing `blobfs` implements too, asking the same requests |
| [0029](adr/0029-only-a-regular-file-is-read-written-or-given-a-size.md) | `Read`, `Write` and a `SetAttr` that sets a size are for a regular file: on a symbolic link, and on any other object that is neither a regular file nor a directory, each is refused with `vfs.ErrInval`, which is `NFS3ERR_INVAL`, by the three file rows of `internal/policy`'s Unix rules, before any permission is looked at and before anything is changed; `ACCESS` still reports such an object's permissions by its mode, and `READLINK` asks no policy | none — it constrains three rows of `internal/policy`'s Unix rules, which the backend replacing `blobfs` (section 14) reuses, and adds to the `vfs.FS` contract that `Read`, `Write` and a `SetAttr` that sets a size are for a regular file, failing with `vfs.ErrIsDir` given a directory and with `vfs.ErrInval` given any other object, which that backend implements too |
| [0030](adr/0030-a-guarded-setattr-compares-its-guard-where-it-applies-the-change.md) | A guarded `SETATTR`'s guard is part of `vfs.SetAttr`: `SetAttr` compares it with the object's ctime in the hold that applies the change, after every other check, and a mismatch is refused with `vfs.ErrNotSync`, which is `NFS3ERR_NOT_SYNC`, having changed nothing; the NFS handler makes no comparison of its own; `Create`, `Mkdir` and `Symlink` refuse a guard with `vfs.ErrInval`; the guard is a precondition of the operation, not a policy | none — it constrains `internal/blobfs`, which section 14 replaces, and `internal/nfs`, and adds the guard to the `vfs.FS` contract, which the backend replacing `blobfs` implements too |
| [0031](adr/0031-only-the-owner-or-root-sets-a-time-the-client-chooses.md) | `vfs.SetAttr` says how each time is set, as `sattr3`'s `time_how` does, so a backend can tell the server's time from one a client chose: only the owner or root may set a time the client chooses, or set one time alone, and anyone else is refused with `vfs.ErrPerm`, which is `NFS3ERR_PERM`; anyone with write permission by the mode may set both times to the server's, on a regular file or a directory, and is otherwise refused with `vfs.ErrAcces`, which is `NFS3ERR_ACCES`; the server's time is read in the hold that applies the change, equal to the ctime it gives; a `time_how` out of range is `GARBAGE_ARGS`; a creation applies no time | none — it constrains `internal/policy`'s `OpSetTimes` row and its `Request`, which the backend replacing `blobfs` (section 14) reuses, `internal/blobfs` and `internal/nfs`, and adds to the `vfs.FS` contract who may set which time and that a creation applies none, which that backend implements too |
| [0032](adr/0032-a-write-is-judged-in-the-hold-that-applies-it.md) | A write is judged in the hold that applies it: `Write` asks `internal/policy` for `OpWrite` before its wait, so a caller refused from the start never waits, and again in `bufferWrite`'s hold of `FS.mu` for writing after every wait, where that answer counts and a refusal changes nothing; bytes for new buffers are copied before that hold and into buffers already dirty after it, under the file's lock; `truncate` and `Read` already ask where their effect is, and the mount gate stays at stage A | none — it constrains `internal/blobfs`, which section 14 replaces, and adds to the `vfs.FS` contract that `Write` and `SetAttr` judge the caller against the object as it stands in the step that applies the change, which the backend replacing `blobfs` implements too |
| [0033](adr/0033-a-clean-shutdown-answers-no-call-after-its-final-commit.md) | A clean shutdown answers no call after its final commit: `sunrpc`'s `Shutdown` admits no record read after it begins, which is never executed or answered, waits up to 10 s for the calls it admitted, then closes every connection; `run` waits for the committer, which makes no commit of its own, and `blobfs`'s `FS.Close` makes the one final commit and closes the mount in one hold of `FS.commitMu`, after which nothing commits; the server, connection and mount-mode lifecycles run on `internal/fsm` tables, as `docs/tla/NfsDurability.tla` specifies | none — it constrains `internal/sunrpc` and `cmd/strata`, which section 14 carries over unchanged, and `internal/blobfs`, which it replaces |
| [0034](adr/0034-ci-runs-the-merge-bar-on-linux-and-macos.md) | CI runs the merge bar's Go commands on `linux/amd64` on every pull request and every push to `main`, and on `darwin/arm64` after every push to `main`, where a second workflow starts the run again if GitHub had no runner and opens an issue if it fails; it builds with the Go version `go.mod` declares, runs the live S3 suites and `-check` against a MinIO built from source at its last release, and runs TLC when `docs/tla/` or its runner changes; it mounts strata on `linux/amd64` with the command strata prints, restarts strata under the mount and runs the smoke test; the session's own merge bar stays, on a Mac, and before a release every job passes on GitHub on the release commit | none — it constrains `.github/workflows/`, which checks every phase of section 14 without changing what any phase builds |
| [0035](adr/0035-the-binary-names-the-build-that-made-it.md) | The binary names the build that made it: `strata -version` prints one line, `strata version=V commit=C dirty=D go=G`, read from Go's VCS stamping through `runtime/debug.ReadBuildInfo` with `unknown` for what a build does not record, and exits before any other flag is judged; every other run logs the same pairs as its first record, `starting`, at Info | none — it constrains `cmd/strata` only |
| [0036](adr/0036-bucket-names-a-whole-bucket-and-read-only-creates-nothing.md) | `-bucket` names a whole bucket, and `-read-only` creates and writes nothing: `cmd/strata` refuses an `s3://` spec with anything after the bucket name, a trailing slash included, and `-read-only` together with `-check`, before it opens the store; under `-read-only` a local directory is opened with `store.OpenLocal`, which creates nothing, and a missing one is refused | none — it constrains `cmd/strata` and adds `OpenLocal` to `internal/store`; key prefixes, if section 14 wants them, are a decision of their own |
| [0037](adr/0037-an-s3-error-is-reported-by-its-named-fields-never-its-body.md) | An S3 error is reported by its named fields, never by its body: `internal/store`'s `errorFor` shows the error document's code, message, region, endpoint, server time, resource and request IDs, each withheld whole if it holds one of the mount's credentials, `AWS4-HMAC-SHA256` or a character that is not printable, and bounded in length, and all of them withheld if those shown one after another spell a credential; a body that is not an S3 error document, and a listing that does not parse, are shown only by their length; the classification into `ErrNotFound`, `ErrPrecondition` and `ErrUnsupported` is unchanged, and no flag shows the raw body | none — it constrains `internal/store`, which section 14 carries over unchanged |
| [0038](adr/0038-a-snapshots-key-names-its-digest-and-a-mount-verifies-what-it-loads.md) | A snapshot's key names its digest, and a mount verifies what it loads: format version 2 ends every snapshot key in the SHA-256 of its stored bytes, after the epoch and the nonce, adds the filesystem id to the snapshot and an optional EXCLUSIVE-create verifier to a regular file's inode; a mount refuses a snapshot that does not hash to its key, a root pointer whose version and key disagree, and a snapshot whose version, epoch or filesystem id disagrees with the root pointer, with an error wrapping `blobfs.ErrNamespaceIntegrity` and nothing written; a format-1 root pointer is loaded unverified with a warning, and a writable mount's next commit upgrades the bucket; the probe and the reclaim read both versions | none — it constrains `internal/blobfs`, which section 14 replaces, bringing to its snapshots the rule of section 3 that fetching verifies metadata; `fsinfo`, which section 3 exempts from that rule, is left to its phase |
| [0039](adr/0039-a-filesystem-is-created-only-in-an-empty-bucket.md) | A filesystem is created only in an empty bucket: a writable `blobfs.New` that finds no root pointer lists the bucket once, `List(ctx, "", "", 1)`, and creates a filesystem only if that shows nothing; a bucket holding any object, a lost filesystem's snapshots included, or one that cannot be listed, is refused with nothing written, the first with an error wrapping `blobfs.ErrBucketNotEmpty` that names the object; there is no create flag; `store.Local` lists through a symbolic link at its root | none — it constrains `internal/blobfs`, which section 14 replaces, and `internal/store`'s `Local`; the redesign's first mount inherits the rule that a filesystem is created only where nothing else is |
| [0040](adr/0040-a-write-repairs-a-chunk-whose-fetch-failed-verification.md) | A write repairs a chunk whose fetch failed verification on the same mount: the known-chunk set becomes chunk knowledge, a keyed machine whose states are `Unknown`, `Known` and `Suspect`; a fetch that fails verification makes a hash `Suspect`, and only that mount's own successful upload clears it; `putChunk` uploads a `Suspect` hash with no `Head`; every upload replaces the cached copy through `chunkCache.replace`; a corrupt chunk the mount has not read is not repaired by a write, which the README documents | 3 |
| [0041](adr/0041-an-exclusive-create-stores-its-verifier-with-the-file.md) | An EXCLUSIVE create stores its verifier with the file: `vfs.FS` gains `CreateExclusive`, which makes a regular file holding the client's verifier, or answers a create of a name whose regular file holds an equal verifier with that file and changes nothing, and otherwise fails with `vfs.ErrExist`; the first `SetAttr` that sets something, or `Write` of at least one byte, clears the verifier; it is stored in the same change as the file and the create is not committed before its reply; `blobfs` keeps it in format 2's `"cv"`, with no format change | 4 — the inode record keeps the verifier in `inline` while the file is empty; otherwise `internal/blobfs`, which section 14 replaces, and `internal/nfs`, and it adds `CreateExclusive` to the `vfs.FS` contract, which the backend replacing `blobfs` implements too |
| [0042](adr/0042-a-namespace-change-is-answered-before-it-is-committed.md) | A namespace change is answered before it is committed, until the redesign, which strata mounts since part K9f of ADR 0069: `CREATE`, `MKDIR`, `SYMLINK`, `REMOVE`, `RMDIR`, `RENAME` and `SETATTR` are answered once the change is in memory, so a crash can undo what was answered within one commit interval plus one commit, and without limit while commits fail, which the README documents; the redesign answers the namespace procedures only after a consistency point that holds them, by group commit, with a flag that opts those procedures alone out of the wait, to which ADR 0068 adds `SETATTR` | 5, 9 — a namespace procedure waits for a consistency point; it also adds to the `vfs.FS` contract that a `Commit` that returns nil has made every earlier change durable, which the backend replacing `blobfs` (section 14) implements too |
| [0043](adr/0043-a-claim-to-be-root-is-squashed-unless-the-operator-allows-it.md) | A client's claim to be root is squashed unless the operator allows it: `policy.EffectiveCaller` replaces each uid, gid and supplementary gid of 0 in a call's credential with 65534, and `internal/nfs` asks it in the one place that makes a `vfs.Caller`, unless strata runs with `-allow-root`; peer credentials are not checked, so any local user can still claim any other uid, which the README says first | none — it constrains `internal/nfs` and `cmd/strata`, which section 14 carries over unchanged, and adds to `internal/policy`, which the backend replacing `blobfs` reuses |
| [0044](adr/0044-a-credential-past-rfc-5531s-bounds-is-refused-and-mount-keeps-no-table.md) | A credential or verifier past RFC 5531's bounds is refused: a body over 400 bytes, a machine name over 255 or more than 16 gids is answered `AUTH_BADCRED`, or `AUTH_BADVERF` for the verifier, before the call is executed; MOUNT keeps no table of clients, so `DUMP` answers an empty list and `UMNTALL` does nothing, and a mount path over 1024 bytes is `GARBAGE_ARGS` | none — it constrains `internal/sunrpc` and `internal/nfs`, which section 14 carries over unchanged |
| [0045](adr/0045-a-breaking-change-is-marked-and-an-unknown-format-is-refused.md) | A breaking change is marked, and an unknown bucket format is refused: any release may break the bucket format or a flag, and `CHANGES` marks it `BREAKING:`; any change to the format takes a new version number, or from format 3 on a new level, and a release refuses a format it does not know and writes nothing; it can at most read a filesystem of a level that it does not know; from format 3 on, every later release reads what an earlier one wrote (ADR 0067); nothing else is promised | 14 — what the redesign may do with a bucket in the PoC's format; otherwise `internal/blobfs`, which section 14 replaces, and `CHANGES` |
| [0046](adr/0046-admin-commands-read-the-bucket-and-never-write-it.md) | `strata info`, `strata snapshots` and `strata verify` read a bucket, mounted or not, through an interface that cannot write; `snapshots` judges each snapshot by its own key and bytes; `verify` reports each chunk of the current files, or with `--all` of every snapshot, that is missing, has the wrong size or, with `--contents`, the wrong bytes, with the files that use it, and tells damage (exit 3) from not knowing (exit 1); a breaking change to the commands' output or exit statuses is marked `BREAKING:` | 8 — a chunk is deleted only after every snapshot that names it is gone; otherwise `cmd/strata` and `internal/store`, which section 14 carries over unchanged, and `internal/blobfs`, which it replaces |
| [0047](adr/0047-a-name-that-is-not-valid-utf-8-is-refused.md) | A name or link target that is not valid UTF-8 is refused: `Create`, `CreateExclusive`, `Mkdir`, `Symlink` and `Rename` answer `vfs.ErrInval`, which is `NFS3ERR_INVAL`, for a name they would add, and `Symlink` for its target, since a snapshot's JSON would change the bytes; a call that only looks for such a name answers as for any absent one; the format stays version 2 | 4 — a `dirent` block and an inode record hold a name and a target as bytes; otherwise `internal/blobfs`, which section 14 replaces, and it adds the refusal to the `vfs.FS` contract, which the backend replacing `blobfs` implements too |
| [0048](adr/0048-a-write-stores-again-a-chunk-that-a-fetch-found-missing.md) | A write stores again a chunk that a fetch found missing: chunk knowledge gains the event `GetNotFound`, fired with verification on or off when a fetch finds no object, which makes a hash `Suspect` from every state, and a write of a `Suspect` hash uploads it with no `Head`; a mount that holds the hash `Known` and has not seen the loss still uploads nothing, and the README says to restart strata before files are restored | 3 |
| [0049](adr/0049-a-long-flag-takes-two-dashes-and-a-one-letter-flag-takes-one.md) | A long flag takes two dashes, and a one-letter flag takes one: `cmd/strata` reads its command line with `parseFlags`, over Go's `flag.FlagSet`; a long flag with one dash is refused with the right form in the error; the value of a letter is the next argument; a word that is not a flag, an empty value and a value that looks like a flag are refused; a command line refused before a bucket is opened exits with status 2, and a `--chunk-size` below `blobfs.MinChunkSize` is refused there too | none — it constrains `cmd/strata`, which section 14 carries over unchanged, and has `internal/blobfs` export the least chunk size |
| [0050](adr/0050-a-get-whose-body-breaks-off-is-tried-again.md) | A GET whose body breaks off is tried again: the S3 client reads the body of a `GET` inside the try, so a body that is cut or stalls counts towards the same four tries as a request with no reply; the bytes and the ETag come from one reply, and `List` fetches only the broken page again; a conditional write is still sent once | none — it constrains `internal/store`, which section 14 carries over unchanged |
| [0051](adr/0051-what-a-bucket-says-is-checked-before-it-is-used.md) | What a bucket says is checked before it is used: a listed key outside the prefix or start asked for is refused, and a prune pass deletes only snapshots; a read carries a size limit in its context; a snapshot may decompress to at most 64 MiB or 100 times its size, whichever is more; a chunk size, a chunk reference and an entry's name that no build could write are refused; an error at exit is one ASCII line; the commands find accidental damage, not a deliberate change | none — `internal/store` and `cmd/strata`, which section 14 carries over unchanged, and `internal/blobfs`, which it replaces; the replacement has to bound and check what it reads too |
| [0061](adr/0061-the-foundations-of-v0-3-phases-1-to-4-on-format-3-no-block-deleted-and-migration-by-copy.md) | v0.3 is phases 1 to 4 with client-side encryption, on bucket format 3; it deletes no block; it refuses a format-2 bucket by name, and users copy their files through two mounts; format 3 holds 16 retained roots, a window W of 24 hours, an empty snapshot table and the name `.snapshot` refused in the root directory, for v0.4; the owner's decisions of 2026-11-05 are recorded; the reclaim draft is harvested, and its open findings are the v0.4 sweeper's entry criteria | 11, 14, 15 — and, through the ADRs its §9 names, 3, 4, 5, 7, 9 and 13; 8 through the v0.4 sweeper ADR |
| [0062](adr/0062-client-side-encryption-derives-every-key-from-one-key-file-and-a-configuration-object-says-how-to-open-the-bucket.md) | A filesystem is plain or encrypted from its creation; every key comes from a 32-byte key file and the filesystem's random id through HKDF; each kind of block has its own name key, a block's name is the HMAC of its plaintext, and its body is AES-256-GCM with a zero nonce under a key derived from its kind and name; `fsinfo` is sealed under a key derived for each sealing from 32 random bytes, and bound to the configuration object; the create-only object `strata-config` holds the format, the mode, the largest chunk, the id and a check of the key; the operator's key decides the mode, never the bucket, through `policy.OpenFilesystem`; nothing is padded, and ADR 0073 adds the block version, and compression after v0.3 | 3, 13 — and 4, whose hashes are the names of section 3; ADRs 0063, 0064, 0066, 0067, 0070 and 0072 build on it |
| [0063](adr/0063-the-block-layer-checks-every-fetch-bounds-what-it-holds-and-decides-every-upload.md) | `internal/block` is the one way to a block: it verifies every fetch, with no option to turn that off; it refuses a body above its kind's largest size, and a metadata block decodes into at most 8 times its plaintext plus 4 KiB; the cache is keyed by kind and name, and metadata has a share of it; block knowledge is bounded, and a damaged block is never forgotten; `Store` alone decides to upload or to skip, with an unconditional `PUT` by default; concurrent fetches of a block share one `GET`, demand goes before prefetch, and memory is reserved before a `GET`; a local cache is never evidence that a block is in the bucket | 3, 5, 7, 14 — ADRs 0064 to 0072 build on it |
| [0064](adr/0064-a-file-tree-is-a-doubling-grid-so-equal-bytes-give-an-equal-tree.md) | A node of a file's tree covers the longest range whose entries fit in it, and the lengths of ranges double, so a sparse file has few nodes and a write to one chunk makes at most 9 new nodes, about 192 KiB; equal bytes give an equal tree; an all-zero chunk is a hole; an entry above level 0 also holds the `used`, the number of entries and the two ends of its child; a tree has at most 3 levels of nodes, and a file at most 2^31 chunks; each new tree is checked against the old tree and the change before it is stored; the `max-chunk` of a plain filesystem is at most 16 MiB; `internal/tree` reads, changes, checks and walks trees, holds no state and stores nothing | 3, 4, 5, 7, 8, 12, 14, 15 — ADRs 0065 to 0071 build on it |
| [0065](adr/0065-a-handle-is-a-number-and-a-random-generation-and-a-new-inode-goes-near-its-directory.md) | A handle is 17 bytes, a form, the inode number and a generation of 64 random bits; damage and a failed fetch never give a stale handle; a free record is zero, and its number is used again only where strata already sees it, and only after a stored consistency point holds the removal; every record is judged alone; a new inode goes into its directory's block, else into a block that the directory uses or freed records in, else into a shared or another known block with room, and only then into a new block; the inode file consists of whole blocks; its own record is only in `fsinfo` and holds the totals for FSSTAT; a directory's record holds its parent; every record has its creation time, and reserved space for the hash of a block of attributes, so a file of up to 108 bytes is inline; `internal/inode` holds the codec, the life of a record and the placement | 4, 15 — ADRs 0066 to 0070 build on it |
| [0066](adr/0066-a-directory-is-sorted-by-a-keyed-hash-and-cut-by-halving-so-equal-entries-give-an-equal-tree.md) | A directory is sorted by 56 bits of a keyed hash of the name, and an entry's cookie is that hash and 7 bits that tell equal hashes apart, so a cookie stays good after every change and the verifier is always zero; a leaf holds the longest range of the hash whose entries fit in 64 KiB, and an index block the longest range that touches at most 1,260 blocks below it, so equal entries give an equal tree; entries of up to 96 bytes together are in the record, which also holds their number; a lost block never looks like a missing name or an empty directory, and stops only the changes that need it; `.snapshot` in the root directory is refused with `vfs.ErrInval`; `internal/dir` reads, changes, checks and walks directories, holds no state and stores nothing | 3, 4, 5, 11, 12, 13, 14, 15 — ADRs 0067 to 0071 build on it |
| [0067](adr/0067-a-filesystem-has-a-level-that-only-rises-and-strata-create-writes-fsinfo-last.md) | `fsinfo` begins with the level of the filesystem, which one swap raises and nothing lowers, so a later release can add something with no new format and no copy; a release that finds a higher level than it knows can only read, and what it does not know is an error, never wrong data or damage; every later release reads every level; `fsinfo` holds the active root, the 16 roots before it, W, K, the counter of `change` and a reference of 256 bytes to a snapshot table outside it, and is at most 65,536 bytes; the upper 4 bits of byte 60 of an inode record are its version; `strata create` is the only way to make a filesystem, writes `strata-config` first and `fsinfo` last, and finishes an interrupted creation with `--resume`; a mount knows its own late write by a random writer id, and refuses an `fsinfo` with a lower epoch | 3, 4, 5, 6, 8, 15 — ADRs 0068 to 0073 build on it |
| [0068](adr/0068-a-call-that-must-be-durable-waits-for-a-consistency-point-that-it-shares.md) | A call that must be durable waits for a consistency point, which every waiting call shares: the namespace procedures, `SETATTR`, `COMMIT` and a stable `WRITE`, where `--async-namespace` opts out the first two; changes live in a live and a sealed set, and a write during a point copies a sealed chunk and never waits for the point; a call gets every old block that its point will need before it changes anything, so a lost block refuses the calls that need it, and a point fetches nothing and leaves nothing out; a set is as large as about 12 seconds of upload, within `--max-dirty`, of which 0 or less is refused; while the store does not answer, a call that has changed nothing gets `vfs.ErrJukebox` after 30 seconds, and one that has made a change gets `vfs.ErrIO` after 2 minutes, but a `COMMIT` or a stable `WRITE` gets `vfs.ErrJukebox`; a fault of strata in a point halts the mount, which then only reads | 5, 9, 11, 12, 14, 15 — ADRs 0069 and 0071 build on it, and ADR 0074 stands behind the interface of its §15 |
| [0069](adr/0069-the-new-backend-answers-each-call-from-one-view-and-a-read-waits-while-the-store-is-away.md) | `internal/bucketfs` is the first `vfs.FS` on format 3; each call answers from one view of the changes and the stored root under it; a read that cannot reach the store waits, by `vfs.ErrJukebox`, and only a missing or damaged block gives `vfs.ErrIO`; only a read that misses the cache takes a permit, and gives it back at its end; a listing keeps `max` exactly; the totals for FSSTAT follow each change in memory. Its second half is the cutover: a mount opens format 3 and creates nothing, `--cache 0` means no cache, `internal/blobfs` goes, and part K9f changes what a user sees; parts K10 to K12 are open | 4, 5, 14, 16 |
| [0070](adr/0070-strata-only-mounts-and-strata-admin-describes-and-checks-a-filesystem.md) | `strata` only mounts, and `create`, `info`, `check` and `test-store` are under `strata admin`; `check` reads one state of format 3, walks its files once, and compares the names of the chunks with a listing, or fetches them all; one number bounds its memory, and a listing is repeated if the names do not fit; a block that is gone is damage only if the newest state still names it, and else the check is incomplete; status 0 says that everything was looked at | 14 |
| [0073](adr/0073-a-block-is-compressed-before-it-is-encrypted-and-each-body-says-how-it-is-stored.md) | v0.3 has only the block versions 0 and 1 and compresses nothing, and the rest comes with the next release, at a level above 1. A block is named, then compressed with deflate, then encrypted; each stored body begins with its block version, one byte that describes the whole layout (0 regular, 1 encrypted, 2 compressed, 3 compressed and encrypted), so that another algorithm can come later; `strata-config` says which versions a filesystem can hold, and an encrypted one refuses a regular block; a compressed block's key also depends on a keyed hash of the exact bytes that are encrypted; `compression none` or `deflate` in `strata-config` is fixed at creation, `deflate` by default without encryption and `none` with it, with a warning before `deflate` in an encrypted filesystem; another method comes with a new block version and a new level, and a block version that a release does not know is newer, and not damage; an encrypted filesystem compresses only `data`; a block is compressed only if it saves an eighth, and is expanded and compared before it is stored; sizes that a user sees count bytes before compression | 3, 4, 13 — ADRs 0067, 0069, 0070 and 0072 build on it |
| [0074](adr/0074-a-write-cache-on-a-local-disk-is-reserved-in-fsinfo-and-only-its-holder-writes.md) | An optional write cache on a local disk comes right after v0.3, and its full design is still to come: a consistency point is stored on the disk first and uploaded behind the answer, so an answered call survives a crash of the machine if the disk survives; the client reserves the filesystem in `fsinfo` with a random id, and no other client writes while the reservation stands; it goes only when everything is in the bucket, or when an administrator removes it by a command and gives up what was not uploaded, after which the first client never writes its cached data; level 1 of format 3 has the reservation from the start, and v0.3 only refuses to write past one | 3, 9 |
| [0075](adr/0075-a-suite-outside-the-release-tests-strata-only-through-its-mount-point.md) | `mounttest/` is a Go module of its own that tests strata only through its mount point and is in no release; random histories of one process are compared with a model whose every rule names a document, and a case that no document settles is left out; each call has a time limit in a child process; after a crash nothing may be lost while the client lives, and after a lost client the state must be that of one moment, with all that was confirmed; builds with a fault, made from patches on a copy, must be found; the suite runs only where it is told that the machine may be lost | none — it constrains no code of strata, and tests what sections 4, 5 and 9 promise |
| [0077](adr/0077-a-create-that-opens-an-existing-file-is-judged-as-that-open.md) | A `CREATE` that is not exclusive and finds a regular file is judged by the mode of that file, as the open it stands for; its owner passes unless the call changes the size; the size is applied in the same step; search permission on the directory is enough, and any other object gives `EEXIST` | 4 |
