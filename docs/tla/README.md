# docs/tla

The TLA+ specifications of the protocols that decide this filesystem's data
integrity, and the configurations TLC checks them with.
[ADR 0013](../adr/0013-data-integrity-protocols-are-specified-in-tla.md)
decides what is specified, how, and how the specs stay tied to the Go code.
This file says what the directory holds, how to read it and how to run it.

## What is here now

- **`CommitProtocol.tla`**: how a mount reads the root pointer, commits,
  settles a root pointer in doubt, prunes snapshots and diverges, against
  other mounts, failing store calls and crashes (ADR 0013 §1, item 1). It is
  checked against `5ec6b73`, coder's commit for ADR 0060, for eight rows: the
  ones that name `FS.seal`, `FS.encodeSealed` and `FS.initEmpty`, and the
  five that name `FS.syncCommit`; against `56f0079`, coder's commit for ADR
  0053 and ADR 0054, for
  eighteen rows: the eleven that name `S3.GetWithETag`, `S3.Put` and
  `S3.PutIfMatch`, and the seven that name `errorFor`, whose rows rest on
  `S3.do`, which that commit changed and no row names; against `976540b`,
  the commit for ADR 0051, for thirty-five rows:
  the thirty-three that name a function that commit changed or adds,
  `FS.loadOrInit`, `decodeSnapshot`, `decodeSnapshotWithin`,
  `FS.commitSealed`, `FS.resolveRoot`, `prunable` and `Local.GetWithETag`,
  and the two that name `FS.pruneSnapshots`, whose rows rest on `S3.List`,
  which that commit changed and no row names; against `b9a0685`, the commit for ADR 0046, for the three rows that
  name the functions that commit took out of `FS.loadOrInit`,
  `decodeRootPointer`, `checkSnapshotKey` and `checkSnapshotBytes`; against
  `7e1f2b9`, coder's commit for ADR 0038, for the four rows that name
  `classifyRoot`, which that commit changed; against
  `eaad27e`, coder's commit for ADR 0033, for every other row that
  names a function that commit changed or adds, and every other row whose
  locks name `Close`; against `0863080` for the six rows that name
  `FS.putChunk`, which ADR 0040 changed (`c471ff6`), `FS.SetAttr`,
  `FS.bufferWrite` and `FS.truncate`, which ADR 0041 changed (`a78089a`),
  `FS.createEntry`, which ADR 0041 and ADR 0047 (`854ca07`) changed, and
  `FS.Rename`, which ADR 0047 changed; the rest were read against `4bc9378`,
  coder's commit for ADR 0032's second check of a write's permission
  (ADR 0060 §7; ADR 0053 §7; ADR 0054 §8; ADR 0051 §8; ADR 0050 §7; ADR 0046 §7; ADR 0039 §7;
  ADR 0038 §11; ADR 0037 §6;
  ADR 0033, its `Revised` line;
  ADR 0023 Assumption 23; ADR 0024 §5, Assumption 29; ADR 0014 Assumption 49;
  ADR 0026 §9, Assumption 25; ADR 0027 §11, Assumption 25; ADR 0028 §9,
  Assumption 19; ADR 0029 §10, Assumption 24; ADR 0030 §10,
  Assumption 14; ADR 0031 §10, Assumption 19; ADR 0032 §9,
  Assumption 16).
- **Its 48 configurations**, `CommitProtocol.cfg` and `CommitProtocol_*.cfg`:
  thirty-two MustHold and sixteen MustFail. Every MustFail one removes a
  fix the code has, one of them,
  `CommitProtocol_UnconditionalTwoWriters`, stating besides what ADR 0021's
  opt-in gives up; none shows an open defect. Thirteen of the MustHold ones
  showed a defect until its fix flipped them, eight #88 (ADR 0019), one #89
  (ADR 0020), one #91 (ADR 0021) and three #5 (ADR 0022), and keep the two
  invariants they had (*MustHold and MustFail*); one more,
  `CommitProtocol_SwapNoETag`, was written MustHold with ADR 0022's fix for
  #103 in it, since one ADR showed and closed that defect, and
  `CommitProtocol_NoRootProbeNoETag` shows the defect without it. Four,
  `CommitProtocol_Unlocked` and its three siblings, were written MustHold
  with ADR 0023's two members, `UnlockedCommit` and `ClearIfUnchanged`, for
  #43, which is a latency and not a defect any property shows; and
  `CommitProtocol_NoClearIfUnchanged` removes the guard and shows the change
  it would lose (the module's J21). Two more, `CommitProtocol_LostRoot`
  and `CommitProtocol_InitRaceOnlyEmpty`, were written MustHold with
  ADR 0039's member `InitOnlyEmpty` in them, the first as #79's
  configuration, since one ADR shows and closes that defect, and
  `CommitProtocol_NoInitOnlyEmpty` removes the member and shows the lost
  filesystem's snapshot deleted (the module's J26). Those three rows were
  calibrated from the session's runs of 2026-12-09, at tier smoke, since
  the largest, `CommitProtocol_InitRaceOnlyEmpty`, finds 628 distinct
  states (ADR 0039 §7). Each
  opens with a comment giving its expectation, its issue or the fix it
  removes, and the source of each `Fixes` member. One,
  `CommitProtocol_PruneTwoWriters`, also sets a state constraint,
  `PassApartFromOwnCommits`, for the reason its comment and the module's
  Assumption J15 give, and `CommitProtocol_PruneOverlapTwoWriters` is its
  twin without one (*Configuration files*).
- **`NfsDurability.tla`**: two slices of the module ADR 0013 §1 names, which
  the owner's decision of 2026-12-06 put second (ADR 0013's `Revised` line of
  that date). Since 2026-12-29 its rows follow the mount of format 3 (part K9f
  of ADR 0069). It is checked against `1b0cfcd` and the code of part K9e of
  ADR 0069 on top of it, for the rows of `cmd/strata`, `internal/bucketfs`,
  `internal/change` and `internal/point`; against `e94beb9`, coder's commit for
  ADR 0058, for the six rows that name `Server.serveConn`; against `5967457`,
  coder's commit for ADR 0056, for the two rows that name `Server.admit`; and
  against `a78089a` for the rows that name `Server.Shutdown`.
  - The shutdown slice: what a clean shutdown does to the calls strata is
    serving and to the commits around them, for #82. It was written against
    `37be4f6`, the code before the fix, and checked against `eaad27e`,
    coder's commit for ADR 0033, the lifecycle ADR, whose fix six of the
    `Fixes` members are (`docs/vocabulary.md`, V5). Its eleven rows were
    calibrated from the session's runs of 2026-12-06, every one at tier
    smoke, since the largest, `NfsDurability_TwoConns`, finds 32,652 distinct
    states in about a second; the four that named #82 flip with the fix, and
    are calibrated again (*MustHold and MustFail*).
  - The slice for the synchronous procedures, for #83, by ADR 0042: the
    property `SyncOpsDurable`, and the member `CommitBeforeReply`, with which
    it holds. The mount of format 2 had no such member, a gap that ADR 0042
    accepted until the redesign. The mount of format 3 has it, unless
    `--async-namespace` is given (ADR 0068 §6). The slice adds
    no variable and no action, so the eleven rows above keep their outcomes
    and their states: the session ran them before and after it, and each had
    the same exit status, generated count and distinct-state count. Its first
    two rows were calibrated from the session's runs of 2026-12-12:
    `NfsDurability_AnsweredBeforeCommit` failed by `Admit`, `Apply`, `Reply`,
    and `NfsDurability_CommitBeforeReply` finds 540 distinct states. The first
    has flipped since, and `NfsDurability_NoCommitBeforeReply` is new. Both
    rows were calibrated from the session's runs of 2026-12-30, for part K9f of
    ADR 0069. `NfsDurability_AnsweredBeforeCommit` now holds, with 540 distinct
    states. `NfsDurability_NoCommitBeforeReply` fails by `Admit`, `Apply`,
    `Reply`, as the other one did before it flipped.
- **Its 14 configurations**, `NfsDurability.cfg` and `NfsDurability_*.cfg`:
  eight MustHold and six MustFail. `NfsDurability` and
  `NfsDurability_TwoConns` hold ADR 0033's whole fix and list every property
  of the shutdown slice.
  Four, `NfsDurability_AnsweredAfterFinal`, `NfsDurability_LateDispatch`,
  `NfsDurability_CancelledCall` and `NfsDurability_CommitAfterFinal`, showed
  #82 with no member, each by one of its four properties, and flipped to
  MustHold with all six when ADR 0033's code landed, keeping their two
  invariants. Five remove one member each from `NfsDurability`.
  `OneFinalCommit` has none, for the reason the module's J7 gives.
  `NfsDurability_AnsweredBeforeCommit` showed #83's gap, and flipped to
  MustHold when strata began to mount format 3 alone, with `CommitBeforeReply`
  added. It keeps its two invariants. `NfsDurability_NoCommitBeforeReply`
  removes the member, and shows what `--async-namespace` gives up.
  `NfsDurability_CommitBeforeReply` has the member and lists every
  property of the module. Its comment says that no code has the member yet.
  It is from before the code, and stays, as those of `FsinfoSwap` do.
- **`FsinfoSwap.tla`**: how `fsinfo`, the one mutable object of format 3, is
  created, swapped, settled after a doubt and read again (ADR 0067 §11). It
  came before its code, `internal/volume`, and is checked against `615b79d`.
  Its eight `Fixes` members are rules of ADR 0067, and the code has all of
  them. `docs/vocabulary.md`, V15, says where the code of each is. The eighth,
  `RefuseReservation`, came with the reservation of a write cache (ADR 0074),
  as did the member `Reserve` of `Faults`. A write without a reply stays under
  way there, and can take effect at any later step. `Init` and four of its
  actions have no Go symbol, and so no row in `trace.tsv`:
  - `Init`: the bucket and the mounts before the first step.
  - `Crash`: the process ends, at any point.
  - `Land`: the store applies a write that strata no longer waits for.
  - `Restore` and `Remove`: somebody outside strata changes the bucket.

  No code raises the level or takes a reservation yet. So the code performs
  `SwapOK`, `SwapReplyLost`, `SwapRefused` and `SwapLate` only without either.
- **Its 18 configurations**, `FsinfoSwap.cfg` and `FsinfoSwap_*.cfg`: nine
  MustHold and nine MustFail. Each MustHold one lists every property that the
  module had when it was written, so only `FsinfoSwap_Reserve` lists
  `ReservedIsRefused` (*Configuration files*). Each MustFail one removes one
  rule, and every property has at least one that is there to violate it. The
  rows of the first 16 were calibrated from the session's runs of 2026-12-24,
  and those of `FsinfoSwap_Reserve` and `FsinfoSwap_NoRefuseReservation` from
  its run of 2026-12-27. Every one is at tier smoke, since the largest,
  `FsinfoSwap_Reserve`, finds 60,042 distinct states in a few seconds. What
  each configuration reaches and what it cannot show are in its opening
  comment. The comments of the first eight MustHold ones say that no code has
  the rules yet. They are from before the code, and stay, since a
  configuration on `main` changes only by a flip (*MustHold and MustFail*):

  | MustHold configuration | Who is in it | What can go wrong |
  |---|---|---|
  | `FsinfoSwap` | two writable mounts, two attempts each | lost replies, late writes, old copies |
  | `FsinfoSwap_Raise` | the same, one of them of a newer release | lost replies, late writes, also for a raise of the level |
  | `FsinfoSwap_Create` | two creations, one with `--resume`, and a writable mount | lost replies, late writes, old copies, failed reads, a removal |
  | `FsinfoSwap_Restart` | one writable mount of the newer release in three runs | crashes, lost replies, late writes, old copies |
  | `FsinfoSwap_Restore` | two writable mounts, one of them newer; the ETag follows the bytes | lost replies, late writes, old copies, a restore or a removal |
  | `FsinfoSwap_RestoreFresh` | the same; each write has another ETag | lost replies, late writes, a restore or a removal |
  | `FsinfoSwap_LateRestore` | one writable mount, three attempts | lost replies, late writes, a restore or a removal |
  | `FsinfoSwap_Reader` | a read-only mount and a newer writable mount, two runs each | crashes, lost replies, old copies, a restore or a removal |
  | `FsinfoSwap_Reserve` | two writable mounts, two attempts each; the newer one can take a reservation and raise the level | lost replies, late writes, old copies |

- **`ConsistencyPoint.tla`**: how a call gets the old blocks that its change
  needs, how a consistency point stores all changes up to one moment, and what
  is known after a failure (ADR 0068 §11). It came before its code,
  `internal/change` and `internal/point`. It is checked against `9fba2b6` and
  the code of part P6c of ADR 0068 on top of it. Two of its actions have no Go
  symbol, and so no row in `trace.tsv`: `Lose` and `Crash`. Its nine `Fixes`
  members are rules of the design: seven of ADR 0068 §3, one of its §4, and one
  of ADR 0065 §6 and §16. The code has all of them, and `docs/vocabulary.md`,
  V18, says where. It meets `FsinfoSwap.tla` by argument only, as its header
  says.
- **Its 24 configurations**, `ConsistencyPoint.cfg` and
  `ConsistencyPoint_*.cfg`: ten MustHold and fourteen MustFail. Each MustHold
  one lists every property of the module. Each `Fixes` member has at least one
  MustFail configuration that removes it, and each property has at least one
  that is there to violate it. Their rows were calibrated from the session's
  runs of 2026-12-28. Two are at tier full for their size. With one worker,
  `ConsistencyPoint_SealCrash` took 90 seconds and
  `ConsistencyPoint_ReuseFailed` 28. The others are at tier smoke, since each
  took a few seconds at most. Five still larger ones, which are not here, found
  no violation in about 21 million distinct states, but did not finish. The
  comment of `ConsistencyPoint.cfg` says that no code has the rules yet. It is
  from before the code, and stays, as those of `FsinfoSwap` do. The MustHold
  ones:

  | MustHold configuration | The calls | What can go wrong | Distinct states |
  |---|---|---|---|
  | `ConsistencyPoint` | two removals in two leaves | one lost block | 3,751 |
  | `ConsistencyPoint_Seal` | a change of attributes, a removal, and a creation of the same name | nothing; a seal comes between the end of a point and the letting go | 1,754 |
  | `ConsistencyPoint_Lost` | a removal and a creation | two lost blocks, failed uploads | 13,029 |
  | `ConsistencyPoint_Failed` | a move and a removal | failed uploads and swaps, late writes | 1,647 |
  | `ConsistencyPoint_Doubt` | a removal, and a creation of the same name | swaps in doubt, late writes, the doubt of an idle mount | 542 |
  | `ConsistencyPoint_Crash` | a change of attributes and a move | a crash, swaps in doubt, late writes | 1,761 |
  | `ConsistencyPoint_Reuse` | a creation, a removal, and a second creation of the same name | swaps in doubt, late writes | 10,955 |
  | `ConsistencyPoint_CrashReuse` | two creations of one name | a crash, swaps in doubt, late writes of an earlier process that name the same number | 1,153 |
  | `ConsistencyPoint_SealCrash` | those of `ConsistencyPoint_Seal`, and a second removal | a crash, failed swaps, swaps in doubt, late writes | 576,159 |
  | `ConsistencyPoint_ReuseFailed` | those of `ConsistencyPoint_Reuse`, and a move to the same name | failed uploads and swaps, swaps in doubt, late writes | 180,847 |

- **`TreeData.tla`**: the data of one file of three slots and its mode, in the
  live set, the sealed set and the stored root (ADR 0068 §1, §11). It came
  before its code, `internal/change` and `internal/point`. It is checked
  against `9fba2b6` and the code of part P6c of ADR 0068 on top of it. The
  module takes the contracts of `Splice` and `ReadAt` of `internal/tree` as
  given. Three of its actions have no Go symbol, and so no row in `trace.tsv`:
  `TakeOld`, `Land` and `Crash`. The row of `UseView` came on 2026-12-29, with
  the reads of `internal/bucketfs`. It was checked against `3b5fbfd`.
  Its eight `Fixes` members are rules of ADR 0068 §1. The code has all of them,
  and `docs/vocabulary.md`, V19, says where. The header of the module lists the
  rules that no configuration shows to be needed.
- **Its 16 configurations**, `TreeData.cfg` and `TreeData_*.cfg`: five MustHold
  and eleven MustFail. Each MustHold one lists every property of the module.
  Each `Fixes` member has at least one MustFail configuration that removes it,
  and each property has at least one that is there to violate it. Their rows
  were calibrated from the session's runs of 2026-12-28. Two are at tier full
  for their size. With one worker, `TreeData` took 29 seconds and
  `TreeData_Doubt` 27. The others are at tier smoke, since each took 12 seconds
  at most. Four larger ones, which are not here, found no violation. They
  finished, with about 8.7 million distinct states together, and the largest
  had 5,057,458. The MustHold ones:

  | MustHold configuration | The steps | What is open or can go wrong | Distinct states |
  |---|---|---|---|
  | `TreeData` | writes, truncates and a chmod | a view; points that fail | 314,773 |
  | `TreeData_Copy` | writes to one chunk, a truncate and a chmod | a write that has its copy; points that fail | 127,521 |
  | `TreeData_Cut` | truncates, and writes at and behind the end | a view, and a write that has its copy; points that fail | 78,672 |
  | `TreeData_Doubt` | writes, a truncate and a chmod | swaps in doubt, late writes, a crash | 339,931 |
  | `TreeData_Create` | the creation of the file, writes, a truncate and a chmod | points that fail, swaps in doubt, late writes, a crash | 108,306 |

- **The three tables** (*Tables*): `trace.tsv`, `manifest.tsv` and
  `tools.tsv`. A row of `manifest.tsv` whose `exit` and `log` are `-` is not
  calibrated yet (*Running*).
- **The runner**, `scripts/tla.sh`, outside this directory (*Running*).
- **The tripwire**, `internal/tlatrace/trace_test.go`, outside it too
  (*Tripwire*).

## What will be here

- **More modules and slices**, in the order ADR 0013 §1 sets, as the
  owner's decision of 2026-12-06 amended it (ADR 0013's `Revised` line of
  that date):
  - unscheduled by that decision, the rest ADR 0013 §1 lists for
    `NfsDurability.tla`: the write verifier and unstable writes against
    `COMMIT` (#44);
  - after the first release, `FileData.tla`: one file's bytes through
    writes, truncates, reads, flushes and commits (ADR 0005, ADR 0006,
    ADR 0012), for one mount, with no prune goroutine and no removal of the
    file;
  - after the first release, `Budget.tla`: ADR 0003's write budget,
    specified for availability: its wait (§4), and its accounting (§2), with
    a file removed under it.

  One module of the redesign follows, before its code: the sweeper
  (`docs/DESIGN.md` §8). Every module is plain TLA+ in ASCII, with no
  PlusCal, and extends only `Naturals`, `FiniteSets`, `Sequences` and `TLC`
  (ADR 0013 §3).
- **Their configurations, and their rows** in the three tables.

## Reading a module

Each module opens with a header comment that states:

- its **scope**: what it models, and what it leaves out;
- **`Checked against`**, followed by a commit: the commit at which the module's
  trace was last checked against the Go code. A module that comes before its
  code says so there;
- one **`Revised:`** line per revision, dated, saying what moved and why, as an
  ADR's do;
- its **reductions**, which argue, as ADR 0013 §4 asks, why one action may
  stand for a run of Go steps, and its **assumptions**: the judgement calls
  the model rests on, which no requirement made.

`CommitProtocol.tla` has fifteen `Revised:` lines: for ADR 0019's fix of #88,
for ADR 0020's fix of #89, two for ADR 0021's fix of #91, the second from
its review, one for ADR 0014 §7's conversion of the mount mode, one for
ADR 0022's fix of #5 and #103, the root-pointer knowledge machine and its
probe, one for ADR 0023's fix of #43, the commit's store calls off the
lock and the guard on the dirty flag, one for ADR 0038's fix of #31,
the digest in a snapshot's key and the checks at load, which changed
comments only, two for ADR 0039's fix of #79, which creates a
filesystem only in an empty bucket, the second from its review, and one each
for ADR 0046, ADR 0050, ADR 0051, ADR 0053 with ADR 0054, and ADR 0060, which
changed comments only.
`NfsDurability.tla` has eleven:

- one for ADR 0033's code, which six of its members describe;
- one for ADR 0042's slice for the synchronous procedures;
- two each for ADR 0056 and ADR 0058, one for the ways a connection can close
  and one for the trace pass at coder's commit;
- one each for the trace passes at the commits for ADR 0046, ADR 0055,
  ADR 0059 and ADR 0060;
- one for the mount of format 3, which moved most rows of the trace to other
  code, flipped one configuration and brought one.

All but the first two and the last changed comments only.
`FsinfoSwap.tla` has four: one for the reservation of ADR 0074, and three for
trace passes, which changed comments only: the first one, the one at part C1 of
ADR 0073, and the one at part F2 of ADR 0067.
`ConsistencyPoint.tla` and `TreeData.tla` have one each, for the first trace
pass, which changed comments only.
In the first two modules, each action's comment names the Go symbols that
`trace.tsv` gives it. In the other three only `trace.tsv` names them.

Every module declares the constant `Fixes`, the set of fixes a configuration
includes, and its actions consult it, so one module describes the code with
and without each fix (ADR 0013 §7).

A spec is a model. `docs/DESIGN.md` outranks the ADRs, and the ADRs outrank
the specs; where a spec disagrees with either, the disagreement is a bug in one
of them (ADR 0013 §6). A spec shows nothing about the Go code on its own, and
nothing past its bounds: the link to the code is `trace.tsv`, and review
checks it (ADR 0013 §11).

A Go function that performs an action says so on a line of its own in its doc
comment, apart from its `Spec:` line, for example:

```go
// TLA+: docs/tla/CommitProtocol.tla PutSnapshot, SwapOK
```

## MustHold and MustFail

- **MustHold**: TLC checks the configuration and finds no violation.
- **MustFail**: the configuration checks `TypeOK` and one other property, and
  TLC must report that property violated. Every other outcome fails the gate:
  no violation, a violation of `TypeOK` or of anything else, or an error.
  A MustFail configuration either removes, from `Fixes`, a fix the code has,
  which shows that the fix is needed, or names an open defect's issue, which
  shows the defect in the model. A defect an ADR accepts and documents is
  open in this sense, as #83 was in `NfsDurability_AnsweredBeforeCommit`
  until 2026-12-29 (ADR 0042 §5). No configuration shows an open defect now.

When a fix lands, its defect's configuration flips to MustHold, with the fix
added to its `Fixes`, and a MustFail configuration that removes the fix is
added. Configurations are never deleted or renamed, and the flip is the only
change an existing one takes, where existing means merged to `main`: one on
a branch not yet merged may still be changed there before merge,
recalibrated and re-recorded (ADR 0013 §7). A defect that several
configurations show flips them all, and *Configuration files* sets the one
case the runner enforces.

## Configuration files

TLC reads a configuration with the TLA+ token manager, as a stream of
tokens, and the names after a keyword such as `CONSTRAINT` run to the next
keyword (*Sources*). So line breaks mean nothing to TLC, and a keyword could
stand inside another line. The runner therefore reads every `.cfg` that a
row names in this narrower layout, and refuses one that breaks it before TLC
runs (*Running*):

- ASCII printable characters only, with no tab. Every line ends in LF, the
  last one included.
- A line that begins `\*` is a comment, which TLC ignores too (*Sources*). No
  other line holds a backslash or `(*`.
- Every other line is a heading, at the start of the line, or an entry, which
  is two spaces and then the entry's text and belongs to the heading above
  it. The headings are exactly `SPECIFICATION <name>`, `CONSTANTS`,
  `CONSTRAINT`, `INVARIANTS`, `CHECK_DEADLOCK TRUE` and
  `CHECK_DEADLOCK FALSE`. A file has `SPECIFICATION` and `INVARIANTS` once
  each, and each of the other three keywords at most once. Only
  `CONSTANTS`, `CONSTRAINT` and `INVARIANTS` take entries.
- An entry under `CONSTANTS` is `<name> = <value>`; under `CONSTRAINT` or
  `INVARIANTS`, a name alone. No name appears twice under one heading.
- A name matches `^[A-Za-z][A-Za-z0-9_]*$`, and is not made of capital
  letters and underscores alone, that is, it does not match `^[A-Z_]+$`.
  That holds for `SPECIFICATION`'s name, every name under `CONSTANTS`, and
  every entry under `CONSTRAINT` and `INVARIANTS`.
- A value is a natural number in digits, a string of letters and digits in
  double quotes, or a set: `{}`, or `{`, then such numbers or strings
  separated by `, `, then `}`.

The rule on capitals keeps a keyword out of every place a name stands. TLC
1.7.4 has eighteen configuration keywords: `CONSTANT`, `CONSTANTS`,
`CONSTRAINT`, `CONSTRAINTS`, `ACTION_CONSTRAINT`, `ACTION_CONSTRAINTS`,
`INVARIANT`, `INVARIANTS`, `INIT`, `NEXT`, `VIEW`, `SYMMETRY`,
`SPECIFICATION`, `PROPERTY`, `PROPERTIES`, `TYPE`, `TYPE_CONSTRAINT` and
`CHECK_DEADLOCK` (*Sources*). Each is capital letters and underscores alone,
so an entry `CONSTRAINT` under `INVARIANTS`, which TLC would read as a
keyword and so as the start of a constraint, is refused. The runner refuses the shape rather than this list,
so that a keyword a later TLC adds the same way is refused too. The cost is
that a name such as `N` must be spelt otherwise. A name such as `I1` or `G1`,
which `docs/vocabulary.md` reserves, holds a digit and stands.

Three rules tie the configurations to `manifest.tsv`, and the runner enforces
all three:

- **A MustFail configuration** has exactly two entries under `INVARIANTS`:
  `TypeOK` and its row's `property`, in either order (ADR 0013 §7).
- **A MustHold configuration** has `TypeOK` and at least one other entry
  under `INVARIANTS`, so that none can pass by checking nothing but types.
  The runner asks no more, because a defect's configuration keeps its two
  invariants when it flips, and the flip may change nothing else (ADR 0013
  §7). A configuration written as MustHold lists every property its module
  defines at that time, as every one here does; review holds it to that, since the runner
  cannot tell the two kinds apart. A property added later is listed by the
  configurations written with or after its ADR, and not by those already on
  `main`, which are append-only (ADR 0013 §7): `DirtyUntilCommitted`, which
  ADR 0023 added, is listed by `CommitProtocol_Unlocked` and its three
  siblings, and holds in every older configuration, where the member it
  guards is absent (the module's J22). `SyncOpsDurable`, which ADR 0042
  added, is listed by that ADR's two configurations and by
  `NfsDurability_NoCommitBeforeReply`. It would fail in every older one of
  `NfsDurability`'s but `NfsDurability_CancelledCall`, since none has
  `CommitBeforeReply`. That one has a single call, which commits by itself.
  `ReservedIsRefused`, which ADR 0067 got with ADR 0074, is listed by
  `FsinfoSwap_Reserve` alone among the MustHold ones. It holds in every older
  one, where nobody takes a reservation (the module's J16).
- **A MustHold configuration with a state constraint has a twin.** A
  constraint stops TLC taking a step from a state that breaks it
  (*Sources*), so it narrows what a configuration checks inside its bounds,
  which ADR 0013 §11 does not count among them. So a MustHold configuration
  that has a `CONSTRAINT` heading needs another MustHold configuration of the
  same module whose lines, comments aside, are its own lines with the
  `CONSTRAINT` heading and its entries taken out, in the same order. That
  compares the specification, the constants, the invariants and the deadlock
  check at once. `CommitProtocol_PruneTwoWriters` and
  `CommitProtocol_PruneOverlapTwoWriters` flipped together with ADR 0019,
  `PruneBelowCurrent` added to both, as this rule requires; the runner checks
  the pair on every run.

## Counterexamples

A defect's counterexample becomes its Go regression test, which test-author
writes from the trace and the spec, never from the code. TLC writes nothing in
this directory or anywhere else in the tree, and test-author's read guard
refuses every path outside the tree it works in, so test-author cannot read
the trace where TLC left it. The session gets a counterexample with
`bash scripts/tla.sh show <config>`, which prints TLC's whole output, the
trace included, and pastes the trace into test-author's brief (ADR 0013 §8,
§9).

## Names

Every state, event, action, predicate, variable, property and `Fixes` member
in these modules is named in [`docs/vocabulary.md`](../vocabulary.md), which
also gives the Go constants and fields that share each name. A name that is
not there yet goes there first, by the rules ADR 0013 §5 sets.

## Running

TLC runs where the session runs it, since no agent that writes these files
has a shell (ADR 0013 §9). `bash scripts/tla.sh full` gates every PR that
changes this directory (ADR 0013 §10). CI also runs it, as the check
`tlc full`, on every change to `docs/tla/`, `scripts/tla.sh` or
`.github/workflows/tla.yml` (ADR 0034 §7); the session's own run remains the
merge bar.

```sh
bash scripts/tla.sh full            # every row of manifest.tsv: the gate
bash scripts/tla.sh smoke           # only the rows whose tier is smoke
bash scripts/tla.sh tools           # only the checks of the tools
bash scripts/tla.sh show <config>   # one configuration, with TLC's whole output
```

**Prerequisites.**

- `bash` 3.2 or later, `find`, and `shasum`, or else `sha256sum` and
  `sha1sum`, for the digests.
- The jar and the Java runtime that `tools.tsv` pins. `$TLA2TOOLS_JAR` names
  the jar and `$TLA_JAVA` the `java` binary; each one that is unset defaults
  to its row's `default`. The runtime installed under
  `$HOME/.local/share/tla/` is not on `PATH`, which is why `$TLA_JAVA`
  exists.
- The `java` row names the archive built for the machine the session runs
  on, an Apple Silicon Mac: Temurin's build for aarch64 macOS (ADR 0013,
  *The runtime since 2026-11-22*). The runner checks the `java` it starts
  and never the archive (step 4 below), so whoever installs the runtime
  checks the archive's size and SHA-256 against the row before unpacking it.
  A `java` the machine cannot execute fails the version probe, and the run
  with it. On another machine a Java 11 or later built for it passes, at
  the row's `default` or named by `$TLA_JAVA`. ADR 0013 records the x64
  macOS archive of the same release, which unpacked to the directory the
  `default` names.
- Nothing is downloaded. A tool that is missing fails the run.

**What the runner checks and runs, in order.** `<root>` is the repository the
script sits in, found from the script's own path, and `<tmp>` the one
temporary directory a run writes in. Every refusal below exits with status 1
before TLC runs.

1. **Its environment, first, in every mode.** It sets `LC_ALL=C` and unsets
   `CDPATH`. It unsets every variable through which the caller's environment
   could change what `java`, the JVM or a helper does without changing which
   program runs: `JAVA_TOOL_OPTIONS`, `_JAVA_OPTIONS`, `JDK_JAVA_OPTIONS`,
   `CLASSPATH`, every variable whose name begins `DYLD_` or `LD_`,
   `BASH_ENV`, `PERL5OPT`, `PERL5LIB` and `PERLLIB`. It unsets `GLOBIGNORE`,
   turns globbing on, and turns `nullglob`, `failglob`, `dotglob`,
   `nocaseglob`, `nocasematch` and `extglob` off, so that `docs/tla/*.cfg`
   matches exactly the files there and every comparison is exact unless the
   runner itself asks otherwise.
2. **Its paths.** `docs/tla` must resolve, by `pwd -P`, to
   `<root>/docs/tla`; nothing under `docs/tla` may be a symbolic link; and
   every file the runner reads there must be a regular file. A name the
   runner prints from the directory itself, such as a link `find` reports or
   a `.cfg` with no row, has every character that is not printable ASCII
   shown as `?`.
3. **The temporary directory.** `mktemp -d` makes `<tmp>` under `$TMPDIR`,
   or else `/tmp`. The runner refuses, both before `mktemp` and after it, a
   directory that lies inside a guard: `<root>`, or any directory above
   `<root>` that holds an entry named `.git`, a dangling symbolic link of
   that name included, such as the main checkout that holds a linked
   worktree. It finds the guards by walking up from `<root>`, and runs no git
   command.
   - A directory lies inside a guard when it, or any directory on its path
     up to `/`, is the guard itself by device and inode, as bash's
     `test -ef` compares them. So a path that reaches a guard by another
     spelling is caught: a firmlink such as macOS's `/System/Volumes/Data`,
     a bind mount of a guard or of a directory above one, or a change of
     case. The runner also refuses, as it did before, a path that begins
     with a guard's path, ignoring case.
   - If it cannot examine a directory on either path, it refuses the run.
   - It also refuses a `<tmp>` whose path holds `:`.
   - Its limits:
     - a linked worktree that git placed outside its main checkout does not
       guard that checkout, since only git knows of it;
     - a bind mount of a directory inside a guard is not caught, since no
       directory on the mount's own path is the guard;
     - a network or FUSE mount of the tree, such as NFS, SMB or bindfs,
       reports another device, so it is not caught either.

     Each needs the caller both to have made such a worktree or mount and
     to choose a `$TMPDIR` that relies on it.
4. **The tools**, before TLC runs:
   - `tools.tsv` keeps the layout in *Tables*, which allows exactly two
     rows;
   - the jar, from `$TLA2TOOLS_JAR` or else its `default`, must be an
     absolute path, with no `:` in it, to a regular file. The runner copies
     it to `<tmp>/tla2tools.jar`, and the copy's size, SHA-256 and SHA-1
     must equal its row's `bytes`, `sha256` and `sha1`. TLC loads that copy
     and no other;
   - `java`, from `$TLA_JAVA` or else its `default`, must be an absolute
     path to an executable file, and, run with `<tmp>` as its working
     directory as `"$java" -XX:-UsePerfData -XshowSettings:properties
     -version`, must exit with status 0 and report a
     `java.specification.version` whose major number is at least 11 (ADR
     0013 §9);
   - a tool that is missing or does not match fails the run, and is never
     skipped.

   `tools` stops here.
5. **The manifest**: `manifest.tsv` keeps the layout in *Tables*, which
   ties each row's `exit` and `log` to its `expect` and `property`. For
   every row the runner makes `<run>`, which is `<tmp>/<config>`, and copies
   `docs/tla/<module>.tla` and `docs/tla/<config>.cfg` into it; each must be
   a regular file, and from then on the runner, and TLC, read only the
   copies, so TLC reads exactly what was checked. Every copied `.cfg` keeps
   the layout in *Configuration files* and meets its rules, and every
   `docs/tla/*.cfg` has exactly one row.
6. **Each row the mode runs**:
   - a row whose `exit` or `log` is `-` is uncalibrated, and fails without
     running TLC;
   - otherwise the runner makes the empty directories `<run>/home` and
     `<run>/tmp`, and, with `<run>` as its working directory, runs this
     command on the copies in it, with the output going to a log:

     ```sh
     "$java" -XX:+UseParallelGC -XX:-UsePerfData \
       -Duser.home="<run>/home" -Djava.io.tmpdir="<run>/tmp" \
       -cp "<tmp>/tla2tools.jar" tlc2.TLC -workers 1 \
       -metadir "<run>/states" -config <config>.cfg <module>.tla
     ```

   - the row **passes** when TLC's exit status equals the row's `exit` and
     the log has a line exactly equal to the row's `log`. That covers a
     MustHold row's clean run and a MustFail row's violation of its property,
     once calibration has confirmed what TLC prints for each. Every other
     outcome **fails** the row: a violation of `TypeOK` or of another
     property, a violation in the initial state, which TLC reports in a
     different line, a deadlock, an error, or no violation where one is
     expected.

`show <config>` makes steps 1 to 4, then step 5's checks of `manifest.tsv`
and, on its copies, of that one row's files and configuration, but not the
checks across rows: that every `.cfg` has a row, and that a constrained
MustHold configuration has its twin. It then runs that configuration as
step 6 runs a row, whether or not the row is calibrated. It prints TLC's
whole output and then `tla.sh: TLC exited with status N`, and exits with
TLC's status. It
judges nothing: it is how the session calibrates a row and gets a
counterexample.

**Outcomes.** The runner prints one `PASS` or `FAIL` line per row, and exits
with:

- `0` when everything it checked passed;
- `1` when a tool, the manifest, a configuration or any row failed, or the
  runner refused its environment, its paths or its temporary directory;
- `2` on a usage error.

**Where TLC writes.** Only under `<tmp>`. TLC writes its state files under
`<run>/states`; the standard modules it parses, which it copies out of the
jar into `java.io.tmpdir`, under `<run>/tmp`; whatever it would keep under
`user.home` under `<run>/home`; and anything else, such as a trace, in its
working directory, beside the copied module. The JVM writes a fatal-error
log, if it ever writes one, in its working directory, which is `<run>` for
TLC and `<tmp>` for the version probe, and `-XX:-UsePerfData` stops it making
its `hsperfdata_<user>` directory at all, wherever it would have put it
(*Sources*). The runner removes `<tmp>` when it exits, unless a row failed,
when it keeps it so that the logs can be read; it writes nothing in the tree
(ADR 0013 §9).

**What TLC reads, and the network.** The pinned jar holds TLC's opt-in
usage-statistics reporter, `util.ExecutionStatisticsCollector`, which takes
an identifier from the system property `util.ExecutionStatisticsCollector.id`
or from the file `.tlaplus/esc.txt` under `user.home`, and with one sends
statistics over HTTPS (*Sources*). The runner sets `user.home` itself, to
`<run>/home`, which is empty, rather than leave it to the account; passes no
such property; and in step 1 unsets the variables through which the
environment could pass one. So nothing TLC finds through `user.home` is the
caller's, and it sends nothing.

## Tables

Three tab-separated tables, whose layouts this section sets. These rules hold
for all three:

- ASCII only: printable characters, and the tab between fields. Every line
  ends in LF, the last one included, and no line holds a CR.
- The first line is exactly the header shown below. Any other line that
  begins with `#` is a comment.
- No blank line, and no empty field: a field with nothing to say holds `-`.
- Every line that is not a comment has as many fields as the header.

The tripwire rejects a `trace.tsv` that breaks them, and the runner a
`manifest.tsv` or a `tools.tsv` that does (*Tripwire*, *Running*).

### `trace.tsv`

Which Go symbol performs each action (ADR 0013 §6). Its header:

```text
#spec	action	file	symbol	locks	decided
```

| Field | Holds |
|---|---|
| `spec` | the module's name, such as `CommitProtocol` |
| `action` | an action of that module, by the name `docs/vocabulary.md` gives it: a disjunct of `Next`, an operator such an action conjoins (as `FallbackPut`, `StartPrune` and `Diverge` are), or `Init` |
| `file` | the Go file: a slash path relative to the repository's root, ending in `.go`, with no `.`, `..` or empty element |
| `symbol` | `Name` for a function, or `Recv.Name` for a method `Name` on the type `Recv`, whether its receiver is a pointer or not and whatever type parameters the type has |
| `locks` | the locks held while the symbol performs the action |
| `decided` | what decides the behaviour: one or more of `ADR NNNN section N`, `README.md <heading>` and `docs/DESIGN.md section N`, separated by `; `, or `-` |

There is one row per action and symbol, since an action can span functions
and a function can perform several actions. Each row stands alone: no field
refers to another row. An action that no Go symbol performs, such as
`StrayDirty`, has no row. A module that comes before its code has no row at
all, and a comment in the table says so. No module here is in that state now.
Its rows arrive with the code. If code will come for a single action, a comment
says so in its place. No action here is in that state now. `UseView` of
`TreeData` was the last one. The tripwire does not
notice if rows are missing, so review checks that. For
actions `trace.tsv` is authoritative, and the
Go column of `docs/vocabulary.md` indicative (rule 7).

### `manifest.tsv`

Every configuration, and what the runner expects of it (ADR 0013 §7). Its
header:

```text
#module	config	tier	expect	property	exit	log	shows
```

| Field | Holds |
|---|---|
| `module` | the module's name |
| `config` | the configuration's name: the module's own, or the module's followed by `_` and more |
| `tier` | `smoke` or `full` |
| `expect` | `MustHold` or `MustFail` |
| `property` | `-` for MustHold; for MustFail, the one invariant it must violate, which is never `TypeOK` |
| `exit` | TLC's exit status for the expected outcome, in digits, or `-` |
| `log` | the exact, whole line TLC prints for the expected outcome, or `-` |
| `shows` | free text: what the configuration shows, naming its issue or the fix it removes |

`exit` and `log` stay `-` until the session has confirmed them against the
installed TLC (ADR 0013 §7), and a row with `-` in either fails in `full` and
in `smoke`.

Each of the two that is not `-` must agree with the row's `expect` and
`property`, or the runner refuses the manifest:

- a MustHold row's `exit` is `0`, and its `log` is
  `Model checking completed. No error has been found.`;
- a MustFail row's `exit` is not `0`, and its `log` is
  `Error: Invariant <property> is violated.`, with the row's `property` in
  place of `<property>`.

Those are the lines TLC 1.7.4, which `tools.tsv` pins, prints for the two
outcomes, as the calibration of this directory's first eighteen rows
recorded them. A new pin that prints others changes this rule and the runner
with it.

The pinned jar's banner names itself `TLC2 Version 2.19 of 08 August 2024`,
and its platform line has read `Eclipse Adoptium 21.0.12.1 x86_64` on the
session's Apple Silicon machine. That `x86_64` is TLC's own label, not the
process's architecture: on 2026-12-06 the session found the `java` the
runner started, at the `java` row's `default`, to be an arm64 Mach-O
executable that reports `os.arch = aarch64`, whose `release` file gives
`OS_ARCH="aarch64"`, run from a shell that is not translated
(`sysctl.proc_translated` is 0). This is the session's report; nothing here
ran it.

### `tools.tsv`

The pinned tools (ADR 0013 §9). Its header:

```text
#tool	version	env	default	bytes	sha256	sha1	verify	source
```

| Field | Holds |
|---|---|
| `tool` | the tool's name: `tla2tools.jar` or `java` |
| `version` | its pinned version |
| `env` | the environment variable that names the installed tool, overriding `default` |
| `default` | where the tool is when `env` is unset: an absolute path, or one that begins with the literal `$HOME/`, the only expansion allowed |
| `bytes` | the size, in bytes, of the file the digests are of |
| `sha256`, `sha1` | that file's SHA-256 and SHA-1 in hex, or `-` where none is pinned |
| `verify` | `file` or `java` |
| `source` | the URL the file was downloaded from |

It has exactly two rows: `tla2tools.jar`, whose `verify` is `file`, and
`java`, whose `verify` is `java`. The runner refuses a row for any other
tool, a second row for either, and a table without both, since the path a
`java` row names is a program the runner runs.

- `verify` `file`: the copy of the installed file must match `bytes`, and
  `sha256` and `sha1` where they are not `-`.
- `verify` `java`: the installed path must run, and its
  `java.specification.version` must have a major number of at least 11 (ADR
  0013 §9). Its `bytes` and digests are those of the archive that was
  downloaded, recorded as provenance, and the runner does not check them.

## Tripwire

`internal/tlatrace/trace_test.go` is a Go test that uses only the standard
library, and `go test ./...` runs it as it runs every other test (ADR 0013
§6, §10). It reads `docs/tla/trace.tsv`, and fails when the table breaks its
layout (*Tables*), or when a row's file is missing or no longer declares the
row's symbol. It checks presence only: that each symbol the trace names is
still in the file it names. Whether the function still performs the row's
action, holding the row's locks, is review's to check (ADR 0013 §8, §11).

## Sources

The configurations' syntax rests on TLC 1.7.4's own source, the version
`tools.tsv` pins. Each file was fetched on 2026-10-22, while the CommitProtocol
spec was written, through a tool that summarises what it fetches and reads a
long page 100,000 characters at a time.

- `tlc2/tool/impl/ModelConfig.java`, at
  <https://raw.githubusercontent.com/tlaplus/tlaplus/v1.7.4/tlatools/org.lamport.tlatools/src/tlc2/tool/impl/ModelConfig.java>:
  `CHECK_DEADLOCK` takes `TRUE` or `FALSE` and nothing else; a constant's
  value may be a string in double quotes or a set in braces, the empty set
  `{}` included; and the file is read by
  `new TLAplusParserTokenManager(scs, 2)`, in lexical state 2.
- `tla2sany/parser/TLAplusParserTokenManager.java`, at
  <https://raw.githubusercontent.com/tlaplus/tlaplus/v1.7.4/tlatools/org.lamport.tlatools/src/tla2sany/parser/TLAplusParserTokenManager.java>:
  its `lexStateNames` begin `"DEFAULT", "PRAGMA", "SPEC"`, so state 2 is
  `SPEC`.
- The grammar, `javacc/tla+.jj`, at
  <https://raw.githubusercontent.com/tlaplus/tlaplus/v1.7.4/tlatools/org.lamport.tlatools/javacc/tla%2B.jj>:
  in state `SPEC`, `\*` begins a comment that ends with the line, and `(*`
  one that ends with its `*)`. Both are special tokens, which no production
  consumes, so a configuration's `\*` lines are comments to TLC.

**Honesty note:** the token manager's first 100,000 characters did not show
how comments are handled, so the second item comes from a second read, from
character 100,000. The grammar's lexical rules were in its first 100,000
characters, and the rest of it was not read.

The state constraint rests on two more facts from TLC 1.7.4's source, each
fetched on 2026-10-22, while the configurations were calibrated, through the
same tool:

- `ModelConfig.java`, at the URL above: `CONSTRAINT` and `CONSTRAINTS` are
  keywords of a configuration, and each name that follows one, up to the next
  keyword, is stored as a state constraint.
- `tlc2/tool/ModelChecker.java`, at
  <https://raw.githubusercontent.com/tlaplus/tlaplus/v1.7.4/tlatools/org.lamport.tlatools/src/tlc2/tool/ModelChecker.java>:
  in `doNext`, a successor state that breaks a state constraint is still
  checked against the invariants, but is neither added to the set of states
  seen nor queued, so TLC takes no step from it.

**Honesty note:** the tool was asked to quote the lines that do these
things, and gave them as quotations inside its own summary; neither file was
read whole.

The list of keywords in *Configuration files* rests on two more files of TLC
1.7.4's source, each fetched on 2026-10-23, while the re-review's findings
were ruled on, through the same tool:

- `ModelConfig.java`, at the URL above: its 18 keyword constants, and
  `public final static String[] ALL_KEYWORDS = { Constant, Constants,
  Constraint, Constraints, ActionConstraint, ActionConstraints, Invariant,
  Invariants, Init, Next, View, Symmetry, Spec, Prop, Props, Type,
  TypeConstraint, CheckDeadlock };`. Seven are literals there:
  `"CONSTRAINT"`, `"CONSTRAINTS"`, `"VIEW"`, `"PROPERTIES"`, `"TYPE"`,
  `"TYPE_CONSTRAINT"` and `"CHECK_DEADLOCK"`. `ActionConstraints` and
  `Invariants` add `'S'` to `ActionConstraint` and `Invariant`, and the other
  nine come from `TLAConstants.KeyWords`.
- `util/TLAConstants.java`, at
  <https://raw.githubusercontent.com/tlaplus/tlaplus/v1.7.4/tlatools/org.lamport.tlatools/src/util/TLAConstants.java>:
  in `KeyWords`, `ACTION_CONSTRAINT = "ACTION_CONSTRAINT"`,
  `CONSTANT = "CONSTANT"`, `CONSTANTS = CONSTANT + 'S'`, `INIT = "INIT"`,
  `INVARIANT = "INVARIANT"`, `NEXT = "NEXT"`, `PROPERTY = "PROPERTY"`,
  `SPECIFICATION = "SPECIFICATION"` and `SYMMETRY = "SYMMETRY"`.

**Honesty note:** the tool quoted the declarations and the array, but not the
constructor's table of keywords whole, of which it gave only the first
`this.configTbl.put(...)` line, and its own count of the literals, eight, does
not match the seven it quoted; the seven are what the lines show. The
session also checked the list against the pinned jar itself, by reading
`tlc2/tool/impl/ModelConfig.class`, which holds exactly these 18 keyword
strings and no others, `ALIAS` and `POSTCONDITION` among the absent. That a
keyword written where a name stands is still read as a keyword rests on the
token stream described above, not on a run.

What the runner does to keep TLC's writes and reads in `<tmp>` rests on four
more sources, each fetched on 2026-10-23, while the review's findings on the
runner were ruled on, through the same tool:

- `util/ExecutionStatisticsCollector.java`, at
  <https://raw.githubusercontent.com/tlaplus/tlaplus/v1.7.4/tlatools/org.lamport.tlatools/src/util/ExecutionStatisticsCollector.java>:
  its `PATH` is `System.getProperty("user.home", "") + File.separator +
  ".tlaplus" + File.separator + "esc.txt"`, over two source lines;
  `getIdentifier()` begins `if (System.getProperty(PROP) != null) {` and
  `return System.getProperty(PROP);`, where
  `PROP = ExecutionStatisticsCollector.class.getName() + ".id"`; the
  statistics go to `"https://" + (isOptOut() ? "esc02" : "esc01") +
  ".tlapl.us/?" + encode(parameters)` through an `HttpURLConnection` whose
  method is `HEAD`; and the method that creates the file is
  `public void set(final Selection c)`.
- `util/SimpleFilenameToStream.java`, at
  <https://raw.githubusercontent.com/tlaplus/tlaplus/v1.7.4/tlatools/org.lamport.tlatools/src/util/SimpleFilenameToStream.java>:
  a standard module is read from the jar by
  `cl.getResourceAsStream(STANDARD_MODULES + name)`, and `read` writes it to
  `new TLAFile(TMPDIR + File.separator + name, true, this)`.
- `util/FilenameToStream.java`, at
  <https://raw.githubusercontent.com/tlaplus/tlaplus/v1.7.4/tlatools/org.lamport.tlatools/src/util/FilenameToStream.java>:
  `static final String TMPDIR = System.getProperty("java.io.tmpdir");`.
- *The java Command*, JDK 21, at
  <https://docs.oracle.com/en/java/javase/21/docs/specs/man/java.html>: of
  `-XX:+UsePerfData`, "Disabling it suppresses the creation of the
  `hsperfdata_userid` directories. To disable the `perfdata` feature,
  specify `-XX:-UsePerfData`."; of `-XX:ErrorFile`, "By default, this file
  is created in the current working directory and named `hs_err_pid`*pid*`.log`",
  and where it cannot be created there, "the file is created in the
  temporary directory for the operating system", which is `/tmp` on every
  system but Windows.

**Honesty note:** the tool quoted the lines it was asked for, but declined to
quote `getIdentifier()` whole, which it summarised: the property's value
wins, and otherwise the file's first line, unless the file is missing, empty
or reads `NO_STATISTICS`. `isOptOut()` was not read whole either. That TLC
runs the reporter is the session's static reading of the pinned jar, not
these files: the session found that the class reads that file and, when it
is there, sends statistics over HTTPS with `HttpURLConnection`. The java page
was read in its first 100,000 of 170,631 characters, which hold both
entries.
