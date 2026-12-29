# strata

[![ci](https://github.com/einot/StrataFS/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/einot/StrataFS/actions/workflows/ci.yml)

A proof-of-concept filesystem for Linux and macOS that stores itself in an
S3-compatible bucket and mounts as a normal filesystem — no kernel extension,
no FUSE, no admin install.

```
$ strata --bucket s3://my-filesystem --endpoint https://objectscale.example.net --path-style
$ sudo mount -t nfs -o vers=3,tcp,port=20490,mountport=20490,noresvport,nosuid,nodev,nolocks,locallocks 127.0.0.1:/ /tmp/strata-mnt
$ cp ~/big-video.mov /tmp/strata-mnt/
```

These are the macOS mount options; *Running it* gives the Linux ones.

> **Where this is going:** [docs/DESIGN.md](docs/DESIGN.md) describes the
> WAFL-derived redesign that replaces the monolithic namespace below with a
> Merkle tree of metadata blocks, giving O(changed paths) commits, free
> snapshots under `.snapshot/`, and exact garbage collection. The code in this
> repository is still the proof of concept described here.

**Status:** v0.2.3 is the newest release. It is a proof of concept for one user,
on a machine whose every user you trust. Keep another copy of anything that you
cannot lose, because no tool yet repairs a damaged snapshot or a lost root
pointer. Read *Honest limitations* before you use it, and *Compatibility* before
you upgrade it.

## The idea

Everything lives in one bucket, in three kinds of object:

| Key | Contents | Mutable? |
|---|---|---|
| `chunks/<sha256>` | file contents, split into chunks | never |
| `snapshots/<epoch>-<nonce>-<sha256>.json.gz` | a complete namespace image, named by the SHA-256 of its bytes | never |
| `root` | which snapshot is current | **the only mutable object** |

A chunk's key is the SHA-256 of its bytes. Two consequences follow, and they
carry most of the design:

**Writing the same bytes twice stores them once.** Deduplication is not a
feature bolted on; it is what content addressing means. Three copies of a file
cost one set of chunks.

**A modified chunk cannot overwrite the old one.** Change a byte and the hash
changes, so the new data lands at a new key by construction. This is
copy-on-write without needing to implement copy-on-write, and it is what makes
the commit protocol below safe.

## How a commit works

The ordering is the entire durability argument:

1. Every dirty chunk is uploaded under its content hash.
2. The complete namespace is serialized, gzipped, and written as a new
   immutable snapshot object.
3. `root` is swapped to point at it, with `If-Match` on the ETag we last read.

A crash at any point leaves unreferenced objects behind, never a `root` naming
data that does not exist. Readers see the old filesystem or the new one, never
a half-written mixture.

A snapshot's key ends in the SHA-256 of its bytes, so the root pointer
names the namespace by its content as well as by its epoch. A mount hashes
the snapshot it loads and refuses one that does not match its key, or
whose epoch or filesystem id disagrees with the root pointer's, and writes
nothing to the bucket when it does
([ADR 0038](docs/adr/0038-a-snapshots-key-names-its-digest-and-a-mount-verifies-what-it-loads.md)).

Because step 3 is conditional, a second process that has been committing to the
same bucket is *detected* rather than silently clobbering the first: the losing
mount marks itself diverged, refuses further writes, and says so. Superseded
snapshots are pruned in the background, keeping a short rollback window
(`--snapshot-retention`, default 10).

This is the consistency-point design from the WAFL paper, which reaches the same
place by a different route: WAFL writes only to unused disk blocks between
consistency points, so the last consistency point stays intact until the root
inode is atomically replaced. Content addressing gives us "only writes to unused
blocks" for free, since a new hash is by definition an unused key.

## Why NFS instead of FUSE

A filesystem needs a kernel interface. On macOS the options are:

- **macFUSE** — the standard answer and the right production choice, but it is a
  kernel extension: admin password, reboot, and an approval in System Settings
  before a single line runs.
- **FSKit** — Apple's kext-free framework, but macOS 15+ only and it needs a
  signed app extension, so the Linux half would need a second implementation.
- **Loopback NFS** — needs only the system's own NFS client. Both kernels have
  shipped an NFSv3 client for decades. One `mount` command, same code path on
  both platforms.

The cost is that NFSv3 is not perfectly POSIX: no `O_APPEND` atomicity, and
close-to-open consistency rather than strict coherence. What strata itself
leaves out is under *What this does not do*. The server is a hand-written ONC
RPC + XDR + NFSv3 implementation with no dependencies.

## Layout

```
cmd/strata/          the binary: flags, wiring, the commands under strata admin
internal/xdr/        XDR (RFC 4506) codec
internal/sunrpc/     ONC RPC v2 (RFC 5531): record marking, AUTH_SYS, dispatch
internal/nfs/        NFSv3 and MOUNTv3 programs (RFC 1813)
internal/vfs/        the filesystem contract the protocol talks to
internal/store/      object store: S3 client with hand-rolled SigV4, plus a local backend
internal/blobfs/     the filesystem itself: inodes, chunking, commits
internal/policy/     who may do what: permission checks as pure functions
internal/fsm/        state machines as tables: a transition not listed is refused
```

Nothing outside the standard library is used, including for S3: the SigV4
signer is verified against AWS's published `get-vanilla` test vector in
`internal/store/sigv4_test.go`, and against a live server by the conformance
suite.

## Running it

v0.2.3 has no prebuilt binaries. Building needs git and Go 1.24 or newer. Build
from a clone: `go install` with the repository's URL does not work, because the
Go module is named `strata`.

1. Clone the repository and check out the release:

   ```bash
   git clone https://github.com/einot/StrataFS.git
   cd StrataFS
   git checkout v0.2.3
   ```

2. Build strata:

   ```bash
   go build ./cmd/strata
   ```

3. Make sure that `./strata --version` prints `version=v0.2.3` and `dirty=false`.

Then start it. No credentials needed — a local directory stands in for a bucket:

```bash
./strata --bucket /tmp/strata-demo
```

A missing directory is created, with its parents, except under `--read-only`,
which opens only a directory that already exists and refuses one that does
not ([ADR 0036](docs/adr/0036-bucket-names-a-whole-bucket-and-read-only-creates-nothing.md)).

There is no separate create step. The first writable run creates the
filesystem, but only in a bucket or directory that holds nothing at all. If
there is no filesystem there but something else is, even a single file,
strata refuses to start and writes nothing. The error names one object it
found
([ADR 0039](docs/adr/0039-a-filesystem-is-created-only-in-an-empty-bucket.md)):

```text
strata: blobfs: bucket not empty: local:/tmp/strata-demo holds no root pointer but holds "notes.txt", and a filesystem is created only in an empty bucket; nothing was written
```

What to do about it depends on what the bucket holds:

- **Objects that are not strata's.** You named the wrong bucket or
  directory, or a shared one. Give strata an empty bucket of its own. Objects
  under `strata-check/` are left by an interrupted `strata admin test-store`. You
  can delete all of them.
- **Only epoch-1 snapshots, and no `chunks/`.** Epoch-1 snapshot keys begin
  `snapshots/00000000000000000001-`. A first run was cut short before it
  wrote its root pointer. An epoch-1 snapshot holds only the empty root
  directory, so no data is lost by deleting those objects and starting
  again.
- **`snapshots/` at a later epoch, or any `chunks/`.** This is a filesystem
  whose root pointer, the object `root`, has been lost. **Do not empty this
  bucket**: its snapshots and chunks are what a recovery would work from.
  strata has no recovery tool yet (#221); restore `root` from a backup or
  object version if you have one. `strata snapshots` of v0.2.3 lists the
  snapshots that remain (see *Restore from a copy*).

Once it is listening, strata prints the exact mount command for your system. In
another terminal, on macOS (on Linux, put `nolock` in place of
`nolocks,locallocks`, and on Debian or Ubuntu install the package `nfs-common`
first, since `mount` needs its `mount.nfs`):

```bash
mkdir -p /tmp/strata-mnt
sudo mount -t nfs -o vers=3,tcp,port=20490,mountport=20490,noresvport,nosuid,nodev,nolocks,locallocks 127.0.0.1:/ /tmp/strata-mnt
```

When you are done, unmount before you stop strata:

```bash
sudo umount /tmp/strata-mnt
```

If strata stops first, programs that use the mount hang, because a hard mount,
which is the default, waits for its server for as long as it takes.

`mount` needs root on both macOS and Linux; the server itself does not, and by
default binds to loopback (`--listen` defaults to `127.0.0.1:20490`), which keeps
other machines out but not the other users of this one; a `--listen` address off
loopback drops even that and exposes the server to every host that can reach the
port. strata does not check who is calling: any local user can claim your uid and
reach all your files in it, so use it only on a machine whose users you trust
(see *Honest limitations*).

Against AWS S3:

```bash
export AWS_ACCESS_KEY_ID=... AWS_SECRET_ACCESS_KEY=...
./strata --bucket s3://my-filesystem --region eu-west-1
```

Against an on-premise or S3-compatible cluster — Dell ECS/ObjectScale, MinIO,
Ceph:

```bash
./strata --bucket s3://my-filesystem \
  --endpoint https://ecs.example.net --path-style
```

`--path-style` is required unless the endpoint resolves `<bucket>.<endpoint>` in
DNS, which on-premise clusters typically do not. The bucket must already exist;
strata never creates one. For the first run it must also be empty, as above.
Checking that lists the bucket, following the listing's pages until it
finds an object or reaches the end, so the credentials need
`s3:ListBucket`, which pruning old snapshots already requires.

`--bucket` names a whole bucket: strata keeps one filesystem per bucket and has
no key prefix, so a spec with anything after the bucket name, such as
`s3://my-filesystem/fs1` or `s3://my-filesystem/`, is refused before strata
touches the bucket. Give each filesystem a bucket of its own.

strata refuses a value that begins like a URL, such as `S3://b`, `s3:/b` or
`gs://b`, unless it begins with exactly `s3://` or `file://`. For a local
directory with such a name, write `./` before the name, as in `./S3://b`.

A `--bucket` value without `s3://` names a local directory. `--endpoint`,
`--region` and `--path-style` are only for an S3 bucket, so strata refuses them
with a local directory. If you see that error, write `s3://` before the name of
the bucket.

`--endpoint` names the server alone, as `https://HOST` or `https://HOST:PORT`, or
the same with `http://`. strata refuses a path, a query and a user name in it.

### Flags

`strata --help` lists every flag. A long flag takes two dashes. Give its value as
`--bucket X` or `--bucket=X`. To turn off a flag that is on by default, write
`--verify-chunks=false`.

Some flags also have a letter, which takes one dash:

| Letter | Long flag |
|---|---|
| `-b` | `--bucket` |
| `-e` | `--endpoint` |
| `-h` | `--help` |
| `-l` | `--listen` |
| `-r` | `--read-only` |
| `-v` | `--verbose` |
| `-V` | `--version` |

The value of a letter is the next argument, as in `-b X`. strata refuses a
long flag with one dash, such as `-bucket`. It also refuses a word that is neither a
flag nor the command at the start, an empty value, and a value out of range, such as `--chunk-size 1`. Such a
command line exits with status 2, and strata does not touch the bucket
([ADR 0049](docs/adr/0049-a-long-flag-takes-two-dashes-and-a-one-letter-flag-takes-one.md)).

### Passing credentials without writing them down

Credentials come only from the environment — never from a flag, so they never
appear in `ps` output. On macOS, keep them in the Keychain rather than in a
file or a shell profile:

```bash
security add-generic-password -a "$USER" -s myfs-secret -w   # prompts; no shell history
```

```bash
AWS_ACCESS_KEY_ID=$(security find-generic-password -a "$USER" -s myfs-key -w) \
AWS_SECRET_ACCESS_KEY=$(security find-generic-password -a "$USER" -s myfs-secret -w) \
./strata --bucket s3://my-filesystem --endpoint https://ecs.example.net --path-style
```

The value never lands in a file, in shell history, or on a command line.

Nor does what a server echoes of it land in strata's log or in the report of
`strata admin test-store`. An S3 error is reported by its HTTP status, its error
code, its message and its request IDs, never by the body the server sent, and a
field that holds one of the three credentials, or what looks like signing material,
is shown as `[redacted]`. So a `SignatureDoesNotMatch` names its code but not
the string to sign the server computed; to see that, capture the exchange
with a tool of your own
([ADR 0037](docs/adr/0037-an-s3-error-is-reported-by-its-named-fields-never-its-body.md)).

### Root inside the mount

`mount` and `umount` need `sudo`. Inside the mount `sudo` does not help: strata
treats a request from uid 0 or gid 0 as coming from 65534, nobody, as NFS
servers do by default. So `sudo cp` into a directory that only you may write is
refused, and nobody can change a file's owner. If uid 65534 owns the filesystem,
because strata created it while running as that uid or with `--uid 65534`, `sudo`
acts as its owner.

To act as root, start strata with `--allow-root`. You need it once if a bucket
holds files that root owns, or if strata created the filesystem while running as
root or with `--uid 0`, when its top directory belongs to root. strata warns
about the second at startup.

While the flag is on, any local user can act as root in the filesystem, and what
they make as root stays after you turn it off. So do this only while no other
user is logged in or running anything on the machine. Stop strata, start it with
`--allow-root`, mount, and give the files to yourself:

```bash
sudo chown -R "$(id -u):$(id -g)" /tmp/strata-mnt
```

Then start strata without the flag again, and look, without `sudo`, for anything
root still owns and for set-user-ID and set-group-ID files:

```bash
find /tmp/strata-mnt \( -uid 0 -o -gid 0 -o -perm -4000 -o -perm -2000 \)
```

Remove what you did not put there, and distrust any directory `find` may not
enter. What you cannot remove needs another run with `--allow-root`. The flag has
nothing to do with `--allow-unconditional-root`, which is about the store
([ADR 0043](docs/adr/0043-a-claim-to-be-root-is-squashed-unless-the-operator-allows-it.md)).

### Which build is running

`--version` prints one line naming the build and exits, without opening any
bucket:

```
$ ./strata --version
strata version=v0.2.3 commit=0123456789abcdef0123456789abcdef01234567 dirty=false go=go1.27.1
```

strata logs the same pairs as its first record, with the message `starting`,
so any log you send with a bug report says which build wrote it. The version
and commit come from what `go build` records when it runs inside a git
checkout, and `dirty=true` means the tree had uncommitted changes. A build
made without that information, such as one with `-buildvcs=false` or from a
copy of the source that is not a checkout, says `commit=unknown` and
`dirty=unknown`
([ADR 0035](docs/adr/0035-the-binary-names-the-build-that-made-it.md)).

## Verified against

| Implementation | How | Result |
| --- | --- | --- |
| AWS SigV4 spec | The published `get-vanilla` test vector, in `internal/store/sigv4_test.go` | Signature matches byte for byte |
| MinIO | `strata admin test-store` plus the full conformance and filesystem suites | All pass |
| **Dell ECS** (`Server: ViPR/1.0`) | `strata --check`, which is now `strata admin test-store`, plus the conformance suite, against a live university cluster, in September 2026 on an earlier build | **10/10 and 7/7** |
| macOS kernel NFS client (27.2.1, arm64) | A real mount, with a local directory as the bucket: `scripts/smoke-test.sh` on a new filesystem; a one-off script after a clean stop and start of strata under the mount; then the smoke test again | 15/15 with one check skipped, 6/6, then 16/16. Use after strata closed the connection works: the client connected again in about 1 s, tested on 2026-12-17 by forcing an eviction. The 6-minute idle close does not occur on macOS, because the client sends a call about every 1 to 3 minutes. A crash and a mount on an S3 bucket are not yet tested |
| Linux kernel NFS client (Ubuntu 26.04.1, kernel 7.0.0-44-generic, arm64) | A real mount in a virtual machine, with a local directory as the bucket: `scripts/smoke-test.sh` on a new filesystem; a one-off script after a clean stop and start of strata under the mount; a read of two files, one just `fsync`ed, after a `SIGKILL` and a start; then the smoke test again | 15/15 with one check skipped, 6/6, both files intact, then 16/16. The kernel honoured `nosuid`. A crash during writes not yet `fsync`ed and a mount on an S3 bucket are not yet tested |

The result that matters on any new endpoint is **`stale If-Match is
REJECTED`**. An endpoint can implement conditional writes well enough to pass
the two checks before it and still *accept* a write conditioned on a superseded
ETag — which looks like working conditional writes while providing no
protection for the root pointer at all. ECS rejected it correctly in that run, so
a second writer there is detected rather than silently overwriting the first.

Notes from the ECS run of September 2026, which are likely to generalise to
other on-premise clusters:

- **Virtual-host addressing was unavailable**; `--path-style` was mandatory.
- **TLS verified against the system trust store.** strata has no CA-bundle or
  `--insecure` option, so a cluster using an internal CA needs that CA installed
  in the system trust store.
- The default region `us-east-1` was accepted, and no `x-emc-namespace` header
  was needed — ECS derives the namespace from the authenticated object user.

## Checking an endpoint before you trust it

"S3-compatible" is a spectrum, and implementations vary most in exactly the
places this filesystem is most sensitive to. `strata admin test-store` probes a
live endpoint for the behaviour strata depends on. In v0.2.3 it is
`strata --check`. It writes probe objects under `strata-check/`, and deletes them at
the end:

```bash
./strata admin test-store --bucket s3://my-filesystem --endpoint https://objectscale.example.net --path-style
```

```
  [ok  ] put and get                        objects round-trip intact
  [ok  ] keys needing escaping              signing handles spaces and non-ASCII
  [ok  ] ranged reads                       partial reads work; chunks fetch individually
  [ok  ] head returns an etag               etag e80b50170989...
  [ok  ] missing key reports 404            absent objects are distinguishable
  [ok  ] list with prefix                   strata admin check compares what it lists with what the files name
  [ok  ] delete                             objects can be reclaimed
  [ok  ] conditional create (If-None-Match) create-if-absent honoured
  [ok  ] conditional update (If-Match)      update with the current etag succeeds
  [ok  ] stale If-Match is REJECTED         a second writer is detected, not silently lost
```

The exit status is 0 if strata works with the store, and 1 if a required check
failed. If strata cannot delete its probe objects, the last line of the report says
so. An interrupted run leaves them too, and says nothing. You can delete everything
under `strata-check/`. A local directory must exist: the command creates none.

If you use v0.2.3, these points apply to `strata --check`:

- It is refused together with `--read-only`, with exit status 2.
- It creates a local directory that does not exist.
- It does not say so if it cannot delete its probe objects. Before you make a
  filesystem in the bucket, make sure that nothing is left under `strata-check/`.
  strata makes a filesystem only in an empty bucket.

The last row of the report is the one that matters. An endpoint that *accepts* a write
conditioned on a superseded ETag cannot protect the root pointer, so two mounts
of the same bucket will silently overwrite each other's commits; strata still
runs there, and you must guarantee a single writer yourself. An endpoint that
answers a conditional write with HTTP 501 (a conditional-write row above that
reads `not supported`) gives no protection either, and there strata
fails closed: a commit whose conditional write is answered 501 fails, writes
nothing and deletes the snapshot it had uploaded, so by default strata commits
nothing on such an endpoint (one that honours `If-None-Match` but not
`If-Match` gets the empty filesystem's first commit and nothing after it), and
`strata admin test-store` reports it as not working. If you can guarantee a
single writer, pass `--allow-unconditional-root`: strata then writes the root
pointer unconditionally wherever the store answers a conditional write with HTTP
501, `strata admin test-store` with the same flag passes the endpoint with that
caveat, and a second mount of the bucket goes undetected
([ADR 0021](docs/adr/0021-the-unconditional-root-write-needs-the-operators-opt-in.md)).

## Looking into a bucket without mounting it

`strata` only mounts. Two commands under `strata admin` read a bucket:

- `strata admin info` shows the filesystem in the bucket.
- `strata admin check` checks that the files have all their chunks.

They write nothing, so you can run them while strata serves the bucket. They take
`--bucket`, `--endpoint`, `--region` and `--path-style` as a mount does, and the same
credentials. The command comes before the flags. `strata admin --help` lists the
commands, and `strata admin info --help` lists the flags of one
([ADR 0070](docs/adr/0070-strata-only-mounts-and-strata-admin-describes-and-checks-a-filesystem.md)).

No release has these names yet. v0.2.3 has other ones:

| v0.2.3 | Now |
|---|---|
| `strata info` | `strata admin info` |
| `strata verify` | `strata admin check` |
| `strata --check` | `strata admin test-store` |
| `strata snapshots` | None. If you need the list of snapshots, use v0.2.3 |

An old name exits with status 2, and the error gives the new one.

```text
$ ./strata admin info --bucket s3://my-filesystem
bucket="s3://my-filesystem" format=2 fsid=8121408871920731341
epoch=4182 committed=2026-12-13T09:14:02Z writer="alder/5120"
snapshot="snapshots/00000000000000004182-5be1c09a77d2-31f0….json.gz" snapshot-check=ok
files=10234 directories=812 symlinks=40 file-bytes=48318382080
chunk-size=1048576 chunks=29702 chunk-bytes=31138512896
snapshots=11
```

- `epoch` is the number of the last commit, `committed` is its time, and `writer` is the
  host and process that made it.
- `file-bytes` is the sum of the file sizes. `chunk-bytes` is what the files need in
  the bucket, with each chunk counted once. The bucket can hold more, because strata
  deletes no chunks.
- `snapshot-check` says what the check of the current snapshot found.

The sample shortens the key. The command prints it whole. `snapshot-check` has these
values:

| Value | Meaning |
|---|---|
| `ok` | The snapshot matches the digest in its key, so it has no accidental damage |
| `unverifiable` | The snapshot is in format 1, which has no digest to check |
| `damaged` | The snapshot does not match its digest, strata cannot use what it holds, or the root pointer does not agree with it |
| `missing` | The root pointer names a snapshot that the bucket does not hold |

> **Caution:** The commands find accidental damage. They do not find a deliberate change.
> The digest has no secret in it, so someone who can write to the bucket can change a
> file and store a snapshot that matches. Both commands then report no damage. Give
> write access to the bucket only to those whom you trust with every file
> ([ADR 0051](docs/adr/0051-what-a-bucket-says-is-checked-before-it-is-used.md)).

The report goes to standard output. Log records and errors go to standard error.
The exit status says what was found:

| Status | Meaning |
|---|---|
| 0 | No damage was found |
| 1 | strata cannot tell: there is no filesystem, the format is unknown, or the bucket gave an error |
| 2 | The command line is wrong |
| 3 | The root pointer, a snapshot or a chunk is lost or damaged |

`strata admin info` judges only the current snapshot. It does not look at the chunks, so
its status 0 does not mean that every file can be read. `strata admin check` looks at
them.

### Checking the chunks

```text
$ ./strata admin check --bucket s3://my-filesystem
missing epoch=4182 chunk=9f2c… size=1048576 file="/photos/2025/IMG_0412.jpg" offset=2097152 places=1
wrong-size epoch=4182 chunk=c41a… size=1048576 found=524288 file="/vm/disk.img" offset=7340032 places=2
result=damaged complete=yes epoch=4182 all=no contents=no snapshots=1 chunks=29702 missing=1 wrong-size=1 corrupt=0 namespace=0 damaged-snapshots=0 unchecked=0
```

`strata admin check` finds damage that no one has read yet. It checks the files as they
were at the last commit before it started. It has two flags:

- **`--contents`** fetches every chunk and compares its bytes with its name. Without it,
  the command looks only at the names and sizes of the chunks. It then does not find a
  chunk whose bytes changed and whose size did not.
- **`--all`** checks the files of the older snapshots too. Damage that only an older
  snapshot has does not affect a file that you can open.

Each line but the last is one finding:

| First word | Meaning |
|---|---|
| `missing` | The bucket does not hold the chunk |
| `wrong-size` | The object has `found` bytes, and the chunk has `size`. If the server does not give the length of an object that is too long, `found` is the least that it can be |
| `corrupt` | The bytes are not the ones that strata stored |
| `snapshot` | An older snapshot is damaged |
| `namespace` | A snapshot contradicts itself. The cause is a bug in strata or a deliberate change. In format 1 it can also be accidental damage |
| `unchecked` | The bucket gave an error, so nothing is known about the chunk |

- `file` is the path from the root of the mount. Characters outside ASCII and control
  characters are printed as escapes. `inode=N` stands there if no path leads to the file.
- `offset` is the byte where the chunk begins in the file. `places` is how many times the
  file uses the chunk. Each file that uses the chunk has a line.
- The last line has the verdict: `intact`, `damaged`, or `unknown` if strata cannot tell.
  It counts chunks, not lines.
- `intact` says less about a bucket in format 1. Its chunks were checked, but nothing can
  show that its names and file sizes are the ones that strata wrote. `strata admin info`
  shows `format=1` for such a bucket. The first commit of a writable mount changes it to
  format 2.
- `complete=no` means that the command could not check everything. The error says why.
- If there is no line with `result=`, the run did not finish or could not start. Do not
  take it for a healthy bucket.

Ctrl-C ends a run at once. The findings that were printed are still true, but the next run
starts from the beginning. A log record on standard error shows the progress, at most once
each 10 seconds.

`strata admin check` is made for at most 10 million chunks, which is 10 TB at the default
chunk size. These times and sizes are calculated, not measured:

| Chunks | Without `--contents` | With `--contents`, at 100 MB/s | Memory |
|---|---|---|---|
| 30,000 (30 GB) | seconds | 5 minutes | little |
| 1,000,000 (1 TB) | 2 minutes | 3 hours | 300 MB |
| 10,000,000 (10 TB) | 20 minutes | more than a day | 3 GB |

`--contents` downloads all the data, which a cloud provider can charge for. The bucket's
chunks that no file uses add to the time without `--contents`.

### If a command exits with status 3

Run `strata admin info`. If it exits with status 3, the root pointer or the current
snapshot is wrong. Go to *If the root pointer or the current snapshot is wrong*.

If it exits with status 0, go to *If `strata admin check` finds damage*.

### If `strata admin check` finds damage

| The line | What to do |
|---|---|
| `missing`, `wrong-size` or `corrupt`, with an `epoch` lower than in the last line | Nothing. Only an older snapshot has the damage |
| `missing`, `wrong-size` or `corrupt`, with `inode=` in place of `file=` | Nothing. No path leads to the file. Later runs can show the line again, with `result=damaged` |
| `missing`, `wrong-size` or `corrupt`, any other | Follow *Repair a file* |
| `snapshot` | Nothing. Pruning deletes that snapshot later, unless `--snapshot-retention` is -1 |
| `namespace` | Delete nothing in the bucket. Copy the files that you need to another disk. Find out who can write to the bucket. If no one changed it, report the line as a bug |
| `unchecked` | Nothing is known to be damaged. Correct the error that the line shows, and run `strata admin check` again |

#### Repair a file

You need the right contents of the file, from a backup or from the mount itself. strata
stores the damaged chunk again when you write those contents to a new file. This repairs
every file that uses the chunk.

> **Caution:** Do not write into the damaged file, and do not shorten it. Such a write can
> fail (#198), and it can stop every commit of the mount (#199).

> **Caution:** If strata runs on the bucket, do not stop it, and do not unmount, until
> step 4 says so. Its memory can hold the only good copy of a chunk.

1. If strata runs on the bucket, copy each file that the check named from the mount to
   another disk. If a copy fails, delete it. Then save what can be read of that file with
   the `dd` command of *If you have no good copy*, under a name that says so. It is not a
   good copy.

   > **Caution:** With `--verify-chunks=false`, strata does not check what it reads. A copy
   > that succeeds can then be wrong. Compare it with a backup.

2. For each file that could not be copied whole, find a copy in a backup. If you have no
   good copy of any file, go to *If you have no good copy*. If you have some, do the steps
   below with those, and go there afterwards for each file that is still named.
3. Look at strata's log. If its last commits failed, copy every file that you changed
   since then to another disk too. A restart can lose those changes.
4. Unmount, and stop strata. If it was not running, go to step 5.
5. Start strata without `--read-only` and without `--verify-chunks=false`, and mount.
   strata and the system have now forgotten what they knew of the chunks.
6. For each line, read one byte of the file at the `offset` that the line shows. This
   changes nothing in the file:

   ```bash
   dd if=FILE of=/dev/null bs=1 skip=OFFSET count=1
   ```

   The read must fail with an I/O error. strata now stores the chunk again when it is
   next written. If a read succeeds, the chunk is sound again, and you need not repair it.
7. Copy each good copy from the other disk to a new name on the mount, beside the damaged
   file. Do this before strata stops again, because a restart undoes step 6.
8. Wait for three times the `--commit-interval`, which is 15 seconds by default.
9. Run `strata admin check` again, with the same flags as before. If its last line does not
   say `complete=yes`, correct the error that it prints, and repeat this step.
10. If a file is no longer named, it is whole again. Delete its new copy on the mount.
11. If a file that you copied back is still named, your copy was another version. Decide
    whether to accept that version.

    > **Caution:** The damaged file can hold changes that your copy lacks. If step 1 did not
    > save what can be read of it, do so now, with steps 1 and 2 of *If you have no good
    > copy*. No strata tool can get them back after the rename.

    To accept the version, rename the new copy over the damaged file, and go back to
    step 8.
12. Make sure that all of these are true:

    - The last line says `complete=yes`.
    - No line has `file=` and an `epoch` that is as high as in the last line, or higher.
    - There is no `namespace` line.

    Only then delete the copies that you made on another disk. Keep what you saved of a
    file that you replaced in step 11, until you are sure that you do not need it.

`strata admin check` can still print `result=damaged` and exit with status 3 after the
repair. These lines cause it, and you need to do nothing about them:

- A line with `inode=` in place of `file=`.
- With `--all`, a line with `file=` and a lower `epoch` than in the last line. An older
  snapshot can still name a file that you replaced in step 11.
- With `--all`, a `snapshot` line.

#### If you have no good copy

If another file uses the same chunk and you have a good copy of that one, repair that one
first. The check prints the same `chunk` for both. If not, the damaged part of the file is
lost. You can keep the rest. strata must run without `--read-only`, and the bucket must be
mounted:

1. Run `strata admin info`, and note `chunk-size`.
2. Copy what can be read to another disk, unless you did so before. This puts zeros in
   place of each damaged chunk, and can add zeros at the end:

   ```bash
   dd if=FILE of=COPY bs=CHUNK_SIZE conv=noerror,sync
   ```

3. Look at the copy, and decide whether it is of use.
4. If it is, copy it to a new name on the mount, and rename that over the damaged file.
   If it is not, delete the damaged file.
5. Wait for three times the `--commit-interval`.
6. Run `strata admin check` with the same flags as before. Make sure that the last line
   says `complete=yes`, and that no line names the file. With `--all`, a line with a lower
   `epoch` can still name it, as above.

### If the root pointer or the current snapshot is wrong

Follow this section if `strata admin info` exits with status 3.

> **Caution:** If strata still runs on this bucket, do not stop it, and do not unmount,
> until a step says so. Its memory can hold the only good copy of the namespace.

> **Caution:** Delete nothing in the bucket. An object that looks useless can be the one
> that a repair needs.

#### If strata still runs on the bucket

1. Copy the files that you cannot replace from the mount to another disk. Reading is
   safe in every case.
2. If `strata admin info` printed no lines, go to *Restore from a copy*.
3. Create a new file through the mount. If that fails, go to *Restore from a copy*.
4. Wait for three times the `--commit-interval`, which is 15 seconds by default. The
   first commit can fail, and the next one then succeeds.
5. Run `strata admin info`. If it exits with status 0, the bucket is repaired, and strata
   can keep running.
6. If it still exits with status 3, look at strata's log. If the log says
   `commit conflict` or keeps saying `still in doubt`, go to *Restore from a copy*.
7. If the log says neither, correct any error that it shows, and go back to step 4.

#### Restore from a copy

You need a backup of the bucket, or a bucket that keeps object versions. No strata tool
repairs a snapshot (#200) or rebuilds a root pointer (#221) yet.

You also need the v0.2.3 program, because only its command `strata snapshots` lists the
snapshots. It writes nothing. If you do not have it, build the tag `v0.2.3`.

1. Run `strata snapshots` of v0.2.3, with the `--bucket`, `--endpoint`, `--region` and
   `--path-style` flags that you use for the mount. Find the object to restore:

   | The line with `current=yes` | Restore |
   |---|---|
   | There is none | `root` |
   | `check=ok` or `check=unverifiable` | `root` |
   | `check=damaged` or `check=missing` | The object that `key` names. If you have no copy of it, `root` |

2. Save the present `root`, and the object that you will replace, outside the bucket.
3. Put the newest copy from before the damage in its place. An older `root` can name an
   older snapshot. The bucket then lacks every change made after that snapshot.
4. Run `strata admin info`. If it exits with status 3, go back to step 1. The table can
   now name another object. If it names the same one, use the next older copy of it.

   > **Caution:** After the restart, the files can be as they were at the `committed`
   > time that `strata admin info` now prints, in UTC. If strata still runs, its mount can
   > be the only place that shows later changes. Before step 5, copy every file that you
   > want to keep from the mount to another disk. Do not choose files by their times: a
   > renamed file keeps its old time.

5. If strata still runs on the bucket, unmount, stop strata, start it and mount again.
6. Run `strata admin info` again. Make sure that it exits with status 0.
7. If you copied files out, compare them with the mount. Copy back those that are
   missing or different there.

## Tests

```bash
go test -race ./...
```

Covers the storage engine (durability across remount, dedup, sparse files,
truncate, rename edge cases, stale handles, the two-writer conflict, snapshot
pruning) and the protocol end-to-end over a real TCP socket with a hand-written
RPC client.

Three suites additionally run against a live S3 endpoint when one is configured,
and skip otherwise. Each needs a bucket that exists.

> **Caution:** Two of the suites delete every object in their bucket before they
> run. Use buckets that hold nothing else.

```bash
STRATA_S3_ENDPOINT=http://127.0.0.1:9000 \
AWS_ACCESS_KEY_ID=minioadmin AWS_SECRET_ACCESS_KEY=minioadmin \
go test -race ./...
```

They use separate buckets, because `go test ./...` runs packages in parallel:

| Test | Package | Variable | Default bucket | Empties it first |
|---|---|---|---|---|
| `TestS3Conformance` | `internal/store` | `STRATA_S3_BUCKET` | `strata-test` | no |
| `TestFilesystemOverS3` | `internal/blobfs` | `STRATA_S3_FS_BUCKET` | `strata-test-fs` | yes |
| `TestBucketfsOverS3` | `internal/bucketfs` | `STRATA_S3_BUCKETFS_BUCKET` | `strata-test-bucketfs` | yes |

The two that empty their bucket refuse to run against a bucket whose name does
not contain "test".

CI runs the same commands on Linux (amd64) on every pull request and every push
to `main`. It builds with the Go version `go.mod` declares, and runs all three live
suites and `strata admin test-store` against a MinIO it builds and starts itself.
It also mounts strata on Linux (amd64), on a local bucket, with the command strata prints,
restarts strata under the mount, and runs the smoke test below: see
[`.github/workflows/ci.yml`](.github/workflows/ci.yml). On macOS (arm64), CI
runs the tests after each push to `main`, and not on a pull request
([`.github/workflows/macos.yml`](.github/workflows/macos.yml)). Run them on a
Mac yourself if your change can behave differently there. A change
to `docs/tla/` or `scripts/tla.sh` also runs the TLC model checks
([`.github/workflows/tla.yml`](.github/workflows/tla.yml)).

## Exercising a live mount

`scripts/smoke-test.sh /tmp/strata-mnt` drives a mounted filesystem the way a
real workload does — 8 MB copies, nested directories, renames, random-access
writes, truncation, sparse files, symlinks, chmod, and a 200-file directory —
and reports pass/fail per case.

It must run in a shell allowed to touch network volumes. On macOS a sandboxed or
non-interactive process is refused with `EPERM` no matter what the filesystem's
own permissions say, which looks alarming but has nothing to do with the mount.

## What this does not do

Five things a POSIX program may expect are left out on purpose:

- **Hard links.** `ln` without `-s` fails: strata answers `LINK` with
  `NFS3ERR_NOTSUPP`, and FSINFO does not advertise hard links. This affects
  programs that use them to share or replace files, such as
  `rsync --link-dest`, Maildir and some package managers. This version refuses
  hard links, and they are planned with the redesign
  ([docs/DESIGN.md](docs/DESIGN.md), section 14).
- **Device nodes, sockets and FIFOs.** `MKNOD` is answered with
  `NFS3ERR_NOTSUPP` for all of them, since a device node has no meaning in an
  object store. An archive that holds one does not extract completely, a program
  cannot create a socket or a FIFO in the mount, and the mount cannot serve as a
  root filesystem. This is not expected to change.
- **Access times on read.** Reading a file does not change its atime. Writing to
  it does, and so does setting the time, as `touch -a` does. The namespace is
  stored whole, so if reads changed atime, a mount that is only read would still
  rewrite all of it at every commit. Do not use atime to find files nobody reads.
- **File locks between clients.** strata serves NFS but not its separate lock
  protocol, NLM, so the mount commands above keep locks on the client. A lock
  works between programs using the same mount, and another machine's mount does
  not see it.
- **Names that are not valid UTF-8.** Linux allows any byte but `/` and NUL in a
  name. strata refuses to create a file, directory or symbolic link with a name
  that is not valid UTF-8, to rename one to such a name, and to make a symbolic
  link with such a target. The answer is `NFS3ERR_INVAL`, which Linux shows as
  `Invalid argument`. This affects old files whose names are in another
  encoding, such as Latin-1. The bucket format stores names as text, and would
  change such a name
  ([ADR 0047](docs/adr/0047-a-name-that-is-not-valid-utf-8-is-refused.md)).
  Convert such names before you copy the files to strata, for example with
  `convmv`. v0.1.0 accepted such names and link targets, and showed changed ones
  after a restart. strata cannot restore them.

## Honest limitations

This is a proof of concept. What that means concretely:

- **Any local user can act as you. Run strata only on a machine whose every
  user you trust with the whole filesystem.** strata is for a single user. It
  believes the uid and gid a client puts in its AUTH_SYS credential and does not
  check them, and its loopback port is open to every process on the machine. So
  any local user who speaks the protocol can claim your uid, read everything you
  can and, unless strata runs with `--read-only`, change or delete it too,
  whatever its permissions say. Requests need not come from a reserved port, and
  strata does not ask which process is connecting: the connection of a real
  mount is made by the kernel, not by the user whose request it carries
  ([ADR 0043](docs/adr/0043-a-claim-to-be-root-is-squashed-unless-the-operator-allows-it.md)).
- **Any local user can also stop strata from answering.** strata serves at most
  64 connections at once, and closes a connection that has been idle for 6
  minutes. When a new connection arrives past the limit, strata closes the
  connection that has been idle longest. If every connection has a call in
  progress, strata refuses the new one
  ([ADR 0056](docs/adr/0056-at-most-64-connections-and-an-idle-one-is-closed-after-6-minutes.md)).
  So idle connections can no longer keep a remount out. strata also closes a
  connection whose client does not read a reply within 30 s
  ([ADR 0058](docs/adr/0058-a-reply-not-written-within-30-s-closes-its-connection.md)).
  But a local process can still keep a call in progress on each of the 64
  connections, and connect again each time strata closes one. A remount must
  then compete with it for each free place. A process that reads its replies
  slowly, each within 30 s, is not closed at all. It can also make strata close the
  idle connection of a mount, and the client then connects again. A request
  is at most 1 MiB and 4 KiB, and strata takes memory for it only as its bytes
  arrive. So a request that stalls partway holds at most 64 KiB or twice the
  bytes that have arrived, whichever is more, for up to 6 minutes. A local
  process that sends whole requests can still make each connection hold about
  65 MiB, and all 64 about 4.1 GiB
  ([ADR 0057](docs/adr/0057-an-rpc-record-is-at-most-1-mib-and-4-kib-and-its-memory-grows-as-it-arrives.md)).
  So the advice is the same: run strata only on a machine whose every user you
  trust. A macOS mount connects again after strata closes its connection, in
  about 1 s. The log is limited: strata
  writes each log message at most 10 times at once, and then at most once
  every 5 s. The next record of that message that it writes has `dropped=N`,
  the number of records it left out
  ([ADR 0055](docs/adr/0055-each-log-message-is-limited-to-a-burst-of-10-then-one-every-5-s.md)).
- **Root is nobody, and that does not protect your files from other users.** A
  request that claims uid or gid 0 is treated as 65534 instead, unless strata
  runs with `--allow-root` (see *Root inside the mount*). That stops a client
  from passing every permission check by claiming to be root, and from making new
  files that root or its group owns. It does not stop one from claiming your
  uid, as above, or from misusing a file that root or its group already owns
  where the file's owner or permissions let it: such a file can still be given
  a set-group-ID bit, or keep its set-user-ID bit when its contents are replaced
  (#155).
- **Mount with `nosuid` and `nodev`**, as the commands above do. `nosuid` stops
  a set-user-ID or set-group-ID program made through the protocol from running
  with its owner's or group's rights through the mount, and `nodev` stops a
  device node from being opened through it. Both matter most if the mount
  outlives the server, since any local user can then bind its unprivileged port
  and serve a planted set-id or device-node file. A mount without these can
  give any local user root. Neither option stops the access described above
  ([ADR 0015](docs/adr/0015-every-mount-command-carries-nosuid.md)).
- **The namespace is held in memory and written whole on every commit.** One GET
  gives a mounting client a consistent view and there is no log to replay, but a
  tree of millions of files would make commits expensive. This is the limitation
  [docs/DESIGN.md](docs/DESIGN.md) exists to remove.
- **A crash can undo changes strata has already confirmed.** Creating,
  removing or renaming a file, directory or symbolic link, or changing its
  attributes, is confirmed once the change is in memory, and stored only by
  the next commit, though NFS asks for names to be stored first. If strata is
  killed or the machine stops before that commit, a file just created is gone,
  one just removed is back, a rename is undone, and no program gets an error.
  The window is at most one `--commit-interval` (5 s by default) plus the time
  one commit takes, or two commits where a commit takes longer than the
  interval. While commits fail, as when the bucket cannot be reached, it has
  no limit: strata goes on confirming changes and logs
  `periodic commit failed`. A crash leaves the namespace as one commit stored
  it, so if a change survives, every earlier one does too.
  On Linux, going by its client's source, `fsync` of a file with newly written
  data succeeds only once a commit holds that data and every change confirmed
  before it, and `fsync` of a directory, or of a file with nothing new to
  store, never reaches strata. What the macOS client sends has not been
  checked. Where `fsync` reaches strata, a program that writes a temporary
  file, `fsync`s it and renames it over the old one finds one or the other
  whole after a crash, but can have been told of a rename the crash undid.
  Stopping strata with Ctrl-C (`SIGINT`) or `SIGTERM` loses nothing it has
  confirmed, unless its final commit fails, when it exits with status 1. The
  final commit must end within 60 s. If it needs longer, as for a large
  snapshot on a slow link, it fails, and the changes since the last commit are
  lost. Any other signal that ends it is a crash, a closing terminal's `SIGHUP`
  included.
  A bucket in a local directory is not flushed to the disk, so there a power
  failure can lose even committed changes
  ([ADR 0042](docs/adr/0042-a-namespace-change-is-answered-before-it-is-committed.md)).
- **Single writer per bucket.** Concurrent writers are detected, not merged.
  On a store without conditional writes they cannot be detected at all, so
  strata refuses to commit there unless started with
  `--allow-unconditional-root`, which is your assertion that there is only one
  writer ([ADR 0021](docs/adr/0021-the-unconditional-root-write-needs-the-operators-opt-in.md)).
- **The root pointer is checked only against what it names.** Nothing in
  the bucket can vouch for the root pointer itself, so a mount checks it
  against the snapshot it names and refuses any disagreement; but a root
  pointer put back whole to an older commit whose snapshot is still in
  the bucket, by a restore or a store serving an old version, is mounted
  as it stands. A bucket last written by a build older than format
  version 2 is mounted with its snapshot unverified and a warning; a
  writable mount's first commit upgrades it, after which older builds
  refuse it, and a `--read-only` mount leaves it as it is. A snapshot that
  fails its check stops the mount, and nothing repairs it yet
  ([ADR 0038](docs/adr/0038-a-snapshots-key-names-its-digest-and-a-mount-verifies-what-it-loads.md)).
- **A filesystem from v0.1 with very large sparse or repetitive files can be refused.**
  v0.2.0 refuses a snapshot that decompresses to more than 64 MiB and
  to more than 100 times its stored size. This limits the memory that a small object can
  take. A build of v0.1 can write such a snapshot if most of the filesystem is holes, or
  is the same data again and again, such as a disk image with written zeros. It takes
  about this much:

  | What the files hold | At the default chunk size | At the smallest, `--chunk-size 4` |
  |---|---|---|
  | Holes | 4.6 TiB | 23 GiB |
  | The same chunk, repeated | 771 GiB | 3 GiB |

  Other files with different contents make a refusal less likely. If a mount fails with
  `stored bytes decompress to more than`, mount the bucket with v0.1.1. Remove sparse
  files and files that repeat the same data, or first copy them elsewhere. Then stop
  strata, and mount with v0.2.0 or later. v0.2.0 never writes a snapshot that it
  refuses ([ADR 0051](docs/adr/0051-what-a-bucket-says-is-checked-before-it-is-used.md)).
- **A damaged chunk is repaired only after a read has found it.** Every
  chunk fetched from the bucket is checked against the hash that names it,
  and a mismatch fails the read with an I/O error. Writing the right
  contents back repairs the chunk only on a mount where a read of it has
  failed since that mount started: its next commit uploads the chunk again
  and logs `chunk repaired`. A mount that has not read the damaged chunk
  takes the object already stored under its name for the right one and
  uploads nothing, so read the damaged file first, on the mount you write
  to, and write before it restarts. Write so that nothing reads the damaged
  chunk back: copy the right contents into a new file, and rename it over
  the damaged one if you like, or truncate the damaged file to zero before
  writing, as `cp` onto an existing file and a shell's `>` do. Writing in
  place without truncating, as `dd conv=notrunc` or `rsync --inplace` do,
  fails with an I/O error and repairs nothing, unless a single write
  replaces each damaged chunk whole (`--chunk-size`, 1 MiB by default), which
  clients rarely send and a short last chunk never allows. Truncating the
  file to a length that ends inside a damaged chunk makes every commit on
  the mount fail until the file is truncated to that chunk's start or less,
  a single write replaces the chunk whole, the file is removed or renamed
  over, the chunk is repaired (copy the right contents into a new file and
  `fsync` it, or repair it on another mount as above), or strata restarts, which
  loses every change the mount has not committed. A mount
  with `--verify-chunks=false` checks nothing, so finds nothing to repair.
  strata does not look for damage by itself. Run `strata admin check --contents` to
  find a damaged chunk that no one has read, and follow *Repair a file*
  ([ADR 0040](docs/adr/0040-a-write-repairs-a-chunk-whose-fetch-failed-verification.md)).
- **If chunks were deleted from the bucket, restart strata before you restore
  files.** strata never deletes a chunk, but another tool can. A mount remembers
  which chunks it has stored, verified or found, and does not look for them
  again. If it has not seen that such a chunk is gone, writing the same contents
  again uploads nothing and reports no error. The restored file is then as
  unreadable as the first one. A read that succeeds proves nothing, because
  strata or the system can answer it from a cache. A mount that has just started
  looks in the bucket for each chunk that you write, and stores the ones that
  are gone. Without a restart, a read of the chunk on the same mount must fail
  first. strata then logs `missing chunk referenced by namespace`, and the next
  write of the chunk stores it. In both cases, write so that nothing reads the
  missing chunk back, as for a damaged chunk above: copy the contents into a new
  file, or truncate the file to zero first. Writing in place, as
  `rsync --inplace` does, can fail with an I/O error. Both ways work with
  `--verify-chunks=false` too. `strata admin check` names the files that lack a
  chunk, and *Repair a file* gives the steps
  ([ADR 0048](docs/adr/0048-a-write-stores-again-a-chunk-that-a-fetch-found-missing.md)).
- **A lost root pointer is not repaired.** If the object `root` is
  deleted, strata refuses the bucket from then on, because the bucket is not
  empty, and it deletes none of the snapshots and chunks that remain.
  `strata snapshots` of v0.2.3 lists those snapshots. No tool yet rebuilds a root
  pointer from them (#221). A first run cut short
  can leave a bucket holding only epoch-1 snapshots, which strata likewise
  refuses until they are deleted
  ([ADR 0039](docs/adr/0039-a-filesystem-is-created-only-in-an-empty-bucket.md)).
- **No garbage collection of chunks.** Superseded *snapshots* are pruned, but
  deleting a file only unlinks it from the namespace; its chunks stay.
- **Fixed-size chunking**, so inserting a byte at the front of a large file
  rewrites every chunk.
- **A file is at most 2^20 chunks long**: 1 TiB at the default 1 MiB chunk
  size, and proportionally more or less for a filesystem created with another
  `--chunk-size`, which is fixed when the filesystem is created. FSINFO
  advertises the limit, and a size past it, or a write that starts at or past
  it, fails with `NFS3ERR_FBIG`, and one that runs across it is cut short. It
  bounds what one request can make the server hold for one file, not the
  total across files ([ADR 0007](docs/adr/0007-maximum-file-size.md)).
- **Writes are buffered in memory** until commit, bounded by `--max-dirty`
  (MiB, default 256; 0 or less for no limit): past it, a write waits while the
  server commits. The bound is not a hard ceiling; writes already admitted can
  overshoot it, by an amount [ADR 0003](docs/adr/0003-write-backpressure.md)
  §6 quantifies.
- **No encryption.** Chunks are stored as-is.

## Compatibility

> **Caution:** Any release can make a breaking change. Read [CHANGES](CHANGES)
> before you upgrade, and keep another copy of your files outside strata.

A breaking change is one that can stop an existing bucket from mounting, an existing
command line from working as before, or a script from reading a command's output.
Every release keeps two promises:

- **Breaking changes are marked.** `CHANGES` marks every breaking change to the
  bucket format or to a flag with `BREAKING:`. From v0.2.0, this includes the
  output lines and exit statuses of the commands that read a bucket. A new key on a
  line is not a breaking change
  ([ADR 0046](docs/adr/0046-admin-commands-read-the-bucket-and-never-write-it.md)).
- **Unknown formats are refused.** A change to the bucket format gets a new
  version number. A release that does not know a bucket's format refuses to
  mount the bucket, and writes nothing to it.

Nothing else is promised. A later release may not mount a bucket that v0.1.0
wrote, and the redesign in [docs/DESIGN.md](docs/DESIGN.md) plans a new format.
An older release may refuse a bucket that a newer one has written to. A flag may
change its name, its meaning or its default, or be removed
([ADR 0045](docs/adr/0045-a-breaking-change-is-marked-and-an-unknown-format-is-refused.md)).

v0.1.0, v0.1.1, v0.2.0, v0.2.1, v0.2.2 and v0.2.3 use the same bucket format, and
each mounts a bucket that another of them wrote. There is one exception. v0.2.0 to
v0.2.3 can refuse a very large filesystem from v0.1.0 or v0.1.1 that is almost all
holes, or the same data repeated. *Honest limitations* gives the sizes, in the entry
*A filesystem from v0.1 with very large sparse or repetitive files can be refused*.

### Upgrade from v0.2.2

v0.2.3 changes no flag and no bucket format, and has no breaking change. So the
upgrade needs no other action. While a commit encodes the namespace, v0.2.3 holds a
second copy of the inode table in memory. At 3 million files, the peak memory grew
by about 1.1 GB in a test.

1. Copy the old `strata` program to another name. A return to v0.2.2 needs it.
2. Build v0.2.3 as *Running it* says. If you still have the clone, run
   `git fetch --tags` in it in place of `git clone`.
3. Unmount the filesystem.
4. Stop strata.
5. Start the new build with the same command line.
6. Mount the filesystem again.
7. Make sure that the first record in strata's log has `version=v0.2.3`, and that
   your files are in the mount.

### Return to v0.2.2

v0.2.2 mounts a bucket that v0.2.3 has written to, because the bucket format is the
same.

> **Caution:** v0.2.2 does not have the shorter wait of v0.2.3 during a commit.
> Every call, reads included, again waits while a commit encodes the whole
> namespace. At a million files, that wait is more than a second. The second copy of
> the inode table goes away too, so a commit needs less memory. [CHANGES](CHANGES)
> lists this change under `v0.2.3`.

1. If you have no v0.2.2 program, build the tag `v0.2.2`.
2. Unmount the filesystem.
3. Stop strata.
4. Start v0.2.2 with the same command line.
5. Mount the filesystem again.
6. Make sure that the first record in strata's log has `version=v0.2.2`, and that your
   files are in the mount.

### Upgrade from v0.2.1

v0.2.2 and v0.2.3 change no flag and no bucket format, and have no breaking change.
So the upgrade needs no other action.

1. Copy the old `strata` program to another name. A return to v0.2.1 needs it.
2. Build v0.2.3 as *Running it* says. If you still have the clone, run
   `git fetch --tags` in it in place of `git clone`.
3. Unmount the filesystem.
4. Stop strata.
5. Start the new build with the same command line.
6. Mount the filesystem again.
7. Make sure that the first record in strata's log has `version=v0.2.3`, and that
   your files are in the mount.

### Return to v0.2.1

v0.2.1 mounts a bucket that v0.2.2 or v0.2.3 has written to, because the bucket format
is the same.

> **Caution:** v0.2.1 does not have the hardening of v0.2.2. A local process can
> again make it hold 8 MiB on a connection with a fragment header alone. A
> connection whose client does not read its replies again keeps its place until the
> client leaves. Go's own log lines again reach standard error. [CHANGES](CHANGES)
> lists these changes under `v0.2.2`.

1. If you have no v0.2.1 program, build the tag `v0.2.1`.
2. Unmount the filesystem.
3. Stop strata.
4. Start v0.2.1 with the same command line.
5. Mount the filesystem again.
6. Make sure that the first record in strata's log has `version=v0.2.1`, and that your
   files are in the mount.

### Upgrade from v0.2.0

v0.2.1, v0.2.2 and v0.2.3 change no flag and no bucket format. The one breaking
change since v0.2.0 is in v0.2.1, for an S3 endpoint that redirects, for example
from `http://` to `https://`. From v0.2.1, strata follows no redirect, and fails the
request.

1. In [CHANGES](CHANGES), read each line marked `BREAKING:` above the heading
   `v0.2.0`.
2. Copy the old `strata` program to another name. A return to v0.2.0 needs it.
3. Build v0.2.3 as *Running it* says. If you still have the clone, run
   `git fetch --tags` in it in place of `git clone`.
4. If your endpoint redirects, find the address that it redirects to.
5. Run `./strata info` of the new build with the `--bucket`, `--endpoint`, `--region`
   and `--path-style` flags that you use for the mount. It writes nothing, so the old
   release can keep running.

   > **Caution:** If `info` fails with an error that names a redirect status, such
   > as 301 or 307, v0.2.3 cannot mount the bucket at that `--endpoint`. Do step 6
   > before you go on.

6. If `info` fails in that way, give `--endpoint` the address that the endpoint
   redirects to. Then go back to step 5.
7. Unmount the filesystem.
8. Stop strata.
9. Start the new build with the same `--endpoint` that `info` used in step 5.
10. Mount the filesystem again.
11. Make sure that the first record in strata's log has `version=v0.2.3`, that
    `./strata info` exits with status 0, and that your files are in the mount.

### Return to v0.2.0

v0.2.0 mounts a bucket that v0.2.1, v0.2.2 or v0.2.3 has written to, because the
bucket format is the same.

> **Caution:** v0.2.0 follows a redirect from the endpoint. It sends the session
> token to the new address, and can report as stored a write that the bucket never
> received. Give it the same `--endpoint` that v0.2.1, v0.2.2 or v0.2.3 used.

1. If you have no v0.2.0 program, build the tag `v0.2.0`.
2. Unmount the filesystem.
3. Stop strata.
4. Start v0.2.0 with the same command line.
5. Mount the filesystem again.
6. Make sure that the first record in strata's log has `version=v0.2.0`, and that your
   files are in the mount.

### Upgrade from v0.1.0 or v0.1.1

1. In [CHANGES](CHANGES), read each line marked `BREAKING:` above the heading of the
   release that you run.
2. Correct your scripts and command lines as those lines say. v0.1.0 and v0.1.1 also
   accept a long flag with two dashes, so you can change the dashes before you upgrade.
3. Copy the old `strata` program to another name. Step 6 can need it, and so does a
   return to the old release.
4. Build v0.2.3 as *Running it* says. If you still have the clone, run
   `git fetch --tags` in it in place of `git clone`.
5. Run `./strata info` of the new build with the `--bucket`, `--endpoint`, `--region`
   and `--path-style` flags that you use for the mount. It writes nothing, so the old
   release can keep running.

   > **Caution:** If `info` fails with `stored bytes decompress to more than`, v0.2.3
   > refuses to mount the bucket. Do step 6 with the old release before you go on.

6. If `info` fails with that text, remove files as the entry in *Honest limitations*
   says. Then go back to step 5.
7. Unmount the filesystem.
8. Stop strata.
9. Start the new build with the corrected command line.
10. Mount the filesystem again.
11. Make sure that the first record in strata's log has `version=v0.2.3`, that
    `./strata info` exits with status 0, and that your files are in the mount.

### Return to v0.1.1

v0.1.0 and v0.1.1 were tested with a bucket that v0.2.0 had written to. Each opened it
and read its files. v0.2.1, v0.2.2 and v0.2.3 write the same bucket format as v0.2.0.

> **Caution:** Do not return to v0.1.0. It has two faults that can lose data without an
> error, and v0.1.1 fixes them.

1. If you have no v0.1.1 program, build the tag `v0.1.1`.
2. Unmount the filesystem.
3. Stop strata.
4. Start v0.1.1 with long flags only, and with `-v` in place of `--verbose`. It does not
   know the other letters.
5. Mount the filesystem again.
6. Make sure that the first record in strata's log has `version=v0.1.1`, and that your
   files are in the mount.

## License

MIT. See [LICENSE](LICENSE).
