# strata-measure

`strata-measure` measures an S3 endpoint for strata's block layer. It is built from
this repository and is **not released**. `CHANGES` and the README do not name it.

ADR 0063 §13 is the decision behind it. By the owner's decision O2 of 2026-12-21, the
probes of §13 live in this program and not in `strata admin test-store`, which was
`strata --check` up to v0.2.3. This document specifies the
program in full: its command line, its output, and the package that does the work.

The swap probe is not part of §13. It measures the time of a conditional `PUT`, on which
the consistency point of ADR 0068 rests.

The Go signatures, the formats and the texts in code blocks are exact. A worker
reproduces them and reports a problem with one, and does not change it.

## 1. What the program does

- It has three probes, and runs them with strata's own S3 client and signer,
  `internal/store`.
- The **latency probe** times single requests, one at a time.
- The **throughput probe** times many requests at once.
- The **swap probe** times a conditional `PUT`, alone and after a few uploads at once. It
  runs only with `--probe swap`.
- It prints a table for each probe that it runs. After the latency probe, it prints a line
  that judges the owner's rule O4.
- It writes only under `strata-measure/`, and it deletes nothing.
- It refuses a bucket that holds any key outside `strata-measure/`.

Each run judges one store. The owner compares a run on ECS with a run on AWS. The
program does not measure M4, the duplicate fraction, and it sets no default of §13.

CI builds, vets and tests the program through `./...`. CI does not run it against a
store.

## 2. Where the code lives

| Path | What it holds |
|---|---|
| `internal/measure/` | The probes, the start check, the output writers, and `ProcessCPU` |
| `cmd/strata-measure/` | `main` and `run`: the command line, the store opener, the header |

`internal/measure` holds everything that a test can check without a network, a clock wait
or gigabytes of traffic. `cmd/strata-measure` is thin.

The package doc comment of `internal/measure` and the file doc comment of each non-test
file in `cmd/strata-measure` carry this Spec line:

```go
// Spec: docs/strata-measure.md;
// docs/adr/0063-the-block-layer-checks-every-fetch-bounds-what-it-holds-and-decides-every-upload.md §13
```

**Go.** The code uses only the standard library, and only APIs that exist in Go 1.24.
CI's `gomod` job builds with go.mod's version, which is 1.24. So `sync.WaitGroup.Go` is
not available.

**No state machine and no policy.** The program keeps counters and runs in a fixed
order. It has no named state, so neither `internal/fsm` nor `internal/policy` applies.
A stop signal for the workers is a `context.Context` or a counter. The held ETag of §7.7
is a value and not a named state: every step of the probe is legal for every value of it.

## 3. The command line

### 3.1 The flags

| Letter | Long flag | Value | Default |
|---|---|---|---|
| `-b` | `--bucket` | `s3://BUCKET`, required | none |
| `-e` | `--endpoint` | `URL` | AWS for the region |
| | `--region` | `REGION` | `us-east-1` |
| | `--path-style` | on or off | off |
| | `--probe` | `latency`, `throughput`, `swap` or `all` | `all` |
| `-h` | `--help` | on or off | off |

- The credentials come from the environment: `AWS_ACCESS_KEY_ID`, `AWS_SECRET_ACCESS_KEY`
  and `AWS_SESSION_TOKEN`.
- The sizes, counts and times are not flags, so that runs on two stores can be compared.
  ADR 0063 §13 fixes those of the latency and throughput probes, and §6 fixes those of the
  swap probe. Tests change them through `measure.Plan`.
- `--probe latency` runs only the latency probe. `--probe throughput` runs only the
  throughput probe. `--probe swap` runs only the swap probe.
- `--probe all` runs the latency probe and the throughput probe, and not the swap probe. So
  a run with `all` can be compared with an older one.

### 3.2 How the arguments are read

The rules are those of ADR 0049 §1. The program knows the letters `b`, `e` and `h`,
because ADR 0049 §2 gives a command line a letter only if it has the long flag.

- **A long flag** is `--NAME`. A name is not abbreviated.
- **A one-letter flag** is `-L`.
- **A value** is the next argument or, for a long flag, what follows `=`. Examples are
  `--bucket X`, `--bucket=X` and `-b X`. The first `=` ends the name.
- **A letter takes no value in the same argument.** `-bX` and `-b=X` are refused.
- **A value that begins with `-`** is taken from the next argument only in two cases:
  a digit follows the dash, or the value is `-` alone. Any other needs `=`, as in
  `--bucket=-odd`.
- **A flag that is on or off** takes no next argument. `--path-style` turns it on, and
  `--path-style=false` turns it off. After `=`, every spelling that
  `strconv.ParseBool` accepts works: `1`, `t`, `T`, `TRUE`, `true`, `True`, `0`, `f`,
  `F`, `FALSE`, `false` and `False`. There is no `--no-` form.
- **Letters can be joined** behind one dash. Only the last one may take a value.
- **An empty value is refused** for every flag.
- **A repeated flag** is allowed, and the last value counts.
- **`--`** ends the flags. Any argument after it is refused.
- **Any argument that is not a flag is refused.** This includes `-` alone and the empty
  argument.
- **The arguments are read from left to right.** The first fault is the one reported.
- **For an argument with one dash**, the long name is looked for first. The name ends at
  the first `=`. Then the characters are read from the left. The first one that cannot
  stand where it is decides which text of §3.3 applies.
- **Help acts as soon as it is read.** `--help`, `--help=true` and `-h` print the help.
  Nothing after them is looked at, and a fault before them is reported instead. The
  letter `h` does the same among joined letters, so `-hx`, `-hb=X` and `-h=false` print
  the help. `-xh` is refused. `--help=false` asks for no help, and the reading goes on.

An implementation can build on `flag.FlagSet`, as `cmd/strata/flags.go` does, with a
`FlagSet` named `strata-measure`. That gives the texts of §3.3 for a value of the wrong
kind. The parser is a copy and is not shared, because `cmd/strata/flags.go` is in
package `main` and depends on that package's globals.

### 3.3 The error texts

The table follows ADR 0049 §3. *ARG* is the argument as given, quoted by `%q`. A known
flag's name is printed without quotes and without its value. Where a letter was given,
the texts name the letter. The advice about `=` names the long flag.

| Case | Example | Text |
|---|---|---|
| One dash, long name | `-bucket X`, `-bucket=X`, `-path-style` | `unknown flag -bucket; did you mean --bucket?` |
| Two dashes, a letter | `--b X`, `--b=X` | `unknown flag --b; did you mean -b?` |
| Unknown long flag | `--foo=1` | `unknown flag "--foo"` |
| Unknown letter | `-x`, `-r` | `unknown flag "-x"` |
| Several characters, and one of them is not a letter flag | `-foo`, `-xh` | `unknown flag "-foo": a long flag takes two dashes` |
| A letter with its value in the same argument | `-bX`, `-b=X`, `-buckt`, `-bh` | `unknown flag "-bX": -b takes its value as the next argument, and a long flag takes two dashes` |
| No value | `--bucket` at the end | `--bucket needs a value` |
| The next argument begins with `-` and is refused as a value | `--bucket --probe` | `--bucket needs a value, but the next argument is "--probe": write --bucket=VALUE for a value that begins with -` |
| Empty value | `--region ""`, `--region=` | `--region has an empty value` |
| An on or off value of the wrong kind | `--path-style=x` | `invalid value "x" for --path-style: parse error` |
| A probe that is not one of the four | `--probe x` | `invalid value "x" for --probe: give latency, throughput, swap or all` |
| Not a flag | `x` | `unexpected argument "x": strata-measure takes only flags` |

- The row *Unknown long flag* prints only the two dashes and the name, never *ARG*. So
  `--=x` gives `unknown flag "--"`, and `---bucket` gives `unknown flag "---bucket"`.
- The row *Unknown letter* is for one dash and one character, in ASCII or not. So `-=`
  gives `unknown flag "-="`, and `-Ţ` gives `unknown flag "-Ţ"`.
- With a letter, the texts name the letter. Examples are `-b needs a value` and
  `-e has an empty value`. The advice about `=` still names the long flag:
  `-b needs a value, but the next argument is "-e": write --bucket=VALUE for a value that begins with -`.
- In the two rows on a value of the wrong kind, the text after the last colon is that of
  the error that the flag's `flag.Value` returns. Go's boolean value returns
  `parse error`.

### 3.4 The checks after the flags

If the help was not asked for, the program makes these checks in this order. Each
failure is a usage error. `"<v>"` is the value through `strconv.Quote`.

| Check | Text |
|---|---|
| No `--bucket` | `--bucket is required` |
| `--bucket` does not begin with `s3://` | `--bucket "<v>" is not s3://BUCKET: strata-measure measures an S3 endpoint` |
| Nothing follows `s3://` | `--bucket "<v>" has no bucket name` |
| A `/` follows the name | `--bucket "<v>" names something after the bucket: give s3://BUCKET alone` |
| `--endpoint` holds `@` | `--endpoint holds "@": strata-measure takes no user name or password in the URL, only credentials in the environment` |
| `--endpoint` is not of the form `http://HOST[:PORT]` or `https://HOST[:PORT]` | `--endpoint is not of the form http://HOST[:PORT] or https://HOST[:PORT]` |

The second endpoint check refuses a value if any of these holds:

- `url.Parse` returns an error;
- the scheme that `url.Parse` gives is not `http` or `https`;
- `Opaque` is not empty, or `Host` is empty;
- `Path` is not empty and not `/`;
- the value holds `?` or `#`.

The check for `@` comes first. So a value with a user name or password is refused by a
text that does not repeat it, also when `url.Parse` would fail on it. Neither endpoint
text repeats the value. The check of the endpoint is skipped when no `--endpoint` is
given.

### 3.5 Where this departs from ADR 0049

There is none any more. ADR 0049 §4 gave strata status 1 for an `--endpoint` that is not
a URL, because the S3 client refused it after strata had started. `strata-measure` checks
the form of the endpoint itself, before it opens anything. So the refusal judges the
command line alone, and it gets status 2 as every other usage error. Since ADR 0076, strata
does the same.

`strata-measure` keeps its own check and its own texts. One value passes its check and not
that of ADR 0076 §2: an endpoint with a port and no host name, such as `https://:9000`.
`store.NewS3` refuses it, so the program then exits with status 1.

### 3.6 Usage errors and the exit status

A usage error writes this to standard error, and the program exits with status 2. It
opens nothing and writes nothing to standard output.

```text
"strata-measure: " + measure.Escape(msg) + "\n" + "Run \"strata-measure --help\" to list the flags.\n"
```

| Status | When |
|---|---|
| 0 | Every selected probe ran to the end and `ctx` did not end, or the help was printed |
| 1 | The credentials are missing, the store could not be opened, the bucket was refused, a listing or the output failed, or the run was interrupted, also during its last request |
| 2 | The command line is wrong |

A failed request is a measurement, not a fault. It is counted and shown, and the run goes
on. Status 0 says that every probe ran to the end, not that every request succeeded.

## 4. A run, from start to end

The entry point that a test calls is `run`:

```go
// run runs strata-measure with args, which leave out the program's name, and returns the
// exit status. main calls it with signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM),
// os.Getenv, os.Stdout, os.Stderr, an open that calls store.NewS3 (returning a nil
// interface on error), and measure.DefaultPlan().
func run(ctx context.Context, args []string, getenv func(string) string, stdout, stderr io.Writer,
	open func(store.S3Config) (measure.Store, error), plan measure.Plan) int
```

1. Read the arguments (§3.2 and §3.3).
2. If the help was asked for, write the help text (§9) to standard output and exit 0.
   Nothing is opened. If the write fails, exit 1 as the failures below do.
3. Make the checks of §3.4.
4. Read the credentials through `getenv`. If `AWS_ACCESS_KEY_ID` or
   `AWS_SECRET_ACCESS_KEY` is empty, fail with
   `AWS_ACCESS_KEY_ID and AWS_SECRET_ACCESS_KEY must be set`. `open` is not called.
5. Call `open(store.S3Config{Endpoint, Bucket, Region, Creds, PathStyle})`. `Endpoint` is
   the value as given, or empty when none was given. `Bucket` is the name without
   `s3://`. `Timeout` stays zero.
6. Call `measure.CheckBucket`. If it refuses the bucket, nothing is written to standard
   output.
7. Call `measure.NewRunPrefix(time.Now(), crypto/rand.Reader)`.
8. Write the header to standard output (§8.1).
9. Call `measure.Run` with the store, standard output, the prefix, the plan and the
   probes chosen. `Clock`, `Rand` and `CPU` are nil.
10. If `ctx` has ended, write
    `strata-measure: interrupted: the objects written so far stay in the bucket` and a
    newline to standard error, and exit 1.
11. If `Run` returned another error, fail with it.
12. Write `"\ndone in " + elapsed.Round(time.Second).String() + "\n"` to standard output,
    and exit 0. *elapsed* is the time since step 8.

A failure in step 2 or in steps 4 to 12 writes
`"strata-measure: " + measure.Escape(err.Error()) + "\n"` to standard error, and the
program exits 1. These are the failures:

- an error that the write of the help text returns, in step 2;
- the missing credentials of step 4, with the text given there;
- an error that `open` returns, with that error's text;
- an error that `CheckBucket` or `NewRunPrefix` returns;
- an error that a write to standard output returns, in step 8 or step 12;
- an error that `Run` returns, other than the end of `ctx` in step 10.

Step 10 comes before step 11. So if `ctx` has ended, the run is reported as interrupted,
whatever error `Run` returned, or if it returned none.

A failed request is not a failure of `run`. If only requests failed, `Run` returns a nil
error, and `run` exits 0 after the `done in` line.

Ctrl-C or SIGTERM cancels `ctx`. The rows and steps that are finished have already been
printed. §7.6 says which rows and steps are finished. If `ctx` ends during the last
request of the run, `run` still reports the run as interrupted, by step 10.

## 5. What no output holds

- **No output holds the value of `AWS_ACCESS_KEY_ID`, `AWS_SECRET_ACCESS_KEY` or
  `AWS_SESSION_TOKEN`.** The program never prints a value that it read through
  `getenv`. The store's errors redact what they send (ADR 0037).
- **No output repeats an `--endpoint` value that §3.4 refuses.**
- **Standard output holds the endpoint only after §3.4 has accepted it.** So the header
  never holds a user name, a password, a query or a fragment from the endpoint.
- **A usage error can repeat what was typed.** The texts of §3.3 and §3.4 that hold
  *ARG*, the next argument or `"<v>"` repeat it on standard error, as ADR 0049 §3 does.
  So a mistyped argument such as `-e=https://user:password@host` is repeated. Only the
  two endpoint texts never repeat their value. A usage error opens nothing and writes
  nothing to standard output.
- The guarantees of this section do not cover such an argument. The program cannot know
  which part of a malformed argument is a value.

## 6. The package internal/measure

```go
const RootPrefix = "strata-measure/"

// Store is all that the probes ask of a bucket. *store.S3 is one. It has no Delete.
type Store interface {
	Put(ctx context.Context, key string, data []byte) error
	Get(ctx context.Context, key string) ([]byte, error)
	Head(ctx context.Context, key string) (store.ObjectInfo, error)
	List(ctx context.Context, prefix, after string, max int) ([]store.ObjectInfo, error)
	// PutIfMatch writes only if the object's ETag is etag, or, for an empty etag, only if
	// there is no such object. It returns the new ETag.
	PutIfMatch(ctx context.Context, key string, data []byte, etag string) (string, error)
}

// Plan holds the sizes, counts and limits of the probes.
type Plan struct {
	LatencySizes    []int64       // bytes, in the order run
	Samples         int           // requests of each latency row
	ThroughputSizes []int64       // bytes, in the order run
	Parallel        []int         // requests at once, one step each, in the order run
	StepTime        time.Duration // a step starts no request after this
	StepBytes       int64         // a step starts no request that would pass this

	Swaps     int   // samples of each row of the swap probe
	SwapSize  int64 // bytes of the object that is swapped
	PointPuts []int // uploads at once before the swap, one row each, in the order run
	PointSize int64 // bytes of each of those uploads
}

// DefaultPlan returns ADR 0063 §13's plan: LatencySizes 4096, 65536, 1048576, 4194304;
// Samples 50; ThroughputSizes 65536, 1048576; Parallel 1, 2, 4, 8, 16, 32, 64, 128;
// StepTime 10s; StepBytes 536870912. For the swap probe, which §13 does not have, it gives
// Swaps 200; SwapSize 5100; PointPuts 1, 7; PointSize 65536.
func DefaultPlan() Plan

// Validate returns a non-nil error, naming the field, if: a value in LatencySizes or
// ThroughputSizes is below 1; Samples < 1; any Parallel < 1; StepTime <= 0; StepBytes is
// below the largest ThroughputSize; or a list that the latency or the throughput probe
// needs is empty, and that probe is selected. If ProbeSwap is selected, it does so also if
// Swaps, SwapSize, PointSize or any PointPuts is below 1. (Run calls it with the probes
// selected.)
func (p Plan) Validate(probes Probes) error

type Probes uint8

const (
	ProbeLatency Probes = 1 << iota
	ProbeThroughput
	ProbeSwap
	ProbeAll = ProbeLatency | ProbeThroughput
)

type Config struct {
	Store  Store
	Out    io.Writer
	Prefix string                       // the run's prefix from NewRunPrefix
	Plan   Plan
	Probes Probes
	Clock  func() time.Time             // nil: time.Now. May be called from many goroutines at once.
	Rand   io.Reader                    // nil: crypto/rand.Reader. Run reads the run key from it once.
	CPU    func() (time.Duration, bool) // nil: ProcessCPU. May be called from any goroutine.
}

// Row is one row of the latency probe or of the swap probe.
type Row struct {
	// Op is "put", "put-over", "head", "head-absent" or "get" in the latency probe, and
	// "swap" or "point-N" in the swap probe, with N in decimal.
	Op       string
	Size     int64
	OK       int
	Errors   int
	FirstErr string          // text of the first failure (§7.5), "" if none
	Samples  []time.Duration // the successful requests' or samples' times, in the order made
}

// Step is one step of the throughput probe.
type Step struct {
	Op       string // "put" or "get"
	Size     int64
	Parallel int
	OK       int
	Errors   int
	FirstErr string
	Elapsed  time.Duration // Clock at the step's end minus Clock at its start
	CPU      time.Duration // CPU() at the end minus at the start
	CPUKnown bool          // both CPU() calls returned true
	Procs    int           // runtime.GOMAXPROCS(0) at the step's start
}

const (
	O4SmallSize = 4096
	O4LargeSize = 65536
)

// O4 is the owner's rule O4 for one store.
type O4 struct {
	Small, Large     time.Duration // medians (Percentile 50) of the get rows at O4SmallSize and O4LargeSize
	SmallOK, LargeOK bool          // that row exists and has OK > 0
}

func (o O4) Judged() bool // SmallOK && LargeOK
func (o O4) Holds() bool  // Judged() && Large <= 2*Small
func JudgeO4(rows []Row) O4

type Report struct {
	Latency    []Row
	O4         O4 // zero unless the latency probe ran
	Throughput []Step
	Swap       []Row
}

// Run validates c, then runs the selected probes and writes their sections to c.Out as
// each row or step ends. It returns what it measured. If ctx ends, it starts no further
// request and returns the report so far with an error for which errors.Is(err, ctx.Err())
// holds. If a write to c.Out fails, it returns the writer's error instead, also when ctx
// has ended. Before any request it refuses: a nil Store or Out; a Prefix that does not
// begin with RootPrefix, end with "/", and hold more than RootPrefix; an invalid Plan;
// Probes that is 0 or holds a bit outside ProbeAll and ProbeSwap.
// After those checks and before any request, it reads the 32-byte run key from Rand with
// io.ReadFull. If that read fails, it returns the error and makes no request.
func Run(ctx context.Context, c Config) (Report, error)

// ForeignObjectError is CheckBucket's refusal.
type ForeignObjectError struct{ Key string }

// Error returns exactly:
//
//	"the bucket holds " + strconv.QuoteToASCII(Key) + ", which is not under strata-measure/; use a bucket made for strata-measure"
func (e *ForeignObjectError) Error() string

// CheckBucket makes at most two calls, both List with max 1:
//  1. List(ctx, "", "", 1). No key: return false, nil. A key not beginning with RootPrefix:
//     return false, &ForeignObjectError{Key}.
//  2. List(ctx, "", RootPrefix+"\U0010FFFF", 1). Any key: return false, &ForeignObjectError{Key}.
//     No key: return true, nil (earlier runs' objects are there).
//
// A List error is returned wrapped, with the text "listing the bucket: " before it. It calls
// nothing but List.
func CheckBucket(ctx context.Context, s Store) (earlier bool, err error)

// NewRunPrefix returns RootPrefix + now.UTC().Format("20060102T150405Z") + "-" + the lowercase
// hex of 4 bytes read from r + "/".
func NewRunPrefix(now time.Time, r io.Reader) (string, error)

// Percentile returns the nearest-rank p-th percentile of samples (which need not be sorted
// and are not changed): sort a copy ascending and take element ceil(p*n/100)-1. It returns
// false if samples is empty or p is outside 1..100.
func Percentile(samples []time.Duration, p int) (time.Duration, bool)

// SizeLabel: n > 0 and n % 1048576 == 0 -> "<n/1048576>MiB"; else n > 0 and n % 1024 == 0 ->
// "<n/1024>KiB"; else "<n>B".
func SizeLabel(n int64) string

// Escape returns s with each byte 0x20..0x7E kept and every other character written as its
// Go escape: for the rune (or invalid byte) at i, strconv.QuoteToASCII of it without the
// surrounding quotes.
func Escape(s string) string

// ProcessCPU returns the process's user plus system CPU time, from getrusage(RUSAGE_SELF)
// in a file built for unix, and (0, false) in a file built for every other platform.
func ProcessCPU() (time.Duration, bool)

// BodySeed returns the seed of the body with sequence number n: key with its bytes 24 to 31
// replaced by their XOR with n as a big-endian uint64.
func BodySeed(key [32]byte, n uint64) [32]byte

// Body returns a newly allocated slice of size bytes, filled by
// rand.NewChaCha8(BodySeed(key, n)).Read, where rand is math/rand/v2.
func Body(key [32]byte, n uint64, size int64) []byte
```

`ProcessCPU` lives in two files. One carries `//go:build unix`, and the other carries
`//go:build !unix`.

**What `Validate` checks.** Every check applies whatever probes are selected, except the
checks for an empty list and the checks of the swap probe's fields:

| Check | Applies |
|---|---|
| A size in `LatencySizes` or `ThroughputSizes` is below 1 | always |
| `Samples < 1` | always |
| A value in `Parallel` is below 1 | always |
| `StepTime <= 0` | always |
| `StepBytes` is below the largest value in `ThroughputSizes`, or below 0 when the list is empty | always |
| `LatencySizes` is empty | only if `ProbeLatency` is selected |
| `ThroughputSizes` or `Parallel` is empty | only if `ProbeThroughput` is selected |
| `Swaps`, `SwapSize` or `PointSize` is below 1 | only if `ProbeSwap` is selected |
| A value in `PointPuts` is below 1 | only if `ProbeSwap` is selected |

So a plan for the latency probe alone still needs `StepTime > 0`. A plan for the
throughput probe alone still needs `Samples >= 1`. A plan for the swap probe alone needs
both.

`PointPuts` can be empty. Then the swap probe runs only the row `swap`.

**When a write to `c.Out` fails.** `Run` starts no further request. It returns the
report so far and the writer's error. That error is not a failure of a request. The row,
the step or the O4 result whose write failed is in the report, because it was measured.

**The writer's error comes first.** `ctx` can end during the last request of a row that
is then finished (§7.6). If the write of that row, or of the O4 line, then fails, `Run`
returns the writer's error, not `ctx.Err()`. `run` is not affected, because it checks
`ctx` before the error of `Run` (§4).

**When `Run` returns nil.** `Run` returns a nil error when every selected probe ran to
the end and `ctx` had not ended when the last probe ended. That is so also when requests
failed: a failed request is counted in its row or step, and is not an error of `Run`. If
`ctx` ended during the last request of the run, `Run` returns `ctx.Err()`, although every
row and step may be finished (§7.6).

**`Probes`.** `ProbeSwap` has the value 4, and `ProbeAll` does not hold it. `Run` refuses
`Probes` that is 0 or holds a bit outside `ProbeAll|ProbeSwap`, before any request and
before it reads `Rand`. For such a bit, the text of the error is
`measure: Probes %#x holds a bit outside ProbeAll and ProbeSwap`, where `%#x` is the whole
value of `Probes`. The value 8 gives `0x8`.

**What the package uses from `internal/store`.** These exist at `546bf8e` and do not
change in P1:

```go
var ErrNotFound = errors.New("store: object not found")

type ObjectInfo struct {
	Key  string
	Size int64
	ETag string
}

// WithMaxBytes returns a ctx that limits a read to n bytes. MaxBytes reads the limit back.
func WithMaxBytes(ctx context.Context, n int64) context.Context
func MaxBytes(ctx context.Context) (n int64, ok bool)

type Credentials struct {
	AccessKeyID     string
	SecretAccessKey string
	SessionToken    string
}

type S3Config struct {
	Endpoint  string
	Bucket    string
	Region    string
	Creds     Credentials
	PathStyle bool
	Timeout   time.Duration
}

func NewS3(cfg S3Config) (*S3, error)
```

`*store.S3` has the five methods of `measure.Store`, with the same signatures.

**The start check's bound** is `RootPrefix+"\U0010FFFF"`. The code carries a comment
that explains it:

- U+10FFFF is the largest code point. Its UTF-8 form, `F4 8F BF BF`, sorts after the
  form of every other valid character.
- So in UTF-8 byte order the bound sorts after every key under `strata-measure/`, except
  a key whose next character is U+10FFFF and that is longer than the bound.
- Every key that is not under `strata-measure/` and sorts after that range also sorts
  after the bound.
- A key under `strata-measure/` that begins with U+10FFFF is refused as foreign.
  `strata-measure` never writes one, so the error can only refuse a bucket, never accept
  one.

## 7. What Run does

`Run` runs the probes that are selected, in this order: the latency probe, the throughput
probe, the swap probe.

### 7.1 The latency probe

1. Before the first row, `Run` makes one `Head` of a key under `Prefix` that nothing
   writes. It is not timed and not counted, and its result is ignored. It opens a
   connection.
2. `Run` calls `WriteLatencyHeader`.
3. For each size in `Plan.LatencySizes`, in order, `Run` makes five rows in this order.
   Each row is `Samples` requests, made one at a time. Each request is timed as
   `Clock()` after it, minus `Clock()` before it.

   | Row | Requests | A request is OK if |
   |---|---|---|
   | `put` | `Put` of `Samples` new keys `K[0..n-1]`, all distinct, under `Prefix` | `err == nil` |
   | `put-over` | `Put` to `K[i]` again, with a new body of the same size | `err == nil` |
   | `head` | `Head(K[i])` | `err == nil` and `Size` is the row's size |
   | `head-absent` | `Head` of `Samples` keys under `Prefix` that nothing writes | `errors.Is(err, store.ErrNotFound)`. A nil error is a failure |
   | `get` | `Get(K[i])`, with `ctx` carrying `store.WithMaxBytes(ctx, size)` | `err == nil` and the length is the size |

   A failure in an earlier row does not stop a later row.
4. `Run` calls `WriteLatencyRow` as each row ends, if the row is finished (§7.6).
5. After the last row, if every row is finished, `Run` calls `WriteO4(w, JudgeO4(rows))`.

The body of each `Put` is made before the `Clock()` call that starts its timing. So the
time to make a body is not in a latency sample.

The latency probe calls `Clock` only twice for each request: just before it and just
after it. It calls `Clock` at no other time, so the warm-up `Head` makes no call.

### 7.2 The throughput probe

`Run` calls `WriteThroughputHeader`. Then, for each size in `Plan.ThroughputSizes`, in
order, it runs:

1. the `put` steps, one for each `Parallel` value, in order;
2. then the `get` steps, one for each `Parallel` value, in order.

`Run` calls `WriteStep` as each step ends, if the step is finished (§7.6).

**A step.**

- `t0 = Clock()`, and the step starts `Parallel` workers.
- A worker loops. It stops if `ctx` has ended, or if `Clock().Sub(t0) >= StepTime`, or if
  fewer than `Size` bytes remain of the step's `StepBytes`. Otherwise it claims `Size`
  bytes and makes one request.
- Each pass of the loop makes the three tests in that order, and stops at the first that
  holds. So a pass calls `Clock` once, unless `ctx` has ended.
- A request in flight is never cut short by `StepTime`.
- The step ends when every worker has stopped. `Elapsed = Clock() - t0`.
- So at most `Parallel` requests are in flight, and `OK + Errors <= StepBytes / Size`.
- A step calls `Clock` once for `t0`, once at each check of the worker loop, and once at
  the end. It calls `Clock` at no other time.

**A `put` request** stores a new key under `Prefix`. It is OK if `err == nil`.

**A `get` request** reads a key that a `put` step of the same size stored without an
error.

- It reads each such key once before it reads any key twice.
- The cursor goes on across all `get` steps of that size.
- `ctx` carries `store.WithMaxBytes(ctx, size)`.
- It is OK if `err == nil` and the length is the size.
- If no key of the size was stored, every `get` request of that size fails with an error.

A `get` checks the length of what it read, not the bytes.

### 7.3 The bodies

- **The run key.** `Run` reads 32 bytes from `Rand` once, after validation and before
  any request. This is the run key.
- **The sequence number.** Each `Put` and each `PutIfMatch` of the run, in every probe, has
  a sequence number. The numbers are 1, 2, 3 and so on, with no gap and no repeat. A number
  is taken only for a call that is then made.
- **The one exception.** The bodies of a `point-N` sample are made before its first request
  (§7.7). The uploads take their numbers in the order of their keys, and the swap takes the
  next one. If a `Put` of the sample fails, the swap is not made, and its number stays
  unused.
- **The end of `ctx`.** A swap that is not made because `ctx` has ended leaves no gap,
  because no call follows it.
- **The bytes.** The body of the `Put` or `PutIfMatch` with number *n* and size *s* is
  exactly `Body(key, n, s)`. That is the first *s* bytes of a ChaCha8 stream whose seed is
  `BodySeed(key, n)`.
- **A new buffer for each call.** Each body is a slice allocated for that `Put` or
  `PutIfMatch` alone. Nothing writes to it after the call is made with it, also after the
  call returns. `Run` never gives the same slice, or a slice that shares its memory, to two
  calls.

**Why a buffer is never reused.** `Put` or `PutIfMatch` can return while `net/http` may
still read the request's body. This can happen after a failed RoundTrip, or after a reply
that comes before the whole body was sent. Nothing tells the caller when that reading ends.

- `store` wraps the caller's slice in a reader and does not copy it.
- `net/http` documents that a caller must wait for the body's `Close` before it reuses
  the body. `store` gives no way to wait for it.
- A run goes on after a failed request. So a reused buffer could change under a request
  that `net/http` still sends.

**What the bodies show.** ChaCha8 is a cryptographically strong generator, and each body
has its own seed. So a store can compress these bytes, or find a duplicate among them of
any size, only if it can tell ChaCha8's output from random bytes. This holds whatever
`Rand` returns, because the sequence number makes every seed of a run different. With
`Rand` an all-zero reader, the bodies are still different from each other.

### 7.4 The keys

Every key that `Run` passes to `Put`, `PutIfMatch`, `Get` or `Head` begins with `Prefix`.
`Run` never calls `List`.

The key of every swap is exactly `Prefix` and then `swap/fsinfo` (§7.7). No other request
but the `Head` of §7.7 uses it.

These key forms are suggested, not required:

- `latency/warmup`
- `latency/<size>/<i>`
- `latency/<size>/absent/<i>`
- `throughput/<size>/<seq>`
- `swap/point-<N>/<seq>`

### 7.5 Failures and `FirstErr`

A failure is a request that is not OK. Its text is the `Error()` of the error that the
store returned. Some failures have no such error, and get these texts. In them, `%d` is a
decimal number.

| Failure | Text |
|---|---|
| A `Head` of a stored key returns another size | `fmt.Sprintf("head returned size %d, want %d", got, want)` |
| A `head-absent` request returns a nil error | `head of an absent key succeeded` |
| A `Get` returns another length | `fmt.Sprintf("get returned %d bytes, want %d", got, want)` |
| A `get` request of a size for which no key was stored | `no object of this size was stored` |
| A swap returns a nil error and an empty ETag | `swap returned no ETag` |

A `get` request of a size with no stored key makes no call to the store. It counts as one
request and one error.

**In a row of the swap probe**, a request in this section and in §7.6 is a sample. So a
`point-N` sample counts once in `OK` or once in `Errors`, however many of its uploads
failed. §7.7 says when a sample is OK, and which error it fails with.

**`Row.FirstErr`** is the text of the row's first failure in the order of its requests.
It is `""` if the row has no failure.

**`Step.FirstErr`** is the text of the failure that the step records first. With
`Parallel` 1, that is the first failure in time. With more workers, it is one of the
step's failures, and nothing says which. A test can check the exact text only with one
worker, or when all failures of the step have the same text. It is `""` if the step has
no failure.

### 7.6 When `ctx` ends

A row or a step that `ctx` cuts short is neither written nor put in the report. Its rate
or its percentiles would not be comparable with those of a whole one.

**A latency row is cut short** in either of two cases:

- `ctx` has ended at the check before one of its requests, so the row makes fewer than
  `Samples` requests;
- one of its requests fails (§7.5), and `ctx` has ended when it returns. This holds
  whichever request it is, the last one included, and for every failure of §7.5, also one
  with no error of the store. The failure is not counted.

**A latency row is finished** when it has made all `Samples` requests and is not cut
short. It is written and reported even if `ctx` ended during its last request, provided
that request was OK.

**A row of the swap probe** follows the two rules above, with samples in place of requests.
`Run` starts no request after `ctx` has ended, so it checks `ctx` at these points:

- before each sample, and before the `Head` that can come first (§7.7);
- after that `Head`, if it was made;
- in a `point-N` sample, after the uploads and before the swap, if every upload was OK;
- after a sample that failed.

If `ctx` has ended at one of these checks, the row is cut short. The sample is not counted.

**A throughput step is cut short** if any of its workers, at a check of its loop, finds
that `ctx` has ended. That check comes before the checks of time and bytes. So a step is
cut short also when `ctx` ends during the last request of a worker, whether that request
succeeds or fails. **A step is finished** when every worker stopped for time or bytes.

**After a row or step that is cut short,** `Run` starts no further request, and writes
nothing more. `Run` returns the report of the finished rows and steps, with `ctx.Err()`.

If `ctx` has ended before a probe writes its header, the probe writes nothing. For the
latency probe, that check comes after the warm-up `Head`. For the swap probe, it comes after
the first `PutIfMatch`.

**The O4 line** is written, and `Report.O4` is set, only if every row of the latency
probe is finished. This holds also when `ctx` ended during the last request of the last
`get` row and that request was OK. Then `Run` writes the O4 line, starts no further
request, and returns `ctx.Err()`.

**The end of the run.** After the last selected probe, `Run` checks `ctx` once more. If it
has ended, `Run` returns `ctx.Err()`, although every row and step is finished. `run` then
reports the run as interrupted and exits 1 (§4 step 10).

### 7.7 The swap probe

A consistency point uploads some blocks at once, and then replaces `fsinfo` with a
conditional `PUT`. This probe times that `PUT` alone, and then the two together. It runs
last.

A *swap* is one `PutIfMatch` of `SwapSize` bytes to the key `swap/fsinfo` under `Prefix`.
The *held ETag* is the one that the next swap gives to `PutIfMatch`.

1. `Run` prepares the object:
   - It stops if `ctx` has ended.
   - It makes one `PutIfMatch` of `SwapSize` bytes to `swap/fsinfo`, with an empty ETag.
     This call is not timed and not counted. Its ETag is the held ETag, which is empty after
     an error.
   - It stops if `ctx` has ended.
   - It calls `WriteSwapHeader(w, Plan.Swaps)`.
2. `Run` makes the row `swap`, and then one row `point-N` for each N in `PointPuts`, in
   order. Each row has `Swaps` samples, made one at a time.
3. Before each sample, `Run` does this, untimed:
   - If the held ETag is empty, it makes one `Head` of `swap/fsinfo`. If the `Head`
     succeeds, `Run` holds its ETag.
   - Then it makes all the bodies of the sample.
4. `Run` calls `Clock()` once just before each sample and once just after it. The time of
   the sample is the difference. The swap probe calls `Clock` at no other time.
5. **A `swap` sample** is one swap with the held ETag. It is OK if the error is nil and the
   new ETag is not empty. Then `Run` holds the new ETag. After a failure, the held ETag is
   empty.
6. **A `point-N` sample** is N `Put`s of `PointSize` bytes to new keys, all at once, and then
   one swap:
   - When every `Put` has returned without an error, one swap follows, as in step 5. The
     sample is OK if the swap is.
   - If a `Put` failed, `Run` waits for the others and makes no swap. The sample fails with
     the error of the first such `Put` in key order. The held ETag stays.
7. `Size` is `SwapSize` for `swap`, and `PointSize` for `point-N`. `Run` calls
   `WriteLatencyRow` as each row ends, if the row is finished (§7.6).

**Key order** is the order of the sequence numbers of the uploads in the sample (§7.3).

**The `Head` of step 3** is not timed and not counted, and its error is not shown. If it
fails, or returns no ETag, the sample goes on with an empty held ETag.

**The first `PutIfMatch` opens one connection.** The first `point-N` sample with more
uploads can open the others, and its time includes that. With 200 samples, p99 is the 198th.
So one slow first sample is not itself one of the percentiles shown.

**After a swap that failed:**

- The S3 client tries a conditional `PUT` only once. So a `5xx`, a `429` or a stall of one
  try is a failure of the sample.
- A swap that returned an error can still have taken effect. The `Head` of step 3 reads the
  ETag that the object has now, so the next swap gives the right one.
- If the lost swap takes effect only after that `Head`, the next swap fails too, with
  `store: precondition failed`. Then the next `Head` corrects the held ETag.
- If the object exists and the held ETag stays empty, the store refuses the next swap with
  the same text. This goes on until a `Head` gives an ETag.

**What stays in the bucket:**

- The probe deletes nothing. `swap/fsinfo` and every upload stay, as all objects of a run do.
  They go when the owner deletes the bucket.
- In a bucket with versions, each swap that takes effect leaves one more version of
  `swap/fsinfo`.
- Each run of `strata-measure` has a new prefix. So a second run in the same bucket does not
  meet the `swap/fsinfo` of the first run.
- A caller of `Run` can give a `Prefix` that was used before. Then the first `PutIfMatch`
  fails, which is not counted. The `Head` before the first sample reads the ETag, and the
  probe goes on.
- A lifecycle rule or a person can delete `swap/fsinfo` during a run. Then one sample fails.
  The next `Head` finds no object, and the next swap makes it again. Nothing reads the
  uploads.

**On a store that does not support a conditional `PUT`**, the probe makes every sample
anyway, with all the uploads. The program then exits 0, because a failed request is a
measurement (§3.6).

| The store | What the rows show |
|---|---|
| Answers 501 to a conditional `PUT` | Every sample fails: `store: operation not supported by backend` |
| Gives no ETag in the reply to a `PUT`, but gives one to a `HEAD` | Every sample fails: `swap returned no ETag` |
| Gives no ETag at all, and obeys `If-None-Match` | Every sample whose swap is made fails: `store: precondition failed` |
| Ignores the condition and writes the object | Every sample is OK, and nothing shows the fault |

> **Caution:** In the last case, the times are those of a `PUT` without a condition. This
> program does not test whether the store obeys the condition. `strata admin test-store`
> does, in its row `stale If-Match is REJECTED`.

## 8. The output

### 8.1 The header

`run` writes the header to standard output, exactly as these three Go calls do:

```go
fmt.Fprintf(stdout, "strata-measure: run %s\n", id)
fmt.Fprintf(stdout, "bucket=%s endpoint=%s region=%s path-style=%t\n", Q(bucket), Q(endpoint), Q(region), pathStyle)
fmt.Fprintf(stdout, "go=%s os=%s/%s cpus=%d commit=%s\n", runtime.Version(), runtime.GOOS, runtime.GOARCH, runtime.GOMAXPROCS(0), C)
```

- *id* is the prefix without `RootPrefix` and without the final `/`.
- *bucket* is the name without `s3://`. *endpoint* is the value as given, or `""` when
  none was given. *region* is the region used, `us-east-1` by default.
- *Q* is `strconv.QuoteToASCII`.
- *C* is the `vcs.revision` of `debug.ReadBuildInfo`, with `+modified` after it if
  `vcs.modified` is `true`. It is `unknown` if there is no revision.
- If `CheckBucket` returned `earlier`, the next line is
  `note: the bucket holds objects of earlier runs; they stay` and a newline.

An example, for the prefix `strata-measure/20261222T131448Z-0a1b2c3d/`, the bucket `b`, the
endpoint `http://127.0.0.1:9000`, the default region, `--path-style`, Go 1.24.0 on
linux/amd64 with 8 processors, and no revision:

```text
strata-measure: run 20261222T131448Z-0a1b2c3d
bucket="b" endpoint="http://127.0.0.1:9000" region="us-east-1" path-style=true
go=go1.24.0 os=linux/amd64 cpus=8 commit=unknown
```

### 8.2 The writers

`Run` uses these writers. Each writer returns the first error of `w`, or nil.

```go
func WriteLatencyHeader(w io.Writer, samples int) error
func WriteLatencyRow(w io.Writer, r Row) error
func WriteO4(w io.Writer, o O4) error
func WriteThroughputHeader(w io.Writer, p Plan) error
func WriteStep(w io.Writer, s Step) error
func WriteSwapHeader(w io.Writer, samples int) error
```

Each writer writes exactly the bytes that the Go code below writes. The code defines the
output. It is not the required implementation.

- A width in a format, such as `%9s`, pads with spaces and never cuts a longer value.
- No line ends with a space, because the last field of every line is aligned right or
  is text.
- In the examples, every line ends with one newline, and an empty first line is the
  `\n` at the start of a header.

These two helpers are used below. They are not part of the API:

```go
// cut returns the first 200 bytes of s, or s if it is shorter.
func cut(s string) string {
	if len(s) > 200 {
		return s[:200]
	}
	return s
}

// ms returns the p-th percentile of r's samples in milliseconds, or "-".
func ms(r Row, p int) string {
	d, ok := Percentile(r.Samples, p)
	if r.OK == 0 || !ok {
		return "-"
	}
	return fmt.Sprintf("%.3f", float64(d)/1e6)
}
```

#### WriteLatencyHeader

```go
fmt.Fprintf(w, "\nlatency: %d requests each, one at a time, in milliseconds\n", samples)
fmt.Fprintf(w, "%-12s %6s %4s %6s %9s %9s %9s\n", "op", "size", "ok", "errors", "p50", "p90", "p99")
```

Example, for `samples` 50:

```text

latency: 50 requests each, one at a time, in milliseconds
op             size   ok errors       p50       p90       p99
```

#### WriteLatencyRow

```go
fmt.Fprintf(w, "%-12s %6s %4d %6d %9s %9s %9s\n", r.Op, SizeLabel(r.Size), r.OK, r.Errors, ms(r, 50), ms(r, 90), ms(r, 99))
if r.Errors > 0 {
	fmt.Fprintf(w, "  error op=%s size=%s count=%d first=%s\n", r.Op, SizeLabel(r.Size), r.Errors, strconv.QuoteToASCII(cut(r.FirstErr)))
}
```

Example 1. The input is `Row{Op: "get", Size: 65536, OK: 48, Errors: 2, FirstErr: "store: GET /b/k: HTTP 503"}`.
Its `Samples` are `time.Duration((i+1)*1234567)` for `i` from 0 to 47, in that order.

```text
get           64KiB   48      2    29.630    54.321    59.259
  error op=get size=64KiB count=2 first="store: GET /b/k: HTTP 503"
```

Example 2. The input is `Row{Op: "head-absent", Size: 4096, OK: 0, Errors: 50, FirstErr: "denied\x1b[31m"}`,
with no samples. The value of `FirstErr` is a Go string literal.

```text
head-absent    4KiB    0     50         -         -         -
  error op=head-absent size=4KiB count=50 first="denied\x1b[31m"
```

Example 3, a row of the swap probe. The input is `Row{Op: "swap", Size: 5100, OK: 0, Errors: 200, FirstErr: "store: operation not supported by backend"}`,
with no samples.

```text
swap          5100B    0    200         -         -         -
  error op=swap size=5100B count=200 first="store: operation not supported by backend"
```

#### WriteO4

```go
if !o.Judged() {
	x := "4KiB and 64KiB" // neither row is usable
	if o.SmallOK {
		x = "64KiB"
	} else if o.LargeOK {
		x = "4KiB"
	}
	fmt.Fprintf(w, "o4: cannot judge: no successful get at %s\n", x)
	return // the writer writes nothing more
}
ratio := "-"
if o.Small != 0 {
	ratio = fmt.Sprintf("%.2f", float64(o.Large)/float64(o.Small))
}
rule := "fails"
if o.Holds() {
	rule = "holds"
}
fmt.Fprintf(w, "o4: median get 4KiB=%.3fms 64KiB=%.3fms ratio=%s rule=%s\n", float64(o.Small)/1e6, float64(o.Large)/1e6, ratio, rule)
```

The unit `ms` follows the number with no space. Examples, each for its input:

| Input | Line |
|---|---|
| `O4{Small: 12345678, Large: 23456789, SmallOK: true, LargeOK: true}` | `o4: median get 4KiB=12.346ms 64KiB=23.457ms ratio=1.90 rule=holds` |
| `O4{Small: 10000000, Large: 25000000, SmallOK: true, LargeOK: true}` | `o4: median get 4KiB=10.000ms 64KiB=25.000ms ratio=2.50 rule=fails` |
| `O4{Small: 0, Large: 0, SmallOK: true, LargeOK: true}` | `o4: median get 4KiB=0.000ms 64KiB=0.000ms ratio=- rule=holds` |
| `O4{SmallOK: true}` | `o4: cannot judge: no successful get at 64KiB` |
| `O4{LargeOK: true}` | `o4: cannot judge: no successful get at 4KiB` |
| `O4{}` | `o4: cannot judge: no successful get at 4KiB and 64KiB` |

The durations in the table are in nanoseconds.

#### WriteThroughputHeader

```go
fmt.Fprintf(w, "\nthroughput: each step stops after %s or %s, per second\n", p.StepTime.String(), SizeLabel(p.StepBytes))
fmt.Fprintf(w, "%-4s %6s %8s %8s %6s %8s %9s %9s %5s\n", "op", "size", "parallel", "requests", "errors", "seconds", "MiB/s", "req/s", "cpu%")
```

Example, for `DefaultPlan()`:

```text

throughput: each step stops after 10s or 512MiB, per second
op     size parallel requests errors  seconds     MiB/s     req/s  cpu%
```

#### WriteStep

The column `requests` holds `OK`, the requests that succeeded. The column `errors` holds
`Errors`.

```go
sec := s.Elapsed.Seconds()
mibs, reqs := "-", "-"
if s.Elapsed != 0 {
	mibs = fmt.Sprintf("%.1f", float64(s.OK)*float64(s.Size)/1048576/sec)
	reqs = fmt.Sprintf("%.1f", float64(s.OK)/sec)
}
cpu := "-"
if s.CPUKnown && s.Elapsed != 0 && s.Procs >= 1 {
	cpu = fmt.Sprintf("%.0f", 100*float64(s.CPU)/(float64(s.Elapsed)*float64(s.Procs)))
}
fmt.Fprintf(w, "%-4s %6s %8d %8d %6d %8.2f %9s %9s %5s\n", s.Op, SizeLabel(s.Size), s.Parallel, s.OK, s.Errors, sec, mibs, reqs, cpu)
if s.Errors > 0 {
	fmt.Fprintf(w, "  error op=%s size=%s parallel=%d count=%d first=%s\n", s.Op, SizeLabel(s.Size), s.Parallel, s.Errors, strconv.QuoteToASCII(cut(s.FirstErr)))
}
```

Example 1. The input is `Step{Op: "put", Size: 65536, Parallel: 16, OK: 1000, Errors: 3, FirstErr: "store: PUT /b/k: HTTP 503", Elapsed: 4 * time.Second, CPU: 3 * time.Second, CPUKnown: true, Procs: 8}`.

```text
put   64KiB       16     1000      3     4.00      15.6     250.0     9
  error op=put size=64KiB parallel=16 count=3 first="store: PUT /b/k: HTTP 503"
```

Example 2. The input is `Step{Op: "get", Size: 1048576, Parallel: 128, OK: 0, Errors: 0, Elapsed: 0, CPUKnown: false, Procs: 8}`.

```text
get    1MiB      128        0      0     0.00         -         -     -
```

#### WriteSwapHeader

```go
fmt.Fprintf(w, "\nswap: %d samples each, one at a time, in milliseconds\n", samples)
fmt.Fprintf(w, "%-12s %6s %4s %6s %9s %9s %9s\n", "op", "size", "ok", "errors", "p50", "p90", "p99")
```

Example, for `samples` 200:

```text

swap: 200 samples each, one at a time, in milliseconds
op             size   ok errors       p50       p90       p99
```

`WriteLatencyRow` writes the rows of this table too.

### 8.3 Escaping

- The first error of a row or a step is text that a server can choose. The writers cut
  it to 200 bytes and print it through `strconv.QuoteToASCII`.
- The header prints the bucket name, the endpoint and the region through
  `strconv.QuoteToASCII`.
- A fatal error and a usage error go to standard error through `measure.Escape`. That is
  the rule of `escapeText` in `cmd/strata`, from ADR 0051 §6.
- So no output holds a byte below 0x20 other than a newline, and no byte at or above 0x7F.

### 8.4 Percentiles and O4

- A percentile is the nearest rank over the successful samples: rank = ⌈p·n/100⌉. With 50
  samples, p50 is the 25th sample, p90 the 45th and p99 the 50th. With 200 samples, they
  are the 100th, the 180th and the 198th.
- O4 compares nanoseconds. It holds if and only if the median `GET` of 64 KiB is at most
  twice the median `GET` of 4 KiB.

## 9. The help text

`--help` and `-h` write this to standard output, exactly. The text ends with one newline
after its last line.

```text
strata-measure - measure an S3 endpoint for strata's block layer

It runs the probes of docs/strata-measure.md with strata's own S3 client, and
prints a table for each. It writes only under strata-measure/, refuses a
bucket that holds anything else, and deletes nothing. Use a bucket made for
it, and delete the bucket afterwards.

A full run, --probe all, moves about 17 GiB and takes up to about 8 minutes.
With --probe swap, it moves about 103 MiB. On AWS, requests and traffic out
of the region are billed.

Usage:
  strata-measure --bucket s3://BUCKET [flags]

Credentials come from AWS_ACCESS_KEY_ID, AWS_SECRET_ACCESS_KEY and
AWS_SESSION_TOKEN.

Exit status:
  0  every probe ran to the end; a failed request is counted, not fatal
  1  the bucket was refused, the run was interrupted, or it failed
  2  the command line is wrong

Flags:
A long flag takes two dashes and a one-letter flag takes one. Give a value as
--flag VALUE or --flag=VALUE, or as -f VALUE.

  -b, --bucket s3://BUCKET
        the bucket to measure in
  -e, --endpoint URL
        S3 endpoint, as http://HOST[:PORT] or https://HOST[:PORT] (default: AWS for the given region)
  -h, --help
        print this help, then exit
      --path-style
        use path-style S3 addressing (required by MinIO and most S3-compatible servers)
      --probe NAME
        the probe to run: latency, throughput, swap or all (default all). all is latency and throughput
      --region REGION
        S3 region (default us-east-1)
```

The flags are in the layout of ADR 0049 §5, sorted by long name.

## 10. What a run costs

The numbers on traffic, time and memory are derived, not measured. The numbers on
processor time were measured once, on one machine.

**Traffic and time of a full run.** A full run is one with `--probe all`, the default. It
does not include the swap probe.

- The latency probe moves 150 bodies of each size, which is about 760 MiB.
- The throughput probe moves at most 16 GiB in 32 steps.
- A step starts no request after 10 s. Then it waits for the requests in flight (§7.2).
  Each of them can take up to four tries, and a try that stalls ends after 30 s without
  progress (ADR 0054).
- The latency probe makes 1,000 requests, one at a time.
- So a full run moves about 17 GiB and takes up to about 8 minutes.
- The 8 minutes assume a store that never stalls, whose requests end within about a
  second, and whose latency requests take about 100 ms on average. Then each step ends
  soon after 10 s, which gives about 5.5 minutes for 32 steps. The 1,000 latency
  requests take about 2 minutes more.
- A store that stalls or throttles can make a run take longer, and nothing bounds the
  extra time.

**Traffic and time of the swap probe.** These numbers are for `DefaultPlan`. All three are
derived, not measured.

- **Requests: about 2,200.** They are 1,600 uploads, 600 swaps and the first `PutIfMatch`. A
  sample that follows a failed swap adds one `HEAD`.
- **Traffic: about 103 MiB.** The uploads move 100 MiB, and the swaps about 3 MiB.
- **Time: less than a minute** on a store like that of 2026-12-23 (ADR 0063 §17). The 600
  samples run one at a time, so this holds if a sample takes less than 100 ms on average.
- On a store that answers 501 at once, the probe takes about as long. The client does not try
  the swap again, and each sample adds one short `HEAD`.
- A store that never answers a conditional `PUT` holds each swap for 30 s (ADR 0054). All 600
  then take about 5 hours. Ctrl-C ends the run, and the finished rows stay on the screen.

**Memory on the client, at 128 requests of 1 MiB at once.**

- A `put` step holds one body for each request in flight, so at most 128 MiB.
- A body of a failed request can stay in memory a little longer, until `net/http` stops
  reading it.
- Each body becomes garbage after its `Put`. With Go's default `GOGC=100`, the heap can
  grow to about twice the live memory. So the bodies can take about 256 MiB.
- A `get` step holds about twice 128 MiB in short-lived buffers that read the replies.

**Processor time on the client.**

- Each body is made once, and SigV4 computes the SHA-256 of every body.
- The session measured both on 2026-12-22, on one goroutine, with 1 MiB for each
  operation, in five runs of one second. It used Go 1.27.4 on an Apple M5 Pro
  (darwin/arm64).

  | Operation | Speed |
  |---|---|
  | `rand.NewChaCha8(seed).Read` | 2.5 to 2.6 GB/s |
  | `sha256.Sum256` of the same bytes | 3.3 to 3.5 GB/s |

- So on that machine, to fill a body costs about 1.3 times as much as to hash it.
- Another machine, or another Go version, can give other numbers.
- The `cpu%` column of each throughput step shows the share of the client's processors
  that the step used. A step near 100% measures the client, not the store.

**The store's own retries count in the latencies.** The S3 client tries a request up to
four times. That is how strata behaves, and `S3Config` cannot switch it off. A conditional
`PUT` is the exception: the client tries it once. So the time of a `swap` sample holds no
retry, but the uploads of a `point-N` sample can hold some.

**A failed try can close the idle connections.** By ADR 0054 §5, the S3 client closes all
its idle connections after a try that ends without a whole reply.

- Such a try is a `RoundTrip` error, a stall, or the body of a `GET` that breaks off.
- A `5xx` or a `429` closes nothing, so throttling keeps the connections.
- Connections that are in use are not touched.
- The requests after such a try can dial and make a TLS handshake again, and their times
  include that.
- A try that fails can be followed by a try that succeeds. So a request that is counted
  as OK can also close the connections, and the output does not show it.

The block layer pays the same cost after the same failure, so this is part of what the
program measures. Keep it in mind when a row or a step follows one with errors.

## 11. Sources

Fetched on 2026-12-22 through a tool that summarises what it fetches and quotes in short
pieces.

- Go, package `net/http`, `RoundTripper`, at Go 1.24.0:
  <https://pkg.go.dev/net/http@go1.24.0#RoundTripper>. "Callers should not mutate or
  reuse the request until the Response's Body has been closed." RoundTrip "may do so in a
  separate goroutine even after RoundTrip returns", and callers that reuse the body "must
  arrange to wait for the Close call". `Client.Do`: "The Body may be closed
  asynchronously after Do returns." §7.3 rests on these.
- Go, package `math/rand/v2`, at Go 1.24.0:
  <https://pkg.go.dev/math/rand/v2@go1.24.0>. "A ChaCha8 is a ChaCha8-based
  cryptographically strong random number generator." `NewChaCha8(seed [32]byte)`.
  `(*ChaCha8).Read` was added in Go 1.23: it "reads exactly len(p) bytes into p" and
  "always returns len(p) and a nil error".
- The Go Blog, *Secure Randomness in Go 1.22*: <https://go.dev/blog/chacha8rand>.
  ChaCha8Rand "is never more than twice as slow" as Go 1's generator, and "on typical
  servers the difference is never more than 3ns". Its output is fixed by a published C2SP
  specification.
- ADR 0049, *A long flag takes two dashes, and a one-letter flag takes one*, and
  `cmd/strata/flags.go`, which implements it, read at `546bf8e`.
- `internal/store/s3.go` at `546bf8e`. The request's body is a reader over the caller's
  slice, with no copy. Nothing in `store` waits for `net/http` to close the request's body.
- `internal/store/s3.go` and `cmd/strata/check.go` at `d90062c`, for §7.7. `PutIfMatch` sends
  `If-None-Match: *` for an empty ETag and `If-Match` for any other, and is never tried
  again. A 501 gives `store.ErrUnsupported`, and a 412 or a 409 gives `store.ErrPrecondition`.
- ADR 0067, *Sources*, for the replies of AWS S3 to a conditional `PUT`: 412 for another ETag
  or for an object that exists, and 404 for `If-Match` with no object.
