# 0052. A symbolic link's target is at most 4096 bytes

**Status:** Accepted
**Date:** 2026-12-16
**Revised:** 2026-12-17 — cross-reference only: ADR 0057 decides #231. A record
is now at most 1 MiB and 4 KiB, and its buffer grows only as its bytes arrive.
The bullet on the memory of one connection under *What this does not decide*
gains a sentence saying so. The 8 MiB that *Context*, §7, *Assumptions* and
*Alternatives considered* give as a bound on a record stays true, and is not
rewritten. No decision moved.
**Issue:** #172

## Context

**The defect.** #172: "SYMLINK accepts a target of any length an RPC record
carries". Every statement about the code here was checked by reading it at
`8e115f3`.

- `(*FS).Symlink` in `internal/blobfs/fs.go` refuses a target that is empty or
  not valid UTF-8 (ADR 0047). It refuses nothing for its length.
- The `symlink` handler in `internal/nfs/nfs3.go` decodes the target with
  `xdr.Reader.String` and passes it on. A record can be up to `maxRecord`, 8 MiB
  (`internal/sunrpc/rpc.go`).
- `createEntry` stores the target in the inode and sets the inode's size to its
  length. Every later snapshot holds it.
- So any caller who may add an entry to a directory can add megabytes to every
  snapshot with one link, and to the memory of the mount.

**What the protocol says.** RFC 1813 types the target as `nfspath3`, which is
`string<>`, with no bound. §3.3.10 lists `NFS3ERR_NAMETOOLONG` among SYMLINK's
errors. PATHCONF has `name_max`, the longest component of a name, and no field
for a path. strata answers `name_max` 255.

**What Linux does.** The Linux client refuses to send a SYMLINK whose target is
longer than `NFS3_MAXPATHLEN`, which is `PATH_MAX`, 4096. `PATH_MAX` counts the
terminating NUL (*Sources*).

**The owner's decision**, of 2026-12-16, on the architect's recommendation:
the limit is 4096 bytes, a longer target is answered `NFS3ERR_NAMETOOLONG`,
links that already have a longer target stay usable, and the change is not
marked `BREAKING:`.

## Decision

### 1. The limit

A target of more than 4096 bytes is refused. A target of exactly 4096 bytes is
accepted. The length is counted in bytes, not in characters, as `PATH_MAX`
counts it.

The limit is part of the `vfs.FS` contract, so the constant is in
`internal/vfs/vfs.go`:

```go
// MaxSymlinkTarget is the most bytes that the target of a symbolic link may have.
const MaxSymlinkTarget = 4096
```

The refusal is `vfs.ErrNameTooLong`, which the NFS server sends as
`NFS3ERR_NAMETOOLONG`. A refused call changes nothing.

### 2. The order of the checks

The target is checked before everything else, as ADR 0047 §4 has it. The
checks of the target come in this order:

1. An empty target fails with `vfs.ErrInval`.
2. A target of more than `MaxSymlinkTarget` bytes fails with
   `vfs.ErrNameTooLong`.
3. A target that is not valid UTF-8 fails with `vfs.ErrInval`.

So a target that is both too long and not valid UTF-8 fails with
`vfs.ErrNameTooLong`. That is the rule that the contract already gives a name
which is both (ADR 0047). It also means the length is known before any byte is
scanned.

Then the other checks follow as before: a mount that takes no changes, the
name, the guard, the directory, the permission. So a read-only mount answers
`NFS3ERR_NAMETOOLONG` to such a target, not `NFS3ERR_ROFS`. The answer depends
on the arguments alone.

### 3. Where the check is

- **In `(*FS).Symlink`**, with the two checks of the target that are there now,
  before it calls `createEntry`. `createEntry` does not change.
- **Not in the NFS handler.** `internal/nfs` passes the target on and passes
  `vfs.ErrNameTooLong` back, as it does for a name. The decoded copy is bounded
  by the record and is freed after the call. A second check would put the rule
  in two places.

### 4. Links that already have a longer target

v0.2.0 and earlier accepted any length. A link made then keeps working:

- `ReadLink` returns its target whole.
- `GetAttr` reports its size, the length of the target.
- `Rename` moves it and `Remove` removes it, since neither looks at a target.
- A mount loads it. `decodeSnapshot` does not change, and does not judge a
  target's length.
- The commands `info`, `snapshots` and `verify` report nothing new for it.

To refuse such a bucket would stop a mount for a link that harms nobody now.
To cut the target would change the link.

### 5. What a client sees

| Call | Before | After |
|---|---|---|
| `SYMLINK` with a target of 4096 bytes or less | `NFS3_OK` | `NFS3_OK` |
| `SYMLINK` with a target of more than 4096 bytes | `NFS3_OK` | `NFS3ERR_NAMETOOLONG`, nothing made |
| `READLINK`, `RENAME` and `REMOVE` of a link with a longer target | as before | as before |

Linux shows `NFS3ERR_NAMETOOLONG` as `File name too long`. A Linux client never
sends a longer target (*Context*), so only a program that speaks the protocol
itself meets the refusal.

### 6. The rules and TLA+

- **The state rule** does not reach this. It adds no state.
- **The policy rule** does not reach this. The check judges whether a request
  is well formed, as `validName` does, and not who the caller is (ADR 0018 §2).
- **No exemption.**
- **Not traced.** `docs/tla/trace.tsv` names `FS.createEntry`, which does not
  change. It does not name `FS.Symlink`. A refused call takes no action of
  either spec. No trace pass is needed, and nothing under `docs/tla/` changes.

**What review checks:**

- that the three checks of §2 are the first statements of `Symlink`, in §2's
  order, and that each returns before `createEntry` is called;
- that `vfs.MaxSymlinkTarget` is the only place that holds the number;
- that `createEntry`, `ReadLink`, `Rename`, `unlink` and `decodeSnapshot` do
  not change;
- that `internal/nfs` does not change.

### 7. What the tests show

The tests are written from this ADR and from `internal/vfs/vfs.go`, without
reading the implementation.

- **T1.** `vfs.MaxSymlinkTarget` is 4096.
- **T2.** A `Symlink` whose target has exactly 4096 bytes succeeds. `ReadLink`
  returns the target, and `GetAttr` reports a size of 4096. Both hold after a
  clean stop and a new mount.
- **T3.** A `Symlink` whose target has 4097 bytes fails with
  `vfs.ErrNameTooLong`. The directory lists the same names and keeps its mtime
  and ctime, and `Lookup` of the link's name answers `vfs.ErrNoEnt`. The same
  holds for a target of 8 MiB minus a few bytes.
- **T4.** An empty target still fails with `vfs.ErrInval`.
- **T5.** A target of 4097 bytes that is not valid UTF-8 fails with
  `vfs.ErrNameTooLong`. One of 4096 bytes or less that is not valid UTF-8 still
  fails with `vfs.ErrInval`.
- **T6.** A target that is too long is refused before everything else. The
  refusal of a valid target shows which check would answer otherwise, and the
  too-long target then gets `vfs.ErrNameTooLong`. That is tested against:
  - a read-only mount, where the valid target gets `vfs.ErrROFS`;
  - a caller who may not write in the directory, `vfs.ErrAcces`;
  - a directory handle that names nothing, `vfs.ErrBadHandle` or
    `vfs.ErrStale`;
  - a name of 256 bytes, `vfs.ErrNameTooLong`;
  - a set guard, `vfs.ErrInval`.
- **T7.** A link whose target is longer than the limit, made by the recipe
  below, still works after a mount: `ReadLink` returns its target whole,
  `GetAttr` reports its length as the size, `Rename` moves it, and `Remove`
  removes it. Each change is still there after a clean stop and a new mount.
- **T8.** Over the wire, a `SYMLINK` with a target of 4097 bytes is answered
  with status 63, `NFS3ERR_NAMETOOLONG`. A later `LOOKUP` of its name answers
  status 2, `NFS3ERR_NOENT`. A `SYMLINK` with a target of 4096 bytes is
  answered with status 0.

**The recipe for T7.** No call can make such a link after this change. So the
test changes a snapshot, by ADR 0024 §7's recipe with the last step that
ADR 0038 §12 gives it:

1. Make a link with a short target, and commit it.
2. Read the root pointer and the snapshot it names from the `*store.Local`, and
   decode the snapshot with `decodeSnapshot`.
3. Find the link's inode through the root directory's `Entries`. Set its
   `Target` to the long target, and its `Size` to the length of that target.
4. Encode the snapshot with `encodeSnapshot`. Put it under the key with the old
   key's epoch and nonce and the new bytes' SHA-256. Point the root pointer at
   it, and delete the old key.
5. Do not use the first mount again. Mount the bucket afresh.

`dg24Named` and `dg24Rekey`, in `internal/blobfs/dangling_entry_test.go`, do
steps 2 and 4.

**The expected red run** on the code at `8e115f3` with only this ADR's
contract added: T3, T5's first half, T6 and T8's first half fail, because the
target is accepted. T1, T2, T4, T5's second half, T7 and T8's second half pass.
They pin what must not change.

### 8. `CHANGES`

One line, not `BREAKING:`. No deployment needs to act, and no Linux client can
send such a target:

> strata refuses to make a symbolic link whose target is longer than 4096 bytes, and answers NFS3ERR_NAMETOOLONG, where before it took a target of any length that a request could carry; a link made before with a longer target can still be read, renamed and removed.

## Assumptions

The limit, the status, the fate of existing links and the missing `BREAKING:`
mark are the owner's decision of 2026-12-16. Each of these is my judgement.

1. **4096 bytes, and not 4095.** `PATH_MAX` counts the terminating NUL, so a
   Linux program can make a target of at most 4095 bytes **[recall: from the
   way Linux copies a path from a program; not read in its source]**. The
   client's own check is `len > NFS3_MAXPATHLEN`, so 4096 is the most that the
   client allows itself. Taking its bound refuses nothing a Linux client sends.
2. **The macOS client is not looked at.** Its own limit is lower
   **[recall: 1023 bytes, from `MAXPATHLEN` of 1024; not read]**. A lower
   server limit would refuse nothing that macOS sends either, but would refuse
   what Linux sends.
3. **The constant is in `internal/vfs`.** The limit is a rule of the contract,
   which every backend keeps. `maxNameLen`, the limit of a name, stays in
   `internal/blobfs`. Moving it is not part of this issue.
4. **The name `MaxSymlinkTarget`** is mine. It follows the method's name.
5. **The length comes before the UTF-8 check** (§2), as for a name.
6. **No check in the NFS handler** (§3). A copy of up to 8 MiB is made before
   the refusal. The record that holds it is already in memory, so the copy at
   most doubles that for the time of the call.
7. **No log record for a refusal.** The program that made the call gets the
   error, as with ADR 0047.
8. **No change to PATHCONF.** It has no field for a path length.

## Alternatives considered

- **1023 bytes, the macOS limit.** It would refuse links that Linux makes.
- **No limit, with only the record as the bound.** That is the defect.
- **A check in the NFS handler, before the copy.** It saves one copy of at
  most 8 MiB, and puts the rule in two places. Another server, such as an
  NFSv4 one, would have to repeat it.
- **Refuse a bucket that holds a longer target, or cut the target at load.**
  §4.
- **`NFS3ERR_INVAL`.** RFC 1813 lists `NFS3ERR_NAMETOOLONG` for SYMLINK, and
  Linux shows it as `File name too long`, which says what is wrong.

## Consequences

- One link can no longer add more than 4 KiB to each snapshot.
- A program that made longer targets through its own NFS client now gets an
  error.
- A bucket that already holds a longer target still mounts, and its links
  still work. Each later snapshot still holds them until they are removed.

## What this does not decide

- **The memory that one connection can take**, up to 64 calls of up to 8 MiB
  each. That is #231. ADR 0057 decides it: a record is at most 1 MiB and 4 KiB.
- **The length of a whole path** that a client walks through links. strata
  does not follow links. The client does.
- **The limit in the redesign.** `docs/DESIGN.md` gives its own format. It
  keeps this contract unless an ADR changes it.

## Sources

Pages were fetched on 2026-12-16 through a tool that summarises them, so the
words quoted from them should be compared with the originals.

- RFC 1813, <https://www.rfc-editor.org/rfc/rfc1813.txt>.
  - §2.5: `typedef string nfspath3<>;`.
  - §1.7: "The protocol does not place any artificial limits on the length."
  - §3.3.10, SYMLINK: its errors include `NFS3ERR_NAMETOOLONG`, and its
    argument is `nfspath3 symlink_data`, "The string containing the symbolic
    link data."
  - §3.3.20, PATHCONF: `name_max` is "The maximum length of a component of a
    filename", and the result has no field for a path.
- Linux, <https://raw.githubusercontent.com/torvalds/linux/master/>:
  - `include/uapi/linux/nfs3.h`: `#define NFS3_MAXPATHLEN PATH_MAX`.
  - `include/uapi/linux/limits.h`: `#define PATH_MAX 4096 /* # chars in a
    path name including nul */`.
  - `fs/nfs/nfs3proc.c`, `nfs3_proc_symlink`: `if (len > NFS3_MAXPATHLEN)
    return -ENAMETOOLONG;`, before any call is sent.
