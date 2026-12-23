package tree

// The systematic tests of P6 of ADR 0064: of §13 the tests 28 to 30, 32 to 34 and
// 40, as the table What P6 runs of these tests says. They call Splice directly, and
// one judge compares each result with the canonical builder. No Edit here has a
// Keep above 0 and below the old size, or zeros over a leaf.

import (
	"bytes"
	"context"
	"fmt"
	"maps"
	"math/rand/v2"
	"slices"
	"sync"
	"testing"

	"strata/internal/block"
	"strata/internal/seal"
)

const (
	// gridTestSpliceSeed is the seed of all random choices of this file.
	gridTestSpliceSeed = 64028

	// The model with a data layout, for each small grid.
	gridTestDataHistories = 8
	gridTestDataSteps     = 40
	gridTestDataLimit     = 256

	// The same with InodeFileLayout.
	gridTestInodeHistories = 2
	gridTestInodeSteps     = 15
	gridTestInodeLimit     = 40

	// gridTestLongest is the largest file of TestSplicePastTheOldEnd, in slots, and
	// gridTestPast is the number of slots after the old end that get a chunk.
	gridTestLongest = 60
	gridTestPast    = 24
)

// gridTestSlice tells a leaf by its memory.
type gridTestSlice struct {
	kind  seal.Kind
	first *byte
	n     int
}

// gridTestQuick is a Blocks for many calls. It names each leaf once. A leaf is told
// by its memory, which names keeps, so nobody may change a leaf after it was named.
type gridTestQuick struct {
	mu     sync.Mutex
	blocks map[block.Ref][]byte
	names  map[gridTestSlice]block.Ref
	log    []block.Ref
}

func (q *gridTestQuick) Name(k seal.Kind, p []byte) (block.Ref, error) {
	return q.ref(k, p), nil
}

func (q *gridTestQuick) ref(k seal.Kind, p []byte) block.Ref {
	if k == seal.KindIndirect || len(p) == 0 {
		return gridTestRef(k, p)
	}
	key := gridTestSlice{kind: k, first: &p[0], n: len(p)}
	q.mu.Lock()
	defer q.mu.Unlock()
	ref, ok := q.names[key]
	if !ok {
		ref = gridTestRef(k, p)
		q.names[key] = ref
	}
	return ref
}

func (q *gridTestQuick) Fetch(_ context.Context, r block.Ref) ([]byte, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.log = append(q.log, r)
	p, ok := q.blocks[r]
	if !ok {
		return nil, &block.Error{Op: "fetch", Ref: r, Err: fmt.Errorf("%w: gone", block.ErrMissing)}
	}
	return slices.Clone(p), nil
}

// take returns the fetches so far, and forgets them.
func (q *gridTestQuick) take() []block.Ref {
	q.mu.Lock()
	defer q.mu.Unlock()
	log := q.log
	q.log = nil
	return log
}

// reset leaves only the blocks of tr.
func (q *gridTestQuick) reset(tr gridTestTree) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.blocks = make(map[block.Ref][]byte)
	for _, s := range tr.blocks {
		q.blocks[s.ref] = s.plaintext
	}
}

// store adds the blocks of a list, as a caller of Splice does.
func (q *gridTestQuick) store(list []Block) {
	q.mu.Lock()
	defer q.mu.Unlock()
	for _, l := range list {
		q.blocks[l.Ref] = l.Plaintext
	}
}

// gridTestJudge judges the results of Splice for one layout.
type gridTestJudge struct {
	c     gridTestCut
	q     *gridTestQuick
	trees *Trees
	cases int
}

func gridTestNewJudge(t *testing.T, c gridTestCut) *gridTestJudge {
	t.Helper()
	q := &gridTestQuick{blocks: make(map[block.Ref][]byte), names: make(map[gridTestSlice]block.Ref)}
	return &gridTestJudge{c: c, q: q, trees: gridTestTrees(t, c, q)}
}

// build builds the tree of f, and stores nothing.
func (j *gridTestJudge) build(t *testing.T, f gridTestFile) gridTestTree {
	t.Helper()
	return gridTestBuild(t, j.c, j.q, f)
}

// judge calls Splice for one Edit of old, whose tree is before and is stored. It
// checks the root, the list with its order and its bytes, and the fetches. Then
// Check must give nil, with no fetch that Splice did not make. With the grid of
// eights it checks the bounds of test 32. It ends the test at the first failure.
func (j *gridTestJudge) judge(t *testing.T, what string, old gridTestFile, before gridTestTree, e Edit) (*gridTestChecked, []Block) {
	t.Helper()
	ctx := context.Background()
	j.cases++
	k := &gridTestChecked{cut: j.c, old: old, before: before, root: before.root, e: e}
	k.file = gridTestEdited(j.c, old, e)
	k.after = j.build(t, k.file)
	want, given, fresh := k.exact(j.q.ref)

	j.q.take()
	root, list, err := j.trees.Splice(ctx, k.root, e)
	went := j.q.take()
	if err != nil {
		t.Fatalf("%s: Splice = %v, want nil (ADR 0064 §6)\n%s", what, err, k.text())
	}
	if root != k.after.root {
		t.Fatalf("%s: the root is %+v, want that of the builder, %+v (ADR 0064 §2, §13 test 29)\n%s", what, root, k.after.root, k.text())
	}
	if diff := gridTestDiff(list, want, given); diff != "" {
		t.Fatalf("%s: %s (ADR 0064 §6, It returns, §13 test 33)\n%s", what, diff, k.text())
	}
	ways := k.ways(j.q.ref)
	had := gridTestCounts(went)
	if !maps.Equal(had, gridTestCounts(ways)) {
		t.Fatalf("%s: the fetches are\n%v, want, in any order inside a level,\n%v (ADR 0064 §6)\n%s", what, went, ways, k.text())
	}

	if err := j.trees.Check(ctx, k.root, e, root, list); err != nil {
		t.Fatalf("%s: Check of the result = %v, want nil (ADR 0064 §13, test 40)\n%s", what, err, k.text())
	}
	for ref, n := range gridTestCounts(j.q.take()) {
		if n > had[ref] {
			t.Fatalf("%s: Check fetches %v %d times, and Splice %d times, want no more (ADR 0064 §13, test 40)\n%s", what, ref, n, had[ref],
				k.text())
		}
	}

	if j.c.grid == gridTestSmall[2] {
		nodes := 0
		for _, ref := range went {
			if ref.Kind == seal.KindIndirect {
				nodes++
			}
		}
		if n := len(e.Chunks); fresh > 9*n+7 || nodes > 3*n+3 || root.Depth > 3 {
			t.Fatalf("%s: with %d chunks there are %d new nodes, %d fetches of nodes and a depth of %d, want at most %d, %d and 3 (ADR 0064 "+
				"§13, test 32)\n%s", what, n, fresh, nodes, root.Depth, 9*n+7, 3*n+3, k.text())
		}
	}
	return k, list
}

// gridTestPattern is a file of n full slots. Slot i has data if bit i of pattern is
// set, and is a hole if not.
func gridTestPattern(c gridTestCut, pool *gridTestPool, n, pattern int) gridTestFile {
	slots := make([][]byte, n)
	for i := range slots {
		if pattern>>i&1 == 1 {
			slots[i] = pool.full[i]
		}
	}
	return gridTestOf(c, uint64(n)*c.slot, slots)
}

// TestSpliceEveryPattern covers ADR 0064 §13, tests 29, 30, 32, 33 and 40: every
// pattern of data and holes in 10 slots, with a write of data to each slot, and with
// growth to 11, 13 and 25 slots, without a chunk and with one in the last slot. For
// 2 to 7 slots, every pattern with data in every pair of slots.
func TestSpliceEveryPattern(t *testing.T) {
	const slot = 4096
	pool := gridTestNewPool()

	// The chunks of the Edits are other bytes than those of the old file.
	chunk := func(i int) Chunk { return Chunk{Index: uint64(i), Data: pool.full[32+i]} }
	for _, g := range gridTestSmall {
		t.Run(fmt.Sprintf("%+v", g), func(t *testing.T) {
			j := gridTestNewJudge(t, gridTestDataCut(t, slot, g))
			for pattern := range 1 << 10 {
				old := gridTestPattern(j.c, pool, 10, pattern)
				before := j.build(t, old)
				j.q.reset(before)
				for i := range 10 {
					j.judge(t, "a write", old, before, Edit{old.size, old.size, []Chunk{chunk(i)}})
				}
				for _, n := range []int{11, 13, 25} {
					size := uint64(n) * slot
					j.judge(t, "growth", old, before, Edit{old.size, size, nil})
					j.judge(t, "growth with data in the last slot", old, before, Edit{old.size, size, []Chunk{chunk(n - 1)}})
				}
			}
			for n := 2; n <= 7; n++ {
				for pattern := range 1 << n {
					old := gridTestPattern(j.c, pool, n, pattern)
					before := j.build(t, old)
					j.q.reset(before)
					for b := range n {
						for a := range b {
							j.judge(t, "a write of two slots", old, before, Edit{old.size, old.size, []Chunk{chunk(a), chunk(b)}})
						}
					}
				}
			}
			t.Logf("%d results", j.cases)
		})
	}
}

// TestSplicePastTheOldEnd covers ADR 0064 §6, Collect, and §13, tests 29 and 31: a
// chunk in each of the 24 slots after the old end, with the new end just after it,
// for files of 2 to 60 slots. Many of these slots are inside the old Ω and in no old
// cell. About every second file has a few holes.
func TestSplicePastTheOldEnd(t *testing.T) {
	const slot = 4096
	pool := gridTestNewPool()
	for i, g := range gridTestSmall {
		t.Run(fmt.Sprintf("%+v", g), func(t *testing.T) {
			r := rand.New(rand.NewPCG(gridTestSpliceSeed, uint64(i)))
			j := gridTestNewJudge(t, gridTestDataCut(t, slot, g))
			for n := 2; n <= gridTestLongest; n++ {
				slots := make([][]byte, n)
				for i := range slots {
					slots[i] = pool.data(slot)
				}
				if r.IntN(2) == 0 {
					for range 1 + r.IntN(4) {
						slots[r.IntN(n)] = nil
					}
				}
				old := gridTestOf(j.c, uint64(n)*slot, slots)
				before := j.build(t, old)
				j.q.reset(before)
				for s := uint64(n); s < uint64(n+gridTestPast); s++ {
					what := fmt.Sprintf("seed %d, %d slots and a chunk in slot %d", gridTestSpliceSeed, n, s)
					j.judge(t, what, old, before, Edit{old.size, (s + 1) * slot, []Chunk{{s, pool.data(slot)}}})
				}
			}
			t.Logf("seed %d: %d results", gridTestSpliceSeed, j.cases)
		})
	}
}

// gridTestHistory is a file that changes step by step.
type gridTestHistory struct {
	j    *gridTestJudge
	r    *rand.Rand
	pool *gridTestPool

	// limit is the largest number of slots, and most the largest growth in one step.
	limit int
	most  int

	// file and tree are the file as the builder sees it, and flat has its bytes.
	file gridTestFile
	tree gridTestTree
	flat []byte
}

// edit is the next Edit: Keep is the size, or 0 in one of 16. The file grows in one
// half of the steps. The new end is at the end of a slot, one byte before it, or
// anywhere inside the slot. There are up to 4 chunks: data, zeros but for the last
// byte, and zeros where no leaf is.
func (h *gridTestHistory) edit() Edit {
	slot := h.j.c.slot
	e := Edit{Keep: h.file.size}
	if h.r.IntN(16) == 0 {
		e.Keep = 0
	}
	e.Size = e.Keep
	if e.Size == 0 || h.r.IntN(2) == 0 {
		end := uint64(min(h.limit, int(e.Keep/slot)+1+h.r.IntN(h.most))) * slot
		switch h.r.IntN(3) {
		case 0:
			end--
		case 1:
			end -= 1 + h.r.Uint64N(slot-1)
		}
		e.Size = max(e.Keep, end)
	}

	leaves := e.Keep > 0 && !h.j.c.inlined(h.file.size)
	indexes := make([]int, h.r.IntN(5))
	for i := range indexes {
		indexes[i] = h.r.IntN(int((e.Size + slot - 1) / slot))
	}
	slices.Sort(indexes)
	for _, index := range slices.Compact(indexes) {
		i := uint64(index)
		n := min(slot, e.Size-i*slot)
		p := h.pool.kind(h.r.IntN(3), n)
		if p == nil && leaves && i < h.file.slots() && !gridTestZero(h.file.slot(i)) {
			p = h.pool.data(n)
		}
		if p == nil {
			p = h.pool.zeros[:n]
		}
		e.Chunks = append(e.Chunks, Chunk{Index: i, Data: p})
	}
	return e
}

// step does one Edit, stores only the list, and reads the whole file back. Then it
// does the second Edit of test 34.
func (h *gridTestHistory) step(t *testing.T, what string) {
	t.Helper()
	slot := h.j.c.slot
	e := h.edit()
	k, list := h.j.judge(t, what, h.file, h.tree, e)
	h.j.q.store(list)
	h.file, h.tree = k.file, k.after

	flat := make([]byte, e.Size)
	copy(flat, h.flat[:e.Keep])
	for _, ch := range e.Chunks {
		copy(flat[ch.Index*slot:], ch.Data)
	}
	h.flat = flat
	used := e.Size
	if !h.j.c.inlined(e.Size) {
		used = 0
		for p := range slices.Chunk(flat, int(slot)) {
			if !bytes.Equal(p, h.pool.zeros[:len(p)]) {
				used += uint64(len(p))
			}
		}
	}
	root := k.after.root
	if root.Size != e.Size || root.Used != used {
		t.Fatalf("%s: the root has the size %d and the used %d, want %d and %d (ADR 0064 §13, test 28)\n%s", what, root.Size, root.Used,
			e.Size, used, k.text())
	}
	got := bytes.Repeat([]byte{0xAA}, len(flat))
	if err := h.j.trees.ReadAt(context.Background(), root, []Part{{P: got}}); err != nil {
		t.Fatalf("%s: ReadAt of the new file from the blocks of all lists = %v, want nil (ADR 0064 §13, test 33)\n%s", what, err, k.text())
	}
	if !bytes.Equal(got, flat) {
		t.Fatalf("%s: the new file has other bytes than the model (ADR 0064 §13, test 28)\n%s", what, k.text())
	}

	again := e
	if e.Keep > 0 {
		again.Keep = e.Size
	}
	second, list2 := h.j.judge(t, what+", the same again", h.file, h.tree, again)
	if second.after.root != root {
		t.Fatalf("%s: the same again gives the root %+v, want %+v (ADR 0064 §13, test 34)\n%s", what, second.after.root, root, second.text())
	}
	if e.Keep == 0 {
		return
	}
	for _, l := range list2 {
		if l.Ref.Kind == seal.KindIndirect {
			t.Fatalf("%s: the list of the same again has the node %v, want only chunks (ADR 0064 §13, test 34)\n%s", what, l.Ref, second.text())
		}
	}
}

// gridTestHistories runs histories of steps each, from the empty file.
func gridTestHistories(t *testing.T, c gridTestCut, pool *gridTestPool, stream uint64, histories, steps, limit, most int) {
	t.Helper()
	j := gridTestNewJudge(t, c)
	largest := uint64(0)
	for i := range histories {
		h := &gridTestHistory{j: j, r: rand.New(rand.NewPCG(gridTestSpliceSeed, stream+uint64(i))), pool: pool, limit: limit, most: most}
		h.file = gridTestOf(c, 0, nil)
		h.tree = j.build(t, h.file)
		j.q.reset(h.tree)
		for step := range steps {
			h.step(t, fmt.Sprintf("seed %d, stream %d, step %d", gridTestSpliceSeed, stream+uint64(i), step))
			largest = max(largest, h.file.slots())
		}
	}
	t.Logf("seed %d: %d results, and the largest file had %d slots", gridTestSpliceSeed, j.cases, largest)
}

// TestSpliceModel covers ADR 0064 §13, tests 28, 29, 32 to 34 and 40, with a data
// layout.
func TestSpliceModel(t *testing.T) {
	pool := gridTestNewPool()
	for i, g := range gridTestSmall {
		t.Run(fmt.Sprintf("%+v", g), func(t *testing.T) {
			c := gridTestDataCut(t, 4096, g)
			gridTestHistories(t, c, pool, uint64(1000*(i+1)), gridTestDataHistories, gridTestDataSteps, gridTestDataLimit, 24)
		})
	}
}

// TestSpliceModelOfTheInodeFile covers the same tests with InodeFileLayout.
func TestSpliceModelOfTheInodeFile(t *testing.T) {
	pool := &gridTestPool{zeros: make([]byte, 65536)}
	for i := range uint64(16) {
		pool.full = append(pool.full, gridTestBytes(2000+i, 65536))
	}
	for i, g := range gridTestSmall {
		t.Run(fmt.Sprintf("%+v", g), func(t *testing.T) {
			c := gridTestInodeCut(g)
			gridTestHistories(t, c, pool, uint64(5000+1000*i), gridTestInodeHistories, gridTestInodeSteps, gridTestInodeLimit, 8)
		})
	}
}
