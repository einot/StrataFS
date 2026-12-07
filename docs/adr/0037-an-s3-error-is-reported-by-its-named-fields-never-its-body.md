# 0037. An S3 error is reported by its named fields, never by its body

**Status:** Accepted
**Date:** 2026-12-07
**Revised:** 2026-12-07 — §6's trace pass made, after coder's commit
`3141264`: the eighteen rows of `docs/tla/trace.tsv` that name
`internal/store/s3.go` stand unchanged, and the statements of the commit
CommitProtocol is checked against, in the module's header comment,
`docs/tla/README.md` and `docs/vocabulary.md` V3, now name `3141264` for
those rows (Assumption 14, rewritten). No decision moved.
**Issue:** #21

## Context

Every line number here is from `1700ccc`.

**What happens now.** `errorFor`, in `internal/store/s3.go:167-190`, turns
every response the S3 client did not expect into an error. It reads at most
64 KiB of the body (`:168`), unmarshals it into `s3Error`, which has two
fields, `Code` and `Message` (`:159-162`), and maps a 404, a 412, a 409, a
501 and the codes `NoSuchKey`, `NoSuchBucket`, `PreconditionFailed` and
`ConditionalRequestConflict` to the sentinels `ErrNotFound`,
`ErrPrecondition` and `ErrUnsupported` (`:174-184`). For any other answer it
returns

```go
msg := e.Message
if msg == "" {
	msg = strings.TrimSpace(string(body))
}
return fmt.Errorf("store: %s %s: HTTP %d %s: %s", method, key, resp.StatusCode, e.Code, msg)
```

so an error document with no `Message`, or a body that is not XML at all,
lands in the error whole, up to 64 KiB of it.

**Why that leaks.** An S3 error document carries more than its code and
message. AWS documents that "many error responses contain additional
structured data meant to be read and understood by a developer diagnosing
programming errors", and that "the `StringToSign` element of the
`SignatureDoesNotMatch` error document tells you exactly what request
canonicalization the system is using" (*Sources*). Reports of the document
show it also carrying `AWSAccessKeyId`, `SignatureProvided`,
`StringToSignBytes`, `CanonicalRequest` and `CanonicalRequestBytes`
(*Sources*, secondhand). Today none of those reach the error, because they
are dropped with the rest of the document whenever `Message` is set. They
reach it whenever `Message` is absent, and from any server that writes them
into `Message` itself, and a body that is not an S3 error document, such as
a proxy's HTML page or a JSON error from a gateway, reaches it whole.

The error goes where every store error goes: into `blobfs`'s log records as
`err` (for example `internal/blobfs/commit.go:801-802`, `:993`), into the
NFS server's `rpc handler failed` record (`internal/sunrpc/rpc.go:578`), and
into `-check`'s report, which prints it with `%v`
(`cmd/strata/check.go:107`, `:259` and the rest). The secret access key is
never sent, so no server can echo it. The access key ID, the session token
(sent as `X-Amz-Security-Token`, `internal/store/sigv4.go:40-42`) and the
string to sign are sent or derivable, and can.

**Why it matters first.** `SignatureDoesNotMatch` is the first error of a
misconfigured endpoint: a region the server disagrees with, a clock that is
off, path-style against virtual-host addressing. So the error an operator
meets while setting up a new cluster is the one that echoes the most (#21).

**What the issue asks.** A `SignatureDoesNotMatch` body that holds
`<AWSAccessKeyId>` and `<StringToSign>` gives an error that mentions
neither; the error still names the operation, the key, the HTTP status and
the S3 error code; and a test feeds a realistic body through the path and
shows the credential material absent. Its sketch, which it leaves to the
architect: build the message from named fields only, put a fixed
placeholder where a body does not parse, and, if the raw body is needed,
gate it behind an opt-in flag whose help text says that it may log
credentials. It asks besides that `Head`, whose response has no body, still
gets a useful message.

**What is fixed.** The owner's release plan puts #21 in v0.1, with no
decision on its shape. Breaking changes are allowed until the first
release, and nothing outside the standard library is used.

## Decision

### 1. `errorFor` takes the strings it must never repeat

```go
// internal/store, in s3.go

// errorFor turns a non-2xx response into a typed error. ...
func errorFor(method, key string, resp *http.Response, withhold []string) error
```

- `withhold` is the strings no error text may contain. Every call of
  `errorFor` in `s3.go` passes the calling `S3`'s own credentials:
  `AccessKeyID`, `SecretAccessKey` and `SessionToken`, whether or not each
  is empty. There are seven calls today, one in each of `GetWithETag`,
  `GetRange`, `Head`, `Put`, `PutIfMatch`, `Delete` and `List`, with
  `GetWithETag` serving `Get`. Every call added later passes them too.
- An empty string in `withhold` is ignored. It matches nothing, so a mount
  with no session token withholds nothing on its account.
- The name stays `errorFor`, so `docs/tla/trace.tsv`'s rows that name it
  still find it (§6).

### 2. The classification is unchanged

`errorFor` reads the body and classifies the answer exactly as at
`1700ccc`:

- it reads at most 65,536 bytes of `resp.Body` (`64<<10`), and closes it;
- it unmarshals what it read into a struct whose `Code` field is tagged
  `xml:"Code"`, ignoring the unmarshal's error, as now, so that a document
  that fails partway, or whose root is not `Error`, classifies by whatever
  `Code` it yielded, as now;
- it returns `ErrNotFound` for a 404 or the code `NoSuchKey` or
  `NoSuchBucket`; `ErrPrecondition` for a 412, a 409, or the code
  `PreconditionFailed` or `ConditionalRequestConflict`; `ErrUnsupported`
  for a 501; in that order of cases, each sentinel returned bare, as now.

If the struct gains fields for §3, it gains no tag that constrains the root
element: an `XMLName xml.Name` field, if added, is untagged, because a
tagged one makes `xml.Unmarshal` refuse any other root and would change
which `Code` the switch sees. Nothing in this section, and nothing that
decides which sentinel an answer becomes, changes, so no action of
`docs/tla/CommitProtocol.tla` changes (§6).

### 3. Every other answer is described by named fields alone

For an answer the classification does not map, `errorFor` returns an error
whose `Error()` text is exactly:

```text
store: <method> <key>: HTTP <status>[ <name>][: <detail>][ (<extras>)]
```

The parts in brackets are present or absent by the rules below; nothing
else is ever in the text. The error wraps nothing.

**The document.** The body *is an S3 error document* when `xml.Unmarshal`
of the bytes read returns a nil error and the root element's local name is
exactly `Error`, in any namespace. Otherwise it is not, and nothing parsed
from it is shown. That includes a body that is empty, one that fails to
parse, and a well-formed document with another root, such as an XHTML page.

**The parts:**

- `<method>` and `<key>` are `errorFor`'s arguments, as given, and
  `<status>` is `resp.StatusCode` in decimal.
- `<name>` is the document's `Code`, kept (below), when the body is an S3
  error document and its `Code` is not empty after trimming. Otherwise it is
  `http.StatusText(status)`, and if that is empty too, `<name>` and the
  space before it are absent.
- `<detail>`:
  - when the body is an S3 error document whose `Message` is not empty after
    trimming: the `Message`, kept;
  - when the body is not an S3 error document and at least one byte was
    read: `error body not shown (<n> bytes, not an S3 error document)`,
    where `<n>` is the number of bytes read, in decimal, at most 65,536;
  - otherwise, absent, with the `: ` before it.
- `<extras>` is the items below that are present, in this order whatever
  the order of the document's elements, joined by `, `. If none is present,
  `<extras>` and the ` (` and `)` around it are absent. An item is present
  when its source is not empty after trimming:

  | Item | Source | Kept to |
  |---|---|---|
  | `region <v>` | the document's `Region` | 128 bytes |
  | `endpoint <v>` | the document's `Endpoint` | 128 bytes |
  | `server time <v>` | the document's `ServerTime` | 128 bytes |
  | `resource <v>` | the document's `Resource` | 128 bytes |
  | `request id <v>` | the document's `RequestId`; when that is absent or empty after trimming, or the body is not an S3 error document, the response header `X-Amz-Request-Id` | 128 bytes |
  | `host id <v>` | the document's `HostId`; when that is absent or empty after trimming, or the body is not an S3 error document, the response header `X-Amz-Id-2` | 128 bytes |

  The first four come only from an S3 error document. `resp.Header` may be
  nil, which reads as no header.

**Keeping a value.** A value is shown only through this rule, applied to
the whole value before any of it is cut. `<limit>` is 256 bytes for
`Message` and 128 bytes for every other value, `Code` included.

1. Trim leading and trailing white space (`strings.TrimSpace`). The rules
   above have already made a value that trims to empty absent.
2. If the value contains, as a substring, compared byte for byte, any
   non-empty string of `withhold`, show `[redacted]`.
3. If the value contains the substring `AWS4-HMAC-SHA256`, show
   `[redacted]`. Every SigV4 string to sign and `Authorization` header begins
   with it (*Sources*).
4. If the value is not valid UTF-8, or contains any rune for which
   `unicode.IsControl` holds, a line feed, carriage return or tab among them,
   show `[redacted]`. A string to sign and a canonical request are lines
   joined by line feeds (*Sources*).
5. If the value is longer than `<limit>` bytes, show its longest prefix that
   is at most `<limit>` bytes and ends on a rune boundary, followed by `...`
   (three ASCII full stops).
6. Otherwise show the value as trimmed.

Steps 2 to 4 replace the whole value, never part of it, and run before
step 5, so a credential that straddles the limit is still withheld, and no
partial match is left to be completed by a neighbouring field. Nothing that
§1 to §3 do not name is read from the document or the headers: every other
element, `AWSAccessKeyId`, `StringToSign`, `SignatureProvided`,
`StringToSignBytes`, `CanonicalRequest` and `CanonicalRequestBytes` among
them, and every other header, is never shown.

### 4. Worked examples

Each example is a call `errorFor(method, key, resp, withhold)` with
`resp.StatusCode`, `resp.Body` and `resp.Header` as given, and the exact
text of the returned error. These are the bodies the tests use. They are
composed from the documented structure and from published reports, not
captured from a server (Assumption 15).

**E1. AWS, `SignatureDoesNotMatch`.** Status 403, no header, `withhold` =
`AKIAIOSFODNN7EXAMPLE`, `wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY`, `""`;
method `GET`, key `chunks/7f/3a`. The body, whose line feeds are part of it:

```xml
<?xml version="1.0" encoding="UTF-8"?>
<Error><Code>SignatureDoesNotMatch</Code><Message>The request signature we calculated does not match the signature you provided. Check your key and signing method.</Message><AWSAccessKeyId>AKIAIOSFODNN7EXAMPLE</AWSAccessKeyId><StringToSign>AWS4-HMAC-SHA256
20130524T000000Z
20130524/us-east-1/s3/aws4_request
7344ae5b7ee6c3e7e6b0fe0640412a37625d1fbfff95c48bbb2dc43964946972</StringToSign><SignatureProvided>f0e8bdb87c964420e857bd35b5d6ed310bd44f0170aba48dd91039c6036bdb41</SignatureProvided><StringToSignBytes>41 57 53 34 2d 48 4d 41 43 2d 53 48 41 32 35 36 0a 32 30 31 33</StringToSignBytes><CanonicalRequest>GET
/test.txt

host:examplebucket.s3.amazonaws.com
range:bytes=0-9
x-amz-content-sha256:e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855
x-amz-date:20130524T000000Z

host;range;x-amz-content-sha256;x-amz-date
e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855</CanonicalRequest><CanonicalRequestBytes>47 45 54 0a 2f 74 65 73 74 2e 74 78 74 0a</CanonicalRequestBytes><RequestId>4442587FB7D0A2F9</RequestId><HostId>nDJ1VbXTlz0DMpDYbm3HiK+0GmFMx2BUNE+QR0c3qBUnoLXoyRYZrQ5c4IizS/ccq0R3Cmsghmk=</HostId></Error>
```

```text
store: GET chunks/7f/3a: HTTP 403 SignatureDoesNotMatch: The request signature we calculated does not match the signature you provided. Check your key and signing method. (request id 4442587FB7D0A2F9, host id nDJ1VbXTlz0DMpDYbm3HiK+0GmFMx2BUNE+QR0c3qBUnoLXoyRYZrQ5c4IizS/ccq0R3Cmsghmk=)
```

The text holds none of `AKIAIOSFODNN7EXAMPLE`, `AWS4-HMAC-SHA256`,
`20130524/us-east-1/s3/aws4_request`, `7344ae5b`, `f0e8bdb8`,
`x-amz-date`, `examplebucket` or `41 57 53 34`.

**E2. MinIO, `SignatureDoesNotMatch`.** MinIO's error document carries
`Code`, `Message`, `Key`, `BucketName`, `Resource`, `Region`, `RequestId`
and `HostId`, and its message for this code is the one below (*Sources*).
Status 403, no header, `withhold` = `strata-access`, `strata-secret`;
method `PUT`, key `root`. The body is one line after the declaration:

```xml
<?xml version="1.0" encoding="UTF-8"?>
<Error><Code>SignatureDoesNotMatch</Code><Message>The request signature we calculated does not match the signature you provided. Check your key and signing method.</Message><Key>root</Key><BucketName>strata-test</BucketName><Resource>/strata-test/root</Resource><Region>us-east-1</Region><RequestId>187D5C3A9B2E4F01</RequestId><HostId>dd9025bab4ad464b049177c95eb6ebf374d3b3fd1af9251148b658df7ac2e3e8</HostId></Error>
```

```text
store: PUT root: HTTP 403 SignatureDoesNotMatch: The request signature we calculated does not match the signature you provided. Check your key and signing method. (region us-east-1, resource /strata-test/root, request id 187D5C3A9B2E4F01, host id dd9025bab4ad464b049177c95eb6ebf374d3b3fd1af9251148b658df7ac2e3e8)
```

**E3. A credential in `Message`.** Status 403, `withhold` =
`AKIAIOSFODNN7EXAMPLE`; `GET root`; body
`<Error><Code>InvalidAccessKeyId</Code><Message>The access key ID AKIAIOSFODNN7EXAMPLE does not exist in our records.</Message><RequestId>R3REQ</RequestId></Error>`:

```text
store: GET root: HTTP 403 InvalidAccessKeyId: [redacted] (request id R3REQ)
```

**E4. A string to sign on one line in `Message`.** Status 403, `withhold`
nil; `GET root`; body
`<Error><Code>SignatureDoesNotMatch</Code><Message>Signature mismatch; string to sign: AWS4-HMAC-SHA256 20130524T000000Z 20130524/us-east-1/s3/aws4_request 7344ae5b7ee6c3e7e6b0fe0640412a37625d1fbfff95c48bbb2dc43964946972</Message></Error>`:

```text
store: GET root: HTTP 403 SignatureDoesNotMatch: [redacted]
```

**E5. A canonical request in `Message`.** As E4, with the `Message` the six
lines `GET`, `/root`, an empty line, `host:127.0.0.1:9000`,
`x-amz-date:20130524T000000Z` and `host;x-amz-date`, joined by line feeds:
the same text as E4.

**E6. A session token in `RequestId`.** Status 400, `withhold` =
`AKIAIOSFODNN7EXAMPLE`, `wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY`,
`FwoGZXIvYXdzEXAMPLESESSIONTOKEN`; `GET root`; body
`<Error><Code>ExpiredToken</Code><Message>The provided token has expired.</Message><RequestId>FwoGZXIvYXdzEXAMPLESESSIONTOKEN</RequestId></Error>`:

```text
store: GET root: HTTP 400 ExpiredToken: The provided token has expired. (request id [redacted])
```

**E7. Empty strings in `withhold` match nothing.** Status 403, `withhold` =
`""`, `""`; `DELETE snapshots/0000000001`; body
`<Error><Code>AccessDenied</Code><Message>Access Denied</Message></Error>`:

```text
store: DELETE snapshots/0000000001: HTTP 403 AccessDenied: Access Denied
```

**E8. The order of the extras.** Status 301, `withhold` nil; `GET k`; the
elements in the reverse of §3's order:
`<Error><Code>PermanentRedirect</Code><Message>M</Message><HostId>H</HostId><RequestId>Q</RequestId><Resource>/b/k</Resource><ServerTime>2026-12-07T10:00:00Z</ServerTime><Endpoint>b.s3.eu-west-1.amazonaws.com</Endpoint><Region>eu-west-1</Region></Error>`:

```text
store: GET k: HTTP 301 PermanentRedirect: M (region eu-west-1, endpoint b.s3.eu-west-1.amazonaws.com, server time 2026-12-07T10:00:00Z, resource /b/k, request id Q, host id H)
```

**E9. A region mismatch.** Status 400, `withhold` nil; `GET ?list-type=2`,
which is the key `List` passes; body
`<Error><Code>AuthorizationHeaderMalformed</Code><Message>The authorization header is malformed; the region 'us-east-1' is wrong; expecting 'eu-west-1'</Message><Region>eu-west-1</Region><RequestId>R10REQ</RequestId><HostId>R10HOST</HostId></Error>`:

```text
store: GET ?list-type=2: HTTP 400 AuthorizationHeaderMalformed: The authorization header is malformed; the region 'us-east-1' is wrong; expecting 'eu-west-1' (region eu-west-1, request id R10REQ, host id R10HOST)
```

**E10. Not an S3 error document.** `<n>` is the body's length in bytes.

| Status, call | Body | Text |
|---|---|---|
| 502, `PUT root` | `<html><head><title>502 Bad Gateway</title></head><body><h1>502 Bad Gateway</h1></body></html>` | `store: PUT root: HTTP 502 Bad Gateway: error body not shown (<n> bytes, not an S3 error document)` |
| 403, `GET root`, `withhold` = `AKIAIOSFODNN7EXAMPLE` | `{"error":"SignatureDoesNotMatch","accessKeyId":"AKIAIOSFODNN7EXAMPLE"}` | `store: GET root: HTTP 403 Forbidden: error body not shown (<n> bytes, not an S3 error document)` |
| 403, `GET root` | `<Error><Code>SignatureDoesNotMatch</Code><Message>unterminated` | `store: GET root: HTTP 403 Forbidden: error body not shown (<n> bytes, not an S3 error document)` |
| 400, `GET root` | `<Fault><Code>InvalidArgument</Code><Message>m</Message></Fault>` | `store: GET root: HTTP 400 Bad Request: error body not shown (<n> bytes, not an S3 error document)` |
| 400, `GET root` | 100,000 bytes of `x` | `store: GET root: HTTP 400 Bad Request: error body not shown (65536 bytes, not an S3 error document)` |

**E11. No body, as from `Head`.** Empty body, `withhold` nil, `HEAD k`:

| Status | Headers | Text |
|---|---|---|
| 403 | `X-Amz-Request-Id: R11REQ`, `X-Amz-Id-2: R11HOST` | `store: HEAD k: HTTP 403 Forbidden (request id R11REQ, host id R11HOST)` |
| 403 | none (`resp.Header` nil) | `store: HEAD k: HTTP 403 Forbidden` |
| 499 | none | `store: HEAD k: HTTP 499` |

**E12. A document without a code or a message.** Status 400, `GET root`,
`withhold` nil:

| Body | Text |
|---|---|
| `<Error><Message>Bad thing</Message></Error>` | `store: GET root: HTTP 400 Bad Request: Bad thing` |
| `<Error><Code>  </Code></Error>` | `store: GET root: HTTP 400 Bad Request` |

**E13. Lengths.** Status 400, `GET root`, `withhold` nil, and the body
`<Error><Code>InvalidArgument</Code>` followed by the one element given and
`</Error>`. A `Message` row's text is
`store: GET root: HTTP 400 InvalidArgument: ` followed by what the row
shows; the `Resource` row's is `store: GET root: HTTP 400 InvalidArgument (`
followed by what the row shows and `)`.

| Value | Shown as |
|---|---|
| `Message` of 256 `a` | the 256 `a`, whole |
| `Message` of 300 `a` | 256 `a` then `...` |
| `Message` of `a` then 150 `é`, U+00E9, two bytes each (301 bytes) | `a` then 127 `é` (255 bytes) then `...` |
| `Resource` of 200 `r` | `resource ` then 128 `r` then `...`, inside the extras |
| `Message` of 250 `a` then `AKIAIOSFODNN7EXAMPLE`, `withhold` = `AKIAIOSFODNN7EXAMPLE` | `[redacted]` |

**E14. The document's request ID wins.** Status 403, `GET root`,
`withhold` nil, headers `X-Amz-Request-Id: HDRREQ` and `X-Amz-Id-2:
HDRHOST`: body `<Error><Code>AccessDenied</Code><RequestId>DOCREQ</RequestId></Error>`
gives `store: GET root: HTTP 403 AccessDenied (request id DOCREQ, host id HDRHOST)`.

### 5. No flag shows the body

There is no option, flag or build tag that puts the raw body, or any field
§3 does not name, into an error or a log. #21 allowed one behind an explicit
opt-in; v0.1 does not have one (Assumption 9).

### 6. The TLA+ trace

`errorFor` is traced: its doc comment's `TLA+:` line names seven actions of
`docs/tla/CommitProtocol.tla`, and `docs/tla/trace.tsv` has a row for each.
`S3.GetWithETag`, `S3.Put` and `S3.PutIfMatch`, whose calls of `errorFor`
gain the `withhold` argument, are traced too: eighteen rows of
`trace.tsv` name a function in `internal/store/s3.go`, seven of them
`errorFor`.

What decides each of those actions is the classification of §2, which does
not change, and the store call around it, which does not change either. The
text of the error is not modelled. So this is ADR 0013 §8's refactor of
traced code: no action, property, configuration or row of
`docs/tla/manifest.tsv` changes, and TLC's outcome cannot differ.

- `errorFor` keeps its `TLA+:` line, on a line of its own directly above its
  declaration, unchanged; so do the three methods. Its doc comment gains a
  `Spec:` line citing this ADR, above the `TLA+:` line.
- A helper that `errorFor` calls to build the text, if the coder writes one,
  performs no action and gets no row and no `TLA+:` line.
- **The pass after coder's commit.** As for ADR 0032 and ADR 0033, the
  architect, re-dispatched on this branch after coder's commit, reads the
  eighteen rows that name `internal/store/s3.go` against that commit. The
  pass is expected to find every row standing, `locks` and `decided`
  included, since none of the four functions takes a lock, and nothing that
  decides an action moved; and to move the statements of the commit
  CommitProtocol is checked against, in the module's header comment, in
  `docs/tla/README.md` and in `docs/vocabulary.md` V3, so that they name
  coder's commit for those eighteen rows and keep `eaad27e` and `4bc9378`
  for the rest. CLAUDE.md's merge bar then asks the session for
  `bash scripts/tla.sh full` on the PR, and the PR merges alone, as one
  that changes `docs/tla/` does.

**The pass, made against `3141264`.** By reading `internal/store/s3.go` at
that commit, with no shell. The session reported that
`git diff --stat 1700ccc 3141264 -- internal cmd ':(exclude)*_test.go'`
lists `internal/store/s3.go` alone, 129 insertions and 18 deletions, and
that the merge bar passed there. What the reading found:

- `errorFor` reads, closes, unmarshals and classifies as at `1700ccc`: the
  64 KiB read, the `Close`, the `xml.Unmarshal` into `s3Error`, whose `Code`
  is still tagged `xml:"Code"` and whose new `XMLName` is untagged, and the
  switch, whose cases, order and bare sentinels are unchanged. The one
  difference before the switch is that the unmarshal's error is kept in
  `uerr`, which only the description reads. After the switch it returns
  `describeError`'s error. So its seven rows, `SwapReplyLost`,
  `SwapFailed`, `SwapConflict`, `SwapUnsupported`, `ProbeUnchanged`,
  `ProbeTheirs` and `ProbeFailed`, stand, `decided` included.
- `S3.GetWithETag`, `S3.Put` and `S3.PutIfMatch` changed only in the
  argument they pass to `errorFor`, `s.withheld()`. Their eleven rows stand.
- No function in the file takes a lock, the new `describeError`,
  `keepErrValue` and `S3.withheld` included, and none of them is called
  holding one of its own; each runs in its caller's frame, under whatever
  its caller holds. So every row's `locks` field stands.
- The new helpers perform no action and have no row. The file has exactly
  four `TLA+:` lines, each directly above the declaration of `errorFor`,
  `S3.GetWithETag`, `S3.Put` and `S3.PutIfMatch`, and unchanged;
  `errorFor`'s `Spec:` line is above its `TLA+:` line.
- `(*S3).do` is unchanged.

So `trace.tsv` does not change. The module's `Checked against` line,
`docs/tla/README.md`'s statement of it and `docs/vocabulary.md` V3's now
name `3141264` for the eighteen rows and keep `eaad27e` and `4bc9378` for
the rest. The module changed in that one header line and gained no
`Revised:` line, as for the passes of ADR 0030 to ADR 0032. No action,
configuration, property or row of `docs/tla/manifest.tsv` changes, so TLC's
outcome cannot differ from the run that calibrated the rows; the session
runs `bash scripts/tla.sh full` on the PR all the same, as the merge bar
asks.

### 7. The state and policy rules

- **The state rule.** `errorFor` holds no state: it reads one response and
  returns a value. Nothing here is a machine, and nothing is exempted.
- **The policy rule.** ADR 0018 §2: "A step the server takes on a store's
  answer ... comes from no caller". `errorFor` decides how to describe a
  store's answer, not whether any caller may do anything. It does not
  reach, and nothing is exempted. No row is added to `exemptions.md`.

### 8. `internal/vfs` and the docs

No change to `internal/vfs`. `README.md`, under *Passing credentials
without writing them down*, says that what a server echoes of the
credentials is not logged either, and links this ADR.

### 9. The test surface

`errorFor`, with §1's signature, and `S3`'s methods are this ADR's
interface. A test in package `store` may rely on:

- **The text.** For each of E1 to E14, `err.Error()` equal to the text
  given, with `resp` built as
  `&http.Response{StatusCode: s, Header: h, Body: io.NopCloser(strings.NewReader(b))}`;
  and for E1, E3, E4, E5, E6, E10's second row and E13's last, that the text
  contains none of the strings withheld or listed.
- **The classification.** That every row below gives an error for which
  `errors.Is` holds with the sentinel named, whatever `withhold` is, a
  credential-bearing body included:

  | Status | Body | Sentinel |
  |---|---|---|
  | 404 | empty | `ErrNotFound` |
  | 404 | E1's body | `ErrNotFound` |
  | 400 | `<Error><Code>NoSuchKey</Code></Error>` | `ErrNotFound` |
  | 400 | `<Error><Code>NoSuchBucket</Code></Error>` | `ErrNotFound` |
  | 400 | `<Fault><Code>NoSuchKey</Code></Fault>` | `ErrNotFound` |
  | 412 | empty | `ErrPrecondition` |
  | 409 | empty | `ErrPrecondition` |
  | 400 | `<Error><Code>PreconditionFailed</Code></Error>` | `ErrPrecondition` |
  | 400 | `<Error><Code>ConditionalRequestConflict</Code></Error>` | `ErrPrecondition` |
  | 501 | E1's body | `ErrUnsupported` |

  The `<Fault>` row pins §2's rule that the root element does not constrain
  the classification.
- **The read.** That `errorFor` closes `resp.Body`, for a sentinel and for
  a described answer alike.
- **The wiring.** Over an `httptest.Server` that answers every request with
  status 403 and an S3 error document that echoes the credentials in fields
  §3 keeps, and an `*S3` made by `NewS3` with path-style addressing, bucket
  `b`, and credentials whose three values are distinct and at least 16 bytes
  long: that `Get`, `GetWithETag`, `GetRange`, `Put`, `PutIfMatch` (with an
  ETag and with none), `Delete` and `List` each return an error whose text
  contains none of the three values and not `AWS4-HMAC-SHA256`, and does
  contain the method (`GET`, `PUT` or `DELETE`), the key passed (or
  `?list-type=2` for `List`), `403` and the document's code. For `Head`,
  whose response carries no body, the server sets `X-Amz-Request-Id` to the
  session token: the text contains `HEAD`, the key, `403` and `Forbidden`,
  and none of the three values. No status the client retries (5xx, 429) is
  used, so no test waits on a backoff.

Restated from `1700ccc`, where they are normative, for a test's use:

```go
// internal/store
type Credentials struct {
	AccessKeyID     string
	SecretAccessKey string
	SessionToken    string
}
type S3Config struct {
	Endpoint  string
	Bucket    string
	Region    string
	Creds     Credentials
	PathStyle bool
	Timeout   time.Duration
}
func NewS3(cfg S3Config) (*S3, error) // sends no request
func (s *S3) Get(ctx context.Context, key string) ([]byte, error)
func (s *S3) GetWithETag(ctx context.Context, key string) ([]byte, string, error)
func (s *S3) GetRange(ctx context.Context, key string, off, n int64) ([]byte, error) // n > 0 sends a request
func (s *S3) Head(ctx context.Context, key string) (ObjectInfo, error)
func (s *S3) Put(ctx context.Context, key string, data []byte) error
func (s *S3) PutIfMatch(ctx context.Context, key string, data []byte, etag string) (string, error)
func (s *S3) Delete(ctx context.Context, key string) error // 404 is success
func (s *S3) List(ctx context.Context, prefix, after string, max int) ([]ObjectInfo, error)
var ErrNotFound, ErrPrecondition, ErrUnsupported error
```

A path-style `*S3` sends an object request to `/<bucket>/<key>` and a
`List` to `/<bucket>` with the query `list-type=2`. Only 5xx and 429 are
retried, and never by `PutIfMatch`; a 403 is returned at once.

**What the tests cannot show** is left to review: that every call of
`errorFor` passes the `S3`'s own three credentials (the wiring test shows it
for the calls it reaches), that nothing else in the store builds an error
from a body, and §6's trace.

## Assumptions

Each is my judgement, not something the issue, the owner or an earlier ADR
required, except where it says so.

1. **An allowlist, not a denylist.** The issue's sketch suggests named
   fields; I took it. A denylist of credential-bearing elements would have
   to know every element every implementation adds, and fail open on the
   next one.
2. **Which fields are kept.** `Code`, `Message`, `Resource` and `RequestId`
   are the issue's list and AWS's common elements (*Sources*). I added
   `HostId`, the extended request ID AWS support asks for with the request
   ID; `Region`, which MinIO sends in every error and AWS in a region
   mismatch, the commonest first failure #21 names; and `Endpoint` and
   `ServerTime`, for a wrong-region redirect and a clock skew, the other two
   first failures #21 names. That AWS sends `Region` in
   `AuthorizationHeaderMalformed`, `Endpoint` in `PermanentRedirect` and
   `ServerTime` in `RequestTimeTooSkewed` is from recall and was not found in
   a primary source; a field a server does not send is simply absent, so a
   wrong recollection costs nothing. `Key` and `BucketName` are left out:
   the key is already in the text, and the bucket is the operator's own.
3. **`Message` is kept, filtered, not dropped.** It carries the one
   sentence that diagnoses most failures, such as which region the server
   expects. It is shown whole or not at all (§3, steps 2 to 4), not masked
   in place, so that no masking rule has to be right about where a secret
   ends.
4. **The marker `AWS4-HMAC-SHA256`** withholds AWS's `InvalidRequest`
   message "Please use AWS4-HMAC-SHA256." (*Sources*). strata always signs
   with SigV4, so it should never see that message, and the code still
   shows.
5. **Control characters and invalid UTF-8 withhold a value.** A string to
   sign and a canonical request are multi-line; no message I know of is.
   It also keeps a server's text from starting a new line in `-check`'s
   report or in a log.
6. **All three credentials are withheld**, the secret access key included,
   though it is never sent and so cannot be echoed. It costs one substring
   search and covers a proxy or a server that somehow has it. A credential
   is matched exactly, case-sensitively, at any length: a very short access
   key ID may withhold innocent text, which errs toward saying less.
7. **The limits**, 256 bytes for `Message` and 128 for every other value,
   are mine. AWS's messages in the examples are under 120 bytes, and its
   host IDs under 80. The `...` marker is ASCII so that a test and a `grep`
   need no Unicode.
8. **The request ID falls back to the response's headers.** It makes
   `Head`'s errors, which have no body, as traceable as any other, which is
   the issue's "consider also". The header names are AWS's; a server that
   does not send them gives nothing.
9. **No opt-in to the raw body in v0.1.** A flag is a compatibility promise
   once released, and the one diagnosis it serves, comparing the server's
   string to sign with strata's, is rare enough to need a capture tool the
   operator controls. Adding a flag later breaks nothing.
10. **The status text stands in for a missing code**, so that a bodyless
    error still says more than a number.
11. **The format is pinned exactly**, so that the tests are exact and the
    coder has one target. It is a log and error text, not a wire format;
    a later ADR may change it.
12. **Not BREAKING.** No deployment needs to act: the change is to error
    text, which nothing parses. A script that greps strata's log for a
    body it used to print will find less.
13. **The body is still read to 64 KiB**, as now, so that the
    classification sees what it sees today, and the placeholder's count
    is of what was read.
14. **The trace pass's outcome was predicted, then made** (§6), as ADR
    0032's was. It was made after coder's commit, `3141264`, since it names
    that commit, and found what it predicted. It was read, not run: that
    the diff touches `s3.go` alone and that the merge bar passed are the
    session's report.
15. **The example bodies are composed**, not captured. E1 follows AWS's
    documented elements and the elements community reports show, with
    values from AWS's documentation examples; E2 follows MinIO's source.
    Neither was produced by a server for this ADR.
16. **Status is Accepted on creation.** No owner decision bears on the
    shape; it is interface detail the architect settles, listed here so it
    can be pushed back on point by point.
17. **Read, not run.** Today's behaviour is read from the code at
    `1700ccc`, and #21's account was not reproduced against a server.

## Alternatives considered

- **Keep the raw body, masking known elements.** A denylist (Assumption 1).
- **Drop `Message` too.** Safe and useless for the failures #21 is about
  (Assumption 3).
- **Mask a credential in place** (`AKIA...[redacted]...`). It leaves the
  rest of a string to sign, which discloses the request's shape, and needs
  rules about where a secret ends (Assumption 3).
- **Match access key IDs by pattern** (`AKIA` or `ASIA` and sixteen
  characters). S3-compatible servers use keys of any shape, such as MinIO's
  `minioadmin`; exact matching of the mount's own credentials covers every
  server.
- **An opt-in flag for the raw body** (Assumption 9; §5).
- **Make `errorFor` a method on `S3`** so that it reads `s.creds` itself.
  It renames a traced symbol, which changes seven rows of `trace.tsv`, the
  module's comments and `docs/vocabulary.md` for no gain over a parameter,
  and a parameter lets a test pass any strings.
- **Pass `Credentials` rather than `[]string`.** Equivalent, but it hands
  the secret to a formatting function under a name that hides why, and
  ties the test to the struct.

## Consequences

- No error from the S3 client carries a body it did not parse into a named
  field, so the string to sign, the canonical request, the signature and
  the access key ID a server echoes stay out of the log, out of `-check`'s
  report and out of any transcript of either.
- An error names its operation, key, status, code and message, and the
  request IDs a support case needs; `Head`'s errors gain the status text and
  the request IDs.
- An operator who needs the server's string to sign cannot get it from
  strata, and must capture the exchange themselves.
- A server's message that holds a credential or looks like signing material
  is lost whole, not in part.

## What this does not decide

- **The retried path.** `(*S3).do` reports a 5xx or 429 that outlasts its
  retries as `store: <method> <path>: HTTP <status>`, with no body and no
  code (`s3.go:143-146`). It echoes nothing; giving it a code is a change of
  its own.
- **Redirects.** `NewS3`'s `http.Client` follows redirects with Go's default
  policy, which forwards every header but `Authorization`,
  `WWW-Authenticate` and `Cookie` to another host, so
  `X-Amz-Security-Token` is forwarded, and which turns a redirected `PUT`
  into a `GET` (*Sources*). That is a credential exposure and a correctness
  question of its own, proposed as an issue by this ADR's brief, not
  decided here.
- **An endpoint with user information.** `NewS3` prints an `-endpoint` it
  cannot parse with `%q`, user information included (`s3.go:54-57`). strata
  takes credentials only from the environment, and the operator gave the
  string; not decided here.
- **An opt-in to the raw body** (§5).
- **Errors of `store.Local`**, which name paths on the local disk and hold
  no credential.

## Sources

Fetched on 2026-12-07 through a tool that summarises what it fetches, asked
for verbatim text. Each was fetched once.

- AWS, *Error responses*, Amazon S3 API Reference:
  <https://docs.aws.amazon.com/AmazonS3/latest/developerguide/ErrorResponses.html>.
  The sample error document with `Code`, `Message`, `Resource` and
  `RequestId` under `Error`; the table of those elements; and "Many error
  responses contain additional structured data meant to be read and
  understood by a developer diagnosing programming errors. ... In
  production, a well-behaved program might include this information in its
  error log." This ADR departs from that last sentence on purpose. (Context;
  §3; Assumption 2)
- AWS, *Error*, Amazon S3 API Reference:
  <https://docs.aws.amazon.com/AmazonS3/latest/API/API_Error.html>. `Message`
  "contains a generic description of the error condition in English. It is
  intended for a human audience."; the codes `SignatureDoesNotMatch` (403),
  `AuthorizationHeaderMalformed` (400), `RequestTimeTooSkewed` (403),
  `ExpiredToken` (400), `InvalidAccessKeyId` (403), `PermanentRedirect`
  (301), and `InvalidRequest` with the description "Please use
  `AWS4-HMAC-SHA256`." (§4; Assumption 4)
- AWS, *Signing and authenticating REST requests (AWS signature version
  2)*: <https://docs.aws.amazon.com/AmazonS3/latest/developerguide/RESTAuthentication.html>.
  "When REST request authentication fails, the system responds to the
  request with an XML error document. ... In particular, the `StringToSign`
  element of the `SignatureDoesNotMatch` error document tells you exactly
  what request canonicalization the system is using."; the example
  credentials `AKIAIOSFODNN7EXAMPLE` and
  `wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY`. The page describes SigV2; that
  SigV4's error document carries the same element is from the reports
  below. (Context; §4)
- Third-party reports of the `SignatureDoesNotMatch` document, found by a
  web search on 2026-12-07 and read only as the search engine summarised
  them, so **secondhand**: <https://encore.dev/articles/s3-signature-does-not-match>
  and community posts the search cited, giving the elements `Code`,
  `Message`, `AWSAccessKeyId`, `StringToSign`, `SignatureProvided`,
  `StringToSignBytes`, `CanonicalRequest` and `CanonicalRequestBytes`.
  (Context; E1)
- MinIO, `cmd/api-errors.go`, at
  <https://raw.githubusercontent.com/minio/minio/master/cmd/api-errors.go>:
  `APIErrorResponse` with an `XMLName` of type `xml.Name` tagged
  `xml:"Error"`, `Code`,
  `Message`, `Key`, `BucketName`, `Resource`, `Region`, `RequestID`
  (`xml:"RequestId"`), `HostID` (`xml:"HostId"`), `ActualObjectSize` and
  `RangeRequested`; `getAPIErrorResponse` sets `Region` to the site's
  region for every error; and `ErrSignatureDoesNotMatch`'s description,
  "The request signature we calculated does not match the signature you
  provided. Check your key and signing method.", with status 403. Read at
  the branch `master`, not a release. (E2; Assumption 2)
- Go, package `net/http`: <https://pkg.go.dev/net/http>. "When following
  redirects, the Client will forward all headers set on the initial Request
  except: when forwarding sensitive headers like "Authorization",
  "WWW-Authenticate", and "Cookie" to untrusted targets."; "If permitted, a
  301, 302, or 303 redirect causes subsequent requests to use HTTP method
  GET"; and `ErrUseLastResponse`. Read in its first 100,000 of 234,814
  characters, which hold these. (*What this does not decide*)
- That every SigV4 string to sign and `Authorization` header begins with
  `AWS4-HMAC-SHA256`, and that a string to sign and a canonical request are
  lines joined by line feeds, is read from strata's own signer,
  `internal/store/sigv4.go:51-75` at `1700ccc`, which passes AWS's
  `get-vanilla` test vector (`README.md`, *Verified against*). (§3, steps 3
  and 4)
