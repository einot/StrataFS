# 0044. A credential past RFC 5531's bounds is refused, and MOUNT keeps no table

**Status:** Accepted
**Date:** 2026-12-12
**Revised:** 2026-12-12 — accepted. Asked, as the session relayed it, "Do you
accept ADR 0044's 8 assumptions?", the owner answered on 2026-12-12 "Accept
all": every numbered assumption, 1 to 8, as written. The session had listed all
eight, and put the first as the only real trade-off: "The mount table is
removed, not limited. `showmount -a` will list nobody; the log still records
each successful mount. This goes further than the issue asked." So the status is
Accepted, and *Assumptions* says that they are confirmed. *Context* now says
which tests have been run. *Context* and §2 now say that only a successful `MNT`
is logged with the name and uid it claimed, and B6 that they are a claim. No
decision, bound or assumption moved.
**Revised:** 2026-12-12 — cross-reference only: issue #208 now covers the limit
on log records that *What this does not decide* said no issue covered. That
bullet names it. Nothing else changed.
**Revised:** 2026-12-12 — cross-reference only: a Linux client has now mounted
strata too (README, *Verified against*), so macOS is no longer the only one, as
*Context* says it was. What *Context* says of macOS and the mount table stands,
and no decision moved.
**Revised:** 2026-12-17 — cross-reference only: ADR 0055 decides #208. Each log
message, MOUNT's included, is written at most 10 times at once and then once
every 5 s, and the next record written carries `dropped=N`. So the number of
records is now bounded, which §3 and Assumption 7 said it was not. §3,
Assumption 7 and the bullet on log records under *What this does not decide*
each gain a sentence saying so. No decision of this ADR moved.
**Revised:** 2026-12-17 — cross-reference only: ADR 0056 decides #119. At most
64 connections are registered, an idle one is closed after 6 minutes, and a
record must arrive whole within 6 minutes. So a client that stalls within a
record holds its 8 MiB for at most 6 minutes, and at most 64 can do so at once,
where the bullet on memory for records in flight under *What this does not
decide* says that connections are not limited. That bullet gains a sentence
saying so. The memory of one connection is #231's. No decision of this ADR
moved.
**Revised:** 2026-12-17 — cross-reference only: ADR 0057 decides #231. A record
is now at most 1 MiB and 4 KiB, and its buffer grows only as its bytes arrive.
The bullet on memory for records in flight under *What this does not decide*
gains a sentence saying so. No decision of this ADR moved.
**Issue:** #95

## Context

Statements about the code were checked by reading it at `679077d`. The design was
made without running anything. The session reports that it has since run tests B1
to B7 (§5), and that they pass. Nothing here was tried on a real mount.

At `679077d`, what a client sends has too few bounds, or none but the 8 MiB RPC
record:

- `readCred` takes a credential body and a machine name of any length, and
  silently drops the groups past 16.
- `MNT` stores the claimed machine name in `MountServer.mounts`, with no limit
  on how many names, and logs it. Only a `UMNT` under the same name, or any
  client's `UMNTALL`, takes one out. `MNT` and `UMNT` also log the requested
  path.
- `UMNTALL` empties the whole table, whoever sends it.

So any local process can grow strata's memory, write log lines of several
megabytes, and wipe what `DUMP` reports.

**What the mount table is worth.** Only `DUMP` reads it. Of the clients whose
source was read (*Sources*), only `showmount` sends `DUMP`. By the same source
the table is already wrong for macOS, the only kernel client the README says has
mounted strata:

- macOS's kernel sends an empty machine name, so every macOS mount is the same
  entry, under the name "".
- macOS's kernel sends `UMNT` as version 1 of MOUNT. strata serves version 3
  only and answers `PROG_MISMATCH`, so an unmount on macOS leaves that entry.

On any system the name is only a claim, so any client can add or remove an entry
under any name. The log already records each successful `MNT`, with the name and
uid it claimed.

The owner decided on 2026-12-12, as the session gave it, that #95 is done in
v0.1.0 as its own small pull request. Breaking changes are allowed until the
first release.

## Decision

### 1. Credentials and verifiers

`internal/sunrpc` refuses a call that is past a bound RFC 5531 sets. Each bound
is inclusive: a value equal to it is accepted.

| What | Bound | Holds for |
|---|---|---|
| Body of the credential | 400 bytes | every flavor, `AUTH_NONE` included |
| Body of the verifier | 400 bytes | every flavor |
| Machine name | 255 bytes | `AUTH_SYS` |
| Supplementary gids | 16 | `AUTH_SYS` |

The reply is `MSG_DENIED`, `AUTH_ERROR`, with `AUTH_BADCRED` (1) for the
credential and `AUTH_BADVERF` (3) for the verifier. A credential or verifier
that does not decode, such as one cut short, gets the same; a bad verifier was
answered `AUTH_BADCRED` before. The credential is judged first. Both are judged
where they are today, after the RPC version and before the program, so the call
is not executed and the reply is not cached (ADR 0002 §5). The connection stays
open. Nothing is logged.

What stays as it was:

- Bytes after the gids, within the 400, are ignored.
- `AUTH_NONE` with a body is accepted: RFC 5531 §10.1 only recommends a length
  of zero. It, and every flavor but `AUTH_SYS`, still acts as nobody, 65534.

```go
const (
	maxAuthBody    = 400
	maxMachineName = 255
	maxGIDs        = 16

	authBadCred = 1 // AUTH_BADCRED
	authBadVerf = 3 // AUTH_BADVERF
)

func rejectAuth(xid, stat uint32) []byte
func readOpaqueAuth(r *xdr.Reader) (flavor uint32, body []byte, err error)
func readCred(r *xdr.Reader) (Cred, error)
```

**No client whose credential code was read is refused** (*Sources*):

- macOS's kernel sends at most 16 gids and no machine name.
- Linux's kernel sends at most 16 gids and a host name of at most 64 bytes.
- Apple's `showmount`, through its C library, sends at most 16 gids and a name
  of at most 255 bytes.
- Linux tools that use libtirpc's default credential send at most 16 gids. How
  long a name they can send was not checked.

**One gap**: `umount.nfs` on Linux builds its credential in
`nfs_authsys_create`, whose body was not found, so what it sends is not known.
If its `UMNT` were refused, strata would lose an `unmounted` log record and
nothing else. What the tool itself would then do was not checked.

A user in more than 16 groups has the rest left out by the clients above, before
strata sees them.

### 2. MOUNT keeps no table

`MountServer` loses its table and the lock on it, so it holds no state:

- `MNT` answers as before, and keeps its log records: `mounted` when it succeeds,
  and a warning with the path asked for when that is not the export.
- `UMNT` answers as before, and keeps its log record `unmounted`. It records
  nothing else.
- `UMNTALL` succeeds and does nothing.
- `DUMP` answers an empty list, which is a valid reply.

There is no table to fill, so no client can keep another from mounting by
filling it, and nothing for one client to remove for another.

This departs from RFC 1813, whose `MNT` "results in the server adding a new
entry to its mount list". Neither kernel client's source, as far as it was read,
asks for that list.

ADR 0002 §4 makes every MOUNT procedure idempotent because the table is only
informational. That stays true, for a stronger reason: no MOUNT procedure now
changes anything but the log.

### 3. What reaches the log

`MNT` and `UMNT` take a path of at most 1024 bytes, RFC 1813's `MNTPATHLEN`. A
longer one is answered `GARBAGE_ARGS`, as any argument that does not fit its
type is, and is not logged. With §1, the strings a client can put in one MOUNT
log record are a path of 1024 bytes and a name of 255. `log/slog`'s text handler
escapes what is not printable, which can make them several times longer.

The number of records is not bounded: a client can still send `MNT` or `UMNT`
in a loop and get one record each time. Since ADR 0055, each message is written
at most 10 times at once and then once every 5 s.

### 4. State machines and policies

Neither rule reaches this, and no exemption is needed. Whether a credential is
well formed is RPC admission, which ADR 0018 §2 lists as outside the policy
rule: the answer does not turn on who asks. And no state is left to need a
machine.

### 5. Tests

- **B1.** A credential at each bound is accepted and reaches the handler whole:
  a 255-byte name with 16 gids, an `AUTH_SYS` body of 400 bytes, an `AUTH_NONE`
  body of 400.
- **B2.** One past each bound gets the exact `AUTH_BADCRED` reply, the handler
  is not called, and the next call on the connection is served. It comes before
  `PROG_UNAVAIL`.
- **B3.** A verifier of 400 bytes is accepted. One of 401, or cut short, gets
  `AUTH_BADVERF`. With both bad, the answer is `AUTH_BADCRED`.
- **B4.** On the wire, `DUMP` answers an empty list after a `MNT`.
- **B5.** A path of 1024 bytes is answered and logged as before. One of 1025 is
  `GARBAGE_ARGS` and leaves no record, for `MNT` and for `UMNT`.
- **B6.** A successful `MNT` leaves exactly one record, `mounted`, with the path,
  the client's name and the uid as claimed. With the table gone, this record is
  what says who claimed to mount.
- **B7.** A refused credential, and a refused verifier, leave nothing in the log.

Only a mount by a person can show that macOS and Linux still mount.

## Assumptions

Each is a judgement call that neither the issue nor the owner gave. **The owner
has since accepted all eight, as written, on 2026-12-12**, as the session
relayed it ("Accept all"), so none of them is any longer awaiting confirmation.

1. **The table is dropped, not bounded** (§2). The issue asks that it be bounded
   and that `UMNTALL` remove only the caller's entries. With no table, both hold
   because there is nothing to grow or remove. What is lost is an answer to
   `showmount -a`.
2. **More than 16 gids is refused, not truncated** (§1), as the issue's first
   box says. None of the clients read sends more, and §1 names the one whose
   credential was not read.
3. **The bounds hold for every flavor and for the verifier** (§1). The issue
   names `AUTH_SYS` only, but the same RFC type carries them all.
4. **Bytes after the gids are ignored** (§1), so that a client with a sloppy
   encoder still works. They are within the 400.
5. **A refused credential is not logged** (§1). The client gets the reason in
   the reply.
6. **A path past 1024 bytes is `GARBAGE_ARGS`** (§3), not
   `MNT3ERR_NAMETOOLONG`, so that `MNT` and `UMNT`, which has no status, have one
   rule. An `-export` longer than that could never be mounted.
7. **The length of a log record is bounded, the number is not** (§3). The issue
   says "log lines without limit", and its boxes do not mention the log. A rate
   limit would have to cover every record a call can cause, not only MOUNT's.
   ADR 0055 adds such a limit, for every record of the mount's logger.
8. **#95 closes with this pull request.** Its boxes are §1, §2 and §2.

## Alternatives considered

- **A bounded table keyed by machine name.** When full it would evict an entry
  or not record the new one. Either way a local process can still fill it, wipe
  it under another's name, and make `DUMP` say anything. It costs a lock, a
  bound and a rule for a full table, to keep an answer that macOS already makes
  wrong.
- **A table keyed by connection or address.** On loopback every address is the
  same, and nothing makes a client send `UMNT` on the connection its `MNT` used,
  so "the caller's own entries" could not be found.
- **Refuse `MNT` when the table is full.** One local user could then stop
  everyone from mounting.
- **`PROC_UNAVAIL` for `DUMP`.** `showmount -a` would report an error instead
  of an empty list.
- **Lower the 8 MiB record limit for MOUNT.** The program is not known until the
  record has been read.

## Consequences

- `showmount -a` lists no one. The log's `mounted` records say who claimed to
  mount.
- A client with a credential out of bounds is refused where it was served
  before. None was found, with the gap §1 names.
- `docs/tla/` is not affected: `dispatch`, `readCred` and the MOUNT program are
  in no row of `docs/tla/trace.tsv`.
- The register of exemptions, `docs/vocabulary.md`, `internal/vfs` and the
  README do not change.

## What this does not decide

- **Memory for records in flight**, from reading the code, not from a
  measurement. One connection can hold 65 records of up to 8 MiB: 64 being
  served, and one that `serveConn` has read and that waits for a slot.
  `readRecord` allocates the size a fragment claims before its bytes arrive, and
  nothing but `Shutdown` sets a read deadline, so a client that stalls within a
  record holds up to 8 MiB until it leaves. A `WRITE` copies its whole payload
  before cutting it to 1 MiB, so a large one takes a second buffer. Connections
  are not limited. Open issues cover this: #119 for bounding connections and
  closing idle ones, and #58 for measuring a stalled `WRITE`'s record buffer.
  ADR 0056 decides #119: a stalled record is cut off after 6 minutes, and at
  most 64 connections can hold one, while #231 covers one connection's memory.
  ADR 0057 decides #231: a record is at most 1 MiB and 4 KiB, and its buffer
  grows only as its bytes arrive.
- **A limit on how many log records a client can cause** (§3). Open issue #208
  covers it. ADR 0055 decides it.
- **MOUNT version 1**, so macOS's `UMNT` still gets `PROG_MISMATCH`, which that
  client ignores.

## Sources

Fetched 2026-12-12, through a tool that summarises a page and quotes short
passages. Code was read that way too, not line by line.

- RFC 5531, https://www.rfc-editor.org/rfc/rfc5531.txt: §8.2, `opaque
  body<400>` in `opaque_auth`, which is both the credential and the verifier;
  `AUTH_BADCRED` 1 and `AUTH_BADVERF` 3; §10.1, of `AUTH_NONE`: "It is
  recommended that the length of the opaque data be zero"; Appendix A, `string
  machinename<255>` and `unsigned int gids<16>`. XDR's `<n>` is a maximum, so
  each bound is inclusive.
- RFC 1813 Appendix I, https://www.rfc-editor.org/rfc/rfc1813.txt: "const
  MNTPATHLEN = 1024"; `UMNT` and `UMNTALL` return void and remove the entries
  the calling client made; of `DUMP`'s list, "Entries may become stale if a
  client crashes". It does not say whether the list may be empty; that its type
  is a pointer allows it.
- Apple `kext/nfs_subs.c`,
  https://raw.githubusercontent.com/apple-oss-distributions/NFS/main/kext/nfs_subs.c:
  `nfsm_rpchead2` writes a "zero-length hostname", at most `NGROUPS` gids
  whatever the mount's own limit says, and an empty `RPCAUTH_NONE` verifier.
  `NGROUPS` is `NGROUPS_MAX` in
  https://raw.githubusercontent.com/apple-oss-distributions/xnu/main/bsd/sys/param.h,
  and that is 16 in `syslimits.h` beside it.
- Apple `kext/nfs_vfsops.c`, the same repository: `nfs3_mount_rpc` and
  `nfs3_umount_rpc` send `RPCAUTH_SYS`; the second puts `RPCMNT_VER1` in the
  header whatever the NFS version, and ignores the result.
- Apple `rpc.subproj/auth_unix.c` and `auth_unix.h`, in
  https://github.com/apple-oss-distributions/Libinfo: `authunix_create_default`
  sends the host name, of at most `MAX_MACHINE_NAME`, 255, and at most `NGROUPS`
  gids. Apple's `showmount/showmount.c`, in the NFS repository, uses it, sends
  `DUMP` for `-a` and `-d` and when given no option, and prints only its header
  for an empty list.
- Linux `net/sunrpc/auth_unix.c` and `include/linux/sunrpc/auth.h`,
  https://raw.githubusercontent.com/torvalds/linux/master/net/sunrpc/auth_unix.c:
  at most `UNX_NGROUPS`, 16, gids; a node name of at most `__NEW_UTS_LEN`, 64;
  an empty verifier. `fs/nfs/mount_clnt.c`, the same tree: `AUTH_UNIX`, a path of
  at most 1024 bytes, and no `DUMP` or `UMNTALL`.
- libtirpc `src/auth_unix.c`, from a mirror,
  https://raw.githubusercontent.com/alisw/libtirpc/master/src/auth_unix.c:
  `authunix_create_default` cuts the gids to `NGRPS`, which is 16 in
  `tirpc/rpc/auth_unix.h`, the same mirror. That header says a machine name "may
  not exceed 255 bytes", but the function limits it by `MAXHOSTNAMELEN`, whose
  value was not read.
- nfs-utils 1.3.0 `utils/mount/network.c`, from a mirror,
  https://third-party-mirror.googlesource.com/backupdr/+/0483ca37f380e93af85d49b08d65a6d89f6ddd39/nfs-utils/SOURCES/nfs-utils-1.3.0/utils/mount/network.c:
  `umount.nfs` sends only `UMNT`, with a credential from `nfs_authsys_create`,
  whose body was not found.
