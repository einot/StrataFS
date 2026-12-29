# 0049. A long flag takes two dashes, and a one-letter flag takes one

**Status:** Accepted
**Date:** 2026-12-13
**Revised:** 2026-12-29 — for ADR 0076, which replaces one example of §4. An `--endpoint` that
is not a URL is now refused with status 2, before anything is opened. So is a flag for the
store with a local directory. The rules, the letters and the texts of §3 did not change.
**Issue:** #217

## Context

`cmd/strata` uses Go's `flag` package, which takes one or two dashes for every
flag and gives a flag one name. Most command-line tools use another convention:
`-b` is a letter and `--bucket` is a word.

**The owner decided**, on 2026-12-13:

- A long flag takes two dashes, and a one-letter flag takes one.
- The old form, a long flag with one dash, stops working. That is a breaking
  change, and it is acceptable.
- The error names the right form, for example
  `unknown flag -bucket; did you mean --bucket?`.

**The owner decided one thing more** on the same day, after the review. The
question was whether strata should refuse a too small `--chunk-size` before it
creates anything. The answer was "Yes, refuse early". The owner knew that this
replaces ADR 0008 Assumption 4, which they had approved on 2026-10-02, and that
`cmd/strata` and `blobfs.New` would share one number.

**The session proposed** the letters of §2 and the flag `--verbose`, and left the
other points to this ADR. They are my decisions, and *Assumptions* lists them.

**Two facts shape the design**, read at `8788dc8`:

- **The old form can be read as letters.** Under the usual rules `-bucket` means
  `-b` with the value `ucket`, and `-read-only` begins with `-r -e`. A writable
  strata creates a missing local directory. So a command line in the old form
  could create a filesystem in a directory `ucket`.
- **An ignored argument is dangerous.** Go's parser stops at the first word that
  is not a flag, and `run` does not look at what is left. So
  `strata -bucket B x -read-only` mounts without `-read-only`.

## Decision

This ADR sets how the command line is read, for the mount and for every command
of ADR 0046. Older ADRs write each flag with one dash. Their text stays as the
record: read `-bucket` there as `--bucket`.

### 1. The rules

- **A long flag** is `--NAME`. Names are not abbreviated.
- **A one-letter flag** is `-L`.
- **A value** is the next argument or, for a long flag, what follows `=`:
  `--bucket X`, `--bucket=X`, `-b X`. The first `=` ends the name.
- **A letter takes no value in the same argument.** `-bX` and `-b=X` are refused.
- **A value that begins with `-`** is taken from the next argument only if a digit
  follows the dash, as in `--snapshot-retention -1`, or if it is `-` alone. Any
  other needs `=`, as in `--bucket=-odd-name`.
- **A flag that is on or off** takes no next argument. `--read-only` turns it on,
  and `--verify-chunks=false` turns it off. There is no `--no-` form. Go's other
  spellings of a boolean, such as `0` and `F`, still work after `=`.
- **Letters can be joined** behind one dash: `-rv`. Only the last one may take a
  value: `-rb X`.
- **An empty value is refused** for every flag.
- **A repeated flag** is allowed, and the last value counts.
- **`--`** ends the flags. Any argument after it is refused.
- **Any argument that is not a flag is refused**, `-` alone and the empty argument
  included. This holds before and after the flags.
- **Arguments are read from left to right**, and the first fault is reported.

### 2. The letters

| Letter | Long flag |
|---|---|
| `-b` | `--bucket` |
| `-e` | `--endpoint` |
| `-h` | `--help` |
| `-l` | `--listen` |
| `-r` | `--read-only` |
| `-v` | `--verbose` |
| `-V` | `--version` |

`--verbose` and `--help` are new as flags that strata defines. The letters are one
table for all command lines, so a letter never has two meanings. A command line
knows a letter only if it has the long flag.

### 3. The error texts

`main` prints `strata: ` before each. *ARG* is the argument as given, quoted by
`%q`. A flag name is printed without quotes when strata knows it, and then
without its value.

| Case | Example | Text |
|---|---|---|
| One dash, long name | `-bucket X`, `-bucket=X` | `unknown flag -bucket; did you mean --bucket?` |
| Two dashes, a letter | `--b X` | `unknown flag --b; did you mean -b?` |
| Unknown long flag | `--foo=1` | `unknown flag "--foo"` |
| Unknown letter | `-x` | `unknown flag "-x"` |
| Several characters, and one of them is not a letter flag | `-foo`, `-rx` | `unknown flag "-foo": a long flag takes two dashes` |
| A letter with its value in the same argument | `-bX`, `-b=X`, `-buckt` | `unknown flag "-bX": -b takes its value as the next argument, and a long flag takes two dashes` |
| No value | `--bucket` at the end | `--bucket needs a value` |
| The next argument begins with `-` and is refused as a value | `--bucket --read-only` | `--bucket needs a value, but the next argument is "--read-only": write --bucket=VALUE for a value that begins with -` |
| Empty value | `--listen ""`, `--listen=` | `--listen has an empty value` |
| A value of the wrong kind | `--chunk-size x` | `invalid value "x" for --chunk-size: parse error` |
| Not a flag | `x` | `unexpected argument "x": strata takes only flags` |

- The row *Unknown long flag* prints only the two dashes and the name, not *ARG*.
  So `--=x` gives `unknown flag "--"`, and `---bucket` gives
  `unknown flag "---bucket"`.
- The row *Unknown letter* is for one dash and one character, in ASCII or not. So
  `-=` gives `unknown flag "-="`, and `-Ţ` gives `unknown flag "-Ţ"`.
- In the row *A value of the wrong kind*, the text after the last colon is that of
  the error that Go's `flag.Value` returns. A number that does not fit gives
  `value out of range`.
- Where a letter was given, the texts name the letter, as in `-b needs a value`.
  The advice about `=` names the long flag.
- For an argument of one dash, the long name is looked for first. Then the
  characters are read from the left, and the first one that cannot stand where it
  is decides between the two rows on several characters.

The checks that `run` makes itself keep their texts, with two dashes for each
flag. The missing bucket is `--bucket is required`. A `--chunk-size` of 1 to 3 has
a new text (§4).

### 4. Help, version and the exit status

| Status | When |
|---|---|
| 0 | The run succeeded, or `--help` or `--version` was printed |
| 1 | strata failed: the store, the filesystem, the network or a required check |
| 2 | The command line is wrong |

**Status 2 covers every command line that strata refuses before it opens the
bucket**: each row of §3, a missing `--bucket`, and each refusal of ADRs 0008,
0009, 0010 and 0036 that looks only at the flags. Those refusals exited with 1.
So status 2 also says that nothing was touched.

**A `--chunk-size` of 1 to 3 is now one of these refusals.** Before, `blobfs.New`
refused it, after strata had opened the bucket and perhaps created a local
directory, and `--check` ignored it. Now `chunkSizeBytes` returns 0 and an error
for a count that is not 0 and is less than `blobfs.MinChunkSize` in bytes. It
makes this check after the range check of ADR 0008 §2. The text is:

```text
--chunk-size 1 is too small: give at least 4 KiB, or 0 for the default
```

The 4 comes from the constant (§6). 0 still selects the default, 1 MiB.

**A fault that strata finds later gives 1**, also when the value of a flag is the
cause. Examples of such values are:

- An `--endpoint` that is not a URL. The S3 client refuses it. Since ADR 0076 §3, the command
  line is judged for this before anything is opened, and the status is 2. A `--region` that
  makes no address of a server still gives 1.
- A `--listen` address that strata cannot listen on. By then, strata may have
  created the local directory and the filesystem.

A missing local directory under `--read-only`, or a missing credential, still
gives 1. Neither is a fault of the command line alone.

**After a refused command line** strata prints the error and one line more, on
standard error. It does not print the whole help, which would push the error out
of sight:

```text
strata: unknown flag -bucket; did you mean --bucket?
Run "strata --help" to list the flags.
```

**`--help`** prints the help on standard output and exits 0. It acts as soon as it
is read, so nothing after it is looked at, and a fault before it is reported
instead. The letter `h` does the same among joined letters. So `-hx`, `-hb=X` and
`-h=false` print the help, and `-xh` is refused. `--help=false` asks for no help,
and strata reads on.

**`--version`** does what ADR 0035 §3 says, after the whole command line has been
read. It ignores the other flags, but a fault in any argument is refused first.

### 5. The help layout

Each flag takes two lines, sorted by long name:

```text
strata - an S3-backed filesystem served over loopback NFSv3

(what strata is, unchanged)

Usage:
  strata --bucket BUCKET [flags]
  strata --version

Examples:
  (as before, with two dashes)

Flags:
A long flag takes two dashes and a one-letter flag takes one. Give a value as
--flag VALUE or --flag=VALUE, or as -f VALUE.

      --allow-root
        honour a client's claim to be uid or gid 0 ...
  -b, --bucket BUCKET
        bucket holding the filesystem: s3://BUCKET, with no key prefix, or a local directory path
      --cache MiB
        chunk cache size in MiB (default 256)
```

- The first line is two spaces, then the letter as `-b,` or three spaces, then
  a space, the long flag, and the name of its value if it takes one.
- The second line is eight spaces, the description, and ` (default D)` unless the
  default is empty or `false`. *D* is the flag's `DefValue`, without quotes, as in
  `(default us-east-1)`.
- `flag.UnquoteUsage` gives the value's name and the description. So the name is
  set by back quotes in the description.

### 6. Where the code lives

The parser is a new file, `cmd/strata/flags.go`:

```go
// flagLetters gives each one-letter flag its long name.
var flagLetters map[byte]string

// usageError says that the command line is wrong.
type usageError struct{ err error }

func (e usageError) Error() string // the text of err
func (e usageError) Unwrap() error // err

// parseFlags reads args into fs. It returns nil, flag.ErrHelp when help was
// asked for, or a usageError. It prints nothing.
func parseFlags(fs *flag.FlagSet, args []string) error

// writeFlags writes the two lines of each flag of fs.
func writeFlags(w io.Writer, fs *flag.FlagSet) error
```

`main.go` gets an entry point that a test can call:

```go
// runMain runs strata with args, which leave out the program's name, and
// returns the exit status.
func runMain(args []string, stdout, stderr io.Writer) int

func run(args []string, stdout, stderr io.Writer) error
```

`internal/blobfs` exports the least chunk size, so that the number stands in one
place. `New` uses it, and what `New` refuses and its error text do not change:

```go
// MinChunkSize is the least chunk size, in bytes, that New accepts.
const MinChunkSize = 4096
```

- **`parseFlags` builds on `flag.FlagSet`** for the flags' types, values and
  defaults. It finds a flag with `Lookup`, knows a boolean by its `IsBoolFlag`
  method, and sets a value with `Set`. It never calls `FlagSet.Parse`, which
  would take one dash and has texts of its own.
- **`help` is an ordinary boolean in the `FlagSet`**, so that the help lists it.
  `parseFlags` returns `flag.ErrHelp` when it has set it to true.
- **No `FlagSet` defines a one-letter name.** The letters are in `flagLetters`.
- **`runMain` makes the exit status**: 2 if `errors.As` finds a `usageError`, 1
  for any other error, and 0 for nil.
- **An own package is not needed.** Only `cmd/strata` reads a command line.

**The state rule does not reach this.** The parser reads a list once, from left to
right, and keeps no named state. **The policy rule does not either.** It judges
whether a command line is well formed, as ADR 0036 §6 says of `-bucket`. No
exemption is needed.

**No traced symbol moves.** `main` still calls `run` and exits, and `run` from
`blobfs.New` on is unchanged. So the rows of `docs/tla/trace.tsv` stand.

### 7. Testing

- **`parseFlags`** over a `FlagSet` that the test makes: every rule of §1, with
  the values set, and every row of §3, with the exact text.
- **`writeFlags`** over such a `FlagSet`: the exact lines of §5.
- **`runMain`**: the status, what is on each stream, and that a refused command
  line creates no local directory. Every flag that strata had is refused with one
  dash and accepted with two.
- **`chunkSizeBytes`**: 1 to 3 give 0 and the exact text of §4. 0 and 4 convert as
  before.

A test that a refused command line creates nothing gives `--check` with it. Then
a build that does not refuse ends by itself, where a mount would serve forever.

## Assumptions

Each is my judgement. The owner's decisions and the session's proposals are in
*Context*.

1. **No value in the same argument as a letter.** POSIX and GNU allow `-bX`. But
   `-bucket` would then be ambiguous, and a misspelt `-buckt` would name a
   directory `uckt`.
2. **Letters can be joined**, as POSIX Guideline 5 says. No long flag of strata
   consists of letters that can be joined, and a long name is looked for first.
3. **A next argument that looks like a flag is refused as a value.** GNU takes it.
   With `B` unset in a shell, `--bucket $B --read-only` would mount a new,
   writable filesystem in a directory `--read-only`.
4. **An empty value is refused.** No flag has a use for one. An empty `--listen`
   would serve on every interface, and an empty `--endpoint` would send the
   requests to AWS.
5. **`=false`, and no `--no-` form.** It works today, and one way is enough. Only
   `--verify-chunks` is on by default.
6. **The last value counts.** GNU tools do the same, and `scripts/demo.sh` relies
   on it: it passes its own arguments after the flags that it sets.
7. **Abbreviations are refused**, where GNU accepts them. A new flag could make an
   abbreviation in a script ambiguous.
8. **Status 2 for a command line refused before the bucket is opened.** The other
   choice was to keep 1 for `run`'s own checks. Then `strata --bucket s3://b/p`
   would give 1 and the same fault in a command of ADR 0046 would give 2. This
   replaces status 1 in ADR 0008 Assumption 8, which the owner approved on
   2026-10-02. On 2026-12-13 the session told the owner so, and that it goes ahead
   unless they object. The owner did not object, but gave no answer on this point.
   So this is not recorded as the owner's decision.
9. **Help on standard output**, as the GNU standards ask, so that it can be piped.
   The old help went to standard error.
10. **A stray argument is refused by this ADR**, and not only with the commands of
    ADR 0046. The parser has to do something with one, and to ignore it is the
    danger that *Context* names.
11. **The wording of the texts**, except the owner's example, and the layout.
12. **`h` acts among joined letters** (§4). This is the session's ruling, after the
    review. The other choice was to refuse `-hx` as `-rx` is refused. Someone who
    types `-h` wants the help, and to print it changes nothing.
13. **How a `--chunk-size` of 1 to 3 is refused** (§4, §6). The owner decided that
    it is refused early, and knew that the number is shared. My choices are the
    text, the name `MinChunkSize`, and that the check is in `chunkSizeBytes`. So
    `--check` refuses the value too, as it refuses one out of range. `blobfs.New`
    keeps its own check, because it protects every caller.

## Alternatives considered

- **Go's `flag` with a check of the dashes in front.** `FlagSet.Parse` would still
  need each letter defined as a second flag, would not join letters, and would
  stop at a stray word. The check would have to know which arguments are values,
  which is most of a parser.
- **A parser with its own flag types.** More code, and Go's conversions and
  defaults are right.
- **A module such as `pflag`.** strata takes no dependency without the owner's
  decision. It would also accept `-bucket` as `-b ucket`.
- **A time in which both forms work.** The owner decided that the old form stops.
- **`--no-verify-chunks`** beside `=false`, or in its place. Two ways to say one
  thing, or one more breaking change.
- **An internal package.** It would have one user.

## Consequences

- BREAKING: every command line with a long flag and one dash is refused, also
  `-version` in a script that looks up a build. v0.1.1 takes two dashes already, so
  a script can be changed before the upgrade.
- BREAKING: a stray word, an empty value and a value that looks like a flag are
  refused. Each was ignored or accepted before.
- BREAKING: a script that looks for status 1 after a command line that §4 gives
  status 2 finds 2.
- BREAKING: `--check` with a `--chunk-size` of 1 to 3 is refused, where before it
  ignored the value. A mount with such a value failed before too.
- A joined or misspelt letter never names a bucket.
- Someone who is used to `-bX` is refused, and the error says what to write.
- A new flag with a letter is one row in `flagLetters`. A new long flag must not
  consist of letters that can be joined.

**Parts of earlier ADRs that this replaces:**

| ADR | Part |
|---|---|
| 0008 §5 and Assumption 8, 0009 §3, 0010 §5, 0036 §4 | The exit status 1 of a refused command line, and that only the error is printed |
| 0008 §2, §5, §6 and Assumptions 4 and 10 | That 1 to 3 KiB are left to `New`, that the error does not state the least chunk size, and that nothing in `internal/` changes |
| 0035 §3 | That `--version` and `-version` are the same, and what a fault in another flag prints |
| 0035, *Alternatives considered* | That there is no `-V` |
| 0043 §3 | The two log records that name `-allow-root` now name `--allow-root` |

## What this does not decide

- **The commands** `info`, `snapshots` and `verify`, and how the first argument
  selects one (ADR 0046).
- **Flags from the environment or a file.**
- **Shell completion and a manual page.**

## Sources

Fetched on 2026-12-13 through a tool that summarises what it fetches and quotes
in short pieces.

- POSIX.1-2024, *Utility Conventions*:
  <https://pubs.opengroup.org/onlinepubs/9799919799/basedefs/V1_chap12.html>.
  Guideline 5: "One or more options without option-arguments, followed by at most
  one option that takes an option-argument, should be accepted when grouped behind
  one '-' delimiter." Guideline 10: the first `--` ends the options. Guideline 11:
  a repeated option is "interpreted in the order specified on the command line".
  Section 12.1 item 2.a: "a conforming implementation shall also permit" an option
  and its argument "in the same argument string". §1 departs from that
  (Assumption 1).
- GNU C Library manual, *Argument Syntax*:
  <https://www.sourceware.org/glibc/manual/2.42/html_node/Argument-Syntax.html>.
  Long options are `--` and a name, take a value as `--name=value`, and "Users can
  abbreviate the option names as long as the abbreviations are unique." A single
  hyphen is an ordinary argument. Options may "appear multiple times".
- GNU Coding Standards, *Command-Line Interfaces*. The server refused each fetch,
  so this is secondhand, from a web search's summary: `--help` prints "on standard
  output and exits successfully", and a usage error goes to standard error with one
  line that points to `--help`.
- Go, package `flag`: <https://pkg.go.dev/flag>, and its source in Go 1.27.4.
  "One or two dashes may be used; they are equivalent." "Flag parsing stops just
  before the first non-flag argument". `ExitOnError` exits with status 2. `Set`
  returns the error of the flag's `Value` unchanged, and `VisitAll` goes in
  lexicographical order.
- ADRs 0008 to 0010, 0035, 0036, 0043, 0045 and 0046, and `cmd/strata` and
  `scripts/` at `8788dc8`.
