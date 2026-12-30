# 0036. `-bucket` names a whole bucket, and `-read-only` creates and writes nothing

**Status:** Accepted
**Date:** 2026-12-07
**Revised:** 2026-12-09 — cross-references only, for ADR 0039 (Accepted),
which decides #79 and #80. §3's table gives a writable mount of an existing
directory with no root pointer as creating a filesystem; since ADR 0039 it
does so only when the directory holds no file, and a sentence after the
table says so. Assumption 9 gains a sentence: `Local.List` now lists through
a symbolic link at its root too. `parseBucketSpec`, `modeConflict`,
`openStore`, `OpenLocal` and `NewLocal` are unchanged.
**Revised:** 2026-12-13 — cross-references only, for ADR 0049, which replaces
one part of §4: a refused command line exits with status 2, and one line after
the error names `--help`. A missing `--bucket` no longer prints the usage text.
§4 gains two sentences pointing there. What is refused, and before what, did
not change.
**Revised:** 2026-12-24 — cross-references only, for ADR 0067, which decides
`strata create` and the mount for format 3. A row in each of §3's last two
tables says what is different there. For format 2 those tables stand. A spec in
another scheme is refused by every command, whatever the format (ADR 0067 §6);
§1 and *What this does not decide* say so.
**Revised:** 2026-12-29 — cross-reference only, for ADR 0076. With a spec that
names a local directory, `--endpoint`, `--region` and `--path-style` are now
refused, where §3 ignored them. What §1 returns for a spec did not change.
**Revised:** 2026-12-29 — cross-reference only, for ADR 0070. `-check` becomes
`strata admin test-store` with its part K8, so §2's refusal ends then. That
command creates no local directory.
**Revised:** 2026-12-30 — cross-reference only, for part K9f of ADR 0069. No
mount creates a directory any more, so `openStore` and its table in §3 end
there. `openExisting` opens every bucket, and calls `openS3` for S3. The text
that began with `--read-only needs an existing directory` is gone (ADR 0069 §20).
**Issue:** #78, #77

## Context

Every line number here is from `b0c605c`.

**#78: a key prefix is dropped.** `openStore`, in `cmd/strata/main.go`, keeps
only the text between `s3://` and the first `/` after it:
`bucket, _, _ := strings.Cut(rest, "/")` (`main.go:365`). strata has no
notion of a key prefix, so `-bucket s3://data/fs1` mounts the root of the
bucket `data`, and nothing prints an error. An operator who keeps several
filesystems in one bucket under different prefixes, which is common S3
practice and the form the AWS CLI documents for naming a location in a bucket
(*Sources*), gets every one of them mounted from the same root: a writable
mount creates or opens one shared filesystem there, and a read-only mount
serves whatever the root holds. The `-bucket` help text documents only
`s3://BUCKET` (`main.go:55`), but nothing refuses the longer form. The same
cut turns an access-point form such as `s3://arn:aws:s3:...:accesspoint/name`
into a bucket called `arn:aws:s3:...:accesspoint`.

**#77: `-read-only` still creates and writes.** ADR 0011 made a read-only
`FS` write nothing to its bucket, and left two things outside `blobfs` open
(ADR 0011 Assumption 10, *What this does not decide*):

- **A missing local directory is created.** `openStore` calls
  `store.NewLocal` for every spec that does not begin with `s3://`
  (`main.go:380`), and `NewLocal` runs `os.MkdirAll(root, 0o755)`
  (`internal/store/local.go:25-30`), which creates the directory and every
  missing parent (*Sources*). With `-read-only`, a mistyped path, such as
  `-bucket my-fs` meant as `s3://my-fs`, leaves an empty directory behind,
  even though `New` then refuses the bucket as holding no filesystem
  (ADR 0011 §2).
- **`-check` writes and deletes probe objects.** `run` returns into
  `runCheck` before it calls `New` (`main.go:139-141`), and `runCheck` puts
  objects under `strata-check/<nanoseconds>/` and deletes them
  (`cmd/strata/check.go:25-85`, `:280-288`), whatever `-read-only` says.

`-read-only`'s help text is "refuse all modifications" (`main.go:60`). ADRs
0008 to 0010 refuse a bad command line before the store is opened, "so that a
refused ... creates and contacts nothing, -check and -read-only included"
(`main.go:106-109`).

**The owner's decision.** From the release plan the owner approved on
2026-12-06, as the session gave it: "#78/#77 refuse prefixes and
`-read-only -check`." So an `s3://` spec with anything after the bucket name
is refused, with no prefix support in this release, and `-read-only` together
with `-check` is refused, not turned into a read-only probe. Both follow
ADR 0008 §5: exit status 1, before the store is opened, creating and
contacting nothing. What `-read-only` does with a missing local directory was
left to the architect within "refuse all modifications"; #77 allows either
creating nothing or an ADR saying why it still does. Breaking changes are
allowed until the first release, and nothing outside the standard library is
used.

**What a test can reach today.** `openStore` is the only place that reads
`-bucket` after the check that it is not empty, and it opens the store in the
same call. No helper separates reading the spec from opening it, so no test
can drive the reading alone; #77 asks for tests "through a helper pinned in
an ADR". `store.NewLocal` is the only way to get a `*store.Local`, and it
always creates.

## Decision

### 1. `-bucket` is read by a pure helper, which refuses anything after the bucket name

```go
// cmd/strata, in main.go

// bucketRef is what -bucket names: an S3 bucket or a local directory.
// Exactly one field is non-empty in a bucketRef that parseBucketSpec returns
// with a nil error.
type bucketRef struct {
	s3Bucket string // the bucket's name, for an s3:// spec
	localDir string // the directory's path, as given, for any other spec
}

// parseBucketSpec reads -bucket's value.
func parseBucketSpec(spec string) (bucketRef, error)
```

`parseBucketSpec` is pure: it reads only its argument, does no I/O, logs
nothing and changes no state. Its rule:

- **A spec that begins with `s3://`**, exactly so, names an S3 bucket. The
  bucket name is everything after `s3://`. If that is empty, or if it
  contains a `/` anywhere, the spec is refused. Otherwise the result is
  `bucketRef{s3Bucket: name}`.
- **Any other spec** names a local directory: the spec with one leading
  `file://` removed, if it has one, and otherwise the spec as given. If that
  is empty, the spec is refused. Otherwise the result is
  `bucketRef{localDir: dir}`, verbatim: no cleaning, no trailing-slash
  removal, no resolution against the working directory.
- **A refusal** returns the zero `bucketRef` and a non-nil error whose text
  contains `-bucket` and the spec as `strconv.Quote` writes it (as `%q`
  formats a string). Nothing else about the text is pinned. For example:

  ```text
  -bucket "s3://data/fs1" names something after the bucket: strata keeps one filesystem per bucket and takes no key prefix, so give s3://BUCKET alone
  -bucket "s3://" has no bucket name
  -bucket "file://" names no directory
  ```

| `spec` | `parseBucketSpec` |
|---|---|
| `s3://my-filesystem` | `{s3Bucket: "my-filesystem"}` |
| `s3://b` | `{s3Bucket: "b"}` |
| `s3://data/fs1` | refused: a key prefix (#78) |
| `s3://data/fs1/` | refused |
| `s3://data/a/b` | refused |
| `s3://data/` | refused: a trailing slash alone is something after the name (Assumption 2) |
| `s3://data//` | refused |
| `s3://` | refused: no bucket name |
| `s3:///` | refused |
| `s3:///fs1` | refused |
| `/tmp/strata-demo` | `{localDir: "/tmp/strata-demo"}` |
| `/tmp/strata-demo/` | `{localDir: "/tmp/strata-demo/"}` |
| `relative/dir` | `{localDir: "relative/dir"}` |
| `my-fs` | `{localDir: "my-fs"}` |
| `file:///tmp/strata-demo` | `{localDir: "/tmp/strata-demo"}` |
| `file://relative` | `{localDir: "relative"}` |
| `file://` | refused: no directory |
| the empty string | refused |

The bucket name is not otherwise checked: not against S3's naming rules, not
for case, and not for characters that do not belong in a host name
(*What this does not decide*). A spec that begins with another scheme, or
with a misspelling of `s3://` such as `S3://b` or `s3:/b`, names a local
directory under the rule above, as it does today; this ADR pins no row for
one, and a test does not rely on it (*What this does not decide*). ADR 0067 §6
replaces this: such a spec is refused.

### 2. `-read-only` with `-check` is refused by a pure helper

```go
// cmd/strata, in main.go

// modeConflict refuses -read-only together with -check.
func modeConflict(readOnly, check bool) error
```

| `readOnly` | `check` | `modeConflict` |
|---|---|---|
| false | false | nil |
| true | false | nil |
| false | true | nil |
| true | true | a non-nil error |

- The error's text contains `-check` and `-read-only`. Nothing else about it
  is pinned. For example:

  ```text
  -check writes and deletes probe objects in the bucket, so it cannot run with -read-only: run it without -read-only
  ```

- `modeConflict` is pure, as `parseBucketSpec` is.
- `-check` is not refused with any other flag (Assumption 5).

### 3. Under `-read-only`, a local directory is opened, never created

**`internal/store` gains `OpenLocal`.**

```go
// internal/store, in local.go

// OpenLocal returns a Local over root, which must already exist and be a
// directory, following symbolic links. It creates nothing.
func OpenLocal(root string) (*Local, error)
```

| `root` | `OpenLocal` | Afterwards |
|---|---|---|
| an existing directory | a `*Local` whose `Name` is `"local:" + root`, and nil | nothing created or changed |
| a symbolic link to an existing directory | the same | the same |
| a path that does not exist, a path whose parent does not exist, or a dangling symbolic link | nil, and an error for which `errors.Is(err, fs.ErrNotExist)` holds | nothing created; a dangling link still dangles |
| an existing file that is not a directory | nil, and an error for which `errors.Is(err, fs.ErrNotExist)` does not hold | nothing changed |
| the empty string | nil, and a non-nil error | — |
| any other failure to stat `root`, such as a permission error | nil, and that error, wrapped or not | nothing created |

- `OpenLocal` makes one `os.Stat` of `root` (which follows symbolic links;
  *Sources*) and, if it names a directory, returns
  `&Local{root: root}`, the same value `NewLocal` returns for that root once
  the directory exists. It makes no other system call. It does not check that
  the directory can be read or written.
- Every error's text contains `root` as given. An `os.Stat` error is a
  `*fs.PathError` naming the path, so wrapping it keeps both properties.
- The `*Local` it returns is a full `Local`: its `Put` still creates the
  directories a key needs below `root`, as `NewLocal`'s does. Keeping a
  read-only mount from writing stays `store.ReadOnly`'s job, which `New`
  puts in front of the store (ADR 0011 §3). So under `-read-only`, nothing
  below `root` is created either.
- `NewLocal` is unchanged: it still creates `root` and its parents. Only its
  doc comment may say so.

**`openStore` takes the parsed spec and the mode.**

```go
// cmd/strata, in main.go

// openStore turns a bucketRef into a Store. Under readOnly, a local
// directory is opened only if it exists, and nothing is created.
func openStore(b bucketRef, readOnly bool, endpoint, region string, creds store.Credentials, pathStyle bool) (store.Store, error)
```

It is specified only for a `bucketRef` with exactly one field non-empty, as
`parseBucketSpec` returns them.

| `b` | `readOnly` | `openStore` |
|---|---|---|
| `s3Bucket` set, and `creds.AccessKeyID` or `creds.SecretAccessKey` empty | either | nil, and a non-nil error (unchanged) |
| `s3Bucket` set, both keys non-empty | either | `store.NewS3`'s result for that bucket, endpoint, region, credentials and addressing style: a store whose `Name` is `"s3://" + b.s3Bucket`, and nil; no request is sent (unchanged) |
| `localDir` set | false | `store.NewLocal(b.localDir)`: a missing directory and its parents are created (unchanged). For format 3, a mount uses `store.OpenLocal` here too, and only `strata create` makes a directory (ADR 0067 §7). |
| `localDir` set | true | `store.OpenLocal(b.localDir)`'s `*Local`, or its error wrapped (below) |

- On every error, the `store.Store` it returns is nil, compared as an
  interface: `s == nil` holds. Today a failed `NewLocal` returns a typed nil
  `*Local` inside a non-nil interface; that is corrected.
- Under `readOnly`, a local directory's error is `OpenLocal`'s, wrapped with
  `%w` in a text that contains `-read-only`, so `errors.Is(err,
  fs.ErrNotExist)` still holds for a missing directory, and the text still
  contains the path. For example, as `main` prints it, after `run` wraps it
  with `bucket: ` as it does today:

  ```text
  strata: bucket: -read-only needs an existing directory: store: stat /tmp/strata-demo: no such file or directory
  ```

- `openStore` does not wrap a store in `store.ReadOnly` in either mode. A
  local store's `Name` is `"local:" + b.localDir`, and an S3 store's
  `"s3://" + b.s3Bucket`, whatever `readOnly` says. `New` wraps a read-only
  mount's store (ADR 0011 §3).

| A local `-bucket` | Writable | `-read-only` before this ADR | `-read-only` now |
|---|---|---|---|
| does not exist | created with its parents; `New` creates a filesystem. For format 3: refused, and nothing is created (ADR 0067 §7). | created with its parents; `New` refuses it as holding no filesystem (ADR 0011 §2); the directory stays | refused by `openStore`; nothing created |
| exists, not a directory | `NewLocal` fails (`MkdirAll` reports it); nothing changed | the same | refused by `openStore`; nothing changed |
| an existing directory with no root pointer | `New` creates a filesystem | `New` refuses it (ADR 0011 §2) | the same |
| an existing directory holding a filesystem | mounted | mounted read-only | the same |

Since ADR 0039 §1, a writable `New` creates a filesystem in an existing
directory with no root pointer only if the directory holds no file, and
refuses one that holds any, writing nothing; a missing directory, which
`NewLocal` creates, holds none.

### 4. Where `run` refuses

`run`'s order, after `flag.Parse`, becomes:

1. `-version` (ADR 0035 §3), unchanged: it ignores every other flag, so
   `strata -version -read-only -check -bucket s3://b/p` still prints the
   build line and exits with status 0.
2. The logger and `logBuild` (ADR 0035 §4), unchanged, so every refusal
   below is logged after the startup record.
3. The check that `-bucket` is not empty, unchanged: it prints the usage text.
4. `parseBucketSpec(*bucketFlag)` (§1). On error, `run` returns the error
   unchanged.
5. `modeConflict(*readOnly, *check)` (§2). On error, `run` returns the error
   unchanged.
6. `chunkSizeBytes`, `commitInterval`, and `ownerID` for `-uid` and `-gid`,
   unchanged (ADR 0008 §5, ADR 0009 §3, ADR 0010 §5).
7. The credentials are read from the environment, and
   `openStore(ref, *readOnly, ...)` is called (§3); its error is wrapped
   with `bucket: `, as today.
8. `-check`, and then `New` and serving, unchanged.

Every refusal in steps 4 to 6 is an error `run` returns: `main` prints
`strata: ` and its text on standard error and exits with status 1, and no
usage text is printed (ADR 0008 §5, Assumption 8). They come before the store
is opened, so a refused spec or a refused `-read-only -check` creates nothing,
not even the directory `store.NewLocal` makes, and contacts no endpoint. An
S3 spec with a prefix is refused even when no credentials are set, since the
credentials are judged in step 7. Which refusal is reported when a command
line has more than one fault follows from this order, and is not part of the
test surface (ADR 0009 Assumption 8). Since ADR 0049 §4 the status of steps 3
to 6 is 2, and step 3 prints no usage text. ADR 0049 also reads and refuses the
arguments before step 1.

The flag's variable is named so that it does not shadow anything this ADR
names; `bucketFlag` above is illustrative, and the name is the coder's.

### 5. Help text and README

- `-bucket`'s help text becomes:
  `bucket holding the filesystem: s3://BUCKET, with no key prefix, or a local directory path`.
- `-check`'s help text becomes:
  `probe the endpoint for the S3 behaviour strata needs, then exit; it writes and deletes probe objects, so not with -read-only`.
- `-read-only`'s help text stays `refuse all modifications`, which is now
  true of everything strata does under it.
- `README.md` says, under *Running it*, that a missing local directory is
  created except under `-read-only`; under the S3 examples, that `-bucket`
  names a whole bucket and a key prefix is refused; and under *Checking an
  endpoint before you trust it*, that `-check` writes and deletes probe
  objects and is refused with `-read-only`.

### 6. The state and policy rules

- **The state rule.** Nothing here holds state that moves between named
  states. `-read-only` and `-check` are read once and never written;
  `bucketRef` is a value. Nothing is a machine, and nothing is exempted.
- **The policy rule.** ADR 0018 §2 reaches a decision that allows or refuses
  a well-formed request, by who the caller is or by what the mount allows.
  It does not reach a check of whether a request is well formed, and
  ADR 0018 Assumption 8 reads ADRs 0008 to 0010's flag checks that way: by
  §2's terms the policy rule does not reach them at all, and E8 lists them
  only so that the register keeps the list ADR 0014 accepted.
  - `parseBucketSpec` judges whether `-bucket` is well formed: whether it
    names exactly one bucket or one directory. It does not reach.
  - `modeConflict` refuses a command line that asks for two things that
    cannot both hold: no writes, and a probe made of writes. It judges no
    caller against authority someone else holds, since the operator who
    asked for `-check` is the one who asked for `-read-only`, and it is the
    same for every operator. Nor is it a gate on an operation by what a mount
    allows: a `-check` run opens no mount, and returns before `New`
    (`main.go:139-141`). It is a check that the command line is well formed,
    and it does not reach.
  - The choice between `OpenLocal` and `NewLocal` is about what the mount
    itself does at start, not about any caller's request, as ADR 0018 §2
    reads `store.ReadOnly`. It does not reach.

  None of the three is exempt, and no row is added to `exemptions.md`. Where
  each falls is the architect's reading of the rules' words (ADR 0018
  Assumption 6). A later change that makes any of them turn on who the
  operator is, or that gives a mount a mode `-check` must respect, brings it
  under the rules.

### 7. The test surface

`bucketRef` and its two fields, `parseBucketSpec`, `modeConflict` and
`openStore`, in `cmd/strata/main.go`, and `store.OpenLocal`, in
`internal/store/local.go`, are this ADR's interface, and renaming any of them
changes it. These are restated from `b0c605c`, where they are normative, so
that a test can use them:

```go
// internal/store
func NewLocal(root string) (*Local, error)        // creates root and its parents
func (l *Local) Name() string                    // "local:" + root
func (l *Local) Get(ctx context.Context, key string) ([]byte, error)
func (l *Local) Put(ctx context.Context, key string, data []byte) error

type Credentials struct {
	AccessKeyID, SecretAccessKey, SessionToken string
}
// (*S3).Name returns "s3://" + the bucket name; store.NewS3 sends no request.
```

**In package `main` of `cmd/strata`**, a test may rely on:

- every row of §1's table, compared as whole `bucketRef` values; that a
  refusal returns the zero `bucketRef` and a non-nil error whose text
  contains `-bucket` and `strconv.Quote(spec)`; and that `parseBucketSpec`
  does nothing but compute its result;
- every row of §2's table, and that the error's text contains `-check` and
  `-read-only`;
- for `openStore`, with every local path under the test's temporary
  directory and every S3 case given a `bucketRef` built directly or by
  `parseBucketSpec`:
  - every row of §3's `openStore` table;
  - under `readOnly`, for a directory that does not exist, and for one whose
    parent does not exist: a nil `store.Store` (`s == nil`), an error for
    which `errors.Is(err, fs.ErrNotExist)` holds and whose text contains
    `-read-only` and the path; and afterwards, neither the path nor its
    missing parent exists, and the temporary directory holds exactly the
    entries it held before;
  - under `readOnly`, for a path that is a regular file: a nil
    `store.Store`, an error whose text contains `-read-only` and the path,
    for which `errors.Is(err, fs.ErrNotExist)` does not hold; and afterwards
    the file is still a regular file with the same bytes;
  - under `readOnly`, for an existing directory: a non-nil store, a nil
    error, `Name()` equal to `"local:"` and the path, and the directory's
    entries unchanged;
  - without `readOnly`, for a directory that does not exist, with a parent
    that does not exist: a non-nil store, a nil error, `Name()` equal to
    `"local:"` and the path, and the path now a directory;
  - for an S3 `bucketRef` with both keys set, in either mode, an endpoint of
    `http://127.0.0.1:9`, and any region: a non-nil store, a nil error and
    `Name()` equal to `"s3://"` and the bucket name; with either key empty,
    in either mode: a nil `store.Store` and a non-nil error.

**In package `store`**, a test may rely on every row of §3's `OpenLocal`
table, with every path under the test's temporary directory, and on:

- for an existing directory: a non-nil `*Local`, a nil error, and `Name()`
  equal to `"local:" + root`; that a file the test wrote into the directory
  beforehand, as `root/<key>` for a key with no `/`, is returned by `Get` of
  that key; and that `Put` of a key containing `/` followed by `Get` of it
  returns the bytes put;
- for a missing path, a missing parent and a dangling symbolic link: a nil
  `*Local`, an error for which `errors.Is(err, fs.ErrNotExist)` holds and
  whose text contains `root`, and afterwards nothing at `root` or its parent
  that was not there before, a dangling link still being a link (by
  `os.Lstat`) to a target that still does not exist;
- for a regular file: a nil `*Local`, an error whose text contains `root`,
  for which `errors.Is(err, fs.ErrNotExist)` does not hold, and the file
  unchanged;
- for the empty string: a nil `*Local` and a non-nil error;
- for a symbolic link to an existing directory: a non-nil `*Local`, a nil
  error, and `Name()` equal to `"local:"` and the link's path as given.

A test that cannot make a symbolic link on its platform skips those cases
with `t.Skip`, naming why. No test relies on a permission failure, which
root does not get.

**What the tests cannot show** is left to review and to a run of the binary
by the session: that `run` calls `parseBucketSpec` and `modeConflict` before
`openStore` and returns their errors unchanged, in §4's order, with status 1
and no usage text; that `run` passes `*readOnly` to `openStore`; the help
texts (§5); and `README.md`.

## Assumptions

Each is my judgement, not something the issues, the owner or an earlier ADR
required, except where it says so.

1. **Refusing, not supporting, a prefix** is the owner's decision (*Context*),
   not mine.
2. **`s3://bucket/` is refused,** though it names no prefix. #78's done-when
   reads "anything after the bucket name", and a trailing slash is something.
   The AWS CLI treats a trailing slash on a bucket or prefix as making no
   difference to `ls` and `sync` (*Sources*), so an operator who copies
   `s3://bucket/` from there is refused for a spec that would have done the
   right thing; the error says to give `s3://BUCKET` alone. I chose one
   spelling over that convenience, and because accepting the form later
   breaks nothing, while refusing it later would.
3. **An empty `file://` spec is refused in `parseBucketSpec`.** `NewLocal("")`
   already fails, since `os.MkdirAll` of the empty path does, so no command
   line that works stops working, and the error now names the flag.
4. **The bucket name is not validated further** (§1). Every name it would
   refuse already fails at the store, and the spec is the operator's own,
   given on the command line, so it is not a trust boundary.
5. **`-check` is refused with `-read-only` only.** It ignores most other
   flags (`-listen`, `-export`, `-cache`, `-snapshot-retention`,
   `-max-dirty`, `-verify-chunks`, and the owner of a new filesystem), but
   ignoring them writes nothing a plain `-check` would not, and refusing them
   would need `flag.Visit` to tell a flag given from one left at its default.
   `-read-only` differs because it is a promise `-check` cannot keep.
   `-allow-unconditional-root` with `-check` still changes `-check`'s verdict
   (ADR 0021 §2), and ADR 0021 §3's "it combines with every other flag,
   `-read-only` and `-check` included" stays true of that flag: the refusal
   here is of the other two together.
6. **A missing local directory is refused under `-read-only`, not created.**
   #77 allowed keeping the creation with a reason; I found none that holds:
   the directory created could never hold a filesystem the mount would serve,
   since ADR 0011 §2 refuses it next.
7. **The check lives in `internal/store`, as `OpenLocal`,** rather than as an
   `os.Stat` in `cmd/strata` followed by `NewLocal`. That pair would recreate
   a directory removed between the two calls, which is a write under
   `-read-only`, and `cmd/strata` cannot build a `*Local` without
   `NewLocal`. A second constructor leaves `NewLocal`'s many callers in tests
   alone.
8. **A writable mount still creates a missing local directory,** with its
   parents. `README.md`'s first example relies on it, and nothing in #77 asks
   for more.
9. **`OpenLocal` follows symbolic links,** as `os.MkdirAll` accepts a link to
   a directory, so a link that works writable works read-only. Since
   ADR 0039 §3, `Local.List` lists through a link at its root as well, where
   it used to report the root as one object keyed `"."`.
10. **`openStore` returns a nil interface on error.** Nothing reads the store
    when the error is non-nil, so this changes no behaviour; it makes the
    contract one a test can state.
11. **The error texts are pinned only as far as a test needs:** the flag
    names, the spec as `%q` writes it, and the path. Their wording is free.
12. **Order in `run`** (§4): the spec, then the combination, then the value
    checks of ADRs 0008 to 0010. Reading `-bucket` first keeps the flag that
    the usage text names first together with its required check; the order
    among refusals is not part of the test surface.
13. **The help texts** (§5) are mine, kept to one line each.
14. **Two of the three changes are breaking,** under `CLAUDE.md`'s rule for
    `CHANGES`: a deployment whose `-bucket` has anything after the bucket
    name no longer starts, and must give the bucket alone, which may mean
    moving each filesystem to a bucket of its own; and a script that runs
    `-check` with `-read-only` must drop `-read-only`. The third is not: a
    read-only start against a missing local directory already exited with
    status 1 (ADR 0011 §2), and now exits with status 1 sooner, leaving no
    directory behind.
15. **Status is Accepted on creation.** The owner decided the two refusals
    (*Context*). The rest, Assumptions 2 to 13, is interface detail that is
    the architect's to settle, listed so it can be pushed back on one by one.
16. **Read, not run.** Today's behaviour is read from the code at `b0c605c`,
    and neither issue's account was reproduced. Both accounts hold against
    the code (*Context*).

## Alternatives considered

- **Supporting prefixes.** Ruled out for this release by the owner. It would
  need every key the store builds, `List`'s prefixes and `-check`'s probes to
  carry the prefix, and a decision on how the fsid, which `initEmpty` derives
  from the store's name, includes it.
- **Accepting `s3://bucket/`** as the bucket (Assumption 2).
- **A read-only `-check`** that probes only reads. Ruled out by the owner. It
  could not test conditional writes, which are the probe that matters most
  (README, *Checking an endpoint*).
- **Keeping the directory `-read-only` creates** (Assumption 6).
- **`os.Stat` in `cmd/strata` before `NewLocal`** (Assumption 7).
- **A `readOnly` parameter on `NewLocal`.** It changes every caller, most of
  them tests, for one call site.
- **Wrapping the store in `store.ReadOnly` in `openStore`.** `New` already
  does it for a read-only mount (ADR 0011 §3), and the store's `Name`, which
  ADR 0011 §2's error contains, would change.
- **A `flag.Value` that has `flag.Parse` refuse `-bucket`.** It would print
  the usage text and exit with status 2 (ADR 0008 Assumption 8).
- **Refusing `-check` with every flag it ignores** (Assumption 5).

## Consequences

- `-bucket s3://bucket/prefix` is reported at once, where it used to mount
  another filesystem than the one asked for.
- Under `-read-only`, strata creates no directory and writes no object:
  `-check` is refused, a missing local directory is refused, and `New`
  writes nothing (ADR 0011).
- `-bucket` is read in one pure place, which a later change to the spec's
  forms, such as prefixes or another scheme, extends.
- A deployment that kept filesystems under prefixes of one bucket was
  running them all from the bucket's root, and must now give each a bucket
  of its own; strata cannot tell which of them the root holds.

## What this does not decide

- **Key prefixes**, and access points, which the AWS CLI names with a `/` in
  the spec (*Sources*).
- **A spec in another scheme, or a misspelt `s3://`.** `S3://b`, `s3:/b` and
  `gs://b` are local paths, and a writable run creates them as directories.
  Refusing a spec that contains `://` and is neither `s3://` nor `file://`
  would catch them; it is a refusal of its own, of paths that are legal if
  unlikely. ADR 0067 §6 now refuses `S3://b`, `s3:/b` and `gs://b`, for every
  command and whatever the format of the bucket.
- **Bucket-name validation** against S3's naming rules (Assumption 4).
- **Refusing `-check` with flags it ignores** (Assumption 5).
- **A missing local directory under a writable mount** (Assumption 8).

## Sources

Fetched on 2026-12-07 through a tool that summarises what it fetches, asked
for verbatim text. Each was fetched once.

- AWS CLI, `aws s3` reference, *Path Argument Type* and *Directory and S3
  Prefix Operations*: <https://docs.aws.amazon.com/cli/latest/reference/s3/>.
  "`S3Uri`: represents the location of an S3 object, prefix, or bucket. This
  must be written in the form `s3://amzn-s3-demo-bucket/mykey`"; "if the S3
  object `myobject` had the prefix `myprefix`, ... the `S3Uri` would be
  `s3://amzn-s3-demo-bucket/myprefix/myobject`"; an access point is named
  `s3://<access-point-arn>/<key>`; and, for `sync`, `mb`, `rb` and `ls`,
  "Adding or omitting a forward slash or back slash to the end of any path
  argument, depending on its type, does not affect the results of the
  operation." (*Context*; Assumption 2; *What this does not decide*)
- Go, package `os`: <https://pkg.go.dev/os>. `MkdirAll`: "MkdirAll creates a
  directory named path, along with any necessary parents, and returns nil, or
  else returns an error." "If path is already a directory, MkdirAll does
  nothing and returns nil." `Stat`: "If there is an error, it will be of type
  *PathError." `Lstat`: "If the file is a symbolic link, the returned
  FileInfo describes the symbolic link. Lstat makes no attempt to follow the
  link." `IsNotExist`: "New code should use errors.Is(err, fs.ErrNotExist)."
  `PathError`: "PathError records an error and the operation and file path
  that caused it." That `Stat` follows symbolic links is read from `Lstat`'s
  contrast with it, not quoted from `Stat`'s own comment. (*Context*; §3;
  Assumption 9)
