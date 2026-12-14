# 0040. A write repairs a chunk whose fetch failed verification, and an upload replaces the cached copy

**Status:** Accepted
**Date:** 2026-12-09
**Revised:** 2026-12-10 — after review of the code at `f3d0791`. The reviewer
found that §8's procedure, "write the file's correct contents, by restoring
the file or copying an identical one", and the README with it, promised a
repair that an in-place restore does not make: a write that covers less than
a whole chunk fetches the damaged chunk, fails verification again, and
returns `ErrIO`. §8 now says which writes repair (a new file, or a truncate
to the chunk's start or less before writing), which fail with `EIO` (a write
in place without truncating, unless it covers the chunk whole in one call),
and that a truncate into the damaged chunk makes every commit on the mount
fail; *What this does not decide* gains both gaps. A second review, of
`b936788`, found that §8 and the README listed the ways out of that stuck
trim as complete and left out a single write covering the chunk whole; §8
now lists all five, read from the code, and the README names the same five
(Assumption 18 gains what it takes a client's `fsync` to send). The decision is
unchanged: no table, event, state, operation or log record changes, and
`docs/vocabulary.md` V8 now marks its names as existing as of `f3d0791`.
**Revised:** 2026-12-10 — accepted. Asked, as the session relayed it,
"Accept ADR 0040's assumptions and mark it Accepted?", the owner answered on
2026-12-10 "Accept all": every numbered assumption, 1 to 19, as written, and
the ADR with them. So the status is Accepted; *Assumptions* and its
Assumption 17 say so, and *Context* no longer says the ADR claims no approval
past the owner's decision of 2026-12-06. No decision moved.
**Revised:** 2026-12-13 — cross-references only, for ADR 0048, which decides
#216 and replaces one part of this ADR: §2's rule that a `Get` that answers
`store.ErrNotFound` fires nothing, whose reason was false for a `Known` hash.
§1, §2, §5, §8 and §10 each gain a sentence pointing there. Nothing else
changed.
**Revised:** 2026-12-14 — cross-reference only, for ADR 0051 §2, under which a
`Get` of a chunk refuses an object above the filesystem's chunk size. With
verification on, that refusal is a failed verification. §2 gains a sentence
saying so. The table did not change.
**Issue:** #30, #150

## Context

Every statement about the code here was checked by reading it at `c1b09bd`,
the commit this ADR's branch was cut from. Code is cited by symbol, in
`internal/blobfs/fs.go` unless it says otherwise. Nothing was run.

**What happens now.**

- `FS.knownChunks`, a `map[string]struct{}` under `FS.knownMu`, holds the
  hashes this mount believes the bucket holds correctly. `markKnown` adds a
  hash and nothing ever removes one, so the set grows for the life of the
  mount and is unbounded.
- `putChunk(data)` hashes `data`. If the hash is in the set, it returns at
  once: no store call. Otherwise it makes a `Head` of the chunk's key; if the
  `Head` succeeds it marks the hash known and returns without uploading. If
  the `Head` fails, for any reason, it makes a `Put`, and on success marks the
  hash known and calls `cache.put(hash, data)`.
- `loadChunk(ref)` returns a cache hit as it is (ADR 0004 §4). On a miss it
  makes a `Get`. With verification on (the default; `-verify-chunks`,
  `Config.SkipChunkVerification` false) it hashes what came back; on a
  mismatch it logs `"chunk failed verification"` at `Error` and returns
  `chunk <hash> failed verification: bucket returned <n> bytes hashing to
  <got>: <vfs.ErrIO>`, caching nothing and marking nothing. On a match it
  caches the bytes and marks the hash known. With verification off it caches
  whatever came back and, since #105, marks nothing.
- `chunkCache.put` keeps an entry already present under the hash, charges
  nothing, and refreshes its recency (ADR 0004 §2).

**#30.** A `Head` shows that an object exists at a key, not that it hashes to
the key. When a chunk is corrupt in the bucket, a read fails with `ErrIO`
(#3), but a write of the right bytes does not repair it: either the hash is
already known to this mount (it stored the chunk, verified a fetch of it, or a
`Head` found it, earlier), or the `Head` finds the corrupt object; either way
the upload is skipped, and nothing says so. #30's comment adds a second route,
an unverified fetch marking the hash known, which #105 closed.

**#150.** With verification off, a fetch of a corrupt object caches its bad
bytes B under the hash H. A later write of the right bytes G, if its `Head`
misses, stores G; then `cache.put(H, G)` keeps B. The bucket is right and the
mount is not: reads return B until eviction, and a partial overwrite builds on
B and stores the result under a new hash, which makes the damage permanent.
#150 asks that an ADR decide the remedy, and notes that each remedy changes a
line of ADR 0004: replacing the entry on an upload changes its §2, and not
caching an unverified fetch changes its §5.

**The owner's decision**, of 2026-12-06, as the session gave it, and as
ADR 0038's *Context* item 4 records it: "#30 repairs after a failed
verification, never-read corruption documented." The session's brief spells it
out: the write path learns that a chunk is corrupt when a read's verification
of that hash has failed on this mount; a later write of the right bytes for
that hash then uploads them unconditionally, with no `Head` to skip it, and
the upload is reflected in the cache; corruption in a chunk that has never
been read, so never failed verification, is not repaired by the write path,
and that limit is documented, not solved. No background scrubber, and no new
flag unless one is indispensable. Breaking changes are allowed before v0.1.0.
Standard library only. Every call this ADR makes past that is numbered under
*Assumptions*, and the owner accepted all of them on 2026-12-10.

**What this constrains:** `putChunk`, `loadChunk`, the known-chunk set, which
becomes a machine (§1, §4), and the chunk cache, which gains one operation
(§3); and, through `docs/DESIGN.md` §3, the redesign's block layer (§12).

## Decision

### 1. What a mount knows about a chunk

The known-chunk set becomes **chunk knowledge**: for each hash, one of three
states, held per mount, in memory.

| State | Go | Meaning |
|---|---|---|
| `Unknown` | `chunkUnknown` | this mount holds no belief about the object at the hash's key. A hash absent from the map is `Unknown`. |
| `Known` | `chunkKnown` | this mount stored the chunk, or a fetch of it verified, or a `Head` found an object at its key; and no fetch of it has failed verification since |
| `Suspect` | `chunkSuspect` | a fetch of the chunk failed verification on this mount, and no upload of it by this mount has succeeded since |

| Event | Go | Fired when |
|---|---|---|
| `Stored` | `chunkStored` | `putChunk`'s `Put` of the chunk succeeded |
| `Verified` | `chunkVerified` | `loadChunk` fetched the chunk, verification on, and the bytes hash to its hash |
| `HeadFound` | `chunkHeadFound` | `putChunk`'s `Head` of the chunk's key succeeded |
| `VerifyFailed` | `chunkVerifyFailed` | `loadChunk` fetched the chunk, verification on, and the bytes do not hash to its hash |

The table, `chunkStates`, named `"chunkKnowledge"`, has every one of the
twelve pairs:

| From \ On | `Stored` | `Verified` | `HeadFound` | `VerifyFailed` |
|---|---|---|---|---|
| `Unknown` | `Known` | `Known` | `Known` | `Suspect` |
| `Known` | `Known` | `Known` | `Known` | `Suspect` |
| `Suspect` | `Known` | `Suspect` | `Suspect` | `Suspect` |

The decision is in the last row and the last column:

- **A failed verification makes the hash `Suspect` from any state**, `Known`
  included. A chunk this mount stored, whose object rotted afterwards and
  whose cached copy was evicted, is repairable the moment a read finds the
  damage.
- **Only this mount's own successful upload leaves `Suspect`.** A `Head` that
  finds an object says nothing about its bytes. A fetch that verifies, while
  the hash is `Suspect`, means the bucket was mended by someone else, or that
  a transfer, not the object, was bad; it leaves the hash `Suspect`, at a
  cost of one upload on the next write (Assumption 4).
- **No edge enters `Unknown`**, so the map holds only `Known` and `Suspect`
  entries, and a hash once seen stays in it for the life of the mount, as
  today.

ADR 0048 §1 adds a fifth event, `GetNotFound`, which leads to `Suspect` from
every state, so the table has fifteen pairs since.

### 2. Where each event fires

**`loadChunk(ref)`.** A hole and a cache hit are unchanged: no store call, no
event. A `Get` that fails, `store.ErrNotFound` included, is unchanged and
fires nothing: a missing object is not a verification failure, and a later
write's `Head` misses it and uploads anyway. (That reason is false for a
`Known` hash, which gets no `Head`; since ADR 0048 §3, a `Get` that answers
`store.ErrNotFound` fires `GetNotFound`. Since ADR 0051 §2, with verification
on, a `Get` refused because the object is too long fires `VerifyFailed`.) After a
`Get` that returns bytes:

- **verification on, bytes match:** `cache.put(hash, data)`, then fire
  `Verified`; return the bytes. Unchanged but for the event.
- **verification on, mismatch:** fire `VerifyFailed`, then log the existing
  `"chunk failed verification"` `Error` record and return the existing error,
  wrapping `vfs.ErrIO`, with its text unchanged. Nothing is cached.
- **verification off:** `cache.put(hash, data)`; return the bytes. No event,
  as since #105.

**`putChunk(data)`**, with `hash` the hex SHA-256 of `data` and `key` its
chunk key:

1. Read the hash's state.
2. **`Known`:** return the reference. No store call, no cache change.
   Unchanged.
3. **`Suspect`:** go to step 5. No `Head`.
4. **`Unknown`:** make the `Head`, as today. If it succeeds, fire `HeadFound`:
   if that leaves the hash `Known`, return the reference, with no cache
   change, as today; if it leaves it `Suspect`, a fetch failed verification
   while the `Head` was in flight, so go to step 5. If the `Head` fails, with
   any error, go to step 5, keeping today's `Debug` record for an error other
   than `store.ErrNotFound` and `store.ErrUnsupported`.
5. **`Put`** the bytes under `key`. On failure return today's errors:
   `vfs.ErrROFS` for `store.ErrUnsupported`, and otherwise
   `write chunk <hash>: <err>`; fire nothing and change nothing in the cache,
   so a `Suspect` hash stays `Suspect` and the next flush, which still holds
   the dirty buffer, uploads it again with no `Head`.
6. On success fire `Stored`, then `cache.replace(hash, data)` (§3). If
   `Stored` left `Suspect`, log the repair record of §9. Return the
   reference.

So a write of the right bytes for a `Suspect` hash always reaches the bucket,
or its flush fails with an error naming the chunk, and the commit that would
have named the chunk is not made.

### 3. An upload replaces the cached copy (#150)

`chunkCache` gains one operation:

```go
// replace stores a copy of data under hash, replacing any entry present.
func (c *chunkCache) replace(hash string, data []byte)
```

- It makes its copy as `put` does, after the size guard and before taking the
  mutex, with `make` and `copy`, so `cap == len` (ADR 0004 §1).
- Under the mutex, if an entry for `hash` is present it is removed and its
  length released; the copy is then inserted as the most recently used entry
  and its length charged; least recently used entries are evicted while the
  charge exceeds `maxBytes`, as in `put`.
- If `len(data) > maxBytes`, it stores nothing, but still removes any entry
  present for `hash` and releases its length. A `replace` never leaves the
  entry it was asked to replace.
- It counts neither a hit nor a miss.
- It never writes to the slice it removes. A caller that holds that slice
  from an earlier `get` keeps bytes that do not change (ADR 0004 §1, §3): the
  entry is replaced, not modified.

`put` is unchanged: a `put` of a present hash keeps the entry. `loadChunk`
keeps using `put`, so an unverified fetch can never displace what an upload
cached, whichever lands first. `putChunk` uses `replace` for every successful
upload, whatever the verification setting, and nothing else calls it.

Whatever the order of a repairing upload and a concurrent fetch of the old
bytes on a mount with verification off, the cache ends with the uploaded
bytes: if the fetch's `put` lands first, `replace` displaces it; if `replace`
lands first, the `put` keeps it.

This changes ADR 0004 §2, whose rule for a present hash now holds of `put`
alone, §5, where `putChunk` caches through `replace`, and §7, whose test
surface gains `replace`. With verification on, a cached entry under a hash
already matches it, so `replace` changes nothing a reader can see; it matters
with verification off, where ADR 0004's *Consequences* bullet "a write or
truncate that starts from a cached chunk stores the right bytes" now holds
after an upload too.

### 4. How it follows the state and policy rules

**The state rule.** Chunk knowledge has named states and a table, so it comes
under the state rule (ADR 0018 §1), as ADR 0018 §2 says a change that gives
the known-chunk set named states must. No exemption is granted. Its form is a
*keyed machine*: one machine per hash, all over one table, held as values in
a map:

- `FS.chunkKnowledge map[string]chunkState` replaces `FS.knownChunks`. It is
  guarded by `FS.knownMu`, which keeps its name and its place as a leaf lock
  (ADR 0014 §4): nothing else is acquired, no store call is made and nothing
  is logged while it is held. `New` makes the map empty.
- `(*FS).fireChunk(hash string, ev chunkEvent) (from, to chunkState, err
  error)` is the only writer. Holding `knownMu`, it reads the hash's state
  (`chunkUnknown` when absent), runs `fsm.NewMachine(chunkStates, cur).Fire(ev)`,
  and, if the `Fire` succeeded, stores `to` under the hash, in the same hold.
  It returns what `Fire` returned.
- `(*FS).chunkStateOf(hash string) chunkState` reads one hash's state holding
  `knownMu`, `chunkUnknown` when absent.
- `markKnown` and `isKnown` are removed.
- Every pair has an edge, so no `Fire` can fail with this table. Should one
  fail, after a later change to the table, the caller logs at `Error` with
  ADR 0014 §9's keys `machine`, `from`, `event` and `err`, and returns an
  error wrapping it: `loadChunk` fails the read, and `putChunk` fails the
  flush. In `loadChunk`'s mismatch branch the verification error is returned
  as it is.

The keyed form departs from one convention of ADR 0014 §3, that a machine "is
made once, by the constructor of what owns it, and is never reassigned": the
state of each hash lives in the map, and a `Machine` is made over it for each
`Fire` and dropped. Every write of the state still goes through a `Fire` of
the table, and an illegal transition is still an error, which is what the
state rule asks. A `*fsm.Machine` kept per hash would satisfy the convention
literally, at an allocation and a pointer for every hash the mount has seen
(Assumption 9).

**The policy rule** does not reach chunk knowledge: no decision here is about
who may act. **The link** does not either: no policy's request or gate reads
the state, it records no authority a caller holds, `Stored` follows a write
the policy allowed when the write was applied (ADR 0032), and the other three
events are steps the server takes on a store's answer (ADR 0018 §5).

### 5. With verification off

A mount with `-verify-chunks=false` hashes nothing it fetches, so it never
fires `VerifyFailed` or `Verified`, and no hash is ever `Suspect` there. It
keeps the meaning ADR 0004 §4 and §5 give it, and the flag keeps its meaning:
what is fetched is not checked.

- The write path repairs a chunk on such a mount only when the `Head` misses,
  by failing or answering not found; a `Head` that finds the corrupt object
  marks the hash `Known` and skips the upload, as today.
- #150's remedy applies there in full: whenever such a mount does upload a
  chunk, `replace` puts the uploaded bytes in its cache, whatever an earlier
  unverified fetch cached.
- To repair through the write path, an operator mounts with verification on
  (§8).

Since ADR 0048 §3, a hash can be `Suspect` there in one case: a fetch found no
object at the chunk's key, which needs no hashing to see.

### 6. Concurrency

`knownMu` is taken only inside `fireChunk` and `chunkStateOf`, and never held
across a store call, so `putChunk` reads the state, makes its store calls,
and fires, in three separate holds. The outcomes of the races that opens:

- **A fetch fails verification while a `Head` is in flight**, for a hash that
  was `Unknown`: `HeadFound` from `Suspect` stays `Suspect`, and `putChunk`
  uploads (§2 step 4).
- **A fetch fails verification after `putChunk` read `Known`, or after its
  `HeadFound` left `Known`:** the upload was already skipped. The write is
  ordered before the failure: the commit names a chunk whose object is
  corrupt, which the failed read has just reported, and the next write of
  those bytes uploads them. Nothing is lost that the bucket had not already
  lost.
- **A fetch of the old bytes fails verification after a repairing `Put` was
  sent:** if `VerifyFailed` fires after `Stored`, the hash is `Suspect` again
  though the bucket is right, and the next write of those bytes uploads once
  more. That costs one upload and nothing else.
- **A fetch that verifies, racing a `Put`:** both carry the right bytes, and
  `Verified` and `Stored` both leave `Known`, or, from `Suspect`, `Stored`
  leaves it and `Verified` does not, as §1 says.
- **Two flushes upload the same `Suspect` hash at once:** both `Put` the same
  bytes; the first `Stored` leaves `Suspect`, the second is a self-loop on
  `Known`, and both `replace` with equal bytes.
- **The cache**, with verification off: §3.

A `Read` or a `bufferWrite` whose fetch fails verification fails as today,
with `ErrIO`, whatever else is in flight.

### 7. The cost model

This is the cost of deduplication after this ADR, per chunk a flush uploads,
by the hash's state when `putChunk` reads it:

| State | Store calls | Notes |
|---|---|---|
| `Known` | none | as today |
| `Unknown` | one `Head`; then one `Put` only if the `Head` fails or `HeadFound` leaves `Suspect` | as today, but for the race of §6 |
| `Suspect` | one `Put`, no `Head`, until one succeeds | new: the repair |

- No write downloads anything, and no write hashes anything more than today:
  `putChunk` already hashes its bytes to name them. Deduplication still
  trusts a `Head`, which costs one round trip and no body.
- A `Suspect` hash costs at most one extra `Put` per write between its
  failure and the first successful upload, plus one more for each failed
  verification that lands after a repairing `Put` (§6). It then costs what a
  `Known` hash costs.
- Reads cost what they do today: a hit is a map lookup; a miss is a `Get` and,
  with verification on, one SHA-256 of the bytes fetched. `fireChunk` is one
  map lookup and one map write under `knownMu`.
- **Memory:** one map entry per distinct hash this mount has stored, verified,
  found by a `Head`, or seen fail verification. The value is one byte where it
  was an empty struct, and the set of hashes is the same as today's but for
  hashes whose fetch failed, which today were never added. It is unbounded,
  as the known set is today (Assumption 3).
- `replace` costs what `put` costs: one allocation and one copy of the chunk,
  outside the cache's mutex.

### 8. What is not repaired

The write path repairs only what this mount has seen fail verification since
it started. In particular:

- **A corrupt chunk that this mount has never fetched** is not repaired by a
  write of its bytes: the hash is `Unknown`, the `Head` finds the corrupt
  object, the hash becomes `Known`, and the upload is skipped, silently. The
  next read of it on this mount that misses the cache fails verification and
  makes it `Suspect`, after which a write repairs it.
- **A chunk this mount stored, and still holds in its cache,** reads back
  correctly from the cache whatever has happened to the object, so nothing on
  this mount sees the damage until the entry is evicted.
- **A failure is this mount's alone.** A failed read on one mount marks
  nothing on another, and a restart forgets every mark.
- **With verification off**, nothing is ever `Suspect` (§5).
- **Nothing scans the bucket.** A chunk no file references, or that no one
  reads, stays as it is.

The procedure, which the README states: with verification on, read the
damaged file on the mount that will be written to, so that the read fails;
then, on that same mount and before it restarts, write the file's correct
contents in a way that never fetches the damaged chunk, as below; the next
commit uploads the chunks. The `Info` record of §9 confirms each chunk
repaired.

ADR 0048 §5 says what holds for a chunk whose object is missing, not damaged:
since that ADR the same procedure works for it, with verification on or off,
and a restart can take the place of the failed read.

**Which writes repair.** A write into a chunk that the file does not already
hold in a dirty buffer builds the chunk's new contents from the stored ones:
`bufferWrite` fetches the stored chunk with `loadChunk` unless that one call
starts at the chunk's first byte and covers `ChunkSize` bytes or more, or the
chunk's index is at or past the end of the file's chunk list. A fetch of a
damaged chunk fails verification, so such a write fails with `ErrIO`, and
`EIO` at the client, and repairs nothing. For a damaged chunk at index `d` of
a file, whose bytes begin at offset `d × ChunkSize`, read at `f3d0791`:

- **Works: a new file.** Writing the correct contents into a new file, such
  as a copy made beside the damaged one and renamed over it, or an identical
  copy anywhere on the mount. A new file has no chunk list, so no write
  fetches. The repair is by hash, so it mends the object for every file that
  names the chunk.
- **Works: truncating first.** Truncating the damaged file to a length of
  `d × ChunkSize` or less, zero included, and then writing. Opening the file
  with `O_TRUNC`, as `cp` does onto an existing file and a shell's `>`
  redirection does, sends that truncate to zero (Assumption 18), and so does
  `dd` without `conv=notrunc` or `seek=`. `truncate` drops the
  damaged chunk from the file's chunk list (ADR 0006 §3(a)), so no later
  write fetches it, however small the writes and in whatever order they
  arrive. A flush part-way through uploads a partial buffer under a new hash,
  which a later write into the same index reads back, from the cache or the
  bucket, like any other chunk; when the chunk is whole again it hashes to
  the damaged chunk's hash, which is `Suspect`, and is uploaded.
- **Fails with `EIO`: writing in place without truncating**, such as
  `dd conv=notrunc` or `rsync --inplace`, whenever the first write into the
  damaged chunk since the file's last flush starts past the chunk's first
  byte or covers less than `ChunkSize` bytes. Kernel clients commonly send
  writes smaller than a chunk, and nothing aligns their writes with chunk
  boundaries; the server's `wtmax` is 1 MiB, so with `-chunk-size` above
  1024 KiB no single `WRITE` can cover a chunk. A file's last chunk, when it
  is shorter than `ChunkSize`, can never be covered so, since a write that
  covers `ChunkSize` bytes from its start makes the file longer. Such a write
  repairs nothing, but the hash is `Suspect` after its failed fetch as after
  a failed read, so a write that works, made next on the same mount, repairs
  it.
- **Makes every commit on the mount fail: truncating into the damaged
  chunk**, to a length more than `d × ChunkSize` and less than the chunk's
  end. The cut is kept as a pending trim (ADR 0006 §3(b)), and a flush applies
  a trim by fetching the chunk (ADR 0006 §5), which fails; the trim stays, so
  the file's every flush fails, and `flushAll` and `settleAll` return the
  first failure, so every `Sync` on the mount fails. Read at `b936788`, from
  every write of `openFile.pendingTrim` and every removal from `FS.open`,
  these are all the ways the trim goes and commits succeed again:
  - the file is truncated to `d × ChunkSize` or less, which drops the trim
    with the chunk (ADR 0006 §3(a));
  - one write covers the chunk whole, every byte from offset `d × ChunkSize`
    to `(d + 1) × ChunkSize`: `bufferWrite` takes it as a whole overwrite,
    fetches nothing, and replaces the trim with a dirty buffer (ADR 0006
    §4). With `-chunk-size` above 1024 KiB no single `WRITE` can;
  - the file's last name is removed, or another file is renamed over it,
    which drops its buffers and its trims (`dropOpen`);
  - the chunk becomes fetchable with its right bytes, so the next flush's
    fetch succeeds: another mount uploads them, or this mount does, from
    another file that holds them. The failed fetch has made the hash
    `Suspect` (or, for a missing object, a `Head` misses), so that file's
    flush uploads the chunk (§2) and caches it (§3). A `COMMIT` of that file
    flushes it before its `Sync` (`Commit`), which then finds the chunk in
    the cache; a plain `Sync` reaches it only if `flushAll` happens to
    flush that file first;
  - the mount restarts, which discards the trim with every change the mount
    has not committed, all of them since the truncate included.

  This behaviour predates this ADR, holds for a chunk whose object is
  missing as much as for a damaged one, and is not changed here (*What this
  does not decide*).

### 9. Observability

- `VerifyFailed` keeps the existing `Error` record, `"chunk failed
  verification"`, with its keys `key`, `expected`, `got` and `bytes`,
  unchanged.
- A `Stored` that leaves `Suspect` logs one record at `Info`, message
  `"chunk repaired"`, with the keys `key` (the chunk's full object key) and
  `bytes` (the length uploaded), and ADR 0014 §9's `machine`
  (`"chunkKnowledge"`), `from` (`"Suspect"`), `to` (`"Known"`) and `event`
  (`"Stored"`).
- No other transition is logged: they happen on every read miss and every
  write, and a record of each would be noise.
- A failed `Fire` is logged as §4 says.

### 10. The test surface

Following ADR 0004 §7, these unexported names in package `blobfs` are part of
this ADR's interface, so that a clean-room test can reach them. Renaming any of
them changes this ADR. ADR 0048 §6 adds `chunkGetNotFound`, with `String`
`GetNotFound`, and with it three edges.

```go
// chunk knowledge, in internal/blobfs/chunkknowledge.go
type chunkState uint8

const (
	chunkUnknown chunkState = iota + 1 // String "Unknown"
	chunkKnown                         // String "Known"
	chunkSuspect                       // String "Suspect"
)

type chunkEvent uint8

const (
	chunkStored       chunkEvent = iota + 1 // String "Stored"
	chunkVerified                           // String "Verified"
	chunkHeadFound                          // String "HeadFound"
	chunkVerifyFailed                       // String "VerifyFailed"
)

// String returns the bare name, or "chunkState(n)" / "chunkEvent(n)" for a
// value with no name (ADR 0014 §3).
func (s chunkState) String() string
func (e chunkEvent) String() string

// chunkStates is the table of §1: Name() is "chunkKnowledge", and Edges()
// holds exactly its twelve edges. Their order is not pinned.
var chunkStates *fsm.Table[chunkState, chunkEvent]

// chunkStateOf returns hash's state on this mount; chunkUnknown when the
// mount has no entry for it. hash is the lowercase hex SHA-256, as it
// appears after chunkPrefix in the chunk's key.
func (f *FS) chunkStateOf(hash string) chunkState

// in internal/blobfs/cache.go (§3)
func (c *chunkCache) replace(hash string, data []byte)
```

ADR 0004 §7's names (`FS.cache`, `newChunkCache`, `put`, `get`, `stats`) and
`chunkPrefix` stay as pinned. `fireChunk`, `FS.chunkKnowledge` and `knownMu`
are not part of the test surface: a test observes the machine through
`chunkStateOf` and through the store calls a write makes.

**What the tests demonstrate.** Each through `New`, the `vfs.FS` methods and a
store under the test's control, with a chunk corrupted by overwriting its
object directly in the store with bytes of the same length that differ:

1. #30's done-when: a read on a mount with verification on fails with
   `ErrIO`; a write of the right bytes and a `Sync` on the same mount make a
   `Put` of the chunk's key and no `Head` of it; the object then holds the
   right bytes; a read on the same mount, and on a fresh one, returns them.
2. A chunk the mount itself stored, whose object is corrupted and whose cached
   copy is absent, becomes `Suspect` on a failed read, and the next write
   uploads it.
3. The limit of §8: on a mount that has not read the corrupt chunk, a write of
   its bytes makes a `Head`, no `Put`, leaves the object corrupt and the hash
   `Known`; a read then fails, and a further write repairs it. A failure on
   one mount does not make another mount upload.
4. A repairing `Put` that fails makes the `Sync` fail, leaves the hash
   `Suspect` and the object corrupt, and the next `Sync` uploads with no
   `Head`.
5. #150's done-when: with verification off, after a read caches the corrupt
   bytes and a write's `Head` misses, the `Put` stores the right bytes and a
   read on the same mount returns them, as does `cache.get`.
6. With verification off and a `Head` that finds the object, nothing is
   uploaded and the read still returns the corrupt bytes, with the hash
   `Known` (§5).
7. `replace`'s rules (§3), and `put`'s unchanged rule beside it.
8. The table: its name, its twelve edges, every pair legal, and the `String`
   values.
9. The race of §6's first bullet, if it can be driven without sleeping: a
   fetch that fails verification while the `Head` is held makes `putChunk`
   upload once the `Head` is released.

The existing tests of #105 stand. `TestUnverifiedMountKnowsAHashItsHeadFound`
records the `Head` path "until #30 decides it"; this ADR keeps it (§2 step 4,
Assumption 5), so it stands as written.

### 11. TLA+

No spec changes. ADR 0013 §1 gives chunk verification and deduplication
(#30, #31) to Go tests with store fakes, not to TLA+, since each compares one
object's bytes with its key inside one call. `CommitProtocol`'s `Flush` models
`putChunk` as making the chunks present before the snapshot, which still
holds: a `Suspect` hash is uploaded, and a skipped upload is one the model
already allows. `trace.tsv`'s row for `FS.putChunk` (action `Flush`, lock
`openFile.mu, held by flushOpen`) stands, and so does `putChunk`'s doc line
`// TLA+: docs/tla/CommitProtocol.tla Flush`. `docs/vocabulary.md` gains V8
for the machine's names (ADR 0014 §10), reserved by this ADR until the code
is on the branch; no spec uses them.

### 12. Documents

- `docs/DESIGN.md` §3's rules "Storing is idempotent" and "Fetching verifies"
  rested on the reasoning #30 found false. They now say that a block whose
  fetch failed verification is uploaded again by the next store of its bytes,
  and that a mismatch can be repaired that way, so the redesign's block layer
  inherits this ADR.
- `README.md`, *Honest limitations*, gains the limit of §8 and the procedure.
  The architect applied it, with the two lines below, in this ADR's branch.
- `CHANGES` gains two lines, neither `BREAKING:`, since no deployment needs to
  act:
  - `Writing a chunk's correct contents on a mount where a read of that chunk failed verification uploads it again and repairs the object in the bucket, where before the write was skipped because an object with that name existed; a corrupt chunk that the mount has not read since it started is still not repaired by a write.`
  - `A chunk a mount uploads replaces whatever its chunk cache held under that name, so a mount with -verify-chunks=false reads back the bytes it stored rather than corrupt bytes it fetched earlier.`

## Assumptions

Each is a judgement call past the owner's decision. **The owner confirmed all
nineteen, as written, on 2026-12-10**, as the session relayed it ("Accept
all"), so none of them is any longer awaiting confirmation.

1. **Chunks only.** ADR 0038 §8 and its Assumption 9 say that reading past a
   snapshot that fails its check "is #30's". #30's text and done-when are
   about `putChunk`, and the owner's decision names a failed verification and
   a write, which a snapshot has no path for: a snapshot is never rewritten
   with the same bytes. So repair of a snapshot is not decided here and is
   left to a follow-up issue, and the README's "nothing repairs it yet" for a
   snapshot stands.
2. **Per mount, in memory, lost at restart** (§8). "On this mount" is the
   owner's; that the mark is not persisted, not shared between mounts, and not
   rebuilt at mount time is mine. Persisting it would need an object in the
   bucket, which a corrupt bucket is the wrong place to trust.
3. **Unbounded, like the known set** (§7). The map gains entries only for
   hashes this mount fetched and found corrupt, which needs a corrupt bucket,
   not a client's request; a client can already grow the known set by writing
   distinct data. Bounding the map is left open (*What this does not decide*).
4. **Only this mount's upload leaves `Suspect`** (§1). The alternative,
   `Verified` from `Suspect` to `Known`, would avoid one upload after an
   external mend, but would let a stale verified fetch, racing a later
   failure, clear the mark while the object is corrupt. One extra `Put` is
   cheaper than that doubt.
5. **A `Head` that finds the object still marks the hash `Known`** (§2 step
   4), keeping deduplication at one `Head`. #30's done-when says "`markKnown`
   cannot retain a hash that was only ever confirmed by a probe against a
   corrupt object". This ADR meets that only as the owner's decision narrows
   it: such a hash stays `Known` until a read on this mount fails, and then
   becomes `Suspect`. A hash confirmed only by a `Head` against a corrupt
   object that is never read stays `Known`, which is §8's documented limit.
6. **A failed verification clears `Known`** (§1). Not in the owner's words,
   but without it a chunk this mount stored could never be repaired on this
   mount, which is the common case for a long-running mount.
7. **#150's remedy is `replace` on every upload, not "do not cache an
   unverified fetch".** The latter would make every read on a mount with
   verification off fetch from the bucket, and would leave the order of a
   fetch and an upload to chance. `replace` is used whatever the setting,
   since with verification on it changes nothing a reader sees.
8. **Verification off keeps its meaning** (§5): nothing fetched is hashed, so
   such a mount repairs through the write path only when its `Head` misses.
   Hashing on fetch without refusing, so that a mount with verification off
   could still mark `Suspect`, is weighed below.
9. **The keyed machine** (§4): values in a map, a `Machine` made per `Fire`,
   rather than a `*fsm.Machine` per hash, for memory. ADR 0014 §3's "made
   once" convention is read, for a keyed family, as §4 says, and ADR 0014
   gains a `Revised` line pointing here.
10. **Names.** `chunkState`, `chunkEvent`, `chunkStates`, `"chunkKnowledge"`,
    `FS.chunkKnowledge`, `fireChunk`, `chunkStateOf`, the bare names of §1,
    `replace`, and keeping the lock's name, `knownMu`, which ADR 0013 §4 and
    ADR 0014 §4 cite, are mine.
11. **Logs** (§9): an `Info` record per repaired chunk, and none for other
    transitions. Its message and keys are mine.
12. **The race outcomes of §6** are accepted, not prevented: preventing the
    second would mean holding a lock across a store call.
13. **No flag, no admin command, no scrubber.** The owner ruled out the
    scrubber and a flag unless indispensable; none is.
14. **Oversized `replace` removes the old entry** (§3): an entry the caller
    has just shown to be possibly wrong is not kept for want of room.
15. **`docs/DESIGN.md` §3 is changed** (§12), since its stated reason for
    trusting an existing object is the one #30 found false, and the spec is
    normative over this ADR.
16. **Not `BREAKING:`.** Nothing on disk or on the wire changes, and no
    deployment has to act.
17. **Status Proposed**, as the session asked, until the code and tests
    land. The code and tests landed (`f3d0791`), and the owner accepted the
    ADR, with every assumption here, on 2026-12-10; it is Accepted since.
18. **What a client sends for a restore** (§8, revised 2026-12-10). NFSv3
    has no open procedure (RFC 1813), so a client can carry `O_TRUNC` to the
    server only as a `SETATTR` that sets the size, which §8 takes to be a
    size of zero, before the writes; and §8 takes kernel clients to send
    writes no larger than their negotiated `wsize`, often smaller than a
    chunk and not aligned with one. For the way out of a stuck trim that
    uploads the chunk from another file, §8 and the README take a client to
    send a `COMMIT` of a file when an application calls `fsync` on it after
    unstable writes. None of these was checked against a client's source or
    a packet trace. The behaviour §8 states for each kind of write
    is read from the server's code at `f3d0791` and holds whatever the client
    sends; only which kind a given tool produces rests on this assumption.
19. **The revision changes no design** (§8, revised 2026-12-10). The session
    asked that it change none. The gap the review found, a write in place
    that covers a damaged chunk in pieces, and one found while reading the
    code for the revision, a pending trim of a chunk that cannot be fetched,
    are documented here and not fixed; whether to fix either is left to the
    follow-up issues *What this does not decide* names.

## Alternatives considered

- **Fetch and verify instead of `Head`.** Correct for never-read corruption
  too, and self-healing, but every deduplicated write becomes a full download
  and a hash. The owner chose to document never-read corruption instead.
- **Trust the `ETag`** as an MD5 where the backend gives one. Not universal,
  not for multipart uploads, and not a SHA-256 of what the key names.
- **An explicit repair flag or admin command** that re-uploads
  unconditionally. Needs an operator to know which chunks, and the owner asked
  for no flag unless indispensable. A failed read already says which chunk.
- **A background scrub** (`docs/DESIGN.md` §8's sweeper). Ruled out by the
  owner for this change.
- **Drop the hash from the known set on a failed verification, with no
  `Suspect` state.** The next write's `Head` would find the corrupt object and
  skip again. The mark has to say "do not trust a `Head`".
- **Two sets, known and suspect, with no table.** The same behaviour, but the
  rule that a `Head` or a verified fetch does not clear a suspect would live
  in conditions spread over two functions, which is what the state rule
  exists to prevent.
- **Do not cache an unverified fetch** (#150's other remedy). Assumption 7.
- **Hash on fetch with verification off, serve the bytes anyway, and mark
  `Suspect` on a mismatch.** It would let a salvage mount repair, at the cost
  of the hash that verification costs. But it changes what
  `-verify-chunks=false` means, and the salvage case is better served by
  repairing on a mount with verification on (§8).
- **A `*fsm.Machine` per hash.** Assumption 9.

## Consequences

- Writing a chunk's right bytes after a failed read on the same mount repairs
  the bucket, or fails the flush with an error naming the chunk; the mount's
  cache and its later reads follow.
- With verification off, an upload always wins in the cache.
- Deduplication costs what it did, but for the cases of §7.
- Corruption that no read on the writing mount has found is still not
  repaired by a write; the README says so and gives the procedure.
- The known-chunk set is a machine now, and its table is where a later
  change to what a mount trusts is made.

## What this does not decide

- **Repairing a snapshot that fails its check** (ADR 0038 §8, Assumption 1).
- **Finding corruption that is never read**: a scrubber, `docs/DESIGN.md` §8's
  sweeper, or a tool that verifies a bucket without serving it (ADR 0038's
  *What this does not decide*).
- **Bounding the chunk-knowledge map**, or the known set it replaces.
- **Verifying cache hits** (ADR 0004 §4).
- **Sharing a failure between mounts**, or keeping it across a restart.
- **A write in place that covers a damaged chunk in pieces** (§8). Such a
  write fetches the chunk to fill the bytes it does not cover, and fails.
  Letting it through would need `bufferWrite` either to treat a single
  write that covers every byte the stored chunk holds, shorter than
  `ChunkSize`, as a whole overwrite, or to defer the fetch until a flush or a
  read finds a byte no write has covered. Either changes what a write
  fetches for every chunk, not only a `Suspect` one, and so ADR 0005 and
  ADR 0006 with it; it is left to a follow-up issue.
- **A pending trim of a chunk that cannot be fetched** (§8), which fails
  every `Sync` on the mount until one of the five ways §8 lists clears it.
  It predates this ADR (ADR 0006 §5) and is left to a follow-up issue.

## Sources

- <https://docs.aws.amazon.com/AmazonS3/latest/userguide/Welcome.html>,
  *Amazon S3 data consistency model*, fetched 2026-12-09: "strong
  read-after-write consistency for PUT and DELETE requests … This behavior
  applies to both writes to new objects as well as PUT requests that
  overwrite existing objects", and "A process replaces an existing object and
  immediately tries to read it. Amazon S3 returns the new data." Taken for §2
  step 5: a successful `Put` over the corrupt object is what a later `Get`, on
  any mount, returns. The same page says S3 Object Lock can prevent an
  overwrite; a `Put` refused that way fails the flush, as any failed `Put`
  does. Other S3-compatible servers are not covered by this source.

The four below were fetched on 2026-12-10 for §8's revision, and give only
what the tools named there do to an existing file; what reaches the server
is Assumption 18.

- <https://pubs.opengroup.org/onlinepubs/9799919799/utilities/cp.html>, POSIX
  `cp`, step 3.a.ii: an existing regular `dest_file` is opened with "the
  bitwise-inclusive OR of O_WRONLY and O_TRUNC as the oflag argument".
- <https://pubs.opengroup.org/onlinepubs/9799919799/utilities/V3_chap02.html>,
  POSIX *Shell Command Language* §2.7.2, *Redirecting Output*: an existing
  file named by `>` "shall be opened as if the open() function was called
  with the O_TRUNC flag set".
- <https://pubs.opengroup.org/onlinepubs/9799919799/utilities/dd.html>,
  POSIX `dd`: `conv=notrunc` means "Do not truncate the output file.
  Preserve blocks in the output file not explicitly written by this
  invocation"; without it, and without `seek=`, "the output file shall be
  truncated before the copy begins if an explicit of=file operand is
  specified". So plain `dd of=file` truncates first, and is a write that
  repairs.
- <https://download.samba.org/pub/rsync/rsync.1>, the rsync manual page,
  `--inplace`: "instead of the default method of creating a new copy of the
  file and moving it into place when it is complete, rsync instead writes
  the updated data directly to the destination file". Only the first part
  of the page was read. So rsync's default is a new file, which repairs,
  and `--inplace` writes in place.
