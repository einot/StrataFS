# 0048. A write stores again a chunk that a fetch found missing

**Status:** Accepted
**Date:** 2026-12-13
**Issue:** #216

## Context

A mount keeps one state for each chunk hash: `Unknown`, `Known` or `Suspect`
(ADR 0040 §1). `putChunk` makes no store call for a `Known` hash.

ADR 0040 §2 says that a `Get` that answers `store.ErrNotFound` fires no event,
because "a later write's `Head` misses it and uploads anyway". That is false for
a `Known` hash, which gets no `Head`.

So this can happen, read in the code at `b1ee48c`:

1. A mount stores a chunk, and something outside strata deletes the object.
2. A read of the chunk fails with `vfs.ErrIO`. The hash stays `Known`.
3. Someone writes the same bytes again, to restore the file. `putChunk` uploads
   nothing.
4. The commit succeeds. It names an object that does not exist.

The user sees a copy that succeeded and a file that cannot be read. The session
reproduced this at `15cbaa5`, which is v0.1.0, without the read in step 2.

## Decision

This ADR replaces one part of ADR 0040: the rule in its §2 that a `Get` that
answers `store.ErrNotFound` fires nothing. All else there stays.

### 1. One new event

| Event | Go | Fired when |
|---|---|---|
| `GetNotFound` | `chunkGetNotFound` | `loadChunk`'s `Get` of the chunk answered `store.ErrNotFound` |

It leads to `Suspect` from every state. `chunkStates` has fifteen edges, one for
every pair:

| From \ On | `Stored` | `Verified` | `HeadFound` | `VerifyFailed` | `GetNotFound` |
|---|---|---|---|---|---|
| `Unknown` | `Known` | `Known` | `Known` | `Suspect` | `Suspect` |
| `Known` | `Known` | `Known` | `Known` | `Suspect` | `Suspect` |
| `Suspect` | `Known` | `Suspect` | `Suspect` | `Suspect` | `Suspect` |

`Suspect` now means: a fetch of the chunk failed verification, or found no
object, on this mount, and no upload of it by this mount has succeeded since.

`putChunk` does not change. It uploads a `Suspect` hash with no `Head`, and only
its own successful upload leaves `Suspect`.

### 2. Why `Suspect` and not `Unknown`

From `Unknown`, the next write would make a `Head` first, and upload only if the
`Head` finds nothing. `Suspect` is better for four reasons:

- **A `Head` can be wrong in the harmful direction.** If the `Head` finds an
  object that the `Get` does not, the hash becomes `Known` again and the upload
  is skipped, which is this defect. That happens when a `Head` was answered
  before the deletion and fires after the `Get`, or when a store's two answers
  disagree.
- **It costs less when the object is gone.** The write makes one `Put`, not a
  `Head` and a `Put`.
- **It keeps two rules of ADR 0040 §1.** No edge enters `Unknown`, and only this
  mount's upload leaves `Suspect`. If `GetNotFound` led from `Suspect` to
  `Unknown`, a late answer could clear the mark of a chunk whose object is
  corrupt. The next `Head` would then find that object.
- **The repair is logged.** The `chunk repaired` record of ADR 0040 §9 is
  written when an upload leaves `Suspect`.

The price is one upload that was not needed, at most one chunk long, when the
answer was wrong or is out of date. No commit names a chunk before it is stored.
So on a store whose reads follow its writes, only a chunk that was really lost
gives this answer.

### 3. Where it fires

In `loadChunk`, when the `Get` fails with an error that is `store.ErrNotFound`,
before the log record:

- **With verification on or off.** `-verify-chunks=false` means that fetched
  bytes are not hashed. Here there are no bytes, and nothing to hash. So a mount
  with verification off can now hold a `Suspect` hash, where ADR 0040 §5 says
  that none can.
- **For every caller**: a read, a write that needs the rest of a stored chunk,
  and a flush that applies a pending trim.
- **On a read-only mount too.** The state is in memory. Such a mount refuses
  every write, so the state has no effect there, and the bucket is not written
  (ADR 0011).

Any other failed `Get` still fires nothing. It says nothing about the object.

The call still fails with `vfs.ErrIO`, and the `Error` record
`missing chunk referenced by namespace` keeps its text and its key `hash`. There
is no new record. Should the `Fire` fail, after a later change to the table, it
is logged as ADR 0040 §4 says, and the call still fails with `vfs.ErrIO`.

### 4. Races

`knownMu` is held as before: never across a store call or a log call.

- **The answer arrives after an upload has finished.** `GetNotFound` after
  `Stored` leaves `Suspect`, though the object is there. The next write of those
  bytes uploads them once more.
- **The answer arrives while a `Head` is in flight.** `HeadFound` from `Suspect`
  stays `Suspect`, and `putChunk` uploads (ADR 0040 §2 step 4).
- **The answer arrives after a write read `Known`.** That write skipped its
  upload, and its commit names the missing object. The failed read has reported
  the loss, and the next write of those bytes uploads them.
- **The object is deleted before strata handles the reply to its upload.** The
  store applies a `Put`, something outside strata deletes the object, and a
  read's `Get` finds nothing. If `GetNotFound` fires before that `Put`'s
  `Stored`, then `Stored` makes the hash `Known` and the bytes are cached. The
  object is gone, and the next write of those bytes uploads nothing. This needs a
  deletion within the time that one `Put` takes, so it is accepted. A restart
  clears it (§5).
- **Two flushes upload the hash at once.** Both store the same bytes (ADR 0040
  §6).
- **A store whose `Get` can miss an object just written.** This costs one extra
  upload each time that happens and the bytes are then written again.

### 5. What is still not repaired

**A mount that holds the hash `Known`, and has not seen the loss, does not repair
it.** Such a mount stored the chunk, verified a fetch of it, or found it with a
`Head`. A write of the bytes there still uploads nothing if:

- nothing has read the chunk since the deletion, as in the reproduction; or
- the chunk is in the mount's cache, so a read succeeds and makes no `Get`. The
  NFS client's cache can hide the loss in the same way.

That is accepted. strata never deletes a chunk, so only something outside strata
causes it. To find it, `putChunk` would need a `Head` for each `Known` hash. Each
chunk that is written again would then wait for one round trip. That is the cost
the `Known` state exists to save, and a `Head` would still not find damage.

**The procedure is to restart strata before files are restored.** A new mount
holds no state, so its `Head` misses the object and it uploads. This works for a
deleted chunk. It does not work for a damaged one, whose object the `Head` finds:
that needs a failed read on the same mount, as ADR 0040 §8 says. README.md gives
both.

**The write must not fetch the missing chunk**, after a restart as without one. A
write in place that covers only a part of the chunk fetches the rest, and fails
with `vfs.ErrIO`. ADR 0040 §8 lists the writes that work.

**A pending trim of a missing chunk** still makes every commit fail (ADR 0040
§8). This ADR does not change that, and #199 stays open. One way out that
ADR 0040 §8 lists, to copy the right contents into another file and `fsync` it,
did not work when the hash was `Known`. Now it does, because the failed flush
makes the hash `Suspect`.

### 6. The rules, the test surface and TLA+

- **The state rule** (ADR 0018 §1): the event is an edge of the table, fired
  through `fireChunk`. Nothing is exempt.
- **The policy rule** does not reach it. It is a step that the server takes on a
  store's answer (ADR 0018 §5).
- **The test surface** of ADR 0040 §10 gains `chunkGetNotFound`, the last
  constant of `chunkEvent`, whose `String` is `GetNotFound`.
- **No spec changes.** `putChunk` keeps its name, action and lock, so its row in
  `docs/tla/trace.tsv` stands. `loadChunk` has no row. The specs do not model an
  object that something else deletes.
- **Nothing in the bucket changes**, and no deployment has to act. So the
  `CHANGES` line is not `BREAKING:`.

## Assumptions

Each of these is my judgement.

1. `GetNotFound` leads to `Suspect` (§2). The session suggested `Unknown`, and
   left the choice to this ADR.
2. It is an event of its own and not a second cause of `VerifyFailed`, so that
   the failed fetch and the failed check stay two things in a log record.
3. It fires with verification off (§3).
4. The name `GetNotFound`. It names the call and the answer, as `HeadFound`
   does.
5. The log record for a missing chunk does not change, and `chunk repaired`
   serves for a missing chunk as for a damaged one.
6. The limit in §5 is documented and not fixed.
7. The race in §4 in which a late `Stored` clears the mark is accepted.

## Alternatives considered

- **From `Known` to `Unknown`.** §2.
- **A `Head` for a `Known` hash.** §5.
- **A `Known` that expires.** It makes the failure rarer and harder to explain,
  and needs a time that nobody can justify.
- **No fix, and the README alone.** A read that failed has shown that the object
  is gone. To skip the upload after that has no reason.

## Consequences

- A write of a chunk's bytes after a read found it missing stores it, or fails.
  The exception is a deletion during an upload of the same chunk (§4).
- A restored file can still be unreadable if strata did not know of the loss.
  The README says so.
- One more state change on a path that already failed. A read or a write that
  succeeds costs what it did.

## What this does not decide

- A trim of a chunk that cannot be fetched (#199).
- How to find lost or damaged chunks that nothing reads (ADR 0040, *What this
  does not decide*).

## Sources

None beyond ADR 0040's. Its first source, Amazon's description of S3's
consistency, is for AWS alone. §4 says what another store would cost.
