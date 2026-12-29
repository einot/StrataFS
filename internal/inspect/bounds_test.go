package inspect_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"strata/internal/inode"
	"strata/internal/inspect"
	"strata/internal/tree"
)

// TestMaxNames is the part of test 11 of ADR 0070 §11 for MaxNames: a small bound gives the findings of a large one. run
// ends a check that does not end by itself.
func TestMaxNames(t *testing.T) {
	t.Parallel()
	const equal inode.Number = 20
	// The places that name a chunk are those of buildRich and 40 of the file with equal chunks.
	const lists = richPlaces + 40 + 10
	b := plainBucket(t, func(s *stock) {
		buildRich(s)
		s.putFile(equal, s.tree(bytes.Repeat(content(1, chunkSize), 40)), 1)
		s.directory(equal+1, inode.Root, file("equal", equal))
		s.root(append(richEntries(), folder("more", equal+1))...)
	})
	epoch, v := b.epoch(), b.view()

	for _, isSound := range []bool{true, false} {
		var want []inspect.Finding
		if !isSound {
			_, repeated := v.file(equal)
			b.lose(repeated[0].key())
			for _, p := range repeated {
				want = append(want, p.finding(inspect.KindMissing, epoch, nil))
			}
			gone := v.chunk(richChunks, 2)
			b.lose(gone.key())
			want = append(want, gone.finding(inspect.KindMissing, epoch, nil), pathOf(richChunks, "/chunks"),
				pathOf(equal, "/more/equal"))
		}
		for _, names := range []int{0, 1, 2, 7} {
			what := fmt.Sprintf("sound %v, MaxNames %d", isSound, names)
			out := b.check(inspect.CheckOptions{MaxNames: names, MaxLists: lists})
			out.wantErr(t, what, nil)
			out.wantFindings(t, what, want...)
			if out.result.Chunks != richPlaces+40 {
				t.Errorf("%s: Chunks = %d, want %d (ADR 0070 §3)", what, out.result.Chunks, richPlaces+40)
			}
		}
	}
}

// TestMaxLists is the part of test 11 of ADR 0070 §11 for MaxLists: one line, and the walk goes on for the metadata.
func TestMaxLists(t *testing.T) {
	t.Parallel()
	b := plainBucket(t, buildRich)
	o := inspect.CheckOptions{MaxNames: 1, MaxLists: 2}
	out := b.check(o)
	out.wantErr(t, "two lists", inspect.ErrIncomplete)
	out.wantFindings(t, "two lists", unchecked(listsText))
	out.wantDamaged(t, "two lists", false)
	passes := 0
	for _, p := range out.progress {
		if p.Step == inspect.StepList {
			passes = max(passes, p.Pass)
		}
	}
	if passes != 2 {
		t.Errorf("there were %d passes of the listing, want 2 (ADR 0070 §5)", passes)
	}

	// The last file with a node.
	epoch, node := b.epoch(), b.view().node(richBelow)
	b.lose(node.key())
	out = b.check(o)
	out.wantErr(t, "two lists and a lost node", inspect.ErrIncomplete)
	out.lines().wantFindings(t, "two lists and a lost node", unchecked(listsText), node.finding(inspect.KindMissing, epoch, nil))
}

// TestMaxTable is the part of test 11 of ADR 0070 §11 for MaxTable: no entry is judged and nothing is counted, and the
// directories are still read.
func TestMaxTable(t *testing.T) {
	t.Parallel()
	b := plainBucket(t, func(s *stock) {
		buildRich(s)
		// A wrong count, which must not be judged.
		s.putFile(richEmpty, tree.Root{}, 5)
	})
	o := inspect.CheckOptions{MaxTable: 1}
	out := b.check(o)
	out.wantErr(t, "no table", inspect.ErrIncomplete)
	out.wantFindings(t, "no table", unchecked(tableText))
	out.wantCounted(t, "no table", false)
	out.wantDamaged(t, "no table", false)

	epoch, leaf := b.epoch(), b.view().leaf(richSub, 0)
	b.lose(leaf.key())
	out = b.check(o)
	out.wantErr(t, "no table and a lost leaf", inspect.ErrIncomplete)
	out.wantFindings(t, "no table and a lost leaf", unchecked(tableText), leaf.finding(inspect.KindMissing, epoch, nil))
	// In StepPaths there are no paths.
	out.wantAllPaths(t, "no table and a lost leaf", false)
}

// TestErrMemory is the part of test 11 of ADR 0070 §11 for the bounds of the bounds.
func TestErrMemory(t *testing.T) {
	t.Parallel()
	b := plainBucket(t, buildRich)
	f := b.open()
	for name, o := range map[string]inspect.CheckOptions{
		"Memory too small":   {Memory: 1<<29 - 1},
		"Memory too large":   {Memory: 1<<36 + 1},
		"MaxNames too large": {MaxNames: 1<<26 + 1},
		"MaxTable too large": {MaxTable: 1<<29 + 1},
	} {
		out := run(t, context.Background(), f, o, nil)
		if !errors.Is(out.err, inspect.ErrMemory) {
			t.Errorf("%s: Check = %v, want ErrMemory (ADR 0070 §3)", name, out.err)
		}
		out.wantFindings(t, name)
		if made := b.seen(); len(made) != 0 {
			t.Errorf("%s: Check made the requests %v, want none (ADR 0070 §3)", name, made)
		}
	}
}

// TestManyMissingChunks has more places at fault than one batch settles, which is 1,024 (ADR 0070 §6).
func TestManyMissingChunks(t *testing.T) {
	t.Parallel()
	const chunks = 1100
	b := plainBucket(t, func(s *stock) {
		s.putFile(2, s.tree(content(1, chunks*chunkSize)), 1)
		s.root(file("long", 2))
	})
	epoch, v := b.epoch(), b.view()
	_, places := v.file(2)
	want := []inspect.Finding{pathOf(2, "/long")}
	for _, p := range places {
		want = append(want, p.finding(inspect.KindMissing, epoch, nil))
	}
	for key := range b.snapshot() {
		if strings.HasPrefix(key, "b/") {
			b.lose(key)
		}
	}
	for _, contents := range []bool{false, true} {
		out := b.check(inspect.CheckOptions{Contents: contents})
		out.wantErr(t, "many missing chunks", nil)
		if n := len(out.only(inspect.KindMissing)); n != chunks {
			t.Fatalf("Contents %v: %d chunks are missing, want %d (ADR 0070 §6)", contents, n, chunks)
		}
		out.wantFindings(t, "many missing chunks", want...)
	}
}
