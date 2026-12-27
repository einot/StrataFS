----------------------------- MODULE FsinfoSwap -----------------------------
\* How fsinfo, the one object of format 3 that strata writes more than once,
\* is created, swapped, settled after a doubt and read again (ADR 0067
\* sections 1, 6, 8, 9 and 11). It was written before the code, as ADR 0013
\* sections 1 and 8 ask. It must show:
\*   - that one creation makes the filesystem (OneCreation);
\*   - that each swap raises the epoch (EpochRises) and never lowers the level
\*     (LevelNeverFalls);
\*   - that no point that was reported as stored is lost (NoLostPoint);
\*   - that a mount does not take itself for another writer
\*     (NoSelfDivergence);
\*   - that a read-only mount never goes back (ReaderNeverBack);
\*   - that a mount in doubt sends nothing (InDoubtWritesNothing);
\*   - that a release stores no level that it does not know
\*     (OlderNeverWrites);
\*   - and that a mount without the write cache never replaces an fsinfo that
\*     has a reservation (ReservedIsRefused; ADR 0074 sections 4 and 5).
\* docs/tla/trace.tsv gives the Go symbols that perform each action at the
\* commit below, and docs/vocabulary.md, V15, gives every name.
\*
\* Checked against 615b79d.
\* Revised: 2026-12-25 -- comments only. The first trace pass, made by reading
\*   internal/volume and internal/fsinfo at 2d29693. The module came before
\*   that code, and until now this place said so. No action, variable,
\*   property or configuration moved.
\* Revised: 2026-12-25, second -- comments only. The trace pass for part C1 of
\*   ADR 0073, ea6dd4a, which changed create.go and judge.go of
\*   internal/volume. The rows of the creation were read against it, and all
\*   hold: the symbols, the locks and the actions. A creation now passes the
\*   compression on, and with --resume it refuses another one before it takes
\*   Resume. Such a creation takes no step here. The other rows name files
\*   that C1 does not list (ADR 0073 section 18), and were not checked again.
\*   The line above named 2d29693 until this pass. No action, variable,
\*   property or configuration moved.
\* Revised: 2026-12-25, third -- the reservation of a write cache on a local
\*   disk (ADR 0067 section 4; ADR 0074). An image has the field reserved, a
\*   mount in Newer can set it with an attempt (Reserve, a member of Faults),
\*   and Load consults RefuseReservation, a new member of Fixes. New: the
\*   definitions AttemptPoint and ReserveChoices, the property
\*   ReservedIsRefused, the assumptions J15 to J17, and the configurations
\*   FsinfoSwap_Reserve and FsinfoSwap_NoRefuseReservation. SwapRequest has a
\*   third parameter. No action, variable or constant is new, no signature of
\*   an action changed, and no older configuration changed (J16).
\* Revised: 2026-12-27 -- comments only. The trace pass for part F2 of ADR 0067
\*   section 14, 615b79d, which brought the rule RefuseReservation into the
\*   code. Every row was read against it, and all hold: the symbols, the locks
\*   and the actions. Open refuses the reservation after its last read and
\*   before it takes a lock, so the row of Load stands as it was. The reads of
\*   a mount that runs do not refuse one, as Probe and Refresh have it. The
\*   line above named ea6dd4a until this pass. No action, variable, property
\*   or configuration moved.
\*
\* Without a Go symbol, and so without a row
\*   - Init: the bucket and the mounts before the first step.
\*   - Crash: the process ends, at any point.
\*   - Land: the store applies a write that strata no longer waits for.
\*   - Restore and Remove: somebody outside strata changes the bucket.
\* The code never raises the level, so it performs the four attempts of a swap
\* only with raise FALSE. TRUE is for a release that knows level 2. The code
\* takes no reservation either. That is for a release with the write cache.
\*
\* Scope
\*   - The creations in Creators. Those in Resumers run with --resume.
\*   - The writable mounts in Writables, and the read-only mounts in Readers.
\*     A mount in Newer is of a release that knows level 2, and it can raise
\*     the level. With Reserve it can also take a reservation (J17). Every
\*     other process knows level 1 and has no write cache.
\*   - A write of fsinfo that gets its reply, that takes effect and loses its
\*     reply, that is refused, or that stays under way and takes effect at any
\*     later step, also after its sender crashed.
\*   - The settling read, with the five verdicts of ADR 0067 section 8, and
\*     the idle read of a writable mount, which takes the same verdicts.
\*   - The refresh of a read-only mount.
\*   - A crash and a restart, a read that gives an old version, a failed read,
\*     an old fsinfo that somebody restored, and one that somebody removed.
\*
\* Leaves out
\*   - Blocks, and what a root holds. ConsistencyPoint.tla (ADR 0068) has them.
\*   - A store without conditional writes, and the flag that allows it. The
\*     properties do not hold there (ADR 0067, Assumption 19).
\*   - A local directory that two processes use (ADR 0013, Assumption 5).
\*   - How strata-config is written and settled (R4).
\*   - The retained roots, the label, the times and the change counter.
\*   - The write cache, the id of a reservation, its release, its removal by
\*     force, and the restart of its holder (ADR 0074 sections 2, 3 and 5).
\*     They come with the cache.
\*   - Time. A mount reads whenever it can, so 60 s, W/2 and W/4 do not matter.
\*   - A payload that is damaged or of another format. Such a read decides
\*     nothing, as a failed one (R3).
\*
\* Where this goes further than ADR 0013 section 4. There, a store call takes
\* effect between its call and its return, and one that is in flight at a crash
\* took effect or never does. Here a write without a reply waits in pending,
\* and takes effect at any later step at which its condition holds (ADR 0067
\* section 11; #141).
\*
\* Reductions (ADR 0013 section 4)
\*   R1.  An attempt is one action from its making to its outcome: SwapOK,
\*        SwapReplyLost, SwapRefused or SwapLate, and the same four for a
\*        creation. Making it reads only the memory of the mount. A reply that
\*        arrives changes only that memory and the ghosts, so it moves back to
\*        the moment at which the write took effect. A crash between the two
\*        is SwapReplyLost and then Crash, or SwapLate and then Crash.
\*   R2.  A read and its verdict are one action. The verdict changes only the
\*        memory of the mount.
\*   R3.  A read that fails, or that decides nothing, leaves a mount exactly as
\*        it was. It is a step that changes nothing, and has no action. No
\*        action forces a mount to read, so every behaviour with failed reads
\*        is here. A creation ends at a failed read, so CreateProbeFailed is an
\*        action.
\*   R4.  PutConfig folds the judgement of the bucket, the write of
\*        strata-config and the block after it. That write is made only if no
\*        strata-config exists, so it alone decides which creation goes on. A
\*        creation that stops between the two is one that takes no step after
\*        PutConfig.
\*   R5.  A 409, or an error for a write that did not take effect, is SwapLate
\*        whose request never takes effect. A reply without an ETag is
\*        SwapReplyLost.
\*
\* Assumptions (judgement calls, not requirements)
\*   J1.  Nothing bounds how late a request takes effect, and it takes effect
\*        at most once. PutIfMatch is not sent again (ADR 0013, Assumption 5).
\*   J2.  ETagKind says what a restore does to the ETag. With "Content" the
\*        ETag is a function of the bytes, so an fsinfo that is put back has
\*        its old ETag, and a late attempt that names it can then take effect.
\*        With "Fresh" each write has another ETag. Stores of both kinds exist
\*        (ADR 0013, Assumption 6). The bytes of two attempts always differ.
\*   J3.  The store judges a condition against the current object, and does so
\*        in one step with the write. Only a read may give an old version.
\*   J4.  An old version comes with its own ETag, since both are from one
\*        response. A read may give any version that was ever stored, and a
\*        later read may give an older one than the read before.
\*   J5.  No read says falsely to a mount that there is no fsinfo (ADR 0067,
\*        Assumption 18). Without this, NoSelfDivergence would fail. A
\*        creation may get that answer, and it does no harm there.
\*   J6.  The random writer and attempt never repeat. A run of a mount is one
\*        writer, so a point is a process, its run and its number in that run.
\*   J7.  A mount never reads beside an attempt of its own (ADR 0067 sections
\*        9 and 12). So a read is possible only between two attempts.
\*   J8.  NoSelfDivergence is wider by one case than the first text of ADR 0067
\*        section 11. If reads can give old versions, a restore or a removal at
\*        any time excuses a divergence, and not only one after the base was
\*        stored. The route: B stores a point, somebody restores the fsinfo
\*        before it, A loads that and stores a point, and a read then gives A
\*        the point of B. Its epoch is not below that of A's base. A diverges,
\*        and nobody wrote after its base. A writes nothing more, so nothing is
\*        lost. A configuration without StaleRead, or without a restore and a
\*        removal, checks the narrow form. That form counts from the place in
\*        history that is the ETag of the base. With "Fresh" a restored base
\*        counts from its restore. With "Content" it counts from its first
\*        storing, so its own restore already excuses a divergence.
\*   J9.  NoLostPoint, EpochRises and LevelNeverFalls are stronger here than in
\*        ADR 0067 section 11. A restore or a removal excuses only the points
\*        that were stored before it, and each swap is compared with what it
\*        replaced, also after a restore.
\*   J10. SettleFirst is a control that ADR 0067 section 11 does not list. The
\*        two configurations beyond its six give InDoubtWritesNothing and
\*        EpochRises one that fails, so that every property has one.
\*   J11. Two levels stand for any number of them. A writable mount raises the
\*        level, where a command will do it (ADR 0067 section 1). The refusal
\*        of an unknown level by Encode is left out, so that the refusal at the
\*        load is what OlderNeverWrites rests on.
\*   J12. A creation that crashes takes no further step. The run after it is
\*        another process, a member of Resumers.
\*   J13. The operator who restores puts back a version that was stored before.
\*   J14. The bounds and the tiers of the configurations are judgement calls.
\*        No configuration uses symmetry or a state constraint.
\*   J15. ReservedIsRefused looks at the fsinfo that a swap replaced, as J9
\*        does. With SwapIfMatch that is its base. So the property also says
\*        that an attempt from before a reservation never replaces it.
\*   J16. Reserve is a member of Faults, though nothing goes wrong in it. A
\*        constant of its own would change every configuration, and those on
\*        main change only by a flip (ADR 0013 section 7). No configuration
\*        from before Reserve has it. There reserved is FALSE in every image,
\*        so the new conjunct of Load is always true, with and without
\*        RefuseReservation, and each attempt has one choice, as before. So
\*        their states, their steps and their results stay as they were,
\*        although their Fixes do not list RefuseReservation. ReservedIsRefused
\*        would hold in each of them, and says nothing there.
\*   J17. A mount in Newer stands for one with the write cache. It takes the
\*        reservation with any attempt, where the cache takes it before its
\*        first answer, and it keeps it for good. It may also load and replace
\*        an fsinfo that somebody else reserved. The rule against that is
\*        OnlyHolderSwaps, which comes with the cache (ADR 0074 section 5).
\*        That Next refuses a base with a reservation is left out, so that the
\*        refusal at the load is what ReservedIsRefused rests on, as in J11.

EXTENDS Naturals, FiniteSets, Sequences

CONSTANTS
  Creators,    \* the creations, by name
  Resumers,    \* the creations that run with --resume
  Writables,   \* the writable mounts, by name
  Newer,       \* the writable mounts whose release knows level 2 (J17)
  Readers,     \* the read-only mounts, by name
  Fixes,       \* the rules a configuration includes (ADR 0013 section 7)
  Faults,      \* what can go wrong
  ETagKind,    \* "Content" or "Fresh" (J2)
  Start,       \* "Empty": an empty bucket. "Made": a new filesystem
  MaxTries,    \* bound: the attempts of one run of a mount
  MaxRuns,     \* bound: the runs of one mount, so its crashes plus one
  MaxMeddles   \* bound: the restores and the removals, together

\* What the Fixes members mean. Each is a rule of ADR 0067. The code has all
\* eight: the first seven as of 2d29693, and RefuseReservation as of 615b79d.
\* The comments of the first eight MustHold configurations say that no code has
\* them yet. They are from before the code, and stay as they are, since a
\* configuration on main changes only by a flip (ADR 0013 section 7).
\*   EarlierVerdict: an fsinfo of this mount's own writer, with an epoch above
\*     that of the base, becomes the base (section 8). Without it, it is
\*     Theirs.
\*   ReaderEpochCheck: a read-only mount moves only to a higher epoch (section
\*     9). Without it, it moves to any other fsinfo.
\*   SwapIfMatch: a swap takes effect only if fsinfo has the ETag of the base
\*     (section 8). Without it, always.
\*   CreateIfNone: the write of a creation takes effect only if there is no
\*     fsinfo (section 6). Without it, always.
\*   CopyLevel: a point has the level of its base (sections 1 and 8). Without
\*     it, a point writes level 1.
\*   RefuseHigherLevel: a writable mount refuses, at its load, a level that its
\*     release does not know (sections 1 and 7). Without it, it loads.
\*   SettleFirst: no attempt is sent in doubt (section 8). Without it, one is.
\*   RefuseReservation: a writable mount without the write cache refuses, at
\*     its load, an fsinfo that has a reservation (section 7). Without it, it
\*     loads.
AllFixes == {"EarlierVerdict", "ReaderEpochCheck", "SwapIfMatch",
             "CreateIfNone", "CopyLevel", "RefuseHigherLevel", "SettleFirst",
             "RefuseReservation"}

\* What the Faults members allow:
\*   ReplyLost: a write takes effect, and its sender gets no usable reply.
\*   LandsLate: a write has no reply, and can take effect at any later step.
\*   StaleRead: a read gives an old version (J4, J5).
\*   ReadFailed: the settling read of a creation fails (R3).
\*   Restore: somebody puts an old fsinfo back.
\*   Remove: somebody removes fsinfo.
\*   Reserve: a mount in Newer takes a reservation with an attempt (J16, J17).
\* A crash is no member. MaxRuns above 1 allows it.
AllFaults == {"ReplyLost", "LandsLate", "StaleRead", "ReadFailed", "Restore",
              "Remove", "Reserve"}

ASSUME
  /\ Resumers \subseteq Creators
  /\ Newer \subseteq Writables
  /\ Creators \cap (Writables \cup Readers) = {}
  /\ Writables \cap Readers = {}
  /\ "" \notin Creators \cup Writables \cup Readers
  /\ Fixes \subseteq AllFixes
  /\ Faults \subseteq AllFaults
  /\ ETagKind \in {"Content", "Fresh"}
  /\ Start \in {"Empty", "Made"}
  /\ MaxTries \in Nat
  /\ MaxTries > 0
  /\ MaxRuns \in Nat
  /\ MaxRuns > 0
  /\ MaxMeddles \in Nat

VARIABLES
  \* The bucket.
  history,          \* every change of fsinfo, in order. The last is current
  pending,          \* the writes under way, which can still take effect
  configThere,      \* strata-config exists
  \* The creations.
  creation,         \* where each creation has got to (CreationPcs, below)
  \* The mounts. All of it is memory, but run.
  running,          \* the mount has loaded and has not crashed
  mode,             \* the mount mode: "Writable", "ReadOnly" or "Diverged"
  fsinfoKnowledge,  \* the machine of ADR 0067 section 10: "Known", "InDoubt"
  base,             \* the ETag of the fsinfo it holds, as a place in history
  attemptOpen,      \* the outcome of its last attempt is not settled
  tries,            \* how many attempts this run has made
  run,              \* which run of the mount this is
  highest,          \* the highest epoch that it used or read. For a read-only
                    \* mount a ghost: the highest that this run served
  \* Ghosts.
  reported,         \* the points that somebody was told are stored
  sentInDoubt       \* an attempt was sent in doubt

-----------------------------------------------------------------------------
\* Values.

Mounts == Writables \cup Readers

\* The highest level that process p knows.
KnownLevel(p) == IF p \in Newer THEN 2 ELSE 1

\* The initial mode of mount p.
InitialMode(p) == IF p \in Readers THEN "ReadOnly" ELSE "Writable"

\* A point is <<process, run, number in that run>>. It stands for the writer
\* and the attempt of ADR 0067 section 4 (J6). The writer is its first two.
Points == ({""} \cup Creators \cup Writables)
            \X (0..MaxRuns) \X (0..MaxTries)

NoPoint == <<"", 0, 0>>

\* The point of the creation that made the filesystem of Start "Made".
Founder == <<"", 1, 1>>

\* The one point of creation c.
CreatorPoint(c) == <<c, 1, 1>>

\* The highest epoch there can be: each run goes at most MaxTries above the
\* highest epoch of any fsinfo.
MaxEpoch == 1 + (MaxTries * MaxRuns * Cardinality(Writables))

\* What fsinfo says. reserved says that it has a reservation. holds is a ghost:
\* this point and its ancestors.
Images == [point : Points, epoch : 0..MaxEpoch, level : 0..2,
           reserved : BOOLEAN, holds : SUBSET Points]

\* There is no fsinfo.
NoImage == [point |-> NoPoint, epoch |-> 0, level |-> 0, reserved |-> FALSE,
            holds |-> {}]

\* The first fsinfo of a filesystem, made by point x (ADR 0067 section 6).
FirstImage(x) == [point |-> x, epoch |-> 1, level |-> 1, reserved |-> FALSE,
                  holds |-> {x}]

\* How fsinfo changed.
Meddlings == {"Restore", "Remove"}
Hows == {"Create", "Swap"} \cup Meddlings

\* Where a creation can be:
\*   "Idle":      it has not begun, or the bucket refused it.
\*   "Judged":    strata-config is there, and fsinfo is to be written.
\*   "InDoubt":   its write of fsinfo has no usable reply.
\*   "Succeeded": it reported the filesystem as created.
\*   "Failed":    it ended with an error.
CreationPcs == {"Idle", "Judged", "InDoubt", "Succeeded", "Failed"}

ImageAt(i) == history[i].image

\* fsinfo as it is now.
Current == IF Len(history) = 0 THEN NoImage ELSE ImageAt(Len(history))

\* The first place in history with the bytes that place i has.
FirstOf(i) ==
  CHOOSE j \in 1..i :
    /\ ImageAt(j) = ImageAt(i)
    /\ \A k \in 1..(j - 1) : ImageAt(k) # ImageAt(i)

\* The ETag of the version at place i, as a place (J2). 0 is no ETag.
ETagOf(i) == IF ETagKind = "Content" THEN FirstOf(i) ELSE i

CurrentETag == IF Current = NoImage THEN 0 ELSE ETagOf(Len(history))

\* The places whose version a read may give (J4, J5). Only the current one can
\* be that there is no fsinfo.
Reads ==
  {i \in 1..Len(history) :
     \/ i = Len(history)
     \/ "StaleRead" \in Faults /\ ImageAt(i) # NoImage}

\* The restores and the removals so far.
Meddles == Cardinality({i \in 1..Len(history) : history[i].how \in Meddlings})

\* Somebody restored or removed fsinfo after place i.
MeddledAfter(i) ==
  \E j \in (i + 1)..Len(history) : history[j].how \in Meddlings

\* Image x was written by the present run of mount m.
IsOwn(m, x) == x.point[1] = m /\ x.point[2] = run[m]

BaseImage(m) == ImageAt(base[m])

CreateVars == <<configThere, creation>>
MountVars  == <<running, mode, fsinfoKnowledge, base, attemptOpen, tries, run,
                highest>>
Vars       == <<history, pending, CreateVars, MountVars, reported,
                sentInDoubt>>

-----------------------------------------------------------------------------
\* Requests.

\* A request to write fsinfo: how, its condition, and what it writes. The
\* condition of a creation is 0, since it wants no fsinfo.
Requests == [how : {"Create", "Swap"}, cond : 0..Len(history), image : Images]

\* The store would take request q now (J3).
ConditionHolds(q) ==
  IF q.how = "Create"
    THEN "CreateIfNone" \in Fixes => CurrentETag = 0
    ELSE "SwapIfMatch" \in Fixes => CurrentETag = q.cond

\* Request q takes effect.
TakeEffect(q) ==
  history' = Append(history, [how |-> q.how, image |-> q.image])

CreateRequest(c) ==
  [how |-> "Create", cond |-> 0, image |-> FirstImage(CreatorPoint(c))]

\* The point of the next attempt of mount m.
AttemptPoint(m) == <<m, run[m], tries[m] + 1>>

\* The next attempt of mount m (ADR 0067 section 8). With raise it also raises
\* the level (section 1). With reserve it also takes a reservation (ADR 0074
\* section 2). A reservation of the base stays.
SwapRequest(m, raise, reserve) ==
  LET x == AttemptPoint(m)
      l == IF raise
             THEN BaseImage(m).level + 1
             ELSE IF "CopyLevel" \in Fixes THEN BaseImage(m).level ELSE 1
  IN [how   |-> "Swap",
      cond  |-> base[m],
      image |-> [point    |-> x,
                 epoch    |-> highest[m] + 1,
                 level    |-> l,
                 reserved |-> BaseImage(m).reserved \/ reserve,
                 holds    |-> BaseImage(m).holds \cup {x}]]

\* Whether the next attempt of m may raise the level.
RaiseChoices(m) ==
  IF running[m] /\ m \in Newer /\ BaseImage(m).level < KnownLevel(m)
    THEN {TRUE, FALSE}
    ELSE {FALSE}

\* Whether the next attempt of m, which runs, may take a reservation (J17). The
\* actions of the swap choose it themselves, since it is no other step of the
\* protocol, and no code performs it.
ReserveChoices(m) ==
  IF "Reserve" \in Faults /\ m \in Newer /\ ~BaseImage(m).reserved
    THEN {TRUE, FALSE}
    ELSE {FALSE}

-----------------------------------------------------------------------------
\* Types.

TypeOK ==
  /\ \A i \in 1..Len(history) : history[i] \in [how : Hows, image : Images]
  /\ pending \subseteq Requests
  /\ configThere \in BOOLEAN
  /\ creation \in [Creators -> CreationPcs]
  /\ running \in [Mounts -> BOOLEAN]
  /\ mode \in [Mounts -> {"Writable", "ReadOnly", "Diverged"}]
  /\ fsinfoKnowledge \in [Mounts -> {"Known", "InDoubt"}]
  /\ base \in [Mounts -> 0..Len(history)]
  /\ attemptOpen \in [Mounts -> BOOLEAN]
  /\ tries \in [Mounts -> 0..MaxTries]
  /\ run \in [Mounts -> 1..MaxRuns]
  /\ highest \in [Mounts -> 0..MaxEpoch]
  /\ reported \subseteq Points
  /\ sentInDoubt \in BOOLEAN

-----------------------------------------------------------------------------
\* The initial state.

\* Init: an empty bucket, or one whose filesystem was just created. No mount
\* runs.
Init ==
  /\ history = IF Start = "Made"
                 THEN <<[how |-> "Create", image |-> FirstImage(Founder)]>>
                 ELSE <<>>
  /\ pending = {}
  /\ configThere = (Start = "Made")
  /\ creation = [c \in Creators |-> "Idle"]
  /\ running = [p \in Mounts |-> FALSE]
  /\ mode = [p \in Mounts |-> InitialMode(p)]
  /\ fsinfoKnowledge = [p \in Mounts |-> "Known"]
  /\ base = [p \in Mounts |-> 0]
  /\ attemptOpen = [p \in Mounts |-> FALSE]
  /\ tries = [p \in Mounts |-> 0]
  /\ run = [p \in Mounts |-> 1]
  /\ highest = [p \in Mounts |-> 0]
  /\ reported = IF Start = "Made" THEN {Founder} ELSE {}
  /\ sentInDoubt = FALSE

-----------------------------------------------------------------------------
\* Creation (ADR 0067 section 6).

\* Creation c goes to pc.
CreationTo(c, pc) == creation' = [creation EXCEPT ![c] = pc]

\* PutConfig(c): a creation without --resume finds an empty bucket and writes
\* strata-config, which exists for good after it (R4).
PutConfig(c) ==
  /\ c \notin Resumers
  /\ creation[c] = "Idle"
  /\ ~configThere
  /\ Current = NoImage
  /\ configThere' = TRUE
  /\ CreationTo(c, "Judged")
  /\ UNCHANGED <<history, pending, MountVars, reported, sentInDoubt>>

\* Resume(c): a creation with --resume finds strata-config and no fsinfo. An
\* old answer can hide an fsinfo from it (J5).
Resume(c) ==
  /\ c \in Resumers
  /\ creation[c] = "Idle"
  /\ configThere
  /\ Current = NoImage \/ "StaleRead" \in Faults
  /\ CreationTo(c, "Judged")
  /\ UNCHANGED <<history, pending, configThere, MountVars, reported,
                 sentInDoubt>>

\* CreateOK(c): the write of fsinfo takes effect, and its reply arrives.
CreateOK(c) ==
  /\ creation[c] = "Judged"
  /\ ConditionHolds(CreateRequest(c))
  /\ TakeEffect(CreateRequest(c))
  /\ CreationTo(c, "Succeeded")
  /\ reported' = reported \cup {CreatorPoint(c)}
  /\ UNCHANGED <<pending, configThere, MountVars, sentInDoubt>>

\* CreateReplyLost(c): the write takes effect, and its reply is lost.
CreateReplyLost(c) ==
  /\ "ReplyLost" \in Faults
  /\ creation[c] = "Judged"
  /\ ConditionHolds(CreateRequest(c))
  /\ TakeEffect(CreateRequest(c))
  /\ CreationTo(c, "InDoubt")
  /\ UNCHANGED <<pending, configThere, MountVars, reported, sentInDoubt>>

\* CreateRefused(c): the store refuses the write, since there is an fsinfo.
CreateRefused(c) ==
  /\ creation[c] = "Judged"
  /\ ~ConditionHolds(CreateRequest(c))
  /\ CreationTo(c, "InDoubt")
  /\ UNCHANGED <<history, pending, configThere, MountVars, reported,
                 sentInDoubt>>

\* CreateLate(c): the write gets no reply, and stays under way.
CreateLate(c) ==
  /\ "LandsLate" \in Faults
  /\ creation[c] = "Judged"
  /\ pending' = pending \cup {CreateRequest(c)}
  /\ CreationTo(c, "InDoubt")
  /\ UNCHANGED <<history, configThere, MountVars, reported, sentInDoubt>>

\* CreateProbeOurs(c, i): the settling read shows the write of c. The creation
\* reports success.
CreateProbeOurs(c, i) ==
  /\ creation[c] = "InDoubt"
  /\ ImageAt(i).point = CreatorPoint(c)
  /\ CreationTo(c, "Succeeded")
  /\ reported' = reported \cup {CreatorPoint(c)}
  /\ UNCHANGED <<history, pending, configThere, MountVars, sentInDoubt>>

\* CreateProbeUnchanged(c): the read finds no fsinfo. The creation fails, and
\* its write can still take effect.
CreateProbeUnchanged(c) ==
  /\ creation[c] = "InDoubt"
  /\ Current = NoImage \/ "StaleRead" \in Faults
  /\ CreationTo(c, "Failed")
  /\ UNCHANGED <<history, pending, configThere, MountVars, reported,
                 sentInDoubt>>

\* CreateProbeTheirs(c, i): the read shows an fsinfo of another writer.
CreateProbeTheirs(c, i) ==
  /\ creation[c] = "InDoubt"
  /\ ImageAt(i) # NoImage
  /\ ImageAt(i).point # CreatorPoint(c)
  /\ CreationTo(c, "Failed")
  /\ UNCHANGED <<history, pending, configThere, MountVars, reported,
                 sentInDoubt>>

\* CreateProbeFailed(c): the read fails, and the creation ends in doubt.
CreateProbeFailed(c) ==
  /\ "ReadFailed" \in Faults
  /\ creation[c] = "InDoubt"
  /\ CreationTo(c, "Failed")
  /\ UNCHANGED <<history, pending, configThere, MountVars, reported,
                 sentInDoubt>>

-----------------------------------------------------------------------------
\* Load and crash (ADR 0067 section 7).

\* Load(p, i): mount p starts, and a read gives it the version at place i. A
\* writable mount refuses a level that its release does not know. One without
\* the write cache refuses a reservation. A read-only mount loads both.
Load(p, i) ==
  /\ ~running[p]
  /\ ImageAt(i) # NoImage
  /\ (p \in Writables /\ "RefuseHigherLevel" \in Fixes) =>
       ImageAt(i).level <= KnownLevel(p)
  /\ (p \in Writables \ Newer /\ "RefuseReservation" \in Fixes) =>
       ~ImageAt(i).reserved
  /\ running' = [running EXCEPT ![p] = TRUE]
  /\ base' = [base EXCEPT ![p] = ETagOf(i)]
  /\ highest' = [highest EXCEPT ![p] = ImageAt(i).epoch]
  /\ UNCHANGED <<history, pending, CreateVars, mode, fsinfoKnowledge,
                 attemptOpen, tries, run, reported, sentInDoubt>>

\* Crash(p): mount p ends at any point and loses its memory. A write that is
\* under way stays so. The next run is another writer.
Crash(p) ==
  /\ running[p]
  /\ run[p] < MaxRuns
  /\ run' = [run EXCEPT ![p] = run[p] + 1]
  /\ running' = [running EXCEPT ![p] = FALSE]
  /\ mode' = [mode EXCEPT ![p] = InitialMode(p)]
  /\ fsinfoKnowledge' = [fsinfoKnowledge EXCEPT ![p] = "Known"]
  /\ base' = [base EXCEPT ![p] = 0]
  /\ attemptOpen' = [attemptOpen EXCEPT ![p] = FALSE]
  /\ tries' = [tries EXCEPT ![p] = 0]
  /\ highest' = [highest EXCEPT ![p] = 0]
  /\ UNCHANGED <<history, pending, CreateVars, reported, sentInDoubt>>

-----------------------------------------------------------------------------
\* The swap (ADR 0067 section 8).

\* Mount m may send an attempt.
MaySend(m) ==
  /\ running[m]
  /\ mode[m] = "Writable"
  /\ tries[m] < MaxTries
  /\ "SettleFirst" \in Fixes => fsinfoKnowledge[m] = "Known"

\* What every attempt of m changes, whatever its outcome.
CountAttempt(m) ==
  /\ tries' = [tries EXCEPT ![m] = tries[m] + 1]
  /\ highest' = [highest EXCEPT ![m] = highest[m] + 1]
  /\ sentInDoubt' = (sentInDoubt \/ fsinfoKnowledge[m] = "InDoubt")
  /\ UNCHANGED <<CreateVars, running, mode, run>>

\* The event Known to InDoubt. The actions below conjoin it.
SwapUnknown(m) ==
  fsinfoKnowledge' = [fsinfoKnowledge EXCEPT ![m] = "InDoubt"]

\* SwapOK(m, raise): the attempt takes effect, and its reply arrives. It is
\* the base now, and the point is reported as stored.
SwapOK(m, raise) ==
  /\ MaySend(m)
  /\ \E reserve \in ReserveChoices(m) :
       /\ ConditionHolds(SwapRequest(m, raise, reserve))
       /\ TakeEffect(SwapRequest(m, raise, reserve))
  /\ base' = [base EXCEPT ![m] = Len(history) + 1]
  /\ fsinfoKnowledge' = [fsinfoKnowledge EXCEPT ![m] = "Known"]
  /\ attemptOpen' = [attemptOpen EXCEPT ![m] = FALSE]
  /\ reported' = reported \cup {AttemptPoint(m)}
  /\ CountAttempt(m)
  /\ UNCHANGED pending

\* SwapReplyLost(m, raise): the attempt takes effect, and its reply is lost.
SwapReplyLost(m, raise) ==
  /\ "ReplyLost" \in Faults
  /\ MaySend(m)
  /\ \E reserve \in ReserveChoices(m) :
       /\ ConditionHolds(SwapRequest(m, raise, reserve))
       /\ TakeEffect(SwapRequest(m, raise, reserve))
  /\ SwapUnknown(m)
  /\ attemptOpen' = [attemptOpen EXCEPT ![m] = TRUE]
  /\ CountAttempt(m)
  /\ UNCHANGED <<pending, base, reported>>

\* SwapRefused(m, raise): the store refuses the attempt with a 412. It never
\* takes effect, so it does not matter if it would take a reservation. The mount
\* does not trust the reply, and is in doubt.
SwapRefused(m, raise) ==
  /\ MaySend(m)
  /\ ~ConditionHolds(SwapRequest(m, raise, FALSE))
  /\ SwapUnknown(m)
  /\ attemptOpen' = [attemptOpen EXCEPT ![m] = TRUE]
  /\ CountAttempt(m)
  /\ UNCHANGED <<history, pending, base, reported>>

\* SwapLate(m, raise): the attempt gets no reply, and stays under way (#141).
SwapLate(m, raise) ==
  /\ "LandsLate" \in Faults
  /\ MaySend(m)
  /\ \E reserve \in ReserveChoices(m) :
       pending' = pending \cup {SwapRequest(m, raise, reserve)}
  /\ SwapUnknown(m)
  /\ attemptOpen' = [attemptOpen EXCEPT ![m] = TRUE]
  /\ CountAttempt(m)
  /\ UNCHANGED <<history, base, reported>>

\* Land(q): a write that was under way takes effect. Its sender can have
\* settled its doubt, sent another attempt, or crashed since.
Land(q) ==
  /\ ConditionHolds(q)
  /\ TakeEffect(q)
  /\ pending' = pending \ {q}
  /\ UNCHANGED <<CreateVars, MountVars, reported, sentInDoubt>>

-----------------------------------------------------------------------------
\* The verdicts (ADR 0067 section 8).

\* What the version at place i tells mount m. The first row of the table that
\* fits decides.
Verdict(m, i) ==
  LET x == ImageAt(i)
      b == BaseImage(m)
  IN IF x = NoImage THEN "Theirs"
     ELSE IF x.level > KnownLevel(m) THEN "Theirs"
     ELSE IF attemptOpen[m] /\ x.point = <<m, run[m], tries[m]>> THEN "Ours"
     ELSE IF x.point = b.point THEN "Unchanged"
     ELSE IF x.epoch < b.epoch THEN "Older"
     ELSE IF /\ "EarlierVerdict" \in Fixes
             /\ IsOwn(m, x)
             /\ x.epoch > b.epoch THEN "Earlier"
     ELSE "Theirs"

\* Mount m reads fsinfo, and v is the verdict on the version at place i. In
\* doubt this is the settling read. In Known it is the idle read of ADR 0067
\* section 9. A mount that diverged reads no more.
Probe(m, i, v) ==
  /\ running[m]
  /\ mode[m] = "Writable"
  /\ Verdict(m, i) = v

\* The version at place i is the base of m now, and the doubt is over.
TakeBase(m, i) ==
  /\ base' = [base EXCEPT ![m] = ETagOf(i)]
  /\ fsinfoKnowledge' = [fsinfoKnowledge EXCEPT ![m] = "Known"]
  /\ attemptOpen' = [attemptOpen EXCEPT ![m] = FALSE]
  /\ UNCHANGED <<history, pending, CreateVars, running, mode, tries, run,
                 highest, sentInDoubt>>

\* ProbeOurs(m, i): the attempt is stored, and its point is reported.
ProbeOurs(m, i) ==
  /\ Probe(m, i, "Ours")
  /\ TakeBase(m, i)
  /\ reported' = reported \cup {ImageAt(i).point}

\* ProbeUnchanged(m, i): the base is still there. The mount takes the ETag.
\* The attempt can still take effect later.
ProbeUnchanged(m, i) ==
  /\ Probe(m, i, "Unchanged")
  /\ TakeBase(m, i)
  /\ UNCHANGED reported

\* ProbeEarlier(m, i): an earlier attempt of this run took effect late. It is
\* the base now. No point is reported because of it.
ProbeEarlier(m, i) ==
  /\ Probe(m, i, "Earlier")
  /\ TakeBase(m, i)
  /\ UNCHANGED reported

\* ProbeOlder(m, i): fsinfo is older than the base. The mount is in doubt, or
\* stays so, and writes nothing.
ProbeOlder(m, i) ==
  /\ Probe(m, i, "Older")
  /\ SwapUnknown(m)
  /\ UNCHANGED <<history, pending, CreateVars, running, mode, base,
                 attemptOpen, tries, run, highest, reported, sentInDoubt>>

\* The mount mode's event, Writable to Diverged. ProbeTheirs conjoins it.
Diverge(m) == mode' = [mode EXCEPT ![m] = "Diverged"]

\* ProbeTheirs(m, i): another writer's fsinfo, one of a level that the release
\* does not know, or none. The mount diverges, and stays in doubt.
ProbeTheirs(m, i) ==
  /\ Probe(m, i, "Theirs")
  /\ SwapUnknown(m)
  /\ Diverge(m)
  /\ UNCHANGED <<history, pending, CreateVars, running, base, attemptOpen,
                 tries, run, highest, reported, sentInDoubt>>

-----------------------------------------------------------------------------
\* The read-only mount (ADR 0067 section 9).

\* Refresh(r, i): read-only mount r reads the version at place i and moves to
\* it. Whatever else it finds changes nothing, and has no action.
Refresh(r, i) ==
  /\ running[r]
  /\ ImageAt(i) # NoImage
  /\ IF "ReaderEpochCheck" \in Fixes
       THEN ImageAt(i).epoch > BaseImage(r).epoch
       ELSE ImageAt(i).point # BaseImage(r).point
  /\ ImageAt(i).level >= BaseImage(r).level
  /\ base' = [base EXCEPT ![r] = ETagOf(i)]
  /\ highest' = [highest EXCEPT ![r] =
                   IF ImageAt(i).epoch > highest[r]
                     THEN ImageAt(i).epoch
                     ELSE highest[r]]
  /\ UNCHANGED <<history, pending, CreateVars, running, mode, fsinfoKnowledge,
                 attemptOpen, tries, run, reported, sentInDoubt>>

-----------------------------------------------------------------------------
\* Somebody outside strata.

\* Restore(i): somebody puts the version at place i back (J13). With "Fresh"
\* it can be the current one, which then has another ETag.
Restore(i) ==
  /\ "Restore" \in Faults
  /\ Meddles < MaxMeddles
  /\ ImageAt(i) # NoImage
  /\ ImageAt(i) # Current \/ ETagKind = "Fresh"
  /\ history' = Append(history, [how |-> "Restore", image |-> ImageAt(i)])
  /\ UNCHANGED <<pending, CreateVars, MountVars, reported, sentInDoubt>>

\* Remove: somebody removes fsinfo.
Remove ==
  /\ "Remove" \in Faults
  /\ Meddles < MaxMeddles
  /\ Current # NoImage
  /\ history' = Append(history, [how |-> "Remove", image |-> NoImage])
  /\ UNCHANGED <<pending, CreateVars, MountVars, reported, sentInDoubt>>

-----------------------------------------------------------------------------
\* The specification.

Next ==
  \/ \E c \in Creators :
       \/ PutConfig(c)
       \/ Resume(c)
       \/ CreateOK(c)
       \/ CreateReplyLost(c)
       \/ CreateRefused(c)
       \/ CreateLate(c)
       \/ CreateProbeUnchanged(c)
       \/ CreateProbeFailed(c)
  \/ \E c \in Creators, i \in Reads :
       \/ CreateProbeOurs(c, i)
       \/ CreateProbeTheirs(c, i)
  \/ \E p \in Mounts, i \in Reads : Load(p, i)
  \/ \E p \in Mounts : Crash(p)
  \/ \E m \in Writables :
       \E raise \in RaiseChoices(m) :
         \/ SwapOK(m, raise)
         \/ SwapReplyLost(m, raise)
         \/ SwapRefused(m, raise)
         \/ SwapLate(m, raise)
  \/ \E q \in pending : Land(q)
  \/ \E m \in Writables, i \in Reads :
       \/ ProbeOurs(m, i)
       \/ ProbeUnchanged(m, i)
       \/ ProbeEarlier(m, i)
       \/ ProbeOlder(m, i)
       \/ ProbeTheirs(m, i)
  \/ \E r \in Readers, i \in Reads : Refresh(r, i)
  \/ \E i \in 1..Len(history) : Restore(i)
  \/ Remove

Spec == Init /\ [][Next]_Vars

-----------------------------------------------------------------------------
\* Properties (ADR 0067 section 11).

\* No creation replaces an fsinfo, and at most one creation reports success,
\* unless fsinfo was removed.
OneCreation ==
  /\ \A i \in 1..Len(history) :
       history[i].how = "Create" =>
         (i = 1 \/ history[i - 1].how = "Remove")
  /\ \/ Cardinality({c \in Creators : creation[c] = "Succeeded"}) <= 1
     \/ \E i \in 1..Len(history) : history[i].how = "Remove"

\* Each fsinfo that a swap stored has a higher epoch than the one it replaced.
EpochRises ==
  \A i \in 2..Len(history) :
    history[i].how = "Swap" => ImageAt(i).epoch > ImageAt(i - 1).epoch

\* A point that was reported as stored is the active root or an ancestor of
\* it, unless somebody restored or removed fsinfo after the point was stored
\* (J9).
NoLostPoint ==
  \A i \in 1..Len(history) :
    (ImageAt(i).point \in reported /\ ~MeddledAfter(i)) =>
      ImageAt(i).point \in Current.holds

\* After the base of m was stored, another writer stored an fsinfo, or somebody
\* restored or removed one. An earlier run of m is another writer. A restored
\* base counts from its restore with "Fresh", and from its first storing with
\* "Content" (J8).
Overtaken(m) ==
  \E j \in (base[m] + 1)..Len(history) :
    \/ history[j].how \in Meddlings
    \/ ~IsOwn(m, ImageAt(j))

\* A mount diverges only if it was overtaken. If reads can give old versions,
\* a restore or a removal at any time also explains it (J8).
NoSelfDivergence ==
  \A m \in Writables :
    mode[m] = "Diverged" =>
      (Overtaken(m) \/ ("StaleRead" \in Faults /\ Meddles > 0))

\* The epoch that one run of a read-only mount serves never falls.
ReaderNeverBack ==
  \A r \in Readers : running[r] => BaseImage(r).epoch >= highest[r]

\* No attempt was sent in doubt.
InDoubtWritesNothing == ~sentInDoubt

\* No swap stored a lower level than the one it replaced. So the level falls
\* only if somebody restores or removes fsinfo (J9).
LevelNeverFalls ==
  \A i \in 2..Len(history) :
    history[i].how = "Swap" => ImageAt(i).level >= ImageAt(i - 1).level

\* No release stored an fsinfo of a level above those that it knows.
OlderNeverWrites ==
  \A i \in 1..Len(history) :
    history[i].how \in {"Create", "Swap"} =>
      ImageAt(i).level <= KnownLevel(ImageAt(i).point[1])

\* No swap of a mount without the write cache replaced an fsinfo that has a
\* reservation (J15; ADR 0074 section 5).
ReservedIsRefused ==
  \A i \in 2..Len(history) :
    (history[i].how = "Swap" /\ ImageAt(i - 1).reserved) =>
      ImageAt(i).point[1] \in Newer

=============================================================================
