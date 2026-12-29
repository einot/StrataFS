# 0037. An S3 error is reported by its named fields, never by its body

**Status:** Accepted
**Date:** 2026-12-07
**Revised:** 2026-12-07 — §6's trace pass made, after coder's commit
`3141264`: the eighteen rows of `docs/tla/trace.tsv` that name
`internal/store/s3.go` stand unchanged, and the statements of the commit
CommitProtocol is checked against, in the module's header comment,
`docs/tla/README.md` and `docs/vocabulary.md` V3, now name `3141264` for
those rows (Assumption 14, rewritten). No decision moved.
**Revised:** 2026-12-07 — findings 3, 4 and 5 of the security audit of
`3141264`, which the owner accepted, and two tests the review asked for.
§3's step 4 withholds a value holding any rune that is not printable, not
only a control character (finding 4). The new rule *Keeping the whole*
withholds every value at once when the values shown spell a credential or
`AWS4-HMAC-SHA256` between them (finding 5). The new paragraph *A listing
that does not parse* gives `List`'s parse error a fixed text (finding 3).
§3's claim that no partial match is left to a neighbouring field, and §9's
claim that nothing else in the store builds an error from a body, were
wrong at `3141264` and are corrected. E15 to E19 are added, with §6, §7,
§9, Assumptions 5 and 18 to 27, the alternatives, the consequences and
*What this does not decide* updated to match. §1, §2 and §5 did not move,
and neither did any decision that picks a sentinel. Line numbers this
revision cites in `internal/store/s3.go` are from `3141264`.
**Revised:** 2026-12-08 — E18 gains row 9, which the review of `2e2f2da`
asked for. It pins the half of *Keeping the whole* that no row pinned: the
part of a cut value that is not shown stays out of *J*. E18's preamble and
closing sentence, and Assumption 21, now name it. No decision moved.
**Revised:** 2026-12-09 — cross-reference only: ADR 0039 §10 decides *A
listing with another root* (*What this does not decide*; Assumption 24).
`S3.List`'s listing struct requires the root element `ListBucketResult`,
in any namespace. A 200 with any other root is now an unmarshal error, and
§3's fixed text reports it, as for any body that does not parse. The
sentence of §3, *A listing that does not parse*, that says a document with
any root still unmarshals no longer holds. `S3.List` also now follows
continuation tokens, and the two errors that adds have fixed texts that
quote nothing from the body. No decision of this ADR moved.
**Revised:** 2026-12-09 — cross-reference only, after `supervisor` found
(severity low) that a transport error on `S3.List`'s continuation request
quoted the token. ADR 0039 §10, *A request that gets no response*, has
`List` replace a `*url.Error` from `(*S3).do` with
`store: GET ?list-type=2: ` and the wrapped cause, so its text quotes no
request URL. §9's list of the sites review checks gains that site. *What
this does not decide*, under *`net/http`'s errors*, now says that every
other method's transport error still quotes its request URL. No decision
of this ADR moved.
**Revised:** 2026-12-14 — cross-reference only: ADR 0050 replaces one part
of §3, that `List` returns a failure to read the body as `io.ReadAll` gives
it. `(*S3).do` now reads the body, tries again, and gives the error a fixed
label and the cause. §3 and §9 each gain a sentence. Assumption 26 gains a
correction: the cause can quote a malformed line after a chunked body. No
other decision of this ADR moved.
**Revised:** 2026-12-16 — cross-reference only: ADR 0053 decides two questions
that *What this does not decide* left open. The S3 client follows no redirect,
and a `3xx` reaches `errorFor` as any other status does. Every method's
transport error is now `store: <METHOD> <path>: ` and the cause, with no
`*url.Error`, and a cause that spells a credential or the SigV4 marker is
replaced by `[redacted]`. The bullets *Redirects* and *`net/http`'s errors*
each gain a sentence saying so. No decision of this ADR moved.
**Revised:** 2026-12-29 — cross-reference only: with part K9d of ADR 0069 §25,
an error with a text of §3 for status 403 also matches `store.ErrForbidden`
(ADR 0069 §20). It matches by an `Is` method, and still wraps nothing. The
order of the cases in §2, the sentinels there and every text stay as they are.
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
   `unicode.IsPrint` does not hold, show `[redacted]`. `unicode.IsPrint`
   holds for letters, marks, numbers, punctuation, symbols and U+0020 alone
   (*Sources*). So this withholds a value with any control character, a line
   feed, carriage return or tab among them; any format character, such as
   the bidirectional controls U+202A to U+202E and U+2066 to U+2069, and the
   zero-width U+200B; the separators U+2028 and U+2029; every space but
   U+0020, such as U+00A0; and every private-use or unassigned code point.
   A string to sign and a canonical request are lines joined by line feeds
   (*Sources*). A format character can reorder how a terminal shows the
   line it is printed in (Assumption 18).
5. If the value is longer than `<limit>` bytes, show its longest prefix that
   is at most `<limit>` bytes and ends on a rune boundary, followed by `...`
   (three ASCII full stops).
6. Otherwise show the value as trimmed.

Steps 2 to 4 replace the whole value, never part of it, and run before
step 5, so a credential that straddles the limit is still withheld. They
judge one value at a time. So, on their own, they do not stop a credential
that a server splits across two values from being shown in two pieces that
spell it out between them. *Keeping the whole*, below, handles that case
for values that are shown next to each other, and Assumption 19 states
what it leaves. Step 1 trims first, so a format or separator character at
either end of a value is trimmed and not judged; `strings.TrimSpace` trims
U+0085, U+00A0, U+1680, U+2000 to U+200A, U+2028, U+2029, U+202F, U+205F
and U+3000 besides ASCII white space (*Sources*). Nothing that §1 to §3 do
not name is read from the document or the headers: every other element,
`AWSAccessKeyId`, `StringToSign`, `SignatureProvided`, `StringToSignBytes`,
`CanonicalRequest` and `CanonicalRequestBytes` among them, and every other
header, is never shown.

**Keeping the whole.** Once every part above is built, let *J* be the
values the keeping rule produced, joined in the order they appear in the
text with nothing between them:

- the document's `Code`, when it is `<name>`; the `Message`, when it is
  `<detail>`; and the value of each item of `<extras>` that is present;
- each as shown: a value shown whole adds itself as trimmed; a value cut at
  step 5 adds the prefix shown, without the `...`; a value shown as
  `[redacted]` adds nothing;
- nothing else: not the status text, the labels (`region` and the rest),
  the separators, the placeholder `error body not shown (...)`,
  `<method>`, `<key>` or `<status>`.

If *J* contains, as a substring compared byte for byte, any non-empty string
of `withhold`, or the substring `AWS4-HMAC-SHA256`, then the error's text is
not the one built above. It is exactly:

```text
store: <method> <key>: HTTP <status>[ <statustext>]: [redacted]
```

Here `<statustext>` is `http.StatusText(status)`, and when that is empty it
is absent along with the space before it. The `Code`, the `Message`, the
extras and both request IDs are all dropped, since any of them may be a
piece. This text is still of §3's form: `<name>` is the status text, and
`<detail>` is `[redacted]`.

**A listing that does not parse.** `S3.List`, after a 200 answer, reads the
whole body and unmarshals it into its listing struct (`s3.go:483-490`).
When that unmarshal returns a non-nil error, `List` returns a nil slice and
an error whose `Error()` text is exactly:

```text
store: parse listing: body not shown (<n> bytes, not a ListObjectsV2 result)
```

`<n>` is the number of bytes read, in decimal. The error wraps nothing.
Wrapping is ruled out because `encoding/xml`'s error quotes element names,
entity names and field values from the body: an `XML syntax error`
quotes the names, and a `strconv` error for `Size` or `IsTruncated` quotes
the value. The conditions on which `List` returns an error or a listing
are those at `3141264`: an error exactly when the read or the unmarshal
fails. A well-formed document with any root still unmarshals as before
(*What this does not decide*). A failure to read the body is returned as
`io.ReadAll` gives it, as now. That error comes from `net/http`'s reading
of the connection, not from the bytes of the body (Assumption 26). Since
ADR 0050, `(*S3).do` reads the body and labels that error (its §2).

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

**E15. A root in S3's namespace.** AWS's error document may carry the S3
namespace on its root element, and §3's rule that the root's local name is
`Error` "in any namespace" means it is still a document. Status 403, `GET
root`, `withhold` nil, no header; body
`<Error xmlns="http://s3.amazonaws.com/doc/2006-03-01/"><Code>AccessDenied</Code><Message>m</Message></Error>`:

```text
store: GET root: HTTP 403 AccessDenied: m
```

**E16. Characters that are not printable (step 4).** Status 403, `GET root`
unless the row says `HEAD k`, `withhold` nil, no header unless the row
gives one. Every character in question sits inside its value, because step
1 trims white space, U+2028 and U+00A0 among it, from the ends. `\uXXXX`
below stands for that one code point, encoded in UTF-8; it is not the six
characters.

| Body (or headers, for `HEAD k` with an empty body) | Text |
|---|---|
| `<Error><Code>AccessDenied</Code><Message>Access‮Denied</Message></Error>` (RIGHT-TO-LEFT OVERRIDE) | `store: GET root: HTTP 403 AccessDenied: [redacted]` |
| as above with `⁦` (LEFT-TO-RIGHT ISOLATE) for `‮` | the same |
| as above with `​` (ZERO WIDTH SPACE) | the same |
| as above with ` ` (LINE SEPARATOR) | the same |
| as above with ` ` (NO-BREAK SPACE) | the same |
| `<Error><Code>Access‮Denied</Code><Message>m</Message></Error>` | `store: GET root: HTTP 403 [redacted]: m` |
| `<Error><Code>AccessDenied</Code><Message>m</Message><Region>eu‮west-1</Region></Error>` | `store: GET root: HTTP 403 AccessDenied: m (region [redacted])` |
| `HEAD k`, header `X-Amz-Request-Id: R‮Q` | `store: HEAD k: HTTP 403 Forbidden (request id [redacted])` |
| `<Error><Code>AccessDenied</Code><Message>Accès refusé</Message></Error>` (U+00E8 and U+00E9, letters) | `store: GET root: HTTP 403 AccessDenied: Accès refusé` |

The last row pins that step 4 is not a rule about ASCII: a letter outside
ASCII is printable and is shown.

**E17. A header that is not UTF-8.** Status 403, `HEAD k`, empty body,
`withhold` nil. `R\xFFQ` is the three bytes `R`, 0xFF, `Q`:

| Headers | Text |
|---|---|
| `X-Amz-Request-Id: R\xFFQ` | `store: HEAD k: HTTP 403 Forbidden (request id [redacted])` |
| `X-Amz-Request-Id: R\xFFQ`, `X-Amz-Id-2: H17HOST` | `store: HEAD k: HTTP 403 Forbidden (request id [redacted], host id H17HOST)` |

**E18. A credential split across values (*Keeping the whole*).** `GET root`
and status 403 unless the row says otherwise, no header unless the row
gives one, and `withhold` = `AKIAIOSFODNN7EXAMPLE` except in row 6, where
it is nil. No value of any row holds the whole credential, or row 6's
`AWS4-HMAC-SHA256`, by itself, so steps 2 and 3 withhold no value. In rows
1 to 8 the rule finds the credential or marker in *J*. Row 3's endpoint
alone is withheld, at step 4. Row 9 is the other half of the cut rule: the
credential is in the body, spread over a cut value's hidden tail and the
next value, but not in *J*, so the full text is shown.

| # | Body (and headers) | *J* holds | Text |
|---|---|---|---|
| 1 | `<Error><Code>X</Code><Region>AKIAIOSF</Region><Endpoint>ODNN7EXAMPLE</Endpoint></Error>` | `XAKIAIOSFODNN7EXAMPLE` | `store: GET root: HTTP 403 Forbidden: [redacted]` |
| 2 | `<Error><Code>AKIAIOSF</Code><Message>ODNN7EXAMPLE</Message><RequestId>R18</RequestId></Error>` | `AKIAIOSFODNN7EXAMPLER18` | the same |
| 3 | `<Error><Code>AccessDenied</Code><Region>AKIAIOSF</Region><Endpoint>e‮e</Endpoint><ServerTime>ODNN7EXAMPLE</ServerTime></Error>`; the endpoint is withheld at step 4 and adds nothing | `AccessDeniedAKIAIOSFODNN7EXAMPLE` | the same |
| 4 | `<Error><Code>AccessDenied</Code><Resource>AKIAIOSF</Resource></Error>`, header `X-Amz-Request-Id: ODNN7EXAMPLE` | `AccessDeniedAKIAIOSFODNN7EXAMPLE` | the same |
| 5 | status 400; `<Error><Code>InvalidArgument</Code><Message>` then 250 `a` then `AKIAIOXYZ</Message><Region>SFODNN7EXAMPLE</Region></Error>`. The `Message` is 259 bytes, cut to 250 `a` and `AKIAIO` | 250 `a` then `AKIAIOSFODNN7EXAMPLE`, after `InvalidArgument` | `store: GET root: HTTP 400 Bad Request: [redacted]` |
| 6 | `withhold` nil; `<Error><Code>SignatureDoesNotMatch</Code><Message>AWS4-HMAC</Message><Resource>-SHA256</Resource></Error>` | `SignatureDoesNotMatchAWS4-HMAC-SHA256` | `store: GET root: HTTP 403 Forbidden: [redacted]` |
| 7 | `HEAD k`, empty body, headers `X-Amz-Request-Id: AKIAIOSF` and `X-Amz-Id-2: ODNN7EXAMPLE` | `AKIAIOSFODNN7EXAMPLE` | `store: HEAD k: HTTP 403 Forbidden: [redacted]` |
| 8 | status 499; row 1's body | as row 1 | `store: GET root: HTTP 499: [redacted]` |
| 9 | status 400; `<Error><Code>InvalidArgument</Code><Message>` then 256 `a` then `AKIAIOSF</Message><Region>ODNN7EXAMPLE</Region></Error>`. The `Message` is 264 bytes, cut to the 256 `a`; the cut-away `AKIAIOSF` adds nothing | `InvalidArgument` then 256 `a` then `ODNN7EXAMPLE`, which holds no credential | `store: GET root: HTTP 400 InvalidArgument: ` then 256 `a` then `... (region ODNN7EXAMPLE)` |

The text of no row from 1 to 8 holds `AKIAIOSF` or `ODNN7EXAMPLE`, and
row 6's holds neither `AWS4-HMAC` nor `SHA256`. Row 9's text holds
`ODNN7EXAMPLE` and not `AKIAIOSF`, and its error is not the fallback. Had the
whole trimmed `Message` gone into *J* rather than its shown prefix, *J*
would spell `AKIAIOSFODNN7EXAMPLE` and the text would be
`store: GET root: HTTP 400 Bad Request: [redacted]`; row 9 is the row that
tells the two apart. It shows 12 of the credential's 20 characters, which
is Assumption 19's third case, a fragment shown without the rest, and is
shown on purpose (Assumption 21).

**E19. A listing that does not parse.** These are not calls of `errorFor`.
Each row is `s.List(ctx, "", "", 0)` on an `*S3` built as §9's wiring test
builds it, against a server that answers every request with status 200 and
the body given. `List` returns a nil slice and an error with the text
shown, where `<n>` is the body's length in bytes:

| Body | `<n>` | Text |
|---|---|---|
| `<AKIAIOSFODNN7EXAMPLE></x>` | 26 | `store: parse listing: body not shown (26 bytes, not a ListObjectsV2 result)` |
| `<a>&AKIAIOSFODNN7EXAMPLE;</a>` | 29 | `store: parse listing: body not shown (29 bytes, not a ListObjectsV2 result)` |
| `<ListBucketResult><Contents><Key>k</Key><Size>AKIAIOSFODNN7EXAMPLE</Size></Contents></ListBucketResult>` | 103 | `store: parse listing: body not shown (103 bytes, not a ListObjectsV2 result)` |
| empty | 0 | `store: parse listing: body not shown (0 bytes, not a ListObjectsV2 result)` |

The first two are the audit's bodies. At `3141264` each was reported with
`encoding/xml`'s text, which named `AKIAIOSFODNN7EXAMPLE`. The third fails
in `strconv`, not in the XML syntax. For contrast, the body
`<ListBucketResult><IsTruncated>false</IsTruncated><Contents><Key>k1</Key><Size>3</Size><ETag>"e1"</ETag></Contents></ListBucketResult>`
gives a nil error and the one `ObjectInfo` with `Key` `k1`, `Size` 3 and
`ETag` `e1`, as it did at `3141264`.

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

**The revision's trace.** The revision changes how the text is built
(`describeError` and `keepErrValue` at `3141264`, or whatever helpers the
coder writes in their place) and `S3.List`'s parse error. None of these has a
row in `trace.tsv`. `S3.List` has none: `PruneList`'s two rows name
`FS.pruneSnapshots` and `prunable` in `internal/blobfs/commit.go`. When
`List` returns an error is unchanged (§3, *A listing that does not
parse*), so `PruneList`'s rows read the same. The revision is bound to leave
`errorFor`, `S3.GetWithETag`, `S3.Put`, `S3.PutIfMatch` and `(*S3).do`
byte for byte as at `3141264`, `TLA+:` and `Spec:` lines included.
`errorFor` already passes `withhold` to the code that builds the text, so
the revision needs nothing from it. Under that constraint, the eighteen
rows name functions the revision's commit did not change. By the
convention the `Checked against` statements follow, they then stay at
`3141264`, and the module, `docs/tla/README.md` and `docs/vocabulary.md`
V3 do not change. If the revision's commit changes any of those five
functions after all, this paragraph's premise has failed. In that case the
architect is re-dispatched for a pass like the one above, against that
commit, before the PR merges.

### 7. The state and policy rules

- **The state rule.** `errorFor` holds no state: it reads one response and
  returns a value. Nothing here is a machine, and nothing is exempted. The
  revision keeps this true. *Keeping the whole* is a second check over
  values the same call has just built, and the listing's parse error is a
  fixed text. Neither keeps anything between calls or moves anything
  between named states.
- **The policy rule.** ADR 0018 §2: "A step the server takes on a store's
  answer ... comes from no caller". `errorFor` decides how to describe a
  store's answer, not whether any caller may do anything. It does not
  reach, and nothing is exempted. No row is added to `exemptions.md`. The
  same holds for every rule the revision adds, `List`'s text included.
  Each decides what a description shows, never whether a caller may act.

### 8. `internal/vfs` and the docs

No change to `internal/vfs`. `README.md`, under *Passing credentials
without writing them down*, says that what a server echoes of the
credentials is not logged either, and links this ADR. The revision leaves
that paragraph standing: it is a summary, every sentence of it stays true,
and it does not list the characters step 4 withholds. `docs/DESIGN.md`'s
row for this ADR named "a control character" and said nothing of the
listing. The revision rewrites that row to match.

### 9. The test surface

`errorFor`, with §1's signature, and `S3`'s methods are this ADR's
interface. A test in package `store` may rely on:

- **The text.** For each of E1 to E18, `err.Error()` equal to the text
  given, with `resp` built as
  `&http.Response{StatusCode: s, Header: h, Body: io.NopCloser(strings.NewReader(b))}`;
  that the error wraps nothing; and for E1, E3, E4, E5, E6, E10's second row,
  E13's last and every row of E18, that the text contains none of the
  strings withheld or listed.
- **The listing.** For each row of E19, over an `httptest.Server` that
  answers every request with status 200 and the row's body, and an `*S3`
  built as for the wiring below: `List` returns a slice of length 0, and an
  error whose text is the row's, which wraps nothing and holds no
  `AKIAIOSFODNN7EXAMPLE`. For E19's contrast body, `List` returns a nil error
  and the one `ObjectInfo` given. A 200 is not retried, so no test waits.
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
for the calls it reaches); §6's trace, and that the revision left the five
functions §6 names unchanged; and that no other code in `internal/store`
builds an error's text from a response body. That last claim was false at
`3141264`: `List` wrapped `encoding/xml`'s error for a 200 listing,
`fmt.Errorf("store: parse listing: %w", err)` (`s3.go:489`), and that error
quotes the body's names and values (audit finding 3). After the revision,
review checks these sites that build an error in `internal/store/s3.go`
and what each takes from the server:

- `NewS3`: the operator's `-endpoint`, and nothing from a server.
- `(*S3).do`: the method, the path and the status, and nothing from a
  server; and `net/http`'s own errors, returned as they come (*What this
  does not decide*). Since ADR 0050 also the method, the path and the cause
  when the body of a `GET` cannot be read (its §2).
- `errorFor`: §3.
- `List`'s parse error: §3, *A listing that does not parse*.
- `List`'s error for a request that gets no response: the fixed label and
  the cause `net/http` gives, without the `*url.Error` around it (ADR 0039
  §10, *A request that gets no response*). Added by the revision of
  2026-12-09.

`store.Local` reads no response.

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
5. **Characters that are not printable, and invalid UTF-8, withhold a
   value.** A string to sign and a canonical request are multi-line; no
   message I know of is. It also keeps a server's text from starting a new
   line in `-check`'s report or in a log. Rewritten by the revision, which
   widened "control" to "not printable" (Assumption 18).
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

The revision's assumptions follow. The audit's three findings, the review's
two tests, and the owner's acceptance that both are fixed in #21 are given.
Which fix each finding gets, and everything below, is my judgement.

18. **`unicode.IsPrint`, an allowlist, for finding 4.** The audit offered
    two rules: withhold on any rune that is not printable, or withhold on
    categories Cf, Zl and Zp. I took the first, for Assumption 1's reason:
    a denylist of categories has to be right about every category a
    terminal treats specially, and fails open on the one it missed. The
    allowlist costs three things. A message holding a space other than
    U+0020, such as U+00A0 or U+3000, is withheld whole. So is a message
    holding a code point assigned after the Unicode version of the Go
    toolchain that builds strata, because `unicode.IsPrint` counts an
    unassigned code point as not printable. And so is any private-use
    character. Each of those errs toward saying less. The audit's `&& r !=
    ' '` is not needed, since `unicode.IsPrint(' ')` holds. The tests use
    only code points assigned long ago, so a toolchain update cannot change
    their outcome. The audit noted that slog's text handler escapes these
    characters, so the risk is the raw printing in `cmd/strata`:
    `check.go:61` prints a check's detail with `%s`, and `main.go:34`
    prints `err.Error()` as it is. Withholding in the store
    covers every printer at once, which is why the rule sits here and not
    in each printer.
19. ***Keeping the whole* is a partial defence, and says so.** The audit
    offered two fixes for finding 5. One checks the assembled text again,
    with the separators removed. The other falls back when a kept value
    ends in a prefix of a credential. I took the first, as *J*. The second
    needs a minimum prefix length, since one character would trip on almost
    every value, and it misses a split whose first piece is a value's
    middle. *J* catches a credential, or `AWS4-HMAC-SHA256`, split across
    values that are shown one after another in the text's order. That
    includes a split across a cut and a split across a withheld value. It
    does **not** catch:
    - pieces placed out of order, as with `Endpoint` holding the first half
      and `Region` the second;
    - pieces with a shown value between them;
    - a fragment shown without the rest, such as 18 of a key's 20
      characters;
    - a credential spread over successive errors, one piece per request.

    Each of those needs a server that sends pieces on purpose. Such a
    server already holds every credential it could echo: it received the
    access key ID and the session token, and it never receives the secret
    key. Showing any text a server chose leaves it some channel, so no rule
    can close all four. This ADR's guarantee is therefore against a server
    that *echoes* what it was sent, not against one that *encodes* it, and
    §3 no longer claims more. *J* is kept because it closes the cheap case
    the audit demonstrated, for one substring search over at most about
    1.2 KiB.
20. **The fallback drops every value, the request IDs included.** It keeps
    the status and its text. Any value may be a piece, and choosing which
    to keep would be a rule about where the pieces are. `[redacted]` as the
    detail reuses the one marker the text already has. That the operator
    loses the request IDs in this case is accepted: it needs a server
    behaving as Assumption 19 describes.
21. ***J* is what a reader sees, minus decoration.** A withheld value adds
    nothing, so a piece cannot be hidden behind a `[redacted]` neighbour
    (E18 row 3). A cut value adds its shown prefix, not its full value, so
    a piece at the cut is caught (E18 row 5) and a hidden tail cannot trip
    the check (E18 row 9). A credential spelt by a hidden tail and the next
    value leaves only a fragment in the text, which is Assumption 19's third
    case; withholding on it would judge text no reader sees. The status
    text, the labels and `<key>` are the client's own words or the
    operator's, never the server's, so they add nothing.
22. ***J* also looks for `AWS4-HMAC-SHA256`**, for symmetry with step 3. A
    string to sign split across values is contrived, but the check costs
    nothing more.
23. **A fixed text for `List`, not `keepErrValue` over the parse error
    (finding 3).** The audit offered both. `encoding/xml`'s error is not a
    named field. Its wording belongs to the Go toolchain and quotes the
    body's names and values (E19), and filtering it would be a denylist
    over that wording. The prefix `store: parse listing:` is kept so that a
    `grep` written for the old text still finds the new one. The error
    wraps nothing. At `d4bb953`, nothing in the repository refers to
    `xml.SyntaxError` or to the text `parse listing` outside `s3.go:489`
    (searched, not run), so no caller loses an `errors.As` target.
24. **`List` still accepts any well-formed root.** Finding 3 is about the
    text of a failed parse. A 200 whose body is a well-formed document with
    another root unmarshals into an empty listing and no error, as at
    `3141264`. Whether `List` should refuse it changes what `List`
    returns, so it is not decided here (*What this does not decide*).
25. **The revision is not BREAKING either**, for Assumption 12's reason. A
    `grep` for `XML syntax error` in strata's log will find nothing.
26. **What `net/http` and `io.ReadAll` return is read, partly from
    recall.** That `textproto` and `net/http` quote a malformed response
    line with `%q` is read from the Go source (*Sources*). That a failed
    read of a 200 listing body (`io.ReadAll`'s error, from `net/http`'s
    body reader) quotes no byte of the body is from recall and was not
    checked against the source. ADR 0050 checked it: a chunked body can end
    with header lines, and the error quotes one that is malformed, with
    `%q`. That is the case *What this does not decide* leaves open.
27. **Status stays Accepted.** The revision answers findings the owner
    accepted for #21. The choice of each fix is interface detail the
    architect settles, listed here point by point so it can be pushed
    back on.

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
- **Withhold on categories Cf, Zl and Zp only** (finding 4). This is a
  denylist (Assumption 18).
- **Fall back when a kept value ends in a prefix of a credential**
  (finding 5). It needs a minimum prefix length and misses splits whose
  first piece is mid-value (Assumption 19).
- **Withhold any value sharing a long enough substring with a credential**
  (finding 5). A server can split a credential into pieces shorter than any
  length that would not also withhold innocent text. Across eight values
  and successive errors, that is no protection against a server that
  encodes (Assumption 19).
- **Pass `List`'s parse error through `keepErrValue`** (finding 3). This
  filters Go's own wording, which is a denylist (Assumption 23).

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
  is lost whole, not in part. So is a message holding any character that is
  not printable, a space other than U+0020 among them (Assumption 18).
- When the values shown would spell a credential between them, the error
  says only its status, its status text and `[redacted]`.
- A listing that does not parse is reported by its length alone, and the
  operator loses `encoding/xml`'s line number and the element it stopped
  at.
- A server that wants to write a credential it was sent into strata's log
  can still do it, in pieces (Assumption 19). The guarantee is against a
  server that echoes, not one that encodes.

## What this does not decide

- **The retried path.** `(*S3).do` reports a 5xx or 429 that outlasts its
  retries as `store: <method> <path>: HTTP <status>`, with no body and no
  code (`s3.go:143-146`). It echoes nothing; giving it a code is a change of
  its own, proposed as an issue by the revision's report.
- **Redirects.** `NewS3`'s `http.Client` follows redirects with Go's default
  policy, which forwards every header but `Authorization`,
  `WWW-Authenticate` and `Cookie` to another host, so
  `X-Amz-Security-Token` is forwarded, and which turns a redirected `PUT`
  into a `GET` (*Sources*). That is a credential exposure and a correctness
  question of its own (audit findings 1 and 2), proposed as an issue by the
  revision's report, not decided here. ADR 0053 decides it: the client follows
  no redirect, and `errorFor` reports a `3xx`.
- **`net/http`'s errors about a malformed response.** `(*S3).do` returns
  `client.Do`'s error as it is. When a response's status line or header
  block is malformed, that error quotes the offending line with `%q`, for
  example `malformed HTTP response "..."` or `malformed MIME header line:
  "..."` (*Sources*). `%q` escapes every character that is not printable,
  so the error cannot break a line or reorder one. It can still carry a
  credential that a server writes into its status line, which is
  Assumption 19's encoding server. Not decided here. Added by the revision
  of 2026-12-09: `client.Do`'s error for a request that got no response is
  a `*url.Error`, whose text quotes the request URL with its query, and,
  after a redirect, the URL redirected to. `List` drops it (ADR 0039 §10).
  `Get`, `GetWithETag`, `GetRange`, `Head`, `Put`, `PutIfMatch` and
  `Delete` still return it as it is. Their URLs hold no query, only the
  endpoint and the bucket, which the operator gave, and the key, which
  their other errors show too. ADR 0053 §4 replaces this for every method:
  the error is `store: <METHOD> <path>: ` and the cause, the cause is
  `[redacted]` if it spells a credential, and no `Location` is parsed.
- **A listing with another root.** `List` unmarshals a 200's body into a
  struct with no `XMLName`, so a well-formed document of any root, such as
  an XHTML page from a proxy, reads as an empty listing with no error
  (Assumption 24). That is a correctness question about what `List`
  returns, not about what an error shows.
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

Fetched for the revision on 2026-12-07, through the same summarising tool,
asked for verbatim text:

- Go, package `unicode`: <https://pkg.go.dev/unicode>. `IsPrint`: "Such
  characters include letters, marks, numbers, punctuation, symbols, and the
  ASCII space character, from categories L, M, N, P, S and the ASCII space
  character. This categorization is the same as IsGraphic except that the
  only spacing character is ASCII space, U+0020." `IsSpace`: "a space
  character as defined by Unicode's White Space property; in the Latin-1
  space this is '\t', '\n', '\v', '\f', '\r', ' ', U+0085 (NEL), U+00A0
  (NBSP)." That `strings.TrimSpace` trims by `unicode.IsSpace`, and which
  code points beyond Latin-1 carry the White Space property, are from
  recall. (§3, step 4 and the paragraph after the steps; Assumption 18)
- Go, `net/textproto/reader.go` at tip: <https://go.dev/src/net/textproto/reader.go>.
  `ProtocolError(fmt.Sprintf("malformed MIME header line: %q", kv))` and
  `ProtocolError(fmt.Sprintf("malformed MIME header initial line: %q", line))`,
  among others. Read at tip, not at the toolchain the repo builds with.
  (*What this does not decide*; Assumption 26)
- Go, `net/http/response.go` at tip: <https://go.dev/src/net/http/response.go>.
  `ReadResponse` returns `badStringError("malformed HTTP response", line)`.
  The page does not define `badStringError`. That it formats its value with
  `%q` is from recall. (*What this does not decide*; Assumption 26)

That `encoding/xml` matches a field tagged without a namespace against an
element in any namespace (E15), returns `strconv`'s error for a value its
integer or boolean field cannot parse (E19), and returns `io.EOF` for an
empty input (E19) is from recall of its source, not fetched. E15 and E19
pin each of these as a test.
