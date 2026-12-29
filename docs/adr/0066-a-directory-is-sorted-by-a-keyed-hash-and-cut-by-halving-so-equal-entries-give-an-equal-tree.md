# 0066. A directory is sorted by a keyed hash and cut by halving, so equal entries give an equal tree

**Status:** Accepted on 2026-12-24. The owner accepted the four recommendations of this ADR, O1 to
O4 (§13).
**Date:** 2026-12-24
**Revised:** 2026-12-24 — made exact after the code of `Group`, `Place`, `After`, `Walk` and `Splice`. §8, §9 and §11 settle
points that were open or had two readings: the order of the errors of `Splice`, which blocks it asks for together, what one
`*LostError` names, what `After` does not fetch, and how `Walk` gives an inline and an empty directory. §12 follows, and gains test 29. Assumption 21 is new. No byte of
the format, no limit and no decision of the owner changes.
**Revised:** 2026-12-24, second — made exact after the code of `Check`. §11 names the kind of block that is not in the list, limits what
`Check` fetches to a right new tree, and gives the order of its errors. Test 17 follows. No rule of the format changes.
**Revised:** 2026-12-24, third — for ADR 0067, which works out the details of O4. The owner's rules of 2026-12-24 put one level, which only
rises, in the place of the field of required features. Corrected in place: §5, §7, §8, §9, §11, §13, O4, and one bullet of *What this does not
decide*. §13, O1, gains a later note, and its own text stays. An older release can now mount an upgraded filesystem read-only, as long as it
can read record 1. A block of a version that this release does not know is no longer damage: its error matches `seal.ErrNewer`, and not
`ErrMalformed`. No byte of the format changes, and the quotations of the owner stay as they were. Two places of §11 came later, with part P1 of
ADR 0067: what `Splice` does with a lost block, and the list of what `Check` judges, which now names a listed block that does not decode.
**Revised:** 2026-12-25 — §10 no longer says that ADR 0073 is not accepted. Its answer stands: `dirent` blocks are not compressed.
**Revised:** 2026-12-27 — cross-references only, for ADR 0068, which meets the duties of §8 and §14. A point leaves no change out, and no
step is taken back. A call that needs a lost block, or that would make the tree too deep, gets its error before it changes anything. One duty of
§8 is replaced: after any other failure of `Splice` or `Check` the directory is not left out, and the mount stops writing (ADR 0068 §5). §8, §9, §11,
§14, Assumptions 14 and 15, two bullets of *Consequences* and one alternative say so where they stood. §8, §9 and §11 also say which
status changes: after a failure of the store, a call that changes something gets `vfs.ErrJukebox` and not `vfs.ErrIO`. ADR 0068 §13
also gives the package a new method, `Missing`, with its signature. Part P4b of that ADR writes it. No byte of the format, no code of
the package as it is and no decision of the owner changes.
**Revised:** 2026-12-28 — for ADR 0069, O9. After a failure of the store, a call that only reads gets `vfs.ErrJukebox` too (§9, §11). A
listing with attributes then fails as a whole, and does not leave them out (§5, §9). For a damaged parent, `..` is listed without them (§5).
No byte of the format changes.
**Revised:** 2026-12-29 — with the code of ADR 0069, part P7d. The memory of a listing in §5 is about twice what it said. §9 says which call gives
the entries before a bad block. §14 says that one of its tests cannot count what it asks for. No limit and no byte of the format changes.
**Issue:** #15 (phase 3)

## Context

**What forced a decision now.** Phase 3 of `docs/DESIGN.md` §14 builds directories. ADR 0061 §9
gives this ADR its scope: the `dirent` format, the order and its key, the index, the cookie, the
verifier, the name rules and the comment on `vfs.FS.ReadDir`. ADR 0064 §3 leaves the shape and the
writer of a directory's tree to this ADR. ADR 0065 §2 and §16 leave it 100 bytes of a directory's
record, the rule `Directory`, and what an entry without a sound record means.

**What binds this ADR.**

- **The owner's decisions.** Directories are in hash order, with hash cookies (ADR 0061 §2, item 6).
  The envelope is 10^8 files. v0.3 deletes no block. Most users encrypt, and store large files.
- **`.snapshot` is refused in the root directory** (ADR 0061 §7). This ADR picks the error.
- **An inode number in an entry has 64 bits**, and is from 2 to 2^39 − 1 (ADR 0065 §1). An entry
  needs no generation (its §16).
- **The parent is in the record** (ADR 0065 §9), so a directory stores no `.` and no `..`.
- **Names are bytes** (ADR 0047 §4). strata refuses to add one that is not valid UTF-8.
- **The input is hostile** (ADR 0063 §5). In a plain filesystem, whoever can write the bucket can
  make any block and name it correctly.
- **A metadata block has at most 65,536 bytes** of plaintext (ADR 0062 §12).

**What this constrains.** ADRs 0067 to 0071, and v0.4's snapshots, sweeper and replication (#266).
The normative text is in `docs/DESIGN.md` §3 and §4.

**Terms.** A *leaf* is a block of directory entries. A *node* is a block of the index above the
leaves. A *point* is a consistency point. *Ω* is the range of all hashes. Every size is a plaintext
size. A figure marked *D* is derived by hand, and nobody has measured it. One marked *S* comes from the
session's simulation of 2026-12-24. That program is not in the repository, and I did not run it.

## Decision

### 1. The order

**The hash of a name** is 56 bits of a keyed hash:

```
digest = HMAC-SHA-256(orderKey, name)         name is its bytes, with no terminator
hash   = the first 7 bytes of digest, big-endian; if that is 0, then 1
```

**`orderKey`** is one key for the whole filesystem:

| Mode | `orderKey` | Who can know it |
|---|---|---|
| Encrypted | `HKDF-Expand(PRK, "strata/3/dir-order", 32)`, a new row in the table of ADR 0062 §2 | Holders of the key file |
| Plain | `HMAC-SHA-256(id, "strata/3/dir-order")` | Everybody who can read `strata-config` |

**The cookie of an entry** is its place in the directory, and its key in the bucket:

```
bit 63     0
bits 62–7  hash
bits 6–0   c, from 0 to 127
```

- **Entries ascend by cookie.** No two entries of one directory have the same cookie.
- **`c` tells names with equal hashes apart.** A new name gets the lowest `c` that no entry with its
  hash has. The entry keeps its cookie for as long as the name exists in the directory.
- **A name that `RENAME` replaces keeps its cookie.** Only the number and the type of the entry
  change.
- **The least cookie is 128**, because no hash is 0. So 0, 1 and 2 are never the cookie of a real
  entry.
- **At most 128 names of one directory can have one hash.** A further one is refused with
  `vfs.ErrNoSpc`, and nothing changes.

**Why 7 bits for `c`, and not the 8 of the reclaim draft.** With 8, the cookie would use bit 63. Linux
keeps the cookie in a signed 64-bit position, and ext4 leaves that bit clear (*Sources*). Also,
128 of the longest entries have 34,944 bytes, so all names with one hash always fit in one leaf. 256
would not.

**How likely a collision is.** In one directory of 10^8 names, the expected number of pairs with one
hash is 0.07. In a million names it is 7 × 10^-6 (*D*). Three names with one hash do not occur by
chance.

**One key for the filesystem, and not one for each directory:**

- A rename of a directory changes none of its blocks.
- Two versions of a directory, in a snapshot or a replica, have one order. So they can be compared
  block by block.
- A key for each directory would hide nothing more. Two directories with equal names still have
  different blocks, because the inode numbers differ.

**What somebody can do who chooses names:**

| Who | What they can do | What it costs others |
|---|---|---|
| A client without the key | It sees the hash of each name that it makes, since the cookie holds it. With *T* creations it can keep names that share about log2(*T*) bits | Nothing. The tree stays correct, and only that directory gets smaller leaves |
| A client that knows `orderKey`, so one that can read a plain bucket | It computes hashes offline, and can put many names in one narrow range | The same. §3 bounds the damage |
| The same client, for any 129 names with one hash | About 2^61 computations (*D*) | Nothing. Only its own 129th name is refused |
| The same client, for 128 names with the hash of a name that it chose | About 2^63 computations (*D*) | Nobody can then create that one name in that directory, as long as the 128 are there. The client must be allowed to write in it |
| Who writes a plain bucket | Everything. §9 says what strata notices | |
| Who writes an encrypted bucket | Nothing here. A changed block does not open | |

So the key is not what keeps strata safe. The bounds of §3 and §9 hold for every choice of names. The
key keeps the order from being computed by those who cannot read the bucket.

### 2. The blocks

All integers are big-endian.

**An entry** has 18 bytes and the name:

| Offset | Size | Field | Value |
|---|---|---|---|
| 0 | 8 | `cookie` | §1 |
| 8 | 8 | `number` | The inode number, from 2 to 2^39 − 1 |
| 16 | 1 | `type` | 1, 2 or 5, as in the record |
| 17 | 1 | `length` | Of the name, from 1 to 255 |
| 18 | `length` | `name` | The bytes as they were sent |

So an entry has 19 to 273 bytes. With a name of 20 bytes it has 38.

- **`type` never goes out of date**, because no object changes its type (ADR 0065 §6). It lets a
  reader find the subdirectories without their records, and it shows an entry that names the wrong
  object.
- **The cookie is stored, and not computed at each read.** `c` cannot be computed. The stored hash
  also saves about 1,200 HMACs for each look into a leaf. It costs 8 bytes for each entry.

**A leaf** is a block of kind `dirent`:

| Offset | Size | Field | Value |
|---|---|---|---|
| 0 | 4 | `magic` | ASCII `SDIR` |
| 4 | 1 | `version` | 1 |
| 5 | 1 | `level` | 0 |
| 6 | 2 | `count` | The number of entries, at least 1 |
| 8 | 8 | `reserved` | Zero |
| 16 | | entries | Packed, at most 65,520 bytes together |

**A node** is a block of kind `indirect`, since it is an array of references:

| Offset | Size | Field | Value |
|---|---|---|---|
| 0 | 4 | `magic` | ASCII `SDIX` |
| 4 | 1 | `version` | 1 |
| 5 | 1 | `level` | 1 to 3. Its children are of the level below |
| 6 | 2 | `count` | The number of children, from 1 to 1,260 |
| 8 | 8 | `reserved` | Zero |
| 16 | 52 × `count` | children | Below |

A child has 52 bytes:

| Offset | Size | Field | Value |
|---|---|---|---|
| 0 | 32 | `name` | The child's name |
| 32 | 7 | `start` | The first hash of its range |
| 39 | 1 | `bits` | Its range has 2^`bits` hashes. From 0 to 56 |
| 40 | 2 | `nodes` | The number of children in it. 0 for a leaf |
| 42 | 6 | `bytes` | The bytes of all entries below it |
| 48 | 4 | `count` | The number of all entries below it |

- **Blocks are not padded.** 16 + 1,260 × 52 is exactly 65,536.
- **The last three fields let the writer decide without a fetch** if two blocks fit in one. They also
  let a reader check each block against its parent.
- **A node has a magic of its own.** So in a plain filesystem a node of a file cannot be taken for one.

**In the record** of a directory (ADR 0065 §2):

| Field | Value |
|---|---|
| `size`, `used` | Both the bytes of all entries, without headers |
| `depth` | The level of the top block. 0 if that is a leaf, or if there is no block |
| `root` | The name of the top block, or zero |
| `inline` 0–7 | The parent (ADR 0065 §9) |
| `inline` 8–11 | `count`, the number of entries |
| `inline` 12–107 | The entries themselves if they have at most 96 bytes, then zeros |

**A directory has one of four forms:**

| Form | `size` | `depth` | `root` | `inline` 12–107 |
|---|---|---|---|---|
| Empty | 0 | 0 | zero | zeros |
| Inline | 19 to 96 | 0 | zero | the entries, packed as in a leaf |
| Leaf | 97 to 65,520 | 0 | the leaf | zeros |
| Tree | above 65,520 | 1 to 3 | the top node | zeros |

- **An empty directory has only zeros here.** So the vector R1 of ADR 0065 stays valid.
- **Why the Inline form pays.** Directories with one to four short entries are common on the way to
  deeper ones. Each costs no object, and a cold path through it costs one `GET` less.
- **`bytes` counts entries and not blocks.** So it does not depend on where the leaves are cut.
- **At most 2^32 − 1 entries** fit in one directory, because `count` has 4 bytes. That is 43 times
  the envelope. A further name is refused with `vfs.ErrNoSpc`.

### 3. The tree

**A range** is the hashes from *j* × 2^*b* to (*j* + 1) × 2^*b* − 1, for a whole number *j* and *b*
from 0 to 56. Each range but the shortest has two *halves*, which are ranges too.

**Level 0.** A range *fits* if its entries have at most 65,520 bytes. A *cell* is a longest range that
fits and holds an entry. Each cell is one leaf.

**Level *n* above it.** A range fits if it touches at most 1,260 cells of level *n* − 1. A cell of level *n* is
a longest range that fits and holds an entry. Each cell is one node, with one child for each cell of level
*n* − 1 in it.

**The levels end** at the first one where Ω is a cell. Its block is the top block.

**This gives exactly one tree for each set of entries:**

- **A shorter range fits if a longer one around it does.** It has no more entries, and touches no more
  cells. So each entry is in exactly one longest range that fits.
- **A range always fits at the end.** A single hash has at most 128 entries, which have at most
  34,944 bytes.
- **No block depends on what the directory held before.** The one exception is `c`. If two names of a
  directory share a hash, the one that was added first has the lower `c`. By chance that needs a
  directory near the envelope (§1).

So two directories with the same entries, cookies included, have equal blocks. That gives a test: the
tree after any history must equal the tree that a simple second builder makes from the entries.

**A reader can check the whole shape from the nodes alone.** Take a node whose range is *R*, and look
at any range *X* in *R* that has children in it. Either *X* is the range of one child, or *X* does not
fit. One half of *X* can be without children, as when all names are in one narrow range. §9 makes this a
rule, so a block that is not in this shape is damage. No other shape is sound, and the writer never
meets one.

**The cost at the edge:**

- **A leaf that becomes too full is replaced by its halves.** That normally writes two leaves of half
  the size in place of one. The bytes are the same, plus one `PUT`.
- **Two halves that fit again become one leaf.** That is one leaf in place of one.
- **So a directory that goes up and down across an edge** writes for each change what any other change
  writes: one leaf's worth of bytes, and the nodes above. No rule of delay is needed.
- **In the simulation**, a name was added and removed at an edge 1,000 times. Each step wrote at most 2
  leaves and one node for each level, and 65,702 bytes at the first split (*S*).
- **All leaves of a directory split at about the same size**, because hashes are spread evenly. A leaf
  is then between half full and full, and 71.7% full on average over all sizes (*S*).
- **A removal never makes the tree deeper.** Each range then touches the same cells or fewer.
- **A join is not a choice.** If two halves fit in one block, one block is the only sound shape. So a removal can
  need a block that is beside its own. §8 says what happens if that one is lost.

**The worst that names can do** (*D*):

| | Normally | At most, for chosen names |
|---|---|---|
| Leaves after one name is added to a full leaf | 2 | 16. Each further leaf takes at least 19 of the 273 bytes that are too much. The simulation reached 15, with 66,822 bytes in all (*S*) |
| Nodes that one new name makes at a level | 1, or 2 if it splits | 16 |
| Siblings joined after one name is removed | 0 or 1 | 56 at a level, one for each doubling. All that are joined fit in one block |
| Leaves for the same bytes | 1 | about 56, one for each halving |

**The depth.** With spread hashes, `depth` 1 holds 1.70 million entries with names of 20 bytes, and no longer
1.75 million (*S*). `depth` 2 holds more than 10^9 (*D*). The 2^32 − 1 entries of §2 fit in `depth` 3 with the
longest names too. To need a fourth level, somebody must add more than 9 × 10^7 names that they chose for
it. The additions are then refused (§8).

### 4. What it costs

For names of 20 bytes, and for the directory alone. The leaves, the nodes and the bytes of one create are *S*, but
for 100 entries. All else is *D*. The records cost what ADR 0065 §7 says. For one `CREATE` at the envelope that is
143,038 bytes or more.

| Entries | 100 | 10^4 | 10^6 | 10^8 |
|---|---|---|---|---|
| Leaves | 1 | 8 | 1,024 | 65,536 |
| Bytes of a leaf, on average | 3,816 | 47,516 | 37,125 | 57,999 |
| Nodes, and `depth` | 0, 0 | 1, 1 | 1, 1 | 64 and 1, 2 |
| A cold lookup: `GET`s | 1 | 2 | 2 | 3 |
| A cold lookup: bytes | 3,816 | 47,948 | 90,389 | 114,607 |
| One create: blocks written | 1 | 2 | 2 | 3 |
| One create: bytes | 3,854 | 47,982 | 90,428 | 114,646 |
| 1,000 creates in one point: leaves | 1 | 8 | 638 | 992 |
| 1,000 creates in one point: bytes | 41,816 | 0.42 MB | 23.7 MB | 61 MB |
| Everything listed, without attributes: `GET`s | 1 | 9 | 1,025 | 65,601 |
| The same: bytes | 3,816 | 0.38 MB | 38 MB | 3.8 GB |

- **At other sizes**, one create writes 117,604 bytes at 1.7 million entries, just before `depth` 2, and 100,137 at 10^7
  (*S*). At 10^9 it is about 143 KB (*D*). Nobody has computed the most over all sizes.
- **One run of 1,000 creates** changed 641 leaves at 10^6 and 996 at 10^8 (*S*). The table has the expected numbers.
- **A delete of everything in one point writes no block of the directory.** Its record becomes that of
  an empty directory. The lookups read each leaf once.
- **A delete one at a time costs as much as the creates did.** A client that waits for each `REMOVE`
  gets one point for each. For 10^4 names that supersedes about 0.45 GB of leaves, which v0.3 keeps.
- **Hash order spreads the changes.** 1,000 new names in a directory of 10^6 change 638 leaves. In name
  order, names that follow each other would change one or two. That is the price of cookies that never
  move, and the owner has chosen it.

**A listing with attributes** also needs the record of each entry. The order of the hash is random
against the order of the inode file:

| Entries | 100 | 10^4 | 10^6 | 10^8 |
|---|---|---|---|---|
| Inode-file blocks, if the directory was filled alone | 1 | 40 | 3,907 | 390,625 |
| `GET`s if the cache can hold them all | 1 | 40 | 3,907 | does not happen |
| `GET`s if metadata has only its share of the cache | 1 | 40 | 738,780 (*S*) | 99.7% of the entries cost one (*S*) |

With the default `--cache` of 256 MiB, metadata always has 64 MiB. That is 1,020 blocks, or the records of
261,000 files. If no data is cached, it can use all 256 MiB, for about 1,044,000 files. Above that, almost
each entry can cost a `GET` of 64 KiB. The owner accepted these limits (§13, O2).

**These limits hold for a directory that was filled alone and changed little.** Else its records are in more
blocks, with records of other directories between them. For a large directory nobody has computed how many. In
the model of ADR 0065 §7, a directory of about 1,000 files is in 30.0 blocks at the start. It is in 17.0 to 24.5 after
200,000 changes, in 9.2 to 18.5 after 600,000, and in 107.1 in the worst row. If a large directory were as scattered as that row, the limits would be about 9,500 and 38,000 files
(*D*).

**The alternatives, for one create and for 1,000 in one point:**

| Shape | One create at 10^4 | at 10^6 | at 10^8 | 1,000 creates at 10^6 | `GET`s of a cold lookup at 10^6 and 10^8 | Equal entries give an equal tree |
|---|---|---|---|---|---|---|
| **This one, 64 KiB** | 48 KB | 90 KB | 115 KB | 23.7 MB | 2 and 3 | Yes |
| The same with blocks of 16 KiB | 13.6 KB (*S*) | 23.5 KB (*S*) | 41 KB | 8.5 MB | 3 and 4 | Yes |
| A B-tree that splits a full block in the middle | 46 KB | 89 KB | about 95 KB | about 26 MB | 2 and 3 | No |
| The same B-tree in name order, as the old §4 | 46 KB | 89 KB | about 95 KB | about 0.1 MB for names in sequence | 2 and 3 | No |

- **A smaller block writes less and asks more.** At 10^6 entries a listing is 4,104 `GET`s in place of
  1,025, for 4,087 leaves, 16 nodes and the top. One create saves 67 KB of about 230 KB, since the inode file costs the rest. §13, O1.
- **A B-tree saves nothing**, and its shape depends on the history. Then no simple builder can judge the
  writer, and equal directories can differ in every block.

### 5. Listing

**`vfs.FS.ReadDir` in the new backend:**

- **It returns the entries whose cookie is above the one it is given**, in ascending order. `.` has the
  cookie 1 and `..` has 2, and they come first. Both are made from the record.
- **So it does not matter if the entry of the cookie still exists**, and any number is a valid cookie.
  One that strata never issued gives the entries above it. If there is none, the reply is empty with
  `eof`.
- **The verifier is always zero, and the one that comes in is not looked at.** RFC 1813 §3.3.16 allows
  it: "Servers in which directory cookies are always valid are free to use zero as the verifier always."
- **It never returns `vfs.ErrBadCookie`.** On that error macOS ends the listing with no further entries and
  no error (*Sources*). A user would see a directory that is too short.

**Why nothing is repeated and nothing is left out.** An entry that is there from the start of the listing to
its end has one cookie all that time. Each call begins above the last cookie of the one before. So the entry
is returned once. Splits, joins, points and a restart change no cookie.

An entry that comes or goes during the listing can be in it or not. A name that is renamed during it can
appear under both names, or under neither. POSIX allows both.

**What clients do with a cookie**, as far as I could read it:

| Client | What its code does | What follows |
|---|---|---|
| Linux | It uses the cookie as the position of the open directory, unless the program has a 32-bit interface. Then it counts entries | Bit 63 must be clear, as it is |
| Linux | It notes if cookies ascend, and searches faster if they do | They ascend |
| macOS | A cookie whose upper 32 bits are zero can be a 64-bit one that was cut. Then it also accepts a match of the lower 32 bits | Only `.`, `..` and one entry in 2^31 have such a cookie. The lower 32 bits have 25 bits of the hash |
| FreeBSD | It sends the 64-bit cookie back as it came. On `NFS3ERR_BAD_COOKIE` it reads the directory again from the start | It never gets that error |

**A listing with attributes:**

- **Each entry gets its attributes and its handle.** strata leaves them out only for an object whose record
  is missing, damaged or newer, or does not match the entry (§9). The name is then listed without them, and the call
  succeeds. The same holds for `..`, if the record of the parent is lost, free or no directory (ADR 0069 §3). If the store cannot be reached,
  the whole call gives `vfs.ErrJukebox` (ADR 0069 §3, O9).
- **One call asks for at most 128 inode-file blocks.** When the next entry needs another one, the call returns
  what it has, and at least one entry. So a reply does not wait for thousands of fetches. The client goes on with
  the next call.
- **It holds at most 8 of these blocks at a time.** It takes all entries of the call first, so that each block is
  fetched once. As soon as a block is there, it copies the records that it needs, 256 bytes each, and lets go of the
  block. ADR 0063 (*Consequences*) asks this of every caller.
- **It answers from one page of `After`** (§11). It takes the next page only if nothing of the first is left to
  return.

**The memory of all listings.** One call holds at most 8 blocks, which are 512 KiB, one leaf of 64 KiB and its
entries, which are about 200 KiB (§9). For each entry it holds about 1.2 KiB until the answer is made: the view of the
object, the copied record, the attributes and the handle. ADR 0069 §3 has the sizes, which the compiler gave. For a page
of 3,448 entries that is about 4 MiB. Its reply is at most 1 MiB. Together that is less than 6 MiB. The server answers up
to 4,096 calls at once. If all of them were such listings and held their most at the same moment, that would be less than
24 GiB (*D*, from these sizes). About 3 GiB of it are blocks and pages, and the rest is entries and replies. The 1,024
changed names that ADR 0069 §3 lets a call add are not in this sum, and are about 1.2 MiB more for each call. If each
call held 128 blocks, the blocks alone would be 32 GiB.
Blocks that are still on their way are in the 64 MiB that the block layer allows for fetches.

**A mount of format 2 does not change.** `blobfs` keeps its order, its cookies and its verifier.

**Changes that no point has stored yet** are part of a listing. `After` (§11) returns the stored entries of a
range of cookies, and says where that range ends. The backend adds and removes its own changes in that
range. So the package needs no knowledge of them.

### 6. The contract of `ReadDir`

The comments on `vfs.FS.ReadDir` and `vfs.DirEntry` change **with this ADR**, because `blobfs` meets the new
text. They now say:

- a backend has one of two verifiers. One that is not zero changes when the set of names changes, and a cookie
  is good while it matches. If it is always zero, a cookie that was issued is good for good;
- a call that sends a zero verifier with a cookie is not refused for it. `blobfs` accepts that today;
- under both, a listing that reaches `eof` without an error has each entry that was there throughout exactly
  once;
- a backend that cannot read a part of a directory fails, and never returns a shorter listing as a whole one;
- with `plus`, an entry can lack `Attr` and `Handle` if the backend cannot read its object.

No test of the conformance suite has to change for it. §14 has the tests that ADR 0069 adds for the new backend.

### 7. Names

- **Names are equal only if their bytes are.** `a` and `A` are two names, and so are two Unicode forms of
  `é`.
- **A stored name has 1 to 255 bytes**, none of them `/` or NUL, and is not `.` or `..`. A stored name that
  is not valid UTF-8 is **not** damage, since ADR 0047 can be lifted later. strata still refuses to add one.

**A later filesystem with Windows names** must find `Readme` when a client asks for `README`. That needs a
hash of the *folded* name, so that all spellings are in one leaf. The blocks of §2 can stay as they are.
What it needs is this:

- The choice is made when the filesystem is created. All cookies depend on it.
- The filesystem records it, with the version of the folding table. A release that does not know it must refuse
  the mount.

So nothing is reserved here (§13, O3). ADR 0067 §2 and §3 have the mark: a level, a field, and a new version of each
directory's record. v0.3 cannot mount such a filesystem, not even read-only.

**v0.3 must refuse the mount of such a filesystem**, and ADR 0067 provides the refusal. `RuleHash` (§9) is no
substitute. A name that folding does not change has the same hash in both, so v0.3 would find it. It would not find
`README`, and a `CREATE` would add that name a second time.

**`.snapshot` in the root directory** is refused with `vfs.ErrInval`, which is `NFS3ERR_INVAL`:

- **It holds for** `Create`, `CreateExclusive`, `Mkdir`, `Symlink`, and the new name of `Rename`. Nothing
  changes. The bytes must be exactly `.snapshot`.
- **When it is judged.** Directly after the directory's handle is resolved, and before any permission. The
  other rules for names come first, since they need no handle.
- **Why `ErrInval`.** The name is not allowed there, whoever asks. ADR 0047 gives that error for a name that is
  not UTF-8. `ErrAcces` or `ErrPerm` would make a user try again as root. `ErrExist` would be false, since
  `LOOKUP` finds nothing.
- **It is no policy.** The answer is the same for every caller, as for the other rules on names.
- **`LOOKUP` of it** gives `vfs.ErrNoEnt`, as for any name that is not there. If a stored root directory holds
  the name all the same, that is not damage, and v0.3 lists it and can remove it.

### 8. Changes

**What one call changes.** Each row is one step, and a point stores it whole or not at all (ADR 0065 §10):

| Call | Entries | `count` (§2) | `nlink` of *D* and *E* | Records |
|---|---|---|---|---|
| `CREATE`, `SYMLINK` | One added to *D* | *D* + 1 | No change | *D*, the new object |
| `MKDIR` | One added to *D* | *D* + 1 | *D* + 1 | *D*, the new directory |
| `REMOVE` | One removed from *D* | *D* − 1 | No change | *D*, the object |
| `RMDIR` | One removed from *D* | *D* − 1 | *D* − 1 | *D*, the removed directory |
| `RENAME` inside *D* to a new name | One removed, one added | No change | No change | *D*, the moved object |
| `RENAME` inside *D* onto a name | One removed, one replaced | *D* − 1 | *D* − 1 if the replaced object is a directory | *D*, the moved object, the replaced one |
| `RENAME` from *D* to a new name in *E* | One removed from *D*, one added to *E* | *D* − 1, *E* + 1 | *D* − 1 and *E* + 1 if a directory moves | *D*, *E*, the moved object, with its new parent if it is a directory |
| `RENAME` from *D* onto a name in *E* | One removed from *D*, one replaced in *E* | *D* − 1 | *D* − 1 if a directory moves. *E* gains one and loses one, so no change | *D*, *E*, the moved object, with its new parent if it is a directory, the replaced one |

The `nlink` of the objects follows ADR 0065 §8. A directory only replaces a directory, so the last two `nlink` cells are
complete.

- **Each changed directory gets a new `mtime`, `ctime` and `change`** in that step, as the `vfs.FS` comment and
  ADR 0065 §8 say. A listing and a lookup change nothing.
- **A directory is empty if its `count` is 0**, with the changes that no point has stored yet. So `RMDIR` and a
  `RENAME` onto a directory read no block of it.
- **`Attr.Size` and `Attr.Used`** of a directory are both the bytes of its entries, with the unstored changes.
  An empty one has 0. No client may take it for more than a hint.
- **`used` of each directory counts in the total *bytes*** of ADR 0065 §3. The nodes do not count, as for a file.

**A `RENAME` that moves a directory into itself or below itself** fails with `vfs.ErrInval`, as `blobfs` does
today. The contract leaves the status open, and this ADR does not change that. ADR 0065 §9 gives the walk upward:
constant memory, an end also in a loop, and one move at a time.

**ADR 0068 §3 meets this in another way.** A call first gets every old block that `Splice` will need for its change, and `Missing`
judges the blocks and the depth. So the call gets the error, and has changed nothing: `vfs.ErrIO` for a lost block, `vfs.ErrNoSpc` for a
tree that would be too deep, and `vfs.ErrJukebox` after a failure of the store. At the point none of the three things below can still
stand in the way. If one does, it is a fault of strata, and the mount becomes `Halted` (ADR 0068 §5). The text from here to the end of
the list *What this demands* stays as the record of the duty, and says what `Splice` returns.

**When a point cannot store a change.** The calls are judged when they come, but the tree is made only at the point. Three
things can then stand in the way:

| What | Example | What `Splice` returns (§11) |
|---|---|---|
| A block on the way to a change is lost | The leaf of the new name was read when the call came, and is damaged now | `*LostError` with `Join` false, and the ranges of the lost blocks |
| A block that must be joined is lost | Two leaves are the halves of one range. One is lost. A `REMOVE` in the other one makes both fit in one block | `*LostError` with `Join` true, and the ranges that must become one block |
| The tree would be too deep | §3 | `ErrTooDeep` |

*Lost* means missing, damaged, or of a version that strata does not know (ADR 0067 §3). No other failure of a fetch is meant, since the
next point can succeed after one.

A check when the call comes cannot be enough, because a block can be lost later. So the point leaves out the changes that are
in the way, and calls `Splice` again with the others:

| After | It leaves out these changes of the directory |
|---|---|
| `Join` false | Every change in the ranges |
| `Join` true | Each change in the ranges that makes the directory smaller: a removal, or a shorter name in place of a longer one |
| `ErrTooDeep` | Each change that makes it larger |

- **This always lets the rest through.** Without the changes that make a range smaller, the range holds at least what it held
  before. It did not fit then, so it does not fit now, and nothing joins the lost block. In the same way, a tree without additions
  is not deeper than the old one.
- **A later try can give another `*LostError`**, since one error names only lost blocks of one level (§11). The point does the same again. Each
  error has a change in its ranges that the table leaves out, so no try repeats the one before.
- **What must be saved together with a change is left out with it:** the other half of a `RENAME`, the records, and all other
  changes of the same cookie. The rule of ADR 0065 §10 for moves of directories holds here too.
- **The point tries at most 8 times for one directory.** Leaving out one half of a `RENAME` can bring up another lost block. After the
  eighth try it leaves out all changes of that directory. In the session's model, with two directories, renames between them and up to
  3 lost blocks in each, the rest always got through after at most 6 tries (*S*).

**The steps that were left out wait**, as ADR 0065 §10 says. They stay in effect in memory, the next point tries them again, and a `Commit`
that covers one does not return nil. This ADR adds no other rule. A lost block does not come back by itself, so such a step can wait until a
restart. ADR 0068 judges if it can be taken back instead, and its call answered with an error. §14 says what that needs.

So a lost block keeps only those changes from being stored that need it. The changes of all others in the directory are stored. **What stays is
this:** beside a lost block, some names cannot be removed until it is repaired. Their range can shrink only down to the size of one block.

**What this demands of ADR 0068**, beside ADR 0065 §16:

- **Give a name its cookie in the hold that adds it.** The choice looks at all names with that hash: those in
  memory, those that a running point has sealed, and those in the stored root. The group must come from the current
  stored root.
- **Keep the changes of a directory by cookie**, each with what the stored root has there and what it is to have.
  A later change of the same cookie replaces the second part. A name that was added and removed since is then no
  change.
- **Refuse the name before anything changes** if its group has 128 entries, or if the directory has 2^32 − 1.
- **Hold no lock while a leaf is fetched**, and repeat the whole look-up after it.
- **Leave out single steps**, by the rules above. So keep the change of a directory's `nlink` for each step, and not only
  the sum.
- **If `Splice` or `Check` fails in any other way**, leave out the whole directory with its steps, and those that must be saved
  together with them. They wait for the next point.
- **Compare each new tree with `Check`** before the first block of it is stored.

### 9. Damage

**What an attacker can do.** In an encrypted filesystem, nobody without the key can make a block that opens. In a
plain one, whoever can write the bucket can make any tree. Such a person can also leave a name out of a correct
tree. No check can find that.

**The rules of a leaf.** The first six are judged in this order. Then the entries are judged from the first, each by
all rules from `RuleEntry` to `RuleDuplicate`. The last two come after the last entry:

| Rule | A leaf is refused if |
|---|---|
| `RuleLength` | its length is under 35 or over 65,536 |
| `RuleMagic` | the magic is not `SDIR` |
| `RuleVersion` | the version is not 1. This is not damage (ADR 0067 §3). A later version keeps the rules `RuleLength` and `RuleMagic` |
| `RuleLevel` | the level is not 0 |
| `RuleCount` | the count is 0, or more than the length can hold at 19 bytes for each entry |
| `RuleReserved` | one of the 8 reserved bytes is not zero |
| `RuleEntry` | an entry has a name of 0 bytes, or runs past the end of the block |
| `RuleCookie` | a cookie is below 128, or 2^63 or more |
| `RuleOrder` | a cookie is not above the one before it |
| `RuleRange` | the hash in a cookie is not in the range that the parent gave |
| `RuleNumber` | a number is 0, 1 or above 2^39 − 1 |
| `RuleType` | a type is not 1, 2 or 5 |
| `RuleName` | a name holds `/` or NUL, or is `.` or `..` |
| `RuleDuplicate` | a name equals an earlier one with the same hash |
| `RuleEnd` | bytes are left after the last entry |
| `RuleChild` | the bytes or the count are not what the parent or the record says |

**The rules of a node.** The first six are as above, with the magic `SDIX`, the level that the walk expects, a length of 68
to 65,536, and a count from 1 to 1,260 that gives exactly the length. Then each child is judged from the first, by the
next four. The last two come at the end:

| Rule | A node is refused if |
|---|---|
| `RuleHole` | the name of a child is zero |
| `RuleRange` | `bits` is above 56, `start` is not a multiple of 2^`bits`, or the range is not inside that of the node |
| `RuleOrder` | `start` is not above the one before it |
| `RuleSum` | `count` is 0, or `bytes` is not from 19 × `count` to 273 × `count`. Or above level 1, `nodes` is 0, above 1,260 or above `count`. Or at level 1, `nodes` is not 0, or `bytes` is above 65,520 |
| `RuleGrid` | the ranges are not in the shape of §3, by the test below. Or it is the top node, and has one child |
| `RuleChild` | the sums of `bytes` and `count`, or the number of children, are not what the parent or the record says |

**The test of `RuleGrid`** looks at a range *X* and the children in it. It begins with the node's own range:

1. If there is one child and its range is *X*, *X* is right.
2. Else, if the sums say that *X* fits, the node is damaged. At level 1, add the `bytes` and compare with 65,520. Above it, add
   the `nodes` and compare with 1,260.
3. Else, if the range of a child is *X*, or if *X* is a single hash, the node is damaged. Two of its children then overlap.
4. Split the children at the middle of *X*, by `start`. Test each half that has children. A half without children is right.

It looks at fewer than 72,000 ranges, since each child is in at most 57 of them. Its stack has at most 57 steps.

**The rules of a root**, in this order:

| Rule | A root is refused if |
|---|---|
| `RuleRootDepth` | `depth` is above 3 |
| `RuleRootSize` | `size` is not from 19 × `count` to 273 × `count` |
| `RuleRootShape` | `size`, `depth` and `root` have none of the forms of §2 |
| `RuleRootInline` | a byte that must be zero is not |

In the Inline form, the entries are then judged as those of a leaf, with Ω as the range, by the rules from `RuleEntry` to
`RuleEnd`.

**In the record**, the rule `Directory` of ADR 0065 §2 refuses a directory whose `used` is not its `size`, and one whose
root breaks a rule above. It stays the last rule. It judges `used` first, and `RecordError.Err` is then nil. Else `Err` is the error of
`CheckRoot`.

**The hash of a name** is checked by `RuleHash`. The rule needs the key, which the decoders do not have. So the readers judge it:

- **A listing and a walk** check every entry that they return. A wrong name in the same leaf, at or below the given cookie, is no error of that
  page.
- **A look at one name** (`Group`, §11) checks the entries that it returns, and the first and the last entry of the leaf. In the Inline form it
  checks all entries, which are at most five. That is about three HMACs, or about 3 µs for each look (*D*). A wrong key is found at the first
  look into any directory. If the first or the last entry is at a wrong place, every look at a name of that leaf fails with `vfs.ErrIO`.
- **What remains.** One entry can be at a wrong place in a leaf that is else right. A `LOOKUP` of its name then gives `vfs.ErrNoEnt`, and a
  `CREATE` adds the name a second time. The next listing fails there with `vfs.ErrIO`, and `verify` finds it. Only a fault of strata, or
  somebody who writes a plain bucket, can make such a leaf. Such a person can also leave the name out, which nothing finds.
- **Why not every entry at each look.** A full leaf of names with 20 bytes would need about 1,700 HMACs, or about 2 ms (*D*).

**An entry and its record.** Both must have been read in one hold, or from one stored root. If not, the call looks again:

| The record of the entry's number | `LOOKUP`, `RENAME` from or onto the name | `REMOVE`, `RMDIR` | A listing with attributes |
|---|---|---|---|
| Is used, and has the entry's type | go on | go on | gives the attributes |
| Is used, both are directories, and its parent is not this directory | `vfs.ErrIO` | `vfs.ErrIO` | gives the name without them |
| Is used, and has another type | `vfs.ErrIO` | `vfs.ErrIO` | gives the name without them |
| Is damaged or newer, or cannot be fetched | `vfs.ErrIO` | `vfs.ErrIO` | gives the name without them |
| Is free, or past the end of the file | `vfs.ErrIO` | takes the entry away, if both are from one stored root. Else `vfs.ErrIO` | gives the name without them |

`vfs.ErrIO` changes nothing here. If the record cannot be fetched because the store failed, every call of this table gets
`vfs.ErrJukebox`, and has changed nothing either (ADR 0068 §3; ADR 0069 §5, O9). For `LOOKUP` and a listing that is so since 2026-12-28.

- **The parent is compared** because a false entry could else name a directory that is somewhere else. A walk down the tree would then
  never end, and an `RMDIR` through the entry would free a live directory.
- **An entry without an object can be removed by a call that names it.** The entry names nothing, so nothing is lost. `REMOVE` takes an entry of
  type 1 or 5, and `RMDIR` one of type 2. Only *D* changes, and `RMDIR` takes 1 from its `nlink`, but not below 2. In a directory with the sticky bit,
  only its owner and root may do it, since the object has no owner. strata logs it.
- **An ordinary client does not get that far.** It first sends `LOOKUP`, which gives `vfs.ErrIO`, and then sends no `REMOVE`. So `rm -rf` stops there
  all the same. Only a program that sends `REMOVE` without a `LOOKUP` can use the rule, such as a tool for repair. `LOOKUP` cannot help: a handle
  needs a generation, and a free record has none. `vfs.ErrNoEnt` would hide the damage, and the directory above would still not be empty.
- **An entry with a damaged record stays**, as ADR 0065 §10 says. `rm -rf` cannot finish above it either until it is repaired.
- **A creation of a name that is there without a sound object** gives `vfs.ErrExist` where the name alone decides: `Mkdir`, `Symlink`, and
  `Create` with `excl`. `Create` without it and `CreateExclusive` need the object, and give `vfs.ErrIO`.
- **Two entries for one file are not noticed**, also not two in one directory for one subdirectory. After a removal through the one, the
  other names a free record. `verify` finds both, since it counts every `nlink` again.
- **An entry without an object is dangerous once its number is used again.** It then names a new, live object. If the type fits, a `LOOKUP` finds
  that object, and a `REMOVE` through the entry frees it, though another name holds it. For a directory the parent usually shows it, but not if the new
  one is in the same directory. So `verify` must report an entry without an object as urgent. §14 asks ADR 0068 not to give out such a number while
  strata knows of the entry.

**What each call answers if a block of the directory is damaged or missing, or of a version that strata does not know:**

| Call | Answer |
|---|---|
| `LOOKUP` | `vfs.ErrIO`, if the bad block is on the way to the hash of that name. All other names are found |
| `CREATE`, and a `RENAME` onto a name | The same, since strata cannot know if the name exists. All other names can be created and replaced |
| `REMOVE`, `RMDIR`, and a `RENAME` from a name | The same. Another name can be removed, unless the directory must then join the bad block. In that case the change is not stored (§8): the call gets `vfs.ErrIO` and changes nothing (ADR 0068 §3) |
| `READDIR` | The entries before the bad block, and then `vfs.ErrIO`. The call that needs the block gives no entries (ADR 0069 §3) |
| `RMDIR` of the directory itself | `vfs.ErrNotEmpty`, since the count is in the record |
| `GETATTR` | As for any directory |

So such a block never looks like a name that is not there, nor like an empty directory. The one entry at a wrong place, above, is
the exception.

**The bounds:**

| | At most |
|---|---|
| Fetches for one lookup | 4 |
| Fetches for one `After` | 7, since a node has no child without entries |
| Memory of a decoded leaf | 40 bytes for each entry and the text of the leaf once, about 3.2 times the plaintext |
| Memory of a decoded node | 72 bytes for each child of 52 |
| Comparisons for `RuleDuplicate` | 219,000 for each leaf, since a group has at most 128 entries |

**No block can be sound at two places.** A leaf holds its cookies, and a node holds the start of each child. So a few
objects cannot stand for a huge tree, as they can for a file. The time of a whole walk is bounded by the number of
stored objects, times 1,260.

**The rules of ADR 0063 §5.** Nothing is allocated from a number before it is compared with the length. The decoded form is
under 8 times the plaintext. The level goes down by one at each step, and a walk holds one block for each level. `Splice`
departs from the last one, as in ADR 0064 §8. What bounds it is the list of changes, and not the bucket.

### 10. What encryption shows

ADR 0062 §11 lists what somebody sees who reads the bucket without the key. For directories, in plain words:

- **The length of each new name.** One create replaces a leaf by one that is 18 bytes and the name longer. v0.3 keeps both,
  so their difference stays visible.
- **The length of a removed name**, in the same way, and of both names of a `RENAME`. If both are in one leaf, only the difference of
  their lengths shows.
- **If one point changes several names of one leaf**, only the sum shows.
- **About how many entries a directory has**, from the number and lengths of its leaves.
- **When a leaf splits**, from two leaves that together are as long as one that was there.
- **Not which name is where.** The leaves are in the order of a secret hash. Names, numbers and cookies are encrypted.
- **Nothing of a directory in the Inline form**, since its entries are in the inode file.

Padding would hide the lengths. The owner has decided that nothing is padded (ADR 0062 §11), and this ADR follows that.

**Compression.** ADR 0073 asks for one line on `dirent` blocks in a plain filesystem. They are not compressed. Nothing here
depends on that ADR.

### 11. The package

`internal/dir` imports `internal/block`, `internal/seal`, `internal/tree` and `internal/vfs`. From `internal/vfs` it uses only
`FileType`. From `internal/tree` it uses `Blocks`, `Block` and `Each`. `internal/inode` imports it, for the record. It logs nothing,
holds no state between calls and stores nothing.

```go
const (
	LeafBytes  = 65520 // bytes of entries in a leaf
	NodeMax    = 1260  // children of a node
	MaxDepth   = 3     // the largest level of a node
	InlineSize = 96    // bytes of entries that the record can hold
	GroupMax   = 128   // entries of one directory with one hash

	MaxEntries uint32 = 1<<32 - 1
	MaxNumber  uint64 = 1<<39 - 1 // as inode.MaxNumber
	LastCookie uint64 = 1<<63 - 1
)

// Hasher gives the order of names. A seal.Sealer is one.
type Hasher interface {
	DirHash(name string) uint64 // from 1 to 2^56-1 (§1)
}

type Entry struct {
	Cookie uint64
	Number uint64
	Type   vfs.FileType
	Name   string
}

func (e Entry) Size() int // 18 + len(e.Name), and 0 for the zero Entry

// Root is the part of a directory's record that describes its entries. It is
// comparable. The zero Root is an empty directory.
type Root struct {
	Size   uint64
	Count  uint32
	Depth  uint32
	Name   seal.Name
	Inline [InlineSize]byte
}

// CheckRoot returns a *MalformedError if r breaks a rule of §9.
func CheckRoot(r Root) error

// Range is the 2^Bits hashes from Start.
type Range struct {
	Start uint64
	Bits  uint8
}

// Whole is the range of all hashes: Range{0, 56}.
func Whole() Range

// Contains reports whether the hash in cookie is in r.
func (r Range) Contains(cookie uint64) bool

// Sum is what a parent says of a block below it. Nodes is 0 for a leaf.
type Sum struct {
	Nodes int
	Bytes uint64
	Count uint32
}

type Child struct {
	Name  seal.Name
	Range Range
	Sum   Sum
}

// Expect is what the walk knows of a block before it fetches it. For a top node
// Sum.Nodes is not judged, since the record does not hold it.
type Expect struct {
	Level int
	Range Range
	Top   bool
	Sum   Sum
}

// The decoders judge plaintext by §9. The error is a *MalformedError with a zero
// Ref, or ErrInvalid for an Expect that no block can meet. The result shares no
// memory with plaintext.
func DecodeLeaf(plaintext []byte, want Expect) ([]Entry, error)
func DecodeNode(plaintext []byte, want Expect) ([]Child, error)

// The encoders return ErrInvalid for what the decoder would refuse. r is the range
// of the block.
func EncodeLeaf(r Range, entries []Entry) ([]byte, error)
func EncodeNode(level int, r Range, top bool, children []Child) ([]byte, error)

// Dirs reads and changes directories. All its methods can run at the same time. No
// goroutine outlives the call that started it.
type Dirs struct{ /* unexported */ }

// New returns ErrInvalid for a nil argument.
func New(b tree.Blocks, h Hasher) (*Dirs, error)

// Group returns the stored entries that have the hash of name, ascending. Name is
// there if one of them has it. It judges RuleHash for them and for the first and
// the last entry of the leaf, or for all entries of an inline directory (§9). Each
// name in the result is a copy of its own, so a result that is kept keeps neither
// a block nor the text of a leaf alive.
func (d *Dirs) Group(ctx context.Context, r Root, name string) ([]Entry, error)

// Place returns the cookie of a new name. group is every entry that has its hash
// now, in any order. It returns ErrFull for a group of GroupMax, and ErrInvalid if
// group has the name, another hash, or one cookie twice, also if it is full. It does
// not judge name by §7.
func (d *Dirs) Place(name string, group []Entry) (uint64, error)

// Page is the stored entries of a range of cookies: all those above the cookie
// that After was given, up to Through. Through is LastCookie if no leaf comes after
// the one of the page, if Entries is empty, and for an inline directory. Else it is
// the last cookie of that leaf's range.
type Page struct {
	Entries []Entry
	Through uint64
}

// After returns the first page above cookie. Its Entries are empty only if no
// stored entry is above cookie. Any cookie is valid. After judges the root, and then
// fetches no block whose range ends at or before cookie: nothing in it can be above,
// so damage there is no error of this call. A cookie from LastCookie on costs no
// fetch.
func (d *Dirs) After(ctx context.Context, r Root, cookie uint64) (Page, error)

// Change is what one cookie holds in the old directory, and what it is to hold. The
// zero Entry is nothing.
type Change struct {
	Cookie   uint64
	Old, New Entry
}

func (c Change) Shrinks() bool // New.Size() < Old.Size()
func (c Change) Grows() bool   // New.Size() > Old.Size()

// Splice returns the root of the directory after the changes, and the blocks to
// store, children first. It stores nothing. The changes ascend by Cookie. If blocks
// that it needs are lost, the error is a *LostError. §8 says what the caller does
// then.
func (d *Dirs) Splice(ctx context.Context, old Root, changes []Change) (Root, []tree.Block, error)

// Check returns ErrMismatch unless next, with blocks, is old after the changes. It
// shares no code with Splice but the codec.
func (d *Dirs) Check(ctx context.Context, old Root, changes []Change, next Root, blocks []tree.Block) error

// Item is one thing that Walk meets.
type Item struct {
	Ref     block.Ref // the zero Ref for an inline directory
	Level   int       // 0 for a leaf
	Range   Range
	Sum     Sum
	Entries []Entry // of a leaf that was read, or of an inline directory
	Err     error
}

// Walk calls visit for each block, in ascending order, a node before what is below it.
func (d *Dirs) Walk(ctx context.Context, r Root, visit func(Item) (descend bool, err error)) error

var (
	ErrMalformed = errors.New("malformed directory") // wrapped by every *MalformedError but one with RuleVersion
	ErrFull      = errors.New("no room for another entry in the directory")
	ErrTooDeep   = errors.New("the tree of the directory would be too deep")
	ErrConflict  = errors.New("the directory does not hold what the change expects")
	ErrMismatch  = errors.New("the new directory does not match the change")
	ErrInvalid   = errors.New("invalid argument")
)

// MalformedError says which rule of §9 a block or a root breaks. For RuleVersion it
// wraps seal.ErrNewer and not ErrMalformed, and its text is that of ADR 0067 §3.
type MalformedError struct {
	Ref     block.Ref // the zero Ref for a root, and from the decoders
	Rule    Rule
	Version uint8 // what the block says, for RuleVersion. Else 0
}

// LostError is Splice's error for blocks that are missing or damaged, or of a version
// that strata does not know. Such a block gives an error that matches
// block.ErrMissing, block.ErrDamaged, ErrMalformed or seal.ErrNewer.
type LostError struct {
	// Join is false if the blocks are on the way to a change. Ranges are then
	// their own. It is true if the smaller directory must join them, or needs
	// what they hold. Ranges are then twice as long, each a block's own range and
	// the half beside it. For false sums that would reach the root, and that no
	// other need has found, Ranges is Ω.
	Join   bool
	Ranges []Range // ascending, and none inside another
	Err    error   // that of the lost block with the lowest range
}

func (e *LostError) Error() string
func (e *LostError) Unwrap() error // Err
```

**`Rule`** is a `uint8`, from 1 in this order: `RuleLength`, `RuleMagic`, `RuleVersion`, `RuleLevel`, `RuleCount`, `RuleReserved`,
`RuleEntry`, `RuleCookie`, `RuleOrder`, `RuleRange`, `RuleNumber`, `RuleType`, `RuleName`, `RuleDuplicate`, `RuleEnd`, `RuleHole`,
`RuleSum`, `RuleGrid`, `RuleChild`, `RuleHash`, `RuleRootDepth`, `RuleRootSize`, `RuleRootShape`, `RuleRootInline`. `String` and
`MalformedError.Error` follow ADR 0064 §12, with `malformed directory` in place of `malformed tree`.

**`Splice`:**

1. It checks the root and the changes, before any fetch. `ErrInvalid` is for changes that do not ascend, for a change whose
   `Old` and `New` are equal, for an entry that §9 refuses, for a cookie that is not that of its entry or not the hash of its name, and for no
   changes at all.
2. It fetches the nodes and leaves on the way to each changed cookie, level by level, at most 8 at a time. All of them come before step 3. So a lost
   block on the way gives `*LostError` also if another change conflicts.
3. It compares each `Old` with what the leaf holds. A difference is `ErrConflict`. So is a name that would then be there twice. After that, it returns
   `ErrFull` if the count would pass `MaxEntries`. Both come before any fetch of step 4.
4. It makes the cells of each level again, from the leaves up, and for each range it works out the two halves first. The sums in the nodes say
   which blocks it needs beside those of step 2. The next paragraphs have the rule.
5. It returns `ErrTooDeep` as soon as it is certain that a level 4 would be needed. That can be before or after a fetch of step 4. So if a block of step 4
   is lost too, either error can come, and no test may ask for one of them.

An unchanged block is not in the list. Each `Ref` is in it once. After an error, the root is zero and the list is empty.

**What `Splice` fetches beside the way to a change.** Take a block with no change in its own range. A removal beside it can make a longer range
fit at its level:

| The block | What happens to it | Is it fetched |
|---|---|---|
| A leaf, and the longer range holds other entries too | It is joined with others | Yes |
| A leaf, and the longer range holds nothing else | Only its range grows. It keeps its bytes and its name | No |
| A leaf that holds all that is left of the directory, in at most 96 bytes | The directory gets the Inline form (§2), so the entries go into the record | Yes |
| A node with two or more children, and the longer range holds other children too | It is joined with others | Yes |
| A node with two or more children, and the longer range holds nothing else | Only its range grows. It keeps its bytes and its name | No |
| A node with one child | The child's range grows too, or the child is joined. So the node changes, or is needed no more | **Yes**, for the name and the sums of the child |
| A node with two or more children and at most 65,520 bytes, in a new tree that has nodes and at most 65,520 bytes in all | No sound tree has it, since Ω would fit in a leaf. So its sums are false, or some below it | **Yes**, to find the fault |

- **Why a node with one child is different.** A node does not hold its own range, but it holds those of its children. An only child has the same range
  as its node. If the node stayed as it is, the child would have too short a range, and `RuleGrid` would refuse the node.
- **How the sums show it.** `nodes` is 1 in the child of the parent that names the node. If no longer range fits at its level, the node is
  not fetched.
- **An example.** With at most 2 children for a node, the lower half of Ω is one leaf *A* below a node *N1* with one child. The upper half is two leaves
  below a node *N2*. One batch empties the upper half. Now Ω fits at level 0, and the root must name *A*. Only *N1* has that name. So
  `Splice` fetches *N1*, and not *A*.
- **Nodes with one child can be above each other.** Then the sums say only that the highest one is needed. It names the next one, so they are fetched
  one after the other, from the highest level down.
- **What an unread node counts.** Whether a longer range fits at a lower level can depend on what a node with one child holds. Until that node is read,
  it counts as at least one block of each level below it. If the longer range can then still fit, it also fits at the level of the node, so the
  table asks for the node anyway.
- **What is known at once.** An unread leaf hides nothing, and nor does an unread node with two or more children. The sums give what a joined block will
  hold, before anything is read. `Splice` goes on from there to the longer ranges. So if one join lies inside another, and the blocks of both are of
  one level, one fetch gets them all.
- **What is hidden.** Only an unread node with one child hides a need. Take the range that needs this node. Until the node is read, `Splice` does not ask
  for what that range needs at a lower level, nor for anything that only a longer range around it needs.
- **The highest level goes first**, if needs of more than one level are known. After each fetch, `Splice` works out the needs again. The leaves that a
  node shows to be needed are then in one fetch with those that were known before.
- **False sums must not reach the record.** `RuleSum` accepts the false sums of the last row, because it would else refuse the whole parent, with all its
  other children. Below a node they do no new harm. In a root, `CheckRoot` would refuse them. A new tree with nodes and at most 65,520 bytes always
  holds such an unread node. So when nothing else is needed, `Splice` fetches the one with the lowest range, and looks again. It meets the fault
  after at most two of them, and never returns that root.
- **The error for a node that is fetched only for this** is a `*LostError` with `Join` true, and Ω as its only range. The new directory would have to be
  one leaf, and the change that made it so small can be in any part of Ω. The old one had more than 65,520 bytes, so without the changes that shrink it
  the case does not come again.
- **Another need can come first**, and `Ranges` is then twice the node's own range, as for every other block. That is so if a join needs the node. It is
  also so if the new directory has at most 96 bytes, since `Splice` then asks for every unread block of the new tree. The doubled range holds a change
  that shrinks in this case too. `RuleGrid` in a node above shows that it had more than 1,260 cells, each of at least 19 bytes, or for a leaf more
  than 65,520 bytes. Now it has at most 96.
- **The session's model** (*S*) had a writer that knows only what it fetched, with small limits. It gave the tree of the builder in all of 34,931
  random cases, and fetched exactly the blocks of this table. 4,110 cases had a node with one child to fetch. In trees of up to 6 levels that needed the
  halves of a range worked out first. With at most 3 levels of nodes, as here, a writer without that order was exact too, in 21,543 cases.

**What `Splice` does with a lost block.** It fetches the blocks of one level together. If some are missing, damaged or of a version that strata does not know
(ADR 0067 §3), it still fetches the others of that level, and then returns one `*LostError` with all their ranges. A failure of another kind ends the call at
once and passes unchanged, as ADR 0064 §12 says.
These lost blocks are not in that error, and can come in the error of a later call (§8):

- one of a lower level;
- one that a join needs, if the error is for blocks on the way to a change;
- one whose need is hidden by a node with one child, as above.

**`Check`** walks both trees side by side, with one block for each level of each. It takes the new blocks from the list, and never asks the bucket for one
that the old tree does not name. It compares the entries with those of the old tree after the changes. It may skip a block only if all of this holds:

1. Both trees have it at the same level, with the same name and the same sums. If it is the top block of the new tree, the root gives no number of
   children. The number that the old tree gives then counts.
2. The range is the same. Or the new range is longer, and the block is a leaf or a node with at least two children. The rest of the longer range is
   then compared as everything else is, and must be empty in the new tree.
3. No change is in the range that it has in the old tree. The old top block has all changes in its range, and `Check` refuses an empty list of changes. So
   the old top block is never skipped.

At the end, every change must have been met. A child that is not skipped is judged against the sums that its new parent gives. So a wrong sum of an
unchanged child is found by point 1, also if a second wrong sum in the same node hides it from the total.

**A block with a shorter range is not in the list**, although `Check` cannot skip it. Say that a full leaf splits because a name goes into a part of its range that is empty.
The other part then holds all that the leaf held. It has the old bytes and the old name, but a shorter range, so `Splice` does not list it. A full node
splits in the same way. The change is in the range of the old block, so `Check` has that block open. It judges the old bytes again, for the new range
and the new sums, and fetches nothing. Any other block that is not skipped and not in the list is `ErrMismatch`.

**What `Check` judges before any fetch**, in this order:

1. `next`. If `CheckRoot` refuses it, the error is `ErrMismatch`. Point 1 skips a block with equal sums, so false sums that the old tree already has would
   else pass.
2. The old root. The error is its `*MalformedError`.
3. The changes, by step 1 of `Splice`. The error is `ErrInvalid`.
4. The list. One `Ref` that is there twice is `ErrMismatch`.

**If the old directory does not hold the `Old` of a change**, the error is `ErrMismatch`, and not `ErrConflict`. `Splice` has already compared them, so here it is a
fault of strata.

**`Check` judges the list too.** Each of these is `ErrMismatch`:

- one `Ref` that is in the list twice, also with equal bytes;
- a block that does not decode as what the new tree says of it, also one of a version that strata does not know (ADR 0067 §3). strata made the list, so this is
  its own fault, and says nothing about the bucket. ADR 0064 §12 has the same rule for the tree of a file;
- a block whose bytes do not have the name in its `Ref`. `Check` computes the name of each block of the list that it opens, leaves included, after it has
  decoded the block;
- a block of the list that the new tree does not need, so that `Check` never opened it.

The name matters because the block layer stores nothing for a name that it knows (ADR 0063). A changed leaf under its old name would then be lost without an
error.

**If the new tree and the list are right, `Check` asks the bucket only for blocks that `Splice` fetched too.** Else a lost block that no change needs could stop
a sound tree. That is why point 2 does not open a block whose range only grew. For a wrong new tree, `Check` can fetch another block of the old tree
before it finds the fault. If that block is lost, its error comes in place of `ErrMismatch`. The new tree is refused in both cases.

**`Walk`** gives each item first without its content. If `visit` returns `descend`, a node is fetched and what is below it follows. A leaf
is fetched, and the item comes again with `Entries`. If the block is bad, the item comes again with `Err`, and the walk goes on after
its range if `visit` returns nil. A leaf with a wrong name is bad as a whole. When an item comes again, `descend` is not looked at. An inline directory gives
an item as a leaf does, first without `Entries` and then with them or with `Err`, but nothing is fetched. An empty directory gives no item, and `Walk`
returns nil, also if `ctx` has ended. The mark of v0.4 returns false for leaves, so it fetches none. The rules for `ctx`, for
`block.ErrClosed` and for an error of `visit` are those of ADR 0064 §11.

**Errors and panics** follow ADR 0064 §12: an error of `Fetch` or `Name` passes unchanged, and the first failure in time ends a call. `*LostError` is the
one exception, and only `Splice` makes it. `Check` returns the plain error.

**What other packages must give:**

| Package | What |
|---|---|
| `internal/seal` | `DirHash(name string) uint64` in `Sealer`, for both modes. `orderKey` is kept like the other keys |
| `internal/tree` | `runCrew` becomes the exported `Each(ctx context.Context, n int, do func(ctx context.Context, i int) error) error`. Nothing else changes |
| `internal/inode` | `Record` gains `Dir dir.Root`, and the method `Used() uint64`, which is `Dir.Size` for a directory and else `Tree.Used`. `Tree` stays zero for a directory, and `Dir` is zero for everything else. `RecordError.Err` also holds the error of `dir.CheckRoot`. `Edit` counts `Used()` |

**What the backend answers:**

| Error | To `vfs` |
|---|---|
| `*MalformedError`, `*LostError`, an error of the block layer | `vfs.ErrIO` |
| `ErrConflict`, `ErrMismatch`, `ErrInvalid` | `vfs.ErrIO`, and strata logs a fault of its own |
| `ErrFull`, `ErrTooDeep` | `vfs.ErrNoSpc` |

`Place` returns `ErrFull` when the call comes. `*LostError` and `ErrTooDeep` come only from `Splice`, so only at the point (§8). The table says which error
fits them, if ADR 0068 answers a call with one. It does: by its §13, `Missing` gives a call the error that `Splice` would give at the point.
For a lost block that is the `*MalformedError` or the error of the fetch itself, and never a `*LostError`. The status is the same.

ADR 0068 decides one case in another way. After a failure of the store, which is an error of the block layer too, a call that changes
something gets `vfs.ErrJukebox`, and has changed nothing (its §3). Since 2026-12-28 a call that only reads gets it too (ADR 0069 §5, O9).

**The state and policy rules.** Nothing in this package has a named state. The life of a step at a point (§8) is ADR 0068's. The place of a walk is a path, and the cells of a splice are values
of one call. The workers of `Each` are those of exemption E17, which covers them wherever `Each` is called from. The rules of §9
judge bytes and not callers, so they are no policy. No new exemption is needed.

### 12. How it is verified

`tree.Blocks` is a fake over a map in every test. A seam for tests, `newDirs(b, h, limits)`, has smaller limits: `leaf` (65,520),
`node` (1,260) and `group` (128). Each is at least 2, and `leaf` is at least `group` times the longest entry of the test. The decoders have the same seam.
A test of what §8 does after an error for false sums needs a `node` of at least 5 and a `leaf` of at least 96. Only then is 19 × (`node` + 1) above 96, and
the reason in §11 for the doubled range holds. With a `node` of 2 or 3, that range held no change that shrinks in 4 of 400,000 random cases. With 5 or 6
there was no such case (*S*).

**The second builder** makes a tree from a list of entries, straight from §3: from Ω down, by halves. It takes each entry with the cookie that `Splice` was
given, so it chooses no `c`. It shares only the encoders with `Splice`.

| # | Property | The defect it finds |
|---|---|---|
| 1 | The vectors below, byte for byte, both ways | A wrong offset, order or width |
| 2 | `DirHash`: the vectors H1 to H8. A digest whose first 7 bytes are zero gives 1. The last case is judged inside the package | A wrong key, or the hash 0 |
| 3 | Each rule of §9 refuses a block that breaks only it, and names it. With two faults, the first in the order is named | A check that is missing |
| 4 | What an encoder accepts, its decoder accepts and gives back. What a decoder accepts, the encoder makes again with equal bytes | Two forms of one block |
| 5 | `CheckRoot` at each limit: sizes 0, 19, 96, 97, 65,520, 65,521, and `count` one too low and one too high for the size | An impossible record that is used |
| 6 | After any history, the root and the blocks equal those of the second builder. Random adds, removes and replaces, in batches of 1 to 1,000, with real and with small limits. Some runs have groups of 2 to `GroupMax` names with one hash | A tree that depends on the history |
| 7 | The entries after each batch equal a sorted map, by `After` from 0 and by `Group` of each name | A lost or a false name |
| 8 | A hasher that puts all names in one narrow range, for each `bits` from 0 to 55: tests 6 and 7 hold, and the limits of §3's table. `DecodeNode` accepts each node, also one whose children are all in one half of its range | A split that does not end, or a sound directory that is called damaged |
| 9 | One name added and removed 1,000 times at the edge of a split: each step stores at most 2 leaves, and one node for each level, or 2 at a level where the node splits | A cost at the edge |
| 10 | `Splice` fetches exactly what §11 allows: the way to each change, what is joined, a node with one child whose range grows, and a leaf that goes into the record. Each `Ref` once | A create that reads the directory |
| 11 | A list of `Splice` never has a block of the old tree, nor one `Ref` twice, and has the children first | An upload for nothing |
| 12 | Each error of `Splice`, with a zero root and no blocks. `Old` wrong in the number, the type, the name, and present or absent. A lost block on the way beside a conflict elsewhere gives `*LostError`. `ErrConflict` and `ErrFull` come with no fetch for a join | A name that is overwritten in silence |
| 13 | Two names with one hash get `c` 0 and 1. After the first is removed, the second keeps its cookie, and a third gets 0. The 129th gives `ErrFull`. A full group with the name itself, or with an entry of another hash, gives `ErrInvalid` | A cookie that moves |
| 14 | A listing by `After`, with random changes between the pages: each entry that was there throughout comes exactly once. The entry of the last cookie is removed in half of the steps | A repeat or a gap |
| 15 | `After` for cookies that nobody issued: 0, 1, 127, one below and one above each stored one, `LastCookie`, 2^63 and 2^64 − 1. The last three fetch nothing. For the last cookie of a leaf's range, that leaf is not fetched, and the next page comes also if it is lost | An error, or a wrong start |
| 16 | `Through` is the last cookie of the leaf's range if another leaf follows, and else `LastCookie`, also if the range of the last leaf ends before it. Every stored entry from the cookie to `Through` is in the page | An unstored change at the wrong place |
| 17 | `Check` accepts what `Splice` makes, in all runs of test 6, and fetches no block that `Splice` did not. It accepts a full leaf, and a full node, that splits while one part keeps all its content. It refuses that part with a wrong sum, and each of these: a name left out, one added, a wrong number, a missing block, a wrong sum in the root; a root that `CheckRoot` refuses, also one with the false sums of the old tree, and without a fetch; the old root as the new one, with changes; a leaf with a change that has its old name; two wrong sums of unchanged children in one node that cancel out; a node with one child that is kept while its range grew; a leaf, and a node, with new bytes that the list and the parent name by the old name; a listed block under any other wrong name; one `Ref` twice, with equal and with different bytes; a listed block that the new tree does not need | A check that agrees with every tree, or a change that is never uploaded |
| 18 | `Walk` gives each block once, and fetches no leaf that `visit` refused. One bad block among many comes with `Err`, and all others still come. An inline directory comes twice, or once if `visit` refuses it, and a wrong name in it is the `Err` of the second item. An empty one gives no item, also with an ended `ctx` | A mark that misses a name |
| 19 | A bad leaf: `Group` fails for its hashes and works for all others. `After` gives the pages before it, and then the error, never an empty last page | Damage that looks like a missing file |
| 20 | An entry with the hash of another name: `After` and `Walk` give `RuleHash`. `After` for a cookie at or above that entry gives its page without an error. `Group` gives it if the entry is in the group, or is the first or the last of the leaf, or is anywhere in an inline directory. A hasher with another key gives it at the first `Group` | A name that is listed and cannot be found |
| 21 | Fuzz `DecodeLeaf`, `DecodeNode` and `CheckRoot`: no panic, and no memory above 8 times the input and 4 KiB | An allocation from a hostile number |
| 22 | At most 8 fetches at once, a `ctx` that ends, a `Fetch` that panics: as ADR 0064 §12 | A server that dies |
| 23 | In `internal/inode`: R5 and R6 below. `used` other than `size` gives `RuleDirectory` with a nil `Err`, also if the root is bad too. Each rule of the root gives it with the error of `CheckRoot`. `Edit` counts the `used` of a directory. `dir.MaxNumber` equals `inode.MaxNumber` | A record that lies about its directory |
| 24 | A directory of 10^6 names: `depth` 1, at most 2 fetches for a `Group`, 2 blocks for a create that does not split | A cost that grows (`docs/DESIGN.md` §14, phase 3) |
| 25 | A lost leaf *B* beside a leaf *A*, both halves of one range *P*. In *A*, a removal after which *P* fits gives `*LostError` with `Join` true and `Ranges` = *P*. Each of these succeeds and never asks for *B*: a removal after which *P* does not fit, a create, a replace of equal length. After the error, the same changes without those in *P* that shrink succeed. The same with a lost node beside a node, and once with a missing and once with a malformed block. One join inside another at one level: all blocks of both are fetched, also if one is lost. If both joins have a lost block, one error has the longer range alone, and the `Err` of the lower block. A lost node for one join and a lost leaf for another elsewhere: the first error names only the join of the node. An unread node with two or more children and false sums that fit in a leaf, in a new tree of more than 96 bytes that fits in a leaf: `*LostError` with `Join` true and Ω. The node is the only one left; or the removal is outside the doubled range of the node; or the node is sound and one below it is false. A replace of equal length succeeds and does not ask for the node. With at most 96 bytes left, `Ranges` is the doubled range of the node, and a change in it shrinks | A lost block that stops a whole directory, or a root that `CheckRoot` refuses |
| 26 | Lost blocks on the way to changes give `*LostError` with `Join` false and their own ranges. Three lost leaves in one batch are all in one error, ascending, with the `Err` of the lowest. A lost node, and a lost leaf below another node, with creates in both and in a third leaf: the first call names only the node. Without the changes in its range, the second names the leaf. Without those too, the third succeeds. A failure of another kind passes by `==` | A point that must try once for each lost block |
| 27 | A longer range with nothing else in it, with a node limit of 2. The example of §11: *N1* is fetched, *A* is not, and the root names *A*. A node with one child whose range grows and stays below Ω is written again, with the longer range of its child. A node with two children keeps its name and is not fetched, also if it becomes the top. A node with one child above another one with one child. A lost *N1* gives `*LostError` with `Join` true. A leaf of at most 96 bytes without a change, when all others are emptied: it is fetched, and the directory gets the Inline form | A tree that `RuleGrid` refuses, or a root that `CheckRoot` refuses |
| 28 | `Shrinks`, `Grows` and `Size` with the zero `Entry` on each side, and `Contains` at both ends of a range | A change that is left out by mistake |
| 29 | 1,000 results of `Group`, each of one name in a full leaf, are kept. After a collection they hold less than 1 MiB. With names that share the text of the leaf it would be about 65 MB | One name that keeps the text of a whole leaf |

**The vectors.** L1, X1, R5 and R6 are written out by hand. A program of the session checked them on 2026-12-24, and all four are right, byte for byte.

L1, a leaf for Ω with two entries of the hash 0x01020304050607. The first has `c` 0, number 700, type 1 and the name `a`. The
second has `c` 1, number 3, type 5 and the name `link`. 57 bytes:

```
53444952 01 00 0002 0000000000000000
0081018202830380 00000000000002bc 01 01 61
0081018202830381 0000000000000003 05 04 6c696e6b
```

X1, a top node of level 1. The first child has the name `20` to `3f`, the lower half of Ω, 40,000 bytes and 1,000 entries. The second has the
name `40` to `5f`, the upper half, 30,000 bytes and 900 entries. 120 bytes:

```
53444958 01 01 0002 0000000000000000
202122232425262728292a2b2c2d2e2f303132333435363738393a3b3c3d3e3f 00000000000000 37 0000 000000009c40 000003e8
404142434445464748494a4b4c4d4e4f505152535455565758595a5b5c5d5e5f 80000000000000 37 0000 000000007530 00000384
```

R5, a directory in the Inline form with the two entries of L1. Number 701, generation 0x4142434445464748, mode 0750, uid 1000, gid
100, atime 20, mtime 21, ctime 22, `change` 23, `nlink` 2, btime 24, parent 1. Bytes that are not listed are zero:

| Offset | Bytes in hex |
|---|---|
| 0 | `41 42 43 44 45 46 47 48` |
| 8 | `00 02 01 e8` |
| 12 | `00 00 03 e8 00 00 00 64` |
| 20 | `00 00 00 00 00 00 00 29` |
| 28 | `00 00 00 00 00 00 00 29` |
| 36 | `00 00 00 00 00 00 00 14` |
| 44 | `00 00 00 00 00 00 00 15` |
| 52 | `00 00 00 00 00 00 00 16` |
| 96 | `00 00 00 00 00 00 00 17` |
| 104 | `00 00 00 02` |
| 108 | `00 00 00 00 00 00 00 18` |
| 148 | `00 00 00 00 00 00 00 01` |
| 156 | `00 00 00 02` |
| 160 | the 41 bytes of L1 from offset 16 |

R6 is R5 in the Tree form, with number 702, `nlink` 5 and parent 701. `size` and `used` are 70,000, `depth` is 1, `root` is `60` to `7f`, and `count` is
1,900. It differs from R5 here, and is zero from offset 160:

| Offset | Bytes in hex |
|---|---|
| 20 | `00 00 00 00 00 01 11 70` |
| 28 | `00 00 00 00 00 01 11 70` |
| 60 | `00 00 00 01` |
| 64 | `60 61 62 63 64 65 66 67 68 69 6a 6b 6c 6d 6e 6f` |
| 80 | `70 71 72 73 74 75 76 77 78 79 7a 7b 7c 7d 7e 7f` |
| 104 | `00 00 00 05` |
| 148 | `00 00 00 00 00 00 02 bd` |
| 156 | `00 00 07 6c` |

**The computed values.** The session computed them on 2026-12-24 with two independent programs, in Go and in Node, which agree on each. The key
file is the bytes `00` to `1f`, and `id` is `a0` to `bf`. So `PRK` is `G1.PRK` of ADR 0062 §14:

| # | What | Value |
|---|---|---|
| K1 | `orderKey`, encrypted | `7d5542b34497b18699645f5f4e14219c3727dbe5739e50cafadc9aa310f0ced9` |
| K2 | `orderKey`, plain | `afbd2bb65d55f28a13f06eb333fe41f61ea0531c31cd1d5d875983d67bfee3ea` |
| H1 | Encrypted: the hash of `a` | `527c4123590ccd` |
| H2 | Of `notes.txt` | `8dfaa1bae6f59d` |
| H3 | Of `é`, as `c3 a9` | `f783c71f69cf7d` |
| H4 | Of 255 times `x` | `4a30145e45e9df` |
| H5 | Plain: the hash of `a` | `a4d958f875fa5f` |
| H6 | Of `notes.txt` | `4096af0e02022e` |
| H7 | Of `é`, as `c3 a9` | `4cfb698753a62d` |
| H8 | Of 255 times `x` | `5430a75d3e2331` |

D1 and D2 are directories of a plain filesystem. Name *i* has the number 2 + *i* and type 1, and the names are added in this order:

| # | Names | `Size` | `Count` | `Depth` | `Name` | Blocks |
|---|---|---|---|---|---|---|
| D1 | `f0000` to `f1999` | 46,000 | 2,000 | 0 | `4170b8cde9079314b307cb39cc92b86f2f157e5948260e67842b56e2cb9984a5` | One leaf |
| D2 | `f00000` to `f19999` | 480,000 | 20,000 | 1 | `53613bcd7dd16d63c6e58f60112415da2bdac6db3010ee4d7bf5529612089b90` | 8 leaves, and a node of 432 bytes |

### 13. The owner's decisions

On 2026-12-24 the session put the four questions below to the owner, each with this ADR's recommendation. It also told the owner that some names beside a
lost block cannot be removed until it is repaired (§8). It asked: "Do you accept all four recommendations for the directory design?" The owner answered:
"Accept all four".

#### O1. The size of a directory block: 64 KiB

For names of 20 bytes:

| | 64 KiB, the decision | 16 KiB |
|---|---|---|
| Bytes that one new file adds to the bucket, records included, in a directory of 10^4 | about 191 KB | about 157 KB |
| In a directory of 10^6 | about 233 KB | about 167 KB |
| In a directory of 1.7 million, the largest difference that was computed | about 261 KB | about 172 KB |
| Requests to list 10^6 names | 1,025 | 4,104 |
| Requests to find one name after a mount, at 1,000 names | 1 | 2 |

**The decision: 64 KiB.** What it costs a user: each new file leaves up to about 89 KB more behind, until v0.4 cleans up. What it saves: directories
of up to about 1,700 names open with one request, and large ones list with a quarter of the requests. Most users store large files, where that
does not show. The size cannot be changed later without a new format.

**Later note, of 2026-12-24.** A smaller size later needs a new version of the blocks and a new level (ADR 0067 §1, §3). A larger one would break the
limit on the length of a body that ADR 0067 §3 sets for every later version.

#### O2. `ls -l` in a very large directory: the limits are accepted

A listing with sizes and dates needs the record of each file, and those are not in the order of the listing. The first two lines hold for a directory
that was filled alone and changed little:

- **Up to about 260,000 files** in one directory, it is fast with the default cache.
- **Up to about a million**, it is fast if nothing else fills the cache.
- **In a directory that changed much, or was filled beside others**, it gets slow earlier. How much earlier was not computed for large directories. In the
  worst case of the model for small ones, it would be at about 10,000 and 38,000 files (§4).
- **Above these limits**, it can take one request for almost each file. At 30 ms each and 8 at a time, a million files then take about an
  hour, and 10^8 files about four days. A plain list of names stays fast.

**The decision: accept these limits, and explain them in the README**, with the advice to raise `--cache` or to use subdirectories. The only cure is a copy of
the attributes in the directory. Then each write to a file would change its directory too.

#### O3. Names that differ only in case: nothing is reserved

**The decision: reserve nothing now.** A filesystem with Windows names is then a choice at creation, in a later release. What it costs a user: a
filesystem that was made with v0.3 cannot be switched later without a copy. To allow a switch, strata would need code that writes every directory
again.

#### O4. Two versions of the format in one filesystem: yes, as a direction

This question is the owner's own. While this ADR was written, on 2026-12-24, the owner asked:

> About the inode files and format versions. Would it be possible to make it future proof by using one byte for the version so that the filesystem could support at least two versions simultaneously so that when format upgrades it could read the old format and write new blocks in the new format. Then a background task job could upgrade the format of the old inodes in due time.

And then:

> I think if we used the flags bytes for version, 4 bits would be more than enough for it, right?

**It is possible, and no byte of format 3 has to move:**

| What | Where its version is |
|---|---|
| A leaf and a node of a directory | Byte 4 of the block (§2) |
| A node of a file's tree | Byte 4 of the block (ADR 0064) |
| An inode record | None today. The 16 bits of `flags` are always 0, so the upper 4 of them can be the version, with 0 for the layout of today |

**Four bits are enough for a record.** They give 16 versions, and leave 12 bits for flags. A change of the record's own layout takes a new
version. A new flag, or a new meaning of `attrs`, also takes a new version, since an older release must not misread the record (ADR 0067 §3). The value 15 stays unused, as a way out: it can later
say that the version is somewhere else. The 4 bits must be at the same place in every later version, since a reader looks at them first.

**How an upgrade would go:**

1. The operator raises the level of the filesystem before the first new record is stored (ADR 0067 §1). An older release can then at most read.
2. The new release reads both versions. It writes each record that changes in the new one. The other 255 records of the block keep their bytes.
3. A background job changes the rest slowly.
4. Old records can stay for good, in snapshots too. Every later release keeps the code that reads them (ADR 0067 §1).

**What it cannot do:**

- **Go back.** After step 1, no older release can write to the filesystem.
- **Make a record longer.** It stays at 256 bytes, because its number gives its place. More data needs a block of its own, as `attrs` does.
- **Change a snapshot or a retained root.** Their blocks are named by their content. So the old code stays.
- **Mix versions inside one directory** if the new version changes the shape. `RuleGrid` judges the whole tree. Such a directory changes as a whole.
- **Change the order of a directory without notice.** Its cookies would move, and a listing that is under way could repeat or miss names.
- **Cost nothing.** The job writes the inode file again, which is 25.6 GB for 10^8 files. Until v0.4 cleans up, the old copy stays too.

**The decision: yes, as a direction. ADR 0067 works out the details.** The owner was told that this slightly changes the inode layout that they had
accepted (ADR 0065 §13, O1), and that v0.3 must refuse a filesystem that needs something it does not know. They were also told that no older release can
mount a filesystem after an upgrade. ADR 0067 §1 now lets an older release mount it read-only, as long as it can read record 1. The direction needs
four things in the first release of v0.3 that writes format 3:

- a field of required features in `fsinfo`, and the refusal of a feature that strata does not know. ADRs 0064 and 0065 already ask for a decision
  on it. Without it, v0.3 would mount an upgraded filesystem and call its new records damaged. The owner's rules of 2026-12-24 put one level in
  its place (ADR 0067 §1);
- the upper 4 bits of byte 60 of a record named `version`, which must be 0. ADR 0067 then revises ADR 0065 §2, and leaves 12 bits for `flags`;
- the version judged first, for every record that is not all zero. Today ADR 0065 §2 judges `flags` in the rule `Reserved`, after `Type`, `Mode` and others.
  A new record with another layout would then break one of those, and look damaged;
- an error of its own for a version that strata does not know, in place of one for damage.

What it costs a user: nothing now. Later it saves a copy of all files. ADR 0067 §3 has the details, and leaves 12 bits for
`flags`. No other section of this ADR depends on O4. The background job itself is work for a later release.

### 14. What the later ADRs must do

| ADR | Duty |
|---|---|
| 0067 | Make v0.3 refuse the mount of a filesystem whose names are in another order, such as a folded one (§7), and decide how a later release marks it. Work out the details of O4, which the owner accepted as a direction (§13). `RuleHash` does not replace the refusal |
| 0068 | What §8 demands. Decide what becomes of a step that is left out, as below. Bound the memory of the changes of a directory. If a call meets an entry whose record is free, keep its number on the list of numbers that are not given out (ADR 0065 §16) while the mount runs, with a bound on such numbers |
| 0069 | Build the listing of §5, with its bounds, and the answers of §9. Refuse `.snapshot` (§7). Explain the limits of §13, O2, in the README, with its advice |
| 0070 | Check `RuleHash` for every entry, each entry against its record, its type and its parent, and count each `nlink` again. Find two entries for one object and two entries of one name. Report an entry without an object as urgent, since its number can be used again (§9) |
| v0.4 | A mark reads the nodes of a directory and no leaf (§11, `Walk`) |

**What becomes of a step that is left out.** Today it waits (§8). ADR 0068 can decide to take it back and to answer its call with an error, `vfs.ErrIO` after
`*LostError` and `vfs.ErrNoSpc` after `ErrTooDeep`. The call that made the step has no answer yet, unless the flag of ADR 0042 is set. But others have seen the
step in memory. So ADR 0068 must answer all of this first:

- **What others were told.** Each of these can have its answer already: a `CREATE` without `excl` that found the pending name, a `CreateExclusive` that was sent
  again, a `REMOVE` that got `vfs.ErrNoEnt`, a `SETATTR` or an `UNSTABLE` `WRITE` on the pending file. For the `WRITE`, `vfs.FS.Commit` promises that a nil means
  that its bytes are durable.
- **The times of the directory.** A client can have listed it between the step and the taking back. If a later step in the directory stays, its `mtime`, `ctime` and
  `change` must still show that client that its listing is old.
- **What rests on a step.** It needs an exact rule, and also one for steps without a shared name or record. ADR 0065 §10 has the example: `/a/m/y` moves to `/z/y`,
  and then `/a` moves to `/z/y/b/a`. If the first is taken back and the second only waits, memory holds a loop, and the next point could store it.
- **How long a client waits** if the step is not taken back, and what it is told. A lost block does not come back by itself.
- **Additions that wait after `ErrTooDeep`.** One user can cause them on purpose. They must not hold up every `Commit` of the filesystem for good. One way
  is to refuse a new name when the call comes, if the tree is close to that limit.

**The tests that this ADR asks of ADR 0068:**

- A `REMOVE` beside a lost leaf, together with a `CREATE` of another client in the same directory. The point stores the `CREATE`, and not the `REMOVE`.
- The same with a `RENAME` to another directory in place of the `REMOVE`. Neither directory in the bucket has a half of it.
- A leaf that is lost between the call and the point: only the changes in its range are not stored.
- `ErrTooDeep`, with small limits: the point stores the removals, and not the additions.
- If steps are taken back: one test for each answer in the first item above, a client that lists the directory between the step and the taking back, and the two
  moves of ADR 0065 §10 with the first one taken back. No tree in memory or in the bucket has a loop.
- A number that an entry with a free record names is not given out after a `LOOKUP` of that entry.

**How ADR 0068 meets the duties and the tests**, since 2026-12-25. The text above stays as it was written:

| Duty or test | How it is met |
|---|---|
| Leave out changes after a `*LostError` or `ErrTooDeep`, up to 8 tries (§8) | The call gets the error in its step, so an addition is refused when it comes. At the point, either one is a fault of strata, and halts the mount (ADR 0068 §3, §5) |
| Leave out the directory after `Splice` or `Check` failed in any other way (§8) | **Replaced: the mount becomes `Halted`** (§5 there). No call can be refused for it, since it shows only at the point |
| What becomes of a step that is left out | No step is left out, and none is taken back. So the five questions above have no case |
| Bound the memory of the changes of a directory | §8 there charges each name, each old block with its decoded form, and each new block |
| The list of numbers that entries with free records name | §3 there: at most 65,536 numbers. When it is full, no freed number is used again until a restart |
| A cookie in the hold that adds the name, and changes kept by cookie | §1 and §3 there |
| A `REMOVE`, or a `RENAME` to another directory, beside a lost leaf, with a `CREATE` of another client | The `REMOVE` and the `RENAME` get `vfs.ErrIO` and change nothing. The `CREATE` is stored |
| A leaf that is lost between the call and the point | The changes in its range are stored too |
| `ErrTooDeep`, with small limits | The additions are refused when they come, with `vfs.ErrNoSpc`. The removals are stored |

**The tests that it asks of ADR 0069:**

- a cookie that nobody issued, and an entry whose record is damaged;
- each row of §9's table of an entry and its record;
- the same row for a free record through a mounted client: what `ls`, `rm` and `rm -rf` of the directory above do. §9 says that `rm -rf` stops;
- a listing with attributes of a leaf whose entries are in more than 128 inode-file blocks. Each call asks for at most 128, holds at most 8 at once, and
  returns at least one entry. The calls together give each entry once;
- 64 such listings at the same moment, with a fake store that counts the blocks that were not let go of: never more than 512. A store cannot
  count that. ADR 0069 §12, test 7, says what the tests show in its place, and what review checks.

## Assumptions

Each is my judgement and comes from no source, except where it says otherwise.

1. **7 bits for `c`** (§1). ADR 0061 §8 passes on "56/8-bit" from the reclaim draft. The 56 bits of hash stay.
2. **HMAC-SHA-256 for the order.** The standard library has no other keyed hash with a fixed result. Its cost for each lookup, about 1 µs, was not measured.
3. **The label `strata/3/dir-order`**, and the same label under `id` in a plain filesystem.
4. **`size` counts the bytes of entries** (§2). NFS gives the size of a directory no meaning that I know of.
5. **`type` in each entry** (§2), for 1 byte. ADR 0065 §16 speaks of a record "of another type", but asks for no field.
6. **Nodes are of the kind `indirect`** (§2). `docs/DESIGN.md` §15 says that a mark fetches no `dirent` block. That stays true so.
7. **A name of 20 bytes** in every figure. Longer names give more leaves.
8. **128 inode-file blocks for one call** (§5), which is 8 MiB. At 8 at a time and 30 ms each, that is about half a second.
9. **The 96 bytes of the Inline form** are what the record has left. ADR 0065 gives it 100.
10. **`vfs.ErrInval` for `.snapshot`** (§7). No client was tried.
11. **2^32 − 1 entries** (§2).
12. **What an attack costs** (§1, §3) is an estimate: 2^61 for any 129 names with one hash, 2^63 for 128 names with the hash of a chosen one, and 9 × 10^7
    chosen names for a fourth level.
13. **A client that lists a directory passes on the last cookie that it got.** RFC 1813 asks for that.
14. **A step that a point cannot store waits** (§8), because ADR 0065 §10 says so for the inode file. I apply it to directories.
    No step meets it now: ADR 0068 §3 refuses the call instead.
15. **8 tries for one directory** at a point (§8). The model needed at most 6. ADR 0068 needs none.
16. **`Group` checks the first and the last entry of a leaf** (§9). One HMAC of about 1 µs is not measured.
17. **8 blocks held for one listing**, as `internal/tree` holds at most 8.
18. **An entry whose record is free can be removed** (§9). ADR 0065 §16 left open what such an entry means.
19. **An ordinary client sends `LOOKUP` before `REMOVE`** (§9). The session's review says so. I ran no client.
20. **`Check` refuses a listed block that the new tree does not need** (§11). `internal/tree` does not find one.
21. **What §8, §9 and §11 say since the code of the package** (*Revised*). The code had these answers, and I accepted each after I looked for a case in
    which a change is lost, a caller does not end, or damage looks like a missing name. I found none. The 1 MiB of test 29 is mine. In two points the
    code was not right. It read an inner join before it asked for the outer one, which *What is known at once* in §11 now forbids. And it could return a
    root with false sums, which *False sums must not reach the record* forbids. A stricter `RuleSum` would find those sums earlier, but one false child
    would then hide all names below the others. That a node with one child hides everything around its range is the simple rule. In some cases the sums
    would tell more, but such nodes are rare. That `Check` judges `next` by `CheckRoot`, before any fetch, is my addition. The order of its other errors is
    that of the code.

## Alternatives considered

- **A B-tree that splits by count.** §4 has the numbers. Its shape depends on the history, so tests 6 and 17 would have nothing to compare with.
- **Blocks that are cut where the content says so**, as a chunker does. It is canonical too. But the lengths of the leaves then vary widely, a bound needs a second rule,
  and clients choose the content.
- **Name order with an index of first names.** The old text of `docs/DESIGN.md` §4. A cookie then moves with each insert. The owner decided against it.
- **The grid of ADR 0064 with entries in place of chunks.** It finds an offset and not a name.
- **A fixed table of buckets.** Small directories pay for empty ones, and large ones overflow.
- **256 names for one hash, and halving down to single cookies.** One lookup could then need two leaves.
- **No stored cookie.** §2 says why it is stored.
- **A key for each directory.** §1.
- **The kind `dirent` for nodes.** A mark could then not tell by the kind what it must fetch.
- **A reader that accepts any split, as ADR 0064 does.** That ADR leaves room for another chunker. A directory needs none.
- **A listing that leaves out attributes in a large directory.** The client then asks for each file itself, with as many fetches and one call for each.
- **`vfs.ErrAcces`, `vfs.ErrPerm` or `vfs.ErrExist` for `.snapshot`.** §7.
- **To leave two halves apart if one of them is lost.** Every removal would then succeed. But a reader could not tell such a tree from a damaged one, and
  equal entries would no longer give an equal tree.
- **To read the block beside it at each `REMOVE`.** It costs a fetch, and the block can still be lost before the point. ADR 0068 §3 does read it, and only when
  the two could join. It holds the block until the point, so a later loss does no harm.
- **To take back, here, a removal that cannot be stored, and to fail its call.** Others can have seen the removal and have their answers, and the times of the
  directory and later moves depend on it. That is a question of the consistency point and not of the structure. §14 gives it to ADR 0068.

## Consequences

**Better:**

- A listing goes on correctly after changes, points and restarts, and no client gets `NFS3ERR_BAD_COOKIE`.
- Equal sets of entries give equal trees. So a second builder can judge the writer, and two snapshots can be compared by their block names.
- A lookup in 10^8 names takes at most 3 fetches.
- `RMDIR` reads no block of the directory.
- Small directories cost no object.

**Worse:**

- `ls` without sorting shows names in an order that looks random.
- Many new names in one large directory change many leaves (§4).
- A listing with attributes of more than about a million files does not fit the default cache. If the directory changed much, the limit is lower (§4).
- Whoever reads an encrypted bucket sees the length of a name that is added, removed or renamed (§10).
- Beside a lost block, some names cannot be removed until it is repaired (§8). Such a removal waits, and a `Commit` that covers it does not return nil. That
  can last until a restart, which undoes the removal. Whether its client gets an error or waits is ADR 0068's question. It decided on the error: the
  call gets `vfs.ErrIO` and changes nothing, so nothing waits and no `Commit` fails for it (ADR 0068 §3).
- Somebody who may write in a directory can add 9 × 10^7 chosen names there. If then one more name needs a fourth level, the point leaves out **all** additions in
  that directory, also those of others. They wait for as long as that name is tried, and a `Commit` that covers one does not return nil. Under ADR 0068 §3 only
  the calls that would make the tree too deep are refused, with `vfs.ErrNoSpc`. Nothing else in the directory waits.
- `rm -rf` cannot finish above an entry whose record is damaged, nor above one whose record is free (§9).
- An entry whose record is free can come to name another live file, and a removal through it then frees that file (§9). Only a fault of strata, or somebody who
  writes a plain bucket, can make such an entry.
- `RuleGrid` makes every later change of the split rule a new version of the blocks.

**Now hard to change.** All of §1 to §3 and the rules of §9 are part of format 3 from the first release that writes it.

## What this does not decide

- **The locks, and when a call waits.** ADR 0068 §2, §7 and §9.
- **How directories are read ahead.** ADR 0071. `After` gives one leaf for each call. A listing of 10^6 names that fetches one leaf after another takes about 20 s at 20 ms each.
- **How a later filesystem finds names that differ only in case**, and its mark. v0.3 reserves nothing for it (§13, O3). ADR 0067 and a later ADR.
- **The details of two versions of the format in one filesystem.** The owner accepted the direction (§13, O4). ADR 0067 §1 to §3 has them.
- **How a damaged directory is repaired.** `verify` (ADR 0070) reports it.
- **What a snapshot's directory shows for `.snapshot`.** v0.4.
- **Hard links.** Nothing here assumes that an object has one entry.

**To confirm by a model or a measurement.** What is not marked *Done* was still open when the owner accepted this ADR:

| What | How |
|---|---|
| That `RuleGrid` accepts exactly the tree of §3 | *Done* on 2026-12-24, in 4,967,786 judged cuts: all 196,605 sets of weights 0 to 3 on 8 hashes with leaf limits 3, 4 and 5, and 1,500 random sets on 16 hashes, some with an empty half |
| The mean fill, and the leaves of §4 | *Done*, for 10^4 to 10^8 entries. 10^5 gives 64 leaves, and 10^7 gives 8,192 with 8 nodes |
| The cost at the edge (§3) | *Done* for leaves. Not for a split of the top node at 1,260 children |
| That a writer that changes an old tree gives the tree of §3, with the fetches of §11 | *Done* on 2026-12-24 with small limits, in 34,931 random cases (§11). Tests 6, 8, 9, 10 and 27 do it for the code |
| That the way past a lost block (§8) always ends, and leaves out no more than it says | *Done* on 2026-12-24, with two directories, renames between them and 1 to 3 lost blocks in each. At most 6 tries, and 5 at the real depth. Only changes in the ranges and their other halves were left out |
| How scattered the records of a large directory are after many changes | Not done. The model of ADR 0065 §7, with directories of 10^5 files |
| How Linux, macOS and FreeBSD list a directory that changes | A mount of each, with ADR 0069's backend |

## Sources

- `docs/DESIGN.md` §3, §4, §6, §11 to §15. ADRs 0014, 0047, 0052, 0061 to 0065. `internal/vfs/vfs.go`, `internal/tree`, `internal/inode`, `internal/seal`, and the
  listing code and its tests in `internal/blobfs`, `internal/nfs` and `internal/vfs/conformance`, on branch `v03-adr-0066`. I ran nothing.
- The session's programs of 2026-12-24, for the figures marked *S* and the values of §12. They are not in the repository. The session gave me the results.
- RFC 1813 §3.3.16 and §3.3.17, <https://www.rfc-editor.org/rfc/rfc1813.txt>. The sentence on the zero verifier is quoted in §5. The attributes and the handle of an entry are optional.
- Linux, `fs/nfs/dir.c`, <https://codebrowser.dev/linux/linux/fs/nfs/dir.c.html>. `ctx->pos` is set to the cookie unless the interface has 32 bits, and `cookies_are_ordered` is cleared if a
  cookie does not ascend. That a negative position is refused is from memory.
- Linux, `fs/ext4/dir.c`, <https://raw.githubusercontent.com/torvalds/linux/master/fs/ext4/dir.c>. `hash2pos` shifts the hash by one bit, which leaves the top bit clear.
- macOS, `nfs_vnops.c` and `nfsnode.h` of <https://github.com/apple-oss-distributions/NFS>. The first says of `NFSERR_BAD_COOKIE`: "set EOF with no new entries in that case". The second defines
  `NFS_DIR_COOKIE_POTENTIALLY_TRUNCATED`.
- FreeBSD, `nfs_clrpcops.c` and `nfs_clbio.c` in `sys/fs/nfsclient` of <https://github.com/freebsd/freebsd-src>. The second reads the directory from the beginning again on
  `NFSERR_BAD_COOKIE`.
- All of these pages were read through a tool that returns excerpts, and not whole. No client was run.
