# 0046. Admin commands read the bucket and never write it

**Status:** Proposed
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
  command. Otherwise the command line is the mount's.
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
- **`strata <command> --help`** prints that command's flags, and `strata --help`
  also lists the commands. Both print on stdout and exit 0.
- **The line after a refused command** names the command's own help:
  `Run "strata verify --help" to list the flags.`
- **Two texts come with the commands.** The first is for an unknown command. The
  second replaces ADR 0049's `strata takes only flags` when the stray argument is
  the name of a command:

```text
strata: unknown command "x": the commands are info, snapshots and verify
strata: unexpected argument "verify": a command comes first, as in "strata verify --bucket BUCKET"
```

A wrong word order thus never starts a writable mount.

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

- the number of files, directories and symbolic links;
- the sum of the file sizes;
- the distinct chunks and their bytes, counted once each.

It says `snapshot-check=unverifiable` for a format-1 bucket, and still exits 0.

`snapshots` works without a root pointer, so it can show what is left of a
filesystem that lost one. Its check is `ok`, `damaged` or `unverifiable`:

- **`damaged`:** the bytes do not hash to the key, do not decode, or disagree
  with the key's epoch; or the key has no digest but the body says format 2.
- **`unverifiable`:** the key has no digest and the body says format 1.

This tells #200 which snapshots a repair could use.

### 3. Why a command is safe on a mounted bucket

**It cannot write.** There are three barriers:

1. The code takes a new interface, `store.Reader`, which has only `Get`,
   `GetWithETag`, `Head` and `List`. A write does not compile.
2. The value passed is a `store.ReadOnly`, which refuses every write.
3. The store is opened as `--read-only` opens it, so a missing local directory
   is refused and not created (ADR 0036 §3).

No command calls `blobfs.New`. So no command creates a filesystem, upgrades a
format-1 bucket, or prunes.

**It cannot mistake a live mount's work for damage.** These rules say how:

- **R1. Read in commit order.** Read the root pointer, then its snapshot, then
  list the chunks. Every chunk that the snapshot names was stored before the
  snapshot was, so a later listing must show it.
- **R2. A vanished current snapshot is read again.** If the snapshot is not
  found, read the root pointer again. If it names another key, start again, at
  most three times in all. If it names the same key, the snapshot is missing,
  which is damage: a prune pass never deletes that one (ADR 0019).
- **R3. A vanished older snapshot was pruned.** It is skipped and counted.
- **R4. A second look before a finding.** A chunk that the listing lacks, or
  shows with the wrong size, is only suspected. §4 says how it is settled.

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
- only snapshots of epoch 1: a first run was cut short, and no data is lost. This
  exits 1, and says so;
- neither, or a listing that fails: exit 1, "holds no filesystem" or the error.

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

**A damaged or missing current snapshot:**

> **Caution:** If a writable strata is still running on this bucket, do not stop
> it. Its memory holds the namespace that the bucket has lost.

- **If one is running**, create a file through its mount. Its next commit
  writes a new snapshot. Then run `info`, and make sure that it exits 0.
- **If none is running**, change nothing in the bucket. Restore the object from
  a backup or an object version. No strata tool repairs it yet (#200).

**A lost root pointer:** change nothing in the bucket. Restore the object `root`
from a backup or an object version. A running mount cannot write it back, since
it takes the loss for another writer and diverges (ADR 0022). It still serves
reads, so copy the files out through it before you stop it. A tool that rebuilds
the root pointer is #221.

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
	GetWithETag(ctx context.Context, key string) (data []byte, etag string, err error)
	Head(ctx context.Context, key string) (ObjectInfo, error)
	List(ctx context.Context, prefix, after string, max int) ([]ObjectInfo, error)
}
```

`Local.List` also skips an entry that disappears during the walk. Now one
snapshot pruned at that moment fails the whole listing. The object is gone, so
leaving it out is the true answer.

**`internal/blobfs`**, in new files, because the stored types are not exported:

```go
// Inspect reads the root pointer and the current namespace.
func Inspect(ctx context.Context, r store.Reader) (Info, error)

// Snapshots calls each for every snapshot, in key order.
func Snapshots(ctx context.Context, r store.Reader, each func(SnapshotInfo) error) error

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
   `store.Reader`, the change to `Local.List` and the shared load checks below. It
   settles the fields of `Info` and `SnapshotInfo` from §2 and §5.
2. The command `verify`. It settles the fields of `VerifyOptions`, `Finding` and
   `VerifyResult` from §4 and §5.

Damage to the root pointer or a snapshot wraps `ErrNamespaceIntegrity`.

**`loadOrInit` shares its checks.** Three pure functions come out of it: decode
the root pointer, check its key's shape, and check a snapshot's bytes against
the key and the root pointer. `loadOrInit` keeps its order, its store calls and
its error texts. Without this, `verify` and a mount could disagree about what is
damaged. `loadOrInit` is traced code, so ADR 0013 §8 applies: the first pull
request updates `docs/tla/trace.tsv`, and its merge bar includes the model
checks.

**`cmd/strata`** gets the parsing and the printing:

```go
// splitCommand returns the command and its arguments, or "" and args.
func splitCommand(args []string) (name string, rest []string)

// runCommand runs one command and returns the exit status.
func runCommand(ctx context.Context, name string, args []string, stdout, stderr io.Writer) int
```

`runMain` calls `splitCommand`, and then `runCommand` or `run`. A command reads its
flags with `parseFlags`. `runMain`, `run` and `parseFlags` are ADR 0049 §6's.

**The state rule does not reach this.** The verdict is a function of the final
counts, and the steps run in one fixed order. **The policy rule does not
either.** Nothing decides about a caller: whoever holds the bucket's credentials
can already read it. No exemption is needed.

**What survives the redesign:** the command line, the output form, the exit
statuses, `store.Reader`, R1 to R4 and the rule on #9. The walk and the marks do
not.

### 8. Testing

Each test makes a filesystem in a `store.Local`, damages it, and runs a command.

- **Damage:** delete, shorten, lengthen or flip a bit in a chunk, a snapshot or
  the root pointer. Damage inside a namespace needs a doctored snapshot, stored
  under a key with its new digest, as ADR 0038 §12 describes.
- **Nothing is written:** every command runs over a store whose `Put`, `Delete`
  and `PutIfMatch` fail the test. The directory has the same names and bytes
  before and after, for an empty, a healthy, a format-1 and a damaged bucket.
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
- `fsck(8)`: <https://man7.org/linux/man-pages/man8/fsck.8.html>. Its exit
  statuses, rejected above.
- ADRs 0011, 0013, 0017, 0019, 0022, 0035 to 0040, 0045 and 0047 to 0049, and the
  code at `15cbaa5` and `8788dc8`.
