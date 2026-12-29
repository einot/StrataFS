package inspect_test

import (
	"fmt"
	"testing"

	"strata/internal/inspect"
	"strata/internal/tree"
)

// TestProgress is test 16 of ADR 0070 §11. run judges, for every check of this package, that each pass begins with Done 0
// and that Pass counts from 1.
func TestProgress(t *testing.T) {
	t.Parallel()
	const chunks = 1700
	b := plainBucket(t, func(s *stock) {
		s.putFile(2, s.tree(content(1, chunks*chunkSize)), 1)
		s.root(file("long", 2))
	})
	// The bytes of the record of the inode file: those of the directory count too.
	total := b.volume().Info().Active.Bytes
	nodes, places := b.view().file(2)
	if chunks <= tree.LeafEntries || len(nodes) < 3 || len(places) != chunks {
		t.Fatalf("the file has %d nodes and %d chunks, and the test needs two nodes that name chunks", len(nodes), len(places))
	}

	for _, o := range []inspect.CheckOptions{{}, {Contents: true}, {MaxNames: 500, MaxLists: 100}} {
		what := fmt.Sprintf("Contents %v, MaxNames %d", o.Contents, o.MaxNames)
		out := b.check(o)
		out.wantErr(t, what, nil)
		out.wantFindings(t, what)

		var values []uint64
		for _, p := range out.progress {
			if p.Step == inspect.StepFiles {
				values = append(values, p.Done)
				if p.Total != total {
					t.Errorf("%s: the total of %q is %d, want %d, as in the record of the inode file (ADR 0070 §3)", what, p.Step, p.Total, total)
				}
			}
		}
		if len(values) == 0 {
			t.Fatalf("%s: there is no progress of %q (ADR 0070 §3)", what, inspect.StepFiles)
		}
		last := values[len(values)-1]
		between := 0
		for _, done := range values {
			if done > 0 && done < last {
				between++
			}
		}
		if last != total || between == 0 {
			t.Errorf("%s: Done goes to %d with %d values between, want %d and at least one (ADR 0070 §3)", what, last, between, total)
		}
		for step, isWanted := range map[inspect.Step]bool{inspect.StepRecords: true, inspect.StepNames: true, inspect.StepFiles: true,
			inspect.StepList: !o.Contents, inspect.StepLook: false, inspect.StepPaths: false} {
			if hasRun := out.ran(step) > 0; hasRun != isWanted {
				t.Errorf("%s: the step %q ran: %v, want %v (ADR 0070 §5)", what, step, hasRun, isWanted)
			}
		}
		if o.MaxNames > 0 && out.ran(inspect.StepList) < 2 {
			t.Errorf("%s: %d passes of %q, want more than one (ADR 0070 §5)", what, out.ran(inspect.StepList), inspect.StepList)
		}
	}
}
