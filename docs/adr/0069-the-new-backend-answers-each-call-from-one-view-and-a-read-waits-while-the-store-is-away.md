# 0069. The new backend answers each call from one view, and a read waits while the store is away

**Status:** Accepted for the backend half, with the merge of #328 that brought it (ADR 0061 §9): the package `internal/bucketfs`, which is the
first `vfs.FS` on format 3. The owner decided O9 on 2026-12-28, and accepted the three readings of it on 2026-12-29. All parts of §13 are
written, P7a to P7g.
**The cutover half is accepted too** (§16 to §25), by the owner's answers of 2026-12-29 and the judgements in Assumptions 29 to 51. Parts K9a to K9e
of §25 are written. With part K9f, strata mounts format 3 and refuses format 2. Parts K10 to K12 are open. Assumptions 52 to 61 are judgements that came
later, with the briefs of parts K9d, K9e and K9f.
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
**Revised:** 2026-12-29 — with the cutover half: the mount by `Open`, its flags, its memory, its start and stop, its refusals, the removal of
`internal/blobfs`, the texts for `README.md` and `CHANGES`, the tests, and the parts (§16 to §25). §1 to §13 did not change.
**Revised:** 2026-12-29 — after the review of the cutover half. Corrected: the texts for users on what waits and what gets an error, on the least
`--max-dirty` and on `.snapshot` (§17, §22); the memory table (§18); signals, the stop and the log (§19); the refusals without a row (§20); the
models, the source check and who deletes what (§21, §25). New: a bucket of format 2 without its `root` has a refusal of its own (§20), every S3 mount
needs `s3:ListBucket` (§22), and Assumptions 47 to 50. No answer of the owner and no rule of §1 to §13 changed.
**Revised:** 2026-12-29 — with the owner's "Accept all three" of that day (*The owner's decisions*), and after a second review of the cutover half.
Corrected: a key of format 2 is named before every other foreign key, and a missing `fsinfo` has a row of its own (§20). §21 lists all that no model
covers after K11, and its source check has a seventh rule and a narrower fifth one. The texts for users say that a plain write can wait too (§22). In
§25, `coder` has `scripts/demo.sh` and the lines `TLA+:` of K9f, and part K9a is done. Assumption 51 is new. No rule of §1 to §19 changed.
**Revised:** 2026-12-29 — for the owner's decision of that day that compression, reading ahead and the flash cache leave v0.3 (ADR 0061 §1). The table of
memory has one column (§18), and §22 and *What this does not decide* say that all three come later. No rule, no text for users and no part changed.
**Revised:** 2026-12-29 — Assumption 41 names six more forms that the source check of §21 does not see. No rule changed.
**Revised:** 2026-12-29 — for the briefs of parts K9d and K9e. Now said: how the errors of the start begin (§16), that a mount takes `SIGPIPE` (§19), when
an error matches `store.ErrForbidden` and which texts get the hint (§20), and what K9e does beside today's mount (§25). Assumptions 52 to 57 are new. The
rule on `SIGPIPE` and exemption E35 are new. No other rule changed.
**Revised:** 2026-12-29 — for part K9f. **One record is new:** `filesystem opened`, at the start of each mount (§1, §19). §22 has one more line for
`CHANGES`, on a stop whose log has no reader any more. §25 names the functions that get the lines `TLA+:`, and says what a command of K9f can do to a
bucket of format 2. Assumptions 58 to 61 are new. No other rule changed.
**Revised:** 2026-12-30 — after the review of part K9f. A mount refuses a local bucket whose path can lead to two directories also without `--key-file` (§17).
ADR 0070 §1 decides that for every command (its Assumption 30). The order of the refusals and the text did not change.
**Issue:** #250 and #151. #286 has the README of the cutover. #352 has the stop whose log has no reader.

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

**The record `filesystem opened`**: `Open` logs it once, at Info, as its last act before it returns without an error. So it is the last line of a
start in this package, and an `Open` that fails never logs it. Its attributes are these, in this order. All but the last two are those of the `fsinfo`
that step 2 read, and not of one that a point has stored since:

| Attribute | Kind of its `slog.Value` | Value |
|---|---|---|
| `level` | `KindUint64` | `Info.Level` |
| `epoch` | `KindUint64` | `Info.Epoch` |
| `stored` | `KindString` | `Info.Time` in UTC, in whole seconds, by the layout `2006-01-02T15:04:05Z`. `strata admin info` prints its `stored` in the same form |
| `writer` | `KindString` | `Info.Label` as it is, the label of the mount or creation that stored it |
| `encrypted` | `KindBool` | `Options.Encrypted`. `volume.Open` has made sure that the filesystem agrees |
| `read_only` | `KindBool` | `Options.ReadOnly` |

- **`writer` comes from the bucket, and is safe in a log.** The decoder of `fsinfo` refuses a label above 64 bytes, and one with a byte outside 0x20 to
  0x7e (ADR 0067 §4). So it has no line break and no escape sequence. The text handler of slog quotes a value that has a space, a `"` or a `=`, so a label
  cannot look like another attribute. The package does not quote it itself, since the handler would then quote the quotes.
- **A filesystem that was just created** has `epoch=1`. `stored` and `writer` are those of `strata admin create`.
- **The older roots do not change the record.** If a retained root breaks a rule of ADR 0067 §4, `volume.Open` refuses the whole `fsinfo`, and nothing is
  logged. If blocks that only an older root needs are damaged or gone, `Open` does not read them. The record is then the same as without the damage, and
  says nothing about it. `strata admin check` does not look at older roots either (ADR 0070 §5).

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

This list was made after P7g, and stays as the record. §16 to §25 decide all of it, but for the suite through the mount, which is ADR 0075:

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

### 16. The mount

`strata --bucket BUCKET [flags]` opens a filesystem of format 3 by `Open`, and serves it. It creates no filesystem, no bucket and no directory.

**The order.** The first step that fails ends strata, and no later step runs:

1. Read the flags. `--help` and `--version` answer here.
2. Make the logger, and log the record `starting` (ADR 0035 §4).
3. Judge the flags (§17). Nothing is opened or contacted before this has passed.
4. Read the key file, if there is a `--key-file`, by the rules KF1 to KF6 of ADR 0062 §8.
5. Open the store with `openExisting`, which creates nothing.
6. Catch `SIGINT` and `SIGTERM`.
7. Call `bucketfs.Open` (§1). Destroy the key as soon as it returns, also with an error.
8. Make the RPC server and register both programs. From here on, every end goes through the stop of §19.
9. Read the attributes of the root directory, with a context that no signal ends. Log the record about root squash (ADR 0043 §3).
10. Listen on `--listen`.
11. Print the lines with the mount command. They keep their exact form, since a user copies them and CI reads them.
12. Serve.

- **A mount that fails before step 12 has changed nothing in the bucket**, since nothing is stored before the first change.
- **strata does not wait for the store at the start.** O9 is about programs that read through a mount, and there is none yet. A store that does not
  answer ends strata with status 1, after the tries of the S3 client. A service manager can start it again.
- **How an error begins** is as before the cutover: `bucket: ` for step 5, `root directory: ` for step 9, `listen on ADDRESS: ` for step 10, and `serve: ` for
  step 12. *ADDRESS* is the value of `--listen`. A local directory that does not exist has the text of §20 instead. The errors of steps 4 and 7 get nothing
  before them.

**What `Open` gets:**

| Field of `Options` | From |
|---|---|
| `Objects` | The store of step 5 |
| `Encrypted`, `Key` | `--key-file` alone, and never the bucket (ADR 0062 §10) |
| `ReadOnly`, `AsyncNamespace` | Their flags |
| `AllowUnconditional` | `--allow-unconditional-root` |
| `Label` | The host and the process, as `strata admin create` makes it |
| `CacheBytes`, `MaxDirty`, `Interval` | §17 and §18 |
| `TakePermit`, `ReturnPermit` | `sunrpc.TakePermit` and `sunrpc.ReturnPermit` |
| `Clock` | nil |
| `Log` | The logger of step 2 |

**What is newer than this release:**

| What is newer | A writable mount | A read-only mount |
|---|---|---|
| The level of the filesystem | Refused | Goes on, with one Warn |
| The record of the active root | Refused | Refused |
| The format of `strata-config` or `fsinfo` | Refused | Refused |
| A reservation of a write cache | Refused | Goes on, with one Warn |
| The record of the root directory, or a block that leads to it | Refused: `the root directory cannot be read` | Refused, with the same text |
| Another record, a block of a directory, or a block version elsewhere | Goes on. A call that needs it gives `vfs.ErrIO`, and the log names it (§5) | The same |

ADR 0067 §7 decided all of it but the last row, which is §5.

### 17. The flags of the mount

| Flag | What the cutover does |
|---|---|
| `--bucket`, `--endpoint`, `--region`, `--path-style` | Stay (ADRs 0036 and 0076) |
| `--listen`, `--export`, `--allow-root`, `--read-only`, `--verbose`, `--version`, `--help` | Stay |
| `--allow-unconditional-root` | Stays. It is now about `fsinfo` |
| `--commit-interval` | Stays, 5 s by default. It is now for changes that no call waits for. 0 is the default, and a negative value is refused as today |
| `--cache` | Stays, 256 MiB by default. **0 means no cache.** A negative value is refused |
| `--max-dirty` | Stays, 256 MiB by default. **0 or less is refused** |
| `--key-file PATH` | New. Without it, only a filesystem without encryption is mounted |
| `--async-namespace` | New (ADR 0068 §6) |
| `--chunk-size`, `--uid`, `--gid` | Move to `strata admin create` |
| `--snapshot-retention`, `--verify-chunks` | Go |
| `--check` | Went with part K8 (ADR 0070 §1) |

**Refusals of the command line.** Each has status 2, and the line `Run "strata --help" to list the flags.` after it. For the first row that line is
`Run "strata admin --help" to list the commands.`, as for the old forms of ADR 0070 §1. The first three rows are judged while strata reads the flags.
The others follow in this order, after the bucket and the flags for the store. The texts are pinned:

| Case | Text |
|---|---|
| `--chunk-size`, `--uid`, `--gid` | `--chunk-size is now a flag of "strata admin create"`, with its own name (ADR 0070 §1) |
| `--snapshot-retention` | `--snapshot-retention is gone: strata keeps the last 16 states, and no flag changes that` |
| `--verify-chunks` | `--verify-chunks is gone: strata checks every block that it fetches` |
| `--cache` below 0 | `--cache -1 is negative: give a size in MiB, or 0 for no cache` |
| `--max-dirty` of 0 or less | `--max-dirty 0 would hold unsaved changes without a limit: give a size in MiB, at least 10` |
| `--commit-interval` below 0 | As today |
| `--key-file` that ends in a separator | As in `strata admin create` |
| A local bucket whose path can lead to two directories, also without `--key-file` (ADR 0070 §1) | As in `strata admin create` |
| `--key-file` inside the directory of a local bucket | As in `strata admin create` |

- **A flag that moved or went is refused where it stands**, as `--check` is, whatever its value. The same text comes for it with one dash.
- **The number in a text** is the one that was given.
- **If strata cannot find out whether the key file is in the bucket**, the status is 1 and the text is
  `strata cannot tell whether --key-file "PATH" is inside the directory of the bucket: ` and the reason.

**A `--max-dirty` that is too small for the filesystem** is found only by `Open`, since the largest chunk is in the bucket. The least value is
2 × max(2 × *chunk* + 3 MiB, 5 MiB), where *chunk* is the largest chunk of the filesystem (`budget.LeastMaxDirty`). So it rises with the chunk size:

| Largest chunk, MiB | up to 1 | 2 | 4 | 8 | 16 | 32 |
|---|---|---|---|---|---|---|
| Least `--max-dirty`, MiB | 10 | 14 | 22 | 38 | 70 | 134 |

strata turns the `*MaxDirtyError` into this text, with status 1. The least value is rounded up to whole MiB:

```text
--max-dirty 32 is too small for this filesystem: give at least 70
```

**Large numbers.** A `--cache` or a `--max-dirty` whose bytes no `int64` can hold counts as the largest `int64`, so nothing wraps (ADR 0008).

**The texts of `--help`** for the flags that are new or changed, pinned:

| Flag | Text |
|---|---|
| `--cache` | ``size of the block cache in `MiB`; 0 means no cache`` |
| `--max-dirty` | ``the most unsaved changes to hold, in `MiB`, before a call waits for the store; at least 10, and more for chunks above 1 MiB`` |
| `--commit-interval` | ``how often to store changes that no call waits for, as a `DURATION` such as 5s`` |
| `--key-file` | ``the key of an encrypted filesystem: the file at `PATH`, which holds exactly 32 random bytes`` |
| `--async-namespace` | `answer a call that creates, removes or renames a name, or changes attributes, before the change is in the bucket; a crash can then undo it` |
| `--allow-unconditional-root` | `if the store answers a conditional write with HTTP 501, write fsinfo without a condition; nothing else may then write to the bucket, and a second mount goes undetected. A write that got no reply can still land later, and can put an older state back` |

The second sentence of the last text comes with K9f. The help of `strata admin create` has the same warning (ADR 0067 §6), and the mount has the same risk
for as long as it runs.

**The policy rule.** These checks judge if an input is fit to run with, and not who may act. So E8 covers them.

### 18. `--cache`, `--max-dirty` and the memory of the process

**`--cache` bounds one thing:** the blocks that were fetched or stored and are kept in case they are read again. A quarter of it is for metadata alone
(ADR 0063). With 0 nothing is kept, so each look at a name fetches metadata again. It is for a machine with little memory, and it is slow.

**`--cache` does not bound:**

- the unsaved changes, which `--max-dirty` bounds;
- the fetches that run (ADR 0063 §13);
- the uploads that run, and the other lists of a consistency point, which are the constant of ADR 0068 §8;
- what strata remembers of the blocks that the bucket holds, about 57 MiB (ADR 0063, *Consequences*);
- the requests and the replies of the calls that run.

The two flags do not depend on each other. strata does not compare their sum with the memory of the machine.

**What an operator counts with**, in MiB, for the defaults and chunks of up to 1 MiB. ADRs 0063 and 0068 derived or measured each part. The sum is
derived, and nobody has measured the process:

| Part | Memory |
|---|---|
| `--cache` | 256 |
| `--max-dirty`, and a quarter more | 320 |
| The constant of ADR 0068 §8 | 110 |
| 32 fetches at once | 64 |
| What is remembered of blocks | 57 |
| **Live memory** | **about 807** |
| **The process**, since Go lets the heap grow to about twice the live memory | **about 1.6 GiB** |

- **The sum is no bound.** The requests and the replies of running calls come on top. After many small blocks, the cache can keep about a third more
  than its budget (ADR 0063 §6).
- **Larger chunks need more.** With chunks of 32 MiB, the fetches take up to 256 MiB and the constant is 330 MiB.
- **The mount sets no memory limit for Go.** `strata admin check` does (ADR 0070 §8), because its need is known before it starts. For a mount, a limit that
  is too low makes Go collect all the time, and programs then wait. An operator can set `GOMEMLIMIT`, which Go reads itself.
- **The job of §24 prints the largest memory** of both binaries, so that the README can say a measured number beside the derived one.

### 19. Start, run and stop

**Exit statuses:**

| Status | Meaning |
|---|---|
| 0 | A clean stop, and every change is stored. Also `--help` and `--version` |
| 1 | The mount was refused, strata could not listen or serve, or a change is lost or not known to be stored |
| 2 | The command line is wrong |

**Signals:**

What `SIGINT` and `SIGTERM` do depends on the step of §16:

| When | What happens |
|---|---|
| Steps 1 to 5 | strata does not catch them yet. The signal ends the process, as Go does by default, and there is no status of strata |
| Steps 6 and 7 | `Open` ends with an error, and the status is 1 |
| Steps 8 to 11 | The step goes on. At step 12 the clean stop begins at once, and the status is 0 if nothing else failed |
| Step 12 | The clean stop begins |

- **Why step 4 does not catch them.** The key file can lie on a network disk that hangs, and no context ends the read of a file. Ctrl-C must still work
  then. Nothing was contacted, so nothing has to be stored.
- **A second signal** changes nothing once strata catches them, so an impatient second Ctrl-C loses no data.
- **`SIGPIPE`** is taken from step 6 to the end of the stop, and does nothing. With `strata … 2>&1 | tee log`, Ctrl-C ends `tee` too. The next log line then
  goes to a pipe that nobody reads, and Go would end strata there, before `Close` stored the last changes. `strata admin create` takes the signal for the
  same reason (ADR 0067 §6, *Sources*). The write of the log line fails, and strata goes on. The session tried v0.2.3 on 2026-12-29, with its output in a
  pipe. After the reader had gone, `SIGINT` led to an end by `SIGPIPE`, without `clean shutdown`. With the reader still there, the stop was clean.
- **Any other signal** does what Go does with it. Nothing more is stored then, as after a crash.

**The stop**, by ADR 0033 and O7 of ADR 0068:

1. strata accepts no connection and no new call. It gives the calls that run up to 10 s. Points go on in that time, so a call that waits for one can
   still get its answer.
2. `Close` stores the last changes, and tries again for up to 60 s. Without unsaved changes it ends at once, also if the store is away.
3. strata logs `clean shutdown`, if every change is known to be stored and nothing else failed.

So a stop takes up to about 70 s. `stopServing` no longer waits for a committer, because `Close` ends the driver itself. Its parameter `ran` goes with part
K9f, since the mount of format 2 needs it until then. In K9e, `runMount` gives it a channel that is closed already.

**What the operator reads:**

| When | Level | Record or line |
|---|---|---|
| The start | Info | `starting`, with the build |
| The start, if it applies | Warn | The warnings of ADR 0067 §7 on the level and on a reservation |
| The start | Info | `filesystem opened`, with `level`, `epoch`, `stored`, `writer`, `encrypted` and `read_only` (§1) |
| The start | Info or Warn | The record about root squash (ADR 0043 §3) |
| The start | | `strata is serving NFSv3 on HOST:PORT`, and the mount command |
| The store is away, and a program reads | Warn | `the store does not answer reads; programs that need it wait`, at most every 5 minutes (§5) |
| A change cannot be stored | Warn | `a consistency point was not stored; its changes stay, and it is tried again` |
| The write of `fsinfo` got no clear answer | Warn | `a consistency point is in doubt; its changes stay until a read of fsinfo decides` |
| A point is slow | Info | `a consistency point has run for 30 s; new calls that would wait for one are held` |
| The store is back | Info | `the store answers reads again`, and `a consistency point is stored again` |
| Another writer has the bucket, or strata has a fault | Error | `the mount stores nothing more; it refuses changes, and reads go on`, with `mode` and `err` |
| A signal | Info | `shutting down, committing`, with the new attribute `limit=1m10s` |
| strata cannot serve any more | Error | `serving failed, committing`, with `err`. The stop follows, and the status is 1 |
| Calls still ran after 10 s | Warn | `shutdown did not drain within its bound` |
| The stop | Info | `block layer counters` (§1) |
| The end, if all is stored | Info | `clean shutdown`, without attributes |
| The end, if not | | `strata: final commit: `, and the error of `Points.Stop`, which says how many changes are lost or not known to be stored. The status is 1 |

- **Why `filesystem opened`.** The mount of format 2 logged `mounted existing filesystem`, with `epoch`, `inodes` and `chunk_size`. An operator who looks
  into a loss asks from which state a mount went on, and who had stored that state. `fsinfo` keeps only 16 older roots, so a busy mount has written over
  the answer after a minute or two. Only the log still has it then. `strata admin info` shows the number of objects and the largest chunk at any time.
- **`clean shutdown` loses `epoch`, `inodes`, `cache_hits` and `cache_misses`.** The record of the counters before it has the last two in more detail.
- **A mount that stores nothing more does not end by itself**, so programs can go on reading. Its stop does not wait. It gives status 1 if a change was
  lost or is not known to be stored.
- **With unsaved changes, a store that is away at the stop** costs the whole 60 s. Then strata says how many changes are lost. No change that a call had
  to make durable before its answer is among them (ADR 0068 §6). These can be:
  - an `UNSTABLE` write. The client still has the bytes until its `COMMIT`, and sends them again to the next strata;
  - with `--async-namespace`, a change of a name or of attributes that was answered already;
  - a change whose call got an error, or no answer.

### 20. The refusals of a mount

Each is one line after `strata: `, with status 1. *B* is the name of the store. The texts of ADR 0067 §7 hold, with `strata admin create` in place of
`strata create` since part K8 (ADR 0070 §12). This table says what the operator does then:

| What the text says | What the operator does |
|---|---|
| `B holds no filesystem` | Checks the name of the bucket. For a new filesystem, runs `strata admin create` |
| `a strata filesystem of bucket format 2` | Copies the files into a new filesystem (§22). v0.2.3 still mounts the old one |
| `a key that strata used in bucket format 2, but no root` | Does not empty the bucket. Restores `root` from a backup or an older version. Then copies the files |
| `holds no strata filesystem, but it holds "KEY"` | Checks the name of the bucket. strata needs a bucket of its own. What is under `strata-check/` can be deleted |
| `strata-config but no fsinfo, and it holds "KEY"` | Checks the name of the bucket, and finds out who wrote that object. Deletes nothing before that |
| `the filesystem is encrypted, and no key was given` | Gives `--key-file` |
| `a key was given, and the filesystem is not encrypted` | Finds out first if the bucket was altered. Only then leaves `--key-file` out |
| `the key is not this filesystem's key` | Finds the right key file, or restores `strata-config` from the copy |
| `strata-config is damaged`, `no strata-config` | Restores `strata-config` from the copy |
| `strata-config and nothing else` | If a creation was interrupted here, runs `strata admin create --resume`. If none was, checks the name of the bucket |
| `strata-config and blocks but no fsinfo` | If a creation was interrupted here and the filesystem was never mounted, runs `strata admin create --resume`. If not, `fsinfo` was lost. Does not empty the bucket. Restores `fsinfo` from an older version or a backup. What was stored after that version is lost |
| `fsinfo belongs to another configuration object` | Finds out first if `strata-config` is that of this filesystem, and restores it from the copy if not. Only if it is, goes on as in the next row. An older `fsinfo` does not help when `strata-config` is the wrong object, and it can replace a good one |
| `fsinfo` is damaged or too long | Writes nothing else to the bucket. Restores an older version of `fsinfo`, from a backup or an older version of the object. What was stored after that version is lost. `strata admin check` gives only the same error |
| A level that this release does not know | Uses a newer release, or `--read-only` |
| A format of `strata-config` or `fsinfo`, or a record of the active root, that this release does not know | Uses a newer release. `--read-only` does not help |
| `returned no ETag for fsinfo` | Uses another store, or removes the proxy that drops the ETag. strata cannot work without it |
| A reservation | Unmounts on the machine that is named, or uses `--read-only` |
| `K cannot be read`, `the objects cannot be listed` | Looks at the error of the store: the address, the keys, the permissions |
| `the store answers "not found" to a listing` | Checks the name of the bucket and `--endpoint` |
| `the root directory cannot be read`, and an error of the store | Looks at that error: the address, the keys, the permissions |
| `the root directory cannot be read`, and a block that is missing or damaged | Deletes nothing. Copies the files out if a mount still runs. Restores the object that the error names, or an older version of `fsinfo`, from a backup or an older version of the object. `strata admin check` gives only the same error (ADR 0070 §7) |

**Four texts are new or longer.** They are pinned:

- **A bucket of format 2 that lost its `root`.** Both rows of ADR 0067 §7 that name a foreign object say that strata did not write it. That is false for a
  *key of format 2*, which begins with `chunks/` or `snapshots/`: v0.2 wrote such keys. If the listing has one, `internal/volume` gives this text in place
  of both, and it matches no exported error. *KEY* is the first key of format 2 in the listing:

  ```text
  B holds "KEY", a key that strata used in bucket format 2, but no root; do not empty this bucket: it can be a filesystem that lost its object root; restore root from a backup or an older version
  ```

  - **It holds for every caller:** the mount, `strata admin create`, `info` and `check`.
  - **A key of format 2 is named before every other foreign key.** The Finder of a Mac puts a file `.DS_Store` into a directory that somebody opens, and
    that name sorts before `chunks/`. With a local bucket it would hide the old filesystem. v0.2 asked for an empty bucket only when it made the
    filesystem, so such a file can come later.
  - **No request is added.** The last listing of a mount asks for at most 18 keys in place of 2 (ADR 0067 §7). A creation has 18 keys already, and looks
    through them (ADR 0067 §6).
  - **Part K9d brings it**, in `internal/volume/open.go` and `judge.go`. It names an old format, and does not read one.
  - **Its tests** are in ADR 0067 §13, for `Open` and for `JudgeCreation`.
  - **Its limit:** 18 or more other keys that sort before `chunks/` still hide it. The text then names the first of them.

- **A local directory that does not exist**, if the error of `openExisting` matches `fs.ErrNotExist`. The path is quoted by `strconv.QuoteToASCII`:

  ```text
  the directory "/srv/strata" of the bucket does not exist; check the path, or make a filesystem there with "strata admin create"
  ```

- **An encrypted filesystem without a key.** `cmd/strata` adds `; give --key-file PATH` after an error that matches `policy.ErrKeyMissing`. The policy
  does not know the flags. `strata admin info` and `strata admin check` do the same.
- **HTTP 403 from the store**, for the rows of ADR 0067 §7 `B: K cannot be read` and `B: the objects cannot be listed`. `internal/volume` adds this
  after the error of the store, if that matches `store.ErrForbidden`:

  ```text
  ; the keys may be wrong or lack a permission: strata needs s3:GetObject and s3:ListBucket, and s3:PutObject to write
  ```

**`store.ErrForbidden`** is a new exported value of `internal/store`, with the text `store: access denied`. An error of the S3 client for a response with
status 403 matches it by `errors.Is`. The text of that error stays as it is. The error has a method `Is` for that, and still wraps nothing (ADR 0037 §3).

- **The older classes come first.** A 403 whose error document has the code `NoSuchKey` or `NoSuchBucket` still gives `store.ErrNotFound`, and one with
  `PreconditionFailed` or `ConditionalRequestConflict` gives `store.ErrPrecondition`. Neither matches `store.ErrForbidden`. Every other 403 does, also if its
  text was withheld (ADR 0037 §3).
- **Only the status decides.** A code such as `AccessDenied` with another status does not match.
- **Every text of `internal/volume` with one of the two beginnings gets the hint**, not only that of `Open`. So it also comes for the start block that a
  creation reads, and in the log of a mount that runs and reads `fsinfo` again. The keys can be changed while a mount runs.
- **Why the hint names `s3:ListBucket`.** Without it, AWS answers 403 for an object that is not there (*Sources*). So a mount of an empty bucket, and every
  look for `root`, fails with a text that says nothing of a listing.
- **strata cannot tell which permission is missing.** A 403 also comes for a wrong key or a clock that is wrong. So the text says "may".

### 21. The removal of `internal/blobfs`

Part K11 removes it, once the crash part of the suite has passed on the new backend (part K10).

**Code and tests:**

| What | What happens |
|---|---|
| `internal/blobfs/`, all files | Deleted |
| `internal/vfs/conformance/blobfs_test.go` | Deleted |
| `internal/vfs/conformance/wrapped_test.go` | Deleted. `TestSuiteOnWrappedBlobfs` ran the tests that `blobfs` skips. `internal/bucketfs` runs them itself (§12, test 1) |
| `internal/vfs/conformance/harness_test.go` | Gets the function `discardLog` from `blobfs_test.go`, since `bucketfs_test.go` uses it. The comment that names `TestBlobfs` changes. What only `blobfs` needed goes |
| Comments that name `blobfs` in `internal/policy/policy.go`, and in files of `cmd/strata` that are no tests | Name `internal/bucketfs`, or go |
| Comments that name `blobfs` in tests of `cmd/strata`, `internal/nfs` and `internal/bucketfs` | The same. `internal/bucketfs/s3_integration_test.go` also loses `STRATA_S3_FS_BUCKET` |
| The eight lines `TLA+: docs/tla/CommitProtocol.tla` in `store.go`, `local.go` and `s3.go` of `internal/store` | Go. `trace.tsv` says which code the other models follow |
| `ci.yml`, job `s3` | Loses `TestFilesystemOverS3`, the bucket `strata-test-fs` and its variable |
| `ci.yml`, job `mount` | Loses the comparison of §24 |
| The kind `blobfs` of `mounttest/` | Goes (ADR 0075 §5) |

`cmd/strata` and `internal/nfs` have no import of `blobfs` any more before K11 starts.

**`docs/tla/`:**

- **With K9f**, `NfsDurability_AnsweredBeforeCommit` gets `CommitBeforeReply` and flips to `MustHold` (ADR 0013 §7). The rows of `trace.tsv` for
  `NfsDurability` that name `internal/blobfs` or a function of `cmd/strata` that changed name the new code.
- **With K9f too**, `NfsDurability_NoCommitBeforeReply` is new, as ADR 0013 §7 asks of each fix that lands. It is `MustFail` for `SyncOpsDurable`, with
  the constants that `NfsDurability_AnsweredBeforeCommit` has today. Its text in `manifest.tsv` says that this is what `--async-namespace` does. Without
  it, no row would show that `SyncOpsDurable` can fail. The session calibrates it. The last line of a full run then says `tla.sh: 120 of 120 passed`.
- **With K11**, `CommitProtocol.tla`, its 48 configurations, their rows in `manifest.tsv` and its rows in `trace.tsv` go. The last line of a full run then
  says `tla.sh: 72 of 72 passed`. Both numbers hold if no other row has come or gone since 119.
- **Why a module may go.** ADR 0013 §7 said that no configuration is ever deleted. It now has one exception, for a module whose code is removed.
  `docs/tla/README.md` follows with K11.
- **`ConsistencyPoint`, `TreeData` and `FsinfoSwap` have the place of `CommitProtocol`, but for three things.** After K11 no model covers them, and only Go
  tests hold them. Tests try chosen orders of events. A model tries all orders within its bounds:

  | What no model covers | What covered it for format 2 | The Go tests that hold it |
  |---|---|---|
  | A store without conditional writes, and so `--allow-unconditional-root` | `CommitProtocol_UnconditionalSingle` and others. `FsinfoSwap` leaves both out (ADR 0067 §11) | In `internal/volume`, `unconditional_test.go`, and `create_flag_test.go` for a creation. In `internal/bucketfs`, `TestRules_AllowUnconditional` |
  | A read-only mount writes nothing | The property `ReadOnlyNeverWrites`, in `CommitProtocol_Follower` and `CommitProtocol_NoReadOnlyFence` | `WritesNothingToItsBucket` of `internal/vfs/conformance`, which `TestBucketfs` runs: it makes each change in a read-only mount, and compares the whole bucket. `TestGetAttr_ReadOnlyMount` and `TestOpen_LostRootDirectory` of `internal/bucketfs` count the writes. `TestSwapOfAReadOnlyVolume` of `internal/volume`, and `TestStoreThroughReadOnly` of `internal/block` |
  | A bucket with data of a lost filesystem is never taken for an empty one | The property `LostSnapshotsKept`, in `CommitProtocol_LostRoot` and `CommitProtocol_NoInitOnlyEmpty` | In `internal/volume`, for a creation: `TestJudgeDataWithoutConfig`, `TestJudgeForeignObjects`, `TestJudgeBlocksThatAreNoStartBlock` and `TestJudgeUsedDirectories`. For a mount: `TestOpenFindsOutWhatIsThere`. Each compares the whole list of requests, and none of those is a write |

  The owner accepted the first row on 2026-12-29 (Assumption 48). The other two are my judgement (Assumption 51). No test is missing for them.
- **The check of `trace.tsv` has moved** (part K9a), to `internal/tlatrace/trace_test.go`. It must not go with `blobfs`, since it covers every model.

**`docs/adr/exemptions.md`:** K11 marks E1, E3, E4, E5, E10, E11, E13 and E15 as revoked by this ADR, since their code is gone. E8 is restated by §17.

**The source check of the policy rule.** `policy_wiring_test.go` of `blobfs` put a policy of its own into the filesystem. `internal/bucketfs` asks
`policy.Unix()` directly, so such a test is not possible. A test that reads the source takes its place, `internal/bucketfs/policy_source_test.go`. It
parses each file of the package that is no test, and fails if one of these does not hold:

1. No file names `vfs.ErrAcces` or `vfs.ErrPerm`. Only a policy gives a refusal of permission.
2. No file has a selector `GIDs`. The groups of a caller go to the policy inside the `vfs.Caller`.
3. No comparison has a selector `UID`, `GID` or `Mode` at any depth in one of its operands. A comparison is `==`, `!=`, `<`, `<=`, `>` or `>=`. One
   with the bare `nil` as an operand is left out, since it only asks whether something is set.
4. No tag of a `switch`, and no case of a `switch` that has a tag, has such a selector at any depth.
5. No argument of a call has such a selector at any depth. Two things inside an argument are left out here:
   - a composite literal whose written type is `policy.Request` or `policy.Object`. So `policy.Request{UID: *sa.UID}` is permitted. A literal of any other
     type is not left out, and neither is one without a written type;
   - a function literal. Its body is judged by the same rules as every other body.
6. The receiver of each call of a method `Check` is `policy.Unix()`, and so is the first argument of `policy.AccessBits`.
7. No index of an index expression has such a selector at any depth. A table that is read by a mode is a decision too.

*Selector* is an `*ast.SelectorExpr` with that name in `Sel`. A key of a composite literal, such as `Mode:`, is none. The rules look at the syntax
alone, so the test needs no types. **The test also runs over small sources, with these results.** Each stands in the body of a function:

| Source | Result |
|---|---|
| `if o.record.Mode&0o200 == 0 { return vfs.ErrROFS }` | Rule 3 |
| `isOwner := c.UID == o.record.UID` | Rule 3 |
| `switch c.UID { case 0: }` | Rule 4 |
| `switch id { case o.record.GID: }` | Rule 4 |
| `switch { case o.record.Mode&1 != 0: }` | Rule 3 |
| `if slices.Contains(c.GIDs, id) { return nil }` | Rule 2 |
| `if mayWrite(o.record.Mode) { return nil }` | Rule 5 |
| `if mayAct(who{id: c.UID, owner: o.record.UID}) { return nil }` | Rule 5 |
| `if writable[o.record.Mode] { return nil }` | Rule 7 |
| `return vfs.ErrAcces` | Rule 1 |
| `err := policy.Windows().Check(ask)` | Rule 6 |
| `if sa.Mode != nil { r.Mode = *sa.Mode & modeBits }` | Nothing |
| `r.UID, r.GID = own.UID, own.GID` | Nothing |
| `if sa.UID != nil && policy.Unix().Check(policy.Request{Op: policy.OpChown, UID: *sa.UID}) == nil { uid = *sa.UID }` | Nothing |
| `asks = append(asks, policy.Request{Op: policy.OpChgrp, GID: *sa.GID})` | Nothing |
| `r.UID, r.GID = ownersOfNew(c, sa, policy.Object{Mode: r.Mode, UID: c.UID, GID: c.GID})` | Nothing |
| `f.change(func() { r.Mode = *sa.Mode })` | Nothing |
| `f.change(func() { if r.Mode == 0 { return } })` | Rule 3 |

By a search of the text, no file of `internal/bucketfs` breaks a rule today. The first run of the test shows it.

**Notes in old ADRs**, which `architect` writes with K11. Each gets a note in its header that its code is gone, and where the rule lives now:

| ADRs | The rule now |
|---|---|
| 0003, 0006, 0012, 0019, 0022, 0023, 0024, 0060 | ADRs 0067 and 0068 |
| 0004, 0005, 0040, 0048 | ADRs 0063 and 0064, and §2 here |
| 0007, 0010 | ADRs 0064 and 0067 |
| 0020, 0021, 0038, 0039 | ADR 0067 |
| 0042 | ADR 0068 §6. The answer before the commit is only with `--async-namespace` |
| 0051 | ADRs 0063 to 0067, for what it says of format 2. §6 on printing stays |

The rules of the other ADRs that name `blobfs` hold for `internal/bucketfs` too, such as 0025 to 0032, 0041, 0047 and 0052. Their text stays as the
record. **The session** corrects the lines in the five agent files, which the owner approved on 2026-12-29. The line in *Project shape* of `CLAUDE.md`
names `internal/blobfs` too. The owner accepted on the same day that the session corrects that line when the code is removed.

**Issues that K11 closes:** #42, #44, #54, #71, #102, #106, #107, #151, #196, #199, #201 and #228. #84 and #171 are closed as not planned. #141 stays
open for what is left of it. #244 is done by #286.

### 22. `README.md` and `CHANGES`

**No release is cut between K9f and K12**, because the refusal of format 2 sends the reader to a procedure that comes with K12. ADR 0070 §13 forbids it
between K8 and K9 already.

**`README.md` with K9f.** Every passage that would be false is corrected. That is: the first example, *The idea*, *How a commit works*, *Layout*, *Running
it*, *Flags*, *Root inside the mount* on `--uid`, *Checking an endpoint*, *Looking into a bucket* with its three subsections, *If the root pointer or the
current snapshot is wrong*, and *Honest limitations*. Five passages are pinned:

> **While the store is away.** Programs wait until the store answers again, also if the access keys are wrong. A program waits when it reads, lists or
> looks at a file. It waits in `fsync`, and in `close` after it wrote. It also waits when it creates, removes or renames a name, or changes attributes. A
> program that writes can go on for a while. Then it waits too, once strata holds as many unsaved changes as `--max-dirty` permits, or needs data from the
> store. There is no limit. The log of strata says why. Look there first if a program hangs. If you can, wait until the store answers again.
>
> **Caution:** If you stop strata while the store is away, the changes that are not stored yet are lost. strata tries to store them for up to 60 s, and then
> says how many are lost.
>
> To end the wait all the same, stop the program, or stop strata and unmount with `sudo umount -f`.

> **When a program gets an I/O error.** A read gets one only for data that is missing or damaged. A call that creates, removes or renames a name, or that
> changes attributes, can get one when the store goes away during the call. strata had then made the change, and could not store it within 2 minutes. It
> goes on trying, so the change can still be stored later. If another program writes to the bucket, strata stores nothing more. `fsync` and `close` then get
> an I/O error too.

> **What a crash can undo.** If a call that creates, removes or renames a name, or that changes attributes, has returned without an error, the change is
> in the bucket. With `--async-namespace` it can be lost. Data that a program wrote is in the bucket once `fsync` or `close` has returned without an error.

> **An old bucket that lost its `root`.** strata can refuse a bucket because it holds a key that strata used in bucket format 2, but no `root`. That can be
> a filesystem of v0.2 or older whose object `root` was lost. **Do not empty this bucket.** Its chunks and snapshots are what a recovery would work from.
> Restore `root` from a backup or an older version of the object. Then copy the files out with v0.2.3. There is one exception. If every key in the bucket
> begins with `snapshots/00000000000000000001-`, a first run was cut short, and no file is lost.

> **Permissions.** The access keys need `s3:GetObject`, `s3:PutObject` and `s3:ListBucket` for the bucket. A read-only mount needs no `s3:PutObject`. Without
> `s3:ListBucket`, AWS answers 403 for an object that does not exist, and strata refuses the mount: "the keys may be wrong or lack a permission".

- **The fourth passage keeps a warning of today's README**, in *Running it*. The rest of that list goes, since a mount no longer creates a filesystem.

**With K12 (#286):**

- the migration by copy (ADR 0061 §6), with a caution on `--allow-root`, and that a damaged file is copied as the old mount shows it. An error of the copy
  names the file;
- before the read-only mount of the old bucket, a step for a file or directory `.snapshot` in its root directory. A writable mount by v0.2.3 can
  rename it. The other way is to copy it under another name;
- the backup of the key file and of `strata-config` (ADR 0062 §6);
- a bucket with versions: a rule for noncurrent versions, and never one for current objects (ADR 0063 §17);
- the largest chunk and the largest file (ADR 0064 §9);
- the table of memory (§18) with what was measured;
- the procedures for the findings of `strata admin check` (ADR 0070 §10);
- the redirect of an endpoint (#244);
- the sections on upgrades, and *Tests*.

**`CHANGES` with K9f.** These lines are pinned, in this order from the top. The two lines of ADR 0077 §10 follow them:

> BREAKING: strata stores a filesystem in bucket format 3 and refuses one of format 2, which every release up to v0.2.3 makes; make a new filesystem in another, empty bucket with "strata admin create", and copy the files into it from a read-only mount of the old bucket by v0.2.3.

> BREAKING: a mount creates nothing and refuses an empty bucket and a local directory that does not exist, where before a writable mount made a filesystem there; run "strata admin create" once before the first mount.

> BREAKING: the mount refuses --chunk-size, --uid and --gid, which are now flags of "strata admin create", and --snapshot-retention and --verify-chunks, which are gone because strata deletes no older state and checks every block that it fetches; remove them from the command line of the mount.

> BREAKING: --cache 0 means no cache and a negative --cache is refused, where before both meant the default of 256 MiB; leave the flag out for the default.

> BREAKING: --max-dirty of 0 or less is refused, where before it meant no limit, and so is a value that is too small: the least is 10 for chunks of up to 1 MiB, and rises with the chunk size to 70 at 16 MiB and 134 at 32 MiB; give the number of MiB of unsaved changes that strata may hold.

> BREAKING: the largest chunk of a new filesystem is 16 MiB, or 32 MiB if it is encrypted, where before --chunk-size took almost 4 GiB; give "strata admin create" a --chunk-size of at most 16384 or 32768.

> BREAKING: "strata admin info" and "strata admin check" describe a filesystem of format 3 with other lines, and check has no --all; both take --key-file, and check takes --memory; change a script that reads their output.

> BREAKING: strata refuses to create the name .snapshot in the root directory, which a later release uses for snapshots; copy such a file or directory under another name, or rename it in a writable mount by v0.2.3 before you mount the old bucket read-only.

> BREAKING: every mount of an S3 bucket needs the permission s3:ListBucket, also a read-only one, where before a mount of an existing filesystem started without it; add it to the policy of the access keys. If the store denies access, the refusal names the permissions that strata needs.

> BREAKING: a read-only mount shows what another mount has stored, usually within about a minute, where before it showed the state of its start until it was restarted; files can change while you copy them, so for a consistent copy stop the writing mount cleanly, and then start a new read-only mount and copy from it.

> strata can encrypt a filesystem before anything leaves the machine: "strata admin create --key-file PATH --generate-key" makes the key and the filesystem, and the mount takes --key-file; without the key file nobody can read the data again, so keep a copy of it.

> A call that creates, removes or renames a name, or that changes attributes, returns only once the change is in the bucket, where before a crash could undo what it had answered; such calls take longer, wait while the store does not answer, and end with an I/O error if strata made the change but could not store it within 2 minutes; --async-namespace answers them early as before.

> A program that reads, that writes more than strata can hold, or that calls fsync or close after it wrote, waits while the store does not answer, also if the access keys are wrong, where before it got an I/O error; the log says why, and a read now gives an I/O error only for data that is missing or damaged.

> strata deletes nothing from the bucket, so the bucket grows with each change that is stored: the chunks of deleted files stay as before, and now the metadata of every older state stays too, where before a mount deleted all but the last 10 snapshots by default; a later release brings a command that removes what is no longer needed.

> A file can be up to 2^31 chunks long, which is 2 PiB at the default chunk size, where before the limit was 2^20 chunks, or 1 TiB.

> If another program writes to the bucket, a mount refuses changes with "Read-only file system", and calls that wait for the bucket, such as fsync and close, end with an I/O error, where before changes failed with "Stale file handle"; reads go on.

This line follows the two of ADR 0077 §10. It is for #352, and is pinned too:

> A stop by Ctrl-C or SIGTERM stores the last changes also if the program that reads the log has ended first, as in "strata … 2>&1 | tee log", where before the next log line could end strata without its last commit.

**Compression, reading ahead and the flash cache have no line here.** v0.3 has none of them (ADR 0061 §1).

### 23. The rules that only a test of `blobfs` held

The reviewers of the 56 test files named 23 rules. Most are done: tests on `main` have them (#334), or ADR 0070 §11 does. These are open:

| Rule | Part | Test |
|---|---|---|
| Without `--max-dirty`, a mount holds at most 256 MiB of unsaved changes | K9e | `cmd/strata`: a command line without the flag gives `Options.MaxDirty` of 256 MiB |
| `--allow-unconditional-root` reaches the code that writes `fsinfo` | K9e | `cmd/strata`: with and without the flag, `Options.AllowUnconditional` is true and false. `internal/bucketfs` has the other half |
| Each row of `trace.tsv` names a symbol that exists | K9a, done | `internal/tlatrace/trace_test.go` |
| No decision on permission sits outside a policy | K9c | The source check of §21. It finds the usual forms and not every one (Assumption 41) |

K11 starts only when all four are on `main`.

### 24. How the cutover is tested

**In CI, with K9f:**

- **Job `mount`** runs `strata admin create --bucket "$RUNNER_TEMP/bucket" --no-encryption` before the first start. After the last stop it runs
  `strata admin check --contents`, which must give status 0. Its other checks stay, and so do the mount line, the record `clean shutdown` and the 16 smoke
  checks.
- **Job `s3`** gets a fourth bucket, `strata-test-admin`. It runs `strata admin create` with a new key file, and then `info` and `check` with that key.
- **Job `mounttest`** runs the kind `format3` in place of `blobfs`.
- **The comparison of large files** is a step of the job `mount`. It builds v0.2.3 from its tag, and gives each binary a new local bucket. Through
  each mount it writes one file of 1 GiB of random bytes with `fsync`, drops the caches of the kernel, starts strata again, and reads the file back. It
  prints both times and the largest memory of each process. It fails if the new binary takes more than 3 times as long.
  - **The source of v0.2.3** comes from a second step with `actions/checkout`, pinned as the first one is. It has `ref: v0.2.3`, a `path` of its own and
    `persist-credentials: false`. The first checkout fetches one commit and no tags.
  - **The step** may take 10 minutes, so the limit of the job goes from 20 to 30 minutes.
  - **K11 removes** the comparison, the second checkout and the higher limit.

**By hand:**

| # | What | Client | Who | When |
|---|---|---|---|---|
| H1 | The short check: create, mount with the printed line, copy a directory tree, read, rename, remove, unmount, mount again, compare. Then a clean stop | macOS | the owner, with the session's commands | Just before K9f merges. The owner accepted this on 2026-12-29 (Assumption 44) |
| H2 | Test 14 of ADR 0068 §14: the store hangs for 5 minutes while a `MKDIR`, a `REMOVE` and a `RENAME` wait. The same with 10 minutes in a test build | Linux and macOS | the owner | Before the tag |
| H3 | A name whose record is free is listed and removed (ADR 0066 §9) | Linux and macOS | the owner. A test of `internal/bucketfs` makes the bucket | Before the tag |
| H4 | `> file` and `chmod 444` followed by `> file` (ADR 0077 §9) | macOS. The suite has Linux | the owner | Before the tag |
| H5 | The migration, step by step as the README says, from a bucket that v0.2.3 made | Linux | the session, on a machine that may be lost | With K12 |
| H6 | Many small files at once over one connection, to see if 64 calls are enough (ADR 0068) | Linux | the session, the same | Before the tag |

macOS has no test of a mount in CI, so H1 to H4 are the only ones there.

### 25. The parts

**The cutover can be split.** Five parts change nothing that a user sees, and each leaves `main` sound. The last one is the switch. It cannot be split
further: a `main` that mounts format 3 while `strata admin create`, `info` and `check` know another format would make filesystems that it cannot describe,
or describe ones that it cannot mount.

| Part | What | Who | Waits for |
|---|---|---|---|
| K9a | The check of `trace.tsv` moves to `internal/tlatrace` | **Done**, in the pull request that brings this revision. It has the new test, the deletion of `internal/blobfs/tla_trace_test.go` and the change of `docs/tla/README.md` | nothing |
| K9b | The tests of `internal/nfs` run over `internal/bucketfs` | `test-author` | K4, C2a. It merges last before K9f, since `main` still mounts `blobfs` until then |
| K9c | The source check of §21 | `test-author` | K4 |
| K9d | In `internal/store`: `store.ErrForbidden`. In `internal/volume`: the hint of §20 after a 403, and the refusal of a bucket of format 2 without `root`, in `open.go` and `judge.go` | `coder`, `test-author` | K3, which changes `internal/store`. K5 and K8, which change `internal/volume` |
| K9e | The new mount in a file of its own, `cmd/strata/mount.go`, with the ending of §20 for a missing key. In `cmd/strata/flags.go`, the refusal of the flags that moved or went. Only tests reach either | `coder`, `test-author` | K8, which changes `cmd/strata`, and C2a |
| K9f | The switch | all four, below | K7, K9a to K9e |

K9d and K9e share no file, so they can run at the same time.

**K9e has these functions**, which its two workers share:

```go
// registerMountFlags defines the flags of the mount in fs, as §17 has them.
func registerMountFlags(fs *flag.FlagSet) mountFlags

// judgeMountFlags judges the command line, and contacts no store. A refusal is a usageError, but not if strata
// cannot find out whether the key file is in the bucket (§17).
func judgeMountFlags(given mountFlags) (mountPlan, error)

// options is what bucketfs.Open gets. key is nil without --key-file.
func (p mountPlan) options(objects volume.Objects, key *seal.Key, log *slog.Logger) bucketfs.Options

// runMount does steps 4 to 12 of §16, and the stop of §19. In step 6 it makes a context from ctx that a signal ends,
// and from there on the end of ctx does the same as a signal.
func runMount(ctx context.Context, p mountPlan, stderr io.Writer, log *slog.Logger) error
```

**The tests of K9e on signals** end `ctx`, and look at the error that `runMount` returns:

- **During `Open`**, on a store that holds a request until its context ends: an error, and no `clean shutdown` in the log.
- **After `Open` and before step 12**: nil, and `clean shutdown`. A writer at `stderr` that ends `ctx` when it gets the first line of step 11 gives that
  moment.
- **While it serves**: nil, and `clean shutdown`.

**K9e beside today's mount.** `run` keeps its flags, its texts and `internal/blobfs` until K9f:

- **The refusal of a flag that moved or went** is in `parseFlags`, for a `FlagSet` with the name `strata` that does not define the flag. That of `run`
  still defines all five, so nothing changes there. That of the new mount does not. K9f takes them out of `run`, and the refusal then holds for the user.
- **`runMount` does not do steps 1 to 3.** `run` does them in K9f: `--help`, `--version`, the logger, `starting`, and `judgeMountFlags`.
- **`judgeMountFlags` refuses a missing `--bucket` too**, as today: `--bucket is required`.
- **`runMount` has no table of states** (exemption E35). A mount starts, serves and stops, so it has a lifecycle. But the order of the steps is that of the
  statements, as in E9 and E19. No variable says which step runs, and no code asks for it, so a table would refuse nothing. The server, the points and the
  key have their own machines. The tests of K9e pin the order.
- **What no test of K9e sees**, so that review looks at it: that the key is destroyed after an `Open` that failed, `SIGPIPE`, a second signal, a server that
  stops serving by itself, and the error of a `Close` that could not store all.

**The files of K9f:**

| Who | Files |
|---|---|
| `coder` | The files of `cmd/strata` that are no tests. `run` calls `runMount`, `create` joins the commands, `info` and `check` use `internal/inspect`, and `--key-file` and `--memory` come. The least chunk size becomes a constant there, so that nothing imports `blobfs`. Also `scripts/demo.sh`, and `mounttest/README.md`, which names the kind. In `internal/bucketfs`, `internal/change` and `internal/point`, only the lines `TLA+: docs/tla/NfsDurability.tla` (below), and in `internal/bucketfs/open.go` the record `filesystem opened` (§1) |
| `test-author` | The tests of `cmd/strata`, test 47 of ADR 0067 §13 among them, which now wants `create` to be reachable. The kind `format3` in the tests of `mounttest/`, those of the harness included. The row of this kind fills the field `Config.Create` of the harness, which K7 brings, with `admin create` and `--chunk-size 4` (ADR 0075 §5). So no code of the harness changes. A test of `filesystem opened` in `internal/bucketfs` (§1): its attributes and its place in a writable and in a read-only mount, and that an `Open` that fails does not log it |
| `architect` | `README.md`, `CHANGES`, `docs/DESIGN.md`, `docs/vocabulary.md`, `docs/strata-measure.md`, notes in ADRs 0003, 0008 and 0042, and `docs/tla/` with the new configuration of §21 and the new rows of `trace.tsv` |
| the session | `.github/workflows/ci.yml`. It deletes the files of `cmd/strata` that have no use any more, such as `verify.go`, which the two workers name in their reports. It calibrates the new configuration, and runs all models |

**The lines `TLA+:` of `NfsDurability`.** ADR 0013 §6 asks for such a line in each function that a pull request traces for the first time. The rows of
`trace.tsv` for `Apply`, `OwnCommit`, `OwnCommitFails`, `Tick`, `CommitterStop` and `FinalCommit` named functions of `internal/blobfs` before. With K9f they
name functions of the three packages above, and `runMount`:

| File | Function | Its line gives |
|---|---|---|
| `cmd/strata/mount.go` | `runMount` | `Init`. `run` loses it |
| `cmd/strata/main.go` | `stopServing` | `StopDispatch, FinalCommit`. It loses `CommitterStop` |
| `internal/bucketfs/fs.go` | `(*FS).Close` | `FinalCommit` |
| `internal/bucketfs/commit.go` | `(*FS).Commit` | `OwnCommit, OwnCommitFails` |
| `internal/bucketfs/mutate.go` | `(*FS).applyThen` | `OwnCommit, OwnCommitFails` |
| `internal/bucketfs/mutate.go` | `(*FS).enterAndStep` | `Apply` |
| `internal/change/step.go` | `(*Sets).Apply` | `Apply` |
| `internal/point/pass.go` | `(*Pass).try` | `Apply` |
| `internal/point/wait.go` | `(*wait).look` | `OwnCommit, OwnCommitFails` |
| `internal/point/mount.go` | `(*Points).shut` | `FinalCommit` |
| `internal/point/driver.go` | `(*Points).stopOnce` | `FinalCommit` |
| `internal/point/driver.go` | `(*driver).run` | `FinalCommit` |
| `internal/point/driver.go` | `(*driver).await` | `CommitterStop` |
| `internal/point/driver.go` | `(*driver).startPoint` | `Tick` |
| `internal/point/driver.go` | `(*driver).afterPoint` | `OwnCommit, Tick` |

`finalCommit` and `main` keep theirs.

**No command of K9f changes a filesystem of format 2.** Each row says why:

| Command | What it can do to a bucket of format 2 |
|---|---|
| The mount, with any flag | Nothing. `volume.Open` finds the object `root`, or a key of format 2 without it (§20), and refuses. A mount has written nothing before that, and `--allow-unconditional-root` changes only how `fsinfo` is written later |
| `strata admin create`, with any flag, `--resume` too | Nothing. `JudgeCreation` lists the bucket and refuses before the first write (ADR 0067 §6) |
| `strata admin info` and `strata admin check` | Nothing. `internal/inspect` gets a `Bucket`, which has no method that writes (ADR 0070 §3) |
| `strata admin test-store` | It writes and deletes only objects whose keys begin with `strata-check/` and the time of the run, as `--check` always did. It reads no other object, so it does not know what the bucket holds. No key of format 2 begins with `strata-check/`. v0.2.3 passes over such objects |

A test of `cmd/strata` runs each command with each flag that could lead to a write, on a local bucket of format 2 with its `root` and on one without. It
compares every file of the bucket before and after. For `test-store` it compares every object that is not under `strata-check/`, and finds none there
at the end.

**`scripts/demo.sh`** makes an empty directory and mounts it, which a mount refuses from K9f on. So it changes in two ways:

- It runs `strata admin create --bucket "$bucket" --no-encryption` before the mount, if the directory of the bucket is empty or not there.
- The directory is `$root/bucket-v3` in place of `$root/bucket`. An older demo can have left a filesystem of format 2 in the old one.

No other script starts strata.

**K10** is the crash part of ADR 0075, on the new backend. **K11** is one pull request, because the code, its tests and its trace rows must go together.
In this order:

| Step | Who | What |
|---|---|---|
| 1 | `test-author` | In `internal/vfs/conformance`: moves `discardLog` from `blobfs_test.go` to `harness_test.go` in one step, so that the package compiles before and after the deletion. Changes the comments there, and in tests of `cmd/strata`, `internal/nfs` and `internal/bucketfs`. Removes the kind `blobfs` from `mounttest/*_test.go` |
| 2 | `coder` | Changes the comments in `internal/policy/policy.go`, in files of `cmd/strata` that are no tests, and in `store.go`, `local.go` and `s3.go` of `internal/store`. Changes `mounttest/README.md` if it still names the kind `blobfs` |
| 3 | `architect` | Changes `docs/`: the tables of `docs/tla/`, its README and the comments of the modules that stay, the exemptions, the notes, `docs/vocabulary.md`, `docs/DESIGN.md` and `docs/nfsv4-assessment.md`. Changes `README.md` where it still names `internal/blobfs` or `TestFilesystemOverS3` |
| 4 | the session | Deletes `internal/blobfs/`, `blobfs_test.go` and `wrapped_test.go` in `internal/vfs/conformance/`, `docs/tla/CommitProtocol.tla`, and `docs/tla/CommitProtocol.cfg` and `docs/tla/CommitProtocol_*.cfg`. Changes `ci.yml`, the agent files, and the line of `CLAUDE.md` that names `internal/blobfs` |
| 5 | the session | Runs the merge bar and every model |

Steps 1 to 3 have separate files, and can run at the same time. Step 4 comes after them. **K12** is #286 and needs K9f alone.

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

### Three answers on the cutover

The session asked three questions about the cutover half. The owner answered on 2026-12-29 with "Accept all three". What was accepted:

- **The short check on the owner's Mac** comes just before K9f merges: create, mount, copy, read, rename, delete, mount again (H1 of §24). The longer tests
  by hand come before the release.
- **The session may correct the line in `CLAUDE.md`** that names `internal/blobfs`, when that code is removed (K11, §21).
- **A store without conditional writes** is checked only by tests once `CommitProtocol` is gone (§21, Assumption 48). The answer covers this case alone, and
  not the two others of the table in §21.

## Assumptions

Each is my judgement. The owner has accepted 2, 3 and 4 (O9), and 44 and 48.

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

The rest is about the cutover. The owner has decided what `--cache 0` and `--max-dirty 0` mean, that a mount names `s3:ListBucket`, and that `strata`
only mounts.

29. The order of §16. The key is read before the store is opened, so that a wrong path costs no request. strata listens only after `Open`, as today.
30. strata does not wait for the store at the start (§16). O9 speaks of programs that read. The other way was to serve at once and let them wait. A
    mistyped bucket would then look like an outage.
31. A negative `--cache` is refused (§17). The other way was to take it as 0. The owner decided only on 0.
32. A `--key-file` inside the directory of a local bucket is refused for a mount too (§17). ADR 0067 §6 asks it of a creation alone. The key can be
    moved, so the refusal keeps nobody out.
33. A flag that moved or went has a text of its own, and is refused whatever its value (§17). `--verify-chunks=true` asks for what strata does, and is
    refused too, so that a command line is cleaned once.
34. All texts of §17, §19 and §20 that no other ADR pins, and the texts of `--help`.
35. A `--max-dirty` from 1 to the least value has status 1 and not 2 (§17), since the bucket decides it and not the command line.
36. The mount sets no memory limit for Go (§18), and compares no flag with the memory of the machine.
37. The sums of §18. They add up figures of ADRs 0063 and 0068, which may not all be reached at the same time. They leave out running calls and the
    third by which the cache can pass its budget, so a process can also need more.
38. `clean shutdown` has no attributes (§19). A number of the epoch would need a new method of `FS`, for one log line.
39. The 403 hint names three permissions, and comes for every 403 (§20). It is in `internal/volume`, so `strata admin` has it too.
40. The list of old ADRs that get a note (§21) comes from their titles and the index. `architect` reads each one before it writes the note.
41. The seven rules of the source check (§21). It finds a decision by the names of the fields. At least these forms get past it: an id or a mode that is
    copied into another variable first, one that is put into a literal outside a call, and a whole record that is handed to a function of another
    package. These get past it too:
    - a method value of a policy, such as `check := policy.Unix().Check`, which is called later;
    - the package `policy` or `vfs` under another import name;
    - a method that is called on the field itself and whose result decides, such as `if o.record.Mode.mayWrite() { … }`;
    - an id or a mode as a bound of a slice expression;
    - a helper that returns the field, whose result is then compared;
    - a function literal in an argument that is called at once, such as `mayWrite(func() uint32 { return o.record.Mode }())`. Rule 5 leaves a function
      literal out, and does not ask if it is called there.

    So review stays.
42. The size of 1 GiB, the factor of 3 and the 10 minutes in the comparison (§24). It runs on a local disk, so it
    shows the cost of strata and not that of a store. The factor is wide, because machines of CI differ from run to run.
43. The comparison builds v0.2.3 from its tag, and not the parent commit. A tag stays, and v0.2.3 is what a user compares with.
44. H1 comes before K9f merges, and H2 to H6 later (§24). No release is at risk before the tag. But a mount that does not work on a Mac at all would
    make `main` useless there.
45. K9e puts code into the binary that no command line reaches, as `strata create` was (ADR 0067 §6). It keeps K9f small enough to review.
46. No release between K9f and K12 (§22).
47. The text for a bucket of format 2 without its `root` (§20), that a key of format 2 is named before every other foreign key, and the limit of 18, which
    a creation already had. Another program can use `chunks/` too, so the text says what the bucket can be, and not what it is. The other way was to
    list both prefixes with two more requests. That would also find an old filesystem behind 18 other keys, which is rare.
48. No model for a store without conditional writes after K11 (§21). The owner accepted this on 2026-12-29. The other way was to add such a store to
    `FsinfoSwap` before K11. The flag is for few stores, it is off by default, and its help says that a second mount goes undetected. The Go tests cover
    the order of the read and the write.
49. When a signal gives which status (§19). The other way was to catch signals before the key file is read. Ctrl-C would then do nothing while that
    read hangs. After `Open`, the end is clean and nothing was changed, so 0 is right.
50. In K9f, `scripts/demo.sh` uses a new directory (§25). It leaves the old one where it is, since a script must not delete files that a user may want.
51. No model after K11 for a read-only mount that writes nothing, and for a bucket with data of a lost filesystem (§21). The other way was to add both to
    `FsinfoSwap`. Neither rule is about the order in which two writers act, which is what a model is for:
    - a read-only mount gets a block layer that cannot store and a volume that cannot swap, so no code of it writes;
    - a creation judges the bucket by reads, before its first write. A mount creates nothing.

    v0.3 deletes no block, so a mistake here destroys no old data. The ADR that brings the first deletion looks at both rules again.
52. A mount takes `SIGPIPE` (§19). The mount of format 2 does not. The other way was to leave it to Go, as every other signal. A `tee` that ends first
    would then cost the changes that no call waited for.
53. The older classes of an S3 error come before `store.ErrForbidden` (§20). A store that sends such a code with 403 is odd. The code that reads the classes
    today keeps its answers.
54. Every text with one of the two beginnings gets the hint (§20). The other way was to give it only to `Open` and to a creation. The log of a mount
    whose keys were changed would then say less than its next start.
55. The refusal of a flag that moved or went depends on the `FlagSet` until K9f (§25). The other way was to add it in K9f. K9f is large enough.
56. The list of what no test of K9e sees (§25). A test of the last two would need a listener that fails or a store that is away for 60 s.
57. `runMount` gets an exemption from the state rule, E35 (§25). The other way was to say that the rule does not reach a straight line. E9 and E19 are
    straight lines too, and have an entry.
58. The record `filesystem opened`, its attributes and its place (§1, §19). The other way was to log it in `cmd/strata`, which would need a new method of
    `FS` for one line. That a user of the machine who can read the log sees the label of the last writer is no new exposure: the log already names the
    bucket.
59. The two functions for the stop of the committer and the last point (§25). In the model they are two processes, and in the code one goroutine. The
    header of the module says how its steps map to the code (its J7 and R6). The other way was to change the module, which would need new
    configurations for no new property.
60. The line of `CHANGES` for #352 (§22). It has no `BREAKING:`, since nobody has to act.
61. `strata admin test-store` accepts a bucket that holds a filesystem, of any format (§25). To refuse one would make it useless for the store that an
    operator already uses. It was so before.
62. The kinds of the values in `filesystem opened`, and `stored` as text in whole seconds (§1). A `slog` time would show milliseconds, and an operator could
    then not compare the line with that of `strata admin info` by eye.
63. The line of `CHANGES` on a read-only mount has `BREAKING:` (§22). No document promised a view that stands still. But the same command line now gives a
    copy that can mix two moments, without an error, to someone who backs up from a read-only mount beside a writer. ADR 0045 counts a command line that no
    longer works as before. The README tells the reader to start a new read-only mount for a consistent copy, and not to wait for a running one: a move to
    a newer root logs nothing (ADR 0067 §9), so there is no sure sign that a running one has caught up.

## Alternatives considered

- **Hold a read inside strata until the store is back**, without a reply. The client would then send it again over the same connection, and
  the places of the connection would fill with calls that nobody waits for any more.
- **An error for a permanent refusal, and a wait for the rest.** It would tell an operator sooner that the keys are wrong. But a program could
  then take a file for broken, and the owner chose to wait.
- **One long hold of the gate for a look-up.** No fetch may run in it, so it cannot find the number of the second object.
- **A second table of statuses in this package.** It could give a read another status than a change for the same error.
- **Keep the totals exact by a scan of the sets.** `FSSTAT` would then take longer the more has changed.
- **A flag that chooses the backend**, for a time with both (§25). Each command would then need to know both formats, and a user could give the wrong
  one. The hidden mount of K9e gives the same safety to the review.
- **The whole cutover in one pull request.** It would change `cmd/strata`, `internal/store`, `internal/volume`, `internal/nfs` and the documents at once.
- **`GOMEMLIMIT` set by strata from both flags** (§18). A sum that is too low would make every call slow, and nobody would see why.
- **Keep `NfsDurability_AnsweredBeforeCommit` as a case that must fail** (§21). ADR 0013 §7 says that it flips with the code that closes the gap.
  `NfsDurability_NoCommitBeforeReply` is the case that must fail from then on.

## Consequences

**Better:** a call answers from one moment, also beside a point. A store that is away breaks no program that reads. Cached files stay readable. A
listing never gives more than the client asked for.

**Worse:** with wrong keys, or a store that never comes back, a program hangs and shows nothing. Only the log says why, and an operator has to
know that. **The README (#286) must say so**, with wrong keys as the example (§15). A backup or a script needs a limit of its own. A change of the
same request can lose its permit a moment too early. On a slow store, some replies have no attributes.

**Risk:** the duty on parents rests on this package alone (§6). A mistake there could store a loop. Test 10 is for that.

**Of the cutover:** every user of v0.2 must copy their files, and change the command line of the mount. Whoever gives `--max-dirty 0` must now
choose a limit. Keys without `s3:ListBucket` no longer mount. After K11, no model covers three things: a store without conditional writes, that a
read-only mount writes nothing, and that a bucket with data of a lost filesystem is not taken for an empty one. Go tests hold them (§21). In
return, a mount never makes a filesystem by mistake, and each refusal says what to do. Until K11, `main` holds two backends, and only one is mounted.

## What this changes elsewhere

- **ADR 0063 §2 and §20:** `ErrFault`.
- **ADR 0064 §12:** the row of a store's failure, and the sentence that a read keeps `vfs.ErrIO`.
- **ADR 0065 §5 and §12**, and **ADR 0066 §5, §9 and §11:** the same for a record and for a block of a directory.
- **ADR 0065 §9** and **ADR 0066 §5:** `..` in a listing.
- **ADR 0067**, the table of what it changed in other ADRs: the row of ADR 0065 §5.
- **ADR 0068:** Assumptions 2 and 15, the owner's decisions, §9, §12, §13 and the row P7 of §16.
- **ADR 0061 §9 and §10**, `docs/adr/exemptions.md` E18 and E31, `docs/vocabulary.md` V20, `docs/DESIGN.md`.

The cutover half changes these:

- **ADR 0067 §7:** the text after a 403 (§20), with part K9d. A note in its header says so.
- **ADR 0067 §6, §7 and §13, and its Assumption 35:** the refusal of a bucket of format 2 without its `root`, which key is named, and the limit of the last
  listing (§20), with part K9d.
- **ADR 0013 §7:** a module goes with its configurations when the code that it models is removed (§21).
- **ADR 0033 §3 and §6:** `stopServing` waits for no committer (§19), with part K9f. A note in its header says so.
- **ADR 0008 §3** on `--cache`, and **ADR 0003 §1** on a `--max-dirty` without a limit: §17, with part K9f.
- **ADR 0042:** its gap is closed for the calls that wait (§21), with part K9f. A note in its header says so.
- **`docs/adr/exemptions.md`:** E8 now names the checks of the mount, and E35 is new (§25). The revocations of §21 come with K11.
- **`docs/vocabulary.md`** gains no entry, because the cutover adds no machine and no policy.
- **The ADRs of the table in §21**, with K11.

## What this does not decide

- The write cache and the emergency directory, which come after v0.3 (ADR 0074).
- Compression, which comes with the next release (ADR 0073 §19). The memory that it needs is in §10 there.
- Read-ahead (ADR 0071) and the flash cache (ADR 0072), which come with the next release too. Both change what is cached, and no answer of §3.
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
