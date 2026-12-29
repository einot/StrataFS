# Architecture decision records

An ADR records one decision that was expensive to make and would be expensive
to re-derive: why the design is the way it is, what else was considered, and
what the decision costs. `docs/DESIGN.md` says what the system *is*; an ADR
says why it is that and not something else.

A decision earns an ADR when it constrains work that has not happened yet — a
wire format, an on-disk layout, an interface other code will be written
against. A decision that only affects one function does not.

## Convention

- One file per decision, named `NNNN-kebab-case-title.md`, four digits,
  zero-padded, allocated in order. Numbers are never reused and never
  renumbered, because they are cited from the spec and from commit messages.
- ADRs are append-only in spirit. A decision that turns out wrong is not
  edited away: a new ADR supersedes it, and the old one's status becomes
  `Superseded by NNNN`. The record of having been wrong is part of the value.
  This governs the *decision*, not every sentence in the file. A restatement of
  something normative — a number, a field width, a format — that the spec has
  since changed is the "bug in one of them" the rule below names, and is
  corrected in place, with a `**Revised:** YYYY-MM-DD` line in the header
  recording what moved, why, and what did not. Superseding is for a decision
  that turned out wrong, not for a fact that moved underneath one.
- A later ADR may replace one part of an earlier decision and leave the rest
  standing. It says which part it replaces. The earlier ADR keeps its status,
  and its text stays as the record. It gains a `Revised` line, cross-references
  only, that names the part and the ADR that replaced it, and may gain one
  sentence in each section the part touches, pointing to the later ADR.
- [`exemptions.md`](exemptions.md) is a register, not an ADR. It lists every
  exemption from ADR 0018's rules that an ADR has granted, in force or
  revoked. The PR that carries an ADR granting or revoking one adds or marks
  its row there, as it adds the ADR's own row to the index below, and revises
  no ADR for it.
- `Status` is one of `Proposed`, `Accepted`, `Rejected`, or
  `Superseded by NNNN`.
- The normative text lives in `docs/DESIGN.md`. An ADR may restate a format
  for readability, but where the two disagree the spec wins and the
  disagreement is a bug in one of them.
- Every assumption that was *not* handed to the author by an issue, the spec,
  or a prior ADR goes under **Assumptions**, including values picked without a
  requirement behind them. A reader must be able to tell which parts follow
  from a real constraint and which are the author's judgement, and push back on
  the judgement calls specifically.
- External sources are cited with a URL and with what was taken from them, so
  a reader can check the reading rather than trust it. Say plainly when the
  best available source was secondhand.

## Template

```markdown
# NNNN. Title in the imperative

**Status:** Proposed | Accepted | Rejected | Superseded by NNNN
**Date:** YYYY-MM-DD
**Revised:** YYYY-MM-DD — what moved, why, what did not (omit if never revised)
**Issue:** #N

## Context
What forced a decision now, and what is constrained by it.

## Decision
What was decided, stated so it can be implemented against.

## Assumptions
Everything chosen without an explicit requirement, one per bullet.

## Alternatives considered
Each one, with why it lost.

## Consequences
What gets better, what gets worse, what is now hard to change.

## What this does not decide
The adjacent questions deliberately left open, and what would settle them.

## Sources
URL, and what was taken from it.
```

## Index

ADRs older than 0049, except 0046, write a flag with one dash, as `-bucket`. A
long flag now takes two (ADR 0049). Their text stays as the record.

The numbers 0071 and 0072 are kept for reading ahead and for the local flash cache.
Both come with the release after v0.3, and so does the compression of ADR 0073.

| ADR | Title | Status |
|---|---|---|
| [0001](0001-file-trees-carry-chunk-spans.md) | File trees carry chunk spans | Accepted |
| [0002](0002-duplicate-request-cache.md) | Duplicate request cache for non-idempotent NFS procedures | Accepted |
| [0003](0003-write-backpressure.md) | Bounding buffered writes, and the blocking discipline that makes it safe | Accepted |
| [0004](0004-chunk-cache-owns-its-bytes.md) | The chunk cache owns its bytes and charges what it holds | Accepted |
| [0005](0005-read-takes-one-view-under-the-file-lock.md) | A read takes one view of a file, under the file's lock | Accepted |
| [0006](0006-a-pending-trim-is-part-of-the-file.md) | A pending trim is part of the file, and is never buffered | Accepted |
| [0007](0007-maximum-file-size.md) | A file is at most 2^20 chunks long, and no call takes it further | Accepted |
| [0008](0008-no-size-flag-wraps.md) | No size flag wraps | Accepted |
| [0009](0009-a-negative-commit-interval-is-refused.md) | A negative commit interval is refused before anything starts | Accepted |
| [0010](0010-a-new-filesystem-is-never-owned-by-root-by-accident.md) | A new filesystem is never owned by root by accident | Accepted |
| [0011](0011-a-read-only-fs-writes-nothing-to-its-bucket.md) | A read-only FS writes nothing to its bucket | Accepted |
| [0012](0012-a-commit-stores-a-truncate-whole-or-not-at-all.md) | A commit stores a truncate whole or not at all | Accepted |
| [0013](0013-data-integrity-protocols-are-specified-in-tla.md) | Data-integrity protocols are specified in TLA+ and checked by TLC | Accepted |
| [0014](0014-state-machines-are-tables-and-permission-checks-are-policies.md) | State machines are explicit tables, and permission checks are policies | Accepted |
| [0015](0015-every-mount-command-carries-nosuid.md) | Every mount command carries nosuid and nodev | Accepted |
| [0016](0016-a-failed-accept-is-retried-or-ends-in-the-final-commit.md) | A failed Accept is retried or ends in the final commit | Accepted |
| [0017](0017-removing-a-directory-removes-its-inode.md) | Removing a directory removes its inode | Accepted |
| [0018](0018-state-machines-and-policies-are-a-standing-rule.md) | State machines and policies are a standing rule | Accepted |
| [0019](0019-a-prune-pass-deletes-only-below-its-own-commit.md) | A prune pass deletes only below its own commit's snapshot | Accepted |
| [0020](0020-a-mount-loads-the-root-pointer-and-its-etag-in-one-read.md) | A mount loads the root pointer and its ETag in one read | Accepted |
| [0021](0021-the-unconditional-root-write-needs-the-operators-opt-in.md) | The unconditional root write needs the operator's opt-in | Accepted |
| [0022](0022-a-failed-root-swap-is-settled-by-one-read-of-the-root-pointer.md) | A failed root-pointer swap is settled by one read of the root pointer, never taken for a second writer | Accepted |
| [0023](0023-a-commit-seals-the-namespace-under-the-lock-and-uploads-outside-it.md) | A commit seals the namespace under the lock and runs its store calls outside it | Accepted |
| [0024](0024-every-namespace-change-is-marked-dirty-and-a-refused-setattr-makes-none.md) | Every change to the namespace is marked dirty in the hold that makes it, and a refused SETATTR makes none | Accepted |
| [0025](0025-a-files-owner-may-read-and-write-it-whatever-its-mode.md) | A regular file's owner may read, write and truncate it whatever its mode, execute permission is enough to read it, and ACCESS reports the mode alone | Accepted |
| [0026](0026-in-a-sticky-directory-only-an-owner-removes-or-renames-an-entry.md) | In a sticky directory only root, the directory's owner or an entry's owner may remove, rename or replace that entry | Accepted |
| [0027](0027-access-grants-only-what-the-operations-allow.md) | ACCESS grants a bit only where the operations it names are allowed, and asks the policy that decides them | Accepted |
| [0028](0028-a-group-asked-for-at-creation-is-applied-only-for-root-or-a-member.md) | A group asked for at creation is applied only for root or a member of it, and is otherwise left unapplied | Accepted |
| [0029](0029-only-a-regular-file-is-read-written-or-given-a-size.md) | Only a regular file is read, written or given a size: a symbolic link's handle is refused, and ACCESS still reports its mode | Accepted |
| [0030](0030-a-guarded-setattr-compares-its-guard-where-it-applies-the-change.md) | A guarded SETATTR compares its guard in the hold that applies the change, after every other check | Accepted |
| [0031](0031-only-the-owner-or-root-sets-a-time-the-client-chooses.md) | Only the owner or root sets a time the client chooses; write permission sets both times to the server's own | Accepted |
| [0032](0032-a-write-is-judged-in-the-hold-that-applies-it.md) | A write is judged in the hold that applies it: Write asks the policy again there, after every wait, and a refusal there changes nothing | Accepted |
| [0033](0033-a-clean-shutdown-answers-no-call-after-its-final-commit.md) | A clean shutdown answers no call after its final commit | Accepted |
| [0034](0034-ci-runs-the-merge-bar-on-linux-and-macos.md) | CI runs the merge bar on Linux and macOS, and the live S3 suites against a MinIO built from source | Accepted |
| [0035](0035-the-binary-names-the-build-that-made-it.md) | The binary names the build that made it, on `-version` and in its first log record | Accepted |
| [0036](0036-bucket-names-a-whole-bucket-and-read-only-creates-nothing.md) | `-bucket` names a whole bucket, and `-read-only` creates and writes nothing | Accepted |
| [0037](0037-an-s3-error-is-reported-by-its-named-fields-never-its-body.md) | An S3 error is reported by its named fields, never by its body | Accepted |
| [0038](0038-a-snapshots-key-names-its-digest-and-a-mount-verifies-what-it-loads.md) | A snapshot's key names its digest, and a mount verifies what it loads | Accepted |
| [0039](0039-a-filesystem-is-created-only-in-an-empty-bucket.md) | A filesystem is created only in an empty bucket | Accepted |
| [0040](0040-a-write-repairs-a-chunk-whose-fetch-failed-verification.md) | A write repairs a chunk whose fetch failed verification, and an upload replaces the cached copy | Accepted |
| [0041](0041-an-exclusive-create-stores-its-verifier-with-the-file.md) | An EXCLUSIVE create stores its verifier with the file, and a retransmission that presents it gets that file | Accepted |
| [0042](0042-a-namespace-change-is-answered-before-it-is-committed.md) | A namespace change is answered before it is committed, until the redesign commits before it replies | Accepted |
| [0043](0043-a-claim-to-be-root-is-squashed-unless-the-operator-allows-it.md) | A client's claim to be root is squashed to nobody unless the operator allows it with `-allow-root`, and peer credentials are not checked | Accepted |
| [0044](0044-a-credential-past-rfc-5531s-bounds-is-refused-and-mount-keeps-no-table.md) | A credential or verifier past RFC 5531's bounds is refused, and MOUNT keeps no table of clients | Accepted |
| [0045](0045-a-breaking-change-is-marked-and-an-unknown-format-is-refused.md) | A breaking change is marked, and an unknown bucket format is refused | Accepted |
| [0046](0046-admin-commands-read-the-bucket-and-never-write-it.md) | Admin commands read the bucket and never write it | Superseded by 0070 |
| [0047](0047-a-name-that-is-not-valid-utf-8-is-refused.md) | A name or link target that is not valid UTF-8 is refused | Accepted |
| [0048](0048-a-write-stores-again-a-chunk-that-a-fetch-found-missing.md) | A write stores again a chunk that a fetch found missing | Accepted |
| [0049](0049-a-long-flag-takes-two-dashes-and-a-one-letter-flag-takes-one.md) | A long flag takes two dashes, and a one-letter flag takes one | Accepted |
| [0050](0050-a-get-whose-body-breaks-off-is-tried-again.md) | A GET whose body breaks off is tried again | Accepted |
| [0051](0051-what-a-bucket-says-is-checked-before-it-is-used.md) | What a bucket says is checked before it is used | Accepted |
| [0052](0052-a-symbolic-links-target-is-at-most-4096-bytes.md) | A symbolic link's target is at most 4096 bytes | Accepted |
| [0053](0053-the-s3-client-follows-no-redirect-and-quotes-no-url.md) | The S3 client follows no redirect, and its errors quote no URL | Accepted |
| [0054](0054-an-s3-request-fails-after-30-s-without-progress.md) | An S3 request fails after 30 s without progress, not after 30 s in all | Accepted |
| [0055](0055-each-log-message-is-limited-to-a-burst-of-10-then-one-every-5-s.md) | Each log message is limited to a burst of 10, then one every 5 s | Accepted |
| [0056](0056-at-most-64-connections-and-an-idle-one-is-closed-after-6-minutes.md) | At most 64 connections, and an idle one is closed after 6 minutes | Accepted |
| [0057](0057-an-rpc-record-is-at-most-1-mib-and-4-kib-and-its-memory-grows-as-it-arrives.md) | An RPC record is at most 1 MiB and 4 KiB, and its memory grows as it arrives | Accepted |
| [0058](0058-a-reply-not-written-within-30-s-closes-its-connection.md) | A reply not written within 30 s closes its connection | Accepted |
| [0059](0059-a-line-from-gos-standard-logger-becomes-a-warning-that-shows-none-of-its-text.md) | A line from Go's standard logger becomes a warning that shows none of its text | Accepted |
| [0060](0060-a-commit-copies-the-namespace-under-the-lock-and-encodes-the-copy-outside-it.md) | A commit copies the namespace under the lock and encodes the copy outside it | Accepted |
| [0061](0061-the-foundations-of-v0-3-phases-1-to-4-on-format-3-no-block-deleted-and-migration-by-copy.md) | The foundations of v0.3: phases 1 to 4 on bucket format 3, no block deleted, and migration by copy | Accepted |
| [0062](0062-client-side-encryption-derives-every-key-from-one-key-file-and-a-configuration-object-says-how-to-open-the-bucket.md) | Client-side encryption derives every key from one key file, and a configuration object says how to open the bucket | Accepted |
| [0063](0063-the-block-layer-checks-every-fetch-bounds-what-it-holds-and-decides-every-upload.md) | The block layer checks every fetch, bounds what it holds, and decides every upload | Accepted |
| [0064](0064-a-file-tree-is-a-doubling-grid-so-equal-bytes-give-an-equal-tree.md) | A file tree is a doubling grid, so equal bytes give an equal tree | Accepted |
| [0065](0065-a-handle-is-a-number-and-a-random-generation-and-a-new-inode-goes-near-its-directory.md) | A handle is a number and a random generation, and a new inode goes near its directory | Accepted |
| [0066](0066-a-directory-is-sorted-by-a-keyed-hash-and-cut-by-halving-so-equal-entries-give-an-equal-tree.md) | A directory is sorted by a keyed hash and cut by halving, so equal entries give an equal tree | Accepted |
| [0067](0067-a-filesystem-has-a-level-that-only-rises-and-strata-create-writes-fsinfo-last.md) | A filesystem has a level that only rises, and `strata create` writes `fsinfo` last | Accepted |
| [0068](0068-a-call-that-must-be-durable-waits-for-a-consistency-point-that-it-shares.md) | A call that must be durable waits for a consistency point that it shares | Accepted |
| [0069](0069-the-new-backend-answers-each-call-from-one-view-and-a-read-waits-while-the-store-is-away.md) | The new backend answers each call from one view, and a read waits while the store is away | Accepted |
| [0070](0070-strata-only-mounts-and-strata-admin-describes-and-checks-a-filesystem.md) | `strata` only mounts, and `strata admin` describes and checks a filesystem | Accepted |
| [0073](0073-a-block-is-compressed-before-it-is-encrypted-and-each-body-says-how-it-is-stored.md) | A block is compressed before it is encrypted, and each body says how it is stored | Accepted |
| [0074](0074-a-write-cache-on-a-local-disk-is-reserved-in-fsinfo-and-only-its-holder-writes.md) | A write cache on a local disk is reserved in `fsinfo`, and only its holder writes | Accepted |
| [0075](0075-a-suite-outside-the-release-tests-strata-only-through-its-mount-point.md) | A suite outside the release tests strata only through its mount point | Accepted |
| [0076](0076-a-flag-for-the-store-needs-an-s3-bucket-and-an-endpoint-names-only-a-server.md) | A flag for the store needs an S3 bucket, and an endpoint names only a server | Accepted |
| [0077](0077-a-create-that-opens-an-existing-file-is-judged-as-that-open.md) | A create that opens an existing file is judged as that open | Accepted |
