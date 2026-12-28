# 0074. A write cache on a local disk is reserved in `fsinfo`, and only its holder writes

**Status:** Accepted on 2026-12-25, on the owner's points and answers of that day (*The owner's decisions*), for the promise in §1, the
reservation (§2, §4), its removal by a command (§3), and the release after v0.3. The full design of the cache is still to come, as part
W1 (§7), in a revision of this ADR. No code of the cache is written before that.
**Date:** 2026-12-25
**Clarified:** 2026-12-27, after part F2 — §2 says that each swap that takes, changes or removes a reservation has a new `attempt`, and
that the command of §3 has a `writer` of its own. Both follow from the verdicts of ADR 0067 §8. No decision of the owner changed.
**Clarified:** 2026-12-28 — *Context* and O3 have the numbers that ADR 0068 §7 derives from the owner's measurement of that day. They were
59 to 92 ms and 11 to 14 saves per second, from a simulation. No decision changed.
**Revised:** 2026-12-28 — the owner decided that strata saves what it could not store on the local disk, also without the write cache (O8).
It is built with the write cache, and W1 designs it. O8 has the questions for W1. §1 to §6 did not change.
**Issue:** none yet

## Context

**What forced a decision now.** ADR 0068 makes a call wait until a consistency point is in the bucket. That takes 42 to 75 ms at
the median. A disk in the same machine can answer much faster. The owner wants such a cache. No release has written format 3 yet,
so the first format can still learn the reservation that the cache needs.

**What the owner decided** on 2026-12-25:

- The write cache is optional, and is a flag.
- A client reserves it in the bucket "with its signature". While the reservation stands, no other client opens the filesystem for
  writing.
- It is released only after all data is in the bucket.
- An administrator can remove it by force, and accepts the loss. After that the first client must never write its cached data.
- The write cache comes right after v0.3 (O3), the first format carries the reservation (O4), and the removal is a command (O5).

**What this ADR settles:** the rules of the reservation (§2, §3), and what the first format must know of it (§4). §1 is an outline
of the cache. A later revision of this ADR completes the design before any code of the cache.

**Terms** are those of ADR 0068. The *holder* is the client whose reservation stands. A *stranger* is every other client. A
*local point* is a point that is stored on the disk. A *swap* is one conditional write of `fsinfo` (ADR 0067). Its *attempt* is
the random value in `fsinfo` that tells two swaps with the same epoch apart.

## Decision

### 1. The write cache, in outline

- **The promise.** An answered call survives a crash of strata. It survives a crash of the machine if the disk survives and its
  `fsync` is honest. RFC 1813 §4.8 allows that as stable storage: it asks for recovery from the failure of parts "other than the
  storage medium itself". A drive that answers before the data is safe, without a battery, does not count. If the disk is lost,
  the changes that were not uploaded are lost. The bucket always holds a whole, older point.
- **Several local points become one in the bucket.** The uploader takes the newest local root and stores only blocks that are not
  in the bucket. Blocks that were replaced meanwhile are never uploaded. So 1,000 small files need 1 to 3 points in the bucket in
  place of 2,000 (derived).
- **The upload starts at once.** Each answered change starts an upload, or joins the next one if an upload runs.
- **A start after a crash.** Each local point ends with a record that has a checksum. A last point without a good one was never
  answered, and is dropped. An earlier one that is damaged stops the start.
- **The disk is broken.** If a write to it fails, the holder answers no call from it any more. It cannot record a swap there either, so
  only one more may be stored. It uploads everything, from the disk and from memory, and one swap stores it and drops the reservation.
  strata tries that until it succeeds, and the reservation stays until then. After that the mount goes on without the cache. A later
  start with that cache finds an `fsinfo` that it did not record. It refuses the cache as removed, though nothing is lost. The log of
  the mount says so.
- **Encryption.** The disk holds the same sealed bodies as the bucket, and its root is sealed as `fsinfo` is. No file name shows.
  The number, sizes and times of blocks show, as in the bucket.
- **The flash cache (ADR 0072)** can lose anything at any time, and this cache can lose nothing. So they are two places with two
  flags and two sizes, also on one disk.

**What programs see when something fails.** The owner asked this on 2026-12-25 (ADR 0068, O2). The session answered with a shorter form
of this table, on which the owner has not commented:

| Situation | What programs see |
|---|---|
| The store is away, and the cache disk has room | Nothing, if what they need is in memory or on a local disk. Work goes on, and the log warns that uploads wait. A call that needs a block which is only in the bucket pauses or fails, as without the cache |
| The store is away, and the cache disk is full | New changes pause, and are tried again (`vfs.ErrJukebox`) until there is room. Reads of what is in memory or on a local disk go on |
| The store is back | Uploads catch up by themselves. Versions that were replaced meanwhile are skipped |
| The cache disk breaks, and the store works | A pause, until strata has uploaded what it still has. Then work goes on without the cache. If much was left, that can take longer than the 2 minutes of ADR 0068 §9. Then the next row holds for that time |
| The cache disk breaks while the store is away | Calls that made a change which is safe nowhere yet get the error of ADR 0068 §9 after 2 minutes. New changes pause |
| The cache disk breaks, and a block that is only there cannot be read | The mount becomes `Halted` (ADR 0068 §5), and the reservation stays. Answered changes that were not uploaded can be lost. That is the loss of the disk in the promise above |

**Room on the cache disk is reserved before the step**, for all that its local point will write: data, nodes and the record. A small
part is kept aside for the records of swaps and of the release. So a full cache is only ever a pause and never an error, and a `COMMIT`
always has its room. The space must really be there, so the whole size is allocated when the cache is made. If a write still fails for
lack of space, the disk counts as broken. The log warns before the cache is full. W1 sets at which level.

### 2. The reservation

**The signature is an identity, not a cryptographic signature.** It is 16 random bytes, new for each reservation and for each
start of its holder. A signature by a key would add nothing: whoever can write `fsinfo` can replace all of it, and in an encrypted
filesystem that already needs the key. It is never the name of a host, since a restored machine has the same name.

**The disk records each swap before it is sent.** The record has the id, the epoch and the attempt, and is safe on the disk by
`fsync` before the request goes out. The one exception is the last swap of a holder with a broken disk (§1). A start accepts only two
kinds of `fsinfo`:

- the last state that the disk knows as stored;
- an attempt that the disk recorded after that state.

The id alone is not enough. An image of the disk that was taken while the holder ran has the right id. If the holder made a swap
after the image, `fsinfo` has an epoch or an attempt that the image does not know. Without this rule, a start from the image would
undo points that are already in the bucket.

**Each swap that takes, changes or removes a reservation has a new `attempt`**, also the second swap of the release and the removal by
force. `Judge` compares the `writer` and the `attempt`, and not the reservation (ADR 0067 §8). With the old values, a mount that runs
would get `Unchanged`. It would keep its base and take the new ETag, and its next swap would undo the change. The command of §3 also
draws a `writer` of its own. With that of the holder, a running holder would take the removal for an earlier write of its own, and go on.

**One process has the cache.** strata takes an exclusive lock of the operating system on the cache directory before it reads the
id. It keeps the lock as long as the process lives. A second start with the same directory gets an error and changes nothing.
`flock` in the standard library is enough. The operating system drops the lock when the process dies, so a crash leaves none.

| Question | Answer |
|---|---|
| **When it is taken** | Before the first call is answered from the disk. The id goes to the disk with `fsync` first, then into `fsinfo` by a swap, then the cache is used |
| **A doubt or a race** | The swap is conditional. In doubt, the cache is not used until `Settle` decides. If another writer was faster, the read shows its reservation, and the mount is refused. If a writer without a cache already runs, its next swap fails, and it diverges as today |
| **How long it is held** | For the whole mount. To drop it in each quiet moment would let another writer in, and the first mount would then diverge. The price: after a crash of the machine, others are refused also if nothing was left to upload |
| **What a stranger does** | It refuses a writable mount and every command that writes `fsinfo`. It says who holds the reservation, since when, when the last upload was, and what the administrator can do. `--read-only` works. It shows the last whole state in the bucket, and warns that newer changes can be in a cache |
| **The holder after a crash** | It accepts `fsinfo` by the rule above. Then it replaces the id by a new one with a swap, before it answers a call. After that it serves at once and uploads beside that |
| **A copy of the cache** | If the original made a swap after the copy, the copy is refused. If two copies start, one replaces the id, and the other then finds a stranger. **One case stays open:** the original made no swap after the copy, and died. The copy cannot be told from it, and what the original answered from its disk after the copy is lost. The guide must forbid a copy of a running cache |
| **Its own reservation, but an empty or missing cache** | Refused as for a stranger, since data is lost |
| **A clean stop that cannot upload everything** | It keeps the reservation and the cache, says how much is left, and exits with an error |

**The release** has four steps, so that a crash between two of them never looks like a removal by force:

1. No call is answered from the disk any more.
2. The last uploads and their swap store everything. The reservation stays.
3. The disk records that the release begins, with `fsync`. This *release record* names the root, the epoch and the attempt of the swap
   of step 2.
4. A second swap drops the reservation. It changes nothing else. Then the local state goes.

**The release record counts only for that state.** It says that everything up to that root is in the bucket, and nothing of what comes
later. So a start that goes on as the holder removes it, with `fsync`, before its first answer. Without that, a removal by force after
a later crash would look like a release, and the local state would go with changes that are only there.

| A crash comes | The next start |
|---|---|
| Before step 3 is on the disk | Goes on as the holder after a crash |
| After step 3, and `fsinfo` still has the reservation | Goes on as the holder. Nothing is left to upload. It first removes the release record |
| After step 3, `fsinfo` has no reservation of this id, and the newest local root is that of the release record | Removes the local state without a warning. The disk has nothing that is not in the bucket, whoever removed the reservation |
| The same, but the disk has a newer local root than the release record | Refuses the cache as removed, and keeps it (§3) |

**Where the cache is refused:**

- **A store without conditional writes.** A reservation would protect nothing.
- **A bucket that is a local directory.** `Local.PutIfMatch` is atomic only within one process, so two processes could both win a
  swap.

Each start with the cache is a swap, and so is each release. Each uses one of the 16 retained roots. The completed design can avoid
that.

### 3. The removal by force

It is a command that runs once, and not a mount option (O5). It shows the holder, since when, and the time of the
last upload. It says that every later change of the holder is lost, and that it cannot know how many there are. The administrator
confirms by giving the id that it showed. The swap is conditional on the `fsinfo` that was shown. If the holder stored something
meanwhile, the removal fails and says that the holder is alive. The new `fsinfo` carries the time and the label of the command, and
a log line has the id.

**The first client comes back**, or was never gone:

| The way | Why it cannot write |
|---|---|
| A start with the old cache | `fsinfo` is no state that its disk recorded, and the disk has points that were not uploaded. It refuses before any upload, and marks the cache as removed. It never tries that cache again |
| It still runs | Its next swap fails, and the read shows another writer. It becomes `Diverged`. Blocks that it stored before that are named by nothing. What it answered since its last swap is lost |
| A swap that was on its way | It is conditional on the old ETag. If it lands first, the removal fails instead |
| A new reservation of the same machine | It has a new id and an empty cache. The old cache is never read for it |
| An older `fsinfo` comes back from a backup of the bucket | The disk knows a later state as stored, so the client refuses. **One case stays open:** the copy is exactly the last state that this client knew, from before the removal. `fsinfo` alone cannot show the removal then. The completed design decides whether the removal also leaves an object of its own |

**When a running client finds out.** Each answered change starts an upload, so it finds out at the end of that upload, if it
reaches the store. A client without changes makes no swap. Its `Refresh` reads `fsinfo` only after a quarter of the window, which
is 6 h by default. That does no harm: it answered no change in that time. If it does not reach the store, it goes on answering
from the disk, and all of that is lost.

**The cached data of a removed client** is never uploaded and never deleted by strata itself. A person can read it there, copy
files out, and delete it.

### 4. Level 1 carries the reservation from the start

A release that does not know a reservation would write past it. So every release that writes format 3 must know it from the start
(O4). No release has written format 3 yet, so level 1 can still change. ADR 0067 changes with part F1 (§7), and not before. The
change of its §4:

**The byte at offset 35** is `reservation` and no longer reserved. At level 1 it is 0 for none and 1 for one. Every other value is
damage. **If it is 1, 24 bytes follow the last retained root:**

| Offset there | Size | Field | Value |
|---|---|---|---|
| 0 | 16 | `id` | Random, new for each reservation and each start of its holder. Not all zero |
| 16 | 8 | `since` | When the reservation was first taken. Signed nanoseconds since 1970. A start of the holder keeps it |

- **The length** at level 1 is exactly 644 + 272 × `retained`, and 24 more if the byte is 1.
- **The holder's name** is the `label` that `fsinfo` already has, and the last upload is its `time`. Only the holder writes `fsinfo`
  while the reservation stands, so both are its own.
- **The epoch and the attempt** that §2 compares are in `fsinfo` already. The rule of §2 needs no field.
- **Above the known level** the byte and the added bytes are skipped, as today. An older release only reads there.
- **v0.3 never makes a reservation.** A writable `Open`, and each command that writes `fsinfo`, refuses one with an error of its
  own. `Next` gives `ErrInvalid` for a base that has one. A read-only mount warns. A running mount needs no new rule: a
  reservation of somebody else has another writer, so the verdict is `Theirs`. The refusal is no policy, for the reason that ADR
  0067 §10 gives for the level: every operator gets the same answer.
- **v0.3 has no removal by force.** The release that brings the cache has it, and v0.3 says so.

| What it costs | |
|---|---|
| Bytes | None without a reservation. The largest payload at level 1 becomes 18,076 bytes, and 47,340 are left for a later level (derived) |
| `internal/fsinfo` | One field in `Info`, the length rule, `Next`. The tests of the reserved byte and of added bytes change |
| `internal/volume` | The refusal in `Open`, with its text and tests |
| `FsinfoSwap.tla` | A reservation in the image, a later release that takes one, `ReservedIsRefused` with its member of `Fixes`, and a full run |
| `strata create` | Nothing. A new `fsinfo` has the same bytes as now |
| Test vectors | V1 to V6 stand. V7 is new: V1 with `01` at offset 35, and at 916 the id `c0` to `cf` and `since` 2, so 940 bytes. The session computes its SHA-256 |

**The risk** is that the fields are fixed before the cache is designed. It is small, since the fence needs only the id. If the
cache later needs more in `fsinfo`, it needs level 2 after all.

### 5. What the models need

| Property | Says | Where |
|---|---|---|
| `ReservedIsRefused` | A mount without the write cache never swaps from an `fsinfo` that has a reservation | `FsinfoSwap.tla`, with §4 |
| `OnlyHolderSwaps` | While a reservation stands, only its holder or a removal by force changes `fsinfo` | `FsinfoSwap.tla`, with the cache |
| `OnlyKnownIsAccepted` | A start from an image never swaps from an `fsinfo` that the image did not record | `FsinfoSwap.tla`, with the cache |
| `RemovedNeverStores` | After a removal, no change from that cache reaches `fsinfo`. The two open cases of §2 and §3 are named faults | `FsinfoSwap.tla`, with the cache |
| `LocalIsKept` | An answered change is on the disk or in the bucket, until a removal or the loss of the disk | A new module, with the cache |

### 6. How it is verified

**With v0.3:** the vector V7 both ways, and each fault of the reservation in §4. A writable `Open` refuses it without a write, and a
read-only one works and warns. A running mount diverges when somebody else takes a reservation.

**With the cache**, at least:

1. An image of the disk from a running holder, then a swap of the holder, then a start from the image: refused, and `fsinfo` does
   not change.
2. A second process with the same directory: refused before it reads the id, and also right after a `kill -9` of a third one.
3. A crash after each step of the release: no start reports a removal or a loss. Then a start that goes on as the holder, an answered
   change, a crash and a removal by force: the next start refuses, and the change is still on the disk.
4. A crash between the record on the disk and the swap, and one between the swap and its reply: the holder goes on.
5. A disk that takes no more writes: nothing is lost, the reservation goes, and the mount works on. With a block that cannot be read,
   the reservation stays.
6. A cache that fills while the store is away, with calls that need no block from the bucket: none gets an error but
   `vfs.ErrJukebox`, and each `COMMIT` gets nil. The warning comes before the cache is full.
7. Each row of the tables of §1 to §3.

### 7. The parts

| # | What | Worker | Waits for |
|---|---|---|---|
| F1 | ADR 0067 §4 and §7 to §14, `docs/DESIGN.md` §3, `docs/vocabulary.md` and `FsinfoSwap.tla` | `architect` | nothing |
| F2 | The reservation in `internal/fsinfo` and `internal/volume` | `coder` | F1 |
| F3 | The trace pass of `FsinfoSwap.tla` against that code | `architect` | F2 |
| W1 | The completed design of the cache, its models and its parts. Also the design of the emergency save (O8) | `architect` | ADR 0068 in code |

F1 to F3 must be done before the first release that writes format 3. F1 and part P1 of ADR 0068 both change `docs/DESIGN.md` and
`docs/vocabulary.md`, so they run in series. `test-author` writes the tests of F2 from §4 and §6.

## The owner's decisions

O3 to O5 are of 2026-12-25, and O8 is of 2026-12-28. The owner had both options and the recommendation before them each time. The numbers
go on from ADR 0068, which has O1, O2, O6 and O7.

### O3. The write cache comes right after v0.3

**The question.** Which release brings the local write cache: the next one after v0.3, or v0.3 itself? In v0.3 it would add a second
new thing at the same time, a disk whose loss loses data. v0.3 would also come later, by one ADR, its specification and about 4 to 6
parts, which is a guess.

**The answer:** "Right after v0.3 (Recommended)".

**What follows:** in v0.3, a program that saves one small thing at a time gets about 12 to 21 saves per second, or uses
`--async-namespace`. v0.3 has the seam of ADR 0068 §15, so nothing is rebuilt. W1 waits until ADR 0068 is in code.

### O4. The first format carries the reservation

**The question.** Does the new bucket format include the reservation from the start, before v0.3 is released? If not, the cache brings
level 2, and v0.3 can then only read such a filesystem, also without the cache.

**The answer:** "Yes, now (Recommended)".

**What follows:** §4, and the parts F1 and F2 before the first release that writes format 3. This changes ADR 0067 §4, which the owner
had accepted. It also differs from their answer there to reserve nothing for four later functions. The rules of this one are known, and
v0.3 must act on it. The card did not ask about the layout, which is my judgement (Assumption 3).

### O5. The removal by force is a command

**The question.** How does an administrator remove the reservation of a machine that is gone for good? The owner first spoke of "mount
options for strata (or maybe the fsck tool)". The draft then set a command that runs once against a mount option. An option that stays
in a service file would remove a reservation at every start, also that of a healthy machine.

**The answer:** "A command (Recommended)".

**What follows:** the first paragraph of §3. The name of the command, and the program that has it, come with W1.

### O8. Changes that could not be stored are saved on the local disk

**The owner's request:** "About the failed writes. Even if the write cache is not enabled, I think Strata should dump the queueing data on
some emergency file/directory on the local disk, maybe under /var somewhere? Strata should tell it clearly and offer recovery options when
mounting again."

**The question:** "When should the emergency save be built?" The options were "With the write cache", which was recommended, and "Already in
v0.3".

**The answer:** "With the write cache".

**What follows:** the *emergency save* comes in the release that brings the write cache, and works also if the cache is not enabled. W1
designs it. Until it exists, strata reports what was lost (ADR 0068, O7 and §13).

**The session's outline.** The owner got it with the question and has not commented on it. So it is no decision, and W1 can change it:

- **The place** is a private directory, such as `/var/lib/strata` on Linux. It can be chosen, since strata often cannot write there without
  root.
- **On an encrypted filesystem** the saved data is encrypted too. Otherwise it is plain, and only the user of strata can read it.
- **The last message** says what was saved, where, and how to recover it.
- **At the next mount, if nobody has changed the filesystem since,** the choice is to restore everything or to discard it.
- **If another writer has changed it,** the choice is to copy the rescued files to a separate folder or to discard them. strata never merges
  by itself.
- **Until the choice is made,** a writable mount is refused, and reading works. The choice is a `strata admin` command and no prompt.
  That follows the owner's layout of the commands: `strata` only mounts, and all else is under `strata admin`.
- **After a loss of power or a kill** it does not help, since the data was only in memory.

**The questions for W1.** The session raised the first eight, and the architect added the others:

1. **The format.** How does the save share that of a local point (§1)?
2. **A point in doubt.** Its swap can have landed, or can still land. The next start has to decide that before anything is restored. A new
   process knows no attempt of the old one. So must the save name the epoch and the attempt, as the cache does before each swap (§2)?
3. **`Halted` and `Diverged`.** What can be saved after each? A `Halted` mount had a fault of strata or lost blocks, so its changes may not be
   sound. After `Diverged` there is another writer already.
4. **The size.** The save can be about as large as `--max-dirty`, which is 256 MiB by default. What happens on a disk without room? What can
   be saved in part?
5. **The time.** A clean stop tries the store for up to 60 s (ADR 0068, O7). A service manager can kill strata before that. So when must the
   save begin: at the end of the 60 s, or beside the tries?
6. **More than one save.** What happens with two saves for one filesystem, and with one that belongs to another filesystem?
7. **Another writer.** The store was away, so no reservation in `fsinfo` stands for the save. Another machine does not know of it, and can
   write first.
8. **The end of a save.** Who may delete it, and when? §3 says for the cache that strata never does.
9. **How a mount finds it.** A save in a chosen place is found only if the next mount names the same place.
10. **A crash during the restoring.** The same save must not be applied twice, and must not be deleted before its changes are durable.
11. **The state below the changes.** The changes refer to blocks of the last stored root. How long are those blocks still in the bucket, and
    what of them must the save have?
12. **Calls that got an error.** After 2 minutes a program gets an error, although its change stays (ADR 0068 §9). A restore would bring that
    change back. Does the message say so?
13. **A client that is still there.** It can send its `UNSTABLE` writes again after the next mount. A restore must come before that, and never
    after it.
14. **With the write cache enabled.** §2 already keeps the cache after a stop that could not upload everything. Is the save then needed only if
    the cache disk is broken?

## Assumptions

Each is my judgement.

1. "Signature" is read as an identity.
2. In §1, §2 and §3, everything that is not in the owner's points and decisions. In the table of §1, the blocks that are only in the
   bucket, the long upload after a broken disk, and the last row were not in the form that the owner got.
3. The layout of §4: 24 bytes after the retained roots, and no fixed field, so that no accepted vector changes.
4. Two swaps for the release. One could do both, but a crash behind it would look like a removal by force.
5. The cache directory is on a disk of the machine. A lock on a network filesystem can fail to exclude another machine. The guide
   must say so. That `flock` is dropped with its process is from memory.
6. The speed of a local disk is from memory. Nothing was measured.
7. The space of the cache can be allocated in advance. A filesystem that copies on write can still run out of space. W1 looks at that.
8. The name *emergency save*, and questions 9 to 14 of O8.

## Alternatives considered

- **A reservation in an object of its own.** `fsinfo` could then change without it. One conditional write must cover both.
- **The id alone, without the recorded swaps.** An image of a running holder would undo stored points (§2).
- **A lock file with a process number.** After a crash it stays, and the number can belong to another process.
- **An intent log in the bucket.** ADR 0068 §15 compares it.
- **A lease that ends by itself.** Then a machine that was off for a weekend would lose its data without a decision of a person.

## Consequences

**Better:** a program that saves small things gets an answer in the time of a local disk. The bucket gets fewer points.

**Worse:** the loss of the disk loses answered changes. After a crash of the machine nobody else can write until it is back or a
person decides. An image of a running cache is not a backup, and the guide must say so.

**Hard to change later:** the byte and the 24 bytes of §4, once a release has written format 3.

## What the accepted ADR changes elsewhere

| Where | What |
|---|---|
| ADR 0067 §4 and §7 to §14 | The reservation of §4, by part F1 |
| `docs/DESIGN.md` §3 | Its own copy of the payload and of what a reader skips, by part F1 |
| `docs/DESIGN.md` §9 | The journal on a disk, whose place the write cache takes, by part P1 of ADR 0068 |
| `docs/vocabulary.md` | The names of §4 and of `ReservedIsRefused`, by part F1. The other names of §5 with the cache |

`CHANGES` gets its line with the release that brings the cache.

## What this does not decide

- The files on the disk, the flags, the sizes, the interval of uploads and the texts. They come with W1.
- Whether a removal leaves an object of its own in the bucket (§3).
- How a start avoids the use of a retained root (§2).
- All of the emergency save but that it is built, and when (O8).

## Sources

- The owner's points, their answers and their question about the cache, of 2026-12-25, and their request and answer of 2026-12-28 (O8), as
  the session relayed them.
- RFC 1813, <https://www.rfc-editor.org/rfc/rfc1813.txt>, §4.8, read on 2026-12-25 through a tool that returns excerpts: what
  counts as stable storage.
- ADR 0067 §4, §8 and §10, and the code at `d90062c`: `internal/fsinfo`, `internal/volume/refresh.go`, and
  `internal/store/local.go`, whose `PutIfMatch` holds a lock of its own process only.
