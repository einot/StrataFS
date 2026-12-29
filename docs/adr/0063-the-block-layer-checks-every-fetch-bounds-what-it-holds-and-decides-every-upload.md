# 0063. The block layer checks every fetch, bounds what it holds, and decides every upload

**Status:** Accepted on 2026-12-22. This ADR said that it would stay Proposed until ADR
0062 had passed its security review and was Accepted. ADR 0062 was Accepted on 2026-12-21.
The owner decided this ADR's five questions, O1 to O5, on 2026-12-21 (§17).
**Date:** 2026-12-18
**Revised:** 2026-12-22 — cross-reference only: §9's *Connections* now points to ADR 0054
§5, which decides when the S3 client closes its idle connections. No decision moved.
**Revised:** 2026-12-22 — §4 said that the sealer's `Open` does not check the upper limit
of the length. That contradicted ADR 0062 §3 and §13, which this ADR may not weaken, so
it is corrected in place. §16 gives the golden vectors of the plain mode to P2, says what
P2 leaves out, and names what must exist before the release. Assumption 4 follows ADR
0062 §13, and Assumption 25 is new.
**Revised:** 2026-12-22 — §16 only. P3 also gets the published vectors of the primitives
and the `purego` run in CI, which ADR 0062 §14 asks for and no pull request had. §16 says
which properties of ADR 0062 §14 P3 shows, and which it leaves. No decision moved.
**Revised:** 2026-12-23 — before the code of P4, which holds the cache and the knowledge.
§18 is new and pins the names that P4's tests use. Corrected in place: what the cache's
shares promise, and who may keep a slice (§6, §9); what each event does to an entry, and the
memory of an entry, which is now measured (§7); `Forget` after an overflow (§2); when
`block repaired` is logged (§10); and property 14 (§15). §16 says what P4 shows.
Assumptions 4, 7, 8 and 9 follow, and Assumptions 26 to 30 are new. After the code of P4
was built and measured, §6 also says what memory the cache keeps above its budget. The
table of §7, its bounds, the format and the owner's decisions O1 to O5 did not move.
**Revised:** 2026-12-23 — before the code of P5, which holds the flights and the scheduler.
§19 is new and pins the names that P5's tests use. Corrected in place: the order in which a
call is judged, the order of prefetches, what a promotion means, what wants a flight, and
how a flight ends (§9); a panic and `runtime.Goexit` (§2, §10); what the counters count
(§10); what `StopPrefetch` withdraws, and what `Close` does first (§12); and properties 24,
25, 34, 45 and 46 (§15). The layer's table moves from P6 to P5 (§16). §8 has a note for P7.
Assumptions 31 to 39 are new. The two tables of states, the defaults of §13, the format and
O1 to O5 did not move.
**Revised:** 2026-12-23 — before the code of P6, which holds the `Layer` without `Store`.
§20 is new and pins the names that P6's tests use. Settled in place: the form of an error, the
order of the refusals, and an `Open` that fails without `seal.ErrCorrupt` (§2); the steps of a
flight, and what counts after it was abandoned (§4); which bodies a plain flight copies (§6);
the contracts of `Objects` and `Tier`, which slice the tier is offered, the keys of a log
record, a logger that panics, and two rules for the counters (§2, §10). Properties 5, 6 and 7
are more exact, and 50 to 53 are new (§15). §16 says what P6 holds and shows. Assumptions 40
to 51 are new. The tables of states, the defaults of §13, the format and O1 to O5 did not
move.
**Revised:** 2026-12-23 — before the code of P7, which holds `Store` and the counters. §21 is
new and pins the names that P7's tests use. Corrected in place: what a `Store` takes from the
one that it joined, which was too much (§8); a second look at the knowledge after a `HEAD`
(§8); what a `Store` on a read-only bucket gives (§2); and which waiting calls `Close` can
answer at once (§12, property 46). Settled in place: the steps and the errors of a `Store` (§2,
§8), what each counter counts and when (§10), and one more look at a flight's `ctx`, for a
counter only (§4). Properties 1, 19, 35 to 37, 39, 40, 44 to 46 and 48 are more exact, and 54
to 60 are new (§15). §16 says what P7 shows. Assumptions 52 to 63 are new. The tables of
states, the table of §8, the defaults of §13, the format and O1 to O5 did not move.
**Revised:** 2026-12-23 — cross-references only, for ADR 0064 and two rules of §5. `Splice`
departs from rule 4, with the bound of its §8. In rule 5, "each name once" is once for each
key of its §11. Above level 0, a block names one child at most 1,310 times. So three levels
make about 2.8 × 10^9 leaves, and not 4.4 × 10^9. The cap that §16 asks for before the
release is 16,777,216 (its §9). No decision moved.
**Revised:** 2026-12-23 — the result of O4, and the owner's waiver of its second store (§17,
O4). The 64 KiB metadata block is confirmed, and §13 says so. The rule itself did not move.
**Revised:** 2026-12-23 — cross-reference only, for ADR 0065. Its §2 replaces the
sentence of §3 that every decoder checks its own magic and version, for inode-file blocks only. They have
neither, and the rules for each record take their place. §3 and Assumption 5 each point there.
**Revised:** 2026-12-24 — for ADR 0067. §5 gives the largest size of `fsinfo`. §2 says that an `Open`
which fails without `seal.ErrCorrupt` can also have met a body in a form that this release does not
know. The behaviour of the layer, the tables of states and the defaults did not change.
**Revised:** 2026-12-25 — for ADR 0073, which compresses blocks. A second upload can now write other
bytes that open to the same plaintext, so §8 and §16 rest on that. `Open` always returns new memory,
so a plain fetch copies nothing before it (§6). What a fetch and an upload reserve depends on the
configuration (§9). §3 to §5 have the new sizes and checks. §10 gains `CompressFaults` and one record,
which each layer writes at most once. `Tier.Put` says what a kept body costs in memory (§10). §14 names
an exemption that ADR 0073 grants. A body in a form that this release does not know now fires
`VerifyFailed` if it came from the store, and one from the tier is dropped (§2, §4). ADR 0067 had left
both as they were. §13, §15, §20, the Assumptions and the Consequences follow. No table
of states, no default and none of O1 to O5 moved. After a review of the same day: the least length
is judged after the form (§4), and one overflow of `Suspect` has no record (§7, §10).
**Revised:** 2026-12-27 — for ADR 0068. §17, O4, says where the `PUT` times of 2026-12-23 are: in ADR
0068, *Context*. A consistency point fetches nothing there, but the calls beside it do. So §9, §12 and the
reasons of tests 33 and 45 now say who fetches while uploads run and during a stop. §6 says that ADR 0068
holds old metadata blocks, and no data chunks, until a point is stored. The behaviour of the layer, the tests themselves, the tables of
states and the defaults did not change.
**Revised:** 2026-12-28 — `Uploads` stays 32 after the owner's measurement of that day, and is no longer provisional. By the rule of the
table in §13 it would be 128. ADR 0068, Assumption 43, says why it departs from that rule. No default changed.
**Revised:** 2026-12-28 — for ADR 0068, part P6c. §12 said that prefetch stops when a clean shutdown begins. It now
stops after the up to 10 s for the running calls, and still before the final consistency point (ADR 0068, Assumption
57). The layer itself, its table and its tests did not change.
**Revised:** 2026-12-28 — for ADR 0069 §5. A `Fetch` that fails inside strata now matches a new error, `ErrFault` (§2, §20). Before, no
other package could tell it from a failure of the store. Part P7b of ADR 0069 brought it. No rule, no table of states and no default changed.
**Revised:** 2026-12-29 — cross-references only. Compression now comes in four parts, and the first of the three that are left, C2a,
brings what the layer does with a form that it does not know (§16; ADR 0073 §18). The S3 client no longer speaks HTTP/2, so §9 names no
exception for it (ADR 0053 §1). The behaviour of the layer, its tests, the tables of states and the defaults did not change.
**Revised:** 2026-12-29 — cross-reference only, for ADR 0070. §13 left open whether `--check` gets latency rows. It gets none.
**Revised:** 2026-12-29 — for the block version of ADR 0073, by the owner's decision of that day. The first byte of a body is its block
version. The notes above say *form* for what this text now calls the block version. A block version that the filesystem cannot hold is damage
(§4). The states, the events, the sizes and the defaults did not change.
**Revised:** 2026-12-29 — for the owner's decision of that day that compression, prefetch and the flash cache leave v0.3 (ADR 0061, *Context*). The layer
does not change. In v0.3 nobody calls `Prefetch`, no mount gives it a `Tier`, and every block is stored as it is or encrypted. §16 says which parts are for
the next release.
**Issue:** #15; with #106, #111, #201, #228 and #278

## Context

**What forced a decision now.** The block layer is phase 1 of `docs/DESIGN.md` §14.
Everything else in v0.3 reads and writes blocks through it. ADR 0061 §9 gives this ADR
its scope, and ADR 0062 §13 gives it the sealer, which names, seals and opens a block.

**What the proof of concept does.** Read at `9faf93b`, in `internal/blobfs`:

- `loadChunk` asks the cache, then the store. It verifies the bytes unless
  `--verify-chunks=false`. Two reads of one chunk at the same time make two `GET`s.
- `putChunk` skips a `Known` chunk, sends a `HEAD` for an `Unknown` one, and uploads a
  `Suspect` one (ADRs 0040 and 0048).
- The map of chunk hashes to states only grows (#106, #201).
- The cache holds one kind of block and has one budget (ADR 0004).
- A snapshot is one object that decodes into the whole namespace. Its limit counts JSON
  bytes, so a small hostile one can need several GiB when it is decoded (#228).

**What is different in v0.3:**

- There are four kinds of block under two prefixes, and two modes.
- Metadata is read in blocks, so the cache and the fetch path now serve it too.
- Prefetch will be on by default (ADR 0071), so some fetches matter less than others. Since 2026-12-29 it is not in v0.3, but in the next release.
- v0.3 deletes no block (ADR 0061 §3).

**The owner's decisions that bind this ADR:**

- `--verify-chunks` is removed at the cutover, so every fetch is verified (D13).
- An unconditional `PUT` is the default, with a bounded known set (decision 7 of
  2026-11-05, ADR 0061 §4).
- The flash cache is never evidence that a block is in the bucket (D20 to D24).
- Each kind of block has its own name key (2026-12-18, ADR 0062 §3).
- Two of the owner's decisions on ADR 0062, of 2026-12-21, reach this layer. R3 caps the
  `max-chunk` of a plain filesystem, at a value that ADR 0064 proposes. R7 puts the
  bucket's bytes in the flash cache, so ciphertext in an encrypted filesystem (§10).
- strata uses only the Go standard library.
- **O1 to O5**, as the session gave them. The session asked: "Do you accept all five
  recommendations for ADR 0063?" The owner answered on 2026-12-21: "Accept all five". So
  each question is decided as this ADR recommended it. §17 records each one, with its facts
  and the alternative that was not chosen.

**What this constrains.** `internal/seal` and `internal/block`, which are new.
`internal/store`'s connection settings. ADRs 0064 to 0072. `docs/DESIGN.md` §3, §5, §7
and §14. It changes nothing in `internal/vfs`.

**The figures.** Every figure below is derived, or is a choice, except the memory of the
cache in §6 and of an entry in §7. The session measured those on 2026-12-23 (Assumptions 7
and 8).

## Decision

### 1. Two packages

| Package | What it holds | Imports from strata |
|---|---|---|
| `internal/seal` | ADR 0062 §13: kinds, names, the key, the configuration object, and both sealers. This ADR adds one error to it (§2) | `policy`, `fsm` |
| `internal/block` | This ADR: fetch, store, the cache, knowledge, the scheduler, and counters | `seal`, `store`, `fsm` |

- **Who calls `internal/block`.** The trees (ADRs 0064 to 0066), the consistency point
  (ADR 0068), prefetch (ADR 0071) and `verify` (ADR 0070). `cmd/strata` and the mount
  make the one `Layer` and close it.
- **Only `internal/block` reads or writes an object under `b/` or `m/`.** A command may
  list those keys.
- **It knows nothing of NFS or of a block's contents.** It returns its own errors, and
  the backend turns them into `vfs` errors. It decodes nothing.
- **`fsinfo` and `strata-config` do not pass through it.** They are not blocks. ADR 0067
  uses the sealer for them.

### 2. The interface

```go
package block

// Objects is all that the layer may ask of a bucket. Every store.Store is one.
// It has no Delete, so this layer cannot delete a block.
//
// Every method is safe for concurrent use, and returns soon after its ctx ends,
// since Close waits for it. Get obeys store.WithMaxBytes, as store.Store does. No
// method may call a method of the Layer.
type Objects interface {
	Get(ctx context.Context, key string) ([]byte, error)
	Head(ctx context.Context, key string) (store.ObjectInfo, error)
	Put(ctx context.Context, key string, data []byte) error
}

// ReadOnly makes Objects of a reader. Its Put returns store.ErrUnsupported, and asks r
// nothing.
func ReadOnly(r store.Reader) Objects

// Ref names one block: what it holds, and its name.
type Ref struct {
	Kind seal.Kind
	Name seal.Name
}

func (r Ref) Key() string // the kind's prefix, then the name as 64 lowercase hex characters

// Options configures a Layer. Objects and Sealer are required. A zero value of any
// other field but CacheBytes selects the default of §13.
type Options struct {
	Objects        Objects
	Sealer         seal.Sealer
	Log            *slog.Logger // nil logs nothing
	CacheBytes     int64        // 0 caches nothing
	Fetches        int          // GETs at once
	Uploads        int          // stores at once
	FetchBytes     int64        // memory reserved for fetches at once
	UploadBytes    int64        // memory reserved for stores at once
	KnownEntries   int
	SuspectEntries int
	HeadData       bool // ask with HEAD before the PUT of a data block
	HeadMeta       bool // the same for the other kinds
	Tier           Tier // nil for none
}

func New(o Options) (*Layer, error)

func (l *Layer) Name(k seal.Kind, plaintext []byte) (Ref, error)
func (l *Layer) Fetch(ctx context.Context, r Ref) ([]byte, error)
func (l *Layer) Prefetch(ctx context.Context, r Ref) bool
func (l *Layer) Store(ctx context.Context, want Ref, plaintext []byte) error
func (l *Layer) Forget(r Ref)
func (l *Layer) Stats() Stats
func (l *Layer) StopPrefetch()
func (l *Layer) Close()
```

Every method is safe for concurrent use.

**`New`** returns an error and a nil `*Layer` if `Objects` or `Sealer` is nil, or if a number
is negative. The error names the field. `New` makes no request.

**`Name`** returns the `Ref` that `plaintext` has as kind `k`. It makes no request,
changes nothing, and does not look at block knowledge. It works on a closed layer too:

- An invalid kind or a plaintext above the kind's limit gives an error that matches
  `ErrInvalid`. `Name` checks both itself, before it calls the sealer. The limit is
  `Sealer.Config().MaxChunk` for `data`, and 65,536 for the other kinds (§3). It is not
  `MaxBody`, which is 1 more in a plain filesystem and 17 more in an encrypted one.
- Any other error of `Sealer.Name` is returned as it is.
- With an error, the `Ref` is zero. The error is not an `*Error`, since there is no `Ref` to
  put in one.

**`Fetch`** returns the plaintext of the block:

1. The bytes have passed every check of §4. An error comes with a nil slice. The slice of an
   empty block can be nil too, so only the error says whether the call failed.
2. The slice is shared with the cache and with other callers. Nobody may change it or
   append to it. Its capacity equals its length, so an append copies.
3. A caller may keep it as long as it likes. What it keeps is the caller's memory to
   count, and not this layer's (§6).
4. A hit returns even if `ctx` has ended. A miss whose `ctx` has ended returns
   `ctx.Err()` and makes no request.
5. A failure is not remembered. The next `Fetch` asks the store again.

**`Prefetch`** asks for a block that nobody waits for (§9). It never waits for a fetch. It
returns true if the block is queued to be fetched, or is being fetched. It returns false in
these cases:

- the block is cached, or the `Ref` is invalid;
- `ctx` has ended, or prefetch has stopped;
- a new flight is needed, and prefetch has no slot, the block is too large to prefetch, or
  the prefetch queue is full (§9).

True is no promise that the fetch happens. A queued prefetch can wait for as long as demand
waits. A failure is seen only in the counters, and in the log if the block was missing or
damaged (§10). When `ctx` ends, the request is withdrawn.

**`Store`** makes sure that the block is in the bucket:

1. **nil means that the block may be referenced.** This mount's `PUT` of it succeeded, or
   the block was `Known`, or `HEAD` is on and found it (§8). The `PUT` is this call's own,
   or that of a `Store` that this call joined. A consistency point swaps `fsinfo` only after
   every `Store` has returned nil (ADR 0068).
2. `want` comes from `Name`. `Store` reads `plaintext` once, into a copy of its own, and
   gives that copy and `want.Name` to `Seal`. `Seal` names its own copy of those bytes,
   and refuses if that name is not `want.Name`. Then `Store` uploads nothing and returns
   `ErrChanged`.
3. `Store` does not read `plaintext` if the block is `Known`, or if it takes the answer of
   another `Store`'s `PUT`. So a `plaintext` that does not have the name `want` is found only
   by a `Store` that seals. The block that `want` names is stored all the same.
4. The caller may not change `plaintext` until `Store` returns. `Store` keeps no
   reference to it afterwards.
5. On any error the block may or may not be in the bucket. The caller calls `Store`
   again at its next consistency point.
6. A `Known` block gives nil even if `ctx` has ended. Any other block whose `ctx` has ended
   gives `ctx.Err()`, with no request.
7. While this call's own `HEAD` or `PUT` runs, `Store` returns only when that request has
   returned. The request runs in the caller's goroutine.

`want` reaches the sealer only to be compared. `Seal` names the bytes that it encrypts,
and never seals under the name that it is given. So ADR 0062 §13's second invariant
holds.

**Why `Store` copies before `Seal` does.** The cache needs the plaintext, and an encrypted
`Seal` returns only ciphertext. If `Store` copied `plaintext` after `Seal` had read it, a
caller that broke rule 4 could make the cached bytes differ from the named ones. With one
read into `Store`'s own copy, the cached plaintext is exactly the bytes that `Seal` named
and sealed. A caller that changes its buffer during that read gets `ErrChanged`, or a
block that is whole and consistent.

**`Forget`** removes the `Known` entry of a block, if it has one. The block is then
`Unknown`, or `Suspect` if the `Suspect` bound has overflowed (§7). It leaves a `Suspect`
block `Suspect`, and does not touch the cache. It ignores an invalid `Ref`. On a closed layer
it works as before, since it makes no request (§12). Nothing in v0.3 calls it outside tests.
It is there for #111 (§11).

**`StopPrefetch` and `Close`** are in §12, and **`Stats`** is in §10.

**The errors:**

```go
var (
	ErrMissing = errors.New("no object")
	ErrDamaged = errors.New("damaged")
	ErrInvalid = errors.New("invalid reference or plaintext")
	ErrChanged = errors.New("the plaintext does not have the name it was given")
	ErrClosed  = errors.New("the block layer is closed")
	ErrFault   = errors.New("a fetch failed inside strata") // since 2026-12-28; only from Fetch
)

// Error is what Fetch and Store return, as a *Error, except when the caller's
// context ended. Calls of Fetch that waited for one flight share one *Error, so
// nobody may change it. Each call of Store makes its own.
type Error struct {
	Op  string // "fetch" or "store"
	Ref Ref
	Err error
}

func (e *Error) Error() string // holds the key, the kind's String and the text of Err
func (e *Error) Unwrap() error // Err
```

**Who makes the `*Error` of a `Fetch`.** A store error can match
`context.DeadlineExceeded`, so `errors.Is` cannot tell it from the end of the caller's own
`ctx`. The place where an error is made decides:

- The code of the flight returns every failure as a finished `*Error` with `Op` `"fetch"`,
  also in a flight that a `Prefetch` started. `Fetch` passes it on.
- `Fetch` puts `ErrClosed` and the constant error of a panic in an `*Error` of its own. It
  compares both with `==`. It wraps the second together with `ErrFault`.
- Anything else is the caller's own `ctx.Err()`. `Fetch` returns it bare.

**Who makes the `*Error` of a `Store`.** Each call makes its own, with `Op` `"store"` and its
own `want`. A call that joined another can have another kind, since the join is by object key
(§8). So the two share the cause, and never the `*Error`. §8 says which error a `Store`
returns when its upload ends.

This ADR adds one error to `internal/seal`, as ADR 0062 §13 allows:

```go
package seal

// ErrNameMismatch is wrapped by the error of Seal when the name of its copy of
// the plaintext is not want. Seal then returns no body.
var ErrNameMismatch = errors.New("the plaintext does not have the name it was given")
```

- **Why a sentinel.** ADR 0062 §13 names no error for this refusal. Without one, `Store`
  could not tell it from another failure of `Seal`. The text of an error is not an
  interface.
- **It weakens no invariant.** `Seal` refuses in the same cases as before. Its error now
  also says which case it was.

**What each failure gives.** `Store` refuses an invalid `want` and an oversized plaintext
itself, before it calls `Seal`. So any other failure of `Seal` is a fault in strata:

| What happened | `errors.Is` or `errors.As` finds | Block knowledge |
|---|---|---|
| No object under the key | `ErrMissing` and `store.ErrNotFound` | `GetNotFound` |
| The object is longer than the limit | `ErrDamaged` and `*store.TooLargeError` | `VerifyFailed` |
| The body does not open, or does not have the name | `ErrDamaged` and `seal.ErrCorrupt` | `VerifyFailed` |
| The body has a block version that this release does not know, and not only its first byte is wrong (ADR 0073 §5) | `seal.ErrNewer`, and none of the six above | `VerifyFailed` |
| `Open` failed for any other reason | `ErrFault` and the sealer's error, and none of the other five above | no event |
| The store failed: no answer, a 5xx after its tries, a refused credential | the store's own error, and none of the six above | no event |
| A `Store` on a read-only bucket that reaches the `PUT` | `store.ErrUnsupported` | no event |
| A zero name, an invalid kind, or a plaintext above the limit | `ErrInvalid` | no event |
| The name that `Seal` computed differs from `want` | `ErrChanged` and `seal.ErrNameMismatch` | no event |
| `Seal` failed for any other reason | the sealer's error, and none of the six above | no event |
| The caller's own `ctx` ended before the flight had a result, or before the `Store` had one (§8) | `ctx.Err()`, not inside an `Error` | no event |
| The layer is closed | `ErrClosed` | no event |
| The code of a flight panicked, or called `runtime.Goexit` (§9) | `ErrFault` and one constant error, and none of the other five above | no event |

- **Where a row names two errors**, the `Err` of the `*Error` matches both.
- **The layer has no read-only mode.** Over `ReadOnly`, `Store` runs §8 unchanged. So a `Known`
  block gives nil, and so does a block that a `HEAD` finds. Both are in the bucket. Only a
  `Store` that comes to the `PUT` is refused, and the reader sees no write.
- **The order of the refusals.** `Fetch` and `Store` look first whether the layer is closed,
  and then whether an argument is invalid. After that, §9's list decides for `Fetch`, and §8's
  steps for `Store`. So an invalid `Ref` gives `ErrClosed` on a closed layer, and `ErrInvalid`
  if only `ctx` has ended. `Prefetch` returns false for an invalid `Ref` before it asks the
  scheduler.
- **An `Open` that fails without `seal.ErrCorrupt` is not called damage.** It is a fault of this
  process, or, if it matches `seal.ErrNewer`, a block version that this release does not know
  (ADR 0067 §3). The layer logs neither. ADR 0069 logs the second. A fault of this process means
  that Go refused to make a key or a cipher (ADR 0062 §13, invariant 16). Nothing is cached or
  offered to the tier.
- **Why an unknown block version fires `VerifyFailed`.** The object under that key was not verified, so it must
  not count as `Known`. An object that was overwritten with other bytes most often has an unknown block version
  too, since 252 of 256 first bytes are one. Without the event, a writable mount that knows the block
  would never upload it again, and the repair of ADR 0040 would be lost. Only a writable mount uploads,
  and it knows the level of the filesystem, so nothing newer can be there after a correct raise (ADR 0067
  §3). If somebody put an old `fsinfo` back, a newer block version can be there (ADR 0067 §1). The upload then puts
  a body there that every release reads. In a read-only mount the event has no effect that anybody sees.
  `Damaged` does not count it. The layer writes no record for it, also not at the first overflow of §7.
- A store error can match `context.DeadlineExceeded` while the caller's context is alive
  (ADR 0050 §2). A caller that gets an `*Error` knows that its own context did not end the
  call.
- `Error`'s text holds the key, the kind and the cause. A name is not secret (ADR 0062
  §11). No error that this layer or the sealer makes holds plaintext or key material. A store
  error is passed on as it is, and can quote what a server sent. ADRs 0037 and 0053 govern its
  text.

### 3. Kinds, keys and sizes

| Kind | Prefix | Plaintext at most | Stored at most, plain | Stored at most, encrypted |
|---|---|---|---|---|
| `data` | `b/` | `max-chunk`, 1,048,576 by default | 1 more | 17 more |
| `indirect`, `inode-file`, `dirent` | `m/` | 65,536 | 65,537 | 65,553 |

The limits are ADR 0062 §12's, and `Sealer.MaxBody` gives the last two columns. The first byte of
each body is its block version, and a compressed body is within the same limit (ADR 0073 §3). The kind
alone selects the prefix. No caller gives a key or a prefix.

**What the kind does in each mode.** In an encrypted filesystem, a block that is asked for
as another kind is damaged, because the kind is in its name key and its body key. In a
plain filesystem the name is the hash of the bytes alone. There, an `indirect` block that
is asked for as a `dirent` passes this layer. So every decoder still checks its own magic
and version (§5). An inode-file block has neither, and ADR 0065 §2 gives the rules that take
their place.

### 4. Every fetch is verified

There is no option to turn this off. A fetch from the store makes these checks in order,
and stops at the first that fails:

| Check | Plain | Encrypted |
|---|---|---|
| Length | at most `MaxBody`, by `store.WithMaxBytes` before the body is read whole, and at least 1 byte | the same |
| Block version | 0, or 2 with `deflate`. Another known one is damage. One that strata does not know is judged as ADR 0073 §5 says | 1, or 3 with `deflate`. The rest is the same. So a regular block is damage here |
| Least length of the version | 1 byte for version 0, and 5 for version 2 | 17 bytes for version 1, and 53 for version 3 |
| Tag | none | AES-256-GCM, over the kind and the name |
| Expansion, if the body is compressed | exactly the length that it names, within the limit of the kind | the same |
| Name | SHA-256 of the plaintext | HMAC-SHA-256 of the plaintext, under the kind's name key |

**v0.3 knows only versions 0 and 1**, whatever the word in `strata-config` is. It judges versions 2 and 3 as any other that it does not know, and expands
nothing (ADR 0073 §18, §19).

The sealer's `Open` makes every check itself, the upper limit of the length included (ADR
0062 §3). `store.WithMaxBytes` applies the same limit earlier, so that a longer body is not
read whole. A body from the tier has no such reader, so `Open`'s check is the one that
counts there (§10). Only plaintext that passed all of them is given to a caller, cached or
counted as a success.

**A block that is cut short** has no check of its own. Two cases differ:

- **The object in the bucket is short.** It is damaged, since its name does not match.
- **The transfer was cut.** The store tries again and then returns its own error (ADR
  0050). That is a store failure, and says nothing about the object.

**Damage is not retried here.** Damage does not repair itself, and each retry costs a
whole `GET`. ADR 0070's `verify` can call `Fetch` twice, since no failure is remembered.

**A cache hit is not verified again** (§6). A hit in a local cache tier is (§10).

**What a flight does, in order.** All of it runs in the flight's one goroutine, with no lock
held. The layer starts no other goroutine for it:

1. Ask the tier, if there is one, with the flight's `ctx`.
2. If the tier had a body, open it. If it passes, end with the plaintext. No event fires, and
   nothing is offered.
3. If the tier's body is damaged, or has a block version that strata does not know, call `Drop`, log it, and go
   on. This happens whatever the store then answers.
4. Read the flight's `ctx`, once. If it has ended, end here, with no `GET`, event or record.
5. `Get` the object from the store, under `store.WithMaxBytes` with `MaxBody` of the kind.
6. Open the body.
7. Fire the one event of §2's table, if the row has one.
8. Log a failure that has a record (§10). If the event of such a failure was the first overflow
   (§7), log that next.
9. If the block is good, offer the body to the tier.
10. Return. The scheduler then caches the plaintext and wakes the waiters (§9).

- **Damage is an error that wraps `seal.ErrCorrupt`**, and nothing else is. An error that matches
  `seal.ErrNewer` is about the body too. So a body from the tier with that error is handled as a
  damaged one, and the store decides. A local file whose first bytes are wrong would otherwise hide a sound
  object of the bucket. A body from the store ends the flight with that error, after the event (§2).
- If `Open` fails for another reason, the flight ends with that error, also for a body from the tier.
  Then there is no `Drop`, no record and no `GET`. The store's body would meet the same fault.
- **After step 4, the answer decides, and not the `ctx`.** A flight can be abandoned, or the
  layer closed, while the `GET` runs. If a good, damaged, too long or absent object is
  reported all the same, it has its normal event, record, offer and place in the cache. The
  answer is true of the bucket, whoever still waits. Any other error fires nothing.
- **One count reads the `ctx` again.** After a `GET` that failed for another reason than an
  absent or too long object, the flight reads its `ctx` once more. That decides only whether
  `GetErrors` rises (§10). It changes no result, event, record or offer.
- **Each step happens once for each flight**, and not for each waiter. All of them are done
  before a waiter that stayed returns.

### 5. Bounds on what the bucket can make strata hold

Anyone who can write the bucket, or who answers for the endpoint, chooses the bytes. This
section succeeds ADR 0051 §2 and §3 for format 3 and answers #228 for blocks.

**What this layer bounds:**

| What | Bound |
|---|---|
| One body | `MaxBody` of its kind, refused before it is read whole |
| One plaintext | the limit of its kind (§3). A compressed body can be much shorter than its plaintext, so the expansion stops at that limit (ADR 0073 §5) |
| All fetches at once | `Fetches` and `FetchBytes` (§9) |
| What is remembered | the cache (§6) and block knowledge (§7) |

**What the decoders must keep.** This layer gives a decoder at most 65,536 bytes. ADRs
0064 to 0066 keep these rules for every metadata block, and each names the test that
shows it:

1. **No allocation from a number that was only read.** A count or a length is first
   compared with the bytes that are left.
2. **The decoded form is at most 8 times the plaintext, plus 4 KiB.** That is at most 528
   KiB for one block. The count includes slices, strings and their headers.
3. **The depth of a walk is bounded before it starts.** Each step goes to a level exactly
   one lower. ADR 0064 sets the largest `depth`, and a larger one is damage.
4. **A walk holds at most one decoded block for each level**, and the block that it is
   handing out. It never holds a whole tree.
5. **The same name can appear many times.** One `indirect` block can name one child 1,638
   times. Three such levels make about 4.4 × 10^9 leaves from a few small objects. So a
   walk of a whole tree is bounded in memory by rule 4, but not in time. `verify` and the
   v0.4 mark visit each name once.
6. **A cache of decoded blocks counts their decoded size** in a budget of its own.
7. **Every decoder has a fuzz test**: no input makes it panic or pass rule 2.

`fsinfo` is not a block. It is at most 65,536 bytes, and ADR 0067 §4 keeps rules 1 and 2 for it.

**Why this closes #228.** Its cause is one object that decodes into the whole namespace.
In format 3 the largest thing that is decoded at once is one metadata block. #228 itself
stays open until the code of ADRs 0064 to 0067 keeps the rules, and for the proof of
concept until ADR 0069 removes it.

### 6. The memory cache

The cache carries ADR 0004 over, with five revisions.

**What stays:**

- An entry cannot change while it is cached, and its capacity equals its length.
- A hit gives the shared slice, is not verified again, and is never invalidated. A name's
  bytes cannot change.
- It is an LRU with a budget in bytes, `--cache`, 256 MiB by default. A hit, an insertion
  and a `put` of a block that is present are each a use.
- An entry whose charge is larger than the whole budget is not stored, and evicts nothing.
  An entry whose charge equals the budget can be stored.
- A `put` of a block that is present keeps the entry and charges nothing.
- The mutex is a leaf. Every copy is made before it is taken, and nothing is logged under
  it.

**The revisions:**

1. **The key is the kind and the name.** In an encrypted filesystem a wrong kind must
   fail. With the name alone as the key, the cache would serve a block as another kind
   whenever the right kind was read first. Then an error in a reference would show only
   on a cold cache. In a plain filesystem the same rule keeps `b/` and `m/` apart.
2. **The charge is the length plus 256 bytes.** ADR 0004 counted the length alone, which
   is exact enough for chunks. A `dirent` block of a small directory can be 60 bytes, and
   its map entry and list element cost more than that. An empty plaintext is an entry with
   a charge of 256. So a budget of exactly `max-chunk` does not cache a full chunk.
3. **Metadata and data have a share each.** The metadata share is a quarter of the budget,
   in integer division, and the data share is the rest. There is an LRU list for each:
   - Either may use what the other leaves free.
   - While the total is above the budget, evict the least recently used entry of data if
     data is above its share. Otherwise, evict the least recently used entry of metadata.
   - So a class is evicted from only while it is above its share. The most recently used
     entries of a class, as many as fit in its share together, are always held. No amount
     of the other class evicts them.
   - Eviction takes whole entries, so a class can end below its share. With a budget of
     4,096, let metadata hold two entries of 600 and data four of 768. The total is 4,272
     and data is not above its share. One metadata entry goes, and metadata holds 600 of
     its 1,024.
   - A new entry has no protection. If a block is larger than the share of its class, and
     the other class fills its own share, the block is evicted by its own `put`.
4. **An entry is not always a copy.** ADR 0004 §1 always stores a copy. Here `put` takes
   ownership: the caller promises that nobody writes to the array afterwards. If the
   capacity of the slice equals its length, the cache keeps it. Otherwise the cache makes an
   exact copy. ADR 0004 wanted an entry that nobody can change, and that holds either way.
   - **`put` always returns a slice whose capacity equals its length.** It is the entry that
     was present, the new entry, or the exact slice of a block that was not stored. `Fetch`
     returns that slice.
   - **Who can promise.** `Store` can, for its own copy of the plaintext (§8). A fetch can,
     since `Open` returns new memory in both modes (ADR 0062 §13, invariant 4).
   - **A flight makes no copy of its own.** It gives `Open` the body as it came, from the store
     or from the tier (§10). No contract says that nobody else holds those bytes. But `Open`
     checks the bytes that it returns, and not the ones that it was given. So the bytes that were
     checked are the bytes that are cached.
   - **A body above `MaxBody`** is refused by `Open` before it copies anything, with
     `seal.ErrCorrupt`. Only a tier, or a store that ignores the limit, can give one, and
     its length is then somebody else's choice.
   - **What it saves.** Every `Store` and every fetch save the copy that ADR 0004 makes. In a plain
     filesystem, `Open` makes one of its own for a block that is not compressed. The SHA-256 of
     the same bytes costs more.
5. **A budget of 0 caches nothing.** ADR 0004 §2 reads 0 or less as 256 MiB, and so does
   `--cache` today. ADR 0069 decides what the mount gives to `New` for `--cache 0`. The
   cache needs no special case, since every charge is above 0.

**The cache counts no hits and no misses.** The layer counts one for each `Fetch` (§10), and
it can look twice in one `Fetch`.

**Why a quarter.** At the default that is 64 MiB, about 1,000 full metadata blocks. At the
envelope of `docs/DESIGN.md` §15, the inode file's 240 indirect blocks need about 15 MiB
of it. The rest holds about 780 inode-file blocks, which describe about 200,000 inodes.
All of this is derived.

**What enters the cache.** Every fetch that succeeds, and every `Store` that uploaded. A
`Store` that skipped adds nothing, because it did not read the bytes. `replace` of ADR
0040 §3 is not carried over: bytes in this cache have always been verified or sealed here.

**What the budget does not count.** Two things:

- **A block that was evicted while a caller still holds it.** So a caller copies what it
  needs out of a block and lets go of it before it waits on anything else that is slow. ADR
  0064 keeps this for reads. ADR 0068 departs from it for changes: strata holds each old
  metadata block that a change needs until a point has stored the change (its §3). It lets
  go of an old data chunk as soon as the bytes are copied. Its §8 counts both.
- **The map's memory after many small blocks.** An eviction gives back the 256 bytes of the
  entry, but a Go map does not shrink when entries are deleted. So the memory can stay
  above the budget once large blocks replace small ones. In what was measured, the excess
  was at most about a third of the budget (Assumption 7). It is bounded, since at most
  budget/256 entries fit. It lasts until the mount ends. The cache does not rebuild the
  map: that is more code, and a pause under the lock, for a rare case.

### 7. Block knowledge, with a bound

**What it is.** What this mount believes about an object in the bucket, as ADRs 0040 and
0048 define it. Only `Store` reads it.

**The key is the object key**, so the prefix and the name, and not the kind. Knowledge is
about an object. In a plain filesystem two kinds of metadata with equal bytes are one
object, and damage seen through one kind must be known for the other.

**The table**, on `internal/fsm`, named `blockKnowledge`:

| Event | From `Unknown` | From `Known` | From `Suspect` |
|---|---|---|---|
| `Stored`: this mount's `PUT` succeeded | `Known` | `Known` | `Known` |
| `Verified`: a fetch from the store passed every check | `Known` | `Known` | `Suspect` |
| `VerifyFailed`: a fetch from the store found damage, or a block version that strata does not know (§2) | `Suspect` | `Suspect` | `Suspect` |
| `GetNotFound`: a fetch from the store found no object | `Suspect` | `Suspect` | `Suspect` |
| `Forgotten`: the entry is removed | none | `Unknown` | none |
| `Overflowed`: see below | `Suspect` | none | none |

That is 14 edges. Three things change from ADR 0048's table:

- **`HeadFound` is gone.** ADR 0061 §4 says that a hash enters the known set when this
  mount uploaded the block, or fetched and verified it. A `HEAD` does neither. It can
  still skip the one upload it was asked for (§8).
- **`Forgotten` is new.** It is what makes a bound possible. It is the first edge that
  enters `Unknown`, which ADR 0040 §1 did not have.
- **`Overflowed` is new.** It makes a block `Suspect` although no fetch of it has failed.
  It keeps the bound on `Suspect` from losing a repair.

**What each event does to the entries.** A key has a `Known` entry, a `Suspect` entry or
none. Each event is applied whole in one hold of the lock:

| Event | A `Suspect` entry | A `Known` entry | No entry |
|---|---|---|---|
| `Stored` | It is removed, and a `Known` entry is added. This is a **repair** | It is refreshed | A `Known` entry is added |
| `Verified` | Nothing changes | It is refreshed | A `Known` entry is added. After an overflow, nothing changes |
| `VerifyFailed`, `GetNotFound` | Nothing changes, and nothing is counted | It is removed. Then a `Suspect` entry is added if there is room, and if not, the failure is counted | A `Suspect` entry is added if there is room, and if not, the failure is counted |
| `Forgotten` | Not fired | It is removed | Not fired |

- **The `Known` entry goes even if there is no room.** If the layer only counted the
  failure, the block would stay `Known`, and its repair would be lost.
- **`Forgotten` and `Overflowed` are the knowledge's own events.** It refuses them from a
  caller. `Forgotten` fires for each entry that the bound or `Forget` removes.

**`Known` is bounded.** It holds at most `KnownEntries`, 2^18 by default. Over the bound,
the entry that was used longest ago is forgotten, one for each entry that is added.
`Stored`, a `Verified` that leaves the block `Known`, and a skip count as a use. One
promise is made: an entry among the last `KnownEntries`/2 different keys used, in integer
division, is still held. A failure or `Forget` can still remove it. Tests rely on the
promise and not on the exact order.

- *A skip is a use.* `Store` learns the state from one call, which also refreshes a `Known`
  entry in the same hold. A second call for the use could bring back an entry that was
  forgotten in between. The call adds and removes nothing.
- *What forgetting costs.* One extra `PUT`, or `HEAD`, if the same content is stored
  again. Nothing is lost.
- *Why 2^18.* At 1 MiB chunks it covers 256 GiB of the latest data, which is derived. An
  entry takes 208 bytes, so a full set takes 52 MiB. That is measured (Assumption 8), and
  it is a fifth of the default `--cache`. A lower bound would cover less data.
- *At the envelope* there are 2^30 data blocks, so no useful set could hold them all. It
  does not need to. It saves the uploads of content that repeats within a recent window.

**`Suspect` is bounded, and never forgotten.** It holds at most `SuspectEntries`, 2^16 by
default. It needs no order, so an entry takes 80 bytes and a full set about 5 MiB
(Assumption 8). An entry leaves only through `Stored`.

**At the `Suspect` bound** a new failure has no room. The layer then counts it in
`SuspectUnrecorded`, which only grows. It counts failures and not blocks, so a block that
fails twice without an entry counts twice. While that count is above zero, **a key with no
entry is `Suspect` and not `Unknown`**. That is the event `Overflowed`. It fires when a key
that has no entry is looked at or gets an event, before that event. The result is not
stored. So until the mount ends:

- every block without an entry is uploaded, and no `HEAD` is believed;
- a verified fetch no longer makes a block without an entry `Known`. Only an upload does;
- a key that is forgotten is `Suspect` the next time that it is looked at;
- only a failure adds a `Suspect` entry. If each result were stored, sound blocks would
  fill the places;
- a place that `Stored` frees is used again by the next failure;
- the repair of a block without an entry is not known as one, since the layer cannot tell
  it from a new block.

No repair of ADR 0040 §2 is lost, and memory stays bounded. The cost is uploads that were
not needed. A mount that has found 65,536 damaged or missing blocks needs an operator, so
the layer logs one `Error` at the first overflow. The knowledge itself logs nothing. It
marks the one event that moved the count from 0 to 1, and the layer logs after the lock is
released (§9).

**One case has no such record.** If a body with a block version that strata does not know causes the first
overflow, the layer writes nothing (§2). A later overflow from real damage is not the first, so
this mount never writes the record. No state is added for that:

- Each damaged or missing block still has a record of its own (§10).
- `SuspectUnrecorded` in `Stats` still shows the overflow.
- The behaviour after the overflow is the same.

**Why not simply evict `Suspect`.** With the unconditional `PUT` it would be nearly
harmless, since an `Unknown` block is uploaded too. With `HEAD` on, it would lose the
repair: the next write would find the damaged object and skip. The rule above is right for
both settings and costs one counter.

**Who can grow it.** Any client that reads or writes can fill `Known`, up to its bound.
`Suspect` grows where the bucket is damaged, where a block is missing, and where a body has a block version that
strata does not know. In a read-only mount of a filesystem of a higher level, the last can be
many sound blocks. The bound holds for them too. A client that reads much can push useful
entries out of `Known`. That costs uploads, which the same client could cause by writing.

**Order.** The events of one key are applied one at a time under one leaf lock. A fetch
that began before an upload of the same block ended can report old damage after it. The
block is then `Suspect` although it is sound, and is uploaded once more. ADR 0040 §6
accepts that.

The reverse order clears a failure. If a fetch finds damage while a `PUT` of the block runs,
`Stored` comes after it, and the block is then `Known`. Such a fetch has most often read the
object as it was before the `PUT`, and the layer cannot tell. `docs/DESIGN.md` §3 states the
same rule: an upload that was in flight when the fetch failed restores the trust.

### 8. The upload decision

**One place.** `Store` is the only code that calls `Put`, and one function makes the
decision, `decideUpload` (§21). It is pure, and no other code in strata decides to upload or
to skip:

| Knowledge | `HEAD` is off for the kind | `HEAD` is on for the kind |
|---|---|---|
| `Known` | skip | skip |
| `Unknown` | `PUT` | `HEAD`, then skip or `PUT` |
| `Suspect` | `PUT` | `PUT` |

**The `HEAD` option** is off by default, for both prefixes. It is a field of `Options`, so
the mount's code sets it. No operator can set it in v0.3, by the owner's decision O3 (§17).
When it is on:

- The block is sealed first. The `HEAD` skips the upload only if the object has exactly
  the length of the sealed body. A shorter object is uploaded again. So is a good one that a
  build with another compressor stored with another length. That upload is not needed, and does
  no harm. The comparison is not loosened, since the length is all that a `HEAD` shows against an
  object that was cut (ADR 0073 §11).
- It fires no event. The block stays `Unknown`, and the next `Store` of it asks again.
- **After the `HEAD`, `Store` looks at the knowledge once more**, and asks the function again.
  A fetch can have found damage while `Store` waited for its slot or for the `HEAD`. The block
  is then `Suspect`, and the `PUT` follows although the `HEAD` matched. A `HEAD` sees only the
  length, so without this look the repair would be lost.
- Any other answer leads to the `PUT`: no object, an error, or a store without `HEAD`.
  The `PUT` decides the result. This holds even if a fetch has made the block `Known` in the
  meantime. The `HEAD` can be the newer answer, and an upload that was not needed loses
  nothing.
- Damage that is found before the leader's look in step 2 below causes no `HEAD`. Damage that
  is found while the leader waits for its slot costs one `HEAD` that was not needed.
- It proves less than `Known` does. An object of the right length with wrong bytes is
  skipped, which is #30. That risk belongs to whoever turns the option on.

**When `HEAD` pays.** Let *H* and *P* be the times of a `HEAD` and a `PUT`, and *d* the
fraction of `Unknown` blocks that are already stored. `HEAD` first costs *H* + (1 − *d*)*P*,
and `PUT` alone costs *P*. So `HEAD` pays only if *d* > *H*/*P*. Metadata blocks are small
and almost always new, so `HEAD` is unlikely ever to pay for them. Data has an option of
its own for that reason.

**What one `Store` does:**

1. Judge the call. The first of these that applies decides:
   - The layer is closed: `ErrClosed`.
   - `want` is invalid, or `plaintext` is above the kind's limit: `ErrInvalid`.
   - The block is `Known`: nil, also if `ctx` has ended.
   - `ctx` has ended: `ctx.Err()`, bare.
2. If another `Store` of the same object key is running, join it, and wait as described
   below. If none is, become the leader. The leader asks the knowledge again, and skips if
   the block is now `Known`.
3. Wait for an upload slot and its memory (§9).
4. Read `plaintext` once, into a copy of its own. Call `Seal` with that copy and
   `want.Name`. `Seal` copies it again, names that copy, and refuses a name that is not
   `want.Name` (§2). An error of `Seal` ends the `Store`, as §2's table says. That error is the
   result even if `ctx` has ended or the layer has closed by then. If `Seal` succeeded, ask
   `CompressFaults`. If the count is not 0 and its first fault has this kind and name, log
   `block could not be compressed`, unless this layer has logged it before (§10).
5. Ask with `HEAD` if the function says so. Then look at the knowledge again, and ask the
   function again.
6. `PUT` the body. On success, do these in order: fire `Stored`, log `block repaired` if it
   was a repair (§10), give the layer's copy of the plaintext to the cache, and give the body
   to the tier.
7. Release the slot, and then end the join. Both happen however the leader ends.

**Before each request**, the `HEAD` and the `PUT`, `Store` reads the context that the
scheduler gave the upload (§9). If it has ended, `Store` makes no further request.

**What the leader returns:**

| What happened | The result |
|---|---|
| The leader found the block `Known` in step 2 | nil |
| The `PUT` returned nil | nil, and the whole of step 6. This holds even if `ctx` has ended or the layer has closed: the block is stored |
| The `HEAD` matched, and the block is not `Suspect` | nil, also if `ctx` has ended or the layer has closed |
| The `PUT` returned an error, or no further request was allowed. The upload's context has ended with the cause `ErrClosed` | `ErrClosed`, in an `*Error` |
| The same, and the upload's context has ended for another reason | the caller's `ctx.Err()`, bare |
| The `PUT` returned an error, and the upload's context is alive | the store's error, in an `*Error` |
| The wait for the slot failed | `ErrClosed` in an `*Error`, or the caller's `ctx.Err()` bare |

After a `PUT` that failed, `Store` reads the upload's context once, before the release. The
release ends that context too (§9), so a later look would say that every upload was cut.

The cause `ErrClosed` is the layer's own, so a caller may not cancel its `ctx` with it. If a
caller does, `Store` can return `ErrClosed` in an `*Error` although the layer is open. The
result is still an error, and never a nil that nothing backs.

**The join of step 2 is `Store`'s own.** The scheduler gives an upload a slot and its
memory, and knows no key (§9). Two rules keep a burst at one `PUT`:

- A call that finds no other `Store` of the key becomes the leader. It then asks the
  knowledge again. Another leader can have stored the block between step 1 and that moment.
- The leader fires `Stored` before other calls can no longer join it.

**A call that joined takes only the answer of the leader's `PUT`:**

| How the leader ended | What the joined call does |
|---|---|
| Its `PUT` returned nil | It looks at the knowledge once. If the block is `Suspect`, it starts again from step 1. Otherwise it returns nil |
| Its `PUT` returned an error that the leader returns as the store's own | It returns the same cause, in an `*Error` of its own |
| In any other way: a skip because the block was `Known`, a skip by `HEAD`, the end of its `ctx`, `Close`, `ErrChanged`, another error of `Seal`, a panic or `runtime.Goexit` | It starts again from step 1, with its own `plaintext` |

- **Why no other end counts.** The end of a `ctx`, a changed buffer and a panic are the
  leader's own matters. A skip rests on what the leader saw, and that can be from before the
  joined call began. In between, a fetch can have found the block missing. So each nil without
  a `PUT` rests on the call's own look or its own `HEAD`. After a skip of a `Known` block, the
  new start costs nothing, since step 1 then finds the block `Known` too.
- **Why it looks at the knowledge.** After the `PUT` has answered, the leader still fills the
  cache and offers the body to the tier. A fetch can find the block missing in that time. A
  call that joins then, or that joined earlier, may not return nil on the strength of the
  older `PUT`. The look closes that gap up to the moment when the joined call returns.
- **A joined call makes no request, and adds nothing to the cache or the tier.** The leader
  adds the block, under its own `Ref` only. In a plain filesystem the two can have different
  kinds, and a later `Fetch` of the other kind then makes a `GET`.
- **It holds nothing.** It has no slot and no memory while it waits.

**How the join begins and ends.** An entry for the object key is in a map from step 2 to step
7. In one hold of the join's mutex, a call finds the entry, or adds one and is the leader. The
leader ends the join in a `defer`, which runs after the one that releases the slot. The
entry's result begins as "start again", and only an answer of the `PUT` changes it. In one
hold the entry leaves the map and its channel is closed. So when a joined call returns, the
block is in the cache, the tier has been offered the body, and the slot is free. There are
never two leaders of one key at once.

**What wakes a joined call:** the end of the leader, the close of the layer, or the end of
its own `ctx`. If several are ready, the first of these that applies decides:

1. The leader has ended with an answer of its `PUT`: the table above.
2. The layer is closed: `ErrClosed`.
3. Its own `ctx` has ended: `ctx.Err()`, bare.
4. Otherwise the leader has ended in another way, and the call starts again.

A call that was woken by 2 or 3 looks first whether the leader has ended by then. The other
joined calls and the leader go on.

**A panic in the leader**, or a `runtime.Goexit`, goes on to the leader's caller. `Store` does
not recover it and does not log it. The slot and the join end all the same.

**What a new start costs.** After a leader that was cut, one joined call becomes the new
leader and the others join it. With `HEAD` on, a block that is stored and `Unknown` costs one
`HEAD` for each joined call, one after the other. That is accepted, since `HEAD` is off by
default. A call can start again more than once. In each round the leader returns, so a burst
of *n* calls takes at most *n* rounds.

**Where it runs.** `Store` runs in the caller's goroutine, so nothing reads `plaintext` after
it returns. The copy that the cache gets is the layer's alone, and its capacity equals its length. In
either mode the body shares no memory with that copy, by ADR 0062 §13's third invariant.
So the store and the tier can hold the body while the cache holds the copy.

**A `PUT` that fails, or whose outcome is unknown.** The store tries a `PUT` up to four
times, and can return an error for one that took effect. Both are treated alike:

- No event fires. The block stays `Unknown` or `Suspect`, so the next `Store` uploads it.
- The second upload writes a body that opens to the same plaintext, because every body that `Seal`
  makes for a name does, in each release that knows its block version (ADR 0062 §13, invariant 1). The same holds for a late `PUT` that lands
  after everything else. The bytes are mostly the same too, but nothing relies on that: another
  build can compress one block differently (ADR 0073 §11).
- `Store` returns the error, so the consistency point does not swap. Its other blocks
  stay `Known`, and the next point does not upload them again.

**`Store` does not try again itself.** The store's client has done that (ADR 0054 §5).

**Versioned buckets.** An unconditional `PUT` of a block that is already stored leaves a
whole noncurrent version behind. strata makes such a `PUT` in these cases:

- content that repeats, when it is not `Known`: after a restart, or beyond the bound;
- the repair of a `Suspect` block;
- a `PUT` that is tried again after it took effect.

strata allows such a bucket, by the owner's decision O1 (§17). Nothing in this layer
depends on whether a bucket has versions. The README advises a lifecycle rule for such a
bucket. ADR 0069 writes that text at the cutover.

### 9. The fetch scheduler

**A flight** is one fetch of one block, whoever wants it. Its key is the `Ref`, so kind
and name. There is at most one flight that can be joined for each `Ref`.

**Single-flight.** A client that reads 1 MiB in `READ`s of 32 KiB sends 32 of them for
each chunk. The first miss starts a flight, and the others join it. A flight puts its
result in the cache before it can no longer be joined, and a call looks in the cache in the
same hold of the mutex in which it looks for a flight. So one burst makes one `GET`, as
long as the block fits in the cache. Without that look, a call that missed just before the
flight ended would make a second `GET`.

**The order in which a call is judged.** Each list is one hold of the scheduler's mutex, and
the first rule that applies decides:

| | `Fetch` | `Prefetch` |
|---|---|---|
| 1 | The layer is closed: `ErrClosed` | Prefetch has stopped, or the layer is closed: refused |
| 2 | The block is cached: a hit, also if `ctx` has ended | The block is cached: false |
| 3 | `ctx` has ended: `ctx.Err()`. It joins and promotes nothing | `ctx` has ended: false |
| 4 | A flight can be joined: join it | A flight can be joined: join it, whatever the size of the block and of the queue |
| 5 | Make a new demand flight | Refuse if prefetch has no slot, then if the block is too large, then if the queue is full |
| 6 | | Make a new prefetch flight |

**Two classes.** `Fetch` asks for demand, and `Prefetch` for prefetch. The class of a flight
is its phase in the table below, and not who waits for it:

1. A flight starts when it has a **slot** and its **memory**. It gets both in one step or
   neither.
2. Demand flights start in the order in which they became demand. Prefetch flights start in
   the order in which they were queued. A flight at the head of its queue that does not fit
   is never passed, so the ones behind it wait too.
3. A prefetch flight starts only if no demand flight waits. Flights in `RunningPrefetch` and
   `LeavingPrefetch` hold at most half of the slots, rounded down, and at most half of
   `FetchBytes`. With one slot, that is no slot, and `Prefetch` refuses every new flight. It
   also refuses a new flight that needs more than half of `FetchBytes`.
4. At most 256 prefetch flights wait. A further one is refused.

Demand never stops a prefetch that runs. At least half of the slots and of the memory stay
free of flights in the two prefetch phases.

**A promotion is permanent.** Demand can join a prefetch and leave it again. If a prefetch
request still wants the flight, the flight goes on as demand. So flights that only
prefetches want can hold more than half of the slots. That needs a caller that asks and gives
up each time. It is accepted, because a way back would need more edges for a rare case.

**What wants a flight.** Its demand waiters, and its prefetch requests: one for each call
that started or joined it. A flight is abandoned when both are gone.

**A flight keeps at most 4 prefetch requests.** `Prefetch` returns true to a further call,
but does not keep it. Each kept request holds a registration on its `ctx` until the flight
ends. Without a bound, a client that reads one block again and again while its fetch hangs
would make the layer's memory grow. The cost is small. If the kept requests all end and no
demand waits, the flight is abandoned although a further call wanted it.

**The memory that a flight reserves** is counted in units of the `MaxBody` of its kind:

- **Two units**, one for the body and one for the plaintext.
- **A third unit in an encrypted filesystem that compresses**, for the text between the decryption
  and the expansion.
- **131,072 bytes more in every filesystem that compresses**, for the state of the decoder.

ADR 0073 §10 has the buffers and the figures. The flight knows the two settings from
`Sealer.Config()`. The memory is reserved before the `GET` is sent, for the largest
size, since the true size is the server's to say, and so is the size of the plaintext of a
compressed body. The flight returns it when it
ends. A block that needs more than all of `FetchBytes` starts alone, when no other flight
holds memory. Otherwise a filesystem with very large chunks could never read.

**The memory that an upload reserves** comes from `UploadBytes`:

- **Twice the `MaxBody` of its kind** with `compression none`: once for `Store`'s copy of the
  plaintext, and once for the body that `Seal` returns (§8). `Seal`'s own copy is that body, since
  `Seal` encrypts in place (ADR 0062 §4, case 5).
- **Three times `MaxBody`, and 1,376,256 bytes,** in a filesystem that compresses. `Seal` then has a
  buffer for the compressed body beside its copy, and the state of the encoder. That holds for
  every kind, also for one that `Seal` does not compress (ADR 0073 §10).

An upload that needs more than all of `UploadBytes` starts alone, as a fetch
does.

**An upload has a slot and memory, and nothing else here.** `Store` runs in its caller's
goroutine and joins by object key (§8), so the scheduler gives it no key, no join and no
goroutine. `Store` acquires, works, and releases:

- It waits in the demand queue of the upload pool, with one waiter.
- It gets a context that comes from the caller's. `Close` cancels it with the cause
  `ErrClosed`. The release ends it too, so `Store` cannot use it after the release.
- An error means that the caller holds nothing. If the grant and the end of the caller's
  `ctx` meet, the slot goes back.
- A second release does nothing. A panic of `Store` is the caller's, so `Store` releases in
  a `defer`.

**A reservation is a limit, not an allocation.** The store's reader still takes memory only
as the bytes arrive: `readWithin` in `internal/store/limit.go` reads with `io.ReadAll`,
which starts at 512 bytes and grows. So a block that is smaller than the limit uses less
than it reserved, and a server that sends nothing makes strata hold almost nothing.

**This is not ADR 0057's rule.** ADR 0057 is about requests from NFS clients. Its §2 grows a
record's buffer as the bytes arrive, and it adds no byte budget. A fetch keeps that growth
and adds a budget. The budget is right here for three reasons:

- **The wait is harmless.** ADR 0057 rejects a budget because the reader would wait in the
  middle of a record, which ADR 0056 §4 then cuts off. A flight waits before its `GET` is
  sent, so nothing is half done.
- **strata chooses to ask.** It knows the largest answer before it sends the request. A
  client's record comes unasked.
- **A count alone is not enough.** A record is at most about 1 MiB, so a count of records
  bounds their memory well. In an encrypted filesystem, a chunk can be almost 4 GiB if its
  creator chose so (ADR 0062 §6). In a plain one, R3's cap bounds it, at a value that ADR
  0064 has not yet set. So 32 slots alone would bound nothing useful.

**Why this cannot deadlock.**

- A flight that waits holds no slot and no memory.
- A flight that runs waits only for the store or the tier. It never waits for another
  flight, for a lock that is held across a request, or for its callers.
- **A caller that holds blocks holds nothing of the scheduler's.** The reservation ends
  with the flight, and not when the caller drops the block. So a walk can hold an
  `indirect` block and fetch its child, at any depth, with any number of walks at once.
- `Store` has slots and memory of its own. So a call that fetches still moves on while the
  uploads of a consistency point fill their slots. The point itself fetches nothing (ADR
  0068 §4).
- A `Store` that joined another holds no slot. The leader that it waits for waits only for a
  slot, the store or the tier, and never for another `Store` of the same key.

So every flight that runs ends when the store answers or gives up, and every demand flight
that waits starts in turn. A prefetch that waits has no such promise. Under steady demand it
can wait until its `ctx` ends, which is what makes it prefetch. One limit remains. The store gives up after 30 s without progress,
and has no limit in all (ADR 0054). An endpoint that sends one byte at a time can hold
every slot. Whoever controls the endpoint can also refuse to answer.

**Joining and leaving**, for fetches. §8's step 2 has the rules for uploads:

| What happens | The result |
|---|---|
| Demand joins a prefetch that waits | It becomes demand and goes to the end of the demand queue |
| Demand joins a prefetch that runs | It becomes demand, and its place in the prefetch half is free |
| A prefetch joins any flight | Nothing is promoted |
| One waiter's `ctx` ends | That waiter returns at once. The flight and the others go on |
| Every waiter has left, and no prefetch still wants it | The flight is abandoned. If it waits, it leaves the queue. If it runs, its `GET` is cancelled |
| A caller asks for a block whose flight was abandoned | A new flight starts. Nobody gets another caller's cancellation |
| The `GET` fails | Every waiter gets the same error. Nothing is cached, and the next `Fetch` starts a new flight |
| The code of a flight panics, or calls `runtime.Goexit` | It is logged, and every waiter gets one constant error. No waiter hangs |

- An abandoned flight keeps its slot, its share and its memory until its code, the `GET`
  included, has returned. The limits then count what is really in flight.
- A `GET` that succeeds in spite of being cancelled is checked, cached and counted.
- A request that began as prefetch counts as wanted until its own `ctx` ends or prefetch
  stops (§12), also after demand joined it and left.
- **The context of a flight** belongs to no caller. It carries no value, no deadline and no
  cancellation of one. It ends when the flight is abandoned, when the layer closes, and
  after the flight has ended.

**How a flight ends.** The order matters:

1. The flight's code returns. On success, the plaintext goes to the cache, with no lock held.
2. In one hold of the mutex, `Settle` fires, and the result is fixed: the slice that the
   cache returned, or the error. The flight can no longer be joined. Its slot, share and
   memory return, other flights start, and the waiters wake.

So when a waiter returns, its slot is free. An abandoned flight can no longer be joined from
the moment when it is abandoned. A new flight of the same block can then run beside it, and
the end of the old one does not touch the new one.

**If a waiter's `ctx` ends as its flight ends**, the mutex decides once. If the flight has a
result, the waiter gets it, and `ErrClosed` is a result too. If not, the waiter leaves and
gets `ctx.Err()`.

**A panic.** The record holds the key, the kind, the Go type of the panic's value, and the
function, file and line of each frame. It never holds the value or the text of a traceback,
since either can show plaintext. It is logged before the flight ends, with no lock held. If
the logger panics too, the flight still ends.

**The flight's table**, on `internal/fsm`, named `flightPhase`:

| From | Event | To |
|---|---|---|
| `QueuedPrefetch` | `Promote` | `QueuedDemand` |
| `QueuedPrefetch` | `Admit` | `RunningPrefetch` |
| `QueuedPrefetch` | `Abandon` | `Done` |
| `QueuedDemand` | `Admit` | `RunningDemand` |
| `QueuedDemand` | `Abandon` | `Done` |
| `RunningPrefetch` | `Promote` | `RunningDemand` |
| `RunningPrefetch` | `Abandon` | `LeavingPrefetch` |
| `RunningPrefetch` | `Settle` | `Done` |
| `RunningDemand` | `Abandon` | `LeavingDemand` |
| `RunningDemand` | `Settle` | `Done` |
| `LeavingPrefetch` | `Settle` | `Done` |
| `LeavingDemand` | `Settle` | `Done` |

The slots in use are the flights in a `Running` or `Leaving` state. The prefetch share is
those in `RunningPrefetch` or `LeavingPrefetch`. A `Store` that uploads uses the same
table, always as demand, with the pools of `Uploads` and `UploadBytes`.

**Two layers of code.** The rules of admission are plain data: a pool has no lock, goroutine,
channel, context or key. It takes one event for each call, and returns the flights to start,
the running flights to cancel, and the waiting flights that were dropped. The scheduler
holds two pools, one for fetches and one for uploads, and does what they say.

**Locks.** One mutex guards the flights, the queues, the pools and the layer's phase (§12).
The cache and the knowledge each have a leaf mutex. Only the cache's may be taken under the
first. The join of `Store` (§8) has a leaf mutex of its own. Under it, only its map, its
entries and the count `StoreJoins` change. The leader looks at the knowledge after that hold,
and not in it. None is held across a call of the store, the sealer, the tier or the logger, a wait,
or the cancellation of a context.

**Connections.** Go's HTTP transport keeps two idle connections for each host by default,
and strata did not change that before this ADR. With 64 requests at once, most connections
would be closed and opened again, with a new TLS handshake. So `internal/store`'s S3 client
keeps up to 128 idle connections. That also matters for the measurements, which would
otherwise measure handshakes. After a try that ends without a whole reply, the client
closes its idle connections, so that dead ones do not use up every try. ADR 0054 §5 decides
this. The client speaks only HTTP/1.1, so each request has a connection of its own (ADR 0053 §1).

### 10. The cache tier, and the counters

**The hook for ADR 0072:**

```go
// Tier is a local cache of stored bodies. The layer trusts nothing that it returns.
//
// Every method is safe for concurrent use, also for one Ref. The layer calls them
// in the goroutine of the flight or of the Store, with no lock held, and none after
// Close has returned. It adds no timeout. No method may call a method of the Layer.
type Tier interface {
	// Get returns the body stored for r, at most max bytes of it, and whether it
	// has one. It returns soon after ctx ends, since Close waits for it.
	Get(ctx context.Context, r Ref, max int64) ([]byte, bool)

	// Put offers a body. It returns soon, does not wait for slow I/O, and may
	// ignore the offer. It may keep body, and never changes it. A body that is kept
	// holds cap(body) bytes of memory, which can be far more than len(body), and the
	// layer no longer counts them. So a tier that keeps a body after Put returns
	// either keeps a copy of exact length in its place, or charges cap(body) to a
	// bound of its own.
	Put(r Ref, body []byte)

	// Drop removes the entry of r. It returns soon, and does not wait for slow I/O.
	Drop(r Ref)
}
```

- A flight asks the tier after the memory cache and before the store. §4 has the steps.
- A body from the tier passes every check of §4, its length included. If one fails, the
  layer calls `Drop`, counts it, and fetches from the store. The caller does not notice.
- The layer offers each body that a fetch from the store verified, and each that a `Store`
  uploaded.
- **A fetch offers the very slice that `Objects.Get` returned.** `Open` returned new memory (§6). So
  the tier and the memory cache share no memory, in either mode. A tier that broke its contract
  could then change only its own entry, which the check of the next hit finds. Nothing would
  find a change of a cache entry. The same holds for a store that changes its reply later.
- **What a kept body costs.** The reservation of §9 ends with the flight or the `Store`, so it does
  not cover what a tier keeps. The capacity matters in both cases:
  - A compressed body that `Store` offers lies in a buffer of up to 7/8 of its plaintext, however
    short it is (ADR 0073 §10). A queue that counts `len(body)` could hold many times its bound.
  - A body that a fetch offers is the store's reply, which can have spare capacity too.
- **`Store` makes no exact copy for the tier.** Only a tier that keeps the body needs one, and it can
  drop the offer first. ADR 0072 chooses between the copy and the charge.
- **A tier that breaks these rules holds its flight's slot**, and `Close` waits for it. The
  layer cannot stop a method that does not return.
- **Neither the sealer nor the log handler may call a method of the `Layer`** either. A flight
  that waited for another flight, or for `Close`, could wait for ever.
- The bodies are the bucket's own bytes, so ciphertext in an encrypted filesystem. The
  tier keeps two filesystems apart by `id` (ADR 0062 §11). Its policies, files, sizes and
  write queue are ADR 0072's.

**The safety rule: a local cache is never evidence that an object is in the bucket.** It
holds for the tier and for the memory cache:

- A hit fires no event of §7, and a failed check of a tier's body fires none either.
- `Store` never asks the cache or the tier.
- `verify` makes a `Layer` with no tier and no cache, so it reads the bucket alone.

**The counters:**

```go
// Stats is a snapshot of counts since New. It holds numbers only.
type Stats struct {
	Data, Meta PrefixStats // b/ and m/

	KnownEntries, SuspectEntries int
	SuspectUnrecorded            int64
	CacheDataBytes               int64
	CacheMetaBytes               int64
	CompressFaults               int64
}

type PrefixStats struct {
	Gets, GetBytes               int64
	Heads, HeadsFound            int64
	Puts, PutBytes               int64
	GetErrors, PutErrors         int64
	CacheHits, CacheMisses       int64
	FetchJoins, StoreJoins       int64
	SkippedKnown, SkippedHead    int64
	Damaged, Missing             int64
	Prefetches, PrefetchRefused  int64
	TierHits, TierMisses         int64
	TierDamaged                  int64
}
```

- **The prefix is that of the `Ref` of the call or of the flight.** A call that ends with
  `ErrClosed` at once, or with `ErrInvalid`, counts nowhere.
- `Gets`, `Heads` and `Puts` count calls of `Objects`, each just before it is made. So a `Put`
  that `ReadOnly` refuses counts too. The store's own second tries are not visible here.
- The byte counts are stored bytes of calls that succeeded. `GetBytes` grows by the length of
  the body of each `Get` that returned a nil error, so also of a damaged one, before it is
  opened. `PutBytes` grows by the length of the sealed body for each `Put` that returned nil.
  A call that returned an error adds nothing.
- `HeadsFound` counts each `HEAD` that returned a nil error, whatever the length. A `HEAD`
  that failed counts in `Heads` only.
- `CacheHits` and `CacheMisses` count calls of `Fetch`, once each. A hit on the second look
  is a hit and no miss. A miss is a call that started or joined a flight. A call that ended
  before that, with `ErrClosed` or `ctx.Err()`, is neither.
- `FetchJoins` counts the calls of `Fetch` that joined a flight.
- `Prefetches` counts the calls of `Prefetch` that returned true. `PrefetchRefused` counts
  those refused because prefetch had stopped, the layer was closed, prefetch had no slot, the
  block was too large, or the queue was full. A block that was cached, a `ctx` that had ended
  and an invalid `Ref` count in neither. The first rule of §9's list that applies decides. So
  a cached block counts as refused once prefetch has stopped.
- `GetErrors` and `PutErrors` count store failures. Missing and damaged blocks have
  counts of their own. A `GET` that returns an error after the flight's own `ctx` has ended
  counts in `Gets` and not in `GetErrors`. If its error says that the object is absent or too
  long, it counts in `Missing` or `Damaged` as always. `PutErrors` counts a `PUT` whose error
  the leader returns as the store's own (§8). A `PUT` that was cut counts in `Puts` only.
- `Damaged` and `Missing` count the answers of a `GET`, and so the events `VerifyFailed` and
  `GetNotFound`. The one exception is a body with a block version that strata does not know, which fires
  `VerifyFailed` and counts in neither (§2). If `Open` failed for another reason, neither counts.
- `StoreJoins` counts the calls of `Store` that joined another, once each, however often a
  call starts again. It rises in the hold in which the call first joins, before the call
  waits. So a test can wait for it (§21).
- `SkippedKnown` counts the calls of `Store` that returned nil because one of their own looks
  said `Known` before any `HEAD`: in step 1, at a new start, or as the leader. `SkippedHead`
  counts those that returned nil because of their own `HEAD`, also if the look after it said
  `Known`.
- A call that takes the answer of another `Store`'s `PUT` counts in `StoreJoins` only. A call
  that joined and then started again can count in `StoreJoins` and in one of the others.
  `ErrChanged` has no counter.
- Each `Tier.Get` counts in at most one place. `TierHits` counts a body that passed every
  check, `TierDamaged` one that failed a check or has a block version that strata does not know, and `TierMisses` an answer of false. If `Open`
  failed for another reason, none counts. Without a tier, all three stay 0.

**Which count follows from which outcome** of the scheduler (§19):

| Outcome | What rises |
|---|---|
| `fetchNone` | nothing |
| `fetchHit` | `CacheHits` |
| `fetchJoined` | `CacheMisses` and `FetchJoins` |
| `fetchStarted` | `CacheMisses` |
| `prefetchQueued`, `prefetchJoined` | `Prefetches` |
| `prefetchCached`, `prefetchEnded` | nothing |
| `prefetchStopped`, `prefetchNoShare`, `prefetchTooLarge`, `prefetchQueueFull` | `PrefetchRefused` |

**When a count can be seen:**

- **What a request or the tier answered** is counted before the flight ends, or before the
  upload releases its slot. These are `Gets`, `GetBytes`, `GetErrors`, `Heads`, `HeadsFound`,
  `SkippedHead`, `Puts`, `PutBytes`, `PutErrors`, `Damaged`, `Missing` and the three of the
  tier. `Close` waits for both ends, so these are final when `Close` returns.
- **What a call did** is counted before that call returns. These are `CacheHits`,
  `CacheMisses`, `FetchJoins`, `StoreJoins`, `SkippedKnown`, `Prefetches` and
  `PrefetchRefused`. A call that runs beside `Close` can count after `Close` has returned.
- **No relation between two counters is promised while calls run.** All are exact when no
  call, flight or upload is left.
- Each counter is an `atomic.Int64` of its own. So a count takes no lock, and is whole on a
  32-bit platform too.
- `KnownEntries`, `SuspectEntries`, `SuspectUnrecorded`, `CacheDataBytes` and `CacheMetaBytes`
  are values of the moment. `Stats` calls `counts` of the knowledge once and `bytes` of the
  cache once (§18). The bytes include the 256 of each entry.
- `CompressFaults` is the count that `Sealer.CompressFaults` gives at that moment: how many times a
  block was stored as it is because the compressor failed (ADR 0073 §9). The sealer keeps it, so
  it also counts a `Seal` that did not go through this layer. No other code calls `Seal`.

**How they are read.** There is no new flag and no listener. The mount calls `Stats` and
logs one record, `block layer counters`:

- at `Info`, when it shuts down cleanly;
- at `Debug`, so under `--verbose`, every 5 minutes if a count changed.

ADR 0069 wires it. The proof of concept logs only `cache_hits` and `cache_misses`, at a
clean shutdown.

**Nothing in them is secret.** They are sums of requests and bytes, which a reader of the
bucket's access log sees anyway. They hold no name and no path. `SkippedKnown` and
`SkippedHead` show how much content repeats, but not which.

**The log records of this layer.** Each message is a constant text, so ADR 0055's limit
applies to each:

| Message | Level | When |
|---|---|---|
| `block failed verification` | `Error` | a fetch from the store found damage |
| `block missing` | `Error` | a fetch from the store found no object |
| `block repaired` | `Info` | an upload removed a recorded `Suspect` entry (§7). After an overflow, an ordinary upload also goes from `Suspect` to `Known`, and is not logged |
| `too many damaged blocks to remember` | `Error` | the first overflow of §7, once for each mount. If a body with a block version that strata does not know caused that overflow, never in this mount (§7) |
| `local cache entry failed verification` | `Warn` | a body from the tier failed a check, or has a block version that strata does not know (§4) |
| `block fetch panicked` | `Error` | the code of a flight panicked, or called `runtime.Goexit` (§9) |
| `block could not be compressed` | `Error` | the compressor failed on the block of this `Store`, and it is the first such block of the sealer (§8, ADR 0073 §9). This `Store` uploads it as it is. Once for each `Layer` |

- **The keys.** A record about a failed block has `key`, `kind` and `err`. The `err` is the
  cause, as in the `Err` of an `*Error`. `block repaired` and `block could not be compressed` have
  `key` and `kind`.
  `too many damaged blocks to remember` has none. §9 says what `block fetch panicked` holds.
- **`block repaired`** has the key and the kind of the `want` of the `Store` that made the
  `PUT`. It is written directly after `Stored` has fired, with no lock held. The `Repaired` of
  the change that `fire` returned decides, and nothing else (§18).
- **A store failure has no record here**, of a `GET`, a `HEAD` or a `PUT`. Nor has an `Open` or
  a `Seal` that failed for another reason, an `ErrChanged`, or a panic in a `Store`. Their
  callers get the error or the panic. A store error can also quote what a server sent (§2).
- **A logger that panics changes no result.** Every record of the package goes through one
  function that drops such a panic. Otherwise, a handler could turn a good block into the
  error of a panic.

### 11. What the v0.4 sweeper needs

ADR 0061 §3 lists four hooks for #111. v0.3 deletes nothing, so the race cannot happen
yet.

| Hook | Who gives it |
|---|---|
| Every upload decision is in one place | This ADR: `Store` (§8) |
| An entry can be removed from the knowledge | This ADR: `Forget` (§2, §7) |
| A consistency point knows every name before its fan-out, and only then decides to skip | ADR 0068. This ADR makes it possible: `Name` decides nothing, and only `Store` decides |
| One fan-out runs at a time | ADR 0068. This layer does not enforce it |

**What this ADR does not give:**

- `Forget` does not stop a `Store` that already decided to skip, or a `Stored` event that
  comes after it. Nor does it stop a `Store` that joined another. That one can return nil after
  the `Forget`, for a `PUT` that answered before it. v0.4 needs an exclusion between a delete
  batch and a fan-out.
- A `DELETE` whose outcome is unknown can land after a later `PUT`. ADR 0061 §8 lists it
  as a condition for the sweeper's ADR. Nothing here solves it.
- `HeadFound` no longer makes a block `Known`. So with `HEAD` on, each skip rests on an
  answer from that moment, and not on an old one.

### 12. Shutdown

**The layer's table**, on `internal/fsm`, named `layerPhase`:

| Event | From `Serving` | From `Quiet` | From `Closed` |
|---|---|---|---|
| `StopPrefetch` | `Quiet` | `Quiet` | `Closed` |
| `Close` | `Closed` | `Closed` | `Closed` |

- **`StopPrefetch`** withdraws every prefetch request, also one on a flight that demand
  joined, and refuses new ones. A flight that no demand waiter wants is then abandoned. So a
  fetch that nobody waits for holds no slot during the final consistency point for longer
  than its cancellation takes. `StopPrefetch` does not wait for that. `Fetch` and `Store` go
  on.
- **`Close`** makes every later `Fetch` and `Store` return `ErrClosed`, a `Fetch` of a
  cached block included, and every later `Prefetch` return false. It works in this order:
  1. In one hold of the mutex, the phase becomes `Closed`. Every call that waits for a
     flight, for an upload slot or for another `Store` gets `ErrClosed` at once, and not when
     the request has returned. Every flight is abandoned, and nothing starts again.
  2. With no lock held, it cancels the requests in flight. It waits until each has returned,
     each upload has released its slot, and no goroutine is left. Then it returns.

  A `Store` whose own `HEAD` or `PUT` runs does not wait in this sense. The request runs in
  the caller's goroutine, so that call returns when its request has returned (§2), and `Close`
  waits for it.

  A `Store` that waits for another is not in the count that `Close` waits for, since it makes
  no request. To wake it, the scheduler has a channel. It is closed once, in the hold in which
  the phase first becomes `Closed`. After a leader has released its slot, it calls neither the
  store nor the tier, and counts nothing (§8, §10).

  After it, the layer sends no request. A second `Close` waits for the same end. `Name`,
  `Forget` and `Stats` still work, so the mount can log the counters last.

**The scheduler holds this machine**, because its phase and its flights must change in one
hold. If the phase were checked in another hold, a `GET` could start after `Close` had
returned. It is an `fsm.Atomic`, and every `Fire` is made under the scheduler's mutex. So
`Fetch` can refuse a cached block after `Close` without that mutex.

**The order at a clean shutdown** is ADR 0068's (its §6). It keeps this rule: prefetch stops
before the final consistency point begins, and `Close` comes after it. `Fetch` and `Store`
must work until `Close`:

- The calls that still run have up to 10 s to end. They can fetch, for a read or for the old
  blocks that a change needs (its §3). `StopPrefetch` comes after these 10 s, so a prefetch can
  still run beside them, as in normal work.
- The points of that time and the final one store blocks. A point fetches nothing (its §4).
  The one exception is a fault of strata: a point fetches an old block that it needs and
  does not hold (its §5).

**What a cut upload leaves.** A `PUT` that `Close` cancels, or that a crash cuts, can still
take effect. Then the bucket holds a block that nothing references. v0.3 keeps it, and it
does no harm.

### 13. The defaults, and the measurements that set them

| Value | Default | Status | What confirms or changes it |
|---|---|---|---|
| Metadata block | 64 KiB | In the format. **Confirmed on 2026-12-23, on one store** (§17, O4) | The latency of a `GET` at 4 KiB and 64 KiB, by the owner's rule O4 (§17) |
| `max-chunk` | 1 MiB | Kept | The latency and throughput of `GET` at 1 MiB and 4 MiB |
| `Fetches` | 32 | Provisional | The smallest number of parallel `GET`s that reaches 90% of the best throughput |
| `Uploads` | 32 | Kept on 2026-12-28, after a measurement on one store | The rule was the same for `PUT`, which gives 128. ADR 0068, Assumption 43, says why 32 stay, and when to look again |
| Prefetch's share | half of `Fetches` | The session's brief | ADR 0071 |
| Waiting prefetches | 256 | Provisional | ADR 0071 |
| `FetchBytes`, `UploadBytes` | 256 MiB each | Provisional | Follows from `Fetches` and `max-chunk` |
| `HeadData` | off | Provisional, until before the release | M4, the duplicate fraction, against *H*/*P* (§8) |
| `HeadMeta` | off | Kept | M4 for `m/` |
| `--cache` | 256 MiB | Kept | None now |
| Metadata's share of the cache | a quarter | Provisional | `CacheMisses` of `m/` under a real load |
| `KnownEntries` | 2^18 | Provisional | `SkippedKnown` |
| `SuspectEntries` | 2^16 | Provisional | None. It is a safety bound |

All but `--cache` are constants that the mount gives to `New`, because nothing shows yet
that an operator needs to set one. For `HeadData` and `HeadMeta` this is the owner's
decision O3 (§17).

**At the default chunk size**, the slots bind before the memory. 32 fetches reserve at
most 64 MiB with `compression none`. With `deflate` they reserve 68 MiB in a plain filesystem and 100
MiB in an encrypted one. 32 uploads reserve 64 MiB, or 138 MiB with `deflate`. So `FetchBytes` and
`UploadBytes` matter only for larger chunks.

**How the 64 KiB block is judged.** By the owner's decision O4 (§17), the block stays if,
on both stores, the median `GET` of 64 KiB takes at most twice the median
`GET` of 4 KiB. A smaller block makes trees deeper: 2^30 chunks need 3 levels at 64 KiB, 4
at 16 KiB and 5 at 4 KiB, which is derived. So a smaller block pays only where the time of a
`GET` depends strongly on its size. On 2026-12-23 the rule held on one store, and the owner
waived the other (§17, O4).

**The probes.** By the owner's decision O2 (§17), they live in a program,
`cmd/strata-measure`, built from the repository and not part of a release. It uses
`internal/store`, so it measures strata's own client and signer:

| Probe | What it runs |
|---|---|
| Latency | 50 each of `PUT`, `PUT` over an existing key, `HEAD` of an existing key, `HEAD` of an absent key, and `GET`, one at a time, at 4 KiB, 64 KiB, 1 MiB and 4 MiB. It prints the median, the 90th and the 99th percentile |
| Throughput | `GET` and `PUT` at 64 KiB and 1 MiB, with 1, 2, 4, 8, 16, 32, 64 and 128 at once. Each step ends after 10 s or 512 MiB. It prints bytes and requests each second, and errors |

- **What it costs.** At most 16 GiB of throughput traffic in about 5 minutes, and about 800
  MiB for latency, all derived. On AWS, requests and traffic out of the region are billed.
- **The program deletes nothing.** It writes under `strata-measure/`, and refuses a bucket
  that holds anything else. The owner uses a bucket made for this and deletes it
  afterwards. So ADR 0061 §3's rule on `Delete` needs no exception.
- **ADR 0061 is revised for it.** ADR 0061 §1 and §9 put the throughput probes in
  `--check`. §9 there lets a later ADR move an item to another ADR of its table. It does not
  cover a move out of `--check` into a new program. So ADR 0061 has a *Revised* line of
  2026-12-21, and its §1 and §9 now name `cmd/strata-measure`.
- **Why the probes left `--check`.** Gigabytes of traffic do not belong in a command that
  operators and CI run as a quick test. `--check` becomes `strata admin test-store`,
  and gets no latency rows (ADR 0070 §2).

**What P1 settles about the program.** `docs/strata-measure.md` specifies the program in
full: its command line, its output and its package. These rules from it make two runs
comparable:

- Each run writes under a prefix of its own: `strata-measure/`, then the time and a random
  tag. A second run in the same bucket is allowed, and the objects of earlier runs stay.
- The start check lists at most two keys: the first key of the bucket, and the first key
  after the range of `strata-measure/`. If either is outside that range, the program
  refuses the bucket and writes nothing.
- A percentile is the nearest rank of the successful samples. With 50 samples the median
  is the 25th, the 90th percentile the 45th, and the 99th the 50th. O4's line compares the
  two medians.
- One `HEAD` before the latency probe opens a connection, and is not counted.
- Every body is a new buffer, filled by ChaCha8 from a seed of its own. So a store can
  compress the bodies, or find a duplicate in them, only if it can tell ChaCha8's output
  from random bytes.
- A `GET` step reads the objects that the `PUT` steps of the same size stored, each once
  before any is read twice.
- A failed request is counted and shown with its error, and the run goes on. Each
  throughput step also shows the share of the client's processors that it used.

**The duplicate fraction, M4:**

- With `HEAD` off, duplicates beyond `Known` cannot be seen. So M4 needs a run with
  `HeadData` on, or another source.
- **Another source exists today.** v0.2.3 sends a `HEAD` for each chunk that it does not
  know. In the bucket's access log, the `HEAD`s of `chunks/` keys that found an object,
  divided by all of them, approximate the fraction for data. That needs no new code. It is
  not exact: v0.2.3 asks once for each chunk and then remembers it without a bound, and
  this layer asks again.
- Before the release, the owner can repeat it with a build in which `HeadData` is on. No
  flag sets it (O3). `SkippedHead` / `Heads` is then the answer, if the same build stored the blocks.
  Another build can compress a block to another length, and its `HEAD` then skips nothing. In that
  case, use `HeadsFound` / `Heads` (ADR 0073 §11).

### 14. State machines, policies and TLA+

| State | On `internal/fsm`? |
|---|---|
| Block knowledge | Yes, `blockKnowledge`, keyed, one machine for each `Fire` (ADR 0040 §4) |
| A flight, for fetches and uploads | Yes, `flightPhase` |
| The layer's life | Yes, `layerPhase`, an `fsm.Atomic` that the scheduler holds (§12) |
| The cache | No state. It may gain or lose any entry at any step (ADR 0018 §2) |
| Slots, bytes, queue lengths, `SuspectUnrecorded`, the counters of §10 | Counts, not named states (ADR 0018 §2) |
| The join of `Store` (§8) | No named state (ADR 0018 §2). For each key there is an entry or none. Its result is a value that is fixed before the entry's channel is closed, once |
| `uploadStep` and `headAnswer` (§21) | Values that a pure function takes and returns. Nothing keeps one |
| The two `HEAD` settings | Values that never change after `New` |
| `Layer.faultLogged`: whether the record of the first compression fault was written | No. It is a flag, and ADR 0073 §15 exempts it (E21) |

**This ADR grants no exemption.** ADR 0073 §15 grants the one in the last row. No transition here
is security-relevant: none says what a caller may do.

**Nothing here decides who may act.** The layer knows no caller. The upload decision is a
step that the server takes on its own knowledge, as `prunable` is (`docs/vocabulary.md`,
V7). The limits on slots and memory treat every request alike. Whether a filesystem may be
opened is `policy.OpenFilesystem`'s (ADR 0062 §10), and it comes before any `Layer`
exists, since a `Layer` needs a sealer. Whether a mount may write is the backend's gate.

**ADR 0062 §10 binds the code around this layer, and not the layer itself.**

- `UnlockPlain` and `UnlockKeyed` are the only ways to get a sealer, and each asks the
  policy first. `New` takes a `seal.Sealer`, which is an interface. So outside tests, the
  mount gives `New` only a sealer that one of them returned. Review checks it (§15).
- The life of a `Key` is ADR 0062's machine. This layer never holds a `Key`, and the
  sealer that it holds stays usable after `cmd/strata` destroys the `Key`.
- The layer never prints its sealer. A sealer prints a fixed text anyway (ADR 0062 §8).

**No TLA+ model for phase 1.**

- ADR 0013 §1 gives chunk verification and deduplication to Go tests with store fakes, and
  the cache to tests under `-race`.
- ADR 0013 §1 plans a model for the write budget, which is not written yet. There a waiting
  writer performs the drain itself, and a lost wake-up would stop every writer over the
  limit. The scheduler has no such hand-over. One function, under one mutex, admits flights
  after every change. A waiter waits on a channel that is closed once.
- The join of `Store` has no hand-over either. The end of the leader wakes every joined call,
  and each goes on by itself. Whichever is first becomes the next leader.
- That function and the queues are plain data. §15's property 25 runs every short sequence
  of events against the rules. That gives what a small model would.
- **What does need a model is ADR 0068's.** `ConsistencyPoint.tla` uses this layer's promise
  that `Store` returns nil only for a block that may be referenced (§2).
- #111 needs a model with the sweeper in v0.4.

### 15. How it is verified

Tests use a fake of `Objects` that records each call, can hold a call until the test lets
it go, and can fail, cut, alter or lengthen a reply. It can also apply a `PUT` and return
an error. Every concurrent test runs under `-race`. Unless a row says otherwise, each
property is shown with both sealers, and with `compression none`. ADR 0073 §16 has the properties of
a filesystem that compresses. Its rows 21 to 25 belong to this layer.

| # | Property | The defect it catches |
|---|---|---|
| **Keys and sizes** | | |
| 1 | Each kind round-trips through `Store` and `Fetch`, at lengths 0, 1, 15, 16, 17 and the limit. A second `Layer` over the same fake does the `Fetch`, since `Store` fills the cache of its own layer | a kind or an edge length that is not handled |
| 2 | `data` is stored under `b/` only, and each other kind under `m/` only | data blocks among the metadata |
| 3 | The stored key and body equal the golden vectors G4, G5 and G6 of ADR 0062 §14 | a layer that changes what the sealer made |
| 4 | One byte over the limit, a zero name and an invalid kind give `ErrInvalid` with no request | a hole that is fetched, or a block that nothing can read back |
| **Verification** | | |
| 5 | A change of any one byte of a stored body gives `ErrDamaged`, never bytes, and is not cached. In a plain body that is compressed, a change can also give the right plaintext, since deflate ignores some bits. It never gives other bytes. Every byte is tried in bodies of at most 64 bytes. At the limit, the first, the middle and the last are | unverified data that is served |
| 6 | A body that is cut or made longer gives `ErrDamaged`. One that is far too long is not read whole: each `Get` carries exactly `MaxBody` of the kind as its `store.MaxBytes`, for each kind | a memory bound that is checked after the read, or not given to the store at all |
| 7 | Missing, damaged, too long and a store failure are told apart as §2's table says, by the error, the event and the record | a store that is down and is reported as lost data |
| 8 | Encrypted: a block that is asked for as another kind is damaged, on a cold cache and after the right kind was read | a cache that is keyed by the name alone |
| 9 | Plain: an `indirect` block that is asked for as a `dirent` is returned, and so is a compressed block of any kind that is asked for as another kind of the same prefix | a later change of §3's contract that nobody notices |
| 10 | After a failed `Fetch`, the next one asks the store again and can succeed | a failure that is remembered |
| **The cache** | | |
| 11 | A later change of the caller's buffer or of the store's reply does not change a cached block | a cache that shares memory |
| 12 | A returned slice has equal length and capacity | an append that writes into a neighbour |
| 13 | The charge stays within the budget, and counts 256 bytes for each entry | many small blocks that use far more than `--cache` |
| 14 | After any amount of data, the most recently used metadata that fits in its share together is still cached, and the reverse | one long read that evicts all metadata |
| 15 | With `CacheBytes` 0, nothing is cached and everything else works | a hidden need for the cache |
| **Knowledge** | | |
| 16 | The table has exactly the 14 edges | an edge that clears `Suspect` |
| 17 | After many more distinct blocks than the bound, stored or fetched, `KnownEntries` is at most the bound | #106 and #201 |
| 18 | The latest half of `KnownEntries` is still skipped | a bound that forgets what is in use |
| 19 | Damage that is found before the `Store` starts, then a good fetch, then `Store`: one `PUT` and no `HEAD`, with `HEAD` on and off. It logs `block repaired` once | a repair that is lost |
| 20 | Past the `Suspect` bound, each damaged block is still uploaded at its next `Store`, also after a good fetch and with `HEAD` on | an overflow that loses the repair |
| 21 | Plain: damage seen as `indirect` makes the next `Store` of the same bytes as `dirent` upload | knowledge that is keyed by the kind |
| 22 | `Forget` makes a `Known` block upload again, and leaves a `Suspect` one `Suspect` | a hook that loses a repair |
| **The scheduler** | | |
| 23 | 32 `Fetch` calls of one block at once make one `GET`, and all get equal bytes | a read that costs 32 times as much |
| 24 | Never more than `Fetches` `GET`s at once. The flights in `RunningPrefetch` and `LeavingPrefetch` never hold more than half of the slots or of `FetchBytes`. The reserved bytes stay within `FetchBytes`, except for one block that is alone | a limit that does not hold |
| 25 | Over every sequence of up to 6 events on 3 blocks and 2 or 4 slots, the queues keep §9's rules, and some flight can always start or end. §19 has the events, the sizes and the checks | a rare order that strands a flight |
| 26 | No prefetch starts while demand waits | a prefetch that delays a reader |
| 27 | Demand that joins a waiting prefetch overtakes the other prefetches. One that joins a running prefetch makes no second `GET` and frees its share | a reader that waits behind a prefetch |
| 28 | One waiter that cancels returns at once, and the others get the block | one client that cancels another's read |
| 29 | When all cancel, the `GET`'s context ends. A new `Fetch` gets the block and no cancellation error | a newcomer that inherits a dead flight |
| 30 | A `GET` that fails gives every waiter the same error, and the waiters make no more `GET`s | a burst that becomes 32 failing requests |
| 31 | With one slot, and with `FetchBytes` at one block, many walks that each hold a parent and fetch a child all end | hold and wait |
| 32 | A block larger than `FetchBytes` is fetched, alone | a filesystem that cannot be read |
| 33 | A `Fetch` succeeds while every upload slot is taken by a `PUT` that does not return | a consistency point whose uploads block the fetches of calls |
| 34 | A sealer that panics, or calls `runtime.Goexit`, gives every waiter an error, and the slot is free again. The log does not hold the panic's value | a panic that hangs a mount, or shows plaintext |
| **Uploads** | | |
| 35 | Each cell of §8's table, by the requests that are made, for data and for metadata, each with the other's option set the other way. Each cell of §21's table, by the function | a decision that is made somewhere else |
| 36 | Two `Store`s of one block at once make one `PUT`. If the first caller cancels, the second still stores the block | a block that is reported as stored and is not |
| 37 | A `PUT` that fails and stores nothing, one that takes effect and returns an error, and one that fails after `ctx` has ended: each fires no event and caches nothing. Each is followed by a second `PUT` at the next `Store`, with a body that opens to the same plaintext | an unknown outcome that is taken for success |
| 38 | With `HEAD` on: an object of another length is uploaded again, a `HEAD` error leads to a `PUT`, and a block that was found is asked for again at the next `Store` | a `HEAD` that is believed too much |
| 39 | The block is `Unknown`, and no other `Store` of it runs. Bytes that do not have the name `want` then give `ErrChanged` and `seal.ErrNameMismatch`, with no request and no change of knowledge | a parent that names one thing and a bucket that holds another |
| 40 | `Store` through `ReadOnly`: an `Unknown` block gives `store.ErrUnsupported` and no event. A `Known` one gives nil, and so does one that a `HEAD` finds. The reader sees no write in any of them | a read-only mount that writes |
| **The tier, the counters and the end** | | |
| 41 | A tier hit makes no `GET`, and the next `Store` of that block still makes a `PUT` | a local cache that is taken as evidence |
| 42 | A damaged, cut or too long body from the tier is dropped and fetched from the store, and fires no event | a bad disk that damages a read or marks a good block `Suspect` |
| 43 | In an encrypted filesystem, the tier is offered ciphertext only | plaintext on a local disk |
| 44 | Over a scripted run, `Stats` equals a value that the test writes out. `Gets`, `Heads`, `Puts` and the bytes also equal what the fake recorded. Every field of `PrefixStats` is above 0 in both prefixes, and differs between them. A test can use more than one `Layer` for this | a measurement that misleads |
| 45 | `StopPrefetch` abandons each flight that no demand waiter wants, and no other. `Store` and `Fetch` still work, also a `Store` that joined another | a stop during which the calls that still run cannot read |
| 46 | `Close` gives `ErrClosed` at once to each call that waits for a flight, for an upload slot or for another `Store`, also when a request does not return. A `Store` whose own `HEAD` or `PUT` runs returns when that has returned, and `Close` not before. After `Close`, `Fetch` and `Store` give `ErrClosed`, `Stats` still answers, no goroutine is left, and the fake sees no more calls | a request that outlives the mount |
| **ADR 0062's interface** | | |
| 47 | Encrypted: G10 of ADR 0062 §14, stored under `P1`'s name as `data`, gives `ErrDamaged` and `seal.ErrCorrupt`, fires `VerifyFailed`, and is not cached | a fetch that trusts the tag alone |
| 48 | A test sealer changes the caller's buffer when its `Seal` is called, before it seals. It does so in the goroutine of the `Store`, so the test has no race. The `Store` succeeds, and the cached plaintext, the stored body and the name all belong to the bytes that `Store` read | cached bytes that differ from the bytes that were named |
| 49 | A `Seal` error that does not wrap `seal.ErrNameMismatch` is returned as it is, not as `ErrChanged`, with no request | a fault that looks like a changed buffer |
| 50 | An `Open` error that wraps neither `seal.ErrCorrupt` nor `seal.ErrNewer` is returned as §2's table says. It fires no event, and nothing is logged, cached or offered. For a body from the tier, there is also no `Drop` and no `GET` | a fault of the process that marks a sound block `Suspect` |
| **The flight and `New`** | | |
| 51 | A flight that is abandoned before its `GET` makes none. If it is abandoned while the `GET` runs, an answer still has its event, record, offer and place in the cache, and any other error fires nothing | a cancellation that is taken for damage, or damage that is forgotten |
| 52 | A logger that panics on every record changes no result | a good block that is reported as a panic |
| 53 | `New` refuses a nil `Objects`, a nil `Sealer` and each negative number. It gives each zero number the default of §13, and each number reaches what it bounds | a default of 0 that overflows at the first failure |
| **The join of `Store`** | | |
| 54 | A `Store` that joined starts again when its leader ends with no answer of a `PUT`: the leader's `ctx` ends while it waits for a slot, during its `HEAD` and during its `PUT`; its `HEAD` matches; it gets `ErrChanged`, or another error of `Seal`; it panics; it calls `runtime.Goexit`. The joined call then makes a request of its own and returns its own result | a cancellation that is inherited, or a nil that no request backs |
| 55 | A `Store` that joined takes the answer of the leader's `PUT`: nil, or the same cause in an `*Error` with its own `Ref`. It makes no request, adds nothing to the cache or the tier, and does not look at its own `plaintext`. In a plain filesystem this holds between two kinds of metadata | an error that names another block |
| 56 | A fetch finds the block missing after the leader's `PUT` has answered and before the leader returns. A `Store` that had joined before that, and one that joins after it, each return nil only after a second `PUT` | nil for a block that this mount has found missing |
| 57 | With `HEAD` on, damage that is found while the `HEAD` is held gives a `PUT`, although the `HEAD` matches. A `HEAD` that does not find the block gives a `PUT`, although the block has become `Known` | a `HEAD` that hides a repair |
| 58 | A leader that panics or calls `runtime.Goexit`, in `Seal`, `Head`, `Put` or `Tier.Put`: its caller sees the panic with its own value, nothing is logged, and the slot is free. After a panic in `Tier.Put`, a joined call returns nil with no second `PUT` | a panic that hangs a consistency point |
| 59 | After the end of `ctx` or `Close`, a `Store` starts no further request. A `PUT` that returned nil all the same has its event, its place in the cache, its offer, its counts and the result nil. One that failed gives `ctx.Err()` or `ErrClosed`, and counts in `Puts` only | a stored block that is forgotten, or a cut that is reported as a failure of the store |
| 60 | Over many rounds, 8 `Store`s of a fresh block at once make exactly one `PUT`, and all return nil | a leader that does not ask the knowledge again, or that ends its join too early |

**What only review can show:** that no other code reads or writes a block's key; that
`Store` reads `plaintext` once, into its own copy, and gives `Seal` only that copy; that
outside tests, `New` gets only a sealer that `UnlockPlain` or `UnlockKeyed` returned;
that no lock is held across a call of the store; that the leader looks at the knowledge after
it has added its entry; and that `Stored` fires before the join ends. Property 60 finds a
fault in the last two only by chance. That a call which joined a leader that then skipped a
`Known` block starts again is for review too, since no test can hold a leader there.

### 16. The pull requests of phase 1

| PR | What it holds | Waits for |
|---|---|---|
| P1 | `internal/store`'s idle connections, and `cmd/strata-measure` with its package `internal/measure`, as `docs/strata-measure.md` specifies them | nothing |
| P2 | `internal/seal`: kinds, names, the interface with `ErrNameMismatch`, the configuration object, `policy.OpenFilesystem`, and the plain sealer, with the golden vectors G3, G6 and G8 | nothing |
| P3 | `internal/seal`: the key and its machine, and the encrypted sealer, with the golden vectors G1, G2, G4, G5, G7, G9 and G10, the published vectors of the primitives, and the `purego` run in CI | P2 |
| P4 | `internal/block`: the cache and the knowledge | P2, for `Kind` and `Name` |
| P5 | `internal/block`: the flights, the scheduler, the layer's table and `ErrClosed` | P4 |
| P6 | `internal/block`: `Objects`, `Tier`, the whole of `Options`, `New`, and `Layer` with `Name`, `Fetch`, `Prefetch`, `StopPrefetch` and `Close`. `Error`, `ErrMissing`, `ErrDamaged` and `ErrInvalid` | P3, P5 |
| P7 | `internal/block`: `Store`, the upload decision, `ReadOnly`, `ErrChanged`, `Forget`, `Stats` and every counter | P6 |

No PR changes what a user sees, and `CHANGES` gains no line (ADR 0061 §12). The probes are
outside the releases, and `HEAD` has no flag (O2, O3).

**What P2 leaves to P3.** P2 declares nothing that names a `Key`: not `Key`, `NewKey`,
`Destroy`, `ErrNoKey`, `ErrKeySpent`, `NewKeyedConfig` or `UnlockKeyed`. It does decode the
configuration object of an encrypted filesystem, and its policy has every row. So
`UnlockPlain` refuses such an object with `policy.ErrKeyMissing`, and a test shows it with
the object of G2.

**What P3 shows, and what it leaves.** Of the properties of ADR 0062 §14, P3 shows these:

- the encrypted half of 1, 2, 3, 5, 15 and 16, and all of 4, 6, 7, 13 and 24;
- of 8, the refusals at `UnlockKeyed`, but not the requests that are recorded;
- of 12, the prints, the walk and the errors of `internal/seal`, but not the logs at the
  debug level, since `internal/seal` logs nothing;
- of 17, the same forms at `UnlockKeyed`.

The rest needs a bucket, a key file, a command or a whole filesystem. Properties 9 to 11,
14 and 18 to 22, and the open parts of 8 and 12, stay with the pull requests that build
those. P3 reads no key file and adds no flag.

**What must exist before the release.** P2 builds no cap on the `max-chunk` of a plain
filesystem, since ADR 0064 proposes its value (ADR 0062 §6, R3). No release may write format 3
without that cap.

**What P4 shows, and what it leaves.** P4 adds `Ref` and its `Key`, the cache and the
knowledge, and exports nothing else. It makes no request and has no sealer. Its tests use
the names of §18. There, "skipped" reads as "is `Known`", and "uploaded with no `HEAD`" reads
as "is `Suspect`".

| Properties of §15 | What P4 shows |
|---|---|
| 13, 14, 16 | All of it |
| 2 | The key that `Ref.Key` gives for each kind |
| 8 | A block that is cached as one kind is a miss as every other kind |
| 11 | A slice with spare capacity is copied, so the entry shares no memory with it |
| 12 | Every slice that the cache returns has equal length and capacity |
| 15 | With a budget of 0, the cache holds nothing and still returns a usable slice |
| 17, 18, 19, 20, 21, 22 | The states and the counts, by events instead of requests |

P6 and P7 show the properties of the last six rows again, through `Fetch` and `Store`, and
with both sealers. P4 also has one concurrent test for the cache and one for the knowledge.
Property 9 is all P6's, since it needs a fetch.

**What P5 shows, and what it leaves.** P5 adds the pools, the scheduler, the two tables of
§9 and §12, and `ErrClosed`, and exports nothing else. It knows no store, sealer or tier. A
caller gives it the code of a fetch and the memory that it needs. Its tests use the names of
§19, and a test's own code stands in for a `GET`:

| Properties of §15 | What P5 shows |
|---|---|
| 25 | All of it, and the exact edges of `flightPhase` and `layerPhase` |
| 23, 24, 26 to 32 | The number of runs, who waits and what each caller gets |
| 33 | A fetch succeeds while every upload slot is held |
| 34 | A run that panics, and one that calls `runtime.Goexit` |
| 45, 46 | The scheduler's part: which flights end, what each call gets, and that no goroutine is left |

P6 shows the properties of the last four rows again through the `Layer`, with both sealers,
and P7 those that need `Store`. P5 returns `ErrClosed` bare. P6 puts it in an `Error`.

**What P6 shows, and what it leaves.** P6 joins the parts. It builds the cache, the knowledge
and the scheduler. It fires `Verified`, `VerifyFailed` and `GetNotFound`, and writes every
record of §10 but `block repaired`. `New` checks and resolves every number, those of uploads
included. `HeadData` and `HeadMeta` have no effect before P7. P6 counts nothing, and has no
stub of what P7 adds.

P6 has no `Store`. A test fills the fake of `Objects` with bodies that `Sealer.Seal` made, and
reads the knowledge through `lookup` (§18). There, "skipped" reads as "is `Known`", and
"uploaded" as "is not `Known`". Its tests use the names of §20:

| Properties of §15 | What P6 shows |
|---|---|
| 5, 6, 8, 9, 10, 23, 24, 26 to 32, 34, 42, 47, 50 to 53 | All of it |
| 1, 2, 3 | A `Fetch` of a body that the sealer made, or of a golden one: the key that is asked for, and the plaintext |
| 4 | `Name` above the limit, and `Fetch` and `Prefetch` of an invalid `Ref` |
| 7 | The rows of §2's table that a `Fetch` can reach |
| 11 | A later change of the store's reply, and of the tier's body |
| 12, 15 | What a `Fetch` returns, and that it works with `CacheBytes` 0 |
| 17 to 21 | The state after fetches |
| 41, 43 | A tier hit makes no `GET` and leaves the block `Unknown`. A fetch offers the stored body only |
| 45, 46 | What `Fetch` and `Prefetch` do, and that no call follows `Close` |

Property 6 is the block layer's part of property 22 of ADR 0062 §14. P7 shows 22, 33, 35 to 40,
44, 48, 49 and 54 to 60, and the `Store` half of the others.

**What P7 shows, and what it leaves.** P7 adds `Store` with its join, `ReadOnly`,
`ErrChanged`, `Forget`, `Stats` and every counter. `HeadData` and `HeadMeta` have their effect
from here on. It fires `Stored` and writes `block repaired`. Its tests use the names of §21:

| Properties of §15 | What P7 shows |
|---|---|
| 22, 33, 35 to 40, 44, 48, 49, 54 to 60 | All of it |
| 1, 2, 3 | The key and the body that a `Store` puts, and the round trip |
| 4 | A `Store` with an invalid `want`, and one with a `plaintext` above the limit |
| 7 | The rows of §2's table that a `Store` can reach |
| 11, 12, 15 | A change of the caller's buffer after `Store` returned, the slice that a `Store` cached, and a `Store` with `CacheBytes` 0 |
| 17 to 21 | The requests of a `Store` after those stores and fetches |
| 41, 43 | A `Store` after a tier hit makes a `PUT`. A `Store` offers the tier the stored body only |
| 45, 46 | What a `Store` does at `StopPrefetch` and at `Close` |
| 52 | A logger that panics on `block repaired` changes no result |

With P7 the block layer is complete, but for compression, and so is phase 1 but for what §13
measures. Every property of §15 is then shown by a test. Compression comes with the parts C1, C2a, C2b and C3 of
ADR 0073 §18, which also change some of P6's and P7's tests. What §2 and §4 say of a block version that this release does
not know, and what §6 says of the copy, is built with C2a. The reservations of §9 for `deflate` and the record of §10
are built with C3. C1 and C2a are in v0.3. C2b and C3 come with the next release. These stay open:

- what only review can show (§15);
- the record `block layer counters` and its times (§10), which ADR 0069 wires;
- the properties of ADR 0062 §14 that need a key file, a command or a whole filesystem;
- that a consistency point waits for every `Store`, which is ADR 0068's.

**When each may be built.** ADR 0061 §9 says that each ADR is accepted before the code it
governs is written. ADRs 0062 and 0063 are both Accepted, so each PR may start once the
PRs that it waits for have merged. The owner's decision O5 let P1 start before that (§17).

**What this ADR relies on in ADR 0062.** Every body that `Seal` makes for a filesystem, a kind and a
name opens to the one plaintext with that name (ADR 0062 §13, invariant 1). So one valid body can
replace another at any time. The first text relied on more: that `Seal` is a pure function, and that a
second upload writes the same bytes. It said that §8 must be decided again if that changes. ADR 0073
changed it, and its §11 decided §8 again: the decision stays, on the new basis.

### 17. The owner's decisions of 2026-12-21

The draft of this ADR left five questions to the owner, O1 to O5, each with a
recommendation. The session asked: "Do you accept all five recommendations for ADR 0063?"
The owner answered on 2026-12-21: "Accept all five". Each question below keeps its facts
and the alternatives that were not chosen.

#### O1. Buckets with S3 versioning on

**Decided by the owner on 2026-12-21:** strata allows a bucket with versioning on. The
README advises a lifecycle rule that expires noncurrent versions, and warns against a rule
that expires current versions. ADR 0069, the ADR of the cutover, writes that text
(Assumption 20).

**The facts:**

- On a versioned bucket, each `PUT` over an existing key keeps the earlier object, and AWS
  bills every version whole (*Sources*). A bucket with versioning can suspend it, and can
  never become unversioned again.
- Blocks make few extra versions, in the cases of §8.
- **`fsinfo` makes most of them.** Each consistency point writes it again. With 16 retained
  roots of 256 bytes, each version is at least 4 KiB. An untar of 100,000 files by one
  client can make 100,000 consistency points (ADR 0061 §3), so 100,000 versions of one key.
- AWS recommends "storing less than one hundred thousand versions for each object", and
  throttles requests to a bucket when one object has millions (*Sources*). At one
  consistency point each second, a million takes about 12 days, which is derived.
- A lifecycle rule with `NoncurrentVersionExpiration` deletes noncurrent versions after a
  number of days, at least one. It never deletes a current version, so it never deletes a
  block that strata can read.
- **ECS.** A search result quotes Dell articles that describe the same rule for ECS. I
  could not open the article. What ECS does on an overwrite, and whether its buckets have
  versions by default, is not established.
- Versions also help: they can bring back a block or an `fsinfo` that someone deleted or
  wrote over.

| Answer | What changes |
|---|---|
| **Allow, with advice (the owner's decision)** | Nothing in this layer. The README tells the operator to add a lifecycle rule that expires noncurrent versions after a few days. It warns against a rule that expires current ones, which would delete live blocks |
| Allow, and warn at the mount | `internal/store` needs a call that reads the bucket's versioning state, and the credential a permission for it. Whether ECS supports the call is not established |
| Refuse at `strata create`, or at each mount | The same call. Users of a bucket that can never become unversioned would need another bucket |
| Allow, with `HEAD` on by default for such buckets | The same call, and §8's weaker evidence. It saves only the noncurrent versions of blocks, which are the smaller part |

#### O2. Where the throughput probes live

**Decided by the owner on 2026-12-21:** the throughput probes live in the program
`cmd/strata-measure`, outside the releases (§13). It changes nothing that a user sees, and
deletes nothing.

**What it changed.** ADR 0061 §1, which is Accepted, put the throughput probes in
`--check`. Its §9 lets a later ADR move an item to another ADR of its table, and this is not
such a move. So ADR 0061 has a *Revised* line of 2026-12-21, and its §1 and its row for
this ADR in §9 are corrected in place.

**The alternative not chosen:** rows in `--check`, as ADR 0061 §1 said. They would need a
flag to turn them on, since they move gigabytes, and a line in `CHANGES` before the
cutover.

#### O3. Whether an operator can turn `HEAD` on

**Decided by the owner on 2026-12-21:** no operator setting for `HEAD` in v0.3. M4 sets one
default for everybody (§13).
**The alternative not chosen:** a flag. An operator with much repeated content, or a
versioned bucket, could then choose. It is one more setting whose wrong value is hard to
notice.

#### O4. The rule that confirms the 64 KiB metadata block

**Decided by the owner on 2026-12-21:** the 64 KiB block stays if the median `GET` of 64
KiB takes at most twice the median `GET` of 4 KiB, on both stores (§13).
**The alternative not chosen:** judge by a whole cold walk of three levels. It is closer to
what a user feels. But it needs phase 2, which the decision has to come before.

**The result of 2026-12-23.** The owner ran the latency probe of `strata-measure` against
their own S3-compatible store:

| Request | Median |
|---|---|
| `GET` of 4 KiB | 4.408 ms |
| `GET` of 64 KiB | 5.701 ms |

The ratio is 1.29, so the rule holds there. The store is taken to be the owner's Dell ECS,
because the output that reached the session did not name it, and the program cannot tell.

The same run timed a `PUT` of 4 KiB, 64 KiB and 1 MiB. Those times decide nothing here. ADR
0068, *Context*, has them.

**What was not measured.** AWS S3, the other of the two stores. The owner has no AWS
credentials.

**The owner's waiver of 2026-12-23.** The owner accepted the ECS result alone. The rule above
stays as it was decided, and only its second store is waived. So the 64 KiB metadata block is
confirmed, and the pull requests P2 to P6 of ADR 0064 §14 may merge.

**The risk that stays.** If 64 KiB is slow on AWS S3, a smaller block after the release needs
a new storage format.

#### O5. Starting P1 before the review

**Decided by the owner on 2026-12-21:** P1 may start before ADRs 0062 and 0063 are
Accepted, as an exception to ADR 0061 §9. Nothing else may. The owner's measurements
depend on P1, and encryption does not touch it. P4 and P5 wait, since a week is not worth
an interface that could still move.
**The alternative not chosen:** start nothing until both ADRs are Accepted.

### 18. The test surface of P4

As in ADR 0004 §7 and ADR 0040 §10, these unexported names of package `block` are part of
this ADR's interface, so that a clean-room test in the package can reach them. To rename
one changes this ADR.

```go
// newCache returns an empty cache. budget is in bytes, and is 0 or more. 0 caches nothing.
func newCache(budget int64) *cache

// get returns the entry of r, and whether there is one. It is a use of the entry.
func (c *cache) get(r Ref) ([]byte, bool)

// put gives data to the cache as the plaintext of r. Nobody may write to data's array
// afterwards. It returns a slice of the same bytes with cap == len (§6).
func (c *cache) put(r Ref, data []byte) []byte

// bytes returns the charge of each class, the 256 bytes of each entry included.
func (c *cache) bytes() (data, meta int64)

type blockState uint8

const (
	blockUnknown blockState = iota + 1 // String "Unknown"
	blockKnown                         // String "Known"
	blockSuspect                       // String "Suspect"
)

type blockEvent uint8

const (
	blockStored       blockEvent = iota + 1 // String "Stored"
	blockVerified                           // String "Verified"
	blockVerifyFailed                       // String "VerifyFailed"
	blockGetNotFound                        // String "GetNotFound"
	blockForgotten                          // String "Forgotten"
	blockOverflowed                         // String "Overflowed"
)

// String returns the bare name, or "blockState(n)" / "blockEvent(n)" for a value with
// no name.
func (s blockState) String() string
func (e blockEvent) String() string

// blockStates is the table of §7. Name() is "blockKnowledge", and Edges() holds exactly
// its 14 edges. Their order is not pinned.
var blockStates *fsm.Table[blockState, blockEvent]

// blockChange is what one event did to one key.
type blockChange struct {
	From, To      blockState
	Repaired      bool // Stored removed a recorded Suspect entry
	FirstOverflow bool // this event moved the unrecorded count from 0 to 1
}

// newKnowledge returns an empty knowledge. Both bounds are 1 or more.
func newKnowledge(maxKnown, maxSuspect int) *knowledge

// lookup returns the state of r. If r has a Known entry, that is a use of it.
func (k *knowledge) lookup(r Ref) blockState

// fire applies ev to r. It takes the first four events only. Any other gives a zero
// blockChange and an error that wraps fsm.ErrIllegal, and changes nothing.
func (k *knowledge) fire(r Ref, ev blockEvent) (blockChange, error)

// forget removes the Known entry of r, if it has one.
func (k *knowledge) forget(r Ref)

// counts returns the number of entries of each kind, and SuspectUnrecorded.
func (k *knowledge) counts() (known, suspect int, unrecorded int64)
```

- **`From`** is the state after `Overflowed` has fired, if it fires. So after an overflow,
  `Stored` of a key that has no entry goes from `Suspect` to `Known`, with `Repaired` false.
- **The constructors take resolved values.** They apply no default. `New` applies those of
  §13 and refuses a negative number (§2). A negative budget and a bound below 1 are
  undefined here.
- **Every `Ref` given to them is valid.** The layer checks it first (§2). What they do with
  an invalid one is undefined.
- **All methods are safe for concurrent use.** Every slice that the cache returns is
  shared, and nobody may change it.
- **The key of the knowledge** is a comparable value of the prefix class and the 32-byte
  name. It stands for the object key (§7), and needs less memory than the text of
  `Ref.Key`.
- **The fields, the lists and the key's type are not pinned.** A test does not use them.

### 19. The test surface of P5

These names are pinned as §18's are.

**The tables:**

```go
type flightPhase uint8

const (
	flightQueuedPrefetch flightPhase = iota + 1 // String "QueuedPrefetch"
	flightQueuedDemand                          // String "QueuedDemand"
	flightRunningPrefetch                       // String "RunningPrefetch"
	flightRunningDemand                         // String "RunningDemand"
	flightLeavingPrefetch                       // String "LeavingPrefetch"
	flightLeavingDemand                         // String "LeavingDemand"
	flightDone                                  // String "Done"
)

type flightEvent uint8

const (
	flightPromote flightEvent = iota + 1 // String "Promote"
	flightAdmit                          // String "Admit"
	flightAbandon                        // String "Abandon"
	flightSettle                         // String "Settle"
)

// flightPhases is the table of §9. Its name is "flightPhase", and it has 12 edges.
var flightPhases *fsm.Table[flightPhase, flightEvent]

type layerPhase uint32

const (
	layerServing layerPhase = iota + 1 // String "Serving"
	layerQuiet                         // String "Quiet"
	layerClosed                        // String "Closed"
)

type layerEvent uint8

const (
	layerStopPrefetch layerEvent = iota + 1 // String "StopPrefetch"
	layerClose                              // String "Close"
)

// layerPhases is the table of §12. Its name is "layerPhase", and it has 6 edges.
var layerPhases *fsm.Table[layerPhase, layerEvent]
```

A value with no name prints as `flightPhase(n)`, `flightEvent(n)`, `layerPhase(n)` or
`layerEvent(n)`. The order of the edges is not pinned.

**The pool:**

```go
// maxPrefetchRequests is how many prefetch requests one flight keeps (§9).
const maxPrefetchRequests = 4

// newPool returns an empty pool. slots, budget and every need are 1 or more. maxWaiting
// is how many prefetch flights may wait.
func newPool(slots int, budget int64, maxWaiting int) *pool

func (f *flight) phase() flightPhase
func (f *flight) wanted() (waiters, requests int) // both 0 once it is Leaving or Done

// poolStep is what one event did beside its own flight. Start is in the order in which
// the flights started. The order of the other two is not pinned.
type poolStep struct {
	Start  []*flight // now running: the caller starts their code
	Cancel []*flight // were running, now abandoned: the caller cancels their code
	Drop   []*flight // were waiting, now abandoned: their code never runs
}

func (p *pool) demand(need int64) (*flight, poolStep, error)                    // a new flight, with one waiter
func (p *pool) prefetch(need int64) (*flight, prefetchOutcome, poolStep, error) // a new flight, with one request; nil if refused
func (p *pool) joinDemand(f *flight) (poolStep, error)                          // one more waiter
func (p *pool) joinPrefetch(f *flight) (kept bool, err error)                   // one more request, if there is room
func (p *pool) leaveDemand(f *flight) (poolStep, error)                         // one waiter fewer
func (p *pool) leavePrefetch(f *flight) (poolStep, error)                       // one request fewer
func (p *pool) settle(f *flight) (poolStep, error)                              // its code has returned
func (p *pool) withdrawPrefetches() (poolStep, error)                           // every request goes
func (p *pool) withdrawAll() (poolStep, error)                                  // every waiter and request goes
func (p *pool) counts() poolCounts

type poolCounts struct {
	Running, RunningPrefetch int   // flights in a Running or Leaving phase; those of prefetch
	Bytes, PrefetchBytes     int64 // the memory that they reserve
	WaitingDemand            int   // flights in QueuedDemand
	WaitingPrefetch          int   // flights in QueuedPrefetch
	Waiters, Requests        int   // of all flights
}
```

- **A new flight can be in `Start` of the step that made it.**
- **An event that is not legal** gives an error that wraps `fsm.ErrIllegal`, and changes
  nothing: a join of a flight in a `Leaving` phase or `Done`, a leave with nobody to leave,
  and a settle of a flight that does not run.
- **The two withdrawals** abandon every flight that nothing wants any more, and only then
  start others.
- A pool does not know that prefetch has stopped or that the layer has closed. The
  scheduler does.

**The scheduler:**

```go
// schedulerConfig holds resolved values. No default is applied.
type schedulerConfig struct {
	Cache             *cache
	Log               *slog.Logger // nil logs nothing
	Fetches           int
	FetchBytes        int64
	WaitingPrefetches int
	Uploads           int
	UploadBytes       int64
}

func newScheduler(c schedulerConfig) *scheduler

type fetchOutcome uint8

const (
	fetchNone    fetchOutcome = iota + 1 // closed, or ctx had ended: no flight
	fetchHit                             // the cache had it
	fetchJoined
	fetchStarted
)

// fetch returns the plaintext of r. run is the code of a new flight. It runs in a
// goroutine of its own, with no lock held, and must not call the scheduler.
func (s *scheduler) fetch(ctx context.Context, r Ref, need int64, run func(context.Context) ([]byte, error)) ([]byte, fetchOutcome, error)

type prefetchOutcome uint8

const (
	prefetchQueued    prefetchOutcome = iota + 1 // a new flight, which may already run
	prefetchJoined                               // also if the request was not kept
	prefetchCached
	prefetchEnded     // ctx had ended
	prefetchStopped   // stopPrefetch or close
	prefetchNoShare   // half of the slots is 0
	prefetchTooLarge
	prefetchQueueFull
)

func (s *scheduler) prefetch(ctx context.Context, r Ref, need int64, run func(context.Context) ([]byte, error)) prefetchOutcome

// acquire waits for an upload slot and need bytes. release is safe to call twice.
func (s *scheduler) acquire(ctx context.Context, need int64) (uploadCtx context.Context, release func(), err error)

func (s *scheduler) stopPrefetch()
func (s *scheduler) close()
func (s *scheduler) closed() bool                         // takes no lock
func (s *scheduler) counts() (fetches, uploads poolCounts) // in one hold
```

- The outcome of a `fetch` says how the call began. A call that joined and whose `ctx` then
  ended returns `fetchJoined` and `ctx.Err()`.
- A look in the cache by `prefetch` is a use of the entry (§6).
- `acquire` refuses a closed layer first, and then an ended `ctx`. With an error, the context
  and `release` are nil. An upload that holds its slot counts as one waiter in `counts`.
- A run that succeeds gives its slice away, as `put` asks (§6).

**Property 25.** A test drives a pool through every sequence of these events, on three blocks
with a need each:

- a demand and a prefetch of a block. Each joins the flight of the block that can be joined,
  and makes a new flight if there is none. So a block can have several flights;
- for each flight: one waiter leaves, one request leaves, it settles;
- `withdrawPrefetches`, after which no prefetch comes, and `withdrawAll`, after which only
  settles come.

| Slots | Budget | Needs | Events | What binds |
|---|---|---|---|---|
| 2 | 100 | 2, 2, 2 | 6 | the slots, and prefetch's one slot |
| 2 | 2 | 2, 2, 2 | 6 | the memory. Every prefetch is too large |
| 2 | 4 | 1, 2, 6 | 6 | one flight needs more than the whole budget |
| 4 | 8 | 3, 2, 1 | 6 | prefetch's half of the memory |

An event is tried only if it is legal, and a withdrawal only if something is left to
withdraw. A prefetch that is refused changes nothing, so the sequence does not go on from it.
Where the needs are equal, a new block is always the next one, since the others
would only repeat it. After every event, the test checks:

1. `counts` equals what the phases and the needs of the flights add up to.
2. The limits of property 24 hold.
3. Nothing is left to start: the head of the demand queue does not fit. If no demand waits,
   the head of the prefetch queue does not fit.
4. Each flight that started was the head of its queue, and no prefetch started while demand
   waited.
5. `Start`, `Cancel` and `Drop` name exactly the flights whose phase says so.
6. If a flight waits, another one is in a `Running` or `Leaving` phase.
7. A flight that nothing wants is in a `Leaving` phase or `Done`.

At the end of a sequence, the test settles what runs until nothing does. Then every flight is
`Done`, and every count is 0.

### 20. The test surface of P6

These names are pinned as §18's and §19's are. The exported names are §2's and §10's.

```go
// resolved returns o with every zero number but CacheBytes replaced by its default of
// §13. It refuses a nil Objects, a nil Sealer and a negative number, with an error that
// names the field and a zero Options.
func (o Options) resolved() (Options, error)

// These fields of Layer are pinned. A test uses them only through the methods of §18
// and §19.
type Layer struct {
	cache     *cache
	knowledge *knowledge
	scheduler *scheduler
	// other fields are not pinned
}

// errFetchPanicked is the constant error of §2's last row. ErrFault stands beside it there.
var errFetchPanicked error
```

- **`New` uses only what `resolved` returned.** So a test of `resolved` sees every default, and
  a test through the three fields sees that each number arrives.
- **The 256 waiting prefetches are a constant**, and not an option (§13).
- **The memory of a flight** follows from `Sealer.MaxBody` of the kind and from `Sealer.Config()`
  (§9, ADR 0073 §10). A test sees it in `counts`. The same holds for an upload.
- **A sealer in a test can embed a real one** and change one method. So the layer asks the
  sealer itself for `Config`, `MaxBody`, `Name` and `Open`, and looks at no concrete type.
- **What a test compares.** The errors with `errors.Is` and `errors.As`, and the fields of the
  `*Error`. Of a text, only that it holds what §2 says. No test compares two `*Error`s by
  pointer.

### 21. The test surface of P7

These names are pinned as §18's to §20's are. The exported names are §2's and §10's.

```go
type uploadStep uint8

const (
	uploadSkip uploadStep = iota + 1 // String "skip"
	uploadAsk                        // String "ask"
	uploadPut                        // String "put"
)

// String returns the bare word, or "uploadStep(n)" for a value with no name.
func (s uploadStep) String() string

// headAnswer is what Store knows from a HEAD.
type headAnswer uint8

const (
	headOff      headAnswer = iota + 1 // HEAD is off for the kind
	headNotAsked                       // HEAD is on, and was not asked
	headMatches                        // it returned a nil error and exactly the length of the sealed body
	headOther                          // it returned anything else
)

// decideUpload is the upload decision of §8. It is pure.
func decideUpload(s blockState, head headAnswer) uploadStep
```

| State | `headOff` | `headNotAsked` | `headMatches` | `headOther` | any other value |
|---|---|---|---|---|---|
| `Unknown` | put | ask | skip | put | put |
| `Known` | skip | skip | skip | put | put |
| `Suspect` | put | put | put | put | put |
| any other value | put | put | put | put | put |

- **Everything that the table does not name leads to the upload.** A needless upload costs a
  `PUT`. A needless skip loses a block.
- **`Known` with `headOther` is an upload.** Only a block that became `Known` while its `HEAD`
  ran comes there (§8).
- **`Store` asks the function after each look that decides:** in step 1 of §8, as the leader,
  and after its `HEAD`. In step 1, only a skip has an effect. `HeadData` gives the head value
  for the kind `data`, and `HeadMeta` for the others. The look of a joined call after a `PUT`
  that succeeded is no upload decision, and does not ask it.
- **`StoreJoins` of `Stats` is the sign of a call that joined.** It rises before the call waits.
  So a test holds a leader, starts another `Store`, waits until the count rises, and lets the
  leader go. No other name shows a joined call.
- **An upload that waits for its slot** is in `WaitingDemand` of the upload counts of
  `scheduler.counts` (§19).
- **Nothing else is pinned.** The names of the join, of the counters and of the steps of a
  `Store` are the code's own.

## Assumptions

Each is my judgement. The owner's decisions are in *Context*.

1. **The two packages and their names** (§1), and that `internal/block` returns its own
   errors.
2. **`Objects` has no `Delete`** (§2). It turns ADR 0061 §3 into something that the compiler
   checks, for this package.
3. **`Store` takes the name that the caller expects**, and passes it to `Seal` as `want`.
   ADR 0062 §13's fifth invariant asks a consistency point to do so. I put it in one
   place.
4. **`Open` returns new memory in both modes.** ADR 0062 §13's fourth invariant says so since
   2026-12-24. Before, a plain `Open` could return the body itself, and this layer made the
   copy. The copy moved into `Open`, because a compressed body needs none (ADR 0073 §10). The
   tier may keep the body, and never changes it (§10). I chose a copy over a promise by
   `Objects` and `Tier` that a reply is given away. No store makes that promise today, and
   ADR 0004 records what a shared buffer did to the cache (#46).
5. **Plain mode does not detect a wrong kind of metadata** (§3). It follows from a name that
   is the bare SHA-256. The decoders' magic covers it. For an inode-file block, ADR 0065 §2 does.
6. **The decoded form is at most 8 times the plaintext, plus 4 KiB** (§5). The factor is
   mine. An inode record and a reference need about their packed size in Go. A short
   directory entry needs more, for its string header and alignment.
7. **256 bytes for each cache entry, and a quarter for metadata** (§6). The quarter is only
   my choice. The session measured the live heap of the built cache, after two garbage
   collections, on 2026-12-23, with Go 1.27.4 on darwin/arm64 and a budget of 256 MiB. It
   put twice the budget of `dirent` blocks of one size, and then 600 data blocks of 1 MiB.
   The charge was 256 MiB each time:

   | `dirent` block | Entries at the peak | Heap when full of them | Heap after the data |
   |---|---|---|---|
   | 0 bytes | 1,048,576 | 224 MiB | 332 MiB |
   | 60 bytes | 849,479 | 255 MiB | 339 MiB |
   | 200 bytes | 588,674 | 236 MiB | 293 MiB |
   | 1,024 bytes | 209,715 | 255 MiB | 277 MiB |
   | 65,536 bytes | 4,080 | 256 MiB | 256 MiB |

   So 256 bytes cover an entry while the cache is full of small blocks. The last column
   shows the map's memory that stays (§6). I accept that excess and state it.
8. **2^18 and 2^16 entries** (§7). The bounds are my choice. The first text estimated 128
   bytes an entry, which was too low. The session measured the live heap after two garbage
   collections, on 2026-12-23, with Go 1.27.4 on darwin/arm64 and a key of 33 bytes:

   | Structure | Bytes an entry | At 2^18 | At 2^16 |
   |---|---|---|---|
   | `container/list` and a map, at its bound after twice as many insertions | 208 | 52 MiB | 13 MiB |
   | A linked list of our own and a map, measured in the same way | 176 | 44 MiB | 11 MiB |
   | A set, `map[key]struct{}`, after insertions only | 80 | not given | about 5 MiB |

   I keep both bounds, `container/list` for `Known` and a set for `Suspect`. A list of our
   own saves 8 MiB, which is not worth more code. How a set grows when entries come and go
   was not measured. It does not shrink after repairs, so it can keep its few MiB.
9. **The behaviour at the `Suspect` bound** (§7), and that it lasts until the mount ends.
   That a repeated failure counts again is also mine. To count blocks, the layer would have
   to remember them, and there is no room. That an overflow from an unknown block version has no record, and
   takes the place of the one record, is the session's ruling of 2026-12-25.
10. **`HEAD` compares the length** (§8). Nothing asked for it. It is free, and finds an
    object that is cut.
11. **32 and 32 slots, 256 MiB and 256 MiB, 256 waiting prefetches** (§9, §13). Fetches and
    uploads together can reach 64 requests. "Half of the store's concurrency" is read as
    half of the fetch slots.
12. **A reservation counts the buffers of ADR 0073 §10, and no others** (§9). Go can use more for a short
    time. In Go 1.27.4, `io.ReadAll` collects pieces and then copies them into one slice. So
    at the end of a read it holds the body about twice, before the plaintext exists. Memory
    that is already garbage is not counted either. The real peak can therefore pass the
    reservation.
13. **A demand queue in order of arrival, for all kinds** (§9). A large block at its head
    makes small ones wait. With one `max-chunk`, sizes differ by a factor of 16 at most by
    default.
14. **One call of `Store` runs in its caller's goroutine** (§8), so that nothing reads the
    caller's buffer after the call returns.
15. **128 idle connections** (§9). Twice the 64 requests.
16. **The messages, the 5 minutes and the form of the counters** (§10).
17. **The sizes and limits of the probes** (§13), and that the owner can make a bucket for
    them.
18. **v0.2.3's access log gives the duplicate fraction of data** (§13). It follows from
    `putChunk`, which I read. Whether the owner's stores write such a log is not known to
    me.
19. **The numbers of M1 to M12.** Only M4's meaning is in the repository, in ADR 0061 §4.
    So I name the other measurements by what they measure.
20. **ADR 0069 writes the README's text on versioned buckets** (§8, §17). ADR 0061 §1 puts
    the README's v0.3 text at the cutover and the release, but names no ADR for it. ADR
    0069 is the ADR of the cutover, so I give the text to it.
21. **`seal.ErrNameMismatch`, its name and its text** (§2). ADR 0062 §13 lets this ADR add
    to the interface, and names no error for the refusal.
22. **`Store` copies `plaintext` before `Seal` copies it again** (§2, §8). In plain mode a
    body that is not compressed holds the same bytes, so a cache of the body could save that copy. I
    keep one rule for all cases, at the cost of one copy of each block that is uploaded.
23. **What an upload reserves, and that one larger than `UploadBytes` starts alone**
    (§9). The first was twice `MaxBody`, as *Consequences* implied. ADR 0073 §10 makes it three times in a
    filesystem that compresses. The second follows from the rule for fetches.
24. **The status** (*Status*). This ADR named its own condition for acceptance, and the
    condition is met. The changes of 2026-12-22 bring it in line with ADR 0062 as it was
    accepted. They also settle what Assumptions 21 to 23 record, which ADR 0062 leaves to
    this ADR.
25. **The golden vectors are split between P2 and P3** (§16). The first text gave all ten to
    P3, so P2 would have merged a permanent format with no test of its exact bytes.
26. **The rule of the shares is taken literally** (§6). A new entry has no protection, and
    a class can end below its share. The alternative was to protect the newest entry, which
    would let one large block break the other class's promise or the budget.
27. **`put` takes ownership** (§6), and copies only a slice with spare capacity. The cache
    can see a capacity. It cannot see who else can write.
28. **`Known` is an exact LRU** (§7), although only the weaker promise is made. Two
    generations of entries would need less order. But a change of generation would then
    forget up to 131,072 entries under a lock that every `Fetch` and `Store` takes.
29. **The error for an event that a caller may not fire** wraps `fsm.ErrIllegal` (§18). A
    text of its own is needed, since `Forgotten` from `Known` is an edge of the table.
30. **The test surface of P4, and the split of the properties** (§16, §18).
31. **The head of the prefetch queue is not passed either** (§9). Assumption 13 said it for
    demand. One rule for both queues is simpler, and a prefetch that waits costs nothing.
32. **The order in which a call is judged** (§9). In particular, a prefetch joins a flight
    even if it is too large or the queue is full, since a join needs neither.
33. **A promotion is permanent, and a prefetch can wait for ever under demand** (§9). Both
    follow from the table and the rules. I accept both and state them.
34. **4 prefetch requests for each flight** (§9). The number is mine. A prefetch is a hint, so
    one kept request would nearly do. A few keep a flight alive when the first caller goes.
    The alternative was to keep one request for each different `ctx`. A client with many
    calls has many of those.
35. **`StopPrefetch` withdraws every request** (§12). The first text named only a prefetch
    that no demand has joined. A flight that demand joined and left would then hold a slot
    while the final consistency point runs.
36. **`Close` answers waiting calls before the requests have returned** (§12). A request can
    take 30 s to give up (ADR 0054), and the calls have no use for its result.
37. **What the record of a panic holds** (§9). A runtime error's text can quote an index or a
    length, and a panic's value can be anything, so only its type is logged. The names of
    functions and files are strata's own.
38. **An illegal event of a pool is an error that wraps `fsm.ErrIllegal`** (§19), also where
    no machine is asked, such as a leave with nobody to leave. The scheduler makes no such
    call. If a `Fire` failed all the same, the scheduler logs it as ADR 0014 §9 says, after
    the hold, and does the rest of the step.
39. **The test surface of P5, and the sizes of property 25** (§16, §19). Each row runs 6
    events. The session measured it on a laptop, under `-race`. The four rows make 89,126,
    12,505, 270,781 and 566,617 sequences, and take a few seconds together. With 7, 7, 6 and
    6 events there were 1.84 million, which passed in 7.8 s. I stop at 6, so that a CI
    machine with few cores also ends in seconds. That machine was not measured.
40. **What P6 declares, its test surface, and the split of the properties** (§16, §20). The
    whole of `Options` comes at once, so that P7 changes no caller of `New`. Until then,
    `HeadData` and `HeadMeta` are fields with no effect.
41. **The steps of a flight, and one look at its `ctx`** (§4). A look after the `GET` would
    throw away a true answer. A look before the tier would save little.
42. **An `Open` that fails for a fault of this process ends the flight**, also for a body from the
    tier (§4). The alternative was to go on to the store. The same call would then fail again,
    after a paid `GET`. A body with an unknown block version is another case since 2026-12-25: the tier's copy is
    dropped and the store decides, and the store's body fires `VerifyFailed` (§2, §4).
43. **A closed layer is judged before an invalid argument** (§2). §12 says that every later
    `Fetch` gives `ErrClosed`. Either order is harmless, since an invalid `Ref` is a fault in
    strata.
44. **Callers of one flight share one `*Error`** (§2). A copy for each would guard against a
    caller that changes it, and no caller has a reason to.
45. **`Name` checks the limit itself** (§2), so the number 65,536 stands in `internal/block` as
    well as in `internal/seal`. ADR 0062's sealer exports no limit of a plaintext, and no error
    for one that is too long. A test at the limit and one byte above it finds a difference.
46. **A body above `MaxBody` is not copied** (§6). `Open` checks the length first.
47. **The tier is offered the store's reply** (§10). §6 says that
    nobody promises that the reply is unshared. For the cache, that is why `Open` returns new memory.
    The tier does not need it, since its bodies are checked at each hit.
48. **The contracts of `Tier` and `Objects`** (§2, §10), and that the layer adds no timeout. A
    timeout could free the caller, but not the goroutine and the memory of the method that
    hangs. That the tier, and not `Store`, pays for the capacity of a kept body is my choice too.
49. **The keys of the records, and which failures have one** (§10). A handler that calls
    `runtime.Goexit` is not covered: it ends the flight as a panic does (§9).
50. **How a cancelled `GET` and a `Tier.Get` count** (§10).
51. **Which bytes property 5 changes** (§15). 64 bytes cover a whole small body and its tag. To
    try each byte at 1 MiB would hash a terabyte.
52. **A joined call takes only the answer of a `PUT`** (§8). The first text gave it every
    success and every failure of the leader but one. A skip that is inherited can return nil
    for a block that a fetch has found missing since. The look of Assumption 53 would find that
    too. I keep both, so that no nil rests on another call's look or `HEAD`. With `HEAD` on, the
    rule costs a `HEAD` for each joined call.
53. **A joined call looks at the knowledge after a `PUT` that succeeded** (§8), and the join has
    one end, after everything else. The alternative was two moments: the entry leaves the map
    after `Stored`, and the joined calls wake at the end. That leaves a gap between the two
    steps, and it does nothing for a call that joined before the `PUT` answered. It also lets
    two leaders of one key run at once. The look costs one lookup. A stale failure can cause
    one more `PUT`, as §7 accepts.
54. **A failure that is found while a `PUT` runs is cleared by `Stored`** (§7). A version for
    each key would tell an old answer from a new one. It would need memory for each block, for
    an object that is lost within the time of one `PUT`.
55. **After a `HEAD`, the knowledge is asked in every case, and `Known` does not outweigh a
    `HEAD` that did not find the block** (§8, §21). Nothing asked for that cell. It keeps the
    code to one rule, and it leads to the upload.
56. **`Store` reads the upload's context before a `HEAD` too** (§8). The `HEAD` would do no
    harm. But "no request after the end" is one rule for both requests, and simple to test.
57. **A `PUT` that succeeded is a success whatever has ended** (§8). The alternative was to
    return `ErrClosed` or `ctx.Err()` for a block that is stored. That would be true too, but
    the next `Store` would skip the block anyway.
58. **The second look at a flight's `ctx` is for `GetErrors` only** (§4). It keeps a cut `GET`
    from looking like a failure of the store. Assumption 41 stands for everything else.
59. **What each counter counts, and when** (§10): in particular that a joined call is counted
    once and before it waits, that a `HEAD` that failed has no count of its own, and that
    `ErrChanged` has none. `ErrChanged` is a fault in strata, and its caller sees the error.
60. **A joined call can start again without a bound of its own** (§8). In each round one call
    returns. A steady stream of new calls that are all cut could keep one waiting. No caller
    does that, and a consistency point is one fan-out.
61. **A panic in a `Store` is not logged here** (§8). The caller gets it, with its goroutine.
    A flight has no such caller, which is why it logs one (§9).
62. **`ReadOnly` has no part in the decision** (§2). The layer could refuse every `Store` at
    once, but a `Known` block or one that a `HEAD` finds is in the bucket, and nil says so. A
    read-only mount refuses writes above this layer (§14).
63. **The test surface of P7, properties 54 to 60, and that the join needs no TLA+ model** (§14
    to §16, §21).

## Alternatives considered

- **Put the sealer inside the block layer.** One package fewer. But `fsinfo` and the
  configuration object need the sealer and not the layer, and a security review of
  `internal/seal` is easier when it holds nothing else.
- **Return a `Ref` from `Store`, with no `Name`.** One hash less. But a consistency point
  must know every name before its fan-out, for #111 (ADR 0061 §3).
- **`PUT` with `If-None-Match: *`.** One round trip, no extra version, and AWS answers 412 if
  the key exists. But the client still sends the body, and a 412 proves no more than a
  `HEAD` does: damage under the key would stay. The store also sends a conditional write
  only once (ADR 0050 §1), so a lost reply would fail the consistency point. It is worth
  another look if versions of blocks prove costly.
- **A Bloom filter for the known set.** It holds far more entries in the same memory. But a
  false positive skips an upload of a block that is not there, and loses data.
- **A known set on disk, or from a listing at the start.** It outlives a restart. It is also
  evidence from the past, or a listing of hours at the envelope.
- **Evict `Suspect` like `Known`.** §7.
- **Refuse writes at the `Suspect` bound.** It turns damage that a write could repair into an
  outage.
- **One cache list with one LRU.** Simpler. One backup that reads all data would evict every
  metadata block, and each `GETATTR` would then need the store.
- **A cache of decoded blocks in this layer.** It saves decoding. But this layer would have
  to know every format, and its budget would count sizes that it cannot see.
- **One pool for fetches and uploads.** A large consistency point would then fill it, and
  readers would wait for the whole fan-out.
- **Reserve memory until the caller drops the block.** It would bound what callers hold. But
  a walk that holds a parent and waits for a child is then hold and wait, which can
  deadlock.
- **Stop a running prefetch for demand.** Its bytes would be thrown away, and half of the
  slots are free of prefetch anyway.
- **`golang.org/x/sync/singleflight`.** A module outside the standard library is the owner's
  decision. Its documented methods also take no context, so one waiter could not leave.
- **Retry a damaged fetch once.** ADR 0046's `verify` does. On a mount it doubles the cost of
  each read of a damaged block, which any client can repeat.
- **An HTTP endpoint for the counters.** It is a listener that needs its own access control.
- **No join for `Store`.** Two uploads of one block are harmless, and the code would be
  shorter. But two writers of the same new content would then send it twice, and on a versioned
  bucket it is stored twice.
- **A joined call that takes over a leader that was cut.** The seal and the slot would be
  saved. But the leader's work runs in its caller's goroutine, on its caller's bytes. A new
  start needs no hand-over, which is what could lose a wake-up (§14).

## Consequences

- No unverified byte reaches a caller, in either mode, and no flag changes that.
- A burst of small reads of one chunk costs one `GET`.
- The memory of this layer has a bound, whatever a client asks and whatever the bucket
  holds. At the defaults it is about 256 MiB of cache, 64 MiB of fetches, 64 MiB of uploads
  and 57 MiB of knowledge. With compression, the fetches take up to 100 MiB and the uploads up to 138
  MiB (§13). After many small blocks, the cache can keep about a third more
  than its budget (§6). The cache and the knowledge are measured (Assumptions 7 and 8). The
  others are derived, and leave out what Assumption 12 says.
- **What a client can still do.** A small random read on a cold cache costs several metadata
  blocks and one whole chunk (`docs/DESIGN.md` §7). So a client can make the mount fetch,
  and pay for, far more bytes than it asked for, up to 32 requests at a time. There is no
  limit for each client. A read of a missing block costs one `GET` each time. Writes of new content
  cost what they store, and v0.3 never frees it.
- **What callers hold is not bounded here.** The server answers up to 4,096 calls at once: 64
  connections with 64 calls each (ADR 0056, *Context* and §1; ADR 0057 §4). If each held a
  chunk of 1 MiB, that would be 4 GiB. So ADR 0064 must keep §6's rule that a read lets go
  of a block as soon as it has copied what it needs.
- A restart forgets what is in the bucket. Content that is written again is uploaded again.
- `docs/vocabulary.md` has the names of `blockKnowledge` in V10, of `flightPhase` in V11 and
  of `layerPhase` in V12.
- ADRs 0004, 0040, 0048 and 0051 govern `internal/blobfs` until ADR 0069 removes it.
- Hard to change later: the 64 KiB block, which is in the format. Everything else here is
  code.

## What this does not decide

- **The README's text on versioned buckets.** ADR 0069, at the cutover (§17, O1).
- **What is prefetched, and when.** ADR 0071.
- **The flash cache's policies, files and sizes**, and whether its write queue copies a body or
  charges its capacity (§10). ADR 0072.
- **The order of a consistency point, its fan-out and the order of a shutdown.** ADR 0068.
- **The largest `depth`, and each format's decoder.** ADRs 0064 to 0067.
- **How a block's error becomes a `vfs` error.** The backend, in ADRs 0064 and 0069.
- **How `verify` reads, and whether it fetches damage twice.** ADR 0070.
- **Limits for each client** on requests, bytes or money.
- **A total time limit for one request.** ADR 0054 leaves it open, and §9 says what follows.
- **The exclusion and the fence that #111 needs.** v0.4.

## Sources

Fetched on 2026-12-18 through a tool that summarises what it fetches.

- AWS, *Retaining multiple versions of objects with S3 Versioning*:
  <https://docs.aws.amazon.com/AmazonS3/latest/userguide/Versioning.html>. "If you overwrite
  an object, it results in a new object version in the bucket." "Each version of an object
  is the entire object". "After you version-enable a bucket, it can never return to an
  unversioned state. But you can *suspend* versioning on that bucket." (§8, O1)
- AWS, *Troubleshooting versioning*:
  <https://docs.aws.amazon.com/AmazonS3/latest/userguide/troubleshooting-versioning.html>,
  the part on performance. "When you have objects with millions of versions, Amazon S3
  automatically throttles requests to the bucket." "We recommend storing less than one
  hundred thousand versions for each object." (O1)
- AWS, *API Reference*, `NoncurrentVersionExpiration`:
  <https://docs.aws.amazon.com/AmazonS3/latest/API/API_NoncurrentVersionExpiration.html>.
  `NoncurrentDays` "must be a non-zero positive integer". (O1)
- AWS, *How to prevent object overwrites with conditional writes*:
  <https://docs.aws.amazon.com/AmazonS3/latest/userguide/conditional-writes.html>, the part
  on `If-None-Match`. An existing object gives `412 Precondition Failed`. The page does not
  say whether the body is transferred or billed. (*Alternatives considered*)
- AWS, *Performance design patterns for Amazon S3*:
  <https://docs.aws.amazon.com/AmazonS3/latest/userguide/optimizing-performance-design-patterns.html>,
  the parts on parallel requests and timeouts. "Measuring performance is important when you
  tune the number of requests to issue concurrently." "we recommend using a pool of HTTP
  connections and re-using each connection for a series of requests." (§9, §13)
- Go 1.27.4's source, as installed on the development machine; `go.mod` names 1.24. In
  `net/http/transport.go`, the lines that a search gave: `DefaultMaxIdleConnsPerHost = 2`,
  and `DefaultTransport` sets `MaxIdleConns: 100`. In `io/io.go`, the whole of `ReadAll`.
  (§9, Assumption 12)
- `golang.org/x/sync/singleflight`: <https://pkg.go.dev/golang.org/x/sync/singleflight>, the
  documentation of `Group`. (*Alternatives considered*)
- **Secondhand.** Dell, knowledge base article 000056935, *ECS: Object Lifecycle policy is
  not expiring versions*:
  <https://www.dell.com/support/kbdoc/en-ae/000056935/ecs-object-lifecycle>. The fetch was
  refused with HTTP 403. A search summary says that it shows a rule with
  `NoncurrentVersionExpiration` for buckets with versions. (O1)

For the revision of 2026-12-23, nothing was fetched. I read, at `8aad9f3`: `plain.go` and
`seal.go` in `internal/seal`; `limit.go`, `store.go`, and the reads in `s3.go` and
`local.go`, in `internal/store`; `fsm.go`; `cache.go` and `chunkknowledge.go` in
`internal/blobfs`; ADR 0004 and ADR 0018; ADR 0062 §13; and the start of ADR 0040 §10. Then,
at `9482bcf`, `cache.go` and `knowledge.go` in `internal/block`. The memory of the cache and
of an entry is the session's measurement (Assumptions 7 and 8), which I did not repeat. That
a Go map does not shrink is the session's report too. I did not look it up.

For the revision of 2026-12-23 before P5, I read `block.go` and `block_test.go` in
`internal/block`, at `3af72f5`. Of `cache.go` and `knowledge.go` I only searched the
declarations. I had read both at `9482bcf`, as above, and the session found no difference
between the two commits. `fsm.go` I did not open again after the reading above. Of ADR 0014,
a search gave me §3, §4 and §9, and the first 75 lines of §2. I fetched one page, through the
same tool: the documentation of Go's `context`,
<https://pkg.go.dev/context#AfterFunc>. `AfterFunc` runs its function in a goroutine of its
own. "The stop function does not wait for f to complete before returning." It returns true
if it stopped the function from being run. So `Close` waits for the functions that have begun
(§12). That `recover` returns nil in a `runtime.Goexit` is ADR 0003 §4's record.

For the revision of 2026-12-23 before P6, nothing was fetched. I read these at `f4d7087`:

- in `internal/block`, all of `block.go`, `cache.go`, `knowledge.go` and `block_test.go`;
  `scheduler.go` from its errors on; and the helpers of the other test files, with the tests of
  a panic and of `Close` onwards in `scheduler_test.go`;
- in `internal/seal`, all of `seal.go`, `plain.go`, `keyed.go`, `config.go` and
  `helpers_test.go`. Of `key.go`, only what a search gave;
- in `internal/store`, all of `limit.go` and `store.go`; the errors of a reply in `s3.go`; and
  the lines on limits and contexts in `s3.go`, and the methods of `local.go`, by a search;
- ADR 0062 §12 to §14;
- by two searches, what `docs/DESIGN.md`, `docs/adr/README.md`, `docs/adr/exemptions.md` and
  ADRs 0055 and 0061 say of the block layer, and the `Error` and `Warn` records of
  `internal/blobfs`, without its tests.

I did not read ADRs 0037 and 0053. That they govern the text of a store error is what the
session says, and for ADR 0037 also a comment in `s3.go`.

For the revision of 2026-12-23 before P7, nothing was fetched and no web search was made. The
session gave me the questions, with recommended answers from readers of the design. I read these
at `214ce7e`:

- this ADR, all of it;
- in `internal/block`, all of the seven files that are no tests, and of the tests all of
  `layer_fake_test.go`, `layer_test.go` and `layer_flight_test.go`. Of `scheduler_test.go`,
  lines 1 to 385, 1055 to 1239 and 1435 to the end. Of `knowledge_test.go`, the first 116
  lines. Of the other tests, the declarations that a search gave;
- in `internal/seal`, all of `seal.go`, `plain.go` and `keyed.go`, and the declarations of
  `config.go` by a search;
- in `internal/store`, all of `store.go` and `limit.go`. Of `s3.go`, only `Head`, most of `Put`,
  and the lines on `ErrUnsupported`, by a search;
- all of `internal/fsm/fsm.go`;
- ADR 0018 §2 to §4 and half of §5; ADR 0040 §3 to §6; ADR 0054 §4 and most of §5; ADR 0061 §4
  and the end of §3; the invariants of ADR 0062 §13; V10 to V12 of `docs/vocabulary.md`;
- `docs/DESIGN.md`, §3 on the prefixes and on keys, integrity and the cache; the end of §13;
  and the first items of §14;
- all of `.claude/agents/test-author.md` and `.claude/agents/coder.md`;
- by searches: the headings of ADRs 0014, 0018 and 0040; every line of a Markdown file in the
  repository that names ADR 0063 or `internal/block`, up to the first 150; and the lines on the
  block layer and its counters in `docs/DESIGN.md`, `docs/adr/README.md`,
  `docs/adr/exemptions.md`, `docs/strata-measure.md` and ADRs 0055 and 0061;
- by more searches: the lines on keyed machines and security in ADRs 0014 and 0018, on joins and
  `HEAD` in ADR 0040, on `Seal` and the invariants in ADR 0062, and on contexts in ADR 0054; the
  headings of `docs/DESIGN.md`; the Go version in `go.mod`; the guards in
  `.claude/settings.json`; and three searches for file names only.

I did not open ADR 0048 for this revision.

After the code of P7 was written, I read all of its `store.go`, `stats.go`, `fetch.go`,
`layer.go` and `block.go`, and searched its `scheduler.go` for the close of the layer.

In this repository, ADR 0062 as it was accepted, at `d0f5869`: all of it, on 2026-12-22.
This ADR's text on `Seal`, `Open`, the key and the golden vectors follows that reading.
The rest at `9faf93b`, and in the later commits of this branch for ADR 0061:

| Source | What I read of it |
|---|---|
| ADRs 0004, 0018, 0048, 0050, 0054, 0057 and 0061 | all |
| ADR 0062, at `9faf93b` | all. Replaced by the reading at `d0f5869` |
| ADR 0013 | §1 |
| ADR 0014 | §1 to §4, and the first lines of §5 |
| ADR 0040 | §1 to §6, and the start of §7 |
| ADR 0046 | §4, and Assumptions 1 to 11 |
| ADR 0051 | §1 to §5 |
| ADR 0055 | §1 to §7 |
| ADR 0056 | *Context*, §1 to §3, and the start of §4 |
| `docs/DESIGN.md`, `docs/adr/exemptions.md` | all |
| `docs/vocabulary.md` | V7 and V8 |
| `internal/store` | `limit.go` and `local.go`; `store.go`'s interface and `ReadOnly`; `NewS3` and `do` in `s3.go` |
| `internal/fsm`, `internal/loglimit` | `fsm.go` and `loglimit.go` |
| `internal/blobfs` | `cache.go` and `chunkknowledge.go`; `loadChunk` and `putChunk` in `fs.go`; the drain's comments in `budget.go`, by a search |
| `internal/sunrpc` | `maxInFlight` and `maxConns` in `rpc.go`, by a search |
| `cmd/strata` | `check.go`; the `clean shutdown` record and `--verbose` in `main.go`, by a search |
