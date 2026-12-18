# 0062. Client-side encryption derives every key from one key file, and a configuration object says how to open the bucket

**Status:** Proposed. The direction is the owner's, of 2026-12-13 and 2026-12-17.
The details wait for `security-auditor`'s early read (D14) and for the owner's
answer on the choices under *Assumptions*.
**Date:** 2026-12-18
**Issue:** #17 and #54; with #15

## Context

**What forced a decision now.** v0.3 writes a new bucket format, format 3 (ADR
0061). Encryption changes the name of every block and the bytes of every object. A
later change would be another format, and every user would copy again. So the block
layer (ADR 0063) needs these rules before its code is written.

**The owner's decisions**, as the session gave them. This ADR changes one of them, D5,
and says so there. It does not reopen the others.

- **The threat** is anyone who can read the bucket: storage administrators, backups
  and leaked credentials. ECS encryption at rest is not enough.
- **Encryption is chosen when the filesystem is created**, and never changes. There
  is no conversion, and no bucket mixes plaintext and encrypted data.
- **A configuration object** says whether and how the filesystem is encrypted, and
  lets strata test a key. It is small, unencrypted and holds nothing sensitive. It is
  written once, create-only, and every mount reads it first.
- **A mount fails before it touches anything else** when:
  - the key is wrong or missing;
  - a key is given for an unencrypted filesystem;
  - the configuration object is missing from a bucket that holds data.
- **D4.** Encryption ships in v0.3.
- **D5**, the construction:
  - Every key comes from the key file through HKDF. The name key gives block names:
    HMAC-SHA-256 of the plaintext. Each block's own encryption key comes from HKDF
    over its name.
  - Bodies are AES-256-GCM with a zero nonce. With one key for each plaintext, that is
    safe. A second upload has the same bytes, so deduplication and the idempotent
    upload keep working.
  - Associated data: the block's kind and the format version. The block's name can be
    in it too, because it is not a digest of the ciphertext.
  - A fetch checks the GCM tag, and computes the HMAC again as well.
  - `fsinfo` is encrypted with a random nonce under its own key. A nonce made from the
    epoch would repeat after a failed point is tried again.
  - Plain mode keeps SHA-256 names.
  - Documented limits: object sizes, counts and times stay visible. Rollback by
    someone with write access is not detected. Deduplication works only within one
    filesystem. In encrypted mode, a block's hash no longer grants read access.
  - **Owner:** this ADR changes D5. D5 has one name key, and puts the kind in the
    associated data only. Here each kind has its own name key, and the kind also enters
    the key of the body. §3 makes the change, §4's case 2 gives the reason, and
    Assumption 1 gives the cost. The session has told the owner, who has not yet ruled
    on it.
- **D6.** No data key is wrapped. A new key means a new filesystem and a copy.
- **D7.** The key file holds 32 random bytes. It is not a passphrase.
- **D8.** `strata create` needs `--key-file F` or `--no-encryption`.
- **D14.** `security-auditor` reads this ADR before code is written.

**What this constrains.** ADRs 0063, 0064, 0066, 0067, 0070 and 0072, and
`docs/DESIGN.md` §3 and §13, which hold the normative formats. It changes no code
and nothing in `internal/vfs`.

**Terms.** *Plain* and *encrypted* are the two modes of a filesystem. A *name* is the
32 bytes that identify a block and that a reference holds. `‖` joins byte strings.
Labels in `code` are their ASCII bytes, with no terminator. All integers are
big-endian.

## Decision

### 1. What is claimed

| Attacker | What encrypted mode claims |
|---|---|
| **R** reads the whole bucket at any time, earlier versions included | R learns no file content, no file name, no attribute and no digest of plaintext. R learns what §11 lists |
| **W** also writes, replaces and deletes objects | W cannot make strata accept a block or an `fsinfo` that this filesystem's key did not seal. While the operator gives the key, W cannot make strata write plaintext. W can destroy, withhold and roll back (§11) |
| **H** controls the host that runs strata | Nothing is claimed |

Plain mode claims nothing against R or W. Its digests find accidental damage only.

**The chain of trust in encrypted mode.** The operator's key opens the configuration
object's check. The `fsinfo` key then opens `fsinfo`. `fsinfo` holds the root inodes,
and each reference below them holds a name that only the key can compute. So every
byte that strata uses is tied to the key.

### 2. The keys

**The inputs:**

- `K`, the 32 bytes of the key file (§8);
- `id`, 32 bytes from `crypto/rand`, drawn when the filesystem is created and stored
  in the configuration object (§6). It is public.

**The derivation** is HKDF of RFC 5869 with SHA-256. One extract makes `PRK`. Each
key is one expand of 32 bytes:

```
PRK = HKDF-Extract(salt = id, IKM = K)
key = HKDF-Expand(PRK, info = label, L = 32)
```

| Key | Label | Its one use |
|---|---|---|
| `checkKey` | `strata/3/check` | HMAC over the configuration object (§6) |
| `fsinfoKey` | `strata/3/fsinfo` | AES-256-GCM of `fsinfo` (§5) |
| `nameKey[data]` | `strata/3/name/data` | HMAC that names `data` blocks (§3) |
| `nameKey[indirect]` | `strata/3/name/indirect` | the same, for `indirect` blocks |
| `nameKey[inode-file]` | `strata/3/name/inode-file` | the same, for `inode-file` blocks |
| `nameKey[dirent]` | `strata/3/name/dirent` | the same, for `dirent` blocks |
| `bodyKey` | `strata/3/body` | HKDF-Expand of each block's own key (§3) |

- **The `3` is the bucket format.** A later format uses other labels, so it never
  derives a key of format 3.
- **No key has two uses.** `PRK` and `bodyKey` are inputs of HKDF-Expand only.
- **A later ADR that needs a key** adds a label to this table. ADR 0066 may do so for
  the order of a directory. No code derives a key by another route.
- **Go.** `hkdf.Extract(sha256.New, K, id)`, then
  `hkdf.Expand(sha256.New, prk, label, 32)`. Both are in the standard library since
  Go 1.24.

**Why `id` enters.** Two filesystems made with one key file must not share names or
keys. If they did, a reader of both buckets could see which blocks they have in
common. With `id` as the salt, every key differs. RFC 5869 §3.1 recommends such a
salt and says that it need not be secret.

**`id` can be altered by W.** RFC 5869 §3.4 warns against a salt that an attacker
chose. Here an altered `id` gives another `checkKey`, so the check of §6 fails and
strata stops. No value that was derived from the altered `id` leaves the process.

**One key file for each filesystem is still the advice.** With one key file for two
filesystems, W can replace the whole of one bucket with the whole of the other, and
the key opens it. W can also put the `strata-config` of the first into an empty bucket
before `strata create` runs there. The second filesystem then shares the first one's
`id` and names. §4's invariant still holds (its case 7), but R can compare the two.

### 3. Names and bodies of blocks

**The kinds** are the four of `docs/DESIGN.md` §3 that are blocks: `data`,
`indirect`, `inode-file` and `dirent`. These words are the bytes that the labels use.

| | Plain | Encrypted |
|---|---|---|
| Name | `SHA-256(P)` | `HMAC-SHA-256(nameKey[kind], P)` |
| Body | `P` | `AES-256-GCM(blockKey, nonce, P, A)`: the ciphertext, then the 16-byte tag |
| Body length | `len(P)` | `len(P) + 16` |
| Object key | `b/` or `m/`, then the name as 64 lowercase hex characters | the same |

`P` is the block's plaintext, exactly as ADRs 0064 to 0066 encode it. In encrypted
mode:

```
A        = "strata/3/block/" ‖ kind ‖ "/" ‖ name      name is its 32 raw bytes
blockKey = HKDF-Expand(bodyKey, info = A, L = 32)
nonce    = 12 zero bytes
```

`A` is both the HKDF info and the associated data. The last 32 bytes of `A` are the
name, and no kind holds a `/`, so two different pairs of kind and name never give the
same `A`.

**A fetch** of a block knows the kind and the name, because the reference that led to
it says both. It does this, in this order:

1. Refuse a body that is longer than the limit of §12, or shorter than 16 bytes.
2. Open the body with `blockKey`, the zero nonce and `A`. A bad tag is damage.
3. Compute the name of the plaintext and compare it with the name asked for. A
   difference is damage.
4. Only then give the plaintext to the caller.

In plain mode the fetch does steps 1, 3 and 4.

**Why both checks.** The tag alone shows that someone with the key made the body.
GCM does not promise that one ciphertext opens under only one key. The HMAC ties the
plaintext to the one name that the parent holds, and gives both modes the same rule:
a fetched block hashes to its name.

**A name of 32 zero bytes** stands for a hole (ADR 0001). Sealing refuses to produce
one. The chance is 2^-256.

**The kind is part of the name** in encrypted mode, where in plain mode it is not. D5
asked for the kind in the associated data only. That is not safe with a zero nonce
(§4, case 2). So this ADR gives each kind its own name key. That changes D5, and the
owner has not yet ruled on it (Assumption 1).

### 4. Why a zero nonce is safe here

GCM fails badly when one key and nonce encrypt two different messages. RFC 5116
§5.1.1 says that the attacker then learns the XOR of the plaintexts and can forge. It
excepts the case where "the plaintext and AD values in both invocations of the
encrypt operation were identical". That case is the whole argument.

**The invariant.** One `blockKey` only ever encrypts one plaintext with one
associated data.

It holds because `blockKey` and `A` are functions of the kind and the name, and the
name is a keyed hash of the plaintext. So a second encryption under the same key has
the same inputs, and gives the same bytes. That is what makes an upload idempotent.

**What could break it, and what prevents each:**

| | What could break it | What prevents it |
|---|---|---|
| 1 | Two plaintexts of one kind with one name | HMAC-SHA-256's 256-bit output. The bound is below |
| 2 | One plaintext stored as two kinds, such as a file that holds the bytes of an `indirect` block | Each kind has its own name key, and the kind is in `A`. With one name for both, one key would make two tags over different associated data, which reveals GCM's authentication key |
| 3 | A change of format that changes the body or `A` | The format number is in every label (§2) |
| 4 | Compression whose output differs between releases | Nothing is compressed (§12). The bytes that are named are the bytes that are encrypted |
| 5 | A buffer that changes between the HMAC and the encryption | Sealing first copies the plaintext into the buffer that it will return. It names that copy, and encrypts it in place |
| 6 | A caller that gives a wrong name | No function takes a name and a plaintext and seals them (§13) |
| 7 | A copy of the bucket, mounted and written apart from the original | Both have the same keys. Equal names still mean equal plaintexts, so the invariant holds across both |
| 8 | A second filesystem with the same key file | `id` (§2) |

**The bounds.** They are derived, and treat HMAC-SHA-256 as a random function and
AES-256 as a random permutation. Take *N* = 2^40 blocks ever sealed. That is about a
thousand times the 2^30 data blocks of the envelope (`docs/DESIGN.md` §15), because
v0.3 keeps every block.

| Event | Bound | At *N* = 2^40 |
|---|---|---|
| Two blocks share a name | *N*² / 2^257 | 2^-177 |
| Two blocks share a `blockKey` | *N*² / 2^257 | 2^-177 |
| *T* guesses of AES-256 keys find the key of any block, since all share one nonce | *N* × *T* / 2^256 | 2^-88 at *T* = 2^128 |
| One forged 1 MiB body passes the tag | about 2^16 / 2^128 | 2^-112, and it must then match the name |

The third row is why the cipher is AES-256 and not AES-128. With a fixed nonce and
many keys, one guess is tested against every block at once.

**One block is one GCM message.** RFC 5116 allows up to 2^36 − 31 bytes. The largest
chunk is below 2^32 (§6).

**Deterministic encryption reveals equality.** R can see that two blocks are equal
only if they have the same name, and then they are one object. §11 says what that
still shows.

### 5. `fsinfo`

`fsinfo` is not a block. Its key is fixed and its content changes, so it has no name
that could give it a key. It is an envelope around a payload. ADR 0067 defines the
payload.

```
offset size field
0      4    magic       ASCII "SFSI"
4      2    format      3
6      1    encryption  1 = none, 2 = AES-256-GCM
7      1    reserved    zero
8      32   id          the configuration object's id
40     32   config      SHA-256 of the whole configuration object

encrypted:
72     12   nonce       from crypto/rand, new for every sealing
84     n    payload     ciphertext
84+n   16   tag

plain:
72     n    payload
72+n   32   digest      SHA-256 of bytes 0 to 72+n-1
```

- **Encrypted.** The payload is sealed with AES-256-GCM under `fsinfoKey`. The
  associated data is bytes 0 to 71, the header. Bytes 72 to the end are what
  `cipher.NewGCMWithRandomNonce` returns from `Seal`.
- **The header is readable without the key**, so that a release can name a format that
  it does not know (ADR 0045), and so that `config` can be compared before any key is
  used. `id` and `config` are public.
- **Every sealing draws a new nonce**, a retry of a failed consistency point included.
  A nonce made from the epoch would repeat there with another payload. A resend of
  the same bytes by the S3 client is not a new sealing.

**The bound on random nonces.** After *q* sealings under one `fsinfoKey`, the chance
that a nonce repeated is at most *q*² / 2^97.

| Sealings | Chance | Reached after |
|---|---|---|
| 2^20 | 2^-57 | 12 days at one point each second |
| 2^32 | 2^-33 | 136 years at one each second, or 2.7 years at 50 each second |
| 2^34 | 2^-29 | 11 years at 50 each second |

NIST SP 800-38D and Go's documentation limit random nonces to 2^32 messages for each
key. strata does not count sealings and does not enforce the limit. A repeat would
show R the XOR of two payloads, and would let W forge an `fsinfo`. Only a filesystem
that commits many times each second for years passes the limit, and the chance is
still small there. ADR 0068 measures the real rate. *Alternatives considered* gives
the construction that removes the limit.

**A reader** checks the parts in this order, and refuses at the first that fails:

1. the length, against the limit that ADR 0067 sets and the least length, which is
   100 bytes encrypted and 104 plain;
2. `magic`, then `format`, then that `reserved` is zero;
3. that `encryption` and `id` are the configuration object's, and that `config` is its
   SHA-256;
4. the tag, or in plain mode the digest.

### 6. The configuration object

**Its key is `strata-config`.** No object of format 2 has that key. A person who
lists the bucket can see what it is.

**Its content** is six lines of ASCII. Each ends with one line feed. For an encrypted
filesystem:

```text
strata filesystem configuration
format 3
encryption aes-256-gcm
max-chunk 1048576
id a0a1a2a3a4a5a6a7a8a9aaabacadaeafb0b1b2b3b4b5b6b7b8b9babbbcbdbebf
check <64 lowercase hex characters>
```

| Line | Value |
|---|---|
| `format` | The bucket format, the same number as in `fsinfo`. There is no separate version of this object |
| `encryption` | `aes-256-gcm`, which names all of §2 to §5, or `none` |
| `max-chunk` | The largest plaintext of a `data` block, in bytes. v0.3's fixed chunker cuts at it. A multiple of 1,024 from 4,096 to 4,294,966,272, which are the values that `--chunk-size` takes today |
| `id` | The 32 bytes of §2 as 64 lowercase hex characters. A plain filesystem has one too, so that `fsinfo` is bound to its configuration object in both modes |
| `check` | Encrypted: `HMAC-SHA-256(checkKey, C)`. Plain: `SHA-256(C)`. `C` is every byte before the `check` line, the line feed of the `id` line included |

With `max-chunk 1048576` the object has 221 bytes encrypted and 214 bytes plain.

**Reading it:**

1. Read with `store.WithMaxBytes(ctx, 1024)`. A longer object is refused unread.
2. The object must begin with the first line and then `format `, a decimal number of 1
   to 10 digits with no leading zero, and a line feed. If not, it is damaged.
3. If the number is not 3, refuse and name it. Look at nothing after it. Every later
   format keeps these two lines, so that each release can name a newer format.
4. Parse the other lines. Then encode the parsed values again and compare. If the
   bytes differ, the object is damaged. So one configuration has one encoding, and no
   spacing, order or repeated line is open to interpretation.
5. Compare `check`, with `hmac.Equal`.

**Writing it.** `strata create` writes it with `PutIfMatch` and an empty ETag, so only
if it does not exist. It is the first object of the bucket. No code writes it a second
time, and no code of v0.3 deletes it (ADR 0061 §3).

**What belongs in it, and what does not.** It holds what every reader needs before it
reads a first block, and what never changes. `max-chunk` qualifies, because it bounds
every read of a `data` block. These stay elsewhere:

- W and K, which ADR 0061 §7 puts in `fsinfo`;
- the owner of the root directory, which is in its inode;
- a later chunker's other parameters, which are policy (ADR 0001). A chunker may
  change on an existing filesystem if no chunk exceeds `max-chunk`.

**It must not be lost.** Without `id`, the key file opens nothing. The `fsinfo` header
repeats `id` in the clear for that reason, so that a later tool could rebuild the
object from `fsinfo` and the key file. v0.3 has no such tool. The README tells the
operator to keep a copy of `strata-config` beside the copy of the key file. The copy
holds nothing secret.

**Object metadata is not used.** Anyone who can read or `HEAD` an object sees its
metadata, and strata depends on no store feature for it. So this design uses neither
metadata nor ECS's metadata index.

### 7. Downgrade and substitution

**The operator decides the mode, and the bucket never does.** With `--key-file`, strata
opens only an encrypted filesystem whose check matches that key. Without it, strata
opens only a plain one. So no change to the bucket makes a run with `--key-file`
write plaintext.

| What W does | What stops it |
|---|---|
| Replaces `strata-config` with one that says `none` | With the key: refused, since a key was given for an unencrypted filesystem. Without it: the `fsinfo` header says encrypted, and its `config` digest does not match |
| Replaces the whole bucket with a plain filesystem | With the key: refused, as above. Without the key, it mounts. An operator of an encrypted filesystem therefore always gives the key |
| Changes `max-chunk`, `id` or another line | The check fails |
| Puts in the `strata-config` of another filesystem made with the same key file | The check passes. `fsinfo` is then refused: its `id` and `config` differ, and its key is another |
| Puts in an `fsinfo` of another filesystem | The same |
| Moves a body to another name, or from one kind to another | The key and the associated data differ, so the tag fails |
| Puts back an earlier `fsinfo` of this filesystem | **Nothing.** That is rollback (§11) |

`fsinfo` binds the configuration object in three ways: its key is derived from `id`,
its header holds the object's digest, and the header is its associated data.

### 8. The key file

**The format** is exactly 32 bytes, with no header, no encoding and no line feed.

**`--key-file PATH` gives the path.** No flag and no environment variable takes a key.
The mount, `strata create` and the commands of ADR 0070 read it before they open the
bucket. A run that needs no key, such as `--check`, has no use for it and does not
read it.

**Reading it:**

1. Open the path for reading, without blocking on a FIFO (`O_NONBLOCK`). A symbolic
   link is followed.
2. Judge the open file, not the path, so that nothing can change between the check and
   the read.
3. Refuse it unless it is a regular file.
4. Refuse it unless its owner is the effective uid of strata, or root.
5. Refuse it if any permission bit of group or others is set (`mode & 0o077`).
6. Read at most 33 bytes. Refuse it unless there are exactly 32.

| Case | The error says |
|---|---|
| The file does not exist, or strata may not read it | the path and the system's error |
| It is not a regular file | that a key file must be a regular file |
| Its owner is another user | the owner's uid, and who may own it |
| Its mode is too open | the mode, and the command `chmod 600 PATH` |
| It has another length | its length if it is below 32, or "more than 32", and that a key is exactly 32 bytes |

- **Symbolic links are followed**, because some systems deliver secrets through them.
  The checks apply to the file that is read, so a link gains nothing.
- **Write permission of the group counts too.** Someone who can replace the file before
  `strata create` chooses the key.
- **Not checked:** access control lists, and the directories above the file. The README
  says so.

**`strata create` judges the key's content too**, because a bad key is found only then
at no cost. It refuses a file whose 32 bytes are all equal, and one whose 32 bytes are
all printable ASCII (0x20 to 0x7e). The first is a failed write. The second is a
passphrase or text in hex, which D7 rules out. A random key looks like that with a
chance of about 2^-46. A mount does not make this check.

**Who makes the key file.** Two ways, and both are explicit:

- The operator makes it, for example with `head -c 32 /dev/urandom`.
- `strata create --key-file F --generate-key` makes it:
  1. It creates `F` with mode 0600, and refuses if `F` exists.
  2. It writes 32 bytes from `crypto/rand`, and syncs the file and its directory.
  3. Only then does it write `strata-config`. So no filesystem exists whose key is not
     on disk.
  4. It prints the path, and says that the data cannot be read without the file.

Without `--generate-key`, a missing `F` is refused, and the error names the flag. An
operator whose secret store failed to mount would otherwise get a new key on a disk
that is about to disappear. With the flag, strata makes a good key where a person
might type a weak one. A mount never makes a key.

**Losing the key file loses the data.** No part of the bucket helps, and no one can
help. `strata create --help`, the output of `strata create` and the README say so.

**Key material stays inside.** This covers `K`, `PRK` and every key of §2 and §3:

- It is never in a log, an error, a flag's value, the environment or the bucket.
- The types that hold it implement `fmt.Formatter` and `slog.LogValuer`, and print a
  fixed text. They are held only by pointer, because `fmt` cannot call a method on an
  unexported field.
- An error about a key names its path and the reason, and no byte of it.
- strata clears its copy of `K` once the keys are derived. Go promises nothing about
  other copies, so this is an effort and not a claim.

Names, `id` and `check` are public, so a log may show them.

### 9. When strata refuses

**A mount**, writable or read-only, works in this order, and stops at the first
refusal:

1. Judge the flags, and read the key file.
2. Read `strata-config`.
3. If `strata-config` is missing, look for `root`. If `root` exists, refuse the bucket
   as format 2 (ADR 0061 §5). If not, list the bucket to say what it holds, and refuse.
4. Judge the configuration object and the key (§6, §10).
5. Look for `root`. If it exists, refuse the bucket as format 2 (ADR 0061 §5).
6. Read and open `fsinfo` (§5). If it is missing, list the bucket to say which case it
   is, and refuse: `strata-config` alone, a block, or only foreign objects beside it.
   The first block that the listing shows settles it.

So a mount that is refused at step 4 has read `strata-config` and nothing else.

Every refusal below writes nothing. A row that does not name `root` is about a bucket
without it, unless the row says "whatever else the bucket holds".

**The words of the table:**

- A `strata-config` is *damaged* if step 1, 2 or 4 of §6 refuses it, or if it is plain
  and step 5 does. It has *another format* if step 3 refuses it.
- It is *altered* if it is encrypted, and only step 5 fails under the key that the
  filesystem was created with. That key is "the right key".
- It is *sound* if it is none of these. For a plain one, both columns with a key mean
  any key.
- A *plain* or an *encrypted filesystem* has a sound `strata-config`, and an `fsinfo`
  that passes §5.
- A *block* is any object under `b/` or `m/`. A *foreign object* is neither a block,
  `fsinfo`, `strata-config` nor `root`.

A `strata-config` is missing, damaged, of another format, altered or sound, and never
two of these. Each of these cases is then divided by what else the bucket holds. So
every bucket fits exactly one row.

| The bucket holds | No key | The right key | Another key |
|---|---|---|---|
| nothing | refused: no filesystem, run `strata create` | the same | the same |
| `root` and no `strata-config`, whatever else the bucket holds | refused: format 2 | the same | the same |
| `root` and a sound, plain `strata-config`, whatever else the bucket holds | refused: format 2 | refused: a key was given and the filesystem is not encrypted | the same |
| `root` and a sound, encrypted `strata-config`, whatever else the bucket holds | refused: encrypted, give `--key-file` | refused: format 2 | refused: the key is not this filesystem's, or `strata-config` was altered |
| a plain filesystem | **mounts** | refused: a key was given and the filesystem is not encrypted | the same |
| an encrypted filesystem | refused: encrypted, give `--key-file` | **mounts** | refused: the key is not this filesystem's, or `strata-config` was altered |
| `fsinfo` or a block, and no `strata-config` | refused: `strata-config` is missing from a bucket that holds data, restore it from a copy | the same | the same |
| only foreign objects | refused: not a strata filesystem | the same | the same |
| a damaged `strata-config`, one that is too long included, whatever else the bucket holds | refused: `strata-config` is damaged | the same | the same |
| a `strata-config` of another format, whatever else the bucket holds | refused, naming the format | the same | the same |
| an altered `strata-config`, whatever else the bucket holds | refused: encrypted, give `--key-file` | refused: the key is not this filesystem's, or `strata-config` was altered | the same |
| a sound, plain `strata-config`, and an `fsinfo` that passes steps 1 and 2 of §5 and says that it is encrypted | refused: `fsinfo` belongs to another configuration object | refused: a key was given and the filesystem is not encrypted | the same |
| a sound, plain `strata-config` alone | refused: creation did not finish, run `strata create` again | refused: a key was given and the filesystem is not encrypted | the same |
| a sound, encrypted `strata-config` alone | refused: encrypted, give `--key-file` | refused: creation did not finish, run `strata create` again | refused: not this filesystem's key |
| a sound `strata-config` and a block, and no `fsinfo` | plain: refused, `fsinfo` is missing, so creation did not finish or `fsinfo` was lost. Encrypted: refused, give `--key-file` | plain: refused, a key was given and the filesystem is not encrypted. Encrypted: refused, `fsinfo` is missing, as for plain without a key | refused by the key gate (§10) |
| a sound `strata-config` and foreign objects, and neither a block nor `fsinfo` | plain: refused, `fsinfo` is missing, and the bucket holds an object that is not strata's, which is named. Encrypted: refused, give `--key-file` | plain: refused, a key was given and the filesystem is not encrypted. Encrypted: refused, as for plain without a key | refused by the key gate (§10) |
| a sound `strata-config`, and any other `fsinfo` that fails §5 | plain: refused, `fsinfo` is damaged, or belongs to another configuration object, or has another format, which is named. Encrypted: refused, give `--key-file` | plain: refused, a key was given and the filesystem is not encrypted. Encrypted: refused, as for plain without a key | refused by the key gate (§10) |

**A wrong key and an altered object look the same**, because the check is one value.
The error gives both reasons.

**`strata create`:**

| The bucket holds | `--key-file F` | `--no-encryption` |
|---|---|---|
| nothing | creates an encrypted filesystem | creates a plain filesystem |
| `strata-config` alone, and it agrees with the option and the key | finishes the creation | finishes the creation |
| `strata-config` alone, and it does not agree, or it is damaged | refused | refused |
| anything else | refused | refused |

Neither option, or both, is an error of the command line (status 2), before the bucket
is opened.

**An interrupted creation does not lock the bucket.** There are two ways on:

- Run `strata create` again with the same option and the same key file. It reads the
  `id` and the `max-chunk` that are there. A `--chunk-size` that is given and differs
  is refused.
- Delete `strata-config` with a tool of the store, and start again. The refusal says
  this, and says that the listing showed no other object. strata does not delete it
  (ADR 0061 §3).

ADR 0067 owns the sequence, and a bucket that holds `strata-config` and blocks but no
`fsinfo`. This ADR asks two things of it: `strata-config` is written first, and
`fsinfo` is written last.

### 10. The state and policy rules

**The key gate is a policy.** The operator who starts a run is a caller at that layer
(ADR 0018 §2), and the decision turns on what the operator holds. So it is a pure
function in `internal/policy`, beside `EffectiveCaller`:

```go
// Protection is what a configuration object says of its filesystem. The zero
// value is none of them, and OpenFilesystem refuses it.
type Protection uint8

const (
	ProtectionNone  Protection = iota + 1 // not encrypted
	ProtectionKeyed                       // encrypted under a key file
)

var (
	ErrKeyMissing  = errors.New("the filesystem is encrypted, and no key was given")
	ErrKeyNotUsed  = errors.New("a key was given, and the filesystem is not encrypted")
	ErrKeyMismatch = errors.New("the key is not this filesystem's key, or its configuration object was altered")
)

// OpenFilesystem decides whether an operator may open a filesystem: given says
// that a key file was given, and verified that the configuration object's check
// matches under it.
func OpenFilesystem(p Protection, given, verified bool) error
```

| `p` | `given` | `verified` | Result |
|---|---|---|---|
| `ProtectionNone` | false | any | nil |
| `ProtectionNone` | true | any | `ErrKeyNotUsed` |
| `ProtectionKeyed` | false | any | `ErrKeyMissing` |
| `ProtectionKeyed` | true | false | `ErrKeyMismatch` |
| `ProtectionKeyed` | true | true | nil |
| any other | any | any | `vfs.ErrServerFault` |

`Unlock` (§13) is the only way to get a sealer, and it asks this policy first. So no
code path reads or writes a block without it.

**What the policy rule does not reach:**

- **The checks of the key file** (§8). They judge whether an input is fit to use, as
  the flag checks do, and give every operator the same answer.
- **The checks of §5 and §6.** They judge what the bucket holds, as ADR 0039's check
  does.

**No state is added.** The mode is fixed when the filesystem is created, so it is a
value with no transition. A sealer does not change after it is made. Whether the
resumable creation is a machine is ADR 0067's question. Nothing is exempted, and
`exemptions.md` gains no row.

### 11. What stays out of reach

**What R still sees:**

- **Sizes.** A body is its plaintext and 16 bytes. The last chunk of a file therefore
  shows the file's length modulo `max-chunk`. The length of an `m/` object shows how
  many entries it holds, or the total length of a run of names. Nothing is padded.
- **Counts and kinds.** The number of objects, and which are data and which are
  metadata.
- **Times.** When each object was written, and so which objects one consistency point
  wrote. A known set of files can be recognised by its pattern of sizes.
- **Access patterns**, if R can see requests.
- **A block that is written again.** The same object key is uploaded a second time, so
  the same plaintext was stored again.

**R together with a user of the mount can test a guess.** A user who writes a file
through the mount, and who can also list the bucket, sees whether a new object
appears. If none does, some file already holds that content. The same test guesses
the unknown part of a file whose other bytes are known. Deduplication inside one
filesystem causes this, and encryption does not remove it. A user of the mount alone
may learn a little from the time that a write takes. An operator who cannot accept
this gives each group of users its own filesystem.

**What W can still do:**

- **Roll back.** W can put back an earlier `fsinfo` of this filesystem, and its blocks
  still exist, because v0.3 deletes none. On a store with conditional writes, a running
  writable mount notices at its next swap. The ETag differs, so the store refuses the
  swap. One read then shows neither the mount's attempt nor the state that it descends
  from, and the mount diverges (ADR 0022 §3). A new mount does not notice.
- **Delete or withhold** any object. strata reports an error and not wrong data.
- **Replace the whole bucket** with another filesystem made with the same key file.

**A versioned bucket** keeps every earlier `fsinfo`. Each was sealed with its own
nonce, so R learns only their sizes and times. W finds a rollback easier. Nothing here
depends on whether the bucket has versions.

**A host that is compromised** gives up the key, the plaintext and the mount. The key
and the plaintext are also in memory, so a swap device or a core dump can hold them.
Go says that its GHASH is not constant-time on a processor without AES instructions.
The README tells the operator to encrypt swap and to turn off core dumps.

**The flash cache (ADR 0072)** is on a local disk, where the key file is too. This ADR
requires:

1. In an encrypted filesystem, the cache holds **sealed bodies** and no plaintext. A
   hit is opened and checked as a fetch is (§3). So the cache needs no protection of
   its own, and a damaged entry is found.
2. If ADR 0072 decides to hold plaintext instead, it says so as a revision of this
   rule. It then uses a directory of mode 0700 and files of mode 0600, checks each hit
   against its name, and the README says that plaintext is on the disk.
3. The cache never holds key material.
4. Entries of two filesystems are kept apart by `id`.

**In encrypted mode, a name is not a capability.** `docs/DESIGN.md` §3 says that
someone who is given a hash may fetch that block and the subtree below it. Without the
key, they now get ciphertext.

### 12. Sizes and compression

**Every size in the design is a plaintext size.** A 64 KiB metadata block holds at most
65,536 bytes of plaintext, so ADR 0001's fanout of 1638 does not change. A span counts
file bytes, as before.

| | Plaintext, at most | Stored, plain | Stored, encrypted |
|---|---|---|---|
| A `data` block | `max-chunk`, 1 MiB by default | 1,048,576 | 1,048,592 |
| A metadata block | 65,536 | 65,536 | 65,552 |
| `fsinfo`, payload of *n* bytes | ADR 0067 | *n* + 104 | *n* + 100 |

The stored size at most is the read limit that a fetch passes to `store.WithMaxBytes`.

**At the envelope**, 2^30 data blocks gain 16 GiB on 1 PiB, which is 0.0015%. The
inode file of 25.6 GB gains about 6 MB. No figure of `docs/DESIGN.md` §15 changes at
the precision it has.

**Processor time.** Plain mode hashes each block with SHA-256. Encrypted mode hashes
the same bytes and also runs AES-GCM over them. A block that is named first and sealed
later is hashed twice (§13). Nothing of this was measured.

**Nothing is compressed in format 3**, in either mode:

- A body must be a function of its plaintext. Go's `compress/flate` promises that its
  output can be decompressed. It does not promise the same output in every release.
- The length of compressed text shows something of the text.
- A block that is not compressed cannot expand without bound (ADR 0051 §3).

If a later format compresses, it must name and encrypt the same bytes: those after
compression. To name the bytes before it and encrypt those after it would break §4's
invariant as soon as a compressor changed.

### 13. The interface that the block layer gets

ADR 0063 places this in a package and may add to it. It may not weaken an invariant.

```go
// Kind is what a block holds. The zero Kind is not valid.
type Kind uint8

const (
	KindData Kind = iota + 1
	KindIndirect
	KindInodeFile
	KindDirent
)

func (k Kind) String() string // "data", "indirect", "inode-file", "dirent"
func (k Kind) Prefix() string // "b/" for KindData, "m/" for the others

// Name identifies a block. A reference holds it.
type Name [32]byte

// Key is the content of a key file. It prints as a fixed text.
type Key struct{ /* unexported */ }

func NewKey(b []byte) (*Key, error) // exactly 32 bytes

// Config is what a configuration object says. It holds no secret.
type Config struct {
	Encrypted bool
	MaxChunk  uint32
	ID        [32]byte
}

// NewConfig draws an id and returns the bytes of a new configuration object.
// A nil key makes a plain filesystem.
func NewConfig(maxChunk uint32, key *Key) ([]byte, error)

// ReadConfig decodes a configuration object without a key. It does not verify
// the check of an encrypted one.
func ReadConfig(object []byte) (Config, error)

// Unlock decodes a configuration object, verifies its check, asks
// policy.OpenFilesystem, and returns the sealer of that filesystem.
func Unlock(object []byte, key *Key) (Sealer, error)

// Sealer turns plaintext into stored bytes and back, for one filesystem. It is
// immutable and safe for concurrent use. There are two: plain and encrypted.
type Sealer interface {
	Config() Config

	// Name returns the name that Seal would give plaintext.
	Name(k Kind, plaintext []byte) (Name, error)

	// Seal returns a block's name and its stored body.
	Seal(k Kind, plaintext []byte) (Name, []byte, error)

	// Open returns the plaintext of body, which was fetched as name.
	Open(k Kind, name Name, body []byte) ([]byte, error)

	// MaxBody is the largest stored body of kind k.
	MaxBody(k Kind) int64

	// SealFsinfo and OpenFsinfo convert between a payload and the fsinfo object.
	SealFsinfo(payload []byte) ([]byte, error)
	OpenFsinfo(object []byte) ([]byte, error)
}

// ErrCorrupt is wrapped by the error of Open and OpenFsinfo for bytes that this
// filesystem did not seal, or did not seal under that kind and name.
var ErrCorrupt error

// ErrConfigDamaged is wrapped by the error for a configuration object that does
// not decode, or whose plain check does not match.
var ErrConfigDamaged error

// UnknownFormatError is the error for a configuration object or an fsinfo of
// another format.
type UnknownFormatError struct{ Format uint64 }
```

**The invariants:**

1. `Seal` is a pure function of the filesystem, the kind and the plaintext. Two calls
   with equal inputs give equal names and equal bodies, in every process and release
   of format 3.
2. No function accepts a name together with a plaintext to seal.
3. `Seal` reads `plaintext` once, to copy it. It names and encrypts the copy (§4, case
   5). The result shares no memory with `plaintext`.
4. `Open` returns plaintext only after every check of §3 has passed. On an error it
   returns nil. It does not change `body`.
5. `Name` gives the name that `Seal` gives. A consistency point uses it to decide
   what to upload. When it then calls `Seal`, it compares the two names, and a
   difference is an internal error that uploads nothing.
6. `Seal` refuses an invalid kind, a plaintext above the limit of §12, and a name of
   32 zero bytes. An empty plaintext is valid here.
7. `SealFsinfo` draws a new nonce at each call. `Seal` draws nothing.
8. No error, name or method shows key material.

When `Open` fails with an error that wraps `ErrCorrupt`, the block layer fires
`VerifyFailed` for that block (ADR 0040 §2). An error of `OpenFsinfo` fires nothing
there, because `fsinfo` is not a block.

### 14. How the design is verified

**The primitives** are tested against published vectors: HMAC-SHA-256 against RFC
4231, HKDF-SHA-256 against RFC 5869 Appendix A, and AES-256-GCM against NIST's GCM
test vectors.

**The combined construction** is tested against golden vectors, which the session
computes with a script that shares no code with strata. A test compares exact bytes,
so it also shows that a later release writes the same format.

**The inputs of the golden vectors.** `seq(a, n)` is the *n* bytes `a`, `a+1`, and so
on. `pat(n)` is *n* bytes, where byte *i* is *i* mod 251.

| Input | Value |
|---|---|
| `K` | `seq(0x00, 32)` |
| `id` | `seq(0xa0, 32)` |
| `id2` | `seq(0x40, 32)` |
| `max-chunk` | 1048576 |
| `P0`, `P1`, `P2`, `P3` | empty; the 6 bytes `strata`; `pat(65536)`; `pat(1048576)` |
| `F` | `pat(300)` |
| nonce of `fsinfo` | `seq(0xc0, 12)` |

| Vector | What is computed |
|---|---|
| G1 | `PRK` and the seven keys of §2, for `K` and `id` |
| G2 | The encrypted configuration object, all 221 bytes, its `check` and its SHA-256 |
| G3 | The plain configuration object, all 214 bytes, its `check` and its SHA-256 |
| G4 | For `P0` and `P1` as each of the four kinds: the name, `A`, `blockKey` and the body |
| G5 | For `P2` as `indirect` and `P3` as `data`: the name, `blockKey`, the tag, and the SHA-256 of the body |
| G6 | The plain names of `P0` to `P3` |
| G7 | The encrypted `fsinfo` object for `F`, the nonce above and G2's object |
| G8 | The plain `fsinfo` object for `F` and G3's object |
| G9 | `PRK` and the name of `P1` as `data`, for `K` and `id2` |

`SealFsinfo` draws its own nonce, so G7 is tested with `OpenFsinfo`.

**The properties that tests show:**

1. **Round trip.** Each kind, in both modes, at lengths 0, 1, 15, 16, 17 and the limit.
   One byte above the limit is refused.
2. **The same bytes again.** Two sealers made from one configuration object and key
   give equal names and bodies. A second upload changes no byte.
3. **Tampering.** A change of any one bit of a body, of `fsinfo` or of `strata-config`
   is refused. So is a body that is cut or made longer.
4. **Swaps.** A body under another name is refused. So is a body opened as another
   kind.
5. **Kinds.** One plaintext sealed as four kinds gives four names and four keys in
   encrypted mode.
6. **Filesystems.** One key and two ids share no name and no body.
7. **The key comes first.** A wrong key, a missing key, and a key for a plain filesystem
   are refused at `Unlock`. The recorded calls show one read, of `strata-config`, and no
   other request. That holds for a bucket with `root` in it too.
8. **Every cell of §9's tables**, over a store that records its calls: the result, the
   error's identity, and no `Put`, `PutIfMatch` or `Delete` in a refusal.
9. **Downgrade.** Every row of §7's table but the two that nothing stops.
10. **No plaintext.** A filesystem is written with marked file contents, names and link
    targets. No object key, body or request header holds a marked string, its SHA-256,
    or its hex.
11. **Key material.** `%v`, `%+v`, `%#v`, `%s`, `%x`, JSON and `slog` of every type that
    holds a key, alone and inside a struct, show no byte of it. No error does either.
12. **`fsinfo` nonces.** Many sealings of one payload give different nonces.
13. **A changed buffer.** A buffer that is changed after `Seal` returns does not change
    the body.
14. **The key file.** Each row of §8's table, a symbolic link, a FIFO that must not
    block, and each refusal of `strata create`.
15. **`policy.OpenFilesystem`** over every input.

**What only review can show:** that no code derives a key by another route; that no
code seals under a name it was given; that `Seal` names and encrypts its own copy; and
that every path to a block goes through `Unlock`.

### 15. Documents

- **`docs/DESIGN.md`** §3 holds the normative names, bodies, envelope and configuration
  object. §13 says what encryption does and does not hide. §16 gains this ADR's row.
  §15 does not change (§12).
- **The README** is written at the release: `strata create`, the key file, its backup
  and that of `strata-config`, and the limits of §11.
- **`CHANGES`** gains no line now, since no user can see any of this before the
  cutover (ADR 0061 §12).
- **`docs/tla/`** does not change. None of the four protocols of ADR 0013 §1 changes
  here. That section gives the verification of chunks to Go tests, as §14 does here.
  Creation is in `CommitProtocol` today, and is ADR 0067's in format 3.

## Assumptions

Each is my judgement. The owner's decisions are in *Context*. The session puts those
marked **owner** to the owner.

1. **Each kind has its own name key, and the kind is in the key of a body** (§3).
   **Owner:** this changes D5, which names one name key, and puts the kind in the
   associated data. §4's case 2 says why that alone is not safe. The cost is that one
   plaintext stored as two kinds is stored twice, which plain mode does too when the
   prefixes differ.
2. **`id` is the HKDF salt, and is 32 random bytes** (§2). **Owner:** the price is that
   `strata-config` becomes as necessary as the key file. The `fsinfo` header holds `id`
   again to soften that.
3. **The label texts, and `A` as both info and associated data** (§2, §3).
4. **The configuration object's key, its text format and its limit of 1,024 bytes**
   (§6). Text lets an administrator read it. Encoding it again removes what is usually
   unsafe about parsing text.
5. **The check covers the whole object, and not only the key** (§6).
6. **`max-chunk` is in the configuration object** (§6), with the range that
   `--chunk-size` has today. ADR 0064 may lower the upper end before the release.
7. **`fsinfo` carries a digest in plain mode** (§5). Nothing asked for it. Without it,
   damage to the one object that has no name would go unseen.
8. **A 96-bit random nonce for `fsinfo`, with no count of its uses** (§5). **Owner:**
   D5 asks for a random nonce. The bound of 2^32 can be passed by a filesystem that
   commits tens of times each second for years.
9. **`--generate-key` is a flag of its own** (§8). **Owner.** D8 does not say who makes
   the key file.
10. **A key file owned by root is accepted**, beside one owned by strata's own user
    (§8). Root can read every file anyway.
11. **`strata create` refuses a key of printable text** (§8).
12. **strata does not delete an unfinished `strata-config`** (§9). **Owner:** the
    operator deletes it with another tool. ADR 0061 §3 allows no `Delete` on a key of
    format 3.
13. **A plain filesystem mounts with no flag** (§7). **Owner:** D8 makes the choice
    explicit at creation only. A mount could ask for `--no-encryption` too.
14. **The flash cache holds sealed bodies** (§11). **Owner**, when ADR 0072 is decided:
    it costs one decryption for each hit.
15. **Nothing is padded** (§11). **Owner:** sizes stay visible, as D5 says.
16. **The key gate is a policy, and the key file's checks are not** (§10).
17. ***N* = 2^40** in §4's bounds, and the rates in §5's table. They are derived and not
    measured.
18. **`root` is looked for once the key is accepted, or when `strata-config` is missing**
    (§9). The owner's decision puts the configuration object and the key first. ADR 0061
    §5 refuses a bucket that holds `root` "whatever else it holds", and no such bucket
    mounts. But the refusal names format 2 only if the configuration object and the key
    were not refused first. The look costs one small request at each mount.
19. **Status Proposed**, unlike ADR 0061, because the construction is mine and D14
    asks for a reading before it is settled.
20. **A mount that finds no `fsinfo` lists the bucket** (§9), only to make its refusal
    exact. Beside foreign objects it names one of them, and does not advise
    `strata create`, which refuses such a bucket too. ADR 0067 may refine the listing.

## Alternatives considered

- **A random nonce for each body.** The same plaintext would give different bytes each
  time. A block uploaded again would replace the object with another, and a body in the
  cache could not be compared with the one in the bucket. It also needs 12 more bytes,
  and at 2^32 blocks for one key it reaches NIST's limit, which the envelope nearly
  does.
- **AES-GCM-SIV or AES-SIV.** They are made for this: a repeated nonce shows only that
  two messages are equal. Go's standard library has neither, and a dependency is the
  owner's decision. The construction here has the same shape as SIV: a keyed hash of
  the plaintext selects the encryption.
- **SSE-S3.** The store holds the keys, so a storage administrator and a leaked
  credential read plaintext. It does not answer the threat.
- **SSE-C.** The key goes to the store with each request, and the store encrypts. An
  administrator of the store could see it. AWS disables it by default for new buckets
  since April 2026. Support on ECS is not established.
- **An envelope key**, a random data key that the key file wraps. It allows a new key
  file without a copy of the data. But the configuration object is create-only, and a
  wrapped key that R has saved still opens under the old key file. The owner chose D6.
- **A passphrase.** It needs a slow password hash. Go's standard library has only
  PBKDF2 for that. `check` would let R test guesses offline. The owner chose D7.
- **A bare SHA-256 name with an encrypted body.** R could confirm a guess of any file:
  hash it and look for the key. That is the attack of `docs/DESIGN.md` §13.
- **One name key for all kinds.** §4, case 2. Two kinds in two prefixes would share a
  name, a key and a nonce, with different associated data.
- **The prefix, `b/` or `m/`, in place of the kind.** It is also safe. The kind costs
  no more, and it makes an `indirect` block that is read as a `dirent` block fail in
  the block layer.
- **A key and a nonce both taken from HKDF**, in place of a zero nonce. It adds nothing,
  because the key is already unique to the plaintext.
- **No `id`.** The configuration object could be rebuilt from the key file alone. Two
  filesystems with one key file would share names, and R could compare them.
- **`fsinfo` under a key derived from 32 random bytes**, with a zero nonce, as §3 does
  for a body. It removes the limit of 2^32, and costs 20 bytes and one HKDF-Expand. It
  lost because D5 names a random nonce, and because `NewGCMWithRandomNonce` leaves
  nothing to get wrong. It is the first thing to change if ADR 0068 measures a high
  rate of consistency points.
- **JSON for the configuration object.** Go's decoder accepts repeated fields, unknown
  fields and other cases of a name. A check over it would need a canonical form.
- **A binary configuration object.** An administrator could not read it.
- **`strata create` makes a missing key file without being asked.** §8.
- **Object metadata for the mode.** It is optional in some stores, and is lost by some
  copies (§6).

## Consequences

- A reader of the bucket sees sizes, counts and times, and no content, names or
  attributes.
- Deduplication, the idempotent upload, the cache without invalidation and the 40-byte
  reference work in both modes.
- An operator of an encrypted filesystem must keep two things: the key file and
  `strata-config`.
- Whoever loses the key file loses the data. Whoever leaks it must make a new
  filesystem and copy, and the old bucket stays readable to anyone who saved it.
- Encryption cannot be added to an existing filesystem, or removed.
- strata in encrypted mode does not run under `GODEBUG=fips140=only`, where Go refuses
  `cipher.NewGCM` with a nonce that the caller gives. Go calls that setting a testing
  aid. strata makes no claim of FIPS compliance.
- Without the key, `strata verify` can check little of an encrypted bucket (ADR 0070).
- Hard to change later: every label, the construction, the configuration object and
  the envelope. Each is a new format, and so a copy for every user.

## What this does not decide

- **The sequence of creation and of a mount**, and what `strata create` does with a
  bucket that holds `strata-config` and blocks but no `fsinfo`. ADR 0067.
- **What `strata create` does on a store without conditional writes.** ADR 0067. The
  configuration object is never written over.
- **The payload of `fsinfo`**, its size limit, and whether it has required features. ADR
  0067. The envelope does not depend on the answer.
- **Versioned buckets**, refused or advised against. ADR 0063 and the owner.
- **The package, and the block layer around the sealer.** ADR 0063.
- **`info` and `verify` without the key.** ADR 0070.
- **Detecting a rollback**, for example with the highest epoch seen, kept on the host.
- **A tool that rebuilds `strata-config`** from `fsinfo` and the key file.
- **Padding**, which would be a new format.

## Sources

Fetched on 2026-12-18 through a tool that summarises what it fetches, unless the entry
says otherwise.

- RFC 5869, *HKDF*: <https://www.rfc-editor.org/rfc/rfc5869.txt>. §2.2 and §2.3 for the
  two steps. §3.1: random salt "is non-secret and can be re-used". §3.4: "an
  application needs to make sure that salt values are not chosen or manipulated by an
  attacker". Appendix A for the test vectors. (§2, §14)
- RFC 5116, *An Interface and Algorithms for Authenticated Encryption*:
  <https://www.rfc-editor.org/rfc/rfc5116.txt>. §5.1.1: what a repeated nonce costs, and
  the exception quoted in §4. §5.1 and §5.2: "P_MAX is 2^36 - 31 octets". (§4)
- RFC 4231, *Test Vectors for HMAC-SHA-256*:
  <https://www.rfc-editor.org/rfc/rfc4231.txt>. (§14)
- RFC 8452, *AES-GCM-SIV*: <https://www.rfc-editor.org/rfc/rfc8452.txt>. With a repeated
  nonce, "the only security loss is that identical plaintexts will produce identical
  ciphertexts". (*Alternatives considered*)
- NIST SP 800-38D, *GCM and GMAC*:
  <https://nvlpubs.nist.gov/nistpubs/Legacy/SP/nistspecialpublication800-38d.pdf>.
  **Secondhand.** The PDF could not be decoded. A web search gave its limits: at most
  2^32 uses of one key with random nonces, so that a repeat has a chance of at most
  2^-32. Go's documentation states the same limit. The reader should check §8 and §8.3
  of the original. (§5)
- Go 1.24, package `crypto/hkdf`: <https://pkg.go.dev/crypto/hkdf@go1.24.0>, and Go's
  `api/go1.24.txt`, read in the installed release 1.27.4. `Extract` and `Expand`, and
  that `Extract` is for several expands of one key. (§2)
- Go 1.24, package `crypto/cipher`: <https://pkg.go.dev/crypto/cipher@go1.24.0>, and
  `src/crypto/cipher/gcm.go`, read in the installed release 1.27.4.
  - `NewGCMWithRandomNonce`: a random 96-bit nonce "is prepended to the ciphertext by
    Seal", and "A given key MUST NOT be used to encrypt more than 2^32 messages".
  - `NewGCM` returns an error in FIPS 140-only mode.
  - "In general, the GHASH operation performed by this implementation of GCM is not
    constant-time."
  - `AEAD.Seal`: "The nonce must be NonceSize() bytes long and unique for all time, for
    a given key." §3 repeats a nonce only with equal inputs, which §4 argues is safe.
- Go, *FIPS 140-3 Compliance*: <https://go.dev/doc/security/fips140>. `fips140=only` "is
  not intended to be used in production". (*Consequences*)
- Go 1.24, package `crypto/rand`: <https://pkg.go.dev/crypto/rand@go1.24.0>. `Read`
  "never returns an error, and always fills b entirely". (§5, §8)
- Go 1.24, package `compress/flate`: <https://pkg.go.dev/compress/flate@go1.24.0>. It
  promises nothing about equal output in different releases. (§12)
- Tahoe-LAFS, *The Convergence Secret*:
  <https://tahoe-lafs.readthedocs.io/en/stable/convergence-secret.html>. The two attacks
  on convergent encryption, and that "only someone who knows the convergence secret"
  can make them. (§11, *Alternatives considered*)
- **Secondhand.** D. Harnik, B. Pinkas and A. Shulman-Peleg, *Side Channels in Cloud
  Services: Deduplication in Cloud Storage*, IEEE Security & Privacy 8(6), 2010. Known
  through papers that cite it, such as <https://arxiv.org/pdf/1703.05126.pdf>, as a web
  search summarised them. (§11)
- AWS, *Using server-side encryption with customer-provided keys*:
  <https://docs.aws.amazon.com/AmazonS3/latest/userguide/ServerSideEncryptionCustomerKeys.html>.
  "Starting April 2026, SSE-C is disabled by default for all new general purpose
  buckets", and SSE-C "requires you to provide the encryption key with every request".
  (*Alternatives considered*)
- AWS, *Working with object metadata*:
  <https://docs.aws.amazon.com/AmazonS3/latest/userguide/UsingMetadata.html>. "The
  `HeadObject` action retrieves metadata from an object without returning the object
  itself." (§6)
- From recall and not checked: that GCM does not commit to its key; the forgery bound
  of §4; how two tags over one ciphertext reveal GCM's authentication key; and that
  PBKDF2 is the only password hash in Go's standard library.

In this repository: ADRs 0001, 0018, 0039, 0045, 0051 and 0061; `docs/DESIGN.md`;
`internal/store/store.go`, `internal/store/limit.go`, `internal/policy/policy.go` and
`cmd/strata/main.go`, at `358a371`. Of three ADRs, only the parts that this ADR relies
on were read, at `e5ede59`: ADR 0013 §1, ADR 0022 §1 to §4, and ADR 0040 §1 and §2.
