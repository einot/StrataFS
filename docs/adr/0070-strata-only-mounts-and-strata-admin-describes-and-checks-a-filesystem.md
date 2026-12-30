# 0070. `strata` only mounts, and `strata admin` describes and checks a filesystem

**Status:** Accepted, on the owner's layout of 2026-12-28 (*Context*). Parts K5, K8 and K9 bring the code (§13)
**Date:** 2026-12-29
**Revised:** 2026-12-29 — for the owner's decision of that day that compression leaves v0.3 (ADR 0073, *Context*). Part K8 also takes compression out of the
creation (§13). §7 says what `info` and `check` show of a filesystem that compresses. The package of §3 and its rules did not change.
**Revised:** 2026-12-29 — after `internal/inspect` was written, tested and reviewed. Changed: the inode file is judged by byte offsets, as a mount reads it
(§5); an entry gives the path of its directory (§7); the pages of a listing fit into `Memory` (§8); and the 64 blocks in a row are different ones (§6). Now
said: `twice` and `parent`, the epoch of each line, what a path is, the texts for the snapshot table, and what memory a check takes. The types and
signatures of §3 are the same, and some of their comments are not. Assumptions 16 to 25 are new.
**Revised:** 2026-12-29 — after a review of these documents. No name with `twice` is to be removed through a mount (§5, §10). A second limit ends a run
whose store is gone (§6), so the text of `ErrNoAnswer` has no number any more (§3). A path goes only by names that a mount follows, for files too (§7). The
first look of a listing always asks for 10,000 keys (§8).
**Revised:** 2026-12-29 — for the briefs of part K8. Now said: the type in the entry decides what counts as a directory (§5), what `--check=false` and
`-check` give (§1), and the help texts, the lists and the bucket of format 3 in K8 (§13). Assumptions 26 and 27 are new.
**Revised:** 2026-12-30 — for the briefs of part K9, which is part K9f of ADR 0069. §13 has the help texts of K9. Assumption 28 is new. No rule changed.
**Revised:** 2026-12-30 — after the review of part K9. One rule is new: every command and the mount refuse a local `--bucket` that leads to two directories
(§1, §11, Assumption 30). Before, only `create` did so in every case, and the others only with `--key-file`. The default of `MaxNames` has a limit where
`int` has 32 bits (§3, §8, Assumption 31).
**Issue:** #123 has one of its findings. #10 asked for the first commands

## Context

**What exists.** `strata info`, `strata snapshots` and `strata verify` read a filesystem of format 2, by ADR 0046. `strata --check` probes a store.
`strata create` is written, and no command line reaches it (ADR 0067 §6). All of them but `--check` and `create` use `internal/blobfs`, which goes.

**The owner's layout** of 2026-12-28: `strata` only mounts. Everything else is under `strata admin`: `create`, `info`, `check`, and `test-store`,
which is today's `--check`. `repair` and `upgrade` come later. An old form stops with status 2 and names the new one. It is a breaking change.

**What the plan of the cutover settled:**

- The exit statuses 0, 1, 2 and 3 keep their meaning.
- A check that could not check everything never gives 0.
- `snapshots` goes, and `info` shows the retained roots.
- `test-store` gets no probes of throughput, since `strata-measure` has them. This settles the question of ADR 0063 §13.
- Nothing reads format 2. Its files are copied with a v0.2 release (ADR 0061 §6).

**Five rules that only tests of `internal/blobfs` hold today.** They must outlive it:

- **S1.** A command that runs beside a live mount never calls the work of that mount damage. A block that is gone is damage only if the newest state
  of the filesystem still names it. If that cannot be told, the block is `unchecked`.
- **S2.** An error of the store is never damage, and never lets a run end as intact. If damage was found before the error, both are reported, and
  damage decides the exit status. A store that stops answering ends the run.
- **S3.** If the whole bucket, or the object that names the filesystem, goes away during a run, the run never ends as intact.
- **S4.** The commands and a mount agree on what is damaged. What a mount refuses as damaged, they report as damaged. What a mount opens, they do
  not refuse. A higher level is no damage.
- **S5.** A check that is cancelled, or whose report cannot be written, stops soon. It leaves no goroutine and no request behind, and does not turn
  the cancellation into findings.

**The rule over all five:** a run ends as intact only if it looked at everything that it promises, and found all of it sound.

**The size** is that of ADR 0061: 10^8 files and 1 PiB. ADR 0046's `verify` holds every name in memory, so it cannot be carried over.

**Terms.** The *state* is what one root of the inode file leads to. A *place* is an object, an offset in it, and a level of its tree. *Metadata* is
every block but a chunk.

## Decision

### 1. The command line

```
strata --bucket BUCKET [flags]           mount
strata --version                         the build
strata admin COMMAND [flags]             one of: create, info, check, test-store
```

- **If the first argument is `admin`**, the second is the command. ADR 0049 holds for its flags, and ADR 0076 for the flags for the store.
- **Flags of every command:** `--bucket`, `--endpoint`, `--region`, `--path-style` and `--help`.
- **More flags:** `--key-file` for `info` and `check`, `--contents` and `--memory` for `check`, and `--allow-unconditional-root` for `test-store`.
  `create` has those of ADR 0067 §6. No other flag exists.
- **`--memory MIB`** is how much memory a check may use, 1024 by default (§8). Below 512 it is refused with
  `--memory 100 is too small: give at least 512`. Above 65536 it is refused with
  `--memory 1073741824 is too large: give at most 65536, which is 64 GiB`. Each has the number that was given, and is judged with the flags.
- **`--all` goes**, since a check looks at the active state alone. From part K9 on, it gives status 2 and
  `--all is gone: strata admin check looks at the active state alone`. The `BREAKING:` line of K9 names it.
- **The order of the checks** is that of ADR 0046 §1. After the flags for the store come `--memory` and then `--key-file`, which has the refusals and the
  texts of the mount (ADR 0069 §17). The key file is read after the flags are judged, and before the store is opened (ADR 0062 §9). These checks judge if
  an input is fit to run with, and not who may act, so exemption E8 covers them.
- **No command creates a directory**, except `create`. `test-store` refuses a local directory that does not exist, with status 1. `--check` made it.
- **Every command, and the mount, refuses a local `--bucket` that leads to two directories**, with status 2 and text 12 of ADR 0067 §6. That section has the
  check. For `link/../b`, the store looks for the bucket where the system finds it, but reads and writes at the path that Go has shortened as text. So
  `test-store` made a directory there and left it, and `check` compares the blocks of one directory with a listing of the other.
  - **The place in the order:** in `test-store`, right after the flags for the store. In `info`, `check` and the mount, where it was with `--key-file`: after
    a `--key-file` that ends in a separator, and before one inside the bucket. In `create`, as ADR 0067 §6 says.
  - **One function has it:** `judgeBucketPath(ref bucketRef, bucket string) error`, in `cmd/strata/create.go`. It gives nil for an S3 bucket. `create`,
    `judgeKeyFlag` and `test-store` call it.
  - **Why the store is not changed now.** `store.Local` could join its paths without shortening them. But that would move the objects of every local bucket
    that was made with such a path, and it changes a package that every test uses. With this refusal no command reaches the fault.

**The old forms.** Each gives status 2, the text after `strata: `, and then the line `Run "strata admin --help" to list the commands.` These are
pinned:

| Command line | Text |
|---|---|
| `strata info` | `"strata info" is now "strata admin info"` |
| `strata verify` | `"strata verify" is now "strata admin check"` |
| `strata create` | `"strata create" is now "strata admin create"` |
| `strata snapshots` | `"strata snapshots" is gone; "strata admin info" lists the older roots that the bucket still holds` |
| `strata x`, also with an empty `x` | `unknown command "x": strata mounts a bucket, and all other commands are under "strata admin"` |
| `strata admin` | `"strata admin" needs a command: create, info, check or test-store` |
| `strata admin x` | `unknown command "admin x": the commands are create, info, check and test-store` |
| `strata admin --bucket B info`, and every other first argument with a dash but `--help` and `-h` | `a command comes first, as in "strata admin info --bucket BUCKET"` |
| `strata --bucket B info` | `unexpected argument "info": a command comes first, as in "strata admin info --bucket BUCKET"`. `verify` names `check`, and `create`, `check`, `test-store` and `admin` name `create`, `check`, `test-store` and `info` |
| `strata --bucket B snapshots` | `unexpected argument "snapshots": "strata snapshots" is gone; "strata admin info" lists the older roots that the bucket still holds` |
| `strata --bucket B --check` | `--check is now "strata admin test-store"`, judged where the flag stands |

- **An old form is judged before anything else.** What follows the word is not looked at, so `strata info --help` gives the same text.
- **`strata admin --help` and `strata admin -h`** print the commands, one line for each, and give status 0.
- **`strata --read-only --check`** needs no rule of its own any more. ADR 0036 §2 ends with the flag.
- **`--check` with a value**, such as `--check=false`, gives the text of `--check`. `-check` is an unknown flag, with the text of ADR 0049 §3. So is `--check`
  after `strata admin COMMAND`.
- **At the cutover** `--chunk-size`, `--uid` and `--gid` leave the mount (ADR 0067). Each then gives the text
  `--chunk-size is now a flag of "strata admin create"`, with its own name.

### 2. `test-store`

It is today's `--check` with its ten probes, its report and its two statuses: 0, and 1 if a required probe failed. Two things change:

- **One text**, since nothing prunes snapshots in format 3. The row `list with prefix` says
  `strata admin check compares what it lists with what the files name`.
- **It says what it leaves behind.** It writes under `strata-check/`, and removes its objects at the end. If the listing or a removal fails then, it
  prints the line `Some probe objects could not be removed. Delete everything under strata-check/ before you create a filesystem here.` as the last
  line of its report. The status does not change.

A run that is interrupted leaves its objects, and says nothing. `create` then refuses the bucket, because it holds an object that is not of a
filesystem. The README says that everything under `strata-check/` can be deleted (§10).

### 3. The package

`internal/inspect` describes and checks a filesystem of format 3. It writes nothing:

- `Bucket` has no method that writes. Inside, an adapter gives `internal/volume` the two methods that it asks for. Both return
  `store.ErrUnsupported`, and send nothing.
- Texts name the store as a mount does. If `Bucket` is a `store.ReadOnly`, the name is that of the store in it, without ` (read-only)`.
- The block layer gets `block.ReadOnly`, no tier and no cache (ADR 0063 §13).
- No writable `Open` is called. No local directory is made.

```go
// Bucket is all that this package may ask of a bucket. Every store.Store is one.
type Bucket interface {
	store.Reader
	GetWithETag(ctx context.Context, key string) ([]byte, string, error)
	Name() string
}

// Options is what Open needs. Encrypted says that a key was given. A nil Bucket or Log, and an
// Encrypted that does not fit Key, give the errors of volume.Open, and no request is made.
type Options struct {
	Bucket    Bucket
	Encrypted bool
	Key       *seal.Key    // the caller destroys it once Open has returned, also with an error
	Log       *slog.Logger // the warnings of ADR 0067 §1 and §9
}

// Description is what is known of a filesystem. After an error it has what was found out before.
type Description struct {
	Config *seal.UnverifiedConfig // nil if no sound strata-config was read

	// IsVerified says that the check of Config fits. For an encrypted filesystem it needs the key, so
	// nobody without the key has altered Config. For a plain one it is a digest that anybody can
	// compute. It then excludes an accident, and not a deliberate change.
	IsVerified bool

	Info *fsinfo.Info // nil if no sound fsinfo was read
}

// Filesystem is a filesystem that Open has read. There is nothing to close.
type Filesystem struct{ /* … */ }

// Open reads what a read-only mount reads at its start, and refuses what that refuses, with the
// same error. It judges a refusal for damage twice (§4).
func Open(ctx context.Context, o Options) (*Filesystem, Description, error)

// IsDamage says whether err, from Open or Check, is damage. Every other error is not.
func IsDamage(err error) bool

// CheckOptions says what Check does. A number of zero or less selects its default.
type CheckOptions struct {
	Contents bool // fetch every chunk

	// Progress is nil for none, and is never called twice at once. Each pass of a step begins with a
	// call whose Done is 0. The run asks the bucket nothing between the end of what came before and
	// the return of that call. After it, Progress is called each time that Done has grown. In a file
	// that is after each node that names chunks, or with Contents after each chunk, and not only at
	// the end of the file. No call is left out to save time: the caller limits its own output.
	Progress func(Progress)

	Memory   int64 // bytes that the run plans for: 1<<30. Below 1<<29 or above 1<<36 it is ErrMemory
	Workers  int   // requests at once: 32
	MaxNames int   // names of chunks at once: Memory/16, at most math.MaxInt/32+1. Above Memory/16 it is ErrMemory
	MaxTable int64 // bytes for what is known of objects: Memory/2. A larger one is ErrMemory
	MaxLists int   // passes of StepList: 64
}

// Progress says how far a pass of a step is.
type Progress struct {
	Step Step
	Pass int // 1 for the first pass of the step

	// Done and Total have the unit of the step. Total can be an estimate, so Done can pass it.
	Done, Total uint64
}

type Step string

// The steps, with their units. The totals of the first four come from the record of the inode file.
const (
	StepRecords Step = "read objects"   // objects
	StepNames   Step = "read names"     // names in directories, against the number of objects
	StepFiles   Step = "read files"     // bytes in use, as the record counts them (§5)
	StepLook    Step = "look at chunks" // the same
	StepList    Step = "list chunks"    // parts of the listing
	StepPaths   Step = "find paths"     // names in directories, against the number of objects
)

// Kind is the first word of the line of a finding.
type Kind string

const (
	// Damage.
	KindMissing   Kind = "missing"   // the bucket does not hold a block
	KindDamaged   Kind = "damaged"   // the bytes of a block are not those of its name
	KindMalformed Kind = "malformed" // a block breaks a rule of ADR 0064 or ADR 0066
	KindRecord    Kind = "record"    // an inode record breaks a rule of ADR 0065
	KindEntry     Kind = "entry"     // a name does not fit its object
	KindLinks     Kind = "links"     // an object has another number of names than its record says
	KindLoop      Kind = "loop"      // a directory that is not below the root directory

	// No damage, and the check is not complete.
	KindNewer     Kind = "newer"     // of a version that this release does not know
	KindUnchecked Kind = "unchecked" // nothing is known

	// Neither.
	KindTotals Kind = "totals" // the totals for df are wrong
	KindPath   Kind = "path"   // the path of an object of an earlier finding, or that it has none
)

// Finding is one line of the report. A field that its kind does not have is zero (§7).
type Finding struct {
	Kind      Kind
	Epoch     uint64       // of the state that was looked at (§6); 0 for a path
	Inode     inode.Number // 0 for the inode file
	Ref       block.Ref
	Offset    uint64       // of the place, in bytes of the object; 0 for a directory
	Length    uint64       // 0 for a directory
	Directory inode.Number // of an entry
	Name      string       // of an entry, or the path; empty if no name leads to the object
	Reason    string       // of an entry: free, type, parent or twice
	Want, Got uint64       // of links: the count in the record, and the one that was found (§5)
	Totals    [2][2]uint64 // of totals: objects and bytes in the record, and as counted
	Err       error        // for malformed, record, newer and unchecked
}

// Result counts what Check did. A finding is counted before report is called.
type Result struct {
	Epoch     uint64
	Objects   uint64          // inode records in use
	Chunks    uint64          // places where a file names a chunk
	Found     map[Kind]uint64 // without KindPath
	IsCounted bool            // links, loop and totals were judged, and Unreached is known
	Unreached uint64          // objects without a name (#123)

	// HasAllPaths says that each object with a finding of damage has a KindPath. For a KindEntry, that
	// object is the directory that holds the entry.
	HasAllPaths bool
}

// Damaged says whether a finding of the first group was made.
func (r Result) Damaged() bool

// Check checks the state that Open found. It calls report for each finding, never twice at once. A
// nil error says that everything that o asks for was looked at, and not that it is sound: Damaged
// says that. An error of report is returned as it is, and so is ctx.Err(). A panic of report or of
// Progress is passed on. When Check has ended, no goroutine and no request of it runs. A nil report
// is allowed.
//
// Check can be called again after it has returned, and checks the same state then. Two calls at once
// for one Filesystem are not allowed.
func (f *Filesystem) Check(ctx context.Context, o CheckOptions, report func(Finding) error) (Result, error)

var (
	// ErrMemory is for a Memory that is too small or too large, for a MaxNames above Memory/16, and for a
	// MaxTable above Memory/2. No request was made.
	ErrMemory = errors.New("a check needs from 512 MiB to 64 GiB of memory")
	// ErrIncomplete is returned if the run got to its end and a part was not checked.
	ErrIncomplete = errors.New("a part of the filesystem could not be checked; the report says which")
	// ErrNoAnswer is beside the last error of the store.
	ErrNoAnswer = errors.New("the store failed for too many blocks in a row, so the check stopped")
	// ErrReplaced: fsinfo is of an older state than at the start.
	ErrReplaced = errors.New("fsinfo is older than when the check began, so somebody has replaced it")
)
```

**A new error of `internal/volume`**, so that a lost object can be told from a bucket without a filesystem. No text of ADR 0067 §7 changes with it:

```go
// ErrLost says that the bucket holds data of a filesystem, and that strata-config or fsinfo is gone.
ErrLost = errors.New("an object that every filesystem needs is gone")
```

| Refusal of ADR 0067 §7 | Matches `ErrLost` |
|---|---|
| Data without `strata-config`, and `fsinfo` is there | yes |
| Data without `strata-config`, and the object that the listing gave has the key of a block | yes |
| `strata-config` and a block, and the object that the listing gave has the key of a chunk | yes. An interrupted creation never stores one |
| The same, and it has the key of another block | no. It can be an interrupted creation, so the status is 1 |
| The object that the listing gave has no key of a block | no. Another program can have an object such as `b/photo.jpg` |

- **The key of a block** is `b/` or `m/`, and then exactly 64 hexadecimal digits in lower case. That of a chunk has `b/`.
- **Only `Open` gives the match.** The refusal of a creation (ADR 0067 §6) has the same text, and matches nothing.
- No request is added. The listing asks for one key, and that key decides.

### 4. What is damage

`IsDamage` is true for an error that matches one of these, and false for every other one:

- `volume.ErrLost`, `seal.ErrConfigDamaged`, `seal.ErrCorrupt`, `seal.ErrOtherConfig`, `fsinfo.ErrDamaged`
- `block.ErrMissing`, `block.ErrDamaged`, `tree.ErrMalformed`, `dir.ErrMalformed`, `inode.ErrDamaged`

**What is newer is no damage** (ADR 0067 §3): `seal.ErrNewer`, a `*seal.UnknownFormatError`, and a level above the known one. A block version
that is not known gives a `*seal.BlockVersionError`, which matches `seal.ErrNewer` (ADR 0073 §5). A known block version that the filesystem
cannot hold is damage, such as a regular block in an encrypted filesystem. Format 2, a wrong key and a missing key are none either.

**The rules S4 and S1 at the start:**

- `Open` calls `volume.Open` with `ReadOnly`, and then `volume.RootDirectory`. So it refuses what a read-only mount refuses, by the same code.
- **An error of `RootDirectory` does not name the store.** So `Open` puts the name and `: ` before it, as a mount does: `B: the root directory cannot
  be read: …` (ADR 0067 §7). The name is that of §3. An error of `volume.Open` has it already.
- **If the error is damage, it does all of it once more**, and the second result counts. A creation that runs at that moment, or one wrong answer of
  the store, is so never called damage.
- **`Open` reads `strata-config` twice**: once for the `Description`, and once in `volume.Open`. If only the first read fails, and `volume.Open` succeeds,
  `Open` succeeds with a whole `Description`. That hides nothing, since the second read has judged the object.
- **`IsVerified` of a plain filesystem** is true whenever its digest fits, also if a key was given. The key says nothing about the digest. The error that
  refuses the key follows. For an encrypted one without its key, or with another one, `IsVerified` is false, and `Config` is there.
- **A retained root with a newer record** is refused at a level that strata knows, by a mount and by `Open`. The error is no damage, so `IsDamage` is
  false. At a level above, that root is skipped, and only the level gives a finding (§5).
- `volume.Open` logs a level or a reservation as a warning. Lines of `internal/volume` at Error are dropped, since they speak of a mount, and the
  same fault comes back as an error.

### 5. How a check runs

**It checks one state**, the active one of the `fsinfo` that `Open` read, with the epoch E. So it ends, also if a mount writes all the time. What is
stored later is not checked. Neither are the retained roots and the snapshots.

**The steps:**

| Step | What it does |
|---|---|
| `StepRecords` | Walks the inode file, and judges each record, record 0 too. Keeps the type, the links and the parents |
| `StepNames` | Walks the inode file again, and each directory. Judges each entry, and counts names. Then compares the counts, finds loops, and compares the two totals |
| `StepFiles` | Walks the inode file again, and the tree of each file and symlink. Collects the names of the chunks |
| `StepList` | Compares the names that are collected with a listing of `b/` |
| `StepLook` | Walks the files once more, and fetches each chunk that no listing had. It runs only if there is such a chunk |
| `StepPaths` | Finds the paths for the report. It runs only if there is damage in an object |

**The files are walked once, and the listing is repeated.** `StepFiles` collects names until the memory for them is full (§8). It then waits while one
pass of `StepList` compares them, forgets them, and goes on where it was. So a very large filesystem needs more passes of the listing, and not more
walks of its files. A listing is the cheaper of the two: one page has 1,000 names, and the node of a small file has a few.

- **Equal names are kept once.** When the memory is full, the names are sorted, and equal ones are removed. If more than three quarters is still in
  use, the pass begins. If not, the walk goes on.
- **There are at most `MaxLists` passes.** After the last one no more names are collected, and the walk goes on for the metadata. That is one
  `unchecked`, with the text `the filesystem names more chunks than this check can compare; with more memory it can compare more`.
- **A name that no listing had is a suspect.** The first 8 bytes of up to `Memory`/512 suspects are kept. `StepLook` fetches each chunk whose name
  begins with one of them. If there are more, that is one `unchecked`, with the text
  `more chunks seem to be missing than this check can look at; run it again after a repair, or with more memory`.
- **With `Contents`** each chunk is fetched in `StepFiles`, and nothing is listed. `StepList` and `StepLook` do not run.
- **Without it, the bytes of a chunk are not looked at**, unless it is a suspect. A damaged chunk is then not found, and the report says
  `contents=no`. All metadata is fetched in both cases.
- **Each block of metadata is judged** by the code that a mount uses: `Walk` of `internal/tree` and of `internal/dir`, and `Codec.Judge`.
- **A fetched chunk whose length is not its span** is `malformed`, with `tree.RuleLeaf`. So is a block of the inode file. A chunk that was found sound
  is not fetched again at another place, but its length is compared with the span there. Its name alone is not enough (ADR 0064 §11). The same holds for a
  chunk that is found sound only when it is settled (§6).
- **Progress of `StepFiles` and `StepLook`** counts the bytes in use. The total is that of the record of the inode file, which is also what `info` shows as
  `used-bytes`. So it has inline files and directories too, and no holes (ADR 0065 §3). In a sound filesystem the last `Done` is the `Total`. Whoever
  shows the progress needs that: a pass that is done says so.

**The inode file is judged by byte offsets**, since a mount finds a record at 256 times its number. A tree can be sound by ADR 0064 and still have a hole
whose span is no multiple of 65,536. Every leaf behind it then begins in the middle of a block of records.

- **A leaf or a hole of the inode file whose offset or span is no multiple of 65,536 is `malformed`**, with a `*tree.MalformedError` for `tree.RuleSpan`.
  It is not fetched, and its records are not read. The finding has the offset, the length and the `Ref` of the item. A hole has a zero `Ref`.
- **What is lost is rounded outward** to whole blocks of 256 records, so that no entry that leads there is judged. This holds for every part of the inode
  file that was not read.
- Each such item gives its line, so the report says what was not checked. The run is incomplete, and nothing is counted.
- strata never writes such a tree. In a plain filesystem, whoever can write the bucket can.

**What makes a run incomplete.** `Check` returns nil only if none of these happened:

- Metadata was not read, or was damaged, malformed or newer, so that what is below it was not seen. This holds in every step, whatever else was
  found. The one exception is `tree.RuleRootUsed`, which hides nothing.
- A record was damaged or newer.
- There is a `newer` or an `unchecked`.

A chunk that is missing, damaged or malformed was looked at. So a run with such a finding can be complete.

**Metadata is read in more than one step.** The run keeps the first 65,536 places of metadata that gave a line, and whether that line was damage. If it
meets one of them again, it gives no second line, with one exception. If the line was `unchecked` or `newer`, and the place is now missing, damaged
or malformed, that gives its line too. A fault at every other place gives its line, in whichever step it shows. So damage that comes or shows during
the run is not hidden.

**The entries** are judged by ADR 0066 §9:

| Fault | `Reason` |
|---|---|
| The record is free, or past the end of the inode file | `free`. It is urgent, since the number can be used again |
| The record has another type | `type` |
| Both are directories, the parent of the record is another one, and this is the first name of the directory | `parent` |
| A further name of a directory, or any name for the root directory | `twice` |

The first row that fits is the reason. One name twice in a directory is `malformed`, with `dir.RuleDuplicate`. An entry whose record is damaged, newer or
not read gives no line of its own.

**`twice` and `parent` tell the operator something different.** With `twice`, another name of the directory is known. `parent` is the one name by which
the directory can still be found. Neither says that the name can go, and §10 says why. Which name gets which word is fixed:

- **A name in the parent of the record is the right one**, and gives no line. If the parent has a second name for the same directory, the later one in the
  order of the listing is `twice`.
- **Every name in another directory is at fault.** If the directory also has its right name, all of these are `twice`. If not, the first one is `parent`,
  and the others are `twice`. The first is the one in the directory with the lowest number, and there by the order of the listing.
- **These names are judged at the end of `StepNames`**, since the workers read the directories in any order. At most 65,536 of them wait. Each later one is
  judged at once: `twice` if a name of the directory was already read, and `parent` if not. So `twice` is never said of an only name.
- **They are reported also if `StepNames` ends early**, by an error of the store, by `fsinfo`, or because the table of §8 is full. Each is damage, whatever
  comes later. They are then judged by the names that were read. Only an end by `ctx` or by `report` drops them.

**A bad entry gives one line and no second one.** So a name counts for its object also if the entry is at fault:

- A name of a file or a symlink counts for `links`, whatever type the entry has.
- An object with any name, right or wrong, is not in `Unreached`.
- An entry of the type directory counts for the `nlink` of the directory that holds it, also if the entry is at fault. That is the count that a mount
  keeps, since it adds and takes 1 with such an entry.

**The counts.** A file or a symlink needs as many names as its `nlink`. A directory needs an `nlink` of 2 and one for each entry of the type directory in
it. The type in the entry decides, and not the type in the record: a file that is named as a directory counts for one, and a directory that is named as a
file for none. `Got` of its `links` has the same unit, so it is 2 and the number of these entries. An object without a name is not `links`, but is counted in
`Unreached`: it costs space, and no user can miss it. The root directory needs no name. A directory with a name in its parent, whose chain of parents does
not lead up to the root directory, is a `loop`. One that has only a name in another directory has the line of that entry, and no `loop`.

**When nothing is counted.** `links`, `loop`, `totals` and `Unreached` are not judged if one of these happened in the first two steps, since each would
be a guess. `IsCounted` is then false.

- A block of the inode file, or a part of a directory, was not read, for whatever reason. An error of the store is such a reason. So is a block that
  was at fault first and is sound when it is settled (§6), because what is below it was not seen.
- A block of the inode file, or a part of a directory, was damaged, malformed or newer. `tree.RuleRootUsed` is the exception here too.
- A record was damaged or newer.

The run judges the counts only after every suspected place of the two steps is settled.

**`totals` is no damage**, because a mount permits nothing and refuses nothing by them (ADR 0065 §3). It does not change the exit status.

**What is newer** gives one line for each place. The snapshot table, if its reference is not zero, and a level above the known one give one line each. The
`Err` of the level is a `*fsinfo.LevelError`. That of the snapshot table has this text, which is pinned:
`the filesystem has snapshots, which this release of strata does not know`.

**A block of records that `StepRecords` could not read, and a later step can**, is judged by that step. Its damaged records then give their lines, and its
objects count in `Objects`.

**What is sound and not reported:** a stored chunk of zeros, and a tree that is not on the grid (ADR 0064 §3). No release writes either. ADR 0064 asked
this ADR how to report them, and the answer is: not in v0.3. The one exception is a leaf or a hole of the inode file that is not on a block, as above.

**Damage in a shared tree is reported for each file**, because an operator repairs files.

### 6. Faults of the store, and changes meanwhile

**One block is fetched at most twice.** `Fetch` remembers no failure (ADR 0063 §2):

| First | Second | Outcome |
|---|---|---|
| sound | none | sound |
| missing, newer, or a fault of strata | none | that |
| damaged, or an error of the store | sound, missing or newer | that |
| damaged | damaged | damaged |
| damaged | an error of the store | `unchecked`, with that error |
| an error of the store | damaged or an error of the store | `unchecked`, with the first error |

A malformed block is not fetched again: its bytes have its name. It is reported at once, since no change of a mount can make it so.

**A store that stops answering (S2).** A row is a sequence of blocks that are `unchecked` for an error of the store. Any answer of the store ends the row,
"not found" too. The row counts over all workers. The run ends with `ErrNoAnswer` at the first of two limits:

| Limit | In the code | Why |
|---|---|---|
| 64 different blocks in the row | `maxFailures` | The normal case. A block that is already in the row does not count again, since the store may be unable to give just this one |
| 2,048 fetches in the row, whatever they fetch | `maxSilent` | A file can name one chunk at any number of places. Without this limit, a store that is gone would not end the run while only such places are left |

- A fetch is one line of the table above, so one place with its second try.
- **Why 2,048.** One node names at most 1,638 chunks, and the nodes of one file are read one after another. So in one file, one object that the store
  cannot give does not end a run in which everything else is answered. Several such files at once can still end it. That is an error and no false verdict.
- The fetches while places are settled have a row of their own, with the same limits. So what was collected is still tried after the store has stopped
  answering.

**A listing that fails** ends the run with its error. Here and with `ErrNoAnswer`, the run first settles what it has collected, as below. So damage that
was found before the failure is still reported, if `fsinfo` can be read.

**A suspected fault is settled before it is reported (S1).** This holds for `missing` and `damaged`. The places are collected, and are settled when there
are 1,024, and at the end of each step:

1. `Refresh` of `internal/volume` reads `fsinfo`.
2. The run looks for its own state in that `fsinfo`. The active or a retained root must have the epoch E and the same `inode.FileRecord`. The epoch
   alone is not enough: after a restore, another state can have the same number.
3. If its state is not there, each place is followed in the newest active state, from its record down to the same offset and level.
4. If its state is there, or if the newest state names the same block at the place, the block is fetched again, by the table above:

| The block now | A chunk | Metadata |
|---|---|---|
| At fault | It is reported, with the epoch of the state that names it | The same |
| Sound | No line. It was looked at | `unchecked`, with the text `this block could not be read at first, and can be read now, so what is below it was not checked; run it again` |
| Not known | `unchecked`, with the error | The same |

5. If the newest state names another block there, or nothing, the place is `unchecked`. The text is
   `the block is gone, and the filesystem has changed here since the check began; run it again`. For a block that was damaged, it begins with
   `the block is damaged` in place of `the block is gone`. If the way to the place cannot be read, the place is `unchecked` with that error.

**The epoch of a line** is E, with one exception. If step 4 fetched the block for the newest state, the line has the epoch of that state, whether it is
`missing`, `damaged`, `malformed` or `unchecked`. The operator looks for the block there. A line of step 5 has E, since only E names the block at that place.

**Why step 5 is not passed over.** v0.3 deletes no block, so a block that is gone there was lost, and another file can still name it. The ADR of the
sweeper can relax this for a chunk.

**If `Refresh` gives `store.ErrNotFound` or an error that is damage, it is called once more**, and the second result counts. So one wrong answer of the
store does not end a run of many hours. If the second call gives no error, the batch is settled with what it read. The errors that count:

| `Refresh` gives | What follows |
|---|---|
| `store.ErrNotFound` | The run ends, always with an error. It is that of the last look below, or `store.ErrNotFound` if the last look finds everything again |
| `volume.ErrOlder` | The run ends with `ErrReplaced` |
| An error that is damage | The run ends with it |
| Every other error: of the store, for a newer `fsinfo`, or for an answer without an ETag | Each place of the batch is `unchecked` with that error, and the run goes on |

- **If the run ends in this way**, the places of the batch give no line. The error says why.
- **Why the retained roots do not suffice.** There are 16. A busy mount stores a point every few seconds, so E leaves `fsinfo` after a minute or two.
- **Why the newest state is safe to follow.** A sweep of v0.4 deletes nothing until 24 hours after its mark (ADR 0061 §7), and a batch is settled in
  much less. v0.3 deletes nothing at all.
- **This replaces the read every W/2** of ADR 0067 §9. A run in which nothing is suspected needs no newer `fsinfo`.

**A bucket that is gone (S3).** Before a run returns, unless `ctx` has ended or `report` has failed, it calls `Refresh`, and asks with `Head` for
`strata-config`. If one of the two objects is gone, it looks a second time. If it is still gone, it lists `b/` and then `m/`, one key each:

| The listing | The error, after the name of the store and `: ` | Matches |
|---|---|---|
| A block is there | `KEY was in the bucket when the check began, and is gone now; restore it from a copy` | `volume.ErrLost` |
| No block, or `store.ErrNotFound` | `the filesystem was in the bucket when the check began, and is gone now` | none |
| Another error | that error | that error |

For another result of this last `Refresh`, the table above holds. An error of its last row is then the error of the run.

- **A block is there** only if the key has the exact form of §3. An object such as `b/photo.jpg` is none.
- **The last look runs also after an error that ended the run.** That error is still the one that is returned, as the next paragraph says.

**Which error is returned.** The first of these that holds: that of `ctx`; that of `report`; the one that ended the run; that of the last look;
`ErrIncomplete`, by the list in §5; nil. There is one exception. If a missing `fsinfo` ended the run, the error of the last look goes first.

**An end by `ctx` or by `report` (S5).** Every worker looks at the context before each block. Suspected places that are not settled give no finding
then. A finding is not reported once `ctx` has ended. The run closes its block layer, which waits for its requests.

### 7. The output

ADR 0046 §5 holds: `key=value` pairs, quoted names, one line of ASCII for each, times in UTC, errors after `strata: ` on stderr, and `BREAKING:` for a
change that a script notices.

**`info`:**

```text
bucket="s3://my-filesystem" format=3 id=9f2c… fsid=8121408871920731341
encryption=none max-chunk=1048576 compression=none verified=digest
level=1 epoch=4182 stored=2026-12-29T09:14:02Z writer="alder/5120"
inodes=11085 used-bytes=48318382080
window=86400 keep=16 retained=2 snapshots=none reservation=none
retained epoch=4181 stored=2026-12-29T09:13:57Z inodes=11085 used-bytes=48318380032
retained epoch=4180 stored=2026-12-29T09:13:52Z unreadable=yes version=1
```

- **The first two lines need no key.** Without the key of an encrypted filesystem, or with a wrong one, they say `verified=no`. Then comes the error,
  with status 1. If `strata-config` cannot be read, there is only the error.
- **`verified=key`** says that the key fits, so nobody without the key has altered `strata-config`. **`verified=digest`** is for a plain filesystem.
  It excludes an accident only: whoever can write the bucket can also compute the digest again.
- **The other lines need `fsinfo`.** They are printed also if the root directory then turns out to be damaged. The error follows, with status 3.
- `encryption` is `none` or `aes-256-gcm`. `snapshots` is `none` or `present`. `reservation` is `none`, or the time since when it is held, as
  `reservation=2026-12-25T10:00:00Z`. Its warning is on stderr.
- **`compression` is the word of `strata-config`**, `none` or `deflate`. v0.3 makes only filesystems with `none`. One that holds compressed blocks has a level
  above 1 (ADR 0073 §19). So `info` gives the warning on the level for it, and `check` a `newer` finding for each compressed block that it reads. Neither has
  a rule of its own for the word. If the root directory itself is in such a block, `Open` fails as a read-only mount does (§4). `info` then prints its
  lines, the error follows, and the status is 1. `check` prints only the error, with status 1.
- **`used-bytes` counts bytes before compression.** How many bytes the bucket holds is not shown: that needs a listing of the whole bucket.
- It makes at most eight requests for a sound filesystem.

**`check`:** one line for each finding, as soon as it is known, and the verdict at the end.

```text
missing epoch=4182 kind=data block=b/9f2c… inode=77 offset=2097152 length=1048576
damaged epoch=4182 kind=indirect block=m/c41a… inode=80 offset=0 length=1717567488
malformed epoch=4182 kind=dirent block=m/77b0… inode=12 error="…"
missing epoch=4182 kind=inode-file block=m/e5d3… first-inode=256 last-inode=511
record epoch=4182 inode=9 error="…"
entry epoch=4182 directory=12 name="a.txt" inode=300 reason=free urgent=yes
links epoch=4182 inode=81 record=2 counted=1
loop epoch=4182 inode=90
newer epoch=4182 kind=data block=b/aa01… inode=82 offset=0 length=4096 error="…"
unchecked epoch=4182 kind=data block=b/bb02… inode=83 offset=0 length=4096 error="…"
totals epoch=4182 inodes=11085 counted-inodes=11084 used-bytes=100 counted-bytes=96
path inode=12 file="/photos"
path inode=77 file="/photos/2025/IMG_0412.jpg"
path inode=90 file=none
result=damaged complete=no epoch=4182 contents=no objects=11085 chunks=29702 missing=2 damaged=1 malformed=1 record=1 entry=1 links=1 loop=1 newer=1 unchecked=1 totals=1 unreached=0 paths=all
```

The example has one line of each kind. No single run gives them all.

- **The pairs of a place** are `kind`, `block`, and then `inode`, `offset` and `length`. A block of the inode file has `first-inode` and `last-inode`
  in place of these three. An `indirect` block of the inode file has them too, since the finding says inode 0. A hole of the inode file that is `malformed`
  (§5) has them, and no `kind` and no `block`, since no block is there. A block of a directory has no `offset` and no
  `length`, because its place is a range of hashes. If what is wrong is in the record itself, as with `tree.RuleRootUsed` and an inline directory, the
  line has `inode` and no `kind` and no `block`. A finding without a place, as that on the snapshot table, has only its `epoch` and its `error`.
- **`urgent=yes`** is only on an entry with the reason `free`.
- **Paths come last.** A finding has an inode number, since the names are not known yet when it is made. `path` lines follow for the first 10,000
  inodes that had a line of damage. `file=none` says that no name leads to the inode. Then every directory was read. A path in quotes always begins
  with `/`. That of the root directory is `/`. A `path` has no epoch: it is from the state of the last line, and `Epoch` of the finding is 0.
- **For an entry, the path is that of its directory**, so the path, a `/` and the name of the entry are the place that the operator needs. The inode that
  the entry names gets a path only if another line of damage is about it. Two entries can name one inode, and one path could then show only one of them. A
  free inode number is no object, and gets none.
- **Record 0 and the inode file get no path**, because no name can lead to them. They do not make `paths=some`.
- **Only a name that a mount follows leads to an inode.** Its entry has the type of the record. For a directory it is also in the parent of the record. For
  every other name a mount gives an I/O error (ADR 0066 §9). If an object has several names, one that leads to it is given if the run knows one.
- **If the record cannot be read**, its type and its parent are not known, so each of its names counts. A mount cannot read the object by any of them, but
  the operator learns which one it is.
- **A directory in a loop, and everything below it, has `file=none`.** Its chain of parents comes back to a directory that is already on it, so no name
  leads there from the root directory. The limit on the length of a path does not apply to it.
- **`paths=all`** on the last line says that each such inode has its `path` line. **`paths=some`** says that there were more than 10,000, that a path has
  more than 65,536 bytes, or that a directory or the memory did not permit all. An inode without a line is then not one without a name. There are two more
  reasons:
  - The damage showed only while the paths were read.
  - The run keeps one name of each inode. If a directory above that name has no name itself, another name can still lead to the inode, and the run cannot
    tell. Then it gives no line rather than a false `file=none`.
- **`complete=yes`** says that `Check` returned no error, so everything was looked at. It does not say that all is sound: `result=` does.
- **`unreached=unknown`** says that the names were not counted (§5). A number above 0 gives one Warn on stderr:
  `objects without a name use space in this filesystem`, with `count`.
- **`result=intact` does not exclude a deliberate change** in a plain filesystem. Whoever can write the bucket can make a filesystem that is sound and
  has other files. In an encrypted one, that needs the key, but an old state can be put back (ADR 0062).
- **Progress** is one record on stderr, at most each 10 s: `check is running`, with `step`, `pass`, `done` and `of`. `of` can be an estimate.
- `check` handles no signal, as `verify` did. Ctrl-C ends it at once, and there is nothing to clean up.
- **Without a sound start**, `check` prints no line but the error, also without the key of an encrypted filesystem.

**The exit status:**

| Status | Meaning | `result=` |
|---|---|---|
| 0 | `Check` returned nil, and there is no damage | `intact` |
| 1 | Everything else that is not 2 or 3 | `unknown` |
| 2 | The command line is wrong | none |
| 3 | There is a finding that is damage, or `IsDamage` of the error is true | `damaged` |

`info` has the same statuses. A level that is not known gives a warning and status 0 there, since `info` says nothing of the files. In `check` it is a
`newer` finding, so the status is 1.

### 8. Memory, requests and time

**One number, `Memory`, bounds what a check holds.** It is 1 GiB by default, and `--memory` sets it, from 512 MiB to 64 GiB. The upper limit catches a
number that was meant as bytes. 64 GiB hold 2^32 names, which is 4 PiB in chunks of 1 MiB. The two exceptions are named below: the listing of a local
bucket, and a chunk above 32 MiB. The shares:

| What | When | Share | With 1 GiB |
|---|---|---|---|
| The first 8 bytes of the names of chunks, and one bit for each | `StepFiles`, `StepList` | 1/2 | 2^26 names, so 64 TiB in chunks of 1 MiB |
| What is known of objects | `StepRecords`, `StepNames`, and again in `StepPaths` | 1/2 | 10^8 objects and about 10^7 directories |
| Suspects | from `StepList` to `StepLook` | 1/64 | 2^21 names |
| Trees of files that were sound, so that a copy is not walked again | `StepFiles` | 1/16 | about 5 × 10^5 trees |
| With `Contents`, names and lengths of chunks that were sound | `StepFiles`, in place of the first row | 1/8 | about 10^6 chunks |
| Blocks that are fetched, by `FetchBytes` of the block layer | in every step but `StepList` | up to 1/4 | 256 MiB. Metadata needs about 2 MiB |
| Pages of a listing | `StepList`, in place of the row above, since no block is fetched then | up to 1/4 | 32 pages of 6,000 keys |

- **The first two rows are never held at the same time.** The memory of a step is let go before the next one takes its own.
- **The room for names of chunks can be smaller than its share.** It is made once, before `StepFiles`, for the most chunks that the records can name. That
  is 1 for a file without nodes, and `Size` / 4,096 + 1 for every other file, and never more than `MaxNames`. If a block of records was not read, it is
  `MaxNames`. So a small filesystem does not need 512 MiB. The `Size` counts and never the `Used`: the spans of a tree must sum to its `Size`, but a wrong
  `Used` hides nothing (§5). With `Used`, one wrong number would cost passes, and names would stay uncompared.
- **Where `int` has 32 bits, the default of `MaxNames` is at most 2^26**, which is `math.MaxInt`/32 + 1. `Memory`/16 can be more than an `int` holds there,
  and more than one slice can have. So more than 1 GiB of memory adds no room for names there. Where `int` has 64 bits, no `Memory` reaches the limit.
- **What is known of objects** takes about 1 byte for each record of a block that is not a hole, 24 bytes for each directory, and 16 bytes for each
  object with more than 30 names, or with more names than its record says. If a block of 256 records has an object with 2 to 30 names, it takes 256 bytes
  more, so 1 byte more for each record. All of these count against the share, so a hostile bucket cannot pass it with directories.
- **The names that wait for `twice` or `parent`** (§5) are not in the share. They take at most about 25 MB, which is in the part that is not planned for.
- **In `StepPaths` the names of the directories above a finding** count against the same share. Directories can be nested without a limit, so these
  names can be many. A path is built only for its line, and is let go after it.
- **How `StepPaths` finds a loop.** Before it builds a path, it gives each directory of its table one of three marks: its chain of parents leads to the
  root directory, comes back to itself, or ends elsewhere. It follows a chain upward and marks each directory as being on it. It stops at the root
  directory, at a directory that has its result, at one that is on this chain, which is a loop, or at a parent that is no directory. Then it follows
  the same chain once more and writes the result. So each directory is on one such chain only, however deep the directories are, and no list of a
  chain is kept. The marks need three bits for each directory, and count against the same share.
- **`--contents` with chunks of 32 MiB** fetches 3 of them at once (ADR 0067 §6). With `--memory 512` it fetches one at a time.
  An encrypted filesystem can say that its chunks are larger still, but no command of strata makes one. Such a chunk is fetched alone, and can take
  more than `Memory`.
- **Tables grow in pieces**, and not by a copy into a larger one. A copy would need twice the memory for a moment.

**The garbage collector.** By default Go lets the heap grow to about twice of what is held. So `strata admin check` calls `debug.SetMemoryLimit` with
`--memory`. The collector then works more often, before the limit is reached. The limit is soft: Go passes it rather than fail. At least an eighth of
`Memory` is not planned for in any step, for garbage and for listings. If the operator has set `GOMEMLIMIT`, that value stays. `internal/inspect` sets
no limit itself, because it is a library. The command sets the limit once the flags are judged, and gives the old one back when it returns.

**On a machine with 4 GiB** beside a live mount, the default leaves about 3 GiB for the mount and the system. A smaller machine can use
`--memory 512`.

**When a bound is met:**

| Bound | What follows |
|---|---|
| The names of chunks | One pass of `StepList`, and the walk goes on |
| `MaxLists` passes | One `unchecked` (§5) |
| Suspects | One `unchecked` (§5) |
| What is known of objects | From then on no entry is judged, and nothing is counted. A line that an entry already has stays, and the names that wait are still reported (§5). The directories are still read and judged. One `unchecked`, with the text `the filesystem has more objects than this check can hold, so their names were not judged; with more memory it can judge them`. In `StepPaths` there are no paths, and `paths=some` |
| The names of the directories above a finding | No more names are kept. An inode whose path needs one that is not kept has no `path` line, and `paths=some` |
| A path of 65,536 bytes, before it is quoted | An inode with a longer one has no `path` line, and `paths=some`. In or below a loop there is no path, so the line is `file=none` (§7) |
| Sound trees or chunks | One of them is forgotten, and is read again if it comes again |

**A listing:**

- **The first look asks for 10,000 keys under `b/`**, whatever `Memory` is. Only this one page is held then, and it takes at most about 12 MB. If it gets
  fewer keys, that is the whole listing. `Done` then goes to 256 at once.
- If not, it lists 256 parts, by the first two digits of the name, with up to `Workers` parts at once. Each part is read page by page. So chunks that no
  file names cost requests, and no memory.
- **A page of a part has 1,000 to 10,000 keys**, always a multiple of 1,000. It is the largest one for which `Workers` pages fit into a quarter of
  `Memory`, at 1,200 bytes for each key. With 32 workers that is 3,000 keys with 512 MiB, 6,000 with 1 GiB, and 10,000 from about 1.5 GiB on. A key has at
  most 1,024 bytes, and somebody who can write the bucket can store many such keys. With 10,000 keys in each page, 32 pages of them would take about 330 MB.
- **The size of these pages hardly changes the number of requests.** One request of the store gives at most 1,000 keys, so a page of 3,000 takes three. If
  the last page of a part is exactly full, one request more finds the end.
- **Only a key that is exactly that of a chunk counts** (§3). An object such as `b/<64 digits>.bad` does not stand for a chunk that is gone.
- An object that no file names is passed over.
- **A local bucket is listed in one call without a limit, by one reader.** Each call of `store.Local` reads the whole directory, whatever it is asked
  for. So 32 parts at once would hold it 32 times. The one call holds about 300 bytes for each object in the bucket. `Memory` does not count
  them: 10^6 objects take about 300 MB. A local bucket is for trials and tests, so I accept that.

**Eight bytes of a name.** A chunk that is gone is hidden if another chunk, collected or listed, begins with the same eight bytes. With 10^9 chunks
the chance of that is about 1 in 10^10 for each chunk that is gone. With 10^7 chunks it is 1 in 10^12. I accept that chance, and
the verdict does not mention it (Assumption 12). It never gives a false finding, since each suspect is fetched. Someone who can write a plain
filesystem can make two such chunks on purpose. `--contents` does not depend on it.

**Requests and time of a check without a finding.** The number of requests is calculated. The time comes from two rates:

- **Measured, on one store:** 4,700 `GET` of 64 KiB in a second with 32 at once, and 745 MiB in a second for `GET` of 1 MiB.
- **Not measured:** a page of a listing takes 50 to 100 ms (`docs/DESIGN.md` §15). With 32 at once that is 320 to 640 pages in a second.

| Filesystem | Chunk | Passes | `GET` | `LIST` | Time |
|---|---|---|---|---|---|
| 1 PiB in a few hundred huge files | 1 MiB | 17 | 6.6 × 10^5 | 1.8 × 10^7 | 8 to 16 hours |
| The same | 16 MiB | 2 | 4 × 10^4 | 1.3 × 10^5 | 4 to 7 minutes |
| The same, encrypted | 32 MiB | 1 | 2 × 10^4 | 3.4 × 10^4 | 1 to 2 minutes |
| 1 PiB in 10^8 files of about 10 MiB | 1 MiB | 17 | 1.0 × 10^8 | 1.9 × 10^7 | 14 to 22 hours |
| The same, with `--memory 16384` | 1 MiB | 2 | 1.0 × 10^8 | 2.2 × 10^6 | 7 to 8 hours |
| The same, with the default memory | 16 MiB | 2 | 2.2 × 10^6 | 2 × 10^5 | 13 to 18 minutes |
| 10 TiB in 10^6 files of about 10 MiB | 1 MiB | 1 | 1.0 × 10^6 | 1.1 × 10^4 | about 4 minutes |
| The same | 16 MiB | 1 | 2 × 10^4 | 1.1 × 10^3 | under a minute |

- **What the table assumes.** The 10^8 files are in 10^6 directories, and the 10^6 files in 10^4, with one block each. 10^7 directories take 35
  minutes more. Only files above one chunk have a node, so with 16 MiB chunks these files have none. If the bucket holds as many chunks that no file
  names, the listing takes twice the time. v0.3 deletes no block, so an old filesystem can have many.
- **The largest chunk** is 16 MiB in a plain filesystem (ADR 0064 §9), and 32 MiB in an encrypted one that `strata admin create` makes (ADR 0067 §6).
  Files of about 10 MiB cost the same with both.
- **The first two rows lie just above a bound.** 1 PiB is exactly 16 or 1 times what the memory holds. The last chunk of each file is a short one, so
  there are a few names more, and one more pass.
- **The nodes of one file are read one after another.** The rate for `GET` needs 32 files with nodes at once. One single file of 1 PiB takes about 75
  minutes for its nodes, and not 2.
- **Suspects cost one more walk of the files**, so up to 10^8 `GET` and 6 hours. Paths cost one walk of all directories, and a second read of those
  above a finding.
- **`--contents`** fetches each chunk, in place of the listing. At the measured rate, 10 TiB take about 4 hours, and 1 PiB about 17 days.

**A hostile bucket** can name one block any number of times. The memory stays bounded, and the time does not (ADR 0064 §11). An operator can stop the
run.

### 9. State machines and policies

- **How the workers of a check stop is exempt from the state rule, as E32.** `crew`, in `internal/inspect/crew.go`, notes that no more work is to be
  taken, the first error, and a panic. The reasons are those of E17: each is only ever set, and a later one is legal and does not replace the first.
  One mutex guards them, and they end with the call.
- **The steps of a check are exempt from the state rule, as E33.** That is their order in `(*Filesystem).Check`, in `internal/inspect/check.go`. Each
  step has one caller, and the order is the order of the statements. `StepFiles` calls `StepList` as a function and goes on after it, so no step
  depends on a stored state. `Step` is a word for the progress line, and no code decides by it.
- **E33 also covers two marks of a run**: that it is incomplete, and that nothing can be counted. Each is only ever set, and nothing clears it.
- **What was found of a record** is a value that is computed once, and no state.
- **Nothing here is a policy.** What is damage turns on what the bucket holds, and not on who asks. The key gate stays `policy.OpenFilesystem`.
- **E9** covers the probes of `test-store`. **E8** and **E19** keep their code.

### 10. What the operator does next

The README of the cutover has one procedure for each finding. These facts bind it:

- **`missing` or `damaged`, `kind=data`:** a mount that still runs can have the good bytes in its cache. So copy the file out first. Then write
  the copy back through a new mount. A mount skips an upload only for a block that it has itself stored or fetched (ADR 0063 §8), so a new one stores
  the chunk again. Run `check` once more after that.
- **The same for metadata:** everything below the place cannot be read. v0.3 has no command that repairs it.
- **`entry` with `urgent=yes`:** create nothing in this filesystem before the name is gone.
- **`entry` with `reason=twice` or `reason=parent`:** do not remove such a name through a mount. If it is in the parent of the directory, `rmdir` of an
  empty directory frees the directory itself. The other name then leads to a free record, which is an `entry` with `urgent=yes` (ADR 0066 §9). If the name
  is elsewhere, the mount refuses it with an I/O error. v0.3 has no command that takes only a name away. If the directory has its right name, its content
  can be copied out by that name.
- **`newer`, `unchecked`, or `result=unknown`:** nothing is known to be damaged. But a block that is `unchecked` because it is gone can be lost. So
  run `check` again, at a time without changes.
- **The memory and the time:** the table of §8, `--memory` from 512 to 65536, and that a filesystem above 64 TiB in chunks of 1 MiB is listed more than
  once.
- **`verified=digest` and `result=intact`** do not exclude a deliberate change in a plain filesystem (§7).
- **Objects under `strata-check/`** are left by an interrupted `test-store`. All of them can be deleted, and must be before `create`.

### 11. Tests

`internal/inspect` is tested over a bucket in memory with faults, on filesystems that `internal/bucketfs` and `internal/volume` make:

1. **A sound filesystem** gives no finding and nil, plain and encrypted, with and without `Contents`. It has inline
   files, files with nodes, holes, symlinks, large directories, a file with stored zeros, and no files at all. A second `Check` of the same `Filesystem`
   gives the same, also after the state has moved on.
2. **Each kind of finding**, with exactly its fields, for each kind of block. All other findings of the same bucket come too. With `Contents`, one
   chunk at two places with different spans gives `malformed` at the wrong one, whichever is read first. A file whose record says a `Used` that is far too
   small, with more than 128 different chunks and the last of them missing, gives the `malformed` of the record and that `missing`, and nil.
3. **Every rule of §5**: each `Reason`, `links` of a file and of a directory, `loop`, `Unreached`, `totals`, and record 0. Each name of a directory gets the
   right one of `twice` and `parent`, in each order of the directories. A bad entry gives no `links` beside it. If `StepNames` ends early, a directory name
   outside its parent still has its line. With a lost block of the inode file, no `links`, no `loop` and no `entry` for its records, and `IsCounted` is
   false. An inode file with a hole of 65,792 bytes, and directories that fit what the check would read by blocks, gives `malformed` for the hole and for each
   leaf behind it, and `ErrIncomplete`.
4. **What is newer:** a record, a node, a leaf, a block version, a level and the snapshot table. Each gives `newer` and never damage. A newer retained root
   at level 2 gives nothing beside the one `newer` of the level. At level 1, `Open` refuses it as a mount does, and `IsDamage` is false. The error of
   `Check` is `ErrIncomplete`. A block version is newer only if the rest of the body is not sound as a version that the filesystem can hold. If only the
   first byte of a sound body is changed, the finding is `damaged` (ADR 0073 §5). So it is for a regular block in an encrypted filesystem, and for an
   encrypted block in a plain one.
5. **S1, beside a mount:** a `bucketfs` mount writes and removes while checks run one after another. Each gives nil and no finding.
6. **S1, a block that is gone:** between two steps the state moves on by more than 16 points. Each row of the table in §6, step 4, and step 5, for a
   chunk and for metadata. One case is a chunk that a copy of the file still names. With E still retained, a block at fault is reported. A state with
   the epoch E and another root does not count as retained.
7. **S2:** each row of the table of fetches, and each row of the table on `Refresh`, for a batch and for the last look. An error at each read of
   `Open`, and at each later one. If the first read of `strata-config` alone fails, `Open` gives nil and a whole `Description` (§4). One fault that ends
   changes nothing, and neither does one single "not found" of `fsinfo` at a batch. After 64 failures of different blocks in a row the run ends, and with a
   success between them it does not. One object that always fails, at 1,500 places of one file, does not end it. If the store answers nothing any more, and
   more than 2,048 places are left that all name one block, the run ends too. Damage before such an end is in `Result`. A leaf of a directory that gives only
   errors of the store has one of the two names of a file, or the name of a directory. Then there is no `links` and no `loop`, `IsCounted` is false,
   and `Damaged` too. The same results if that leaf is gone when `StepNames` reads it, and sound again when its place is settled: one `unchecked`, with
   the text of §6 for a sound block, and no `missing`. An inode-file block that gives only errors in `StepRecords`, and is gone from `StepNames` on,
   gives `unchecked` and `missing`.
8. **S3:** the bucket, `fsinfo` or `strata-config` goes away in each step. No run gives nil.
9. **S4:** for each bucket that `volume.Open` with `ReadOnly` refuses, `Open` gives an error with the same text. If `RootDirectory` refuses, the text is
   the name of the store, `: `, and the text of `RootDirectory`. The same with a `store.ReadOnly` as `Bucket`, and the name is then that of the store in
   it. `IsDamage` agrees with a list of all errors, and each bucket that a mount accepts is accepted.
10. **S5:** `ctx` ends, or `report` fails, in each step, also while a request hangs. The call returns, the error is the right one, no `unchecked` comes
    from it, and no goroutine is left. If `report` or `Progress` panics, the panic comes out of `Check`, and no goroutine is left.
11. **The bounds:** with `MaxNames` 1, 2 and 7, the findings are those of a large bound, also for a file with many equal chunks. `MaxLists` is then above
    the number of places that name a chunk, since with `MaxNames` 1 each place costs a pass. With `MaxLists` 2 and more names, and with `MaxTable` 1,
    there is the one `unchecked` and `ErrIncomplete`. `Memory` below 512 MiB or above 64 GiB, a `MaxNames` above `Memory`/16, and a `MaxTable`
    above `Memory`/2 give `ErrMemory` and make no request.
12. **Requests:** without a finding, no chunk is fetched without `Contents`, and none is listed with it. No node of a file is fetched twice, however
    many passes `StepList` has, and no block of metadata twice for one object in one step. `Open` makes at most eight requests.
13. **Nothing is written:** a `Bucket` that has only the methods of the interface is enough, and the objects are the same before and after.
14. **A run is complete only if all was seen:** for each kind of metadata, a block that is missing, damaged or malformed gives its line and
    `ErrIncomplete`, also if there was other damage before. A block that is missing or damaged only from a later step on gives the same. A malformed one
    has the bytes of its name, so it is malformed from the first step that reads it. A missing chunk alone gives nil and `Damaged`.
15. **A key that is not that of a chunk** does not hide a chunk that is gone: a longer key, a shorter one, and one with an upper-case digit.
16. **Progress:** each pass begins with `Done` 0, and `Pass` counts from 1. In a filesystem of one large file, `Done` of `StepFiles` moves between its
    first and its last value, with and without `Contents`. The file has at least two nodes that name chunks. The `Total` is `Info.Active.Bytes`, and so is
    the last `Done`.
17. **Paths:** for a file, a file in a directory below others, an object without a name, and with 10,001 inodes. A path of 65,536 bytes is given, and a
    longer one is not. The `Epoch` of each is 0. A bad entry gives the path of its directory, which for the root directory is `/`, and record 0 gives none. A
    damaged directory whose only name is outside its parent has an empty path. So has a damaged file in it, and a damaged file whose only name has the type
    of a symlink. If that file has a right name too, its path is by that one. A damaged record still gets the path of its name. Two directories that are each the parent of the
    other, and a damaged file in a directory below them, each have a `path` finding with an empty name, and `HasAllPaths` is true. If that file has a
    second name that leads to the root directory, its path is by that name. `HasAllPaths` is right in each case.

`cmd/strata` tests each row of §1, each line of §7, each status, and that a refused command line opens nothing. Test 47 of ADR 0067 §13 belongs to the
cutover.

**A `--bucket` that leads to two directories** (§1): the mount, `info`, `check` and `test-store` each refuse it, without `--key-file`, with status 2 and the
exact text, and nothing is made or changed. The cases are those of `create`: both directories exist, only one of them, and none. A path such as `real/../b`,
in which `real` is a directory, is accepted by each. `test-store` gives the refusal of a flag for the store first.

### 12. What changes in other documents

- **ADR 0046 is superseded.** Its §1 to §5 hold until part K9 for the commands that read format 2. Its rules R1 to R5 live on as S1 and in §4 to §6.
- **ADR 0067 §9**, on `verify`: §6 here. **Its §6 and §7:** each text that says `strata create` says `strata admin create` from part K8 on, with the
  same options after it. Text 16 of its §6 then says `see "strata admin test-store" and --allow-unconditional-root` at its end. The code of that text
  is in `internal/volume/create.go`. `ErrLost` is new in §7.
- **ADR 0036 §2** ends with `--check`. **ADR 0063 §13** asked about short probes: there are none.
- **ADR 0064**, its duty for this ADR: §5.
- **`docs/adr/exemptions.md`** has E32 and E33. `docs/vocabulary.md` gains no entry, because there is no machine and no policy.
- **`README.md`, `CHANGES` and `docs/DESIGN.md`** follow the code, with K8 and K9.

### 13. The parts

| Part | What | Waits for |
|---|---|---|
| K5 | `internal/inspect`, and `ErrLost` in `internal/volume`. No command reaches it | this ADR, and part C2a of ADR 0073 §18, which brings the block version and `seal.BlockVersionError` |
| K8 | `strata admin` with `info`, `check` and `test-store` on the code of format 2, the old forms, and the texts of `internal/volume`. `create` stays hidden, and no longer makes a filesystem with `deflate` (ADR 0067 §6, ADR 0073 §19) | K2, and K5, which changes the same files of `internal/volume` |
| K9 | The cutover: `info` and `check` on `internal/inspect`, `create` in the list, `--key-file`, `--memory` with `debug.SetMemoryLimit`, the end of `--all`, and the flags that leave the mount | K5, K8 |

- **No release is cut from `main` between K8 and K9.** In that time `strata snapshots` is gone, and `strata admin info` does not list the older roots
  yet. The README's procedure for a damaged root pointer needs that list. Until K9, whoever needs it uses v0.2.3.

- **Why the end of compression belongs to K8**, and is no part of its own. K8 changes the same functions of `cmd/strata/create.go`, and `create.go` and
  `judge.go` of `internal/volume`. A second part would have to wait for K8 or hold it up. No command line reaches `create` before K9, so nothing is urgent.
- **Until K9, no text names `create`**: `strata create` and `strata admin create` give the texts for an unknown command, the lists of commands leave it
  out, and `strata --bucket B create` gives the text for a stray argument of ADR 0049. `info` and `check` keep the lines and flags of ADR 0046 until then.
- **The two lists of K8** are `"strata admin" needs a command: info, check or test-store` and
  `unknown command "admin x": the commands are info, check and test-store`.
- **A bucket of format 3** is unknown to `info` and `check` until K9. They look only for the objects of format 2, so they say
  `blobfs: the bucket holds no filesystem`, with status 1 and never 3. No command line makes such a bucket before K9.
- **The progress record** of `check` is `check is running` from K8 on, with the fields of ADR 0046.
- **The `CHANGES` line of K8**, pinned:

> BREAKING: strata only mounts, and every other command is under "strata admin": "strata info" is now "strata admin info", "strata verify" is "strata admin check", --check is "strata admin test-store", which no longer creates a local directory, and "strata snapshots" is gone.

**The help texts of K8**, pinned. Before the list of flags, each command has an empty line and the three lines of ADR 0049 §5 that say how to write a flag.

`strata --help` keeps its first paragraph and its first three examples. Its usage, its commands and its last example are:

```text
Usage:
  strata --bucket BUCKET [flags]
  strata --version
  strata admin COMMAND --bucket BUCKET [flags]

strata only mounts. All other commands are under "strata admin":
  info         show the filesystem in a bucket
  check        check the files in a bucket for lost or damaged chunks
  test-store   test whether a store supports what strata needs
Run "strata admin COMMAND --help" for a command's flags.
```

```text
  # Test whether a store supports what strata needs, without mounting.
  strata admin test-store --bucket s3://my-filesystem --endpoint https://objectscale.example.net --path-style
```

`strata admin --help` is the whole of:

```text
strata admin - describe and check a filesystem, and test a store

Usage:
  strata admin COMMAND --bucket BUCKET [flags]

Commands:
  info         show the filesystem in a bucket
  check        check the files in a bucket for lost or damaged chunks
  test-store   test whether a store supports what strata needs

info and check read the bucket and write nothing. test-store writes probe
objects under strata-check/, and deletes them at the end.
Run "strata admin COMMAND --help" for a command's flags.
```

`strata admin info --help` and `strata admin check --help` are those of `info` and `verify` in ADR 0046 §1, with the new names. The first line of each is
`strata admin info - show the filesystem in a bucket` and `strata admin check - check the files in a bucket for lost or damaged chunks`.
`strata admin test-store --help` begins with:

```text
strata admin test-store - test whether a store supports what strata needs

It writes probe objects under strata-check/ in the bucket, and deletes them at
the end. If a run is interrupted, they stay. Delete everything under
strata-check/ before you create a filesystem in the bucket.

Usage:
  strata admin test-store --bucket BUCKET [flags]

Exit status:
  0  strata works with this store; read the report for caveats
  1  a required check failed, or the bucket could not be opened
  2  the command line is wrong
```

Its `--allow-unconditional-root` has the description `test the store for a mount with the same flag: a store that answers a conditional write with HTTP 501
then passes, with a caveat`, on one line.

**The help texts of K9**, pinned. What is not named here stays as in K8.

`strata --help` begins with this. The line `Run "strata admin COMMAND --help" for a command's flags.` follows it:

```text
strata - an S3-backed filesystem served over loopback NFSv3

The whole filesystem lives in one bucket. File contents are stored in blocks
named by a hash of their bytes, so identical data is stored once and a modified
block lands at a new key instead of overwriting the old one. Exactly one object
is ever changed: fsinfo, swapped with a conditional write, which advances the
filesystem atomically from one consistent state to the next.

Usage:
  strata --bucket BUCKET [flags]
  strata --version
  strata admin COMMAND --bucket BUCKET [flags]

strata only mounts. All other commands are under "strata admin":
  create       make a filesystem in an empty bucket
  info         show the filesystem in a bucket
  check        check a filesystem for lost or damaged blocks
  test-store   test whether a store supports what strata needs
```

Its examples are:

```text
Examples:
  # A local directory, no credentials needed. Make the filesystem once.
  strata admin create --bucket /tmp/strata --no-encryption
  strata --bucket /tmp/strata

  # AWS S3, encrypted. Keep a copy of the key file.
  export AWS_ACCESS_KEY_ID=... AWS_SECRET_ACCESS_KEY=...
  strata admin create --bucket s3://my-filesystem --region eu-west-1 --key-file my.key --generate-key
  strata --bucket s3://my-filesystem --region eu-west-1 --key-file my.key

  # An on-premise S3-compatible cluster.
  strata --bucket s3://my-filesystem --endpoint https://objectscale.example.net --path-style

  # Test whether a store supports what strata needs, without mounting.
  strata admin test-store --bucket s3://my-filesystem --endpoint https://objectscale.example.net --path-style
```

`strata admin --help` is the whole of:

```text
strata admin - make, describe and check a filesystem, and test a store

Usage:
  strata admin COMMAND --bucket BUCKET [flags]

Commands:
  create       make a filesystem in an empty bucket
  info         show the filesystem in a bucket
  check        check a filesystem for lost or damaged blocks
  test-store   test whether a store supports what strata needs

create writes a new filesystem, and refuses a bucket that already holds
something. info and check read the bucket and write nothing. test-store writes
probe objects under strata-check/, and deletes them at the end.
Run "strata admin COMMAND --help" for a command's flags.
```

`strata admin info --help` and `strata admin check --help` keep the sentence `It reads the bucket and writes nothing, so it can run beside a mount.` The first
line of `check` is `strata admin check - check a filesystem for lost or damaged blocks`. Their statuses are:

```text
Exit status:
  0  no damage was found
  1  strata cannot tell: no filesystem, a wrong key, an unknown format or an error
  2  the command line is wrong
  3  strata-config, fsinfo or the root directory is damaged or lost
```

```text
Exit status:
  0  everything was looked at, and no damage was found
  1  strata cannot tell: no filesystem, a wrong key, an unknown format, an error, or a check that is not complete
  2  the command line is wrong
  3  something is damaged or lost
```

The descriptions of their flags:

| Flag | Description |
|---|---|
| `--key-file` | As that of the mount (ADR 0069 §17) |
| `--contents` | `fetch every chunk and check its contents, which downloads all the data` |
| `--memory` | ``the most memory to plan for, in `MiB`, from 512 to 65536``, with the default 1024 |

`strata admin create --help` does not change. In `cmd/strata` no other text says that something waits for the cutover.

## Assumptions

Each is my judgement and not a stated requirement.

1. The name `internal/inspect`, its types, and every text that this ADR pins.
2. `check` reads names and not contents by default, as `verify` did.
3. Only the active state is checked. No tool of v0.3 uses a retained root, and `verify` without `--all` did the same.
4. `totals` and `Unreached` do not change the exit status, and `links` does. A wrong count of names can free a file that still has one.
5. An entry of a level above the known one always makes the check incomplete, also if nothing newer was met. This release cannot know what that level
   adds.
6. The numbers: 1 GiB of memory, at least 512 MiB and at most 64 GiB, and the shares of §8; 64 blocks and 2,048 fetches in a row, 1,024 places, 65,536 places without a
   second line, 32 workers, 64 passes, at most 10,000 keys in a page, 256 parts, 10,000 paths, 65,536 bytes in a path, and two looks. None is measured. A
   flag sets only the memory.
7. A block that is gone and replaced makes the run incomplete, and does not start a check of the new state. In v0.3 only a lost block gives this, since
   nothing is deleted. The ADR of the sweeper must look at it again, because its deletions would make long runs end as incomplete.
8. A tree that is not on the grid is not reported. A mount reads it, and refuses to change it (`tree.ErrLayout`). Assumption 16 has the one exception.
9. `test-store` refuses a missing directory. An admin command that leaves an empty directory behind helps nobody.
10. `strata info --help` gives the text of the old form, and no help.
11. The figures of §8 are calculated. Behind the time are two rates of one store that were measured, and one for listings that was not. The number of
    directories in the table is mine.
12. The first 8 bytes of a name are enough, with the chance that §8 gives.
13. A command may set the soft memory limit of its own process, and `GOMEMLIMIT` goes before it.
14. The table of what is known of objects needs the bytes that §8 names. Each directory can take up to twice its 24, because lists grow by doubling. A
    local listing needs about 300 bytes for each object. Both are plans, and not measured.
15. `test-store` keeps its status if it cannot remove an object. The probe of `delete` already fails if the store does not permit one.
16. A leaf of the inode file that is not on a block is `malformed` for a check, although a mount reads it (§5). A mount that wants to store a point there
    gets `tree.ErrLayout`, so such a filesystem cannot be written. To judge its records by their byte offsets would also be right, but it needs records
    that lie across two blocks of the table, for a tree that strata never writes.
17. The rule is `tree.RuleSpan`, since the span of an entry is what is wrong.
18. The words `twice` and `parent` as §5 fixes them, and the 65,536 names that wait for them. By the count of the format, such a name takes at most about 380
    bytes.
19. An entry asks for the path of its directory (§7).
20. The word `counted=` in the line `links`. It is the word of the line `totals`, and for a directory the number is no count of names.
21. A path goes only by a name that a mount follows, for every type of object. If the record cannot be read, each name counts (§7).
22. A line has the epoch of the state in which the block was looked at last (§6).
23. 1,200 bytes for each key of a page, which is a key of 1,024 bytes and its entry. The answer of the store that is being read is not in it. With such keys
    it has a few MB for each worker, and counts as garbage. More than 111 workers would pass the share with 512 MiB, but no flag sets their number.
24. 64 different blocks in a row, and not 64 fetches, and beside it 2,048 fetches (§6). If each try of a request hangs for 30 s, a place takes about 240 s,
    so 32 workers reach the second limit after about 4 hours. If the connection is refused, it takes minutes. Both are calculated.
25. One pass of a hostile listing can take any time, since the bucket can hold any number of objects. Only its memory is bounded.
26. The help texts of K8, its two lists without `create`, and the record `check is running` (§13). The text on `snapshots` in §1 says already in K8 that `info`
    lists the older roots, although that comes with K9. No release has only K8, so no user of a release reads it too early.
27. What `--check=false` and `-check` give (§1). A script that has the first must learn of the change too, and the second was never a flag since ADR 0049.
28. The help texts of K9 (§13). They say "a hash of their bytes" and not SHA-256, since an encrypted filesystem uses HMAC-SHA-256 (ADR 0062 §3).
29. A malformed hole of the inode file has no `kind` in its line, and the command gives the old memory limit back (§7, §8). The second matters only to a
    test, which runs the command in its own process. An empty `GOMEMLIMIT` counts as not set, as Go itself takes it.
30. Every command and the mount refuse a `--bucket` that leads to two directories, and not only `test-store` (§1). `check` could call sound blocks missing
    there, and a mount wrote where nobody had looked. The line of `CHANGES` has `BREAKING:`, since such a command line was accepted before. That
    a `missing/../b` now gives status 2, and not "does not exist" with status 1, follows from the check of ADR 0067 §6.
31. The limit of `math.MaxInt`/32 + 1 on the default of `MaxNames` (§8). It is the default for 1 GiB where `int` has 32 bits. A caller that gives a
    `MaxNames` is judged against `Memory`/16 alone.

## Alternatives considered

- **Keep `strata info` beside `strata admin info`.** The owner decided against two forms.
- **Check the newest state again from the start, if E has left `fsinfo`.** Beside a busy mount such a run never ends.
- **Damage only if `fsinfo` still holds E**, as ADR 0067 §9 said. Beside a busy mount nothing could then be called damage after a minute.
- **One `HEAD` for each chunk** in place of a listing. That is 1,000 times as many requests.
- **Whole names in memory.** Four times the memory, or four times the passes, for a miss of 1 in 10^10.
- **One listing, and a walk of the files for each part of the names.** That was the first design of this ADR. With 10^8 files in 16 parts it is 1.6 ×
  10^9 `GET`, so about four days. A pass of the listing makes a hundredth of the requests of such a walk.
- **A Bloom filter of all names**, as `docs/DESIGN.md` §15 has for the sweeper. It cannot say which of its names a listing lacks. A filter of the
  listing, asked by the walk, can. But at 1.5 GB it hides one lost chunk in a hundred. The sweeper only keeps a block too long by such a fault, and a
  check would call damage intact. It would also grow with the chunks that no file names.
- **Four or five bytes of a name.** With four bytes there are half the passes. But at 10^9 chunks a lost one is then hidden with a chance of about 1
  in 4. With five bytes the chance is about 1 in 1,100.
- **Files on the local disk for the names.** One walk and one listing are then always enough: 9 GB of disk and about 7 hours at the envelope. But a
  command that only reads would write, clean up after itself, and fail on a full disk. Up to 64 TiB it saves nothing, and above that `--memory` does
  the same.
- **Report the path with each finding.** It needs the names of all directories in memory, or a walk for each finding.
- **`fsck`'s exit statuses.** ADR 0046 rejected them, and that stands.

## Consequences

- An operator can check a filesystem of 10^8 files and 1 PiB beside a mount, with 1 GiB of memory. In chunks of 1 MiB that takes most of a day. More
  memory makes it shorter. At 10 TiB it takes minutes.
- Status 0 says that everything was looked at. Beside a mount, a block that was lost and replaced during the run gives status 1, and the operator runs
  the check again.
- Without `--contents` a chunk whose bytes changed is not found. The verdict says `contents=no`.
- Scripts that call the old forms fail with status 2, and the text says what to write.
- The lines of `info` and `check` are new at the cutover, and marked `BREAKING:` there.

## What this does not decide

- **`repair` and `upgrade`** (v0.4 and later), and what a rewind keeps.
- **How the retained roots and the snapshots are checked.** The ADR of the snapshots.
- **Whether a mount refuses an inode file whose leaves are not on blocks** (§5). A rule in the decoder of ADR 0064 §8 for the layout of the inode file would
  do it, and would then also give the check its finding. No byte of the format changes with it. It is a follow-up, and v0.3 does not need it.
- **A check that goes on after it was stopped**, and a check of a part of a filesystem.

## Sources

- ADRs 0036, 0046, 0049, 0061 to 0069, 0073, 0074 and 0076, and the code at `b2eabff`.
- The owner's store was measured on 2026-12-28 with `cmd/strata-measure`. §8 uses two of the figures.
- <https://pkg.go.dev/runtime/debug>, read on 2026-12-29, for `SetMemoryLimit`. The limit is soft, and it "includes all memory mapped, managed, and
  not released by the Go runtime". `GOMEMLIMIT` gives its first value.
- `docs/strata-measure.md` says that the heap can reach about twice of what is held.
