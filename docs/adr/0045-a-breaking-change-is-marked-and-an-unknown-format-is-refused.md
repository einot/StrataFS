# 0045. A breaking change is marked, and an unknown bucket format is refused

**Status:** Accepted
**Date:** 2026-12-12
**Revised:** 2026-12-13 — cross-references only, for ADR 0046 §5, which adds the
output lines and exit statuses of the admin commands to §1's first promise. That
holds from the release that first has a command. ADR 0046 is Accepted. §1 gains a
sentence pointing there. The promise about the bucket format and the
flags did not change.
**Revised:** 2026-12-24 — for ADR 0073 §7. The rule that every change of the format gets a new
version number gains one exception, in §1 and §2: a new word on the `compression` line of format 3's
configuration object. The refusal did not change. Every release that reads format 3 refuses a word
that it does not know, and writes nothing.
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
  version number, with the one exception of §2. A release that does not know a
  bucket's format refuses to mount the bucket, and writes nothing to it. The same
  holds for a release that does not know the bucket's compression.

Nothing else is promised. In particular, there is no promise that a later
release reads format 2, or that a flag keeps its name, its meaning or its
default.

README.md, *Compatibility*, gives the user the same promise. ADR 0069 adds the
exception there, when it writes the README's text for v0.3. No release before
v0.3 reads format 3, so the README is right until then.

ADR 0046 §5 extends the first promise to the output lines and exit statuses of
the admin commands, from the release that first has one.

### 2. What it asks of the code

- **Any change to what a bucket holds is a change of format**, an optional field
  included. An older release would mount a format-2 bucket with a new field,
  ignore the field, and drop it at its next commit, with no error. A new version
  number makes it refuse instead.
  - **One exception, in format 3.** A new word on the `compression` line of the configuration object
    keeps the version number (ADR 0073 §7). Each release that reads format 3 reads that line first,
    and refuses a word that it does not know. It writes nothing. So the danger above does not exist
    there.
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

- The project can change the format and the flags in any release.
- A user must read `CHANGES` before each upgrade, and needs another copy of the
  files outside strata. A later release may not mount the bucket.
- A new field needs a new format version.

## What this does not decide

- Whether the redesign mounts or converts a format-2 bucket
  (`docs/DESIGN.md` section 14).
- How version numbers are chosen.

## Sources

None outside this repository: ADR 0035, 0038 and 0039, `docs/DESIGN.md`, and
the code named in *Context*.
