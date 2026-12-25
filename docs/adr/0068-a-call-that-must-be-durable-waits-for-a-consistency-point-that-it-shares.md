# 0068. A call that must be durable waits for a consistency point that it shares

**Status:** Accepted on 2026-12-25, on the owner's answers of that day (*The owner's decisions*). The swap and parallel uploads are
measured before part P6b, and not before the acceptance (*To measure*). `docs/DESIGN.md`, `docs/vocabulary.md` and the cross-references
in other ADRs follow in part P1. Until then, this ADR holds where `docs/DESIGN.md` §5 and §9 differ from it.
**Date:** 2026-12-25
**Issue:** #44, #199 and #102. It says what is left of #42, #71, #106, #107, #141, #196 and #201. #266 sets what must stay
possible

## Context

**What forced a decision now.** `internal/block`, `internal/tree`, `internal/inode`, `internal/dir` and `internal/volume` can
make and store every part of format 3. Nothing puts the parts together. This ADR decides how changes become one new root, and
when a client is told that they are safe. `docs/DESIGN.md` §5 and §9, ADR 0042 and ADRs 0061 to 0067 leave duties to it. ADRs
0003, 0005, 0012, 0023 and 0033 answer the same questions for `internal/blobfs`.

**What binds this ADR.** The owner decided these. Namespace calls wait by default, and a flag opts them out. An intent log is
revisited only on measured latency. The design size is 10^8 files and 1 PiB. No block is deleted in v0.3, and the formats of ADRs
0062 to 0067 and 0073 stand. There will be an optional write cache on a local disk (ADR 0074). The owner also expects most users to
encrypt and to store large files.

**What RFC 1813 asks.** §1.6 names the synchronous procedures: a `WRITE` with `FILE_SYNC`, `CREATE`, `MKDIR`, `SYMLINK`,
`MKNOD`, `REMOVE`, `RMDIR`, `RENAME`, `LINK` and `COMMIT`. `SETATTR` is not in that list. §4.7 is wider: "Data-modifying
operations in the NFS version 3 protocol are synchronous."

**What was measured.** The owner ran `strata-measure --probe latency` on their ECS on 2026-12-23: 50 requests of each kind, one
at a time, without an error. The client was meant to be a Linux server near the store. The output does not confirm that. Not
measured: a conditional `PUT`, any request beside others, and any local disk.

| Request | Median | p90 | p99 |
|---|---|---|---|
| `PUT` of 4 KiB, new key | 11.2 ms | 43.7 ms | 78.5 ms |
| `PUT` of 4 KiB, over an old object | 10.4 ms | 42.4 ms | 83.5 ms |
| `PUT` of 64 KiB, new key | 37.1 ms | 59.5 ms | 117.3 ms |
| `PUT` of 1 MiB, new key | 58.4 ms | 87.6 ms | 121.7 ms |
| `GET` of 64 KiB | 5.7 ms | 7.2 ms | 15.3 ms |

**Terms.** A *point* is a consistency point. A *step* is all that one call changes in memory. The *live set* has the changes
since the last seal. The *sealed set* has those that a point is storing. The *stored root* is the last root that this mount
knows to be durable, which in v0.3 means in `fsinfo`. An *old block* is a block of the stored root. A set *holds* a block if it
keeps the content in memory. A *lost* block is missing, damaged or of a version that this release does not know. A *store
failure* is any other failed request. *Derived* means computed. *Simulated* means drawn from the measured percentiles.

## Decision

### 1. Changes live in two sets

A step changes only the live set. The set has the newest **attributes** of each inode number, the **directory changes** by directory
and cookie with the old and the new entry, the **file data**, and the **old blocks** that its point will need (§3). File data is
the changed chunks by slot, the size, and `Keep`, the lowest size since the set began. A changed chunk always has the length of its
slot in the file, min(slot, size − offset), with its zeros in the buffer. `Splice` takes no other, and the last step made it so (§3).

**A set never holds the root of a tree.** Attributes are the mode, the owner, the times, the link count, the parent and the
verifier. Each point makes the rest of a record anew: the root, inline bytes and entries, the size and `used`.

| The object | What its new record says of its contents |
|---|---|
| Has changed data or names in the sealed set | What `Splice` makes of the contents in the stored root and those changes |
| Has only changed attributes there | What its record in the stored root says when the point runs |
| Is not in the stored root | As the first row, from an empty file or directory |

So a `chmod` during a point cannot bring back the tree from before that point. The end of a point and the giving back have no root to
correct. A view also takes the contents from the stored root, and adds the changes of both sets.

A look-up goes through the live set, then the sealed set, then the stored root. For a byte of a file:

1. If the live or the sealed set has its chunk, that chunk is the answer. A cut in the live set hides the sealed bytes past it.
2. Else, if the byte is below the `Keep` of both sets, `ReadAt` on the stored root is the answer.
3. Else it is zero.

**One view.** A read collects all that it needs from the three places in one shared hold of the gate (§2), copies the bytes that it
takes from a buffer that was never sealed, and fetches after that. Whatever changes a set or moves the stored root holds the gate
exclusively. So no view has a part from before such a moment and a part from after it. A block never changes, and v0.3 deletes none,
so the view stays good.

**A write during a point does not wait for the point.** If its chunk is in the sealed set, the write copies the chunk into the
live set and changes the copy. This replaces the "deferred" of `docs/DESIGN.md` §5.

**A buffer that was ever sealed is never written again**, also after a failed point has given it back. A write to its chunk makes a
copy, and so does growth of the chunk. A cut only gives the chunk a shorter length. So a view that refers to it stays right. A write
can see at its last look whether the look-up still gives the buffer and the length that it copied (§3).

### 2. The locks

| Lock, in the order in which they are taken | Held for | Held during a fetch |
|---|---|---|
| The point lock | One point, `Settle` or `Refresh`. It orders them | yes |
| The move lock | The move of a directory to another parent, with the walk upward | yes, and only moves wait for it |
| The gate, shared | One view, or the first look of a step (§3) | never |
| The gate, exclusive | The last look and the change of a step. The seal, the end of a point, the giving back. Each part of letting go of blocks (§3) | never |

**A call holds none of them while it waits** for room, for the store or for a point.

**Steps go one at a time.** No other step comes between the last look of a step and its change. So of two `CREATE`s of one name, the
second finds it. Of two `REMOVE`s that together make a range fit in one block, the second sees the first, and gets the third block.
All steps share the inode file, so a lock for each directory or file would not be enough. A hold copies the 1 MiB of one `WRITE`, and
the bytes of a buffer that was never sealed when that must grow, less than one chunk. After a cut, growth can also make up to one chunk
of zeros in it. Every other copy of a chunk is made before the hold, from a buffer that was sealed or from an old chunk. With 64
`WRITE`s of 1 MiB at once, the last waits about 7 ms, at 10 GB/s from memory, and longer if buffers grow. A point takes 60 ms or more.
Nothing was measured (*To measure*).

**The seal** makes the live set the sealed set, puts an empty set in its place, notes the counter of `change`, and gives the set
the next number. It copies no data. So a point has each step whole or not at all, a truncate with its size included (ADR 0012).

### 3. A step first gets every old block that its point will need

**The rule.** Before a call changes anything, the live set holds every old block that the point needs for that change. If one
cannot be had, the call fails and has changed nothing. It gets `vfs.ErrIO` for a lost block, and `vfs.ErrJukebox` after a store
failure. So a damaged place refuses the changes that need it, and nothing else. A point never has to leave a change out.

**What a change needs**, in a directory, in the tree of a file, and in the inode file:

| The change | The old blocks |
|---|---|
| Any | Those on the way from the root to its place |
| Data that covers a chunk only in part | The old chunk too, only until its bytes are in the new buffer. The chunk is completed in memory, as today |
| A cut inside a chunk | The old chunk at the new end, in the same way |
| Growth of a file, by a `WRITE` or by a `SETATTR` | Those on the way to its old end. The old last chunk too, if it is no hole and becomes longer, in the same way. It is then a changed chunk with its new length |
| One that makes something smaller: a removal, a shorter name, a cut, a chunk that becomes all zeros | Each old block in a range around its place, if that range could now fit in one block, or in the record |
| A removal that empties one half of a range in a directory | Each old block in the other half whose range grows |
| A truncate to 0 | None. So it always works, and repairs a file whose tree is lost |

- **The fifth row is a join.** Two blocks that fit in one must become one (ADRs 0064, 0066). The parent has the sums of its
  children, so the step can judge that without a fetch. In a directory there are at most 56 such blocks at a level, and nearly
  always none or one. A file of up to 1,638 chunks has one node and never joins.
- **The sixth row is for the next point.** Such a block keeps its bytes and its name (ADR 0066 §11), so this point does not read it. But
  a new name can come into the emptied half during the point. On the new root its place is then in that block. In a file, a range
  only gets longer by a join, or at the end of the file, whose way every change of the size holds.
- **The step judges the blocks that it holds.** `Missing` works out the shape around the place as `Splice` does, and compares each held
  block with what its parent says of it. So the call that would make `Splice` fail gets the error, and not the point. It is
  `vfs.ErrIO` for a block that does not match, is malformed or breaks the layout, and `vfs.ErrNoSpc` for a tree that would be too
  deep. That needs no rule with a number of names.
- **A creation is not refused for a lost block of the inode file.** The placer forgets that block, and the creation takes another
  number. If the way to the end of the file is lost, it calls `NoGrowth`. It gets `vfs.ErrIO` only when the known blocks are full.
- **An entry whose record is free** is damage that a call can meet. Its number is kept from the placer while the mount runs (ADR
  0066 §14). The list has at most 65,536 numbers. When it is full, no freed number is used again until a restart.

**How a step does it:**

1. **The first look.** In one shared hold of the gate, it looks up what it changes, asks its policy, and computes which old blocks are
   not held. It leaves the gate, fetches them, and looks again until none is missing, up to the end of §9. At most 8 first looks work at
   once (§8). A place among the 8 is held only while `Missing` computes, and never during a fetch or a wait for room, a permit or the
   store. It is taken before the gate and never under it, since two calls could else wait for each other.
2. **The last look.** In one exclusive hold, it does the same again. It goes back to 1 if a block is missing now, if a chunk must be
   copied now that it did not copy, or if the look-up no longer gives the chunk that it copied, with the same length.

   **If a repeated first look or the last look needs more room** than the call has, the call leaves the gate. It lets go of every old
   block that it fetched and of every chunk that it copied or completed. Then it gives its room back, asks for the larger amount, and
   starts again at 1 when it has that (§8). This ends, since each time it asks for more, and the need of one call is bounded (§8).
3. **The change**, in the same hold. The live set then holds all blocks that the change needs, also those that the sealed set holds
   already.

The sums of what the sets change are kept for each old block, so the cost of a step does not grow with the number of changes.

**Why the blocks are enough.** A step is judged against the stored root with all changes of both sets and with itself.

- **Several removals together.** A range that fits at the seal began to fit at one of the steps, and that step held its blocks.
  Additions and data never make a range fit.
- **The seal** takes all steps up to one moment. So the argument holds for the sealed set alone.
- **After a failed point** the stored root is the same, and the two sets become one, with the blocks of both.
- **After a stored point** the live set stands on a new root. A block that it needs there was made by the point, or is an old one. An
  old one that would be joined was needed on the old root too. An old one that is only now on the way to a change has a longer range,
  and the set that made it longer holds it. So the end of a point first keeps the blocks of both sets and the new ones.
- **Letting go.** After that, strata lets go of what the live set does not need on the new root, in small parts. Each part is judged
  and dropped in one exclusive hold, so no step comes between. A step that had counted on such a block finds it missing at its last
  look. If a seal comes first, the rest is judged against the sealed set, which then has it. All parts are done before the next point
  ends. Without this, the held blocks would grow without a bound.

This is an argument, and reviews found holes in earlier forms of it. The model and a strong test must confirm it (§14, 2).

**What it costs:**

- `CREATE`, `REMOVE` and `RENAME` read nearly all of this for their look-up anyway. A removal can also fetch one neighbour, 6 ms.
- An `UNSTABLE` write of a whole chunk needed no fetch until now. It now waits for the nodes above its slot, one time for up to 1,638
  chunks, if they are not in the cache. The point would have fetched the same nodes.
- Held blocks take memory, and are charged (§8). A name whose record is in a lost block cannot be removed in v0.3.

### 4. The point

One point runs at a time.

1. **Seal.**
2. **Files, then directories.** For each changed one, call `Splice` and `Check`, 8 at once.
3. **The inode file.** Make the records (§1). Call `File.Edit`, then `Splice` and `Check`. The root of the inode file is the new root.
4. **Upload.** Only now is the list of blocks complete. Call `Store` for each, 32 at once, in any order.
5. **Swap.** After every `Store` gave nil, call `Volume.Swap`.
6. **End.** In one exclusive hold of the gate, the new root becomes the stored root, the sealed set goes, the live set takes over
   the held and the new blocks (§3), and numbers that are free in every view go back to the placer (ADR 0065 §7). Then the calls
   that waited are answered.

Steps 2 to 5 hold no lock that a call of a client needs, and steps 2 and 3 fetch nothing. Nothing is uploaded before step 4, file
data included. So the trees in the bucket change at one moment, and an unfinished point leaves only blocks that nothing names.

**The point makes no copy of a changed chunk.** Its buffer has the exact length since the step (§1), so `Splice` and `Store` take it as
it is. What the block layer copies for itself is in its own bounds (§8).

### 5. What can still fail

| What fails | What happens |
|---|---|
| A `Store` fails, or `Swap` gives `ErrNotStored` | The point ends. No new `Store` starts. Its changes stay, and it is tried again |
| `Swap` gives `ErrInDoubt` | The sealed set stays sealed, and no other point starts. `Settle` runs until the doubt ends |
| `Swap`, `Settle` or `Refresh` gives `ErrDiverged` | The mount becomes `Diverged` (§9) |
| An old block is needed and not held | A fault of strata. The point fetches it, and logs a Warn. After a store failure the point ends and is tried again. If the block is lost, the mount becomes `Halted` |
| Any other error of `Splice`, `Check` or `Edit`. `Swap` gives `ErrNoEpoch` or `ErrInvalid` | The mount becomes `Halted`. The steps have judged every block (§3), so this is a fault of strata too, but for `ErrNoEpoch`. A second try would fail in the same way |

**`Halted`** means that strata does not trust its own next root. Nothing in the bucket names it. The mount takes no more changes,
and reads go on (§9). The log names the file or the directory, the block and the error. A restart begins at the stored root.

**A point that ended without a new root** gives its set back. The sealed set goes under the live set: the lowest `Keep`, the
newest size, attributes and chunk, and for a cookie the old entry of the sealed set with the new entry of the live set. A sealed
chunk that reaches past the live `Keep` gets a shorter length, or goes. If the file grew again after the cut, the live set has a chunk
of its own there (§3), and that one stays. The next point makes everything again from the stored root. It does reuse uploads: the block
layer knows the blocks that it stored, and skips them.

**When a doubt ends**, the mount compares `Info().Active` with the root of the point in doubt. If they are equal, the point is
stored, and step 6 follows. If not, the set goes back as above. After an `Earlier`, `fsinfo` has an older attempt of this mount.
The next point still starts from the stored root and has every change since, so nothing of the old attempt is lost.

**The next try**, of a point and of `Settle`, comes after 1 s, then 2 s, then 4 s, and then every 5 s while a call waits. If no
call waits, the pause goes on to double, up to 30 s.

**One block that the store never takes** stops every point, although other `PUT`s work. No case is known, but a store with a
filter could do that. The whole mount then waits, as if the store were away. The log names the key at each try. It ends when the
store takes the block, or when an `UNSTABLE` `WRITE` puts other bytes there while there is room. Other changes are held (§9). A
restart ends it too. It loses the changes under `--async-namespace`, those whose calls got no nil, and `UNSTABLE` data. The client
sends that data again, so the same block can come back. To leave data out of a point would need rules on what else to leave out.

### 6. What is durable, and when

| Call | The proof of concept | v0.3 |
|---|---|---|
| `CREATE`, `MKDIR`, `SYMLINK`, `REMOVE`, `RMDIR`, `RENAME` | Answered from memory. A crash can undo about the last 5 s | Answered after a point that has the change |
| The same with `--async-namespace` | There is no such flag | As the proof of concept |
| `SETATTR` | Answered from memory | As `CREATE`, the flag included (O1) |
| `WRITE`, `UNSTABLE` | Answered from memory. The client sends it again after a crash | The same |
| `WRITE`, `DATA_SYNC` or `FILE_SYNC` | Waits for a commit of the whole mount | Waits for a point that has the write. The reply says `FILE_SYNC` |
| `COMMIT` | Makes every earlier change of the mount durable | The same |

- **`COMMIT` keeps its promise** for the whole filesystem (ADR 0042, Assumption 9), since a point stores every change or none. #44
  is met in another way: a file with a lost block refuses its own changes, so nothing of it is in a point.
- **What survives a crash is the state of one moment.** If a change survives, every earlier one does too, as today. A crash can undo
  only two kinds of answered call. One is an `UNSTABLE` write, which the client sends again. The other is a call under
  `--async-namespace`, for up to `--commit-interval` and one point, and without a limit in time while points fail.
- **`--async-namespace`** would also cover `LINK` and `MKNOD`. It never covers `COMMIT` or a stable `WRITE`. The write verifier is one
  random value for each start of the process, as today.
- **A clean stop** keeps the order of ADR 0033: no new call, up to 10 s to answer the running ones, then a last point of up to
  60 s. Points go on during the 10 s. In `Doubt`, `Settle` runs within the 60 s. `StopPrefetch` comes at the start and `Close` of
  the block layer at the end. If the last point fails or ends in doubt, strata logs how many changes are lost or not known to be
  stored, and exits with an error.

### 7. Group commit

**A point starts** at once if a call waits for a change or for room and no point runs. Else it starts at the end of the running
point, if such a call waits. Else it starts `--commit-interval` after the last seal, if there are changes. The default stays 5 s.

There is no delay to gather more calls. Those that arrive during a point share the next one, so *k* stable writers need one more point
and not *k*. While points succeed, a call waits for at most two: the rest of the running one, and its own.

**What a call waits for.** A call that made a change waits for the set that has it. `COMMIT` waits for the live set, or for the
sealed one if the live set is empty. If both are empty, it returns at once. A call that succeeds because of a change of another call
waits as `COMMIT` does. Examples are a `CREATE` that finds a name that is not stored yet, and an `EXCLUSIVE` one that is sent again.

**A small point** needs one round of uploads and one swap. The session simulated it from the measured percentiles, with a 4 KiB
`PUT` over an old object in place of the swap. That is rough: it takes the requests as independent, and the store as no slower
under parallel load. With one upload it takes 59 ms at the median, 105 ms at p90 and 65 ms in the mean. With seven it takes 92, 142
and 97 ms.

**What work costs.** The counts are derived, and the times follow from the means. "Small" is a filesystem that begins with a
hundred files. The *envelope* has 10^8.

| Work | Points | Uploads and swaps | Time | Metadata that stays behind |
|---|---|---|---|---|
| 1,000 small files with `CREATE`, `WRITE`, `COMMIT`, one call at a time | 2,000 | 8,500 small, 10,000 to 14,000 at the envelope | 2.5 to 3 min | 195 MiB small, 350 to 550 MiB at the envelope |
| The same with `--async-namespace` | 1,000 | 5,700 small, 6,000 to 10,000 | 1.5 min | 130 MiB small, 200 to 400 MiB |
| The same without the flag, 64 calls at once and in step, small directory | 32 | 1,100 to 1,300 | 3 to 8 s, a guess, since nothing was measured in parallel | 2 to 13 MiB |
| 10 GiB in a row, chunks of 1 MiB | About 85 | 10,700 | 25 to 30 s, a guess for the same reason, or 90 s on a link of 1 Gbit/s | 20 MiB, and at most about 85 MiB of chunks that a point caught half full |

The rows count no `SETATTR`. Each one adds 65 to 81 ms for a client that sends one call at a time. **Such a client
gets about 11 to 14 stable calls per second.** No group commit can help it. §15 says what can.

### 8. The bounds

**A set is as large as about 12 s of upload.** Else a slow link would need minutes for one point, and calls would get errors
although everything works. The limit *B* of one set follows each stored point that sent *n* bytes in the time *t* of its uploads and
its swap. *n* counts bodies as they were sent, and no block that was skipped:

- If *t* is above 12 s, *B* becomes *n* × 12 s ÷ *t*.
- Else, if *n* × 12 s ÷ *t* is at least 2 × *B*, then *B* doubles.

*B* limits the charge, which counts bytes before compression. So a set is right also if its data does not compress, and a set of text
is sooner sent. *B* is never above half of `--max-dirty`.

**The least *B* is two chunks and 3 MiB, and not below 5 MiB.** *B* starts there. Every call fits in it, so each seal makes room for
one. With the charge below, the largest calls need this at most (derived). A full block is 64 KiB, and has 1 KiB for its bookkeeping:

| The call | What it is charged | Sum |
|---|---|---|
| `WRITE`, past the old end and over the border of two slots | The old last chunk and the first slot, both made whole, and up to 1 MiB in the second slot. 26 full blocks are 1.65 MiB: 11 old and 7 new nodes of the file, and 4 old and 4 new blocks of the inode file. New entries and spare capacity are 0.3 MiB | 2 chunks and 2.95 MiB |
| `RENAME` from one directory into another, onto a name | Of each directory, 1 old leaf and 2 full old nodes with their decoded forms, a small top node, and the new ones: 3.1 MiB for both. For four records, 26 full blocks of the inode file: 1.65 MiB | 4.8 MiB |
| `CREATE` that splits a leaf and nodes, and makes the inode file longer | One directory as above, and 18 full blocks of the inode file | 2.7 MiB |
| `REMOVE` that joins | As `CREATE`, with 14 blocks. What joins fits in one block at each level, so old blocks are no more than one full one for each | 2.5 MiB |

The parts of a split share their entries, so they add little. A directory has a small top node if its names are spread evenly: 2^32 names
make at most about 90 children there. Whoever knows the hash key can choose names that need more. Such a call still gets room, by the
rule for a call that needs more than *B*.

**A call gets room** if the live set stays within *B*, and both sets together within 2 × *B*. A call that needs more than *B* gets it
when both sets are empty and no other call has room. So the set that comes back after a failed point has at most 2 × *B*, however many
tries fail. The price is on slow links: memory takes a smaller burst there. The write cache of ADR 0074 is the answer for bursts.

| The upload rate | *B*, with the default `--max-dirty`, chunks of 1 MiB, and data that does not compress (derived) | A full point |
|---|---|---|
| 1 Gbit/s | 128 MiB, after five full points | 1 s |
| 100 Mbit/s | 80 MiB | 7 s |
| 10 Mbit/s | 10 MiB | 8 s |
| 1 Mbit/s | 5 MiB, the least | 42 s |

**`--max-dirty`**, 256 MiB by default, stays the limit for the charge of both sets together. **The rule: changes keep in memory at most
the charge, the old chunks of running steps, and a constant.** Nothing that grows with the number of changes is left out. This is all
that a change, a set and a point keep, from the step to the end of the point:

| What | When it is there | Its charge |
|---|---|---|
| The buffer of a changed chunk | From the step until the point is stored | Its capacity: 1 KiB, doubled until the whole length of the chunk fits (§1), and at most one chunk |
| The rest of a changed chunk: its place in the set, in the lists of `Splice` and `Check`, and in the list of uploads | The same | 1 KiB. Derived: about 760 bytes |
| A changed name: the old and the new entry, and their places in the set and in the lists | The same | 1 KiB and the bytes of both names. Derived: about 520 bytes without the names |
| A changed record: attributes, new root, and the 264 bytes for `Edit` | The same | 1 KiB. Derived: about 750 bytes |
| An old block of a file or of the inode file | While a set holds it | Its length and 1 KiB |
| An old leaf of a directory | The same. `Splice` also keeps its decoded entries until it ends, 3.2 times the length | 5 times its length, and 1 KiB |
| An old node of a directory | The same. `Splice` also keeps about 324 bytes for each child of 52, 6.2 times the length | 8 times its length, and 1 KiB |
| A new node, a new leaf, and a block of the inode file with a changed record, for which `Edit` makes 64 KiB | Built by the point, but charged from the step | Its length and 1 KiB |

| What is outside the charge | Its bound |
|---|---|
| The old chunk that a step completes | A step lets go of it as soon as its bytes are copied. The call reserves at least its size until the step ends. So such chunks take at most what running steps have reserved, which is at most *B* |
| The lists of 8 `Splice` and `Check` calls that do not grow with the changes | 26 MiB. One file: 21 lists wait, each of 1,638 entries of 72 bytes, which are 2.4 MiB. About 7 more lists are in work, 0.8 MiB. One directory needs less, about 1.2 MiB |
| What `Missing` decodes | 8 MiB. At most 8 first looks work at once, and a last look is alone. Each decodes about 1 MiB: a leaf and two full nodes. `Missing` keeps nothing after it returns |
| The copies for encryption, compression and upload | 64 MiB with chunks of up to 1 MiB, or 138 MiB with deflate. With larger chunks up to 256 MiB (ADR 0063, ADR 0073) |
| A buffer that grows, while it is copied | One chunk, since that is in an exclusive hold |
| The placer, and the list of 65,536 numbers of §3 | About 7 MiB, rounded up. The placer was measured at its limits: at most 2.4 MB with Go 1.27.4 (ADR 0065, Assumption 7). The list is at most 4 MiB: 64 bytes for each number, an estimate for a map that has just grown |

**The constant** is the sum of the last five rows: about 110 MiB with chunks of up to 1 MiB, 180 MiB with deflate, and 330 MiB with chunks
of 32 MiB (derived). The cache and the fetches have their own bounds (ADR 0063). A running call keeps its record, and a `READ` the
buffers of its view. Those grow with the running calls and not with the changes. **All this is live memory.** Go collects only when the
heap is about twice as large, by default. So the process can take about twice the sum.

The figures come from reading `internal/tree`, `internal/dir` and `internal/inode`. The code of the sets and of `Missing` does not exist
yet, so its part is an estimate. Part P1 checks it when it settles the types, and test 13 measures all of it. Until then, the charges
above are the safe side of each derived figure.

- **A block that both sets hold is charged one time.** A block that a point hands over is charged its length and 1 KiB. The factor of a
  directory block comes back when the live set is found to need it (§3, *Letting go*). Until the rest is let go of, the live set can be
  above *B*.
- **The chunk of a file of 1 KiB is charged 2 KiB**, and not 1 MiB as today. But 4 KiB in a slot that is not the last one are charged a
  whole chunk, also in a hole. Growth charges the old last chunk its new length. So a `SETATTR` that makes a file longer is charged at
  most one chunk for its data.
- **Nodes can be more than data.** 65,536 chunks of 4 KiB, each under a full node of its own, are 256 MiB of data but need 8 GiB of
  nodes, old and new. The parts of a split share their entries (ADR 0064 §2), so a split is charged them one time.
- **An empty file in a new directory** is charged at least 2.3 KiB: its name, its record, and its part of a leaf and of a block of the
  inode file. So a set of 128 MiB has at most about 57,000 of them, and then `--async-namespace` waits for room too.
- **Scattered names in a large directory** need a leaf each. With full leaves that is about 390 KiB, so a set of 128 MiB has about 330
  such names (derived).

**Small random writes** cost a whole chunk each, in room and in upload, as today. A set of 128 MiB holds about 127 writes of 4 KiB to
different chunks of 1 MiB in a file of 1 GiB, so 0.5 MiB of what the program wrote. In a file of some TiB it holds about 113, since
each then needs a node of its own. With chunks of 64 KiB the numbers are about 2,000 and 660 (derived). A filesystem for such work
needs small chunks, which are chosen when it is created.

| Rule | |
|---|---|
| Room comes first | A call reserves what its step needs by its first look. If a later look needs more, for a join or since a seal came between, the call first lets go of every old block that it fetched and of every chunk that it copied or completed. Then it gives its room back and asks again for the larger amount. When it has that, it starts again at the first look. So two calls never wait for the room of each other, and a call that waits for room keeps no buffer that nothing counts |
| Order | Calls get room in the order in which they came, but bulk calls (below) come last. A removal and a truncate to 0 wait too |
| `--max-dirty` of 0 or less | Refused, with a hint. Today it means no limit, and an outage would fill the memory. This is `BREAKING` (O6). The least value is twice the least *B* |

Calls that change nothing never wait for a point or for room, but for `COMMIT`, which waits for a point. They can wait for a fetch.

**Waiting calls leave room on their connection.** `internal/sunrpc` runs at most 64 calls of one connection at once, and reads no
further call until one ends. So a connection has 48 *permits*, and one rule holds for every wait, for room, a fetch, the store, the
move lock or a point:

- **A call without a permit ends within 1 s.** It takes one before a step that it will wait for, and else when it has to wait longer.
  If none is free, it gets `vfs.ErrJukebox`, and has changed nothing.
- **Bulk calls have at most 32 of the 48.** They are `READ` and `WRITE` with `UNSTABLE`. So a `COMMIT` or a `MKDIR` gets a permit
  while hundreds of `WRITE`s wait for room.

So at least 16 places turn over each second, also while a store hangs under many reads. A `GETATTR` behind 300 queued calls then waits
about 19 s in the worst case (derived), and not minutes. That needs the rule in every call that fetches. ADR 0069 must apply it to
those that change nothing. `internal/sunrpc` puts the permits of a connection into the `ctx` of its calls.

**What a client can use against the server:** waiting calls keep their records, which ADRs 0056 and 0057 bound and `--max-dirty`
does not count. Names with chosen hashes can close one directory for new names, if the user knows the hash key (ADR 0066). Many
small stable calls make many points, and v0.3 keeps every old block. The v0.4 cleanup takes back that metadata.

### 9. A store that does not answer, and a mount that lost its bucket

**The store is `Failing`** when a point has failed, when `fsinfo` is in doubt, or when a point has run for 30 s. It is `Answering`
again when a point is stored, or when a doubt ends and both sets are empty. A failed point always leaves changes, so there is always
something to try. A doubt can also come without a point, when the `Refresh` of an idle mount reads an older `fsinfo`. Then `Settle`
runs as in §5. While the store is `Failing`, a call that would have to wait for a point is held **before** it changes anything.

**Each call has one clock**, which starts when the call comes. It covers all waits together:

| The call | At most | Then it gets | Why that is right |
|---|---|---|---|
| has no permit (§8) | 1 s | `vfs.ErrJukebox` | It changed nothing. RFC 1813 §2.6 asks the client to "wait and then try the request with a new RPC transaction ID" |
| has not made its step yet. It waits for room, for the store to answer, for a fetch or for the move lock | 30 s | `vfs.ErrJukebox` | The same. After 30 s `Step` refuses, so a late call can never change something behind the back of the client |
| is a `COMMIT`, or a stable `WRITE` that has written | 2 min | `vfs.ErrJukebox` | To ask again, or to write the same bytes again, is safe |
| is any other call that has made its change | 2 min | `vfs.ErrIO` (O2) | It cannot be sent again: a second `CREATE` would find the name. Its change stays in memory and is tried again |

So a store that is away never gives an error for file data. The program only waits. `UNSTABLE` writes, and names under
`--async-namespace`, go on until the memory is full or a fetch is needed.

**A slow link is normal work.** A call waits for at most two points of about 12 s. So `COMMIT` comes through at its first try. **A false
error** needs two points that take longer than what is left of the 2 minutes. The least rate without one is 2 × *S* ÷ (120 s − *w*).
*w* is what the call has waited before its step, at most 30 s. *S* is the least *B*, the most that one set then sends. Derived:

| `max-chunk` | *S* | The least rate, *w* = 30 s | The same, *w* = 0 |
|---|---|---|---|
| Up to 1 MiB, the default | 5 MiB | 0.93 Mbit/s | 0.70 Mbit/s |
| 16 MiB, the most in a plain filesystem | 35 MiB | 6.5 Mbit/s | 4.9 Mbit/s |
| 32 MiB, the most that `strata create` takes for an encrypted one | 67 MiB | 12.5 Mbit/s | 9.4 Mbit/s |

- **The conditions:** the rate is steady and all of it is for strata, no request fails, and the overhead of HTTP and TLS is not
  counted. Below the last column, an `fsync` beside a large copy may never come through. That is not solved.
- **A full point counts as late** if it takes more than 30 s, so below 1.4, 9.8 or 19 Mbit/s for the three rows. New calls are then
  held in turns, and some get `vfs.ErrJukebox`. That is a pause and no error.
- **One exception:** the upload rate falls at once to about a quarter or less. Two full sets of 12 s each then take longer than 90 s,
  and calls that wait for them can get a false error. After that *B* fits again.

**How long an interruption can be.** The `PUT` of a block makes four tries, and each gives up after 30 s without progress (ADR
0054). The swap makes one try, and then `Settle` reads, with four tries. In the worst case such a read hangs for 30 s after the end
of the interruption. Then come 5 s, the read, 5 s again and the new point. So a small point is stored at most about 40 s after the
end. **An interruption of up to about 80 s is bridged. If the store refuses at once in place of hanging, it is up to about 110 s**
(derived). Both hold for a call that made its step at once. What it waited before goes off, so 50 s and 80 s are left at worst. A
large point needs its upload time besides.

**Why 2 minutes.** The danger is a client that sends the call again on a new connection. The duplicate request cache does not know
it there (ADR 0002, Assumption 1). A `MKDIR` would be done twice, and the program would get `NFS3ERR_EXIST` for something that
succeeded. **The sources do not agree on whether Linux does that.** By the manual, it reconnects "on a fresh socket" after its tries,
which by `xprt.c` is after 180 s. In `clnt.c` no line was found that closes the connection then (*Sources*). If the code is right, the
cache answers the second try, and a longer wait does no harm. If the manual is right, the call is done twice. For macOS no public
text was found. Two minutes are safe under both readings, unless a call lay unread on a full connection for more than a minute. By §8
that needs about 1,000 calls before it that all wait. A test with both clients decides it (§14, 14). ADR 0002 decided against a cache
across connections, and this ADR does not reopen that.

**The mount mode** is a machine: `Writable`, `ReadOnly`, `Diverged`, `Halted`, `Closed`. `Halted` is new. In `Diverged` and
`Halted`:

- No point starts again. The reason is logged once, and nothing at each interval. This settles #102.
- Calls that wait get `vfs.ErrIO`, and so does every `COMMIT`.
- A new change gets `vfs.ErrROFS`. Today it is `vfs.ErrStale`, but a client then drops the object, which is still readable.
- Reads go on, and show the changes that were not stored. So a user can still copy them out.
- An older release does the same when the level rises under it: it only reads from then on.

**A mount calls `Refresh` every 60 s.** A writable one then reads `fsinfo` only in doubt, or if the last read or swap is older than a
quarter of the window, which is 6 h by default. `Refresh` never moves its view, only a point does (§4, §5). After an `Earlier`, a move
would add changes to a root that has them already. A read-only mount reads each time. After each call, whatever it returned, it
compares `Info().Active` with the root that it serves. If they differ, it calls `RootDirectory` there. If that succeeds, the view
moves. If not, the mount keeps its view, logs an Error, and does the same after the next `Refresh`, which reports true only once.

**A point that is due cancels the read of an idle `Refresh`.** On a store that hangs, that read would keep the point lock for about 2
minutes, and nothing would become `Failing`. An idle read that is cut off decides nothing and changes nothing. In doubt the store is
`Failing` already, and `Settle` goes on.

### 10. State and policy

| Machine | States and edges |
|---|---|
| Mount mode | As V1 of `docs/vocabulary.md`, with `Writable` → `Halted` → `Closed` |
| Point phase | `Idle` → `Building` → `Storing` → `Swapping` → `Idle`. `Swapping` → `Doubt` → `Idle`. `Idle` → `Doubt` when a `Refresh` ends in doubt. `Building`, `Storing` and `Swapping` go to `Idle` when the point fails. Every state goes to `Stopped` when the mount becomes `Diverged` or `Halted`. `Idle` and `Doubt` go to `Stopped` on a clean stop. From `Doubt`, the sealed set counts as not known to be stored |
| Store health | `Answering` → `Failing` when a point fails or is late, or `fsinfo` is in doubt. Back when a point is stored, or when a doubt ends with both sets empty |

Four exemptions, with their rows in `docs/adr/exemptions.md`. Their code does not exist yet. Part P1 adds its symbols to the rows, with
the signatures of §13:

- **E22, which set has a change or holds a block,** from the state rule. It is the place of the change and no field, and a hot path.
  The models pin it.
- **E23, the budget, the limit *B* and the permits,** from the state rule, as E1. They are amounts and have no named states, so a table
  would refuse nothing. Tests 9 to 11 and 13 of §14 pin them.
- **E24, the gate for changes,** from the policy rule's "in `internal/policy`". It is one pure function of the mount mode and the store
  health. It judges the mount and not the caller, and refuses every unknown state, as E11.
- **E25, that the store health goes back to `Answering`,** from the link of ADR 0018 §5. It widens what the gate allows, and no caller
  causes it. A stored point decides it, or the end of a doubt with both sets empty. Test 9 of §14 checks it.

E20 stays. No new policy is needed. Every permission check is asked again in the hold that makes the change (ADR 0032).

### 11. The specifications

Both come before the code (ADR 0013).

**`ConsistencyPoint.tla`**: a few steps over two directories, one of them with three leaves that can join and whose ranges can grow,
two files and a few inode numbers. Actions: `Look`, `Fetch`, `Lose`, `Apply`, `Refuse`, `Seal`, `StoreBlock`, `Swap`, `Settle`,
`IdleDoubt`, `End`, `LetGo`, `GiveBack`, `Reply`, `Crash`. `Look` and `Apply` are two actions, so another step can come between them.
`Lose` makes a block unreadable or wrong at any moment. `Swap` has the five outcomes that `FsinfoSwap.tla` allows one mount: stored,
not stored, in doubt, stored late, diverged. The two modules meet there by argument, and TLC does not check it. The durable root and
the root in the bucket are two variables, which v0.3 moves together (§15).

| Property | Says |
|---|---|
| `RootIsStored` | Each block that a root in the bucket names is in the bucket |
| `StoredIsOneState` | A stored root is the state after all steps up to one seal |
| `HeldIsEnough` | A point asks for no old block that its set does not hold, whatever was lost |
| `RefusedChangesNothing` | A call that was refused has changed no set |
| `AnsweredIsDurable` | A change whose call got nil after a wait is in the durable root |
| `NothingForgotten` | Until the process ends, a change of a name or a record is in a set or in the durable root |
| `NumberFree` | A number is given out again only if no view, no set and no possible late attempt names its old object |

Six rules of §3 are members of `Fixes`, each with a configuration that must fail without it: the fetch before the step, the last look
in the hold of the change, the blocks of a join, those whose range grows, those that the end of a point keeps, and the one hold that
judges and drops a block.

**`TreeData.tla`**: one file of three slots and its mode, with write, truncate, `chmod`, seal, a failed point, a doubt and a crash. A
read has two actions, one that takes its view and one that uses it. A write to a sealed chunk has two, the copy and the change.
`NewestBytes`: a read gives the newest bytes of the moment of its view. `CutStaysCut`: a byte that was cut never comes back.
`StoredIsOneState`: a stored root is the file at one seal. `TreeIsNewest`: the record in a stored root has the tree of all data up to
its seal, also if the last set changed only the mode. Two rules of §1 are members of `Fixes`: no set holds a root, and a buffer that
was sealed is never written.

`NfsDurability_AnsweredBeforeCommit` flips to `MustHold` when the new backend answers calls, which is at the cutover.

### 12. The text of `internal/vfs`

The package changes with part P7. `internal/blobfs` keeps the old behaviour until the cutover, which is a row in the conformance
table of ADR 0061 §10. The proposed text, exactly:

**`Commit`**, in place of the first paragraph:

```go
	// Commit makes changes durable. A SetAttr, Create, CreateExclusive, Mkdir,
	// Symlink, Remove, Rmdir or Rename that returns nil has made its change
	// durable, unless the backend was told not to wait for them. Then a crash can
	// undo a change whose call returned nil, and no later call reports that. A
	// Write that reports Unstable may return before its bytes are durable, but a
	// client learns of their loss from the write verifier in a later WRITE or
	// COMMIT reply (RFC 1813 §3.3.7), and sends them again.
```

The second paragraph stays, word for word. A third one follows it:

```go
	//
	// A call that changed something and could not make it durable in time fails
	// with ErrIO. A Write can fail with ErrJukebox instead. The change stays in
	// effect, its times and a verifier that it cleared included, and may still
	// become durable later. ErrJukebox says that the client should send the same
	// call again, and that this is safe: the call changed nothing, or it is a
	// Commit or a Write.
```

**These words change in other comments.** A call that fails with its change in effect then clears a verifier too:

| Where | Now | New |
|---|---|---|
| `FS` | From "A call that fails changes no time either" to the end of that paragraph | "A call that fails changes no time either, unless it fails because its change could not be made durable. Any call that changes something can fail so. What it then leaves changed, Commit says." |
| `SetAttr` | "a call that returns an error has changed nothing, and" | "a call that returns an error has changed nothing, unless it could not make the change durable, and" |
| `SetAttr` | "A SetAttr that returns nil having set" | "A SetAttr that has set" |
| `Write` | "A Write that returns nil having written" | "A Write that has written" |
| `CreateExclusive` | "until the first SetAttr that returns nil having set at least one attribute, or the first Write that returns nil having written at least one byte" | "until the first SetAttr that has set at least one attribute, or the first Write that has written at least one byte" |
| `CreateExclusive` | The last sentence | "CreateExclusive waits for that change to be durable as Create does." |

### 13. The code

| Package | What it is |
|---|---|
| `internal/tree`, `internal/dir` | One new method each, `Missing`. From a stored root, the changes of the sets, one more change and the held blocks, it gives the old blocks of §3 that are not held. Those are all that `Splice` could ask for, on this root and on the one that the sealed set makes. It gives the error of `Splice` for a held block that is wrong, and for a tree that would be too deep. It fetches nothing, and may name too many but never too few |
| `internal/budget` | The room for changes, and the limit *B* |
| `internal/change` | The two sets, the held blocks, the look-ups and the giving back. It does no input or output |
| `internal/point` | The point, the triggers, the waits, the mode, the refresh and the stop |
| `internal/sunrpc` | The permits of a connection |

The shape that the backend sees. The exact signatures, those of `Missing` included, are settled in part P1:

```go
func (p *Points) Enter(ctx context.Context, need int64) (*Pass, error)  // permit, mode, health and room; it holds no lock
func (p *Pass) Step(step func(*change.Step) error) (Ticket, error)      // §3; refuses after 30 s
func (p *Points) Wait(ctx context.Context, t Ticket) error              // nil only if the step is durable
func (p *Points) Flush(ctx context.Context) error                       // for COMMIT
func (p *Points) Stop(ctx context.Context) error                        // the last point
```

`step` can run more than once, and changes something only in its last run. A move of a directory takes the move lock between `Enter`
and `Step`. The methods of `vfs.FS`, the listing and the cutover are ADR 0069's.

### 14. How it is verified

1. The model checks of §11, before the code.
2. **Held is enough.** Random histories of steps, seals, failed points and stored points, with small limits and with the real ones.
   `Splice`, `Check` and `Edit` get only the held blocks. If one asks for another block, the test fails. Many removals at once,
   joins that go up two levels, a node with one child, and chunks of zeros each occur. The held blocks do not grow over 1,000 points
   under steady work. Three cases have their own tests. Steps in parallel: two `REMOVE`s in two leaves that only together make a range
   fit, and two `CREATE`s of one name. A half that is emptied and sealed, into which a name comes during the point. And steps that
   come to need a block just when it is let go of.
3. **Lost or wrong before the call.** For each row of §3: the call fails with its status, nothing has changed, and an unrelated call
   beside it becomes durable. One case is an object that always gives 500 beside a store that works. In others the block is there and
   does not match its parent, breaks the layout, or would make the directory too deep. No case halts the mount.
4. **Lost after the call.** Each old block of a change is lost between the step and the point. The change is stored.
5. #44: 32 stable writers to 32 files that all begin while a swap is held need one more swap, also beside a damaged file.
6. #199: a truncate into a chunk that is damaged, and one that is missing, fails at once. Other files are stored. A truncate to 0
   and a whole write of that chunk succeed.
7. #102: a diverged mount makes no request and no log line in 10 intervals. The same for `Halted`.
8. A crash at each step of §4, on a store that records requests: a new mount finds the old root or the new one, whole. A `Store`
   before the last `Check`, and a `Swap` before the last `Store`, each fail the test.
9. Every call of §9's table ends at its time, with its status: with a store that dies at the swap, one that hangs, and an `fsinfo`
   that reads as older. A call whose fetch returns after 31 s changes nothing. A point fails when the set has only one change: the
   next tries come, and the health returns to `Answering`. The `Refresh` of an idle mount reads an older `fsinfo`, and later the right
   one: the health returns without a point. A store hangs in the read of an idle `Refresh`, and a `MKDIR` comes: 30 s later the health
   is `Failing`, and new calls change nothing. After 100 failed tries beside a bulk copy, the set has at most 2 × *B*.
10. A store that is slow and works, at 10 and at 1 Mbit/s, on a clock of the test: a large copy, a `COMMIT` of a file that is
    written all the time, and `MKDIR`s beside them, from the first call after the start. No call gets an error but `vfs.ErrJukebox`,
    each `COMMIT` gets nil at its first try, and *B* follows §8. The copy is first text and then data that does not compress. One
    more case has a sudden fall of the rate to a third, and one has chunks of 16 MiB at 10 Mbit/s. At the least *B*, with chunks of
    4 KiB, 700 KiB, 1, 16 and 32 MiB, the largest `WRITE` of §8 fits in *B*, and gets room beside other `WRITE`s after one seal. The
    same for a `WRITE` of 1 MiB of zeros over data.
11. On one connection, 300 `WRITE`s without room, and then a `GETATTR` and a `COMMIT`. The `GETATTR` gets its reply within 20 s. The
    `COMMIT` gets nil, and never `vfs.ErrJukebox`.
12. Write, point, truncate down, truncate up, read, write one byte: no cut byte returns (ADR 0064). A read whose view was taken just
    before the end of a point, or before a giving back, gives acknowledged bytes. A read-only mount whose new root cannot be read
    keeps its view, and moves when it can (ADR 0067 §9). After an `Earlier`, a writable mount shows each change once. One history is
    fixed: a first write copies a sealed chunk and waits for a fetch, the point fails, a second write to that chunk is answered, the
    chunk is sealed again, and the first write goes on. The bytes of both are there. The same with a read in place of the first write,
    and with a cut in place of the second. In one more, a seal comes between the two looks of a write to a chunk of the live set.
13. The tests that ADR 0065 §16 and ADR 0066 §14 ask for, as *What the accepted ADR changes elsewhere* reads them. The live memory
    after a collection, measured in each step of §4, is never above the rule of §8. Four cases: 4 KiB at the start of each of 4,000
    slots of a sparse file. Files with a short last chunk that grow by a `WRITE` far behind it and by a `SETATTR`. Empty `CREATE`s in a
    new directory under `--async-namespace`, with a store that is away: they stop at the bound, and each further one gets
    `vfs.ErrJukebox` after 30 s and has changed nothing. When the store is back, all answered names are stored. And under the same flag,
    names scattered over a directory of 10^6 entries, created and removed. One more case has full sets, and a seal between the two looks
    of many `WRITE`s that each complete a chunk: while they wait for the larger room, they keep no old block and no buffer of a chunk.
    The largest `RENAME`, `CREATE` and `REMOVE` of §8 fit in the least *B*. Each changed chunk has the length that `Splice` asks for,
    also after a cut, growth and a giving back. The race detector runs over writers, readers, points and a stop together.
14. By hand before the release: a Linux and a macOS client, a store that hangs for 5 minutes, and a `MKDIR`, a `REMOVE` and a
    `RENAME` that wait. No call is done twice. The same with a wait of 10 minutes in a test build shows if a longer wait is safe (O2).
15. **The tree in a live record.** Data is sealed, a `chmod` comes during the point, two points are stored, and a new mount reads all
    data and the new mode. The same for a directory, for both inside the record, and with a first point that fails.

### 15. A faster answer

| | What it is | One call | 1,000 small files | In the way |
|---|---|---|---|---|
| (a) | This design | 59 to 92 ms at the median | 2.5 to 3 min, 8,500 requests | Nothing |
| (b) | An intent log in the bucket: one small object for each group of waiting calls. A mount replays the log | 11 ms at the median, 44 ms at p90. About 50 calls per second | About 40 s, 2,000 small objects and a few points | A second writer must be able to close the log. The replay is a second way to change names. It needs a new level |
| (c) | Smaller uploads for a point | At best about half of (a) | | The formats close it. A block of the inode file is 64 KiB whatever is in it |
| (d) | The write cache of ADR 0074 | Under 1 ms on a good NVMe disk, several ms on others, from memory | Seconds, and 1 to 3 points in the bucket | ADR 0074 |

The 50 calls and the 40 s of (b) rest on a mean of about 20 ms for a small `PUT`, my estimate from the measured 11, 44 and 79 ms.

**The decision:** v0.3 is built as (a), with the seam for (d), which is faster and cheaper wherever there is a disk that survives. (b)
would remain only for a machine without one, and a later level can still add it.

**The seam that v0.3 must have:**

- Steps 4 and 5 of §4 are behind one interface. It takes the blocks and the root, and says stored, not stored, in doubt or
  diverged. The health and the times for *B* come from it too. With the cache, a point is durable on the disk first.
- Look-ups, `Splice`, answers, the budget and freed numbers use the *durable* root. Only `internal/volume` knows the bucket's.
- Reads go through `tree.Blocks` and never through `*block.Layer`, since a block can be only on the disk. Such a block is never
  *Known* to the block layer.
- `Stopped` can be reached from every phase, since a divergence can then come at any time.

### 16. The parts

| # | What | Worker | Waits for | Tests of §14 |
|---|---|---|---|---|
| P0 | A probe for the conditional `PUT` in `cmd/strata-measure` | `junior-coder` | its text in `docs/strata-measure.md` | its own |
| P1 | `docs/DESIGN.md`, `docs/vocabulary.md`, the cross-references, the exact signatures of §13 and of the interface of §15, the symbols of E22 to E25 | `architect` | nothing | |
| P2, P3 | `docs/tla/ConsistencyPoint.tla`, then `docs/tla/TreeData.tla` | `architect` | P1 | 1 |
| P4a, P4b | `Missing` in `internal/tree`, and in `internal/dir` | `coder` | P1 | 2, for one tree |
| P4c | `internal/budget` | `coder` | P1 | the rules of §8, without a point |
| P4d | The permits in `internal/sunrpc` | `coder` | P1 | 11, with a handler that waits |
| P5a | `internal/change`: file data, views, held blocks | `coder` | P3, P4a | 2, 12, without a store |
| P5b | `internal/change`: records, directories, numbers | `coder` | P2, P4b | 2, 3, 4, without a store |
| P6a | `internal/point`: steps 1 to 3 of §4 | `coder` | P5a, P5b | 2, 4, 13, 15 |
| P6b | `internal/point`: the interface of §15 for the bucket, the end, the giving back | `coder` | P6a | 8, 9 |
| P6c | `internal/point`: triggers, waits, health, mode, refresh, stop | `coder` | P4c, P4d, P6b | 3, 5, 6, 7, 9 to 13 |
| P7 | The text of `internal/vfs`, with the first `vfs.FS` of the new backend (ADR 0069) | `architect` | P6c | the conformance suite, 14 |

`test-author` writes the tests of each part beside it, from this ADR. P4a to P4d have separate packages, and P5a and P5b separate
files. They can run together if each gets its own worktree. The others run in series.

## The owner's decisions

All are of 2026-12-25. O3 to O5 are in ADR 0074. The owner was not asked about the rest of this design, which is my judgement.

### O1. A change of attributes waits, as a new file does

**The question:** "When a program changes permissions, owner or times, or cuts a file short, should it wait until the change is safely
in the bucket?" The reasons for it: RFC 1813 §4.7, the NFS server of Linux on an export with `sync`, and that an undone `chmod` can
open a file that its owner had closed.

**The answer:** "Wait (Recommended)".

**What follows:** `SETATTR` waits as `CREATE` does, and `--async-namespace` turns that off (§6, §7).

### O2. A change that cannot be made durable gets an error after 2 minutes

**The question:** "Suppose the store stops answering just after a program created, renamed or deleted something, and the program is
still waiting. What should it see? strata keeps trying in every case, and file contents never get an error for this reason." The options
were, in this order, "Error after 2 minutes (Recommended)", "Wait up to 10 minutes" and "Error at once".

**The answer**, typed: "A but how do we handle if the caching is in use?"

**How it was read.** The options had no letters on the card, so the session asked again on the same day: "Store away, no cache: what
should a waiting program see?" The two answers to choose from were "Error after 2 minutes" and "Error at once". The owner chose "Error
after 2 minutes". ADR 0074 §1 answers the question about the cache.

**What follows:** §9. In every case strata goes on trying. File data never gets an error for this reason, and neither does a call that
has changed nothing yet. After at most 30 s strata has noticed the trouble, and holds new calls before they change anything.

| | An error at once | An error after 2 minutes, chosen | Wait up to 10 minutes |
|---|---|---|---|
| An interruption of up to about 80 s | Those programs fail, though the change can still be stored later | They pause and go on | They pause and go on |
| Between about 80 s and 2 minutes | The same | They go on if the store refuses at once, up to about 110 s. Else some get an error | They pause and go on |
| A longer one | The same | They get an error after 2 minutes | They pause, up to the limit |
| A slow link that works, chunks of up to 1 MiB | Not touched | No false error above about 0.93 Mbit/s, but for a sudden fall of the rate to a quarter | No false error |
| The same, chunks of 16 or 32 MiB | Not touched | No false error above about 6.5 or 12.5 Mbit/s | No false error |
| The risk | None | Safe under both readings of the Linux sources | If the client reconnects after 3 minutes, the call is done twice. The program then gets a wrong error, "exists" or "not found", for something that succeeded |

The numbers in the middle are derived in §9, with their conditions. The 80 s and 110 s are for small changes, and for a call that did
its work at once. A call that first waited can have up to 30 s less. The rates are for a steady link that strata has for itself.
Whether the risk of a longer wait is real is not known (§9, *Why 2 minutes*). If the test of §14, 14 shows that both clients stay on
their connection, a longer wait is safe, and only one number changes. That would be a new question to the owner.

### O6. `--max-dirty` of 0 or less is refused

**The question:** "Today, --max-dirty 0 means there is no limit on unsaved data in memory. Should the new version refuse that setting?"
The card said that whoever uses 0 today must choose a size when upgrading, and that this is a breaking change.

**The answer:** "Refuse it (Recommended)".

**What follows:** §8. The card did not name the least values, which are my judgement: 10 MiB with chunks of up to 1 MiB, 70 MiB with
chunks of 16 MiB, and 134 MiB with chunks of 32 MiB.

## Open issues

The proof of concept keeps each defect until the cutover. The issues can close then, not before. For #71, #106, #107, #196 and #201
only the titles were known here.

- **Settled here:** #44 (§3, §7), #199 (§3) and #102 (§9). **By others:** #71 (ADR 0064), #106 and #201 (ADR 0063), #107 (ADR 0065),
  #196 (ADR 0067 §6), and #42 by the keys of ADR 0065 §16, with a test in P5a.
- **#141:** settled within one mount by ADR 0067 §8 and §5 here. A late write of an earlier process makes the next mount diverge. No
  answered change is lost, and a new mount helps. A store without conditional writes, and a late write of a creation, stay open.

## To measure

1. **Before P6b, on the owner's store:** `strata-measure --probe throughput`. It exists. It decides if 32 uploads at once are right,
   and replaces the guesses of §7. Then the conditional `PUT`, 200 times in a row on one key, alone and after 1 and 7 uploads at once,
   which is a small point. That needs P0.
2. **With the code:** the bytes that one `CREATE` stores against the derived 140 and 268 KiB, the longest exclusive hold of the gate
   and the wait for it with 64 and 256 writers, how often a removal fetches a neighbour, and a step with 10^5 changes in a directory.
   Also the live memory against each row of the tables of §8 (§14, 13).

## Assumptions

Each is my judgement.

1. A point starts at once if a call waits. One that stores blocks always writes `fsinfo`, also if the new root equals the old one.
2. A call that changes something gets `vfs.ErrJukebox` after a store failure. ADR 0064 §12 has `vfs.ErrIO`. Reads keep that.
3. `COMMIT` ignores its file and its range, as today.
4. The times of §5 and §9, but for the 2 minutes (O2). The numbers of §8, the least `--max-dirty`, and that bulk calls come last. The flat
   charges and the factors 5 and 8 are generous on purpose, and so is the limit of 8 first looks at once.
5. The bound of 65,536 numbers in §3. 8 files or directories, and 32 uploads, at once in a point. One exclusive hold for all steps.
6. `vfs.ErrROFS` in a diverged or halted mount. `ErrNoEpoch` and `ErrInvalid` from `Swap` halt the mount.
7. That the macOS client tries again after `vfs.ErrJukebox` is from memory. For Linux, ADR 0033 read the code.
8. The new packages, the methods and their names, and the name `Halted`.
9. An operator whose store never takes one block prefers a mount that waits to one that drops data.

## Alternatives considered

- **Make the change first, and leave it out at the point if a block is lost.** An earlier draft did so. It needed many more rules, and
  a review found faults in most of them.
- **Fail the whole point for one lost block**, as today. That is #44 and #199.
- **A fixed size of a point.** At 10 Mbit/s a point of 128 MiB takes 107 s. A smaller fixed size makes more points on fast links.
- **Defer a write to a sealed block**, as WAFL does. A writer of one hot chunk would then wait for each point. A copy is cheaper.
- **Upload data before the seal.** A chunk that is written again is uploaded twice, and ADR 0061 §3 needs all names first.
- **A minimum time between two points.** One client makes the same points then, only later. For many, the running point gathers them.

## Consequences

**Better:** what a client was told is done survives a crash. A damaged place refuses its own changes and touches nothing else. Many
clients share a point. A store that is briefly away causes a pause and not an error. A slow uplink needs no setting.

**Worse:** a program that makes files one at a time gets about 11 to 14 calls per second. Old metadata stays in the bucket until
v0.4. After an error, a change can still become durable. Some calls fetch before they are answered. `Missing` must never name too few
blocks. A fault of strata itself in one file stops the changes of the whole mount. Hard to change later is the promise that a call
changes nothing if it fails for a damaged block.

**What stays possible:** the write cache (§15), SMB, and the cleanup of v0.4 (ADR 0061 §3). A replica (#266) can copy a stored root at
any time, since each point has a complete list of its new blocks, children first.

## What the accepted ADR changes elsewhere

**Duties of accepted ADRs that are met in another way, and one that is replaced.** They asked how a point gets past a block that it
cannot read. Here the point has the block, or the call was refused:

| Where | What it asks | How it is met |
|---|---|---|
| ADR 0064 §12 | `vfs.ErrIO` for a store failure | A call that changes something gets `vfs.ErrJukebox`, and has changed nothing |
| ADR 0064 §14 | One file that cannot be saved must not stop the others, also after `tree.ErrLayout` | Its changes are refused when they come. The step judges the blocks that it holds |
| ADR 0064 §14, ADR 0066 §8 | After `ErrMismatch` from `Check`, or a failure "in any other way", leave out that file or directory and store the others | **Replaced: the mount becomes `Halted`.** No call can be refused for it, since it shows only at the point. The steps have judged every block of the bucket, so it is a fault of strata itself. What else that fault has made wrong is not known, and to leave out one directory needs rules on what must go with it |
| ADR 0065 §10, §16 | Leave out the steps of a block that cannot be read at the point, and those that rest on them | The block is held, so all are stored. The two moves of §10 with the block of *m* unreadable at the point are both stored |
| ADR 0065 §12 | One object that always fails with a status such as 500 must not stop every later point | Only calls that need it fail. No point asks for it |
| ADR 0065 §16 | Tests with an unreadable block of the inode file, and with a directory that cannot be saved. `NoGrowth` after a failed `Splice` | The calls of that block are refused, all others are stored. The second case cannot arise. A creation calls `NoGrowth` when it finds that the way to the end is lost |
| ADR 0066 §8, §14 | Leave out changes after a `*LostError` or `ErrTooDeep`, up to 8 tries. What happens if a step is taken back | The call gets the error in its step, so an addition is refused when it comes. At the point, either one is a fault of strata, and halts the mount. No step is taken back |
| ADR 0066 §14 | A `REMOVE`, and a `RENAME` to another directory, beside a lost leaf, with a `CREATE` of another client: only the `CREATE` is stored | The `REMOVE` and the `RENAME` get `vfs.ErrIO` and change nothing. The `CREATE` is stored |
| ADR 0066 §14 | A leaf that is lost between call and point: only the changes in its range are not stored | They are stored too |

**The duties to count memory** are met by the tables of §8:

| Where | What it asks | How it is met |
|---|---|---|
| ADR 0064 §6, §14 | Count the nodes and the lists of entries, and not only dirty bytes | As asked for the nodes, and for the entries that a change adds to a list: they are in the 1 KiB of a changed chunk. The entries of old nodes in the lists are not charged. They have a bound that does not grow with the changes, 26 MiB for 8 files at once |
| ADR 0065 §16 | Count the memory of `Edit` | As asked: 64 KiB for each block with a changed record, and 1 KiB for each record, which has its 264 bytes |
| ADR 0066 §14 | Bound the memory of the changes of a directory | As asked: each name, each old block with its decoded form, and each new block is charged, and `--max-dirty` bounds the charge |

**The files that change**, in part P1 unless a line says otherwise:

- `docs/DESIGN.md` §5 (the "deferred" of step 1, held blocks, `SETATTR`, the triggers), §9 and §16. `docs/vocabulary.md` (§10, §11).
  `docs/adr/exemptions.md` has the rows E22 to E25 already, and P1 adds their symbols.
- Cross-references in ADR 0042 (`SETATTR` and the failed point are settled here), in ADRs 0064 to 0066 at the sections above and for
  `Missing`, in ADR 0067, and in ADRs 0002, 0003, 0005, 0012, 0014 §7, 0023 and 0033 (what holds for the new backend is here).
- ADR 0063 §17: the `PUT` times of 2026-12-23. ADR 0061 §9 and §10: the row 0068 without "deferral", and conformance rows for
  `Commit`, for the status of a diverged mount, and for `--max-dirty` 0.
- At the cutover, `README.md` on what a crash can undo and on `--max-dirty`, and `CHANGES`, as ADR 0061 §12 says: names and
  attributes wait by default, `--async-namespace`, and `BREAKING:` for `--max-dirty`.

## What this does not decide

- What ADRs 0069 to 0072 and 0074 have, and cleanup, snapshots and rollback (v0.4).
- Whether 64 calls for each connection are enough now that calls wait. A measurement at the cutover shows it.
- How a mount recovers from `Diverged` or `Halted` without a restart, and how a name is removed whose record is in a lost block.

## Sources

All web pages were read on 2026-12-25, through a tool that returns excerpts. `nfs(5)` and `clnt.c` were read twice.

- The owner's run of `strata-measure` on 2026-12-23, as the session relayed it. The simulation of §7 is the session's.
- RFC 1813, <https://www.rfc-editor.org/rfc/rfc1813.txt>: §1.6 and §4.7, quoted above. §2.6, `NFS3ERR_JUKEBOX`. §3, that the lists
  of errors "are not intended to be the definitive statement", so it is allowed for `COMMIT` and `WRITE` too. §3.3.7, the three
  kinds of write and the verifier. §3.3.21, `COMMIT`, which asks only for the data and metadata of the file.
- Linux, `fs/nfsd/vfs.c`, <https://raw.githubusercontent.com/torvalds/linux/master/fs/nfsd/vfs.c>: `nfsd_setattr` calls
  `commit_metadata`, which does nothing unless the export is `sync`.
- `nfs(5)`, <https://man7.org/linux/man-pages/man5/nfs.5.html>: over TCP the default `timeo` is 600, which is 60 s, with linear
  backoff. Each request is retried twice, and then the client "attempts to reconnect to the server on a fresh socket".
- Linux, `net/sunrpc/xprt.c`, <https://raw.githubusercontent.com/torvalds/linux/master/net/sunrpc/xprt.c>: `xprt_calc_majortimeo`
  adds the increment for each retry to the first timeout, so 180 s with those values.
- **Against the manual:** Linux, `net/sunrpc/clnt.c`, <https://raw.githubusercontent.com/torvalds/linux/master/net/sunrpc/clnt.c>.
  After a major timeout of a hard mount, `rpc_check_timeout` calls `rpc_force_rebind` and `rpcauth_invalcred`. A call is sent again
  over the existing connection while that is connected. `call_decode` can close it, by `xprt_conditional_disconnect`, but only for an
  incomplete reply and if `cl_discrtry` is set. What `rpc_force_rebind` does inside was not in the excerpt.
- Apple, `mount_nfs.8`,
  <https://raw.githubusercontent.com/apple-oss-distributions/NFS/main/mount_nfs/mount_nfs.8>: a first timeout of 1 s. It does not
  say when a TCP client reconnects.
- Linux, `fs/nfs/nfs3proc.c`: the read failed with HTTP 429. What §9 needs of it is from ADR 0033, *Sources*.
- The code of this repository at `d90062c`, in part. For §3 and §8: `Splice` and `Check` in `internal/tree` and `internal/dir`, and
  `Edit` in `internal/inode`. For §8: `internal/sunrpc/rpc.go`, and `internal/block/store.go`. That the heap can reach twice the live
  memory is from `docs/strata-measure.md`. For §9: `internal/store/s3.go` and `internal/volume/refresh.go`.
