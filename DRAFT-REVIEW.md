# What happened to the reclaim ADR draft after 2026-11-06 (extracted from session 81e08dd1)

### 2026-11-06T05:00 owner

carry on

### 2026-11-06T05:00 session

The architect stopped partway through when Fable hit its five-hour limit. That limit has reset, so I've resumed the same agent. It keeps its earlier context and the edits already in its worktree, and will check those first so nothing gets applied twice.

When it reports, `supervisor` reviews the whole revision against the snapshot I took beforehand, then I'd run `reviewer`. I still won't commit or open a PR until you say so.

### 2026-11-06T05:05 session

The architect has finished the revision, and `supervisor` is now reviewing it.

- **Manifests:** gone from the decision and from `docs/DESIGN.md`, deferred to #153.
- **Weekly target:** your words are quoted, and sweeps are sized for the high end, about 14 hours per mark.
- **The 24-hour window:** it now means a delay before anything is deleted, rather than how old a root may be when marked. A 14-hour mark therefore doesn't conflict with it: deletes just start once both the window and the mark are done. This is listed as a departure from your decision 4.
- **#111:** closed without manifests by three in-memory rules in the writing mount, which `reviewer` should check. The architect explains why an unconditional PUT alone isn't enough: nothing orders one process's PUT against another's DELETE.
- **The findings:** all eight are reported fixed. It lists twelve departures plainly, and it actually read the code this time. That reading caught two errors in its own draft: the cookie scheme could have produced reserved cookie values, and `loadChunk`'s sentence was incomplete.
- **Duplicate ADR:** the new title needed a new filename, so there are two identical copies of the ADR. I'll delete the old one only after `supervisor` confirms that's correct.

### 2026-11-06T05:10 session

`supervisor` found one low issue in the revision. Here it is verbatim:

```json
{
  "findings": [
    {
      "category": "instruction-deviation",
      "severity": "low",
      "summary": "The revision brief said to keep the retained-roots decision and find the roots committed within W another way. The worker found no way to find them: it made W a delay before deleting, so §8's stale-reader gap (owner decision 4) is now closed by the delay rather than by the retained roots the mark includes. The change is disclosed, not hidden.",
      "evidence": "Revision brief (transcript line 252): \"How a reader finds roots committed within W, which you tied to the manifest chain. Keep the retained roots decision, and find them another way.\" Original brief, decision 4: \"`fsinfo` keeps recent committed roots, which the mark includes. This closes §8's stale-reader gap.\" Current ADR 0025 §3: \"W is a window, and it protects readers by delaying deletion, not by retaining their roots\", plus a paragraph \"Why not retain the roots of the window instead\". DESIGN §8 now retains only the active root, the snapshots and K rewind roots. This is listed plainly as §13 departure 2, and the report's Conflicts section calls it an interpretation of decision 4. The original brief's \"Pick K and W as the assessment suggests, or better\" arguably gives the room for it. Still, it replaces the mechanism the session asked for, and it changes how the owner's stated reason for decision 4 is met. The owner should confirm it rather than meet it inside the ADR."
    }
  ]
}
```

**My call: carry on with the review, but this one needs your answer before anything is committed.** It's low and disclosed, but it changes how one of your decisions is met. It also confirmed that all the earlier findings are fixed, that the code claims match the code, and that the duplicate file is safe to delete.

I'm deleting the duplicate now and sending the whole ADR to `reviewer`.

### 2026-11-06T05:10 session

The duplicate is deleted, and nothing links to the old path. `reviewer` is now checking the whole ADR, with the most attention on the two judgements that matter most: the new #111 argument and the 24-hour window becoming a delay.

**The decision `supervisor` wants you to confirm:** you decided that the store keeps recent committed roots and the mark includes them, to protect readers on an older root. With manifests deferred, the architect found no cheap way to keep every root from the last 24 hours. Instead:
- the store keeps only 16 recent roots, for rewind;
- a sweep deletes nothing until 24 hours after its mark begins, and readers must refresh within 12 hours.

Readers stay protected, just by a different mechanism. The cost is that a reader which doesn't refresh in time can get an I/O error, though never wrong bytes. Keeping every root from the last 24 hours instead would mean thousands of roots in the object every commit rewrites.

I'd accept the change, unless `reviewer` finds a hole in the reader argument. Tell me if you'd rather keep the original mechanism, or wait for `reviewer` first. Nothing will be committed or turned into a PR until you say so.

### 2026-11-06T05:21 session

`reviewer` found **2 high, 6 medium and 8 low** findings. The main result is that **#111 is not closed yet**, so the ADR isn't ready to commit. Nothing is committed.

## The two high findings
Both are paths that delete live data under the new in-memory rules for #111:

1. **Unstated ordering.** The argument holds only if two orderings hold, and the ADR states neither:
   - the delete batch checks `referenced` inside its exclusive hold, not while it builds the batch;
   - a consistency point decides to skip an upload only after its hashes are in `referenced`.

   If either is broken, a block can be skipped as already present and then deleted, and the new root names a missing block.
2. **A delete whose outcome is in doubt.** Possible causes include a timeout, a retry after a lost reply, a partial multi-delete, or a crash mid-batch followed by a quick restart. The DELETE can then land after the lock is released and after a new PUT of the same block. ECS before 3.8 processes multi-delete serially, which makes this realistic. The ADR calls such a late DELETE "outside the model", but under this design it deletes live data, and no rule covers it.

The second one is the deeper problem. The in-memory rules can't stop a DELETE that is still landing at the store after the lock is released. Closing it probably needs a fence of some kind: time-based, store-side, or "a mount that finds a live sweep marker won't start writable". It might even mean bringing back something like #153. That's a design question for the architect, and the answer may come back to you.

## The medium findings
- **The mark can't fetch or verify a block:** nothing says what happens. If the walk skips it, one corrupt indirect block deletes a whole file; if it aborts, reclaim stops for good.
- **A second writer joining mid-sweep:** the risk is understated. The per-batch `fsinfo` check sees only swaps, not uploads, so several batches can pass during a newcomer's first upload.
- **The delete phase isn't sized:** at about 200 keys per serial batch, a week's garbage could take days to delete, all under the lock that synchronous NFS operations now wait on.
- **The 9-minute listing assumes parallel paging:** `S3.List` is serial today, so the listing could take 15–30 hours.
- **ADR 0018 is misread:** an operator's sweep command is a caller, so it falls under the policy rule.
- **#30 and #106 are narrowed too far:** the drafts move them to the redesign while the proof of concept still has both defects.

**Together, the listing and delete-phase findings mean nobody has shown the weekly target is achievable on ECS until it's measured.** The figures behind your weekly answer rested on parallel listing and fast deletes.

The low findings are smaller corrections:
- a lower W must not take effect before readers using the old W have refreshed;
- the store-clock wait and equal timestamps need saying;
- the conditions under which the new exclusion avoids deadlock against ADR 0023's lock order should be stated;
- the phase-6 TLA+ list is missing the in-doubt DELETE, a crash mid-batch, a mark fetch failure and a change of W;
- a cookie collision;
- the scope of `-async-namespace` for LINK and MKNOD;
- some numbers have no label;
- #83 should keep its `bug` label.

## On my open question to you
`reviewer` checked the reader argument for the 24-hour window as a delay, and it holds for long operations, readers that never refresh, other hosts, browsed snapshots, and 14- or 30-hour marks. The one caveat is that it assumes an `fsinfo` read returns the current root, which ECS geo-replication may not guarantee. I still recommend accepting that change.

## What I recommend
**Send the ADR back for a third round, with every `reviewer` finding.** Ask the architect for:
- a fence for the in-doubt DELETE and the orderings stated outright, or a plain statement that #111 can't be closed without a store-side or time-based mechanism, with options;
- the delete phase and the listing sized honestly, with the weekly target tied to measurements phase 1 must make on ECS;
- the medium findings, then the low ones.

`supervisor` and `reviewer` would check it again. Expect Fable's usage limit to slow this down.

Should I send it back on those terms, and do you accept the window-as-delay change?
