# 0073. A block is compressed before it is encrypted, and each body says how it is stored

**Status:** Accepted on 2026-12-24 for the owner's three choices (*Context*). The encryption of
compressed blocks (§4) waits for a security review of its own. No code of §4 is written before
that review.
**Date:** 2026-12-24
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

**What this constrains.** `internal/seal` and `internal/block`. ADRs 0061 to 0065, which are
revised with this one. ADRs 0066, 0067, 0069, 0070 and 0072, which come later. The normative text
is in `docs/DESIGN.md` §3. Nothing changes in `internal/vfs`, `internal/tree` or
`internal/inode`.

**Terms.** `P` is the plaintext of a block, as ADRs 0064 to 0066 encode it. `Z` is the raw deflate
stream of RFC 1951 that gives `P`, with no zlib or gzip header. A *body* is what the bucket stores.
A *form* says how a body holds `P`. `‖` joins byte strings, and `len(x)` is a length in bytes. All
integers are big-endian.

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
It is a line of `strata-config` (§6).

### 3. The body of a block

**Every body begins with one byte, its form.** That holds for each kind, in both modes, and also
with `compression none`:

| Form | Meaning |
|---|---|
| 0 | `P` as it is |
| 1 | `P` compressed with deflate |

```
plain, form 0:
0      1    form        0
1      n    P

plain, form 1:
0      1    form        1
1      4    length      len(P)
5      z    Z

encrypted, form 0:
0      1    form        0
1      n    ciphertext  of P
1+n    16   tag

encrypted, form 1:
0      1    form        1
1      32   s           §4
33     4+z  ciphertext  of length ‖ Z, where length is len(P) in 4 bytes
37+z   16   tag
```

- **The least body** has 1 byte in a plain filesystem, and 17 bytes in an encrypted one. Both
  are form 0 of an empty block. So a body of 0 bytes is damage.
- **`MaxBody`** is the largest plaintext of the kind and 1 byte in a plain filesystem, and 17
  bytes in an encrypted one. No body of either form may be longer:

  | | Plaintext, at most | Body, plain | Body, encrypted |
  |---|---|---|---|
  | `data`, at the default `max-chunk` | 1,048,576 | 1,048,577 | 1,048,593 |
  | The other kinds | 65,536 | 65,537 | 65,553 |

- **Why the byte is there with `compression none` too.** One layout is simpler to write, to test
  and to review than two. It costs 1 byte for each block: 1 GiB on 1 PiB of data.
- **Why a length.** The reader knows before it expands anything how much memory it needs, and
  when to stop (§5). 4 bytes hold every `max-chunk` of ADR 0062 §6.
- **A new form always comes with a new word** of the `compression` line. So no release meets a
  form that it does not know in a filesystem that it opens. Two later forms are likely: zstd, and
  the bytes of numbers regrouped by position before compression. This ADR decides neither.
- **`fsinfo` and `strata-config` are not blocks.** They have no form byte and are never
  compressed.

### 4. The encryption of a compressed block

> This section waits for its security review.

**The invariant of ADR 0062 §4 stays, in these words.** One `blockKey` only ever encrypts one text
with one associated data. In form 0 the text is `P`. In form 1 it is `length ‖ Z`.

**The problem.** The name fixes `P`. It does not fix `Z`, since two builds can compress one `P`
differently. If the key came from the name alone, two builds would encrypt two texts under one key
and one nonce. That is the failure that ADR 0062 §4 describes.

**Form 0 is encrypted as ADR 0062 §3 says, with nothing changed.** Its key and its associated data
come from the kind and the name. The name fixes the text, so the argument of ADR 0062 §4 holds as
it stands. The form byte is not in the associated data. A changed form byte leads to another key,
as shown below.

**Form 1 has a key that also depends on the exact text:**

```
A1       = "strata/3/block-1/" ‖ kind ‖ "/" ‖ name        name is its 32 raw bytes
T        = length ‖ Z                                     the exact text that is encrypted
s        = HMAC-SHA-256(formKey, A1 ‖ T)                  32 bytes, stored in the body
blockKey = HKDF-Expand(bodyKey, info = A1 ‖ s, L = 32)
nonce    = 12 zero bytes
AD       = A1 ‖ s
```

`formKey` is a new key of ADR 0062 §2, with the label `strata/3/form`. Its one use is this HMAC. The
`1` in `block-1` is the form. A later form with another text takes its own number there.

**Why the invariant holds:**

- **Within form 1.** `blockKey` and `AD` are functions of `A1` and `s`, and `s` is a keyed hash of
  `A1` and `T`. Two different texts give two different values of `s`, but for a collision of
  HMAC-SHA-256. Equal texts give equal bodies.
- **The hash input is unambiguous.** No kind holds a `/`, the name has 32 bytes, and everything
  after it is `T`. So `A1 ‖ T` can be split in one way only. `T` begins with the length, so the
  length is hashed and encrypted too.
- **Between the forms.** Both keys come from `bodyKey`, with different infos. The info of form 0
  begins with `strata/3/block/`, and that of form 1 with `strata/3/block-1/`. They differ in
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
| Change the form byte from 0 to 1, or from 1 to 0 | The key is another, so the tag fails |
| Change `s`, the ciphertext or the tag | The tag fails |
| Move a body to another name or kind | Name and kind are in the info and in the associated data, so the tag fails |
| Put back an earlier body of the same name, from another build | It opens to the same plaintext. Nothing is lost |

**What `s` shows.** It is the output of a keyed hash. Without `formKey` it looks random. Two objects
never have equal inputs, so equal values of `s` do not appear in two objects.

**The cost** is 53 bytes for a body of form 1: the form, `s`, the length and the tag. That is 36
more than form 0. *Alternatives considered* compares it with a nonce in place of `s`.

### 5. What a reader accepts

**`Open` accepts these**, whatever `Seal` would have chosen:

| The filesystem says | Form 0 | Form 1 | Any other form |
|---|---|---|---|
| `compression none` | yes, for every kind | damage | damage |
| `compression deflate` | yes, for every kind | yes, for every kind | damage |

- **Only `Seal` chooses by kind.** `Open` accepts form 1 for a `dirent` or an `indirect` block too.
  In a plain filesystem the kind is not in the name, so `Open` cannot know which kind stored a
  block (ADR 0063 §15, property 9). It also leaves the choice free for later releases (§17).
- **`Open` does not judge the saving.** A body of form 1 that saves nothing is accepted, if it
  is within `MaxBody`.

**`Open` works in this order**, and stops at the first check that fails:

1. Refuse an invalid kind and the name of 32 zero bytes, as faults of the caller.
2. Check the length of the body: at most `MaxBody` of the kind, and at least 1 byte.
3. Read the form, and check it against the table above. Check the least length of the form: 17
   bytes for form 0 encrypted, 5 for form 1 plain and 53 for form 1 encrypted.
4. In an encrypted filesystem, derive the key and check the tag. Nothing is expanded before that.
5. In form 1, check that `length` is at most the largest plaintext of the kind. Then allocate
   exactly `length` bytes, and expand into them.
6. Compute the name of the plaintext, and compare it with the name that was asked for.

A failure in steps 2 to 6 is damage, and gives `ErrCorrupt`. One case is not damage: Go refuses to
derive a key or to make a cipher (ADR 0062 §13, invariant 16).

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

**The defaults** belong to the code that creates a filesystem. `internal/seal` has no default, and
its two constructors take the word (§14):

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

The same text goes into the help of the flag and into the README. ADR 0067 builds creation, and
ADR 0069 writes the README. ADR 0067 settles the name of the flag, and whether the command also
asks for a confirmation. It also says that `--resume` keeps the word that is in the object, and
refuses a flag that differs, as ADR 0062 §9 does for `--chunk-size`.

### 7. A word that this build does not know

**A new algorithm gets a new word, and not a new format number.** A release that does not know
the word refuses the filesystem, says why, and writes nothing.

- **Why it needs an answer now.** `strata-config` is read before `fsinfo`, so a field of required
  features in `fsinfo` cannot help. The releases of v0.3 cannot be corrected later.
- **Why not a new format number.** strata reads one format. A release that writes format 4 would
  refuse every bucket of format 3, or would need both formats in the code. One more word leaves
  every filesystem of format 3 as it is.
- **How this fits ADR 0045 §2**, which gives a new number to any change of what a bucket holds. Its
  reason is that an older release would ignore the change and lose it. Here every release that
  reads format 3 refuses an unknown word, from the first one on. So the refusal that ADR 0045 §1
  promises holds, and nothing is written. Its rule that every change gets a new number gains one
  exception, for this line alone. ADR 0045 §1 and §2 say so.
- **The README makes the same promise to the user**, in *Compatibility*. ADR 0069 adds the exception
  there, with the rest of the README's text for v0.3.

**The rule for the decoder:**

- A *well-formed* word has 1 to 32 characters, each from `a` to `z`, `0` to `9` or `-`. Any other
  value of the line is damage.
- An unknown word that is well formed is refused with `ErrUnknownCompression`, and only after every
  other check has passed: the one valid form of the object, the `check`, and the policy on the key.
- So damage, a wrong key and a missing key are reported first, as before.
- The error never repeats the word (ADR 0062 §13, invariant 12).

| Function | The object | The error |
|---|---|---|
| `UnlockKeyed` | encrypted, and the key's `check` matches | `ErrUnknownCompression`, alone |
| `UnlockPlain` | plain, and its `check` matches | `ErrUnknownCompression`, with the addition below |
| `ReadUnverifiedConfig` | plain, and its `check` matches; or encrypted, and in its one valid form | `ErrUnknownCompression`, with the addition below |
| `UnlockPlain` | encrypted | `policy.ErrKeyMissing`, as before |
| `UnlockKeyed` | plain | `policy.ErrKeyNotUsed`, as before |

- **The addition** says that the object may have been altered, because no key has verified it.
- **In `UnlockKeyed`** the word is judged before the trial of AES-256-GCM (ADR 0062 §10). That trial
  says something about the process, and not about the bucket.

### 8. Which blocks `Seal` compresses

| Kind | Plain | Encrypted |
|---|---|---|
| `data` | yes | yes |
| `inode-file` | yes | no |
| `dirent` | no, until ADR 0066 decides | no, until ADR 0066 decides |
| `indirect` | no | no |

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

**A block is stored in form 1 only if that saves at least 1/8.** The whole body of form 1 may have at
most `len(P) − ⌈len(P) / 8⌉` bytes, its form, `s`, length and tag included:

- For 1 MiB, that is 917,504 bytes.
- A very small block is never stored in form 1, since the 5 or 53 extra bytes cost too much.
- Form 1 is then always shorter than form 0, so it is within `MaxBody`.
- In what was measured at level 1, either all chunks of a set saved 1/8 or none did. The limits
  1/16 and 1/4 gave the same split, except for one set of regrouped numbers.

**The compressor stops at that limit.** Its output goes into a buffer of exactly that size. When the
buffer is full, `Seal` gives up and uses form 0. That is no fault.

**The level is 1**, `flate.BestSpeed`. *Context* shows what a higher level would gain and cost.

### 9. The check before an upload

**`Seal` expands `Z` again, and compares it with `P`, before it uses form 1.** A fault in the
compressor would otherwise lose the block. The name check would find it, but only at the next
fetch, when `P` may exist nowhere else.

- The comparison streams through a small buffer, so it needs no second plaintext.
- It uses the same decoder and the same rules as `Open` (§5).

**A failure is never an error of `Seal`.** `Store` would return it, and every later consistency
point with that block would fail too. So `Seal` stores the block in form 0. These are failures, and
each is one *compression fault*:

- the compressor returned an error that is not the full buffer of §8;
- the expanded bytes are not exactly `P`;
- the decoder returned an error, or bytes followed the stream.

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

That `Store` uploads the block in form 0. The plaintext can be read back, to reproduce the fault, whatever
form the block has. A later upload can replace the body with one of form 1.

**A panic in the compressor** is not caught. It reaches the caller of `Store`, as any panic in
`Seal` does (ADR 0063 §8).

### 10. Memory

**`Open` always returns new memory, in both modes.** In a plain filesystem, form 0 is copied out of
the body, and the copy is what gets checked. So the block layer no longer copies a plain body before
`Open`, and the bytes that were checked are still the bytes that are cached (ADR 0063 §6).

**The buffers that live at the same time.** Each has at most the size of one body:

| | The buffers | Count |
|---|---|---|
| Fetch, plain, either form | the store's reply; the plaintext | 2 |
| Fetch, encrypted, form 0 | the store's reply; the plaintext | 2 |
| Fetch, encrypted, form 1 | the store's reply; the decrypted `length ‖ Z`; the plaintext | 3 |
| Upload, `compression none` | the layer's copy of `P`; the body, which is `Seal`'s own copy | 2 |
| Upload, `compression deflate`, either mode | the layer's copy of `P`; `Seal`'s own copy; the body of form 1 | 3 |

- The reply cannot go earlier, because it is offered to the tier after the check (ADR 0063 §4).
- `Seal`'s own copy cannot go, because `Seal` names it and compares the expansion with it.
- The compressor writes into the buffer that becomes the body of form 1. The encryption is in
  place there. So neither needs a fourth buffer. This buffer has at most 7/8 of `len(P)`.
- **The body of form 1 is a slice of that buffer**, so its capacity can be far more than its length. While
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
  exactly 256 MiB, and the form byte is one byte too many.
- **The cap of 16 MiB on a plain `max-chunk` stands** (ADR 0064 §9). It was a choice, for a bounded
  memory and for several cold reads side by side. Both still hold with 7. `FetchBytes` is not
  raised for one more fetch at a chunk size that few use.

### 11. The same block can now have other bytes

**What changes.** `Seal` was a pure function: equal inputs gave equal bodies in every release of
format 3. ADR 0063 §8 used that for an upload that is repeated or late. Now two builds can give one
block two bodies. Within one build, `Seal` still gives equal bodies unless a fault of §9 happens,
but nothing relies on that.

**The new basis.** Every body that a `Seal` of format 3 makes for a kind and a name opens to the same
plaintext. So it is safe to replace one of these bodies with another:

- An upload that is tried again, or a `PUT` that lands late, leaves one valid body or the other.
- A store replaces an object as a whole. So a fetch gets one valid body or the other.
- A copy in the flash cache can differ from the one in the bucket. Both are valid.
- In an encrypted filesystem each of the bodies has its own key (§4).

**With `HEAD` on**, `Store` skips an upload only if the stored length is exactly the length of its own
body. After a change of the compressor, the lengths can differ, and `Store` uploads a block that was
there. That costs a request and is never wrong. The comparison is not loosened, because the length
is the only evidence that a `HEAD` gives against an object that is cut.

**The measurement M4** of ADR 0063 §13 counts duplicates by `SkippedHead`. It must run with one build
on blocks that the same build stored, or use `HeadsFound`, which does not look at the length.

### 12. What a reader of the bucket sees

In an encrypted filesystem with `compression deflate`, somebody who can read the bucket and has no
key sees this beside the list of ADR 0062 §11:

- the form of each block, and so whether it saved 1/8;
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

// ErrUnknownCompression is wrapped by the error for a configuration object that is
// sound, and names a compression that this build does not know (§7).
var ErrUnknownCompression = errors.New("strata-config names a compression that this build does not know, so a newer release of strata is needed")

// CompressFault names a block that Seal could not compress correctly (§9).
type CompressFault struct {
	Kind Kind
	Name Name
}

type Sealer interface {
	// ... as before, and:

	// CompressFaults returns how many times Seal stored a block as it is because
	// the compressor failed, and the first block of them. If n is 0, first is the
	// zero CompressFault. In a filesystem that does not compress, n is always 0.
	CompressFaults() (n int64, first CompressFault)
}
```

- **An invalid `Compression`** given to a constructor is a fault of the caller, as a wrong `maxChunk`
  is (ADR 0062 §13, invariant 11). `NewKeyedConfig` still judges the key first, then `maxChunk`,
  then the compression.
- **The addition of §7** is this text, after the text of `ErrUnknownCompression`:

  ```text
  ; no key has verified it, so it may also have been altered
  ```

- **`Open`** returns memory that shares nothing with `body`, in both modes.
- **`Seal`** keeps its signature. The capacity of the body can be far larger than its length. Whoever
  keeps the body keeps all of it (§10).
- **A sealer does not change after it is made**, but for the count and the first fault. It stays
  safe for concurrent use.

**In `internal/block`**, one exported field is new. No signature changes:

```go
type Stats struct {
	// ... as before, and:
	CompressFaults int64 // blocks stored as they are because the compressor failed
}
```

- `PutBytes` and `GetBytes` count stored bytes, as before. So they count compressed bytes.
- The record of §9 is in the table of ADR 0063 §10. `Layer` gains an unexported field, `faultLogged
  atomic.Bool`, which says whether it was written.
- The doc comment of `Tier.Put` is the one in ADR 0063 §10.

**The test surface.** These unexported names of `internal/seal` are pinned, so that a test inside the
package can reach them:

```go
// The forms of §3.
const (
	formAsIs    = 0
	formDeflate = 1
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

// formLimit is the largest body of form 1 for a plaintext of n bytes (§8).
func formLimit(n int) int

// compresses reports whether Seal tries form 1 for kind k (§8).
func compresses(k Kind, encrypted bool) bool

// compressor is what a sealer of a filesystem with CompressionDeflate has.
type compressor struct {
	deflate deflateFunc
	// other fields are not pinned
}

func newCompressor() *compressor // deflate is deflateBlock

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
- **One exemption is granted**, from the state rule: `Layer.faultLogged` (§9, §14), which is row E19 of
  `docs/adr/exemptions.md`. It has two values, not logged and logged, so it is more than a count.
  These are the reasons:
  - It is only ever set, by one atomic step in one place. An attempt to set it again is legal, and logs
    nothing. So a table would refuse nothing.
  - Nothing depends on it but one log record. It is not security-relevant.
  - Property 24 of §16 pins it.

### 16. How it is verified

**The golden vectors** are in ADR 0062 §14, with those of the rest of the format. Form 1 is pinned
through `Open`, and not through `Seal`, since the output of the compressor is free. The vectors hold
two different streams for one plaintext, and a stream that another program than Go made. All values are
computed, by two programs that share no code (ADR 0062 §14).

**The properties that tests show.** Unless a row says otherwise, each holds in both modes, with both
words:

| # | Property | The defect it catches |
|---|---|---|
| **The configuration object** | | |
| 1 | Each of the four objects of §6 has its exact bytes and length, and decodes to its `Config` | a line in another place |
| 2 | A missing, repeated or moved `compression` line, an empty word, a word of 33 characters, and one with an upper-case letter, a space or another character are damage | two spellings of one configuration |
| 3 | A well-formed unknown word gives what each row of §7's table says, also with 1 and with 32 characters. The error does not hold the word | a release that calls a newer filesystem damaged |
| 4 | An unknown word beside another fault gives the other error: a wrong `check`, a wrong key, no key, a `max-chunk` out of range | a wrong hint about what to do |
| 5 | The constructors refuse the zero `Compression` and 3. A nil and a spent key are still named first | a filesystem with a compression that nobody chose |
| **The body** | | |
| 6 | Round trip of each kind, at lengths 0, 1, 15, 16, 17 and the limit, with data that shrinks and with data that does not. One byte above the limit is refused | an edge length that is not handled |
| 7 | `Seal` uses form 0 for each kind and mode where §8 says no, and with `compression none`, also for data that shrinks | metadata that leaks by its length |
| 8 | `Seal` uses form 1 exactly if the whole body has at most `formLimit` bytes. A test compressor gives streams of the limit and of one byte more | a body that is larger than form 0 |
| 9 | `Open` accepts form 0 and a hand-made form 1 for each of the four kinds under `deflate`. Under `none` it accepts form 0 only | a block that a later release wrote and this one refuses |
| 10 | `Open` refuses each form from 2 to 255, a body of 0 bytes, and a body one byte below each least length, with `ErrCorrupt` | a read past the end |
| 11 | `Open` refuses a length above the kind's limit, a stream that gives one byte more or fewer, a stream that is cut, and a byte after the stream | a reader without a bound |
| 12 | A stream that would expand to far more than its length allocates no more than the length and a constant. Encrypted: and the length of the body | a bomb |
| 13 | Encrypted: a change of any one bit of a small body of form 1 is refused. Plain: it is refused, or gives the same plaintext. No other plaintext is ever returned | altered data that is served |
| 14 | Encrypted: a body whose tag passes and whose stream gives another plaintext is refused by the name | a fetch that trusts the tag alone |
| 15 | Fuzzing `Open` in a plain filesystem with `deflate`: no panic, and every success has its name | the one path that hostile bytes reach |
| **The encryption** | | |
| 16 | Two different streams of one plaintext give two values of `s`, two keys and two bodies. Both open | one key for two texts |
| 17 | The body that `Seal` makes equals the one that the test derives itself from the stream in it, with `formKey`, `A1` and `s` | a hash over other bytes than those that are encrypted |
| 18 | Over many blocks, both forms and two compressors, no key is used with two texts or two associated data | the invariant of §4 |
| **The check before an upload** | | |
| 19 | A compressor that returns wrong bytes, an error, a stream that is cut, and a stream with a byte after it: `Seal` gives form 0 without an error, the body opens, and the count rises by one each time | a block that is lost, or a consistency point that can never finish |
| 20 | A stream that does not fit is not counted. The first fault stays the first, also with many calls at once | a count that means nothing |
| **The block layer** | | |
| 21 | The reservation of a fetch and of an upload is that of §10's table, for each mode and word | memory without a bound |
| 22 | A plain `Fetch` returns memory that neither the store's reply nor the tier shares, and `Open` gets the reply itself | a cache entry that somebody else can change |
| 23 | A block that is stored with one compressor and stored again with another is read back equal, by a `Layer` that saw either `PUT` last | a repeated upload that does harm |
| 24 | After a fault, `Stats` shows the count, and the log holds one record with the key and the kind of the first block. Other blocks with a fault log nothing. After `Forget`, the first block is stored again, once with a fault and once without. Neither logs a second record | a compressor that fails in silence, and a record that is false |

**What only review can show:** that `s` is computed over the buffer that is then encrypted; that the
decoder is not reached before the tag has passed; and that no text of the decoder reaches an error.

### 17. What is fixed, and what may change in a release

| Fixed for format 3 | Free in any release |
|---|---|
| The form byte, and the layouts of §3 | The level |
| Raw deflate as RFC 1951 defines it | The compressor, and its exact output |
| `formKey`, `A1`, `s` and the key of §4 | The limit of 1/8 |
| The `compression` line, its two words and its place | Which kinds a plain filesystem compresses |
| What `Open` accepts and refuses (§5) | The memory constants and the pools |

**Which kinds an encrypted filesystem compresses is not free.** The warning was given for `data`
alone. To compress another kind there is a decision of the owner.

### 18. The pull requests

| PR | What it holds | Waits for |
|---|---|---|
| C1 | The `compression` line, `Compression`, `ErrUnknownCompression`, and the coders with the compressor of §14. No body changes yet | nothing. The vectors G2, G3, G7, G8, G11 and G12 that it needs are computed. An `fsinfo` holds a digest of the configuration object, so G7 and G8 change with it |
| C2 | The form byte and form 1 in both sealers, and the count of faults | C1, and the security review of §4 |
| C3 | `CompressFaults` in the interface `Sealer`, and the block layer: the reservations, no copy before `Open`, the count in `Stats` and the record | C2 |

**C1 does not wait for the security review of §4.** It holds nothing of §4: no `formKey`, no `s`, and no
body of form 1. The new line is under the `check` of ADR 0062 §6, as every line is. If the review
changes §4, C1 stays as it is.

No release may write format 3 before C3 has merged. No PR changes what a user sees, so `CHANGES` gains
no line (ADR 0061 §12).

## Assumptions

Each is my judgement. The owner's three choices are in *Context*.

1. **The name is that of the bytes before compression** (§1). ADR 0062 §12 asked for the bytes after
   it. It wanted one key for one text, and §4 gives that in another way.
2. **One form byte in every body** (§3), also with `compression none`, and the values 0 and 1.
3. **The length has 4 bytes, and is encrypted** (§3, §4). It could stay in the clear. Then R would see
   the exact length of the last chunk of each file.
4. **The construction of §4.** The second reader of the plan proposed it in place of my nonce from an
   HMAC. The label texts, the 32 bytes of `s`, and that the reader does not compute `s` again are mine.
5. **Form 0 keeps its key and its associated data** (§4). The form byte could be in both. But the
   vectors and the review of ADR 0062 §3 and §4 hold as they are, and nothing is gained.
6. **A new word needs no new format number** (§7). It narrows ADR 0045 §2 for one line.
7. **The rule for a well-formed word** (§7), and its 32 characters.
8. **Which kinds are compressed** (§8), and that an encrypted filesystem compresses `data` alone.
9. **1/8, and that it counts the whole body** (§8). The measurements would allow 1/16 or 1/4 too.
10. **Level 1** (§8).
11. **A fault leads to form 0, and one block is logged, once for each `Layer`** (§9). The name of the
    first fault is kept in the sealer, because the caller of `Seal` cannot tell a fault from a block that
    does not shrink. The limit to one record is a flag, with an exemption (§15).
12. **131,072 and 1,376,256 bytes for the state of the coders** (§10). They are the measured sizes, rounded
    up. Another version of Go can need more. Only 1.24.0 and 1.27.4 were measured.
13. **Nothing raises `FetchBytes` or `UploadBytes`** (§10).
14. **The place of the line, after `encryption`** (§6).
15. **The zero `Compression` is not valid** (§14).
16. **A panic in the compressor is not caught** (§9). To go on after one could hide a fault in memory.
17. **The parts, and their order** (§18).

## Alternatives considered

- **Name and encrypt the bytes after compression**, as ADR 0062 §12 proposed. One key would again have
  one text, with no `s`. But a name would then depend on the compressor. After an upgrade of Go,
  equal content would get new names, and everything that is written again would be stored again. Each
  consistency point would also have to compress before it could name.
- **Pin the compressor's output**, by keeping a copy of one version in the repository. Then the name
  would fix the text. But strata would own a compressor for good, and could never change its speed or
  its faults. It would also rest the safety of the encryption on a property that a small change breaks
  without a sign.
- **A nonce from an HMAC, in place of `s`.** The key would come from the kind, the name and the form,
  and the nonce would be the first 12 bytes of an HMAC over the text. It was my first proposal, and no
  break was found in it:

  | | A nonce from an HMAC | `s` in the key (chosen) |
  |---|---|---|
  | Extra bytes for each body of form 1 | 33 | 53 |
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
- **The form in the reference, and not in the body.** The reader would know the form before the fetch. But
  a reference is part of a parent block. So the parent's name would depend on the compressor.
- **Object metadata for the form.** Some stores lose it in a copy (ADR 0062 §6).
- **zstd now.** It compresses better at the same speed. The standard library of Go 1.27 does not have it. A
  proposal to add it is accepted, and is not built (*Sources*). A module outside the standard library
  is the owner's decision, and the owner chose deflate.
- **Compression below strata**, by the store. A store cannot compress ciphertext. Whether the owner's
  ECS compresses plain objects was not looked at.
- **A new format number for each algorithm.** §7.
- **Call an unknown word damage**, as today. An operator would restore `strata-config` from a copy, which
  changes nothing, and would not learn that a newer release is needed.
- **Return an error when the check before an upload fails.** §9.
- **No check before an upload.** It would double the speed for data that shrinks. The compressor of Go is
  well tested. But a fault would lose data, and nobody would see it until the next read.
- **Reserve by the true sizes.** An upload could give back memory once it knows that a block does not
  shrink. The scheduler has no such step, and at the default chunk size the slots bind first.
- **`compression none` without the form byte.** §3.

## Consequences

**Better:**

- Text, tables and program output take a fifth to a half of their size, on the wire and in the
  bucket. In v0.3 that also holds for every superseded block of data.
- In a plain filesystem, inode-file blocks take about a third.
- A better compressor can come in any release, and zstd without a new format.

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

**Now hard to change:** everything in the left column of §17.

## What this does not decide

- **Whether `dirent` blocks are compressed in a plain filesystem.** ADR 0066.
- **The flags of creation, a confirmation, and the text of the README.** ADRs 0067 and 0069. The
  README's text includes the exception to the promise in *Compatibility* (§7).
- **Whether the flash cache copies a body that it keeps, or charges its capacity** (§10). ADR 0072.
- **What `info` and `verify` say about compression.** ADR 0070. Neither needs the key to read the line.
- **Regrouping the bytes of numbers before compression.** In the measurement, float32 went from 99.8% to
  53.8%, and float64 to 75.3%. It needs a new form and a new word, and a way to tell which data holds
  numbers.
- **zstd.** It needs a new form, a new word, and either Go's own package or the owner's decision on a
  module.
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
