# 0073. A block is compressed before it is encrypted, and each body says how it is stored

**Status:** Accepted, for the owner's three choices of 2026-12-24 and five decisions of 2026-12-25
(*Context*). The encryption of compressed blocks (§4) still waits for a security review of its own.
The owner's decision to keep §4 does not replace that review. No code that compresses a block is written before it.
This ADR is on `main` since 2026-12-25 (#289), before that review, by the owner's decision of that day
(*Context*). By the owner's decisions of 2026-12-29 the first byte of a body is its block version. It comes before
the review, with nothing compressed (*Context*, §18).
**v0.3 compresses nothing.** The owner decided on 2026-12-29 that compression moves to the next release (*Context*). §19 says what v0.3 does, and what
it keeps open. v0.3 has the block versions 0 and 1 of §3. All that this ADR says of versions 2 and 3 is for the next release. So are the defaults and
the warning of §6, and §8, §9 and §12.
**Date:** 2026-12-24
**Revised:** 2026-12-25 — for the owner's decisions of that day, and for ADRs 0066 and 0067, which came
after the first text. §7 is new: another method comes with a new level, and not with a new word. §5
says when a form that strata does not know is newer and when it is damage. §6 and §14 say how
`internal/volume` takes the choice. §8 settles `dirent`. §15, §16 and §18 follow. §4 did not change.
This ADR lands after ADRs 0066 and 0067.
After a review of the same day: a block keeps its form only until equal content is stored again (§7), so a
replacement is safe only among forms that every reader knows (§11). A later form obeys a third rule (§3, §5).
§14 says how a test makes a `compressor`. §18 has the new V3 and V4. The owner confirmed what the word in
`strata-config` means and that an unknown word is damage (*Context*, §7).
**Clarified:** 2026-12-25, after part C1 — the *Status* and *Context* record the owner's decision to merge this
design before the security review of §4. §18 says that C1 is on `main`. No rule and no byte changed.
**Revised:** 2026-12-29 — for the owner's decision of that day (*Context*). §18 cuts part C2 into C2a, the form byte with
nothing compressed, and C2b, form 1. C2a comes before the security review of §4. It takes with it what the block layer does
with a form that strata does not know, which was in C3. §18 says what C2a holds, what a filesystem from that time is, and
what must hold before the tag of v0.3. §3 says what the byte can still convey. No layout and no byte of a finished format 3
changed.
**Revised:** 2026-12-29 — with the review of part C2a. The error for a form that strata does not know has a type, `*seal.FormError`, and
the log of a mount names the form in an attribute of its own (§5, §14). Property 28 and Assumption 30 are new. No status changed, and
no text of an error.
**Revised:** 2026-12-29 — for a second decision of the owner on that day (*Context*). The first byte of a body is the **block version**,
and no longer a form byte. One number describes the whole layout: 0 is a regular block and 1 is an encrypted block. Compressed blocks take
2 and 3 (§3). The byte of an encrypted block changes from 0 to 1. The length of a body, each key, label, nonce and associated data of an
encrypted block stay as they are. The error is now `*seal.BlockVersionError`, and the attribute is `block_version`. The notes above say
*form*, since they describe the text of their time. Form 0 was what versions 0 and 1 are now, and form 1 was what versions 2 and 3 are.
After a review of the same day: the question of §4 to the security review no longer offers a version byte in the associated data alone, which
is not safe. §14 says which text of damage applies when two are true, and §18 names one more file.
**Revised:** 2026-12-29 — for the owner's decision of that day that compression leaves v0.3 (*Context*). §19 is new. Level 1 defines the block
versions 0 and 1, and no longer 0 to 3 (§3). The review of §4, C2b and C3 come with the next release, and no longer before the tag of v0.3 (§18). The
audit before the release answers a smaller question, on the first byte alone (§4). Assumptions 40 to 47 are new, and 38 is replaced. No byte that the
code writes changed.
**Issue:** #278; with #15

## Context

**What forced a decision now.** Bucket format 3 is not released, so its bytes can still change.
ADR 0062 §12 said that nothing is compressed in format 3. To add compression after the release
would need another format, and every user would copy their files again (ADR 0061 §5).

**The owner's decisions.** On 2026-12-23 the owner decided that v0.3 compresses, and that an
encrypted filesystem may do so too: "Allow it, chosen at creation with a clear warning". On
2026-12-24 the owner answered "Accept all three" to these recommendations:

1. **The compressor** is deflate from Go's standard library. Each block records how it is
   stored, so that zstd can be added later.
2. **The default** is on without encryption. With encryption it is off, unless it is asked for
   at creation.
3. **The warning** of §6, shown before anything is created.

On 2026-12-25 the session put three details of the first text to the owner:

1. **The key of a compressed block also depends on its stored bytes** (§4). For these blocks it
   changes D5 of ADR 0062. The owner first asked: "Could we pin and freeze the compression algorithm so
   that the compression would be a bijective function." The session compared the two ways, and
   recommended §4. The answer: "Keep it".
2. **How a later method arrives.** The session first described the text of 2026-12-24, which was from
   before the levels of ADR 0067. A new method was a new word in `strata-config`, and an older release
   refused the whole filesystem. The answer to this detail and the next was "Accept both". Then the session
   saw that ADR 0067 has another way. It put both ways to the owner, and recommended that of ADR 0067.
   The answer: "Raise the level". It replaces the first answer (§7). That a later method needs no new
   format number holds in both.
3. **An encrypted filesystem compresses only `data`** (§8). The answer: "Accept both".

Later on 2026-12-25 the session put two readings of §7 to the owner. The answer to the two was "Confirm both":

1. **The word in `strata-config` says whether a filesystem compresses, and not how.** Without compression it stays
   so, whatever its level. With compression it can use any method that its level allows. The warning of an encrypted
   filesystem then covers later methods as well.
2. **An unknown word is reported as a damaged `strata-config`**, with the advice to restore it from the copy. The session
   named the risk: the advice misleads if a later release ever breaks the rule that it writes no new word.

On the same day the session asked the owner: "May I merge the compression design before its security review, marked as
not yet reviewed?" The answer: "Merge the design". It covers the merge of this text and nothing more. The review of §4 is
still open.

On 2026-12-29 the new backend was ready to be put behind the commands, and no body had its first byte yet. That byte was in
part C2, which waited for the review of §4. The session asked the owner how to go on. It recommended the first way, A:
the byte now, with nothing compressed, and the review of §4, the compressed blocks and the rest before the tag of v0.3. The answer:
"Byte is plenty, I guess. It can also convey other things if needed. A."

- **"A."** decides the order. §18 cuts C2 into C2a and C2b for it.
- **"It can also convey other things if needed"** agrees with §3. The free values can say anything about how a body holds its
  plaintext, and a release refuses each one that it does not know.

Later on 2026-12-29 the owner wrote about this byte: "I'm thinking about the first byte. That could simply be "block version". At the
start there would only be two versions, regular and encrypted block. In the future it would be trivial to introduce new block types without
breaking the old data if needed." The session proposed these four points, and the owner answered "Yes, change it":

1. 0 is a regular block, and 1 is an encrypted block. One number describes the whole layout of a block.
2. Compressed blocks, compressed and encrypted blocks, and a new method of encryption take the next numbers. At the start only 0 and 1
   exist.
3. `strata-config` decides which versions are allowed, and never the byte itself. An encrypted filesystem refuses a regular block. No key
   protects the byte, so whoever can write the bucket can change it.
4. Older releases do not know new block versions. The level of the filesystem covers that.

**Later on 2026-12-29 the scope of v0.3 was cut.** The session asked: "Move compression, reading ahead and the flash cache to the next release?" The
owner answered: "Yes, move them". Before that, the owner had been told three things:

1. v0.3 creates every new filesystem without compression, and refuses `--compression deflate` with a clear message.
2. Whether a filesystem that v0.3 made can switch compression on later is decided in the next release.
3. The question whether the block version may stay outside the encryption is answered in the audit before the release.

This replaces the decision of 2026-12-23 that v0.3 compresses, and the part of "A." by which the review of §4 and the compressed blocks come before the
tag of v0.3. The owner's other decisions above are about compression as it will be. They stand, but for one: point 2 opens again what was confirmed
on 2026-12-25, that a filesystem without compression stays so. The next release settles it (§19).

The owner expects that most users encrypt, and that they store large files, such as videos and
other big data files. The owner's decision R8 of ADR 0062 stands: nothing is padded.

**What the measurements show.** The session measured them on 2026-12-23, with Go 1.27.4 on one core
of an Apple M5 Pro. Each set has 48 MiB, in chunks of 1 MiB, at level 1:

| Data | Size after | Compress, MiB/s | Expand, MiB/s |
|---|---|---|---|
| Go source, as a tar file | 20.9% | 443 | 468 |
| FASTQ | 33.9% | 355 | 306 |
| float64, rounded to 3 decimals | 35.5% | 321 | 312 |
| CSV | 38.6% | 256 | 243 |
| Go programs | 40.9% | 273 | 274 |
| int16 detector data | 51.8% | 234 | 220 |
| float32 | 99.8% | 9,450 | none |
| HEIC pictures | 100% | 10,470 | none |
| MOV videos | 100% | 10,215 | none |
| float64 | 100% | 13,711 | none |

A program made up the sets of numbers, the CSV and the FASTQ. The owner's own data was not
measured.

- **Videos and pictures gain nothing, and cost little.** With random data, 32 blocks at once
  are named and encrypted at 31,929 MiB/s. With level 1 between the two, it is 25,708 MiB/s.
- **Higher levels gain little.** Go source at level 6 takes 17.5% in place of 20.9%, at 253
  MiB/s in place of 443. CSV takes 36.1% in place of 38.6%, at 144 in place of 256.
- **The size of a chunk hardly matters.** Go source takes 21.6% at 64 KiB and 20.9% at 16 MiB.
- **Metadata of 64 KiB shrinks too.** Inode-file blocks of files take 32%, those of small inline
  files 19%, and those of directories 30%. An `indirect` block with a made-up layout takes 68%.
- **Two versions of Go give different output.** On 2026-12-24 the session compressed the same 32 chunks
  of 1 MiB of Go source with both, at level 1. All 32 outputs differed. Go 1.24.0 gave 21.3%, and Go
  1.27.4 gave 20.9%.

**What this constrains.** `internal/seal`, `internal/block` and the creation in `internal/volume`. ADRs
0061 to 0065 and 0067, which are revised with this one. ADRs 0069, 0070 and 0072, which come later.
ADR 0045 does not change. The normative text is in `docs/DESIGN.md` §3. Nothing changes in the code of
`internal/vfs`, `internal/tree`, `internal/inode`, `internal/dir` or `internal/fsinfo`.

**Terms.** `P` is the plaintext of a block, as ADRs 0064 to 0066 encode it. `Z` is the raw deflate
stream of RFC 1951 that gives `P`, with no zlib or gzip header. A *body* is what the bucket stores.
The *block version* is the first byte of a body. It says how the body holds `P`. `‖` joins byte strings, and
`len(x)` is a length in bytes. All integers are big-endian.

**The block version is not the version of a record or of a node.** ADRs 0064 to 0066 give an inode record and a node a version, which says
how to read `P`. The block version says how to get `P` out of the body. The two count apart: a block of version 1 can hold a node of
version 1. This ADR always says *block version*, or *a block of version 1*.

## Decision

### 1. The order: name, compress, encrypt

1. A block is named from `P`, exactly as in ADR 0062 §3.
2. `P` is compressed, if the filesystem compresses blocks of this kind and it saves enough (§8).
3. In an encrypted filesystem, the result is encrypted.

**Why the name comes first.** A name must not depend on the compressor:

- Equal content keeps one name, whatever build stored it. So deduplication survives an upgrade
  of Go. The output of its compressor does change: the release notes of Go 1.27 say so (*Sources*), and
  the session measured it (*Context*).
- A consistency point computes names without compressing anything. `internal/tree` and
  `internal/inode` do not know that compression exists.
- A fetch checks the name of the plaintext that it gives out. So the check also covers the
  expansion.

**The output of the compressor is not pinned.** No code and no test relies on the exact bytes of
`Z`. Any `Z` that expands to `P` is right. §4 and §11 say why that is safe.

**All of this is in `internal/seal`**, inside `Seal` and `Open`. The block layer sees a plaintext, a
name and a body, as before.

### 2. The compression of a filesystem is one word

A filesystem has one compression, `none` or `deflate`. It is chosen at creation and never changes.
It is a line of `strata-config` (§6). §7 says what the word means at a later level.

### 3. The body of a block

**Every body begins with one byte, its block version.** That holds for each kind, in both modes, and also
with `compression none`. One number says the whole layout, so no second fact is needed to read a body:

| Block version | Name | What the body holds | Exists |
|---|---|---|---|
| 0 | regular | `P` as it is | from part C2a (§18) |
| 1 | encrypted | `P`, encrypted | from part C2a |
| 2 | compressed | `P`, compressed with deflate | not in v0.3. From part C2b, in the next release |
| 3 | compressed and encrypted | `P`, compressed with deflate and then encrypted | not in v0.3. From part C2b, after the review of §4 |

```
version 0, regular:
0      1    version     0
1      n    P

version 1, encrypted:
0      1    version     1
1      n    ciphertext  of P
1+n    16   tag

version 2, compressed:
0      1    version     2
1      4    length      len(P)
5      z    Z

version 3, compressed and encrypted:
0      1    version     3
1      32   s           §4
33     4+z  ciphertext  of length ‖ Z, where length is len(P) in 4 bytes
37+z   16   tag
```

**`strata-config` says which versions a filesystem can hold.** The byte itself never does:

| The filesystem | The versions that it can hold |
|---|---|
| Plain, `compression none` | 0 |
| Plain, `compression deflate` | 0 and 2 |
| Encrypted, `compression none` | 1 |
| Encrypted, `compression deflate` | 1 and 3 |

**At level 1 the two rows with `deflate` do not hold.** There a plain filesystem holds only version 0, and an encrypted one only version 1, whatever its
word is (§19).

- **Why not the byte.** No key protects it, and whoever can write the bucket can change it. If the byte decided, that person could put a
  regular block into an encrypted filesystem. In an encrypted filesystem a key protects the `encryption` line and the `compression` line
  (ADR 0062 §6). §5 says what a reader answers for a version that the filesystem cannot hold.
- **The least body** has 1 byte in a plain filesystem, and 17 bytes in an encrypted one. They are
  an empty block of version 0 and one of version 1. So a body of 0 bytes is damage.
- **`MaxBody`** is the largest plaintext of the kind and 1 byte in a plain filesystem, and 17
  bytes in an encrypted one. No body of any version may be longer:

  | | Plaintext, at most | Body, plain | Body, encrypted |
  |---|---|---|---|
  | `data`, at the default `max-chunk` | 1,048,576 | 1,048,577 | 1,048,593 |
  | The other kinds | 65,536 | 65,537 | 65,553 |

- **Why the byte is there with `compression none` too.** One layout is simpler to write, to test
  and to review than two. It costs 1 byte for each block: 1 GiB on 1 PiB of data.
- **Why a length.** The reader knows before it expands anything how much memory it needs, and
  when to stop (§5). 4 bytes hold every `max-chunk` of ADR 0062 §6.
- **Level 1 defines versions 0 and 1, for good.** They are the two in the first release of format 3. Versions 2 and 3 come with a later level. So does each
  newer block version (§7), which takes the next number. Each obeys the three rules of ADR 0067 §3:
  - It keeps the version byte in its place.
  - Its body is never longer than the `MaxBody` that level 1 has for the kind, since an older release
    checks the length first.
  - The bytes after its version byte are never what follows that byte in a sound body of an earlier version
    for the same name. Otherwise the test of §5 calls it damage, and v0.3's test cannot change after the
    release. Versions 2 and 3 obey it (§19). After them, a plain version that holds the length and then a deflate stream of regrouped
    bytes breaks this rule. For a chunk of one repeated byte, the rest is that of a sound block of version 2. How a version meets the
    rule is for the ADR of its level.
- **The numbers 2 and 3 are kept for the two compressed blocks.** To v0.3 they are numbers like any other above 1: it does not know them. So their
  layouts can still change before the release that brings them.
- **The values 4 to 255 are free**, and a release refuses each one that it does not know (§5). A later version can say anything about how
  a body holds `P`, if it obeys the three rules above. It cannot say anything that changes `P`, since the name is that of `P`.
- **Three later versions are possible:** zstd, the bytes of numbers regrouped by position before compression, and another method of
  encryption. This ADR decides none of them.
- **`fsinfo` and `strata-config` are not blocks.** They have no block version and are never
  compressed. The limits of ADR 0067 §4 for `fsinfo` stay as they are.

### 4. The encryption of a compressed block

> What this section says of version 3 waits for a security review of its own, which comes with the next release. No code of v0.3 has version 3. The block
> versions of 2026-12-29 did not change the encryption that it describes, but for two labels of version 3. The question at the end, on version 1, is for
> the audit before v0.3.

**The invariant of ADR 0062 §4 stays, in these words.** One `blockKey` only ever encrypts one text
with one associated data. In version 1 the text is `P`. In version 3 it is `length ‖ Z`. Versions 0 and 2 encrypt nothing.

**The problem.** The name fixes `P`. It does not fix `Z`, since two builds can compress one `P`
differently. If the key came from the name alone, two builds would encrypt two texts under one key
and one nonce. That is the failure that ADR 0062 §4 describes.

**Version 1 is encrypted as ADR 0062 §3 says, with nothing changed.** Its key and its associated data
come from the kind and the name. The name fixes the text, so the argument of ADR 0062 §4 holds as
it stands. The version byte is in neither the associated data nor the label. The audit before v0.3 must say if that may stay, as shown below.

**Version 3 has a key that also depends on the exact text:**

```
A3       = "strata/3/block-3/" ‖ kind ‖ "/" ‖ name        name is its 32 raw bytes
T        = length ‖ Z                                     the exact text that is encrypted
s        = HMAC-SHA-256(textKey, A3 ‖ T)                  32 bytes, stored in the body
blockKey = HKDF-Expand(bodyKey, info = A3 ‖ s, L = 32)
nonce    = 12 zero bytes
AD       = A3 ‖ s
```

`textKey` is a new key of ADR 0062 §2, with the label `strata/3/text`. Its one use is this HMAC.

**The number in a label is the block version.** The `3` in `block-3` is that of version 3. A later version *n* that encrypts
uses `block-n`, with *n* in decimal digits. The `/` after the number ends it, so `block-3/` and `block-30/` differ. The labels
`block-0/`, `block-1/` and `block-2/` stay unused. Version 1 keeps `block/`, which has no number.

**Why the invariant holds:**

- **Within version 3.** `blockKey` and `AD` are functions of `A3` and `s`, and `s` is a keyed hash of
  `A3` and `T`. Two different texts give two different values of `s`, but for a collision of
  HMAC-SHA-256. Equal texts give equal bodies.
- **The hash input is unambiguous.** No kind holds a `/`, the name has 32 bytes, and everything
  after it is `T`. So `A3 ‖ T` can be split in one way only. `T` begins with the length, so the
  length is hashed and encrypted too.
- **Between the versions.** Both keys come from `bodyKey`, with different infos. The info of version 1
  begins with `strata/3/block/`, and that of version 3 with `strata/3/block-3/`. They differ in
  their 15th byte, whatever the kind, the name and `s` are. So no key is shared.
- **No code takes `s` or a key as an argument with a text.** `Seal` computes `s` from the bytes in
  its own buffer, and encrypts those bytes in place. So a caller that changes its buffer cannot
  part the two (ADR 0062 §4, case 5).

**The bounds.** For *N* bodies ever sealed, two bodies share a `blockKey` only after a collision
of `s` or of HKDF. Each has a chance of at most *N*² / 2^257. So the sum is at most 2^-176 at
*N* = 2^40, where ADR 0062 §4 has 2^-177. Its other bounds do not change.

**What the reader checks.** It derives the key from the `s` that the body holds. The tag then
shows that the holder of the key made this body for this kind, this name and this `s`. The name
check of §5 follows. The reader does not compute `s` again. The invariant binds the writer, and a
wrong `s` can come only from a fault in the writer. Golden vectors pin the writer (§16).

**What somebody who can write the bucket can do:**

| What they do | What happens |
|---|---|
| Change the version byte from 1 to 3, or from 3 to 1 | With `deflate`, the key is another, so the tag fails. With `none`, version 3 is refused before any key is derived (§5) |
| Change the version byte to 0 or 2 | An encrypted filesystem cannot hold these versions, so the body is refused and nothing of it is read (§5) |
| Change the version byte to a number that strata does not know | An error, and never a plaintext (§5) |
| Put a regular block of their own under some name | Version 0 is refused, whatever the block holds |
| Change `s`, the ciphertext or the tag | The tag fails |
| Move a body to another name or kind | Name and kind are in the info and in the associated data, so the tag fails |
| Put back an earlier body of the same name, from another build | It opens to the same plaintext. Nothing is lost |

**What `s` shows.** It is the output of a keyed hash. Without `textKey` it looks random. Two objects
never have equal inputs, so equal values of `s` do not appear in two objects.

**The cost** is 53 bytes for a body of version 3: the block version, `s`, the length and the tag. That is 36
more than version 1. *Alternatives considered* compares it with a nonce in place of `s`.

**A question for the audit before v0.3: may the version byte of version 1 stay outside the encryption?** No key covers it today. The label of
version 3 holds its number already, and version 0 has no encryption. So the question is about version 1 alone. It is a question on its own, and
no part of the review of version 3. This paragraph is for the brief of `security-auditor`:

> The first byte of every block body is its block version. v0.3 knows two: 0 is a regular block, and 1 is an encrypted one. In an encrypted block the byte
> is neither in the associated data nor in the label of the key, so no key protects it. Take a person who can read, replace and delete every object of the
> bucket, and who has no key. What can this person reach by changing that byte in an encrypted filesystem, beyond what deleting the object or
> overwriting it with random bytes already gives them? The design claims that there is nothing. `strata-config` says which versions a filesystem can hold,
> and a key protects its `encryption` line. So `openBody` in `internal/seal` refuses version 0 there as damage, and reads nothing more of the body. For a
> number that it does not know, it opens the rest as version 1 only to tell damage from a newer block, and returns an error in both cases. Check this
> against the code of `internal/seal` and `internal/block` and their callers: that no plaintext is returned, cached or served after a changed byte; that no
> path takes an encrypted filesystem for a plain one; that nobody gains by making a damaged block look newer, or a sound one damaged, in a mount, in
> `strata admin check` and in a creation that is resumed; and that the byte cannot lead one key to encrypt two texts. Then answer: may version 1 stay as it
> is for good, or must its label hold its number before the tag of v0.3?

What each answer means:

| The answer | What it changes | Before the tag of v0.3 | After the tag |
|---|---|---|---|
| It may stay outside | Nothing | Nothing | Nothing |
| It goes into the encryption | The label of version 1 becomes `strata/3/block-1/`. So its key, its associated data and its whole ciphertext change together | The bytes of each encrypted block change. Each encrypted filesystem of a build from `main` is lost. The values G4, G5 and G10 of ADR 0062 §14 are computed again. No body gets longer | Only as a new block version *n*, with a label `block-n/` of its own and a new level. Existing blocks stay as they are, and v0.3 cannot read the new ones |

**The associated data may never change without the key.** The label is in both of them, so it changes both. If the version byte went into the
associated data alone, the key and the nonce would stay the same. Then two builds could encrypt one block under one `blockKey` with two
associated data. That breaks the invariant of this section, and shows GCM's authentication key for that block to whoever has both bodies (ADR
0062 §4, case 2). It holds before the tag too, if a later build from `main` writes into a filesystem of an earlier one. So it is no option.

My reading is that it may stay outside. A changed byte gives an error and never a plaintext, whatever its new value is. Whoever can change
it can also delete the object. But the answer belongs to the audit.

### 5. What a reader accepts

**`Open` accepts these**, whatever `Seal` would have chosen:

| The filesystem | Version 0 | Version 1 | Version 2 | Version 3 | Versions 4 to 255 |
|---|---|---|---|---|---|
| Plain, `none` | accepted | damage | damage | damage | newer, or damage if only this byte is wrong |
| Plain, `deflate` | accepted | damage | accepted | damage | the same |
| Encrypted, `none` | damage | accepted | damage | damage | the same |
| Encrypted, `deflate` | damage | accepted | damage | accepted | the same |

"Accepted" holds for every kind, and only if the checks below pass. **This is the table of the release that compresses.** §18 has the table for part C2a,
which knows only versions 0 and 1. That one is the table of v0.3.

- **A known version that the filesystem cannot hold is damage.** This release knows the version, and no correct release writes it there, at
  any level (§7). So it is not newer. `Open` reads nothing of the body after the first byte, and gives `ErrCorrupt`.
- **Version 0 in an encrypted filesystem** is a block that no key protected. Somebody who can write the bucket, but has no key, could have
  put it there. So `Open` never looks at it, also if its name would be right.
- **Version 1 in a plain filesystem** cannot be opened, since there is no key. A correct release never writes it there. So it is damage, and
  most likely the first byte of a regular block changed.
- **Only `Seal` chooses by kind.** `Open` accepts a compressed version for a `dirent` or an `indirect` block too.
  In a plain filesystem the kind is not in the name, so `Open` cannot know which kind stored a
  block (ADR 0063 §15, property 9). It also leaves the choice free for later releases (§17).
- **`Open` does not judge the saving.** A compressed body that saves nothing is accepted, if it
  is within `MaxBody`.

**`Open` works in this order**, and stops at the first check that fails:

1. Refuse an invalid kind and the name of 32 zero bytes, as faults of the caller.
2. Check the length of the body: at most `MaxBody` of the kind, and at least 1 byte.
3. Read the block version, and check it against the table above. A known version that the filesystem cannot hold is refused here.
   For a version that strata does not know, make the test below and stop. Else check the least length of the version: 17 bytes for
   version 1, 5 for version 2 and 53 for version 3.
4. In an encrypted filesystem, derive the key and check the tag. Nothing is expanded before that.
5. In a compressed version, check that `length` is at most the largest plaintext of the kind. Then allocate
   exactly `length` bytes, and expand into them.
6. Compute the name of the plaintext, and compare it with the name that was asked for.

A failure in steps 2 to 6 is damage, and gives `ErrCorrupt`. Two cases are not damage. One is a block
version that strata does not know, below. In the other, Go refuses to derive a key or to make a cipher (ADR 0062
§13, invariant 16).

**The test of a block version that strata does not know.** The name is that of `P`, and only a reader of the version
gets `P`. The key and the place of the tag belong to the version too. So neither the name nor the tag can be
checked. But strata can see if a version that this filesystem can hold has only a wrong first byte:

1. Take the rest of the body as version 0 in a plain filesystem, or as version 1 in an encrypted one, with the checks of steps 3 to 6.
2. If that fails and the filesystem says `deflate`, take it as version 2 or as version 3, by the same rule.
3. If one of the two passes, only the first byte is wrong. That is damage: `ErrCorrupt`. `Open` never
   returns the plaintext.
4. If neither passes, the block is newer. The error matches `ErrNewer`, and neither `ErrCorrupt` nor
   `block.ErrDamaged` (ADR 0067 §3).
5. If Go refuses to derive a key or to make a cipher in one of these attempts, that error is returned. It says
   nothing about the block.

The rest is never taken as a version that the filesystem cannot hold. So an encrypted filesystem never compares a rest with the name of a
regular block.

The text of that error names the kind and the block version, here `data` and 4:

```text
a block of kind data has block version 4: a version that this release of strata does not know
```

**The error is a `*seal.BlockVersionError`** (§14), which holds the kind and the block version. The log of a mount never repeats the text
of an error (ADR 0069 §5), so a text alone would not reach the operator. The block layer passes the error on inside its own
`*block.Error`, and `errors.As` finds it there.

- **No later version passes the test.** The third rule of ADR 0067 §3 forbids it. So a body that passes is damaged.
- **What cannot be told apart.** If the first byte and another byte are wrong, strata says newer. An
  object that was overwritten with random bytes has such a first byte in 252 of 256 cases. ADR 0067 §3 says
  what a newer block version means at a level that strata knows. `verify` reports it apart.
- **So the block layer marks the block `Suspect` in both cases** (ADR 0063 §2). A later `Store` of the
  same content then uploads it again, and does not trust the object that is there.
- **Who can write the bucket** can make any block look newer. They can also delete it. No wrong byte is
  returned.
- **What it costs.** At most one hash, one decryption and one expansion more, within the bounds below. The
  two attempts run one after the other, so each needs no more memory than §10 reserves.

**Each case of ADR 0067 §7 then says the right thing**, on a release that knows only level 1:

| What it meets | What it says |
|---|---|
| A higher level, for a writable mount | It refuses at the level, before it reads a block |
| A new block version in the block of record 1, for a read-only mount | `B: the root directory cannot be read: `, and the error above with the key of the block. It matches `ErrNewer` |
| A new block version in another block | `vfs.ErrIO`, and the record `an object of the filesystem cannot be read` of ADR 0069 §5. Its `reason` is `newer`, and its attribute `block_version` has the number |
| A new block version in a block that `strata create` judges | Text 4 of ADR 0067 §6 |
| An unknown word in `strata-config` | `strata-config` is damaged (§7). No correct release writes one |

**The rules of the expansion:**

- `Z` must give exactly `length` bytes, and then end. More bytes, fewer bytes and an error of the
  decoder are damage.
- No byte may follow the end of the stream.
- The decoder is stopped at the first byte beyond `length`. So beside the body that it was given,
  `Open` never allocates more than these:
  - one plaintext of `length` bytes, which is within the limit of the kind;
  - the state of the decoder;
  - in an encrypted filesystem, the decrypted `length ‖ Z`, which is shorter than the body.
- An error text never repeats what the decoder says (ADR 0062 §13, invariant 12).

**What hostile input costs.** Only somebody who can write a plain bucket can reach the decoder
with chosen bytes, since step 4 comes first in an encrypted one. The session measured the worst
inputs that it found, each stopped at the limit:

| Input | The smaller case | The larger case |
|---|---|---|
| 1 MiB that expands about 1,000 times, stopped at 1 MiB and at 16 MiB | 0.2 ms | 2.8 ms |
| 1 MiB and 16 MiB of empty stored blocks | 1.8 ms | 30 ms |
| 1 MiB and 16 MiB of empty blocks with fixed codes | 5.7 ms | 82 ms |
| 1 MiB and 16 MiB of tiny blocks with dynamic codes | 68 ms | 1.09 s |

No case used extra heap. The time runs in the goroutine of the flight, with no lock held. So one
hostile block costs one slot for about as long as a slow `GET` does. A client can ask for it
again, as for any damaged block (ADR 0063, *Consequences*).

**A small body can now need much memory.** In a plain filesystem, a body of a few bytes can say
that it holds 16 MiB. The reservation of §10 is made for the largest plaintext before the `GET`, so
it already covers that.

**`compression none` is a guard against accidents only, in a plain filesystem.** No key protects a
plain `strata-config` or a plain `fsinfo`. Somebody who can write the bucket can change the
line and compute every digest again. Then the decoder is reached. So the bounds above and the
fuzz test of §16 are the defence there. In an encrypted filesystem the key protects the line.

### 6. The line in `strata-config`, and the choice at creation

**The line** comes after `encryption`. So the object has seven lines:

```text
strata filesystem configuration
format 3
encryption aes-256-gcm
compression none
max-chunk 1048576
id a0a1a2a3a4a5a6a7a8a9aaabacadaeafb0b1b2b3b4b5b6b7b8b9babbbcbdbebf
check <64 lowercase hex characters>
```

With `max-chunk 1048576`, its length in bytes is:

| | `compression none` | `compression deflate` |
|---|---|---|
| Encrypted | 238 | 241 |
| Plain | 231 | 234 |

`check` covers the line, as it covers every line before itself.

**Why it is there, and not in `fsinfo`.** Every reader needs it before it opens a first block, and
it never changes. Those are the two conditions of ADR 0062 §6.

**Why it never changes.** The owner decided that it is chosen at creation. A switch in an
encrypted filesystem would also let the warning below come too late.

**The rest of this section is for the release that compresses.** In v0.3 every new filesystem gets `compression none`, and there is no warning (§19).

**The defaults** belong to the code that creates a filesystem, which is `internal/volume`. `internal/seal`
has no default, and its two constructors take the word (§14):

| The filesystem | The default | How to choose the other |
|---|---|---|
| Plain | `deflate` | ask for `none` |
| Encrypted | `none` | ask for `deflate`. The warning is shown first |

**The warning** is the owner's text of 2026-12-24. It is shown when an encrypted filesystem is
created with `deflate`, before anything is created. It is reproduced exactly:

```text
Without compression, someone who can read the bucket but has no key can already see roughly how large your files are. With compression, that person also sees how well each part of a file shrinks. This can show what kind of data it holds and where it changes, and makes known files easier to recognise.

If a file holds a secret near text that comes from outsiders, as logs, mailboxes and databases often do, it can help them to guess the secret. They need no access to this filesystem to do that.

If this matters, do not use compression. This cannot be changed later.
```

The same text goes into the help of the flag and into the README. In the help it stands above the list of flags, as
three paragraphs, and the line of the flag points to it (ADR 0067 §6). ADR 0067 §6 has the command, and
part P7 of its §14 builds it. ADR 0069 writes the README. ADR 0067 §6 says these things:

- **The flag** is `--compression none|deflate`. Nothing is asked. In an encrypted filesystem the
  explicit flag is the consent.
- **The warning** goes to standard error, before the first write. It is due exactly if the creation is
  encrypted and the flag says `deflate`.
- **`--resume`** keeps the word that is in `strata-config`. If the flag is given and differs, strata
  refuses with text 23. That comes last, directly after `--chunk-size`.

### 7. Another method comes with a new level

**A later method is a new block version, and it comes with a new level** (ADR 0067 §1 to §3). The owner
decided it on 2026-12-25: "Raise the level". It is no new word in `strata-config`, and no new format
number:

- **An existing filesystem can take it up**, if it was created with `deflate`. The operator raises the level.
  Blocks that are written after that can have the new version. Every newer release reads the old versions too.
- **An older release can then at most read.** It reads the blocks of the versions that it knows. For the
  others it gives an error that matches `ErrNewer` (§5).
- **A block keeps its version until equal content is stored again.** It has one key in every version, since its name is
  that of `P`. A mount that does not know the block uploads it again (ADR 0063 §8), and a body of the new version can
  then replace the old one. The block can also belong to a file, a retained root or a snapshot that nobody touched.
  An older release can then no longer read it there. Whether a writer avoids that is open, and the ADR of that
  level must answer it (ADR 0067 §1).
- **If inode-file blocks get the new version too**, an older release can lose the read-only mount. The ADR
  of that level must put this to the owner (ADR 0067 §1).
- **Another method of encryption is a new block version in the same way.** What `strata-config` must then say is for the ADR of that
  level.
- **ADR 0045 needs no exception.** ADR 0067's text stands there.

**What the word in `strata-config` means.** It says whether the filesystem compresses. It does not say with
which method. The owner confirmed this on 2026-12-25 (*Context*). The word never changes:

| The word | At level 1 | At a later level |
|---|---|---|
| `none` | Version 0, or 1 if encrypted | No block is ever compressed. The next release can change this (below) |
| `deflate` | The same: nothing is compressed at level 1 (§19) | Also each compressed version that the level defines |

**What is open since 2026-12-29.** v0.3 gives `none` to every filesystem, also to one whose operator would have wanted compression. So `none` no longer
says that somebody chose against it. The next release decides whether such a filesystem can switch compression on (*Context*). If it can, two rules
below change with it: that a filesystem with `none` stays without compression, and that a compressed block is damage there (§5).

- **`deflate` keeps its name**, also if a writer at a later level uses only another method. No reader needs
  the word to expand a body, because the block version says how it is stored.
- **Which version a writer then uses** is for the ADR of that level. If the operator can choose, the choice is
  in the bytes that the level adds to `fsinfo` (ADR 0067 §1, rule 4).
- **A filesystem that was created with `none` stays without compression.** That is one rule for both modes. In
  an encrypted filesystem the warning would come too late.
- **In an encrypted filesystem the warning covers every method.** It speaks of compression, and names no
  method. The operator accepted it for `data`. So a later method for `data` needs no second warning. Another
  kind needs a decision of the owner (§17).

**An unknown word on the line is damage**, as an unknown `encryption` value is. No correct release writes one,
at any level. The owner confirmed this too, with its risk (*Context*). The operator reads this, where *B* is the
name of the store:

```text
B: strata-config is damaged; restore it from your copy
```

That is true, since something changed the object. The first text of this ADR had an error of its own for the
case, `ErrUnknownCompression`. It said that a newer release is needed. It has no use now (*Alternatives
considered*).

### 8. Which blocks `Seal` compresses

| Kind | Plain | Encrypted |
|---|---|---|
| `data` | yes | yes |
| `inode-file` | yes | no |
| `dirent` | no | no |
| `indirect` | no | no |

**An encrypted filesystem compresses only `data`.** The owner decided it on 2026-12-25 (*Context*).

- **`inode-file` in a plain filesystem.** The blocks shrink to a third or less. v0.3 keeps every
  superseded block, so this lowers the cost of each consistency point.
- **`inode-file` in an encrypted filesystem.** One block holds the attributes and the small contents
  of up to 256 files, which can have different owners. A user who changes their own file writes the
  block again, and its new length is in the bucket. So the length could help to guess the content
  of another user's small file. The warning speaks of one file, and the operator would not expect
  this.
- **`indirect`.** It holds hashes, which do not shrink, and lengths. The measured 68% comes from a
  made-up layout. At the envelope of 1 PiB these blocks take about 43 GB, or 0.004% of the data. So
  the most that could be saved is not worth the time.
- **`dirent` in a plain filesystem.** ADR 0066 §10 says no. The gain is not known, since no such block was
  measured. 8 of the 18 fixed bytes of an entry are a cookie, which holds a hash and does not shrink. All
  entries together are small: 3.8 GB for 10^8 names of 20 bytes, against 25.6 GB of inode records (derived). A
  change of a directory does store a leaf again, so a gain is possible. `Open` accepts version 2 for this kind
  already (§5). So a later release can begin to compress it with no new level, once somebody has measured it.

**A block is stored compressed only if that saves at least 1/8.** The whole compressed body may have at
most `len(P) − ⌈len(P) / 8⌉` bytes, its block version, `s`, length and tag included:

- For 1 MiB, that is 917,504 bytes.
- A very small block is never stored compressed, since the 5 or 53 extra bytes cost too much.
- A compressed body is then always shorter than one of version 0 or 1, so it is within `MaxBody`.
- In what was measured at level 1, either all chunks of a set saved 1/8 or none did. The limits
  1/16 and 1/4 gave the same split, except for one set of regrouped numbers.

**The compressor stops at that limit.** Its output goes into a buffer of exactly that size. When the
buffer is full, `Seal` gives up and stores the block without compression, as version 0 or 1. That is no fault.

**The level is 1**, `flate.BestSpeed`. *Context* shows what a higher level would gain and cost.

### 9. The check before an upload

**`Seal` expands `Z` again, and compares it with `P`, before it stores a compressed body.** A fault in the
compressor would otherwise lose the block. The name check would find it, but only at the next
fetch, when `P` may exist nowhere else.

- The comparison streams through a small buffer, so it needs no second plaintext.
- It uses the same decoder and the same rules as `Open` (§5).

**A failure is never an error of `Seal`.** `Store` would return it, and every later consistency
point with that block would fail too. So `Seal` stores the block without compression. These are failures, and
each is one *compression fault*:

- the compressor returned an error that is not the full buffer of §8;
- the expanded bytes are not exactly `P`;
- the decoder returned an error, or bytes followed the stream.

If the buffer was full at any time, that is no fault, whatever the compressor returned after it.

**A fault is made visible.** `internal/seal` logs nothing, so:

- The sealer counts faults, and keeps the kind and the name of the first one.
- `Stats` of the block layer shows the count as `CompressFaults`.
- A `Store` whose block is that first one logs `block could not be compressed`, at `Error`, with
  `key` and `kind`. It does so directly after `Seal` has returned.
- **Each `Layer` logs this at most once.** The sealer keeps its first fault for as long as it lives. So
  without a limit, a later `Store` of the same block would log it again, although the block may then
  have been compressed correctly.
- **The one record belongs to the right `Store`.** Only a `Store` of that block meets the condition,
  and two `Store`s of one key never run at once (ADR 0063 §8). So the first one that meets it is the
  one whose `Seal` had the fault. That holds for a sealer with one `Layer`, as each mount has.

That `Store` uploads the block without compression. The plaintext can be read back, to reproduce the fault, whatever
version the block has. A later upload can replace the body with a compressed one.

**A panic in the compressor** is not caught. It reaches the caller of `Store`, as any panic in
`Seal` does (ADR 0063 §8).

### 10. Memory

**`Open` always returns new memory, in both modes.** In a plain filesystem, version 0 is copied out of
the body, and the copy is what gets checked. So the block layer no longer copies a plain body before
`Open`, and the bytes that were checked are still the bytes that are cached (ADR 0063 §6).

**The buffers that live at the same time.** Each has at most the size of one body:

| | The buffers | Count |
|---|---|---|
| Fetch, version 0 or 2 | the store's reply; the plaintext | 2 |
| Fetch, version 1 | the store's reply; the plaintext | 2 |
| Fetch, version 3 | the store's reply; the decrypted `length ‖ Z`; the plaintext | 3 |
| Upload, `compression none` | the layer's copy of `P`; the body, which is `Seal`'s own copy | 2 |
| Upload, `compression deflate`, either mode | the layer's copy of `P`; `Seal`'s own copy; the compressed body | 3 |

- The reply cannot go earlier, because it is offered to the tier after the check (ADR 0063 §4).
- `Seal`'s own copy cannot go, because `Seal` names it and compares the expansion with it.
- The compressor writes into the buffer that becomes the compressed body. The encryption is in
  place there. So neither needs a fourth buffer. This buffer has at most 7/8 of `len(P)`.
- **The compressed body is a slice of that buffer**, so its capacity can be far more than its length. While
  the `Store` runs, the reservation covers the whole buffer. A tier can keep the body for longer. The
  contract of `Tier.Put` in ADR 0063 §10 therefore says what a kept body costs: the tier copies it, or
  charges its capacity. `Seal` makes no exact copy, since without a tier nobody keeps the body.

**The reservation** of one flight or one upload, with *M* = `MaxBody` of the kind:

| | `compression none` | `compression deflate` |
|---|---|---|
| Fetch, plain | 2 × *M* | 2 × *M* + 131,072 |
| Fetch, encrypted | 2 × *M* | 3 × *M* + 131,072 |
| Upload, both modes | 2 × *M* | 3 × *M* + 1,376,256 |

- **The constants cover the state of the coders.** The session measured the live heap of one coder after
  use, at level 1:

  | | Go 1.24.0 | Go 1.27.4 |
  |---|---|---|
  | One encoder | 1,207,344 bytes | 813,878 bytes |
  | One decoder, on 2026-12-24 | about 40,550 bytes | about 40,550 bytes |
  | One decoder, on 2026-12-23 with other data | not measured | 71 KiB |

- **They count the larger value of each.** `go.mod` names Go 1.24, and CI builds with it too. An upload
  uses an encoder, a decoder, and a buffer of at most 32 KiB for the comparison. That is 1,312,816
  bytes. A fetch uses a decoder.
- **The factor depends on the configuration only**, and not on the kind. An upload of a `dirent`
  block reserves more than it needs. That is simple, and small beside `UploadBytes`.
- **The coders are kept and used again**, in a `sync.Pool`. A coder at rest is not counted. The
  garbage collector frees it.

**What fits into 256 MiB**, derived. *Upload* is the same in both modes:

| `max-chunk` | Fetch, all but encrypted with `deflate` | Fetch, encrypted with `deflate` | Upload, `none` | Upload, `deflate` |
|---|---|---|---|---|
| 1 MiB | 32 | 32 | 32 | 32 |
| 4 MiB | 31 | 21 | 31 | 19 |
| 16 MiB | 7 | 5 | 7 | 5 |

- **At the default chunk size nothing changes**: the 32 slots bind first. 32 fetches then reserve 64
  MiB, 68 MiB in a plain filesystem with `deflate`, and 100 MiB in an encrypted one. 32 uploads
  reserve 64 MiB, or 138 MiB with `deflate`.
- **At 16 MiB, a plain filesystem fetches 7 chunks at once, and not 8.** Eight reservations were
  exactly 256 MiB, and the version byte is one byte too many.
- **The cap of 16 MiB on a plain `max-chunk` stands** (ADR 0064 §9). It was a choice, for a bounded
  memory and for several cold reads side by side. Both still hold with 7. `FetchBytes` is not
  raised for one more fetch at a chunk size that few use.

### 11. The same block can now have other bytes

**What changes.** `Seal` was a pure function: equal inputs gave equal bodies in every release of
format 3. ADR 0063 §8 used that for an upload that is repeated or late. Now two builds can give one
block two bodies. Within one build, `Seal` still gives equal bodies unless a fault of §9 happens,
but nothing relies on that.

**The new basis.** Every body that a `Seal` of format 3 makes for a kind and a name opens to the same
plaintext, in each release that knows its block version. So it is safe to replace one of these bodies with another, as
long as every reader knows both versions. At one level every writer and every full reader does:

- An upload that is tried again, or a `PUT` that lands late, leaves one valid body or the other.
- A store replaces an object as a whole. So a fetch gets one valid body or the other.
- A copy in the flash cache can differ from the one in the bucket. Both are valid.
- In an encrypted filesystem each of the bodies has its own key (§4).

**At a later level** a body of a new version can replace one that an older release could read. That release then gets
an error for the block, and never wrong data (§7).

**With `HEAD` on**, `Store` skips an upload only if the stored length is exactly the length of its own
body. After a change of the compressor, the lengths can differ, and `Store` uploads a block that was
there. That costs a request and is never wrong. The comparison is not loosened, because the length
is the only evidence that a `HEAD` gives against an object that is cut.

**The measurement M4** of ADR 0063 §13 counts duplicates by `SkippedHead`. It must run with one build
on blocks that the same build stored, or use `HeadsFound`, which does not look at the length.

### 12. What a reader of the bucket sees

In an encrypted filesystem with `compression deflate`, somebody who can read the bucket and has no
key sees this beside the list of ADR 0062 §11:

- the block version of each block, and so whether it saved 1/8;
- the length of each compressed block, and so how well that part of a file shrinks;
- a block that is written again with another length or another `s`, which shows that the build
  changed.

**The length can help to guess a secret.** Deflate replaces a text that it has seen in the last 32
KiB by a short reference. If an outsider's text and a secret are in one chunk, a right guess makes
the chunk shorter. The outsider needs a way to put text there, and the lengths of the objects.
Many tries are needed. The attack is known from web pages that are compressed and then encrypted
(*Sources*). The owner's warning says this in plain words.

- **Nothing in this design removes it.** R8 rules out padding, which would only make it slower.
- So the default is `none`, and metadata is never compressed in an encrypted filesystem.

In a plain filesystem nothing is lost, since whoever reads the bucket reads the files.

### 13. What the sizes mean

**Every size that a user sees counts bytes before compression:** `used`, `du`, `df`, and the totals
of the inode file's own record (ADR 0065 §3). A span counts file bytes, as before.

- `used` is known before any block is compressed. If it counted stored bytes, a consistency point
  would have to compress every block before it could encode the inode that names it.
- Equal content then has equal inodes in every build. So metadata deduplicates too.
- RFC 1813 calls `used` the bytes of disk space "that the file actually uses" (*Sources*). This value is
  larger for a file that shrinks. It was already not exact, since it counts shared blocks once for each
  file.
- The user sees less free space gained than the bucket shows. ADR 0070 can report what the bucket
  holds, by listing it.

**Limits do not change.** `max-chunk` and the 65,536 bytes of a metadata block are limits of `P`.

### 14. The interface

**In `internal/seal`**, these are new or changed:

```go
// Compression is how a filesystem compresses its blocks. The zero Compression is
// not valid, so that a value that was forgotten is refused.
type Compression uint8

const (
	CompressionNone    Compression = iota + 1 // "none"
	CompressionDeflate                        // "deflate"
)

func (c Compression) Valid() bool    // true for the two values above
func (c Compression) String() string // the word of the line; "compression(N)" if not valid

type Config struct {
	Encrypted   bool
	Compression Compression
	MaxChunk    uint32
	ID          [32]byte
}

type UnverifiedConfig struct {
	Encrypted   bool
	Compression Compression
	MaxChunk    uint32
	ID          [32]byte
}

func NewPlainConfig(maxChunk uint32, c Compression) ([]byte, error)
func NewKeyedConfig(maxChunk uint32, c Compression, key *Key) ([]byte, error)

// CompressFault names a block that Seal could not compress correctly (§9).
type CompressFault struct {
	Kind Kind
	Name Name
}

// BlockVersionError is the error of Open for a body with a block version that this release does
// not know. It is returned as a pointer. It wraps ErrNewer, and does not match ErrCorrupt (§5).
type BlockVersionError struct {
	Kind    Kind
	Version byte // the first byte of the body, and never a version that this release knows
}

func (e *BlockVersionError) Error() string // the text of §5
func (e *BlockVersionError) Unwrap() error // ErrNewer

type Sealer interface {
	// ... as before, and:

	// CompressFaults returns how many times Seal stored a block uncompressed because
	// the compressor failed, and the first block of them. If n is 0, first is the
	// zero CompressFault. In a filesystem that does not compress, n is always 0.
	CompressFaults() (n int64, first CompressFault)
}
```

- **An invalid `Compression`** given to a constructor is a fault of the caller, as a wrong `maxChunk`
  is (ADR 0062 §13, invariant 11). `NewKeyedConfig` still judges the key first, then `maxChunk`,
  then the compression. The error for the zero value is `seal: compression(0) is not a compression`.
- **An unknown word** gives `ErrConfigDamaged` with the part `the compression line`, in each function that
  decodes the object. No new error value is needed for it.
- **`BlockVersionError`** wraps `ErrNewer`, which exists since ADR 0067. It is the only new error type. It holds the kind and the block
  version, and no other byte of the body. `inode.VersionError` is another type: it is about the version of an inode record.
- **A known version that the filesystem cannot hold** has no type of its own. It is damage, so the error matches `ErrCorrupt`. Its text is
  one of these, here for `data`, and the text of `ErrCorrupt` follows after a colon and a space. C2b adds the third, for a version that
  the word `none` rules out:

  ```text
  a block of kind data is not encrypted, and this filesystem is
  a block of kind data is encrypted, and this filesystem is not
  a block of kind data is compressed, and this filesystem does not compress
  ```

  **The encryption is judged first.** So version 2 in an encrypted filesystem gives the first text, and version 3 in a plain one gives the
  second, whatever the word is. The third text is only for a version whose encryption is that of the filesystem. With `none`, that is version 2
  in a plain filesystem and version 3 in an encrypted one.
- **`Open`** returns memory that shares nothing with `body`, in both modes.
- **`Seal`** keeps its signature. The capacity of the body can be far larger than its length. Whoever
  keeps the body keeps all of it (§10).
- **A sealer does not change after it is made**, but for the count and the first fault. It stays
  safe for concurrent use.

**In `internal/block`**, one exported field is new. No signature changes:

```go
type Stats struct {
	// ... as before, and:
	CompressFaults int64 // blocks stored uncompressed because the compressor failed
}
```

- `PutBytes` and `GetBytes` count stored bytes, as before. So they count compressed bytes.
- The record of §9 is in the table of ADR 0063 §10. `Layer` gains an unexported field, `faultLogged
  atomic.Bool`, which says whether it was written.
- The doc comment of `Tier.Put` is the one in ADR 0063 §10.

**In `internal/volume`**, one exported field is new. ADR 0067 §6 and §12 have it, with text 23. **Part C1 brought the field, and v0.3 does not have it:**
part K8 of ADR 0070 takes it out, since only one value is left (§19). It comes back with C2b:

```go
type CreateOptions struct {
	// ... as before, and after MaxChunk:
	Compression seal.Compression // 0 is the default: deflate, or none if Encrypted; with Resume, what strata-config says
}
```

- **The default** is applied where that of `MaxChunk` is, before the constructor is called.
- **`JudgeCreation`** compares the field with `strata-config` only with `Resume`, and only if it is not 0. That is
  the last case of all, after the chunk size.
- **A start block** needs no new code. `JudgeCreation` fetches it through `internal/block` and compares the
  plaintext. So a body from another compressor is accepted, and the limit of the fetch is the new `MaxBody`.
- **`fsinfo.Info` does not show the compression**, since `fsinfo` does not hold it. `Volume.Sealer().Config()` does,
  and `Run` returns it.

**The test surface.** These unexported names of `internal/seal` are pinned, so that a test inside the
package can reach them:

```go
// The block versions of §3. C2a has the first two, and C2b adds the others.
const (
	versionRegular             = 0
	versionEncrypted           = 1
	versionCompressed          = 2
	versionCompressedEncrypted = 3
)

// deflateFunc writes to w a raw deflate stream that gives p.
type deflateFunc func(w io.Writer, p []byte) error

// deflateBlock is the deflateFunc that a sealer uses: compress/flate at level 1.
func deflateBlock(w io.Writer, p []byte) error

// inflate fills out with what z expands to. It returns false unless z gives exactly
// len(out) bytes, ends there, and has no byte after its end.
func inflate(z, out []byte) bool

// inflatesTo reports whether inflate would fill a buffer with exactly p. It needs no
// buffer of that size.
func inflatesTo(z, p []byte) bool

// compressedLimit is the largest compressed body for a plaintext of n bytes (§8).
func compressedLimit(n int) int

// compresses reports whether Seal tries to compress a block of kind k (§8).
func compresses(k Kind, encrypted bool) bool

// compressor is what a sealer of a filesystem with CompressionDeflate has. Only
// newCompressor makes one that works. A literal need not work. A test that needs
// another deflateFunc calls newCompressor, and then sets deflate before the first use.
type compressor struct {
	deflate deflateFunc
	// other fields are not pinned
}

// newCompressor returns a compressor whose deflate is deflateBlock.
func newCompressor() *compressor

// compress writes the stream for p into dst[:0], and never past the capacity of dst.
// It returns false if the stream does not fit, or after a fault, which it counts under
// k and name. The result shares the memory of dst.
func (c *compressor) compress(k Kind, name Name, p, dst []byte) (z []byte, ok bool)

// counts is CompressFaults. It works on a nil compressor.
func (c *compressor) counts() (n int64, first CompressFault)

// Each sealer has this field. It is nil with CompressionNone. It is a pointer, so
// that a sealer can be copied to be printed.
//	compressor *compressor

func newPlainSealer(c Config, digest [32]byte) *plainSealer
func newKeyedSealer(c Config, digest [32]byte, keys *sealerKeys) *keyedSealer
```

### 15. The state and policy rules

- **The compression of a filesystem is a value.** It is fixed at creation and has no transition. So
  there is no machine, as for the mode (ADR 0062 §10).
- **The count of faults is a count**, and the first fault is a value that is set once. Neither is a
  named state (ADR 0018 §2).
- **Nothing here decides who may act.** Whether a filesystem may be opened stays with
  `policy.OpenFilesystem`, which does not look at the compression. A build that cannot read a
  filesystem refuses every caller alike.
- **One exemption is granted**, from the state rule: `Layer.faultLogged` (§9, §14), which is row E21 of
  `docs/adr/exemptions.md`. It has two values, not logged and logged, so it is more than a count.
  These are the reasons:
  - It is only ever set, by one atomic step in one place. An attempt to set it again is legal, and logs
    nothing. So a table would refuse nothing.
  - Nothing depends on it but one log record. It is not security-relevant.
  - Property 24 of §16 pins it.

### 16. How it is verified

**The golden vectors** are in ADR 0062 §14, with those of the rest of the format. A compressed body is pinned
through `Open`, and not through `Seal`, since the output of the compressor is free. The vectors hold
two different streams for one plaintext, and a stream that another program than Go made. All values are
computed, by two programs that share no code (ADR 0062 §14). The values of compressed and encrypted bodies are computed for C2b.

**The properties that tests show.** Unless a row says otherwise, each holds in both modes, with both
words. §18 says which part brings each one:

| # | Property | The defect it catches |
|---|---|---|
| **The configuration object** | | |
| 1 | Each of the four objects of §6 has its exact bytes and length, and decodes to its `Config` | a line in another place |
| 2 | A missing, repeated or moved `compression` line, an empty word, and one with an upper-case letter, a space or another character are damage | two spellings of one configuration |
| 3 | An unknown word, such as `zstd`, is damage in `UnlockPlain`, `UnlockKeyed` and `ReadUnverifiedConfig`, with a `check` that is right for it. The error does not hold the word | a filesystem that opens with a rule that nobody knows |
| 4 | If only the word changes, from `none` to `deflate` or back: a plain object is damaged, and an encrypted one gives `policy.ErrKeyMismatch` | a line that the `check` does not cover |
| 5 | The constructors refuse the zero `Compression` and 3. A nil and a spent key are still named first | a filesystem with a compression that nobody chose |
| **The body** | | |
| 6 | Round trip of each kind, at lengths 0, 1, 15, 16, 17 and the limit, with data that shrinks and with data that does not. One byte above the limit is refused | an edge length that is not handled |
| 7 | `Seal` writes version 0 in a plain filesystem and version 1 in an encrypted one, for each kind where §8 says no, and with `compression none`, also for data that shrinks | metadata that leaks by its length, or an encrypted block that says it is regular |
| 8 | `Seal` stores a compressed body exactly if the whole body has at most `compressedLimit` bytes. A test compressor gives streams of the limit and of one byte more | a body that is larger than without compression |
| 9 | `Open` accepts each version that the filesystem can hold (§3), for each of the four kinds. A compressed body is made by hand | a block that a later release wrote and this one refuses |
| 10 | `Open` refuses with `ErrCorrupt`: a body of 0 bytes, a body one byte below each least length, and each known version that the filesystem cannot hold. That includes a sound body of version 0 under its right name in an encrypted filesystem, and a sound body of version 1 in a plain one. For each version that strata does not know: a sound body of a version that the filesystem can hold, with only the first byte changed to it, gives `ErrCorrupt` and no plaintext. With another byte changed too, or with random bytes after it, or with nothing after it and the name of a plaintext that is not empty, the error matches `ErrNewer` and not `ErrCorrupt`, has the text of §5, and holds a `*BlockVersionError` with exactly this kind and this version. The same holds in an encrypted filesystem with the plaintext of the name after the byte. Above `MaxBody` it is `ErrCorrupt` | a read past the end, a block without a key that an encrypted filesystem serves, damage that is called newer, or a newer block that is called damaged |
| 11 | `Open` refuses a length above the kind's limit, a stream that gives one byte more or fewer, a stream that is cut, and a byte after the stream | a reader without a bound |
| 12 | A stream that would expand to far more than its length allocates no more than the length and a constant. Encrypted: and the length of the body | a bomb |
| 13 | Encrypted: a change of any one bit of a small compressed body is refused. Plain: it is refused, or gives the same plaintext. No other plaintext is ever returned | altered data that is served |
| 14 | Encrypted: a body whose tag passes and whose stream gives another plaintext is refused by the name | a fetch that trusts the tag alone |
| 15 | Fuzzing `Open` in a plain filesystem with `deflate`: no panic, and every success has its name | the one path that hostile bytes reach |
| **The encryption** | | |
| 16 | Two different streams of one plaintext give two values of `s`, two keys and two bodies. Both open | one key for two texts |
| 17 | The body that `Seal` makes equals the one that the test derives itself from the stream in it, with `textKey`, `A3` and `s` | a hash over other bytes than those that are encrypted |
| 18 | Over many blocks, versions 1 and 3 and two compressors, no key is used with two texts or two associated data | the invariant of §4 |
| **The check before an upload** | | |
| 19 | A compressor that returns wrong bytes, an error, a stream that is cut, and a stream with a byte after it: `Seal` gives version 0 or 1 without an error, the body opens, and the count rises by one each time | a block that is lost, or a consistency point that can never finish |
| 20 | A stream that does not fit is not counted. The first fault stays the first, also with many calls at once | a count that means nothing |
| **The block layer** | | |
| 21 | The reservation of a fetch and of an upload is that of §10's table, for each mode and word | memory without a bound |
| 22 | A plain `Fetch` returns memory that neither the store's reply nor the tier shares, and `Open` gets the reply itself | a cache entry that somebody else can change |
| 23 | A block that is stored with one compressor and stored again with another is read back equal, by a `Layer` that saw either `PUT` last | a repeated upload that does harm |
| 24 | After a fault, `Stats` shows the count, and the log holds one record with the key and the kind of the first block. Other blocks with a fault log nothing. After `Forget`, the first block is stored again, once with a fault and once without. Neither logs a second record | a compressor that fails in silence, and a record that is false |
| 25 | A body from the store with a block version that strata does not know: the error matches `ErrNewer` and none of the five of ADR 0063 §2. The block becomes `Suspect`, nothing is logged, cached or offered, `Damaged` does not count it, and the next `Store` uploads. From the tier: the entry is dropped and logged, `TierDamaged` counts it, and the store decides | a newer block that is called damaged, or a foreign object that is trusted |
| **Creation**, in `internal/volume` | | |
| 26 | The default, and each given value, with and without `Resume`: the rows from C1 of ADR 0067 §13 | a filesystem that compresses although nobody asked |
| 27 | A start block with a block version that strata does not know gives text 4. One whose body holds another stream is accepted: the row from C2a and C2b of ADR 0067 §13 | a creation that nobody can finish after an upgrade |
| **The mount**, in `internal/bucketfs` | | |
| 28 | A call that needs a block of an unknown block version gives `vfs.ErrIO`, and one record of ADR 0069 §5 with exactly `inode`, `reason` `newer`, `block`, `kind` and `block_version`. A newer inode record gives `version` and no `block_version` | an operator who cannot tell which release a block needs |

**In v0.3**, properties 8, 11 to 21, 23, 24 and 26 do not apply to a stored body or a command, since nothing is compressed. The tests of the coders alone stay (§18). §19 has
the properties of v0.3.

**What only review can show:** that `s` is computed over the buffer that is then encrypted; that the
decoder is not reached before the tag has passed; and that no text of the decoder reaches an error.

### 17. What is fixed, and what may change in a release

**With the tag of v0.3** these are fixed for format 3:

- block versions 0 and 1, and their layouts of §3;
- the `compression` line, its two words and its place;
- what `Open` of v0.3 accepts and refuses: the table of C2a in §18, and the test of §5.

**With the first release that compresses** the rest follows:

| Fixed for format 3 | Free in any release |
|---|---|
| Block versions 2 and 3, and their layouts of §3 | The level of the compressor |
| Raw deflate as RFC 1951 defines it | The compressor, and its exact output |
| `textKey`, `A3`, `s` and the key of §4 | The limit of 1/8 |
| | Which kinds a plain filesystem compresses |
| What `Open` accepts and refuses (§5) | The memory constants and the pools |

**Until each release only the owner's decisions bind**, and §18 says what can still change.

**Another method is not free.** It needs a new block version and a new level (§7).

**Which kinds an encrypted filesystem compresses is not free.** The warning was given for `data`
alone, and the owner decided that only `data` is compressed (§8). To compress another kind, the owner
must decide again.

### 18. The pull requests

**C1 and C2a are on `main` and are part of v0.3. C2b and C3 come with the next release**, after the review of §4 (*Context*, 2026-12-29). What
C1 brought and v0.3 does not need is said in §19.

| PR | What it holds | Waits for |
|---|---|---|
| C1 | The `compression` line, `Compression`, the coders with the compressor of §14, and the choice at creation in `internal/volume`. No body changes yet | nothing. It is on `main` since 2026-12-25 (#306) |
| C2a | The version byte in both sealers: 0 in the plain one and 1 in the keyed one. The refusal of every other version, with the test of an unknown one. In the block layer: what follows from `ErrNewer`, and no copy before `Open`. `BlockVersionError`, and its attribute in the log of `internal/bucketfs` | C1. It is on `main` |
| C2b | Version 2 in the plain sealer and version 3 in the keyed one, `textKey`, the choice of §8, and the count of faults. Also the level that brings them, and the choice at creation again | C2a, the security review of §4, and the ADR of the level (§19) |
| C3 | `CompressFaults` in the interface `Sealer`, and the rest of the block layer: the reservations for `deflate`, the count in `Stats` and the record | C2b |

**C1 did not wait for the security review of §4.** It holds nothing of §4: no `textKey`, no `s`, and no
compressed body. The new line is under the `check` of ADR 0062 §6, as every line is. If the review
changes §4, C1 stays as it is.

**C2a does not wait for that review, and C2b does** (*Context*, 2026-12-29). C2a holds no `textKey`, no `s` and no compressed
body. It encrypts as ADR 0062 §3 says, with the key, the nonce and the associated data that the code had before it. Only
the place of the ciphertext in the body moves by one byte.

**What C2a does with each version.** It knows only versions 0 and 1:

| The filesystem | Version 0 | Version 1 | Versions 2 to 255 |
|---|---|---|---|
| Plain | accepted, for every kind | `ErrCorrupt` | the test of §5 |
| Encrypted | `ErrCorrupt` | accepted, for every kind | the test of §5 |

- **The word of the compression changes nothing in C2a.** The table is the same for `none` and `deflate`.
- **The test of §5 has no step 2 yet**, since that step takes the rest as a compressed body. A rest that is sound as version 0 in a plain
  filesystem, or as version 1 in an encrypted one, gives `ErrCorrupt`. Any other rest gives `ErrNewer`.
- **Versions 2 and 3 are therefore called newer**, unless only the first byte is wrong. To this code they are newer. The error
  has the text of §5, with the number 2 or 3. C2b knows them, and §5 has its table.
- **The other rules of §5 hold.** A body of 0 bytes, a body above `MaxBody`, and a body of version 1 below 17 bytes
  give `ErrCorrupt`. An error of Go for a key or a cipher is returned as it is.

**What `Seal` does in C2a.** It writes version 0 in a plain filesystem and version 1 in an encrypted one, for every kind and with both
words. So a filesystem that says `compression deflate` compresses nothing in v0.3. Nothing reports that: §9 counts only a compressor
that failed. No command makes such a filesystem (§19).

**Why two things of C3 come with C2a.** Until C2a, the sealers never give `ErrNewer`. With C2a they do, and the block layer of
today would do too little with it:

- **What it does with `ErrNewer` today.** It gives the error to the caller, as `ErrNewer` and not as damage. It counts, logs
  and caches nothing. It fires no event, so the block keeps its state. Nothing calls a sound newer block damaged, nothing
  uploads over it because of the error, and nothing deletes it.
- **Where that is too little.** An object that was overwritten with random bytes has a first byte from 2 to 255 in 254 of 256
  cases. Before the version byte, that body was damage and the block became `Suspect`, so the next `Store` of the content repaired it
  (ADR 0040). With the version byte and without the event, a mount that has the block as `Known` would never upload it again. That
  would be a step back. So property 25 comes with C2a.
- **An upload over a newer block is then possible**, when equal content is stored. It puts version 0 or 1 there. Every release reads
  these, and the content is the same (§11). A writable mount refuses a level that it does not know, so on a sound filesystem it
  meets no newer block version at all (ADR 0063 §2).
- **From the flash cache**, the entry is dropped and logged, and the store decides.
- **The copy.** `Open` now copies a plain body itself (§10). A second copy in the block layer would break the reservation of
  twice `MaxBody`, since three buffers would live at once. So property 22 comes with C2a too.

**The rest of C3 waits.** Until C2b nothing is compressed, so twice `MaxBody` is right for both words. There is no fault to
count.

**A filesystem that a build after C2a makes, v0.3 included,** is a sound filesystem of format 3 at level 1:

- **All its blocks have version 0**, or version 1 if it is encrypted, whatever its word says.
- **Every later release reads it.** None compresses in it while it stays at level 1 (§19).
- **It is lost if the audit changes version 1 and it is encrypted**, as the next part says. That can happen only before the tag of v0.3.
- **A filesystem from before C2a cannot be read after it.** No command could make one: `strata create` joins the commands
  after C2a (ADR 0069).

**What must hold before the tag of v0.3.** No release may write format 3 before both hold:

1. The audit before the release has answered the question of §4 for the block versions 0 and 1, and its findings are answered.
2. `strata admin create` makes only filesystems with `compression none` (§19). Part K8 of ADR 0070 brings that.

This replaces the list of 2026-12-29 with four points, which also had the review of all of §4, C2b and C3 (*Context*). **These three must hold before the
tag of the release that compresses**, with the ADR of its level.

> **Caution:** if the audit changes the encryption of version 1, the bytes of format 3 change once more. Every encrypted filesystem that a
> build from `main` made before that is then lost. Its number would still be 3, and each block would look damaged. Copy the
> files out with the old build first. No release has made such a filesystem.

**The properties of §16 and the parts:**

| Part | Properties |
|---|---|
| C2a | 6. 7, and also that data under `deflate` has version 0 or 1, which C2b changes. 9 and 10 for versions 0 and 1, by the table of C2a above. 22. 25. The first sentence of 27. 28 |
| C2b | 8. 9 for versions 2 and 3. The rest of 10. 11 to 20 through the sealers. The second sentence of 27 |
| C3 | 21, 23 and 24 |

**The files of each part:**

| | Code | Tests that change | New tests |
|---|---|---|---|
| C1 | `internal/seal`: `config.go`, `seal.go` for comments, and the new `compression.go` and `deflate.go`. `internal/volume`: `create.go` and `judge.go` | `internal/seal`: `helpers_test.go`, `config_test.go`, `derive_test.go`, `golden_test.go`, `dirhash_test.go`, `key_test.go`, `key_concurrent_test.go`, `fips_test.go`, `encrypted_test.go`, `plain_test.go`, `fsinfo_vectors_test.go`. `internal/block`: `layer_fake_test.go`, `layer_test.go`. `internal/dir`: `helpers_test.go`. `internal/volume`: `helpers_test.go`, `helpers_create_test.go`, `helpers_run_test.go`, `create_test.go`, `judge_test.go` | Properties 1 to 5 and 26. For the coders alone: 8, 11, 12, 19 and 20 of §16, in `internal/seal/deflate_internal_test.go` |
| C2a | `internal/seal`: `seal.go`, `plain.go`, `keyed.go`, `compression.go`, and `deflate.go` for one name. `internal/block`: `fetch.go`; `layer.go`, `store.go` and `knowledge.go` for comments. `internal/bucketfs`: `errors.go`. `internal/inode`: `edit.go` for one comment | `internal/bucketfs`: `errors_test.go`. `internal/seal`: `helpers_test.go`, `derive_test.go`, `golden_test.go`, `encrypted_test.go`, `plain_test.go`, and `config_test.go`, `key_test.go`, `key_material_test.go`, `key_concurrent_test.go` where they hold a body or a `MaxBody`; `deflate_internal_test.go` for the name `compressedLimit`. `internal/block`: `layer_fake_test.go`, `layer_test.go`, `layer_flight_test.go`, and `layer_store_test.go`, `layer_stats_test.go` where they count bytes. `internal/point/bucket_test.go`. `internal/volume`: `helpers_create_test.go`, `judge_test.go`. `internal/dir`: `splice_lost_test.go` for one comment | The row of C2a above. New: `block_version_test.go` and `block_version_internal_test.go` in `internal/seal` |
| C2b | `internal/seal`: `seal.go`, `plain.go`, `keyed.go`, `compression.go` and `deflate.go` | `internal/seal`: `block_version_test.go`, `block_version_internal_test.go`, `helpers_test.go`, `derive_test.go`, `golden_test.go`, and `key_material_test.go` for `textKey`. `internal/volume`: `judge_test.go` | The row of C2b above |
| C3 | `internal/seal/seal.go`. `internal/block`: `layer.go`, `fetch.go`, `store.go`, `stats.go`, `knowledge.go` for comments | `internal/block`: the `layer_*_test.go` files that count a reservation | The row of C3 above |

**Why the existing tests change:**

- **C1.** The two constructors take a third fact, and `Config` has a new field that is never 0. Four files hold the
  bytes of G2 or G3: in `internal/seal`, `helpers_test.go` and `dirhash_test.go`; in `internal/block`,
  `layer_test.go`; and in `internal/dir`, `helpers_test.go`. G7, G8, V3 and V4 follow from G2 and G3, in
  `helpers_test.go` and `fsinfo_vectors_test.go` of `internal/seal`.
- **C2a.** Each body gets a byte in front. So the bodies of G4 and G10, the digests of G5, and every `MaxBody`
  change. In `internal/volume`, the limit in the recorded fetch of a start block changes from 65,536 and 65,552 to
  65,537 and 65,553. A test that compares a stored plain body with its plaintext must skip the byte. A plain fetch copies in
  `Open`, and one flight reserves 2 bytes more.
- **C2b.** `Seal` gives version 2 or 3 for data that shrinks under `deflate`, where the tests of C2a want version 0 or 1. `Open` knows
  versions 2 and 3, which the tests of C2a take as unknown.
- **C3.** The reservations of §10 replace twice `MaxBody` with `compression deflate`.
- **`internal/fsinfo`, `internal/tree`, `internal/inode`, `internal/dir` and `internal/change` have nothing to change**, neither
  code nor tests. The two exceptions are one comment in `internal/inode/edit.go` and one in `internal/dir/splice_lost_test.go`. Both say *form*
  for the first byte of a body, and C2a changes them.

**The golden values.** C1 changed no value of ADR 0062 §14, and not K1 of ADR 0066 §12: the key and the id did not
change. Four values of ADR 0067 §13 did change, because the header of `fsinfo` holds the digest of the configuration object.
The session computed them again on 2026-12-25, and ADR 0067 §13 has them and says how. Since C1, the tests on `main` pin the new
values, in `internal/seal/fsinfo_vectors_test.go`. These are the inputs:

| Value | Inputs |
|---|---|
| V3, the SHA-256 of 1,036 bytes, and its last 16 bytes | The payload V1; `K` = `seq(0x00, 32)`; `id` = `seq(0xa0, 32)`; `r` = `seq(0xc0, 32)`; the SHA-256 of the present G2 object, `f86551227f06b3434b7046f472e8b7208bbf603130370daf5f28df89b1151d5c` |
| V4, the SHA-256 of 1,020 bytes, and its last 32 bytes | The payload V1; the same `id`; the SHA-256 of the present G3 object, `c115fa7c11a5df691520efed07846e204f6abeeac2e63d4b7c29017db2941c7e` |

**C2a needs no new computation.** ADR 0062 §14 has every value. These are the ones with a block version, and all are of encrypted blocks.
So their first byte is 1. The bytes after it are those of 2026-12-21. `K` is `seq(0x00, 32)`, and `id` is `seq(0xa0, 32)`:

| Value | Inputs |
|---|---|
| `G4.P0.*.body` and `G4.P1.*.body`, for the four kinds: 8 values | `K`, `id`; `P0` is empty, and `P1` is the 6 bytes `strata` |
| `G5.P2.indirect.rest-sha256`, over the 65,552 bytes after the version byte | `K`, `id`; `P2` = `pat(65536)` as `indirect` |
| `G5.P3.data.rest-sha256`, over the 1,048,592 bytes after the version byte | `K`, `id`; `P3` = `pat(1048576)` as `data` |
| `G10.body` | `K`, `id`; `P0`, sealed with the key and the associated data of `P1`'s name as `data` |

G13 to G15 are of compressed blocks, so they wait for C2b. Those of version 3 are computed after the review of §4.

**Part P7 of ADR 0067 waited only for C1.** Between C1 and C2a a creation stores a block without a version byte. No user can reach
that code: `create` joins the list of commands with ADR 0069, after C2a.

C1 and C2a change nothing that a user of a release sees, so `CHANGES` gains no line (ADR 0061 §12).

### 19. What v0.3 does, and what it keeps open

**v0.3 has no compression.** `Seal` makes versions 0 and 1 alone, and `Open` expands nothing. §18 has the table of what its `Open` accepts.

**`strata admin create` gives every new filesystem `compression none`:**

- **`--compression none`** is accepted, and changes nothing. The flag stays, because the next release only gives it another value. A script can already say
  what it wants.
- **`--compression deflate`** is an error of the command line, with status 2, also with `--resume`. No bucket is opened and no key file is read or made.
  ADR 0067 §6 has the text.
- **The warning of §6 and its place in the help are not in v0.3.** A text about what compression shows would only confuse. §6 keeps it for the next
  release, exactly.
- **`--resume` refuses a `strata-config` that says `deflate`**, with text 29 of ADR 0067 §6. Only a later release can have left one. v0.3 would finish the
  creation as a filesystem that says `deflate` and compresses nothing.

**A filesystem whose `strata-config` says `deflate`** can come from a later release. No release up to v0.3 makes one, and neither does any command on `main`
today. **The level decides what v0.3 does with it, and never the word:**

| The level | A writable mount | A read-only mount | `info` | `check` |
|---|---|---|---|---|
| Above 1 | Refused, with the text of ADR 0067 §1 for the level | Works, with the warning of ADR 0067 §1. A compressed block gives `vfs.ErrIO`, and the log names its version | Works, with the same warning. It prints the word | Works, with the same warning. A compressed block is `newer`, and not damage. The run never ends as intact |
| 1 | Works | Works | Works | Works |

- **Why v0.3 may write at level 1 beside the word `deflate`.** At level 1 no block is compressed, whatever the word says. So v0.3 can read every block, and
  every release can read what v0.3 writes. Nothing there is newer than v0.3.
- **This keeps the owner's rule** that an older release only reads, and that it is clear that some data may be unreadable to it (ADR 0067 §1). The refusal
  and the warning come from the level, and v0.3 has both already.
- **If the block of the root directory is compressed**, v0.3 cannot mount the filesystem, not even read-only. The text is `B: the root directory cannot be
  read: ` and the error of §5. ADR 0067 §1 has this consequence. `info` and `check` are the exception to their column then, since they refuse what a
  read-only mount refuses (ADR 0070 §4). `info` prints its lines, then this error, with status 1. `check` prints only this error, with status 1: no line
  `newer` and no result.
- **The word `deflate` stays known.** If v0.3 took it for damage, it would tell the owner of a sound filesystem of a later release to restore
  `strata-config` from a copy.

**The rule that carries all of this, for every later release: a compressed block is stored only in a filesystem of a level above 1**, whatever the word
says. A release that compresses creates such a filesystem at that level, or raises the level first (ADR 0067 §1, rule 2). v0.3 cannot enforce it.

**What the next release can choose**, in the ADR of its level:

1. **Compression only in new filesystems.** They have the word `deflate`, and the new level from their creation.
2. **Compression in existing filesystems too.** The operator raises the level by a command, and says there if the filesystem compresses. That answer is
   in the bytes that the level adds to `fsinfo` (ADR 0067 §1, rule 4). The word cannot carry it: `strata-config` never changes, and `fsinfo` holds its
   digest. The command can also show the warning of §6 before the first block is compressed.

**What v0.3 must bring for both, and has.** After the tag nothing can be added to it:

| What the next release needs of v0.3 | Where v0.3 has it |
|---|---|
| Every block says how it is stored | The version byte, in each block that v0.3 writes (§3) |
| v0.3 calls a block of version 2 or 3 newer, and never damaged, also if the word is `none` | The test of §5 in C2a, which does not look at the word |
| That test is never wrong for a sound block of version 2 or 3 | Below |
| The length of such a block is no damage | It is at most `MaxBody` for the kind, since it saves an eighth (§8) |
| A writable v0.3 stays away, also one that runs while the level rises | The level (ADR 0067 §1, §8) |
| A read-only v0.3 goes on, and says that data may be unreadable | The warning, once at `Warn` (ADR 0067 §1, §9) |
| A place for a setting that v0.3 passes over | The bytes after the retained roots, up to 47,340 of them (ADR 0067 §4) |
| Both words are sound in `strata-config` | §6 |
| A creation of the next release that was cut short is not finished by v0.3 | Text 29 if the word is `deflate`. Else an object that v0.3 refuses, directly after `strata-config` (ADR 0067 §2) |

**Why the test of §5 is right for versions 2 and 3.** v0.3 takes the rest of the body as version 0 in a plain filesystem, and as version 1 in an encrypted one:

- **Version 2.** The rest is `length ‖ Z`, which is shorter than `P`. It could pass only if it had the same SHA-256 as `P`.
- **Version 3.** The rest is `s`, a ciphertext and a tag. v0.3 opens it with the key of version 1 and other associated data, so the tag fails, but for a
  chance of 1 in 2^128.

**Nothing is missing.** Two things follow that no byte in v0.3 can change, and the ADR of the level must weigh them:

- **A plain filesystem that compresses its inode-file blocks** soon loses the read-only mount by v0.3, since the root directory's record is in such a
  block. If only `data` is compressed, v0.3 keeps every directory and every small inline file. The ADR must put this to the owner (ADR 0067 §1).
- **Equal content that is stored again** can replace a regular block with a compressed one, also under an old file (§7). v0.3 can then no longer read it.

**One raise can bring several things.** A user can go back to no older release after it. So the next release should put all that needs a level into one.

**The code that v0.3 has and does not use.** C1 brought the coders in `internal/seal/deflate.go`, with their tests. They stay, since C2b needs them as they
are, and removing them would lose a review. No body that anybody stored reaches them. `CreateOptions.Compression` goes instead (§14): it is an interface,
and a field with one allowed value only invites a wrong one.

**The properties of v0.3:**

| # | Property | The defect it catches |
|---|---|---|
| 29 | Each creation, plain and encrypted, gives `compression none`, and so does the `strata-config` that is stored | a filesystem that promises what v0.3 cannot do |
| 30 | `--resume` with a `strata-config` that says `deflate`, in both modes: text 29 of ADR 0067 §6, and nothing is written. With another chunk size too: text 9. In a bucket that is refused for another reason: that reason | a filesystem that says `deflate` and compresses nothing |
| 31 | `Open` of `internal/volume` with `deflate` at level 1, plain and encrypted: it succeeds, also writable, and no record speaks of the word. At level 2: the refusal and the warning of the level | a second gate, or a word that is called damage |
| 32 | `--compression deflate`, with and without `--resume` and `--key-file`: status 2, the text of ADR 0067 §6, and no bucket and no key file is touched. `--compression none`: as without the flag. The help has no word of the warning | a late refusal, or a promise in the help |

Part K8 of ADR 0070 builds it, with the tests 29 to 32.

## Assumptions

Each is my judgement, unless it says otherwise. The owner's choices and decisions are in *Context*. Numbers 6 and
7 were about the first text of §7, and are replaced. 18 to 25 are of 2026-12-25, and 26 to 47 of 2026-12-29. 31 to 39 came with the block
version, and 40 to 47 with the smaller scope of v0.3.

1. **The name is that of the bytes before compression** (§1). ADR 0062 §12 asked for the bytes after
   it. It wanted one key for one text, and §4 gives that in another way.
2. **One byte in front of every body** (§3), also with `compression none`. That it is the block version, with 0 for a regular block and 1 for
   an encrypted one, is the owner's decision of 2026-12-29.
3. **The length has 4 bytes, and is encrypted** (§3, §4). It could stay in the clear. Then R would see
   the exact length of the last chunk of each file.
4. **The construction of §4.** That the key of a compressed block also depends on its stored bytes is the
   owner's decision of 2026-12-25. The second reader of the plan proposed the construction, in place of my
   nonce from an HMAC. The label texts, the 32 bytes of `s`, and that the reader does not compute `s` again
   are mine. The security review of §4 is still open.
5. **Version 1 keeps the key and the associated data of ADR 0062** (§4). The version byte could be in the label, and so in both. But the
   vectors and the review of ADR 0062 §3 and §4 hold as they are, and I see no gain. The audit before v0.3 decides it.
6. **What the word means at a later level** (§7). This is no assumption any more. The owner confirmed it on 2026-12-25
   (*Context*). For the word `none` the next release settles it anew (§19).
7. **An unknown word is damage** (§7). The owner confirmed this on the same day. That it has no error value of its own
   in Go is mine.
8. **Which kinds a plain filesystem compresses** (§8). That an encrypted filesystem compresses `data` alone is the
   owner's decision of 2026-12-25.
9. **1/8, and that it counts the whole body** (§8). The measurements would allow 1/16 or 1/4 too.
10. **Level 1** (§8).
11. **A fault leads to a block without compression, and one block is logged, once for each `Layer`** (§9). The name of the
    first fault is kept in the sealer, because the caller of `Seal` cannot tell a fault from a block that
    does not shrink. The limit to one record is a flag, with an exemption (§15).
12. **131,072 and 1,376,256 bytes for the state of the coders** (§10). They are the measured sizes, rounded
    up. Another version of Go can need more. Only 1.24.0 and 1.27.4 were measured.
13. **Nothing raises `FetchBytes` or `UploadBytes`** (§10).
14. **The place of the line, after `encryption`** (§6).
15. **The zero `Compression` is not valid** (§14).
16. **A panic in the compressor is not caught** (§9). To go on after one could hide a fault in memory.
17. **The parts, and their order** (§18).
18. **The test of an unknown block version** (§5): that strata tries the versions that the filesystem can hold on the rest of the body, and
    calls a sound rest damage. ADR 0067 §3 asked only that damage is not called newer where the two can be told apart.
19. **The error for an unknown block version names the kind and the number** (§5). The number is one byte that
    strata parsed, so ADR 0062 §13, invariant 12, allows it.
20. **A block of an unknown block version becomes `Suspect`, with no record and no count as damage** (§5, §16, property 25). From
    the flash cache it is dropped, as damage is.
21. **`dirent` is not compressed in a plain filesystem** (§8). ADR 0066 §10 had said it. The reasons are mine.
22. **The zero `Compression` in `CreateOptions` means "not given"** (§14), as 0 does for `MaxChunk`. The default is in
    `internal/volume`.
23. **With `--resume`, the compression is judged last, after the chunk size** (ADR 0067 §6), and the wording of text 23.
24. **When the warning is due** (§6), and the text for another word after `--compression` (ADR 0067 §6).
25. **The third rule for a later block version** (§3, ADR 0067 §3). It is the session's ruling, after a review.
26. **Where C2 is cut** (§18). The owner decided that the byte comes first, with nothing compressed. That properties 22 and
    25 move from C3 to C2a is mine.
27. **Versions 2 and 3 are judged as unknown in C2a** (§18), also where the word says `none`. To call them damage could be wrong for a body
    that C2b makes. v0.3 has this state, and needs it (§19).
28. **Nothing tells the user that a filesystem with `deflate` compresses nothing at level 1** (§18). No command makes such a filesystem
    (§19).
29. **Version 1 is judged before the tag of v0.3** (§4, §18), since it can never change after it. Until the scope was cut, that was part of the review of
    all of §4. The owner was told that the audit before the release answers it (*Context*).
30. **`BlockVersionError`, its two fields, and the attribute `block_version`** (§5, §14). The other way was a record without the number. But
    the number says which release can read the block, and nothing else in the log has it: the block layer writes no record for a newer block
    (§16, property 25). `block_version` is not `version`, because the numbers of the two count different things. A block can have block
    version 4 and hold a node of version 1. The record of `internal/point` for a block that a creation goes on without stays without the
    number, since no call fails there.
31. **2 is a compressed block, and 3 is a compressed and encrypted one** (§3). The owner decided that they take the next numbers. The order of
    the two is mine.
32. **Each combination has its own number** (§3). It follows from the owner's "one number describes the whole layout". There are no bits
    with a meaning of their own.
33. **A known version that the filesystem cannot hold is damage, and nothing after the byte is read** (§5). The owner decided that it is
    refused. The other way was to look if the rest is sound. It would change no answer, since both give damage.
34. **An unknown version is tried only as the versions that the filesystem can hold** (§5). So the rest of a regular block behind an unknown
    byte is called newer in an encrypted filesystem, and not damaged. It is refused in both cases.
35. **The names** (§14): *block version* in all texts, `BlockVersionError` with the field `Version`, and `compressedLimit`. In Go and in the
    log the short word *version* alone stays with records and nodes.
36. **`textKey`, the label `strata/3/text`, and `block-3/`** (§4). The old names were `formKey`, `strata/3/form` and `block-1/`. No code had
    them. A label with the word *form* would keep a word that nothing else uses. The security review judges them with the rest of §4.
37. **G5 pins the digest of the bytes after the version byte** (§18, ADR 0062 §14), and the byte itself apart. So its values are those that
    two programs computed on 2026-12-21, and nobody has to compute them again if a number changes.
38. **Level 1 has the block versions 0 and 1** (§3). Until the scope was cut it had 0 to 3. If it kept 2 and 3, a filesystem of level 1 could hold blocks
    that v0.3 cannot read, and v0.3 would mount it for writing.
39. **The encryption is judged before the compression** where two texts of damage are true (§14). The other order would do as well, but a pinned
    text needs one.
40. **The flag `--compression` stays in v0.3, with one value** (§19). The other way was to leave it out. `--compression deflate` would then be an unknown
    flag, and the owner was told of a clear message.
41. **The word `deflate` is no gate** (§19). The level alone decides. *Alternatives considered* has the other way.
42. **`--resume` refuses a `strata-config` with `deflate`** (§19), and that this comes last, after the chunk size.
43. **A compressed block needs a level above 1** (§19). It binds every later release, and only review can hold it.
44. **The field `CreateOptions.Compression` goes, and the coders of C1 stay** (§19).
45. **The version bytes 2 and 3 stay kept for the two compressed blocks** (§3), although their layouts can still change.
46. **The words of the question for `security-auditor`** (§4), and that it is asked in the audit of the whole release and not in a review of its own.
47. **"The next release" is v0.4** where a plan names it. The owner said "the next release".

## Alternatives considered

- **A byte that says only how the plaintext is compressed**, with the encryption read from `strata-config` alone. That was the *form* of
  the first text: 0 as it is, and 1 deflate. A reader then needed two facts to know the layout. A new method of encryption would have
  needed another place. The owner chose the block version on 2026-12-29.
- **A regular block accepted in an encrypted filesystem**, since the byte says how to read it. The name is a keyed hash there, so a false
  plaintext would still be refused. But the name alone would then guard the block, and strata would hash bytes that no key protected. The
  owner decided that such a block is refused.
- **The version byte in the label of version 1 now** (§4), and so in its key and its associated data. It would change what the review of ADR
  0062 saw, and before the new review. §4 has the costs.
- **The version byte in the associated data of version 1 alone.** One key would get two associated data, which is not safe (§4).
- **Name and encrypt the bytes after compression**, as ADR 0062 §12 proposed. One key would again have
  one text, with no `s`. But a name would then depend on the compressor. After an upgrade of Go,
  equal content would get new names, and everything that is written again would be stored again. Each
  consistency point would also have to compress before it could name.
- **Pin the compressor's output**, by keeping a copy of one version in the repository. The owner asked if this
  is possible on 2026-12-25, and then decided to keep §4 (*Context*). The name would then fix the stored bytes, and
  §4 would need no `s`. A changed compressor could still come, as a new block version with its own keys. These are the
  reasons against it:
  - It saves only 32 bytes for each compressed block: 4 extra bytes for the length, against 36 with `s`.
  - The repository would need a copy of Go's compressor. The package `compress/flate` of Go 1.27.4 has 4,576 lines
    without `inflate.go`, as the session counted. strata would need only a part of them.
  - The safety of the encryption would rest on output that never changes. A small edit, or a difference between
    processors, could change it without a sign. Then one key would encrypt two texts.
  - Deduplication gains nothing, since the name is that of the plaintext in both ways.
- **A nonce from an HMAC, in place of `s`.** The key would come from the kind, the name and the block version,
  and the nonce would be the first 12 bytes of an HMAC over the text. It was my first proposal, and no
  break was found in it:

  | | A nonce from an HMAC | `s` in the key (chosen) |
  |---|---|---|
  | Extra bytes for each body of version 3 | 33 | 53 |
  | Two texts of one block | one key, two nonces | two keys |
  | What a collision needs | 96 bits, within one block | 256 bits |
  | The rule for the reader of the code | two ways to be safe | one way: one key, one text |

  The rest of format 3 has one key for one text and a zero nonce. 20 bytes for a block are a small
  price for one rule. It is also the pattern of `fsinfo` in ADR 0062 §5, with a computed value in place
  of the random `r`.
- **A random value in place of `s`.** It is safe too. But an upload that is repeated by the same build
  would then have other bytes each time, and nothing is gained for it.
- **AES-GCM-SIV.** It does what §4 does, in a standard form. Go's standard library does not have it (ADR
  0062, *Alternatives considered*).
- **The block version in the reference, and not in the body.** The reader would know it before the fetch. But
  a reference is part of a parent block. So the parent's name would depend on the compressor.
- **Object metadata for the block version.** Some stores lose it in a copy (ADR 0062 §6).
- **zstd now.** It compresses better at the same speed. The standard library of Go 1.27 does not have it. A
  proposal to add it is accepted, and is not built (*Sources*). A module outside the standard library
  is the owner's decision, and the owner chose deflate.
- **Compression below strata**, by the store. A store cannot compress ciphertext. Whether the owner's
  ECS compresses plain objects was not looked at.
- **A new format number for each algorithm.** A release that reads only format 3 would refuse the whole bucket. A new
  release would need both formats in its code. The level does it with less (§7).
- **A new word in `strata-config` for each algorithm.** The first text of this ADR said this. The word never changes, so
  an existing filesystem could never take up a new method. An older release would refuse the whole filesystem, although
  it can read each block of a version that it knows. The owner chose the level on 2026-12-25.
- **An error of its own for an unknown word**, `ErrUnknownCompression`. It would say that a newer release is needed. It
  has a use only if a later release breaks the rule of §7 and writes a third word. Then the text for damage gives the wrong
  advice, and v0.3 cannot be corrected. But a change that needs a third word has a clear way already: a new format number,
  which every release reports by its number. An unknown `encryption` value has no error of its own either.
- **Call every unknown block version newer**, with no look at the rest. One changed bit in the first byte would then be reported
  as a newer release, and `verify` alone could tell. The look costs at most one attempt for each version that the filesystem can hold.
- **Compress a filesystem that was created with `none`, after a level is raised.** The operator chose no compression. In an
  encrypted filesystem they did not see the warning, since `none` shows none. Since 2026-12-29 the first reason is gone for a filesystem of v0.3, and a
  command could show the warning. So the next release decides this again (§19).
- **A gate of v0.3 on the word `deflate`**: read-only, with a warning of its own. It would refuse to write to a filesystem of level 1 that v0.3 can read
  whole. At a higher level it would say again what the level says. And it would not help a filesystem with `none` that switches compression on later.
- **Versions 2 and 3 in level 1, and the promise that v0.3 only reads a filesystem with `deflate`.** Then the word would be a second level, and could not
  cover option 2 of §19.
- **Code in v0.3 that expands compressed blocks, and none that makes them.** Every later filesystem could then be read by v0.3. But the layout of version
  3 would be fixed before the review of §4, and that review is what the owner moved.
- **Return an error when the check before an upload fails.** §9.
- **No check before an upload.** It would double the speed for data that shrinks. The compressor of Go is
  well tested. But a fault would lose data, and nobody would see it until the next read.
- **Reserve by the true sizes.** An upload could give back memory once it knows that a block does not
  shrink. The scheduler has no such step, and at the default chunk size the slots bind first.
- **`compression none` without the version byte.** §3.

## Consequences

**Of the smaller scope of v0.3:** a filesystem of v0.3 stores text and tables at their full size. If the next release lets it compress, old data stays as it
is until it is stored again. v0.3 can then only read that filesystem, and not all of it. The rest of this section is about the release that compresses.

**Better:**

- Text, tables and program output take a fifth to a half of their size, on the wire and in the
  bucket. As long as no block is deleted, that also holds for every superseded block of data.
- In a plain filesystem, inode-file blocks take about a third.
- A better compressor for deflate can come in any release. zstd can come with a new level, also to a filesystem that
  exists and was created with `deflate`.

**Worse:**

- Data that shrinks costs processor time. An upload compresses and expands it. For Go source that is
  about 4.4 ms for each MiB, or 227 MiB/s for one core, before hashing. For the detector data it is
  113 MiB/s. Both are derived from the table in *Context*.
- A cold read of such data waits 2 to 5 ms more for each chunk of 1 MiB. A cached block costs nothing
  more, since the cache holds plaintext.
- An encrypted filesystem with large chunks and `deflate` runs fewer requests at once (§10).
- The decoder of Go is reached by bytes that somebody else can choose, in a plain filesystem.
- One block can have several valid bodies. So the bucket cannot be checked by comparing bodies.
- An operator who wants compression in an encrypted filesystem must weigh the warning, and cannot
  change the choice later.

**No gain:** videos, pictures and most floating-point numbers. The owner expects many of these.

**Now hard to change:** what §17 calls fixed, with the release that it names.

## What this does not decide

- **Whether a filesystem that v0.3 made can switch compression on**, and how (§19). The ADR of the level that brings compression.
- **What that level is**, and what else it brings. The same ADR.
- **The text of the README.** ADR 0069. Its promise in *Compatibility* needs no exception for compression (§7).
- **Whether the flash cache copies a body that it keeps, or charges its capacity** (§10). ADR 0072.
- **What `info` and `verify` say about compression.** ADR 0070. Neither needs the key to read the line.
- **Regrouping the bytes of numbers before compression.** In the measurement, float32 went from 99.8% to
  53.8%, and float64 to 75.3%. It needs a new block version and a new level, and a way to tell which data holds
  numbers.
- **zstd.** It needs a new block version, a new level, and either Go's own package or the owner's decision on a
  module.
- **Another method of encryption.** It needs a new block version and a new level, and an answer for `strata-config`.
- **Which block version a writer uses at a later level**, and whether the operator can choose. The ADR of that level (§7).
- **Whether a writer at a later level avoids replacing a body of an old version** with one of a new version. The ADR of that
  level must answer it (§7, §11).
- **Whether the byte count of a bucket is shown to users.** ADR 0070.

**What was not measured:** zstd, which needs a download and so the owner's decision; and the owner's own
data.

## Sources

Fetched on 2026-12-23 and 2026-12-24 through a tool that summarises what it fetches, unless the entry
says otherwise.

- Go 1.27 release notes: <https://go.dev/doc/go1.27>. "Compression speed is improved in Go 1.27. The
  exact encoded output from Writer may be different from Go 1.26 as a result of the encoder
  implementation change." (§1, §11)
- Go 1.24, package `compress/flate`: <https://pkg.go.dev/compress/flate@go1.24.0>. "If r does not also
  implement io.ByteReader, the decompressor may read more data than necessary from r." "Any trailing
  data after the final block is ignored." So strata looks for such data itself. `Reset` makes a writer
  "equivalent to the result of NewWriter". (§5, §10)
- Go 1.27.4, `src/compress/flate/inflate.go`, read in the installed release on 2026-12-24. With an
  `io.ByteReader`, the decoder takes one byte at a time, and none after the last one that it needs. It
  drops the unused bits before a stored block, and does not look at them. So a changed bit there gives
  the same plaintext (§16, property 13).
- RFC 1951, *DEFLATE*: <https://www.rfc-editor.org/rfc/rfc1951.txt>. §3.2.3 for the header of a block, and
  §3.2.4 for a stored block: "Any bits of input up to the next byte boundary are ignored." §2: the
  format "limits distances to 32K bytes and lengths to 258 bytes". (§3, §12, §16)
- RFC 1813, *NFS Version 3*: <https://www.rfc-editor.org/rfc/rfc1813.txt>, `fattr3`. "Used is the number of
  bytes of disk space that the file actually uses". (§13)
- Go issue 62513, a proposal for `compress/zstd`: <https://github.com/golang/go/issues/62513>. It is accepted
  and open. Only its first comments could be read. (*Alternatives considered*)
- `github.com/klauspost/compress/zstd` v1.21.0: <https://pkg.go.dev/github.com/klauspost/compress/zstd>.
  "Any release, including a patch release, may change the output". So §4 would be needed for zstd too.
  (*What this does not decide*)
- **Secondhand.** Y. Gluck, N. Harris and A. Prado, *BREACH*, 2013:
  <https://css.csail.mit.edu/6.566/2014/readings/breach.pdf>. A web search summarised it, and I did not
  open the paper. An attacker puts text into a page that also holds a secret, and measures the encrypted
  length. A right guess makes the page shorter. (§12)
- The session's measurements, as the session gave them. I did not repeat them. Those of 2026-12-24 compare
  Go 1.24.0 with Go 1.27.4: the output for 32 chunks, and the memory of the coders. All others are of
  2026-12-23. (*Context*, §5, §8, §10)

I read these at `ed4548f`: `seal.go`, `plain.go`, `keyed.go` and `config.go` in `internal/seal`; `layer.go`,
`fetch.go`, `store.go` and `stats.go` in `internal/block`; and ADRs 0045, 0061 to 0065 in the parts that this
ADR revises.

For the revision of 2026-12-25 I read at `d8fe10cd`: these packages again, the creation in `internal/volume`, their tests in
the parts that §18 names, and ADRs 0066 and 0067 in the parts that touch this one. The 4,576 lines are the session's
count.
