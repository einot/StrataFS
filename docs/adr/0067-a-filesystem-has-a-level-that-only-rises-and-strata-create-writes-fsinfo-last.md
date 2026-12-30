# 0067. A filesystem has a level that only rises, and `strata create` writes `fsinfo` last

**Status:** Accepted on 2026-12-24, on the owner's answer of that day (*The owner's decisions*). That section also says
what the owner did not name.
**Date:** 2026-12-24
**Revised:** 2026-12-24 — with part P4, `docs/tla/FsinfoSwap.tla`. §11 gains one case in which `NoSelfDivergence`
allows a divergence: an old copy from before a restore or a removal. The protocol is unchanged.
**Issue:** #15 (phase 3), #141, #196 and #189. #247, #266, #268, #279 and #281 set what must stay possible
**Clarified:** 2026-12-24, before part P3 — §4, §8, §12 and §13 say what the tests of `internal/fsinfo` found open: the
bounds of a retained epoch, the epoch of `Next`, a wrong `Point`, the label, and what an error says. No byte of the format
changed.
**Clarified:** 2026-12-25, before part P5 — §7 to §10 and §12 to §14 say what `internal/volume` leaves open: the requests
of `Open`, what each refusal matches, what `Swap`, `Settle` and `Refresh` return, the way without conditional writes, an
ended context, the idle read, the log, and that a divergence is remembered (E20). P5 is cut into P5a and P5b. Each answer
is my judgement, unless it cites another place. No byte of the format and no verdict changed. §11 says that TLC has run.
After a review of the same day: a bucket that does not exist (§7), a long key (§7), the attempt of the second write (§8),
what stands beside `ErrDiverged` (§8), and a `Refresh` in doubt, which reads at once (§9). ADR 0068 no longer logs the level.
**Revised:** 2026-12-25, before part P6 — §6 to §8, §10 and §12 to §14 say how a creation judges a bucket and how each step
ends, with every text. One rule changed. With `--allow-unconditional-root`, §6 said that steps 6 and 8 "each read first", and
§10 and E19 said that a write "follows a read". Now each write is conditional first, and an unconditional one follows only a
501 and a read that finds nothing. After one that is not confirmed, creation names another bucket. No byte of the format and
no verdict changed. P6 is cut into P6a and P6b. Each answer is my judgement, unless it cites another place.
After a review of the same day: `ErrConfigTaken`, and what is said of the key file after each error (§6, §12); a
`strata-config` that the listing does not show, blocks behind 18 foreign keys, and the key of 64 zeros (§6).
On the same day the owner decided that a key longer than 1,024 bytes is cut in a message (O5, §7). The exact form of the cut
is still my judgement. The other answers are as they were.
**Revised:** 2026-12-25, for ADR 0073 (compression) — on that day the owner decided that a later compression method comes with a
new level, as §2 and §3 say. What this ADR only assumed about compression is now settled. Corrected in place: *Context*; §2, one
row; §3, the body of a block and the hard case of a new method, which gave a wrong reason and a wrong order of checks; §6, the
memory for encrypted chunks, which counts the form byte, the flag `--compression`, and text 23, which is new; §12, `CreateOptions`;
§13, tests 16 to 18, 29 and 31, and the vectors V3 and V4, which the session computed again on that day; §14, P6 and P7.
After a review of the same day: a block can get a new form although nobody touched the file, the retained root or the snapshot that
holds it (§1, §2, §3), and a later form obeys a third rule (§3). What v0.3 does and the bytes of `fsinfo` did not change.
**Clarified:** 2026-12-25, before part P7 — §6 and §12 to §14 say what the command `strata create` leaves open: the texts and the
order of its errors, the help, an interrupt, the seams for its tests, and that no command line reaches it before ADR 0069. ADR 0062
§8 has the texts of the key file. §10 restates E8 and E19 for the command. One check is wider: a link at `--key-file` that leads into
the bucket is refused. Two are new: a `--bucket` whose `..` can lead to two directories, and a `--key-file` that ends in a separator.
The run takes `SIGPIPE`. Each answer is my judgement (Assumptions 37 to 46). §13 says that part C1 of ADR 0073 is on `main`. No byte
of the format changed.
**Revised:** 2026-12-25, for ADR 0074 (the write cache on a local disk) — the owner decided on that day that the first format carries
the reservation of a write cache (O6). So the format of level 1 changed, before any release wrote it: the byte at offset 35 of the
payload is `reservation`, and if it is 1, 24 bytes follow the retained roots (§4). v0.3 never makes a reservation. A writable `Open`
refuses one, and a read-only mount warns (§7, §9). Corrected in place: §4; §7 to §14; Assumptions 5 and 8; the row of ADR 0062 §12 in
*Revisions*; and the duties of ADR 0070. An `fsinfo` without a reservation has the same bytes as before, so V1 to V6 stand. V7 is new.
**Clarified:** 2026-12-27, after part F2 — §9 says that the order of log lines for one `fsinfo` is not fixed. §12 says that `Next` also
refuses a base with a zero `ID` and a `Since` that is not 0. Both are my judgement, and agree with the code of F2.
**Revised:** 2026-12-27 — cross-references for ADR 0068, which meets the duties that §8 to §11, test 26 and *What this does not
decide* hand to it. Each place now names the section. Two statements are corrected. In §8, no change that an earlier attempt held can
be missing from the next point, since the mount holds every block that the change needs. In §9, no point starts in doubt, and
`Settle` runs instead, so §9 has new numbers for what a doubt costs. One rule of `internal/volume` is new: an idle read that the
caller cut off logs nothing (§9, test 54). Its code came with part P6c of ADR 0068. No byte of the format and no verdict changed.
After a review of the same day: that rule holds for a read-only mount too, whose failed read has a log line of its own (§9, test 54).
**Revised:** 2026-12-29 — for the owner's decision of that day about the form byte (ADR 0073 §18). Its part C2 is now C2a and C2b.
`create` joins the list of commands after C2a. No release may write format 3 before the security review of ADR 0073 §4, C2b and C3
(§14). §13 divides the row about a start block in an unknown form. For ADR 0076, §6 says where the refusals of a flag for the store
come in the order of errors. No byte of the format and no text of this ADR changed.
**Revised:** 2026-12-29 — for ADR 0070, which has the commands under `strata admin`. §9 no longer asks `verify` to read `fsinfo` every
W/2, and says when a missing block is damage. Two refusals of §7 match the new error `volume.ErrLost`. With part K8 of ADR 0070, every
text of §6 and §7 that says `strata create` says `strata admin create`, and text 16 of §6 names `strata admin test-store` in place of
`strata --check`. The texts here stay as the record.
**Revised:** 2026-12-29 — for the block version of ADR 0073, by the owner's decision of that day. The first byte of a body is its block
version, and level 1 has the versions 0 to 3 (§3). The text says *block version* where it said *form*, but for the notes above. §2 has a row
for another method of encryption. The three rules of §3, `fsinfo` and what a mount does at each level did not change.
**Note:** 2026-12-29 — with part K9d of ADR 0069 §25, two rows of the refusals of §7 get an ending if the store answered with status 403: a read of
*K* that fails, and a listing that fails with another error. The ending names the permissions that strata needs (ADR 0069 §20). The table here stays as
the record.
**Revised:** 2026-12-29 — for ADR 0069 §20. The two texts of §7 that name a foreign object said that strata did not write it, also of a key under
`chunks/` or `snapshots/`, which v0.2 wrote. With part K9d of ADR 0069 §25, such a key gives a text of its own, for a mount and for a creation. §6 and §7
say so, and §13 has the tests. After a second review of the same day: such a key is named before every other foreign key, so that a `.DS_Store` of the
Finder does not hide it. For that, the last listing of §7 asks for at most 18 keys and no longer for 2. The number of requests, the order of the checks
and every other text did not change.
**Revised:** 2026-12-29 — for the owner's decision of that day that compression leaves v0.3 (ADR 0073, *Context*). Level 1 has the block versions 0 and 1,
and no longer 0 to 3 (§3). In v0.3 a new filesystem always has `compression none`. `--compression deflate` is refused, text 29 is new, and texts 23 and 27,
the warning and step 3 of §6 wait for the release that compresses (§6). `CreateOptions` has no `Compression` (§12). Part K8 of ADR 0070 brings this into the
code. §2, §13 and §14 follow. The review of ADR 0073 §4, C2b and C3 no longer come before the tag of v0.3. This replaces what the first note of this day
says of them. No byte of `fsinfo` changed. After a review of the same day, §13 also names test 16 among those that part K8 changes.
**Note:** 2026-12-29 — for the briefs of part K9d of ADR 0069 §25. §13 has a row for the ending after a status 403. That ending comes with every text of
`internal/volume` that has one of the two beginnings, also outside `Open` (ADR 0069 §20). No rule of this ADR changed.
**Revised:** 2026-12-30 — after the review of part K9f of ADR 0069. The message for another writer (§9) no longer says only to mount again, since that loses
changes (Assumption 52). §6 says that every command refuses a `--bucket` that leads to two directories (ADR 0070 §1). No verdict and no byte changed.

## Context

**What forced a decision now.** `fsinfo` is the one object that strata writes more than once. Each
consistency point writes it whole. ADR 0062 §5 fixed its envelope and left the payload open. ADR
0061 §9 gives this ADR the payload, `strata create`, the mount and the load. No code of format 3
can store a filesystem before that is settled.

**Why the payload matters more than its size.** Format 3 is not released. After the release, ADR
0045 §2 makes each new field a new format, and v0.3 has no converter. So each later addition would
make each user copy all data. The owner expects most users to "use encryption and store large files,
like videos or other big data files." At 1 PiB a copy is not a small request. So the main question
is what v0.3 must write and refuse, so that later releases can go on without a copy.

**What binds this ADR.** The owner decided these, and they are not reopened here:

- Format 2 is refused by name. Migration is by copy. v0.3 deletes no block (ADR 0061 §3, §5, §6).
- K is 16 retained roots and W is 24 hours. Readers refresh within W/2 (ADR 0061 §7).
- `strata create` needs `--key-file` or `--no-encryption`. `--generate-key` and `--resume` are flags
  of their own. strata never deletes an unfinished `strata-config` (ADR 0062 §8, §9).
- A running mount refuses an `fsinfo` whose epoch is below its own. A new mount does not detect a
  rollback (ADR 0062, R4).
- Two versions of the format can be in one filesystem, as a direction (ADR 0066 §13, O4). The owner
  accepted with it 4 bits for the version of an inode record. They also accepted a field of required
  features in `fsinfo`. Their rules of §1 now put a level in its place.
- One security style for each filesystem, chosen at creation, never mixed.
- S3 Object Lock in compliance mode comes with the v0.4 cleanup, as a setting of the filesystem.
- Rollback is in v0.4, and is a new commit at a higher epoch.
- A replica in another bucket holds its own snapshot table, with the same id and key.
- Compression uses deflate. It is on by default only in a plain filesystem. The text of the warning at
  creation is decided too. Since 2026-12-29 all of this is for the next release. v0.3 creates every filesystem without compression.
- The rules on levels in §1, and the answers under *The owner's decisions*.

**What this ADR takes from ADR 0073.** Compression is a line of `strata-config`, which §6 needs for
`--compression`. The first byte of a body is its block version, which §3 needs. When this ADR was accepted, both
were assumptions.

**What this constrains.** ADRs 0068 to 0073 and the v0.4 ADRs. The normative text is in
`docs/DESIGN.md` §3 to §6.

**Terms.** A *release* is a build of strata. A *point* is a consistency point. An *attempt* is one
try to write `fsinfo`. The *base* of a mount is the `fsinfo` that its tree descends from. *Newer* means
of a level or a version that a release does not know. In the tables, *derived* means computed from the
layout, and *assumed* means my judgement. Nothing in this ADR was measured.

## Decision

### 1. The level

**`fsinfo` holds the level of the filesystem**, a whole number from 1. A level says which formats the
filesystem can hold inside bucket format 3. Each release knows every level up to a highest one.
v0.3 writes level 1, and knows only level 1. Level 0 is damage.

**The owner's rules**, of 2026-12-24, verbatim:

> 1. Older version may try to read but only in read only mode. It must be clear that there might be some data that older version cannot read properly.
> 2. There must be atomic, monotonic way to raise the filesystem level. Once the level has been raised, it cannot be lowered. When it's raised, older clients MUST access it read only. Compatible clients MUST write new data in the new format. Newer clients MUST support older formats.

**What a release does**, by the level that it finds:

| The level | A writable mount | A read-only mount, `info` and `verify` |
|---|---|---|
| One that it knows | Works, and writes the formats of that level | Work |
| A higher one | Refused at the start | Work, with a warning. What is newer gives an error (§3). If that leads to record 1, a read-only mount is refused too (§7) |
| 0 | Refused as damage | Refused as damage |

**The level is judged first**, directly after the envelope opened. So a release never calls a
filesystem damaged that it only does not know.

**The refusal of a writable mount**, where 2 is the level that was found and 1 the highest known:

```text
the filesystem has level 2, and this release of strata knows levels up to 1; use a release that knows level 2, or mount with --read-only
```

**The warning**, for everything that reads such a filesystem:

```text
the filesystem has level 2, and this release of strata knows levels up to 1; some data may be unreadable with this release, and gives an I/O error; a release that knows level 2 can read all of it
```

- **Both begin with the name of the store**, as `B: `.
- **A read-only mount logs the warning at `Warn`**, before it serves the first call. The log goes to
  standard error, so the operator sees it at the start.
- **`info` and `verify` show it on standard error** too. ADR 0070 has the details.

**Raising the level.** One swap of `fsinfo` raises it, by the same compare-and-swap as every point
(§8). So every reader sees the old level or the new one, and nothing between.

- **It is a point like any other.** It has a new epoch, attempt and time, and the root of the base
  becomes a retained one. It also writes the bytes that the new level adds to the payload (§4).
- **Only a command of the operator raises it.** A mount never does it on its own. The session added
  this to the owner's rules (*The owner's decisions*).
- **A new release mounts a filesystem of an older level writable**, and writes that level's formats
  until the level is raised. This is the session's reading too.
- **v0.3 has no such command**, since it knows one level. The first release that knows two brings it.
- **The command says what it does:** older releases can then only read, and it cannot be undone.

**Why the level can never fall:**

| Where | What keeps it |
|---|---|
| A new point | `Next` copies the level of the base. `Encode` refuses a level that the release does not know |
| An attempt that was made before the raise, and lands late | It carries the ETag of the old `fsinfo`, so the store refuses it |
| A settling read, or the idle read of a writable mount | A higher level is `Theirs`, and the mount writes no more (§8). The base changes only to an `fsinfo` of this mount, and each of those has the level of its base or a higher one |
| A refresh of a read-only mount | It does not move to a lower level (§9) |
| A rewind to a retained root | The level belongs to the filesystem and not to a root. The new point copies it from the base |
| A rollback (#247) | It is a new point too. It takes the root of a snapshot, and the level of the current `fsinfo` |

**What stays open:**

- **Somebody puts an old `fsinfo` back.** Then the level falls with everything else, and a new mount
  does not see it. The owner accepted that a new mount does not detect a rollback (ADR 0062, R4). The
  old `fsinfo` names only roots from before the raise. So an older release that then mounts it finds no newer
  version of a structure. It can find a block of a newer block version, if equal content was stored again after the
  raise (below). That block gives an error, and never wrong data (§3).
- **A store without conditional writes, and a local directory that two processes use.** There a swap
  is not atomic (ADR 0013, Assumption 5; ADR 0021). A later release must not raise the level there
  unless the operator promises that no mount runs. On a store without conditional writes, that promise is not
  enough. A write of a mount that has ended can still land late and replace the new `fsinfo`. Then the level falls,
  although the promise was kept. The command that raises the level must say so there.

**What a later release must do about mounts that run while the level is raised:**

- **It tells the operator to unmount every writable mount first.** It cannot find them. It can show
  the `label` and the `time` of the last `fsinfo`.
- **If one runs all the same, nothing that was reported as durable is lost.** Its next swap fails. One
  read shows another writer, and the mount diverges. That holds for a mount of a newer release too. An
  idle one finds out within W/4 (§9).
- **Between the raise and that moment**, an older mount can still store blocks. No root names them.
- **A read-only mount goes on** (§9).
- **The raise itself can be in doubt.** Its swap can get no reply, and the read after it can show the old `fsinfo`.
  The raise can still take effect later. The command must say that. It must not say that the level stays as it was.

**"New data in the new format".** The owner's words are taken literally. New data is every block and every
record that a point stores after the raise:

- **If a level defines a new version of a structure, every such structure that a point stores after the raise has
  that version**, also one that needs nothing of it. So a file without an ACL gets the new version too when its
  record is written.
- **A structure for which the level defines no new version stays as it is.**
- **A new block version is not a new version of a structure.** It says how a body holds the plaintext (ADR 0073 §3). The ADR of that level
  says which blocks get it.
- **A structure that is already stored keeps its version.** A new version is other plaintext, so it has another
  name and replaces nothing. What a retained root or a snapshot holds never changes.
- **A block keeps its block version until equal content is stored again.** A block is named from its plaintext, so it has
  one key in every version. A mount that does not know the block uploads it again (ADR 0063 §8). If the new block version is
  used for it, that body replaces the old one. The block can also belong to a file, a retained root or a snapshot
  that nobody touched. An older release can then no longer read it there. A newer release reads it as before.
- **Whether a writer avoids such a replacement is open.** The ADR of a level that has a new block version must answer it.
- **A record is written alone.** The other 255 of its block keep their bytes, and so their version (§3).
- **A file's tree and a directory are canonical as a whole** (ADR 0066 §13). If a level changes the shape of
  one, that level's ADR says when such a tree changes as a whole. The simplest rule is at its first change.
- **A background job that changes the rest stays possible** (ADR 0066 §13). It is not designed here. The rules
  need none, with one exception.
- **The exception is a level that changes what stored records mean**, such as access rules from a parent or from a
  setting (§3, *Access rules from somewhere else*). Each record that the new rule reaches must be stored in the new
  version before the rule applies to it, or in the same point. Otherwise that rule can only be chosen at creation.

**What follows for an older release.** An older release can mount the filesystem read-only only as long as it can read
all that leads to record 1. A new version of any of these ends that:

- **The inode file's own record.** Every point stores it, so the raise itself ends the read-only mount.
- **A `SIND` node.** If the inode file has more than one block, the first point after the raise that changes the inode
  file ends it.
- **The inode record.** The first change in `/` after the raise writes record 1 in the new version, and ends it (§7,
  step 9).
- **The block version**, if inode-file blocks or the indirect blocks of the inode file get a new one. That can
  also happen to such a block of an old root, when equal content is stored again.

The owner's rule 1 says that an older version "may try to read". The review of this ADR found this consequence. **The ADR
of the first such level must put it to the owner.** It binds nothing in v0.3.

**"Newer clients MUST support older formats".** This is a promise for every later release:

- It reads every level from 1 on, also if data of several levels is in one filesystem.
- It writes at the level that the filesystem has, so it keeps the code that writes each level.
- **The code for an old format is never dropped.** ADR 0066 §13 allowed that once no old record is left.
  The owner's rule does not.
- **I read "older formats" to hold from format 3 on.** So a release with a later format number must
  still read format 3. Format 2 stays refused, by the owner's earlier decision (ADR 0061 §5).

**The rules for the ADR of every later level:**

1. **A level keeps its meaning for good.** What it adds is fixed when the first release writes it.
2. **The level is raised before the first thing that needs it is stored, or in the same point.**
3. **A change that an older reader would misread carries a new version**, in the smallest structure that
   holds it (§3). If an older reader reads it correctly, it needs none.
4. **Whatever is new about the filesystem itself** goes into the bytes that a level adds to the payload
   (§4), and never into `strata-config`.
5. **At an older level, a release writes nothing that the level does not define.**

**What a level cannot do.** Some changes cannot meet rule 3, because an older release has no place where it
would see a version:

- a change of the envelope, of the place of the level, or of the fixed part of the payload (§4);
- a new line or a new value in `strata-config`, which every release judges before `fsinfo`. A plain
  `max-chunk` above 16 MiB is one (ADR 0064 §9);
- another way to derive the key of `fsinfo`, or other keys of the objects `fsinfo` and `strata-config`.

For these a new format number stays the last way. It means a copy of all data, or a decision on what
else to do. The owner decides that when the case comes.

**What this revises.** ADR 0045 §2 said that each new field is a change of format. From format 3 on,
a new level serves too. ADR 0045 §1 promised nothing about later releases. *Revisions* has the texts. The
number in `fsinfo` and in `strata-config` stays 3 at every level, so ADR 0062 §6 holds as it is: both
numbers are the same.

### 2. What later releases do with it

"Now" is what v0.3 writes. No row has a field that waits for it. Each is a field or a version that a
later level defines. The last column is what a v0.3 release can still do after the raise, always
read-only:

| What | Now | Later | v0.3 |
|---|---|---|---|
| ACLs and other attributes, `attrs` and `flags` (ADR 0065 §13) | Zeros | A new version of the inode record | Reads the objects whose record was not written since the raise. The others give an error. Once record 1 was written, it cannot mount the filesystem (§1) |
| A new layout of the inode record (ADR 0066 §13, O4) | Version 0 (§3) | A new version of the inode record | The same |
| Content-defined chunks (#18, ADR 0064 §3) | Nothing | A level, whose writer cuts so. No new version, since every reader follows spans | Reads everything |
| Compression itself, and another method after it (ADR 0073 §7, §19) | Nothing. Every new filesystem has `compression none` | A new block version for each. The next release decides if a filesystem that v0.3 made can compress too | Reads the chunks that still have an old block version. A chunk of an old file can lose it, when equal content is stored again (§1). If inode-file or indirect blocks get the new one too, it can lose the mount (§1) |
| Another method of encryption (ADR 0073 §3) | Nothing | A new block version, and what the ADR of that level says of `strata-config` | Reads the blocks that still have an old block version. A block of an old file can lose it, when equal content is stored again (§1). If inode-file or indirect blocks get the new one too, it can lose the mount (§1) |
| Folded names (ADR 0066 §7) | Nothing | A level at creation, a field with the version of the folding table, and a new version of each directory's record | Cannot mount it |
| The security style | Nothing. A filesystem without the field is Unix | A level at creation, a field, and a new version of every record in a Windows filesystem | Cannot mount a Windows one |
| The Object Lock setting | Nothing | A field of `fsinfo` | Reads everything |
| The replica marker (#266) | Nothing | A field of `fsinfo` | Reads the replica |
| `restoredFrom` (#247) | Nothing | A field of `fsinfo` | Reads everything |
| A snapshot schedule | Nothing | A field of `fsinfo` | Reads everything |
| The v0.4 sweeper | Nothing | A level, if a v0.3 writer must stay away before the first delete (#111) | Reads everything |

- **Object Lock, the replica and the sweeper** need one thing of an older release: that it does not
  write. A v0.3 writer would store blocks without a lock, or fork the replica. The level stops it with no
  rule of its own.
- **Folded names and the Windows style.** The root directory's record is then newer, so v0.3 cannot
  even start a read-only mount (§7, step 9). It says that the record has another version, and not that
  it is damaged. ADR 0066 §7 asks for that refusal.
- **Both are chosen at creation.** An existing filesystem of v0.3 is Unix, and stays so unless the
  user copies it, since Windows names need another order of names.
- **Why the lock setting is not in `strata-config`.** That object never changes. A retention time can.
- **The level of a replica is its own**, and is at least that of its source. #266 has the details.
- **A creation at a higher level** can be cut short, and v0.3 must not finish it at level 1. v0.3 refuses to
  resume if the bucket holds any object that is no start block (§6). So the later release stores such an
  object directly after `strata-config`. A first block whose record 1 is newer is one. A cut between the two leaves
  `strata-config` alone. v0.3 can finish that as a filesystem of its own, unless it says `compression deflate` (§6, text 29).

**What is lost against a list of features.** The earlier text of this ADR had a list in which each
entry said who must know it. With one level, every older release loses its write access at each raise. That is also so for a function
that it could have ignored, such as `restoredFrom`. The owner chose that.

**This answers the four points of ADR 0065 §13:** a later release raises the level, and does not take a
new number. ADR 0045 is revised, and ADR 0062 §6 is not. An existing filesystem can get attributes,
and the operator asks for it. Rule 2 of §1 stores the level in time, and it stays after a rewind.

### 3. What is newer is an error, and never wrong data

**The rule.** An older release must recognise everything that it does not understand. It then answers
with an error, `vfs.ErrIO`, and logs a line that names the version. It never returns bytes that it
misread. It never serves an object whose access rules it does not know. And it never calls it damage.
This is the session's reading of "cannot read properly" in the owner's rule 1 (*The owner's decisions*).

**One error says it everywhere.** `seal.ErrNewer` is wrapped by every error for a version that
strata does not know. An error that matches it matches none of the errors for damage.

**Each structure**, as v0.3 judges it:

| Structure | Where its version is | Before this ADR | What changes |
|---|---|---|---|
| The envelope of `fsinfo` | The format number | `*seal.UnknownFormatError`, which is not damage | Nothing |
| `strata-config` | The format number | The same. A new line or value is damage | Nothing. Rule 4 of §1 keeps new things out of it |
| The payload of `fsinfo` | The level | Not built | The level is judged first, and added bytes are skipped (§4) |
| An inode record | The upper 4 bits of byte 60 | Damage, by rule `Reserved` or an earlier one | `StateNewer` and `*VersionError`, below |
| The inode file's own record | The same bits | Damage, by rule `FileZero` or an earlier one | `*VersionError` |
| A block of the inode file | None. Each record is judged alone | | Nothing. If the layout of the file changes, its own record gets a new version |
| A node of a file's tree, `SIND` | Byte 4 | `RuleVersion`, which matches `ErrMalformed`, so it is damage | It matches `seal.ErrNewer`, below |
| A leaf and a node of a directory, `SDIR` and `SDIX` | Byte 4 | The same | The same |
| The entries in a directory's record | The version of the record | Damage | As the record |
| The body of a block | Its first byte, the block version (ADR 0073) | Not built | An unknown block version matches `seal.ErrNewer`, and not `seal.ErrCorrupt`. One case is damage: only the first byte is wrong, and the rest is a sound body (ADR 0073 §5). A later block version obeys the three rules below |
| The order of names | None in the blocks | Not seen: a lookup would find no such name | Rule 3 of §1 puts the version into the directory's record |
| Spans | None | Read correctly, whatever the chunker | Nothing |
| `type`, `mode`, `flags` and `attrs` of a record | The version of the record | An unknown value is damage | It stays damage in version 0. A new value needs a new version |
| `type` in a directory entry | The version of its leaf | The same | The same |
| Limits, such as the largest `size` or `depth` | The version of the record | Damage, by a rule of the root | The same |
| The snapshot table | None that v0.3 reads | | v0.3 does not judge the reference (§5) |

**The version of an inode record.** The upper 4 bits of byte 60 of a record are its `version`. The other
12 bits of bytes 60 and 61 stay `flags`, and must be 0 in version 0. v0.3 writes version 0. No byte of a
sound record of today changes.

**The version is judged first, for every record that is not all zero**, before `Zero` and `Type`:

- 256 zero bytes are a free record, as before.
- Version 0 goes on to the rules of ADR 0065 §2.
- Versions 1 to 15 give `StateNewer` and a `*VersionError`.
- 15 is kept free. A later release can use it to say that the version is somewhere else. So 14 are left. A
  later version can also say how its own unknown flags are judged, so not each addition takes one.

**The inode file's own record has the same 4 bits**, and `DecodeFile` judges them first too.

**`StateNewer` has no edge in the machine of ADR 0065 §6.** So no call changes, overwrites or frees
such a record. A new version of its block carries its bytes as they are, as for a damaged one. The error
says:

```text
inode record 700 has version 1, which this release of strata does not know
```

For the inode file's own record it says `the record of the inode file has version 1, …`.

**The version of a block of a tree.** The smallest change is this:

- **`RuleVersion` stays a rule**, and its error stays a `*MalformedError`, in `internal/tree` and in
  `internal/dir`. So every place that decides by the type goes on as it is.
- **That error wraps `seal.ErrNewer` and not `ErrMalformed`.** It gains the field `Version`. All other
  rules stay as they are.
- **Its text** is `m/ab…/… (indirect) has version 2, which this release of strata does not know`, with the key
  and the kind of the block. Without a `Ref` it begins with `the block`.
- **The order of the rules stays.** `RuleLength` and `RuleMagic` come before `RuleVersion`. So they hold for every
  version. A later version keeps the magic, the place of the version byte, and the least length of its
  structure: 56 bytes for `SIND`, 35 for `SDIR` and 68 for `SDIX`.
- **A writer treats such a block as a lost one** (ADR 0066 §8): `Splice` of a directory gives a `*LostError`. A
  writer meets one only after a fault, since a raised level stops an older writer.

**The block version.** Level 1 has the block versions 0 and 1 (ADR 0073 §3). So a compressed block, which has version 2 or 3, is stored only in a filesystem
of a higher level, whatever its `strata-config` says (ADR 0073 §19). Every later block version obeys three rules:

1. It keeps the version byte in its place, the first of the body.
2. Its stored body is never longer than the `MaxBody` that level 1 has for that kind. An older release checks the
   length before the block version and the name, in `internal/block` and in `internal/seal`. It would call a longer body
   damaged.
3. The bytes after its version byte are never what follows that byte in a sound body of an earlier block version for the same
   name. An older release tests exactly that, and calls such a body damaged (ADR 0073 §5). The test of v0.3 cannot
   change after the release.

**An example that breaks rule 3** is a plain block version that holds the length, and then the deflate stream of the regrouped bytes. If a
chunk is one repeated byte, regrouping changes nothing. The rest of the body is then that of a sound block of version 2, and a release that knows version
2 would say damage. How a block version meets the rule is for the ADR of its level. ADR 0073 §19 shows that versions 2 and 3 meet it.

**At a level that the release knows**, nothing newer can be there after a correct raise. If v0.3 finds
such a thing at level 1, it is one of these:

- a changed bit in a plain filesystem;
- a fault in a later release;
- a newer block version, after somebody put an old `fsinfo` back (§1).

The error is the same, and `verify` reports it apart from damage.

**The hard cases**, each on a v0.3 release that reads a filesystem of a higher level:

- **A file with an ACL.** Its record has a new version. So `LOOKUP`, `GETATTR`, `ACCESS` and `READ` of it give
  `vfs.ErrIO`. A listing shows its name without attributes (ADR 0066 §9). v0.3 never falls back to
  its mode bits, so the file is not open to those whom the ACL refuses.
- **A file without an ACL**, in the same filesystem. If its record was written since the raise, it gives the same errors
  (§1). If not, v0.3 reads it.
- **A directory with a newer record.** The same holds for it, and so no path leads to what is below it. If it is the
  root directory, v0.3 cannot mount the filesystem.
- **Access rules from somewhere else.** A later level can take the rules of a file from its parent or from a
  setting of the filesystem. Then that file's record needs the new version too, though nothing in it is
  new, and also if it was not written since the raise. A client can hold a handle of the file, and v0.3 would judge it by its mode bits alone.
- **The Windows style.** For that reason every record of such a filesystem has a new version. v0.3 cannot mount
  it.
- **Folded names.** v0.3 would look for `README` in another place than the one where it is, and find a gap. It would
  answer `vfs.ErrNoEnt`. The nodes on the way can be sound, so no version of a leaf helps. The smallest
  structure that holds the order is the directory's record. With a new version there, every lookup
  gives `vfs.ErrIO`.
- **Content-defined chunks.** v0.3 reads them by their spans, and correctly. They need no new version, as long as each
  chunk is at most `max-chunk` and each span but the last at least 4,096 bytes (ADR 0064 §3). v0.3 cannot change
  such a tree, and the level keeps it from trying.
- **Compression, or a new method for it.** If only chunks get the new block version, only those are unreadable. A `READ` that needs one gives
  `vfs.ErrIO`. The rest of the file can be read. An older file can be read too, but for each chunk whose content was
  stored again with the new block version (§1). A block is named from its plaintext, before compression. So v0.3 cannot check
  the name or the tag of a block version that it does not know. It first makes sure that the body is not one that the
  filesystem can hold, with a wrong first byte (ADR 0073 §5).
- **A lost place in a directory.** If one leaf is newer, names in its range give `vfs.ErrIO`, never `vfs.ErrNoEnt`. A
  listing gives the entries before it, and then `vfs.ErrIO`.

**What the client sees.** `vfs.ErrIO` is `NFS3ERR_IO`, and a user sees "Input/output error". NFSv3 has no
status that says "newer". The log and the warning of §1 say it.

### 4. The payload of `fsinfo`

All integers are big-endian. The payload is a fixed part, the retained roots, the reservation if there is one, and what a
later level adds.

**The fixed part:**

| Offset | Size | Field | Value |
|---|---|---|---|
| 0 | 4 | `level` | 1 to 2^32 − 1. v0.3 writes 1 |
| 4 | 8 | `epoch` | 1 to 2^63 − 1 |
| 12 | 8 | `time` | When the attempt was made. Signed nanoseconds since 1970 |
| 20 | 8 | `change` | The counter of ADR 0065 §8, 1 to 2^63 − 1 |
| 28 | 4 | `window` | W in seconds. At least 3,600. v0.3 creates 86,400 |
| 32 | 1 | `keep` | K, 1 to 64. v0.3 creates 16 |
| 33 | 1 | `retained` | How many retained roots follow, 0 to `keep` |
| 34 | 1 | `labelLen` | 0 to 64 |
| 35 | 1 | `reservation` | 0 for none, 1 for one. Every other value is damage at level 1 |
| 36 | 16 | `writer` | 16 random bytes, drawn for each mount and each creation. Not all zero |
| 52 | 16 | `attempt` | 16 random bytes, drawn for each attempt. Not all zero |
| 68 | 64 | `label` | Host and process id of the writer, for a log. Bytes 0x20 to 0x7e, then zeros |
| 132 | 256 | `active` | The inode file's own record of the active root (ADR 0065 §3) |
| 388 | 256 | `snapshots` | The reference to the snapshot table. All zero is an empty table (§5) |

**The retained roots** begin at 644. Each has 272 bytes: `epoch` (8), `time` (8), and the
inode file's own record of that root (256). The newest is first. The epochs descend strictly. Each is
at least 1 and below `epoch`.

**The reservation** says that a write cache on a local disk holds the filesystem, and that only its holder may write (ADR 0074
§2). If the byte at offset 35 is 1, 24 bytes follow the last retained root:

| Offset there | Size | Field | Value |
|---|---|---|---|
| 0 | 16 | `id` | Random, new for each reservation and each start of its holder. Not all zero |
| 16 | 8 | `since` | When the reservation was first taken. Signed nanoseconds since 1970. A start of the holder keeps it |

- **The holder's name and its last upload have no field of their own.** They are `label` and `time`. Only the holder writes
  `fsinfo` while the reservation stands, so both are its own.
- **v0.3 never makes a reservation.** It refuses to write beside one (§7), and a read-only mount warns (§9). Every release that
  writes format 3 must know the reservation, since one that does not would write past it.

**What is the same at every level.** Every field of the fixed part but `reservation` keeps its place, its meaning and its
bounds, and so do the retained roots. An older release relies on that. It needs `epoch`, `writer`, `attempt`, `window` and the
roots to read at all.

**What a later level may add:**

- **Bytes after the last retained root.** Level 1 has only the 24 of a reservation.
- **Another meaning for the byte `reservation`.**
- **A new version of a record**, in `active` or in a retained root (§3).

**What a release does with that:**

| | At a level that it knows | At a higher level |
|---|---|---|
| Bytes after the retained roots | Exactly those that the level defines. At level 1 these are the 24 of a reservation, or none. Any other number is damage | Skipped, and not judged |
| The byte `reservation` | As the level says. At level 1 it is 0 or 1 | Skipped, and not judged. So such a release does not know if there is a reservation. It only reads there |
| `active` is newer | `*VersionError` | The root cannot be read. A mount fails with the `*VersionError`. A running read-only mount keeps its root (§9) |
| A retained root is newer | `*VersionError` | That root alone cannot be read. The epoch and the time of it are known |
| Every other rule | Holds | Holds |

An older release never writes the payload of a higher level. So it can never drop what it skipped.

**The sizes**, derived. The first two rows have no reservation:

| | Payload | Object, plain | Object, encrypted |
|---|---|---|---|
| A new filesystem | 644 | 748 | 764 |
| 16 retained roots | 4,996 | 5,100 | 5,116 |
| The most at level 1, with 64 retained roots and a reservation | 18,076 | 18,180 | 18,196 |

**The object is at most 65,536 bytes, at every level.** The read has that limit (ADR 0051 §2), and
`OpenFsinfo` checks it again (ADR 0062 §5, step 1). A longer object is damage. So one hostile `fsinfo` costs 64 KiB.

**So a later level can add at most 47,340 bytes.** That is what is left in an encrypted object with 64
retained roots and a reservation: 65,536 − 120 − 18,076 (derived). More than that belongs in a block, and `fsinfo` holds a
reference.

**How it is decoded:**

1. The level: at least 4 bytes, and not 0.
2. The length of the whole payload: at least 644, and at least 644 + 272 × `retained`. At level 1 it is exactly
   644 + 272 × `retained`, and 24 more if the byte `reservation` is 1.
3. The fields in their order, then `active`, then each retained root, the newest first. Of one root, its
   epoch is judged before its record. At level 1, the `id` of a reservation comes last. The first fault is the one in the
   error.

- **No count is used before it is compared with the bytes that are left** (ADR 0063 §5, rule 1). The
  decoded form is less than 8 times the payload plus 4 KiB (rule 2).
- **One content has one encoding.** No field can be written in two ways.
- **W fits in 64 bits of nanoseconds** for every value of its 4 bytes.
- **No rule compares two times.** A wrong clock must not stop a mount.
- **v0.3 obeys `window` and `keep` as it finds them**, and copies them. So a later release can change
  them in a filesystem that v0.3 still writes. ADR 0061 §8 says what a lower W must wait for.

**What the retained roots are.** They are the 16 roots before the active one. When a point is stored,
the root that was active becomes the first of them, and the last one leaves. So a new filesystem has
none.

**This changes ADR 0061 §7.** There, `fsinfo` holds the 16 most recent committed roots, and every
point adds its own. So the active root is one of the 16, and 15 are left to go back to. Here
`fsinfo` holds 17 roots in all: the active one, and 16 to go back to. That costs 272 bytes in each
`fsinfo`.

**What is not a field.** There is no next inode number: the size in each root says it (ADR 0065 §1).
There are no totals: they are in each root's record.

**`change` never falls.** A new `fsinfo` holds at least the value of its base. A rewind takes an old
root and keeps this counter.

**A content of `fsinfo` never repeats**, since each attempt draws `attempt`. So a store whose ETag is
a digest of the content never gives one ETag to two versions, also in a plain filesystem.

### 5. The snapshot table is outside `fsinfo`

**`fsinfo` holds one reference of 256 bytes, and not the table.** 256 bytes are enough for an inode
record, so the table can be a tree of any size. v0.4 defines what the bytes mean and what the table
holds. In v0.3 all of them are zero.

**What v0.3 does with a reference that is not zero.** It copies the 256 bytes unchanged into each new
`fsinfo`. It does not judge them. At level 1 it may write, and it logs once at `Info` that the
filesystem has snapshots that this release does not show.

- **This is safe because v0.3 deletes no block.** Whatever the table names stays.
- **Whether the snapshots of v0.4 need a new level** is v0.4's to decide.
- `info` and `verify` say that the table is there and was not checked.

**Why not in `fsinfo`.** Each `fsync` waits for a point, and each point writes `fsinfo` whole. An
entry in it would take about 340 bytes: a record, a name and a time (*assumed*). Derived:

| Snapshots | `fsinfo` with the table inside | With a reference |
|---|---|---|
| 0 | 5 KB | 5 KB |
| 255 | 92 KB | 5 KB |
| 1,024 | 353 KB | 5 KB |

At 100 Mbit/s, 92 KB take 7 ms and 353 KB take 28 ms, for each point. In a versioned bucket, a
million points would leave 92 GB of old versions with 255 snapshots, and 5 GB with a reference.

**What the reference costs.** Making or deleting a snapshot stores at least one more block. That
happens rarely, and the point that carries it stores blocks anyway.

**No new block kind now.** v0.3 never fetches a block of the table. So a later kind, with a label of
its own (ADR 0062 §2), changes nothing that v0.3 reads or writes. It is not a new format.

**What this asks of v0.4:** the sweeper marks the blocks of the table and of every root in it. If it
cannot read the table whole, it deletes nothing.

### 6. `strata create`

**Compression is not in v0.3** (ADR 0073 §19). What this section says of the default `deflate`, of the warning, of step 3 and of texts 23 and 27 is for the
release that compresses. *What v0.3 does about compression*, at the end of this section, holds in its place. The part K8 of ADR 0070 changes the code.

**The flags:**

| Flag | Default | Meaning |
|---|---|---|
| `-b`, `--bucket` | required | As for a mount |
| `--endpoint`, `--region`, `--path-style` | as for a mount | As for a mount |
| `--key-file PATH` | none | Encrypt with this key. This flag or `--no-encryption` is required |
| `--generate-key` | off | Make the key file first (ADR 0062 §8) |
| `--no-encryption` | off | Make a plain filesystem |
| `--chunk-size KIB` | 1024; 0 means the default | `max-chunk` |
| `--compression none\|deflate` | `deflate` for a plain filesystem, `none` for an encrypted one. With `--resume`, what `strata-config` says. In v0.3 only `none`, which is the default | ADR 0073 §6, §19 |
| `--uid`, `--gid` | −1, the id that strata runs as | The owner of the root directory (ADR 0010) |
| `--resume` | off | Finish a creation that was interrupted |
| `--allow-unconditional-root` | off | As below |
| `-h`, `--help` | | |

**The largest `--chunk-size`** is 16,384 KiB for a plain filesystem, which is the cap of the format,
and 32,768 KiB for an encrypted one. The second limit is a rule of this command and not of the
format. The format allows almost 4 GiB, and a mount accepts what it finds.

The reason is the memory for fetches, `FetchBytes`, which is 256 MiB. A flight reserves twice the
largest body, and prefetches hold at most half of that memory (ADR 0063 §9). An encrypted body is 17
bytes longer than its chunk: the version byte and the tag (ADR 0073 §3). With `--compression deflate`, a flight
reserves three times that body and 131,072 bytes (ADR 0073 §10). Derived:

| `max-chunk`, encrypted | Compression | One flight of a chunk reserves | Such flights at once | Prefetches among them |
|---|---|---|---|---|
| 32 MiB | `none` | 67,108,898 bytes | 3 | at most 1 |
| 32 MiB | `deflate` | 100,794,419 bytes | 2 | at most 1 |
| 64 MiB | `none` | 134,217,762 bytes | 1 | 0 |

At 64 MiB, a flight needs 34 bytes more than half of `FetchBytes`. So every prefetch of data would be
refused. The owner's users store large encrypted files and read them in sequence, so they need
prefetch. A user with larger blocks in mind gets 32 MiB, which is 32,768 chunks for each TiB of a file
(derived). A later release can raise the limit with no change of format.

**A key file inside the bucket is refused.** If the bucket is a local directory, the parent directory
of `--key-file` must not be that directory or below it. Else the key would lie beside the data that it
protects. After a cut, `--resume` would also refuse it as a foreign object. strata resolves the symbolic
links of the parent directory. It then compares that directory, and each one above it, with the bucket's
by `os.SameFile`. This happens before anything is written, and is an error of the command line:

```text
--key-file "PATH" is inside the directory of the bucket, so whoever can read the bucket would have the key; choose another place
```

- **The path is taken as the system takes it.** `link/../key` is beside the directory that `link` leads to. So the path is not
  shortened as text, and a working directory that was reached through a link gives the same answer.
- **The parent directory** is all of PATH up to its last separator, with that separator, or `.` if there is none. So that of `/key`
  is `/`, and that of `link/../key` is `link/../`. The sync of ADR 0062 §8 takes the same directory.
- **Without `--generate-key`, the file that a link at PATH leads to is judged in the same way.** A link outside the bucket to a key
  inside it is refused. If the system cannot look at PATH, the target needs no judgement, since the read fails in the same way,
  with KF1. That is so for a missing file, a link that leads nowhere, also into the bucket, and a loop of links. The parent
  directory of PATH is judged all the same.
- **If the bucket's directory or the parent directory does not exist**, nothing is inside, and this check passes. A later step names
  what is missing. Any other error is text 28, with status 1.

**A `--bucket` that leads to two directories is refused.** The local store uses the path in two ways. It opens and makes the
directory, and begins a listing in it, as the system takes the path. It reads and writes the objects under the path that Go has
shortened as text. For `link/../b` these can be two directories. The listing would then find the first one empty, and the creation
would write into the second, which can hold somebody's files, or the key file. To judge only the key file against both would not
help there.

- **The check** is for a local bucket whose path has an element `..`. It compares the directory that the system finds with the one
  at the path that `filepath.Clean` gives, by `os.SameFile`. If neither exists, it compares their parents in the same way, and so on
  upwards. If only one of a pair exists, or if they differ, it refuses. `real/../b` passes if `real` is a directory.
- **If the system cannot look at the path for another reason** than that nothing is there, the check passes, and step 2 gives the error.

It is an error of the command line. This ADR had it for `create` only. Since 2026-12-30 every command refuses such a path, because the
store itself has the fault for every command (ADR 0070 §1, which also says why the store is not changed now).

**No question is asked.** Creation reads nothing from the terminal, so scripts can use it. An
encrypted filesystem with `--compression deflate` needs the explicit flag, and that is the consent.
The warning of ADR 0073 §6 goes to standard error before anything is written. It is due exactly if the creation is
encrypted and `--compression deflate` is given, also with `--resume`. No other way leads to an encrypted filesystem
that compresses, so a `--resume` without the flag repeats nothing. The run that made `strata-config` printed it.

**Another word after `--compression`** is an error of the command line. *V* is quoted by `strconv.QuoteToASCII`:

```text
--compression "V" is not known; give none or deflate
```

**The order of steps:**

1. Judge the flags. Read the key file, unless `--generate-key` is given.
2. Judge the bucket (below). This only reads.
3. Print the warning of ADR 0073, if one is due.
4. With `--generate-key`, make the key file. If its write or its sync returns an error, remove the file
   that this run made, and stop.
5. If the bucket is a directory that does not exist, make it.
6. Write `strata-config`, only if it does not exist. Read it back, and compare the bytes.
7. Store the first block of the inode file. It holds record 1 and nothing else.
8. Write `fsinfo`, only if it does not exist, and settle a doubt as §8 says.
9. Print the result.

With `--resume`, step 6 takes the `strata-config` that is there, and writes nothing. The run does not
know the `--uid` and `--gid` of the interrupted one. It uses its own, so the operator gives them again.
Step 9 prints the owner of the root directory.

**What the first `fsinfo` holds.** Level 1, epoch 1, `change` 1, `window` 86,400, `keep` 16, no
retained root, an empty snapshot table. In `active`, `size` and `used` are 65,536, `depth` is 0, and `root` is the
name of the first block. It counts one inode and 0 bytes, since an empty directory has a `used` of 0. V6 of §13
shows it.

**Record 1** is an empty directory: mode 0755, the owner of `--uid` and `--gid`, `nlink` 2, `change`
1, its own parent, and a random generation. `atime`, `mtime`, `ctime` and `btime` come from one
reading of the clock, after step 6. The `time` of the first `fsinfo` is the same reading.

**How step 2 judges the bucket.** It makes these requests in this order, and stops at the first that decides:

1. `Get` of `strata-config`, at most 1,024 bytes. One that is damaged, of another format, or does not agree is named only
   after requests 2 and 3, and then no other request follows.
2. `Head` of `root`.
3. `Head` of `fsinfo`.
4. `List` of the whole bucket, at most 18 keys.
5. A fetch of each listed block that can be a start block (below), in the order of the listing. There are at most 16.

Without `strata-config`, two more kinds of request can follow the listing. No fetch comes before them:

- **If the listing has 18 keys or more and none is a block**, foreign keys can hide the blocks. So strata lists `b/` and then `m/`,
  with at most 1 key each, as §7 does. It stops at the first that gives a key.
- **Before strata says that `strata-config` is missing from a bucket that holds data**, it asks for it once more with `Head`.

So a bucket without `strata-config` costs at most 7 requests, and every other one at most 20, whatever its size. The first row
that fits decides:

| The bucket holds | Without `--resume` | With `--resume` |
|---|---|---|
| nothing, or the directory does not exist | creates | refused, with text 8 |
| `root` | refused: format 2 (§7) | the same |
| `fsinfo`, and `strata-config` in any state | refused, with text 6 | refused, with text 7 |
| `fsinfo` or a block, and no `strata-config` | refused: data without `strata-config` (§7), or text 11 | the same |
| only foreign objects | refused, and one is named (§7) | the same |
| `strata-config` that is damaged, of another format, or does not agree | refused, with the text of §7. With `--generate-key`, a sound one gets text 5 if it is encrypted, and text 10 if it is plain | refused, with the text of §7 |
| `strata-config` that agrees, alone | refused, with text 1 | finishes the creation |
| `strata-config` that agrees, and only *start blocks*, at most 16 | refused, with text 2 | finishes the creation |
| `strata-config` that agrees, and more than 16 blocks that can be start blocks, of which the first 16 are | refused, with text 3 | the same |
| anything else, beside a `strata-config` that agrees | refused, and one key is named. For a block, with text 4. For a foreign object, with the text of §7 | the same |

A key under `chunks/` or `snapshots/` is a *key of format 2*. It counts as a foreign object in this table. From part K9d of ADR 0069 on, two things
differ:

- **Which key is named.** Where strata refuses because of a foreign object, it names the first key of format 2 in the listing. Only without one, it names
  the foreign key that it found. No request is added, and the point at which strata refuses does not move.
- **The text** for such a key (§7).

*Agrees* is ADR 0062 §9's. With `--generate-key` there is no key yet, so no `strata-config` agrees. A
`--chunk-size` or `--compression` that is given and differs from `strata-config` is refused with
`--resume`. That comes last, only where `--resume` would otherwise finish the creation. `--chunk-size` is judged first, with
text 9, and then `--compression`, with text 23.

**What the listing decides.** A listed `root` or `fsinfo` comes first, and so does a listed `strata-config` that request 1
did not find. strata has just asked for it, and it was not there. That is text 11, since every other text would say that
the object is missing. After that:

- **Without `strata-config`**, a block outweighs a foreign object, as in §7. If the listing is empty, nothing is there.
- **With one that agrees**, strata takes the keys in the order of the listing. It stops at the first that makes it refuse,
  and names that key, as ADR 0039, Assumption 6 has it. So the start blocks before a foreign key are fetched first:

| The key | What follows |
|---|---|
| `strata-config` | The next key |
| Begins with `b/`, or with `m/` and does not go on with exactly 64 lowercase hexadecimal digits, or goes on with 64 zeros, which name no block (ADR 0062 §3) | Text 4, without a fetch |
| `m/` and 64 such digits, after 16 start blocks | Text 3, without a fetch |
| `m/` and 64 such digits | A fetch. A start block: the next key. Damaged, newer, or another block: text 4. Not there any more: text 11. Another error: the text of §7 for a failed read, where *K* is the key |
| Any other | The text of §7 for `strata-config` and a foreign object, or for a key of format 2 if the listing has one anywhere |

If no key makes strata refuse, but `strata-config` is not in the listing, that is text 11 with `strata-config` as *KEY*. It comes
before texts 1, 2, 9 and 23, and before strata accepts the bucket. Else `--resume` would store `fsinfo` in a bucket without
`strata-config`.

**A failed request ends the judgement**, with the text of §7 and no guess. So does an ended context, which strata also looks
at after each fetch. A listing that gives "not found" is a bucket that does not exist, and no empty one.

The texts, where *B* is the name of the store. *C* is `a strata-config that was made with this key`, or
with `--no-encryption`, `a strata-config of a filesystem that is not encrypted`:

| # | Text |
|---|---|
| 1 | `B holds C, and no other object; if a creation was interrupted here, finish it with "strata create --resume", or delete strata-config with a tool of the store and start again; if none was, strata-config was copied from another filesystem` |
| 2 | `B holds C, and blocks of an interrupted creation, but no fsinfo; if a creation was interrupted here, finish it with "strata create --resume"; if none was, these objects were copied from another filesystem` |
| 3 | `B holds the blocks of more than 16 interrupted creations; use another bucket` |
| 4 | `B holds strata-config and the block "KEY", which no interrupted creation leaves, but no fsinfo; it may be a filesystem that lost its fsinfo, so strata create does not write to it` |
| 5 | `B already holds a strata-config, so no key file was made; if a creation was interrupted here, finish it with "strata create --resume" and its key file, without --generate-key; if none was, strata-config was copied from another filesystem` |
| 6 | `B already holds a strata filesystem, so nothing was created; mount it to use it` |
| 7 | `B holds strata-config and fsinfo, so its creation finished; mount it` |
| 8 | `B holds nothing, so there is no creation to resume; leave out --resume to make a filesystem` |
| 9 | `B: strata-config has a chunk size of N KiB, and --chunk-size asks for M KiB; leave out --chunk-size to finish this creation` |
| 10 | `B already holds the strata-config of a filesystem that is not encrypted, so no key file was made` |
| 11 | `B: one request found "KEY", and another did not; if something else is writing to the bucket, run the command again when it has ended; if not, look at that object` |
| 23 | `B: strata-config has compression W, and --compression asks for V; leave out --compression to finish this creation` |

In text 23, *W* and *V* are `none` or `deflate`, as `seal.Compression` prints them. Its number follows those of the texts of a
creation that stops, below.

Text 1 keeps the owner's rule R2 and both ways on of ADR 0062 §9. Text 2 does not advise a deletion,
since the bucket holds more than one object. Text 11 does not say that the bucket changed. A directory lists a symbolic link
that leads nowhere, and a read does not find it, so that text can come at every run. None of these errors matches an error
that a package of strata exports.

**A start block** is what step 7 stores: a block under `m/` that opens as an inode-file block, whose
record 1 is a sound, empty directory with `change` 1, and whose other 255 records are zero. Each
interrupted creation leaves at most one. They differ, since each has its own generation.

- **Why the blocks are read.** A filesystem that lost its `fsinfo` also holds `strata-config` and
  blocks. To create over it would hide its data for good. In a filesystem that somebody used, at
  least one block is no start block: a file, a directory or a change of the root directory makes
  one, and v0.3 deletes none. Such a bucket is refused.
- **Why 16.** It bounds the work. More than 16 interrupted creations are not an accident. But a used
  filesystem that holds only directories, symbolic links and empty files, and that lost its `fsinfo`,
  also has more than 16 blocks under `m/`. So strata reads the first 16 before it words the refusal. If
  one is no start block, text 4 applies. No text says to empty the bucket.
- **The blocks stay.** The new root does not use them. They are at most 64 KiB each, and v0.4 removes them.
- **In a plain filesystem that compresses, the block is stored compressed** (ADR 0073 §8). strata compares the plaintext, so
  a start block that another build compressed differently is still one. The fetch is limited to the `MaxBody` of the kind,
  which counts the version byte and the tag.
- **A block with a block version that strata does not know** gets text 4, as every newer block does. No creation of v0.3 leaves one.

**This closes #196.** A creation can be cut at any step, and there is a way on:

| Cut | What is there | The way on |
|---|---|---|
| in 4 | A key file of the wrong length, an empty bucket | Delete that file, and run the same command again |
| after 4 or 5 | A key file, an empty bucket | The same command without `--generate-key` |
| after 6 or 7 | `strata-config`, and perhaps a start block | `strata create --resume` |
| after 8 | A whole filesystem | Mount it |

**Two creations at once.** This holds for a store whose conditional write is atomic. In a local
directory it is atomic only within one process (ADR 0013, Assumption 5). So two creations in one local
directory must not run at once, and `strata create --help` says so. On an S3 store, only one can write
`strata-config`. The other reads it back, finds other bytes, and is refused. Two runs with `--resume`
can both reach step 8. Only one writes `fsinfo`. The other reads an `fsinfo` of another writer, and says
that the filesystem was created.

**How step 6 ends.** It sends one conditional write. Whatever the reply is, one read of `strata-config` decides, by its
bytes:

| The read gives | What follows |
|---|---|
| The bytes of this run | Step 7 |
| Other bytes, or an object that is too long | Text 12 |
| No object, after a 501 | Text 16. With `--allow-unconditional-root`, the `Put` below |
| No object, after any other reply | Text 13 |
| An error, so it decides nothing | Text 14 |

**Step 7** stores the block through the block layer, which is the only code that stores one (ADR 0063 §8). If that fails, or
the block cannot be made, creation stops with text 17.

**How step 8 ends.** If `First`, `Encode` or `SealFsinfo` gives an error, creation stops with text 19, and no request is sent.
A reply with an ETag ends the step, and no read follows. After every other reply, one read of `fsinfo` decides, by the table
of §8 with no base:

| The verdict | What follows |
|---|---|
| `Ours` | The filesystem is created |
| `Theirs`, also for a higher level | Text 18 |
| `Unchanged`, so there is no object, after a 501 | Text 22. With `--allow-unconditional-root`, the `Put` below |
| `Unchanged`, after any other reply | Text 19 |
| None | Text 20 |

**With `--allow-unconditional-root`**, each of the two writes is conditional first. Only after a 501, and a read that finds
nothing, strata writes the same bytes with `Put`, and reads again. The operator promises that nobody else writes the bucket
(ADR 0021). The second read decides:

| The second read gives | The `Put` gave no error | It gave one |
|---|---|---|
| The object of this run | goes on | goes on |
| Another object | Text 12 or 18 | Text 15 or 21 |
| No object, or an error | Text 15 or 21 | Text 15 or 21 |

- **Why texts 15 and 21 name another bucket.** Nothing makes a `Put` fail because an object is there. So one that got no reply
  can land at any later time, and replace what a later run made. Run 1 sends its `strata-config`, and finds none. Run 2 makes
  a whole filesystem with another one. Then the write of run 1 lands. Nothing opens until somebody puts the right
  `strata-config` back.
- **The risk that stays.** strata cannot see that a second run follows such a stop. The S3 client also sends a `Put` again
  after a lost reply, so an earlier try can land although a later one was confirmed. For `strata-config` that changes nothing,
  since the bytes are the same, unless somebody put another one there. A saved copy of `strata-config` repairs the case above. §8
  says what a late `fsinfo` does. The help of the flag names both risks.

**The context is looked at before each write**, that of the flag included. If it has ended, nothing is sent, and creation stops
with the "not stored" text of that step: 13, 17 or 19. If it ends in a write, the read is sent all the same, and fails.

**The texts of a creation that stops.** *E* is the errors of this step, with `: ` before each. It is empty if there was none.
They stand in the order in which they came:

1. The error of the conditional write.
2. The error of the `Put`.
3. The error of the ended context that stopped a write.
4. The error of the last read, only if that read decided nothing. It keeps its text of §7, with its own `B: `.

In step 7, *E* is the error of the block layer, or the one that kept the block from being made. If `First`, `Encode` or
`SealFsinfo` fails in step 8, *E* is that error. A read that finds no object adds nothing. Neither does one that finds
another object: other bytes, a `strata-config` that is too long, another writer, or a level above 1.

| # | Text | It matches |
|---|---|---|
| 12 | `B: another run of strata create has written strata-config, so this run stopped and wrote nothing; if no other run is active, finish that creation with "strata create --resume", and for an encrypted filesystem with the key file of that run`. If this run sent a `Put`, ` and wrote nothing` is left out | `ErrConfigTaken` |
| 13 | `B: strata-config was not stored; run the command again`*E* | `ErrNotStored` |
| 14 | `B: it is not known whether strata-config was stored; run "strata create --resume", and if that finds nothing, run this command again`*E* | `ErrInDoubt`, `ErrConfigStored` |
| 15 | `B: it is not known whether strata-config was stored, and that write can still replace a later strata-config; make the filesystem in another, empty bucket`*E* | `ErrInDoubt` |
| 16 | `B: the store does not support conditional writes, so nothing was written; see "strata --check" and --allow-unconditional-root` | `ErrNotStored`, `store.ErrUnsupported` |
| 17 | `B: the first block was not stored; run "strata create --resume" to finish the creation`*E* | `ErrNotStored`, `ErrConfigStored` |
| 18 | `B: the filesystem was created, by this run or by another; mount it, and keep a copy of strata-config, and of the key file if the filesystem is encrypted` | `ErrConfigStored` |
| 19 | `B: fsinfo was not stored; run "strata create --resume" to finish the creation`*E* | `ErrNotStored`, `ErrConfigStored` |
| 20 | `B: it is not known whether fsinfo was stored; run "strata create --resume", which finishes the creation or says to mount the filesystem`*E* | `ErrInDoubt`, `ErrConfigStored` |
| 21 | `B: it is not known whether fsinfo was stored, and that write can still replace a later fsinfo; make the filesystem in another, empty bucket`*E* | `ErrInDoubt` |
| 22 | `B: the store does not support conditional writes, so fsinfo was not stored; to finish the creation, run "strata create --resume --allow-unconditional-root"` | `ErrNotStored`, `ErrConfigStored`, `store.ErrUnsupported` |

- **Each also matches the errors in its *E***.
- **Texts 12, 16, 18 and 22 have no *E*.** They match exactly what the table lists, and not the error that the store gave.
  Texts 16 and 22 wrap `store.ErrUnsupported` itself.
- **Text 18 names no other run as a fact.** After a lost reply, a mount can store a point before the read. Its `fsinfo` has
  another writer, although this run made the filesystem.
- **After text 13 a conditional write can still land.** The next run then finds a `strata-config` that agrees, or its own
  write is refused. Neither replaces anything.
- **A `strata-config` that cannot be made**, for example for a wrong `max-chunk` or an invalid `Compression`, gives `B: ` and the error of `NewPlainConfig`
  or `NewKeyedConfig`, before any write. An error of `UnlockPlain` or `UnlockKeyed` has the text of §7. A new
  `strata-config` is unlocked before the first write, so such an error leaves the bucket as it was.

**A key file is never called useless, and strata never deletes one that was written whole.** Run 1 makes the key file and
`strata-config`. Run 2 then uses both with `--resume`, and finishes first. Run 1 gets text 18, and its key file is the only
key of the filesystem. So once a run has made its key file, `strata create` adds this to every error that follows, also to one
of step 5, and to a refusal of the judgement after step 5 (§12):

- always: `the key file "PATH" stays; keep it, since it can be the key of a filesystem in this bucket`;
- if the error matches `ErrConfigStored`: `; to finish a creation here, use it with --resume and without --generate-key`;
- if it matches `ErrConfigTaken`: nothing more;
- if it matches neither: `; for another try, use it without --generate-key`.

**`ErrConfigStored`** says that `--resume` with the key file of this run is a way on. The run took the `strata-config` that was
there, or the read of step 6 showed its own, or that read decided nothing after a conditional write. Four texts do not match it,
although a `strata-config` is in the bucket or can still get there:

- Text 12, since the `strata-config` that is there is not of this run. It matches `ErrConfigTaken`.
- Text 13, since the read found nothing that `--resume` could finish. If the write lands late, the next run names `--resume`.
- Text 15, since `--resume` can find nothing, and would then advise to make a new filesystem in this bucket.
- Text 21, since `--resume` can finish the creation, and the late `Put` can then replace the `fsinfo` of a filesystem that is
  in use (§8).

Text 16 does not match it either. There the store refused the write, and the read found nothing.

After texts 15 and 21 the way on is another bucket. The key file can be used there too, since `id` keeps two filesystems with
one key apart (ADR 0062 §2). One key file for each filesystem is still the advice of that section.

**`ErrConfigTaken`** is only for text 12. Two runs with `--generate-key` can each have a key file. The one that stops does not
check which key made the `strata-config` that is there. Text 12 names the key file of the other run, so no other advice follows.

**What it prints** on standard output, in the style of `strata info`:

```text
created bucket="s3://b" format=3 id=<64 hex characters>
encryption=aes-256-gcm max-chunk=1048576 compression=none root-uid=501 root-gid=20
key-file="/path/key"
Keep a copy of the key file and of strata-config. Without both, nobody can read the data.
```

For a plain filesystem the third line is missing, and the last is `Keep a copy of strata-config.
Without it, strata does not open the filesystem.` The status is 0 if the filesystem was created, 1
if it was refused or failed, and 2 for an error of the command line.

*bucket* and *key-file* are the values as they were given, quoted by `strconv.QuoteToASCII`. The other values come from the
`seal.Config` that `Run` returned, and from the owner that the run used.

**The errors of the command line**, with status 2. The first that fits is reported, in this order. *N* is the number as given:

| # | Case | Text |
|---|---|---|
| 1 | `parseFlags` refuses an argument | That of ADR 0049 §3 |
| 2 | No `--bucket`, or one that is refused | `--bucket is required`, or the text of ADR 0036 §1 or of #189 below |
| 3 | Neither `--key-file` nor `--no-encryption` | `give --key-file PATH to make an encrypted filesystem, or --no-encryption to make one that is not encrypted` |
| 4 | Both | `--key-file and --no-encryption cannot be given together` |
| 5 | `--generate-key` without `--key-file` | `--generate-key needs --key-file, which says where to make the key file` |
| 6 | `--generate-key` with `--resume` | `--generate-key cannot be given with --resume: a creation that is resumed has its key file already` |
| 7 | Another word after `--compression` | As above |
| 8 | `--chunk-size` below 0, or above the largest | `--chunk-size N is out of range: for a plain filesystem it cannot be negative or more than 16384 KiB`, or `--chunk-size N is out of range: for an encrypted filesystem it cannot be negative or more than 32768 KiB` |
| 9 | `--chunk-size` 1 to 3 | `--chunk-size N is too small: give at least 4 KiB, or 0 for the default` |
| 10 | `--uid`, and then `--gid` | Those of ADR 0010 |
| 11 | A `--key-file` that ends in a separator. *PATH* is quoted by `strconv.QuoteToASCII` | `--key-file PATH names a directory; give the path of a file` |
| 12 | A `--bucket` that leads to two directories. *V* is the value as given, quoted in the same way | `--bucket V has a ".." that can lead to two different directories; give the path of the directory without ".."` |
| 13 | A key file inside the bucket | As above |

`--generate-key` without `--key-file` and without `--no-encryption` is case 3. A flag that is on or off and is given as
`=false` counts as not given. After the text comes the line `Run "strata create --help" to list the flags.`

**The refusals of ADR 0076 come after case 2 and before case 3:** a flag for the store with a local directory, and an `--endpoint`
that strata does not take. There `--path-style=false` counts as given (ADR 0076 §1).

**A `--chunk-size` or a `--compression` that is not given is 0 in `CreateOptions`.** So `--resume` compares only what the operator
gave. `--chunk-size 0` asks for no comparison either.

**What the command says beside the texts of `internal/volume`**, with status 1. *B* is the name of the store, and for a directory that
does not exist, `local:` and its path. *PATH* is the value as given, quoted by `strconv.QuoteToASCII`. *R* is the text of the error:

| # | When | Text |
|---|---|---|
| 24 | The context has ended after step 3 | `B: the creation was interrupted, and nothing was written; run the command again: R` |
| 25 | Step 5 fails | `B: the directory could not be made: R` |
| 26 | Step 9 fails, so the filesystem exists | `B: the filesystem was created, but the result could not be printed; mount it, and keep a copy of strata-config, and of the key file if the filesystem is encrypted: R` |
| 27 | Step 3 fails, so nobody can have read the warning | `the warning about compression could not be printed, so nothing was created: R` |
| 28 | strata cannot look at a directory of the check of case 13 | `strata cannot tell whether --key-file PATH is inside the directory of the bucket, so nothing was created: R` |

- **An error when the bucket is opened** is `bucket: ` and its text, as for `strata info`. A missing credential is one.
- **`--resume` with a directory that does not exist** is text 8, and no directory is made.
- **The texts of the key file** are in ADR 0062 §8.
- **What is said of a key file that this run made** follows the text of the error and `; `. After text 26 it is only the part that
  is always there.
- **A directory that step 5 made stays**, whatever follows.

**An interrupt.** `SIGINT` and `SIGTERM` end the context of the run, and do nothing else. strata looks at the context once more after
step 3, and then says text 24. Steps 4 and 5 are short and are not interrupted. So an interrupt never leaves half a key file. If the
context ends in step 4 or 5, the next step refuses to write and says text 13, with what is said of the key file. A process that is
killed can leave any row of the table of cuts above. The status is 1.

**A pipe that nobody reads.** Go ends a program that writes to a broken pipe on descriptor 1 or 2, unless the program has asked for
`SIGPIPE` (*Sources*). With `strata create … | head -c 0`, the operator would then see neither text 26 nor what is said of the key
file. So the run takes `SIGPIPE` from the first log line to its end. The signal does not end the context. The write fails, and the
run goes on as for any other failed write:

- **Standard output is broken:** text 26, on standard error, with status 1.
- **Standard error is broken:** a log line or an error is lost, and the status says how the run ended. If the warning is due, it
  cannot be printed. So nothing is created, and the status is 1.
- **Both are broken**, and no warning is due: the filesystem is created, and the status is 1. No text can say so. The same command
  run again refuses with text 6, which says that the filesystem is there.
- **A descriptor that is closed**, as with `>&-`, gives no error at all: Go opens `/dev/null` in its place (*Sources*).

The help and an error of `parseFlags` come before, and behave as in every other command.

**The log.** The first line on standard error is the record `starting` of ADR 0035 §4, also for a refusal of cases 2 to 13. After
it the command logs only what ADR 0059 §3 and a failed `Destroy` give (ADR 0062 §10). The error is one line of ASCII, after `strata: `
(ADR 0051 §6).

**The help**, up to the list of the flags:

```text
strata create - make a filesystem in an empty bucket

It writes to the bucket, and refuses one that already holds something.

Usage:
  strata create --bucket BUCKET --key-file PATH [--generate-key] [flags]
  strata create --bucket BUCKET --no-encryption [flags]
  strata create --bucket BUCKET --resume --key-file PATH [flags]
  strata create --bucket BUCKET --resume --no-encryption [flags]

The key file holds the key of an encrypted filesystem. If you lose it, you lose
the data: nothing in the bucket helps, and nobody can help. Keep a copy of the
key file, and a copy of the object strata-config.

If a creation was interrupted, --resume finishes it. Give the same --key-file or
--no-encryption, and the same --uid and --gid.

Do not run two creations in one local directory at once.

Exit status:
  0  the filesystem was created
  1  the bucket was refused, or the creation failed
  2  the command line is wrong

With --key-file and --compression deflate:

```

The three paragraphs of the warning of ADR 0073 §6 follow, exactly as they are there, then an empty line, and then the list of the
flags as for every command (ADR 0049 §5). The descriptions of the flags that the other commands do not have:

| Flag | Description |
|---|---|
| `allow-unconditional-root` | `if the store answers a conditional write with HTTP 501, write strata-config and fsinfo without a condition; nothing else may then write to the bucket. A write that got no reply can still land later, and can replace a later strata-config or fsinfo. A saved copy of strata-config repairs the first` |
| `chunk-size` | ``chunk size in `KiB`, at most 16384 for a plain filesystem and 32768 for an encrypted one; 0 means the default`` |
| `compression` | `` `METHOD` to compress the data with: none or deflate. The default is deflate for a plain filesystem and none for an encrypted one, for which the text above says what deflate gives away `` |
| `generate-key` | `make the key file first; there must be nothing at its path` |
| `gid` | ``owner `GID` of the root directory (-1: the group strata runs as)`` |
| `key-file` | ``encrypt the filesystem with the key in the file at `PATH`, which holds exactly 32 random bytes`` |
| `no-encryption` | `make a filesystem that is not encrypted` |
| `resume` | `finish a creation that was interrupted` |
| `uid` | ``owner `UID` of the root directory (-1: the user strata runs as)`` |

**Until part K9 of ADR 0070 no command line reaches `create`.** `strata create`, `strata admin create` and `strata help` give status 2 and the texts of ADR
0070 §1 and §13 for an unknown command. No help names `create`. The code is there, and only its tests call it (§12).

**`--bucket` refuses a wrong scheme** (#189), for every command. Today `S3://b`, `s3:/b` and `gs://b`
are taken as paths of a directory, and a mistyped creation would make a filesystem on the local
disk. A value that begins with a letter, then letters, digits, `+`, `-` or `.`, then `:/`, is
refused, unless it begins with exactly `s3://` or `file://`. It is an error of the command line:

```text
--bucket "S3://b" begins like a URL, and strata knows only s3:// and file://; for a directory with such a name, give ./S3://b
```

**What v0.3 does about compression** (ADR 0073 §19). Every new filesystem has `compression none`, plain or encrypted. All texts here are pinned:

- **`--compression none`** is the same as no flag.
- **`--compression deflate`** is an error of the command line in place 7 of the table above, also with `--resume`:

  ```text
  --compression deflate is not possible: this release of strata does not compress; leave out --compression, or give none
  ```

- **Another word** stands in the same place. *V* is quoted by `strconv.QuoteToASCII`:

  ```text
  --compression "V" is not known; give none
  ```

- **`--resume` with a `strata-config` that says `deflate`** is refused, whether `--compression none` is given or not. This text has the place of text 23. It
  comes last, after text 9, only where `--resume` would otherwise finish the creation, and matches no exported error:

  | # | Text |
  |---|---|
  | 29 | `B: strata-config has compression deflate, and this release of strata does not compress; finish this creation with the release that began it` |

- **Texts 23 and 27 are not in the code**, and neither is step 3. No creation has a warning. So step 4 follows step 2, and the look at the context before
  step 4, with text 24, stays.
- **The help** ends its first part with the line of exit status 2. The part `With --key-file and --compression deflate:` and the three paragraphs of the
  warning are not in it. The flag has this description:

  ```text
  `METHOD` to compress the data with; this release has only none, which is the default
  ```

- **The result** still prints `compression=none`.

### 7. Mount and load

**A mount creates nothing.** A writable mount no longer makes a filesystem or a directory. A missing
local directory is refused.

**The order**, for a mount and for every command that reads the filesystem. It is ADR 0062 §9's, with
step 6 in detail:

1. Judge the flags, and read the key file.
2. Read `strata-config`, at most 1,024 bytes. If it is missing, find out what is there, and refuse.
3. Judge it and the key.
4. Look for `root`. If it is there, refuse.
5. Read `fsinfo` and its ETag from one response (ADR 0020), at most 65,536 bytes.
6. Open the envelope: length, magic, format, configuration object, tag or digest.
7. Judge the level (§1). For a writable mount, refuse one that is not known. Look at nothing after it.
8. Judge the rest of the payload (§4), and then the version of the active root (§3). For a writable mount, refuse a
   reservation. For a read-only mount, log the warning of §1 for a level that is not known, and that of §9 for a reservation.
9. Read record 1. It must be a sound directory.

`cmd/strata` destroys the key as soon as `Open`, which takes steps 2 to 8, returns, also with an error
(§12).

Nothing is written before the first point. An `fsinfo` without an ETag is refused, also for a
read-only mount (ADR 0020 §2). That is judged in step 5, before step 6.

**The requests.** An `Open` that succeeds makes three, in this order: `Get` of `strata-config`, `Head` of `root`, and
`GetWithETag` of `fsinfo`. Each request gets the context of the call. The two reads get their limit by
`store.WithMaxBytes`, which every backend obeys. A longer object is damage, as if the bytes had come.

**Finding out what is there** (ADR 0062 §9) stops at the first request that decides:

| | If `strata-config` is missing | If `fsinfo` is missing |
|---|---|---|
| 1 | `Head` of `root`: format 2 | Step 4 looked for `root` |
| 2 | `Head` of `fsinfo`: data without `strata-config` | |
| 3 | `List` of `b/`, at most 1 key: the same | The same `List`: `strata-config` and a block |
| 4 | `List` of `m/`, at most 1 key: the same | The same `List`: `strata-config` and a block |
| 5 | `List` of the whole bucket, at most 2 keys, and from part K9d of ADR 0069 on at most 18: the first foreign object is named. Without one, nothing is there | The same `List`. Without a foreign object, `strata-config` is alone |

**From part K9d on, a key of format 2 outweighs every other foreign key** in row 5: the first key in the listing that begins with `chunks/` or
`snapshots/` is named, and only without one the first foreign key. The limit of 18 is the one that a creation has (§6). A listing of 18 keys is one
request, as one of 2 is. Behind 18 or more other keys, a key of format 2 stays hidden.

**An object is missing only if its `Get`, `Head` or `GetWithETag` gives an error that matches `store.ErrNotFound`.** Every
other error of these three ends `Open`, also an ended context. So does every error of a `List`, also one that matches
`store.ErrNotFound`. `Open` starts no other request then, and does not guess what is there.

- **Why a `List` differs.** The S3 client gives `store.ErrNotFound` for every 404, so also for a bucket that does not exist.
  In such a bucket each object looks missing, and only the `List` shows that something else is wrong. A mistyped name must
  not lead to the advice to create a filesystem.

**What each refusal says.** *B* is the name of the store, and for a `store.ReadOnly` that of the store in it. *KEY* is
quoted by `strconv.QuoteToASCII`, here and in §6. Each is one line of ASCII, but for the text of an error of the store. No
refusal writes anything.

- **Of a key longer than 1,024 bytes, only the first 1,024 bytes are quoted**, and `...` follows the closing quote. These are
  bytes of the key itself, before quoting. The quoted text can be longer, since `\xff` stands for one byte. The owner decided
  the cut on 2026-12-25 (O5). For the commands of format 3 it replaces one point of ADR 0039, Assumption 6: that a key is not
  truncated. S3 permits no longer key, so only a hostile server or a local directory has one. ADR 0039 did not cut a key, for
  that same limit. But nothing makes a server obey it, and a long key could flood the log. (*Source:*
  <https://docs.aws.amazon.com/AmazonS3/latest/userguide/object-keys.html>, read on 2026-12-25: "a maximum length of 1,024
  bytes".)

The refusals:

| Case | Text | The error matches |
|---|---|---|
| Nothing is there | `B holds no filesystem; make one with "strata create"` | none |
| `root` is there | `B holds a strata filesystem of bucket format 2, and this release reads format 3; make a new filesystem in another, empty bucket with "strata create", and copy the files into it as the README says` | none |
| Data without `strata-config` | `B holds strata data but no strata-config; restore strata-config from your copy` | `volume.ErrLost` if `fsinfo` is there, or if the object that the listing gave has the key of a block, else none (ADR 0070 §3) |
| Only foreign objects | `B holds no strata filesystem, but it holds "KEY", which strata did not write` | none |
| `strata-config` is damaged or too long | `B: strata-config is damaged; restore it from your copy` | `seal.ErrConfigDamaged` |
| No key, a needless key or a wrong key | `B: ` and the text of `policy.OpenFilesystem` | that error |
| Another error of `UnlockKeyed` or `UnlockPlain` | `B: ` and its text | that error |
| `strata-config` alone | `B holds strata-config and nothing else; if its creation was interrupted, "strata create --resume" finishes it; if not, strata-config was copied from another filesystem` | none |
| `strata-config` and a block | `B holds strata-config and blocks but no fsinfo; if its creation was interrupted, "strata create --resume" finishes it; if not, fsinfo was lost` | `volume.ErrLost` if the object that the listing gave has the key of a chunk, else none (ADR 0070 §3) |
| `strata-config` and a foreign object | `B holds strata-config but no fsinfo, and it holds "KEY", which strata did not write` | none |
| In both rows with a foreign object, if the listing has a key of format 2, from part K9d of ADR 0069 on. *KEY* is the first such key | `B holds "KEY", a key that strata used in bucket format 2, but no root; do not empty this bucket: it can be a filesystem that lost its object root; restore root from a backup or an older version` | none |
| `strata-config` or `fsinfo` of another format | `B: strata-config: ` or `B: fsinfo: `, and the text of `UnknownFormatError` | `*seal.UnknownFormatError` |
| `fsinfo` is damaged or of another filesystem | `B: ` and the error of `OpenFsinfo` or of the payload | that error: `seal.ErrCorrupt`, `fsinfo.ErrDamaged`, or for a newer record at a known level `*inode.VersionError` |
| `fsinfo` is too long | `B: fsinfo is too long: the stored bytes are damaged or altered` | `seal.ErrCorrupt` |
| A higher level, for a writable mount | `B: ` and the text of `LevelError` (§1) | `*fsinfo.LevelError` |
| The active root is newer | `B: ` and the text of the `*VersionError` (§3) | `*inode.VersionError` |
| A reservation, for a writable mount | `B: ` and the text of `ReservedError` (below) | `*fsinfo.ReservedError` |
| No ETag | `B returned no ETag for fsinfo, so strata cannot tell one version of it from another` | none |
| A read of *K*, which is `strata-config`, `root` or `fsinfo`, fails | `B: K cannot be read: ` and the error | the error of the store, or of the context |
| A listing fails with an error that matches `store.ErrNotFound` | `B: the store answers "not found" to a listing; make sure that the bucket exists, and that its name and --endpoint are right` | `store.ErrNotFound` |
| A listing fails with another error | `B: the objects cannot be listed: ` and the error | the error of the store, or of the context |
| Record 1, also if it is newer | `B: the root directory cannot be read: ` and the reason | the reason (§12) |

- **`none`** means no error value or type that a package of strata exports. The caller has only the text, and needs no more.
- **An `Open` that fails logs nothing**, and returns a nil `*Volume`. One that succeeds logs the warning of §1 if it is
  due, the line of §5 if the reference to the snapshot table is not zero, and the warning of §9 if there is a reservation.

**The refusal of a reservation** has this text after `B: `, with example values:

```text
the filesystem is reserved by the write cache of "host/1" since 2026-12-25T10:00:00Z, and its last upload was at 2026-12-25T11:00:00Z; this release of strata cannot write to it; unmount it there, or mount it here with --read-only; if that machine is gone for good, a release of strata with the write cache can remove the reservation
```

- **Its values** are the `label`, the `since` and the `time` of the `fsinfo` that was read. The label is quoted by
  `strconv.QuoteToASCII`. The times are in UTC, in the form of `time.RFC3339`, so fractions of a second are cut.
- **Only `Open` refuses.** It writes nothing. The settling read and the idle read of a mount that runs accept such an `fsinfo`, and
  give it to `Judge` (§8). If they refused it, the read would decide nothing, and the mount would stay in doubt for good.
- **No other code of v0.3 needs the refusal.** `strata create` refuses every bucket that has an `fsinfo` (§6). A later command that
  writes `fsinfo` refuses a reservation too (ADR 0074 §4).
- **v0.3 cannot remove a reservation**, and the end of the text says so. The release that brings the write cache has the command for
  that (ADR 0074 §3).

The table of ADR 0061 §5 stays true, with one limit. An `fsinfo` of version 3 is mounted or read only
if it passes steps 6 to 9. `strata create` uses these rows of the texts, where §6 says so: `root`, data without
`strata-config`, only foreign objects, the four rows of a `strata-config` or a key that is refused, `strata-config` and a
foreign object, a key of format 2 in place of a foreign one, a read that fails, and the two of a listing. So a bucket that does not exist is no empty bucket for it.

**The filesystem id for clients**, `Attr.FSID`, is the first 8 bytes of SHA-256 over `strata/3/fsid`
and the 32 bytes of `id`, as a big-endian number. 0 becomes 1. A replica that is promoted keeps it.

### 8. The swap

**An attempt** takes the base and makes the next `fsinfo` from it:

- `epoch` is one above the highest that this mount has used or read. So no mount uses one twice, and
  gaps are normal. The base was read or written, so its epoch always counts. After 2^63 − 1 there is no
  epoch, and no attempt is made. A correct mount does not get there: one point each nanosecond takes 292
  years (derived).
- `attempt` and `time` are new. `writer` and `label` are the mount's.
- `active` is the new root. The root of the base becomes the first retained one, and those beyond
  `keep` leave.
- `change` is the higher of the mount's counter and the base's.
- `level`, `window`, `keep` and `snapshots` are copied.
- There is no reservation. If the base has one, `Next` gives `ErrInvalid`, and no attempt is made. A writable mount of v0.3
  has no such base, since `Open` refuses it (§7) and a later one is `Theirs` (below).

It is written with `PutIfMatch` and the ETag of the base. Every block is stored before that (ADR
0068 §4). A reply with an ETag means that the attempt is stored, and it becomes the base.

**Every other reply leaves the mount in doubt**, a 412 included. One read of `fsinfo` with its ETag
settles it, as ADR 0022 decided for format 2. The first row that fits decides:

| What the read gives | Verdict | What the mount does |
|---|---|---|
| No object, and the mount has a base | `Theirs` | It diverges |
| No object, and there is no base, which is a creation | `Unchanged` | The write was not stored when the read ran. The creation fails, and names `strata create --resume` |
| An error, no ETag, another format, bytes that do not open, or a level of 0 | none | Stays in doubt |
| A level that this release does not know | `Theirs` | It diverges, and logs both levels. This mount never writes such a level |
| A rest of the payload that does not decode | none | Stays in doubt |
| `writer` and `attempt` of this attempt | `Ours` | The point is stored. This is the base, with the read's ETag |
| `writer` and `attempt` of the base | `Unchanged` | Takes the ETag. The point was not stored |
| An `epoch` below the base's | `Older` | Stays in doubt, and logs both epochs at `Error` |
| This mount's `writer`, and an `epoch` above the base's | `Earlier` | Takes it as the base. The point was not stored |
| Anything else | `Theirs` | It diverges, and logs the writer's label and epoch |

- **The read runs at once**, and again before the next attempt and at each `Refresh` (§9) if the mount is still
  in doubt. No attempt is sent in doubt. ADR 0068 §5 says when the mount calls `Settle` besides.
- **`Older` is the owner's rule R4.** Somebody put an old `fsinfo` back, or the store answered with an
  old copy, as geo-replication can. Neither shows a second writer. So the points fail until a read
  shows something else, and no old state is written over.
- **A higher level takes nothing from `Older`.** The level never falls, so an old copy has at most the
  level of the base, which this release knows.
- **A reservation has no verdict of its own.** Another writer made it, so an `fsinfo` that has one is `Theirs` by the last row. If
  its epoch is below the base's, it is `Older`, as every old copy. After `Theirs` the mount diverges. The log says to mount again (§9),
  and that mount is then refused with the text of §7.
- **What happens to changes that are not stored** when a mount diverges. No later point stores them,
  and they are lost when strata ends. No `Commit` that covers one returned nil, so nothing that a client was told is
  durable is lost. The mount refuses new changes, and goes on answering reads. ADR 0068 §9 has the mode and its statuses.
  For a higher level the log says to start a release that knows it, or to mount with `--read-only`.
- **A creation that fails after `Unchanged`** may still have a write under way. If that lands later,
  `strata create --resume` finds `fsinfo` and says to mount it. If `--resume` wrote its own `fsinfo` first, the late write is
  refused, since it is conditional.
- **A creation whose read decides nothing** fails with `ErrInDoubt`, and the status is 1. The error
  says that it is not known whether `fsinfo` was stored. It names `strata create --resume`, which
  finishes the creation or says to mount the filesystem.
- **After the `Put` of the flag** a creation that is not confirmed names another bucket in both cases (§6).

**`Earlier` settles #141 within one mount.** An attempt *a* times out. The read shows the base. Then *a*
lands late. The next attempt *b* gets a 412, and the read shows *a*. ADR 0022 took that for a second
writer. The `writer` is random and drawn for each mount, so now it is known to be this mount's own.

- **It needs no list of attempts.** Only this mount writes its `writer`.
- **Why it is safe to go on.** *a* was made from the same base, and its blocks were stored before it
  was sent. The next attempt is made from the state in memory, which began at that base and holds
  every change that *a* had. So nothing that *a* stored is lost by it.
- **The point *b* is repeated**, on the new base. No call is answered because of *a*.
- **No change that *a* held is missing from the next point**, also if a block that it needs was lost in
  between. The mount holds that block in memory since the call (ADR 0068 §3, §5).

**What stays open of #141:**

- **After a restart.** The new mount has another `writer`. If the old mount's attempt lands before the
  new one loads, that is an ordinary load. If it lands after, the new mount diverges, and a remount
  loads it. Nothing is lost that was answered.
- **On a store without conditional writes.** There, a late write can replace a newer `fsinfo`. The mount
  sees it as `Older`. A mount that starts then takes the older state. This is what
  `--allow-unconditional-root` risks.
- **A late `Put` of `fsinfo` by a creation** is the worst case of that. `--resume` has finished the creation, and a mount has
  stored points. Then the write lands, with epoch 1 and an empty root directory. A mount that runs sees `Older` and stores
  nothing more. A new mount shows an empty filesystem, and its first point follows that one. The blocks stay, since v0.3
  deletes none, but only a copy of the lost `fsinfo` leads to them. So text 21 of §6 does not name `--resume`.

**That flag, in format 3.** Only after a 501, strata reads `fsinfo`. Only after `Unchanged` it writes
the attempt with `Put`, and reads again. The point is stored only if that read gives `Ours`. After
`Earlier` it does not send this attempt. It was made from the old base, so it would replace the earlier
root and leave it out of the retained roots. The point is made again on the new base.

- **The `Put` sends the same bytes**, so the same attempt with the same epoch. The first read ended the doubt, so it is
  sent in `Known`. The mount is in doubt again after it, whatever `Put` answered. The second read decides alone.
- **The attempt is open again from the moment that the `Put` is sent.** So the second read is judged with it. Without it,
  the read of a point that was stored would give `Earlier`, and not `Ours`. It stays open if that read gives `Older` or
  decides nothing.
- **A crash before the `Put` takes effect** leaves the base. A crash after it leaves the attempt, which the next mount
  loads. A lost reply changes nothing, since no reply of `Put` is trusted.
- **Without the flag, a 501 is a reply like any other.** One read follows, since the store can have done what it refused.
  No `Put` is sent.

**What `Swap` does, in its order:**

1. On a read-only `Volume` it returns `ErrInvalid`. After a divergence it returns the error of that divergence. Neither
   sends a request.
2. In doubt, it reads once. If the doubt does not end, it returns the error of the table below. After `Ours`,
   `Unchanged` or `Earlier` it goes on, with the new base.
3. It makes the attempt with `Next`, and seals it. If no epoch is left it returns `ErrNoEpoch`, and for every other refusal
   of `Next` `ErrInvalid`. If the sealer fails, it returns `ErrNotStored` beside that error. No write is sent.
4. If the context has ended, it returns `ErrNotStored` beside the error of the context. No write is sent, no epoch is
   used, and the mount stays `Known`. The same check comes before the `Put` of the flag.
5. It sends the attempt. From here on, its epoch counts as used.

**What the call returns.** *Beside* means that one error matches both, by `errors.Is` or `errors.As`:

| What happened | `Swap` | `Settle` |
|---|---|---|
| The reply has an ETag | nil | |
| The read gives `Ours` | nil | nil |
| `Unchanged` or `Earlier` | `ErrNotStored` | nil |
| `Older` | `ErrInDoubt` beside `ErrOlder` | the same |
| The read decides nothing | `ErrInDoubt` beside the error of the read | the same |
| `Theirs` | `ErrDiverged`, and beside a `*fsinfo.LevelError` for a higher level | the same |

- **`ErrDiverged` has only that `LevelError` beside it**, and never the error of the write. It is remembered and returned
  again, and a later call has no such write.
- **`ErrNotStored` and `ErrInDoubt` of a `Swap` are also beside the error of its write**, if this call sent one and it gave
  an error: a 412 or a 409 is `store.ErrPrecondition`, a 501 is `store.ErrUnsupported`. With the flag, they are beside the
  error of each of its two writes that gave one. After a 501 without the flag, the text contains
  `this mount may not write fsinfo unconditionally` (ADR 0021 §2). It stands beside these two errors only.
- **The error of a read** is the one that `Open` gives for the same fault (§7), so a read without an ETag has one too. It is
  there only if the read decided nothing.
- **nil from `Settle` does not say which verdict it was.** If a call leaves neither a doubt nor a divergence, `Info().Active`
  is the root that the last reply or read showed. The caller compares it with the root of the point that was in doubt.
- **An error of `Swap` matches exactly one** of `ErrNotStored`, `ErrInDoubt`, `ErrDiverged`, `ErrNoEpoch` and `ErrInvalid`.
  Their other words are not fixed.
- **The settling read gets the context of the call**, as in ADR 0022 §3. If that context ended during the write, the read is
  sent all the same and fails, and the mount stays in doubt. A later call with another context settles it. No request
  outlives its call.

**What `Volume` keeps after each verdict:**

| Verdict | The base | Its ETag | The attempt |
|---|---|---|---|
| A reply with an ETag | The attempt | The reply's | Closed |
| `Ours`, `Earlier` | What the read gave | The read's | Closed |
| `Unchanged` | Stays | The read's | Closed. If it lands later, it is `Earlier`. The `Put` of the flag opens it again (above) |
| `Older`, or none | Stays | Stays | Stays open, if one was |
| `Theirs` | Stays | Stays | No longer matters |

**`LastEpoch`** is the highest epoch of the base that was loaded, of each attempt that was sent, whatever became of it, and
of each `fsinfo` that a read gave.

**After a divergence** `Volume` remembers it (§10). `Swap`, `Settle` and `Refresh` then return the same error again and
send no request. If a later read could answer, an old copy could give `Unchanged` and permit a write.

### 9. What a running mount reads again

**A read-only mount** reads `fsinfo` every 60 s, or every W/2 if that is less. It moves to the root it
finds only if the epoch is higher than its own.

| What it finds | What it does |
|---|---|
| A higher epoch, and a level that is not below its own | Moves to that root. If this release does not know the level, it logs the warning of §1, once for each level |
| The same `writer` and `attempt` | Nothing |
| A lower epoch, an equal one of another attempt, or a lower level | Keeps its root, and logs at `Error` |
| No object, an error, damage, another format, or an active root that is newer | Keeps its root, and logs at `Error` |
| A higher epoch, and record 1 of its root is newer, damaged or cannot be read | Keeps its old root, logs at `Error`, and tries again at the next refresh |

- **Why the last row.** After such a move every path would fail, although the old root was served whole. The caller of
  `Refresh` makes this check, since `Refresh` has no `inode.File` (§12). It is a duty of ADR 0068, which meets it in its §9.
- **It keeps serving what it has.** Its blocks are checked by their names, so it can never show wrong
  data. If v0.4 has deleted one after W, the read fails with `vfs.ErrIO`, and never as a missing file.
- **After a raise**, an object whose record or blocks a newer release writes can become unreadable for this mount
  (§3). If it is a directory, everything below it is hidden too. If it is the root directory, the mount stays at its
  old root.
- **What it costs:** 1,440 `GET`s of 5 KB a day, derived.
- **W is at least 3,600 s (§4), so W/2 is never below 60 s.** The interval is 60 s for every filesystem.

What `Refresh` returns for each row of the table. `Volume` writes the log lines, and the caller need not:

| Row | `Refresh` returns |
|---|---|
| 1 | true, nil |
| 2 | false, nil |
| 3 | false, `ErrOlder` |
| 4, no object | false, an error that matches `store.ErrNotFound` |
| 4, the rest | false, the error that `Open` gives for the same fault (§7) |
| 5 | true, nil. The caller finds the fault |

If more than one row fits, row 4 decides first, since it is judged as in `Open`. Then the first row that fits decides. An
error of `Refresh` on a read-only mount changes nothing. The next call reads again.

**The epoch and the level that are compared are those of the last `fsinfo` that `Refresh` accepted**, which `Info` returns.
That holds also if the caller could not serve it (row 5). If somebody then puts back an `fsinfo` with a lower epoch, it is
refused, although it can be newer than the root that is served. The mount goes on with its root, and a remount takes the
`fsinfo` that is there. A rollback that is refused is worth more than this rare repair.

**A writable mount** is a reader too. If it has neither read nor written `fsinfo` for W/4, it reads it
once and takes the verdict of §8, without an attempt unless one is open (§10). W/4 leaves time to try
again within W/2. So an idle mount learns of a second writer, or of a raised level, within 6 hours by default.
The read must not run beside an attempt. The point lock of ADR 0068 §2 orders the two, and a point that is due cancels
the read (its §9).

- **`Refresh` measures the time**, with `Options.Now`. The caller calls it every `RefreshEvery`, 60 s, for both kinds of
  mount. In `Known`, before W/4, it returns false and nil, and sends no request.
- **In doubt, the read is due at once**, so each call of `Refresh` reads, until the doubt ends:
  - A mount in doubt does not know if its last point is stored. Its changes wait in memory, and a client whose call
    that point covers has no nil for it. W/4 is 6 hours by default, which is too long for both.
  - `Swap` settles too (§8). But under ADR 0068 §5 no point starts in doubt, so none comes to do that. The mount calls `Settle`
    instead, after 1, 2 and 4 s and then every 5 s while a call waits. If no call waits, the pause goes on to double, up to 30 s.
  - After those first tries, it costs one read every 5 s while a call waits. If no call waits, the pause grows to 30 s, so it
    then costs one read every 30 s. The lines in the log come as often.
  - A read is permitted at any time in doubt, also in `FsinfoSwap.tla`. It sends no attempt, so no property depends on
    when it runs.
- **What counts as contact, in `Known`,** is a read that `Open` accepted or that gave a verdict, and a write whose reply had an
  ETag. Its time is that before the request. A read that decides nothing does not count, so the next call tries again.
- **An idle read that strata itself cut off is no failure of the store.** The caller ends the context of the read, for a point
  that is due or for the end of the mount. Then `Refresh` logs nothing and changes no state. That is normal work, and normal work
  must not log a warning. The same holds for a read of a read-only mount, which only the end of the mount cuts off.
  - `Refresh` tells the two apart by the context that the caller gave it. If the read decided nothing in `Known`, or failed on a
    read-only mount, and `ctx.Err()` is not nil, it was cut off. A store that fails leaves that context alive. So the caller must
    give such a read no deadline of its own, since that would hide a store that hangs.
  - If the store fails in the same moment as the cut, one line is lost. The next call reads again, and logs it.
  - A read that decided something keeps its verdict, also if the context has ended since. In doubt nothing changes: a read that
    is cut off there logs the line for doubt.
  - The code is in two places: `(*Volume).probe` for a writable mount, and `(*Volume).refreshReadOnly` for a read-only one. Part
    P6c of ADR 0068 §16 changed both for this rule. Test 54 of §13 is for them.
- **The time is that of the wall clock**, without Go's monotonic reading, which can stop while a computer sleeps (*Sources of
  §9*, below). If the clock went back, the read is due.
- **What it returns:**

| Verdict | `Refresh` returns |
|---|---|
| `Unchanged` | false, nil |
| `Ours`, `Earlier` | true, nil |
| `Older`, `Theirs` | false, and the error that `Settle` gives (§8) |
| None, in doubt | false, and the error that `Settle` gives |
| None, in `Known` | false, and the error of the read. It matches no error of §8, since the mount still knows its base. If the read was cut off, it matches the error of the context |

*Sources of §9:* <https://pkg.go.dev/time>, read on 2026-12-24 through a tool that summarises a page: "On some systems the
monotonic clock will stop if the computer goes to sleep", and `Round(0)` strips that reading.

**A mount that diverged** reads `fsinfo` no more. Its files can fail with `vfs.ErrIO` after W, once v0.4
deletes blocks.

**What `internal/volume` logs.** The messages are fixed, since ADR 0055 limits each message by its text. Each is written each
time that its case happens, unless the table says otherwise. If one `fsinfo` brings more than one line, their order is not fixed:

| Case | Level | Message | Fields |
|---|---|---|---|
| A level above the known one is first held by a read-only mount, once for each level | `Warn` | `B: ` and `LevelWarning` (§1) | |
| The reference to the snapshot table is first seen not to be zero, once | `Info` | `B: the filesystem has snapshots, which this release of strata does not show` | |
| A reservation is first held by a read-only mount, once | `Warn` | `B: ` and `ReservedWarning` (below) | |
| `Ours` | `Info` | `a write of fsinfo whose outcome was in doubt was stored` | `epoch` |
| `Unchanged` that ends a doubt | `Warn` | `fsinfo is still the one this mount holds, so the doubt is over; the next point uses the ETag just read` | `our_epoch`, `held_etag`, `etag` |
| `Earlier` | `Warn` | `an earlier write of fsinfo by this mount was stored late; the next point follows it` | `our_epoch`, `their_epoch` |
| `Older` | `Error` | `fsinfo is older than the one this mount holds; the mount stores nothing until a read shows something else` | `our_epoch`, `their_epoch`, `writer` |
| `Theirs`, an `fsinfo` | `Error` | `another writer has written this bucket; copy what this mount has not stored before you stop it, and stop the other writer before you mount again` | `our_epoch`, `their_epoch`, `writer` |
| `Theirs`, no object | `Error` | `fsinfo is gone; this mount stores nothing more` | `our_epoch` |
| `Theirs`, a higher level | `Error` | `the level of the filesystem was raised; this mount stores nothing more` | `our_epoch`, `err`: the `LevelError`, which has both levels and the ways on |
| No verdict, in doubt | `Error` | `fsinfo is in doubt, and the read that would settle it decided nothing` | `our_epoch`, `err` |
| No verdict, in `Known`, and the caller did not cut the read off (above) | `Warn` | `fsinfo could not be read again` | `our_epoch`, `err` |
| A 501, with the flag | `Warn` | `the store lacks conditional writes; concurrent mounts are unsafe` | |
| A 501, without the flag | `Error` | `the store does not support conditional writes, and this mount may not write fsinfo unconditionally` | `our_epoch` |
| No epoch is left | `Error` | the text of `ErrNoEpoch` | `our_epoch` |
| A read-only mount, row 3 | `Error` | `fsinfo is not newer than the one this mount holds; the mount keeps its root` | `our_epoch`, `their_epoch`, `our_level`, `their_level`, `writer` |
| A read-only mount, row 4, and the caller did not cut the read off (above) | `Error` | `fsinfo could not be used; the mount keeps its root` | `our_epoch`, `err` |
| The machine refuses an event | `Error` | `fsinfo knowledge: illegal transition` | `machine`, `from`, `event`, `err` (ADR 0014 §9) |

- **`our_epoch`** is that of the base, which `Info` returns. For a read-only mount that is the last `fsinfo` that it accepted,
  and its caller can still serve an older root. `our_level` is of the same `fsinfo`. On the line of `Earlier` it is that of
  the old base, since `Info` gives the new one by then.
- **`their_epoch`** is that of what the read gave, and `writer` its label, which is printable
  ASCII (§4). An `Unchanged` in `Known` logs nothing.
- **On the way with the flag**, `Unchanged` before the `Put` and `Ours` after it log nothing. They are the normal case there.
  That `Unchanged` logs nothing also if the context has ended, so that the `Put` is not sent.
- **`err`** is the whole text of an error. For a read that failed or decided nothing, it is what `Open` would say, with *B*.
  For a read-only mount, it is the error that `Refresh` returns. For a higher level, it is the text of the `LevelError` alone.
- **No line holds** a key, a payload, the bytes of an object, a `writer` or an `attempt` of §4, the `id` of a reservation, or the
  `id` of the filesystem. The one exception is the label of an `fsinfo`, which the field `writer` of the table and the warning of a
  reservation hold. It is text from the object. It is at most 64 bytes, and `fsinfo.Decode` permits only bytes from 0x20 to 0x7e
  in it (§4).

**The warning of a reservation** has this text after `B: `, with example values. They have the form of §7:

```text
the filesystem is reserved by the write cache of "host/1" since 2026-12-25T10:00:00Z, and its last upload was at 2026-12-25T11:00:00Z; newer changes can be in that cache, and this mount does not show them
```

- **Once** means once for each mount: at `Open`, or at the first `Refresh` that moves to an `fsinfo` with a reservation. A later
  reservation in the same run is not logged again.
- **The mount works as every other read-only mount.** It shows the last whole state in the bucket, and moves on with each upload.

**`info`** reads `fsinfo` once and ends long before W/2, so it need not read again. **`strata admin check`** can run
longer. It reads `fsinfo` again before it calls a missing block damage. It may do so only if the newest `fsinfo` still holds the
root under which it looked, or if the newest active state still names the block at the same place (ADR 0070 §6). Else the check is
incomplete. A run that misses nothing reads `fsinfo` again only at its end.

### 10. State machines and policies

**The knowledge of `fsinfo` is a machine**, in `internal/volume`, with the table `fsinfoStates`, named
`"fsinfoKnowledge"`. The field of `Volume` that holds it is `fsinfoKnowledge`, as ADR 0014 §3 asks. It
succeeds V2 of the vocabulary:

| From | Event | To |
|---|---|---|
| `Known` | `SwapOK` | `Known` |
| `Known` | `SwapUnknown` | `InDoubt` |
| `InDoubt` | `ProbeOurs` | `Known` |
| `InDoubt` | `ProbeUnchanged` | `Known` |
| `InDoubt` | `ProbeEarlier` | `Known` |

- `Older` and a read that decides nothing fire no event. `Theirs` moves the mount mode, which is
  ADR 0068's machine (its §9 and §10), and leaves this one in doubt.
- For an idle read of a writable mount that starts in `Known`, `Unchanged` fires nothing, and nor does
  a read that decides nothing. For any other verdict the mount fires `SwapUnknown` first. What that
  event means is then wider: the mount no longer knows `fsinfo`.
- An idle read that starts in `InDoubt` is a settling read (§8). It judges with the attempt, if one is
  open. It fires the `Probe` events as such, and never `SwapUnknown`, which has no edge from there.
- It is not security-relevant (ADR 0018 §5), for the reasons of ADR 0022: it stops the mount's own
  writes, and changes what no caller may do.
- **An event that the table refuses is a fault of strata.** It is logged (§9), and the call returns `ErrInDoubt` beside it.
  After a reply with an ETag the point is stored, so there the call goes on and returns nil, as ADR 0022 §4 has it.
- **A read-only `Volume` stays in `Known`** and fires no event.

**That a mount has diverged is exempt from the state rule**, as E20. The mount mode of ADR 0068 §10 has the state `Diverged`, and
does not exist yet. `Volume` must refuse all the same (§8), so it keeps the error of the divergence in one field, `diverged`.
The field is set once, on `Theirs`, and nothing clears it. A table would refuse nothing, as for E17. A third state of the
machine above would be a second copy of the mount mode, and `FsinfoSwap.tla` keeps the two apart. In its terms, `diverged` is
the `"Diverged"` of `mode[m]`.

**The level needs no machine in v0.3.** No code of v0.3 moves it: a point copies it. The release that
brings the raise adds the first code that does. Its ADR decides how the state rule holds there. The same holds for the
reservation: no code of v0.3 takes, changes or drops one.

**Creation is exempt from the state rule**, as E19. It has steps that depend on what came before. But
its state is in the bucket and not in memory. Each run judges it anew, by one pure function over the
table of §6. A machine in memory would hold a second copy that can be wrong. The run itself is a
straight line, which is E9's reason (ADR 0014 §1, item 9). Each write of `strata-config` and of `fsinfo` in it is
conditional first. An unconditional one follows only a 501 and a read that finds nothing, under
`--allow-unconditional-root`.

**Nothing here is a policy.** The judgement of the bucket, of the formats, of the level and of a reservation gives every
operator the same answer, and turns on what the bucket holds. ADR 0062 §10 says the same of its
checks. The key gate stays `policy.OpenFilesystem`.

**The command `strata create` adds neither a state nor a policy**, in `cmd/strata`:

- **It is a straight line** over the steps of §6, as `Run` is. That this run made a key file is one fact, set once, and used only for
  a text. So E19 covers `runCreate` too.
- **The checks of its command line** judge whether an input is fit to use, and give every operator the same answer. That is E8's
  reason, so E8 covers them too.
- **The checks of the key file**, its owner and its mode included, are no policy. ADR 0062 §10 decided that.
- **The life of the key** is the machine `keyStates` of `internal/seal`. The command destroys the key after its last use.

### 11. The TLA+ specification

**A new module, `docs/tla/FsinfoSwap.tla`, comes before the code of the swap** (part P5b). ADR 0061 §9
names only the two modules of ADR 0068 (its §11). `ConsistencyPoint.tla` can then take a swap as one step
that has the properties below, and does not have to model lost replies again.

- **Who is in it:** two creations, one of them with `--resume`; two writable mounts; one read-only
  mount. One writable mount is of an older release, which knows level 1. The other knows level 2, and can raise the
  level. It can also take a reservation, which the older release never does. The read-only mount is of the older release.
- **What can go wrong:** a lost reply, a write that lands after the settling read, a crash and a
  restart, a read that gives an older version, a restored old `fsinfo`, one that somebody removed, and a
  failed read.
- **What it leaves out:** blocks, what a root holds, and a store without conditional writes. Of a reservation it leaves out the
  `id`, the times, the release and the removal by force. They come with the write cache (ADR 0074 §5).
- **Where it goes further than ADR 0013 §4.** There, a call in flight at a crash took effect or never
  does, and `CommitProtocol.tla` leaves out a request that takes effect after its call returned. #141 is
  such a request. So here a write that has no reply stays pending, and can land at any later step, also
  after the crash of its sender.
- **All properties are invariants**, since a configuration can hold nothing else (`docs/tla/README.md`).
  So what a mount served, replaced or reported is kept in ghost variables.

| Property | What it says |
|---|---|
| `OneCreation` | At most one creation reports success, unless `fsinfo` was removed, and no `fsinfo` is replaced by a creation |
| `EpochRises` | Each `fsinfo` that a swap stores has a higher epoch than the one it replaces |
| `NoLostPoint` | A point that was reported as stored is the active root or an ancestor of it, unless an old `fsinfo` was restored, or `fsinfo` was removed |
| `NoSelfDivergence` | A mount diverges only if, after its base was stored, another writer stored an `fsinfo`, or somebody restored or removed one |
| `ReaderNeverBack` | The epoch that one run of the read-only mount serves never falls |
| `InDoubtWritesNothing` | No attempt is sent in doubt |
| `LevelNeverFalls` | The level of `fsinfo` never falls, unless an old `fsinfo` was restored, or `fsinfo` was removed |
| `OlderNeverWrites` | No release stores an `fsinfo` of a level above those that it knows |
| `ReservedIsRefused` | A mount without the write cache never swaps from an `fsinfo` that has a reservation |

- **`NoSelfDivergence` counts from when the base was stored**, and not from when the mount loaded it. A
  mount can load an old copy, and then the other writer stored its `fsinfo` before that load.
- **If a read can give an old version, a restore or a removal at any time counts for `NoSelfDivergence`**, and not only
  one after the base was stored. *B* stores a point, somebody restores the `fsinfo` before it, and *A* loads that and
  stores a point. An old copy then shows *A* the point of *B*, whose epoch is not below that of *A*'s base. So *A*
  diverges, although nobody wrote after its base. It writes nothing more, and a remount ends it.
- **A mount that was restarted has a new `writer`.** So its earlier run counts as another writer.
- **`ReservedIsRefused` came on 2026-12-25**, with the reservation. The model judges it by the `fsinfo` that a swap replaced. With
  conditional swaps that is the base. So it also says that a late attempt from before the reservation does not replace it.

**The controls**, which must fail. I found each route by hand. TLC then violated each of these properties in the session's runs, of
2026-12-24 for the first six and of 2026-12-27 for the last (`docs/tla/manifest.tsv`):

| Without | Violated | The route |
|---|---|---|
| `Earlier` | `NoSelfDivergence` | One mount. Attempt *a* gets no reply, the read shows the base, and *a* lands. *b* fails, and the read shows *a* |
| The check of the epoch | `ReaderNeverBack` | The read-only mount serves epoch 2, and a read gives epoch 1 |
| The condition of a swap | `NoLostPoint` | Two mounts load one base. The first reports its point, and the second writes over it |
| The condition of a creation's `fsinfo` | `OneCreation` | Two creations find no `fsinfo`, and both write one |
| The copy of the level | `LevelNeverFalls` | The newer mount raises the level to 2. Its next point writes level 1 |
| The refusal of a higher level at the load | `OlderNeverWrites` | The newer mount raises the level to 2. The older mount loads that `fsinfo`, and its point copies the level |
| The refusal of a reservation at the load | `ReservedIsRefused` | The newer mount takes a reservation. The older mount loads that `fsinfo`, and its point replaces it |

The first route needs no other writer after the base, and nobody who restores or removes `fsinfo`. So
the property does not allow it.

### 12. The interface

**In `internal/seal`:**

```go
// FsinfoObjectKey is the key of fsinfo, and MaxFsinfoObject its largest length in
// bytes (ADR 0067 §4). OpenFsinfo refuses a longer object with ErrCorrupt, before
// it looks at any byte. SealFsinfo refuses a payload that would give one, as a
// fault of the caller.
const (
	FsinfoObjectKey = "fsinfo"
	MaxFsinfoObject = 65536
)

// FilesystemID is what clients see as the id of the filesystem (ADR 0067 §7).
func (c Config) FilesystemID() uint64

// ErrNewer is wrapped by every error for a version of a stored structure that this
// release does not know. It is not damage: no such error matches ErrCorrupt, or an
// error for damage of another package (ADR 0067 §3).
var ErrNewer = errors.New("a version that this release of strata does not know")
```

**In `internal/tree` and `internal/dir`**, the same change in both:

```go
// MalformedError says which rule a block or a root breaks.
type MalformedError struct {
	Ref     block.Ref
	Rule    Rule
	Version uint8 // what the block says, for RuleVersion. Else 0
}

// Unwrap returns seal.ErrNewer for RuleVersion, and ErrMalformed for every other rule.
func (e *MalformedError) Unwrap() error
```

- Every version but 1 breaks `RuleVersion`, 0 included, as today.
- `Splice` of `internal/dir` counts a block whose error matches `seal.ErrNewer` as lost.
- In `internal/inode`, `Edit` counts such an error as one that says something about the block, and not
  as a failure of the store (ADR 0065 §12, *The early stop*).

**In `internal/inode`:**

```go
// StateNewer is a record of a version that this release does not know. It is not
// damage, and no step leaves it (ADR 0067 §3). It follows StateDamaged.
const StateNewer State = 4

// VersionError is the error for such a record. It wraps seal.ErrNewer, and does not
// match ErrDamaged.
type VersionError struct {
	Number  Number
	File    bool  // the inode file's own record; Number is then 0
	Version uint8 // 1 to 15
}

func (e *VersionError) Error() string
func (e *VersionError) Unwrap() error // seal.ErrNewer
```

- `Codec.Judge` returns `StateNewer`, the zero `Record` and a `*VersionError`. `DecodeFile` returns the
  zero `FileRecord` and a `*VersionError`.
- The three steps of ADR 0065 §6 return an error that matches `fsm.ErrIllegal` and holds the
  `*VersionError`. `Edit` returns the `*VersionError` where it returns a `*RecordError` today, for the
  lowest such number of either sort. A new `Raw` that is newer is `ErrInvalid`, as a damaged one is.
- `Record` gains no field.

**The package `internal/fsinfo`** is the payload. It does no I/O, holds no state and logs nothing. It
imports `internal/inode`.

```go
// KnownLevel is the highest level that this release knows (ADR 0067 §1).
const KnownLevel uint32 = 1

// PayloadLevel returns the level of a payload, and looks at nothing after it. The
// error wraps ErrDamaged for fewer than 4 bytes and for level 0.
func PayloadLevel(payload []byte) (uint32, error)

// LevelError refuses a writable mount of a filesystem whose level is above
// KnownLevel.
type LevelError struct{ Level uint32 }

func (e *LevelError) Error() string

// LevelWarning is the text for whoever reads such a filesystem (ADR 0067 §1).
func LevelWarning(level uint32) string

// Root is a retained root. If its record is newer, Version is that of the record,
// and File is zero. Decode gives that only for a level above KnownLevel.
type Root struct {
	Epoch   uint64
	Time    int64
	File    inode.FileRecord
	Version uint8
}

// ID is a writer, an attempt or a reservation. The zero ID is none of them.
type ID [16]byte

// NewID draws one from crypto/rand.
func NewID() ID

// Reservation says that a write cache on a local disk holds the filesystem. The zero
// Reservation means none.
type Reservation struct {
	ID    ID
	Since int64 // nanoseconds since 1970
}

// ReservedError refuses a writable mount of a filesystem that has a reservation.
type ReservedError struct {
	Label       string
	Since, Time int64
}

func (e *ReservedError) Error() string

// ReservedWarning is the text for whoever reads such a filesystem.
func ReservedWarning(label string, since, last int64) string

// Info is what a payload says.
type Info struct {
	Level           uint32
	Epoch           uint64
	Time            int64
	Change          uint64
	Window          uint32 // seconds
	Keep            int
	Writer, Attempt ID
	Label           string
	Active          inode.FileRecord
	ActiveVersion   uint8 // as Root.Version, for Active
	Snapshots       [256]byte
	Retained        []Root      // the newest first
	Reservation     Reservation // always zero for a level above KnownLevel
}

// ErrDamaged is wrapped by the error of Decode for a payload that breaks a rule.
var ErrDamaged = errors.New("the payload of fsinfo is damaged")

// Decode reads a payload of any level. Above KnownLevel it does not judge the byte
// reservation and what follows the retained roots, and an Info says nothing of
// them. At a level that is known, a newer record gives its *inode.VersionError. A
// damaged record gives an error that wraps ErrDamaged and its *inode.RecordError.
func Decode(payload []byte) (*Info, error)

// Encode returns ErrInvalid for an Info that Decode would not give back, and for a
// level above KnownLevel. So no release writes a level that it does not know.
func (i *Info) Encode() ([]byte, error)

// Point is what a new fsinfo gets from the mount.
type Point struct {
	LastEpoch       uint64 // the highest that this mount has used or read
	Time            int64
	Change          uint64
	Writer, Attempt ID
	Label           string // cut and cleaned to what the format allows
	Active          inode.FileRecord
}

// Next makes the fsinfo that follows base, with the level of base (ADR 0067 §8). Its
// epoch is one above the higher of LastEpoch and that of base. First makes that of a
// new filesystem, of level 1 and epoch 1. It ignores LastEpoch, and stores Change as
// it is. Both return ErrInvalid in place of an Info that Encode refuses, so also for
// a base above KnownLevel. Next returns it too for a base that has a Reservation.
// Neither makes one.
func (base *Info) Next(p Point) (*Info, error)
func First(p Point) (*Info, error)

type Verdict uint8

const (
	Ours Verdict = iota + 1
	Unchanged
	Earlier
	Older
	Theirs
)

// Judge gives the verdict of the table in ADR 0067 §8, for a writable mount or a
// creation. got is what a read gave, and nil means that the read found no object. A
// read that failed or did not decode gives no verdict, so the caller does not call
// Judge. The caller asks PayloadLevel before Decode: a level above KnownLevel is
// Theirs, also if the rest does not decode. Judge gives the same for such a got,
// before it looks at anything else. attempt is nil if none is open, and base is nil
// for a creation. writer is this mount's.
func Judge(got, base, attempt *Info, writer ID) Verdict

var ErrInvalid = errors.New("invalid argument")
```

The rest of this contract. The tests of P3 found these points open, and each answer is my judgement:

- **Beside an error**, `Decode`, `First` and `Next` return a nil `*Info`, `Encode` a nil slice, and `PayloadLevel` 0.
- **`First` and `Next` judge the `Point`**, by the rules of `Encode`. So every `Info` that they return can be stored.
  `ErrInvalid` is the answer to a zero `Writer` or `Attempt`, to an `Active` that is not valid, to a `Change` outside
  its bounds, and if no epoch is left (§8).
- **`Change`.** `Next` takes the higher of it and the base's (§8), so 0 is allowed there. `First` has no base, so 0 is
  `ErrInvalid`. The caller of `First` gives the counter that its records have used. For §6 that is 1.
- **`Label`** can be any string. Each byte outside 0x20 to 0x7e becomes one `?`, and then the first 64 bytes are kept.
  So a character of two bytes becomes `??`.
- **`Reservation`.** A reservation is there exactly if its `ID` is not zero. `Encode` writes one, although v0.3 never makes one, so
  that the tests and the later release can. A zero `ID` with a `Since` that is not 0 is `ErrInvalid`, since `Decode` would not give
  it back. `Next` refuses a base with that too. Every `Since` is valid. `ReservedError` and `ReservedWarning` have the texts of §7
  and §9, without the name of the store.
- **The error for a record names its root.** The text of the record's own error stands at the end:

| The record | The text before it |
|---|---|
| `active` is damaged | `the payload of fsinfo is damaged: the active root: ` |
| The retained root of epoch 6 is damaged | `the payload of fsinfo is damaged: the retained root of epoch 6: ` |
| `active` is newer | None, since §7 has the text |
| The retained root of epoch 6 is newer | `the retained root of epoch 6: ` |

**The package `internal/volume`** is the filesystem as objects in a bucket: creation, opening, the
swap and the refresh. It imports `store`, `seal`, `block`, `tree`, `inode`, `fsinfo` and `fsm`, and for the type of record 1
`vfs`.

```go
// Objects is all that this package may ask of a bucket. Every store.Store is one.
// It has no Delete, so nothing here can delete an object.
type Objects interface {
	store.Reader
	GetWithETag(ctx context.Context, key string) ([]byte, string, error)
	Put(ctx context.Context, key string, data []byte) error
	PutIfMatch(ctx context.Context, key string, data []byte, etag string) (string, error)
	Name() string
}

type Options struct {
	Objects            Objects
	Encrypted          bool      // --key-file was given
	Key                *seal.Key // the caller destroys it once Open returned, also with an error
	ReadOnly           bool
	AllowUnconditional bool
	Label              string           // any string. fsinfo.Next cuts and cleans it
	Log                *slog.Logger
	Now                func() time.Time // nil for time.Now
}

// Open does steps 2 to 8 of §7. The mode comes from Encrypted, and never from a nil
// key (ADR 0062 §10). If Encrypted is true, it calls seal.UnlockKeyed, and a nil Key
// gives seal.ErrNoKey. If it is false, it calls seal.UnlockPlain, and a Key that is
// not nil gives ErrInvalid. Both errors come before the first request. So does
// ErrInvalid for nil Objects or a nil Log, which is judged before the key.
//
// For a level above fsinfo.KnownLevel, it returns a *fsinfo.LevelError unless
// ReadOnly is true. With ReadOnly it logs fsinfo.LevelWarning once at Warn. An active
// root whose record is newer gives an *inode.VersionError in both modes, unless the
// level was refused first.
//
// For an fsinfo with a reservation, it returns a *fsinfo.ReservedError unless ReadOnly
// is true. With ReadOnly it logs fsinfo.ReservedWarning once at Warn.
func Open(ctx context.Context, o Options) (*Volume, error)

// RootDirectory is step 9. It returns record 1 of at, or an error if that is not a
// sound directory.
func RootDirectory(ctx context.Context, f *inode.File, c inode.Codec, at inode.FileRecord) (inode.Record, error)

// Volume holds the base of one mount. Its methods are safe for concurrent use. Only
// one of Swap, Settle and Refresh runs at a time: a second call waits for the first,
// also if the context of the second ends. The other methods never wait for a request.
// There is nothing to close.
type Volume struct{ /* unexported */ }

// Sealer works also after the Key was destroyed, for as long as the caller holds it.
func (v *Volume) Sealer() seal.Sealer

// Info is the base, and nobody may change it. During a Swap, and in doubt, it is
// still the old base. An Info that was returned never changes.
func (v *Volume) Info() *fsinfo.Info

// Swap makes one attempt. nil means that the point is stored. In doubt, it settles
// first, and writes nothing if that fails. §8 has every step and every error. On a
// read-only Volume it returns ErrInvalid.
func (v *Volume) Swap(ctx context.Context, active inode.FileRecord, change uint64) error

// Settle ends a doubt with one read, or returns ErrInDoubt or ErrDiverged (§8).
// Without a doubt it returns nil and sends no request, also on a read-only Volume.
func (v *Volume) Settle(ctx context.Context) error

// Refresh reads fsinfo again (§9), on a writable Volume only in doubt or after W/4. It reports
// whether the base is now another fsinfo. It does not look at record 1. The caller of
// a read-only Volume does, with RootDirectory, before it serves the new root.
func (v *Volume) Refresh(ctx context.Context) (bool, error)

// RefreshEvery is how often the caller calls Refresh: 60 s, for both kinds (§9).
func (v *Volume) RefreshEvery() time.Duration

var (
	ErrNotStored = errors.New("the point was not stored")              // try again
	ErrInDoubt   = errors.New("it is not known what fsinfo holds")      // try again
	ErrDiverged  = errors.New("another writer has written this bucket") // for good; beside a *fsinfo.LevelError if the level is too high
	ErrOlder     = errors.New("fsinfo is older than the one this mount holds") // beside ErrInDoubt. Alone for a read-only mount (§9)
	ErrNoEpoch   = errors.New("fsinfo has the last epoch, so this filesystem can store nothing more; copy its files into a new one") // for good
	ErrInvalid   = errors.New("invalid argument")                      // a fault of the caller

	// Only of Run (§6), and never both. ErrConfigStored: a way on is --resume, with the key
	// file of this run. Not every stop with a strata-config in the bucket matches it.
	// ErrConfigTaken: the strata-config that is there is not of this run.
	ErrConfigStored = errors.New("strata-config is in the bucket, or can be")
	ErrConfigTaken  = errors.New("another run has written strata-config")
)

type CreateOptions struct {
	Objects            Objects
	Encrypted          bool
	Resume             bool
	MaxChunk           uint32 // bytes. 0 is the default of 1 MiB, or what strata-config says with Resume
	Compression        seal.Compression // not in v0.3 (below). 0 is the default: deflate, or none if Encrypted; with Resume, what strata-config says
	UID, GID           uint32
	AllowUnconditional bool
	Label              string           // any string. fsinfo.First cuts and cleans it
	Now                func() time.Time // nil for time.Now
}

// Creation is a bucket that JudgeCreation accepted. It never changes. Each Run is a run
// of its own, with a new writer, attempt and generation.
type Creation struct{ /* unexported */ }

// JudgeCreation does step 2 of §6, and writes nothing. nil Objects give ErrInvalid. If
// Encrypted is false, a key that is not nil gives ErrInvalid. If it is true, a nil key
// means that the key is not made yet. A creation that is resumed has its key, so with
// Resume a nil key gives seal.ErrNoKey. These come before the first request, in this
// order.
func JudgeCreation(ctx context.Context, o CreateOptions, key *seal.Key) (*Creation, error)

// Run does steps 6 to 8. It judges key as JudgeCreation does, but if Encrypted is
// true, a nil key always gives seal.ErrNoKey. With Resume it unlocks the strata-config
// that JudgeCreation read, with this key. Beside an error the Config is zero.
func (c *Creation) Run(ctx context.Context, key *seal.Key) (seal.Config, error)
```

- **What a creation returns.** `JudgeCreation` returns a nil `*Creation` beside an error. Neither it nor `Run` logs
  anything. `ErrNotStored` and `ErrInDoubt` of `Run` are about the step that §6 names, and their own words are not in the text.
- **No request outlives the call**, that of a fetch included. A fetch goes through the block layer, which gives it a
  context of its own (ADR 0063 §9). Every other request has the context of the call, or one made from it.
- **In v0.3 `CreateOptions` has no field `Compression`** (ADR 0073 §19). `Run` gives `seal.CompressionNone` to the constructor. With `Resume`,
  `JudgeCreation` refuses a `strata-config` with another word by text 29 of §6. The next bullet is for the release that compresses, with which the field comes
  back.
- **`Compression` is treated as `MaxChunk` is.** `JudgeCreation` does not judge its value without `Resume`. An invalid one that is
  not 0 makes `Run` fail before any request, with `B: ` and the error of the constructor (ADR 0073 §14). With `Resume`, a value
  that is not 0 and differs from `strata-config` gives text 23. The default is in this package, as that of `MaxChunk` is.
- **What shows the compression of a filesystem.** `Run` returns it in `seal.Config`, and `Volume.Sealer().Config()` has it.
  `fsinfo.Info` does not, since `fsinfo` does not hold it.
- A missing local directory has no `Objects`. `cmd/strata` handles that case itself: without
  `--resume` it makes the directory after step 4, and then calls `JudgeCreation`. If step 4 made a key, that call gets it. With a
  nil key, a refusal could say that no key file was made. The texts about the key file (§6) follow an error of either.
- `Swap` sends an attempt only while the machine of §10 is `Known`. It asks nothing about the mount
  mode, which its caller holds. It refuses by itself after a divergence (§10, E20).
- `Swap`, `Settle` and `Refresh` never return the `*fsinfo.LevelError` alone. It is always beside
  `ErrDiverged`, and only on a writable mount.
- `Swap`, `Settle` and `Refresh` never return a `*fsinfo.ReservedError`. Only `Open` does (§7).
- **`ErrInvalid` and `seal.ErrNoKey` for a wrong argument are returned as they are**, without a wrapper.
- **`RootDirectory`** returns the zero `Record` beside an error. A nil `f`, a zero `Codec`, and an `at` that `inode.File`
  refuses give `ErrInvalid`. Every other error is `the root directory cannot be read: ` and the reason, which it wraps. It
  has no name of the store, so the caller puts `B: ` before it:

| Record 1 | The error matches |
|---|---|
| Is free, that is, all zero | `inode.ErrDamaged`. The reason is `inode record 1 is free: damaged inode record` |
| Is damaged, or is no directory | `*inode.RecordError` |
| Is newer | `*inode.VersionError` |
| Cannot be fetched, also because its block is missing, or the context ended | The error of `inode.File`, such as one that matches `block.ErrMissing` |

**The command**, in `cmd/strata`. All of it is unexported, and the tests are in the same package:

```go
// createEnv is what strata create takes from its surroundings. A test replaces fields.
type createEnv struct {
	// open opens the bucket and creates nothing. For a local directory that does not
	// exist, the error matches fs.ErrNotExist.
	open  func(ref bucketRef, source bucketFlags) (store.Store, error)
	now   func() time.Time
	write func(f *os.File, b []byte) (int, error) // writes the key file
	sync  func(f *os.File) error                  // syncs the key file, and then its directory
}

// processCreateEnv is the env of a real run.
func processCreateEnv() createEnv

// runCreate runs strata create with args, which leave out the word create, and returns
// the exit status. SIGINT and SIGTERM end the context that it makes from ctx.
func runCreate(ctx context.Context, args []string, stdout, stderr io.Writer, env createEnv) int

// readKeyFile reads the key file at path (ADR 0062 §8). euid is the effective uid of
// strata. judge judges the 32 bytes, and must not keep them. nil accepts them all.
func readKeyFile(path string, euid uint32, judge func(key []byte) error) (*seal.Key, error)

// judgeKeyFile is KF2 to KF4 of ADR 0062 §8. It is pure.
func judgeKeyFile(path string, mode fs.FileMode, owner, euid uint32) error

// judgeNewKey is KF7 and KF8. Its error is their text from "holds" on.
func judgeNewKey(key []byte) error

// makeKeyFile makes a key file at path with a new key (ADR 0062 §8), or leaves nothing
// of its own there, as far as it can.
func makeKeyFile(path string, env createEnv) (*seal.Key, error)

// parentDir returns path up to and with its last separator, or "." if it has none. It
// shortens nothing, since link/.. is not the directory that holds link. It is pure.
func parentDir(path string) string
```

- **`write` and `sync` are there for the tests**: a failed write, and the order of the syncs and of the first request that writes.
  They get the open file. For the second `sync` that is the open directory. `write` is called once, with the 32 bytes. A count below
  32 without an error is `io.ErrShortWrite`.
- **`parentDir`** gives `/` for `/key`, `.` for `key`, `a/` for `a/key`, `a//` for `a//key`, `link/../` for `link/../key`, and `a/` for
  `a/`. No `--key-file` that ends in a separator comes so far (§6).
- **`runCreate` calls `open` once**, and a second time after step 5. It calls it for no command line that is refused, and not before
  the key file was read.
- **No function returns the bytes of a key.** `readKeyFile` and `makeKeyFile` clear their buffers, and give only a `*seal.Key`.
- **The label** of the first `fsinfo` is the name of the host, `/`, and the process id, as the `writer` of format 2 is. `First` cuts
  it to 64 bytes, and puts `?` for each byte that a label cannot hold.
- ADR 0069 adds `create` to the list of commands, and calls `runCreate` with `processCreateEnv()`.

### 13. How the design is verified

*Finds* names the defect that the test would show.

**How v0.3 tests a level that it does not know.** A test makes an `fsinfo` of level 2 by hand. A helper
takes the bytes of `Encode`, writes 2 into bytes 0 to 3, and adds bytes at the end. `SealFsinfo` seals any
payload. In the same way a helper writes a version into byte 60 of a record, or into byte 4 of a block, and
stores the block under its right name. No code of v0.3 outside the tests can make these.

**The record version**, in `internal/inode`:

| # | Test | Finds |
|---|---|---|
| 1 | Versions 1 to 15 in a sound file, directory, symlink and record 0, and in the inode file's own record, give `StateNewer` or a `*VersionError`. It matches `seal.ErrNewer` and not `ErrDamaged` | A new record that is called damaged |
| 2 | A record of version 1 that breaks every other rule gives the `*VersionError` | A version that is not judged first |
| 3 | Each of the 12 bits of `flags` gives `RuleReserved`, or `FileZero` | A bit that both or neither rule takes |
| 4 | Each step on such a record is illegal, and `Edit` keeps its bytes when another record of the block changes | An older release that destroys a newer record |

**The version of a block**, in `internal/tree` and `internal/dir`:

| # | Test | Finds |
|---|---|---|
| 34 | A sound `SIND`, `SDIR` and `SDIX` block with the version 0, 2 or 255: a `*MalformedError` with `RuleVersion` and that `Version`. It matches `seal.ErrNewer` and not `ErrMalformed`. The error of every other rule matches `ErrMalformed` and not `seal.ErrNewer`. The texts, with and without a `Ref` | A newer block that is called damaged |
| 35 | `ReadAt`, `Walk`, `Group` and `After` over a tree in which one block has version 2. `Group` for a name in its range gives the error, and never an empty group. `After` gives the error, and never a short page. Names and bytes elsewhere are read | A name that is there and is not found |
| 36 | `Splice` of a directory gives a `*LostError` for such a block on the way to a change. `Edit` of the inode file goes on past such a block, as past a damaged one | A point that one newer block stops |

**The payload**, in `internal/fsinfo`:

| # | Test | Finds |
|---|---|---|
| 5 | The vectors V1 and V7 both ways, and V2 through `Decode` | Another layout |
| 6 | One case for each rule of §4 at level 1, with the least and the largest valid value beside each bound. The error for a damaged or newer record has the text of §12 | A bound that is off by one, or a log that does not say which root is damaged |
| 7 | `PayloadLevel` for the levels 1, 2 and 2^32 − 1, each followed by random bytes: the level. For 0 to 3 bytes, and for level 0: `ErrDamaged` | A payload that is read before the level |
| 8 | At level 2: every value of the byte `reservation`, each with 0 to 1,000 added bytes, a newer `active` and a newer retained root are accepted, and every other rule holds. The `Reservation` is zero each time. `Encode` and `Next` give `ErrInvalid`. At level 1, an added byte without a reservation gives `ErrDamaged`, and a newer record gives its `*VersionError` | A v0.3 release that calls a newer payload damaged, writes one, or takes the byte of a later level for a reservation |
| 9 | The level, and `Snapshots` of random bytes, are the same after 20 calls of `Next` | A level or a reference that is dropped or altered |
| 10 | `Next` over 70 points, so that roots leave with `keep` 64 too: the epochs, the order and the number of the retained roots for `keep` 1, 16 and 64, and `change` that never falls. A `LastEpoch` below the base's epoch and one with no epoch left, a wrong `Point`, and the label, as §12 says | A lost or doubled root, an epoch that is used twice, or an `Info` that cannot be stored |
| 11 | `Judge` over every combination of equal and other `writer`, `attempt` and epoch, with and without a base, and with a nil `got`. With a `got` of level 2 it is `Theirs` in each of them | A verdict in the wrong order |
| 12 | Fuzz `Decode`: no panic, and the memory bound of ADR 0063 §5. At level 1, `Encode` gives the same bytes back | A second encoding, or a hostile count |
| 13 | The texts of `LevelError` and `LevelWarning`, for the levels 2 and 2^32 − 1 | A text that names the wrong level |
| 49 | The reservation at level 1. `ErrDamaged` for the byte 1 with 0, 23 and 25 added bytes, for the byte 0 with 24, for the bytes 2 to 255, each with 0 and with 24, and for an `id` of zeros. The least and the largest `since` are accepted, and so is 0. With 64 retained roots and a reservation, the payload has 18,076 bytes, both ways | A reservation that is overlooked, or a length that is off by one |
| 50 | `Encode` gives `ErrInvalid` for a zero `ID` with a `Since` that is not 0. `Next` gives it for a base with a reservation, and `First` makes none | An older release that carries a reservation on, or drops it |
| 51 | The texts of `ReservedError` and `ReservedWarning`: with the values of §7, with an empty label, with one that holds `"` and `\`, with a time that has a fraction of a second, and with one before 1970 | A text with a wrong or a local time, or a label that ends its own quotes |

**The envelope and the id**, in `internal/seal`:

| # | Test | Finds |
|---|---|---|
| 14 | Objects of 65,536 and 65,537 bytes, in both modes | A missing upper limit |
| 15 | The vectors V3 to V5 | Another construction |

**Creation, opening and the swap**, in `internal/volume`, against a store in memory that can lose a
reply, delay a write, answer 501, 412, 409 or no ETag, and give an old version. That store is a helper of the tests, and no
code of strata. It is a whole `store.Store`, obeys `store.WithMaxBytes`, and records each request in order. The clock is
`Options.Now`:

| # | Test | Finds |
|---|---|---|
| 16 | Each cell of the table in §6, with the texts 1 to 11 and 23, the requests in their order and with their limits, and that a refusal writes nothing. A sound, encrypted `strata-config` without `root` and `fsinfo`, and `JudgeCreation` with `Encrypted`, a nil key and no `Resume`, as for `--generate-key`: text 5. `JudgeCreation` with `Encrypted`, `Resume` and a nil key gives `seal.ErrNoKey`, and `Run` with `Encrypted` and a nil key too. Neither sends a request. Without `Encrypted`, a key gives `ErrInvalid`, also without a request | A creation over data, or a plain filesystem from a lost key |
| 17 | A creation that is cut before and after each write. Each result has the way on that §6 gives, and the finished filesystem opens. The vector V6: the test calls the function that builds the first block and `active` in step 7, with R1 as the record | #196, or another first block |
| 18 | `--resume` with 16 and with 17 start blocks; with one that has a second record, `change` 2, or a newer record 1; with a `b/` block. A block of another kind: in an encrypted filesystem, the bytes of a start block that are sealed as `KindDirent`; in a plain one, where the kind enters neither the name nor the body, a block with real directory content. 17 blocks of directories that were used, and no `fsinfo`: text 4, and not text 3 | A lost filesystem that is hidden, or one that its operator is told to empty |
| 19 | Two creations at once, at each interleaving of their writes | Two filesystems in one bucket |
| 20 | A lost reply for each write of a creation, and a store that answers 501, with and without the flag. Without the flag, the write of `fsinfo` gets no reply, and the read finds no object: creation fails and names `--resume`. The write then lands, and `--resume` says to mount the filesystem. The write gets no reply, and the read fails: creation fails with `ErrInDoubt` and names `--resume`. That finishes the creation if `fsinfo` was not stored, and says to mount the filesystem if it was | A creation that fails after it succeeded, or that has no way on |
| 21 | Each refusal of §7, with its text, for both kinds of mount. A foreign key of 1,024 bytes is quoted whole, and one of 1,025 is cut. The requests are counted: one read of `fsinfo`. At level 2, a writable `Open` gives a `*fsinfo.LevelError`, also if the rest of the payload does not decode, and a read-only one succeeds and logs the warning once. A newer active root is refused read-only too. With `Encrypted` and a nil key, `Open` gives `seal.ErrNoKey` on a plain bucket too. Without `Encrypted`, a key gives `ErrInvalid`. Neither of these two sends a request | A wrong order, a body and an ETag from two reads, a planted plain bucket that opens because a key was lost, or an older release that writes |
| 22 | Each row of §8's table. An `fsinfo` of level 2 comes between the load and a swap, and in an idle read, with a higher and with a lower epoch, and with a rest that does not decode: the mount diverges, the error matches `ErrDiverged` and holds the `*fsinfo.LevelError`, and no later call writes | A verdict that does the wrong thing, or a level that falls |
| 23 | #141: a write that lands after the settling read. The mount does not diverge, and the next point holds every change. The same on a store that answers 501, with the flag: after `Earlier` no `Put` is sent for that attempt, and the next `fsinfo` has the earlier root among its retained ones | A mount that takes itself for another writer, or a retained root that is lost |
| 24 | The same after a restart: the new mount diverges, and a third one loads the state | A late write that is lost without notice |
| 25 | An older `fsinfo` for a writable and a read-only mount: nothing is written, and the served epoch does not fall | A rollback that is accepted |
| 26 | Each row of the first table of §9 but the last, which ADR 0068 tests (its §14, 12), and the idle read of a writable mount. A read-only mount that finds level 2 in three reads, each with a higher epoch, moves three times and logs the warning once. A second idle read after `Older`: with `Older` again the mount stays in doubt, and with `Unchanged` the doubt ends. No transition is illegal | A reader that stops, or goes back, or an idle read that fires `SwapUnknown` in doubt |
| 27 | A `store.Store` whose `Delete` fails the test, under every test above | A `Delete` |
| 28 | `RootDirectory` for a free, damaged, newer and missing record 1, and for a file | A mount without a root |
| 37 | The requests of `Open`, in order and with their limits: for a success, and for each case of *Finding out what is there*. Each request in turn fails, or finds an ended context: the error of §7, and no other request. A bucket that does not exist, so that every request gives `store.ErrNotFound`, the `List` too. An `Open` that fails logs nothing | A guess after a failed read, advice to create a filesystem in a mistyped bucket, or a listing without a bound |
| 38 | Each reply of `PutIfMatch` with each result of the read, for a `Swap` and for a `Settle` after it: the errors of §8, exactly one of the five, what stands beside it, what `Info` gives, and the next `Swap`. The replies: an ETag, none, 412, 409, 404, 501 with and without the flag, another error that did and did not take effect | An error that says the wrong thing, or a base with the wrong ETag |
| 39 | The way with the flag: a point that is stored gives nil. Cut before and after each request, with a lost reply and a failure of the `Put`. The epochs and the attempts of all that was sent. No `Put` without the flag, and none after any verdict but `Unchanged` | A `Put` over another root |
| 40 | A context that ended before a `Swap`: no write, `ErrNotStored`, and `Known`. One that ends in the write: `ErrInDoubt`, and a later `Settle` with another context ends the doubt. A base with the last epoch: `ErrNoEpoch`. An `active` that is not valid, and `Swap` on a read-only `Volume`: `ErrInvalid`, and no write | A doubt without a cause, or one that never ends |
| 41 | The edges of `fsinfoStates`, compared with the table of §10, and the texts of the states and the events | A transition that nobody decided |
| 42 | `Info`, `Sealer` and `RefreshEvery` while a `Swap` waits for its reply: they return, with the old base. A `Refresh` that starts then sends no request before the `Swap` returned. A `Settle` that starts then waits for the `Swap` too. Of two calls of `Refresh` at once on a read-only mount, the second waits for the first. Calls of all methods at once, under the race detector | A lock that is held during a request, or a read beside an attempt |
| 43 | The idle read at one nanosecond before W/4, at W/4, after a clock that went back, after a failed read, and after a `Swap`. In doubt, each `Refresh` reads, with a clock that stands still. Each log line of §9, with its level and its fields, but for the refused event, which no store can cause. No line of the whole test run holds a byte string that §9 forbids | A mount that never looks, one that stays in doubt for hours, or a secret in the log |
| 44 | What each write that was sent holds: `change` from the caller and from the base, `time`, `label` and `active`, an `attempt` for each `Swap`, and a `writer` for each `Volume` | An attempt that says the wrong thing, or two that look the same |
| 52 | An `fsinfo` with a reservation, for a writable `Open`: the `*fsinfo.ReservedError` with the text of §7, no write and no line in the log. With a newer active root too: the `*inode.VersionError`. For a read-only `Open`: it succeeds, and logs the warning of §9 once, also if three later reads find a reservation. If only the first `Refresh` finds one, the warning comes there, and once | An older release that writes past a write cache, or a reader who does not know that changes are missing |
| 53 | Somebody else takes a reservation while a writable mount runs. Its next `Swap` gives `ErrDiverged`, and so do an idle read and a settling read. No later call writes. The error holds no `*fsinfo.ReservedError` | A mount that stays in doubt for good, since its reads refuse the reservation |
| 54 | The caller ends the context during an idle read, on a store that hangs until then: `Refresh` returns false and an error that matches `context.Canceled` and none of §8. No line is logged, `Info` is the same, the next `Refresh` reads at once, and the next `Swap` sends no read first. The same store that fails with the context alive: the Warn of §9. In doubt, a read that is cut off: `ErrInDoubt`, and the line for doubt. On a read-only mount, a read that is cut off in the same way: false, an error that matches `context.Canceled`, no line, and the same `Info`. The same store that fails there with the context alive: the Error of row 4 | A warning in the log for normal work, or a failure of the store that nobody sees |

**From part K8 of ADR 0070 on, properties 29 to 32 of ADR 0073 §19 replace what the tests here say of compression:** text 23 in test 16, in whose place
text 29 comes (property 30), the two rows from C1 below, what test 31 says of the warning, text 27 in test 46, and the warning in test 48. The tests come
back with the release that compresses.

**Cases that tests 16 to 20 must have.** Each comes from a review of the plan of P6, and names the wrong implementation that
it catches:

| Test | Case | The wrong implementation |
|---|---|---|
| 19 | Run 1 makes the key, and stores `strata-config`. Run 2 finishes with `--resume` and the same key. Run 1 gets text 18, which matches `ErrConfigStored`, and the filesystem opens with that key | One that says that the key of run 1 opens nothing |
| 20 | `errors.Is` with `ErrConfigStored` and with `ErrConfigTaken`, for each of the texts 12 to 22, as the table of §6 has them | One that sends the operator to `--resume` in an empty bucket, or to a new `strata-config` beside one that is there |
| 19 | Two runs, each with a key of its own. The one that stops gets text 12, which matches `ErrConfigTaken` and not `ErrConfigStored`. While there is no `fsinfo`, `--resume` with its key is refused with `policy.ErrKeyMismatch`. With one, text 7 comes first | One that advises `--resume` with the wrong key file |
| 20 | The flag, a 501, a `Put` of `strata-config` without a reply, and a read that finds nothing, or fails, or finds other bytes: text 15. A second run makes a filesystem, the `Put` lands, and `Open` fails. With the copy of `strata-config` put back, it opens. The same for `fsinfo` with text 21, after which `--resume` finishes the creation. After the late `Put`, a running mount that has stored at least one point gives `ErrOlder`. One that has stored none gives `ErrDiverged`, since the epochs are equal and the writer is another. A new `Open` gives epoch 1 | One that gives text 13 or 19, and so advises to make the second filesystem there |
| 19, 20 | Text 12 with and without ` and wrote nothing` | One that says that it wrote nothing after a `Put` |
| 19 | `fsinfo` gets no reply but lands, a mount stores a point, and then the read runs: text 18 | One that says that another run made the filesystem |
| 17 | The write of the first block fails, and a context that ended before each of the three writes: texts 13, 17 and 19, beside the error, and no write is sent after the end | One that gives a bare error of the block layer, without the bucket and the way on |
| 16 | `strata-config` and `fsinfo` appear between requests 1 and 3: text 11, and not the advice to restore `strata-config`. The same for a block in the listing | One that trusts the first read |
| 16 | `--resume` with another `--chunk-size`, and a bucket that is refused for another reason too: that reason, and not text 9. Alone, text 9 with both numbers in KiB | One that compares the chunk size first, or prints bytes |
| 16 | From part C1 of ADR 0073 §18. `--resume` with another `--compression`, in both modes and in both directions: text 23. With another `--chunk-size` too: text 9. In a bucket that is refused for another reason: that reason. With the word of `strata-config`, and with 0: accepted, also if that word is not the default | One that compares with the default, or takes the filesystem and ignores the flag |
| 16, 17 | From part C1. A creation with `Compression` 0, `none` and `deflate`, in both modes: `Run` gives the word that §6 says, and so does the `strata-config` that is stored. An invalid value that is not 0: the error of the constructor after `B: `, and no request | One with the wrong default |
| 18 | From part C2a of ADR 0073 §18: a start block with a block version that strata does not know: text 4, with and without `--resume`. From part C2b, which is not in v0.3: in a plain filesystem with `deflate`, a start block whose body holds another deflate stream than the one that `Seal` makes: it is a start block | One that calls it unreadable, or compares stored bytes |
| 16, 18 | A key that the listing gives at every run, and that no read finds: text 11 each time. The same for a start block that is gone before its fetch | One that says that the bucket changed, or that goes on without the object |
| 16, 18 | A foreign key before and after 2 start blocks: 0 and 2 fetches. A foreign key before a `b/` block, and after it: the first is named | One that names another key than the first |
| 16, 18 | `strata-config` is removed between request 1 and the listing, alone and beside a start block, with and without `--resume`: text 11 with `strata-config` | One that stores `fsinfo` in a bucket without `strata-config` |
| 16 | Without `strata-config`, 18 foreign keys that sort before `b/`, and a block under `b/` or `m/`: data without `strata-config`, after 6 or 7 requests. Without a block, the first foreign key after 6 | One that says that a lost filesystem is no strata filesystem |
| 16, 21 | From part K9d of ADR 0069. A bucket without `root` that holds `chunks/ab`, or `snapshots/00000000000000000003-ab.json.gz`, or both: the text of §7 for a key of format 2, with the first such key. `Open` in both kinds of mount and `JudgeCreation` with and without `Resume` give it, each with and without a `strata-config` that agrees. The requests are those for any other foreign object. With `root` too: the text for format 2. With `chunks.txt` or `snapshot/a`: the text for a foreign object | One that says that strata did not write the data of an old filesystem, or that advises to empty its bucket |
| 16, 21 | From part K9d too, for the same callers. `.DS_Store` beside `chunks/ab`, and beside `snapshots/00000000000000000003-ab.json.gz` alone: the text for a key of format 2, with that key and not `.DS_Store`. 17 foreign keys that sort before `chunks/ab`: the same. 18 such keys: the text for a foreign object, with the first of them. A foreign key before 2 start blocks, and `snapshots/a` behind them: `JudgeCreation` names `snapshots/a`, after no fetch. The last listing of `Open` asks for at most 18 keys, and the number of requests is as before | A file of the Finder that hides an old filesystem, one more request, or a listing without a limit |
| 16, 18, 37 | From part K9d too. Each request of `Open` and of `JudgeCreation` in turn, the fetch of a start block included, fails with an error that matches `store.ErrForbidden`: the text of §7, the error of the store, and the ending of ADR 0069 §20. The error still matches `store.ErrForbidden`. With an error that does not match it, and with `store.ErrNotFound`, there is no ending | One that gives the ending for every error, that leaves it out for a listing, or that loses the cause |
| 18 | The key `m/` and 64 zeros: text 4, and no fetch | One that gives an error of the block layer |

**The command**, in `cmd/strata`:

| # | Test | Finds |
|---|---|---|
| 29 | Every error of the command line in ADR 0062 §9 and here has status 2, and opens no bucket. A `--key-file` in the bucket's directory, in a directory below it, and in one that reaches it through a symbolic link: refused, and no file is made. In a directory beside it: accepted. `--compression` with another word: the text of §6. `parentDir`, as §12 says. A `--bucket` that leads to two directories: refused, and nothing is made in either | A late refusal, a key beside its data, or a filesystem over data that nobody looked at |
| 30 | `--chunk-size` 16384 and 16385 for a plain, 32768 and 32769 for an encrypted filesystem | A filesystem that nobody can mount |
| 31 | The output of §6 for both modes, with the owner of the root directory, and no byte of the key in it. The warning of ADR 0073 §6 stands on standard error exactly if §6 says that it is due, before the first write, and its text is exact. After a failed write of the key file, that file is gone. With `--generate-key`, the directory of the bucket cannot be made: the key file is still there, and the error names it with the texts of §6 | A key on the terminal, a short key file, or a key file that no message mentions |
| 32 | `S3://b`, `s3:/b`, `gs://b`, `http://h/b` and `FILE:///d` are refused by each command. `./s3:/b`, `/a:/b`, `a b:/c` and `file:///d` are paths | #189 |
| 33 | ADR 0062 §14, properties 9, 10 and 18 to 20, as the table there divides them among the tests. Property 21 is about a running mount: tests 25 and 26 have it | A refused bucket that gets a key file, or a swapped object that opens |
| 45 | KF1 to KF12 of ADR 0062 §8, each with its text and its order. A failed write, a failed sync of the file and one of the directory: the file is gone. Another file at the path at that moment stays. Mode 0600 under the umasks 0, 0077 and 0777. The content is judged by `strata create`, and not by a reader that gives no `judge` | A key file that nobody can use, one that others can read, or a removal of a file that is not strata's |
| 46 | The context ends before the judgement, after it, in the sync of the key file, and at the write of `strata-config`, of the first block and of `fsinfo`: the text, the status, what is left, and that the way on of §6 works. `SIGINT` to the process does the same. A failed write of the result: text 26, and the filesystem opens. A failed write of the warning: text 27, and nothing is made. A child process whose standard output, standard error, or both are a pipe that nobody reads | An interrupt that leaves half a key file, or an operator who does not know that the filesystem exists |
| 47 | Through `runMain`, `create` and `help` are unknown commands, with and without `-h`, and `strata --help` does not name `create`. ADR 0069 changes this test | A command that makes a filesystem which no release can mount |
| 48 | The help: the text of §6, the warning of ADR 0073 §6, and exactly the flags of §6 | A flag or a warning that nobody can find |

**The vectors.** `seq(a, n)` is ADR 0062 §14's.

V1 is a payload of 916 bytes: level 1, epoch 5, time 0x0102030405060708, `change` 9, W 86,400, K 16,
the label `host/1`, one retained root of epoch 4 and time 3. Both roots are F1 of ADR 0065 §15. I
wrote it by hand, and the session's programs confirm it. Every byte that is not listed is zero:

| Offset | Bytes in hex |
|---|---|
| 0 | `00 00 00 01` |
| 4 | `00 00 00 00 00 00 00 05` |
| 12 | `01 02 03 04 05 06 07 08` |
| 20 | `00 00 00 00 00 00 00 09` |
| 28 | `00 01 51 80` |
| 32 | `10 01 06 00` |
| 36 | `d0 d1 d2 d3 d4 d5 d6 d7 d8 d9 da db dc dd de df` |
| 52 | `e0 e1 e2 e3 e4 e5 e6 e7 e8 e9 ea eb ec ed ee ef` |
| 68 | `68 6f 73 74 2f 31` |
| 132 | the 256 bytes of F1 |
| 388 | 256 zero bytes |
| 644 | `00 00 00 00 00 00 00 04` |
| 652 | `00 00 00 00 00 00 00 03` |
| 660 | the 256 bytes of F1 |

V2 is a payload of level 2, which a release of level 1 must open read-only. It is V1 with these changes, and has
922 bytes:

| Offset | Bytes in hex | What it shows |
|---|---|---|
| 0 | `00 00 00 02` | The level |
| 35 | `01` | The byte `reservation` is skipped, so the `Reservation` is zero |
| 720 | `10` | The record of the retained root has version 1. `Version` is 1, and `File` is zero |
| 916 | `aa bb cc dd ee ff` | Added bytes are skipped |

`Decode` gives the epoch, the time, the writer, the attempt, the label and the active root of V1. With level 1 in
place of 2, each of the three other changes alone is refused.

V7 is a payload of level 1 with a reservation. It is V1 with these changes, and has 940 bytes:

| Offset | Bytes in hex | Field |
|---|---|---|
| 35 | `01` | `reservation` |
| 916 | `c0 c1 c2 c3 c4 c5 c6 c7 c8 c9 ca cb cc cd ce cf` | `id` |
| 932 | `00 00 00 00 00 00 00 02` | `since` |

`Decode` gives all that V1 gives, and a `Reservation` with that `ID` and with `Since` 2.

**The session computed these**, with two programs that share no code:

| Vector | What | Value |
|---|---|---|
| V1 | SHA-256 of the payload | `ae1b800838467cfa83701b65ef3d8310b1733eac98217c507544f2678a37814f` |
| V2 | SHA-256 of the payload | `6b08ac2735af65fb9fb0c93f749bd4545825aa09243a1825b43681aac2d25414` |
| V3 | The encrypted object of V1, for `K`, G2's object and `r` = `seq(0xc0, 32)`, of 1,036 bytes: its SHA-256 | `1497369b1b6f70d8803e92d7bcb7e079a98cd843d8e0550a148c99cd3a240d2c` |
| V3, tag | The last 16 bytes of that object | `8782efb32e65d30eb6b4c8c1c7c434fd` |
| V4 | The plain object of V1, for G3's object, of 1,020 bytes: its SHA-256 | `08b200f1c7d73705f11bcb92b88f686ef70f05ff3dad6a31e484ed9529f24bce` |
| V4, digest | The last 32 bytes of that object | `751daaa9ad3f2f0007c4242fdb4fb159a2d889ddecb357144d2dbe010bf65dae` |
| V5 | The filesystem id for `id` = `seq(0xa0, 32)` | `2456824fadd2b110` |
| V6, plain | The first inode-file block with R1 of ADR 0065 as record 1: its name | `89ae71d9115d5b506900407815f1245ec8f44eed33b3d1b3cad7741be6f32159` |
| V6, encrypted | The same block: its name | `d59d2d9c15bfe3ea9665a36ec9bf2b8de83ff668d75f05c7008d9a2113d77a43` |

The session computed V1, V2, V5 and V6 on 2026-12-24. One program is in Python, with its own AES and GHASH, and one in Go with
the standard library. They agree.

**V3 and V4 are from 2026-12-25.** The header of an `fsinfo` holds the SHA-256 of the configuration object, and ADR 0073 adds a
line to that object. So V3 and V4 changed. G2 and G3 now have `compression none`. The other inputs and the lengths are as they
were. The session computed the four values with two programs that share no code, one in JavaScript with OpenSSL, and one in Python
with its own AES and GHASH. They agree. Both first gave the old V1, V3 and V4, from the objects without the `compression` line.

**Part C1 of ADR 0073 §18** brought the line into the code. It is on `main` since 2026-12-25 (#306), and the tests in
`internal/seal/fsinfo_vectors_test.go` pin the four values above. V1, V2, V5 and V6 stand, since none of them depends on the
configuration object but for `id`.

**V7 is from 2026-12-27.** The SHA-256 of its 940 bytes is `61a775915418652bca08150559edb002946f9e82e73597fb449f3af17d8584d1`. The
session computed it from the bytes of V1 in `internal/fsinfo/vectors_test.go`, with the changes above. Those bytes of V1 gave the
SHA-256 of the table.

**`active` of V6**, in both modes. Every byte that is not listed is zero:

| Offset in the record | Bytes in hex | Field |
|---|---|---|
| 8 | `01 00` | `type` |
| 20 | `00 00 00 00 00 01 00 00` | `size` |
| 28 | `00 00 00 00 00 01 00 00` | `used` |
| 64 | the name of the block | `root` |
| 148 | `00 00 00 00 00 00 00 01` | *inodes* |
| 156 | `00 00 00 00 00 00 00 00` | *bytes* |

### 14. The parts

| # | What | For | Needs | Tests |
|---|---|---|---|---|
| P1 | `seal.ErrNewer`; the record version, in `internal/inode`; `RuleVersion`, in `internal/tree` and `internal/dir` | `coder` | the revisions of ADRs 0064, 0065 and 0066 | 1 to 4, 34 to 36 |
| P2 | The upper length and `FilesystemID`, in `internal/seal` | `coder` | V3 to V5 | 14, 15 |
| P3 | `internal/fsinfo` | `coder` | P1, V1 and V2 | 5 to 13 |
| P4 | `docs/tla/FsinfoSwap.tla` and its configurations | `architect` | | the model checks |
| P5a | `internal/volume`, the read-only half: `Open`, `RootDirectory`, `Sealer`, `Info`, `RefreshEvery`, and `Refresh` of a read-only mount | `coder` | P1 to P3 | 21, 28, 37, and what 25, 26 and 27 say of `Open` and of a read-only mount |
| P5b | `internal/volume`, the writable half: the machine, `Swap`, `Settle`, and `Refresh` of a writable mount | `coder` | P4, P5a | 22 to 24, 38 to 44, and the rest of 25 to 27 |
| P6a | `internal/volume`: `JudgeCreation`, and the start block, both made and judged | `coder` | P5b, V6 | 16 without `Run`, 18, and V6 of 17 |
| P6b | `internal/volume`: `(*Creation).Run` | `coder` | P6a | 19, 20, and the rest of 16 and 17 |
| P7 | `strata create` in `cmd/strata`, with the key file, not yet in the list of commands | `coder` | P6b, and part C1 of ADR 0073 §18 | 29 to 31, 33, 45 to 48 |
| P8 | #189 in `parseBucketSpec` | `junior-coder` | | 32 |
| F2 | The reservation, in `internal/fsinfo` and `internal/volume` | `coder` | the change of this ADR for ADR 0074, V7 | 5 with V7, 8, 49 to 53 |
| F3 | The trace pass of `FsinfoSwap.tla` against the code of F2 | `architect` | F2 | the model checks |

- **Test 54 belongs to no part here.** It comes with the caller of `Refresh`, in part P6c of ADR 0068 §16.
- **F2 and F3 are parts of ADR 0074 §7.** F1 there is the change of this ADR and of the model. All three are on one branch and in
  one pull request, since the behaviour of a traced protocol changes (ADR 0013 §8). They come before any release writes format 3.
- **F2 changes tests that exist:** those of the byte at offset 35 at level 1, those of the bytes after the retained roots at level 1,
  and the one of the largest payload. At level 1 that has 18,076 bytes in place of 18,052, and 47,340 more fill the object.
- P1, P2, P4 and P8 can run at the same time. They share no file. In `internal/seal`, P1 changes `seal.go`, and
  P2 changes `fsinfo.go` and `config.go`.
- P3 waits for P1, since it returns the version of a newer record.
- **P5 has two parts.** Between them, `Refresh` of a writable `Volume` returns `ErrInvalid`, and `Swap` and `Settle` do not
  exist. Nothing uses the package yet.
- **After the code of P5b is committed, `architect` writes the rows of `FsinfoSwap`** in `docs/tla/trace.tsv` for all but the
  creation, and the `Checked against` line of the module with that commit. The rows of the creation follow P6b.
- **P6 has two parts.** Between them, a `*Creation` has no `Run`. No test pins the bytes of a `strata-config`, since ADR 0073
  adds a line to it.
- **P7 is one part.** The key file has no user before the command, and the tests of the command need both. The code is in new
  files of `cmd/strata`: `create.go`, `keyfile.go`, and one file for each answer to who owns a file, `keyfile_unix.go` and
  `keyfile_other.go`. The commands of ADR 0070 and the mount use the key file later.
- **P7 needs only C1**, which has the line, the default and text 23. It does not wait for the later parts, which change the bodies.
  `create` joins the list of commands only with ADR 0069, and that is after C2a. So no user can make a filesystem without the
  version byte.
- **The other parts of ADR 0073, C2b and C3, come with the next release**, by the owner's decision of 2026-12-29. Before that day they came before the tag
  of v0.3.
- **What must hold before the tag** is in ADR 0073 §18: the audit has judged the first byte of an encrypted block, and creation gives `compression none`
  alone. An encrypted filesystem that a build from `main` makes before that audit can be lost, if the audit changes the bytes.
- **P7 has the texts about the key file** (§6). The help of `--allow-unconditional-root` says that a write that got no reply can
  still land, that it can replace a later `strata-config` or `fsinfo`, and that a saved copy of `strata-config` repairs the first.
- **P1 changes tests that exist:**
  - Those of `internal/tree` and `internal/dir` say that the error of every rule matches `ErrMalformed`. For
    `RuleVersion` that is no longer so.
  - In `internal/inode`, bits 12 to 15 of `flags` in `TestJudgeSingleBits`, and the `FileZero` bytes of
    `TestDecodeFileRules` that hold these bits, now give a `*VersionError`.
  - In `TestStateString` of `internal/inode`, the value 4 is `Newer`.
  - In `internal/inode`, the helper `checkJudge` of `FuzzJudge` and `TestJudgeOfChangedRecords` gets a case for
    `StateNewer`: a `*VersionError` that matches `seal.ErrNewer` and not `ErrDamaged`, and every step is illegal.
  - The helper `checkDecodeFile` of `FuzzDecodeFile` and `TestDecodeFileOfChangedRecords` also accepts a
    `*VersionError`, with `File` true and the zero `FileRecord`.
  - `TestNodeAsABlock` accepts `StateDamaged` or `StateNewer`. Test 19 of ADR 0065 §15 asks only that no record is
    used or free.
- **A user sees P8 at once**, so it gets its `CHANGES` line with its pull request. Nothing else is
  visible before the cutover (ADR 0069), which adds `create` to the list of commands. Before that, no
  release could mount what `strata create` makes.

### 15. Documents

- **`docs/DESIGN.md`**: §3 has the limit of `fsinfo`, the level and the payload. §4 has the version of a record
  and what is newer. §5 has `Earlier`, `Older` and a raised level. §6 has the snapshot table by
  reference. §8 names the retained roots, and its safety rule 3 covers what is newer. §15 and §16 follow.
- **`docs/vocabulary.md`** gains V14 for the machine of §10, and `Newer` in V13, with parts P1 and P5b.
  The names of `FsinfoSwap.tla` come with P4 (ADR 0013 §5).
- **`exemptions.md`** has E19 and E20.
- **The ADRs that *Revisions* names** are revised.
- **`CHANGES` and the README** gain nothing now.

## The owner's decisions

On 2026-12-24 the session put four questions to the owner, with the recommendations of the text before this
one. The owner answered in one message. None of the four is open. Two additions of the session are not confirmed yet
(*What the session added*). O5 and O6 are later questions, of 2026-12-25.

### O1. What an older strata may still do with a newer filesystem

**The question.** Must an older strata always refuse, or may it still read?

**The answer:**

> Older version may try to read but only in read only mode. It must be clear that there might be some data that older version cannot read properly.

**What follows:** the read-only mount and its warning (§1), and an error in place of wrong data (§3).

### O2. Something new in a bucket without a new format

**The question.** ADR 0045 §2 makes everything new in a bucket a new format. May something new also
come in another way, from v0.3 on?

**The answer:**

> There must be atomic, monotonic way to raise the filesystem level. Once the level has been raised, it cannot be lowered. When it's raised, older clients MUST access it read only. Compatible clients MUST write new data in the new format. Newer clients MUST support older formats.

**What follows:** one level in place of the list of features that this ADR had proposed (§1, §2), and a new promise in ADR
0045 (*Revisions*). "New data in the new format" is taken literally, and the session told the owner so (§1).

### O3. Where the list of snapshots is kept

**The question.** Is the list inside `fsinfo`, or beside it? The recommendation was beside it, "so each save writes
about 5 KB however many snapshots there are".

**The answer:** "3. and 4. follow your recommendation".

**What follows:** §5. Saving stays as fast with 1,000 snapshots as with none. Making a snapshot stores one or two
small objects more.

### O4. Nothing is reserved for four later functions

**The question.** Should v0.3 already have a place for replication, rollback, the Windows style and Object
Lock? The recommendation was no.

**The answer:** "3. and 4. follow your recommendation".

**What follows:** §2. Each comes with a later level. A filesystem that v0.3 made has the Unix style. To get the Windows
style, a user makes a new filesystem and copies.

### O5. A long key in a message

**The question**, of 2026-12-25: "May strata cut an object name longer than 1,024 bytes in an error message?" The session gave
the reason. S3 allows no longer name, so only a faulty or hostile store sends one, and it could flood the log. It also
reminded the owner that they had confirmed whole names on 2026-12-09 (ADR 0039, Assumption 6).

**The answer:** "Yes, cut it".

**What follows:** the rule for a long key in §7, which §6 uses too. That exactly the first 1,024 bytes stay, and that `...`
stands after the closing quote, is my judgement. The answer covers nothing else: Assumption 35 is still not confirmed.

### O6. The first format carries the reservation of a write cache

**The question**, of 2026-12-25: "Should the new bucket format include the write cache reservation from the start, before v0.3 is
released?" ADR 0074 has the same decision as its O4.

**The answer:** "Yes, now (Recommended)".

**What follows:** the reservation of §4, and what v0.3 does with it (§7, §9). This differs from O4, by which nothing is reserved for
four later functions. Each of those can come with a later level, since an older release then only reads. A write cache could too. But
v0.3 could then no longer write to such a filesystem, also not after the cache is gone, since a level never falls. The rules of the
reservation are known now, and v0.3 has to act on them. The question did not name the layout, which is my judgement (ADR 0074,
Assumption 3).

### What the session added

On 2026-12-24 the session told the owner about two additions of its own to the owner's rules. It asked the owner to say
if they see it differently. Until now the owner has neither objected nor confirmed:

- raising the level takes a command of the operator (§1);
- what an older release cannot read gives an error, and never wrong data (§3).

### What the session also named

The session's message said that an acceptance also covers two smaller points. The owner did not object,
and did not name them. Both stay:

- the 16 retained roots are beside the active one, and not with it (§4);
- the largest `--chunk-size` of an encrypted filesystem is 32 MiB (§6).

## What others left to this ADR

| Duty | From | Here |
|---|---|---|
| The codec with K, W, the change counter and the snapshot table | 0061 §7, §9 | §4, §5 |
| Carry the entries of a snapshot table, or refuse | 0061 §7 | §5: carry |
| Fix the table's encoding | 0061 §7 | §5: a reference. The table is v0.4's |
| The one-read load, the opt-in, the failed swap | 0061 §9 | §7, §8 |
| `strata create`, and a creation that was cut short | 0061 §5, §9; 0062 §9 | §6 |
| The text for format 2 | 0061 §5 | §7 |
| The read-only refresh | 0061 §7, §9 | §9 |
| The writer id and the attempt nonce, #141 | 0061 §9; 0022, Assumption 30 | §4, §8 |
| The upper length of `fsinfo`, and the bounds of its decoder | 0062 §5; 0063 §5 | §4 |
| How a running mount compares epochs | 0062, R4 and §11 | §8, §9 |
| Whether creation is a machine | 0062 §10 | §10: exempt |
| A store without conditional writes | 0062 | §6, §8 |
| A finer listing | 0062, Assumption 20 | §6 |
| Creation in TLA+ | 0062 §15 | §11 |
| The code that seals `fsinfo` without the block layer | 0063 §1 | §12 |
| Required features, or another way to keep an old writer away | 0061; 0064 §3; 0062, header and §6 | §1: the level |
| The inode file's own record for each root; the counter; record 1 with `btime`; the fsid | 0065 §3, §16 | §4, §6, §7 |
| The four points about `attrs` and `flags` | 0065 §13, §16 | §2 |
| Refuse another order of names, and mark it | 0066 §7, §14 | §2, §3 |
| The record version and its four parts | 0066 §13, O4 | §1, §3 |
| A place for `restoredFrom`, a replica, the lock and the style | #247, #266, #268, #279 | §2 |
| `docs/DESIGN.md` §4 and §15 say "ADR 0067, not yet written" | DESIGN.md | done |

## What the later ADRs must do

| ADR | Duty |
|---|---|
| 0068 | Call `Swap` only after every `Store` has returned nil. Run `Swap`, `Settle` and `Refresh` one at a time, under the lock that orders points. Call `Refresh` every `RefreshEvery` on both kinds of mount, also in doubt (§9). In doubt, call `Settle` before the next point is made. When a doubt ends by any of the three, `Info().Active` says if the point in doubt is stored (§8), and only then are its calls answered. Diverge on `ErrDiverged`. `Volume` has then logged why, the level included (§9). After `Earlier`, make the next tree from a root whose blocks are stored, with every change since that root. After a `Refresh` of a read-only mount that reports a new root, call `RootDirectory` on it before the read view moves. If that fails, keep the old view, log at `Error`, and try again at the next refresh, also if `Refresh` then reports no new root. Test that with a record 1 that is newer, one that is damaged and one that is missing (§9). Judge a freed number (ADR 0065 §6) against every `fsinfo` that can be in the bucket, a late attempt included. `ConsistencyPoint.tla` takes the swap as §11 says |
| 0069 | Add `create` to the list of commands. Remove the flags that move to it from the mount: `--chunk-size`, `--uid`, `--gid`. `BREAKING:` lines. The README: creation, `--resume`, the copy from format 2 which §7's text points to, and the promise of ADR 0045 with levels. Map every error that matches `seal.ErrNewer` to `vfs.ErrIO`, and log one record that names the version, under the limit of ADR 0055. Never fall back to a part of a newer record, its mode bits included. A test that serves a filesystem with a newer file, a newer directory and a newer leaf |
| 0070 | `info` shows the level, W, K and the retained roots, and says of a newer root that it cannot be read. Both commands show the warning of §1. `verify` follows §9. It names what is newer as not checked, and never as damage, and the snapshot table too. Its exit status must not say that all is well then. Its rewind, if it gets one, keeps `change`, the level and the epoch rule. Both commands show a reservation, with the warning of §9. A rewind refuses a filesystem that has one, as a writable mount does (§7) |
| 0073 | *Settled* in its §3, §5 to §7, §14 and §19. Parts C1 and C2a are built. C2b and C3 come with the next release. The compression line, `CreateOptions`, `seal.Config`, and the warning. An unknown block version gives an error that matches `seal.ErrNewer`, and neither `seal.ErrCorrupt` nor `block.ErrDamaged`, unless only the first byte is wrong. A later method is a new block version with a new level, and no new value in `strata-config`, by the owner's decision of 2026-12-25. A later block version obeys the three rules of §3: the place of the version byte, the longest body, and a rest that is not that of a sound earlier one |
| v0.4 | The format of the snapshot table, and whether snapshots need a new level (§5). Mark the active root, each retained root and the table (§5). Decide if a sweep needs a new level (#111). There is one known reason: a running v0.3 writer does not upload a block that it knows (ADR 0061 §4), also if a sweep has deleted it since. So without another fence, the level must be raised before the first delete. A sweep that meets anything newer deletes nothing |
| The first release that knows level 2 | The command that raises the level, by §1, with the state rule and the policy rule of ADR 0018. The ADR of that level, by the rules of §1. If the level changes anything that leads to record 1 (§1, *What follows for an older release*), that ADR puts to the owner that an older release then loses the read-only mount too (§1). If the level has a new block version, that ADR says how it meets the three rules of §3, and whether a writer avoids replacing a body of an old block version (§1). Tests with a filesystem that holds data of both levels |

## Revisions

These texts changed on 2026-12-24, when this ADR was accepted. A row that is marked with a part, such as "with part P1",
came later, with that part of §14. A row that is marked with a date came on that date. Each of those ADRs has a dated note
that names the places. No quotation of the owner changed. An older dated note is history, so none was changed either.

| Where | New text |
|---|---|
| 0013 §1, *The redesign* | Add: "ADR 0067 §11 adds `FsinfoSwap.tla`, which comes first. It models a request that takes effect after its call returned, which §4 leaves out." |
| 0036 §3, the table of `openStore`, row `localDir` and false | Add: "For format 3, a mount uses `store.OpenLocal` here too, and only `strata create` makes a directory (ADR 0067 §7)." |
| 0036 §3, the table of a local `-bucket`, row "does not exist", *Writable* | Add: "For format 3: refused, and nothing is created (ADR 0067 §7)." |
| 0045 §1, second bullet | "**Unknown formats are refused.** A change to the bucket format gets a new version number, or from format 3 on a new level (ADR 0067 §1). A release that does not know a bucket's format refuses it, and writes nothing to it. A release that does not know the level of a filesystem can at most read it, and says so." |
| 0045 §1, a new third bullet | "**From format 3 on, a later release supports what an earlier one wrote.** It reads every level from 1, also mixed in one filesystem. It writes at the level that the filesystem has. Only a command of the operator raises the level, and nothing lowers it (ADR 0067 §1)." |
| 0045 §1, "Nothing else is promised. In particular, …" | "Nothing else is promised. In particular, there is no promise that a later release reads format 2, or that a flag keeps its name, its meaning or its default." The words stay. Add: "The owner's rule of 2026-12-24 is in ADR 0067." |
| 0045 §2, first bullet | "**In format 2, any change to what a bucket holds is a change of format**, an optional field included. … *(the reason stays)* **From format 3 on, a change can come with a new level** (ADR 0067 §1). An older release then only reads. A change that it would misread carries a new version, which it refuses. Any other change to what a bucket holds is still a change of format." |
| 0045, *Consequences*, first and third bullet | "The project can change the flags in any release, and the format too, as long as every later release still reads format 3." and "A new field needs a new format version, or from format 3 on a new level." |
| 0045, *Consequences*, second bullet | "A later release may not mount a bucket of format 2. From format 3 on, every later release reads it (ADR 0067 §1)." in place of "A later release may not mount the bucket." |
| 0061 §5, the bullet on a cut creation | "ADR 0067 §6 settles a bucket in which `strata create` was cut short." |
| 0061 §5, the table, row "format 3: `fsinfo` of version 3" | Add to "mounts" and "read": "if it also passes ADR 0067 §7, steps 7 to 9" |
| 0061 §7, K | "`fsinfo` holds the active root and the 16 committed roots before it, each as its 256-byte root inode with its epoch. v0.3 writes them: every consistency point adds the root that was active, and drops the oldest (ADR 0067 §4)." The rest of the bullet stays |
| 0061 §7, the snapshot table | "Every `fsinfo` holds a reference to a table of named snapshots, which is empty in v0.3. A v0.3 binary copies the reference unchanged (ADR 0067 §5)." |
| 0061 §7, first paragraph | "ADR 0045 §2 makes any new field a change of format" becomes "Before ADR 0067, ADR 0045 §2 made any new field a change of format" |
| 0061 §7, *What format 3 does not promise* | Add: "ADR 0067 §1 lets v0.4 add such a field with a new level, and without a copy." |
| 0061 §9, row 0067 | Add: "the spec `FsinfoSwap.tla`" |
| 0061, a new note in the header, on the first one of 2026-12-23: "That holds only if ADR 0067 adds a field of required features" | "That holds, with a new level (ADR 0067 §1)." The old note stays |
| 0061, *What this does not decide*, the bullet on a field that fences older writers | "**Whether `fsinfo` needs a field that fences older writers.** ADR 0067 §1 decides it: the level." |
| 0061, *Consequences*, the bullet on what v0.4 can add | "v0.4 can add snapshots and the sweeper to format 3 without a new format. A field that the sweeper ADR needs comes with a new level (ADR 0067 §1)." |
| 0061, *Consequences*, the last bullet | "Hard to change later: W, once readers rely on it; the 256 bytes of the reference to the snapshot table (ADR 0067 §5); the version number 3." |
| 0062, a new note in the header, on the same sentence in the note of 2026-12-23 | "That holds, with a new level (ADR 0067 §1)." The old note stays |
| 0062 §5, last paragraph | "The upper limit is 65,536 bytes (ADR 0067 §4)." |
| 0062 §6, the bullet on a chunker | Add: "with a new level (ADR 0067 §2)" |
| 0062 §7, the row of a fork | "**Nothing** stops a new mount. A running mount refuses it if its epoch is lower, and a writable one then stays in doubt and writes nothing. Otherwise a writable one diverges at its next swap (§11; ADR 0067 §8)" |
| 0062 §8, `--generate-key`, step 3 | Add: "If the write or the sync returns an error, strata removes the file that it made." |
| 0062 §9, the table of steps 5 and 6, row "passes §5" | "**mounts**, if it also passes ADR 0067 §7, steps 7 to 9" |
| 0062 §9, the same table, row "nothing" | "refused: the creation was interrupted, and `strata create --resume` finishes it, or the object was copied from another filesystem (ADR 0067 §7)" |
| 0062 §9, the table of `strata create` | Add below it: "ADR 0067 §6 adds rows for a bucket that also holds start blocks, and pins the texts." The rows and both ways on stay |
| 0062 §9, the errors of the command line | Add: "a `--key-file` inside the directory of a local bucket (ADR 0067 §6)" |
| 0062 §11, *Roll back a new mount* | From "On a store with conditional writes" to "and the mount diverges (ADR 0022 §3)": "On a store with conditional writes, a running writable mount also notices at its next swap. The ETag differs, so the store refuses the swap. One read then shows an epoch below its own. The mount stays in doubt and writes nothing (ADR 0067 §8)." |
| 0062 §11, *Put in a fork*, last sentence | "A running writable mount diverges at its next swap. If the epoch of the fork is below its own, it stays in doubt and writes nothing (ADR 0067 §8)." |
| 0062 §12, table. The number for level 1 changed again on 2026-12-25, with the reservation | "*n* is at most 18,076 at level 1, and at most 65,416 at a later one (ADR 0067 §4)" |
| 0062 §13, invariant 11, the list of cases, with part P2 | Add at its end: "and a payload of `SealFsinfo` that would give an object above `MaxFsinfoObject` (ADR 0067 §4)" |
| 0062, *What this does not decide*, the payload | "whether it has required features" becomes "how a later release adds to it" |
| 0062, *What this does not decide*, the payload, on 2026-12-25 | "its size limit" goes from the list, and this is added: "The limit on the size of the whole object is in §5." |
| 0063 §2, the bullet on an `Open` that fails without `seal.ErrCorrupt` | "It is a fault of this process, or, if it matches `seal.ErrNewer`, a body in a form that this release does not know (ADR 0067 §3). The layer logs neither. ADR 0069 logs the second." What a fault of this process is, and that nothing is cached or offered, stays. ADR 0073 changed one point on 2026-12-25: the second now fires `VerifyFailed`. Since 2026-12-29 that text says *block version* and not *form* |
| 0063 §5, the sentence on `fsinfo` after the rules | "`fsinfo` is not a block. It is at most 65,536 bytes, and ADR 0067 §4 keeps rules 1 and 2 for it." |
| 0064 §1, *Room for growth* | "Another value needs a new version of the node and a new level (ADR 0067 §1, §3). A reader refuses a version that it does not know, and does not call it damage." |
| 0064 §3, from "This ADR strongly recommends" to "without a new format" | "**A chunker of its own needs a new level** (ADR 0067 §1, §2). An old release can then read the filesystem, and cannot write to it. A user who wants the new chunker raises the level, and files change as they are written." |
| 0064 §8, the row `RuleVersion` | Add: "This is not damage (ADR 0067 §3). A later version keeps the rules `RuleLength` and `RuleMagic`" |
| 0064 §9, *The cap cannot be raised later* | "It reads that object before `fsinfo`, so a new level would not help." |
| 0064 §9, *What a user with a larger chunk must do* | "or encrypted, with 32768 or less (ADR 0067 §6)" in place of "or encrypted" |
| 0064 §12, the type `MalformedError` | The field `Version uint8`. "For `RuleVersion` the error wraps `seal.ErrNewer` and not `ErrMalformed`, and its text is that of ADR 0067 §3." The comment of `ErrMalformed` and the bullet on the texts leave that rule out. The table of statuses gains `seal.ErrNewer`: `vfs.ErrIO` |
| 0064, *The test surface*, the row `MalformedError` | "`errors.Is(err, ErrMalformed)` holds for every rule but `RuleVersion`, whose error matches `seal.ErrNewer` in its place" |
| 0064, *Context*, "The field of required features is not decided (§3)" | "ADR 0067 §1 decides how a later release can add to format 3." |
| 0064 §15, *Which chunker?*; the bullets on ADRs 0061 and 0062; Assumption 25; the duty of ADR 0067 | "a new level (ADR 0067 §1)" in place of the field of required features. Assumption 25 keeps that this ADR recommended the field, and adds the owner's decision. The duty is marked *Done* |
| 0064, *Now hard to change*, from "Each needs a new format number" | "Each but the cap needs a new version of what holds it, and a new level (ADR 0067 §1, §3). The cap needs a new format number:" |
| 0065, *Context*, "Any change of what a bucket holds is a new format" | "Whether `fsinfo` gets a field of required features is ADR 0067's question" becomes "ADR 0067 §1 adds another way, a new level". "Nothing here assumes it" stays |
| 0065 §16, the row 0067 | Add: "*Done* in ADR 0067 §1 to §4, §6 and §7" |
| 0065 §2, the row of byte 60 | "`version`, `flags`": "`version`, the upper 4 bits: 0. `flags`, the other 12 bits, reserved: 0" |
| 0065 §2, before the rules | "A record that is not all zero is first judged by its version (ADR 0067 §3). Only version 0 comes to the rules below." |
| 0065 §2, "A free record is 256 zero bytes" | "Every other content is a used record, a damaged one, or one of a version that strata does not know." |
| 0065 §2, *An inode-file block has no magic and no version*, second bullet | "The version is that of the bucket, in `strata-config` and `fsinfo`, and each record has one of its own (ADR 0067 §3)." |
| 0065 §3, `FileZero` | "the 12 bits of `flags`", and "Zero. The version is judged first (ADR 0067 §3)" |
| 0065 §5, *What a call answers*, the row of a damaged record | "Its record is damaged, or of a version that strata does not know, or its block cannot be fetched: `vfs.ErrIO`". Later, ADRs 0068 and 0069 gave `vfs.ErrJukebox` if the store failed |
| 0065 §6 | "**`Damaged` and `Newer` have no edge.** So no call overwrites or frees a damaged record, or one of a version that strata does not know." |
| 0065 §12, before the Go block | Add: "ADR 0067 §12 adds `StateNewer`, which prints `Newer`, and `*VersionError`. Where this section says that `Judge`, a step, `DecodeFile` or `Edit` reports a damaged record with a `*RecordError`, a record of a version that strata does not know gives a `*VersionError` in the same place. `Edit` returns the error of the lowest such number of either sort." |
| 0065 §12, `Edit`, the list of the cases of `ErrInvalid` | "`Judge` calls a new `Raw` damaged or newer;" |
| 0065 §12, *Errors for the backend* | A new row: "`*VersionError`: `vfs.ErrIO`, the bucket". The last row begins "`ErrInvalid`, and `fsm.ErrIllegal` without `ErrDamaged` or a `*VersionError`" |
| 0065 §12, *The early stop* | `seal.ErrNewer` beside `block.ErrMissing`, `block.ErrDamaged` and `tree.ErrMalformed` |
| 0065 §13, O1, after the list of what the reservation buys | Add: "ADR 0067 §1 to §3 settle the four points. A level that gives `attrs` or `flags` a meaning defines a new version of the record. Every record that a point stores after the raise has that version." The list stays, as the record of what was open |
| 0065 §13, *The other unused bits* | "A later release can use them in a new version of the record." |
| 0065 §13, *A version in `flags`* | Add: "ADR 0067 §3 does so, and §2 has the field." |
| 0065 §15, test 4 | Add: "The upper 4 bits of byte 60 give a `*VersionError`" |
| 0065, Assumption 17 | "**12 flags are enough**, and no meaning is given to any of them (§2). They were 16 until ADR 0067 §3 took the upper 4 bits for the version." |
| 0065, *Consequences*, the bullet on a place for attributes | "Every record has a place for attributes, which a later release can use with a new level (ADR 0067 §1, §2)." |
| 0066 §5, a listing with attributes | "whose record is damaged or newer, or cannot be fetched" |
| 0066 §7 | "ADR 0067 §2 and §3 have the mark: a level, a field, and a new version of each directory's record. v0.3 cannot mount such a filesystem, not even read-only." And "ADR 0067 provides the refusal" in place of "must provide" |
| 0066 §8, *Lost* | "*Lost* means missing, damaged, or of a version that strata does not know (ADR 0067 §3)." The next sentence stays |
| 0066 §9, the row `RuleVersion` | Add: "This is not damage (ADR 0067 §3). A later version keeps the rules `RuleLength` and `RuleMagic`" |
| 0066 §9, *An entry and its record*, the row of a damaged record | "Is damaged or newer, or cannot be fetched" |
| 0066 §9, the calls on a damaged or missing block | "if a block of the directory is damaged or missing, or of a version that strata does not know". The sentence after the table begins "So such a block never looks like" |
| 0066 §11, `ErrMalformed`, `MalformedError` and `LostError` | The field `Version uint8`. "For RuleVersion it wraps seal.ErrNewer and not ErrMalformed, and its text is that of ADR 0067 §3." And "blocks that are missing or damaged, or of a version that strata does not know. Such a block gives an error that matches block.ErrMissing, block.ErrDamaged, ErrMalformed or seal.ErrNewer." |
| 0066 §11, *What `Splice` does with a lost block*, with part P1 | "If some are missing, damaged or of a version that strata does not know (ADR 0067 §3), it still fetches the others of that level" in place of "If some are missing or damaged, …" |
| 0066 §11, *`Check` judges the list too*, with part P1 | A new second bullet: "a block that does not decode as what the new tree says of it, also one of a version that strata does not know (ADR 0067 §3). strata made the list, so this is its own fault, and says nothing about the bucket. ADR 0064 §12 has the same rule for the tree of a file;" |
| 0066 §13, O1, after "The size cannot be changed later without a new format." | Add, as a later note: "A smaller size later needs a new version of the blocks and a new level (ADR 0067 §1, §3). A larger one would break the limit on the length of a body that ADR 0067 §3 sets for every later version." The old sentence stays, since it is in the text of the owner's decision |
| 0066 §13, O4, "Only a change of the record's own layout takes a new version. A new flag, or a new meaning of `attrs`, needs only a required feature in `fsinfo`" | "A change of the record's own layout takes a new version. A new flag, or a new meaning of `attrs`, also takes a new version, since an older release must not misread the record (ADR 0067 §3)." |
| 0066 §13, O4, *How an upgrade would go*, step 1 | "The operator raises the level of the filesystem before the first new record is stored (ADR 0067 §1). An older release can then at most read." |
| 0066 §13, O4, step 4 | "Old records can stay for good, in snapshots too. Every later release keeps the code that reads them (ADR 0067 §1)." |
| 0066 §13, O4, *What it cannot do*, "Go back" | "After step 1, no older release can write to the filesystem." |
| 0066 §13, O4, "Change a snapshot or a retained root" | "So the old code stays until the last old one is gone" becomes "So the old code stays" |
| 0066 §13, O4, *The decision*, first bullet | Add: "The owner's rules of 2026-12-24 put one level in its place (ADR 0067 §1)." |
| 0066 §13, O4, *The decision*, "no older release can mount a filesystem after an upgrade" | Add: "ADR 0067 §1 now lets an older release mount it read-only, as long as it can read record 1." |
| 0066 §13, O4, the last paragraph, "Until ADR 0067 decides the details, …" | "ADR 0067 §3 has the details, and leaves 12 bits for `flags`." |
| 0066, *What this does not decide*, the bullet on two versions of the format | "ADR 0067 §1 to §3 has them." |
| 0022, Assumption 30 | Add: "ADR 0067 §8 settles this for format 3 within one mount." |
| 0036 §1, the last paragraph | Add: "ADR 0067 §6 replaces this: such a spec is refused." |
| 0036, *What this does not decide*, the bullet on a spec in another scheme | Add: "ADR 0067 §6 now refuses `S3://b`, `s3:/b` and `gs://b`, for every command and whatever the format of the bucket." |
| 0039 §1, after the table | Add: "ADR 0067 §6 replaces the implicit creation for format 3." |
| 0039, Assumption 6, on 2026-12-25 | Add: "For the commands of format 3, a longer key is cut, which the owner decided on 2026-12-25. ADR 0067 §7 says how. The code of format 2 still quotes the whole key." |

## Assumptions

Each is my judgement, unless it says that it is the session's. The owner's decisions are above.

1. **4 bytes for the level, at offset 0** (§1, §4). Nothing in the payload can come before it, and no other
   field had to move.
2. **Only an operator's command raises the level, and a new release mounts an older level writable** (§1). Both are the
   session's. It told the owner about the first (*What the session added*). A raise at the first mount would lock out the
   older release without a question.
3. **"Cannot read properly" means an error, never wrong data** (§3). This is the session's, and it told the owner
   (*What the session added*).
4. **`StateNewer`**, its name, and that it is a state and not only an error (§3).
5. **The fields of §4 beyond the duties:** `label` and `time`. The label is today's
   `writer` text. In a plain filesystem a reader of the bucket sees it, as today. The byte at offset 35 was a spare one until
   2026-12-25. The owner decided the reservation that it now marks (O6). Its layout is my judgement (ADR 0074, Assumption 3).
6. **The bounds of W and K.** Less than an hour would make refreshes frequent for no gain. 64 roots
   bound the size. Both bounds hold at every level.
7. **The active root is not one of the 16** (§4). This changes the text of ADR 0061 §7. It gives 16
   roots to go back to in place of 15, for 272 bytes.
8. **65,536 bytes** (§4). Level 1 needs at most 18,196. The rest is for later levels.
9. **An entry of about 340 bytes** (§5): 256 for the record, 64 for the name, and 20 for the rest.
10. **v0.3 may write at level 1 beside a snapshot table that it cannot read** (§5).
11. **The names of the flags**, `--compression` included, that nothing is asked, when the warning of ADR 0073 is due, and that
    `--compression` is judged after `--chunk-size` with `--resume` (§6).
12. **32 MiB for an encrypted filesystem** (§6). ADR 0064 §9 names no limit there. At 32 MiB a prefetch
    of data fits into its half of `FetchBytes`, and at 64 MiB it does not (derived from ADR 0063 §9). A
    user with a chunk size above 32 MiB in format 2 has to choose a smaller one.
13. **16 start blocks, and that each is read** (§6).
14. **A random `writer` for each mount** (§4, §8). Host and process id repeat, as ADR 0022 found.
15. **`Older` is a doubt and not a divergence** (§8). The owner decided the refusal, and not its form.
16. **60 s and W/4** (§9). 60 s is a balance between freshness and requests. Nothing was measured.
17. **A read-only mount goes on with its old root** if it cannot read the new one, or the root directory in it (§9). It
    could stop instead. It shows a state that was once whole, as every read-only mount does between two reads.
18. **`fsinfo` that is gone means divergence** (§8), as in ADR 0022. A stale answer of "no object" would
    be a false one. I have not found that ECS gives such an answer.
19. **A module of its own for the swap** (§11), and that it leaves out a store without conditional writes. The
    properties do not hold there.
20. **The two packages** (§12), and that `cmd/strata` handles a missing directory.
21. **The rule for a scheme in `--bucket`** (§6). A directory whose name fits it needs `./`.
22. **The words of every text** in §1, §3, §6 and §7.
23. **How a key file inside the bucket is found**: by `os.SameFile` on each directory above it (§6). The
    rule holds for every `--key-file` of `strata create`, and not only with `--generate-key`.
24. **A creation at a higher level stores a block that is no start block directly after `strata-config`** (§2). v0.3
    needs nothing for that.
25. **"New data in the new format" is taken literally** (§1). This is the session's ruling, and it told the owner so. A
    structure that needs nothing of a new version gets it too when a point stores it. So an older release can soon
    read little of a filesystem that is in use.
26. **"Older formats" begins with format 3** (§1).
27. **A raise is an ordinary point**, and so uses one of the 16 retained roots (§1).
28. **A raised level is `Theirs`** (§8). A verdict of its own would do the same.
29. **`RuleVersion` keeps its type and changes what it matches** (§3), and `seal.ErrNewer` is one value for all packages.
30. **The warning is one record in the log** (§1), because the log goes to standard error. A second, plain line would say it
    twice.
31. **A lower level at a higher epoch is refused by a read-only mount** (§9). No correct release makes one.
32. **`ErrConfigStored`, and that texts 12, 13, 15, 16 and 21 do not match it** (§6). After text 13 a conditional write can still
    land. But the text says to run the command again, and that run then names `--resume` if it is needed. After text 16 nothing is
    there to resume. After texts 15 and 21 a `Put` can still land, and `--resume` could lead to a filesystem in this bucket that the
    `Put` then replaces. That text 12 has an error of its own, `ErrConfigTaken`, is the session's ruling. The name is mine.
33. **One rule for a `Put` that gave an error** (§6): only the object of this run confirms it. So another object then gives
    text 15 or 21, and not 12 or 18. The write can still replace that object.
34. **strata asks again for `strata-config` before every text that says it is missing beside data** (§6), and not only beside
    `fsinfo`. A listing of 18 keys can end before `strata-config`. It can also end before the blocks, so strata then lists `b/` and
    `m/`. A `strata-config` that request 1 found and the listing does not show is text 11. The last two are the session's rulings.
35. **A listed `root`, `fsinfo` or `strata-config` comes before the first key that is refused** (§6). It is an exception to
    the order of the listing. The other texts say that there is no `fsinfo`, which would be false. This departs from ADR 0039,
    Assumption 6, by which the first key that the store lists is named. The owner confirmed that one on 2026-12-09. The owner has
    not confirmed this exception. From part K9d of ADR 0069 on there is a second one, also not confirmed by the owner: a key of format 2 is
    named before every other foreign key (§6, §7).
36. **The third rule for a later block version** (§3). It is the session's ruling of 2026-12-25, after a review. v0.3 cannot enforce it.
37. **The words of the errors of the command line, of texts 24 to 28 and of the help, and the order of the errors** (§6). So are the
    `; ` before what is said of the key file, and that text 26 gets only its first part.
38. **An error of the key file has status 1** (§6), and only a key file inside the bucket has 2, as this ADR already said.
39. **A link at `--key-file` that leads into the bucket is refused too** (§6), when the file is read. The first text looked only at the
    parent directory. The reason that it gives holds for the link as well. A hard link cannot be found in this way.
40. **An interrupt ends the context, and steps 4 and 5 run to their end** (§6). A second signal does nothing more. Every step but
    the requests is short, and an ended context ends a request.
41. **A warning that cannot be printed stops the creation** (§6). The owner decided that it is shown before anything is created.
42. **The warning is above the flags in the help** (§6), and not inside the description of `--compression`. ADR 0073 §6 asks for the
    exact text in the help of the flag. Its three paragraphs do not fit the one line that ADR 0049 §5 gives a description.
43. **The seams for the tests** (§12), and that the code is in the binary before a command line can reach it.
44. **A `--bucket` that leads to two directories is refused** (§6), and not judged twice. A `missing/../b` is refused too, although
    `missing` could be made. A path without `..` always serves.
45. **The run takes `SIGPIPE`** (§6), and the help does not, so that `strata create --help | head` ends as in every other command.
46. **A `--key-file` that ends in a separator is refused** (§6). Linux and macOS probably differ in what an exclusive open of such a
    path says. That is from memory. The session measured only macOS, on APFS, on 2026-12-25: for a path that does not exist, the open
    gives `no such file or directory`, and makes nothing. Linux was not measured.
47. **Only `Open` refuses a reservation, and only after the active root was judged** (§7). A mount that runs takes it for another
    writer (§8). The words of the two texts are the session's. That the label is quoted, and the form of the times, are mine.
48. **The warning of a reservation comes once for each mount** (§9), and not once for each reservation. "Once" is the session's. A
    second reservation tells the reader nothing new.
49. **In the model, a mount of the newer release is also one with the write cache** (§11), and `ReservedIsRefused` looks at what a swap
    replaced. The assumptions J15 to J17 of the module have the reasons.
50. **A cut read is known by the context of the caller** (§9), and not by an error or an argument of its own. That such a read logs
    nothing is the session's ruling of 2026-12-27, also for a read-only mount.
51. **The texts on compression in v0.3** (§6), that text 29 has the place of text 23, and that `CreateOptions` loses its field until the next release (§12). That
    v0.3 creates without compression, and refuses `--compression deflate` with a clear message, is what the owner was told before their decision of
    2026-12-29.
52. **The message for another writer** (§9). The old one ended with `mount it again to go on`. Whoever did only that lost the changes that
    this mount had not stored, and then ended the other mount with its own. The words of the new one are mine.

## Alternatives considered

- **A list of features**, each with a need: everybody, only a writer, or nobody. It was the text of this
  ADR before the owner's answer. ext4 has the same three sets (*Sources*). An older release could go on writing beside
  something harmless. But each release would need a rule for each combination. The owner chose one level that only rises.
- **A new format number in `fsinfo` alone** for each addition (ADR 0065 §13). v0.3 refuses such an
  `fsinfo` whole, so it could not even read.
- **A verdict and a mode of its own** for a raised level. The mount would become read-only in place of diverged. But its
  memory holds changes that no point can store, so what it shows is not what the bucket holds.
- **The level in `strata-config`.** It never changes, so no level could rise.
- **A level for each root.** A rewind would then lower it.
- **To give the new version only to a structure that needs it.** An older release could then go on reading every file
  without an ACL. It was in the text of this ADR before the review. It does not follow the owner's words literally.
- **`ErrMalformed` beside `ErrNewer`** in the error of `RuleVersion`. No test would change. But then every
  place that asks for damage would have to ask for `ErrNewer` first, and one that forgets calls it damage.
- **A new version for the whole block of 256 records.** One file with an ACL would then make 255 others
  unreadable.
- **A list of the epochs that this mount tried**, to settle #141. The random `writer` says the same
  with no list.
- **To send no new attempt until the old one must have ended.** No time bounds how late a request can
  land.
- **To derive the start block from the `id`**, so that each creation stores the same one. Then the
  generation of the root directory would not be random, and its times would be wrong.
- **To write `fsinfo` before the first block.** A cut creation would leave a filesystem that mounts and
  has no root directory.
- **A `strata create` that deletes what a cut one left.** ADR 0061 §3 allows no `Delete`.
- **An interactive question** before an encrypted filesystem with compression. It stops scripts, and
  needs a flag to skip it.
- **The snapshot table inside `fsinfo`**, with at most 1,024 entries, names of 64 bytes, and an upper length of
  512 KiB. The owner followed the recommendation against it.
- **The retained roots outside `fsinfo` too.** 16 records are 4.4 KB, and v0.4's mark and a rewind need
  them at once. Outside, each point would store one more block.

## Consequences

- A later release can add ACLs, a new record, a chunker, a replica marker or a lock setting without a
  copy.
- After a raise, every older release can only read the filesystem, and perhaps not all of it. If the level changes
  anything that leads to record 1, the read-only mount ends too (§1). There is no way back.
- Every later release keeps the code that reads and writes each level. That code only grows.
- A user who wants to go back to an older release must not raise the level first.
- A mount can no longer make a filesystem by accident, and an interrupted creation can be finished.
- A mount no longer takes its own late write for another writer.
- A point writes about 5 KB for `fsinfo`, with any number of snapshots.
- Hard to change later: the place of the level, the layout of §4, the 256 bytes of the reference, the 4 bits of
  the version of a record, and the place of the version byte in each block.

## What this does not decide

- **The format of the snapshot table**, the limits of names and of their number, and `.snapshot`. v0.4.
- **The command that raises the level**, and what level 2 is. The release that has it.
- **At which level a later release creates a new filesystem.** That release.
- **Whether a writer avoids replacing a body of an old block version with one of a new one**, when it stores equal content again (§1).
  The ADR of the first level with a new block version.
- **A background job that writes old data again.** A later release, if one is wanted.
- **How a replica is promoted**, and whether its epoch follows the source. #266.
- **When a point runs, the order of uploads, and the mount mode.** ADR 0068 §7, §4 and §9.
- **What `info` and `verify` print.** ADR 0070.
- **A tool that rebuilds `strata-config` or `fsinfo`.**

## Sources

- <https://docs.kernel.org/filesystems/ext4/super.html>, read on 2026-12-24 through a tool that
  summarises a page, so the quotations are not checked against the original. On an unknown bit of
  each set: `s_feature_compat`, "Kernel can still read/write this fs even if it doesn't understand a
  flag"; `s_feature_incompat`, "it should stop"; `s_feature_ro_compat`, "it can still mount
  read-only". The list of features among the *Alternatives* had its three needs from it.
- <https://docs.aws.amazon.com/AmazonS3/latest/userguide/conditional-writes.html>, read the same way. A
  write with `If-None-Match` fails with 412 if the object exists, and succeeds if the current version
  is a delete marker. A write with `If-Match` gives 412 for another ETag, 404 if there is no object,
  and can give 409. §6 and §8 rely on the first, and treat every failure alike.
- <https://pkg.go.dev/os/signal>, and `src/os/file_unix.go` and `src/runtime/fds_unix.go` of Go's branch `release-branch.go1.24`,
  read the same way on 2026-12-25. A write to a broken pipe on descriptor 1 or 2 ends the program, unless it called `Notify` for
  `SIGPIPE`. Then the write fails with `EPIPE`. A descriptor 0, 1 or 2 that is closed at the start becomes `/dev/null`. §6 relies on
  both. The session measured descriptor 1 on macOS on 2026-12-25, with a small program. Without `signal.Notify`, a write to a broken
  pipe ends the program by the signal, which is status 141 in the shell. With it, the write returns `broken pipe`, and the program
  goes on. With the descriptor closed at the start (`>&-`), the writes succeed. Linux was not measured.
- In this repository, read whole: ADRs 0010, 0011, 0013, 0018 to 0020, 0022, 0036, 0041, 0045 and 0051;
  and `docs/tla/README.md`.
- Read in part: ADR 0014 (§1 to the start of §5, §7 to §10), 0021, 0039, and 0061 to 0066;
  `docs/tla/CommitProtocol.tla` (its header and assumptions, the actions of the probe and of a crash, and
  its properties); `docs/DESIGN.md` (§3 to §16); `docs/vocabulary.md`; and the code of `internal/seal`,
  `internal/inode`, `internal/tree`, `internal/dir`, `internal/store`, `internal/fsm`, `internal/policy`,
  `internal/blobfs` and `cmd/strata`, at 3de93ad.
- ADR 0073 was not read before 2026-12-25. What §3 and §6 said of it came from the session's briefs. The note of that day
  corrects it.
