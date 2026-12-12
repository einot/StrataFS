# 0045. Bucket format 2 and the flags are kept until the redesign

**Status:** Proposed
**Date:** 2026-12-12
**Issue:** none; it is part of preparing v0.1.0

## Context

**The owner's decisions**, as the session gave them:

1. Breaking changes are allowed until the first release, v0.1.0 (ADR 0035,
   *Context*, decision 4).
2. After it, the on-disk format and the flags get a compatibility promise
   (ADR 0038, *Context*, decision 3). The owner decided that they get one, not
   its wording. The owner is to confirm the wording before the tag, so this ADR
   is Proposed.

**What limits the promise.**

- `docs/DESIGN.md` plans a new bucket format. It replaces `internal/blobfs`,
  the `root` object and the snapshots (sections 3, 4 and 14). It has no plan to
  open or convert a bucket in the present format.
- The redesign also changes what some flags are about. `-commit-interval` says
  how often to commit the namespace and `-snapshot-retention` how many
  namespace snapshots to keep, and the redesign stores no such snapshots.

**What the code does now**, read at `1c69a83`, in
`internal/blobfs/commit.go`:

- `loadOrInit` reads a root pointer of format version 1 or 2, and refuses any
  other version before it writes anything. The error names the version.
- If there is no root pointer but the bucket holds any object, it refuses and
  writes nothing (ADR 0039).
- `decodeSnapshot` ignores a JSON field that it does not know. The next commit
  encodes the whole namespace again from Go structs, so it drops that field.

## Decision

### 1. Until the redesign

These hold for every release before the one that brings the redesign:

- **Buckets.** The release reads format version 2, which v0.1.0 writes, and the
  format of every release between.
- **Flags.** Every flag of v0.1.0 keeps its name, its meaning and its default.
  There is one exception: a fix for a security problem or for data loss may
  change a default, or refuse a value that was accepted before.

### 2. In every release, the redesign's included

- **Format versions.** A change to the bucket format gets a new version number.
  A release that does not know a bucket's format refuses to mount the bucket,
  and writes nothing to it.
- **Notice.** `CHANGES` marks a change to the format, and a change to a flag
  that can break a command line, with `BREAKING:`.

### 3. The redesign

It may be unable to mount a bucket from an earlier release. If so, its release
text says how to move the files.

### 4. What §2 asks of the code

- **Format 2 is frozen.** Nothing is added to it, not even an optional field.
  An older release would mount the bucket, ignore the field, and drop it at its
  next commit, with no error. A new version number makes it refuse instead.
- **No format-1 or format-2 root pointer stays behind.** If the redesign
  converts a bucket, the object `root` must not still hold a root pointer of
  version 1 or 2 afterwards. An older release that found one would mount the
  old namespace and write to it. With another version there, or with no `root`
  in a bucket that holds other objects, v0.1.0 refuses, as *Context* says.

### 5. What is not promised

- **Going back.** A newer release may upgrade a bucket when it first writes to
  it, as ADR 0038 §4 does for format 1. Older releases then refuse the bucket.
- **Format 1.** No release wrote it. v0.1.0 reads it, and a later release may
  stop.
- **Anything else.** That includes log text, error text, the output of
  `-check`, the environment variables, the scripts, the Go packages, and NFS
  file handles that a client holds across an upgrade. ADR 0035 says what a
  change to the `-version` line needs.

### 6. Where the words are

The user reads the promise in README.md, *Compatibility*. It and §1 to §3 say
the same thing. A change that weakens either is the owner's decision.

### 7. The state and policy rules do not reach this

This ADR adds no state and no decision about a caller. It exempts nothing.

## Assumptions

Each is my judgement. Neither the owner nor an earlier ADR required it.

1. **The promise ends at the redesign, not at a version number.** Which version
   brings the redesign is not certain.
2. **The promise covers more than patch releases.** The owner allowed breaking
   changes only until v0.1.0, so a promise that the next minor release could
   drop would be too small.
3. **Defaults are part of the flag promise.** A changed default changes what an
   unchanged command line does.
4. **The exception for security and data loss.** Several changes before v0.1.0
   were of this kind, such as the refusal of a `-uid` that wrapped to root
   (ADR 0010). A promise without the exception would be broken by the first such
   fix.
5. **The exception covers flags only.** A fix may still refuse a damaged
   bucket, because the promise is about the format and not about damage.
6. **A refusal is promised for every release**, the redesign's included. It
   costs the redesign little, because ADR 0039's rule already refuses a bucket
   that holds anything else.
7. **The release text says how to move files if the redesign cannot mount the
   old bucket.** A way exists without new code: mount the old bucket with an
   old release and the new one with the new release, on two ports, and copy. I
   have not tried it.
8. **New flags may be added.** The promise is about the flags of v0.1.0. A flag
   that a later release adds gets no promise here.

## Alternatives considered

- **Promise only that patch releases change nothing.** Assumption 2.
- **Promise that the redesign mounts or converts format-2 buckets.** No design
  for it exists, so the promise could turn out false.
- **Promise only that breaking changes are marked.** It is honest, but it is
  notice and not compatibility, which is what the owner decided on.
- **Allow optional fields in format 2.** Older releases drop them in silence
  (§4).

## Consequences

- A user can upgrade from v0.1.0 to any release before the redesign with the
  same bucket and the same command line, but for §1's exception.
- Work before the redesign that needs a new field needs format version 3, and
  code that reads both versions.
- A flag that turns out badly named or has a bad default stays until the
  redesign.
- The redesign must settle what it does with a format-2 bucket before it is
  released. `docs/DESIGN.md` section 14 says so.

## What this does not decide

- Whether the redesign mounts or converts a format-2 bucket. Its own ADR
  decides that.
- What is promised after the redesign, beyond §2.
- How version numbers are chosen.

## Sources

None outside this repository: ADR 0035, 0038 and 0039, `docs/DESIGN.md`, and
the code named in *Context*.
