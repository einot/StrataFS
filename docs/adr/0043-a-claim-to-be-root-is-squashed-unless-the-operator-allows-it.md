# 0043. A client's claim to be root is squashed unless the operator allows it

**Status:** Accepted
**Date:** 2026-12-12
**Revised:** 2026-12-12 — in place, for low-severity findings of the review and
the security audit of #6. §5 claimed too much: the squash keeps new objects from
root, and does not protect what root or group 0 already owns. §4 now says what
can be left behind by a run with `-allow-root`, and how to look for it. §6 now
rests the rejection of peer credentials on the peer not being the caller, and no
longer says that only a Unix-domain socket could tell who the peer is. §1's
case of a filesystem that uid 65534 owns is now Assumption 10. No decision, log
record or signature moved.
**Revised:** 2026-12-12 — accepted. Asked, as the session relayed it, "Do you
accept ADR 0043's 10 assumptions?", the owner answered on 2026-12-12 "Accept
all": every numbered assumption, 1 to 10, as written. So the status is Accepted,
and *Assumptions* says that they are confirmed. The answer covers nothing more:
whether #95 is done in v0.1, and whether #155 is widened, stay undecided.
*Context* now says what has been run since the design. No decision moved.
**Revised:** 2026-12-12 — cross-reference only: a Linux client has now mounted
strata (README, *Verified against*), where *Context* says that nothing was tried
on a real mount. It mounted with the squash on, and root in the client could not
read another user's file of mode 0640, as §4 says. The rest of §4 was not tried
in that run. No decision or assumption moved.
**Revised:** 2026-12-13 — cross-references only, for ADR 0049, which writes a
long flag with two dashes. §3's help text and the two log records that name a
flag now say `--allow-root` and `--allow-unconditional-root`. §3 gains a sentence
saying so. Nothing else changed.
**Issue:** #6

## Context

Statements about the code were checked by reading it at `f8050a1`. No strata code
was run for the design. The session has since run the tests (§7) and the
README's `find` command (*Sources*). Nothing here was tried on a real mount.

**The defect.** strata takes the uid and gids in an AUTH_SYS credential as
sent, and `internal/policy` lets uid 0 past every permission check. Any program
that can reach the port can say it is uid 0, and then read, change or delete
anything.

**The owner's decisions** (release plan, 2026-12-06, as the session gave them):

- v0.1.0 is for a single user. Root squash is on by default, and a flag,
  `-allow-root`, turns it off.
- Checking the credentials of the connecting process (`SO_PEERCRED`,
  `LOCAL_PEERCRED`) is rejected, and this ADR records why.
- The README states the trust boundary plainly.
- Breaking changes are allowed until the first release.

**What others do** (*Sources*). RFC 1813 §4.4 describes a UNIX server that maps
uid 0 to `UID_NOBODY`, and the groups list too, before it checks access. Linux
`nfsd`'s default maps each of uid 0, gid 0 and a supplementary gid 0 to 65534,
and leaves every other id alone. Apple's `nfsd` gives a caller with uid 0 the
credential -2:-2, and passes every other caller's credential on.

**A name to correct.** ADRs 0014, 0015, 0018 and 0025 to 0029 list root squash
under #95 as well as #6, and some call #95 root squash. It is not: #95 is
about credentials and a mount table without bounds. This ADR decides #6 and
nothing of #95.

## Decision

### 1. What is squashed

Unless `-allow-root` is given, each id in a credential that is 0 becomes 65534:
the uid, the gid, and each supplementary gid. Every other id passes as sent.

| Claimed uid, gid, gids | Acts as |
|---|---|
| 0, 0, [0] | 65534, 65534, [65534] |
| 0, 0, [0, 20, 12] | 65534, 65534, [65534, 20, 12] |
| 501, 0, [0, 20] | 501, 65534, [65534, 20] |
| 501, 20, [20, 12] | unchanged |

This is Linux's rule. Gid 0 is squashed for every caller, though it passes no
check that another gid would not, because a caller in group 0 could otherwise
make a set-group-ID program in root's group. So with the squash on, no call
makes an object that uid 0 or gid 0 owns, or gives one to either. A squashed
root keeps its other groups. That gives nothing away, since any client can
claim any other group.

65534 is what a call with no AUTH_SYS credential already acts as
(`readCred`), so both are the same "nobody". With `-uid 65534`, or when strata
creates the filesystem while running as that uid, nobody owns the filesystem,
and a claim to be root then acts as its owner. strata serves it all the same
(Assumption 10).

### 2. Where it happens

The mapping is a pure function in `internal/policy`, because the policy rule
(ADR 0018 §1, §2) covers a decision about who may act that turns on who the
caller is and on what the mount allows:

```go
// Nobody is the uid and gid that a claim to be root is squashed to.
const Nobody uint32 = 65534

// EffectiveCaller is the caller that a claimed identity acts as.
func EffectiveCaller(claimed vfs.Caller, allowRoot bool) vfs.Caller
```

With `allowRoot` true it returns `claimed`. Otherwise it replaces each of `UID`,
`GID` and the elements of `GIDs` that is 0 with `Nobody`, and keeps the length
and order of `GIDs`, and nil as nil. It never writes to `claimed.GIDs`, and
allocates only if an element of it is 0.

`internal/nfs` asks it in `callerFrom`, the one place that turns a `sunrpc.Cred`
into a `vfs.Caller`. `Server.Call` calls that once, before it looks at the
procedure, so no procedure, `ACCESS` included, sees an unsquashed caller. The
setting is an option, so a `Server` built without one squashes:

```go
// Option configures a Server.
type Option func(*Server)

// AllowRoot says whether a claim to be uid or gid 0 is honoured.
func AllowRoot(allow bool) Option

func NewServer(fs vfs.FS, verf [8]byte, log *slog.Logger, opts ...Option) *Server

func (s *Server) callerFrom(c sunrpc.Cred) vfs.Caller
```

What does not change:

- `sunrpc.Cred` stays what the client claimed. `Cred.Root`, which nothing
  calls, is removed, so that only `internal/policy` knows what uid 0 means.
- The duplicate request cache: its key holds no identity (ADR 0002 §2), and it
  replays a reply's bytes.
- `MNT` checks no identity and makes no `vfs.Caller`. Its log record keeps the
  uid the client claimed, which is what an operator looking for such claims
  wants to see.
- `internal/blobfs`, `policy.Unix` and the `vfs.FS` methods: uid 0 is still
  root to them. Where an earlier ADR says what root may do, that now needs
  `-allow-root` on the wire.

The setting is fixed when the server is made, so there is no state machine and
no security-relevant transition (ADR 0018 §5). No exemption is needed.

### 3. `-allow-root`

A boolean flag of `cmd/strata`, default false. Its help text is:

```text
honour a client's claim to be uid or gid 0 instead of treating it as nobody (65534); anyone who can reach the port can then act as root in this filesystem. Unrelated to -allow-unconditional-root
```

- With `-read-only` it lets root read everything, and changes are still
  refused: the mount gate does not look at the caller.
- `-check` and `-version` serve no calls, so they ignore it.
- It changes nothing in the bucket, and can differ from run to run.

**What strata logs.** `logRootSquash`, called once the filesystem is open and
before the mount command is printed, with the root directory's owner from
`GetAttr`:

```go
func logRootSquash(log *slog.Logger, allowRoot bool, rootOwner uint32)
```

| When | Level | Message | Attributes |
|---|---|---|---|
| `allowRoot` false | Info | `root squash is on: a client claiming uid or gid 0 acts as nobody` | `nobody`, 65534 |
| `allowRoot` true | Warn | `root squash is off (-allow-root): anyone who can reach the port can act as root in this filesystem` | none |
| `allowRoot` false and `rootOwner` 0, after the first | Warn | `the root directory belongs to uid 0, whom no client can act as: to give it another owner, start strata once with -allow-root and chown it through the mount` | none |

Since ADR 0049 the help text and these records write each flag with two dashes.

### 4. What changes for a single user

- **Mounting still works**, also when the root directory's mode shuts others
  out. `MNT`, `FSINFO`, `PATHCONF`, `GETATTR` and `FSSTAT` check no caller in
  strata, and by their source those are the calls the two kernels send to
  mount. `ACCESS` never fails for lack of permission: it grants fewer bits. This
  is from reading, not from a mount.
- **`sudo` gains nothing inside the mount.** It acts as nobody, so it can do
  what the mode gives others, or a group root is in. A file it makes in a
  directory open to it belongs to 65534.
- **Nobody can change a file's owner**, since only root may (`OpChown`).
- **Files root owns** in an existing bucket are open only as their mode allows
  others. Nobody can change their mode or owner. The owner of the directory
  they are in can still rename or remove them.
- **A filesystem whose root directory root owns**, made with `-uid 0` or by
  strata running as root (ADR 0010), can be read but not written at its top.
  strata warns (§3) and serves it. Refusing would stop a read that works.
- **The way back** from each of these: stop strata, start it with
  `-allow-root`, mount, `sudo chown` what needs it, stop, and start without the
  flag. Do it only while no other user can reach the port, because what is made
  in that window outlasts it. Another local user can make a set-user-ID file
  that root owns, in a directory `chown -R` has already passed. Once the squash
  is back nobody can change that file's mode or owner. The owner of its
  directory can only rename or remove it, and if root owns the directory too,
  perhaps not even that. And strata keeps the set-id bits when an owner changes
  (`applySetAttr`), so a set-user-ID program of root's that the `chown` reaches
  can become one of the operator's. Whether a client clears the bits itself was
  not checked. So after the restart the README has the operator look for what
  uid 0 or gid 0 still owns and for set-id bits.
- **The user's own writes** keep the user's uid, even when the kernel sends
  them later: by their source, the Linux client sends the credential the file
  was opened with, and Apple's the one stored with the buffer. For a mapped
  page Apple's client falls back to the current context's credential if none is
  stored, and whether that can be root's was not measured.
- **Programs that run as root in the background**, such as a Spotlight indexer
  or a backup, see only what others may. Finder runs as the user. Neither was
  measured.
- `scripts/smoke-test.sh` and the README's walkthrough use `sudo` only for
  `mount` and `umount`, so neither relies on uid 0 inside the mount.

### 5. What this does not protect

Squashing root does not say who is calling. A local user who cannot claim uid
0 can claim the owner's uid instead, and read, change or delete everything the
owner can, which on a single-user filesystem is everything. The README says so
before it mentions the squash. Its limitation and the `Cred` doc comment in
`internal/sunrpc/rpc.go` replace the texts ADR 0015 §5 and §8 gave. What the
squash does give:

- a client can no longer pass every permission check by claiming one id that
  needs no guessing;
- it can no longer make a new object that uid 0 or gid 0 owns, a set-user-ID or
  set-group-ID program included (§1).

**What root or group 0 already owns is not protected by this.** Such a file
may be older than the squash, or left by a run with `-allow-root`. Two ways to
misuse one remain:

- A client that claims the uid of a file in group 0 can give it mode 02755.
  `OpChmod` asks only who owns the file, and `applySetAttr` keeps every bit of
  the mode.
- A client that the mode lets write a set-user-ID file of root's, through its
  group's or the others' bits, can replace the contents, and the bits stay.

The second is open issue #155, "A WRITE or a size change leaves a file's
set-user-ID and set-group-ID bits set". #155 covers only those two operations:
not the first way above, and not the bits that outlive a change of owner (§4).

The mount commands therefore keep `nosuid` and `nodev`. A set-id program can
also still be made as any other user, and whoever takes over the port after
strata exits serves what it likes (ADR 0015).

### 6. The issue's other suggestions

**Peer credentials: rejected**, by the owner. The reasons:

- **The peer is not the caller.** This is the main reason, and it holds however
  the peer is looked up. A kernel client carries every local user's calls over a
  connection it makes itself. Linux creates that socket in the kernel, from a
  work item. So "refuse a credential that disagrees with the peer", which #6
  proposes, would refuse honest calls.
- **The two options named do not work here.** `SO_PEERCRED` is for Unix-domain
  sockets, macOS documents `LOCAL_PEERCRED` for the same, and a mount of strata
  is TCP. Other ways to find the peer of a loopback TCP connection may exist on
  each platform. On Linux, `/proc/net/tcp` lists the uid that created each
  socket, and `sock_diag` reports a socket's owner. They were not pursued,
  nothing was tried, and macOS was not looked into.

A different rule could help: trust the kernel's connection, and hold any other
process to its own uid. It would need such a lookup on each platform, and a way
to know the kernel's connection. So the rejection is not that nothing could
ever work. It is that the check proposed is wrong for a real mount, and that a
right one would protect users from each other, whom v0.1.0 does not promise to
serve.

**A Unix-domain socket instead of TCP: not done.** Linux could not mount it.
Apple's `mount_nfs` source handles such addresses, but its manual page does not
mention them, and nothing was tried.

**Requiring a reserved source port: not done.** On Linux it would keep
unprivileged programs out, at the price of dropping `noresvport` from every
mount command. On macOS an unprivileged program can take such a port (ADR 0015,
*Sources*), so there it would prove nothing. If strata is ever to serve several
users, this and the rule above are where to start.

### 7. Tests

- **S1.** `EffectiveCaller`: §1's table, nil and empty `GIDs`, `allowRoot` true,
  `claimed` left as it was, and no allocation where no gid in the list is 0.
- **S2.** On the wire, on a server with no option: §1's rule for each kind of
  claim, seen through `CREATE`, `ACCESS`, `LOOKUP`, `READ`, `WRITE` and
  `SETATTR`; the calls of §4's first bullet answer a claimed root under a root
  directory of mode 0700; and an ordinary caller is unaffected.
- **S3.** On the wire, `AllowRoot(true)` honours uid 0 and gid 0, and
  `AllowRoot(false)` squashes.
- **S4.** `logRootSquash`: §3's table, as exact records.
- Three existing wire tests claim uid 0 and expect root: ADR 0026's K10,
  ADR 0027's X13 and ADR 0028's G4. They keep their expectations and run on a
  server made with `AllowRoot(true)`.

Only review can show that `run` passes the flag on, and only a mount by a
person that §4 holds on macOS and Linux.

## Assumptions

Each is a judgement call past the owner's decisions in *Context*. **The owner
confirmed all ten, as written, on 2026-12-12**, as the session relayed it
("Accept all"), so none of them is any longer awaiting confirmation.

1. **Linux's rule, not Apple's** (§1): gid 0 is squashed for every caller, and
   a squashed root keeps its other groups.
2. **65534 on macOS too** (§1), where `nobody` is -2. There `ls` shows the
   number. The id is not configurable.
3. **A filesystem that root owns is served with a warning**, not refused (§3,
   §4), also when this run has just created it.
4. **`-allow-root` logs at Warn on every start** (§3), and the default at Info.
5. **The flag gives root back whole**, uid and gid together. There is no way to
   allow one of the two.
6. **`MNT`'s log keeps the claimed uid** (§2), and no record is made when a call
   is squashed.
7. **The two other suggestions are not done in v0.1.0** (§6). The owner's
   decision names peer credentials only.
8. **#6 closes with this ADR's pull request**: its three boxes are the squash
   (§1 to §3), the README (§5) and the recorded decision (§6).
9. **The behaviour of both kernel clients is from their source and manual
   pages**, through a tool that summarises what it fetches. A run of
   `scripts/smoke-test.sh` on macOS with the squash on is worth making before
   the release. It does not hold this change up.
10. **A filesystem that uid 65534 owns is served without a warning** (§1). It is
    what strata makes by default when it runs as the `nobody` account, as some
    services and containers do. There every claim to be root, and every call
    with no AUTH_SYS credential, acts as the owner, so `sudo` does gain
    something inside the mount, and the log does not say so. No warning is
    recommended: it opens nothing new, since any client can claim an owner's uid
    anyway, unless that is 0 (§5). The README says it in one sentence.

## Alternatives considered

- **Squash uid 0 alone.** A client claiming 501 with gid 0 could still make a
  set-group-ID program in group 0.
- **Squash in `readCred`.** Both RPC programs would be covered, but the RPC
  layer would then decide what uid 0 means, and the log would lose the claim.
- **Squash in `blobfs`, or drop root from `policy.Unix`.** `-allow-root` would
  have to reach into the filesystem, and every policy test about root with it.
- **A fourth parameter of `NewServer`** instead of an option. Every caller would
  have to state it, the tests included. With the option, forgetting it gives
  the safe behaviour.
- **Map root to the filesystem's owner**, so that `sudo` keeps working. Claiming
  uid 0 would again open everything.

## Consequences

- BREAKING for anyone who uses `sudo` inside a mount, or whose bucket root
  owns: they need `-allow-root`, at least once.
- The README's trust boundary is now "another local user can be you", not
  "another local user can be root". Who may use strata does not change: one
  person, on a machine whose other users are trusted.
- `docs/tla/` is not affected. The specs model no caller, and ADR 0013 §1 gives
  permissions and AUTH_SYS to tests and review. No traced symbol moves.
- The register of exemptions and `docs/vocabulary.md` do not change.

## What this does not decide

- **#95**: bounds on credentials and on the mount table.
- **When set-id bits are cleared**: #155 for a `WRITE` and a size change, and
  the two cases it does not cover (§5).
- **Serving several users who do not trust each other** (§6).
- **A `-listen` address off loopback**, where every host that reaches the port
  can claim any uid but 0 (ADR 0015).

## Sources

Fetched 2026-12-12, through a tool that summarises a page and quotes short
passages. Code was read that way too, not line by line.

- RFC 1813 §4.4, https://www.rfc-editor.org/rfc/rfc1813.txt: "anyone who can
  become superuser on their client could gain access to all remote files", and
  the mapping of "uid 0 to a distinguished value (UID_NOBODY)" and of "the
  groups list, before doing its access checking."
- Linux exports(5), https://man7.org/linux/man-pages/man5/exports.5.html:
  root squashing "is the default"; "Map requests from uid/gid 0 to the anonymous
  uid/gid"; "By default, exportfs chooses a uid and gid of 65534 for squashed
  access." It does not mention supplementary groups.
- Linux `fs/nfsd/auth.c`,
  https://raw.githubusercontent.com/torvalds/linux/master/fs/nfsd/auth.c:
  `nfsd_setuser` replaces a root gid in the supplementary list too. The tool
  described the function and did not quote it.
- Apple exports(5),
  https://raw.githubusercontent.com/apple-oss-distributions/NFS/main/nfsd/exports.5:
  "In the absence of -maproot and -mapall options, remote accesses by root will
  result in using a credential of -2:-2. All other users will be mapped to their
  remote credential."
- unix(7), https://man7.org/linux/man-pages/man7/unix.7.html, of `SO_PEERCRED`:
  "The use of this option is possible only for connected AF_UNIX stream sockets
  and for AF_UNIX stream and datagram socket pairs created using socketpair(2)."
- Apple unix(4),
  https://raw.githubusercontent.com/apple-oss-distributions/xnu/main/bsd/man/man4/unix.4:
  `LOCAL_PEERCRED` gives the effective credentials of the peer of a
  `SOCK_STREAM` socket, as of its `connect` or `listen`.
- proc_pid_net(5), https://man7.org/linux/man-pages/man5/proc_pid_net.5.html, of
  `/proc/net/tcp`: "The "uid" field holds the effective UID of the creator of
  the socket."
- sock_diag(7), https://man7.org/linux/man-pages/man7/sock_diag.7.html, of
  `idiag_uid`: "This is the socket owner UID."
- GNU find(1), https://man7.org/linux/man-pages/man1/find.1.html, and Apple
  find(1),
  https://raw.githubusercontent.com/apple-oss-distributions/shell_cmds/main/find/find.1:
  both have `-uid`, `-gid`, parentheses and `-perm -mode` with an octal mode,
  which the README's command uses. The session ran that command on 2026-12-12 on
  macOS (Darwin 27.2.0), on a scratch directory and not on a mount: it works as
  written, and listed a set-user-ID file, a set-group-ID file and files whose
  gid is 0. It was not run on Linux.
- Linux `fs/nfs/fs_context.c`,
  https://raw.githubusercontent.com/torvalds/linux/master/fs/nfs/fs_context.c:
  `nfs_xprt_protocol_tokens` lists rdma, tcp and udp and their IPv6 forms.
- Linux `net/sunrpc/xprtsock.c`, the same tree: `xs_create_sock` calls
  `__sock_create` with its `kern` argument 1, and is called from the
  transport's connect work items.
- Linux `fs/nfs/nfs3proc.c`, `net/sunrpc/auth.c` and `fs/nfs/pagelist.c`, the
  same tree: a mount gets the root's attributes with `FSINFO`, and `GETATTR` if
  that gave none, under the calling process's credential; a READ or WRITE
  carries the credential of the open context.
- Apple `kext/nfs_vfsops.c`, `kext/nfs_bio.c` and `kext/nfs_vnops.c`, in
  https://github.com/apple-oss-distributions/NFS: `nfs3_mount` sends `GETATTR`,
  `FSINFO` and `PATHCONF`, and the mount request goes out under the mounting
  context's credential; `nfs_buf_write` uses the buffer's `nb_wcred`;
  `nfs_vnop_pageout` uses `ubc_getcred`, and the context's credential if that is
  not valid. The last part of each long file was not read.
- Apple `mount_nfs/mount_nfs.c` and `mount_nfs.8`, the same repository: the
  source handles `AF_LOCAL`, and the manual page names no such transport. The
  page says of servers that require a reserved port that they do so "on the
  mistaken belief that this makes NFS more secure."
