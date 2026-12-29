# 0064. A file tree is a doubling grid, so equal bytes give an equal tree

**Status:** Accepted on 2026-12-23. The owner chose the shape, and accepted the four
recommendations that *Context* lists.
**Date:** 2026-12-23
**Revised:** 2026-12-23 — makes the codec exact before P2. No decision of the owner changes.
§13 gains the values of N1 to N5. It names the field of `Layout` that holds the grid, and says
what follows a small grid. Only `newTrees` judges a grid. §10, §13 and *The test surface* give the
range of `Child.Entries` for `EncodeNode`. *The test surface* also says what `DecodeNode` can
allocate, and which false shape only `RuleChild` finds. Assumption 26 is new.
**Revised:** 2026-12-23 — makes `ReadAt` exact before P3. No decision of the owner changes.
§5 gives the order of the fetches, the number of workers and when holes are written. §10 says which
parts are valid. §12 says what stops a worker, which of two faults the caller gets, and which `Ref` a
`*MalformedError` has. §13 says which grids `newTrees` accepts, what the canonical builder takes and
returns, and how tests 13, 14, 16 and 17 judge. *The test surface* gains P3. Assumption 27 is new.
**Revised:** 2026-12-23 — corrects two statements that the code of P3 showed to be wrong. The design and the
code do not change, and no decision of the owner changes. §5 now gives the memory that the lists of a
read allocate, and not only the size of their entries. §10 and Assumption 23 said that the first failure of a
call is no state, because it is no field of a type. It is one, so §10 grants exemption E17 from the
state rule, and `docs/adr/exemptions.md` gains its row.
**Revised:** 2026-12-23 — makes `Walk` exact before P4. No decision of the owner changes. §11 says where
`Walk` looks at `ctx`, which nodes it holds, what passes through it, and which walk is incomplete. It
no longer says that all nodes are sound if only the `used` of the root and the top differ. §12 says
which `Ref` the errors of `Walk` have. §13 makes tests 19, 23 and 24 exact, and §14 the tests of P4.
*The test surface* gains P4. Assumption 28 is new.
**Revised:** 2026-12-23 — makes `Check` exact before P5. No decision of the owner changes. §6 now refuses a list
that has one `Ref` twice, since such a list could lose a chunk. It says which slot is judged by which point, when
a node is skipped, which node is judged first, where each node comes from, and what `Check` holds. §8, §10 and §12 follow. §13
says how the tests make a list, and makes tests 25 to 27 exact. *The test surface* gains P5. Assumption 29 is new.
**Revised:** 2026-12-23 — makes `Splice` exact before P6. No decision of the owner changes. In §6, Ω is now the one work range from the
level of the old top node up, so data and growth join nothing. §6 also says how many workers a level has, when names are computed, the
order of the list, and what the lists of entries take. The check of the depth in §8 now follows the grid. A level that the grid does not have
is `ErrLayout`. E17 covers a splice too. §13 gains the values of T1 to T11, and says what P6 runs of tests 28 to 41. §14 gives the place of
`errNotYet`. *The test surface* gains P6. Assumption 30 is new. A model of the session then confirmed the new steps of §6. It led to an example in
§6 and to one more case of test 31, both for a new slot after the old end and inside the old Ω.
**Revised:** 2026-12-23 — makes `Splice` exact for zeros and truncates before P7. No decision of the owner changes. §6 now says what a finished
cell does that is longer than the old cells of the next level, when joins are looked at, how the old tree tells what a sibling is, which work ranges
wait and how many, and where the way up ends. It also says that a node is left out by its first slot. §7 gives the fetches of a cut to an inline size,
and §8 the costs on a small grid. §13 gains rows a to k of test 31, *The exact fetches*, both forms of test 34, and the results of the session's new
model. `errNotYet` goes (§14). *The test surface* gains P7. Assumption 31 is new.
**Revised:** 2026-12-23 — the 64 KiB metadata block is confirmed, and O4 no longer holds back
P2 (*Context*, §9, §14). ADR 0063 §17, O4, has the record. No decision moved.
**Revised:** 2026-12-23 — `inline` has 108 bytes and not 148, and `depth` has two bytes in the record and
not four. The owner decided to reserve space in the inode record for attributes, and ADR 0065 §13 gives the
layout. So a file of up to 108 bytes is inline, and the first size with a chunk is 109. These are corrected in
place: §1, §2, §7, `InlineSize` in §10, test 5, T1 in §13, Assumption 20 and *The test surface*. T1 is now
`pat(108)`, and its inline bytes are the first 108 of the old ones. T2 stays `pat(149)`, with its value, so no
new name had to be computed. `Root.Depth` stays a `uint32`. The shape of the tree, the nodes and every other
vector are as they were.
**Revised:** 2026-12-24 — cross-references only, for ADR 0066. §3 says where the tree of a
directory is defined, and that it does not use the node format. §10 says that `runCrew` is exported as `Each`. No
decision moved.
**Revised:** 2026-12-24, second — for ADR 0067. This ADR recommended a field of required features in `fsinfo`. The owner
decided on 2026-12-24 for a level that only rises, and ADR 0067 §1 has it. Corrected in place: *Context*, §1, §3, §8, two
bullets of §9, §12, one row of *The test surface*, three places of §15, Assumption 25, *Now hard to change* and the duty of
ADR 0067. A node of a version that this release does not know is no longer damage: its error matches `seal.ErrNewer`, and not
`ErrMalformed`. The shape of the tree, the format, the vectors and the four decisions of 2026-12-23 did not change.
**Revised:** 2026-12-25 — for ADR 0073, which puts one byte before each stored block and adds
compression. The figures of §9 change: at 16 MiB, 7 chunks can be fetched at once and not 8. The cap of
16 MiB stays. A span and every size of this ADR count bytes before compression. No decision, name or
vector changed.
**Revised:** 2026-12-27 — cross-references only, for ADR 0068, which meets the duties of *Consequences*. §6, §12, §14 and
*Consequences* say where. One duty is replaced. A file for which `Check` gives `ErrMismatch` is not left out of a point: the mount
stops writing (ADR 0068 §5). ADR 0068 §13 also gives the package a new method, `Missing`, with its signature. Part P4a of that ADR
writes it. The format, the package as it is and the four decisions of 2026-12-23 did not change.
**Revised:** 2026-12-28 — for ADR 0069, O9. After a failure of the store, a read gets `vfs.ErrJukebox` too, and not `vfs.ErrIO` (§12).
**Revised:** 2026-12-29 — cross-reference only, for ADR 0070, which meets its duty of *Consequences*. The duty says how.
**Issue:** #15 (phase 2), with #18, #111, #260, #266 and #278

## Context

Phase 1 of v0.3 is complete: `internal/seal` names and encrypts blocks, and
`internal/block` fetches and stores them. Phase 2 is the file tree. A file tree
turns a file's bytes into blocks, and finds them again.

ADR 0061 §9 gives this ADR the codec of `docs/DESIGN.md` §4, the walk, the splice,
holes, changes of depth, the chunker interface with fixed chunks, a new `MaxFileSize`,
the bounds when decoding, and the leaf iterator. ADR 0062 §6 also gives it the cap on
the `max-chunk` of a plain filesystem (#260). No release may write format 3 without
that cap.

These decisions are taken and are not reopened here:

- Bucket format 3, names from content, and the four kinds of block (ADR 0062 §2).
- A metadata block is at most 64 KiB of plaintext, which is confirmed since 2026-12-23
  (ADR 0063 §13, and §17, O4).
- An envelope of 10^8 files and 1 PiB in one filesystem (ADR 0061 §2).
- Fixed chunks in v0.3. Chunks cut on content are #18, and do not gate v0.3.
- No block is deleted in v0.3 (ADR 0061 §3).
- The rules for decoders of ADR 0063 §5, and its rule that a read lets go of each chunk
  after it has copied from it (§6).

**One thing in the text before this ADR does not work well.** `docs/DESIGN.md` §4, from ADR
0001, packed the leaf entries left to right, and a hole of any length was one entry. In such a tree
the place of an entry depends on how many holes are before it. A write that fills part
of a hole adds an entry, and every later entry of the file moves:

- In a file of 1 TiB with 1 MiB chunks, one write near the start can rewrite 642 nodes,
  about 40 MiB. v0.3 never frees the old ones.
- Every moved node gets a new name. So two versions of the file share almost no nodes,
  and #266 and the v0.4 mark cannot skip equal subtrees.

Virtual machine images, databases and downloads that write at random places into a
sparse file all do this.

**The shape is the repo owner's choice** of 2026-12-23. Four shapes were compared: packed, a
fixed grid, nodes split on content, and the doubling grid. The owner chose the doubling grid,
because it is more flexible and fits different workloads better. *Alternatives considered* has
the comparison.

**The owner's decisions of 2026-12-23**, as the session gave them. The session asked: "Do you accept
all four recommendations for the file tree design?" The owner answered: "Accept all four".

1. A slot of only zeros is stored as a hole (§2).
2. A file has at most 2^31 slots, which is 2 PiB at 1 MiB chunks (§9).
3. The `max-chunk` of an unencrypted filesystem is at most 16 MiB (§9).
4. Entries above level 0 are 50 bytes (§1).

ADR 0067 §1 decides how a later release can add to format 3. Every other number that nobody gave is my judgement, and
*Assumptions* lists them.

## Decision

In this ADR:

- `C` is the filesystem's `max-chunk`.
- `S` is the length of a slot in the layout at hand: `C` for a file, and 65,536 bytes for
  the inode file.
- A **slot** is one place on the grid. Slot `i` of a file holds its bytes from `i·S` to
  `(i+1)·S`. The last slot can be shorter. *n* is the number of slots of a file.
- A **leaf** is a chunk of the file, or an inode-file block of the inode file.
- A **node** is an `indirect` block.
- The **zero name** is 32 zero bytes. It stands for a hole.
- A **range** and a **cell** are defined in §2.

Numbers are marked *S* if a simulation or model of the session gave them, *D* if they are derived,
and *G* if they are guessed.

### 1. The byte format

**A node of level 0** keeps the format of `docs/DESIGN.md` §4. **A node above level 0** has a longer
entry. Integers are big-endian:

| Offset | Size | Field | Value |
|---|---|---|---|
| 0 | 4 | magic | ASCII `SIND` |
| 4 | 1 | version | 1 |
| 5 | 1 | level | 0: the children are leaves. *n*: the children are nodes of level *n*−1 |
| 6 | 2 | count | 1 to 1638 at level 0. 1 to 1310 above |
| 8 | 8 | reserved | Zero |
| 16 | | the entries | |

| Offset in the entry | Size | Field | At level 0 | Above level 0 |
|---|---|---|---|---|
| 0 | 32 | name | The leaf's name, or the zero name | The node's name, or the zero name |
| 32 | 8 | span | The file bytes that the child covers | The same |
| 40 | 8 | used | not there | The bytes under the child that are not in holes. 0 for a hole |
| 48 | 2 | shape | not there | See below. 0 for a hole |

An entry is 40 bytes at level 0 and 50 bytes above. There is no padding. A full node of level 0 is
65,536 bytes, and a full node above is 65,516 bytes.

**The shape field** describes the child node:

| Bits | Meaning |
|---|---|
| 15 | The child's first entry is a hole |
| 14 | The child's last entry is a hole |
| 13 to 11 | Zero |
| 10 to 0 | The number of entries of the child |

**Why the parent holds this.** Two nodes become one if their entries fit in one node (§2). The parent
answers that question without a fetch: the sum of the two numbers, less one if two holes meet. Without
these 10 bytes, *D*:

- a split of a full node above level 0 fetches up to 819 children, to add up `used`;
- a truncate fetches up to about 1,459 nodes;
- each question whether two nodes fit in one fetches the neighbour.

**What it costs.** A node above level 0 holds 1310 entries and not 1638. A file without holes gets its
third level at 2.05 TiB with 1 MiB chunks, and not at 2.56 TiB. At 52 bytes for an entry, 2^31 slots
would not fit in 3 levels (§9).

**Why the fields are in this order.** The name and the span are where a level-0 entry has them. So one
piece of code reads both, with another step from entry to entry. The new fields follow them.

**Nothing relies on alignment.** 50 is no multiple of 8, so most spans begin at an odd place for the
processor. Every field is read byte by byte as a big-endian number from the plaintext. No code may lay
a Go struct over the bytes.

**What `used` of a node is.** At level 0, it is the sum of the spans of the entries that are not holes.
Above, it is the sum of the `used` of the entries. A node does not hold its own `used`. It follows from
the node alone.

**What is redundant, and therefore checked.** The level and the count follow from the walk and the
length. The spans follow from the grid. `used` and the shape field follow from the child. They find a
wrong reference (§8), and the spans leave room for #18 (§3).

**Room for growth** is the version byte and the reserved bytes. Another value needs a new version of the node and a new
level (ADR 0067 §1, §3). A reader refuses a version that it does not know, and does not call it damage.

**The root pointer.** ADR 0065 owns the inode record. It must hold these five values for
a tree. The offsets of `docs/DESIGN.md` §4 already do:

| Field | Width | Meaning |
|---|---|---|
| `size` | 8 | The length of the file in bytes |
| `used` | 8 | The bytes that are not in holes (§6) |
| `depth` | 2 | The number of levels of nodes, 0 to 3 |
| `root` | 32 | The name of the top block, or the zero name |
| `inline` | 108 | The content, if `size` is 1 to 108 |

**The shapes of a root.** A root that v0.3 writes for a regular file has exactly one of these
shapes. *The test surface* lists what a reader refuses as damage:

| Shape | `size` | `depth` | `root` | `used` | `inline` |
|---|---|---|---|---|---|
| Empty | 0 | 0 | zero | 0 | see below |
| Inline | 1 to 108 | 0 | zero | `size` | the content, then zeros |
| Hole | above 108 | 0 | zero | 0 | zeros |
| Chunk | 109 to `S` | 0 | the chunk's name | `size` | zeros |
| Tree | above `S` | 1 to 3 | the top node's name | that of the top node | zeros |

- **While `size` is 0, `inline` can hold the verifier of an EXCLUSIVE create** (ADR 0041).
  ADR 0065 takes it out before it makes a `Root`. In a `Root` of size 0, `inline` is zero.
- **The inode file has no inline shape.** Its Hole and Chunk shapes begin at a `size` of 1. ADR 0065 says where its
  root is.
- **The limits in the table are those of §2's grid.** A reader accepts a Tree of a `size`
  up to `S` too, since another chunker could write one (§3).

### 2. The doubling grid

**The idea.** A node covers a range of the file. The range is as long as possible, while the entries
still fit in one node. Ranges can only have lengths that double, and can only begin at multiples of their
own length. So a dense part of a file has short ranges, an empty part has long ones, and the choice
depends on the bytes alone.

**Ranges.** *B* is 1638. The range *U*(*k*, *j*) is the slots from *j*·*B*·2^*k* to (*j*+1)·*B*·2^*k*,
for *k* ≥ 0. So:

- its two **halves** are *U*(*k*−1, 2*j*) and *U*(*k*−1, 2*j*+1);
- its **parent** is twice as long, and its **sibling** is the other half of the parent;
- two ranges are apart, or one holds the other;
- **Ω** is the shortest range that begins at slot 0 and holds the whole file. Only ranges in Ω count.

**The entries of a range at level 0**, cut to the range and to the file:

- each slot with data is one entry;
- each longest run of holes is one entry. A run that crosses the edge of the range counts on both sides;
- what is after the end of the file is no entry.

**Cells.** A **cell** of level 0 is a longest range with at most 1638 entries. Every slot is in exactly
one cell, because a range of 1638 slots always fits. There are three kinds:

| Cell | What it holds | What is stored |
|---|---|---|
| Stored | Data, with or without holes | One node of level 0 |
| Hole | Only holes | Nothing |
| Outside | Nothing, since it begins after the end of the file | Nothing |

**Above level 0** the same rule applies to the cells of the level below. Each stored cell is one entry.
Each longest run of hole cells is one entry. A cell is a longest range with at most 1310 entries. It
always holds whole cells of the level below, since each of those is at most one entry.

**The top.** The levels end at the first level where Ω is a cell. Its node is the top node, and `depth`
is that level plus 1.

**Seven rules** give each sequence of bytes exactly one tree. They replace the six rules of
`docs/DESIGN.md` §4:

1. **The chunks are slots.** Every chunk but the last is `S` bytes. The last holds the
   rest of the file. A chunk is never shorter than its slot.
2. **A slot whose bytes are all zero is a hole**, however the zeros came there.
3. **Each stored cell is one node**, and there is no other node.
4. **A cell of holes is not stored.** It is part of a hole entry of the level above. If the whole file is a
   hole, the root is the zero name and `depth` is 0.
5. **Adjacent holes in one node are one entry.** Holes in two nodes are never joined.
6. **A file of one slot has no node.** Its root is the leaf, and `depth` is 0.
7. **Spans, `used` and shapes add up.** The spans of a node sum to its parent's span for it, those
   of the top node sum to `size`, and each entry describes its child.

A regular file of 1 to 108 bytes is inline and has no slots. So it is never a hole, also if all its
bytes are zero, and its `used` is its `size`.

**Two details that a writer needs:**

- **The range of the last cell** cannot be read from its span, which ends with the file. If the cell
  begins at slot 0, it is Ω. If not, it is the longest range in Ω that begins where the cell begins. A
  longer range from the same slot adds only what is outside, so it fits too.
- **A node above level 0 can have one entry.** A cell of level 1 can hold just one cell of level 0. The node
  stays, since each step must go down one level (§8). The top node of a tree with `depth` 2 or more has
  at least two entries. If it had one, Ω would have been a cell a level lower.

**An example** with 3 for all three numbers. A file has 12 slots, and data in slots 0, 1, 2 and 11:

| Range | Entries | So |
|---|---|---|
| Slots 0 to 11, which is Ω | data, data, data, hole, data: 5 | Too many |
| 0 to 5 | data, data, data, hole: 4 | Too many |
| 0 to 2 | 3 | A stored cell |
| 3 to 5 | 1 | A hole cell |
| 6 to 11 | hole, data: 2 | A stored cell |

Level 1 has three entries: a node, a hole and a node. They fit, so that is the top, and `depth` is 2.

#### Why there is exactly one tree

1. **A smaller range never has more entries.** Let range *R* be inside range *P*. Each entry of *R* is part
   of one entry of *P*. Two entries of *R* are never part of the same one, because two runs of holes in *R*
   have data between them. So *e*(*R*) ≤ *e*(*P*).
2. **So each slot is in one cell.** The ranges that hold one slot form a chain, each inside the next. By 1,
   the ranges of the chain that fit are the first ones. The last of these is the cell. Two cells are apart or equal,
   because a range that holds a cell and is longer does not fit.
3. **So each level follows from the level below.** The bytes give the slots, the slots give the cells of
   level 0, and the cells of one level give the entries of the next. The same argument holds there, with
   "stored cell" for "data".

The history of the writes is nowhere in this. Statement 1 also gives the splice its method: it can go up
from a small range one step at a time, and stop at the first that does not fit.

**Equal content gives an equal tree.** In one filesystem, a tree that `Splice` made is a function of the
file's bytes alone. This gives:

- **Equal subtrees have equal names**, at equal places. #266 and the v0.4 mark can skip a
  subtree that they have seen, by the key of §11.
- **Storing again costs nothing.** A write that is repeated gives the names that the
  bucket already has.
- **One simple test**: two histories that end with equal bytes must end with equal roots.

**What it does not say:**

- **It holds inside one filesystem.** Another `max-chunk` or another key gives other names.
- **It holds for trees that `Splice` made**, starting from an empty file. In a plain
  filesystem, somebody else can put another sound tree of the same bytes in the bucket. An
  example is a tree that stores a chunk of zeros. Such a tree reads correctly.
- **For any tree, equal names mean equal content.** Unequal names prove nothing.

#### How deep a tree can be

A file with this many slots, or fewer, never has a larger depth. All *D*:

| Depth | Slots | At 4 KiB | At 1 MiB | Why |
|---|---|---|---|---|
| 0 | 1 | 4 KiB | 1 MiB | Rule 6 |
| 1 | 1,638 | 6.4 MiB | 1.6 GiB | More than 1638 entries need more than 1638 slots |
| 2 | 2,145,780 | 8.2 GiB | 2.05 TiB | 1310 × 1638. 1311 cells of level 0 need more, since each but the last is at least 1638 slots |
| 3 | 2,197,278,720 | 8.2 TiB | 2.05 PiB | 1310 × 1024 × 1638. See below |

**Why 1024.** Let a cell of level 1 be shorter than Ω. Its parent does not fit, so the parent holds at least
1311 cells of level 0. Each is at least *B* slots. So the parent is at least 1311·*B* long. Its length is
*B* times a power of two, so it is at least 2,048·*B*. The cell is half of that: at least 1,024·*B*. Each further
level multiplies by at least 1,024 again, so the levels always end.

These are the limits of a file without holes. A sparse file can be much longer at the same depth.

#### What one change costs

The counts are nodes, for a file of at most 2^31 slots. All are *D*, and are upper bounds:

| Change of one slot, or of the size | New nodes | Old nodes that go |
|---|---|---|
| Data over data | 3 | 3 |
| Data into a hole | 9 | 3 |
| Zeros over data | 3 | 9 |
| A truncate | 3 | 35, and all after the cut |
| Growth | 7 | 3 |
| An `Edit` of *k* slots with a cut and growth | 9*k* + 10 | 9*k* + 38, and all after the cut |

**Data over data.** No range changes its number of entries, so the cells stay. The nodes that hold the
slot get a new name, one for each level.

**Data into a hole.**

1. *At level 0, at most 3.* The number of entries grows by at most 2 in each range that holds the slot. In
   no range does it fall, so cells only split. Let *P* be the shortest range on the way down to the slot that is now too
   full. It has at least 1639 entries now, so it had at least 1637. The old cell had at most 1638. So at most one of its
   entries lay wholly outside *P*. The new stored cells are the halves of *P*, and at most one more.
2. *At level 1, at most 5.* Beside the three stored cells there can be a run of hole cells on each side of
   *P*. So one entry becomes at most five, and the number grows by at most 4. As before, let *P* be the
   shortest range that is too full. It had at least 1307 entries, and the old cell had at most 1310. So at most 3
   lay outside, and two halves come to them.
3. *At level 2, 1.* It is the top, since the depth is at most 3.

**Zeros over data** is the same change backwards. The tree depends on the bytes alone, so the two columns
change places.

**A truncate.** No number of entries grows, so cells only join. A new cell must hold the new end, so there is one for each level. It
grows from a short range to its parent, step by step. At each step it takes in the sibling, which can be at
most one cell, since a sibling with two did not fit alone. The steps are at most
⌈log2(*n*/*B*)⌉: 21 at level 0, and 10 fewer at level 1. With the 3 nodes on the way to the cut, that is 35.

**Growth.** It adds one hole at the end, so a number grows by at most 1.

1. *At level 0, at most 2.* The range *P* had 1638 entries, and the old cell had no more. So only holes lay outside *P*, and
   the stored cells are its two halves. With a run of hole cells on each side, one entry becomes at most four.
2. *At level 1, at most 4.* *P* had at least 1308 entries of at most 1310. So at most 2 lay outside, and two halves come to
   them.
3. *At level 2, 1*, the top.

**Several changes** are at most the sum of the single ones, since the order does not matter for the result.

**In bytes.** The pieces of a split share the old entries. So a write to one slot writes at most about
`depth` × 64 KiB of nodes, and about 1 KiB for the headers and added entries. At depth 3 that is 192 KiB.

**What was seen.** The session ran a model of these rules with small numbers (*S*, §13). The worst data
write made 9 new nodes with a capacity of 5 and five levels, 7 with 8, and 6 with 10 and with 12. Level 0 never had more than 3,
and level 1 never more than 2. So 5 at level 1 was not reached. The 21 and 11 steps of a truncate were
not reached at real size.

#### What the doubling grid costs

- **It needs more code than a fixed grid.** The splice splits and joins nodes. My guess is 1.5 times the
  code of the splice (*G*). §6 therefore checks each new tree before it is saved.
- **Zeros and truncates can need a neighbour.** If the neighbour cannot be read, they fail (§7).
- **A write into a hole can make 9 nodes** and not 3, although not more bytes.
- **A node above level 0 holds fewer entries** (§1).
- A write of zeros is looked at (§4).
- A file that grows must fill its old last chunk with zeros (§7).

### 3. Chunkers

**In v0.3 the chunker is one value and not a Go interface.** `Layout` (§10) holds the kind
of the leaf, the length of a slot, the least span and whether inline is allowed. There are
two: the data layout, with `C`, and the inode-file layout, with 65,536 bytes. An interface
with one implementation would only guess what #18 needs.

**What the tree holds, so that chunks of different lengths can come later:**

- Every entry has its span, which v0.3 could compute.
- **Every reader uses the spans and never the grid.** `ReadAt` and `Walk` read any sound
  tree, also one with chunks of many lengths.
- **Every entry but the last of the file spans at least 4,096 bytes.** That is the least
  `max-chunk`. A later chunker must keep it. It bounds what a read can cost (§8).

**What #18 can keep, and what it must add.** The idea of §2 also works for chunks of any length: a leaf then
belongs to the range where it begins. #18 must add:

- ranges shorter than 1638 slots, since short chunks can make such a range too full;
- an `Edit` in bytes and not in slots;
- its own writer, with its own check of the shape.

The format of a node can stay. The writer of v0.3 refuses a tree that is not on its grid with
`ErrLayout`, which is not damage.

**What the grid does not give #18.** Bytes that are inserted near the start move every later chunk to another
place. The chunks keep their names, but the nodes after them are written again. That is about 40 bytes for
each chunk, or 0.004% of the data at 1 MiB (*D*). NFSv3 has no call that inserts. A program that does it
writes the rest of the file again.

**A chunker of its own needs a new level** (ADR 0067 §1, §2). An old release can then read the filesystem, and
cannot write to it. A user who wants the new chunker raises the level, and files change as they are written.

**The inode file** uses the same writer, with slots of 64 KiB. At 10^8 files it has 239 nodes of level 0
and one above (*D*). A block whose records are all zero is a hole.

**Directories.** `dirent` blocks have different lengths, so they are not on this grid. They also
need an index by name, which a node does not hold. ADR 0066 defines the tree of a directory. It
halves ranges of the hash while they are too full. Its nodes have a format and a magic of their
own, and no span.

### 4. Holes

- **How it is written.** An entry with the zero name, or a root with the zero name.
- **How it is read.** As zeros, with no fetch.
- **A write of zeros.** The splice looks at each slot that it is given or builds. If every
  byte is zero, the slot becomes a hole. The look ends at the first byte that is not zero, so
  ordinary data costs almost nothing.
- **Zeros inside a slot that holds other data** stay in the chunk.
- **A hole at the end** is an entry like any other. `size` says where the file ends, and
  the spans must reach it. So a file of 10 GiB that was made by a truncate is different
  from an empty one, and costs no block.
- **What a client sees.** `used`, and so `du`, falls if zeros are written. `vfs.Sparse`
  allows a run of written zeros to be reported as a hole.

**A file with very many holes.** Let data and holes take turns, with 2^20 holes. The file
has 2^21 slots, 2 TiB at 1 MiB. Its tree is 1,281 nodes of level 0 and one of level 1,
about 80 MiB. A read still fetches two nodes and one chunk. A write that fills one hole still
replaces two nodes, since a hole of one slot and a chunk are both one entry.

### 5. Reading

`ReadAt` fills the parts of a buffer that the caller names.

**What the caller may name.** Only bytes of the old root's tree that are still part of the
file. Let `Keep` be the lowest size of the file since that root (§6). For a byte of the file:

| The byte | Where it comes from |
|---|---|
| In a dirty chunk | The dirty chunk |
| In no dirty chunk, below `Keep` | `ReadAt` on the root |
| In no dirty chunk, at `Keep` or after it | It is zero |

The table holds for a `READ`, and for the rest of a chunk that a write fills in part. Without
it, truncated bytes come back: a file is cut, grows again, and a read of the old root gives what
was cut. `Keep` is never above the size at the root, so it is the only limit.

**The steps:**

1. Check the root (§8), and then the parts (§10). Give inline bytes and holes without a fetch.
2. Find the leaves of all parts, level by level from the top. Fetch every node of one level that the
   parts need, in the order of the file. Then go to the level below. Fetch one node at a time. Take
   from it what is needed, and let go of it before the next fetch.
3. After the last node was accepted, fetch the leaves, at most 8 at once. Each worker fetches one leaf,
   checks its length, copies from it, and lets go of it before it takes the next.

**The first fault of a node in this order ends the call.** So a fault at a higher level is found before one at a
lower level, wherever they are in the file. No leaf is fetched if a node has a fault.

**The bounds**, for one contiguous range:

| What | Bound |
|---|---|
| Blocks of a read of *n* bytes in a sound v0.3 tree | `n/S + 2` leaves, and at most 2 nodes for each level while *n* ≤ 1638·`S` |
| Memory of a 1 MiB read, beside the reply | One node, or one leaf for each worker. The lists of places below |
| Allocated for the list of leaves | At most about 24 KiB. With 1 MiB chunks it has 1 or 2 leaves |
| Allocated for the list of the nodes of one level | At most about 44 KiB, in a hostile tree. In a sound v0.3 tree it has at most 2 nodes |
| Allocated for all lists at one time | At most about 110 KiB, in a hostile tree |
| Leaves fetched at once by one read | 8, a quarter of the block layer's 32 slots |

- **The sizes of the lists are of allocated memory**, on a 64-bit machine. They are *D*, and not measured. A leaf takes 48
  bytes in its list, and a node 88. So 258 of them (§8) are about 12 KiB and 22 KiB. `append` makes room ahead of need, for
  at most about twice as many. The most at one time is when the list of one level is full and that of the next one grows. Then
  the old and the new array of the growing list exist together: 44 + 22 + 44 KiB. The lists are not bounded further, since
  this is about a tenth of the reply.
- **Each node and each leaf is fetched once for each place that it has in the tree**, however
  many parts touch it. Two places with one name are two fetches, which the block layer joins
  or serves from its cache. An empty part fetches nothing.
- **The caller's goroutine is one of the workers.** So a read of one leaf starts no
  goroutine. At 1 MiB chunks, a 1 MiB read starts at most one.
- **A read of *n* leaves that are not holes has exactly min(*n*, 8) workers.** So if no fetch returns, exactly that
  many leaf fetches are in flight. The caller's goroutine fetches all nodes, and a single leaf. The other workers start
  after the last node was accepted. Which worker takes which leaf is not promised, and a worker can find none left.
- **Holes and inline bytes are written into `P` without waiting for the rest.** So `P` can already hold some of them when a
  later check or fetch fails. After an error the bytes of every `P` are undefined, those of holes included.
- **A tree can have more levels than its size needs.** An example is a root of depth 1 for a file of one slot. `CheckRoot`
  accepts it (§1), and `ReadAt` reads it as any other tree.
- **`ReadAt` holds no node while it waits**, so many reads cannot hold what others need.
- **`ReadAt` does not compare the top node's `used` with the root's.** A false count in an inode does not
  change the bytes. Below the top, `DecodeNode` compares each node with its entry, for every caller.
- **`ReadAt` never calls `Prefetch`.** ADR 0071 decides what to read ahead. It finds the
  leaves with `Walk` (§11).

### 6. Writing: the splice

**The line to ADR 0068.** This package holds no dirty data, no lock and no state.

| ADR 0068 | This ADR |
|---|---|
| Holds dirty chunks, and the lowest size since the last stored root | Takes them as an `Edit` |
| Fills a chunk that is written in part, by §5's table | Gives `ReadAt` |
| Decides when a point starts, and what is in it | Computes the new tree of one file |
| Calls `Check` for each file, then `Store` for every block, and then swaps `fsinfo` | Returns the blocks, gives `Check`, and never calls `Store` |

**The base must be stored.** Every block of the root that `ReadAt` and `Walk` are given is in the bucket. The
same holds for the old root of `Splice` and `Check`. For a root that `Splice` made, `Store` has returned nil
for each of its blocks. `Splice` leaves out the blocks that it takes over from the old tree. So
a splice from a root that was not stored would leave blocks out that nobody ever stores.

After a point that failed, ADR 0068 therefore splices again from the last stored root. The new
`Edit` has the lowest `Keep` since that root, the newest `Size`, and the newest chunk of each
slot.

**`Splice` takes** the old root and an `Edit`:

- `Size`, the new size;
- `Keep`, the lowest size of the file since the old root. The old bytes at `Keep` and
  after it are gone, and read as zeros;
- `Chunks`, the slots that changed, whole, in order.

**The result is fixed by §2.** The steps below are the way to it that the bounds on fetches rest on.

1. **`Keep` is 0.** The old root is taken as the zero `Root`. Nothing of it is looked at, and
   nothing of its tree is fetched. So a file whose root or tree is malformed, damaged or not on
   the grid can be repaired by a truncate to 0.
2. **`Keep` is above 0.** Check, in this order: the old root by §8, `Size` against `MaxSize`, the
   other fields of the `Edit`, and the old depth against the old size. The errors are in §12.
3. **Nothing changed.** If there are no `Chunks`, and `Keep` and `Size` are the old size, return
   the old root and no blocks. Nothing is fetched.
4. **Go down**, from the top, one level at a time. Fetch the old nodes on the way to each changed slot that begins before `Keep`.
   If `Keep` is below the old size, or `Size` is above `Keep`, fetch those on the way to the last slot that begins before `Keep`
   too. A way ends at a hole. The rules for these fetches are below.
5. **Build the slot at `Keep`** (below).
6. **Go up**, from level 0, one level at a time, by the steps of *The work of one level*. The finished cells of a level are
   encoded and named, and their lists of entries are let go, before the next level begins. A parent needs the names of its
   children. Then return.

**The fetches of step 4:**

- **How often.** Each old node on a way is fetched once for each place that it has in the tree, however many changed slots are
  under it. Two places with one name are two fetches, as in §5. **One call fetches each place of the old tree at most once**, be it
  for a way, to decide or to join. The last two are in step 3 of *The work of one level*.
- **The workers.** A level with *n* nodes to fetch has exactly min(*n*, 8) workers, by the rules of §5 and §12. The caller's
  goroutine is one of them, so a level with one node starts no goroutine.
- **The order.** The next level begins after every node of this one was accepted. Inside a level no order is promised.
- **Who judges.** The worker that fetched a node judges it before it takes another. The order is `DecodeNode`, then for the top
  node its `used` against that of the root, then the grid (§8). Each fault is a failure like one of `Fetch` (§12).

An example, with 3 for all numbers. A file has 6 slots with the same chunk, so its top node is [*A*, *A*]. An `Edit` of slots 0 and 3
fetches the top, *A* and *A*.

**The work of one level.** A **work range** is a range with its new list of entries:

1. **Collect.** First cut the old tree at `Keep`. **At the level of the old top node, and at every level above it, there is one work
   range: Ω.** The splice knows all of its entries. The old top node was fetched, and each cell of the level below is old or was
   finished. An old root without a node counts as a top below level 0. Then every level has the one work range Ω.

   At a lower level, each cell that a change touches becomes a work range:
   - An old cell that begins at `Keep` or after it counts as a hole, at every level. It is not fetched.
   - If `Keep` is below the old size, or `Size` is above `Keep`, the last slot that begins before `Keep` counts as changed, also
     if its own entry stays.
   - **A join can make a finished cell longer than the old cells of the next level.** So above level 0, an old stored cell that lies
     whole inside one finished cell or one finished hole of the level below is gone. An equal range counts as inside. Such an old cell
     is no work range.
   - A change is a changed slot at level 0, and a finished cell or a finished hole of the level below above it. A change inside the
     range of an old stored cell that begins before `Keep` and stays belongs to that cell. The cell keeps its range. So a stored cell
     that begins before `Keep`, reaches it and stays is always a work range.
   - A change that is in no old stored cell, and covers at least one that begins before `Keep`, has its own range as the work range. Its
     list has the finished cell as the only entry, or only holes.
   - Every other change belongs to the longest range in the new Ω that holds it and has no stored cell that begins
     before `Keep`. The entries above say how long that is. Space after the old end counts as free. This holds for the last
     slot before `Keep` too, if it is in a hole above level 0. After a cut, the stored cell before that hole can take it in.
   - Where step 3 is done, each shorter range that holds the change gives the same cells and the same fetches (*D*). Step 3 goes on
     from it. Up to the longest one it meets only holes and other changes, and neither needs a fetch.
   - A new slot after the old end can lie inside the old Ω and in no old stored cell. It gets a work range by the rule above. Its free
     space begins where the range of the last old stored cell ends. An example, with 3 for all numbers: 16 slots of data grow to 19, with
     a chunk in slot 18. The old cell of slot 15 has the range 15 to 17. So slot 18 gets the range 18 to 23.
   - The entries of a work range are cut at `Keep`, and get a hole up to `Size` or the end of the range. Then the changed
     entries are put in.
2. **Split.** While a work range has too many entries, halve it. A hole over the middle is divided. A half
   with only holes is not stored.
3. **Join.** This step is done for the whole call, or not at all. It is done in two cases:
   - `Keep` is above 0 and below the old size;
   - a slot whose old entry is a leaf becomes a hole.

   It is then done at each level below that of the old top node, and for every work range there, also for one that no such change
   touches. In every other call no sibling is looked at.

   The work ranges of a level are made in the order of the file. The parts of a work range that was split are final. For any other one, look
   at its sibling. The first row that fits decides:

   | The sibling | What to do |
   |---|---|
   | Begins at the new end or after it | Take the parent as the work range |
   | Is a later work range, or holds one | This one waits (below) |
   | Is the work range that waited last | Its list gives the number and the ends |
   | Holds a finished cell or a finished hole of this level | Stop. The parent does not fit |
   | Is only holes in the old tree | It counts as one entry, with a hole at both ends |
   | Is one old cell of this level | The number and the ends are in its entry |
   | Is more than one old cell of this level | Stop. The parent does not fit |

   The parent has the sum of the two numbers, less one if two holes meet. A work range of only holes counts as one entry too. If the
   parent fits, join the two and go on with the parent. If not, stop. Where this stops, the work range is final.
   **The neighbour itself is fetched only if it is joined.**

   **What the old tree says of a sibling.** The last three rows need this. The sibling holds no changed slot then. So it lies whole before
   the last slot that begins before `Keep`, and is as it was. Or it lies whole after that slot, and is only holes. If the file neither grows
   nor is cut, it is as it was too. A sibling outside the range of the old top node is only holes. None can hold that whole range, since the
   last slot before `Keep` is changed whenever the file grows (*D*). For every other sibling:
   1. Begin at the lowest fetched node of a higher level that holds the sibling. A node that was fetched to decide counts too.
   2. Look at its entries that begin before `Keep`. If none of them stores anything in the sibling, the sibling is only holes.
   3. If exactly one stores something there, and its range is exactly the sibling, the entry decides:
      - It is a cell of this level. That is the sibling.
      - It is a node of a higher level with more than one entry. Stop, because the sibling is then more than one cell at each
        level below that node.
      - It is a node of a higher level with one entry. Fetch it, judge it as *Who judges* above says, and look at its entry in
        the same way.
   4. In every other case the sibling is more than one cell. Stop.

   A node over only a part of the sibling is never fetched. A node with one entry is fetched also if the work range is already full. On
   the real grid this is at most one such node for each step. It is kept until its own level is done, so a join there needs no second fetch.

   **A work range waits** if it fits, is a left half, and has a later work range inside its sibling. Each one that waits lies inside the
   sibling of the one that waited before it. If a later one becomes exactly the sibling, the two are judged. If a later cell is
   final, or a later work range was split, all that wait are final too. They are encoded first, from the oldest. So the list stays in the
   order of the file, and the result is that of joining the shortest first.

   An example, with 3 for all numbers. A file of 12 slots has data in slots 0, 6, 7 and 8. Slot 0 gets new data, and slots 6 to 8 get
   zeros. The first work range is 0 to 5, and waits for 6 to 8. That one becomes a hole and grows to 6 to 11. The two then join into one
   node, [data, hole of 11 slots]. Without the wait the tree would have two nodes.

   **Every node that is fetched to decide goes in the end** (*D*). At its own level at the latest, it has one entry and so has the work
   range beside it. Two entries always fit, since `upperMax` is at least 2.

   **Data and growth alone need no join** (*D*). Let a finished cell at a level below that of the old top node be no half of a
   split. Its parent holds an old stored cell and is longer than it. So the parent did not fit in the old tree. Data in a
   hole, data over data and growth never lower the number of entries of a range, at any level. So the parent does not fit now.
4. **Go to the next level.** The finished cells replace the old ones in the entries there. An old node of that level that lies
   whole inside one of them goes. If it begins before `Keep`, this call has fetched it already, on a way or to decide (*D*). One that
   begins at `Keep` or after it goes without a fetch.

   An example, with 3 for all numbers. A file of 48 slots has data in slots 0 to 24 and 36 to 47, and is cut to 37 slots. At level 0,
   the cell of slot 36 joins the one over 24 to 35. The new cell has the range 24 to 47 and is [data, hole of 11 slots, data]. It covers two
   old cells of level 1. So level 1 gets one node over it, with one entry. The depth stays 4.
5. **End.** This is judged for each work range at every level, also below the level of the old top node, after its joins and before
   a node of it is encoded. **If a work range begins at slot 0, is at least as long as the new Ω, and fits, this is the last level.** After
   a cut, the old cell at slot 0 can be longer than the new Ω. The root is then:
   - the zero name, if the work range is only holes;
   - the leaf, if the file has one slot. No node is named or listed;
   - in every other case its node, and `depth` is this level plus 1.

   The number of finished cells says nothing about the end. In the example of step 4, level 0 finishes one cell, and three levels follow.

   **If Ω does not fit at the last level that the grid has**, `Splice` returns `ErrLayout`, before it encodes a node of that
   level. On the real grid, only false entries of nodes that were not fetched can cause this. A sound file always fits (§9).

"Join only if a number of entries falls" is not enough. If [data, data] becomes [hole, data], the number
stays, but the hole can now meet a hole next to it, and the parent fits.

**The slot at `Keep`** is slot *s* = ⌊`Keep` ÷ `S`⌋. Its old leaf is fetched only if all of these
hold:

- `Keep` is not a multiple of `S`;
- slot *s* is not in `Chunks`;
- the slot is not a hole, and the content is not inline;
- `Keep` is below the old size, or the slot gets longer.

Its bytes below `Keep` stay, and the rest of the new slot is zero. Then it is treated as a chunk
that was given, with the look for zeros. So a chunk that is cut can become a hole. No splice
fetches more than this one leaf.

The old leaf is fetched after every node of step 4 was accepted and before any node of step 6, in the caller's goroutine. If its length
is not its span, the error is a `*MalformedError` with `RuleLeaf` and its `Ref`. The new slot is a new slice. `Splice` never writes into bytes
that `Fetch` returned, because the cache can hold them.

**It returns** the new root, and the blocks that the new tree needs:

- **Every chunk that was given or built is returned**, unless it is a hole or is inline, also if
  its name did not change. So `Store` can repair a block that a fetch found damaged (ADR 0040).
  `Store` skips what the bucket is known to have.
- **A node that was built is left out in one case only:** this call fetched the old node of the
  same level that begins at the same slot, and the names are equal. The two ranges can differ, because a last cell can have a longer
  one. It does not matter why the old node was fetched. Every other node that was built is returned,
  also if its name is an old one. With `Keep` 0 that is every node of the new tree.
- **Each `Ref` is returned once**, also if two slots hold the same bytes.
- **The order is children first**: the leaves by slot, with a built slot at its place, and then the nodes from level 0 up. Those of
  one level are in the order of the file. A repeated `Ref` stands at the first place that is returned. If the old slots are *A*, *B*
  and *C*, and slot 1 gets *D* and slot 2 gets *A*, the list has *D* and then *A*.

**`Name` runs in the caller's goroutine**, one call at a time, and never during a fetch. It is called for each chunk that was given or built
and is no hole, and for each node that was built. If the new content is inline, it is not called. How often it is called is not promised.
The chunks are named after the fetch of the old leaf. A neighbour can be fetched after some names are computed.

**Why a node with an old name is returned.** A file with a missing node is cut to 0, and the same
bytes are written again. The new nodes have the names of the old ones. If the splice left them
out, the point would succeed and the file would stay unreadable. `Store` decides what to skip,
because it knows what the bucket has.

**The order of the `Store` calls.** One rule protects the filesystem: the swap of
`fsinfo` comes after every `Store` has returned nil (`docs/DESIGN.md` §5). Between the
blocks no order is needed, because no root that counts names them yet. So ADR 0068 may
store them all at once. It then does **not** hold that a node in the bucket implies its
children, after a crash. Nothing in v0.3 relies on that. If #266 or v0.4 wants to, it must
ask ADR 0068 for an order, and the list above already has it.

**All names are known before the first upload.** That is ADR 0061 §3's hook for #111.

**A splice can wait and fail.** It can fetch nodes and one leaf. So it runs with no lock on the
namespace, and ADR 0068 decides what a failure of one file does to the others (*Consequences*).

ADR 0068 §3 decided it. A call gets every old block that the splice will need before it changes anything, and `Missing`,
a new method of this package, says which. So at a point the splice fetches nothing from the bucket. The numbers below say
what a call can have to fetch.

**What is fetched**, beside the one leaf. All *D*, for at most 2^31 slots:

| Change | Nodes fetched, at most |
|---|---|
| Data in one slot | 3 |
| Zeros in one slot | 10 |
| A truncate | 35. One after another at 30 ms each (*G*), about 1.1 s |
| Growth | 3 |
| An `Edit` of *k* slots with a cut and growth | 10*k* + 38, the sum of the single ones |

- **The sum was not reached.** In the session's model, the fetches stayed at least 26 below it with the smaller grids. With the
  grid of 8s, where the sum is 10*k* + 13, they stayed at least 7 below (*S*).
- **Zeros** fetch the nodes that go, at most 9. A step at level 0 can also fetch a node with one entry, and then join it only at the next
  level. That node goes too, so it is one of the 9 (*D*). The table keeps the 10, which the session's model was compared with.
- **A truncate** fetches the 3 nodes on the way, and what each of the 21 and 11 steps of §2 takes in. A node with one entry
  that is fetched at level 0 is one that level 1 takes in.

**What a repeated write wastes.** Between two points, writes to one chunk cost one block.
Each point that holds a change of a chunk leaves the old chunk and the old nodes of §2's table in the
bucket until v0.4.

**`used` of the root** is that of the top node, or the length of the one chunk. For an inline
file it is `size`. Some versions of `tar` take a file with `st_blocks` 0 for a hole and save no
data (*Sources*). So a file that holds data must never report 0. For dirty data that no
point holds yet, that is a duty of ADR 0068 and ADR 0069.

**Memory.** `Splice` keeps the caller's chunks, without a copy. Beside them it holds the old nodes that it
fetched, the new nodes, and at most one leaf. Nodes that split or join share the same entries. So one changed
chunk adds at most about `2 × depth × 64 KiB`, and chunks that share a node share its cost. `Keep` and the new
end each add at most as much as one more chunk:

| Changed chunks | Nodes in memory |
|---|---|
| 256 of 1 MiB, each under a level-0 node of its own, at depth 2. That is 256 MiB, the default `--max-dirty` | about 16 MiB old, 16 MiB new |
| 65,536 of 4 KiB, each under a level-0 node of its own, over 410 GiB or more. That is 256 MiB too | about 4 GiB old, 4 GiB new: about 32 times the data |
| One of 4 KiB alone, at depth 3 | 384 KiB: 96 times the data. No case is worse for each chunk |

**The lists of entries come on top.** An entry takes 72 bytes in a list, so the list of a full node of level 0 takes about 115 KiB. All
lists of one level at once would take 7 GiB in the second row of the table. So the work ranges are made one after another, in the order
of the file. Each one is collected, split, encoded and named, and its list is let go before the next one begins.

- **What is held of a level** is one list, and one entry for each finished cell and each hole between them.
- **The length of a list** is at most that of the old node, two entries more for each change in the range, and one more for the new end. The one
  work range Ω of a new file with 65,536 changed chunks has at most 131,073 entries, which is about 9 MiB. While a list grows, its old
  array is held too.
- **A join needs more.** The list of each work range that waits stays (*The work of one level*, step 3). Each one that waits is shorter than the one
  before it, and the lengths double. So for 2^31 slots at most 21 wait at level 0, and 11 at level 1 (*D*). A list that waits has at most
  1638 entries. 21 of them take about 2.4 MiB. The session's model never saw more than 6 wait (*S*).
- **A neighbour that is joined** gives its entries to the list. Of the node itself only the name and the place are still needed.

So **ADR 0068 must count nodes and these lists too**, and not only dirty bytes. It can end a point early or
take fewer files at once. The tables of ADR 0068 §8 do that.

#### The check before each save

**Why.** A fault in the splice could name a wrong block, and the point would make it durable. The splice of a
doubling grid is the most difficult code of this ADR. So a second piece of code compares the new tree with the
old tree and the change, before anything is stored.

**`Check` takes** the old root, the `Edit`, the new root and the list of blocks. It returns nil, or `ErrMismatch` if
one of these does not hold:

1. The new root passes §8, and its size is `Edit.Size`.
2. Each node of the list that `Check` reaches has the name that its bytes give. `DecodeNode` accepts it with the `Expect` of
   the place where it is reached.
3. At each slot of `Chunks`, the new tree names a block of the list with exactly those bytes. If they are all
   zero, a hole is right too.
4. The slot at `Keep`, if it is a **built slot** (below), holds the old bytes below `Keep` and then zeros. If all of these
   are zero, a hole and a leaf are both right.
5. Every other slot that begins at `Keep` or after it is a hole.
6. Every other slot that begins before `Keep` has the same leaf, by name and span, or the same hole as in the old tree.
7. Each leaf of the new tree is in the list, or the old tree has it at the same place with the same span, before `Keep`.
8. Each node of the new tree is in the list, or the old tree has it with the same level, name, start, span and shape, and it
   begins before `Keep`.
9. Each entry describes its child, and `used` of the root is that of the top node.
10. In every node of the new tree that `Check` opens, and for a root that is a leaf, each leaf begins at a slot and covers
    exactly one. Each hole at level 0 begins and ends at a slot. Only the end of the file can be inside a slot.

**No `Ref` is in the list twice.** If one is, the result is `ErrMismatch` before any fetch, also if the bytes are equal, and also if
no tree reaches it. `Splice` returns each `Ref` once, so this refuses no correct save. Without it, the ten points can hold while a
chunk is lost:

- Slot 0 gets the chunk *X*, and slot 1 gets *Y*. A faulty splice gives both the name *A*.
- The list is {*A*, *X*}, {*A*, *Y*} and a node [*A*, *A*]. For each slot, a block with that name and those bytes is in the list.
- `Store` uploads the first, and returns nil for the second, because it knows the name. Slot 1 then reads as *X*.

**A built slot** is the slot at `Keep` under these conditions. They are those of *The slot at `Keep`* above, without the third one:

- `Keep` is not a multiple of `S`;
- `Chunks` does not have the slot;
- `Keep` is below the old size, or the slot gets longer.

The third condition there says when the old leaf must be fetched. If the old slot is a hole or inline, its bytes are known. If `Keep` is a
multiple of `S`, the slot that begins there is judged by point 5. If `Keep` and `Size` are the old size, the last slot is judged by point
6, also if it is short. So a write to slot 0 never fetches the last chunk.

**The bytes of a leaf in a built slot** are those of the list, if its `Ref` is there. If not, the leaf must be the old one by point 7, and
its bytes are those that were fetched.

**Why point 10.** A last leaf that was not filled when the file grew still reads right, because a hole follows it. But the next
splice would refuse the tree with `ErrLayout`, and the file could then only be cut to 0. The point needs `S` only. It refuses
no correct splice: every node that `Check` opens is new, or `Splice` fetched it and judged it by the same rule (§8). A correct
splice keeps a node that ended the file and no longer does only if its last slot was whole.

For an inline root it compares the bytes: with the chunk, with those of the built slot, or with zeros. If the old root is inline, the old
bytes come from it.

**An `Edit` that changes nothing** has a `Keep` above 0, no `Chunks`, and the old size as `Keep` and as `Size`. Then the new root
must be the old root. If it is not, the result is `ErrMismatch`. `Check` fetches nothing in either case, and does not look at the list.

**How it compares.** It goes through both trees side by side, in the order of the file. An old node or leaf that begins at `Keep`
or after it counts as a hole.

- **It skips a subtree** if both trees have the same level, name, start, span and shape there, and both or neither reach the end
  of their file. There are two exceptions, because a change that the splice forgot would look like equal trees:
  - a slot of `Chunks` is under it;
  - it ends after `Keep`, and `Keep` is below the old size. A node that ends exactly at `Keep` has lost nothing, so it is skipped.
- **A top node is never skipped.** If the old top node has the same start and span as a node of the new tree, one of three things is
  true. Only one of the two ends its file, or a chunk is under it, or it ends after `Keep`. The new top node is alike.
- **If it cannot skip, it opens the node of the higher level first**, and compares again. A leaf and a hole are lower than every
  node. It opens both only if they have the same level. Otherwise it could open an old node that the splice did not need. A
  correct write next to a damaged node would then be refused.
- **If both have the same level, the new node is judged first**, so that the bucket is not blamed for a fault of strata:
  - If it is in the list, `DecodeNode` judges it, and then its name is computed. Only then is the old node fetched.
  - If it is not in the list, it is compared with the old node there by point 8. If they differ, the result is `ErrMismatch`, and
    neither is fetched. The splice named a node that nobody has stored for this place.
- **A new node of a higher level than the old tree has there** must be in the list. The old tree cannot have it. If it is not in the
  list, the result is `ErrMismatch`, and it is not fetched.
- **The shape of a top node** is not in any entry. For the old top node it is that of the decoded node, so here a false shape is found
  only after the fetch. For the new one only `used` is compared, with that of the root.
- **Where a node comes from.** A node of the old tree always comes from the bucket, also if its `Ref` is in the list. A node of the new tree
  comes from the list if its `Ref` is there. If not, it is the old node at that place. That one is fetched once, and decoded with
  the `Expect` of the old tree and then with that of the new one. So each place of the old tree is fetched at most once.
- **The old leaf of a built slot is the last fetch**, since no old block after it counts. What the list alone can refute is judged before
  it: a wrong length, and a byte at `Keep` or after it that is not zero.
- **An old node that ended the file and no longer does** is allowed by point 8, since a sound splice can keep a full one after
  growth. It is decoded with the `Expect` of the new tree too. If it is right as the old tree names it, and refused as the new tree
  does, the result is `ErrMismatch`.

  An example of that fault, with `S` 4096: the old top node is [*A*, *X*]. *A* has 1638 slots, and *X* has leaves of 4096 and of
  100 bytes. The file grows by a hole, and the splice keeps *X* without filling its last leaf. `DecodeNode` refuses *X* there only
  because 100 is below the least span of 4,096 bytes. A longer last leaf, as almost every one is with chunks of 1 MiB, is found
  by point 10.
- **A block of the list that it does not reach is not judged**, and is no mismatch. To store it changes no file. `Check` cannot
  know why it is there, because it skips equal subtrees. The one exception is a `Ref` that is in the list twice.
- **An old tree whose leaves are not on slots** cannot come here from a correct splice, which refuses it with `ErrLayout`. For such a tree
  `Check` can return `ErrMismatch`. It never returns nil for a new tree with other bytes.

**How it runs.** `Check` works in the caller's goroutine and starts no other. It makes one call of `Fetch` or `Name` at a time. `Fetch` is
given the caller's `ctx` itself, and `Check` looks at `ctx` nowhere else. The first error of `Fetch` or `Name` ends the call. `Name` is called
only for a node of the list that `DecodeNode` accepted, and never for a leaf. That order matters: `block.Layer` refuses to name a node that is
too long, and that error would hide the `ErrMismatch`. A panic or a `Goexit` goes on to the caller. `Check` changes none of its arguments and
keeps none of them, so two calls can share them.

**Memory.** Of the blocks that it fetched, `Check` holds at the start of each `Fetch` only the nodes of the old tree above the block that it
fetches. That is at most 3 nodes, 192 KiB, and then one leaf. A node of the new tree that came from the bucket is such an old node too. Beside
them it holds an index of the list by `Ref`. The blocks of the list are the caller's.

**How it stays cheap.** It takes new nodes from the list and others from the bucket. It fetches nothing that the splice did not
fetch. For 256 changed chunks it looks at some hundreds of nodes, most of them in the cache. That is a few milliseconds (*G*).

**What the session's model of `Check` showed** (*S*), with five grids. The numbers of the grids are 3/3/3, 4/4/3, 4/4/4, 5/5/5 and
8/8/8:

- It accepted about 375,000 correct splices, and another sound shape of the same bytes. It never made a fetch that the
  splice did not make.
- It refused all of about 2.29 million faulty results. The faults were:
  - leaves that were wrong, moved or lost, and a change that was forgotten;
  - a block that was missing from the list, and a level that was left out;
  - a false `used`, count or end in an entry, and a false `used` in the root.
- Slots were its unit. So the short last leaf, the slot at `Keep` and inline files are not in it. Tests 25 to 27 and 40 cover them.

**How it stays independent:**

- it is in a file of its own, and uses only `DecodeNode`, `CheckRoot`, `Name` and `Fetch`. For an old node it can use the function that
  joins `Fetch` and `DecodeNode` for every reader, which decides nothing;
- it judges the `Edit` itself, and shares no check of it with `Splice`;
- it knows the length of a slot, and nothing of ranges, cells and capacities;
- it is written from this section, in its own pull request, before `Splice` exists (§14);
- its tests put faults into trees that the tests built.

**What it finds, and what it does not:**

| It finds | It does not find |
|---|---|
| A change that was lost, or put in another slot | A wrong `Edit`. That is ADR 0068's to test |
| An old chunk that was lost, moved or doubled | A fault in `DecodeNode`, which both use |
| Bytes after a cut that came back | An old tree that was already wrong |
| A block that is missing from the list | A tree with the right bytes and the wrong shape: whole slots, but in nodes that §2 would cut in another way. The tests of §13 find that |
| A node at a wrong level, and a last leaf that was not filled when the file grew | A block of the list that no root needs |
| A false `used` or a false shape field | A chunk whose `Ref` is not the name of its bytes. `Store` finds that when it seals, but not if it already knows the name |
| Two chunks of the list with one name | A false `used` in the old root that `CheckRoot` accepts |

**What follows from `ErrMismatch`.** It is a fault of strata and not of the bucket. Nothing of the file is stored, and
its old root stays. §12 says what is logged. The same splice would fail again, so the file cannot be saved until its
content is written in another way, such as into a new file. ADR 0068 §5 goes further: the whole mount stops writing, as
`Halted`.

### 7. Truncate, growth, and what must be readable

A truncate has no code path of its own. It is an `Edit` with a lower `Keep`.

- **Down.** Slots after the new end go. The slot at `Keep` is built as §6 says. The last node of each level is
  written again, and can take in nodes before it.
- **Up.** If the old last chunk gets longer, it is fetched and filled with zeros, up to the end of
  its slot or the new end. The rest is a hole. This is what keeps rule 1 of §2.
- **Down and up again before a point.** `Keep` is the lowest size between. So the bytes that
  were cut read as zeros. This is ADR 0006's rule, in one number.
- **To 108 bytes or less.** The content goes inline. Step 4 of §6 is the same: the nodes on the way to slot 0 are fetched and judged, also
  if slot 0 is in `Chunks`. The leaf is fetched only by *The slot at `Keep`*. Nothing is joined or named, and no block is
  returned. An example, with 3 for all numbers: 9 full slots, and an `Edit` with `Keep` 100, `Size` 100 and slot 0 in `Chunks`. It makes exactly 2
  fetches. `Check` opens the same nodes, so a rule that skipped them would let `Check` fetch what `Splice` did not.
- **From inline to more.** The inline bytes below `Keep` become the start of slot 0.

**Depth** follows from §2, up and down. An old root that is a chunk becomes the first entry of a work range. An old
root that is a hole is a range of holes. A top that gets too full splits, and its pieces are the entries of a new level.
A file that becomes all hole has depth 0 at once.

**`used` needs no fetch of its own.** Each entry has that of its child. An old node that was fetched has been
compared with its entry, and the top node with the root. So a wrong number is found before it is used:

| What is found | The error |
|---|---|
| `used` of the old top node is not that of the root | `*MalformedError`, `RuleRootUsed`, with a zero `Ref` |
| A fetched node is not what its entry says | `*MalformedError`, `RuleChild`, with the `Ref` of the node |

A false entry for a child that was not fetched is taken over. The next reader of that child finds it.

**What a truncate fetches**, one after another. All *D*, with a guessed 30 ms for each:

| File | Slots | Nodes, at most | Time |
|---|---|---|---|
| 1 TiB at 1 MiB | 2^20 | 12 | 0.4 s |
| 1 TiB at 4 KiB | 2^28 | 29 | 0.9 s |
| The largest file | 2^31 | 35 | 1.1 s |

**What must be readable.** If a node that `Splice` must fetch cannot be read, the splice fails:

| Change | What it needs |
|---|---|
| Data | The nodes on the way to its slot. Never a neighbour |
| Growth | The nodes on the way to the old end, and the old last chunk if it gets longer |
| Zeros | The nodes on the way, and each neighbour that is joined |
| A truncate | The nodes on the way to the new end, the chunk there if it is cut inside, and each neighbour that is joined |

Zeros and a truncate also need each node with one entry that §6 fetches to decide. Such a node is joined later in the same call, or is
covered by a cell that was joined.

- **Why it fails, and does not leave the neighbour alone.** A tree with two nodes that should be one depends on
  history. The splice would refuse it with `ErrLayout` later.
- **Damage in the part that is cut is never read.** So a truncate removes a damaged node if it ends at the first
  byte of that node or before it.
- **How a user repairs a file with a damaged node:** a truncate to the start of that node or less, a truncate to 0, or a new
  file. A truncate to 0 always works. Another one can fail if a second node, which it must join, is damaged too.

### 8. Bounds and hostile input

**What an attacker can do.** In an encrypted filesystem nobody without the key can make a
block or a root. In a plain filesystem, whoever can write the bucket can make any tree, and
can name it correctly. So every decoder treats its input as hostile, in both modes.

**The checks of a node.** The first that fails is reported. The rules up to `RuleReserved` are judged
first, in the order of the table. The others are judged in the order of the pass below it:

| Rule | A node is refused if |
|---|---|
| `RuleLength` | its length is under 56 or over 65,536 |
| `RuleMagic` | the magic is not `SIND`. In a plain filesystem this also finds a `dirent` block that is named as a node |
| `RuleVersion` | the version is not 1. This is not damage (ADR 0067 §3). A later version keeps the rules `RuleLength` and `RuleMagic` |
| `RuleLevel` | the level is not exactly the one that the walk expects |
| `RuleCount` | the count is 0 or above that of its level, or does not give its length with entries of 40 or 50 bytes |
| `RuleReserved` | one of the 8 reserved bytes is not zero |
| `RuleSpan` | an entry spans 0 bytes; or less than the layout's least, and is not the last entry of the file; or is a leaf, and spans more than a slot |
| `RuleHoles` | two holes are adjacent, or every entry is a hole |
| `RuleSum` | the spans do not sum to the span that the parent gave |
| `RuleShape` | the last 10 bytes of an entry above level 0 are impossible, by the list below |
| `RuleChild` | the node's `used`, its number of entries or its two ends are not what the parent's entry says |

**An entry above level 0 is impossible** if:

- it is a hole, and one of the 10 bytes is not zero;
- it is not a hole, and `used` is 0 or above its span;
- it is not a hole, and the number of entries is 0 or above that of the level below;
- one of the bits 11 to 13 is set.

**The entries are checked from the first, in one pass.** `left` begins as the span that the
parent gave:

1. For each entry: `RuleSpan`, then `RuleHoles` for two adjacent holes.
2. Then, for the same entry: `RuleSum` if its span is above `left`. A hole is compared too. If
   not, the span is taken from `left`. So no sum can wrap.
3. Then, for the same entry: `RuleShape`.
4. After the last entry: `RuleSum` if `left` is not 0, then `RuleHoles` for a node of holes only,
   then `RuleChild`. For a top node, `RuleChild` is not judged.

Each `used` is at most its span, so the sum of them cannot wrap either.

**The checks of a root:**

| Rule | A root is refused if |
|---|---|
| `RuleRootSize` | `size` is above `MaxSize` (§9) |
| `RuleRootDepth` | `depth` is above 3 |
| `RuleRootShape` | `size`, `depth` and `root` are none of the shapes of §1 |
| `RuleRootUsed` | `used` does not fit the shape. `Splice` and `Walk` also compare it with the top node |
| `RuleRootInline` | a byte of `inline` that must be zero is not |

**The check of a leaf:** `RuleLeaf`, if its length is not its span.

**What `Splice` checks beyond that**, on the old root and on each node that it fetches. What fails gives
`ErrLayout`. None of it needs a further fetch:

- A `depth` that the size is too small for. This is judged before any fetch, and it follows the grid. Let *n* be the slots of the old size:
  - `depth` is 1 or more, and *n* is 1;
  - `depth` is 2 or more, and *n* is at most `leafMax`;
  - `depth` is 3 or more, and *n* is at most `upperMax` × `base`.

  With the real grid, the least sizes for the depths 1, 2 and 3 are 2, 1,639 and 2,145,781 slots. A `depth` above 3, which only a small grid
  allows, gets no stricter check before a fetch.
- A top node of level 1 or higher with one entry.
- At level 0, a leaf that is not exactly one slot, or a hole that is not whole slots. Only the last can be shorter.
- Above level 0, an entry that is not a hole and does not cover exactly one range. If it ends with the file, its range is
  the one that §2 gives. A hole can cover any run of ranges. The entries beside a hole decide where it begins and ends, so it needs no
  check of its own.
- Above level 0, two siblings that fit in one node, by their numbers and ends. A sibling of holes counts.

**A new tree can need one level more than the grid has.** Then `Splice` returns `ErrLayout` too (§6, *The work of one level*, step 5). No single
old node shows this, so it is found while the splice goes up. An example is the grid {3, 3, 3, 3} and a file of 15 slots with `depth` 3. The
top node is [*X*, a hole, *Y*]. *X* covers slots 0 to 2, and *Y* covers 12 to 14. Each of the two entries falsely says that its node has 3
entries. Data in slot 6 makes 4 entries at level 2, and there is no level 3.

An honest file can meet this only on a small grid, if its `depthMax` is too small for the file. An example is 22 slots of data on
{3, 3, 3, 3}, which need a depth of 4. `Splice` then returns `ErrLayout` too, also with `Keep` 0. The small grids of §13 have 16 levels, so their
files never come near it.

`Splice` does not look at the rest of the old tree, nor for a stored chunk of zeros.

**No tree can be a loop.** The level goes down by exactly one at each step, so a walk ends
after at most 3 nodes, also if a node names itself. A node also cannot hold its own
SHA-256, except by an attack on SHA-256.

**The decoded form is the plaintext itself.** A `Node` is a view of the bytes that `Fetch`
gave, and nothing is copied. So its size is about 1 times the plaintext, and rule 2 of ADR
0063 §5 allows 8 times. There is no cache of decoded nodes. Each visit checks the node
again, which is one pass over at most 64 KiB.

**What one read can cost, whatever the bucket holds.** Every entry but the last spans at
least 4,096 bytes, and this is checked before its child is fetched:

| For a read of one range of 1 MiB | At most |
|---|---|
| Leaves | 258 |
| Nodes | 258 for each level, and 3 levels |
| Bytes of sound leaves | 1 MiB + 2·`S` |
| Bytes of leaves that lie about their length | 8 × `MaxBody`, since the first one ends the read |

With the cap of §9, the last row is about 128 MiB for one read in a plain filesystem. That counts stored
bytes. A compressed leaf can be short in the bucket, and its plaintext is within the same limit (ADR 0073 §5).

**What one splice can cost, whatever the bucket holds.** Each step of a join doubles the range, so a
level has at most 21 steps. With a depth of at most 3, each step fetches at most two nodes, and there are at most two levels below the
top. So one changed slot, the cut and the new end each cost at most 3 + 2 × 2 × 21 = 87 fetches of nodes (*D*). In a tree that `Splice` made,
the numbers of §6 hold.

**On a small grid a tree can be deeper.** Then one step can fetch one node for each level from its own up to the one below the old top node. Each
place is still fetched at most once. Test 37 judges false entries with an old depth of at most 3. There the 21 becomes the number of times
that `base` doubles until it reaches the longer Ω of the two files. Deeper trees without false entries are judged by their exact fetches (§13).

**The decoder rules of ADR 0063 §5, and the test of §13 that shows each:**

| Rule there | Kept by | Test |
|---|---|---|
| 1. No allocation from a number that was read | A node is a view | 6 |
| 2. The decoded form is bounded | The same | 6 |
| 3. The depth is bounded, and each step goes one lower | `RuleRootDepth`, `RuleLevel` | 7 |
| 4. One block for each level | `ReadAt` holds one node, `Walk` one for each level, `Check` one for each level of the old tree. **`Splice` departs from it**, see below | 14, 19, 27, 37 |
| 5. The same name many times | `Walk` lets the visitor refuse a subtree | 20 |

Rule 6 does not apply, since there is no such cache. Rule 7 is test 6.

**`Splice` departs from rule 4.** It holds the old and new nodes of §6 at once, because it
returns the new ones together. What bounds it is the `Edit`, and not the bucket: nodes are joined only if they fit in one.
The rule wants that no bucket makes strata hold a whole tree, and that still holds.

### 9. The limits

**The largest depth is 3**, so the largest level is 2. §2 has the table. A `depth` above 3 is damage. To allow
one later needs what another version byte needs (§1).

**`MaxFileSize` is `2^31 × C`, and at most 2^62 bytes.** It is inclusive, as in ADR 0007 §1.
2^31 is 2,147,483,648 slots, which is under the 2,197,278,720 that always fit in depth 3.

| `C` | `MaxFileSize` | ADR 0007's limit |
|---|---|---|
| 4 KiB | 8 TiB | 4 GiB |
| 1 MiB, the default | 2 PiB | 1 TiB |
| 16 MiB, the cap of a plain filesystem | 32 PiB | 16 TiB |

- **Why this value.** It is the largest power of two that always fits in 3 levels. Up to chunks of 2 GiB it is 2,048
  times the old limit. At the default chunk size it is twice the envelope of 1 PiB for a whole filesystem.
- **What 2^32 would cost.** 4 PiB at the default and 16 TiB at 4 KiB. A file above about 2.2 × 10^9 slots can then have a
  fourth level. All *D*:

  | | 2^31 slots | 2^32 slots |
  |---|---|---|
  | New nodes for data into a hole | 9 | 12 |
  | Nodes fetched for zeros in one slot | 10 | 14 |
  | Nodes fetched for a truncate | 35 | 40 |
  | Fetches for a cold read of one chunk | 4 | 5 |

  The hostile bounds of §8 grow by a level for every filesystem.
- **Why 2^62.** A larger number is reached only with an encrypted `max-chunk` above 2 GiB.
  Below 2^62, no sum of an offset and a length can pass 2^63, where a Go `int64` and Linux
  file sizes end (ADR 0007, *Sources*).
- **The contract of `vfs` does not change.** ADR 0007's rules on what each call does at the
  limit stay. The new backend gives the new number.
- **A huge sparse file costs little.** ADR 0007 also limited what one request can make the
  server hold. A size of 2 PiB is now one hole and costs no block.

**The cap on the `max-chunk` of a plain filesystem is 16 MiB** (16,777,216 bytes, #260).
An encrypted filesystem keeps the range of ADR 0062 §6. No key protects a plain
configuration object, so whoever can write the bucket can raise its value.

A plain fetch reserves twice the largest body from `FetchBytes`, 256 MiB (ADR 0063 §9). With compression
it reserves 128 KiB more. The largest body is one byte longer than the chunk (ADR 0073 §3). All of
this is derived, for a plain filesystem with either compression:

| `max-chunk` | Fetches at once | Prefetches at once | Chunks in the cache's data share, 192 MiB | One chunk at 100 Mbit/s |
|---|---|---|---|---|
| 1 MiB | 32 | 16 | 191 | 0.08 s |
| 4 MiB | 31 | 15 | 47 | 0.34 s |
| **16 MiB** | **7** | **3** | **11** | **1.3 s** |
| 32 MiB | 3 | 1 | 5 | 2.7 s |
| 64 MiB | 1 | 0 | 2 | 5.4 s |
| 128 MiB or more | 1, alone | 0 | 0 or 1 | 11 s or more |

- **An encrypted filesystem without compression** has the same numbers. With compression, a fetch there
  reserves three times the largest body: 21 fetches at 4 MiB, and 5 at 16 MiB (ADR 0073 §10).
- **Why 16 MiB.** It is a choice. A `READ` is at most 1 MiB, so it touches at most 2 chunks of 1 MiB or more. At 16 MiB
  the whole mount can fetch 7 chunks at once. So 3 cold reads that each cross the edge of a chunk run side by side. At 32 MiB
  only 1 such read does, and at 64 MiB its two chunks come one after the other. A read of 4 KiB already fetches 4,096 times too much. Larger chunks save few
  requests: at 16 MiB, a file of 1 TiB is 65,536 `GET`s.
- **The cap cannot be raised later without a new format number.** A release of v0.3 calls a plain
  configuration object above its cap damaged. It reads that object before `fsinfo`, so a new level
  would not help.
- **So 16 MiB and not 4 MiB.** Both keep the memory within `FetchBytes`, and the default stays 1
  MiB. A cap that is too low can be corrected only by a new format, and a new copy of the files. A
  cap that is too high costs parallel fetches, and only for those who chose large chunks. There is one exception: a plain
  filesystem whose configuration object somebody else raised to the cap. This is why the cap exists. At 16 MiB, 7
  fetches still run at once, and the memory stays bounded.
- **Uploads** have the numbers of fetches with `compression none`, from `UploadBytes`. With compression, an upload
  reserves three times the largest body and about 1.3 MiB (ADR 0073 §10). That is 19 uploads at 4 MiB, and 5
  at 16 MiB.
- **What `--chunk-size` allows today** is 4 KiB to almost 4 GiB, with 1 MiB as the default.
- **What a user with a larger chunk must do.** The larger value exists only in format 2, and
  format 2 is not mounted by v0.3. The user copies the files into a new filesystem anyway.
  They create it with `--chunk-size 16384` or less, or encrypted, with 32768 or less (ADR 0067 §6).
- **What fits.** With `--chunk-size 16384`, every file within ADR 0007's limit fits. With smaller
  chunks, 2^31 chunks are the limit, so 8 TiB at 4 KiB.
- **The change that a user sees** comes at the cutover. ADR 0069 writes the `BREAKING:` line
  and the README. Nothing is written in `CHANGES` now.

**If the metadata block becomes smaller**, these change, and the rules and the
API do not. All *D*:

| Block | Entries at level 0, and *B* | Entries above | Largest depth for 2^31 slots | Inodes in one block |
|---|---|---|---|---|
| 64 KiB | 1638 | 1310 | 3 | 256 |
| 16 KiB | 409 | 327 | 4 | 64 |
| 4 KiB | 102 | 81 | 5 | 16 |

`RuleLength`, `RuleCount`, the limits of level and depth, the inode-file layout, the costs of §2, §6
and §7 and the golden vectors change with them. So the codec's pull request had to wait for the
measurement, which is now done (ADR 0063 §17, O4).

### 10. The package

The package is `internal/tree`. It imports `internal/block` and `internal/seal`, and nothing
else of strata. The new backend, the inode file, directories, the consistency point, `verify`
and prefetch import it. `internal/nfs` and `cmd/strata` do not.

```go
const (
	LeafEntries  = 1638 // entries in a node of level 0, and slots in the shortest range
	UpperEntries = 1310 // entries in a node above level 0
	MaxDepth     = 3    // levels of nodes in one tree
	InlineSize   = 108  // bytes of a file that its inode can hold
	MinSpan      = 4096 // least span of an entry that is not the last of its file
)

// Blocks is what this package asks of the block layer. *block.Layer is one. Fetch returns
// either a *block.Error or, if the caller's ctx ended, the bare ctx.Err(). The two are told
// apart by type.
type Blocks interface {
	Name(k seal.Kind, plaintext []byte) (block.Ref, error)
	Fetch(ctx context.Context, r block.Ref) ([]byte, error)
}

// Layout says how a file is cut into leaves. It is a value and cannot be changed. The
// zero Layout is invalid: New refuses it, its methods that return an error return
// ErrInvalid, and MaxSize returns 0.
type Layout struct{ /* unexported, with the numbers of the grid */ }

// DataLayout is the layout of a regular file or a symlink target: leaves of maxChunk
// bytes, and inline content. It returns ErrInvalid if maxChunk is below 4096 or not a
// multiple of 1024. It does not know the cap of a plain filesystem, which seal enforces.
func DataLayout(maxChunk uint32) (Layout, error)

// InodeFileLayout is the layout of the inode file: leaves of 65,536 bytes, never inline.
func InodeFileLayout() Layout

// MaxSize is the largest size of a file: 2^31 slots, and at most 2^62 bytes.
func (l Layout) MaxSize() uint64

// Root is the part of an inode that describes its tree. Splice makes equal Roots, by ==,
// for equal bytes in one filesystem and one layout. A Root that something else made can
// differ although the bytes are equal.
type Root struct {
	Size   uint64
	Used   uint64
	Depth  uint32
	Name   seal.Name
	Inline [InlineSize]byte
}

// CheckRoot returns a *MalformedError if r breaks a rule of §8. It fetches nothing.
func (l Layout) CheckRoot(r Root) error

// Shape is what a parent's entry says about a child that is a node.
type Shape struct {
	Used      uint64 // bytes under it that are not in holes
	Entries   int    // its number of entries
	HoleFirst bool   // its first entry is a hole
	HoleLast  bool   // its last entry is a hole
}

// Entry is one child of a node. A zero Name is a hole.
type Entry struct {
	Name  seal.Name
	Span  uint64
	Child Shape // the zero Shape for a hole, and in a node of level 0
}

func (e Entry) Hole() bool

// Expect is what the walk knows about a node before it fetches it.
type Expect struct {
	Level int    // 0 to MaxDepth-1
	Span  uint64 // what the parent or the root says that it covers
	Last  bool   // it reaches the end of the file
	Top   bool   // it has no parent, so Child says nothing
	Child Shape  // what the parent's entry says
}

// Node is a checked view of a node's plaintext. It copies nothing, so the plaintext must
// not change while the Node is used.
type Node struct{ /* unexported */ }

func (n Node) Len() int
func (n Node) Shape() Shape      // what an entry for this node must say
func (n Node) Entry(i int) Entry // panics if i is not in 0..Len()-1

// DecodeNode checks plaintext by the table of §8. The error is a *MalformedError with a
// zero Ref, or ErrInvalid if want.Level is out of range or want.Span is above 2^62.
func (l Layout) DecodeNode(plaintext []byte, want Expect) (Node, error)

// EncodeNode returns the plaintext of a node. It returns ErrInvalid for a level or a count
// out of range, a span of 0, two adjacent holes, holes only, spans that sum to more than
// 2^62, a Child that is impossible by §8, or a Child at level 0 that is not the zero Shape.
// Above level 0, Child.Entries of an entry that is not a hole must be from 1 to the largest
// count of the level below. Every other value is ErrInvalid, a negative one included.
// It compares each span with what is left of 2^62 before it adds it. It does not know the
// layout, so it does not check the least or largest span.
func EncodeNode(level int, entries []Entry) ([]byte, error)

// Trees reads and changes the trees of one layout. It holds no state, so all its methods
// can run at the same time. No goroutine outlives the call that started it. Every block of
// a Root that a method is given must be in the bucket (§6), except for next in Check.
type Trees struct{ /* unexported */ }

// New returns ErrInvalid for a nil b or a zero l.
func New(b Blocks, l Layout) (*Trees, error)

// Part is a piece of a file: the len(P) bytes at Off.
type Part struct {
	Off uint64
	P   []byte
}

// ReadAt fills every part, or returns an error. Each part, an empty one too, has Off at or
// after the end of the part before it, Off at most r.Size, and len(P) at most r.Size - Off.
// If not, it returns ErrInvalid before any fetch, and before it writes to any P. No two P may
// share memory, which it cannot check. Without parts it only checks r. After any other error
// the bytes of every P are undefined. When ReadAt returns, nothing writes to any P.
func (t *Trees) ReadAt(ctx context.Context, r Root, parts []Part) error

// Chunk is the whole new content of one slot.
type Chunk struct {
	Index uint64
	Data  []byte // exactly the slot's length in a file of Edit.Size bytes
}

// Edit is every change of a file since its old root.
type Edit struct {
	Keep   uint64  // at most the old size and at most Size; 0 drops the old root unseen
	Size   uint64
	Chunks []Chunk // by ascending Index, each once, each starting before Size
}

// Block is a block that a new tree needs in the bucket.
type Block struct {
	Ref       block.Ref
	Plaintext []byte // a chunk's is the caller's own Data where Splice did not build it
}

// Splice returns the root of the file after e, and the blocks to store, children first.
// It stores nothing. The caller must call Check on the result, and must store every block
// before it lets anything durable name the root and before it gives the root to another
// method of Trees. It must not change a Data before that.
func (t *Trees) Splice(ctx context.Context, old Root, e Edit) (Root, []Block, error)

// Check returns ErrMismatch unless next, with blocks, is the file old after e, by the list
// of §6. It changes nothing, and keeps none of its arguments. With e.Keep 0 it does not look
// at old. It returns ErrInvalid for an Edit that breaks the contract above.
func (t *Trees) Check(ctx context.Context, old Root, e Edit, next Root, blocks []Block) error

// Item is one thing that Walk meets.
type Item struct {
	Off, Span uint64
	Node      bool      // a node; if false, a leaf or a hole
	Level     int       // a node's level; 0 for a leaf or a hole
	Ref       block.Ref // the zero Ref for a hole
	Child     Shape     // what the entry says of a node; for the top node only Used, from the root
	Err       error     // what is wrong with the node; see Walk
}

// Walk calls visit for each item that ends after from, in the order of §11.
func (t *Trees) Walk(ctx context.Context, r Root, from uint64, visit func(Item) (descend bool, err error)) error
```

**When two calls meet.** Nothing happens. A `Trees` holds two values that never change. The
block layer joins equal fetches.

**No state machine and no policy, and one exemption.** This was checked against ADR 0014 and ADR 0018:

- **State.** The state rule reaches state with named states (ADR 0018 §2). A depth, a level, a
  count and the index of the next leaf are values. `Walk` and `Check` run in one goroutine, and have only local values of one
  call. The place that `Check` has reached in each tree is an offset and a path, not a named state. So they need no machine, and E17 does
  not cover them.
- **Exemption E17, from the state rule: how a read or a splice stops.** The code is the fields `stopped`, `err`, `panicked` and
  `panicValue` of `crew`, in `internal/tree/read.go`. They record that no more blocks are to be taken, the first failure, and
  the first panic of a started goroutine (§12). `ReadAt` uses one `crew` for its leaves. `Splice` uses a new one for each level that has
  more than one node to fetch.
  - **Why the rule reaches them.** They are fields that several goroutines share, and `stopped` decides whether a worker can take a
    block. ADR 0018 §3 counts such a flag, `FS.dirty`, as in reach of the rule, and its §4 exempts the sticky error of E6.
  - **Why a table would catch nothing.** `stopped` goes only from false to true, and never back. To set it is legal from either
    value. A later failure or panic is legal too, and does not replace the first. So no event is ever illegal.
  - **What holds the rule instead.** One mutex guards the four fields, and only the methods of `crew` use them while workers run. A
    `crew` belongs to one call, ends with it at the latest, and is never started twice. Tests 16 and 17 show for `ReadAt` that nothing is
    taken after a record, and that the first failure and the first panic are kept. Test 41 shows it for `Splice`.
  - **What ends it.** A way to start a `crew` again, or a third thing that it can be, brings the fields under the rule.
  - **Who else uses it.** ADR 0066 §11 exports `runCrew` as `Each`, for `internal/dir`. The code and the exemption stay as they are.
- **Policy.** The checks of `Splice`, `Check`, `ReadAt` and `Walk` judge arguments and bytes, and not a caller. So
  they are validators (ADR 0014, Assumption 18).
- **What ADR 0069 must look at.** E10 exempts the clamp of `Write` at `MaxFileSize`, in
  `internal/blobfs`. The new backend needs its own answer. It is E31, since 2026-12-28 (ADR 0069 §11).

`docs/vocabulary.md` gains no entry.

### 11. The walk

`Walk` is the leaf iterator of ADR 0061. These use it:

| User | For |
|---|---|
| `vfs.Sparse` in the backend | Data and holes from an offset |
| `verify` (ADR 0070) | Every name, once for each key (below), and the damage |
| Prefetch (ADR 0071) | The leaves after an offset |
| The v0.4 mark, and #266 | Every name, without the subtrees that were seen |

**The order** is that of the file. A node comes before what is under it. Empty and inline
files give no item. A file that is one chunk or one hole gives one item.

**The rules:**

- **A root that breaks a rule of §8** ends the call before any item, with the `*MalformedError`.
- **An item is given if it ends after `from`.** An item can begin before it.
- **A leaf is never fetched.** Its name comes from its parent.
- **`descend` false skips what is under a node.** For a leaf, a hole and an item with `Err` set it
  has no effect.
- **A hole is given with its span.** Two holes from two nodes can be adjacent. The user joins
  them.
- **Damage is given to the visitor.** A node is first given with `Err` nil. If the visitor
  descends and the node cannot be read, or breaks a rule of §8, the same item comes again with `Err` set. If the
  visitor then returns nil, the walk goes on after the node's span. So `verify` can report
  every fault.
- **A node that is not what its entry says** is such damage, with `RuleChild`. Nothing under it is given. So a false `used` in an
  entry hides the subtree. That is right, because `ReadAt` refuses the same node at the same place: no reader reaches what is
  under it. `verify` still reports the node, its place and its span, which is all that the user loses. Other damage under it
  is not reported.
- **The top node is also compared with the root**, whenever it was accepted, whatever was found below it. If the two
  `used` differ, its item comes again with `RuleRootUsed`, after its children. This fault hides nothing by itself. A child can
  still be hidden by a fault of its own.
- **An error from `visit` ends the walk**, and `Walk` returns it unchanged. That is also how
  a user stops early. `descend` is then not looked at.
- **The end of `ctx` and `block.ErrClosed` are never given to the visitor.** They end the
  walk. The type decides: a `*block.Error` goes to the visitor, unless it matches
  `block.ErrClosed`. Any other error of `Fetch` is the end of the caller's `ctx`. `errors.Is` with
  an error of `context` is never used for this, because a timeout of the store can match it (ADR
  0063 §2).
- **`ctx` is looked at directly before each call of `visit`, and nowhere else.** This includes a call that gives an item
  again. So a walk over cached nodes can be stopped too. If `ctx` has ended, `Walk` returns the bare `ctx.Err()` and does not call
  `visit`. `Fetch` is given the caller's `ctx` itself. The list below says what follows.
- **Memory:** one node for each level, at most 192 KiB. It fetches one node at a time. At the start of each `Fetch`, `Walk` holds no
  node but those above the one that it fetches. It has let go of every other node, a refused one included.
- **The stack** has at most one step for each level, whatever the bucket holds, since the level goes down by one at each step (§8).
- **A panic or a `Goexit` of `visit` or of `Fetch`** passes through `Walk`, which has nothing to undo.

**What follows from the rule for `ctx`:**

- The root is checked first, so a malformed root wins over an ended `ctx`.
- A walk that has no item to give returns nil, also with an ended `ctx`.
- A `ctx` that ends in the last call of `visit` changes nothing.
- An error that ends the walk by itself is returned without a look at `ctx`. That is an error of `visit`, and an error of `Fetch`
  that is not for the visitor.
- If `visit` ends `ctx` on a node and returns true, the node is fetched once. Unless that `Fetch` ends the walk by itself, the
  call then returns `ctx.Err()`.
- If `ctx` has ended when a node turns out to be damaged, the call returns `ctx.Err()`, and the damage is not given.

**How a user skips what it has seen.** The same name can be given at another level, with another
span, or with another shape. One of the two places can be malformed while the other is sound. So the name alone is not
enough to skip by. A user visits a name once for each key:

| Item | The key of what was seen |
|---|---|
| A node | the layout, `Ref`, `Level`, `Span`, `Child`, and whether `Off + Span` is the size of the file |
| A leaf | `Ref` and `Span` |

Two places with equal keys are judged alike by every check of a node and of a leaf in §8, and by the comparison of the top node with the
root. So a user that skips by the key misses no false count. A mark
that was given any `Err` is incomplete, and nothing may be deleted on its word. A walk that returned an error is incomplete too, also
if no item had an `Err`.

**`Walk` fetches as demand**, by `Fetch`. For a read-ahead that is against ADR 0063 §9, where
demand goes before prefetch. The nodes are few beside the chunks, and mostly cached. ADR 0071 must
end the `ctx` of each read-ahead walk before it calls `StopPrefetch`, and must limit how many run
at once.

The time has no bound for a hostile tree, by ADR 0063 §5 rule 5. A user that must end skips by the
key above. A mark that needs many fetches at once is v0.4's to design.

### 12. Errors, and what ends a call

```go
var (
	// ErrMalformed is wrapped by every *MalformedError but one with RuleVersion.
	ErrMalformed = errors.New("malformed tree")
	// ErrLayout is returned by Splice for a sound tree that is not on the grid.
	ErrLayout = errors.New("the tree has a shape that this release cannot change")
	// ErrTooLarge is returned by Splice for an Edit.Size above MaxSize.
	ErrTooLarge = errors.New("the size is above the largest of a file")
	// ErrMismatch is returned by Check. It is a fault of strata, and not of the bucket.
	ErrMismatch = errors.New("the new tree does not match the change")
	// ErrInvalid is returned for an argument that breaks the contract of a call.
	ErrInvalid = errors.New("invalid argument")
)

// MalformedError says which rule of §8 a block or a root breaks.
type MalformedError struct {
	Ref     block.Ref // the zero Ref for a root, and from DecodeNode
	Rule    Rule
	Version uint8 // what the block says, for RuleVersion. Else 0
}
```

- For `RuleVersion` the error wraps `seal.ErrNewer` and not `ErrMalformed`, and its text is that of ADR 0067 §3.
- `ReadAt` gives the `*MalformedError` of a node or a leaf the `Ref` of that block. Only that of the root has the
  zero `Ref`.
- In `Item.Err` of `Walk`, the `*MalformedError` of a node has the `Ref` of that node, which equals `Item.Ref`. The one with
  `RuleRootUsed` has the zero `Ref`, as in `Splice`, since the root is what is wrong. `Item.Ref` still names the top node.
- A `*block.Error` is in `Item.Err` as `Fetch` returned it, by `==`.
- The `*MalformedError` that `Walk` returns for a root has the zero `Ref`.
- `Rule` is a `uint8` with the constants of §8, from 1 in the order of the tables: nodes,
  root, leaf. `Rule.String` returns the constant's name without `Rule`, such as `Magic`.
- For every other rule, `MalformedError.Error` returns `malformed tree: rule <Rule>`. With a `Ref` it returns
  `malformed tree: <key> (<kind>): rule <Rule>`. It holds no byte of a plaintext.
- `ErrLayout`, `ErrTooLarge`, `ErrMismatch` and `ErrInvalid` are returned as they are, without a wrapper.

**A malformed tree is not a damaged block.** The object is what its name says, so the block
layer does not mark it `Suspect`. An upload of the same bytes would not help.

**`internal/tree` logs nothing.** It does not know the inode. ADR 0069 logs one `Error` record for
a malformed tree, with the inode, the key, the kind and the rule. It logs one for `ErrLayout` and one for
`ErrMismatch`, with the inode. The limit of ADR 0055 applies to all three.

**What is checked before any fetch**, in this order:

| Call | The order |
|---|---|
| `ReadAt` | The `*MalformedError` of the root, then `ErrInvalid` |
| `Walk` | The `*MalformedError` of the root |
| `Splice`, `Keep` above 0 | The `*MalformedError` of the root, `ErrTooLarge`, `ErrInvalid`, then `ErrLayout` for a depth that the size is too small for |
| `Splice`, `Keep` 0 | `ErrTooLarge`, then `ErrInvalid`. The old root is not looked at |
| `Check` | The `*MalformedError` of the old root if `Keep` is above 0, `ErrInvalid` for the `Edit`, then `ErrMismatch` for the new root, also for another root after an `Edit` that changes nothing. An `Edit` that changes nothing ends here. For any other, then `ErrMismatch` for a `Ref` that is in the list twice. An `Edit.Size` above `MaxSize` is `ErrInvalid` here |

After a fetch, `Splice` returns `ErrLayout` for a sound node that is not on the grid. If the new tree needs a level that the grid does not have, it
returns `ErrLayout` too, before it encodes a node of that level (§8). Nodes of the levels below can have been named by then.

**What `Check` returns for a block**, when it reaches it:

| The block | The error |
|---|---|
| A node of the list with a wrong name, or that `DecodeNode` refuses at that place | `ErrMismatch` |
| A node of the new tree that is not in the list, and not in the old tree by point 8 of §6 | `ErrMismatch`. That node is never fetched. Nodes of a higher level, and those before it in the file, can have been fetched. The one exception is a false shape for the old top node, which is found after its fetch |
| A node of the bucket that is right as the old tree names it, and refused as the new tree does | `ErrMismatch` |
| A node of the new tree with a leaf or a hole at level 0 that breaks point 10 of §6, from the list or from the bucket | `ErrMismatch` |
| Any other fault of a block of the bucket | What `Fetch` says, or the `*MalformedError` with its `Ref` |

**What a call returns:**

| What happens | The call returns |
|---|---|
| `Fetch` or `Name` fails | That error, unchanged. So `errors.Is` finds `block.ErrMissing`, `block.ErrDamaged` and `block.ErrClosed`. `Walk` gives a `*block.Error` to the visitor instead, unless it matches `block.ErrClosed` (§11) |
| The caller's `ctx` ends | What `Fetch` returns for it: the bare `ctx.Err()`. `Walk` returns it also from its own look at `ctx` |
| `ctx` has ended before the call | `ReadAt`, `Splice` and `Check` look at it only through `Fetch`. A call that needs no block succeeds. `Walk` returns `ctx.Err()` before its first item, and nil if it has no item to give (§11) |
| Several fetches of one call fail | The one that failed first in time |

**The first failure stops the rest.** The workers share a context made from the caller's. The
first failure is recorded, and only then is that context cancelled. So the error of a cancelled
fetch is never the one returned. The call waits for all workers before it returns.

**A worker is stopped by the record, and not by a context.** To cancel is not enough, since `block.Layer` returns a cached
block also after `ctx` has ended.

- Before a worker takes a block, it looks at whether the call has recorded a failure, a panic or a `Goexit`. If so, it
  takes none. The look and the take are one step under one lock, so nothing is taken after the record.
- A block that was taken before the record can still be fetched.
- `ReadAt` never looks at a context itself, neither before the call nor during it. A look at the shared context could end a
  worker without a record, and the call would return nil with bytes that nobody filled.
- So if every `Fetch` succeeds and every block is sound, `ReadAt` returns nil and every `P` is filled, also if `ctx`
  has ended.

**A panic, and `runtime.Goexit`:**

| Where | What happens |
|---|---|
| A panic in a goroutine that the call started | It is recovered, since it would end strata. The call cancels, waits for the others, and panics with the same value in the caller's goroutine. This comes before any error |
| `Goexit` in a goroutine that the call started | It is a failure. The call returns an error that matches none of the errors named here |
| A panic or `Goexit` in the caller's own goroutine | A deferred function records it, cancels, and waits for the workers. Then it goes on to the caller, as in ADR 0063 §8 |

**Two faults in one call**, from the strongest:

1. A panic or a `Goexit` of the caller's own goroutine goes on unchanged, whatever a started goroutine did.
2. If started goroutines panicked, the call panics with the value of the first of them in time. This comes before any error, and
   before the `Goexit` of another started goroutine, also if those were earlier.
3. Otherwise the first failure in time decides. The `Goexit` of a started goroutine is one of the failures.

The RPC layer handles a panic in the caller's goroutine as any other. Bytes that were not copied
are never returned as data.

**After an error, `Splice` returns the zero `Root` and no blocks.** Nothing was stored.

**The line to ADR 0069.** This package never returns a `vfs.Status`. This table is what it
recommends to the backend:

| Error | To `vfs` |
|---|---|
| `ErrMissing`, `ErrDamaged`, `ErrMalformed`, `seal.ErrNewer`, `ErrLayout`, `ErrMismatch`, a store's failure, `ErrInvalid` | `vfs.ErrIO` |
| A size above `MaxFileSize` | `vfs.ErrFBig`, decided before this package is called (ADR 0007) |
| The caller's `ctx` | as it is |
| `block.ErrClosed` | as a call on a closed mount (ADR 0033) |

ADR 0068 decides one row in another way. After a store's failure, a call that changes something gets `vfs.ErrJukebox`, and has
changed nothing (its §3). **Since 2026-12-28 a read gets `vfs.ErrJukebox` too**, by the owner's decision O9 (ADR 0069 §5). That section also
says which errors are a store's failure. It gives `vfs.ErrJukebox` for the end of the caller's `ctx`, which has no reader any more.

### 13. How it is verified

`Blocks` is a fake over a map in every test here. None needs a real S3. Only O4 does. Most
sizes below are reached cheaply, since a hole costs no block.

**The canonical builder.** The tests have a second way to make a tree: from the whole content, straight from the
definitions of §2, from Ω down by halves. It is slow and simple. It is in a `_test.go` file. It shares only the encoder with
`Splice`, `encodeNode` of the seam below, and nothing else with `Splice` or `Check`.

- **It is written once, in P3**, for all the tests from 9 to 41. So it takes the content slot by slot from a function, since T11 has 8.8
  GB. It takes the names from a `Blocks`, since T8 is encrypted.
- **It returns** the root, every node with its level, place, span and shape, and the list of the blocks. The list has the children
  first and each `Ref` once.
- **It has exactly one result for each content**, on every grid that `newTrees` accepts and that has enough levels. For 256 slots, 8
  levels are enough on each small grid, and they have 16. A range of `base` slots always fits in a
  node of level 0, because `base` is at most `leafMax`. Above, a range that is one cell of the level below has one entry, so
  it always fits. The levels end, because an `upperMax` of 2 or more makes a cell that is not Ω at least twice as long at each level.
- **Its own tests** compare it with trees that were worked out by hand: the example of §2, cases of test 31, and T4, T5, T9 and T10.

**The codec** (`pat(n)` and `seq(a, n)` as in ADR 0062 §14):

| # | Property | The defect it finds |
|---|---|---|
| 1 | Golden nodes N1 to N5 (below), byte for byte | A wrong offset, order or width |
| 2 | Decoding gives back what was encoded, for counts 1, 2, one below the largest and the largest, at each level | A codec that agrees only with itself at small sizes |
| 3 | `EncodeNode` refuses each case of its comment, the sum that wraps included (below). `Child.Entries` is refused at −1, at 0, at one above the largest count of the level below, and at 2049, whose low 11 bits are 1 | A writer that makes damage |
| 4 | Each rule of §8 refuses a node that breaks only it, and names that rule. With two faults, the first of the order is named. The sum that wraps is `RuleSum` | A check that is missing |
| 5 | `CheckRoot` accepts each shape at its limits: 0, 1, 108, 109, `S`, `S`+1, `MaxSize`. It refuses each case that *The test surface* lists for it | An impossible inode that is used |
| 6 | Fuzzing `DecodeNode`, with the sum that wraps as a seed: no panic, no allocation that grows with the input, and encoding an accepted node gives the same bytes | A second form of one node |
| 7 | A node that names itself, a level that is not one lower, and a depth of 4 are refused, after at most 3 fetches | A loop |
| 8 | `Node.Shape` for nodes that begin with a hole, end with one, both and neither, equals what `RuleChild` accepts. Each of the four fields, wrong alone, is refused | A parent that lies about its child |

**The sum that wraps:** `C` 4096, level 0, `Expect.Span` 8192, `Last` true. The spans are 4096 with a
name, 2^64 − 4096 as a hole, 4096 with a name, and 4096 with a name. Added without a check, they
give 8192.

**Reading:**

| # | Property | The defect it finds |
|---|---|---|
| 9 | Every range that begins or ends within one byte of a slot or node edge equals the model's | An error of one |
| 10 | The same for trees with leaves of random lengths from 4,096 to `S`, made with `EncodeNode` | A reader that assumes the grid |
| 11 | A hole overwrites what was in `P` | Old bytes given to a client |
| 12 | A read makes exactly the fetches of §5, and none for a hole, an inline file or an empty part. Two parts in one leaf fetch it once | A walk of the whole file |
| 13 | At most 8 leaf fetches at once, and exactly 8 when 9 leaves wait. With fewer leaves, exactly as many as there are leaves | No bound, or no parallel fetch |
| 14 | A worker lets go of its leaf before its next fetch, and `ReadAt` lets go of each node | Memory that grows with the range |
| 15 | A leaf one byte shorter or longer than its span is refused | Silent zeros, or a wrong offset |
| 16 | With one failing leaf among 9: that error, all workers ended, and no later write to `P`, under `-race`. The same if the 7 others wait for their `ctx` and then return good bytes: the ninth leaf is never fetched | A write into a reply that was sent, and a worker that only a context stops |
| 17 | `ctx` ends; the layer closes; a fetch panics, and a fetch calls `Goexit`, each once in a started goroutine and once in the caller's: each as §12 says. Also two faults in one call. With 9 leaves, if `ctx` has ended before the call or ends during a fetch, and every `Fetch` succeeds all the same: nil, and the right bytes | A server that dies or hangs, and nil for bytes that nobody filled |
| 18 | The bounds of the hostile table of §8 for a read, for each row | A request that costs without limit |

**How these tests judge without relying on time:**

- **Held fetches (13, 16, 17).** The fake holds each leaf fetch until min(*n*, 8) are in flight. Then the test decides what each
  one does. For test 13 it first waits a short time, in which one fetch too many would show itself.
- **"Ended" (16, 17).** When `ReadAt` returns, no `Fetch` is in progress in the fake. This is checked at once. The number of
  goroutines is asked again until it is back, for at most 5 s, because a goroutine ends a little after its last step.
- **"Lets go" (14).** The fake returns a fresh copy at each `Fetch`. It keeps only a `weak.Pointer` to the copy, and the goroutine that
  asked. At the start of each `Fetch` it runs `runtime.GC`. Then every block that the same goroutine got earlier must be gone, nodes
  and leaves. The caller's goroutine fetches all nodes, and the held fetches make sure that it also fetches a leaf. So each node is
  judged too.
- **Blocks of other goroutines are not judged.** Such a goroutine can be stopped at any instruction, and Go then takes every word of
  its frame for a pointer. An old word there can keep a block that nobody holds.
- **No block of test 14 is shorter than 16 bytes**, since Go puts smaller ones together.
- **What `Walk` holds (19)** is judged as in test 14, but the nodes above the one that is fetched are left out. These are the
  nodes fetched last at each higher level. The test tells places apart, and not names, since one name can be at several places.

**The walk:**

| # | Property | The defect it finds |
|---|---|---|
| 19 | The leaves and holes cover the file without gap or overlap. At each `Fetch`, only the nodes above the one that is fetched are held | A name that the mark misses, and memory that grows with the file |
| 20 | A top node and a node of level 1 that each name one child 1,310 times: a visitor that refuses what it has seen, by the key of §11, ends after 5 fetches. They are the top, and two for each of the two levels below it, since the last place in the file has a key of its own | A `verify` that never ends |
| 21 | One damaged node among many: it comes once more with `Err`, and all items after it still come. The same for a `*block.Error` that wraps `context.DeadlineExceeded` | A `verify` that stops at the first fault |
| 22 | `from` inside a leaf, a hole and a node, at the end, and past it | An error of one in `SeekData` |
| 23 | One leaf name at two spans, and one node name with two shapes, the second one false: the visitor of test 20 still meets both. The false place is not the last of the file, as below | Damage that is skipped as seen |
| 24 | A `used` that is false in the root alone: all items come, then the top with `RuleRootUsed`. In an entry of the top node, with `Root.Used` equal to the false sum: only the child comes again, with `RuleChild`. With `Root.Used` unchanged: the child comes again with `RuleChild`, and the top comes last with `RuleRootUsed` | A false count that nothing finds |

**The nodes of test 23.** The top node is of level 1 and has three entries: *X* with its true shape, *X* with a false but possible
`used`, and another sound node *Y* at the end. `Root.Used` is the sum of the three entries. The items are the top, *X*, its leaves, *X*,
*X* again with `RuleChild`, *Y* and its leaves. The fetches are the top, *X*, *X* and *Y*. If the false place were the last, its key would
differ by the end of the file too. The test would then not notice a key without `Child`.

**The check before each save.** The trees come from the canonical builder.

**The list of a test**, since no `Splice` exists yet, has these blocks. The children come first, and each `Ref` is there once:

- each chunk of `Chunks` that is not all zero, unless the new file is inline;
- the leaf of a built slot (§6), unless it is a hole or inline;
- every node of the new tree, except those that the old tree has before `Keep` at the same place by point 8.

This is the shortest list that is right. Two simpler lists are wrong. The `Ref`s that the old tree does not have leave out a chunk that is
written again with the same bytes, and point 3 refuses that. All blocks of the new tree never use points 7 and 8. Test 25 runs with that list
too. The fake holds only the old nodes that begin before `Keep`, and the old leaf of a built slot. So every other fetch fails.

| # | Property | The defect it finds |
|---|---|---|
| 25 | `Check` returns nil for the built tree of every `Edit` of test 28's kind. It accepts another sound shape of the same bytes: the same leaves and holes under other nodes. It accepts a node that is built and listed although its parent was fetched and left out (below). An `Edit` that changes nothing gives nil for the old root, without a fetch | A check that stops a good save |
| 26 | One fault at a time gives `ErrMismatch`: a change that is left out, also when the new root is the old root; two leaves that change places; an old leaf in place of a new one; a wrong leaf before `Keep`; bytes at `Keep` or after it that came back; a wrong tail of the slot at `Keep`; a block that is missing from the list; a node with a wrong name; a false `used`, count or end, also for a child that is not in the list; a false `used` in the root; a wrong size; another root for an `Edit` that changes nothing. Also the cases below | A check that finds nothing, or that blames the bucket |
| 27 | It never fetches an old block that begins at `Keep` or after it, and skips equal subtrees. With `Keep` 0 it fetches nothing. A write that adds a level is accepted while an old node that it does not touch is missing. What the bucket did wrong is not `ErrMismatch` (below). At each `Fetch` only the old nodes above are held, judged as in test 19 | A check that costs a walk, that fails on damage that the splice did not need, or that blames strata for the bucket |

**The named case of test 25.** The grid has 3 for all numbers. The file has 6 different slots of data, so the top node is over two nodes. The
`Edit` has `Keep` 3·`S` and `Size` 6·`S`, and slots 3 to 5 with their old bytes. The new root is the old root. The list has the three leaves and
the second node. It does not have the top node, which the splice fetched. The result is nil. If the second node is not in the list, the result is
`ErrMismatch`, and that node is not fetched. It begins at `Keep`, so the old tree does not count as having it.

**The named cases of test 27:**

- A write to slot 0, with the old top node missing, gives the `*block.Error` of `Fetch`, by `==`.
- The same write with a damaged old node on the way gives its `*MalformedError`, with its `Ref`.
- `S` is 4096, and the file has 12,388 bytes under one node. `Keep` and `Size` are the old size, and slot 0 gets a chunk. The last leaf is
  missing. The result is nil, and only the old top node is fetched.
- 9 slots of data under a top node [*X*, *Y*, *Z*], with the grid of 3s. `Keep` is 3·`S`, `Size` is 9·`S`, and *X* is missing. The new top node is
  [*X*, a hole]. The result is nil, since *X* ends at `Keep`.

**The named cases of test 26:**

- *A level is left out.* The grid has 3 for all numbers. The file has 24 slots, with data in slots 0, 6 and 23. A write to slot 9
  makes a tree with three levels of nodes. The faulty new top node is [*N1*, *X*]. *N1* is the right new node of level 1. *X* is the old
  node of level 0 over slot 23, where a node of level 1 must be. The result is `ErrMismatch`, without a fetch of *X*.
- *The end is not filled.* The fault is that of the example in §6: *X* is kept, although its last leaf had to grow. There are two
  variants: `S` 4096 with a last leaf of 100 bytes, and `S` 8192 with a last leaf of 5,000 bytes. Only point 10 finds the second.
- *The end is not filled, from depth 0.* `S` is 8192. The old root is one chunk of 5,000 bytes, and the file grows to 3 slots. The
  faulty new top node is that chunk with a span of 5,000, and a hole up to the end. The result is `ErrMismatch`, by point 10.
- *One name for two chunks.* The example of §6 with *X* and *Y*. Also a correct result with one block twice, and one with a block twice that no
  tree reaches. The result is `ErrMismatch` without a fetch.
- *A wrong name that is used everywhere.* The new top node has the right bytes. Its `Block.Ref` and `next.Name` are both 32 bytes of `0x01`.
  Only a `Check` that calls `Name` finds it.
- *Another shape for no change.* The `Edit` changes nothing. `next` is another sound shape of the same bytes, with all its nodes in the
  list. The result is `ErrMismatch` without a fetch.
- *A missing block.* It is a chunk of `Chunks` that is no hole, or a node of the list. It is never the leaf of a built slot, which can be the
  old leaf.

**Writing:**

| # | Property | The defect it finds |
|---|---|---|
| 28 | **The model.** Random edits, points and truncates, against a flat byte slice, with the small grids below and up to 256 slots. It runs with a data layout and with `InodeFileLayout`. Truncates also end inside a chunk, and some chunks are zero but for their last byte. After each point every byte, `used` and the size agree | Everything about bytes |
| 29 | **One tree.** Each root of tests 28 and 30, and the names of all its blocks, equal those of the canonical builder | A tree that depends on history |
| 30 | Every pattern of data and holes in 10 slots, with each small grid. From each one: every write of data and of zeros to one slot, every truncate to a slot's start, and growth to three sizes. With fewer slots, also every truncate to one byte before a slot's end, every pair of slots, and truncates followed by growth. The two tables below give those numbers of slots | A rare split or join |
| 31 | The named cases below | A gap that the session's model found, or a `used` of the wrong node |
| 32 | The new nodes, the nodes that go and the fetches of tests 28 and 30 are within §2's and §6's bounds, for the grid of 8s and at most 256 slots. The depth is at most 3 there. A truncate makes at most 5 steps at level 0 and 2 at level 1, so 10 takes the place of 35. The nodes that go are then at most 9*k* + 13, without those after the cut, and the fetches of an `Edit` of *k* slots at most 10*k* + 13. Real grid: a file of 1,638, 1,639, 2,145,780 and 2,145,781 slots of one repeated chunk has depth 1, 2, 2 and 3 | A cost that this ADR excludes |
| 33 | The list is complete, children first, and each `Ref` once: a fresh fake with only the blocks of all splices reads every byte. The `Ref`s of the list, as a set, are exactly those of *The list of a test* above. With `Keep` 0 they are every node of the new tree, and every chunk that was given and is no hole. The order is that of §6 | A swap that names an absent block, and a node too many |
| 34 | The same edit twice gives the same root and no new name. A chunk is still returned. After a growth, see below | A repair that is lost |
| 35 | `Keep` 0 makes no fetch, also with a malformed and with an off-grid old root. With equal bytes and a missing old node, a fresh fake reads the whole file from the list. A failed splice returns no blocks | A file that cannot be repaired |
| 36 | Two splices from one stored root, the first of them never stored: the list of the second, with the blocks of the stored root, reads every byte | A point that failed, and blocks that nobody stores |
| 37 | An `Edit` that changes nothing fetches nothing. The fetches are exactly those of *The exact fetches* below, so a neighbour that stays is not fetched. With false entries in the old tree, the fetches stay within §8's bound for a splice | Memory or time that the bucket decides |
| 38 | Each case of the table "What must be readable" of §7: with a neighbour missing, a data write succeeds, and zeros or a truncate that join it fail. The same holds for a neighbour that is malformed, that is not on the grid, or whose `Fetch` panics, and for a node that is fetched to decide. A truncate to the start of a damaged node succeeds. With 3 for all numbers and 27 slots of data: a cut to 3 slots, growth to 27 and a write to slot 20 succeed in one `Edit`, while the old node over slot 20 is missing | A damaged file that cannot be written or cut |
| 39 | Each `ErrLayout` case of §8, with an old tree made by hand. That includes the level that the grid does not have. With 3 for all numbers, a tree of 24 slots with data in slots 0, 1, 2 and 23 is accepted. Its hole covers three ranges. `RuleRootUsed` and `RuleChild` for false counts. No case returns blocks | A tree that is changed by rules that it does not follow |
| 40 | `Check` returns nil for every result of tests 28 and 30, and makes no fetch that `Splice` did not make. The `Ref`s are compared with their counts, since two places can have one name | Two readings of this ADR |
| 41 | Tests 13, 16 and 17 for `Splice`, on the real grid, with one changed slot under each of 9 nodes of level 0, under one top node. The fetch of the lone top node is the case of the caller's goroutine. The level with 9 nodes is the case of a started goroutine. At most 8 nodes are fetched at once. All goroutines have ended when it returns. An error gives the zero `Root` and no blocks. A panic, `Goexit`, the end of `ctx` and `ErrClosed` do what §12 says | A splice that hangs, or that leaves work behind |

**The named cases of test 31.** The grid has 3 for *B* and for both capacities:

| Old file | Change | Result | What it finds |
|---|---|---|---|
| 2 slots, data in slot 0 | Grows to 5 slots | One node, [data, hole of 4 slots] | A last cell that does not rise to the longer Ω. It gives two nodes |
| 12 slots, data in slot 0. One node, whose range is 12 slots | Cut to 3 slots | One node, [data, hole of 2 slots] | A stop rule that waits for a range equal to Ω |
| 9 slots, only slot 1 is a hole | Cut to 3 slots | `used` is 2·`S` | The span of the new top gives 3·`S`. The `used` of the old root gives 8·`S` |
| 12 slots, data in slots 0, 9, 10 and 11. [data, hole of 5 slots], a hole of 3 slots, and a node | Cut to 8 slots | One node, [data, hole of 7 slots] | A cell of holes that is not taken as a work range. The first node then stays too short |
| 1 slot with data | Grows to 12 slots, with a chunk in slot 11 | One node, [data, hole of 10 slots, data] | Two changes far apart that are not put into one range |
| 27 slots, only slot 1 is a hole | Cut to 9 slots, and to 3 | `used` is 8·`S`, and 2·`S` | The spans give 9·`S` and 3·`S`. The old root gives 26·`S` |
| 16 slots of data | Grows to 19 slots, with a chunk in slot 18 | The node of level 1 over slots 12 to 23 becomes [node 12–14, node 15–17, node 18]. Node 15–17 is [data, hole of 2 slots]. The fetches are the top, the old node over 12 to 23 and the old node over slot 15 | A new slot after the old end and inside the old Ω that gets no work range |

**More named cases of test 31, for joins.** The grid is the same, with 16 levels. "L1 over 12–23" is a node of level 1 that begins at slot 12 and
whose range ends at slot 23. The fetches are in one right order. All were worked out by hand from §2 and §6:

| | Old file | Change | Result | Fetches | What it finds |
|---|---|---|---|---|---|
| a | 19 slots, data in 0 and 13 to 18 | `Keep` 13 slots, `Size` 48 slots, chunks in 24 to 29 | Level 0 is [data, hole of 23 slots], and one node over 24–26 and one over 27–29. Level 1 is one node over 0–23 with one entry, and one over 24–47 with 3 entries. The top has 2 entries, and the depth is 3 | 5: the top, L1 over 12–23, L0 over 12–14, L1 over 0–11, L0 over 0–11 | A finished cell that is longer than the old cells of the next level |
| b | 48 slots, data in 0 to 24 and 36 to 47 | Cut to 37 slots | L0 over 24–47 is [data, hole of 11 slots, data]. Level 1 and level 2 each have one node over it with one entry. The top has 3 entries, and the depth is 4 | 6: the top, L2 over 24–47, L1 over 36–41, L0 over 36–38, L1 over 24–35, L0 over 24–35 | One finished cell that covers two old cells, and an end that is taken for reached because a level finished one cell |
| c | 48 slots, data in 0 and 24 to 47 | Cut to 25 slots | One node, [data, hole of 23 slots, data], depth 1 | 7: the top, L2 over 24–35, L1 over 24–29, L0 over 24–26, then the nodes over 0–23 of levels 2, 1 and 0 | A sibling whose entry is more than one node away |
| d | 48 slots, data in 0 to 11, 23 and 47 | Zeros in 0 to 11 and 23 | One node, [hole of 47 slots, data], depth 1 | 13: 10 on the ways, then the nodes over 24–47 of levels 2, 1 and 0 | The same on the right side, and work ranges of only holes that wait |
| e | 48 slots, data in 0, 1, 2, 23, 24, 35, 36 to 42 and 47 | Zeros in 1 and 2 | L0 over 0–23 is [data, hole of 22 slots, data]. The depth stays 3 | 4: the top, L1 over 0–23, L0 over 0–2, L0 over 12–23 | A fetch of L1 over 24–35, which is only half of the sibling |
| f | 12 slots, data in 0, 6, 7 and 8 | New data in 0, and zeros in 6, 7 and 8 | One node, [data, hole of 11 slots], depth 1 | 3: the top, L0 over 0–5, L0 over 6–8 | A work range that does not wait. It gives two nodes |
| g | 24 slots, data in 0, 6, 9, 12 and 23 | Zeros in 6 and 9 | L0 over 0–11 is [data, hole of 11 slots]. The top is of level 1 and has 2 entries, and the depth is 2 | 6: the top, L1 over 0–11, L0 over 6–8, L0 over 9–11, L0 over 0–5, L1 over 12–23. Never L0 over 12–23 | A node that is fetched once to decide and once more to join |
| h | 24 slots, data in 0, 6, 9 and 23 | Zeros in 6 and 9 | One node, [data, hole of 22 slots, data], depth 1 | 7: the first 5 of g, L1 over 12–23, L0 over 12–23 | A node that is fetched to decide, and whose child is then joined at once |
| i | 9 slots of data | Cut to 1 slot | The root is the leaf, and the list is empty | 2: the top, L0 over 0–2 | A node over one leaf that is named or listed |
| j | The file of b | Cut to 36 slots | L0 and L1 over 24–47 have the bytes of the old nodes over 24–35. The list has only the new node of level 2 and the new top. The depth stays 4 | 4: the top, L2 over 24–47, L1 over 24–35, L0 over 24–35 | A node that is listed because only its range is another one |
| k | 9 full slots | `Keep` 100, `Size` 100, slot 0 in `Chunks` | An inline root, and an empty list | 2: the top, L0 over 0–2 | A way that is left out for an inline size |

**The exact fetches.** The two trees show which nodes `Splice` fetches, so a test needs no copy of the steps of §6 (*D*, by the last paragraphs of
step 3 there, and for the nodes also *S*, by the session's model below):

1. **The ways.** Each old node that begins before `Keep` and whose range holds a changed slot that begins before `Keep`. The last slot before
   `Keep` counts as §6 says.
2. **The nodes that go by a join.** Only if step 3 of §6 is done, and only for levels below that of the old top node: each other old node that begins
   before `Keep`, if one of these holds:
   - its range lies inside a longer cell of the same level of the new tree, stored or not. At the level of the new top node, that cell is Ω;
   - the new tree does not have its level. A root without a node has no level.
3. **The old leaf** of a built slot, by *The slot at `Keep`*.

With `Keep` 0, or if nothing changed, there are none. The order is that of the P7 table of *The test surface*.

**The second `Edit` of test 34.** There are two forms, and both give the same root and no new name:

- **With the new size as `Keep`.** The second `Edit` has the same `Size` and `Chunks`, and its `Keep` is the size of the new root. The second list
  has only the chunks that are no holes.
- **Literally.** The same `Edit` once more. After a growth this cuts the new part off and writes it again. The list is that of *The list of a test*
  above, which can have nodes. An example, with 3 for all numbers: 3 slots of data, and twice an `Edit` with `Keep` 3 slots, `Size` 6 slots and
  chunks in 3, 4 and 5. The second list has the three chunks and the node over slots 3 to 5, which begins at `Keep`. The top node is not in it.

If the first `Keep` was 0, both forms are the same, and the list is that of every splice with `Keep` 0.

**What P7 adds to these tests.** With it, tests 28 to 41 are whole. The table after it says what P6 had, and is past:

| # | P7 adds |
|---|---|
| 28 | Truncates, also inside a chunk and to an inline size, and zeros over data. An `Edit` can have a cut, growth, data and zeros at once |
| 29, 33, 40 | The new cases. The fetches of `Check` are among those of `Splice`, with their counts |
| 30 | From every pattern of 10 slots: zeros in each slot with data, and a cut to the start of each slot. From every pattern of up to 8 slots: a cut to one byte before the end of each slot. From every pattern of up to 6 slots: zeros and zeros, zeros and data, and data and zeros in each pair of slots, and each cut followed by growth to two sizes, with and without a chunk in the last slot. The session's model ran larger ones |
| 31 | The other rows of the first table, and rows a to k |
| 32 | The bounds that its row gives, for every `Edit`. The new nodes of an `Edit` of *k* slots are at most 9*k* + 10 (§2). Where step 3 of §6 is not done, those of P6 still hold: 9*k* + 7 new nodes and 3*k* + 3 fetches |
| 34 | The literal form, and zeros and cuts in both forms |
| 37 | *The exact fetches* for every case. For false entries, the bound of §8 |
| 38 | The rows for zeros and a truncate, with each fault for a neighbour that is joined and for a node that is fetched to decide |
| 39 | A neighbour that is not on the grid, and an off-grid node on the way of a cut to an inline size |
| 35, 36, 41 | Nothing new. Test 41 is about the nodes on the ways, and a join starts no goroutine |

**What P6 ran of these tests.** No case of P6 has a `Keep` above 0 and below the old size, or zeros over a leaf:

| # | In P6 |
|---|---|
| 28 | Growth, data over data, data and zeros in holes, and `Keep` 0. The new end can be inside a chunk. Some chunks are zero but for their last byte |
| 29 | Whole, for the cases of tests 28 and 30 that P6 has |
| 30 | From every pattern: a write of data to each slot, and growth to three sizes, with and without a chunk in the last slot. For up to 7 slots, also data in every pair of slots |
| 31 | The rows for 2 slots that grow to 5, for 1 slot that grows to 12, and for 16 slots that grow to 19. P6 also writes one chunk into each slot from the old end to 24 slots after it, for files of 2 to 60 slots. The patterns of 10 slots in test 30 do not reach the case of the last row |
| 32 | The new nodes of an `Edit` of *k* slots are at most 9*k* + 7, and its fetches of nodes at most 3*k* + 3. The four files of the real grid are made from the zero `Root` |
| 33 | Whole, for the cases that P6 has |
| 34 | As above |
| 35, 36, 37 | Whole. The nodes that §6 fetches to decide wait for P7 |
| 38 | The rows for data and for growth |
| 39 | Whole, and the same trees with growth and with data |
| 40 | Whole, for the cases that P6 has |
| 41 | Whole |

Tests 28 and 30 run in a fixed number of steps in the merge bar, with a printed seed. All tests of a
pull request together stay under about a minute. The new tests of P6 together aim at about 10 s under `-race` (*G*). With P7, all tests of
`Splice` together aim at 20 s or less under `-race` (*G*).

**The seam.** `Layout` holds the numbers of the grid in one unexported field, `grid grid`, and both constructors set it. The
seam is unexported too. So every test with a small grid or with the builder is in package `tree` itself, tests 25 and 40
included. Such a test can copy a layout and set the field `grid` of the copy:

```go
// grid holds the numbers of §2.
type grid struct {
	base     int // slots in the shortest range
	leafMax  int // entries in a node of level 0
	upperMax int // entries in a node above level 0
	depthMax int // levels of nodes
}

// encodeNode is EncodeNode with the limits of g: levels below g.depthMax, and at most
// g.leafMax or g.upperMax entries in the node and in each child. It does not judge g, and
// does not look at g.base.
func (g grid) encodeNode(level int, entries []Entry) ([]byte, error)

// newTrees is New with a copy of l whose numbers are g. It returns ErrInvalid for what New
// refuses, and unless 1 <= base <= leafMax <= 1638, 2 <= upperMax <= 1310 and
// 1 <= depthMax <= 256.
func newTrees(b Blocks, l Layout, g grid) (*Trees, error)
```

- `New` uses `grid{1638, 1638, 1310, 3}`. `EncodeNode` is `encodeNode` on that grid. `Splice` and the builder call the
  method.
- The small grids of the tests are {3, 3, 3, 16}, {4, 4, 3, 16} and {8, 8, 8, 16}. Only `newTrees` judges a grid, so P2 has
  no test of an impossible one.
- The upper limits of `newTrees` come from the format. A node is at most 65,536 bytes on every grid, which is 1638 or 1310
  entries. The level is one byte, so there are at most 256.
- `CheckRoot` and `DecodeNode` of a layout follow its field `grid`. *The test surface* lists what follows it.
- `MaxSize` does not follow it. It is the lesser of 2^31·`S` and 2^62 for every grid (§9). A small grid cannot hold that many
  slots, and the tests stay far below.
- P2 adds the field and `encodeNode`, and P3 adds `newTrees` (§14).

**What the session's model has shown so far** (*S*). It is a program outside the repo, with one slot as the unit. It
followed the rules of §2 and §6, and compared each result with a tree built from nothing:

- About 2.4 million cases of the rules other than the one for growth alone, with five grids and no failure. The grids were
  (3,3,3), (4,4,3), (4,4,4), (5,5,5) and (8,8,8). The kinds of case were every pattern in up to 10 or 11 slots with every change of
  test 30, truncates followed by growth, every pair of slots up to 7 slots, and random edits up to 256 slots.
- The rule of §6 for growth alone was checked afterwards, as §6 then said it: 2,307,437 cases with the same five grids, and no
  failure. That rule raised the last cell of the old tree step by step. Now Ω is the one work range from the level of the old top node
  up (Assumption 30).
- The rules of §6 for data and growth were then checked in this form, without a join, on 2026-12-23. The model compared each result, node
  by node, with a builder of §2. It used the same five grids, and found no difference:
  - 176,020 systematic cases. They were every pattern of 10 slots with a write to each slot, and with growth to 11, 13 and 25 slots. They
    were also every pattern of up to 7 slots with data in each pair of slots, and with growth to each size up to 29 slots. Growth ran
    without a chunk and with one in the last slot. For 10 slots it also ran with one more chunk in slot 9.
  - 1,792,249 random cases, with up to 256 old slots, growth by up to about 600 slots, 12 chunks and more, and zeros into holes. The old
    trees had depths up to 7.
  - Where the old and the new depth were at most 3, no case went over 9*k* + 7 new nodes or 3*k* + 3 fetched nodes. The nearest was 1 below
    the first. The second was reached exactly.
  - Without a work range for a new slot after the old end and inside the old Ω, about 5% of the random cases failed, and none of the
    systematic ones. The last row of the table of test 31 is that case.
- The rule of §6 for the last slot before `Keep` in a hole was checked too. Without it, 330 of 253,889 cases with (3,3,3) give a
  wrong root. With it, about 574,000 cases with (3,3,3) and (4,4,4) give none. The case of test 31 for it was confirmed.
- With the grid of 8s, 203,175 Edits stayed within the 9*k* + 13 and 10*k* + 13 of test 32. None came nearer than 7 to either.
- It found the two gaps that the first two rows of the table above show. The rules without the two fixes fail.
- The rule "join only if a number of entries falls" fails too.
- With the real numbers: the four depths of test 32, and fills of a full node for ranges from 2^1 to 2^20. Those made at most 3
  new nodes and 2 fetches.
- The rules of §6 for zeros, truncates and joins were checked in a new model on 2026-12-23. It compares the root, the depth and the list with a
  builder of §2. It refuses a second fetch of one place, and a list that is out of order. It found no difference:
  - 4,710,454 systematic cases, with the grids (3,3,3), (4,4,3) and (5,5,4) and every pattern of up to 12, 11 and 11 slots. The changes were
    data and zeros in one slot; zeros and zeros, zeros and data, and data and zeros in each pair of slots; every cut; a cut with data or
    zeros in the last slot; and every cut followed by growth to four sizes, with and without a chunk in the last slot.
  - 5,215,232 random cases, with up to 200 old and 400 new slots, runs of zeros and data of up to 60 slots, and six grids. These were the
    three above, (3,4,3), (1,8,2) and (8,8,6). At most 6 work ranges waited.
  - With the grid (8,8,8), an old depth of at most 3 and up to 256 slots, 2,583,542 cases stayed at least 7 below 10*k* + 13 fetches, and at least
    5 below 9*k* + 10 new nodes.
  - Three controls each failed within seconds in random cases. They left out the chain of fetches to decide, the wait, and the work
    range for a last slot in a hole.
  - *The exact fetches* above were then added to this model, as the text has them. It compared the set of fetched places in each case, in both
    directions, and found no difference in 7,581,149 cases. These were the 4,710,454 systematic cases and 2,870,695 new random ones with the
    same six grids. The trees and results of the new cases agreed too, and at most 6 work ranges waited.
  - This model did not run the real grid.

It did not cover bytes inside a slot, inline files, damage, false entries, or the check of the old tree's shape. Tests 28 to 41
do. §6 says what the model of `Check` covered.

The session also checked the depth limits of §2 and of §9's three block sizes, the sums and the length of N5, and T9 to T11
with their entries and their numbers of blocks.

**The golden vectors.** The session computes the values with two independent programs, as for
ADR 0062. The numbers in these tables were computed by hand. The session has checked those named above, and checks the
others. The nodes:

| Name | Input |
|---|---|
| N1 | Level 0, one entry: name `seq(0x00, 32)`, span 1 |
| N2 | Level 0, three entries: name `seq(0x20, 32)`, span 4096; a hole, span 8192; name `seq(0x40, 32)`, span 100 |
| N3 | Level 1, two entries: a hole, span 6,709,248; name `seq(0x60, 32)`, span 4096, `used` 4096, 1 entry, no hole at an end. The shape fields are `0x0000` and `0x0001` |
| N4 | Level 1, two entries: name `seq(0x80, 32)`, span 13,418,496, `used` 8192, 4 entries, a hole at both ends; name `seq(0xa0, 32)`, span 6,709,248, `used` 6,709,248, 1638 entries, no hole at an end. The shape fields are `0xc004` and `0x0666` |
| N5 | Level 2, 1310 entries. Entry *i*, from 0, has the name `SHA-256` of *i* as 8 big-endian bytes, the span 6,870,269,952, the `used` 6,870,269,952 − 4096·*i*, 1024 entries, and no hole at an end. The shape field is `0x0400`. The spans sum to 9,000,053,637,120 and the `used` to 8,996,541,747,200. The length is 65,516 |

**The values of the nodes.** Each line holds a name, one space and a value. The value is lower-case
hexadecimal, except a byte count in decimal on each `.len` line. `N5.sha256` is the SHA-256 of the
plaintext of N5. A Python program and a Perl program, written apart, gave the same values:

```text
N1.node 53494e44010000010000000000000000000102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f0000000000000001
N1.len 56
N2.node 53494e44010000030000000000000000202122232425262728292a2b2c2d2e2f303132333435363738393a3b3c3d3e3f000000000000100000000000000000000000000000000000000000000000000000000000000000000000000000002000404142434445464748494a4b4c4d4e4f505152535455565758595a5b5c5d5e5f0000000000000064
N2.len 136
N3.node 53494e440101000200000000000000000000000000000000000000000000000000000000000000000000000000000000000000000066600000000000000000000000606162636465666768696a6b6c6d6e6f707172737475767778797a7b7c7d7e7f000000000000100000000000000010000001
N3.len 116
N4.node 53494e44010100020000000000000000808182838485868788898a8b8c8d8e8f909192939495969798999a9b9c9d9e9f0000000000ccc0000000000000002000c004a0a1a2a3a4a5a6a7a8a9aaabacadaeafb0b1b2b3b4b5b6b7b8b9babbbcbdbebf000000000066600000000000006660000666
N4.len 116
N5.sha256 224d147e9b73b24f77ef8658de30f364dc1c71cfca17f9e6561c5f5d51a2d28e
N5.len 65516
```

For the roots, `C` is 4096 and the filesystem is plain. The output is `Root`, and the name
of each block:

| Name | File | `size` | `used` | `depth` | The top node |
|---|---|---|---|---|---|
| T1 | `pat(108)` | 108 | 108 | 0 | none, inline |
| T2 | `pat(149)` | 149 | 149 | 0 | none, one chunk |
| T3 | `pat(4097)` | 4097 | 4097 | 1 | Two chunks, the last of one byte |
| T4 | `pat(4096)`, 4096 zeros, `pat(4096)` | 12,288 | 8192 | 1 | Chunk, hole, chunk |
| T5 | 1639 slots, all zero except the last, which is `pat(4096)` | 6,713,344 | 4096 | 1 | A hole of 6,709,248 and a chunk |
| T6 | 1 TiB of zeros | 2^40 | 0 | 0 | none, the zero name |
| T7 | All zero except the first byte, which is 1 | 10,989,748,225 | 4096 | 1 | A chunk, and a hole of 10,989,744,129 |
| T8 | T3 in an encrypted filesystem with `K` and `id` of ADR 0062 §14 | 4097 | 4097 | 1 | As T3 |
| T9 | 1639 slots, each `pat(4096)` | 6,713,344 | 6,713,344 | 2 | Below |
| T10 | 6552 slots: slots 0 to 1637 and slot 6551 are `pat(4096)`, the rest is zero | 26,836,992 | 6,713,344 | 2 | Below |
| T11 | 2,145,781 slots, each `pat(4096)` | 8,789,118,976 | 8,789,118,976 | 3 | Below |

The entries of the top nodes of T9 to T11:

| Name | Entry | Span | `used` | Shape field |
|---|---|---|---|---|
| T9 | 0 | 6,709,248 | 6,709,248 | `0x0666`, 1638 entries |
| | 1 | 4096 | 4096 | `0x0001`, 1 entry |
| T10 | 0 | 6,709,248 | 6,709,248 | `0x0666`, 1638 entries |
| | 1, a hole | 6,709,248 | 0 | `0x0000` |
| | 2 | 13,418,496 | 4096 | `0x8002`, 2 entries, the first a hole |
| T11 | 0 | 6,870,269,952 | 6,870,269,952 | `0x0400`, 1024 entries |
| | 1 | 1,918,849,024 | 1,918,849,024 | `0x011f`, 287 entries |

T9 has 4 different blocks, T10 has 4, and T11 has 6. T11 names 8.8 GB of chunks, which takes about 3 seconds
(*D*, Assumption 9).

**The values of the roots.** Each T is one `Splice` from the zero `Root`, with `Keep` 0 and one `Chunk` for each slot that is not all
zero. A line with `.root` holds the name of the root, and `T1.inline` the 108 inline bytes. A line with `.block` holds the kind and the
name of one block, in the order of the list. T8 has its names from the sealer of ADR 0062 §14 for `K` and `id`, with the `nameKey` of `data`
and of `indirect` (G1). A Python program that builds from the bottom up and a Perl program that builds from the top down, written
apart, gave the same values. The session also checked T3 and T7 with `openssl`:

```text
T1.root 0000000000000000000000000000000000000000000000000000000000000000
T1.inline 000102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f202122232425262728292a2b2c2d2e2f303132333435363738393a3b3c3d3e3f404142434445464748494a4b4c4d4e4f505152535455565758595a5b5c5d5e5f606162636465666768696a6b
T2.root 7834d0515667e46923f3a6c054268e06bc2301491b8eda225d1f4317918206fe
T2.block.0 data 7834d0515667e46923f3a6c054268e06bc2301491b8eda225d1f4317918206fe
T3.root ffc3cf917bd433a37d273a3527bc010800dd58d59000f8c3cadf61bd5bac5f27
T3.block.0 data d67c656e01756650d77717b0839985a056ec28ffe174601d690fc407a2ceffca
T3.block.1 data 5c62e091b8c0565f1bafad0dad5934276143ae2ccef7a5381e8ada5b1a8d26d2
T3.block.2 indirect ffc3cf917bd433a37d273a3527bc010800dd58d59000f8c3cadf61bd5bac5f27
T4.root c620e1069b0b613b4d6d4d1ebaced01e271907540d418bb09e4fbd5ce23e7197
T4.block.0 data d67c656e01756650d77717b0839985a056ec28ffe174601d690fc407a2ceffca
T4.block.1 indirect c620e1069b0b613b4d6d4d1ebaced01e271907540d418bb09e4fbd5ce23e7197
T5.root 70577f5eefcdcfbfe32b7358a97f0950c5bf60ec81e46ac32487d523f4c2fc94
T5.block.0 data d67c656e01756650d77717b0839985a056ec28ffe174601d690fc407a2ceffca
T5.block.1 indirect 70577f5eefcdcfbfe32b7358a97f0950c5bf60ec81e46ac32487d523f4c2fc94
T6.root 0000000000000000000000000000000000000000000000000000000000000000
T7.root 284e7858fad93f08973820687ac2e86f1f7069b9c459463ae9bea95c72d2718d
T7.block.0 data f0c500e2401e1aee33d11ae25ae14e574820fbdb1731670af1888f88f3c17794
T7.block.1 indirect 284e7858fad93f08973820687ac2e86f1f7069b9c459463ae9bea95c72d2718d
T8.root 1d26ed394da9398c2545bf7f3a2e79bd30d7121baea594e47e4309c91414ec10
T8.block.0 data c0af4812a17b255cb8ff346e08af5202427c78d9fb4fbd477c9b006d0d53242d
T8.block.1 data 589a37f9d26a6b44c686803433d0ff2a6bf867e7ecc29d27c5ad35b8f9b7d295
T8.block.2 indirect 1d26ed394da9398c2545bf7f3a2e79bd30d7121baea594e47e4309c91414ec10
T9.root e1c1be958412ddb7c6b0eacdcdf5aa886d0e250c52907076dea024ef1928c01f
T9.block.0 data d67c656e01756650d77717b0839985a056ec28ffe174601d690fc407a2ceffca
T9.block.1 indirect 204739debdcaeb63ba5d604b616d8b5580beba4fb1216474d5e1b60c81af303b
T9.block.2 indirect ad1d4efc82c2a4f8aacd0472655386f4fb94e2bb81e92f3ce04db548ec7d9649
T9.block.3 indirect e1c1be958412ddb7c6b0eacdcdf5aa886d0e250c52907076dea024ef1928c01f
T10.root 2aa734c31e0022ff74298c13b5eee892b8ecc0dd8bd415b682788ba59af5aa4d
T10.block.0 data d67c656e01756650d77717b0839985a056ec28ffe174601d690fc407a2ceffca
T10.block.1 indirect 204739debdcaeb63ba5d604b616d8b5580beba4fb1216474d5e1b60c81af303b
T10.block.2 indirect 3b07ce3a931aaaff99d14fbefaa4c7451e77ec08a037e29cd9f6a9f77c9dbe85
T10.block.3 indirect 2aa734c31e0022ff74298c13b5eee892b8ecc0dd8bd415b682788ba59af5aa4d
T11.root 1c3dc3bafbcbac73cca518ac08aa724504cd051319faffd358499b9b6d57665f
T11.block.0 data d67c656e01756650d77717b0839985a056ec28ffe174601d690fc407a2ceffca
T11.block.1 indirect 204739debdcaeb63ba5d604b616d8b5580beba4fb1216474d5e1b60c81af303b
T11.block.2 indirect ad1d4efc82c2a4f8aacd0472655386f4fb94e2bb81e92f3ce04db548ec7d9649
T11.block.3 indirect b537c095e1d6dee7864a7aa8a9932868fdde4c1a4abe620c0b176cda324594fb
T11.block.4 indirect 17ab63934ea9f903b0883eba9ef8ead938a0d08a0b6ab4178874419734d0f5b0
T11.block.5 indirect 1c3dc3bafbcbac73cca518ac08aa724504cd051319faffd358499b9b6d57665f
```

**No TLA+ model is due.** A splice is a function of its input, and nothing here is shared. ADR
0013 §1 gives such code to Go tests. `ConsistencyPoint.tla` and `TreeData.tla` stay with ADR
0068, where the order of steps matters.

### 14. The pull requests

| # | What | Shows | Refuses or leaves |
|---|---|---|---|
| P1 | #260: the cap in `checkMaxChunk` of `internal/seal/config.go` | 16 MiB is accepted and 16 MiB + 1 KiB is refused in plain mode, and accepted in encrypted mode | The flag and the README, to ADR 0069 |
| P2 | `internal/tree`: `Layout` with its grid, `Root`, the codec with `encodeNode`, the errors | Tests 1 to 6 and 8, and the `RuleLevel` part of 7 | No fetch yet |
| P3 | `New`, `newTrees`, `ReadAt`, and the canonical builder in the tests | Tests 9 to 18, and the rest of 7 | Trees are built by the tests |
| P4 | `Walk` | Tests 19 to 24, and each row of the P4 table of *The test surface* | Its users |
| P5 | `Check`, with `Edit`, `Chunk` and `Block` | Tests 25 to 27, and each row of the P5 table of *The test surface* | Its caller, to ADR 0068 |
| P6 | `Splice` for data and growth: going down, collecting, splitting, the check of the old shape, the rise to a longer Ω, and `Keep` 0 | Tests 28 to 41 as far as the table *What P6 ran of these tests* in §13 says, T1 to T11, and each row of the P6 table of *The test surface* | It refuses the two cases below |
| P7 | `Splice` for zeros and truncates: the cut, joining, the end below the level of the old top node, and a cut to an inline size. `errNotYet` is gone | Tests 28 to 41 whole, as the table *What P7 adds to these tests* in §13 says, and each row of the P7 table of *The test surface* | The consistency point |

- **P7 changes tests of P6**, because the two cases below succeed now. The tests of `errNotYet` go. The checks that every test of `Splice` makes follow
  the P7 table: a node can be fetched after the old leaf and after a call of `Name`, and the levels go up again there.
- **What P6 refused:** a `Keep` above 0 and below the old size, and a slot that turns from data into a hole. It returned
  the unexported error `errNotYet`, with the text `not supported yet`, and no blocks. P7 removes that error, so the next bullets are past. No
  release could meet it, because nothing imports the package before the cutover.
  - **The cut.** A `Keep` above 0 and below the old size gives `errNotYet` directly after the checks of §12 that need no fetch, the depth
    included, and before any fetch. This holds for an old root that is inline or a hole too.
  - **The hole.** A slot whose old entry is a leaf, and whose given or built content is all zero, gives `errNotYet` after steps 4 and 5
    of §6 succeeded. So every error of a fetch, of a node or of the old leaf comes first. If the old root is one chunk, a given zero
    chunk needs no fetch.
  - **Not refused:** zeros over a hole, zeros over an inline file that is not cut, and everything with `Keep` 0.
- **P6 never refuses the growth of an inline file whose `Keep` is its old size**, also if its bytes are all zero, because an inline
  file has no slots.
- **P6 joins nothing, and never fetches a neighbour.** Data and growth alone need no join (§6). P7 adds the join as a step of its own, below the
  level of the old top node, between the split and the names. Nothing of P6 is undone for it. P7 also makes the work range for a last slot
  before `Keep` that is in a hole above level 0. In P6 that range would hold only holes and change nothing, so P6 leaves it out.
- P1 depends on nothing, and can go first or beside the others.
- P2 had to wait for the measurement of O4 on both stores (§9). The rule held on one, and the owner
  waived the other. So P2 to P6 may merge (ADR 0063 §17, O4).
- P3 needs P2. P4 and P5 need P3. P6 needs P5, and P7 needs P6.
- All of them are for `coder`: they parse bytes from the bucket, or decide what is written.
- A later part adds `Missing` to the package: P4a of ADR 0068 §16.

### 15. Documents changed with the acceptance

`docs/DESIGN.md` is normative. These changes were made on 2026-12-23, together with the acceptance:

| Where | Change |
|---|---|
| §3, the row `max-chunk` | The cap is 16,777,216 |
| §4, *Block sizing* | "fixed 1 MiB today" becomes the slot of `max-chunk` bytes. The text on the chunker gains the least span of 4,096 and what a later chunker must bring (§3) |
| §4, *Block sizing*, the row "Metadata block", "One round trip fetches 1638 references or 256 inodes" | One round trip fetches 1638 references at level 0, 1310 above, or 256 inodes |
| §4, *Block sizing*, the rows "Reference", "40 B" and "Fanout", "1638" | A reference is 40 bytes at level 0 and 50 above. The fan-out is 1638 at level 0 and 1310 above |
| §4, *Block sizing*, the tree "cannot tell one chunker from another" | This is true of the readers. The v0.3 writer refuses a tree that is not on its grid (§3) |
| §4, *Indirect blocks*, the format | An entry above level 0 is 50 bytes, with `used` and the shape field (§1). The reserved bytes stay |
| §4, *Indirect blocks*, "The body is `16 + 40 × count` bytes … the last block of each level is short" | It is `16 + 50 × count` above level 0. Any block can be short |
| §4, *Indirect blocks*, "One structure carries every file, the inode file and the directories included" | Regular files and the inode file are on the doubling grid. ADR 0066 decides the tree of a directory |
| §4, *Indirect blocks*, the six rules | Replaced by the ranges, the cells and the seven rules of §2 |
| §4, "An edit that leaves the number of leaf entries unchanged …" | Replaced: an edit rewrites the changed chunks and at most the nodes of §2's table. A split or a join can move entries between those nodes. Every other node stays as it is |
| §4, "A zero hash on the way down means the region was never written and reads as zeros" | "was never written" becomes "holds only zeros" |
| §4, *Inode record* | The table of shapes of §1. `used` of an inline file is its `size` |
| §4, "a file grows a level by writing one new top block whose single entry is the old root" | Replaced by *Depth* of §7 |
| §4, "with variable-length leaves … `depth` cannot be recomputed" | It is true for fixed leaves too, since the depth depends on the holes |
| §4, *Directories* | ADR 0066 decides the shape of a directory's tree |
| §5, step 2 | "This pass is pure computation and touches no network" goes. The pass can fetch old nodes and one leaf for each file. So it can wait and fail, and holds no lock on the namespace. `Check` runs before the first `Store` |
| §5, "Steps 3 and 4 hold no lock on the namespace" | It is steps 2 to 4 |
| §7 | A tree is at most 3 levels deep. A read fetches at most 8 leaves at once |
| §7, "Depth 3 at a fanout of 1638 covers about 4 PiB" | Depth 3 covers about 2.05 PiB of 1 MiB chunks. `MaxFileSize` is 2 PiB |
| §8, "Shared subtrees are visited once" | The mark skips a subtree by the key of §11, and not by the hash alone. A mark that was given any `Err` deletes nothing |
| §12 | "repacking a level when the number of leaves changes" goes |
| §14, phase 2 | The test with a chunker of adversarial sizes is for the reader. The writer is tested on the grid, against a flat byte slice and not `os.File` |
| §15, *Depth*, "about 2.6 TiB" and "about 4 PiB" | About 2.05 TiB and about 2.05 PiB. A sparse file can have a smaller depth |
| §15, "The inode file's level-1 block", "about 9.4 KiB" | About 11.7 KiB: 16 + 239 × 50 is 11,966 bytes |
| §15, *Which chunker?* | "and nothing else" goes. A later chunker also needs a writer, and a new level (ADR 0067 §1) |
| §15, *Should the inode file be sparse?* | A block of the inode file that is all zero is a hole, at no cost. ADR 0065 decides if freed records become zero |
| §16 | The row of this ADR loses "Proposed". The rows of ADRs 0001 and 0007 point here |

Other documents gained a line that points here, and keep their decisions:

- **ADR 0001**: a `Revised` line. Its decision that entries carry spans stays. This ADR replaces:
  - by §1, that every entry is 40 bytes, and that `root` is the zero hash exactly when the data is
    inline. An empty file and a file of holes have the zero name too;
  - by §2, that levels are packed, that holes are only at the leaf level, that all adjacent holes
    merge, and that a file of holes has depth 1;
  - by §3, that the chunker is an interface and injectable, and that a later chunker is a swap of
    one policy with no other change.
- **ADR 0007**: a `Revised` line. The limit of format 3 is §9's.
- **ADR 0061**: a `Revised` line. The chunker interface of its §1 and §9 is one fixed layout (§3).
  That #18 "can land in any release" holds with a new level (ADR 0067 §1). In §2, decision 1 names the
  40-byte reference of ADR 0001. A reference above level 0 is 50 bytes.
- **ADR 0062**, in two places:
  - §6: the value of the cap. A chunker can change on an existing filesystem with a new level (ADR 0067 §1);
  - §12, "so ADR 0001's fanout of 1638 does not change": it is 1638 at level 0 and 1310 above. This ADR changes it, and not
    encryption.
- **ADR 0063** §5: a `Revised` line, for two rules:
  - `Splice` departs from rule 4, with the bound of §8 here;
  - in rule 5, "each name once" is once for each key of §11 here. Above level 0, a node names one child at most 1,310 times.
    So three levels make about 2.8 × 10^9 leaves, and not 4.4 × 10^9.
- **`docs/nfsv4-assessment.md`**, in three places:
  - it says that holes are only at level 0 and that adjacent holes are merged. Holes can be at every
    level, and two holes from two nodes can be adjacent. `SEEK` is still answered from nodes alone;
  - it says that a chunk of written zeros is not a hole. In format 3 it is one;
  - it calls CLONE a splice of span entries. That holds for whole slots at the same alignment.

## Assumptions

Each is my judgement, and not a requirement that was given, unless it says otherwise. *M* is measured. *S*, *D* and *G* are
as in *Decision*.

1. **The shape** (§2) is the owner's choice of 2026-12-23. The numbers of it are mine: ranges that double, 1638 slots in the shortest, and
   the same rule at every level.
2. **Every all-zero slot is a hole**, also if a client wrote the zeros (§2). Without this rule,
   equal bytes could give two trees. The owner decided this on 2026-12-23.
3. **An all-hole file has depth 0** (§1). It needs no node and no second check.
4. **An entry above level 0 has `used` and the shape field** (§1). 10 bytes are the least that answer both questions. The
   costs without them are *D*. The price is 1310 entries in a node and not 1638, so a file without holes gets its third level at
   2.05 TiB and not at 2.56 TiB, with 1 MiB chunks. The owner decided the 50 bytes on 2026-12-23. The layout of the 10
   bytes is mine.
5. **A node with one entry is kept** (§2). To skip it would save 66 bytes, and break the rule that each step goes
   one level down.
6. **`MaxFileSize` is 2^31 slots, clamped at 2^62** (§9). *D* from the entries. The owner decided the 2^31 slots on
   2026-12-23. The clamp is mine.
7. **The cap is 16 MiB** (§9). The table is *D* from the provisional defaults of ADR 0063 §13.
   The line of 100 Mbit/s is *G*, as an example of a slow one. The owner decided the cap on 2026-12-23.
8. **8 leaves at once** (§5). *G*: a quarter of `Fetches`, so four readers can share the slots.
   At 4 KiB chunks, a cold read of 1 MiB takes 33 rounds.
9. **`Splice` computes names one after another.** *D*: SHA-256 ran at about 3.3 GB/s on one core
   of an Apple M5 Pro, which was measured (*M*, `docs/strata-measure.md` §10). So 256 MiB take about
   80 ms. An older processor can be several times slower. Files can be spliced at the same time.
10. **30 ms for a fetch** (§6, §7). *G*. No measurement of a store was given to me.
11. **The least span is 4,096** (§3). *D* from the least `max-chunk`. It also binds #18.
12. **Neighbours are fetched one after another** when nodes join (§6). A join depends on the one before it. At most
    1.1 s follows from that (*D* from 10).
13. **No cache of decoded nodes** (§8). A check of a full node takes a few microseconds. *G*.
14. **A false count that is found is refused** (§7). Nothing says which of the two numbers is right.
15. **A splice fails if a neighbour that it must join cannot be read** (§7). The other choice is a tree that depends
    on history.
16. **`ReadAt` refuses a node that is not what its entry says**, and does not compare the root (§5). One set of rules for a
    node serves all callers.
17. **`Check` computes the names of nodes again, but not those of chunks** (§6). Chunks would cost a second pass over all
    data. The gap is in the table of §6.
18. **`Check` runs always**, and has no switch. It is cheap beside the uploads (*G*).
19. **Written zeros lower `used`** (§4), and no user needs them to reserve space.
20. **A symlink target above 108 bytes is one chunk** of the data layout. ADR 0052 limits it to
    4,096 bytes, and the least `max-chunk` is 4,096.
21. **The package's name, and `Blocks` as an interface** (§10). It lets the tests use a map.
22. **A panic is raised again in the caller's goroutine** (§12). That keeps what the RPC layer
    does today. It comes before an error, because a fault of strata should not hide behind one.
23. **How a read stops is exempt from the state rule, as E17** (§10). The rule could also be read not to reach a flag without
    named states. I read it as ADR 0018 §3 and E6 do, so the reason is on record.
24. **The sizes of the tests** (the small grids, 10 slots, a minute) are *G*.
25. **A chunker of its own needs a new level (ADR 0067 §1)** (§3). This ADR recommended a field of required features. The owner
    decided for the level on 2026-12-24.
26. **What the codec promises beyond §8** (*The test surface*). `DecodeNode` allocates nothing for a node that it accepts. That
    makes "a view" something that a test can measure. A false pair of a number of entries and two ends has no rule of its own,
    since `RuleChild` always finds it. `MaxSize` ignores a small grid, since only tests have one.
27. **What `ReadAt` promises beyond the steps of §5** (§5, §10, §12, *The test surface*). These are choices: nodes go level by
    level; a call has exactly min(*n*, 8) workers; an empty part must be in order too; a panic comes before an earlier error; and
    `ctx` alone never ends a call. The rule that no two `P` share memory is mine. The 5 s of tests 16 and 17 are *G*.
28. **What `Walk` promises beyond the first text of §11** (§11, §12, *The test surface*). These are choices: `ctx` is looked at before each
    call of `visit` and nowhere else; an ended `ctx` wins over damage that was just found, but not over an error that ends the walk by
    itself; the error for a false `used` in the root has the zero `Ref`; at a `Fetch` only the nodes above are held; `Off` and `Span` are
    not cut to `from`; and a `from` at or above the size is no error.
29. **What `Check` promises beyond the first text of §6** (§6, §12, *The test surface*). These are choices: a `Ref` that is in the list twice
    is always `ErrMismatch`; a node that ends at `Keep` is skipped; the new node is judged before the old one; a leaf in a built slot is judged
    by the bytes of the list, if it is there; `Check` runs in one goroutine; and an old tree off the slots can give `ErrMismatch`.
30. **What `Splice` promises beyond the first text of §6** (§6, §8, §12, §14, *The test surface*). These are choices: Ω is the one work range
    from the level of the old top node up, so data and growth join nothing; a level has exactly min(*n*, 8) workers; the old leaf is
    fetched after every node on a way; work ranges are made one after another; the check of the depth follows the grid; a level that the grid does not have is
    `ErrLayout`; the order of the list; and the place of `errNotYet`. That data and growth need no join is *D*. The session's model then ran in
    this form, with 1,968,269 cases and no difference (*S*, §13). The 72 bytes of an entry in a list are *D*, for the fields that the entry
    must have.
31. **What `Splice` promises for zeros, truncates and joins beyond the first text of §6** (§6, §7, §8, §13, *The test surface*). These are choices:
    - joins are looked at for the whole call or not at all, also for a cut that takes away no whole slot. By *The exact fetches*, a rule for
      each work range would give the same tree and the same fetches (*D*). It would be one more thing to get right;
    - a node with one entry is fetched also if the work range is already full, and its fault ends the call;
    - work ranges are made in the order of the file, and wait;
    - the neighbours are fetched one at a time, after the old leaf;
    - a cut to an inline size fetches the nodes on the way to slot 0, also if slot 0 is in `Chunks`;
    - a node is left out by its first slot and its name, and not by its range.

    The rest is *D*: at most 21 and 11 work ranges wait; every node that is fetched to decide goes in the end; and the two trees show the
    exact fetches. So `Check` needs no change: each old node that it opens is on a way, or lies in a longer cell of the new tree. A list of work ranges
    that wait is a local value of one call, and no state with names. So E17 does not change. The numbers of slots for the patterns in *What P7
    adds to these tests*, and the 20 s, are *G*.

## Alternatives considered

**The four shapes.** At these sizes, all but the split on content have equally many nodes for a file without holes. The numbers
are nodes, with 1 MiB chunks. *S* is from the session's simulations, and *D* is derived:

| Case | Packed | Fixed grid | Split on content | Doubling grid |
|---|---|---|---|---|
| Nodes of a file of 100 GiB without holes | 64 *S* | 64 *S* | 118 *S* | 64 *D* |
| New nodes when one of its chunks is overwritten | 2 *S* | 2 *S* | 2 *S* | 2 *D* |
| New nodes when one gap near its start is filled | 63 *S* | 2 *S* | 3 *S* | 2 *D* |
| New nodes when a chunk is inserted near its start, with chunks cut on content | 61 *S* | 61 *S* | 2 *S* | about 61 *D* |
| Different nodes if all chunks are equal | 3 *S* | 3 *S* | 3 *S* | 3 *D* |
| Nodes of a file of 1 TiB with 641 chunks, one in each 1638 slots | 1 *S* | about 640 *S* | 3 *S* | 1 *D* |
| New nodes for the worst fill in a file of 1 TiB | 642 *D* | 2 *D* | about 641 *D* | at most 4 *D* |

A file of 1 TiB has depth 2 at most, so the worst fill makes 3 nodes of level 0 and the top node. At depth 3 the bound of the
doubling grid is 9, and that of the fixed grid is 3.

**The two grids** for a file of 1 TiB with scattered chunks (*S*):

| Scattered chunks | 100 | 641 | 2,000 | 10,000 | 100,000 |
|---|---|---|---|---|---|
| Nodes, fixed grid | 95 | 411 | 605 | 642 | 642 |
| Nodes, doubling grid | 1 | 1 | 4 | 22 | 162 |
| New nodes for a point with 256 scattered writes, fixed grid | 215 | 211 | 214 | 219 | 216 |
| The same, doubling grid | 1 | 3 | 6 | 21 | 130 |
| Fetches of nodes for that point, doubling grid | 1 | 1 | 4 | 21 | 130 |

- The new nodes of such a point were 51 to 2,549 KiB with the fixed grid, and 28 to 6,212 KiB with the doubling grid. The doubling
  grid's nodes are fewer but fuller. So with very many chunks it writes more bytes, and with few it writes less.
- The doubling grid's points and fetches are from the run with 1310 entries above level 0. Its nodes and the KiB are from an earlier
  run, which gave 134 and not 130 in the last column.
- With scattered chunks in half of the slots or more, the two grids gave the same numbers (*S*).

**Why each of the others lost:**

- **Packed**, the shape of ADR 0001. It has the fewest nodes, and its text existed. It lost for the cost of filling a hole in a large file,
  and for the lost sharing (*Context*).
- **A fixed grid**, where a node of level *L* always covers 1638^(*L*+1) slots. This was the shape of the first draft of this ADR.
  It needs less code: no splits, no joins, no neighbour, and at most 3 new nodes for any write. A study of the
  alternatives recommended it for that reason. A sparse file pays: it has almost one node for each scattered chunk, and
  a cold walk fetches them all. The owner chose the shape that fits more workloads.
- **Nodes split on content**, as a prolly tree. It gives one shape for any chunk lengths, and it alone keeps the nodes after an
  insertion. It lost for three reasons:
  - *The bound can be broken.* Whoever chooses the content can choose where nodes split, also without the key: equal chunks have
    equal names in an encrypted filesystem too. In the session's simulation, one gap filled in a file of 100 GiB of such content
    rewrote 64 nodes, and the grid 2 (*S*). In the worst case every later node changes: 641 nodes or 40 MiB at 1 TiB with 1 MiB
    chunks, and 163,881 nodes or 10 GiB with 4 KiB chunks (*D*).
  - *A limit on the size of a node* needs a rule that depends on what came before it, and that delays the point where two
    versions meet again. The documents of Dolt describe this (*Sources*).
  - *It would need a fourth level* for the largest file, and more nodes for every file (*D*).

**Within the doubling grid:**

- **Put `used` and the shape field into each entry.** This was chosen. The draft with the fixed grid rejected `used` in the entry, since
  only a rare truncate gained from it and every node paid. That reason is gone. Here each split and each join
  above level 0 needs the numbers of children that are not fetched, so ordinary writes gain. Entries of level 0 do not pay.
- **Keep `used` in the header, as that draft did.** A split of a node above level 0 would then fetch up to 819 children (*D*).
- **Let `Walk` give the children of a node with a false `used`**, as that draft did. There the count was in the node, and
  `ReadAt` did not judge it, so the children could be read. Now the entry holds it, and every reader refuses the node. §11 says
  why hiding the children is right, and what `verify` reports.
- **Leave a neighbour alone if it cannot be read.** Then equal bytes could have two trees, and the next change gives `ErrLayout`.
- **Split at a limit and join at a lower one**, as many B-trees do. It saves work for a file at the limit. Its shape depends on
  history.
- **Skip a node with one entry.** See Assumption 5.
- **No check before a save.** It would save a few milliseconds and one pull request. A fault of the splice would then be found by the
  reader, after the old tree is no longer named.

**Of the rest:**

- **Drop the spans.** It would close the format to #18 and to `dirent` blocks.
- **Report `used` as an estimate after a truncate.** Then equal bytes can have two
  roots, and `du` drifts.
- **Let the last chunk stay short when the file grows**, as the proof of concept does. It saves a
  fetch. Then equal bytes can have two trees.
- **Leave written zeros as data.** It saves the look at each slot. Then the same bytes have two
  trees, one from `truncate` and one from `dd`.
- **Leave out every node whose name is old.** It saves calls of `Store`. It loses the repair of a
  missing node (§6).
- **`MaxFileSize` of 2^32 slots.** See §9.
- **`MaxFileSize` of 1 PiB, the envelope.** It is easier to explain at the default. It says nothing
  true at 4 KiB chunks, where the tree holds only 8 TiB.
- **A cap of 4 MiB.** All 32 fetches could run. It takes a choice from users with large files on a
  fast line, and only a new format can give it back (§9).
- **A cap of 32 or 64 MiB.** The whole mount can then fetch 3 chunks or 1 at once. So at most 1 cold read that crosses the
  edge of a chunk runs at a time (§9).
- **A Go interface for the chunker**, as ADR 0061 §9 says. See §3.
- **`Splice` that stores while it goes.** It would hold less memory. The names would not be known
  before the first upload, which breaks #111's hook. `Check` could not come first.

## Consequences

**Better:**

- A write to one chunk writes that chunk and at most about 192 KiB of nodes, wherever it is.
- A sparse file has few nodes. A file without holes has about as many as before.
- Two versions of a file share every node that did not change. Snapshots, the mark and #266 get
  cheaper.
- Equal files have equal roots, also after different histories.
- The hardest property of the write path has one simple test.
- A truncate fetches at most 35 nodes and one chunk, whatever the size of the file. At a guessed 30 ms for each node, the nodes
  take about 1.1 s.
- A fault in the splice is found before it is saved, for the faults of §6's table.

**Worse:**

- The splice is more code than on a fixed grid, and a second piece of code checks it.
- A write of zeros or a truncate can fail because a neighbour is damaged (§7).
- A file that `Check` refuses cannot be saved until its content is written in another way. ADR 0068 §5 goes further: the
  mount then stops writing.
- Growing a file with a short last chunk fetches that chunk once. In practice an append has it
  already.
- With 4 KiB chunks, scattered writes need about 32 times their size in memory for nodes, and 96
  times in the worst case (§6). ADR 0068 has to bound it, and does in its §8.
- A plain filesystem cannot have chunks above 16 MiB.
- An insertion near the start of a file rewrites the later nodes, also after #18 (§3).

**Now hard to change.** All of these are part of format 3 from the first release that writes it. Each but the cap needs
a new version of what holds it, and a new level (ADR 0067 §1, §3). The cap needs a new format number:

- the shape of the tree, with 1638 and 1310;
- the entry above level 0;
- the least span;
- the cap on a plain `max-chunk`, in both directions. Lower it, and a bucket that exists is refused.
  Raise it, and a v0.3 release calls the bucket damaged;
- `MaxFileSize`, in both directions, for the same reasons.

**What the later ADRs must do:**

| ADR | Duty |
|---|---|
| 0065 | Hold the five fields of §1. Take the verifier out of `inline` |
| 0066 | Decide the tree of a directory (§3) |
| 0067 | Decide how a later release can add to format 3. *Done*: a new level (ADR 0067 §1), which also revises ADR 0045 §2 |
| 0068 | See below |
| 0069 | Map the errors, and log them (§12). Say the new limits in `CHANGES` and the README. Say in the README how to repair a file (§7). Never report `used` 0 for dirty data. Limit the nodes that one call of `vfs.Sparse` reads, and report data past that limit. Answer for the clamp at `MaxFileSize` (§10) |
| 0070 | Report a tree that is not on the grid, and a stored chunk of zeros. Both are sound, so it decides how to report them. Decide whether damage in a shared subtree is reported once or for each file (§11). *Settled on 2026-12-29* in its §5: v0.3 reports neither of the two, and damage is reported for each file |
| 0071 | Find leaves with `Walk`. Limit the read-ahead walks, and end their `ctx` before `StopPrefetch` (§11) |
| The v0.4 mark | Skip by the key of §11. Delete nothing after any `Err` |

**The duties of ADR 0068:**

- **Hold dirty chunks and `Keep`.** Use §5's table for each `READ`, and for each chunk that is
  completed. It owes this test: write, reach a point, truncate down, truncate up, then read, and
  write one byte. No byte that was cut comes back.
- **Splice only from a stored root** (§6). After a point that failed, splice again from the last
  stored one, with the lowest `Keep`, the newest `Size` and the newest chunk of each slot.
- **Call `Check` for each file, before the first `Store` of its blocks.** It owes a test that no save goes around it.
- **Call every `Store` before the swap.**
- **Count the memory of nodes, and of the lists of entries** (§6).
- **Tell the backend whether a file has dirty data that is not zero**, so that its `used` is never reported as 0 (§6).
- **One file that cannot be saved must not stop the others.** A splice can fail for damage or
  `ErrLayout`, and `Check` can fail with `ErrMismatch`. Then:
  - the changes of the other files become durable all the same;
  - the file stays whole at its old root, its size included;
  - no `Commit` returns nil while a change of that file that was answered is not durable.

  How it does this is its own decision. So is what a `Commit` of another file returns meanwhile.
- **A splice that must fetch for a second** does not hold up the calls of other files.

**How ADR 0068 meets them**, since 2026-12-25. The list above stays as it was written:

| Duty | How it is met |
|---|---|
| Dirty chunks and `Keep` | ADR 0068 §1, and its test 12 |
| Splice only from a stored root | §1 and §5 there: each point begins at the stored root |
| `Check` before the first `Store`, and every `Store` before the swap | §4 there |
| The memory of nodes and lists | §8 there |
| `used` is never reported as 0 for data | Not named there. It stays as written |
| One file that cannot be saved must not stop the others | Its changes are refused when they come, also after `ErrLayout`. The call judges the blocks that it holds, and has changed nothing (§3 there) |
| The same after `ErrMismatch` from `Check` | **Replaced: the mount becomes `Halted`** (§5 there). No call can be refused for it, since it shows only at the point. It is a fault of strata itself, and what else that fault has made wrong is not known |
| A splice that must fetch | It fetches nothing at a point (§3 there). A call that fetches holds no lock that other calls need (§2 there) |

## What this does not decide

- **When a consistency point runs, and what a write waits for.** ADR 0068 §7 and §9.
- **Whether blocks are uploaded children first.** ADR 0068 §4 uploads them in any order. #266 or v0.4 can still ask for
  one (§6).
- **Chunks cut on content.** #18, by measured gains.
- **Cloning a range between files.** The grid allows it for whole slots at the same alignment. The
  API would gain a chunk that is a name and not bytes.
- **How the v0.4 mark runs in parallel.** The sweeper's ADR.
- **The 64 KiB metadata block.** ADR 0063 §17, O4, confirms it.

## Sources

- `docs/DESIGN.md` §3 to §8, §12, §14 and §15, and ADRs 0001, 0007, 0013 §1, 0014, 0018, 0045, 0061,
  0062 and 0063.
- ADR 0014, read whole: its §1 (the scope and the places left as they are) and Assumption 18, for
  §10 here.
- `docs/adr/exemptions.md`: E6 and E10. `docs/nfsv4-assessment.md` lines 236 to 290 and 578 to 593.
- ADRs 0006, 0033, 0040, 0041, 0052 and 0055 are known here only through what other documents and
  the code say of them, and searches in ADR 0055.
- `docs/strata-measure.md`, `docs/vocabulary.md`, the first 260 lines of ADR 0005, and lines 880 to
  989 of `README.md`.
- `internal/block`, `internal/seal`, `internal/vfs/vfs.go`, `internal/nfs/wire.go`, and parts of
  `internal/blobfs/fs.go` and `cmd/strata/main.go`, at 2e14fe4. `Store` in `internal/block/store.go` compares a
  name with the bytes only when it seals.
- The simulations and the model of the session, of 2026-12-23. They are not in the repo. Their results were given to me, and I did
  not run them.
- Trees whose nodes are split on content, read on 2026-12-23 through a tool that gives extracts and not the raw pages:
  - Noms, <https://raw.githubusercontent.com/attic-labs/noms/master/doc/intro.md>: a rolling hash over the content decides where a
    node ends, so equal content gives an equal tree;
  - Dolt, <https://www.dolthub.com/docs/architecture/storage-engine/prolly-tree>, and its blog posts of 2022-06-27 on the chunker and
    2025-06-26 on balance: content with few different values gave very large nodes, and strict limits on the size delay the point
    where two trees meet again;
  - G-trees, <https://g-trees.github.io/g_trees/>, its first 100,000 characters: whoever supplies the data can make many items fall
    into one node.
- Dividing a region in two while it holds more than *m* items is an old idea for quadtrees: Nelson and Samet, 1987,
  <https://www.cs.umd.edu/users/hjs/pubs/NelsSIGMOD87.pdf>. Known here only from the summary of a web search.
- That NFSv3 has no call that inserts bytes, and how B-trees split and join (§3, *Alternatives*): from memory, with no source opened.
- NFSv3's `maxfilesize`, and how Linux uses it: through ADR 0007, *Sources*. Not fetched again.
- GNU `tar` and files with `st_blocks` 0, from one web search on 2026-12-23. The pages were not
  opened, so this is the search's summary:
  - <https://bugzilla.redhat.com/show_bug.cgi?id=1024268>: small files inside an inode can have
    `st_blocks` 0;
  - <https://bugzilla.redhat.com/show_bug.cgi?id=757557> and
    <https://bugzilla.redhat.com/show_bug.cgi?id=1352061>: `tar` then took files on btrfs for
    holes and saved no data. Whether current versions still do was not checked.

## The test surface

This is what the tests of P1 to P7 are written against. Every signature is in §10 and §12. A
test that needs anything else has found a gap in this ADR.

**P1, in `internal/seal`.** No signature changes.

| Call | Plain, 16,777,216 | Plain, 16,778,240 | Encrypted, 16,778,240 |
|---|---|---|---|
| `NewPlainConfig`, `NewKeyedConfig` | an object | no object, and the error below | an object |
| `ReadUnverifiedConfig` of a canonical object | its `Config` | `ErrConfigDamaged` | its `Config` |
| `UnlockPlain`, `UnlockKeyed` | a sealer, from `UnlockPlain` | `ErrConfigDamaged` | a sealer, from `UnlockKeyed` with the right key |

- The error is `seal: max-chunk 16778240 is not a multiple of 1024 from 4096 to 16777216`. In
  encrypted mode the last number stays 4294966272.
- `UnlockKeyed` gives `ErrConfigDamaged` for the plain object above the cap, and not the
  policy's refusal, since the decoder runs first.
- 4,294,966,272 stays accepted in an encrypted object, and is refused in a plain one.

**P2, in `internal/tree`.** Tests can be outside the package, except those of `encodeNode` and those with a small grid. The
numbers in this table are those of the real grid. The second table has those of a small one.

| Name | What a test may rely on |
|---|---|
| `DataLayout` | `ErrInvalid` for 0, 4095, 4097, 5000 and 3072. It accepts 4096, 5120 and 4,294,966,272 |
| `InodeFileLayout` | `MaxSize` is 2^47. A size of 1 to 108 has a leaf or is a hole, never inline |
| `MaxSize` | 2^43 for 4096, 2^51 for 1 MiB, 2^62 for 4,294,966,272 |
| `CheckRoot` | `nil`, or a `*MalformedError` with a zero `Ref`. The rules are judged in §8's order. A Tree is not compared with the grid or with its top node |
| `RuleRootShape`, data layout | Refuses: `size` 0 with a depth or a name; 1 to 108 with a depth or a name; above 108 with a zero name and a depth above 0; depth 0 with a name and a `size` above `C` |
| `RuleRootShape`, inode-file layout | Refuses: `size` 0 with a depth or a name; a zero name with a depth above 0; depth 0 with a name and a `size` above 65,536 |
| `RuleRootUsed` | Empty and Hole: 0. Inline and Chunk: `size`. Tree: 1 to `size` |
| `RuleRootInline` | For Inline, the bytes from `size` on. For every other shape, all 108 |
| `EncodeNode` | A new slice each time, of exactly 16 + 40·*n* bytes at level 0 and 16 + 50·*n* above. After an error, `nil`. The level is 0 to 2. At level 0 every `Child` must be the zero `Shape`. Above, that of a hole must be, and another must be possible by §8 |
| `Child.Entries` in `EncodeNode` | For an entry above level 0 that is not a hole: 1 to 1638 at level 1, and 1 to 1310 at level 2. Every other value is `ErrInvalid`, a negative one included |
| `grid.encodeNode` | Unexported, so its tests are in package `tree`. With `grid{1638, 1638, 1310, 3}` it gives what `EncodeNode` gives |
| `DecodeNode` | Reads `plaintext`, never writes or copies it. After an error, the zero `Node`. A nil or empty input is `RuleLength` |
| What `DecodeNode` allocates | Nothing for a node that it accepts. For one that it refuses, at most one allocation, the `*MalformedError` |
| `Expect.Level` | `ErrInvalid` below 0 and above 2, before anything of `plaintext` is judged |
| `Expect.Last` | If true, the last entry can span 1 byte or more. If false, every entry spans at least 4,096 bytes, or 65,536 for the inode file |
| `Expect.Span` | `ErrInvalid` above 2^62, before anything of `plaintext` is judged. For 0, `RuleSum` for any node that passes the rules before it |
| `Expect.Top`, `Expect.Child` | With `Top` true, `Child` is not looked at. With `Top` false, `RuleChild` unless `Child` equals `Node.Shape()` by `==` |
| `RuleCount` | 1638 is accepted at level 0, and 1310 above. One entry more than that gives `RuleLength`, since the node is then over 65,536 bytes. A count that does not fit the length gives `RuleCount`. So does a node of level 1 whose entries have 40 bytes |
| `RuleSpan` | At level 0 a leaf of one slot is accepted, and one byte more is refused. A hole has no upper limit but `RuleSum`. Nor has a child above level 0 |
| `RuleShape` | For an entry that is not a hole, `used` 0 and span + 1 are refused, and 1 and the span are accepted. 0 entries are refused. At level 1, 1638 are accepted and 1639 refused. At level 2, 1310 are accepted and 1311 refused. Each of the bits 11 to 13 is refused, also in a hole |
| A number of entries with ends that it cannot have | 1 entry with a hole at an end, or 2 entries with a hole at both. No rule for the parent's entry judges this, and `EncodeNode` accepts it. No sound child has such a shape, so `RuleChild` refuses every sound child |
| `Node.Len`, `Node.Shape`, `Node.Entry` | The zero `Node` has length 0 and the zero `Shape`. `Entry` out of range panics. At level 0, `Entry` gives the zero `Shape` as `Child` |
| `Entry.Hole` | True exactly for the zero name |
| `Rule` | `uint8`. The rules of a node are 1 to 11: `RuleLength`, `RuleMagic`, `RuleVersion`, `RuleLevel`, `RuleCount`, `RuleReserved`, `RuleSpan`, `RuleHoles`, `RuleSum`, `RuleShape`, `RuleChild`. Those of a root are 12 to 16, in §8's order. 17 is `RuleLeaf`. Another value prints as `Rule(<n>)` |
| `MalformedError` | A pointer. `errors.Is(err, ErrMalformed)` holds for every rule but `RuleVersion`, whose error matches `seal.ErrNewer` in its place. `errors.As` gives the rule. The texts are in §12 |
| Two calls at once | Every function of P2 is safe, if nobody changes the input |
| Nil | A nil `*MalformedError` is never returned as an `error` |

**P2 with a small grid**, in package `tree`. A test copies a layout and sets its field `grid`, or calls `encodeNode` on a `grid`:

| What | How it follows the grid |
|---|---|
| `Expect.Level`, and the level of `encodeNode` | 0 to `depthMax` − 1. Every other value is `ErrInvalid` |
| `RuleCount`, and the count of `encodeNode` | At most `leafMax` entries at level 0, and `upperMax` above. One entry more gives `RuleCount`, since the node is still under 65,536 bytes |
| `RuleShape`, and `Child.Entries` in `encodeNode` | 1 to `leafMax` at level 1, and 1 to `upperMax` above level 1 |
| `RuleRootDepth` | A `depth` above `depthMax` |
| `MaxSize`, and so `RuleRootSize` | They do not follow it. They are those of the real grid |
| `base` | Nothing of P2 looks at it |
| Every other rule | It does not follow the grid. `RuleLength` stays 56 to 65,536 |

**P3, in `internal/tree`.** Every signature is in §10, and `newTrees` is in §13. Its tests are in package `tree`:

| Name | What a test may rely on |
|---|---|
| `New` | `ErrInvalid` and a nil `*Trees` for a nil `Blocks` and for the zero `Layout`. It uses the real grid |
| `newTrees` | The same, and `ErrInvalid` unless 1 ≤ `base` ≤ `leafMax` ≤ 1638, 2 ≤ `upperMax` ≤ 1310 and 1 ≤ `depthMax` ≤ 256. It uses the grid that it is given, whatever the layout holds |
| What `ReadAt` calls | Only `Fetch`, and never `Name` |
| The `Ref` of a node | `{KindIndirect, name}` |
| The `Ref` of a leaf | `{KindData, name}` with `DataLayout`, and `{KindInodeFile, name}` with `InodeFileLayout` |
| The order of the checks | The rules of the root, then the parts, then the fetches. Nothing is written to a `P` before the parts were checked |
| The parts | For each, an empty one too: `Off` is at or after the end of the part before it, `Off` is at most `Size`, and `len(P)` is at most `Size` − `Off`. If not, `ErrInvalid` |
| No parts, or only empty ones | nil without a fetch, after both checks |
| The fetches of nodes | Level by level from the top, and in the order of the file in each level. One at a time, in the caller's goroutine |
| The fetches of leaves | They begin after the last node was accepted. min(*n*, 8) workers, for *n* leaves that are not holes. The caller's goroutine is one of them |
| How often | Each node and each leaf once for each of its places that a part touches, also if two places have one name. None for a hole, an inline file and an empty part |
| A root with a false `used` | It is not found, if `CheckRoot` accepts it. The bytes are right |
| The error of a root | A `*MalformedError` with the zero `Ref` |
| The error of a node or a leaf | A `*MalformedError` with the `Ref` of the block. A leaf has `RuleLeaf` |
| The error of `Fetch` | That error itself, by `==` |
| Several faults, panics and `Goexit` | As §12 says. The error for a `Goexit` matches no exported error of `tree` or `block` and no error of `context` |
| The end of `ctx` | It ends the call only through an error of `Fetch` |
| Two calls at once | They are safe on one `Trees`, if no two `P` share memory |

**What P3 does not promise:** which worker takes which leaf; the order of the leaf fetches; when a hole or inline bytes are written;
what is in a `P` after an error of a fetch or of a block; the text of the error for a `Goexit`; and that `New` finds a nil pointer
inside a `Blocks` that is not nil.

**P4, in `internal/tree`.** `Item` and `Walk` are in §10, and the rules are in §11. The tests are in package `tree`:

| Name | What a test may rely on |
|---|---|
| The item of a node | `Node` true, its `Level`, `Ref` `{KindIndirect, name}`, and `Child` as its entry says |
| The item of the top node | `Off` 0, `Span` = `Size`, `Level` = `Depth` − 1, and `Child` = `{Used: r.Used}`, with zeros in its other fields |
| The item of a leaf | `Node` false, `Level` 0, the zero `Child`, and `Ref` `{KindData, name}` with `DataLayout` and `{KindInodeFile, name}` with `InodeFileLayout` |
| The item of a hole | `Node` false, `Level` 0, the zero `Ref` and the zero `Child`. This holds for a hole at every level, and for a root that is a hole |
| `Off` and `Span` | Those of the whole item. They are never cut to `from` |
| An item that is given again | It differs from the first only in `Err` |
| `Err` | nil for a leaf and a hole, and for the first item of a node. The errors are in §12 |
| No item | nil without a fetch, after the check of the root: for an empty file, an inline file, and a `from` at or above `Size`. `from` is never `ErrInvalid` |
| One item and no fetch | A root that is one chunk or one hole |
| What `Walk` calls | `visit`, and `Fetch` for nodes only. Never `Name`. It starts no goroutine. Both run in the caller's goroutine, one call at a time |
| When a node is fetched | After `visit` returned true and nil for it, with `Err` nil, and before the next call of `visit` |
| How often | Once for each such place, also if two places have one name, and not again after a failure |
| A node that ends at or before `from` | It is neither given nor fetched |
| `ctx` | As §11 says |
| Returned by `==`, with no further call of `visit` | An error of `visit`, also for an item with `Err`. A `*block.Error` that matches `block.ErrClosed`. An error of `Fetch` that is no `*block.Error` |
| A panic or a `Goexit` of `visit` or of `Fetch` | It goes on to the caller unchanged, and is never an `Item.Err` |
| What `visit` may do | It may call any method of the same `Trees`, and may keep an `Item` |
| Two calls at once | They are safe on one `Trees` |

**What P4 does not promise:** what a nil `visit` does.

**P5, in `internal/tree`.** `Edit`, `Chunk`, `Block` and `Check` are in §10, and the rules are in §6. The tests are in package `tree`:

| Name | What a test may rely on |
|---|---|
| The order | The old root if `Keep` is above 0, the `Edit`, the new root, the list, then the trees. The first three and the list need no fetch |
| A malformed old root | Its `*MalformedError` with the zero `Ref`. With `Keep` 0 the old root is not looked at |
| `ErrInvalid` | `Size` above `MaxSize`; `Keep` above `Size`; `Keep` above the old size; an `Index` not above the one before it; an `Index` not below the number of slots of `Size`; a `Data` that is not exactly as long as its slot. This holds for an inline `Size` too, whose one slot has `Size` bytes |
| An `Index` near 2^64 | It is refused too. No product wraps: with `S` 4096, an `Index` of 2^52 is not slot 0 |
| `Chunks`, and the list | nil and empty are the same |
| The new root | `ErrMismatch` for a wrong `Size`, for each root that `CheckRoot` refuses, and for an inline root with one wrong byte. Never a `*MalformedError` |
| An `Edit` that changes nothing | nil for the old root, and `ErrMismatch` for another one, without a fetch. The list is not looked at |
| A `Ref` twice in the list | `ErrMismatch` without a fetch |
| A block of the list that is not reached | nil, also with a wrong name or bad bytes |
| An old node that breaks a rule of §8 | Its `*MalformedError` with its `Ref` |
| An old leaf of a built slot with a wrong length | A `*MalformedError` with `RuleLeaf` and its `Ref` |
| A false `used` of the old root | It is not found, if `CheckRoot` accepts it |
| The fetches | Old blocks only, in the order of the file, a node before what is under it. Each place at most once. Nothing that begins at `Keep` or after it. A leaf only for a built slot, and as the last fetch |
| `Name` | Once for each place of a node of the list that is opened, after `DecodeNode` accepted it. Never for a leaf |
| An error of `Fetch` or `Name` | That error itself, by `==`, with no further call |
| `ctx` | `Fetch` gets it as it is. `Check` does not look at it, so a call without a fetch succeeds after it has ended |
| Goroutines | It starts none. `Fetch` and `Name` run in the caller's goroutine, one call at a time |
| A panic or a `Goexit` of `Fetch` or `Name` | It goes on to the caller unchanged |
| The arguments | They are not changed and not kept. Two calls at once can share them, on one `Trees` |

**What P5 does not promise:** which error comes if there are faults at two places; and what an old tree with leaves that are not on slots
gives, except that it is not nil for a new tree with other bytes.

**P6, in `internal/tree`.** `Splice` is in §10, and the rules are in §6, §8, §12 and §14. The tests are in package `tree`. They can use the
unexported `newTrees`. The P7 table below replaces some rows of this one, and names them:

| Name | What a test may rely on |
|---|---|
| The order of the errors, all before a fetch | With `Keep` above 0, the `*MalformedError` of the old root. Then `ErrTooLarge` for a `Size` above `MaxSize`. Then `ErrInvalid`. Then, with `Keep` above 0, `ErrLayout` for the depth. Then `errNotYet` for a cut |
| `ErrInvalid` | Every case of the row `ErrInvalid` of P5, but for a `Size` above `MaxSize` |
| `Keep` 0 | Nothing of the old root is looked at. There is no fetch, and never `errNotYet` |
| An `Edit` that changes nothing | The old root and no blocks, without a fetch. It comes after the errors above |
| The `Ref` of an error | The zero `Ref` for the old root and for `RuleRootUsed`. That of the block for a node, and for the old leaf with `RuleLeaf` |
| An error of `Fetch` or `Name` | That error itself, by `==` |
| `ctx` | It acts only through `Fetch`. A call without a fetch succeeds after `ctx` has ended |
| The fetches | Each old node on a way of §6 once for each of its places. Then the old leaf of a built slot, if it is a leaf, as the last fetch. Nothing else |
| The workers | A level with *n* nodes to fetch has exactly min(*n*, 8), the caller's goroutine included. The next level begins after the last node of this one was accepted |
| One node or one leaf to fetch | The caller's goroutine fetches it, with the caller's `ctx` or one made from it |
| Several faults, panics and `Goexit` | As §12 says, inside one level |
| `ErrLayout` for a node | It comes for a node that `DecodeNode` accepted, and for the top node after `RuleRootUsed` |
| A level that the grid does not have | `ErrLayout` after all fetches |
| `errNotYet` for a hole | After all fetches |
| `Name` | In the caller's goroutine, one call at a time, after the last fetch. Its kind is that of a leaf of the layout, or `KindIndirect` |
| The list | The blocks and the order of §6. The `Plaintext` of a chunk that was given is the caller's `Data`, and not a copy |
| After an error | The zero `Root`, and a list of length 0 |
| Nil and empty | They are the same for `Chunks`, and for the list that is returned |
| The arguments | They are not changed, nor are the bytes that `Fetch` returned. Two calls at once can share them, on one `Trees` |
| The growth of an inline file | No fetch, and never `errNotYet` if `Keep` is the old size |
| A short last chunk that gets longer | It is fetched once. If its slot is in `Chunks`, it is not fetched |

**What P6 does not promise:** the order of the fetches in one level; how often `Name` is called; which error comes if two nodes of one level
have a fault; and whether nodes were named before an `ErrLayout` for a level that the grid does not have.

**P7, in `internal/tree`.** No signature changes. Every row of the P6 table stays, but for those that the last column names. **Joins are looked at**
means that step 3 of *The work of one level* in §6 is done:

| Name | What a test may rely on | Replaces in P6 |
|---|---|---|
| The order of the errors, all before a fetch | With `Keep` above 0, the `*MalformedError` of the old root. Then `ErrTooLarge`. Then `ErrInvalid`. Then, with `Keep` above 0, `ErrLayout` for the depth. Nothing more | The order of the errors |
| `errNotYet` | It does not exist | `errNotYet` for a hole |
| `Keep` 0 | Nothing of the old root is looked at, and there is no fetch | `Keep` 0 |
| Which blocks are fetched | Exactly those of *The exact fetches* in §13, each place once | The fetches |
| The order of the fetches | First the nodes on the ways, level by level from the top, with min(*n*, 8) workers for each level. Then the old leaf of a built slot. Then the nodes that decide and the neighbours that are joined | The fetches |
| The fetches after the old leaf | One at a time, in the caller's goroutine, with the caller's `ctx` or one made from it. A node comes after the node that has its entry | |
| Who judges such a node | As for a node on a way: `DecodeNode` with the `Expect` of its entry, then the grid. So the errors are a `*MalformedError` with its `Ref`, or `ErrLayout` | |
| A fault of such a node | It ends the call, also for a node that was fetched only to decide. No fetch follows | |
| A panic or a `Goexit` of its `Fetch` | It goes on to the caller unchanged | |
| `Name` | In the caller's goroutine, one call at a time, and never during a fetch. The first call comes after the nodes on the ways and the old leaf. It can come before the fetch of a neighbour. Not at all for an inline new content | `Name` |
| A call that looks at no joins | Every row of P6 holds, but for those about `errNotYet`. No neighbour is fetched, and `Name` comes after the last fetch | |
| An inline file | No fetch, also if it is cut | The growth of an inline file |
| A cut to an inline size | The nodes on the way to slot 0, then the old leaf by *The slot at `Keep`*. An empty list. The bytes are those below `Keep`, and then zeros, or those of the chunk | |
| A level that the grid does not have | `ErrLayout` after all fetches, as in P6 | |

**What P7 does not promise:** which error comes if two of the nodes that are fetched after the old leaf have a fault; and the order of those
fetches, but for what the table says.
