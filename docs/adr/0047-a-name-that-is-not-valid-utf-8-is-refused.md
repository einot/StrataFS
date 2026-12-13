# 0047. A name or link target that is not valid UTF-8 is refused

**Status:** Accepted
**Date:** 2026-12-13
**Issue:** #215

## Context

Linux lets a program put any byte but `/` and NUL in a file name. v0.1.0
accepts such names, and loses them.

**What the code does now**, read at `15cbaa5`:

- `validName` in `internal/blobfs/fs.go` refuses `""`, `"."`, `".."`, a name
  over 255 bytes, and a name that holds `/` or NUL. It accepts bytes that are
  not valid UTF-8. `Symlink` refuses only an empty target.
- A snapshot is JSON. `inode.Entries` is a `map[string]uint64`, and
  `inode.Target` is a `string`. Go's `encoding/json` replaces each byte that is
  not valid UTF-8 with U+FFFD, `�`, and returns no error.
- So the name in memory is right until strata stops. The name in the bucket is
  another name. Two names in one directory can become the same name, and then
  the next mount shows only one of the two files.

Issue #215 reproduced this. `r\xe8sum\xe8.txt` and `r\xe9sum\xe9.txt` became
one file after a clean stop and a new mount. A link target changed too. Nothing
was logged.

**The owner's decision**, of 2026-12-13: strata refuses such names. The other
choice was to store them exactly. That changes the bucket format, so v0.1.0
could not open the bucket, and the redesign in `docs/DESIGN.md` replaces that
format.

## Decision

### 1. What is refused

A call that would store a name or a link target that is not valid UTF-8 fails
with `vfs.ErrInval`, which is `NFS3ERR_INVAL`, and changes nothing.

| Call | What is checked | Answer |
|---|---|---|
| `CREATE`, in all three modes, `MKDIR`, `SYMLINK` | the name | `NFS3ERR_INVAL` |
| `SYMLINK` | the target | `NFS3ERR_INVAL` |
| `RENAME` | the new name | `NFS3ERR_INVAL` |
| `LOOKUP`, `REMOVE`, `RMDIR`, and `RENAME` for the old name | nothing new | as for any name that the directory does not hold: `NFS3ERR_NOENT`, unless another check refuses the call first |
| `LINK`, `MKNOD` | nothing new | `NFS3ERR_NOTSUPP`, as now |

A call that only looks for a name is not refused, for three reasons:

- `NFS3ERR_NOENT` is the true answer. After this change no directory holds such
  a name.
- Linux often sends a `LOOKUP` before a create. After `NFS3ERR_NOENT` it sends
  the create, whose answer the user sees. Any other error on the `LOOKUP` also
  reaches programs that only ask whether a file exists.
- If a defect ever put such a name in memory again, `REMOVE` and `RENAME` could
  still take it away.

### 2. Why `NFS3ERR_INVAL`

Linux shows it as `Invalid argument`. strata already answers it for a name that
holds `/` or NUL.

RFC 1813 says otherwise. Its general comments on file names (section 3.2) say
that a server should answer `NFS3ERR_ACCES` to a name with characters that it
cannot handle. This ADR departs from that on purpose. The user would see
`Permission denied`, and would look for the fault in the permissions. NFSv4
chose as this ADR does: RFC 7530 section 12.7 names `NFS4ERR_INVAL` for a
string that is not valid UTF-8.

RFC 1813's lists of errors for `CREATE`, `MKDIR` and `SYMLINK` do not hold
`NFS3ERR_INVAL`. The RFC calls those lists a guide and tells clients to expect
other errors.

### 3. The definition

A string is valid if Go's `utf8.ValidString` says so. It is neither stricter nor
looser, because it is the test that `encoding/json` makes: the encoder replaces
a byte exactly where the functions of `unicode/utf8` decode it as `RuneError`
with a size of 1. So these are refused too: an overlong form, an encoded
surrogate, and a code point above U+10FFFF.

Every other string comes back from a snapshot byte for byte. Go 1.27.4 has two
implementations of `encoding/json`: the old one, and one built on
`encoding/json/v2`, which it uses by default. This was checked in the source of
both:

- **U+FFFD itself** is three valid bytes and is stored as they are. It stays
  allowed.
- **`"`, `\`, control characters, `<`, `>`, `&`, U+2028 and U+2029** are escaped
  by the encoder, and the decoder restores them.
- **A map key** goes through the same two functions as any other string, and no
  step folds its case.

Unicode normalisation is not a part of this. Two names that look the same and
have different bytes are two names, as before.

### 4. The order of the checks

- The check of a new name comes where `validName` is now: after the mount gate,
  and before the directory is resolved and any policy is asked. It is the last
  check in that place, so a name over 255 bytes still answers
  `NFS3ERR_NAMETOOLONG`.
- The check of a target is beside `Symlink`'s check for an empty target, ahead
  of everything else.

So a caller who may not write in the directory gets `NFS3ERR_INVAL` for such a
name, not `NFS3ERR_ACCES`. The answer depends on the arguments alone, and tells
the caller nothing about the directory.

### 5. No guard in the encoder

`encodeSnapshot` and `seal` do not check names again.

- **A commit that fails is worse than the fault.** One bad name would stop every
  later commit of every file, and a crash would then lose all of them.
- **A commit that only logs saves nothing.** The name is lost all the same. The
  check would read every name at every commit, while `FS.mu` stops every other
  call.
- **The way in is narrow.** A name enters a directory in two places,
  `createEntry` and `Rename`, and a target is set in one, `createEntry`. A
  snapshot that is loaded holds only valid strings, because the decoder makes
  them so.

Instead, the `vfs.FS` contract gives the rule to every method added later that
stores a name or a target, and tests pin it.

No other string in the bucket comes from a client. The create verifier is
stored as hexadecimal digits. Chunk hashes and the snapshot key are hexadecimal
too. The root pointer's `writer` is the host name and the process id. It comes
from the machine, and is only shown in the log.

### 6. Existing buckets

- **The format does not change.** It stays version 2. v0.1.0 and a build with
  this change open each other's buckets.
- **A name that was already changed cannot be restored.** The bucket does not
  hold the old bytes. The new name is valid, so the file can be listed, read,
  renamed and removed.
- **Of two files whose names became one, only one can be reached.** The other
  keeps its inode in the snapshot and its chunks in the bucket, and has no name.
  No tool recovers it.
- **A changed name can be longer than 255 bytes**, since one byte became three.
  By its source, Linux then fails to list that directory (*Sources*), and strata
  refuses to rename or remove the name. Nothing here repairs that.
- **A v0.1.0 mount that still runs has the right names in memory only.** They are
  lost when it stops, whichever build starts next. A rename to a valid name
  before that would save one.

README.md gives no procedure to save the names in a running v0.1.0, for two
reasons:

- **Nobody needs one.** The owner said on 2026-12-13 that the software is not
  used anywhere yet. v0.1.0 was released the same day.
- **A procedure that is not complete loses names.** A conversion program can
  leave names behind, for example a file of another owner, or a file whose new
  name already exists or is over 255 bytes. Stopping v0.1.0 cannot be undone. So
  the procedure would need a check that no bad name or target is left, and
  nobody has tested one.

### 7. The contract, and what does not change

- `vfs.FS` states the rule, in its own comment. There is no new error value:
  `vfs.ErrInval` exists, and no caller needs to tell this refusal from the
  others.
- This is a check that a request is well formed, as `validName` is. It does not
  ask who the caller is or what the mount allows, so the policy rule does not
  reach it (ADR 0018 §2). It adds no state. This ADR exempts nothing.
- `docs/tla/trace.tsv` does not change. `FS.createEntry` and `FS.Rename` keep
  their names, files, actions and locks. A refused call takes no action of
  either spec.
- `internal/nfs` does not change. It passes a name's bytes on, and passes
  `vfs.ErrInval` back.

### 8. The mark in CHANGES

The entry starts with `BREAKING:`. It is not one of the two kinds that ADR 0045
promises to mark, since every bucket still mounts and every command line still
works. But `CLAUDE.md` gives the prefix to a change where a running deployment
needs action to keep working. A job that copies files with such names reported
success on v0.1.0, and now fails until the names are converted. No such
deployment is known (§6). The mark stays, because it says what kind of change
this is, and v0.1.0 is public.

## Assumptions

The refusal is the owner's. Each of these is my judgement.

1. The status is `NFS3ERR_INVAL`, against RFC 1813's advice (§2).
2. A call that only looks for a name is not refused (§1). `validName`
   therefore keeps its rule, and only a name that a call adds gets the new check.
3. A link's target is refused as a name is. A changed target points to another
   file, or to none, and that is the same loss.
4. There is no guard at commit (§5), and no log line for a refusal. The program
   that made the call gets the error.
5. strata does not warn at mount about names that hold U+FFFD. It cannot tell a
   changed name from a name that had the character from the start.
6. The entry in `CHANGES` is `BREAKING:` (§8).
7. README.md names `convmv` as an example of a program that converts names, from
   the program's manual. It has not been run here.
8. Only Linux's reading of the statuses was looked up. What the macOS client
   sends or shows for such a name has not been checked.

## Alternatives considered

- **Store the bytes exactly.** Offered to the owner and not chosen, as *Context*
  says.
- **Escape such names, for example as `%E9`.** The file would have another name
  after a restart, which is the fault. If strata reversed the escape, an older
  release would show the escaped name, so it is a change of format (ADR 0045
  §2).
- **Replace the bytes at once, so that the user sees the new name.** A program
  that creates a file and then opens it by the same name would not find it.
- **`NFS3ERR_ACCES`.** §2.
- **Refuse in every call that takes a name.** It is one line less of code. It
  makes a question about an absent file an error, and leaves no way to take away
  a bad name (§1).
- **Fail or log at commit.** §5.

## Consequences

- A name that strata confirms is the name after a restart.
- Files whose names are in another encoding cannot be copied in until their
  names are converted.
- The check reads each new name and target once. That cost was not measured.

## What this does not decide

- Whether the redesign accepts such names. Its format can hold them, because
  `docs/DESIGN.md` section 4 stores names as bytes. To lift this refusal is a
  decision of its own.
- How to reach a file that lost its name, or repair a name over 255 bytes.

## Sources

Pages were fetched on 2026-12-13 through a tool that summarises them, so the
words quoted from them should be compared with the originals.

- RFC 1813, https://www.rfc-editor.org/rfc/rfc1813.txt. Section 3.2, the general
  comments on file names: "If the server receives a filename containing
  characters that it can not handle, the error, NFS3ERR_EACCES, should be
  returned." (The RFC defines the status as `NFS3ERR_ACCES`.) Section 3, on the
  lists of errors: they "are not intended to be the definitive statement of all
  of the errors". Sections 3.3.3 to 3.3.14: `NFS3ERR_INVAL` is listed for
  `RMDIR` and `RENAME`, and not for `LOOKUP`, `CREATE`, `MKDIR`, `SYMLINK` or
  `REMOVE`.
- RFC 7530, https://www.rfc-editor.org/rfc/rfc7530.txt. Section 12.7: "Where the
  client sends an invalid UTF-8 string, the server MAY return an NFS4ERR_INVAL
  error." Section 12.8: a server that accepts such names should keep their bytes
  and compare them byte by byte.
- Linux, https://raw.githubusercontent.com/torvalds/linux/master/:
  - `fs/nfs_common/common.c` maps `NFSERR_INVAL` to `EINVAL`.
  - `fs/nfs/dir.c`, `nfs_lookup`: it sends no `LOOKUP` before an exclusive
    create or for the target of a rename. An answer other than
    `NFS3ERR_NOENT` is returned as the error.
  - `fs/nfs/nfs3xdr.c`, `decode_inline_filename3`: a name over
    `NFS3_MAXNAMLEN` in a `READDIR` reply is `ENAMETOOLONG`, and the listing in
    `fs/nfs/dir.c` ends with that error.
- Go 1.27.4, read in the installed source, under `src/encoding/json/`:
  - the old implementation: `encode.go`, `appendString`, and `decode.go`,
    `unquoteBytes`;
  - the one built on v2: `internal/jsonwire/encode.go`, `AppendQuote`, and
    `internal/jsonwire/decode.go`, `AppendUnquote`. `DefaultV1Flags` in
    `internal/jsonflags/flags.go` sets `AllowInvalidUTF8`, so it replaces a byte
    without an error, as the old one does. `JSONv2` is on by default in
    `src/internal/buildcfg/exp.go`.
- The documentation of `encoding/json`, https://pkg.go.dev/encoding/json:
  "String values encode as JSON strings coerced to valid UTF-8, replacing
  invalid bytes with the Unicode replacement rune."
- convmv's manual, https://www.j3e.de/linux/convmv/man/: the program converts
  file names from one encoding to another.
