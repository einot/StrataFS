# 0076. A flag for the store needs an S3 bucket, and an endpoint names only a server

**Status:** Accepted
**Date:** 2026-12-29
**Revised:** 2026-12-29 — with the review of the code. §2 says that the error for an endpoint made from the region matches
`ErrEndpointForm` too, and that a colon without a port is accepted. No rule changed. Assumption 10 is new.
**Issue:** #323, #258

## Context

**A flag for the store can have no effect.** `--endpoint`, `--region` and `--path-style` say how to reach an S3 bucket. A
`--bucket` without `s3://` names a local directory (ADR 0036 §1). strata then ignores the three flags and says nothing. Read at
`211ee6c`, in `cmd/strata/main.go`: `openStore` looks at them only for an S3 bucket.

So one forgotten `s3://` has these results:

- A writable mount makes a local directory and a filesystem in it. The operator thinks that the files are in the store.
- `--check` probes a local directory, and says that the endpoint supports everything that strata needs. No request went to it.

ADR 0067 §6 refuses a value that begins like a URL. It does not catch `my-fs` in place of `s3://my-fs`, because `my-fs` is a good
name for a directory.

**An endpoint can hold more than strata uses, or a secret.** Read at `211ee6c`, in `internal/store/s3.go`:

- `NewS3` takes whatever `url.Parse` accepts. For `ecs.example.net:9000` without a scheme, the operator gets an error of the first
  request, and not of the flag.
- A path in the endpoint is dropped without a word, because `url` sets the path of each request.
- A user name and a password in the URL are accepted. strata signs its requests, so it has no use for them.
- If `url.Parse` fails, the error holds the whole value, and a password in it.

`cmd/strata-measure` has refused such endpoints since it was written (`docs/strata-measure.md` §3.4). `strata` has not.

**What this constrains.** `cmd/strata`, and `NewS3` in `internal/store`. Every command that opens a bucket follows it: the mount,
`--check`, `info`, `snapshots`, `verify` and `create`, and each later one, such as those of ADR 0070.

## Decision

### 1. A flag for the store needs an S3 bucket

If `--bucket` names a local directory, strata refuses a command line that gives `--endpoint`, `--region` or `--path-style`.

- **A local directory** is what `parseBucketSpec` returns as one. A value that begins with `file://` is one too.
- **Given** means that the flag is on the command line, as `-e` too. Its value does not matter. So `--region us-east-1` and
  `--path-style=false` are refused, although they are the defaults.
- **The environment does not count.** `AWS_ACCESS_KEY_ID` and the other variables can be there for another program.

The text names every such flag that was given, always by its long name and in this order: `--endpoint`, `--region`, `--path-style`.
A flag that is given twice is named once. *V* is the value of `--bucket` as given, quoted by `%q`:

| What was given | Text |
|---|---|
| One flag, and *V* can be the name of a bucket | `--bucket "my-fs" is a local directory, but --endpoint is only for an S3 bucket: give --bucket s3://my-fs, or leave out --endpoint` |
| Two flags, the same | `--bucket "my-fs" is a local directory, but --endpoint and --path-style are only for an S3 bucket: give --bucket s3://my-fs, or leave them out` |
| Three flags, the same | `--bucket "my-fs" is a local directory, but --endpoint, --region and --path-style are only for an S3 bucket: give --bucket s3://my-fs, or leave them out` |
| One flag, and *V* cannot be the name of a bucket | `--bucket "/srv/strata" is a local directory, but --endpoint is only for an S3 bucket: leave out --endpoint` |
| Two or three flags, the same | `--bucket "/srv/strata" is a local directory, but --endpoint and --region are only for an S3 bucket: leave them out` |

**Which value can be the name of a bucket.** The advice repeats *V* after `s3://` without quotes, so it must be safe to print and to
type. All of these hold:

- *V* does not begin with `file://`.
- Its first character is an ASCII letter or digit.
- It holds only ASCII letters, ASCII digits, `.`, `-` and `_`.

This is wider than the rules of AWS for a new bucket (*Sources*). An old bucket and another store can have an upper-case letter or a
`_`. The length is not judged. If the advice is wrong, the store says so.

### 2. An endpoint names a server and nothing else

An `--endpoint` is `http://HOST`, `http://HOST:PORT`, `https://HOST` or `https://HOST:PORT`. One `/` may follow it.

| # | Case | Text |
|---|---|---|
| 1 | The value holds `@` anywhere | `--endpoint holds "@": strata takes no user name or password in the URL, only credentials in the environment` |
| 2 | Any case below | `--endpoint is not of the form http://HOST[:PORT] or https://HOST[:PORT]` |

Case 2 is a value for which one of these holds:

- `url.Parse` returns an error.
- The scheme that `url.Parse` gives is not `http` or `https`. It gives lower case, so `HTTPS://HOST` is accepted.
- `Opaque` is not empty.
- `Hostname()` is empty, as for `https://` and `https://:9000`.
- The path is neither empty nor exactly `/`.
- The value holds `?` or `#`, also if nothing follows it.

Rules:

- **Case 1 is judged first**, on the value as text. So a value with a password never reaches `url.Parse`.
- **No text repeats the value**, or a part of it. The error of `url.Parse` is not wrapped, because it holds the value.
- **A path of exactly `/` is accepted.** `https://HOST/` and `https://HOST` name the same server, and a copied address often ends
  in `/`. A path with anything more is refused, because strata would drop it.
- **A colon without a port is accepted**, as in `https://HOST:`. It means the default port. Go trims the empty port before it signs
  and before it sends, so the signature and the request name the same host.

**The function is in `internal/store`**, in a new file `endpoint.go`, so that `NewS3` and the command line use the same rule:

```go
// The two ways in which an endpoint is refused. Neither text holds any part of the endpoint.
var (
	ErrEndpointUser = errors.New(`holds "@": strata takes no user name or password in the URL, only credentials in the environment`)
	ErrEndpointForm = errors.New("is not of the form http://HOST[:PORT] or https://HOST[:PORT]")
)

// ParseEndpoint returns the server that endpoint names. Only Scheme and Host are set in the
// result. An error is exactly ErrEndpointUser or ErrEndpointForm, and the result is then nil.
func ParseEndpoint(endpoint string) (*url.URL, error)
```

- **The command line** puts `--endpoint ` before the error.
- **`NewS3`** calls it for each endpoint that it is given. Its error is `store: the endpoint ` and that text, and matches the same
  value with `errors.Is`.
- **`NewS3` without an endpoint** makes one from the region, and judges that too. A region such as `a/b` gives
  `store: region "a/b" gives an endpoint that is not of the form http://HOST[:PORT] or https://HOST[:PORT]`. The region is quoted by
  `%q`. The error matches `ErrEndpointForm` with `errors.Is` too. This has status 1, since `NewS3` finds it.

### 3. When the refusals come

- **Status 2**, and then the line that names the help of the command (ADR 0049 §4).
- **Nothing is created and nothing is contacted.** That holds also if the directory exists and holds a sound filesystem.
- **After** the arguments, `--help`, `--version`, the record `starting`, a missing `--bucket` and a refused `--bucket`.
- **Before** every other check. For the mount, that begins with `--read-only` with `--check`. For `create`, it is between the
  cases 2 and 3 of ADR 0067 §6. For each command, it is before the credentials are looked at.
- **§1 comes before §2.** With a local directory, §2 is not reached, since the endpoint must go anyway.

### 4. What does not change

- **`strata-measure` keeps its own check and its own texts.** They say the same, with its name. It refuses every bucket without
  `s3://` already. Only a value without a host name, such as `https://:9000`, passes its check. `NewS3` then refuses that, with
  status 1.
- **A local directory without these flags** works as before.
- **No machine and no policy.** Nothing here has a state. The checks judge if an input is fit to use, and not who may act. So
  `internal/policy` does not apply, for the reason of exemption E8.

### 5. How it is verified

| # | Test | The defect it catches |
|---|---|---|
| E1 | `ParseEndpoint` accepts `https://s3.example.net`, `http://127.0.0.1:9000`, `http://[::1]:9000`, `HTTPS://s3.example.net` and `https://s3.example.net/`. The result has only the scheme, in lower case, and the host with its port | A part of the value that is kept and changes a request |
| E2 | `ParseEndpoint` refuses, with a nil result and exactly `ErrEndpointUser`: `https://user:secret@s3.example.net`, `https://user@s3.example.net`, `https://s3.example.net/@`, `user:sec%zz@s3.example.net`, and a value with a control character and `@` | A password in an error of `url.Parse` |
| E3 | `ParseEndpoint` refuses, with a nil result and exactly `ErrEndpointForm`: an empty value, `s3.example.net`, `s3.example.net:9000`, `127.0.0.1:9000`, `//s3.example.net`, `ftp://s3.example.net`, `s3://b`, `https:s3.example.net`, `https://`, `https://:9000`, `https://s3.example.net/b`, `https://s3.example.net//`, `https://s3.example.net?`, `https://s3.example.net?x=1`, `https://s3.example.net#`, `https://s3.example.net:port`, ` https://s3.example.net` with the space, and one with a control character | An endpoint that strata uses in another way than the operator means |
| E4 | `NewS3` refuses one value of E2 and one of E3. The text is exact, `errors.Is` matches, and no part of the value is in the text. A region `a/b` without an endpoint gives the text of §2 | A second way in |
| E5 | `NewS3` with an endpoint that ends in `/` asks for the same path and the same `Host` as without it, in both styles of address | A path that begins with `//` |
| E6 | Each command, with a local directory and each of the seven sets of the three flags: status 2, the exact text, the help line, nothing on standard output. The directory is not created. If it exists and holds a filesystem, no file in it changes | A mount that goes to the wrong place |
| E7 | `--region us-east-1`, `--path-style=false`, `-e`, and a flag that is given twice | A rule that compares with the default |
| E8 | The advice: `my-fs`, `My_Bucket.1` and `0a` get it. `/srv/strata`, `./my-fs`, `../x`, `my fs`, `-x` by `--bucket=-x`, `.hidden`, `a/b`, `file://my-fs`, and a name with a character outside ASCII do not | Advice that does not work, or that changes a terminal |
| E9 | Each command, with `s3://strata-test` and one value of E2 and three of E3, without credentials in the environment: status 2 and the exact text, and not the error for the credentials. No part of the value is in the output | A secret in a log |
| E10 | The order of §3: a missing and a refused `--bucket` win over both rules. Both rules win over `--read-only` with `--check`, over `--chunk-size 1`, and in `create` over case 3. §1 wins over §2 | An error about the wrong thing |
| E11 | A local directory without the three flags, with the variables of the environment set: each command works as before | A refusal that is too wide |

For `create`, E6 to E10 use the function that no command line reaches yet, and an `open` that fails the test.

**The files.** E1 to E4 are in `internal/store/endpoint_test.go`. E5 is alone in `internal/store/s3_endpoint_slash_test.go`, and uses
only `NewS3`. E6 to E11 are in `cmd/strata/store_flags_test.go`.

**The red run.** Without the change, `endpoint_test.go` does not build, because it names `ParseEndpoint` and its errors. One undefined
name stops the tests of the whole package. So the red run first records that, and then moves `endpoint_test.go` away to run the rest.
E6 to E10 fail, because the commands run or give another error. E5 and E11 pass without the change too. They show that it is not too
wide.

### 6. The texts for the user

The architect writes these with the pull request of the code, and not before, because `main` behaves in the old way until then. They
are pinned here.

`CHANGES`, two lines under *Unreleased*:

```text
BREAKING: strata refuses --endpoint, --region and --path-style if --bucket names a local directory, also with a default value, where before it ignored them, so that a bucket name without s3:// quietly became a local directory; write s3:// before the name of the bucket, or leave the flags out.
BREAKING: strata refuses an --endpoint that is not http://HOST[:PORT] or https://HOST[:PORT], where before it dropped a path without a word, took a user name and password that it did not use, and could print them in an error; give the address of the server alone, and the credentials in the environment.
```

`README.md`, *Running it*, after the paragraph about a value that begins like a URL:

```text
A `--bucket` value without `s3://` names a local directory. `--endpoint`,
`--region` and `--path-style` are only for an S3 bucket, so strata refuses them
with a local directory. If you see that error, write `s3://` before the name of
the bucket.

`--endpoint` names the server alone, as `https://HOST` or `https://HOST:PORT`, or
the same with `http://`. strata refuses a path, a query and a user name in it.
```

## Assumptions

Each is my judgement, unless it says otherwise. The brief for this ADR asked for the refusals of §1, also with a default value and for
`file://`. It asked for the refusal of user information, a query, a fragment, a path and another scheme, and that no error quotes the
value.

1. **A refusal, and not a warning.** By the time that somebody reads a warning, a writable mount has made the directory.
2. **Each flag that was given is named** (§1), so that one correction is enough.
3. **Which value gets the advice** (§1), and that its length is not judged.
4. **`--path-style=false` counts as given** (§1). For the flags of `create`, ADR 0067 §6 says the opposite. There, such a flag asks
   for something that a value `false` does not. Here, whoever writes the flag has an S3 bucket in mind.
5. **`@` anywhere is taken as a user name** (§2). A host never holds one, and a path is refused anyway.
6. **A path of exactly `/` is accepted** (§2).
7. **Status 2 for an endpoint** (§3). ADR 0049 §4 gave 1, because the S3 client found the fault. Now the command line is judged
   alone, before anything is opened.
8. **The place in the order** (§3).
9. **`BREAKING:` for both lines** (§6). A script that works today can stop. That is so for `--region` with a local directory, and
   for an endpoint with a path that strata dropped.
10. **A colon without a port stays accepted** (§2). It does no harm, and names no other server. That Go trims the empty port was read in
    `net/http` of Go 1.24.0: `http.NewRequestWithContext` has `u.Host = removeEmptyPort(u.Host)`, and strata signs the request that it gives.

## Alternatives considered

- **Ask the operator, or guess `s3://` from the flags.** strata runs without a terminal in most places. A guess would send data to a
  store that was not named.
- **Refuse every directory name without a `/`.** `--bucket my-fs` without the three flags is a normal way to try strata in the
  working directory.
- **Refuse only a flag whose value is not the default.** `--region us-east-1` has the same mistake behind it as any other region.
- **Use the path of an endpoint as a prefix.** Some gateways serve S3 below a path. strata has never done that, and the path is a part
  of what is signed. It would be a new feature, and nobody asked for it.
- **Take a user name and password from the endpoint as credentials.** They would be in the list of processes and in the history of
  the shell. The README says that credentials come only from the environment.
- **Print the endpoint without its password**, as `url.URL.Redacted` does. If `url.Parse` fails, nobody knows where the password is.
- **Share one function with `strata-measure`.** Its texts are pinned and name the program. The gain would be a few lines.

## Consequences

**Better:**

- A forgotten `s3://` with a flag for the store is found before anything is made.
- `--check` never again says something about an endpoint that it did not ask.
- No text of strata holds a password from an endpoint, but for the case below.

**Worse:**

- A script that gives `--region` to every call must leave it out for a local directory.
- An endpoint with a path no longer starts. It never worked as written.

**What stays open to a mistake:**

- `--bucket my-fs` without the three flags is still a directory. That is right for whoever means one. With the credentials in the
  environment and AWS as the store, no flag shows the mistake.
- **An error about the form of an argument can repeat it.** `-e=https://user:secret@HOST` gives a text of ADR 0049 §3 that holds the
  whole argument. So does a wrong flag that is joined with a value. A password on the command line is already visible to other users
  of the machine.

## What this does not decide

- **What `strata-measure` does with `https://:9000`** beyond §4.
- **A check that the endpoint answers.** `--check` does that.
- **The layout of the later commands.** ADR 0070.

## Sources

- AWS, *General purpose bucket naming rules*, <https://docs.aws.amazon.com/AmazonS3/latest/userguide/bucketnamingrules.html>, read on
  2026-12-29: a name has 3 to 63 characters, and consists of lower-case letters, numbers, periods and hyphens. It begins and ends with
  a letter or a number. Before 2018-03-01, a bucket in US East (N. Virginia) could have up to 255 characters, upper-case letters and
  underscores.
- The code of this repository at `211ee6c`, at the places that *Context* names.
