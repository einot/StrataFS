# 0034. CI runs the merge bar on Linux and macOS, and the live S3 suites against a MinIO built from source

**Status:** Accepted
**Date:** 2026-12-06
**Revised:** 2026-12-12 — cross-reference only: `scripts/smoke-test.sh` now works
with GNU tools as well as BSD ones. The session reports that it ran the script
on 2026-12-12 in Debian and Ubuntu containers, on a tmpfs and not on a strata
mount. *Context* and §9, which say that it does not run there, stay as the record
of the script before that change, and the last bullet of *What this does not
decide* says it is done. The decision does not move: no job mounts strata until a
person has mounted it on Linux (§9, #90).
**Revised:** 2026-12-12 — in place: the deferred mount smoke is switched on. A
Linux kernel has now mounted strata, which was the condition §9 waited for, so
§9 now describes the two runs of that day, in a container and on a full Ubuntu
virtual machine, and the job `mount (linux/amd64)` in place of the deferral.
With it change §1, §2, §3 and §4 (the job, its Go version, its `sudo` and the
packages it installs), §8 (the mount tripwire no longer looks at the README and only keeps
the job from being removed) and §10 (the job blocks a merge). Assumptions 13 to
19 are new, and *Alternatives considered*, *Consequences*, *What this does not
decide* and *Sources* follow. *Context*, §11 and §12 stay as the record of the
first version. Nothing else moved.
**Revised:** 2026-12-22 — cross-reference only, for ADR 0062 §14, which adds one
step to the job `test`, on both targets: `go test -tags purego ./internal/seal`,
directly after `go test -race ./...`. §3's table lists it, and §3 gains two
sentences about it. No other job, check name, runner or timeout moved.
**Revised:** 2026-12-25 — in place, by the owner's decision of that day (*Context*,
decision 3): a merge no longer waits for the macOS test on GitHub. The test moves
from `ci.yml` to a workflow of its own, which runs after each push to `main`. A second
workflow runs it again when GitHub had no runner, and opens an issue when it fails.
Before each release, every job must pass on GitHub on the release commit. §13 and §14
are new. §1 to §5, §8 and §10 change, and so do Assumptions 10 and 19, *Alternatives
considered*, *Consequences* and *Sources*. Assumptions 20 to 32 are new. *Context*
before decision 3, §11 and §12 stay as the record of the first version. The title
stays: CI still runs the merge bar's commands on both platforms.
**Revised:** 2026-12-29 — in place, for part P7g of ADR 0069: the job `s3 (minio)` runs
a third live suite, `TestBucketfsOverS3` in `internal/bucketfs`, on a bucket of its own.
§6 changes: the buckets, the command and the environment. *Context* and *Alternatives
considered* each say what is new since then. No job, check name, runner or timeout moved.
**Revised:** 2026-12-29 — cross-reference only, for ADR 0075 §12, which adds the job
`mounttest (linux/amd64)` to `ci.yml`, with a limit of 50 minutes. From the pull request that
adds the job on, §1, the table of §3 and §10 have it too, and the list in §14, step 6,
has eight jobs. §4 then lets that job use `sudo` too, to install the two packages, mount,
unmount and read the kernel's log. §8 has two more tripwires in `lint`: the job stays, and
`mounttest/` depends on nothing. A crash under a mount, which *What this does not decide*
names, is part K10 of ADR 0075.
**Revised:** 2026-12-30 — cross-reference only, for part K10 of ADR 0075: the limit of the
job `mounttest (linux/amd64)` goes from 50 to 70 minutes, for a second kind of mount.
**Issue:** #11

## Context

**The issue.** #11, "No CI: nothing runs the test suite on push", asks for a
workflow on push and pull request running `go build ./...`, `go vet ./...`,
`gofmt -l .` (which must print nothing) and `go test -race ./...`; a second job
with MinIO as a service container to exercise the live S3 suites; builds for
`linux/amd64` and `darwin/arm64`; and the workflow, or its badge, linked from
the README. It names `quay.io/minio/minio` as the image that works.

**The owner's decisions.** Recorded as the session gave them. Nothing in this
ADR claims any approval beyond them.

1. In the release plan approved on 2026-12-06: CI comes first, so every later
   PR gets checks. Allowed: GitHub-owned actions pinned by full commit SHA;
   the MinIO image from `quay.io/minio/minio`, pinned by digest if one can be
   found; a TLC job running `bash scripts/tla.sh full` with the TLA+ tools
   that `docs/tla/tools.tsv` pins, and a Linux kernel-NFS-mount smoke job, each
   only if it proves workable, and otherwise deferred with an entry in
   CLAUDE.md's *Disabled CI coverage*. Workflow permissions minimal
   (`contents: read`), and no secrets. CodeQL, which already runs, is not to be
   disturbed.
2. On 2026-12-06, answering the planning pass's questions:
   - **Q1:** build MinIO from source at
     `github.com/minio/minio@v0.0.0-20251015172955-9e49d5e7a648` under
     `GOTOOLCHAIN=go1.24.8` (option (a)).
   - **Q2:** the triggers are push to `main`, every pull request, and
     `workflow_dispatch`.
   - **Q4:** the owner will mark `lint`, `test (linux/amd64)`,
     `test (darwin/arm64)`, `build (go.mod go version)` and `s3 (minio)` as
     required checks after their first green run, and not `tlc full`.
   - **Q7:** add a tripwire that `go list -m all` prints only `strata`; no
     Dependabot.
   - **Q3** is moot: the repository is public, so macOS runner minutes are
     free. **Q5:** `go.mod` stays at `go 1.24`. **Q6** is moot: the session's
     token already has the `workflow` scope.
3. On 2026-12-25, about the macOS test. The owner asked: "those macos tests on github
   runnders take too much valuable time. Is it possible to make them optional
   somehow, so that they will be eventually run (and we'll notice then if there's
   something wrong) and let the merge be run before it completes? You could test the
   macos locally on my laptop before creating the merge request?" The session
   proposed four points:
   - The macOS test leaves the required checks and the pull requests. It runs only on
     `main`.
   - The session runs the full suite on the owner's Mac (arm64) before it opens a pull
     request, and again if the code changes, plus
     `go test -tags purego ./internal/seal`. For pull requests of other people it does
     so before the merge.
   - On `main` the test is run again automatically when no machine was available, and
     an issue is opened if it really fails.
   - A green macOS run on the exact commit is required before each release.

   The owner answered: "Yes set it up. I still want to run the full test cycle before a
   release on Github."

**What the macOS job cost.** Measured by the session on 2026-12-25. The job runs for 3
to 4 minutes, but often waits 5 minutes or more for a runner. When GitHub finds none, it
cancels the job after 15 minutes. The job then has no runner name and no steps, and the
annotation "The job was not acquired by Runner of type hosted even after multiple
attempts". In 14 of the last 30 runs on `main` it ended that way, and nothing ran it
again. One of the 30 was a real failure: `TestS3NegativeLimitSetsNone` in
`internal/store`, on `d277983`, a test that compared two clocks.

**What the suites need.** Read at `37be4f6`, the commit the planning pass read.

- The two live suites skip unless `STRATA_S3_ENDPOINT` is set
  (`internal/store/s3_conformance_test.go:27-30`,
  `internal/blobfs/s3_integration_test.go:23-26`). The conformance suite reads
  `STRATA_S3_BUCKET`, default `strata-test` (`:31-34`), `AWS_REGION`, default
  `us-east-1` (`:39`), the `AWS_` credentials (`:41-43`), and is path-style
  unless `STRATA_S3_VIRTUAL_HOST` is set (`:45`); it writes under a prefix of
  its own run (`:52`), and its `ConditionalWrite` subtest skips on a server
  without conditional writes (`:157-159`). The filesystem suite hard-codes
  `us-east-1` and path style (`s3_integration_test.go:32`, `:37`), uses
  `STRATA_S3_FS_BUCKET`, default `strata-test-fs`, refusing a name without
  "test" (`:53-57`), and empties that bucket first (`:62`, `:170-189`).
- **Since 2026-12-29 there is a third live suite**, `TestBucketfsOverS3` in
  `internal/bucketfs` (ADR 0069 §12, test 14). It skips on the same condition.
  It uses `STRATA_S3_BUCKETFS_BUCKET`, default `strata-test-bucketfs`. Like the
  filesystem suite, it refuses a name without "test" and empties its bucket
  first. So it needs a bucket that no other suite uses.
- No suite creates a bucket, and nothing in the code does: "The bucket must
  already exist; strata never creates one." (README).
- The "intermittent bucket collision between parallel packages" #11 mentions
  was fixed by the filesystem suite's own bucket (`s3_integration_test.go:50-52`;
  README, *Tests*), and the conformance suite and `-check`
  (`cmd/strata/check.go:26-28`) each write under a prefix of their own run. So
  `go test ./...` needs no `-p 1`.
- No test has a build tag or a platform branch, every listener is
  `127.0.0.1:0`, every bucket of the plain suite is under `t.TempDir()`, and
  nothing needs root or a mount. So `go test -race ./...` needs nothing on
  Linux it does not need on macOS.

**What MinIO now ships.** The image #11 names can no longer be pulled. Checked
on 2026-12-06, while the planning pass was written (*Sources*):

- `quay.io`'s token endpoint, asked for anonymous pull of `minio/minio`,
  issues a token whose `access` grants `"actions":[]`, where for
  `coreos/etcd` it grants `pull`; its tag API answers 401.
- Docker Hub's, asked the same for `minio/minio`, grants `"access":[]`, where
  for `library/alpine` it grants `pull`.
- `github.com/minio/minio` is archived, and its README says "The MinIO
  community edition is now distributed as source code only." and "We will no
  longer provide pre-compiled binary releases for the community version." The
  binary archive at `dl.min.io` answers 410 Gone.
- Its last release tag, `RELEASE.2025-10-15T17-29-55Z`, at commit
  `9e49d5e7a648f00e26f2246f4dc28e6b07f8c84a`, is the module version
  `v0.0.0-20251015172955-9e49d5e7a648` on proxy.golang.org, whose `go.mod`
  says `go 1.24.0` and `toolchain go1.24.8` and has no `replace` directive,
  and sum.golang.org lists it. The session confirmed the version and the
  commit with `go list -m -json` before the build was written.

**What TLC needs.** `scripts/tla.sh` takes the jar from `$TLA2TOOLS_JAR` and
Java from `$TLA_JAVA` (`docs/tla/tools.tsv:2-3`), checks the jar's size,
SHA-256 and SHA-1 against `tools.tsv`, and asks of Java only that it run and
report a major version of 11 or more; the `java` row's archive is not checked
(`docs/tla/README.md`, *Running*). It downloads nothing. The runner image
`ubuntu-24.04` ships Temurin 21 at `$JAVA_HOME_21_X64` (*Sources*). ADR 0013
§10 makes `bash scripts/tla.sh full` the gate of every PR that changes
`docs/tla/`, run by the session, and ADR 0013 left CI to #11 (*What this does
not decide*).

**What a Linux mount smoke needs.** No Linux kernel client has mounted strata
(README, *Verified against*: "**Not yet tested**"); ADR 0015 §7 leaves that
first mount to a human under #90; `scripts/smoke-test.sh` uses `dd … bs=1m`
(`:45`) and `stat -f '%Sp'` (`:90`), which GNU coreutils reads otherwise; and
`nfs-common` is not on the runner image (*Sources*).

**CodeQL.** The repository had no `.github/` directory, so CodeQL ran from
GitHub's default setup, not from a workflow file. The session confirmed with
`gh api` that the default setup is `configured`. This ADR adds workflow files
and changes no repository setting, so it leaves CodeQL as it was.

## Decision

### 1. Four workflows

- **`.github/workflows/ci.yml`**: jobs `lint`, `test`, `gomod`, `s3` and `mount`.
- **`.github/workflows/tla.yml`**: job `tlc`.
- **`.github/workflows/macos.yml`**, since 2026-12-25: job `test`, on macOS.
- **`.github/workflows/macos-followup.yml`**, since 2026-12-25: job `followup` (§13).

`ci.yml` and `tla.yml` run on `push` to `main`, on every `pull_request` whatever its
base, so a stacked PR is checked too, and on `workflow_dispatch`. `tla.yml`'s `push`
and `pull_request` are filtered to the paths `docs/tla/**`, `scripts/tla.sh` and
`.github/workflows/tla.yml`, which are ADR 0013 §10's trigger, the runner that
CLAUDE.md's merge bar adds to it, and the workflow itself.

`macos.yml` runs on `push` to `main` and on `workflow_dispatch`, and on no pull request.
It is a workflow of its own so that a missing macOS runner does not turn the whole `ci`
run red. `macos-followup.yml` runs on `workflow_run`, when a run of `macos` on `main` has
completed. It is the only workflow with that trigger. No workflow uses
`pull_request_target` or any other trigger.

### 2. Go versions

- `lint`, both `test` jobs, `s3` and `mount` use `go-version: '1.27.x'`, the major
  release the owner's machine runs, taking its patch releases as they come.
- `gomod` uses `go-version-file: go.mod`, so `go 1.24` today, and runs
  `go build ./...` and `go vet ./...`, which compiles the tests too. A build
  with 1.27 can call standard-library API newer than the version `go.mod`
  declares, and this job is what catches it.
- `ci.yml` and `macos.yml` set `GOTOOLCHAIN: local` for every job, so `go` never
  switches toolchain on its own. The one exception is §6's build of MinIO, which names
  its toolchain. `tla.yml` and `macos-followup.yml` run no `go` command, so they set
  none.

### 3. The jobs of `ci.yml` and `macos.yml`

`test (darwin/arm64)` is the job of `macos.yml`. All the others are jobs of `ci.yml`.

| Check name | Runner | Steps | Timeout |
|---|---|---|---|
| `lint` | `ubuntu-24.04` | `gofmt -l .` must print nothing; `go list -m all` must print exactly `strata` (§8); the mount-smoke tripwire (§8); the macOS tripwire (§8) | 10 min |
| `test (linux/amd64)` | `ubuntu-24.04` | assert `go env GOOS`/`GOARCH` is `linux/amd64`; `go build ./...`; `go vet ./...`; `go test -race ./...`; `go test -tags purego ./internal/seal` (ADR 0062 §14) | 30 min |
| `test (darwin/arm64)` | `macos-15` | the same, asserting `darwin/arm64` | 30 min |
| `build (go.mod go version)` | `ubuntu-24.04` | `go version`; `go build ./...`; `go vet ./...` | 15 min |
| `s3 (minio)` | `ubuntu-24.04` | §6 | 30 min |
| `mount (linux/amd64)` | `ubuntu-24.04` | §9 | 20 min |

`test`'s commands are the merge bar's, unchanged: no `-p`, `-count` or
`-shuffle`. The runner labels are pinned versions, not `-latest`, and the
assertion step fails the job if a label ever comes to mean another platform.
Until 2026-12-25 the two `test` jobs were one matrix job of `ci.yml`. Both kept their
check names, because the ruleset of `main` requires `test (linux/amd64)` by that name.

Since ADR 0062 §14, `test` also runs `go test -tags purego ./internal/seal`,
which is not a command of the merge bar. It runs the tests of `internal/seal`
with Go's generic AES and GCM code.

### 4. What the workflows may touch

- `permissions: contents: read` at the top of `ci.yml`, `tla.yml` and `macos.yml`, and
  no job widens it.
- `macos-followup.yml` has `actions: write`, to run the test again; `checks: read`, to
  read why a job ended; and `issues: write`, to open an issue or comment on one. It has
  nothing else, not even `contents: read`. It checks out no code and uses no action. Its
  scripts get one value from the event, the numeric id of the run. The condition of its
  job, which no shell sees, also reads the run's conclusion, event and repository. The
  job runs only for a `push` or a `workflow_dispatch` in this repository, because a
  fork's branch can be named `main` too.
- The only actions are `actions/checkout` and `actions/setup-go`, pinned by
  full commit SHA with the tag in a comment: checkout v7.0.1 at
  `3d3c42e5aac5ba805825da76410c181273ba90b1`, setup-go v7.1.0 at
  `d8cbb8045d7f43706b9177cceb36c1f91a6644d5`, which the session confirmed with
  `gh api` against the tags.
- Every checkout sets `persist-credentials: false`.
- Nothing is cached: every setup-go sets `cache: false`, and no job uses
  `actions/cache`. The module has no dependencies to cache, and a cache is
  something a run could poison for a later one.
- No secrets, apart from the job token that GitHub makes for each job, which
  `macos-followup.yml` uses. The MinIO credentials in §6 are literals in the workflow,
  since they guard a server bound to `127.0.0.1` that lives only as long as its
  job.
- No `${{ }}` expression inside a `run:` line takes text from the event.
  Values reach a step through `env:` and are used as quoted shell variables;
  the only expressions are of `runner.temp`, the concurrency group, and, in
  `macos-followup.yml`, the job token, the repository's name, and the triggering run's
  id.
- Every multi-line `run:`, and every one with a pipe, sets `shell: bash`, which
  GitHub runs as `bash -eo pipefail`, so a failing command inside a pipe fails
  its step.
- Only `mount` uses `sudo`, which needs no password on the runner, and only to
  install two packages, mount, unmount, drop the kernel's caches and read its
  log. It installs `nfs-common` and `netbase` from Ubuntu's archive, whose
  signatures `apt` checks, at the versions the archive has that day. strata
  itself runs as the runner's own user.

### 5. Concurrency

`ci.yml` and `tla.yml` use the group
`${{ github.workflow }}-${{ github.event_name == 'push' && github.sha || github.event.pull_request.number || github.ref }}`
and cancel a run in progress only on `pull_request`. So a new push to a PR
cancels that PR's superseded run, every push to `main` is a group of its own
and keeps its result, and a `workflow_dispatch` is grouped by its ref.

`macos.yml` uses `${{ github.workflow }}-${{ github.event_name == 'push' && github.sha || github.ref }}`
and never cancels a run in progress. `macos-followup.yml` has no group. A group keeps
one waiting run and cancels the others, and each cancelled one could be the report of a
failure.

### 6. The live S3 suites (`s3 (minio)`)

1. **Build MinIO from source**:
   `go install github.com/minio/minio@v0.0.0-20251015172955-9e49d5e7a648`,
   with `GOTOOLCHAIN=go1.24.8` and `GOBIN` under `runner.temp`. `go` downloads
   the module, and the toolchain as the module `golang.org/toolchain`, through
   the module proxy and checks both against sum.golang.org. So no
   `GOPROXY`, `GOSUMDB`, `GONOSUMDB`, `GONOSUMCHECK`, `GOPRIVATE`, `GOINSECURE`
   or `GOFLAGS` is set anywhere in the workflows: their defaults are the
   check. `install` outside the module does not touch `go.mod`.
2. **Start it** with `minio server` on a data directory under `runner.temp`,
   `--address 127.0.0.1:9000`, `MINIO_BROWSER=off`, root user `strata-ci` and
   password `strata-ci-throwaway`, and wait up to 60 s for
   `/minio/health/live`.
3. **Create the buckets** `strata-test`, `strata-test-fs` and
   `strata-test-bucketfs` with curl's
   `--aws-sigv4 'aws:amz:us-east-1:s3'`, so no MinIO client is installed.
4. **Run `-check`**:
   `go run ./cmd/strata -bucket s3://strata-test -endpoint http://127.0.0.1:9000 -path-style -check`,
   which fails the step if any required probe fails (`cmd/strata/check.go:77`).
5. **Run the live suites**:
   `go test -race -count=1 -v -run '^(TestS3Conformance|TestFilesystemOverS3|TestBucketfsOverS3)$' ./internal/store ./internal/blobfs ./internal/bucketfs`.
   The step then fails unless each test has a top-level `--- PASS:` line, and
   fails on any `--- SKIP`, subtests included, so a run that skipped cannot
   pass for one that ran.
6. **On failure**, print MinIO's log.

The job's environment sets `STRATA_S3_ENDPOINT=http://127.0.0.1:9000`,
`STRATA_S3_BUCKET=strata-test`, `STRATA_S3_FS_BUCKET=strata-test-fs`,
`STRATA_S3_BUCKETFS_BUCKET=strata-test-bucketfs`,
`AWS_REGION=us-east-1` and the `AWS_` credentials equal to MinIO's.

### 7. TLC (`tlc full`)

1. Read `docs/tla/tools.tsv`'s one `tla2tools.jar` row; refuse a `sha256`
   that is not 64 lowercase hex digits, or a source that is not a
   `https://github.com/tlaplus/tlaplus/releases/download/vN.N.N/tla2tools.jar`
   URL; fetch it with `--proto '=https' --proto-redir '=https' --tlsv1.2`; and
   check its SHA-256 before anything runs it. `tla.sh` checks size, SHA-256
   and SHA-1 again.
2. Use Java from `$JAVA_HOME_21_X64`, failing if it is not there.
3. Run `bash scripts/tla.sh tools`, then `bash scripts/tla.sh full`. The step
   fails unless the last line is `tla.sh: N of N passed`, with `N` the
   number of rows in `docs/tla/manifest.tsv` (CLAUDE.md, *Merge bar*; #127),
   and unless `git status --porcelain` reads the same before and after
   (ADR 0013 §9).

This adds to ADR 0013 §10 and replaces nothing in it. The session's own
`bash scripts/tla.sh full`, run on its machine with the tools `tools.tsv`
pins, stays the merge bar for every PR that changes `docs/tla/` or
`scripts/tla.sh`, and calibrating a row stays the session's, from a run it
made.

### 8. Tripwires

All three are steps of `lint`.

- **No dependency.** `go list -m all` must print exactly `strata`, so a module
  added to `go.mod` fails CI, since adding one is the owner's decision
  (CLAUDE.md, *Dependencies*).
- **The mount smoke stays** (§9). The step fails unless some workflow has a line
  matching `^[[:space:]]*run:[[:space:]]*bash scripts/smoke-test[.]sh`. So the
  job cannot be dropped, nor its smoke step, without this step failing. The
  pattern is written so that the step's own text cannot match it, and only a
  `run:` line counts, not a comment or another mention. While the job was
  deferred the step also passed as long as the README said that no Linux client
  had been tested; with the job there, that has nothing left to wait for.
- **The macOS test stays** (§13), since 2026-12-25. No pull request waits for that test,
  so nothing else would notice that it is gone. The step fails unless each of these
  lines is there:
  - in `macos.yml`: the name `macos`, the push trigger's `branches: [main]`, a `runs-on:`
    line with a macOS runner, and the `run:` line `go test -race ./...`;
  - in `macos-followup.yml`: `workflows: [macos]`, the name that it follows.

  It does not notice a job or step that is kept but switched off by a condition, or whose
  failure is ignored. The check before a release (§14) notices a job that is skipped or
  failed, but not a step that is skipped or whose failure is ignored. Such a change needs
  an entry in CLAUDE.md's *Disabled CI coverage*, made by hand.

### 9. The Linux mount smoke (`mount (linux/amd64)`)

**Until 2026-12-12 it was deferred.** The job would have made the first Linux
mount ever, which ADR 0015 §7 leaves to a human under #90; the smoke script did
not run under GNU coreutils; and a first failure would have been a finding about
the product, which should not hold up CI. CLAUDE.md's *Disabled CI coverage*
recorded it, with a tripwire.

**The first mount**, as the session reported it, on 2026-12-12 with the owner's
explicit go-ahead: strata built from `381e158` for `linux/arm64`, run by uid 1000
on a local directory, and mounted by root with the options strata prints. The
kernel was 7.0.14-linuxkit, that of Docker Desktop's virtual machine, and the
client `nfs-common` 1:2.8.5 in an `ubuntu:26.04` container. One thing went wrong,
and not in strata: `mount.nfs` first failed with "Protocol not supported" before
it reached strata, because the image had no `/etc/protocols`, where it looks up
`tcp`. The file comes with the package `netbase`. The tests, in order:

- the smoke test on a new filesystem: 15 of 15, with the `documents/` check
  skipped;
- a clean stop and start of strata under the mount: 6 of 6 read-back checks;
- strata killed with `SIGKILL` and started again: a 5 MB file just `fsync`ed, and
  an earlier file, intact;
- the smoke test again, with `documents/` there: 16 of 16.

The kernel's caches were dropped after each restart. Root in the container could
not read another user's file of mode 0640.

**The second mount**, as the session reported it, the same day and at the owner's
request, was on a full install: Ubuntu 26.04.1 LTS on arm64 in a Lima virtual
machine, with Ubuntu's own kernel, 7.0.0-44-generic, and `nfs-common`
1:2.8.5-1ubuntu1. `/etc/protocols` was there already. strata was built in the
machine from the source of `9c46820`, run by uid 501 on a local directory, and
mounted with the command it printed, run as it was. The same tests gave the same
results. One more showed that the kernel honours `nosuid` (ADR 0015 §7).

**The job** runs on the runner's own kernel, so it adds amd64 to those runs:

1. Install `nfs-common` and `netbase`.
2. Build strata, and start it as the runner's user on a new local directory, on
   its default port.
3. Mount with the command strata **prints**. The step takes the line from
   strata's output, refuses it unless it has the one form expected, option list
   included, and runs it without giving it to a shell to evaluate. So CI tests
   what a user copies, and a change to `mountOptions` is tested without a change
   to the workflow.
4. Check in `/proc/mounts` that the mount is `nfs`, with `vers=3`, `nosuid` and
   `nodev`.
5. Write one 5 MB file three times under `documents/`. Stop strata with
   `SIGTERM` while it is mounted, wait for its `clean shutdown` record, and start
   it on the same bucket. Drop the kernel's caches, and compare a file with its
   source.
6. Run `scripts/smoke-test.sh`. The `documents/` directory lets its first check
   run, so all 16 do, and the job requires the line `16 passed, 0 failed`: a run
   that skipped a check, or checked nothing, cannot pass.
7. Unmount, stop strata, and wait for `clean shutdown` again.
8. Whatever failed, unmount by force if the mount is still there. On a failure,
   print strata's logs and the end of the kernel's.

**A dead server must not hang the job**, since a `hard` mount waits for ever.
Each step that touches the mount has a `timeout-minutes` of its own; each
`mount` and `umount` runs under `timeout`, inside `sudo`, because the runner's
user may not signal root's process; the forced unmount is `umount -f -l`, and
runs also after a timeout or a cancelled run; and strata is never stopped before
the unmount, except in step 5, which starts it again.

The job does not kill strata with `SIGKILL`, mount an S3 bucket, mount
read-only, or try a set-id program or a device node.

### 10. Which checks block a merge

The session treats every check on a PR as blocking, as CLAUDE.md's merge rule
already says: `lint`, `test (linux/amd64)`, `build (go.mod go version)`,
`s3 (minio)` and `mount (linux/amd64)` on every PR, and `tlc full` on a PR that
touches its paths. A ruleset of the repository requires the first five. `tlc full`
is not made required, because a path-filtered required check never reports on
a PR outside its paths and holds that PR for good. CI does not
replace the merge bar, which the session still runs.

**`test (darwin/arm64)` blocks no merge**, since 2026-12-25 (*Context*, decision 3). It
was a required check until then. A pull request without the job never reports that check,
so the ruleset would hold it for good. That is true first of the pull request that moves
the job. So `test (darwin/arm64)` leaves the ruleset before that pull request merges,
when its other checks have passed.

**What takes its place before a merge** is the merge bar on a Mac with an arm64
processor: `gofmt -l .`, `go vet ./...`, `go test -race ./...`, and
`go test -tags purego ./internal/seal`.

- For its own pull request, the session runs it before it opens the pull request, and
  again if the code changes.
- For a pull request of another person, the session runs it before the merge, and only
  after `reviewer` has reported on that commit. A test is a program. It runs on the
  owner's machine with the owner's rights, where a GitHub runner is thrown away after
  the job.

### 11. The audit

`security-auditor` reviewed the workflows as coder first wrote them,
`219e21d`, and raised three low-severity findings, which `3a36bd1` fixed, as
the session reported:

1. The deferred mount smoke had no entry in CLAUDE.md's *Disabled CI
   coverage*. The session added it.
2. The tripwire passed on any mention of the smoke script in a workflow,
   so a comment could have silenced it. It now counts only a `run:` line
   (§8).
3. The concurrency group was the ref on `push` too, so of several pushes to
   `main` in quick succession, a pending run could be replaced by a newer one
   and leave a commit with no result. The group is now the commit's SHA on
   `push` (§5).

### 12. The first run

On draft PR #183, every job passed, as the session reported it (the report
did not name the commit the run was of): `lint` in 11 s; `build (go.mod go
version)` in 28 s; `test (linux/amd64)` in 1 min 39 s and `test (darwin/arm64)`
in 1 min 46 s, with no `WARNING: DATA RACE`; `s3 (minio)` in 2 min 45 s, with
all ten `-check` probes `[ok  ]`, "stale If-Match is REJECTED" among them, and
both live suites run; `tlc full` in 1 min 10 s; and CodeQL passed.

The state machines and policies rule (ADR 0018) does not reach this: no Go
code changes, and a workflow holds no state machine and decides no caller's
permission. No exemption is needed.

### 13. The macOS test after the merge

`macos.yml` runs the test on each push to `main`. `macos-followup.yml` starts when such a
run has completed on `main` without success. A run that a person started on `main` counts
too. The follow-up reads the run from GitHub's API, and acts on the first row that fits:

| What it finds | What it does |
|---|---|
| The run has already been started again | Nothing. The end of the new attempt starts its own follow-up |
| The attempt was started by a follow-up | Nothing. That follow-up still watches the run, or its last step has reported that it stopped |
| The run passed | Nothing |
| The annotation says that no hosted runner acquired the job, and a newer push to `main` has a run of `macos` | Nothing. The newer run tests a commit that contains this one |
| The same annotation, and this follow-up has started the run 9 times | It reports that no runner came |
| The same annotation otherwise | It starts the run again, waits for its end, and reads this table again |
| The annotation says that a person cancelled the run | Nothing |
| The annotation says that a newer run of the same concurrency group replaced this one | Nothing. That can happen to a run that a person started, since its group is the ref (§5) |
| Anything else: a failed test, a timeout, or an end that it does not know | It reports the failure |

- **A report** is an issue with the title "The macOS test failed or did not run on main"
  and the labels `bug` and `ops`. If an open issue has that title and those labels, the
  report is a comment on it. The report links the run and names the commit. The follow-up
  never closes an issue.
- **The annotation decides, not the empty job.** A job that a person cancels while it
  waits also has no runner and no steps. So those two facts cannot tell the cases apart.
- **Only a text that names the reason counts.** A job can have other annotations, and they
  can come first. One is "Due to capacity constraints, jobs targeting macOS arm64 runners
  may experience longer queue times." It says nothing about how the job ended. So the
  follow-up reads the annotations again until it finds a reason that it knows, at most
  four times in one minute. A failed test is thus reported a minute later.
- **An unknown end is reported.** If GitHub changes the text of an annotation, the result
  is an issue too many, and not a failure that nobody sees. "The operation was canceled."
  alone is an unknown end, since it does not say who or what cancelled the job.
- **A run that a person started is started again even if `main` has moved.** The cycle
  before a release (§14) needs a result for that commit.
- **One follow-up watches the run to its end.** It does not count on GitHub to start a new
  follow-up after an attempt that the job token started. GitHub's documentation says that
  events of that token create no workflow run, with exceptions that do not include
  `workflow_run`. It does not say if the end of such an attempt is such an event. One
  published test saw no `workflow_run` after a run that the token had dispatched
  (*Sources*). The design works in both cases, because a follow-up leaves an attempt that
  another follow-up started.
- **A follow-up that stops early says so.** The step that watches the run has a time limit
  below that of the job. If that step fails, runs out of time or is cancelled, a last step
  makes a report: the follow-up stopped before the test had a result. It links the watched
  run and the follow-up's own run. It does not name the commit, because it uses nothing
  that the first step set. If the last step fails too, the red run of the follow-up on
  `main` is the only sign left.
- **If GitHub refuses to start the run again**, the follow-up reports that and ends green,
  so that the last step does not report it a second time.
- **A person can start the run again while a follow-up watches it.** If that happens
  between two looks at the run, two follow-ups watch the same attempt. The result can be
  one comment too many, which is accepted.
- **It starts the whole run again**, not "the failed jobs". The run has one job, so the
  two are the same, and GitHub's documentation does not say if a cancelled job counts as
  a failed one.

The follow-up keeps no state of its own. It reads the state that GitHub holds, and it is
not Go code. So the state machines and policies rule does not reach it, as §12 says of the
other workflows.

**What is given up.** A change that fails only on macOS 15, or only on a clean machine, is
found after the merge and not before it. The owner's Mac runs macOS 27.3.1, and the
runner is `macos-15`. Until the fix, `main` holds the fault. A release does not (§14).
CLAUDE.md's *Disabled CI coverage* records that pull requests have no macOS test, and
the condition for proposing it again.

### 14. The whole cycle before a release

Before each release tag, every job of `ci.yml`, `macos.yml` and `tla.yml` must have passed
on GitHub on exactly the commit that gets the tag. The session starts the cycle by hand,
because `tla.yml` runs on a push only if its paths changed. The security audit and its
fixes come first, since each fix makes a new commit.

1. Find the commit at the head of `main`. This command changes no branch of yours:
   `git fetch origin && git rev-parse origin/main`.
2. Make sure that it is the commit to release. A run can start only at the head of a
   branch or at a tag.
3. Do not merge anything until step 5 shows the three runs.
4. Start the three workflows:

   ```bash
   gh workflow run ci.yml --ref main
   gh workflow run macos.yml --ref main
   gh workflow run tla.yml --ref main
   ```

5. Set `sha` to the full commit id from step 1, and list the jobs. This changes nothing:

   ```bash
   for w in ci macos tla; do
     id=$(gh run list --workflow "$w.yml" --commit "$sha" --event workflow_dispatch \
       --limit 1 --json databaseId --jq '.[0].databaseId')
     gh run view "$id" --json headSha,jobs \
       --jq '.headSha as $s | .jobs[] | [$s, .name, .status, .conclusion] | @tsv'
   done
   ```

6. When the runs have ended, run step 5 again. Make sure that it prints exactly these
   seven jobs, each with the commit id of step 1, `completed` and `success`:
   - `lint`
   - `test (linux/amd64)`
   - `build (go.mod go version)`
   - `s3 (minio)`
   - `mount (linux/amd64)`
   - `test (darwin/arm64)`
   - `tlc full`
7. Ask the owner for the tag, and put it on that commit. Make sure that
   `git rev-parse '<tag>^{commit}'` prints the same commit id before the tag is pushed.

If a job failed because of the code or a test, the fix is a new commit, and the cycle
starts again from step 1. If a job failed for a reason outside the repository, such as a
missing runner or a download, start it again with `gh run rerun <run id>`. The last attempt
then counts. Record the reason with the release. The follow-up of §13 starts the macOS test
again by itself.

A skipped job is not a passed one. When a job is added to a workflow or renamed, the list
in step 6 changes with it.

## Assumptions

Each is mine unless it says otherwise. The owner's decisions are in
*Context*; where one decided a point below, the point says so.

1. **The triggers read "every push" as every push to `main` and to a PR.** A
   branch with no PR gets no run. The owner chose this (Q2); the reading is
   mine, and the reason is that every session branch becomes a PR, so running
   on every branch push would run each PR twice.
2. **`1.27.x`, not an exact patch and not `stable`.** It follows the owner's
   machine and takes patch releases without a bump; `stable` would move to the
   next major on its release day and fail unrelated PRs. Moving to 1.28 is a
   one-line change made deliberately.
3. **Checking `go.mod`'s version with build and vet only.** Running the race
   suite on 1.24 too would double the test time to catch what a build already
   catches. Go 1.24 is past its support window, since Go supports the two
   newest majors, 1.26 and 1.27 in December 2026; the owner left `go.mod` at
   `go 1.24` (Q5), and this job keeps that line honest for as long as it says
   so.
4. **No caching.** The module has no dependencies, and the planning pass
   judged that the build time a cache saves is not worth a cache that a run
   could poison. Building MinIO from source each run costs the `s3` job most
   of its 2 min 45 s.
5. **TLC on the runner's JDK gives the session's verdicts.** `tools.tsv` pins
   Temurin 21.0.12.1+1 for aarch64 macOS; CI runs whatever JDK 21 the image
   ships, 21.0.13+2 on image 20261129. `tla.sh` accepts any Java 11 or later,
   TLC runs with `-workers 1`, and the manifest compares only the exit status
   and one log line, so I assume a JDK patch cannot change a verdict. The
   first run's 45 of 45 is consistent with that. The JDK is the image's, not
   pinned by digest.
6. **MinIO's toolchain.** `go1.24.8` is the toolchain MinIO's own `go.mod`
   names at the release commit, so it is the one the release was built to.
   The owner chose it (Q1); the reason is mine. It is past support, which
   matters little for a server that listens on loopback for one job.
7. **The last release is the right MinIO.** The repository is archived and
   receives no fixes, so this pin never needs updating and never gets
   security fixes. A server bound to `127.0.0.1` for one job, holding
   throwaway data, does not need them.
8. **Literal credentials.** `strata-ci` and `strata-ci-throwaway` are written
   in the workflow, and curl's `--user` puts them in its argv on a runner that
   runs only this job. They open nothing beyond that job's loopback MinIO.
9. **The timeouts** (10, 30, 15, 30 and 45 minutes) were chosen before any run,
   as several times the expected duration. After the first run, each is
   roughly ten times or more the time the job took.
10. **`fail-fast: false`.** Seeing both platforms' results is worth the
    minutes a cancelled leg would save. Since 2026-12-25 there is no matrix, and the two
    jobs are in separate workflows, so neither can cancel the other.
11. **If `-race` aborts on Linux** with ThreadSanitizer's "unexpected memory
    mapping", the high ASLR entropy of newer kernels is the known cause and
    `sudo sysctl -w vm.mmap_rnd_bits=28` before the tests the known remedy.
    The first run did not hit it, so the workflow does not carry it; if a
    later image does, the step is added and this assumption revised.
12. **CI does not replace the merge bar.** The session still runs it, as
    CLAUDE.md says. Whether a green CI run may one day stand in for it is the
    owner's, and is not decided here.
13. **The runner's kernel has the NFS client.** For Ubuntu 24.04's 6.8 Azure
    kernel, `nfs.ko` and `nfsv3.ko` are in the base package `linux-modules`
    (*Sources*). The runner's kernel is 7.0, whose file list could not be
    fetched, so for it this is inferred, and the first run shows it.
14. **`netbase` is installed by name** (§9). The runner image's list names
    neither package, and `nfs-common` does not depend on `netbase`. Where it is
    there already, asking for it changes nothing.
15. **One restart and one smoke run, in that order** (§9). Writing `documents/`
    first gives all 16 checks in one run, and the restart tests what only a
    kernel client can: that a `hard` mount carries on, with the same file
    handles, when strata comes back. A crash is left out to keep the job small.
    The plain suite covers durability after one, without a kernel client.
16. **The count 16 is written in the workflow.** A check added to the smoke test
    fails the job until the number is raised. That is deliberate.
17. **The restart drops the kernel's caches**, so that the comparison reads from
    strata and not from memory.
18. **The bounds**: 20 minutes for the job, 5 for each long step, 60 s for
    strata to start and for each `mount` or `umount`, and 90 s for a clean
    shutdown, which may take 10 s to drain and 60 s to commit (ADR 0016 §3,
    ADR 0033 §2). They were chosen before any run.
19. **A tripwire of one line is worth keeping** (§8), though a required check
    would also stop the job from being removed. The requirement is a setting
    outside the repository, which the owner has not made. The ruleset has since made it,
    as the session reported on 2026-12-25. The tripwire stays, because it is in the
    repository, where a diff shows a change to it.
20. **Nine new starts** (§13). With the first attempt that makes ten, and about two and a
    half hours if no runner comes. With 14 of 30 runs without a runner, ten misses in a row
    would be rare if they were independent. They probably are not, which is why there is a
    report at the end.
21. **The follow-up's times** (§13): it asks GitHub once a minute, reads the annotations up
    to four times with 20 seconds between, and has 230 minutes for that. The job has 240,
    which leaves time for the last step and its own limit of 5.
22. **The annotation texts** (§13). GitHub does not document them, as far as I found.
    - Confirmed: the session read these with `gh api` at the check runs of real jobs, on
      2026-12-25. They are the text of a job that got no runner, the capacity warning,
      `Canceling since a higher priority waiting request for <group> exists`, and
      `The operation was canceled.`
    - Not confirmed: "The run was canceled by @" is from recall. If it is wrong, a run that
      a person cancels opens an issue. The session checks it after the merge, by
      cancelling a run.
23. **`triggering_actor` is `github-actions[bot]`** for an attempt that the job token
    started (§13). The field is documented, and its value here is from recall. If it is
    wrong, a second follow-up can act beside the first, and the result is one report too
    many. GitHub allows 50 new starts of a run, which bounds it.
24. **Two follow-ups at the same moment can open two issues** (§13). That is rare, and
    costs less than a lost report.
25. **If the follow-up itself fails**, for example because GitHub's API does, nobody starts
    it again. Its last step reports that (§13). If GitHub's API still fails then, only the
    red run shows it, and §14 catches the missing result. A person who cancels the
    follow-up also gets the report, since the test then has no result.
26. **The follow-up holds a Linux runner while it waits.** The repository is public, so
    its minutes are free (decision 2, Q3).
27. **`reviewer` before a run on the owner's Mac** (§10) is my rule. The owner's decision
    says only that the run comes before the merge.
28. **A fresh start of all three workflows before a release** (§14). The runs of the push
    to `main` tested the same commit, except for TLC. One rule for all three is simpler to
    check, and it runs the tests once more.
29. **A failure for a reason outside the repository may be run again** (§14). The owner's
    decision does not speak of it.
30. **The follow-up is not in the list of §14.** It tests nothing. A failure of it does not
    hold a release whose seven jobs passed.
31. **When the macOS test may come back to pull requests** (§13). My proposal: when 30
    pushes to `main` in a row got a runner at the first attempt, the session asks the
    owner. The number is that of the session's sample. The owner set no condition.
32. **The event has the field `head_repository.full_name`** (§4). The REST API's run object
    has it, and the page on webhooks does not list the fields of the event's object. If the
    event lacked it, the follow-up would never run. The session's check after the merge
    (Assumption 22) also shows that it runs.

## Alternatives considered

- **The approved image, `quay.io/minio/minio`, by digest.** It cannot be pulled
  anonymously (*Context*), so there was no digest to pin.
- **Chainguard's `cgr.dev/chainguard/minio` by digest, as a service
  container.** GitHub has accepted `command:` for a service container since
  April 2026, so `server /data` could be passed. It is a third party's build,
  where the module build is MinIO's own source checked against the checksum
  database; and the planning pass could not read a digest. The owner chose the
  build from source.
- **Another S3 server.** None was checked for the conditional writes
  `TestFilesystemOverS3` needs, and the README's "Verified against MinIO"
  would no longer describe what CI runs. Since 2026-12-29 `TestBucketfsOverS3`
  needs conditional writes too.
- **Building MinIO with the job's Go 1.27.** Simpler, but a compiler newer than
  the release was built with is one more way for the first run to fail on
  something unrelated to strata.
- **Push to every branch.** Rejected by the owner (Q2), for Assumption 1's
  reason.
- **The live suites inside `test (linux/amd64)`.** One job instead of two, but
  #11 asks for a second job, and the separate job can name what it checks and
  fail on a skip.
- **Cross-compiling `darwin/arm64` from Linux.** Cheaper, but it runs nothing
  on darwin, and the race suite on a real macOS runner is what CI adds to the
  owner's own darwin runs: a clean machine.
- **`actions/setup-java` for TLC.** One more action to pin, for a JDK the image
  already has.
- **The mount smoke from the start.** Deferred at first, and added on 2026-12-12
  (§9).
- **The mount options written in the workflow**, or `scripts/mount.sh` in place
  of the printed command. Simpler, but either can drift from what strata prints,
  which is what a user copies.
- **Dropping the mount tripwire** once the job exists. The coverage could then go
  in a diff that says nothing of it (Assumption 19).
- **Dependabot for the action pins.** The owner declined it (Q7).
- **The macOS test on pull requests, but not required** (2026-12-25). The merge rule waits
  for every check on the pull request, so the merge would still wait. With an exception
  to that rule, a red check on a pull request would mean nothing.
- **`continue-on-error` on the macOS job.** The run would be green whatever the test did,
  and nobody would notice a failure.
- **The macOS job kept in `ci.yml`, for pushes only.** A missing runner would still make
  the whole `ci` run red, and to start it again would mean a rule for one job of six.
- **A follow-up that starts the run again and ends**, and counts on its own trigger for the
  next attempt. It is shorter, but GitHub's documentation gives no ground for it (§13).
- **A personal access token for the follow-up.** Its events do start workflows, but it is a
  long-lived secret, and the workflows hold none (§4).
- **A schedule that looks at the head of `main`.** It needs no follow-up that waits, but it
  must remember which failures it has reported, and it finds them later.
- **The push runs as the cycle before a release.** See Assumption 28.

## Consequences

- Every PR and every push to `main` is built, vetted, format-checked and race
  tested on `linux/amd64`. A PR that touches the specs is
  model-checked in CI as well as by the session.
- Every push to `main` is built, vetted and race tested on `darwin/arm64` too, after the
  merge. If GitHub has no runner, only the newest commit is sure to be tried again. A
  commit between two pushes can stay without a macOS result.
- No merge waits for a macOS runner. Before a merge, the macOS result is the session's
  word for a run on the owner's Mac, and GitHub shows no check for it.
- A fault that shows only on the runner's macOS reaches `main` (§13), but no release (§14).
- `macos.yml` cannot be tried before it is on `main`, and neither can the follow-up.
  GitHub starts `workflow_dispatch` and `workflow_run` only for a file on the default
  branch.
- A release waits for a macOS runner, for as long as GitHub has none.
- The live S3 suites and `-check` run against MinIO on every PR, where before
  they ran only when someone set `STRATA_S3_ENDPOINT` by hand.
- A Linux kernel client mounts strata on every PR, with the printed command, and
  a change that breaks the mount, a restart under it or the smoke test fails CI.
  The job can also fail for reasons outside this repository: Ubuntu's archive,
  or a new kernel on the runner image.
- Changing the form of the line strata prints, its mount point or the text of its
  `clean shutdown` record means changing the `mount` job with it.
- A module added to `go.mod`, or a `go.mod` version the code no longer builds
  with, fails CI.
- Each PR costs about three minutes of wall time, bounded by the `s3` job. That
  was measured before the `mount` job.
- The pins have to be moved by hand: the two action SHAs, `1.27.x`, the
  runner labels, and nothing for MinIO, which is frozen.
- Hard to change later: the check names that the ruleset requires (§10). Renaming such a
  job needs the setting changed with it.

## What this does not decide

- **What the `mount` job leaves out** (§9): a crash under a mount, an S3 bucket
  under one, and whether the kernel honours `nosuid` and `nodev`. The runs by
  hand covered a crash after an `fsync`, and `nosuid` on Linux (ADR 0015 §7,
  #90).
- **A mount on macOS in CI.** Not looked into.
- **Whether a green CI run may stand in for the session's merge bar**
  (Assumption 12).
- **Branch protection itself**, which is the owner's setting (§10).
- **Raising `go.mod`'s `go` line** (Assumption 3).
- **Making `smoke-test.sh` portable**, which the mount job needs. Done since, on
  2026-12-12, and it has run on a strata mount on Linux (§9).

## Sources

Fetched on 2026-12-06, while the planning pass for this ADR was written,
through a tool that summarises what it fetches. Its answers are what is
recorded here. The action SHAs and MinIO's module version were then confirmed
by the session with `gh api` and `go list -m -json`; nothing else was
confirmed again.

- **GitHub Docs, *Communicating with Docker service containers***:
  <https://docs.github.com/en/actions/tutorials/use-containerized-services/use-docker-service-containers>.
  "By default, service containers run with the entrypoint and command defined
  in the Docker image." and "You can override these using the `entrypoint` and
  `command` keys."; "If you are using GitHub-hosted runners, you must use an
  Ubuntu runner." (*Alternatives considered*)
- **quay.io's token endpoint**:
  <https://quay.io/v2/auth?service=quay.io&scope=repository:minio/minio:pull>
  issued a token whose `access` was
  `[{"type":"repository","name":"minio/minio","actions":[]}]`; the same for
  `repository:coreos/etcd:pull` gave the action `pull`.
  <https://quay.io/api/v1/repository/minio/minio/tag/?limit=15&onlyActiveTags=true>
  answered 401. (*Context*)
- **Docker Hub's token endpoint**:
  <https://auth.docker.io/token?service=registry.docker.io&scope=repository:minio/minio:pull>
  gave `"access":[]`; the same for `repository:library/alpine:pull` gave
  `pull`. (*Context*)
- **MinIO's repository**: <https://github.com/minio/minio>: "THIS REPOSITORY
  IS NO LONGER MAINTAINED.", "The MinIO community edition is now distributed
  as source code only.", "We will no longer provide pre-compiled binary
  releases for the community version.", and that it was archived on
  2026-04-25. Its tags, <https://github.com/minio/minio/tags>: the newest is
  `RELEASE.2025-10-15T17-29-55Z` at `9e49d5e`. (*Context*)
- **MinIO's binary archive**:
  <https://dl.min.io/server/minio/release/linux-amd64/archive/> answered 410.
  (*Context*)
- **The Go module proxy**:
  <https://proxy.golang.org/github.com/minio/minio/@v/!r!e!l!e!a!s!e.2025-10-15!t17-29-55!z.info>
  gave the version `v0.0.0-20251015172955-9e49d5e7a648` and the commit
  `9e49d5e7a648f00e26f2246f4dc28e6b07f8c84a`; the `.mod` at that version gave
  `go 1.24.0`, `toolchain go1.24.8`, and no `replace`, `exclude` or `retract`.
  (*Context*, §6)
- **The checksum database**:
  <https://sum.golang.org/lookup/github.com/minio/minio@v0.0.0-20251015172955-9e49d5e7a648>:
  `h1:6TdolSCLSs2nwm8i0PpWDqf9iX2Ty9WQK8wmr7dCnUM=` for the module zip. (§6)
- **The runner image**:
  <https://raw.githubusercontent.com/actions/runner-images/main/images/ubuntu/Ubuntu2404-Readme.md>,
  image version 20261129.29.1: Java `21.0.13+2` at `JAVA_HOME_21_X64`; Go
  1.25.14, 1.26.11 and 1.27.4 cached; curl `8.5.0-2ubuntu10.16`; Bash 5.2.21;
  and no `nfs-common` among the installed packages. (*Context*, Assumption 5)
- **The two actions**: <https://api.github.com/repos/actions/checkout/releases/latest>
  (v7.0.1) and <https://api.github.com/repos/actions/setup-go/releases/latest>
  (v7.1.0); their tag refs
  <https://api.github.com/repos/actions/checkout/git/ref/tags/v7.0.1> and
  <https://api.github.com/repos/actions/setup-go/git/ref/tags/v7.1.0>, each a
  `commit`, at the SHAs in §4; and their `action.yml` at those tags, for the
  inputs `persist-credentials` (default `true`), `go-version`,
  `go-version-file` and `cache` (default `true`). (§4)
- **curl**: <https://curl.se/docs/manpage.html>, `--aws-sigv4
  <provider1[:prvdr2[:reg[:srv]]]>`, "Added in 7.75.0."; and
  <https://curl.se/libcurl/c/CURLOPT_AWS_SIGV4.html>: "For aws:s3, a
  x-amz-content-sha256 header is added to every request if not already
  present." The step sets that header itself, as `UNSIGNED-PAYLOAD`, so it
  does not depend on which curl adds it. (§6)
- **Secondhand, used only as leads**: reports that MinIO withdrew its images
  in October 2025,
  <https://www.gigazine.net/gsc_news/en/20251023-minio-stops-distributing-free-docker-images>
  and <https://www.chainguard.dev/unchained/secure-and-free-minio-chainguard-containers>.
  The registries' own answers above are the evidence.

Fetched on 2026-12-12 for §9, through the same kind of tool:

- **The runner image**, the same page at the same image version: "Kernel Version:
  7.0.0-1020-azure", and neither `nfs-common` nor `netbase` among the packages
  it lists. (Assumptions 13 and 14)
- **The NFS modules**:
  <https://packages.ubuntu.com/noble/amd64/linux-modules-6.8.0-1007-azure/filelist>
  lists `kernel/fs/nfs/nfs.ko.zst` and `kernel/fs/nfs/nfsv3.ko.zst`. The list for
  `linux-modules-7.0.0-1020-azure` did not load. (Assumption 13)
- **`nfs-common`**: <https://packages.ubuntu.com/noble/nfs-common> does not name
  `netbase` among what it depends on, recommends or suggests. (Assumption 14)
- **GitHub-hosted runners**:
  <https://docs.github.com/en/actions/reference/runners/github-hosted-runners>:
  "The Linux and macOS virtual machines both run using passwordless `sudo`."
  (§4)
- **Workflow syntax and expressions**:
  <https://docs.github.com/en/actions/reference/workflows-and-actions/workflow-syntax>,
  of a step's `timeout-minutes`: "The maximum number of minutes to run the step
  before killing the process."; and
  <https://docs.github.com/en/actions/reference/workflows-and-actions/expressions>,
  of `always()`: "Causes the step to always execute, and returns `true`, even
  when canceled." (§9)
- **umount(8)**: <https://man7.org/linux/man-pages/man8/umount.8.html>, of `-f`:
  "Force an unmount (in case of an unreachable NFS system)." and "Note that this
  option does not guarantee that umount command does not hang.", which is why it
  runs under `timeout`; and of `-l`: "Detach the filesystem from the file
  hierarchy now". (§9)

Fetched on 2026-12-25 for §13 and §14, through the same kind of tool:

- **Events that trigger workflows**:
  <https://docs.github.com/en/actions/reference/workflows-and-actions/events-that-trigger-workflows>.
  Of `workflow_run`: "A workflow run is triggered regardless of the conclusion of the
  previous workflow."; "The `requested` activity type does not occur when a workflow is
  re-run.", with nothing said there of `completed`; "You can't use `workflow_run` to chain
  together more than three levels of workflows."; and, of it and of `workflow_dispatch`,
  "This event will only trigger a workflow run if the workflow file exists on the default
  branch." (§13, *Consequences*)
- **The job token**: <https://docs.github.com/en/actions/concepts/security/github_token>:
  "events triggered by the `GITHUB_TOKEN` will not create a new workflow run, with the
  following exceptions:", which are `workflow_dispatch`, `repository_dispatch` and, in a
  state that needs approval, `pull_request`. (§13)
- **Starting a run again**:
  <https://docs.github.com/en/actions/how-tos/manage-workflow-runs/re-run-workflows-and-jobs>:
  a run uses "the same `GITHUB_SHA` (commit SHA) and `GITHUB_REF` (git ref)", "up to 30
  days after its initial run", and "can be re-run a maximum of 50 times". It does not say
  if a cancelled job counts as a failed one. The session has seen
  `gh run rerun <id> --failed` start one. (§13, §14)
- **Permissions of the API**:
  <https://docs.github.com/en/rest/authentication/permissions-required-for-github-apps>:
  `POST …/actions/runs/{run_id}/rerun` needs Actions write, the list of an attempt's jobs
  Actions read, `GET …/check-runs/{check_run_id}/annotations` Checks read, and a new issue
  Issues write. (§4)
- **Workflow syntax**, the page named above, of `permissions`: "If you specify the access
  for any of these permissions, all of those that are not specified are set to `none`."
  (§4)
- **Contexts**:
  <https://docs.github.com/en/actions/reference/workflows-and-actions/contexts>, of
  `github.triggering_actor`: "The username of the user that initiated the workflow run. If
  the workflow run is a re-run, this value may differ from `github.actor`." The REST API's
  run object has the same field:
  <https://docs.github.com/en/rest/actions/workflow-runs>. (Assumption 23)
- **Limits**: <https://docs.github.com/en/actions/reference/limits>: six hours for a job
  on a GitHub-hosted runner, and 1,000 requests an hour for the job token. (Assumption 21)
- **Concurrency**:
  <https://docs.github.com/en/actions/how-tos/write-workflows/choose-when-workflows-run/control-workflow-concurrency>:
  "any existing `pending` job or workflow in the same concurrency group will be canceled",
  by default. (§5)
- **Required checks**:
  <https://docs.github.com/en/pull-requests/collaborating-with-pull-requests/collaborating-on-repositories-with-code-quality-features/troubleshooting-required-status-checks>:
  for a workflow that is skipped, "Associated checks stay in a "Pending" state and block
  merging." A check whose job no longer exists is the same case by inference. (§10)
- **The `gh` commands**: <https://cli.github.com/manual/gh_workflow_run>,
  <https://cli.github.com/manual/gh_run_list> and
  <https://cli.github.com/manual/gh_run_view>, for the flags and fields in §14.
- **Secondhand, one person's test and not GitHub's word**:
  <https://dev.to/amareswer/trigger-a-workflow-from-another-workflow-4-ways-tested-2hbn>,
  of 2026-11-25. A `workflow_run` listener did not start, in two tries, after a run that
  `GITHUB_TOKEN` had dispatched, and did start after the same run started by a person. It
  did not test a run that was started again. (§13)
