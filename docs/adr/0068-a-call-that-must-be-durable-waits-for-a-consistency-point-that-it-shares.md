# 0068. A call that must be durable waits for a consistency point that it shares

**Status:** Accepted on 2026-12-25, on the owner's answers of that day (*The owner's decisions*). The swap and parallel uploads were
measured on 2026-12-28, after the acceptance and before part P6b (*To measure*). `docs/DESIGN.md`, `docs/vocabulary.md` and the other ADRs
follow it since 2026-12-27. The exact signatures are in §13 and §15 since that day. Their code is written, with parts P4a to P4d, P5a, P5b and
P6a to P6c: `Missing` in `internal/tree` and in `internal/dir`, `internal/budget`, the permits in `internal/sunrpc`, `internal/change` and
`internal/point`. The tests of these parts are written too, and §14 names the cases that come with P7. `internal/change` uses `Missing` of both packages.
`internal/point` uses `internal/change` and `internal/budget`, and `NewBucket` puts it on `internal/volume` and `internal/block`. The backend of
ADR 0069, `internal/bucketfs`, uses `internal/point`. The permits of `internal/sunrpc` have no user until its cutover.
**Date:** 2026-12-25
**Revised:** 2026-12-27 — with the first half of part P1. *Status* no longer says that the documents follow later. §1 cites the old text
of `docs/DESIGN.md` §5 as past. §16 says what is done: P0 is on `main` as #310. *To measure* names the probe for the swap. *What the
accepted ADR changes elsewhere* says where the duties of ADR 0064 stand, and which changes are made. No decision changed.
**Revised:** 2026-12-27 — with the second half of part P1. The signatures are in: §13 for the packages, and §15 for the interface behind
which a point is made durable. §10 has the events of the three machines, and the symbols of E22 to E25. §3 says how the sums of the
changes are kept: by range, and not for each old block. §8 has a count of the largest calls that a reader can repeat. Three derived
figures there went up, and no charge and no least value moved. §9 says what an idle read that is cut off logs. Assumptions 10 to 18 are
new. No decision changed.
**Revised:** 2026-12-27 — after a review of that second half. §8 counts the neighbours of a chunk that becomes all zeros, also in the
inode file: `RENAME` needs 4.9 MiB and `REMOVE` 2.6 MiB, and no least value moves. §13 corrects what a cut leaves out of the count, and
refuses an entry that claims more than its length can have. The move lock is taken by `Step`, after the room (§2, §3, §13). A block that
is let go of is judged against the set that has it (§13). §10 says what an end does that comes late or twice. §9 names both places that
log a cut read. Assumptions 19 to 22 are new. No decision changed.
**Revised:** 2026-12-27 — after a second review. In a directory, `Missing` also names a node whose sums are false for certain (§13). A
move of a directory keeps its place in the walk upward, and no block of an ancestor for its last look (§3, §8, §13). The move lock is
never held during a fetch (§2). Assumptions 23 and 24 are new. No decision and no least value changed.
**Revised:** 2026-12-28 — after a third review. The walk upward holds the whole way to one ancestor, up to 195 KiB, and not one block
(§3, §8, §13). A move that comes just before the last look of another one is now a case of test 2, since `internal/point` cannot make it
(§14). No decision and no least value changed.
**Revised:** 2026-12-28 — with the code of parts P4a, P4c and P4d. *Status*, §8 and §10 say which code exists. §13 has one more rule for
`internal/change`: a held block is never a nil slice, also if it is empty. Test 2 of §14 has a case for it. No signature and no decision
changed.
**Revised:** 2026-12-28 — with part P2, `docs/tla/ConsistencyPoint.tla`. §3 and §13 now say with which changes the letting go judges a
block after a seal: those of the sealed set alone. §11 names the nine rules that are members of `Fixes`, and counts the configurations.
§14 has two new cases: the letting go after a seal, and a number that a late attempt names (ADR 0065 §16). Assumptions 25 to 27 are new.
§11 also says what the runs of that day showed: no hole in the design. No signature and no decision changed.
**Revised:** 2026-12-28 — with the code of part P4b. In a directory, `Missing` has one more rule, for a range whose bytes and numbers of
blocks contradict each other (§13). A review found that a false node could else put a wrong count into the `Splits`. So `Missing` can now
refuse a step that only adds a name, and `ErrInvalid` has one more cause, also for an empty or inline directory. §13 also says when a false
node gives no error, and how many of them a call can fetch. §3, *Consequences* and Assumption 24 follow. *Status*, §8 and §16 say that
the code exists. No signature changed.
**Revised:** 2026-12-28 — with part P3, `docs/tla/TreeData.tla`. §11 names its actions, its eight rules in `Fixes` and its configurations,
and says what the runs of that day showed: no hole in the design. §1 now says two things that it left open: the size at the beginning of a
set counts for `Keep`, and a call keeps a reference to the buffer that it copied. §8 bounds these buffers. For that, a call reserves at
least their capacity, and a look takes nothing before that room is there (§3). So one signature changed: `Look` of `internal/change` gets
the room (§13). §8 now says that a call that could change something can wait for room, also if it changes nothing in the end. Test 13 of
§14 has new cases, and Assumption 28 is new. No sum, no least value and no decision of the owner changed.
**Revised:** 2026-12-28 — with the code of part P5a. §13 has a list of what that code settled in `internal/change`: numbers, charges, the
order of the results, and what counts as a change. Test 2 of §14 says where the joins of two levels are tested, and what room the first of
two moves has. §3 now says that the letting go judges in parts and drops at the end, and §11 how the model differs. §3 and §4 say that the
live set takes no data chunk from a point. Assumption 5 has the places of one hold. The test for #42 moves to part P5b (*Open issues*).
*Status*, §8 and §16 say which code exists. No signature, no value and no decision of the owner changed.
**Revised:** 2026-12-28 — with the contract of part P5b, the second part of `internal/change`. §13 has a second list of what is settled:
records, names, numbers, the walk upward and their charge. An old leaf is charged by its entries, and a split of a directory is charged
(§8). No call gets room between the end of a point and the end of the letting go (§3, §4, §13). §8 says what can pass `--max-dirty`. One
hold of the letting go has a bound by bytes too (§3, §13). §10 has exemption E26. New in §13 are `Sets.Avoid` and `dir.LeafCount`. Tests 9
and 13 of §14, *What this does not decide* and Assumptions 4, 5 and 18 follow, and Assumptions 29 to 31 are new. No other signature, no
least value and no decision of the owner changed.
**Revised:** 2026-12-28 — with the code of part P5b. `SetRecord` now refuses a move of a directory for which `IsBelow` has not given false
in the same run, and `IsBelow` refuses a directory that the run created (§3, §13). The Need also notes the `Generation` of the target. So
no move stores a loop, if the caller keeps one duty: each directory has a name in its `Parent` (§13). §10 has exemption E27. The comments of §13 on a step, on `Apply`, `Got`, `Lost`, `ViewDir`, `LetGo` and `Dirs` say what the code
does, and §13 says how long a hold of `ViewDir` can get. *Status*, §8, §10 and §16 say which code exists. Test 2 of §14 has the refusals, and
Assumptions 32 and 33 are new. No signature, no value and no decision of the owner changed.
**Revised:** 2026-12-28 — with the contract of part P6a, the first part of `internal/point`. §13 has a list of what is settled: how much room
a call asks for, how long it can wait, what wakes a point for it, the clock, the fetches, the move lock, the errors, what steps 1 to 3 of §4
give, and what is logged. The table of errors has two new rows, and one that is longer. `Budget.Amounts` is new. §15 says when `Watch` comes.
§8 charges a changed record 1.5 KiB in place of 1 KiB, since it needs more than was counted. §14 says which cases of test 13 run in each
build, and which somebody runs by hand. §16 has the stages of P6a, and says what is left for P6b and P6c. §10 has exemption E28, §11 says when
the rows of `trace.tsv` come, and Assumptions 34 to 41 are new. No other signature, no other charge, no least value and no decision of the
owner changed.
**Revised:** 2026-12-28 — with the code of part P6a and its measurements. **The rule of §8 has one more part:** Go rounds the size of a block
up, so the live memory can be above the charge, by at most a quarter of it. No charge changed, and Assumption 42 says why. The measured
numbers are in *To measure*, and §8 and Assumptions 5, 30 and 41 follow them. §13 no longer says that `tree.Each` does not fit. Test 13 of §14
has the limits as built: two for the rounding, one for `Check` of the inode file, and one for points that fail one after the other. *Status*,
§10 and §16 say which code exists. §13 and Assumption 36 now say that the clock of a call is read in each run of `step`, and not before
`Look` or `Apply`. Assumption 10 says what the code has shown. §8 and test 13 say that one collection can count a list that is dead already.
No signature, no value and no decision of the owner changed.
**Revised:** 2026-12-28 — with the owner's measurements and the contract of part P6b. *To measure* has the times of the swap and of a small
point, and the rates of uploads and fetches at once. A small point is faster than the simulation of §7 said, so §2, §7, §15 and
*Consequences* have new numbers, and say which of them are derived. 32 uploads at once stay (Assumption 43). §13 has a list of what is
settled for P6b: the upload, the swap, the end of a doubt, the end of a point, the giving back, and what each error means. **One rule
changed:** when a doubt ends, the mount compares the root and the counter of `change`, and not the root alone (§5). **One case is new:** a
`Store` that refuses the block itself halts the mount (§5, §15). §8 says where the copies of an upload count. §10 has exemption E29. Tests 8,
9 and 13 of §14 and the stages in §16 follow, and Assumptions 43 to 49 are new. No signature of §15, no value and no decision of the owner
changed.
**Revised:** 2026-12-28 — with the code of part P6b. The code follows the contract of §13 without a change. *Status*, §10 and §16 say which
code exists. §11 has another reason why the rows of `trace.tsv` come in one pass, since `Swap` and `Settle` have code now. Test 9 of §14 has
two more cases: a doubt that the real `Settle` cannot end, and the `ctx` that reaches each method of the `Store`. *To measure* has the
memory of an upload, and Assumption 10 says what the code has shown. §7 corrects two derived times, and Assumption 5 says that the rate of 32
uploads was measured. No signature, no value, no rule and no decision of the owner changed.
**Revised:** 2026-12-28 — with the contract of part P6c, the last part of `internal/point`. §13 has a list of what is settled: the goroutines,
the locks, what starts a point, the timers, what follows a try, the pauses, the waits and their errors, the end of a mount, a panic, `Stop`,
`Space` and the log. **Two rules changed** (§6). A clean stop tries its last point again within the 60 s, as the owner decided on that day (O7).
And `StopPrefetch` comes after the 10 s for the running calls, so ADR 0063 §12 changed too. §2 says what the point lock is. §10 has exemption
E30, and says that a set also counts as not known to be stored after an end in `Swapping`. §16 has the stages of P6c. **One value changed:** the
limit for the time of all tests of the package went from about 90 s to about 150 s, since the tests of P6b took 116.7 s in CI (§14, test 13).
Tests 10 and 11 say how their clocks move. Assumptions 50 to 61 are new. No signature of §13 or §15 and no earlier decision of the owner
changed.
**Revised:** 2026-12-28 — with the code of part P6c and the trace pass. **One rule is new** (§9, §13): a clean stop also cuts off the `Settle` of
an idle doubt, if no set has a change. Before, a `Stop` could wait up to its whole 60 s for a store that hangs, although nothing was left to
store. Assumption 62 is new, and test 9 of §14 has the case. §10 says all that E30 covers. §11 says that `docs/tla/trace.tsv` has the rows of
both modules. *Status*, §10 and §13 say which code exists. No signature and no decision of the owner changed.
**Clarified:** 2026-12-28 — after the final review of part P6c. The comments that §13 and §15 pin for `internal/point` now have the duties and
the errors of the caller, which only the text had. §10 says that E30 has two values that are written one time. §13 says why a `Stop` stays
blocked after a panic in `end` or `letGo`. No rule and no signature changed.
**Clarified:** 2026-12-28 — with the tests of part P6c. *Status*, §16 and Assumption 10 say that they are written, and §14 says where four cases
of test 13 are, and what of them comes with part P7. §8 now says what a buffer is charged after a cut, as §13 and the code had it. No rule, no
signature and no test changed.
**Revised:** 2026-12-28 — for the first half of ADR 0069. The owner decided O9: a read waits too while the store is away. Assumption 2 and the
table of duties follow. The text of §12 is in `internal/vfs` now. §13 has two more views, the totals for `FSSTAT`, and `StatusOf` and `Fault` of
`internal/point`, which part P7b of ADR 0069 brought. A read may call `Avoid`. No signature that existed changed. §9 says how long the parts of a
change outside its clock can take.
**Revised:** 2026-12-29 — cross-reference only: §9 says that ADR 0077 removes the one exception to the longest answer. Nothing else changed.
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
measured on that day: a conditional `PUT`, any request beside others, and any local disk. The first two were measured on 2026-12-28 (*To
measure*).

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
the changed chunks by slot, the size, and `Keep`, the lowest size since the set began. The size at the beginning of the set counts too,
so `Keep` is never above the size in the root that the point starts from. `Splice` refuses a higher one (§13). A changed chunk always has
the length of its slot in the file, min(slot, size − offset), with its zeros in the buffer. `Splice` takes no other, and the last step
made it so (§3).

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
live set and changes the copy. This replaced the "deferred" that `docs/DESIGN.md` §5 had until 2026-12-27.

**A buffer that was ever sealed is never written again**, also after a failed point has given it back. A write to its chunk makes a
copy, and so does growth of the chunk. A cut only gives the chunk a shorter length. So a view that refers to it stays right. A write
can see at its last look whether the look-up still gives the buffer and the length that it copied (§3). The call keeps a reference to
that buffer until its last look, since else the same memory could be another chunk by then.

### 2. The locks

| Lock, in the order in which they are taken | Held for | Held during a fetch |
|---|---|---|
| The point lock | One point, `Settle` or `Refresh`. It orders them | yes |
| The move lock | The looks and the change of a step that moves a directory to another parent, with the walk upward | never |
| The gate, shared | One view, or the first look of a step (§3) | never |
| The gate, exclusive | The last look and the change of a step. The seal, the end of a point, the giving back. Each part of letting go of blocks (§3) | never |

**A call holds none of them while it waits** for room, for the store or for a point.

**The point lock is no mutex.** One goroutine starts every point, `Settle` and `Refresh`, and never two at a time (§13).

**A call takes its permit first, then its room, then the move lock, and then the gate.** So it can have room while it waits for the move
lock. That wait ends, since whoever has the lock waits for no room, no store and no point. If a move has to wait for one of these after
all, also for a fetch, it gives the move lock back before the wait. After the wait it takes the lock again, and starts again at its first
look (§3). So two moves never wait for each other. Another move can come in between, and §3 says how the next look finds that.

**Steps go one at a time.** No other step comes between the last look of a step and its change. So of two `CREATE`s of one name, the
second finds it. Of two `REMOVE`s that together make a range fit in one block, the second sees the first, and gets the third block.
All steps share the inode file, so a lock for each directory or file would not be enough. A hold copies the 1 MiB of one `WRITE`, and
the bytes of a buffer that was never sealed when that must grow, less than one chunk. After a cut, growth can also make up to one chunk
of zeros in it. Every other copy of a chunk is made before the hold, from a buffer that was sealed or from an old chunk. With 64
`WRITE`s of 1 MiB at once, the last waits about 7 ms, at 10 GB/s from memory, and longer if buffers grow. That is derived. A point with one
upload took 42 ms at the median, and larger ones take longer (*To measure*).

**The seal** makes the live set the sealed set, puts an empty set in its place, notes the counter of `change`, and gives the set
the next number. It copies no data. So a point has each step whole or not at all, a truncate with its size included (ADR 0012).

### 3. A step first gets every old block that its point will need

**The rule.** Before a call changes anything, the live set holds every old block that the point needs for that change. If one
cannot be had, the call fails and has changed nothing. It gets `vfs.ErrIO` for a lost block, and `vfs.ErrJukebox` after a store
failure. So a damaged place refuses the changes that need it, and nothing else, with one exception. In a directory whose nodes contradict
each other, `Missing` can also refuse a change beside the false node that `Splice` alone could make (§13, Assumption 24). A point never
has to leave a change out.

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
  block with what its parent says of it. So the call that would make `Splice` fail gets the error, and not the point. By the exception
  above, a call can also get it whose change would only make the kept sums wrong. The error is `vfs.ErrIO` for a block that does not
  match, is malformed or breaks the layout, and `vfs.ErrNoSpc` for a tree that would be too deep. That needs no rule with a number of
  names.
- **A creation is not refused for a lost block of the inode file.** The placer forgets that block, and the creation takes another
  number. If the way to the end of the file is lost, it calls `NoGrowth`. It gets `vfs.ErrIO` only when the known blocks are full.
- **An entry whose record is free** is damage that a call can meet. Its number is kept from the placer while the mount runs (ADR
  0066 §14). The list has at most 65,536 numbers. When it is full, no freed number is used again until a restart.

**How a step does it:**

1. **The first look.** In one shared hold of the gate, it looks up what it changes, asks its policy, and computes which old blocks are
   not held. It leaves the gate, fetches them, and looks again until none is missing, up to the end of §9. At most 8 first looks work at
   once (§8). A place among the 8 is held only while `Missing` computes, and never during a fetch or a wait for room, a permit or the
   store. It is taken before the gate and never under it, since two calls could else wait for each other.

   **A look takes nothing without room.** It computes first what the step needs, and compares that with the room of the call in the same
   hold. Only if the room is enough does the call keep a sealed buffer, make a new one, or fetch.
2. **The last look.** In one exclusive hold, it does the same again. It goes back to 1 if a block is missing now, if a chunk must be
   copied now that it did not copy, or if the look-up no longer gives the chunk that it copied, with the same length.

   **If a first look or the last look needs more room** than the call has, the call leaves the gate. It lets go of every old block that
   an earlier look fetched, and of every chunk that one copied or completed. A move gives the move lock back (§2), and keeps its place in
   the walk upward. Then the call gives its room back, asks for the larger amount, and starts again at 1 when it has that (§8). This ends,
   since each time it asks for more, and the need of one call is bounded (§8).
3. **The change**, in the same hold. The live set then holds all blocks that the change needs, also those that the sealed set holds
   already.

**The cost of a step does not grow with the number of changes.** The sets keep the sums of their changes by range, in an ordered
structure. So `Missing` can ask for the sums of any range, and gets them without a look at each change (§13). A range means the same on
each stored root. So nothing is counted again at a seal, at a giving back or at the end of a point.

**The walk upward of a move holds no block for the last look.** A move of a directory to another parent reads the record of each
ancestor of its target (ADR 0065 §9), and there can be any number of them. So the call keeps only its place in the walk, which has a
fixed size, and the *number of moves*. That number grows by one with each step that gives a directory another parent, in the hold of
that step.

- **A first look goes on with the walk** from the ancestor that it has reached. If a block is missing, the call fetches it as any other.
- **The call holds the way to one ancestor at most:** the nodes of the inode file down to its record, and the block. A look fetches
  nothing, so it needs all of them at once. The call lets go of them only when the walk goes on to the next ancestor, or ends. What the
  next way needs too, it keeps. A block that the stored root no longer names goes at the next look. §8 has the bound.
- **If the number of moves has changed** since the walk began, the walk begins again at the target. A first look and the last look both
  compare it.
- **The last look reads no ancestor.** It looks up the target with the generation of its handle, and compares the number. If the number
  has changed, the step goes back to 1. `internal/change` compares the generation of the target too, with the one that it had when the walk
  began. If it is another one, the walk begins again.
- **Why that is enough.** The target is still the same directory. A directory that holds a name cannot be removed, and each directory has a
  name in its parent (§13). So each directory above the target is still there too. Only a move changes a parent, and the number shows every
  move. So the chain is the one that was walked.
- **So two moves can never make a loop**, although a move gives the move lock back while it waits. The comparison and the change are in
  one hold of the gate. The move lock only keeps other moves from overtaking one that has all its blocks. Under that lock, no other move
  comes between a first look that misses nothing and the last look. So there a first look finds the new number. The last look compares it
  too, so that `internal/change` is right without the lock.
- **A step cannot move a directory without this check.** `internal/change` refuses a new parent for which the same run did not ask, or for
  which the answer was that it lies below the directory (§13).
- **What a changed chain leads to:** a new walk, mostly over blocks that are in the cache by then. If the directory that moves is now
  above the target, the call gets `vfs.ErrInval`. Each new walk means that another move has succeeded. If that goes on, the call ends at
  its 30 s with `vfs.ErrJukebox`, and has changed nothing (§9).

**Why the blocks are enough.** A step is judged against the stored root with all changes of both sets and with itself.

- **Several removals together.** A range that fits at the seal began to fit at one of the steps, and that step held its blocks.
  Additions and data never make a range fit.
- **The seal** takes all steps up to one moment. So the argument holds for the sealed set alone.
- **After a failed point** the stored root is the same, and the two sets become one, with the blocks of both.
- **After a stored point** the live set stands on a new root. A block that it needs there was made by the point, or is an old one. An
  old one that would be joined was needed on the old root too. An old one that is only now on the way to a change has a longer range,
  and the set that made it longer holds it. So the end of a point first keeps the blocks of both sets and the new blocks, but for data
  chunks.
- **Letting go.** After that, strata lets go of what the live set does not need on the new root, in small parts. Each part is judged in one
  exclusive hold, and the hold of the last part drops what nothing needs. A step between two parts marks what it needs. A step that had
  counted on a dropped block finds it missing at its last look. If a seal comes first, the rest is judged against the sealed set, which
  then has it. All parts are done before any call gets new room, and before the next seal (§4, §8). `internal/change` is right without
  that order too, and only the charge is then late (§13). Without the letting go, the held blocks would grow without a bound.
- **After a seal, that judging counts the changes of the sealed set alone**, and not those of the live set. Take a `REMOVE` that empties a
  half and is sealed, and a `CREATE` in that half during the point. With both sets, no range has grown, so the block beside the half seems
  not needed. But the new root has the removal alone. There the range has grown, and the point after it needs that block for the `CREATE`.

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
   the held blocks and the new blocks, but for data chunks (§3), and numbers that are free in every view go back to the placer (ADR 0065
   §7). Then the calls that waited are answered. After that, strata lets go of what the live set does not need (§3). From just before this
   step until the letting go has ended, no call gets room, and no seal comes (§8).

Steps 2 to 5 hold no lock that a call of a client needs, and steps 2 and 3 fetch nothing. Nothing is uploaded before step 4, file
data included. So the trees in the bucket change at one moment, and an unfinished point leaves only blocks that nothing names.

**The point makes no copy of a changed chunk.** Its buffer has the exact length since the step (§1), so `Splice` and `Store` take it as
it is. What the block layer copies for itself is in its own bounds (§8).

### 5. What can still fail

| What fails | What happens |
|---|---|
| A `Store` fails, or `Swap` gives `ErrNotStored` | The point ends. No new `Store` starts. Its changes stay, and it is tried again |
| A `Store` gives `block.ErrInvalid` or `block.ErrChanged` | The mount becomes `Halted`. The block itself is wrong, or its bytes changed after it got its name. Both are faults of strata, and nothing wrong was stored |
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

**When a doubt ends**, the mount compares both values of `Store.Durable`, the root and the counter of `change`, with those of the point in
doubt. If both are equal, the point is stored, and step 6 follows. If not, the set goes back as above. After an `Earlier`, `fsinfo` has an
older attempt of this mount. The next point still starts from the stored root and has every change since, so nothing of the old attempt is
lost.

**The root alone does not prove it.** Changes that undo each other can lead back to an old root. In one process, equal counters mean the same
steps, since each step that changes something raises the counter by one. An older attempt can have both values too, if no step came after it.
It then has every change of the point in doubt, so to call the point stored is right.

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
- **A clean stop** keeps the order of ADR 0033: no new call, up to 10 s to answer the running ones, then up to 60 s for the last point.
  Points go on during the 10 s. If the last point fails, it is tried again until the 60 s are over, as the owner decided (O7). In `Doubt`,
  `Settle` runs within them. `StopPrefetch` comes after the 10 s, before the last point, and `Close` of the block layer at the end. If changes
  are left then, strata exits with an error, which says how many are lost and how many are not known to be stored (§13). The release that
  brings the write cache will also save them on the local disk (ADR 0074, O8).

### 7. Group commit

**A point starts** at once if a call waits for a change or for room and no point runs. Else it starts at the end of the running
point, if such a call waits. Else it starts `--commit-interval` after the last seal, if there are changes. The default stays 5 s.

There is no delay to gather more calls. Those that arrive during a point share the next one, so *k* stable writers need one more point
and not *k*. While points succeed, a call waits for at most two: the rest of the running one, and its own.

**What a call waits for.** A call that made a change waits for the set that has it. `COMMIT` waits for the live set, or for the
sealed one if the live set is empty. If both are empty, it returns at once. A call that succeeds because of a change of another call
waits as `COMMIT` does. Examples are a `CREATE` that finds a name that is not stored yet, and an `EXCLUSIVE` one that is sent again.

**A small point** needs one round of uploads and one swap. The owner measured it on 2026-12-28 (*To measure*). The means are estimates, from
straight lines between the percentiles (Assumption 48):

| A small point | Median | p90 | p99 | Mean, estimated |
|---|---|---|---|---|
| One upload of 64 KiB, then the swap | 41.5 ms | 71.5 ms | 107.9 ms | About 47 ms |
| Seven uploads of 64 KiB at once, then the swap | 75.2 ms | 124.1 ms | 183.5 ms | About 83 ms |

Before that, a simulation had given 59 and 105 ms for one upload, and 92 and 142 ms for seven, at the median and at p90. So the store is
faster than that at the median and at p90.

**What work costs.** The counts are derived. The times follow from the means above and from the measured rates, so they are derived too, and
hold for this one store. "Small" is a filesystem that begins with a hundred files. The *envelope* has 10^8.

| Work | Points | Uploads and swaps | Time | Metadata that stays behind |
|---|---|---|---|---|
| 1,000 small files with `CREATE`, `WRITE`, `COMMIT`, one call at a time | 2,000 | 8,500 small, 10,000 to 14,000 at the envelope | 2 to 2.5 min | 195 MiB small, 350 to 550 MiB at the envelope |
| The same with `--async-namespace` | 1,000 | 5,700 small, 6,000 to 10,000 | 70 to 95 s | 130 MiB small, 200 to 400 MiB |
| The same without the flag, 64 calls at once and in step, small directory | 32 | 1,100 to 1,300 | 2 to 5 s, and at least 1.6 s | 2 to 13 MiB |
| 10 GiB in a row, chunks of 1 MiB | About 85 | 10,700 | 29 to 35 s, or 90 s on a link of 1 Gbit/s | 20 MiB, and at most about 85 MiB of chunks that a point caught half full |

- **The least 1.6 s** are about 1,070 to 1,270 uploads at the measured 1,121 per second, and 32 swaps of about 19 ms: together 1.56 to
  1.74 s. The rest is the slowest upload of each point.
- **The 29 to 35 s** are 10 GiB at the measured 374 MiB/s, which is 27.4 s, and 85 swaps and slowest uploads. The 90 s follow from the link
  alone.

The rows count no `SETATTR`. Each one adds about 47 to 65 ms for a client that sends one call at a time, with one to four uploads. **Such a
client gets about 12 to 21 stable calls per second.** That is derived from the means for seven uploads and for one. No group commit can help
it. §15 says what can.

**32 uploads at once stay.** With blocks of 1 MiB they gave 374 MiB/s, which is three times a link of 1 Gbit/s. 64 at once gave 25% more,
and 128 at once 71% more. Assumption 43 has the reasons and the price.

**A point with many small blocks** gains more from a larger number: 64 at once gave 80% more for blocks of 64 KiB. It is worth nothing now,
since such a point is short already. A new block of 64 KiB is charged 65 KiB, so a full set of 128 MiB has at most about 2,000 of them.
At 1,121 per second they take 1.8 s, and 1.0 s with 64 at once. Both are far below the 12 s of §8, so *B* gets as large either way (derived).
Bodies of a few KiB were not measured at once. A set full of them can keep *B* small, since *B* follows the bytes that were sent (§8).

### 8. The bounds

**A set is as large as about 12 s of upload.** Else a slow link would need minutes for one point, and calls would get errors
although everything works. The limit *B* of one set follows each stored point that sent *n* bytes in the time *t* of its uploads and
its swap. *n* counts bodies as they were sent, and no block that was skipped:

- If *t* is above 12 s, *B* becomes *n* × 12 s ÷ *t*.
- Else, if *n* × 12 s ÷ *t* is at least 2 × *B*, then *B* doubles.

*B* limits the charge, which counts bytes before compression. So a set is right also if its data does not compress, and a set of text
is sooner sent. *B* is never above half of `--max-dirty`.

**The least *B* is two chunks and 3 MiB, and not below 5 MiB.** *B* starts there. Every call fits in it, so each seal makes room for
one. With the charge below, the largest calls need this at most (derived). A full block is 64 KiB, and has 1 KiB for its bookkeeping. So
26 full blocks are 26 × 65 KiB = 1,690 KiB, which is 1.65 MiB. *How the blocks are counted*, below, has each number:

| The call | What it is charged | Sum |
|---|---|---|
| `WRITE`, past the old end and over the border of two slots | The old last chunk and the first slot, both made whole, and up to 1 MiB in the second slot. 26 full blocks are 1.65 MiB: 11 old and 7 new nodes of the file, and 4 old and 4 new blocks of the inode file. New entries and spare capacity are 0.3 MiB | 2 chunks and 2.95 MiB |
| `RENAME` from one directory into another, onto a name | Of each directory, 1 old leaf and 2 full old nodes with their decoded forms, a small top node, and the new ones: 3.0 MiB for both. For four records, 26 full blocks of the inode file: 1.65 MiB. If the replaced record leaves a block of zeros, its neighbours: 0.2 MiB | 4.9 MiB |
| `CREATE` that splits a leaf and nodes, and makes the inode file longer | One directory as above, and 18 full blocks of the inode file | 2.7 MiB |
| `REMOVE` that joins | As `CREATE`, with 14 blocks. What joins fits in one block at each level, so old blocks are no more than one full one for each. If the removed record leaves a block of zeros, its neighbours: 0.2 MiB | 2.6 MiB |

The parts of a split share their entries, so they add little. A directory has a small top node if its names are spread evenly: 2^32 names
make at most about 90 children there. Whoever knows the hash key can choose names that need more. Such a call still gets room, by the
rule for a call that needs more than *B*.

**How the blocks are counted.** A file and the inode file have at most three levels of nodes, 0 to 2, and one top node. A directory has
at most one leaf and nodes of the levels 1 to 3 on one way:

| What | Old blocks | New blocks |
|---|---|---|
| Nodes of the file, for a `WRITE` in three slots: the old last one, the first and the second | The top node, and 3 nodes at each of the levels 1 and 0: 7. For two of the slots that become zeros, neighbours that together fill one node at each of the two levels: 4 | The top node and 3 at each level: 7 |
| Inode file, one record | The top node, one node at each of the levels 1 and 0, and the block: 4 | 4 |
| Inode file, two records | The top node, 2 at each level, and 2 blocks: 7 | 7 |
| Inode file, two records of which one makes it longer | The same 7, and the way to the old end: 2 nodes | The same 7, and 2 nodes |
| Inode file, four records | The top node, 4 at each level, and 4 blocks: 13 | 13 |
| Inode file, a freed record whose block becomes all zeros | Beside the rows above, neighbours that together fill one node at each of the levels 1 and 0: 2 | No more |
| One directory | A leaf with the most entries that it can have, 3,448, at 2 × 64 + 162 + 1 = 291 KiB, and two full nodes at 8 × 64 + 1 = 513 KiB each: 1,317 KiB | A leaf and two nodes at 65 KiB each: 195 KiB |

- So a `WRITE` has 11 + 7 + 4 + 4 = 26 blocks, `RENAME` 13 + 13 = 26, `CREATE` 9 + 9 = 18, and `REMOVE` 7 + 7 = 14. The neighbours in
  the inode file come on top for `RENAME` and `REMOVE`.
- One directory is 1,512 KiB, which is 1.5 MiB. Two are 3,024 KiB, and 3,114 KiB with their small top nodes. Both are 3.0 MiB.
- **A place can have many neighbours, but together they fill at most one node at each level.** What joins fits in one block. `Missing`
  judges that by the entries of the parents (§13). There a node without a chunk of zeros counts in full, unless it has only one entry. One
  that has such a chunk from an earlier step is held since that step, with all that could join it. So in a file each doubling of a range
  adds at most one new neighbour. There are at most 21 at level 0 and 11 at level 1 (ADR 0064 §2). Each costs 1 KiB beside its entries, so
  one place needs about 35 KiB more than two full nodes.
- **So `WRITE`s of zeros fit in the 26 blocks.** The slots of one `WRITE` lie side by side, so they are in at most two nodes of a level.
  Over data it has 5 old nodes on the ways, 4 full neighbours, 5 new nodes and 8 blocks of the inode file: 22. Past the old end it has
  at most 20, since only the old last slot can have neighbours. So at least 4 blocks, 260 KiB, are left for the 70 KiB of small neighbours.
- **A cut has one place:** 3 old nodes, 2 full neighbours, 3 new nodes and 8 blocks of the inode file. That is 16.
- **`RENAME` is the tightest.** It needs about 4,992 KiB of the 5,120 KiB of the least *B*: 3,114 for the directories, 1,690 for the inode
  file, 165 for the neighbours there, and about 22 for the names, the records and a split at each of the three levels. The largest charge
  that `TestLargestCallsWithFullNodes` in `internal/change` logs is that of such a `RENAME`. It was 4,827,964 bytes with 1 KiB for a record.
  With 1.5 KiB for each of its four records it is 4,830,012 bytes, about 4,717 KiB (derived).
- **False entries change nothing here.** The need follows from what the entries say, and `Missing` refuses two neighbours that should be
  one. If a fetched block is longer than its entry says, the call ends with an error at its next look.
- **The walk upward of a move holds at most 195 KiB more**, and only before its change (§3). The way to one ancestor has the top node, at
  most one node at each of the levels 1 and 0, and the block. The top node is on the way to each changed record too, so it is counted
  there. The other three are 3 × 65 KiB, for any depth that the inode file can have. At 10^8 inodes the top node is of level 1, and two
  blocks are left, 130 KiB.
- **The room for new blocks covers that**, since they do not exist before the change. But a new node can be shorter than an old one on
  another way. So while a walk has not ended, the charge has at least 195 KiB for new blocks. The same holds after the end of the walk, in a
  look in which `IsBelow` lacks the record of one of its two directories, as after a `Drop`. The least *B* stays: the largest `RENAME`
  has 1,235 KiB of new blocks, 845 in the inode file and 390 in the directories. A move with less than 195 KiB of them needs at most
  about 4,992 − 1,235 + 195 = 3,952 KiB.
- **In a directory** the neighbours are also at most one full block at a level. There can be many of them, up to 56, only if names were
  chosen for it or if nodes are false (§13). Such a call can need more than *B*, as above. It waits until both sets are empty, which
  takes at most two points if the store answers. Nobody passes it in the line (§13). Its wait ends after 30 s at most, with
  `vfs.ErrJukebox` (§9).

**A call gets room** if the live set stays within *B*, and both sets together within 2 × *B*. A call that needs more than *B* gets it
when both sets are empty and no other call has room. The price is on slow links: memory takes a smaller burst there. The write cache of
ADR 0074 is the answer for bursts.

**Only room lets the charge grow.** The end of a point does not raise it: when the letting go has ended, the live set is charged at most
what both sets were charged before (§13). A giving back adds at most one node of the inode file, 65 KiB. So the set that comes back after
a failed point is charged at most 2 × the *B* of the last moment at which a call got room, and that node, however many tries fail. *B* can
have fallen since. Then no call gets room until the sets are smaller.

| The upload rate | *B*, with the default `--max-dirty`, chunks of 1 MiB, and data that does not compress (derived) | A full point |
|---|---|---|
| 1 Gbit/s | 128 MiB, after five full points | 1 s |
| 100 Mbit/s | 80 MiB | 7 s |
| 10 Mbit/s | 10 MiB | 8 s |
| 1 Mbit/s | 5 MiB, the least | 42 s |

**`--max-dirty`**, 256 MiB by default, stays the limit for the charge of both sets together. *What can pass the limit*, below, has the few
exceptions. **The rule has two parts:**

- **What changes ask of Go** is at most the charge, what the first three rows of the second table say of running steps, and a constant.
  Nothing that grows with the number of changes is left out, but for directories that share a block, as that text says.
- **What Go takes for it can be more**, since Go rounds sizes up. So the live memory can be higher, by at most a quarter of the charge and of
  those three rows. *What Go rounds up*, below, says when.

This is all that a change, a set and a point keep, from the step to the end of the point:

| What | When it is there | Its charge |
|---|---|---|
| The buffer of a changed chunk | From the step until the point is stored | Its capacity: 1 KiB, doubled until the whole length of the chunk fits (§1), and at most one chunk. A cut makes the chunk shorter and not the buffer, so each set that has the buffer is still charged its whole capacity |
| The rest of a changed chunk: its place in the set, in the lists of `Splice` and `Check`, and in the list of uploads | The same | 1 KiB. Derived: about 860 bytes |
| A changed name: the old and the new entry, and their places in the set and in the lists | The same | 1 KiB and the bytes of both names. Derived: about 700 bytes without the names |
| A changed record: attributes, new root, and the 264 bytes for `Edit` | The same | 1.5 KiB. Derived: at most about 1,350 bytes before `Edit`, and about 880 after |
| An old block of a file or of the inode file | While a set holds it | Its length and 1 KiB |
| An old leaf of a directory | The same. `Splice` also keeps one copy of its text and 40 bytes for each entry until it ends | 2 times its length, 48 bytes for each entry, and 1 KiB. That is at most 4.6 times its length |
| An old node of a directory | The same. `Splice` also keeps about 324 bytes for each child of 52, 6.2 times the length | 8 times its length, and 1 KiB |
| A new node, a new leaf, and a block of the inode file with a changed record, for which `Edit` makes 64 KiB | Built by the point, but charged from the step | Its length and 1 KiB |
| A split that the names of a set add to a directory | From the step until the point is stored. The next set can need one old block more for it | 3 KiB for each. The splits that the names undo go off, but the sum of a directory is never below 0 |

| What is outside the charge | Its bound |
|---|---|
| The old chunk that a step completes | A step lets go of it as soon as its bytes are copied. The call reserves at least its size before it fetches it, and until the step ends. So such chunks take at most what running steps have reserved, which is at most *B* |
| The buffer that a step copied, if it was sealed (§1) | The call refers to it until its last look. The point can end before that, and then no set is charged for it. For one slot a call has either such a buffer or an old chunk, and it lets go of the first before it copies again. The call reserves at least the capacity of the buffer until the step ends, and a look keeps the buffer only if that room is there already (§3). Until then a set has the buffer, since the look compares in its hold of the gate. So these buffers and the old chunks of the row above together take at most what running steps have reserved |
| The way to one ancestor below the top node, while a move walks upward (§3) | 195 KiB for each running move, until its walk ends. The call has reserved at least that for its new blocks, which do not exist yet. So this too is within what running steps have reserved |
| The lists of 8 `Splice` and `Check` calls that do not grow with the changes | 26 MiB. One file: 21 lists wait, each of 1,638 entries of 72 bytes, which are 2.4 MiB. About 7 more lists are in work, 0.8 MiB. One directory needs less, about 1.2 MiB |
| What `Missing` decodes | 8 MiB. At most 8 first looks work at once, and a last look is alone. Each decodes about 1 MiB: a leaf and two full nodes. `Missing` keeps nothing after it returns |
| The copies for encryption, compression and upload: for each running `Store`, one copy of the plaintext and one body | 64 MiB with chunks of up to 1 MiB, or 138 MiB with deflate. With larger chunks up to 256 MiB (ADR 0063, ADR 0073). At most 32 run at once, and a block that waits has no copy (§13) |
| A buffer that grows, while it is copied | One chunk, since that is in an exclusive hold |
| The placer, and the list of 65,536 numbers of §3 | About 7 MiB, rounded up. The placer was measured at its limits: at most 2.4 MB with Go 1.27.4 (ADR 0065, Assumption 7). The list is at most 4 MiB: 64 bytes for each number, an estimate for a map that has just grown |

**The constant** is the sum of the last five rows: about 110 MiB with chunks of up to 1 MiB, 180 MiB with deflate, and 330 MiB with chunks
of 32 MiB (derived). The cache and the fetches have their own bounds (ADR 0063). A running call keeps its record, and a `READ` the
buffers of its view. Those grow with the running calls and not with the changes. **All this is live memory.** Go collects only when the
heap is about twice as large, by default. So the process can take about twice the sum. A collection can also count a list that is dead
already, such as the records of the point before, 416 bytes for each. A later collection frees it, so that does not add up over the points.

**What Go rounds up.** Go gives memory of more than 32 KiB in whole pages of 8 KiB, and smaller memory in fixed sizes. The charge counts the
length that was asked for:

- **The bound.** 32,769 bytes take 40,960, which is a quarter more. For every larger piece the part that is lost is smaller. A piece above
  1 KiB and up to 32 KiB takes at most a fifth more. Smaller pieces are in the flat charges, which stayed above the measured memory.
- **Where nothing is lost:** a full node, a block of the inode file, and a chunk whose size is a multiple of 8 KiB, as the default is.
- **Where the most is lost:** in leaves and nodes a little above 32 KiB. A full leaf that splits gives two such leaves. A chunk size
  above 32 KiB that is no multiple of 8 KiB loses too.
- **What was measured.** Two cases were above the charge, both with names scattered over a large directory:
  - **Full leaves:** 4.7% after `End`, until the letting go. At every other moment the live memory was below the charge.
  - **Leaves a little above 32 KiB**, the worst case that is known: at most 16.7% in `build`, and 21.5% after `End`. After the steps and after
    the letting go it was not above the charge.
- **What a user counts with:** `--max-dirty`, at most a quarter of it, and the constant. With the default, the quarter is 64 MiB. Assumption 42
  says why the charge stays as it is.

The figures of the tables come from reading `internal/tree`, `internal/dir` and `internal/inode`, and from the types of §13. Test 13 has
measured what grows with the changes, on one machine (*To measure*). The constant is still derived, and one case with many `WRITE`s at once
stayed below it. **The three flat charges, counted from the types** on a machine of 64 bits:

- **A name:** a `dir.Change` is 88 bytes. A structure that is ordered by cookie has at most two nodes for each change. Each is 128 bytes:
  a range, two children, the sums, and the split ranges (§13). So the set needs 344. `Splice` and `Check` keep the change in their
  lists, up to three times, and the new entry of 40 bytes twice. Together about 700.
- **A chunk:** about 760 for the lists of `Splice`, `Check` and the uploads. The count of zeros by range adds two nodes of 48 bytes.
- **A record:** an `inode.Record` is 400 bytes, and the set keeps a whole one. With its other fields that takes 480, and its place in the
  set at most about 40 more. The point makes a `SealedRecord` of 416 bytes, 56 bytes of room in the list of files, and the 264 bytes for
  `Edit`. Together at most about 1,255.
  - **A truncate to 0 and a new empty file** need 96 bytes more, for a changed file without a chunk. So a record needs at most about 1,350,
    and 1 KiB was too little.
  - **After `Edit` starts** there is also the new block, which is charged for itself. The point drops the `SealedRecord`s and the list of
    files before that (§13). Then at most about 880 are left.
  - **The margin.** The new block does not exist before `Edit`, and its charge is at least 260 bytes for each of its 256 records. So about
    1,796 bytes are there for the 1,350. If the point kept its lists, about 1,610 would be needed with the new block, which still fits.
  - **Measured**, without the old and the new blocks of the inode file, of 256 bytes each for a record: at most about 1,370 bytes before
    `Edit`, and about 610 after.

- **A block that both sets hold is charged one time.** A block that a point hands over is charged its length and 1 KiB. What `Splice` needs
  for a directory block beside that comes back when the live set is found to need the block (§3, *Letting go*). The live set can then be
  above *B*, but the sum is not above that of both sets before. No call gets room before the letting go has ended.
- **The chunk of a file of 1 KiB is charged 2 KiB**, and not 1 MiB as today. But 4 KiB in a slot that is not the last one are charged a
  whole chunk, also in a hole. Growth charges the old last chunk its new length. So a `SETATTR` that makes a file longer is charged at
  most one chunk for its data.
- **A buffer that a step copied can be larger than the new one.** After a cut, a sealed chunk has a shorter length but the same buffer (§1).
  So for each slot that it copies, a call reserves the larger of two capacities: that of the new buffer, and that of the one it copied. The
  step then charges only the new one. No call copies more than two slots, and a buffer has at most one chunk. The table of the largest
  calls has two whole chunks for a `WRITE` beside its 1 MiB, so no sum there and no least *B* changes (derived).
- **Nodes can be more than data.** 65,536 chunks of 4 KiB, each under a full node of its own, are 256 MiB of data but need 8 GiB of
  nodes, old and new. The parts of a split share their entries (ADR 0064 §2), so a split is charged them one time.
- **An empty file in a new directory** is charged at least 2.8 KiB: its name, its record, and its part of a leaf and of a block of the
  inode file. So a set of 128 MiB has at most about 47,000 of them, and then `--async-namespace` waits for room too.
- **Scattered names in a large directory** need a leaf each. With full leaves of names of 20 bytes that is about 275 KiB, so a set of
  128 MiB has about 470 such names (derived).
- **What can pass the limit** is this alone:
  - After a giving back, one node of the inode file, 65 KiB.
  - A single call that needs more than *B*. It gets room alone, when both sets are empty.
  - The charge after a judgement of `LetGo` that failed, which is a fault of strata (§13). The charge is then too high on purpose, and
    the memory is not.
  - In a plain bucket that somebody changed, the memory, and after the end of a point the charge too. The next line says how.
- **Directories that share a block are charged for it one time.** In a sound filesystem of v0.3 no two directories share one (§13). But
  whoever can write a plain bucket can make many directories with one root. A `CREATE` in each is then charged about 5 KiB, and makes up
  to 195 KiB of new blocks at the point. After the point, each directory has blocks of its own. If the live set has a change in each, it is
  then charged for all of them: about 400 MiB for 2,000 directories with one full leaf (derived). So the process can run out of memory. v0.3
  accepts that. Such a person can also delete the whole filesystem, and the end of the process undoes no change that a client was told is
  durable. In an encrypted filesystem nobody can do it without the key. Assumption 29 has the other way.

**Small random writes** cost a whole chunk each, in room and in upload, as today. A set of 128 MiB holds about 127 writes of 4 KiB to
different chunks of 1 MiB in a file of 1 GiB, so 0.5 MiB of what the program wrote. In a file of some TiB it holds about 113, since
each then needs a node of its own. With chunks of 64 KiB the numbers are about 2,000 and 660 (derived). A filesystem for such work
needs small chunks, which are chosen when it is created.

| Rule | |
|---|---|
| Room comes first | A call reserves what its step needs by its first look, and that look takes nothing before the room is there (§3). If a later look needs more, for a join or since a seal came between, the call first lets go of every old block that it fetched and of every chunk that it copied or completed. Then it gives its room back and asks again for the larger amount. When it has that, it starts again at the first look. So two calls never wait for the room of each other, and a call that waits for room keeps no buffer that nothing counts |
| Order | Calls get room in the order in which they came, but bulk calls (below) come last. A removal and a truncate to 0 wait too |
| `--max-dirty` of 0 or less | Refused, with a hint. Today it means no limit, and an outage would fill the memory. This is `BREAKING` (O6). The least value is twice the least *B* |

**Calls that can change nothing**, such as `READ` and `LOOKUP`, never wait for a point or for room, but for `COMMIT`, which waits for a
point. They can wait for a fetch.

**A call that could change something can wait for room, also if it changes nothing in the end.** Examples are a `REMOVE` of a name that is
not there, and a `GUARDED` `CREATE` of one that is. Only the look-up tells that, and it needs room for the blocks that it fetches. If the
sets have all of them, and the `Call.Room` of the call is 0 (§13), the call gets its answer without room. Else it waits as a call that
succeeds does: before the bulk calls, and until a point has made room. After 30 s it gets `vfs.ErrJukebox` (§9), which is right, since it
changed nothing. To let such a call fetch without room would keep blocks that nothing counts, and their number would grow with the
calls. A caller can also look for the name in a view first, which needs no room. ADR 0069 §6 does that for the calls whose refusal rests on
one name.

**Waiting calls leave room on their connection.** `internal/sunrpc` runs at most 64 calls of one connection at once, and reads no
further call until one ends. So a connection has 48 *permits*, and one rule holds for every wait, for room, a fetch, the store, the
move lock or a point:

- **A call without a permit ends within 1 s.** It takes one before a step that it will wait for, and else when it has to wait longer.
  If none is free, it gets `vfs.ErrJukebox`, and has changed nothing.
- **Bulk calls have at most 32 of the 48.** They are `READ` and `WRITE` with `UNSTABLE`. So a `COMMIT` or a `MKDIR` gets a permit
  while hundreds of `WRITE`s wait for room.

So at least 16 places turn over each second, also while a store hangs under many reads. A `GETATTR` behind 300 queued calls then waits
about 19 s in the worst case (derived), and not minutes. That needs the rule in every call that fetches. ADR 0069 §4 applies it to
those that can change nothing. `internal/sunrpc` puts the permits of a connection into the `ctx` of its calls (§13).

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

**What comes before and after that clock is bounded too** (ADR 0069 §3, §6, §7). The clock begins with `Enter`, or with `Flush` for a `COMMIT`. A
look for the name or for the handle before it takes at most 30 s. Each optional set of attributes, before and after the call, takes at most 1 s.
So the longest answer to a change or to a `COMMIT` takes about 152 s, which is below the 180 s of that client (derived). A `CREATE` with a size
was the one exception, and ADR 0077 §1 removes it.

**The mount mode** is a machine: `Writable`, `ReadOnly`, `Diverged`, `Halted`, `Closed`. `Halted` is new. In `Diverged` and
`Halted`:

- No point starts again. The reason is logged once, and nothing at each interval. This settles #102.
- Calls that wait for a point get `vfs.ErrIO`, and so does every `COMMIT`.
- A change that is not made yet gets `vfs.ErrROFS`, also if its call was waiting. Today it is `vfs.ErrStale`, but a client then drops the
  object, which is still readable.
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

**A read that was cut off logs nothing**, since normal work must not log a warning. `internal/volume` tells it from a failure of the store
by the context (ADR 0067 §9). So the point cancels the context of that read, and gives it no deadline. A clean stop cuts off an idle read
in the same way, also on a read-only mount. If no set has a change, it cuts off the read that would end an idle doubt too (§13). That one
is no idle read, so `internal/volume` still logs that it decided nothing. Two functions log an idle read, and both follow this rule since
part P6c: `(*Volume).probe` for a writable mount, and `(*Volume).refreshReadOnly` for a read-only one. Test 54 of ADR 0067 §13 is for them.

### 10. State and policy

| Machine | States and edges |
|---|---|
| Mount mode | As V1 of `docs/vocabulary.md`, with `Writable` → `Halted` → `Closed` |
| Point phase | `Idle` → `Building` → `Storing` → `Swapping` → `Idle`. `Swapping` → `Doubt` → `Idle`. `Idle` → `Doubt` when a `Refresh` ends in doubt. `Building`, `Storing` and `Swapping` go to `Idle` when the point fails. Every state goes to `Stopped` when the mount becomes `Diverged` or `Halted`. `Idle` and `Doubt` go to `Stopped` on a clean stop. From `Swapping` and from `Doubt`, the sealed set counts as not known to be stored. From every other state no outcome of a swap is open, so the changes count as lost. §13 names the limit of that count |
| Store health | `Answering` → `Failing` when a point fails or is late, or `fsinfo` is in doubt. Back when a point is stored, or when a doubt ends with both sets empty |

**The three machines in Go.** All are in `internal/point`, as tables of `internal/fsm`. The bare names are in `docs/vocabulary.md` (V1,
V16, V17). A Go constant has the prefix and then the bare name, and `String()` gives the bare name:

| Machine | Types, and the prefix of the constants | Table, its name, and the field | File |
|---|---|---|---|
| Mount mode | `mountMode`, `mountEvent`; `mount` | `mountModes`, `"mode"`, `Points.mode` | `mode.go` |
| Point phase | `pointPhase`, `phaseEvent`; `phase` | `pointPhases`, `"phase"`, `Points.phase` | `phase.go` |
| Store health | `storeHealth`, `healthEvent`; `health` | `storeHealths`, `"health"`, `Points.health` | `health.go` |

| Machine | Event | Edges | When |
|---|---|---|---|
| Mount mode | `Diverge` | `Writable` → `Diverged` | An error that matches `volume.ErrDiverged` |
| | `Fault` | `Writable` → `Halted` | A fault of strata, or `ErrNoEpoch` (§5) |
| | `Close` | `Writable`, `ReadOnly`, `Diverged`, `Halted` → `Closed` | The mount ends |
| Point phase | `Seal` | `Idle` → `Building` | A point starts |
| | `Upload` | `Building` → `Storing` | The list of blocks is complete |
| | `Attempt` | `Storing` → `Swapping` | Every `Store` gave nil |
| | `End` | `Swapping`, `Doubt` → `Idle` | The point is stored |
| | `GiveBack` | `Building`, `Storing`, `Swapping`, `Doubt` → `Idle` | The point is not stored, and its set goes back |
| | `SwapDoubt` | `Swapping` → `Doubt` | `Swap` gave `ErrInDoubt` |
| | `IdleDoubt` | `Idle` → `Doubt` | A `Refresh` ended in doubt |
| | `DoubtOver` | `Doubt` → `Idle` | A doubt without a sealed set ended |
| | `Stop` | Every state but `Stopped` → `Stopped` | The mount becomes `Diverged` or `Halted`, or a clean stop. That one comes only in `Idle` and in `Doubt` |
| Store health | `PointFailed`, `PointLate`, `DoubtBegan` | `Answering`, `Failing` → `Failing` | A point failed, a point has run for 30 s, or `fsinfo` is in doubt |
| | `PointStored` | `Answering`, `Failing` → `Answering` | A point is stored, also at the end of a doubt |
| | `DoubtCleared` | `Failing` → `Answering` | A doubt ended without a stored point, and both sets are empty |

- **The event of the second row cannot be `Halt`.** The server of V5 has that event, and one module holds both machines.
- **The three events to `Failing` can come again there.** A second failure is normal, so its edge leads back to the same state.
- **`Points.mode` and `Points.health` are each an `fsm.Atomic`**, since each call reads them without a lock. The gate reads both, so both
  are security-relevant (ADR 0018 §5). So every `Fire` on them is made under `Points.mu`, which their comments name.
- **`Points.phase` is an `fsm.Machine`** under `Points.mu`. No gate and no policy reads it. So it is not security-relevant, and no
  edge of it needs a policy or an exemption.

**The first end of a mount counts, and later ones do nothing.** An *end* is what makes the mount `Diverged` or `Halted`: an error that a
call of §15 returns, a fault of the point, or `Ended`, which can come at any time and more than once. Each one looks at the mode under
`Points.mu`. Only in `Writable` does it fire `Diverge` or `Fault`, and then `Stop`, in the same hold. In every other mode it fires nothing
and logs nothing. So the reason that the log names is the first one. In that first hold, and right after it:

- **A point that runs is given up.** Its context is cancelled, and no new request starts. When its running call returns, nothing more is
  fired in the phase or in the health, whatever that call gave. That holds also for a `Swap` that gives nil. So whoever drives the point
  looks at the phase before each event, in the hold in which it fires.
- **The sealed set stays as it is.** Neither `End` nor `GiveBack` of `Sets` is called any more, and the stored root of `Sets` does not
  move. So a read goes on with the same stored root and both sets, and sees every change. That is right also if the swap was stored, since
  the new root has nothing that the sets do not have.
- **Calls that wait for a point** get `vfs.ErrIO` at once. Their change can be durable all the same (§12).
- **Calls that have changed nothing yet** wake up from every wait, ask the gate again, and get `vfs.ErrROFS`.
- **`Settle` and `Refresh`** are not called again. `Stop` makes no last point, and gives an error if a set has a change.

**A clean stop fires `Stop` of the phase and `Close` of the mode in one hold of `Points.mu`**, after its last point, as ADR 0033 §5 makes
the final commit and closes the mount in one hold. So the phase is never `Stopped` while the mode is `Writable`. An end that comes later,
during `Close` of the `Store`, finds `Closed` and does nothing.

**The gate for changes**, in `gate.go`, reads the mount mode and the store health and nothing else:

```go
// mayChange says whether a call may change something now.
func mayChange(m mountMode, h storeHealth) gateVerdict
```

| Mount mode | Store health | Verdict | The call |
|---|---|---|---|
| `Writable` | `Answering` | `gateOpen` | goes on |
| `Writable` | `Failing` | `gateHeld` | goes on only if it will not wait for a point. Else it is held, up to the 30 s of §9 |
| `ReadOnly`, `Diverged`, `Halted` | any | `gateReadOnly` | gets `vfs.ErrROFS` |
| `Closed` | any | `gateClosed` | gets `vfs.ErrJukebox`, as today (ADR 0033 §5) |
| `Writable` | any other value | `gateReadOnly` | gets `vfs.ErrROFS` |
| Any other value | any | `gateReadOnly` | gets `vfs.ErrROFS` |

A call asks the gate when it comes, before each first look, and again in the hold of its last look. So a call that would have to wait
changes nothing if the store was `Failing` at its last look. If the store becomes `Failing` just after that, the call has made its change,
and waits as the last two rows of the table of §9 say.

Nine exemptions, with their rows in `docs/adr/exemptions.md`. The code of all nine exists:

- **E22, which set has a change or holds a block,** from the state rule. It is the place of the change and no field, and a hot path.
  The models pin it. The code is `Sets` and `Sealed`, in `internal/change/sets.go`.
- **E23, the budget, the limit *B* and the permits,** from the state rule, as E1. They are amounts and have no named states, so a table
  would refuse nothing. Tests 9 to 11 and 13 of §14 pin them. The code is `Budget` and `Room`, in `internal/budget/budget.go`, and
  `TakePermit`, `ReturnPermit` and what is behind them, in `internal/sunrpc/permit.go`.
- **E24, the gate for changes,** from the policy rule's "in `internal/policy`". It is one pure function of the mount mode and the store
  health. It judges the mount and not the caller, and refuses every unknown state, as E11. The code is `mayChange`, in
  `internal/point/gate.go`.
- **E25, that the store health goes back to `Answering`,** from the link of ADR 0018 §5. It widens what the gate allows, and no caller
  causes it. A stored point decides it, or the end of a doubt with both sets empty. Test 9 of §14 checks it. The code is the events
  `PointStored` and `DoubtCleared` from `Failing`, in `storeHealths`, in `internal/point/health.go`.
- **E26, the numbers that a creation may not get, and what is known of the end of the inode file,** from the state rule. That is which
  numbers are held, avoided or once sealed, where the numbers start after the list is full, whether the file can still grow, and whether
  the hint of §13 is settled. A held or avoided number is a place in a list, as in E22. "Once sealed" is set by a giving back and ends
  with the end of the point that stores its set. Both flags are only ever set and the start only rises. To set any of them again is legal,
  so a table would refuse nothing. The tests of `internal/change` pin all of it. The code is `numbers`, in
  `internal/change/numbers.go`, the mark "once sealed" of an object, in `internal/change/object.go`, and the flag of the hint in `Sets`,
  in `internal/change/sets.go`.
- **E27, what `internal/change` has found out so far,** from the state rule. All of it is flags that are only ever set, and that end with
  the thing that they describe:
  - **The walk upward:** whether it has ended, and its answer. From either value, another pair, another number of moves or another
    `Generation` of the target puts a new walk in its place, and a pair that is refused leaves none. The code is `isEnded` and `isBelow` of
    `walk`, in `internal/change/walk.go`.
  - **What one run of a step has asked:** whether it called `IsBelow`, whether that lacked an answer or gave false, whether the step moves
    a directory, and whether it called `Create`. They end with the run. The code is `asksWalk`, `lacksAnswer`, `isNotBelow`, `isMove` and
    `hasCreate` of `run`, in `internal/change/step.go`.
  - **What a set knows of a held block of a directory:** whether something asked for it, whether the point makes it anew, and whether it
    was judged. `End` takes only the last one over from the stored set, whose needs have ended. The code is `marks`, in
    `internal/change/held.go`.
  - **Whether a judgement of the letting go has failed.** It ends with its list. The code is `hasFailed` of `letting`, in
    `internal/change/held.go`.

  To set any of them again is legal, so a table would refuse nothing. Where a flag refuses a call of a step, as `isNotBelow` does for
  `SetRecord`, it is one flag with one rule, and the call gets an error. One goroutine has the walk and the run, and the exclusive gate
  guards the marks and the list. The tests of `internal/change` pin the behaviour.
- **E28, how far one `Pass` is,** from the state rule. It is three flags: whether `LockMoves` was called, whether a `Step` has made its
  change, and whether `End` was called. Each is only ever set, and ends with the `Pass`. To set one again is legal, so a table would refuse
  nothing. The last two have one rule together: `Step` refuses after either. One goroutine has the `Pass`. The tests of `internal/point` pin
  the behaviour. The code is `locksMoves`, `isDone` and `isEnded` of `Pass`, in `internal/point/pass.go`.
- **E29, how the uploads of one point stop,** from the state rule, with the reasons of E17. It is whether new uploads may start, the first
  error of each kind, and a panic. Each is only ever set, a later one is legal and replaces none, and all end with their call of `Put`. So
  a table would refuse nothing. One mutex guards them. The tests of `internal/point` pin the behaviour. The code is `uploads`, in
  `internal/point/bucket.go`.
- **E30, what the driver of the points notes beside the three machines,** from the state rule. It is which try runs and whether that is an idle
  `Refresh`, which timers run, whether the interval is over, whether a `Refresh` is due, whether a pause runs, how many tries have failed in a
  row, and whether a stop has begun. `Points` has two more: whether the letting go runs, for `Space`, and in which phase the points stopped,
  for the count of `Stop`. Where a point is, is the machine of the phase, and none of these stands in for it. The phase in which they
  stopped is written one time, in the hold that fires `Stop`, and never cleared. The begin of a stop is written one time too, when the driver
  hears of it, and never cleared. Each of the others can change from either value. So a table would refuse nothing. One goroutine has those of
  the driver, and `Points.mu` guards the two of `Points`. The tests of `internal/point` pin the behaviour. The code is `driver`, in
  `internal/point/driver.go`, and `isLettingGo` and `stoppedIn` of `Points`, in `internal/point/point.go`.

E20 stays. No new policy is needed. Every permission check is asked again in the hold that makes the change (ADR 0032).

**Part P6a fires no event.** `build` runs in the phase `Building`, and whoever drives the point fires `Seal` before it and `Upload` after it.
So the three machines come whole, with P6c, and no table is ever there with a part of its edges.

**Part P6b fires none either.** Its functions return an `outcome` (§13). That is a result, and nothing keeps it or decides by an older one.
P6c fires the events around them. The table says where, and which event follows each outcome:

| Event of the phase | Where P6c fires it |
|---|---|
| `Seal` | With `Sets.Seal`, before `advance` |
| `Upload`, `Attempt` | In `advance`: after `build`, and between `Put` and `Swap` |
| `End` | Before `end`, after `outcomeStored` |
| `GiveBack` | Before `end`, after `outcomeNotStored` |
| `SwapDoubt` | After `outcomeInDoubt` of `advance`. After that of `settle`, the phase stays `Doubt` |
| `Stop` | After `outcomeDiverged` and `outcomeFault`, with `Diverge` or `Fault` of the mount mode |
| `IdleDoubt`, `DoubtOver` | Around a doubt without a sealed set, which P6b does not have |

If the phase is `Stopped` when `advance` or `settle` returns, P6c calls neither `end` nor `letGo`, as the text above asks.

### 11. The specifications

Both come before the code (ADR 0013), and both are written since 2026-12-28.

**`ConsistencyPoint.tla`**: a few steps over two directories, one of them with three leaves that can join and whose ranges can grow.
At first it has four names, for four of six inode numbers. Actions: `Look`, `Fetch`, `Lose`, `Apply`, `Refuse`, `Seal`, `StoreBlock`,
`Swap`, `Settle`, `IdleDoubt`, `End`, `LetGo`, `GiveBack`, `Reply`, `Crash`. `Look` and `Apply` are two actions, so another step can
come between them.
A `Seal` can come between `End` and `LetGo`, and then `LetGo` judges a block against the sealed set, if that has it (§13).
The model drops part by part, and the code only at the end, which keeps more and never less (§3).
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
| `NumberFree` | A number is given out again only if no view, no set and no possible late attempt of the running process names its old object (Assumption 25) |

An error that a call gets after its step, after the 2 minutes or when the mount ends (§9, §10), has no action: its change stays in its
set and can become durable (§12), and `RefusedChangesNothing` does not speak of that call.

Nine rules are members of `Fixes`, each with a configuration that must fail without it:

| Member | The rule | Where |
|---|---|---|
| `FetchBeforeStep` | The fetch before the step | §3 |
| `LastLookInHold` | The last look in the hold of the change | §3 |
| `HoldJoinBlocks` | A step holds the blocks of a join | §3 |
| `HoldGrownBlocks` | A step holds the blocks whose range grows | §3 |
| `EndKeepsBlocks` | The end of a point keeps the blocks of both sets and the new ones | §3 |
| `LetGoInOneHold` | One hold judges and drops a block | §3 |
| `JudgeSealedAlone` | After a seal, a block is judged with the changes of the sealed set alone | §3 |
| `StoreBeforeSwap` | The swap comes only after every `Store` gave nil | §4 |
| `LateNumberWaits` | A number that a possible late attempt of the running process names is not given out | ADR 0065 §6, §16 |

There are 10 configurations that must hold and 14 that must fail. Each property has at least one that must violate it. The header of the
module has its reductions and its other assumptions.

**What the runs showed.** The session ran all 24 on 2026-12-28. The 10 that must hold do, and the largest has 576,159 distinct states.
The 14 that must fail do, each by its own property. So the model shows no hole in §3 to §5 within its bounds, and each of the nine
rules is needed. `docs/tla/README.md` has the counts.

**`TreeData.tla`**: one file of three slots and its mode. Actions: `Create`, `Write`, `CopyChunk`, `ChangeCopy`, `Resize`, `Chmod`,
`TakeView`, `TakeOld`, `UseView`, `Seal`, `End`, `GiveBack`, `SwapDoubt`, `Land`, `Crash`. A read has two actions, `TakeView` and
`UseView`. `TakeOld` comes between them only without the rule `ViewInOneHold`. A write that must copy a chunk can have two, `CopyChunk` and
`ChangeCopy`, so other steps can come between them. The buffers of the chunks have an identity, so a write into one reaches every set and
view that refers to it.

| Property | Says |
|---|---|
| `NewestBytes` | A read gives the newest bytes of the moment of its view |
| `CutStaysCut` | A byte that was cut never comes back |
| `StoredIsOneState` | A stored root is the file at one seal |
| `TreeIsNewest` | The record in a stored root has the tree of all data up to its seal, also if the last set changed only the mode |

Eight rules are members of `Fixes`, each with a configuration that must fail without it:

| Member | The rule | Where |
|---|---|---|
| `NoRootInSet` | No set holds the root of a tree | §1 |
| `SealedNeverWritten` | A buffer that was ever sealed is never written again | §1 |
| `KeepIsLowest` | `Keep` is the lowest size since the set began, with the size at its beginning included | §1 |
| `KeepOfBothSets` | Only a byte below the `Keep` of both sets comes from the stored root, also after the giving back | §1, §5 |
| `CutHidesSealed` | A cut in the live set hides the sealed bytes past it, also in the giving back | §1, §5 |
| `CopyIsCompared` | A write uses its copy only if the look-up still gives the buffer and the length that it copied | §1, §3 |
| `ViewCopiesUnsealed` | A view copies the bytes of a buffer that was never sealed | §1 |
| `ViewInOneHold` | A view takes all that it needs in one hold | §1 |

There are 5 configurations that must hold and 11 that must fail. Each property has at least one that must violate it. The header of the
module has its reductions, its assumptions, and the rules that no configuration shows to be needed.

**What the runs showed.** The session ran all 16 on 2026-12-28. The 5 that must hold do, and the largest has 339,931 distinct states. The
11 that must fail do, each by its own property. Four larger ones outside the gate found no violation either, and the largest of them has
5,057,458 distinct states. So the model shows no hole in what §1, §3 and §5 say of file data within its bounds, and each of the eight
rules is needed. `docs/tla/README.md` has the counts.

**How the code is tied to the two modules.** `docs/tla/trace.tsv` has their rows since 2026-12-28: 35 for `ConsistencyPoint` and 33 for
`TreeData`. They came in one pass, right after the code of P6c. That part brought the last code of the actions,
`IdleDoubt` and `Reply`, and the driver, which is a part of most others. So earlier rows would have changed with it. Each
function that a row names has a `TLA+:` line in its comment. `docs/vocabulary.md`, V18 and V19, says where the code of each member of `Fixes` is. `UseView` gets its row with the reads of part P7. Tests replay the histories that the
models gave: test 15 of §14 is that of `TreeData_RootInSet`, and test 2 has those of `ConsistencyPoint`.

`NfsDurability_AnsweredBeforeCommit` flips to `MustHold` when the new backend answers calls, which is at the cutover.

### 12. The text of `internal/vfs`

The package has this text since 2026-12-28, with part P7a of ADR 0069. `internal/blobfs` keeps the old behaviour until the cutover, which is a
row in the conformance table of ADR 0061 §10. The text, exactly:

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
| `internal/tree`, `internal/dir` | One new method each, `Missing`. From a stored root, the changes of the sets, one more change and the held blocks, it gives the old blocks of §3 that are not held. Those are all that `Splice` could ask for, on this root and on the one that the sealed set makes. It gives the error of `Splice` for a held block that is wrong, and for a tree that would be too deep. For a directory it also looks for nodes that contradict each other, which `Splice` alone would not read. It fetches nothing, and may name too many but never too few |
| `internal/budget` | The room for changes, and the limit *B* |
| `internal/change` | The two sets, the held blocks, the look-ups and the giving back. It does no input or output |
| `internal/point` | The point, the triggers, the waits, the mode, the refresh and the stop |
| `internal/sunrpc` | The permits of a connection |

The signatures below are settled, and so is what the comments and the lists say. A part can add names that are not exported. If a
signature cannot work, the part reports that and does not change it. The methods of `vfs.FS`, the listing and the cutover are ADR 0069's.

`internal/change` imports neither `internal/budget` nor `internal/point`. `internal/point` imports both, and not `internal/sunrpc`: it
gets the permits as a function.

#### `Missing` in `internal/tree`

```go
// Held gives the content of an old block that the caller has, and nil if the caller does not
// have it. Nobody may change the content. judged says that an earlier Missing had this block and
// gave no error.
type Held func(r block.Ref) (plaintext []byte, judged bool)

// Run is the slots from First to End, without End.
type Run struct{ First, End uint64 }

// Pending is what the sets and one step change in a file.
type Pending struct {
	Keep uint64 // the lowest size since the stored root, that of the step included
	Size uint64 // the size after the step
	Runs []Run  // the slots of the chunks that the step changes. Each is not empty, and begins at the end of the last or later

	// Zeros is the number of chunks in the slots from first to end that the sets or the step
	// make all zeros. It may be too high and never too low. nil stands for none.
	Zeros func(first, end uint64) uint64

	// Leaves asks for the old leaf in each slot of Runs too. Only the inode file needs it.
	Leaves bool
}

// Missing names the old blocks that a Splice of the changes needs at the places of the step and
// that held does not have. It may name too many, and never too few.
func (t *Trees) Missing(old Root, p Pending, held Held) ([]block.Ref, error)
```

- **The places** are the slots of `Runs` that begin before `Keep`. If `Size` is above `Keep`, or `Keep` below the old size, the last slot
  that begins before `Keep` is a place too.
- **At each place** it needs the old nodes on the way. If the file is cut, or `Zeros` is not 0 in a range around the place, it also needs
  what a join could take. At each level below that of the old top node, that is each old node in the longest range around the place that
  could now fit in one node. A node of a higher level hides what is below it. If its range could be in a join, and it has one entry or
  holds a chunk of zeros, it is needed too. If it has more entries, no such chunk, and ends at `Keep` or before it, its range cannot fit
  at a lower level.
- **What a range could hold at least** follows from the entries of the parents. Data and growth never lower it. It is the greatest of three
  numbers, since each of them is a lower bound. In each, holes that touch count one, also across what is left out:
  1. All old entries in the range, less 2 for each chunk of zeros in it at level 0, 6 at level 1 and 14 at level 2 (derived: a loss of
     *a* entries is a loss of at most 2*a* + 2 one level up).
  2. The entries of those old nodes in the range that have no chunk of zeros. Above level 0, a node with one entry is left out, since a
     join at a lower level can have taken it in.
  3. The number of each half of the range. A range never has fewer entries than a part of it (ADR 0064 §2).
- **Two kinds of old entries count as nothing in all three.** The first kind lies in the range that was found around the place one level
  lower. The second kind begins at `Keep` or later. It does not count as a hole either. If the file grew again, what is there now only
  adds, so the number stays a lower bound.
- **Why the second and the third number.** `Zeros` also counts zeros that were written where a hole was. The first number alone would then
  fall without a limit, and name many full neighbours. The bound of §8 rests on all three.
- **A range can go on past the end of the file.** There it gets longer and gains no entry, as in `Splice`. So nothing is counted there.
- **An entry above level 0 must fit its length.** Let an entry cover *n* slots of the file. If its child is of level 0, that has at most
  *n* entries. If its child is of a higher level, that has at most ⌈*n* ÷ `base`⌉. True entries always obey this, since each entry of
  such a child has at least one whole range of `base` slots, or ends the file. If an entry of a held node claims more, `Missing` gives
  `ErrLayout`. The decoder and `Splice` do not look at this.
- **Why that rule is needed.** False entries of nodes that nobody fetched can pass every other rule, and later steps then fill the top
  node (ADR 0064 §8). An example is a top node with 1,306 cells of 1,638 slots that each claim 1,310 entries, and then a hole. Two writes
  far apart in that hole make 1,311 entries, and `Splice` gives `ErrLayout` at the point. With the rule, two neighbours that do not fit
  in one node of level 1 are each at least 1,024 × 1,638 slots long, and so is each hole between cells. So the top node of a file of 2^31
  slots has at most 1,281 entries, whatever later steps do. The limit is 1,310.
- **`Splice` also reads a neighbour only to decide.** If a node of a higher level has one entry, and exactly the range beside the place,
  `Splice` reads it before it knows whether the two join. The rule covers that: at the level of that node, both ranges are one entry each,
  and two entries always fit.
- **It never names a chunk of file data.** The step copies the old bytes itself (§3), so the changed chunk at `Keep` is there, unless its
  slot is a hole. Then `Splice` asks for no chunk. With `Leaves` it names the old leaves, and checks the length of each one that is held.
- **With `Keep` 0** it looks at nothing of `old`, and names nothing. It still judges `Size` and `Runs`.
- **The contract**, else `ErrInvalid`: `Keep` is above neither `Size` nor the old size, and no `Run` ends behind the last slot of a file of
  `Size` bytes. No `Runs` are right too, for a step that only changes the size.

**In the inode file**, `internal/change` calls this method, and `internal/inode` gets no new one. `Runs` has the blocks of the records that
the step changes. `Leaves` is true, since `File.Edit` reads those blocks. `Keep` is the old size, since the file never gets shorter. `Zeros` counts
the blocks in which no record is in use any more. The step itself judges each record that it uses, with `Codec.Judge`.

#### `Missing` in `internal/dir`

A nonempty range is *split* at a level if it does not fit in one block of that level and both of its halves hold entries. A range then
touches as many blocks of a level as it has split ranges in it, and one more. It counts as one of its own ranges.

```go
// Splits says for which ranges around the cookie of one change that changed. Bit b of element l
// stands for the range of 2^b hashes, at level l.
type Splits struct {
	Made   [MaxDepth]uint64 // split now, and not before
	Undone [MaxDepth]uint64 // split before, and not now
}

// Sums is what the changes of the sets add to a range of the stored directory.
type Sums struct {
	Bytes, Count int64           // of the entries in the range
	Splits       [MaxDepth]int64 // by level: the ranges in it that are split now, less those in the stored directory
}

// Missing names the old blocks that a Splice of all changes needs at the places of the step and
// that held does not have. It may name too many, and never too few. If it names none, it returns
// one Splits for each change of the step.
func (d *Dirs) Missing(old Root, sets func(Range) Sums, step []Change, held tree.Held) ([]block.Ref, []Splits, error)

// LeafCount is the number of entries that the header of a leaf claims, and at most the number that
// its length allows. It is 0 for a block that is too short for a header. It judges nothing else.
func LeafCount(plaintext []byte) int
```

- **`LeafCount` is for the charge** of an old leaf that a set holds (§8). For one that is not held, the entry of its parent has the count.

- **What it needs.** Take a place and a level. Take the longest range around the place that fits in one block of the level after the step.
  Each old block of the level whose range meets that one is needed. That is the way to the place, each join, and each block whose range
  grows into an emptied half (§3). A directory that goes back into its record needs all of its blocks by the same rule.
- **A range that fits at a level fits at every higher one**, whatever its blocks claim. So the range that a level gives is never shorter
  than that of the level below. If all entries fit in one leaf, every old block is needed.
- **How many blocks of a level a range touches after the step:** none if it is empty, and one if it fits at that level. Else it is one
  more than the split ranges in it. Those are the ones in the stored directory, with what the sets and the step add or take away. The
  stored directory has one split range less than blocks there, by the entries of the parents, and none if the range was empty.
- **What is below a node that is not held is not known.** So a range around that node does not fit at a level below the node's, unless
  its bytes fit in one leaf.
- **An old node that claims two children or more, and at most one leaf of bytes, is false for certain.** A true one would be a leaf. If
  such a node meets a range that is needed at its level, `Missing` names the one with the lowest range, and beside it only the blocks on
  the ways.
- **When such a node gives an error.** One of level 1 does so as soon as it is held. One of level 2 can keep all rules. It then has a
  false one of level 1 below it, and the error comes only if a rule needs that one too. That is so if the range that needs the upper one
  takes at most one leaf of bytes. If that range fits only by its number of blocks, `Missing` can end without an error. That does no
  harm: `Splice` can make the change, and the `Splits` are right.
- **So false claims cannot make a call fetch many blocks.** Around a place, take the longest range that fits at level 2. Each of its
  ranges beside the place fits too, so it has at most one node, or an earlier step holds its nodes. A range around the place can double
  56 times. So for one place at most 56 nodes that give no error come beside the way. Together they have at most 1,260 children, as
  many as one node. `Missing` names them one after the other, so the call can need as many fetches in series.
- **Why these rules are needed.** `Splice` reads such a node when the whole new directory would fit in one leaf (`findFalseSums`). The
  numbers of children alone do not show it: a node that claims 3 children in 100 bytes can stand beside others whose numbers add up to
  more than one node. In a true directory the rules name nothing more.
- **A range can contradict itself.** Take the state before the step, with the changes of the sets. A range that fits in one block of a
  level then has no split range of that level in it. If the known number of its split ranges there is above 0, a node in it is false, or
  the sums of the sets are. `Missing` takes the longest such range around a place. Each old node of level 1 or higher whose range meets
  that one is needed, whatever the step does, so also if it only adds a name. The leaves are not, since they say nothing of the numbers
  of blocks. Here too, of the nodes that are false for certain, `Missing` names only the one with the lowest range.
- **What comes of it.** The false node, or one below it, gives its `*MalformedError`. Here that is certain, since all nodes in the range
  are needed. If all those nodes are held and break no rule, only the sums of the sets can be wrong. The result is then `ErrInvalid`. The
  same holds if there are no such nodes, as in a directory that is empty, inline or one leaf.
- **Why that rule is needed.** Take a node that claims several children and few bytes, and a neighbour. By the bytes, the range of both
  fits in one leaf. By the numbers of blocks, it is split. A step adds a name beside the node and makes the range too long for a leaf. No
  join is possible there, so the rules above name nothing. The split would then be in `Made`, although the stored number has it already. A
  later step would find too many blocks in a longer range and leave out a join, and the point would need a block that is not held. In a
  true directory with true sums there is no such range.
- **`sets`** gives the sums of both sets without the step. `Missing` can ask for each sound `Range`. nil stands for no changes.
- **`step`** has all changes of the step in this directory, ascending by cookie, and at least one. `Missing` judges the state after all of
  them, and none between two of them. A range that holds several of them is only in the `Splits` of the first.
- **A `Change` whose `Old` equals its `New`** changes nothing. `Missing` then says what the changes of the sets need at that place. The
  letting go uses it (§3), and `Splice` refuses it. If the letting go judges the sealed set, `sets` gives the sums of that set alone.
- **It does not compare `Old`** with what the directory holds, since it does not see the entries of the sets. The step has just looked.
- **The sums are exact.** So the depth is exact too, and a name that came and went leaves nothing behind.
- **The caller keeps a `Splits` by range and not by cookie.** The net of one range at one level is −1, 0 or 1. If the last change in a range
  goes, its net is 0. The sums of the live set count from the state at the last seal, and those of the sealed set from the stored root.
  So the giving back adds them, and the end of a point drops the sealed ones.

#### What holds for both

- **They keep nothing after they return**, and start no goroutine. They fetch nothing, so they have no context. Any number of calls can
  run at the same time.
- **The caller fetches what they name, and calls again** until they name nothing. They find what is below a missing block only then.
- **`held` is asked for each block that is needed.** So the caller can learn from it which blocks a change needs. It marks those as judged
  when a call gave no error and named nothing.
- **Each held block is judged at each call**, by what its parent says of it. Only what the block shows alone is left out if `judged` is
  true: the form of each entry of a leaf, and the hash of its name. 3,448 names in one leaf would take milliseconds else.
- **The result** ascends by level from the top, then by place, and has no `Ref` twice. After an error it is nil. An error comes also if
  other blocks are missing.

| Error | From | Why | The call gets |
|---|---|---|---|
| `*MalformedError`, of `tree` or `dir` | both | A held block or the old root breaks a rule, or does not match its parent. `Ref` is the zero one for the root. For a directory it is never inside a `*LostError`, since `Missing` leaves nothing out | `vfs.ErrIO` |
| `tree.ErrLayout` | `tree` | A held node is not on the grid, an entry in it claims more than its length can have, or the old size does not fit its depth | `vfs.ErrIO` |
| `tree.ErrTooLarge` | `tree` | `Size` is above the largest file | `vfs.ErrFBig` |
| `dir.ErrTooDeep` | `dir` | The tree would need a level above `MaxDepth` | `vfs.ErrNoSpc` |
| `dir.ErrFull` | `dir` | The directory would have more than `MaxEntries` | `vfs.ErrNoSpc` |
| `ErrInvalid` of the package | both | An argument breaks its contract, a sum below 0 included. For a directory also: by the sums of the sets, a range fits and is split, and no old node that meets it is missing or breaks a rule. An empty or inline directory has no nodes, and gets it too | `vfs.ErrIO`, since it is a fault of strata |

The errors come in the order of `Splice`. `ErrFull` and `ErrTooDeep` come only when no block is missing. So does `ErrInvalid` for a range
that fits and is split, and it comes before those two.

#### `internal/budget`

```go
// ErrInvalid is the result for an argument that breaks a contract.
var ErrInvalid = errors.New("invalid argument")

// LeastLimit is the least B: two chunks and 3 MiB, and not below 5 MiB.
func LeastLimit(maxChunk uint32) int64

// LeastMaxDirty is the least --max-dirty: twice LeastLimit.
func LeastMaxDirty(maxChunk uint32) int64

type Config struct {
	MaxDirty int64  // --max-dirty
	MaxChunk uint32 // the largest chunk of the filesystem
	Waits    func() // called each time that a call begins to wait for room; nil for none
}

// New returns ErrInvalid for a MaxDirty below LeastMaxDirty.
func New(c Config) (*Budget, error)

// Budget gives out the room of §8. All its methods can run at the same time.
type Budget struct{ /* unexported */ }

// Take waits for room. After the end of ctx it returns ctx.Err(), and no room is taken. need is above
// 0, else ErrInvalid. bulk calls come after all others that wait.
func (b *Budget) Take(ctx context.Context, need int64, bulk bool) (*Room, error)

// Set says what the two sets are charged now. The caller orders its calls.
func (b *Budget) Set(live, sealed int64)

// Stored tells of a stored point that sent this many bytes in this time, and sets B by §8. A
// number that is not above 0 changes nothing.
func (b *Budget) Stored(sent int64, took time.Duration)

// SetSpace bounds both sets and all rooms together, beside MaxDirty. It begins at math.MaxInt64.
func (b *Budget) SetSpace(n int64)

func (b *Budget) Limit() int64   // B
func (b *Budget) Waiting() int   // the calls that wait for room

// Amounts is what the two sets are charged and the sum of all rooms, all three of one moment.
func (b *Budget) Amounts() (live, sealed, rooms int64)

// Room is what one call has. One goroutine uses it.
type Room struct{ /* unexported */ }

func (r *Room) Size() int64 // 0 after Return and Spend

// Return gives the room back. A second call does nothing.
func (r *Room) Return()

// Spend is Set and Return in one step, so that no other call gets the room between them.
func (r *Room) Spend(live, sealed int64)
```

- **A room counts with the live set.** Take *live*, *sealed*, and *rooms* as the sum of all rooms. A call gets room for *need* if
  *live* + *rooms* + *need* ≤ *B*, and *live* + *sealed* + *rooms* + *need* ≤ 2 × *B*. A *need* above *B* gets room if all three are 0.
- **The order** is that of the calls of `Take`, first of those that are not bulk. If the first of them does not fit, nobody passes it.
- **A `ctx` that has ended before `Take`** gives its error, also if there is room.
- **The line is looked at again** after each `Set`, `Stored`, `SetSpace`, `Return` and `Spend`, and when a call leaves it.
- **`Waits` runs without a lock**, once for each `Take` that begins to wait, in its goroutine, when the call is already in the line. It comes
  also while `SetSpace` gives no room. It wakes the point (§7, and *What wakes a point* below).
- **`Amounts` is for tests and reports.** Nobody decides by it whether a call fits, since the amounts can change at once.
- **The rule for *B* cannot overflow** for any `sent` and `took`. *B* stays between `LeastLimit` and half of `MaxDirty`.
- **`SetSpace` holds for every call**, also for a *need* above *B*. v0.3 calls it only to give no room from just before the end of a point
  until the end of the letting go (§4). ADR 0074 uses it too (§15), and must then join its own number with that.

#### `internal/change`

```go
var (
	ErrAgain   = errors.New("something is missing for this step")    // get what Need.Refs names, and look again
	ErrRoom    = errors.New("the step needs more room than it has")  // Need.Charge says how much
	ErrInvalid = errors.New("invalid argument")
)

type Config struct {
	MaxChunk uint32
	Hasher   dir.Hasher
	Charged  func(live, sealed int64) // Budget.Set. Called in each exclusive hold that changes the charge, but for that of Apply
}

// New makes two empty sets on a stored root. counter is that of ADR 0065 §8.
func New(c Config, root inode.FileRecord, counter uint64) (*Sets, error)

// Sets is the live set, the sealed set, the held blocks, the stored root, the gate and the placer.
// All its methods can run at the same time.
type Sets struct{ /* unexported */ }

// Room is what Apply needs of a *budget.Room.
type Room interface {
	Size() int64
	Spend(live, sealed int64)
}

// Look is a first look of §3. At most 8 calls compute at once. A call waits for its place before the
// gate, and not longer than ctx. room is the size of the room that the call has, and 0 if it has none.
// If nothing is missing and step returned an error, Look returns that. Else, if the step needs more
// than room, it returns ErrRoom. In both cases n has kept and made no buffer in this look. Else, if
// something is missing, it returns ErrAgain, whatever step returned.
func (s *Sets) Look(ctx context.Context, n *Need, room int64, step func(*Step) error) error

// Apply is the last look and the change. It returns ErrAgain, ErrRoom or the error of step, and has
// then changed no set. Else it returns the number of the set to wait for: the live one if step
// changed something, else that of Newest.
func (s *Sets) Apply(n *Need, r Room, step func(*Step) error) (set uint64, err error)

// Newest is the number of the live set, or of the sealed one if the live one is empty, or 0.
func (s *Sets) Newest() uint64

// Counts is the number of changes in each set.
func (s *Sets) Counts() (live, sealed int)

// Need is what one call has got for its step. One goroutine uses it.
type Need struct{ /* unexported */ }

func (s *Sets) NewNeed() *Need

// Refs is the blocks to fetch now, of every kind, each once.
func (n *Need) Refs() []block.Ref

// Got hands over a block of Refs. The Need lets go of a data chunk when the next look has copied it. A
// nil plaintext is an empty block, and the Need keeps it as an empty slice that is not nil.
//
// It ignores a block that Refs does not name.
func (n *Need) Got(r block.Ref, plaintext []byte)

// Lost says that a block of Refs cannot be had. It returns nil if the step can go another way, as a
// creation that takes another number (§3). Else it returns err. No step can go around a block that
// IsBelow needs.
//
// It takes the gate, so nothing that holds it may call this.
func (n *Need) Lost(r block.Ref, err error) error

// Charge is the room that the step needs, by the last look. While a walk of IsBelow has not ended, it has
// at least 195 KiB for new blocks, beside the old blocks that the change needs (§8). For each slot whose
// old bytes the step copies, it has the larger of two: the capacity of the new buffer, and that of the
// sealed buffer or the length of the old chunk that it copies (§8). A block of Refs is in it too, unless
// only the walk needs it: the 195 KiB cover the way to one ancestor.
func (n *Need) Charge() int64

// Drop lets go of all blocks and buffers, empties Refs, and gives an unused inode number back, so that a
// later look can give another one. It keeps Charge as it was, until the next look, and what IsBelow has
// noted of its walk. The Need can then be used again. After an Apply that succeeded it does nothing.
func (n *Need) Drop()
```

What a step can do. A method that lacks a block returns `ErrAgain`, and the step returns that unchanged. A step sees its own changes:

```go
// Object is an object with the changes of both sets. Tree and Dir of its Record are zero, since no
// set holds a root (§1).
type Object struct {
	Record     inode.Record
	Size, Used uint64
	Count      uint32 // the names in a directory
}

// Object is false for a number whose record is free.
//
// If a Lookup of the same run gave an entry with that number, this does what Avoid does, unless the run
// itself freed the object.
func (s *Step) Object(n inode.Number) (Object, bool, error)

// Counter is the value of the counter of change that all records of this step take.
func (s *Step) Counter() uint64

// SetRecord changes the attributes. It ignores Tree and Dir.
//
// It is always a change, also with the values that are there. A record that Codec refuses is ErrInvalid.
// That goes for one that does not fit the size at the end of the step too, but then Look and Apply say so.
//
// A directory n gets another Parent only if IsBelow(r.Parent, n) has given false in this run. Else it is
// ErrInvalid. The caller sees to it that each directory but the root has a name in its Parent after each
// step. Then no move can make a loop, and Free refuses a directory that is the Parent of another one.
func (s *Step) SetRecord(n inode.Number, r inode.Record) error

// Create gives a new object near directory d its number. All runs of one step get the same one, until
// Lost or Drop gives it up. So a step uses only the number that its own run got.
//
// A run can call it once. Each further call gives ErrInvalid, also if the first one was refused. The new
// object has no data and no names, and Create ignores Tree and Dir. If no number is left, the error is
// inode.ErrFull or inode.ErrNoGrowth.
//
// Create does not check that the Parent of a new directory is in use. The caller links the directory there
// in the same step (SetRecord says why).
func (s *Step) Create(d inode.Number, r inode.Record) (inode.Number, error)

// Free makes a record free, and drops the data of the object. d is the directory that it was in.
//
// The root directory and a directory that has a name now give ErrInvalid. The changes that the live set
// keeps of the names go too.
func (s *Step) Free(n, d inode.Number) error

// IsBelow says whether directory d is top or lies below it. It walks upward from d, by the parents that
// the sets have (ADR 0065 §9), and the Need keeps its place (§3).
//
// A step asks for one pair at most: another one in the same run gives ErrInvalid. So does a number that is
// no directory in use, and a directory that the run itself created. A chain of parents that does not end
// at the root directory gives an *inode.RecordError with inode.RuleParent.
//
// Look walks as far as the blocks reach that somebody holds, and Apply not at all. The walk begins again if
// a directory has moved since, or if the number d now is another directory, with another Generation. A step
// that hides an error of IsBelow fails all the same, since it has no answer.
func (s *Step) IsBelow(d, top inode.Number) (bool, error)

// Lookup returns the entry of a name, and false if the directory does not have it. A d that is no
// directory in use gives ErrInvalid.
//
// If it gives an entry, and then Object says in the same run that the record of that is free, no creation
// gets the number until a restart, as after Avoid. That does not go for an object that the run itself freed.
func (s *Step) Lookup(d inode.Number, name string) (dir.Entry, bool, error)

// Link adds a name, or replaces what it names. It changes no record.
//
// It is always a change of the directory, also if the name has this entry already. An object that no entry
// can have gives ErrInvalid. A directory that has 128 other names with this hash gives dir.ErrFull. A name
// that no entry can have gives dir.ErrInvalid, but only Look and Apply say so.
func (s *Step) Link(d inode.Number, name string, to inode.Number, t vfs.FileType) error

// Unlink removes a name, which must be there. It changes no record.
//
// It is always a change of the directory, also for a name that the step itself linked.
func (s *Step) Unlink(d inode.Number, name string) error

func (s *Step) Write(n inode.Number, off uint64, p []byte) error
func (s *Step) Resize(n inode.Number, size uint64) error
```

What a read gets. Each method is one shared hold of the gate, and fetches nothing. The caller then reads the stored root of that moment:

```go
type ObjectView struct {
	Root      inode.FileRecord // the stored root of this moment
	IsNew     bool             // the object is not in Root
	IsGone    bool             // the sets removed it
	HasRecord bool             // a set has its attributes
	Record    inode.Record     // Tree and Dir are zero
	HasSize   bool             // a set has the size of the file
	Size      uint64
	Added     uint64 // the bytes of the changed chunks of a file, for Used
	Bytes     int64  // what the sets add to the bytes and to the names of a directory
	Count     int64
}

// FileView is the bytes of one range. What no Part has comes from the tree in Root below Keep, and is
// zero from Keep on.
type FileView struct {
	ObjectView
	Keep  uint64
	Parts []tree.Part // ascending. Nobody may change P
}

// DirView is the changed names after one cookie.
type DirView struct {
	ObjectView
	Changes []dir.Change // ascending
	More    bool         // there are changes after the last one
}

func (s *Sets) ViewObject(n inode.Number) ObjectView
func (s *Sets) ViewFile(n inode.Number, off, end uint64) FileView

// ViewDir is ViewObject with at most so many changed names whose cookies are above after. Old of each is
// what Root has, and New is the newest. A name that is again as in Root is left out.
//
// most bounds the names that it returns, and not those that it looks at. So the hold of the gate grows with
// the changed names of the directory that cancel out between the two sets.
func (s *Sets) ViewDir(d inode.Number, after uint64, most int) DirView
```

ADR 0069 §9 adds `ViewNames` and `ViewName`, which view a directory and other objects in one hold, and `Totals` for `FSSTAT`. Its part P7b
writes them.

What the point gets:

```go
// Seal returns nil if the live set is empty, or if there is a sealed set.
func (s *Sets) Seal() *Sealed

// End makes root the stored root (§4, step 6). made has all new blocks.
func (s *Sets) End(z *Sealed, root inode.FileRecord, made []tree.Block)

// GiveBack puts the sealed set under the live set (§5).
func (s *Sets) GiveBack(z *Sealed)

// LetGo judges one part of the blocks that End kept, and says whether there is more. It judges each
// block against the set that has it at that moment: the live set, or the sealed one if a seal came
// since End. It judges the sealed set with the changes of that set alone. It drops only what that
// set does not need (§3).
//
// A judgement that fails is not reported. LetGo then goes on, drops nothing, and charges what it could
// not judge as needed, so that the charge is never too low.
func (s *Sets) LetGo() bool

// Move changes the stored root of a read-only mount. It returns ErrInvalid if a set has a change.
func (s *Sets) Move(root inode.FileRecord) error

// Sealed is the sealed set. Its changes stay as they are until End or GiveBack. Until then LetGo can
// take away a held block, but none that a Splice, a Check or an Edit of this set asks for. All its
// methods can run at the same time as each other and as those of Sets. The slices ascend by Number,
// and nobody may change them.
type Sealed struct{ /* unexported */ }

func (z *Sealed) Number() uint64
func (z *Sealed) Counter() uint64
func (z *Sealed) Root() inode.FileRecord             // the stored root below it
func (z *Sealed) Held(r block.Ref) ([]byte, bool)    // the content stays good after LetGo
func (z *Sealed) Files() []SealedFile                // made anew at each call
func (z *Sealed) Dirs() []SealedDir                  // each with a changed name. Made anew at each call
func (z *Sealed) Records() []SealedRecord            // each object of Files and Dirs too

type SealedFile struct {
	Number inode.Number
	IsNew  bool // it begins as an empty file
	Edit   tree.Edit
}

type SealedDir struct {
	Number  inode.Number
	IsNew   bool         // it begins as an empty directory
	Changes []dir.Change // at least one
}

type SealedRecord struct {
	Number    inode.Number
	IsFree    bool
	HasRecord bool         // a set has attributes. Else those of the stored root stay
	Record    inode.Record // Tree and Dir are zero, and the point sets them
}
```

- **The limit of 8 first looks is here**, inside `Sets`. The place is taken before the gate and given back after it (§3). `Apply` and the
  views need none.
- **Nothing is taken without room** (§3). `Look` compares `Charge` with `room` before it leaves the gate. Only if the room is enough does
  the `Need` keep a sealed buffer or get a new one. So `ErrAgain` also says that there is room for the blocks of `Refs`, an old chunk
  included, and the caller fetches only after it. `Apply` compares in the same way with `r.Size` before it makes a buffer. After `ErrRoom`
  the caller calls `Drop`, then gives its room back, and then asks for `Charge`, which `Drop` keeps. A copy of a sealed buffer or of an old
  chunk can also be made after the hold, since nobody changes either.
- **`Used` of a file with changed data is an estimate** until the point: the stored value and the bytes of the changed chunks, and at most
  the size. For a directory, `Size` and `Used` are both the exact bytes of its entries (ADR 0066 §8).
- **The held blocks have a lock of their own**, below the gate. The point reads them with `Held` from up to 8 goroutines and without the
  gate, while `LetGo` and steps change them in a hold of the gate. So `Held` takes that lock for the look-up alone. The other methods of
  `Sealed` need no lock, since what they read does not change until `End` or `GiveBack`. The point calls neither of the two before all
  its `Splice`, `Check` and `Edit` calls have ended.
- **A held block is never a nil slice.** `tree.Held` gives nil for a block that the caller does not have. But `Fetch` of `internal/block`
  can give nil for an empty block, and does so in an encrypted filesystem. So `Got` makes such a block an empty slice that is not nil, and
  the sets and `tree.Held` pass that on. No sound old block is empty, so `Missing` then gives its `*MalformedError`, and the call gets
  `vfs.ErrIO`. Without this rule, `Missing` would name the block at each look, until the call ends at its 30 s with `vfs.ErrJukebox`.
- **`LetGo` changes the charge** of the set that it judges, so it calls `Config.Charged` in its hold.
- **The number of moves belongs to `Sets`** and is under the gate. `Apply` adds one to it if the step gave a directory another `Parent`
  with `SetRecord`. The seal, the end of a point and the giving back do not change it, since they change no parent.
- **What `IsBelow` keeps in the `Need`:** the pair that it was asked for, the `Generation` of *d*, the number of moves, the ancestor that
  it has reached, what finds a loop (ADR 0065 §9), and the answer when the walk has ended. All of it has a fixed size and stays after
  `Drop`, so a call that asks for more room does not walk again from the target. For another pair, another `Generation` of *d*, or another
  number of moves, it begins again. A removed
  ancestor needs no look of its own, as §3 says. So an ancestor whose parent is no used directory is damage, and gives `vfs.ErrIO`.
- **The placer belongs to `Sets`.** It is not safe for concurrent use, so a lock of its own guards it, below the gate.
- **An error that is not of this package** comes unchanged from `Missing`, from `Codec.Judge` or from a look-up.

What the code of part P5a settled:

- The first live set has the number 1. A seal gives the next number to the new live set. After a giving back, the live set keeps its own
  number, which is the higher one. So a call that waits for a number is answered when a set with that number or a higher one is stored.
- `Counts` counts each changed chunk, each changed name and each object with a change.
- `Need.Charge` is what the step adds to the charge of the live set. What it takes out of the set does not lower it. It can be 0, and then
  the call needs no room. If the step lacked a block, it has only the old blocks that the step asked for so far, and the 195 KiB of a walk
  that has not ended. So it can rise and fall from one look to the next.
- A block of `Refs` is charged the length that the entry of its parent claims. The top node of a tree is charged as a full one, since the
  root does not say how many entries it has.
- The new nodes of a tree are charged from its places alone: the slots that the set changed, and, if it moved the end of the file, the last
  slot before the `Keep` of that set. A node of level 0 covers at least 1,638 slots and one of level 1 at least 1,024 × 1,638, so a set is
  charged one node for each such range with a place, and one of level 2. Each has the length that a file of that size can fill. A giving
  back joins the places of both sets.
- A block that both sets hold is charged to the sealed set. For a block of a directory, that is its length and 1 KiB, and the second list
  below says who pays the rest. A buffer that both sets have after a cut is charged to both.
- `End` takes no data chunk of `made` into the live set, since a later step fetches an old chunk when it needs one.
- `LetGo` judges at most 1,024 places in one hold, and marks what they need. The hold that judges the last places drops the rest. `Apply`
  marks what its step needs, so a step between two parts loses nothing. If a judgement fails, nothing is dropped. The caller finishes the
  list after each `End`, before it gives room and before the next seal. Else the held blocks could grow without a bound, and the charge
  would be too low. An `End` over an unfinished list loses nothing, since the new list has every block that the live set then holds.
- An error of `Missing` counts as an error of the step. The changes of a step that lacked a block or returned an error of its own are not
  judged.
- If `ctx` ends while a look waits for its place, `Look` returns its error. With a free place, `Look` does not look at `ctx`, and `Apply`
  gets none. So `internal/point` reads its clock in each run of `step`, as its list below says.
- `Apply` calls `Spend` one time if it changed something, and never else. After an `ErrAgain` of `Apply`, `Refs` can be empty.
- `ViewFile` of a file whose size no set has gives a `Keep` of `math.MaxUint64`. `Added` counts a chunk that both sets have two times.
- `Write` and `Resize` give `ErrInvalid` for a free record, for a directory and for a number that no object has. After that they give
  `tree.ErrTooLarge` for an end above the largest file. An empty `Write` is never refused for its offset (ADR 0007, Assumption 8).
- `Apply` gives its results in the order of `Look`: the error of the step if nothing is missing, then `ErrRoom`, then `ErrAgain`. A copy
  that is missing or no longer good counts as something missing. If the step could not run to its end, the need is that of what it asked
  for so far. Then `Apply` gives `ErrAgain` if the room is enough for that, and a later look gives `ErrRoom` if the whole step needs more.
  The call keeps its room after `ErrAgain`.
- Each call of a step is judged for itself. A `Write` of at least 1 byte changes the object, and so does a `Resize` to another size than
  that of the moment, whatever follows in the step. The set keeps only what the whole step leaves. This is simpler than a rule for the net
  effect. Its price is a record that the point makes again.

What the contract of part P5b settles:

**What a change is:**

- Each successful `SetRecord`, `Create`, `Free`, `Link` and `Unlink` is a change, also if it brings nothing new or a later call of the step
  takes it back.
- A set keeps the net of its names. An object that was made and freed in one set stays in it, with `IsFree`.
- A call judges a record with `Codec` and a stand-in tree, since a new object has no number and a symlink no target yet. At its end, a run
  judges each changed record once more with its number and its size. So no point fails on a record that a step could judge.

**Numbers:**

- A number that a failed point had sealed as new is not given out before the end of the next stored point.
- `Lost` gives nil for a block that is missing, damaged, malformed or newer, and that nothing but the number of a creation needs. The last
  block of the inode file is only a *hint*. A creation goes on without it after any error, a store failure included. When it was learned or
  could not be had, no creation asks for it until a restart. Until then, a creation that lacks it takes no number.
- `func (s *Sets) Avoid(n inode.Number)` is for a read that finds an entry with a free record. No creation gets that number until a
  restart. A step that looks up such an entry does the same, unless it freed the record itself.
- When the list of these numbers is full, new objects get numbers past every known block. Every number below that counts as avoided, so a
  running call that holds one takes another.
- `Free` teaches the placer the block of the object. A number that is no longer free when a run of `Create` looks at it is given up, and
  the call takes another one.
- If the place of a number is lost, the placer first forgets it, for a node with all blocks under it. The entry of the node in its parent
  says which blocks these are. 1,638 for a node of level 0, and 1,677,312 for one of level 1, are only the least numbers. A node covers
  more if blocks of zeros let ranges join, and fewer only at the end of the file. For the top node it is the whole file.
- The last block is taught at the first creation, and not at the mount. Block 0 is taught only when a creation in one of its directories or
  a removal in it reads it. That leaves at most 254 numbers unused for a time. Both replace the first duty of ADR 0065 §16 on the placer.
- If a creation makes the inode file longer, the last block before the old end is a place for the new nodes too, as the last slot of a file
  is. The old end is the one that the file has when the point of that set begins. For the live set, that is the end that the sealed set
  leaves. A block past the stored end in which the sealed set leaves no record in use does not count for it.

**The charge of directories:**

- What replaces an old block of a directory is charged for each set for whose changes `Missing` asked for the block, a neighbour of a join
  included. The old block is charged one time for both sets. The sealed set pays its length and 1 KiB. The rest is paid by the sealed set
  if it needs the block, and else by the live set. A set also pays 3 KiB for each split that its names add to a directory, since the next
  set can need one block more for each.
- **The order at the end of a point.** The point stops giving room just before `End`, with `SetSpace(0)`. After `End` it calls `LetGo` until
  it gives false. Then it gives room again, and only then can the next seal come. So no call gets room by a charge that is too low. `LetGo`
  judges every changed directory of the set that has the list, also if no block is left to drop. If a seal comes first all the same,
  `LetGo` must have ended before the first `Splice`.
- **The end of a point never raises the charge.** When the letting go has ended, the live set is charged at most what both sets were charged
  before `End`. So both sets are charged at most 2 × the *B* of the last moment at which a call got room, and so at most `--max-dirty`.
  After a giving back, one node of the inode file can come on top, 66,560 bytes. A call that needs more than *B*, and got room alone, is the
  other exception (§8). `Stored` can put *B* below what the sets have already. Then no call gets room until they are smaller. All this holds
  if no judgement of `LetGo` failed, and if no two directories of one root share a block. The lines below have both cases.
- **Why.** A new name adds 3 times its entry and 48 bytes to the leaf that the next set may need. It was charged 1 KiB, its own bytes and its
  entry, which is at least 685 bytes more. One more block costs the next set at most 2,660 bytes, and the split paid 3,072. This is an
  argument. Test 13 of §14 checks it, and found no charge above the limit over stored, failed and slow points (*To measure*).
- **The charge of a directory block is by block, and not by directory.** That is right as long as no two directories of one root share a
  block. In v0.3 that holds for each sound root: an entry has the number of its object, and each object has one entry, since `LINK` is
  refused (ADR 0061, D15). §8 says what a changed plain bucket can do.
- **After a judgement of `LetGo` that failed**, `LetGo` goes on with the next object. At the end it drops nothing. It then charges each held
  leaf and node that no good judgement asked for as if the set needed it. So the charge can be too high and never too low. The next `End`
  begins a new list. `LetGo` does not report the failure. The next step or point that judges that directory gives the error, but for a
  wrong hash, which only a step finds.
- **One hold of `LetGo` has a bound by bytes too.** It judges at most 8 names of a directory in one call of `Missing`. It ends after the call
  with which the directory blocks that were not judged before come to 512 KiB. So one hold judges less than 1 MiB of leaves for the first
  time, but for the neighbours of a join. To judge the names of a leaf is the slow part, since each needs its hash. The nodes of files need
  none, so for them the limit of 1,024 places is enough.

**The walk, and what the point gets:**

- **A step can move a directory only after it asked.** `SetRecord` gives `ErrInvalid` for a directory *n* with another `Parent` *p*, unless
  `IsBelow(p, n)` has given false in the same run. "Another" means another than the newest one, that of the step included. So one step can
  move one directory, to one new parent.
- **`IsBelow` gives `ErrInvalid` for a directory that the same run created**, as *d* and as *top*. Its parent comes from this run, and the
  next run can have another one without a move. So no parent that only the step has can come into an answer.
- **An answer stays good for the whole run.** After the move, the directory lies below its new parent, and not the other way round. So a
  second call for the same pair gives false again, and that is right.
- **A noted walk belongs to a directory and not to its number.** Another call can remove *d*, and a new directory can get the number. Its
  `Generation` shows that, and each run reads the record of *d* anyway. `Generation` of *top* need not be noted. If *d* is still the same
  directory, all directories above it are too, so a new one with the number *top* is not among them.
- **One duty is the caller's:** after each step, each directory but the root has a name in the directory that its `Parent` names. So a step
  that creates or moves a directory links it there. `internal/change` does not check it. If it holds, `Free` refuses every directory that
  is the `Parent` of another one, since the first one holds a name. So no ancestor of a directory in use loses its number. The backend of
  ADR 0069 keeps this duty, and its tests must check it.
- An ancestor whose parent is no used directory, and a loop, give a `*inode.RecordError` with `RuleParent`.
- `IsBelow` reads the records of the directory and of the one that moves in each run, and their blocks are blocks of the change. The length
  of each block of the walk is compared as soon as a look has it.
- `Files` has each new file and symlink. `Dirs` has only directories with a changed name. Neither has a freed object, which keeps no names
  and no data. The tree of a new object begins with the zero root.
- **A hold of `ViewDir` is not bounded by `most`.** It also looks at each changed name that is again as in the stored root, because the live
  set took back what the sealed set changed. The hold is shared. But a step that waits for its exclusive hold also makes later reads wait.
  One measurement gave 11 ms for 60,000 such names in each set, which is about 120 MiB of charge. `--max-dirty` bounds their number.
- The live totals for `FSSTAT` are in ADR 0069 §9.

#### `internal/point`

```go
// ErrInvalid is the result for an argument or a call that breaks a contract.
var ErrInvalid = errors.New("invalid argument")

// Config is what the points of a mount need.
type Config struct {
	Store    Store       // §15
	Blocks   tree.Blocks // every fetch goes through it, and every name comes from it
	Hasher   dir.Hasher
	MaxChunk uint32
	MaxDirty int64         // --max-dirty. New refuses less than budget.LeastMaxDirty(MaxChunk)
	Interval time.Duration // --commit-interval. 0 is 5 s, and New refuses a negative one
	ReadOnly bool

	// Permit is sunrpc.TakePermit; nil for none.
	Permit func(ctx context.Context, bulk bool) error

	Clock Clock // nil for that of the system
	Log   *slog.Logger
}

// Clock is a clock that a test can move.
//
// Its methods run also under the gate of the sets, so they may take only a lock of their
// own.
type Clock interface {
	Now() time.Time
	After(d time.Duration) <-chan time.Time
}

// New starts the point, which runs until Stop. The stored root is Store.Durable.
//
// Its only error is ErrInvalid: for a nil Store, Blocks, Hasher or Log, for an Interval, a MaxChunk or a
// MaxDirty that is refused, and for a durable root that no filesystem can have. Then nothing runs,
// Watch was not called, and the caller closes the Store. After nil, Stop closes it.
//
// New does not read the first root directory. The caller has done that (ADR 0067 §7).
func New(c Config) (*Points, error)

// Points is the consistency points of one mount. All its methods can run at the same time.
type Points struct{ /* unexported */ }

// Call says what the caller is about to do.
type Call struct {
	Room       int64 // a first guess of what the step needs. 0 is right for a call that does not know, or that can end without a change
	Bulk       bool  // a WRITE with UNSTABLE
	Waits      bool  // the caller will call Wait. While the store fails, such a call is held before its change (§9)
	Repeatable bool  // the client can send it again after its change, as a stable WRITE (§9)
}

// Enter waits for the permit, the gate and the room, and starts the clock of the call. It holds no
// lock when it returns. The clock ends after 30 s, or with ctx, and then no Step changes anything.
//
// A call has one Pass at a time, since a second Enter could wait for the room of the first.
//
// After an error there is no Pass, and nothing to give back. Every error matches a vfs.Status. It is
// vfs.ErrROFS if the mount is read-only or stores nothing more. It is vfs.ErrJukebox if the mount is
// closed, if no permit comes in 1 s, or if the clock ends first.
func (p *Points) Enter(ctx context.Context, c Call) (*Pass, error)

// Pass is one call that can change something. One goroutine uses it.
type Pass struct{ /* unexported */ }

// LockMoves says that the step moves a directory to another parent. It takes no lock and does not wait.
// Each later Step of this Pass then has the move lock (§2) while it looks and changes.
//
// The caller must call it before a Step that makes such a move, and nothing here checks that. If only
// the step finds out, it returns an error of its own. The caller then calls LockMoves, and Step again.
func (a *Pass) LockMoves()

// Step makes the change by §3. step can run many times, and changes something only in its last run.
// After LockMoves it takes the move lock before its first look, gives it back before each wait for
// room or for the store, and has given it back when it returns. After an error, Step can be called again.
// After nil it cannot: one Pass makes one change. That change is in memory, and Wait says when it is
// durable.
//
// step runs in the hold of a lock. So it takes no lock, waits for nothing, and calls no method of Points
// or of Sets. It asks its policy in each run, and keeps no result of an earlier run.
//
// Every error matches a vfs.Status. An error of step that matches one comes back as it is, and errors.Is
// finds every other one.
//
// The caller has one duty that nothing here checks. After each step, each directory but the root has a
// name in the directory that its Parent names. So a step that creates or moves a directory links it
// there. Else a later move can make a loop.
func (a *Pass) Step(step func(*change.Step) error) (Ticket, error)

// End gives back the room. A second call does nothing. Every Pass needs it, before Wait, and also after
// an error of Step. No Step can follow it.
func (a *Pass) End()

// Ticket is what a call waits for. The zero Ticket waits for nothing.
type Ticket struct{ /* unexported */ }

// Wait returns nil only if the step is durable.
//
// An error does not undo the change, and a later point can still store it. The error is vfs.ErrIO if 2
// minutes have passed since Enter began, if ctx has ended, or if the mount is closed. For a Repeatable
// call it is vfs.ErrJukebox in these three cases. While the mount is Diverged or Halted, it is
// vfs.ErrIO for every call, and no point comes any more. After Stop such a mount is closed too, and the
// rule for a closed mount holds.
func (p *Points) Wait(ctx context.Context, t Ticket) error

// Flush is COMMIT: it waits for all that the sets have now.
//
// In a mount that is Diverged or Halted it returns vfs.ErrIO, also if no change is left. It returns
// vfs.ErrJukebox if the mount is closed, if no permit comes in 1 s, if ctx ends, or after 2 minutes.
func (p *Points) Flush(ctx context.Context) error

// Sets is for views, for Totals, and for Avoid when a read finds a name whose record is free. Nobody else calls
// its other methods.
func (p *Points) Sets() *change.Sets

// Mutable is true in Writable alone. ACCESS asks it. The mode can change right after it, so only Enter
// and Step decide about a change.
func (p *Points) Mutable() bool

// Stop makes the last point (§6), and closes the Store. Every Points needs it, also one whose mount has
// ended. Before it, the caller gives the running calls up to 10 s (ADR 0033 §6).
//
// Stop tries again until every change is stored, ctx has ended, or the mount has ended. So ctx needs a
// deadline, which is 60 s (O7). Stop returns later than that if a call of the Store does not hear the
// end of its ctx.
//
// It returns an error if something is not known to be stored, and the error of Store.Close too. After
// it, each change gets vfs.ErrJukebox. A second call returns what the first did.
func (p *Points) Stop(ctx context.Context) error
```

- **The clock of a call** starts in `Enter` or in `Flush`, and the `Ticket` carries it. If `ctx` ends first, that counts as the end of the
  clock.
- **Each error matches a `vfs.Status`** by `errors.As`, and names its cause. If `step` returns an error that matches one, `Step` returns it
  unchanged. Else `Step` adds that of the table above. For the other errors:

| Error | Status |
|---|---|
| A lost block, a damaged or newer record, `inode.ErrNoGrowth`, and everything that no other row has | `vfs.ErrIO` |
| Another failure of a fetch, and the end of the clock or of `ctx` before the change | `vfs.ErrJukebox` |
| `inode.ErrFull`, `dir.ErrFull`, `dir.ErrTooDeep` | `vfs.ErrNoSpc` |
| `inode.ErrTooMany` | `vfs.ErrMLink` |
| `tree.ErrTooLarge` | `vfs.ErrFBig` |
| `ErrInvalid` of `change`, `dir`, `inode`, `tree`, `block` and of this package, and from part P7b of ADR 0069 on `block.ErrFault`. That is a fault of strata, and is logged | `vfs.ErrIO` |

`StatusOf` and `Fault` give this table to the reads of `internal/bucketfs` (ADR 0069 §5, §9). So a read and a change get the same status for the
same error.

- **A second `Enter`** while the call has a `Pass` could wait for its own room. So a call has one `Pass` at a time.
- **`step` takes no lock and waits for nothing.** It asks its policy in each run (ADR 0032).
- **How a `RENAME` gets the move lock.** Only a look-up shows that it moves a directory to another parent. So its `step` then returns an
  error of the caller's own, unless `LockMoves` was called. `errors.Is` still finds that error in what `Step` returns. The caller calls
  `LockMoves`, and then `Step` again. The first `Step` has changed nothing, and the call keeps its room and its clock. After `LockMoves`,
  its `step` asks `IsBelow` whether the target lies below the directory that moves.
- **While a call waits for the move lock** it has its room, and no place among the 8 first looks. At its first wait, and after a new
  request for room, it has no fetched block. After a fetch it keeps what it has fetched, since it would else never get on. Its room covers
  those blocks. The wait ends with the clock of the call at the latest.

What the contract of part P6a settles:

**What P6a has.** `Enter`, `LockMoves`, `Step`, `End`, `Sets`, the types of §15, and steps 1 to 3 of §4. `New`, `Wait`, `Flush`, `Mutable` and
`Stop` came with P6c. Before that nobody outside the package could make a `Points`, so nothing could use it without the gate of §10. Inside the
package there are two functions for the later parts:

```go
// newPoints makes the sets and the budget on Store.Durable, and starts nothing. wake is nil for none. It
// says that a call waits for room and that a point can help. It is a hint and no count: it can come while
// the live set is empty, while a point runs, and while no call gets room (§4). It is called in the
// goroutine of a call, which holds no lock, and must not wait.
func newPoints(c Config, wake func()) (*Points, error)

// build is steps 2 and 3 of §4 for a set that Sets.Seal gave. It stores nothing and changes no set.
func (p *Points) build(ctx context.Context, z *change.Sealed) (built, error)

// built is what a point has to store.
type built struct {
	root   inode.FileRecord // the new root
	change uint64           // Sealed.Counter
	blocks []tree.Block     // all new blocks, children first, each Ref once
}
```

`New` is `newPoints`, then `Store.Watch`, then the start of the point. `newPoints` returns `ErrInvalid` for a nil `Store`, `Blocks`,
`Hasher` or `Log`, and for a `MaxChunk` or a `MaxDirty` that `tree.DataLayout` or `budget.New` refuses. It calls `Store.Durable` once and no
other method of `Store`. It does not look at `Interval`. `ReadOnly` only sets the first mode, which came with P6c.

**What wakes a point for a call that waits for room.** `wake` is called at two places:

- **By `Budget.Take`**, once for each call that begins to wait, when it is in the line. This is `budget.Config.Waits`.
- **By `Step`**, after an `Apply` that changed something, if a call waits in the line by then.

The first alone is not enough. A call can begin to wait because of the rooms of others, while the live set is empty. There is nothing to
seal then. Later one of the others changes something, and the live set is what the call waits for. With both places, one of them always
comes after both facts: the call is in the line, and the live set is not empty.

P6c starts a point for it by one rule. A point starts if all four hold:

- no point runs,
- no pause of §5 runs (*The next try*),
- a call waits for room,
- the live set is not empty.

It asks that after each `wake`, after each end of a point, when calls get room again, and at the end of each pause. So a `wake` during a
point or a pause is not lost. Without the second condition, a store that refuses at once would get one point after the other without a pause.

**How much room a call asks for:**

- **`Enter` takes the guess.** It takes at most the least *B*, also if the guess is higher. For a guess of 0 or less it takes nothing. So
  a call that the sets can answer gets its answer without room (§8).
- **After `ErrRoom`, the need can be whole or not.** It seems whole if `Refs` names no block but data chunks. Then the look has mostly judged
  the whole change, and `Charge` has the old chunks already. Else the call has not seen all that it needs, and `Charge` can still grow.
- **If the need seems whole, the call asks for exactly `Charge`.** A `Pass` does that at most two times.
  - **One time is not enough.** `Charge` counts only what the live set does not pay yet. If a call waits for its exact room and a seal comes,
    the live set is new and pays for nothing. So the room is too small as soon as the call has it. The second exact request is for the full
    need, which is mostly small.
  - **No bound at all would be wrong.** `Refs` is no proof: a walk that has no answer, or a creation that lost its number, also ends a look
    before it is judged.
- **Else it asks for the larger of `Charge` and a step.** The step is twice the last room, at least 2 MiB, and at most the least *B*.
- **Each request is larger than the one before**, since `ErrRoom` says that `Charge` is above the room.
- **Up to the least *B* the number of requests is small.** With chunks of up to 1 MiB, the steps are 2, 4 and 5 MiB. So there are at most
  six requests: a guess, two exact ones and three steps. Chunks of 16 MiB have at most six steps, and chunks of 32 MiB seven (derived).
- **In practice** (derived, for a `Call.Room` of 0):
  - A call whose blocks the sets have asks once, or twice if a seal came while it waited.
  - A cold `CREATE` asks once, for 2 MiB.
  - A cold `WRITE` over parts of two stored chunks of 1 MiB asks for 2 MiB and then for 4 MiB. Its look learns of both chunks before it has
    the node of the file, so the need is above 2 MiB and does not seem whole yet. The guess below avoids that.
  - An exact request helps such a `WRITE` only if the sets have the node already, or if the file has one chunk.
- **Above the least *B* there is no such bound.** Only names with chosen hashes need that much. Such a call asks for `Charge` each time that it
  learns of more, until its clock ends.
- **Nothing is charged for it.** A room goes back at the change, and the sets are charged what the step needs. The price is that fewer cold
  calls fetch at once. With rooms of 2 MiB there are two with the least *B* of 5 MiB, and 64 with a *B* of 128 MiB. A larger room leaves
  fewer places.

**How long a call waits for room.** Only the 30 s bound it. Each request goes to the end of the line, and nobody passes the first call there
(§8).

- **The first call in the line** waits at most until the calls with a room have ended, the running point has ended, and the next seal has
  emptied the live set. That holds while the store answers. With a *B* that follows the store, a point is about 12 s.
- **A call behind others** can wait for more than one point. While *B* is the least one, each request of about *B* ahead of it takes a point
  for itself.
- **After 30 s** the call gets `vfs.ErrJukebox`, has changed nothing, and the client sends it again (§9). It then begins at the end of the line.
- **Large calls at the least *B* are the limit that stays.** The numbers are for chunks of up to 1 MiB and a *B* of 5 MiB:
  - **A request of 4 MiB** needs a live set of at most 1 MiB and no other large room. So a cold call that needs more than about 2 MiB can wait
    for a point, also if less would have fitted. Until it has its room, nobody behind it gets any.
  - **The last step asks for the whole least *B*.** It needs an empty live set and no other room, and while the call fetches, nobody else gets
    room. A call comes to that if it needs more than 4 MiB, or if a room of more than 2.5 MiB was too small.
  - **The usual case** is a `RENAME` between two very large directories. It needs up to 4.9 of the 5 MiB (§8), so an exact request would hardly
    be better.
- **On a slow link that is felt.** The rates are derived:

| Chunks of up to | One full point takes longer than 30 s below | Two full points take longer than 30 s below |
|---|---|---|
| 1 MiB | 1.4 Mbit/s | 2.8 Mbit/s |
| 16 MiB | 9.8 Mbit/s | 19.6 Mbit/s |
| 32 MiB | 19 Mbit/s | 37.5 Mbit/s |

- **What the rates mean.** Below the first rate, any call that finds full sets can get `vfs.ErrJukebox` several times before it succeeds.
  Below the second rate, a call behind another large one can, if both sets are full. With more large calls ahead of it there is no fixed
  rate, since *B* leaves its least value only from about 7 Mbit/s, with chunks of up to 1 MiB. Nothing is lost by that.
- **A good guess for a `WRITE`** is the whole length of each chunk that it touches and 512 KiB. That is never above the least *B*. ADR 0069 §7
  uses it, with the bookkeeping of the last bullet below. The guess matters: without it, the common `WRITE` over parts of two chunks asks for 4 MiB, as above. Derived, for chunks of 1 MiB
  and 10^8 files:
  - **It covers** the cold `WRITE` over parts of two chunks in a file of up to about 1 TiB. The other blocks need about 430 KiB for a file of
    100 GiB, and about 490 KiB for one of 1 TiB: 286 for the inode file, 130 for one node of level 0, and the rest for the top node and the
    bookkeeping.
  - **It does not cover** a file well above 1 TiB, nor two chunks under two different nodes of level 0. Those need 130 KiB more. The second
    case is about 1 of 1,638 such writes. The next request of such a `WRITE` is for the whole least *B*.
  - **With small chunks** the bookkeeping counts too: 1 KiB for each chunk that the `WRITE` touches. A tree with one level more needs 130 KiB
    more. ADR 0069 §7 adds the 1 KiB to the guess, and accepts a second request for the deeper tree.

**The order in `Step`**, which begins again at 1 after each wait:

1. After `LockMoves`, take the move lock, if the call does not have it. The wait ends with the clock.
2. `Look`, with the size of the room. After nil, `Apply` in the same hold of the move lock.
3. After `ErrRoom` from either: read `Refs` and `Charge`, which say how much to ask for. Then `Drop`, give back the move lock, give back the
   room, and only then take the next room.
4. After `ErrAgain` from either, with blocks in `Refs`: give back the move lock, and fetch them, at most 8 at once. A failed fetch does not
   cancel the others. When all fetches have ended, hand over each block with `Got`, and then each failure with `Lost`, in the order of
   `Refs`. The first error of `Lost` ends the step. If `Refs` is empty, look again at once and keep the move lock.
5. After any other error: `Drop`, give back the move lock, and return. The room stays until `End`, so the next `Step` has it.
6. After nil from `Apply`: give back the move lock, and give back a room that `Apply` did not spend. If `Apply` changed something and
   `Budget.Waiting` is above 0, call `wake`.

- **The clock is read in each run of `step`**, in the hold of the gate and before the caller's function. So no change comes after 30 s, also
  if the call has waited for the gate. The clock has ended when 30 s have passed. So the methods of `Clock` take no lock but one of their own.
  There is no check just before `Look` or `Apply`. So a call whose clock has ended can still take a place among the first looks, or the gate,
  for a moment. Then it gets its error, and nothing has changed.
- **The errors of the clock:** the error of `Step` or `Enter` matches `context.DeadlineExceeded` if the clock has ended, and the error of the
  caller's `ctx` if that has ended. Whether a failed fetch is an end of the clock is decided by the clock and `ctx` themselves, since a timeout
  of the store matches the same error.
- **`Enter` waits for the permit at most 1 s.** Every error of `Config.Permit` gives `vfs.ErrJukebox`. After an error `Enter` returns no
  `Pass`, and has kept no room.
- **`Enter` makes the timers first**, in the goroutine of the caller: `Now`, then `After` for the 30 s, then `After` for the 1 s if there is
  a `Permit`, and only then `Permit`. A `Pass` makes no timer later. So a test can move its clock as soon as it sees any of these waits.
- **The gate of §10 came in three places with P6c:** in `Enter` between the permit and the room, before each first `Look` of a try, and in
  the run of `step` that `Apply` makes, beside the check of the clock. The first two are checks of their own. The one before
  `Look` cannot move into the run of `step`: there the call has locks, and a call that is held waits without any, the move lock included (§2).
- **The `Ticket`** has the number that `Apply` gave, the start of the clock, and `Repeatable`. For the number 0 it is the zero `Ticket`.
- **After a `Step` that gave nil, and after `End`,** `Step` gives `vfs.ErrIO` with `ErrInvalid` of this package, does not run the caller's
  function, and logs the Error line below. `End` drops what the call has, and gives the room back. No goroutine of a call outlives `End`, or
  an `Enter` that failed.
- **A panic of `step`** goes on to the caller. The move lock is back by then, the call has let go of its blocks, and `End` gives back the room.

**Steps 2 and 3 of §4:**

- **Files and directories are in one pass**, although §4 names the files first. No directory needs a result of a file.
- **That pass makes the new contents and the new record of an object**, for 8 objects at once. So the point never keeps the old record of each
  object beside the new one. That would use up the margin in the charge of a changed record (§8). The old records of one block of the inode
  file are read with one `ReadBlock`, and at most 9 such blocks are in memory at once.
- **The lists of `Records`, `Files` and `Dirs` go before `Edit`.** Nothing may refer to them any more when `Edit` makes its blocks of 64 KiB.
  Only the new records and the new blocks stay. §8 says why.
- **The state of the stored record decides**, and `IsNew` must agree with it:

| `IsFree` | The stored record | The new one |
|---|---|---|
| true | used | `Codec.Release` |
| true | free | A zero `Raw`: the set made the object and freed it. `Edit` gives the same without it, so it can also be left out |
| false | used | `Codec.Change`. The attributes are those of the set if `HasRecord`, else the stored ones. `Tree` and `Dir` are the stored ones, or the new ones if the object is in `Files` or in `Dirs` |
| false | free | `Codec.Allocate`, with the attributes of the set. `Tree` and `Dir` begin as zero. Without `HasRecord` it is a fault |

- **Then `File.Edit`, `Splice` and `Check` of the inode file.** `Edit` can find that nothing changes. The root is then the old one, there is no
  block, and the point is stored all the same.
- **The list of blocks** has those of the objects by ascending number, and then those of the inode file. A `Ref` that comes twice stays at its
  first place. So the list is the same at each try, and children stay first.
- **Every fetch goes to the sealed set first.** For a block that is not held, the point logs a Warn, one time for each block, and fetches it
  through `Config.Blocks`.
- **What an error of `build` says:**

| The error | What it means (§5) |
|---|---|
| `ctx.Err()` as it is | `ctx` has ended. No fault was found |
| Matches a `*faultError` with `errors.As` | A fault of strata, or a lost block. The mount becomes `Halted`. It has a number, as below, and the cause |
| Any other | A store failure of a fetch. The point is tried again |

- **The number of a fault** is 0 if a block or a node of the inode file cannot be read or is wrong, in the pass over the objects too. It is
  also 0 for all that `Edit`, `Splice` and `Check` of the inode file find. A fault in one record, or in the contents of one object, has the
  number of that object. A fault in one record is a damaged or newer one, a change that `Codec` refuses, or an `IsNew` that does not agree.
- **`build` looks at `ctx` itself:** before each object, before `Edit`, and before the last `Splice`. The packages below look at it only in a
  fetch, and a sound set needs none. If `ctx` ends after the last look, `build` can still succeed.
- **After the first error no new object starts**, and `build` returns when those that run have ended. An error in one object does not cancel
  the others: each gets the `ctx` of `build` itself. `tree.Each` gives the 8 at once, for the objects and for the fetches of a step. It
  cancels the others if its callback returns an error. So the callback notes the error of its object in a place of its own and returns nil.
  In `build` it first looks whether an error was noted, and then starts nothing.
- **Which error counts.** Of all that `build` has found by then, a fault counts first, then the end of `ctx`, then a store failure. Before
  `build` returns a store failure it looks at `ctx` once more. If `ctx` has ended, the error is `ctx.Err()`. Of several faults the lowest
  number counts, so one of the inode file comes first. If two objects have a fault, it can depend on the timing which of them was found.
- **A panic** goes on in the goroutine that called `build`.

**What is logged.** Neither line has a name of a file or the text of a store:

| When | Level | Message | Attributes |
|---|---|---|---|
| `Lost` gives nil for a block | Warn | `a creation goes on without a block of the inode file that could not be read` | `block`, `reason` |
| A step gives an `ErrInvalid` of the table above. From part P7b of ADR 0069 on, also a `block.ErrFault` | Error | `a call broke a contract inside strata and changed nothing` | `err`. For `block.ErrFault` it is `block: a fetch failed inside strata` |
| A point needs a block that is not held | Warn | `a consistency point fetches a block that it should hold` | `block`, `kind`, `set` |

`block` is the key, and `set` the number of the set. `reason` is `missing`, `damaged`, `malformed`, `newer` or `store failure`. From part P7b of
ADR 0069 on it can also be `fault`, for `block.ErrFault`. `build` does not log the error that it returns. Whoever ends the mount for it does that once (§10).

What the contract of part P6b settles:

**What P6b has.** `NewBucket`, steps 4 to 6 of §4, the end of a doubt and the giving back. `newPoints` keeps `Config.Store` in the field
`store` of `Points`, and still calls no method of it but `Durable`. P6b has no goroutine that runs points, no trigger, no pause, no timer and
no machine. They came with P6c, and so did the way to make a `Points` outside the package. Its first user came with part P7c of ADR 0069.

**The functions for P6c**, in `internal/point/run.go`:

```go
// outcome says how a try to store a point has ended (§15). It is a result, and nothing keeps it as a state.
type outcome uint8

const (
	outcomeStored    outcome = iota + 1
	outcomeNotStored         // the set goes back, and a new point is tried
	outcomeInDoubt           // settle comes next
	outcomeDiverged          // the mount becomes Diverged
	outcomeFault             // the mount becomes Halted
)

// pointRun is one sealed set on its way into the store. One goroutine at a time uses it.
type pointRun struct {
	set    *change.Sealed
	built  built  // zero after every outcome but outcomeStored and outcomeInDoubt
	report Report // for Budget.Stored, the sum of both reports. It is zero if the point gives no measure for B
}

// advance is steps 2 to 5 of §4 for r.set, which Sets.Seal gave: build, Put and Swap. It changes no set.
// The error is nil for outcomeStored alone.
func (p *Points) advance(ctx context.Context, r *pointRun) (outcome, error)

// settle tries once to end the doubt in which advance has left r. It changes no set. The error is nil for
// outcomeStored alone.
func (p *Points) settle(ctx context.Context, r *pointRun) (outcome, error)

// end is the hold of step 6 of §4 after outcomeStored, and the giving back after outcomeNotStored. From
// then on no call gets room until letGo has returned. After any other outcome it does nothing.
func (p *Points) end(r *pointRun, o outcome)

// letGo lets go of what the live set does not need, and then calls get room again. It comes after each
// end that did something.
func (p *Points) letGo()
```

`outcome` has a `String` method: `stored`, `not stored`, `in doubt`, `diverged`, `fault`, and `outcome(n)` for any other value.

**One point**, as P6c drives it: `Sets.Seal`, `advance`, then `settle` until the outcome is no longer in doubt, then `end`, then the answers to
the calls that waited, and then `letGo`. The next seal comes after `letGo`. `end` and `letGo` are two functions so that the answers can come
between them (§4, step 6).

**`advance`, step by step:**

1. `build`. A `*faultError` is `outcomeFault`. Any other error is `outcomeNotStored`.
2. `Store.Put` with `built.blocks`, also if that is empty.
3. A look at `ctx`. If it has ended, the outcome is `outcomeNotStored` with `ctx.Err()`, and `Swap` is not called.
4. `Store.Swap` with `built.root` and `built.change`, also if there was no block and if the root is the old one.

- **What an error means.** The first row that matches counts. `P` is `Put`, `S` is `Swap`, and `D` is `Settle`:

| The error matches | From | The outcome |
|---|---|---|
| `volume.ErrDiverged` | P, S, D | `outcomeDiverged` |
| `volume.ErrInDoubt` | S, D | `outcomeInDoubt` |
| `volume.ErrNotStored` | S | `outcomeNotStored` |
| `block.ErrInvalid`, `block.ErrChanged` | P | `outcomeFault` |
| Any other, `block.ErrClosed` and the end of `ctx` included | P | `outcomeNotStored` |
| Any other, `volume.ErrNoEpoch` and `volume.ErrInvalid` included | S, D | `outcomeFault` |

- **The error comes back as it is**, so that P6c can log it and give it to `Diverge` or `Fault`.
- **`settle` calls `Store.Settle` once.** After nil it compares both values of `Durable` with `built.root` and `built.change` (§5). If both are
  equal, the outcome is `outcomeStored`. Else it is `outcomeNotStored`, with an error of this package. The report stays zero, so the point gives
  no measure for *B* (§15).
- **What `r` keeps.** After `outcomeStored`, `end` needs the new blocks. In doubt, a later `end` can need them. After every other outcome `r`
  lets go of them at once. A mount that is `Halted` or `Diverged` goes on, and needs only its sets.
- **A panic** in `build` or in a method of `Store` goes on to the caller of `advance` or `settle`. The set is still sealed then.

**`end` and `letGo`, step by step:**

1. `end` calls `Budget.SetSpace(0)`. After that, no call gets room.
2. After `outcomeStored`: `Sets.End` with the new root and the new blocks, and then `Budget.Stored` with the report. After `outcomeNotStored`:
   `Sets.GiveBack`.
3. `end` lets go of the set and of all blocks in `r`. So no chunk of the point is kept while the letting go runs.
4. `letGo` calls `Sets.LetGo` until it gives false, also after a giving back. There the first call gives false, since the letting go of the
   point before had ended before the seal.
5. `letGo` calls `Budget.SetSpace(math.MaxInt64)`.

- **No room between 1 and 5.** That took up to 34.4 ms after a full set, on one machine (*To measure*). A call that has its room already goes on,
  between any two holds of the gate.
- **None of the two takes a `ctx`.** They make no request, and a half end is of no use to anybody.
- **ADR 0074 joins its own number** with these two calls of `SetSpace` (*`internal/budget`* above).

**The locks.** `advance` and `settle` take no lock that a call of a client needs, since the methods of `Sealed` need none. `end` and `letGo`
take the gate only inside `Sets`, exclusively, one time for each call of `End`, `GiveBack` and `LetGo`. The point lock is held from `Sets.Seal`
until `letGo` has returned, and around each `settle`. It came with P6c, as the driver. A test without a driver runs one function at a time.

**`Put` of the bucket**, in `internal/point/bucket.go`:

- **At most 32 calls of `Layer.Store` run at once**, each in a goroutine of `Put` and none in that of the caller. They start in the order of
  the list. The number is a constant beside `Put`. The block layer has the same number of slots (ADR 0063 §13), and bounds the memory.
- **After the first error, no new one starts.** Those that run are not cancelled. A block that they store is known to the block layer, so the
  next point skips it. `Put` returns when all of them have ended. That can take the four tries of a `PUT`, about 2 minutes on a store that hangs
  (§9). The health is `Failing` after 30 s anyway.
- **It looks at `ctx` before each start.** The running ones have the same `ctx`, so they end soon after it. If `ctx` ends after the last block
  is stored, `Put` still gives nil, and `advance` looks once more.
- **nil means that `Layer.Store` gave nil for every block.** An upload that ends without a result, by `runtime.Goexit`, is an error of this
  package.
- **Which error counts:** first `block.ErrInvalid` or `block.ErrChanged`, then `ctx.Err()` as it is if `ctx` has ended, and else the first one
  that came. The one that comes first of several can depend on the timing.
- **A panic of an upload** stops new starts. When all have ended, it goes on in the goroutine that called `Put`, before any error.
- **An empty list** gives nil and a report with `Sent` 0, and makes no request.

**What `NewBucket` gives for the other methods:**

| Method | What it does |
|---|---|
| `Durable` | `Info().Active` and `Info().Change` of one call of `Volume.Info` |
| `Swap` | `Volume.Swap`. Its error comes back as it is |
| `Settle`, `Refresh` | Those of `Volume` |
| `Watch` | Nothing. It never calls the `Listener` |
| `Quiet` | `Layer.StopPrefetch` |
| `Close` | `Layer.Close`, which cancels what runs and returns when it has ended. It gives nil, and does not look at `ctx` |

Both arguments of `NewBucket` must be there, on one bucket, and the layer must have the `Sealer` of the volume. `NewBucket` makes no request and
does not check that.

**The report:**

- **`Sent` of `Put`** is what `Data.PutBytes` and `Meta.PutBytes` of `Layer.Stats` grew by during the call. That counts bodies as they were sent
  and no block that was skipped. It is right because only `Put` calls `Layer.Store`, and one `Put` runs at a time.
- **`Sent` of `Swap`** is 0. So a point that uploaded nothing gives no measure for *B*, since `Budget.Stored` ignores 0 bytes.
- **`Took`** is the time of the whole call, by the monotonic clock of the system and not by `Config.Clock`. That of `Swap` has a settling read in
  it, if there was one.
- **After an error** the report is zero.

**A point after a failed one:**

- It builds everything again from the stored root, with the changes of both sets. Most of its data chunks are the same, and so are the metadata
  blocks if no change came since.
- The block layer skips what it has stored, so only the rest is sent. `Sent` has only that rest. *B* follows it, as §8 says of skipped blocks.
- `Durable` does not move after `ErrNotStored`, but for an `Earlier`. Then it has the older attempt, and the stored root of `Sets` stays. The next
  `Swap` makes them equal again.

**Where `ctx` can end:**

| In | What comes out |
|---|---|
| `build` | `outcomeNotStored` with `ctx.Err()`, but a fault counts first |
| `Put`, or before `Swap` | `outcomeNotStored`. Nothing in the bucket names the new blocks |
| `Swap`, before its write | `outcomeNotStored`: `volume.ErrNotStored` beside `ctx.Err()` |
| `Swap`, during its write | Mostly `outcomeInDoubt`, since the read that would settle it has the same `ctx`. `settle` then needs another one |
| `settle` | `outcomeInDoubt` |

**What is logged.** P6b adds no line. `internal/volume` logs each verdict on `fsinfo` itself. P6c logs each failed point one time, with the error
in the attribute `err` and never in the message. The text of a `*block.Error` has the key and the kind. What the store said is cleaned and cut
in `internal/store` (ADR 0037), and the handler of the log quotes each value. No name of a file is in any of it.

**The memory of `Put`.** The list of blocks and the blocks are in the charge (§8). Beside that, each running `Store` has a copy of its plaintext
and one body, and a block that has not started has nothing. So `Put` needs at most 32 × 2 bodies, whatever the length of the list is. That is the
row *The copies for encryption, compression and upload* of §8. The block cache keeps stored blocks in its own budget.

**What each rule stands for in `ConsistencyPoint.tla`:**

| In the code | The action | The rule or the property |
|---|---|---|
| `Put` | `StoreBlock` | |
| `Swap` only after `Put` gave nil | `Swap` | `StoreBeforeSwap`, `RootIsStored` |
| The outcomes of `advance` | The outcomes of `Swap`. `outcomeFault` has none | |
| `settle`, with the comparison of root and counter | `Settle` | `StoredIsOneState`, `AnsweredIsDurable` |
| `end` after `outcomeStored` | `End` | `EndKeepsBlocks` |
| `letGo` | `LetGo` | `LetGoInOneHold`, `HeldIsEnough` |
| `end` after `outcomeNotStored` | `GiveBack` | `NothingForgotten` |

The model did not change. It has no fault of strata, so nothing there stands for `outcomeFault`. The rows of `docs/tla/trace.tsv` came right
after P6c (§11).

What the contract of part P6c settles:

**What P6c has.** `New`, `Wait`, `Flush`, `Mutable`, `Stop`, the three machines and the gate of §10, what starts a point, the pauses, the
doubts, `Refresh`, and the end of a mount. `internal/volume` gets the change for a read that was cut off (§9).

- **`New`** is `newPoints`, then `Store.Watch`, then the start of one goroutine, the *driver*. It makes no request.
- **`Interval`** of 0 means 5 s, as the flag does (ADR 0009). Below 0, `New` returns `ErrInvalid`. It judges that first.
- **After an error of `New`** nothing runs, and `Watch` was not called. The caller closes the `Store`.
- **`newPoints` still starts nothing.** It also makes the three machines. The mode begins as `ReadOnly` if `Config.ReadOnly` is set, and else as
  `Writable`. The phase begins as `Idle`, and the health as `Answering`.

| File | What it has |
|---|---|
| `mode.go`, `phase.go`, `health.go`, `gate.go` | The machines and the gate, as §10 names them |
| `mount.go` | `Points.mu` and what is done under it: the events, the end of a mount, the answers, and `Space` |
| `wait.go` | `Wait`, `Flush`, `Mutable`, and the wait of a call that the gate holds |
| `driver.go` | `New`, `Stop`, the driver, and the pauses |
| `refresh.go` | The idle `Refresh`, a doubt without a sealed set, and the view of a read-only mount |

**The functions inside the package:**

```go
// endMount ends the mount for err, if it is still Writable. It becomes Diverged if err matches volume.ErrDiverged, and
// else Halted. A later end does nothing (§10). It does not wait.
func (p *Points) endMount(err error)

// firePhase fires one event of the phase, and says whether it did. In Stopped it fires nothing. An event that the table
// refuses is a fault of strata, and ends the mount.
func (p *Points) firePhase(on phaseEvent) bool

// fireHealth fires one event of the health, if the mount is Writable. If the store answers again, it wakes the calls that
// are held. An event that the table refuses ends the mount, as for the phase.
func (p *Points) fireHealth(on healthEvent)

// answer says that every set up to this number is durable, and wakes the calls that wait.
func (p *Points) answer(number uint64)

// shut is the end of a clean stop. One hold fires Stop of the phase, if that is not Stopped, and Close of the mode.
func (p *Points) shut()

// callsWait is how many calls are in Wait or in Flush, or are held by the gate. A call that waits for room is not in it.
func (p *Points) callsWait() int

// isWanted says whether a call has asked for a set that is not durable yet.
func (p *Points) isWanted() bool

// pauseAfter is the pause after so many tries in a row that stored nothing (§5). failures is at least 1.
func pauseAfter(failures int, isAwaited bool) time.Duration

// listener is the Listener that New gives to Store.Watch.
type listener struct{ points *Points }
```

`pointRun` gets one more field. `advance` calls it, if it is not nil, at two places: with `phaseUpload` after `build`, and with `phaseAttempt`
after the look at `ctx` and before `Swap`. If it gives false, `advance` returns `outcomeNotStored` with an error of this package, and makes no
further request. Without the field, `advance` does what it did:

```go
	fire func(on phaseEvent) bool // nil for none. false says that the mount has ended
```

**The goroutines:**

| Goroutine | What it does | Who starts it | When it ends |
|---|---|---|---|
| The driver, one for each `Points` | Starts all tries, fires the events of the phase and the health, and runs `end` and `letGo` | `New` | In `Stop`, after `shut` |
| A try, at most one at a time | One `advance`, one `settle`, one `Store.Settle`, or one `Refresh`. On a read-only mount also the read of the new root directory | The driver | When its call has returned. It leaves its result in a channel with room for one, so it never waits |
| That of a call's clock (`until`) | Ends the `ctx` of the call. It now also waits for the end of the mount | `Enter`, `Flush` | As before, or with the mount |

- **The driver is the point lock of §2.** Only it starts a try, and it starts none before the last one has returned and `letGo` has ended. So no
  mutex is needed, and the driver can hear of other things while a try runs.
- **The driver waits for nothing but its next event.** An event is a hint, a timer, the end of a try, a stop, or the end of the `ctx` of
  `Stop`. It hears of the end of the mount by a hint, and looks at the mode after each event. A channel that stays closed must not wake it
  again and again. So it hears of a stop, and of the end of that `ctx`, one time each, and then waits for that channel no more.
- **Each try has a new `ctx`**, made from none of a client. So a `settle` never gets the `ctx` of the `Swap` that was cut off. There are four
  reasons to end it early:
  - The mount has ended.
  - The `ctx` of `Stop` has ended.
  - An idle `Refresh` runs, and a point is due or a clean stop has begun.
  - A clean stop has begun, and no set has a change. Then the try is an idle `Refresh` or the `Settle` of an idle doubt. A point and the
    `settle` of a sealed set always have a change, so this never ends one of them.

**The locks.** `Points.mu` guards the phase, each `Fire`, the number of the last durable set, and the counts of waiting calls. It is held for a
few steps, and under it nobody calls `Sets`, `Store` or the log. Only `Budget.SetSpace` and the ending of a context happen there. So the order
is: the driver, the move lock, the gate of `Sets`, `Points.mu`, the lock of `internal/budget`. The gate for changes reads the mode and the
health without `Points.mu`.

**A hint** wakes the driver. It is one place in a channel, and a second hint before the driver looks is no new one. It comes from the two places
of `wake` above, from each call that begins to wait in `Wait` or `Flush`, from each call that the gate begins to hold, and from the end of the
mount. The one who gives it has counted itself before. So the driver either counts that call or gets a hint after it.

**When a point starts.** All of these must hold: the mode is `Writable`, the phase is `Idle`, no try runs, no pause runs, and the live set has a
change. And one of these:

| The reason | From |
|---|---|
| A call has asked for a set that is not durable yet (`isWanted`) | `Wait` and `Flush` |
| A call waits for room | `Budget.Waiting` |
| The interval is over | Its timer |
| The health is `Failing` | A point has failed, or a doubt has ended with changes left. So the next try needs no other reason |
| A clean stop has begun | `Stop` |

The driver asks this after each event. So a hint that came during a point or a pause is not lost. The start is `Sets.Seal`, then
`firePhase(phaseSeal)`, then the two timers of a seal, and then the try. If the mount has ended at the second step, there is no try, and the set
stays sealed.

- **"Asked for" is a number and no count**: the highest number that any call has waited for. A count could still have calls that were answered and
  have not run yet, and a point would start for nobody. If a call has given up, its number stays, and the point comes a little sooner.
- **The interval** begins at each seal, and in `New`. If it ends while the live set is empty, it begins again. Nothing tells the driver of a change
  that no call waits for. So such a change waits at most one interval until its point is due.
- **If the interval ends during a point or a pause** and there are changes, the next point starts right after that.

**The timers of the driver**, all by `Config.Clock`. They are asked for at fixed moments, so a test knows when it can move its clock:

| Timer | When the driver asks for it |
|---|---|
| The interval | In `New`, before it returns. At each seal, before the try starts. When it ends over an empty live set |
| 30 s, after which a point is late | At each seal, after that of the interval and before the try starts |
| The pause | After a try that stored nothing, as the last step |
| 60 s, for `Refresh` | In `New`, after the interval. When the `Refresh` has been dealt with, and before the pause if it ended in doubt. When it ends and no `Refresh` can start |

A read-only mount has only the last one.

**What follows a try**, in this order. The first step fails if the mount has ended, and then nothing else is done, no line is logged, and neither
`end` nor `letGo` runs:

| The try ends | The steps |
|---|---|
| Stored | `firePhase(phaseEnd)`, `end`, `fireHealth(healthPointStored)`, `answer` with the number of the set, `letGo`. The count of failed tries is 0 again |
| Not stored, after `advance` or `settle` | `firePhase(phaseGiveBack)`, `fireHealth(healthPointFailed)`, `end`, `letGo`, the log, the pause |
| In doubt, after `advance` | `firePhase(phaseSwapDoubt)`, `fireHealth(healthDoubtBegan)`, the log, the pause, and then `settle` |
| In doubt, after a `settle` | The pause, and then `settle` again |
| `Refresh` in doubt | `firePhase(phaseIdleDoubt)`, `fireHealth(healthDoubtBegan)`, the pause, and then `Store.Settle` |
| `Store.Settle` gives nil without a sealed set | `firePhase(phaseDoubtOver)`. If both sets are empty, `fireHealth(healthDoubtCleared)`, and the count is 0 again. Else the next point starts at once |
| Diverged, or a fault | `endMount` with the error |

- **The number of the set** must be read before `end`, which empties the `pointRun`.
- **If the mount ends between two steps**, `end` and `letGo` still run to their end. The point ended first, and half an end is of no use. The
  calls of that set can then get `vfs.ErrIO` (§12), or nil if `answer` came in time.
- **A point is late** when its 30 s are over and `advance` still runs. Then `fireHealth(healthPointLate)` comes, and the point goes on.

**The pauses** (§5). Every try that stores nothing counts as one failure: a point, a `settle`, and a `Refresh` that ends in doubt. A doubt that
ends without a stored point does not set the count back, but for the case with both sets empty.

| Failures in a row | A call waits | No call waits |
|---|---|---|
| 1, 2, 3 | 1 s, 2 s, 4 s | The same |
| 4 | 5 s | 8 s |
| 5 | 5 s | 16 s |
| 6 or more | 5 s | 30 s |

A call waits if `callsWait` or `Budget.Waiting` is above 0. A clean stop counts as a call that waits. If a hint comes during a pause of more
than 5 s and a call waits, the pause ends 5 s after it began, or at once if that is past. The driver asks for a new timer for that, with what
is left.

**The idle `Refresh`.** When the 60 s are over, it starts if no try and no pause runs and the phase is `Idle`. Else it is left out, since a point or
`Settle` speaks to the store then.

- **If a point is due while it runs**, the driver ends its `ctx`, waits for its return, and deals with its result as with any other. Then the
  point starts.
- **`volume.ErrDiverged`** ends the mount, and `volume.ErrInDoubt` begins a doubt. After every other result a writable mount does nothing.
- **A read-only mount** compares the root of `Store.Durable` with the one that it serves, after each `Refresh` and whatever that gave. If they
  differ, the try calls `volume.RootDirectory` there, with a file on `Config.Blocks`. After nil the driver calls `Sets.Move`. After an error the
  view stays, and the same comes after the next `Refresh`. `New` does not read the first root directory. Whoever opens the filesystem has done
  that (ADR 0067 §7).

**The gate in a call that changes something.** `ended`, which each wait of a `Pass` asks when it wakes, now asks the mode first and then the
clock. So a call in an ended mount gets its status whatever it waited for: a permit, room, a place among the first looks, the move lock or a
fetch.

| The mode | Status | Text of the cause |
|---|---|---|
| `ReadOnly` | `vfs.ErrROFS` | `the mount is read-only` |
| `Diverged`, `Halted`, any unknown | `vfs.ErrROFS` | `the mount stores nothing more` |
| `Closed` | `vfs.ErrJukebox` | `the mount is closed` |

- **A call is held** if the gate says `gateHeld` and its `Call.Waits` is set. It waits until the health or the mode changes or its clock ends, and
  asks again. It counts in `callsWait`.
- **Where it is asked:** in `Enter` after the permit, before the room. In `Step` before each try, so before the move lock and the `Look`. And in the
  run of the caller's function that `Apply` makes, after the clock. A `Look` that only goes on, after `ErrAgain` without a block, keeps the move
  lock and does not ask, since `Apply` does.
- **If `Apply` finds that the call must be held**, nothing has changed. The call lets go of its blocks, gives the move lock back, and waits as
  above.
- **A held call keeps its room** and what it has fetched, which the room covers. So up to *B* can be taken by calls that are held. No point
  needs room, so the store can always become `Answering` again, and after 30 s at the latest the room is free.
- **`Enter` holds a call that might change nothing**, such as a `REMOVE` of a name that is not there. Only its look would tell. A caller can ask a
  view first (§8).

**How a call waits for a point.** `Wait` and `Flush` share one wait, for the number of a set. This table is for a wait that has begun, and the
first row that fits ends it. `Wait` begins to wait as soon as it is called. When `Flush` does, is below the table:

| What is found | `Wait` | `Flush`, and `Wait` of a `Repeatable` call |
|---|---|---|
| The set is durable, also if the mount or the clock has ended | nil | nil |
| The mode is `Diverged` or `Halted` | `vfs.ErrIO` | `vfs.ErrIO` |
| The mode is `Closed` | `vfs.ErrIO` | `vfs.ErrJukebox` |
| 2 minutes since the start of its clock have passed (O2), or the `ctx` of the caller has ended | `vfs.ErrIO` | `vfs.ErrJukebox` |

- **The error names its cause:** the text of the table above, `context.DeadlineExceeded`, or the error of the caller's `ctx`.
- **A set is durable if a set with its number or a higher one was stored.** After a giving back the live set has the higher number, so this holds
  for a set that failed too (§5).
- **`Wait` needs no goroutine.** It asks for one timer, with what is left of the 2 minutes, before it counts as a waiting call. The zero `Ticket`
  gives nil at once.
- **`Flush` looks at the mode before it waits:** `vfs.ErrIO` in `Diverged` and `Halted`, and `vfs.ErrJukebox` in `Closed`. That holds also if
  no set has a change, or if every set was stored before the end (§9). Then it reads `Sets.Newest`. For 0, or if that set is durable, it
  gives nil without a permit.
- **Else the wait of `Flush` begins**, and the table holds. `Flush` asks for its timers: that of 2 minutes, and then that of 1 s if there is a
  `Permit`. It takes a permit that is not bulk. If none comes in 1 s and no row fits, it gets `vfs.ErrJukebox`. When it has the permit, it
  counts in `callsWait`, and has asked for its set.
- **The permit stays with the call until its reply** (Assumption 15). Neither `Wait` nor `Flush` gives it back. A place of the connection is
  taken as long as the call runs, so a call that gave its permit back would let one more call wait there.

**The end of a mount** (§10). `endMount` does all this in one hold of `Points.mu`, and only in `Writable`: it fires `Diverge` or `Fault` and then
`Stop`, keeps the phase that this one leaves and the error as the reason, ends the `ctx` of the try that runs, and wakes every call. After the
hold it logs one line, and then gives the hint (`wake`). The driver hears of the end in no other way. Without the hint, a `Stop` that waits in a
pause would return only at the end of that pause or of its `ctx`. An end by `firePhase` or `fireHealth` does the same, and `Ended` calls
`endMount` from any goroutine. After it, the driver starts no try and asks for no timer. If a try still runs, the driver receives its result and
drops it. Then it goes on with a `Stop` that has begun, or waits for one.

**A panic in a try** ends the mount as a fault, so it becomes `Halted`. That covers `build` and every method of `Store`, and a goroutine that ends by
`runtime.Goexit`. A panic there has changed no set, and the reads can go on.

- **The error has the type of the value and the frames**, each as function, file and line, and at most 32 of them. The value itself can show file
  data, so it is in no log, as in `internal/block`. For a panic of an upload the frames are those of `Put`, which gives it on.
- **On a read-only mount** nothing ends. The panic counts as an error of that try, gets the last line of the log table below, and the next
  `Refresh` comes after 60 s.
- **A panic in `end` or in `letGo` ends strata.** The sets can be half changed there, so no read could be trusted. Until the process has ended,
  a `Stop` stays blocked. For that, the driver tells `Stop` of its own end only after `shut`, in a plain statement and not in a `defer`. Else
  `Stop` could read half changed sets, and return nil.

**`Stop`:**

1. It calls `Store.Quiet`.
2. An idle `Refresh` is cut off. The `Settle` of an idle doubt is cut off too, if no set has a change. A pause that runs ends at once.
3. Points go on, with a `settle` in doubt and with the pauses of §5, until no set has a change, the mount has ended, or `ctx` has ended. The
   end of `ctx` also ends the `ctx` of the try that runs. In an idle doubt, a change in the live set needs the end of the doubt first. So
   that `Settle` goes on, as the `settle` of a sealed set does.
4. If a try still runs, the driver first receives its result, whatever ended step 3. If the mount has ended, it drops the result. Else it does
   what follows a try, and starts no other one.
5. The driver calls `shut`, and ends.
6. `Stop` reads `Sets.Counts`. A change that came before `shut` is in it, since the gate for changes is asked in the hold that makes the change.
7. It calls `Store.Close`, one time and as the last call of the `Store`.

- **After a `Settle` that was cut off in step 2**, the doubt stays open, and nothing depends on it: every change is stored. The result of `Stop`
  is that of `Close`. If a change comes between the cut and `shut`, step 3 holds for it, and `Settle` is tried again after its pause.
- **No call of the `Store` runs beside `Close`** (§15), because of step 4. So a call that does not hear the end of its `ctx` holds `Stop` up,
  also past the end of the `ctx` of `Stop`.
- **The result** is nil if no set has a change and `Close` gave nil. Else it joins the error of `Close` and this one:
  `L changes are lost, and U are not known to be stored: …`.
- **What counts in *U*** is the sealed set, if the points stopped in `Swapping` or in `Doubt`. Only there is the outcome of its swap open. The
  phase that counts is the one that `Stop` of the phase left, in `endMount` or in `shut`. After every other phase the sealed set counts in *L*,
  with the live set. If the mount ended in `Swapping` and that swap surely failed, its set is still in *U*, which is the careful side.
- **A change in *L* can be in the bucket all the same.** That needs an earlier swap that had it and ended as not stored, so that its set went
  back. The write of `fsinfo` can still take effect later (#141), or the mount has read an older attempt that has a part of the changes
  (`Earlier`, ADR 0067 §8). The count does not follow that. So *L* can be too high, but no change that may be lost is missing from *L* and
  *U*. v0.3 accepts this limit (Assumption 61).
- **Its last part** is the first of these that there is: the reason of the end, the error of the last try if that stored nothing, the error
  of `ctx`, and `the mount is closed`. The last one is for a change that came just before `shut`.
- **The last point is tried again** as long as `ctx` lasts, so for up to 60 s. The owner decided that (O7). A store that refuses for some
  seconds then costs no data.
- **If `ctx` has ended already**, no try starts, and steps 4 to 7 follow.
- **A second call**, also one at the same time, waits for the first and returns the same.
- **`Stop` logs nothing.** Its caller prints the error and exits with it (ADR 0033).
- **The 10 s for the running calls** are before `Stop`, in the caller (ADR 0033 §6). Points go on meanwhile, since `Stop` has not begun.

**`Space`** (§15) and the letting go share `Budget.SetSpace`. `Points` keeps the last number of `Space`, at first `math.MaxInt64`. `end` sets 0.
`letGo` sets the kept number at its end, in place of `math.MaxInt64`. A `Space` between the two only changes the kept number. So no call gets room
during the letting go, whatever the store says. `NewBucket` never calls it.

**What is logged.** Each error is in `err` and never in the message. None has a name of a file:

| When | Level | Message | Attributes |
|---|---|---|---|
| The mount ends, one time | Error | `the mount stores nothing more; it refuses changes, and reads go on` | `mode`, `err` |
| A point was not stored, each time | Warn | `a consistency point was not stored; its changes stay, and it is tried again` | `set`, `failures`, `err` |
| A `Swap` ends in doubt | Warn | `a consistency point is in doubt; its changes stay until a read of fsinfo decides` | `set`, `failures`, `err` |
| A point is late, once for each point | Info | `a consistency point has run for 30 s; new calls that would wait for one are held` | `set` |
| A point is stored after a failure | Info | `a consistency point is stored again` | `set`, `failures` |
| The new root directory of a read-only mount cannot be read | Error | `the root directory of a newer fsinfo cannot be read; the mount keeps its view` | `err` |

- **`failures`** is the count of failures in a row, with this one. In the line `a consistency point is stored again` it is the count just
  before it becomes 0.
- **A `settle` that stays in doubt** gets no line here, and neither does a doubt of the idle `Refresh`. `internal/volume` has logged each such read
  itself (ADR 0067 §9).
- **A try that `Stop` or the end of the mount cut off** gets no line. The error of `Stop`, or the line of the end, says it.
- **A divergence has two lines, each one time:** that of `internal/volume` says what it found, and the one here what the mount does now.

**The issues that this must not bring back:**

| Issue | What it was | Why it cannot come back |
|---|---|---|
| #102 | A diverged mount tries again and logs an Error at every interval | After `endMount` the driver has no timer, starts no try, and calls no method of `Store` until `Stop`. Its line is logged in the one hold that finds `Writable` |
| #199 | A change that cannot be fetched makes every later save fail | A call has every old block before its change (§3), so no point fetches. If a point must fetch all the same, a lost block halts the mount, and is not tried again for ever |
| #44 | A durable write runs a sync of the whole mount alone | `Wait` starts nothing itself. It gives a number and a hint. All calls with changes in one set share its point |

**The measured store** (*To measure*) moves nothing here. No rule rests on the simulated times. No point waits for more calls to come, and there
is no least time between two points. The pauses, the 30 s and the 2 minutes are far above the 183 ms that a small point takes at p99.

**What each rule stands for in `ConsistencyPoint.tla`:**

| In the code | The action | The rule or the property |
|---|---|---|
| The driver starts a point only in `Idle`, one at a time | `Seal` | |
| `firePhase` before each step that follows a try, and nothing after `Stopped` | `End`, `GiveBack` and `Settle` need their phase or their outcome, and nothing leads out of `Stopped` | `StoredIsOneState` |
| A `Refresh` that ends in doubt | `IdleDoubt` | |
| `Store.Settle` without a sealed set | `Settle`, without `hasSealed` | |
| `Wait` and `Flush` give nil only after `answer` | `Reply` | `AnsweredIsDurable` |
| `end` runs before `answer`, and the changes of an ended mount stay in their sets | | `NothingForgotten` |
| A held call and a refused one have changed nothing | `Refuse` | `RefusedChangesNothing` |
| `endMount` after a divergence | `Swap("Diverged")`, and `Settle` with an `fsinfo` of another writer. If an idle `Refresh` finds that writer, `IdleDoubt` comes before this `Settle` | |
| `shut`, and the process that ends then | `Crash` | |

The model is right as it is. It allows more than the code in two places: a seal between `End` and the end of the letting go, and a step while the
store is `Failing` (its J9). It has no `Halted`, no clock and no clean stop. The tests of §14 have those.

#### The permits in `internal/sunrpc`

```go
// ErrCallEnded is the result of TakePermit after the reply of the call.
var ErrCallEnded = errors.New("sunrpc: the call has ended")

// TakePermit takes a permit of the connection for the call that ctx belongs to, and waits for one
// until ctx ends. Then it returns ctx.Err(). It returns nil at once if the call has a permit already,
// or if ctx is not that of a call.
func TakePermit(ctx context.Context, bulk bool) error

// ReturnPermit gives the permit back before the call ends. Without a permit it does nothing.
func ReturnPermit(ctx context.Context)
```

- **`serveConn` puts the permits into the `ctx`** of each call that it starts, with a key that only this package has. A context that was
  made from it has them too.
- **A connection has 48 permits, and bulk calls have at most 32 of them.** `Server` has both numbers beside `maxInFlight`, so that a test
  can lower them.
- **When a permit gets free**, it goes to the longest waiting call that is not bulk. If there is none, it goes to the longest waiting bulk call,
  if fewer than 32 are bulk.
- **The end of a call gives its permit back**: after the reply is written or dropped, also after a panic, and before the place of the call
  is free.
- **The limit of 1 s is the caller's.** `Enter` and ADR 0069 call `TakePermit` with a context that ends after it, and turn its error into
  `vfs.ErrJukebox`.
- **`TakePermit` looks in this order:** a context without a call gives nil. A call that has ended gives `ErrCallEnded`. A call that has a
  permit gives nil. A context that has ended gives its error, also if a permit is free.
- **Both functions can run at the same time**, also for one call. If two takes of one call wait, one permit answers both. If the call ends
  while a take waits, that take gives `ErrCallEnded`.

### 14. How it is verified

1. The model checks of §11, before the code.
2. **Held is enough.** Random histories of steps, seals, failed points and stored points, with small limits and with the real ones.
   `Splice`, `Check` and `Edit` get only the held blocks. If one asks for another block, the test fails. Many removals at once,
   joins that go up two levels, a node with one child, and chunks of zeros each occur. The held blocks do not grow over 1,000 points
   under steady work. Six cases have their own tests. Steps in parallel: two `REMOVE`s in two leaves that only together make a range
   fit, and two `CREATE`s of one name. A half that is emptied and sealed, into which a name comes during the point. The same with a seal
   between the end of a point and the letting go: the `REMOVE` is sealed, the `CREATE` is applied, and only then `LetGo` runs to its end.
   The next point and the one after it find every block held (§3). Steps that come to need a block just when it is let go of. Two moves
   of directories, by `Look` and `Apply` of `internal/change` alone: a `Look` ends the walk of the first move, the second one is applied,
   and then the `Apply` of the first gives `ErrAgain` and changes nothing. The first move has room well above its `Charge` for that, since a
   walk that begins again needs at least 195 KiB for new blocks. Its next looks walk again. If its directory is
   now above the target, the call gets `vfs.ErrInval`. If not, the move succeeds. And an empty block: `Got` gets a nil slice for an old
   node of a file, for a block of the inode file, and for a leaf and a node of a directory. The next `Look` gives a
   `*MalformedError` with the `Ref` of that block, and not `ErrAgain`. `internal/change` has no small limits for the tree of a file, since
   those of `internal/tree` are not exported. Joins that go up two levels are in the tests of P4a. Each refusal that keeps a move from
   making a loop has a case too (§13). In one of them, another call swaps two names between `Look` and `Apply`. In another one, the target
   is removed in between, and a directory below the one that moves gets its number.
3. **Lost or wrong before the call.** For each row of §3: the call fails with its status, nothing has changed, and an unrelated call
   beside it becomes durable. One case is an object that always gives 500 beside a store that works. In others the block is there and
   does not match its parent, breaks the layout, or would make the directory too deep. No case halts the mount.
4. **Lost after the call.** Each old block of a change is lost between the step and the point. The change is stored.
5. #44: 32 stable writers to 32 files that all begin while a swap is held need one more swap, also beside a damaged file.
6. #199: a truncate into a chunk that is damaged, and one that is missing, fails at once. Other files are stored. A truncate to 0
   and a whole write of that chunk succeed.
7. #102: a diverged mount makes no request and no log line in 10 intervals. The same for `Halted`. `Ended` comes in each phase, two times,
   with a divergence and with another error in both orders: the first one decides the mode and is the only one in the log. It comes while
   `Put` and while `Swap` runs, and that `Swap` then gives nil: no event is refused, the calls that wait for a point get `vfs.ErrIO`, a
   call that waits for room gets `vfs.ErrROFS`, and a read still shows every change. It also comes during `Close` of the `Store`, and then
   does nothing. A `Stop` after it calls `Close` only when the running call has returned. It counts the sealed set as not known to be stored
   after an end in `Swapping` or `Doubt`, and as lost after an end in `Building` or `Storing`.
8. A crash at each step of §4, on a store that records requests: a new mount finds the old root or the new one, whole. A `Store`
   before the last `Check`, and a `Swap` before the last `Store`, each fail the test. Part P6b has this test, with the real
   `internal/volume` and `internal/block`: the store stops before and after each of its writes. Each time, a new mount reads every object.
   The outcome of the first try is fixed too, since a second `Swap` settles a doubt itself and would hide a wrong one. A stop at the write of
   a block is `outcomeNotStored`. A stop at the write of `fsinfo` is `outcomeInDoubt`, whether it was done or not, and the set stays sealed.
   When the store is back, `settle` gives `outcomeStored` only if that write was done. In one more case a single upload fails, and the store
   goes on working. The outcome is `outcomeNotStored`, and `fsinfo` is not written.
9. Every call of §9's table ends at its time, with its status: with a store that dies at the swap, one that hangs, and an `fsinfo`
   that reads as older. A call whose fetch returns after 31 s changes nothing. A point fails when the set has only one change: the
   next tries come, and the health returns to `Answering`. The `Refresh` of an idle mount reads an older `fsinfo`, and later the right
   one: the health returns without a point. A store hangs in the read of an idle `Refresh`, and a `MKDIR` comes: 30 s later the health
   is `Failing`, and new calls change nothing. After 100 failed tries beside a bulk copy, the set is charged at most `--max-dirty` and
   66,560 bytes. The interval ends while a point runs, and a change that nobody waits for is stored right after that point. A clean stop that
   begins in a doubt runs `Settle`, and stores what is left. If nothing is left and that `Settle` hangs, the stop cuts it off and ends without
   a move of the clock. With a change left, or with a sealed set, it does not cut it off. **Part P6b has what needs no clock and no waiting
   call:** each error of `Put`, `Swap` and `Settle` gives the outcome of §13, and leaves the set sealed. A doubt ends as stored, as not stored,
   with an older attempt, and with another writer. After each `outcomeNotStored` the set goes back, and the next point stores every change one
   time. `ctx` ends in each step. No call gets room between `end` and the end of `letGo`. The test looks at that also inside the
   letting go, which has at least three parts there. After `end`, the `pointRun` keeps nothing. A `Store` that follows a script can hide a fault of the real one. So a doubt that `Settle` cannot end is also
   tested on the real `Store`. And `Put`, `Swap`, `Settle` and the volume behind them are each shown to get the `ctx` of their caller.
10. A store that is slow and works, at 10 and at 1 Mbit/s, on a clock of the test: a large copy, a `COMMIT` of a file that is written all the
    time, and `MKDIR`s beside them, from the first call after the start. No call gets an error but `vfs.ErrJukebox`, each `COMMIT` gets nil at
    its first try, and *B* follows §8. The copy is first text and then data that does not compress. The store is a script, since `NewBucket`
    measures `Took` with the clock of the system. The clock stands still but while the script holds a `Put`. Then the test moves it by the bytes
    of that `Put`, divided by the rate. So the result does not depend on how fast the machine is. One more case has a sudden fall of the
    rate to a third, and one has chunks of 16 MiB at 10 Mbit/s. At the least *B*, with chunks of 4 KiB, 700 KiB, 1, 16 and 32 MiB, the largest
    `WRITE` of §8 fits in *B*, and gets room beside other `WRITE`s after one seal. The same for a `WRITE` of 1 MiB of zeros over data.
11. On one connection, 300 `WRITE`s without room, and then a `GETATTR` and a `COMMIT`. The `GETATTR` gets its reply within 20 s. The
    `COMMIT` gets nil, and never `vfs.ErrJukebox`. The test moves the clock by 1 s each time that every running call waits. By the numbers of §8,
    32 calls without a permit then end, so the `GETATTR` is answered after 8 s (derived). Without the limit of 1 s, no call would end at the
    first of these moves.
12. Write, point, truncate down, truncate up, read, write one byte: no cut byte returns (ADR 0064). A read whose view was taken just
    before the end of a point, or before a giving back, gives acknowledged bytes. A read-only mount whose new root cannot be read
    keeps its view, and moves when it can (ADR 0067 §9). After an `Earlier`, a writable mount shows each change once. One history is
    fixed: a first write copies a sealed chunk and waits for a fetch, the point fails, a second write to that chunk is answered, the
    chunk is sealed again, and the first write goes on. The bytes of both are there. The same with a read in place of the first write,
    and with a cut in place of the second. In one more, a seal comes between the two looks of a write to a chunk of the live set.
13. The tests that ADR 0065 §16 and ADR 0066 §14 ask for, as *What the accepted ADR changes elsewhere* reads them. One of them is the
    number of a sealed creation whose point failed: the test must forget the block and learn it again before the next point, since only
    the mask can offer that number so early. The live memory after a collection, measured in each step of §4, is never above the rule
    of §8. Four cases: 4 KiB at the start of each of 4,000
    slots of a sparse file. Files with a short last chunk that grow by a `WRITE` far behind it and by a `SETATTR`. Empty `CREATE`s in a
    new directory under `--async-namespace`, with a store that is away: they stop at the bound, and each further one gets
    `vfs.ErrJukebox` after 30 s and has changed nothing. When the store is back, all answered names are stored. And under the same flag,
    names scattered over a directory of 10^6 entries, created and removed. One more case has full sets, and a seal between the two looks
    of many `WRITE`s that each complete a chunk: while they wait for the larger room, they keep no old block and no buffer of a chunk.
    One case is about a buffer that is larger than its chunk, with the largest chunks. A full chunk is sealed, cut to 1 KiB and sealed
    again. Then a `WRITE` of 1 byte looks at it, and the point of the second seal ends before its next look. With a `room` of 0, `Look`
    gives `ErrRoom`, `Charge` is at least the capacity of the old buffer, and after the point the live memory does not have that buffer,
    also before `Drop`. With a `room` of `Charge`, the `Need` keeps the buffer, and the next looks lead to the right bytes. Many such
    `WRITE`s at once, to a chunk each and with a `Call.Room` of 0, stay within the rule of §8, and each gets nil.
    When the letting go has ended, the live set is never charged more than both sets were before the end of the point. After a giving back,
    one node of the inode file, 66,560 bytes, can come on top. Names of 255 bytes, and names with chosen hashes that make many small
    leaves, are in this test, over points that are stored and points that fail. Both sets are never charged more than `--max-dirty` and
    66,560 bytes, also after a slow point has made *B* smaller. The test measures how long no call gets room after the end of a full set of
    128 MiB, and the longest hold of `LetGo`. The case for that has names of about 20 bytes, scattered over a directory of 10^6 entries,
    and steps during the point that change the same leaves.
    Two calls change nothing while the sets are full of bulk `WRITE`s: a `REMOVE` of a name that is not there, and a `GUARDED` `CREATE` of
    one that is. If the sets do not hold the leaf, each gets room before the waiting `WRITE`s, and then `vfs.ErrNoEnt` or `vfs.ErrExist`.
    If no room comes, it gets `vfs.ErrJukebox` after 30 s. If the sets hold every block of the look-up, `Look` with a `room` of 0 gives the
    error of the step at once.
    The largest `RENAME`, `CREATE` and `REMOVE` of §8 fit in the least *B*, also if the freed record leaves a block of zeros with
    neighbours. Two moves of directories to other parents run at the same time with the least *B* of 5 MiB. The one that has the move lock
    comes to need about 4.6 MiB, and the other one has that room and waits for the lock. Both get nil, and neither gets `vfs.ErrJukebox`. The
    largest `RENAME` moves a directory below 100 ancestors, whose blocks are not in the cache. Each block is under another node of level 0
    of the inode file, and some are under other nodes of level 1 where small limits make that cheap. Most entries of those nodes can name
    blocks that do not exist. The call succeeds at the least *B*. Beside the blocks for its change, it never holds more than the way to
    one ancestor. While only blocks of that way are in `Refs`, `Charge` is the same as with them held, and not above the least *B*. For a
    move with less than 195 KiB of new blocks, it has 195 KiB for them until the walk ends. After `ErrRoom` and `Drop`, `Charge` is
    unchanged, and the next look goes on at the ancestor that the walk had reached. While such a walk waits for a fetch, another call
    moves an ancestor. If the directory that moves is then above the target, the call gets `vfs.ErrInval`, and the tree has no loop. If it
    is not, the walk begins again, and the call gets nil. The same if the walk has ended, and the call waits for the fetch of another
    block. Each changed chunk has the length that `Splice` asks for, also after a cut, growth and a giving back. The race detector runs
    over writers, readers, points and a stop together, and over `LetGo` after a seal beside 8 `Splice` calls that read the same set.
    Two more cases for the live memory are a `SETATTR` of the attributes, and one to the size 0, of neighbouring files. There the records have
    the largest part of the charge. For these the memory is also read in step 1 of the point, when it has read the last old block of the inode
    file. With the old and the new blocks of that file, each further record may add at most 1,750 bytes there, and 1,580 bytes at the first
    `Name` of the last `Splice`. By §8, about 1,610 and 1,390 are needed, and about 2,056 are charged. So these two limits show a fault that
    the margin of the charge would hide. A third limit is for what `build` itself adds in step 1: at most 864 bytes for each further record.
    Sound code adds 736, and code that keeps every old block of records adds 992.
    **What runs in each build:** all but the two measurements below, with the race detector. With the tests of P6b, the package `internal/point`
    took 116.7 s in the CI run on linux/amd64, as the session relayed it. The tests of P6c may add at most 30 s there, so that the whole
    package stays below about 150 s. The scattered names lie in a directory with a full leaf for each of them, and not in one of 10^6
    entries. The live memory is read while `build` runs, from `/gc/heap/live:bytes` after a collection. Each case runs with *n* and with
    2 × *n* changes. The live memory may grow by at most what the charge grows and 64 KiB, so that the constant of §8 does not hide a fault.
    The blocks of the test lie outside the heap of Go, and each fetch gives a new copy. Else a held block would share its memory with the
    test, and seem to cost nothing.
    Each moment is measured 3 times, and the least number counts. A single one can be too high by a whole list that is dead already, most
    likely since Go scans a goroutine that it interrupted without exact knowledge of its frame. What the code really keeps is in all three.
    **For what Go rounds up** (§8) two limits are higher. After `End`, what the new blocks above 32 KiB lose to whole pages of 8 KiB comes on
    top, computed from their lengths. In one more case all leaves of the directory are a little above 32 KiB. There the live memory may grow
    by five quarters of what the charge grows, and 64 KiB, at each moment.
    **`Check` is measured too**, at the first and at the last `Name` that it makes again, for the contents of a file and for the inode file. For
    the inode file the charge leaves so much room that a deep copy of the `Edit` would not show. So one more limit holds there: at these two
    moments the live memory is at most 1 KiB for each further block, and 64 KiB, above that at the first node of the inode file. The 1 KiB is
    what §8 charges for a new block beside its length.
    **Points that fail one after the other** have a test of their own. Three points fail, while the live set changes the same places again.
    Then one is stored over a live set that is not empty. The live memory grows by at most what the charge grows and 64 KiB, at each moment
    that is measured. After the third failed point it is at most 64 KiB above that after the first. So a giving back leaves nothing behind.
    **An upload is measured** with part P6b. `Put` gets a list of 64 chunks of 256 KiB, and then one of 128, without a block cache. All 32
    uploads of it hang in the store. The live memory above that before `Put` is at most 32 × (2 × 256 KiB) and 1 MiB each time, and it is
    not more than 256 KiB higher with the longer list. So a block that waits has no copy.
    **What somebody runs by hand**, as benchmarks, since the time of a shared runner says little: the longest call of `LetGo` over the
    directory of 10^6 entries, and how long no call gets room after a full set of 128 MiB. The results go into *To measure*.
14. By hand before the release: a Linux and a macOS client, a store that hangs for 5 minutes, and a `MKDIR`, a `REMOVE` and a
    `RENAME` that wait. No call is done twice. The same with a wait of 10 minutes in a test build shows if a longer wait is safe (O2).
15. **The tree in a live record.** Data is sealed, a `chmod` comes during the point, two points are stored, and a new mount reads all
    data and the new mode. The same for a directory, for both inside the record, and with a first point that fails.

**Where four cases of test 13 are.** Of the first one, part P6c brought the many `WRITE`s at once. Its tests do not have the other three. Each
name is that of a test or of a benchmark:

| Case | It exists in | What comes with P7 |
|---|---|---|
| A sealed chunk of the largest size that is cut to 1 KiB, and a `WRITE` of 1 byte to it | `internal/change`: `TestBufferLargerThanItsChunk`, with a chunk of 32 MiB, with room and without. Many such `WRITE`s at once are in `internal/point`: `TestMemoryOfManyWritesToCutChunks`, with 24 chunks of 4 MiB and a `Call.Room` of 0 | Nothing |
| Names scattered over 10^6 entries | `internal/point`: `BenchmarkLetGo`, and the case `names` of `BenchmarkRoomClosed`, which somebody runs by hand. In each build, two cases of `TestLiveMemory` have a full leaf for each name, as test 13 says | Nothing |
| What ADR 0065 §16 and ADR 0066 §14 ask for | `internal/change`: `TestNumberOfASealedCreation`, `TestLookupAvoidsANumber`, `TestLostBlockOfNames`, and `TestLossOfNamesAfterTheCall` for a leaf that is lost after the call. `internal/point`: `TestLostAfterTheCall`, and `TestErrorsOfTheFunction` for `vfs.ErrNoSpc` after `dir.ErrTooDeep`. `internal/dir`: `TestMissingTooDeep`, with small limits | A whole `REMOVE`, and a whole `RENAME` to another directory, beside a lost leaf, while another client makes a file in the same directory. `TestLostBlockOfNames` makes that file in another directory |
| Full sets, and a `REMOVE` of a missing name or a `GUARDED` `CREATE` of one that is there | The parts alone. The error comes without room if the sets hold every block: `TestAnswerWithoutRoom`, in `internal/change` and in `internal/point`. Bulk calls come last: `TestBulkComesLast` in `internal/budget`, `TestBulkEntersLast` and `TestBulkStepsLast` in `internal/point`. No room comes for 30 s: `TestNoRoomIn30Seconds` in `internal/point` | Both calls as a whole, since only P7 has the operations |

### 15. A faster answer

| | What it is | One call | 1,000 small files | In the way |
|---|---|---|---|---|
| (a) | This design | 42 to 75 ms at the median, measured with one upload and with seven | 2 to 2.5 min, 8,500 requests | Nothing |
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
- `Stopped` can be reached from every phase, since a divergence can then come at any time. §10 says what becomes of a point that runs.

**The interface**, in `internal/point`, in the file `store.go`:

```go
// Store makes points durable. In v0.3 that is the bucket. Points calls Put, Swap, Settle and Refresh
// one at a time, and the other methods at any time.
//
// Its errors decide what becomes of the mount, by the table in §15. A plain error of Swap or Settle halts
// it. A call should return soon after its ctx has ended, since Stop waits for it.
type Store interface {
	// Durable is the last root that is known to be durable, with its counter of change.
	Durable() (root inode.FileRecord, change uint64)

	// Put stores the blocks, 32 at once and in any order (§4, step 4). They come children first. After
	// an error it starts no more, and returns when the running ones have ended.
	Put(ctx context.Context, blocks []tree.Block) (Report, error)

	// Swap makes root durable (§4, step 5). Every block of the root was stored by Put before, or is in
	// an older durable root.
	Swap(ctx context.Context, root inode.FileRecord, change uint64) (Report, error)

	// Settle tries once to end a doubt. nil means that it ended, and Durable says how.
	Settle(ctx context.Context) error

	// Refresh looks for another writer (§9), and reports whether Durable changed.
	Refresh(ctx context.Context) (bool, error)

	// Watch names who hears of what happens without a call. It is called once, after the first Durable
	// and before every method but Durable. Only Close can come without it, if the start has failed.
	Watch(l Listener)

	// Quiet is called when a clean stop begins, and Close at its end. After Close nothing is called.
	Quiet()
	Close(ctx context.Context) error
}

// Report is what B follows (§8).
type Report struct {
	Sent int64         // the bytes of bodies as they were sent, without those that were skipped
	Took time.Duration // how long the call ran
}

// Listener can be called at any time after Watch, and from any goroutine. It does not wait.
type Listener interface {
	// Ended says that nothing more can be stored. The mount becomes Diverged if err matches
	// volume.ErrDiverged, and Halted for every other err. If it has ended already, or cannot write,
	// this does nothing (§10).
	Ended(err error)

	// Space says for how much charge the store has room from now on.
	Space(n int64)
}

// NewBucket is the Store of v0.3. Its Close closes l, so nobody else does.
func NewBucket(v *volume.Volume, l *block.Layer) Store
```

| What comes out | How the caller sees it | What Points does |
|---|---|---|
| Stored | `Swap` gives nil | `End`, `PointStored`, and `Budget.Stored` with the sum of both reports |
| Not stored | `Put` gives any error that matches no other row, or `Swap` one that matches `volume.ErrNotStored` | `GiveBack`, `PointFailed`, and the next try of §5 |
| In doubt | `Swap` or `Refresh` gives `volume.ErrInDoubt` | `SwapDoubt` or `IdleDoubt`, `DoubtBegan`, and `Settle` until it gives nil or another row |
| Diverged | Any call, or `Ended`, gives `volume.ErrDiverged` | `Diverge` and `Stop` |
| A block that is wrong | `Put` gives `block.ErrInvalid` or `block.ErrChanged` | `Fault` and `Stop` |
| Any other error of `Swap` or `Settle`, `volume.ErrNoEpoch` and `volume.ErrInvalid` included | The same | `Fault` and `Stop` |
| Any other error of `Refresh` | The same | Nothing. The mount still knows what is durable (ADR 0067 §9) |

A point that was stored only at the end of a doubt gives no measure for *B*, since its time has the doubt in it.

After `Settle` gave nil, "stored" means that both values of `Durable` are those of the point (§5). Every other store behind this interface
must use the same errors. A plain error of `Swap`, one that matches none of the first four rows, halts the mount.

The table holds while the mount is `Writable`. Once it has ended, whatever a running call gives does nothing, nil from `Swap` included
(§10).

**The write cache can stand behind it** without a change of a caller. The rows are those of ADR 0074 §1:

| ADR 0074 | With this interface |
|---|---|
| A point is durable on the disk first | `Put` writes to the disk, and `Swap` makes the local root durable. `Durable` gives that root. The upload runs behind |
| A block is only on the disk | `Config.Blocks` reads it there. `Points` never sees a `*block.Layer` |
| The store is away, and the disk has room | `Put` and `Swap` give nil, so the health stays `Answering` |
| The disk is full. Room is there before the step | `Space` goes to `Budget.SetSpace`. So calls wait for room before their step, and no point fails for it. What a point writes is never more than its charge |
| The disk breaks | `Put` or `Swap` gives an error, so the store is `Failing` until a try succeeds. Then the store behind the interface is the bucket alone |
| A block that is only on the broken disk cannot be read | `Ended` with an error that is no divergence, so `Halted` |
| Another writer is found during an upload | `Ended` with `volume.ErrDiverged` |
| *B* follows the time | That of the disk, since a set is then free when the disk has it |
| A clean stop that cannot upload everything | `Close` gives an error that says how much is left |

`NewBucket` calls neither method of its `Listener`. Its `Settle`, `Refresh` and `Swap` are those of `internal/volume`, `Durable` is
`Info`, `Quiet` is `StopPrefetch`, and `Close` is that of the block layer. §13 has the details, and what `Put` does.

### 16. The parts

| # | What | Worker | Waits for | Tests of §14 |
|---|---|---|---|---|
| P0 | A probe for the conditional `PUT` in `cmd/strata-measure`. Done: on `main` as #310 | `junior-coder` | its text in `docs/strata-measure.md` | its own |
| P1 | `docs/DESIGN.md`, `docs/vocabulary.md`, the cross-references, the signatures of §13, the interface of §15, and the symbols of E22 to E25. Done on 2026-12-27 | `architect` | nothing | |
| P2, P3 | `docs/tla/ConsistencyPoint.tla`, then `docs/tla/TreeData.tla`. Both are done on 2026-12-28 (§11) | `architect` | P1 | 1 |
| P4a | `Missing` in `internal/tree`, with `Held`, `Run` and `Pending`. Done on 2026-12-28 | `coder` | P1 | 2, for one file |
| P4b | `Missing` in `internal/dir`. Done on 2026-12-28 | `coder` | P1, and P4a for the type `tree.Held` | 2, for one directory |
| P4c | `internal/budget`. Done on 2026-12-28 | `coder` | P1 | the rules of §8, without a point |
| P4d | The permits in `internal/sunrpc`. Done on 2026-12-28 | `coder` | P1 | 11, with a handler that waits |
| P5a | `internal/change`: file data, views, held blocks, with `Step.Object` and `Step.Counter`. Done on 2026-12-28 | `coder` | P3, P4a | 2, 12, without a store |
| P5b | `internal/change`: records, directories, numbers, the walk upward. Done on 2026-12-28 | `coder` | P2, P4b | 2, 3, 4, without a store |
| P6a | `internal/point`: the loop of a call (§3), steps 1 to 3 of §4, and the types of §15. In three stages, below. Done on 2026-12-28 | `coder` | P4c, P5a, P5b | 2, 4, 13, 15 |
| P6b | `internal/point`: `NewBucket`, steps 4 to 6 of §4, the end of a doubt, the giving back. In two stages, below. Done on 2026-12-28 | `coder` | P6a | 8, the part of 9 without a clock, and the memory of an upload of 13 |
| P6c | `internal/point`: `New`, triggers, waits, the three machines, the gate, refresh, stop. In five stages, below. Done on 2026-12-28 | `coder` | P4c, P4d, P6b | 3, 5, 6, 7, 9 to 13, but for what §14 leaves to P7 |
| P7 | The text of `internal/vfs`, with the first `vfs.FS` of the new backend. ADR 0069 §13 has its parts P7a to P7g. Test 14 comes at the cutover (ADR 0069 §15) | `architect`, then `coder` and `test-author` | P6c | the conformance suite, 14, and what §14 leaves of 13 |

`test-author` writes the tests of each part beside it, from this ADR. P4a, P4c and P4d have separate packages, and P5a and P5b separate
files. Those that are named together can run at the same time if each gets its own worktree. P4b needs only the type `tree.Held` of P4a.
So it can start when a commit has that type, beside the rest of P4a. The others run in series.

**The stages of P6a**, one after the other. In the first two, `coder` and `test-author` work at the same time from §13:

1. **The loop of a call:** `newPoints`, `Enter`, `LockMoves`, `Step`, `End`, the errors and the types of §15. Also `Budget.Amounts` in
   `internal/budget`, which the tests need.
2. **Steps 2 and 3 of §4:** `build`. Also the 1.5 KiB for a changed record in `internal/change` (§8), and the tests there that have the old
   number. The tests of `build` stand in for P6b: a `Store` in memory, and the end of a point in the order of §13.
3. **The measuring cases of test 13.** They are tests alone, and code only if one of them finds a fault.

**What the code and the tests of P6a showed**, beside the numbers of *To measure*:

- `build` needs one entry of 24 bytes for each object with contents, so that the blocks come in the order of the numbers.
- `build` reads a block of old records one time for all objects in it, and lets go of it after the last of them.
- Go rounds the size of a block up (§8).

**The stages of P6b.** In both, `coder` and `test-author` work at the same time from §13:

1. **`NewBucket`**, in `bucket.go`, with tests on the real `internal/volume` and `internal/block` over a store in memory. The memory of an
   upload (13) is one of them.
2. **`advance`, `settle`, `end` and `letGo`**, in `run.go`, with tests on a `Store` that follows a script. Then the crash test (8), which needs
   both stages.

**The stages of P6c.** In the first four, `coder` and `test-author` work at the same time from §13:

1. **The machines and the gate**, in `mode.go`, `phase.go`, `health.go` and `gate.go`, with tests of each edge and each verdict.
2. **The read that was cut off**, in `internal/volume` alone, with test 54 of ADR 0067 §13. It needs no other stage and can run beside any of
   them.
3. **The side of the calls:** the gate in `Enter` and `Step`, `Wait`, `Flush`, `Mutable`, the end of a mount, `Space`, and the events inside
   `advance`. There is no driver yet. The tests fire the events themselves.
4. **The driver**, in two steps. First `New`, the points, the pauses, a doubt with a sealed set, and `Stop`. Then `refresh.go`.
5. **The whole mount:** tests 3, 5, 6, 7 and 9 to 13 with what the stages before did not have. They are tests alone, and code only if one of
   them finds a fault.

## The owner's decisions

O1 to O6 are of 2026-12-25, and O7 is of 2026-12-28. O3 to O5 are in ADR 0074. The owner was not asked about the rest of this design, which
is my judgement. O8 is in ADR 0074 too. O9, that a read waits while the store is away, is in ADR 0069.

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

### O7. A clean stop tries for up to 60 seconds to store the last changes

**The question:** "When strata stops and the store fails, how long should it keep trying?" The options were "Up to 60 seconds", which was
recommended, and "Only one try".

**The answer:** "Up to 60 seconds".

**What follows:** §6, and `Stop` in §13. A short failure of the store costs no data. If the store is away, the stop takes up to 60 s.

## Open issues

The proof of concept keeps each defect until the cutover. The issues can close then, not before. For #71, #106, #107, #196 and #201
only the titles were known here.

- **Settled here:** #44 (§3, §7), #199 (§3) and #102 (§9). **By others:** #71 (ADR 0064), #106 and #201 (ADR 0063), #107 (ADR 0065),
  #196 (ADR 0067 §6), and #42 by the keys of ADR 0065 §16, with a test in P5b.
- **#141:** settled within one mount by ADR 0067 §8 and §5 here. A late write of an earlier process makes the next mount diverge. No
  answered change is lost, and a new mount helps. A store without conditional writes, and a late write of a creation, stay open.

## To measure

1. **On the owner's store, before P6b.** Done on 2026-12-28. The results are below.
2. **With the code:** the bytes that one `CREATE` stores against the derived 140 and 268 KiB, the longest exclusive hold of the gate
   and the wait for it with 64 and 256 writers, how often a removal fetches a neighbour, and a step with 10^5 changes in a directory. One
   hold is measured already: `ViewDir` took 11 ms over 60,000 names in each set that cancel out (§13).

**Measured on the owner's store, on 2026-12-28.** The owner ran strata at `6397bbb` with Go 1.24.13 against their ECS, in Docker on a Linux
host with 8 processors (amd64). No request of the two probes failed. All numbers are for this one store and this one client.

**The condition of a `PUT`:** `strata --check` passed all ten rows. So the store takes a `PUT` with the right ETag and refuses one with a stale
ETag.

**The swap and a small point:** `strata-measure --probe swap`, 200 of each, one after the other. `docs/strata-measure.md` §7.7 says what each
row times:

| Row | Body | Median | p90 | p99 |
|---|---|---|---|---|
| `swap`: one conditional `PUT` | 5,100 bytes | 8.016 ms | 40.103 ms | 71.989 ms |
| `point-1`: one upload, then the swap | 64 KiB | 41.535 ms | 71.513 ms | 107.893 ms |
| `point-7`: seven uploads at once, then the swap | 64 KiB | 75.182 ms | 124.128 ms | 183.463 ms |

**Many requests at once:** `strata-measure --probe throughput`. Each step ends after 10 s or 512 MiB. For blocks of 1 MiB, the requests each
second are the same number as the MiB each second. The client used at most 54% of its processors:

| At once | `PUT` of 64 KiB, MiB/s | Requests/s | `PUT` of 1 MiB, MiB/s | `GET` of 64 KiB, MiB/s | Requests/s | `GET` of 1 MiB, MiB/s |
|---|---|---|---|---|---|---|
| 1 | 2.0 | 31.9 | 15.0 | 9.9 | 158.3 | 41.1 |
| 2 | 3.9 | 62.3 | 30.0 | 21.2 | 338.5 | 83.2 |
| 4 | 7.6 | 121.4 | 59.0 | 44.3 | 708.4 | 154.6 |
| 8 | 15.8 | 252.1 | 110.4 | 91.1 | 1,457.6 | 309.9 |
| 16 | 32.7 | 523.4 | 196.0 | 161.7 | 2,586.9 | 514.4 |
| 32 | 70.1 | 1,121.3 | 373.9 | 292.3 | 4,677.5 | 745.4 |
| 64 | 126.1 | 2,017.5 | 465.8 | 443.3 | 7,092.9 | 710.9 |
| 128 | 207.6 | 3,320.9 | 639.8 | 496.6 | 7,945.5 | 225.0 |

- **What they decide:** 32 uploads at once stay (§7, Assumption 43). No value that the owner has accepted has to move for them.
- **For ADR 0071:** `GET` of 1 MiB falls from 745 to 225 MiB/s between 32 and 128 at once.
- **What stays unmeasured:** uploads of a few KiB at once, two mounts at once, uploads beside fetches, and any other store.

**Measured with part P6a, on 2026-12-28.** All numbers are from one Mac with Go 1.27.4, as the session relayed them. Another machine or
another version of Go can give others.

**The live memory** (§8, §14, 13) is that of `/gc/heap/live:bytes` after a collection, with the race detector. Each number is the growth for
one more change, from *n* to 2 × *n* changes, in bytes:

| Case | Moment | Live memory | Charge |
|---|---|---|---|
| Names scattered over full leaves, one new or one removed for each change | After the steps | 66,114 | 283,983 |
| The same | At the last `Name` of a leaf in `build`, the highest | 255,099 | 283,983 |
| The same | After `build` | 140,124 | 283,983 |
| The same | After `End`, before the letting go. **Above the charge**, by what Go rounds up | 139,897 | 133,650 |
| The same | After the letting go | About 0 | 0 |
| Names scattered over leaves of 32,856 bytes, with *n* = 60 | After the steps | 41,496 | 141,090 |
| The same | At the first `Name` | 123,609 | 141,090 |
| The same | At `Name` *n* / 2. **2.2% above the charge** | 144,132 | 141,090 |
| The same | At the last `Name` of a leaf in `build`, the highest. **16.7% above the charge** | 164,722 | 141,090 |
| The same | At the first `Name` of the inode file | 82,593 | 141,090 |
| The same | After `End`, before the letting go. **21.5% above the charge** | 82,358 | 67,760 |
| The same | After the letting go | About 0 | 0 |
| 4 KiB at the start of each slot of 8 KiB | The highest before `Check` | 8,592 | 9,249 |
| The same | At the first and at the last `Name` of `Check` | 8,626 and 8,625 | 9,249 |
| Files with a short last chunk that grow | The highest | 18,983 | 22,094 |
| Empty files in a new directory | The highest | 1,925 | 2,868 |

**A changed record**, by a `SETATTR` of 10,240 and of 20,480 neighbouring files. The numbers have the old and the new blocks of the inode file
in them. The charge is 2,056 until `End`:

| Moment | The attributes | The size 0 and the attributes | Derived |
|---|---|---|---|
| After the steps | 766 | 862 | |
| In step 1 of `build`, at the last old block of records | 1,503 | 1,624 | 1,510 and 1,610 |
| Of that, what `build` adds | 736 | 760 | 736 |
| At the first `Name` of the inode file, after `Edit` | 1,023 | 1,120 | 1,300 and 1,390 |
| At the first and at the last `Name` of `Check` of the inode file | 1,024 and 1,025 | 1,120 and 1,120 | |
| After `End` | 515 | 515 | The charge is 520 |

**Points that fail one after the other** (§14, 13): after the third failed point the live memory was not above that after the first, with 400
and 800 chunks and with 400 and 800 names. The growth stayed within the rule at each of 17 moments.

**Many calls at once:**

- 16 `WRITE`s had fetched their old chunks when a seal came between their two looks. While they waited for more room, 60 KB more were live
  than before them. The limit of the test is 4 MiB, so all had let go of their chunks.
- 96 `WRITE`s to a chunk of 1 MiB each, by 32 callers and with a *B* of 32 MiB: at most 59 MB were live, and the sets and the rooms had 66 MB.
- Over stored, failed and slow points, both sets together were charged at most 16,768,832 bytes. The limit was 16,843,776, which is a
  `--max-dirty` of 16 MiB and 66,560 bytes.

**The end of a point**, one run of each benchmark on an Apple M5 Pro with 18 cores, without the race detector:

- The longest call of `LetGo` took 0.88 ms, and all 25 calls together 17.6 ms. The names have about 20 bytes and are scattered over 10^6
  entries, with steps during the point in the same leaves.
- No call gets room from `SetSpace(0)` before `End` until the letting go has ended:

| The sealed set is full of | Its charge | The charge of the live set | No room for |
|---|---|---|---|
| Names in a large directory | 120.1 MiB | 29.2 MiB, since both sets share the held leaves | 34.4 ms |
| Changed records | 120.5 MiB | 105.2 MiB | 6.0 ms |
| Changed chunks | 120.3 MiB | 120.2 MiB | 0.03 ms |

**Measured with part P6b, on 2026-12-28**, on one Mac, as the session relayed it. **The memory of an upload** (§14, 13): 32 uploads hang in
the store, and the blocks are chunks of 256 KiB. The live memory above that before `Put` was 16,847,296 bytes with a list of 64 chunks, and
16,810,864 with one of 128. Two copies for each upload are 16,777,216 bytes, and the limit of the test is 17,825,792. So a block that waits
has no copy.

## Assumptions

Each is my judgement.

1. A point starts at once if a call waits. One that stores blocks always writes `fsinfo`, also if the new root equals the old one.
2. A call that changes something gets `vfs.ErrJukebox` after a store failure. ADR 0064 §12 had `vfs.ErrIO`. **Since 2026-12-28** a read gets
   `vfs.ErrJukebox` too, by the owner's decision O9 (ADR 0069 §5). Before, this assumption left `vfs.ErrIO` for reads.
3. `COMMIT` ignores its file and its range, as today.
4. The times of §5 and §9, but for the 2 minutes (O2). The numbers of §8, the least `--max-dirty`, and that bulk calls come last. The flat
   charges, the factor 8 of a node, the 48 bytes for each entry of a leaf and the 3 KiB of a split are generous on purpose. So is the limit
   of 8 first looks at once.
5. The bound of 65,536 numbers in §3. 8 files or directories, and 32 uploads (43), at once in a point. One exclusive hold for all steps. At
   most 1,024 places in one hold of `LetGo`, 8 names in one call of `Missing` there, and 512 KiB of blocks (§13). By the 2 ms that ADR 0066
   §9 derives for a leaf of about 1,700 names, a hold with 16 such leaves would take about 30 ms. The longest hold that was measured took
   0.88 ms, on one fast machine (*To measure*). The rate of 32 uploads at once was measured on one store (43). The other numbers are not
   measured.
6. `vfs.ErrROFS` in a diverged or halted mount. `ErrNoEpoch` and `ErrInvalid` from `Swap` halt the mount.
7. That the macOS client tries again after `vfs.ErrJukebox` is from memory. For Linux, ADR 0033 read the code.
8. The new packages, the methods and their names, and the name `Halted`.
9. An operator whose store never takes one block prefers a mount that waits to one that drops data.
10. All signatures of §13 and §15, and the names in them. The code and the tests of P6a and P6b show that those of a call, of steps 1 to 6 of
    §4, of the end of a doubt and of the giving back work together. The crash test (§14, 8) runs them on the real `internal/volume` and
    `internal/block`. The tests of P6c show it for `New`, the waits, the driver and `Stop`, also on these two packages, and for the permits of
    `internal/sunrpc` with `internal/point` (§14, 11). Nothing has shown it yet with `internal/nfs`, which comes with P7.
11. `Missing` names no chunk of file data, since the step has the bytes. The numbers 2, 6 and 14 for a zero chunk and the three lower
    bounds of §13 are derived, and the tests of P4a must confirm them.
12. The sums of a directory are kept by range, with the split ranges. The first text of §3 kept them for each old block.
13. A `RENAME` in one directory is judged after both of its changes. So a tree that would be too deep only between them is no error.
14. `Used` of a file with changed data is an estimate until the point (§13). It can be too high by the bytes that a chunk replaces.
15. A call that needs a permit gets one before the bulk calls, whoever came first. The permit stays with the call until its reply is
    written. ADR 0069 §4 has two exceptions: a method that only reads gives the permit back when it ends, and a look before `Enter` or before
    `Flush` when the look ends.
16. A closed mount answers a change with `vfs.ErrJukebox`, as `internal/blobfs` does (§10). An ended context before the change does too.
17. A point that was in doubt gives no measure for *B* (§15).
18. `Listener` is there only for ADR 0074, and `SetSpace` is there for it too. v0.3 has `Listener` so that W1 changes no caller. It uses
    `SetSpace` at the end of a point (§4).
19. `Missing` refuses an entry that claims more than its length can have (§13). The decoder and `Splice` stay as they are, so such a file can
    still be read, and a truncate to 0 repairs it.
20. The move lock comes after the room, and `Step` takes it and gives it back (§2, §13). Another way would be to take it first and to
    reserve the largest need of a move before that. Each move would then wait for nearly the whole of the least *B*.
21. The first end of a mount decides, and a later one is not logged (§10). So a divergence that comes after `Halted` is in no log.
22. The numbers of neighbours in §8 are derived from the grid and from `couldJoin` in `internal/tree/splice.go`. Test 13 measures them.
23. The number of moves, and the place in the walk upward (§3). A list of the ancestors in the call was the other way. It grows with the
    depth, which a client chooses, and to check it the last look would need their records, and so their blocks. With the number, the move
    lock no longer prevents loops. It stays, so that a move that has all its blocks is not overtaken. The floor of 195 KiB in the charge
    of a walk is derived from the largest depth, also where the inode file has fewer levels (§8).
24. `Missing` names a node of a directory whose claims are false for certain in two cases beside the way to a place (§13):
    - **A range that fits after the step needs it**, as for a join. The call is refused if the node, or a needed one below it, breaks a
      rule when it is held. A node of level 2 can keep all rules, and the false one below it can be one that no rule needs. The call then
      succeeds.
    - **A range around the place contradicts itself:** it fits in one block, and its numbers of blocks say that it is split. This always
      refuses the call, also one that only adds a name, although `Splice` alone could make that change. To refuse is right, since the
      `Splits` of the step could be wrong. A later step could then leave out a join, and the point would fail and not one call.

    In all other cases, `Missing` does not refuse a call for such a node beside its way. `Splice` can make the change, and the `Splits` are
    right. To refuse it too would make the damage larger than it must be. An `ErrInvalid` for wrong sums of the sets is the same for a
    directory without nodes. Such a fault of strata is better found at the first step than at the point.
25. `NumberFree` counts the attempts of the running process only (§11). An attempt of an earlier process can still take effect too, and can
    name an object at a number that the new process gives out. The new process cannot know that. Both name the same base, so only one of
    the two can ever become durable. If the old one does, the mount diverges and stores nothing more. If the new one does, the store
    refuses the old one. Nobody was told that the old object is durable. This is what stays open of #141. The configuration
    `ConsistencyPoint_CrashReuse` has this case. That the store refuses the old one is taken from `FsinfoSwap.tla` there.
26. After a seal, the letting go counts the changes of the sealed set alone (§3). The first text of §3 did not say it. The rule is derived
    from the history that §3 gives, and the run of `ConsistencyPoint_NoJudgeSealedAlone` confirmed that history.
27. The sizes in `ConsistencyPoint.tla` stand for the real ones: two names in a leaf, two records in a block, and no nodes above the
    leaves. So the model shows no join at a higher level and no lost node. Test 2 of §14 must.
28. For a slot that it copies, a call reserves the larger of two: the capacity of the new buffer, and the size of what it copies (§8). A
    look takes nothing before that room is there, and so `Look` gets the room (§3, §13). The other way was to accept a short time in which
    nothing counts such buffers. Then the rule of §8 would need a bound by the number of calls and the largest chunk. The price is that a
    call that could change something can wait for room also if it changes nothing in the end (§8).
29. A block of a directory is charged by block and not by directory (§8, §13). The other way was to charge it now for each directory that
    needs it. That would bound the memory also for a plain bucket that somebody changed. It needs marks for each pair of a directory and a
    block, and a payer for each pair in four places: a step, the letting go, the end of a point and a giving back. The rules on who pays
    are where the reviews of this part found most faults, and no sound filesystem of v0.3 needs it. ADR 0063 §5 calls the input of a plain
    filesystem hostile, so this is a gap that is accepted and not one that was overlooked.
30. No call gets room between the end of a point and the end of the letting go (§4). The price is that calls that wait for room wait for the
    letting go too. That took up to 34.4 ms after a sealed set of about 120 MiB, on one fast machine (*To measure*). The other ways were a
    charge that can pass `--max-dirty` for a whole outage, by about 45% in a worked example, a full charge for every block at `End`, or a
    higher charge for each name.
31. A judgement of `LetGo` that fails makes the charge too high, and nothing is logged for it (§13). `LetGo` returns only whether there is
    more, and this is a fault of strata that no known history reaches.
32. `SetRecord` refuses a move for which the step did not ask, and `IsBelow` a directory that the run created (§13). The first contract let
    `IsBelow` use the parents that the step had set. Then an answer noted before such a change could be wrong after it, in the same run or
    in the next one. The other ways were a comment alone, or to refuse `IsBelow` after a move and a second move in one step. Those would
    still accept a move for which nobody asked. A step of v0.3 moves at most one directory, so nothing that is needed is refused.
    - **The `Generation` of the target** (§13) is 64 random bits, and no step can change it. A new directory with the same number has the
      same one with a chance of 2^-64 (ADR 0065 §4). The counter of `change` would not do: each change of the directory moves it, so a
      `chmod` would begin the walk again.
    - **That each directory has a name in its `Parent`** is the caller's duty (§13). A step that breaks it can store a parent that is not
      in use: it moves a directory below one that it frees, or it creates one with a `Parent` in which it does not link it. A later
      creation that gets the number can then close a loop. Checks for the two cases alone would not replace the duty. A directory that is
      linked nowhere passes them, and the next step can then free its parent. To look for the name itself would cost a search by number.
    - **A changed plain bucket** can break the duty in the stored root. Then a loop can be stored, as such a bucket can have one already. A
      walk that meets it ends with `vfs.ErrIO`.
33. Exemption E27 (§10). The coordinator of this work asked about the walk, the marks and the failed judgement. The flags of one run are
    there too, since `SetRecord` now depends on one of them. What a step makes of an object needs no exemption: `Codec` judges each such
    step, and refuses the wrong ones (ADR 0065 §6).
34. How much room a call asks for (§13): the need alone, at most two times, if it seems to be whole, and else at least 2 MiB and then twice
    the last room. By the charges of §8, a `CREATE` in a directory of 10^6 names needs about 1.0 to 1.2 MiB, and a `RENAME` between two such
    directories about 2.1 MiB (derived). So most cold calls ask one time or two.
    - **Two exact requests, and not one:** the second is for a seal that comes while the call waits. A second seal can make that one too small
      too. Then the steps follow, so the bound holds.
    - **The price:** while a need is not whole, the call can ask for more than it will need, and wait where less would have fitted.
    - **The other ways:** to ask for `Charge` alone each time costs a cold call about 7 places at the end of the line. To ask for the least
      *B* after 2 MiB makes a call wait for an empty live set although a little more room would do.
    - **"Whole" is a guess** from the kinds of the blocks in `Refs`. `internal/change` knows it for certain. But a method for it would only
      save a request now and then, and the bound does not need it.
35. At most 8 fetches of one call at once, as in `internal/tree`. The scheduler of `internal/block` bounds all of them together.
36. The clock is read in each run of `step`, in the hold of the gate, and not before `Look` or `Apply` (§13). The first text of §13 asked for
    a check there too. It would not replace the one in the hold, since a call can wait for the gate after it. It would only save a call whose
    clock has ended a place or the gate for a moment.
37. A `Ref` stays in the list of a point one time (§13). The block layer would also skip the second one. But `Report.Sent` and a later `Store`
    are simpler without it.
38. Exemption E28 (§10). The other way was a machine with the states of a `Pass`. It would refuse one more call than the two flags do, a second
    `End`, which is allowed.
39. `Step` wakes the point too, and not only `Budget.Take` (§13). Without that, a call that began to wait while the live set was empty would
    wait until something else starts a point. The other way was a timer that looks at the line.
40. The order of the errors of `build`: a fault, then the end of `ctx`, then a store failure (§13). A second try would meet the fault again, so
    nothing is won by hiding it.
41. A set and its point need at most about 1,350 bytes for a changed record before `Edit`, and about 880 after, beside the new block (§8). That
    is counted from the types. Test 13 measured about 1,370 and 610, on one machine (*To measure*). The charge is 1.5 KiB, which leaves about
    425 bytes with the unused charge of the new block. The other way was to keep 1 KiB and to give the point the files and the records one
    after the other. That needs a new method of `internal/change`, and saves so little that the next new field would break the rule again.
42. What Go rounds up is a part of the rule of §8, and not of the charge. The bound of a quarter follows from the sizes that Go 1.27.4 gives
    (*Sources*). Another version can have others. The other ways:
    - **To charge the held blocks what Go takes for them.** That mends only the moment after `End`. In `build`, the copy of the text of a leaf,
      its entries and the new leaves are rounded too. For leaves of 32,856 bytes that way adds 8,104 bytes to the charge of a change, and
      23,632 are missing there (*To measure*).
    - **To charge every block and every buffer what Go takes.** The largest `RENAME` would then need up to about 5,090 of the 5,120 KiB of
      the least *B* (derived). So little is left that the next change could move the least values, which the owner has accepted. The argument
      that the end of a point never raises the charge would have to be made again. And the charge would depend on the version of Go.
    - **To put it into the constant.** It grows with `--max-dirty`, so it is none.

    The price is that a user must count with up to a quarter of `--max-dirty` more. Sets of file data with the default chunk size do not need
    it. Go also takes up to twice the live memory (§8), so the quarter is the smaller part of what `--max-dirty` does not show.
43. 32 uploads at once stay, for a point and in the block layer. **This departs from the rule of ADR 0063 §13**, which asks for the smallest
    number that reaches 90% of the best rate. By the measured steps that is 128, for both sizes. The rule does not count the memory, and it
    does not ask if anybody can use the rate:
    - **What 32 give:** 374 MiB/s with blocks of 1 MiB, about 3 Gbit/s. A client on 1 Gbit/s cannot use more.
    - **What more would cost:** 64 at once need 64 MiB more for their copies, or up to 118 MiB more with deflate, where the bound of 256 MiB
      stops them (derived). That is in the constant of §8, which every mount has whatever its link is. 128 at once need up to 192 MiB more.
    - **What 64 would win:** 25% with blocks of 1 MiB, and 80% with blocks of 64 KiB. §7 says why the second wins nothing for a point now.
    - **When to look again:** if somebody with a link of 10 Gbit/s writes much, or if small files at once turn out slow. To allow 64 for
      metadata alone costs little memory, since such an upload needs 128 KiB. The number is in one place of `internal/point` and in one of
      `internal/block`.
44. A `Store` that gives `block.ErrInvalid` or `block.ErrChanged` halts the mount (§5). The first text did not name this case. A second try
    would fail too, or it would hide that somebody writes into a sealed buffer. All other errors of a `Store` are tried again, a failure of
    the sealer included, since they can pass.
45. After a failed upload the running ones go on, and nothing cancels them (§13). To cancel them would end the point sooner. But their blocks
    would be sent again, and a `PUT` that was cut can take effect all the same.
46. After a doubt, the root and the counter are compared, and not the root alone (§5).
47. The names in `run.go` and `bucket.go`, exemption E29, and that the end of a point has two functions (§13). One function would need a way
    to answer the waiting calls in its middle.
48. The means of §7: about 19 ms for a swap, 47 ms for a point with one upload, and 83 ms for one with seven. The probe prints no mean. They
    are estimated by straight lines between the percentiles, so they can be wrong by a few ms.
49. `Report.Sent` of a swap is 0, although `fsinfo` has up to some KiB (§13). Else a point without an upload would give a measure for *B* that
    says nothing about uploads. `Took` has the time of a settling read in it, which can only make *B* smaller.
50. One goroutine drives the points, and each try runs in another one (§13). The other way was a mutex as the point lock, and tries in the
    goroutines of the calls. Then a call that gives up would have to hand its point on, and the end of a mount would need the lock that a
    hanging point has.
51. No assumption any more: a clean stop tries the last point again until its 60 s are over (§6, §13). The owner decided it on 2026-12-28 (O7).
    The first text named one last point. What stays my judgement is that the pauses of §5 hold there too, with a stop as a waiting call.
52. An interval that ends over an empty live set begins again (§13). So a change that nobody waits for is at most one interval old when its
    point is due. The other way was a hint at each change, in the hot path of every `WRITE`. An `Interval` of 0 is 5 s, as for the flag.
53. A held call keeps its room (§13). To give it back would need another wait for room after each hold, and calls behind it could overtake it.
    The price is less room for `UNSTABLE` `WRITE`s for up to 30 s while the store is `Failing`.
54. A panic in a try halts the mount and does not end strata (§13). `Halted` already means that strata does not trust its next root, and the
    changes that are only in memory can still be read and copied out. After a panic in `end` or `letGo` that is not sure.
55. A doubt that ends as not stored counts as a failure, and does not begin the pauses again (§13). The bridged times of §9 count such a pause.
    If a call begins to wait during a long pause, that pause ends after 5 s.
56. The statuses in a `Closed` mount, and that `COMMIT` gets `vfs.ErrIO` in `Diverged` and `Halted` also if no set has a change (§13). §9 says "every
    `COMMIT`".
57. `StopPrefetch` comes when `Stop` is called, and so after the 10 s for the running calls (§6). The first text had it at the start of these
    10 s, and ADR 0063 §12 said the same. That ADR gives one reason: a fetch that nobody waits for holds no slot during the final point. That
    still holds. In the 10 s a prefetch can hold a slot, as in normal work, and `Points` needs no second method for a stop.
58. The six lines of the log, their levels and their texts (§13). A late point is an Info, since a slow link is normal work (§9). The error of
    `Stop` is not logged here, since its caller prints it.
59. `Space` is built now, although no store of v0.3 calls it (§13). It shares `SetSpace` with the letting go, and the rule for both belongs
    into one place.
60. The names in the files of P6c, and exemption E30.
61. The count of `Stop` calls a change lost although a write of `fsinfo` that ended as not stored can still have it (§13). The other way was to
    count every change as not known to be stored until the next stored point. A set that went back is one with the live set, so the count
    would then also name changes that no swap ever had. The user does the same in both cases, and looks what is there after a new mount.
62. A clean stop cuts off the `Settle` of an idle doubt if no set has a change (§13). Before that `Settle` starts, and in its pause, `Stop`
    ends at once in the same state. So a user would else wait up to 60 s for an answer that nobody needs. The other way was to wait, since
    the read could still find another writer. The next mount reads `fsinfo` itself, and no change of this one can be lost.

## Alternatives considered

- **Make the change first, and leave it out at the point if a block is lost.** An earlier draft did so. It needed many more rules, and
  a review found faults in most of them.
- **Fail the whole point for one lost block**, as today. That is #44 and #199.
- **A fixed size of a point.** At 10 Mbit/s a point of 128 MiB takes 107 s. A smaller fixed size makes more points on fast links.
- **Defer a write to a sealed block**, as WAFL does. A writer of one hot chunk would then wait for each point. A copy is cheaper.
- **Upload data before the seal.** A chunk that is written again is uploaded twice, and ADR 0061 §3 needs all names first.
- **A minimum time between two points.** One client makes the same points then, only later. For many, the running point gathers them.

## Consequences

**Better:** what a client was told is done survives a crash. A damaged place refuses its own changes and touches nothing else, but for
the exception of §3. Many clients share a point. A store that is briefly away causes a pause and not an error. A slow uplink needs no
setting.

**Worse:** a program that makes files one at a time gets about 12 to 21 calls per second (§7). Old metadata stays in the bucket until
v0.4. After an error, a change can still become durable. Some calls fetch before they are answered. `Missing` must never name too few
blocks. A fault of strata itself in one file stops the changes of the whole mount. Hard to change later is the promise that a call
changes nothing if it fails for a damaged block.

**What stays possible:** the write cache (§15), SMB, and the cleanup of v0.4 (ADR 0061 §3). A replica (#266) can copy a stored root at
any time, since each point has a complete list of its new blocks, children first.

## What the accepted ADR changes elsewhere

**Duties of accepted ADRs that are met in another way, and one that is replaced.** They asked how a point gets past a block that it
cannot read. Here the point has the block, or the call was refused. The duties that this ADR cites as ADR 0064 §14 stand in
*Consequences* there, under "The duties of ADR 0068":

| Where | What it asks | How it is met |
|---|---|---|
| ADR 0064 §12 | `vfs.ErrIO` for a store failure | A call that changes something gets `vfs.ErrJukebox`, and has changed nothing. ADR 0069 §5 gives it to a read too |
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
| ADR 0065 §16 | Count the memory of `Edit` | As asked: 64 KiB for each block with a changed record, and 1.5 KiB for each record, which has its 264 bytes |
| ADR 0066 §14 | Bound the memory of the changes of a directory | As asked: each name, each old block with its decoded form, and each new block is charged, and `--max-dirty` bounds the charge |

**The files that change**, in part P1 unless a line says otherwise. All changes of P1 are made since 2026-12-27:

- `docs/DESIGN.md` §5 (the "deferred" of step 1, held blocks, `SETATTR`, the triggers), §9, §11, §12, §14, §15 and §16, and the status
  after a store failure in §4. `docs/vocabulary.md` (§10, §11). `docs/adr/exemptions.md` has the rows E22 to E25, with their symbols. The
  row E26 and the change of ADR 0065 §7 and §16 came with the contract of part P5b, the row E27 with its code, the row E28 with the
  contract of part P6a, the row E29 with that of part P6b, and the row E30 with that of part P6c.
- With the contract of part P6b: the new numbers of §7 in `docs/DESIGN.md` §9, §12 and §14 and in ADR 0074, and the row `Uploads` of ADR 0063
  §13 (Assumption 43).
- With the contract of part P6c: ADR 0063 §12, on when prefetch stops at a clean shutdown (Assumption 57).
- Cross-references in ADR 0042 (`SETATTR` and the failed point are settled here), in ADRs 0064 to 0066 at the sections above and for
  `Missing`, in ADR 0067, whose §9 also has the rule for an idle read that is cut off, and in ADRs 0002, 0003, 0005, 0012, 0014 §7, 0023 and 0033 (what holds for the new backend is here).
- ADR 0063 §17: the `PUT` times of 2026-12-23. Its §6, §9 and §12: the held blocks, and who fetches during a point and a stop. ADR
  0061 §9 and §10: the row 0068 without "deferral", and conformance rows for `Commit`, for the status of a diverged mount, and for
  `--max-dirty` 0. Its §1, §3 and §11: `SETATTR`, when a point starts, and what gets worse.
- At the cutover, `README.md` on what a crash can undo and on `--max-dirty`, and `CHANGES`, as ADR 0061 §12 says: names and
  attributes wait by default, `--async-namespace`, and `BREAKING:` for `--max-dirty`.

## What this does not decide

- What ADRs 0069 to 0072 and 0074 have, and cleanup, snapshots and rollback (v0.4).
- Whether 64 calls for each connection are enough now that calls wait. A measurement at the cutover shows it.
- Hard links (#14). Two directories can then share a block. Before `LINK` is built, its ADR must charge a directory block for each
  directory that needs it: the old block at its full charge, one time for both sets, and one new part for each set (§8, §13).
- How a mount recovers from `Diverged` or `Halted` without a restart, and how a name is removed whose record is in a lost block.

## Sources

All web pages were read on 2026-12-25, through a tool that returns excerpts. `nfs(5)` and `clnt.c` were read twice.

- The owner's run of `strata-measure` on 2026-12-23, as the session relayed it. The simulation that §7 names is the session's.
- The owner's runs of `strata --check` and of `strata-measure --probe swap` and `--probe throughput` on 2026-12-28, as the session relayed them.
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
- Go 1.27.4, `src/internal/runtime/gc/sizeclasses.go`, read in the installed copy on 2026-12-28: the fixed sizes up to 32,768 bytes, and the
  page of 8,192 bytes. That larger memory comes in whole pages was measured by the session.
