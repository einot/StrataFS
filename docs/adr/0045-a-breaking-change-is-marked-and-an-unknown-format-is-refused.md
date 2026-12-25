# 0045. A breaking change is marked, and an unknown bucket format is refused

**Status:** Accepted
**Date:** 2026-12-12
**Revised:** 2026-12-13 — cross-references only, for ADR 0046 §5, which adds the
output lines and exit statuses of the admin commands to §1's first promise. That
holds from the release that first has a command. ADR 0046 is Accepted. §1 gains a
sentence pointing there. The promise about the bucket format and the
flags did not change.
**Revised:** 2026-12-24 — for ADR 0067, on the owner's decision of that day,
which ADR 0067 quotes. From format 3 on, a filesystem has a level, and every
later release reads what an earlier one wrote. So the promise is stronger for
format 3. Corrected in place: two bullets of §1 and one sentence after them, the
first bullet of §2, and *Consequences*. What §1 says of format 2 and of the flags
did not change, and the owner's decision of 2026-12-12 stays as it was given.
**Issue:** none; it is part of preparing v0.1.0

## Context

Breaking changes were allowed until the first release, v0.1.0 (ADR 0035,
*Context*, decision 4). After it, the on-disk format and the flags get a
compatibility promise (ADR 0038, *Context*, decision 3). Its wording was open.

**The owner's decision**, of 2026-12-12, as the session gave it. Offered a
stronger wording and a weaker one, the owner chose the weaker, "Only promise
notice": "breaking changes may happen in any release, but are always marked in
CHANGES and unknown formats are refused."

**What the code does now**, read at `1c69a83`, in
`internal/blobfs/commit.go`:

- `loadOrInit` reads a root pointer of format version 1 or 2. It refuses any
  other version before it writes anything, and the error names the version.
- If there is no root pointer but the bucket holds any object, it refuses and
  writes nothing (ADR 0039).
- `decodeSnapshot` ignores a JSON field that it does not know. The next commit
  encodes the whole namespace again from Go structs, so it drops that field.

## Decision

### 1. The promise

Any release may make a breaking change. These hold for every release:

- **Breaking changes are marked.** `CHANGES` marks every breaking change to the
  bucket format or to a flag with `BREAKING:`.
- **Unknown formats are refused.** A change to the bucket format gets a new
  version number, or from format 3 on a new level (ADR 0067 §1). A release that
  does not know a bucket's format refuses it, and writes nothing to it. A release
  that does not know the level of a filesystem can at most read it, and says so.
- **From format 3 on, a later release supports what an earlier one wrote.** It
  reads every level from 1, also mixed in one filesystem. It writes at the level
  that the filesystem has. Only a command of the operator raises the level, and
  nothing lowers it (ADR 0067 §1).

Nothing else is promised. In particular, there is no promise that a later
release reads format 2, or that a flag keeps its name, its meaning or its
default. The owner's rule of 2026-12-24 is in ADR 0067.

README.md, *Compatibility*, gives the user the same promise.

ADR 0046 §5 extends the first promise to the output lines and exit statuses of
the admin commands, from the release that first has one.

### 2. What it asks of the code

- **In format 2, any change to what a bucket holds is a change of format**, an
  optional field included. An older release would mount a format-2 bucket with a
  new field, ignore the field, and drop it at its next commit, with no error. A
  new version number makes it refuse instead. **From format 3 on, a change can
  come with a new level** (ADR 0067 §1). An older release then only reads. A
  change that it would misread carries a new version, which it refuses. Any other
  change to what a bucket holds is still a change of format.
- **A converted bucket keeps no root pointer of version 1 or 2.** If a release
  converts a bucket to a format that does not use the object `root`, it must not
  leave the old root pointer there. An older release would mount the old
  namespace and write to it. With another version there, or with no `root` in a
  bucket that holds other objects, v0.1.0 refuses, as *Context* says.

### 3. The state and policy rules do not reach this

This ADR adds no state and no decision about a caller. It exempts nothing.

## Assumptions

Each is my judgement and not the owner's decision.

1. **What a breaking change is.** It is a change that can stop an existing
   bucket from mounting, or an existing command line from working as before. So
   a changed default counts.
2. **The refusal is about mounting.** `-check` writes and deletes its probe
   objects in any bucket, and reads no format (ADR 0038 §7).

## Alternatives considered

- **Keep format 2 and the flags until the redesign.** This was the architect's
  first proposal. Every release before the redesign would read format 2. Every
  flag would keep its name, meaning and default, except where a fix for
  security or data loss needed a change. If the redesign could not mount an old
  bucket, its release text would say how to move the files. The owner was
  offered it and did not choose it.
- **Allow optional fields in format 2.** Older releases drop them in silence
  (§2).

## Consequences

- The project can change the flags in any release, and the format too, as long as
  every later release still reads format 3.
- A user must read `CHANGES` before each upgrade, and needs another copy of the
  files outside strata. A later release may not mount a bucket of format 2. From
  format 3 on, every later release reads it (ADR 0067 §1).
- A new field needs a new format version, or from format 3 on a new level.

## What this does not decide

- Whether the redesign mounts or converts a format-2 bucket
  (`docs/DESIGN.md` section 14).
- How version numbers are chosen.

## Sources

None outside this repository: ADR 0035, 0038 and 0039, `docs/DESIGN.md`, and
the code named in *Context*.
