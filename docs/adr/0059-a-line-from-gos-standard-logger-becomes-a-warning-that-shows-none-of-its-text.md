# 0059. A line from Go's standard logger becomes a warning that shows none of its text

**Status:** Accepted, by the owner's decision of 2026-12-17
**Date:** 2026-12-17
**Issue:** #233

## Context

**The defect.** #233: "A server can write into strata's standard error through
Go's transport log". Its done-when list:

- "A decision: route the standard logger into strata's structured log, or
  silence it."
- "A test shows that bytes an S3 server sends on an idle connection do not reach
  standard error as they are."

**What Go's own code writes to the standard logger.** Read in Go's source,
release 1.27.4, as installed here. Each line goes through the `log` package's
standard logger, which writes to standard error unless a program changes it.

- `net/http/transport.go:2663`, when a server sends bytes on an idle
  connection: `Unsolicited response received on idle HTTP channel starting with
  %q; err=%v`. The bytes are all that the connection's read buffer holds, up to
  4 KiB. `%q` escapes them, but they are the server's choice.
- `net/http/transport.go:1213`: `log.Fatalf("dup idle pconn %p in freelist",
  pconn)`, which ends the process.
- `net/http/internal/http2/transport.go:2983-2985`: the HTTP/2 transport's
  `logf` calls `log.Printf`, for protocol errors that a server can cause, such as
  `protocol error: received DATA after END_STREAM`.
- `net/http/internal/http2/transport.go:1881`: with `GODEBUG=http2debug=1` or
  `=2` in the environment, the HTTP/2 transport logs each request header that it
  encodes, `Authorization` and `X-Amz-Security-Token` included
  (`http2.go:51-57`).
- `net/http`'s `Transport` has no field for a logger of its own. `http.Server`
  has `ErrorLog`, but strata's S3 client is a `Transport` alone (ADR 0053 §1).

**strata today.** Read at `4d764ba`.

- Nothing under `cmd/` or `internal/` imports `log`, calls `log.SetOutput`, or
  calls `slog.SetDefault`. So every line above reaches standard error as Go
  writes it.
- The mount's logger is `newLogger(stderr, level)`, which `run` makes
  (`cmd/strata/main.go:132`). ADR 0055's limit covers it.
- The commands `info`, `snapshots` and `verify` make their own logger in
  `execCommand` (`cmd/strata/command.go:103`). It has no limit (ADR 0055 §1).
- Those lines are outside strata's log records, outside ADR 0055's limit and
  outside ADR 0037's rule that strata never shows what a server sent. ADR 0053
  and ADR 0055 each leave them to later, under *What this does not decide*.

**How the `log` package writes.** "Each logging operation makes a single call to
the Writer's Write method", and the logger serialises those calls. With the flag
`Lshortfile`, each line starts with the final element of the caller's file name
and its line number, as `d.go:23: `. If Go cannot find the caller, the file is
`???` and the line 0. `slog.SetDefault` replaces the standard logger's output
and sets its flags to 0 (*Sources*).

**The owner's decisions of 2026-12-17** (decisions 8 to 10 of the v0.2.2 plan,
accepted as the architect recommended them):

8. Route, not silence, and show none of the line's text (the plan's option C).
   A new function, `routeStdLog`, in `cmd/strata/logger.go`, turns each line
   into one `Warn` record, `a Go library wrote a log line, which is not shown`,
   with one key, `source`. `run` calls it right after `newLogger`, with
   `defer restore()`.
9. The commands route too. `execCommand` calls it right after it makes its
   logger.
10. Not breaking. No exemption. Nothing may call `slog.SetDefault`.

## Decision

### 1. `routeStdLog`

In `cmd/strata/logger.go`:

```go
// routeStdLog sends each line of the standard logger to log, as one record
// that shows none of the line's text, and returns a function that puts the
// standard logger back as it was (ADR 0059 §1, §2).
func routeStdLog(log *slog.Logger) (restore func())
```

It reads the standard logger's output, flags and prefix, and then sets them:

| Setting | Value |
|---|---|
| Output | a writer that makes §2's record for each line |
| Flags | `log.Lshortfile` alone |
| Prefix | `""` |

`restore` sets the output, flags and prefix back to the values that
`routeStdLog` read. It does nothing else.

### 2. The record

For each call of the writer's `Write`, which is one line, the writer makes one
record through the logger given to `routeStdLog`:

| Level | Message | Keys |
|---|---|---|
| `Warn` | `a Go library wrote a log line, which is not shown` | `source`, a string |

**The value of `source`.** It is the line's start when the line starts with all
of these, in order, and `unknown` otherwise:

1. a file name of 1 to 64 bytes, each of them an ASCII letter, an ASCII digit,
   `_`, `-` or `.`, that ends in `.go`;
2. `:`;
3. 1 to 10 ASCII digits;
4. `: `.

`source` is items 1 to 3, such as `transport.go:2663`. Nothing else of the line
is in the record: not the message, not its length, not a byte of what follows
`: `.

**The writer:**

- returns `len(p), nil` for every call, so that the standard logger never sees an
  error;
- keeps no reference to `p` after it returns, because the `log` package reuses
  its buffer;
- makes the record with the logger's `Warn`, so the logger's handler, and in the
  mount its limit, decide whether it is written.

### 3. Where it is called

- **`run`**, right after `log := newLogger(stderr, level)` and before
  `logBuild`:

  ```go
  restoreStdLog := routeStdLog(log)
  defer restoreStdLog()
  ```

  This defer is made before the defer of the final commit. Defers run last first,
  so the standard logger stays routed until after the final commit.
- **`execCommand`**, right after
  `log := slog.New(slog.NewTextHandler(stderr, ...))`, in the same way.
- **Nowhere else.** `--version` and `--help` return before either logger is
  made, and make no request.
- **No code calls `slog.SetDefault`.** It would replace the output that
  `routeStdLog` set.

### 4. What does not change

- `newLogger`, `newLoggerWithClock`, `internal/loglimit` and every existing log
  record.
- `internal/store` and its transport (ADR 0053 §1).
- Flags, configuration, exit statuses, the mount instructions on standard error,
  and the reports of the commands on standard output.

### 5. The rules and TLA+

- **The state rule** does not reach this. It adds no state.
- **The policy rule** does not reach this. Nothing decides whether a caller may
  act.
- **No exemption** is needed.
- **TLA+.** `run` is in `docs/tla/trace.tsv`, as the Go symbol of
  NfsDurability's `Init`. Its row says that `run` makes the server and starts `Run`
  before its deferred final commit, and then serves. The new call and its defer
  come before all of that, and the module models no log. So no action, variable,
  property or configuration changes, and no comment of the module needs to
  change before coder's commit. After coder's commit, the architect reads the
  row of `run` against it and moves NfsDurability's *Checked against* statements
  (ADR 0013 §8). The session then runs `bash scripts/tla.sh full`. `execCommand`
  and `logger.go` are in no row.

**What review checks:**

1. `routeStdLog` sets the output, flags `log.Lshortfile` and prefix `""`, and
   `restore` puts back the three values it read.
2. The writer makes exactly one record for each `Write`, with §2's level, message
   and single key, and no other byte of the line.
3. `source` follows §2's rule exactly, `unknown` included, with the length limits.
4. The writer returns `len(p), nil` and keeps no reference to `p`.
5. `run` calls `routeStdLog` right after `newLogger` and before `logBuild`, with a
   defer of `restore` made before the final commit's defer.
6. `execCommand` calls it right after it makes its logger, with a defer of
   `restore`.
7. Nothing in the tree calls `slog.SetDefault`. Outside tests, nothing but
   `routeStdLog` and its `restore` calls `log.SetOutput`, `log.SetFlags` or
   `log.SetPrefix`.
8. `run`'s `TLA+:` line, `// TLA+: docs/tla/NfsDurability.tla Init`, does not
   change. Its `Spec:` list gains this ADR with §3. `routeStdLog`'s doc comment
   cites §1 and §2, and `execCommand`'s cites §3.

### 6. What the tests show

The tests are in `cmd/strata`, in a new file. Every wait is bounded at 5 s or
less. No test calls `t.Parallel`, because the standard logger is shared by the
whole process. Each test calls `restore` in its cleanup, and puts back any
setting of the standard logger that it changed itself.

A test that must read records while another goroutine writes them captures them
with a handler that is safe for concurrent use.

- **S1. The done-when test: bytes on an idle connection.**
  1. A listener in the test stands in for S3. For each request, it reads the
     request whole, then answers `HTTP/1.1 200 OK` with `Content-Length: 0`.
  2. 100 ms later it sends on the same connection a line that holds a marker, an
     ESC byte (`0x1b`) and the session token. The bytes do not start with
     `HTTP/1.`.
  3. The test routes the standard logger into a logger that captures records,
     and calls `Put` of a key on an S3 client for that listener.
  4. Within 5 s, exactly one record is captured: `Warn`, the message of §2, and
     one attribute, `source`, of the form `<name>.go:<digits>`.
  5. No captured message or value holds the marker, the session token or the
     text `Unsolicited`.
  6. While the logger is routed, `log.Writer()` is not `os.Stderr`.
- **S2. The text is never shown.**
  - A `log.Printf` of a format that holds a marker, while routed, makes one record
    whose `source` is the test file's own name, then `:`, then a line number.
    No captured value holds the marker.
  - A line written straight to `log.Writer()` that does not start with a file
    name and line, such as `no header here` or `a/b.go:12: x`, makes one record
    whose `source` is `unknown`.
- **S3. The log limit covers the routed lines.** The logger is
  `newLoggerWithClock(&buf, slog.LevelInfo, clock)`, with a clock that does not
  move. 100 lines through `log.Print`, while routed, write exactly 10 records.
- **S4. `restore` puts the standard logger back.** Before routing, the test sets
  the output to a writer of its own, the flags to `log.LstdFlags |
  log.Lmicroseconds`, and the prefix to `pre: `. While routed, `log.Flags()` is
  `log.Lshortfile` and `log.Prefix()` is `""`. After `restore`, `log.Writer()`,
  `log.Flags()` and `log.Prefix()` are the test's values again.

**The expected red run**, against the code without the fix: every test fails to
build, because `routeStdLog` does not exist. So the whole test binary of
`cmd/strata` fails to build in that run, its older tests included. That is
expected, as in ADR 0055 §8.

### 7. Compatibility

**Not breaking.** No deployment has to act. No flag, key or exit status changes.
A line that Go writes to the standard logger now reaches standard error as a
record of strata's log, in its format. A tool that matched Go's own text, such
as `Unsolicited response`, no longer finds it. The text of such a line was never
a format that strata kept.

### 8. CHANGES

This line is pinned. The architect adds it under *Unreleased* after coder's
commit has landed:

> strata writes each line that a Go library logs as a warning in its own log that names the source file and line and leaves out the text, where before the line went to standard error outside strata's log and its limit, and could quote the first bytes that an S3 server sent on an idle connection.

It is not marked breaking, for the reasons in §7.

## Assumptions

Each is my judgement, except the owner's decisions in *Context*.

1. **The rule for `source`** (§2): its character set, 64 bytes for the file name
   and 10 digits. `routeStdLog` sets `Lshortfile`, so Go writes the start of each
   line from its own file names. If other code changed the flags later, a line
   could start with a server's bytes. The rule then shows at most 64 harmless
   characters, or `unknown`.
2. **`Warn`.** Every line that the transport writes reports a server that
   misbehaved or a protocol error. None is routine.
3. **One key, and no length of the line.** The length would be the server's
   choice too, and the file and line say enough to find the message in Go's
   source.
4. **A fatal line can go unrecorded.** `log.Fatalf` writes its line and then ends
   the process. In the mount, ADR 0055's limit drops the record if 10 records of
   this message were written in the last 50 s or so. The process then ends with no
   record of why. No issue is filed for it.
5. **The commands' logger has no limit** (ADR 0055 §1). So in `info`,
   `snapshots` and `verify`, each line makes a record. No client can reach them.
6. **The writer always reports success** (§2), so that the `log` package never
   treats a dropped record as a failed write.
7. **`restore` exists for tests, and it leaves a window in the binary.** In the
   binary, `run` and `execCommand` return just before the process ends, and their
   deferred `restore` puts standard error back as the standard logger's output.
   The S3 transport's idle connections, and the goroutines that read them, outlive
   both functions. So if a server sends bytes on an idle connection after
   `restore` and before the process ends, Go's line, with those bytes quoted, goes
   to standard error as before this ADR. For `run` that is after the final
   commit. For `execCommand` it is while `runCommand` prints its error and
   returns. The window is short, from microseconds to milliseconds, and I accept
   it. Two calls of `routeStdLog` at once are not supported, and nothing in strata
   makes them.
8. **`GODEBUG=http2debug`.** With option C, a header that the HTTP/2 transport
   logs becomes a record with no text, so no credential reaches the log that way.
   The operator sets `GODEBUG`, so this was not a remote path.
9. **Read, not run.** Every statement about the code was checked by reading it at
   `4d764ba`, and about Go by reading its source, release 1.27.4.

## Alternatives considered

- **Silence the standard logger** (the plan's option A), with
  `log.SetOutput(io.Discard)`. Every line would vanish. A `log.Fatalf` would end
  the process with no word of why.
- **Route each line whole as the message** (option B), with `slog.SetDefault` or
  `slog.NewLogLogger`. The server's bytes would then be the message, which is the
  key of ADR 0055's limit, so each new line would take a new bucket. Nothing
  would be redacted.
- **Route each line and show its text, cut to a length and redacted** (option D),
  by ADR 0037's test for credentials. That needs an exported redaction helper
  from `internal/store`. It also shows bytes that a server chose, which ADR 0037
  never does.
- **Route in `run` only.** The commands also use the S3 client, so a server could
  write into their standard error in the same way.

## Consequences

- While `run` or `execCommand` runs, no byte that an S3 server sends reaches
  standard error through Go's standard logger. A short window remains after each
  returns, before the process ends (Assumption 7).
- Each such line is one `Warn` record of strata's log. In the mount, ADR 0055's
  limit covers it. A server that floods the transport causes at most 10 records
  at once and then one every 5 s.
- An operator learns the file and line in Go's source that wrote the line, and
  not its text. To read the text, the operator must reproduce the fault outside
  strata.
- A request header that `GODEBUG=http2debug` makes Go log no longer reaches
  standard error.
- A fatal line from Go can be dropped by the limit (Assumption 4).

## What this does not decide

- **Other writers to standard error.** Go's runtime writes a panic and a fatal
  error to standard error directly, not through the `log` package.
- **The window after `restore`** (Assumption 7). Two changes would close it, and
  each would change an owner decision of 2026-12-17:
  - close the store's idle connections before `restore` runs. That adds a close
    to `internal/store`'s API or to its callers, which decisions 8 and 9 do not
    include;
  - do not restore in the binary path, so that `run` and `execCommand` leave the
    standard logger routed until the process ends. Decisions 8 and 9 have them
    defer `restore`.
- **The cause of a body that breaks off** (ADR 0053, *What this does not
  decide*). It is an error value, not a log line.
- **The proxy from the environment** (ADR 0053).

## Sources

Go's source as installed here, release 1.27.4.

- `log/log.go`, lines 42 to 51: the flags, with `Lshortfile` "final file name
  element and line number: d.go:23". Lines 53 to 56: "Each logging operation makes
  a single call to the Writer's Write method", and the `Logger` "guarantees to
  serialize access to the Writer". Lines 145 to 160: the header `file:line: `.
  Lines 215 to 222: `???` and 0 when the caller is not found. Lines 166 to 185:
  the buffer pool that each line's bytes come from. (§1, §2)
- `log/slog/logger.go`, lines 57 to 74: `SetDefault` replaces the standard
  logger's output and sets its flags to 0. (§3)
- `net/http/transport.go`: line 2663, the unsolicited response; line 1213,
  `log.Fatalf`; line 98, `Transport`, which has no field for a logger.
  (*Context*)
- `net/http/internal/http2/transport.go`, lines 1879 to 1884 and 2969 to 2985;
  `net/http/internal/http2/http2.go`, lines 51 to 57. (*Context*, Assumption 8)
