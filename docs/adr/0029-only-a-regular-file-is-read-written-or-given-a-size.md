# 0029. Only a regular file is read, written or given a size: a symbolic link's handle is refused, and ACCESS still reports its mode

**Status:** Accepted
**Date:** 2026-11-28
**Revised:** 2026-11-28 — the same day, before merge, after test-author's
commit `fb3422c` and coder's commit `35002e6`, read and not run. No rule
moved, and no test changes. The rest is record, one change outside this
ADR, and a second that the session's second brief of that day asked for. By
the session's brief the owner decided on 2026-11-28 four of the six
calls this ADR put to the owner, each as recommended, and the session
decided the other two: that nothing repairs or reports a symlink an earlier
build changed, and that the `CHANGES` line takes no `BREAKING:`. *Context*,
which gains decision 5, the section that was *For the owner* and is now
*Put to the owner, and decided*, and Assumptions 1, 6, 7, 8, 11, 13 and 15
say so, and §3 to §5, §12 and *Alternatives considered* name the section by
its new heading. One of the owner's four is that `vfs.FS`'s doc comments
say the rule. So `internal/vfs/vfs.go` gains §12's three paragraphs, word
for word, in the doc comments of `SetAttr`, `Read` and `Write`, and nothing
else in that file changes: no declaration, signature, type or exported
name. §12, Assumption 13, which is rewritten, *Consequences* and the entry
under *What this does not decide* say so, and *Context*'s *What this
constrains*, which said that no non-test code of `internal/vfs` changes, is
corrected in place. By the session's second brief of that day, the row that
section 16 of `docs/DESIGN.md` has for this ADR now says that the ADR adds
this to the `vfs.FS` contract, as the rows for ADR 0007, ADR 0017, ADR 0024
and ADR 0028 say of theirs. That the row changes in this PR is the
session's call, and not the owner's (Assumption 13). §1 records what coder
chose where it left room: line 2 is a statement of its own in `fileAccess`
(Assumption 22, which is new).
§9 records the red run the session took, and says more of it for N8 and N9,
whose lines named the first failure only. It settles the nine points
test-author's report raised, each as the committed test has it, in what it
says of N4 to N7 and N9 and in its facts, which gain one, and it names what
the two new test files use beyond the names given (Assumption 23, which is
new; Assumption 19, which now says what four test headers say of U3 and
leaves them). §9's list of what only review can show gains one item, for
the change to `vfs.go`. §10's pass is made: no function `docs/tla/trace.tsv`
names changed, so no row and no `Checked against` line moves, nothing under
`docs/tla/` changes, no `tla.sh full` is due, and `docs/vocabulary.md` does
not change (Assumption 14, and Assumption 24, which is new and says how far
the pass went). *Context*, §5, §11, Assumption 2 and *What this does not
decide* cite the issues the session filed from the proposals made with this
ADR, #171 to #174, its comment on #100 and its correction on #69. §12's
`CHANGES` line is revised in two places, and was not yet recorded
(Assumption 15). §1's rule, rows and table, §2's order, what §3 to §8
decide, every assertion of every test and what a client sees are unchanged.
**Revised:** 2026-11-29, after merge, for #175. No rule moves and no test
changes. §8's second bullet gains the storage and budget exposure it left
out, as checked against the code; §5 gains what a client makes of a stale
size, which *Context* now points to; Assumption 25 is new, and *Sources*
gains what was fetched for it.
**Revised:** 2026-11-29 — cross-reference only, for ADR 0031, which decides
#100 and replaces two cells of §2's table, in the row of a `SetAttr` with a
size: stage D, whose "other attributes' `ErrPerm`" since ADR 0031 §2 and §4
include the times' `ErrAcces` for a call that sets both to the server's time
where the caller may not, a symbolic link among them; and stage B, which
since ADR 0031 §4 begins with `ErrInval` for a time out of range. §2 gains a sentence
saying so. The three file rows, every other cell and every test this ADR
pins are unchanged.
**Revised:** 2026-12-08 — cross-reference only: ADR 0038 decided #31. §9's
facts apply ADR 0024 §7's recipe, whose last step ADR 0038 §12 replaces: the
re-encoded snapshot goes under a key of the same epoch and nonce with its own
digest, the root pointer is rewritten to name it, and the old object is
deleted, since a mount now refuses a snapshot that does not hash to its key.
The sizes the recipe sets, and every test that uses it, are unchanged.
**Revised:** 2026-12-18 — cross-reference only: `vfs.FS`'s doc comments now
state, for every backend, the permission rules for changing a directory and for
`Access`, where Assumption 13 says that they state none. An item of *What this
does not decide* said the same, and is corrected. The other questions listed
there stay open, what a `Create` that is not exclusive answers for a name that is
not a regular file among them. The text of Assumption 13 stays as the record,
and nothing else changes.
**Revised:** 2026-12-29 — cross-reference only: ADR 0077 §5 decides what a `Create`
that is not exclusive answers for a name that is not a regular file:
`vfs.ErrExist`, and never the symlink's handle. So the third way in of §2 is
closed before the size is looked at. `internal/blobfs` keeps the old answer until
it is removed (ADR 0077 §7), and N9 with it. §2 gains a sentence. The rows and
all else are unchanged.
**Issue:** #69

## Context

**The owner's decisions.** Four, as ADR 0014, ADR 0018 and ADR 0027 record
them: the first two in the owner's words, the third in the wording the owner
approved, and the fourth as the session reported it; and a fifth, which the
session's brief for the pass of 2026-11-28 gave, with two decisions of the
session's own beside it. Nothing here claims any approval beyond the five.

1. On 2026-10-10: "Otherwise, follow architect's and your own
   recommendations." So this ADR is Accepted on creation, as ADRs 0015 to
   0028 were, and its design is the architect's (Assumption 1). *Put to the
   owner, and decided* lists the judgement calls an owner is most likely to
   weigh differently, each with its alternatives and with who decided it.
2. Also on 2026-10-10: "We don't have any clients yet so any breaking changes
   are allowed until release." By the brief, a change a client can see still
   gets a `CHANGES` line, prefixed `BREAKING:` only where a running
   deployment must act (§12; Assumption 15). Whether this one is breaking
   was Assumption 15's judgement, until the session decided it (decision 5).
3. On 2026-10-22, the rules CLAUDE.md carries under "State machines and
   policies", which ADR 0018 records: a decision about whether a caller may
   do something is a pure policy in `internal/policy`, not an inline
   condition, and only an ADR exempts code from that.
4. On 2026-11-23, by the session's report, which ADR 0027 records (its
   *Context*, decision 4) and a comment on #69 repeats: an object that is
   neither a regular file nor a directory keeps the `ACCESS` bits it has
   "until #69". This ADR is where that interim ends. §3 keeps the bits, as
   the architect's recommendation, and this ADR put it to the owner again,
   since "until #69" decided nothing past this point. The owner has since
   decided it (decision 5).
5. On 2026-11-28, by the session's brief for the pass after coder's commit,
   which gave each answer as the option this ADR recommended and not in the
   owner's words: the owner answered four of the six calls this ADR put to
   the owner, each as recommended. A `READ` of an object that is neither a
   regular file nor a directory is refused too (§1). `ACCESS` keeps the
   mode's verdict for such an object (§3), so the interim of decision 4 ends
   by becoming permanent. `READLINK` asks no policy (§4). And `vfs.FS`'s doc
   comments state the rule (§12): the brief has §12's paragraphs added to
   `internal/vfs/vfs.go`, in comment lines only, keeping to the line ADR
   0026 drew, the contract and not which row decides it, and consistent
   with the paragraph ADR 0028 added above `Create`. The other two calls the
   session decided, on the architect's recommendation: nothing repairs or
   reports a symlink an earlier build changed (§5), and the `CHANGES` line
   takes no `BREAKING:` (§12; Assumption 15). The brief gives those two as
   the session's own and not as the owner's. All six were the architect's
   judgement until then. The brief says nothing of any other assumption
   here, and each of those stays the architect's.

**The defect.** #69, "SETATTR with a size, and WRITE, accept a symlink's
handle", as the session gave its text (Assumption 2). "`truncate` (reached
from `SetAttr` when `sa.Size` is set) and `Write` refuse only directories
(`ErrIsDir`). Neither checks for a symlink." "RFC 1813 expects WRITE and a
size change to apply to regular files only. For other types, servers
typically answer `NFS3ERR_INVAL`." Its consequences: a symlink "can be grown
up to `MaxFileSize`", and "then holds up to 2^20 chunk references like a
large file"; and ADR 0007 §6's "regular-files-only filter is therefore
untested: this defect is the only way to put a non-regular inode above the
limit". It was "Found by reading the code; not reproduced by a test." Its
done-when:

- "`SetAttr` with a size, and `Write`, on a symlink (and any other
  non-regular, non-directory inode) fail with an error `architect` chooses
  (probably `ErrInval` → `NFS3ERR_INVAL`), before anything is changed."
- "Clean-room tests cover both calls on a symlink."
- "ADR 0007's mount-warning filter gets a test, if a reachable way to put a
  non-regular inode above the limit remains."

A comment on the issue, of 2026-11-23, adds that `ACCESS` asks the same rows
since ADR 0027, so that a change to them for a symlink changes what `ACCESS`
reports for it, and gives the one constraint ADR 0027 §6 found: a macOS
client's `readlink(2)` needs `ACCESS` to grant the symlink READ.

**What the code has.** Every statement about the code here was checked by
reading it at `939f2b2`, the commit this ADR's branch was cut from, which is
`origin/main` just after #170 was merged. Nothing was run (Assumption 2).
Code is cited by symbol.

- `policy.Unix()`'s `Check`, in `internal/policy/policy.go`, answers `OpRead`
  with `fileAccess(c, o, PermRead, r.Advisory)`, and `OpWrite` and
  `OpTruncate` with `fileAccess(c, o, PermWrite, r.Advisory)`. `fileAccess`
  returns `vfs.ErrIsDir` for a directory; nil if `Permits`; nil, for a
  request that is not advisory, for a regular file's owner, and for a read of
  a regular file by a caller with execute; and `vfs.ErrAcces` otherwise. So
  an object that is neither a regular file nor a directory is judged by
  `Permits` alone, and is allowed all three wherever its mode gives the
  permission.
- `createEntry`, in `internal/blobfs/fs.go`, gives a symlink the mode
  `0o777` unless a mode is asked for, stores its target in `inode.Target`,
  and sets `inode.Size` to the target's length. A symlink has no chunk list.
  So every caller has, by the mode, read, write and execute permission on
  every symlink made with no mode.
- `ReadLink` returns `inode.Target` for a symlink and `vfs.ErrInval` for
  anything else. It takes no `vfs.Caller` and asks no policy. Nothing writes
  `inode.Target` after `createEntry`.
- `Write` calls `mutable()`; returns `(0, vfs.FileSync, nil)` for an empty
  write; refuses an offset at or past `maxFileSize` with `vfs.ErrFBig` and
  clamps a write that crosses it; then, holding `FS.mu` for reading,
  resolves the handle and asks `OpWrite`; then waits on the budget, calls
  `getOpen` and `bufferWrite`, and syncs a stable write. `bufferWrite`
  copies the bytes into the file's dirty chunks and, in its tail block,
  raises `inode.Size` to the write's end if that is larger and sets the
  times. A later flush stores the chunks and puts them in `inode.Chunks`.
- `SetAttr` with a size calls `mutable()` and then `truncate`, which refuses
  a size above `maxFileSize`; asks every request `sa` needs, `OpTruncate`
  first, holding `FS.mu` for reading; takes the commit gate, `getOpen`, the
  file's `openFile.mu` and `FS.mu` for writing; asks again; and then sets
  `inode.Size`, appending one hole reference a chunk when the size grows
  (ADR 0024 §2; ADR 0007 §4).
- `Read` resolves the handle and asks `OpRead`, in `readable`, and answers
  from `inode.Size`, the chunk list and the file's dirty buffers. An index
  past the end of the chunk list reads as zeros.
- So, at `939f2b2`, of a symlink whose target is 14 bytes long: a `READ`
  returns 14 zero bytes; a `WRITE` of 3 bytes at offset 100 leaves it with a
  size of 103 and, after a flush, one stored chunk; a `SETATTR` of size 0
  leaves it with a size of 0; and after each `READLINK` still returns the
  14-byte target.
- `internal/nfs`'s `read`, `write` and `setattr` handlers pass the status
  through `statusOf`, which passes a `vfs.Status` unchanged. Its `create`
  handler applies an UNCHECKED create's size with a `SetAttr` once `Create`
  has returned, and drops that call's error (ADR 0007, Assumption 9); and
  `createEntry` answers a `Create` that is not exclusive, of a name that
  exists and is not a directory, with that object's handle, a symlink's
  included.
- `New` logs ADR 0007 §6's record when at least one inode for which
  `isFile()` holds has a size above the limit.
- `internal/vfs/vfs.go` has `ErrInval Status = 22`, and says nothing of the
  type of object `Read`, `Write` or `SetAttr` is for. `Cloner.CloneRange`'s
  comment already has `ErrInval` report "a handle that is not a regular
  file".
- `internal/sunrpc` bounds one RPC record at `maxRecord`, 8 MiB.

**Where the issue's account and the code differ.** The issue says that a
symlink's "content is the target", and that writing to it "changes the bytes
that `READLINK` and lookups through it return". It does not: `READLINK`
returns `inode.Target`, which no `WRITE` and no size change touches, and a
client resolves a path through a link from what `READLINK` returns. What
the two calls change is the symlink's size, which `GETATTR` then reports as
something other than the target's length, its times, and the file data they
give it, which a `READ` of its handle returns and which costs chunk
references in every snapshot. The defect is real and the done-when stands;
the damage is to the attributes and to storage, not to where the link
points, as far as this server goes; §5 gives the one client found to read a
link's size when it reads the link. The session may want to correct the issue's text (Assumption 2). By
its brief for the pass of 2026-11-28 it has posted the correction on #69.

**What RFC 1813 says** (*Sources*).

- §3.3.6, of `READ`'s argument `file`: "The file handle of the file from
  which data is to be read. This must identify a file system object of type,
  NF3REG." Its ERRORS: NFS3ERR_IO, NFS3ERR_NXIO, NFS3ERR_ACCES,
  NFS3ERR_INVAL, NFS3ERR_STALE, NFS3ERR_BADHANDLE, NFS3ERR_SERVERFAULT.
- §3.3.7, of `WRITE`'s argument `file`: "The file handle for the file to
  which data is to be written. This must identify a file system object of
  type, NF3REG." Its ERRORS: NFS3ERR_IO, NFS3ERR_ACCES, NFS3ERR_FBIG,
  NFS3ERR_DQUOT, NFS3ERR_NOSPC, NFS3ERR_ROFS, NFS3ERR_INVAL, NFS3ERR_STALE,
  NFS3ERR_BADHANDLE, NFS3ERR_SERVERFAULT.
- §3.3.2, of `SETATTR`: "The new_attributes.size field is used to request
  changes to the size of a file." It does not say which types of object a
  size may be set on. Its ERRORS include NFS3ERR_INVAL, and its
  IMPLEMENTATION gives that status to requests a server cannot honour: "The
  error, NFS3ERR_INVAL, may be returned if the server can not store a uid or
  gid in its own representation of uids or gids, respectively."
- §2.6, of `NFS3ERR_INVAL`: "Invalid argument or unsupported argument for an
  operation. Two examples are attempting a READLINK on an object other than
  a symbolic link or attempting to SETATTR a time field on a server that
  does not support this operation." Of `NFS3ERR_ISDIR`: "Is a directory. The
  caller specified a directory in a non-directory operation." None of the
  three procedures lists `NFS3ERR_ISDIR`, which this server answers for a
  directory, as Linux's does.
- §3.3.5, of `READLINK`'s argument: "The file handle for a symbolic link
  (file system object of type NF3LNK)."

**How Linux's server answers**, `fs/nfsd` at the tag `v6.6` (*Sources*).

- `nfsd_mode_check`, which `fh_verify` calls before `nfsd_permission`,
  compares the object's type with the type the procedure asks for, and for
  NFSv3 ends: `if (requested == S_IFDIR)` `return nfserr_notdir;`
  `if (mode == S_IFDIR)` `return nfserr_isdir;` `return nfserr_inval;`. So a
  wrong type is answered before any permission is looked at, a directory
  with `nfserr_isdir` and anything else with `nfserr_inval`.
- `nfsd_read` and `nfsd_write` call `nfsd_file_acquire_gc`, and
  `nfsd_file_do_acquire` verifies the handle with
  `fh_verify(rqstp, fhp, S_IFREG, may_flags|NFSD_MAY_OWNER_OVERRIDE)`.
  `nfsd_setattr`, for a request that sets a size, sets `ftype = S_IFREG;`
  and calls `fh_verify(rqstp, fhp, ftype, accmode)`. So all three are
  refused on a symlink with `NFS3ERR_INVAL`.
- `nfsd_readlink` verifies with `fh_verify(rqstp, fhp, S_IFLNK,
  NFSD_MAY_NOP)`: the type, and no permission.
- `nfsd_access` answers an object that is neither a regular file nor a
  directory from `nfs3_anyaccess`, which maps READ, EXECUTE, MODIFY and
  EXTEND by the mode (ADR 0027, *Context* and *Sources*). So Linux's server
  refuses the three calls on a symlink and still reports its permissions by
  its mode.

**What Apple's client asks of a symlink** (*Sources*; Assumption 17).

- XNU's `readlink` authorizes `KAUTH_VNODE_READ_DATA` on the symlink, which
  Apple's NFS client turns into an `ACCESS` for READ, answering `EACCES`
  when it is not granted (ADR 0027 §6 and *Sources*).
- `nfs_vnop_access`, in a block marked `/* common */` that follows its
  directory and file branches and so covers every object, asks MODIFY for
  three more actions:
  `KAUTH_VNODE_WRITE_ATTRIBUTES | KAUTH_VNODE_WRITE_EXTATTRIBUTES |
  KAUTH_VNODE_WRITE_SECURITY`, and again for `KAUTH_VNODE_CHANGE_OWNER`.
- XNU's `vnode_authattr` requires `KAUTH_VNODE_WRITE_ATTRIBUTES` of a caller
  who sets an object's times and is its owner or root, and
  `KAUTH_VNODE_WRITE_SECURITY` of one who sets its mode and is not the
  superuser. `vnode_authorize_opaque` hands the authorization of every type
  but a device, a socket and a FIFO to the filesystem's `VNOP_ACCESS`.

So, as read, a macOS client asks the server for READ before it reads a
symlink, and for MODIFY before it sets a symlink's times, mode or owner,
which is what restoring a link from an archive does.

**What the ADRs left to #69.** ADR 0007 bounds the two calls on a symlink as
on a file and leaves their acceptance open. ADR 0014 §11 leaves the row U3
unpinned: "`OpRead`, `OpWrite` or `OpTruncate` on an `Object` whose `Type` is
neither `vfs.TypeReg` nor `vfs.TypeDir`, symlinks included (#69)". ADR 0024
§2 notes that "a symlink's handle is still accepted with a size". ADR 0025
§1 gives such an object neither of its two departures, pins U3 as a refusal
only where `Permits` refuses, and assumes that #69's fix "allows a symlink
nothing that is refused today". ADR 0027 §6 pins such an object's `ACCESS`
bits as they are, does not claim §2's first law for it, and names two things
that bind this ADR; its *What this does not decide* adds "whether `READLINK`
should ask a policy". ADR 0026 and ADR 0028 list #69 among what they leave
out. §11 settles each.

**What this constrains.** Three rows of `policy.Unix()`, in
`internal/policy/policy.go`, and through them what `Read`, `Write` and a
`SetAttr` that sets a size answer for an object that is not a regular file;
the doc comments of those three methods of `vfs.FS`, in
`internal/vfs/vfs.go`, which state the rule since the pass of 2026-11-28
(§12; Assumption 13); ADR 0007, ADR 0014, ADR 0024, ADR 0025 and ADR 0027,
by cross-reference; and the tests of `internal/policy`, `internal/blobfs`
and `internal/nfs`. No non-test code of `internal/blobfs` or `internal/nfs`
changes (§2), no declaration, signature, type or exported name of
`internal/vfs` does, and nothing in the bucket or the flags. Until that pass
this paragraph said that no non-test code of `internal/vfs` changes, with
§12's words proposed and not made. On the wire, `READ`, `WRITE` and a
`SETATTR` that sets a size answer `NFS3ERR_INVAL` in the cases §1 gives, and
nothing else changes.

## Decision

### 1. The rule

**A read, a write and a size change are for a regular file.** A call's
request for `OpRead`, `OpWrite` or `OpTruncate` on an object that is neither
a regular file nor a directory is refused with `vfs.ErrInval`, before any
permission is looked at. A directory is still refused with `vfs.ErrIsDir`.
An advisory request, which only `ACCESS` makes, is answered as before (§3).

**The rows.** `Unix().Check` answers `OpRead`, `OpWrite` and `OpTruncate` as
below, in place of ADR 0027 §2's rows for them, which replaced ADR 0025 §1's.
The terms are ADR 0014 §5's and ADR 0025 §1's: *root* is `c.UID == 0`, *the
owner* is `c.UID == o.UID`, *a directory* is `Type == vfs.TypeDir`, and *a
regular file* is `Type == vfs.TypeReg`. Every other `Type`, valid or not, is
*neither*: `vfs.TypeLnk`, `vfs.TypeBlk`, `vfs.TypeChr`, `vfs.TypeSock`,
`vfs.TypeFifo`, 0, and any value above 7. *Advisory* is ADR 0027 §2's mark.
Each row is read from the top, and the first line whose condition holds
gives the answer.

- `OpRead`:
  1. `vfs.ErrIsDir`, if `Object` is a directory;
  2. `vfs.ErrInval`, if the request is not advisory and `Object` is not a
     regular file;
  3. nil, if `Permits(Caller, Object, PermRead)`;
  4. nil, if the request is not advisory, `Object` is a regular file and the
     caller is its owner;
  5. nil, if the request is not advisory, `Object` is a regular file and
     `Permits(Caller, Object, PermExec)`;
  6. `vfs.ErrAcces` otherwise.
- `OpWrite` and `OpTruncate`:
  1. `vfs.ErrIsDir`, if `Object` is a directory;
  2. `vfs.ErrInval`, if the request is not advisory and `Object` is not a
     regular file;
  3. nil, if `Permits(Caller, Object, PermWrite)`;
  4. nil, if the request is not advisory, `Object` is a regular file and the
     caller is its owner;
  5. `vfs.ErrAcces` otherwise.

Line 2 of each row is new, and nothing else is. Read by the mark:

- *A request that is not advisory*, which is every request a call makes: a
  directory is `vfs.ErrIsDir`; anything else that is not a regular file is
  `vfs.ErrInval`, for every caller, root included; and a regular file is
  answered by ADR 0025 §1's lines, as before.
- *An advisory request*: a directory is `vfs.ErrIsDir`, and anything else is
  nil if `Permits` gives the row's permission and `vfs.ErrAcces` otherwise,
  whatever its type. That is ADR 0027 §2, unchanged.

The rows read `Op`, `Caller`, `Object` and `Advisory`, and nothing else; line
2 reads `Object.Type` and `Advisory` alone. Each refusal is the bare
`vfs.Status`. Everything else in ADR 0014 §5, ADR 0025 §1, ADR 0026 §1 and
ADR 0027 §2 stands as written: `InGroup`, `Permits`, `AccessBits`, the
`OpExecute` row, every other row, purity, `All` and `Func`. No name is added
to `internal/policy`, and none to `internal/vfs`.

The rows' form in the code is coder's: the helper behind them may take the
line as one more condition, or be split. Three doc comments are pinned in
substance. The helper's lists the lines above. `Check`'s says that the three
file rows are this ADR's since line 2. And `Request.Advisory`'s, which ADR
0027 §2 pins, also says that a file row does not refuse an advisory request
for an object that is neither a regular file nor a directory, whose mode
`ACCESS` still reports (§3). The package comment's `Spec:` line gains this
ADR's §1 and §3.

**What coder's commit chose**, recorded against `35002e6` where the
paragraph above left room (Assumptions 22 and 24):

- Line 2 is a statement of its own in `fileAccess`, the helper behind the
  three rows: `if !advisory && o.Type != vfs.TypeReg { return vfs.ErrInval }`,
  on three lines, after the directory's `vfs.ErrIsDir` and before the first
  call of `Permits`. It is the one change to the file's code. Coming after
  line 1's return, `o.Type != vfs.TypeReg` is every type that is neither,
  the values no operation makes included, and names no list of types
  (Assumption 20).
- The helper is not split and keeps its signature,
  `func fileAccess(c vfs.Caller, o Object, want Perm, advisory bool) error`.
  `Check`'s cases for `OpRead` and for `OpWrite` and `OpTruncate` call it as
  they did, and are still the only code that reads `Request.Advisory`. No
  name is added, exported or not.
- The condition over lines 4 and 5, `!advisory && o.Type == vfs.TypeReg`,
  is as it was. Past line 2 its second half holds of every request that is
  not advisory, so it decides nothing that line 2 has not decided. It is
  kept, so that the two departures still state ADR 0025 §1's own condition
  and do not rest on line 2 standing above them.
- The doc comments are the three this section pins, and the `Spec:` line.
  `fileAccess`'s lists the lines as the `OpRead` row numbers them, with the
  fifth a read's alone, so that the last line of the `OpWrite` and
  `OpTruncate` row is its sixth; it gives line 2's reason and what `blobfs`
  relies on it for, and says which lines an advisory request skips and why.
  Where it numbered ADR 0025 §1's lines it numbers these, so "Lines 3 and
  4" is "Lines 4 and 5", and its "(§2)" is "(ADR 0025 §2)". `Check`'s says
  that the three file rows are this ADR's since their second line and ADR
  0025 §1's past it. `Request.Advisory`'s says that a file row does not
  refuse an advisory request for an object that is neither, whose mode
  `ACCESS` still reports. The `Spec:` line gains this ADR's §1 and §3.
- No other line of `internal/policy/policy.go` changed, and no other
  non-test file did, by the session's diff (§10).

For a symlink owned by `501:20`, with every answer the same for `OpRead`,
`OpWrite` and `OpTruncate`:

| Mode | Caller | A call's request | An advisory request | A call's, at `939f2b2` |
|---|---|---|---|---|
| `0o777` | anyone | `ErrInval` | nil | nil |
| `0o700` | uid 501, the owner | `ErrInval` | nil | nil |
| `0o700` | `502:30`, or `503:20` | `ErrInval` | `ErrAcces` | `ErrAcces` |
| `0o000` | uid 501 | `ErrInval` | `ErrAcces` | `ErrAcces` |
| any | uid 0, root | `ErrInval` | nil | nil |

The advisory column is what it was at `939f2b2`.

**Why `vfs.ErrInval`** (Assumption 3). It is `NFS3ERR_INVAL`, which all
three procedures list, and which RFC 1813 §2.6 defines by the mirror image
of this case: "attempting a READLINK on an object other than a symbolic
link". `ReadLink` here already answers a handle that is not a symlink with
it, and Linux's server answers these three calls on a symlink with it.

**Why the type comes before the permission** (Assumption 5). Every type
check of `Unix()` comes first in its row (ADR 0014 §11's P5), and Linux's
server checks the type before the permission. So a caller the mode refuses
is told the true reason, which no change of mode or owner would cure.

### 2. Where the rows are asked, and the order of errors

**No line of `internal/blobfs` changes.** `Read`, `Write` and a `SetAttr`
that sets a size already ask these three rows, at stage D, where ADR 0014
§6 and ADR 0024 §2 place them, and return the policy's refusal unchanged.
So the rule arrives through the requests they make:

- `Write` asks `OpWrite` once, holding `FS.mu` for reading, after it has
  resolved the handle and before the budget's wait, `getOpen` and
  `bufferWrite`.
- A `SetAttr` that sets a size asks `OpTruncate` first of its requests, in
  `truncate`'s pre-check, holding `FS.mu` for reading, before the commit
  gate and `getOpen`; and again in the hold that would apply the change
  (ADR 0024 §2). An object's type never changes, so a request refused for
  its type is refused in the pre-check.
- `Read` asks `OpRead` at its step 1, holding `FS.mu` for reading, before it
  reads the size. An object that is not a regular file is refused there, so
  its step 2 is never reached for one.

**The order of errors** is ADR 0007 §4's and ADR 0014 §6's, with
`vfs.ErrInval` joining the errors of stage D:

| Call | Stage A | Stage B | Stage C | Stage D |
|---|---|---|---|---|
| `Write` | `ErrROFS`, or a diverged mount's `ErrStale` | `ErrFBig` | `ErrBadHandle`, `ErrStale` | `ErrIsDir`, `ErrInval`, `ErrAcces` |
| `SetAttr` with a size | the same | `ErrFBig` | the same | for the size, `ErrIsDir`, `ErrInval`, `ErrAcces`; then the other attributes' `ErrPerm` |
| `Read` | none | none | `ErrBadHandle`, `ErrStale` | `ErrIsDir`, `ErrInval`, `ErrAcces` |

Since ADR 0031 §4, a `SetAttr`'s stage B begins with `ErrInval` for a time
whose `How` is out of range, and its other attributes' errors at stage D
include the times' `ErrAcces`.

So, of a symlink's handle:

- on a read-only mount a `Write` and a `SetAttr` with a size answer
  `vfs.ErrROFS`, and on a diverged one `vfs.ErrStale`, as every change does;
  a `Read` has no stage A and answers `vfs.ErrInval` on any mount;
- a `Write` of at least one byte at or past `MaxFileSize`, and a size above
  it, answer `vfs.ErrFBig`, since that check reads the arguments alone and
  comes before the handle is resolved (ADR 0007 §4, Assumption 7);
- a `Write` of no bytes returns `(0, vfs.FileSync, nil)` after stage A,
  whatever its handle names, as before (ADR 0007 §4; Assumption 9);
- a handle whose symlink has been removed answers `vfs.ErrStale`;
- a `SetAttr` that sets a size and other attributes answers `vfs.ErrInval`,
  whatever the other attributes would answer, and applies none of them
  (ADR 0024 §2);
- a `SetAttr` that sets no size is as it was: a symlink's mode, owner, group
  and times are set by the rows that decide them.

**What a refused call leaves.** Nothing changed. A refused `Write` has not
waited on the budget or charged it, has made no `FS.open` entry, buffered
nothing, changed no size and no time, marked nothing dirty and, for a stable
write, synced nothing. A refused `SetAttr` has taken no commit gate, made no
`FS.open` entry and applied nothing (ADR 0024 §2). `FS.dirty` and
`FS.changes` are as they were, and the next `Sync`, with nothing else dirty,
makes no store call. So, from this build on, an inode that is not a regular
file has no `FS.open` entry, no dirty buffer and no pending trim, and its
size and chunk list are what they were when it was made or loaded.

**The three ways in.** The rule closes each at the same request:

- a `SETATTR` that sets a size, and a `WRITE`, which the issue names;
- an UNCHECKED `CREATE` that carries a size and names a symlink that exists.
  `Create` returns the symlink's handle, and the `create` handler's `SetAttr`
  of the size is now refused. The handler drops that error, as it drops
  every error of that call (ADR 0007, Assumption 9), so the reply is still
  `NFS3_OK` with the symlink's handle, and the symlink is as it was. Since ADR
  0077 §5 such a `CREATE` gets `NFS3ERR_EXIST`.

**On the wire.** A refused `WRITE` answers status 22 and `WRITE3resfail`,
one `wcc_data`; a refused `SETATTR`, 22 and `SETATTR3resfail`, one
`wcc_data`; and a refused `READ`, 22 and `READ3resfail`, one `post_op_attr`.
Each reply ends there.

### 3. `ACCESS` reports the mode of an object that is neither

**`ACCESS` answers such an object as before.** `AccessBits` is unchanged. It
asks the second table of ADR 0027 §1, each request marked `Advisory`, and an
advisory request to the three rows is answered by the mode whatever the
object's type (§1). So an object that is neither a regular file nor a
directory is granted READ with read, MODIFY and EXTEND with write on a mount
that takes changes, EXECUTE with execute, and never LOOKUP or DELETE, by its
caller's class of the mode bits: the bits ADR 0027 §6 pinned, and its X1
still pins.

For a symlink owned by `501:20`, on a mount that takes changes:

| Mode | The owner | `503:20`, in the group | `502:30` | Root |
|---|---|---|---|---|
| `0o777`, which a symlink has unless one is asked for | R M E X | R M E X | R M E X | R M E X |
| `0o700` | R M E X | nothing | nothing | R M E X |
| `0o000` | nothing | nothing | nothing | R M E |

On a mount that takes none, M and E are withheld (ADR 0027 §4). A symlink's
mode is whatever was asked for when it was made (ADR 0028 §6) or set since,
so the answer is not always the first row's.

**What the bits speak for.** Not this server's `Read` and `Write`, which it
refuses such an object. They speak for what a client does with the object by
other means, by the client's own rules:

- READ on a symlink, for reading the link. XNU authorizes `readlink` with
  it, and a server that withheld it would stop `readlink(2)` on a macOS
  client, while `READLINK` itself asks no policy here (ADR 0027 §6).
- MODIFY on a symlink, for a change of its attributes. Apple's client asks
  it before a process sets any object's times, mode, owner or extended
  attributes, and a server that withheld it would, as read, have that client
  refuse to set a symlink's times or mode (*Context*). The `SETATTR` that
  follows is still decided by `OpSetTimes`, `OpChmod`, `OpChown` and
  `OpChgrp`.
- Any bit on a device, a socket or a FIFO, for the client's own open of an
  endpoint on its own machine. This server makes none.

**Why keep them** (Assumption 7; *Put to the owner, and decided*, 2).

1. Two bits are in use, READ and MODIFY, each by a client's ordinary
   operation on a symlink, and the server cannot tell which use a client
   puts a bit to.
2. The mode's verdict is what the client would compute from the attributes
   it holds, so the answer adds no permission and removes none.
3. Linux's server gives the same pair of answers: `NFS3ERR_INVAL` to the
   three calls, and the mode's bits to `ACCESS`, from `nfs3_anyaccess`.
4. Withholding EXTEND or EXECUTE alone would be a rule with no evidence
   behind it. Nothing was found that asks either of a symlink, and nothing
   that would be protected by refusing it.

**So for such an object an advisory request and a call's differ, by
design.** ADR 0027 §2's first law, that an advisory request only narrows,
is claimed for a regular file and a directory, and stays there for good. For
an object that is neither it is false since this ADR: an advisory `OpRead`,
`OpWrite` or `OpTruncate` is allowed wherever the mode allows it, and the
same request unmarked is always refused. ADR 0027 anticipated exactly this
(its §6 and Assumption 24). Its §8 stands: S2 is claimed for a regular file
and a directory, and S5 gives such an object S1 and nothing more.

**The mount gate is kept** for these objects, as ADR 0027 §6 has it.

### 4. `READLINK` asks no policy

`ReadLink` stays as it is: it resolves the handle, answers `vfs.ErrInval`
for an object that is not a symlink, and returns the target to whoever asks.
This settles what ADR 0027 left open (Assumption 8; *Put to the owner, and
decided*, 3).

1. `vfs.FS.ReadLink` takes no `vfs.Caller`, so a policy has no caller to
   judge. Giving it one is a change to the contract every backend
   implements, for a check no client was found to need.
2. Linux's server checks the type and no permission (*Context*), and POSIX
   leaves a symbolic link's mode bits unspecified (ADR 0028, *Context*).
3. A client that does honour a symlink's mode, as macOS does, asks `ACCESS`
   first and is told the mode's answer (§3).

The cost: a symlink's mode binds only a client that asks. A caller that
sends `READLINK` itself reads a link of mode `0o000`, as it reads everything
by claiming uid 0 (ADR 0015 §8).

### 5. A symlink an earlier build changed

Builds before this ADR accepted both calls, so a bucket can hold a symlink
whose size is not its target's length, with a chunk list of up to 2^20
references. Such a symlink:

- is mounted, and `READLINK` returns its target, which no earlier build
  changed;
- reports the size and the space used that the earlier call left;
- answers `NFS3ERR_INVAL` to `READ`, `WRITE` and a `SETATTR` that sets a
  size, whatever size is asked for, the target's length included, so its
  size cannot be put right through the mount;
- can have its other attributes set, and be renamed and removed. Removing it
  and making it again gives a symlink whose size is its target's length and
  which has no chunk list.

**What a client makes of the stale size** (Assumption 25). This server's
`READLINK` never reads the size, and Linux's client takes a target's length
from the reply alone. Apple's does too, unless the reply fills the buffer it
reads a link into, which it asks for at `NFS_MAXPATHLEN` bytes, 1024. Then
it keeps the first `n_size` bytes, `n_size` being the size the server last
reported, if that is nonzero and smaller than the buffer, and one byte less
than the buffer otherwise. So a macOS client shows such a link's target cut
to its stale size where the target is at least as long as that buffer and
an earlier build set the size to a nonzero value below it; the same target
on a link no build changed is cut to one byte less than the buffer, and a
shorter target is shown whole, whatever the size. Only there does the stale
size reach where a client resolves the link. It bears on #171, and changes
nothing here.

Nothing repairs it and nothing reports it (Assumption 11; *Put to the
owner, and decided*, 4). ADR 0017 §5 and ADR 0024 §3 declined to repair at
load what an earlier build left, a read-only mount could not commit a repair
(ADR 0011 §4), and ADR 0007 §6's record, which the owner approved as that
section has it, counts regular files only. By the owner's words there are
no clients yet (*Context*, decision 2), and the defect was found by reading,
so no such symlink is known to exist. By the session's brief of 2026-11-28
the session decided that it stays so (*Context*, decision 5), and filed
#171, which holds such a link's wrong size and chunk list and that nothing
reports it.

### 6. ADR 0007's record, and its filter

**No call of this build puts an inode that is not a regular file above the
limit.** Three statements write `inode.Size`, read at `939f2b2`:

- `createEntry` gives a symlink the length of its target. Over NFS a target
  is at most one RPC record, 8 MiB, and `MaxFileSize` is at least 2^32
  (ADR 0007 §1).
- `bufferWrite`'s tail block and `truncate` are reached only past `OpWrite`
  and `OpTruncate`, which now refuse every object that is not a regular
  file. `inode.Type` is written once, when the inode is made, and a handle
  names one inode by number and generation, so nothing between a check and
  the change can make the object another type.

And `inode.Chunks` is written by `truncate` and by a flush of an `FS.open`
entry, which only `Write` and `truncate` make, after their checks.

**A reachable way remains: a bucket an earlier build wrote** (§5). So the
filter is live, and the issue's third done-when is due: a test (§9, N7)
mounts a bucket whose snapshot holds a symlink and a directory above the
limit and shows that the record counts neither. It builds the snapshot by
ADR 0024 §7's recipe, setting `inode.Size` by hand, which is how an earlier
build's bucket is stood for without the defect itself as a test route
(Assumption 12). The record, its message and its attributes are ADR 0007
§6's, unchanged.

### 7. State, the policy rule and exemptions

- **The refusal is a line of the policy's rows, and no inline condition is
  added** (Assumption 4). By ADR 0018 §2 the policy rule does not strictly
  reach it: it turns on what the request names and not on who asks, and
  root is refused with everyone. It goes in the rows all the same, because
  that is where ADR 0014 §5 and §6 put the type checks of these operations:
  the directory's `vfs.ErrIsDir` is line 1 of the same rows, so that every
  refusal of a call at stage D, and its order, is one table that is tested
  without a filesystem and that the backend replacing `blobfs` reuses
  (ADR 0014, Assumption 34). A second place for one more type would split
  that table and leave the order of its two halves to `blobfs`.
- **What `blobfs` relies on grows by one refusal.** ADR 0014 §6 has every
  policy `blobfs` installs refuse at least what `Unix()` refuses with
  `vfs.ErrIsDir` and `vfs.ErrNotDir`. Since this ADR that includes the
  `vfs.ErrInval` of line 2: without it `Write` and `truncate` would give a
  symlink a size that is not its target's length, and a chunk list. `New`
  installs `Unix()` alone. ADR 0014 §11's safety rule reads accordingly: a
  test that installs a policy allowing more than `Unix()` asks a `Read`, a
  `Write` or a size only of a regular file, as every such test already does.
- **No machine, no transition, no link.** Nothing here adds state. An
  object's type is a value fixed when it is made (ADR 0018 §2).
- **No exemption.** `docs/adr/exemptions.md` does not change: none is
  granted, restated or revoked. E10, the `MaxFileSize` clamp, stays where it
  is, ahead of the request.

### 8. Security

**Nothing widens.** For every request, the answer is what it was or, for a
call's request on an object that is neither, `vfs.ErrInval` where it was nil
or `vfs.ErrAcces`. No request that was refused is allowed. `ACCESS` grants
what it granted.

**What closes.** A symlink made with no mode has the mode `0o777`, so its
mode gave every caller write permission, and the two calls asked nothing
else. Any caller that could look a symlink up could therefore, at
`939f2b2`:

- set its size to anything up to `MaxFileSize`, making the server hold up
  to 2^20 chunk references for it, which ADR 0007 §2 costs at 24 MiB of
  memory and 11 to 14 MiB of every snapshot, with one request and with no
  write permission on any directory;
- give it file data, and a size its target does not have, whoever owned it.
  The data was real (Assumption 25). A `WRITE` at any offset below
  `MaxFileSize`, 1 TiB in a bucket made at the default `-chunk-size` (ADR
  0007 §1), was charged to the mount's one dirty budget, 256 MiB at the
  default `-max-dirty`, so that while it was full every write on the mount,
  by any caller, waited on a commit (ADR 0003 §4), as for any writer that
  fills it. Once flushed, the data was stored in the bucket, named by every
  snapshot committed while the link held it and kept after, since nothing
  deletes a chunk object (ADR 0005 §5); `GETATTR` reported it as the link's
  space used, under its owner's uid, root's links included; and any caller
  the mode allowed read it back with `READ`. A symlink made with no mode was
  so a store any caller could fill and read, charged to whoever owned it.

Neither is possible now, for any caller, root included.

**The mark is no way round.** An advisory request is still allowed where the
mode allows it, and nothing is done on its answer: `AccessBits` is the only
code that sets `Advisory`, and no request a call makes carries it (ADR 0027
§2; its X12 holds every recorded call to that). Review checks both again.

**A type the bucket holds is not trusted.** An inode's type is decoded
unchecked (ADR 0025, Assumption 3). Line 2 refuses every type but
`vfs.TypeReg`, the ones no operation of this server makes included, so no
value of the field reaches a write.

**The uid is the client's claim**, as in every row (ADR 0015 §8). This rule
does not read it.

### 9. The test surface

Every name is spelled as in Go. test-author cannot read the non-test files
of `internal/policy`, `internal/blobfs` or `internal/nfs`, so what a test
may use is here, in ADR 0014 §5 and §11, ADR 0007 §5 to §7, ADR 0024 §7,
ADR 0025 §6, ADR 0027 §10, ADR 0028 §8, `internal/vfs/vfs.go`, or a
`_test.go` file. The tests are N1 to N9. Every test file here uses only
names the code has at `939f2b2`, so every package builds on that commit's
tree and the session can take a red run.

**What becomes pinned.** ADR 0014 §11's U3, whole: a request for `OpRead`,
`OpWrite` or `OpTruncate` that is not advisory, of an object that is neither
a regular file nor a directory, is `vfs.ErrInval`; and the same request
marked is nil or `vfs.ErrAcces` by the mode. U6 stays unpinned, and no test
here sets a time.

**`internal/policy`** (package `policy_test`), by changes to three existing
files and no new one (Assumption 19). They use the fixtures those files
have. Every refusal is compared with `==` against the bare `vfs.Status`.

- **N1. The three rows, exhaustively.** `TestTheFileRowsExhaustively`, A1 of
  ADR 0025 §6, in `owner_access_test.go`, keeps its grid and its branches
  for a directory and for a regular file. Its branch for any other type,
  which asserted a refusal where `oraclePermits` refuses and nothing where
  it allows, asserts `vfs.ErrInval` for every caller, mode and `Op`.
- **N2. An advisory request, exhaustively.**
  `TestAnAdvisoryRequestIsAnsweredByTheModeAlone`, X4 of ADR 0027 §10, in
  `access_test.go`, keeps everything but its branch for any other type,
  whose refusal it now pins: nil exactly when `oraclePermits` gives the
  row's permission, and `vfs.ErrAcces` otherwise. It still asks ADR 0027
  §2's first law of a regular file and a directory alone.
- **N3. The rows by name**, in `policy_test.go`, so that P10 to P13 ask
  them too.
  - `unixCases()`: the four requests it pins as refusals only for U3 are
    pinned as `vfs.ErrInval`: `OpRead` by the owner of a symlink `0o000` and
    by other of a symlink `0o001`, and `OpWrite` and `OpTruncate` by the
    owner of a symlink `0o000`. The advisory `OpRead` by the owner of a
    symlink `0o000`, pinned as a refusal only, is pinned as `vfs.ErrAcces`.
  - `unixCases()` gains, each `vfs.ErrInval`: `OpRead`, `OpWrite` and
    `OpTruncate` each by the owner, by other and by root, of a symlink
    `0o777`; `OpRead` by other of a `vfs.FileType(0)` object `0o777`; and
    `OpWrite` by a primary-group member of a `vfs.TypeFifo` object `0o666`.
    And, advisory: `OpWrite` and `OpTruncate` by other of a symlink `0o777`,
    nil; and `OpWrite` by other of a symlink `0o755`, `vfs.ErrAcces`.
  - `p5Cases()` gains, each `vfs.ErrInval`, where the type and the
    permission both refuse: `OpRead` by other, and by the owner, of a
    symlink `0o000`; `OpWrite` by other of a symlink `0o000`; and
    `OpTruncate` by a primary-group member of a symlink `0o000`.
  - P13's loop over `Advisory` passed over the three `Op`s for a type that
    is neither. It now asserts, for such a request, that the unmarked answer
    is `vfs.ErrInval`, whatever the marked one is.
  - The helpers and constants that pinned a refusal only for U3 and for the
    advisory symlink row go where nothing uses them any more. U6's stays.

  The headers and doc comments of the three files that say U3 is unpinned,
  or pinned only as a refusal, say that it is pinned since this ADR, and
  where.

**`internal/blobfs`** (package `blobfs`), in one new file,
`internal/blobfs/symlink_handle_test.go`, with helpers of its own prefixed
`nr`. The harness is ADR 0011 §7's, as ADR 0014 §11, ADR 0025 §6 and ADR
0027 §10 apply it: a `*store.Local` under `t.TempDir()` behind an unarmed
`uc43Store`, through `uc43Setup`; `uc43Config`; every `New` and every `FS`
call in `uc43Go`, waited for under `uc43Bound`; nothing sleeps, polls or
runs in parallel; `FS.dirty` and `FS.changes` read through `sa24Read`.
`Unix()` is left in place on every mount: no test here writes `FS.perm`. A
test may reuse `uc43Env` and its methods, `uc43WriteForeignRoot` and
`uc43Writer`; the `pw` helpers, `pwMember` and `pwAllAccess`; the `sa24`
helpers and `sa24Other`; `sp24Root`; the `oa` helpers; `bpOpen`; `dg24Named`;
`newBTCapture`, `btAttr`, `mfsWantKind`, `mfsMsgLarger` and `mfsMax`; and
`testCaller`. Of unexported non-test names it uses `mountDiverged`, through
`uc43Env.mode`, and, for N7 and N8, the names ADR 0024 §7 lists: `rootKey`,
`rootPointer`, `snapshot`, `inode`, `decodeSnapshot` and `encodeSnapshot`.

The committed file uses these beyond the names above (Assumption 23). Of
`unlocked_commit_test.go`: `uc43R`, the `wait` of what `uc43Go` returns, and
the harness's `records` and `inner`, reached through `uc43Env.h`. Of the
capture `newBTCapture` returns: its methods `logger` and `withMessage`,
with which N7 gives a mount its logger and finds the record. And of
`Config`: `ReadOnly`, `Log` and `CommitInterval`, each of which ADR 0011 §7
lists. Its helper `nrConfig` is `uc43Config` with `CommitInterval` set to an
hour, and every mount but a remount is made with it. That is allowed, and
decides nothing: the committer runs in `Run` (ADR 0009 §4), and nowhere
else as the code stands at `35002e6`, and no test here calls `Run`, which
is the safety rule ADR 0021 §6 and ADR 0022 §8 give and the header of
`unlocked_commit_test.go` keeps for this harness. So nothing commits but a
`Sync` or a stable write that a test makes, whatever the interval.

The callers are `testCaller` (`vfs.Caller{UID: 501, GID: 20}`), who owns the
root directory and what it makes; `pwMember` (`vfs.Caller{UID: 503, GID:
20}`), in the group; `sa24Other` (`vfs.Caller{UID: 502, GID: 30}`), neither;
and `sp24Root` (`vfs.Caller{UID: 0}`). The bits are written R, L, M, E, D
and X, as in ADR 0027 §10.

Facts a test may rely on, beside those of the sections named above:

- `Symlink(dir, name, target, sa)` makes an object whose `Attr.Type` is
  `vfs.TypeLnk`, whose mode is `0o777` or the `Mode` given, masked to
  `0o7777`, and which its caller owns. Its `Attr.Size` is the length of
  `target` in bytes and its `Attr.Used` is 0. `ReadLink` of its handle
  returns `target` and nil. It has no `FS.open` entry: `bpOpen` of its
  `Attr.FileID` is nil.
- A refused `Read` returns `(nil, false, err)`; a refused `Write`,
  `(0, 0, err)`, a zero `vfs.Stability` being `vfs.Unstable`; and a refused
  `SetAttr`, the zero `vfs.Attr` and the error.
- A refused call changes nothing (§2): every attribute `GetAttr` reports,
  what `ReadLink` returns, `DirtyBytes()`, the absence of an `FS.open`
  entry, `FS.dirty` and `FS.changes` are as they were, and a `Sync` on a
  namespace that was clean makes no store call.
- `GetAttr` and `ReadLink` change nothing either, a time included, so a
  test may make both between two calls and compare what `GetAttr` reports
  before and after, its three times with the rest. That a refused call sets
  no time is §2's. That `ReadLink` sets none is how the code is, pinned as
  it is and not as a decision that a `READLINK` should leave the access
  time alone: this server moves an access time on a write, or where a
  `SETATTR` sets it, and a `Read` leaves it too. An ADR that had a
  `READLINK` move it would change N4's comparison, and nothing here stands
  in its way (Assumption 23).
- A mount made with `uc43Config` has 4096-byte chunks, so its
  `MaxFileSize()` is 2^32, which is `mfsMax`.
- A read-only mount and a diverged one are made as ADR 0025 §6's A9 makes
  them.
- A snapshot whose inodes have sizes set by hand is made by ADR 0024 §7's
  recipe: after a `Sync`, `dg24Named` on the inner `*store.Local` returns
  the root pointer and the decoded snapshot it names; `snap.Inodes` is keyed
  by inode number, which is `Attr.FileID`; the test sets `Size` on the
  inodes it means to, encodes with `encodeSnapshot`, and `Put`s the bytes
  under `rp.Snapshot` on the inner store, leaving the root pointer as it is;
  it never uses the first `*FS` again, and mounts afresh. Such a snapshot
  decodes and mounts: nothing checks an inode's size at load. A regular file
  given a size with no chunk list is a sparse file. A mount that only reads
  commits nothing, so a second doctoring finds the same snapshot key.
- ADR 0007 §6's record is as that section gives it, and a mount takes its
  logger from `Config.Log`.

The tests:

- **N4. Neither read, nor written, nor given a size**
  (`TestASymlinkIsNeitherReadNorWrittenNorGivenASize`; §1, §2; the issue's
  first two done-whens). `testCaller` makes `f`, a regular file with 100
  bytes, and `ln`, a symlink to `"dir/target.txt"`, with no `Mode`, and
  `Sync`s. `GetAttr` of `ln` reports `vfs.TypeLnk`, mode `0o777` and size
  14. Then each of these calls, by each of the four callers, returns
  `vfs.ErrInval` in the form the facts give:
  - `Write(ln, 0, 3 bytes, vfs.Unstable)` and `Write(ln, 100, 3 bytes,
    vfs.Unstable)`;
  - `SetAttr(ln, {Size: 0})`, `{Size: 14}`, `{Size: 15}`, `{Size: 12288}`
    and `{Size: 0, Mode: 0o600}`;
  - `Read(ln, 0, 10)`, `Read(ln, 0, 0)` and `Read(ln, 1000, 10)`.

  After each, what `GetAttr` reports, its three times and the space used
  included, what `ReadLink` returns, which is the target, `DirtyBytes()`,
  the absence of an `FS.open` entry, `FS.dirty` and `FS.changes` are as
  they were before the first of the calls, and the harness recorded no
  store call. No `Sync` is made between the calls: N4 reads what a `Sync`
  would act on, and that a `Sync` of a namespace left so makes no store
  call is ADR 0023 §11's U6. Then `testCaller` creates a file, so that the
  namespace is dirty, and its `Write(ln, 0, 3 bytes, vfs.FileSync)` returns
  `(0, 0, vfs.ErrInval)` with no store call recorded and `FS.dirty` still
  true: a refused stable write syncs nothing. Then `Sync` returns nil, and
  on a remount `ln` is a symlink of size 14 whose target is unchanged, and
  `f` reads its 100 bytes. The first wrong answer ends the test.
- **N5. The refusal keeps its place among the checks**
  (`TestTheTypeRefusalKeepsItsPlaceAmongTheChecks`; §1, §2). On a writable
  mount `testCaller` makes `ln`, with no `Mode`; `ln700` and `ln000`,
  symlinks made with `Mode` `0o700` and `Mode` 0; and `gone`, a symlink it
  then removes, keeping the handle.
  - *The type before the permission.* `sa24Other`'s and `pwMember`'s
    `Read`, `Write` and `SetAttr` of a size on `ln700`, and `testCaller`'s
    on `ln000`, return `vfs.ErrInval`, not `vfs.ErrAcces`.
  - *The size before the other attributes.* `testCaller`'s
    `SetAttr(ln, {Size: 0, UID: 0})` returns `vfs.ErrInval`, not
    `vfs.ErrPerm`.
  - *The arguments before the type*, a characterisation: `Write(ln,
    MaxFileSize(), 1 byte, vfs.Unstable)` and `SetAttr(ln, {Size:
    MaxFileSize() + 1})` return `vfs.ErrFBig`. No write is made that starts
    just below the limit: a build without line 2 would accept it, and its
    next flush would build 2^20 chunk references (ADR 0007 §7).
  - *The handle before the type*, a characterisation: `Read`, `Write` and
    `SetAttr` of a size on `gone`'s handle return `vfs.ErrStale`.
  - *An empty write*, a characterisation: `Write(ln, 0, no bytes,
    vfs.Unstable)` returns `(0, vfs.FileSync, nil)`.
  - *The mount gate before the type.* After a `Sync`, on a read-only mount
    of the bucket, made beside the writable one: `Write(ln, …)` and
    `SetAttr(ln, {Size: 0})` return `vfs.ErrROFS`, a characterisation, and
    `Read(ln, 0, 10)` returns `vfs.ErrInval`. Then the writable mount is
    diverged as A9 diverges one, and on it the two changes return
    `vfs.ErrStale`, and the `Read`, `vfs.ErrInval`. One bucket serves both:
    a read-only mount writes nothing to its bucket (ADR 0011 §4), so the
    bucket stays as the writable mount's last commit left it until the test
    writes the foreign root pointer.

  Before the `Sync`, `ln` is still 14 bytes: none of the calls above it
  changes a symlink. A wrong answer is reported and the test goes on, except
  to either of the two over-limit requests, where it ends (ADR 0007 §7).
- **N6. `ACCESS` still reports a symlink's mode**
  (`TestAccessStillReportsASymlinksMode`; §3), a characterisation that
  passes before the change and after, pinned so that a change which carried
  line 2 into an advisory request fails a test that names the decision. With
  `ln`, `ln700` and `ln000` made as N5 makes them, on a mount of its own,
  `Access` with every bit asked gives exactly §3's table, for the four
  callers. `sa24Other`'s `Access` of `ln`, asked one bit at a time, returns
  that bit for R, M, E and X, and 0 for L and D. On a read-only mount of the
  bucket every caller is given R and X on `ln`.
- **N7. The record counts regular files only**
  (`TestTheMountRecordCountsRegularFilesOnly`; §6; ADR 0007 §6; the issue's
  third done-when), a characterisation that passes before the change and
  after. `testCaller` makes `ln`, a symlink; `d`, a directory; `big.bin`, an
  empty regular file; and `small.bin`, with 10 bytes; and `Sync`s. The
  first doctoring sets `ln`'s size to `mfsMax + 7` and `d`'s to
  `mfsMax + 9`. A mount of the bucket, with a capturing logger, logs no
  record with the message `mfsMsgLarger`, and `GetAttr` reports those two
  sizes. The second doctoring sets `big.bin`'s size to `mfsMax + 1`. A
  mount then logs exactly one such record, at `slog.LevelWarn`, whose
  `count` is 1, whose `largest` is `mfsMax + 1` and whose `max_file_size` is
  `mfsMax`, each of the kind ADR 0007 §6 gives, and a `Lookup` of `big.bin`
  on that mount reports that size. A record that counted every inode would
  have a `count` of 3 and a `largest` of `mfsMax + 9`. No size here builds a
  chunk list.
- **N8. A symlink an earlier build resized**
  (`TestASymlinkAnEarlierBuildResizedIsRefusedAsAnyOther`; §5). `ln` is
  made to `"dir/target.txt"` and committed, and a doctoring sets its size to
  100. On a mount of the bucket: `GetAttr` reports `vfs.TypeLnk` and size
  100; `ReadLink` returns the target; `Read(ln, 0, 10)`, `Write(ln, 0, 3
  bytes, vfs.Unstable)` and `SetAttr(ln, {Size: 14})` return `vfs.ErrInval`,
  and the size is still 100 with `FS.dirty` false; `Remove` of `ln` returns
  nil; and a `Symlink` of the same name to the same target reports size 14,
  as it does on a remount after a `Sync`.

**`internal/nfs`** (package `nfs`), in one new file,
`internal/nfs/symlink_handle_test.go`, with helpers of its own prefixed
`nr`. It drives the server over a real TCP socket, as `sticky_test.go`
does, and may reuse `startServer`, `dial`, `mountRoot`, `rpcClient`,
`skipPostOpAttr` and `skipWccData`; `nmfsWrite`, `nmfsSetSize`, `nmfsCreate`,
`nmfsGetSize`, `nmfsWantEnd`, `nmfsUnchecked` and `nmfsOK`; `stkClient`;
`cgDial`, `cgMake`, `cgGetAttr` and `cgLnk`; and `accAccess`. Of unexported
non-test names it uses the procedure numbers `procGetAttr`, `procSetAttr`,
`procAccess`, `procReadlink`, `procRead`, `procWrite`, `procCreate` and
`procSymlink`. `startServer`'s root directory is owned by `501:20`, which is
what `dial`'s client sends.

The committed file names these beyond the names above (Assumption 23):
`ProgramNFS` and `VersionNFS`, the exported constants a wire test passes to
`rpcClient.call`, which ADR 0028 §8 lists; the `xdr.Writer` it writes a
call's arguments with, and the methods of the reader `call` returns; and the
fields of the replies `cgMake`, `nmfsWrite` and `nmfsCreate` return. Of the
procedure numbers it names `procGetAttr`, `procRead` and `procSymlink`, and
reaches the others through those helpers. `READLINK`'s it spells out as 5,
in a constant of its own, `nrProcReadlink`; `procReadlink` is the name the
code has, and either stands.

The encodings, beside ADR 0007 §5's and ADR 0028 §8's, as
`internal/nfs/nfs3.go`'s handlers read and write them at `939f2b2`:
`NFS3ERR_INVAL` is 22, and `NF3LNK` is 5. `READLINK`, procedure 5, takes one
`nfs_fh3`; its reply is the status and a `post_op_attr`, then, for `NFS3_OK`
alone, the target as a string, and nothing after. `READ`, procedure 6, takes
an `nfs_fh3`, an offset as a `uint64` and a count as a `uint32`; a reply
that is not `NFS3_OK` is the status and one `post_op_attr`, and nothing
after. `SYMLINK`, procedure 10, is as ADR 0028 §8 gives it and `cgMake`
sends it. `ACCESS` is as ADR 0027 §10 gives it.

- **N9. On the wire** (`TestNFSASymlinksHandleIsRefusedWithNFS3ERRINVAL`;
  §1, §2, §3). The owner, uid 501, makes `ln` in the root with a `SYMLINK`
  to `"dir/target.txt"`, whose `sattr3` sets gid 20, the owner's own, and
  nothing else, since `cgMake` always sends a gid; the link is `501:20` and
  `0o777` with it or without. `GETATTR` of its handle reports type 5 and
  size 14, and `READLINK` returns the target. Then, from the owner and from
  a client sending `502:30`:
  - a `WRITE` of 3 bytes at 0, and one at 100, answer 22, with one
    `wcc_data` and nothing after;
  - a `SETATTR` of size 0 answers 22, with one `wcc_data` and nothing after;
  - a `READ` of 10 bytes at 0 answers 22, with one `post_op_attr` and
    nothing after;
  - an `ACCESS` with mask 0x3f answers `NFS3_OK` and 0x2d.

  After each, `GETATTR` still reports type 5 and size 14 and `READLINK`
  still returns the target. Then the owner sends an UNCHECKED `CREATE` of
  `ln` that carries size 0. Whatever it answers, `GETATTR` of the symlink's
  handle still reports type 5 and size 14, and `READLINK` the target. The
  status is not pinned, since the handler drops the refusal (ADR 0007,
  Assumption 9). A wrong answer is reported and the test goes on.

**Red run.** Read from the code at `939f2b2` and not run:

- N1 fails for every type that is neither, on every request: with nil where
  `Permits` allows, and with `vfs.ErrAcces` where it refuses.
- N2 passes: the advisory answers do not move, and the refusal it now pins
  is the one the rows already give.
- N3: P4 fails on each of the four converted rows and of the eleven new
  rows that are not advisory, and passes the converted advisory row and the
  three new ones; P5 fails on its four new rows, with `vfs.ErrAcces`; P13
  fails on every request for one of the three `Op`s on a type that is
  neither.
- N4 fails on its first call, `testCaller`'s `Write`, which returns 3 and
  nil.
- N5 fails on the type before the permission, with `vfs.ErrAcces`; on the
  size before the other attributes, with `vfs.ErrPerm`; and on the `Read`s
  of the read-only and the diverged mount, which return zeros. Its
  characterisations pass, and at `939f2b2` none of its calls changes a
  symlink.
- N6 and N7 pass.
- N8 fails first on its `Read`, which returns 10 zero bytes, and then,
  since it goes on, on what follows from the other two calls being
  accepted: the `Write`, which returns 3 and nil; the `SetAttr`, which
  returns nil; the size, which is then 14 and not 100; and `FS.dirty`,
  which is true. What comes after them passes.
- N9 fails first on its first `WRITE`, which answers `NFS3_OK`, and then,
  since it goes on, on every `WRITE`, `SETATTR` and `READ` of either client,
  each of which answers `NFS3_OK`, and on each look at the link from the
  owner's `WRITE` at 100 on, the one after the `CREATE` included, since its
  size is by then no longer 14. Its `ACCESS` answers pass.

After the change every test passes.

**The red run was taken.** By the session's brief for the pass of
2026-11-28, the run on `939f2b2`'s code "failed exactly the tests ADR 0029
§9 predicts, on the cases it predicts". Of the cases it names N5's: the type
before the permission, the size before the other attributes and the two
`Read`s of the read-only and the diverged mount. And it says that N2, N6
and N7 passed. Until the pass of 2026-11-28 the lines above for N8 and N9
named the first failure of each and no more, which test-author's report
questioned, rightly. What they now say of the later failures is read from
the committed tests against the code as it was. It is not taken from the
run's output, which the brief does not give for those two (Assumption 24).
By the same brief the merge bar passed in coder's worktree with the tests:
`gofmt -l .` printed nothing, `go vet ./...` was clean and
`go test -race ./...` passed.

**What test-author's commit settled**, recorded against `fb3422c`, read on
2026-11-28 (Assumptions 23 and 24). Its report raised nine points where the
text above left room or it chose, listed the names its files use beyond
those given, and made one remark. Each is decided in the text it bears on,
and the committed tests match every one, so no test changes:

1. *The symlink's group in N9.* The `SYMLINK` sets gid 20, the owner's own,
   and no mode, as committed. Nothing N9 asserts turns on it.
2. *One bucket or two in N5.* One, as committed: the read-only mount is
   made beside the writable one, which is then diverged. ADR 0025 §6's A9
   gives each a setup of its own because it has two subtests.
3. *The commit interval.* `nrConfig`'s hour is allowed, and decides nothing,
   since no test calls `Run`.
4. *A `Sync` after each refused call in N4.* None, as committed. N4's text
   said "everything the facts list", which reads as asking one, and now
   lists what the test reads.
5. *The times in N4's comparisons.* Compared, as committed. The facts now
   say that neither `GetAttr` nor `ReadLink` sets a time.
6. *N6's symlinks.* Its own, made as N5 makes them, as committed. Each test
   has a harness of its own, and "N5's" stood for the three as N5 makes
   them.
7. *Assertions beyond the wording.* N5's, that `ln` is still 14 bytes, and
   N7's, of `big.bin`'s size on its last mount, stand and are in the text
   now. The third it listed, that `f` reads back its 100 bytes on N4's
   remount, was in N4's text already.
8. *More red-run failures than the text named.* N8 and N9 go on after their
   first failure, and the two lines above now say what follows.
9. *Which wrong answer ends a test.* N4's first, as its text asks. In N5,
   N8 and N9 a wrong answer is reported and the test goes on, as committed,
   except to N5's two over-limit requests, where it ends (ADR 0007 §7). No
   call that goes on could build a long chunk list in a build without line
   2: none writes past offset 103, and none sets a size above 14.
10. *The names.* What the two new files use beyond the names given is now
    said under each package above. Its report's own list of them left out
    the capture's `logger` and `withMessage`, which `supervisor`'s review of
    that dispatch found, by the session's brief.

Its remark was that several test files' headers still name U3 among rows
left unpinned. They are left, and Assumption 19 now says what each says. The
two comments this section asks of existing tests, in
`max_file_size_test.go` and `policy_wiring_test.go`, are as it asks.

**Existing tests** (Assumption 19). Beside N1 to N3, no assertion of an
existing test changes. Two comments do: the header of
`internal/blobfs/max_file_size_test.go`, whose *Not covered, on purpose*
says that §6's filter is never exercised, says that N7 exercises it since
this ADR; and `internal/blobfs/policy_wiring_test.go`'s header and W4's doc
comment, which keep the tally of the rows U1 to U6, say that U3 is pinned
since this ADR and tested in `symlink_handle_test.go`, that W4 still has no
such row, and that U6 alone stays unpinned. These were read against §1 to
§3 and stand: every test that asks a `Read`, a `Write` or a size under
`Unix()` asks it of a regular file or a directory; ADR 0027 §10's X1, X2
and X11, whose symlink rows are advisory or are answered by a recorder,
and its X8 and X9, which ask nothing of a symlink; ADR 0014 §11's W2, W3
and W5; and `TestSymlink`.

**What only review can show:**

- that `internal/policy/policy.go` is the only non-test file coder's commit
  changed, and in it only the three file rows' helper, the doc comments of
  `fileAccess`, `Check` and `Request.Advisory`, and the `Spec:` line, which
  the architect's pass of 2026-11-28 read and found so (§1, §10), and which
  review still judges;
- that the architect's own change in that pass, to `internal/vfs/vfs.go`,
  is of comment lines alone (§12);
- that line 2 comes after line 1 and before `Permits` is called, and reads
  `Object.Type` and `Advisory` alone;
- that no line of `internal/blobfs` changed, so that no check of the type
  stands outside the policy, and no function `docs/tla/trace.tsv` names was
  edited (§10), which that pass found so as far as it went (Assumption 24),
  and which review still judges;
- that `AccessBits` is still the only code that sets `Advisory`;
- that the rows still take no lock, log nothing and allocate nothing when
  they allow (ADR 0014 §5);
- that §6's account of what writes `inode.Size` and `inode.Chunks` still
  holds at coder's commit;
- how a kernel client behaves, which needs a mount and a human
  (Assumption 17).

That pass also searched the non-test files of `internal` at `35002e6` for
what sets `Advisory`, and those of `internal/blobfs` for what writes an
inode's size, chunk list, target and type. It found that `AccessBits` alone
sets the mark, and that §6's account holds (Assumption 24). Review still
judges both.

### 10. The model, the trace and the vocabulary

No TLA+ module is affected, and none is added (Assumption 14). ADR 0013 §1
gives permission rules to exhaustive tests of the policy and to security
review, and N1 and N2 are those tests. `docs/tla/CommitProtocol.tla` models
no permission and no type: its `Mutate` is guarded by `Mutable`, which stays
the first statement of `Write` and `SetAttr`, and a request the policy
refuses is no step of it.

**What a change in `blobfs` would have touched.** Three functions of
`internal/blobfs/fs.go` on the path of this defect carry a
`TLA+: docs/tla/CommitProtocol.tla Mutate` line and a row of
`docs/tla/trace.tsv`:

| Row | Symbol | `locks` | `decided` |
|---|---|---|---|
| 13 | `FS.SetAttr` | `FS.mu (write)` | `ADR 0024 section 2` |
| 17 | `FS.bufferWrite` | `openFile.mu, then FS.mu (write)` | `ADR 0003 section 3; ADR 0024 section 1` |
| 18 | `FS.truncate` | `commitGate (read), openFile.mu, FS.mu (write)` | `ADR 0012 section 2; ADR 0024 section 2` |

`Write`, `Read` and `readable` have no row. A fix that edited any of the
three would be ADR 0013 §8's refactor of traced code: the architect would
read the row against coder's commit and move the `Checked against` line of
`docs/tla/CommitProtocol.tla`'s header, `docs/tla/README.md`'s statement of
it and `docs/vocabulary.md` V3's from `de0a151` to that commit, and
CLAUDE.md's merge bar would ask the session for `bash scripts/tla.sh full`,
ending `tla.sh: 45 of 45 passed`.

**This design touches none of them.** The change is confined to
`internal/policy/policy.go`, which `trace.tsv` does not name. So no row
changes, `locks` and `decided` included: the three functions perform
`Mutate` as they did, and a refusal is not the action. The module's
`Checked against` line, the README's statement and vocabulary V3's stay at
`de0a151`. Nothing under `docs/tla/` changes in this PR, and CLAUDE.md's
merge bar asks no `tla.sh full` of it. Both rest on coder's diff showing
`internal/policy/policy.go` and no other non-test file.

**The pass after coder's commit**, which the architect makes on the same
branch, confirms that from the session's `git diff --stat` and by reading
the file, records here what coder chose where §1 leaves room, settles the
points test-author's report raises, and records the answers to the six
calls this ADR put to the owner. If the diff does touch
`internal/blobfs/fs.go`, which is outside coder's brief, the pass is the
one the paragraph above describes, for whichever of the three rows the diff
reaches, and `tla.sh full` is due.

**The pass was made** on 2026-11-28 against `35002e6`, read and not run
(Assumption 24). No function `docs/tla/trace.tsv` names changed:

- The session's `git diff --stat 939f2b2..35002e6`, over `internal` less
  its test files, lists one file, `internal/policy/policy.go`, with 42
  insertions and 19 deletions. `trace.tsv` names five files,
  `internal/blobfs/fs.go`, `internal/blobfs/commit.go`, and
  `internal/store`'s `s3.go`, `local.go` and `store.go`, and no symbol of
  `internal/policy`. So none of the five is touched, by the session's
  account.
- Read line by line against a copy of `policy.go` from before the change,
  the file differs in five places, which are the 42 and the 19: the
  `Spec:` line, `Request.Advisory`'s doc comment, `Check`'s, `fileAccess`'s,
  and the three lines of line 2 (§1). The copy has 433 lines, and the file
  at `35002e6` has 456.
- In `fs.go` and `commit.go`, every function declaration and every `TLA+:`
  line is at the same line with the same text in that copy's tree and at
  `35002e6`, and so is every `TLA+:` line of `internal/store`. The three
  functions the table above names were read whole at `35002e6`, and take
  the locks their rows give: `SetAttr` takes `FS.mu` for writing for a call
  that sets no size and hands one that does to `truncate`; `truncate` takes
  the commit gate for reading, the file's `openFile.mu` and `FS.mu` for
  writing; and `bufferWrite` takes `openFile.mu` and, for its tail block,
  `FS.mu` for writing.

So no row of `trace.tsv` changes, `locks` and `decided` included. The
module's `Checked against` line, `docs/tla/README.md`'s statement of it and
`docs/vocabulary.md` V3's stay at `de0a151`. Nothing under `docs/tla/`
changes in this PR, and CLAUDE.md's merge bar asks no `tla.sh full` of it.
The pass's own change outside this ADR is to comment lines of
`internal/vfs/vfs.go` (§12), a file `trace.tsv` does not name.

`docs/vocabulary.md` does not change. V7 lists the three `Op`s already;
`UnixAllows(r)` is still `policy.Unix().Check(r) == nil`, with the new
answers; and `EffectAuthorized`, which is stated through it for a call's
request, reads as it did, and can now hold only of a regular file. The pass
read V7 again against `35002e6` and left it: no name was added to
`internal/policy`.

### 11. What each ADR left to #69

| ADR | What it left | What becomes of it |
|---|---|---|
| 0007, *What this does not decide* | "`SETATTR` with a size, and `WRITE`, on a symlink's handle. Both check only that the handle is not a directory." | Decided: both are refused (§1). `vfs.ErrFBig` still comes first (§2). |
| 0007 §6, §7 | The record's filter, untested, with no route pinned to an inode above the limit that is not a regular file | Tested, by N7, on a route that is not the defect (§6). |
| 0014 §11, U3 | The three rows for a type that is neither, unpinned | Pinned whole (§1, §9). |
| 0014 §6, §11 | What `blobfs` relies on in `Unix()`'s type rows, and the tests' safety rule | Each grows by line 2 (§7). |
| 0014 §11, U6 | `OpSetTimes` by a caller who is neither root nor the owner | Not #69's. It reads `Permits`, which does not change, and stays unpinned for #100. One thing bears on #100: a symlink's default mode gives every caller the write permission U6's allowed half turns on. By the session's brief of 2026-11-28 the session has said so in a comment on #100. |
| 0024 §2 | "a symlink's handle is still accepted with a size" | It is refused, in `truncate`'s pre-check, by `setAttrRequests`' first request (§2). |
| 0025 §1, Assumption 12 | An object that is neither gets neither departure; U3 pinned as a refusal only, on the assumption that #69 "allows a symlink nothing that is refused today" | The assumption holds: every refusal stays one, and its status is now pinned (§8, N1). |
| 0025 §3, item 3 | The `ACCESS` bits of such an object "wait on #69" | They stay (§3). |
| 0026 §8, §11 | Nothing: it lists #69 among what it leaves, and its tests ask no `Read`, `Write` or size of a symlink | Its sticky rule reads an entry's owner and not its type, so nothing moves. |
| 0027 §2 | The first law, claimed for a regular file and a directory alone | Its scope stays, for good (§3). |
| 0027 §6 | Such an object's bits, pinned "as it is, not as it should be"; two things that bind this ADR | The bits are kept as they should be (§3). This ADR takes the path §6 left open, refusing the call alone, so X1 does not fail. |
| 0027, *What this does not decide* | What `ACCESS` reports for a symlink, "and whether `READLINK` should ask a policy" | Both decided (§3, §4). |
| 0028 §8, §11 | Nothing: it lists #69, and its tests ask no `Read`, `Write` or size of a symlink | Unchanged. Its §6 has a creation store the mode asked for, a symlink's included, which is why §3 speaks of a symlink's mode and not of `0o777`. Its Assumption 13 lists what tests pin of a creation; none of them asks one of the three calls of the object made, so none moves. Neither names #69. |

### 12. Cross-references, `vfs.FS` and `CHANGES`

This ADR replaces parts of five ADRs, under `docs/adr/README.md`'s rule for a
part a later ADR replaces. Each keeps its status and its text, and gains a
`Revised` line, cross-references only, and one sentence in each section
touched.

- **ADR 0007**: the bullet on a symlink's handle under *What this does not
  decide*; and a pointer in §6 and in §7 to §6 here.
- **ADR 0014**: §5's bullets for the `OpRead` row and for the `OpWrite` and
  `OpTruncate` row, as ADR 0025 and ADR 0027 left them; §6's statement of
  what `blobfs` relies on; and §11's U3.
- **ADR 0024**: §2's statement that a symlink's handle is still accepted
  with a size.
- **ADR 0025**: §1's rows and its paragraph on an object that is neither;
  §3's third item; and the form of §6's A1 and of A2's symlink rows.
- **ADR 0027**: §2's rows; what §6 leaves to this ADR; what §10 says is
  unpinned, with X4's and P13's branch for such an object; and one entry of
  *What this does not decide*.

ADR 0018, ADR 0026 and ADR 0028 are not revised (Assumption 16). They list
#69 among what they leave, which stays true of them. The register does not
change (§7). `docs/DESIGN.md`'s table of ADRs gains this ADR's row, and
`docs/adr/README.md`'s index does.

**`vfs.FS`'s doc comments say the rule, since the pass of 2026-11-28.** The
brief this ADR was written from kept `internal/vfs` closed unless the design
needed a change to the interface, and it needs none: `vfs.ErrInval` exists.
But the rule is the contract's as much as `blobfs`'s. A backend that
replaced `blobfs` and reused `internal/policy` would keep it, and one that
did not would find it only here. So these words were proposed, for the pass
after coder's commit to add if the session authorised it, as ADR 0024 and
ADR 0028 added theirs. By the session's brief the owner decided on
2026-11-28 that the contract says it (*Context*, decision 5; *Put to the
owner, and decided*, 5), and that pass added the three paragraphs to
`internal/vfs/vfs.go`, word for word, wrapped to the file's width
(Assumption 13). To `SetAttr`'s comment, as its last paragraph:

> A SetAttr that sets a size is for a regular file. Given a directory it
> fails with ErrIsDir, and given any other object, a symbolic link included,
> with ErrInval, unless it refuses the call for another reason first.

Above `Read`, which had no comment:

> Read reads a regular file. Given a directory it fails with ErrIsDir, and
> given any other object, a symbolic link included, with ErrInval, unless it
> refuses the call for another reason first. ReadLink returns a symbolic
> link's target.

To `Write`'s comment, as its first paragraph:

> Write writes a regular file. A Write of at least one byte given a
> directory fails with ErrIsDir, and given any other object, a symbolic link
> included, with ErrInval, unless it refuses the call for another reason
> first, and changes nothing.

They state what the contract is and no permission rule, the line ADR 0026
kept (its Assumption 16). No declaration, signature, type or exported name
of `internal/vfs` changes.

One `CHANGES` line, proposed for the session to record, without `BREAKING:`
(Assumption 15; *Put to the owner, and decided*, 6). The session decided on
2026-11-28 that it takes none (*Context*, decision 5), and at `35002e6` had
not yet recorded the line. The pass of that day read it against what was
committed and changed it in two places, and nowhere else. Its first sentence
ended "as RFC 1813 has all three name a regular file". That is true of
`READ` and of `WRITE`, and not of a `SETATTR`'s size, which §3.3.2 calls a
change to "the size of a file" without saying which types of object a size
may be set on (*Context*); the sentence now claims the RFC for the two. And
the line said nothing of §2's third way in,
an UNCHECKED `CREATE` that carries a size, which N9 sends, and whose refusal
no client sees, since the `create` handler drops it and answers as it did;
the line gains a sentence for it, read from that handler and from §2, the
status being one N9 does not pin. The line as it now stands:

> WRITE, READ and a SETATTR that sets a size are refused with NFS3ERR_INVAL
> on a symbolic link, and on any other object that is neither a regular file
> nor a directory: RFC 1813 has READ and WRITE name a regular file, and a
> size change is held to the same. Before, any caller could send a WRITE or
> a size change to a symbolic link made with no mode, which gave the link a
> size other than its target's length and file data of its own, up to the
> maximum file size, while READLINK went on returning the target; and a READ
> returned that data, or zeros. An UNCHECKED CREATE that names an existing
> symbolic link and carries a size still succeeds where it did, and no
> longer changes the link's size. A directory is still refused with
> NFS3ERR_ISDIR, ACCESS still reports a symbolic link's permissions by its
> mode, and READLINK is unchanged; a link an earlier version left with a
> wrong size keeps it until it is removed and made again.

## Put to the owner, and decided

This section was headed *For the owner* until the pass of 2026-11-28. It
listed six judgement calls, each decided above as the architect's
recommendation: the ones with a trade-off a client or an operator can see,
for the session to put to the owner. None is open now. By the session's
brief the owner decided the first, the second, the third and the fifth on
2026-11-28, each as recommended, and the session decided the fourth and the
sixth (*Context*, decision 5). Each item is kept as it was put, with the
alternatives that were weighed, and ends with who decided it. A different
answer to the first, the second or the third would have changed a row, a
table and its tests. The mechanism, a line of the three rows read by the
mark, stands under every alternative.

1. **A `READ` of a symlink is refused too** (§1), though the issue's
   done-when names only a `WRITE` and a size. *Recommended:* refuse it. RFC
   1813 has `READ` name a regular file in the words it uses for `WRITE`;
   Linux's server refuses it; U3 names all three rows, and the earlier ADRs
   handed all three to this one; and what a `READ` returns today is not the
   target but zeros, or whatever an earlier `WRITE` stored. *Alternatives:*
   leave `READ` as it is and pin its row as allowed by the mode, which keeps
   answering a call the protocol does not define with bytes that mean
   nothing; or leave it to an issue of its own, which leaves a third of U3
   unpinned.
   *Decided* by the owner: a `READ` is refused too.
2. **`ACCESS` keeps reporting the mode's verdict for an object that is
   neither** (§3), which ends the interim of 2026-11-23 by making it
   permanent. *Recommended:* keep the bits, as Linux's server does.
   *Alternatives:*
   - grant READ and EXECUTE by the mode and never MODIFY or EXTEND, so that
     `ACCESS` never grants a write the server always refuses. As read, a
     macOS client would then refuse to set a symlink's times, mode or
     owner, which restoring a link from an archive does;
   - grant such an object nothing. As read, that also stops `readlink(2)` on
     a macOS client.

   *Decided* by the owner: `ACCESS` keeps the mode's verdict for such an
   object.
3. **`READLINK` asks no policy** (§4). *Recommended:* none, as Linux's
   server and POSIX have it. *Alternative:* give `vfs.FS.ReadLink` a caller
   and the policy a row for it, so that a symlink's mode binds a caller that
   does not ask `ACCESS` first. That is a change to the `vfs.FS` contract,
   and it binds nobody who can claim uid 0.
   *Decided* by the owner: `READLINK` asks no policy.
4. **A symlink an earlier build changed is neither repaired nor reported**
   (§5). *Recommended:* leave it, and file an issue for detecting such
   links. *Alternatives:* set its size back to its target's length and drop
   its chunk list at load, which decides that a mount repairs what a
   snapshot holds, against ADR 0017 §5, and which a read-only mount cannot
   commit; or count such links in a record at mount, beside ADR 0007 §6's.
   *Decided* by the session, on the architect's recommendation, and not by
   the owner: nothing repairs or reports such a link, and the issue is
   filed, as #171.
5. **`vfs.FS`'s doc comments say the rule** (§12). *Recommended:* add the
   three paragraphs §12 proposes, in the pass after coder's commit.
   *Alternative:* leave the contract's words as they are, with the rule in
   this ADR and in `docs/DESIGN.md`'s row for it.
   *Decided* by the owner: the doc comments say it. The pass of 2026-11-28
   added the three paragraphs (§12; Assumption 13).
6. **The `CHANGES` line takes no `BREAKING:`** (§12; Assumption 15).
   *Recommended:* none, since no running deployment has to act to keep
   working. *Alternative:* prefix it, on the reading that a deployment
   holding a link an earlier version resized must remove it and make it
   again to have its size right.
   *Decided* by the session, on the architect's recommendation, and not by
   the owner: no prefix.

## Assumptions

Each is mine unless it says otherwise.

1. **Status Accepted on creation, and Issue #69**, under the owner's
   2026-10-10 words, as ADRs 0015 to 0028 were. The issue's done-when asks
   that the two calls fail before anything is changed, with an error the
   architect chooses. The rest is mine: that the refusal is a line of the
   policy's rows (Assumption 4), that a `READ` is refused too
   (Assumption 6), what `ACCESS` reports (Assumption 7), and the calls *Put
   to the owner, and decided* lists. Those six were mine until 2026-11-28,
   when by the session's brief the owner decided four of them, each as this
   ADR has it, and the session the other two (*Context*, decision 5).
2. **Read, not run, at `939f2b2`.** Every statement about the code was
   checked by reading it there; nothing was run. #69's text and its comment
   are as the session gave them in the brief; neither was read from the
   tracker. What *Context* says the issue gets wrong is a finding against
   one sentence of its account, not against its ask. The pass of 2026-11-28
   cites what the session has done since, by its brief for that pass: the
   correction it posted on #69, its comment on #100, and the issues #171 to
   #174, which it filed from the four proposals of the architect's report on
   this ADR's first pass. The numbers are the brief's. What each issue is
   for is taken from those proposals, and the issues as filed were not read
   (Assumption 24).
3. **`vfs.ErrInval`.** The issue suggests it. The alternatives were
   `vfs.ErrAcces`, which would tell a caller that another credential might
   do, and which root would get too; `vfs.ErrIsDir`, which is false of a
   symlink; and `vfs.ErrBadType` and `vfs.ErrNotSupp`, which none of the
   three procedures lists. That the status's value is 22 is
   `internal/vfs/vfs.go`'s, and RFC 1813's by recall.
4. **A line of the rows, not a check in `blobfs`** (§7). ADR 0018 §2 would
   let it be either without an exemption. The rows are chosen for the reason
   ADR 0014's Assumption 34 gives for the directory's check, which this one
   sits beside. The cost is that `blobfs`'s invariant, that only a regular
   file has a chunk list and a size its calls set, rests on the installed
   policy keeping the line, as its directory invariant already does.
5. **The type before the permission** (§1), as every type check of
   `Unix()`. A caller with no permission on a symlink is answered
   `vfs.ErrInval`, where it was answered `vfs.ErrAcces`.
6. **`Read` is in scope** (§1; *Put to the owner, and decided*, 1). The
   brief asked that it be considered. The three rows share one helper and
   one unpinned row, U3, and a rule that refused a symlink a write and
   answered its read with zeros would be half of one. By the session's brief
   the owner decided on 2026-11-28 that a `READ` is refused too (*Context*,
   decision 5).
7. **An advisory request is not refused for its type** (§1, §3; *Put to the
   owner, and decided*, 2). ADR 0027 §6 left this path open in terms. It is
   taken because two of the bits are in use by a client, as read, and
   because the alternative needs a rule for what each bit means on a
   symlink, for which the protocol gives no text. The cost is that `ACCESS`
   grants MODIFY and EXTEND on an object no `WRITE` can change, and READ on
   one no `READ` returns, which §3 states so that it is not later taken for
   a defect. By the session's brief the owner decided on 2026-11-28 that
   `ACCESS` keeps the mode's verdict for such an object (*Context*, decision
   5).
8. **`READLINK` asks no policy** (§4; *Put to the owner, and decided*, 3).
   By the session's brief the owner decided so on 2026-11-28 (*Context*,
   decision 5).
9. **An empty write still succeeds on any handle** (§2). ADR 0007 §4 and
   ADR 0014 §6 have it return after stage A, before the handle is resolved,
   and `vfs.FS`'s comment allows it. It changes nothing, so the done-when's
   "before anything is changed" is kept. N5 pins it as it is.
10. **`vfs.ErrFBig` still comes before the type** (§2). ADR 0007's
    Assumption 7 put that check first because it reads the arguments alone.
    A symlink given an offset or a size past the limit is told the limit,
    not the type. Moving the type first would need the handle resolved
    before stage B, for every call.
11. **No repair and no report of what an earlier build left** (§5; *Put to
    the owner, and decided*, 4). By its brief the session decided so on
    2026-11-28, and filed #171 (*Context*, decision 5). The decision is the
    session's and not the owner's, who might still read it the other way.
12. **N7's route** (§6, §9). ADR 0007's Assumption 13 declined a snapshot
    written by hand, to keep the snapshot's JSON out of the test surface.
    ADR 0024 §7 has since pinned `encodeSnapshot`, `decodeSnapshot` and the
    fields a doctoring sets, so the route costs one more field, `Size`,
    which that section's `inode` already lists. The other route, a policy
    that allows the defect back in, would break ADR 0014 §11's safety rule
    as §7 reads it.
13. **Since the pass of 2026-11-28 `vfs.FS`'s doc comments say the rule,
    and nothing else in `internal/vfs` changes** (§12; *Put to the owner,
    and decided*, 5). Until that pass this assumption read that
    `internal/vfs` is not edited: the brief this ADR was written from
    forbade it unless the interface had to change, so the words were
    proposed rather than made, as ADR 0024's Assumption 17 has it for its
    own. By the session's brief the owner decided on 2026-11-28 that the
    contract says it (*Context*, decision 5), and the brief for the pass
    allowed the change, to comment lines only. The three paragraphs are
    §12's, word for word. The brief asked that they keep to the line ADR
    0026 drew, the contract and not which row decides it, and stay
    consistent with the paragraph ADR 0028 added above `Create`. The rest
    is mine:

    - *Where each goes.* `SetAttr`'s is the last paragraph of its comment,
      after what the comment already says of `ErrFBig` and of applying all
      of `sa` or none, as ADR 0028's paragraph follows `Create`'s sentence.
      `Read` had no comment, and has this one. `Write`'s is the first
      paragraph of its comment, ahead of the two on backpressure and on
      `MaxFileSize`, because it says what the method is for and they
      qualify it. `ReadLink` gains no comment of its own: `Read`'s names
      it.
    - *No order beyond the phrase.* The paragraphs name no status's order
      beyond "unless it refuses the call for another reason first", the
      phrase the comment above `Remove` already uses, so that §2's order
      stays `blobfs`'s. A backend that looked at a permission before the
      type would keep the contract as worded. What the words do ask of
      every backend is that the call fails, and so changes nothing: for
      `SetAttr` by its comment's own sentence on a call that returns an
      error, and for `Write` in so many words.
    - *An empty write is left out*, as §2 and Assumption 9 leave it. The
      paragraph speaks of a `Write` of at least one byte, and the comment
      above `Remove` already lets a `Write` of no bytes succeed without
      looking at its handle.
    - *No rule about who may act.* The paragraphs turn on what the handle
      names and never on who calls, which is why §7 reads the policy rule
      as not strictly reaching the refusal. So ADR 0025's Assumption 17,
      ADR 0026's Assumption 16 and ADR 0027's Assumption 20 stand:
      `vfs.FS`'s doc comments still state no permission rule. They say
      nothing of what `ACCESS` reports for such an object (§3) or of
      `ReadLink` asking no policy (§4), which are the policy's and
      `blobfs`'s to keep, and nothing of `Commit` (*What this does not
      decide*).
    - *Beside ADR 0028's paragraph.* That one says what a creation does
      with an owner or group, and these what three calls do with a handle.
      Neither bears on the other.
    - *What the tests pin of them*, for `blobfs`, by reading the tests
      named. Given a directory: ADR 0025 §6's A8 for the three calls, ADR
      0014 §11's W4 for a `Read` and a `Write`, and ADR 0024 §7's S3 for a
      size set beside a mode. Given a symlink: N4, N5, N8 and N9, and N5
      for "another reason first". Given an object that is neither and is no
      symlink: no test through the FS, since no operation of this server
      makes one; N1 pins the row for every type.
    - *`docs/DESIGN.md`'s row says it too.* The brief for the pass allowed
      changes to this ADR, to `docs/vocabulary.md` and to
      `internal/vfs/vfs.go`, and to nothing else. So the pass left the row
      that section 16 has for this ADR as it was, and put it to the
      session. The row said that the ADR constrains three rows of
      `internal/policy`'s Unix rules, "which the backend replacing `blobfs`
      (section 14) reuses". It did not say, as the rows for ADR 0007, ADR
      0017, ADR 0024 and ADR 0028 say of theirs, that the ADR adds to the
      `vfs.FS` contract, which since the pass it does. By its second brief
      of that day the session had the row changed, to the words the pass's
      report proposed, adjusted only as the table's conventions need. One
      thing was adjusted: the report had the two statuses bare, as the
      comments in `vfs.go` have them, and the row writes them
      `vfs.ErrIsDir` and `vfs.ErrInval`, as the table writes a status. The
      row keeps what it said, and now adds that the ADR "adds to the
      `vfs.FS` contract that `Read`, `Write` and a `SetAttr` that sets a
      size are for a regular file, failing with `vfs.ErrIsDir` given a
      directory and with `vfs.ErrInval` given any other object, which that
      backend implements too". The words are mine, in the form of ADR
      0024's and ADR 0028's rows. They are shorter than the contract: that
      the `Write` is one of at least one byte, and that a call may refuse
      for another reason first, are the comments' and §12's to say, and the
      row does not repeat them. That the row changes in this PR is the
      session's call, and nothing here claims the owner's for it. Nothing
      else in `docs/DESIGN.md` changes. That file is neither under
      `docs/tla/` nor named by `trace.tsv`, so §10's conclusion stands. Of
      it section 16 was read whole, with the last lines of section 15 above
      it.
    - *No test, no `CHANGES` line of its own, no other ADR.* The brief
      asks for no test. A doc comment is nothing a client or an operator
      can observe, and §12's line is for the rule. A search of `docs/adr`
      for what the ADRs say of these three methods' comments found nothing
      the paragraphs make untrue, so no ADR gains a cross-reference.
    - *Read, not run.* `internal/vfs/vfs.go` was read whole before the
      change. Nothing was run, and that the file is still gofmt-clean is by
      reading, for the session's merge bar to show.
14. **No TLA+, and no trace pass** (§10), provided coder edits
    `internal/policy/policy.go` alone. Coder's commit `35002e6` edits that
    file alone, by the session's stat and as read on 2026-11-28, so none is
    due (§10; Assumption 24).
15. **Not breaking, and one `CHANGES` line** (§12; *Put to the owner, and
    decided*, 6). No flag, bucket or mount has to change. Every answer that
    changes is a refusal of a call the protocol does not define, which no
    kernel client was found to send. By its brief the session decided on
    2026-11-28 that the line takes no `BREAKING:` (*Context*, decision 5).
    The decision is the session's and not the owner's, who might still read
    it the other way. The pass of that day changed the line in two places
    (§12). The claim it narrowed was mine and was wider than what *Sources*
    quote of RFC 1813 §3.3.2, and the `CREATE` it added was left out by
    oversight. Neither changes this judgement: the `CREATE` succeeds where
    it did.
16. **Which ADRs are revised** (§12): the five of which a part is replaced
    or a statement about the code stops being true. An ADR that only lists
    #69 among what it leaves is not revised, as ADR 0028's Assumption 18 has
    it.
17. **What clients do is read, not observed** (*Context*; §3). Apple's
    client is read from the first 100,000 characters of `kext/nfs_vnops.c`
    at `main`, and XNU from one stretch of `bsd/vfs/vfs_subr.c`. That a
    program which restores a symlink sets its times, and that XNU reaches
    `vnode_authattr` for a symlink, are from recall and were not read. That
    Linux's client asks nothing of a symlink is ADR 0027's reading. Nothing
    was run against either client. If the macOS reading is wrong, §3's first
    reason is weaker, and its second and third stand.
18. **The cost is not measured.** Line 2 is one comparison of a field and
    one of a bool, with no allocation.
19. **The policy tests are changed in place** (§9). A1 and X4 already walk
    the whole grid, each for one value of the mark, and each has a branch
    for a type that is neither which this ADR's rule now fills. A new
    exhaustive test beside them would pin the same rows twice. The comments
    that change are those of the files whose assertions change, and the two
    running tallies the earlier ADRs kept. Other test files say that they do
    not rely on U3, which stays true of them, and are left. That sentence
    said less than the files do, as test-author's report found, and the
    pass of 2026-11-28 read them. Four headers in `internal/blobfs` name U3.
    `owner_access_test.go` lists "U3 where Permits allows" among what it
    does not cover. `access_test.go` lists the same among what it does not
    rely on, as what "ADR 0027 section 10 leaves unpinned". `sticky_test.go`
    lists it among "the rows ADR 0014 section 11 leaves unpinned", beside
    U5, which ADR 0027 pinned. And `create_group_test.go` has "rows U3 and
    U6, which stay unpinned". Each says what its file does not ask, which
    stays true of it. The first three speak of a named ADR's list as it
    stood, and the fourth's "stay unpinned" was true when ADR 0028 was
    written and is no longer true of U3. They are still left. The tally
    that is kept current is `policy_wiring_test.go`'s, with ADR 0014 §11's
    own, and no test is written from a header that calls a row unpinned.
    Bringing the four up to date is a change of comments that this ADR does
    not ask for.
20. **What "neither" covers** (§1): every `Type` but `vfs.TypeReg` and
    `vfs.TypeDir`, the values no operation makes included, as ADR 0014 §5
    reads a non-directory and ADR 0025's A1 reads its grid.
21. **The names** (§9): the test files, the prefix `nr`, N1 to N9, the
    target `"dir/target.txt"` and the sizes, which no requirement gives.
22. **Coder's choices at `35002e6` are accepted** (§1). A statement of its
    own for line 2, the helper kept whole and the wording of the comments
    are forms §1 left open, or pinned in substance alone. One I weighed: the
    condition over lines 4 and 5 keeps `o.Type == vfs.TypeReg`, though past
    line 2 that holds of every request that reaches it unmarked. Dropping
    it would save one comparison and have the owner's override rest on a
    line above it. Kept, a change that moved or removed line 2 could not
    hand a symlink's owner the override, and the code reads as ADR 0025
    §1's lines do. I leave it. No test tells the two forms apart, since
    line 2 answers first, so it is review's to keep if it is to be kept.
    That line 2 is `o.Type != vfs.TypeReg` after line 1, and not a list of
    types, is what Assumption 20 needs.
23. **The points of the tests** (§9). Each was open in the text or
    test-author's to choose, and each is settled as the committed test has
    it.

    - *N9's gid.* The helper §9 names for the `SYMLINK`, `cgMake`, takes a
      gid and always sends one. The owner's own is the one value that
      leaves the link what a `SYMLINK` with no gid makes, whatever a
      creation does with a gid, so N9 rests on nothing of ADR 0028's.
    - *One bucket in N5.* Nothing in §2's order needs two, and a mount made
      with `Config.ReadOnly` writes nothing to its bucket (ADR 0011 §4).
      The writable mount is used again after the read-only one is made,
      which A9's read-only subtest does not do; the rule against using a
      mount again is ADR 0024 §7's, for a mount whose snapshot was changed
      by hand, and N5 changes none.
    - *The hour.* `Config.CommitInterval` is among the names ADR 0011 §7
      gives a test, and ADR 0009 §1 says what a positive value means.
      `mfsNew` sets the same hour, for ADR 0007 §7's reason. Here it
      decides nothing: `Run` alone calls `committer`, as read at `35002e6`,
      and no test in the file calls `Run`.
    - *No `Sync` between N4's calls.* "Everything the facts list" could be
      read to ask one after each call, and I meant what can be read without
      a call that changes anything. As read at `35002e6`, `Sync`'s first
      pass makes a store call only for an `FS.open` entry that holds a
      dirty buffer or a pending trim, and `Sync` returns before any other
      where `FS.dirty` is false. N4 reads `FS.dirty`, `DirtyBytes()` and
      the link's `FS.open` entry after each call, and its last `Sync` and
      remount show what was stored. Forty more calls would show nothing
      those do not.
    - *The times.* N4 compares them because §2 has a refused call set no
      time. The comparison also rests on `GetAttr` and `ReadLink` setting
      none, which the text did not say and which holds as read: each holds
      `FS.mu` for reading and writes nothing, and the access time is
      written only where an inode is made, where a `SETATTR` sets it, and
      in `bufferWrite`'s tail block. It is pinned as it is. I did not look
      up what POSIX asks of `readlink()`, and nothing here decides it.
    - *N6's symlinks, the added assertions and the red run* need no reason
      beyond §9's.
    - *The names.* Every name the two files use beyond §9's lists is from a
      test file, from an ADR §9 already points at, or exported. I read the
      two files against the lists, and test-author's own list of them in
      its report, and found none that the code lacks. `procReadlink`, which
      test-author did not use for want of a test that confirms the name,
      is the name `internal/nfs/wire.go` has.
24. **The pass after the two commits was read, not run, and how far it
    went** (§1, §9, §10, §12). Nothing was run by me, and I cannot run git.

    - *The commits.* That the branch holds `ccb62af`, `fb3422c` and
      `35002e6`, that the worktree is clean at the last, and the stat, are
      the session's brief. The worktree's `HEAD` names `symlink-handles`,
      whose ref file reads `35002e6`.
    - *Coder's commit.* I read `internal/policy/policy.go` whole in the
      worktree, 456 lines, and whole in the main checkout, 433 lines, and
      compared the two line by line. The main checkout's `HEAD` names
      `main`, whose ref file reads `939f2b2`. That its working tree is
      that commit's text is not proven, and rests on the counts: the two
      files differ by 42 lines added and 19 removed, which is the stat, and
      433 is what ADR 0027's Assumption 25 counted at `729360f`.
    - *The traced files.* In `internal/blobfs/fs.go` I read lines 1 to 1000
      and 1340 to the end, which hold everything on the path of this defect
      and leave out `Rename`'s body, `ReadDir`, `getOpen`, `loadChunk` and
      `putChunk`. I read `inode.go` whole, and in `commit.go` `Sync` and
      `committer`. Over `fs.go`, `commit.go` and `internal/store` I
      compared, between the two checkouts, every function declaration of
      the first two and every `TLA+:` line of all three, by search. That
      nothing else in them differs is the session's stat, not a reading of
      mine. A `git diff 939f2b2 35002e6` of the five files `trace.tsv`
      names would confirm it, and is the session's to run if it wants more
      than this.
    - *Searches* of the non-test files of `internal`, at `35002e6`: for
      what reads or sets `Advisory`; in `internal/blobfs`, for every write
      of an inode's `Size`, `Chunks`, `Target` and `Type`, for the callers
      of `getOpen`, and for what writes an access time. And of every Go
      file, for the callers of `committer` and of `Run`.
    - *The tests.* I read `internal/blobfs/symlink_handle_test.go`,
      `internal/nfs/symlink_handle_test.go` and
      `internal/policy/owner_access_test.go` whole; in
      `internal/policy/access_test.go` the header and X4; in
      `internal/policy/policy_test.go` the header, `unixCases()` to the
      `OpChmod` rows, the converted advisory row, `p5Cases()`'s four rows
      and P13's branch, the last three by search; the two comments §9 asks
      of `max_file_size_test.go` and `policy_wiring_test.go`; the harness
      in `unlocked_commit_test.go`, `btCapture` in `budget_test.go`,
      `sa24Diff`, A9's test and the four headers Assumption 19 quotes. In
      `internal/nfs` I read the `setattr`, `readlink`, `read`, `write` and
      `create` handlers and the procedure numbers.
    - *The reports.* test-author's nine points are as the session's brief
      gives them. Its list of names, and the four proposals of my report on
      this ADR's first pass, which the brief cites as A to D without their
      subjects, I read from the session's transcripts of those two
      dispatches. That the red run was as §9 has it, that the merge bar
      passed and what `supervisor` found are the brief's.
    - *Nothing was fetched.* The pass makes no new claim about anything
      outside this repository. Where it narrows the `CHANGES` line's claim
      on RFC 1813, it does so to what *Sources* already quote.
    - *The rest.* `docs/tla/trace.tsv` and `CHANGES` whole, `docs/DESIGN.md`
      section 16, `docs/vocabulary.md` V7, of ADR 0027 and ADR 0028 the
      passes this one follows in form, and the parts of ADR 0009, ADR 0011,
      ADR 0021, ADR 0022, ADR 0023, ADR 0024 and ADR 0025 that §9 and
      Assumption 23 cite for the harness and for A9.
25. **The pass for #175 was read, not run, and what it rests on** (§5, §8;
    *Context*). #175's text, a reading by `security-auditor` that the
    architect had not checked, is as the session gave it in the brief.

    - *Where the code was read.* At `41d18bb`, in the main checkout. Its
      non-test code of `internal/blobfs` and `cmd/strata` is `939f2b2`'s, by
      §1's record that coder's commit changed `internal/policy/policy.go`
      alone; a `git diff 939f2b2 41d18bb` of those two directories would
      confirm it, and is the session's to run.
    - *The figures, each as read.* `MaxFileSize` is `maxFileChunks`, 2^20,
      times the chunk size the mount adopted from its bucket, which is
      `-chunk-size`, default 1024 KiB, only for a bucket that mount made: so
      1 TiB is the figure for a bucket made at the default, which #175's
      reading did not say. `Write` refuses an offset at or past it and clamps
      one that crosses it, before the handle is resolved. The budget is one
      per `FS`, built from `-max-dirty`, default 256 MiB; `Write` waits on it
      after `OpWrite` and before `bufferWrite`, which charges it; while the
      charge is at the limit every `Write` waits, and one of them runs the
      drain, a `Sync`. `-max-dirty` at 0 or less disables the wait, and the
      data then stays in memory until a commit. That a full budget holds
      every writer back is how the budget works for any writer that fills
      it; what #69 added was that filling it needed no permission on any
      regular file or directory, which §8 says. `GETATTR`'s `used` counts a
      link's stored chunks, and its uid is the link's, which `Write` does
      not change. Nothing in `internal/blobfs` deletes a chunk object: its
      `Delete` calls are of snapshot keys, in the prune pass and for a
      refused commit's snapshot, as ADR 0005 §5 says. That a flush stores
      the chunks and `Read` answers from the chunk list is *Context*'s
      reading at `939f2b2`, not read again.
    - *What §8 does not claim.* A figure for the snapshot cost of stored
      chunks: ADR 0007 §2 costs hole references, and a stored chunk's
      reference is larger, by an amount this pass did not measure.
    - *The client.* Apple's client is read from `kext/nfs_vnops.c` at
      `main`, characters 100,000 to 200,000: `nfs3_readlink_rpc`'s clamp,
      and in `nfs_vnop_readlink` the buffer and the length it passes. XNU's
      own copy at the tag `xnu-7195.141.2` has the same clamp. That
      `nb_bufsize` is the size `nfs_buf_get` was asked for, and not that
      size rounded up, was not read, and if it is rounded the threshold
      moves with it. That `NFS_MAXPATHLEN` is 1024 is secondhand: a search
      tool's summary of XNU's `bsd/nfs/nfsproto.h`, not read from either
      Apple repository. Linux's client is read from `fs/nfs/nfs3xdr.c` at
      `v6.6`. Nothing was run against either client.
    - *Where the note goes.* §5, because it says what a link an earlier
      build changed does through a mount, and the note is part of that.
      §8 is about what a caller could do, and the note is not. #171 owns
      any remedy, and the note is a reason it might weigh, not a decision
      of it; whether to say so on #171 is the session's.
    - *The words.* "A store any caller could fill and read" is §8's
      rendering of #175's "an unowned shared data store", since the data
      had an owner, the link's. The Context sentence gains a pointer to
      §5, so that it is not left wider than §5 allows.

## Alternatives considered

- **A check of the type in `blobfs`**, in `Write`, `truncate` and
  `readable`. It needs no exemption (ADR 0018 §2), and leaves the rows, and
  so `ACCESS`, untouched. It puts one type's refusal in the policy and
  another's beside it, leaves their order to `blobfs`, cannot be tested
  without a filesystem, and edits `truncate`, a traced function. The backend
  replacing `blobfs` would have to repeat it (Assumption 4).
- **Both**, the row and a second check where the change lands. The second
  could only hide a hole in the first, as ADR 0007's Assumption 10 has it
  for a check inside the fills.
- **Refusing an advisory request too.** `ACCESS` would then grant a symlink
  nothing, which as read stops `readlink(2)` on a macOS client (§3).
- **Refusing an advisory `OpWrite` and `OpTruncate`, and not `OpRead`.** As
  read, a macOS client would refuse to set a symlink's times or mode
  (*Put to the owner, and decided*, 2).
- **A third `ACCESS` table**, for an object that is neither, with requests
  of its own. It needs an `Op` for reading a link, which no call asks
  (§4), and a reading of what MODIFY means on a symlink.
- **`vfs.ErrAcces`, `vfs.ErrIsDir`, `vfs.ErrBadType` or `vfs.ErrNotSupp`**
  (Assumption 3).
- **Leaving `Read` as it is** (*Put to the owner, and decided*, 1).
- **Refusing an empty write of a symlink.** It would move the type check
  ahead of the one return `Write` makes without resolving its handle
  (Assumption 9).
- **A policy for `READLINK`** (§4).
- **Repairing at load, or reporting at mount** (§5).
- **Testing the filter through a policy that allows the defect.** It breaks
  the safety rule (Assumption 12).
- **A TLA+ model.** The rule is a function of one request, which N1 and N2
  enumerate.

## Consequences

- A symlink's size is its target's length for as long as the symlink lives,
  and no caller can make the server hold file data, or chunk references, for
  anything but a regular file.
- `READ`, `WRITE` and a `SETATTR` that sets a size answer `NFS3ERR_INVAL` on
  an object that is neither a regular file nor a directory, for every
  caller.
- For such an object `ACCESS` and the three calls differ by design: the bits
  speak for what a client does by other means. It is stated, pinned, and no
  longer #69's.
- U3 is pinned, and with it every answer of the three rows for every type
  and both values of the mark. Of ADR 0014 §11's six, only U6 is left.
- `blobfs` relies on one more refusal of the installed policy.
- ADR 0007 §6's filter is tested.
- One statement in one file of code changes, three lines of `fileAccess`,
  and nothing under `docs/tla/`.
- `vfs.FS` says the rule, since the pass of 2026-11-28: a backend that
  replaces `blobfs` refuses the three calls too, whether or not it reuses
  `internal/policy`.
- Hard to change later: the status, once a client's handling rests on it;
  and what `ACCESS` grants on a symlink, once clients' behaviour rests on
  that.

## What this does not decide

- #99, #100, #101, #154 and #155, and the row U6. `OpSetTimes`, the guard,
  where `Write` checks and the set-ID bits are untouched.
- What `COMMIT` answers for a handle that is not a regular file. `Commit`
  takes no caller and asks no policy, and commits whatever its handle
  names. RFC 1813 §3.3.21 has its handle name a regular file, and its
  ERRORS list no status for one that does not. The session has filed #173
  for it.
- What a `Create` that is not exclusive answers for a name that exists and
  is not a regular file. It returns a symlink's handle, as before; only the
  size that follows is refused (§2). The question beside it, whether such a
  `Create` should be judged as the open it stands for, is ADR 0025's and
  ADR 0027's, and stays open.
- Whether a symlink's mode should be settable. `OpChmod` allows its owner to
  set it, and a creation stores the mode asked for, where Linux's server
  ignores a mode set on a symlink. Since §3 it is the mode a macOS client is
  told for `readlink(2)`, while `READLINK` enforces none (§4). The session
  has filed #174 for it.
- How long a symlink's target may be. `Symlink` refuses an empty target and
  no other, so over NFS a target can be as long as an RPC record, though
  RFC 1813 §3.3.10 lists NFS3ERR_NAMETOOLONG among `SYMLINK`'s errors. The
  session has filed #172 for it.
- A repair or a report of what an earlier build left (§5). The session has
  filed #171 for it.
- What `vfs.FS`'s doc comments say (Assumption 13). Decided since: by the
  session's brief the owner decided on 2026-11-28 that they say the rule
  (*Context*, decision 5), and the doc comments of `SetAttr`, `Read` and
  `Write` do. Assumption 13 and ADR 0026's Assumption 16 say that `vfs.FS`'s
  doc comments state no permission rule. Later ADRs changed that. ADR 0031,
  of 2026-11-29, has `SetAttr`'s comment say who may set a time. ADR 0032, of
  2026-11-30, has `Write`'s say when the caller's permission is judged. Since
  2026-12-18 the comments also state the rules for changing a directory and
  for `Access`.
- Root squash and the AUTH_SYS trust boundary (#6, #90, #95).
- A test against a kernel client (Assumption 17).

## Sources

Fetched on 2026-11-28, while this ADR was written, through a tool that
summarises what it fetches and quotes at most about 125 characters at once,
so a longer passage came as consecutive pieces, which are joined here with a
space; it reads a long page 100,000 characters at a time. Two fetches gave
nothing usable: GitHub's rendering of Apple's `nfs_vnops.c` returned no
source text, and one of XNU's `vfs_subr.c` began past the end of the file.
No fetched page held anything addressed to its reader as an instruction.
The tool's own summary of the first of those two named the file's raw URL;
the file was then fetched from `raw.githubusercontent.com`, which is the
primary source for it.

- **RFC 1813**, from the RFC Editor:
  <https://www.rfc-editor.org/rfc/rfc1813.txt>, 229,793 characters.
  Characters 0 to 100,000 were fetched three times and 100,000 to 200,000
  twice; the rest was not read.
  - §2.6: the texts of `NFS3ERR_INVAL` and `NFS3ERR_ISDIR`, as *Context*
    quotes them; and of `NFS3ERR_BADTYPE`, "An attempt was made to create an
    object of a type not supported by the server.", and `NFS3ERR_NOTSUPP`,
    "Operation is not supported." (*Context*; Assumption 3)
  - §3.3.2, SETATTR: its ERRORS, "NFS3ERR_PERM, NFS3ERR_IO, NFS3ERR_ACCES,
    NFS3ERR_INVAL, NFS3ERR_NOSPC, NFS3ERR_ROFS, NFS3ERR_DQUOT,
    NFS3ERR_NOT_SYNC, NFS3ERR_STALE, NFS3ERR_BADHANDLE,
    NFS3ERR_SERVERFAULT"; "The new_attributes.size field is used to request
    changes to the size of a file."; and three adjacent sentences of its
    IMPLEMENTATION: "In a heterogeneous environment, it is quite possible
    that the server will not be able to support the full range of SETATTR
    requests." "The error, NFS3ERR_INVAL, may be returned if the server can
    not store a uid or gid in its own representation of uids or gids,
    respectively." "If the server can only support 32 bit offsets and sizes,
    a SETATTR request to set the size of a file to larger than can be
    represented in 32 bits will be rejected with this same error." The tool
    said the section does not say which types a size may be set on.
    (*Context*)
  - §3.3.5, READLINK: of its argument, as *Context* quotes it; its ERRORS,
    "NFS3ERR_IO, NFS3ERR_INVAL, NFS3ERR_ACCES, NFS3ERR_STALE,
    NFS3ERR_BADHANDLE, NFS3ERR_NOTSUPP, NFS3ERR_SERVERFAULT". Its XDR was
    not fetched; §9 gives the reply as `Server.readlink` writes it.
    (*Context*; §9)
  - §3.3.6, READ, and §3.3.7, WRITE: of each argument `file`, and each
    ERRORS list, as *Context* quotes them. (*Context*; §1)
  - §3.3.10, SYMLINK: its ERRORS, "NFS3ERR_IO, NFS3ERR_ACCES,
    NFS3ERR_EXIST, NFS3ERR_NOTDIR, NFS3ERR_NOSPC, NFS3ERR_ROFS,
    NFS3ERR_NAMETOOLONG, NFS3ERR_DQUOT, NFS3ERR_STALE, NFS3ERR_BADHANDLE,
    NFS3ERR_NOTSUPP, NFS3ERR_SERVERFAULT"; the tool found no sentence there
    on the length of the link's data. (*What this does not decide*)
  - §3.3.21, COMMIT: of its argument `file`, "This must identify a file
    system object of type, NF3REG."; its ERRORS, NFS3ERR_IO, NFS3ERR_STALE,
    NFS3ERR_BADHANDLE, NFS3ERR_SERVERFAULT. (*What this does not decide*)
- **Linux `fs/nfsd/nfsfh.c`**, at the tag `v6.6`:
  <https://github.com/torvalds/linux/blob/v6.6/fs/nfsd/nfsfh.c>, fetched
  twice, 789 lines by the page's own count. `nfsd_mode_check`'s
  `umode_t mode = d_inode(dentry)->i_mode & S_IFMT;`,
  `if (requested == 0) /* the caller doesn't care */`,
  `if (rqstp->rq_vers == 4 && mode == S_IFLNK)`, `return nfserr_symlink;`,
  and its last five lines, `if (requested == S_IFDIR)`,
  `return nfserr_notdir;`, `if (mode == S_IFDIR)`, `return nfserr_isdir;`,
  `return nfserr_inval;`. In `fh_verify`,
  `error = nfsd_mode_check(rqstp, dentry, type);` comes before
  `error = nfsd_permission(rqstp, exp, dentry, access);`. (*Context*; §1)
- **Linux `fs/nfsd/vfs.c`**, at `v6.6`. From GitHub's rendering,
  <https://github.com/torvalds/linux/blob/v6.6/fs/nfsd/vfs.c>, the first
  1000 of 2485 lines: in `nfsd_setattr`, `if (iap->ia_valid & ATTR_SIZE) {`,
  `accmode |= NFSD_MAY_WRITE|NFSD_MAY_OWNER_OVERRIDE;`, `ftype = S_IFREG;`
  and `err = fh_verify(rqstp, fhp, ftype, accmode);`; in
  `nfsd_sanitize_attrs`, `/* Ignore mode updates on symlinks */` over
  `if (S_ISLNK(inode->i_mode))` and `iap->ia_valid &= ~ATTR_MODE;`; the
  array `nfs3_anyaccess`, with `{ NFS3_ACCESS_READ, NFSD_MAY_READ },`,
  `{ NFS3_ACCESS_EXECUTE, NFSD_MAY_EXEC },`,
  `{ NFS3_ACCESS_MODIFY, NFSD_MAY_WRITE|NFSD_MAY_LOCAL_ACCESS },` and
  `{ NFS3_ACCESS_EXTEND, NFSD_MAY_WRITE|NFSD_MAY_LOCAL_ACCESS },`; and
  `nfsd_access`'s choice of `nfs3_regaccess` for `d_is_reg(dentry)`,
  `nfs3_diraccess` for `d_is_dir(dentry)` and `nfs3_anyaccess` otherwise.
  From <https://sourcegraph.com/github.com/torvalds/linux@v6.6/-/raw/fs/nfsd/vfs.c>,
  characters 30,000 on: `nfsd_read`'s
  `err = nfsd_file_acquire_gc(rqstp, fhp, NFSD_MAY_READ, &nf);`,
  `nfsd_write`'s
  `err = nfsd_file_acquire_gc(rqstp, fhp, NFSD_MAY_WRITE, &nf);`, and
  `nfsd_readlink`'s `err = fh_verify(rqstp, fhp, S_IFLNK, NFSD_MAY_NOP);`.
  (*Context*; §3, §4; *What this does not decide*)
- **Linux `fs/nfsd/filecache.c`**, at `v6.6`:
  <https://github.com/torvalds/linux/blob/v6.6/fs/nfsd/filecache.c>, the
  first 1000 of 1238 lines. In `nfsd_file_do_acquire`,
  `status = fh_verify(rqstp, fhp, S_IFREG,` and
  `may_flags|NFSD_MAY_OWNER_OVERRIDE);`. That `nfsd_file_acquire_gc` calls
  `nfsd_file_do_acquire` is from recall: its definition lies past the lines
  seen. (*Context*)
- **Apple `NFS`, `kext/nfs_vnops.c`**, at `main`:
  <https://raw.githubusercontent.com/apple-oss-distributions/NFS/main/kext/nfs_vnops.c>,
  the first 100,000 of 286,611 characters, without indentation. In
  `nfs_vnop_access`, after its directory and file branches: `/* common */`,
  `if (ap->a_action & KAUTH_VNODE_DELETE) {`, `access |= NFS_ACCESS_DELETE;`,
  then `if (ap->a_action &`, `(KAUTH_VNODE_WRITE_ATTRIBUTES |`,
  `KAUTH_VNODE_WRITE_EXTATTRIBUTES |`, `KAUTH_VNODE_WRITE_SECURITY)) {`,
  `access |= NFS_ACCESS_MODIFY;`, then `/* XXX this is pretty dubious */`,
  `if (ap->a_action & KAUTH_VNODE_CHANGE_OWNER) {`,
  `access |= NFS_ACCESS_MODIFY;`. In its file branch,
  `if (ap->a_action & KAUTH_VNODE_READ_DATA) {` gives
  `access |= NFS_ACCESS_READ;`, and
  `if (ap->a_action & KAUTH_VNODE_WRITE_DATA) {` gives
  `access |= NFS_ACCESS_MODIFY | NFS_ACCESS_EXTEND;`. ADR 0027's *Sources*
  quote the same function from GitHub's rendering, to the line that answers
  `EACCES`. (*Context*; §3; Assumption 17)
- **Apple `xnu`, `bsd/vfs/vfs_subr.c`**, at `main`:
  <https://sourcegraph.com/github.com/apple-oss-distributions/xnu@main/-/raw/bsd/vfs/vfs_subr.c>,
  characters 200,000 to 300,000 of 345,956. In `vnode_authorize_opaque`, a
  `switch (vp->v_type)` whose cases `VBLK`, `VCHR`, `VSOCK` and `VFIFO`
  `return 0;`, and `if ((error = VNOP_ACCESS(vp, action, ctx)) != ENOTSUP) {`.
  In `vnode_authattr`, as the tool paired each line with the condition
  before it: under
  `if (has_priv_suser || vauth_node_owner(&ova, cred)) {`, for the
  timestamps,
  `required_action |= KAUTH_VNODE_CHECKIMMUTABLE | KAUTH_VNODE_WRITE_ATTRIBUTES;`;
  under `if (vap->va_vaflags & VA_UTIMES_NULL) {`,
  `required_action |= KAUTH_VNODE_WRITE_ATTRIBUTES;`; and, for the mode of a
  caller that is not the superuser,
  `required_action |= KAUTH_VNODE_WRITE_SECURITY;`. **Honesty note:** the
  pairing of lines with conditions is the tool's, and the function was not
  read whole. Characters 300,000 on were fetched too and hold neither
  function. (*Context*; §3; Assumption 17)

Fetched on 2026-11-29, for #175, through the same tool (Assumption 25).
Two web searches found where to look. Five fetches gave nothing quoted
here: the raw `bsd/nfs/nfs_vnops.c` of XNU at `main`, and copies of an older
one on `opensource.apple.com` and `git.saurik.com`, which answered 404, 404
and 503; the `NFS` repository's page on GitHub, read for its layout; and
characters 0 to 100,000 of Apple's `kext/nfs_vnops.c`, which end before the
readlink code. XNU's copy at `xnu-7195.141.2` was fetched twice. No fetched
page held anything addressed to its reader as an instruction.

- **Apple `NFS`, `kext/nfs_vnops.c`**, at `main`, the URL above, characters
  100,000 to 200,000. In `nfs3_readlink_rpc`: `if (len >= *buflenp) {`,
  `if (np->n_size && (np->n_size < *buflenp)) {`,
  `len = (size_t)np->n_size;`, `} else {`, `len = *buflenp - 1;`. In
  `nfs_vnop_readlink`:
  `error = nfs_buf_get(np, 0, NFS_MAXPATHLEN, vfs_context_thread(ctx), NBLK_META, &bp);`
  and `buflen = bp->nb_bufsize;`; the tool said the function reads no size
  itself, and copies out the length the RPC returned. (§5)
- **Apple `xnu`, `bsd/nfs/nfs_vnops.c`**, at the tag `xnu-7195.141.2`:
  <https://raw.githubusercontent.com/apple-oss-distributions/xnu/xnu-7195.141.2/bsd/nfs/nfs_vnops.c>,
  characters 0 to 100,000 of 266,098: the same clamp and the same two lines
  of `nfs_vnop_readlink`. (§5)
- **`NFS_MAXPATHLEN`**, 1024, from a web search's summary of XNU's
  `bsd/nfs/nfsproto.h`, among them
  <https://opensource.apple.com/source/xnu/xnu-792.6.70/bsd/nfs/nfsproto.h.auto.html>;
  secondhand, and not fetched. (§5; Assumption 25)
- **Linux `fs/nfs/nfs3xdr.c`**, at `v6.6`:
  <https://raw.githubusercontent.com/torvalds/linux/v6.6/fs/nfs/nfs3xdr.c>.
  In `decode_nfspath3`: `count = be32_to_cpup(p);`,
  `if (unlikely(count >= xdr->buf->page_len || count > NFS3_MAXPATHLEN))`,
  `recvd = xdr_read_pages(xdr, count);` and
  `xdr_terminate_string(xdr->buf, count);`; `nfs3_xdr_dec_readlink3res`
  decodes the `post_op_attr` and then calls it, and the length is the
  reply's. (§5)

Nothing else was fetched. Everything else here is read from this
repository's own code and documents, cited by symbol and section. The pass
of 2026-11-28, after coder's commit, fetched nothing (Assumption 24).
