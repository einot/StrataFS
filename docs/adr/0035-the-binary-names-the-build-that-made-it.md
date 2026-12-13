# 0035. The binary names the build that made it, on `-version` and in its first log record

**Status:** Accepted
**Date:** 2026-12-07
**Revised:** 2026-12-13 — cross-references only, for ADR 0049, which replaces
two parts of this ADR. `--version` now takes two dashes and has the letter `-V`,
which *Alternatives considered* rejected. A fault in another argument is refused
as ADR 0049 §3 and §4 say. §3 and the alternative each gain a sentence pointing
there. The line, the record and when each is written did not change.
**Issue:** #12

## Context

**The issue.** #12, "Binary reports no version", says that a strata process
found running on a host cannot be identified, and that a bug report cannot say
which build produced it. It asks for a `-version` flag that prints the
version, the commit and the Go toolchain, read from
`runtime/debug.ReadBuildInfo()` so that a `go build` inside the repository
needs no linker flags; for the same information in the log at startup, so it
is in any log a user sends with a problem; and for a build from a dirty tree
to say so. It names the on-disk `snapshotVersion`, whose mismatch error names
both numbers, as the pattern: the binary should be as identifiable as the
format it writes.

**The owner's decisions.** Recorded as the session gave them, from the
release plan approved on 2026-12-06. Nothing here claims any approval beyond
them.

1. The first release is a signed annotated git tag, `v0.1.0`.
2. The version comes from Go's VCS stamping (`runtime/debug.ReadBuildInfo`),
   not from linker flags and not from a constant kept by hand.
3. Whether release binaries are attached to the GitHub release is undecided,
   and nothing here depends on it.
4. Breaking changes are allowed until the first release, and nothing outside
   the standard library is used.

**What Go records.** Verified against the sources under *Sources*:

- `debug.ReadBuildInfo` returns `nil, false` when the binary carries no build
  information. Otherwise it sets `BuildInfo.GoVersion` to `runtime.Version()`
  itself, because the Go version is not part of the embedded string.
- `BuildInfo.Main.Version` is the main module's version. Since Go 1.24,
  `go build` sets it from the VCS tag or commit and appends `+dirty` when the
  tree has uncommitted changes. `-buildvcs=false` leaves VCS information out.
- The build settings `vcs.revision`, `vcs.time` and `vcs.modified` hold the
  commit, its time in RFC 3339, and `true` or `false` for local modifications.
  The `go` command sets the main module's version and these settings from the
  same VCS status, so `+dirty` on the version and `vcs.modified=true` agree
  whenever both are present.
- With the default `-buildvcs=auto`, VCS information is stamped only when the
  main package, its module and the current directory are in the same
  repository. Go's own comment adds that the package must be "a non-test": a
  `go test` binary carries no `vcs.*` settings, so no test of this package can
  see a real commit.
- `go.mod` says `go 1.24`. Since Go 1.21 that line is a minimum, and a
  toolchain older than it refuses to load the module. Every toolchain that
  builds strata therefore stamps `Main.Version` from VCS when it stamps
  anything.

So the common case needs no linker flags, as #12 says. The cases with no VCS
information are real, however: a `go test` binary, a build with
`-buildvcs=false`, and a build from a tree that is not a checkout. Each must
still produce a line.

## Decision

### 1. What identifies a build

```go
// cmd/strata, in version.go

// build is what strata reports about the build that produced it.
type build struct {
	version   string
	commit    string
	dirty     string
	goVersion string
}

// readBuild turns Go's build information into a build. info may be nil.
func readBuild(info *debug.BuildInfo, goVersion string) build

// currentBuild is readBuild of this binary's own build information and
// runtime.Version().
func currentBuild() build
```

`readBuild` is pure: it reads only its arguments, does no I/O, logs
nothing and changes no state. Every field it returns is non-empty.

| Field | Taken from | When that is missing or empty |
|---|---|---|
| `version` | `info.Main.Version`, verbatim | `unknown` |
| `commit` | the value of the setting whose `Key` is `vcs.revision`, verbatim | `unknown` |
| `dirty` | `true` if the setting `vcs.modified` is exactly `true`; `false` if it is exactly `false` | `unknown`, for an absent setting and for any other value |
| `goVersion` | `info.GoVersion`; if that is empty, or `info` is nil, the `goVersion` argument | `unknown`, when both are empty |

- A nil `info` gives `unknown` for `version`, `commit` and `dirty`.
- "Verbatim" means no trimming or rewriting: `(devel)` is reported as
  `(devel)`, and a `+dirty` suffix stays on the version.
- `dirty` comes only from `vcs.modified`. It is never inferred from a
  `+dirty` suffix, and the version is never changed to agree with it.
- Settings other than `vcs.revision` and `vcs.modified`, including `vcs` and
  `vcs.time`, are ignored, in whatever order they come. Which of two settings
  with the same key is used is not pinned; Go writes each key once.
- `currentBuild` is `info, _ := debug.ReadBuildInfo()` followed by
  `readBuild(info, runtime.Version())`.

### 2. The line

```go
// String returns the line strata -version prints, without a newline.
func (b build) String() string
```

The line is the word `strata` and then four `key=value` pairs, in this
order, each preceded by a single space:

```text
strata version=V commit=C dirty=D go=G
```

`V`, `C`, `D` and `G` are `version`, `commit`, `dirty` and `goVersion`, each
encoded the same way. A value whose bytes are all in `0x21` to `0x7E`, and
none of them `"` or `=`, is written as it is. Any other value, the empty
string included, is written as `strconv.Quote` writes it. There is no trailing
space and no newline.

For a value whose bytes are all at or below `0x7E` this is exactly when
`log/slog`'s text handler quotes a value (*Sources*), so a pair here reads the
same as the pair in the startup record (§4). The two differ only for a value
holding `0x7F` or a byte above it, which this rule always quotes and the
handler may not; Go's toolchain writes no such value.

Examples, illustrative except where §6 pins them:

```text
strata version=v0.1.0 commit=0123456789abcdef0123456789abcdef01234567 dirty=false go=go1.27.1
strata version=v0.1.0+dirty commit=0123456789abcdef0123456789abcdef01234567 dirty=true go=go1.27.1
strata version=(devel) commit=unknown dirty=unknown go=go1.27.1
strata version=(devel) commit=unknown dirty=unknown go="devel go1.28-0123abcd Mon Dec 7 10:00:00 2026 +0000"
```

The first is a build of the commit tagged `v0.1.0` from a clean tree. The
second is the same with uncommitted changes. The third is a build without VCS
information, such as a `go test` binary. The fourth is the same built by a
development toolchain, whose `runtime.Version()` contains spaces.

### 3. `-version`

- `run` declares `-version` with `flag.Bool("version", false, ...)`. Its help
  text is: `print the version, commit and Go toolchain of this build, then
  exit`. The `flag` package treats `--version` as the same flag.
- `run` reads it straight after `flag.Parse`, before it builds the logger and
  before it judges any other flag. When it is set, `run` writes
  `currentBuild().String()` and a newline to standard output, writes nothing
  to standard error, and returns that write's error, nil unless the write
  fails. So `strata -version` exits with status 0. A failed write exits with
  status 1 and `strata: ` and the error on standard error, as every error that
  `run` returns does.
- All other flags are ignored. `-bucket` is not required, and no store is
  opened, no endpoint contacted and nothing created. One limit comes from
  outside `run`: a flag whose value does not parse, such as `-chunk-size=x`,
  is still refused by `flag.Parse`, with the usage text and status 2, before
  `run` can read `-version`. Since ADR 0049 the flag is `--version` or `-V`, and
  any fault in the arguments is refused first, without the usage text.
- The usage text gains `strata -version` as a second form under `Usage:`.

### 4. The startup record

```go
// logBuild logs the record that names this build, at Info.
func logBuild(log *slog.Logger, b build)
```

- `logBuild` logs one record at `slog.LevelInfo` with the message `starting`
  and four string attributes, in this order: `version`, `commit`, `dirty` and
  `go`, whose values are `b.version`, `b.commit`, `b.dirty` and
  `b.goVersion`.
- `run` calls `logBuild(log, currentBuild())` straight after it builds the
  logger, when `-version` is not set, before anything else it does. That
  includes the check for `-bucket` and the checks of the other flags' values,
  so every run that reaches the logger logs it first, a `-check` run and a run
  refused for a bad flag included.
- It is at Info, the logger's level without `-v`, so it is in every log.

With strata's text handler, the record reads, after its `time` and `level`:

```text
msg=starting version=v0.1.0 commit=0123456789abcdef0123456789abcdef01234567 dirty=false go=go1.27.1
```

So for values whose bytes are all at or below `0x7E`, which covers every
value a Go toolchain writes, the text after `msg=starting ` is the `-version`
line with its leading `strata ` removed (§2).

### 5. The state and policy rules do not reach this

- **The state rule.** `-version` is read once and never written. It chooses
  between printing and returning and going on, as `-check` does, and holds no
  state that moves between named states. `build` is a value. Nothing here is
  a machine, and nothing is exempted.
- **The policy rule.** Nothing here decides whether a caller may do
  something. The operator who passes `-version` is not judged, and the
  information printed is what `go version -m` reads from the same binary
  (*Consequences*).
- No row is added to `exemptions.md`. A later change that gives this state or
  a decision about who may see it brings it under the rules (ADR 0018 §3).

### 6. The test surface

`build` and its four fields, `readBuild`, `currentBuild`, `build.String` and
`logBuild`, in `cmd/strata/version.go`, are this ADR's interface, and renaming
any of them changes it. A test in package `main` may rely on:

- **`readBuild`**, with `*debug.BuildInfo` values the test constructs:
  - every row of §1's table, and each bullet under it;
  - that a nil `info` gives `unknown`, `unknown`, `unknown` and the
    `goVersion` argument, or `unknown` when that is empty;
  - that a non-empty `info.GoVersion` wins over the `goVersion` argument;
  - that `vcs.modified` values other than exactly `true` and `false`, such as
    `TRUE`, `yes` or the empty string, give `unknown`;
  - that `dirty` is `true` when `vcs.modified` is `true` and the version has
    no `+dirty` suffix, and `false` when it is `false` and the version has
    one, with the version unchanged in both;
  - that a setting present with an empty value counts as missing.
  A test does not construct two settings with the same key.
- **`build.String`**, with `build` values the test constructs directly, the
  empty string included: the exact line §2 gives, with the encoding rule
  applied to each value. In particular, the first and third examples of §2
  are exact; a value containing a space, `=`, `"`, a tab or a byte above
  `0x7E` is written as `strconv.Quote` writes it; `(devel)`, `+dirty`, `-`,
  `.`, `:`, `/` and `\` need no quoting; and the line ends without a newline.
- **`logBuild`**, with a `*slog.Logger` over a handler the test supplies:
  one record, at `slog.LevelInfo`, with message `starting`, and exactly the
  four attributes of §4, in order, each of kind `slog.KindString`. And, over
  `slog.NewTextHandler` writing to a buffer, for a `build` whose values hold
  only bytes from `0x00` to `0x7E`, whether they need quoting or not: the
  output is one line that ends with
  ` msg=starting `, then `strings.TrimPrefix(b.String(), "strata ")`, then a
  newline.
- **`currentBuild`**, in the test binary itself: that `goVersion` equals
  `runtime.Version()`, that `dirty` is one of `true`, `false` and `unknown`,
  and that no field is empty. Nothing else about it: a `go test` binary has
  no VCS settings and its `Main.Version` is not this ADR's to pin.

What a test cannot show is left to review and to a run of the binary by the
session: that `run` reads `-version` before it builds the logger or judges
any other flag, and writes to standard output only, with status 0 (§3); that
`run` calls `logBuild` with `currentBuild()` first after it builds the logger
(§4); the help and usage text (§3); and, from a real `go build` inside the
checkout, that a clean tree prints `dirty=false` with the commit
`git rev-parse HEAD` names, and that a tree with an uncommitted change prints
`dirty=true` and a version ending in `+dirty`.

## Assumptions

Each is my judgement, not something #12, the owner or an earlier ADR
required, except where it says so.

1. **One line of `key=value` pairs.** #12 asks for the version, the commit
   and the Go version, and for "the same line" in the log. Pairs in slog's
   text form make the `-version` line and the log record read alike (§4), are
   greppable, and keep each field findable when another is missing. A
   free-form line such as `strata v0.1.0 (0123abc, dirty) go1.27.1` reads
   more naturally but changes shape with every missing field.
2. **The full commit, not a short one.** It is unambiguous and is what
   `git rev-parse HEAD` prints for comparison. A pseudo-version already
   carries a 12-character prefix of it.
3. **`unknown` for a missing value, and `(devel)` passed through.** A field
   is never left out or empty, so the line has one shape. `(devel)` is what
   Go recorded and what `go version -m` shows for the same binary, so
   rewriting it would make the two disagree.
4. **`dirty` has three values,** and comes only from `vcs.modified`. Without
   VCS information nothing says whether the tree was clean, and `false` would
   claim it was.
5. **Neither the platform nor the commit time is reported.** #12 names three
   fields. `GOOS` and `GOARCH` matter here, since the mount options differ by
   platform (ADR 0015 §2), and `vcs.time` dates a build; either can be added
   as another pair later without breaking the line's form (*What this does
   not decide*).
6. **The word `strata` is literal,** not `os.Args[0]`, so a renamed binary
   prints the same line.
7. **`-version` exits before anything else and ignores every other flag,**
   with status 0, on standard output. That is the convention of `go version`
   and of most tools, and it lets a script run `strata -version` on any host
   without a bucket. Standard output, because the line is the output asked
   for, as `-check`'s report is.
8. **The startup record comes first,** before `-bucket` is checked and before
   the other flags' values are judged, so even a refused run's log names its
   build. The cost is that a bare `strata` logs the record before its usage
   text. Its message is `starting`, in the style of the existing `clean
   shutdown` and `shutting down, committing`.
9. **`dirty` is a string attribute,** not a bool, because it has a third
   value.
10. **No linker-flag override.** The owner's decision 2 rules out ldflags as
    the source. I have not added one as a fallback either: a build without
    VCS information says `unknown` honestly, and a release built from a
    tagged checkout needs nothing more.
11. **Status Accepted on creation.** The owner decided the source of the
    version (decision 2) and that #12 is in the first release's scope. The
    format, the flag's behaviour and the record are interface decisions,
    which are the architect's; they are listed here so they can be pushed
    back on one by one.
12. **Read, not run.** I verified Go's behaviour from its documentation and
    source (*Sources*); I built and ran nothing.

## Alternatives considered

- **A version constant kept by hand, or set by `-ldflags -X`.** Ruled out by
  the owner (decision 2), and a constant goes stale.
- **Printing `debug.BuildInfo.String()`.** It is complete but runs to many
  lines, including every build setting, and is not "the same line" in a log.
  `go version -m` already gives it to anyone who wants it.
- **`-v` or `-V`.** `-v` is already verbose logging. A second flag spelling
  adds nothing, and the `flag` package already accepts `--version`. ADR 0049 §2
  since adds `-V`.
- **A `version` subcommand.** strata has no subcommands, and `-check`, the
  other mode that exits, is a flag.
- **Inferring `dirty` from a `+dirty` suffix.** Redundant where both exist,
  since Go sets both from one status, and wrong where `Main.Version` was
  given otherwise.

## Consequences

- A process on a host can be identified with `strata -version` from the same
  binary, and any log names its build in its first record.
- A build from a modified tree says `dirty=true`, and, on Go 1.24 and later,
  its version ends in `+dirty`.
- The information is not secret: `go version -m` prints it from any Go
  binary, and the repository is the source. Logging it adds nothing an
  attacker who can read the binary did not have.
- A release is identified by its tag only when built from a checkout at that
  tag. A build from a shallow clone or a source archive may report a
  pseudo-version, `(devel)` or `unknown`; I have not verified what Go does
  with a shallow clone.
- The line's form is now something people and scripts read. A new field is a
  new pair, which leaves the existing pairs alone; renaming or removing one
  is a change worth a `CHANGES` entry.

## What this does not decide

- **The platform and the commit time** (Assumption 5).
- **How release binaries are built and published,** including whether any
  are attached to the GitHub release (the owner's decision 3) and whether a
  release build should refuse to proceed from a dirty tree.
- **A version in the bucket,** such as the writer recording its build next
  to `snapshotVersion`. #12 cites the format's version as the pattern, not as
  something to change.
- **An NFS-visible version,** through a file or an RPC. Nothing asks for it.

## Sources

Fetched on 2026-12-07 through a tool that summarises what it fetches, asked
for verbatim text. Each was fetched once.

- Go 1.24 release notes, *Go command*: <https://go.dev/doc/go1.24>. "The `go
  build` command now sets the main module's version in the compiled binary
  based on the version control system tag and/or commit. A `+dirty` suffix
  will be appended if there are uncommitted changes. Use the `-buildvcs=false`
  flag to omit version control information from the binary." (*Context*)
- Go, package `runtime/debug`: <https://pkg.go.dev/runtime/debug>. The
  `BuildInfo` fields, and the defined setting keys: `vcs.revision`, "the
  revision identifier for the current commit or checkout"; `vcs.time`, "the
  modification time associated with vcs.revision, in RFC3339 format";
  `vcs.modified`, "true or false indicating whether the source tree had local
  modifications". (*Context*; §1)
- Go, `runtime/debug/mod.go`: <https://go.dev/src/runtime/debug/mod.go>.
  `ReadBuildInfo` returns `nil, false` when the embedded data is shorter than
  32 bytes or does not parse, and otherwise sets `bi.GoVersion =
  runtime.Version()`. (*Context*; §1)
- Go, `cmd/go/internal/load/pkg.go`:
  <https://go.dev/src/cmd/go/internal/load/pkg.go>. In `setBuildInfo`, "Add
  VCS status if all conditions are true: -buildvcs is enabled. p is a
  non-test contained within a main module ..."; `info.Main.Version = vers`,
  with `+dirty` appended when `st.Uncommitted`; and `appendSetting` of `vcs`,
  `vcs.revision`, `vcs.time` and `vcs.modified`, the last from
  `strconv.FormatBool(st.Uncommitted)`. The page was read in two parts.
  (*Context*; §6)
- Go, the `go` command: <https://pkg.go.dev/cmd/go>, on `-buildvcs`: the
  default is `auto`, which stamps "if the main package, the main module
  containing it, and the current directory are all in the same repository".
  Only the first 100,000 characters of the page were read. (*Context*)
- Go toolchains: <https://go.dev/doc/toolchain>. "The `go` line declares the
  minimum required Go version for using the module or workspace." "Go 1.21
  changed the `go` line to be a mandatory requirement instead." (*Context*)
- Go, `log/slog`'s text handler: <https://go.dev/src/log/slog/text_handler.go>.
  `needsQuoting` returns true for the empty string; for a byte below `0x80`
  when it is not `\` and is a space, `=`, or not in `safeSet`; and for a rune
  at or above `0x80` that is invalid, a space or not printable. The handler's
  doc comment says values are quoted with `strconv.Quote` when they contain
  "Unicode space characters, non-printing characters, '"' or '='". (§2, §4)
- Go, `log/slog`'s JSON handler, which defines `safeSet`:
  <https://go.dev/src/log/slog/json_handler.go>. "All values are true except
  for the ASCII control characters (0-31), the double quote ("), and the
  backslash character ("\")." The table sets `'\u007f'` true, which is why the
  text handler writes `0x7F` unquoted and §2's rule does not. (§2)
- Go, package `flag`: <https://pkg.go.dev/flag>. "One or two dashes may be
  used; they are equivalent." Under `ExitOnError`, a parse error exits with
  status 2. (§3)
