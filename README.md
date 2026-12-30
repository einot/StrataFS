# strata

[![ci](https://github.com/einot/StrataFS/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/einot/StrataFS/actions/workflows/ci.yml)

A proof-of-concept filesystem for Linux and macOS that stores itself in an
S3-compatible bucket and mounts as a normal filesystem — no kernel extension,
no FUSE, no admin install.

```
$ strata admin create --bucket s3://my-filesystem --endpoint https://objectscale.example.net --path-style --key-file ~/my.key --generate-key
$ strata --bucket s3://my-filesystem --endpoint https://objectscale.example.net --path-style --key-file ~/my.key
$ sudo mount -t nfs -o vers=3,tcp,port=20490,mountport=20490,noresvport,nosuid,nodev,nolocks,locallocks 127.0.0.1:/ /tmp/strata-mnt
$ cp ~/big-video.mov /tmp/strata-mnt/
```

These are the macOS mount options; *Running it* gives the Linux ones.

> **This README describes the branch `main`, which is not released yet.** The newest
> release is v0.2.3. It has other commands, and it stores a filesystem in another
> bucket format. If you use v0.2.3 or an older release, read
> [the README of v0.2.3](https://github.com/einot/StrataFS/blob/v0.2.3/README.md).
> strata from `main` refuses a bucket of these releases and writes nothing to it: see
> *If your files are in a bucket of v0.2.3 or older*.

> **Where this is going:** [docs/DESIGN.md](docs/DESIGN.md) describes the
> WAFL-derived design. The tree of metadata blocks, and commits that cost only what
> changed, are built. Snapshots under `.snapshot/` and exact garbage collection come
> later.

**Status:** strata is a proof of concept for one user, on a machine whose every user
you trust. Keep another copy of anything that you cannot lose, because no tool yet
repairs damaged metadata. Read *Honest limitations* before you use it, and
*Compatibility* before you upgrade it.

## The idea

Everything lives in one bucket, in four kinds of object:

| Key | Contents | Mutable? |
|---|---|---|
| `b/<hash>` | file contents, split into chunks | never |
| `m/<hash>` | metadata: directories, attributes, and the trees that find the chunks of a file | never |
| `strata-config` | how to open the filesystem, written once at its creation | never |
| `fsinfo` | the root of the tree, and the 16 roots before it | **the only mutable object** |

An object under `b/` or `m/` is a *block*. Its name is a hash of its bytes: SHA-256,
or a keyed hash in an encrypted filesystem. Two consequences follow, and they carry
most of the design:

**Writing the same bytes twice stores them once.** Deduplication is not a
feature bolted on; it is what content addressing means. Three copies of a file
cost one set of chunks.

**A modified block cannot overwrite the old one.** Change a byte and the hash
changes, so the new data lands at a new key by construction. This is
copy-on-write without needing to implement copy-on-write, and it is what makes
the commit protocol below safe.

## How a commit works

strata stores changes in *consistency points*. The ordering is the entire
durability argument:

1. Every new block is uploaded under its hash: the chunks that changed, and the
   metadata blocks from there up to the root. Everything else is shared with the
   state before.
2. When all of them are stored, `fsinfo` is swapped to name the new root, with
   `If-Match` on the ETag we last read.

A crash at any point leaves unreferenced objects behind, never an `fsinfo` naming
data that does not exist. Readers see the old filesystem or the new one, never
a half-written mixture. strata compares each block that it fetches with its name, so
it never gives changed bytes to a program
([ADR 0063](docs/adr/0063-the-block-layer-checks-every-fetch-bounds-what-it-holds-and-decides-every-upload.md)).

Because step 2 is conditional, a second process that writes to the same bucket is
*detected* rather than silently clobbering the first. The losing mount stores nothing
more, refuses changes, and says so in its log. Calls that wait share one consistency
point
([ADR 0068](docs/adr/0068-a-call-that-must-be-durable-waits-for-a-consistency-point-that-it-shares.md)).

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
internal/bucketfs/   the filesystem itself: every file operation, on the packages below
internal/point/      consistency points: when and how changes are stored
internal/change/     the changes that are not stored yet
internal/volume/     creates and opens a filesystem, and swaps fsinfo
internal/fsinfo/     the contents of fsinfo
internal/tree/       the tree of a file
internal/dir/        directories
internal/inode/      inode records and handles
internal/block/      fetches, checks, caches and stores blocks
internal/seal/       names and encrypts blocks, and strata-config
internal/inspect/    what strata admin info and check do
internal/blobfs/     the filesystem of v0.2.3; no command uses it any more
internal/policy/     who may do what: permission checks as pure functions
internal/fsm/        state machines as tables: a transition not listed is refused
```

Nothing outside the standard library is used, including for S3: the SigV4
signer is verified against AWS's published `get-vanilla` test vector in
`internal/store/sigv4_test.go`, and against a live server by the conformance
suite.

## Running it

This section builds the branch `main`. If your files are in a bucket of v0.2.3 or
older, read *If your files are in a bucket of v0.2.3 or older* first.

There are no prebuilt binaries. Building needs git and Go 1.24 or newer. Build
from a clone: `go install` with the repository's URL does not work, because the
Go module is named `strata`.

1. Clone the repository:

   ```bash
   git clone https://github.com/einot/StrataFS.git
   cd StrataFS
   ```

2. Build strata:

   ```bash
   go build ./cmd/strata
   ```

3. Make sure that `./strata --version` prints `dirty=false`.

Then make a filesystem, once. No credentials needed: a local directory stands in for a
bucket. This one is not encrypted, so anyone who can read the bucket can read every file
in it. Read *Encryption* below before you make one for your own files:

```bash
./strata admin create --bucket /tmp/strata-demo --no-encryption
```

Then mount it:

```bash
./strata --bucket /tmp/strata-demo
```

`strata admin create` makes a missing directory, with its parents. It needs a bucket or
a directory that holds nothing at all, and refuses any other one without a write. A mount
creates nothing. It refuses an empty bucket, and a directory that does not exist
([ADR 0067](docs/adr/0067-a-filesystem-has-a-level-that-only-rises-and-strata-create-writes-fsinfo-last.md)).
If strata refuses a bucket because of an object that it did not write, you named the
wrong bucket, or a shared one. Objects under `strata-check/` are left by an interrupted
`strata admin test-store`. You can delete all of them.

If `strata admin create` was interrupted, do what its last error says. If it printed
none, do this:

1. Run it again with the same flags and `--resume`, but without `--generate-key`.
2. If strata says that the bucket holds nothing, leave out `--resume`.
3. If the key file does not exist, give `--generate-key` again. Do so only then.
4. Make sure that the command exits with status 0.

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

Against AWS S3, with an encrypted filesystem:

```bash
export AWS_ACCESS_KEY_ID=... AWS_SECRET_ACCESS_KEY=...
./strata admin create --bucket s3://my-filesystem --region eu-west-1 --key-file ~/my.key --generate-key
./strata --bucket s3://my-filesystem --region eu-west-1 --key-file ~/my.key
```

Against an on-premise or S3-compatible cluster — Dell ECS/ObjectScale, MinIO,
Ceph:

```bash
./strata --bucket s3://my-filesystem \
  --endpoint https://ecs.example.net --path-style --key-file ~/my.key
```

`--path-style` is required unless the endpoint resolves `<bucket>.<endpoint>` in
DNS, which on-premise clusters typically do not. The bucket must already exist;
strata never creates one. For `strata admin create` it must also be empty, as above.

**Permissions.** The access keys need `s3:GetObject`, `s3:PutObject` and
`s3:ListBucket` for the bucket. A read-only mount needs no `s3:PutObject`. Without
`s3:ListBucket`, AWS answers 403 for an object that does not exist, and strata refuses
the mount: "the keys may be wrong or lack a permission".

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
the bucket. strata also refuses a path with a `..` that can lead to two different
directories, such as `link/../b` if `link` is a symbolic link. Give the path without `..`.

`--endpoint` names the server alone, as `https://HOST` or `https://HOST:PORT`, or
the same with `http://`. strata refuses a path, a query and a user name in it.

### Encryption

You choose at the creation whether a filesystem is encrypted, and it stays so for good.
`strata admin create` takes either `--key-file PATH` or `--no-encryption`, and
`--generate-key` makes the key file first. An encrypted filesystem is encrypted before
anything leaves the machine. Someone who reads the bucket without the key learns no
content and no file name. They still see how many objects there are, and their sizes
and times
([ADR 0062](docs/adr/0062-client-side-encryption-derives-every-key-from-one-key-file-and-a-configuration-object-says-how-to-open-the-bucket.md)).

> **Caution:** With `--no-encryption`, strata stores everything as it is. Anyone who can read
> the bucket can read every file and every name. You cannot encrypt such a filesystem later.
> You can only make a new, encrypted one in another bucket, and copy the files into it. The
> old bucket stays readable until you delete it. Delete it only after you have compared the
> files in both.

> **Caution:** If you lose the key file, you lose the data, and nobody can help. Keep a
> copy of the key file, and a copy of the object `strata-config`, outside the bucket. A
> filesystem that is not encrypted needs the copy of `strata-config` too.

The key file must belong to the user that strata runs as, or to root. Its mode must give
nobody else access. It must not be in the directory of a local bucket. strata checks these
rules. Take care of these points yourself:

- strata does not look at access control lists. Make sure that the key file has none that
  lets another user read it.
- strata does not look at the directories above the key file. Make sure that no other user
  can change them.
- The key and the contents of files are in the memory of strata, so a swap device or a core
  dump can hold them. Encrypt the swap device, and turn off core dumps.

### If your files are in a bucket of v0.2.3 or older

Every release up to v0.2.3 stores a filesystem in bucket format 2 or older. strata from
`main` mounts only format 3. It refuses an older bucket by name, and writes nothing to
its filesystem, whatever command you give. `strata admin test-store` writes only its own
objects, under `strata-check/`.

The steps to copy the files into a new filesystem come before the next release. Until
then, keep using v0.2.3 for such a bucket. Its commands and its procedures are in
[its README](https://github.com/einot/StrataFS/blob/v0.2.3/README.md). To build it:

1. In a clone of the repository, check out the release:

   ```bash
   git fetch --tags
   git checkout v0.2.3
   ```

2. Build it under a name of its own:

   ```bash
   go build -o strata-v0.2.3 ./cmd/strata
   ```

3. Make sure that `./strata-v0.2.3 --version` prints `version=v0.2.3` and
   `dirty=false`.
4. Go back to the branch `main`:

   ```bash
   git checkout main
   ```

**An old bucket that lost its `root`.** strata can refuse a bucket because it holds a
key that strata used in bucket format 2, but no `root`. That can be a filesystem of v0.2
or older whose object `root` was lost. **Do not empty this bucket.** Its chunks and
snapshots are what a recovery would work from. Restore `root` from a backup or an older
version of the object. Then copy the files out with v0.2.3. There is one exception. If
every key in the bucket begins with `snapshots/00000000000000000001-`, a first run was
cut short, and no file is lost.

### Flags

`strata --help` lists every flag. A long flag takes two dashes. Give its value as
`--bucket X` or `--bucket=X`. A flag that is only on or off takes a value with `=`, as
in `--read-only=false`.

These flags of a mount change what strata holds in memory, and when it stores changes:

| Flag | Default | Meaning |
|---|---|---|
| `--cache` | 256 | The size of the block cache in MiB. 0 means no cache, and is slow |
| `--max-dirty` | 256 | The most unsaved changes to hold, in MiB, before a call waits for the store. The least value is 10 for chunks of up to 1 MiB, 70 at 16 MiB and 134 at 32 MiB |
| `--commit-interval` | 5s | How often strata stores changes that no call waits for |
| `--async-namespace` | off | Answers a call that creates, removes or renames a name, or changes attributes, before the change is in the bucket |

The two sizes do not bound the whole process. With the defaults and chunks of up to
1 MiB, strata can need about 1.6 GiB. That number is calculated, not measured.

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
flag nor the command at the start, an empty value, and a value out of range, such as
`--cache -1`. Such a command line exits with status 2, and strata does not touch the
bucket
([ADR 0049](docs/adr/0049-a-long-flag-takes-two-dashes-and-a-one-letter-flag-takes-one.md)).
There is one exception. If `--max-dirty` is too small for the chunks of the filesystem,
strata finds that out only after it has read the bucket. It then writes nothing, and exits
with status 1.

### Passing credentials without writing them down

Credentials come only from the environment — never from a flag, so they never
appear in `ps` output. On macOS, keep them in the Keychain rather than in a
file or a shell profile:

1. Store the access key ID. The command asks for it, because `-w` is the last word:

   ```bash
   security add-generic-password -a "$USER" -s myfs-key -w
   ```

2. Store the secret access key in the same way:

   ```bash
   security add-generic-password -a "$USER" -s myfs-secret -w
   ```

3. Start strata with both. Leave `--key-file` out if the filesystem is not encrypted:

   ```bash
   AWS_ACCESS_KEY_ID=$(security find-generic-password -a "$USER" -s myfs-key -w) \
   AWS_SECRET_ACCESS_KEY=$(security find-generic-password -a "$USER" -s myfs-secret -w) \
   ./strata --bucket s3://my-filesystem --endpoint https://ecs.example.net --path-style --key-file ~/my.key
   ```

4. Make sure that strata prints the mount command.

Neither value lands in a file, in shell history, or on a command line.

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
because `strata admin create` ran as that uid or with `--uid 65534`, `sudo`
acts as its owner.

To act as root, start strata with `--allow-root`. You need it once if a bucket
holds files that root owns, or if `strata admin create` ran as root or with
`--uid 0`, when the top directory belongs to root. strata warns about the second
at startup.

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

### While the store is away, and after a crash

**While the store is away.** Programs wait until the store answers again, also if the
access keys are wrong. A program waits when it reads, lists or looks at a file. It waits
in `fsync`, and in `close` after it wrote. It also waits when it creates, removes or
renames a name, or changes attributes. A program that writes can go on for a while. Then
it waits too, once strata holds as many unsaved changes as `--max-dirty` permits, or
needs data from the store. There is no limit. The log of strata says why. Look there
first if a program hangs. If you can, wait until the store answers again.

> **Caution:** If you stop strata while the store is away, the changes that are not stored
> yet are lost. strata tries to store them for up to 60 s, and then says how many are lost.

To end the wait all the same, stop the program, or stop strata and unmount with
`sudo umount -f`.

**When a program gets an I/O error.** A read gets one only for data that is missing or
damaged. A call that creates, removes or renames a name, or that changes attributes, can
get one when the store goes away during the call. strata had then made the change, and
could not store it within 2 minutes. It goes on trying, so the change can still be stored
later. If another program writes to the bucket, strata stores nothing more. `fsync` and
`close` then get an I/O error too.

**What a crash can undo.** If a call that creates, removes or renames a name, or that
changes attributes, has returned without an error, the change is in the bucket. With
`--async-namespace` it can be lost. Data that a program wrote is in the bucket once
`fsync` or `close` has returned without an error.

### Copy files from a read-only mount

A read-only mount shows what another mount has stored, usually within about a minute.
Files can therefore change while you copy them. The copy can then hold files of
different moments, and no error says so. For a consistent copy:

1. Stop the programs that write to the filesystem.
2. On the machine of the writable mount, unmount it:

   ```bash
   sudo umount /tmp/strata-mnt
   ```

3. Stop that strata with Ctrl-C or `SIGTERM`.
4. Make sure that it logs `clean shutdown` and exits with status 0. If it does not, the
   newest changes can be missing in the bucket.
5. If a read-only mount of this bucket runs already, unmount it and stop its strata.
6. Start strata with `--read-only`, and mount it.
7. Copy the files. Until the copy is complete, start no writable mount of this bucket.
8. Make sure that the copy ended without an error.

Step 5 is necessary because strata does not say when a running read-only mount has moved
to the newest state. A new one starts from it. Views of the filesystem that never change
come with snapshots, in a later release.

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

The rows about the two kernel NFS clients are from releases up to v0.2.3, which use
bucket format 2. For format 3, CI mounts strata on Linux with a local bucket. The other
tests by hand come before the next release.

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
protection for `fsinfo` at all. ECS rejected it correctly in that run, so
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
under `strata-check/`. A local directory must exist: the command creates none. The
command also needs the permission `s3:DeleteObject`, which nothing else in strata needs.

The last row of the report is the one that matters. An endpoint that *accepts* a write
conditioned on a superseded ETag cannot protect `fsinfo`, so two mounts of the same
bucket will silently overwrite each other's changes. strata still runs there, and you
must guarantee a single writer yourself.

An endpoint that answers a conditional write with HTTP 501 gives no protection either. A
conditional-write row above then reads `not supported`. There strata fails closed:
`strata admin create` makes no filesystem, a mount stores nothing, and
`strata admin test-store` reports the endpoint as not working. Some endpoints honour
`If-None-Match` and answer 501 only to `If-Match`. There `strata admin create` makes an
empty filesystem, and a mount then stores nothing in it.

If you can guarantee a single writer, give `--allow-unconditional-root` to all three.
strata then writes `strata-config` and `fsinfo` without a condition where the store answers
501
([ADR 0021](docs/adr/0021-the-unconditional-root-write-needs-the-operators-opt-in.md)).

> **Caution:** With this flag, a second mount of the bucket goes undetected. A write that
> got no reply can also land late, with a single writer too. It can then put an older
> `fsinfo` back, and what was stored after that one is lost. It can also replace
> `strata-config`, so keep a copy of that object.

## Looking into a bucket without mounting it

`strata` only mounts. Two commands under `strata admin` read a bucket:

- `strata admin info` shows the filesystem in the bucket.
- `strata admin check` checks that the files have all their chunks, and that the metadata
  is sound.

They write nothing, so you can run them while strata serves the bucket. They take
`--bucket`, `--endpoint`, `--region`, `--path-style` and `--key-file` as a mount does, and
the same credentials. The command comes before the flags. `strata admin --help` lists the
commands, and `strata admin info --help` lists the flags of one
([ADR 0070](docs/adr/0070-strata-only-mounts-and-strata-admin-describes-and-checks-a-filesystem.md)).

No release has these names yet. v0.2.3 has other ones, for its own bucket format:

| v0.2.3 | Now |
|---|---|
| `strata info` | `strata admin info` |
| `strata verify` | `strata admin check` |
| `strata --check` | `strata admin test-store` |
| `strata snapshots` | None. `strata admin info` lists the older roots |

An old name exits with status 2, and the error gives the new one.

```text
$ ./strata admin info --bucket s3://my-filesystem
bucket="s3://my-filesystem" format=3 id=9f2c… fsid=8121408871920731341
encryption=none max-chunk=1048576 compression=none verified=digest
level=1 epoch=4182 stored=2026-12-29T09:14:02Z writer="alder/5120"
inodes=11085 used-bytes=48318382080
window=86400 keep=16 retained=2 snapshots=none reservation=none
retained epoch=4181 stored=2026-12-29T09:13:57Z inodes=11085 used-bytes=48318380032
retained epoch=4180 stored=2026-12-29T09:13:52Z inodes=11084 used-bytes=48318379008
```

The sample shortens the `id`. The command prints it whole.

- `epoch` is the number of the last consistency point, `stored` is its time, and `writer`
  is the host and process that made it.
- `used-bytes` is what the files use, without holes. The bucket can hold more, because
  strata deletes no block.
- `verified=key` says that the key fits, so nobody without the key has changed
  `strata-config`. `verified=digest` is for a filesystem that is not encrypted.
- Each line `retained` is an older root that `fsinfo` still holds. No command goes back
  to one yet.

> **Caution:** In a filesystem that is not encrypted, the commands find accidental damage
> and not a deliberate change. Someone who can write to the bucket can change a file and
> store everything that fits it. Both commands then report no damage. In an encrypted
> filesystem that needs the key, but an old state can be put back. Give write access to
> the bucket only to those whom you trust with every file.

The report goes to standard output. Log records and errors go to standard error.
The exit status says what was found:

| Status | Meaning |
|---|---|
| 0 | No damage was found. For `check`, everything was looked at |
| 1 | strata cannot tell: there is no filesystem, the key is wrong, the format is unknown, the bucket gave an error, or a check is not complete |
| 2 | The command line is wrong |
| 3 | Something is lost or damaged |

`strata admin info` looks only at `strata-config`, `fsinfo` and the root directory. Its
status 0 does not mean that every file can be read. `strata admin check` looks at the
rest.

### Checking the chunks

```text
$ ./strata admin check --bucket s3://my-filesystem
missing epoch=4182 kind=data block=b/9f2c… inode=77 offset=2097152 length=1048576
path inode=77 file="/photos/2025/IMG_0412.jpg"
result=damaged complete=yes epoch=4182 contents=no objects=11085 chunks=29702 missing=1 damaged=0 malformed=0 record=0 entry=0 links=0 loop=0 newer=0 unchecked=0 totals=0 unreached=0 paths=all
```

`strata admin check` finds damage that no one has read yet. It checks the files as they
were at the last consistency point before it started. It has two flags of its own:

- **`--contents`** fetches every chunk and compares its bytes with its name. Without it,
  the command only compares the names of the chunks with a listing of the bucket. It then
  does not find a chunk whose bytes changed. It reads all metadata in both cases.
- **`--memory`** is how much memory the check plans for, in MiB: 1024 by default, and from
  512 to 65536. With less memory than the filesystem needs, the check lists the bucket
  more than once. With the default, that begins above 64 TiB in chunks of 1 MiB.

Each line but the last is one finding:

| First word | Meaning |
|---|---|
| `missing` | The bucket does not hold a block |
| `damaged` | The bytes of a block are not the ones that strata stored |
| `malformed`, `record`, `entry`, `links`, `loop` | The metadata contradicts itself. The cause is a bug in strata or a deliberate change |
| `newer` | A newer release wrote this. It is not damage |
| `unchecked` | Nothing is known about the block, for example because the bucket gave an error. It is not damage |
| `totals` | The numbers that `df` shows are wrong. It is not damage |
| `path` | The path of an object that an earlier line names by its `inode` |

- `kind=data` is a chunk of a file. Every other `kind` is metadata.
- `offset` is the byte where the block begins in the file.
- `file` is the path from the root of the mount. Characters outside ASCII and control
  characters are printed as escapes. `file=none` says that no path leads to the object.
- The last line has the verdict: `intact`, `damaged`, or `unknown` if strata cannot tell.
- `complete=no` means that the command could not check everything. The error says why.
- If there is no line with `result=`, the run did not finish or could not start. Do not
  take it for a healthy bucket.

Ctrl-C ends a run at once. The findings that were printed are still true, but the next run
starts from the beginning. A log record on standard error shows the progress, at most once
each 10 seconds.

For 10 TiB in a million files, a check takes about 4 minutes, and one with `--contents`
about 4 hours. Both times are calculated from the measured speed of one store. Without
`--contents`, chunks that no file uses add to the time, because the command lists every
chunk in the bucket. `--contents` downloads all the data, which a cloud provider can
charge for.

### If `strata admin check` finds damage

The full procedures come before the next release. What holds already is in the table below.
Look at every line of the report before you act. If one line forbids you to delete or to
create something, that holds for the whole filesystem, and not only for that file.

| The line | What to do |
|---|---|
| `missing` or `damaged`, with `kind=data` | Follow *Repair a file*. If the `path` line of its `inode` says `file=none`, the last line says `complete=yes`, and there is no `entry` and no `loop` line, do nothing: no path leads to the file. If there is one, this can be a file that you miss, so do what the row for that line says |
| `missing` or `damaged`, with another `kind` | Delete nothing in the bucket. Everything below that place cannot be read. Do *Save your files before you stop strata* with the files that you can still read. No strata tool repairs this yet |
| `entry`, with `urgent=yes` | Create nothing in this filesystem. Do *Save your files before you stop strata* |
| `malformed`, `record`, any other `entry`, `links` or `loop` | Delete nothing, neither in the bucket nor through the mount. Do *Save your files before you stop strata*. Find out who can write to the bucket. If no one changed it, report the line as a bug |
| `unchecked`, or `result=unknown` | Correct the error that the line shows, and run the check again while nothing changes files |
| `newer` | Run the check again with a newer release. Before you stop strata for it, do *Save your files before you stop strata* |
| `totals`, or the warning `objects without a name use space in this filesystem` | Nothing. No file is damaged |

#### Save your files before you stop strata

A strata that runs can hold the only copy of your newest changes, and the only good copy of
a chunk. It can also be the last way to read your files, for example if an object of the
bucket or the key file is lost. The log, the check and the times of the files do not show
every such case. So there is one rule: copy every file that you need, before you stop any
strata.

> **Caution:** Until step 7 permits it, do not stop strata, do not unmount, and do not
> restart the machine. Start no writable mount of this bucket on any machine.

If you did steps 1 to 6 already, every strata of step 2 still runs, and no program wrote
since then, do only step 7.

1. Stop the programs that write to the filesystem, on every machine.
2. Find every strata that has this bucket mounted, on every machine. Read-only mounts count
   too: one of them can show files that no other mount has. `writer` of `strata admin info`
   names only the host and the process that stored last.
3. If none runs, start strata with `--read-only`, and mount. Such a mount changes nothing in
   the bucket. If strata refuses the bucket, go to *If strata refuses the bucket*.
4. If `strata admin check` named files, copy these first, from each mount. The good copy of
   a chunk can leave the memory of strata when you read many other files.
5. Copy every file that you need, from each mount:

   - Copy to another disk, into a new, empty directory for each mount. Use other new
     directories than in step 4.
   - Do not write over a backup or an earlier copy.
   - Copy a file from every mount that shows it, because the versions can differ.

   If you have no room for so much data, compare first, as described below the steps.
6. For each copy that did not succeed, do this:

   | What happened | What to do |
   |---|---|
   | The disk for the copies is full | Free space there, or use one more disk. Then copy the file again |
   | The copy failed with an I/O error | Save what can be read, with steps 1 and 2 of *If you have no good copy*. Use a new name that says so. Only then delete the failed copy |
   | The copy waits and does not end | The store is away, and the log of strata says why. Correct the cause. The copy then goes on by itself. If you cannot correct it soon, stop the copy, and first copy every file that does not wait. Keep strata running until the store is back, unless it is lost for ever |
   | The copy waits, and strata needs new access keys | strata reads the keys only at its start. If you can, make the old keys valid again. If you cannot, stop the copy, and first copy every file that does not wait. Then start one more strata with the new keys, as in steps 1 and 2 of the comparison below. Copy from there the files that wait. The newest changes to these files can be lost |

7. Make sure that both of these are true:

   - Each file that you need is copied from each mount without an error, or you did for it
     what the table says, or its directory needs no copy by the comparison. If you corrected
     or restored something in the bucket or the store, first copy again, under a new name,
     each file whose copy failed before. A comparison made before you restored an object of
     the bucket does not count: repeat it with a new strata.
   - `strata admin info` exits with status 0 now. Run it with the `--bucket`, the key file,
     the flags for the store and the access keys that you will use for the next start.

   If one is not true, do not stop strata. For the first one, go back to step 5 with the files
   that are left. For the second one, do what the table in *If strata refuses the bucket*
   says, and repeat this step. If you cannot correct it, the strata that runs is the last way
   to read this filesystem. Then copy every file, and not only those that you need now,
   before you stop it.

Only now you can unmount and stop strata. Keep all copies until the procedure that sent you
here says that you can delete them.

**If you have no room for all copies.** A new read-only mount shows only what is in the
bucket. A directory that is the same on it needs no copy. The comparison reads every file
two times. That can take long, and a cloud provider can charge for it. Do steps 1 to 4 above
first. Then do this for each mount of step 2, on its machine:

1. Start one more strata for the same bucket, with `--read-only` and with a free port, such
   as `--listen 127.0.0.1:20491`. Do not use one that ran before.
2. Mount it on another empty directory, such as `/tmp/strata-new`. In the command that strata
   prints, change only the directory.
3. Make sure that the system takes them for two filesystems. This command must print two
   different numbers. If they are equal, the comparison proves nothing, and you must copy:

   ```bash
   stat -f %d /tmp/strata-mnt /tmp/strata-new    # on Linux: stat -c %d
   ```

4. Compare one small directory at a time. DIR must not be a symbolic link. `diff` can follow
   a link back to the old mount: compare or copy the directory where the files really are.
   This changes nothing:

   ```bash
   diff -rq /tmp/strata-mnt/DIR /tmp/strata-new/DIR; echo "status $?"
   ```

5. If the command prints `status 0` and no other line, this directory needs no copy. An error
   can come with `status 0` too, in a line of its own. In every other case, copy at once the
   files that `diff` names, as in step 5 above, and then the rest of the directory. In place
   of the rest, you can compare each directory in it, and copy the files directly in it.
6. Repeat steps 4 and 5 for every directory that you need, and copy the files that are
   directly in the root of the mount. Then go on with step 6 above.

`diff` compares names and contents. It does not compare owners, modes and times, or where a
symbolic link leads. If you changed only these, a restart can lose the change.

#### Repair a file

You need the right contents of the file, from a backup or from the mount itself. A mount
that has just started stores a chunk again when you write it, also if the bucket should
hold it already. This repairs every file that uses the chunk.

This procedure creates, replaces and deletes files. It is safe only if the last line of the
report says `complete=yes`, and every other line is one of these *permitted lines*:

- `missing` or `damaged`, with `kind=data`. This is the damage that you repair here.
- `path`.
- `totals`. It is harmless: only the numbers that `df` shows are wrong.

The warning `objects without a name use space in this filesystem` is harmless too. Every
other line is not. `newer` and `unchecked` say that something was not looked at. If the
report has another line, or says `complete=no`, do only *Save your files before you stop
strata*. Then do what the table above says. If the report is safe, do steps 1 to 4 in every
case, also if you have no good copy of any file.

1. If strata has this bucket mounted, on any machine, do *Save your files before you stop
   strata* to its end. If no strata runs, go to step 3.

   > **Caution:** The next step stops strata. What is only in its memory, and in no copy, can
   > then be lost for good. Do not do it before step 7 of that procedure permits it.

2. If the log of a strata says `a consistency point was not stored`, look for the cause in its
   `err`. Correct it before step 3, because the next strata can meet it too. Unmount every
   mount of this bucket, on every machine, and stop each strata with Ctrl-C or `SIGTERM`. If
   an unmount does not end, stop its strata, and unmount with `sudo umount -f`. Make sure
   that no strata has this bucket mounted any more.
3. Start strata on one machine, without `--read-only`, and mount. If strata refuses the
   bucket, go to *If strata refuses the bucket*.

   > **Caution:** Start no other writable mount before the end of this procedure. strata
   > starts a second one without an error. Once one of the two stores a change, the other one
   > can store nothing more, and its newest changes are lost when it stops.

4. If you saved files, compare each copy with the file on the mount. Copy back those that are
   missing or different there. Leave out the files that the check named, and those of which
   you saved only a part: the next steps repair them.

   > **Caution:** The file on the mount can be newer than your copy, if another mount or
   > program wrote it. The copies from two mounts can differ too. Look at both versions before
   > you replace one. If you are not sure, keep both.

   A file that you deleted, or the old name of a file that you renamed, can be there again.
   Delete it only after step 10.
5. For each file that the check named, or of which you saved only a part, choose a good copy:
   one that you saved whole, or one from a backup. A copy that you saved can have newer
   changes than a backup. If you have no good copy of any file, go to *If you have no good
   copy*. If you have some, do the steps below with those, and go there afterwards for the
   other files.
6. Copy each good copy from the other disk to a new name on the mount, beside the damaged
   file. If this fails, delete the new copy on the mount, correct the cause, and copy again.
7. Run `strata admin check` again, with the same flags as before. If its last line does not
   say `complete=yes`, correct the error that it prints, and repeat this step. If there is a
   line that is not a permitted one, stop here, delete nothing, and do what the table above
   says.
8. If the last line says `paths=all`, and a file is no longer named, compare it with its new
   copy on the mount. If they are the same, the file is whole again: delete the new copy. If
   they differ, the copy can have the newest changes: keep the version that you want. If the
   file cannot be read, go on with step 9. If the last line says `paths=some`, more is damaged
   than the `path` lines name. Then keep the new copies, and first repair the files that are
   named: go on with step 9, or go back to step 5 for a file that you have not repaired yet.
9. If a file is still named, or cannot be read, your copy was another version. Decide whether
   to accept that version.

   > **Caution:** The damaged file can hold changes that your copy lacks. If you did not save
   > what can be read of it, do so now, with steps 1 and 2 of *If you have no good copy*. No
   > strata tool can get them back after the rename.

   To accept the version, make sure first that the new copy is whole:

   - The new copy is the same as the good copy on the other disk. Compare them with `cmp`.
   - If the last line says `paths=all`, no `path` line may name the new copy.
   - If it says `paths=some`, a missing `path` line proves nothing. Run `ls -i NEW_COPY`,
     which prints a number. No line of the report may have `inode=` with that number.

   Then rename the new copy over the damaged file, and go back to step 7.
10. Make sure that all of these are true for the last report:

    - The last line says `complete=yes` and `paths=all`.
    - Every other line is a permitted one.
    - Each `path` line says `file=none`.
    - Each file that you saved is on the mount, with the contents that you want.

    Only then delete the copies that you saved. If one of these is not true, keep all copies.
    Keep what you saved of a file that you replaced in step 9, until you are sure that you do
    not need it.

The check can still exit with status 3 for an object with `file=none`. If every other line
is a permitted one, no path leads to that object, and you need to do nothing about it.

#### If you have no good copy

*Save your files before you stop strata* uses steps 1 and 2 of this list, and no others. If
you come from there, do only these two, and go back.

Do steps 1 to 4 of *Repair a file* before you do the whole list. If the report says
`complete=no`, or has a line that is not a permitted one there, do not do steps 3 to 5 here.

If another file uses the same chunk and you have a good copy of that one, repair that one
first. The check prints the same `block` for both. If not, the damaged part of the file is
lost. You can keep the rest.

If a change on the mount fails with `Read-only file system`, this mount stores nothing. It
runs with `--read-only`, or its log says `the mount stores nothing more`. Then do not
restart strata at once, but go back to step 1 of *Repair a file*.

1. Run `strata admin info`, and note `max-chunk`. If the command does not print it, use
   `1024`, which is slower.
2. Copy what can be read to another disk, unless you did so before. This puts zeros in
   place of each damaged chunk, and can add zeros at the end:

   ```bash
   dd if=FILE of=COPY bs=MAX_CHUNK conv=noerror,sync
   ```

3. Look at the copy, and decide whether it is of use.

   > **Caution:** The next step replaces or deletes the damaged file. No strata tool can get
   > it back. Do step 2 first, also if you think that the copy is of no use.

4. If the copy is of use, copy it to a new name on the mount, and rename that over the
   damaged file. If it is not, delete the damaged file.
5. Run `strata admin check` with the same flags as before. Make sure that the last line
   says `complete=yes` and `paths=all`, and that no `path` line names the file. Keep what you
   saved in step 2, until you are sure that you do not need it. For the other copies that you
   saved, do step 10 of *Repair a file*.

### If strata refuses the bucket

Follow this section if a mount refuses a bucket that worked before, or if
`strata admin info` exits with status 1 or 3.

> **Caution:** If strata still runs on this bucket, on any machine, do not stop it, and do
> not unmount. It can be the last way to read your files. Do steps 1 to 6 of *Save your files
> before you stop strata* first. Then correct the bucket with the table below. If you have no
> room for all copies, copy the most important files, correct the bucket while strata runs,
> and then compare.

> **Caution:** Delete nothing in the bucket, and do not empty it. An object that looks
> useless can be the one that a repair needs. Before you replace an object, save the
> present one outside the bucket.

| What the error says | What to do |
|---|---|
| `the directory "…" of the bucket does not exist`, or `bucket: …: no such file or directory` | Do not make a filesystem there, although the error can propose it: it would be a new and empty one. Make sure that `--bucket` has the right path, and that the disk of this directory is mounted |
| `holds no filesystem; make one with "strata admin create"` | Do not create a filesystem in this bucket. Make sure first that `--bucket` and `--endpoint` name the right bucket. For a local directory, make sure that its disk is mounted. If it is the right bucket, everything in it was deleted. Restore every object, from a backup or from a bucket that keeps object versions |
| `holds strata-config and nothing else` | Do the same as in the row above. Use `strata admin create --resume` only if a creation was interrupted here, and this filesystem was never mounted |
| `it holds "…", which strata did not write` | Make sure that `--bucket` names the right bucket. If it does, find out who wrote that object, and do not delete it before you know. The objects of your filesystem are gone: restore them as in the row on `holds no filesystem` |
| `cannot be read` or `cannot be listed`, and an error of the store | Correct that error, for example the address, the access keys or a permission. If the store denies access, the error says `the keys may be wrong or lack a permission`. *Permissions* in *Running it* lists what strata needs. Nothing says that an object is damaged |
| `the filesystem is encrypted, and no key was given`, or `the key file "…" cannot be read` | Give `--key-file` with the key file of this filesystem. If every copy of the key file is lost, only a strata that still runs can read the files. Copy every file from it before it stops |
| `strata-config is damaged` | Restore `strata-config` from your copy |
| `no strata-config` | Someone deleted `strata-config`, and perhaps more: a strata that runs can store new blocks in a bucket that was emptied. Restore `strata-config` from your copy. Restore every other object that was deleted too, from a backup or from a bucket that keeps object versions |
| `the key is not this filesystem's key` | Find the right key file, or restore `strata-config` from your copy. If the key file is lost, do as in the row on `no key was given` |
| `a key was given, and the filesystem is not encrypted` | Find out first if someone changed the bucket. Only then leave `--key-file` out |
| `fsinfo belongs to another configuration object` | Do not replace `fsinfo` yet. Make sure first that `strata-config` in the bucket is that of this filesystem, and restore it from your copy if it is not. Only if it is the right one, go on as in the next row |
| `strata-config and blocks but no fsinfo`, or `fsinfo` is damaged or too long | Restore an older version of `fsinfo`, from a backup or from a bucket that keeps object versions. Begin with the newest one, because what was stored after that version is lost |
| `the root directory cannot be read`, and an error of the store | Correct that error, for example the address, the access keys or a permission |
| `the root directory cannot be read`, and a block that is missing or damaged | Restore the object that the error names, from a backup or from a bucket that keeps object versions. If you cannot, restore an older version of `fsinfo`, as in the row above for it. `strata admin check` shows no more here: it stops with the same error |

No strata tool rebuilds `fsinfo` yet. After you did what the table says:

1. Run `strata admin info`, and make sure that it exits with status 0. If it exits with
   another status, look at the table again. If the error names the object that you restored,
   use the next older copy of that object. The files in the bucket are then as they were at
   the time `stored` that the command prints, in UTC.
2. Run `strata admin check`. Status 0 of `strata admin info` does not say that the files are
   there. If blocks are `missing`, restore the objects that `block` names, if you can, and
   repeat this step.
3. If the check still finds damage, follow *If `strata admin check` finds damage* instead of
   the steps below.
4. If strata still runs on this bucket, on any machine, do step 7 of *Save your files before
   you stop strata*. Do not stop it before that step permits it.
5. Do steps 2 to 4 of *Repair a file*. They stop every strata, start one, and copy your files
   back.
6. Make sure that every file that you saved is on the mount, with the contents that you want.
   Only then delete the copies.

If you cannot correct the bucket, your copies are all that is left. Keep them, and copy them
into a new filesystem in another bucket.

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
  hard links, and they are planned for a later release
  ([docs/DESIGN.md](docs/DESIGN.md), section 14).
- **Device nodes, sockets and FIFOs.** `MKNOD` is answered with
  `NFS3ERR_NOTSUPP` for all of them, since a device node has no meaning in an
  object store. An archive that holds one does not extract completely, a program
  cannot create a socket or a FIFO in the mount, and the mount cannot serve as a
  root filesystem. This is not expected to change.
- **Access times on read.** Reading a file does not change its atime. Writing to
  it does, and so does setting the time, as `touch -a` does. If reads changed atime,
  a mount that is only read would still store new metadata all the time. Do not use
  atime to find files nobody reads.
- **File locks between clients.** strata serves NFS but not its separate lock
  protocol, NLM, so the mount commands above keep locks on the client. A lock
  works between programs using the same mount, and another machine's mount does
  not see it.
- **Names that are not valid UTF-8.** Linux allows any byte but `/` and NUL in a
  name. strata refuses to create a file, directory or symbolic link with a name
  that is not valid UTF-8, to rename one to such a name, and to make a symbolic
  link with such a target. The answer is `NFS3ERR_INVAL`, which Linux shows as
  `Invalid argument`. This affects old files whose names are in another
  encoding, such as Latin-1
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
- **The bucket only grows.** strata deletes no block. The chunks of a deleted file stay
  in the bucket, and so does the metadata of every older state. A command that finds and
  deletes them comes later ([docs/DESIGN.md](docs/DESIGN.md), section 14). The amounts
  below are calculated for chunks of 1 MiB, and not measured. They hold if you copy one
  file after another, without `--async-namespace`:
  - 1,000 small files leave about 200 MiB of old metadata. In a filesystem with about 100
    million files they leave 350 to 550 MiB.
  - One file of 10 GiB leaves about 20 MiB of old metadata. In addition, it can leave up
    to about 85 MiB of chunks that strata stored before they were full.

  A copy that also sets times or modes, such as `cp -p`, leaves more. Two things make the
  amounts for small files smaller
  ([ADR 0068](docs/adr/0068-a-call-that-must-be-durable-waits-for-a-consistency-point-that-it-shares.md),
  section 7):
  - **Copy many files at the same time.** The calls then share consistency points. In the
    best case, with 64 calls at once in a small directory, 1,000 files leave 2 to 13 MiB.
  - **`--async-namespace`.** 1,000 files then leave about 130 MiB, or 200 to 400 MiB in the
    very large filesystem. A crash can then undo changes that strata has answered.

  You can get the space back already now: copy the files into a new filesystem in another
  bucket, since a copy holds only what is live. Delete the old bucket only after you have
  compared the files in both.
- **A program that makes files one at a time is slow.** Each call that creates, removes
  or renames a name, or changes attributes, waits until the change is in the bucket. At
  the measured speed of one store that is about 12 to 21 calls per second. Calls that run
  at the same time share a consistency point, so they are faster together.
  `--async-namespace` turns the wait off, and a crash can then undo such changes. On
  Linux, `fsync` of a directory does not prevent that, and neither does `fsync` of a file
  with nothing new to store. The client sends neither of them.
- **A stop can take about 70 s.** Ctrl-C (`SIGINT`) or `SIGTERM` lets the calls that run
  end for up to 10 s, and then stores the last changes for up to 60 s. If strata cannot
  store them, it says how many are lost and exits with status 1. Any other signal that
  ends strata is a crash, a closing terminal's `SIGHUP` included.
- **A bucket in a local directory is not flushed to the disk.** So a power failure can
  lose even stored changes there.
- **Single writer per bucket.** Concurrent writers are detected, not merged.
  On a store without conditional writes they cannot be detected at all, so
  strata stores nothing there unless started with
  `--allow-unconditional-root`, which is your assertion that there is only one
  writer ([ADR 0021](docs/adr/0021-the-unconditional-root-write-needs-the-operators-opt-in.md)).
- **A read-only mount moves with the filesystem.** It shows what another mount has
  stored, usually within about a minute. Up to v0.2.3 it showed the state of its start
  until it was restarted. So files can change while you copy them. *Copy files from a
  read-only mount* says how to make a consistent copy.
- **An old state can be put back.** Someone who can write to the bucket can replace
  `fsinfo` with an older one. A mount that runs refuses it. A new mount opens the older
  state, and does not notice, also if the filesystem is encrypted.
- **strata does not look for damage by itself.** Every block that it fetches is checked,
  and a damaged one gives an I/O error. Run `strata admin check --contents` to find a
  damaged chunk that no one has read, and follow *Repair a file*.
- **If blocks were deleted from the bucket, restart strata before you restore files.**
  strata deletes no block, but another tool can. A mount remembers which blocks it has
  stored or fetched, and does not store them again unless a read has failed. A mount that
  has just started stores each block that you write. But copy your files out before the
  restart, because the memory of strata can hold the only good copy of a block. *Repair a
  file* gives the order of the steps.
- **Fixed-size chunking**, so inserting a byte at the front of a large file
  rewrites every chunk.
- **A file is at most 2^31 chunks long**: 2 PiB at the default 1 MiB chunk
  size, and proportionally more or less for a filesystem created with another
  `--chunk-size`, which is fixed when the filesystem is created. FSINFO
  advertises the limit, and a size past it, or a write that starts at or past
  it, fails with `NFS3ERR_FBIG`, and one that runs across it is cut short
  ([ADR 0064](docs/adr/0064-a-file-tree-is-a-doubling-grid-so-equal-bytes-give-an-equal-tree.md)).
- **The name `.snapshot` in the root directory is refused.** A later release uses it for
  snapshots.
- **Writes are buffered in memory** until a consistency point stores them, bounded by
  `--max-dirty`. Past it, a write waits
  ([ADR 0068](docs/adr/0068-a-call-that-must-be-durable-waits-for-a-consistency-point-that-it-shares.md)).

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

Nothing else is promised. The branch `main` mounts only bucket format 3, and no
release up to v0.2.3 has that format: see *If your files are in a bucket of v0.2.3 or
older*. An older release may refuse a bucket that a newer one has written to. A flag may
change its name, its meaning or its default, or be removed
([ADR 0045](docs/adr/0045-a-breaking-change-is-marked-and-an-unknown-format-is-refused.md)).

v0.1.0, v0.1.1, v0.2.0, v0.2.1, v0.2.2 and v0.2.3 use the same bucket format, and
each mounts a bucket that another of them wrote. There is one exception. v0.2.0 to
v0.2.3 can refuse a very large filesystem from v0.1.0 or v0.1.1 that is almost all
holes, or the same data repeated. *Honest limitations* in
[the README of v0.2.3](https://github.com/einot/StrataFS/blob/v0.2.3/README.md) gives the
sizes, in the entry
*A filesystem from v0.1 with very large sparse or repetitive files can be refused*.

The sections below are about these releases, and not about the branch `main`.

### Upgrade from v0.2.2

v0.2.3 changes no flag and no bucket format, and has no breaking change. So the
upgrade needs no other action. While a commit encodes the namespace, v0.2.3 holds a
second copy of the inode table in memory. At 3 million files, the peak memory grew
by about 1.1 GB in a test.

1. Copy the old `strata` program to another name. A return to v0.2.2 needs it.
2. Build v0.2.3 as *If your files are in a bucket of v0.2.3 or older* says. The program
   is then `strata-v0.2.3`.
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
2. Build v0.2.3 as *If your files are in a bucket of v0.2.3 or older* says. The program
   is then `strata-v0.2.3`.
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
3. Build v0.2.3 as *If your files are in a bucket of v0.2.3 or older* says. The program
   is then `strata-v0.2.3`.
4. If your endpoint redirects, find the address that it redirects to.
5. Run `./strata-v0.2.3 info` of the new build with the `--bucket`, `--endpoint`, `--region`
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
    `./strata-v0.2.3 info` exits with status 0, and that your files are in the mount.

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
4. Build v0.2.3 as *If your files are in a bucket of v0.2.3 or older* says. The program
   is then `strata-v0.2.3`.
5. Run `./strata-v0.2.3 info` of the new build with the `--bucket`, `--endpoint`, `--region`
   and `--path-style` flags that you use for the mount. It writes nothing, so the old
   release can keep running.

   > **Caution:** If `info` fails with `stored bytes decompress to more than`, v0.2.3
   > refuses to mount the bucket. Do step 6 with the old release before you go on.

6. If `info` fails with that text, remove files as the entry in *Honest limitations* of
   the README of v0.2.3 says. Then go back to step 5.
7. Unmount the filesystem.
8. Stop strata.
9. Start the new build with the corrected command line.
10. Mount the filesystem again.
11. Make sure that the first record in strata's log has `version=v0.2.3`, that
    `./strata-v0.2.3 info` exits with status 0, and that your files are in the mount.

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
