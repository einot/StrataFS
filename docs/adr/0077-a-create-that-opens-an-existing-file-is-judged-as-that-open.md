# 0077. A create that opens an existing file is judged as that open

**Status:** Accepted, on the owner's answer of 2026-12-29 (*Context*). Its code is written, as part K4 of the cutover. No command line reaches
`internal/bucketfs` before the cutover (§10)
**Date:** 2026-12-29
**Issue:** #162

## Context

**A program opens a file with one call, and an NFS client can turn that call into a `CREATE`.** `open()` with `O_CREAT` makes the file if it is not
there, and opens it if it is. NFSv3 has no open. For such a call the client sends an `UNCHECKED` `CREATE`, with the size 0 if the program gave
`O_TRUNC`. If the name exists, the server answers with the file that is there. The client then takes the file for a new one, and does not ask
whether the user may open it.

**What strata does today** with an `UNCHECKED` `CREATE` of a name that exists:

- It asks only whether the caller may add a name to the directory, and nothing about the file.
- `internal/nfs` then sends a `SetAttr` with the size, and ignores its error (ADR 0007, Assumption 9).

**What goes wrong:**

1. A user who may only execute a file can read it (#162; ADR 0025 §4). The `CREATE` gives the handle, and a `READ` needs only execute permission.
2. `> file` empties a file that its own owner has made read-only (ADR 0025 §4). A local disk refuses that.
3. If the size is refused, the program is not told. Its open succeeds, and the old bytes stay.
4. The file and its size are two changes. A crash can come between them. In `internal/bucketfs` each of them also has a clock of its own, so the
   answer can take 242 s, and a client can send the call again before that (ADR 0069 §3).
5. The size of a `GUARDED` `CREATE` is dropped.
6. A user who may write a file, but may not write in its directory, gets an error where a local disk opens the file (§4).

**The owner's decision** of 2026-12-29, as the session relayed it: a "create" call that opens an existing file is judged by the file's
permissions: "Users get 'Permission denied', as on a local disk." It is built together with the size, in one step. It accepts what ADR 0025
left open under *What this does not decide*.

**What real clients send** (*Sources*):

| Client | For `O_CREAT` | For `O_TRUNC` | For `O_EXCL` |
|---|---|---|---|
| Linux from `v6.12` on | `CREATE` at once, if it does not know the name yet. It marks the file as created and asks no `ACCESS` | size 0 in the same `CREATE` | `EXCLUSIVE`, then a `SETATTR` with the mode |
| Linux at `v6.6` | a `LOOKUP` first, and a `CREATE` only if the name is not there | a `SETATTR` of its own | the same |
| macOS | a look-up first. It asks for no permission if the `CREATE` succeeded | no size in the `CREATE` | `EXCLUSIVE`, then a `SETATTR` |

So the first row is the usual case, and the others meet it only in a race, or with a stale cache.

## Decision

### 1. The size belongs to the `Create`

`Create` applies `sa.Size` itself, in the one step that makes or opens the file.

- **A file that it makes** has that size from the start, with `excl` true or false. Its bytes are zeros. Without a size it is empty.
- **A regular file that is there**, with `excl` false, gets that size exactly as from a `SetAttr` that sets only this size. The mtime and the ctime
  move, and a verifier of `CreateExclusive` goes. **That holds too if the file has that size already.** `> stamp` on an empty file must renew its
  time, and `make` depends on that. POSIX asks for it, and Linux's server does it.
- **Nothing else of `sa` is applied to a file that is there**, as before (ADR 0041 §3).
- **No step is half done.** After a crash there is the file with its size, or no change at all.

`internal/nfs` sends no `SetAttr` after a `CREATE` any more.

### 2. Who may open the file

A new operation in `internal/policy` decides it. The names are pinned:

```go
	// OpOpenByCreate asks whether a caller may have the file that its CREATE has found under the name
	// (ADR 0077 §2). Object is that file, and Size says what the call asks of its size.
	OpOpenByCreate // 14, after OpExecute

// SizeAsk is what a CREATE asks of the size of the file that it finds.
type SizeAsk uint8

const (
	SizeNotAsked SizeAsk = iota // the call has no size
	SizeSame                    // the size that the file has
	SizeOther                   // another size
)

// In Request:
	// Size is what the call asks of the size of Object. Only the OpOpenByCreate row reads it (ADR 0077 §2).
	Size SizeAsk
```

The row of `policy.Unix()`. The first line that holds decides:

1. `vfs.ErrIsDir`, if the object is a directory.
2. `vfs.ErrInval`, if it is no regular file.
3. `vfs.ErrServerFault`, if `Size` is none of the three values.
4. nil, if `Size` is not `SizeOther` and the caller owns the file.
5. nil, if the mode gives the caller write permission, by `Permits`.
6. nil, if `Size` is `SizeNotAsked` and the mode gives the caller read permission, by `Permits`.
7. `vfs.ErrAcces` otherwise.

Root passes at line 5. The row does not read `Advisory`, and `AccessBits` never asks it. The result in words:

| The caller | No size | The size that the file has | Another size |
|---|---|---|---|
| root | passes | passes | passes |
| the owner, with write by the mode | passes | passes | passes |
| the owner, without write by the mode | passes | passes | **refused** |
| another, with write by the mode | passes | passes | passes |
| another, with read and no write | passes | **refused** | **refused** |
| another, with neither, also with execute | **refused** | **refused** | **refused** |

**Why no program that works on a local disk fails:** each refusal is one that a local disk gives too.

- Every open asks for reading or writing. So a caller with neither has no open that could succeed.
- `O_TRUNC` needs write permission on a file that exists. POSIX says so, and so does Linux.

**Why the owner passes at line 4:**

- **A program may make a file with the mode 0444 and write it through the same open.** `cp` of a read-only file can do that. The name is not there, so
  nothing is judged. The `WRITE`s that follow pass by the override of ADR 0025, which stays.
- **The same `CREATE` can come twice.** The reply can be lost, and strata can restart, and then the duplicate request cache is empty (ADR 0002).
  The second call finds the file of the first one: its owner is the caller, its mode can be 0444 or 0, and it has the size that was asked for.
  A refusal would make a program fail that did nothing wrong.

**So line 4 is only for the owner.** Another caller cannot have made the file, since a creation gives the file to its caller. Only root can give it
to somebody else, and root passes at line 5.

**What lines 4 to 6 cost.** The server cannot see if a `CREATE` opens the file for reading or for writing. So these opens pass, from a client that
has not looked the name up, although a local disk refuses them:

| The caller | Opens the file to | Passes at | What the calls after it do |
|---|---|---|---|
| The owner, without write by the mode | write: `>> file`, or `> file` if the file is empty | line 4 | Each `WRITE` passes, by the override of ADR 0025. So the read-only file is written |
| The owner, without read by the mode | read | line 4 or 5 | Each `READ` passes, by the same override. So the owner reads a file without read permission |
| Another, with write and execute and no read, as by the mode 0733 | read | line 5 | Each `READ` passes, by the execute permission (ADR 0025 §2). So this caller reads a file that it may not read |
| Another, with write alone | read | line 5 | Each `READ` is refused. The program learns of it at its first read |
| Another, with read and no write | write | line 6 | Each `WRITE` is refused. The program learns of it at a write or at `close()` |

- **The first three rows are what stays open of ADR 0025 §4.** The server cannot tell these calls from those of the program that made the file, or
  from those of a client that executes it.
- **Why the row does not ask for more.** If line 5 asked for read permission too, `>> file` on a file that a user may only write would fail. It works
  on a local disk.

### 3. The order in the step

For `Create` with `excl` false. What the arguments alone show comes before, as ADR 0069 §6 has it.

1. Resolve the handle of the directory. The name `.snapshot` in the root directory gives `vfs.ErrInval`.
2. Ask **`OpLookup`** on the directory: `vfs.ErrNotDir`, or `vfs.ErrAcces` without search permission.
3. Look up the name.
4. **If it is there**, read its object. A lost object gives `vfs.ErrIO`.
   1. **If it is no regular file, give `vfs.ErrExist`** (§5).
   2. Ask `OpOpenByCreate`. A refusal ends the call.
   3. If there is a size, apply it as §1 says.
   4. Answer with the handle and the attributes that the file has now.
5. **If it is not there**, ask `OpAddEntry` on the directory. Then make the file as before, and give it the size.

A refusal changes nothing: not the file, not its times or its verifier, and not the directory. The step asks the policy in each run, about the
file as it is in that run (ADR 0069 §6).

**If a size cuts inside a chunk that is lost**, the call gives `vfs.ErrIO` and changes nothing. The line in the log names the file, and not the
directory of the call (ADR 0069 §5).

**`Create` with `excl` true, `CreateExclusive`, `Mkdir` and `Symlink` keep their order**, with `OpAddEntry` before the look-up. Their answers for a
name that exists do not change. An `EXCLUSIVE` `CREATE` has no size, and a verifier that matches gives the file without a question about its mode.
Only the client that made the file knows the verifier.

### 4. The directory

**To open a file that is there, search permission on the directory is enough.** Until now `Create` asked for write and search. A user can have write
permission on a shared file and not on its directory. Then `echo x > file` works on a local disk, and failed through a Linux client that had not
looked the name up. POSIX refuses for the directory only if "the file does not exist". Linux's server asks the same: search first, and permission
to create only if the name is not there.

It shows nobody more than before. A caller with search permission can look the name up with `LOOKUP`.

### 5. A name that is no regular file

**`vfs.ErrExist` for each of them**, with or without a size. For a directory that is as before. **For a symbolic link it is new.** Until now `Create`
gave the link itself, and the size was dropped.

- On a local disk, `open()` with `O_CREAT` follows the link. Only the client can do that.
- Linux's client was changed for this case (commit `85d2c2392ac6`; it is in `v6.18`). If the `CREATE` gives `NFS3ERR_EXIST` and the program did
  not ask for `O_EXCL`, the client looks the name up, and then finds the link.
- An older client that sends the `CREATE` at once gives the program an error in both cases. It gets "File exists" now. **It can get that at each
  open**, until something looks the name up, such as `ls -l`. This is plausible from the client's code, and was not checked.
- Linux's server gives the link with success, at `v6.12`. We differ from it on purpose, since a handle of a link is no opened file.

### 6. What the client gets

| Case | Reply to `CREATE` |
|---|---|
| Made or opened | `NFS3_OK`, the handle, the attributes with the size applied, and the `wcc_data` of the directory |
| The caller may not open the file, or may not cut it | `NFS3ERR_ACCES` and the `wcc_data` of the directory. Nothing has changed. The program gets "Permission denied" |
| Another type has the name | `NFS3ERR_EXIST` and the `wcc_data` |
| A `GUARDED` `CREATE` of a name that exists | `NFS3ERR_EXIST`, as before |
| The size is above the limit | `NFS3ERR_FBIG`, before anything is looked at, as before (ADR 0007) |

A `CREATE` that applies a size to a file that is there does not move the times of the directory.

### 7. The two backends until the cutover

`internal/bucketfs` does all of this. **`internal/blobfs` does not get the new rules**, since the cutover removes it (ADR 0069 §15), and until then
the released behaviour stays as it is. It gets one thing: **the second call moves from the handler of `internal/nfs` into `(*FS).Create`**. After
`createEntry` has succeeded, and if there is a size, `Create` calls its own `SetAttr` with that size alone. It returns the attributes of that
call, or, if that call fails, those from before it, and no error. So:

- a client of `blobfs` sees no change, but for a `GUARDED` `CREATE` with a size, which is now applied;
- the gaps 1 to 4 and 6 of *Context* stay in `blobfs`. ADR 0061 §10 has the row, and the conformance suite tests what each backend declares;
- **the three times of a new file with a size are not equal in `blobfs`.** The size is a second change, with a reading of the clock of its own. So the
  mtime and the ctime are those of the second reading, and the atime is that of the first. The contract says that the three are equal. ADR 0061 §10
  has a row for this too.

**The comments of `internal/vfs/vfs.go` have the new contract.** They name this section, because `internal/blobfs` does not fulfil it.

### 8. The rules for state and policies

- **The decision about the caller is the new row of §2**, a pure policy. No exemption is needed.
- **What is no policy:** that a name with another type gives `vfs.ErrExist`, and whether the size is the same. They judge the request, and not the
  caller.
- **The verifier** (E18) is cleared by `ClearVerifier`, as in `SetAttr`. That is no new kind of write. A record whose size is not 0 may hold no
  verifier (`docs/DESIGN.md` §4), so a `Create` that applies a size must clear it.
- **The models** do not change. `Create` is one step in them already.

### 9. How it is verified

1. **The row**, exhaustively in `internal/policy`: each mode of 9 bits, each type, each kind of caller and each `Size`, against the table of §2. An
   unknown `Size` gives `vfs.ErrServerFault`, also for root.
2. **The contract**, in the conformance suite, by a new capability for the two rows of ADR 0061 §10: who gets the file, who is refused, and that a
   refusal changes neither attributes nor bytes nor the directory. The size on a new file with `excl` true and false: its zeros, and that the
   attributes are those of `GetAttr`. Its three times are equal in a backend with the capability. The same size again moves the times. A `Create`
   with a size clears the verifier, and one without a size does not.
3. **The call that comes twice:** a `Create` with the mode 0444, 0200 or 0 and with the size 0 or none, twice by the same caller, gives the same
   handle twice. For another caller the table of §2 decides the second one. With the mode 0444 and no size it passes, since that caller has read
   permission. In each other case of this list it is refused. Root passes always.
4. **The program that makes a read-only file:** `Create` with the mode 0444 and the size 0, then `Write` by the same caller, succeeds.
5. **The directory:** a caller with search and no write opens a file that is there and that it may write. It gets `vfs.ErrAcces` for a new name.
6. **Another type:** a directory and a symbolic link give `vfs.ErrExist`, with and without a size, and stay as they are.
7. **One step**, in `internal/bucketfs`: a mount that crashes at each write of the point has the file with its size, or no file. A cut file has its
   old bytes or none.
8. **The wire:** the handler makes one call of `Create` and none of `SetAttr`, and passes the error on with the `wcc_data` of the directory.
9. **With a real client**, by hand and in the suite through the mount: `> file` and `cat <> file` on files of each kind, `>> file` in a directory
   without write permission, `open` through a symbolic link, and `cp` of a read-only file. By hand also with a Linux client that sends the `CREATE`
   at once and lacks commit `85d2c2392ac6`: open a file through a symbolic link that this client has not looked up, twice, and once more after
   `ls -l` of the link. Write down what each open gives (§5).

### 10. `CHANGES`

No released command reaches `internal/bucketfs` before the cutover, so part K4 adds no line. The cutover adds these two. They are pinned:

> strata refuses, with "Permission denied", a create call that opens an existing file if the file's mode gives the user neither read nor write permission, or if the call would empty the file and the mode gives no write permission, where before a user who may only execute a file could read it that way, > file emptied the user's own read-only file, and a refused truncation was not reported; unlike on a local disk, a Linux client that has not looked the name up can still open your own file for reading or appending, whatever its mode.

> A program that opens an existing file with a create call no longer needs write permission on the directory, as on a local disk; if the name is a symbolic link, strata now answers that call with "File exists" and not with the link itself, so that a Linux client with the fix for this, as in 6.18, follows the link, while one that sends the call at once without the fix, which is possible from 6.12 on, can still fail to open the file through the link.

Neither is marked `BREAKING:`. No deployment has to do anything to keep working (Assumption 8). The first line does not name the caller with the mode
0733 of §2, since such a mode is rare on a file.

## Assumptions

Each is my judgement, but for the decision itself.

1. The names `OpOpenByCreate`, `SizeAsk` and its three values, and a field in `Request` instead of three operations.
2. A size that the file has already moves the times (§1). The plan for this part said that it changes nothing. That would break `> stamp`.
3. The owner passes with the same size, and another caller does not (§2). The plan let everybody pass. Another caller cannot have made the file, so
   for it a late error is worse than a refusal at the open.
4. Search permission is enough for a file that is there (§4). The owner's decision names the file's permissions and not the directory's. It follows
   from "as on a local disk".
5. `vfs.ErrExist` for a symbolic link (§5).
6. The size of a `GUARDED` `CREATE` is applied. RFC 1813 gives both modes the initial attributes. No client was found that sends one, but for a
   server that does not support `EXCLUSIVE`. For Linux that rests on `fs/nfs/nfs3proc.c` (*Sources*).
7. `blobfs` keeps the old rules until it goes (§7). To give them to it would change its tests of ADR 0014 §11 for code that is removed soon.
8. No `BREAKING:` mark (§10). A script that empties its own read-only file from a recent Linux client fails now. It would fail on a local disk.
9. How `cp` makes a read-only file is from recall, and so is that `make` files use `> stamp`. No client was run for this ADR.
10. An `open()` with `O_TRUNC` of a file that is empty already moves its times on a local disk too (§1). Linux's `fs/open.c` did not settle it: that
    file does not show with which flags such an open truncates. The decision rests on two other sources. POSIX says it of `O_TRUNC` for each file
    that existed, and Linux's server moves both times with each size, without a look at the old one.
11. An older client can fail again at each open through a symbolic link, until the name is looked up (§5). It is a reading of the client's code, and
    the test by hand of §9 shows if it is right.
12. The names of the releases in the second line of §10. `v6.18` has the fix. In which release it first came, and whether an older one got it later,
    was not checked. So the line says "as in 6.18", and "possible" for the others.

## Alternatives considered

- **Refuse the owner by the mode alone.** Then a repeated `CREATE` of a file with the mode 0 fails, and with the mode 0444 one with a size.
- **Remember which caller has just made which file.** Such a memory would not last over a restart, and the restart is the case that matters.
- **Ask `OpRead` or `OpWrite`.** Both let the owner past the mode, and `OpRead` a caller with execute. That is the gap of #162.
- **Use `Advisory` with them.** ADR 0027 §2 made that mark for `ACCESS` alone, and it is false on every request that a call makes.
- **Keep the second call of `internal/nfs`, and pass its error on.** The file and its size stay two changes, and the answer can take too long.
- **Give a symbolic link as Linux's server does.** A client then opens the link itself and fails.

## Consequences

- **Better:** the mode of a file protects it on this path as on a local disk, but for the opens under *Not closed*. A program learns at once that it
  may not empty a file. The answer comes within the 2 minutes of ADR 0068 §9. Shared files in a protected directory can be opened.
- **Worse:** root without `--allow-root` acts as nobody (ADR 0043). `sudo sh -c '> file'` on another user's file, in a directory that everybody may
  write, now fails. Before, the open succeeded and the file kept its bytes.
- **Not closed:** the opens in *What lines 4 to 6 cost* (§2). Among them, a caller with write and execute and no read can still read the file.
- **Hard to change later:** programs will rest on §4 and on the times of §1.

## What this changes elsewhere

- **ADR 0007:** its sentences on the second call, Assumption 9, and the bullet `CREATE` under *What this does not decide*.
- **ADR 0025:** §1's last observation, §4's path, Assumptions 18, 20 and 23 where they say that the path is open, and one bullet under *What this
  does not decide*. **Its rows stay as they are.**
- **ADR 0028**, **ADR 0029** and **ADR 0041:** what they leave open about an `UNCHECKED` `CREATE`.
- **ADR 0061 §10:** two new rows.
- **ADR 0069 §3, §5, §6, §8, §12 and §15**, and its Assumption 12.
- **`docs/DESIGN.md` §4 and §16**, one sentence of ADR 0068 §9, V7 of `docs/vocabulary.md`, and the comments of `internal/vfs/vfs.go`.

## What this does not decide

- Whether a change of the size clears the set-user-ID and set-group-ID bits (#155).
- What `CREATE` does with a set-group-ID directory (ADR 0028).
- Whether `Mkdir` and `Symlink` of a name that exists should give `vfs.ErrExist` to a caller who may not write in the directory.

## Sources

Read on 2026-12-29, through a tool that quotes single lines and else gives a summary in its own words.

- **POSIX.1-2024, `open()`**, <https://pubs.opengroup.org/onlinepubs/9799919799/functions/open.html>. The error for access: "O_TRUNC is specified and
  write permission is denied", and "the file does not exist and write permission is denied for the parent directory of the file to be created."
  Of `O_CREAT`: "If the file exists, this flag has no effect except as noted under O_EXCL below." Of `O_TRUNC` on a file that existed: it "shall
  mark for update the last data modification and last file status change timestamps of the file." (§1, §2, §4)
- **Linux `fs/nfs/dir.c`**, the client, at `v6.18`, <https://raw.githubusercontent.com/torvalds/linux/v6.18/fs/nfs/dir.c>. `nfs_do_create` has
  `if (open_flags & O_TRUNC) {`, `attr.ia_size = 0;` and `attr.ia_valid |= ATTR_SIZE;`. `nfs_atomic_open_v23` has
  `file->f_mode |= FMODE_CREATED;` after a `CREATE` that succeeded, and `} else if (error != -EEXIST || open_flags & O_EXCL)` after one that failed.
  By the tool's summary it sends the `CREATE` without a look-up, looks the name up after that error, and checks no permission of the file. What
  the client does at `v6.6` and `v6.12` is from ADR 0025, *Sources*. (*Context*, §5)
- **Linux, commit `85d2c2392ac6`**, "NFSv2/v3: Fix error handling in nfs_atomic_open_v23()". **Secondhand:** a mirror of it answered 403, so this is
  from the summary of a web search: the server's `EEXIST` can mean that a symbolic link must be followed, and then a look-up is needed. The
  condition above, read at `v6.18`, agrees with it. In which release it first came was not checked. (§5)
- **Linux `fs/nfs/nfs3proc.c`**, the client, at `master`, <https://raw.githubusercontent.com/torvalds/linux/master/fs/nfs/nfs3proc.c>. It has
  `data->arg.create.createmode = NFS3_CREATE_UNCHECKED;`, and by the summary `EXCLUSIVE` for `O_EXCL`. A comment says: "If the server doesn't support
  the exclusive creation semantics, try again with simple 'guarded' mode." By the summary, a `SETATTR` follows an exclusive create. The same file at
  `v6.18` answered 429 and was not read. (*Context*, Assumption 6)
- **Linux `fs/nfs/dir.c`** at `master`, <https://raw.githubusercontent.com/torvalds/linux/master/fs/nfs/dir.c>, and **`fs/nfsd/nfs3proc.c`** at `master`,
  <https://raw.githubusercontent.com/torvalds/linux/master/fs/nfsd/nfs3proc.c>. They were read first. The first gave only the names of the functions,
  and the second only a summary: `UNCHECKED` allows a regular file that is there, and may change its size. Nothing here rests on them. The readings at
  `v6.18` and `v6.12` took their place.
- **Linux `fs/open.c`**, at `v6.12`, <https://raw.githubusercontent.com/torvalds/linux/v6.12/fs/open.c>. `do_truncate` has
  `newattrs.ia_valid = ATTR_SIZE | time_attrs;`. The file does not show what an open with `O_TRUNC` passes as `time_attrs`, so it settles nothing
  about the times. (Assumption 10)
- **Linux `fs/nfsd/nfs3proc.c`**, the server, at `v6.12`, <https://raw.githubusercontent.com/torvalds/linux/v6.12/fs/nfsd/nfs3proc.c>.
  `nfsd3_create_file` has `status = fh_verify(rqstp, fhp, S_IFDIR, NFSD_MAY_EXEC);` before the look-up, and
  `status = fh_verify(rqstp, fhp, S_IFDIR, NFSD_MAY_CREATE);` only if the name is not there. For `NFS3_CREATE_UNCHECKED` it has
  `if (!d_is_reg(child))`, and by the summary it then succeeds and changes nothing. (§4, §5)
- **Linux `fs/nfsd/vfs.c`**, at `v6.12`, <https://raw.githubusercontent.com/torvalds/linux/v6.12/fs/nfsd/vfs.c>. A change of the size has
  `.ia_valid = ATTR_SIZE | ATTR_CTIME | ATTR_MTIME,`. By the summary it never compares the new size with the old one. (§1)
- **macOS, `bsd/vfs/vfs_vnops.c`**, <https://raw.githubusercontent.com/apple-oss-distributions/xnu/main/bsd/vfs/vfs_vnops.c>, at `main`.
  `vn_open_auth` has `if (batched || did_create) {` with `fmode &= ~O_TRUNC;`, and calls `vn_authorize_open_existing` only under
  `if (!did_create)`. By the summary the create gets no size. (*Context*)
- **macOS, `kext/nfs_vnops.c`**, <https://raw.githubusercontent.com/apple-oss-distributions/NFS/main/kext/nfs_vnops.c>, at `main`, characters 100,000
  to 200,000. `nfs3_vnop_create` has `NFS_CREATE_EXCLUSIVE` and `NFS_CREATE_UNCHECKED`, and `error = nfs3_setattr_rpc(np, vap, ctx);`. By the summary
  it tries again with `UNCHECKED` only if the server does not support `EXCLUSIVE`, and passes every other error on. (*Context*)
- **The code** at `b2eabff`: `internal/bucketfs/create.go` and `setattr.go`, `internal/policy/policy.go`, `internal/nfs/nfs3.go`, and `createEntry` in
  `internal/blobfs/fs.go`.
