------------------------------ MODULE TreeData ------------------------------
\* The data of one file and its mode, in the live set, in the sealed set and in
\* the stored root (ADR 0068 sections 1, 3, 5 and 11). It was written before the
\* code of the sets, as ADR 0013 sections 1 and 8 ask. It must show:
\*   - that a read gives the newest bytes of the moment of its view, whatever
\*     comes between the view and its use (NewestBytes);
\*   - that a byte that was cut never comes back (CutStaysCut);
\*   - that a stored root is the file at one seal (StoredIsOneState);
\*   - and that the record in a stored root has the tree of all data up to its
\*     seal, also if the last set changed only the mode (TreeIsNewest).
\* docs/vocabulary.md, V16 and V19, gives every name.
\*
\* Checked against 9fba2b6 and the code of part P6c of ADR 0068 on top of it, which had
\* no commit yet. The contracts of internal/tree were read at 91d1531: those of Edit and
\* Splice (edit.go, splice.go) and of ReadAt (read.go). IsEdit, NeedsOldChunk and
\* Spliced below stand for the first, and OldByte for the second. No action stands for
\* either.
\* Revised: 2026-12-28 -- comments only. The first trace pass, made by reading
\*   internal/change and internal/point. The module came before that code, and until
\*   now this place said so. docs/tla/trace.tsv has 33 rows for it now. The driver fires
\*   End or GiveBack of the phase first, and changes the sets in a hold of their gate
\*   after that. Only the driver starts a point, and it does both before it starts
\*   anything else. So the two are one action here. No action, variable, property or
\*   configuration moved.
\* Revised: 2026-12-29 -- comments only. UseView has a Go symbol and a row now: Read of
\*   internal/bucketfs, checked by reading at 3b5fbfd. It takes one view, and all that it
\*   needs from that view and the stored root in it. No other row was checked again.
\*
\* Without a Go symbol, and so without a row
\*   - TakeOld: it comes only without ViewInOneHold, and the code has that rule.
\*   - Land: the store applies an attempt that strata no longer waits for.
\*   - Crash: the process ends, at any point. The new process begins as in Init.
\*
\* Scope
\*   - One file of three slots. A slot has two cells, and a cell stands for a run
\*     of bytes that are always written, cut and read together. At first the file
\*     has three cells, so its last chunk is short. With "Create" in Others there is
\*     no file at first, and a step makes it. So it can be in the sets alone.
\*   - The mode, for all attributes.
\*   - Writes in one slot, truncates down and up, and changes of the mode. A write
\*     behind the end makes the old last chunk longer, and can leave a hole.
\*   - The buffers of the changed chunks, with their identity. So a view, a set
\*     and a write can refer to one buffer, and a write into it reaches them all.
\*   - A read in two actions, and a write in two actions beside other writes.
\*   - A point that is stored, one that fails, one in doubt with a late write, and a
\*     crash.
\*
\* Leaves out
\*   - Nodes, joins, held blocks, and blocks that are lost. ConsistencyPoint.tla has
\*     held and lost blocks, and Go tests have the shape of the tree.
\*   - Other files, directories, the inode number, and a removal of the file.
\*   - Inline files. Their bytes are in the record, which each point makes anew.
\*   - The budget, the permits, the times and the answers to the calls.
\*   - A second writer, and a late attempt of an earlier process (J8).
\*
\* Reductions (ADR 0013 section 4)
\*   R1.  Write, Resize, Create and Chmod are one action each. A step makes its copies
\*        before its last hold. It uses them only if the look-up still gives what
\*        it copied, and that has not changed since. So the copies move to the hold.
\*        CopyChunk and ChangeCopy do not rest on this. They check it, for a write
\*        whose copies stay open while other steps come.
\*   R2.  One write is open at a time, and one view. An open write acts on others
\*        only by its change, and Write stands for the change of any other. A view
\*        acts on nothing.
\*   R3.  End without a doubt is the building of the new root, its swap, and the end
\*        of the point in one action. What can come between them is covered by
\*        SwapDoubt, Land and End: the root is made at SwapDoubt, and steps can come
\*        before End.
\*   R4.  A view has the bytes of the tree in it. A block never changes, and v0.3
\*        deletes none, so it does not matter when they are fetched.
\*   R5.  NewestBytes looks at an open view in every state. So it looks at each
\*        moment at which UseView can come, and UseView only lets go of the view. It
\*        also looks at the view that a read would take now.
\*   R6.  A buffer that nothing refers to is forgotten.
\*
\* Assumptions (judgement calls, not requirements)
\*   J1.  Two cells to a slot are enough. A cut and a write can then end inside a
\*        chunk, and a chunk can have a part that is kept and one that is not.
\*   J2.  Each step writes a value of its own, its number. So a byte tells which step
\*        wrote it. No step writes zeros. Zeros come by growth and by holes.
\*   J3.  A write compares the buffer that it copied by its identity. So the call
\*        keeps a reference to that buffer until its last look, as ADR 0068 section 1
\*        says. Here SweepBuffers counts copy.from for that. In Go a pointer to the
\*        buffer is enough.
\*   J4.  A chunk that is only in the tree is compared by its bytes, since its name
\*        is made from them. The bytes past Keep are left out.
\*   J5.  A cut during a point, inside a sealed chunk, puts a chunk of the same
\*        buffer with a shorter length into the live set. ADR 0068 section 1 says "A cut
\*        only gives the chunk a shorter length", and section 3 wants a chunk there.
\*        Code that copies is safe too, and no write reaches the sealed buffer then.
\*   J6.  What a missing rule means. Without NoRootInSet, a Chmod notes the tree of the
\*        stored root in the set, and a point whose set has only a mode stores that
\*        tree. Without SealedNeverWritten, a chunk of the live set is written where it
\*        is, also if its buffer was sealed. A chunk that only the sealed set has is
\*        copied all the same, since that is another sentence of section 1. Without
\*        KeepIsLowest, Keep is the newest size. Without KeepOfBothSets, a look-up and
\*        the giving back use the Keep of the live set alone. Without CutHidesSealed,
\*        they take a sealed chunk whole. Without CopyIsCompared, a write uses each
\*        copy that it has, but it still makes one that is missing. Without
\*        ViewCopiesUnsealed, a view refers to every buffer. Without ViewInOneHold, a
\*        view takes its part of the stored root in a second hold, by TakeOld.
\*   J7.  An edit that Splice would refuse, or for which it would have to read an old
\*        chunk, gives a file of the value Wrong. So a Keep above the old size, or a
\*        length that is not right, breaks StoredIsOneState. ADR 0068 section 13 says
\*        that Splice asks for no old chunk. ReadAt refuses a byte past the old size,
\*        so such a byte has the value Wrong too, and breaks NewestBytes.
\*   J8.  Crash forgets the attempts that are under way. If one of them takes effect
\*        later, the new process diverges and stores nothing more. That is in
\*        ConsistencyPoint.tla.
\*   J9.  A failed point that is not in doubt leaves no attempt that can still take
\*        effect. The other case is SwapDoubt and then GiveBack.
\*   J10. Land needs no ETag. All attempts of one process name the same base until one
\*        of them takes effect. So it empties pending, and so does End.
\*   J11. CutStaysCut looks at the newest file. A stored root can have bytes that a
\*        later step cut. If a root had bytes that were cut before its seal,
\*        TreeIsNewest would say so. After a crash, bytes whose cut was not stored are
\*        back, and that is right.
\*   J12. The bounds and the tiers of the configurations are judgement calls. No
\*        configuration uses symmetry or a state constraint.
\*   J13. A root without the file has the mode 0, which no file has, and the data of an
\*        empty file. So NewRoot needs no case of its own for a new file, and Keep is 0
\*        in its first set with data. A creation puts only the mode in the live set.
\*
\* Which configuration breaks which property:
\*   NewestBytes:       TreeData_SealedWritten, TreeData_SealedWrittenCopy,
\*                      TreeData_NoCopyIsCompared, TreeData_NoViewCopiesUnsealed and
\*                      TreeData_NoViewInOneHold.
\*   CutStaysCut:       TreeData_NoKeepIsLowest, TreeData_NoKeepOfBothSets and
\*                      TreeData_NoCutHidesSealed.
\*   StoredIsOneState:  TreeData_SealedWrittenState and TreeData_NoKeepIsLowestState.
\*   TreeIsNewest:      TreeData_RootInSet.
\*
\* What no configuration shows to be needed. KeepOfBothSets and CutHidesSealed are
\* rules for a look-up and for the giving back, and their two configurations fail by a
\* look-up. CopyIsCompared stands for a comparison of the buffer and of the length, and
\* its configuration drops both. So none shows that the length is needed beside the
\* buffer. The module also keeps these rules in every configuration:
\*   - Section 1: a step changes only the live set. A look-up asks the live set, then
\*     the sealed set, then the stored root, and a byte that none of them gives is
\*     zero. A changed chunk has the whole length of its slot, with its zeros in the
\*     buffer. A write to a chunk that only the sealed set has makes a copy. A cut
\*     changes the length and not the buffer. The record of a file that is not in the
\*     stored root is made from an empty file.
\*   - Section 2: a seal takes the whole live set in one hold.
\*   - Section 3: a chunk that is changed only in part gets its other bytes from the old
\*     one, also at a cut and at growth. The last look and the change are in one hold,
\*     and a copy that is missing then is made first.
\*   - Section 5: a set that is given back goes under the live set, so the newest size,
\*     mode and chunk stay. No other point starts during a doubt. A doubt ends by a
\*     comparison of the durable root with the attempt. The next point starts from the
\*     stored root again.

EXTENDS Naturals, Sequences

CONSTANTS
  Writes,      \* the writes: 10 * first cell + the cell after the last one
  Sizes,       \* the sizes that Resize sets
  Others,      \* the other steps: "Chmod", "Create". Without "Create" the file is there
  Overlaps,    \* what can be open beside other actions: "View", "Copy"
  Fixes,       \* the rules a configuration includes (ADR 0013 section 7)
  Faults,      \* what can go wrong with a point
  MaxSteps,    \* bound: the steps
  MaxCrashes   \* bound: the crashes

\* What the Fixes members mean. Each is a rule of ADR 0068 section 1, and the code has
\* all of them: docs/vocabulary.md, V19, says where. J6 says what is meant without them.
\*   NoRootInSet: no set holds the root of a tree.
\*   SealedNeverWritten: a buffer that was ever sealed is never written again.
\*   KeepIsLowest: Keep is the lowest size since the set began, with the size at its
\*     beginning included.
\*   KeepOfBothSets: only a byte below the Keep of both sets comes from the stored root,
\*     also after the sealed set is given back (section 5).
\*   CutHidesSealed: a cut in the live set hides the sealed bytes past it, also when
\*     the sealed set is given back (section 5).
\*   CopyIsCompared: a write uses its copy only if the look-up still gives the buffer
\*     and the length that it copied (also section 3).
\*   ViewCopiesUnsealed: a view copies the bytes of a buffer that was never sealed.
\*   ViewInOneHold: a view takes all that it needs in one hold.
AllFixes == {"NoRootInSet", "SealedNeverWritten", "KeepIsLowest", "KeepOfBothSets",
             "CutHidesSealed", "CopyIsCompared", "ViewCopiesUnsealed",
             "ViewInOneHold"}

\* What the Faults members allow:
\*   StoreFails: the point fails, and its set is given back.
\*   InDoubt: the swap ends in doubt, and its attempt can still take effect.
AllFaults == {"StoreFails", "InDoubt"}

\* All writes that stay in one slot.
AllWrites == {1, 2, 12, 23, 24, 34, 45, 46, 56}

ASSUME
  /\ Writes \subseteq AllWrites
  /\ Sizes \subseteq 0..6
  /\ Others \subseteq {"Chmod", "Create"}
  /\ Overlaps \subseteq {"View", "Copy"}
  /\ Fixes \subseteq AllFixes
  /\ Faults \subseteq AllFaults
  /\ MaxSteps \in Nat
  /\ MaxCrashes \in Nat

VARIABLES
  \* The sets, the stored root and the calls that are open. All of it is memory.
  stored,      \* the last root that this process knows to be durable
  live,        \* the changes since the last seal
  sealed,      \* the changes that a point is storing
  sealedAt,    \* a ghost: where in history that seal came. 0 is none
  buffers,     \* the bytes of the changed chunks
  view,        \* the view of the read that runs
  copy,        \* the write that has its copies and has not made its change
  \* The point.
  phase,       \* the machine of ADR 0068 section 10 (V16)
  attempt,     \* the root of the attempt in doubt
  \* The bucket.
  durable,     \* the durable root
  pending,     \* the attempts without a reply that can still take effect
  \* The run.
  history,     \* a ghost: the file after each step of this process, in order
  seals,       \* a ghost: the places in history where a seal came
  cut,         \* a ghost: <<cell, value>> of each byte that was cut
  steps,       \* how many steps were made
  crashes      \* how many processes ended

Vars == <<stored, live, sealed, sealedAt, buffers, view, copy, phase, attempt,
          durable, pending, history, seals, cut, steps, crashes>>

-----------------------------------------------------------------------------
\* Cells and slots.

Cells  == 0..5
Slots  == 0..2
Places == 0..1     \* the cells of one slot

SlotOf(o) == o \div 2

Smaller(a, b) == IF a < b THEN a ELSE b
Larger(a, b)  == IF a < b THEN b ELSE a

\* How many cells of slot s a file of n cells has.
SlotLen(s, n) ==
  IF n <= 2 * s THEN 0 ELSE IF n >= 2 * s + 2 THEN 2 ELSE n - 2 * s

FirstCell(w) == w \div 10
EndCell(w)   == w % 10

NoSize == 9        \* in a set: no data was changed
NoKeep == 6        \* in a set: nothing was cut. No file has more cells
Wrong  == 99       \* the bytes of a file that Splice would refuse to make (J7)

\* 0 is a zero, 1 is what the file has at first, and step k writes k + 1.
Values   == 0..(MaxSteps + 1) \cup {Wrong}
NewValue == steps + 2

NoBytes == [i \in Places |-> 0]
NoCells == [o \in Cells |-> 0]

-----------------------------------------------------------------------------
\* Buffers, sets, views and roots.

\* A buffer belongs to one slot, and to the step that made it. Its name has both.
Ids      == 6..(3 * MaxSteps + 5)
NewId(s) == 3 * NewValue + s

NoBuffer == [bytes |-> NoBytes, wasSealed |-> FALSE]
NoChunk  == [buf |-> 0, len |-> 0]
NoTree   == [size |-> NoSize, bytes |-> NoCells]

NoChanges ==
  [chunks |-> [s \in Slots |-> NoChunk],
   size   |-> NoSize,
   keep   |-> NoKeep,
   mode   |-> 0,
   tree   |-> NoTree]     \* only without NoRootInSet

\* What a write copied a chunk from: a buffer and a length, or bytes of the tree.
\* A part of a view has the same fields: it refers to a buffer, or has the bytes.
NoSource == [buf |-> 0, len |-> 0, bytes |-> NoBytes]

\* whole is FALSE as long as a view waits for TakeOld, and in NoView.
NoView ==
  [at |-> 0, size |-> 0, old |-> NoCells, parts |-> [s \in Slots |-> NoSource],
   whole |-> FALSE]

NoCopy ==
  [write |-> 0,
   from  |-> [s \in Slots |-> NoSource],
   bytes |-> [s \in Slots |-> NoBytes]]

NoRoot == [size |-> 0, bytes |-> NoCells, mode |-> 0, upTo |-> 0]

\* The mode 0 says that the file is not in the root (J13).
FirstRoot ==
  IF "Create" \in Others
    THEN [NoRoot EXCEPT !.upTo = 1]
    ELSE [size  |-> 3,
          bytes |-> [o \in Cells |-> IF o < 3 THEN 1 ELSE 0],
          mode  |-> 1,
          upTo  |-> 1]

DataOf(r) == [size |-> r.size, bytes |-> r.bytes]
FileOf(r) == [size |-> r.size, bytes |-> r.bytes, mode |-> r.mode]

HasChange(c) == c.size # NoSize \/ c.mode # 0

\* The buffers that a set, a view or a copy refers to. All have buf in a function
\* over the slots.
RefsOf(f) == {f[s].buf : s \in Slots} \ {0}

\* The buffers after an action are b, without those that nothing refers to any more
\* (R6). The next values of the four variables must be set before.
SweepBuffers(b) ==
  LET used == RefsOf((live').chunks) \cup RefsOf((sealed').chunks)
                \cup RefsOf((view').parts) \cup RefsOf((copy').from)
  IN buffers' = [i \in Ids |-> IF i \in used THEN b[i] ELSE NoBuffer]

-----------------------------------------------------------------------------
\* The look-up (ADR 0068 section 1).

\* What is left of the sealed chunk c of slot s under a live Keep.
Shown(c, s, keep) ==
  IF "CutHidesSealed" \notin Fixes
    THEN c
    ELSE LET n == Smaller(c.len, SlotLen(s, keep))
         IN IF n = 0 THEN NoChunk ELSE [buf |-> c.buf, len |-> n]

\* The changed chunk of slot s: that of the live set, else that of the sealed one.
Visible(s) ==
  IF live.chunks[s] # NoChunk
    THEN live.chunks[s]
    ELSE Shown(sealed.chunks[s], s, live.keep)

KeepNow ==
  IF "KeepOfBothSets" \in Fixes THEN Smaller(live.keep, sealed.keep) ELSE live.keep

SizeNow ==
  IF live.size # NoSize THEN live.size
  ELSE IF sealed.size # NoSize THEN sealed.size
  ELSE stored.size

\* 0 if there is no file (J13).
ModeNow ==
  IF live.mode # 0 THEN live.mode
  ELSE IF sealed.mode # 0 THEN sealed.mode
  ELSE stored.mode

\* The byte of cell o that a look-up takes from the stored root, if no set has its
\* chunk. ReadAt refuses a byte past the size of the root (J7).
OldByte(o) ==
  IF o >= Smaller(KeepNow, SizeNow) THEN 0
  ELSE IF o < stored.size THEN stored.bytes[o]
  ELSE Wrong

OldBytes(s) == [i \in Places |-> OldByte(2 * s + i)]

\* The bytes of slot s now.
SlotBytes(s) ==
  LET c == Visible(s)
  IN IF c = NoChunk
       THEN OldBytes(s)
       ELSE [i \in Places |-> IF i < c.len THEN buffers[c.buf].bytes[i] ELSE 0]

\* The data as a read would find it now.
NewestFile ==
  [size  |-> SizeNow,
   bytes |-> [o \in Cells |->
                IF o < SizeNow THEN SlotBytes(SlotOf(o))[o % 2] ELSE 0]]

\* The data that a read gets by view v, if it uses it now.
BytesOf(v) ==
  [size  |-> v.size,
   bytes |-> [o \in Cells |->
                LET p == v.parts[SlotOf(o)]
                    i == o % 2
                IN IF o >= v.size THEN 0
                   ELSE IF p.len = 0 THEN v.old[o]
                   ELSE IF i >= p.len THEN 0
                   ELSE IF p.buf = 0 THEN p.bytes[i]
                   ELSE buffers[p.buf].bytes[i]]]

-----------------------------------------------------------------------------
\* What a step on the data does.

IsHole(s) == Visible(s) = NoChunk /\ OldBytes(s) = NoBytes

\* A step may change the chunk of slot s where it is.
IsWritable(s) ==
  /\ live.chunks[s] # NoChunk
  /\ "SealedNeverWritten" \in Fixes => ~buffers[live.chunks[s].buf].wasSealed

\* Where the bytes of slot s come from now.
SourceOf(s) ==
  LET c == Visible(s)
  IN IF c = NoChunk
       THEN [buf |-> 0, len |-> 0, bytes |-> OldBytes(s)]
       ELSE [buf |-> c.buf, len |-> c.len, bytes |-> NoBytes]

\* The slots whose chunk gets another length when the file gets n cells. That is the
\* old last one if the file grows, and the new last one if it is cut.
Resized(n) ==
  {s \in Slots :
     /\ SlotLen(s, n) # 0
     /\ SlotLen(s, SizeNow) # 0
     /\ SlotLen(s, n) # SlotLen(s, SizeNow)
     /\ ~IsHole(s)}

SizeAfter(w) == Larger(SizeNow, EndCell(w))

\* The slots whose old bytes write w must copy now. A slot whose old bytes are all
\* written over needs no copy.
CopySlots(w) ==
  LET mine   == SlotOf(FirstCell(w))
      covers == /\ FirstCell(w) = 2 * mine
                /\ EndCell(w) >= 2 * mine + SlotLen(mine, SizeNow)
  IN {s \in {mine} \cup Resized(SizeAfter(w)) :
        /\ ~IsHole(s)
        /\ ~IsWritable(s)
        /\ s = mine => ~covers}

\* A copy that the open write needs is missing, or the look-up no longer gives what it
\* copied. NoSource is a missing copy, since a hole is never copied.
IsStale ==
  \E s \in CopySlots(copy.write) :
    \/ copy.from[s] = NoSource
    \/ "CopyIsCompared" \in Fixes /\ copy.from[s] # SourceOf(s)

\* The change of a step that writes the cells from first to end, without end, and
\* gives the file n cells. A truncate writes no cell. base has the bytes that each
\* slot had, from the look-up or from a copy. The caller sets copy' before.
\*   short:   the chunk only gets a shorter length (J5).
\*   inPlace: the bytes change in the buffer.
\*   made:    the slot gets a new buffer.
DataStep(first, end, n, base) ==
  LET mine    == IF first < end THEN {SlotOf(first)} ELSE {}
      changed == mine \cup Resized(n)
      short   == {s \in changed \ mine :
                    /\ SlotLen(s, n) < SlotLen(s, SizeNow)
                    /\ Visible(s) # NoChunk}
      inPlace == {s \in changed \ short : IsWritable(s)}
      made    == changed \ (short \cup inPlace)
      isNew(o) == first <= o /\ o < end
      after   == [s \in Slots |->
                    [i \in Places |->
                       IF isNew(2 * s + i) THEN NewValue
                       ELSE IF i < SlotLen(s, n) THEN base[s][i]
                       ELSE 0]]
      written == [i \in Ids |->
                    LET s == i % 3
                    IN IF s \in made /\ i = NewId(s)
                         THEN [bytes |-> after[s], wasSealed |-> FALSE]
                       ELSE IF s \in inPlace /\ i = live.chunks[s].buf
                         THEN [buffers[i] EXCEPT !.bytes =
                                 [j \in Places |->
                                    IF j < SlotLen(s, n)
                                      THEN after[s][j]
                                      ELSE buffers[i].bytes[j]]]
                       ELSE buffers[i]]
      last    == history[Len(history)]
      size    == IF first < end THEN Larger(last.size, end) ELSE n
      lowest  == Smaller(live.keep, Smaller(SizeNow, n))
  IN /\ steps < MaxSteps
     /\ ModeNow # 0
     /\ steps' = steps + 1
     /\ live' = [chunks |-> [s \in Slots |->
                   IF s \in made
                     THEN [buf |-> NewId(s), len |-> SlotLen(s, n)]
                   ELSE IF s \in short \cup inPlace
                     THEN [buf |-> Visible(s).buf, len |-> SlotLen(s, n)]
                   ELSE IF SlotLen(s, n) = 0
                     THEN NoChunk
                   ELSE live.chunks[s]],
                 size   |-> n,
                 keep   |-> IF "KeepIsLowest" \in Fixes THEN lowest ELSE n,
                 mode   |-> live.mode,
                 tree   |-> live.tree]
     /\ history' = Append(history,
                     [size  |-> size,
                      bytes |-> [o \in Cells |->
                                   IF isNew(o) THEN NewValue
                                   ELSE IF o < size THEN last.bytes[o]
                                   ELSE 0],
                      mode  |-> last.mode])
     /\ cut' = cut \cup {<<o, last.bytes[o]>> :
                           o \in {q \in Cells : q >= size /\ last.bytes[q] # 0}}
     /\ UNCHANGED <<stored, sealed, sealedAt, view, phase, attempt, durable,
                    pending, seals, crashes>>
     /\ SweepBuffers(written)

-----------------------------------------------------------------------------
\* What a point makes (ADR 0064 section 6; internal/tree).

\* Splice would have to read the old chunk at Keep: a part of its slot is kept, the set
\* has no chunk there, and the slot is no hole. An old chunk has its whole old length,
\* so the slot is no hole also if only the part past Keep has data.
NeedsOldChunk(r, c) ==
  LET s == SlotOf(c.keep)
  IN /\ c.keep % 2 # 0
     /\ ~(c.size <= c.keep /\ c.keep >= r.size)
     /\ c.chunks[s] = NoChunk
     /\ \E i \in Places : r.bytes[2 * s + i] # 0

\* The changes c of the data keep the contract of tree.Edit, and of ADR 0068 section
\* 13 (J7). Keep is not made smaller here, since Splice refuses one that is too large.
IsEdit(r, c) ==
  /\ c.keep <= r.size
  /\ c.keep <= c.size
  /\ \A s \in Slots :
       c.chunks[s] # NoChunk => c.chunks[s].len = SlotLen(s, c.size)
  /\ ~NeedsOldChunk(r, c)

\* The data of root r after the changes c of the data.
Spliced(r, c) ==
  [size  |-> c.size,
   bytes |-> [o \in Cells |->
                LET h == c.chunks[SlotOf(o)]
                IN IF ~IsEdit(r, c) THEN Wrong
                   ELSE IF o >= c.size THEN 0
                   ELSE IF h # NoChunk THEN buffers[h.buf].bytes[o % 2]
                   ELSE IF o < c.keep THEN r.bytes[o]
                   ELSE 0]]

\* The root that the point makes: the table of ADR 0068 section 1. A file that is not in
\* the stored root has the data of an empty one there, which is its third row (J13).
NewRoot ==
  LET data == IF sealed.size # NoSize THEN Spliced(stored, sealed)
              ELSE IF sealed.tree # NoTree THEN sealed.tree
              ELSE DataOf(stored)
  IN [size  |-> data.size,
      bytes |-> data.bytes,
      mode  |-> IF sealed.mode = 0 THEN stored.mode ELSE sealed.mode,
      upTo  |-> sealedAt]

\* Every root that is stored, or that can still be.
Roots ==
  {stored, durable} \cup pending \cup (IF phase = "Doubt" THEN {attempt} ELSE {})

-----------------------------------------------------------------------------
\* Types.

RootOK(r) ==
  /\ r.size \in 0..6
  /\ r.bytes \in [Cells -> Values]
  /\ r.mode \in Values
  /\ r.upTo \in 0..(MaxSteps + 1)

SetOK(c) ==
  /\ \A s \in Slots :
       /\ c.chunks[s].buf \in Ids \cup {0}
       /\ c.chunks[s].len \in 0..2
       /\ (c.chunks[s].buf = 0) = (c.chunks[s].len = 0)
  /\ c.size \in 0..6 \cup {NoSize}
  /\ c.keep \in 0..6
  /\ c.mode \in Values
  /\ c.tree.size \in 0..6 \cup {NoSize}
  /\ c.tree.bytes \in [Cells -> Values]
  /\ "NoRootInSet" \in Fixes => c.tree = NoTree

TypeOK ==
  /\ RootOK(stored)
  /\ RootOK(durable)
  /\ RootOK(attempt)
  /\ \A r \in pending : RootOK(r)
  /\ SetOK(live)
  /\ SetOK(sealed)
  /\ sealedAt \in 0..Len(history)
  /\ \A i \in Ids :
       /\ buffers[i].bytes \in [Places -> Values]
       /\ buffers[i].wasSealed \in BOOLEAN
  /\ view.at \in 0..Len(history)
  /\ view.size \in 0..6
  /\ view.old \in [Cells -> Values]
  /\ view.whole \in BOOLEAN
  /\ \A s \in Slots : view.parts[s].buf \in Ids \cup {0}
  /\ copy.write \in Writes \cup {0}
  /\ \A s \in Slots : copy.from[s].buf \in Ids \cup {0}
  /\ phase \in {"Idle", "Building", "Doubt"}
  /\ (phase = "Idle") = (sealedAt = 0)
  /\ phase = "Idle" => sealed = NoChanges
  /\ seals \subseteq 1..Len(history)
  /\ \A i \in 1..Len(history) :
       /\ history[i].size \in 0..6
       /\ history[i].bytes \in [Cells -> Values]
       /\ history[i].mode \in Values
  /\ \A p \in cut : p[1] \in Cells /\ p[2] \in Values
  /\ steps \in 0..MaxSteps
  /\ crashes \in 0..MaxCrashes

-----------------------------------------------------------------------------
\* The initial state.

\* Init: a process that has loaded a stored root.
Init ==
  /\ stored = FirstRoot
  /\ live = NoChanges
  /\ sealed = NoChanges
  /\ sealedAt = 0
  /\ buffers = [i \in Ids |-> NoBuffer]
  /\ view = NoView
  /\ copy = NoCopy
  /\ phase = "Idle"
  /\ attempt = NoRoot
  /\ durable = FirstRoot
  /\ pending = {}
  /\ history = <<FileOf(FirstRoot)>>
  /\ seals = {1}
  /\ cut = {}
  /\ steps = 0
  /\ crashes = 0

-----------------------------------------------------------------------------
\* Steps (ADR 0068 sections 1 and 3).

\* Write(w): a write that makes its copies in the hold of its change (R1).
Write(w) ==
  /\ UNCHANGED copy
  /\ DataStep(FirstCell(w), EndCell(w), SizeAfter(w),
              [s \in Slots |-> SlotBytes(s)])

\* CopyChunk(w): the first look of a write that must copy. If its copies are no longer
\* good, it copies again.
CopyChunk(w) ==
  /\ "Copy" \in Overlaps
  /\ steps < MaxSteps
  /\ copy = NoCopy \/ (copy.write = w /\ IsStale)
  /\ CopySlots(w) # {}
  /\ copy' = [write |-> w,
              from  |-> [s \in Slots |->
                           IF s \in CopySlots(w) THEN SourceOf(s) ELSE NoSource],
              bytes |-> [s \in Slots |->
                           IF s \in CopySlots(w) THEN SlotBytes(s) ELSE NoBytes]]
  /\ UNCHANGED <<stored, live, sealed, sealedAt, view, phase, attempt, durable,
                 pending, history, seals, cut, steps, crashes>>
  /\ SweepBuffers(buffers)

\* ChangeCopy: the last look and the change of that write. It copies nothing, and goes
\* on only if each copy that it needs now is good.
ChangeCopy ==
  /\ copy # NoCopy
  /\ ~IsStale
  /\ copy' = NoCopy
  /\ LET w == copy.write
     IN DataStep(FirstCell(w), EndCell(w), SizeAfter(w),
                 [s \in Slots |-> IF s \in CopySlots(w) THEN copy.bytes[s]
                                                        ELSE SlotBytes(s)])

\* Resize(n): a truncate, down or up.
Resize(n) ==
  /\ n # SizeNow
  /\ UNCHANGED copy
  /\ DataStep(0, 0, n, [s \in Slots |-> SlotBytes(s)])

\* Create: there is a new, empty file. It is in the live set alone at first (J13).
Create ==
  /\ "Create" \in Others
  /\ ModeNow = 0
  /\ steps < MaxSteps
  /\ steps' = steps + 1
  /\ live' = [live EXCEPT !.mode = NewValue]
  /\ history' = Append(history,
                       [size |-> 0, bytes |-> NoCells, mode |-> NewValue])
  /\ UNCHANGED <<stored, sealed, sealedAt, buffers, view, copy, phase, attempt,
                 durable, pending, seals, cut, crashes>>

\* Chmod: the mode changes, and nothing else.
Chmod ==
  /\ "Chmod" \in Others
  /\ ModeNow # 0
  /\ steps < MaxSteps
  /\ steps' = steps + 1
  /\ live' = [live EXCEPT
                !.mode = NewValue,
                !.tree = IF "NoRootInSet" \in Fixes \/ live.tree # NoTree
                           THEN live.tree ELSE DataOf(stored)]
  /\ history' = Append(history,
                       [history[Len(history)] EXCEPT !.mode = NewValue])
  /\ UNCHANGED <<stored, sealed, sealedAt, buffers, view, copy, phase, attempt,
                 durable, pending, seals, cut, crashes>>

-----------------------------------------------------------------------------
\* A read (ADR 0068 section 1, One view).

\* What a view with these parts takes from the stored root now: the cells whose chunk is
\* in no set.
OldCells(parts) ==
  [o \in Cells |-> IF parts[SlotOf(o)] = NoSource THEN OldByte(o) ELSE 0]

\* TakeView: all that the read needs, from one moment. It copies the bytes of a buffer
\* that was never sealed, and refers to any other one.
TakeView ==
  /\ "View" \in Overlaps
  /\ view = NoView
  /\ ModeNow # 0
  /\ LET isWhole == "ViewInOneHold" \in Fixes
         refers(b) == buffers[b].wasSealed \/ "ViewCopiesUnsealed" \notin Fixes
         parts   == [s \in Slots |->
                       LET c == Visible(s)
                       IN IF c = NoChunk THEN NoSource
                          ELSE IF refers(c.buf)
                            THEN [buf |-> c.buf, len |-> c.len, bytes |-> NoBytes]
                          ELSE [buf |-> 0, len |-> c.len, bytes |-> SlotBytes(s)]]
     IN view' = [at    |-> Len(history),
                 size  |-> SizeNow,
                 old   |-> IF isWhole THEN OldCells(parts) ELSE NoCells,
                 parts |-> parts,
                 whole |-> isWhole]
  /\ UNCHANGED <<stored, live, sealed, sealedAt, buffers, copy, phase, attempt,
                 durable, pending, history, seals, cut, steps, crashes>>

\* TakeOld: the rest of a view, in a second hold. It comes only without ViewInOneHold.
TakeOld ==
  /\ view # NoView
  /\ ~view.whole
  /\ view' = [view EXCEPT !.old = OldCells(view.parts), !.whole = TRUE]
  /\ UNCHANGED <<stored, live, sealed, sealedAt, buffers, copy, phase, attempt,
                 durable, pending, history, seals, cut, steps, crashes>>

\* UseView: the read gets its bytes and ends (R5).
UseView ==
  /\ view.whole
  /\ view' = NoView
  /\ UNCHANGED <<stored, live, sealed, sealedAt, copy, phase, attempt, durable,
                 pending, history, seals, cut, steps, crashes>>
  /\ SweepBuffers(buffers)

-----------------------------------------------------------------------------
\* The point (ADR 0068 sections 2, 4 and 5).

\* Seal: the live set becomes the sealed set.
Seal ==
  /\ phase = "Idle"
  /\ HasChange(live)
  /\ sealed' = live
  /\ live' = NoChanges
  /\ sealedAt' = Len(history)
  /\ seals' = seals \cup {Len(history)}
  /\ phase' = "Building"
  /\ buffers' = [i \in Ids |-> IF i \in RefsOf(live.chunks)
                                 THEN [buffers[i] EXCEPT !.wasSealed = TRUE]
                                 ELSE buffers[i]]
  /\ UNCHANGED <<stored, view, copy, attempt, durable, pending, history, cut,
                 steps, crashes>>

\* SwapDoubt: the new root is made, its attempt is sent, and no reply comes.
SwapDoubt ==
  /\ "InDoubt" \in Faults
  /\ phase = "Building"
  /\ phase' = "Doubt"
  /\ attempt' = NewRoot
  /\ pending' = pending \cup {NewRoot}
  /\ UNCHANGED <<stored, live, sealed, sealedAt, buffers, view, copy, durable,
                 history, seals, cut, steps, crashes>>

\* Land: an attempt without a reply takes effect. No other one can after it (J10).
Land ==
  /\ \E r \in pending : durable' = r
  /\ pending' = {}
  /\ UNCHANGED <<stored, live, sealed, sealedAt, buffers, view, copy, phase,
                 attempt, history, seals, cut, steps, crashes>>

\* End: the point is stored. In a doubt, the durable root is that of its attempt.
End ==
  /\ \/ /\ phase = "Building"
        /\ stored' = NewRoot
        /\ durable' = NewRoot
        /\ pending' = {}
     \/ /\ phase = "Doubt"
        /\ durable = attempt
        /\ stored' = attempt
        /\ UNCHANGED <<durable, pending>>
  /\ sealed' = NoChanges
  /\ sealedAt' = 0
  /\ phase' = "Idle"
  /\ attempt' = NoRoot
  /\ UNCHANGED <<live, view, copy, history, seals, cut, steps, crashes>>
  /\ SweepBuffers(buffers)

\* GiveBack: the point is not stored, and its set goes back under the live set.
GiveBack ==
  /\ \/ /\ phase = "Building"
        /\ "StoreFails" \in Faults
     \/ /\ phase = "Doubt"
        /\ durable # attempt
  /\ live' = [chunks |-> [s \in Slots |-> Visible(s)],
              size   |-> IF live.size = NoSize THEN sealed.size ELSE live.size,
              keep   |-> KeepNow,
              mode   |-> IF live.mode = 0 THEN sealed.mode ELSE live.mode,
              tree   |-> IF live.tree = NoTree THEN sealed.tree ELSE live.tree]
  /\ sealed' = NoChanges
  /\ sealedAt' = 0
  /\ phase' = "Idle"
  /\ attempt' = NoRoot
  /\ UNCHANGED <<stored, view, copy, durable, pending, history, seals, cut,
                 steps, crashes>>
  /\ SweepBuffers(buffers)

\* Crash: the process ends at any point, and another one loads the durable root (J8).
Crash ==
  /\ crashes < MaxCrashes
  /\ crashes' = crashes + 1
  /\ stored' = [durable EXCEPT !.upTo = 1]
  /\ durable' = [durable EXCEPT !.upTo = 1]
  /\ live' = NoChanges
  /\ sealed' = NoChanges
  /\ sealedAt' = 0
  /\ buffers' = [i \in Ids |-> NoBuffer]
  /\ view' = NoView
  /\ copy' = NoCopy
  /\ phase' = "Idle"
  /\ attempt' = NoRoot
  /\ pending' = {}
  /\ history' = <<FileOf(durable)>>
  /\ seals' = {1}
  /\ cut' = {p \in cut : durable.bytes[p[1]] # p[2]}
  /\ UNCHANGED steps

-----------------------------------------------------------------------------
\* The specification.

Next ==
  \/ \E w \in Writes : Write(w) \/ CopyChunk(w)
  \/ ChangeCopy
  \/ \E n \in Sizes : Resize(n)
  \/ Create
  \/ Chmod
  \/ TakeView
  \/ TakeOld
  \/ UseView
  \/ Seal
  \/ SwapDoubt
  \/ Land
  \/ End
  \/ GiveBack
  \/ Crash

Spec == Init /\ [][Next]_Vars

-----------------------------------------------------------------------------
\* Properties (ADR 0068 section 11).

\* A read gives the newest bytes of the moment of its view: the read that runs, and
\* one that would begin now (R5).
NewestBytes ==
  /\ NewestFile = DataOf(history[Len(history)])
  /\ view.whole => BytesOf(view) = DataOf(history[view.at])

\* A byte that was cut never comes back (J11).
CutStaysCut == \A o \in Cells : <<o, NewestFile.bytes[o]>> \notin cut

\* A stored root is the file at one seal, with its mode.
StoredIsOneState ==
  \A r \in Roots : \E i \in seals : FileOf(r) = history[i]

\* The record in a stored root has the tree of all data up to its seal.
TreeIsNewest == \A r \in Roots : DataOf(r) = DataOf(history[r.upTo])

=============================================================================
