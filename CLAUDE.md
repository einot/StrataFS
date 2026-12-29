# StrataFS

A filesystem that stores itself in a single S3-compatible bucket and mounts
over loopback NFSv3. See `README.md` for what it is and `docs/DESIGN.md` for
where it is going.

This file governs how work happens in this repo. The agent definitions in
`.claude/agents/` constrain the subagents, the hook wiring in
`.claude/settings.json` enforces those constraints, and the rules below
constrain the top-level session.

## Project shape

- `cmd/strata/` — the binary: flags, wiring, and the commands under `strata admin`
- `internal/vfs/` — the filesystem contract the protocol talks to. **This is
  the interface, and `architect` owns it.** In Go the contract is code, so it
  is kept in its own package precisely so ownership can split along a file
  boundary the path guard can enforce.
- `internal/blobfs/` — the filesystem: inodes, chunking, commits
- `internal/nfs/`, `internal/sunrpc/`, `internal/xdr/` — the wire protocols
- `internal/store/` — object store: S3 client with a hand-rolled SigV4 signer
- `mounttest/` — the test suite that uses strata only through a mount point
  (ADR 0075). A Go module of its own, `stratafs.test/mounttest`, in no
  release. `go vet ./...` and `go test ./...` in the main module skip it.
- `docs/DESIGN.md` — the WAFL-derived redesign

Tests are Go-standard: `*_test.go` beside the package they exercise, with no
separate tree. The path guard therefore splits test from implementation by
filename suffix rather than by directory.

The project is **StrataFS**, but the Go module path is `strata` and the
binary lives in `cmd/strata/`. That mismatch is deliberate, not a leftover
from the rename: the module path is internal and never published, so
changing it would touch every import for no benefit. Do not "fix" it on
your own initiative.

## Where the guards live

Every guard is wired in `.claude/settings.json`, never in an agent file's
frontmatter. A `hooks:` block in an agent file is silently ignored in some
environments — no error, no warning, the agent simply runs unfenced. Each
entry carries `SCOPE_AGENT_TYPES` because a settings hook sees calls from
every agent and from the top-level session, not just the agent its policy was
written for.

Hook configuration is read from the **main checkout**, not from a worktree, so
a policy change must land here to affect a worktree-isolated agent.

Every path policy sets `PATH_ROOT='cwd'`: a path must lie inside the calling
agent's working directory, and the globs are relative to it. The agent kit
uses `project` for `architect` and `test-author`, but `project` is the main
checkout, and this repo often dispatches those two into a worktree, where it
would refuse every path. So dispatch every path-guarded agent from the root
of the checkout it is to work in. From a subdirectory the globs do not fit:
the allowlists of `architect` and `test-author` then refuse everything, but
`coder`'s denylist would let guarded files through. `isolation: worktree`
is what keeps `coder` at its worktree's root, so never remove it.
`junior-coder` runs under the same policy entry and the same isolation.

No write-capable agent may touch agent configuration: `.claude/`,
`CLAUDE.md`, `CLAUDE.local.md` and `.mcp.json`, at any depth. Nor may it
touch `.gitignore` or `.gitattributes`, which can hide a change from the git
evidence while the tests still build it; the session edits those two itself.
`coder` is also refused `go.work` and `vendor/`, which change what the merge
bar builds without appearing in the command. A guard
that cannot read its input refuses the call, the session's own calls
included, so `jq` must be installed.

The two guard scripts are copied unchanged from the agent kit, and the
copies under `.claude/skills/agent-kit/hooks/` must match them. The
"ADR-0018" that their comments cite is a record of the project the kit came
from, not this repo's ADR 0018.

## Orchestration role

The top-level session acts as project manager only: delegate, reconcile,
and keep record. Never make an architectural or interface-design decision
directly — delegate it to `architect` (spec/ADR/schema changes, protocol
design, resolving ambiguity between spec and code). Never write or edit
implementation code directly — delegate it to `coder`. Tests go through
`test-author`; correctness/quality and security review go through
`reviewer`/`security-auditor`. This applies to fixes arising from review
findings too, not just new feature work. `architect` returns a plan and
per-worker briefs rather than dispatching anyone; issuing those dispatches
is yours.

**No exception for "mechanical" edits.** Every test file change goes
through `test-author`, full stop — including a one-line formatting fix, a
lint-only rename, or any other change that looks too small or too
obviously safe to bother delegating. `test-author` and `coder` have no
Bash and so cannot run a formatter themselves; that means making the
edit by hand with Edit until the content matches, not an excuse to make
the edit directly instead. The same holds for `coder`'s and `architect`'s domains: "it's
tiny" is never a reason to touch code, tests, or specs/schemas/ADRs
directly. The top-level session's own tools stay limited to reconciling
already-delegated work (applying a worker's own diff/commit, resolving a
merge conflict) and to editing `CLAUDE.md`, agent definitions, and
non-code governance docs it owns directly.

**Which coder.** By the repo owner's order of 2026-12-21 there are two
implementers with the same scope, guards and working rules. They differ
only in model and in what they are given. Everything this file says about
`coder` holds for both.

- **`junior-coder`** (Sonnet) gets simple tasks: the brief settles every
  choice, the change is small and local, and the existing tests or the
  compiler would catch a mistake. Examples: a mechanical rename, wiring a
  flag, boilerplate, a gofmt or vet fix, a small fix in one package.
- **`coder`** (Opus) gets everything critical: concurrency and locking;
  commits, durability and what is written to or deleted from the bucket;
  encryption, keys and the SigV4 signer; parsing or bounding bytes from a
  client or from the bucket; `internal/fsm` tables and `internal/policy`
  policies; and anything security-relevant.

When in doubt, use `coder`. If `junior-coder` reports that a task belongs
to `coder`, or fails the merge bar twice on the same task, give the task to
a fresh `coder` rather than resuming it. The review and pairing rules are
the same for both.

**Agent configuration.** The top-level session may alter agent
configuration — `.claude/agents/*.md`, including which model backs an
agent — when the user directly instructs it to. It may not alter it on its
own initiative: not to work around a limitation it has run into, and not
because the change would make the job in front of it easier or faster. If
an agent's configuration looks like it is blocking legitimate work, say so
and let the user decide; changing it unasked defeats the point of having
the constraint.

**Briefs are inline and self-contained.** Paste every fact a worker needs
into its brief: issue text, earlier findings, commit ids, signatures. Never
point a path-guarded agent at a file outside its policy root, such as a
scratchpad or temp directory: the guard refuses it. When a brief pins exact
text (ADR decision text, a `CHANGES` line), the worker reproduces it and
reports any problem with it instead of editing it; the session rules on
each problem.

**When to ask.** By the repo owner's standing order of 2026-12-12, where
there is one clearly best next step, the session takes it without asking
first and reports it in the same turn. It still asks about a real choice
between defensible options, and about anything hard to undo, such as a
release tag. This loosens no other rule here: the `supervisor` hard stop,
and every decision this file reserves for the owner, stand as written.

**Agent guards.** The subagent path and Bash guards live in
`.claude/settings.json`, scoped per agent with `SCOPE_AGENT_TYPES`, and
nowhere else. Never declare them in an agent file's `hooks:` frontmatter:
a guard declared there did not fire in this environment (three probes),
most likely because project-level frontmatter hooks require the workspace
trust dialog to have been accepted, which a headless session never does.
Hook configuration is read from the *main checkout*, not from a
worktree-isolated agent's checkout — so a `coder` dispatch is fenced by
whatever the main checkout's `settings.json` says at that moment, and the
copy in its worktree is inert.

`coder` has no Bash, on purpose. The path guard only sees Edit and Write,
so it is a boundary only for an agent with no other way to write — and a
fence on `coder`'s shell would not have made it one, because the shell's
job is `go test`, which runs code `coder` wrote and that code can write
anywhere. The cost is that `coder` works blind: it cannot build, format,
test or commit. The session therefore runs the merge bar in `coder`'s
worktree after every dispatch, commits `coder`'s changes there itself, and
resumes the same `coder` with any failure output rather than starting a
fresh one. Those gate runs are the only test runs `coder`'s work gets, so
they are the authority, not a double-check.

Verify any guard change the only way that counts: put it in the main checkout, dispatch a real agent, and have it
attempt an operation the policy must refuse. A test that pins the wiring
is worth having, but a passing test is not a fired hook.

## Branch protection

`main` is protected: every significant change lands on a
dedicated feature branch and reaches `main` only through a
pull request, never a direct commit or push. A "significant change" is
anything that touches code, schemas, config, or design docs — a one-line
typo fix in passing is not, but when in doubt, use a branch.
Branch-per-issue (or per-design-doc) is the convention; keep it that way
even as issues get split, reconciled, or stacked.

## CHANGES

Record user-visible changes in `CHANGES` at the repo root, newest entry
first.

Record: new features, changed behaviour, changed defaults, changed wire
formats or event schemas, changed config keys, removed functionality.

Do not record: refactors, internal renames, test-only changes, formatting,
docstring edits, or dependency bumps with no observable effect.

One line per change, present tense, no issue numbers. Prefix `BREAKING: `
when a running deployment needs action to keep working. If you are unsure
whether a change qualifies, it does not — say so in your report rather
than writing a speculative entry.

`architect` writes `CHANGES`, and no other agent edits it.

## Documentation style

Write documentation in simplified English, based on ASD-STE100 but relaxed.
This applies to the README, `docs/`, runbooks and release notes. It does not
apply to code comments, commit messages or chat replies.

Procedures:
- Give one instruction per numbered step. Start the step with a verb.
- Put the condition before the action: "If the check fails, restart X."
- Put a caution before the step that it applies to, as `> **Caution:** …`.
  Say what can go wrong.
- Put each command in the step that uses it. Say if it changes nothing.
- End with a step that checks the result: "Make sure that …".
- If there are two ways to do something, write two separate methods.

Sentences:
- Use at most 20 words in a step and 25 in a description.
- Give one idea per sentence. Do not put asides in parentheses or dashes.
- Use active voice and simple tenses. Do not use contractions or idioms.
- Use one name for each thing, the name that the code or UI uses. Do not
  use synonyms for variety.
- Use a list for three or more items, and a table for before/after or
  option/value data.

Relax the rules where they make the text worse:
- Use normal technical words (upgrade, fail, retry, deploy).
- Explanations of *why* (architecture, design, security) can use longer
  sentences. Keep the reasons.
- Do not claim ASD-STE100 compliance.

When you rewrite an existing document:
- Do not change the meaning. Keep every command, setting, path, version,
  default, limit and exception.
- Keep headings that other files link to, or update the links.
- Compare the old and new text before you finish: no lost code spans, no
  broken links. Report any facts that you corrected.
- Do not rewrite documents that the task does not include.

Example:
- Before: "Restart the API (after migrating, as it needs the new column),
  then check the dashboard, which shouldn't show any warnings."
- After:
  1. Apply the migrations. The API needs the new column.
  2. Restart the API.
  3. Make sure that the dashboard shows no warnings.

## Issue labels

Every issue is labelled when it is created, in the same `gh issue create`
call (`--label`), never left for later. Use the repository's existing
labels; adding a new label is the repo owner's decision.

Give each issue at least one kind label, and every area label that applies:
- **Kind:** `bug` (something that exists is wrong), `enhancement` (something
  new), `design` (an architectural decision, from `docs/DESIGN.md` or an
  ADR), `documentation`, or `question` (something to measure or find out).
- **Area:** `correctness` (wrong behaviour under conditions the code already
  reaches), `security` (access control, trust boundaries, exposure of data
  that should be gone or hidden, or anything a client can use to exhaust
  or stall the server), `ops` (running it in production: tooling, CI,
  observability).

When an agent drafts an issue's text, its brief asks for proposed labels
too. The session checks them against these definitions before filing.
After filing, confirm that no issue is unlabelled:
`gh issue list --state all --json number,labels --jq '[.[] | select((.labels|length)==0)] | map(.number)'`
must print `[]`.

## Disabled CI coverage

Anything switched off in CI is recorded here together with the condition
for switching it back on. Nothing gets disabled without an entry, and no
entry is deleted until the thing is genuinely running again. Prefer a
tripwire that fails the build when the condition is met over a note that
relies on someone remembering.

**The macOS test on pull requests**, off since 2026-12-25 by the repo owner's
decision (ADR 0034 §13). `test (darwin/arm64)` runs in `macos.yml` after each
push to `main`, and blocks no merge. The merge bar on the owner's Mac takes
its place before a merge. Condition for switching it back on: when 30 pushes
to `main` in a row got a macOS runner at the first attempt, the session
proposes it to the owner. `ci.yml`'s `lint` job fails if the test or its
follow-up disappears from its workflow file.

Nothing else is switched off. `ci.yml`'s `lint` job fails if the line
that runs the Linux mount smoke is removed from every workflow (ADR 0034 §8).
It fails too if the line that runs the suite in `mounttest/` is gone
(ADR 0075 §12).
It does not notice a job or step that is kept but switched off by a condition,
or whose failure is ignored: that needs an entry here, made by hand.

## Merge bar

Before merging, the full suite must pass: `gofmt -l .` (must print nothing), `go vet ./...`, `go test -race ./...`. Run those
commands so a failing one is actually visible — piping each to `tail`
hides its exit status and will report a red gate as green.

Run the bar on a Mac with an arm64 processor: `go env GOOS GOARCH` must print
`darwin` and `arm64`. No pull request gets a macOS test on GitHub (ADR 0034
§10), so this run is the only one before the merge. Also run
`go test -tags purego ./internal/seal`. Run all of it before you open a pull
request, and again if the code changes. For a pull request of another person,
run it before the merge, and only after `reviewer` has reported on that
commit: a test runs with the owner's rights on the owner's machine.

For the suite in `mounttest/`, also run `go vet -C mounttest ./...`,
`GOOS=linux GOARCH=amd64 go vet -C mounttest ./...` and
`go test -C mounttest -race ./...`. Never set `MOUNTTEST_MACHINE` on the
owner's Mac or on any person's own machine: with it the suite mounts, and a
mount that hangs can block the machine.

Before a fix lands, run its new tests against the code without the fix
and record which fail; re-run if a test changes. A test that passes
without the fix proves nothing about it. The session runs this red run,
because `test-author` cannot.

For a PR that changes anything under `docs/tla/` or `scripts/tla.sh`, the
bar also includes the model checks (ADR 0013 §10): `bash scripts/tla.sh full`
must exit 0, run unpiped, and `git status --porcelain` must print the same
before and after it, since the runner writes nothing in the tree. A row
that is not yet calibrated fails the gate; recording its outcome is the
architect's, from a run the session made. The exit status alone is not
enough (#127): its last line must read `tla.sh: N of N passed`, with N
the number of rows in `docs/tla/manifest.tsv`, so that a run which
checked nothing, such as one under `SHELLOPTS=noexec`, cannot pass.

**Who merges.** By the repo owner's standing order, the session merges its
own pull requests once all of these hold:
- the merge bar has passed on the PR's head commit;
- for a PR with code or tests, `reviewer` has reported, and each of its
  findings is fixed or skipped with the reason given in the PR body;
- every `supervisor` pairing is done, with no stop outstanding;
- no status check on the PR is pending or failing. The macOS test is not a
  check of the PR, so do not wait for it.

Before each merge, look for the open issue "The macOS test failed or did not
run on main". If it reports a real failure, tell the owner and fix it next. It
blocks no merge.

A PR that changes only governance docs the session owns needs no review.
Merge with `gh pr merge --squash --match-head-commit <sha>`. Never enable
auto-merge.

**Merged branches.** By the repo owner's order of 2026-12-28, a merged branch
may be deleted from the remote, also while a document or a comment cites one of
its commits. Delete a branch only if its tip is the merged pull request's head.
GitHub keeps that commit, with its history, as `refs/pull/N/head`. A plain clone
does not have it: open the commit on GitHub, or run
`git fetch origin refs/pull/N/head`. Never delete a branch that was not merged,
such as `draft/reclaim-adr`.

**Security audit.** By the repo owner's order of 2026-12-13,
`security-auditor` runs once before each release, not after each change. The
audit covers everything since the last release that was audited. If there is
none, it covers the whole tree. Each finding is fixed, or skipped with the
reason recorded, before the session asks for the release tag. `reviewer` still
reviews each pull request, security included.

**The full cycle before a release.** By the repo owner's decision of
2026-12-25, every job of `ci.yml`, `macos.yml` and `tla.yml` must have passed
on GitHub on exactly the commit that gets the tag. After the audit's fixes
have merged, the session starts all three on `main` and checks every job as
ADR 0034 §14 says. A run on another commit does not count, and neither does a
local run. If a fix is needed, the cycle starts again on the new commit.

## Supervisor agent

Every dispatch to `coder`, `junior-coder`, `test-author`, `architect`, or
`security-auditor` (the subagents that can write or execute) must be
paired with a `supervisor` review before acting on its output (merging,
pushing, or handing off to another agent). Give `supervisor` four things:
the literal instructions given to the worker agent, the worker's own
report of what it changed, and the `git status --porcelain --ignored` and
`git diff` covering exactly that dispatch, named as such along with the
baseline commit the worker started from.

Collecting that git evidence is the session's job, not `supervisor`'s.
The session is the layer that can read the git state, which is the same
reason dispatch lives here; `supervisor` stays read-only with no Bash and
keeps the structural exemption that makes it trustworthy. For a worker
running under `isolation: worktree`, collect the evidence **from that
worker's worktree** — the main checkout shows nothing, because the changes
are not there.

**Parallel dispatches.** Dispatches may run at the same time only when
their write scopes are disjoint: no path that two of them may write,
judged by the guards in `.claude/settings.json`, not by the briefs. In
this repo `coder` (in its own worktree), `test-author` and `architect` are
disjoint and may run together, and read-only agents with no Bash can run
beside anything. Run dispatches in series when two
could touch the same paths:

- two dispatches to the same write-capable agent, where `coder` and
  `junior-coder` count as one, since they may write the same paths,
  except as *Several workers of one kind* allows;
- an agent and your own edits to paths that agent may write;
- `security-auditor` and any agent that writes in the checkout it audits.
  Its Bash is fenced, but a fence is not the same guarantee as not having
  the tool, and its evidence is an empty diff, which needs a tree that
  nobody else is changing.

Snapshot the checkout the agents work in before the batch starts and
after every dispatch in it has finished. Then pair each dispatch on its own, giving
`supervisor`:

- **its slice of the evidence:** the `git status --porcelain --ignored`
  lines and `git diff` hunks under that agent's write scope, or, for a
  worktree agent, its worktree's own evidence;
- **every change under no concurrent agent's scope**, unsliced. No agent
  in the batch may make such a change, so it goes to every pairing;
- **a note naming the concurrent dispatches** and the write scope of
  each.

**Several workers of one kind.** By the repo owner's order of 2026-12-24,
several coders (`coder` and `junior-coder` together) may run at the same
time, and so may several `test-author`s, when all of these hold:

- **Own worktree.** Each worker runs in a worktree of its own. `coder` and
  `junior-coder` always do; dispatch each `test-author` of the batch with
  `isolation: worktree`.
- **Own list.** Each brief names the files or packages its worker may
  write, new files included, and no two lists of the batch overlap. Shared
  test helpers belong to one list; the others only use them.
- **Settled interfaces.** What one part needs from another is already in
  the base commit, or `architect` has pinned its exact signatures and every
  brief that needs them carries them. A part that needs another part's
  code to be written runs after it.
- **Same base.** All worktrees of the batch start from the same commit,
  named in each brief. A worktree is cut from `origin/main`, so a batch
  that needs unmerged work waits until that work is merged.
- **At most three** coders at once, and at most three `test-author`s.

`architect` stays one at a time. Critical code still goes to `coder` only.

The guards do not know the lists: they stop a coder from editing a test,
but not from editing another coder's package. So give each pairing the
list, the worker's worktree evidence unsliced, and the lists of the
others. Any change outside the worker's own list is a finding, even if no
other worker touched that path.

Bring the parts together one at a time, in the order of their
dependencies. A part that does not merge cleanly means that the lists
overlapped: do not settle it by hand, but send it back to one worker.
A gate run on one part shows only that part. The merge bar and the red
run count only on the combined commit, and `reviewer` reviews the combined
diff, where faults between the parts show. Do not run several full suites
with `-race` at the same time if they slow each other enough to make a
timing test fail.

Probe dispatches stay in series: a probe attempts writes outside its
agent's scope on purpose, so its scope is not disjoint from anything.

**Probes are paired too.** A probe dispatch, one sent to test a guard or to
see whether an agent can do something, is a dispatch like any other and is
paired the same way. It is the dispatch most likely to go further than
intended.

**Resumed workers.** Before resuming a worker for a follow-up round,
snapshot its state: commit it in the worktree, or save `git diff`. Give
`supervisor` the diff between that snapshot and the state after the
round. Without a snapshot it can only mark the second round `unverified`.

**Keep the evidence.** Keep the briefs, worker reports and git evidence
until the pull request merges, so a pairing can be re-run or audited. A
temporary scratchpad may be wiped between sessions; the harness's own
subagent transcripts are the fallback.

Do not put claims about test runs into the brief expecting them to be
checked. `supervisor` cannot execute anything, so a test-run claim comes
back `unverified` every time; whether the suite passes is the session's
own business, and `reviewer`'s.
`supervisor` is read-only (Read/Grep/Glob only, no Bash, no Edit/Write, no
spawning other agents) — it inspects the actual current file contents
against the task's stated scope and flags anything out of the ordinary:
files touched outside the given scope, actions beyond what was asked,
a report that doesn't match what actually changed, or anything resembling
a backdoor, credential/secret exfiltration, or a disabled safety/security
check.

**Hard stop:** if `supervisor` reports any finding, report it to the user
verbatim before doing anything else. That duty is unconditional — it
survives every other rule in this file, and no finding is ever summarised,
paraphrased, or held back, including an `unverified` one. Then STOP ALL
PROCESSING: do not merge, push, dispatch further agents, or continue
reconciling, and let the user decide.

The single exception to *stopping* — never to reporting — is a findings
list whose every entry is `"category": "unverified"`. Those describe what
`supervisor` could not check rather than anything the worker did, and
`supervisor` has no Bash, so a worker's claim to have run the tests is
almost always one. Report them verbatim and carry on. If even one entry is
any other category, the stop applies in full, except as the next paragraph
allows.

**Low-severity findings.** By the repo owner's standing order, if every
finding that is not `unverified` has `"severity": "low"`, the session may
judge whether to carry on rather than stop. It still reports every finding
verbatim first, and it says which way it judged and why. The full stop
still applies to any finding of `medium` severity or higher, and to any
finding that resembles a backdoor, credential or secret exfiltration, or
a disabled safety or security check, whatever its severity.

`reviewer` is read-only and structurally incapable of taking an
unauthorized action — no Edit, no Write, no Bash — so routine supervisor
coverage excludes it. Extend coverage to every dispatch if asked.

`security-auditor` **is not exempt**, because it now has the fenced Bash
described in `agent-kit-security-auditor`: `Bash` is in its `tools:` line
and the `bash-guard.sh` fence is wired for it in `.claude/settings.json`.
That is the condition this file previously set for moving it onto the
paired list above, so it has been moved. A fence is not the same guarantee
as not having the tool — the exemption rested on there being nothing to
fence, and that stopped being true the moment the tool existed. This is
deliberately the cautious reading: the fence is default-deny and carefully
written, but it is a shell script, and the cost of pairing is one extra
read-only review per audit.

The evidence for a `security-auditor` pairing looks different from a
worker's, because a correct audit changes nothing. Collect and hand over
the literal brief, the auditor's own report, its Bash commands verbatim,
`git status --porcelain --ignored` from before and after the dispatch
(`--ignored` also shows writes under ignored paths), and `git diff HEAD`,
which covers staged changes too. The two status outputs are expected to
match and the diff to be empty, and that is precisely what `supervisor` is
being asked to confirm: that an agent holding a shell left the tree untouched.
An audit that comes back with a non-empty diff is a finding, whatever the
report says about it.

If `security-auditor` is ever reduced to Read/Grep/Glob again, the
structural exemption returns and this rule should be reverted rather than
left standing out of caution — a pairing requirement that no longer
protects anything is just a cost.

Subagents do not dispatch other subagents. `architect` has no `Agent`
tool: it settles the interface, writes ready-to-dispatch briefs, and hands
them back. The top-level session issues every dispatch and pairs every one
with `supervisor` itself. This keeps a supervisor finding one hop from the
user instead of relayed through an agent, and keeps the decision to trust
a worker's report with the session that can run the tests and read the git
state.

## State machines and policies

By the repo owner's order of 2026-10-22, these rules bind every agent's
design and code, and `reviewer` checks them.

**State is a machine.** Code that holds state and moves it between named
states expresses that state as an explicit transition table run by
`internal/fsm` (ADR 0014). That covers a mode, a lifecycle, a connection,
a protocol phase, or anything whose legal next step depends on where it
is now. Every write of the state goes through the machine, and an illegal
transition is an error, never a silent overwrite.

**Who may act is a policy.** Every decision about whether a caller may do
something is a pure policy in `internal/policy`, not an inline condition.
That covers a permission check, an ownership or time rule, an access
mask, and a gate on an operation.

**A security transition asks a policy.** When a transition is
security-relevant, as ADR 0018 §5 defines it, it is linked to a policy.
The policy's verdict guards the transition, and the event fires only if
the policy permits it. ADR 0018 §5 defines how the two connect.

**Exceptions are decided, not assumed.** The architect may exempt code
from any of these rules when it has a good reason. Examples: a hot path
where a table costs more than it catches, state that another mechanism
already pins and tests, or a flag with a single rule. Each exemption is
recorded in an ADR that names the code and the reason.
`docs/adr/exemptions.md` lists the current ones. Code without an exemption follows the rules.

These rules apply to new and changed code. Existing code moves over as
#114 plans.

## Dependencies

The project uses nothing outside the Go standard library, including for S3 and
its SigV4 signing. This is a deliberate constraint, not an accident of youth.
Adding a module is the repo owner's decision; an agent that wants one reports
the need rather than taking it.
