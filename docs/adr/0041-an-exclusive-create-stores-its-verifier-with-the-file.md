# 0041. An EXCLUSIVE create stores its verifier with the file, and a retransmission that presents it gets that file

**Status:** Accepted
**Date:** 2026-12-11
**Revised:** 2026-12-11 — the reviewer found that §5 said `Rename` "changes no
attribute of the file", where `(*FS).Rename` sets the moved file's change time
(`moving.touchC(time.Now())`, `internal/blobfs/fs.go:1212` at `ac04782`). §5 now
says so, and that a matching retransmission's attributes are those `GetAttr`
reports then, which after a `Rename` differ from the first reply's in ctime.
§1's contract, and the doc comment in `internal/vfs/vfs.go` that applies it,
now name the clearing calls directly instead of "the first call that changes
it", which a `Rename` touching ctime also strained, and say that a call
changing only the ctime does not clear the verifier. The decision does not
change: the same calls clear the verifier, and `Rename` still does not.
**Revised:** 2026-12-11 — accepted. Asked, as the session relayed it,
"Accept ADR 0041's assumptions and mark it Accepted?", the owner answered on
2026-12-11 "Accept all": every numbered assumption, 1 to 20, as written, and
the ADR with them. So the status is Accepted; *Assumptions* and its
Assumption 20 say so, and *Context* no longer says that nothing here claims
any approval beyond the owner's decisions of 2026-12-06. No decision moved.
**Revised:** 2026-12-12 — cross-reference only: ADR 0042 is the ADR for #83
that §4 and *What this does not decide* anticipate, and the bullet there now
names it.
**Revised:** 2026-12-12 — cross-reference only: `docs/DESIGN.md` §4 took four
bytes of `inline` for a link count (#14), so `inline` is now 148 bytes and the
inline threshold with it, and §10 gains a sentence saying so. §10's use of
`inline` bytes 0 to 8 is unchanged. Assumption 14's 144 bytes was counted from
152, and stays as the record of that choice.
**Revised:** 2026-12-23 — cross-reference only: `docs/DESIGN.md` §4 took forty more
bytes of `inline`, for a creation time and for the name of a block of attributes (ADR
0065 §13). So `inline` and the inline threshold are now 108 bytes, and §10 says so.
§10's use of `inline` bytes 0 to 8 is unchanged.
**Revised:** 2026-12-29 — cross-reference only: since ADR 0077 §1 a `Create` that gives
an existing file a size applies it itself, and so clears the verifier, as the `SetAttr`
of the NFS layer did. A `Create` with no size still changes nothing. ADR 0077 §5 decides
the `UNCHECKED` create of a symbolic link's name, which now fails with `vfs.ErrExist`.
§3 and *What this does not decide* each gain a sentence saying so. What
`CreateExclusive` does is unchanged.
**Issue:** #7

## Context

Every statement about the code here was checked by reading it at `c471ff6`,
the commit this ADR's branch was cut from. Code is cited by symbol, in
`internal/blobfs/fs.go` unless it says otherwise. Nothing was run.

**What happens now.**

- `(*Server).create`, in `internal/nfs/nfs3.go` (`:298-345`), decodes
  `createhow3`. For `EXCLUSIVE` (`createExclusive = 2`) it reads the eight
  bytes of `createverf3` with `r.Fixed(8)`, discards them, and sets
  `excl = true` (`:313-318`), so the call is answered as a `GUARDED` create of
  a file with no attributes (`:327`). Its comment says so.
- `createEntry` (`:847-941`), which `Create`, `Mkdir` and `Symlink` share,
  holding `FS.mu` for writing, resolves the directory and asks `f.perm`
  `OpAddEntry` on it; then, if the name exists, a non-exclusive `Create` of
  it returns the object it names and anything else returns `vfs.ErrExist`
  (`:880-894`). A new regular file made with no mode gets `0o644` (`:896-905`),
  owner `c.UID` and group `c.GID` when `sa` asks for neither.
- The inode already has the field: `inode.CreateVerf`, JSON `"cv"`
  (`internal/blobfs/inode.go:68-76`), defined by ADR 0038 §1 and §9 as sixteen
  lowercase hexadecimal digits, the eight bytes in wire order, or `""` for
  none; only a regular file may carry one; `decodeSnapshot` refuses any other
  shape (`internal/blobfs/commit.go:1196`). Nothing sets it yet; every build
  of format 2 carries it through a load and a commit unchanged.

**The protocol.** RFC 1813 §3.3.8 (*Sources*): in `EXCLUSIVE` mode the client
sends a verifier and no attributes, because the server may keep the verifier
in the file's metadata. The server stores the verifier in stable storage;
the volatile duplicate request cache is not adequate for it. On a create of
a name that exists, the server compares the stored verifier with the
request's: equal is success, which is how a retransmission whose reply was
lost is answered; different is `NFS3ERR_EXIST`. After a successful exclusive
create the client must send a `SETATTR` to set the file's attributes, and
must not rely on them until then. A server that cannot give exclusive
semantics should answer `NFS3ERR_NOTSUPP`.

**What the duplicate request cache already covers.** ADR 0002 keys its
cache per connection instance, in memory: a retransmission on the same
connection, within the cache's bound, is answered with the cached reply and
never reaches `(*Server).create`. Its *Consequences* name what it does not
cover, deliberately: a duplicate that arrives after a restart, and one that
arrives on a new connection, a reconnect by the same client included. Those
are #7's cases, and a cached reply evicted by other traffic (ADR 0002 §7's
shared budget) is a third.

**What is decided already.** ADR 0038 §9 (Accepted) decides the field, its
encoding, that only a regular file carries it, and that #7 adds no format
version, which is how the owner's "format bumped at most once together with
#7" (2026-12-06) is met. It leaves to #7 "setting the field on an EXCLUSIVE
create, comparing it on a retransmission, clearing it on the first
`SETATTR`, and whether the create is committed before its reply".

**The owner's other decisions that bind this**, of 2026-12-06, as the
session gave them: #83, a namespace change answered before a commit holds
it, is accepted until the redesign and documented by an ADR of its own, not
fixed, with a crash bound of about one commit interval; ADR 0033 records
that this means no ADR may "make every synchronous procedure wait for a
commit". Breaking changes are allowed until v0.1.0, and are still marked
`BREAKING:` in `CHANGES`. Every call this ADR makes past these is numbered
under *Assumptions*, and the owner accepted all of them on 2026-12-11.

**#7's done-when:** a retransmitted EXCLUSIVE create with the same verifier
succeeds; a genuinely conflicting create with a different verifier returns
`EXIST`; the verifier is cleared on the first `SETATTR`.

## Decision

### 1. The interface: `vfs.FS.CreateExclusive`

`vfs.FS`, in `internal/vfs/vfs.go`, gains one method, after `Symlink`, so
that the comment `Create`, `Mkdir` and `Symlink` share stays above the three
of them. Its doc comment is the contract, and reads:

```go
// CreateExclusive is RFC 1813's EXCLUSIVE CREATE (§3.3.8). It makes a
// regular file named name in dir and stores verf with it, or, if name
// already names a regular file that holds verf, answers with that file.
//
// EXCLUSIVE carries no attributes, so CreateExclusive takes none. It
// refuses a call as Create would refuse Create(ctx, c, dir, name,
// SetAttr{}, true), with the same errors in the same order, and asks the
// same permission to add name to dir, before it looks at what name holds:
// a mount that takes no changes, a name that is not valid, a dir that is
// not a directory, and a caller that may not add name to dir each fail the
// call whatever name holds, a file that holds verf included.
//
// If dir does not hold name, CreateExclusive makes the file that Create
// would make given an empty SetAttr, owned by c.UID and c.GID, and stores
// verf with it. If name names a regular file that holds a verifier equal
// to verf, it returns that file's handle and its attributes as GetAttr
// would report them, and changes nothing. If name names anything else, a
// regular file that holds no verifier or another one included, it fails
// with ErrExist and changes nothing. Every eight bytes are a verifier,
// all zeros included.
//
// A file holds the verifier it was made with until the first SetAttr that
// returns nil having set at least one attribute, or the first Write that
// returns nil having written at least one byte, whichever comes first.
// From then on it holds none, and no verifier matches it. No other call
// clears it, a call that changes only the file's ctime included. The
// verifier belongs to the file, not to the name: Rename, which sets the
// file's ctime, neither clears it nor leaves it behind. Create, Mkdir and
// Symlink store none. A method added later that, as SetAttr or Write does,
// sets an attribute of a regular file or writes its contents clears it
// too, and says so.
//
// The verifier is stored in the same change that makes the file, so it
// lasts exactly as long as the file does, across a restart included.
// CreateExclusive does not wait for that change to be made durable.
CreateExclusive(ctx context.Context, c Caller, dir Handle, name string, verf [8]byte) (Handle, Attr, error)
```

Three existing doc comments gain a sentence each, so that the contract of
the clearing calls says what they clear:

- `Create`: *Create serves RFC 1813's UNCHECKED creation, with excl false,
  and GUARDED creation, with excl true, and stores no verifier;
  CreateExclusive serves EXCLUSIVE.* Nothing else in `Create`'s contract
  moves.
- `SetAttr`, as its last paragraph: *A SetAttr that returns nil having set
  at least one attribute also clears any verifier CreateExclusive stored
  with the object. One that sets nothing, a guard alone included, clears
  nothing.*
- `Write`, as its last paragraph: *A Write that returns nil having written
  at least one byte also clears any verifier CreateExclusive stored with
  the file.*

**A new method, not a changed `Create`** (Assumption 1). An `EXCLUSIVE`
create takes no `SetAttr`, where `UNCHECKED` and `GUARDED` take one and no
verifier, so one signature serving all three would carry an argument each
mode must ignore. And at `c471ff6` a search for `.Create(` finds 38 calls,
37 of them in test files; a new method changes none of them. `vfs.FS` is implemented by `blobfs` alone
(`var _ vfs.FS = (*FS)(nil)`, `:283`), so the method is required, not an
optional interface (Assumption 19). Until coder's change lands, the branch
does not build: the interface has a method `*blobfs.FS` lacks.

### 2. What `blobfs` stores and compares

**Where.** The comparison is made in `blobfs`, in `createEntry`'s hold of
`FS.mu` for writing, in the same step that finds the name exists. The NFS
layer cannot make it: between a `Lookup` it made and the `Create` it then
sent, another call could make, change or replace the file (Assumption 2).

**The code.** `createEntry` gains a last parameter, `verf *[8]byte`: `nil`
from `Create`, `Mkdir` and `Symlink`, and non-nil only from
`CreateExclusive`, which is

```go
// CreateExclusive is vfs.FS.CreateExclusive (ADR 0041 §1, §2).
//
// Spec: docs/adr/0041-an-exclusive-create-stores-its-verifier-with-the-file.md §1, §2
func (f *FS) CreateExclusive(ctx context.Context, c vfs.Caller, dir vfs.Handle, name string, verf [8]byte) (vfs.Handle, vfs.Attr, error) {
	return f.createEntry(ctx, c, dir, name, vfs.TypeReg, vfs.SetAttr{}, "", true, &verf)
}
```

With `verf` non-nil, and `cv` = `hex.EncodeToString(verf[:])`, sixteen
lowercase hexadecimal digits, the eight bytes in wire order, as ADR 0038 §1
encodes them:

1. **Before the name is looked at**, everything is as for `Create` with
   `vfs.SetAttr{}` and `excl` true, in the same order: `mutable()`,
   `validName`, the lock, the directory's resolve, and `OpAddEntry` (ADR 0014
   §6's stages A to D). `Create`'s `ErrFBig` and guard refusals cannot apply,
   since `sa` is empty. So a matching retransmission is refused as any
   creation would be (Assumption 7).
2. **The name exists** (`d.Entries[name]` is present). Let `n` be
   `f.inodes[existing]`. If `n` is non-nil, `n.isFile()`, and
   `n.CreateVerf == cv`, return `encodeHandle(n.ID, n.Gen)`,
   `n.attr(f.fsid)` and `nil`, and change nothing: no time is touched and
   `markDirty` is not called. Otherwise return `vfs.ErrExist`, changing
   nothing. So a directory, a symbolic link, a regular file with no
   verifier (`""` never equals sixteen digits) or another one, and an entry
   that names no inode (ADR 0024 §3), all give `vfs.ErrExist`
   (Assumption 10). No owner, size or time is compared (Assumption 3).
3. **The name does not exist.** As for `Create` with `vfs.SetAttr{}`: mode
   `0o644`, owner `c.UID`, group `c.GID`, no `OpChown` or `OpChgrp` asked,
   since `sa` sets neither; then, in the same hold and before it returns,
   `n.CreateVerf = cv` on the inode `allocInode` made. The entry, the
   directory's times and `markDirty` are as for any creation.

With `verf` nil, `createEntry` is exactly as it was.

### 3. What clears the verifier

Clearing is `n.CreateVerf = ""`, made in a hold of `FS.mu` for writing that
already changes the inode and calls `markDirty`, so it adds no hold, no lock
and no dirty mark. It is made at exactly three sites:

| Site | Where in the hold | When |
|---|---|---|
| `SetAttr`, the path without a size | beside `markDirty`, inside `if applySetAttr(n, sa, time.Now())` | the call applied at least one attribute |
| `truncate` (`SetAttr` with a size) | beside `applySetAttr(n, sa, now)` and `markDirty`, after `checkGuard` | always, since a size is an attribute set |
| `bufferWrite` | in the permit branch, beside `n.touchM(now)` and `markDirty` | the verdict allowed the write; `Write` has already returned for zero bytes |

So the verifier is cleared by a `SetAttr` of any kind that applies anything
(mode, owner, group, size, either time) and by a `Write` of at least one byte
that is applied (Assumption 4, Assumption 5). It is **not** cleared by:

- a call refused anywhere, at any stage, since a refused call changes nothing
  (ADR 0024 §1);
- a `SetAttr` that sets nothing, with or without a matching guard, which
  changes nothing (ADR 0024 §1, ADR 0030 §2);
- an empty `Write`;
- a matching `CreateExclusive`, which changes nothing (§2);
- an `UNCHECKED` or `GUARDED` `Create` of the name, which returns the file
  unchanged or refuses; an `UNCHECKED` `CREATE` that carries a size reaches
  `SetAttr` from the NFS layer (`internal/nfs/nfs3.go:335-339`), which
  clears it; since ADR 0077 §1 `Create` applies that size itself, and clears it;
- `Rename`, which moves the file with its verifier (Assumption 6);
- `Lookup`, `Access`, `GetAttr`, `Read`, `ReadDir`, `ReadLink`, `Commit`,
  `Sync`, a flush or a commit.

`Remove` of the file's last name, and a `Rename` onto it, make the inode
gone, and its verifier with it.

### 4. Durability: the create is not committed before its reply

`CreateExclusive` makes its change in memory and returns, as every creation
does; the file and its verifier reach the bucket at the next commit, by the
committer's tick, a `COMMIT`, a stable write or `Close` (Assumption 8).

**Why that meets what the RFC's "stable storage" is for.** The verifier is
on the inode, so the snapshot that holds the file holds its verifier, and no
commit can hold one without the other. After a crash, either:

- the file was committed: it has its verifier, and a retransmission matches;
- or it was not: the name is free, and the retransmission makes the file
  again, with the same verifier, and succeeds.

Either way a retransmission of the create is answered with success, which is
the failure the RFC's requirement exists to prevent ("so that a
retransmitted request is not wrongly failed"). What is left is #83's gap, not
an exclusive-create one: a client told the file exists, whose file a crash
then loses before a commit. That gap is the same for `GUARDED`, `MKDIR` and
every other creation, the owner accepted it until the redesign, and #83's
ADR states it.

**Why not commit first.** A commit writes the whole namespace (README,
*Honest limitations*). `open(O_CREAT|O_EXCL)`, which is what `mkstemp`, lock
files and many editors' saves use, reaches an NFSv3 server as an
`EXCLUSIVE` `CREATE` (Assumption 8), so a synchronous commit would put one
whole-namespace upload behind every such call, and ADR 0033 records that no
ADR is to make the synchronous procedures wait for a commit.

### 5. The reply's attributes

The verifier has its own field, so no attribute is overloaded to hold it
and the attributes a reply carries are the file's own: type regular, mode
`0o644`, owner `c.UID`, group `c.GID`, size 0, link count 1, and access,
modification and change times all equal to the server's clock at its
making. A matching retransmission carries the file's attributes as
`GetAttr` reports them when it is answered, not those of the first reply.
They differ from the first reply's wherever something has since changed the
file without clearing its verifier (§3). `Rename` is such a change: it sets
the moved file's change time to the server's clock (`moving.touchC` in
`(*FS).Rename`), so after a `Rename` of `a` to `b`, a matching
`CreateExclusive` of `b` returns attributes whose ctime differs from the
first reply's. RFC 1813 §3.3.8 tells the client not to rely on the
attributes of an exclusive create's reply until its `SETATTR`, so nothing
is lost by it. Nothing special is done for the window before the client's
`SETATTR` (Assumption 9).

### 6. The NFS layer

`(*Server).create`'s `EXCLUSIVE` branch keeps the verifier:

```go
case createExclusive:
	// The client's verifier is stored with the file, so that a
	// retransmission, on any connection and after a restart, is answered
	// with the file it made (ADR 0041).
	copy(verf[:], r.Fixed(8))
```

with `var verf [8]byte` declared beside `sa`. After the existing `r.Err()`
check, a call whose mode is `createExclusive` calls
`s.fs.CreateExclusive(ctx, c, args.dir, args.name, verf)`; the other two
modes call `s.fs.Create` as now. Everything else is unchanged: `excl` keeps
its meaning for `GUARDED`, the reply's encoding (`NFS3_OK`, the post-op
handle, the post-op attributes, the directory's `wcc_data`; on an error the
status and the directory's `wcc_data`) and `statusOf`'s mapping, so a
matching retransmission is answered exactly as the create it repeats, with
the same handle. A verifier the arguments cut short is `GARBAGE_ARGS`, as
now, through `r.Err()`. `CREATE` stays off the `Idempotent` list, so a
retransmission on the same connection is still answered from the duplicate
request cache (ADR 0002) and reaches `CreateExclusive` only when the cache
does not hold it.

### 7. Concurrency

The comparison, the creation and every clearing are each made in one hold
of `FS.mu` for writing, so they are ordered:

- Two `CreateExclusive` calls of one name with one verifier, at once: the
  first makes the file, and the second matches it; both return `nil` and
  the same handle, and the directory gains one entry.
- With two verifiers: the first makes the file, and the second fails with
  `ErrExist`.
- A clearing call and a retransmission, at once: the retransmission matches
  if it holds `FS.mu` first, and fails with `ErrExist` if it comes second.
  The client that sent it has not yet had a reply to the create, so the
  clearing call came from someone else, and `ErrExist` is the RFC's answer
  for a file that is not as the create left it.

### 8. The state and policy rules

**The state rule: exempted, E15.** `inode.CreateVerf` is a value an inode
holds or does not: it is set only in the hold that makes the inode (§2 step
3) and never on an existing one, and the one event that changes it on an
existing inode, a clearing call (§3), is legal from both "holds one" and
"holds none", leaving "holds none". A table for it would have one event and
two states, refuse nothing and catch nothing, which is ADR 0018 §1's "a flag
with a single rule"; and its shape is already pinned by `decodeSnapshot`
(ADR 0038 §9) and its behaviour by §11's tests. Whether "holds one / holds
none" is a named state or a value with an absent case (ADR 0018 §2) is
arguable, so this ADR does not rest on the argument: it grants **E15**, *the
EXCLUSIVE create verifier*, `inode.CreateVerf` in
`internal/blobfs/inode.go` and its writes in `(*FS).createEntry`,
`(*FS).SetAttr`, `(*FS).truncate` and `(*FS).bufferWrite` in
`internal/blobfs/fs.go`, from the state rule, for those reasons
(Assumption 11). `docs/adr/exemptions.md` gains its row.

**The policy rule does not reach the comparison.** Whether the stored
verifier equals the request's reads nothing of the caller and nothing of the
mount; it says what `name` names, against the namespace, which is ADR 0014
§6's stage E, as `checkGuard` is (ADR 0030 §8). Who may make the call is
asked where every creation asks it, `OpAddEntry` at stage D, before the
comparison. No owner or caller identity is compared (Assumption 12). What a
match gives the caller is the file's handle and attributes, which a `LOOKUP`
of the name gives any caller that may search `dir`, and `OpAddEntry` needs
write and search (`dirAccess(c, o, PermWrite|PermExec)`, in
`internal/policy/policy.go`): so a caller that presents another's verifier
gains nothing a `LOOKUP` would not give it.

**The link does not reach it.** No policy's request or gate reads the
verifier, it records no authority a caller holds (above), and a clearing
only follows a change that the call's own check allowed (ADR 0018 §5). No
transition here is security-relevant.

### 9. TLA+ and the trace

**No spec, row or configuration changes, and `docs/tla/` is not touched**
(Assumption 13). Setting the verifier is part of `createEntry`'s creation,
and clearing it part of the change `SetAttr`, `truncate` and `bufferWrite`
already make, each in a hold `trace.tsv` already gives: `CommitProtocol`'s
`Mutate` and `NfsDurability`'s `Apply` for `FS.createEntry` (rows 15 and
112, by line of `docs/tla/trace.tsv` at `c471ff6`, its header being line 1),
`FS.SetAttr` (14, 111), `FS.bufferWrite` (18, 115) and `FS.truncate` (19,
116), with the locks those rows name. A match changes
nothing, so it is no step of either module. `CreateExclusive` is a wrapper
of `createEntry`, as `Create`, `Mkdir` and `Symlink` are, none of which has a
row or a `TLA+:` line. No function is renamed, so the tripwire
(`internal/blobfs/tla_trace_test.go`) still finds every symbol. As for
ADR 0040 §11, the `Checked against` statements are not moved and the
`decided` columns do not gain this ADR. Should the session want them moved,
that is a pass the architect makes after coder's commit, and the PR then
needs `bash scripts/tla.sh full`.

### 10. The redesign

`docs/DESIGN.md` §4's inode record gets no field of its own for the
verifier, departing from #7's suggestion to reserve eight bytes
(Assumption 14). A file that holds one has never been written or given a
size (§3), so its `size` is 0 and its `inline` area holds no data. While a
regular file's `size` is 0, `inline` bytes 0 to 7 hold its verifier in wire
order and byte 8 is 1; with no verifier, byte 8 is 0. Every change that
makes `size` non-zero is a `Write` or a `SetAttr`, which clears the
verifier in the same step, so the two uses of `inline` never overlap. The
record's layout, the inline threshold of 152 bytes and ADR 0001 do not
change. §4 says so in a paragraph after the one on `change`. Since 2026-12-23
the threshold is 108 bytes, because §4 gives the record a link count, a creation
time and a place for the name of a block of attributes; the verifier's place in
`inline` is as above.

### 11. The test surface

A test may rely on `vfs.FS.CreateExclusive`'s contract (§1), on the `0o644`
mode of §2 step 3, on `inode.CreateVerf` and `decodeSnapshot` (ADR 0038 §9,
§12), and on the test helpers already in package `blobfs`'s test files.
Nothing else here is a test surface: `createEntry`'s new parameter is not.

**What the tests demonstrate**, each through `blobfs.New` over a local
bucket and the `vfs.FS` methods, and the NFS ones over a real connection:

1. **Making.** A `CreateExclusive` of a new name returns `nil`; the
   attributes are a regular file, mode `0o644`, the caller's uid and gid,
   size 0; `Lookup` of the name returns the same handle.
2. **A retransmission matches** (done-when 1). A second `CreateExclusive` of
   the name with the same verifier returns `nil`, the same handle, and
   attributes equal to `GetAttr`'s; and changes nothing: after a `Sync`
   before it, a `Sync` after it leaves the root pointer as it was, and the
   directory's attributes are as they were.
3. **A conflict does not** (done-when 2). With another verifier,
   `vfs.ErrExist`, changing nothing as in 2. The same for a name made by
   `Create` (no verifier), with any verifier, all zeros included; for a
   directory; and for a symbolic link.
4. **The encoding.** After `Sync`, the snapshot's inode for a file made with
   verifier `01 23 45 67 89 ab cd ef` has `"cv":"0123456789abcdef"`; one made
   with eight zero bytes has `"cv":"0000000000000000"` and matches a
   retransmission of eight zero bytes; files made by `Create`, `Mkdir` and
   `Symlink`, and the root, have no `"cv"` key.
5. **`SETATTR` clears it** (done-when 3). For each of: a mode; an owner, by
   root; a group; a size of 0; a size of 10; both times to the server's;
   both times to a client's time, by the owner: the `SetAttr` returns `nil`,
   a retransmission with the verifier then fails with `vfs.ErrExist`, and
   after `Sync` the inode has no `"cv"` key.
6. **What does not clear it.** A `SetAttr` that sets nothing; one with only
   a guard that matches; a refused `SetAttr` (a mode set by a caller who is
   neither owner nor root, `vfs.ErrPerm`; a guard that does not match,
   `vfs.ErrNotSync`); an empty `Write`; a refused `Write` (by a caller the
   mode `0o644` refuses, `vfs.ErrAcces`); `Read`, `Lookup`, `GetAttr`,
   `Access`; a `Sync`; an `UNCHECKED` `Create` of the name with no size; a
   `GUARDED` `Create` of it, which fails with `vfs.ErrExist`: after each, a
   retransmission with the verifier still matches.
7. **`WRITE` clears it.** A `Write` of one byte returns `nil`, and a
   retransmission then fails with `vfs.ErrExist`.
8. **`Rename` and `Remove`.** After `Rename` of `a` to `b`, a
   `CreateExclusive` of `b` with the verifier matches, and one of `a` makes a
   new file with a new handle. After `Remove` of the name, a
   `CreateExclusive` of it with the verifier makes a new file with a handle
   other than the removed one's.
9. **Across a restart.** After `CreateExclusive` and `Sync`, a fresh `New`
   over the same bucket matches a retransmission, returning the first
   mount's handle, and refuses another verifier with `vfs.ErrExist`. Without
   the `Sync`, the fresh mount has no such name, and the retransmission makes
   the file and returns `nil`.
10. **The order of refusals.** On a read-only mount over a bucket holding a
    file with the verifier, a retransmission fails with `vfs.ErrROFS`. An
    invalid name fails with `vfs.ErrInval`, and a name of 256 bytes with
    `vfs.ErrNameTooLong`. A caller without write permission on the
    directory fails with `vfs.ErrAcces` even when the name holds a file with
    that very verifier, changing nothing.
11. **Concurrency** (§7), under `-race`: many `CreateExclusive` calls of one
    name with one verifier all return `nil` and one handle, and the
    directory holds one entry; with distinct verifiers exactly one returns
    `nil` and the rest `vfs.ErrExist`.
12. **A verifier loaded from the bucket.** ADR 0038 §12's V6 bucket, whose
    inode 2, `hello.txt`, holds `"cv":"00000000000000ff"`: a
    `CreateExclusive` of `hello.txt` with verifier `00 00 00 00 00 00 00 ff`
    returns `nil` and inode 2's handle, and with `00 … fe` fails with
    `vfs.ErrExist`.
13. **On the wire.** A `CREATE` with `createhow3` `EXCLUSIVE` (2) and an
    eight-byte verifier returns `NFS3_OK` and a handle; the same `CREATE`
    with a new xid on a second connection returns `NFS3_OK` and the same
    handle; with another verifier on a second connection,
    `NFS3ERR_EXIST` (17); after a `SETATTR` of the mode, the first verifier
    on a third connection, `NFS3ERR_EXIST`.

No existing test changes its expectations: none exercises an `EXCLUSIVE`
create, and `Create`, `Mkdir`, `Symlink`, `SetAttr` and `Write` behave as
they did but for clearing a field nothing else sets.

### 12. Documents

- `internal/vfs/vfs.go`: §1, applied by the architect on this ADR's branch.
- `internal/blobfs/inode.go`: the doc comment on `inode.CreateVerf`, whose
  last sentence says "this build only carries it through a load and a
  commit", is coder's to update, to say that `CreateExclusive` sets it and
  §3's sites clear it, citing this ADR beside ADR 0038.
- `docs/DESIGN.md`: §4 gains §10's paragraph; §16 gains this ADR's row.
- `docs/adr/README.md`: this ADR's index row.
- `docs/adr/exemptions.md`: E15 (§8).
- ADR 0038 gains a `Revised` line, cross-reference only, and one sentence
  in §9 saying this ADR decides what §9 leaves to #7.
- `CHANGES`, applied by the architect, not `BREAKING:`, since nothing on
  disk changes and no deployment need act (Assumption 15):

  ```
  An EXCLUSIVE CREATE stores the client's verifier with the file it makes, so the same create sent again, after a lost reply, on a new connection or after strata restarts, succeeds with that file instead of failing with NFS3ERR_EXIST; a create with another verifier, or one sent after the file has had an attribute set or been written, still fails with NFS3ERR_EXIST.
  ```

- `README.md` does not change: it never listed this limitation, and #83's
  gap, which §4 leaves, is #83's ADR to document.
- `docs/vocabulary.md` does not change: no machine and no TLA+ name is
  added.

## Assumptions

Each is a judgement call past the issue, ADR 0038 §9 and the owner's
decisions in *Context*. **The owner confirmed all twenty, as written, on
2026-12-11**, as the session relayed it ("Accept all"), so none of them is
any longer awaiting confirmation.

1. **A new method, `CreateExclusive`**, rather than a verifier parameter on
   `Create` or a `createhow3`-shaped argument (§1). It keeps `Create` and its
   37 calls in test files unchanged, and gives `EXCLUSIVE` no `SetAttr` to
   ignore.
2. **The comparison is in `blobfs`, in `createEntry`'s hold** (§2), not in
   the NFS layer, which could only compare against a `Lookup` made in
   another hold.
3. **A match is the name, a regular file, and an equal stored verifier,
   and nothing else** (§2 step 2): no owner, size or time comparison. Linux's
   `nfsd` also requires the size to be 0 (*Sources*), since it keeps the
   verifier in the times; here a `Write` or a size clears the verifier
   (Assumption 4), so a size check would never decide anything.
4. **A `Write` of at least one byte clears the verifier**, beyond #7's
   "first `SETATTR`" (§3). A file someone has written is not the empty file
   the create made, and Linux's `nfsd` refuses a match on it too, by its
   size and its times. The creator's client cannot have written it before
   its create's reply, so the only file this refuses is one changed by
   another caller.
5. **Only a `SetAttr` that sets at least one attribute clears it** (§3). One
   that sets nothing changes nothing (ADR 0024 §1), and clearing would be a
   change. RFC 1813 says only "SETATTR"; a client's `SETATTR` after an
   exclusive create sets at least the mode in practice (Assumption 9).
6. **`Rename` does not clear it** (§3). The verifier is the file's, and a
   retransmission names the old name, which `Rename` has freed, so it makes
   a new file there. Clearing on `Rename` would decide nothing a test or a
   client could see except for a create naming the new name, which only a
   colliding verifier would send.
7. **A matching retransmission is refused as any creation would be first**
   (§2 step 1): by a read-only or diverged mount, an invalid name, and a
   caller that may not add the name, though the match itself would change
   nothing. The order is ADR 0014 §6's and ADR 0007 §4's, and a client whose
   permission was revoked between its create and the retransmission gets
   `NFS3ERR_ACCES` for a create that succeeded.
8. **No commit before the reply** (§4). The owner accepted #83 until the
   redesign, and the verifier travels with the file, so a crash cannot
   leave one without the other. That `open(O_CREAT|O_EXCL)` reaches the
   server as an `EXCLUSIVE` `CREATE` was not checked against a client's
   source or a trace.
9. **The attributes are the file's own**, with today's `0o644` (§5), not a
   mode of 0 or `0o600` until the client's `SETATTR`. The window exposes an
   empty file, which only a `Write` or `SETATTR` would change, and either
   clears the verifier; and a client that never sends the `SETATTR` keeps a
   usable file. That clients send a mode in their `SETATTR` was not checked.
10. **An entry that names no inode gives `ErrExist`** (§2 step 2), as a
    `GUARDED` create of it does today (ADR 0024 §3).
11. **E15 rather than a machine** (§8), and an exemption rather than a
    ruling that the field is a value outside the state rule's reach.
12. **No caller identity is compared on a match** (§8). The verifier is the
    client's, and what a match discloses a `LOOKUP` already gives.
13. **No TLA+ change and no trace pass** (§9), as ADR 0040 §11 did for
    `putChunk`.
14. **The redesign keeps the verifier in `inline` while the file is empty**
    (§10), not in eight bytes of its own, which #7 suggested and which would
    shrink the inline threshold to 144 bytes for a value most files never
    hold, and would revise ADR 0001. It depends on Assumption 4: if a
    `Write` did not clear the verifier, a file could hold data and a
    verifier at once. The presence byte keeps the all-zero verifier
    distinct from none, as ADR 0038 §1 does in format 2.
15. **The `CHANGES` line, and not `BREAKING:`** (§12). Format 2 already
    carries `"cv"`, so a bucket this build writes mounts under every format-2
    build, which carries the field unchanged (ADR 0038 §9).
16. **No log record** for a match, a refusal by a different verifier, or a
    clearing. Each is an ordinary answer to a client, and a record per
    `mkstemp` would be noise.
17. **Every eight bytes are a verifier, all zeros included** (§1). RFC 1813
    reserves no value; ADR 0038 §1 already stores zero as distinct from none.
18. **Concurrent creates with one verifier all succeed with one handle**
    (§7). Each but the first is indistinguishable from a retransmission.
19. **`CreateExclusive` is required of every `vfs.FS`**, not an optional
    interface whose absence the NFS layer would answer `NFS3ERR_NOTSUPP`
    (§1). There is one backend, and the redesign's must implement it too
    (§10).
20. **Status Proposed**, until the owner confirms these and the code and
    tests land. The code (`ac04782`) and its tests (`5a9687c`, `2f767ae`)
    landed on this ADR's branch, and the owner accepted the ADR, with every
    assumption here, on 2026-12-11; it is Accepted since.

## Alternatives considered

- **A verifier parameter on `Create`**, or a `createhow3`-shaped argument.
  Assumption 1.
- **Compare in the NFS layer** with a `Lookup` and a `GetAttr`. Racy, and
  the stored verifier is not an attribute `vfs` reports. Assumption 2.
- **Keep the verifier in the times**, as Linux's `nfsd` does and RFC 1813
  allows. It needs no field, but makes `atime` and `mtime` wrong until the
  `SETATTR`, and cannot tell an equal time from a verifier. The field exists
  (ADR 0038 §9).
- **Commit before the reply.** One whole-namespace upload per exclusive
  create, against the owner's decision on #83, for a guarantee the
  verifier's atomicity with the file already gives. §4.
- **Answer `NFS3ERR_NOTSUPP`**, as RFC 1813 allows a server without
  exclusive semantics. Clients would then fall back to `GUARDED`, which is
  today's behaviour and #7's defect.
- **Clear only on `SETATTR`**, the issue's words. A file another caller has
  written would then match. Assumption 4.
- **Compare the caller's uid with the file's owner on a match.** It would
  bring the comparison under the policy rule for no protection.
  Assumption 12.
- **Eight bytes of their own in the redesign's record.** Assumption 14.
- **A two-state machine for the verifier.** Assumption 11.

## Consequences

- An exclusive create survives a lost reply on a new connection, an
  eviction from the duplicate request cache, and a restart, which is what
  `EXCLUSIVE` exists for; `mkstemp` and `O_EXCL` lock files over the mount
  no longer fail spuriously after a retransmission.
- A file made by `CREATE EXCLUSIVE` carries `"cv"` in the snapshot until it
  is first changed: 24 bytes of JSON before gzip, `,"cv":"` and sixteen
  digits and a quote, per such file.
- `vfs.FS` has one more method, which the redesign's backend implements too.
- The branch does not build between this ADR and coder's change.
- #83's gap applies to exclusive creates as to every creation, and is no
  wider for them.

## What this does not decide

- **#83**, a namespace change answered before a commit holds it. Its ADR
  should name `CREATE EXCLUSIVE` among the creations its gap covers, with
  §4's argument that a crash cannot separate the file from its verifier. ADR
  0042 §1 does.
- **NFSv4's `EXCLUSIVE4` and `EXCLUSIVE4_1`**, which carry a verifier, and
  for `EXCLUSIVE4_1` attributes too. `docs/nfsv4-assessment.md` is not
  changed.
- **An `UNCHECKED` create of a name that names a symbolic link**, which
  `createEntry` answers with the link's handle (`:880-891`). It predates
  this ADR, and `CreateExclusive` does not reach it. ADR 0077 §5 decides it:
  `vfs.ErrExist`.
- **Logging or metrics** for exclusive creates.

## Sources

- RFC 1813, *NFS Version 3 Protocol Specification*, §3.3.8,
  <https://www.rfc-editor.org/rfc/rfc1813#section-3.3.8>, fetched
  2026-12-11 through a tool that returns a condensed reading rather than the
  full text, so what follows is that reading, checked against the quotations
  ADR 0038's *Sources* took from the same section: `EXCLUSIVE` carries a
  `createverf3` and no attributes, since the server may use the file's
  metadata to store the verifier; the server must store the verifier in
  stable storage, and the volatile duplicate request cache is not adequate
  for it; on a create of an existing name it compares the stored verifier
  with the request's, a match being success and a mismatch `NFS3ERR_EXIST`;
  after a successful exclusive create the client must send a `SETATTR` and
  should not rely on the attributes until then; a server that cannot support
  exclusive semantics should answer `NFS3ERR_NOTSUPP`. Taken for *Context*,
  §4, §5 and the alternatives.
- Linux `fs/nfsd/vfs.c`, `do_nfsd_create`, as mirrored at
  <https://stuff.mit.edu/afs/sipb/contrib/linux/fs/nfsd/vfs.c>, fetched
  2026-12-11; a mirror of unknown version, so secondhand. The verifier's two
  32-bit words are stored in the new file's `mtime` and `atime` seconds,
  with their high bits cleared, and an existing file matches an
  `NFS3_CREATE_EXCLUSIVE` only if its `i_mtime.tv_sec` and `i_atime.tv_sec`
  equal them and its `i_size` is 0; otherwise the create falls through to
  `nfserr_exist`. Taken for Assumptions 3 and 4 and the alternatives; no
  decision here copies it.
- ADR 0002, *Consequences*, for what the duplicate request cache does not
  cover; ADR 0038 §1 and §9 for the field.
