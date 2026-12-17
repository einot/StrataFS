# 0060. A commit copies the namespace under the lock and encodes the copy outside it

**Status:** Accepted, by the owner's decision of 2026-12-17
**Date:** 2026-12-17
**Issue:** #204

**Revised:** 2026-12-17 — the measurement of §10, which the session made after
coder's commit `5ec6b73`, and the review of that commit. §10 now gives the
figures and how they were taken. At 1M files the wait met the expectation. At
3M files it was 0.80–0.84 s. That is above the expected 0.6 s, but under the
bound that sends the fix back, so the decision stands. The remaining wait is
about a fifth of the earlier one, not the fifteenth that §1 derived from a
plain copy. So §1, *Consequences* and *What this does not decide* now give the
measured figures, and *Consequences* says that a commit takes 20% to 40%
longer. After the review, §3 names the in-place write of `Chunks` that its
clone guards against, and §9 C3 makes that write. The session also ran C3
against a mutant without the clone of `Chunks`, and C3 failed in 5 of 5 runs.

## Context

**The defect.** #204, as the session gave it: `seal`, in
`internal/blobfs/commit.go`, holds `FS.mu` for writing while `encodeSnapshot`
turns every inode into JSON and gzips it, and while the result is hashed. Every
call waits for that hold, reads included.

The session measured it on 2026-12-12. The setup was an M5 Pro, go1.27.4,
`blobfs` called directly, a local bucket, and files of one small chunk each,
1,000 to a directory. The machine was swapping at the end, so the figures are
approximate. GC pauses stayed under 0.25 ms, so the garbage collector does not
cause the wait. The hold causes it.

| Files | Longest `GETATTR` wait during a commit | A plain copy of every inode under the lock | Live heap | Peak RSS |
|---|---|---|---|---|
| 1,000,000 | 1.4–1.5 s | 0.08 s | 0.35 GB | 2.3 GB |
| 3,000,000 | 4.6–5.0 s | 0.3 s | 1.0 GB | 7.4 GB |
| 5,000,000 | 8.5–10.1 s | 0.6 s | 1.7 GB | 12.0 GB |

The issue's done-when list:

- Encoding, compression and hashing run without holding `FS.mu`.
- A test shows that a `GETATTR` completes while a commit is encoding.
- The wait and the peak memory are measured again at the sizes above.

It also asks for four things to be settled:

- when the commit gate may be released, and that the snapshot is still exactly
  the namespace at the seal (ADR 0012 Rule D; ADR 0023);
- that the change count is taken in the same hold as the copy, so that a change
  made during the encode stays dirty;
- the memory of the copy, beside the original;
- whether `docs/tla/CommitProtocol.tla` changes.

**The owner's decision.** Decision 2 of the v0.3 plan, which the owner accepted
on 2026-12-17 with "Accept all": fix #204 in the proof of concept, as v0.2.3, by
copying the namespace under the lock and encoding the copy after the lock is
released. Every detail below that the decision does not give is mine, and
*Assumptions* lists them.

**What the code has.** Read at `881b8ad`.

- `Sync` and `Close` reach `syncCommit` holding `FS.commitMu`. `syncCommit`
  takes the commit gate for writing in a closure around `settleAll` and `seal`,
  and releases it by `defer`. Then it calls `commitSealed`.
- `seal` holds `FS.mu` for writing, by `defer`, for its whole body. In that hold
  it:
  1. refuses while any file is unsettled (ADR 0012 §4);
  2. builds a `snapshot` whose `Inodes` field is `f.inodes` itself, the live map
     of `*inode`;
  3. calls `encodeSnapshot` on it;
  4. draws the nonce, hashes the body and builds the key (ADR 0038 §1);
  5. marshals the root pointer;
  6. copies `rootETag` and `changes` into the `sealedCommit`.
- `initEmpty` calls `seal` and then `commitSealed`, holding nothing, before the
  `FS` is shared.
- `encodeSnapshot`, `encodeSnapshotWithin`, `gzipSnapshot` and
  `gzipSnapshotSplit` are pure functions of the `*snapshot` they get
  (ADR 0051 §3).
- An `inode` has two fields that share memory when the struct is copied by
  value: `Entries`, a map, and `Chunks`, a slice of `chunkRef`. Its other
  fields are numbers and strings. It holds no lock.
- `FS.commitGate`'s doc comment says that `Sync` holds the gate "across its
  settle pass and the encode".
- `docs/tla/CommitProtocol.tla` R15 folds "the hold of FS.mu in which seal
  encodes the namespace and copies rootETag and changes" into `PutSnapshot`.
  J23 says that "the seal is the encode before the snapshot Put".
  `docs/tla/trace.tsv`'s `PutSnapshot` row for `FS.seal` gives its locks as
  "FS.mu (write), which it takes for the encode and the key's digest and
  releases before any store call; commitMu and commitGate (write), held by Sync
  or Close around it; none of those from initEmpty".

**What this constrains.** `seal`, `syncCommit`, `initEmpty` and `sealedCommit`
in `internal/blobfs/commit.go`; one new function and one new helper there; one
new field and the `commitGate` doc comment in `internal/blobfs/fs.go`; the
comments R15 and J23 in `docs/tla/CommitProtocol.tla`, its `Checked against`
line, and `docs/tla/trace.tsv`; and E3 in `docs/adr/exemptions.md`. Nothing on
the wire, no flag, no bucket format, no `store.Store` method and no `vfs.FS`
method changes.

## Decision

### 1. The rule

A commit's seal **copies** the namespace in its hold of `FS.mu`. The commit then
**encodes, hashes and names the copy** after that hold is released.

The seal's hold does only this:

- the unsettled-file refusal of ADR 0012 §4;
- the copy of the inode table (§3);
- reading `epoch`, `nextIno`, `chunkSize`, `fsid`, `writerID`, `rootETag` and
  `changes`;
- taking the snapshot's `CreatedNS` and the root pointer's `WrittenNS`.

There is no encode, no gzip and no hash in the hold. The commit gate is released
at the end of the seal, as ADR 0023 §2 step 5 already says. So the encode runs
outside the gate too.

**Why that fixes #204.** A call now waits for a copy of the inode table, not for
an encode of it. The session measured that copy at about 0.08 s for 1M files,
where the encode took about 1.5 s. The wait still grows with the number of
files. From that plain copy I expected it to grow about fifteen times more
slowly. §10's measurement found about five times more slowly, so the real copy
costs more than a plain one. The likely reason is that it clones every map
and slice, but no one measured that on its own.

### 2. The pipeline

ADR 0023 §2 step 5 becomes two steps. Every other step is unchanged.

5. **The seal**, `f.seal()`, in its own hold of `FS.mu` for writing: the
   refusal, the copy and the values of §1. Then release the gate, whether the
   seal succeeded or not.
6. **The encode**, `f.encodeSealed(s)`, holding `FS.commitMu` alone: encode the
   copy, draw the nonce, hash the body, build the key, and marshal the root
   pointer. An error returns, having written nothing, and leaves `FS.dirty` as
   it was.
7. **The flight**, `f.commitSealed(ctx, s)`, as ADR 0023 §2 pins it.

`initEmpty` calls `seal`, `encodeSealed` and `commitSealed`, in that order,
holding nothing. `Close` reaches the encode through `syncCommit`, as it reaches
the seal.

**The functions**, pinned in `internal/blobfs/commit.go`:

```go
// sealedCommit is one commit attempt as the seal fixed it. The seal sets
// epoch, snap, rp, rootETag and changes in its hold of FS.mu. encodeSealed
// sets key, body and rpBody after that hold, and then sets snap to nil
// (ADR 0023 §2, §3; ADR 0060 §2).
type sealedCommit struct {
	epoch    uint64      // FS.epoch + 1 at the seal
	snap     *snapshot   // the seal's copy of the namespace; nil once encoded
	rp       rootPointer // the root pointer as the seal fixed it, every field but Snapshot
	key      string      // the snapshot key, with its nonce and digest
	body     []byte      // the encoded snapshot
	rpBody   []byte      // the encoded root pointer naming key
	rootETag string      // FS.rootETag at the seal: the swap's condition
	changes  uint64      // FS.changes at the seal: the guard's reference
}

// seal takes mu for writing and fixes one commit attempt: it refuses while any
// file is unsettled (ADR 0012 §4), copies the namespace, and copies epoch,
// rootETag and changes out of the hold. It encodes nothing and makes no store
// call. Caller must hold commitMu and the commit gate for writing, or run
// before the FS is shared, and must not hold mu.
func (f *FS) seal() (*sealedCommit, error)

// encodeSealed encodes s.snap, draws the nonce, takes the digest, builds
// s.key, marshals the root pointer into s.rpBody, and sets s.snap to nil. It
// takes no lock and reads no field that mu guards. Caller must hold commitMu,
// or run before the FS is shared, and must hold neither mu nor the gate.
func (f *FS) encodeSealed(s *sealedCommit) error

// cloneInodes returns a copy of m that shares no memory a change to the
// namespace can write: a new map, a new inode for each entry, and new Entries
// and Chunks (ADR 0060 §3). Caller must hold mu.
func cloneInodes(m map[uint64]*inode) map[uint64]*inode
```

And one field of `FS`, in `internal/blobfs/fs.go`:

```go
// encodeSnap encodes a sealed snapshot. Nil means encodeSnapshot. Only a test
// sets it, after New returns and before the FS is shared (ADR 0060 §6).
encodeSnap func(*snapshot) ([]byte, error)
```

**What stays as it is:**

- The error for a failed encode keeps its text, `encode snapshot: %w`.
- The key's form, the nonce's length, and the digest's place in the key are as
  ADR 0038 §1 pins them.
- `commitSealed` and `applyLocked` do not change. They read `s.key`, `s.body`,
  `s.rpBody`, `s.epoch`, `s.rootETag` and `s.changes` as before.
- `encodeSnapshot` and its helpers do not change.

### 3. The copy

`cloneInodes` returns a new map. For every key it holds a new `inode` equal to
the original: every field is copied by value, `Entries` by `maps.Clone` and
`Chunks` by `slices.Clone`. The seal builds the snapshot with that map as
`Inodes`.

**Why that is enough.** A change writes the namespace in place: a field of an
`*inode`, an `Entries` map, an element of a `Chunks` slice, or the `f.inodes`
map itself. The copy shares none of these, and strings cannot be changed. So no
change can reach the copy, and the encode can read it with no lock.

**Why `Chunks` needs its own copy.** A flush writes the elements of `Chunks` in
place. `flushOpen` sets `n.Chunks[idx]` when it has stored a chunk, holding
`FS.mu` and not `FS.commitMu`. These calls flush a file during an encode, before
they wait on `FS.commitMu`:

- an NFS `COMMIT`, through `vfs.FS.Commit`;
- a `FILE_SYNC` or `DATA_SYNC` write;
- the first pass of a later `Sync`, which runs before it takes `FS.commitMu`.

A copy of the inode that shared its `Chunks` slice would let that flush change
what the encode reads.

**Why the bytes stay the same.** The copy holds the values the live namespace
held at the seal, so `encodeSnapshot` writes the bytes it would have written
in the hold:

- `encoding/json` sorts map keys.
- `Entries` and `Chunks` are tagged `omitempty`, which treats a nil value and an
  empty one alike.

So the format, the digest rule of ADR 0038 and the bounds of ADR 0051 §3 do not
change, and no bucket is written differently.

### 4. Rule D, the gate and "nothing changed"

- **The snapshot is exactly the namespace at the seal.** The copy is taken in
  the seal's hold, under the gate, and the encode reads nothing else. So ADR
  0012's Rule D holds as before. The commit phase still ends at the seal (ADR
  0023 Assumption 4), and the gate is released there. A truncate made during the
  encode does not wait for it, is not in that commit, and is in the next one,
  whole.
- **The change count is copied in the same hold as the namespace.** A change
  made during the encode advances `FS.changes`. `applyLocked`'s guard then
  leaves `FS.dirty` set, and the next commit carries the change. ADR 0023 §3 is
  unchanged.
- **The lock order is unchanged.** The encode holds `FS.commitMu` alone and takes
  no lock. `encodeSnap` is called holding neither `FS.mu` nor the gate.
- **Commits are still serialised.** A second `Sync` waits on `FS.commitMu` for
  the encode, as it waits for the flight.

### 5. Memory

During the encode the process holds three things: the live namespace, the copy,
and the encode's buffers. The copy is about the size of the inode table. I
expect it to be at most the live heap in the table in *Context*: 0.35, 1.0 and
1.7 GB. That figure is derived, not measured.

`encodeSealed` sets `s.snap` to nil once the body is made, so the copy can be
collected before the snapshot's `Put` begins. The peak RSS was already several
times the live heap because of the encode's buffers. I expect it to grow by at
most the live heap, and §10's measurement checks that.

The copy is not made smaller here. #15 removes the whole-namespace encode.

### 6. The test seam

`FS.encodeSnap` lets a test hold a commit inside its encode, and see what the
seal handed over.

- `encodeSealed` calls `f.encodeSnap(s.snap)` when it is not nil, and
  `encodeSnapshot(s.snap)` otherwise.
- No code outside a test sets it. A test sets it after `New` returns and before
  it starts anything that can commit, so the write happens before every read.
- It is called once for each attempt that passed the seal, holding `FS.commitMu`
  or, from `initEmpty`, nothing. It is never called holding `FS.mu` or the gate.
- Its argument is the seal's copy, which nothing else writes from then on. A test
  may keep it and read it.

A test-settable field has a precedent in ADR 0058's write timeout.

### 7. The model and the trace

No action, variable, property or configuration of
`docs/tla/CommitProtocol.tla` changes.

The encode reads only the copy, and writes only the `sealedCommit`, which no
other goroutine reads until the flight. So it commutes with every change, by the
argument R15 already makes for the time between the seal and the `Put`. It
folds into `PutSnapshot`, with the seal's hold.

After coder's commit, on this branch, the architect:

1. Rewrites R15 to say that the seal's hold copies the namespace and copies
   `rootETag` and `changes`, and that the encode between that hold and the `Put`
   folds into `PutSnapshot` with it.
2. Rewrites J23's "the seal is the encode before the snapshot Put" to "the seal
   is the copy, and the encode follows it before the snapshot Put".
3. Changes the lock column of `trace.tsv`'s `PutSnapshot` row for `FS.seal`. The
   hold is taken for the copy, not the encode and the digest.
4. Adds a `PutSnapshot` row for `FS.encodeSealed`, whose locks are "commitMu,
   held by Sync or Close; none from initEmpty".
5. Sets the `Checked against` line to coder's commit, adds a module `Revised`
   line saying that only comments changed, and updates `docs/tla/README.md`
   where it names the commit for rows.

That is ADR 0013 §8's refactor rule. ADR 0013 §10's gate then applies:
`bash scripts/tla.sh full` must pass, ending `tla.sh: N of N passed`. Its
outcome cannot differ, since nothing TLC reads changes.

### 8. The state and policy rules

- **The state rule.** No state is added. The copy is a value, and `encodeSealed`
  is one more step of `Sync`'s phases, whose order `FS.commitMu`, the gate and
  `FS.mu` fix. E3 already exempts those phases. This ADR restates E3 with its
  reason unchanged, ADR 0014 §1's: a straight-line sequence that the locks
  order and that TLA+ and tests pin. E3's row gains `(*FS).encodeSealed` and
  this ADR.
- **The policy rule** does not reach this. The encode decides nothing about a
  caller.
- **The seam** is not a flag, and needs no exemption.

No new exemption is needed.

### 9. Tests

Each test is written from this ADR. The test file is
`internal/blobfs/commit_copy_test.go`, and its helpers start with `cc204`.

- **C1. A read waits for no encode.** A commit is held inside its encode
  through `FS.encodeSnap`. `GetAttr`, `Lookup` and `ReadDir` each return while it
  is held.
- **C2. A change made during the encode stays dirty.** While the encode is held:
  - `Create` makes a new file;
  - `SetAttr` changes the mode of an existing file;
  - `Write` extends an existing file;
  - `Rename` moves a file between two directories;
  - `Remove` removes a file.

  Each returns while the encode is held. After the release, `Sync` returns nil.
  A fresh mount of the bucket shows none of those changes. A second `Sync`
  commits them, and a fresh mount then shows every one.
- **C3. The copy shares nothing.** The test keeps the snapshot that
  `FS.encodeSnap` received, and its JSON from the moment the hook was entered.
  While the hook encodes the same snapshot with `encodeSnapshot`, in its own
  goroutine, the test changes the namespace:
  - It makes C2's changes. Each returns while the encode is held.
  - It makes an `Unstable` `Write` of 100 new bytes at offset 0 of a file whose
    chunk is stored. The `Write` returns while the encode is held.
  - It starts `Commit` on that file in a goroutine. The flush in that `Commit`
    stores the chunk and writes the file's `Chunks` element in place (§3). The
    `Commit` then waits on `FS.commitMu` for the held commit, so the test does
    not require it to return while the encode is held.
  - It waits, under the fail-safe, until `FS.changes` advances past its value
    just before the `Commit`. That shows that the flush's change is made (ADR
    0023 §3). The test reads `FS.changes` under `FS.mu`, which the hook never
    takes.

  After the release, the `Commit` returns nil, and the snapshot's JSON is byte
  for byte what it was. The test runs under `-race`, which reports a copy that
  shares a map or a slice.
- **C4. A size change waits for no encode.** While the encode is held, a
  `SetAttr` that changes a file's size returns. A fresh mount after the release
  shows the old size. A fresh mount after a second `Sync` shows the new size.
- **C5. A failed encode writes nothing.** `FS.encodeSnap` returns an error.
  `Sync` returns an error whose text contains `encode snapshot` and that wraps
  the hook's error. The store saw no `Put` of a snapshot and no write of the root
  pointer during that `Sync`. With the hook removed, the next `Sync` commits, and
  a fresh mount shows every change made before it.
- **C6. The stored bytes are the encoded bytes.** The hook wraps
  `encodeSnapshot` and keeps what it returns. The snapshot object that the root
  pointer then names holds those bytes, and its key ends in their SHA-256 (ADR
  0038 §1).
- **C7. The final commit encodes outside the lock too.** `Close` is held inside
  its encode, and `GetAttr` returns while it is held.

### 10. The measurement before merge

The session runs the harness it used for #204 on 2026-12-12, at 1M and 3M files,
twice: at `881b8ad`, and at the branch's head. Each run records:

- the longest `GETATTR` wait during a commit;
- the peak RSS, taken with `/usr/bin/time -l`;
- the live heap after a forced GC;
- the commit's total time.

**What I expect.** The longest wait is near the copy's time: at most about
0.2 s at 1M files and 0.6 s at 3M. The peak RSS grows by at most the live heap.

**What sends it back.** A wait more than a quarter of the earlier one, or a peak
that grows by more than 1.5 times the live heap. Either goes back to the
architect before merge. The figures are recorded in a `Revised` line of this ADR.

**What the session measured on 2026-12-17.** The harness of 2026-12-12 was gone,
so the session built it again to this description:

- `blobfs` called directly, on a local bucket;
- files of one small chunk each, 1,000 to a directory, written unstable and then
  committed with `Sync`;
- then one change, and a `Sync` while a goroutine called `GetAttr` on the root
  in a loop;
- three rounds in each run, and each run alone on the machine, an M5 Pro with
  48 GiB, with the Go toolchain that `go.mod` names.

*Before* is `881b8ad`. *After* is `5ec6b73`, with both of coder's rounds.

| Files | Longest `GETATTR` wait, before | After | Commit time, before | After | Peak RSS, before → after | Live heap after a forced GC |
|---|---|---|---|---|---|---|
| 1,000,000 | 1.13–1.24 s | 0.18–0.26 s | 1.19–1.29 s | 1.58–1.69 s | 7.36 → 7.30 GB | 0.77 GB |
| 3,000,000 | 4.14–4.50 s | 0.80–0.84 s | 4.33–4.72 s | 5.65–5.89 s | 15.22 → 15.41 GB | 2.26 GB |

The peak RSS is from `/usr/bin/time -l`. Its peak memory footprint went from
7.01 to 7.29 GB at 1M files, and from 20.60 to 21.74 GB at 3M files.

Against the bounds above:

- At 1M files the wait meets the expectation of about 0.2 s.
- At 3M files the wait is above the expected 0.6 s. It is under the bound that
  sends the fix back, a quarter of the earlier wait, which is 1.03–1.13 s.
- The peak RSS grew by at most 0.19 GB, and the peak footprint by at most
  1.14 GB. Both are under the live heap, as §5 expected.
- A commit took 20% to 40% longer. During a commit, the `GetAttr` loop
  completed 10 to 20 times more calls.

The harness was built again, so these figures compare with each other and not
with the table in *Context*. Its live heap at 1M files, for example, is about
twice the 0.35 GB in *Context*.

### 11. Scope, and `CHANGES`

**Not breaking.** No bucket format, flag, wire format or command output changes,
and a commit writes the same bytes for the same namespace (§3). No deployment
needs to act.

The `CHANGES` line is pinned. The architect adds it under *Unreleased* after
coder's commit:

> strata copies the namespace under its lock at a commit and encodes the copy after it releases the lock, where before every call, reads included, waited while the whole namespace was encoded: at a million files the longest wait goes from more than a second to about a quarter of a second; a commit takes up to 40% longer and holds a second copy of the inode table in memory while it encodes.

## Assumptions

Each is my judgement. The owner's decision is only the direction in *Context*.

1. **Status Accepted on creation**, as ADR 0057's was, because the owner accepted
   the direction. The details, the values and the tests are mine.
2. **Encode in a step of its own, after the gate is released** (§2), not inside
   `seal` after its unlock. Inside `seal` the encode would still run under the
   gate, and every size change would wait for it.
3. **A deep copy of each inode** (§3). Copy-on-write would avoid the copy, but
   it changes every site that writes the namespace, in code #15 replaces.
4. **`maps.Clone` and `slices.Clone`** from the standard library. `go.mod` names
   Go 1.24, and both exist there. Nothing in the bytes depends on whether a clone
   of an empty value is nil, because of `omitempty` (§3).
5. **The seam is a field of `FS`**, nil outside tests (§6). A blocking store
   cannot hold a commit before its first store call, and a test based on timing
   would be flaky.
6. **The timestamps stay in the hold** (§1). `CreatedNS` and `WrittenNS` keep the
   meaning they had: the time of the seal.
7. **The nonce is drawn after the hold** (§2). It is random, so when it is drawn
   changes nothing.
8. **The memory figures** (§5) assume that the copy is about the size of the
   live heap. No one measured that.
9. **The measurement's bounds** (§10) are mine. The issue asks only that the
   figures be measured again.
10. **The session's 0.08 s figure** was a plain copy of every inode. Whether
    that copy also cloned the maps and slices is not recorded. §10 settles how
    long the hold really is.
11. **The README does not change in this PR.** Its *Honest limitations* entry,
    that a tree of millions of files makes commits expensive, stays true. The
    v0.2.3 release documents can say more.
12. **The `docs/tla` edits wait for coder's commit** (§7), so that the trace
    names code that exists and the `Checked against` line names that commit.

## Alternatives considered

- **Encode under `FS.mu` held for reading.** Reads would continue. But every
  change would still wait for the whole encode. And `sync.RWMutex` stops new
  readers once a writer waits, so the first change to arrive would stop the
  reads again.
- **Encode in parallel inside the hold.** It shortens the wait by the number of
  cores, but it does not remove it, and it competes with every other call for
  CPU.
- **Keep each inode's encoded JSON, and encode again only what changed.** This
  needs a mark on every site that writes an inode, and memory for a second form
  of the namespace. That is a large change in code #15 replaces.
- **A copy-on-write inode table.** Assumption 3.
- **Do nothing until #15.** The owner chose the fix (decision 2), because
  existing buckets stay on format 2 until users copy them to the new format.

## Consequences

- A commit makes every call wait for a copy of the inode table, not for its
  encode. At 1M files the longest wait was 0.18–0.26 s, where it was
  1.13–1.24 s in the same harness. At 3M files it was 0.80–0.84 s, where it was
  4.14–4.50 s (§10).
- A commit takes 20% to 40% longer from start to end (§10). The copy is a new
  step, and it is probably most of that time, but no one measured it on its
  own. A `Sync` queued behind a commit waits that much longer.
- A size change waits for the settle pass and the copy, not for the encode.
- While a commit encodes, the process holds a second copy of the inode table.
- The bytes a commit writes do not change, and no bucket needs any action.
- `sealedCommit` carries the copy until it is encoded.

## What this does not decide

- **The wait that remains.** It still grows with the number of files: 0.80–0.84 s
  at 3M (§10). At the same rate it would be about 1.4 s at 5M, but no one
  measured that. Removing it needs a namespace that is not written whole, which
  is #15.
- **The upload of the whole namespace at every commit**, and the memory of the
  namespace itself. Both are #15's.
- **A bound on the copy's memory.** None is added. A filesystem large enough
  for the copy to matter is also large enough for the namespace itself to
  matter.

## Sources

- Go, package `maps`, `Clone`: <https://pkg.go.dev/maps#Clone>. "Clone returns a
  copy of m. This is a shallow clone: the new keys and values are set using
  ordinary assignment." It says nothing about a nil map, so nothing here relies
  on what a nil map becomes.
- Go, package `slices`, `Clone`: <https://pkg.go.dev/slices#Clone>. "The
  elements are copied using assignment, so this is a shallow clone." and "The
  result preserves the nilness of s."
- Go, package `encoding/json`, `Marshal`:
  <https://pkg.go.dev/encoding/json#Marshal>. "The map keys are sorted and used
  as JSON object keys". `omitempty` omits "any array, slice, map, or string of
  length zero". So a nil `Entries` or `Chunks` and an empty one encode alike.
- In this repository: #204's text and measurements, as the session gave them;
  the code at `881b8ad`; ADRs 0012, 0013, 0014, 0018, 0023, 0038, 0051 and 0058;
  `docs/tla/CommitProtocol.tla` R15 and J23; `docs/tla/trace.tsv`.
