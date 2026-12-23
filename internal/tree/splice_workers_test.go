package tree

// Tests of P6 of ADR 0064 for the workers of Splice: of §13 the test 41. The rules
// are in §6, The fetches of step 4, and in §12. They are the cases of the tests 13,
// 16 and 17 in read_workers_test.go, with nodes in place of leaves.

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"strata/internal/block"
	"strata/internal/seal"
)

// gridTestWide is a file of 9 full nodes of level 0 under one top node, on the real
// grid. The first slot under each node has its own bytes, so no two nodes are equal.
type gridTestWide struct {
	c    gridTestCut
	file gridTestFile
	tree gridTestTree
}

func gridTestNewWide(t *testing.T) *gridTestWide {
	t.Helper()
	const under = 1638
	w := &gridTestWide{c: gridTestDataCut(t, 4096, gridTestReal)}
	pat := gridTestPat(4096)
	var own [9][]byte
	for j := range own {
		own[j] = gridTestBytes(uint64(j+1), 4096)
	}
	w.file = gridTestFile{size: 9 * under * 4096, slotLen: 4096, slot: func(i uint64) []byte {
		if i%under == 0 {
			return own[i/under]
		}
		return pat
	}}
	w.tree = gridTestBuild(t, w.c, gridTestNewBlocks(t), w.file)
	seen := make(map[block.Ref]bool)
	for _, m := range w.tree.nodes {
		seen[m.ref] = true
	}
	if len(w.tree.nodes) != 10 || len(seen) != 10 || w.tree.root.Depth != 2 {
		t.Fatalf("the file has %d nodes, %d of them different, and the depth %d, want 10, 10 and 2 (ADR 0064 §2)", len(w.tree.nodes),
			len(seen), w.tree.root.Depth)
	}
	return w
}

// gridTestNewWideOff is a tree of the same form with slots of 8192 bytes, made by hand.
// Each of its 9 nodes of level 0 is sound and not on the grid: slot 1 has a leaf of 4096
// bytes, and a hole of 12,288 bytes follows. Each has 1638 entries, so no two of them
// fit in one node, and the top node is on the grid.
func gridTestNewWideOff(t *testing.T) *gridTestWide {
	t.Helper()
	const slot = 8192
	w := &gridTestWide{c: gridTestDataCut(t, slot, gridTestReal)}
	b := gridTestNewBlocks(t)
	full := gridTestNamed(w.c, gridTestPat(slot), slot)
	half := gridTestNamed(w.c, gridTestPat(4096), 4096)
	var under []Entry
	for j := range uint64(9) {
		entries := []Entry{gridTestNamed(w.c, gridTestBytes(j+1, slot), slot), half, {Span: 12288}}
		entries = append(entries, slices.Repeat([]Entry{full}, 1635)...)
		under = append(under, gridTestNode(t, w.c.grid, b, 0, entries...))
	}
	w.tree.root = gridTestRoot(1, gridTestNode(t, w.c.grid, b, 1, under...))
	for ref, p := range b.blocks {
		w.tree.blocks = append(w.tree.blocks, gridTestStored{ref: ref, plaintext: p})
	}
	w.file = gridTestFile{size: w.tree.root.Size, slotLen: slot}
	if len(w.tree.blocks) != 10 || w.file.size != 9*1638*slot {
		t.Fatalf("the tree has %d nodes and %d bytes, want 10 and 120766464 (ADR 0064 §13, test 41)", len(w.tree.blocks), w.file.size)
	}
	return w
}

// edit has one new chunk under each of the first n nodes of level 0.
func (w *gridTestWide) edit(n int) Edit {
	e := Edit{Keep: w.file.size, Size: w.file.size}
	for j := range uint64(n) {
		e.Chunks = append(e.Chunks, Chunk{Index: 1638*j + 5, Data: gridTestBytes(200+j, int(w.c.slot))})
	}
	return e
}

// splice splices a change under all 9 nodes with script, in a new fake. script holds
// 8 fetches of nodes after that of the top node. There must be nodes fetches in all,
// the top node included.
func (w *gridTestWide) splice(t *testing.T, ctx context.Context, script *gridTestScript, nodes int) gridTestSpliced {
	t.Helper()
	b := gridTestNewBlocks(t)
	w.tree.put(b)
	script.k, script.nodes = 8, true
	b.setScript(script)
	o := gridTestSplice(t, ctx, b, gridTestTrees(t, w.c, b), w.tree.root, w.edit(9))
	if len(o.log) != nodes {
		t.Errorf("there were %d fetches, want exactly %d: nothing is taken after the first failure (ADR 0064 §12)", len(o.log), nodes)
	}
	return o
}

// gridTestEnds checks how Splice ended. err and value are compared by ==.
func gridTestEnds(t *testing.T, o gridTestSpliced, want gridTestOutcome) {
	t.Helper()
	if o.gridTestOutcome != want {
		t.Errorf("Splice %s with the error %v and the value %v, want: %s, %v, %v (ADR 0064 §12, §13 test 41)", o.end, o.err, o.value,
			want.end, want.err, want.value)
	}
}

// TestSpliceWorkers covers ADR 0064 §6 and §13, test 41: after the top node, exactly
// min(n, 8) fetches of nodes at once, and the caller's goroutine makes one of them.
// For one node no goroutine is started.
func TestSpliceWorkers(t *testing.T) {
	w := gridTestNewWide(t)
	for _, n := range []int{1, 2, 7, 8, 9} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			k := gridTestEditOf(t, w.c, w.file, w.tree, w.edit(n))
			want := min(n, 8)
			// The pause is for a fetch too many, which would show itself in it.
			k.blocks.setScript(&gridTestScript{k: want, nodes: true, full: func() { time.Sleep(50 * time.Millisecond) }})
			o := k.splices(t, fmt.Sprintf("a change under %d nodes", n), context.Background())
			if o.most != want {
				t.Errorf("at most %d fetches were in progress at once, want exactly %d (ADR 0064 §6)", o.most, want)
			}
			if len(o.log) != n+1 {
				t.Errorf("there were %d fetches, want the top node and %d (ADR 0064 §6)", len(o.log), n)
			}

			// gridTestSplice checks that the first fetch is made in the caller's goroutine.
			held, callers := 0, 0
			for _, f := range o.log {
				if !f.held {
					continue
				}
				held++
				if f.goroutine == o.log[0].goroutine {
					callers++
				}
			}
			if held != want || callers != 1 {
				t.Errorf("of %d held fetches the caller's goroutine made %d, want 1 of %d (ADR 0064 §6)", held, callers, want)
			}
			if o.started > want-1 {
				t.Errorf("Splice started %d goroutines, want at most %d (ADR 0064 §6)", o.started, want-1)
			}
		})
	}
}

// gridTestBoth is a file of 12 full slots on the grid of threes with a write to slots 0
// and 11. The fetches are the top node, A and B of level 1, and then a0 and a3 of level
// 0. Their places are 0, 1, 2, 3 and 6.
func gridTestBoth(t *testing.T) *gridTestChecked {
	t.Helper()
	f := gridTestFiles(t)
	k := gridTestEdit(t, f.c, f.d12, Edit{f.d12.size, f.d12.size, gridTestNew(f.c, f.d12.size, 0, 11)})
	if len(k.before.nodes) != 7 {
		t.Fatalf("12 full slots have %d nodes, want 7 (ADR 0064 §2)", len(k.before.nodes))
	}
	return k
}

// TestSpliceWorkersOfEachLevel covers ADR 0064 §6: a level above 0 has min(n, 8) workers
// too, and the caller's goroutine is one of them.
func TestSpliceWorkersOfEachLevel(t *testing.T) {
	k := gridTestBoth(t)
	levels := [][]int{{1, 2}, {3, 6}}
	for _, places := range levels {
		k.blocks.meet(k.refs(places)...)
	}
	o := k.splices(t, "a write to slots 0 and 11", context.Background())
	if o.most != 2 {
		t.Errorf("at most %d fetches were in progress at once, want exactly 2 (ADR 0064 §6)", o.most)
	}
	for _, places := range levels {
		callers := 0
		for _, f := range o.log {
			if slices.Contains(k.refs(places), f.ref) && f.goroutine == o.log[0].goroutine {
				callers++
			}
		}
		if callers != 1 {
			t.Errorf("of the nodes %v the caller's goroutine fetched %d, want 1 of 2 (ADR 0064 §6)", places, callers)
		}
	}
}

// TestSpliceNextLevel covers ADR 0064 §6, The order: a level begins after every node of
// the one above it was accepted. If one of two nodes is missing, malformed or not on the
// grid, no node below the other one is fetched. Both fetches are in progress before the
// fault, since a worker takes no node after it.
func TestSpliceNextLevel(t *testing.T) {
	names := []string{"the top node", "A", "B"}
	level1 := []int{1, 2}
	for _, bad := range level1 {
		name := names[bad]
		k := gridTestBoth(t)
		ref := k.before.nodes[bad].ref
		k.blocks.meet(k.refs(level1)...)
		k.blocks.remove(ref)
		gridTestStopsMissing(t, name+" is missing", k.blocks, k.trees, k.root, k.e, ref, k.refs([]int{0, 1, 2}))

		k = gridTestBoth(t)
		k.blocks.meet(k.refs(level1)...)
		k.blocks.change(ref, gridTestMagic)
		gridTestStopsMalformed(t, name+" is malformed", k.blocks, k.trees, k.root, k.e, ref, RuleMagic, k.refs([]int{0, 1, 2}))

		// The faulty node has two siblings that fit in one node. The top node is on the
		// grid, since A and B have 4 entries together.
		h := &gridTestHand{t: t, c: k.cut, b: gridTestNewBlocks(t)}
		nodes := []Entry{h.node(1, h.slots(3), h.slots(3)), h.node(1, h.slots(1, -2), h.slots(-2, 1))}
		if bad == 1 {
			slices.Reverse(nodes)
		}
		top := h.node(2, nodes...)
		a, b := gridTestNodeRef(nodes[0]), gridTestNodeRef(nodes[1])
		h.b.meet(a, b)
		gridTestStops(t, name+" is not on the grid", h.b, gridTestTrees(t, k.cut, h.b), gridTestRoot(2, top), k.e, ErrLayout,
			[]block.Ref{gridTestNodeRef(top), a, b})
	}

	// One of the two is slow. The pause is for a fetch that is too early, which would
	// show itself in it.
	for _, slow := range level1 {
		k := gridTestBoth(t)
		returned := make(chan struct{})
		k.blocks.onFetch(k.before.nodes[3-slow].ref, func(ctx context.Context, b *gridTestBlocks, r block.Ref) ([]byte, error) {
			defer close(returned)
			return gridTestGood(ctx, b, r)
		})
		k.blocks.onFetch(k.before.nodes[slow].ref, func(ctx context.Context, b *gridTestBlocks, r block.Ref) ([]byte, error) {
			select {
			case <-returned:
			case <-time.After(gridTestPatience):
				b.t.Errorf("after %v only one node of level 1 was fetched, want both at once (ADR 0064 §6)", gridTestPatience)
			}
			time.Sleep(50 * time.Millisecond)
			for _, f := range b.fetches() {
				if level, ok := b.heightOf(f.ref); ok && level == 0 {
					b.t.Errorf("the node %v of level 0 is fetched before %s has returned (ADR 0064 §6, The order)", f.ref, names[slow])
				}
			}
			return gridTestGood(ctx, b, r)
		})
		o := gridTestSplice(t, context.Background(), k.blocks, k.trees, k.root, k.e)
		gridTestEnds(t, o, gridTestAccept)
		if o.root != k.after.root {
			t.Errorf("%s is slow: the root is %+v, want %+v (ADR 0064 §2)", names[slow], o.root, k.after.root)
		}
		gridTestWent(t, names[slow]+" is slow", k.blocks, o.log, k.refs([]int{0, 1, 2, 3, 6}))
	}
}

// TestSpliceDoesNotCancelEarly covers ADR 0064 §12: a call without a failure cancels
// nothing. Of two nodes of one level one is slow, and its fetch looks at its ctx while
// the other one has succeeded. Then the old leaf of a built slot is fetched, and
// gridTestSplice checks that its ctx is live. The pause can only miss a fault: it never
// fails code that is right.
func TestSpliceDoesNotCancelEarly(t *testing.T) {
	const slot = 4096
	c := gridTestFiles(t).c
	old := gridTestSlots(c, 5*slot+100, gridTestFrom(0, 6)...)
	slow := func(ctx context.Context, b *gridTestBlocks, r block.Ref) ([]byte, error) {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(50 * time.Millisecond):
			return gridTestGood(ctx, b, r)
		}
	}
	for role, script := range gridTestRoles(slow, gridTestGood) {
		t.Run(role+" fetch is slow", func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			k := gridTestEdit(t, c, old, Edit{old.size, 6 * slot, gridTestNew(c, 6*slot, 0)})
			script.k, script.nodes = 2, true
			k.blocks.setScript(script)
			o := k.splices(t, "one slow node, and a built slot", ctx)
			gridTestWent(t, "one slow node, and a built slot", k.blocks, o.log, k.refs([]int{0, 1, 2}, 5))
		})
	}
}

// TestSpliceOffTheGridStopsTheOthers covers ADR 0064 §6, Who judges, and §13, test 41 as
// test 16: a node that is not on the grid is a failure like that of a fetch, so the ninth
// node is never fetched. All 9 nodes have the fault, and one of the 8 returns first.
func TestSpliceOffTheGridStopsTheOthers(t *testing.T) {
	w := gridTestNewWideOff(t)
	for others, rest := range map[string]gridTestAction{
		"the others return ctx.Err()":  gridTestWait,
		"the others return good bytes": gridTestAfter(gridTestGood),
	} {
		for role, script := range gridTestRoles(gridTestGood, rest) {
			t.Run(role+" node is not on the grid, "+others, func(t *testing.T) {
				gridTestEnds(t, w.splice(t, context.Background(), script, 9), gridTestOutcome{end: gridTestReturned, err: ErrLayout})
			})
		}
	}
}

// TestSpliceOneFailure covers ADR 0064 §12 and §13, test 41 as test 16: one node of
// 9 fails. The ninth is never fetched, also if the others return good bytes after
// their ctx has ended.
func TestSpliceOneFailure(t *testing.T) {
	w := gridTestNewWide(t)
	fault := errors.New("the fault of the test")
	for others, rest := range map[string]gridTestAction{
		"the others return ctx.Err()":  gridTestWait,
		"the others return good bytes": gridTestAfter(gridTestGood),
	} {
		for role, script := range gridTestRoles(gridTestFail(fault), rest) {
			t.Run(role+" fetch fails, "+others, func(t *testing.T) {
				gridTestEnds(t, w.splice(t, context.Background(), script, 9), gridTestOutcome{end: gridTestReturned, err: fault})
			})
		}

		// A node that DecodeNode refuses is a failure like that of a fetch.
		var bad block.Ref
		spoiled := func(ctx context.Context, b *gridTestBlocks, r block.Ref) ([]byte, error) {
			p, err := gridTestGood(ctx, b, r)
			if err != nil {
				return nil, err
			}
			bad = r
			return gridTestMagic(p), nil
		}
		for role, script := range gridTestRoles(spoiled, rest) {
			t.Run(role+" node is malformed, "+others, func(t *testing.T) {
				o := w.splice(t, context.Background(), script, 9)
				gridTestWantMalformed(t, "a malformed node", o.err, bad, RuleMagic)
			})
		}
	}
}

// TestSpliceCanceled covers ADR 0064 §12 and §13, test 41 as test 17: the caller's
// ctx ends while 8 fetches wait.
func TestSpliceCanceled(t *testing.T) {
	w := gridTestNewWide(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	o := w.splice(t, ctx, &gridTestScript{full: cancel, caller: gridTestWait, rest: gridTestWait}, 9)
	gridTestEnds(t, o, gridTestOutcome{end: gridTestReturned, err: context.Canceled})
}

// TestSpliceOneFault covers ADR 0064 §12 and §13, test 41 as test 17: the layer
// closes, a fetch panics, and a fetch calls Goexit, in the caller's goroutine and in
// a started one.
func TestSpliceOneFault(t *testing.T) {
	w := gridTestNewWide(t)
	closed := &block.Error{Op: "fetch", Err: block.ErrClosed}
	for role, script := range gridTestRoles(gridTestFail(closed), gridTestWait) {
		t.Run(role+" fetch finds the layer closed", func(t *testing.T) {
			gridTestEnds(t, w.splice(t, context.Background(), script, 9), gridTestOutcome{end: gridTestReturned, err: closed})
		})
	}

	// If the others return good bytes, only the record of the panic or the Goexit
	// stops their workers.
	value := &struct{ name string }{"the value of the test"}
	for others, rest := range map[string]gridTestAction{
		"the others return ctx.Err()":  gridTestWait,
		"the others return good bytes": gridTestAfter(gridTestGood),
	} {
		for role, script := range gridTestRoles(gridTestPanic(value), rest) {
			t.Run(role+" fetch panics, "+others, func(t *testing.T) {
				gridTestEnds(t, w.splice(t, context.Background(), script, 9), gridTestOutcome{end: gridTestPanicked, value: value})
			})
		}
		for role, script := range gridTestRoles(gridTestExit, rest) {
			t.Run(role+" fetch calls Goexit, "+others, func(t *testing.T) {
				o := w.splice(t, context.Background(), script, 9)
				if script.started == nil {
					gridTestEnds(t, o, gridTestOutcome{end: gridTestExited})
					return
				}
				gridTestWantUnnamed(t, o.gridTestOutcome)
			})
		}
	}
}

// TestSpliceTwoFaults covers ADR 0064 §12, Two faults in one call. The second fault
// comes after the end of the shared ctx, so it is never the first in time.
func TestSpliceTwoFaults(t *testing.T) {
	w := gridTestNewWide(t)
	v1 := &struct{ name string }{"the first value"}
	v2 := &struct{ name string }{"the second value"}
	fault := errors.New("the fault of the test")
	for _, tc := range []struct {
		name    string
		caller  gridTestAction
		started []gridTestAction
		want    gridTestOutcome
	}{
		{"two started ones panic", gridTestWait, []gridTestAction{gridTestPanic(v1), gridTestAfter(gridTestPanic(v2))},
			gridTestOutcome{end: gridTestPanicked, value: v1}},
		{"an error, then a started one panics", gridTestWait, []gridTestAction{gridTestFail(fault), gridTestAfter(gridTestPanic(v2))},
			gridTestOutcome{end: gridTestPanicked, value: v2}},
		{"a Goexit, then a started one panics", gridTestWait, []gridTestAction{gridTestExit, gridTestAfter(gridTestPanic(v2))},
			gridTestOutcome{end: gridTestPanicked, value: v2}},
		{"a started one panics, then the caller's", gridTestAfter(gridTestPanic(v2)), []gridTestAction{gridTestPanic(v1)},
			gridTestOutcome{end: gridTestPanicked, value: v2}},
		{"a started one panics, then the caller's calls Goexit", gridTestAfter(gridTestExit), []gridTestAction{gridTestPanic(v1)},
			gridTestOutcome{end: gridTestExited}},
		{"an error of the caller's, then a started one calls Goexit", gridTestFail(fault),
			[]gridTestAction{gridTestAfter(gridTestExit)}, gridTestOutcome{end: gridTestReturned, err: fault}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			script := &gridTestScript{caller: tc.caller, started: tc.started, rest: gridTestWait}
			gridTestEnds(t, w.splice(t, context.Background(), script, 9), tc.want)
		})
	}
}

// TestSpliceAfterCtx covers ADR 0064 §12 and §13, test 41 as test 17: Splice looks at
// ctx only through Fetch. If every Fetch succeeds, the result is right.
func TestSpliceAfterCtx(t *testing.T) {
	w := gridTestNewWide(t)
	right := gridTestEditOf(t, w.c, w.file, w.tree, w.edit(9)).after.root
	run := func(t *testing.T, ctx context.Context, script *gridTestScript) {
		t.Helper()
		o := w.splice(t, ctx, script, 10)
		gridTestEnds(t, o, gridTestAccept)
		if o.root != right {
			t.Errorf("the root is %+v, want %+v (ADR 0064 §12)", o.root, right)
		}
	}
	t.Run("before the call", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		run(t, ctx, &gridTestScript{})
	})
	for _, role := range []string{"the caller's", "a started"} {
		t.Run("during "+role+" fetch", func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			run(t, ctx, gridTestRoles(gridTestCall(cancel), gridTestAfter(gridTestGood))[role])
		})
	}
	t.Run("during the fetch of the top node", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		run(t, ctx, &gridTestScript{node: gridTestCall(cancel)})
	})
}

// TestSpliceFaultOfTheTopNode covers ADR 0064 §12 and §13, test 41: the faults in the
// fetch of the lone top node, which the caller's goroutine makes. No fetch follows.
func TestSpliceFaultOfTheTopNode(t *testing.T) {
	w := gridTestNewWide(t)
	value := &struct{ name string }{"the value of the test"}
	fault := errors.New("the fault of the test")
	closed := &block.Error{Op: "fetch", Err: block.ErrClosed}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	for _, tc := range []struct {
		name string
		node gridTestAction
		want gridTestOutcome
	}{
		{"it fails", gridTestFail(fault), gridTestOutcome{end: gridTestReturned, err: fault}},
		{"the layer is closed", gridTestFail(closed), gridTestOutcome{end: gridTestReturned, err: closed}},
		{"it panics", gridTestPanic(value), gridTestOutcome{end: gridTestPanicked, value: value}},
		{"it calls Goexit", gridTestExit, gridTestOutcome{end: gridTestExited}},
		{"the ctx of the caller ends", func(ctx context.Context, _ *gridTestBlocks, _ block.Ref) ([]byte, error) {
			cancel()
			return nil, ctx.Err()
		}, gridTestOutcome{end: gridTestReturned, err: context.Canceled}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			gridTestEnds(t, w.splice(t, ctx, &gridTestScript{node: tc.node}, 1), tc.want)
		})
	}
	t.Run("it is malformed", func(t *testing.T) {
		spoiled := func(ctx context.Context, b *gridTestBlocks, r block.Ref) ([]byte, error) {
			p, err := gridTestGood(ctx, b, r)
			if err != nil {
				return nil, err
			}
			return gridTestMagic(p), nil
		}
		o := w.splice(t, context.Background(), &gridTestScript{node: spoiled}, 1)
		top := block.Ref{Kind: seal.KindIndirect, Name: w.tree.root.Name}
		gridTestWantMalformed(t, "a malformed top node", o.err, top, RuleMagic)
	})
}
