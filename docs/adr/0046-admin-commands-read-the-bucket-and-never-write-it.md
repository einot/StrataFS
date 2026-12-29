# 0046. Admin commands read the bucket and never write it

**Status:** Superseded by 0070
**Date:** 2026-12-13
**Issue:** #10
**Revised:** 2026-12-13, when `verify` was built. §4 is simpler than it was: every
suspected chunk is fetched, `--contents` lists nothing, and no signal is handled. §5,
§7 and §8 give `verify`'s lines, types and tests. §6 gives a new procedure for a
damaged chunk. Assumptions 4, 9 and 11 changed, and 20 to 29 are new.
**Revised:** 2026-12-14, for ADR 0050. The S3 client now tries a body that breaks off
again. §4 and one alternative said that it does not, and gave that as the reason for
`verify`'s second `Get`. They now give the reason that is left. `verify` did not change,
and no decision moved.
**Revised:** 2026-12-14, for ADR 0051. §2, §4 and §6 and Assumption 21 said or implied
that the checks exclude a deliberate change. They do not, and the text now says so. A
read has a size limit, so §4 and Assumption 26 changed, and §7's table has a new case in
its first and third rows.
**Revised:** 2026-12-16, cross-reference only, for ADR 0054. A request to S3 now fails
after 30 s without progress, not after 30 s in all. Assumption 4's figure for a bucket that
never answers still holds. A bucket that answers slowly but steadily is not given up, and
Assumption 4 gains a sentence saying so. No decision moved.
**Revised:** 2026-12-22, cross-reference only, for ADR 0063 §9 (#15). The S3 client now
keeps up to 128 idle connections, and not Go's default of two. Assumption 8 said that it
keeps Go's default, and is corrected. No decision moved.
**Revised:** 2026-12-29, cross-reference only, for ADR 0076. A command refuses a flag for the
store with a local directory, and an `--endpoint` that is more than a server. §1 says where
these two checks come in its order.
**Superseded:** 2026-12-29, by ADR 0070. The commands move under `strata admin` with its part
K8, and `snapshots` goes. Until its part K9, §2 to §5 and §7 hold for the code that reads
format 2. The rules R1 to R5 live on in ADR 0070 §4 to §6. The text stays as the record.

## Context

An operator cannot look at a bucket without mounting it. Nothing lists the
snapshots, and nothing can say whether every chunk that the namespace names is
still there. ADR 0040 §8 records the result: damage that nobody reads stays
hidden.

Issue #10 asks for read-only commands beside `--check`. It is done when `info`,
`verify` and `snapshots` exist, `verify` names missing chunks and exits
non-zero, and the README documents the commands. It also proposes `ls` and
`gc`.

**The owner decided**, on 2026-12-13, that `verify` checks only the current files
by default, and that `--all` adds the older snapshots.

**The session decided** these points and told the owner, who did not object:

- `ls` is left out.
- A stray word on the mount command line is refused. ADR 0049 does that.
- Recovery of a lost root pointer is an issue of its own, #221.
- A breaking change to a command's output lines or exit statuses is marked
  `BREAKING:` (§5).

The session accepted this ADR on 2026-12-13, under the owner's standing order on
clear recommendations. The owner has not decided its other points one by one.

ADR 0049 decides how flags are written and read. This ADR uses its rules.

These facts constrain the design. They were read at `15cbaa5`, and again at
`8788dc8`:

- A writable mount can create a filesystem, upgrade a format-1 bucket and prune
  snapshots. A read-only mount does none of these (ADR 0011, ADR 0038 §4).
- A commit stores its chunks, then its snapshot, then the root pointer. A
  snapshot that a reader can load therefore names only chunks that were stored
  before it.
- A running mount prunes old snapshots. Nothing deletes chunks until #9.
- `store.ErrNotFound` covers a missing bucket as well as a missing key.
- A chunk that a read found missing is uploaded again by the next write of its
  bytes on that mount (ADR 0048). A mount that stored, verified or found the
  chunk, and has not seen that it is gone, still uploads nothing.
- strata stores only names that are valid UTF-8 (ADR 0047). v0.1.0 stored U+FFFD
  in place of an invalid byte.
- The redesign (`docs/DESIGN.md` section 14) replaces the snapshots and
  `internal/blobfs`, so most code behind these commands is temporary.

## Decision

### 1. The command line

```
strata <command> [flags]         one of: info, snapshots, verify
strata --bucket BUCKET [flags]   mount
strata --bucket BUCKET --check   probe
strata --version                 the build
```

- **The first argument decides.** If it does not begin with `-`, it is the
  command, the empty argument included. Otherwise the command line is the
  mount's. `strata` alone is the mount's too, and gives `--bucket is required`.
- **ADR 0049 holds for every command**: how flags and values are written, the
  error texts, and exit status 2 for a command line that is refused.
- **Flags of every command:** `--bucket`, `--endpoint`, `--region`,
  `--path-style` and `--help`, with their mount defaults and meanings. So the
  letters `-b`, `-e` and `-h` work too. One helper registers the first four for
  the mount and for the commands, so they cannot drift apart. Credentials come
  from the environment, as for a mount.
- **Flags of `verify` alone:** `--all` and `--contents` (§4). They have no letter. Each
  command has its own `FlagSet`, so `strata info --all` gives `unknown flag "--all"`.
- **No `--read-only` flag.** A command is always read-only, and the flag would
  suggest that it can be otherwise.
- **A flag that the command does not have** is unknown, with ADR 0049's text:
  `strata info --listen X` gives `unknown flag "--listen"`.
- **A refused command line** prints the error and one more line, which names the
  help to read. For a command it is `Run "strata info --help" to list the flags.`
  For an unknown command it is the mount's, `Run "strata --help" to list the flags.`
- **A command checks in this order:** its flags, `--help`, the `starting` record,
  a missing `--bucket`, a wrong `--bucket`, and then the two checks of ADR 0076: a flag
  for the store with a local directory, and a wrong `--endpoint`. It opens the store only
  then.

These texts come with the commands, each after `strata: `:

| Command line | Text |
|---|---|
| `strata x` | `unknown command "x": the commands are info, snapshots and verify` |
| `strata --bucket B info` | `unexpected argument "info": a command comes first, as in "strata info --bucket BUCKET"` |
| `strata --bucket B x` | `unexpected argument "x": strata takes only flags`, as in ADR 0049 |
| `strata info x` | `unexpected argument "x": strata info takes only flags` |

A wrong word order thus never starts a writable mount. The second text is for the
mount's command line only. `strata info snapshots` gives the fourth.

**Opening the bucket.** A missing local directory gives status 1, as under
`--read-only` (ADR 0036 §3). The text must not name `--read-only`, which a command
does not have. So a command calls `store.OpenLocal` itself, and the text is
`bucket: store: stat DIR: no such file or directory`. `openStore` does not change. A
command uses it for an S3 bucket.

**Help.** `strata --help` gains the second half of *Usage* and the paragraph after
it:

```text
Usage:
  strata --bucket BUCKET [flags]
  strata --version
  strata info --bucket BUCKET [flags]
  strata snapshots --bucket BUCKET [flags]
  strata verify --bucket BUCKET [flags]

Commands, which read the bucket and never write it:
  info        show the filesystem in the bucket
  snapshots   list the snapshots in the bucket
  verify      check the files in the bucket for lost or damaged chunks
Run "strata COMMAND --help" for a command's flags.
```

`strata info --help` prints this, then the flags as ADR 0049 §5 prints them:

```text
strata info - show the filesystem in a bucket

It reads the bucket and writes nothing, so it can run beside a mount.

Usage:
  strata info --bucket BUCKET [flags]

Exit status:
  0  no damage was found
  1  strata cannot tell: no filesystem, an unknown format or an error
  2  the command line is wrong
  3  the root pointer or a snapshot is lost or damaged

Flags:
A long flag takes two dashes and a one-letter flag takes one. Give a value as
--flag VALUE or --flag=VALUE, or as -f VALUE.

```

`strata snapshots --help` is the same, with `snapshots` for `info` and the first
line `strata snapshots - list the snapshots in a bucket`.

`strata verify --help` has `verify` for `info`, and differs in three more places:

- The first line is `strata verify - check the files in a bucket for lost or damaged chunks`.
- Status 3 reads `the root pointer, a snapshot or a chunk is lost or damaged`.
- The flags include these two:

```text
      --all
        check the files of the older snapshots too
      --contents
        fetch every chunk and check its contents, which downloads all the data
```

### 2. Which commands

| Command | Reports | Cost |
|---|---|---|
| `info` | Root pointer, snapshot check, counts and sizes of the current namespace, number of snapshots | Two `Get`s and one listing of `snapshots/` |
| `snapshots` | One line for each snapshot: epoch, time, inodes, check, and which is current | One listing and one `Get` for each snapshot |
| `verify` | Every problem found, and a verdict | §4 |

- **`ls` is left out.** A `--read-only` mount already lists files, and `verify`
  prints the paths that matter.
- **`gc` stays in #9.** It deletes, so it shares nothing with the safety
  argument here.
- **Recovery is not here.** Nothing here rebuilds a root pointer (#221), repairs a
  snapshot (#200) or revives a diverged mount, which a restart does.

`info` reports, for the current namespace:

- the number of files, directories and symbolic links, with any inode that no path
  reaches;
- the sum of the file sizes;
- the distinct chunks and their bytes, counted once each, without holes.

It says `snapshot-check=unverifiable` for a format-1 bucket, and still exits 0.

`snapshots` works without a root pointer, so it can show what is left of a
filesystem that lost one. It judges each snapshot by its own key and bytes:

- **`ok`:** the key has a digest, the bytes hash to it, and they decode as format 2
  with the key's epoch and a root inode.
- **`unverifiable`:** the key has no digest, and the bytes decode as format 1 with a
  root inode.
- **`missing`:** the root pointer names the snapshot, and the bucket does not hold
  it. Only the current snapshot can be `missing`.
- **`damaged`:** anything else.

`ok` excludes accidental damage, and not a deliberate change. The digest has no secret in
it, so whoever can write the bucket can store a changed snapshot under the key that fits
it (ADR 0051 §7).

This tells #200 which snapshots a repair could use. If the root pointer disagrees
with a snapshot that is sound in itself, the line says `check=ok`, and the error
after the lines names the disagreement.

`snapshots` reads the root pointer and its snapshot first, and then lists the
others. So `current=yes` marks the snapshot that was current when the command
started. A snapshot that a mount commits during the run can follow it, with
`current=no`.

A snapshot is a key of format 2's shape, or of format 1's, which is the same
without the digest. Any other key under `snapshots/`, such as `.DS_Store`, is no
snapshot. Neither command counts it, and `snapshots` logs how many it skipped.

### 3. Why a command is safe on a mounted bucket

**It cannot write.** There are three barriers:

1. The code takes a new interface, `store.Reader`, which has only `Get`, `Head`
   and `List`. A write does not compile.
2. The value passed is a `store.ReadOnly`, which refuses every write.
3. A missing local directory is refused and not created, as under `--read-only`
   (ADR 0036 §3).

No command calls `blobfs.New`. So no command creates a filesystem, upgrades a
format-1 bucket, or prunes.

**It cannot mistake a live mount's work for damage.** These rules say how:

- **R1. Read in commit order.** Read the root pointer, then its snapshot, then
  list the chunks. Every chunk that the snapshot names was stored before the
  snapshot was, so a later listing must show it.
- **R2. A vanished current snapshot is read again.** If the snapshot is not
  found, read the root pointer again. If it names another key, start again, at
  most three times in all. If it names the same key, the snapshot is missing,
  which is damage: a prune pass never deletes that one (ADR 0019). If the third
  start ends the same way, the result is an error, not damage.
- **R3. A vanished older snapshot was pruned.** It is skipped and counted.
- **R4. A second look before a finding.** A chunk that the listing lacks, or
  shows with the wrong size, is only suspected. §4 says how it is settled.
- **R5. An absent root pointer is looked for twice.** Before a command says that
  there is no root pointer, it lists the bucket and then reads the root pointer
  again. If it is there now, a first mount has just written it, and the command
  starts again. That counts as one of R2's three starts.

R4 stays correct after #9 only if #9 keeps this rule: **a chunk is deleted only
after every snapshot that names it is gone.** This ADR places that obligation
on #9.

### 4. What `verify` checks

**Scope.** By default, the current namespace. With `--all`, every object under
`snapshots/`, loaded one at a time, and the current namespace. Older snapshots
are only a rollback window, and no tool can use one yet. Damage that only they
hold affects no file that a user can open. What a mount commits after `verify` has
read the root pointer is not checked.

**The checks, in order:**

1. **The root pointer and the current snapshot**, by the checks that a mount
   makes (ADR 0038 §3), through the same functions (§7). If one fails, `verify`
   ends with that error and prints no line, because there is no list of files to
   check.
2. **With `--all`, each older snapshot**, by its own key and bytes (§2). A damaged
   one is a finding, and the run goes on.
3. **The namespace.** Each of these is damage:
   - the root inode is not a directory;
   - a directory entry names no inode;
   - a directory has two names, or the root directory has one;
   - a chunk hash is not 64 lowercase hexadecimal digits;
   - two inodes give one chunk different sizes.
4. **Every distinct chunk exists and has the right size.**
5. **With `--contents`, every distinct chunk hashes to its name.**

The list in 3 is short on purpose. It holds what makes a file or a name unusable, and
what the later checks depend on. In a format-2 snapshot, the digest excludes accidental
damage. So the cause is a bug in strata, or a deliberate change by someone who can write
the bucket. A format-1 snapshot has no digest, so there accidental damage is a cause too.

**`verify` finds accidental damage, not a deliberate change** (ADR 0051 §7). For a
format-1 bucket, `intact` says that the namespace does not contradict itself and that
its chunks are sound. It cannot say that the names and sizes are the ones strata wrote.

An inode that no path reaches is not damage and gives no line, because builds before
ADR 0017 left such inodes. Link counts are not checked. A name that holds U+FFFD
gives no finding, because nothing tells a name that v0.1.0 changed from one that
was chosen so (ADR 0047).

**One collection of chunks.** `verify` first collects each distinct chunk that the
snapshots name, with its size. It reads the current snapshot first, and with `--all` the
older ones after it, newest first. Then:

- **Without `--contents`**, it lists the chunks in the bucket, and strikes out of the
  collection each one that has the right size. What is left is suspected. It is
  fetched as below.
- **With `--contents`**, it lists nothing. It fetches every chunk in the collection.
  A fetch shows a missing chunk and a wrong size too, so a listing would add nothing.

**Listing, not one `Head` for each chunk.** `verify` lists sixteen prefixes,
`chunks/0` to `chunks/f`, one after another, each with `List`'s `max` at 0. S3
returns up to 1,000 keys for each request, where a `Head` answers for one. On a
local bucket a `Head` reads the whole file. Sixteen parts bound what one
listing holds in memory and show progress. A part that fails ends the run. The S3
client has then tried the request four times, also if the connection broke while it read
the body of a reply (ADR 0050).

| Chunks in the bucket | List requests | `Head` requests it replaces |
|---|---|---|
| 30,000 | about 32 | 30,000 |
| 1,000,000 | about 1,000 | 1,000,000 |
| 10,000,000 | about 10,000 | 10,000,000 |

The listing also covers chunks that no snapshot names, so garbage adds to its
cost.

**Fetching a chunk.** At most two `Get` calls give the chunk's outcome. A sound chunk and
an absent one need no second call. Each `Get` accepts no more than the chunk's size (ADR
0051 §2). An object that is refused for this counts as *other bytes* of another length:

| The first `Get` | The second `Get` | Outcome |
|---|---|---|
| Bytes of the right length that hash to the name | none | sound |
| `store.ErrNotFound` | none | absent, and settled as below |
| Other bytes, or any other error | the right bytes | sound |
| Other bytes, or any other error | `store.ErrNotFound` | absent, and settled as below |
| Other bytes | other bytes | `wrong-size` if the second length differs, and `corrupt` if not |
| Other bytes, or any other error | any other error | `unchecked`, with the second error |
| Any other error | other bytes | `unchecked`, with the first error |

The second `Get` after an error is there for a fault that outlasts the S3 client's own four
tries, whose waits add up to 1.4 s. A run over millions of chunks can meet that on a
healthy bucket. When `verify` was built, the client did not try a body that broke off
again, and the second `Get` covered that too. Since ADR 0050 the client does. The last row
keeps the rule that wrong bytes are damage only if they came twice. There is no second
`Get` if the context is cancelled.

`verify` does not use `Head` for a chunk. `S3.Head` gives the size 0 when a reply has no
`Content-Length`, and a healthy chunk would then look damaged. So a suspected chunk that
has the right size but the wrong bytes is reported as `corrupt`, also without
`--contents`.

**Batches.** Chunks are fetched in batches of 64, in the order of the inodes that name
them. The current snapshot comes first, then the older ones, newest first. A chunk is
fetched for the first snapshot that names it, and for another one only as *A chunk whose
snapshot is gone* says. After each batch `verify` reports what it found, so the findings
appear during the run. An older snapshot is loaded again for this, if the collection still
holds chunks. If it is gone by then, it was pruned, and it is passed over. If it is there
and now fails its checks, the run ends with that error and status 3.

**An absent chunk is damage only if its snapshot is still there.** After a batch with
absent chunks, `verify` asks `Head` for the snapshot that names them:

- **The snapshot is there.** By the rule in §3 nothing may have deleted the chunks, so
  they are `missing`.
- **An older snapshot is gone.** It was pruned, and its absent chunks are put back.
- **The current snapshot is gone.** A long run meets this beside a busy mount, which
  prunes a snapshot about a minute after it wrote it. `verify` loads the snapshot that is
  current now, and this one answers for the rest of the current files. The absent chunks
  that it does not name are put back, and the others are fetched again. After the third
  such round the chunks are `unchecked`.
- **The `Head` fails.** The absent chunks are `unchecked`.

**A chunk whose snapshot is gone.** With `--all`, another snapshot that still exists can
name a chunk that the snapshot at hand no longer answers for. Without a rule for it, the
run could say `intact` although that snapshot is damaged. So such a chunk is **put back**:

- **What is put back:** an absent chunk, as above, and any other chunk that was not sound
  and that the new current snapshot does not name. Neither is counted or reported yet,
  unless the run stops with that batch because the bucket does not answer, as below.
- **When:** after the last batch of the snapshot at hand. If it were earlier, the same
  snapshot would take the chunk again.
- **What follows:** each older snapshot that is still to come and names the chunk fetches
  it again, and its outcome is settled for that snapshot. Chunks that are left after the
  last snapshot were named by pruned snapshots alone, and are dropped.

A sound chunk is never put back, because its bytes do not depend on who names it. Without
`--all` no snapshot follows, so a chunk that is put back is dropped.
`TestVerifyFetchesAgainForAnotherSnapshot` pins the rule.

The order matters: the chunk is looked for first, and the snapshot after it. Checking
each batch on its own matters too. A single check at the end of a long run would find
the snapshot pruned every time.

**An error is never "missing".** Only `store.ErrNotFound` from a `Get` of the chunk
itself means absent. If all 64 chunks of a full batch are `unchecked`, `verify` stops,
since the bucket is then not answering. The number does not add up over batches. Errors
that are spread over a long run leave their chunks `unchecked`, and the run goes on.

For this limit it does not matter why a chunk is `unchecked`: its `Get` failed, the `Head`
of the snapshot failed, or each snapshot was pruned. A chunk that would be put back with
such an outcome counts too. Otherwise a run could go on for days against a bucket that does
not answer, when a mount has deleted a large file meanwhile. An absent chunk that is put
back because its snapshot is gone does not count, since the bucket answered for it.

When the run stops, no later snapshot can settle the chunks of that batch. So those that
would be put back are counted as `unchecked` after all, and each has its line with its
error. The `epoch` of such a line is the one of the snapshot that was current when the run
started, because that snapshot named the chunk. So the number in the error is at least 64,
and the number of `unchecked` lines agrees with it.

**A bucket that is gone is never `intact`.** An older snapshot that is not found counts
as pruned, and its chunks can be dropped. But `store.ErrNotFound` also covers a bucket
that was deleted, and a disk that was unmounted. So `verify` reads the root pointer once
more, as the last step before it returns a nil error:

- **The root pointer is there.** The run is complete. Its content does not matter,
  because a mount can have moved it.
- **It is not found.** The run ends with the error that the same bucket gives when a
  command starts without a root pointer (§5).
- **Any other error.** The run ends with that error.

The step is the same for each run, also without `--all`, and also if damage was found. It
costs one small `Get`. The mount never deletes the root pointer, so a healthy bucket
always passes. `TestVerifyWhenTheBucketIsGone` pins the rule.

**False alarms.** No healthy bucket may be called damaged, also while a mount commits,
prunes and repairs. These rules say so, and each test in `internal/blobfs` pins one:

| Rule | Test |
|---|---|
| The chunks are listed after every snapshot is read (R1) | `TestVerifyListsChunksAfterTheSnapshots` |
| A listing alone gives no finding (R4) | `TestVerifyLooksAgainBeforeAFinding` |
| A mismatch is fetched twice | `TestVerifyFetchesAMismatchTwice` |
| An absent chunk is damage only if its snapshot is still there | `TestVerifyOfAChunkDeletedWithItsSnapshot` |
| A store error is never damage, and never `intact` | `TestVerifyErrorsAreNotDamage` |
| A snapshot that vanishes was pruned (R2, R3) | `TestVerifyWhenSnapshotsArePruned` |
| What an older build left is no damage | `TestVerifyAcceptsWhatOlderBuildsLeft` |
| All of it together, beside a mount that writes | `TestVerifyBesideAMount` |

**Concurrency.** The goroutine that calls `Verify` owns the collection, the counts and
the calls of `report`. For each batch it starts eight workers and waits for all of them.
A worker only fetches and hashes, and writes its outcome to the slots of its own chunks.
So no goroutine runs between two batches, or after `Verify` returns. An error from
`report`, a cancelled context and a batch that is all `unchecked` are looked at between
batches, and end the run there. A cancelled context is also looked at before each
listing part. If it is cancelled while a batch is fetched, the outcomes of that fetch give
no finding, not even `unchecked`, and `Verify` returns the context's error. A store that
obeys the context then answers with the cancellation, which says nothing about the bucket.
Nothing has to stop a worker.

**Memory.** `verify` holds the decoded snapshot, one entry of 36 bytes for each distinct
chunk, one listing part and eight chunks. With `--all` it holds one older snapshot more.
To name files it also needs one entry for each inode, but only once it has a finding. A
mount needs the same decoded snapshot, so a machine that can mount a bucket is about the
right size for `verify`.

**The size it is made for** is 10^7 chunks, which is 10 TB at the default chunk size.
These figures are calculated and not measured:

| | Without `--contents` | With `--contents` |
|---|---|---|
| Requests | about 10,000 lists | 10,000,000 fetches |
| Time, at 100 ms for a list and 100 MB/s | about 20 minutes | more than a day |
| Memory | about 3 GB | about 3 GB |

A run cannot be resumed. `--contents` is practical up to a few terabytes. For a larger
bucket it can still run for days beside a mount, because each batch is settled on its
own. None of this suits the redesign's 10^8 files.

**Interruption.** `verify` handles no signal. Ctrl-C ends it at once, as it ends `info`.
There is nothing to clean up, and each finding was printed soon after it was made. A
report without a `result=` line did not finish (§5).

**Left out of the first version:** the number of chunks that no snapshot names. #10 does
not ask for it. It belongs to #9, which must decide what such a chunk is.

### 5. Output and exit status

- **The report goes to stdout.** Log records and progress go to stderr,
  including ADR 0035's `starting` record. `verify` logs its progress there, at most once
  each 10 s, after a listing part or a batch. The record is `verify is running`, with
  `step="list chunks"` or `step="fetch chunks"`, and with `done` and `of`.
- **A breaking change to this is marked.** Scripts read these lines and statuses.
  So `CHANGES` marks with `BREAKING:` a change that can stop a script from reading
  them as before: a key, a first word or a status that is removed, renamed or
  given another meaning. A new key on a line is not such a change. This adds the
  commands' output to the first promise of ADR 0045 §1, which names the bucket
  format and the flags. README.md, *Compatibility*, says so from the pull request
  that brings the first command.
- **Lines hold `key=value` pairs**, as `--version`'s line does. There is no JSON
  form. Each finding of `verify` begins with one of these words: `missing`,
  `wrong-size`, `corrupt`, `namespace`, `snapshot` or `unchecked`.
- **Names are quoted.** File names, keys, the bucket and the writer are printed
  by `strconv.QuoteToASCII`. A client chooses file names, and a terminal would
  act on control characters in them.
- **Store errors are printed as `internal/store` gives them**, which ADR 0037
  has already made safe.
- **Each damaged chunk gives one line for each file** that uses it, with the
  byte offset of its first place in that file, and the number of places.
- **The last line of `verify` is the verdict.** A report without one did not finish, or
  could not start.

`info` on a healthy bucket:

```text
bucket="s3://my-filesystem" format=2 fsid=8121408871920731341
epoch=4182 committed=2026-12-13T09:14:02Z writer="alder/5120"
snapshot="snapshots/00000000000000004182-5be1c09a77d2-31f0….json.gz" snapshot-check=ok
files=10234 directories=812 symlinks=40 file-bytes=48318382080
chunk-size=1048576 chunks=29702 chunk-bytes=31138512896
snapshots=11
```

`snapshots`:

```text
epoch=4181 created=2026-12-13T09:13:57Z inodes=11085 check=ok current=no key="snapshots/…"
epoch=4182 created=2026-12-13T09:14:02Z inodes=11086 check=ok current=yes key="snapshots/…"
```

The rules for these lines:

- The keys have the order of the samples, with one space between pairs.
- `bucket`, `writer`, `snapshot` and `key` are quoted. `bucket` is the value that
  `--bucket` was given.
- Numbers are decimal. Times are UTC in whole seconds, as `2026-12-13T09:14:02Z`.
- `epoch` is the key's epoch in `snapshots`, and the root pointer's in `info`.
- `snapshots` prints its lines in key order, each as soon as it is known.
- A `damaged` or `missing` snapshot has `created=unknown inodes=unknown`. A log
  record on stderr gives the reason for a damaged one.
- On damage to the current snapshot, `info` prints only its first three lines, with
  `snapshot-check=damaged` or `snapshot-check=missing`.
- Each error is one ASCII line on stderr, after `strata: `. A control character or
  one outside ASCII is printed as its Go escape. A damaged root pointer can hold
  any bytes, and the error names its key.

`verify` on an intact bucket:

```text
result=intact complete=yes epoch=4182 all=no contents=no snapshots=1 chunks=29702 missing=0 wrong-size=0 corrupt=0 namespace=0 damaged-snapshots=0 unchecked=0
```

`verify` on a damaged one:

```text
missing epoch=4182 chunk=9f2c… size=1048576 file="/photos/2025/IMG_0412.jpg" offset=2097152 places=1
wrong-size epoch=4182 chunk=c41a… size=1048576 found=524288 file="/vm/disk.img" offset=7340032 places=2
wrong-size epoch=4182 chunk=c41a… size=1048576 found=524288 file="/vm/old.img" offset=7340032 places=1
result=damaged complete=yes epoch=4182 all=no contents=no snapshots=1 chunks=29702 missing=1 wrong-size=1 corrupt=0 namespace=0 damaged-snapshots=0 unchecked=0
```

The other kinds of finding:

```text
corrupt epoch=4182 chunk=77b0… size=1048576 file="/vm/disk.img" offset=0 places=1
unchecked epoch=4182 chunk=e5d3… size=1048576 error="…"
snapshot epoch=4175 key="snapshots/…" error="…"
namespace epoch=4182 error="directory inode 1 has the entry \"a\", which names no inode"
```

The samples shorten hashes, keys and errors with `…`. The commands print them whole.

The rules for `verify`'s lines, beside those above:

- **`epoch` on a finding** is the epoch of the snapshot that names the chunk or that is
  damaged. `epoch` in the last line is the epoch of the current snapshot when the run
  started. A lower epoch on a finding means that the current files do not have this
  damage.
- **`size` and `found`** are the length that the namespace gives and the length that the
  bucket holds.
- **`file` is a path from the root of the mount.** For an inode that no path reaches,
  `inode=N` stands in its place.
- **`unchecked` names no file**, because nothing is known to be wrong.
- **The last line counts distinct chunks**, not lines. `chunks` is the number that the
  run was to check, and `snapshots` the number of snapshots that it took them from.
  `namespace` and `damaged-snapshots` count lines. A snapshot gives each `namespace` text
  once.
- **`complete=no`** means that the run could not check everything. An error on stderr
  says why. If the run ended while it read the snapshots, `chunks` and `snapshots` count
  what it had read until then.
- **The order of the findings** is not promised.

Exit status:

| Status | Meaning | `result=` |
|---|---|---|
| 0 | Every check that was asked for passed | `intact` |
| 1 | Cannot tell: no filesystem, an unknown format, an error, or an incomplete run | `unknown` |
| 2 | The command line is wrong | none |
| 3 | Damage was found, even if the run is incomplete | `damaged` |

`info` and `snapshots` use the same statuses, without a `result=` line. `verify` prints
no such line either if it could not load the current snapshot. Statuses
0 to 2 mean what ADR 0049 §4 says for every command line. Status 3 is new.

**When there is no root pointer**, the commands list `snapshots/` and
`chunks/`:

- any chunk, or a snapshot of an epoch above 1: the root pointer is lost, which
  is damage;
- only snapshots of epoch 1: a first run was cut short or is still running, and no
  data is lost. This exits 1, and says so;
- neither, or a listing that fails: exit 1, "holds no filesystem" or the error.

**What `info` and `snapshots` do in each case.** "Lines" means one line for each
snapshot that the bucket holds:

| The bucket | `info` prints | Status | `snapshots` prints | Status |
|---|---|---|---|---|
| Healthy | six lines | 0 | lines | 0 |
| Format 1 | six lines, `format=1`, `unverifiable` | 0 | lines, `unverifiable` | 0 |
| Current snapshot damaged or missing | three lines, the error | 3 | lines, the error | 3 |
| Root pointer and current snapshot disagree | three lines, `damaged`, the error | 3 | lines, the error | 3 |
| Only an older snapshot damaged | six lines | 0 | lines | 3 |
| Root pointer lost, not readable as one, or of a version below 1 | the error | 3 | lines, all `current=no`, the error | 3 |
| First run cut short | the error | 1 | lines, all `current=no`, the error | 1 |
| Empty, or no object of strata's | the error | 1 | the error | 1 |
| Unknown format: a version above 2 | the error | 1 | the error | 1 |
| A store error | the error | 1 | lines so far, the error | 1, or 3 if damage was found before it |
| An older snapshot pruned during the run | six lines | 0 | lines without it | 0 |
| Root pointer moved at each of R2's starts | the error | 1 | the error | 1 |

The error is always on stderr.

**What `verify` does in each case:**

| The bucket | `verify` prints | Status |
|---|---|---|
| Healthy, in format 1 or 2 | `result=intact` | 0 |
| A chunk missing, of the wrong size or, with `--contents`, corrupt | its findings, `result=damaged` | 3 |
| A current namespace with a fault of §4 | its findings, `result=damaged` | 3 |
| An older snapshot damaged, without `--all` | `result=intact` | 0 |
| The same, with `--all` | a `snapshot` finding, `result=damaged` | 3 |
| Root pointer or current snapshot lost, damaged or in disagreement | the error | 3 |
| No filesystem, a first run cut short, or an unknown format | the error | 1 |
| A store error before the current snapshot is read | the error | 1 |
| A store error later | its findings so far, `complete=no`, the error | 1, or 3 if damage was found |
| An older snapshot that passed its checks fails them when it is loaded again | its findings so far, `result=damaged complete=no`, the error | 3 |
| The whole bucket gone during the run | its findings so far, `complete=no`, the error | 1, or 3 if damage was found |
| Only the root pointer gone during the run | its findings so far, `result=damaged complete=no`, the error | 3 |
| stdout cannot be written | nothing more | 1, or 3 if damage was found |

### 6. What the operator does next

The README gets one procedure for each finding. Each is true to ADR 0040 §8, to
ADR 0048 §5 and to #198, #199 and #200.

**`missing`, `wrong-size` or `corrupt`.** The README's procedure rests on these points:

- **The good copy can be in a running mount.** strata's cache, or the system's, can
  still hold the chunk. So each damaged file is copied out of the mount before anything
  is stopped. Such a read is checked, so a copy that succeeds is good, unless strata
  runs with `--verify-chunks=false`.
- **The restart empties both caches**, and what strata knows of the chunk. Without it, a
  mount that stored the chunk uploads nothing (ADR 0048 §5), and a cache can hide the
  damage from the read that must fail.
- **One byte is read at each printed offset**, with
  `dd if=FILE of=/dev/null bs=1 skip=OFFSET count=1`. The read fails, and makes the chunk
  `Suspect`. The next write of its bytes then uploads it, whatever the bucket holds. A
  missing chunk does not need this after a restart. The README asks for it all the same,
  because one rule for all three findings is harder to get wrong. Reading with `cat` is
  not enough, because `cat` stops at the first error.
- **The good contents go to a new file.** A write into the damaged file can fail (#198),
  and a cut inside the damaged chunk can stop every commit (#199).
- **Writing the same contents repairs the chunk for every file that uses it.** So the
  new file does not replace the damaged one at once. `verify` runs first, after a wait
  for the commit. If the file is no longer reported, it is whole again, with its owner
  and times, and the new file is removed.
- **A file that is still reported was another version.** Its chunk is not repaired. Only
  then is the new file renamed over the damaged one, if the operator wants that version.
- **What can be read of the damaged file is saved before that rename.** Its sound chunks
  can hold changes that the other version lacks. After the rename only older snapshots
  name them, and no tool can use those. The first point does not cover this: it applies
  only where strata was running.
- **The copies are kept until a complete run names no current file and has no `namespace`
  finding.** Such a finding names no file and leaves `complete=yes`, but the copies can
  then be the only safe ones. What was saved of a replaced file is kept for longer, since
  `verify` says nothing about its contents. The README does not ask for `result=intact`.
  A chunk that only an unreachable inode or an older snapshot names can stay damaged. The
  operator cannot repair it and need not, but it keeps the verdict at `damaged` and the
  status at 3. A run with `complete=no` proves nothing about a file that it does not name.

**The same, without a good copy:** the damaged part is lost, unless another file that
uses the chunk has a good copy. Copy out what can be read, then replace or remove the
file.

**A wrong root pointer or current snapshot.** What a writable mount that still runs
does at its next commits depends on what is wrong. `commitSealed` and `classifyRoot`
decide it (ADR 0022 §3):

| In the bucket | What the mount does |
|---|---|
| The snapshot is damaged or missing, and `root` is as the mount left it | The swap succeeds. The next commit repairs the bucket |
| `root` is altered, but names the same snapshot | The swap is refused, and a read shows the mount's own key. The commit after that repairs the bucket |
| `root` names another snapshot, or is gone | The mount goes to `Diverged` for good. It repairs nothing, refuses every change, and still serves reads |
| `root` is not a root pointer that this build reads | Every commit fails while it stays so. The mount stays `Writable` |

The operator cannot always tell these apart. `missing` can be a deleted snapshot, or a
`root` whose key was altered to one that never existed. Creating a file repairs the
first and makes the mount diverge in the second. The README therefore gives advice
that holds for each:

- **Copy files out first**, through the mount. A read changes nothing. After that, a
  mount that diverges costs no file that was copied. An unsaved change that any
  program makes would start the same commit, so creating a file adds no new danger.
- **Create a file only if `info` printed lines.** Without lines, `root` is gone or
  unreadable, no commit can repair it, and a commit can make the mount diverge.
- **Wait for three commit intervals.** One repair needs two commits.
- **`commit conflict` in the log**, or `still in doubt` at each commit, means that
  `root` is the object to restore.
- **Without a mount, the current line of `snapshots` names the object.** If that
  snapshot is sound, `root` is wrong. If it is not, restore the snapshot. If no copy
  of it exists, it may never have existed, and `root` is next.
- **Save what is replaced, and delete nothing.** An older `root` loses later changes,
  so it comes last where a snapshot could be restored.
- **After each restore, read the table again.** A `root` from a backup often names a
  snapshot that pruning has deleted since. The table then names that snapshot, which the
  same backup can hold. An older copy of `root` is right only if the table says `root`
  again.
- **Restart a mount after a restore, but copy every wanted file out first.** The
  restored `root` can name a snapshot from long before the damage. The bucket then
  lacks every change since that snapshot, also those that were committed. Only the
  running mount still shows them. A diverged mount cannot commit them. A mount that
  could not read `root` is still `Writable`, but in this case its final commit finds
  another key than its own, so it diverges too.
- **No choice by time.** `info` prints the `committed` time of the restored `root`,
  which tells the operator how much is missing. The README does not use it to choose
  files, because a renamed file, or one whose times were set back, does not show it.

No strata tool repairs a snapshot (#200) or rebuilds a root pointer (#221) yet.

**Damage only in an older snapshot:** nothing is needed. Pruning removes it.

**`namespace`:** this is a bug in strata, unless someone changed the bucket on purpose or
the snapshot is in format 1 and was damaged. Keep the bucket, copy out what can be
read, and report it.

**`unchecked`, or `result=unknown`:** nothing is known to be damaged. Correct
the error that was printed, and run the command again.

### 7. Where the code lives

**`internal/store`:**

```go
// Reader is the part of Store that reads. Every Store is one.
type Reader interface {
	Get(ctx context.Context, key string) ([]byte, error)
	Head(ctx context.Context, key string) (ObjectInfo, error)
	List(ctx context.Context, prefix, after string, max int) ([]ObjectInfo, error)
}
```

It has no `GetWithETag`, because a command swaps nothing, and R2 compares keys. So
`info` can describe a bucket whose endpoint returns no ETag, which a mount refuses
(ADR 0020 §2). `--check` is the test for that.

`Local.List` also skips an entry that disappears during the walk. Now one
snapshot pruned at that moment fails the whole listing. The object is gone, so
leaving it out is the true answer. If the root directory itself is missing, `List`
still fails.

A local listing has one more limit, which is not new. If another process deletes
entries from a directory while `List` reads it, the listing can lack a neighbour that
was there all the time. Go's own `os` package says so (*Sources*). It harms none of the
uses:

- **Pruning** deletes only keys that the listing showed. A skipped key makes it delete
  fewer, and a later pass finds it.
- **The empty-bucket check** (ADR 0039 §1) runs only without a root pointer. It goes
  wrong only if every entry of the bucket is skipped while another process deletes.
  The mount then creates a filesystem beside the rest, and replaces no object.
- **`snapshots`** can lack a line for an older snapshot, and `info` can count one too
  few, while a mount prunes. The current snapshot is read by its key, so neither
  calls it missing for this.

**`internal/blobfs`**, in new files, because the stored types are not exported:

```go
// SnapshotCheck says what a snapshot's own key and bytes show.
type SnapshotCheck string

const (
	CheckOK           SnapshotCheck = "ok"
	CheckUnverifiable SnapshotCheck = "unverifiable" // format 1: the key has no digest
	CheckDamaged      SnapshotCheck = "damaged"
	CheckMissing      SnapshotCheck = "missing" // the root pointer names it, and it is not there
)

// Info describes the filesystem in a bucket.
type Info struct {
	// From the root pointer.
	Format    int       // the format version, 1 or 2
	FSID      uint64
	Epoch     uint64
	Committed time.Time // when the root pointer was written, in UTC
	Writer    string    // which process wrote it, as that process named itself
	Snapshot  string    // the current snapshot's key

	// Check is CheckDamaged also when the root pointer and the snapshot
	// disagree.
	Check SnapshotCheck

	// From the current snapshot. An inode that no path reaches is counted.
	Files       int
	Directories int
	Symlinks    int
	FileBytes   uint64 // the sum of the file sizes, holes included
	ChunkSize   uint32
	Chunks      int    // distinct chunks, holes left out
	ChunkBytes  uint64 // their sizes, each chunk counted once

	Snapshots int // the snapshots that the bucket holds, the current one included
}

// Inspect reads the root pointer and the current namespace, and writes nothing.
//
// Its error wraps ErrNamespaceIntegrity when the root pointer or the current
// snapshot is damaged or the snapshot is missing. Format is then 0 if the root
// pointer could not be read as one, and Info is empty. Otherwise the fields from
// the root pointer and Check are set, and no others. With any other error Info is
// empty.
func Inspect(ctx context.Context, r store.Reader) (Info, error)

// SnapshotInfo describes one snapshot.
type SnapshotInfo struct {
	Key     string
	Epoch   uint64 // the epoch in the key, or the root pointer's if the key has none
	Check   SnapshotCheck
	Current bool // the root pointer named it when the run started

	// Created and Inodes are zero when Check is CheckDamaged or CheckMissing.
	Created time.Time // in UTC
	Inodes  int

	// Err says why Check is CheckDamaged or CheckMissing, and wraps
	// ErrNamespaceIntegrity. It is nil otherwise.
	Err error
}

// SnapshotsSkipped counts the objects under snapshots/ that Snapshots left out.
type SnapshotsSkipped struct {
	Pruned int // listed, and gone when they were read
	Other  int // keys that are not a snapshot's
}

// Snapshots calls each for every snapshot, in key order, and writes nothing. An
// error from each ends the run.
//
// The current snapshot is included, also when it is missing. A damaged older
// snapshot is no error: its SnapshotInfo says so. What is wrong with the root
// pointer or the current snapshot is returned after the last call of each, as
// Inspect returns it. So is a missing root pointer. If a store error or an error
// from each ends the run after one of these was found, the error wraps both.
// Otherwise the error from each is returned unchanged.
func Snapshots(ctx context.Context, r store.Reader, each func(SnapshotInfo) error) (SnapshotsSkipped, error)

// VerifyOptions says what Verify checks.
type VerifyOptions struct {
	All      bool // check the older snapshots too
	Contents bool // fetch every chunk, and compare its bytes with its name

	// Progress, if it is not nil, is called after each listing part and after each
	// batch of chunks.
	Progress func(step VerifyStep, done, total int)
}

// VerifyStep names what Verify is doing.
type VerifyStep string

const (
	StepList  VerifyStep = "list chunks"  // done and total count listing parts

	// total is the number of chunks in the collection when the fetches began, and
	// does not change. done is how many of them were fetched and not put back, so it
	// can go down, and it never passes total. The last call can be below total, if
	// chunks were dropped.
	StepFetch VerifyStep = "fetch chunks"
)

// FindingKind is the first word of a finding's line.
type FindingKind string

const (
	FindingMissing   FindingKind = "missing"    // the bucket does not hold the chunk
	FindingWrongSize FindingKind = "wrong-size" // the object's length is not the chunk's
	FindingCorrupt   FindingKind = "corrupt"    // the bytes do not hash to the name
	FindingNamespace FindingKind = "namespace"  // the snapshot contradicts itself
	FindingSnapshot  FindingKind = "snapshot"   // an older snapshot is damaged
	FindingUnchecked FindingKind = "unchecked"  // nothing is known about the chunk
)

// Finding is one line of Verify's report. A damaged chunk gives one Finding for each
// file that uses it.
type Finding struct {
	Kind  FindingKind
	Epoch uint64 // of the snapshot that names the chunk, or that is damaged

	// Of a chunk: missing, wrong-size, corrupt and unchecked.
	Chunk string // the hash
	Size  uint32 // the length that the namespace gives
	Found int    // the length that the bucket holds, for wrong-size alone

	// Of a file that uses the chunk: missing, wrong-size and corrupt.
	File   string // the path from the root, or "" if no path reaches the inode
	Inode  uint64
	Offset uint64 // of the chunk's first place in the file, in bytes
	Places int    // how many times the file uses the chunk

	Key string // of the snapshot, for snapshot alone
	Err error  // why, for namespace, snapshot and unchecked
}

// VerifyResult counts what Verify did and found. Snapshots is 0 if the current
// snapshot could not be loaded. Every other field is then 0 too.
type VerifyResult struct {
	Epoch     uint64 // of the current snapshot when the run started
	Snapshots int    // the snapshots whose chunks were collected
	Chunks    int    // the distinct chunks that they name

	// Distinct chunks, each counted once.
	Missing, WrongSize, Corrupt, Unchecked int

	Namespace        int // findings of this kind
	DamagedSnapshots int
}

// Damaged says whether a finding other than unchecked was made.
func (v VerifyResult) Damaged() bool

// Verify checks what opts asks for, and calls report for each finding, from the
// goroutine that called Verify. It writes nothing, and no goroutine outlives it.
//
// A nil error means that everything was checked. With any other error the run is
// incomplete, and the result holds what was found before it. A finding is counted before
// report is called, so a failed report does not hide damage. An error from report ends
// the run and is returned unchanged. What is wrong with the root pointer or the current
// snapshot is returned as Inspect returns it, also if the root pointer is gone at the end.
func Verify(ctx context.Context, r store.Reader, opts VerifyOptions, report func(Finding) error) (VerifyResult, error)

// ErrNoFilesystem is wrapped when the bucket holds no filesystem, and
// ErrRootLost when it holds one whose root pointer is gone.
var ErrNoFilesystem, ErrRootLost error
```

There is no type for the verdict. `cmd/strata` takes the exit status from `Damaged` and
the error, as for the other commands, and prints the word that belongs to that status. So
the two cannot disagree.

Two pull requests brought this, after the one of ADR 0049:

1. The commands `info` and `snapshots`, with the parsing of a command,
   `store.Reader`, the change to `Local.List` and the shared load checks below.
2. The command `verify`, with its names in the help, the README and the error for an
   unknown command.

**What each error wraps**, and its text where the text is new. The exit status
follows from it:

| Case | Wraps | Text | Status |
|---|---|---|---|
| The root pointer does not parse, its version is below 1, or it is above 64 KiB (ADR 0051 §2) | `ErrNamespaceIntegrity` | `New`'s, then the sentinel's | 3 |
| The root pointer and the snapshot fail a check of ADR 0038 §3 | `ErrNamespaceIntegrity` | `New`'s | 3 |
| The snapshot does not decode, which covers ADR 0051 §3 and §4, or has no root inode | `ErrNamespaceIntegrity` | `New`'s, then the sentinel's | 3 |
| The current snapshot is missing | `ErrNamespaceIntegrity` | `root pointer names snapshot "KEY", which is not in the bucket: ` and the sentinel's | 3 |
| The root pointer is lost | `ErrRootLost` | `blobfs: the root pointer is gone, but the bucket holds a filesystem's snapshots or chunks` | 3 |
| No filesystem | `ErrNoFilesystem` | `blobfs: the bucket holds no filesystem` | 1 |
| A first run was cut short | `ErrNoFilesystem` | the same, then `: it holds a first snapshot but no root pointer, so a first run was cut short or is still running` | 1 |
| An unknown format, a version above 2 | none of these | `New`'s | 1 |
| The root pointer moved at each start | none of these | `blobfs: the root pointer moved each time its snapshot was read: run the command again` | 1 |
| A store error | the store's error | `read root pointer: `, `read snapshot KEY: ` or `list snapshots: `, and the error. Without a root pointer, `the bucket holds no root pointer, and listing it failed: ` and the error | 1 |
| `verify` could not list the chunks | the store's error | `list chunks: ` and the error | 1, or 3 with damage |
| `verify` left chunks unchecked | none of these | `blobfs: chunks that could not be checked: N` | 1, or 3 with damage |

The last read of the root pointer in `verify` (§4) gives no new text. It uses the rows for
a lost root pointer, for no filesystem, for a root pointer that moved and for a store
error. Where a row says status 1, the status is 3 if damage was found before. If chunks
are `unchecked`, that error is returned and the last read is not made.

The texts of `verify`'s `error` values, where they are new:

| Finding | Text |
|---|---|
| `namespace` | `the root inode is not a directory` |
| `namespace` | `directory inode 1 has the entry "a", which names no inode` |
| `namespace` | `directory inode 5 has more than one name`, also for the root directory if it has one |
| `namespace` | `inode 2 names a chunk "xyz", which is not a hash` |
| `namespace` | `chunk HASH has the size 100 in inode 3, and another size elsewhere` |
| `unchecked`, after the third pruned snapshot | `each snapshot that names the chunk was pruned while it was checked` |

`New`'s errors do not change. Where one does not wrap `ErrNamespaceIntegrity`,
`Inspect` adds the sentinel after `: `. Two errors in one are joined with `; `, the
first one first. So status 3 holds when the run is incomplete, also because stdout
could not be written.

**`loadOrInit` shares its checks.** Three pure functions come out of it, and stay
in `commit.go`:

```go
// decodeRootPointer parses a root pointer and refuses a version that this build
// does not read. The second error is an unknownFormatError.
func decodeRootPointer(raw []byte) (rootPointer, error)

// checkSnapshotKey checks that the key that rp names has the shape of rp's
// version. For version 2 it returns the key's epoch and digest.
func checkSnapshotKey(rp rootPointer) (epoch uint64, digest string, err error)

// checkSnapshotBytes checks raw against the digest, decodes it, and checks it
// against rp and the key's epoch. For version 1 it only decodes.
func checkSnapshotBytes(raw []byte, rp rootPointer, epoch uint64, digest string) (*snapshot, error)
```

`loadOrInit` keeps its order, its store calls and its error texts. Its check for an
empty ETag stays between the first two, and its check for a root inode stays at the
end. Without this, a command and a mount could disagree about what is damaged.

`loadOrInit` is traced code, so ADR 0013 §8 applies: the first pull request adds
the three functions to `docs/tla/trace.tsv`, and its merge bar includes the model
checks. The trace pass was made against `b9a0685`: the nine rows that name
`loadOrInit` and the three functions hold. The model did not change, only its
comments.

**`cmd/strata`** gets the parsing and the printing:

```go
// splitCommand returns the command and its arguments, or "" and args.
func splitCommand(args []string) (name string, rest []string)

// runCommand runs one command and returns the exit status.
func runCommand(ctx context.Context, name string, args []string, stdout, stderr io.Writer) int
```

`runMain` calls `splitCommand`, and then `runCommand` or `run`. A command reads its
flags with `parseFlags`. `runMain`, `run` and `parseFlags` are ADR 0049 §6's.
`runCommand` refuses a name that it does not know. It prints a command's error and,
after a `usageError`, the line that names the help. `splitCommand` returns "" for an
empty first argument too, so `runMain` itself sends that one to `runCommand`.

A command's `FlagSet` is named `strata info`, `strata snapshots` or `strata verify`, and
the mount's `strata`. The text for a stray argument takes its subject from that name.
`verify` adds its two flags to its own `FlagSet`, after the shared ones.

No command installs a signal handler. A signal ends it at once, and it has nothing to
clean up.

**The state rule does not reach this.** The verdict is a function of the final
counts, and the steps run in one fixed order. A chunk is in the collection or struck out
of it, and its outcome is a value that is computed once. Neither has a next step that
depends on where it is now. **The policy rule does not
either.** Nothing decides about a caller: whoever holds the bucket's credentials
can already read it. No exemption is needed.

**What survives the redesign:** the command line, the output form, the exit
statuses, `store.Reader`, R1 to R5 and the rule on #9. The collection of chunks, which
is held in memory, does not.

### 8. Testing

Each test makes a filesystem in a `store.Local`, damages it, and runs a command.

- **Damage:** delete, shorten, lengthen or flip a bit in a chunk, a snapshot or
  the root pointer. Damage inside a namespace needs a doctored snapshot, stored
  under a key with its new digest, as ADR 0038 §12 describes.
- **Nothing is written:** each function of §7 runs over a store that has only the
  three methods of `store.Reader`. The directory has the same names and bytes
  before and after each command, for an empty, a healthy, a format-1 and a damaged
  bucket.
- **Each case of §5's tables** gives its lines and its status.
- **Errors are not damage:** a store that fails both `Get` calls of a chunk, one `Head`
  or one listing gives `unknown`, never `missing` and never `intact`. Damage together
  with an error gives `damaged` and `complete=no`. One failed `Get` of a chunk changes
  nothing.
- **A bucket that stops answering:** the run ends after a full batch of failures, also if
  the current snapshot was replaced by one that does not name those chunks.
- **A bucket that is gone:** it disappears during each phase of §4 that takes "not found"
  for a pruned snapshot. No such run returns a nil error.
- **Races:** each rule of §4's table on false alarms has the test that the table names.
  A chunk that is really missing is still found in each of them.
- **No damage is lost:** a chunk that was put back (§4) is found for the next snapshot
  that names it.
- **Cost:** no sound chunk is fetched twice, unless its first `Get` gave wrong bytes or an
  error. A healthy run without `--contents` fetches no chunk, and one with it lists no
  chunk.
- **Goroutines:** the suite runs under the race detector. No `Get` starts after `Verify`
  has returned.
- **Names:** a file name with an escape sequence or a newline prints as one
  ASCII line.
- **The command line:** each exit status, an unknown command, `--help`, and a
  stray argument in both forms. A refused command line opens no store.
- **A mount agrees:** `info` reports damage wherever `New` wraps
  `ErrNamespaceIntegrity`, and exits 0 on every bucket that `New` loads.
- **A mount is unchanged:** the tests of ADRs 0038 and 0039 pass as they are.

## Assumptions

Each is my judgement and not a stated requirement, except 1 and 2. They were my
proposals, and *Context* says who decided them since.

1. **The default scope is the current namespace.** The issue says "every
   referenced chunk" and does not say from which snapshots. The owner decided it.
2. **`ls` is left out.** The issue proposes it, but its done-when list does not.
   The session decided it.
3. **What counts as a breaking change to the output** (§5), and that a new key on a
   line does not. That such a change is marked is the session's decision.
4. **The numbers:** sixteen listing parts, eight workers, batches of 64, three tries for
   R2 and for an absent chunk, two `Get` calls for a chunk, and a 10 s progress interval.
   None is measured. Each is a constant, because nothing shows yet that an operator needs
   to change one. A bucket that accepts requests and never answers is given up after one
   batch, about 32 minutes: eight rounds, each with two `Get` calls of four tries of 30 s.
   If it stops answering in the middle of a batch, the next one is needed too. A bucket
   that refuses the connection is given up after less than a minute. Since ADR 0054, the
   30 s are 30 s without progress, so a bucket that answers slowly but steadily is not
   given up.
5. **Exit status 3 for damage.** The issue asks only for non-zero. A script must
   be able to tell damage from an endpoint that is down.
6. **No JSON.** The issue does not ask for it. The `key=value` lines are easy to
   search, and the exit status carries the verdict.
7. **A lost root pointer is damage**, by the README's own test for one. A bucket
   with only epoch-1 snapshots is not.
8. **This ADR does not change the S3 client's connection settings.** When it was
   written, the client kept Go's default of two idle connections for each host, so
   eight workers opened new ones often. That cost time and not correctness. Since
   ADR 0063 §9 the client keeps up to 128, which is enough for the eight workers.
9. **Listings are consistent.** AWS documents it. I have no such source for Dell
   ECS. The second look with `Get` means that a late listing cannot cause a
   false finding there, but a stale one could hide a deletion.
10. **An unreachable inode keeps its chunks referenced**, because a mount keeps
    the inode. Its findings print `inode=N` in place of `file=`.
11. **The cost of a large loss.** If a whole prefix was deleted, the `Get` calls equal
    the chunks lost. Each batch with a finding also searches the namespace once for the
    files. This is slow, but it is correct, and it happens only on a badly damaged
    bucket.
12. **A root pointer that does not parse is damage**, status 3, although `New` does
    not wrap `ErrNamespaceIntegrity` for it. The object is there and is not a root
    pointer. A future format that is not JSON of this shape would be called damage
    too, so ADR 0045 §2's new version number must stay readable as one. A version
    below 1 is damage for the same reason. No build wrote one, and `null`, `{}` and
    any JSON without a version decode as 0. The error keeps `New`'s text.
13. **`missing` is a fourth value of the check.** A missing object has other causes
    than a damaged one. One of them is a `root` that names a snapshot that never
    existed (§6).
14. **`info` does not read the older snapshots**, so it exits 0 when only one of
    them is damaged. No file is affected, and `snapshots` finds it.
15. **`snapshots` can call a snapshot damaged that a mount loads.** A format-1 root
    pointer can name a key without a digest whose bytes say format 2. No build
    writes that, and a mount loads a format-1 snapshot without a check.
16. **An object under `snapshots/` that is no snapshot is logged, not judged.** It is
    not damage, and nothing says whose it is.
17. **A failed listing in `info` gives no lines**, although the namespace was read.
    One rule for every store error is easier to rely on in a script.
18. **The error texts of §1 and §7** are mine, as are the help texts.
19. **Three commit intervals in §6** cover the two commits that a repair can need, and
    one more. A commit of a large filesystem can take longer, so the README looks at
    the log before it restores anything.
20. **No `result=` line without a current snapshot.** Nothing was checked then, and
    `info` describes that damage. The exit status still tells damage from not knowing.
21. **A format-1 bucket can be `intact`.** Its snapshot cannot be checked against a
    digest, but its chunks can. `info` says `unverifiable`, and README.md says what
    `intact` means there.
22. **An entry that names no inode is damage**, whoever wrote it. No client can open that
    name (ADR 0024 §3).
23. **`--contents` replaces the listing.** Missing chunks then appear during the whole
    run and not at its start. An operator who wants them first runs `verify` without
    `--contents` first.
24. **A failed listing ends the run**, and the suspected chunks are not fetched. The
    command must be run again in any case.
25. **The time and memory in §4** are my calculations. The memory takes about 100 bytes
    for each chunk reference in the decoded snapshot, the same again while it is decoded,
    and up to 90 for an entry of the collection.
26. **An object of a very large size under a chunk's name** is not read whole. Since ADR
    0051 §2 it is refused and is `wrong-size`. Its `found` is the object's length, or the
    least that it can be if the server did not give the length.
27. **A snapshot is read once before it is called damaged**, in all three commands, where
    a chunk is fetched twice. A mount also judges it from one read. An operator can run
    the command again.
28. **A bucket that answers some requests is worth going on with.** If half of the chunks
    fail, the run goes to its end and prints a line for each of them. It is slow, but the
    operator sees the lines and can stop it.
29. **A bucket that disappears and comes back during one run is not noticed.** The last
    read of the root pointer then succeeds. A check at each snapshot that is not found
    would leave the same gap, only smaller.

## Alternatives considered

- **More flags, as `--check` is.** Flags that exclude each other need a rule for
  each pair, as `--read-only` and `--check` already do. The issue asks for
  subcommands.
- **A `mount` command, with plain `strata --bucket` removed.** More regular, but
  it breaks every mount command line and gains nothing that an operator needs.
  `mount` can be added later beside the old form.
- **Moving `--check` to a command.** The same cost. CI and the README use it.
- **A read-only `blobfs.New` underneath the commands.** It refuses a damaged
  bucket with one error, where the commands must describe it, and it starts a
  mount's caches and state for nothing.
- **One `Head` for each chunk.** About a thousand times more requests, and a
  full read of each file on a local bucket.
- **One listing of all of `chunks/`.** It holds every entry in memory at once
  and shows no progress.
- **Paging with a positive `max`.** `Local.List` walks the whole tree on each
  call, so paging a local bucket costs the square of its size.
- **Checking all snapshots by default.** It loads up to eleven namespaces and
  reports damage that affects no current file.
- **`--contents` by default.** It downloads all the data, which costs money and
  hours on a large bucket.
- **Trusting one listing.** It is simpler now, but wrong once #9 deletes chunks
  during a run.
- **Settling a suspected chunk with `Head`.** It saves the bytes of one chunk for each
  suspect, but a reply without a length would make a false `wrong-size`.
- **Workers that run for the whole command**, fed by a channel. They lose no time at the
  end of a batch, which costs perhaps a tenth. But an error, a failed write and Ctrl-C
  would each have to stop them in the middle.
- **A signal handler that prints a partial verdict.** The findings are already printed,
  and the missing `result=` line says that the run did not finish.
- **Trying an `unchecked` chunk again at the end.** The S3 client's own tries (ADR 0050) and
  the second `Get` cover a broken connection. For a longer fault, a new run does the same
  with no more code.
- **A limit on all `unchecked` chunks together.** It was 64. A few errors among millions of
  good fetches would stop a run of a day, as if the bucket did not answer.
- **Looking for the root pointer at each snapshot that is not found.** There are three
  such places, and one step at the end covers them all.
- **`fsck`'s exit statuses**, where 1 means errors corrected and 4 means errors
  left. Status 1 already means failure in strata, and nothing here corrects.
- **Separate copies of the load checks.** This avoids the trace update, but then
  `verify` could pass a bucket that a mount refuses.
- **Repair in `verify`.** The right bytes of a damaged chunk are not in the
  bucket, so there is nothing to repair from.

## Consequences

- An operator can find hidden damage, from a schedule if wanted, while the
  filesystem is in use.
- `verify` without `--contents` does not find a chunk whose bytes changed and
  whose size did not. Its verdict line says `contents=no`.
- The output lines and exit statuses become something that scripts read, and a
  breaking change to them is marked (§5).
- `verify` finds a missing chunk that no read has found. A mount that stored the
  chunk does not learn of it from `verify`, so §6 needs its restart.
- #10 gives no recovery tool. README.md and the ADRs that named it as the home of
  one now name #221.

## What this does not decide

- **Deleting chunks** (#9). This gives it the collection of named chunks, the listing
  and the rule in §3. It does not count the unreferenced chunks, and it does not say when one
  chunk is old enough to delete. A running mount can also start to use an old
  unreferenced chunk again, through `Known` or a `Head`, so age alone does not
  make a deletion safe.
- **Repairing a snapshot** (#200), **or rebuilding a lost root pointer** (#221).
- **The damaged-chunk defects** #198 and #199.
- **`ls`, JSON output and metrics** (#13).
- **How `verify` works at the redesign's scale**, where entries for every chunk do
  not fit in memory.

## Sources

- Amazon S3, *ListObjectsV2*:
  <https://docs.aws.amazon.com/AmazonS3/latest/API/API_ListObjectsV2.html>. It
  returns "some or all (up to 1,000) of the objects in a bucket with each
  request", gives each object's `Size`, and needs `s3:ListBucket`.
- Amazon S3, *What is Amazon S3?*, data consistency model:
  <https://docs.aws.amazon.com/AmazonS3/latest/userguide/Welcome.html>. "Any
  read (GET or LIST request) that is initiated following the receipt of a
  successful PUT response will return the data written by the PUT request."
- Go, package `flag`: <https://pkg.go.dev/flag>. A `FlagSet` serves subcommands.
  ADR 0049 cites the rest.
- Go, package `strconv`: <https://pkg.go.dev/strconv>. `QuoteToASCII` escapes
  non-ASCII and non-printable characters.
- Go, package `net/http`: <https://pkg.go.dev/net/http>.
  `DefaultMaxIdleConnsPerHost` is 2.
- Go, `os/removeall_at.go`:
  <https://github.com/golang/go/blob/master/src/os/removeall_at.go>. "Removing files
  from the directory may have caused the OS to reshuffle it. Simply calling
  Readdirnames again may skip some entries." It refers to Go issue 20841.
- `fsck(8)`: <https://man7.org/linux/man-pages/man8/fsck.8.html>. Its exit
  statuses, rejected above.
- ADRs 0011, 0013, 0017, 0019, 0022, 0035 to 0040, 0045 and 0047 to 0049, and the
  code at `15cbaa5` and `8788dc8`.
