-------------------------- MODULE ConsistencyPoint --------------------------
\* How a call gets the old blocks that its change needs, how a consistency
\* point stores all changes up to one moment, and what is known after a failure
\* (ADR 0068 sections 3 to 6, 9 and 11; ADR 0065 sections 6 and 16). It was
\* written before the code, as ADR 0013 sections 1 and 8 ask. It must show:
\*   - that a root in the bucket names only blocks that are there
\*     (RootIsStored);
\*   - that a stored root is the state after all steps up to one moment
\*     (StoredIsOneState);
\*   - that a point never needs an old block that its set does not hold
\*     (HeldIsEnough);
\*   - that a call that was refused has changed nothing
\*     (RefusedChangesNothing);
\*   - that a change is durable once its call got nil (AnsweredIsDurable);
\*   - that no change is forgotten while the process runs (NothingForgotten);
\*   - and that no number is given out while a view, a set or a possible late
\*     attempt of the running process names its old object (NumberFree; J7).
\* docs/vocabulary.md, V16 and V18, gives every name.
\*
\* Checked against 9fba2b6 and the code of part P6c of ADR 0068 on top of it,
\* which had no commit yet.
\* Revised: 2026-12-28 -- comments only. The first trace pass, made by reading
\*   internal/change and internal/point. The module came before that code, and
\*   until now this place said so. docs/tla/trace.tsv has 35 rows for it now.
\*   Three places where the code has more steps than an action:
\*   - The driver fires End or GiveBack of the phase first, and changes the sets
\*     in a hold of their gate after that. Only the driver starts a point, and it
\*     does both before it starts anything else. So the two are one action.
\*   - The code drops blocks only in the last part of the letting go. A part of
\*     LetGo here drops at once, so the model keeps less (ADR 0068 section 3).
\*   - The code gives Reply before the letting go. Reply needs only End here.
\*   One place where it has fewer: an idle Refresh that finds another writer takes
\*   the phase from Idle to Stopped at once. That is IdleDoubt and then Settle here.
\*   No action, variable, property or configuration moved.
\*
\* Without a Go symbol, and so without a row
\*   - Lose: something outside strata damages the bucket.
\*   - Crash: the process ends, at any point. The new process begins as in Init.
\* Swap("Late") has no code of its own either: the store applies an attempt that
\* strata no longer waits for. The rows of Swap are for its other outcomes.
\*
\* Scope
\*   - One mount, in up to MaxCrashes + 1 processes, one after the other.
\*   - Directory A, with the places 0 to 3. A place stands for the hash of one
\*     name. A leaf holds at most two names. At first A has a name at each
\*     place, in the leaves {0, 1}, {2} and {3}. So leaves can join, and the
\*     range of one can grow into an emptied half (ADR 0066 section 3).
\*   - Directory B, with the place 4, which is empty at first.
\*   - Six inode numbers, two to a block of the inode file. 1, 2, 3 and 5 are in
\*     use at first.
\*   - The calls in Calls, each at most once: a removal, a creation, a move from
\*     A to B, and a change of attributes.
\*   - A block that is lost, a failed upload, a swap with its five outcomes, a
\*     doubt with and without a sealed set, and a crash.
\*
\* Leaves out
\*   - The data of files, their trees, and reads. TreeData.tla has them.
\*   - The budget, the permits, the times, and the store health. Before the step of
\*     a call they hold it back or refuse it. After its step, a call that waits too
\*     long gets an error, and its change stays (J9).
\*   - Nodes, and the records of the directories themselves (J2).
\*   - The walk upward of a move, and the move lock.
\*   - A second writer, but for a late attempt of an earlier process of this
\*     mount, which makes the mount diverge (J11).
\*   - An end that comes beside a running point, by Ended of ADR 0068 section 10,
\*     and the mode Halted. After Stopped nothing more is stored.
\*   - COMMIT. It waits as a call does whose change is the newest one.
\*   - A clean stop.
\*
\* Where this meets FsinfoSwap.tla: by argument only, and TLC does not check it.
\* That module shows which outcomes one attempt can have. Swap and Settle here
\* take those outcomes as given. One of them is used most: an attempt names the
\* ETag of its base, so once any attempt takes effect, no other one from before
\* it can (SwapIfMatch there). So Swap empties pending.
\*
\* Reductions (ADR 0013 section 4)
\*   R1.  Fetch gets all blocks of a look in one action. Their reads touch only
\*        the memory of the call, and a loss is for good. So successful reads
\*        move back to the first of them. If one of them fails, the call is
\*        refused and drops the others, or takes another number.
\*   R2.  StoreBlock uploads the blocks in one fixed order. Uploads of different
\*        keys commute, and only two things look at uploaded: the swap, which
\*        wants all of them, and RootIsStored.
\*   R3.  The trees are built in no action of their own. Splice, Check and Edit
\*        read the sealed changes and the stored root, which do not change until
\*        End or GiveBack, and held blocks. HeldIsEnough looks at these in every
\*        state in which the point can still build, so also after each LetGo.
\*        The event Upload moves to the first StoreBlock. A point without a new
\*        block goes from Building to its swap.
\*   R4.  An attempt is one action from its making to its outcome, as R1 of
\*        FsinfoSwap.tla. A read that fails, or that gives an older fsinfo,
\*        leaves the doubt as it was, and has no action.
\*   R5.  End drops at once what the new root does not name. No step and no
\*        point asks for such a block, so nobody can tell this from a LetGo.
\*   R6.  Lose takes only blocks of the stored root. Only those are asked for. A
\*        loss before a block is in the stored root moves to the End that puts it
\*        there. If a call still wants a block of an older root, its loss could
\*        only refuse the call.
\*
\* Assumptions (judgement calls, not requirements)
\*   J1.  Two names to a leaf, two records to a block and six ranges stand for
\*        the real sizes. A name of A has one size, so a range fits by its count.
\*   J2.  Nodes, and the records of A and B, are taken as held and readable. So
\*        the model cannot show a node with one child, a join at a higher level,
\*        or a lost node. The tests of ADR 0068 section 14, 2 must.
\*   J3.  A block is named by its content, so two equal blocks are one. The
\*        record of a creation has always the same content. Real ones differ by
\*        their generation.
\*   J4.  RootIsStored counts a lost block as stored. The loss is damage from
\*        outside. Whether the design comes through it is what HeldIsEnough says.
\*   J5.  A name that came and went stays in a set as a change to no name. The
\*        code leaves nothing behind (ADR 0068 section 13). So the model asks for
\*        more blocks than the code, and never for fewer.
\*   J6.  The placer offers each number that the mask for Learn allows, at once.
\*        That has every number that Give brings back, and more. It offers the
\*        lowest one whose block can be read. The real order (ADR 0065 section 7)
\*        decides which number a creation gets, and not whether it is free.
\*   J7.  NumberFree counts the attempts of the running process only. An attempt
\*        of an earlier process can also still take effect, and can name an object
\*        at a number that this process gives out. This process cannot know that.
\*        Only one of the two can ever be durable, since both attempts name the
\*        same base: if the old one takes effect, this mount diverges and stores
\*        nothing more, and if this mount stores a point, the old one is refused.
\*        Nobody was told that the old object is durable. This is what stays open
\*        of #141. ConsistencyPoint_CrashReuse has this case. That the old attempt
\*        is refused there is a rule of Swap, and not something that TLC finds.
\*   J8.  LateNumberWaits holds a number back only if an attempt was sent that
\*        names it. ADR 0065 section 6 holds it back for every creation that a
\*        point has sealed, also if no upload got through. So the code gives out
\*        fewer numbers than the model.
\*   J9.  Two kinds of errors have no action. Before its step, a call can be
\*        refused for the time, the room, a permit, or a fetch that failed for
\*        another reason. It drops what it has, as in Refuse, and has changed
\*        nothing. After its step, a call that waits for a point can get an error:
\*        after 2 minutes, or when the mount ends (ADR 0068 sections 9, 10 and 12).
\*        Its change stays in its set, as for a call that still waits, and can
\*        become durable. RefusedChangesNothing does not speak of such a call. A
\*        step can come here while the store is Failing. The code allows less.
\*   J10. A refused call, and one that a crash cut, is not sent again. The second
\*        try is another call of Calls.
\*   J11. Swap("Diverged") needs an fsinfo of an earlier process. That of another
\*        mount would end this one in the same way, and FsinfoSwap.tla has it.
\*   J12. StoredIsOneState leaves out an fsinfo of an earlier process. The steps
\*        of that process are not in history any more. It was checked when the
\*        attempt was sent, since the property looks at pending too.
\*   J13. What a missing rule means. Without FetchBeforeStep, a call makes its
\*        change first and fetches then. If a block is lost, it gets an error
\*        after its change. Without LastLookInHold, a call has what its first look
\*        named, and does what that look decided. It can then write over a change
\*        that it never saw, and that change is in no set any more (Overwritten).
\*        Without LetGoInOneHold, a step can come between the judging of a block
\*        and its dropping. Without StoreBeforeSwap, the swap waits for no upload.
\*   J14. If HeldIsEnough does not hold, the model goes on as if the point had the
\*        block. The code logs a fault, and fetches it or halts (ADR 0068 section
\*        5). So a configuration for another property is not cut short.
\*   J15. "Whole" makes one part of LetGo out of all blocks. The code may do that,
\*        since no rule sets the size of a part. It keeps a configuration small.
\*   J16. The bounds and the tiers of the configurations are judgement calls. No
\*        configuration uses symmetry or a state constraint.

EXTENDS Naturals, FiniteSets, Sequences

CONSTANTS
  Calls,       \* the calls, by name
  Fixes,       \* the rules a configuration includes (ADR 0013 section 7)
  Faults,      \* what can go wrong at the store
  Parts,       \* "Single" or "Whole" (J15)
  MaxLosses,   \* bound: the lost blocks
  MaxCrashes   \* bound: the crashes

\* What the Fixes members mean. Each is a rule of the design, and the code has all
\* of them: docs/vocabulary.md, V18, says where. J13 says what is meant without
\* some of them.
\*   FetchBeforeStep: a call has every old block that its change needs before it
\*     changes anything (ADR 0068 section 3).
\*   LastLookInHold: the last look is made in the hold that makes the change
\*     (section 3).
\*   HoldJoinBlocks: a step holds the blocks that could now join (section 3, the
\*     fifth row of its table).
\*   HoldGrownBlocks: a step holds the blocks whose range grows into an emptied
\*     half (section 3, the sixth row).
\*   EndKeepsBlocks: the end of a point keeps the blocks of both sets and the new
\*     ones (section 3). Without it, it keeps those of the live set.
\*   LetGoInOneHold: a block is judged and dropped in one hold (section 3).
\*   JudgeSealedAlone: after a seal, a block is judged with the changes of the
\*     sealed set alone (section 3). Without it, with those of both sets.
\*   StoreBeforeSwap: the swap comes only after every Store gave nil (section 4).
\*   LateNumberWaits: a number that a possible late attempt of the running process
\*     names is not given out (ADR 0065 sections 6 and 16; J7).
AllFixes == {"FetchBeforeStep", "LastLookInHold", "HoldJoinBlocks",
             "HoldGrownBlocks", "EndKeepsBlocks", "LetGoInOneHold",
             "JudgeSealedAlone", "StoreBeforeSwap", "LateNumberWaits"}

\* What the Faults members allow:
\*   StoreFails: an upload fails, and the point ends.
\*   NotStored: the swap ends as not stored. The attempt can still take effect.
\*   InDoubt: the swap ends in doubt. The attempt can still take effect.
\*   IdleDoubt: the read of an idle mount ends in doubt.
AllFaults == {"StoreFails", "NotStored", "InDoubt", "IdleDoubt"}

\* The digit in the name of a call is a place. Too marks a second call that does
\* the same. Move3 takes the name at place 3 to place 4, in directory B.
Removals  == {"Remove0", "Remove0Too", "Remove2", "Remove4"}
Creations == {"Create2", "Create4", "Create4Too"}
AllCalls  == Removals \cup Creations \cup {"Move3", "Chmod"}

ASSUME
  /\ Calls \subseteq AllCalls
  /\ Fixes \subseteq AllFixes
  /\ Faults \subseteq AllFaults
  /\ Parts \in {"Single", "Whole"}
  /\ MaxLosses \in Nat
  /\ MaxCrashes \in Nat

VARIABLES
  \* The calls. All of it is memory.
  pc,          \* where each call has got to (TypeOK has the strings)
  number,      \* the inode number that it is about, or that it took. 0 is none
  asked,       \* the old blocks that its last look named, not fetched yet
  got,         \* the old blocks that it has fetched
  \* The sets, the held blocks and the stored root. All of it is memory.
  stored,      \* the last root that this process knows to be durable
  live,        \* the changes since the last seal
  sealed,      \* the changes that a point is storing
  hasSealed,   \* there is a sealed set
  toJudge,     \* the blocks that End kept and that no LetGo has judged yet
  condemned,   \* without LetGoInOneHold: judged as not needed, not dropped yet
  \* The point.
  phase,       \* the machine of ADR 0068 section 10 (V16)
  outcome,     \* of the attempt of this point: "None", "Stored", "NotStored"
  \* The root in the bucket.
  durable,     \* the durable root
  inBucket,    \* the root that fsinfo names. v0.3 moves both together
  seen,        \* whose fsinfo that is: "Base", "Open", "Earlier", "Theirs"
  pending,     \* the attempts without a reply that can still take effect
  \* The blocks in the bucket.
  uploaded,    \* those that were uploaded
  lost,        \* those that nobody can read any more
  \* The run.
  history,     \* a ghost: the state after each step of this process, in order
  crashes      \* how many processes ended

-----------------------------------------------------------------------------
\* Values.

Places  == 0..4
NoPlace == 5
Numbers == 1..6

\* The block of the inode file that has the record of number n.
SlotOf(n) == (n + 1) \div 2

\* The values of a record: free, as it was at first, with changed attributes,
\* and made by a call.
Free    == 0
Plain   == 1
Altered == 2
Made    == 3

\* In a set: it does not change this name or record.
Same == 9

\* The number whose attributes Chmod changes. It has a name at place 2.
ChmodNumber == 3

\* The place that loses its name by call c.
Source(c) ==
  CASE c \in {"Remove0", "Remove0Too"} -> 0
    [] c = "Remove2" -> 2
    [] c = "Move3" -> 3
    [] c = "Remove4" -> 4
    [] OTHER -> NoPlace

\* The place that gets a name by call c.
Goal(c) ==
  CASE c = "Create2" -> 2
    [] c \in {"Create4", "Create4Too", "Move3"} -> 4
    [] OTHER -> NoPlace

Touched(c) == {Source(c), Goal(c)} \cap Places

-----------------------------------------------------------------------------
\* The tree of a directory (ADR 0066 section 3). names gives the number at each
\* place, and 0 for no name.

\* The ranges of A, each with its two halves, and the one range of B.
Ranges == {{0, 1, 2, 3}, {0, 1, 2}, {0, 1}, {2}, {3}, {4}}

LeafLimit == 2

EntriesIn(names, R) == {<<p, names[p]>> : p \in {q \in R : names[q] # 0}}

Fits(names, R) == Cardinality(EntriesIn(names, R)) <= LeafLimit

\* The longest ranges that fit and hold a name. Each is one leaf.
Cells(names) ==
  {R \in Ranges :
     /\ EntriesIn(names, R) # {}
     /\ Fits(names, R)
     /\ \A S \in Ranges : (R \subseteq S /\ S # R) => ~Fits(names, S)}

\* The longest range around place p that fits. It can be without a name.
LongestFit(names, p) ==
  CHOOSE R \in Ranges :
    /\ p \in R
    /\ Fits(names, R)
    /\ \A S \in Ranges : (p \in S /\ Fits(names, S)) => S \subseteq R

\* A block is its kind and what it holds. A leaf does not hold its own range, so
\* a leaf whose range alone grows stays the same block (ADR 0066 section 11).
Leaf(names, R) == <<"Name", EntriesIn(names, R)>>

\* The blocks of the inode file with the records of the numbers in ns. A block
\* without a record in use is a hole.
RecordBlocks(records, ns) ==
  LET inUse == {n \in Numbers : records[n] # Free}
      slots == {SlotOf(n) : n \in ns} \cap {SlotOf(n) : n \in inUse}
  IN {<<"Record", {<<n, records[n]>> : n \in {m \in inUse : SlotOf(m) = k}}>> :
        k \in slots}

\* All blocks that root r names.
BlocksOf(r) ==
  {Leaf(r.names, R) : R \in Cells(r.names)}
    \cup RecordBlocks(r.records, Numbers)

\* The members of s are blocks. This is no set of all blocks, which would be huge.
Index == 0..6
AreBlocks(s) ==
  \A b \in s : b[1] \in {"Name", "Record"} /\ b[2] \subseteq (Index \X Index)

-----------------------------------------------------------------------------
\* Roots and sets. A root has names, records, and the ghost holds: the calls
\* whose changes it has. A set has the same for its changes, and the old blocks
\* that it holds.

FirstRoot ==
  [names   |-> [p \in Places |-> CASE p = 0 -> 1
                                   [] p = 1 -> 2
                                   [] p = 2 -> 3
                                   [] p = 3 -> 5
                                   [] OTHER -> 0],
   records |-> [n \in Numbers |-> IF n \in {1, 2, 3, 5} THEN Plain ELSE Free],
   holds   |-> {}]

NoChanges ==
  [names   |-> [p \in Places |-> Same],
   records |-> [n \in Numbers |-> Same],
   held    |-> {},
   holds   |-> {}]

\* The change of call c, about number num, as a set.
Step(c, num) ==
  [names   |-> [p \in Places |-> IF p = Source(c) THEN 0
                                 ELSE IF p = Goal(c) THEN num
                                 ELSE Same],
   records |-> [n \in Numbers |-> IF n # num THEN Same
                                  ELSE IF c \in Removals THEN Free
                                  ELSE IF c \in Creations THEN Made
                                  ELSE Altered],
   held    |-> {},
   holds   |-> {c}]

\* Root r with the changes of set s.
Merge(r, s) ==
  [names   |-> [p \in Places |-> IF s.names[p] = Same
                                   THEN r.names[p] ELSE s.names[p]],
   records |-> [n \in Numbers |-> IF s.records[n] = Same
                                    THEN r.records[n] ELSE s.records[n]],
   holds   |-> r.holds \cup s.holds]

\* Set above over set below, as one set.
Over(below, above) ==
  [names   |-> [p \in Places |-> IF above.names[p] = Same
                                   THEN below.names[p] ELSE above.names[p]],
   records |-> [n \in Numbers |-> IF above.records[n] = Same
                                    THEN below.records[n] ELSE above.records[n]],
   held    |-> below.held \cup above.held,
   holds   |-> below.holds \cup above.holds]

ChangedPlaces(s)  == {p \in Places : s.names[p] # Same}
ChangedNumbers(s) == {n \in Numbers : s.records[n] # Same}

SealedView == Merge(stored, sealed)     \* also the new root of a point
NewestView == Merge(SealedView, live)

-----------------------------------------------------------------------------
\* What a step needs, and what a point asks for. The two are defined apart.

\* The old leaves that a change at place p needs. old has the names of the
\* stored root, and after those after the change (ADR 0068 section 3, the table;
\* section 13, Missing). They are all that meet the longest range around p that
\* fits after the change: the way to p, those whose range alone grows, and those
\* that join.
NeedAt(old, after, p) ==
  LET R      == LongestFit(after, p)
      way    == {C \in Cells(old) : p \in C}
      others == {C \in Cells(old) : p \notin C /\ C \cap R # {}}
      grown  == {C \in others : EntriesIn(old, C) = EntriesIn(after, R)}
      join   == others \ grown
      taken  == way
                  \cup (IF "HoldGrownBlocks" \in Fixes THEN grown ELSE {})
                  \cup (IF "HoldJoinBlocks" \in Fixes THEN join ELSE {})
  IN {Leaf(old, C) : C \in taken}

\* The old blocks of root r for changes at these places and of these records, if
\* view is the state after them.
NeedsOf(r, view, places, numbers) ==
  UNION {NeedAt(r.names, view.names, p) : p \in places}
    \cup RecordBlocks(r.records, numbers)

\* The old blocks that a point on root r with the changes of set s asks for
\* (ADR 0066 section 11, the table): the way to each change, and each leaf that a
\* new leaf takes in. A leaf whose range alone grows is not read.
Asks(r, s) ==
  LET after == Merge(r, s)
      read  == {C \in Cells(r.names) :
                  \/ C \cap ChangedPlaces(s) # {}
                  \/ \E R \in Cells(after.names) :
                       /\ C \cap R # {}
                       /\ EntriesIn(r.names, C) # EntriesIn(after.names, R)}
  IN {Leaf(r.names, C) : C \in read}
       \cup RecordBlocks(r.records, ChangedNumbers(s))

-----------------------------------------------------------------------------
\* Calls.

\* Call c, about number num, can be made in this view.
Possible(c, view, num) ==
  /\ num # 0
  /\ Source(c) \in Places => view.names[Source(c)] = num
  /\ Goal(c) \in Places => view.names[Goal(c)] = 0
  /\ c = "Chmod" => view.records[num] = Plain

\* The number that call c, which is no creation, finds now.
FoundNow(c) ==
  IF Source(c) \in Places THEN NewestView.names[Source(c)] ELSE ChmodNumber

\* The number that a look of call c uses now, after its first one.
NumberNow(c) == IF c \in Creations THEN number[c] ELSE FoundNow(c)

\* The old blocks that call c needs now. A step is judged against the stored
\* root, with the changes of both sets and with itself.
NeedsFor(c, num) ==
  NeedsOf(stored, Merge(NewestView, Step(c, num)), Touched(c), {num})

\* The blocks that call c finds held.
HeldFor(c) == live.held \cup sealed.held \cup got[c]

\* The roots beside the three views that can be, or can still become, the root in
\* the bucket by an attempt of this process.
LateRoots ==
  {q.root : q \in {a \in pending : a.from # "Theirs"}}
    \cup (IF seen = "Theirs" THEN {} ELSE {durable})

\* The numbers that the mask for Learn allows, but for those that calls hold: free
\* in the newest state, in what a point has sealed and in the stored root, and in
\* each possible late attempt of this process (ADR 0065 sections 6 and 16; J6 to
\* J8).
Unused ==
  LET views == {stored, SealedView, NewestView}
      late  == IF "LateNumberWaits" \in Fixes THEN LateRoots ELSE {}
  IN {n \in Numbers : \A r \in views \cup late : r.records[n] = Free}

\* The numbers that running creations hold and have not used yet.
Taken ==
  {number[c] : c \in {d \in Calls \cap Creations : pc[d] = "Looked"}} \ {0}

\* The number that the placer gives creation c: the lowest one whose block can be
\* read (J6). 0 if there is none. A creation that looks again gives its own back.
PickFor(c) ==
  LET mine == IF pc[c] = "Looked" THEN {number[c]} ELSE {}
      good == {n \in Unused \ (Taken \ mine) :
                 RecordBlocks(stored.records, {n}) \cap (lost \ HeldFor(c)) = {}}
  IN IF good = {}
       THEN 0
       ELSE CHOOSE n \in good : \A m \in good : n <= m

\* A call that has looked must look again: a block is missing now, or the block
\* of the number of a creation is lost, so that it needs another number.
MustLookAgain(c) ==
  /\ pc[c] = "Looked"
  /\ number[c] # 0
  /\ \/ /\ asked[c] = {}
        /\ Possible(c, NewestView, NumberNow(c))
        /\ ~(NeedsFor(c, NumberNow(c)) \subseteq HeldFor(c))
     \/ /\ c \in Creations
        /\ \E b \in asked[c] \cap lost : b[1] = "Record"

\* The creations whose name call c writes over without having seen it (J13). With
\* LastLookInHold there is none.
Overwritten(c, num) ==
  LET blind == {p \in Touched(c) :
                  NewestView.names[p] # (IF p = Source(c) THEN num ELSE 0)}
  IN {d \in (Calls \cap Creations) \ {c} :
        /\ pc[d] # "Looked"
        /\ number[d] # 0
        /\ \E p \in blind : NewestView.names[p] = number[d]}

\* All calls that are at one place go to another.
MoveCalls(here, there) ==
  pc' = [c \in Calls |-> IF pc[c] = here THEN there ELSE pc[c]]

CallVars   == <<pc, number, asked, got>>
SetVars    == <<stored, live, sealed, hasSealed, toJudge, condemned>>
PointVars  == <<phase, outcome>>
BucketVars == <<durable, inBucket, seen, pending>>
ObjectVars == <<uploaded, lost>>
RunVars    == <<history, crashes>>
Vars       == <<CallVars, SetVars, PointVars, BucketVars, ObjectVars, RunVars>>

-----------------------------------------------------------------------------
\* Types.

RootOK(r) ==
  /\ r.names \in [Places -> Index]
  /\ r.records \in [Numbers -> {Free, Plain, Altered, Made}]
  /\ r.holds \subseteq Calls

SetOK(s) ==
  /\ s.names \in [Places -> Index \cup {Same}]
  /\ s.records \in [Numbers -> {Free, Plain, Altered, Made, Same}]
  /\ AreBlocks(s.held)
  /\ s.holds \subseteq Calls

TypeOK ==
  /\ pc \in [Calls -> {"Idle", "Looked", "InLive", "InSealed", "InRoot",
                       "Answered", "Refused", "Cut"}]
  /\ number \in [Calls -> Index]
  /\ \A c \in Calls : AreBlocks(asked[c]) /\ AreBlocks(got[c])
  /\ RootOK(stored)
  /\ SetOK(live)
  /\ SetOK(sealed)
  /\ hasSealed \in BOOLEAN
  /\ ~hasSealed => sealed = NoChanges
  /\ AreBlocks(toJudge)
  /\ AreBlocks(condemned)
  /\ phase \in {"Idle", "Building", "Storing", "Swapping", "Doubt", "Stopped"}
  /\ outcome \in {"None", "Stored", "NotStored"}
  /\ RootOK(durable)
  /\ RootOK(inBucket)
  /\ seen \in {"Base", "Open", "Earlier", "Theirs"}
  /\ \A a \in pending : RootOK(a.root) /\ a.from \in {"Open", "Earlier", "Theirs"}
  /\ AreBlocks(uploaded)
  /\ lost \subseteq uploaded
  /\ Len(history) > 0
  /\ \A i \in 1..Len(history) : RootOK(history[i])
  /\ crashes \in 0..MaxCrashes

-----------------------------------------------------------------------------
\* The initial state.

\* Init: a process that has loaded a stored root. No call has begun.
Init ==
  /\ pc = [c \in Calls |-> "Idle"]
  /\ number = [c \in Calls |-> 0]
  /\ asked = [c \in Calls |-> {}]
  /\ got = [c \in Calls |-> {}]
  /\ stored = FirstRoot
  /\ live = NoChanges
  /\ sealed = NoChanges
  /\ hasSealed = FALSE
  /\ toJudge = {}
  /\ condemned = {}
  /\ phase = "Idle"
  /\ outcome = "None"
  /\ durable = FirstRoot
  /\ inBucket = FirstRoot
  /\ seen = "Base"
  /\ pending = {}
  /\ uploaded = BlocksOf(FirstRoot)
  /\ lost = {}
  /\ history = <<FirstRoot>>
  /\ crashes = 0

-----------------------------------------------------------------------------
\* The step (ADR 0068 section 3).

\* Look(c): the first look, also a repeated one. It names the blocks that are not
\* held. A creation gets its number here. If the call cannot be made, its number
\* is 0, and only Refuse follows. A fetched block that the stored root no longer
\* names goes.
Look(c) ==
  /\ phase # "Stopped"
  /\ pc[c] = "Idle" \/ MustLookAgain(c)
  /\ LET num  == IF c \in Creations THEN PickFor(c) ELSE FoundNow(c)
         can  == Possible(c, NewestView, num)
         kept == got[c] \cap BlocksOf(stored)
         need == IF can THEN NeedsFor(c, num) ELSE {}
     IN /\ number' = [number EXCEPT ![c] = IF can THEN num ELSE 0]
        /\ got' = [got EXCEPT ![c] = kept]
        /\ asked' = [asked EXCEPT ![c] =
                       need \ (live.held \cup sealed.held \cup kept)]
  /\ pc' = [pc EXCEPT ![c] = "Looked"]
  /\ UNCHANGED <<SetVars, PointVars, BucketVars, ObjectVars, RunVars>>

\* Fetch(c): the blocks that the look named are read, without a lock (R1). The
\* last two cases exist only without FetchBeforeStep (J13).
Fetch(c) ==
  /\ asked[c] # {}
  /\ asked[c] \cap lost = {}
  /\ asked' = [asked EXCEPT ![c] = {}]
  /\ \/ /\ pc[c] = "Looked"
        /\ got' = [got EXCEPT ![c] = got[c] \cup asked[c]]
        /\ UNCHANGED <<live, sealed>>
     \/ /\ pc[c] = "InLive"
        /\ live' = [live EXCEPT !.held = live.held \cup asked[c]]
        /\ UNCHANGED <<got, sealed>>
     \/ /\ pc[c] = "InSealed"
        /\ sealed' = [sealed EXCEPT !.held = sealed.held \cup asked[c]]
        /\ UNCHANGED <<got, live>>
  /\ UNCHANGED <<pc, number, stored, hasSealed, toJudge, condemned, PointVars,
                 BucketVars, ObjectVars, RunVars>>

\* Lose(b): a block of the stored root becomes unreadable or wrong (R6).
Lose(b) ==
  /\ Cardinality(lost) < MaxLosses
  /\ b \notin lost
  /\ lost' = lost \cup {b}
  /\ UNCHANGED <<CallVars, SetVars, PointVars, BucketVars, uploaded, RunVars>>

\* Apply(c): the last look and the change, in one hold. The live set then holds
\* all that the change needs, also what the sealed set holds already.
Apply(c) ==
  /\ phase # "Stopped"
  /\ pc[c] = "Looked"
  /\ number[c] # 0
  /\ LET isLast  == "LastLookInHold" \in Fixes
         num     == IF isLast THEN NumberNow(c) ELSE number[c]
         need    == NeedsFor(c, num)
         missing == need \ HeldFor(c)
         last    == history[Len(history)]
     IN /\ isLast => Possible(c, NewestView, num)
        /\ "FetchBeforeStep" \in Fixes =>
             (IF isLast THEN missing = {} ELSE asked[c] = {})
        /\ live' = [Over(live, Step(c, num)) EXCEPT
                      !.held  = live.held \cup (need \cap HeldFor(c)),
                      !.holds = (live.holds \ Overwritten(c, num)) \cup {c}]
        /\ number' = [number EXCEPT ![c] = num]
        /\ asked' = [asked EXCEPT ![c] =
                       IF "FetchBeforeStep" \in Fixes THEN {} ELSE missing]
        /\ history' = Append(history,
                        IF Possible(c, last, num)
                          THEN Merge(last, Step(c, num))
                          ELSE [last EXCEPT !.holds = last.holds \cup {c}])
  /\ got' = [got EXCEPT ![c] = {}]
  /\ pc' = [pc EXCEPT ![c] = "InLive"]
  /\ UNCHANGED <<stored, sealed, hasSealed, toJudge, condemned, PointVars,
                 BucketVars, ObjectVars, crashes>>

\* Refuse(c): the call fails. The first case is that of the design: the call
\* cannot be made, a block is lost, or the mount takes no more changes. A creation
\* is not refused for a lost block of the inode file. The second case exists only
\* without FetchBeforeStep (J13).
Refuse(c) ==
  /\ \/ /\ pc[c] = "Looked"
        /\ \/ number[c] = 0
           \/ phase = "Stopped"
           \/ ~Possible(c, NewestView, NumberNow(c))
           \/ \E b \in asked[c] \cap lost :
                ~(c \in Creations /\ b[1] = "Record")
        /\ number' = [number EXCEPT ![c] = 0]
     \/ /\ pc[c] \in {"InLive", "InSealed"}
        /\ asked[c] \cap lost # {}
        /\ UNCHANGED number
  /\ pc' = [pc EXCEPT ![c] = "Refused"]
  /\ asked' = [asked EXCEPT ![c] = {}]
  /\ got' = [got EXCEPT ![c] = {}]
  /\ UNCHANGED <<SetVars, PointVars, BucketVars, ObjectVars, RunVars>>

-----------------------------------------------------------------------------
\* The point (ADR 0068 sections 4 and 5).

\* Seal: the live set becomes the sealed set. It also is the event Idle to
\* Building.
Seal ==
  /\ phase = "Idle"
  /\ live.holds # {}
  /\ sealed' = live
  /\ live' = NoChanges
  /\ hasSealed' = TRUE
  /\ phase' = "Building"
  /\ MoveCalls("InLive", "InSealed")
  /\ UNCHANGED <<number, asked, got, stored, toJudge, condemned, outcome,
                 BucketVars, ObjectVars, RunVars>>

\* The blocks of the new root that are not uploaded yet.
NewBlocks == BlocksOf(SealedView) \ uploaded

\* StoreBlock: one new block is uploaded (R2). The first one of a point is also
\* the event Building to Storing (R3).
StoreBlock ==
  /\ phase \in {"Building", "Storing"}
  /\ NewBlocks # {}
  /\ uploaded' = uploaded \cup {CHOOSE b \in NewBlocks : TRUE}
  /\ phase' = "Storing"
  /\ UNCHANGED <<CallVars, SetVars, outcome, BucketVars, lost, RunVars>>

\* The point may send its attempt.
SwapReady ==
  /\ phase \in {"Building", "Storing"}
  /\ "StoreBeforeSwap" \in Fixes => NewBlocks = {}

\* The attempt of this point, as it waits in pending.
Sent(whose) == [root |-> SealedView, from |-> whose]

\* Swap(o): one attempt on fsinfo, with its outcome.
\*   "Stored": it takes effect, and the mount knows it.
\*   "NotStored": the mount knows that fsinfo is not this attempt. It can still
\*     take effect later. If an earlier attempt had taken effect, that one is the
\*     base now, and this one never does.
\*   "InDoubt": nothing is known. It can take effect at any later step.
\*   "Late": an attempt from pending takes effect now, also one of a process that
\*     has ended. No other attempt can after it. A lost reply is "InDoubt" and
\*     then "Late".
\*   "Diverged": fsinfo is of another writer. No point starts again.
Swap(o) ==
  /\ \/ /\ o = "Stored"
        /\ SwapReady
        /\ seen = "Base"
        /\ durable' = SealedView
        /\ inBucket' = SealedView
        /\ pending' = {}
        /\ phase' = "Swapping"
        /\ outcome' = "Stored"
        /\ UNCHANGED seen
     \/ /\ o = "NotStored"
        /\ SwapReady
        /\ \/ /\ seen = "Base"
              /\ "NotStored" \in Faults
              /\ pending' = pending \cup {Sent("Earlier")}
           \/ /\ seen = "Earlier"
              /\ UNCHANGED pending
        /\ seen' = "Base"
        /\ phase' = "Swapping"
        /\ outcome' = "NotStored"
        /\ UNCHANGED <<durable, inBucket>>
     \/ /\ o = "InDoubt"
        /\ SwapReady
        /\ "InDoubt" \in Faults
        /\ pending' = IF seen = "Base" THEN pending \cup {Sent("Open")}
                                       ELSE pending
        /\ phase' = "Doubt"
        /\ UNCHANGED <<outcome, durable, inBucket, seen>>
     \/ /\ o = "Late"
        /\ \E a \in pending :
             /\ durable' = a.root
             /\ inBucket' = a.root
             /\ seen' = a.from
        /\ pending' = {}
        /\ UNCHANGED PointVars
     \/ /\ o = "Diverged"
        /\ SwapReady
        /\ seen = "Theirs"
        /\ phase' = "Stopped"
        /\ UNCHANGED <<outcome, BucketVars>>
  /\ UNCHANGED <<CallVars, SetVars, ObjectVars, RunVars>>

\* Settle: a read ends a doubt. With a sealed set, End or GiveBack follows. If
\* not, the doubt is over. If fsinfo is of another writer, the mount diverges.
Settle ==
  /\ phase = "Doubt"
  /\ outcome = "None"
  /\ \/ /\ seen = "Theirs"
        /\ phase' = "Stopped"
        /\ UNCHANGED <<outcome, seen, pending>>
     \/ /\ seen # "Theirs"
        /\ seen' = "Base"
        /\ pending' = {[root |-> a.root,
                        from |-> IF a.from = "Open" THEN "Earlier" ELSE a.from] :
                         a \in pending}
        /\ IF hasSealed
             THEN /\ outcome' = IF seen = "Open" THEN "Stored" ELSE "NotStored"
                  /\ UNCHANGED phase
             ELSE /\ phase' = "Idle"
                  /\ UNCHANGED outcome
  /\ UNCHANGED <<CallVars, SetVars, durable, inBucket, ObjectVars, RunVars>>

\* IdleDoubt: the read of an idle mount gives an older fsinfo.
IdleDoubt ==
  /\ "IdleDoubt" \in Faults
  /\ phase = "Idle"
  /\ phase' = "Doubt"
  /\ UNCHANGED <<CallVars, SetVars, outcome, BucketVars, ObjectVars, RunVars>>

\* End: in one hold, the new root becomes the stored root, the sealed set goes,
\* and the live set takes over the held and the new blocks (R5). All parts of the
\* LetGo before it are done.
End ==
  /\ outcome = "Stored"
  /\ toJudge = {}
  /\ condemned = {}
  /\ LET named == BlocksOf(SealedView)
         made  == named \ BlocksOf(stored)
         kept  == IF "EndKeepsBlocks" \in Fixes
                    THEN live.held \cup sealed.held \cup made
                    ELSE live.held
     IN /\ live' = [live EXCEPT !.held = kept \cap named]
        /\ toJudge' = kept \cap named
  /\ stored' = SealedView
  /\ sealed' = NoChanges
  /\ hasSealed' = FALSE
  /\ phase' = "Idle"
  /\ outcome' = "None"
  /\ MoveCalls("InSealed", "InRoot")
  /\ UNCHANGED <<number, asked, got, condemned, BucketVars, ObjectVars, RunVars>>

\* What the set that has the kept blocks needs now: the sealed set if there is
\* one, and else the live set. The sealed set is judged with its own changes
\* alone. A name that came since the seal can hide that a range has grown.
KeptNeeds ==
  LET s    == IF hasSealed THEN sealed ELSE live
      view == IF hasSealed /\ "JudgeSealedAlone" \in Fixes
                THEN SealedView
                ELSE NewestView
  IN NeedsOf(stored, view, ChangedPlaces(s), ChangedNumbers(s))

\* The parts that LetGo can take now.
LetGoChoices ==
  LET rest == toJudge \cup condemned
  IN IF Parts = "Single"
       THEN {{b} : b \in rest}
       ELSE {rest} \ {{}}

\* LetGo(part): one part of the kept blocks is judged, and what is not needed is
\* dropped in the same hold. Without LetGoInOneHold it is dropped in a later one.
LetGo(part) ==
  /\ phase # "Stopped"
  /\ LET unneeded == (part \cap toJudge) \ KeptNeeds
         isOne    == "LetGoInOneHold" \in Fixes
         dropped  == IF isOne THEN unneeded ELSE part \cap condemned
     IN /\ condemned' = IF isOne THEN {}
                                 ELSE (condemned \ part) \cup unneeded
        /\ IF hasSealed
             THEN /\ sealed' = [sealed EXCEPT !.held = sealed.held \ dropped]
                  /\ UNCHANGED live
             ELSE /\ live' = [live EXCEPT !.held = live.held \ dropped]
                  /\ UNCHANGED sealed
  /\ toJudge' = toJudge \ part
  /\ UNCHANGED <<CallVars, stored, hasSealed, PointVars, BucketVars, ObjectVars,
                 RunVars>>

\* GiveBack: the point is not stored, and its set goes back under the live set.
GiveBack ==
  /\ \/ outcome = "NotStored"
     \/ /\ "StoreFails" \in Faults
        /\ phase \in {"Building", "Storing"}
  /\ live' = Over(sealed, live)
  /\ sealed' = NoChanges
  /\ hasSealed' = FALSE
  /\ phase' = "Idle"
  /\ outcome' = "None"
  /\ MoveCalls("InSealed", "InLive")
  /\ UNCHANGED <<number, asked, got, stored, toJudge, condemned, BucketVars,
                 ObjectVars, RunVars>>

-----------------------------------------------------------------------------
\* The answer, and the end of the process (ADR 0068 section 6).

\* Reply(c): a call whose set is stored gets nil.
Reply(c) ==
  /\ pc[c] = "InRoot"
  /\ pc' = [pc EXCEPT ![c] = "Answered"]
  /\ UNCHANGED <<number, asked, got, SetVars, PointVars, BucketVars, ObjectVars,
                 RunVars>>

\* Crash: the process ends at any point, and another one loads the root in the
\* bucket. Attempts that are under way stay so, and are of another writer now.
Crash ==
  /\ crashes < MaxCrashes
  /\ crashes' = crashes + 1
  /\ pc' = [c \in Calls |-> IF pc[c] \in {"Idle", "Answered", "Refused"}
                              THEN pc[c] ELSE "Cut"]
  /\ number' = [c \in Calls |-> 0]
  /\ asked' = [c \in Calls |-> {}]
  /\ got' = [c \in Calls |-> {}]
  /\ stored' = inBucket
  /\ live' = NoChanges
  /\ sealed' = NoChanges
  /\ hasSealed' = FALSE
  /\ toJudge' = {}
  /\ condemned' = {}
  /\ phase' = "Idle"
  /\ outcome' = "None"
  /\ seen' = "Base"
  /\ pending' = {[root |-> a.root, from |-> "Theirs"] : a \in pending}
  /\ history' = <<inBucket>>
  /\ UNCHANGED <<durable, inBucket, ObjectVars>>

-----------------------------------------------------------------------------
\* The specification.

Next ==
  \/ \E c \in Calls :
       \/ Look(c)
       \/ Fetch(c)
       \/ Apply(c)
       \/ Refuse(c)
       \/ Reply(c)
  \/ \E b \in BlocksOf(stored) : Lose(b)
  \/ Seal
  \/ StoreBlock
  \/ \E o \in {"Stored", "NotStored", "InDoubt", "Late", "Diverged"} : Swap(o)
  \/ Settle
  \/ IdleDoubt
  \/ End
  \/ \E part \in LetGoChoices : LetGo(part)
  \/ GiveBack
  \/ Crash

Spec == Init /\ [][Next]_Vars

-----------------------------------------------------------------------------
\* Properties (ADR 0068 section 11).

\* Each block that a root in the bucket names is in the bucket (J4).
RootIsStored == (BlocksOf(durable) \cup BlocksOf(inBucket)) \subseteq uploaded

\* A stored root is the state after all steps up to one moment. That holds for
\* each attempt of this process that can still be stored, too (J12).
StoredIsOneState ==
  \A r \in {stored} \cup LateRoots
             \cup (IF seen = "Theirs" THEN {} ELSE {inBucket}) :
    \E i \in 1..Len(history) : history[i] = r

\* A point asks for no old block that its set does not hold, whatever was lost.
\* It can ask as long as it builds its trees (R3).
HeldIsEnough == phase = "Building" => Asks(stored, sealed) \subseteq sealed.held

\* A call that was refused has changed no set, and no root. A call that gets an
\* error after its step is not Refused here (J9).
RefusedChangesNothing ==
  \A c \in Calls :
    pc[c] = "Refused" =>
      c \notin (live.holds \cup sealed.holds \cup stored.holds \cup durable.holds)

\* A change whose call got nil after a wait is in the durable root.
AnsweredIsDurable ==
  \A c \in Calls : pc[c] = "Answered" => c \in durable.holds

\* Until the process ends, each change is in a set or in the durable root, and
\* what the two sets and the stored root show together is the state after all
\* steps.
NothingForgotten ==
  /\ \A c \in Calls :
       pc[c] \in {"InLive", "InSealed", "InRoot", "Answered"} =>
         c \in (live.holds \cup sealed.holds \cup durable.holds)
  /\ NewestView = history[Len(history)]

\* A number that a creation can get, or has got and not used yet, is that of no
\* record and of no name: not in the newest state, not in the sealed one, not in
\* the stored root, and not in a possible late attempt of this process (J7).
NumberFree ==
  \A n \in Unused \cup Taken :
    \A r \in {stored, SealedView, NewestView} \cup LateRoots :
      /\ r.records[n] = Free
      /\ \A p \in Places : r.names[p] # n

=============================================================================
