package inspect_test

import (
	"fmt"
	"slices"
	"testing"

	"strata/internal/inode"
	"strata/internal/inspect"
	"strata/internal/seal"
)

// mustRead says that the block is read in this step or in a later one, by ADR 0070 §5: StepFiles is the last step that must
// walk the inode file. The ADR does not say of StepLook and StepPaths which metadata they read, so a line is wanted there
// only if the block was fetched.
func (m metadata) mustRead(step inspect.Step) bool {
	last := m.step
	if last == inspect.StepRecords {
		last = inspect.StepFiles
	}
	return slices.Index(allSteps, step) <= slices.Index(allSteps, last)
}

// TestCompleteOnlyIfAllWasSeen is test 14 of ADR 0070 §11: a run is complete only if all metadata was seen. A block is
// missing or damaged from the begin of each step on, StepRecords included, which is from the start.
func TestCompleteOnlyIfAllWasSeen(t *testing.T) {
	t.Parallel()
	for _, m := range kindsOfMetadata {
		for _, kind := range []inspect.Kind{inspect.KindMissing, inspect.KindDamaged} {
			for _, hasOther := range []bool{false, true} {
				for _, step := range allSteps {
					if !hasOther && (step == inspect.StepLook || step == inspect.StepPaths) {
						// These steps run only if there is other damage.
						continue
					}
					name := fmt.Sprintf("%s, %s from %q on, beside other damage %v", m.name, kind, step, hasOther)
					parallel(t, name, func(t *testing.T) { testComplete(t, m, kind, step, hasOther) })
				}
			}
		}
	}
}

func testComplete(t *testing.T, m metadata, kind inspect.Kind, step inspect.Step, hasOther bool) {
	b := plainBucket(t, m.build)
	epoch, v := b.epoch(), b.view()
	p, other := m.place(v), v.chunk(richTarget, 0)
	var want []inspect.Finding
	if hasOther {
		b.lose(other.key())
		want = append(want, other.finding(inspect.KindMissing, epoch, nil))
	}
	f := b.open()
	hasBegun := false
	out := run(t, t.Context(), f, inspect.CheckOptions{Progress: atBegin(step, func() {
		hasBegun = true
		b.seen()
		if kind == inspect.KindMissing {
			b.lose(p.key())
		} else {
			b.change(p.key(), damaged)
		}
	})}, nil)
	if !hasBegun {
		t.Fatalf("the step %q did not run, and the test needs it", step)
	}

	isFetched := gets(b.seen(), p.key()) > 0
	if !isFetched {
		if m.mustRead(step) {
			t.Errorf("the block %s was not fetched from %q on, want it read (ADR 0070 §5)", p.key(), step)
		}
		// The run has seen the block before the fault, and does not need it any more.
		out.wantErr(t, "a block that is not read again", nil)
		out.lines().wantFindings(t, "a block that is not read again", want...)
		return
	}
	// Whatever step met the fault, the run is not complete, and the line is there.
	out.wantErr(t, "a block at fault", inspect.ErrIncomplete)
	out.lines().wantFindings(t, "a block at fault", append(want, p.finding(kind, epoch, nil))...)
	out.wantDamaged(t, "a block at fault", true)
	if step == inspect.StepRecords {
		out.wantCounted(t, "a block at fault", m.isCounted)
	}
}

// TestMalformedIsIncomplete is the part of test 14 of ADR 0070 §11 for malformed blocks. Such a block has the bytes of its
// name, so it is malformed from the start.
func TestMalformedIsIncomplete(t *testing.T) {
	t.Parallel()
	const extra inode.Number = 40
	for _, m := range malformedMetadata {
		parallel(t, m.name, func(t *testing.T) {
			b := newBucket(t, nil, seal.CompressionNone)
			b.edit(func(s *stock) {
				m.build(s)
				// An object without a name, with a chunk that is gone, is damage before.
				s.putFile(extra, s.tree(content(40, 300)), 1)
			})
			epoch, v := b.epoch(), b.view()
			p, other := m.place(v), v.chunk(extra, 0)
			line := p.finding(inspect.KindMalformed, epoch, m.err)
			for _, contents := range []bool{false, true} {
				what := fmt.Sprintf("Contents %v", contents)
				out := b.check(inspect.CheckOptions{Contents: contents})
				out.wantErr(t, what, inspect.ErrIncomplete)
				out.lines().wantFindings(t, what, line)
			}
			b.lose(other.key())
			for _, contents := range []bool{false, true} {
				what := fmt.Sprintf("beside a missing chunk, Contents %v", contents)
				out := b.check(inspect.CheckOptions{Contents: contents})
				out.wantErr(t, what, inspect.ErrIncomplete)
				out.lines().wantFindings(t, what, line, other.finding(inspect.KindMissing, epoch, nil))
			}
		})
	}
}

// TestMissingChunkIsComplete is the last sentence of test 14 of ADR 0070 §11: a missing chunk was looked at.
func TestMissingChunkIsComplete(t *testing.T) {
	t.Parallel()
	b := plainBucket(t, buildRich)
	gone := b.view().chunk(richChunks, 0)
	b.lose(gone.key())
	for _, contents := range []bool{false, true} {
		out := b.check(inspect.CheckOptions{Contents: contents})
		out.wantErr(t, "a missing chunk", nil)
		out.wantDamaged(t, "a missing chunk", true)
		if !slices.ContainsFunc(out.findings, func(f inspect.Finding) bool { return f.Ref == gone.ref }) {
			t.Errorf("Contents %v: there is no line of the chunk among %+v", contents, out.findings)
		}
	}
}
