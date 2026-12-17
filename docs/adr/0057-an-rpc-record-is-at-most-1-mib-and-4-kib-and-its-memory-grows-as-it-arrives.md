# 0057. An RPC record is at most 1 MiB and 4 KiB, and its memory grows as it arrives

**Status:** Accepted, by the owner's decision of 2026-12-17
**Date:** 2026-12-17
**Issue:** #231

## Context

**The defect.** #231: "One connection can make strata hold about 512 MiB of RPC
records, and a fragment header alone allocates 8 MiB". Its done-when list:

- "A decision on how much memory the records of one connection, and of all
  connections, may hold, and what a client that passes it sees."
- "A fragment's buffer grows with the bytes that arrive, not with what its
  header claims."
- "A test shows that a client that sends only fragment headers cannot make
  strata hold more than the bound."

**The code today.** Read at `efcdb1b`, in `internal/sunrpc/rpc.go` unless the
item names another file.

- `maxRecord` is 8 MiB (`rpc.go:51`).
- `readRecord` reads a fragment header of 4 bytes. It checks the record's total
  length so far against `maxRecord` (`rpc.go:884`). Then it allocates the whole
  fragment with `make([]byte, n)`, before any byte of the fragment has arrived
  (`rpc.go:887`).
- A record of several fragments is joined with `append` (`rpc.go:891`).
- Each connection has one reader, which reads one record at a time. After a
  record is read whole, the reader waits for one of `maxInFlight` slots, 64
  (`rpc.go:546`, `:585-589`). A call keeps its record while its handler runs
  (`rpc.go:610`).
- ADR 0056 limits strata to 64 connections. A record that has begun must arrive
  whole within `idleTimeout`, 6 minutes, of the start of the wait for it.
- strata advertises `rtmax` and `wtmax` of 1 MiB in `FSINFO`
  (`internal/nfs/nfs3.go:16-17`, `:586-590`). A `WRITE` copies its payload out
  of the record (`internal/xdr/xdr.go:139`, reached from `nfs3.go:291`).

**A correction to the issue's account.** A client that sends only fragment
headers does not make one connection hold 512 MiB. The reader holds one partial
record at a time, so such a client holds 8 MiB on each connection. Across 64
connections that is 512 MiB, which is ADR 0056's figure. The 512 MiB on one
connection needs a different client. That client sends 65 whole records of
8 MiB, and keeps 64 calls in progress, for example `WRITE`s that backpressure
holds (ADR 0003). Across 64 connections that is about 33 GiB. Both cases are
real. Only the first is cheap for the client.

**The owner's decisions of 2026-12-17** (decisions 1 to 4 of the v0.2.2 plan,
accepted as the architect recommended them):

1. Lower `maxRecord` from 8 MiB to 1 MiB and 4 KiB.
2. Add no byte budget beyond the existing counts. A header alone costs at most
   64 KiB.
3. What a client past the bound sees does not change.
4. The change is not marked `BREAKING:`.

**Where the value comes from.** The Linux NFS server, knfsd, refuses a fragment
that makes a record longer than `sv_max_mesg`. That is its largest payload plus
one page, rounded up to a page (*Sources*). strata's largest payload is a
`WRITE` of `wtmax`, 1 MiB. The rest of such a call is at most 928 bytes:

| Part | Bytes, at most |
|---|---|
| Call header: xid, message type, RPC version, program, version, procedure | 24 |
| Credential: flavor, length and a body of at most 400 (ADR 0044 §1) | 408 |
| Verifier: the same | 408 |
| File handle: length and at most 64 bytes | 68 |
| Offset, count, stable and the length of the data | 20 |

So 1 MiB and one page of 4 KiB holds every call that keeps to `wtmax`.

## Decision

### 1. The limit

```go
// maxRecord bounds a single RPC record (ADR 0057 §1).
const maxRecord = 1<<20 + 4<<10 // 1052672 bytes
```

- A record's length is the sum of the lengths of its fragments. The headers of
  4 bytes do not count.
- `readRecord` checks each fragment header before it reads any byte of that
  fragment, as it does today. If the record's length so far plus the length the
  header claims is more than `maxRecord`, it returns an error. The text of the
  error stays `sunrpc: record exceeds %d bytes`, now with 1052672.
- The limit is the same for every program, NFS, MOUNT and NULL alike. The
  program is not known until the record has been read (ADR 0044, *Alternatives
  considered*).

### 2. The buffer grows as the bytes arrive

While `readRecord` reads a record, two numbers describe it:

- **claimed** is the sum of the lengths that the record's fragment headers have
  given so far, the current fragment's included;
- **arrived** is the number of fragment bytes that have been read so far.

At every moment, the capacity of the buffer that holds the record is:

- **at most claimed**, and
- **at most the greater of 64 KiB and twice arrived.**

So a header alone costs at most 64 KiB. A record grows by at most doubling as
its bytes arrive. A record that has arrived whole has a capacity equal to its
length, because then claimed equals arrived.

When the buffer grows, the bytes move to a new array, and the old array is left
to the garbage collector. The rule is about the buffer that holds the record,
not about arrays that are already garbage. How the code reads into the buffer,
and how much it grows each time within the rule, is the code's choice. It must
use explicit capacities. Go's `append` growth and `bytes.Buffer` can each give a
capacity above claimed.

### 3. `readRecord` keeps its signature

```go
func readRecord(r io.Reader) (rec []byte, started bool, err error)
```

- **`started`** keeps ADR 0056 §4's meaning: on an error, it reports whether any
  byte of the record had been read, a part of the first header included.
- **On success** `err` is nil, `started` is true, and `rec` holds the record's
  bytes in order. A record of no bytes has length 0, and `rec` may be nil.
- **On an error** `rec` is nil. Apart from the length error of §1, the error is
  the reader's error as the reader gave it, not wrapped. So a deadline still
  matches `os.ErrDeadlineExceeded`, and end of file before any byte is still
  `io.EOF`, as `serveConn` needs (ADR 0056 §4). Which error a record cut off
  partway gives is not part of this decision.

### 4. The bounds

| What | Bound |
|---|---|
| A record being read | at most claimed, and at most the greater of 64 KiB and twice arrived |
| A whole record | its length, at most `maxRecord` |
| One connection | at most 65 records: 64 held by calls in progress, and one read whole that waits for a slot. That is 65 × 1052672 bytes, about 65 MiB |
| All connections | 64 × 65 × 1052672 bytes, about 4.1 GiB |
| A client that sends only headers, on 64 connections | at most 64 × 64 KiB, 4 MiB, for at most 6 minutes (ADR 0056 §4) |

Only a client that sends every byte of 65 records on each connection, and keeps
64 calls in progress on each, reaches the bounds for one connection and for all.
While one record waits for a slot, the reader reads nothing, so a partial record
and a record that waits never exist at the same time.

These bounds count record buffers only. A `WRITE`'s copy of its payload, at
most 1 MiB for each call in progress, is the handler's memory (#58).

### 5. What a client past the bound sees

Nothing changes:

- **A record longer than `maxRecord`.** `readRecord` returns its error. The read
  loop ends and makes the `Debug` record `connection closed`. The connection
  still answers every call it admitted before, and then closes, as ADR 0056 §4
  says for any end of the read loop. The record gets no reply.
- **More than 64 calls in flight.** The reader waits for a slot and reads
  nothing meanwhile. TCP then holds the client back.

### 6. What does not change

- `serveConn`, `admit`, `Shutdown`, `writeRecord` and `dispatch`.
- `maxInFlight`, 64; `maxConns`, 64; `idleTimeout`, 6 minutes; every read
  deadline.
- The wire format, flags, configuration and the `vfs` interface.

### 7. The rules and TLA+

- **The state rule** does not reach this. It adds no state.
- **The policy rule** does not reach this. The limit judges whether a request is
  well formed, as ADR 0052 §6 says of its own limit. It does not judge who the
  caller is (ADR 0018 §2).
- **No exemption** is needed.
- **Not traced.** `readRecord` and `maxRecord` are in no row of
  `docs/tla/trace.tsv`, and `serveConn`, which is in rows, does not change. No
  module models a record's length. So nothing under `docs/tla/` changes, and the
  PR needs no TLC run.

**What review checks:**

1. `maxRecord` is `1<<20 + 4<<10`, and its comment cites this ADR.
2. The check of §1 is made before any byte of the fragment is read, and before
   any allocation for it.
3. Every allocation of the record's buffer keeps §2's two limits. No `append`
   that can grow the buffer, and no `bytes.Buffer`, holds the record.
4. A whole record is returned with a capacity equal to its length.
5. No read goes past the end of the current fragment, so the next header is
   never read as data.
6. `readRecord`'s signature and `started` are as in §3, and errors other than
   §1's are returned as the reader gave them.
7. `serveConn` does not change.
8. `readRecord`'s doc comment gains
   `Spec: docs/adr/0057-an-rpc-record-is-at-most-1-mib-and-4-kib-and-its-memory-grows-as-it-arrives.md §1, §2, §3`.

### 8. What the tests show

The tests are in package `sunrpc`, in a new file. Every wait is bounded at 5 s or
less. No test calls `t.Parallel`, because two of them measure the heap. Each test
releases every server, connection and held handler in its cleanup.

**Allocation** is measured with `runtime.ReadMemStats`. `TotalAlloc` after a call
minus `TotalAlloc` before it counts the bytes that the call allocated, garbage
included. A test that measures allocation takes the smallest of three tries.

- **M1. The value.** `maxRecord` is `1<<20 + 4<<10`, 1052672.
- **M2. A header alone.** A reader gives a 4-byte header that claims a last
  fragment of `maxRecord` bytes, and then `io.EOF`. `readRecord` returns a
  non-nil error, `started` true and a nil `rec`. It allocates less than 128 KiB.
- **M3. A second header alone.** A reader gives a header for a fragment that is
  not last, of 100000 bytes, then those 100000 bytes, then a header for a last
  fragment of `maxRecord - 100000` bytes, and then `io.EOF`. `readRecord`
  returns a non-nil error and `started` true. It allocates less than 512 KiB.
- **M4. A whole record is exact.** A record in three fragments, of 70001 bytes,
  0 bytes and 200003 bytes, the last marked last, each with its own byte
  pattern, comes back as the three joined. Its length and its capacity are both
  270004. A record of one last fragment of 5 bytes comes back with length and
  capacity 5.
- **M5. The bound's edges.**
  - One last fragment of exactly `maxRecord` bytes is read whole.
  - Two fragments that sum to exactly `maxRecord` are read whole.
  - A last fragment whose header claims `maxRecord + 1` bytes, with that many
    bytes after it in the reader, gives a non-nil error and `started` true. The
    reader has given no byte after the header, and less than 128 KiB is
    allocated.
  - A fragment of `maxRecord` bytes that is not last, then a header that claims
    1 more byte, gives a non-nil error. The reader has given no byte after the
    second header.
- **M6. The done-when test: headers alone on 64 connections.** A server from
  `NewServer` serves on `127.0.0.1:0`, with a handler registered. After
  `runtime.GC()`, the test reads `HeapAlloc`. It opens 64 connections, and on
  each sends only a header that claims a last fragment of `maxRecord` bytes.
  500 ms later, and again 1.5 s later, after `runtime.GC()` each time,
  `HeapAlloc` has grown by less than 16 MiB. The handler is never called.
- **M7. What a client past the bound sees.** A handler holds the first call it
  gets until the test releases it. On one connection the client sends that call,
  waits 200 ms, then sends a header that claims a last fragment of
  `maxRecord + 1` bytes. The test then releases the held call. Within 5 s of the
  release the client reads exactly one whole reply record, whose xid is the first
  call's, and then end of file or an error. The handler was called once.

Every existing test still passes.

**The expected red run**, against the code without the fix:

| Test | Without the fix |
|---|---|
| M1 | fails: `maxRecord` is 8388608 |
| M2 | fails: `readRecord` allocates 8 MiB for the header |
| M3 | fails: it allocates the second fragment, about 8 MiB, for its header |
| M4 | fails: `append` gives a capacity above the length |
| M5 | passes: the length check already comes before the allocation |
| M6 | fails: `HeapAlloc` grows by about 512 MiB |
| M7 | passes: a record past the limit already closes the connection this way |

M5 and M7 are guards that the change keeps what already holds.

### 9. Compatibility

**Not breaking.** No deployment has to act. A client that keeps to `wtmax` sends
no record longer than 1 MiB and 928 bytes, which §1 allows.

- The Linux client lowers its `wsize` and `rsize` to the server's `wtmax` and
  `rtmax` (*Sources*).
- The macOS client did the same in the source that Apple published for
  `xnu-7195.141.2` (*Sources*). Later macOS sources were not found.

A client that sends a larger `WRITE` gets a different result. Before, strata
wrote the first 1 MiB and its reply gave that count (`nfs3.go:296-302`). Now its
connection is closed. No client that does this is known.

### 10. Other ADRs that cite 8 MiB

These ADRs give 8 MiB as a bound on a record. Each statement stays true with the
smaller limit, so none is rewritten:

- **ADR 0003**, §6: up to about 512 MiB of payload copies on one connection at
  the 8 MiB maximum. That is now at most about 65 MiB.
- **ADR 0029**, *Context* and §6: a record, and so a symbolic link's target over
  NFS, is at most 8 MiB.
- **ADR 0052**, *Context*, §7, *Assumptions* and *Alternatives considered*: a
  target in a record of up to 8 MiB.

ADR 0044, ADR 0055 and ADR 0056 leave this memory to #231. Each has a revision
that names this ADR. ADR 0052's *What this does not decide* also names #231, and
has no such revision yet. `docs/nfsv4-assessment.md` names the new value.

### 11. CHANGES

This line is pinned. The architect adds it under *Unreleased* after coder's
commit has landed:

> strata refuses an RPC record longer than 1 MiB and 4 KiB by closing the connection, where before it took records up to 8 MiB, and it takes memory for a record only as its bytes arrive, so a client that sends only a record's header no longer makes it hold 8 MiB.

It is not marked breaking, for the reasons in §9.

## Assumptions

Each is my judgement, except the owner's decisions in *Context*.

1. **One page of 4 KiB above the payload**, as knfsd has it. The largest call
   that keeps to `wtmax` needs 928 bytes above it (*Context*), so the page leaves
   room, and the value is the precedent of a real server.
2. **64 KiB for a header alone, and a growth of at most twice what has arrived**
   (§2). With these, a client must send about half a buffer's bytes for each
   byte that strata holds, and the copies as a record grows cost at most about
   twice its length in all.
3. **The capacity is never above claimed** (§2). Then a whole record holds no
   spare bytes for as long as its call runs, and §4's bounds are exact.
4. **No byte budget** (§4) is the owner's decision 2. A budget would make the
   reader wait in the middle of a record, and ADR 0056 §4 cuts off a record that
   has begun and does not arrive in time.
5. **Errors pass through unwrapped** (§3), so that `serveConn`'s tests for
   `io.EOF` and `os.ErrDeadlineExceeded` keep working without a change to it.
6. **The record past the limit keeps its `Debug` record**, `connection closed`
   (§5). A client that keeps to `wtmax` never reaches the limit, so the record
   shows a fault or an attack. But this ADR changes no log record, and the
   owner's decision 3 keeps what a client sees.
7. **The figure of 65 records on one connection** comes from reading
   `serveConn` (*Context*), not from a measurement.
8. **The macOS client keeps to `wtmax`.** I checked this in `xnu-7195.141.2`
   only, not in a current macOS source. strata's own mounts on macOS have worked
   with `wtmax` at 1 MiB, but nothing recorded the size of their records.
9. **The test thresholds**: 128 KiB, 512 KiB and 16 MiB, against 8 MiB, about
   8 MiB and about 512 MiB without the fix (§8). Each leaves a wide margin on
   both sides. The waits of 500 ms and 1.5 s in M6 are guesses at how long the
   server needs to read 64 headers.
10. **Read, not run.** Every statement about the code was checked by reading it
    at `efcdb1b`.

## Alternatives considered

- **Keep 8 MiB, and only grow the buffer as bytes arrive.** That fixes the case
  of headers alone. A client that sends whole records could still make one
  connection hold about 520 MiB, and all of them about 33 GiB.
- **A byte budget for each connection or for the server** (Assumption 4).
- **A lower `maxInFlight`.** ADR 0056 kept it at 64, and the owner did not ask
  to change it.
- **A limit for each program.** The program is not known until the record has
  been read.
- **Read each fragment into fixed pieces and join them at the end.** The join
  makes one more copy of the whole record. §2 lets the code grow one buffer
  instead.

## Consequences

- A fragment header costs at most 64 KiB, not up to 8 MiB.
- One connection can hold at most about 65 MiB of records, and all connections
  about 4.1 GiB. A client has to send those bytes, and keep calls in progress,
  to make strata hold them.
- A record of several fragments, and a record that arrives slowly, is copied
  as its buffer grows. A whole record is copied at most about twice its length
  in all.
- A client that sends a `WRITE` above `wtmax` now loses its connection. None is
  known.
- ADR 0003 §6's figure of up to about 512 MiB of payload copies on one
  connection is now at most about 65 MiB.

## What this does not decide

- **A `WRITE`'s copy of its payload**, and whether its record stays reachable
  while the call waits (#58).
- **The memory of replies that wait for a blocked write.** A READ reply can be
  1 MiB, and 64 of them can wait on one connection. #237 bounds how long.
- **A byte budget**, for each connection or for the server (Assumption 4).
- **`maxInFlight`**, which stays 64.

## Sources

Fetched on 2026-12-17 through a tool that summarises a page and quotes short
passages. So the quotations are from the tool's summary. The Linux sources are
`master` on that date.

- **RFC 5531**, §11, *Record Marking Standard*: a fragment header of 4 bytes, whose
  highest bit marks the last fragment and whose other 31 bits give the
  fragment's length. (*Context*, §1)
- **Linux `net/sunrpc/svc.c`**,
  <https://raw.githubusercontent.com/torvalds/linux/master/net/sunrpc/svc.c>, in
  `__svc_create`: `serv->sv_max_mesg = roundup(serv->sv_max_payload + PAGE_SIZE, PAGE_SIZE);`.
  (*Context*, Assumption 1)
- **Linux `net/sunrpc/svcsock.c`**,
  <https://raw.githubusercontent.com/torvalds/linux/master/net/sunrpc/svcsock.c>,
  in `svc_tcp_recv_actor`: `if (svc_sock_reclen(svsk) + svsk->sk_datalen >`
  `svsk->sk_xprt.xpt_server->sv_max_mesg)`, which logs "oversized RPC fragment"
  and stops the read. The tool also reported that the receive path fills pages it
  already has, and does not allocate the whole record when the header arrives.
  (*Context*, §2)
- **Linux `fs/nfsd/nfsd.h`** and **`fs/nfsd/nfssvc.c`**: knfsd's default
  payload is `NFSSVC_DEFBLKSIZE`, `4 * 1024 * 1024` on that date, made smaller on
  a host with little memory, and passed to `svc_create_pooled`. So knfsd's limit
  is 4 MiB and 4 KiB today, and strata's payload of 1 MiB gives 1 MiB and 4 KiB.
  (*Context*)
- **Linux `fs/nfs/client.c`**, in `nfs_server_set_fsinfo`:
  `if (fsinfo->wtmax >= 512 && server->wsize > fsinfo->wtmax)` sets `wsize` from
  `wtmax`, and the same for `rsize` and `rtmax`. (§9)
- **Apple `xnu-7195.141.2`, `bsd/nfs/nfs_vfsops.c`**,
  <https://raw.githubusercontent.com/apple-oss-distributions/xnu/xnu-7195.141.2/bsd/nfs/nfs_vfsops.c>,
  in `nfs3_fsinfo`: `if ((maxsize > 0) && (maxsize < nmp->nm_wsize))` sets
  `nm_wsize` from the server's maximum, and the same for `nm_rsize`. The `main`
  branch of the same repository had no such file on that date. (§9,
  Assumption 8)
