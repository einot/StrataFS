# 0069. The new backend answers each call from one view, and a read waits while the store is away

**Status:** Accepted for the backend half, with the merge of #328 that brought it (ADR 0061 §9): the package `internal/bucketfs`, which is the
first `vfs.FS` on format 3. The owner decided O9 on 2026-12-28, and accepted the three readings of it on 2026-12-29. All parts of §13 are
written, P7a to P7g.
**The cutover half is open**, and comes as a revision of this ADR (§15). Until then, no command line reaches the new backend.
**Date:** 2026-12-28
**Revised:** 2026-12-29 — with the owner's answer on the three readings of O9, and with what the briefs of P7c and their review found. §1 says
more of the errors of `Open` and of the attributes of the counters. The largest file of §3 is 2^62 bytes, as ADR 0064 §9 says. Both lines of an
outage are written under a lock (§5). The helper of §6 tells a step whether it has the move lock. Assumptions 23 and 24 are new.
**Revised:** 2026-12-29 — with the review of the helper of §6, and with the briefs of P7d, P7e and P7f. The line about a lost block names the
object whose block it is, and not the directory (§5). What the steps of all calls share is in one type (§6). §3 says what a listing logs, §5
has one more line, §8 says more of `Remove`, `Rmdir` and `Rename`, and §13 has a fourth piece of P7c. Assumptions 25 to 28 are new. No status
of a call changed.
**Revised:** 2026-12-29 — with the code of P7c to P7f. *Status* and §13 say that it is written. The memory of a listing is about twice what §3
and Assumption 8 said. §3 says what a listing gives if its first leaf is lost. §11 names the function that sets the create verifier. A free
record through a mounted client moves from test 7 to the cutover (§15). Test 7 also says what review checks and no test can. No rule and no
limit changed.
**Revised:** 2026-12-29 — with part P7g, the tests over the whole. §12 says more exactly what tests 9, 11, 12, 14 and 16 can show, and that no
test there runs in parallel. *Status* and §13 say that P7g is written. No rule and no limit changed.
**Revised:** 2026-12-29 — for ADR 0077 (#162), the first piece of the cutover half that is decided. **The answer of `Create` with `excl` false for
a name that exists changes:** the mode of the file decides, the directory needs only search permission, and a symbolic link gives
`vfs.ErrExist`. The size is in the same step. §3 loses its exception, and §8, §12, §15 and Assumption 12 follow. If such a
size meets a lost chunk, the log names the file (§5, §6). The code is written, as part K4 of the cutover.
**Revised:** 2026-12-29 — with part C2a of ADR 0073. The first line of §5 gains the attribute `block_version`, for a block whose block version
strata does not know. Test 8 of §12 has it too.
**Issue:** #250 and #151. #286 has the README of the cutover.

## Context

**What exists.** ADRs 0062 to 0068 and 0073 decided format 3, and its packages are written. `internal/volume` opens a filesystem.
`internal/block` fetches and stores blocks. `internal/tree`, `internal/dir` and `internal/inode` read files, directories and records.
`internal/change` holds the changes in memory, and `internal/point` stores them. Nothing used `internal/point` when this ADR was written.

**What is missing.** The NFS server talks to a `vfs.FS`, and only `internal/blobfs` is one. ADR 0068 left the methods of `vfs.FS`, the
listing and the totals for `FSSTAT` to this ADR. It also left the permits of the calls that change nothing.

**What the owner had to decide.** ADR 0068 holds a call that changes something while the store is away. ADR 0064 §12 gave a call that
reads an error in the same case. The owner decided that a read waits too (O9).

**Terms** are those of ADR 0068. A *read* here is each call that can change nothing: `GetAttr`, `Access`, `Lookup`, `ReadLink`, `Read`,
`ReadDir` and `FSStat`. A *look before `Enter`* is what some calls that can change something do first (§6, §7). `Commit` has a look too, before
`Flush` (§7). A *view* is what `internal/change` gives in one hold of its gate. The *stored root* is `Root` of a view. *Lost* means missing,
damaged, malformed or newer.

## Decision

### 1. The package

`internal/bucketfs` fulfils `vfs.FS`, and no optional interface of `internal/vfs`. It holds no change, stores nothing itself, and has no
second copy of the namespace. Only this is exported:

```go
// Options is what Open needs.
type Options struct {
	Objects            volume.Objects // the bucket, for fsinfo and for the blocks
	Encrypted          bool           // --key-file was given
	Key                *seal.Key      // the caller destroys it once Open has returned, also with an error
	ReadOnly           bool
	AllowUnconditional bool
	Label              string
	CacheBytes         int64         // of the block cache. 0 caches nothing
	MaxDirty           int64         // --max-dirty
	Interval           time.Duration // --commit-interval
	AsyncNamespace     bool          // --async-namespace

	TakePermit   func(ctx context.Context, bulk bool) error // sunrpc.TakePermit; nil for none
	ReturnPermit func(ctx context.Context)                  // sunrpc.ReturnPermit; nil exactly if TakePermit is

	Clock point.Clock // nil for that of the system
	Log   *slog.Logger
}

// MaxDirtyError is the result of Open for a MaxDirty that is too small for the filesystem.
type MaxDirtyError struct{ Given, Least int64 }

// Open opens the filesystem in the bucket. After an error nothing runs, and nothing is left to close.
func Open(ctx context.Context, o Options) (*FS, error)

// FS is a mounted filesystem of format 3. All its methods can run at the same time.
type FS struct{ /* unexported */ }

var _ vfs.FS = (*FS)(nil)

// Close stores the last changes and ends the mount. ctx needs a deadline (ADR 0068, O7). Its error is that of
// point.Points.Stop. A second call returns what the first did.
func (f *FS) Close(ctx context.Context) error

// WriteVerf is the write verifier for nfs.NewServer: 8 random bytes, drawn once by Open.
func (f *FS) WriteVerf() [8]byte

// Stats is the counters of the block layer.
func (f *FS) Stats() block.Stats
```

**`Open`, in this order:**

1. It refuses nil `Objects`, a nil `Log`, and one of `TakePermit` and `ReturnPermit` without the other. The error has a fixed text, and no
   exported value.
2. `volume.Open`. Its errors come back unchanged, since their texts are for the operator (ADR 0067 §7).
3. If `MaxDirty` is below `budget.LeastMaxDirty` of the largest chunk, the error is a `*MaxDirtyError`. That holds for a read-only mount too.
4. `block.New`. In a read-only mount, `Objects` goes through `block.ReadOnly`.
5. `volume.RootDirectory`, which is step 9 of ADR 0067 §7. It fetches straight from the block layer, without §4 and §5. `Open` puts the name of
   the bucket before its error, since `RootDirectory` does not name it.
6. `point.NewBucket` and `point.New`. `Config.Blocks` is the fetcher of §4 for `internal/point`.

If a step after 4 fails, `Open` closes the block layer. `Attr.FSID` is `seal.Config.FilesystemID`. The handle of the root directory comes from
step 5, and `Root` gives it from memory.

**The record `block layer counters`** (ADR 0063 §10): `Open` starts one goroutine for it, and `Close` ends that. Every 5 minutes on the
`Clock` it logs the record at Debug, if a count has changed. `Close` logs it at Info after `Stop` has returned. Its attributes are the fields
of `block.Stats` in snake_case, those of each prefix in a group `data` or `meta`. The part of ADR 0073 that adds `CompressFaults` adds it here
too.

### 2. A view, and what a call makes of it

**One rule stands over every read: a call answers from one view.** It takes attributes, names and bytes of one moment, and reads old blocks
only from the stored root of that view. No block is deleted in v0.3, so that root stays readable.

**An object** is made from its view `v` and, unless `v.IsNew`, from its stored record. That record is `inode.File.Read` with `v.Root`, judged
by `Codec.Judge`:

| What | From |
|---|---|
| Exists | Not if `v.IsGone`. Not if the stored record is free and `v.IsNew` is false |
| Attributes | `v.Record` if `v.HasRecord`, else the stored record |
| `Size` of a file or symlink | `v.Size` if `v.HasSize`, else that of the stored tree |
| `Used` of a file or symlink | The stored `Used` and `v.Added`, and at most the size, as in `change.Object` |
| `Size` and `Used` of a directory | The stored `Dir.Size` and `v.Bytes`, and at least 0 |
| Names in a directory | The stored `Dir.Count` and `v.Count`, and at least 0 |

One function puts a view over a record that was read already, and fetches nothing. `GetAttr` and a listing both use it, so they cannot differ.

**A handle** is judged by the table of ADR 0065 §5. A number that no record can have is judged before a view is taken. O9 changes one row of
that table: a block that cannot be fetched because the store is away gives `vfs.ErrJukebox`.

**A name needs two objects of one moment:** the directory, and what the entry names. The number of the second is only known after a fetch. A
second view alone would not do: the entry can be gone by then, and its number can belong to another object. So `internal/change` gets two
methods that view a directory and other objects in one hold (§9). A call repeats this turn:

1. Take the view of the directory, and of the numbers that the turn before asked for. The first turn asks for none.
2. Resolve the handle of the directory on this view, and ask the policy.
3. Read the stored names from the stored root of this view. If that root is the one of the turn before, they are known already.
4. Put the changes of the view over them.
5. If the view has each object that the result names, answer from this turn. Else begin again with these numbers.

So every answer comes whole from its last turn. Another turn comes only if another call changed what was asked for, or if a point was stored in
between. The call looks at its `ctx` before each turn.

### 3. The reads

Each asks `policy.Unix()`, in the last turn, about the attributes of that turn. All limits in this section are of one call.

| Method | What it does |
|---|---|
| `Root`, `MaxFileSize` | From memory. `MaxFileSize` is `tree.Layout.MaxSize` of the data layout: 2^31 chunks, and at most 2^62 bytes (ADR 0064 §9) |
| `GetAttr` | `ViewObject`, then §2 |
| `Access` | The same, then `policy.AccessBits` with `point.Points.Mutable` |
| `Lookup` | The turns of §2, with `ViewName` and `dir.Dirs.Group`. `OpLookup` on the directory |
| `ReadLink` | As `Read` of the whole target. Not a symlink: `vfs.ErrInval`. It asks no policy (ADR 0029) |
| `Read` | Below |
| `ReadDir` | Below |
| `FSStat` | Resolves the handle, then `change.Sets.Totals` (§9) |

**`Lookup` of `.`** gives the directory itself. **Of `..`** it gives the parent that the newest record of the directory names, and for the
root directory the root directory. ADR 0065 §9 says what a parent that is no used directory means. The turns of §2 meet its rule: the child is
looked up again in the hold that shows the parent. A parent that is lost is logged as in §5. For one that is free or no directory, the line is
`a name does not match its object`, with the child as `directory`. `Avoid` is not called for it.

**The entry and its record** are compared by the table of ADR 0066 §9. If the record is free, `Lookup` calls `change.Sets.Avoid` with the
number.

**`Read`:**

- It takes one `ViewFile` for the range, and uses nothing else of the sets. That is the action `UseView` of `docs/tla/TreeData.tla`.
- It judges `OpRead` on that view.
- Bytes in `Parts` come from there. From `Keep` on, and in a new file, everything else is zero.
- For the gaps below `Keep` it calls `tree.Trees.ReadAt`, with those gaps alone. So a chunk that `Parts` covers whole is not fetched.
- `eof` is true if the range ends at the end of the file or after it. An empty range gives no bytes.

**`ReadDir`** gives the entries by ascending cookie (ADR 0066 §5):

- `.` has the cookie 1 and `..` has 2. The verifier is always zero, and the one that comes in is not looked at. It never gives
  `vfs.ErrBadCookie`.
- **One call takes one page** of `dir.Dirs.After`, and at most 1,024 changed names of the view. If the view has more, the range of the call
  ends at the last of these. The call takes another page only if nothing of the first is left to return.
- **`max` is exact** (#250). With pad(*n*) as *n* rounded up to a multiple of 4, a reply takes 104 bytes, and for each entry:

| Part of an entry | Bytes |
|---|---|
| The entry itself | 24 and pad(the length of the name) |
| With `plus`, the attributes | 88, or 4 without them |
| With `plus`, the handle | 8 and pad(the length of the handle), or 4 without it |

- The 104 bytes are the attributes of the directory with 88, the verifier with 8, the end of the list with 4 and `eof` with 4.
- **Which entries fit** is computed with attributes for each. A listing can so return less than fits, which the contract allows. The first
  entry is judged by its real size. If it does not fit, the call gives `vfs.ErrTooSmall`.
- **If nothing is left to list**, it gives no entries and `eof`, whatever `max` is.
- **With `plus`** it asks for at most 128 blocks of the inode file, and has at most 8 of them at once. It lets go of a block when it has copied
  the attributes that it needs. Before an entry that needs block 129, the listing ends.
- **An entry without a sound object** is listed without attributes and handle: the rows of ADR 0066 §9. If its record is free, the call calls
  `Avoid`. **If the store is away, the whole call gives `vfs.ErrJukebox`** (O9). A listing without attributes would look finished, and a
  program would then ask for each name.
- **`..` follows the same rule.** Its number is the parent that the record of the directory names. Without `plus`, nothing else is read. With
  `plus`, a parent that is lost, free or no directory leaves `..` without attributes and handle, and the call succeeds. So a sound directory
  stays listable under a damaged parent. `Lookup` of `..` still gives `vfs.ErrIO` there, since it needs the handle (ADR 0065 §9).
- **It fetches the records, compares and logs only in its last turn** (§2). Else it would log one fault once for each turn. It logs one line for
  each lost block, with the first entry that needs it as `inode`, and one line for each damaged record. An entry that does not match its object
  has the line of `Lookup`.
- **`eof` is true** only if the last page has no more entries, the view has no more changes, and all entries of the call are in the reply.
- **A call answers whole or not at all.** If the leaf that it needs is lost, it gives `vfs.ErrIO` and no entries. From cookie 0 that holds for
  `.` and `..` too. "The entries before the bad block" of ADR 0066 §9 are those of earlier calls.
- **Memory:** a listing with `plus` holds about 1.2 KiB for each entry while it makes the answer. These parts are held together:
  - the view of the object, 624 bytes;
  - the entry with its copied record, 312 bytes;
  - the attributes, 136 bytes;
  - the entry of the reply, 64 bytes, and its handle, 17 bytes;
  - the entry in the page and in the list with the changes, 40 bytes each.

  The compiler gave these sizes, and ADR 0065 §5 that of the handle. The largest listing has 4,472 entries: a page of 3,448 and 1,024 changes.
  They hold about 5.3 MiB. With 8 blocks and one leaf that is about 6 MiB. The reply is at most 1 MiB more (all derived from these sizes).

**`FSStat`** gives the totals of the moment, with a fixed room that no user can fill: 1 PiB and 2^30 files, as `blobfs` does.
`TotalFiles` − `FreeFiles` is the number of objects (ADR 0017 §4). `TotalBytes` does not wrap.

**A read has no clock of its own.** A fetch that is slow and goes on is not cut. The store itself gives up after four tries, each of them after
30 s without progress (ADR 0054). The permits of §4 bound how many calls wait.

**The attributes beside another reply get 1 s.** `internal/nfs` calls `GetAttr` before and after a change, and after most reads, for fields
that RFC 1813 lets a server leave out. Its function `attrOf` gives each of these calls a time-out of 1 s, and leaves the attributes out after
it. The procedure `GETATTR` itself has no time-out.

- **Why.** ADR 0068 §9 answers a change within 2 minutes, because a client may send it again on a new connection after 180 s. A `GetAttr` that
  hangs could add 2 minutes more. The client would then do a `REMOVE` or a `RENAME` twice.
- **The longest answer** is now about 152 s: 1 s before the change, 30 s for the look of §6, 2 minutes from `Enter` on, and 1 s after it. For
  a `RENAME` it is 124 s, since it has two directories and no look (derived).
- **A `COMMIT` takes at most about 152 s too:** 1 s, 30 s for its look, the 2 minutes of `Flush`, and 1 s (derived). The 2 minutes of ADR 0068 §9
  are those of `Flush` alone. In a read-only mount it is 32 s. A `COMMIT` that a client sends twice does no harm.
- **There is no exception.** An `UNCHECKED` `CREATE` with a size was one, since `internal/nfs` sent a `SetAttr` after it, which had a clock of its
  own. Its answer could take about 242 s (derived). ADR 0077 §1 makes it one step.
- **What it costs.** On a slow store a client gets fewer attributes, and asks for them with a `GETATTR` of its own.

### 4. The permits of a read

ADR 0068 §8 asks one rule of every call that fetches: without a permit it ends within 1 s.

**Only a fetch that really waits needs a permit.** A *fetcher* stands between the readers and the block layer. It is a `tree.Blocks`. Each read
makes one, and so does each look, that of `Commit` among them. The steps of its `Fetch`:

1. It asks the block layer with a context that has ended already. A cached block comes back all the same, and nothing else is started
   (ADR 0063 §9). This needs no permit.
2. If the block is not there, it takes the permit of the call. `READ` and the look of an `UNSTABLE` `WRITE` ask for a bulk one, and the others
   do not. One fetcher takes it one time, also if several fetches run at once.
3. If no permit comes in 1 s, or if the call has ended, it gives `vfs.ErrJukebox`. The 1 s runs on the `Clock`.
4. It fetches with the context of the call.

So a file whose blocks are cached stays readable while the store is away, also if every permit is taken.

**A read gives its permit back when it ends**, with `ReturnPermit`. **A look before `Enter` gives it back when the look ends, so always before
`Enter`**, also after an error. One request of a client can take a permit several times: `internal/nfs` calls `GetAttr` before `Write`, and
`Write` looks before it calls `Enter`. `TakePermit` gives nil at once if the call has a permit. So `Enter` would else keep the permit of the
`GetAttr` or of the look, and an `UNSTABLE` `WRITE` could count as no bulk call. 48 of them could then hold every permit. The look of `Commit`
gives its permit back before `Flush` in the same way, and `Flush` takes its own.

**What this costs:**

- A `GetAttr` that fetches after a change of the same request gives back the permit of that change, before the reply. ADR 0068, Assumption 15,
  kept it until the reply. The change has ended by then.
- The waits of 1 s of one request can add up, one for each method that it calls and one for a look.

**`internal/point` gets a fetcher without steps 2 and 3**, since a `Pass` has its permit already and the driver needs none. It keeps step 1.
`block.Layer.Fetch` gives nil for a cached block and for an answer of the store, and only step 1 tells them apart. Without it, a cached block
would count as an answer in §5, and the log would say during an outage that the store is back. Both kinds share §5.

### 5. A store that is away, and data that is lost

**What each error of a fetch means** for every call, read or change:

| The error | Means | The call gets |
|---|---|---|
| `block.ErrMissing`: the store answered that there is no object, or no bucket | lost | `vfs.ErrIO` |
| `block.ErrDamaged`, a body that is too large among them | lost | `vfs.ErrIO` |
| `seal.ErrNewer`, `tree.ErrMalformed`, `dir.ErrMalformed`, `tree.ErrLayout`, `*inode.RecordError`, `*inode.VersionError` | lost | `vfs.ErrIO` |
| No connection, no reply, a time-out, a status such as 500, 503 or 429 after the tries of the store | away | `vfs.ErrJukebox` |
| A permanent refusal: 403, wrong or expired keys, a redirect, and every other status but 404 | away | `vfs.ErrJukebox` |
| `block.ErrClosed`: the mount is closed | closed | `vfs.ErrJukebox` |
| The `ctx` of the call has ended, by its caller, by its clock or with the mount | nobody waits | `vfs.ErrJukebox` |
| `ErrInvalid` of a package | a fault of strata | `vfs.ErrIO` |
| `block.ErrFault`, which is new (§9): the code of the fetch panicked, or the sealer failed for a reason that is not in the bytes | a fault of strata | `vfs.ErrIO` |

- **Why a refusal such as 403 counts as away.** An operator can give the access back, and the data is most often still there. An error would
  tell a program that the file is broken. The owner chose this with its price: a program hangs also if the keys are wrong (O9).
- **A 403 can hide a missing block.** AWS S3 answers 403 and not 404 for a missing key if the caller has no `s3:ListBucket` (ADR 0011,
  *Sources*). A program would then wait for ever for data that is gone. **`volume.Open` refuses such a mount already**, so this ADR adds no
  request. Each `Open` sends a `HEAD` for `root`, a key that a bucket of format 3 does not have (ADR 0067 §7). Only `store.ErrNotFound` lets it
  go on. A 403 ends it with `B: root cannot be read: ` and the error of the store, where `B` is the label of the bucket.
- **What is left of that:** the permission can be taken away while the mount runs. The Warn below then has the 403 in `err`, and names the key.
  The text of the refusal does not name `s3:ListBucket`. §15 asks the README to do it.
- **Why a bucket that is gone counts as lost.** The store answered that it does not have the data. To wait for that would hide it.
- **One function decides for reads and changes.** `internal/point` has this table already. It exports `StatusOf` and `Fault` (§9), and this
  package uses them. A second table could differ from the first. The word for `reason` is this package's own, since `internal/point` logs others.
- **`ctx` is judged before the error**, by `ctx` itself. A time-out of the store matches the same error as an ended context.

**Who logs that the store is away, and how often.** Clients repeat a waiting call for as long as the store is away. One line for each would
fill the log. The limit of ADR 0055 alone would let one line pass each 5 s, which is 17,280 in a day. So the fetchers share one machine,
`"reads"`:

| From | Event | To | When |
|---|---|---|---|
| `Answered`, `Away` | `FetchFailed` | `Away` | a fetch ended with an error of the class *away*, or was cut by a clock after 10 s |
| `Away` | `FetchDone` | `Answered` | the store answered a fetch: with the block, or with an error of the class *lost* |

- **Only real answers count.** A cached block fires nothing. Neither does `block.ErrClosed`, a fault of strata, a `ctx` that its caller or the
  end of the mount cancelled, or a permit that did not come. A success in `Answered` fires nothing either, so the usual fetch takes no lock but
  to read the state.
- **A fetch that a clock cuts counts as a failure, if it had run for 10 s.** A store that hangs gives no error before its four tries end, after
  about 2 minutes. The clock of a `Pass` and that of a look end after 30 s. So without this rule a mount that only changes files would log
  nothing about its fetches. The fetcher judges it so: step 1 did not find the block, the error is that of the `ctx`, `context.Cause` of the
  `ctx` is `context.DeadlineExceeded`, and at least 10 s have passed on the `Clock` since step 4 began. The `err` of the Warn is then the
  constant text `a fetch got no answer before the time of its call ended`.
- **Why 10 s.** A fetch that began just before the end of the clock shows nothing about the store. The time-out of 1 s in `attrOf` (§3) shows
  nothing either.
- **The Warn:** `the store does not answer reads; programs that need it wait`, with `err`, `failures` and `since`. It comes with the first
  failure, and then with a later failure if 5 minutes have passed since the last one. Two of them are never closer, also if the store comes
  and goes.
- **The Info:** `the store answers reads again`, with `failures` and `after`. It comes with `FetchDone`, if a Warn came since the store went
  away.
- **Both lines are written in the hold of the lock** that guards `failures` and the time of the last Warn. Else a Warn could come after the Info
  that ends its outage. Only a fetch that fails, and the answer that ends an outage, take this lock.
- **`err` is the text of the store**, which ADRs 0037 and 0053 keep free of keys. `internal/point` logs the same text for a failed point.
- **The machine decides nothing.** It opens and closes no gate, so its transitions are not security-relevant, and no policy guards them
  (ADR 0018 §5). `docs/vocabulary.md` V20 has its names.

`internal/point` keeps its own lines about points. So an outage can give two kinds of Warn: one for reads and one for changes.

**What is lost is logged by each call that meets it**, at Error, with constant messages. The limit of ADR 0055 bounds them:

| Message | Attributes | When |
|---|---|---|
| `an object of the filesystem cannot be read` | `inode`, `reason`, and those of `block`, `kind`, `rule`, `version` and `block_version` that the error has | A read or a change gets `vfs.ErrIO` for something lost, or a listing leaves out attributes |
| `a name does not match its object` | `directory`, `inode`, `reason` | A row of ADR 0066 §9 with a free record, another type or another parent |
| `a read broke a contract inside strata` | `err`, the text of `point.Fault` | A read or a look meets an `ErrInvalid` or a `block.ErrFault`. For a step `internal/point` has its own line |
| `a step broke a contract inside strata and changed nothing` | `err`, one of two constant texts | The function of a step asks for the move lock that it has, or returns `vfs.OK` as an error (§6). `internal/point` cannot know that this is a fault. The call gets `vfs.ErrIO` |

- **`inode` in the first line is the object whose block or record is lost**, and not always the one that the client named. A `*inode.RecordError`
  and a `*inode.VersionError` have the number of the record. For every other error the call says which object it was looking at:
  - A read names the object that it reads.
  - A step names the object of the last look-up of its last run. A run ends at the first block that is missing, so that look-up needs the lost
    block. If a `REMOVE` cannot read the record of the file, the line has the file, as that of a `LOOKUP` does.
  - A step can also lose a block after its function has returned without an error: a chunk of the file, or a block that a smaller directory must
    join. Then the line has the object that the call changes. For a `RENAME` that is the source directory, since only a directory that
    loses a name joins its blocks. For a `CREATE` that gives a size to a file that is there, it is the file, and not the directory that the call
    named (ADR 0077 §1).
  - If the block belongs to a directory above the new parent of a `RENAME`, the line has the new parent. `block` has the key in each case.
- **A step writes the first two lines after it has ended**, and never in one of its runs. A run holds a lock, and there can be many of them.
- `reason` is `missing`, `damaged`, `newer`, `malformed`, `layout` or `record` in the first line, and `free`, `type` or `parent` in the second.
- No line has the name of a file or the text of an error. `version` meets the duty of ADR 0067, and `rule` that of ADR 0064 §12.
- **`block_version`** is the number in a `*seal.BlockVersionError`: this release does not know the block version of the block (ADR 0073 §5). It
  was added on 2026-12-29 with part C2a of ADR 0073. `version` is that of a record or of a node, so one line never has both.
- strata keeps no list of the places that it has reported.
- One more line is a Warn: `a name without an object was removed`, with `directory` and `inode` (§8).

### 6. How a call changes something

Every change goes through one helper, and that through `internal/point`:

1. `Enter`, with a `Call`.
2. `Step`, with one function that looks everything up and changes it. The helper tells the function whether the call has the move lock. If the
   function answers that it needs the lock, the helper calls `LockMoves`, and `Step` once again.
3. `End`, also after an error.
4. `Wait` with the `Ticket`, if the call waits.

**Why the helper tells it:** `internal/change` does not say whether the call has the lock. A note of an earlier run would be wrong. `Step` can run
the function many times, and a run that lacked a block does not come back to the helper. If the function asks for the lock again although it has
it, the call gets `vfs.ErrIO`, and §5 has the line.

**What the steps share is in one type, `stepRun`**, in `internal/bucketfs/step.go`. The helper makes a new one for each run of the function:

- It has the `*change.Step` of the run, whether the call has the move lock, and the one reading of the clock.
- It notes the object of each look-up, for the log (§5). So no function of a step has to do that.
- It also notes which object the call changes, for a block that is lost after the function has returned. That is the object that the call named,
  unless the function gives a size to another one.
- It resolves a handle, and gives an object in the form that the reads use. A free record of the root directory is damage there too.
- It compares an entry with its object by the rules of `Lookup`. A difference is an error of this package, which has the two numbers and the
  `reason`. The helper logs it once after the step. A step does not call `Avoid`, since that takes the gate, which a run holds already.
  `change.Step.Object` does the same for a free record.

| Call | `Room` | `Bulk` | `Waits` | `Repeatable` |
|---|---|---|---|---|
| `SetAttr`, `Create`, `CreateExclusive`, `Mkdir`, `Symlink`, `Remove`, `Rmdir`, `Rename` | 0 | no | unless `AsyncNamespace` | no |
| `Write`, `Unstable` | §7 | yes | no | no |
| `Write`, `DataSync` or `FileSync` | §7 | no | yes | yes |

**The duties of a caller of `internal/point`**, which nothing there checks (ADR 0068 §13):

- After each step, each directory but the root has a name in the directory that its `Parent` names.
- A call has one `Pass` at a time.
- The function of a step takes no lock, waits for nothing, and calls no method of `Points` or of `Sets`.
- It asks the policy in each run, and reads the clock once in each run.
- It keeps no result of an earlier run. So it sets each result anew, the attributes for the reply among them.
- `LockMoves` comes before the `Step` that gives a directory another parent.
- `End` comes before `Wait`.

**The order of refusals** is that of the comments in `internal/vfs`:

1. `Symlink` judges its target.
2. If `Points.Mutable` is false, the call goes to `Enter` at once, which gives the right error. That can also be nil, if the mode has changed.
3. What the arguments alone show: names, a size above `MaxFileSize`, a time that is out of range, a guard at a creation.
4. The look before `Enter`, for the calls that have one.
5. `Enter`, and then the rest in the step.

**In a step, a handle** is judged as in §2, on `change.Step.Object`. Number 0 and one above the last are judged before, since they are an
`ErrInvalid` there.

**The times** of one step are one reading of the clock. Each changed record gets its `change` from `Step.Counter` (ADR 0065 §8).

**A success that changes nothing waits too**, if the call waits. Examples are a `CREATE` that finds its file and a `RENAME` of a name onto
itself. Its step gives the number of the newest set, so it waits as a `COMMIT` does. Else a client could be told of a file that a crash then
takes away.

**The look before `Enter`.** `Remove`, `Rmdir`, a `Create` with `excl`, `Mkdir` and `Symlink` first look at the name, at 4 of the order of
refusals. The look needs no room. So a store that is slow under a large copy does not hold a call that is refused anyway (ADR 0068 §8). It is no
`Lookup`: it asks another permission, and never reads the record that the entry names. It takes one view, by `ViewName` without numbers, and
then in this order:

1. Resolve the handle of the directory.
2. For a creation: if it is the root directory and the name is `.snapshot`, end with `vfs.ErrInval` (ADR 0066 §7).
3. Ask the call's own operation on the directory: `OpAddEntry` for a creation, and `OpRemoveEntry` without an `Entry` for a removal. A refusal
   ends the call.
4. Read the stored names of that hash with `dir.Dirs.Group`, and put the changes of the view over them.
5. If the name is there, a creation ends with `vfs.ErrExist`. If it is not there, a removal ends with `vfs.ErrNoEnt`.

- **An error of a fetch or of a lost block ends the call too**, by §5.
- **In every other case the call goes on to `Enter`, and only its step decides.** The step asks everything again. For a removal it asks
  `OpRemoveEntry` with the `Entry`, which also judges the sticky bit.
- **So a name whose record is lost** still gives `vfs.ErrExist` to a `MKDIR` (§8), and nothing waits for that record.
- **The look has a clock of 30 s**, on the `Clock`. At its end the call gives `vfs.ErrJukebox`, and has changed nothing. Without it, a look on a
  slow store and the 2 minutes of `Wait` could last longer than a client waits (§3).
- **`Create` without `excl`, `CreateExclusive` and `Rename`** have no look, since they need the objects too. `Write` has its own (§7).
- **It gives its permit back before `Enter`** (§4).

### 7. `SetAttr`, `Write` and `Commit`

**`SetAttr`:** the policy is asked for each attribute, in the order of ADR 0024 §2 and ADR 0031 §4: size, mode, owner, group, times. Then the
guard is compared with the ctime. Then the step calls `Resize` if there is a size, and `SetRecord`. If at least one attribute is set, the ctime
moves and `ClearVerifier` runs. A size moves the mtime too, unless the call sets that. **Of the mode, only the bits in 0o7777 are kept**, as in
`blobfs` and as at a creation. `internal/nfs` passes the word of the client on, and the codec refuses a record with other bits. Without the mask,
any client could cause a `vfs.ErrIO` and an Error line about a fault of strata.

**`Write`:**

- An empty one gives 0 bytes and `FileSync` right after the mount's own refusal, and does not look at the handle.
- One that begins at `MaxFileSize` or later gives `vfs.ErrFBig`. One that runs past it is cut there (E31).
- **A look before `Enter`** resolves the handle on a `ViewObject` and asks `OpWrite`, so that a caller who may not write does not wait. It has
  the clock of 30 s, gives its permit back before `Enter`, and for an `UNSTABLE` `WRITE` that permit is a bulk one (§4, §6). The step asks
  again in each run, and that answer counts (ADR 0032).
- The step calls `Write`, and then `SetRecord` with the new mtime and ctime and without a verifier. The atime does not move.
- **All bytes or none.** `blobfs` can write a first part and report a short count, if a later chunk cannot be fetched. Here the step needs all
  its blocks before it changes anything.
- **If the file was removed while the call waited**, it gives `vfs.ErrStale`. `blobfs` says that the bytes were written.
- **`Room`** is the full length of each chunk that the call touches, 1 KiB more for each of them, and 512 KiB (ADR 0068 §13, *A good guess
  for a `WRITE`*). `Enter` takes at most the least *B* of it.
- A stable one answers `FileSync`, also if `DataSync` was asked.

**`Commit`:**

- **A look first.** It resolves the handle on a `ViewObject`, which can fetch a block of the inode file. It has a fetcher of its own, whose permit
  is not a bulk one, and the clock of 30 s of §6. At the end of that clock the call gives `vfs.ErrJukebox`, and asking again is safe. The look
  gives its permit back when it ends, also after an error, and always before `Flush` (§4). An error of the look ends the call, by §5.
- **Then `Points.Flush`,** which has the clock of 2 minutes and the permit of ADR 0068 §9 and §8.
- **In a read-only mount** the call ends after the look, since there is nothing to store. The look has the same permit and the same clock there.
- The file, the offset and the count are not looked at (ADR 0068, Assumption 3).

### 8. The names

**A new object** is made by one function for `Create`, `CreateExclusive`, `Mkdir` and `Symlink`, `(*FS).newObject`. In the step:

1. Resolve the directory. If it is the root directory and the name is `.snapshot`, give `vfs.ErrInval` (ADR 0066 §7).
2. Ask `OpAddEntry`. **`Create` with `excl` false asks `OpLookup` here**, and `OpAddEntry` only after step 3, if the name is not there (ADR 0077 §3,
   §4).
3. Look up the name. If it is there, the table below decides.
4. Ask `OpChown` and `OpChgrp`, each only if its id was asked for. A refusal leaves the id of the caller (ADR 0028).
5. `inode.Relink` sets the counts of the new object and of the directory.
6. `Step.Create`, `Step.Link`, `Step.SetRecord` for the directory, for a symlink `Step.Write` with its target, and for a file with a size
   `Step.Resize`.

The record has a new `Generation` from `inode.NewGeneration`, and its `BTime` is its `CTime`. `CreateExclusive` sets `Exclusive` and
`Verifier` in it, which is the one place that does so (E18).

| The name is there, and its object is | `Create`, `excl` false | `CreateExclusive` | `Create`, `excl` true, `Mkdir`, `Symlink` |
|---|---|---|---|
| a regular file | `OpOpenByCreate` decides. Then its handle and attributes, with the size of the call if that has one (ADR 0077 §1, §2) | its handle and attributes if it holds that verifier, else `vfs.ErrExist` | `vfs.ErrExist` |
| a directory | `vfs.ErrExist` | `vfs.ErrExist` | `vfs.ErrExist` |
| a symlink | `vfs.ErrExist` (ADR 0077 §5) | `vfs.ErrExist` | `vfs.ErrExist` |
| lost, or does not match the entry | `vfs.ErrIO` | `vfs.ErrIO` | `vfs.ErrExist` |

**`Remove` and `Rmdir`**, in the step: resolve the directory, look up the name and its object, ask `OpRemoveEntry` with the object as `Entry`,
and only then answer `vfs.ErrNoEnt`, `vfs.ErrIsDir`, `vfs.ErrNotDir` or `vfs.ErrNotEmpty`. Then `Relink`, `Unlink`, `Free` if no name is left,
and `SetRecord` for the directory. `Rmdir` reads no block of the directory that it removes, since the count is in the record.

**An entry whose record is free** can be removed (ADR 0066 §9). `Remove` takes one of type 1 or 5, and `Rmdir` one of type 2. The step calls
`Unlink` and `SetRecord` for the directory. `Rmdir` takes 1 from its `NLink`, but not below 2. The request to the policy names an `Entry` with the
owner of the directory. So in a directory with the sticky bit only that owner and root pass. The Warn of §5 comes after the change. If the entry has
the wrong type for the call, it gets `vfs.ErrIsDir` or `vfs.ErrNotDir`, and the entry stays.

**A handle that is no directory** gives `vfs.ErrNotDir`. The step asks the policy at once then, since it cannot look for a name there.

**`Rename`**, in the step:

1. Resolve the source directory, then the target directory. The new name `.snapshot` in the root directory gives `vfs.ErrInval`.
2. Look up both names and their objects. If the source name is not there, the object of the target name is not looked at.
3. Ask `OpRename`. `Entry` and `Replaced` are set as ADR 0026 §2 says, so neither for a rename onto itself.
4. `vfs.ErrNoEnt` if the source name is not there. If both names lead to the same number, end here and change nothing, as `blobfs` does.
5. **A directory that gets another parent** needs the move lock. If the call does not have it, which the helper of §6 says, the step gives an
   error of this package. The helper then calls `LockMoves`, and `Step` again. With the lock, `IsBelow` of the new parent and the directory must
   be false, else `vfs.ErrInval`.
6. The replaced object: `vfs.ErrIsDir` for a directory under another object, `vfs.ErrNotDir` for another object under a directory, and
   `vfs.ErrNotEmpty`.
7. `Relink` and `Free` for the replaced object. `Unlink` of the old name, and `Link` of the new one. `Relink` for the moved object, its new
   `Parent` if it is a directory, and its ctime. `SetRecord` for all of them.

**An error of a lost object comes before the permission**, because the policy needs the object. So a caller without permission can learn that
a record is damaged, and nothing else of it.

### 9. What `internal/change`, `internal/point` and `internal/block` get

Part P7b added these. No signature that existed changed.

```go
// ViewNames is ViewDir of d, and ViewObject of each of numbers in their order, in one shared hold of the gate.
// If d is gone, the objects are there all the same.
func (s *Sets) ViewNames(d inode.Number, after uint64, most int, numbers []inode.Number) (DirView, []ObjectView)

// ViewName is ViewNames with the changed names that have the hash of name, and no others. More is false.
func (s *Sets) ViewName(d inode.Number, name string, numbers []inode.Number) (DirView, []ObjectView)

// Totals is what FSSTAT shows of the filesystem now.
type Totals struct {
	Inodes uint64 // the objects, the root directory included. Exact
	Bytes  uint64 // the sum of Used of all objects. An estimate until both sets are empty
}

// Totals is one shared hold of the gate, and takes the same time whatever the sets have.
func (s *Sets) Totals() Totals
```

In `internal/point`:

```go
// StatusOf is the status that a call gets for err, by ADR 0068 §13 and ADR 0069 §5. An error that matches a
// vfs.Status gives that one, and nil gives vfs.OK. It does not know why a ctx has ended, so the caller looks at
// its own ctx first.
func StatusOf(err error) vfs.Status

// Fault is the text for the log if err matches an ErrInvalid that says that strata broke a contract, or
// block.ErrFault, and else "". It is "" too for an err that matches a vfs.Status, as each error of a Points does.
// The text names the package and has nothing of err itself, which can have the name of a file in it.
func Fault(err error) string
```

In `internal/block`:

```go
// ErrFault is wrapped, beside the cause, by the error for a Fetch that failed inside strata: its code did not
// return, or the sealer failed for a reason that is not in the bytes. It says nothing about the store or the block.
ErrFault = errors.New("a fetch failed inside strata")
```

Before, such an error matched nothing that another package can name. `StatusOf` would take it for a store that is away, and a program would wait
for a fault that does not end. Only a `Fetch` gives `ErrFault`. A `Store` that fails so does not.

**How the totals are kept.** Each set has three sums, and each step that changes something adds to those of the live set:

- **Objects**, a signed number of 64 bits: 1 for each object that the step made and did not free, and −1 for each that it freed and did not make.
  It counts steps and nothing that a record claims, so it cannot wrap.
- **Bytes added** and **bytes taken away**, two sums of 128 bits. For each changed object, its `Used` after the step goes into the first, and that
  before the step into the second. Both are `change.Object.Used`, as a step of its own right before and right after would give it. It is 0 for an
  object that is not there.
- **Why 128 bits.** A stored record can claim a `Used` of 2^62. So the removal of three such files would wrap a signed sum of 64 bits, and no
  limit on the result would show that. 128 bits would take more than 2^64 changes to wrap.
- The seal moves the sums with the set, `End` drops those of the sealed set, and `GiveBack` adds each of them to that of the live set. No sum is
  put in a range there.
- **Only `Totals` puts the results in a range.** `Inodes` is that of the stored root with the objects of both sets, and at least 0. `Bytes` is that
  of the stored root and all that was added, less all that was taken away, from 0 to 2^63 − 1. That is the range of the field in the record of
  the inode file (ADR 0065 §3).
- **The sum of 128 bits is a copy** of `wideSum` in `internal/inode/edit.go`, in `internal/change/totals.go`, with one more method that adds a
  whole sum. `internal/inode` does not change.

**Why the bytes are only an estimate.** `Used` of a file with changed data is one (ADR 0068, Assumption 14). `End` replaces the estimate of the
sealed set by the exact sum of the new root. The live set can have counted on the old estimate. So an error lasts until that set is stored, and
no error stays longer.

**The comment of `Points.Sets`** says that it is for views alone. It now allows `Avoid` too, which a read needs.

### 10. The text of `internal/vfs`

The comments of `internal/vfs/vfs.go` change with this text, as ADR 0068 §12 has them word for word. Two sentences are new beside those:

- A backend may refuse the name `.snapshot` in the root directory (ADR 0066 §7).
- A call that changes nothing may fail with `vfs.ErrJukebox` while the backend cannot reach what it stores (O9).

No method is new, and no signature changes. `internal/blobfs` does not wait for a name or an attribute to be durable, and nobody told it so. That
is the first row of ADR 0061 §10, which holds until the cutover. The other differences between the two backends are rows there too.

### 11. The state and policy rules

- **One new machine:** `"reads"` (§5), on an `internal/fsm` table.
- **The permit of a fetcher (§4) needs no table and no exemption.** It is the one result of one request, which the fetches of a call share. It
  has no named states, and the permit itself is E23's.
- **No new policy.** Every permission is a request to `policy.Unix()`, in the last turn of a read and in each run of a step.
- **What is no policy,** since it judges the request and not the caller: a handle and its generation, a verifier, a guard, a name, `.snapshot`,
  and an entry against its record (ADR 0018 §2, ADR 0030 §8, ADR 0041 §8, ADR 0065 §11, ADR 0066 §7).
- **E31, new:** the clamp at `MaxFileSize` in `(*FS).Write`, in `internal/bucketfs/write.go`, for the reason of E10. It is one comparison with
  one rule, and no caller is judged.
- **E18** gets its last symbol: `(*stepRun).makeObject`, the step of `(*FS).newObject`, in `internal/bucketfs/create.go`.

### 12. How it is verified

The tests of `internal/bucketfs` run on a bucket in memory, with a clock that the test moves. None sleeps. Only test 14 needs a real store.
None calls `t.Parallel`, since the harness counts the goroutines of the whole process. So the size of the cases keeps the time of the package
short.

1. **The conformance suite** (ADR 0061 §10), as a second backend beside `blobfs`. Its capabilities: names are durable on return, the order is not
   by name, the verifier is always zero. A second entry with `AsyncNamespace` runs the group on durability. New for both backends: a `SetAttr`
   with the mode 0o100644 gives the mode 0o644.
2. **One view.** Lookups, listings and reads beside calls that rename, remove and create, with points that are stored and points that fail. No
   handle ever leads to another object than the name had at one moment of the call. A number that is freed and used again between two turns is
   a case of its own.
3. **O9.** Each row of §5: each read and each change gets its status. A store that is away and comes back: the same call then succeeds, and
   nothing was cached of the failure. A cached file and a cached listing stay readable while the store is away. A store that answers 403 for
   each missing key: `Open` refuses the mount.
4. **The log of an outage.** 1,000 failing calls in 10 minutes on the clock give three Warns at most, and one Info at the end. A store that comes
   and goes each second gives no two Warns within 5 minutes. A cancelled call, a closed mount and a fault of strata give none. During an outage
   a read and a change that find their blocks in the cache give no Info. With a store that hangs and only changes that fetch, the Warn comes
   when the first clock of 30 s ends. A fetch that a clock cuts after less than 10 s gives none.
5. **The permits.** 64 reads on one connection wait for a store that hangs. A `GETATTR` of a cached object is answered. The 1 s, the bulk limit,
   and that a read gives its permit back. With no cache and full sets, 64 `UNSTABLE` `WRITE`s hold at most 32 permits, and a `MKDIR` gets one.
   Each look has given its permit back when `Enter` begins. A `COMMIT` whose handle needs a fetch: it takes a permit that is not bulk, and has
   given it back when `Flush` begins. Without a free permit it ends within 1 s. On a store that hangs it ends after 30 s with `vfs.ErrJukebox`.
   All of that in a read-only mount too. Through `internal/sunrpc` and `internal/nfs` too.
6. **`ReadDir`** (#250), in the conformance suite, for each backend that keeps the rule. A directory of at least 40 names of 241 bytes, and
   others, with `max` 512, 1,024, 4,096, 8,192 and 65,536, with and without `plus`. No reply is larger than `max`, and each name comes once. With
   *need* as the size of a reply with only the first entry: `max` 0, 1 and *need* − 1 give `vfs.ErrTooSmall`, and *need* gives just that entry.
   From the cookie of the last entry, `max` 0 gives no entries, `eof` and nil. `hashOrderFS`, in `internal/vfs/conformance/wrapped_test.go`,
   counts by the formula of §3 too.
7. **The five tests of ADR 0066 §14** for this ADR: a cookie that nobody issued, each row of its §9, more than 128 blocks in one leaf, and 64
   such listings at once. The fifth, a free record through a mounted client, needs a mount, so it comes with the cutover (§15). For the 64
   listings, the tests show that all give the right answer and none is stuck, and that one listing has at most 8 fetches open. That 64 of them
   hold at most 512 blocks follows from it, as long as a listing lets go of each block when it has copied its records. No test can see that,
   so review checks it. A store only sees open requests, and `internal/block` allows at most 32 of them.
8. **Newer data** (ADR 0067): a newer file, a newer directory and a newer leaf. Each gives `vfs.ErrIO`, and one record that names the version. No
   part of a newer record is used. A block with an unknown block version gives `vfs.ErrIO` too, and its record has it as `block_version` (ADR
   0073 §16, property 28).
9. **What ADR 0068 §14 left to P7:** a whole `REMOVE` and a whole `RENAME` to another directory beside a lost leaf, while another client makes a
   file in the same directory. A `REMOVE` of a missing name and a `GUARDED` `CREATE` of one that is there, while the sets are full. ADR 0068
   lets each of the two get room before the waiting `WRITE`s. Since the look of §6 comes before `Enter`, both need no room, and answer at
   once. The two clocks of 30 s have tests of their own: `TestMutateLookThirtySeconds` for that of the look, and `TestNoRoomIn30Seconds` in
   `internal/point` for a call that gets no room.
10. **The duty on parents** (§6): after each step of random histories of moves, creations and removals, each directory has a name in its parent,
    and no loop exists.
11. **The totals** (§9): random histories against a count of all objects. The number is right at each moment. The bytes are those of the stored
    root when both sets are empty. With records that claim a `Used` of 2^62, nothing wraps, also over a giving back. The bytes are exact only
    while both sets are empty, so the test compares them after a flush.
12. **A crash** at each write of a point, through `vfs.FS`: a new mount has every change whose call had returned nil. An `UNSTABLE` `WRITE` that
    returned nil promises nothing. Its bytes count only from the next `COMMIT` or stable `WRITE` that returns nil.
13. **The model:** `docs/tla/trace.tsv` gets the row of `UseView`, for `(*FS).Read`.
14. **A live S3 store:** the CI job `s3` runs a short case of the whole backend, `TestBucketfsOverS3` (ADR 0034 §6).
15. **The look before `Enter`** (§6). A `MKDIR` of a name whose record is lost gives `vfs.ErrExist`, also while the store is away and the names
    are cached. A caller who may not write in the directory gets `vfs.ErrAcces`, whether the name is there or not. `.snapshot` that a stored root
    has gives `vfs.ErrInval` to a creation. On a store that hangs, the call ends after 30 s and has changed nothing.
16. **The optional attributes** (§3). In `internal/nfs`, with an `FS` whose `GetAttr` waits for the end of its `ctx`: each reply comes after 1 s
    for each such call, without the attributes. Over the whole: the store hangs once a `REMOVE` has made its change, and the reply comes within
    the 2 minutes and 1 s. The attributes from after the change need the stored record of the directory too, since its size and its count come
    from there (§2). So if that block of the inode file is not cached, the `GetAttr` hangs, and the reply comes 1 s later without them. If it is
    cached, the reply has them at once. There are two cases, both without that block in the cache:
    - The point of the change is not stored. The `REMOVE` gets `vfs.ErrIO` after 2 minutes, and the reply comes about 1 s after that.
    - The point is stored, and then the store hangs. The reply has the status OK, and comes after about 1 s.
17. **`..`** (§3): the record of the parent is lost, free or no directory. `ReadDir` with `plus` gives `..` without attributes and handle, and all
    other entries. If the store is away, the call gives `vfs.ErrJukebox`. `Lookup` of `..` gives `vfs.ErrIO` in the first three cases.
18. **The object in the line of a lost block** (§5). The record of an entry's object is in a block of the inode file that is missing. `Remove`,
    `Rename` from and onto that name, and `Create` without `excl` name the object, and not the directory. A lost chunk under a `Write` names the
    file. So does a lost chunk under a `Create` that gives a size to a file that is there. Each gives one line, also if the step ran several times.
19. **`Create` with a size, and of a name that exists:** the tests of ADR 0077 §9.

### 13. The parts

| # | What | Worker | Waits for |
|---|---|---|---|
| P7a | This ADR, the comments of `internal/vfs`, and the notes in the other documents | `architect` | P6c |
| P7b | §9: `ViewNames`, `ViewName` and `Totals` in `internal/change`, `StatusOf` and `Fault` in `internal/point`, and `ErrFault` in `internal/block` | `coder` | P7a |
| P7c | `internal/bucketfs`: `Open`, `Close`, both fetchers, the machine, the errors, every read but `ReadDir`, the look before `Enter`, and the helper of §6. In `internal/nfs/nfs3.go`, the 1 s of `attrOf` (§3). Also the harness of the tests | `coder` | P7b |
| P7d | `ReadDir` | `coder` | P7c |
| P7e | `SetAttr`, `Write`, `Commit` | `coder` | P7c |
| P7f | `Create`, `CreateExclusive`, `Mkdir`, `Symlink`, `Remove`, `Rmdir`, `Rename` | `coder` | P7c |
| P7g | The tests over the whole: 1, 2, 5, 6, 9 to 14, and the second half of 16 of §12, and code only if one of them finds a fault. The row of `UseView` is `architect`'s | `test-author` | P7d, P7e, P7f |

`test-author` writes the tests of each part beside it, from this ADR. P7d, P7e and P7f have separate files. The first piece of P7c came with #330.
Its other pieces, P7d, P7e and P7f came together with #331, and with them `FS` has all its methods.

**P7c was written in four pieces.** The second and the third need the first, and not each other. The fourth needs both:

1. `Open`, `Close`, `GetAttr`, `Access`, `FSStat`, the 1 s of `attrOf`, and all that the other pieces share;
2. `Lookup`, `Read` and `ReadLink`;
3. the look before `Enter`, and the helper of §6;
4. `stepRun` (§6), and what else P7e and P7f share. So neither of them changes a file of the other.

P7d needs the first two pieces alone. P7e and P7f need all four.

**P7g was written in four pieces**, which do not need each other:

1. the line `var _ vfs.FS = (*FS)(nil)` in `internal/bucketfs/fs.go`, by `junior-coder`;
2. the second backend of the suite in `internal/vfs/conformance`: tests 1 and 6;
3. the histories and the crash in `internal/bucketfs`: tests 2 and 10 to 12;
4. the tests through the wire, with full sets and on a live store, in `internal/bucketfs`: tests 5, 9, 14 and the second half of 16.

Test 13 is the row in `docs/tla/trace.tsv`.

### 14. Issues

- **#250** is done with P7d and P7g. `blobfs` keeps the defect until it is removed.
- **#151** says that ADR 0003 and ADR 0004 §5 are wrong on when a hash counts as known. Both describe `internal/blobfs` alone. The cutover
  marks them as superseded, and removes the test that quotes them. That settles the issue. Nothing is corrected before.
- **#244**, on an endpoint that redirects, is about the README's text on the upgrade. The README of the cutover replaces that text (#286), and
  must have the step. It is no part of P7.

### 15. What the cutover half must decide

It comes as a revision of this ADR, after P7g:

- `cmd/strata`: the mount by `Open`, the flags that go, and `create` in the list of commands.
- **`--cache 0`.** Today it means 256 MiB. `Options.CacheBytes` takes 0 as no cache, as `internal/block` does. The meaning of the flag is a
  question for the owner then.
- `README.md` (#286) and `CHANGES`. **The README must say what O9 means:** a program can wait for as long as the store is away, also with wrong
  keys, and the log says why. It also tells how to end such a wait.
- **The README must also say that the keys need `s3:ListBucket`**, and quote the refusal that a mount without it gets (§5). The cutover can add
  the name of the permission to the text of that refusal, which is a change of ADR 0067 §7.
- The removal of `internal/blobfs`, its exemptions E1, E3 to E5, E10, E11, E13 and E15, and the notes in the ADRs that were written for it.
- **`CREATE` with a size as one step.** ADR 0077 decides it, with the permission that a `CREATE` of an existing name needs (#162). Its code is
  written, as part K4. The cutover adds the two lines of its §10 to `CHANGES`.
- Test 14 of ADR 0068 §14, by hand, with a Linux and a macOS client. Beside it, the rest of test 7 (§12): such a client lists and removes a name
  whose record is free (ADR 0066 §9, §14).
- **The first parts of the test suite through the mount** (#326), which the owner wants for v0.3: an ADR of its own, a harness, random operations
  of one process against a model, and crash tests. Its code lives in this repository, as a Go module of its own whose module path is outside
  `strata/`. The owner decided both.
- `NfsDurability_AnsweredBeforeCommit` in `docs/tla/` flips to `MustHold`.
- What the other ADRs of v0.3 leave to the cutover: the README on encryption (ADR 0062 §6), on versioned buckets (ADR 0063 §17) and on the
  largest chunk (ADR 0064), whether `--check` gets short probes (ADR 0070 §2 says no), and test 47 of ADR 0067 §13. ADR 0070 comes before it.

## The owner's decisions

The numbers go on from ADR 0074, which has O8.

### O9. A read waits while the store is away

**The question**, of 2026-12-28: what does a program get that reads, lists or looks at a file while the store cannot be reached?

**The answer:** "Wait".

**What the owner was told:** a program can hang for as long as the store is away, also with wrong access keys, and the log says why.

**What follows:** §5. A read gets `vfs.ErrJukebox` after the tries of strata itself, and never an error for a store that is away. `vfs.ErrIO` stays
for data that is really missing or damaged. This replaces the row "a store's failure" of ADR 0064 §12, and Assumption 2 of ADR 0068. The classes in
§5 are my reading of the answer. The question did not name three points. The owner accepted my reading of each on 2026-12-29, with "Accept all
three":

- a missing bucket gives an error, and does not wait (§5, Assumption 2);
- a listing with attributes waits as a whole (§3, Assumption 3);
- the log says it at the start, then at most every 5 minutes, and once at the end (§5, Assumption 4).

## Assumptions

Each is my judgement. The owner has accepted 2, 3 and 4 (O9).

1. The name `internal/bucketfs`, and the names and signatures of §1, §5 and §9.
2. A missing bucket is lost and not away (§5). The other way was to wait, which hides that somebody deleted the bucket.
3. A listing with attributes waits if one record cannot be fetched for the store's sake (§3). ADR 0066 §9 gave the name without attributes. The
   answer to O9 speaks of a program that lists.
4. The 5 minutes between two Warns, and that no Warn comes by a timer. If nobody reads, nobody is told, and nobody waits.
5. A machine for the outage. A bare flag would do, but it holds a named state, and the rule of ADR 0018 asks for a table.
6. The limit of 1 s for a permit, for each method and not for each request.
7. A read gives its permit back (§4). To carry the bulk mark over from one method to the next would need a change of `internal/sunrpc`.
8. At most 1,024 changed names in one page of a listing. The number keeps the memory of a call at about 6 MiB, without its reply (derived, §3).
9. The look before `Enter` for some calls (§6). It costs a second look-up in memory, and saves the wait for room. A `RENAME` has none, since its
   refusals need four objects.
10. A read has no clock. The other way was the 30 s of ADR 0068 §9. A large `READ` on a slow link would then never end. A look has one of 30 s,
    since a change or a `Flush` follows it. A `COMMIT` can so take 30 s more than the 2 minutes of ADR 0068 §9. The other way was to take the time
    of the look off those 2 minutes. That would leave `Flush` less time on a slow link, where it needs it most.
11. `Write` is all or nothing, and gives `vfs.ErrStale` for a file that was removed meanwhile. The contract allows both. A short count after a
    failed fetch would need a second step.
12. A `CREATE` without `excl` of a name that is a symlink gave the symlink, as `blobfs` does, while the contract left it open. Replaced by ADR 0077
    §5: it gives `vfs.ErrExist`.
13. The totals for `FSSTAT` can be wrong for one set (§9). An exact sum would need the old `used` of each changed object in the set, and still an
    estimate for changed data.
14. The fixed room of 1 PiB and 2^30 files, from `blobfs`.
15. The texts and the levels of the lines in §5.
16. The CI time: `internal/bucketfs` takes at most 60 s with the race detector, and the new entries of the conformance suite at most 60 s more.
17. The Linux and the macOS client send a call again after `NFS3ERR_JUKEBOX`, for as long as it comes (ADR 0068, Assumption 7). Test 14 of
    ADR 0068 §14 shows it.
18. The 10 s after which a cut fetch counts as a failure (§5). A store that is only very slow can so cause the Warn too. The call did not get its
    block, so the line is right for the operator.
19. The 1 s for the attributes beside another reply (§3). The other way was to take them from cached blocks alone. A client would then miss them
    after each start of the mount.
20. No request of its own for `s3:ListBucket` (§5). The `HEAD` of ADR 0067 §7 finds out the same, since AWS judges a `HEAD` of a missing key as it
    judges a `GET` (*Sources*). A policy that gives the permission for some keys only is not covered. What another store answers is not known.
21. `..` without attributes for a damaged parent (§3). The other way was the `vfs.ErrIO` of ADR 0065 §9. One damaged record would then make every
    directory below it impossible to list with attributes.
22. A copy of `wideSum` in `internal/change` (§9). To export it from `internal/inode` would put arithmetic into a package about records. A package of
    its own would change code that is merged and tested, for about 20 lines.
23. The texts of the errors of `Open` and of `MaxDirtyError`, and the names of the attributes of the counters (§1). The line for a bad parent of
    `..`, and that no `Avoid` follows it (§3). The order in which the words for `reason` are tried (§5): `record` comes before `malformed`, since a
    `*inode.RecordError` can hold an error of a tree.
24. Both lines of an outage are written under a lock (§5). The other way was to write them after it, and then a Warn can come too late. The price
    is that a slow log delays the fetches that fail.
25. The line of a lost block names the object of the last look-up of a step (§5). The other way was to name the directory that the client named,
    and to say so. An operator would then look for damage in a sound directory. The line can still name a directory below the lost one, for a
    block above the new parent of a `RENAME`.
26. The type `stepRun`, and that it notes the look-ups itself (§6). The other way was that each function of a step says which object it looks at.
    One that forgets it would give a wrong line, and no test of the other calls would show that.
27. The line for a step that breaks the rules of the helper, its two texts, and its level, Error (§5).
28. The answers for an entry without an object that has the wrong type for the call, and that a `Rename` does not look at the target's object if
    the source name is not there (§8). ADR 0066 §9 says which call removes which type, and not what the other one gets. So damage at the target
    does not hide that the source is missing.

## Alternatives considered

- **Hold a read inside strata until the store is back**, without a reply. The client would then send it again over the same connection, and
  the places of the connection would fill with calls that nobody waits for any more.
- **An error for a permanent refusal, and a wait for the rest.** It would tell an operator sooner that the keys are wrong. But a program could
  then take a file for broken, and the owner chose to wait.
- **One long hold of the gate for a look-up.** No fetch may run in it, so it cannot find the number of the second object.
- **A second table of statuses in this package.** It could give a read another status than a change for the same error.
- **Keep the totals exact by a scan of the sets.** `FSSTAT` would then take longer the more has changed.

## Consequences

**Better:** a call answers from one moment, also beside a point. A store that is away breaks no program that reads. Cached files stay readable. A
listing never gives more than the client asked for.

**Worse:** with wrong keys, or a store that never comes back, a program hangs and shows nothing. Only the log says why, and an operator has to
know that. **The README (#286) must say so**, with wrong keys as the example (§15). A backup or a script needs a limit of its own. A change of the
same request can lose its permit a moment too early. On a slow store, some replies have no attributes.

**Risk:** the duty on parents rests on this package alone (§6). A mistake there could store a loop. Test 10 is for that.

## What this changes elsewhere

- **ADR 0063 §2 and §20:** `ErrFault`.
- **ADR 0064 §12:** the row of a store's failure, and the sentence that a read keeps `vfs.ErrIO`.
- **ADR 0065 §5 and §12**, and **ADR 0066 §5, §9 and §11:** the same for a record and for a block of a directory.
- **ADR 0065 §9** and **ADR 0066 §5:** `..` in a listing.
- **ADR 0067**, the table of what it changed in other ADRs: the row of ADR 0065 §5.
- **ADR 0068:** Assumptions 2 and 15, the owner's decisions, §9, §12, §13 and the row P7 of §16.
- **ADR 0061 §9 and §10**, `docs/adr/exemptions.md` E18 and E31, `docs/vocabulary.md` V20, `docs/DESIGN.md`.

## What this does not decide

- The cutover (§15).
- Read-ahead (ADR 0071) and the flash cache (ADR 0072). Both change what is cached, and no answer of §3.
- A way to end the wait of a program from strata, for a store that never comes back.
- The questions that the comments of `internal/vfs` leave open, such as the status of a rename of a directory into itself. §8 only says what this
  backend gives.

## Sources

- The question and the owner's answers of 2026-12-28 and 2026-12-29 (O9), as the session relayed them.
- The code at `b4195b1`: `internal/change`, `internal/point`, `internal/block`, `internal/volume/open.go`, `internal/store/s3.go`,
  `internal/policy/policy.go`, `internal/sunrpc/permit.go`, `internal/nfs/nfs3.go` and `internal/blobfs/fs.go`.
- AWS, `HeadObject`, <https://docs.aws.amazon.com/AmazonS3/latest/API/API_HeadObject.html>, read on 2026-12-28, on an object that does not exist:
  "If you don’t have the `s3:ListBucket` permission, Amazon S3 returns an HTTP status code `403 Forbidden` error." With it, the answer is "`404
  Not Found`". ADR 0011, *Sources*, quotes the same for `GetObject`.
- RFC 1813, <https://www.rfc-editor.org/rfc/rfc1813.txt>, §2.5, read on 2026-12-28, of `post_op_attr`: "This appears to make returning attributes
  optional." It goes on that "server implementors are strongly encouraged to make best effort to return attributes whenever possible". So §3 leaves
  them out only after 1 s.
- RFC 1813, §3.3.16 and §3.3.17, on `count` and `maxcount`, as issue #250 cites them. These two sections were not read for this ADR.
