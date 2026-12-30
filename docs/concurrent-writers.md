# Concurrent writers in StrataFS

**Status** — Design assessment for bucket format 3. This document proposes a
protocol for discussion. It makes no release commitment and changes no command,
bucket format or guarantee. See the [open questions in DESIGN.md](DESIGN.md#15-open-questions).

## Abstract

Can one mount write to `/projects` while another writes to `/backup` in the
same bucket? Yes, if both mounts agree on who owns each directory and how
to publish changes to shared metadata.

Start each mount with read access only. Let it request exclusive write access
to an existing directory and everything below it. A grant on `/` covers the
whole filesystem. Readers can continue to use committed versions.

Keep one inode file and one authoritative `fsinfo` for the first prototype.
Use a conditional replacement of `fsinfo` to order both ownership changes and
consistency points. Prepare file data in parallel. When another owner commits
first, apply the local changes to the latest inode file.

The hard cases are an old owner returning after a handover, a lost reply to a
successful commit, and a delayed NFS write from an earlier grant. Prove these
cases before adding automatic expiry. The proposed design suits a few writers
with separate working directories. A workload dominated by concurrent edits
to the same files needs a different form of coordination.

## 1. What works today

A writer here means one running StrataFS mount. Many programs can already
use the same mount. This assessment concerns separate mounts that open one
bucket and maintain separate caches and pending changes.

Format 3 supports one writer per bucket. A consistency point builds changed
trees and stores the required immutable blocks. The writer then replaces
`fsinfo` with `If-Match` on the ETag it read. That replacement publishes
the new filesystem root.

A failed request can have succeeded at the store. StrataFS reads back
`fsinfo` to determine the outcome. If it finds another writer's publication,
the writable mount diverges and stops publishing. A read-only mount can
refresh its view. The current code cannot move a dirty writable mount to
a different root this way.

| Implementation | What a prototype can use or must change |
| --- | --- |
| [Block layer](../internal/block/) and [file trees](../internal/tree/) | Reuse immutable blocks and skip equal subtrees by identity. |
| [Directory trees](../internal/dir/) | Reuse deterministic name lookup and local edits. |
| [Inode placement](../internal/inode/placer.go) | Replace independent choices of free numbers with coordinated allocation. |
| [Change sets](../internal/change/sets.go) | Keep the distinction between sealed and live changes. Add a way to rebase them safely. |
| [Point builder](../internal/point/build.go) and [publication order](../internal/point/run.go) | Use the changed inode records. Keep the rule that all blocks precede publication. |
| [Root swap](../internal/volume/swap.go) and [outcome classification](../internal/fsinfo/next.go) | Distinguish an unrelated commit from loss of ownership and an uncertain local commit. |
| [NFS backend](../internal/bucketfs/) | Check ownership on each mutation, including calls with only a file handle. |

## 2. Which workloads should this support?

A backup host owns `/backup`. A developer owns `/projects/alpha`. An editor
owns `/media/photos`. Each can change its files and directories independently.
Any mount with permission can read all three trees. A maintenance job can
request `/` after the others release their grants.

The proposed contract has four parts.

- A confirmed grant gives one mount exclusive mutation rights in its subtree.
  Ordinary user and directory permissions still apply.
- Successful durable publications form one ordered history. Each publication
  includes every earlier change that a later operation has not superseded.
- Readers see a committed view, possibly an older one. An owner also sees
  its own pending changes. A sequence of reads can span a refresh.
- A disconnected writer cannot promise global success for new mutations.
  Strong cross-host read coherence, offline writes and concurrent append to
  one file are outside the first design.

## 3. Alternatives

| Design | Where it works well | Main cost |
| --- | --- | --- |
| One writer with conflict detection, as today | One host modifies a bucket. | A competing publisher requires intervention. |
| A. Optimistic transactions | Several mounts rarely touch the same objects. | Validate and replay operations, including their effects on names, attributes and permissions. |
| B. Exclusive subtree ownership | Work divides naturally by directory. | Coordinate ownership, allocation and publication of shared metadata. |
| C. A metadata coordinator | Many clients often modify the same namespace. | Run a service, arrange failover and prevent a former leader from publishing. |
| D. A replicated metadata log with consensus | The service must stay available through individual coordinator failures. | Operate a quorum and define recovery between the log and object storage. |

### A. General optimistic transactions

Each point would carry a transaction ID, base root, read dependencies,
logical operations, allocations and references to its new blocks. After a
competing commit, check those dependencies against the latest root. Replay
compatible operations and reject or serialize incompatible ones.

| Concurrent changes | Required reasoning |
| --- | --- |
| Create two different names in one directory | Check each name, permissions and allocation. Both changes may fit. |
| Exclusively create the same name | Only one caller can succeed. |
| Write separate chunks of one file | Check file identity, size, truncation and metadata dependencies. |
| Write separate byte ranges in one chunk | Preserve the byte ranges and reconstruct the chunk from the winning version. |
| Append, truncate or overwrite overlapping ranges | Establish an order that respects earlier replies. A block comparison cannot decide intent. |
| Move `/A` below `/B` and `/B` below `/A` | Recheck ancestry. Both moves can pass separately and form a cycle together. |

Equal subtree identities make comparison cheap. Different identities do
not reveal which operations can coexist. A generic merge also cannot undo
a success already returned to a caller. Start with exclusive ownership to
avoid these conflicts between mounts. Keep optimistic retries for publishing
independent changes.

### C and D. When to add a service

A coordinator can order namespace calls, allocate inode numbers, batch
commits and notify clients of changes. Clients can still transfer immutable
blocks directly where access policy permits. A single shared NFS endpoint
is a simpler variant, but it changes the current trusted loopback deployment.

A replicated log can order operations across coordinator failures. Define
which state is authoritative, how a new leader fences its predecessor and
when the log can discard a checkpoint. Consider this option if the root
publication rate or strict coordination requirements justify a service.

## 4. How a mount requests ownership

The following interface is illustrative. These commands do not exist today.
They would address a specific running mount through a local control interface.

```text
strata lease acquire /projects
strata lease acquire /media/videos
strata lease list
strata lease release /projects
```

A lease-capable daemon initially refuses all mutations. Keep the kernel mount
write-capable so that it can forward requests after a grant. Preserve
`--read-only` as a permanent restriction that also refuses lease acquisition.
Require local authorization to operate the control interface.

Start with explicit requests. Return a busy result and the conflicting
directory when another owner holds the requested tree. A later policy could
wait or acquire a configured directory on first write. Such a policy needs
rules for queueing, fairness, idle release and buffered writes.

### Which grants overlap?

Resolve the requested directory in the latest committed namespace. Store
its inode number and generation. Use directory ancestry for comparison.
Paths are for users and can change. A string prefix cannot prove ownership.

With A holding `/projects`, another mount B gets these results.

| B requests | Decision | Reason |
| --- | --- | --- |
| `/projects` | Busy | Same directory |
| `/projects/alpha` | Busy | A owns an ancestor |
| `/` | Busy | A owns a descendant |
| `/projects-old` | Grant if otherwise free | Separate directory |
| `/media/photos` | Grant if otherwise free | Separate directory |

Keep the grant set free of overlaps even for one owner. A repeated request
can return the existing grant. An upgrade from children to a parent must
replace all affected grants atomically after checking for other owners.
Defer upgrades and partial releases until the basic handover works.

### Which operations need ownership?

A grant on `/projects` covers the directory inode and its descendants.
The name `projects` belongs to the parent directory `/`.

| Operation | Required authority |
| --- | --- |
| Read or list | Ordinary read and search permissions |
| Write, truncate or change attributes | Ownership of the target and ordinary permission checks |
| Create or remove a name | Ownership of the parent and any affected existing object |
| Rename within a grant | Ownership of both parents, the source and any replacement target |
| Rename or remove the grant root | Release the grant and acquire a covering ancestor first |
| Move between separate grants | Refuse initially. Later require one owner, one atomic point and all affected grants. |
| Follow a symbolic link | Check the actual target when it is accessed. A link conveys no ownership. |

Protect the ancestry of every active grant. A namespace operation cannot
move a grant boundary indirectly. For a cross-directory rename, recheck
ancestry, replacement rules, link counts and permissions at publication.

An NFS WRITE can arrive with a handle and no path. A handle identifies an inode. Membership needs a separate check. For a first prototype, construct a validated membership
index for the acquired tree. Include inode generations and the grant ID.
Update it with namespace changes. On a miss, establish membership from
authoritative metadata or refuse the mutation. Measure acquisition cost
on large trees. A persistent index may be necessary. Hard links across
ownership boundaries would need a separate policy.

## 5. One authority for ownership and publication

Use a store with atomic conditional replacement and strongly consistent
reads of the current object. Verify its behavior with competing writes,
late requests and lost replies. Refuse this mode with
`--allow-unconditional-root`. A process-local lock cannot coordinate hosts.

The design assumes cooperating mounts. A client with direct permission to
replace arbitrary bucket objects can bypass these checks. If writers need
isolation from each other, restrict publication to a trusted service.

```mermaid
flowchart TD
    A["Mount A owns /projects"] -->|Conditional update| F["fsinfo"]
    B["Mount B owns /backup"] -->|Conditional update| F
    F --> I["Active inode file"]
    F --> H["Retained data roots"]
    F --> C["Ownership and allocation"]
    F --> T["Commit evidence"]
    I --> D["Immutable data and metadata"]
    H --> D
```

The diagram shows logical references. A compact table can live in
`fsinfo`. A larger table can use immutable blocks with a root in `fsinfo`.
Keep the table and the filesystem root in the same conditional update.
Separate mutable lease objects would leave a gap between checking a grant
and publishing a root.

| Proposed state | Purpose |
| --- | --- |
| Writer ID | Identify one mount session. Give a restarted process a new identity. |
| Grant ID and fence | Identify one acquisition and order successive grants. Never reuse a fence. |
| Root inode and generation | Bind the grant to the directory that the path identified. |
| Allocation reservations | Record which unused inode numbers the writer can allocate. |
| Acquisition and renewal times | Support inspection and optional timed takeover. |
| Filesystem epoch | Advance when a new filesystem state becomes durable. |
| Coordination revision | Advance when ownership or allocation changes. |
| Publication ID | Distinguish each proposed update, including coordination-only updates. |

Ensure that each revision changes the conditional validator. Prevent reuse
of old authority after restore. A renewal alone must leave the filesystem
epoch and retained data roots unchanged. Otherwise an idle group of mounts
could consume all 16 history entries.

### Acquire

1. Read the current `fsinfo`, its ETag and the referenced ownership state.
2. Resolve the directory and validate the requester against that filesystem version.
3. Reject any conflicting ancestor, descendant or equal grant.
4. Prepare a fresh grant, fence and any required allocation reservation.
5. Store new immutable metadata before publishing its reference.
6. Replace `fsinfo` with `If-Match` on the observed ETag.
7. If the result is uncertain, resolve the attempt before accepting writes.
8. Check that the current grant and filesystem view match before enabling mutations.

If another update wins, read the new state and repeat the checks. If the
path now identifies a different directory, report the change to the caller.
Do not silently grant a replacement directory.

### Fence a former owner

A fence is a number that identifies the current generation of ownership.
The store checks the ETag. StrataFS checks the grant, fence and coverage
against the exact state that supplied that ETag.

```mermaid
sequenceDiagram
    participant A as Mount A
    participant S as Store
    participant B as Mount B
    A->>S: Read grant 41 and ETag X
    Note over A: A pauses with a prepared point
    B->>S: Authorized takeover with If-Match X
    S-->>B: Grant 42 and ETag Y
    A->>S: Publish old point with If-Match X
    S-->>A: Condition failed
    A->>S: Read latest grant
    S-->>A: B holds grant 42
    Note over A: Stop and isolate pending changes
```

If A wins the race, B must acquire against A's new state. If B wins, A's
old request cannot publish. A must never attach a new ETag to its old
proposal without checking its original grant. Even a later grant to A
cannot authorize work from grant 41.

### Release and handover

1. Quiesce applications and prevent new application writes.
2. Drain buffered client writes, then close admission and wait for accepted requests.
3. Resolve pending points and uncertain responses.
4. Publish the release with the final durable state, or after confirming that state.
5. Verify the release before reporting a clean handover.

A daemon flush alone cannot establish that the client has sent all dirty
pages. If the drain fails, suspend the handover and report the failure.

A forced takeover can abandon unpublished work. Report that risk explicitly.
Keep uncertain data isolated for recovery. Never silently replay it into a
new grant. If a local write cache has acknowledged durable changes, block
takeover until its recovery protocol settles them.

### Add expiration only after explicit transfer works

Start with durable grants, explicit release and administrative takeover.
An abandoned grant then needs intervention. A timed lease can later trade
that operational cost for more complex failure handling.

```mermaid
stateDiagram-v2
    [*] --> ReadOnly
    ReadOnly --> Acquiring: Request
    Acquiring --> Active: Grant confirmed
    Acquiring --> ReadOnly: Busy
    Active --> Draining: Release
    Draining --> ReadOnly: Release confirmed
    Active --> Suspended: Renewal deadline missed
    Draining --> Suspended: Outcome unknown
    Suspended --> Active: Same grant and work validated
    Suspended --> Lost: Another grant won
    Lost --> ReadOnly: Pending work isolated
```

A possible experiment uses a 120-second lease, renewal every 30 seconds
and local suspension 30 seconds before the deadline. These numbers have
no measured safety margin. Specify the time authority, clock error, process
pauses, suspend and resume, network delays and retry bounds first.

A deadline makes the grant eligible for takeover. The conditional ownership
transition fences the previous owner. The store does not check a lease
timestamp inside the object. A delayed request can still win before the
takeover. If strict revocation at a wall-clock instant is required, this
protocol alone cannot provide it.

## 6. Publish disjoint changes through one inode file

A owns `/projects` and changes inode 3100. B owns `/backup` and changes
inode 3101. Both records occupy inode block 12. Each block contains 256
records of 256 bytes. Even unrelated directories can share that block.

| Step | A | B |
| --- | --- | --- |
| 1 | Reads epoch 100 | Reads epoch 100 |
| 2 | Builds record 3100 and new file blocks | Builds record 3101 and new file blocks |
| 3 | Publishes epoch 101 | Loses the conditional update |
| 4 | Keeps its confirmed grant | Reads epoch 101 and checks its original grant |
| 5 | | Applies record 3101 to the latest block 12, preserving record 3100 |
| 6 | | Publishes epoch 102 with both changes |

Replacing block 12 with B's original version would lose A's change. Even
when the records occupy separate blocks, the inode-file root and totals
still need reconciliation.

### What a consistency point must retain

- The base root, transaction ID, writer session and each required grant.
- Changed inode records, their original identities and expected versions.
- Name, ancestry, permission and size dependencies that can affect the result.
- Allocations, frees, changes to totals and references to newly built blocks.
- The relationship between the sealed set and later live changes.

Use record identity and reliable versions or exact expected record content.
Wall-clock timestamps and independent mount-local counters cannot establish
a global order. Define how change counters advance during publication.

### Retry a point

1. Resolve the previous publication outcome before replaying any operation.
2. Read the latest state and verify every original grant and reservation.
3. Recheck all dependencies that affect permissions, identity and namespace consistency.
4. If only coordination changed, reuse the prepared data root when its base still matches.
5. Otherwise apply the changed records to the latest inode file and recompute totals.
6. Preserve unrelated grants, allocations, commit evidence and the latest retained history.
7. Validate the rebuilt trees and store all required blocks.
8. Publish against the ETag from step 2.
9. Confirm the outcome before completing durable requests.

When an expected owned record differs, stop and investigate. The ownership
model should have excluded that change. Treat a lost grant, an incompatible
format and a missing root separately from ordinary contention.

For the first prototype, pause new mutations while rebasing. Later, allow
live changes during upload only after proving how their base, held blocks,
allocator state and read views advance together. Bound retries and add
random backoff. Report persistent contention to the operator.

### Allocate inode numbers before exposing handles

Independent placers can select the same free record. Random generations
distinguish stale handles but cannot fit two live objects into one record.
Renumbering after a client receives a handle breaks identity.

Reserve disjoint batches through the same conditional authority. A trial
batch of 16 aligned inode blocks gives 4,096 numbers. Prefer local placement
within a reservation. Extend the range before exhaustion. Measure unused
space and locality under small, short-lived grants.

Ownership of a directory and permission to allocate new numbers are separate.
Existing objects keep their numbers when the owner changes. Reclaim unused
ranges only after fencing the old grant and resolving its pending points.
Check each candidate record before reuse and assign a fresh generation.
A sparse inode file reduces the cost of gaps. It does not eliminate
fragmentation in partially occupied blocks.

Other options include allocation at publication, static writer partitions,
a central allocator and globally unique object IDs. Allocation at publication
can delay handle creation. Static partitions waste space. Global IDs would
require substantial changes to lookup and the persistent format.

## 7. Recover an uncertain commit

Consider a successful write whose reply never arrives.

1. A publishes transaction T at epoch 101 and loses the reply.
2. B reads epoch 101 and publishes epoch 102.
3. A reads epoch 102 and sees B as the last writer.

The last writer ID cannot tell A whether T took effect. The retained root
records do not carry the full transaction identity. A retry of a successful
rename could produce a different result.

Give each logical transaction a stable ID and each publication attempt a
separate ID. One option is an immutable commit record with the transaction
ID, attempt ID, writer session, grant fences, resulting root, epoch and
previous commit reference. Anchor the record in the same `fsinfo` replacement.
Use equivalent evidence for coordination requests when their outcome matters.

Only records reachable from the authoritative history prove publication.
An uploaded candidate alone proves nothing. An alternative is a durable
per-session sequence and result table with ordered requests and explicit
acknowledgements. Compare lookup cost, storage bounds and recovery after
session loss before choosing.

| Evidence | Action |
| --- | --- |
| The transaction committed | Return its recorded result once. Check current ownership separately. |
| A later conditional update excludes the old attempt and complete history shows no commit | Revalidate before retrying under the original grant. |
| The old request could still land | Keep the outcome open. An unchanged read alone cannot rule out a delayed write. |
| History is incomplete or ownership is uncertain | Suspend and reconcile. Never guess from the newest epoch. |

Retain evidence until the recovery protocol permits its removal. A fixed
history of 16 roots cannot guarantee this. Model timeouts during acquisition,
renewal, release and takeover as well as data publication.

## 8. NFS and cache behavior

Immutable cached blocks remain valid by identity. The mapping from a name
or handle to current bytes can become stale. Refresh remote changes in the
daemon and account for kernel attribute, name and page caches separately.

| Policy | Consequence |
| --- | --- |
| Poll the current epoch | Simple eventual visibility. A partition can make the delay unbounded. |
| Revalidate at access boundaries | More store reads. NFSv3 does not send every application open to the server. |
| Push invalidations | Faster notification with an additional service and a missed-event recovery path. |
| Coordinate every strongly consistent read | Higher latency and client cache restrictions. |

Start with eventual visibility outside owned trees. Acquire against a fresh
root before enabling mutations. Define how a reader can request a particular
committed epoch. Never promise that a daemon refresh invalidates every client
cache.

For the first experiment, keep namespace calls synchronous. Disable
`--async-namespace` and return stable WRITE success only after durable
publication. A server can complete an UNSTABLE request at stronger stability
and report that result. This simplifies ownership transfer. If buffering is
later enabled, specify COMMIT, verifier changes, restart and lost-grant
behavior under [NFSv3](https://www.rfc-editor.org/rfc/rfc1813).

A fence protects a prepared point. It cannot identify an old kernel write
that first reaches the daemon after the same mount reacquires a subtree.
The ordinary NFS handle carries no grant ID. Test pending pages, retransmits,
open descriptors and cached permissions across release and reacquisition.
Require a clean client drain or a fresh, isolated mount session that rejects
old requests until a safe transition is proven. This is a gate for transparent
handover on an existing mount.

## 9. Format, recovery and reclamation

Use the filesystem level mechanism in [ADR 0067](adr/0067-a-filesystem-has-a-level-that-only-rises-and-strata-create-writes-fsinfo-last.md).
A writer that cannot preserve grants, reservations and commit evidence must
refuse to write. Test upgrades with a running older mount. Include a rule
for older readers that cannot interpret the new state. Do not silently
enable multi-writer operation on an existing bucket.

Keep the whole-filesystem write-cache reservation in [ADR 0074](adr/0074-a-write-cache-on-a-local-disk-is-reserved-in-fsinfo-and-only-its-holder-writes.md)
exclusive until recovery can account for locally durable data. Reject
incompatible combinations. A time limit cannot discharge a durability promise.

Restoring an old `fsinfo` could revive old grants or validators. Quiesce
writers, exclude outstanding requests and establish a fresh authority
generation before reopening. Restore data into a new publication. Do not
restore historical ownership as live authority. Define how administrators
exclude still-running mounts before supporting recovery with concurrent writers.

Future garbage collection must cover active and retained roots, snapshots,
protected reader views, pending publications, grants and required history.
An upload that a writer skips because a block exists can race with deletion.
A mark of only the latest data root cannot protect such work. Define a
protection mechanism for in-flight points and let it survive retries. See
[reader protection](https://github.com/einot/StrataFS/issues/382),
[deduplication during collection](https://github.com/einot/StrataFS/issues/111)
and [reclamation](https://github.com/einot/StrataFS/issues/9).

## 10. Performance and an alternative layout

One global root gives one publication order. File construction, hashing and
uploads can run in parallel. Each successful replacement still depends on
the validator of its predecessor.

If a complete dependent publication takes 10 ms, a serial sequence can
complete about 100 points per second. At 50 ms it can complete about 20.
These figures illustrate the latency limit. A point can contain many calls.
Ten synchronized contenders can require 55 attempts for ten successes if
every remaining writer retries in every round.

Ten idle owners renewing every 30 seconds issue 28,800 renewals per day
before retries. Combine renewals with data points when possible. Measure
whether separate coordination changes cause significant retries.

### When to split the inode file

If independent writers spend most of their time waiting for the global
root, evaluate explicitly configured subvolumes.

```mermaid
flowchart TD
    C["Filesystem catalog"] --> P["Projects authority"]
    C --> B["Backup authority"]
    P --> I["Projects inode file"]
    B --> J["Backup inode file"]
    I --> S["Shared immutable blocks"]
    J --> S
```

Each subvolume could have its own publication ETag, fence, allocation state,
history and consistency points. Keep the grant and enforcing publication
condition together in each authority. A catalog update alone cannot fence
an outstanding write to a separate subvolume pointer.

This layout reduces contention but complicates arbitrary path grants,
stable handles, ownership transfer, atomic cross-volume rename, global
snapshots and garbage collection. Prefer fixed boundaries for an experiment.
Keep the single-root layout until benchmarks establish the need to split.

### Measurements that should drive the decision

- Compare one writer with two, four and ten writers on independent trees.
  Test disjoint records in the same inode block and records in separate blocks.
- Measure committed operations and points per second, conditional failures,
  repeated uploads, metadata bytes, acquisition cost and latency percentiles.
- Report the slowest writer, starvation, renewal traffic and time to recover
  after a partition. Compare with one coordinator batching the same workload.
- Run against a controlled store and real S3 endpoints. Check the provider's
  [conditional write semantics](https://docs.aws.amazon.com/AmazonS3/latest/userguide/conditional-writes.html)
  before treating results as evidence.

## 11. Verification and rollout

Extend the [TLA+ models](tla/README.md) before enabling a second writer.
Model two mounts, a root with sibling and nested directories, a shared inode
block, delayed requests, lost replies and a restart. Add an independent
collector and a paused client before testing timed takeover.

| Property | Counterexample to exclude |
| --- | --- |
| Exclusive ownership | One writer holds a directory while another holds its ancestor. |
| Fencing | A delayed point commits after the grant changed. |
| Complete coverage | A rename or handle-only operation changes an unowned object. |
| Ordered publication | A retry loses another writer's record or links to a missing block. |
| Stable identity | Two creations allocate the same record or an old handle names a new object. |
| Durable replies | A successful stable operation disappears or an uncertain transaction executes twice. |
| Namespace integrity | A move creates a cycle or changes a protected ancestor. |
| Safe collection | A protected reader, pending point or recovery record loses a required block. |

Check progress separately. Under eventual communication and fair scheduling,
an uncontested request should finish. A crashed owner should permit safe
administrative recovery. Conditional replacement alone gives no fairness
guarantee under sustained contention.

| Stage | Scope | Evidence required to proceed |
| --- | --- | --- |
| 0 | Review format extensibility and define the consistency contract. | Older writers fail closed. Model the authority and uncertain outcomes. |
| 1 | Grant only `/`. Support explicit release and administrative takeover. | Race two acquisitions. Delay the former owner's publication across transfer. |
| 2 | Grant disjoint directories for existing files. Rebase through one inode file. | Preserve both edits in the shared-block example. Resolve a lost reply after a later commit. |
| 3 | Reserve inode ranges and add creation, removal and rename within one grant. | Test exhaustion, restart, stale handles, ancestry and exclusive creation. |
| 4 | Exercise live transitions through Linux and macOS NFS clients. | Demonstrate a safe drain or require session replacement. Verify cache behavior. |
| 5 | Evaluate renewal, timed takeover and multi-grant operations separately. | Test process pauses, clock changes, partitions, release races and recovery. |
| 6 | Compare the global root with subvolumes or a coordinator. | Choose from measured contention and required semantics. |

Keep single-writer mode available throughout. The format review can happen
before a release without making the concurrent protocol a release condition.

## Summary

Start with one explicit grant on `/`. It lets a second mount discover
contention before it accepts changes. Then allow disjoint grants while
keeping one root and one inode file. This gives parallel data preparation
and a single place to decide ownership and order commits.

The first useful demonstration is two owners changing different records in
the same inode block, surviving a lost reply and handing ownership back.
Require evidence that an earlier owner cannot publish or introduce delayed
client writes after transfer. If the workload needs frequent shared-file
writes or stronger cross-host visibility, evaluate a metadata coordinator.
