# 0046. Admin commands read the bucket and never write it

**Status:** Accepted
**Date:** 2026-12-13
**Issue:** #10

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

- **`verify` comes later** (§7). Until then it is an unknown command, and no help
  text and no README names it.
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
- **Flags of `verify` alone:** `--all` and `--contents` (§4). They have no letter.
- **No `--read-only` flag.** A command is always read-only, and the flag would
  suggest that it can be otherwise.
- **A flag that the command does not have** is unknown, with ADR 0049's text:
  `strata info --listen X` gives `unknown flag "--listen"`.
- **A refused command line** prints the error and one more line, which names the
  help to read. For a command it is `Run "strata info --help" to list the flags.`
  For an unknown command it is the mount's, `Run "strata --help" to list the flags.`
- **A command checks in this order:** its flags, `--help`, the `starting` record,
  a missing `--bucket`, a wrong `--bucket`. It opens the store only then.

These texts come with the commands, each after `strata: `:

| Command line | Text |
|---|---|
| `strata x` | `unknown command "x": the commands are info and snapshots` |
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

Commands, which read the bucket and never write it:
  info        show the filesystem in the bucket
  snapshots   list the snapshots in the bucket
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
hold affects no file that a user can open.

**The checks, in order:**

1. **The root pointer and the current snapshot**, by the checks that a mount
   makes (ADR 0038 §3), through the same functions (§7).
2. **The namespace.** Each of these is damage:
   - the chunk size is zero;
   - there is no root inode, or it is not a directory;
   - an inode's number differs from its key;
   - a directory entry names no inode;
   - a directory is reached twice, or from itself;
   - a chunk hash is not 64 lowercase hexadecimal digits;
   - a chunk is longer than the chunk size.
3. **Every distinct chunk exists and has the right size.**
4. **With `--contents`, every distinct chunk hashes to its name.** Each is
   fetched once. A mismatch is fetched a second time before it is reported, so
   that a bad transfer is not called a bad object. An object of the wrong size
   is not fetched.

An inode that no path reaches is a note and not damage, because builds before
ADR 0017 left such inodes. Link counts are not checked. A name that holds U+FFFD
gives no finding, because nothing tells a name that v0.1.0 changed from one that
was chosen so (ADR 0047).

**Listing, not one `Head` for each chunk.** `verify` lists sixteen prefixes,
`chunks/0` to `chunks/f`, one after another, each with `List`'s `max` at 0. S3
returns up to 1,000 keys for each request, where a `Head` answers for one. On a
local bucket a `Head` reads the whole file. Sixteen parts bound what one
listing holds in memory and show progress. A part that fails is listed once
more.

| Chunks in the bucket | List requests | `Head` requests it replaces |
|---|---|---|
| 30,000 | about 32 | 30,000 |
| 1,000,000 | about 1,000 | 1,000,000 |

The listing also covers chunks that no snapshot names, so garbage adds to its
cost.

**Memory.** The decoded snapshot, one set entry for each distinct chunk, and
one listing part. With `--all`, one older snapshot more. The marks are keyed by
the 32 hash bytes. This suits the PoC, whose mount holds the same namespace in
memory. It does not suit the redesign's 10^8 files.

**Settling a suspected chunk.** When the listing ends, `verify`:

1. reads the root pointer again, and loads its snapshot if the key has changed;
2. asks `Head` for each suspected chunk that this namespace names;
3. asks `Head` for the snapshot itself.

If the snapshot is still there, the result of step 2 stands, and the files are
named from this namespace. If it is gone, the three steps are repeated, at most
three times in all. After that the chunks are reported as `unchecked`. A chunk
that this namespace no longer names is dropped.

With `--all`, the same is done for older snapshots, newest first. A chunk that a
newer namespace already accounted for is not repeated. A chunk that only
pruned snapshots named is dropped.

**An error is never "missing".** Only `store.ErrNotFound` means absent, and
only for a `Head` or `Get` of one key. Any other error makes the chunk
`unchecked`. A listing part that fails twice makes the run incomplete. After
100 unchecked chunks `verify` stops, since the bucket is then not answering.

**Concurrency.** Eight workers make the `Head` and `Get` calls. They hold at
most eight chunks in memory.

**Interruption.** SIGINT and SIGTERM end the run. It prints what it has settled,
and says that it is incomplete. Corrupt chunks fetched twice are settled.

**Unreferenced chunks.** A complete `verify --all` also prints how many chunks no
snapshot names, and their bytes. That is what #9 would consider. It is not
damage. On a mounted bucket it includes uploads that no commit names yet, and
the output says so. It is not printed if a snapshot could not be read. `info`
does not print it, because it needs a listing of every chunk.

### 5. Output and exit status

- **The report goes to stdout.** Log records and progress go to stderr,
  including ADR 0035's `starting` record. Progress is one record each 10 s.
- **A breaking change to this is marked.** Scripts read these lines and statuses.
  So `CHANGES` marks with `BREAKING:` a change that can stop a script from reading
  them as before: a key, a first word or a status that is removed, renamed or
  given another meaning. A new key on a line is not such a change. This adds the
  commands' output to the first promise of ADR 0045 §1, which names the bucket
  format and the flags. README.md, *Compatibility*, says so from the pull request
  that brings the first command.
- **Lines hold `key=value` pairs**, as `--version`'s line does. There is no JSON
  form. Each finding of `verify` begins with one of these words: `missing`,
  `wrong-size`, `corrupt`, `namespace`, `snapshot`, `root`, `unchecked` or
  `note`.
- **Names are quoted.** File names, keys, the bucket and the writer are printed
  by `strconv.QuoteToASCII`. A client chooses file names, and a terminal would
  act on control characters in them.
- **Store errors are printed as `internal/store` gives them**, which ADR 0037
  has already made safe.
- **Each damaged chunk gives one line for each file** that uses it, with the
  byte offset of its first place in that file, and the number of places.
- **The last line is the verdict.** A report without one did not finish.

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
result=intact epoch=4182 complete=yes snapshots=1 inodes=11086 chunks=29702 missing=0 wrong-size=0 corrupt=0 namespace=0 unchecked=0 contents=no
```

`verify` on a damaged one:

```text
missing chunk=9f2c… size=1048576 file="/photos/2025/IMG_0412.jpg" offset=2097152 places=1
wrong-size chunk=c41a… size=1048576 found=524288 file="/vm/disk.img" offset=7340032 places=2
wrong-size chunk=c41a… size=1048576 found=524288 file="/vm/old.img" offset=7340032 places=1
result=damaged epoch=4182 complete=yes snapshots=1 inodes=11086 chunks=29702 missing=1 wrong-size=1 corrupt=0 namespace=0 unchecked=0 contents=no
```

The samples shorten hashes with `…`. The commands print them whole.

Exit status:

| Status | Meaning | `result=` |
|---|---|---|
| 0 | Every check that was asked for passed | `intact` |
| 1 | Cannot tell: no filesystem, an unknown format, an error, or an incomplete run | `unknown` |
| 2 | The command line is wrong | none |
| 3 | Damage was found, even if the run is incomplete | `damaged` |

`info` and `snapshots` use the same statuses, without a `result=` line. Statuses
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

### 6. What the operator does next

The README gets one procedure for each finding. Each is true to ADR 0040 §8, to
ADR 0048 §5 and to #198, #199 and #200.

**`missing`, `wrong-size` or `corrupt`, with a good copy of the file:**

> **Caution:** Do not write into the damaged file, and do not shorten it. A
> write in place can fail (#198), and a cut inside the damaged chunk can stop
> every commit (#199).

1. Unmount, stop strata, start it without `--read-only` and without
   `--verify-chunks=false`, and mount again. This empties strata's cache and the
   client's, and what strata knows of the chunk.
2. For `wrong-size` and `corrupt`, read the file at each offset that `verify`
   printed: `dd if=FILE of=/dev/null bs=1 skip=OFFSET count=1`. This changes
   nothing in the file. Make sure that each read fails with an I/O error.
3. Copy the good file to a new name beside the damaged one.
4. Rename the new file over the damaged one.
5. Run `verify` again, with `--contents` if the finding was `corrupt`. Make sure
   that it prints `result=intact`.

Step 1 is all that a missing chunk needs before the copy. A mount that has just
started looks for each chunk that is written, finds no object, and uploads it.
v0.1.1's README gives the same advice. Without the restart, a mount that stored
the chunk and has not seen that it is gone uploads nothing, and a cache can hide
the loss from a read (ADR 0048 §5).

A damaged chunk needs step 2 too, which marks it `Suspect`. Without it, strata
finds an object under the chunk's name and uploads nothing. Reading the whole
file with `cat` is not enough, because `cat` stops at the first error.

**The same, without a good copy:** the damaged part is lost. Copy out what can
be read, then remove the file.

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

**`namespace`:** this is a bug in strata. Keep the bucket, copy out what can be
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

// Verify checks what opts asks for and calls report for each finding, from one
// goroutine. A non-nil error means that the run is incomplete; the result still
// holds what was found.
func Verify(ctx context.Context, r store.Reader, opts VerifyOptions, report func(Finding) error) (VerifyResult, error)

// Verdict is Intact, Damaged or Unknown, from the result's counts alone.
func (v VerifyResult) Verdict() Verdict

// ErrNoFilesystem is wrapped when the bucket holds no filesystem, and
// ErrRootLost when it holds one whose root pointer is gone.
var ErrNoFilesystem, ErrRootLost error
```

Two pull requests bring this, after the one of ADR 0049:

1. The commands `info` and `snapshots`, with the parsing of a command,
   `store.Reader`, the change to `Local.List` and the shared load checks below.
2. The command `verify`, with its names in the help, the README and the error for an
   unknown command. It settles the fields of `VerifyOptions`, `Finding` and
   `VerifyResult` from §4 and §5.

**What each error wraps**, and its text where the text is new. The exit status
follows from it:

| Case | Wraps | Text | Status |
|---|---|---|---|
| The root pointer does not parse, or its version is below 1 | `ErrNamespaceIntegrity` | `New`'s, then the sentinel's | 3 |
| The root pointer and the snapshot fail a check of ADR 0038 §3 | `ErrNamespaceIntegrity` | `New`'s | 3 |
| The snapshot does not decode, or has no root inode | `ErrNamespaceIntegrity` | `New`'s, then the sentinel's | 3 |
| The current snapshot is missing | `ErrNamespaceIntegrity` | `root pointer names snapshot "KEY", which is not in the bucket: ` and the sentinel's | 3 |
| The root pointer is lost | `ErrRootLost` | `blobfs: the root pointer is gone, but the bucket holds a filesystem's snapshots or chunks` | 3 |
| No filesystem | `ErrNoFilesystem` | `blobfs: the bucket holds no filesystem` | 1 |
| A first run was cut short | `ErrNoFilesystem` | the same, then `: it holds a first snapshot but no root pointer, so a first run was cut short or is still running` | 1 |
| An unknown format, a version above 2 | none of these | `New`'s | 1 |
| The root pointer moved at each start | none of these | `blobfs: the root pointer moved each time its snapshot was read: run the command again` | 1 |
| A store error | the store's error | `read root pointer: `, `read snapshot KEY: ` or `list snapshots: `, and the error. Without a root pointer, `the bucket holds no root pointer, and listing it failed: ` and the error | 1 |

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

A command's `FlagSet` is named `strata info` or `strata snapshots`, and the mount's
`strata`. The text for a stray argument takes its subject from that name.

`info` and `snapshots` install no signal handler. A signal ends them at once, and
they have nothing to clean up.

**The state rule does not reach this.** The verdict is a function of the final
counts, and the steps run in one fixed order. **The policy rule does not
either.** Nothing decides about a caller: whoever holds the bucket's credentials
can already read it. No exemption is needed.

**What survives the redesign:** the command line, the output form, the exit
statuses, `store.Reader`, R1 to R5 and the rule on #9. The walk and the marks do
not.

### 8. Testing

Each test makes a filesystem in a `store.Local`, damages it, and runs a command.

- **Damage:** delete, shorten, lengthen or flip a bit in a chunk, a snapshot or
  the root pointer. Damage inside a namespace needs a doctored snapshot, stored
  under a key with its new digest, as ADR 0038 §12 describes.
- **Nothing is written:** each function of §7 runs over a store that has only the
  three methods of `store.Reader`. The directory has the same names and bytes
  before and after each command, for an empty, a healthy, a format-1 and a damaged
  bucket.
- **Each case of §5's table** gives its lines and its status.
- **Errors are not damage:** a store that fails one `Get`, one `Head` or one
  listing gives `unknown`, never `missing` and never `intact`. Damage together
  with an error gives `damaged` and `complete=no`.
- **Races:** a store that commits and prunes between two calls never produces a
  finding on a healthy bucket. A chunk that is really missing is still found.
- **Cost:** no distinct chunk is fetched twice unless it mismatched, and a
  healthy run makes no `Head` of a chunk.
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
4. **The numbers:** sixteen listing parts, eight workers, three tries for R2 and
   for settling, 100 unchecked chunks, and a 10 s progress interval. None is
   measured.
5. **Exit status 3 for damage.** The issue asks only for non-zero. A script must
   be able to tell damage from an endpoint that is down.
6. **No JSON.** The issue does not ask for it. The `key=value` lines are easy to
   search, and the exit status carries the verdict.
7. **A lost root pointer is damage**, by the README's own test for one. A bucket
   with only epoch-1 snapshots is not.
8. **The S3 client keeps its connection settings.** Go keeps two idle
   connections for each host by default, so eight workers open new ones often.
   That costs time and not correctness.
9. **Listings are consistent.** AWS documents it. I have no such source for Dell
   ECS. The second look with `Head` means that a late listing cannot cause a
   false finding there, but a stale one could hide a deletion.
10. **An unreachable inode keeps its chunks referenced**, because a mount keeps
    the inode. Its findings print `inode=N` in place of `file=`.
11. **The bound on settling a large loss.** If a whole prefix was deleted, the
    `Head` calls equal the chunks lost. This is slow, but it is correct, and it
    happens only on a badly damaged bucket.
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

- **Deleting chunks** (#9). This gives it the walk, the marks, the count of
  unreferenced chunks and the rule in §3. It does not say when an unreferenced
  chunk is old enough to delete. A running mount can also start to use an old
  unreferenced chunk again, through `Known` or a `Head`, so age alone does not
  make a deletion safe.
- **Repairing a snapshot** (#200), **or rebuilding a lost root pointer** (#221).
- **The damaged-chunk defects** #198 and #199.
- **`ls`, JSON output and metrics** (#13).
- **How `verify` works at the redesign's scale**, where marks for every chunk do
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
