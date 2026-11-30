# 0031. Only the owner or root sets a time the client chooses; write permission sets both times to the server's own

**Status:** Accepted
**Date:** 2026-11-29
**Revised:** 2026-11-30 — before merge, after test-author's commit `c7a21bd`,
coder's commit `14542c7`, the session's red run and merge bar, and
`reviewer`'s and `security-auditor`'s reports, read and not run. No rule
moved, and nothing the code must do changes. The owner confirmed all five
questions of *Put to the owner* as recommended on 2026-11-29, and that
section and *Context* now say so. §11 records H1's and H2's red run as
observed, which failed where this ADR's reading said it would, and the
results after coder's change (Assumption 13, which is rewritten). §10's pass
is made: `docs/tla/trace.tsv`'s rows for `FS.SetAttr` and `FS.truncate` were
read against `14542c7` and hold, each `decided` gaining `ADR 0031 section 3`;
and the module's `Checked against` line, `docs/tla/README.md`'s statement of
it and `docs/vocabulary.md` V3's now read `14542c7` (Assumption 15, which is
rewritten, and Assumption 19, which is new and says how far the pass went).
The module changed in one line of its header comment, so TLC's outcome
cannot differ, and CLAUDE.md's merge bar asks the session for `tla.sh full`
on the PR. §12's `CHANGES` line was read against `14542c7` and is
reworded: it said a touch of a symbolic link was refused with
`NFS3ERR_ACCES` "rather than `NFS3ERR_PERM`", where at `7ffcc88` any caller
could touch a link made with no mode. The two behaviours it left out stay
out, now as decided rather than unsure (Assumption 16, which is rewritten).
**Issue:** #100

## Context

**The owner's decisions.** Three, as ADR 0014, ADR 0018 and ADR 0030 record
them, and, after this ADR was written, a fourth, which *Put to the owner*
records: on 2026-11-29 the owner confirmed each of that section's five
questions as recommended. Nothing here claims any approval beyond them.

1. On 2026-10-10: "Otherwise, follow architect's and your own
   recommendations." So this ADR is Accepted on creation, as ADRs 0015 to
   0030 were, and its design is the architect's (Assumption 1). *Put to the
   owner* lists the judgement calls an owner is most likely to weigh
   differently, each with its alternatives.
2. Also on 2026-10-10: "We don't have any clients yet so any breaking changes
   are allowed until release." A change a client can see still gets a
   `CHANGES` line, prefixed `BREAKING:` only where a running deployment must
   act (§12).
3. On 2026-10-22, the rules CLAUDE.md carries under "State machines and
   policies", which ADR 0018 records: state with named states is a machine
   run by `internal/fsm`; a decision about whether a caller may do something
   is a pure policy in `internal/policy`; and only an ADR exempts code from
   either.

**The defect.** #100, "Any caller with write permission can set a file's
times to any value" (labels `bug`, `security`), as the session gave its
text: "`getSattr` turns SET_TO_SERVER_TIME into `time.Now()`, so SetAttr
cannot tell 'now' from a client time. It allows either with write
permission." "POSIX lets only the owner or a privileged caller set arbitrary
times (futimens; secondhand). Backup and audit tools trust mtime." It was
found by the architect reading the code at `8377902`, is not reproduced by a
test, and is rated low. Its one done-when: "`vfs.SetAttr` distinguishes
'now', and an arbitrary time needs the owner or root." The one comment on the
issue, made from the owner's account on 2026-11-28: "From ADR 0029 (#69): on a
symbolic link, whose mode is `0o777` unless one is asked for at creation,
U6's allowed half lets any caller set its times to any value. ADR 0029
leaves `OpSetTimes` as it is; this belongs to #100's decision."

**What the code has.** Every statement here was checked by reading the code
at `7ffcc88`, the commit this ADR's branch was cut from, which is
`origin/main` after #180 (ADR 0030) was merged. Nothing was run
(Assumption 2).

- `getSattr`, in `internal/nfs/wire.go`, decodes a `sattr3`. For each of
  `set_atime` and `set_mtime` it reads the `time_how` discriminant:
  `SET_TO_SERVER_TIME` (1) becomes `time.Now()`, read there, once for the
  atime and again for the mtime; `SET_TO_CLIENT_TIME` (2) becomes the
  `nfstime3` that follows, through `getTime`; anything else, `DONT_CHANGE`
  (0) and every value outside the enumeration alike, leaves the field nil and
  is no error. `SETATTR`, `CREATE` (`UNCHECKED` and `GUARDED`), `MKDIR` and
  `SYMLINK` decode their `sattr3` with it.
- `vfs.SetAttr`, in `internal/vfs/vfs.go`, carries the times as
  `ATime, MTime *time.Time`, so a value from the server's clock and one the
  client sent are the same thing by the time `blobfs` sees them.
- `blobfs`'s `setAttrRequests`, in `internal/blobfs/fs.go`, asks one
  `policy.Request{Op: policy.OpSetTimes}` for `sa.ATime` and another for
  `sa.MTime`, after `OpTruncate`, `OpChmod`, `OpChown` and `OpChgrp`, in
  ADR 0024 §2's order. `applySetAttr(n, sa, now)` sets each time given to its
  value and `touchC(now)`. `SetAttr` passes `time.Now()` taken in its hold of
  `FS.mu` for writing; `truncate` passes the one `now` of its exclusive hold,
  after `touchM(now)` for the size.
- The `OpSetTimes` row of `policy.Unix()`, in `internal/policy/policy.go`:
  `vfs.ErrPerm` unless `rootOrOwner(c, o)` or `Permits(c, o, PermWrite)`. It
  reads nothing else of the request.
- `createEntry`, behind `Create`, `Mkdir` and `Symlink`, applies `sa`'s mode,
  uid and gid, refuses a guard, and reads neither time: `allocInode` sets the
  new inode's atime, mtime and ctime from one `time.Now()`. A symbolic link
  made with no mode gets `0o777`.
- `policy.AccessBits` asks no `OpSetTimes`, for any bit.
- So: a caller who is neither root nor the owner, whose class bits give it
  write permission, may set either time to any value; one whose class bits
  do not is refused with `vfs.ErrPerm`, whether it asked for the server's time
  or its own. On a symbolic link, whose mode is `0o777` unless one was asked
  for, every caller has write permission by the mode.

**What the tests pin today.** ADR 0014 §11 left this row's non-owner half
unpinned as U6: "with `Permits(Caller, Object, PermWrite)` it is allowed
today, and that row is unpinned; without it, it is refused today with
`vfs.ErrPerm`. Only the fact that it is refused is pinned, not the code.
POSIX `futimens` gives [EACCES] for a time set to now without write access,
and [EPERM] for any other time." So, at `7ffcc88`:

- `internal/policy/policy_test.go`'s `unixCases` asks `OpSetTimes` of root and
  the owner (allowed) and, as `refusedOnly`, of three callers without write
  permission (any error);
- `internal/blobfs/setattr_policy_test.go`'s S4 (ADR 0024 §7) requires a root
  `SetAttr` that sets both times to ask exactly two `OpSetTimes`, after
  `OpChgrp`;
- `internal/blobfs/setattr_guard_test.go`'s G5 (ADR 0030 §11) requires
  `sa24Other`'s `{ATime: t1}` of a `0o644` file to fail with anything but
  `vfs.ErrNotSync`, leaving U6 unpinned;
- every other test that sets a time does it as the owner or root, or under a
  policy that allows everything (S5), and passes either way.

**What the standards and Linux say** (*Sources*).

- RFC 1813 §2.5 defines `enum time_how { DONT_CHANGE = 0,
  SET_TO_SERVER_TIME = 1, SET_TO_CLIENT_TIME = 2 }` and the unions
  `set_atime` and `set_mtime`, whose `SET_TO_CLIENT_TIME` arm carries an
  `nfstime3` and whose `default` arm is void: "If set_it has the value
  DONT_CHANGE, the corresponding attribute is unchanged. If it has the value,
  SET_TO_SERVER_TIME, the corresponding attribute is set by the server to its
  local time; no data is provided by the client. Finally, if set_it has the
  value, SET_TO_CLIENT_TIME, the attribute is set to the time passed by the
  client in an nfstime3". §3.3.2 (`SETATTR`) says nothing of who may set a
  time; its errors include `NFS3ERR_PERM` and `NFS3ERR_ACCES`.
- RFC 4506 §4.3: "It is an error to encode as an enum any integer other than
  those that have been given assignments in the enum declaration."
- POSIX (IEEE Std 1003.1-2024), `futimens`: "Only a process with the
  effective user ID equal to the user ID of the file, or with write access to
  the file, or with appropriate privileges may use futimens() or utimensat()
  with a null pointer as the times argument or with both tv_nsec fields set
  to the special value UTIME_NOW. Only a process with the effective user ID
  equal to the user ID of the file or with appropriate privileges may use
  futimens() or utimensat() with a non-null times argument that does not have
  both tv_nsec fields set to UTIME_NOW and does not have both tv_nsec fields
  set to UTIME_OMIT." [EACCES] is the first case refused, "write access is
  denied"; [EPERM] the second. Its RATIONALE says the developers considered,
  and rejected, letting write permission set one time to now and leave the
  other: tying write permission to updating only the access time "did not seem
  appropriate". On a symbolic link named with `AT_SYMLINK_NOFOLLOW`, "the
  access and modification times of the symbolic link are changed".
- Linux, at `v6.6`: `setattr_prepare` in `fs/attr.c` refuses with `-EPERM`,
  unless `inode_owner_or_capable`, any change that carries
  `ATTR_MTIME_SET`, `ATTR_ATIME_SET` or `ATTR_TIMES_SET`; `may_setattr`
  refuses an `ATTR_TOUCH` change, unless `inode_owner_or_capable`, by
  `inode_permission(…, MAY_WRITE)`. The NFS server's
  `svcxdr_decode_sattr3` (`fs/nfsd/nfs3xdr.c`) maps `SET_TO_SERVER_TIME` to
  `ATTR_ATIME` (or `ATTR_MTIME`) alone, `SET_TO_CLIENT_TIME` to that flag
  with `ATTR_ATIME_SET` (or `ATTR_MTIME_SET`), and rejects any other value as
  undecodable. `nfsd_setattr` (`fs/nfsd/vfs.c`) asks write permission, with
  the owner override, only for a change that sets a time and sets no
  `_SET` flag; its comment says a client time must get `EPERM`, not `EACCES`.
  So Linux's server lets a writer set one time to the server's and leave the
  other, where POSIX does not (Assumption 3).

**What this constrains.** The `vfs.SetAttr` struct and the doc comments of
`vfs.FS.SetAttr` and `vfs.FS.Create`, in `internal/vfs/vfs.go`, which this ADR
changes (§1, §6); `internal/policy`'s `Request` and its `OpSetTimes` row
(§2, §5); how `blobfs`'s `SetAttr`, `truncate` and `setAttrRequests` ask and
apply the times (§3, §4); `getSattr` in `internal/nfs/wire.go` (§8); ADR
0014 §5, §6 and §11, ADR 0024 §2, ADR 0029 §2 and ADR 0030 §3, by
cross-reference (§10); and the tests of `internal/policy`, `internal/blobfs`
and `internal/nfs` (§11). Nothing in `internal/fsm`, the bucket's format or
the flags changes. On the wire, a caller who is neither the owner nor root
can no longer choose a file's times, and the server's time is that of the
change itself.

## Decision

### 1. `vfs.SetAttr` says how each time is set

`vfs.SetAttr`'s `ATime` and `MTime` change type, from `*time.Time` to a
value that mirrors RFC 1813's `set_atime` and `set_mtime`:

```go
// TimeHow says what a SetAttr does with one of an object's times. It is RFC
// 1813's time_how (§2.5), whose three values it shares; any other value is
// out of range.
type TimeHow uint32

const (
	// DontChange leaves the time as it is. It is SetTime's zero value.
	DontChange TimeHow = 0

	// SetToServerTime sets the time to the server's clock, as read in the
	// step that applies the call.
	SetToServerTime TimeHow = 1

	// SetToClientTime sets the time to SetTime.Time, a value the caller
	// chose.
	SetToClientTime TimeHow = 2
)

// SetTime is one time a SetAttr may set: RFC 1813's set_atime or set_mtime
// (§2.5). Its zero value sets nothing. Time is the value to set; it is read
// only when How is SetToClientTime, and ignored otherwise.
type SetTime struct {
	How  TimeHow
	Time time.Time
}

type SetAttr struct {
	Mode  *uint32
	UID   *uint32
	GID   *uint32
	Size  *uint64
	ATime SetTime
	MTime SetTime
	Guard *time.Time // as ADR 0030 §1 has it
}
```

`SetAttr`'s comment gains: "ATime and MTime are the object's access and
modification times, each set as its How says."

`vfs.FS.SetAttr`'s doc comment gains two paragraphs, after ADR 0029 §12's
and before ADR 0030 §1's:

> A SetAttr sets a time whose How is SetToClientTime to its Time, and one
> whose How is SetToServerTime to the ctime the same call gives the object,
> which is the server's clock as read in the step that applies sa. If
> sa.ATime.How or sa.MTime.How is out of range it fails with ErrInval and
> applies none of sa; only a mount that takes no changes refuses the call
> first.
>
> The object's owner and root may set either time to any value. Any other
> caller may set the times only by setting both of them to the server's
> time, and only where the object's mode gives it write permission and the
> object is a regular file or a directory. Unless SetAttr refuses the call
> for another reason first, a call by such a caller fails with ErrPerm if it
> sets either time with SetToClientTime, or sets one time and leaves the
> other as it is, whatever the mode; and with ErrAcces if it sets both to the
> server's time where it may not.

and its first sentence, on `ErrFBig`, which ADR 0007 wrote, gains a clause
so that it does not contradict the first of those paragraphs: "If sa.Size is
above MaxFileSize it fails with ErrFBig, whatever the file's current size,
and applies none of sa, unless a mount that takes no changes or a time whose
How is out of range refuses the call first, as said below." The sentence ADR
0024 §2 wrote is unchanged in its words, rewrapped. `vfs.FS.Create`'s doc
comment gains §6's paragraph. No method's signature changes, and nothing
else in `internal/vfs` does.

**So "now" is a request, not a value** (the issue's done-when). A backend is
told that the caller asked for the server's time, and reads the clock itself
(§3); the NFS layer no longer reads it (§8).

**Why a type and not a field beside the pointer** (Assumption 4). A
`bool` beside each pointer, `ATimeNow`, would leave every existing caller
compiling, but makes a state the protocol cannot express, a pointer and the
flag both set, which the contract would then have to refuse. `SetTime` has
one zero value, which sets nothing, and its `How` is the wire's
discriminant, so `getSattr` maps the union arm for arm. The cost is that every
literal that sets a time changes, which is seven literals and two helpers in
three test files, and three functions of code; and that the tree does not
build between this ADR's commit and coder's (§11, *Red run*).

### 2. The `OpSetTimes` row

`policy.Request` gains one field, after `Advisory`:

```go
// Touch marks an OpSetTimes whose call sets both times, the access time
// and the modification time, to the server's current time. It is false for
// every other OpSetTimes: one that sets either time to a value the caller
// gives, and one that sets only one time. Only the OpSetTimes row reads it
// (ADR 0031 §2).
Touch bool
```

The `OpSetTimes` row of `Unix()` becomes, the first line that holds deciding:

1. nil, if root or the owner (`rootOrOwner(c, o)`), whatever `r.Touch`,
   `o.Type` and `o.Mode`;
2. `vfs.ErrPerm`, if `r.Touch` is false;
3. `vfs.ErrAcces`, if `o.Type` is neither `vfs.TypeReg` nor `vfs.TypeDir`
   (§5);
4. nil, if `Permits(c, o, PermWrite)`;
5. `vfs.ErrAcces` otherwise.

The row reads `Op`, `Caller`, `Object` (its `Type`, and through
`rootOrOwner` and `Permits` its `UID`, `GID` and `Mode`) and `Touch`. It does
not read `Advisory`, `Dst`, `UID`, `GID`, `Entry` or `Replaced`, and no other
row reads `Touch`. It allocates nothing and is as pure as every other row.
`vfs.ErrPerm` is `NFS3ERR_PERM` (1) and `vfs.ErrAcces` is `NFS3ERR_ACCES`
(13), which `statusOf` passes to the client unchanged.

**What it gives.**

| Caller | Call sets | Regular file or directory | Any other object |
|---|---|---|---|
| root or the owner | anything | allowed | allowed |
| anyone else | either time to a client's value, or one time only | `ErrPerm` | `ErrPerm` |
| anyone else | both times to the server's | allowed with write permission by the mode, else `ErrAcces` | `ErrAcces` |

**Under ADR 0014 §5's rule for a field added later.** A request that leaves
`Touch` false is an `OpSetTimes` as every request was before the field: one
asking to set a time, which the row cannot assume to be the server's. What
changes for such a request is the row's answer to a caller who is neither
root nor the owner: line 2 refuses it with `vfs.ErrPerm` whatever the mode,
where it was allowed with write permission. That is the issue's done-when.
The zero value is the stricter request, so a request built without the field
fails closed.

**U6 is settled and pinned whole** (§11). Its allowed half, a caller who is
neither root nor the owner with write permission, is now allowed only for a
request marked `Touch` of a regular file or a directory; its refused half,
without write permission, is `vfs.ErrPerm` for an unmarked request and
`vfs.ErrAcces` for a marked one.

**Why "both times to the server's" and not "no time from the client"**
(Assumption 7; *Put to the owner*, 1). POSIX lets write permission do only
what `utimes(NULL)` did, set both times to now, and its rationale rejects
the one-time case outright. A Linux or macOS client's `touch` sends both
times as `SET_TO_SERVER_TIME`, so a writer's `touch` still succeeds. Linux's
server lets a writer set one time alone to the server's; this ADR does not.

**Why `vfs.ErrAcces` for a touch and `vfs.ErrPerm` otherwise**
(Assumption 9). POSIX's two errors, and what each tells a client: a touch is
refused for want of a permission the mode could give, which is what
`NFS3ERR_ACCES` means; a client time is refused for want of ownership, which
no mode cures. Today a touch without write permission answers
`vfs.ErrPerm`; ADR 0014 §11 pinned only that it is refused.

**Why line 1 comes first, and line 2 before line 3.** The owner and root may
set any time on any object, a symbolic link included, as POSIX has it. A
client time is refused for want of ownership whatever the object, so its
answer does not depend on the type.

### 3. Where the server's time is read

`blobfs` reads the clock for a time set to the server's in the hold that
applies `sa`, and uses the one reading that hold already uses for the
ctime:

- without a size, the `now` that `SetAttr` passes to `applySetAttr`, taken
  holding `FS.mu` for writing;
- with a size, the `now` of `truncate`'s exclusive hold, which also sets the
  size change's mtime.

`applySetAttr` sets a time whose `How` is `SetToServerTime` to `now`, and
one whose `How` is `SetToClientTime` to its `Time`, each with `touchC(now)`
as before; it does nothing for `DontChange`. So after a call that sets a
time to the server's, that time is `Equal` to the ctime the call returns:
after a touch, the atime, the mtime and the ctime are one value. `getSattr`
reads no clock (§8).

**Why in the hold** (ADR 0030 §9; Assumption 11). A time read at decoding is
earlier than the change, by as long as the call waits for `FS.mu` or the
commit gate. A `WRITE` that lands in that wait sets the mtime later than the
`SETATTR`'s "now", which the `SETATTR` then applies over it, so the mtime
moves back behind a write it follows. Read in the hold, the server's time is
that of the change, and is never earlier than the change before it. The
atime and the mtime, read once, are also equal, which RFC 1813 does not ask
but a client that compares them may expect. #179 is not made worse: ctime
comes from the same clock as before, and nothing here adds a change that
can leave it unchanged.

### 4. The requests `SetAttr` makes, and the order of errors

ADR 0024 §2's list of requests ends, since this ADR, with one request in
place of its items 5 and 6:

5. `OpSetTimes`, if `sa.ATime.How` or `sa.MTime.How` is not `DontChange`,
   with `Touch` true exactly when both are `SetToServerTime`.

Its `Object` and `Caller` are as for every other request; it is made in both
of `truncate`'s holds, as every request is. A call that sets neither time
asks no `OpSetTimes`. A `Time` given with `DontChange` or `SetToServerTime`
is ignored, and does not make the call set anything.

**Why one request** (Assumption 6). The rule is a property of the pair of
times, not of each: setting the atime to the server's time is allowed or not
according to what the call does with the mtime. Two requests carrying the
same flag would ask the same question twice. One request changes no error a
call gets, since the two had the same verdict. ADR 0024's Assumption 20, that
no earlier request's attribute can change a later request's answer, still
holds: the row also reads the type, which no `SetAttr` changes, and `Touch`,
which is the call's own, and root and the owner pass line 1 whatever the
mode.

**An out-of-range `How` is refused at stage B** (Assumption 10). `SetAttr`
fails with `vfs.ErrInval`, the bare status, if `sa.ATime.How` or
`sa.MTime.How` is not one of the three, after `mutable()` (stage A) and
before anything else: before `truncate`'s size limit, before any lock or
resolve, and so before every request and the guard. It reads the argument
alone. It is a check that the request is well formed, as a name's or a
size's is, which ADR 0018 §2 leaves outside the policy rule, and it comes
before the size limit as a bad name's `ErrInval` comes before `Create`'s
(ADR 0007 §4). Nothing the NFS layer decodes reaches it (§8); it is the
contract's answer to any other caller of `vfs.FS`.

**The order of errors**, ADR 0030 §3's table with this ADR's:

| Call | Stage A | Stage B | Stage C | Stage D | Stage E |
|---|---|---|---|---|---|
| `SetAttr` without a size | `ErrROFS`, or a diverged mount's `ErrStale` | `ErrInval` for a time out of range | `ErrBadHandle`, `ErrStale` | the requests' errors, in ADR 0024 §2's order: `ErrPerm` for the mode, the owner and the group; then the times' `ErrPerm` or `ErrAcces` | `ErrNotSync` |
| `SetAttr` with a size | the same | `ErrInval` for a time out of range, then `ErrFBig` | the same | for the size, `ErrIsDir`, `ErrInval`, `ErrAcces`; then the other attributes' | `ErrNotSync` |

The guard stays at stage E, after every request, as ADR 0030 §3 has it.

### 5. Symbolic links, and every object that is neither a regular file nor a directory

A touch by a caller who is neither root nor the owner is refused with
`vfs.ErrAcces` on such an object, whatever its mode (line 3). Its owner and
root may set its times to any value (line 1), and anyone else's client time
is `vfs.ErrPerm` (line 2), as on any object.

**Why** (Assumption 8; *Put to the owner*, 2). POSIX lets write permission
set both times to now because a writer could move the mtime to now by
writing. Nothing writes a symbolic link: ADR 0029 §1 refuses `Write` and a
size on any object that is not a regular file, `READLINK` asks no permission,
and a link's mode is `0o777` unless its maker asked for another. So write
permission on a link is a grant nothing else honours, and it would let every
caller move every link's ctime and mtime to now. Linux, by contrast, judges a
link's mode as any other's, and lets anyone touch a `0o777` link. The owner's
comment on #100 is answered in both halves: no caller but the owner and root
sets a link's times to any value, and none sets them to now either.

### 6. A creation applies no time

`vfs.FS.Create`'s doc comment gains, after ADR 0028's paragraph:

> Create, Mkdir and Symlink do not apply sa.ATime or sa.MTime, and do not
> fail for anything either holds: the object a call makes has an access,
> modification and change time all equal to the server's clock at its
> making.

That is what `createEntry` does at `7ffcc88`; the contract now says so, and
§11's B5 pins it. **Why no rule is needed** (Assumption 12; *Put to the
owner*, 4): a creation's object is owned by its caller, or, where root asks
for another owner, made by root, so line 1 of §2 would allow every creation
whatever times it asked for. Applying them would be a feature, RFC 1813's
"initial attributes", and not a check, unlike ADR 0028's group, which the
creator may not be a member of. Whether to apply them is left open (*What
this does not decide*).

### 7. `ACCESS` reports nothing new

RFC 1813 §3.3.4's bits name data and directory entries, "ACCESS3_MODIFY:
Rewrite existing file data or modify existing directory entries", not
attributes, and ADR 0027 §1's tables ask no `OpSetTimes` for any bit. So
`policy.AccessBits`, its tables and every answer `ACCESS` gives are as they
were, and ADR 0027 does not change.

### 8. The NFS layer

`getSattr` maps each `time_how` arm to a `vfs.SetTime`:

- `DONT_CHANGE` (0): the zero `SetTime`;
- `SET_TO_SERVER_TIME` (1): `SetTime{How: vfs.SetToServerTime}`, with no
  clock read;
- `SET_TO_CLIENT_TIME` (2): `SetTime{How: vfs.SetToClientTime, Time:
  getTime(r)}`;
- any other value: an error, so that the handler, which already answers any
  error of `getSattr` with `sunrpc.ErrGarbageArgs`, replies `GARBAGE_ARGS`
  (`accept_stat` 4) before any call to the filesystem.

That holds for every procedure that decodes a `sattr3`: `SETATTR`, `CREATE`
(`UNCHECKED` and `GUARDED`), `MKDIR` and `SYMLINK`. `nfs3.go` does not
change: each handler already maps `getSattr`'s error to
`sunrpc.ErrGarbageArgs`. `getTime`, `putTime` and `statusOf` do not change.

**Why `GARBAGE_ARGS`** (Assumption 10; *Put to the owner*, 5). RFC 4506
makes an unassigned enum value an encoding error, so such a `sattr3` cannot
be decoded, and Linux's server rejects it the same way. At `7ffcc88` the
value is taken for `DONT_CHANGE` without consuming the `nfstime3` a client
that meant `SET_TO_CLIENT_TIME` would have sent, so every field after it is
misread; refusing it is the only reading that does not guess.

### 9. The rules: a policy, no machine, no exemption

**Who may set a time is a policy.** It is ADR 0018 §2's case exactly, a
decision whether a caller may do something by who it is and what it holds,
and it stays a row of `internal/policy`, with what the row needs carried on
the `Request` as `OpChown`'s `UID` and `OpChgrp`'s `GID` are. No check of
who may set a time remains outside `f.perm`.

**The range check of `How` is not a policy.** It reads the argument alone,
the same for every caller and every mount state (§4), which ADR 0018 §2 and
ADR 0030 §8 leave outside the rule. Nor is the reading of the clock (§3).

**No state machine.** A time is a value, not a named state, and no
transition is added or changed, so ADR 0018 §5's link adds nothing.
`docs/adr/exemptions.md` does not change: no exemption is granted, restated
or revoked.

### 10. Cross-references, the model and the trace

**ADRs.** Under `docs/adr/README.md`'s rule for a part a later ADR replaces,
each with a `Revised` line, cross-references only, and one sentence:

- **ADR 0014 §5**: the `OpSetTimes` row is §2's, and `Request` gains
  `Touch`, which only that row reads. **§6**: `SetAttr`'s two `OpSetTimes`
  are one, marked `Touch` for a touch, and an out-of-range time is refused at
  stage B. **§11**: U6 is pinned whole, by §2 and §11; no row of the six
  stays unpinned, P4 pins no refusal as a refusal only, and P13 gains
  `Touch`.
- **ADR 0024 §2**: items 5 and 6 of the list of requests are §4's one
  request, and a time is set to the value given or to the hold's `now`.
- **ADR 0029 §2**: its table's "the other attributes' `ErrPerm`" includes,
  since this ADR, the times' `ErrAcces` for a touch.
- **ADR 0030 §3**: its table's stage B and stage D for `SetAttr` are §4's.

ADR 0030 §9, which foresaw this ADR, and ADR 0029's statements that U6 stays
unpinned for #100, are the record and are not revised. `docs/DESIGN.md`'s
section 16 and `docs/adr/README.md`'s index each gain this ADR's row.
`docs/vocabulary.md` gains no entry: no `Op` is added, and `Request`'s
fields are not entries (ADR 0026 §9). Its V3 changes only as the trace's
pass below has it.

**The model.** No TLA+ module models a permission, a time or any refusal of
`SETATTR`, and none is added. `docs/tla/CommitProtocol.tla`'s `Mutate` is
the change itself, under `FS.mu` for writing; a call the policy or the range
check refuses is no step of it (ADR 0028 §9). No `Fixes` member,
configuration or property changes, and no row of `docs/tla/manifest.tsv`
does.

**The trace.** `docs/tla/trace.tsv` names `FS.SetAttr` (row 13, `Mutate`,
`FS.mu (write)`, decided by ADR 0024 §2 and ADR 0030 §2) and `FS.truncate`
(row 18, `Mutate`, `commitGate (read), openFile.mu, FS.mu (write)`, decided
by ADR 0012 §2, ADR 0024 §2 and ADR 0030 §2). Coder's commit edits
`FS.SetAttr`, for §4's range check, and may edit `FS.truncate`; that is ADR
0013 §8's refactor of traced code, so a pass after coder's commit, made by
the architect on the same branch, reads both rows against it. Nothing under
`docs/tla/` changes with this ADR's first commit, which has no commit of
coder's to read. The pass is expected to find both `locks` columns standing,
since the range check runs before any lock and the time is set in the holds
that already perform `Mutate`; to add `ADR 0031 section 3` to both rows'
`decided`, since §3 decides what those holds write for a time set to the
server's; and to move the module's `Checked against` line,
`docs/tla/README.md`'s statement of it and `docs/vocabulary.md` V3's to
coder's commit. Those edits make `bash scripts/tla.sh full` due on the PR
under CLAUDE.md's merge bar; the module's actions do not change, so TLC's
outcome cannot differ from the run that calibrated its rows (Assumption 15).

**The pass after coder's commit** was made on 2026-11-30 against `14542c7`,
read and not run (Assumption 19). It found what the paragraph above
expected, and that coder's commit leaves `FS.truncate`'s own lines as they
were:

- `FS.SetAttr` is declared on `*FS` in `internal/blobfs/fs.go` and keeps its
  `TLA+: docs/tla/CommitProtocol.tla Mutate` line. Its new range check
  follows `mutable()` and comes before it hands a call that sets a size to
  `truncate` and before it takes any lock: it reads `sa` alone, changes
  nothing and returns. Like `createEntry`'s refusal of a guard, which ADR
  0030 §10's pass found the same, it is a refusal before the action and no
  step of `Mutate` (ADR 0028 §9), so the row's `decided` does not name §4
  for it. Otherwise it takes `FS.mu` for writing by `Lock` with a deferred
  `Unlock`, and in that hold resolves the handle, calls `setAttrRequests`,
  then `checkGuard`, and only then `applySetAttr`, passing a `time.Now()`
  read there, and, if anything was applied, `markDirty`. Every return before
  `applySetAttr` leaves the inode as it was. So the row's `locks`, `FS.mu
  (write)`, stands, and its `decided` gains `ADR 0031 section 3`, which
  decides that a time set to the server's is that reading, the hold's own.
- `FS.truncate` keeps its `TLA+:` line, and its body is as ADR 0030 §10's
  pass describes it: it refuses a size above `maxFileSize`;
  holding `FS.mu` for reading, it resolves, calls `setAttrRequests` and then
  `checkGuard`, and on each refusal releases `FS.mu` and returns, before the
  gate; it then takes the commit gate for reading, `getOpen`, the file's
  `openFile.mu` and `FS.mu` for writing, each released by `defer`, and in
  that hold resolves, calls `setAttrRequests` and `checkGuard` again, makes
  the size change, reads `now` once, and calls `touchM(now)`,
  `applySetAttr(n, sa, now)` and `markDirty`. What changes is what the two
  callees do, not where they are called: `setAttrRequests` asks one
  `OpSetTimes` where it asked two, in both holds, and `applySetAttr` sets a
  time to the server's to the `now` it is passed. So the row's `locks`,
  `commitGate (read), openFile.mu, FS.mu (write)`, stands, and its `decided`
  gains `ADR 0031 section 3`, which decides that with a size the server's
  time is that `now`, the one the size change's mtime takes.
- `setAttrRequests`, `applySetAttr`, `setTimeNS` and `validTimeHow` have no
  row and gain none. `setAttrRequests` and `applySetAttr` are called only in
  the holds of `SetAttr` and `truncate` above, as before, and carry no
  `TLA+:` line; `setTimeNS` is a pure function `applySetAttr` calls;
  `validTimeHow` is a pure function `SetAttr` calls before any lock.
- `FS.createEntry`'s row stands: coder's commit does not edit it, and it reads
  neither time, as §6 has it. `allocInode`, which sets a new object's three
  times from one reading, is not edited and has no row.
- `FS.markDirty`'s row stands: the function is untouched, and `SetAttr`'s and
  `truncate`'s calls of it are in their holds of `FS.mu` for writing, as
  before.
- Each of the thirteen functions of `fs.go` that the trace names, `New`,
  `FS.mutable`, `FS.markDirty`, `FS.SetAttr`, `FS.createEntry`,
  `FS.unlink`, `FS.Rename`, `FS.bufferWrite`, `FS.truncate`, `FS.flushAll`,
  `FS.settleAll`, `FS.flushOpen` and `FS.putChunk`, still carries its
  `TLA+:` line directly above its declaration, as ADR 0027 §11's pass
  counted them. ADR 0030 §10's pass counts fourteen, and eleven besides the
  three it read whole; `trace.tsv`'s rows for `fs.go` were the same thirteen
  functions then, since that pass changed two `decided` fields and no row,
  so its count is a miscount in that record, which this ADR does not revise.
- `internal/nfs/wire.go` and `internal/policy/policy.go`, the other two files
  of coder's commit, hold no function the trace names.

So `trace.tsv` changes in two `decided` fields and nowhere else. The
module's `Checked against` line, `docs/tla/README.md`'s statement of it and
`docs/vocabulary.md` V3's moved from `d155970` to `14542c7`. The module
changed in that one line of its header comment and nowhere else, and gained
no `Revised:` line, as it gained none for ADR 0030's pass or the passes
before it. No configuration, no row of `docs/tla/manifest.tsv` and no
property changes, so TLC's outcome cannot differ from the run that
calibrated the forty-five rows. CLAUDE.md's merge bar therefore asks the
session for `bash scripts/tla.sh full` on the PR, unpiped, with
`git status --porcelain` the same before and after it and a last line that
reads `tla.sh: 45 of 45 passed`, if the manifest still has 45 rows when it
runs.

### 11. The test surface

Every name is spelled as in Go. test-author cannot read the non-test files
of `internal/blobfs`, `internal/nfs` or `internal/policy`, so what a test may
use is here, in `internal/vfs/vfs.go`, in the ADRs it cites, or in a
`_test.go` file. The names this ADR adds are `vfs.TimeHow`, `vfs.DontChange`,
`vfs.SetToServerTime`, `vfs.SetToClientTime`, `vfs.SetTime` and
`policy.Request.Touch`; `vfs.SetAttr.ATime` and `MTime` change type.

**`internal/policy`.** In `internal/policy/policy_test.go`, edited, and one
new file, `internal/policy/set_times_test.go` (package `policy_test`), with
helpers of its own prefixed `st31`.

- **T1. The row, exhaustively** (`TestSetTimesRowExhaustively`; §2). For
  every caller of `p2Callers()`, every type of `vfs.TypeReg`, `vfs.TypeDir`,
  `vfs.TypeLnk`, `vfs.TypeFifo` and `vfs.FileType(0)`, every mode of
  `p2Modes()`, `Touch` false and true, and `Advisory` false and true:
  `Unix().Check` of `OpSetTimes` on `{Type, Mode, UID: fileUID, GID:
  fileGID}` is, compared with `==`, an oracle written from §2's five lines,
  using `oraclePermits` for line 4.
- **T2. U6's rows, named** (`TestUnixPinnedRows`'s table, `unixCases`; §2).
  The three `refused` rows become rows pinned by their status, and the
  `refusedOnly` mechanism goes: the `refused` closure, the field
  `refusedOnly`, the field `rule`, the constant `oaU6Rule` and
  `checkUnix`'s case for it. The rows, with a request marked `Touch` named
  "touch OpSetTimes":
  - allowed: `OpSetTimes` by root of `0o000` and of a symlink `0o000`; by the
    owner of `0o000`, of a directory `0o000` and of a symlink `0o777`; touch
    `OpSetTimes` by the owner of a symlink `0o000`, by a primary-group member
    of `0o020`, by a supplementary-group member of a directory `0o020`, and by
    other of `0o002`;
  - `vfs.ErrPerm`: `OpSetTimes` by a primary-group member of `0o757` and of
    `0o777`, by a supplementary-group member of `0o000`, and by other of
    `0o775`, `0o666`, a directory `0o777` and a symlink `0o777`;
  - `vfs.ErrAcces`: touch `OpSetTimes` by a primary-group member of `0o757`,
    of `0o707` and of a symlink `0o777`, by a supplementary-group member of
    `0o000`, and by other of `0o775`, of a symlink `0o777`, of a FIFO `0o666`
    and of a `FileType(0)` `0o777`.

  Each is a regular file unless named otherwise, owned by `fileUID` in
  `fileGID`.
- **T3. `Touch` is read by `OpSetTimes` alone**
  (`TestUnreadFieldsChangeNothing`, edited; §2). A loop flips `Touch` on
  every P4 and P5 request: the answer is unchanged unless the `Op` is
  `OpSetTimes`, and for `OpSetTimes` a request allowed unmarked is allowed
  marked. `sampleRequest` sets `Touch: true` and `sameRequest` compares it
  (P8). `TestUnixRefusesAnUnknownOp` asks each unknown `Op` with `Touch`
  true as well, and still wants `vfs.ErrServerFault`.

The file's header and the doc comments of `unixCase`, `unixCases`,
`checkUnix` and `TestUnixPinnedRows` say that U6 is pinned since this ADR,
and that no case is pinned as a refusal only. `TestConstantsArePinned` does
not change: no `Op` is added.

**`internal/blobfs`.** One new file, `internal/blobfs/set_times_test.go`
(package `blobfs`), with helpers prefixed `st31`, on ADR 0023 §11's harness
as ADR 0024 §7 and ADR 0030 §11 use it: `uc43Setup`, `uc43Go`, `e.newFS`,
`e.newFSWith`, `uc43Config`, `e.root`, `e.create`, `e.mkdir`, `e.symlink`,
`e.write`, `e.sync`, `e.h.records()`, `sa24Setup`, `sa24SetAttr`,
`sa24GetAttr`, `sa24Read`, `sa24Diff`, `sa24Unapplied`, `sa24Times`,
`sa24U32`, `sa24U64`, `sa24Time`, `sa24Other` (`{UID: 502, GID: 30}`),
`testCaller` (`{UID: 501, GID: 20}`), `sp24Root` (`{UID: 0}`),
`sp24Recorder`, `sp24Mount`, `sp24File`, `gd30MaxSize`, `pwCreate`,
`pwMkdir` and `pwSymlink`. Nothing sleeps or polls, nothing runs in
parallel, and `FS.perm` is written only by B4, through `sp24Mount`. In what
follows `srv` is `vfs.SetTime{How: vfs.SetToServerTime}`, `cl(t)` is
`vfs.SetTime{How: vfs.SetToClientTime, Time: t}`, `t1, t2` are
`sa24Times()`, and `stale` is `time.Unix(1, 0)`.

Facts a test may rely on, beside those of ADR 0024 §7 and ADR 0030 §11: a
`Create` with no mode makes a regular file `0o644`, a `Mkdir` a directory
`0o755` and a `Symlink` a link `0o777`, each owned by its caller in its
caller's group; `GetAttr` changes no time; the wall clock does not step
during a test, so a time the server reads during a call is neither before a
`time.Now()` taken before the call nor after one taken after it.

- **B1. A server's time is the change's own ctime**
  (`TestAServerTimeIsTheChangesOwnCtime`; §1, §3). Each case on a fresh
  `sa24Setup` of `f.bin` with 100 bytes; `before` is its `GetAttr`, `t0` a
  `time.Now()` taken just before the call and `tEnd` one just after.
  `testCaller`'s `SetAttr` returns nil, and the attributes it returns, `a`,
  which `GetAttr` then reports too:
  - `{ATime: srv, MTime: srv}`: `a.ATime` and `a.MTime` are `Equal` to
    `a.CTime`, which is neither before `t0` nor after `tEnd`; `FS.dirty` is
    true;
  - `{Size: 10, ATime: srv, MTime: srv}`: the same, and size 10;
  - `{Mode: 0o600, ATime: srv, MTime: srv}`: the same, and mode `0o600`;
  - `{ATime: srv}`: `a.ATime` `Equal` to `a.CTime`, `a.MTime` `Equal` to
    `before.MTime`;
  - `{ATime: cl(t1), MTime: srv}`: `a.ATime` `Equal` to `t1`, `a.MTime`
    `Equal` to `a.CTime`;
  - `{ATime: {How: SetToServerTime, Time: t1}, MTime: {How:
    SetToServerTime, Time: t2}}`: `a.ATime` and `a.MTime` `Equal` to
    `a.CTime`, and neither `Equal` to `t1` or `t2`;
  - `{ATime: {How: DontChange, Time: t1}}`: `sa24Diff(before, a)` is empty
    and `FS.dirty` is false, as for an empty call (ADR 0024 §2).
- **B2. Only the owner or root sets a time the client chooses**
  (`TestOnlyTheOwnerOrRootSetsATimeTheClientChooses`; §2, §5; the issue's
  done-when). On one mount, `testCaller` makes in the root: `rw`, a file with
  100 bytes, then mode `0o666`; `ro`, a file `0o644`; `zero`, a file, then
  mode `0o000`; `d`, a directory, then mode `0o777`; and `ln`, a symlink to
  `rw` with no mode, which the setup requires to report mode `0o777` and
  owner 501. Then a `Sync`. `group` is `vfs.Caller{UID: 503, GID: 20}`. With
  `both` for `{ATime: srv, MTime: srv}` and `chosen` for `{ATime: cl(t1),
  MTime: cl(t2)}`, every refused call is made first, and each returns an error
  for which `errors.Is` holds of the status named, and the zero `vfs.Attr`;
  after each, `sa24Diff` of the object's attributes before and after is
  empty and `FS.dirty` is false:
  - `vfs.ErrPerm`: `sa24Other`'s `chosen` of `rw` (the issue's case), its
    `{MTime: cl(t2)}`, `{ATime: srv}`, `{MTime: srv}` and `{ATime: cl(t1),
    MTime: srv}` of `rw`, its `chosen` of `ro`, `d` and `ln`, and its
    `{Size: 0, ATime: cl(t1), MTime: cl(t2)}` of `rw`, which leaves `rw` at
    100 bytes; `group`'s `chosen` of `rw`; and `sa24Other`'s `{Mode: 0o600,
    ATime: srv, MTime: srv}` of `rw`;
  - `vfs.ErrAcces`: `sa24Other`'s `both` of `ro`, of `zero` and of `ln`;
    `group`'s `both` of `ro`.

  Then the allowed calls, each returning nil with every client time it sets
  `Equal` to its value and every server time `Equal` to the returned ctime:
  `sa24Other`'s `both` of `rw` and of `d`; `group`'s `both` of `rw`;
  `testCaller`'s `chosen` of `ro`, of `zero` and of `ln`, and its `both` of
  `ln`; `sp24Root`'s `chosen` of `rw` and of `ln`; and `sa24Other`'s
  `{Size: 10, ATime: srv, MTime: srv}` of `rw`, which leaves it at 10 bytes.
- **B3. A time out of range is refused before anything but the mount**
  (`TestATimeOutOfRangeIsRefusedBeforeAnythingButTheMount`; §1, §4). On a
  `sa24Setup` of `f.bin` with 100 bytes, each call returns an error for
  which `errors.Is(err, vfs.ErrInval)` holds, and the zero `vfs.Attr`; after
  each `sa24Diff(before, GetAttr)` is empty, `FS.dirty` is false and
  `FS.changes` is the setup's, and after all of them a `Sync` returns nil
  having made no store call since the setup's `Sync`:
  - `testCaller`'s `{ATime: {How: 3}}`; `{MTime: {How: 0xffffffff, Time:
    t1}, Mode: 0o600}`; `{ATime: {How: 3}, MTime: srv}`; `{Size: 0, MTime:
    {How: 3}}`; `{Size: MaxFileSize()+1, ATime: {How: 3}}` (not
    `vfs.ErrFBig`); `{ATime: {How: 3}, Guard: &stale}` (not
    `vfs.ErrNotSync`); and `{ATime: {How: 3}}` of `vfs.Handle{1, 2, 3}` (not
    `vfs.ErrBadHandle`);
  - `sa24Other`'s `{Mode: 0o600, ATime: {How: 3}}` (not `vfs.ErrPerm`).

  Then, on a read-only mount of the same bucket, made as ADR 0030 §11's G5
  makes it (`uc43Config(e.h)` with `ReadOnly` set, through `e.newFSWith`),
  `testCaller`'s `{ATime: {How: 3}}` of `f.bin` returns `vfs.ErrROFS`.
- **B4. `SetAttr` asks one `OpSetTimes`** (`TestSetAttrAsksOneOpSetTimes`;
  §4). On `sp24Mount` with an `sp24Recorder` refusing nothing, `sp24File`
  makes `f.txt`, empty, and `f.bin`, 100 bytes. Each call is `sp24Root`'s,
  returns nil, and asks exactly the requests listed, in order, each with
  `Caller` root and `Object` the file's `{Type, Mode, UID, GID}` as
  `GetAttr` reported it just before the call, and each with `Touch` false
  unless marked:
  - of `f.txt`: `{ATime: srv, MTime: srv}`: `OpSetTimes` marked; `{ATime:
    srv}`, `{MTime: srv}`, `{ATime: cl(t1), MTime: srv}` and `chosen`: one
    `OpSetTimes` each; `{ATime: {How: DontChange, Time: t1}}`: none;
    `{ATime: {How: SetToServerTime, Time: t1}, MTime: {How:
    SetToServerTime, Time: t2}}`: `OpSetTimes` marked; `{Mode: 0o600,
    ATime: srv, MTime: srv}`: `OpChmod`, then `OpSetTimes` marked;
  - of `f.bin`: `{Size: 10, ATime: srv, MTime: srv}`: `OpTruncate`,
    `OpSetTimes` marked, `OpTruncate`, `OpSetTimes` marked.

  And `{ATime: {How: 3}}` of `f.txt` returns `vfs.ErrInval` having asked
  nothing.
- **B5. A creation applies no time** (`TestACreationAppliesNoTime`; §6). On
  a writable mount, `testCaller`'s calls in the root, each returning nil, and
  each object's attributes, as returned and as `GetAttr` reports them, having
  `ATime`, `MTime` and `CTime` pairwise `Equal`, neither before a `t0` taken
  before the call nor after a `tEnd` taken after it, and none `Equal` to `t1`
  or `t2`: `Create(root, "c", chosen, false)`, `Create(root, "x", chosen,
  true)`, `Mkdir(root, "m", chosen)` and `Symlink(root, "s", "c", chosen)`;
  `Create(root, "c2", both, false)`; and `Create(root, "c3", {ATime: {How:
  3}, MTime: {How: 7}}, false)`, `Mkdir(root, "m3", the same)` and
  `Symlink(root, "s3", "c", the same)`, which a creation does not read.

Existing files of `internal/blobfs` that change:

- `setattr_atomic_test.go`: a helper for a client time, `sa24At(t
  time.Time) vfs.SetTime`, and one for the server's, `sa24Now() vfs.SetTime`,
  beside `sa24Time`, which stays for `Guard`; `sa24Describe` spells each of
  the four kinds of `SetTime` (unchanged, server, client with its time, and
  out of range with its number), and a `DontChange` with a zero `Time` not
  at all; `sa24Unapplied` requires a client time `Equal` to its `Time` and a
  server time `Equal` to the attributes' own `CTime`, and reports an
  out-of-range `How` as unapplied; S1's and S2's controls set
  `sa24At(t1)` and `sa24At(t2)`.
- `setattr_guard_test.go`: G1 and G2 set `sa24At(t1)` and `sa24At(t2)`; G5's
  row for `sa24Other`'s time becomes `{ATime: sa24At(t1)}` with
  `vfs.ErrPerm`, and gains `sa24Other`'s `{ATime: sa24Now(), MTime:
  sa24Now()}` of `f` (`0o644`) with `vfs.ErrAcces`, each before the guard;
  the doc comment of G5 says so.
- `setattr_policy_test.go`: S4 (ii) wants `OpChmod`, `OpChown` with UID 7,
  `OpChgrp` with GID 8, and one `OpSetTimes`, not marked; `sp24Want` gains
  `touch`, compared on every request, and `sp24Describe` prints it; S4's and
  S5's literals set `sa24At`; the doc comments say so.
- `policy_wiring_test.go`: the two sentences that say U6 alone stays
  unpinned say that U6 is pinned since this ADR, in `internal/policy` and in
  `set_times_test.go`, and that W4 still has no such row.

The headers that say a file does not rely on U6, in `access_test.go`,
`create_group_test.go`, `owner_access_test.go`, `sticky_test.go` and
`symlink_handle_test.go` of `internal/blobfs`, and `access_test.go`,
`owner_access_test.go` and `sticky_test.go` of `internal/policy`, stay: they
say what each file covers, which is still true.

**`internal/nfs`.** One new file, `internal/nfs/set_times_test.go` (package
`nfs`), with helpers prefixed `stw`, driving the server over TCP with
`startServer`, `dial`, `mountRoot`, `nfsCreate`, `oaSetMode`, `skipWccData`,
`nmfsWantEnd`, `nmfsLookup`, `nmfsProcSetAttr`, `procGetAttr`, `procMkdir`,
`dontChange` and `rpcClient`'s `uid`, `gid` and `callRaw`. It names its own
constants for `SET_TO_SERVER_TIME` (1) and `SET_TO_CLIENT_TIME` (2), and for
`NFS3ERR_PERM` (1), `NFS3ERR_ACCES` (13), `NFS3ERR_NOENT` (2) and
`GARBAGE_ARGS` (4). A `sattr3` that sets times alone is four FALSE booleans,
then each `set_atime`, `set_mtime` as its discriminant and, for 2, two
`uint32`s, seconds and nanoseconds; `SETATTR` follows it with a guard whose
`check` is FALSE.

- **H1. The rule on the wire**
  (`TestNFSOnlyTheOwnerOrRootSetsATimeTheClientChooses`; §2, §8). The owner
  creates `f.bin` and sets its mode to `0o666`; a second client sends uid 502,
  gid 30. Each `SETATTR` answers the status named with one `wcc_data` and
  nothing after, and a refused one leaves `GETATTR`'s three times as they
  were:
  - the second client's `SETATTR` of both times to the client's `(1000, 0)`
    and `(2000, 0)`: 1;
  - its `SETATTR` of the atime to the server's and the mtime `DONT_CHANGE`:
    1;
  - its `SETATTR` of both to the server's: 0, after which `GETATTR` reports
    the atime, the mtime and the ctime equal, seconds and nanoseconds;
  - the owner sets the mode to `0o644`; the second client's `SETATTR` of both
    to the server's: 13;
  - the owner's `SETATTR` of both times to `(1000, 5)` and `(2000, 7)`: 0,
    and `GETATTR` reports exactly those.
- **H2. A time out of range is undecodable**
  (`TestNFSATimeOutOfRangeIsGarbageArgs`; §8). With `callRaw`, at an xid
  from `0x31000001` up, which `call` never reaches: a `SETATTR` of `f.bin`
  whose `set_atime` discriminant is 3, with no data after it, then
  `set_mtime` `DONT_CHANGE` and a guard FALSE, gets a reply that is
  `MSG_ACCEPTED` with `accept_stat` 4 and nothing after it, and `GETATTR`
  reports the mode and times as before; a `MKDIR` in the root of `m` whose
  `sattr3` has the same `set_atime` gets the same reply, and a `LOOKUP` of
  `m` then answers 2. The connection still answers a `GETATTR` after both.

**Red run** (Assumption 13). This ADR's commit changes the type of
`vfs.SetAttr.ATime` and `MTime`, which the non-test code of
`internal/blobfs` and `internal/nfs` uses, so neither package builds on it
until coder's commit; `internal/policy`'s tests name `Request.Touch`, which
coder adds. So no package of this PR has a red run on the branch, and B1 to
B5 and T1 to T3 are first checked against coder's change. H1 and H2 use no
new Go name: their red run is taken on a separate checkout of `7ffcc88` with
only `internal/nfs/set_times_test.go` added, by
`go test -race -run '^TestNFS(OnlyTheOwnerOrRootSetsATimeTheClientChooses|ATimeOutOfRangeIsGarbageArgs)$' ./internal/nfs/`.
There, by this ADR's reading, H1 fails at its first `SETATTR`, which
answers 0, where 1 is wanted, and at its second, also 0; its third answers 0
as wanted, but its atime, mtime and ctime are three readings of the clock and
equal only by chance on a coarse one; its fourth answers 1, where 13 is
wanted; and its fifth passes. H2 fails at both calls, which `7ffcc88` decodes
as `DONT_CHANGE` and answers `accept_stat` 0, the `MKDIR` making `m`.

The session took the red run on a temporary worktree at `7ffcc88` with only
`internal/nfs/set_times_test.go` copied in, by
`go test -race -count=1 -run '^TestNFS(OnlyTheOwnerOrRootSetsATimeTheClientChooses|ATimeOutOfRangeIsGarbageArgs)$' ./internal/nfs/`.
It failed where the reading above said, and nowhere else. As the session
reported it:

- H1 failed at its first `SETATTR`, which answered status 0 where 1 was
  wanted, and after which `GETATTR` showed the client's times, 1000 and 2000,
  applied; at its second, status 0 where 1 was wanted; at its third's check
  that the three times are equal, which answered 0 as wanted but whose atime,
  mtime and ctime differed by microseconds, their nanoseconds reading
  927132000, 927133000 and 927136000; and at its fourth, status 1 where 13
  was wanted. Its fifth passed.
- H2 failed at both calls: the `SETATTR`'s reply had `accept_stat` 0, not 4,
  and so did the `MKDIR`'s, after which a `LOOKUP` of `m` answered 0, not 2.

**After coder's change.** The session ran CLAUDE.md's merge bar on
`14542c7`'s tree, in coder's worktree with test-author's tests copied in,
and then confirmed the branch's files byte-identical to that tree: `gofmt
-l .` printed nothing, and `go vet ./...` and `go test -race -count=1 ./...`
passed. So T1 to T3, B1 to B5, H1, H2 and every test the edits of §11
change pass at `14542c7`. The tests that read the clock, B1, B2, B5, H1 and
H2, then passed 20 consecutive `-race` runs.

**What review found.** `reviewer` reported no findings. test-author's report
had raised three concerns, which `reviewer` judged not to be defects, each
by reading the code:

- B1's and B5's `[t0, tEnd]` windows hold barring a step of the clock,
  since a stored time keeps its nanoseconds: `inode.go` stores `UnixNano()`
  and rebuilds the time with `time.Unix(0, ns)`.
- B5 matches §6 for an `EXCLUSIVE` `CREATE`, which carries no `sattr3`: the
  handler, in `nfs3.go`, reads and discards its 8-byte verifier and passes a
  zero `vfs.SetAttr`.
- H1's equality to the nanosecond is what §3 promises: one `now` sets all
  three times, and the same `putTime` encodes each.

`security-auditor` reported no findings: by its report, no path bypasses
the row, `Touch` cannot be forged, symbolic links are protected, the call
stays atomic and the integer handling is correct. The session paired every
dispatch with `supervisor`, which found nothing but one low-severity
`misreported-work` finding on the audit, whose retry narrowed five searches
to `internal/` while saying it kept the same paths; `cmd/` holds none of the
patterns searched, and the session judged it harmless.

**What only review can show.** That no clock is read for a time outside the
hold that applies it; that the range check is the first thing `SetAttr`
does after `mutable()`; that `getSattr` consumes no `nfstime3` for an arm
that has none; and the doc comments.

### 12. `CHANGES`

One line, for the session to record, with no `BREAKING:`: no running
deployment needs to act, and the owner allows breaking changes before the
first release anyway (*Context*, decision 2).

> A SETATTR from a caller who is neither root nor the owner is now refused with NFS3ERR_PERM if it sets either time to a value the client gives, or sets only one of the two times, even where the caller has write permission, which used to be enough to give a file any times; one that sets both times to the server's time, as touch does, still needs only write permission on a regular file or a directory, and without it is refused with NFS3ERR_ACCES rather than NFS3ERR_PERM, while on a symbolic link it is refused with NFS3ERR_ACCES whatever the link's mode, where before any caller could set the times of a link made with no mode.

This ADR's first commit proposed a line that ended "and without it, or on a
symbolic link, is refused with NFS3ERR_ACCES rather than NFS3ERR_PERM".
Read against `14542c7`, that is wrong for a link: at `7ffcc88` a touch of a
link made with no mode, `0o777`, was allowed to every caller, not refused
with `NFS3ERR_PERM`; and a non-owner's client time on such a link, which the
line's first half covers, was allowed too. The line above says so. It also
says "root nor the owner" rather than "the file's owner nor root", since the
rule covers a directory and a link as well. `SYMLINK` is the only procedure
that makes an object that is neither a regular file nor a directory, since
`MKNOD` is answered as unsupported, so "a symbolic link" is every such object
a client can reach.

Not recorded, by decision rather than doubt (Assumption 16):

- that a `sattr3` whose `time_how` is out of range is answered
  `GARBAGE_ARGS`. RFC 4506 makes such a value unencodable, so no conforming
  client sends one, and no deployment's behaviour changes;
- that the server's time is the change's own ctime. Before, it was read
  while decoding the call, earlier by as long as the call then waited, which
  without a size is a wait for `FS.mu` and in the red run (§11) came to
  microseconds. The difference shows only to a client that compares times
  to the microsecond, or one whose `WRITE` lands in that wait, and neither
  is a behaviour a user or a deployment acts on.

## Assumptions

1. **Accepted on creation**, under the owner's decision 1 of 2026-10-10, as
   ADRs 0015 to 0030 were. The judgement calls are listed under *Put to the
   owner*.
2. **Read, not run.** Every statement about the code is from reading it at
   `7ffcc88` in the main checkout, on the branch `issue100-set-times` with a
   clean tree. No test was run. The issue's text and its comment are as the
   session pasted them; its line numbers were from `8377902`.
3. **The external sources are partly secondhand.** POSIX's `futimens` page
   and Linux's `fs/attr.c`, `fs/nfsd/vfs.c` and `fs/nfsd/nfs3xdr.c` at
   `v6.6` were read through a tool that quotes in short excerpts and
   summarises the rest; RFC 1813 and RFC 4506 were read as text. Whether
   Linux's server sets `ATTR_TOUCH` or `ATTR_TIMES_SET` for a `SETATTR` was
   not seen in the part of `vfs.c` the tool returned; the claim that it lets a
   writer set one time alone to the server's rests on `svcxdr_decode_sattr3`
   setting no `_SET` flag for `SET_TO_SERVER_TIME` and on `nfsd_setattr`
   asking write permission for such a change. That Linux lets any caller
   touch a `0o777` symbolic link (§5) is likewise an inference, from
   `may_setattr` asking `inode_permission`, which was not seen to treat a
   link's mode differently; nothing was run on Linux. No decision rests on
   Linux alone: this ADR departs from it twice (§2, §5).
4. **A type, not a field** (§1). The judgement is that a value that cannot
   hold a contradiction is worth seven test literals, two test helpers, three
   functions and an unbuildable commit between this ADR's and coder's.
5. **`Touch` is a field of `Request`, not a new `Op`** (§2). A new `Op`, an
   `OpTouch` beside `OpSetTimes`, would work as well; the field follows
   `OpChown`'s `UID` and `OpChgrp`'s `GID`, which carry what the call asks
   for, and leaves the `Op` list and P6's unknown `Op`s as they are.
6. **One `OpSetTimes` per call** (§4). Chosen because the rule is a property
   of the pair; it changes S4's expected list.
7. **A touch is both times to the server's** (§2). POSIX's rule, chosen over
   Linux's server's.
8. **Line 3** (§5): write permission counts for a touch only on a regular
   file or a directory. Not asked for by the issue; chosen because nothing
   else honours a link's write permission, and to answer the owner's comment
   whole.
9. **`vfs.ErrAcces` for a refused touch** (§2), POSIX's [EACCES], where
   `7ffcc88` answers `vfs.ErrPerm`.
10. **An out-of-range `How`** (§4, §8): `GARBAGE_ARGS` on the wire, where
    `7ffcc88` takes it for `DONT_CHANGE`; and `vfs.ErrInval` at stage B in
    the contract, before the size limit, the handle and every request, for a
    caller of `vfs.FS` other than the NFS layer. Neither is asked for by the
    issue. The place before `ErrFBig` is a judgement: either order is
    defensible, and this one needs one check, before `SetAttr` hands a call
    with a size to `truncate`.
11. **The server's time is the hold's `now`** (§3), as ADR 0030 §9 suggested.
12. **A creation neither applies nor checks a time** (§6), as at `7ffcc88`;
    the contract now says so.
13. **No red run on the branch but H1's and H2's** (§11), taken on a separate
    checkout. The cost of Assumption 4. The session took it and reported it
    as §11 records, and it failed where this ADR's reading said, including
    at H1's third call, whose three times were three readings of the clock
    a few microseconds apart. That T1 to T3 and B1 to B5 would fail against
    `7ffcc88`'s row and `getSattr` is still a reading, not a run: T1 and T2
    on every caller who is neither root nor the owner with write permission
    and an unmarked request, which `7ffcc88` allows, and on every touch it
    refuses with `vfs.ErrPerm`; B1 on the equalities, which three readings
    of the clock do not give; B2 on `sa24Other`'s `chosen` of `rw`; B4 on
    the two `OpSetTimes`; B3 and B5 on nothing, since `7ffcc88` has no `How`
    to be out of range and applies no time at creation. `reviewer`'s report,
    as the session gave it, says nothing either way on that reading. That
    every test passes at `14542c7`, and the clock-reading ones 20 times in a
    row, is the session's merge bar and its repeated runs, which this ADR
    records and did not make.
14. **Test values.** `t1` and `t2` from `sa24Times`; the modes `0o666`,
    `0o644`, `0o000`, `0o777` and the FIFO; the out-of-range values 3, 7 and
    `0xffffffff`; the wire's `(1000, 0)`, `(2000, 0)`, `(1000, 5)` and
    `(2000, 7)`; the caller `{UID: 503, GID: 20}`; and the xids from
    `0x31000001`. None is a requirement.
15. **The trace pass's outcome was predicted, then made** (§10). This ADR's
    first commit touched nothing under `docs/tla/` and predicted the pass.
    The pass, made against `14542c7`, found what it predicted for the rows
    of `FS.SetAttr` and `FS.truncate`, and found besides that `FS.truncate`'s
    own lines are not edited, its row's `decided` gaining §3 for what its
    callees now do in its hold. How far the pass went is Assumption 19.
16. **`CHANGES`** (§12). One line, no `BREAKING:`, under decision 2. The
    first commit's line was reworded after reading it against `14542c7`,
    for the reason §12 gives. The `GARBAGE_ARGS` answer and the time's
    source are left out, now as a judgement that neither is a change a
    user or a deployment acts on, rather than by CLAUDE.md's rule for an
    uncertain entry; the session may judge otherwise.
17. **`vfs.FS.SetAttr`'s first sentence** gains a clause (§1), so that the
    contract does not say `ErrFBig` where §4 says `ErrInval`. ADR 0007's
    words otherwise stand.
18. **The rule judges the uid a call carries.** AUTH_SYS lets any local user
    claim any uid (ADR 0015), so the rule stops a caller who is honest about
    who it is. That is true of every row, and not this ADR's to change.
19. **How far the pass went** (§10). It was made on 2026-11-30, reading the
    main checkout on the branch `issue100-set-times` at `14542c7` with a
    clean tree; nothing was run. `FS.SetAttr`, `FS.truncate`,
    `FS.createEntry`, `FS.mutable`, `FS.markDirty`, `allocInode`,
    `setAttrRequests`, `applySetAttr`, `setTimeNS` and `validTimeHow` were
    read whole, and so were `getSattr` and `getSetTime` of
    `internal/nfs/wire.go` and the whole of `internal/policy/policy.go`. For
    the other eight functions of `fs.go` the trace names, only that each
    still carries its `TLA+:` line above its declaration was checked. That coder's commit changes no other
    function the trace names, and that `FS.truncate`'s and
    `FS.createEntry`'s lines are as `7ffcc88` has them, rest on the
    session's account: its `git diff --stat 7ffcc88 14542c7 -- internal
    ':(exclude)*_test.go'` lists exactly `internal/blobfs/fs.go`,
    `internal/nfs/wire.go`, `internal/policy/policy.go` and
    `internal/vfs/vfs.go`, the last this ADR's own, so `internal/blobfs/commit.go`
    and the three files of `internal/store` that the trace names are
    untouched; and within `fs.go` it names `SetAttr`, `setAttrRequests`,
    `applySetAttr` and the two new helpers as edited, and `truncate`,
    `createEntry` and `allocInode` as not. That nothing between `d155970`
    and `7ffcc88` changes a function the trace names rests on the session's
    description of `7ffcc88` as #180's merge of ADR 0030's branch, whose
    pass ADR 0030 §10 records against `d155970`; that the branch changed no
    traced function after `d155970` was not checked against the history.

## Put to the owner

The owner confirmed all five, each as recommended, on 2026-11-29: a writer
setting one time alone is refused with `vfs.ErrPerm` (1a); a touch of a
symbolic link by a caller who is neither root nor its owner is refused with
`vfs.ErrAcces` whatever its mode (2a); a touch without write permission is
`vfs.ErrAcces` (3a); a creation applies no time (4a); and a `time_how` out of
range is `GARBAGE_ARGS` (5a). Before that confirmation each was decided as
recommended under decision 1. The alternatives are kept as the record.

1. **A writer setting one time to the server's and leaving the other** (§2).
   (a) Refused, `vfs.ErrPerm`, as POSIX has it — recommended, and decided
   here. (b) Allowed with write permission, as Linux's server has it.
2. **A touch of a symbolic link by a caller who is neither root nor its
   owner** (§5). (a) Refused, `vfs.ErrAcces`, whatever the mode —
   recommended, and decided here. (b) Judged by the link's mode, as Linux
   does, so allowed for every caller on a `0o777` link.
3. **The error for a refused touch** (§2). (a) `vfs.ErrAcces`, as POSIX's
   [EACCES] — recommended, and decided here. (b) `vfs.ErrPerm`, as at
   `7ffcc88`.
4. **Times asked for at creation** (§6). (a) Not applied, as at `7ffcc88`,
   and said in the contract — recommended, and decided here. (b) Applied,
   which §2's rule would always allow.
5. **A `time_how` out of range** (§8). (a) `GARBAGE_ARGS` — recommended, and
   decided here. (b) Taken for `DONT_CHANGE`, as at `7ffcc88`. (c) Decoded
   and refused with `NFS3ERR_INVAL`.

## Alternatives considered

- **A flag beside each pointer** (§1; Assumption 4). Keeps the build; admits
  a contradictory value the contract must refuse.
- **Keep reading the clock in `getSattr`, with a flag that says it did.**
  The flag would distinguish "now", but the time would still be earlier than
  the change and could move the mtime back behind a write (§3).
- **A new `Op` for a touch** (Assumption 5). As good; one more `Op` for a
  question that differs only in a value of the request.
- **Two requests, each with a flag** (§4). Asks one question twice.
- **Linux's server's rule** (*Put to the owner*, 1b). Lets write permission
  move the atime alone, which POSIX's developers rejected.
- **The mode decides on a symbolic link** (*Put to the owner*, 2b). Leaves
  every caller able to touch every link.
- **A policy row for the range check.** It reads no caller and no mount
  state; ADR 0018 §2 leaves such a check outside the rule.

## Consequences

- A caller who is neither the owner nor root can no longer give a file a time
  of its choosing, so a backup or audit tool's trust in mtime is no longer
  betrayed by a group member with write permission. A writer's `touch` still
  works.
- The server's time is the time of the change, and a touch leaves atime,
  mtime and ctime equal.
- `vfs.SetAttr` is now exactly `sattr3`'s shape for times, so the backend that
  replaces `blobfs` (`docs/DESIGN.md` section 14) is told what the client
  asked for, and an NFSv4 server's `settime4`, which has the same two arms,
  maps onto it.
- ADR 0014 §11's six unpinned rows are all pinned.
- The branch has no red run but the wire's, and its intermediate commits do
  not build.

## What this does not decide

- **Applying times asked for at creation** (§6), a feature for its own issue.
- **ctime's resolution** (#179). Unchanged.
- **#101**, where `Write`'s and `truncate`'s checks belong once a wait comes
  between them and the change. `SetAttr`'s requests, `OpSetTimes` included,
  are already asked again in the hold that applies the change (ADR 0024 §2),
  so this ADR adds nothing for #101 to move.
- **FSINFO's `time_delta`**, which RFC 1813 §2.5 points to for time
  granularity. Unchanged.
- **An immutable or append-only file**, which Linux refuses a touch of. No
  such flag exists here.

## Sources

- RFC 1813, *NFS Version 3 Protocol Specification*,
  <https://www.rfc-editor.org/rfc/rfc1813.txt>: §2.5's `time_how`,
  `set_atime`, `set_mtime` and `sattr3`, with the three sentences on their
  arms quoted in *Context*; §2.6's `NFS3ERR_INVAL`; §3.3.2's `SETATTR` and
  its errors, which say nothing of who may set a time; §3.3.4's
  `ACCESS3_MODIFY` and `ACCESS3_EXTEND`.
- RFC 4506, *XDR*, <https://www.rfc-editor.org/rfc/rfc4506.txt>: §4.3's
  sentence on an unassigned enum value, quoted in *Context*.
- POSIX, IEEE Std 1003.1-2024, `futimens`,
  <https://pubs.opengroup.org/onlinepubs/9799919799/functions/futimens.html>:
  the two permission sentences quoted in *Context*, [EACCES] and [EPERM], the
  RATIONALE on the one-time case, and what `AT_SYMLINK_NOFOLLOW` changes
  (read through a quoting tool; Assumption 3).
- Linux, `fs/attr.c` at `v6.6`,
  <https://github.com/torvalds/linux/blob/v6.6/fs/attr.c>: `setattr_prepare`'s
  `-EPERM` for a set time unless owner or capable, and `may_setattr`'s write
  permission for `ATTR_TOUCH` (Assumption 3).
- Linux, `fs/nfsd/nfs3xdr.c` at `v6.6`,
  <https://github.com/torvalds/linux/blob/v6.6/fs/nfsd/nfs3xdr.c>:
  `svcxdr_decode_sattr3`'s flags for each arm and its rejection of any other
  value (Assumption 3).
- Linux, `fs/nfsd/vfs.c` at `v6.6`,
  <https://github.com/torvalds/linux/blob/v6.6/fs/nfsd/vfs.c>:
  `nfsd_setattr`'s `NFSD_MAY_WRITE` for a time set with no `_SET` flag, and
  its comment on `EPERM` (Assumption 3).
