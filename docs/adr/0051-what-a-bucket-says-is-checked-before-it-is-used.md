# 0051. What a bucket says is checked before it is used

**Status:** Accepted
**Date:** 2026-12-14
**Revised:** 2026-12-16, cross-reference only: ADR 0054 replaces the limit of 30 s on a
whole request with a limit of 30 s without progress. §3 says that a request must end within
30 s, and the speeds in *Consequences* and one alternative rest on that. They describe the
limit until ADR 0054. §3, *Consequences* and the bullet on the stored size of a snapshot
each gain a sentence saying so. No decision moved.
**Issue:** none. It decides findings 1 to 5 and 7 of the security audit before v0.2.

## Context

The audit read commit `04ffde5`, whose tree is the one of `7b0ebc8`. It found that strata
trusts a bucket, or a server that answers for one, in these places:

1. A prune pass deletes every key that a listing returns and that sorts below the current
   snapshot. `root` and every chunk sort below it. A server that ignores the prefix makes
   strata delete the whole filesystem. `--check` deletes its probe objects in the same way.
2. Nothing limits what a `GET` or a `gunzip` puts in memory. An object of 508 KiB made a
   mount take 2 GiB.
3. A mount adopts the `chunk_size` of a snapshot unchecked. With 0, a read divides by zero
   while it holds the namespace lock, and the mount hangs for good.
4. An entry of a directory can have a name such as `../../x`, which reaches the kernel.
5. A mount that fails prints text from the bucket to the terminal as it is.
7. The documents say more than a digest without a key can show.

Finding 6 is about `scripts/demo.sh` and needs no decision record.

Whoever can write the bucket can always destroy the filesystem. This ADR does not change
that. It stops the damage from reaching further: to objects that a faulty server lists by
mistake, to the memory of the host, to a hang, to the kernel and to the terminal.

**The bound on every check here:** a bucket that v0.1.0, v0.1.1 or a later build wrote
must mount as before. §3 has one exception, and says why.

## Decision

### 1. Only a key that was asked for is used

- **`S3.List` refuses a key that does not begin with `prefix`**, and one that does not sort
  after `after`, if `after` is not empty. It looks at every key of a page, before it cuts
  the page at `max`. It then returns no objects and one of these texts, which wrap nothing
  and quote no key (ADR 0039 §10). It does not try again.
  - `store: listing returned a key that does not begin with the prefix asked for`
  - `store: listing returned a key that does not sort after the start asked for`
- **`prunable` takes only the keys of snapshots**, of format 2's or format 1's shape (ADR
  0046 §2). It drops every other key before it counts what to keep. So a pass still
  removes format-1 snapshots, and leaves an object such as `snapshots/.DS_Store`.
- **`cleanup` in `--check` deletes only keys that begin with its own prefix.**

The last two hold for a backend that breaks `List`'s promise.

This replaces the sentence of ADR 0039 §10 that `List` checks neither. Its reason was that
a check would refuse a server that works. A server that ignores the prefix does not work:
it costs the filesystem. One that ignores the start makes a pass of more than 1,000 keys
list the same page until its time is up.

### 2. A read says how much it accepts

```go
// WithMaxBytes returns a context with which Get and GetWithETag refuse an object of more than n bytes.
func WithMaxBytes(ctx context.Context, n int64) context.Context

// MaxBytes returns the limit that ctx carries, and false if it carries none.
func MaxBytes(ctx context.Context) (n int64, ok bool)

// TooLargeError is what a read returns for an object that is longer than its limit.
type TooLargeError struct {
	Size int64 // the object's length, or the least that it can be if the server did not say
	Max  int64 // the limit
}
```

The limit is in the context, and not in a signature, because `store.Store` has many
implementations in tests, and `ReadOnly` passes a context through. A backend that ignores
the limit still gives a correct object. Both backends of this repo obey it, also with the
limit 0. Without a limit they read as before.

- **`(*S3).do`** refuses a 200 or 206 to a `GET` when its `Content-Length` is above the
  limit, without reading it. Otherwise it reads at most the limit and one byte. The
  refusal is not tried again, because the next reply would be the same object.
- **Every `GET` carries `Accept-Encoding: identity`.** Without it, Go's transport asks for
  `gzip` and decompresses the reply by itself. Then an object stored with the header
  `Content-Encoding: gzip` would grow up to 1,000 times inside `do`. A snapshot has no
  limit on its stored size, so nothing would stop that. The header is not signed.
- **`Local`** refuses by the length of the file, and also reads no more than the limit and
  one byte.
- **The error** is `store: GET <path>: at least <Size> bytes, which is more than the <Max> allowed`,
  and wraps the `*TooLargeError`. `<path>` is ADR 0050 §2's on S3 and the key on a `Local`.

| What is read | Limit |
|---|---|
| The root pointer, at every read of it | 64 KiB |
| One page of a listing, inside `S3.List` | 32 MiB |
| A chunk, by a mount | the filesystem's chunk size |
| A chunk, by `verify` | the size that the namespace gives |
| A snapshot | none on the stored object, and §3 on what it holds |

**A chunk that is too long**, on a mount, is a chunk that failed verification: `loadChunk`
fires `VerifyFailed`, logs `chunk failed verification`, and returns
`chunk <hash> failed verification: <the store's error>: <vfs.ErrIO>`. So the next write of
the right bytes repairs it (ADR 0040). With `--verify-chunks=false` the read fails with
`read chunk <hash>: <the store's error>`, and no event fires. An object that is longer
than its chunk but not than the chunk size is handled as before.

**For `verify`** such an object is *Other bytes* in ADR 0046 §4's table. It is fetched
twice, and is then `wrong-size`. `found` is `Size`: the true length, or the least that it
can be if the server sent none. `found` is an `int`, so on a 32-bit platform a greater `Size`
becomes the greatest `int`.

**A root pointer that is too long** is damage for the commands, as one that does not parse
is. For a commit that settles a doubt it is a read that decides nothing (ADR 0022 §3), and
for the reclaim a failed read, so the snapshot is kept (ADR 0021 §2).

### 3. A snapshot may not decompress without bound

A snapshot of `n` stored bytes may hold at most **64 MiB or 100 times `n`, whichever is
more**. `decodeSnapshot` first counts what the object decompresses to, and stops at the
limit, with nothing kept in memory. If it is more, the error is
`<n> stored bytes decompress to more than the <limit> allowed`. Then it decodes as before.

**Why not a ratio alone.** Honest snapshots can compress as well as a bomb. The session
measured this with `encodeSnapshot` on 2026-12-14:

| Namespace | JSON for each item | Ratio at `BestSpeed` | Items in 64 MiB of JSON |
|---|---|---|---|
| 1,048,576 holes of 1 MiB | 14 bytes | 506 | 4,793,490 |
| One chunk of 1 MiB, repeated 1,048,576 times | 85 bytes | 292 | 789,516 |
| 500,000 empty files of one moment | 170 bytes | 15 | 394,758 |

A file repeats a chunk when it holds the same data again and again. Written zeros do this
too: strata does not detect them, and stores references to one chunk and not holes. So a
disk image with written zeros compresses like a sparse file. Data that differs does not
compress like this, because each different chunk adds a hash of 32 random bytes. Deflate can
reach about 1,030 times. So only the amount tells an honest file from a bomb. Below 64 MiB
nothing is refused for its ratio.

**A commit never writes what a start refuses.** `encodeSnapshot` applies the same rule to
its result. If the result breaks it, it encodes the same JSON again, as two gzip members:

1. the first 1/100 of the JSON, rounded up to a whole byte, at `gzip.NoCompression`;
2. the rest, at `gzip.BestSpeed`.

The first member alone has at least 1/100 as many bytes as the JSON, whatever the JSON holds.
So the rule holds, and no third attempt is needed. Such a snapshot is larger than before, but
at most by about 1/100 of its JSON. The session measured one case on 2026-12-14, with a local
directory as the bucket: 80 sparse files with 5,000,080 holes in all, which is about 4.8 TiB
and about 70 MB of JSON.

| Build | Stored bytes of the snapshot | Time of the commit |
|---|---|---|
| v0.1.1 | 182,084 | 0.22 s |
| This one | 879,566 | 0.43 s |

These sizes are calculated, both columns, from the ratios in the first table:

| Namespace | JSON | v0.1.1 stores, calculated | Now stored, calculated |
|---|---|---|---|
| Holes, 4.6 TiB | 64 MiB | 0.13 MB | 0.8 MB |
| One repeated chunk, 771 GiB | 64 MiB | 0.23 MB | 0.9 MB |
| Holes, 23 TiB | 340 MB | 0.67 MB | 4 MB |

The size matters because a request to S3, its body included, must end within 30 s, and a
changed filesystem commits every 5 s by default. A commit that does not end in time fails.
Since ADR 0054, a request fails only after 30 s without progress, so the size costs time
but no longer makes a commit fail. The final commit at shutdown still has 60 s in all.

**A build of v0.1 reads this form.** Its `decodeSnapshot` uses `gzip.NewReader` and
`json.NewDecoder`, as this one does. A gzip file is a series of members, and Go's reader
gives their contents as one stream unless it is told otherwise. The digest in the key covers
the stored bytes, so it covers both members. The session tested this on 2026-12-14: the code
of v0.1.0 and that of v0.1.1 each opened the bucket that this build wrote in the measured
case, found the file with data and read it.

**The exception.** v0.1.0 and v0.1.1 do not encode again. A bucket that they wrote is
refused if its snapshot has more than 64 MiB of JSON **and** compresses more than 100 times.
This build refused the bucket that v0.1.1 wrote in the measured case, with the error above.
With one kind of item alone, the first condition takes about this much:

| Item | At the default chunk size, 1 MiB | At the smallest, 4 KiB |
|---|---|---|
| Holes | 4.8 million, 4.6 TiB of file | 6.1 million, 23 GiB |
| References to one repeated chunk | 790,000, 771 GiB of file | 820,000, 3 GiB |

The column for 4 KiB is calculated from the length of the JSON. Both conditions are about
the whole snapshot, so a mix of the two counts together, and other files lower the ratio. A
snapshot of just over 64 MiB passes if it also names about 21,000 different chunks, since
their hashes alone take 1/100 of it. A larger snapshot needs more of them in proportion.

**The way out.** The owner of such a bucket does this with v0.1.1:

1. Mount the bucket.
2. Remove sparse files and files that repeat the same data, or first copy them elsewhere.
3. Stop strata, which commits the change. Then upgrade.

Until a prune pass removes them, `snapshots` and `verify --all` call the older snapshots of
such a bucket damaged. A higher floor would free these buckets and weaken the limit for
everyone.

**What the limit does not do.** It bounds the JSON, and the decoded form can be much
larger. These sizes are calculated for a 64-bit machine, not measured:

- `"1234567":{},` is an inode in 13 bytes of JSON. It takes 144 bytes of memory and a map
  entry. 64 MiB of them take about 1 GiB.
- `{},` is a hole of length 0 in 3 bytes. It takes 24 bytes. 64 MiB of them take about
  0.5 GiB, and more than twice that while the slice grows.

Go's collector can let the heap reach about twice what is in use. So **a hostile snapshot at
the 64 MiB limit can still take 2 GiB or more for a moment**, and for the second form an
object of less than 100 KB is enough. Above 671 KB of stored bytes the limit grows with the
object: 10 MB may hold 1 GB of JSON, and can take 10 GiB or more. The limit stops a small
object from taking memory without any bound. It does not make a hostile bucket safe to mount
on a small machine.

### 4. A snapshot's numbers and names are checked where it is decoded

`decodeSnapshot` also refuses:

| What | Error |
|---|---|
| A chunk size below `MinChunkSize` | `chunk size <n> is below the minimum of 4096` |
| A chunk reference, a hole too, above the chunk size | `inode <id> has a chunk of <n> bytes, and the chunk size is <n>` |
| An entry whose name is empty, `.`, `..`, or holds `/` or a NUL byte | `inode <id> has the entry <%q of name>, which is not a file name` |

- **Every build so far obeys them.** `New` refused a chunk size below 4096 in v0.1.0 too.
  Every stored reference is cut at the chunk size. `validName` refuses these five names on
  every path that adds an entry, and JSON's replacement of an invalid byte, U+FFFD, makes
  none of them.
- **There is no upper limit on the chunk size.** `--chunk-size` accepts up to 4,194,303
  KiB, and the field is a `uint32`, so every value that fits can be honest.
- **A name is not judged by its length or its encoding**, so a bucket that holds names from
  before ADR 0047 still mounts.
- **The mount is refused.** To leave the entry out would hide a file, and the next commit
  would drop it. To keep it would give the kernel the name.
- **`verify` gives no `namespace` finding for these**, but ends with the error. That kind is
  for a namespace that a mount loads. The commands and the mount share one function, and
  so agree.

`Read` and `readBuffered` also release the namespace lock by `defer`. With the checks above
no known bucket makes them panic. If one does, the panic must not leave the lock held.

### 5. What each refusal gives

| Refusal | A mount | The commands |
|---|---|---|
| A snapshot of §3 or §4 that is current | `decode snapshot <key>: <text>`, status 1 | the same text and the sentinel's, status 3 |
| The same, an older snapshot | not read | `snapshots`: `check=damaged`, status 3. `verify --all`: a `snapshot` finding, status 3. `info` and `verify`: not read |
| A root pointer that is too long | `read root pointer: <store's error>`, status 1 | the same text and the sentinel's, status 3 |
| A listing of §1 or a page that is too long | the prune pass ends and logs `snapshot pruning failed`. A page that is too long also stops a mount that finds no root pointer | a store error: `list snapshots: ` or `list chunks: `, status 1, or 3 with damage |
| A chunk that is too long | the read fails with `NFS3ERR_IO` | `verify`: `wrong-size`, status 3 |

- For a current snapshot of §3 or §4, `info` prints its first three lines with
  `snapshot-check=damaged`, `snapshots` prints its line with `check=damaged`, and `verify`
  prints no line on stdout.
- For a root pointer that is too long, `info` and `verify` print no line, and `snapshots`
  prints every snapshot with `current=no`.
- **`New`'s error does not wrap `ErrNamespaceIntegrity`** in the rows on a snapshot and a
  root pointer. That is ADR 0038 §3's rule for a body that does not decode. The commands'
  error does, as ADR 0046 §7 has it for the same cases.
- A root pointer that becomes too long only during a command, at its later reads, is a
  store error.

### 6. Errors and the report of `--check` are printed in ASCII

`runMain` prints the error of a mount, of `--check` and of a refused command line through
`escapeText`, as the commands do (ADR 0046 §5). One rule is easier to keep than one for
each kind of error. An error of two lines, which the final commit can give, now has `\n` in
it. The log needs no change: `slog`'s text handler quotes a value that holds such a
character.

**The report of `--check`** prints the detail of each row through `escapeText` too. A detail
can hold an ETag or an error's text, which the server chose. Go's HTTP client refuses a
header with an escape character, but not one with the bytes of U+009B, which some terminals
take for the start of a control sequence. The ETag is cut to its first 12 characters, with
`...` after them if it had more. A byte that is not UTF-8 counts as one character. The cut
comes before the escapes, so an escape is never cut. The row is then, for example:

```text
  [ok  ] head returns an etag               etag e80b50170989...
```

The first line of the report names the bucket as the operator gave it, and is not escaped.

### 7. What the commands can show

The digest in a snapshot's key has no secret in it. So `check=ok`, `intact` and status 0 say
that the bucket was not damaged by accident. Someone who can write the bucket can change a
file and store a new snapshot with a matching digest, and no command can tell. A snapshot of
format 1 has no digest at all: `verify` can say `intact` for such a bucket, and has then
checked its chunks, but not its names and file sizes. README.md and ADR 0046 now say so.
Client-side encryption is the place for a check with a key.

### 8. The rules and TLA+

- **The state and policy rules** do not reach this. Nothing here holds a named state, and
  each check judges the bucket's bytes and not a caller. No exemption is needed. E7 still
  covers `(*S3).do`.
- **No model changes.** A load that a check refuses only makes `New` fail, and writes
  nothing. `CommitProtocol.tla` leaves such a load out, as it does for ADR 0038's checks.
  `ProbeFailed` stands for a read that decides nothing. `PruneList` takes its keys from the
  snapshots of the model, so it never had the other keys.
- **`trace.tsv` gets one row.** The body of `decodeSnapshot` is now in
  `decodeSnapshotWithin`, so `GetSnapshot` has a row for each. The trace pass was made
  against `976540b` (ADR 0013 §8). It read 47 rows there, with the new one, and the other 46
  hold as they were.

## Assumptions

Each is my judgement.

1. **64 KiB for a root pointer.** One is about 300 bytes, and a host name adds 253 at most.
2. **32 MiB for a page.** 1,000 keys of 1,024 bytes, each byte escaped as six, with 1 KB
   of other elements each, take about 7 MB. The rest is room for servers that send more.
3. **64 MiB and 100 times** in §3. Both weigh a false refusal against memory.
4. **v0.1.0 and v0.1.1 are a day old**, so no real bucket is expected to meet §3's exception.
5. **The ratios in §3's first table** were measured by the session on 2026-12-14, each for
   one kind of item alone. Those of other honest namespaces were not. The two-member form was
   measured in one case, also on 2026-12-14. Its other sizes, the sizes at a chunk size of
   4 KiB, the 21,000 chunks and the uplink speeds in *Consequences* are calculated.
6. **The limit on the JSON is enough for now.** Decoding a hostile snapshot can take about
   16 times the memory of its JSON, and about twice that for a moment (§3). That is 2 GiB or
   more at 64 MiB of JSON, and more for a larger object. I calculated this from the sizes of
   the Go types, and nothing was measured.
7. **A mount uses the chunk size, not the reference's size**, so that an object that is a
   little too long gives the same error text as before.
8. **With `--verify-chunks=false` an object above the chunk size cannot be read.** That flag
   is for reading what is left of a damaged bucket. Such an object is not one that strata
   wrote, and the read before this ADR used only its first bytes.
9. **`cleanup` leaves the probe objects** when the listing is refused. The report then says
   that the endpoint does not work.
10. **Every S3 server accepts `Accept-Encoding: identity`.** HTTP gives it this meaning. It
    was not tried against a server. A server that compresses in spite of it gives bytes
    that fail their check, and so an error.
11. **All the texts here** are mine.

## Alternatives considered

- **A new method or parameter for the limit.** Each fake store in the tests would change,
  and a backend that forgets it would not compile. The second is an advantage, but not
  worth the first.
- **`GetRange` with one byte more than the limit.** A server can ignore the range and send
  the whole object, and an empty object gives 416.
- **A limit that only counts stored bytes.** The audit's object had 508 KiB.
- **A flag for the limits.** No honest bucket needs it, except §3's.
- **The whole snapshot encoded again at `gzip.HuffmanOnly`.** It compresses at most 8 times,
  so the rule holds. But the session measured 33 MB for 70 MB of JSON for holes, where
  `BestSpeed` gives 0.14 MB. On a slow uplink no such commit ends within 30 s.
- **`HuffmanOnly` for a first part alone.** That part must be 8/100 of the JSON to be sure of
  1/100 in stored bytes. For holes the result is about 2.7 MB for 64 MiB of JSON, which is
  calculated, and three times that of §3. Bytes stored as they are give exactly what the rule
  counts.
- **Padding**, as empty members or a header field. It can be a little smaller, but it is bytes
  that mean nothing, and the first 1/100 of the JSON does the same work.
- **Skipping a bad entry at load, with a warning.** §4.
- **A `namespace` finding for a bad name.** `verify` would have to load what a mount
  refuses, and would need a second decoder to do it.

## Consequences

- A server that ignores the prefix can no longer make strata delete anything. Snapshots are
  then not pruned, and the log says so at each commit.
- `--check` fails its required row `list with prefix` on such a server.
- A load decompresses a snapshot twice. That is a small part of the time of a load.
- A filesystem that meets both conditions of §3's exception writes larger snapshots. At
  64 MiB of JSON for holes, a commit needs an uplink of about 0.2 Mbit/s to end within 30 s,
  where v0.1.1 needed 0.04. At 23 TiB of holes it needs about 1.1 Mbit/s, where v0.1.1
  needed 0.2. These four speeds are calculated from the sizes in §3. On a slower link its
  commits fail, and changes are lost when strata stops. Since ADR 0054, only the final
  commit at shutdown has such a limit, of 60 s, so each speed is half of what is given here.
- Each commit of such a filesystem encodes the namespace twice. It holds the namespace lock
  for both, so other calls wait longer than with v0.1.1. In the case that §3 measured, the
  whole commit took 0.43 s, where v0.1.1 took 0.22 s. The time in the lock alone was not
  measured.

## What this does not decide

- **Who may write the bucket.** Someone who can is still trusted with every file.
- **The stored size of a snapshot.** An object is read whole, and only the client timeout
  bounds it. It costs the sender as many bytes as strata. Since ADR 0054, a body that keeps
  moving has no time limit either.
- **The memory that decoding takes** (§3). A tighter bound exists. Every build writes an
  inode's fixed fields, which take about 75 bytes of JSON at least, and a reference's size,
  which makes it 8 bytes at least. A snapshot whose items are shorter is not honest. To
  refuse it before it takes memory, the first pass has to read the JSON and not only count
  it. That would bring 64 MiB of JSON down to a few hundred MiB in use. It must first be
  checked against what v0.1.0 and v0.1.1 write.
- **A chunk size of up to 4 GiB**, with which one read can take as much memory.
- **The number of pages of a listing** (ADR 0039, Assumption 32).
- **The probes of `--check`**, which read their small objects without a limit.
- **`Local.Head`**, which reads the whole file for its ETag. Someone who can write that
  directory is a user of the same machine.

## Sources

- Go's source as installed here, release 1.27.4. `log/slog/text_handler.go` and
  `handler.go`: a value that holds a space, a quote, an equals sign or a character that
  cannot be printed goes through `strconv.AppendQuote`. `compress/flate/deflate.go`:
  `NoCompression` writes stored blocks of at most 65,535 bytes, and `HuffmanOnly` "disables
  Lempel-Ziv match searching and only performs Huffman entropy encoding".
  `compress/gzip/gunzip.go`: "Reads from the Reader return the concatenation of the
  uncompressed data of each", and this is the default.
- [RFC 1952](https://www.rfc-editor.org/rfc/rfc1952.txt), section 2.2: "A gzip file consists
  of a series of "members" (compressed data sets)", and they "simply appear one after another
  in the file".
- `net/http/transport.go`, the same release: the transport asks for `gzip` and decodes the
  reply only if the request has no `Accept-Encoding` and no `Range`.
- [RFC 1951](https://www.rfc-editor.org/rfc/rfc1951.txt), sections 3.2.5 and 3.2.7: a match
  is at most 258 bytes long, and a single distance code still takes one bit. So 258 bytes
  take at least two bits, one for the length and one for the distance. That is 1,032 times.
  A byte that is stored without a match takes at least one bit, which is 8 times.
