package inode_test

// Tests 27, 35 and 36 of ADR 0065 §15: how Edit reads the old blocks, and how it
// ends when some cannot be read (§12).

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"maps"
	"runtime"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"strata/internal/block"
	"strata/internal/inode"
	"strata/internal/seal"
	"strata/internal/tree"
)

// patience bounds each wait of a test. Only a failure waits so long.
const patience = 10 * time.Second

// wantBlocksError checks that err is a *BlocksError with exactly these blocks,
// and returns its Err.
func wantBlocksError(t *testing.T, what string, err error, blocks []uint64) error {
	t.Helper()
	var be *inode.BlocksError
	if !errors.As(err, &be) {
		t.Errorf("%s: Edit = %v, want a *BlocksError with the blocks %v (ADR 0065 §12)", what, err, blocks)
		return nil
	}
	if !slices.Equal(be.Blocks, blocks) {
		t.Errorf("%s: the *BlocksError has the blocks %v, want %v (ADR 0065 §12)", what, be.Blocks, blocks)
	}
	if be.Err == nil || be.Unwrap() != be.Err {
		t.Errorf("%s: Err of the *BlocksError is %v and Unwrap gives %v, want one error (ADR 0065 §12)", what, be.Err, be.Unwrap())
	}
	return be.Err
}

// twenty is a file with 20 blocks that change. Its leaves all differ. first is the
// index of the 1st block that changes. a and b are the nodes under the top, at
// depth 2.
type twenty struct {
	*inodeFile
	first   uint64
	leaves  []block.Ref
	changed []inode.Changed
	a, b    block.Ref
}

func newTwenty(f *inodeFile, first uint64) *twenty {
	w := &twenty{inodeFile: f, first: first}
	for i := range uint64(20) {
		w.leaves = append(w.leaves, leafRef(aBlock(first+i)))
		w.changed = append(w.changed, inode.Changed{Number: number(first+i, 10), Raw: fileRaw(5000+i, 7)})
	}
	return w
}

// depth1 has the changed blocks at 3 to 22 of 25, so no count is an index.
func depth1(t *testing.T) *twenty {
	t.Helper()
	var blocks []*inode.Block
	for i := range uint64(25) {
		blocks = append(blocks, aBlock(i))
	}
	w := newTwenty(makeFile(t, blocks...), 3)
	if w.at.Tree.Depth != 1 {
		t.Fatalf("a file of 25 blocks has depth %d, want 1 (ADR 0064 §2)", w.at.Tree.Depth)
	}
	return w
}

// depth2 has the changed blocks at 0 to 19: 12 under the node a, and 8 under b.
// The tree is sound, but Splice would have made one of depth 1, so the test makes
// the nodes itself.
func depth2(t *testing.T) *twenty {
	t.Helper()
	f := noFile(t)
	w := newTwenty(f, 0)
	encode := func(level int, entries []tree.Entry) block.Ref {
		p, err := tree.EncodeNode(level, entries)
		if err != nil {
			t.Fatalf("EncodeNode of level %d with %d entries = %v, want nil (ADR 0064 §10)", level, len(entries), err)
		}
		return f.fake.add(seal.KindIndirect, p)
	}
	var entries []tree.Entry
	for i := range uint64(20) {
		r := f.fake.add(seal.KindInodeFile, blockBytes(aBlock(i)))
		entries = append(entries, tree.Entry{Name: r.Name, Span: blockSize})
	}
	w.a, w.b = encode(0, entries[:12]), encode(0, entries[12:])
	top := encode(1, []tree.Entry{
		{Name: w.a.Name, Span: 12 * blockSize, Child: tree.Shape{Used: 12 * blockSize, Entries: 12}},
		{Name: w.b.Name, Span: 8 * blockSize, Child: tree.Shape{Used: 8 * blockSize, Entries: 8}},
	})
	f.at.Tree = tree.Root{Size: 20 * blockSize, Used: 20 * blockSize, Depth: 2, Name: top.Name}
	f.at.Inodes, f.at.Bytes = someInodes, someBytes
	return w
}

// faults has the error of each fetch of a Ref, always the same value.
type faults map[block.Ref]error

func (m faults) hook(_ context.Context, r block.Ref, _ int) error { return m[r] }

// fail gives each of the leaves an error of this kind. The 1st leaf is 1.
func (w *twenty) fail(kind func(block.Ref) error, leaves ...int) faults {
	m := make(faults)
	for _, i := range leaves {
		m[w.leaves[i-1]] = kind(w.leaves[i-1])
	}
	return m
}

// also joins two sets of faults.
func (m faults) also(more faults) faults {
	maps.Copy(m, more)
	return m
}

// upTo is the numbers from first to last.
func upTo(first, last int) []int {
	var s []int
	for i := first; i <= last; i++ {
		s = append(s, i)
	}
	return s
}

// indexes are those of the blocks that are counted from the 1st.
func (w *twenty) indexes(counted []int) []uint64 {
	var s []uint64
	for _, i := range counted {
		s = append(s, w.first+uint64(i-1))
	}
	return s
}

func (w *twenty) wantCount(t *testing.T, what, name string, r block.Ref, want int) {
	t.Helper()
	if got := w.fake.count(r); got != want {
		t.Errorf("%s: %s was fetched %d times, want %d (ADR 0065 §15, test 36)", what, name, got, want)
	}
}

// wantNoLeaf checks that no leaf was asked for.
func (w *twenty) wantNoLeaf(t *testing.T, what string) {
	t.Helper()
	if _, leaves := w.fake.fetched(); leaves != 0 {
		t.Errorf("%s: %d leaves were fetched, want none (ADR 0065 §15, test 36)", what, leaves)
	}
}

// TestEditWithBlocksThatCannotBeRead covers test 27 of ADR 0065 §15.
func TestEditWithBlocksThatCannotBeRead(t *testing.T) {
	next := fileRaw(9, 30)
	f := makeFile(t, aBlock(0), aBlock(1), aBlock(2), aBlock(3))
	bad := faults{}
	for _, i := range []uint64{1, 3} {
		r := leafRef(aBlock(i))
		bad[r] = damaged(r)
	}
	f.fake.begin(bad.hook)
	sound := []inode.Changed{{Number: number(2, 5), Raw: next}}
	all := []inode.Changed{{Number: number(1, 5), Raw: next}, sound[0], {Number: number(3, 5), Raw: next}}
	_, err := f.edit(t, context.Background(), "two bad blocks of three", all)
	first := wantBlocksError(t, "two bad blocks of three", err, []uint64{1, 3})
	if want := bad[leafRef(aBlock(1))]; first != want {
		t.Errorf("two bad blocks of three: Err is %v, want %v, the error of the first, unchanged (ADR 0065 §12)", first, want)
	}
	got := f.mustEdit(t, "without the bad blocks", sound)
	wantEdit(t, "without the bad blocks", got.e, 4, 4,
		map[uint64]*inode.Block{2: changedBlock(aBlock(2), map[int]inode.Raw{5: next})})
}

// TestEditFetchesInParallel covers test 35 of ADR 0065 §15. The leaves are held.
// If more than 8 workers could run, there would be more goroutines than leaves in
// flight, or a later leaf would arrive before one is let go.
func TestEditFetchesInParallel(t *testing.T) {
	for _, n := range []int{1, 7, 8, 20} {
		t.Run(fmt.Sprintf("%d blocks", n), func(t *testing.T) {
			// After the n blocks come a hole, which changes too, and a block that does not.
			var blocks []*inode.Block
			var changed []inode.Changed
			for i := range uint64(n) {
				blocks = append(blocks, aBlock(i))
				changed = append(changed, inode.Changed{Number: number(i, 10), Raw: fileRaw(9, 30)})
			}
			blocks = append(blocks, nil, aBlock(uint64(n)+1))
			changed = append(changed, inode.Changed{Number: number(uint64(n), 10), Raw: fileRaw(9, 30)})
			f := makeFile(t, blocks...)

			var inFlight, most atomic.Int64
			arrived := make(chan struct{}, 1000)
			release := make(chan struct{})
			f.fake.begin(func(_ context.Context, r block.Ref, _ int) error {
				if r.Kind != seal.KindInodeFile {
					return nil
				}
				now := inFlight.Add(1)
				for old := most.Load(); now > old && !most.CompareAndSwap(old, now); old = most.Load() {
				}
				arrived <- struct{}{}
				<-release
				inFlight.Add(-1)
				return nil
			})

			before := runtime.NumGoroutine()
			done := make(chan error, 1)
			go func() {
				_, _, _, err := f.file.Edit(context.Background(), f.at, changed)
				done <- err
			}()
			// Lets go of every leaf that is left, if the test ends early.
			defer close(release)

			await := func(count int) {
				t.Helper()
				for i := range count {
					select {
					case <-arrived:
					case <-time.After(patience):
						t.Fatalf("after %v, only %d of %d further leaves were asked for, with %d in flight (ADR 0065 §15)", patience, i, count,
							inFlight.Load())
					}
				}
			}
			want := min(n, 8)
			await(want)
			// The goroutine of Edit is one of the workers.
			for end := time.Now().Add(patience); runtime.NumGoroutine() > before+want; time.Sleep(time.Millisecond) {
				if time.Now().After(end) {
					t.Fatalf("with %d leaves in flight there are %d goroutines more than before, want %d (ADR 0064 §5)", want,
						runtime.NumGoroutine()-before, want)
				}
			}
			if len(arrived) != 0 {
				t.Errorf("%d leaves are in flight, want exactly %d (ADR 0065 §15)", want+len(arrived), want)
			}
			for gone := 1; gone <= n; gone++ {
				release <- struct{}{}
				if gone+want <= n {
					await(1)
				}
				if len(arrived) != 0 {
					t.Errorf("after %d leaves were let go, a leaf more than one for each of them was asked for (ADR 0065 §15)", gone)
				}
			}
			select {
			case err := <-done:
				if err != nil {
					t.Errorf("Edit = %v, want nil (ADR 0065 §12)", err)
				}
			case <-time.After(patience):
				t.Fatalf("Edit has not ended %v after the last leaf", patience)
			}
			if got := most.Load(); got != int64(want) {
				t.Errorf("at most %d leaves were in flight at once, want %d (ADR 0065 §15)", got, want)
			}
			f.fake.wantFetches(t, "all blocks", 1, n)
			for i := range n {
				if got := f.fake.count(leafRef(blocks[i])); got != 1 {
					t.Errorf("the leaf of block %d was fetched %d times, want once (ADR 0065 §15)", i, got)
				}
			}
		})
	}
}

// TestEditFetchesEachPlaceOnce covers the last sentence of test 35 of ADR 0065
// §15, at depth 2 and for leaves that are equal.
func TestEditFetchesEachPlaceOnce(t *testing.T) {
	w := depth2(t)
	w.mustEdit(t, "depth 2", w.changed)
	w.fake.wantFetches(t, "depth 2", 3, 20)
	for _, r := range append([]block.Ref{w.node(), w.a, w.b}, w.leaves...) {
		w.wantCount(t, "depth 2", fmt.Sprintf("the block %v", r), r, 1)
	}

	next := fileRaw(9, 30)
	same := aBlock(5)
	f := makeFile(t, aBlock(0), same, same, aBlock(3))
	got := f.mustEdit(t, "two equal leaves", []inode.Changed{{Number: number(1, 5), Raw: next}, {Number: number(2, 6), Raw: next}})
	wantEdit(t, "two equal leaves", got.e, 4, 4, map[uint64]*inode.Block{
		1: changedBlock(same, map[int]inode.Raw{5: next}),
		2: changedBlock(same, map[int]inode.Raw{6: next}),
	})
	f.fake.wantFetches(t, "two equal leaves", 1, 2)
	if n := f.fake.count(leafRef(same)); n != 2 {
		t.Errorf("the leaf that is at two places was fetched %d times, want 2 (ADR 0065 §15)", n)
	}
}

// TestEditAfterOneFailure covers the first row of test 36 of ADR 0065 §15.
func TestEditAfterOneFailure(t *testing.T) {
	w := depth1(t)
	want := w.mustEdit(t, "no failure", w.changed)
	for _, leaf := range []int{1, 8, 9, 20} {
		what := fmt.Sprintf("leaf %d fails once", leaf)
		bad := w.leaves[leaf-1]
		w.fake.begin(func(_ context.Context, r block.Ref, nth int) error {
			if r == bad && nth == 1 {
				return storeFailure(r)
			}
			return nil
		})
		got := w.mustEdit(t, what, w.changed)
		w.wantCount(t, what, "the node", w.node(), 4)
		wantTotals(t, what, got, want.inodes, want.total)
		same := func(a, b tree.Chunk) bool { return a.Index == b.Index && bytes.Equal(a.Data, b.Data) }
		if got.e.Keep != want.e.Keep || got.e.Size != want.e.Size || !slices.EqualFunc(got.e.Chunks, want.e.Chunks, same) {
			t.Errorf("%s: the Edit is not that of a call without a failure (ADR 0065 §15, test 36)", what)
		}
	}
}

// Store failures whose cause looks like the end of a ctx, as when one attempt of
// the store took too long. The type of an error decides, and not what it matches
// (ADR 0065 §12), so these are store failures as any other.
func deadlineFailure(r block.Ref) error {
	return &block.Error{Op: "fetch", Ref: r, Err: fmt.Errorf("one attempt ended: %w", context.DeadlineExceeded)}
}

func cancelFailure(r block.Ref) error {
	return &block.Error{Op: "fetch", Ref: r, Err: fmt.Errorf("one attempt ended: %w", context.Canceled)}
}

// TestEditAtDepth1 covers the rows of test 36 of ADR 0065 §15 that give a
// *BlocksError in a tree of depth 1, if all 20 blocks change and the node is not
// malformed. The last six rows are two rows of the table there. Missing and damaged
// blocks are not counted, and the type of an error decides, not what it matches.
func TestEditAtDepth1(t *testing.T) {
	w := depth1(t)
	node := w.node()
	all := upTo(1, 20)
	for _, tc := range []struct {
		what   string
		faults faults
		blocks []int
		node   int
		noLeaf bool
	}{
		{"leaf 1 is damaged", w.fail(damaged, 1), []int{1}, 12, false},
		{"leaves 1, 2, 4 and 5 give store failures", w.fail(storeFailure, 1, 2, 4, 5), []int{1, 2, 4, 5}, 12, false},
		{"leaves 1, 2 and 4 give store failures, and 3 is missing", w.fail(storeFailure, 1, 2, 4).also(w.fail(missing, 3)),
			[]int{1, 2, 3, 4}, 12, false},
		{"leaves 7, 8 and 17 give store failures", w.fail(storeFailure, 7, 8, 17), []int{7, 8, 17}, 16, false},
		{"leaves 6 to 10 give store failures", w.fail(storeFailure, upTo(6, 10)...), upTo(6, 20), 13, false},
		{"leaves 1, 3, 5, 7 and 9 give store failures", w.fail(storeFailure, 1, 3, 5, 7, 9), append([]int{1, 3, 5, 7}, upTo(9, 20)...),
			12, false},
		{"every leaf gives a store failure", w.fail(storeFailure, all...), all, 7, false},
		{"every fetch gives a store failure", w.fail(storeFailure, all...).also(faults{node: storeFailure(node)}), all, 2, true},
		{"the node is missing", faults{node: missing(node)}, all, 2, true},

		{"leaves 1 to 10 are missing", w.fail(missing, upTo(1, 10)...), upTo(1, 10), 20, false},
		{"leaves 1 to 10 are damaged", w.fail(damaged, upTo(1, 10)...), upTo(1, 10), 20, false},

		{"leaf 1 gives a store failure that wraps DeadlineExceeded", w.fail(deadlineFailure, 1), []int{1}, 12, false},
		{"leaf 1 gives a store failure that wraps Canceled", w.fail(cancelFailure, 1), []int{1}, 12, false},
		{"leaves 6 to 10 give store failures that wrap DeadlineExceeded", w.fail(deadlineFailure, upTo(6, 10)...), upTo(6, 20), 13, false},
		{"leaves 6 to 10 give store failures that wrap Canceled", w.fail(cancelFailure, upTo(6, 10)...), upTo(6, 20), 13, false},
	} {
		t.Run(tc.what, func(t *testing.T) {
			w.fake.begin(tc.faults.hook)
			_, err := w.edit(t, context.Background(), tc.what, w.changed)
			first := wantBlocksError(t, tc.what, err, w.indexes(tc.blocks))
			want := tc.faults[node]
			if want == nil {
				want = tc.faults[w.leaves[tc.blocks[0]-1]]
			}
			if first != want {
				t.Errorf("%s: Err of the *BlocksError is %v, want %v, what Fetch gave for its first block (ADR 0065 §12)", tc.what, first, want)
			}
			w.wantCount(t, tc.what, "the node", node, tc.node)
			if tc.noLeaf {
				w.wantNoLeaf(t, tc.what)
			}
			if len(tc.faults) == 1 && tc.faults[node] == nil {
				w.wantCount(t, tc.what, "the leaf that fails", w.leaves[tc.blocks[0]-1], 2)
			}
		})
	}
	w.fake.wantIntact(t)
}

// TestEditWithAMalformedNode covers that row of test 36 of ADR 0065 §15, and the
// same with fewer blocks. A malformed node is not remembered, so its count shows
// each read: step 1, each run, and each block alone. The last run of 17 blocks has
// one block, and so has the only run of one block. Such a run is not repeated.
func TestEditWithAMalformedNode(t *testing.T) {
	w := depth1(t)
	p := bytes.Clone(w.fake.blocks[w.node()].want)
	p[0] = 'X'
	w.fake.put(w.node(), p)
	for _, tc := range []struct{ blocks, node int }{
		{20, 1 + (1 + 8) + (1 + 8) + (1 + 4)},
		{17, 1 + (1 + 8) + (1 + 8) + 1},
		{1, 1 + 1},
	} {
		what := fmt.Sprintf("the node is malformed, and %d blocks change", tc.blocks)
		w.fake.begin(nil)
		_, err := w.edit(t, context.Background(), what, w.changed[:tc.blocks])
		first := wantBlocksError(t, what, err, w.indexes(upTo(1, tc.blocks)))
		var me *tree.MalformedError
		if !errors.As(first, &me) || me.Rule != tree.RuleMagic || me.Ref != w.node() {
			t.Errorf("%s: Err of the *BlocksError is %v, want a *tree.MalformedError with rule Magic and the node (ADR 0064 §12)", what, first)
		}
		w.wantCount(t, what, "the node", w.node(), tc.node)
		w.wantNoLeaf(t, what)
	}
}

// TestEditWithARunOfOneBlock covers step 3 of ADR 0065 §12: a run of one block is
// already a read of that block alone, and is not repeated.
// TestEditWithAMalformedNode has the case that shows a second read best.
func TestEditWithARunOfOneBlock(t *testing.T) {
	w := depth1(t)

	what := "one block changes, and its leaf is missing"
	bad := w.fail(missing, 1)
	w.fake.begin(bad.hook)
	_, err := w.edit(t, context.Background(), what, w.changed[:1])
	if first, want := wantBlocksError(t, what, err, w.indexes([]int{1})), bad[w.leaves[0]]; first != want {
		t.Errorf("%s: Err of the *BlocksError is %v, want %v, what Fetch gave (ADR 0065 §12)", what, first, want)
	}
	w.fake.wantFetches(t, what, 2, 2)

	what = "one block changes, and its leaf fails once"
	w.fake.begin(func(_ context.Context, r block.Ref, nth int) error {
		if r == w.leaves[0] && nth == 1 {
			return storeFailure(r)
		}
		return nil
	})
	got := w.mustEdit(t, what, w.changed[:1])
	wantEdit(t, what, got.e, 25, 25,
		map[uint64]*inode.Block{w.first: changedBlock(aBlock(w.first), map[int]inode.Raw{10: w.changed[0].Raw})})
	// The old record has a used of 100 + 3, and the new one has 7.
	wantTotals(t, what, got, someInodes, someBytes-103+7)
	w.fake.wantFetches(t, what, 2, 2)

	what = "17 blocks change, and the 17th leaf gives a store failure"
	bad = w.fail(storeFailure, 17)
	w.fake.begin(bad.hook)
	_, err = w.edit(t, context.Background(), what, w.changed[:17])
	if first, want := wantBlocksError(t, what, err, w.indexes([]int{17})), bad[w.leaves[16]]; first != want {
		t.Errorf("%s: Err of the *BlocksError is %v, want %v, what Fetch gave (ADR 0065 §12)", what, first, want)
	}
	w.wantCount(t, what, "the node", w.node(), 4)
	w.wantCount(t, what, "the 17th leaf", w.leaves[16], 2)
}

// TestEditForgetsTheEndOfAReadsContext covers "What it does not remember" of ADR
// 0065 §12. The damage of leaf 1 cancels the fetch of leaf 2 in the same run. That
// says nothing about leaf 2, so its block is read again, alone, and is got.
func TestEditForgetsTheEndOfAReadsContext(t *testing.T) {
	w := depth1(t)
	node, leaf1, leaf2 := w.node(), w.leaves[0], w.leaves[1]
	what := "leaf 1 is damaged while leaf 2 is fetched"
	arrived := make(chan struct{})
	w.fake.begin(func(ctx context.Context, r block.Ref, nth int) error {
		if nth != 1 {
			return nil
		}
		switch r {
		case node:
			// So step 1 fetches no leaf.
			return storeFailure(r)
		case leaf1:
			select {
			case <-arrived:
			case <-time.After(patience):
				t.Errorf("%s: leaf 2 was not asked for within %v while leaf 1 was held (ADR 0064 §5)", what, patience)
			}
			return damaged(r)
		case leaf2:
			close(arrived)
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(patience):
				t.Errorf("%s: the fetch of leaf 2 was not cancelled within %v (ADR 0064 §12)", what, patience)
			}
		}
		return nil
	})
	_, err := w.edit(t, context.Background(), what, w.changed)
	first := wantBlocksError(t, what, err, w.indexes([]int{1}))
	if !errors.Is(first, block.ErrDamaged) {
		t.Errorf("%s: Err of the *BlocksError is %v, want the damage of leaf 1 (ADR 0065 §12)", what, first)
	}
	w.wantCount(t, what, "leaf 1", leaf1, 1)
	w.wantCount(t, what, "leaf 2", leaf2, 2)
}

// TestEditEndsAtOnceInARun covers ADR 0065 §12: an error of another type ends Edit
// also if it comes in a run, and if the next fetch would succeed.
func TestEditEndsAtOnceInARun(t *testing.T) {
	w := depth1(t)
	node := w.node()
	what := "an error of another type, once, in the first run"
	odd := errors.New("neither a *block.Error nor a *tree.MalformedError")
	w.fake.begin(func(_ context.Context, r block.Ref, nth int) error {
		switch {
		case r == node && nth == 1:
			return storeFailure(r)
		case r == node && nth == 2:
			return odd
		}
		return nil
	})
	if _, err := w.edit(t, context.Background(), what, w.changed); err != odd {
		t.Errorf("%s: Edit = %v, want %v unchanged (ADR 0065 §12)", what, err, odd)
	}
	w.fake.wantFetches(t, what, 2, 0)
}

// TestEditEndsAtOnce covers the rows of test 36 of ADR 0065 §15 whose error comes
// back unchanged, and the same errors later in the second pass (§12). Leaf 1 is
// damaged there, so Edit has found a bad block by then: the fetches of the node
// are step 1, the first run, and then block after block.
func TestEditEndsAtOnce(t *testing.T) {
	w := depth1(t)
	node := w.node()
	odd := errors.New("neither a *block.Error nor a *tree.MalformedError")
	bad := w.fail(damaged, 1)
	for _, tc := range []struct {
		what string
		err  error
		nth  int // the fetch of the node that gives err
	}{
		{"the layer is closed", closed(node), 1},
		{"the layer is closed before the first run", closed(node), 2},
		{"the layer is closed after a bad block", closed(node), 5},
		{"an error of another type", odd, 1},
		{"an error of another type after a bad block", odd, 5},
	} {
		w.fake.begin(func(ctx context.Context, r block.Ref, nth int) error {
			if r == node && nth >= tc.nth {
				return tc.err
			}
			return bad.hook(ctx, r, nth)
		})
		if _, err := w.edit(t, context.Background(), tc.what, w.changed); err != tc.err {
			t.Errorf("%s: Edit = %v, want %v unchanged (ADR 0065 §12)", tc.what, err, tc.err)
		}
		w.wantCount(t, tc.what, "the node", node, tc.nth)
		if tc.nth == 1 {
			w.wantNoLeaf(t, tc.what)
		}
	}

	what := "ctx ends in the second pass"
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	w.fake.begin(func(fetch context.Context, r block.Ref, nth int) error {
		if r == node && nth == 5 {
			cancel()
			return fetch.Err()
		}
		return bad.hook(fetch, r, nth)
	})
	if _, err := w.edit(t, ctx, what, w.changed); err != context.Canceled {
		t.Errorf("%s: Edit = %v, want the bare context.Canceled (ADR 0065 §12)", what, err)
	}

	what = "ctx has ended before the call"
	w.fake.begin(nil)
	if _, err := w.edit(t, ctx, what, w.changed); err != context.Canceled {
		t.Errorf("%s: Edit = %v, want the bare context.Canceled (ADR 0065 §12)", what, err)
	}
	w.wantCount(t, what, "the node", node, 1)
	if _, err := w.edit(t, ctx, what+", and no block is needed", []inode.Changed{{Number: number(30, 1), Raw: fileRaw(9, 30)}}); err != nil {
		t.Errorf("%s, and no block is needed: Edit = %v, want nil (ADR 0064 §12)", what, err)
	}
}

// TestEditLetsAPanicThrough covers ADR 0065 §12: a panic of a fetch goes through
// Edit. ReadAt gives that of a leaf to its caller too (ADR 0064 §12).
func TestEditLetsAPanicThrough(t *testing.T) {
	w := depth1(t)
	for _, kind := range []seal.Kind{seal.KindIndirect, seal.KindInodeFile} {
		w.fake.begin(func(_ context.Context, r block.Ref, _ int) error {
			if r.Kind == kind {
				panic("a fault in the fetch")
			}
			return nil
		})
		var got any
		func() {
			defer func() { got = recover() }()
			_, _, _, err := w.file.Edit(context.Background(), w.at, w.changed)
			t.Errorf("Edit returned with %v although a fetch of kind %v panicked (ADR 0065 §12)", err, kind)
		}()
		if got != "a fault in the fetch" {
			t.Errorf("a fetch of kind %v panicked, and Edit panicked with %v, want the same value (ADR 0065 §12)", kind, got)
		}
	}
}

// TestEditAtDepth2 covers the table of test 36 of ADR 0065 §15 for depth 2.
func TestEditAtDepth2(t *testing.T) {
	w := depth2(t)
	for _, tc := range []struct {
		what   string
		faults faults
		blocks []int
		b      int // how often B is fetched, or -1 if that is not pinned
	}{
		{"A gives a store failure", faults{w.a: storeFailure(w.a)}, upTo(1, 12), -1},
		{"A is missing", faults{w.a: missing(w.a)}, upTo(1, 12), -1},
		{"A and B give store failures", faults{w.a: storeFailure(w.a), w.b: storeFailure(w.b)}, upTo(1, 20), 1},
	} {
		t.Run(tc.what, func(t *testing.T) {
			w.fake.begin(tc.faults.hook)
			_, err := w.edit(t, context.Background(), tc.what, w.changed)
			first := wantBlocksError(t, tc.what, err, w.indexes(tc.blocks))
			if want := tc.faults[w.a]; first != want {
				t.Errorf("%s: Err of the *BlocksError is %v, want %v, what Fetch gave for A (ADR 0065 §12)", tc.what, first, want)
			}
			w.wantCount(t, tc.what, "A", w.a, 2)
			if tc.b >= 0 {
				w.wantCount(t, tc.what, "B", w.b, tc.b)
				w.wantNoLeaf(t, tc.what)
			}
		})
	}
}
