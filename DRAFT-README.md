# Unmerged draft: block naming, reclaim and commit timing for the redesign

This branch preserves an architect draft written on 2026-11-05/06 and never
merged. **Do not merge this branch.** It is based on `897c1c5` (main of
2026-11-01).

- `docs/adr/0025-keep-content-hash-names-…md` is the draft ADR. Its number is
  taken on main since (ADR 0025 is the owner-override rule); renumber it when
  it is revived.
- The edits to `docs/DESIGN.md`, `docs/adr/README.md` and ADRs 0001, 0012,
  0013 and 0019 are its cross-references.
- `DRAFT-REVIEW.md` is the orchestrating session's account of where review
  stopped: `reviewer` found 2 high, 6 medium and 8 low findings (#111 not
  closed: unstated orderings, and a DELETE whose outcome is in doubt landing
  after a new PUT; listing and delete phase unsized for ECS). Two questions to
  the owner were left unanswered: send it back for a third round, and accept
  the 24-hour window as a delay before deletes.

It records the owner's decisions of 2026-11-05 (keep content-hash names,
10^8 files / 1 PiB, weekly reclaim under retained roots and a window, answer
a synchronous procedure after its consistency point, manifests deferred to
#153, group commit with opt-out). Revive it when the redesign (#15) starts.
