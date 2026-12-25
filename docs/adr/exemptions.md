# Exemptions from the state and policy rules

This is the register that
[ADR 0018](0018-state-machines-and-policies-are-a-standing-rule.md) §4 keeps:
every exemption from its rules that an ADR has granted, in force or revoked.
It is not an ADR, and editing it revises none. A row restates the ADR it
cites, which is the authority for the row's code and reason; where the two
disagree, the row is the bug.

The rules are ADR 0018 §1's: the state rule, the policy rule and the link.

**How it changes** (ADR 0018 §4):

- The PR that carries an ADR granting an exemption adds its row, under the
  next number.
- The PR that carries an ADR revoking one marks its row "revoked by
  ADR NNNN".
- The PR whose ADR restates one, with a reason that still holds, adds that
  ADR to its row.
- No row is removed or renumbered, and no number is reused.

| | What | Code | Exempt from | Granted by | Status |
|---|---|---|---|---|---|
| E1 | The write budget | `budget`, in `internal/blobfs/budget.go` | the state rule | ADR 0018 §4, with ADR 0014 §1's reason | in force |
| E2 | The duplicate request cache | `replyCache` and `cacheState`, in `internal/sunrpc/cache.go` | the state rule | ADR 0018 §4, with ADR 0014 §1's reason | in force |
| E3 | `Sync`'s phases, the commit's flight and the locks that order them | `(*FS).Sync`, `(*FS).seal`, `(*FS).encodeSealed`, `(*FS).commitSealed` and `(*FS).applyLocked`, in `internal/blobfs/commit.go`; `FS.commitGate` and `FS.commitMu`, in `internal/blobfs/fs.go` | the state rule | ADR 0018 §4, with ADR 0014 §1's reason; restated by ADR 0023 §8, which adds the flight and `FS.commitMu`; restated by ADR 0060 §8, which adds the encode | in force |
| E4 | The per-index buffered state | `openFile.dirty` and `openFile.pendingTrim`, in `internal/blobfs/fs.go` | the state rule | ADR 0018 §4, with ADR 0014 §1's reason | in force |
| E5 | The unsettled mark | `openFile.unsettled`, in `internal/blobfs/fs.go` | the state rule | ADR 0018 §4, with ADR 0014 §1's reason | in force |
| E6 | The XDR reader's sticky error | `xdr.Reader`'s `err`, read through `Err`, in `internal/xdr/xdr.go` | the state rule | ADR 0018 §4, with ADR 0014 §1's reason | in force |
| E7 | The store's retries | `(*S3).do`, in `internal/store/s3.go` | the state rule | ADR 0018 §4, with ADR 0014 §1's reason | in force |
| E8 | The flag checks | `chunkSizeBytes`, `cacheBytes`, `commitInterval` and `ownerID`, in `cmd/strata/main.go`; the checks that `runCreate` makes of its command line, in `cmd/strata/create.go`, which part P7 of ADR 0067 §14 adds | the policy rule | ADR 0018 §4, which restates ADR 0014 §1's reason; restated by ADR 0067 §10, which adds those of `strata create` | in force |
| E9 | `--check` | `runCheck` and its probes, in `cmd/strata/check.go` | the state rule | ADR 0018 §4, with ADR 0014 §1's reason | in force |
| E10 | The `MaxFileSize` clamp | the clamp in `(*FS).Write`, in `internal/blobfs/fs.go` | the policy rule | ADR 0018 §4, with ADR 0014 §1's reason | in force |
| E11 | The mount gate | `(*FS).mutable`, in `internal/blobfs/fs.go` | the policy rule's "in `internal/policy`" | ADR 0018 §4 | in force |
| E12 | `ACCESS`'s read-only mask | the mask in `(*FS).Access`, in `internal/blobfs/fs.go` | the policy rule's "in `internal/policy`" | ADR 0018 §4 | revoked by ADR 0027 |
| E13 | The namespace dirty flag | `FS.dirty`, in `internal/blobfs/fs.go` | the state rule | ADR 0023 §8, with ADR 0018 §1's reasons (all pairs legal, a hot path, pinned and tested elsewhere); restated by ADR 0024 §4, since which §8's third fact, that every hold that changes the namespace calls `markDirty`, holds without qualification | in force |
| E14 | The shutdown admission gate | `(*Server).admit`, and `(*Server).serveConn`'s refusal of a connection registered after `StopDispatch`, in `internal/sunrpc/rpc.go` | the policy rule's "in `internal/policy`" | ADR 0033 §7, with E11's reasons: it judges the server's lifecycle, not the caller, and fails closed | in force |
| E15 | The EXCLUSIVE create verifier | `inode.CreateVerf`, in `internal/blobfs/inode.go`, and its writes in `(*FS).createEntry`, `(*FS).SetAttr`, `(*FS).truncate` and `(*FS).bufferWrite`, in `internal/blobfs/fs.go` | the state rule | ADR 0041 §8: set only in the hold that makes the inode, and cleared by one event legal from either value, so a table would refuse nothing; its shape is pinned by `decodeSnapshot` (ADR 0038 §9) and its behaviour by ADR 0041 §11's tests | in force |
| E16 | The connection limit | `(*Server).serveConn`'s limit at registration, its choice of victim and its refusal, and `(*Server).admit`'s refusal of a record on a connection that is not registered, in `internal/sunrpc/rpc.go` | the policy rule's "in `internal/policy`" | ADR 0056 §8, with E14's reasons: it judges the server's connections, not the caller; `policy` could name `rpcConn` only by importing `sunrpc`; and it fails closed, refusing when no connection is idle | in force |
| E17 | How a read or a splice of a file tree stops | `crew`'s `stopped`, `err`, `panicked` and `panicValue`, in `internal/tree/read.go` | the state rule | ADR 0064 §10: `stopped` is only ever set, from either value, and a later failure or panic is legal and does not replace the first, so a table would refuse nothing; one mutex guards them, a `crew` ends with its call and is never started twice, and ADR 0064 §13's tests 16, 17 and 41 pin the behaviour | in force |
| E18 | The EXCLUSIVE create verifier of format 3 | `Record.Exclusive` and `Record.Verifier`, in `internal/inode`, and their writes in `decode`, which only `Codec.Judge` calls, in `(*Record).ClearVerifier` and in the backend's code that makes an object, which is not written yet and whose symbol the ADR that writes it adds here | the state rule | ADR 0065 §11, with E15's reasons: set only in the step that makes the object, and cleared by one event legal from either value, so a table would refuse nothing; its shape is pinned by the rule `Verifier` of ADR 0065 §2, `Codec.Change` refuses to add one, and its behaviour is pinned by ADR 0041 §11's tests | in force |
| E19 | The creation of a filesystem of format 3 | `JudgeCreation`, in `internal/volume/judge.go`, and `(*Creation).Run`, in `internal/volume/create.go`; `runCreate`, in `cmd/strata/create.go`, which part P7 of ADR 0067 §14 adds | the state rule | ADR 0067 §10: its state is in the bucket and not in memory, each run judges it anew by one pure function over the table of ADR 0067 §6, and the run is a straight line, as in E9, in which each write of `strata-config` and of `fsinfo` is conditional first, and an unconditional one follows only a 501 and a read that finds nothing, under `--allow-unconditional-root` | in force |
| E20 | That a mount has diverged, inside `internal/volume` | `Volume.diverged`, in `internal/volume/volume.go`, and its one write in `(*Volume).diverge`, in `internal/volume/swap.go` | the state rule | ADR 0067 §10, with E17's reasons: it is set once, on the verdict `Theirs`, and nothing clears it, so a table would refuse nothing; the mount mode of ADR 0068 will hold the state for the rest of the mount; and ADR 0067 §13's tests 22 and 38 pin the behaviour | in force |
| E21 | Whether a layer has logged its first compression fault | `Layer.faultLogged`, in `internal/block/layer.go`, and its one write in `(*Layer).leadStore`, in `internal/block/store.go`. PR C3 of ADR 0073 §18 adds both | the state rule | ADR 0073 §15: it is only ever set, once, by one atomic step, and an attempt to set it again is legal and logs nothing, so a table would refuse nothing; nothing but one log record depends on it; and ADR 0073 §16's property 24 pins the behaviour | in force |
| E22 | Which set has a change or holds a block | The live set and the sealed set, in `internal/change`, which is not written yet and whose symbols part P1 of ADR 0068 §16 adds here | the state rule | ADR 0068 §10: it is the place of the change and no field, and a hot path; and the models of ADR 0068 §11 pin it | in force |
| E23 | The budget of format 3, the limit *B* of one set, and the permits of a connection | `internal/budget`, and the permits in `internal/sunrpc`. Neither is written yet, and part P1 of ADR 0068 §16 adds their symbols here | the state rule | ADR 0068 §10: they are amounts and have no named states, and a call gets room or a permit if a sum stays within a limit, so a table would refuse nothing; and ADR 0068 §14's tests 9 to 11 and 13 pin the behaviour | in force |
| E24 | The gate for changes of format 3 | One pure function of the mount mode and the store health, in `internal/point`, which is not written yet and whose symbol part P1 of ADR 0068 §16 adds here | the policy rule's "in `internal/policy`" | ADR 0068 §10, with E11's reasons: it judges the mount and not the caller, and fails closed, refusing every state that it does not know | in force |
| E25 | That the store health goes back to `Answering` | The transition from `Failing` to `Answering` of the store health, in `internal/point`, which is not written yet and whose symbols part P1 of ADR 0068 §16 adds here | the link | ADR 0068 §10: it widens what the gate of E24 allows, and no caller causes it, so there is no caller for a policy to judge (ADR 0018 §5); a stored point decides it, or the end of a doubt with both sets empty; and ADR 0068 §14's test 9 checks it | in force |
