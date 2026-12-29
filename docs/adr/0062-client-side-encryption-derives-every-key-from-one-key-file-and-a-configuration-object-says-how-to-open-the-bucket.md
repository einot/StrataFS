# 0062. Client-side encryption derives every key from one key file, and a configuration object says how to open the bucket

**Status:** Accepted on 2026-12-21. The owner accepted it that day, after the security
review that D14 asks for, together with eight decisions on the review (*Context*).
**Date:** 2026-12-18
**Revised:** 2026-12-22 — the interface is made unambiguous before `internal/seal` is
written. §3, §5, §6, §10, §13 and §14 are corrected in place, and Assumptions 28 to 33
record what is my judgement. `Open` makes every check of §3 itself, both limits on the
length included, where ADR 0063 §4 said otherwise. §5 and §13 say which error each
refusal gives. §13 gains `Kind.Valid`, `ErrOtherConfig`, `ConfigObjectKey` and
`MaxConfigObject`, and gives `UnknownFormatError` its form and its text. No byte of the
format, no label, no golden vector and no decision of the owner changed.
**Revised:** 2026-12-22, second — eight gaps are closed before the key and the encrypted
sealer are written. §8, §10, §13, §14, *Alternatives considered*, *Consequences* and
*Sources* are corrected in place, and Assumptions 34 to 42 record what is my judgement.
§8 kept key material behind one pointer. A measurement showed that `fmt` prints through
it, so the material is now behind a function. §10 says that the key is judged before the
object, which error each case gives, where a build without this use of GCM refuses, and
who logs a failed `Destroy`. §13 says what a `Key` that `NewKey` did not make does. §14
says how the golden vectors are compared, and where the published vectors and the
`purego` build run. The review of that code found that the test of property 12 for a
panic's traceback could not fail. So property 12 now asks for a walk by `reflect` in its
place, and §8 says what a traceback prints, as measured. No byte of the format, no label,
no golden vector and no decision of the owner changed.
**Revised:** 2026-12-23 — cross-references only, for ADR 0064. It sets the cap that §6
leaves open: the `max-chunk` of a plain object is at most 16,777,216 (its §9). §6 says that
a chunker can change on an existing filesystem. That holds only if ADR 0067 adds a field of
required features (its §3). §12 says that encryption does not change the fanout of 1638.
That stands, but ADR 0064 §1 changes it: 1638 at level 0 and 1310 above. No label, no golden
vector and no decision of the owner changed.
**Revised:** 2026-12-24 — for ADR 0066. §2 gains the label
`strata/3/dir-order`, as it allows a later ADR to add one, and §13 the method `DirHash`. §8 names
`orderKey` among the keys that a sealer keeps. §14 says that G1 does not hold it, and property 12
covers it too. No other label, no golden vector and no decision of the owner changed.
**Revised:** 2026-12-24, second — for ADR 0067. The note of 2026-12-23 says that a chunker
can change on an existing filesystem only if ADR 0067 adds a field of required features. That
holds, with a new level (ADR 0067 §1). Corrected in place: §5, the upper limit of `fsinfo`;
§6, the bullet on a later chunker; §7, the row of a fork; §8, step 3 of `--generate-key`; §9,
two rows of the table of steps 5 and 6, a sentence below the table of `strata create`, and the
errors of the command line; §11, the rollback and the fork; §12, the payload of `fsinfo`; §13,
invariant 11; and one bullet of *What this does not decide*. An `fsinfo` whose epoch is below
the one of a writable mount now leaves that mount in doubt, and does not make it diverge. No
byte of the envelope, no label, no golden vector and no decision of the owner changed.
**Revised:** 2026-12-25 — one bullet of *What this does not decide*. It still named the size
limit of `fsinfo` as open, which §5 has had since the note above. Nothing else changed.
**Revised:** 2026-12-25, second — for ADR 0073, which adds compression. It replaces the part of §12
that said "Nothing is compressed in format 3". Every body now begins with a form byte (§3), and a
compressed block has a key that also depends on its exact text (§2, §4). The configuration object
has a seventh line, `compression` (§6). §1 and §8 to §14 follow. The bytes of the format, and so
many golden vectors, changed. Format 3 is not released. The session computed the new values on
2026-12-24 (§14). No key, name or `A` that existed before changed. D5 describes blocks that are
not compressed, and *Context* says what differs for the others. The other decisions of the owner did
not move.
**Clarified:** 2026-12-25, before part P7 of ADR 0067 — §8 pins the texts about the key file (KF1 to KF12) and
their status. It says how the mode is 0600 under every umask, and when strata removes its own file. §14 says
which tests have properties 9, 10 and 18 to 21. Two checks of §8 are new. strata judges a key file that it has
just made before it writes a byte into it. It refuses every key file on a system that does not say who owns it.
Assumptions 43 to 46 record what is my judgement. No other check of §8, no byte of the format and no decision of
the owner changed.
**Revised:** 2026-12-25, third — for the reservation of ADR 0067 §4. In the table of §12, the largest payload of
`fsinfo` at level 1 is 18,076 bytes in place of 18,052. Nothing else changed.
**Revised:** 2026-12-29 — for the block version of ADR 0073, by the owner's decision of that day. The first byte of a body is its block
version: 0 for a regular block and 1 for an encrypted one. So each encrypted body begins with `01` in place of `00` (§3, §14). The key of
compressed blocks has a new name and a new label (§2). No code had it. §14 says which golden vectors changed and which are computed again for
the compressed blocks. No key that the code has, no name, no nonce and no `A` changed. The note of 2026-12-25 still says *form byte*.
**Revised:** 2026-12-29 — for the owner's decision of that day that compression leaves v0.3 (ADR 0073, *Context*). What this ADR says of versions 2 and 3, of
`textKey` and of how well data shrinks is for the next release. v0.3 creates only filesystems with `compression none`, and compresses nothing (ADR 0073
§19). §4 now names the audit before the release for the question on version 1. The missing golden vectors are computed for the next release (§14). No byte,
no key and no label changed.
**Issue:** #17 and #54; with #15 and #278

## Context

**What forced a decision now.** v0.3 writes a new bucket format, format 3 (ADR
0061). Encryption changes the name of every block and the bytes of every object. A
later change would be another format, and every user would copy again. So the block
layer (ADR 0063) needs these rules before its code is written.

**The owner's decisions**, as the session gave them. D5 was changed twice, by the owner,
and its entry says so. The others are not reopened.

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
  - **Changed here, and accepted by the owner.** D5 has one name key, and puts the kind
    in the associated data only. Here each kind has its own name key, and the kind also
    enters the key of the body. §3 makes the change, §4's case 2 gives the reason, and
    Assumption 1 gives the cost. The session asked: "Do you accept the change to D5, a
    separate name key for each kind of block?" The owner answered on 2026-12-18:
    "Accept the change". The security review then read the reasoning and found no
    break in it.
  - **Changed by the owner on 2026-12-21** (R1 below). `fsinfo` is no longer sealed
    under a random nonce. Each sealing draws 32 random bytes, and a key derived from
    them seals it with a zero nonce (§5). Each sealing still draws new randomness, so
    the reason against a nonce made from the epoch still holds.
  - **For a compressed block, two things differ** (ADR 0073, 2026-12-24). The owner decided that
    an encrypted filesystem may compress. The key of such a block comes from its name and from a
    keyed hash of the exact text that is encrypted, and not from its name alone. And a second upload
    by another build can have other bytes. It opens to the same plaintext, so deduplication and the
    idempotent upload still work. On 2026-12-25 the owner decided the first of the two, with the words
    "Keep it" (ADR 0073, *Context*).
- **D6.** No data key is wrapped. A new key means a new filesystem and a copy.
- **D7.** The key file holds 32 random bytes. It is not a passphrase.
- **D8.** `strata create` needs `--key-file F` or `--no-encryption`.
- **D14.** `security-auditor` reads this ADR before code is written.

**The security review.** `security-auditor`, on the Fable model, read this ADR at
`9faf93b`. It found no break and seven low findings. Its verdict, as the session gave
it: "Code may be written against sections 2 to 4, 6, 7 and 9 as they stand; the fsinfo
envelope of section 5 should wait for the owner's ruling on finding 1, and sections 8
and 13 need the text changes of findings 2 to 5 first." Findings 2 to 5 are fixed in
§8, §10, §13 and §14 without a decision of the owner. The reviewer's further
suggestions are taken into §3, §4, §6 to §11 and §14.

**The owner's decisions of 2026-12-21.** The session put eight recommendations to the
owner, who answered "Accept all eight". They are decided, and this ADR records them:

- **R1.** `fsinfo` is sealed under a key derived for each sealing, from 32 random bytes,
  with a zero nonce. No count of sealings is needed (§5).
- **R2.** `strata create` refuses a `strata-config` that is already in the bucket,
  unless the operator gives `--resume`. The refusal says that a configuration object
  made with this key is there. It also says that the object was copied from another
  filesystem, if no creation was interrupted here (§9).
- **R3.** The `max-chunk` that a plain configuration object can declare has a cap. ADR
  0064 proposes its value (§6).
- **R4.** A running mount, read-only or writable, refuses an `fsinfo` whose epoch is
  below the one it holds. A new mount still does not detect a rollback, as the owner
  ruled before. ADR 0067 builds the check (§11).
- **R5.** The operator keeps `strata-config` as well as the key file. The README says
  so, in text that ADR 0069 writes (§6).
- **R6.** A plain filesystem mounts without any flag. `--no-encryption` is for
  `strata create` only (§7).
- **R7.** The flash cache holds the bucket's bytes, so ciphertext when the filesystem is
  encrypted. ADR 0072 builds the cache (§11).
- **R8.** Nothing is padded. A reader of the bucket sees the size of every object
  (§11).

**What this constrains.** ADRs 0063, 0064, 0066, 0067, 0069, 0070 and 0072, and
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
| **W** also writes, replaces and deletes objects | W cannot make strata accept a block or an `fsinfo` that this filesystem's key did not seal. While the operator gives the key, W cannot make strata write plaintext. W can destroy and withhold objects, roll back a new mount, put in a fork, and probe which blocks are live (§11) |
| **H** controls the host that runs strata | Nothing is claimed |

Plain mode claims nothing against R or W. Its digests find accidental damage only.

**With `compression deflate`**, R also sees how well each block of data shrinks. That can help R to
guess what a file holds (§11, ADR 0073 §12).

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
| `fsinfoKey` | `strata/3/fsinfo` | HKDF-Expand of the key of each sealing of `fsinfo` (§5) |
| `nameKey[data]` | `strata/3/name/data` | HMAC that names `data` blocks (§3) |
| `nameKey[indirect]` | `strata/3/name/indirect` | the same, for `indirect` blocks |
| `nameKey[inode-file]` | `strata/3/name/inode-file` | the same, for `inode-file` blocks |
| `nameKey[dirent]` | `strata/3/name/dirent` | the same, for `dirent` blocks |
| `bodyKey` | `strata/3/body` | HKDF-Expand of each block's own key (§3, ADR 0073 §4) |
| `orderKey` | `strata/3/dir-order` | HMAC over a name, for its place in a directory (ADR 0066 §1) |
| `textKey` | `strata/3/text` | HMAC over the exact text of a compressed block (ADR 0073 §4) |

- **The `3` is the bucket format.** A later format uses other labels, so it never
  derives a key of format 3.
- **No key has two uses.** `PRK`, `bodyKey` and `fsinfoKey` are inputs of HKDF-Expand
  only.
- **A later ADR that needs a key** adds a label to this table. ADR 0066 did so for
  the order of a directory, and ADR 0073 for compressed blocks. No code derives a key by another route. A plain filesystem has
  no secret, so its `orderKey` is public: ADR 0066 §1 makes it from `id`.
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
before `strata create` runs there. `strata create` then refuses, and says that the
object may have been copied from another filesystem (§9). An operator who gives
`--resume` all the same makes a second filesystem with the first one's `id` and names.
§4's invariant still holds (its case 7), but R can compare the two.

### 3. Names and bodies of blocks

**The kinds** are the four of `docs/DESIGN.md` §3 that are blocks: `data`,
`indirect`, `inode-file` and `dirent`. These words are the bytes that the labels use.

| | Plain | Encrypted |
|---|---|---|
| Name | `SHA-256(P)` | `HMAC-SHA-256(nameKey[kind], P)` |
| Body | the byte 0, then `P` | the byte 1, then `AES-256-GCM(blockKey, nonce, P, A)`: the ciphertext, then the 16-byte tag |
| Body length | `len(P) + 1` | `len(P) + 17` |
| Object key | `b/` or `m/`, then the name as 64 lowercase hex characters | the same |

`P` is the block's plaintext, exactly as ADRs 0064 to 0066 encode it.

**The first byte is the block version.** The table shows version 0, a regular block, and version 1, an encrypted one. Versions 2 and 3
hold `P` compressed, in the same two modes. ADR 0073 §3 gives their layouts, and §4 there the key of version 3. A block has the same
name in each version that its filesystem can hold. The configuration object says which versions those are, and never the byte. Version 1
has this key:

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

1. Refuse the name of 32 zero bytes, which is a hole. Refuse a body that is longer than
   the limit of §12, and one that is shorter than 1 byte, in both modes. Refuse a block version
   that this filesystem cannot hold. So an encrypted filesystem refuses a regular block before it
   reads any of it. A version that strata does not know is damage only if the rest
   of the body is sound (ADR 0073 §5). Refuse a body that is shorter than the least length of
   its version. For version 1 that is 17 bytes.
2. Open the rest of the body with `blockKey`, the zero nonce and `A`. A bad tag is damage. If the
   block is compressed, then expand it, within the bounds of ADR 0073 §5.
3. Compute the name of the plaintext and compare it with the name asked for. A
   difference is damage.
4. Only then give the plaintext to the caller.

In plain mode the fetch does the same, without a key and a tag. There, a body of one zero byte is a
valid empty block, and a body of 0 bytes is damage. ADR 0073 §5 has all of the steps for every version.

**The sealer's `Open` makes all of these checks itself** (§13), and makes the checks of
step 1 before it hashes or decrypts anything. Only the test of a block version that strata does not
know does both within step 1. A fetch also gives the limit of step 1 to
`store.WithMaxBytes`, so that a longer body is not read whole. That is an earlier bound,
and does not replace the check in `Open`.

**Why both checks.** The tag alone shows that someone with the key made the body.
GCM does not promise that one ciphertext opens under only one key. The HMAC ties the
plaintext to the one name that the parent holds, and gives both modes the same rule:
a fetched block hashes to its name.

**A name of 32 zero bytes** stands for a hole (ADR 0001). Sealing refuses to produce
one. The chance is 2^-256.

**The kind is part of the name** in encrypted mode, where in plain mode it is not. D5
asked for the kind in the associated data only. That is not safe with a zero nonce
(§4, case 2). So this ADR gives each kind its own name key. That changes D5, and the
owner accepted the change on 2026-12-18 (*Context*, D5).

### 4. Why a zero nonce is safe here

GCM fails badly when one key and nonce encrypt two different messages. RFC 5116
§5.1.1 says that the attacker then learns the XOR of the plaintexts and can forge. It
excepts the case where "the plaintext and AD values in both invocations of the
encrypt operation were identical". That case is the whole argument.

**The invariant.** One `blockKey` only ever encrypts one plaintext with one
associated data.

In version 1 it holds because `blockKey` and `A` are functions of the kind and the name, and the
name is a keyed hash of the plaintext. So a second encryption under the same key has
the same inputs, and gives the same bytes.

In version 3 the text that is encrypted is not the plaintext of the block, but its length and its
compressed bytes. The name does not fix them. So that key also depends on a keyed hash of the exact
text, and ADR 0073 §4 shows that the invariant holds. v0.3 has no version 3. ADR 0073 §4 also asks the audit before v0.3 if the version byte
may stay outside the label of version 1, as it does here. The label is in `A`, so it is in the key and in the
associated data. The associated data may never change without the key (case 2 below).

**What could break it, and what prevents each:**

| | What could break it | What prevents it |
|---|---|---|
| 1 | Two plaintexts of one kind with one name | HMAC-SHA-256's 256-bit output. The bound is below |
| 2 | One plaintext stored as two kinds, such as a file that holds the bytes of an `indirect` block | Each kind has its own name key, and the kind is in `A`. With one name for both, one key would make two tags over different associated data, which reveals GCM's authentication key. The name key of each kind also keeps the three kinds under `m/` apart. With one name key, and the kind only in the body's key, one plaintext stored as `indirect` and as `dirent` would give two bodies under one object key. Each upload would overwrite the other, and the other kind's fetch would fail its tag |
| 3 | A change of format that changes the body or `A` | The format number is in every label (§2) |
| 4 | Compression whose output differs between releases | The key of a compressed block comes from a keyed hash of the exact bytes that are encrypted, and not from the name alone. Two outputs for one plaintext give two keys (ADR 0073 §4) |
| 5 | A buffer that changes between the HMAC and the encryption | Sealing first copies the plaintext into a buffer of its own, and names that copy. For version 1 it encrypts the copy in place. For version 3 it compresses the copy into a second buffer of its own, hashes that one, and encrypts it in place |
| 6 | A caller that gives a wrong name | No function takes a name and a plaintext and seals them (§13) |
| 7 | A copy of the bucket, mounted and written apart from the original | Both have the same keys. Equal names still mean equal plaintexts, so the invariant holds across both |
| 8 | A second filesystem with the same key file | `id` (§2) |
| 9 | A block that is stored as version 1 by one build and as version 3 by another | The keys of the two versions come from infos that begin with different labels, so no key serves both (ADR 0073 §4) |

**The bounds** are those of version 1. ADR 0073 §4 adds those of version 3. They are derived, and treat HMAC-SHA-256 as a random function and
AES-256 as a random permutation. Take *N* = 2^40 blocks ever sealed. That is about a
thousand times the 2^30 data blocks of the envelope (`docs/DESIGN.md` §15), because
v0.3 keeps every block.

| Event | Bound | At *N* = 2^40 |
|---|---|---|
| Two blocks share a name | *N*² / 2^257 | 2^-177 |
| Two blocks share a `blockKey` | *N*² / 2^257 | 2^-177 |
| *T* guesses of AES-256 keys find the key of any block, since all share one nonce | *N* × *T* / 2^256 | 2^-88 at *T* = 2^128 |
| One forged 1 MiB body passes the tag, for each attempt | about 2^16 / 2^128 | 2^-112, and it must then match the name |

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
72     32   r           from crypto/rand, new for every sealing
104    n    payload     ciphertext
104+n  16   tag

plain:
72     n    payload
72+n   32   digest      SHA-256 of bytes 0 to 72+n-1
```

**Encrypted**, by the owner's decision R1:

```
msgKey = HKDF-Expand(fsinfoKey, info = "strata/3/fsinfo/" ‖ r, L = 32)
nonce  = 12 zero bytes
AD     = bytes 0 to 103, the header and r
```

The payload is sealed with AES-256-GCM under `msgKey`, with that nonce and associated
data. The ciphertext and the tag follow `r`.

- **The header is readable without the key**, so that a release can name a format that
  it does not know (ADR 0045), and so that `config` can be compared before any key is
  used. `id`, `config` and `r` are public.
- **Every sealing draws a new `r`**, a retry of a failed consistency point included.
  An `r` made from the epoch would repeat there with another payload. A resend of the
  same bytes by the S3 client is not a new sealing.
- **A zero nonce is safe here** for the reason of §4: each `msgKey` seals one payload.
  Two sealings share a `msgKey` only if they draw the same `r`. After *q* sealings, the
  chance of that is at most *q*² / 2^257. So strata does not count sealings, and no
  rate of consistency points reaches a limit.
- **One guess against many keys.** With one nonce for every `msgKey`, *T* guesses of
  AES-256 keys find any of *q* keys with a chance of at most *q* × *T* / 2^256, as §4's
  third bound says for blocks.

**A reader** checks the parts in this order, and refuses at the first that fails:

1. the length, against the limit that ADR 0067 sets and the least length of the mode of
   the configuration object, which is 120 bytes encrypted and 104 plain;
2. `magic`, then `format`, then that `reserved` is zero;
3. that `encryption` and `id` are the configuration object's, and that `config` is its
   SHA-256;
4. the tag, under the `msgKey` that `r` gives, or in plain mode the digest.

The first part that fails decides the error of `OpenFsinfo` (§13):

| The part | The error matches |
|---|---|
| the length, `magic` or `reserved` | `ErrCorrupt` |
| `format`, 0 included | `*UnknownFormatError`, and not `ErrCorrupt` |
| `encryption`, `id` or `config` | `ErrCorrupt` and `ErrOtherConfig` |
| the tag or the digest | `ErrCorrupt` |

So an object below the least length is damaged, whatever format it names. Nothing is
verified before step 4, so an `fsinfo` that names another format may have been altered
too. The upper limit is 65,536 bytes (ADR 0067 §4).

### 6. The configuration object

**Its key is `strata-config`.** No object of format 2 has that key. A person who
lists the bucket can see what it is.

**Its content** is seven lines of ASCII. Each ends with one line feed. For an encrypted
filesystem:

```text
strata filesystem configuration
format 3
encryption aes-256-gcm
compression none
max-chunk 1048576
id a0a1a2a3a4a5a6a7a8a9aaabacadaeafb0b1b2b3b4b5b6b7b8b9babbbcbdbebf
check <64 lowercase hex characters>
```

| Line | Value |
|---|---|
| `format` | The bucket format, the same number as in `fsinfo`. There is no separate version of this object |
| `encryption` | `aes-256-gcm`, which names all of §2 to §5, or `none` |
| `compression` | `none` or `deflate`. v0.3 writes only `none`, and reads both (ADR 0073 §19). ADR 0073 §6 gives the defaults and the warning of the next release. There is never a third word: a later method comes with a new level (ADR 0073 §7) |
| `max-chunk` | The largest plaintext of a `data` block, in bytes. v0.3's fixed chunker cuts at it. A multiple of 1,024 from 4,096 to 4,294,966,272, which are the values that `--chunk-size` takes today. In a plain object it is also at most a cap, by the owner's decision R3. ADR 0064 proposes the cap's value |
| `id` | The 32 bytes of §2 as 64 lowercase hex characters. A plain filesystem has one too, so that `fsinfo` is bound to its configuration object in both modes |
| `check` | Encrypted: `HMAC-SHA-256(checkKey, C)`. Plain: `SHA-256(C)`. `C` is every byte before the `check` line, the line feed of the `id` line included |

With `max-chunk 1048576` and `compression none`, the object has 238 bytes encrypted and 231 bytes
plain. With `compression deflate` it has 3 more.

**Why a plain object has a cap.** No key protects a plain object, so W can raise its
`max-chunk`. Each fetch of a `data` block takes its read limit from `max-chunk` (§12),
so the cap bounds what W can make one fetch read. In an encrypted object, W cannot
change `max-chunk` without failing the check.

**The same holds for `compression`.** The `check` of a plain object, and the digest in a plain
`fsinfo`, are bare SHA-256. So W can change `none` to `deflate` in a plain filesystem and compute both
again. Then a release that compresses expands bodies that W wrote. So `compression none` guards a plain filesystem
against accidents only. What bounds W there is the reader's limits, and the fuzz test (ADR 0073 §5).
In an encrypted filesystem the key protects the line.

**Reading it:**

1. Read with `store.WithMaxBytes(ctx, 1024)`. A longer object is refused unread. The
   functions of §13 that decode an object check its length again, before they look at
   any byte. So an object of 1,025 bytes is damaged, even if it says `format 4`.
2. The object must begin with the first line and then `format `, a decimal number of 1
   to 10 digits with no leading zero, and a line feed. `0` alone is a number, so
   `format 0` goes on to step 3. If the object does not begin so, it is damaged.
3. If the number is not 3, refuse and name it. Look at nothing after it. Nothing is
   verified yet, so the error also says that the object may have been altered. Every
   later format keeps these two lines, so that each release can name a newer format.
   A number of 10 digits is a number, also above 2^32, so `9999999999` is another
   format and not damage.
4. Parse the other lines, and check that `max-chunk` is in its range, the cap
   included. Then encode the parsed values again and compare. If the bytes differ, or
   `max-chunk` is out of range, the object is damaged. So one configuration has one
   encoding, and no spacing, order or repeated line is open to interpretation. An
   `encryption` value that is not one of the two words is damage too, and so is such a
   `compression` value (ADR 0073 §7).
5. Compare `check`, with `hmac.Equal`. The `check` of a plain object needs no key, so
   every function that decodes a plain object compares it.

**One function judges `max-chunk`**, and it takes the mode. The decoder uses it, and so
does the code that makes an object. So strata never writes an object that a mount would
call damaged, and the cap of a plain object has one place.

**The cap must exist before a release can write format 3.** It is the owner's decision
R3, and ADR 0064 proposes its value. Until then the function applies the range alone. A
test before that does not rely on a plain object whose `max-chunk` is above 1 MiB, the
default.

**Writing it.** `strata create` writes it with `PutIfMatch` and an empty ETag, so only
if it does not exist. It is the first object of the bucket. No code writes it a second
time, and no code of v0.3 deletes it (ADR 0061 §3).

**What belongs in it, and what does not.** It holds what every reader needs before it
reads a first block, and what never changes. `max-chunk` qualifies, because it bounds
every read of a `data` block. `encryption` and `compression` qualify, because they say which block versions the filesystem can hold.
These stay elsewhere:

- W and K, which ADR 0061 §7 puts in `fsinfo`;
- the owner of the root directory, which is in its inode;
- a later chunker's other parameters, which are policy (ADR 0001). A chunker may
  change on an existing filesystem if no chunk exceeds `max-chunk`, with a new level
  (ADR 0067 §2).

**It must not be lost.** Without `id`, the key file opens nothing. The `fsinfo` header
repeats `id` in the clear for that reason, so that a later tool could rebuild the
object from `fsinfo` and the key file. v0.3 has no such tool. So the operator keeps a
copy of `strata-config` as well as the key file, by the owner's decision R5. The
README says so, in text that ADR 0069 writes. The copy holds nothing secret.

**Object metadata is not used.** Anyone who can read or `HEAD` an object sees its
metadata, and strata depends on no store feature for it. So this design uses neither
metadata nor ECS's metadata index.

### 7. Downgrade and substitution

**The operator decides the mode, and the bucket never does.** With `--key-file`, strata
opens only an encrypted filesystem whose check matches that key. Without it, strata
opens only a plain one. So no change to the bucket makes a run with `--key-file`
write plaintext. A plain filesystem mounts without any flag, and `--no-encryption` is
for `strata create` only, by the owner's decision R6.

| What W does | What stops it |
|---|---|
| Replaces `strata-config` with one that says `none` | With the key: refused, since a key was given for an unencrypted filesystem. Without it: the `fsinfo` header says encrypted, and its `config` digest does not match |
| Replaces the whole bucket with a plain filesystem | With the key: refused, as above. Without the key, it mounts. An operator of an encrypted filesystem therefore always gives the key |
| Changes `max-chunk`, `id` or another line | The check fails |
| Puts in the `strata-config` of another filesystem made with the same key file | The check passes. `fsinfo` is then refused: its `id` and `config` differ, and its key is another |
| Puts in an `fsinfo` of another filesystem | The same |
| Puts in both the `strata-config` and the `fsinfo` of another filesystem | **Nothing**, for a mount with that filesystem's key. It mounts that filesystem, and a read of a block that is missing fails (§9). With this filesystem's key, the check fails, unless both were made with one key file |
| Puts the `strata-config` of another filesystem into an empty bucket, before `strata create` | `strata create` refuses, and says that the object may have been copied (§9). An operator who gives `--resume` accepts it |
| Moves a body to another name, or from one kind to another | The key and the associated data differ, so the tag fails |
| Puts back an earlier `fsinfo` of this filesystem | A running mount refuses it, since its epoch is lower (§11). **Nothing** stops a new mount. That is rollback |
| Puts in the `fsinfo` and blocks of a copy of this bucket that was mounted and written apart, a fork | **Nothing** stops a new mount. A running mount refuses it if its epoch is lower, and a writable one then stays in doubt and writes nothing. Otherwise a writable one diverges at its next swap (§11; ADR 0067 §8) |

`fsinfo` binds the configuration object in three ways: its keys are derived from `id`,
its header holds the object's digest, and the header is part of its associated data.

### 8. The key file

**The format** is exactly 32 bytes, with no header, no encoding and no line feed.

**`--key-file PATH` gives the path.** No flag and no environment variable takes a key.
The mount, `strata create` and the commands of ADR 0070 read it before they open the
bucket. A run that needs no key, such as `--check`, has no use for it and does not
read it.

**Reading it:**

1. Open the path for reading with `O_NONBLOCK`, so that a FIFO does not block, and
   `O_NOCTTY`, so that a terminal does not become the controlling terminal. A
   symbolic link is followed.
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
- **Not checked:** access control lists, and the directories above the file. On
  macOS, `mode & 0o077` says nothing about an access control list. The README says so.

**The texts.** *PATH* is the path as it was given, quoted by `strconv.QuoteToASCII`. *R* is the
system's reason: the text of the `Err` of a `*fs.PathError`, and of the whole error if it is no
such error. The checks run in this order, and the first that refuses gives the text:

| # | Case | Text |
|---|---|---|
| KF1 | It cannot be opened, looked at or read | `the key file PATH cannot be read: R` |
| KF2 | It is not a regular file | `the key file PATH is not a regular file, and a key file must be one` |
| KF3 | Its owner is another user | `the key file PATH belongs to uid N; it must belong to uid M, which strata runs as, or to root` |
| KF4 | Its mode is too open | `the key file PATH has mode 0644, and only its owner may have access; run chmod 600 PATH` |
| KF5 | It is too short | `the key file PATH has N bytes, and a key file has exactly 32` |
| KF6 | It is too long | `the key file PATH has more than 32 bytes, and a key file has exactly 32` |
| KF7 | `strata create`: all bytes are equal | `the key file PATH holds 32 equal bytes; a key is 32 random bytes` |
| KF8 | `strata create`: each byte is text, as below | `the key file PATH holds only text; a key is 32 random bytes` |

- **The mode in KF4** is the nine permission bits, as four octal digits.
- **KF1 matches the system's error.** So `errors.Is` finds `fs.ErrNotExist` for a missing file.
- **The status is 1**, and not 2. The command line is well formed, and the file is at fault (ADR
  0049 §4).
- **Where the system does not say who owns a file**, which is any system but a Unix, strata
  refuses every key file with KF1. *R* is then `this system does not say who owns a file`.

**`strata create` judges the key's content too**, because a bad key is found only then
at no cost. It refuses a file whose 32 bytes are all equal. It also refuses one where
each of the 32 bytes is printable ASCII (0x20 to 0x7e), a tab (0x09), a line feed
(0x0a) or a carriage return (0x0d). The first is a failed write. The second is a
passphrase or text in hex, which D7 rules out, a line that ends in a line feed
included. A random key looks like that with a chance of about 2^-44. A mount does not
make this check.

**Who makes the key file.** Two ways, and both are explicit:

- The operator makes it, for example with `head -c 32 /dev/urandom`.
- `strata create --key-file F --generate-key` makes it, in this order:
  1. It judges the bucket (§9). If `strata create` would refuse the bucket, it stops,
     and no key file is made.
  2. It creates `F` with one `open` that has `O_CREAT`, `O_EXCL` and mode 0600. That
     open fails if anything exists at `F`, a symbolic link included, whatever the link
     points to. strata never checks for `F` first and creates it after. A umask can only
     take bits away from 0600. strata then sets 0600 on the open file, so that the mode
     is the same under every umask. It judges the open file as a reader does (KF2 to KF4),
     so that it never makes a file that it would refuse later.
  3. It writes 32 bytes from `crypto/rand`, and syncs the file and its directory. If the
     write or the sync returns an error, strata removes the file that it made. The same
     holds for an error of step 2 after the open.
  4. Only then does it write `strata-config` with `PutIfMatch` (§6). So no filesystem
     exists whose key is not on disk. If that write fails, the key file stays, and a
     second run uses it without `--generate-key`.
     ADR 0067 §6 says when that run needs `--resume`, and when it needs another bucket.
  5. It prints the path, and says that the data cannot be read without the file.

Without `--generate-key`, a missing `F` is refused, and the error names the flag. An
operator whose secret store failed to mount would otherwise get a new key on a disk
that is about to disappear. With the flag, strata makes a good key where a person
might type a weak one. A mount never makes a key.

`strata create` therefore adds `; to make a new key file, give --generate-key` to KF1, but only
where that flag can help: nothing at all is at the path, not even a link that leads nowhere, and
the directory of the path exists. With `--resume` it adds nothing, since the two flags exclude
each other (§9).

**The texts of a key file that cannot be made**, with status 1:

| # | Case | Text |
|---|---|---|
| KF9 | Something is at `F` already | `something is already at PATH, so no key file was made; to use a key file that is there, leave out --generate-key` |
| KF10 | The open fails in another way | `the key file PATH could not be made: R` |
| KF11 | A later step fails, and the file was removed | `the key file PATH could not be made, and what was there of it was removed: R` |
| KF12 | A later step fails, and the file was not removed | `the key file PATH could not be made, and a part of it can still be there; if it is, delete it before the next try: R; R2` |

- *R* is as above. If the open file is refused, it is the whole text of KF2, KF3 or KF4.
- **strata removes only its own file.** Before the removal it compares what is at the path with the
  open file, by `os.SameFile` and without following a link. If they differ, it removes nothing. *R2* is
  then `something else is there now`. Else *R2* is the reason of the failed look or removal. The new
  file stays open until then, since a file system can give the number of a closed and removed file to
  the next one.
- **A directory that cannot be synced is an error**, as the rule for step 3 says. On such a file
  system the operator makes the key file with another tool.

**Losing the key file loses the data.** No part of the bucket helps, and no one can
help. `strata create --help`, the output of `strata create` and the README say so.

**Key material stays inside.** This covers `K`, `PRK`, every key of §2, §3 and §5,
and the AES and GCM objects inside a sealer, which hold round keys:

- It is never in a log, an error, a flag's value, the environment or the bucket.
- **It is reached only through a function.** `Key` has one field, a function that returns
  a pointer to the state that holds `K`. The struct of the encrypted sealer has one field
  of that form too. Behind it are all the keys that the sealer keeps, and any HMAC, AES
  or GCM object that it keeps. No other field of the two structs holds key material, or a
  pointer to it. `fmt` prints a function as an address, and never looks behind it. So a
  copy of either struct holds no byte of a key.
- A sealer keeps the four name keys, `bodyKey`, `textKey`, `fsinfoKey` and `orderKey`. It
  does not keep `K`, `PRK` or `checkKey`.
- The types that hold it also implement `fmt.Formatter` and `slog.LogValuer`, and print a
  fixed text. `Format` and `LogValue` have value receivers on `Key` and on the struct of
  the encrypted sealer, so a dereferenced value prints the fixed text too. They take no
  lock and read no state.
- No function takes or returns key material by value, as an array or a struct that holds
  it. A panic's traceback prints the first bytes of an array argument, so a value there
  could show part of the key. Of a slice it prints only the address, the length and the
  capacity, and of a pointer only the address.
- An error about a key names its path and the reason, and no byte of it.

**Why the fixed text is not enough.** `fmt` cannot call a method on a value in an
unexported field, and prints that value by reflection. For `%w` it calls no method of a
value that is not an error. For `%T` and `%p` it calls none either.

**Why a pointer is not enough.** This section first held `K` behind one pointer. `fmt`
prints a pointer inside another value as an address for `%v`. For a verb that does not
fit a pointer, such as `%s`, it reports a bad verb and then prints what the pointer points
to. The session measured this with Go 1.27.4: a struct with an unexported `Key` field
showed `K`. A second pointer closes most of these cases, and a third closes all that were
tried. But such a rule counts how many pointers `fmt` follows, and one more struct around
the sealer could change the count. A function needs no count. It has a second advantage:
`fmt` reads nothing behind it, so a print and a `Destroy` at the same time are no data
race.

**A `Key` is live, then spent.** `Key.Destroy` clears `K` and makes the `Key` spent.
Nothing else clears it. A function that is given a spent `Key` returns `ErrKeySpent`,
and computes nothing, so it never derives a key from cleared bytes. A copy of a `Key`
shares its state, so `Destroy` through one copy spends them all. `cmd/strata` calls
`Destroy` once it holds the sealer: a mount after `UnlockKeyed`, and `strata create`
after its last use of the key (§13). Go promises nothing about other copies of `K`,
such as those a garbage collector moved, so clearing is an effort and not a claim.
§10 gives the state rule for the two states.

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

**Each listing of steps 3 and 6 is bounded** by prefix and by count. It asks for at
most one key under `b/` and at most one under `m/`. Step 3 also asks for `fsinfo` by
its key, since `fsinfo` has no prefix of its own. To find a foreign object, it then
asks for at most two keys of the whole bucket, so that `strata-config` cannot hide the
other key. So a large bucket costs a few small requests (`store.Store.List`, whose
`max` bounds the count). An error that names a foreign object quotes its key with
`strconv.QuoteToASCII`, as `internal/blobfs/commit.go` does.

Every refusal writes nothing.

**What each step says.** The steps define the behaviour, and each table belongs to its
steps. The tables use only what strata can observe. They do not say how the bucket came
to be so. A *block* is any object under `b/` or `m/`. A *foreign object* is neither a
block, `fsinfo`, `strata-config` nor `root`.

Step 3, when `strata-config` is missing. The key makes no difference:

| The bucket holds | Result |
|---|---|
| `root`, whatever else it holds | refused: format 2 |
| no `root`, but `fsinfo` or a block | refused: `strata-config` is missing from a bucket that holds data, restore it from a copy |
| only foreign objects | refused: not a strata filesystem |
| nothing | refused: no filesystem, run `strata create` |

Step 4, when `strata-config` is there. What else the bucket holds makes no difference:

| `strata-config` | No key | A key that its `check` matches | Any other key |
|---|---|---|---|
| is damaged: step 1, 2 or 4 of §6 refuses it, or it is plain and step 5 does | refused: `strata-config` is damaged | the same | the same |
| has another format: step 3 of §6 refuses it | refused, naming the format | the same | the same |
| is plain | goes on to step 5 | refused: a key was given and the filesystem is not encrypted | the same |
| is encrypted | refused: encrypted, give `--key-file` | goes on to step 5 | refused: the key is not this filesystem's, or `strata-config` was altered |

§6 stops at the first of its steps that refuses, so the first two rows never both fit.
The last two rows are about an object that neither of them fits. The `check` of a plain
object involves no key, so both columns with a key say the same there.

Steps 5 and 6, when step 4 lets the mount go on. Both modes are alike:

| The bucket holds, beside `strata-config` | Result |
|---|---|
| `root`, whatever else it holds | refused: format 2 |
| no `root`, and an `fsinfo` that passes §5 | **mounts**, if it also passes ADR 0067 §7, steps 7 to 9 |
| no `root`, and an `fsinfo` that fails §5 | refused: `fsinfo` is damaged, has another format, which is named, or belongs to another configuration object. The first step of §5 that fails gives the reason |
| no `root` and no `fsinfo`, but a block | refused: `fsinfo` is missing, so creation did not finish or `fsinfo` was lost |
| only foreign objects | refused: `fsinfo` is missing, and the bucket holds an object that is not strata's, which is named |
| nothing | refused: the creation was interrupted, and `strata create --resume` finishes it, or the object was copied from another filesystem (ADR 0067 §7) |

**A wrong key and an altered object look the same**, because the check is one value.
The error gives both reasons.

**A `strata-config` from another filesystem** is judged like any other. If the key that
was given matches its `check`, step 4 lets the mount go on. If there is a `root`, step 5
refuses it. If not, step 6 refuses the `fsinfo` that was there before, because it
belongs to another configuration object.

**No step looks at a block.** So if W puts in both the `strata-config` and the `fsinfo`
of another filesystem, a mount with that filesystem's key succeeds. It is a mount of
that filesystem, with its blocks withheld, and a read of a missing block fails (§11).
The key of the filesystem that was there before is refused at step 4, unless both
were made with one key file (§2).

**`strata create`**, by the owner's decision R2 for `--resume`:

| The bucket holds | Without `--resume` | With `--resume` |
|---|---|---|
| nothing | creates a filesystem, encrypted with `--key-file F`, plain with `--no-encryption` | refused: there is no creation to resume |
| `strata-config` alone, and it agrees with the option and the key | refused: a configuration object made with this key is there, or for `--no-encryption`, a plain one. If no creation was interrupted here, it was copied from another filesystem. Give `--resume` to finish a creation that was interrupted | finishes the creation |
| `strata-config` alone, and it does not agree, or it is damaged | refused | refused |
| anything else | refused | refused |

*Agrees* means that §6 accepts the object, and that its mode is the option's. With
`--key-file`, the key's `check` must match too.

ADR 0067 §6 adds rows for a bucket that also holds start blocks, and pins the texts.

These are errors of the command line (status 2), found before the bucket is opened:

- neither `--key-file F` nor `--no-encryption`, or both;
- `--generate-key` without `--key-file`, or together with `--resume`. A creation that
  is resumed already has its key file;
- a `--key-file` inside the directory of a local bucket (ADR 0067 §6).

`strata create` judges the bucket before it makes a key file, and makes the key file
before it writes `strata-config` (§8).

**An interrupted creation does not lock the bucket.** There are two ways on:

- Run `strata create --resume` with the same option and the same key file. It reads
  the `id`, the `compression` and the `max-chunk` that are there. A `--chunk-size` that is
  given and differs is refused, and so is a `--compression` that is given and differs.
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
	ErrKeyNotUsed  = errors.New("a key was given, and the filesystem is not encrypted; if it was created encrypted, its bucket was altered, so do not mount it without --key-file")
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

`UnlockPlain` and `UnlockKeyed` (§13) are the only ways to get a sealer, and each asks
this policy before it returns one. The steps of §6 come before the policy, as §9's step 4
orders them. So a damaged object is refused as damaged, whatever live key was given.
`UnlockPlain` asks with `given` and `verified` both false, since no key was tried, and
`UnlockKeyed` with `given` true. So no code path reads or writes a block without the
policy, and the operator's choice of mode is in which function `cmd/strata` calls, never
in a nil key.

**The key is judged first.** A missing or spent `Key` is a fault in strata, and not in the
bucket. So it is named first, whatever else is wrong. `NewKeyedConfig` and `UnlockKeyed`
work in this order, and stop at the first refusal:

1. If there is no key, return `ErrNoKey`. A nil `*Key` is no key, and so is a `Key` that
   `NewKey` did not make.
2. Take the `Key`'s lock for reading. If the `Key` is spent, return `ErrKeySpent`.
3. `NewKeyedConfig` judges `maxChunk` (§6), and then the compression. `UnlockKeyed` takes the steps
   of §6, compares `check`, and asks the policy.
4. Make one AES-256-GCM object. If Go refuses, return an error.

With a live `Key`, `UnlockKeyed` gives these errors. Each matches no other error that
`internal/seal` or `internal/policy` exports:

| The object | The error matches |
|---|---|
| is damaged: step 1, 2 or 4 of §6 refuses it, or it is plain and step 5 does | `ErrConfigDamaged` |
| has another format: step 3 of §6 refuses it | `*UnknownFormatError` |
| is plain | `policy.ErrKeyNotUsed` |
| is encrypted, and its `check` does not match | `policy.ErrKeyMismatch` |
| is encrypted, and its `check` matches | none. The result is a sealer |

**Why step 4.** Under `GODEBUG=fips140=only`, Go refuses `cipher.NewGCM`. Without this
step, `strata create` could write a `strata-config` for a filesystem that the same process
cannot use. The object is made with 32 zero bytes as its key, and encrypts nothing. The
error of step 4 matches no error that the two packages export, since it says nothing about
the bucket.

**What the policy rule does not reach:**

- **The checks of the key file** (§8). They judge whether an input is fit to use, as
  the flag checks do, and give every operator the same answer.
- **The checks of §5 and §6.** They judge what the bucket holds, as ADR 0039's check
  does.

**One state is added: the life of a `Key`** (§8). It moves between named states, so
it comes under the state rule (ADR 0018 §1), with a table run by `internal/fsm`:

```go
type keyState uint8

const (
	keyLive  keyState = iota + 1 // K holds the key file's bytes
	keySpent                     // Destroy cleared K; every use returns ErrKeySpent
)

type keyEvent uint8

const (
	keyDestroy keyEvent = iota + 1 // Destroy: Live to Spent
)

var keyStates = fsm.NewTable("key",
	fsm.Edge[keyState, keyEvent]{From: keyLive, On: keyDestroy, To: keySpent})
```

- The `String` methods give `Live`, `Spent` and `Destroy`, and `keyState(N)` or
  `keyEvent(N)` for any other value (ADR 0014 §3). The field that holds the
  `fsm.Machine` is named `key`, as the table is.
- The `Key`'s state holds a `sync.RWMutex` beside an `fsm.Machine` and `K`. Every
  function that reads `K` holds the lock for reading, from its check that the state is
  live at least to its last read of `K`. `Destroy` holds it for writing while it fires
  `keyDestroy` and clears `K`. So no function computes on bytes that are being
  cleared. A function that runs beside a `Destroy` gives its full result or
  `ErrKeySpent`.
- A second `Destroy` finds no edge. It returns the `fsm.IllegalError`, and changes
  nothing. That error matches `fsm.ErrIllegal`, and not `ErrKeySpent`. `Destroy` of no
  key returns `ErrNoKey`.
- **`internal/seal` logs nothing.** `cmd/strata` owns the `Key`, so it is the owner that
  ADR 0014 §9 asks to log a failed `Fire`, at `Error`. If the error of `Destroy` matches
  `fsm.ErrIllegal`, only one transition can have failed. So `cmd/strata` logs `machine` as
  `key`, `from` as `Spent` and `event` as `Destroy`, with the error under `err`. It cannot
  read them from the error, because the types of the state and the event are not exported.
- The transition is not security-relevant. No caller causes it, and it only narrows
  what can be done, so it fails safe (ADR 0018 §5). No policy guards it.

**The mode is a value.** It is fixed when the filesystem is created, so it has no
transition. A sealer does not change after it is made, but for two values: how many times the
compressor failed, and the first block that it failed on (ADR 0073 §14, §15). Whether the
resumable creation is a machine is ADR 0067's question. Nothing is exempted here, and
`exemptions.md` gains no row.

### 11. What stays out of reach

**What R still sees:**

- **Sizes.** Nothing is padded, by the owner's decision R8, so R sees the size of every
  object. A body of version 1 is its plaintext and 17 bytes. The last chunk of a file therefore
  shows the file's length modulo `max-chunk`. The length of an `m/` object shows how
  many entries it holds, or the total length of a run of names. A body of 17 bytes is
  an empty block.
- **How well data shrinks**, with `compression deflate` only. The first byte of a body shows
  whether it is compressed, and its length how well. That can show what kind of data a file holds
  and where it changes. It can also help R to guess a secret that is stored near text from
  outsiders. ADR 0073 §6 has the warning, and its §12 the reasons. Metadata is never compressed in
  an encrypted filesystem.
- **The shape of the tree.** The count and the sizes of `m/` objects show the number
  of inodes, the size of each directory, the depth of each tree, and each file's size
  in chunks.
- **Counts and kinds.** The number of objects, and which are data and which are
  metadata.
- **Times.** When each object was written, and so which objects one consistency point
  wrote. A known set of files can be recognised by its pattern of sizes. A point that
  wrote new metadata and no new data may show that duplicate content was written.
- **The rate of consistency points.** In a versioned bucket, the number of versions of
  `fsinfo` shows it.
- **Which buckets belong together.** `id` is public, so it links the copies and forks
  of one filesystem across buckets and backups.
- **Access patterns**, if R can see requests.
- **A block that is written again.** The same object key is uploaded a second time, so
  the same plaintext was stored again.

**R together with a user of the mount can test a guess.** A user who writes a file
through the mount, and who can also list the bucket, sees whether a new object
appears. If none does, some file already holds that content. The same test guesses
the unknown part of a file whose other bytes are known. Deduplication inside one
filesystem causes this, and encryption does not remove it. Such a user can also map
objects to directories, by creating names and watching which `m/` objects change.

**A user of the mount alone** can test, through the time that a write takes, whether
some content was written through this mount since it started. The mount's known set
(ADR 0061 §4) skips the upload of a block that it holds. An operator who cannot accept
these tests gives each group of users its own filesystem.

**What W can still do:**

- **Roll back a new mount.** W can put back an earlier `fsinfo` of this filesystem, and
  its blocks still exist, because v0.3 deletes none. A running mount, read-only or
  writable, refuses an `fsinfo` whose epoch is below the one it holds, by the owner's
  decision R4. ADR 0067 builds the check. On a store with conditional writes, a running
  writable mount also notices at its next swap. The ETag differs, so the store refuses
  the swap. One read then shows an epoch below its own. The mount stays in doubt and
  writes nothing (ADR 0067 §8). A new mount does not notice a rollback, as the owner
  ruled before.
- **Put in a fork.** W can put in the `fsinfo` and the blocks of a copy of this bucket
  that was mounted and written apart. That is not an earlier state, so it is not a
  rollback, and its epoch can be higher. A new mount accepts it. A running writable
  mount diverges at its next swap. If the epoch of the fork is below its own, it stays
  in doubt and writes nothing (ADR 0067 §8).
- **Probe which blocks are live.** W can delete or damage a block, and watch for its
  fetch, or for the upload that repairs it (ADR 0040). So W learns which blocks are in
  use.
- **Delete or withhold** any object. strata reports an error and not wrong data.
- **Replace the whole bucket** with another filesystem made with the same key file.

**A versioned bucket** keeps every earlier `fsinfo`. Each was sealed under its own
`msgKey`, so R learns only their sizes and times. W finds a rollback easier. Nothing here
depends on whether the bucket has versions.

**A host that is compromised** gives up the key, the plaintext and the mount. The key
and the plaintext are also in memory, so a swap device or a core dump can hold them.
Go says that its GHASH is not constant-time on a processor without AES instructions.
The README tells the operator to encrypt swap and to turn off core dumps.

**The flash cache (ADR 0072)** is on a local disk, where the key file is too. By the
owner's decision R7:

1. The cache holds the bucket's bytes. In an encrypted filesystem these are **sealed
   bodies**, and never plaintext. A hit is opened and checked as a fetch is (§3). So
   the cache needs no protection of its own, and a damaged entry is found.
2. The cache never holds key material.
3. Entries of two filesystems are kept apart by `id`.

**In encrypted mode, a name is not a capability.** `docs/DESIGN.md` §3 says that
someone who is given a hash may fetch that block and the subtree below it. Without the
key, they now get ciphertext.

### 12. Sizes and compression

**Every size in the design is a plaintext size.** A 64 KiB metadata block holds at most
65,536 bytes of plaintext, so ADR 0001's fanout of 1638 does not change. A span counts
file bytes, as before.

| | Plaintext, at most | Stored, plain | Stored, encrypted |
|---|---|---|---|
| A `data` block | `max-chunk`, 1 MiB by default | 1,048,577 | 1,048,593 |
| A metadata block | 65,536 | 65,537 | 65,553 |
| `fsinfo`, payload of *n* bytes, which has no block version | *n* is at most 18,076 at level 1, and at most 65,416 at a later one (ADR 0067 §4) | *n* + 104 | *n* + 120 |

The stored size at most is the read limit that a fetch passes to `store.WithMaxBytes`.

A compressed body is within the same limit (ADR 0073 §3).

**At the envelope**, 2^30 data blocks gain 17 GiB on 1 PiB, which is 0.0016%. The
inode file of 25.6 GB gains about 7 MB. No figure of `docs/DESIGN.md` §15 changes at
the precision it has.

**Processor time.** Plain mode hashes each block with SHA-256. Encrypted mode hashes
the same bytes and also runs AES-GCM over them. Each block is named first, and `Seal`
names its own copy again to compare, so each block that is uploaded is hashed twice
(§13). ADR 0073, *Context*, has measurements, also with compression.

**Compression is ADR 0073's.** The first text of this section compressed nothing in format 3, for
three reasons. ADR 0073 answers each:

- *A compressor does not promise the same output in every release.* The key of a compressed block
  depends on the exact bytes that are encrypted (its §4), and a repeated upload may have other bytes
  (its §11).
- *The length of compressed text shows something of the text.* The operator of an encrypted filesystem
  chooses compression at creation, after a warning (its §6).
- *Compressed bytes can expand without bound.* The reader stops at the limit of the kind (its §5).

The first text also said that a later format must name the bytes after compression. ADR 0073 §1 names
those before it, and says why.

### 13. The interface that the block layer gets

ADR 0063 places this in a package and may add to it. It may not weaken an invariant. ADR 0073 §14 adds
the type `Compression`, a field of that type in both configs, and the method `CompressFaults`.

```go
// Kind is what a block holds. The zero Kind is not valid.
type Kind uint8

const (
	KindData Kind = iota + 1
	KindIndirect
	KindInodeFile
	KindDirent
)

func (k Kind) Valid() bool    // true for the four kinds above
func (k Kind) String() string // "data", "indirect", "inode-file", "dirent"; "kind(N)" if not valid
func (k Kind) Prefix() string // "b/" for KindData, "m/" for the others; "" if not valid

// Name identifies a block. A reference holds it.
type Name [32]byte

// Key is the content of a key file. It is live until Destroy, and spent after.
// Its one field is a function that returns a pointer to its state (§8). Format
// and LogValue have value receivers and print the fixed text "key", in every
// state. Only NewKey makes a usable Key: the zero Key is no key.
type Key struct{ /* unexported: one function */ }

func (k Key) Format(f fmt.State, verb rune)
func (k Key) LogValue() slog.Value

// NewKey copies b, which must have exactly 32 bytes. It does not judge them, and
// does not change b.
func NewKey(b []byte) (*Key, error)

// Destroy clears the key's bytes and makes the Key spent (§10). A second
// Destroy returns an error that matches fsm.ErrIllegal, and changes nothing. It
// returns ErrNoKey for a nil *Key and for the zero Key.
func (k *Key) Destroy() error

// ErrNoKey is the error of a function that needs a key and is given none: a nil
// *Key, or a Key that NewKey did not make.
var ErrNoKey = errors.New("no key was given to a function that needs one")

// ErrKeySpent is the error of NewKeyedConfig and UnlockKeyed for a Key that was
// destroyed.
var ErrKeySpent = errors.New("the key was already destroyed")

// Config is what a verified configuration object says. It holds no secret.
type Config struct {
	Encrypted   bool
	Compression Compression // ADR 0073 §14
	MaxChunk    uint32
	ID          [32]byte
}

// ConfigObjectKey is the key of the configuration object in the bucket, and
// MaxConfigObject is its largest length in bytes (§6).
const (
	ConfigObjectKey = "strata-config"
	MaxConfigObject = 1024
)

// UnverifiedConfig is what a configuration object says when nobody has verified
// the check of an encrypted one. Nothing that opens a block accepts it.
type UnverifiedConfig struct {
	Encrypted   bool
	Compression Compression
	MaxChunk    uint32
	ID          [32]byte
}

// NewPlainConfig and NewKeyedConfig draw an id, and return the bytes of a new
// configuration object. NewKeyedConfig judges the key first (§10). Both
// refuse a maxChunk that a reader of the object would refuse (§6), and then a
// Compression that is not valid.
func NewPlainConfig(maxChunk uint32, c Compression) ([]byte, error)
func NewKeyedConfig(maxChunk uint32, c Compression, key *Key) ([]byte, error)

// ReadUnverifiedConfig decodes a configuration object without a key, and does
// not verify the check of an encrypted one. It verifies the check of a plain
// one, and returns ErrConfigDamaged if it does not match.
func ReadUnverifiedConfig(object []byte) (UnverifiedConfig, error)

// UnlockPlain and UnlockKeyed decode a configuration object, verify its check,
// ask policy.OpenFilesystem, and return the sealer of that filesystem.
// UnlockPlain has no key to verify an encrypted object's check with, so there it
// goes on to the policy, which refuses. UnlockKeyed judges the key first (§10).
func UnlockPlain(object []byte) (Sealer, error)
func UnlockKeyed(object []byte, key *Key) (Sealer, error)

// Sealer turns plaintext into stored bytes and back, for one filesystem. Nothing
// but its count of compression faults changes after it is made (ADR 0073 §14), and
// it is safe for concurrent use. There are two: plain and encrypted.
// The encrypted one holds key material. Both implement fmt.Formatter and
// slog.LogValuer, and print a fixed text: "plain sealer" or "encrypted sealer".
type Sealer interface {
	Config() Config

	// Name returns the name of plaintext as kind k.
	Name(k Kind, plaintext []byte) (Name, error)

	// Seal returns the stored body of plaintext as kind k. It names its own
	// copy of plaintext, and refuses if that name is not want.
	Seal(k Kind, plaintext []byte, want Name) ([]byte, error)

	// Open returns the plaintext of body, which was fetched as name.
	Open(k Kind, name Name, body []byte) ([]byte, error)

	// MaxBody is the largest stored body of kind k, and 0 if k is not valid.
	MaxBody(k Kind) int64

	// SealFsinfo and OpenFsinfo convert between a payload and the fsinfo object.
	SealFsinfo(payload []byte) ([]byte, error)
	OpenFsinfo(object []byte) ([]byte, error)

	// DirHash is the hash of a name in a directory, from 1 to 2^56-1 (ADR 0066
	// §1). It accepts every string.
	DirHash(name string) uint64
}

// ErrCorrupt is wrapped by the error of Open and OpenFsinfo for bytes that this
// filesystem did not seal, or did not seal under that kind and name. An fsinfo of
// another format gives UnknownFormatError instead.
var ErrCorrupt = errors.New("the stored bytes are damaged or altered")

// ErrOtherConfig is wrapped, beside ErrCorrupt, by the error of OpenFsinfo when
// the encryption, id or config of the header is not the configuration object's.
var ErrOtherConfig = errors.New("fsinfo belongs to another configuration object, or its header is damaged")

// ErrConfigDamaged is wrapped by the error for a configuration object that does
// not decode, or whose plain check does not match.
var ErrConfigDamaged = errors.New("strata-config is damaged")

// UnknownFormatError is the error for a configuration object or an fsinfo of
// another format. It is returned as a pointer, and matches neither ErrCorrupt
// nor ErrConfigDamaged.
type UnknownFormatError struct{ Format uint64 }

func (e *UnknownFormatError) Error() string
```

`UnknownFormatError`'s text is this one line, with its `Format` in decimal in place of
the 4:

```text
it says bucket format 4, and this build reads only format 3; nothing in it is verified yet, so it may also have been altered
```

**The invariants:**

1. Every body that `Seal` makes for a filesystem, a kind and a name opens to the one plaintext
   that has this name, in every process and release of format 3 that knows its block version. In versions 0 and 1, equal inputs give
   equal bodies. In versions 2 and 3, two builds can give two bodies. Each body of version 3 has its own key (ADR 0073 §4, §11).
2. No function seals under a name that it was given. `Seal` takes `want` only to
   compare it with the name of its own copy.
3. `Seal` reads `plaintext` once, to copy it. It names the copy, and encrypts the copy or what
   it compressed from the copy (§4, case 5). The result shares no memory with `plaintext`.
4. `Open` returns plaintext only after every check of §3 has passed, both limits on the
   length and the refusal of the name of 32 zero bytes included. On an error it returns
   nil. It does not change `body`. The result shares no memory with `body`, in either mode (ADR
   0073 §10).
5. A consistency point uses `Name` to decide what to upload, and passes that name to
   `Seal` as `want`. A difference is an internal error that uploads nothing.
6. `Name` and `Seal` refuse an invalid kind and a plaintext above the limit of §12.
   `Seal` also refuses a `want` of 32 zero bytes. They do so before they copy or hash
   anything. Neither accepts a computed name of 32 zero bytes. An empty plaintext is
   valid here.
7. In encrypted mode, `SealFsinfo` draws a new `r` of 32 bytes at each call (§5). In plain
   mode it draws nothing, and neither does `Seal` in any mode.
8. No error, name or method shows key material.
9. `NewKeyedConfig` and `UnlockKeyed` refuse a nil key with `ErrNoKey`, and also a `Key`
   that `NewKey` did not make. No function reads a nil key as a choice of plain mode, and
   none panics for one.
10. `NewKeyedConfig` and `UnlockKeyed` return `ErrKeySpent` for a spent `Key`, before they
    look at another argument. They hold the `Key`'s lock for reading while they read `K`
    (§10). None computes on cleared bytes.
11. A wrong argument is a fault of the caller, and says nothing about the bucket. Its
    error matches no error that this package exports. These are the cases: an invalid
    kind, a plaintext above the limit, a name of 32 zero bytes given to `Open` or to
    `Seal`, a `maxChunk` or a `Compression` that `NewPlainConfig` or `NewKeyedConfig`
    refuses, a slice of another length than 32 given to `NewKey`, and a payload of
    `SealFsinfo` that would give an object above `MaxFsinfoObject` (ADR 0067 §4). So `Seal`
    gives `ErrNameMismatch` (ADR 0063 §2) only for arguments that it accepts. A missing or
    spent `Key` has its own errors.
12. No error repeats a byte of a configuration object, an `fsinfo`, a body or a
    plaintext. Its text is constant, except for numbers that strata parsed or counted.
13. `SealFsinfo` and `OpenFsinfo` return bytes that share no memory with their argument.
    A sealer keeps no reference to the object that it was made from.
14. A function that returns an error returns the zero value beside it. So a refused
    `Unlock` gives a nil `Sealer`. An empty result without an error can be nil or not.
15. No method panics for an invalid kind.
16. In encrypted mode, only a bad length, a block version that is refused, a failed tag, a stream that breaks
    a rule of ADR 0073 §5 or a wrong name makes `Open` give `ErrCorrupt`. If Go refuses to derive a
    key, or to make an AES or GCM object, the error matches no error that this package exports. So
    no block is marked as damaged for it.
17. In both modes, a body with a block version that this release does not know gives an error that matches
    `ErrNewer` (ADR 0067 §3) and not `ErrCorrupt`, unless ADR 0073 §5 shows that only its first byte
    is wrong. A known version that the filesystem cannot hold gives `ErrCorrupt`, and nothing after the first byte is read.

**How a missing key prints.** `Format` and `LogValue` of the zero `Key` give `key`, as for
any other. For a nil `*Key`, neither method can run. `fmt` prints its own text, `<nil>`.
`slog` prints an error text of its own, which begins with `LogValue panicked` and names
functions of Go. Neither panics.

A length is compared as an `int64`. `max-chunk` can be larger than an `int` on a 32-bit
platform.

When `Open` fails with an error that wraps `ErrCorrupt`, the block layer fires
`VerifyFailed` for that block (ADR 0040 §2). It does so for `ErrNewer` too (ADR 0063 §2). An error of `OpenFsinfo` fires nothing
there, because `fsinfo` is not a block.

### 14. How the design is verified

**The primitives** are tested against published vectors:

- HMAC-SHA-256 against test cases 1 to 3 of RFC 4231;
- HKDF-SHA-256 against test cases 1 to 3 of RFC 5869 Appendix A;
- AES-256-GCM against test cases 13, 14 and 16 of the GCM specification that McGrew and
  Viega submitted to NIST.

**The combined construction** is tested against golden vectors. The session computed
their values on 2026-12-21 with two programs that share no code with each other or
with strata. One is in Go, with the standard library. The other is in Node.js, over
OpenSSL, with an HKDF written by hand. Both gave the same output, and so did the Go
program built with the `purego` tag. A test compares exact bytes, so it also shows
that a later release writes the same format.

**The revision of 2026-12-24** (ADR 0073) changed some values and added others:

- **How.** On 2026-12-24 the session computed all 116 lines again, with two programs that share no
  code. One is in Go 1.27.4 with the standard library, and was also built with the `purego` tag. The
  other is in Node.js 26.13.1 over OpenSSL, with an HKDF written by hand. Their output was equal.
- **`Z3`** was made by the zlib 1.2.12 in Node.js. Both programs expand it to `P2`.
- **What stayed.** G1 but for the key of compressed blocks, G5 but for its digests, G6, `G7.msgKey` and G9 are the values of
  2026-12-21. In G4 and G10, each body has one byte before its old bytes, and nothing else changed.

**The revision of 2026-12-29** (the block version, ADR 0073 §3) changed these lines by hand. Nothing was computed for it:

- **G4 and G10.** Each of these 9 bodies begins with `01` in place of `00`. The bytes after it are those of 2026-12-21.
- **G5.** The digest is now that of the bytes after the version byte, and the line is called `rest-sha256`. The values are the digests of
  2026-12-21, from before a body had a first byte. A test checks the version byte apart.
- **The plain bodies of G13 and G15.** `G13.Z1.plain-body`, `G13.Z2.plain-body` and `G15.plain-body` begin with `02` in place of `01`. The
  bytes after it did not change. They follow from the inputs and need no program.
- **28 lines are gone, and 88 are left.** The session computes the missing ones with two programs, after the security review of ADR 0073 §4 and
  before part C2b. Both come with the next release, so v0.3 has the 88. These are gone:
  - `G1.formKey`, and all lines of G13 to G15 about an encrypted block, but for `G14.data.name`. The key, the label and the first byte of a
    compressed and encrypted block changed.
  - `G14.plain-body-sha256`. It is of a plain compressed body, whose first byte changed too. A new digest needs a program.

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
| `r` of `fsinfo` | `seq(0xc0, 32)` |
| `Z0` | A deflate stream of `P0`: one stored block of 0 bytes, `010000ffff` |
| `Z1` | A deflate stream of `P1`: one stored block of 6 bytes |
| `Z2` | Another one of `P1`: two stored blocks of 3 bytes |
| `Z3` | A raw deflate stream of `P2` that another program than Go made, with zlib at level 9 |

`Z0` to `Z2` follow from RFC 1951 §3.2.4 and need no compressor. `Seal` would not make them, since they
save nothing. `Open` accepts them (ADR 0073 §5).

| Vector | What is computed |
|---|---|
| G1 | `PRK` and the keys of §2 except `orderKey`, for `K` and `id`. The vector of `orderKey` is K1 in ADR 0066 §12. That of `textKey` comes with C2b, in the next release |
| G2 | The encrypted configuration object with `compression none`, all 238 bytes, its `check` and its SHA-256 |
| G3 | The plain configuration object with `compression none`, all 231 bytes, its `check` and its SHA-256 |
| G4 | For `P0` and `P1` as each of the four kinds: the name, `A`, `blockKey` and the body of version 1 |
| G5 | For `P2` as `indirect` and `P3` as `data`, as version 1: the name, `blockKey`, the tag, and the SHA-256 of what follows the version byte |
| G6 | The plain names of `P0` to `P3` |
| G7 | The encrypted `fsinfo` object for `F`, the `r` above and G2's object: `msgKey`, the associated data and the whole object, 420 bytes |
| G8 | The plain `fsinfo` object for `F` and G3's object, 404 bytes |
| G9 | `PRK` and the name of `P1` as `data`, for `K` and `id2` |
| G10 | A body that passes the tag and holds another plaintext: `P0` sealed with the `blockKey` and `A` of `P1`'s name as `data`. `Open` with `P1`'s name must refuse it at step 3 of the fetch (§3) |
| G11 | The encrypted configuration object with `compression deflate`, all 241 bytes, its `check` and its SHA-256 |
| G12 | The plain configuration object with `compression deflate`, all 234 bytes, its `check` and its SHA-256 |
| G13 | Compressed bodies of `P1`. From `Z1` as each of the four kinds, and from `Z2` as `data`: `A3`, `s`, `blockKey` and the body of version 3. The body of version 2 of `Z1` and of `Z2` |
| G14 | Compressed bodies of `P2` as `data`, from `Z3`: `Z3`, the encrypted name, `s`, `blockKey`, the tag, and the SHA-256 of what follows the version byte, in version 3 and in version 2 |
| G15 | Compressed bodies that hold another plaintext: `Z0` with the length 0, under `P1`'s name as `data`. The encrypted one, whose tag passes, and the plain one. `Open` must refuse both by the name |

The keys of G13 to G15 are those of G1, since `id` and `K` are the same. The names of G13 and G15 are in G4
and G6. G11 and G12 have the configuration objects that open them. ADR 0073 §4 defines `A3` and `s`.

**The values.** Each line holds a name, one space and a value: lower-case hexadecimal,
except a byte count in decimal on each `.len` line and `true` or `false` on two lines
of G10.

```text
G1.PRK 417e7502c38837c356dc6d3f1c84cfac0efea0e929628cb89ce52f74716620ad
G1.checkKey 36329cdba0a0eda3f52d3a032ed901d6ba26a2eb29b0891832dbb7716561ba26
G1.fsinfoKey f994ab980feca02fd00c657f0ba9042c9bedee6b43f9fb1f7a5c321caca60bca
G1.nameKey.data cb11f37abb4bdbdff4a5e0a22baf31c30e7f25ed0e15d9501263c2e9d635564e
G1.nameKey.indirect 2305cd21ed5545b7c38ddb2d826ed519247b41d03aee33c5a792dd670510f31b
G1.nameKey.inode-file 547f4f6fca40e6d950cc274aabacc40ec162c22c896ffa1dd39d79660b2072a2
G1.nameKey.dirent 12798b02bbed375ea214d70b089385cbc5e712d95a1c1dce6bab5189d37d4d99
G1.bodyKey dd6a13f21f3264c42a6a431e88c9bc4d2bf4bb0c48347d6a44499ed7916307ba
G2.object 7374726174612066696c6573797374656d20636f6e66696775726174696f6e0a666f726d617420330a656e6372797074696f6e206165732d3235362d67636d0a636f6d7072657373696f6e206e6f6e650a6d61782d6368756e6b20313034383537360a696420613061316132613361346135613661376138613961616162616361646165616662306231623262336234623562366237623862396261626262636264626562660a636865636b20363532346237376134376434353835613033626330633433386539653437323533623861623065636665633966306562353239663137633835636434616531300a
G2.check 6524b77a47d4585a03bc0c438e9e47253b8ab0ecfec9f0eb529f17c85cd4ae10
G2.sha256 f86551227f06b3434b7046f472e8b7208bbf603130370daf5f28df89b1151d5c
G2.len 238
G3.object 7374726174612066696c6573797374656d20636f6e66696775726174696f6e0a666f726d617420330a656e6372797074696f6e206e6f6e650a636f6d7072657373696f6e206e6f6e650a6d61782d6368756e6b20313034383537360a696420613061316132613361346135613661376138613961616162616361646165616662306231623262336234623562366237623862396261626262636264626562660a636865636b20356638313930653539623235386236663038626464626530646133376265323132636334396430303439656364316363353761633737623639643638383230330a
G3.check 5f8190e59b258b6f08bddbe0da37be212cc49d0049ecd1cc57ac77b69d688203
G3.sha256 c115fa7c11a5df691520efed07846e204f6abeeac2e63d4b7c29017db2941c7e
G3.len 231
G4.P0.data.name 855d1428821aa7f391b913e9aa2a702757eec9a796d2060857de0e9a13825e75
G4.P0.data.A 7374726174612f332f626c6f636b2f646174612f855d1428821aa7f391b913e9aa2a702757eec9a796d2060857de0e9a13825e75
G4.P0.data.blockKey 3642d6804bd18bdba55816744da9bf70b8eae6f24799ae587e37697343c0ef18
G4.P0.data.body 0104687e769001504480f2d4e733965caa
G4.P0.indirect.name 62ae79c317cdb081281ffe89007097cbeca0ecbff6e29da36bf8867a4ac32c6e
G4.P0.indirect.A 7374726174612f332f626c6f636b2f696e6469726563742f62ae79c317cdb081281ffe89007097cbeca0ecbff6e29da36bf8867a4ac32c6e
G4.P0.indirect.blockKey 136e30f9edf9b66e8eb0bd83d6f2980d629039d24af699b4a316460f29761e63
G4.P0.indirect.body 01cfc616b69dc759a536a08aed87051b03
G4.P0.inode-file.name 553e34861e0edc5263d173834e478ecff9e20227a180da9d622d4eb92c78efef
G4.P0.inode-file.A 7374726174612f332f626c6f636b2f696e6f64652d66696c652f553e34861e0edc5263d173834e478ecff9e20227a180da9d622d4eb92c78efef
G4.P0.inode-file.blockKey e9ad102f455fced40d3042e0eabdea3cb54f5772de032d58a634b29522f866c3
G4.P0.inode-file.body 01df9b5360e2d1fe0d3003a93d8525052e
G4.P0.dirent.name f07c165e05800f6ad1d30d35db602d7b662bbce8757d19ca7b8c05911d6c839d
G4.P0.dirent.A 7374726174612f332f626c6f636b2f646972656e742ff07c165e05800f6ad1d30d35db602d7b662bbce8757d19ca7b8c05911d6c839d
G4.P0.dirent.blockKey 4154abc011edfece00c2e66ac9bfbaecb35281334e64f9e3d5ec9944c7d0f4fb
G4.P0.dirent.body 01d4f817a4656feb57380dc932755cf057
G4.P1.data.name 793816da5bfd2537f747497b8c38a150624c0ae0ed7f20b04a2b600af4fc90dd
G4.P1.data.A 7374726174612f332f626c6f636b2f646174612f793816da5bfd2537f747497b8c38a150624c0ae0ed7f20b04a2b600af4fc90dd
G4.P1.data.blockKey b769d2596c60bb1a74aa5f42ca8c0d1cfa35be34bc9c9588001b4259a82d18fb
G4.P1.data.body 0183e2fa429aa4d01899b602fb2d5be8b91cc9ab6b7c7e
G4.P1.indirect.name db07249d2b12948e11992ed9750f48e9d9e79a8877ba4a18fdbd87134512e98e
G4.P1.indirect.A 7374726174612f332f626c6f636b2f696e6469726563742fdb07249d2b12948e11992ed9750f48e9d9e79a8877ba4a18fdbd87134512e98e
G4.P1.indirect.blockKey bd2e042d5974db5e5d51d06d695b133030d3a6261befb692254dc63ddd44a332
G4.P1.indirect.body 01e6444cc8972c64862975ded5eaa49b75aafd4f117a05
G4.P1.inode-file.name de2be2d1cf403f6a62fa4efc97df384445071915cb10e3f424a43c233f447191
G4.P1.inode-file.A 7374726174612f332f626c6f636b2f696e6f64652d66696c652fde2be2d1cf403f6a62fa4efc97df384445071915cb10e3f424a43c233f447191
G4.P1.inode-file.blockKey 408f8136ebbed005dcfee27c3558cc6554ccafa8e45538aa0e070a65f72dd957
G4.P1.inode-file.body 01ecc9e99d2cab2ef851f7b06c2e8d9a948470da380c18
G4.P1.dirent.name 302646e7de74ef90b3519f85191d9ab8f65ac1aaa5caf845c7afbfa7a20ae840
G4.P1.dirent.A 7374726174612f332f626c6f636b2f646972656e742f302646e7de74ef90b3519f85191d9ab8f65ac1aaa5caf845c7afbfa7a20ae840
G4.P1.dirent.blockKey f5f72a3ce311ff82fb935e3ef0db2d054f06b50db5f4e9b6284e66831d1c27e7
G4.P1.dirent.body 01f62a569893f65882c6cc19d3f6bbb771a16403fe0a94
G5.P2.indirect.name f34b875001bd9a9c98d9214005f702456f97763a9e30b36710b6b447377e8caa
G5.P2.indirect.blockKey a49f72e1bbd7868273c249308899923981a1ff2d46465ce3e6b8d0fa65427087
G5.P2.indirect.tag 96db43d71088d835bfa51e38d3ddee24
G5.P2.indirect.rest-sha256 daed474ab533b3fb092fa3a4008cb06bd764cc340b499b39cc9b44c59d9130db
G5.P3.data.name 17b6b7760ca914d223bb6700b92d6bc7aa387893de00225de9eeeb51f5317860
G5.P3.data.blockKey fb8df43178f532a64f23971f5b8b55d5ea85e8b01d0fc30882b1fd6b3d92e16f
G5.P3.data.tag 2fb7270d16f502f3a4711302e2bedf70
G5.P3.data.rest-sha256 29a90379633c80fa3429c44aaf8b9ace40c3e0ea78824c273703c8a07ef1c9e5
G6.P0.name e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855
G6.P1.name 82ba7e1f6f4171d3648bb4f785ca31992efe32df6e024acb5bccd297feb2f263
G6.P2.name 4b640d85ab3ba30fd02c9fc9db4a8928f416322ad27022ea58a65aaee68a4df2
G6.P3.name 631b84027d6b9e52b539c4e8373622d23032dfadc64d60af87339c9037e4f769
G7.msgKey 2fb595320dd602395b0a692d626bee7928cc917ad59ad5bffa1f4900203fc4c7
G7.AD 5346534900030200a0a1a2a3a4a5a6a7a8a9aaabacadaeafb0b1b2b3b4b5b6b7b8b9babbbcbdbebff86551227f06b3434b7046f472e8b7208bbf603130370daf5f28df89b1151d5cc0c1c2c3c4c5c6c7c8c9cacbcccdcecfd0d1d2d3d4d5d6d7d8d9dadbdcdddedf
G7.object 5346534900030200a0a1a2a3a4a5a6a7a8a9aaabacadaeafb0b1b2b3b4b5b6b7b8b9babbbcbdbebff86551227f06b3434b7046f472e8b7208bbf603130370daf5f28df89b1151d5cc0c1c2c3c4c5c6c7c8c9cacbcccdcecfd0d1d2d3d4d5d6d7d8d9dadbdcdddedf88449bb9868b87c51cb322b0b577a8657c7b5a716bfbd4501941e90d04c6f5e539548e900ffb2d25716a418a2ab1338be602c8815255d9186059cc00c88e6a762252a8fb84421f6d29c12c19beef5993203d407143cb5b304547619ea47b4ee91f1ed5140c039c524a505e6766b55804212a63271aa532a04d0f0e0e449cf29da828a6c8ffc0ae9c550e7b60efdd2d0f31ad02b4bf001cc7d71f8f3dad0955a9502f28748e3e2de1c9765393213587f16046fb5ef9b01ec54fd5e0bcc670a39c9c077cbcd74ad8335c76bb89c5328e71418b46c474f42ca8184b05984bcb9e031466fe17d0c7f4283156274fed4757b529e9a2747fb0ffa8f869fffee6d3b507d192cb6c2f58564dd4753152c486b1f512e71d633079f41d873f6d28a73be225de1ed2e5a302a46dcb768e0851d9fca0b063570d993eeb5ffa0ba9ef
G7.len 420
G8.object 5346534900030100a0a1a2a3a4a5a6a7a8a9aaabacadaeafb0b1b2b3b4b5b6b7b8b9babbbcbdbebfc115fa7c11a5df691520efed07846e204f6abeeac2e63d4b7c29017db2941c7e000102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f202122232425262728292a2b2c2d2e2f303132333435363738393a3b3c3d3e3f404142434445464748494a4b4c4d4e4f505152535455565758595a5b5c5d5e5f606162636465666768696a6b6c6d6e6f707172737475767778797a7b7c7d7e7f808182838485868788898a8b8c8d8e8f909192939495969798999a9b9c9d9e9fa0a1a2a3a4a5a6a7a8a9aaabacadaeafb0b1b2b3b4b5b6b7b8b9babbbcbdbebfc0c1c2c3c4c5c6c7c8c9cacbcccdcecfd0d1d2d3d4d5d6d7d8d9dadbdcdddedfe0e1e2e3e4e5e6e7e8e9eaebecedeeeff0f1f2f3f4f5f6f7f8f9fa000102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f202122232425262728292a2b2c2d2e2f308728055147f911206fd7b8c50e3920e3fc5b51470c7f7f30938c357e8ee67108
G8.len 404
G9.PRK 8dcaa3c5075c39d7951948c3dfcd807f9a3b9738d263846e7443337f2e316d03
G9.name 0c6bd4fa97fecf76e4e7f13244401a3b1fd94adb0f09871ac7404733bdf7e6c5
G10.name 793816da5bfd2537f747497b8c38a150624c0ae0ed7f20b04a2b600af4fc90dd
G10.body 010c2b8b99e8af24c40cc976fcd23722d4
G10.tag-passes true
G10.name-matches false
G11.object 7374726174612066696c6573797374656d20636f6e66696775726174696f6e0a666f726d617420330a656e6372797074696f6e206165732d3235362d67636d0a636f6d7072657373696f6e206465666c6174650a6d61782d6368756e6b20313034383537360a696420613061316132613361346135613661376138613961616162616361646165616662306231623262336234623562366237623862396261626262636264626562660a636865636b20613830343864393431393466326132303835643463616166356333393133666565346535666363373263353534626634326438306638396537633635626361310a
G11.check a8048d94194f2a2085d4caaf5c3913fee4e5fcc72c554bf42d80f89e7c65bca1
G11.sha256 560f6ec1bbe07a58e386f35acedc57769c3c2d93d1aec4eccb8cda982a868950
G11.len 241
G12.object 7374726174612066696c6573797374656d20636f6e66696775726174696f6e0a666f726d617420330a656e6372797074696f6e206e6f6e650a636f6d7072657373696f6e206465666c6174650a6d61782d6368756e6b20313034383537360a696420613061316132613361346135613661376138613961616162616361646165616662306231623262336234623562366237623862396261626262636264626562660a636865636b20303763313633353766663230363564383632373334663065653033363439383866623435373334373331623936353564356332616163363539386536343833330a
G12.check 07c16357ff2065d862734f0ee0364988fb45734731b9655d5c2aac6598e64833
G12.sha256 122034bdd108fa6d0b8e25263df7f87133133f6607ee13efcc6df9da4ae0f704
G12.len 234
G13.Z1 010600f9ff737472617461
G13.Z2 000300fcff737472010300fcff617461
G13.Z1.plain-body 0200000006010600f9ff737472617461
G13.Z2.plain-body 0200000006000300fcff737472010300fcff617461
G14.Z3 edcf438210000000c0cdb6b9d9b66ddbb66dd766dbb66ddbb66d5ba78e7d62e60713102c788890a14287091b2e7c8488912247891a2d7a8c98b162c7891b2f7e828489120726499a2c798a94a952a7499b2e7d868c993267c99a2d7b8e9cb972e7c99b2f7f8182850a17295aac788992a54a97295bae7c858a952a57a95aad7a8d9ab56ad7a95baf7e83868d1a3769daac798b96ad5ab769dbae7d878e9d3a77e9daad7b8f9ebd7af7e9dbafff808183060f193a2c68f88891a3468f193b6efc848993264f993a6dfa8c99b366cf993b6ffe82858b162f59ba6cf98a95ab56af59bb6efd868d9b366fd9ba6dfb8e9dbb76efd9bb6fff8183870e1f397aecf88993a74e9f397beefc858b972e5fb97aedfa8d9bb76edfb97beffe83878f1e3f79faecf98b97af5ebf79fbeefd878f9f3e7ff9faedfb8f9fbf7efff91ba0aeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaeaefebffe0f
G14.data.name f5b7ac01d983728967abcf05f337921040a06ec7bf3abf73a7fcabb1025e513a
G15.Z0 010000ffff
G15.plain-body 0200000000010000ffff
```

`G10.tag-passes` and `G10.name-matches` say that the body passes the tag, and that the
name computed again does not match. An encrypted body of the empty `P0` is the version byte and the tag.

`SealFsinfo` draws its own `r`, so G7 is tested with `OpenFsinfo`. strata's tests of
the golden vectors also pass in a build with the `purego` tag, which selects Go's
generic AES and GCM code. CI runs that build in the `test` job of `ci.yml`, after the race
run, with `go test -tags purego ./internal/seal`. The tests of the primitives run in both
builds.

**How strata is compared with each value.** `internal/seal` gives nobody a derived key, and
has no hook for a test that would. A test derives each value itself, with Go's `crypto/hkdf`,
`crypto/hmac`, `crypto/aes` and `crypto/cipher`, and compares it with its line above. It
then compares strata by effect:

| Values | What shows that strata computes the same |
|---|---|
| `G1.PRK`, `G1.checkKey` and G2 | `UnlockKeyed` accepts `G2.object` with `K` |
| the four `G1.nameKey` values | the names of G4 and G5 |
| `G1.bodyKey`, and each `A` and `blockKey` | the bodies of G4, and the tags and digests of G5 |
| `G1.fsinfoKey`, `G7.msgKey` and `G7.AD` | `OpenFsinfo` opens `G7.object` |
| `G9.PRK` and `G9.name` | the name of `P1` as `data`, from a sealer for `id2`. The test computes the `check` of that configuration object |
| G10 | `Open` refuses the body with `ErrCorrupt`. The test shows with its own GCM that the tag passes |
| G11 and G12 | `UnlockKeyed` accepts `G11.object` with `K`, and `UnlockPlain` accepts `G12.object` |
| `G1.textKey`, and each `A3`, `s` and `blockKey` of G13 and G14, once they are computed | `Open` opens the bodies. That does not show `textKey` and `s`, since a reader does not compute `s` (ADR 0073 §4). So the test also takes a body of version 3 that `Seal` made, opens it with keys of its own, and computes its `s` from the text inside |
| G15 | `Open` refuses both bodies with `ErrCorrupt`. The test shows with its own GCM that the tag of the encrypted one passes |

Each value in the left column is an input of the result in the right column. So a wrong one
gives a wrong result.

**The properties that tests show:**

1. **Round trip.** Each kind, in both modes, at lengths 0, 1, 15, 16, 17 and the limit.
   One byte above the limit is refused.
2. **The same bytes again.** Two sealers made from one configuration object and key
   give equal names, and equal bodies in versions 0 and 1. A compressed body from either opens in the other to
   the same plaintext. No test compares two compressed bodies that `Seal` made.
3. **Tampering.** A change of any one bit of a body, of `fsinfo` or of `strata-config`
   is refused. So is a body that is cut or made longer. A body of version 2 is the one
   exception: deflate ignores some bits. There, a change is refused or gives the same plaintext
   (ADR 0073 §16, property 13).
4. **The second check of a fetch.** Two bodies are refused at step 3 of §3, after their tags have
   passed: G10 as version 1, and the encrypted body of G15 as version 3. These are the most important tests
   of the fetch, since no other test reaches that step with a good tag.
5. **Swaps.** A body under another name is refused. So is a body opened as another
   kind. `Open` refuses the name of 32 zero bytes.
6. **Kinds.** One plaintext sealed as four kinds gives four names and four keys in
   encrypted mode.
7. **Filesystems.** One key and two ids share no name and no body.
8. **The key comes first.** A wrong key, a missing key, and a key for a plain filesystem
   are refused at `UnlockKeyed` or `UnlockPlain`. The recorded calls show one read, of
   `strata-config`, and no other request. That holds for a bucket with `root` in it
   too.
9. **§9's steps and tables.** Every row of each table, and every column of step 4's and
   of `strata create`'s, over a store that records its calls. A test shows the result,
   the error's identity, no request of a later step, and no `Put`, `PutIfMatch` or
   `Delete` in a refusal. The buckets include these, each with and without `root`: a
   `strata-config` with one byte altered; one swapped in from another filesystem; and
   one swapped in together with its `fsinfo`. Each listing asks for no more keys than
   §9 allows, and a foreign key is quoted in the error.
10. **Downgrade and substitution.** Every row of §7's table. A row that nothing stops is
    pinned as known behaviour: the test shows that the mount succeeds.
11. **No plaintext.** A filesystem is written with marked file contents, names and link
    targets. No object key, body, request URL or request header holds a marked string,
    its SHA-256, or its hex. The SHA-256 of the plaintext of every block, metadata
    included, is absent from the bucket.
12. **Key material.** The `orderKey` of a plain filesystem is public, and is not meant here.
    No print of a `Key` or of an encrypted sealer shows a byte of `K`, of a key of G1, or
    of `orderKey`, which is K1 of ADR 0066 §12 for the same `K` and `id`:
    - **The prints:** `fmt` with every verb from `!` to `~`, `%p`, `%w` and `%T` included.
      Each is tried with no flag and with `+`, `#`, a space, `0`, `-`, ` #` and `+#`. JSON,
      and `slog`'s text and JSON handlers.
    - **The values:** the pointer; the dereferenced value, which for a sealer is reached
      through `reflect`; a struct with a sealer, a `*Key`, a `Key` or a dereferenced
      sealer in an unexported field; a pointer to each such struct; a struct inside a
      struct; and a slice and a map of them, alone and in an unexported field.
    - **What is searched for:** the raw bytes, hex in both cases, and lists of the bytes in
      each form that the verb gives, decimal, octal, binary and hex included. A control
      shows that the search finds a key in a struct that holds it bare.
    - No error shows one either, and nor do logs at the debug level.
    - **The walk** shows §8's rule directly. It starts from a `*Key`, a `Key`, an encrypted
      sealer and a dereferenced one, and follows every field and pointer by `reflect`. No
      array, slice or string of bytes that it reaches without calling a function holds the
      first bytes of `K`, `PRK`, a key of G1 or K1. So no receiver of the two types can carry
      key bytes into a panic's traceback. Controls show that the walk finds a bare key, and
      that it stops at a function.
    - **What stays with review:** that no other function takes key material by value, where
      a traceback could print it. A test from outside the package cannot make strata's
      functions that take key material panic.
13. **Nil, zero and spent keys.** `NewKeyedConfig` and `UnlockKeyed` refuse an untyped
    `nil`, a typed nil, `(*Key)(nil)`, and `new(Key)` with `ErrNoKey`, and so does
    `Destroy`. After `Destroy`, both return `ErrKeySpent`. Each of these errors comes also
    when the object is damaged or `maxChunk` is out of range. A second `Destroy` returns
    an error that matches `fsm.ErrIllegal`. `Destroy` through a copy spends the original.
    A `Destroy` beside calls of both functions gives each a full result or `ErrKeySpent`.
14. **The invariant, checked as it runs.** A test sealer records each `blockKey` and
    `msgKey` with the text that it encrypts and the associated data, through a whole
    filesystem's workload. No key is used with two different pairs. The workload has blocks of versions 1
    and 3, and blocks that two compressors store differently.
15. **A changed buffer.** A buffer that is changed after `Seal` returns does not change
    the body. A test that changes it while `Seal` runs would be a data race, so only
    review shows that `Seal` reads the buffer once.
16. **`fsinfo`.** Many sealings of one payload give different values of `r` and
    different objects, and each opens. Each field of the header is changed in turn,
    and the error is the one that the reader's order of §5 gives. An object one byte
    below each least length is refused. An `fsinfo` of the same key and `id`, under
    another configuration object, is refused.
17. **The configuration object.** Each form that is not canonical is refused as damaged:
    a leading zero, upper-case hex, CRLF, a missing or an extra line feed, a repeated
    or a reordered line, 1,025 bytes, a `max-chunk` out of range or above the cap of a
    plain object, and a format of 11 digits. `format 0` and `format 4` followed by a
    valid object are refused as another format, named, and the error says that the
    object may have been altered.
18. **The key file.** Each row of §8's table, and each bit of group and others. A
    symbolic link, and a FIFO that must not block. Files of 0, 31 and 33 bytes. 31
    printable characters and a line feed are refused by `strata create`. A mount does
    not judge the content.
19. **`--generate-key`.** `F` is created with one exclusive open. A file at `F`, and a
    symbolic link at `F` whose target does not exist, are refused, and nothing is
    written to the target. `F` has mode 0600 under a loose umask. The key file is
    synced before the `PutIfMatch` of `strata-config`. A bucket that `strata create`
    refuses leaves no key file.
20. **`--resume`.** A `strata-config` already in the bucket is refused without
    `--resume`, and the error says that it may have been copied. With `--resume`, a
    creation finishes. A `strata-config` planted from another filesystem, made with the
    same key file or with another, is refused without `--resume`. With `--resume` and
    an empty bucket, `strata create` refuses.
21. **A running mount.** An `fsinfo` whose epoch is below the one the mount holds is
    refused, read-only and writable. The read-only refresh opens `fsinfo` through
    `OpenFsinfo`.
22. **Read limits.** Each fetch passes `MaxBody` of its kind to `store.WithMaxBytes`.
23. **`policy.OpenFilesystem`** over every input.
24. **FIPS 140-only.** The test binary runs itself again under `GODEBUG=fips140=only`.
    There, `NewKeyedConfig`, and `UnlockKeyed` with the right key, return an error that
    matches no exported one. The other refusals of `UnlockKeyed` are as in §10's table, and
    plain mode works. The `purego` build leaves this test out, since Go stops a `purego`
    program that starts under that setting.

**Which tests have properties 9, 10 and 18 to 21.** ADR 0067 §13 names the tests by number:

| Property | Where |
|---|---|
| 9, the mount's steps and tables | Tests 21 and 37, in `internal/volume` |
| 9, the table of `strata create` | Test 16, in `internal/volume`, over a store that records its calls. Test 33 shows through the command that a refusal has status 1, writes nothing and leaves no key file |
| 10 | Test 33, in `cmd/strata`, for each row that a new mount or `strata create` meets. A moved body is property 5. What a running mount does is in tests 22 and 25 |
| 18 to 20 | Tests 33 and 45, in `cmd/strata`. That a mount does not judge the content is shown on the function that reads the file |
| 21 | Tests 25 and 26, in `internal/volume`. It is no property of a command |

**What only review can show:** that no code derives a key by another route; that no
code seals under a name it was given; that `Seal` reads `plaintext` once, and names and
encrypts its own copy; that every path to a block goes through `UnlockPlain` or
`UnlockKeyed`; and that no function takes key material by value.

Property 12 shows that `Key` and the struct of the encrypted sealer reach key material
only through their function field (§8), for the values that a test can make. The walk looks
for the bytes of a key. So review still checks that neither struct holds key material in
another form outside that field, such as the round keys of an AES object.

### 15. Documents

- **`docs/DESIGN.md`** §3 holds the normative names, bodies, envelope and configuration
  object. §13 says what encryption does and does not hide. §16 gains this ADR's row.
  §15 does not change (§12).
- **The README** is written by ADR 0069, at the cutover: `strata create` and
  `--resume`, the key file, the backup of the key file and of `strata-config` (R5),
  and the limits of §11.
- **`CHANGES`** gains no line now, since no user can see any of this before the
  cutover (ADR 0061 §12).
- **`docs/tla/`** does not change. None of the four protocols of ADR 0013 §1 changes
  here. That section gives the verification of chunks to Go tests, as §14 does here.
  Creation is in `CommitProtocol` today, and is ADR 0067's in format 3.

## Assumptions

Each is my judgement. The owner's decisions are in *Context*. Some points were put to
the owner, and each of them says how and when the owner settled it. None is still open.

1. **Each kind has its own name key, and the kind is in the key of a body** (§3).
   This changes D5, which names one name key, and puts the kind in the associated data.
   The owner accepted the change on 2026-12-18 (*Context*, D5). §4's case 2 says why
   D5's form alone is not safe, and the security review found no break in that
   reasoning. The cost is that one plaintext stored as two kinds is stored twice, which
   plain mode does too when the prefixes differ.
2. **`id` is the HKDF salt, and is 32 random bytes** (§2). The price is that
   `strata-config` becomes as necessary as the key file. The `fsinfo` header holds `id`
   again to soften that. The owner's decision R5 settles it: the operator keeps both.
3. **The label texts, and `A` as both info and associated data** (§2, §3).
4. **The configuration object's key, its text format and its limit of 1,024 bytes**
   (§6). Text lets an administrator read it. Encoding it again removes what is usually
   unsafe about parsing text.
5. **The check covers the whole object, and not only the key** (§6).
6. **`max-chunk` is in the configuration object** (§6), with the range that
   `--chunk-size` has today. ADR 0064 may lower the upper end before the release. The
   cap on a plain object is the owner's decision R3, and its value is ADR 0064's.
7. **`fsinfo` carries a digest in plain mode** (§5). Nothing asked for it. Without it,
   damage to the one object that has no name would go unseen.
8. **`fsinfo` is sealed under a key derived for each sealing** (§5). This is the
   owner's decision R1, which replaced my proposal of a random 96-bit nonce. What is
   still mine: the place of `r` in the envelope, the least length of 120 bytes, and
   G7's `r`.
9. **`--generate-key` is a flag of its own** (§8). D8 does not say who makes the key
   file. The session asked: "Do you accept Assumptions 9 and 12 of ADR 0062 as
   written?" The owner answered on 2026-12-22: "Accept both".
10. **A key file owned by root is accepted**, beside one owned by strata's own user
    (§8). Root can read every file anyway.
11. **`strata create` refuses a key of text** (§8): bytes that are each printable, a
    tab, a line feed or a carriage return. The security review asked for the last
    three.
12. **strata does not delete an unfinished `strata-config`** (§9). The operator deletes
    it with another tool. ADR 0061 §3 allows no `Delete` on a key of format 3. R2 adds
    `--resume`, and leaves this point as it was. The owner accepted it on 2026-12-22,
    with Assumption 9.
13. **A plain filesystem mounts with no flag** (§7). The owner's decision R6 settles it.
14. **The flash cache holds the bucket's bytes** (§11). The owner's decision R7 settles
    it. It costs one decryption for each hit.
15. **Nothing is padded** (§11). The owner's decision R8 settles it.
16. **The key gate is a policy, and the key file's checks are not** (§10).
17. ***N* = 2^40** in §4's bounds. It is derived and not measured.
18. **`root` is looked for once the key is accepted, or when `strata-config` is missing**
    (§9). The owner's decision puts the configuration object and the key first. ADR 0061
    §5 refuses a bucket that holds `root` "whatever else it holds", and no such bucket
    mounts. But the refusal names format 2 only if the configuration object and the key
    were not refused first. The look costs one small request at each mount.
19. **The status.** This ADR was Proposed, unlike ADR 0061, because the construction
    is mine and D14 asks for a reading before it is settled. The owner accepted it on
    2026-12-21, after that reading.
20. **A mount that finds no `fsinfo` lists the bucket** (§9), only to make its refusal
    exact. Beside foreign objects it names one of them, and does not advise
    `strata create`, which refuses such a bucket too. ADR 0067 may refine the listing.
21. **The bounds of a listing** (§9): one key under each of `b/` and `m/`, and two of
    the whole bucket. The security review asked for bounds, and the numbers are mine.
22. **The life of a `Key`** (§8, §10). An explicit `Destroy`, called by `cmd/strata`,
    a lock held across each use, and a machine of two states. The review asked that a
    cleared key be spent, and left the means open.
23. **The names of the interface** (§13): `NewPlainConfig`, `NewKeyedConfig`,
    `UnlockPlain`, `UnlockKeyed`, `ReadUnverifiedConfig`, `UnverifiedConfig`,
    `ErrNoKey`, `ErrKeySpent`, and `Seal`'s parameter `want`. The review asked for the
    split, the distinct type and the comparison.
24. **`--resume` refuses an empty bucket, and `--generate-key` with `--resume` is an
    error of the command line** (§9). R2 does not say what `--resume` does where there
    is nothing to resume.
25. **The key file stays if the write of `strata-config` fails** (§8). A second run
    then uses it.
26. **`format 0` is a number, refused as another format** (§6). The review asked only
    that the ADR say which.
27. **The text of `ErrKeyNotUsed`** (§10). The review asked what it must say, and the
    words are mine.
28. **A wrong argument is not damage** (§13, invariant 11). `Open` could give
    `ErrCorrupt` for an invalid kind or the zero name. But the block layer marks a block
    as damaged on that error, and here there is no block that could be damaged.
29. **`ErrOtherConfig`** (§5, §13), its name and its text. §9 asks for the reason, and the
    text of an error is not an interface. A damaged header gives the same error as an
    `fsinfo` of another filesystem, since step 3 of §5 cannot tell them apart. The text
    says so.
30. **The form and the text of `UnknownFormatError`** (§13), and that one text serves both
    objects. The same is true of both: the format is read before anything is verified.
31. **`Kind.Valid`, `ConfigObjectKey` and `MaxConfigObject` are exported** (§13). The block
    layer refuses an invalid kind itself, and the code of ADR 0067 reads the object. The
    value for an invalid kind fails closed: no prefix, and no byte to read.
32. **`OpenFsinfo` copies the payload in plain mode** (§13, invariant 13). A slice of the
    object would have spare capacity over the digest. `fsinfo` is small and is opened
    seldom, so the copy costs nothing that matters.
33. **The texts of `ErrCorrupt` and `ErrConfigDamaged`, and the fixed texts of the two
    sealers** (§13).
34. **Key material is behind a function, and not behind more pointers** (§8). The session
    measured both, and both were clean in every form that it tried. I chose the one whose
    reason needs no count. The plain sealer keeps its form, since it holds no secret.
35. **The key is judged before the object and before `maxChunk`** (§10). Invariant 10 and
    §10's "whatever key was given" did not agree. A spent key is a fault in strata, and an
    error about the bucket would hide it. The lock is held from that check, so the order
    does not depend on when a `Destroy` runs.
36. **No hook for tests** (§14). A hook that returns a derived key would be a way out for
    key material. The results that depend on each key are compared instead.
37. **The zero `Key` is no key** (§10, §13). Go cannot stop a caller from making one. The
    error is the one for a nil `*Key`, and `Destroy` returns it too, so that a mistake is
    seen.
38. **The text `key`, the texts of `ErrNoKey` and `ErrKeySpent`, and that a `Key` prints the
    same live or spent** (§13). A print that read the state would need the lock.
39. **`cmd/strata` logs a failed `Destroy`** (§10). ADR 0014 §9 gives the log to the owner
    of the machine. `internal/seal` has no logger, and `cmd/strata` decides when the key
    ends.
40. **The trial of AES-256-GCM** (§10): that it exists, that it comes last, and that its key
    is 32 zero bytes. It comes last so that a damaged object or a wrong key is still named
    as such. No key of §2 is used for it, since each has one use.
41. **The published vectors, the `purego` run and the FIPS test come with the encrypted
    sealer** (§14, ADR 0063 §16). §14 asked for the first two and named no pull request. Which
    test cases, and the step in the `test` job, are my choice. The step has no race
    detector, because the race run before it covers the same Go code of strata.
42. **`NewKey` does not judge or clear its argument** (§13). §8 gives the judgement of the
    content to `strata create`. The buffer belongs to the code that read the key file, so
    that code clears it. That is an effort, as for `K`.
43. **The words of KF1 to KF12, and that their status is 1** (§8). ADR 0049 §4 gives 2 only to a
    command line that is refused without a look at anything else.
44. **The mode is set on the open file, and that file is judged before a byte is written** (§8).
    Until then, §8 asked only for the mode 0600. On a file system without modes, such as exFAT, strata
    would otherwise make a filesystem whose key file no later run accepts. That such a file system
    ignores the mode is from memory, and was not measured.
45. **What strata removes** (§8): only a file that is still its own. A moment stays between the
    comparison and the removal. Someone who can use it can write in that directory already.
46. **strata refuses every key file on a system that does not say who owns it** (§8). strata is
    built and tested for Linux and macOS.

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
- **`fsinfo` under a random 96-bit nonce and `fsinfoKey`**, as D5 first said, with
  `cipher.NewGCMWithRandomNonce`. It needs no derivation, and is 20 bytes shorter.
  After *q* sealings, a nonce repeats with a chance of at most *q*² / 2^97: 2^-57 after
  2^20 sealings, and 2^-33 after 2^32. NIST SP 800-38D and Go's documentation limit
  random nonces to 2^32 messages for each key. strata would not count sealings, and a
  filesystem at 50 consistency points each second passes 2^32 in 2.7 years. A repeat
  would show R the XOR of two payloads, and would let W forge an `fsinfo`. The owner
  chose the derived key instead (R1).
- **A nil `*Key` for a plain filesystem**, in one `NewConfig` and one `Unlock`. The
  operator's explicit choice (D8) would become one pointer, and a key lost on the way
  would open the filesystem as plain. The security review found this.
- **Key material behind one more pointer, or two.** With one more, a struct that held a
  dereferenced sealer in an unexported field still showed a key. With two, nothing that was
  tried did. It is safe only while `fmt` follows no more pointers than it does today (§8).
- **An exported or internal function that returns the derived keys, for tests.** Every
  golden value could then be compared directly. It would also be the one function that
  hands out key material (§14).
- **`strata create` finishes an unfinished `strata-config` without being asked.** A
  `strata-config` that W copied from another filesystem would then be finished too. The
  owner chose `--resume` (R2).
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
- Every operator keeps a copy of `strata-config`. An operator of an encrypted
  filesystem also keeps the key file (R5).
- A running mount refuses an older `fsinfo`. A new mount cannot tell an older one from
  the current one (R4).
- Whoever loses the key file loses the data. Whoever leaks it must make a new
  filesystem and copy, and the old bucket stays readable to anyone who saved it.
- Encryption cannot be added to an existing filesystem, or removed.
- strata in encrypted mode does not run under `GODEBUG=fips140=only`, where Go refuses
  `cipher.NewGCM` with a nonce that the caller gives. `NewKeyedConfig` and `UnlockKeyed`
  refuse there (§10), so nothing is written. Go calls that setting a testing
  aid. strata makes no claim of FIPS compliance.
- Without the key, `strata verify` can check little of an encrypted bucket (ADR 0070).
- Hard to change later: every label, the construction, the configuration object and
  the envelope. Each is a new format, and so a copy for every user.

## What this does not decide

- **The sequence of creation and of a mount**, and what `strata create` does with a
  bucket that holds `strata-config` and blocks but no `fsinfo`. ADR 0067.
- **What `strata create` does on a store without conditional writes.** ADR 0067. The
  configuration object is never written over.
- **The payload of `fsinfo`**, and how a later release adds to it. ADR 0067. The envelope
  does not depend on the answer. The limit on the size of the whole object is in §5.
- **Versioned buckets**, refused or advised against. ADR 0063 and the owner.
- **The package, and the block layer around the sealer.** ADR 0063.
- **`info` and `verify` without the key.** ADR 0070.
- **How a running mount compares epochs** (R4). ADR 0067.
- **The value of the cap on a plain `max-chunk`** (R3). ADR 0064, before a release can
  write format 3 (§6).
- **The README's text.** ADR 0069.
- **A tool that rebuilds `strata-config`** from `fsinfo` and the key file.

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
  of the original. (*Alternatives considered*)
- Go 1.24, package `crypto/hkdf`: <https://pkg.go.dev/crypto/hkdf@go1.24.0>, and Go's
  `api/go1.24.txt`, read in the installed release 1.27.4. `Extract` and `Expand`, and
  that `Extract` is for several expands of one key. (§2)
- Go 1.24, package `crypto/cipher`: <https://pkg.go.dev/crypto/cipher@go1.24.0>, and
  `src/crypto/cipher/gcm.go`, read in the installed release 1.27.4.
  - `NewGCMWithRandomNonce`: a random 96-bit nonce "is prepended to the ciphertext by
    Seal", and "A given key MUST NOT be used to encrypt more than 2^32 messages".
    (*Alternatives considered*)
  - `NewGCM` returns an error in FIPS 140-only mode.
  - "In general, the GHASH operation performed by this implementation of GCM is not
    constant-time."
  - `AEAD.Seal`: "The nonce must be NonceSize() bytes long and unique for all time, for
    a given key." §3 repeats a nonce only with equal inputs, which §4 argues is safe.
- Go, *FIPS 140-3 Compliance*: <https://go.dev/doc/security/fips140>. `fips140=only` "is
  not intended to be used in production". (*Consequences*)
- Go 1.27.4, read in the installed release on 2026-12-22:
  - `src/fmt/print.go`. `printValue` follows a pointer at depth 0 only. `badVerb` prints a
    value again from depth 0, and no method is called while it runs. `fmtPointer` prints a
    function as an address. (§8)
  - `src/log/slog/value.go`. `Value.Resolve` recovers from a panic of `LogValue`, and gives
    an error that begins with "LogValue panicked". (§13)
  - `src/crypto/internal/fips140/fips140.go`. "FIPS 140-3 mode is incompatible with the
    purego build tag". (§14)
- The session's measurements of 2026-12-22 with Go 1.27.4 on darwin/arm64, as the session
  gave them: what each form of a `Key` and of a sealer prints, and that `cipher.NewGCM`
  alone fails under `fips140=only`. (§8, §10)
- The session's measurement of a panic's traceback with Go 1.27.4, as the session gave it.
  An array of bytes as an argument shows its first 10 bytes, one by one. A slice shows its
  address, length and capacity. The frame of an inlined function shows no arguments, so a
  test that made `Format` panic passed even with `K` as a direct field of `Key`. (§8, §14)
- D. McGrew and J. Viega, *The Galois/Counter Mode of Operation (GCM)*, as submitted to
  NIST, Appendix B. **Secondhand.** I could not decode the PDF. The session gave the three
  test cases, and says that it checked them against OpenSSL. (§14)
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
- The Open Group, *POSIX.1-2024*, `open`:
  <https://pubs.opengroup.org/onlinepubs/9799919799/functions/open.html>, fetched on
  2026-12-21. "If O_EXCL and O_CREAT are set, and path names a symbolic link, open()
  shall fail … regardless of the contents of the symbolic link." `O_NOCTTY` keeps a
  terminal from becoming the controlling terminal. The mode is ANDed with the
  complement of the umask, so a loose umask cannot widen 0600. (§8, §14)
- From recall and not checked: that GCM does not commit to its key; the forgery bound
  of §4; how two tags over one ciphertext reveal GCM's authentication key; that
  PBKDF2 is the only password hash in Go's standard library; that Go's crypto packages
  select their generic code under the `purego` build tag; and that a Go traceback
  prints only the address of a pointer argument.
- The security review of 2026-12-21, as the session gave it: its verdict, findings 2
  to 5 and its suggestions. (*Context*, §3, §4, §6 to §14)

In this repository: ADRs 0001, 0018, 0039, 0045, 0051 and 0061; `docs/DESIGN.md`;
`internal/store/store.go`, `internal/store/limit.go`, `internal/policy/policy.go` and
`cmd/strata/main.go`, at `358a371`. Of three ADRs, only the parts that this ADR relies
on were read, at `e5ede59`: ADR 0013 §1, ADR 0022 §1 to §4, and ADR 0040 §1 and §2.
