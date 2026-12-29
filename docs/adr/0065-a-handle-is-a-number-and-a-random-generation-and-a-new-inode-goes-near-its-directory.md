# 0065. A handle is a number and a random generation, and a new inode goes near its directory

**Status:** Accepted on 2026-12-23. The owner accepted the layout of the record with its
reserved space (§13, O1), and the random generation, with which "never" is a chance and not a
certainty (§13, O2).
**Date:** 2026-12-23
**Revised:** 2026-12-23 — made exact after the code of PR P1. The list of invalid arguments in §12
gains the cases that `NewCodec` and `Relink` also refuse, and says when `Release` judges number 1.
Each case is a fault of strata. A client can ask to move a directory into itself, but the check of
§9 refuses that before `Relink` is called. §11 names the helper `decode`. No rule of the format,
no decision and no test of §15 changes.
**Revised:** 2026-12-23 — made exact before PR P2. §12 says that `Edit` reads the old blocks in
parallel, how it finds those that fail, and when it stops early. It did not say if the reads run one
after another. `BlocksError` now also names blocks that were not tried. §12 settles what `FileRecord`,
`Free`, `Read`, `ReadBlock` and `Edit` do where two readings were possible. §15 gains tests 35 and
36, and more cases in tests 14 to 16, 18 and 26. The package now also imports `internal/block`. No
rule of the format and no decision of the owner changes.
**Revised:** 2026-12-23 — made exact before PR P3. §7 says that a forgotten block loses its roles, and
settles the other points of the placer where two readings were possible. The session ran its model
again with these points, and the tables of §7 have the new numbers. The memory of the placer is
measured, and is less than 3 MB and not about 1 MB. §11 and §12 follow. In §15,
tests 30 and 34 are exact, and test 36 gains the cases that the review of P2's code asked for. No rule
of the format and no decision of the owner changes.
**Revised:** 2026-12-24 — for ADR 0066. It says what a directory's record holds. §2 gives
the rule `Directory` and points to it. In §12, `Record` gains `Dir` and `Used`, and `RecordError.Err` a use. The
vectors R5 and R6 are in ADR 0066 §12. No byte that this ADR defines moves, and R1 stays valid. ADR 0066 §8
applies §10 here to the changes of a directory that a point cannot store: they wait. §13 points to the
direction for a version in `flags`, and changes no layout.
**Revised:** 2026-12-24, second — made exact after the code of the directory record. §2 says that the rule
`Directory` judges `used` before the root. It no longer says that the fields of ADR 0066 are zero in
every directory, since the code of ADR 0066 is there now. §12 names the import of `internal/dir`, and
when `RecordError.Err` is nil. No rule of the format and no decision of the owner changes.
**Revised:** 2026-12-24, third — for ADR 0067. The upper 4 bits of the two bytes at 60 are now the version
of the record, as the owner accepted (§13, O1), and `flags` has the other 12. The version is 0, so no byte
that v0.3 writes changes. Corrected in place: *Context*, §2, §3, §5, §6, §12, three places of §13, test 4 of
§15, the duty of ADR 0067 in §16, Assumption 17, and a bullet of *Consequences*. The four points that §13,
O1, left open are settled. The quotations of the owner and the layout that the owner accepted stay as they
were.
**Revised:** 2026-12-25 — for ADR 0073, which compresses inode-file blocks in a plain filesystem. *Terms*
says what the figures of this ADR count. *What this does not decide* loses the question of `used` and the
total *bytes*, which ADR 0073 §13 decides: both count spans, as here. Nothing else changes.
**Revised:** 2026-12-27 — for ADR 0068, which meets the duties of §16. All but §9 are cross-references. A point leaves no
step out. A call gets every old block that its point will need before it changes anything, or it fails. So the rules
of §10 for steps that wait have no case left. §6, §7, §9, §10, §12, §16 and two later sections say so where they stood. §5
and §12 also say which status changes: after a failure of the store, a call that changes something gets `vfs.ErrJukebox`
and not `vfs.ErrIO`. §9 changes how two moves of directories are kept apart: by a number that the call compares
when it makes its change. The move lock is no longer held during a fetch, and §16 follows. No rule of the format, no
code of the package and no decision of the owner changes.
**Revised:** 2026-12-28 — with part P2 of ADR 0068, the model of the consistency point. The rule of §6 on a creation
that a point has sealed now also stands in §16, at the mask for `Learn` and at `Give`. A reader of §16 alone could miss
it. Test 22 says what it means for that test, and §16 asks for one more test. No rule and no code of the package changes.
**Revised:** 2026-12-28, second — the test for #42 is in part P5b of ADR 0068, and not in P5a (§16). Nothing else changes.
**Revised:** 2026-12-28, third — for the contract of part P5b of ADR 0068. The last block of the file is taught at the first
creation and not at the mount (§7), and block 0 only when a creation or a removal reads it. The table of §16 says so. No rule
of the format and no code of the package changes.
**Revised:** 2026-12-28, fourth — for ADR 0069. After a failure of the store, a read gets `vfs.ErrJukebox` too (its O9; §5, §12). §11 has the
symbol of the backend's code that sets the create verifier. A damaged parent no longer fails the listing of its child (§9).
**Revised:** 2026-12-29 — §11 names the function that sets the create verifier, as the code of ADR 0069 has it. Nothing else changes.
**Issue:** #15 (phase 3) and #107

## Context

**What forced a decision now.** Phase 3 of `docs/DESIGN.md` §14 builds the inode file. ADR
0061 §9 gives this ADR its scope: allocation, generation, the handle, `nlink`, the create
verifier and the locality of numbers. DESIGN.md §4 had a record of 256 bytes, but it did not
say these things:

- where the generation comes from;
- which bytes a handle has;
- when a number is used again, and which number a new object gets;
- which records are damaged;
- where a directory's parent is stored;
- where the totals for `FSSTAT` come from.

**What binds this ADR.**

- **The handle contract** in `internal/vfs/vfs.go`. A handle names one object for good, also
  after a crash that undid the creation. The object has the same handle after every restart.
- **The conformance suite.** `testHandleOfAnUndoneObject` makes objects before each of two
  crashes, with no `Commit` between them. All handles must differ. So a counter that only a
  consistency point stores is not enough: both mounts start from the same stored value.
- **The record cannot grow.** 256 bytes puts record *n* at byte *n* × 256. Every byte for
  something new comes out of `inline`, which ADR 0064 §1 gave 148 bytes.
- **v0.3 deletes no block** (ADR 0061 §3). So each extra block that a `CREATE` changes stays
  in the bucket for good.
- **One file that cannot be saved does not stop the others** (ADR 0064, *Consequences*). So a
  point can store some changes and leave others for later.
- **The envelope** is 10^8 files (ADR 0061 §2). The inode file is then 25.6 GB, and is never
  resident in memory.
- **Any change of what a bucket holds is a new format** (ADR 0045 §2). ADR 0067 §1 adds
  another way, a new level. Nothing here assumes it.
- **The input is hostile** (ADR 0063 §5). A client chooses the number in a handle. In a plain
  filesystem, whoever can write the bucket chooses every byte of a record.

The owner said on 2026-12-23: "I expect most users will use encryption and store large
files, like videos or other big data files."

**What this constrains.** ADRs 0066 to 0070 and v0.4. The normative text is in
`docs/DESIGN.md` §4 and §15.

**Terms.** A *number* is an inode number. A *block* here is an inode-file block, which holds
256 records. A *point* is a consistency point. A *step* is a change that a call makes in one
hold of the lock. Every size of a block is a plaintext size. Where this ADR counts stored
bytes, it takes that size as the stored one. That leaves out the 17 bytes or fewer that a stored block
adds. It also leaves out compression, which stores an inode-file block of a plain filesystem in a third
of its size or less (ADR 0073 §8). An encrypted filesystem compresses no metadata, so its figures
hold.

## Decision

### 1. Numbers

| Number | What it is |
|---|---|
| 0 | No object. Its record is always 256 zero bytes. NFS clients give the file id 0 a special meaning |
| 1 | The root directory |
| 2 to 2^39 − 1 | Every other object |

- **The record of number *n* is at byte *n* × 256** of the inode file, so it is in block
  *n* / 256.
- **The largest number is 2^39 − 1.** The inode file has at most 2^47 bytes (ADR 0064 §9). A
  number is compared with this limit before it is multiplied, because *n* × 256 wraps from
  2^56.
- **Numbers have 64 bits** in a handle, in a directory entry and in `Attr.FileID`. So file ids
  from 2^39 up stay free for v0.4.
- **The inode file's own record is not in the inode file.** It is in `fsinfo` (§3).
- **The inode file always consists of whole blocks.** Its `size` is a multiple of 65,536, and
  at least 65,536. The records that no object has used yet are zero, as every free record is.
- **No field holds a next number.** The file grows by whole blocks at its end. Each retained
  root has its own `size`.
- **In v0.3 the size never falls.** That is how the writer behaves, and not a rule of the
  format.
- **When no number is left**, a creation fails with `vfs.ErrNoSpc`.

**Why whole blocks.** A file with a short last block can only grow after that block was fetched
(ADR 0064 §7). If it were damaged, every point that makes it longer would fail, for the whole
filesystem. With whole blocks, the last block is like any other.

**What whole blocks cost.** Only a filesystem with fewer than 256 numbers pays. There, a point
that changes the inode file writes 64 KiB. For a hundred files, an exact size would write about
26 KB. So a point with one `CREATE` supersedes about 70 KiB in such a filesystem, and not the
30 KiB that ADR 0061 §3 first gave. If the first 254 objects are made one at a time, the
difference is about 8 MiB in all, once.

### 2. The record

| Offset | Size | Field | Value |
|---|---|---|---|
| 0 | 8 | `generation` | Not 0 (§4) |
| 8 | 2 | `type` | 1, 2 or 5 |
| 10 | 2 | `mode` | At most 07777 |
| 12 | 4 | `uid` | Any |
| 16 | 4 | `gid` | Any |
| 20 | 8 | `size` | Of the content |
| 28 | 8 | `used` | As ADR 0064 says |
| 36 | 24 | `atime`, `mtime`, `ctime` | Nanoseconds since 1970 |
| 60 | 2 | `version`, `flags` | `version`, the upper 4 bits: 0. `flags`, the other 12 bits, reserved: 0 |
| 62 | 2 | `depth` | 0 to 3 |
| 64 | 32 | `root` | The top block, or zero |
| 96 | 8 | `change` | 1 to 2^63 − 1 |
| 104 | 4 | `nlink` | At least 1 |
| 108 | 8 | `btime` | When the object was made (§8) |
| 116 | 32 | `attrs` | Reserved: 0. For the name of one block with the object's attributes (§13) |
| 148 | 108 | `inline` | Content of up to 108 bytes, or what the notes below say |

All integers are big-endian. `btime`, `attrs` and `flags` are new. `depth` had four bytes, and
its first two were always zero, so no byte of it moves. §13 gives the reasons for this layout.

**A free record is 256 zero bytes.** Every other content is a used record, a damaged one, or one of a
version that strata does not know.

A record that is not all zero is first judged by its version (ADR 0067 §3). Only version 0 comes to
the rules below.

**A used record must pass these rules.** They are judged in this order:

| Rule | Refuses |
|---|---|
| `Zero` | Any byte that is not zero in record 0 |
| `Type` | A `type` other than 1, 2 and 5, which are the values of `ftype3` for a regular file, a directory and a symlink. A `type` of 0 in a record that is not all zero is refused here |
| `Root` | A record 1 that is not a directory |
| `Generation` | 0 |
| `Mode` | A value above 07777 |
| `NLink` | 0, and for a directory also 1 |
| `Change` | 0, and 2^63 or more |
| `Reserved` | `flags` or `attrs` that is not zero |
| `Tree` | A regular file or a symlink that `CheckRoot` of ADR 0064 refuses. For a regular file of size 0, `CheckRoot` gets an `inline` of zeros. In every other case it gets `inline` as it is |
| `Verifier` | In a regular file of size 0: byte 8 of `inline` above 1; bytes 0 to 7 not zero while byte 8 is 0; bytes 9 to 107 not zero. This rule alone judges those 108 bytes |
| `Target` | A symlink with a `size` of 0 or above 4,096, or with a `depth` above 0 |
| `Parent` | In a directory: a parent of 0 or above 2^39 − 1; a parent other than 1 in record 1; a parent equal to its own number in any other record |
| `Directory` | A directory whose `used` is not its `size`, or whose `size`, `depth`, `root` and bytes 8 to 107 of `inline` break a rule of a root in ADR 0066 §9. `used` is judged first |

- **Every `uid` and `gid` is legal**, 4294967295 included. So #165 stays open.
- **Every time is legal**, `btime` included. A time is a signed 64-bit count of nanoseconds
  since 1970. It covers 1678 to 2262. A client of NFSv3 can send only 32-bit seconds, which
  fit. A time outside the range, which only a wrong server clock can give, becomes the nearest
  end. Go's `UnixNano` is undefined there, so the code compares first.
- **No rule compares two times.** A file can have an `mtime` before its `btime`, because a
  client can set the `mtime`.
- **Each record is judged alone.** A damaged record does not make the other 255 unreadable.
- **A damaged record is never changed and never given out.** A new version of its block
  carries its bytes as they are.

**The forms of a symlink** are those of a regular file: inline up to 108 bytes, else one
chunk. `size` is the length of the target, and `used` follows ADR 0064. A target of 109 or
more NUL bytes is a hole, because a chunk of zeros always is one. Such a target is valid
UTF-8, so `Symlink` accepts it, and it reads back as it was. It needs no rule of its own.

**A directory** keeps its parent in bytes 0 to 7 of `inline`, big-endian. The root directory
names itself. ADR 0066 §2 defines bytes 8 to 107, and the meaning of `size`, `used`, `depth` and
`root`. They are all zero in an empty directory.

**What else is in `inline` still fits in 108 bytes:** the verifier takes 9, the parent 8, and the
two totals of §3 take 16.

**An inode-file block has no magic and no version.** ADR 0063 §3 says that every decoder
checks its own. This ADR replaces that sentence for inode-file blocks:

- A header would move the records. *n* × 256 and 256 records in each block would both go.
- The version is that of the bucket, in `strata-config` and `fsinfo`, and each record has one of its
  own (ADR 0067 §3).
- In an encrypted filesystem the kind is in the block's name. A block of another kind does not
  open.
- In a plain filesystem an `indirect` block can be given as an inode-file block. Bytes 8 to 15
  of its header are zero and byte 0 is not. So its first record breaks rule `Type`, or `Zero`
  in block 0. The later records are parts of its entries, and the rules judge each of them.
- Magic would not stop someone who can write a plain bucket. That person can write a correct
  inode-file block too. Magic finds accidents, and the rules find those.

### 3. The inode file's own record

`fsinfo` holds it for the active root and for each retained root. It uses the same layout, but
it is a type of its own in the code. No function that judges a record of §2 accepts it. Its
rules are judged in this order:

| Rule | Field | Value |
|---|---|---|
| `FileType` | `type` | 0x0100. No record of §2 has it |
| `FileZero` | `generation`, `mode`, `uid`, `gid`, the four times, the 12 bits of `flags`, `change`, `nlink`, `attrs`, `inline` 16 to 107 | Zero. The version is judged first (ADR 0067 §3) |
| `FileSize` | `size` | A multiple of 65,536, from 65,536 to 2^47 |
| `FileTree` | `used`, `depth`, `root` | As `CheckRoot` asks for the inode-file layout. `used` is not 0, since record 1 is always used |
| `FileInodes` | `inline` 0 to 7 | *inodes*: the number of used records. From 1 to `size` / 256 − 1 |
| `FileBytes` | `inline` 8 to 15 | *bytes*: the sum of `used` over all used records. At most 2^63 − 1 |

- **The two totals answer `FSSTAT`.** A scan of 25.6 GB cannot. `inodes` is the number that
  ADR 0017 §4 pins, the root directory included and the inode file not.
- **They are here and not in fields of `fsinfo`**, so that each retained root has its own. A
  rewind then needs no count.
- **They are taken out before a `tree.Root` is made**, because `CheckRoot` wants all 108 bytes
  of `inline` to be zero.
- **They only inform.** Nothing is allowed, refused or freed because of them. So a wrong total
  must not make a point or a mount fail. If a new total would leave the range of the table, for
  the new `size`, it becomes the nearest end of that range. `verify` can count again.
- **The counter of `change` stays a field of `fsinfo`**, as ADR 0061 §9 gives it to ADR 0067.
  A rewind takes an old root, and the counter must not go back with it (§10).

### 4. The generation

**A generation is 64 random bits from `crypto/rand`, drawn for each new object.** The root
directory gets one when the filesystem is created. If the draw is 0, strata draws again. The
generation never changes while the object exists.

- **Nothing is stored or reserved for it.** So no crash, no rewind, no restored old `fsinfo`
  and no promoted replica can take it back.
- **How this meets "never".** It does not meet it with certainty. Take a handle of an object
  that is gone. If *k* later objects get its number, the chance that the handle reaches one of
  them is *k* / 2^64. For a million later objects on one number, that is 5 × 10^-14. Over a
  whole filesystem, *M* objects on one number give a collision between some two of them with a
  chance of about *M*² / 2^65. That is 3 × 10^-8 for a million objects on one number.
- **Why this is acceptable.** Every means that gives certainty needs a durable step before the
  handle leaves the server, and a rewind takes that step back. So it would be certain only
  until the first rewind. The owner accepted this. §13, O2, says what a collision would do.
- **If the random source fails**, `crypto/rand.Read` ends the program and returns no error
  (*Sources*). strata adds nothing to that. For the filesystem it is a crash: calls that were
  not answered are lost, and no handle with a weak generation leaves the server.

### 5. The handle

A handle has 17 bytes:

```
offset size field
0      1    form        1
1      8    number      big-endian
9      8    generation  big-endian
```

- **The form lets v0.4 add a handle for a file in a snapshot.** Such a file shares its record
  with the live file, so number and generation do not tell the two apart. That form needs a
  snapshot id that is never used again.
- **The encoding is a promise to clients that hold a mount.** A release that changes form 1
  makes every open mount stale. So form 1 stays as long as format 3 does.
- **A handle holds no filesystem id.** The random generation of the root directory already
  makes a handle of another filesystem stale. In a copy of a filesystem the handle keeps
  working, and that is what a promoted replica needs.

**What a call answers.** The record is the newest one, which the look-up of §16 finds:

| The handle | The status |
|---|---|
| Has another length than 17, or another form than 1 | `vfs.ErrBadHandle` |
| Number 0, above 2^39 − 1, or at or past the end of the inode file | `vfs.ErrStale` |
| Its record is free | `vfs.ErrStale` |
| Its record is used and has another generation | `vfs.ErrStale` |
| Its record is damaged, or of a version that strata does not know, or its block cannot be fetched | `vfs.ErrIO` |
| Number 1, and the record is free | `vfs.ErrIO`, since the root directory always exists |

- **A failure is never `vfs.ErrStale`.** A client that gets a stale handle drops the object. A
  short failure of the store must not do that.
- **ADR 0068 §3 and ADR 0069 §5 decide one case in another way.** If the block cannot be fetched because the store
  failed, the call gets `vfs.ErrJukebox`, and has changed nothing. That goes for a call that only reads too, since
  2026-12-28 (ADR 0069, O9). A block that the store does not have still gives `vfs.ErrIO`.
- **A free record is judged before the generation is compared**, so a handle with generation 0
  finds nothing.
- **A handle of format 2 has 16 bytes**, so it is refused as a bad handle.
- **A mount reads record 1 before it serves**, and keeps the root handle. If that record is not
  a sound directory, the mount fails.

### 6. The life of a record

A record moves between named states, so it follows the state rule (ADR 0018 §1). Its table is
`recordStates`, named `"record"`:

| From | Event | To |
|---|---|---|
| `Free` | `Allocate` | `Used` |
| `Used` | `Change` | `Used` |
| `Used` | `Release` | `Free` |

- **The state is not stored beside the record.** It is what §2 says of the bytes. A machine is
  built for each step, as for block knowledge (ADR 0063 §7).
- **`Damaged` and `Newer` have no edge.** So no call overwrites or frees a damaged record, or one of a
  version that strata does not know.
- **An illegal step is an error, and changes nothing.** `Allocate` of a used record would
  destroy a file. The table refuses it, also if the code that chooses numbers is wrong.
- **`Change` keeps the generation, the type and `btime`, and never adds or alters a verifier.**
  Record 1 is never released.
- **It is not security-relevant** (ADR 0018 §5). No policy reads it, and each step only follows
  a change that the call's own check allowed.

**A freed number is not given out before its removal is durable.** A number can be given out
only if its record is free in all three of these: the newest state in memory, what a running
point has sealed, and the last stored root. No running call may hold the number either.

- **Why.** Take a `REMOVE` of `D/a` that frees 700, and a `CREATE` of `E/b` that gets 700. Then
  directory *D* cannot be saved, but *E* and the inode file can. The bucket would hold an entry
  `D/a` that names 700, which is now the file *b*. Nothing would show that. The two calls share
  one record, so a point could not store one without the other. By ADR 0068 §3 a point leaves neither out, so this
  case cannot arise. The rule stays all the same (its §4).
- **A number whose creation was undone** can be given out again at once, if no point has sealed
  the creation. If one has, the number waits until a later point is stored.
- **It costs little.** A `REMOVE` is answered only after a point that holds it (DESIGN.md §5).
  So a client that waits for the answer finds the number free.

**A number is used again only where strata sees at no cost that it is free** (§7). v0.3 stores
no map of free numbers.

**What that does not bound.** Placement keeps the file dense while deletions and creations go
on in blocks that the mount knows. No placement bounds these two cases, because the survivors
cannot move:

- **Scattered survivors that nothing fills.** If 10^8 objects are left of all that were ever
  made, scattered evenly, the file has this size:

  | Objects ever made | The file | Without any gap |
  |---|---|---|
  | 10^9 | 256 GB | 25.6 GB |
  | 10^10 | about 2.36 TB | 25.6 GB |

- **Files that are deleted by age, with a few kept.** In the model of §7, 5% of the files of
  each directory survive. The file then has 12 times the least number of blocks.

What limits the damage:

- **A block whose 256 records are all free costs nothing.** It is a hole (ADR 0064 §4). So
  files that are made together and deleted together leave no cost.
- **A later release can end this growth without a new format.** v0.4's mark reads every
  inode-file block. It can tell the placer which numbers are free, for no extra request.

### 7. Which number a new object gets

This is how the writer behaves, and not a rule of the format. A later release may change it. The
*placer* holds what it knows in memory only.

For a new object in directory *D*, the placer takes the first of these blocks. In that block, it
takes the lowest free number:

1. **The block of *D*'s own record**, if it has a free record. Every creation changes *D*'s
   record too, so this block is read and written anyway.
2. ***D*'s current block**, if it has one with a free record.
3. **A block in which *D* freed records.** An object that was removed from *D* had its record
   there. The block must have at least 8 free records, and be no other directory's current
   block. It becomes *D*'s current block. If there are several, the newest is taken.
4. **The shared block**, for the first 32 numbers that *D* takes outside its own block.
5. **The known block with the most free records**, if it has at least 32. It must be no
   directory's current block and not the shared block. It becomes *D*'s current block. Of two
   equal ones, the lower is taken.
6. **A new block at the end of the file.** It becomes *D*'s current block.

The rest of the rule:

- **The shared block** serves all directories. When it is full or there is none, step 4 chooses
  the next one: the block that step 5 would take, else a new block at the end. If step 3 takes
  the shared block, there is no shared block until step 4 needs one.
- **A block is known** if the caller taught it to the placer, or if the placer began it. The
  caller teaches each block that a creation or a removal read, and the last block of the file
  at the first creation (ADR 0068 §13).
- **The placer knows no block at the start.** It never offers a number in a block that nobody
  has read.
- **The limits of memory.** The placer knows at most 8,192 blocks and follows at most 4,096
  directories. At these limits it needs less than 3 MB, measured (Assumption 7). It forgets the one
  that was used longest ago, but no current block and not the shared one. For each directory it
  remembers the 8 newest blocks of step 3. The current block of a directory that is forgotten is an
  ordinary known block again.
- **A block that is forgotten loses its roles**, for memory or by `Forget`. It is no directory's
  current block, not the shared block, and in no list of step 3. If it is learned again, it is an
  ordinary known block. The counts of the directories do not change.
- **At the end of the numbers**, no new block can begin. The same holds if the caller said that
  the file cannot grow (§10). If a step then needs a new block, the placer takes the known block with
  the most free records, whoever uses it. One free record is enough, and of two equal ones the
  lower is taken. The block gets no new role and keeps those it has. Only if no known block has a
  free record, `Take` fails.
- **The first 32 numbers** go to the shared block to keep small directories dense. A block for
  each directory would cost 655 GB at 10^7 directories of 10 files. That happens when a tool
  makes all directories first and the files after.
- **A hole is not looked for.** To reuse a hole saves no storage, since a hole costs nothing. It
  would save only numbers, and 2^39 numbers last for 170 years at 100 creations each second.

**The same rule in detail**, where two readings were possible:

- **A free record** is here one that the placer can offer. So numbers 0 and 1 never count.
- **The count of a directory** is the number of its `Take`s outside its own block, whichever step
  gave them, less its `Undo`s of such numbers. It is never below 0. Step 4 is for a directory whose
  count is below 32.
- **A full block keeps its role.** It stays *D*'s current block until *D* gets another one, and the
  shared block until step 4 chooses the next. If a record in it becomes free before that, it is
  used again.
- **The list of step 3** has each block once. A new `Give` makes the block the newest. The block stays
  in the list when it becomes a current block. It leaves only if 8 newer ones come, or if the block
  or the directory is forgotten. A `Give` of a number in *D*'s own block puts that block in the list
  too.
- **When the placer begins to follow *D*:** at the first `Take` that gives *D* a number outside its own
  block, or at a `Give` for *D* in a known block. A directory with room in its own block needs no
  memory. A directory that was forgotten begins again with a count of 0, no current block and an
  empty list.
- **What counts as used**, for the choice of what to forget. A directory is used by each `Take` that
  gives it a number, and by each `Give` for it in a known block. A block is used when it is learned
  or begun, and by each `Take`, `Undo` and `Give` of a number in it. `Knows`, and a `Learn` of a
  known block, use nothing.
- **When the placer forgets for memory:** only when it adds a block or a directory and has no room.
  It makes the room before it adds, so it never forgets what it adds. In a `Take`, it first chooses
  by the steps above, and then makes room, for the directory before the block.
- **Roles change last in a `Take`.** If it begins a block for a role while the memory is full, the old
  block of that role still has the role while room is made. So the old block is not forgotten then,
  also if it is full and was used longest ago.
- **A `Give` first forgets *n* as a directory**, and only then makes room for *D*. If the placer
  followed *n*, its place is free for *D*, and no other directory is forgotten.
- **A `Give` or an `Undo` of a number that is already free** changes no free record. All else is as
  for any other number. The block is used, a `Give` makes it the newest in the list of *D*, and an
  `Undo` lowers the count.
- **A `Take` that fails changes nothing**, and returns the number 0 with the error.
- **An `Undo` takes back the number and the count, and no more.** A block that the `Take` began stays
  known and keeps its role, and the placer's end does not go back.
- **If the object of an `Undo` was a directory**, the placer keeps what it knows of it. A later
  directory with that number can find an old count and an old list. These are only hints, so
  no number that is used is offered.

**What the model showed.** The session's second model follows this rule as it is written here, with the
details. It has no end of the numbers and no `NoGrowth`, so what the placer does there is not
modelled. The session ran it on 2026-12-23. *Blocks in use* is a multiple of the least number. *To
list* is the number of blocks that a listing with attributes of one directory reads.

The first pattern has 200,202 used records, in 200 directories of about 1,000 files that were
filled in turn. Then, 600,000 times, a random file is removed and one is made in a random
directory. A point follows every operation:

| | At the start | After 200,000 | After 600,000 |
|---|---|---|---|
| Blocks in use, no restart | 1.05 | 1.05 | 1.05 |
| Blocks in use, a restart every 20,000 | 1.05 | 1.07 | 1.09 |
| To list, no restart | 30.0 | 17.0 | 9.3 |
| To list, a restart every 20,000 | 30.0 | 24.5 | 18.0 |

After 600,000 operations, with fewer points:

| A point every | Blocks in use | To list | Blocks in use, with restarts | To list, with restarts |
|---|---|---|---|---|
| 1 operation | 1.05 | 9.3 | 1.09 | 18.0 |
| 50 operations | 1.05 | 9.2 | 1.10 | 18.5 |
| 5,000 operations | 1.05 | 10.1 | 1.10 | 107.1 |

So the file stays dense in each case. If points are rare and restarts are frequent, the files of
one directory scatter more.

Two other rules, for the same pattern. These rows come from the session's first, simpler model. It
reused a freed number at once, and its step 5 looked at 256 random known blocks:

| Rule | At the start | After 600,000 | The same, with restarts | To list | To list, with restarts |
|---|---|---|---|---|---|
| Always at the end | 1.00 | 3.99 | 3.99 | 770 | 770 |
| Without steps 3 and 5 | 1.07 | 3.69 | 8.73 | 17 | 253 |

Other patterns, for this rule. What *always at the end* gives comes from the first model:

| Pattern | Blocks in use | Note |
|---|---|---|
| 20,000 directories first, then 10 files in each | 1.00 | |
| 1,000 directories first, then 10 files in each | 1.00 | 43 blocks for 11,002 used records |
| One directory after another, of very different sizes | 1.20 | Always at the end gives 1.00 |
| 20 directories, each filled alone with 1,000 files | 1.05 | 5.0 blocks to list one |
| 300 directories filled at once with 1,000 files each | 1.06 | 36.2 blocks to list one. Always at the end gives 1,001 |
| Directories of 400 files deleted by age, 5% of the files kept, a restart every 100 directories | 12.4 | Always at the end gives 19.1. No placement bounds this |

If many directories are filled at once, the first 32 files of each are scattered in shared
blocks. That is why one of the 300 needs more blocks than a directory that is filled alone.

**What one `CREATE` costs in the inode file**, in a point of its own, derived for 10^8 files and
not measured:

| Superseded | In the block of *D* | In another block |
|---|---|---|
| Inode-file blocks, 65,536 bytes each | 1 | 2 |
| Level-0 indirect blocks, 16 + 1638 × 40 = 65,536 bytes each | 1 | 2 |
| The level-1 block, 16 + 239 × 50 = 11,966 bytes | 1 | 1 |
| **Together** | **143,038 bytes, about 140 KiB** | **274,110 bytes, about 268 KiB** |
| For 100,000 such calls, kept for good | 14.3 GB | 27.4 GB |

The right column is the worst case. If both blocks are under one level-0 block, it is 208,574
bytes, about 204 KiB.

**The weak side, and what ADR 0068 must allow:**

- **A sealed block.** DESIGN.md §5 defers a write to a block that a running point has sealed.
  With 256 records in a block, one point could then hold up a `WRITE` to every file of a
  directory, since a `WRITE` changes its file's record. So for the inode file, §5 there makes an
  exception, and ADR 0068 must seal the content of records and not the block. A change to a
  record waits for no point only because the record, or another one in its block, is sealed.
  ADR 0068 §1 goes further, and DESIGN.md §5 follows it since 2026-12-27: no write waits because
  something is sealed, in a file either.
- **One damaged block** affects 256 objects. Placement does not change that number. It makes
  them files of one directory, instead of files of many.

### 8. Link counts, `change`, `btime` and the verifier

**`nlink`** follows DESIGN.md §4 and ADR 0017 §3. One function, `Relink`, makes every change of
a count, creation included:

| A name is | A file or a symlink | A directory |
|---|---|---|
| added to *D* | its count + 1 | its count becomes 2, and *D* + 1 |
| removed from *D* | its count − 1, and it is gone at 0 | its count becomes 0, *D* − 1, and it is gone |
| moved from *D* to *E* | no change | *D* − 1 and *E* + 1 |
| moved inside *D* | no change | no change |

- **Nothing assumes that a file has one name or one parent**, so hard links can come later. A
  directory has exactly one of each.
- **A directory's count never goes below 2** by a removal in it. A count that was wrong stays
  wrong, and `verify` finds it.
- **A count that would pass 2^32 − 1** makes the call fail with `vfs.ErrMLink`, and nothing
  changes.
- **It is not a machine**, by ADR 0014 §8, until something implements `vfs.Pinner`.

**`change`.** Each step that changes records takes one number from the counter, and every record
that the step changes gets that number. So one `CREATE` gives the directory and the new file the
same number. That is enough, because a client compares the values of one object only. A call
that changes nothing takes no number. Gaps are allowed.

**`btime` is the time at which the object was made. v0.3 writes it from the first release.**

- **It equals the `ctime` that the creation gives.** The server's clock is read once for both, in
  the step that makes the object.
- **These set it:** `CREATE` of a new file, `MKDIR` and `SYMLINK`. The creation of the filesystem
  sets it for the root directory.
- **No call of v0.3 changes it.** `WRITE`, `SETATTR`, `RENAME`, and a `CREATE` of a name that
  exists, all keep it. `Codec.Change` refuses another value. That is a rule of the code and not
  of the format, so a later release can let a client set it.
- **Nothing shows it.** NFSv3 has no field for it, and `vfs.Attr` gets none now.
- **Why it is written and not reserved.** `change` and `nlink` are written from the start for the
  same reason (DESIGN.md §4). A time that was not stored can never be found later, and a zero
  would look like 1970.
- **A copy to a new filesystem does not keep it.** Each object there has the time of the copy.

**The create verifier** stays where ADR 0041 §10 puts it. The code that makes the object sets it
in the new `Record`, and `Allocate` writes its bytes. One method, `ClearVerifier`, removes it.
The calls that clear it are those of ADR 0041 §3.

### 9. The parent of a directory

`LOOKUP` of `..`, `READDIR`, and the check that a directory is not moved into its own subtree
need the parent from a handle alone, also after a restart. So the record holds it (§2).

- **A `Rename` to another directory writes the new parent** in the same step as the count
  changes. The moved record changes anyway, because its ctime does.
- **`..` reads the parent's record** to get its generation.
- **A parent that is no used directory is damage only in one case.** The child, looked up again
  in the same hold (§16), must still exist and still name that parent. Then the call fails with
  `vfs.ErrIO`. If the child is gone, the call fails with `vfs.ErrStale`. If the child names
  another parent now, strata starts again from the child. This holds for `LOOKUP` of `..`. For the walk
  upward, the number of moves takes the place of that second look-up, as the last bullet says.
- **A listing does not fail for it**, since 2026-12-28 (ADR 0069 §3). `READDIR` needs only the number of the
  parent, which the child's record has. With attributes, a parent that is lost or no used directory leaves
  `..` without attributes and handle. So a sound directory stays listable.
- **The walk upward ends** at the directory it looks for, at record 1, or at an error. A hostile
  bucket can make a loop. So the walk remembers one directory and compares each later one with
  it. It replaces that one after 1, 2, 4, 8 and so on steps. If the two are equal, the walk ends
  with `vfs.ErrIO`. So it needs constant memory, and ends after a small multiple of the length
  of the chain. The end of the call's context ends it too.
- **Two moves at the same time can make a loop**, if each checks before the other changes. So
  no move of a directory between parents may come between the check of another one and its change.
  ADR 0068 §3 makes sure of that. It counts such moves, and the call compares the number in the hold
  that makes its change. If another move came in between, the walk begins again. ADR 0068 §2 also
  has a move lock, which only a move of a directory to another parent takes. No block is fetched
  while it is held.
- **The walk can wait for a fetch at each step**, and then goes on where it was. The call holds the
  way to one ancestor at most: the nodes of the inode file down to its record, and the block. It
  lets go of them only when the walk goes on to the next ancestor, or ends. That is at most 195 KiB
  beside the top node, for any depth of the inode file (ADR 0068 §8). While the number of moves is
  the same, each directory that the walk has passed is still there and has the same parent (ADR 0068
  §3). So the walk does not look up the child again.

### 10. Crash, failed point, rewind, replica and damage

| Event | What it means for handles and numbers |
|---|---|
| A crash undid a creation | The number is free or belongs to another object. The old handle is stale (§4) |
| A crash undid a removal | The record is back, so the old handle works. No later object can have the number, since it was not given out yet (§6) |
| A point fails and the mount goes on | Number and generation stay as they are in memory. The next point stores them |
| A creation is undone in memory | Its generation is gone, and its handle is stale. The number can be given out again at once if no point sealed the creation, and else after the next stored point (§6) |
| A point stores some changes and not others | Each step is stored whole or not at all. A removal that was not stored keeps its number out of use. By ADR 0068 §3 a point leaves no change out, so this has no case |
| A rewind to a retained root (#247) | Objects that exist in that root have their old handles, also those that were deleted since. Objects made since are stale |
| A replica is promoted (#266) | As after a crash. An object that had not reached the replica is stale |
| Two copies of one filesystem were both written | A new object has another generation in each. A handle from one is stale in the other |

**A rewind must not take the counter of `change` back.** It keeps the highest value of all roots
in `fsinfo`. Else one object could show one value for two contents.

**If one record is damaged**, every call for that object fails with `vfs.ErrIO`. Its name cannot
be removed in v0.3, because its link count is unknown. The other objects of the block are not
affected.

**If a whole block is damaged or missing:**

- every call for one of its 256 objects fails with `vfs.ErrIO`. A listing without attributes
  still shows their names;
- a creation in a directory whose record is there fails with `vfs.ErrIO`;
- creations elsewhere go on. The placer never offers a block that nobody has read, and it
  forgets one that can no longer be read;
- the block is never written, since its other records are unknown. So their names cannot be
  removed in v0.3;
- if it is block 0, the root directory is in it, and the mount fails;
- a retained root can still name an older version of the block. A rewind is then the way out.

**ADR 0068 leaves no case for the rest of this section on steps that wait.** Before a call changes anything,
strata holds the block of each record that the call changes, and every indirect block that `Splice` will need. The point
takes them from memory, so it stores every step. If one cannot be had, the call fails and has changed nothing. It gets
`vfs.ErrIO` if the block is lost, which means missing, damaged or of an unknown version, and `vfs.ErrJukebox` after a
failure of the store. A creation is not refused because the block for its new record is lost. It takes a number in another
block, and gets `vfs.ErrIO` only when the file cannot grow and the known blocks are full (ADR 0068 §3). So the two moves
below are both stored. The text stays as the record of the duty.

**If a block could be read when the call was made, and cannot be read at the point**, the new
version of the block cannot be made. Only the steps that changed that block wait, with every
step that must be saved together with one of them. The point stores all others. A `Commit` that
covers a waiting step does not return nil.

**Two steps can depend on each other without a shared record or directory.** Take the directories
`/a/m/y/b` and `/z`:

1. `RENAME` of `/a/m/y` to `/z/y`. It waits, because the block of *m* cannot be read.
2. `RENAME` of `/a` to `/z/y/b/a`. It is legal only because of step 1.

A point that stores only step 2 leaves the loop *a*, *m*, *y*, *b*, *a*, which the root directory
does not reach. So this rule holds: **if a point leaves out a move of a directory to another
parent, it leaves out every later move of a directory to another parent too**, with the steps that
must be saved together with each of them.

**If an indirect block of the inode file is damaged**, all blocks under it are as damaged ones.
Two more things can then fail, because `Splice` must read such a block for them (ADR 0064 §7):

- **Growth**, if the damaged block is on the way to the end of the file. Then no new block can
  begin. The caller tells the placer so with `NoGrowth`. Creations go on only in blocks that
  exist. When those are full, a creation fails with `vfs.ErrIO`.
- **A block that becomes a hole**, if `Splice` must join its neighbour. Then the removals that
  emptied the block wait. By ADR 0068 §3 the removal that would empty it is refused instead.

### 11. The state and policy rules

- **The life of a record** is a machine (§6). `docs/vocabulary.md` V13 has its names.
- **The create verifier is exempt from the state rule: E18.** The code is `Record.Exclusive` and
  `Record.Verifier` in `internal/inode`. These write them:
  - `decode`, an unexported helper that fills a `Record` from the bytes. Only `Codec.Judge` calls it;
  - the code of the backend that makes an object: `(*stepRun).makeObject` in `internal/bucketfs`, the step of `(*FS).newObject` (ADR 0069 §8);
  - `(*Record).ClearVerifier`.

  The reasons are those of E15. The verifier is set only in the step that makes the object. One
  event clears it, which is legal from either value. So a table would refuse nothing. §2's rule
  `Verifier` pins its shape, `Change` refuses to add one, and the tests of ADR 0041 §11 pin its
  behaviour. E15 stays until ADR 0069 removes its code.
- **To decode a handle and to compare a generation is no policy.** Both say what a request
  names, and not who may act (ADR 0018 §2). So does the comparison of a verifier (ADR 0041 §8).
- **The placer has no named states.** Its lists are caches. A role of §7 says to which block a
  directory or the placer points, and no change of it is illegal. `NoGrowth` leaves two values: the
  end that no block may pass, and the error that `Take` then returns.

### 12. The package

`internal/inode` imports `internal/block`, `internal/dir`, `internal/tree`, `internal/fsm` and
`internal/vfs`. From `internal/dir` it uses only what a record needs: `Root`, `CheckRoot` and
`InlineSize`. From `internal/block` it uses only `Ref`, `Error` and the error values. It logs nothing. It holds no lock,
except one inside a call of `Edit` for the list of failed objects, and never during a fetch.

ADR 0067 §12 adds `StateNewer`, which prints `Newer`, and `*VersionError`. Where this section says that
`Judge`, a step, `DecodeFile` or `Edit` reports a damaged record with a `*RecordError`, a record of a
version that strata does not know gives a `*VersionError` in the same place. `Edit` returns the error of
the lowest such number of either sort.

```go
type Number uint64

const (
	Size             = 256         // bytes in a record
	PerBlock         = 256         // records in a block
	Root      Number = 1           // the root directory
	MaxNumber Number = 1<<39 - 1
)

// Raw is a record as the inode file holds it.
type Raw [Size]byte

type State uint8

const (
	StateFree State = iota + 1
	StateUsed
	StateDamaged
)

func (s State) String() string // "Free", "Used", "Damaged"; "State(N)" for another value

// Record is a used record. It is comparable. It has no field for the reserved bytes,
// because a record with one that is not zero is not used but damaged.
type Record struct {
	Generation          uint64
	Type                vfs.FileType
	Mode, UID, GID      uint32
	ATime, MTime, CTime int64 // nanoseconds since 1970
	BTime               int64 // when the object was made; Change keeps it
	Change              uint64
	NLink               uint32
	Tree                tree.Root // Inline is content only. All of it is zero for a directory
	Dir                 dir.Root  // of a directory (ADR 0066 §11), and zero for everything else
	Exclusive           bool      // Verifier holds a create verifier
	Verifier            [8]byte   // zero if Exclusive is false
	Parent              Number    // of a directory, and 0 for everything else
}

// Used is the field used: Dir.Size for a directory, and else Tree.Used. The total
// bytes of §3 is its sum.
func (r *Record) Used() uint64

// Codec judges and makes records. It is a value, and holds only the layout of a
// regular file, which RuleTree needs. The zero Codec returns ErrInvalid.
type Codec struct{ /* unexported */ }

func NewCodec(data tree.Layout) (Codec, error)

// Judge says what raw is as the record of n. The Record is valid only for
// StateUsed. StateDamaged comes with a *RecordError. For n above MaxNumber it
// returns the zero State and ErrInvalid.
func (c Codec) Judge(n Number, raw *Raw) (State, Record, error)

// These three make every step of a record's life. Each checks the number, then
// fires its event on the state of before, and then checks r. On an error the Raw is
// zero and must not be used. If Judge of the result does not give StateUsed and a
// Record equal to r, the error of Allocate and Change is ErrInvalid. That error need
// not match what Judge found, such as dir.ErrMalformed. The error for a damaged before
// matches both fsm.ErrIllegal and ErrDamaged.
func (c Codec) Allocate(n Number, before *Raw, r Record) (Raw, error)
func (c Codec) Change(n Number, before *Raw, r Record) (Raw, error)
func (c Codec) Release(n Number, before *Raw) (Raw, error)

func (r *Record) ClearVerifier()

// Relink makes every change of a link count (§8). from is nil for a new name, and
// to is nil for a removed one. The same pointer twice means one directory. On an
// error it changes nothing.
func Relink(r, from, to *Record) (gone bool, err error)

func NewGeneration() uint64
func NanosOf(t time.Time) int64 // the nearest end for a time outside the range
func TimeOf(ns int64) time.Time

func EncodeHandle(n Number, generation uint64) vfs.Handle
func DecodeHandle(h vfs.Handle) (n Number, generation uint64, ok bool)

// Rule names a rule of §2 or §3. String gives the constant's name without "Rule",
// and "Rule(N)" for a value that is no rule.
type Rule uint8

const (
	RuleZero Rule = iota + 1
	RuleType
	RuleRoot
	RuleGeneration
	RuleMode
	RuleNLink
	RuleChange
	RuleReserved
	RuleTree
	RuleVerifier
	RuleTarget
	RuleParent
	RuleDirectory

	RuleFileType
	RuleFileZero
	RuleFileSize
	RuleFileTree
	RuleFileInodes
	RuleFileBytes
)

// RecordError is damage. Number is 0 for a rule of §3. Err is nil for RuleDirectory
// if used is not size.
type RecordError struct {
	Number Number
	Rule   Rule
	Err    error // of CheckRoot, for RuleTree and RuleFileTree, and of dir.CheckRoot for RuleDirectory
}

// BlocksError says which blocks Edit did not get, in ascending order. Each could not be
// read, or was not tried because Edit stopped early. The first was always tried. Err is
// its error, and Unwrap returns it.
type BlocksError struct {
	Blocks []uint64
	Err    error
}

var (
	ErrDamaged  = errors.New("damaged inode record") // wrapped by every *RecordError
	ErrInvalid  = errors.New("invalid argument")     // a fault of the caller
	ErrFull     = errors.New("no inode number is left")
	ErrNoGrowth = errors.New("the inode file cannot grow, and its known blocks are full")
	ErrTooMany  = errors.New("the link count is at its limit")
)

// Mask says which records of a block can be given out. Record i is bit i%64 of word
// i/64, where bit 0 is the least significant one.
type Mask [4]uint64

// FileRecord is the inode file's own record (§3). Tree.Inline is zero. The zero
// FileRecord is an inode file without a block, from which a new filesystem starts.
// No fsinfo holds it.
type FileRecord struct {
	Tree          tree.Root
	Inodes, Bytes uint64
}

// DecodeFile returns the zero FileRecord and a *RecordError for a raw that breaks a rule
// of §3.
func DecodeFile(raw *Raw) (FileRecord, error)

// Encode returns ErrInvalid and a zero Raw if DecodeFile of the result would not give r
// back. So it refuses the zero FileRecord, a Tree.Inline that is not zero, and a value
// that would be cut.
func (r FileRecord) Encode() (Raw, error)

// Block is one block of the inode file.
type Block [PerBlock]Raw

// Free has a 1 for each record that is all zero. In block 0, record 0 has a 0. index is
// used for nothing else, and every value is allowed.
func (b *Block) Free(index uint64) Mask

// File reads the inode file and prepares its changes. It is safe for concurrent
// use.
type File struct{ /* unexported */ }

func NewFile(b tree.Blocks, c Codec) (*File, error)

// Read and ReadBlock return zeros for what is past the end of the file, and fetch
// nothing for it. For a number above MaxNumber, or a block above its block, they
// return ErrInvalid. They judge no record, so a damaged one is returned as it is. After
// an error the Raw is zero and the *Block is nil.
func (f *File) Read(ctx context.Context, at FileRecord, n Number) (Raw, error)
func (f *File) ReadBlock(ctx context.Context, at FileRecord, index uint64) (*Block, error)

type Changed struct {
	Number Number
	Raw    Raw
}

// Edit turns changed records into a change of the file for tree.Splice, and returns
// the new totals. The new FileRecord has them, and the Root that Splice returns. After
// an error every result is zero. Edit changes and keeps none of its arguments.
func (f *File) Edit(ctx context.Context, at FileRecord, changed []Changed) (e tree.Edit, inodes, bytes uint64, err error)

// Placer chooses numbers (§7). It is not safe for concurrent use.
type Placer struct{ /* unexported */ }

// NewPlacer takes the size of the inode file divided by 256. It knows no block. It
// returns ErrInvalid if end is not a multiple of 256 from 256 to MaxNumber+1.
func NewPlacer(end Number) (*Placer, error)

func (p *Placer) Knows(block uint64) bool

// Learn teaches a block. free has a 1 only for a record that is free in all three
// views of §6 and that no running call holds from Take. Learn has no effect for a
// known block, and for one at or past the placer's end.
func (p *Placer) Learn(block uint64, free Mask)

// Take chooses a number for a new object in dir. It does not offer the number again
// before an Undo or a Give, unless its block is forgotten and learned again. If no
// block has room, the error is ErrFull. After a NoGrowth that had an effect it is
// ErrNoGrowth, also if the end is that of the numbers. Beside an error the number is 0.
func (p *Placer) Take(dir Number) (Number, error)

// Undo takes a Take back, before any point has sealed the object. If n is outside the
// block of dir, it also lowers the count of dir by one (§7). It must not be called for a
// number that Allocate refused because its record is used. If the block of n is not
// known, it offers no number and only lowers the count. It never begins to follow dir.
func (p *Placer) Undo(n, dir Number)

// Give says that n, removed from dir, can be given out again, and that its block is
// one of step 3 for dir. It begins to follow dir if the placer does not yet. It also
// ends what the placer knows of n as a directory. If the block of n is not known, it
// does only that last thing: it offers no number and remembers no block. The caller
// makes sure that the record of n is free in all three views of §6, and that no
// running call holds n.
func (p *Placer) Give(n, dir Number)

// Forget says that a block can no longer be read. The placer offers nothing in it
// until it is learned again. The block loses its roles, and a new Learn does not give
// them back (§7). The placer's end does not change. Forget has no effect for a block
// that is not known.
func (p *Placer) Forget(block uint64)

// NoGrowth says that no block can be added to the file, whose stored size divided by
// 256 is end. end becomes the placer's end. The placer forgets every block at or past
// it and begins none. This lasts as long as the placer. NoGrowth has no effect if end
// is not a multiple of 256 from 256 to the placer's end.
func (p *Placer) NoGrowth(end Number)
```

**`FileRecord`, `File` and the reads:**

- **`DecodeFile` gives a `*RecordError` with `Number` 0** and the first rule of §3's table that is
  broken. For `RuleFileTree`, `Err` is the error of `CheckRoot`. If `CheckRoot` accepts the root and
  only `used` is 0, `Err` is nil.
- **The argument `at`** of `Read`, `ReadBlock` and `Edit` is the zero `FileRecord`, or one that
  `Encode` accepts. Any other is `ErrInvalid`, before any fetch.
- **Number 0 can be read.** `Read` then returns record 0, and `ErrInvalid` only for a number above
  `MaxNumber`.
- **An error of `ReadAt` passes through `Read` and `ReadBlock` unchanged.** A read that needs no block
  succeeds also after `ctx` has ended, as ADR 0064 §12 says.
- **The caller owns the `*Block`** of `ReadBlock`. Nothing else holds that memory.
- **`Free` says only what the bytes say.** So a free record 1 in block 0 has a 1, although it is
  damage. The placer never offers it.

**`Edit`:**

- **The new size** is the larger of the old size and the end of the block that holds the highest
  number in `changed` whose `Raw` is not zero. So it is always whole blocks. A zero `Raw` past
  the old end is no change. `Keep` is the old size.
- **It compares each old record with the new one**, and computes both totals from the
  difference. So no caller counts. The exact difference over all records is taken first, in
  arithmetic that cannot wrap. Then each total is put in the range of §3 for the new size, once.
- **`Chunks` has one chunk for each block in which the bytes of a record change**, and no other. A
  `Raw` that is equal to the stored one is no change. A chunk is the whole block, in memory that
  only the result holds. If all its records are free, it is all zero, and `Splice` makes the hole.
  A new block that lies between the old end and a changed block has no chunk, so it is a hole.
- **An empty `changed`** gives an `Edit` that changes nothing, and the old totals. With the zero
  `FileRecord` it is `ErrInvalid`, since record 1 is not in it.
- **It does not judge the step from the old record to the new one.** A change can be the sum of
  several steps, such as a removal and a later creation with the same number. The three methods of
  `Codec` judged each of them.
- **It returns `ErrInvalid`** in these cases, before any fetch:
  - `changed` does not ascend strictly;
  - a number is 0 or above `MaxNumber`;
  - `Judge` calls a new `Raw` damaged or newer;
  - record 1 is changed to zero;
  - `at` is the zero `FileRecord`, and `changed` has no record 1.
- **It returns a `*RecordError`** if a stored record that it must replace is damaged. It is that of
  the lowest such number. It is judged only after every block was read, so a `*BlocksError` comes
  before it.
- **It is the guard that `tree.Check` is not.** ADR 0064 §6 says that `Check` does not find a
  wrong `Edit`. A record that is not in `changed` keeps its bytes, also if it is damaged.

**How `Edit` reads the old blocks.** They are the blocks below the old end that hold a number of
`changed`. Each has 64 KiB of its own, so no two parts of a read share memory. At a point of ADR 0068, strata holds all
of them, so step 1 succeeds without a request (its §3 and §4). What follows on failures, waits and costs says what `Edit`
does if a block is not held.

1. **Read all of them with one `ReadAt`**, with one part for each block, in ascending order. If it
   succeeds, the reading is done.
2. **If it fails, look at the error.** Two kinds of error end `Edit` at once, unchanged (below).
3. **Otherwise read them again, in runs of 8 blocks**, in ascending order, with one `ReadAt` for each
   run. If a run fails, read each block of that run alone, in ascending order. A run of one block is
   already such a read, and is not repeated. **In this second pass, an object that failed is not asked
   for again** (below).
4. **If some blocks were not got, return a `*BlocksError`** with all of them. If all were got, go on. A
   short failure of the store then costs nothing but time.

- **Why one `ReadAt`.** It fetches each node once and up to 8 leaves at a time (ADR 0064 §5). For
  1,000 blocks at 10 ms each, that is about 1.3 s in place of 10 s. Each point waits for it. The
  numbers are derived and not measured. `internal/inode` starts no goroutine of its own.
- **Why runs, and not each block alone.** The first failure stops a `ReadAt`, so most good blocks can
  still be unread then. Block by block, one damaged block would cost each point the 10 s again.

**What the second pass remembers.** If a fetch in it fails with a `*block.Error`, `Edit` remembers the
`Ref` and the error. A later read of the same call that needs this object gets the same error at once,
and the block layer is not asked.

- **What it gives.** A bad node fails every block under it, up to 1,638 at level 0. Each of these
  blocks is still tried alone and named, but the node costs one fetch and not one for each block. The
  blocks under other nodes are read as usual.
- **What it does not remember.** The end of `ctx` is not remembered. Nor is a failure of step 1, so an
  object that failed there gets a second chance. A malformed node was fetched well, so it is asked for
  again, and is then normally in the cache.
- **What it costs.** An object that fails for the first time in a run is not asked for again when its
  block is read alone. The store has already tried it up to four times (ADR 0050). The next point
  asks for it again.
- **How.** The second pass has a `tree.Blocks` of its own, which embeds that of the `File` and
  replaces only `Fetch`. The list belongs to one call and only grows. It has no named states, so it
  needs no machine. Up to 8 workers use it at once, so a mutex guards it.

**The errors that end `Edit` at once**, in step 1 and in step 3:

- **An error that is no `*block.Error` and no `*tree.MalformedError`.** The type decides, as in ADR
  0064 §11. It is the bare error of the caller's `ctx`, or that of a goroutine that ended by `Goexit`.
- **An error that matches `block.ErrClosed`.** Nothing can be read any more.

Then `Edit` returns no `*BlocksError`, also if it had found bad blocks before. A panic of a fetch goes
through `Edit`, which has nothing to undo.

**The early stop.** An error that matches `block.ErrMissing`, `block.ErrDamaged`,
`tree.ErrMalformed` or `seal.ErrNewer` says something about a block. Every other `*block.Error` is a *store failure*, and
says nothing about a block. `Edit` counts the objects for which the read of a block alone ended with a
store failure, each `Ref` once. **At the fifth such object, `Edit` tries no more.** Nothing lowers the
count or sets it back. A failure of a run is not counted, since its blocks are then read alone.

- **What the `*BlocksError` then says.** It has the blocks that failed and every block that was not
  tried after them. It has no block that step 3 had already got.
- **Why it counts objects and not blocks.** One bad node fails many blocks, but says no more about the
  store than one bad leaf.
- **Why a success does not set the count back.** A block from the cache and a hole are successes too,
  and say nothing about the store. If each second block were cached, `Edit` would never stop.
- **Why it is not an error of the whole call.** One object can fail for good with a status such as 500.
  It must not stop every later point. So such a block is named like a damaged one, and the caller
  saves the rest. Under ADR 0068 §3 only the calls that need the object fail, and no point asks for it. So at a
  point `Edit` finds each old block in memory, and only a fault of strata could still lead to the second pass there.
- **What it costs if the store does not answer.** One fetch fails after about two minutes (ADR 0050).
  While the nodes that `Edit` has read stay in the cache, it waits for at most seven failures one after
  another, about 14 minutes: one in step 1, one of a run, and five of single blocks. If the top node
  is not in the cache, it waits for that node twice and for nothing else, about 4 minutes. No point
  could succeed in that time, because it must also upload.
- **What it costs a store that works.** Up to four objects that fail for good with a store failure stop
  nothing but the blocks that need them. With five or more among the objects that a point needs, the
  blocks after the fifth are not saved. That stays so at every later point that needs five such
  objects before them. Missing, damaged and malformed blocks are not counted, however many there are.
- **A bucket that is gone** gives `block.ErrMissing` for each object. That is no early stop, but each
  reply is fast, and nothing is tried again.

**If 8 fetches at once are too few for a point**, the limit in ADR 0064 §5 must change, or `ReadAt`
must take it from its caller. ADR 0068 or ADR 0071 decides that from a measurement. ADR 0068 needs no such change,
since its points fetch nothing.

**Invalid arguments.** The error for a fault of an argument is always `inode.ErrInvalid`. That
includes `NewFile` for a nil `Blocks` or the zero `Codec`. The cases that are not said above:

- `NewCodec` for the zero layout, and for `tree.InodeFileLayout()`, which has no inline content;
- `Allocate`, `Change` and `Release` of number 0 or above `MaxNumber`, and `Release` of 1. Each is
  a wrong number, so it is judged before the state of `before`;
- `Change` with another generation, type or `BTime`, or with a verifier that `before` does not
  have;
- `Relink` in these cases, all judged before `ErrTooMany`:
  - `r` is nil, or `from` and `to` are both nil;
  - `r` is the same pointer as `from` or `to`;
  - `from` or `to` is no directory;
  - `r` has a type that no record has;
  - a removal or a move, also inside one directory, of an `r` whose count is 0;
  - a new name for a directory whose count is not 0;
- `Take` for directory 0 or above `MaxNumber`. If the directory's own block is not known, `Take`
  goes on with step 2;
- `Learn`, `Give`, `Undo`, `Forget` and `NoGrowth` return nothing, and ignore what is out of
  range. `Give` and `Undo` do nothing at all if *n* is below 2 or above `MaxNumber`, or if *dir* is 0
  or above `MaxNumber`. `Learn` ignores the bits of 0 and 1 in block 0. No call ever offers 0 or 1.

**Errors for the backend.** Those of `internal/tree` and `internal/block` pass through, and the
backend maps them as ADR 0064 §12 says. The others:

| Error | Status | What it blames |
|---|---|---|
| `*RecordError` | `vfs.ErrIO` | The bucket |
| `*VersionError` | `vfs.ErrIO` | The bucket |
| `*BlocksError` | `vfs.ErrIO` | What its `Err` blames |
| `ErrFull` | `vfs.ErrNoSpc` | Nothing: a limit is reached |
| `ErrNoGrowth` | `vfs.ErrIO` | The bucket: a damaged block stops growth (§10) |
| `ErrTooMany` | `vfs.ErrMLink` | Nothing: a limit is reached |
| `ErrInvalid`, and `fsm.ErrIllegal` without `ErrDamaged` or a `*VersionError` | `vfs.ErrIO`, logged as a fault of strata | strata |

ADR 0068 §3 and ADR 0069 §5 decide one case in another way, as ADR 0064 §12 says too. After a failure of the store, a call gets
`vfs.ErrJukebox`, and has changed nothing. `*BlocksError` comes only from `Edit`, so only at a point, where
no call gets it as its answer (ADR 0068 §5).

**Seams for tests**, not exported:

- `newPlacer(end Number, l limits)`. `limits` has the fields `first` (32), `common` (32) and
  `freed` (8), which are the numbers of steps 4, 5 and 3. Its fields `blocks` (8,192), `dirs`
  (4,096) and `perDir` (8) are the three limits of memory. Each field must be at least 1, and
  `blocks` at least `dirs` + 2. Then there is always a block to forget, since each directory has at
  most one current block and there is one shared block.
- `drawGeneration(fill func([]byte)) uint64`. It fills 8 bytes, reads them big-endian, and does
  so again for 0. `NewGeneration` gives it `crypto/rand.Read`.

**The seven decoder rules of ADR 0063 §5.** A record has a fixed size, so no number that was
read decides an allocation. The decoded form is about the size of the record. Only the tree walk
has a depth, and ADR 0064 bounds it. `Judge`, `DecodeFile` and `DecodeHandle` each get a fuzz
test.

### 13. The owner's decisions

#### O1. Space for attributes: decided, and the layout is accepted

**The decision.** On 2026-12-23 the owner decided to reserve space in the record now, for
Windows-style ACLs and other extended attributes. The session relayed the owner's words from a
side chat: "Yes, tell the main session to reserve the space." The owner sees strata serving
research groups, with filesystems shared over SMB and NFS. That chat recommended about 52 bytes
for a tree reference and 8 bytes for a creation time. It left the layout to this ADR.

**The layout:** 32 bytes for `attrs`, 8 bytes for `btime` and 2 bytes for `flags` (§2). `attrs`
is for the name of one block that holds all attributes of the object. Zero means that the
object has none.

**The acceptance.** Later on 2026-12-23, the session showed the owner this layout, what it costs,
and that its use rests on ADR 0067. The owner asked: "Is 32 bytes enough for ACLs?" The session
answered that the field holds the name of a block and not the ACL. A larger set continues in
further blocks. Files whose attributes all differ cost one object each. The owner then said:
"Accept the layout".

**What was compared.** Each row includes the 8 bytes of `btime`:

| | In the record | `inline` | Files that now cost one more object |
|---|---|---|---|
| (a) A tree reference: name 32, size 8, used 8, depth 4 | 60 bytes | 88 | 89 to 148 bytes |
| (b) The number of a record that holds the attributes | 16 bytes | 132 | 133 to 148 bytes |
| **(c) The name of one block** | 40 bytes | 108 | 109 to 148 bytes |

**Why (c):**

- **One fetch gets all attributes of an object.** Then (a) is no faster for a large set, and no
  better for a small one.
- **One block is no limit on size.** The block can hold small values itself. For a large value,
  it can hold the root of a tree. So the size, the `used` and the `depth` of (a) can be in the
  block, where they cost no file its place in the record. ext4 also refers to one block of
  attributes from an inode (*Sources*).
- **Equal attributes are stored once, with no count.** Blocks are named by their content. So a
  thousand files with one ACL and no other attribute name one block. ext4 needs a reference
  count in its block.

**Why not (b).** WAFL does this. A field of the inode points to another inode, which holds the
ACL (*Sources*). In strata it has these costs:

- **A record for each file with attributes** doubles the inode file, to 51 GB at 10^8 files.
- **A record that many files share** needs a count. Then each creation and each removal changes
  that record too. The calls would share one record, so a point could not store one without the
  others (§6). One damaged record would stop all of them.
- **It needs more rules:** a `type`, whether a handle can name such a record, and what `verify`
  does with one that no object names.

**What (c) gives up.** Attributes that differ from file to file cost one object for each file.
With (b), sets of up to 132 bytes would be in records, 256 to a block. A later release can soften
this. A file of more than 108 bytes does not use its `inline`, and a flag could say that small
attributes are there.

**What it costs now.** A regular file or a symlink target of 109 to 148 bytes is one object of
its own. To write it takes one more `PUT`, and to read it one more `GET` if it is not in the
cache. If all 10^8 files had such a size, that would be 10^8 objects with up to 14.8 GB. Files of
up to 108 bytes and of 149 bytes or more cost what they did.

**What v0.3 does with the reserved fields.** It writes zeros. A record in which one is not zero
is damaged, by rule `Reserved`. v0.3 cannot ignore such a field, because its next change of the
record would drop it in silence. So the object gives `vfs.ErrIO`, and its record is never
written.

**What the reservation buys, and what it does not:**

- **It buys the place.** A later release can give attributes to the objects of an existing
  filesystem. It moves no record and copies no data.
- **It does not buy the permission.** That release must first keep every v0.3 release away from
  the filesystem. There are two ways:
  - **A new format number in `fsinfo` alone.** v0.3 refuses an `fsinfo` whose header has another
    number (ADR 0062 §5), and each point writes `fsinfo` again. The number in `strata-config`
    would stay 3, because nothing changes that object after creation. Only ADR 0062 §6 stands
    against this: it says that the two numbers are the same.
  - **A field of required features in `fsinfo`.** v0.3 must then have the field, and refuse a
    feature that it does not know.
- **So it depends on ADR 0067**, which must settle these points:
  1. Which of the two ways a later release can use, if any.
  2. What it revises for that: ADR 0062 §6 for the number, or ADR 0045 §2 for the features. For
     the features, every v0.3 command must check the field before it reads a record, also in a
     read-only mount.
  3. Whether a release can do this to an existing filesystem, and who asks for it.
  4. That the mark is stored before the first record that needs it, or in the same point. It must
     stay after a rewind.
- **If ADR 0067 allows neither, `attrs` and `flags` save the user nothing.** Then attributes need
  a new filesystem, and the user copies all data to it (ADR 0061 §6):
  - make a new filesystem in a new, empty bucket, and mount the old one read-only beside it;
  - copy every file, as root. Every byte is read and written again, and the store needs room for
    both copies;
  - verify the copy, and mount the new filesystem again on every client. Change times, creation
    times, file ids and handles are not kept;
  - keep the old bucket until the copy is trusted.

ADR 0067 §1 to §3 settle the four points. A level that gives `attrs` or `flags` a meaning defines a new
version of the record. Every record that a point stores after the raise has that version.

**`btime` does not depend on ADR 0067.** Its value is there from the first release (§8). A later
release can show it with no change of the format.

**The other unused bits.** `type` and `mode` keep bits that no valid value has. Their rules refuse
them. A later release can use them in a new version of the record.

**A version in `flags`.** The owner accepted as a direction that ADR 0067 makes the upper 4 bits of
`flags` a version of the record (ADR 0066 §13, O4), and until then §2 holds unchanged. ADR 0067 §3 does
so, and §2 has the field.

#### O2. "Never" is a chance: accepted

**The decision.** #107 says "never". The random generation gives a chance of 2^-64 for each later
object with the same number (§4). The alternative is a range of numbers that is made durable
first. It costs a write at each mount, and it fails after a rewind. The session recommended the
random generation, and on 2026-12-23 the owner answered: "yes". The owner then asked: "What are
the implications of a possible (well, unlikely) collision?" After the answer, the owner accepted
the layout and did not take the "yes" back.

**What a collision would do.** A client still holds the handle of an object that is gone. A new
object has the same number and the same generation. Then:

- **The old handle reaches the new object**, in place of `vfs.ErrStale`. If the new object is a
  file, a read gives its bytes and a write changes it. strata cannot notice that.
- **Permissions are still checked**, against the record of the new object. So the caller can do no
  more than with the new object's own handle.
- **If the new object is a directory**, a call that takes a directory works in it. So a `REMOVE`
  or a `CREATE` through the old handle can change its entries, if the caller may do that.
- **Otherwise no other object is affected, and nothing stored is damaged.** A handle only chooses
  a record. A directory entry holds a number and no generation, so every name still leads to the
  right object.
- **It ends** when the client drops the handle, or when the new object is gone.

### 14. The pull requests

| # | What | Shows | Leaves |
|---|---|---|---|
| P0 | `tree.InlineSize` is 108, with the tests and the vector T1 of ADR 0064 | The tests of `internal/tree` | |
| P1 | `Raw`, `Record`, `Codec`, the machine, `Relink`, the times, the generation, the handle, `Mask`, and every `Rule` and error | Tests 1 to 13 | The rule `Directory`, to ADR 0066 |
| P2 | `FileRecord`, `Block`, `File` | Tests 14 to 19, 26 to 28, 35 and 36 | Its caller, to ADR 0068 |
| P3 | `Placer` | Tests 20 to 25 and 29 to 34 | Its caller, to ADR 0068 |

- P1 needs P0. P2 and P3 need P1. P3 does not need P2, but both are for the same agent, so they
  run in series.
- P1 to P3 are for `coder`. They parse bytes from the bucket or from a client, or decide what is
  written.
- P1 also carries a change to the comment on `vfs.Handle`, which is for `architect`. The comment
  says "for good". It gains the statement that a random value of at least 64 bits is enough, and
  the chance of §4.
- Nothing imports the package before ADR 0068's code. So no `CHANGES` line is due.

### 15. The test surface

A test may rely on §1 to §3, §5 to §8 and the signatures of §12. Tests can be outside the
package, except where the table says *inside*. The layout of regular files is that of a
`max-chunk` of 1,048,576.

| # | Test |
|---|---|
| 1 | Vectors R1 to R4 below: `Allocate` over zeros gives these bytes, and `Judge` gives the record back |
| 2 | 256 zero bytes are `StateFree` for numbers 0, 1, 2 and `MaxNumber` |
| 3 | One case for each rule of §2: a sound record with that one fault gives `StateDamaged` and that `Rule`. A record with two faults gives the first rule of the table |
| 4 | Every single bit of `type`, `mode` and `depth` that no valid value has makes a sound record damaged. So does every single bit of `flags` and `attrs`, in a file, a directory and a symlink, with `RuleReserved`. The upper 4 bits of byte 60 give a `*VersionError` |
| 5 | `uid` and `gid` 0 and 4294967295, and the least and largest value of each of the four times, survive a round trip |
| 6 | The verifier: all zeros with `Exclusive` differs from none. After `ClearVerifier` the bytes are those of a file that never had one |
| 7 | Every pair of state and step: the table of §6 holds, and an illegal step returns an error that matches `fsm.ErrIllegal` and a zero `Raw`. On a damaged record it matches `ErrDamaged` too |
| 8 | Each invalid argument of §12 for the three steps gives `ErrInvalid`, `Change` with another `BTime` included. So does each `Record` that no `Raw` can hold: `Exclusive` with a size of 1, 108 or 109; a mode of 0x10000, a type of 0x10001 or a depth of 0x10001; a parent in a file; a `Verifier` without `Exclusive`; an `Inline` in a directory. A wrong number comes before an illegal step, and an illegal step before a wrong `Record` |
| 9 | Each cell of §8's table, the lower limit of a directory, the upper limit with `ErrTooMany`, and each invalid argument. On every error no record has changed |
| 10 | `NanosOf` gives the ends for the years 1 and 3000 and for the zero `time.Time` |
| 11 | The handle: the two vectors below. Each length from 0 to 64 but 17, and each form but 1, gives false. Number 0 and numbers above the limit decode |
| 12 | *Inside:* `drawGeneration` with a source that gives eight zero bytes and then `01 02 03 04 05 06 07 08` returns 0x0102030405060708 |
| 13 | Fuzz `Judge` and `DecodeHandle`: no panic. If `Judge` says used, `Change` with the same record gives the same bytes |
| 14 | Vector F1 below, both ways. One case for each rule of §3, with each field of `FileZero`, and the order of two faults. `Encode` gives `ErrInvalid` for each fault that a `FileRecord` can hold, for the zero `FileRecord`, for a `Tree.Inline` that is not zero and for a depth of 0x10001. A `used` of 0 in a hole gives `RuleFileTree` with a nil `Err`. `Judge` refuses an encoded one, and `DecodeFile` refuses a sound record |
| 15 | `Read` and `ReadBlock` past the end give zeros and fetch nothing, also for the zero `FileRecord`. In a hole they give zeros and fetch no leaf. A damaged record, and a record 0 that is not zero, come back as they are. `Free` for block 0 and for another block, with a free record 0 and a free record 1 in each |
| 16 | `Read` above `MaxNumber`, and `ReadBlock` above its block, give `ErrInvalid` and fetch nothing. So do both, and `Edit`, for an `at` that is not zero and that `Encode` refuses |
| 17 | A model: random steps on a map of records, with `Edit`, `Splice` and `Check` after each batch, from the zero `FileRecord` on. Every record, the size and both totals equal the model's. A batch that frees a whole block makes it a hole. With wrong totals at the start, each new `FileRecord` still encodes |
| 18 | A damaged record in a block keeps its bytes when another record of the block changes. An `Edit` that names it gives a `*RecordError`. If it names two damaged records in different blocks, the error is that of the lower number. If it names a damaged record in block 0, and changes another block whose leaf is missing for good, it gives a `*BlocksError` with only that other block |
| 19 | An `indirect` block of 65,536 bytes that has no hole, read as a block in a plain filesystem, has no record that is used or free. Fuzz `DecodeFile` |
| 20 | One directory: after `Learn` of block 0, the first 254 objects in the root directory get 2 to 255, in this order |
| 21 | 1,000 directories in the root directory first, then 10 files in each: at most 1.1 times the least number of blocks |
| 22 | *Inside*, with small limits: random calls, against a list of the numbers that are used and of those that a call holds from `Take`. Each mask for `Learn` has a 1 only for a number on neither. No `Take` gives a number on either, a number of a block that was never learned or begun, or 0 or 1. One case is fixed: `Take`, `Forget` of its block, `Learn` of it, `Take`. A number that waits for a later point (§6) counts as used in this list. To the placer the two are the same, so the test needs no case for it here. §16 has the one for the caller |
| 23 | After `Give(n, D)` in a known block with at least 8 free records, a later `Take(D)` whose earlier steps have none gives a number of that block. That holds after *D*'s first 32 too, and for a *D* that the placer did not follow yet. After `Give(n, D)` in an unknown block and a `Learn` of it with 8 to 31 free records, a `Take(D)` after *D*'s first 32 does not choose that block |
| 24 | After `NewPlacer(end)`, and with nothing learned, `Take` gives `end`. `NewPlacer` refuses 0, 2, 255, 257 and `MaxNumber` + 257 |
| 25 | After `NewPlacer(MaxNumber + 1)`, `Take(1)` gives `ErrFull`. After `Learn` of block 5 with one free record, `Take(1)` gives that number, and then `ErrFull` again |
| 26 | `Edit`: each `ErrInvalid` of §12, with no fetch. An empty `changed` gives the old size and the old totals. A zero record past the end does not make the file longer. A block whose records in `changed` are all equal to the stored ones has no chunk. `changed` is as it was, and a change of a returned chunk changes nothing that a later read gives |
| 27 | `Edit` with two blocks that cannot be read, of three that change: a `*BlocksError` with exactly those two. Without the changes there, it succeeds |
| 28 | A damaged last block does not stop growth: `Edit` and `Splice` that only add a block succeed, and never fetch the old last block |
| 29 | The order of the six steps, one case for each. Two known blocks with equally many free records give the lower one |
| 30 | After `Forget`, no number of the block is given out, also if it was a current block or the shared one. After a new `Learn` with at least 32 free records, and with no other known block, it is. With fewer it is not, since the roles are gone. Three cases show that, each with `NewPlacer(1536)`, and each last `Take` gives 1536. *Shared:* `Learn` of block 5 with records 0 to 39 free, 30 times `Take(1)`, `Forget(5)`, `Learn` of it with 30 to 39 free, `Take(1)`. *Current:* `Learn` of block 5 with records 0 to 9 free, `Give(1290, 1)`, `Take(1)`, which gives 1280 by step 3, `Forget(5)`, `Learn` of it with 1 to 5 free, `Take(1)`. *Step 3:* `Learn` of block 5 with records 0 to 9 free, `Give(1290, 1)`, `Forget(5)`, `Learn` of it with 0 to 10 free, `Take(1)` |
| 31 | `Undo` makes the number free at once, and *D* still gets 32 numbers from the shared block |
| 32 | `Learn` of a known block changes nothing. Bits 63 and 64 of a mask mean records 63 and 64 |
| 33 | 200 directories with 1,000 files each. Then, 200,000 times, a random file is removed and one is made in a random directory, with the `Give`s after every 50. At most 1.25 times the least number of blocks |
| 34 | After `NoGrowth(end)`, `Take` gives only numbers below `end`, also if the current block or the shared one was past it. It uses every free record of the known blocks, and then gives `ErrNoGrowth`. If the known blocks have 5, 9 and 9 free records and no role, a `Take` gives the lowest free number of the first block with 9. After a `Give` or a `Learn` below `end` it works again. A `Learn` at or past `end` changes nothing |
| 35 | `Edit` of *n* old blocks that are not holes, in a sound tree: while no fetch of a leaf returns, exactly min(*n*, 8) of them are in flight, for *n* of 1, 7, 8 and 20. If all succeed, each node and each leaf is fetched once for each place that it has in the tree |
| 36 | How `Edit` ends when reads fail, in trees of depth 1 and 2 with 20 blocks that change, and in some cases fewer. The cases are below |

The least number of blocks in tests 21 and 33 is that of the used records and record 0, 256 to a
block.

**The cases of test 36.** The blocks that change are counted from the 1st to the 20th, so the runs are
1 to 8, 9 to 16 and 17 to 20. A case with another number of blocks says so. All leaves have different
names. A *store failure* is a `*block.Error` that matches none of `block.ErrMissing`,
`block.ErrDamaged` and `block.ErrClosed`. Each `*block.Error` has the `Ref` that was asked for. The fetches are those that reach the `tree.Blocks` of the test,
which caches nothing.

In a tree of depth 1. *Node* is how often the one node is fetched:

| What the fetches do | What `Edit` returns | Node |
|---|---|---|
| One leaf gives a store failure once, and then succeeds | No error. The chunks and the totals are those of a call without a failure | 4 |
| The 1st leaf is damaged for good | A `*BlocksError` with that block only. Its `Err` is what `Fetch` gave. That leaf is fetched exactly 2 times | 12 |
| The leaves 1, 2, 4 and 5 give store failures for good | A `*BlocksError` with exactly these four | 12 |
| The leaves 1, 2 and 4 give store failures and the 3rd is missing, for good | A `*BlocksError` with exactly these four | 12 |
| The leaves 7, 8 and 17 give store failures for good | A `*BlocksError` with exactly these three | 16 |
| The leaves 6 to 10 give store failures for good | A `*BlocksError` with the blocks 6 to 20, since the count goes on from run to run | 13 |
| The leaves 1, 3, 5, 7 and 9 give store failures for good | A `*BlocksError` with 1, 3, 5, 7 and 9 to 20, since a success does not set the count back | 12 |
| The node is read, and every leaf gives a store failure | A `*BlocksError` with all 20 | 7 |
| Every fetch gives a store failure | A `*BlocksError` with all 20 | 2, and no leaf |
| The node is missing for good | A `*BlocksError` with all 20 | 2, and no leaf |
| The node is malformed | A `*BlocksError` with all 20 | 24, and no leaf |
| Every fetch gives a `*block.Error` that matches `block.ErrClosed` | That error, unchanged | 1, and no leaf |
| The 1st leaf is damaged, and `ctx` ends in the second pass | The bare `ctx.Err()`, from the next fetch that says so | Not pinned |
| The leaves 1 to 10 are missing for good, or all ten are damaged | A `*BlocksError` with exactly these ten, since they are not counted | 20 |
| One block changes, and its leaf is missing for good | A `*BlocksError` with that block. The leaf is fetched 2 times | 2 |
| 17 blocks change, and the 17th leaf gives a store failure for good | A `*BlocksError` with only the 17th | 4 |
| 17 blocks change, and the node is malformed | A `*BlocksError` with all 17 | 20, and no leaf |
| The 1st leaf, or the leaves 6 to 10, give store failures for good that wrap `context.DeadlineExceeded` or `context.Canceled`. The caller's `ctx` has not ended | As for any store failure: the 1st block, or the blocks 6 to 20 | 12, or 13 |
| The node gives a store failure once. In the first run, the 1st leaf is damaged while the 2nd is fetched, and that fetch ends with the bare error of its own `ctx` | A `*BlocksError` with only the 1st block. The 1st leaf is fetched once, and the 2nd 2 times | Not pinned |
| The node gives a store failure once, and in the first run an error of another type | That error, unchanged | 2, and no leaf |

In a tree of depth 2, with the blocks 1 to 12 under node *A* and 13 to 20 under node *B*:

| What the fetches do | What `Edit` returns | *A* |
|---|---|---|
| *A* gives a store failure for good. All else is good | A `*BlocksError` with exactly the blocks 1 to 12 | 2 |
| *A* is missing for good. All else is good | The same | 2 |
| *A* and *B* give store failures for good | A `*BlocksError` with all 20. *B* is fetched exactly once | 2 |

The text of a `*BlocksError` holds no byte of a record, and no test pins it.

**The vectors.** Every byte that is not listed is zero.

R1, the root directory: number 1, generation 0x0102030405060708, mode 0755, uid 501, gid 20,
atime 1, mtime 2, ctime 3, `change` 4, `nlink` 2, btime 9, parent 1.

| Offset | Bytes in hex |
|---|---|
| 0 | `01 02 03 04 05 06 07 08` |
| 8 | `00 02 01 ed` |
| 12 | `00 00 01 f5 00 00 00 14` |
| 36 | `00 00 00 00 00 00 00 01` |
| 44 | `00 00 00 00 00 00 00 02` |
| 52 | `00 00 00 00 00 00 00 03` |
| 96 | `00 00 00 00 00 00 00 04` |
| 104 | `00 00 00 02` |
| 108 | `00 00 00 00 00 00 00 09` |
| 148 | `00 00 00 00 00 00 00 01` |

R2, a regular file in Tree form: number 700, generation 0x1112131415161718, mode 0640, uid 1000,
gid 100, size 5,000,000, used 3,145,728, atime −1, mtime 5, ctime 6, depth 1, `root` the bytes
0x20 to 0x3f, `change` 7, `nlink` 1, btime −2.

| Offset | Bytes in hex |
|---|---|
| 0 | `11 12 13 14 15 16 17 18` |
| 8 | `00 01 01 a0` |
| 12 | `00 00 03 e8 00 00 00 64` |
| 20 | `00 00 00 00 00 4c 4b 40` |
| 28 | `00 00 00 00 00 30 00 00` |
| 36 | `ff ff ff ff ff ff ff ff` |
| 44 | `00 00 00 00 00 00 00 05` |
| 52 | `00 00 00 00 00 00 00 06` |
| 60 | `00 00 00 01` |
| 64 | `20 21 22 23 24 25 26 27 28 29 2a 2b 2c 2d 2e 2f` |
| 80 | `30 31 32 33 34 35 36 37 38 39 3a 3b 3c 3d 3e 3f` |
| 96 | `00 00 00 00 00 00 00 07` |
| 104 | `00 00 00 01` |
| 108 | `ff ff ff ff ff ff ff fe` |

R3, an empty file with a verifier: number 2, generation 0x2122232425262728, mode 0644, uid 0,
gid 0, atime 10, mtime 11, ctime 12, `change` 13, `nlink` 1, btime 14, verifier `a0` to `a7`.

| Offset | Bytes in hex |
|---|---|
| 0 | `21 22 23 24 25 26 27 28` |
| 8 | `00 01 01 a4` |
| 36 | `00 00 00 00 00 00 00 0a` |
| 44 | `00 00 00 00 00 00 00 0b` |
| 52 | `00 00 00 00 00 00 00 0c` |
| 96 | `00 00 00 00 00 00 00 0d` |
| 104 | `00 00 00 01` |
| 108 | `00 00 00 00 00 00 00 0e` |
| 148 | `a0 a1 a2 a3 a4 a5 a6 a7 01` |

R4, a symlink to `the/target`: number 3, generation 0x3132333435363738, mode 0777, uid 501, gid
20, size 10, used 10, atime 15, mtime 16, ctime 17, `change` 18, `nlink` 1, btime 19.

| Offset | Bytes in hex |
|---|---|
| 0 | `31 32 33 34 35 36 37 38` |
| 8 | `00 05 01 ff` |
| 12 | `00 00 01 f5 00 00 00 14` |
| 20 | `00 00 00 00 00 00 00 0a` |
| 28 | `00 00 00 00 00 00 00 0a` |
| 36 | `00 00 00 00 00 00 00 0f` |
| 44 | `00 00 00 00 00 00 00 10` |
| 52 | `00 00 00 00 00 00 00 11` |
| 96 | `00 00 00 00 00 00 00 12` |
| 104 | `00 00 00 01` |
| 108 | `00 00 00 00 00 00 00 13` |
| 148 | `74 68 65 2f 74 61 72 67 65 74` |

F1, an inode file's own record: size 196,608, used 131,072, depth 1, `root` the bytes 0x40 to
0x5f, *inodes* 300, *bytes* 3,145,738.

| Offset | Bytes in hex |
|---|---|
| 8 | `01 00` |
| 20 | `00 00 00 00 00 03 00 00` |
| 28 | `00 00 00 00 00 02 00 00` |
| 60 | `00 00 00 01` |
| 64 | `40 41 42 43 44 45 46 47 48 49 4a 4b 4c 4d 4e 4f` |
| 80 | `50 51 52 53 54 55 56 57 58 59 5a 5b 5c 5d 5e 5f` |
| 148 | `00 00 00 00 00 00 01 2c` |
| 156 | `00 00 00 00 00 30 00 0a` |

The four bytes at 60 are `flags` and `depth` together.

The handle of R1 is `01 00 00 00 00 00 00 00 01 01 02 03 04 05 06 07 08`. That of R2 is
`01 00 00 00 00 00 00 02 bc 11 12 13 14 15 16 17 18`.

### 16. What the later ADRs must do

| ADR | Duty |
|---|---|
| 0066 | Say what a directory holds in bytes 8 to 107 of `inline`, which are 100 bytes, add its field to `Record`, and give the rule `Directory`. `flags`, `btime` and `attrs` of a directory are those of §2. Decide what a call answers for an entry whose number has no used record, or a record of another type. That is damage only if entry and record were read in one hold, or from one stored root. An entry needs no generation: `LOOKUP` reads the record anyway. *Done* in ADR 0066 §2 and §9 |
| 0067 | Hold the inode file's own record for the active and each retained root (§3). Hold the counter of `change`, and never let it fall. Create record 1, with its `btime`. Decide the fsid. I suggest the first 8 bytes of SHA-256 over `strata/3/fsid` and the filesystem's `id`, with 0 replaced by 1. A promoted replica then keeps it. Settle the four points of §13, O1: whether a later release keeps v0.3 away by a new format number in `fsinfo` alone, by a field of required features, or not at all. The use of `attrs` and `flags` rests on that. *Done* in ADR 0067 §1 to §4, §6 and §7 |
| 0068 | See below |
| 0069 | Map and log the errors of §12. Answer `FSSTAT` with `TotalFiles` − `FreeFiles` equal to the number of inodes (ADR 0017 §4). Say in the README that a client must mount again after the move from format 2 |
| 0070 | Judge every record. Count both totals and every `nlink` again. Find loops of parents, records that no name reaches (#123), and a record 0 that is not zero. After a rewind, keep the counter of `change` |
| v0.4 | A handle form with a snapshot id that is never used again. The file id and fsid inside a snapshot. Free numbers from the mark (§6). A sweeper that does not follow `attrs` must stay away from a filesystem that uses it, or it would delete the attributes |

**The duties of ADR 0068:**

- **Look up a record in this order:** the newest change in memory, what a running point has
  sealed, the last stored root.
- **Hold no lock that other calls need while a block is fetched. After the fetch, repeat the
  whole look-up under the lock.**
  - Use the fetched block only if the current stored root still names it. Else fetch again from
    the current root.
  - An equal generation is not enough. Take a `SETATTR` that fetches a record from one root. A
    `WRITE` then changes the file, a point stores that, and memory lets it go. The `SETATTR`
    would put the old size and the old tree back, and lose stored data.
  - A call that began at a name reads the entry again in the same hold.
  - A change leaves memory only in the hold in which the root that has it becomes the current
    one.
  - The lock for moves of directories is the one exception (§9). Only a move of a directory to
    another parent takes it, so only such moves wait for each other's fetches.
- **Seal contents and not blocks** (§7).
- **Call `Give` for a removal in the hold in which the root that has the removal becomes the
  current one.** Call it only if the record is then free in all three views of §6, and no running
  call holds the number.
  - An object can be made and removed before any point seals it. Its number is then free in all
    three views, so a `Learn` can offer it at once, and another object can have it before the
    `Give` is due. That `Give` must not come. It would offer a number that is used, and creations
    there would fail until a restart.
- **Set `btime` in the step that makes an object**, from the same reading of the clock as its
  `ctime` (§8).
- **Serve the placer:**
  - At a mount that writes, learn block 0 and the last block before the first `Take`. If the
    last block cannot be read, log that and go on without it.
  - Learn the block of the directory before `Take`, and the block of the object at each removal.
    Call `Give` for the removal later, as above.
  - Keep a list of the numbers that running calls hold. A number is on it from `Take` until its
    record is allocated in memory, or until the creation fails.
  - The mask for `Learn` has a 1 only for a record that is free in all three views of §6 and that
    is not on that list. A mask of the stored block alone could offer a number that is used. A
    mask without the list could offer one that is taken and not yet allocated, after its block was
    forgotten and learned again.
  - The mask also has no 1 for a number that waits by §6: a point has sealed its creation, and the
    record was freed since then. Such a number can be free in all three views. But an attempt of a
    point that failed can still take effect late, and it names the old object (#141). So the number
    waits until a later point is stored. After that, no earlier attempt can take effect. Keep a list
    of these numbers too. No `Give` offers one of them before that either. `Learn` cannot check any
    of this, and its comment in §12 names only the three views and the numbers of running calls.
  - Call `Forget` for a block that cannot be fetched.
  - If the block of a number from `Take` is not in memory, keep the number, fetch the block
    without the lock, and look everything up again. If the creation then fails, call `Undo`.
  - Do not call `Undo` if `Allocate` refused the number because its record is used. The placer
    would offer it again and again.
- **Get past a block that cannot be read at the point** (§10).
  - `Edit` names such blocks. Leave out the steps that changed them, and each step that must be
    saved together with one of those.
  - If a move of a directory to another parent is left out, leave out every later one too, with
    the steps that must be saved together with it (§10).
  - If `Splice` fails for growth, leave out the steps that need a new block. If the cause is a
    damaged or missing block, also call `NoGrowth`, with the stored size of the file divided
    by 256. After a failure of the store, do not call it, since the next point can succeed.
  - If `Splice` fails for a join, go on without the removals that emptied the block.
  - No `Commit` that covers a step that was left out returns nil.
- **Key every table of open files by number and generation**, or drop the entry in the hold that
  releases the record. A key of the number alone is wrong once numbers are used again (#42).
- **Run moves of directories one at a time** (§9).
- **Keep live totals for `FSSTAT`**: those of the last root, with the changes since.
- **Count the memory of `Edit`.**

It owes these tests:

- the `REMOVE` and the `CREATE` of §6, with a directory that cannot be saved;
- the `SETATTR` and the `WRITE` above, with a point between them;
- a point with one unreadable inode-file block, which stores the changes of all other files;
- the two moves of §10, with the block of *m* unreadable at the point: the stored tree has no
  loop, and the root directory reaches every object;
- an object that is made and removed before a point, whose number another object then gets.
  Creations in that block still succeed after the next point;
- a creation that waits for a fetch while its block is forgotten and learned again. No other call
  gets its number;
- a creation that a point has sealed, whose swap is not stored and can still take effect. The object
  is removed, and its block is forgotten and learned again. No creation gets the number until a later
  point is stored, and after that one does;
- the `btime` of an object equals its first `ctime`. It is the same after a `WRITE`, a `SETATTR`,
  a `RENAME` and a restart. Nothing else reads the field, so only this test finds a wrong value.

**How ADR 0068 meets them**, since 2026-12-25. The two lists above stay as they were written, but for the numbers that
wait by §6, which each list names since 2026-12-28:

| Duty | How it is met |
|---|---|
| The order of a look-up, and to look again after a fetch | ADR 0068 §1, and the first and the last look of its §3 |
| Hold no lock that other calls need during a fetch | §2 there, without an exception. A move gives the move lock back before each fetch |
| Seal contents and not blocks | §1 there |
| `Give`, `Forget`, `NoGrowth`, and the list of numbers | §3 and §4 there. A creation calls `NoGrowth` when it finds that the way to the end is lost, and not after a failed `Splice`. The placer forgets a lost block. After a failure of the store the call gets `vfs.ErrJukebox` instead |
| Learn block 0 and the last block before the first `Take` | Replaced by §13 there, *What the contract of part P5b settles*. The last block is learned at the first creation. If it cannot be read, the creation goes on without it. Block 0 is learned only when a creation in one of its directories or a removal in it reads it. So at most 254 numbers stay unused for a time |
| Get past a block that cannot be read at the point | The block is held, so every step is stored (§3 there). Nothing is left out, and the rule for later moves has no case |
| Moves of directories one at a time | No move comes between the check of another one and its change: the number of moves (§3 there). The move lock orders them besides (§2 there) |
| Count the memory of `Edit` | §8 there: 64 KiB for each block with a changed record, and 1.5 KiB for each record |
| The test of an unreadable inode-file block | The calls that need the block are refused, and all others are stored |
| The two moves of §10, with the block of *m* unreadable at the point | Both are stored |
| The `REMOVE` and the `CREATE` of §6, with a directory that cannot be saved | The case cannot arise |
| A key of number and generation for open files | Not a rule of ADR 0068. Its *Open issues* gives #42 a test in part P5b |
| `btime`, the live totals for `FSSTAT`, `Learn` with its mask, and `Undo` | Not named there. They stay as written |

### 17. The open issues that this format leaves room for

None of these needs a new format. This ADR solves none of them.

| Issue | What it needs | The room |
|---|---|---|
| #123 | A warning with the number of inodes that no directory reaches | No field. In format 3 it takes a full scan, so it belongs to `verify` (ADR 0070) and not to a mount |
| #155, #174 | Another `mode` | The field holds every value up to 07777, with the set-ID bits |
| #164 | A new object takes the group of a directory with mode 02000, and a new directory the bit | `gid` and `mode` of the new record. The fix only decides what they get, also for `S_ISGID` on a file whose creator is outside the group |
| #165 | A rule for `uid` and `gid` 4294967295 | Every value is legal in the record |
| #166 | `CREATE`, `MKDIR` and `SYMLINK` apply an atime and mtime that the client asks for | Both times are in the record. Every time that a client can send fits |
| #169 | Tests of things at creation that none pins, as ADR 0028 says | No field |
| #179 | A ctime that rises strictly | The time has nanoseconds. The record allows either rule |

## Assumptions

Each is my judgement and comes from no source, except where it says otherwise.

1. **64 bits are enough for a generation** (§4). The field has that width, and the record has no
   room for more.
2. **The form byte.** The length alone could tell the forms apart. The byte costs 4 bytes on the
   wire, because XDR pads to 4, and lets two forms have one length.
3. **`vfs.ErrStale` for a number that strata can never have given out** (§5).
   `vfs.ErrBadHandle` would be defensible. `ErrStale` stays right if a later release gives out
   more numbers.
4. **The type 0x0100** for the inode file's own record (§3). It is outside the 8-bit values, so
   it does not meet a type of a later NFS version.
5. **`change` below 2^63** (§2). A hostile bucket could else make the counter wrap at the next
   change. At a million changes each second, 2^63 lasts 290,000 years.
6. **`change` 0 is damage.** DESIGN.md §4 has every record written with one from the start.
7. **The numbers of §7:** 32 numbers from the shared block, 32 free records for step 5, 8 free
   records for step 3, 8 blocks of step 3 for each directory, 8,192 blocks and 4,096
   directories. The session modelled this one set of numbers and no other. It measured the memory of
   the code at these limits on 2026-12-23, with Go 1.27.4 on darwin/arm64. Go 1.24, the version of
   `go.mod`, was not measured. The results:
   - 2.4 MB with 8 listed blocks for each directory;
   - 2.4 MB after 33.5 million `Give`s over the same blocks and directories;
   - at most 2.0 MB, at six points, while 6 million new blocks and directories came one after another.
8. **A time outside the range becomes the nearest end** (§2), and is not refused.
9. **A total that leaves its range becomes the nearest end of it** (§3), since totals only
   inform.
10. **A directory's count stays at 2 or more** (§8), so that a wrong count does not make a sound
    record damaged.
11. **One `change` for all records of a step** (§8).
12. **Creations and deletions come as in the patterns of §7.** The owner's words name large
    files, and not how they are created.
13. **A client drops an object on `NFS3ERR_STALE`** (§5). This is knowledge that was not checked
    against a client. So is how a client treats `NFS3ERR_BADHANDLE`.
14. **A reader refuses an inode file with a short last block** (§3), and not only a writer
    avoids one. No release has written one, so nothing is lost, and no code has to handle the
    case.
15. **The bounds of tests 21 and 33**, 1.1 and 1.25. They leave room above the modelled 1.00 and
    1.05.
16. **32 bytes for `attrs`, and not the 52 that the owner was first told of** (§13, O1). The
    owner has since accepted the 32.
17. **12 flags are enough**, and no meaning is given to any of them (§2). They were 16 until ADR 0067 §3
    took the upper 4 bits for the version.
18. **`btime` is the server's time at creation, and no call of v0.3 changes it** (§8). The session
    suggested that it is written from the first release. The rest is mine.
19. **A file's attributes fit in what one block can hold or name** (§13, O1). Linux limits one
    value to 64 kB, and the names of one object to 64 kB together (*Sources*). The limits of
    Windows and of Samba were not checked.
20. **`NoGrowth` lasts until the next mount** (§12), since v0.3 cannot repair an indirect block.
    The other way was a new placer at the end of the numbers. It would forget every directory
    that the placer follows, and `ErrFull` would then have two meanings.
21. **Runs of 8 blocks, and a stop at the fifth object with a store failure** (§12). A run of 8 keeps
    as many fetches at work as one `ReadAt` can have. Five objects are taken as a store that does not
    answer. A larger number waits longer for such a store, two minutes for each. A smaller one gives
    up sooner on a store with a few objects that always fail. In the second pass, one failure of an
    object is taken as final for that call.
22. **The details of the placer** (§7, *The same rule in detail*, the lost roles, and the choice at
    the end of the numbers). Each was one of several possible readings. The model has them, except
    for the choice at the end of the numbers and after `NoGrowth`. A later release can change them,
    since none of them is in the format.

## Alternatives considered

**For the generation:**

- **A clock.** It can be set back, and two objects can get one value.
- **The counter of `change`, the epoch or a count of mounts.** A crash takes each back, and the
  second crash of the conformance test then gives one handle twice.
- **A range of values that is made durable before use.** It costs a write of `fsinfo` at each
  mount, and a rewind or a restored `fsinfo` takes it back.
- **A keyed hash of number and counter.** It repeats when the counter does.

**For the handle:**

- **16 bytes as in format 2.** It works, with another length for a later form (Assumption 2).

**For attributes.** §13, O1, compares a tree reference and a record of attributes. Two more:

- **Nothing now.** This was my first proposal. A later release could still give a new meaning to
  the 148 bytes of `inline` in files that do not use them. But an inline file, a symlink or a
  directory would have no place for attributes. The owner decided otherwise.
- **`btime` reserved as zeros.** The times of all objects made before a later release would be
  lost.

**For the end of the file:**

- **An exact size, with the last block read before any number in it or past it is given out.** A
  damaged last block would then stop all growth. It saves about 8 MiB over the life of a
  filesystem (§1).

**For free numbers:**

- **Use a freed number again at once.** Two calls then share one record, and a point can no
  longer store one without the other (§6).
- **Never use a number again.** The file then grows with every object ever made, also inside one
  mount.
- **A stored bitmap.** At 10^8 files it has 191 blocks and one node. Each point that creates or
  removes adds about 71.5 KiB that is kept for good. For 100,000 single calls that is 7.3 GB.
- **A free list in `fsinfo`**, which DESIGN.md §15 suggested. A million free numbers are 8 MB in
  an object that every point writes.

**For placement:**

- **Always at the end.** It is dense while nothing is deleted. But a `CREATE` in an old
  directory always changes two blocks, the files of one directory scatter if several are filled
  at once, and deletions leave gaps for good (§7).
- **No steps 3 and 5.** A new block would begin while known blocks have free records, and each
  restart would leave part-filled blocks behind. The first model gave 3.69 times the least number
  of blocks, and 8.73 with restarts.
- **Fetch the block of a sibling after a restart.** In the first model it gave 1.10, and 25 blocks
  to list a directory in place of 32, for 2,772 more `GET`s. That is not worth it.
- **A block for each directory at once.** 655 GB at 10^7 small directories (§7).
- **Look for holes.** It needs a walk of the nodes, and saves only numbers.

**For the parent:**

- **An entry `..` in the directory's own data.** A move would then rewrite a `dirent` block as
  well as the record.

**For the totals:**

- **Fields of `fsinfo`.** Each retained root would need its own pair beside its record.
- **The counter of `change` in the inode file's own record.** A rewind would take it back.

**For the life of a record:**

- **An exemption from the state rule.** `Allocate` of a used record destroys a file, so the
  table does refuse something that matters.

## Consequences

**Better:**

- #107 is answered with no write and no stored state, also across a rewind or a replica.
- A creation in a directory whose block has room changes one block of the inode file, and not
  two.
- The inode file stays dense while files come and go, also across restarts, in the pattern that
  was modelled.
- `FSSTAT` needs no scan.
- A fault in the choice of a number cannot overwrite a file.
- A damaged inode-file block stops only the calls that need it.
- Every object has its creation time from the first release.
- Every record has a place for attributes, which a later release can use with a new level (ADR 0067 §1,
  §2).

**Worse:**

- "Never" is a chance, and not a certainty.
- A file or a symlink target of 109 to 148 bytes costs one object more.
- Survivors that stay scattered keep their blocks until files are made near them, or until v0.4.
- A small filesystem writes 64 KiB for each point that changes the inode file (§1).
- A damaged block makes up to 256 files of one directory unreadable at once.
- Every check of a handle can now fail because of the store.
- ADR 0068 must be able to leave single steps out of a point. It does not need to: it holds every old block before
  a call changes anything (its §3).

**Now hard to change.** These are part of format 3 from the first release that writes it: the
layout of the record, free means zero, whole blocks, the rules of §2 and §3, the place of the
parent, the totals, and the limit of 2^39. Form 1 of the handle is a promise to mounted clients.

## What this does not decide

- **How ACLs and other attributes reach strata, what their block holds, and whether strata ever
  enforces them.** No security style is chosen. The ADR that uses `attrs` decides these, with the
  kind of the block, what `used` and the totals count of it, and how `verify` and the sweeper
  follow it.
- **When a call waits for a point, and what a failed point leaves of a call.** ADR 0068 §7, §5 and §9.
- **Whether ctime rises strictly** (#179). The record allows either.
- **What an NFSv4 server does about a `change` that repeats after a crash.** DESIGN.md §4
  accepts the repeat. But a client that saw a value before the crash could later see the same
  value for another content. A mount could skip ahead in the counter. The record allows it, so
  the ADR of an NFSv4 server can decide it.
- **How a damaged inode-file block is repaired.**
- **Hard links.** They need an ADR of their own.
- **The size limit of a listing with attributes**, and what it does with a record that is
  damaged. ADR 0066 §5 decides both, and ADR 0069 builds them.

**To confirm by a model or a measurement.** The session did the rows that are marked *done*, on
2026-12-23:

| What | How |
|---|---|
| §7 as written, except for the end of the numbers and `NoGrowth` | *Done*, by the session's second model, which was run again with the details of §7 |
| The bounds of tests 21 and 33 | *Done*, by the same model. Both held with room before the details were added. With them, the pattern of test 21 gives 1.00. That of test 33 gives 1.05 after 200,000 operations, with a point after every 50 |
| The memory of the placer at its limits | *Done*, by a measurement of P3's code with Go 1.27.4 on darwin/arm64: at most 2.4 MB (Assumption 7). Go 1.24, the version of `go.mod`, was not measured |
| The vectors R1 to R4 and F1, and both handles of §15 | *Done*, by a program that shares no code with strata |
| 143,038, 274,110 and 208,574 bytes in §7, and 0.92 of all blocks still in use for 10^8 of 10^10 in §6 | *Done*, by the same program, as arithmetic |
| 140 and 268 KiB for one `CREATE`, in a real filesystem | Count the bytes stored at the envelope, with ADR 0068's code |
| What `NewGeneration` costs for each creation | A Go benchmark |
| How macOS and Linux treat a handle of 17 bytes, `NFS3ERR_STALE` and `NFS3ERR_BADHANDLE` | A mount of each |

## Sources

- `docs/DESIGN.md` §3, §4, §5 and §15. ADRs 0014 §8, 0017, 0018, 0041, 0045, 0061, 0063 and 0064.
  Of ADR 0062, §1 to §13.
- `internal/vfs/vfs.go`, `internal/vfs/conformance/durability_test.go` and `removal_test.go`,
  `internal/tree`, `internal/fsm/fsm.go`, `internal/blobfs/inode.go`, and parts of
  `internal/blobfs/fs.go` and `internal/nfs/wire.go`, on branch `v03-adr-0065`. Nothing was run.
- The session's two models of placement, and its program that checked the vectors, of 2026-12-23.
  They are not in the repository. The session gave me the results, and I ran none of them.
- `internal/seal/fsinfo.go`, which refuses an `fsinfo` whose header has another format number.
- What #123, #164, #166 and #278 ask for, and the owner's words of §13, as the session gave
  them.
- The Linux kernel's description of ext4,
  <https://docs.kernel.org/filesystems/ext4/attributes.html>, read on 2026-12-23 through a tool
  that gives extracts. Attributes are in the inode's own space or in "the block pointed to by
  `inode.i_file_acl`", whose header has a field `h_refcount`, "Reference count".
- US patent 6,643,654 B1, <https://patents.google.com/patent/US6643654B1/en>, the first 100,000
  characters, read on 2026-12-23 through the same tool. A field of a WAFL inode has "a pointer 432
  that references another on-disk inode structure", for example with "access control list (ACL)
  information". Each named stream has an inode of its own, and "all of the inodes associated with
  the named data streams use the same ACL information". It does not say in that part that files
  which are not related share one.
- The Linux manual, xattr(7), <https://man7.org/linux/man-pages/man7/xattr.7.html>, read on
  2026-12-23 through the same tool. The limit is 255 bytes for a name, 64 kB for a value, and 64
  kB for the list of names.
- RFC 1813, <https://www.rfc-editor.org/rfc/rfc1813.txt>, read on 2026-12-23 through a tool that
  gives extracts:
  - §2.4: `NFS3_FHSIZE` is 64;
  - §2.5: "If two file handles from the same server are equal, they must refer to the same
    file". `nfstime3` has unsigned 32-bit seconds and nanoseconds since 1970;
  - §2.6: `NFS3ERR_BADHANDLE` is "Illegal NFS file handle. The file handle failed internal
    consistency checks." For `NFS3ERR_STALE`, "The file referred to by that file handle no
    longer exists or access to it has been revoked.";
  - `READDIR`: "UNIX clients give a special meaning to the fileid value zero".
- Go, <https://pkg.go.dev/crypto/rand@go1.24.0>, read on 2026-12-23. Of `Read`: "It never
  returns an error, and always fills b entirely.", and it "crashes the program irrecoverably if
  an error is returned" by the `Reader`.
- Go, <https://pkg.go.dev/time@go1.24.0>, read on 2026-12-23. `UnixNano` is undefined for "a date
  before the year 1678 or after 2262", and for the zero `Time`.
- The way to find a loop in §9 is Brent's. It is from memory, with no source opened.
