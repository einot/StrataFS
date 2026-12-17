---------------------------- MODULE NfsDurability ----------------------------
\* When the NFS and MOUNT calls strata answers are in the bucket: across a
\* clean shutdown, and at any moment a crash may come. These are two slices of
\* the module ADR 0013 section 1 names, which the owner's decision of
\* 2026-12-06 put before FileData and Budget (ADR 0013, its Revised line of
\* that date).
\*
\* The second slice, the synchronous procedures, is ADR 0042's, for #83. It
\* must show that today's design answers a call before the bucket holds its
\* change, the gap that ADR accepts, and that a design that commits before it
\* replies does not (SyncOpsDurable, CommitBeforeReply).
\*
\* The first slice, shutdown, is written for #82, "A clean shutdown answers
\* calls after its last commit, and then loses them", before the lifecycle
\* ADR that fixes it, as ADR 0013 section 8 has a change of behaviour go spec
\* first. It must show:
\*   - that a clean shutdown answers no call whose change the final commit
\*     does not hold (ShutdownLosesNothing);
\*   - that no record read after shutdown begins is executed
\*     (NoLateDispatch);
\*   - that shutdown makes no call fail and then answers it with that
\*     failure (ShutdownFailsNoCall);
\*   - and that the final commit is the last commit, so that the process's
\*     exit cuts none (FinalIsLast).
\* docs/tla/trace.tsv gives the Go symbols that perform each action at the
\* commit below, and docs/vocabulary.md, V5, gives every name. Six of the
\* Fixes members are the fix ADR 0033, the lifecycle ADR, decides, and a
\* configuration without them describes the code as it was at 37be4f6. The
\* seventh, CommitBeforeReply, no code has: it is the redesign's (ADR 0042
\* section 4).
\*
\* Checked against 5ec6b73.
\* Revised: 2026-12-17 -- comments only. The trace pass for ADR 0060, made
\*   by reading coder's commit for it, 5ec6b73. That commit changed
\*   FS.syncCommit, which now encodes the seal's copy of the namespace after
\*   it releases the commit gate and before the flight. The two rows of
\*   trace.tsv that name FS.syncCommit, OwnCommit's and OwnCommitFails',
\*   were read there, and each holds as it is: syncCommit runs holding
\*   commitMu, which Sync holds, and it refuses a Closed mount before it
\*   reads FS.dirty. R1 holds too. The flight's store calls send bytes that
\*   encodeSealed made from the copy the seal took, and they read no state
\*   FS.mu protects. The row that names run stays read at 5a50d84, the
\*   rows that name Server.serveConn at e94beb9, those that name
\*   Server.admit at 5967457, those that name main, stopServing and
\*   finalCommit at b9a0685, those that name createEntry and Rename at
\*   0863080, and every other row at a78089a. No row of trace.tsv changes,
\*   and no action, variable, property or configuration moved.
\* Revised: 2026-12-17 -- comments only. The trace pass for ADR 0059, made
\*   by reading coder's commit for it, 5a50d84, which changed run in
\*   cmd/strata/main.go and no other traced function. The row of trace.tsv
\*   that names run, Init's, was read there, and holds as it is: run now
\*   routes Go's standard logger right after it makes its logger, and
\*   defers the restore before anything else that row names, so run still
\*   makes the server and starts Run before its deferred final commit, and
\*   then serves. The restore runs after the final commit. No lock is
\*   taken, and the module models no log. The rows that name
\*   Server.serveConn stay read at e94beb9, those that name Server.admit at
\*   5967457, Shutdown's at a78089a, those that name main, stopServing and
\*   finalCommit at b9a0685, those that name createEntry and Rename at
\*   0863080, and every other row at a78089a. No row of trace.tsv changes,
\*   and no action, variable, property or configuration moved.
\* Revised: 2026-12-17 -- comments only. The trace pass for ADR 0058, made
\*   by reading coder's commit for it, e94beb9. The six rows of trace.tsv
\*   that name Server.serveConn (Admit, Refuse, StopRead, Reply, Hangup,
\*   DrainCalls) were read there, and each holds as it is, its locks
\*   included. The reply goroutine sets the write deadline, writes, and on
\*   a missed deadline closes the socket and logs, all in the hold of
\*   rpcConn.writeMu that Reply's row names, after its check that
\*   connState is not Closed. It fires nothing and takes no Server.lifeMu.
\*   The read loop's end then fires connStopRead and, after the Wait,
\*   connHangup, as StopRead's and Hangup's rows say. So a missed deadline
\*   closes as J10 says. The rows that name Server.admit stay read at
\*   5967457, Shutdown's at a78089a, the row that names run at ac2188d,
\*   those that name main, stopServing and finalCommit at b9a0685, those
\*   that name createEntry and Rename at 0863080, and every other row at
\*   a78089a. No row of trace.tsv changes, and no action, variable,
\*   property or configuration moved.
\* Revised: 2026-12-17 -- comments only. ADR 0058 (#237) adds a fourth way
\*   for a connection to close while the server is Serving: a reply not
\*   written within 30 s closes its socket, as a client that leaves does.
\*   Leaves out's bullet on a connection closing on its own, and J10, now
\*   name it. No action, variable, property or configuration moved. The
\*   rows of trace.tsv that name Server.serveConn are read again against
\*   coder's commit for that ADR, and the Checked against line then moves
\*   to it.
\* Revised: 2026-12-17 -- comments only. The trace pass for ADR 0056, made
\*   by reading coder's commit for it, 5967457, which changed only
\*   internal/sunrpc/rpc.go among the code. The eight rows of trace.tsv that
\*   name Server.admit and Server.serveConn (Admit, Refuse, StopRead, Reply,
\*   Hangup, DrainCalls) were read there, and each holds as it is, its locks
\*   included. admit now also reads, in the same hold of Server.lifeMu,
\*   whether the connection is registered, and adds the call to its pending
\*   count beside its WaitGroup; its Refuse is still the refusal once the server is not Serving, and its
\*   refusal of an unregistered connection is J10's eviction. A loop end
\*   that finds the server not Serving releases Server.lifeMu before the
\*   Fire of connStopRead under rpcConn.writeMu, as StopRead's row says.
\*   Eviction, the idle close and a late record each close as J10 says, and
\*   no admitted call is answered or dropped but by Reply or at Hangup.
\*   Shutdown did not change, so its rows stay read at a78089a. The row
\*   that names run stays read at ac2188d, those that name main,
\*   stopServing and finalCommit at b9a0685, those that name createEntry and
\*   Rename at 0863080, and every other row at a78089a. No row of trace.tsv
\*   changes, and no action, variable, property or configuration moved.
\* Revised: 2026-12-17 -- comments only. ADR 0056 (#119) adds three ways
\*   for a connection to close while the server is Serving: an eviction at
\*   the limit of 64 connections, an idle close after 6 minutes, and a
\*   record that does not arrive in time. Leaves out's bullet on a
\*   connection closing on its own, and J10, now name them. No action,
\*   variable, property or configuration moved. The rows of trace.tsv that
\*   name Server.serveConn and Server.admit are read again against coder's
\*   commit for that ADR, and the Checked against line then moves to it.
\* Revised: 2026-12-17 -- comments only. Coder's commit for ADR 0055,
\*   ac2188d, changed one line of run in cmd/strata/main.go: its logger is
\*   now newLogger's, the text handler behind the log limit. So the row of
\*   trace.tsv that names run, Init's, was read there on 2026-12-17, and
\*   holds as it is: run still makes the server and starts Run before its
\*   deferred final commit, and then serves. A dropped record changes no
\*   path, and the limit's mutex is never held while it writes or while it
\*   takes another lock. The rows that name main, stopServing and
\*   finalCommit, which that commit did not change, stay read at b9a0685.
\*   No row of trace.tsv changes, and no action, variable, property or
\*   configuration moved.
\* Revised: 2026-12-13 -- comments only. The commit for ADR 0046, b9a0685,
\*   split run in cmd/strata/main.go, so the six rows of trace.tsv that name
\*   run, main, stopServing and finalCommit were read there. ADR 0047
\*   (854ca07) changed createEntry and Rename, whose rows were read at
\*   0863080. Every other row was last read at a78089a. Each holds as it is:
\*   no row of trace.tsv changes, and no action, variable, property or
\*   configuration moved.
\* Revised: 2026-12-12 -- ADR 0042's slice for the synchronous procedures
\*   (#83): the property SyncOpsDurable, the member CommitBeforeReply, which
\*   Apply consults, and Assumptions J13 to J15. No variable, action,
\*   constant or reduction is added, and Apply is as it was in a
\*   configuration without the member, so each earlier configuration has the
\*   states and the outcome it had, as the session's runs of the eleven
\*   before and after the change showed. The trace was read again, whole, at
\*   a78089a: no row of trace.tsv changes.
\* Revised: 2026-12-06 -- ADR 0033's code (coder's eaad27e): the six members
\*   now exist, and each action's Go line names the symbols trace.tsv gives
\*   it in that code, where it named those of 37be4f6. The four
\*   configurations that named #82 flip to MustHold with every member, as
\*   ADR 0013 section 7 has a landed fix flip its defect's configurations.
\*   No action, variable, property or reduction moved.
\*
\* Scope
\*   - One writable mount, served by one process, and the connections in
\*     Conns, each carrying CallsPerConn calls.
\*   - Two kinds of call, by how strata answers them (Assumption J2): a
\*     memory call is answered once its change is in memory, and a sync call
\*     makes a commit of its own before it is answered. With
\*     CommitBeforeReply a memory call does too.
\*   - The server's lifecycle (serverState: Serving, Draining, Stopped), each
\*     connection's (connState: Open, Draining, Closed), and the mount mode's
\*     Closed state.
\*   - Admission: whether a record read from a connection is executed
\*     (Admit) or refused (Refuse), and the end of reading (StopRead).
\*   - A call's change (Apply), a sync call's own commit (OwnCommit,
\*     OwnCommitFails), and its reply (Reply).
\*   - The drain: a connection closing once its calls are answered (Hangup),
\*     and the drain's end, when every connection has closed (DrainCalls) or
\*     at its bound (DrainTimeout).
\*   - Run's committer: its periodic commits (Tick) and its stop
\*     (CommitterStop).
\*   - The final commit (FinalCommit) and the process's exit (Exit).
\*
\* Leaves out
\*   - The commit protocol: how a commit reaches the bucket, its failures,
\*     other mounts and crashes are CommitProtocol's. Here a commit is one
\*     step that succeeds, but where a cancelled context may end it (R1,
\*     Assumption J3).
\*   - A failed final commit. Go's run returns it as an error and exits with
\*     status 1 (ADR 0016 section 3), so that shutdown is not clean, and
\*     what it loses is what a failed commit loses (Assumption J4).
\*   - A crash as an action, and the mount after it. A crash in any state
\*     leaves the bucket as committed has it there, so SyncOpsDurable, which
\*     every state must meet, speaks of a crash at each of them (J14).
\*   - Time, and so how long a change waits for its commit. ADR 0042 section
\*     2 derives that bound from the code; nothing here checks it.
\*   - The write verifier, UNSTABLE writes against COMMIT, and a client's
\*     resend: the slice of #44, with V5's FreshVerifier, ClientResend and
\*     StableWritesDurable.
\*   - The duplicate request cache (ADR 0002): a refused record never
\*     reaches dispatch, so it never makes an entry.
\*   - The budget's wait (ADR 0003 section 4): a Write it holds is a call
\*     still running, whatever it waits for (Assumption J3).
\*   - A read-only or diverged mount: a read-only one makes no commit, and a
\*     diverged one refuses every commit (ADR 0011, ADR 0022).
\*   - The accept loop and its retries (ADR 0016 section 1): a failed Accept
\*     that ends serving begins shutdown as a signal does (StopDispatch).
\*   - Delivery of a reply once it is written, and a connection closing on
\*     its own while the server is Serving: by its client, by an eviction at
\*     the connection limit, by an idle close, because a record did not
\*     arrive in time (ADR 0056), or because a reply was not written in time
\*     (ADR 0058; Assumption J10).
\*   - A second signal, which ADR 0016 section 2 keeps caught until the final
\*     commit is done, and a panic in run.
\*
\* Reductions (ADR 0013 section 4)
\*   R1.  A commit is one action, at its seal: Tick, OwnCommit, the commit in
\*        CommitterStop without OneFinalCommit, and FinalCommit. FS.commitMu
\*        serialises commits (ADR 0023 section 4), so none overlaps another.
\*        A commit carries the changes made before its seal. A change made
\*        during its flight (ADR 0023 section 3) touches state FS.mu
\*        protects, which the flight's store calls do not read, since they
\*        send bytes the seal fixed, so it moves after the whole commit, as
\*        does its reply, which touches only its connection. A commit that
\*        fails takes effect nowhere, which is no step (Assumption J3), and
\*        an exit in the middle of one leaves the bucket as an exit before or
\*        after it would, which CommitProtocol shows for any cut commit.
\*   R2.  Apply is one action: the change a call makes in one hold of FS.mu,
\*        or for a WRITE in bufferWrite's hold of its openFile.mu and FS.mu
\*        (ADR 0032 section 2), or for a SETATTR with a size in truncate's
\*        holds, which ADR 0012 makes enter a commit whole or not at all.
\*        mutable() is read before it holding no lock, and is not modelled
\*        (Assumption J5).
\*   R3.  Reply is the write of one reply record, under the connection's
\*        write lock, writeMu in serveConn. A closed socket takes no record,
\*        so Reply needs a connection that is not Closed, with or without
\*        CloseAtBound.
\*   R4.  Admit and Refuse each fold the read of one record with the
\*        decision taken on it: the record is in the connection from Init
\*        (Assumption J1), and reading it changes nothing another process
\*        reads. With StopAdmission the decision is made in one hold of the
\*        lock that StopDispatch holds too, so it is one step with the
\*        state it reads.
\*   R5.  DrainTimeout folds, with CloseAtBound, the close of every
\*        connection into the drain's end. Each close is a hold of that
\*        connection's write lock; a reply on another connection that Go
\*        writes between two of them precedes its own connection's close, so
\*        it moves before the action, and an Apply between them commutes
\*        with every close.
\*   R6.  FinalCommit folds, with CloseAfterFinal, the mount mode's Close
\*        into the final commit, since the fix makes both in one hold of
\*        FS.commitMu, which every commit takes before it reads the mode.
\*   R7.  Exit ends the process, and every goroutine with it, so no action
\*        is enabled after it.
\*
\* Assumptions (judgement calls, not requirements)
\*   J1.  Every call's record is on its connection from Init, and the server
\*        reads it whenever Admit or Refuse takes it, so a record may arrive
\*        at any point of a behaviour, before shutdown or after it. Records
\*        are read in any order, where TCP gives each connection's in order;
\*        that only adds behaviours.
\*   J2.  A call's kind is how strata answers it, not RFC 1813 section 1.6's
\*        class. A memory call stands for any call answered once its change
\*        is in memory: CREATE, MKDIR, SYMLINK, REMOVE, RMDIR, RENAME,
\*        SETATTR and an UNSTABLE WRITE. A sync call stands for a WRITE whose
\*        stable_how is DATA_SYNC or FILE_SYNC, which Write commits through
\*        syncFileAndNamespace, and COMMIT, which Commit commits through
\*        Sync. RFC 1813 section 1.6 counts the namespace procedures among
\*        the synchronous ones; that they are memory calls here is #83's
\*        gap, which ADR 0042 section 5 states in these terms (the owner's
\*        decision 2 of 2026-12-06 accepted it until the redesign).
\*   J3.  Contexts. A memory call reads no context. A sync call's own commit
\*        under a cancelled context may fail, as every S3 call does, or
\*        succeed, as on a Local bucket, whose methods do not read their
\*        context; the model allows both. A periodic commit is allowed
\*        whatever its context, for the same reason. The final commit runs
\*        under a fresh context and succeeds (J4).
\*   J4.  The final commit succeeds. ShutdownLosesNothing is a statement
\*        about a clean shutdown, and one whose final commit fails is not
\*        clean (Leaves out).
\*   J5.  Apply does not read the mode. Go reads mutable() before the
\*        change, holding no lock (ADR 0013 Assumption 9), so a call that
\*        passed it can change memory after the mode is Closed. Allowing
\*        every Apply only adds behaviours, and no property reads mem but
\*        through a commit or a reply.
\*   J6.  One writable mount. ReadOnly and Diverged are CommitProtocol's;
\*        the lifecycle ADR gives each its edge to Closed.
\*   J7.  OneFinalCommit has no MustFail configuration. With CloseAfterFinal,
\*        a commit the committer makes after the final one is refused, and
\*        one it makes before is harmless, so no property tells the member
\*        apart, as CommitProtocol's J21 reads ADR 0013 section 7 for
\*        UnlockedCommit. It is a member so that one module describes the
\*        committer with and without the fix.
\*   J8.  Without the members, serverState stands for whether serveCtx is
\*        cancelled: "Serving" until the signal, and "Draining" after it.
\*        "Stopped", DrainCalls and DrainTimeout have no Go counterpart
\*        without DrainFirst or CloseAtBound, and change nothing any guard
\*        reads without them; StopRead has none without StopAdmission.
\*   J9.  The drain's bound may expire at any point of the drain:
\*        DrainTimeout is enabled whenever the server is Draining. Its value
\*        is the lifecycle ADR's.
\*   J10. A call is answered when its reply record is written to its
\*        connection. Whether the client receives it is the transport's: a
\*        reply lost with the connection makes a hard-mounted client resend
\*        the call after the restart, which then executes it again. That
\*        loses no change, though a non-idempotent call executed twice can
\*        answer an error, as after any restart (ADR 0002). The server closes
\*        a connection while Serving in three ways (ADR 0056 section 8), and
\*        none leaves an admitted call unanswered by a new path. An eviction
\*        closes a connection with no call outstanding, which admits none
\*        after it. An idle close decides with no call outstanding and reads
\*        nothing after. A record that does not arrive in time ends reading,
\*        and the connection then answers every call it admitted, as on end
\*        of file. StopRead and Refuse need the server not Serving, so none
\*        of the three is an action here. A fourth way is ADR 0058's: a reply
\*        not written within 30 s closes the socket, as a client that leaves
\*        does. That reply, and every reply written on the connection after
\*        it, is lost with the connection, as above. Reply still counts each
\*        of them as written, which only adds answers that Go does not give,
\*        so every property about answered calls still covers the code.
\*   J11. NFS, MOUNT and NULL calls alike: admission and the drain are the
\*        RPC layer's, and do not read the program.
\*   J12. The configurations' bounds and tiers are judgement calls.
\*   J13. SyncOpsDurable reads every call as one of the procedures RFC 1813
\*        section 1.6 calls synchronous, so a memory call stands there for a
\*        namespace procedure alone. An UNSTABLE WRITE and a SETATTR are
\*        memory calls too (J2), but the RFC promises neither on stable
\*        storage, and the property says nothing of them. No constant tells
\*        them apart, since every configuration on main would then need it,
\*        and they are append-only (ADR 0013 section 7).
\*   J14. A crash needs no action. It loses memory and keeps every store call
\*        that took effect (ADR 0013 section 4), and one in the middle of a
\*        commit leaves the bucket as before or after it (R1). So the bucket
\*        after a crash in a state is that state's committed, and a call
\*        answered by then and not in it is the change the crash undoes.
\*   J15. CommitBeforeReply is one commit per call, OwnCommit, though the
\*        redesign's is a group commit, in which one consistency point
\*        answers every call waiting for it. The difference changes no
\*        property: under either, a call is answered only after a commit
\*        sealed since its change has taken effect, and committed never
\*        shrinks. How such a call ends when its commit fails is
\*        OwnCommitFails's: an error, with its change still in memory.

EXTENDS Naturals

CONSTANTS
  Conns,         \* the connections, by name
  CallsPerConn,  \* bound: how many calls each connection carries
  SyncSeqs,      \* which of each connection's calls, by number, are sync
  Fixes          \* the fixes a configuration includes (ADR 0013 section 7)

\* What the Fixes members mean (docs/vocabulary.md, V5, gives each one's
\* status; each but CommitBeforeReply exists since ADR 0033's code, eaad27e):
\*   StopAdmission: a record is admitted to execution only while the server
\*     is Serving, decided in one hold of the lock StopDispatch holds, so
\*     every record read is either admitted before shutdown begins or
\*     refused; a refused record is never executed and never answered, and
\*     its connection stops reading. Shutdown also ends every blocked read,
\*     so a connection whose client sends nothing more stops reading too
\*     (StopRead). Without it, once serveCtx is cancelled, serveConn's select
\*     after each read picks dispatch or return at random, and a read
\*     blocked in readRecord stays blocked, as at 37be4f6.
\*   CallCtxAtBound: calls run under a context of their own, cancelled when
\*     the drain ends (Halt), not when shutdown begins. Without it every
\*     call runs under serveCtx, which shutdown cancels at once, as at
\*     37be4f6.
\*   DrainFirst: the final commit waits for the drain to end: until every
\*     connection has closed after answering every call it admitted
\*     (DrainCalls), or until the drain's bound (DrainTimeout). Without it
\*     run starts the final commit as soon as it returns, as at 37be4f6.
\*   CloseAtBound: at the drain's bound every connection is closed, so that
\*     a call still running then is never answered. Without it a connection
\*     closes only once its own calls have ended, as serveConn's deferred
\*     Close does at 37be4f6, so a call that outlives the bound is answered
\*     whenever it ends.
\*   OneFinalCommit: Run's committer stops when shutdown begins without a
\*     commit of its own, and the final commit waits until it has stopped.
\*     Without it the committer makes a final Sync of its own, under a fresh
\*     30 s context, and run waits for neither it nor Run, as at 37be4f6.
\*   CloseAfterFinal: the final commit and the mount mode's Close are made
\*     in one hold of FS.commitMu, and a Sync refuses a Closed mount at its
\*     top, holding FS.commitMu, as it refuses a Diverged one; so no commit
\*     follows the final one. Without it the mode stays Writable, as at
\*     37be4f6.
\*   CommitBeforeReply: every call waits, between its change and its reply,
\*     for a commit that holds the change, as only a sync call does without
\*     it (J15). No code has it: it is the redesign's commit before the reply
\*     (ADR 0042 section 4), and without it a memory call is answered from
\*     memory, as at a78089a.

AllFixes == {"StopAdmission", "CallCtxAtBound", "DrainFirst", "CloseAtBound",
             "OneFinalCommit", "CloseAfterFinal", "CommitBeforeReply"}

ASSUME
  /\ Conns # {}
  /\ CallsPerConn \in Nat
  /\ CallsPerConn > 0
  /\ SyncSeqs \subseteq 1..CallsPerConn
  /\ Fixes \subseteq AllFixes

VARIABLES
  \* The lifecycles.
  serverState,   \* the server's machine: "Serving", "Draining", "Stopped"
  connState,     \* each connection's machine: "Open", "Draining", "Closed"
  mode,          \* FS.mode, the mount mode: "Writable" or "Closed"
  committer,     \* Run's committer goroutine: "Running" or "Stopped"
  \* The calls.
  callPc,        \* where each call has got to (CallPcs, below)
  ctxLive,       \* whether the context the calls run under is not cancelled
  mem,           \* the calls whose change is in memory
  \* The bucket.
  committed,     \* the calls whose change the root pointer's snapshot holds
  \* Ghosts, which trace to no Go symbol, and the end of the process.
  lateAdmits,    \* the calls admitted after shutdown began
  finalDone,     \* the final commit has been made
  lateCommit,    \* a commit has taken effect after the final commit
  exited         \* the process has exited

-----------------------------------------------------------------------------
\* Values.

\* A call: the connection it arrives on, and its number there.
Calls == Conns \X (1..CallsPerConn)

\* The connection call x arrives on.
ConnOf(x) == x[1]

\* Whether call x makes a commit of its own before it is answered
\* (Assumption J2).
IsSync(x) == x[2] \in SyncSeqs

\* Where a call can be:
\*   "Sent":     its record is on its connection, not yet read (J1).
\*   "Running":  admitted, its change not yet made.
\*   "Applied":  a sync call, or with CommitBeforeReply any call, whose
\*               change is made and whose own commit is due.
\*   "Done":     due to be answered with success.
\*   "Failed":   due to be answered with an error that shutdown caused.
\*   "Answered": answered with success.
\*   "Errored":  answered with that error.
\*   "Dropped":  read and refused: never executed, and never answered.
CallPcs == {"Sent", "Running", "Applied", "Done", "Failed", "Answered",
            "Errored", "Dropped"}

\* The calls answered with success.
AnsweredCalls == {x \in Calls : callPc[x] = "Answered"}

\* Where a call is that was admitted and is not yet answered.
InFlightPcs == {"Running", "Applied", "Done", "Failed"}

\* The calls of connection c that were admitted and are not yet answered.
Pending(c) == {x \in Calls : ConnOf(x) = c /\ callPc[x] \in InFlightPcs}

\* The namespace holds a change no commit has taken: FS.dirty.
Dirty == mem # committed

LifeVars  == <<serverState, connState, mode, committer, ctxLive, finalDone,
               exited>>
CallVars  == <<callPc, mem>>
GhostVars == <<lateAdmits, lateCommit>>
Vars      == <<LifeVars, CallVars, committed, GhostVars>>

-----------------------------------------------------------------------------
\* Types.

TypeOK ==
  /\ serverState \in {"Serving", "Draining", "Stopped"}
  /\ connState \in [Conns -> {"Open", "Draining", "Closed"}]
  /\ mode \in {"Writable", "Closed"}
  /\ committer \in {"Running", "Stopped"}
  /\ callPc \in [Calls -> CallPcs]
  /\ ctxLive \in BOOLEAN
  /\ mem \subseteq Calls
  /\ committed \subseteq Calls
  /\ lateAdmits \subseteq Calls
  /\ finalDone \in BOOLEAN
  /\ lateCommit \in BOOLEAN
  /\ exited \in BOOLEAN

-----------------------------------------------------------------------------
\* The initial state.

\* Init: the server serving, its committer running, every connection open,
\* and every call's record on its connection (J1). Nothing is in memory that
\* the bucket does not hold.
\* Go (trace.tsv): run.
Init ==
  /\ serverState = "Serving"
  /\ connState = [c \in Conns |-> "Open"]
  /\ mode = "Writable"
  /\ committer = "Running"
  /\ callPc = [x \in Calls |-> "Sent"]
  /\ ctxLive = TRUE
  /\ mem = {}
  /\ committed = {}
  /\ lateAdmits = {}
  /\ finalDone = FALSE
  /\ lateCommit = FALSE
  /\ exited = FALSE

-----------------------------------------------------------------------------
\* Shutdown begins.

\* StopDispatch: the server's event Serving to Draining, made when a signal
\* arrives or Serve fails (ADR 0016 section 2). Without CallCtxAtBound it
\* cancels the context every call runs under, as cancelling serveCtx does at
\* 37be4f6; with it that context lives until the drain ends.
\* Go (trace.tsv): Server.Shutdown, stopServing.
StopDispatch ==
  /\ ~exited
  /\ serverState = "Serving"
  /\ serverState' = "Draining"
  /\ ctxLive' = IF "CallCtxAtBound" \in Fixes THEN ctxLive ELSE FALSE
  /\ UNCHANGED <<connState, mode, committer, finalDone, exited, CallVars,
                 committed, GhostVars>>

-----------------------------------------------------------------------------
\* Reading and admission.

\* Admit(x): the server reads x's record and starts executing it. With
\* StopAdmission only while Serving (R4); without it, after shutdown has
\* begun too, as serveConn's select may pick dispatch. A call admitted after
\* shutdown began is recorded in lateAdmits.
\* Go (trace.tsv): Server.admit, Server.serveConn.
Admit(x) ==
  /\ ~exited
  /\ callPc[x] = "Sent"
  /\ connState[ConnOf(x)] = "Open"
  /\ "StopAdmission" \in Fixes => serverState = "Serving"
  /\ callPc' = [callPc EXCEPT ![x] = "Running"]
  /\ lateAdmits' = IF serverState = "Serving"
                     THEN lateAdmits
                     ELSE lateAdmits \cup {x}
  /\ UNCHANGED <<LifeVars, mem, committed, lateCommit>>

\* Refuse(x): after shutdown has begun, the server reads x's record and
\* drops it, and its connection stops reading: the connection's event
\* StopRead, Open to Draining. x is never executed and never answered.
\* Go (trace.tsv): Server.admit, Server.serveConn.
Refuse(x) ==
  /\ ~exited
  /\ callPc[x] = "Sent"
  /\ connState[ConnOf(x)] = "Open"
  /\ serverState # "Serving"
  /\ callPc' = [callPc EXCEPT ![x] = "Dropped"]
  /\ connState' = [connState EXCEPT ![ConnOf(x)] = "Draining"]
  /\ UNCHANGED <<serverState, mode, committer, ctxLive, finalDone, exited,
                 mem, committed, GhostVars>>

\* StopRead(c): with StopAdmission, after shutdown has begun, connection c
\* stops reading without reading a record, its blocked read ended by
\* shutdown: the connection's event StopRead, Open to Draining. The records
\* still on it are never read (J8: no Go counterpart without the member).
\* Go (trace.tsv): Server.serveConn, Server.Shutdown.
StopRead(c) ==
  /\ ~exited
  /\ "StopAdmission" \in Fixes
  /\ connState[c] = "Open"
  /\ serverState # "Serving"
  /\ connState' = [connState EXCEPT ![c] = "Draining"]
  /\ UNCHANGED <<serverState, mode, committer, ctxLive, finalDone, exited,
                 CallVars, committed, GhostVars>>

-----------------------------------------------------------------------------
\* Executing and answering a call.

\* Apply(x): x's change is made in memory (R2). The mode is not read (J5). A
\* sync call's own commit is then due, and with CommitBeforeReply every
\* call's is; any other call is due to be answered at once, which is #83's
\* gap (ADR 0042 section 1).
\* Go (trace.tsv): the changing vfs.FS methods' holds.
Apply(x) ==
  /\ ~exited
  /\ callPc[x] = "Running"
  /\ mem' = mem \cup {x}
  /\ callPc' = [callPc EXCEPT ![x] =
                  IF IsSync(x) \/ "CommitBeforeReply" \in Fixes
                    THEN "Applied"
                    ELSE "Done"]
  /\ UNCHANGED <<LifeVars, committed, GhostVars>>

\* OwnCommit(x): the commit an "Applied" call waits for takes effect,
\* carrying every change in memory, whichever call made it (R1), whatever its
\* context (J3); Sync refuses a Closed mount at its top. A commit after the
\* final one is recorded in lateCommit.
\* Go (trace.tsv): FS.Commit, FS.syncFileAndNamespace, FS.Sync,
\* FS.syncCommit.
OwnCommit(x) ==
  /\ ~exited
  /\ callPc[x] = "Applied"
  /\ mode = "Writable"
  /\ committed' = mem
  /\ lateCommit' = (lateCommit \/ (finalDone /\ Dirty))
  /\ callPc' = [callPc EXCEPT ![x] = "Done"]
  /\ UNCHANGED <<LifeVars, mem, lateAdmits>>

\* OwnCommitFails(x): the commit an "Applied" call waits for fails because
\* shutdown cancelled its context, as on S3 (J3), or because the mount is
\* Closed; its change stays in memory. The
\* call is due to be answered with an error: NFS3ERR_IO, or for a Closed
\* mount NFS3ERR_JUKEBOX (ADR 0033 section 5).
\* Go (trace.tsv): FS.Commit, FS.syncFileAndNamespace, FS.Sync,
\* FS.syncCommit.
OwnCommitFails(x) ==
  /\ ~exited
  /\ callPc[x] = "Applied"
  /\ (~ctxLive \/ mode # "Writable")
  /\ callPc' = [callPc EXCEPT ![x] = "Failed"]
  /\ UNCHANGED <<LifeVars, mem, committed, GhostVars>>

\* Reply(x): x's reply is written to its connection, which must not be
\* Closed, since a closed socket takes no record (R3).
\* Go (trace.tsv): Server.serveConn.
Reply(x) ==
  /\ ~exited
  /\ callPc[x] \in {"Done", "Failed"}
  /\ connState[ConnOf(x)] # "Closed"
  /\ callPc' = [callPc EXCEPT ![x] = IF callPc[x] = "Done"
                                       THEN "Answered"
                                       ELSE "Errored"]
  /\ UNCHANGED <<LifeVars, mem, committed, GhostVars>>

-----------------------------------------------------------------------------
\* The drain.

\* Hangup(c): connection c, which has stopped reading, closes once every
\* call it admitted is answered: the connection's event Hangup, Draining to
\* Closed. serveConn did the same at 37be4f6, waiting for its WaitGroup
\* before its deferred Close.
\* Go (trace.tsv): Server.serveConn; Server.Shutdown at the bound, which
\* DrainTimeout folds (R5).
Hangup(c) ==
  /\ ~exited
  /\ connState[c] = "Draining"
  /\ Pending(c) = {}
  /\ connState' = [connState EXCEPT ![c] = "Closed"]
  /\ UNCHANGED <<serverState, mode, committer, ctxLive, finalDone, exited,
                 CallVars, committed, GhostVars>>

\* Halt: the server's event Draining to Stopped, which DrainCalls and
\* DrainTimeout conjoin. With CallCtxAtBound it cancels the calls' context.
Halt ==
  /\ serverState' = "Stopped"
  /\ ctxLive' = IF "CallCtxAtBound" \in Fixes THEN FALSE ELSE ctxLive

\* DrainCalls: the drain ends because every connection has closed (J8).
\* Go (trace.tsv): Server.Shutdown, Server.serveConn.
DrainCalls ==
  /\ ~exited
  /\ serverState = "Draining"
  /\ \A c \in Conns : connState[c] = "Closed"
  /\ Halt
  /\ UNCHANGED <<connState, mode, committer, finalDone, exited, CallVars,
                 committed, GhostVars>>

\* DrainTimeout: the drain ends at its bound, which may come at any point of
\* it (J9). With CloseAtBound every connection is closed in the same step
\* (R5), so a call still running is never answered (J8).
\* Go (trace.tsv): Server.Shutdown.
DrainTimeout ==
  /\ ~exited
  /\ serverState = "Draining"
  /\ Halt
  /\ connState' = IF "CloseAtBound" \in Fixes
                    THEN [c \in Conns |-> "Closed"]
                    ELSE connState
  /\ UNCHANGED <<mode, committer, finalDone, exited, CallVars, committed,
                 GhostVars>>

-----------------------------------------------------------------------------
\* Run's committer.

\* Tick: a periodic commit takes effect, carrying every change in memory
\* (R1), whatever its context (J3). Sync returns at once when the namespace
\* is clean, and refuses a Closed mount.
\* Go (trace.tsv): FS.committer.
Tick ==
  /\ ~exited
  /\ committer = "Running"
  /\ mode = "Writable"
  /\ Dirty
  /\ committed' = mem
  /\ lateCommit' = (lateCommit \/ finalDone)
  /\ UNCHANGED <<LifeVars, CallVars, lateAdmits>>

\* CommitterStop: the committer sees shutdown and returns. Without
\* OneFinalCommit it first makes a final commit of its own, which a Closed
\* mount would refuse.
\* Go (trace.tsv): FS.committer, stopServing.
CommitterStop ==
  /\ ~exited
  /\ committer = "Running"
  /\ serverState # "Serving"
  /\ committer' = "Stopped"
  /\ IF "OneFinalCommit" \notin Fixes /\ mode = "Writable" /\ Dirty
       THEN /\ committed' = mem
            /\ lateCommit' = (lateCommit \/ finalDone)
       ELSE UNCHANGED <<committed, lateCommit>>
  /\ UNCHANGED <<serverState, connState, mode, ctxLive, finalDone, exited,
                 CallVars, lateAdmits>>

-----------------------------------------------------------------------------
\* The end.

\* Close: the mount mode's event, Writable to Closed, which FinalCommit
\* conjoins with CloseAfterFinal (R6).
Close == mode' = "Closed"

\* FinalCommit: run's final commit, under a fresh context (ADR 0016
\* section 3), carrying every change in memory. The mode is Writable here,
\* since only this action closes it. With DrainFirst it waits for the drain
\* to end, with OneFinalCommit for the committer to stop, and with
\* CloseAfterFinal it closes the mount in the same step (R6).
\* Go (trace.tsv): FS.Close, finalCommit, stopServing.
FinalCommit ==
  /\ ~exited
  /\ ~finalDone
  /\ serverState # "Serving"
  /\ "DrainFirst" \in Fixes => serverState = "Stopped"
  /\ "OneFinalCommit" \in Fixes => committer = "Stopped"
  /\ committed' = mem
  /\ finalDone' = TRUE
  /\ IF "CloseAfterFinal" \in Fixes THEN Close ELSE UNCHANGED mode
  /\ UNCHANGED <<serverState, connState, committer, ctxLive, exited,
                 CallVars, GhostVars>>

\* Exit: run returns after its final commit, and the process ends, with
\* every goroutine still running (R7).
\* Go (trace.tsv): main.
Exit ==
  /\ ~exited
  /\ finalDone
  /\ exited' = TRUE
  /\ UNCHANGED <<serverState, connState, mode, committer, ctxLive, finalDone,
                 CallVars, committed, GhostVars>>

-----------------------------------------------------------------------------
\* The specification.

Next ==
  \/ StopDispatch
  \/ \E x \in Calls :
       \/ Admit(x)
       \/ Refuse(x)
       \/ Apply(x)
       \/ OwnCommit(x)
       \/ OwnCommitFails(x)
       \/ Reply(x)
  \/ \E c \in Conns :
       \/ StopRead(c)
       \/ Hangup(c)
  \/ DrainCalls
  \/ DrainTimeout
  \/ Tick
  \/ CommitterStop
  \/ FinalCommit
  \/ Exit

Spec == Init /\ [][Next]_Vars

-----------------------------------------------------------------------------
\* Properties.

\* Once the process has exited after its final commit, every call answered
\* with success has its change in the bucket: a clean shutdown answers no
\* call that it then loses (#82).
ShutdownLosesNothing ==
  exited => AnsweredCalls \subseteq committed

\* No record read after shutdown began was executed (#82).
NoLateDispatch == lateAdmits = {}

\* No call was answered with an error that shutdown caused: a call shutdown
\* lets answer, it lets succeed (#82).
ShutdownFailsNoCall == \A x \in Calls : callPc[x] # "Errored"

\* No commit took effect after the final commit, so the final commit is the
\* last write of the bucket and the exit cuts no commit (#82).
FinalIsLast == ~lateCommit

\* In every state, every call answered with success has its change in the
\* bucket, so that a crash then undoes none of them (J14): what RFC 1813
\* section 1.6 lets a client assume of the procedures it calls synchronous,
\* which every call stands for here (J13); SyncOps means those, not this
\* module's sync calls (J2). Today's design violates it, through a memory
\* call answered before any commit has taken it: #83's gap, which ADR 0042
\* accepts until the redesign. With CommitBeforeReply it holds.
\* ShutdownLosesNothing asks the same of one state only, after a clean exit.
SyncOpsDurable == AnsweredCalls \subseteq committed

=============================================================================
