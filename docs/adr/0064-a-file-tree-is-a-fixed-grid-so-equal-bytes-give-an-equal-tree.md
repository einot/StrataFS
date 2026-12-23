# 0064. A file tree is a fixed grid, so equal bytes give an equal tree

**Status:** Proposed
**Date:** 2026-12-23
**Issue:** #15 (phase 2), with #18, #111, #260 and #266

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
- A metadata block is at most 64 KiB of plaintext, if the measurement of O4 confirms it
  (ADR 0063 §13).
- An envelope of 10^8 files and 1 PiB in one filesystem (ADR 0061 §2).
- Fixed chunks in v0.3. Chunks cut on content are #18, and do not gate v0.3.
- No block is deleted in v0.3 (ADR 0061 §3).
- The rules for decoders of ADR 0063 §5, and its rule that a read lets go of each chunk
  after it has copied from it (§6).

**One thing in the present text does not work well.** `docs/DESIGN.md` §4, from ADR
0001, packs the leaf entries left to right, and a hole of any length is one entry. So
the place of an entry depends on how many holes are before it. A write that fills part
of a hole adds an entry, and every later entry of the file moves:

- In a file of 1 TiB with 1 MiB chunks, one write near the start can rewrite 642 nodes,
  about 40 MiB. v0.3 never frees the old ones.
- Every moved node gets a new name. So two versions of the file share almost no nodes,
  and #266 and the v0.4 mark cannot skip equal subtrees.

Virtual machine images, databases and downloads that write at random places into a
sparse file all do this. §2 proposes another shape.

## Decision

In this ADR:

- `C` is the filesystem's `max-chunk`.
- `S` is the length of a slot in the layout at hand: `C` for a file, and 65,536 bytes for
  the inode file.
- A **slot** is one place on the grid of §2. Slot `i` of a file holds its bytes from
  `i·S` to `(i+1)·S`. The last slot can be shorter.
- A **leaf** is a chunk of the file, or an inode-file block of the inode file.
- A **node** is an `indirect` block.
- The **zero name** is 32 zero bytes. It stands for a hole.

### 1. The byte format

**One field of a node changes** from `docs/DESIGN.md` §4: the 8 reserved bytes now hold
`used`. Integers are big-endian:

| Offset | Size | Field | Value |
|---|---|---|---|
| 0 | 4 | magic | ASCII `SIND` |
| 4 | 1 | version | 1 |
| 5 | 1 | level | 0: the children are leaves. *n*: the children are nodes of level *n*−1 |
| 6 | 2 | count | 1 to 1638 |
| 8 | 8 | used | The number of bytes under this node that are not in holes |
| 16 + 40·*i* | 32 | name of child *i* | A name, or the zero name |
| 48 + 40·*i* | 8 | span of child *i* | The number of file bytes that the child covers |

The body is `16 + 40 × count` bytes, with no padding. A full node is 65,536 bytes.

**What `used` of a node is.** At level 0, it is the sum of the spans of the entries that are
not holes. Above, it is the sum of the `used` of the children. So it follows from what is
under the node, and a node stays a function of its content alone. §7 says why it is there.

**What a reader can check of it:**

| Where | The check |
|---|---|
| One node of level 0 | `used` is exactly the sum |
| One node above level 0 | `used` is from 1 to the sum of the spans that are not holes |
| A node and some of its children | What remains of `used` fits the children that were not fetched (§7) |
| A node and all its children | `used` is exactly the sum. `Walk` checks this where the visitor refused no child (§11) |

**What is redundant, and therefore checked.** The level and the count take 3 bytes and follow
from the walk and the length. The spans take 8 bytes in each entry, and follow from the grid.
They find a wrong reference (§8), and the spans leave room for #18 (§3).

**Room for growth** is the version byte. Another value needs a new format number (ADR 0045 §2), or a
required feature in `fsinfo` if ADR 0067 adds that field (§3). A reader refuses a value that it
does not know.

**The root pointer.** ADR 0065 owns the inode record. It must hold these five values for
a tree. The offsets of `docs/DESIGN.md` §4 already do:

| Field | Width | Meaning |
|---|---|---|
| `size` | 8 | The length of the file in bytes |
| `used` | 8 | The bytes that are not in holes (§6) |
| `depth` | 4 | The number of levels of nodes, 0 to 3 |
| `root` | 32 | The name of the top block, or the zero name |
| `inline` | 148 | The content, if `size` is 1 to 148 |

**The shapes of a root.** A root that v0.3 writes for a regular file has exactly one of these
shapes. *The test surface* lists what a reader refuses as damage:

| Shape | `size` | `depth` | `root` | `used` | `inline` |
|---|---|---|---|---|---|
| Empty | 0 | 0 | zero | 0 | see below |
| Inline | 1 to 148 | 0 | zero | `size` | the content, then zeros |
| Hole | above 148 | 0 | zero | 0 | zeros |
| Chunk | 149 to `C` | 0 | the chunk's name | `size` | zeros |
| Tree | above `C` | 1 to 3 | the top node's name | that of the top node | zeros |

- **While `size` is 0, `inline` can hold the verifier of an EXCLUSIVE create** (ADR 0041).
  ADR 0065 takes it out before it makes a `Root`. In a `Root` of size 0, `inline` is zero.
- **The inode file has no inline shape.** ADR 0065 says where its root is.
- **The limits in the table are those of §2's grid.** A reader accepts a Tree of a `size`
  up to `C` too, since another chunker could write one (§3).

### 2. The grid

**The rule.** A node of level *L* always covers the same slots, whatever the file holds.
Node *k* of level *L* covers the 1638^(*L*+1) slots from `k·1638^(L+1)`. Only the end of
the file cuts it short.

Six rules give each sequence of bytes exactly one tree. They replace the six rules of
`docs/DESIGN.md` §4:

1. **The chunks are slots.** Every chunk but the last is `S` bytes. The last holds the
   rest of the file. A chunk is never shorter than its slot.
2. **A slot whose bytes are all zero is a hole**, however the zeros came there.
3. **A node whose slots are all holes is not stored.** It is a hole in its parent. If the
   whole file is a hole, the root is the zero name and `depth` is 0.
4. **Adjacent holes in one node are one entry.** Its span is the sum of theirs. Holes in
   two nodes are never joined.
5. **`depth` is the least that fits.** For *n* slots it is the smallest *d* ≥ 0 with
   *n* ≤ 1638^*d*, except for the whole-file hole of rule 3.
6. **Spans and `used` add up.** The spans of a node sum to its parent's entry for it, and
   the spans of the top node sum to `size`. Each `used` is the one that §1 defines.

A regular file of 1 to 148 bytes is inline and has no slots. So it is never a hole, also if all its
bytes are zero, and its `used` is its `size`.

Holes can be at every level. A file with no hole has the shape that `docs/DESIGN.md` §4 gives
today.

**Equal content gives an equal tree.** In one filesystem, a tree that `Splice` made is a
function of the file's bytes alone (§6). The history of writes does not matter. This gives:

- **Equal subtrees have equal names**, at equal places. #266 and the v0.4 mark can skip a
  subtree that they have seen, by the key of §11. A comparison of two versions costs only what
  differs.
- **Storing again costs nothing.** A write that is repeated gives the names that the
  bucket already has.
- **One simple test**: two histories that end with equal bytes must end with equal roots.

**What it does not say:**

- **It holds inside one filesystem.** Another `max-chunk` or another key gives other names.
- **It holds for trees that `Splice` made**, starting from an empty file. In a plain
  filesystem, somebody else can put another sound tree of the same bytes in the bucket. An
  example is a tree that stores a chunk of zeros. Such a tree reads correctly.
- **For any tree, equal names mean equal content.** Unequal names prove nothing.

**What it costs to change one chunk** inside the file:

| | The grid | The packed shape of today |
|---|---|---|
| Write into data | `depth` nodes, at most 192 KiB | the same |
| Fill a hole in a file of 1 TiB, 1 MiB chunks | 2 nodes, at most 128 KiB | up to 642 nodes, about 40 MiB |
| Fill 256 scattered holes there, in one consistency point | up to 257 nodes, about 16 MiB | the same 642 nodes at most, about 40 MiB |
| Nodes shared with the version before, after a write that fills part of a longer hole | all but `depth` | at worst only those before the write |

**What the grid costs:**

- **A sparse file can have many more nodes.** It has one level-0 node for each range of
  1,638 slots that holds data. The packed shape needs one for each 1,638 entries.
- **The depth of a file follows its size**, and not what it holds.
- **An example of both.** A file of 1 TiB holds 641 chunks, one in each range. The grid has
  642 nodes, and the packed shape has 1. A cold walk of the file makes 642 fetches and not 1.
  A cold read of one chunk makes 3 fetches and not 2.
- One long hole can take an entry in more than one node. That is at most two entries for
  each level.
- A write of zeros is looked at (§4).
- A file that grows must fill its old last chunk with zeros (§7).
- It does not fit leaves of different lengths. See §3.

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

**What a later chunker must bring:** its own writer, and its own rule for the shape. The
writer of v0.3 refuses a tree that is not on the grid with `ErrLayout`, which is not damage.
The node format can stay.

**What it costs a user.** An old release must not write to a bucket with such trees. ADR 0067
decides whether `fsinfo` has a field of required features:

| `fsinfo` | What #18 needs | What a user who wants it does |
|---|---|---|
| With the field | A new feature in it. An old release refuses the mount | Nothing. Files change as they are written |
| Without it | A new format number (ADR 0045 §2) | Copies all files into a new filesystem once more |

ADR 0061 says that the chunker "can land in any release", and ADR 0062 §6 that it can change
on an existing filesystem. After this ADR both hold only with the field. So ADR 0067 must hold
such a field, or say why not, with this cost.

**Why v0.3 does not settle #18's shape now.** It would be work for a feature that is not
decided, and #18 has no measurement yet (ADR 0001).

**Directories.** `dirent` blocks have different lengths, so they are not on this grid. They
can use the node format. ADR 0066 also needs an index by name, which a node does not hold.
So ADR 0066 decides the shape and the writer of a directory's tree, and its least span.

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
about 80 MiB. A read still fetches two nodes and one chunk. A write still replaces two
nodes.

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

1. Check the root (§8). Give inline bytes and holes without a fetch.
2. Find the leaves of all parts, from the top down, in the order of the file. Fetch one
   node at a time. Take from it the names that are needed, and let go of it before the
   next fetch.
3. Fetch the leaves, at most 8 at once. Each worker fetches one leaf, checks its length,
   copies from it, and lets go of it before it takes the next.

**The bounds**, for one contiguous range:

| What | Bound |
|---|---|
| Blocks of a read of *n* bytes in a sound v0.3 tree | `n/C + 2` leaves, and at most 2 nodes for each level while *n* ≤ 1638·`C` |
| Memory of a 1 MiB read, beside the reply | One node, or one leaf for each worker. The list of leaves is at most about 16 KiB |
| Leaves fetched at once by one read | 8, a quarter of the block layer's 32 slots |

- **Each node and each leaf is fetched once for each place that it has in the tree**, however
  many parts touch it. Two places with one name are two fetches, which the block layer joins
  or serves from its cache. An empty part fetches nothing.
- **The caller's goroutine is one of the workers.** So a read of one leaf starts no
  goroutine. At 1 MiB chunks, a 1 MiB read starts at most one.
- **`ReadAt` holds no node while it waits**, so many reads cannot hold what others need.
- **`ReadAt` does not compare a `used` with another.** A false count does not change the bytes.
- **`ReadAt` never calls `Prefetch`.** ADR 0071 decides what to read ahead. It finds the
  leaves with `Walk` (§11).

### 6. Writing: the splice

**The line to ADR 0068.** This package holds no dirty data, no lock and no state.

| ADR 0068 | This ADR |
|---|---|
| Holds dirty chunks, and the lowest size since the last stored root | Takes them as an `Edit` |
| Fills a chunk that is written in part, by §5's table | Gives `ReadAt` |
| Decides when a point starts, and what is in it | Computes the new tree of one file |
| Calls `Store` for every block, and then swaps `fsinfo` | Returns the blocks, and never calls `Store` |

**The base must be stored.** `ReadAt`, `Splice` and `Walk` rely on this: every block of the root
that they are given is in the bucket. For a root that `Splice` made, `Store` has returned nil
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

**What it does, step by step:**

1. **`Keep` is 0.** The old root is taken as the zero `Root`. Nothing of it is looked at, and
   nothing of its tree is fetched. So a file whose root or tree is malformed, damaged or not on
   the grid can be repaired by a truncate to 0.
2. **`Keep` is above 0.** Check, in this order: the old root by §8, `Size` against `MaxSize`, the
   other fields of the `Edit`, and the old depth against the grid. The errors are in §12.
3. **Nothing changed.** If there are no `Chunks`, and `Keep` and `Size` are the old size, return
   the old root and no blocks. Nothing is fetched.
4. **Fetch the old nodes that the new tree is made from**, from the top down, those of one level at
   most 8 at once. Such a node begins before `Keep`, and one of these is true:
   - a changed slot is under it;
   - it ends after `Keep`, so it is cut;
   - the old file ends in it, and it gets longer;
   - the tree gets shallower, and the node becomes the new top (§7).

   No other node is fetched here, and none that begins at `Keep` or after it. Each fetched node
   is checked against the grid. If one cannot be read, the splice fails.
5. **Build the slot at `Keep`** (below).
6. **Count `used`** (§7).
7. **Build the new nodes** from the bottom up, and name them.

**The slot at `Keep`** is slot *s* = ⌊`Keep` ÷ `C`⌋. Its old leaf is fetched only if all of these
hold:

- `Keep` is not a multiple of `C`;
- slot *s* is not in `Chunks`;
- the slot is not a hole, and the content is not inline;
- `Keep` is below the old size, or the slot gets longer.

Its bytes below `Keep` stay, and the rest of the new slot is zero. Then it is treated as a chunk
that was given, with the look for zeros. So a chunk that is cut can become a hole. No splice
fetches more than this one leaf.

**It returns** the new root, and the blocks that the new tree needs:

- **Every chunk that was given or built is returned**, unless it is a hole or is inline, also if
  its name did not change. So `Store` can repair a block that a fetch found damaged (ADR 0040).
  `Store` skips what the bucket is known to have.
- **A node that was built is left out in one case only:** this call fetched the old node at the
  same level and index, and the names are equal. Every other node that was built is returned,
  also if its name is an old one. With `Keep` 0 that is every node of the new tree.
- **Each `Ref` is returned once**, also if two slots hold the same bytes.
- **The order is children first**: the leaves by slot, then the nodes level by level. The
  top node is last.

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

**What is written, in each case:**

| Write | Blocks |
|---|---|
| Inside a chunk | that chunk, and `depth` nodes |
| Over the end, or past it | the changed chunks, the old last chunk if its length changes, and the nodes above them |
| One chunk far past the end | that chunk, the old last chunk if its length changes, `depth` nodes above the new end, and at most one more node for each level below the top. The hole itself costs no block |
| The same bytes again | the chunk is returned, with the old name. The root does not change. Nothing is uploaded if the block is known |

**What a repeated write wastes.** Between two points, writes to one chunk cost one block.
Each point that holds a change of a chunk leaves the old chunk and `depth` old nodes in the
bucket until v0.4.

**`used` of the root** is that of the top node, or the length of the one chunk. For an inline
file it is `size`. Some versions of `tar` take a file with `st_blocks` 0 for a hole and save no
data (*Sources*). So a file that holds data must never report 0. For dirty data that no
point holds yet, that is a duty of ADR 0068 and ADR 0069.

**Memory.** `Splice` keeps the caller's chunks, without a copy. Beside them it holds:

- the old nodes of step 4;
- the new nodes above the changed slots, above the slot at `Keep`, and above the new end;
- at most one leaf;
- while it counts `used`, one node for each of 8 workers.

So one changed chunk adds at most `2 × depth × 64 KiB`, and chunks that share a node share its
cost. `Keep` and the new end each add at most as much as one more chunk:

| Changed chunks | Nodes in memory |
|---|---|
| 256 of 1 MiB, each in a range of its own, at depth 2. That is 256 MiB, the default `--max-dirty` | about 16 MiB old, 16 MiB new |
| 65,536 of 4 KiB, each in a range of its own, over 410 GiB or more. That is 256 MiB too | about 4 GiB old, 4 GiB new: about 32 times the data |
| One of 4 KiB alone, at depth 3 | 384 KiB: 96 times the data. No case is worse for each chunk |

So **ADR 0068 must count nodes too**, and not only dirty bytes. It can end a point early or
take fewer files at once.

### 7. Truncate, changes of depth, and counting `used`

A truncate has no code path of its own. It is an `Edit` with a lower `Keep`.

- **Down.** Slots after the new end go. The slot at `Keep` is built as §6 says. The nodes on the
  new right edge are written again.
- **Up.** If the old last chunk gets longer, it is fetched and filled with zeros, up to the end of
  its slot or the new end. The rest is a hole. This is what keeps rule 1 of §2.
- **Down and up again before a point.** `Keep` is the lowest size between. So the bytes that
  were cut read as zeros. This is ADR 0006's rule, in one number.
- **To 148 bytes or less.** The content goes inline. One chunk can be fetched for it, by §6.
- **From inline to more.** The inline bytes below `Keep` become the start of slot 0.

**Depth.** Since a node always covers the same slots, a change of depth moves no entry:

- *Deeper:* the old top becomes node 0 of its level. It is written again if it did not cover its
  whole range, because its last entry then grows. If it is taken over without a fetch, its `used` is
  that of the old root. An old root that is a chunk becomes entry 0 of a new level-0 node. An old
  root that is a hole stays a hole in the nodes that are built.
- *Shallower:* the new top is node 0 of a lower level, cut at the new end if needed. If the new
  end is exactly its end, and no changed slot is under it, the old node is the new top as it is. It
  is fetched only because the root needs its `used`. It is not built and not returned.
- *Shallower, to one leaf:* the root names the leaf, and `used` is its length. An old leaf that stays
  whole is not fetched for this.
- *A file that becomes all hole* has depth 0 at once.

An example with 3 entries in a node: a file has 9 slots, and only slot 1 is a hole. So level-0 node 0
holds data, a hole and data, and the other two level-0 nodes are full. `Keep` and `Size` cut the file
to 3 slots, and node 0 becomes the top. Its `used` is 2·`C`. Its span is 3·`C`, and the old root and
the old top say 8·`C`. So only node 0 itself gives the new `used`.

**How `used` is counted.** At level 0 the entries give it. For a node above, the splice adds the
new `used` of the children that it built, and that of the children that stay. For the children
that stay, the first row that applies decides:

| The old node | The sum for the children that stay |
|---|---|
| Its `used` equals the spans that are not holes | The sum of their spans. No fetch, since there is no hole below |
| It loses no child to `Keep` | Its `used`, less that of the old children that step 4 of §6 fetched |
| It is cut by `Keep`, and there are fewer siblings to fetch on the side that is kept, or equally many | The kept siblings are fetched, and their `used` added |
| It is cut by `Keep`, and there are fewer on the side that is cut | The cut siblings are fetched. The sum is the node's `used`, less theirs, less that of the old children that step 4 of §6 fetched |

- **A sibling** is a child that is a node, is not a hole, and is not fetched by step 4 of §6. Only
  its own node is fetched, and nothing under it, 8 at once.
- **An old node that goes away** because the tree gets shallower is not counted, and its `used` is not
  judged. The new tree does not depend on it.
- **The fallback.** The kept side is counted if a cut sibling:
  - cannot be fetched;
  - is refused by `DecodeNode`, for any rule;
  - or is not on the grid.

  So a truncate that removes a damaged node does not fail on it. What was fetched of the cut side is
  then forgotten, so the result does not depend on which siblings arrived. The failure stops only
  the other fetches of the same cut side. The end of `ctx` and `block.ErrClosed` are not such
  failures, and end the call. The type tells them apart, as in §11. A panic and a `Goexit` are not
  such failures either, and §12 says what they do.
- **If a kept sibling that must be counted cannot be read**, or is not on the grid, the splice fails.
- **If a node of step 4 of §6 cannot be read**, the splice fails too. A truncate to the first byte
  of that node, or to less, removes it whole and does not need it. For a top node, old or new, that
  is a truncate to 0.
- **With `Keep` 0** there is no old node, and nothing is fetched.

**A false count in the old tree.** All sums are checked, so none can wrap. The checks are made in the
order of this table, on old nodes that step 4 fetched and that do not go away:

| When | What is found | The error |
|---|---|---|
| Straight after step 4 of §6, before a leaf or a sibling is fetched | `used` of the old top node is not that of the root | `*MalformedError`, `RuleRootUsed`, with a zero `Ref` |
| After all siblings that are needed are there | `used` of an old node above level 0 does not fit its children | `*MalformedError`, `RuleUsed`, with the `Ref` of the old node |

- **How the second check is made.** From `used` of the old node, take that of the children that step 4
  fetched, and that of the siblings that were counted. The rest must be from 1 to the sum of the
  spans of all the other children, without holes. If there are no others, it must be 0.
- **After the fallback**, the siblings that were counted are the kept ones. So the others are all the
  cut siblings, also those that were fetched and forgotten.
- **The order of the second check** is from the top level down, and by ascending index in a level.
  The first node that fails is reported.

A false count that is inside these limits is taken over. Only a comparison with all the children
finds it (§11).

**What the count costs.** Only a truncate that does not end at 0, in a file with holes, fetches
siblings. A node has at most 1,638 children, so the shorter side has at most 819. That is for each
level above 0, so at most 1,638 fetches. All times are derived, with 8 fetches at once and a
guessed 30 ms for each:

| File with holes | Slots | With `used` in the nodes | If the reserved bytes stayed zero: a walk of half the level-0 nodes |
|---|---|---|---|
| 1 TiB at 1 MiB | 2^20 | 320 fetches, 1.2 s | 321 fetches, 1.2 s |
| 1 TiB at 4 KiB | 2^28 | 869 fetches, 3.3 s | 81,941 fetches, 307 s |
| `MaxFileSize`, up to chunks of 1 GiB | 2^32 | 1,619 fetches, 6.1 s | 1,311,041 fetches, 82 minutes |

The cost follows the slots and not the bytes. A consistency point waits for its splices, so
minutes would hold up every `COMMIT`. That is why `used` is in the nodes.

### 8. Bounds and hostile input

**What an attacker can do.** In an encrypted filesystem nobody without the key can make a
block or a root. In a plain filesystem, whoever can write the bucket can make any tree, and
can name it correctly. So every decoder treats its input as hostile, in both modes.

**The checks of a node.** The first that fails is reported. The rules up to `RuleCount` are judged
first, in the order of the table. The others are judged in the order of the pass below it:

| Rule | A node is refused if |
|---|---|
| `RuleLength` | its length is under 56 or over 65,536, or is not 16 + 40·*n* |
| `RuleMagic` | the magic is not `SIND`. In a plain filesystem this also finds a `dirent` block that is named as a node |
| `RuleVersion` | the version is not 1 |
| `RuleLevel` | the level is not exactly the one that the walk expects |
| `RuleCount` | the count is not that of its length |
| `RuleSpan` | an entry spans 0 bytes; or less than the layout's least, and is not the last entry of the file; or is not a hole, and spans more than its child can hold |
| `RuleHoles` | two holes are adjacent, or every entry is a hole |
| `RuleSum` | the spans do not sum to the span that the parent gave |
| `RuleUsed` | `used` is not what §1's table allows for one node |

**The entries are checked from the first, in one pass.** `left` begins as the span that the
parent gave:

1. For each entry: `RuleSpan`, then `RuleHoles` for two adjacent holes.
2. Then, for the same entry: `RuleSum` if its span is above `left`. A hole is compared too. If
   not, the span is taken from `left`. So no sum can wrap.
3. After the last entry: `RuleSum` if `left` is not 0, then `RuleHoles` for a node of holes only,
   then `RuleUsed`.

"What its child can hold" is `S × 1638^level`.

**The checks of a root:**

| Rule | A root is refused if |
|---|---|
| `RuleRootSize` | `size` is above `MaxSize` (§9) |
| `RuleRootDepth` | `depth` is above 3 |
| `RuleRootShape` | `size`, `depth` and `root` are none of the shapes of §1 |
| `RuleRootUsed` | `used` does not fit the shape. `Splice` by §7 and `Walk` by §11 also compare it with the top node |
| `RuleRootInline` | a byte of `inline` that must be zero is not |

**The check of a leaf:** `RuleLeaf`, if its length is not its span.

**What `Splice` checks beyond that:** the depth of the root, and each node that it fetches, against
the grid. What fails gives `ErrLayout`, except for a cut sibling, where the fallback of §7 applies.
It does not look at the rest of the tree, nor for a stored chunk of zeros.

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
| Bytes of sound leaves | 1 MiB + 2·`C` |
| Bytes of leaves that lie about their length | 8 × `MaxBody`, since the first one ends the read |

With the cap of §9, the last row is at most 128 MiB for one read in a plain filesystem.

**The decoder rules of ADR 0063 §5, and the test of §13 that shows each:**

| Rule there | Kept by | Test |
|---|---|---|
| 1. No allocation from a number that was read | A node is a view | 6 |
| 2. The decoded form is bounded | The same | 6 |
| 3. The depth is bounded, and each step goes one lower | `RuleRootDepth`, `RuleLevel` | 7 |
| 4. One block for each level | `ReadAt` holds one node, `Walk` one for each level. **`Splice` departs from it**, see below | 14, 26, 32 |
| 5. The same name many times | `Walk` lets the visitor refuse a subtree | 27 |

Rule 6 does not apply, since there is no such cache. Rule 7 is test 6.

**`Splice` departs from rule 4.** It holds every old and new node of §6's list at once, because it
returns the new ones together. What bounds it is the `Edit`, and not the bucket. For *k* chunks it
fetches at most (*k* + 1) × `depth` nodes by step 4 of §6 and one leaf, and holds the nodes. Counting
fetches at most 1,638 siblings more in a cut that succeeds without the fallback of §7, and at most
twice that with it. It holds at most 8 of them. The rule wants that no bucket makes strata hold a
whole tree, and that still holds.

### 9. The limits

**Fan-out and depth.** A node has at most 1638 entries. The largest depth is 3, so the
largest level is 2:

| Depth | Slots | At 4 KiB | At 1 MiB |
|---|---|---|---|
| 0 | 1 | 4 KiB | 1 MiB |
| 1 | 1,638 | 6.4 MiB | 1.6 GiB |
| 2 | 2,683,044 | 10.2 GiB | 2.6 TiB |
| 3 | 4,394,826,072 | 16.4 TiB | 4.1 PiB |

A `depth` above 3 is damage. To allow one later needs what another version byte needs (§1).

**`MaxFileSize` is `2^32 × C`, and at most 2^62 bytes.** It is inclusive, as in ADR 0007 §1.
2^32 is 4,294,967,296 slots, which is under the 4,394,826,072 that fit.

| `C` | `MaxFileSize` | ADR 0007's limit |
|---|---|---|
| 4 KiB | 16 TiB | 4 GiB |
| 1 MiB, the default | 4 PiB | 1 TiB |
| 16 MiB, the cap of a plain filesystem | 64 PiB | 16 TiB |

- **Why this value.** Up to chunks of 1 GiB it is 4,096 times the old limit. So a file within ADR
  0007's limit fits in a new filesystem, if the new chunks are at most 4,096 times smaller than the
  old. At the default chunk size it is also above the envelope of 1 PiB for a whole filesystem.
- **Why not all the slots.** 2^32 is a round number. The 2% that are lost have no use.
- **Why 2^62.** A larger number is reached only with an encrypted `max-chunk` above 1 GiB.
  Below 2^62, no sum of an offset and a length can pass 2^63, where a Go `int64` and Linux
  file sizes end (ADR 0007, *Sources*).
- **The contract of `vfs` does not change.** ADR 0007's rules on what each call does at the
  limit stay. The new backend gives the new number.
- **A huge sparse file costs little.** ADR 0007 also limited what one request can make the
  server hold. A size of 4 PiB is now one hole and costs no block.

**The cap on the `max-chunk` of a plain filesystem is 16 MiB** (16,777,216 bytes, #260).
An encrypted filesystem keeps the range of ADR 0062 §6. No key protects a plain
configuration object, so whoever can write the bucket can raise its value.

A fetch reserves twice the largest body from `FetchBytes`, 256 MiB (ADR 0063 §9). All of
this is derived, for a plain filesystem:

| `max-chunk` | Fetches at once | Prefetches at once | Chunks in the cache's data share, 192 MiB | One chunk at 100 Mbit/s |
|---|---|---|---|---|
| 1 MiB | 32 | 16 | 191 | 0.08 s |
| 4 MiB | 32 | 16 | 47 | 0.34 s |
| **16 MiB** | **8** | **4** | **11** | **1.3 s** |
| 32 MiB | 4 | 2 | 5 | 2.7 s |
| 64 MiB | 2 | 1 | 2 | 5.4 s |
| 128 MiB | 1 | 0 | 1 | 11 s |
| above 128 MiB | 1, alone | 0 | 0 or 1 | more than 11 s |

- **An encrypted body is 16 bytes longer.** So one fetch fewer fits where the memory binds: 31 at
  4 MiB, 7 at 16 MiB and 1 at 64 MiB.
- **Why 16 MiB.** It is a choice: the largest power of two at which the 8 fetches of one read fit
  in the memory. A read of 4 KiB already fetches 4,096 times too much. Larger chunks save few
  requests: at 16 MiB, a file of 1 TiB is 65,536 `GET`s.
- **The cap cannot be raised later without a new format number.** A release of v0.3 calls a plain
  configuration object above its cap damaged. It reads that object before `fsinfo`, so a field of
  required features there would not help.
- **So 16 MiB and not 4 MiB.** Both keep the memory within `FetchBytes`, and the default stays 1
  MiB. A cap that is too low can be corrected only by a new format, and a new copy of the files. A
  cap that is too high costs parallel fetches. Two kinds of filesystem pay that:
  - one whose user chose large chunks;
  - a plain one whose configuration object somebody else raised to the cap. This is why the cap
    exists. At 16 MiB, 8 fetches still run at once, and the memory stays bounded.
- **Uploads** have the same numbers, from `UploadBytes`.
- **What `--chunk-size` allows today** is 4 KiB to almost 4 GiB, with 1 MiB as the default.
- **What a user with a larger chunk must do.** The larger value exists only in format 2, and
  format 2 is not mounted by v0.3. The user copies the files into a new filesystem anyway.
  They create it with `--chunk-size 16384` or less, or encrypted.
- **What fits.** With `--chunk-size 16384`, every file within ADR 0007's limit fits. With smaller
  chunks, 2^32 chunks are the limit, so 16 TiB at 4 KiB.
- **The change that a user sees** comes at the cutover. ADR 0069 writes the `BREAKING:` line
  and the README. Nothing is written in `CHANGES` now.

**If O4 fails and the metadata block becomes smaller**, these change, and the rules and the
API do not:

| Block | Entries | Largest depth for 2^32 slots | Inodes in one block |
|---|---|---|---|
| 64 KiB | 1638 | 3 | 256 |
| 16 KiB | 409 | 4 | 64 |
| 4 KiB | 102 | 5 | 16 |

`RuleLength`, `RuleCount`, the limits of level and depth, the inode-file layout, the costs of §6
and §7 and the golden vectors change with them. So the codec's pull request merges only after the
measurement.

### 10. The package

The package is `internal/tree`. It imports `internal/block` and `internal/seal`, and nothing
else of strata. The new backend, the inode file, directories, the consistency point, `verify`
and prefetch import it. `internal/nfs` and `cmd/strata` do not.

```go
const (
	MaxEntries = 1638 // entries in one node
	MaxDepth   = 3    // levels of nodes in one tree
	InlineSize = 148  // bytes of a file that its inode can hold
	MinSpan    = 4096 // least span of an entry that is not the last of its file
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
// ErrInvalid, and MaxSize and Depth return 0.
type Layout struct{ /* unexported, with the largest number of entries in a node */ }

// DataLayout is the layout of a regular file or a symlink target: leaves of maxChunk
// bytes, and inline content. It returns ErrInvalid if maxChunk is below 4096 or not a
// multiple of 1024. It does not know the cap of a plain filesystem, which seal enforces.
func DataLayout(maxChunk uint32) (Layout, error)

// InodeFileLayout is the layout of the inode file: leaves of 65,536 bytes, never inline.
func InodeFileLayout() Layout

// MaxSize is the largest size of a file: 2^32 slots, and at most 2^62 bytes.
func (l Layout) MaxSize() uint64

// Depth is the least depth that fits size bytes, if they are not all a hole. It counts the
// slots and compares numbers of slots. It is 0 for 0, and MaxDepth+1 for a size above
// MaxSize.
func (l Layout) Depth(size uint64) int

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

// Entry is one child of a node. A zero Name is a hole.
type Entry struct {
	Name seal.Name
	Span uint64
}

func (e Entry) Hole() bool

// Expect is what the walk knows about a node before it fetches it.
type Expect struct {
	Level int    // 0 to MaxDepth-1
	Span  uint64 // what the parent says that it covers
	Last  bool   // it reaches the end of the file
}

// Node is a checked view of a node's plaintext. It copies nothing, so the plaintext must
// not change while the Node is used.
type Node struct{ /* unexported */ }

func (n Node) Len() int
func (n Node) Used() uint64
func (n Node) Entry(i int) Entry // panics if i is not in 0..Len()-1

// DecodeNode checks plaintext by the table of §8. The error is a *MalformedError with a
// zero Ref, or ErrInvalid if want.Level is out of range or want.Span is above 2^62.
func (l Layout) DecodeNode(plaintext []byte, want Expect) (Node, error)

// EncodeNode returns the plaintext of a node. It returns ErrInvalid for a level or a count
// out of range, a span of 0, two adjacent holes, holes only, spans that sum to more than
// 2^62, or a used that §1's table refuses for one node. It compares each span with what is
// left of 2^62 before it adds it. It does not know the layout, so it does not check the
// least or largest span.
func EncodeNode(level int, used uint64, entries []Entry) ([]byte, error)

// Trees reads and changes the trees of one layout. It holds no state, so all its methods
// can run at the same time. No goroutine outlives the call that started it. Every block of
// a Root that a method is given must be in the bucket (§6).
type Trees struct{ /* unexported */ }

// New returns ErrInvalid for a nil b or a zero l.
func New(b Blocks, l Layout) (*Trees, error)

// Part is a piece of a file: the len(P) bytes at Off.
type Part struct {
	Off uint64
	P   []byte
}

// ReadAt fills every part, or returns an error. The parts are in ascending order, do not
// overlap, and end at or before r.Size. After an error the bytes of every P are undefined.
// When ReadAt returns, nothing writes to any P.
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
// It stores nothing. The caller must store every block before it lets anything durable
// name the root, and before it gives the root to a method of Trees. It must not change a
// Data before that.
func (t *Trees) Splice(ctx context.Context, old Root, e Edit) (Root, []Block, error)

// Item is one thing that Walk meets.
type Item struct {
	Off, Span uint64
	Node      bool      // a node; if false, a leaf or a hole
	Level     int       // a node's level; 0 for a leaf or a hole
	Ref       block.Ref // the zero Ref for a hole
	Err       error     // what is wrong with the node; see Walk
}

// Walk calls visit for each item that ends after from, in the order of §11.
func (t *Trees) Walk(ctx context.Context, r Root, from uint64, visit func(Item) (descend bool, err error)) error
```

**When two calls meet.** Nothing happens. A `Trees` holds two values that never change. The
block layer joins equal fetches.

**No state machine, no policy and no exemption.** This was checked against ADR 0014 and ADR 0018:

- **State.** The state rule reaches state with named states (ADR 0018 §1). A depth, a level and a
  count are values. The first failure of a call (§12) is a local value that is written once and
  ends with the call. It is not the field of a type, as the sticky error of E6 is.
- **Policy.** The checks of `Splice` and `ReadAt` judge arguments and bytes, and not a caller. So
  they are validators (ADR 0014, Assumption 18).
- **What ADR 0069 must look at.** E10 exempts the clamp of `Write` at `MaxFileSize`, in
  `internal/blobfs`. The new backend needs its own answer.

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
  descends and the node cannot be read, the same item comes again with `Err` set. If the
  visitor then returns nil, the walk goes on after the node's span. So `verify` can report
  every fault.
- **A false `used` is given too, after the children.** For a node above level 0, the walk adds the
  `used` of the children, if it has read every child that is not a hole. If the sum is not that of
  the node, the item of the node comes again with `RuleUsed`. A false count hides no child.
- **The top node is also compared with the root**, whenever it was read. If the two `used` differ,
  its item comes again with `RuleRootUsed`, after its children. If both faults are there, it comes
  once, with `RuleUsed`. That is not the order of `Splice` (§7). `Splice` can stop at the root before
  it fetches more. `Walk` reads the children anyway, and `RuleUsed` names the block that is wrong,
  for every file that shares it.
- **A child that the visitor refused leaves these checks out.** Without it, the walk cannot check the
  count of its parent. A top node that was refused is not compared with the root. So a user that
  skips what it has seen, and wants to find every false `used`, must compare the counts itself. It
  can keep the `used` of each node that it has seen with the key below. `Fetch` and `DecodeNode`
  give that `used`.
- **An error from `visit` ends the walk**, and `Walk` returns it unchanged. That is also how
  a user stops early.
- **The end of `ctx` and `block.ErrClosed` are never given to the visitor.** They end the
  walk. The type decides: a `*block.Error` goes to the visitor, unless it matches
  `block.ErrClosed`. Any other error of `Fetch` is the end of the caller's `ctx`. `errors.Is` with
  an error of `context` is never used for this, because a timeout of the store can match it (ADR
  0063 §2).
- **`ctx` is looked at before each item**, so a walk over cached nodes can be stopped too.
- **Memory:** one node for each level, at most 192 KiB. It fetches one node at a time.
- **A panic of `visit`** passes through `Walk`, which has nothing to undo.

**How a user skips what it has seen.** The same name can be given at another level, or with another
span. One of the two places can be malformed while the other is sound. So the name alone is not
enough to skip by. A user visits a name once for each key:

| Item | The key of what was seen |
|---|---|
| A node | the layout, `Ref`, `Level`, `Span`, and whether `Off + Span` is the size of the file |
| A leaf | `Ref` and `Span` |

Two places with equal keys are judged alike by every check of a node and of a leaf in §8. A mark
that was given any `Err` is incomplete, and nothing may be deleted on its word.

**`Walk` fetches as demand**, by `Fetch`. For a read-ahead that is against ADR 0063 §9, where
demand goes before prefetch. The nodes are few beside the chunks, and mostly cached. ADR 0071 must
end the `ctx` of each read-ahead walk before it calls `StopPrefetch`, and must limit how many run
at once.

The time has no bound for a hostile tree, by ADR 0063 §5 rule 5. A user that must end skips by the
key above. A mark that needs many fetches at once is v0.4's to design.

### 12. Errors, and what ends a call

```go
var (
	// ErrMalformed is wrapped by every *MalformedError.
	ErrMalformed = errors.New("malformed tree")
	// ErrLayout is returned by Splice for a sound tree that is not on the grid.
	ErrLayout = errors.New("the tree has a shape that this release cannot change")
	// ErrTooLarge is returned by Splice for an Edit.Size above MaxSize.
	ErrTooLarge = errors.New("the size is above the largest of a file")
	// ErrInvalid is returned for an argument that breaks the contract of a call.
	ErrInvalid = errors.New("invalid argument")
)

// MalformedError says which rule of §8 a block or a root breaks.
type MalformedError struct {
	Ref  block.Ref // the zero Ref for a root, and from DecodeNode
	Rule Rule
}
```

- `Rule` is a `uint8` with the constants of §8, from 1 in the order of the tables: nodes,
  root, leaf. `Rule.String` returns the constant's name without `Rule`, such as `Magic`.
- `MalformedError.Error` returns `malformed tree: rule <Rule>`. With a `Ref` it returns
  `malformed tree: <key> (<kind>): rule <Rule>`. It holds no byte of a plaintext.
- `ErrLayout`, `ErrTooLarge` and `ErrInvalid` are returned as they are, without a wrapper.

**A malformed tree is not a damaged block.** The object is what its name says, so the block
layer does not mark it `Suspect`. An upload of the same bytes would not help.

**`internal/tree` logs nothing.** It does not know the inode. ADR 0069 logs one `Error` record for
a malformed tree, with the inode, the key, the kind and the rule, and one for `ErrLayout`. The limit
of ADR 0055 applies to both.

**What is checked before any fetch**, in this order:

| Call | The order |
|---|---|
| `ReadAt` | The `*MalformedError` of the root, then `ErrInvalid` |
| `Walk` | The `*MalformedError` of the root |
| `Splice`, `Keep` above 0 | The `*MalformedError` of the root, `ErrTooLarge`, `ErrInvalid`, then `ErrLayout` for a depth that is not the grid's |
| `Splice`, `Keep` 0 | `ErrTooLarge`, then `ErrInvalid`. The old root is not looked at |

After a fetch, `Splice` returns `ErrLayout` for a sound node that is not on the grid, unless the node
is a cut sibling. Then the fallback of §7 applies.

**What a call returns:**

| What happens | The call returns |
|---|---|
| `Fetch` or `Name` fails | That error, unchanged. So `errors.Is` finds `block.ErrMissing`, `block.ErrDamaged` and `block.ErrClosed` |
| The caller's `ctx` ends | What `Fetch` returns for it: the bare `ctx.Err()`. `Walk` returns it also from its own look at `ctx` |
| `ctx` has ended before the call | `ReadAt` and `Splice` look at it only through `Fetch`. A call that needs no block succeeds |
| Several fetches of one call fail | The one that failed first in time. For a count of `used`, §7 says which failures the kept side replaces |

**The first failure stops the rest.** The workers share a context made from the caller's. The
first failure is recorded, and only then is that context cancelled. So the error of a cancelled
sibling is never the one returned. The call waits for all workers before it returns.

**A panic, and `runtime.Goexit`:**

| Where | What happens |
|---|---|
| A panic in a goroutine that the call started | It is recovered, since it would end strata. The call cancels, waits for the others, and panics with the same value in the caller's goroutine. This comes before any error |
| `Goexit` in a goroutine that the call started | It is a failure. The call returns an error that matches none of the errors named here |
| A panic or `Goexit` in the caller's own goroutine | A deferred function cancels and waits for the workers. Then it goes on to the caller, as in ADR 0063 §8 |

The RPC layer handles a panic in the caller's goroutine as any other. Bytes that were not copied
are never returned as data.

**After an error, `Splice` returns the zero `Root` and no blocks.** Nothing was stored.

**The line to ADR 0069.** This package never returns a `vfs.Status`. This table is what it
recommends to the backend:

| Error | To `vfs` |
|---|---|
| `ErrMissing`, `ErrDamaged`, `ErrMalformed`, `ErrLayout`, a store's failure, `ErrInvalid` | `vfs.ErrIO` |
| A size above `MaxFileSize` | `vfs.ErrFBig`, decided before this package is called (ADR 0007) |
| The caller's `ctx` | as it is |
| `block.ErrClosed` | as a call on a closed mount (ADR 0033) |

### 13. How it is verified

`Blocks` is a fake over a map in every test here. None needs a real S3. Only O4 does. Most
sizes below are reached cheaply, since a hole costs no block.

**The codec** (`pat(n)` and `seq(a, n)` as in ADR 0062 §14):

| # | Property | The defect it finds |
|---|---|---|
| 1 | Golden nodes N1 to N4 (below), byte for byte | A wrong offset, order or width |
| 2 | Decoding gives back what was encoded, for counts 1, 2, 1637 and 1638 and each level | A codec that agrees only with itself at small sizes |
| 3 | `EncodeNode` refuses each case of its comment, the sum that wraps included (below) | A writer that makes damage |
| 4 | Each rule of §8 refuses a node that breaks only it, and names that rule. With two faults, the first of the order is named. The sum that wraps is `RuleSum` | A check that is missing |
| 5 | `CheckRoot` accepts each shape at its limits: 0, 1, 148, 149, `C`, `C`+1, `MaxSize`. It refuses each case that *The test surface* lists for it | An impossible inode that is used |
| 6 | Fuzzing `DecodeNode`, with the sum that wraps as a seed: no panic, no allocation that grows with the input, and encoding an accepted node gives the same bytes | A second form of one node |
| 7 | A node that names itself, a level that is not one lower, and a depth of 4 are refused, after at most 3 fetches | A loop |
| 8 | `Depth` at 1638^*d*·`C` for *d* 0, 1 and 2, and at `MaxSize`, each with one byte less and one more, for `C` of 4096, 5120, 1 MiB and 4,294,966,272 | An overflow, and an error of one |

**The sum that wraps:** `C` 4096, level 0, `Expect.Span` 8192, `Last` true. The spans are 4096 with a
name, 2^64 − 4096 as a hole, 4096 with a name, and 4096 with a name. Added without a check, they
give 8192.

**Reading:**

| # | Property | The defect it finds |
|---|---|---|
| 9 | Every range that begins or ends within one byte of a slot or node edge equals the model's | An error of one |
| 10 | The same for trees with leaves of random lengths from 4,096 to `C`, made with `EncodeNode` | A reader that assumes the grid |
| 11 | A hole overwrites what was in `P` | Old bytes given to a client |
| 12 | A read makes exactly the fetches of §5, and none for a hole, an inline file or an empty part. Two parts in one leaf fetch it once | A walk of the whole file |
| 13 | At most 8 leaf fetches at once, and exactly 8 when 9 leaves wait | No bound, or no parallel fetch |
| 14 | A worker lets go of its leaf before its next fetch, and `ReadAt` lets go of each node | Memory that grows with the range |
| 15 | A leaf one byte shorter or longer than its span is refused | Silent zeros, or a wrong offset |
| 16 | With one failing leaf among 9: that error, all workers ended, and no later write to `P`, under `-race` | A write into a reply that was sent |
| 17 | `ctx` ends; the layer closes; a fetch panics, and a fetch calls `Goexit`, each once in a started goroutine and once in the caller's: each as §12 says | A server that dies or hangs |
| 18 | The bounds of the hostile table of §8, for each row | A request that costs without limit |

**Writing:**

| # | Property | The defect it finds |
|---|---|---|
| 19 | **The model.** Random edits, points and truncates, against a flat byte slice, with 3 entries a node. Truncates also end inside a chunk, and some chunks are zero but for their last byte. After each point every byte, `used` and the size agree | Everything about shapes |
| 20 | **One tree.** Each root of test 19 equals the root of the same bytes written once into an empty file. So do the names of all blocks | A tree that depends on history |
| 21 | Every pattern of data and holes in 12 slots, with 3 entries a node, and from each one every write of one slot, and every truncate to a slot's start and to one byte before its end. The chunks are zero but for their last byte. Named cases, in files where only slot 1 is a hole, so that level-0 node 0 itself holds data, a hole and data: 9 slots cut to 3 give `used` 2·`C`, 27 slots cut to 9 give 8·`C`, and 27 slots cut to 3 give 2·`C`. Code that takes the span of the new top gives 3·`C`, 9·`C` and 3·`C`. Code that takes the `used` of the old root gives 8·`C`, 26·`C` and 26·`C`. So both fail each case | A rare change of depth, a new top whose `used` is not its own, and a cut chunk that becomes a hole |
| 22 | The counts of §6: a write of one chunk returns that chunk and `depth` nodes, also when it fills a hole in a file of 1638^2 slots | The cost this ADR removes |
| 23 | The list is complete, children first, and each `Ref` once: a fresh fake with only the blocks of all splices reads every byte | A swap that names an absent block |
| 24 | The same edit twice gives the same root and no new name. A chunk is still returned | A repair that is lost |
| 25 | `Keep` 0 makes no fetch, also with a malformed and with an off-grid old root. With equal bytes and a missing old node, a fresh fake reads the whole file from the list. A failed splice returns no blocks. With `Keep` above 0, an old tree with random leaves gives `ErrLayout` | A file that cannot be repaired |

**The walk:**

| # | Property | The defect it finds |
|---|---|---|
| 26 | The items cover the file without gap or overlap. At most one node for each level is held | A name that the mark misses |
| 27 | A node that names one child 1,638 times, at 3 levels: a visitor that refuses what it has seen, by the key of §11, ends after 5 fetches. They are the top, and two for each of the two levels below it, since the last place in the file has a key of its own | A `verify` that never ends |
| 28 | One damaged node among many: it comes once more with `Err`, and all items after it still come. The same for a `*block.Error` that wraps `context.DeadlineExceeded` | A `verify` that stops at the first fault |
| 29 | `from` inside a leaf, a hole and a node, at the end, and past it | An error of one in `SeekData` |

**More on writing and walking:**

| # | Property | The defect it finds |
|---|---|---|
| 30 | Two splices from one stored root, the first of them never stored: the list of the second, with the blocks of the stored root, reads every byte | A point that failed, and blocks that nobody stores |
| 31 | A `used` that is false, once too low and once too high: in the root alone it gives `RuleRootUsed`. In the top node, with the same value in the root, and in a node below it, it gives `RuleUsed` if it is outside the limits of §7. With both faults it gives `RuleRootUsed`, and no sibling is fetched. No case returns blocks | A count that wraps below 0 |
| 32 | The fetches of a splice of *k* chunks are at most those of §8. An `Edit` that changes nothing fetches nothing. A truncate in a sound file with holes fetches at most 819 siblings for each level above 0, and the children of none | Memory or time that the bucket decides |
| 33 | A truncate succeeds, with the canonical root, if one cut sibling is missing, is malformed, has a false `used` at level 0, or is not on the grid. The result is the same whichever sibling arrives first. If `ctx` ends or the layer closes there, it fails with that | A damaged file that cannot be cut |
| 34 | One leaf name at two spans, the second one false: the visitor of test 27 still meets both | Damage that is skipped as seen |
| 35 | A node above level 0 with a false `used` that is within its limits: `Walk` gives all its children, then the node with `RuleUsed` | A false count that nothing finds |

Test 19 runs in a fixed number of steps in the merge bar, with a printed seed. All tests of a
pull request together stay under about a minute.

**The seam.** The largest number of entries in a node is an unexported field of `Layout`, and both
constructors set it to 1638. `newTrees(b Blocks, l Layout, entries int) *Trees` is unexported. It
uses a copy of `l` with `entries` in that field. `New` calls it with 1638.

- `Depth`, `MaxSize`, `CheckRoot` and `DecodeNode` of a layout follow the field.
- `MaxSize` is the least of 2^32·`S`, `entries`^3·`S` and 2^62. With 1638 entries the second is never
  the least. With 3 it is 27 slots, and a larger `Size` gives `ErrTooLarge`.
- So tests 19 to 21 stay at 27 slots or fewer. They are in the package itself.
- P2 adds the field, and P3 adds `newTrees` (§14).

**The golden vectors.** The session computes the values with two independent programs, as for
ADR 0062. The inputs:

| Name | Input |
|---|---|
| N1 | Level 0, `used` 1, one entry: name `seq(0x00, 32)`, span 1 |
| N2 | Level 0, `used` 4196, three entries: name `seq(0x20, 32)`, span 4096; a hole, span 8192; name `seq(0x40, 32)`, span 100 |
| N3 | Level 1, `used` 4096, two entries: a hole, span 6,709,248; name `seq(0x60, 32)`, span 4096 |
| N4 | Level 2, `used` 6,709,248, 1638 entries. Entry *i*, from 0, has the name `SHA-256` of *i* as 8 big-endian bytes, and the span 10,989,748,224 |

For the roots, `C` is 4096 and the filesystem is plain. The output is `Root`, and the name
of each block:

| Name | File |
|---|---|
| T1 | `pat(148)`, inline |
| T2 | `pat(149)`, one chunk |
| T3 | `pat(4097)`, two chunks, the last of one byte |
| T4 | 12,288 bytes: `pat(4096)`, zeros, `pat(4096)` |
| T5 | 1639 slots, all zero except the last, which is `pat(4096)`. Depth 2, with a hole in the top node |
| T6 | 1 TiB of zeros. The zero name, depth 0 |
| T7 | 10,989,748,225 bytes, all zero except the first byte, which is 1. Depth 3 |
| T8 | T3 in an encrypted filesystem with `K` and `id` of ADR 0062 §14 |

**No TLA+ model is due.** A splice is a function of its input, and nothing here is shared. ADR
0013 §1 gives such code to Go tests. `ConsistencyPoint.tla` and `TreeData.tla` stay with ADR
0068, where the order of steps matters.

### 14. The pull requests

| # | What | Shows | Leaves |
|---|---|---|---|
| P1 | #260: the cap in `checkMaxChunk` of `internal/seal/config.go` | 16 MiB is accepted and 16 MiB + 1 KiB is refused in plain mode, and accepted in encrypted mode | The flag and the README, to ADR 0069 |
| P2 | `internal/tree`: `Layout` with its field for the entries, `Root`, the codec, the errors | Tests 1 to 6 and 8, and the `RuleLevel` part of 7 | No fetch yet |
| P3 | `New`, `newTrees`, `ReadAt` | Tests 9 to 18, and the rest of 7 | Trees are built by the tests |
| P4 | `Splice` | Tests 19 to 25 and 30 to 33, and T1 to T8 | The consistency point |
| P5 | `Walk` | Tests 26 to 29, 34 and 35 | Its users |

- P1 depends on nothing, and can go first or beside the others.
- P2 merges only after the measurement of O4 on both stores (§9).
- P3 needs P2. P4 and P5 need P3, and can go in any order.
- All of them are for `coder`: they parse bytes from the bucket, or decide what is written.

### 15. Documents to change when this is accepted

`docs/DESIGN.md` is normative and stays as it is until the owner accepts this ADR. Then:

| Where | Change |
|---|---|
| §3, the row `max-chunk` | The cap is 16,777,216 |
| §4, *Block sizing* | "fixed 1 MiB today" becomes the slot of `max-chunk` bytes. The text on the chunker gains the least span of 4,096 and what a later chunker must bring (§3) |
| §4, *Indirect blocks*, the format | The 8 reserved bytes become `used`, with its definition and checks (§1) |
| §4, *Indirect blocks*, the six rules | Replaced by the six of §2 |
| §4, "An edit that leaves the number of leaf entries unchanged …" | Replaced: an edit rewrites the changed chunks and the nodes above them, and never moves another entry |
| §4, "A zero hash on the way down means the region was never written and reads as zeros" | "was never written" becomes "holds only zeros" |
| §4, *Inode record* | The table of shapes of §1. `used` of an inline file is its `size` |
| §4, "a file grows a level by writing one new top block whose single entry is the old root" | Replaced by *Deeper* of §7 |
| §4, "with variable-length leaves … `depth` cannot be recomputed" | It stays true for a reader. The v0.3 writer checks `depth` against `size` |
| §4, *Directories* | ADR 0066 decides the shape of a directory's tree |
| §5, step 2 | "This pass is pure computation and touches no network" goes. The pass can fetch old nodes and one leaf for each file. So it can wait and fail, and holds no lock on the namespace |
| §7 | A tree is at most 3 levels deep. A read fetches at most 8 leaves at once |
| §8, "Shared subtrees are visited once" | The mark skips a subtree by the key of §11, and not by the hash alone. A mark that was given any `Err` deletes nothing |
| §12 | "repacking a level when the number of leaves changes" goes |
| §14, phase 2 | The test with a chunker of adversarial sizes is for the reader. The writer is tested on the grid |
| §15, *Which chunker?* | "and nothing else" goes. A later chunker also needs a writer, and a required-features field or a new format number |
| §15, *Should the inode file be sparse?* | A block of the inode file that is all zero is a hole, at no cost. ADR 0065 decides if freed records become zero |
| §16 | The row of this ADR loses "Proposed" |

Other documents gain a line that points here, and keep their decisions:

- **ADR 0001**: a `Revised` line. Its decision that entries carry spans stays. This ADR replaces:
  - by §1, that the reserved bytes are zero, and that `root` is the zero hash exactly when the data is
    inline. An empty file and a file of holes have the zero name too;
  - by §2, that levels are packed, that holes are only at the leaf level, that all adjacent holes
    merge, and that a file of holes has depth 1;
  - by §3, that the chunker is an interface and injectable, and that a later chunker is a swap of
    one policy with no other change.
- **ADR 0007**: a `Revised` line. The limit of format 3 is §9's.
- **ADR 0061**: a `Revised` line. The chunker interface of its §1 and §9 is one fixed layout (§3).
  That #18 "can land in any release" needs a field of required features.
- **ADR 0062** §6: the value of the cap. A chunker can change on an existing filesystem only if
  `fsinfo` has a field of required features.
- **ADR 0063** §5: a `Revised` line, for two rules:
  - `Splice` departs from rule 4, with the bound of §8 here;
  - in rule 5, "each name once" is once for each key of §11 here.
- **`docs/nfsv4-assessment.md`**, in three places:
  - it says that holes are only at level 0 and that adjacent holes are merged. Holes can be at every
    level, and two holes from two nodes can be adjacent. `SEEK` is still answered from nodes alone;
  - it says that a chunk of written zeros is not a hole. In format 3 it is one;
  - it calls CLONE a splice of span entries. That holds for whole slots at the same alignment.

## Assumptions

Each is my judgement, and not a requirement that was given. *M* is measured, *D* is derived,
and *G* is guessed.

1. **The grid replaces the packed shape** (§2). No issue asked for it. The costs in *Context* are
   *D*: 2^20 ÷ 1638 is 640.2, so 641 nodes of level 0 and one above.
2. **Every all-zero slot is a hole**, also if a client wrote the zeros (§2). Without this rule,
   equal bytes could give two trees.
3. **An all-hole file has depth 0** (§1). A depth from `size` would work too. This needs no node
   and no second check.
4. **`MaxFileSize` is 2^32 slots, clamped at 2^62** (§9). *D* from the fan-out. The round number
   is a choice.
5. **The cap is 16 MiB** (§9). The table is *D* from the provisional defaults of ADR 0063 §13.
   The line of 100 Mbit/s is *G*, as an example of a slow one.
6. **8 leaves at once** (§5). *G*: a quarter of `Fetches`, so four readers can share the slots.
   At 4 KiB chunks, a cold read of 1 MiB takes 33 rounds.
7. **30 ms for a fetch** (§7). *G*. No measurement of a store was given to me.
8. **The least span is 4,096** (§3). *D* from the least `max-chunk`. It also binds #18.
9. **`Splice` computes names one after another.** *D*: SHA-256 ran at about 3.3 GB/s on one core
   of an Apple M5 Pro, which was measured (`docs/strata-measure.md` §10). So 256 MiB take about
   80 ms. An older processor can be several times slower. Files can be spliced at the same time.
10. **No cache of decoded nodes** (§8). A check of a full node takes a few microseconds. *G*.
11. **`used` takes the reserved bytes of a node** (§1). It is worth them, because it bounds a
    truncate by about 6 seconds and not by 82 minutes. The table of §7 is *D* from Assumption 7.
12. **A false count that the two checks of §7 find is refused**, and there is no fallback for it.
    Nothing says which of the two numbers is right. This is about the old nodes that stay. A cut
    sibling with a false count goes away, so for it the fallback applies.
13. **Written zeros lower `used`** (§4), and no user needs them to reserve space.
14. **A symlink target above 148 bytes is one chunk** of the data layout. ADR 0052 limits it to
    4,096 bytes, and the least `max-chunk` is 4,096.
15. **The package's name, and `Blocks` as an interface** (§10). It lets the tests use a map.
16. **A panic is raised again in the caller's goroutine** (§12). That keeps what the RPC layer
    does today. It comes before an error, because a fault of strata should not hide behind one.
17. **The first failure of a call is no state** (§10). The state rule names no local value of one
    call.
18. **`Walk` compares the counts itself** (§11). Only it holds a node and has read its children.
19. **The sizes of the tests** (3 entries, 12 slots, a minute) are *G*.

## Alternatives considered

- **Keep the packed shape.** It has the fewest nodes, and the text exists. For a file with a few
  scattered chunks it is much better (§2). It lost for the cost of filling a hole in a large file,
  and for the lost sharing (*Context*). For files without holes both are the same.
- **Pack, but do not merge holes over a slot.** One entry for each slot gives a grid too. The nodes
  that hold only holes share a few names, so they cost little to store. But a walk visits all
  655,521 level-0 nodes of an empty file of 1 PiB.
- **Holes only at level 0, on the grid.** The same walk, for the same reason.
- **A tree with free splits, as a B-tree.** It allows any chunk length. Its shape depends on
  history, so equal files get unequal trees.
- **Split nodes by content, as a Merkle search tree or prolly tree.** It gives one shape for any
  chunk lengths, and #18 may want it. It costs a second chunker, for the nodes, and nodes of
  random size. The node format above can hold it later.
- **Drop the spans.** 32-byte entries give 2,047 to a node, and depth 3 still. It would save a fifth
  of the nodes. It would close the format to #18 and to `dirent` blocks.
- **Leave the reserved bytes zero, and walk to count `used`.** It keeps 8 bytes for later. A truncate
  in a file with holes then costs what the last column of §7's table says.
- **Put `used` into each entry.** A truncate would then fetch no sibling at all. An entry of 48 bytes
  gives 1,365 to a node, and three levels then hold 2.5 × 10^9 slots, less than 2^32. Every node
  would pay for a rare call.
- **Report `used` as an estimate after a truncate.** It costs nothing. Then equal bytes can have two
  roots, and `du` drifts.
- **Let the last chunk stay short when the file grows**, as the proof of concept does. It saves a
  fetch. Then equal bytes can have two trees.
- **Leave written zeros as data.** It saves the look at each slot. Then the same bytes have two
  trees, one from `truncate` and one from `dd`.
- **Leave out every node whose name is old.** It saves calls of `Store`. It loses the repair of a
  missing node (§6).
- **`MaxFileSize` of 1 PiB, the envelope.** It is easier to explain at the default. It says nothing
  true at 4 KiB chunks, where the tree holds only 16 TiB.
- **A depth of 4.** At 1 MiB chunks it would allow files of exabytes. Every hostile bound grows by a
  level.
- **A cap of 4 MiB.** All 32 fetches could run. It takes a choice from users with large files on a
  fast line, and only a new format can give it back (§9).
- **A cap of 32 or 64 MiB.** One read of 8 chunks then waits for its own fetches, and two or four
  fetches fill the memory for everybody.
- **A Go interface for the chunker**, as ADR 0061 §9 says. See §3.
- **`Splice` that stores while it goes.** It would hold less memory. The names would not be known
  before the first upload, which breaks #111's hook.

## Consequences

**Better:**

- A write to one chunk inside a file costs that chunk and at most three nodes, wherever it is.
- Two versions of a file share every node that did not change. Snapshots, the mark and #266 get
  cheaper.
- Equal files have equal roots, also after different histories.
- The hardest property of the write path has one simple test.
- A truncate costs at most seconds, whatever the size of the file.

**Worse:**

- A sparse file with few chunks far apart has one node for almost each chunk (§2).
- Growing a file with a short last chunk fetches that chunk once. In practice an append has it
  already.
- With 4 KiB chunks, scattered writes need about 32 times their size in memory for nodes, and 96
  times in the worst case (§6). ADR 0068 has to bound it.
- A plain filesystem cannot have chunks above 16 MiB.
- Chunks cut on content (#18) need a field of required features in `fsinfo`. Without it they need a
  new format, and each user who wants them copies the files again (§3).
- A node has no reserved bytes left. Only the version byte can say that something changed.

**Now hard to change.** All of these are part of format 3 from the first release that writes it. Each
needs a new format number, or, except for the cap, a field of required features:

- the shape of the tree, and `used` in the nodes;
- the least span;
- the cap on a plain `max-chunk`, in both directions. Lower it, and a bucket that exists is refused.
  Raise it, and a v0.3 release calls the bucket damaged;
- `MaxFileSize`, in both directions, for the same reasons.

**What the later ADRs must do:**

| ADR | Duty |
|---|---|
| 0065 | Hold the five fields of §1. Take the verifier out of `inline` |
| 0066 | Decide the tree of a directory (§3) |
| 0067 | Hold a field of required features in `fsinfo`, or say why not, with the cost of §3 |
| 0068 | See below |
| 0069 | Map the errors, and log them (§12). Say the new limits in `CHANGES` and the README. Never report `used` 0 for dirty data. Limit the nodes that one call of `vfs.Sparse` reads, and report data past that limit. Answer for the clamp at `MaxFileSize` (§10) |
| 0070 | Report a false `used`, a tree that is not on the grid, and a stored chunk of zeros. The last two are sound, so it decides how to report them. Compare the `used` of each node and of each root with what is below it, also where a child or a top node was refused as seen (§11) |
| 0071 | Find leaves with `Walk`. Limit the read-ahead walks, and end their `ctx` before `StopPrefetch` (§11) |
| The v0.4 mark | Skip by the key of §11. Delete nothing after any `Err` |

**The duties of ADR 0068:**

- **Hold dirty chunks and `Keep`.** Use §5's table for each `READ`, and for each chunk that is
  completed. It owes this test: write, reach a point, truncate down, truncate up, then read, and
  write one byte. No byte that was cut comes back.
- **Splice only from a stored root** (§6). After a point that failed, splice again from the last
  stored one, with the lowest `Keep`, the newest `Size` and the newest chunk of each slot.
- **Call every `Store` before the swap.**
- **Count the memory of nodes** (§6).
- **One file that cannot be spliced must not stop the others.** A splice can fail for damage or
  `ErrLayout`. Then:
  - the changes of the other files become durable all the same;
  - the file stays whole at its old root, its size included;
  - no `Commit` returns nil while a change of that file that was answered is not durable.

  How it does this is its own decision. So is what a `Commit` of another file returns meanwhile.
- **A splice that must count `used` for seconds** does not hold up the calls of other files.

## What this does not decide

- **When a consistency point runs, and what a write waits for.** ADR 0068.
- **Whether blocks are uploaded children first.** ADR 0068, if #266 or v0.4 needs it (§6).
- **Chunks cut on content.** #18, by measured gains.
- **Cloning a range between files.** The grid allows it for whole slots at the same alignment. The
  API would gain a chunk that is a name and not bytes.
- **How the v0.4 mark runs in parallel.** The sweeper's ADR.
- **The 64 KiB metadata block.** O4 confirms it or changes §9's table.

## Sources

- `docs/DESIGN.md` §3 to §8, §12, §14 and §15, and ADRs 0001, 0007, 0013 §1, 0014, 0018, 0045, 0061,
  0062 and 0063.
- ADR 0014, read whole: its §1 (the scope and the places left as they are) and Assumption 18, for
  §10 here.
- `docs/adr/exemptions.md`: E6 and E10. `docs/nfsv4-assessment.md` lines 236 to 290 and 578 to 593.
- ADRs 0006, 0033, 0040, 0041, 0052 and 0055 are known here only through what other documents and
  the code say of them, and searches in ADR 0055.
- B-trees, Merkle search trees and prolly trees (*Alternatives*): from memory, with no source
  opened.
- `docs/strata-measure.md`, `docs/vocabulary.md`, the first 260 lines of ADR 0005, and lines 880 to
  989 of `README.md`.
- `internal/block`, `internal/seal`, `internal/vfs/vfs.go`, `internal/nfs/wire.go`, and parts of
  `internal/blobfs/fs.go` and `cmd/strata/main.go`, at 2e14fe4.
- NFSv3's `maxfilesize`, and how Linux uses it: through ADR 0007, *Sources*. Not fetched again.
- GNU `tar` and files with `st_blocks` 0, from one web search on 2026-12-23. The pages were not
  opened, so this is the search's summary:
  - <https://bugzilla.redhat.com/show_bug.cgi?id=1024268>: small files inside an inode can have
    `st_blocks` 0;
  - <https://bugzilla.redhat.com/show_bug.cgi?id=757557> and
    <https://bugzilla.redhat.com/show_bug.cgi?id=1352061>: `tar` then took files on btrfs for
    holes and saved no data. Whether current versions still do was not checked.

## The test surface

This is what the tests of P1 and P2 are written against. Every signature is in §10 and §12. A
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

**P2, in `internal/tree`.** Tests can be outside the package.

| Name | What a test may rely on |
|---|---|
| `DataLayout` | `ErrInvalid` for 0, 4095, 4097, 5000 and 3072. It accepts 4096, 5120 and 4,294,966,272 |
| `InodeFileLayout` | `MaxSize` is 2^48. A size of 1 to 148 has a leaf or is a hole, never inline |
| `MaxSize` | 2^44 for 4096, 2^52 for 1 MiB, 2^62 for 4,294,966,272 |
| `Depth` | For 4096: 0 for 0 to 4096; 1 up to 6,709,248; 2 up to 10,989,748,224; 3 up to 2^44; 4 above |
| `CheckRoot` | `nil`, or a `*MalformedError` with a zero `Ref`. The rules are judged in §8's order. A Tree is not compared with the grid or with its top node |
| `RuleRootShape`, data layout | Refuses: `size` 0 with a depth or a name; 1 to 148 with a depth or a name; above 148 with a zero name and a depth above 0; depth 0 with a name and a `size` above `C` |
| `RuleRootShape`, inode-file layout | Refuses: `size` 0 with a depth or a name; a zero name with a depth above 0; depth 0 with a name and a `size` above 65,536 |
| `RuleRootUsed` | Empty and Hole: 0. Inline and Chunk: `size`. Tree: 1 to `size` |
| `RuleRootInline` | For Inline, the bytes from `size` on. For every other shape, all 148 |
| `EncodeNode` | A new slice each time, of exactly 16 + 40·*n* bytes. After an error, `nil`. At level 0 `used` must be the sum of the spans that are not holes. Above, it must be from 1 to that sum |
| `DecodeNode` | Reads `plaintext`, never writes or copies it. After an error, the zero `Node`. A nil or empty input is `RuleLength` |
| `Expect.Level` | `ErrInvalid` below 0 and above 2, before anything of `plaintext` is judged |
| `Expect.Last` | If true, the last entry can span 1 byte or more. If false, every entry spans at least 4,096 bytes, or 65,536 for the inode file |
| `Expect.Span` | `ErrInvalid` above 2^62, before anything of `plaintext` is judged. For 0, `RuleSum` for any node that passes the rules before it |
| `RuleUsed` | Judged after every entry. At level 0 one byte off the sum is refused. Above, 0 and one more than the sum are refused, and 1 and the sum are accepted |
| `Node.Len`, `Node.Used`, `Node.Entry` | The zero `Node` has length 0 and `used` 0. `Entry` out of range panics |
| `Entry.Hole` | True exactly for the zero name |
| `Rule` | `uint8`. The rules of a node are 1 to 9: `RuleLength`, `RuleMagic`, `RuleVersion`, `RuleLevel`, `RuleCount`, `RuleSpan`, `RuleHoles`, `RuleSum`, `RuleUsed`. Those of a root are 10 to 14, in §8's order. 15 is `RuleLeaf`. Another value prints as `Rule(<n>)` |
| `MalformedError` | A pointer. `errors.Is(err, ErrMalformed)` holds, and `errors.As` gives the rule. The texts are in §12 |
| Two calls at once | Every function of P2 is safe, if nobody changes the input |
| Nil | A nil `*MalformedError` is never returned as an `error` |
