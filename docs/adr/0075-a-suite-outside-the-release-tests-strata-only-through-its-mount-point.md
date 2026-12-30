# 0075. A suite outside the release tests strata only through its mount point

**Status:** Accepted
**Date:** 2026-12-29
**Revised:** 2026-12-29 — after the harness and the suite were written and reviewed. The last thing that happened to an object names the rule (§6), and
the tree is read before a new mount too (§4, §12). A run that is kept stays locked until its process ends (§3). The last report has the failure of the
shortest history, and names the first one beside it (§11). The table of errors has a row for `rmdir` of a symbolic link, and its rows for `rename` name
symbolic links too (§6). Assumptions 14 to 19 are new. The parts did not change.
**Revised:** 2026-12-29 — after a review of this document. A repeat that ends in another class stops the repeats, and its run is kept (§7, §11). The rules
after a crash have the names C1 to C3 (§6, §8, §9). A failed call counts for what is below its paths too (§6). §4 and §6 say what the reading before a new
mount does not see. Assumption 18 changed, and 20 to 22 are new.
**Revised:** 2026-12-29 — after a review of the suite. A run with a wrong result is ended and judged like one without a failure, and can fail a second time
(§4, §7, §11). Its open files are closed by calls too (§4). Assumption 16 changed, and 23 and 24 are new.
**Revised:** 2026-12-30 — for part K10, after the switch to format 3. The kind `blobfs` is gone (§5). §8 now says how a crash stands in a history, what
the harness offers for it, which crashes run, and how the tree is judged after a lost client. Three rules became milder: a write that a cut followed
does not move `b`, a `fsync` after a cut that is not durable confirms less, and a new port is never the old one again. §9 has the two patches, and
judges them by a fixed history. §12 has a second step for `format3-async` and a limit of 70 minutes. §14 says what became of test 9 of ADR 0077 §9.
Assumptions 11 and 13 changed, and 25 to 37 are new.
**Revised:** 2026-12-30 — after the first run of K10 in CI, in which the drawn crashes probably cut off no call. The crashes with a call in flight now come
in three rows each, with shorter delays, and the log says which calls were cut off (§8). A strata that answers late gives the state "stored, and not
answered" for certain (§9). The log names a worker that outlived the lost client (§4, §8). §12 has measured times. Assumptions 13, 27, 31 and 37 changed,
and 38 to 42 are new.
**Issue:** #326, the first four parts of #325

## Context

**One test on a real mount exists**, the job `mount` of ADR 0034 §9. It runs a smoke test of 16 checks. That cannot show that strata is correct in rare
orders of calls, or after a crash. At the cutover of v0.3 the new backend (ADR 0069) runs behind a real mount for the first time, and a fault there can
lose data.

**What the owner decided**, as the session relayed it:

- The code lives in this repository in `mounttest/`, as a Go module of its own, whose module path is outside `strata/`. It uses only the standard
  library. It imports no package of strata, and no release contains it.
- `test-author` writes the Go tests there and may read the whole directory. `coder` writes the rest.
- Parts 1 to 4 of #325 come at the cutover: this ADR, a harness, a model, and crashes. The whole suite is a condition for v0.5, and not for v0.3.
- Crashes are `kill -9`, a clean stop, other signals and a forced unmount. The reset of a virtual machine moved to #325 on 2026-12-29.
- No outside tool here. Out of these parts too: macOS, several clients, long runs, scale, and the fault proxy.
- The suite never runs on a person's own machine, because a mount that hangs can block it.

**No false alarms** weighs as much as finding faults. A suite that is sometimes wrong is soon ignored.

## Decision

### 1. The place, and who writes what

| What | Where | Who |
|---|---|---|
| The module `stratafs.test/mounttest`, with `go 1.24` as in the main module | `mounttest/go.mod` | `coder` |
| The harness: it starts, mounts, runs calls, stops, cleans up and reports | `mounttest/harness/` | `coder` |
| The model, the random histories, the table of kinds, the known differences, and all tests | `mounttest/*_test.go`, `mounttest/harness/*_test.go` | `test-author` |
| How to run it and read a failure | `mounttest/README.md` | `coder` |
| The faults of §9, from part K10 on | `mounttest/faults/*.patch` | `coder` |
| The job, the tripwires and the lines of the merge bar | `.github/workflows/ci.yml`, `CLAUDE.md` | the session |

The top-level domain `.test` is reserved for tests, so no other module can have the path. `go build ./...`, `go vet ./...` and `go test ./...` in the main
module skip the directory.

**Expected results come from documents**: this ADR and those it names, the manual pages, POSIX and the RFCs. If a result surprises, nobody may read it off
the code and write it into the model. Either a document settles it, or `architect` does, or the model leaves the case out.

### 2. Where it may run

- **It must be told.** The tests that mount run only if `MOUNTTEST_MACHINE` is `throwaway`. Without the variable they skip, so `go test ./...` is harmless
  on any machine. With any other value they fail.
- **Every process looks at it itself.** If a test starts its own binary again, and that process would start strata or mount, the new process reads
  `MOUNTTEST_MACHINE` first. Without `throwaway` it ends with an error. The worker of §4 mounts nothing, so it does not look.
- **It refuses**, with an error, any system but Linux, user id 0, a missing `MOUNTTEST_STRATA` or `MOUNTTEST_KIND`, and a path of `MOUNTTEST_STRATA` or
  `MOUNTTEST_REPLAY` that is not absolute.
- **It uses only the resolved path of `MOUNTTEST_DIR`**: absolute, clean, and without symbolic links. `/proc/self/mountinfo` shows mounts that way, so
  with any other spelling a mount would not be found. A resolved path with other characters than letters, digits, `/`, `.`, `_` and `-` is refused, so
  that `mountinfo` can be read without its escapes.
- **Rights.** It uses `sudo -n` for `mount` and `umount` only, each under `timeout`, inside `sudo`. strata and the calls run as the user that started the
  suite. It drops no kernel cache, because that needs root. §6 says how it reads past the cache.

| Variable | Meaning |
|---|---|
| `MOUNTTEST_MACHINE` | `throwaway`: this machine may be lost |
| `MOUNTTEST_STRATA` | The absolute path of the binary under test |
| `MOUNTTEST_KIND` | What the binary promises (§5) |
| `MOUNTTEST_DIR` | Where runs are made. Default: the directory for temporary files |
| `MOUNTTEST_SEED` | Takes the place of the new seed (§7) |
| `MOUNTTEST_REPLAY` | The absolute path of a file with a history to run again (§7) |

### 3. A run, and what it leaves

**Everything of a run is in one directory** that it makes itself, `mounttest-` and 16 random hexadecimal digits: `mark`, `bucket/`, the mount point `mnt/`,
`history.jsonl`, the logs of strata and `report.txt`. The bucket is new and local. So the suite never meets a bucket that it did not make.

- **The mark** is made and locked first, and then the id is written into it: the 16 digits of the directory's name and nothing else, also no end of line.
  The run holds this exclusive `flock` as long as it lives. The kernel lets go of the lock when the process ends, however it ends. So a directory whose
  lock is free belongs to a run that is dead.
- **A run that is kept stays locked until its process ends**, since the suite still shrinks and writes a second report into it. The harness keeps the open
  mark in a variable of the package. Go closes a file to which nothing refers any more, and that would let go of the lock. One process can keep two runs
  (§7), so the variable holds several marks.
- **At its start, the suite cleans up after dead runs** in `MOUNTTEST_DIR`. It takes an entry only if it is a real directory of the same user, its name
  has the form above, the mark holds the same id, and the lock is free, which it then takes. It unmounts by force what `/proc/self/mountinfo` shows below
  it. It ends the strata and the worker of that run, which it knows by their arguments. It ends no other process, such as an editor with a report that was
  kept. Then it deletes the directory. A run can also die before it has written its mark. So a directory with a name of that form that is older than a
  minute, and is empty or has only an empty mark that nobody has locked, goes too.
- **Nothing is deleted under a mount.** Directly before it deletes, it reads `mountinfo` again. If something is still mounted at or below the directory, it
  deletes nothing and fails. There is no exception: it also holds for an empty directory without a mark, and for a new run that could not be made. This
  holds for the tests of the harness too. Go removes the directory of `t.TempDir()` without a look at `mountinfo`, so no run that mounts is made there.
- **The mark goes last.** Everything else is deleted first, under the lock, then the mark, and then the empty directory. So a clean-up that is itself
  killed leaves something that the next one may take.
- **After a failure** a run unmounts, stops strata and deletes the bucket. It keeps the mark, the history, the logs and the report. A later run removes
  these.
- strata and the process of §4 get a process group of their own. Their environment is `PATH`, `HOME` and what this ADR names. So no `AWS_` variable can
  reach them. These are the names:

| Process | Variable | Why |
|---|---|---|
| strata | `GOTRACEBACK=all` | `SIGQUIT` then shows every goroutine |
| The worker | `GODEBUG=asyncpreemptoff=1` | No signal of Go's own interrupts a call (Assumption 8) |
| The worker | `GORACE=atexit_sleep_ms=0` | A build with `-race` waits 1 s before it exits. Each worker would cost that second. It makes one call at a time, so the wait finds nothing. The status 66 after a race stays |
| The worker | `MOUNTTEST_WORKER_ROOT`, `MOUNTTEST_WORKER_LOCAL` | They tell the test binary that it is a worker, and where |

**The port.** The harness takes a free port of 127.0.0.1 between 20500 and 29999, and strata gets the same one after each restart, because a mount keeps
it. A port of the range from which the kernel takes the ports of clients will not do. While strata is down, the client's own attempt to connect could take
it. Only after a lost client does a run take a second port (§8). The process gives the first one to no other run. The kernel can still hold the old mount
and try that port again and again, and a strata of another run must not be there.

**The mount command** is the line that strata prints, taken as ADR 0034 §9 does, with the run's own mount point in place of the printed one. If the line
does not have the expected form, the run fails and shows it.

### 4. A call with a time limit

**Every call on the mount is made by a child process, the worker**, and never by the suite itself. The suite sends one call at a time over a pipe and
waits for the answer. A call that hangs blocks only the worker. The worker is the test binary itself, started again. It holds the open files, sets its
umask to 0, and reports each error by its name, such as `ENOENT`.

| Step | Limit | Why |
|---|---|---|
| strata starts and serves | 60 s | ADR 0034, Assumption 18 |
| `mount`, `umount` | 60 s, and 10 s more until it is killed | the same |
| A clean stop | 90 s | 10 s to drain and 60 s for the last point (ADR 0068 §6) |
| A call on the mount | 180 s | The longest answer of strata is about 152 s (ADR 0068 §9) |
| strata or the worker is gone after `SIGKILL`, and the worker after its last call | 10 s | A process that waits in the kernel can outlive the signal |

**No wait is without a limit.** If a process is still there 10 s after `SIGKILL`, the harness goes on without it and names it in the report. After a lost
client the log of the test names it too (§8). What the
processes print goes to files, so that no pipe keeps the harness waiting. After a hang, the mount is removed by force at once.

The limit of `umount` is that of one command. A clean-up after dead runs can need several, and has no limit for all of them together.

**Files are closed by calls of the history.** Before a new mount and at the end of a run, the suite sends a close for each open file, with the limit and
the judgement of every other call. A close stores data, so it can hang or fail like a write. The end of the worker then stores nothing.

**After a wrong result the files are closed by calls too**, each with the limit of every other call. Otherwise a strata that hangs would look like a worker
that does not end. The model no longer fits what is there, so two things differ:

- **The answers say which files are open, and not the model.** A file is open if the worker opened it with success and was not asked to close it since.
- **Only a hang, an end of strata or an error of the harness counts.** Whether a close succeeded is in the history, and is not judged.

These closes are in the history of the run, but they are no steps to repeat or to shrink.

**After any other failure, or when the time is over**, no more calls are sent. The worker then ends with files open, and the kernel closes them. That has
the limit of 10 s.

**The end of a run belongs to its history.** After a history without a failure, and after one with a wrong result, the test itself closes what is open,
ends the worker, unmounts and stops strata, in this order. The first error ends this:

- **After a history without a failure**, the error is the failure of the run. So it is reported and the run is kept, and a wrong result is repeated, as for
  a call.
- **After a wrong result**, a hang, an end of strata or an error of the harness is a second failure of the run (§7). A second wrong result is only printed.
- **If the time is over before a close or the `umount`**, a history without a failure is cut off. A wrong result stays, and the rest of the end is not
  judged.

The end is not judged after any other failure, or after a history that was cut off. Neither is it after a restart whose clean stop was wrong. No strata
runs then, so no close is sent, and the worker is killed with its files open. Errors of such an end are only printed. The run is closed last. If all of
its end succeeded, closing it only deletes.

**Before a new mount the whole tree is read and compared**, after the files are closed, and once more after it. Without the first reading, each earlier
fault in the bytes of a file would be blamed on the new mount.

- **Only the bytes of files surely come from strata in the first reading**, since only they are read with `O_DIRECT`. Names, types, modes, sizes and
  targets can come from what the client remembers (nfs(5)). So the first reading does not always see a `chmod` that strata answered and did not store. The
  second reading does, and calls it M8 (§6).
- **Before a restart nothing is read.** A read with `O_DIRECT` makes the client send what it still holds, and a restart under unsent data is what this
  step is for.

**Slow or hanging.**

- A call that ends within its limit is at most slow. Its time goes into the history, and it is no failure. Times are part 9 of #325.
- A call that passes its limit hangs, and that is a failure. The report then says three things: whether the process of strata lives, whether its port
  accepts a connection, and whether it answers the `NULL` call of NFS within 5 s. If it does, the fault is in one call. If it does not, strata as a whole
  stands still.
- After that, strata gets `SIGQUIT`, so that its log shows what each goroutine waits for. If it has not ended after 10 s, it gets `SIGKILL`.
- **A `mount` that passes its limit hangs too**, because it asks strata several things before it ends. It gets the same three facts and the same `SIGQUIT`.
- If strata ends without being asked, the call does not wait for its limit. The failure is then that strata ended.

**Times.** The worker reads its clock directly before and after the call, which gives the duration. The harness reads its own clock when it sends the call
and when it has the answer. Only the second pair orders a call and a crash. **A call counts as answered before a crash only if the harness had the answer
before it sent the signal.** Every other call was in flight. That can only make the suite milder. Both clocks are monotonic.

### 5. What the binary promises

A table in the tests has one row for each kind of mount. `MOUNTTEST_KIND` picks the row. No test asks the binary what it is.

| | `format3` | `format3-async` |
|---|---|---|
| Exists | from K9 on | from K10 on |
| The filesystem is made by | `strata admin create` (ADR 0070 §1) | the same |
| Chunks | 4 KiB, at creation | the same |
| Started with | nothing more | `--async-namespace` |
| An answered change of the namespace or of attributes is durable | at once (ADR 0068 §6) | after a later write that `fsync` or `close` confirmed (ADR 0068 §6) |
| Written data is durable | after `fsync` or `close` | the same |
| A clean stop | loses nothing (ADR 0033, ADR 0068 §6) | the same |
| Crashes are tested | all of §8 | the lost client of §8, and the clean stop with either client |

The kind `blobfs` was the filesystem of format 2. It ended with the switch to format 3 (part K9f of ADR 0069 §25), since no binary of `main` mounts format
2 any more.

Small chunks give a small file many of them. A later mount, such as one by FUSE, is one more column.

### 6. The model

The model is a filesystem in memory: directories, regular files with their bytes, symbolic links, and the mode of each. It says for each call the one
result that is legal, and then compares.

**The rules, and the document that gives each:**

| | Rule | Source |
|---|---|---|
| M1 | One process on one mount is the only one that changes the filesystem, so each call gives what a local filesystem gives. The client's caches can hide only what somebody else changed | nfs(5), *Data and metadata coherence*; RFC 1813 §4.11, which sets no rule for caches |
| M2 | A read gives the bytes of the last write at each place, and the size is what the writes and cuts have made it. A gap, and what a longer size adds, reads as zeros | POSIX, `write()`; lseek(2) |
| M3 | A failed call changes nothing | The manual pages of the calls. RFC 1813 §3.3.2 permits a `SETATTR` that did half, but the model's `chmod` and `truncate` change one attribute |
| M4 | A new name is there at once, an old one is gone, and a listing has each name one time | M1; the contract in `internal/vfs/vfs.go` |
| M5 | `rename` replaces its target in one step | rename(2); RFC 1813 §3.3.14 |
| M6 | A name has at most 255 bytes, else `ENAMETOOLONG` | `internal/vfs/vfs.go` |
| M7 | After a clean stop and a new start under the mount, everything goes on, also with files that are open | nfs(5), `hard`; ADR 0034 §9; the row *A clean stop* in §5 |
| M8 | After an unmount and a new mount, all is as before | M7. All files are closed first (§4), and `close` stores what the client holds (Assumption 6) |

**Which rule a failure names.** Often two rules fit, such as M2 and M7 for bytes that are wrong after a restart. The last thing that happened to the object
names the rule:

| The last thing | The rule |
|---|---|
| A name of more than 255 bytes is in the call, or `ENAMETOOLONG` came | M6, before all others |
| A call has changed the object, or a directory above it | That of the comparison: M1, M2, M4 or M5 |
| A call that changes something has failed, and named the object or a directory above it | M3 |
| A clean stop of strata and a new start | M7 |
| A new mount that the history asked for | M8 |
| A crash of strata, and the client stays (§8) | C1 |
| A crash of strata, and the client is lost (§8) | C3 for the bytes and the size of a file, and C2 for everything else |

- **The rule of the comparison** is also the one for an object to which nothing in the table has happened. It is one of these:
  - M5 for a `rename` itself, and for the new name after a `rename` that replaced something, until the next change of it;
  - M4 if one side has a name and the other does not: success against `ENOENT` or `EEXIST`, and each difference in a listing;
  - M2 for bytes and sizes;
  - M1 for everything else, such as another error than the legal one.
- **The name decides nothing.** Whether a run fails does not depend on it.
- **At first the name is a guess, and shrinking settles it** (§7), but for the case in the next point. A cut that is lost long before a restart, and is seen
  only after it, is first called M7. The history without the restart fails too, so the restart is taken away, and the rule is M2. If strata loses something
  by the restart, the restart stays, and so does M7. So §9 judges the rule by a fixed history, which has no step that does not matter.
- **M7 and M8 can also mean an earlier call.** If strata answers a change of a name, a mode or another attribute and does not store it, the client can hide
  that. What it remembers can expire while strata restarts, and a new mount starts without it (§4). Without that step the history passes, so the step stays
  in the shortest history, and so does M7 or M8. So whoever reads one of the two also looks at the last change of the object.

**The calls of the first version:** make a file with `O_EXCL`, open, open with `O_TRUNC`, close, write and read at an offset, append, `fsync`, `truncate`
by name and by open file, `mkdir`, `rmdir`, `unlink`, `rename`, `symlink`, `readlink`, `chmod`, `lstat`, list a directory, and read a whole file with
`O_DIRECT`. Two steps are the harness's: a restart of strata under the mount, and a new mount. Part K10 adds a third one, the crash (§8), and the call
`opencreate`, which opens with `O_CREAT` alone. No random history has that call, since only the fixed test of §14 needs it.

**`O_DIRECT` reads past the client's page cache** (open(2)), so its bytes come from strata. NFS asks for no alignment. Before such a read the client sends
what it still holds (`fs/nfs/io.c`). So this call shows what strata has, and needs no root.

**The errors that the model expects:**

| Call | Case | Error |
|---|---|---|
| make a file, `mkdir`, `symlink` | the name exists | `EEXIST` |
| any | a directory of the path is missing, or the object is | `ENOENT` |
| any | a part of the path is a regular file | `ENOTDIR` |
| any that names a new object | a name of 256 bytes | `ENAMETOOLONG` |
| open without `O_TRUNC`, `truncate`, `unlink` | a directory | `EISDIR` |
| `rmdir`, list | a regular file | `ENOTDIR` |
| `rmdir` | a symbolic link, also one to a directory | `ENOTDIR` |
| `rmdir` | the directory is not empty | `ENOTEMPTY` |
| `readlink` | no symbolic link | `EINVAL` |
| `rename` | a file or a symbolic link onto a directory | `EISDIR` |
| `rename` | a directory onto a file or a symbolic link | `ENOTDIR` |
| `rename` | a directory onto one that is not empty | `ENOTEMPTY` |
| `rename` | a directory into itself | `EINVAL` |
| `rename` | onto the same name | none, and nothing changes |

These are the errors of section 2 of the Linux manual. POSIX also permits `EEXIST` for `ENOTEMPTY`, and `EPERM` for the `unlink` of a directory. Linux
gives the ones above.

**Left out, because no document gives one legal result, or because it belongs to a later part.** The histories never contain these, and a history that is
run again leaves them out:

- **To remove a file that is open, or to rename onto it.** The client gives it a hidden name, `.nfs` and digits, and removes it after the last close.
  How long the name stays in the directory is not said.
- **A call with two errors that both fit**, since no document sets their order. A `rename` onto a directory that holds the old name is one. A name of more
  than 255 bytes in a call that makes no object is another, since such a name is never there.
- **What is outside the bounds of §7**: a slot outside 0 to 7, a negative offset or length, and a file above 1 MiB. So is a name or a target with a NUL
  byte, which no call can send.
- **Times, link counts, space used, and the size of a directory.** Part 5.
- **Permissions.** Files keep the bits 0600 and directories 0700, so the owner may do everything. The other bits of 0777 change freely. Several users are
  part 5.
- **The set-user-ID, set-group-ID and sticky bits.** No mode has a bit above 0777. A local disk clears the first two when a file is written, and gives the
  second to a new directory. strata does neither (#155; ADR 0028 for the second), so no model fits both.
- **The root of the mount, but for listing it.** It is a mount point, so Linux refuses some calls before it asks strata, and its first mode is strata's.
- **Open with `O_TRUNC` on a directory.** That call has `O_CREAT`, and some clients then give `EEXIST` (ADR 0077 §5).
- **To read a whole directory as a file.** The mount is read with `O_DIRECT` and the local disk without it, and the two fail with different errors.
- **A write of 0 bytes.** It sends nothing, so the `fsync` after it confirms nothing.
- **A call through a symbolic link.** Links are made, read, renamed and removed.
- **Names that are not UTF-8, locks, `mmap`, and a full disk.**

**The model is tested on the runner's own disk first.** The same histories run in a directory of the runner's local filesystem, with no strata. A
difference there is a fault of the model. This is the strongest guard against false alarms. If it fails, no history runs on a mount.

### 7. Histories, seeds and shrinking

- **A seed gives a history**: 400 steps, drawn with PCG from `math/rand/v2`. The draw looks at the model, so most calls succeed, and about one in six
  gives an expected error. There are at most 64 objects, 4 levels of directories, 8 open files and 1 MiB in a file. Offsets and lengths lie often
  directly on both sides of 108 bytes, of a multiple of 4 KiB and of 64 KiB.
- **Written bytes** come from a number in the step and the offset. None is zero. So a wrong byte tells which write it is from, and a lost one shows.
- **The history is on disk before each call is sent**, one JSON object in a line, and its result after it. So it is there also if the suite is killed.
- **A history is replayed from the file, not from the seed.** So it stays valid when the draw changes. The model judges it again. `TestReplay` does that. It
  skips on a machine that was not told, passes if `MOUNTTEST_REPLAY` is not set, and does not clean up after dead runs.
- **`TestReplay` judges the history before it makes a mount.** It fails if a step is `opencreate`, since the model does not know that call and would skip
  it. Such a history is that of `TestOpenByCreate` (§14), and that test is run again. It also fails if a `delay` (§8) is below 0 or above 1 s.
- **The next run of `TestMount` deletes every kept run**, also one that `MOUNTTEST_REPLAY` points into. A clean-up with exceptions would leave things
  behind. So the README tells the reader to copy the history out first, or to run `TestReplay` alone.
- **Every part of a history is a history.** A step that is not possible, because its file is not open or §6 leaves it out, is skipped. So steps can be
  taken away freely.
- **Shrinking.** After a wrong result, the suite first drops every step after the failing one, and runs the rest again, up to 3 times. If the failure comes
  back, it takes away halves, quarters and so on down to single steps, and keeps each shorter history that still fails. Each try is a new run. It stops
  when no single step can go, or after 2 minutes, and reports the shortest one. If the failure does not come back, the report says so and has the whole
  history. A hang is never shrunk, since each try would take minutes.
- **"Did not come back" needs three whole repeats.** If the time is over before the last of them, the report says that, and not that the failure is gone.
- **A repeat or a shorter history can end in another class**: a hang, an end of strata, or an error of the harness. That can be a worse fault than the first
  one. So nothing is repeated or shrunk after it. That run gets a report of its own and is kept, with the logs of strata, as after a first failure. The last
  report names its failure and its directory (§11). A shorter history that was found before it still counts.
- **A run with a wrong result can fail a second time while it is ended** (§4). It is reported and kept in the same way, and nothing is run after it. That
  holds for the first run of a seed too, so its wrong result is not repeated. In a later run the wrong result still counts: a repeat shows that the failure
  came back, and a shorter history is the shortest one.
- **The first failure of any class is the last one looked for.** The suite repeats and shrinks only that one, and starts no other seed.

### 8. Crashes

Part K10 builds this section. A run has one crash. The seed picks the step. The signal is sent directly after an answer, or while a call is in flight.

**A crash is a step of the history**, with the kind `crash`. So a history with a crash is written down, run again and shrunk like every other. The step has
these fields:

| Field | Meaning |
|---|---|
| `signal` | `KILL`, `HUP`, `QUIT`, `ABRT`, `TERM` or `INT` |
| `lost` | The client is lost too |
| `during` | The next call of the history is in flight when the signal comes |
| `delay` | With `during`: the microseconds between the sending of that call and the signal |

- **The suite waits out a `delay` without sleeping.** On Linux a sleep of less than 1 ms can last 1 ms in Go (*Sources*), and a local bucket has often
  answered by then. So the suite asks the clock again and again. Of a longer `delay`, it may sleep all but the last 2 ms.
- **With `during`, the crash waits for the next step that is possible**, and that call is sent. If a restart, a new mount or the end of the history comes
  first, the signal is sent without a call in flight. So shrinking can take any step away. Such a crash is written down without `during` and `delay`, so
  that a replay does the same.
- **A history with a crash has no restart after step 200**, since the crash has its place. If the client stays, the history goes on, and ends with the new
  mount and the reading of the tree (§12). If the client is lost, the history ends with the judgement below, and later steps are skipped.

**What the harness offers for it.** These signatures are pinned, so that the harness and the tests can be written at the same time:

```go
// End sends the signal "KILL", "HUP", "QUIT", "ABRT", "TERM" or "INT" to strata and waits until it has ended.
// "TERM" and "INT" are a clean stop: it needs the status 0 and the record "clean shutdown", and has the limits,
// the failures and the rule M7 of Stop. Stop is End("TERM"). For the other four, strata must be gone within 10 s.
// How it ended is not judged, but for KILL: if another thing ended strata first, that is a failure of ClassEnded.
func (r *Run) End(signal string) error

// LoseClient takes the client away for good: it kills the workers, removes the mount by force, and takes another
// port for the next Start. No strata may run. After it come Start, Mount and NewWorker.
func (r *Run) LoseClient() error

// Send sends one call and does not wait for its result. After it comes Wait or LoseClient, and no other call.
func (w *Worker) Send(op Op) error

// Wait waits for the result of the call of Send, for at most Limit since Send. An End does not end the wait, and
// neither does a new Start. If strata ends without being asked, that is a failure of ClassEnded.
func (w *Worker) Wait() (Result, error)

// HasAnswer says whether the answer to the call of Send is here, and Wait has not taken it. It waits for nothing.
func (w *Worker) HasAnswer() bool

// Left names each process of the run that was still there after SIGKILL, with the words of the report.
func (r *Run) Left() []string
```

- **The order of a crash** is: `Note` with the step, `Send` if a call is to be in flight, `End`, `LoseClient` if the client is lost, `Start`, and then
  either `Wait` or `Mount` and `NewWorker`. `Do` stays as it is. If a clean stop is wrong, the failure names the step of the crash, also with a call in
  flight.
- **`LoseClient` does not wait for a worker before the mount is gone.** A worker that is killed closes its files, and that can wait in the kernel for a
  server that is dead. `umount -f` ends such calls. A worker that is still there 10 s after the `umount` is no failure (§4). The log of the test and the
  report name it.
- **Such a worker is expected now and then, and does no harm.** `umount -f` ends the calls that wait at that moment. A worker with more unsent data then
  begins the next call, and that one waits for ever (Assumption 41). It holds a little memory until the machine ends. It can only ask the old port, which
  this process gives to no strata again. A crash with such a worker takes 10 s longer.
- **After `End`, the log says whether the call was cut off**: it was, if `HasAnswer` is false then. This is only for the reader and for the rule below the
  table of rows. The judgement does not use it.
- **If a signal of a crash does not end strata within 10 s**, that is an error of the harness. A process that was started with `SIGHUP` ignored keeps
  ignoring it, so the way the suite was started can be the reason.

**What ends strata:**

| Kind | It is |
|---|---|
| `SIGKILL` | a crash |
| `SIGHUP`, `SIGQUIT`, `SIGABRT` | a crash too (ADR 0042, *What counts as a crash*) |
| `SIGTERM`, `SIGINT` | a clean stop. The log must have the record `clean shutdown`, and the status must be 0 |

**Which crashes run.** Each row is one run with a seed of its own, which is fixed. One more run has the new seed, which also picks the row:

| Signal | Client | A call in flight | `format3` | `format3-async` |
|---|---|---|---|---|
| `KILL` | stays | no | yes | |
| `KILL` | stays | yes | yes | |
| `KILL` | lost | no | yes | yes |
| `KILL` | lost | yes | yes | yes |
| `HUP` | stays | yes | yes | |
| `HUP` | lost | no | | yes |
| `QUIT` | lost | yes | yes | yes |
| `ABRT` | stays | no | yes | |
| `ABRT` | lost | no | | yes |
| `TERM` | stays | yes | yes | yes |
| `TERM` | lost | no | yes | yes |
| `INT` | stays | no | yes | yes |

- **Each line with a call in flight stands for three rows**, with a longest `delay` of 0, 300 and 1,000 µs. The `delay` is drawn from 0 to that number. So
  `format3` has 20 rows, and `format3-async` has 14.
- **At least one row must have cut off a call.** If none did, `TestCrash` fails, because its rows did not test what their names say. With a `delay` of 0
  the signal comes long before an answer can, so this does not depend on luck (Assumption 38).
- **These rows do not show for certain that a call was stored and not answered.** The build `late-answer` of §9 does.

**Three rules hold after a crash**, in addition to those of §6. Each is explained below:

| | Rule |
|---|---|
| C1 | If the client stays, nothing at all is lost |
| C2 | If the client is lost, names, types, modes and links are those of one moment, and no change that must be durable is missing |
| C3 | If the client is lost, the bytes and the size of a file are those that were confirmed, or later ones within the bounds below |

**The client stays (C1).** strata starts again at the same address, and the mount goes on. This is for a clean stop of each kind of mount, and for a crash
of `format3`. After a clean stop the same holds, and the rule is M7. The client still has what it did not store, and sends it again when the write verifier
has changed (RFC 1813 §3.3.7, §3.3.21). So **nothing at all may be lost**, and the model goes on as if there had been no crash. Only the call in flight has
more legal results. strata may have made it before the crash, and the client sends it again, because its first answer never came. The memory of answered
calls is gone after a restart (ADR 0002; RFC 1813 §4.5):

| Call in flight | Legal results | What is there afterwards |
|---|---|---|
| `mkdir`, `symlink` | success, `EEXIST` | the new object |
| `unlink`, `rmdir` | success, `ENOENT` | nothing |
| `rename` | success, `ENOENT` | the object at its new name only |
| make a file with `O_EXCL` | success. Its verifier is stored with the file (ADR 0041) | the new file |
| every other | as without a crash | as without a crash |

- **If the call must fail for another reason**, only that error is legal.
- **A second result is legal only if the model says that the call succeeds.** What is there afterwards is the same with both.
- **If the client stays, a `rename` of an open file is never the call in flight**, nor is one of a directory with an open file in it. While the crash waits
  for its call, such a step counts as one that is not possible, and is skipped. After `ENOENT` for it, the client has no name for a file that can still
  have unsent data. A later open with `O_TRUNC` can then show the old size, though strata is right (Assumption 36). If the client is lost, the step runs.
- **The tree is not read directly after the crash.** The client answers names and attributes from its memory for a while, so such a reading would show
  little. The new mount at the end of the history shows what was lost (§4). It then names M8 and not C1, as §6 says for M7.
- **A clean stop can cut a call too**, because strata takes no new call from the signal on. So the table holds for `SIGTERM` and `SIGINT` as well.

**The client is lost (C2, C3)**, by a forced unmount. strata gets the signal, then the worker is killed, and the mount is removed with `umount -f`. If it
is still there, `umount -f -l` follows. strata starts again **at another port**, and is mounted there. Linux shares nothing between mounts of two ports
(*Sources*), and nobody listens at the old one. So nothing that the old client still holds can reach the new strata. Then the suite reads the whole tree.
It goes by what the listings show and not by the model, and stops at 200 objects. Then it compares:

- **The namespace is that of one moment.** Let `n` be the last answered step. Then the names, types, modes, links and cuts must all be those after one
  step `k`, with `b ≤ k ≤ n`, or after a step of the call in flight, if there was one. For `format3`, `b` is `n`. After a clean stop, `b` is `n` for
  `format3-async` too. The suite tries each `k`, the latest first, and accepts the first that fits (ADR 0042 §3, ADR 0068 §6).
- **A call sent with `during` always counts as in flight**, also if its answer came before the signal. That can only make the suite milder.
- **If no `k` fits**, the rule is C3 if the names, types, modes and links of some `k` are right, and only bytes, a size or a read of a file are wrong.
  Otherwise it is C2. For C3 the text is that of the latest such `k`, and for C2 that of the latest `k` of all. The failure names the read that shows the
  difference.
- **`lstat` and the read of a file must give the same size**, since nobody changes the file any more. If they differ, that is a wrong size like any other.
- **To make a file with `O_EXCL` is two steps here.** The client sends the mode in a second call (`fs/nfs/nfs3proc.c`), and a point can come between the
  two. After the first, the file is there with any mode. After the second, it has its own. If the call was in flight, the file is empty after the first.
  If the call was answered, the bytes are judged as for every other `k` (Assumption 34).
- **A file with any mode can be one that its owner may not read.** So if `lstat` shows a mode without 0400 for the file after the first of the two steps,
  `EACCES` is legal for the read of that file. Its size is judged all the same.
- **For `format3-async`, `b` is the last write that a later `fsync` or `close` of its file confirmed**, or 0. Some `COMMIT` or stable `WRITE` came after
  that write, and it stored every change that was answered before (ADR 0068 §6). The step of the `fsync` itself would be too strict. The client can have
  sent the data and the `COMMIT` before it, and then an `fsync` sends nothing. A write counts only if no cut of the same file stands between it and the
  `fsync`. A client may throw away data that a cut has taken, and then it sends nothing for it.
- **An earlier clean stop in the history also sets `b`**, to its own step. **A new mount does not.** strata does not stop for it, and `UMNT` changes
  nothing there. The suite has closed every file before it (§4), so the client has nothing left to send, and no `COMMIT` comes (Assumption 35). Those
  closes count as every other `close` does: they confirm the data, and set `b` to the write that they confirmed.
- **Data is confirmed by a successful `fsync` or `close`** of a file, for all that was written to it before, through any open file.
- **An `append` of the suite confirms too**, since it opens the file, writes and closes it.
- **Of data that was not confirmed**, each byte may be the confirmed one or that of any later write to its place. Beyond the confirmed size it may also be
  zero. The size may be any from the smallest to the largest that the file has had since then.
- **A cut is a change of attributes.** After an answered `truncate` to `s`, the size `s` is confirmed as the row of §5 says, and so are zeros from `s` on.
  Bytes below `s` stay as they were judged. **A cut to the size that the file already has confirms nothing**, because the client sends nothing for it.
- **A cut after `k` was not made**, so the bytes and the size are judged without it. A `fsync` or `close` after such a cut confirms only the bytes below
  its size `s`. For the rest of the file, what was legal before the cut stays legal. This can happen only with `format3-async`.
- **An error is never the content of a file.** Each read must succeed, but for the one `EACCES` above.

### 9. Builds with a fault

Part K10 builds this section too. A suite that never fails proves nothing. So it must fail with strata builds that have a fault on purpose.

- **A fault is a patch**, `mounttest/faults/<name>.patch`. The released source has no switch, no build tag and no variable for it.
- The harness copies the source tree without `.git` into a directory for temporary files, applies the patch there with `git apply`, and builds strata from
  the copy. It also leaves out every directory below the source that has an entry named `.git` directly in it, since that is a checkout of its own. The
  worktrees of a checkout can hold gigabytes. The harness never changes the checkout. Nothing is mounted in the directory of the copy. The function is
  pinned, and works on every system:

  ```go
  // BuildFault copies the source tree at source, without .git and without each directory below source that has an
  // entry named .git directly in it, into a new directory below dir, applies the patch there, and builds
  // ./cmd/strata from it. It gives the absolute path of the binary. All paths are absolute. A patch that does not
  // fit, a tree that does not build and a passed limit are errors of ClassHarness.
  func BuildFault(source, patch, dir string) (binary string, err error)
  ```

- **`git` must not find a repository there.** Inside one, `git apply` passes over files outside the current directory without an error, and the build would
  have no fault. So the harness sets `GIT_CEILING_DIRECTORIES`.
- **A patch that no longer fits fails the job**, and so does a copy that does not build. A test that needs no mount builds both, so the merge bar on the Mac
  notices it too. Whoever changes the code under a patch also renews the patch, in the same pull request.
- **A fixed history for each fault must end with a wrong result, by the rule that the fault breaks** (§6, *Which rule a failure names*). `git apply` also
  applies a patch at another line if the same lines stand there. So a patch could quietly make another fault, and then another rule would be broken. A
  hang, an end of strata or an error of the harness does not count as found either.
- **The random histories must find `lost-truncate` too**: one of the seeds 1 to 3, with a wrong result by any rule. It is not shrunk there. Shrinking is
  tested on made-up faults, in memory and on the local disk.
- These builds promise `format3`, whatever `MOUNTTEST_KIND` says.

| Fault | What it does | The patch | The fixed history | The rule |
|---|---|---|---|---|
| `lost-truncate` | A cut is answered and not made | `internal/bucketfs/setattr.go`, `setAttributes`: `Resize` is called only if the new size is not smaller | make a file, write 5,000 bytes, close, `truncate` to 100, read all | M2 |
| `answer-before-stored`, the client stays | A change of the namespace is answered before its consistency point | `internal/bucketfs/mutate.go`, `namespaceCall`: `Waits` is always false | `mkdir`, a crash by `KILL`, list the root | C1 |
| `answer-before-stored`, the client is lost | the same | the same | `mkdir`, a crash by `KILL` with a lost client | C2 |

- **Why M2.** Each cut of a client goes through `setAttributes`, also that of an open with `O_TRUNC`. With the patch the file keeps its bytes and its size.
  The last thing that happened to it is the `truncate`, so the rule is that of the comparison.
- **Why C1 and C2.** `mkdir` waits for nothing any more, so its change is only in the memory of strata when the answer comes. The next point comes up to
  5 s later. `KILL` comes at once and takes the change away. The client has not listed the root before, so it must ask strata. Nothing happened to the name
  after the crash, so the crash names the rule.
- **A point can come in just that moment**, about one time in a thousand by the numbers. Then the change is stored and the history passes. So each of the
  two runs up to 3 times, until the fault is found.

The third of #325, a `rename` that is not atomic, waits for v0.5.

**One patch makes no fault: `late-answer`.** A crash between the storing of a change and its answer is the case for which the second results of §8 exist. On
a local bucket that moment is too short to hit by a `delay`. So this strata waits 1 s before it answers a call that waited for its point. All else is as in
the release, and it promises `format3`.

- **The patch** is in `internal/bucketfs/mutate.go`, `applyThen`: a sleep of 1 s directly after `f.points.Wait`.
- **`TestACallStoredAndNotAnswered` runs these fixed histories.** Each has a crash by `KILL` with a `delay` of 500,000 µs. A call before the crash makes
  what the call in flight needs. If the client stays, a new mount ends the history:

  | Client | Before | The call in flight | What shows that it was stored |
  |---|---|---|---|
  | stays | nothing | `mkdir d` | its result is `EEXIST` |
  | stays | nothing | `symlink l` | its result is `EEXIST` |
  | stays | `mkdir d` | `rmdir d` | its result is `ENOENT` |
  | stays | `symlink l` | `unlink l` | its result is `ENOENT` |
  | stays | `symlink l` | `rename l` to `m` | its result is `ENOENT` |
  | stays | nothing | make the file `f` with `O_EXCL` | nothing: its result is success in both states |
  | lost | nothing | `mkdir d` | the root lists `d` |
  | lost | `symlink l` | `unlink l` | the root does not list `l` |
  | lost | nothing | make the file `f` with `O_EXCL` | the root lists `f` |

- **Each history must be legal, its call must be cut off, and the last column must be true.** A result that is not legal fails the test at once. If only
  one of the other two is missing, the history runs again, up to 3 times in all. If it is still missing then, the test fails. For the file with a client
  that stays, a cut call and success are enough.
- **So the suite accepts a second result because it is right, and CI shows it on each pull request.** This also tries Assumption 13 on a real client: the
  new mount and the reading before it compare the names after `EEXIST` and `ENOENT`.

### 10. Known differences

`known_test.go` has a list. An entry names the test, the kind of mount, and the open issue. The test runs as always:

- If it fails with a wrong result, that is noted with the number of the issue, and the run goes on.
- **If it passes, the run fails**, and says that the entry must go.
- A hang, an end of strata, or an error of the harness is never a known difference.

Only a test with fixed steps can have an entry. If a random history meets a known defect, the draw leaves that case out, and a fixed test with an entry
keeps it. The list is empty at first.

### 11. What a report contains

- the class: a wrong result, a hang, an end of strata, or an error of the harness. The last one is no statement about strata;
- the step, the call, what came, what was legal, and which rule of §6 or §8 says so. For wrong bytes, the first offset, both values and the length;
- the seed, the kind of mount, the shortest history and the command that runs it again;
- the output of `strata --version`, the Go version, the release of the kernel, and the mount options from `mountinfo`;
- the last 200 lines of each log of strata, or 2,000 after a hang.

It goes to the output of the test and to `report.txt`. It is written before the run is closed and before anything is repeated, and once more after
shrinking. The second one replaces the first in `report.txt`, and both are in the output of the test.

**A run with a second failure** (§7) has one report, and its class and text are those of the second failure. So the logs have 2,000 lines after a hang.
The line `other:` has the wrong result.

**Two failures can differ**, that of the run that failed first and that of the shortest history. The first report is about the first run. In the second one:

- the class, the step, the call, the rule and the text belong to the steps that it shows, so to the shortest history;
- the line `first:` has the failure of the run that failed first. It is there only if the failure came back;
- the line `other:` has the failure of a repeat or a shorter history that ended in another class, or its second failure (§7). `kept in:` has the directory
  of that run. Both are there only if there was one. Its own report is in that directory, and above in the output of the test;
- the line `repeated:` has one of these texts, which are pinned:

| What came of the repeats | The line |
|---|---|
| None yet, or a run that is not repeated | `repeated: not tried` |
| The failure came back | `repeated: yes, the failure came back` |
| Three whole repeats passed | `repeated: no, the failure did not come back` |
| The time was over first | `repeated: no, the time was over first` |
| A repeat ended in another class first | `repeated: no, a repeat ended in another way` |

- the logs of strata, and `history.jsonl` in the kept directory, are those of the run that failed first. The report says so.

**It never contains** the environment, the name of the machine, or bytes of files beyond the 16 around the first difference. The first version knows no S3
store, and gives strata no credentials (§3), so no log can hold a key, a bucket name or an endpoint. A later part that uses a store must replace all three
in every line before it writes them, and must test that.

### 12. The short job

The job `mounttest (linux/amd64)` runs on each pull request and each push to `main`, on `ubuntu-24.04`. ADR 0034 rules it like the other jobs.

**One budget of time.** `go test` ends a test that passes its `-timeout` without any clean-up or report, so that must never happen. The suite has
`-timeout 14m`, and **starts no step in the last 7 minutes of them**. So each step that it starts has its full limit. A call that hangs takes 3 minutes,
and the facts, the forced unmount, the stop and the report take less than 4 more.

- **A run that passes needs far less.** In the first run of all parts, on 2026-12-30, the step of the harness took 41 s, that of the suite 53 s, and that of
  `format3-async` 9 s. The whole job took 2 min 19 s. The rows and the build that came after that run add 1 to 2 minutes by my calculation. So the job
  stays within the 10 minutes that #325 sets. The rest of the limits is only for a failure.
- If the time is over in the middle of a seed, that is an error of the harness, so that nobody takes fewer steps for a pass. A repeat or a try to shrink
  that is not finished by then does not count.
- The tests of the harness itself run before, by a command of their own, which has `-timeout 14m` too. Each of them that mounts makes its run only if 8
  minutes are left, since the limits of the longest one add up to somewhat more than 7. Otherwise it fails.
- **A crash is one step of the budget**, with all that belongs to it. Its longest way is a clean stop of 90 s, the end of a worker, a forced unmount with two
  commands, a start and a mount. That is about 6 minutes, so it fits into the 7.
- **The harness gives each command of a build with a fault a limit**: 60 s for `git apply`, and 180 s for `go build`.
- The job's own limit is above the sum of the limits of its steps: 50 minutes, and 70 from K10 on.

**What runs:**

1. The histories of the seeds 1, 2 and 3 on the runner's own disk (§6).
2. The histories of the seeds 1, 2 and 3, and of one new seed, on a mount. Each has a clean stop and a new start under the mount after step 200, and at
   its end a new mount. The whole tree is compared directly before that mount and after it.
3. From K10 on: one crash with a fixed seed for each row of §8, one with the new seed, the builds of §9, and the fixed test of §14. The build `late-answer`
   runs here too, with the kind `format3`.
4. From K10 on, a second step of the job with `MOUNTTEST_KIND=format3-async` and a budget of its own. It runs `TestLocalDirectory`, `TestMount` and
   `TestCrash`, and names them with `-run`, so that no test skips.

- The new seed is random and is printed before it is used. **A failure from it is real**, also if the pull request did not cause it. It gets an issue with
  the report, and its shortest history becomes a fixed test. After that, the job may be started again.
- The job fails if a test skipped, as `s3 (minio)` does, so that a run which tested nothing cannot pass.
- An error of the harness fails the job too. It is an error to be fixed, and nobody may start the job again only to get rid of it.

**`go test ./...` in `mounttest/` on any machine** runs the tests of the model and the harness that need neither a mount nor Linux. The merge bar runs them
on the Mac, with `go vet` for both systems, since most of the harness is compiled only for Linux.

### 13. State machines and policies

- **The policy rule does not reach the suite.** Nobody asks it for permission to do something. §2 is a refusal to its own operator.
- **The state rule reaches the harness**, because a run has named states: made, serving, mounted, stopped. This ADR exempts it (E34). The module cannot
  import `internal/fsm`, by the owner's decision, and a copy of that package would have to be kept equal. A table would also guard the wrong thing. What
  matters is what the kernel says, and not what the harness remembers. So before each step it asks `mountinfo`, the process and the lock, and a step that
  does not fit gives an error.

### 14. What is not covered

- What these parts leave out: a reset of the machine, macOS, several clients or processes, `--read-only`, a store that fails, S3, encryption, compression,
  long runs, scale, times, and the outside tools. All of them are in #325.
- What §6 leaves out.
- **Whether a local bucket survives a loss of power.** `kill -9` leaves the page cache of the system alone, so a missing `fsync` of the bucket's own files
  does not show.
- **What only a call that Linux never sends can show.** The tests of `internal/nfs` do that.
- **One case of test 9 of ADR 0077 §9**: a file that is opened with `O_CREAT` through a symbolic link. By ADR 0077 §5 some releases of the client fail
  there, so the suite could call a right strata wrong. It stays a test by hand. The other cases come with K10 as one fixed test, `TestOpenByCreate`. It runs
  on the local disk and on the mount, and its results come from open(2): a file that is there is opened and keeps its bytes, or loses them with `O_TRUNC`,
  also in a directory without write permission. A new name in such a directory gives `EACCES`. A new file with the mode 0444 can be written through the
  open that made it, and a second open for writing gives `EACCES`. On a machine that was not told, the whole test skips, also its part on the local disk:
  root in a container gets no `EACCES`.
- **That a call is answered before the last point of a clean stop.** `SIGTERM` with a call in flight runs here (§8), but it cannot see the order of the two:
  a call that got no answer is sent again. A test of `cmd/strata` holds a read of the store and sees it.

### 15. The parts

| Part | Holds | Waits for |
|---|---|---|
| K7, done | §1 to §7, §10 to §13, against `blobfs` | this ADR |
| K9, done | The kind `format3` in place of `blobfs` in the job | K7, and the cutover |
| K10, done | §8, §9, the kind `format3-async`, and `TestOpenByCreate` | K9 |
| K10b | The rows with three delays, `HasAnswer`, `Left`, and the build `late-answer` | K10 |

## Assumptions

Each is mine, unless it says otherwise.

1. **The module path** `stratafs.test/mounttest`. The owner said only that it is outside `strata/`.
2. **The limits of §4.** They come from the ADRs named there, with some room. 180 s for a call holds for a store that is away, which cannot happen with a
   local bucket. A shorter one would find a hang sooner, and would call a runner that stands still a fault of strata.
3. **The numbers of §7 and §12**: 400 steps, 64 objects, 1 MiB, 2 minutes, 3 repeats, 14, 7 and 8 minutes. The four seeds of
   `TestMount` took about 3 s together in the first runs in CI. If the seeds ever do not fit into the 7 minutes, fewer steps come before fewer seeds.
4. **The ports 20500 to 29999.** Linux takes a client's port from 32768 to 60999 by default. 20490 is left out, because it is strata's own default.
5. **One process at a time.** The owner's list asks for it. Two processes would need a model of legal orders.
6. **`close` confirms data as `fsync` does.** The FAQ of the Linux client says that it uses `COMMIT` in both, and the client's source does so. A `close`
   does not wait on a local filesystem, but there is no crash there.
7. **The port keeps two mounts apart.** I read that in the client's source of version 6.12. The runner's kernel is newer.
8. **A call on NFS is ended only by a signal that kills.** The client's source waits so. The worker also switches off Go's own signals for its goroutines,
   so `EINTR` is not legal in any result.
9. **The local filesystem of the runner is a good judge of the model** (§6). It is ext4 on Ubuntu, as far as I know.
10. **A failure of a new seed blocks the pull request** until its issue is there and the job was started again. The other way, a warning only, would be
    read by nobody.
11. **`format3-async` gets no crash with a client that stays**, but for the clean stop. With that promise strata may lose names that the client still
    remembers, and no document says what a program then sees. `blobfs`, for which this was written first, is gone (§5).
12. **No artifact is uploaded.** ADR 0034 §4 permits two actions, and the report is short enough for the log.
13. **After `EEXIST` or `ENOENT` for a call that was in flight, the client shows the new names at once** (§8). The source of version 6.12 reads so: it drops
    what it knew of the name after such an error, and takes the new attributes of the directories from the reply (*Sources*). The runner's kernel is newer.
    The first run of K10 did not try it, since it probably cut off no call. `TestACallStoredAndNotAnswered` does (§9). If it shows an old name for a while,
    this ADR decides again, and the suite does not simply wait.
14. **The last event names the rule** (§6). A fault can still get another name if the 2 minutes to shrink are over before the step that does not matter is
    gone. Then the report says too little, and the run fails all the same.
15. **The tree is read twice around a new mount.** That is at most 129 calls more in a history of at most 64 objects. If the seeds do not fit into the 7
    minutes, Assumption 3 holds.
16. **One look at the budget is enough for the `umount` and the stop** (§4). They have 70 s and 100 s, and together less than the 180 s of one call. Each
    close before them is a call and has a look of its own.
17. **The last report shows the shortest history's failure and not the first one.** A step, a call and a rule that belong to different histories would
    mislead the reader.
18. **The rule goes by the path that an object has at the call that shows the fault** (§6). A `rename` counts as a change of both paths and of all below
    them. A call that failed counts for the same paths as one that succeeded, so also for what is below them. If the failed call has nothing to do with the
    fault, shrinking takes it away, and with it the name M3.
19. **A clean-up has no limit for all commands together.** A dead run has one mount, so more than two commands are not expected.
20. **Another class ends the shrinking too**, and not only the repeats (§7). The shortest history can then be longer than needed. A second fault with its
    logs is worth more, and each further hang would cost minutes.
21. **The client can answer an `lstat` from its memory directly after a `chmod`** (§4). After a restart that memory can have expired, and a new mount has
    none (§6). nfs(5) says that the client keeps the attributes of a file for at least 3 seconds by default. That this holds after a `chmod` too, and that a
    restart can take longer, is my reading. Nobody has tested it on a mount.
22. **The names C1 to C3** (§8). The rules are those that §8 had before.
23. **A second failure stops everything, also after the first run of a seed** (§7). The wrong result is then neither repeated nor shrunk. A second fault with
    its logs is worth more, and each further run could hang again. The kept history can still be run again by hand. A second wrong result costs no time, so
    it stops nothing.
24. **A close that fails after a wrong result is not judged** (§4). It can be a consequence of the first fault, and no document says what is legal then. The
    reader sees it in the history.
25. **The rows of crashes** (§8). Each signal comes at least once, and `KILL` with both clients, with and without a call in flight. All 24 combinations would
    find little more, since strata does not tell the signals of a crash apart.
26. **A history ends after a lost client.** To go on, the model would have to take over what it read, and a later failure would be hard to read.
27. **A call in flight can take some seconds.** The client waits 3 s before it connects again to a server that has closed the connection, and longer after
    each try that fails. In the first run, two crashes in one test of the harness took 6.1 s together, so about 3 s each. A whole history whose crash cuts
    off no call takes about 0.7 s.
28. **The restart at the same port works at once**, though connections of the old process are still in the state `TIME_WAIT`. Go sets `SO_REUSEADDR` for a
    listener, and Linux then refuses only a port with an active listener. Every history of `TestMount` has such a restart today.
29. **A port whose client was lost is not used again** by the same process (§3). Another process could draw it, one time in 9,500. The handles that the old
    client then sends have a random generation, so strata refuses them.
30. **A disk that stands still for a minute fails a clean stop.** strata then ends with the status 1, which is right (ADR 0068 §6), and the suite calls it M7.
    The log of strata shows it, by `a consistency point has run for 30 s`. No rule was made for this, since a milder one would hide a stop that hangs.
31. **A crash is drawn with a `delay` of at most 1 ms** (§8). The first run had up to 3 ms, and slept. Its four crashes in `format3` and `format3-async`
    with a call in flight and a client that stays had delays of 232, 910, 1,120 and 2,566 µs. None took the 3 s of Assumption 27, so each call was
    probably answered first. An answer on the runner thus seems to take less than about 1 ms. Nobody has measured it directly.
32. **One run in a thousand of `answer-before-stored` passes** (§9). It is my estimate: a few milliseconds out of the 5 s between two points.
33. **`SIGKILL` alone is checked for its cause** (§8). After `SIGQUIT` and `SIGABRT` a Go program ends with a dump, as it does after a panic, so the two
    look alike.
34. **After a lost client, the bytes and the names are judged apart** (§8). By ADR 0068 §6 what survives is the state of one moment. So a byte of a write
    also shows that every change answered before that write is there. The suite does not use that, and accepts a later write beside earlier names. This is
    milder than the promise, and cannot call a right strata wrong. A strata that stores data ahead of names would not be found by it.
35. **An unmount after all files were closed brings no `COMMIT`** (§8). That is my reading, from Assumption 6: each `close` has already sent and committed
    the data. Nobody has checked it on a mount. If a `COMMIT` does come, more is durable than the suite asks for. Then the rule is only too mild, and
    cannot call a right strata wrong.
36. **An open with `O_TRUNC` can keep the old size after a `rename` that was sent twice** (§8). Nobody has seen it: it is a reading of the client's source.
    The client has no name for the file, so it sends a `CREATE` with the size 0 and takes the file for a new one (ADR 0077, *Context*). Then the kernel
    does not truncate. The client does not take the smaller size of the reply while the file has unsent data. What the suite loses is small. For strata a
    `rename` is the same with an open file as with a closed one. A crash directly after the answer to such a `rename` still runs, and so does one with a
    lost client while it is in flight.
37. **A `delay` of at most 1 s in a history that is replayed** (§7). A drawn one is at most 1 ms, and those of §9 are 500 ms. The limit only stops a
    mistake in a file that was edited by hand, since §4 allows no wait without a limit.
38. **The limits 0, 300 and 1,000 µs** (§8). At 0, the signal follows the call within some tens of microseconds, and an answer needs a request over TCP and
    a new object `fsinfo`. The other two are there to hit the time between. `format3` has five rows with 0, and `format3-async` has three. That all of
    them miss would need a runner that stops the suite each time between two lines of code.
39. **The numbers of `late-answer`** (§9): 1 s, 500 ms and 3 tries. The point must be stored within 500 ms, and the harness must not stand still for another
    500 ms. On the runner a point takes about a millisecond. Two more tries cover a runner that is slow for a moment.
40. **A call is cut off if its answer is not there once strata is gone** (§8). An answer that strata sent in its last microseconds could still be on its
    way to the harness. Then the log says "cut off" for a call that was answered. In §9 there are 500 ms between the two, so this cannot happen there.
41. **Why a killed worker can stay** (§8). `KILL lost` of the first run took 10.8 s, and every other lost client less than 1 s. The time fits the 10 s for
    which the harness waits for a worker. The client's source says that a forced unmount ends the calls that wait (*Sources*). That a worker begins new ones
    afterwards is my reading, and nobody has looked at such a process. Another `umount -f` in a loop could shorten it. It was not chosen, since the
    worker does no harm and the job has the time.
42. **What `late-answer` does not cover** (§9). A `chmod` or a cut that was stored and not answered gives success in both states, so it shows nothing. The
    drawn rows can still hit one. A clean stop is not tried with this build, since strata answers what it has begun.

## Alternatives considered

- **`O_DIRECT` in place of dropping the kernel's caches**, which the job `mount` does as root. Chosen, since it needs no right beyond `mount`.
- **Calls made by the suite's own process, with a timer.** A thread that waits for a dead mount cannot be ended, and the process could then not exit.
- **A model that accepts several results where the client is in doubt.** Milder rules hide faults. To leave a case out is honest, and §6 lists each.
- **A switch in strata for the faults.** The owner excluded it. A release would contain a way to lose data.
- **Faults as mutations made by a tool.** They need no upkeep, but most of them say nothing about lost data.
- **Replay by the seed alone.** Each change of the draw would make old seeds mean something else.
- **`--async-namespace` in place of the patch `answer-before-stored`.** The flag does the same thing and needs no patch. But then the build under test would
  have no fault, and the suite would not show that it judges a mount without the flag.
- **A call of the harness that does a whole crash.** It would hide the order of the steps from the history and from the tests. Four small functions show it.
- **To read the tree directly after a crash with a client that stays.** See §8.
- **To watch the bucket and send the signal when `fsinfo` changes.** It would hit the moment before the answer only sometimes, and the suite would have to
  know the format of the bucket.
- **To repeat a drawn crash until it cut off a call.** The `delay` of a history would then not say what happened, and a replay would do something else.
- **To stop strata with `SIGSTOP` before the call.** A test of the harness does it. Such a strata has never stored the call, so it cannot give the state
  that matters.
- **To import `internal/fsm` by a `replace` line.** Go refuses an internal package of another module, and the owner wants none.

## Consequences

- A fault in the order of plain calls is found on the pull request that makes it, with a short history.
- Each pull request has one more job of about 3 to 5 minutes, beside the others (§12). A failure can take up to 70.
- Whoever changes what a call through the mount gives must change the model too, and name the document.
- From K10 on, a change to the code of a cut or of an answer can break a patch, and then the patch must be renewed.
- A change to the mount command or to the records of start and stop must be made in the harness too, as in the job `mount`.
- **Hard to change later:** the format of a history, since fixed tests keep old ones. New fields may be added.

## What this does not decide

- Whether the ruleset of `main` requires the job. That is the owner's setting.
- How the suite meets an S3 store, a second client, a proxy, macOS or FUSE.
- The machine for the long runs.

## Sources

Read on 2026-12-29, through a tool that summarises, and quotes in part. Read on 2026-12-30: the last six entries, `fs/namei.c`, `nfs_update_inode` in
`fs/nfs/inode.c`, and `nfs_umount_begin` in `fs/nfs/super.c`.

- **nfs(5)**, <https://man7.org/linux/man-pages/man5/nfs.5.html>. Of the caches: the client checks a file at `open` and sends its changes at `close`. Of
  `hard`: it retries for ever. (M1, M7) Of `acregmin`: "The minimum time (in seconds) that the NFS client caches attributes of a regular file before it
  requests fresh attribute information from a server", with "a 3-second minimum" by default. (§4, Assumption 21)
- **RFC 1813**, <https://www.rfc-editor.org/rfc/rfc1813.txt>. §4.11: "The NFS version 3 protocol does not define a policy for caching on the client or
  server." §3.3.7, of the write verifier: "a cookie that the client can use to determine whether the server has changed state". §3.3.14: "the operation is
  required to be atomic to the client." §3.3.2: "A failed SETATTR may partially change a file's attributes." §4.5, of the memory of answered calls: it
  "does not guarantee against these destructive side effects in all failure modes." (M1, M3, M5, §8)
- **POSIX.1-2024, `write()`**, <https://pubs.opengroup.org/onlinepubs/9799919799/functions/write.html>: a later read shall "return the data specified by
  the write() for that position". (M2)
- **lseek(2)**, <https://man7.org/linux/man-pages/man2/lseek.2.html>: reads of a gap "return null bytes". (M2)
- **rename(2)**, <https://man7.org/linux/man-pages/man2/rename.2.html>: the errors of §6, and "it will be atomically replaced". Also: "On NFS filesystems,
  you can not assume that if the operation failed, the file was not renamed." (§6, §8) `EISDIR`: "newpath is an existing directory, but oldpath is not a
  directory." `ENOTDIR`: "oldpath is a directory, and newpath exists but is not a directory." And: "If oldpath refers to a symbolic link, the link is
  renamed". So a link counts as what is no directory. (§6)
- **rmdir(2)**, <https://man7.org/linux/man-pages/man2/rmdir.2.html>, of `ENOTDIR`: "path, or a component used as a directory in path, is not, in fact, a
  directory." **POSIX.1-2024, `rmdir()`**, <https://pubs.opengroup.org/onlinepubs/9799919799/functions/rmdir.html>: "If path names a symbolic link, then
  rmdir() shall fail and set errno to [ENOTDIR]." (§6)
- **The race detector of Go**, <https://go.dev/doc/articles/race_detector>: `atexit_sleep_ms`, 1000 by default, is how long the main goroutine sleeps
  before it exits. `exitcode` is 66 by default. (§3)
- **unlink(2)**, <https://man7.org/linux/man-pages/man2/unlink.2.html>, of `EISDIR`: "This is the non-POSIX value returned since Linux 2.1.132." (§6)
- **open(2)**, <https://man7.org/linux/man-pages/man2/open.2.html>: "O_DIRECT I/O will bypass the page cache only on the client", and "The Linux NFS client
  places no alignment restrictions on O_DIRECT I/O." (§6)
- **fsync(2)**, <https://man7.org/linux/man-pages/man2/fsync.2.html>: a separate `fsync` is needed for the entry in a directory. By ADRs 0042 and 0068 one
  is not needed on strata. (§8)
- **flock(2)**, <https://man7.org/linux/man-pages/man2/flock.2.html>: the lock ends when all its descriptors are closed. (§3)
- **umount(8)**, <https://man7.org/linux/man-pages/man8/umount.8.html>: `-f` "does not guarantee that umount command does not hang"; after `-l`, "Remounts
  of the share will not be possible." So a run mounts at another port after a crash. (§8)
- **proc_pid_mountinfo(5)**, <https://man7.org/linux/man-pages/man5/proc_pid_mountinfo.5.html>: the fields of a line. (§3)
- **The FAQ of the Linux NFS client**, <https://nfs.sourceforge.net/>. A1: "Version 3 clients use COMMIT operations when flushing safe asynchronous writes
  to the server during a close(2) or fsync(2) system call". D2, of a file removed while open: the client "renames it to a special name that looks like
  ".nfsXXXXX"". (§6, §8, Assumption 6)
- **Linux 6.12, `fs/nfs/unlink.c`**, <https://raw.githubusercontent.com/torvalds/linux/v6.12/fs/nfs/unlink.c>: the hidden name, which goes "once the last
  reference to it is put." (§6)
- **Linux 6.12, `fs/nfs/inode.c`**, <https://raw.githubusercontent.com/torvalds/linux/v6.12/fs/nfs/inode.c>: `nfs_setattr` writes a file's changes before
  the `SETATTR`, and sends none if nothing changes. `nfs_update_inode` takes the size of a reply only "if (!nfs_have_writebacks(inode) || new_isize >
  cur_isize)". (§8, Assumption 36)
- **Linux 6.12, `fs/namei.c`**, <https://raw.githubusercontent.com/torvalds/linux/v6.12/fs/namei.c>: for a file with `FMODE_CREATED`, `do_open` says
  "Don't check for write permission, don't truncate". (Assumption 36)
- **Linux 6.12, `fs/nfs/nfs3proc.c`**, <https://raw.githubusercontent.com/torvalds/linux/v6.12/fs/nfs/nfs3proc.c>: a `SETATTR` follows an exclusive
  `CREATE`, and the wait after `JUKEBOX` ends only for a fatal signal. (§8, Assumption 8)
- **Linux 6.12, `fs/nfs/super.c`**, <https://raw.githubusercontent.com/torvalds/linux/v6.12/fs/nfs/super.c>: `nfs_compare_super_address` compares the
  ports, and two mounts share only if they are equal. (§8, Assumption 7) `nfs_umount_begin` ends the calls that are pending at that moment, with the
  comment "-EIO all pending I/O". (§8, Assumption 41)
- **Linux 6.12, `fs/nfs/file.c` and `fs/nfs/write.c`**, <https://raw.githubusercontent.com/torvalds/linux/v6.12/fs/nfs/file.c> and
  <https://raw.githubusercontent.com/torvalds/linux/v6.12/fs/nfs/write.c>: `close` calls `nfs_wb_all`, which writes and then calls `nfs_commit_inode`.
  (Assumption 6)
- **Linux 6.12, `fs/nfs/direct.c` and `fs/nfs/io.c`**, <https://raw.githubusercontent.com/torvalds/linux/v6.12/fs/nfs/direct.c> and
  <https://raw.githubusercontent.com/torvalds/linux/v6.12/fs/nfs/io.c>: a direct read first calls `nfs_start_io_direct`. That calls `nfs_sync_mapping`
  if the file had other reads or writes since the last direct one. (§6)
- **RFC 6761 §6.2**, <https://www.rfc-editor.org/rfc/rfc6761.txt>: the names below `test.` are reserved, and no registry gives one to anybody. (§1)
- **Linux, `ip_local_port_range`**, <https://docs.kernel.org/networking/ip-sysctl.html>: "The default values are 32768 and 60999 respectively."
  (Assumption 4)
- **Linux 6.12, `fs/nfs/dir.c`**, <https://raw.githubusercontent.com/torvalds/linux/v6.12/fs/nfs/dir.c>: after an error of `mkdir` or `symlink` the client
  drops the name with `d_drop`. After `ENOENT` for `unlink`, `rmdir` and `rename` it forgets the old name and gives the error to the program. A name that
  it knows to be missing is asked for again when the attributes of the directory have changed. (§8, Assumption 13)
- **Linux 6.12, `net/sunrpc/xprtsock.c`**, <https://raw.githubusercontent.com/torvalds/linux/v6.12/net/sunrpc/xprtsock.c>: `XS_TCP_INIT_REEST_TO` is
  `(3U * HZ)`, and "If the server closed down the connection, make sure that we back off before reconnecting". (Assumption 27)
- **socket(7)**, <https://man7.org/linux/man-pages/man7/socket.7.html>, of `SO_REUSEADDR`: "a socket may bind, except when there is an active listening
  socket bound to the address." **Go 1.24, `net/sockopt_linux.go`**,
  <https://raw.githubusercontent.com/golang/go/go1.24.0/src/net/sockopt_linux.go>: a listener gets this option. (Assumption 28)
- **Go, `os/signal`**, <https://pkg.go.dev/os/signal>: "A SIGHUP, SIGINT, or SIGTERM signal causes the program to exit." `SIGQUIT` and `SIGABRT` do so "with
  a stack dump". Of a program started with `SIGHUP` or `SIGINT` ignored: "they will remain ignored." (§8, Assumption 33)
- **git-apply(1)**, <https://git-scm.com/docs/git-apply>: "When running from a subdirectory in a repository, patched paths outside the directory are
  ignored." And it "by default fails the whole patch and does not touch the working tree when some of the hunks do not apply." (§9)
- **Go 1.24, `runtime/netpoll_epoll.go`**, <https://raw.githubusercontent.com/golang/go/go1.24.0/src/runtime/netpoll_epoll.go>: `netpoll` turns a wait of
  less than 1 ms into `waitms = 1`, so a program that has nothing else to do wakes up after 1 ms. (§8)
